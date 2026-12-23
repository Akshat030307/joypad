// Package weekly picks the trending models of the week that this computer can run.
package weekly

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/hf"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

// Pick is one model to try, with the file that suits this computer best.
type Pick struct {
	Repo      string    `json:"repo"`
	Name      string    `json:"name"`
	File      string    `json:"file"` // label of the hf.Choice
	Quant     string    `json:"quant"`
	Size      int64     `json:"size"`
	Params    uint64    `json:"params"`
	Arch      string    `json:"arch"`
	Downloads int       `json:"downloads"`
	Likes     int       `json:"likes"`
	Created   time.Time `json:"created"`
	Fit       string    `json:"fit"` // "fits GPU", "GPU+CPU" or "CPU", on an otherwise idle computer
	Note      string    `json:"note"`
}

// List is the saved result of a refresh.
type List struct {
	Fetched time.Time `json:"fetched"`
	GPU     string    `json:"gpu"`
	VRAM    int64     `json:"vram"`
	RAM     int64     `json:"ram"`
	Picks   []Pick    `json:"picks"`
}

const (
	Count    = 8
	Headroom = 1 << 30 // context and working memory on top of the file
)

func path() string { return filepath.Join(config.DataDir(), "weekly.json") }

// Load returns the saved list, empty if there is none yet.
func Load() List {
	var l List
	if b, err := os.ReadFile(path()); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

// Path is where the pick is stored once downloaded.
func (p Pick) Path() string { return filepath.Join(hf.Dir(hf.Repo{ID: p.Repo}), p.File) }

// Have reports whether the pick is already on disk.
func (p Pick) Have() bool {
	if _, err := os.Stat(p.Path()); err == nil {
		return true
	}
	m, _ := filepath.Glob(strings.TrimSuffix(p.Path(), ".gguf") + "-00001-of-*.gguf")
	return len(m) > 0
}

var (
	// Copies of an existing model with its safety training removed. They crowd
	// out the models they copy, and are still there in the search.
	altered = regexp.MustCompile(`(?i)uncensored|ablit|heretic|unbound|unfiltered|refusal`)
	// Files that only work next to another model, and adapters.
	partial = regexp.MustCompile(`(?i)mmproj|imatrix|draft|dflash|eagle|vocab|lora|(^|[-_.])mtp[-_.]`)
	quantRe = regexp.MustCompile(`(?i)(I?Q\d(?:_[0-9A-Z]+)*|TQ\d_\d|BF16|F16|F32)(?:[-.]|$)`)
	suffix  = regexp.MustCompile(`(?i)[-_.](gguf|it|instruct|chat|qat|q\d[_0-9a-z]*)$`)
)

// choose picks the file to run: the best quality that fits the GPU, else a
// 4-bit file shared with the CPU, else whatever still fits the GPU.
func choose(cs []hf.Choice, params uint64, vram, ram int64) (c hf.Choice, fit, note string, ok bool) {
	var full, split, low *hf.Choice
	for i := range cs { // sorted by size
		c := &cs[i]
		perWeight := float64(c.Size) / float64(params)
		if !strings.HasSuffix(c.Label, ".gguf") || partial.MatchString(c.Label) || perWeight > 1.2 || perWeight < 0.15 {
			continue
		}
		onGPU := vram > 0 && c.Size+Headroom <= vram
		switch {
		case perWeight >= 0.5 && onGPU:
			full = c
		case perWeight >= 0.5 && split == nil && params <= 16e9 && c.Size+Headroom <= vram+ram*6/10:
			split = c
		case onGPU:
			low = c
		}
	}
	switch {
	case full != nil:
		return *full, "fits GPU", "", true
	case split != nil && vram > 0:
		return *split, "GPU+CPU", "", true
	case split != nil:
		return *split, "CPU", "", true
	case low != nil:
		return *low, "fits GPU", "heavily compressed", true
	}
	return c, "", "", false
}

// key groups repos that package the same model.
func key(t hf.Trend) string {
	name := t.ID
	for _, tag := range t.Tags {
		if b, ok := strings.CutPrefix(tag, "base_model:quantized:"); ok {
			name = b
			break
		}
	}
	name = name[strings.LastIndex(name, "/")+1:]
	for suffix.MatchString(name) {
		name = suffix.ReplaceAllString(name, "")
	}
	return strings.ToLower(name)
}

func title(id string) string {
	n := id[strings.LastIndex(id, "/")+1:]
	return regexp.MustCompile(`(?i)[-_]gguf`).ReplaceAllString(n, "")
}

// Refresh fetches this week's trending models and saves the ones that can run here.
func Refresh(ctx context.Context, progress func(string)) (List, error) {
	gpu := engine.QueryGPU()
	ram, _ := engine.RAM()
	l := List{Fetched: time.Now(), GPU: gpu.Name, VRAM: gpu.Total, RAM: ram}
	archs := engine.GGUFArchs()
	if len(archs) == 0 {
		return l, errors.New("cannot read the engine's list of model architectures; run `joypad setup` again")
	}
	progress("reading this week's trending models")
	ts, err := hf.Trending(ctx, 500)
	if err != nil {
		return l, err
	}
	seen := map[string]bool{}
	var lastErr error
	for _, t := range ts {
		text := t.Pipeline == "" || t.Pipeline == "text-generation" || t.Pipeline == "image-text-to-text" || t.Pipeline == "any-to-any"
		if len(l.Picks) == Count || !text || t.IsGated() || !t.GGUF.HasTemplate() || !archs[t.GGUF.Arch] ||
			t.GGUF.Total < 2e8 || t.GGUF.Total > 4e10 || altered.MatchString(t.ID) || partial.MatchString(t.ID) || partial.MatchString(t.GGUF.Arch) || seen[key(t)] {
			continue
		}
		progress("checking " + t.ID)
		cs, err := hf.Choices(ctx, t.Repo)
		if ctx.Err() != nil {
			return l, ctx.Err()
		}
		if err != nil {
			lastErr = err
			continue
		}
		c, fit, note, ok := choose(cs, t.GGUF.Total, gpu.Total, ram)
		if !ok {
			continue
		}
		seen[key(t)] = true
		p := Pick{Repo: t.ID, Name: title(t.ID), File: c.Label, Size: c.Size, Params: t.GGUF.Total, Arch: t.GGUF.Arch,
			Downloads: t.Downloads, Likes: t.Likes, Created: t.Created, Fit: fit, Note: note}
		if m := quantRe.FindAllStringSubmatch(strings.TrimSuffix(filepath.Base(c.Label), ".gguf"), -1); m != nil {
			p.Quant = strings.ToUpper(m[len(m)-1][1])
		}
		l.Picks = append(l.Picks, p)
	}
	if len(l.Picks) == 0 {
		if lastErr != nil {
			return l, lastErr
		}
		return l, errors.New("no trending model fits this computer right now")
	}
	return l, config.WriteJSON(path(), l)
}

// Title is the name of the download job for p.
func (p Pick) Title() string { return "Download " + p.Repo + ": " + p.File }

// Download fetches p, resuming an earlier attempt.
func (p Pick) Download(ctx context.Context, j *jobs.Job) error {
	r := hf.Repo{ID: p.Repo}
	cs, err := hf.Choices(ctx, r)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Label == p.File {
			return hf.Download(ctx, j, r, c, engine.FreeDisk(config.ModelsDir()))
		}
	}
	return fmt.Errorf("%s is no longer in %s; refresh the list with: joypad weekly --refresh", p.File, p.Repo)
}

// Age describes when the model came out.
func (p Pick) Age() string {
	switch d := int(time.Since(p.Created).Hours() / 24); {
	case p.Created.IsZero():
		return ""
	case d < 1:
		return "today"
	case d == 1:
		return "yesterday"
	case d < 60:
		return fmt.Sprintf("%d days ago", d)
	default:
		return p.Created.Format("Jan 2006")
	}
}

// Summary is one line about p.
func (p Pick) Summary() string {
	return strings.Join([]string{p.Quant, models.Count(p.Params), models.Bytes(p.Size), p.Fit}, " · ")
}
