package engine

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

// Result is one benchmark run. Perplexity is zero when it was not measured.
type Result struct {
	Path       string        `json:"path"`
	Name       string        `json:"name"`
	Quant      string        `json:"quant"`
	BaseLabel  string        `json:"base_label"`
	Size       int64         `json:"size"`
	When       time.Time     `json:"when"`
	LoadTime   time.Duration `json:"load_time"`
	TTFT       time.Duration `json:"ttft"`
	PromptTPS  float64       `json:"prompt_tps"`
	GenTPS     float64       `json:"gen_tps"`
	GenStdDev  float64       `json:"gen_stddev"`
	VRAM       int64         `json:"vram"`
	RAM        int64         `json:"ram"`
	GPULayers  int           `json:"gpu_layers"`
	Layers     int           `json:"layers"`
	Perplexity float64       `json:"perplexity"`
	PplErr     float64       `json:"ppl_err"`
}

func benchPath() string { return filepath.Join(config.DataDir(), "benchmarks.json") }

// OnCPU reports whether the GPU took no part.
func (r Result) OnCPU() bool { return r.GPULayers == 0 }

// Place says where the model ran.
func (r Result) Place() string {
	switch {
	case r.OnCPU():
		return "CPU"
	case r.GPULayers < 0 || r.GPULayers >= r.Layers:
		return "GPU"
	}
	return fmt.Sprintf("%d%% GPU", r.GPULayers*100/r.Layers)
}

// LoadResults returns the latest results for each model file: one with the GPU and one without.
func LoadResults() []Result {
	var r []Result
	if b, err := os.ReadFile(benchPath()); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func saveResult(r Result) error {
	old := LoadResults()
	out := old[:0:0]
	for _, o := range old {
		if o.Path == r.Path && r.Perplexity == 0 {
			r.Perplexity, r.PplErr = o.Perplexity, o.PplErr // still valid for the same file
		}
		if o.Path != r.Path || o.OnCPU() != r.OnCPU() {
			out = append(out, o)
		}
	}
	return config.WriteJSON(benchPath(), append(out, r))
}

const (
	benchCtx  = 4096
	pplCtx    = 512
	pplChunks = 32
)

// Bench measures each model in turn with the engine to itself.
func (e *Engine) Bench(ctx context.Context, j *jobs.Job, ms []models.Model, quality bool, dev config.Device) error {
	release, err := e.Reserve(ctx, "benchmark")
	if err != nil {
		return err
	}
	defer release()
	text := ""
	if quality {
		j.Step("fetching the WikiText-2 test set", -1)
		if text, err = wikitext(ctx); err != nil {
			return fmt.Errorf("perplexity needs the WikiText-2 test set: %w", err)
		}
	}
	phases := 2.0
	if quality {
		phases = 3
	}
	var failed []string
	for i, m := range ms {
		step := func(s string, phase float64) {
			j.Step(m.Name+" "+m.Quant+": "+s, (float64(i)+phase/phases)/float64(len(ms)))
		}
		r, err := benchOne(ctx, j, m, text, dev, step)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s %s: %v", m.Name, m.Quant, err))
			continue
		}
		if err := saveResult(r); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "\n"))
	}
	j.Result("see /bench for results")
	return nil
}

func benchOne(ctx context.Context, j *jobs.Job, m models.Model, text string, dev config.Device, step func(string, float64)) (Result, error) {
	r := Result{Path: m.Path, Name: m.Name, Quant: m.Quant, BaseLabel: m.BaseLabel, Size: m.Size, When: time.Now()}

	step("loading", 0)
	s, err := start(ctx, m, Options{Ctx: benchCtx, Device: dev})
	if err != nil {
		return r, err
	}
	defer s.Stop()
	r.LoadTime, r.GPULayers, r.Layers = s.LoadTime, s.GPULayers, s.Layers
	step("time to first token", 0.3)
	prompt := strings.Repeat("The quick brown fox jumps over the lazy dog while the river runs on. ", 32)
	for i, p := range []string{"warm up", prompt} { // the first request pays one-off setup costs
		st, err := s.stream(ctx, "/v1/completions", map[string]any{"stream": true, "prompt": p, "max_tokens": 4, "cache_prompt": false, "ignore_eos": true}, func(Delta) {})
		if err != nil {
			return r, err
		}
		if i == 1 {
			r.TTFT = st.TTFT
		}
	}
	r.VRAM, r.RAM = s.Memory()
	s.Stop()

	// Use the same GPU/CPU split the server chose, so numbers match chatting.
	ngl := "99"
	if r.GPULayers >= 0 {
		ngl = strconv.Itoa(r.GPULayers)
	}
	split, env := device(dev, ngl)
	step("speed", 1)
	err = run(ctx, env, func(l string) {
		var b struct {
			NPrompt int     `json:"n_prompt"`
			NGen    int     `json:"n_gen"`
			TPS     float64 `json:"avg_ts"`
			StdDev  float64 `json:"stddev_ts"`
		}
		if strings.HasPrefix(l, "{") && json.Unmarshal([]byte(l), &b) == nil {
			if b.NGen > 0 {
				r.GenTPS, r.GenStdDev = b.TPS, b.StdDev
			} else {
				r.PromptTPS = b.TPS
			}
			return
		}
		j.Logf(l)
	}, tool("llama-bench"), append([]string{"-m", m.Path, "-o", "jsonl", "-p", "512", "-n", "128", "-r", "3"}, split...)...)
	if err != nil {
		return r, fmt.Errorf("speed test failed: %w", err)
	}
	if r.GenTPS == 0 {
		return r, errors.New("speed test produced no result")
	}

	if text != "" {
		step("perplexity", 2)
		if r.Perplexity, r.PplErr, err = perplexity(ctx, j, m.Path, text, split, env, func(f float64) { step("perplexity", 2+f) }); err != nil {
			return r, fmt.Errorf("perplexity failed: %w", err)
		}
	}
	return r, nil
}

var (
	chunkRe = regexp.MustCompile(`\[(\d+)\][\d.]+,`)
	pplRe   = regexp.MustCompile(`Final estimate: PPL = ([\d.]+) \+/- ([\d.]+)`)
)

func perplexity(ctx context.Context, j *jobs.Job, model, text string, split, env []string, progress func(float64)) (ppl, stderr float64, err error) {
	err = run(ctx, env, func(l string) {
		if c := chunkRe.FindAllStringSubmatch(l, -1); c != nil {
			n, _ := strconv.Atoi(c[len(c)-1][1])
			progress(float64(n) / pplChunks)
		}
		if p := pplRe.FindStringSubmatch(l); p != nil {
			ppl, _ = strconv.ParseFloat(p[1], 64)
			stderr, _ = strconv.ParseFloat(p[2], 64)
		}
		j.Logf(l)
	}, tool("llama-perplexity"), append([]string{"-m", model, "-f", text, "-c", strconv.Itoa(pplCtx), "--chunks", strconv.Itoa(pplChunks)}, split...)...)
	if err == nil && ppl == 0 {
		err = errors.New("no estimate was produced")
	}
	return
}

const wikitextURL = "https://huggingface.co/datasets/ggml-org/ci/resolve/main/wikitext-2-raw-v1.zip"

// wikitext returns the path of the standard perplexity text, fetching it once.
func wikitext(ctx context.Context) (string, error) {
	dst := filepath.Join(config.DataDir(), "wikitext-2", "wiki.test.raw")
	if exists(dst) {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", wikitextURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %s", resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "zip")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, 100<<20))
	if err != nil {
		return "", err
	}
	z, err := zip.NewReader(tmp, n)
	if err != nil {
		return "", err
	}
	for _, f := range z.File {
		if filepath.Base(f.Name) != "wiki.test.raw" {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return "", err
		}
		defer in.Close()
		out, err := os.Create(dst + ".part")
		if err != nil {
			return "", err
		}
		if _, err = io.Copy(out, io.LimitReader(in, 100<<20)); err != nil {
			out.Close()
			return "", err
		}
		if err := out.Close(); err != nil {
			return "", err
		}
		return dst, os.Rename(dst+".part", dst)
	}
	return "", errors.New("archive does not contain wiki.test.raw")
}
