package models

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/desktop"
)

// Removal is exactly what deleting a model would remove.
type Removal struct {
	Model Model
	Files []string // every path, links included
	Size  int64    // disk space this frees
	repo  string   // Hugging Face cache folder of the model, if it is in there
}

// sidecars are the small files that belong to a Hugging Face model folder.
// Anything else in such a folder may be the user's own work, so it stays.
var sidecars = map[string]bool{
	"config.json": true, "generation_config.json": true, "tokenizer.json": true, "tokenizer_config.json": true,
	"special_tokens_map.json": true, "added_tokens.json": true, "vocab.json": true, "vocab.txt": true, "merges.txt": true,
	"tokenizer.model": true, "chat_template.jinja": true, "chat_template.json": true, "preprocessor_config.json": true,
	"model.safetensors.index.json": true, "pytorch_model.bin.index.json": true,
}

// PlanRemoval works out which files make up m, without touching them.
func PlanRemoval(m Model) (Removal, error) {
	r := Removal{Model: m}
	if m.Source == "ollama" {
		return r, fmt.Errorf("this model belongs to Ollama; remove it with: ollama rm %s", m.Name)
	}
	st, err := os.Stat(m.Path)
	if err != nil {
		return r, err
	}
	switch {
	case st.IsDir():
		es, err := os.ReadDir(m.Path)
		if err != nil {
			return r, err
		}
		cached := hfRepo(m.Path) != ""
		ours := within(config.ModelsDir(), m.Path)
		for _, e := range es {
			p := filepath.Join(m.Path, e.Name())
			_, weights := weightFile(p, e.Name())
			if e.IsDir() || !(weights || cached || ours || sidecars[e.Name()]) || strings.HasSuffix(p, ".gguf") {
				continue
			}
			r.Files = append(r.Files, p)
		}
	case shardRe.MatchString(m.Path) && strings.HasSuffix(m.Path, ".gguf"):
		stem := m.Path[:shardRe.FindStringIndex(m.Path)[0]]
		es, err := os.ReadDir(filepath.Dir(m.Path))
		if err != nil {
			return r, err
		}
		for _, e := range es {
			p := filepath.Join(filepath.Dir(m.Path), e.Name())
			if i := shardRe.FindStringIndex(p); i != nil && p[:i[0]] == stem && strings.HasSuffix(p, ".gguf") {
				r.Files = append(r.Files, p)
			}
		}
	default:
		r.Files = []string{m.Path}
	}

	// Links free nothing by themselves: follow them to the data.
	gone := map[string]bool{}
	for _, p := range r.Files {
		gone[p] = true
	}
	for _, p := range append([]string(nil), r.Files...) {
		if real, err := filepath.EvalSymlinks(p); err == nil && real != p && !gone[real] {
			// p may only differ because a parent folder is a link.
			if li, err := os.Lstat(p); err == nil && li.Mode()&os.ModeSymlink != 0 {
				gone[real] = true
				r.Files = append(r.Files, real)
			}
		}
	}
	if r.repo = hfRepo(m.Path); r.repo != "" {
		r.Files = unshared(r.repo, r.Files, gone)
	}
	for _, p := range r.Files {
		if li, err := os.Lstat(p); err == nil && li.Mode().IsRegular() {
			r.Size += li.Size()
		}
	}
	if len(r.Files) == 0 {
		return r, errors.New("found no files that belong only to this model")
	}
	return r, nil
}

// hfRepo returns the ".../models--org--name" part of a path in the HF cache.
func hfRepo(p string) string {
	parts := strings.Split(p, string(filepath.Separator))
	for i, s := range parts {
		if strings.HasPrefix(s, "models--") && len(parts) > i+1 && parts[i+1] == "snapshots" {
			return strings.Join(parts[:i+1], string(filepath.Separator))
		}
	}
	return ""
}

// unshared drops cache blobs that another revision of the repo still links to.
func unshared(repo string, files []string, gone map[string]bool) []string {
	used := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(repo, "snapshots"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !gone[p] {
			if real, err := filepath.EvalSymlinks(p); err == nil {
				used[real] = true
			}
		}
		return nil
	})
	var out []string
	for _, f := range files {
		if !used[f] {
			out = append(out, f)
		}
	}
	return out
}

func within(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(r)
}

// Run deletes the files, or moves them to the desktop trash.
func (r Removal) Run(trash bool) error {
	if trash {
		if r.repo != "" {
			return errors.New("models in the Hugging Face cache can only be deleted permanently")
		}
		if err := desktop.Trash(r.Files); err != nil {
			return fmt.Errorf("moving to the trash: %w", err)
		}
	} else {
		for _, f := range r.Files {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	// Tidy up folders that are now empty. Remove fails on anything that is not.
	dir := filepath.Dir(r.Model.Path)
	if r.Model.Kind == HF || r.Model.Format == "safetensors" {
		_ = os.Remove(r.Model.Path)
	}
	if within(config.ModelsDir(), dir) && dir != config.ModelsDir() {
		_ = os.Remove(dir)
	}
	if r.repo != "" {
		left := false
		_ = filepath.WalkDir(filepath.Join(r.repo, "snapshots"), func(_ string, d fs.DirEntry, err error) error {
			left = left || err != nil || !d.IsDir()
			return nil
		})
		if !left {
			return os.RemoveAll(r.repo) // only bookkeeping remains
		}
	}
	return nil
}

// UsedBy names a program that has one of the files open, or returns "". It
// cannot see programs of other users.
func (r Removal) UsedBy() string {
	maps, _ := filepath.Glob("/proc/[0-9]*/maps")
	for _, p := range maps {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, f := range r.Files {
			if strings.Contains(string(b), f+"\n") {
				name, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "comm"))
				return fmt.Sprintf("%s (process %s)", strings.TrimSpace(string(name)), filepath.Base(filepath.Dir(p)))
			}
		}
	}
	return ""
}

// Find returns the models matching a query: a path, a name, a name and quant,
// or otherwise any words that all occur in them.
func Find(ms []Model, query string) []Model {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	abs, _ := filepath.Abs(query)
	tests := []func(Model) bool{
		func(m Model) bool { return m.Path == query || m.Path == abs },
		func(m Model) bool {
			n := strings.ToLower(m.Name)
			return q == n || q == n+" "+strings.ToLower(m.Quant) || q == n+"-"+strings.ToLower(m.Quant)
		},
		func(m Model) bool {
			hay := strings.ToLower(m.Name + " " + m.Quant)
			for _, w := range strings.Fields(q) {
				if !strings.Contains(hay, w) {
					return false
				}
			}
			return true
		},
	}
	for _, ok := range tests {
		var out []Model
		for _, m := range ms {
			if ok(m) {
				out = append(out, m)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}
