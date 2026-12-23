package models

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Akshat030307/joypad/internal/config"
)

func put(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func safetensors(hdr string, pad int) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(hdr)))
	return append(append(b, hdr...), make([]byte, pad)...)
}

func TestScanFolders(t *testing.T) {
	// The full path: on Windows the temp folder can be given by its short name
	// (RUNNER~1), while the scan reports the full one.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home folder on Windows
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local")) // the data folder on Windows
	t.Setenv("OLLAMA_MODELS", "")
	hdr := `{"__metadata__":{"format":"pt"},"w":{"dtype":"F16","shape":[10,30],"data_offsets":[0,600]}}`

	snap := filepath.Join(home, ".cache/huggingface/hub/models--org--tiny/snapshots/abc")
	blob := filepath.Join(home, ".cache/huggingface/hub/models--org--tiny/blobs/123")
	put(t, blob, safetensors(hdr, 600))
	put(t, filepath.Join(snap, "config.json"), []byte(`{"architectures":["GPT2LMHeadModel"],"n_positions":1024}`))
	if err := os.Symlink(blob, filepath.Join(snap, "model.safetensors")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need developer mode on Windows:", err)
		}
		t.Fatal(err)
	}
	put(t, filepath.Join(home, "x/whisper/config.json"), []byte(`{"architectures":["WhisperForConditionalGeneration"]}`))
	put(t, filepath.Join(home, "x/whisper/model.safetensors"), safetensors(hdr, 600))
	// Original weights fetched by /download, in models/org--name.
	dl := filepath.Join(config.ModelsDir(), "org--small")
	put(t, filepath.Join(dl, "config.json"), []byte(`{"architectures":["GPT2LMHeadModel"]}`))
	put(t, filepath.Join(dl, "model.safetensors"), safetensors(hdr, 600))
	put(t, filepath.Join(home, "games/steamapps/a/b.gguf"), []byte("GGUF"))
	put(t, filepath.Join(home, "bad.gguf"), []byte("GGUF\x03"))

	got := map[string]Model{}
	all := Scan(Options{Supported: map[string]bool{"GPT2LMHeadModel": true}})
	for _, m := range all {
		if rel, err := filepath.Rel(home, m.Path); err == nil && filepath.IsLocal(rel) {
			got[m.Name] = m
		}
	}
	if m := got["org/tiny"]; m.Kind != HF || m.Params != 300 || m.CtxTrain != 1024 {
		t.Errorf("HF cache model: %+v", m)
	}
	if m := got["org/small"]; m.Kind != HF {
		t.Errorf("downloaded weights should be named org/small: %+v", m)
	}
	if m := got["whisper"]; m.Kind != Other {
		t.Errorf("unsupported architecture should be other: %+v", m)
	}
	if m := got["bad"]; m.Kind != Other || m.Note == "" {
		t.Errorf("corrupt file should be listed with a reason: %+v", m)
	}
	if len(got) != 4 {
		t.Errorf("expected 4 models in %s, got %v", home, got)
		for _, m := range all {
			t.Log("found", m.Path)
		}
	}
}

func TestMemoryNeeded(t *testing.T) {
	m := Model{Size: 1000, KVPerTok: 10, CtxTrain: 100}
	if a, b := m.MemoryNeeded(8192), m.MemoryNeeded(100); a != b {
		t.Errorf("context should be capped at what the model was trained for: %d != %d", a, b)
	}
}

func TestBytes(t *testing.T) {
	for n, want := range map[int64]string{
		500:          "1 KB",
		1023 << 10:   "1023 KB",
		1023<<10 + 1: "1 MB",
		1073247936:   "1.0 GB", // 1023.5 MiB, which would round to 1024 MB
		1017 << 20:   "1017 MB",
		2165044928:   "2.0 GB",
	} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
}
