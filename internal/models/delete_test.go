package models

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func tree(t *testing.T, root string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

func populate(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func remove(t *testing.T, m Model) Removal {
	t.Helper()
	r, err := PlanRemoval(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(false); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRemoveKeepsEverythingElse(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	d := t.TempDir()
	populate(t, d, "a-Q4.gguf", "a-Q8.gguf", "b-00001-of-00002.gguf", "b-00002-of-00002.gguf", "bb-00001-of-00002.gguf",
		"proj/config.json", "proj/model.safetensors", "proj/train.py", "proj/notes.txt", "proj/sub/x.safetensors")
	remove(t, Model{Path: filepath.Join(d, "a-Q4.gguf"), Format: "gguf"})
	if r := remove(t, Model{Path: filepath.Join(d, "b-00001-of-00002.gguf"), Format: "gguf"}); r.Size != 10 {
		t.Errorf("size %d", r.Size)
	}
	remove(t, Model{Path: filepath.Join(d, "proj"), Kind: HF, Format: "safetensors"})
	if got, want := tree(t, d), "a-Q8.gguf bb-00001-of-00002.gguf proj/notes.txt proj/sub/x.safetensors proj/train.py"; got != want {
		t.Errorf("left %q, want %q", got, want)
	}
	if _, err := PlanRemoval(Model{Name: "x:latest", Source: "ollama"}); err == nil {
		t.Error("ollama blob accepted")
	}
}

func TestRemoveFromHFCache(t *testing.T) {
	d := filepath.Join(t.TempDir(), "models--org--name")
	populate(t, d, "blobs/one", "blobs/shared", "blobs/two", "refs/main")
	link := func(rev, name, blob string) {
		p := filepath.Join(d, "snapshots", rev)
		os.MkdirAll(p, 0o755)
		if err := os.Symlink("../../blobs/"+blob, filepath.Join(p, name)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip("symlinks need developer mode on Windows:", err)
			}
			t.Fatal(err)
		}
	}
	link("r1", "model.safetensors", "one")
	link("r1", "config.json", "shared")
	link("r2", "model.safetensors", "two")
	link("r2", "config.json", "shared")
	remove(t, Model{Path: filepath.Join(d, "snapshots/r1"), Kind: HF})
	if got, want := tree(t, d), "blobs/shared blobs/two refs/main snapshots/r2/config.json snapshots/r2/model.safetensors"; got != want {
		t.Errorf("left %q, want %q", got, want)
	}
	remove(t, Model{Path: filepath.Join(d, "snapshots/r2"), Kind: HF})
	if _, err := os.Stat(d); !os.IsNotExist(err) {
		t.Errorf("left %q", tree(t, d))
	}
}

func TestFind(t *testing.T) {
	ms := []Model{{Name: "Qwen3-4B", Quant: "Q4_K_M"}, {Name: "Qwen3-4B", Quant: "Q8_0"}, {Name: "Qwen3-4B-Coder", Quant: "Q8_0"}}
	for q, want := range map[string]int{"qwen3-4b": 2, "Qwen3-4B q8_0": 1, "coder": 1, "qwen q8": 2, "llama": 0, "": 0} {
		if got := len(Find(ms, q)); got != want {
			t.Errorf("%q found %d, want %d", q, got, want)
		}
	}
}
