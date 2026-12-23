package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

// Tuning holds engine settings for one model. Zero values mean the default.
// The GPU split is not part of it, because the best one depends on how much GPU
// memory is free at the time; the engine works it out on every load.
type Tuning struct {
	Ctx     int    `json:"ctx,omitempty"` // a smaller context than in the settings
	Threads int    `json:"threads,omitempty"`
	UBatch  int    `json:"ubatch,omitempty"` // tokens read at a time
	KV      string `json:"kv,omitempty"`     // number format of the context memory
}

func (t Tuning) flags() (args []string) {
	if t.Threads > 0 {
		args = append(args, "-t", strconv.Itoa(t.Threads))
	}
	if t.UBatch > 0 {
		args = append(args, "-ub", strconv.Itoa(t.UBatch))
	}
	if t.KV != "" {
		args = append(args, "-ctk", t.KV, "-ctv", t.KV, "-fa", "on")
	}
	return
}

// Need estimates the memory m takes with these settings.
func (t Tuning) Need(m models.Model, ctx int) int64 {
	if t.Ctx > 0 {
		ctx = min(ctx, t.Ctx)
	}
	if t.KV == "q8_0" {
		m.KVPerTok = m.KVPerTok * 17 / 32 // 8 bits and a shared scale instead of 16
	}
	return m.MemoryNeeded(ctx)
}

func (t Tuning) String() string {
	var s []string
	if t.KV != "" {
		s = append(s, "compressed context memory")
	}
	if t.Threads > 0 {
		s = append(s, fmt.Sprintf("%d CPU threads", t.Threads))
	}
	if t.UBatch > 0 {
		s = append(s, fmt.Sprintf("reads %d tokens at a time", t.UBatch))
	}
	if len(s) == 0 {
		return "default engine settings"
	}
	return strings.Join(s, ", ")
}

// Speed is what one setting measured.
type Speed struct {
	Reply     float64 `json:"reply"` // tokens a second
	Read      float64 `json:"read"`
	GPULayers int     `json:"gpu_layers"`
	Layers    int     `json:"layers"`
}

// cost is the seconds an ordinary turn takes: 1000 tokens in, 300 out.
func (s Speed) cost() float64 { return 1000/s.Read + 300/s.Reply }

// Choice is a setting with its speed.
type Choice struct {
	Tuning Tuning `json:"tuning"`
	Speed  Speed  `json:"speed"`
}

// Tuned is the outcome of tuning one model for one device.
type Tuned struct {
	Path    string        `json:"path"`
	Size    int64         `json:"size"` // tells when the file was replaced
	Device  config.Device `json:"device"`
	Use     Tuning        `json:"use"`
	Ctx     int           `json:"ctx"`     // the context it was tuned at
	Default Speed         `json:"default"` // with no tuning
	Choices []Choice      `json:"choices"` // the fastest, then smaller contexts
	When    time.Time     `json:"when"`
}

var tuned struct {
	sync.Mutex
	from string
	all  []Tuned
}

func tunedPath() string { return filepath.Join(config.DataDir(), "tuned.json") }

// tunings returns the saved list. The caller holds the lock.
func tunings() []Tuned {
	if p := tunedPath(); tuned.from != p {
		tuned.from, tuned.all = p, nil
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &tuned.all)
		}
	}
	return tuned.all
}

// TunedFor returns the saved tuning of m, if there is one.
func TunedFor(m models.Model, dev config.Device) (Tuned, bool) {
	tuned.Lock()
	defer tuned.Unlock()
	for _, t := range tunings() {
		if t.Path == m.Path && t.Size == m.Size && t.Device == dev {
			return t, true
		}
	}
	return Tuned{}, false
}

// TuningFor returns the settings to load m with.
func TuningFor(m models.Model, dev config.Device) Tuning {
	t, _ := TunedFor(m, dev)
	return t.Use
}

// SaveTuned stores t in place of any earlier tuning of the same model and device.
func SaveTuned(t Tuned) error {
	tuned.Lock()
	defer tuned.Unlock()
	all := slices.DeleteFunc(slices.Clone(tunings()), func(o Tuned) bool { return o.Path == t.Path && o.Device == t.Device })
	all = append(all, t)
	if err := config.WriteJSON(tunedPath(), all); err != nil {
		return err
	}
	tuned.all = all
	return nil
}

// better is how much faster a setting must be to count, as speeds vary between runs.
const better = 0.97

// threadCounts returns the thread counts worth trying on this processor.
func threadCounts() []int {
	fast, cores := map[string]bool{}, map[string]bool{}
	read := func(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }
	dirs, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/topology/thread_siblings_list")
	top := 0
	speed := map[string]int{}
	for _, d := range dirs {
		id := read(d)
		f, _ := strconv.Atoi(read(filepath.Join(filepath.Dir(d), "../cpufreq/cpuinfo_max_freq")))
		cores[id], speed[id] = true, max(speed[id], f)
		top = max(top, f)
	}
	for id, f := range speed {
		if f >= top*9/10 {
			fast[id] = true
		}
	}
	n := []int{len(fast), (len(fast) + len(cores)) / 2, len(cores), runtime.NumCPU()}
	slices.Sort(n)
	return slices.DeleteFunc(slices.Compact(n), func(v int) bool { return v < 1 })
}

// Tune finds the fastest settings for m at the given context and saves them.
func (e *Engine) Tune(ctx context.Context, j *jobs.Job, m models.Model, ctxSize int, dev config.Device) error {
	release, err := e.Reserve(ctx, "tuning")
	if err != nil {
		return err
	}
	defer release()
	t, err := tune(ctx, j, ctxSize, func(try Tuning) (Speed, error) { return measure(ctx, m, Options{ctxSize, dev, try}) })
	if err != nil {
		return err
	}
	t.Path, t.Size, t.Device, t.When = m.Path, m.Size, dev, time.Now()
	if err := SaveTuned(t); err != nil {
		return err
	}
	best := t.Choices[0]
	if best.Tuning == (Tuning{}) {
		j.Result(fmt.Sprintf("the default settings are already the fastest, %.1f tok/s", best.Speed.Reply))
	} else {
		j.Result(fmt.Sprintf("replies %.1f → %.1f tok/s, reading %.0f → %.0f tok/s with %s", t.Default.Reply, best.Speed.Reply, t.Default.Read, best.Speed.Read, best.Tuning))
	}
	return nil
}

// tune tries one kind of setting at a time, keeping what helps.
func tune(ctx context.Context, j *jobs.Job, ctxSize int, measure func(Tuning) (Speed, error)) (Tuned, error) {
	done, total := 0, 12
	try := func(t Tuning, what string) (Speed, error) {
		j.Step("trying "+what, min(0.99, float64(done)/float64(total)))
		done++
		s, err := measure(t)
		if err != nil {
			j.Logf(fmt.Sprintf("%s: did not work: %v", what, err))
			return s, err
		}
		j.Logf(fmt.Sprintf("%s: reply %.1f tok/s, reading %.0f tok/s, %d/%d layers on GPU", what, s.Reply, s.Read, s.GPULayers, s.Layers))
		return s, nil
	}
	first, err := try(Tuning{}, "the default settings")
	if err != nil {
		return Tuned{}, err
	}
	best := Choice{Speed: first}
	stage := func(opts ...Tuning) error {
		from := best
		for _, o := range opts {
			s, err := try(o, o.String())
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil && s.cost() < best.Speed.cost() && s.cost() < from.Speed.cost()*better {
				best = Choice{o, s}
			}
		}
		return nil
	}
	with := func(f func(*Tuning)) Tuning { t := best.Tuning; f(&t); return t }

	partly := func() bool { return best.Speed.GPULayers < best.Speed.Layers }
	if best.Speed.GPULayers > 0 && partly() { // smaller context memory leaves room for more layers
		if err := stage(with(func(t *Tuning) { t.KV = "q8_0" })); err != nil {
			return Tuned{}, err
		}
	}
	batches := []int{1024, 2048}
	if partly() {
		batches = []int{256, 1024}
	}
	if first.GPULayers == 0 {
		batches = nil // makes little difference on a CPU
	}
	var opts []Tuning
	for _, n := range batches {
		if n <= ctxSize {
			opts = append(opts, with(func(t *Tuning) { t.UBatch = n }))
		}
	}
	if err := stage(opts...); err != nil {
		return Tuned{}, err
	}
	if partly() || first.GPULayers == 0 {
		opts = nil
		for _, n := range threadCounts() {
			opts = append(opts, with(func(t *Tuning) { t.Threads = n }))
		}
		if err := stage(opts...); err != nil {
			return Tuned{}, err
		}
	}

	// Laptops slow down as they warm up, so measure both again, back to back.
	if best.Tuning != (Tuning{}) {
		again, err := try(Tuning{}, "the default settings again")
		if err != nil {
			return Tuned{}, err
		}
		s, err := try(best.Tuning, "the best settings again")
		if err != nil {
			return Tuned{}, err
		}
		first, best.Speed = again, s
		if s.cost() >= again.cost()*better {
			best = Choice{Speed: again}
		}
	}
	out := Tuned{Use: best.Tuning, Ctx: ctxSize, Default: first, Choices: []Choice{best}}
	if best.Speed.GPULayers > 0 && partly() {
		for c := ctxSize / 2; c >= 2048 && c >= ctxSize/4; c /= 2 {
			t := best.Tuning
			t.Ctx = c
			s, err := try(t, fmt.Sprintf("a context of %d", c))
			if ctx.Err() != nil {
				return Tuned{}, ctx.Err()
			}
			if err == nil {
				out.Choices = append(out.Choices, Choice{t, s})
			}
		}
	}
	return out, nil
}

// measure loads m once and times reading and replying.
func measure(ctx context.Context, m models.Model, o Options) (Speed, error) {
	s, err := start(ctx, m, o)
	if err != nil {
		return Speed{}, err
	}
	defer s.Stop()
	out := Speed{GPULayers: s.GPULayers, Layers: s.Layers}
	ask := func(words, n int) (Stats, error) {
		prompt := strings.Repeat("The quick brown fox jumps over the lazy dog while the river runs on. ", words/14)
		return s.stream(ctx, "/v1/completions", map[string]any{"stream": true, "prompt": prompt, "max_tokens": n, "cache_prompt": false, "ignore_eos": true, "temperature": 0}, func(Delta) {})
	}
	warm, err := ask(14, 16)
	if err != nil {
		return out, err
	}
	n := min(max(int(warm.TPS*3), 16), 160) // about three seconds of writing
	read := min(1100, s.Ctx/2)
	a, err := ask(read, n)
	if err != nil {
		return out, err
	}
	b, err := ask(14, n)
	if err != nil {
		return out, err
	}
	out.Read, out.Reply = a.PromptTPS, (a.TPS+b.TPS)/2
	if out.Read <= 0 || out.Reply <= 0 {
		return out, errors.New("the engine reported no speed")
	}
	return out, nil
}
