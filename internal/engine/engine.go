// Package engine drives a local llama.cpp build: serving, converting,
// quantizing and benchmarking models.
package engine

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/fetch"
	"github.com/Akshat030307/joypad/internal/models"
)

// Root is the llama.cpp source, for the converter: a checkout named by JOYPAD_LLAMA_CPP,
// else the one scripts/setup.sh made, else the part of the release source the app downloads
// when it first converts a model.
func Root() string {
	if p := os.Getenv("JOYPAD_LLAMA_CPP"); p != "" {
		return p
	}
	if d := filepath.Join(config.DataDir(), "llama.cpp"); exists(filepath.Join(d, "convert_hf_to_gguf.py")) {
		return d
	}
	return filepath.Join(engineDir(), "source-"+Tag)
}

func tool(name string) string { return filepath.Join(Bin(), exe(name)) }

// python runs llama.cpp's converter. The fine-tuning tools carry everything it needs, so they
// stand in when the converter's own environment was never set up.
func python() string {
	p := fetch.VenvPython(filepath.Join(config.DataDir(), "venv"))
	if t := fetch.VenvPython(filepath.Join(config.DataDir(), "train")); !exists(p) && exists(t) {
		return t
	}
	return p
}

// ErrMissing means there is no engine yet; `joypad setup` downloads one.
var ErrMissing = errors.New("the llama.cpp engine is not installed")

// Check reports what is missing from the installation.
func Check() error {
	if !exists(tool("llama-server")) {
		return ErrMissing
	}
	for _, t := range []string{"llama-quantize", "llama-bench", "llama-perplexity"} {
		if !exists(tool(t)) {
			return fmt.Errorf("%s is missing from %s; run `joypad setup` to download the engine again", exe(t), Bin())
		}
	}
	return nil
}

// The two source files the app reads its lists of architectures from, as of Tag, for when
// there is no source on disk.
//
//go:embed llamacpp/llama-arch.cpp
var archSource []byte

//go:embed llamacpp/conversion_init.py
var conversionSource []byte

// sourceFile reads a llama.cpp source file, or the embedded copy.
func sourceFile(rel string, embedded []byte) []byte {
	if b, err := os.ReadFile(filepath.Join(Root(), rel)); err == nil {
		return b
	}
	return embedded
}

var archRe = regexp.MustCompile(`^\s+"([A-Za-z0-9_]+)":\s*"`)

// SupportedArchs reads the architectures the converter handles from its source.
func SupportedArchs() map[string]bool {
	out := map[string]bool{}
	b := sourceFile(filepath.Join("conversion", "__init__.py"), conversionSource)
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(l, "TEXT_MODEL_MAP"):
			in = true
		case in && strings.HasPrefix(l, "}"):
			return out
		case in:
			if m := archRe.FindStringSubmatch(l); m != nil {
				out[m[1]] = true
			}
		}
	}
	return out
}

var ggufArchRe = regexp.MustCompile(`\{\s*LLM_ARCH_\w+,\s*"([^"(]+)"`)

// GGUFArchs reads the architectures the engine can run from its source.
func GGUFArchs() map[string]bool {
	out := map[string]bool{}
	b := sourceFile(filepath.Join("src", "llama-arch.cpp"), archSource)
	for _, m := range ggufArchRe.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
	}
	return out
}

// RAM returns the installed and the available memory in bytes; see the sys_*.go files.
func RAM() (total, free int64) { return ram() }

// GPU is a snapshot from nvidia-smi.
type GPU struct {
	Name        string
	Total, Used int64 // usable bytes
	Util        int
}

func (g GPU) Free() int64 { return g.Total - g.Used }

// QueryGPU returns the GPU models can use, or a zero GPU if there is none.
func QueryGPU() GPU { return queryGPU() }

// queryNVIDIA returns the first NVIDIA GPU, or a zero GPU if there is none.
func queryNVIDIA() GPU {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.free,memory.used,utilization.gpu", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return GPU{}
	}
	f := strings.Split(strings.SplitN(strings.TrimSpace(string(b)), "\n", 2)[0], ", ")
	if len(f) < 4 {
		return GPU{}
	}
	n := func(s string) int64 { v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return v }
	// The driver keeps some memory for itself, so the advertised total is more than programs can get.
	return GPU{Name: strings.TrimPrefix(f[0], "NVIDIA "), Total: (n(f[1]) + n(f[2])) << 20, Used: n(f[2]) << 20, Util: int(n(f[3]))}
}

// Holder is a process with memory on the GPU.
type Holder struct {
	PID  int
	Name string
	Used int64
}

func (h Holder) String() string {
	return fmt.Sprintf("%s (process %d) holds %s of GPU memory", h.Name, h.PID, models.Bytes(h.Used))
}

// GPUHolders lists the processes computing on the GPU, largest first.
func GPUHolders() []Holder {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-compute-apps=pid,used_memory,process_name", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	return parseHolders(string(b))
}

func parseHolders(s string) (hs []Holder) {
	for _, l := range strings.Split(s, "\n") {
		f := strings.SplitN(strings.TrimSpace(l), ", ", 3)
		if len(f) < 3 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		mb, _ := strconv.ParseInt(f[1], 10, 64) // "[N/A]" on some systems
		if err == nil {
			hs = append(hs, Holder{pid, filepath.Base(f[2]), mb << 20})
		}
	}
	slices.SortFunc(hs, func(a, b Holder) int { return int((b.Used - a.Used) >> 20) })
	return hs
}

// gpuMemory returns the VRAM used by one process.
func gpuMemory(pid int) int64 {
	for _, h := range GPUHolders() {
		if h.PID == pid {
			return h.Used
		}
	}
	return 0
}

// Others lists the processes on the GPU that are not ours.
func (e *Engine) Others() []Holder {
	hs := GPUHolders()
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.DeleteFunc(hs, func(h Holder) bool {
		for _, s := range e.servers {
			if s.cmd.Process.Pid == h.PID {
				return true
			}
		}
		return false
	})
}

// FreeDisk returns the bytes available to the user at dir or its nearest parent.
func FreeDisk(dir string) int64 {
	for {
		if n, ok := freeAt(dir); ok {
			return n
		}
		parent := filepath.Dir(dir)
		if parent == dir || dir == "." {
			return 0
		}
		dir = parent
	}
}

// Engine owns the running servers.
type Engine struct {
	mu       sync.Mutex // guards the fields below and Server.users
	servers  map[string]*Server
	reserved string
	freed    chan struct{} // closed and replaced when a server becomes free

	loading chan struct{} // holds a token while a load or reservation is being set up
}

func New() *Engine {
	return &Engine{servers: map[string]*Server{}, freed: make(chan struct{}), loading: make(chan struct{}, 1)}
}

// ErrBusy is returned while a benchmark or tuning has the engine to itself.
var ErrBusy = errors.New("a benchmark or tuning is running; wait for it or cancel it in /jobs")

// lock makes the caller the only one loading, until it calls unlock.
func (e *Engine) lock(ctx context.Context) (unlock func(), err error) {
	select {
	case e.loading <- struct{}{}:
		return func() { <-e.loading }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// retire removes the servers picked by drop and stops them, first waiting for
// the requests they are working on.
func (e *Engine) retire(ctx context.Context, drop func(path string, s *Server) bool) error {
	for {
		e.mu.Lock()
		var stop []*Server
		using := false
		for p, s := range e.servers {
			switch {
			case !drop(p, s) && s.Alive():
			case s.users > 0 && s.Alive():
				using = true
			default:
				stop = append(stop, s)
				delete(e.servers, p)
			}
		}
		freed := e.freed
		e.mu.Unlock()
		for _, s := range stop {
			s.Stop()
		}
		if !using {
			return nil
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// hold marks s as in use until the returned function is called. The caller has e.mu.
func (e *Engine) hold(s *Server) func() {
	s.users++
	return sync.OnceFunc(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if s.users--; s.users == 0 {
			close(e.freed)
			e.freed = make(chan struct{})
		}
	})
}

// Load returns a ready server for m, unloading every model not listed in keep
// once its requests are done. The server stays loaded at least until release.
func (e *Engine) Load(ctx context.Context, m models.Model, ctxSize int, dev config.Device, keep ...string) (s *Server, release func(), err error) {
	unlock, err := e.lock(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	if e.Busy() {
		return nil, nil, ErrBusy
	}
	o := Options{ctxSize, dev, TuningFor(m, dev)}
	err = e.retire(ctx, func(p string, s *Server) bool {
		if p == m.Path {
			return s.Opts != o
		}
		return !slices.Contains(keep, p)
	})
	if err != nil {
		return nil, nil, err
	}
	e.mu.Lock()
	s = e.servers[m.Path]
	e.mu.Unlock()
	if s == nil {
		if s, err = start(ctx, m, o); err != nil {
			return nil, nil, err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.servers[m.Path] = s
	return s, e.hold(s), nil
}

// Loaded returns the paths of the models in memory.
func (e *Engine) Loaded() (paths []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for p, s := range e.servers {
		if s.Alive() {
			paths = append(paths, p)
		}
	}
	return
}

// Unload stops every server, in use or not.
func (e *Engine) Unload() {
	e.mu.Lock()
	old := e.servers
	e.servers = map[string]*Server{}
	e.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range old {
		wg.Add(1)
		go func() { defer wg.Done(); s.Stop() }()
	}
	wg.Wait()
}

// Reserve unloads everything, after the requests in progress, and blocks loads
// until release is called.
func (e *Engine) Reserve(ctx context.Context, who string) (release func(), err error) {
	unlock, err := e.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if e.Busy() {
		return nil, ErrBusy
	}
	if err := e.retire(ctx, func(string, *Server) bool { return true }); err != nil {
		return nil, err
	}
	set := func(s string) { e.mu.Lock(); e.reserved = s; e.mu.Unlock() }
	set(who)
	return func() { set("") }, nil
}

// Busy reports whether the engine is reserved.
func (e *Engine) Busy() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.reserved != "" }
