// Package models finds model files on disk and works out what each one can do.
package models

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/gguf"
)

type Kind string

const (
	Chat      Kind = "chat"      // GGUF language model with a chat template
	Base      Kind = "base"      // GGUF language model without one: text completion only
	Embedding Kind = "embedding" // GGUF embedding model
	HF        Kind = "hf"        // Hugging Face folder llama.cpp can convert
	Other     Kind = "other"     // anything the engine cannot use
)

// Model is one entry in the library.
type Model struct {
	Path      string    `json:"path"` // file, first shard, or HF folder
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	Format    string    `json:"format"` // gguf, safetensors, pytorch, onnx
	Arch      string    `json:"arch"`
	Quant     string    `json:"quant"`
	Size      int64     `json:"size"`
	Params    uint64    `json:"params"`
	CtxTrain  int64     `json:"ctx_train"`
	KVPerTok  int64     `json:"kv_per_tok"` // estimated KV cache bytes per context token
	Source    string    `json:"source"`
	Note      string    `json:"note"`
	ModTime   time.Time `json:"mod_time"`
	Shards    int       `json:"shards"`
	BaseLabel string    `json:"base_label"` // groups quants of the same model
}

// Runnable reports whether the engine can generate text with m.
func (m Model) Runnable() bool { return m.Kind == Chat || m.Kind == Base }

// ID is the name programs use for m, for example "qwen3-1.7b:q8_0".
func (m Model) ID() string {
	id := m.Name
	if m.Quant != "" {
		id += ":" + m.Quant
	}
	return strings.ToLower(strings.Join(strings.Fields(id), "-"))
}

// Quantizable reports whether m can be the source of a quantization.
func (m Model) Quantizable() bool {
	return m.Kind == HF || (m.Format == "gguf" && m.Kind != Other && m.Shards <= 1)
}

// FullPrecision reports whether quantizing m loses nothing to an earlier quantization.
func (m Model) FullPrecision() bool {
	return m.Kind == HF || m.Quant == "F16" || m.Quant == "BF16" || m.Quant == "F32"
}

// MemoryNeeded estimates the bytes needed to run m with the given context.
func (m Model) MemoryNeeded(ctx int) int64 {
	c := int64(ctx)
	if m.CtxTrain > 0 && (c <= 0 || c > m.CtxTrain) {
		c = m.CtxTrain
	}
	const computeBuffers = 400 << 20
	return m.Size + m.KVPerTok*c + computeBuffers
}

// Scan options.
type Options struct {
	Dirs      []string        // extra directories from the config
	Supported map[string]bool // HF architectures the converter knows
}

var (
	shardRe = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.(gguf|safetensors)$`)
	quantRe = regexp.MustCompile(`(?i)[-._]((?:I?Q\d(?:_[0-9A-Z]+)*)|F16|BF16|F32|FP16)$`)
)

// skipDirs never contain models worth listing; steamapps holds game assets.
var skipDirs = map[string]bool{
	"node_modules": true, ".git": true, "steamapps": true, "proc": true, "sys": true,
	"Trash": true, ".Trash": true, "__pycache__": true, "site-packages": true, ".cargo": true, ".rustup": true,
}

const minOtherSize = 5 << 20

type found struct {
	path string // path as discovered
	real string // after resolving symlinks
	info os.FileInfo
}

// Scan walks the disk and returns every model it recognises.
func Scan(o Options) []Model {
	var files []found
	seen := map[string]bool{}
	for _, f := range walkAll(roots(o.Dirs)) {
		if !seen[f.real] {
			seen[f.real] = true
			files = append(files, f)
		}
	}

	var out []Model
	weights := map[string][]found{} // folder -> safetensors / pytorch weights
	shardSize, shardMin := map[string]int64{}, map[string]int64{}
	for _, f := range files {
		if m := shardRe.FindStringSubmatchIndex(f.path); m != nil && strings.HasSuffix(f.path, ".gguf") {
			shardSize[f.path[:m[0]]] += f.info.Size()
			shardMin[f.path[:m[0]]]++
		}
	}
	for _, f := range files {
		switch ext := strings.ToLower(filepath.Ext(f.path)); ext {
		case ".gguf":
			if m := shardRe.FindStringSubmatch(f.path); m != nil {
				if m[1] != "00001" {
					continue
				}
				stem := f.path[:len(f.path)-len(m[0])]
				if g, ok := fromGGUF(f, shardSize[stem]); ok {
					g.Shards = int(shardMin[stem])
					if want := strings.TrimLeft(m[2], "0"); fmt.Sprint(g.Shards) != want {
						g.Kind, g.Note = Other, fmt.Sprintf("incomplete: %d of %s parts", g.Shards, want)
					}
					out = append(out, g)
				}
				continue
			}
			if g, ok := fromGGUF(f, f.info.Size()); ok {
				out = append(out, g)
			}
		default:
			format, note := "onnx", "ONNX models need a different runtime"
			if strings.HasPrefix(filepath.Base(f.path), "ggml-") {
				format, note = "ggml", "old ggml format, for example whisper.cpp"
			} else if ext != ".onnx" {
				d := filepath.Dir(f.path)
				weights[d] = append(weights[d], f)
				continue
			}
			if f.info.Size() >= minOtherSize {
				out = append(out, Model{Path: f.path, Name: folderName(f.path), Kind: Other,
					Format: format, Size: f.info.Size(), Source: source(f.path), Note: note, ModTime: f.info.ModTime()})
			}
		}
	}
	for dir, fs := range weights {
		out = append(out, fromFolder(dir, fs, o.Supported)...)
	}
	out = append(out, ollama(seen)...)

	order := map[Kind]int{Chat: 0, Base: 1, HF: 2, Embedding: 3, Other: 4}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		if a.Size != b.Size {
			return a.Size < b.Size
		}
		return a.Path < b.Path
	})
	return out
}

func roots(extra []string) []string {
	home, _ := os.UserHomeDir()
	r := []string{home, config.ModelsDir(), "/opt", "/usr/share", "/var/lib", "/srv"}
	for _, pat := range []string{"/mnt/*", "/media/*/*", "/run/media/*/*", "/Volumes/*"} { // Linux and macOS drives
		m, _ := filepath.Glob(pat)
		r = append(r, m...)
	}
	return append(r, extra...)
}

// walkAll searches the roots in parallel and returns the files in a stable order.
func walkAll(roots []string) []found {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		out   []found
		slots = make(chan struct{}, 8)
		visit func(dir string, dev uint64, depth int)
	)
	// Folders near the top each get a goroutine; below that one WalkDir is enough.
	visit = func(dir string, dev uint64, depth int) {
		defer wg.Done()
		slots <- struct{}{}
		defer func() { <-slots }()
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				if f, ok := weightFile(p, d.Name()); ok {
					mu.Lock()
					out = append(out, f)
					mu.Unlock()
				}
				return nil
			}
			if p == dir {
				return nil
			}
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			if got, ok := device(p); !ok || got != dev {
				return filepath.SkipDir // another filesystem
			}
			if depth < 3 {
				wg.Add(1)
				go visit(p, dev, depth+1)
				return filepath.SkipDir
			}
			return nil
		})
	}
	for _, r := range roots {
		if dev, ok := device(r); ok {
			wg.Add(1)
			go visit(r, dev, 0)
		}
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// weightFile reports whether p looks like model weights.
func weightFile(p, name string) (found, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".gguf", ".safetensors", ".onnx":
	case ".bin":
		if !strings.HasPrefix(name, "pytorch_model") && !strings.HasPrefix(name, "ggml-") {
			return found{}, false
		}
	default:
		return found{}, false
	}
	info, err := os.Stat(p) // follows the symlinks used by the HF cache
	if err != nil || !info.Mode().IsRegular() {
		return found{}, false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		real = p
	}
	return found{p, real, info}, true
}

func fromGGUF(f found, size int64) (Model, bool) {
	m := Model{Path: f.path, Format: "gguf", Size: size, Source: source(f.path), ModTime: f.info.ModTime()}
	stem := strings.TrimSuffix(filepath.Base(f.path), filepath.Ext(f.path))
	stem = regexp.MustCompile(`-\d{5}-of-\d{5}$`).ReplaceAllString(stem, "")
	m.Name = stem
	if q := quantRe.FindStringSubmatch(stem); q != nil {
		m.Quant = strings.ToUpper(q[1])
		m.Name = strings.TrimSuffix(stem, q[0])
	}
	m.BaseLabel = strings.ToLower(m.Name)

	g, err := gguf.Read(f.path)
	if err != nil {
		m.Kind, m.Note = Other, "unreadable: "+err.Error()
		return m, true
	}
	if g.Tensors == 0 {
		return m, false // vocabulary-only test files shipped with llama.cpp
	}
	m.Arch, m.Params, m.CtxTrain = g.Arch(), g.Params, g.ArchInt("context_length")
	if q := g.Quant(); q != "" {
		m.Quant = q
	}
	layers, embd, heads := g.ArchInt("block_count"), g.ArchInt("embedding_length"), g.ArchInt("attention.head_count")
	if layers > 0 && embd > 0 && heads > 0 {
		kvHeads := g.ArchInt("attention.head_count_kv")
		if kvHeads == 0 {
			kvHeads = heads
		}
		k, v := g.ArchInt("attention.key_length"), g.ArchInt("attention.value_length")
		if k == 0 {
			k = embd / heads
		}
		if v == 0 {
			v = embd / heads
		}
		m.KVPerTok = layers * kvHeads * (k + v) * 2
	}

	switch {
	case m.Arch == "clip":
		m.Kind, m.Note = Other, "vision projector, used alongside another model"
	case !g.Has("tokenizer.ggml.model") || layers == 0:
		m.Kind, m.Note = Other, "not a language model"
	case g.Has(m.Arch+".pooling_type") && !g.Has("tokenizer.chat_template"), strings.Contains(m.Arch, "bert"):
		m.Kind, m.Note = Embedding, "embedding model, does not generate text"
	case strings.HasPrefix(m.Arch, "t5"):
		m.Kind, m.Note = Other, "encoder-decoder model, not supported for chat"
	case g.Has("tokenizer.chat_template"):
		m.Kind = Chat
	default:
		m.Kind, m.Note = Base, "base model: continues text instead of chatting"
	}
	return m, true
}

// fromFolder turns the weight files of one folder into a single HF model when
// there is a config.json, or into loose files otherwise.
func fromFolder(dir string, fs []found, supported map[string]bool) []Model {
	format := func(p string) string {
		if strings.HasSuffix(p, ".bin") {
			return "pytorch"
		}
		return "safetensors"
	}
	var cfg struct {
		Architectures []string `json:"architectures"`
		MaxPos        int64    `json:"max_position_embeddings"`
		NPos          int64    `json:"n_positions"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || json.Unmarshal(b, &cfg) != nil || len(cfg.Architectures) == 0 {
		var out []Model
		for _, f := range fs {
			if f.info.Size() < minOtherSize {
				continue
			}
			out = append(out, Model{Path: f.path, Name: folderName(f.path), Kind: Other, Format: format(f.path), Size: f.info.Size(),
				Source: source(f.path), Note: "weights without a language-model config", ModTime: f.info.ModTime()})
		}
		return out
	}

	m := Model{Path: dir, Name: folderName(dir), Format: "safetensors", Arch: cfg.Architectures[0],
		CtxTrain: max(cfg.MaxPos, cfg.NPos), Source: source(dir), Shards: len(fs)}
	hasSafe := false
	for _, f := range fs {
		hasSafe = hasSafe || format(f.path) == "safetensors"
	}
	for _, f := range fs {
		if hasSafe && format(f.path) != "safetensors" {
			continue // the same weights in a second format
		}
		m.Format = format(f.path)
		m.Size += f.info.Size()
		if f.info.ModTime().After(m.ModTime) {
			m.ModTime = f.info.ModTime()
		}
		m.Params += safetensorsParams(f.path)
	}
	if m.Params == 0 {
		m.Params = uint64(m.Size / 2) // assume 16-bit weights
	}
	m.BaseLabel = strings.ToLower(m.Name)
	if strings.Contains(m.Arch, "Bert") {
		m.Kind, m.Note = Embedding, "embedding model, does not generate text"
	} else if strings.HasPrefix(m.Arch, "T5") {
		m.Kind, m.Note = Other, "encoder-decoder model, not supported for chat"
	} else if supported[m.Arch] {
		m.Kind, m.Note = HF, "convert to GGUF to run it"
	} else {
		m.Kind, m.Note = Other, m.Arch+" is not supported by llama.cpp"
	}
	return []Model{m}
}

// safetensorsParams counts weights from the JSON header of a safetensors file.
func safetensorsParams(p string) uint64 {
	f, err := os.Open(p)
	if err != nil || !strings.HasSuffix(p, ".safetensors") {
		return 0
	}
	defer f.Close()
	var n uint64
	if binary.Read(f, binary.LittleEndian, &n) != nil || n > 100<<20 {
		return 0
	}
	var hdr map[string]json.RawMessage
	if json.NewDecoder(io.LimitReader(f, int64(n))).Decode(&hdr) != nil {
		return 0
	}
	var total uint64
	for k, raw := range hdr {
		var t struct {
			Shape []uint64 `json:"shape"`
		}
		if k == "__metadata__" || json.Unmarshal(raw, &t) != nil {
			continue
		}
		c := uint64(1)
		for _, d := range t.Shape {
			c *= d
		}
		total += c
	}
	return total
}

// folderName recovers "org/name" from the HF cache layout and from /download's
// folders, else gives the folder name.
func folderName(p string) string {
	parts := strings.Split(p, string(filepath.Separator))
	for i, s := range parts {
		if rest, ok := strings.CutPrefix(s, "models--"); ok {
			name := strings.Replace(rest, "--", "/", 1)
			if sub := parts[min(i+3, len(parts)):]; len(sub) > 0 {
				name += "/" + strings.Join(sub, "/")
			}
			return name
		}
	}
	if strings.Contains(filepath.Base(p), ".") && !strings.HasSuffix(p, ".0") {
		if ext := filepath.Ext(p); ext == ".safetensors" || ext == ".bin" || ext == ".onnx" {
			stem := strings.TrimSuffix(filepath.Base(p), ext)
			if stem == "model" || stem == "pytorch_model" || stem == "diffusion_pytorch_model" {
				return filepath.Base(filepath.Dir(p)) + "/" + stem
			}
			return stem
		}
	}
	// /download keeps original weights in models/org--name.
	if filepath.Dir(p) == config.ModelsDir() && strings.Contains(filepath.Base(p), "--") {
		return strings.Replace(filepath.Base(p), "--", "/", 1)
	}
	return filepath.Base(p)
}

func source(p string) string {
	switch {
	case strings.HasPrefix(p, config.ModelsDir()):
		return "joypad"
	case strings.Contains(p, "/huggingface/hub/"):
		return "hf cache"
	case strings.Contains(p, "lm-studio"), strings.Contains(p, ".lmstudio"):
		return "lm studio"
	}
	dir := filepath.Dir(p)
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(rel, "..") {
			return "~/" + rel
		}
	}
	return dir
}

// ollama lists models from Ollama's content-addressed store.
func ollama(seen map[string]bool) []Model {
	home, _ := os.UserHomeDir()
	var out []Model
	for _, root := range []string{os.Getenv("OLLAMA_MODELS"), filepath.Join(home, ".ollama/models"), "/var/lib/ollama", "/var/lib/ollama/.ollama/models", "/usr/share/ollama/.ollama/models"} {
		if root == "" {
			continue
		}
		man := filepath.Join(root, "manifests")
		_ = filepath.WalkDir(man, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(p)
			var mf struct {
				Layers []struct{ MediaType, Digest string }
			}
			if err != nil || json.Unmarshal(b, &mf) != nil {
				return nil
			}
			for _, l := range mf.Layers {
				if l.MediaType != "application/vnd.ollama.image.model" {
					continue
				}
				blob := filepath.Join(root, "blobs", strings.Replace(l.Digest, ":", "-", 1))
				info, err := os.Stat(blob)
				if err != nil || seen[blob] {
					continue
				}
				seen[blob] = true
				if m, ok := fromGGUF(found{blob, blob, info}, info.Size()); ok {
					rel, _ := filepath.Rel(man, p)
					parts := strings.Split(rel, string(filepath.Separator))
					m.Name = strings.Join(parts[max(0, len(parts)-2):], ":")
					m.Source, m.BaseLabel = "ollama", strings.ToLower(parts[max(0, len(parts)-2)])
					out = append(out, m)
				}
			}
			return nil
		})
	}
	return out
}

func cachePath() string { return filepath.Join(config.CacheDir(), "models.json") }

// LoadCache returns the previous scan, dropping files that no longer exist.
func LoadCache() []Model {
	var ms, out []Model
	if b, err := os.ReadFile(cachePath()); err != nil || json.Unmarshal(b, &ms) != nil {
		return nil
	}
	for _, m := range ms {
		if _, err := os.Stat(m.Path); err == nil {
			out = append(out, m)
		}
	}
	return out
}

func SaveCache(ms []Model) error { return config.WriteJSON(cachePath(), ms) }

// Bytes formats a size such as "2.4 GB".
func Bytes(n int64) string {
	switch { // a size that would round up to 1024 of a unit is shown in the next one
	case n >= 1<<30-1<<19:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n > 1023<<10:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.0f KB", math.Ceil(float64(n)/1024))
}

// Count formats a parameter count such as "4.0B".
func Count(n uint64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.0fM", float64(n)/1e6)
	case n == 0:
		return "?"
	}
	return fmt.Sprintf("%.0fK", float64(n)/1e3)
}
