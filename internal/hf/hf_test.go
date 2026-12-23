package hf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Akshat030307/joypad/internal/jobs"
)

const plenty = 1 << 40

func serve(t *testing.T, data []byte, sum string) (ranges *[]string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	ranges = &[]string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fmt.Fprintf(w, `[{"type":"file","path":"m-Q4.gguf","size":%d,"lfs":{"oid":"%s"}},
				{"type":"file","path":"../../evil.gguf","size":1},
				{"type":"file","path":"modeling.py","size":1}]`, len(data), sum)
			return
		}
		*ranges = append(*ranges, r.Header.Get("Range"))
		http.ServeContent(w, r, "m", time.Time{}, bytes.NewReader(data))
	}))
	old := host
	host = s.URL
	t.Cleanup(func() { host = old; s.Close() })
	return ranges
}

func hash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func download(t *testing.T) (string, error) {
	t.Helper()
	r := Repo{ID: "org/m"}
	cs, err := Choices(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || len(cs[0].Files) != 1 {
		t.Fatalf("unsafe or irrelevant files offered: %+v", cs)
	}
	return filepath.Join(Dir(r), "m-Q4.gguf"), Download(context.Background(), &jobs.Job{}, r, cs[0], plenty)
}

func TestResume(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 300000)
	ranges := serve(t, data, hash(data))
	part := filepath.Join(Dir(Repo{ID: "org/m"}), "m-Q4.gguf.part")
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, data[:1000], 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := download(t)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
		t.Error("content differs after resuming")
	}
	if len(*ranges) != 1 || (*ranges)[0] != "bytes=1000-" {
		t.Errorf("did not resume: %q", *ranges)
	}
}

func TestCorruptDownloadIsDiscarded(t *testing.T) {
	serve(t, []byte("tampered"), hash([]byte("original")))
	p, err := download(t)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v", err)
	}
	for _, f := range []string{p, p + ".part"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s was left behind", f)
		}
	}
}

func TestDiskSpace(t *testing.T) {
	if err := Download(context.Background(), &jobs.Job{}, Repo{ID: "a/b"}, Choice{Size: 5 << 30}, 6<<30); err == nil {
		t.Error("should refuse when the disk reserve would be used")
	}
}
