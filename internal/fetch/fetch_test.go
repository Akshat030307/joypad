package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var time0 time.Time

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestGet(t *testing.T) {
	data := bytes.Repeat([]byte("joypad "), 50000)
	var requests, ranged atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Range") != "" {
			ranged.Add(1)
		}
		http.ServeContent(w, r, "f", time0, bytes.NewReader(data))
	}))
	defer srv.Close()
	dir := t.TempDir()
	f := File{URL: srv.URL + "/engine.tar.gz", SHA256: sum(data), Size: int64(len(data))}
	dest := filepath.Join(dir, "engine.tar.gz")

	// A half-finished earlier download continues where it stopped.
	if err := os.WriteFile(dest+".part", data[:1000], 0o644); err != nil {
		t.Fatal(err)
	}
	var last int64
	if err := Get(context.Background(), f, dest, func(done, total int64) { last = done }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(b, data) || ranged.Load() != 1 || last != int64(len(data)) {
		t.Fatalf("resumed download wrong: %d bytes, %d ranged requests, progress %d", len(b), ranged.Load(), last)
	}

	// A file already there with the right checksum is not downloaded again.
	before := requests.Load()
	if err := Get(context.Background(), f, dest, nil); err != nil || requests.Load() != before {
		t.Fatalf("downloaded again: %v", err)
	}

	// A wrong checksum is refused and nothing is left behind.
	bad := f
	bad.SHA256 = strings.Repeat("0", 64)
	other := filepath.Join(dir, "other.tar.gz")
	err := Get(context.Background(), bad, other, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("accepted a wrong checksum: %v", err)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("kept a file with the wrong checksum")
	}
	if _, err := os.Stat(other + ".part"); err == nil {
		t.Error("kept the partial file with the wrong checksum")
	}
}

func targz(t *testing.T, entries []tar.Header, bodies map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		body := bodies[h.Name]
		h.Size = int64(len(body))
		if h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeDir {
			h.Size = 0
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			tw.Write([]byte(body))
		}
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUnpackTar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the tar archives are for Linux and macOS, and hold symlinks")
	}
	p := targz(t, []tar.Header{
		{Name: "llama-b1/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "llama-b1/llama-server", Typeflag: tar.TypeReg, Mode: 0o755},
		{Name: "llama-b1/libggml.so.1.3.0", Typeflag: tar.TypeReg},
		{Name: "llama-b1/libggml.so.1", Typeflag: tar.TypeSymlink, Linkname: "libggml.so.1.3.0"},
		{Name: "llama-b1/docs/readme", Typeflag: tar.TypeReg},
	}, map[string]string{"llama-b1/llama-server": "#!", "llama-b1/libggml.so.1.3.0": "lib", "llama-b1/docs/readme": "hi"})
	dir := filepath.Join(t.TempDir(), "engine")
	if err := Unpack(p, dir, func(n string) bool { return !strings.HasPrefix(n, "docs") }); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "llama-server")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("program missing or not runnable: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "libggml.so.1")); err != nil || string(b) != "lib" {
		t.Errorf("library link: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs")); err == nil {
		t.Error("kept a folder the filter left out")
	}
}

func TestUnpackRefusesEscapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar archives hold symlinks")
	}
	for name, entries := range map[string][]tar.Header{
		"dot-dot name": {{Name: "../evil", Typeflag: tar.TypeReg}},
		"absolute link": {{Name: "a/x", Typeflag: tar.TypeReg},
			{Name: "a/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
		"link upward": {{Name: "a/x", Typeflag: tar.TypeReg},
			{Name: "a/link", Typeflag: tar.TypeSymlink, Linkname: "../../outside"}},
	} {
		p := targz(t, entries, map[string]string{"../evil": "x", "a/x": "x"})
		parent := t.TempDir()
		if err := Unpack(p, filepath.Join(parent, "engine"), nil); err == nil {
			t.Errorf("%s: unpacked", name)
		}
		if _, err := os.Stat(filepath.Join(parent, "evil")); err == nil {
			t.Errorf("%s: wrote outside the folder", name)
		}
	}
}

func TestUnpackZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"llama-server.exe": "MZ", "ggml.dll": "dll"} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	w, _ := zw.Create("../evil.dll")
	w.Write([]byte("x"))
	zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(p, buf.Bytes(), 0o644)
	parent := t.TempDir()
	if err := Unpack(p, filepath.Join(parent, "engine"), nil); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("unpacked a zip with ../: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "evil.dll")); err == nil {
		t.Error("wrote outside the folder")
	}

	// Without the bad entry, a flat archive unpacks as it is.
	buf.Reset()
	zw = zip.NewWriter(&buf)
	w, _ = zw.Create("llama-server.exe")
	w.Write([]byte("MZ"))
	zw.Close()
	os.WriteFile(p, buf.Bytes(), 0o644)
	dir := filepath.Join(t.TempDir(), "engine")
	if err := Unpack(p, dir, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "llama-server.exe")); string(b) != "MZ" {
		t.Errorf("got %q", b)
	}
}

func TestPinsLookSane(t *testing.T) {
	for k, f := range uvFiles {
		if len(f.SHA256) != 64 || f.Size <= 0 || !strings.HasPrefix(f.URL, "https://github.com/astral-sh/uv/releases/download/"+UVVersion+"/") {
			t.Errorf("uv %s: %+v", k, f)
		}
	}
}
