// Package train fine-tunes models on the user's data with LoRA, then turns the
// result into an ordinary GGUF model.
package train

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/fetch"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/proc"
)

//go:embed train.py
var script []byte

// Dir holds the Python environment with PyTorch.
func Dir() string { return filepath.Join(config.DataDir(), "train") }

// Records holds what each fine-tune was made from, and its adapter.
func Records() string { return filepath.Join(config.DataDir(), "finetunes") }

func python() string { return fetch.VenvPython(Dir()) }
func marker() string { return filepath.Join(Dir(), ".installed") }

// Ready reports whether the training tools are installed.
func Ready() bool {
	b, err := os.ReadFile(marker())
	return err == nil && strings.Contains(string(b), strings.Join(libraries, " "))
}

// The versions fine-tuning was tested with. The libraries change how models load from one
// release to the next, so an install is redone when this list changes.
const torchVersion = "torch==2.11.0"

var libraries = []string{
	"transformers==5.27.1", "peft==0.22.0", "datasets==5.2.0", "accelerate==1.16.0",
	"bitsandbytes==0.51.0", "gguf==0.19.0", "sentencepiece==0.2.3", "protobuf==7.37.1",
}

// InstallSize is about what the tools take on disk.
const InstallSize = 7 << 30

// GGUFArchs are the GGUF architectures the training library can unpack.
var GGUFArchs = []string{"llama", "mistral", "qwen2", "qwen2moe", "qwen3", "qwen3moe", "phi3", "gemma2", "gemma3", "gpt2", "starcoder2", "stablelm", "falcon", "bloom", "nemotron", "lfm2", "deci"}

// Trainable reports whether m can be fine-tuned, and if not, why.
func Trainable(m models.Model, convertible map[string]bool) (bool, string) {
	switch {
	case m.Kind == models.HF && convertible[m.Arch]:
		return true, ""
	case m.Kind == models.HF:
		return false, "the result could not be converted to run here"
	case m.Format != "gguf" || !m.Runnable():
		return false, "not a language model this can train"
	case m.Shards > 1:
		return false, "split GGUF files are not supported"
	case !slices.Contains(GGUFArchs, m.Arch):
		return false, "the training library cannot read " + m.Arch + " GGUF files"
	}
	return true, ""
}

// Data describes a training set.
type Data struct {
	Spec     string // what the user typed
	Path     string // the file, or "" for a Hugging Face dataset
	Examples int    // rows, or -1 when unknown until training starts
	Format   string
}

var hubRe = regexp.MustCompile(`^[\w.-]+/[\w.-]+(@[\w.\[\]:%-]+)?$`)

// Inspect checks a file or names a Hugging Face dataset, before anything slow happens.
func Inspect(spec string) (Data, error) {
	spec = strings.TrimSpace(spec)
	d := Data{Spec: spec, Examples: -1}
	if spec == "" {
		return d, errors.New("type a file path or a dataset name")
	}
	p := spec
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, rest)
	}
	st, err := os.Stat(p)
	if err != nil {
		if hubRe.MatchString(spec) && !strings.HasPrefix(spec, ".") {
			d.Format = "Hugging Face dataset"
			return d, nil
		}
		return d, fmt.Errorf("%s does not exist", spec)
	}
	if st.IsDir() {
		return d, errors.New("that is a folder; choose a file in it")
	}
	d.Path, _ = filepath.Abs(p)
	f, err := os.Open(p)
	if err != nil {
		return d, err
	}
	defer f.Close()
	switch ext := strings.ToLower(filepath.Ext(p)); ext {
	case ".txt", ".md":
		b, _ := io.ReadAll(io.LimitReader(f, 1<<30))
		d.Examples, d.Format = 1, fmt.Sprintf("plain text, %d words", len(strings.Fields(string(b))))
	case ".jsonl", ".json":
		err := inspectJSON(f, ext, &d)
		return d, err
	case ".csv":
		r := csv.NewReader(f)
		head, err := r.Read()
		if err != nil {
			return d, fmt.Errorf("could not read the CSV header: %v", err)
		}
		n := 0
		for ; ; n++ {
			if _, err := r.Read(); err != nil {
				break
			}
		}
		d.Examples, d.Format = n, format(head)
	case ".parquet":
		d.Format = "Parquet"
	default:
		return d, errors.New("use a .jsonl, .json, .csv, .parquet, .txt or .md file, or a Hugging Face dataset such as tatsu-lab/alpaca")
	}
	if d.Format == "" {
		return d, errors.New("could not tell what is in this file")
	}
	return d, nil
}

func inspectJSON(f *os.File, ext string, d *Data) error {
	var first map[string]any
	d.Examples = 0
	if ext == ".json" {
		var rows []map[string]any
		if err := json.NewDecoder(f).Decode(&rows); err != nil {
			return fmt.Errorf("expected a JSON list of objects: %v", err)
		}
		if len(rows) > 0 {
			first = rows[0]
		}
		d.Examples = len(rows)
	} else {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" {
				continue
			}
			if d.Examples++; first == nil {
				if err := json.Unmarshal([]byte(l), &first); err != nil {
					return fmt.Errorf("line 1 is not a JSON object: %v", err)
				}
			}
		}
		if err := sc.Err(); err != nil {
			return err
		}
	}
	if d.Examples == 0 {
		return errors.New("the file has no examples")
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	if d.Format = format(keys); d.Format == "" {
		slices.Sort(keys)
		return fmt.Errorf("each example needs messages, prompt and completion, instruction and output, or text. These have: %s", strings.Join(keys, ", "))
	}
	return nil
}

// format names the layout of examples with these fields, or returns "".
func format(keys []string) string {
	has := func(names ...string) bool {
		for _, n := range names {
			if slices.Contains(keys, n) {
				return true
			}
		}
		return false
	}
	switch {
	case has("messages", "conversations", "conversation"):
		return "conversations"
	case has("prompt", "instruction", "question", "input", "query") && has("completion", "response", "output", "answer", "chosen"):
		return "questions and answers"
	case has("text", "content", "body"):
		return "text"
	}
	return ""
}

// Plan is one fine-tune.
type Plan struct {
	Base   models.Model
	Data   Data
	Epochs int
	MaxLen int
	Device config.Device
	Name   string           // of the new model
	Quant  engine.QuantType // of the file to make
}

// NewPlan fills in the usual choices.
func NewPlan(base models.Model, d Data, epochs int, dev config.Device) Plan {
	p := Plan{Base: base, Data: d, Epochs: epochs, MaxLen: 1024, Device: dev}
	stem := strings.TrimSuffix(filepath.Base(d.Spec), filepath.Ext(d.Spec))
	stem = strings.Trim(regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(stem, "-"), "-.")
	name := filepath.Base(base.Name) + "-" + cutTo(stem, 32)
	p.Name = name
	for i := 2; exists(filepath.Join(config.ModelsDir(), p.Name)) || exists(filepath.Join(Records(), p.Name)); i++ {
		p.Name = fmt.Sprintf("%s-%d", name, i)
	}
	p.Quant = engine.QuantTypes[4] // Q4_K_M
	if base.Params < 3e9 || base.Quant == "Q8_0" {
		p.Quant = engine.QuantTypes[0] // small models lose more to 4 bits
	}
	return p
}

func cutTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// GPUNeed estimates the GPU memory training takes: the weights in 4 bits, and
// room to work.
func (p Plan) GPUNeed() int64 { return int64(p.Base.Params)*6/10 + int64(p.MaxLen)<<20/2 + 900<<20 }

// RAMNeed estimates the memory merging takes, at 16 bits a weight.
func (p Plan) RAMNeed() int64 { return int64(p.Base.Params) * 5 / 2 }

// DiskNeed estimates the disk space used on the way.
func (p Plan) DiskNeed() int64 {
	n := int64(p.Base.Params) * 2 // the merged model, at 16 bits a weight
	if p.Base.Kind != models.HF {
		n *= 2 // and the GGUF file unpacked
	}
	return n + engine.DiskNeeded(models.Model{Kind: models.HF, Params: p.Base.Params}, []engine.QuantType{p.Quant})
}

// Record is saved next to the adapter.
type Record struct {
	Name    string    `json:"name"`
	Base    string    `json:"base"`
	Data    string    `json:"data"`
	Epochs  int       `json:"epochs"`
	MaxLen  int       `json:"max_len"`
	Before  *float64  `json:"loss_before,omitempty"`
	After   *float64  `json:"loss_after,omitempty"`
	Model   string    `json:"model"`
	Started time.Time `json:"started"`
	Took    string    `json:"took"`
}

type event struct {
	Event    string   `json:"event"`
	Message  string   `json:"message"`
	Step     int      `json:"step"`
	Of       int      `json:"of"`
	Epoch    int      `json:"epoch"`
	Loss     *float64 `json:"loss"`
	Seconds  float64  `json:"seconds"`
	Examples int      `json:"examples"`
	HeldOut  int      `json:"held_out"`
	Learned  int      `json:"learned"`
	Steps    int      `json:"steps"`
	Cut      int      `json:"cut"`
}

// Install sets up PyTorch and the training libraries.
func Install(ctx context.Context, j *jobs.Job) error {
	uv, err := fetch.UV(ctx, filepath.Join(config.DataDir(), "bin"), func(done, total int64) {
		j.Step(fmt.Sprintf("downloading uv, %s of %s", models.Bytes(done), models.Bytes(total)), -1)
	})
	if err != nil {
		return err
	}
	// PyTorch for NVIDIA GPUs, the standard one on a Mac, and the much smaller CPU one elsewhere.
	torch := []string{"pip", "install", "--python", python(), torchVersion}
	switch {
	case engine.NVIDIA():
		torch = append(torch, "--index-url", "https://download.pytorch.org/whl/cu128")
	case runtime.GOOS != "darwin":
		torch = append(torch, "--index-url", "https://download.pytorch.org/whl/cpu")
	}
	steps := [][]string{
		{"venv", "-q", "--python", "3.12", Dir()},
		torch,
		append([]string{"pip", "install", "--python", python()}, libraries...),
	}
	for i, s := range steps {
		j.Step("installing the training tools, a few GB the first time", float64(i)/float64(len(steps)))
		if i == 0 && exists(python()) {
			continue
		}
		var err error
		for try := 1; try <= 3; try++ { // the files are big, and downloads time out
			if err = run(ctx, func(l string) { j.Logf(l) }, uv, s...); err == nil || ctx.Err() != nil {
				break
			}
			j.Logf(fmt.Sprintf("attempt %d failed, trying again", try))
		}
		if err != nil {
			return fmt.Errorf("installing the training tools failed: %w", err)
		}
	}
	return os.WriteFile(marker(), []byte(time.Now().Format(time.RFC3339)+"\n"+torchVersion+" "+strings.Join(libraries, " ")+"\n"), 0o644)
}

func run(ctx context.Context, line func(string), name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1", "TOKENIZERS_PARALLELISM=false", "HF_HUB_DISABLE_TELEMETRY=1", "UV_HTTP_TIMEOUT=300")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	done, err := proc.Spawn(cmd)
	if err != nil {
		return err
	}
	var tail []string
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			l := strings.TrimRight(sc.Text(), " \r")
			if tail = append(tail, l); len(tail) > 8 {
				tail = tail[1:]
			}
			line(l)
		}
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case err = <-done:
	case <-ctx.Done():
		proc.Terminate(cmd, done)
		<-read
		return ctx.Err()
	}
	<-read
	if err != nil {
		return fmt.Errorf("%w\n%s", err, strings.Join(tail, "\n"))
	}
	return nil
}

// Run trains, then converts the result. hold is called once training starts
// needing the GPU, and the function it returns once it is done with it.
func Run(ctx context.Context, j *jobs.Job, p Plan, hold func(context.Context) (func(), error)) (Record, error) {
	rec := Record{Name: p.Name, Base: p.Base.Path, Data: p.Data.Spec, Epochs: p.Epochs, MaxLen: p.MaxLen, Started: time.Now()}
	if !Ready() {
		if err := Install(ctx, j); err != nil {
			return rec, err
		}
	}
	work := filepath.Join(config.CacheDir(), "finetune", p.Name)
	keep := filepath.Join(Records(), p.Name)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return rec, err
	}
	defer os.RemoveAll(work) // the merged model, which is as big as the original
	defer func() {
		if ctx.Err() != nil || rec.Model == "" {
			os.RemoveAll(keep)
		}
	}()
	if err := os.WriteFile(filepath.Join(work, "train.py"), script, 0o644); err != nil {
		return rec, err
	}
	release, err := hold(ctx)
	if err != nil {
		return rec, err
	}
	defer func() { release() }()

	dev, data := "cuda", p.Data.Spec
	if p.Device == config.CPU || !engine.NVIDIA() {
		dev = "cpu" // 4-bit training needs CUDA; on a Mac it runs on the processor
	}
	if p.Data.Path != "" {
		data = p.Data.Path
	}
	merged := filepath.Join(work, "model")
	share := 0.9 // of the progress bar; the rest is converting
	var failure string
	var lastLog time.Time
	// The libraries print a lot (progress bars, compiler warnings), so their output goes to a
	// file next to the work folder, kept after the run, and the job log gets the events.
	logPath := work + ".log"
	logFile, lerr := os.Create(logPath)
	if lerr == nil {
		defer logFile.Close()
	}
	err = run(ctx, func(l string) {
		if logFile != nil {
			fmt.Fprintln(logFile, l)
		}
		var e event
		if !strings.HasPrefix(l, "{") || json.Unmarshal([]byte(l), &e) != nil {
			return
		}
		switch e.Event {
		case "status":
			j.Step(e.Message, -1)
			j.Logf(e.Message)
		case "error":
			failure = e.Message
		case "plan":
			s := fmt.Sprintf("%d examples, %d tokens to learn from, %d steps", e.Examples, e.Learned, e.Steps)
			if e.HeldOut > 0 {
				s += fmt.Sprintf("; %d pieces kept aside to check progress", e.HeldOut)
			}
			if e.Cut > 0 {
				s += fmt.Sprintf("; %d examples were cut at %d tokens", e.Cut, p.MaxLen)
			}
			j.Logf(s)
		case "eval":
			if e.Loss == nil {
				return
			}
			if e.Epoch == 0 {
				rec.Before = e.Loss
				j.Logf(fmt.Sprintf("before training: loss %.3f on the examples kept aside", *e.Loss))
			} else {
				rec.After = e.Loss
				j.Logf(fmt.Sprintf("after pass %d: loss %.3f", e.Epoch, *e.Loss))
			}
		case "step":
			left := time.Duration(e.Seconds/float64(e.Step)*float64(e.Of-e.Step)) * time.Second
			msg := fmt.Sprintf("training, step %d of %d", e.Step, e.Of)
			if e.Loss != nil {
				msg += fmt.Sprintf(", loss %.3f", *e.Loss)
			}
			if e.Step >= 3 {
				msg += ", about " + roughly(left) + " left"
			}
			j.Step(msg, share*float64(e.Step)/float64(e.Of))
			if time.Since(lastLog) > 10*time.Second || e.Step == e.Of {
				lastLog = time.Now()
				j.Logf(msg)
			}
		case "done":
			j.Logf("training finished")
		}
	}, python(), filepath.Join(work, "train.py"), "--base", p.Base.Path, "--data", data, "--out", merged, "--adapter", keep,
		"--epochs", fmt.Sprint(p.Epochs), "--max-len", fmt.Sprint(p.MaxLen), "--device", dev)
	release()
	release = func() {}
	if ctx.Err() != nil {
		return rec, ctx.Err()
	}
	if failure != "" {
		return rec, fmt.Errorf("%s\n(the full output is in %s)", failure, logPath)
	}
	if err != nil {
		return rec, fmt.Errorf("training stopped: %w\n(the full output is in %s)", err, logPath)
	}

	// Into the library, through the same steps as any downloaded model.
	src := models.Model{Path: merged, Name: p.Name, Kind: models.HF, Format: "safetensors", Params: p.Base.Params}
	if err := engine.Quantize(ctx, j, src, []engine.QuantType{p.Quant}); err != nil {
		return rec, err
	}
	rec.Model = engine.QuantPath(src, p.Quant)
	rec.Took = time.Since(rec.Started).Round(time.Second).String()
	if err := config.WriteJSON(filepath.Join(keep, "finetune.json"), rec); err != nil {
		return rec, err
	}
	j.Result(rec.Summary())
	return rec, nil
}

func roughly(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()+0.5))
	}
	return fmt.Sprintf("%.1f hours", d.Hours())
}

// Summary says how it went, in one line.
func (r Record) Summary() string {
	s := "saved as " + filepath.Base(r.Model)
	if r.Before != nil && r.After != nil {
		change := "no better"
		if d := 1 - *r.After / *r.Before; d > 0 {
			change = fmt.Sprintf("%.0f%% lower", math.Floor(d*100)) // never rounds up to a perfect 100
		} else if d < 0 {
			change = "higher, so it learned little that carries over"
		}
		s = fmt.Sprintf("loss on unseen examples %.2f → %.2f, %s; ", *r.Before, *r.After, change) + s
	}
	return s
}
