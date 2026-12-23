package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/proc"
)

// Server is one llama-server process holding one model.
type Server struct {
	Model     models.Model
	Opts      Options
	Ctx       int // context per conversation the server actually allocated
	LoadTime  time.Duration
	GPULayers int // layers on the GPU, -1 if unknown
	Layers    int

	cmd     *exec.Cmd
	done    <-chan error
	dead    chan struct{}
	url     string
	key     string
	logPath string
	stop    sync.Once
	users   int // requests in progress, guarded by Engine.mu
}

var offloadRe = regexp.MustCompile(`offloaded (\d+)/(\d+) layers to GPU`)

// device returns the flags and extra environment that make any of the engine's
// tools run where d says. Hiding the GPU keeps even the driver's own 80 MB off it.
func device(d config.Device, layers string) (args, env []string) {
	if d == config.CPU {
		return []string{"-ngl", "0", "-dev", "none"}, []string{"CUDA_VISIBLE_DEVICES="}
	}
	return []string{"-ngl", layers}, nil
}

// Options are the choices a server is started with.
type Options struct {
	Ctx    int
	Device config.Device
	Tuning Tuning
}

func start(ctx context.Context, m models.Model, o Options) (*Server, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	s := &Server{Model: m, Opts: o, GPULayers: -1, key: hex.EncodeToString(secret),
		url: fmt.Sprintf("http://127.0.0.1:%d", port), dead: make(chan struct{})}

	dir := filepath.Join(config.CacheDir(), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s.logPath = filepath.Join(dir, fmt.Sprintf("server-%d.log", port))
	logf, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()

	c := o.Ctx
	if t := o.Tuning.Ctx; t > 0 {
		c = min(c, t)
	}
	if m.CtxTrain > 0 && int64(c) > m.CtxTrain {
		c = int(m.CtxTrain)
	}
	s.cmd = exec.Command(tool("llama-server"), "-m", m.Path, "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"-c", strconv.Itoa(c), "-np", "1", "--no-ui", "--jinja", "--alias", m.ID(),
		"-lv", "4") // the GPU/CPU split is only logged at this level
	layers, fit := "auto", "on"
	if o.Device == config.GPU {
		layers, fit = "all", "off"
	}
	split, env := device(o.Device, layers)
	s.cmd.Args = append(append(s.cmd.Args, split...), "--fit", fit, "--fit-target", "384")
	s.cmd.Args = append(s.cmd.Args, o.Tuning.flags()...)
	// The key goes through the environment so it does not show up in ps.
	s.cmd.Env = append(append(os.Environ(), env...), "LLAMA_API_KEY="+s.key)
	s.cmd.Stdout, s.cmd.Stderr = logf, logf
	began := time.Now()
	exit, err := proc.Spawn(s.cmd)
	if err != nil {
		return nil, err
	}
	waited := make(chan error, 1)
	s.done = waited
	go func() { waited <- <-exit; close(s.dead) }()

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Stop()
			return nil, ctx.Err()
		case <-s.dead:
			err := fmt.Errorf("the engine could not load %s:\n%s", m.Name, s.failure())
			if o.Device == config.GPU && s.outOfMemory() {
				err = &NoRoomError{Model: m.Name, Need: o.Tuning.Need(m, c), GPU: QueryGPU(), Holders: GPUHolders()}
			}
			os.Remove(s.logPath)
			return nil, err
		case <-tick.C:
		}
		resp, err := http.Get(s.url + "/health")
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			break
		}
	}
	s.LoadTime = time.Since(began)
	s.inspect()
	if o.Device == config.GPU && s.GPULayers == 0 {
		s.Stop()
		return nil, errors.New("the engine found no GPU it can use. With an NVIDIA GPU, run `joypad setup --gpu` to get the GPU engine, or choose CPU only with ctrl+g")
	}
	return s, nil
}

// inspect fills in what the server decided about context size and offloading.
func (s *Server) inspect() {
	if b, err := os.ReadFile(s.logPath); err == nil {
		if all := offloadRe.FindAllSubmatch(b, -1); len(all) > 0 {
			last := all[len(all)-1]
			s.GPULayers, _ = strconv.Atoi(string(last[1]))
			s.Layers, _ = strconv.Atoi(string(last[2]))
		}
	}
	if s.GPULayers < 0 && (s.Opts.Device == config.CPU || gpuMemory(s.cmd.Process.Pid) == 0) {
		s.GPULayers = 0 // builds without GPU support do not log a split
	}
	req, _ := http.NewRequest("GET", s.url+"/props", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		defer resp.Body.Close()
		var p struct {
			Settings struct {
				NCtx int `json:"n_ctx"`
			} `json:"default_generation_settings"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&p)
		s.Ctx = p.Settings.NCtx
	}
}

func (s *Server) outOfMemory() bool {
	b, _ := os.ReadFile(s.logPath)
	return bytes.Contains(b, []byte("out of memory")) || bytes.Contains(b, []byte("unable to allocate CUDA"))
}

// Place says where the model runs.
func (s *Server) Place() string {
	switch {
	case s.GPULayers < 0:
		return ""
	case s.GPULayers == 0:
		return "on CPU"
	case s.GPULayers >= s.Layers:
		return "all on GPU"
	}
	return fmt.Sprintf("%d/%d layers on GPU", s.GPULayers, s.Layers)
}

// NoRoomError means a model that must run on the GPU alone did not fit.
type NoRoomError struct {
	Model   string
	Need    int64
	GPU     GPU
	Holders []Holder
}

func (e *NoRoomError) Error() string {
	s := fmt.Sprintf("%s does not fit on the GPU: it needs about %s and %s is free.", e.Model, models.Bytes(e.Need), models.Bytes(e.GPU.Free()))
	for _, h := range e.Holders {
		if h.Used >= 256<<20 {
			s += "\n" + h.String() + "."
		}
	}
	return s
}

// failure extracts the useful lines of the log after a crash.
func (s *Server) failure() string {
	b, _ := os.ReadFile(s.logPath)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var errs []string
	for _, l := range lines {
		if low := strings.ToLower(l); strings.Contains(low, "error") || strings.Contains(low, "failed") {
			errs = append(errs, l)
		}
	}
	if len(errs) == 0 {
		errs = lines
	}
	return strings.Join(errs[max(0, len(errs)-4):], "\n")
}

func (s *Server) Alive() bool {
	select {
	case <-s.dead:
		return false
	default:
		return true
	}
}

// Stop ends the process and removes its log.
func (s *Server) Stop() {
	s.stop.Do(func() {
		if s.Alive() {
			proc.Terminate(s.cmd, s.done)
		}
		os.Remove(s.logPath)
	})
}

// Memory returns the VRAM and RAM held by the process.
func (s *Server) Memory() (vram, ram int64) {
	pid := s.cmd.Process.Pid
	return gpuMemory(pid), processRAM(pid)
}

// Message is one chat turn.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	Reasoning string     `json:"reasoning_content,omitempty"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	ToolID    string     `json:"tool_call_id,omitempty"` // set on role "tool"
}

// ToolCall is a model's request to run a tool. Arguments is JSON text.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Delta is a piece of streamed output.
type Delta struct{ Text, Thinking string }

// Stats describes a finished generation.
type Stats struct {
	PromptTokens, Tokens int
	TTFT                 time.Duration
	PromptTPS, TPS       float64
	Truncated            bool // hit the token limit
	Calls                []ToolCall
}

// Generate streams a reply. Base models get the conversation text to continue,
// because wrapping it in a chat template they never saw produces nonsense.
// tools is an OpenAI-style tool list, or nil.
func (s *Server) Generate(ctx context.Context, c config.Config, msgs []Message, tools any, on func(Delta)) (Stats, error) {
	body := map[string]any{"stream": true, "temperature": c.Temperature, "top_p": c.TopP, "top_k": c.TopK, "max_tokens": c.MaxTokens}
	path := "/v1/chat/completions"
	if s.Model.Kind == models.Base {
		path = "/v1/completions"
		var sb strings.Builder
		for _, m := range msgs {
			sb.WriteString(m.Content)
		}
		body["prompt"] = sb.String()
	} else {
		if c.System != "" {
			msgs = append([]Message{{Role: "system", Content: c.System}}, msgs...)
		}
		body["messages"] = msgs
		if tools != nil {
			body["tools"] = tools
		}
		if c.Thinking == "on" || c.Thinking == "off" {
			body["chat_template_kwargs"] = map[string]any{"enable_thinking": c.Thinking == "on"}
		}
	}
	return s.stream(ctx, path, body, on)
}

func (s *Server) stream(ctx context.Context, path string, body map[string]any, on func(Delta)) (Stats, error) {
	var st Stats
	b, err := json.Marshal(body)
	if err != nil {
		return st, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.url+path, bytes.NewReader(b))
	if err != nil {
		return st, err
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	began := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return st, s.explain(ctx, err)
	}
	defer resp.Body.Close()

	type apiError struct {
		Message string `json:"message"`
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error apiError }
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			return st, errors.New(e.Error.Message)
		}
		return st, fmt.Errorf("engine returned %s: %s", resp.Status, raw)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	finished := false
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			finished = true
			break
		}
		var ch struct {
			Error   *apiError `json:"error"`
			Choices []struct {
				Text  string `json:"text"`
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
					Calls     []struct {
						Index int `json:"index"`
						ToolCall
					} `json:"tool_calls"`
				} `json:"delta"`
				Finish string `json:"finish_reason"`
			} `json:"choices"`
			Timings *struct {
				PromptN   int     `json:"prompt_n"`
				PromptTPS float64 `json:"prompt_per_second"`
				PredN     int     `json:"predicted_n"`
				PredTPS   float64 `json:"predicted_per_second"`
			} `json:"timings"`
		}
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if ch.Error != nil {
			return st, errors.New(ch.Error.Message)
		}
		for _, c := range ch.Choices {
			d := Delta{Text: c.Delta.Content + c.Text, Thinking: c.Delta.Reasoning}
			if d.Text != "" || d.Thinking != "" {
				if st.TTFT == 0 {
					st.TTFT = time.Since(began)
				}
				on(d)
			}
			for _, p := range c.Delta.Calls { // each call arrives in pieces
				if p.Index < 0 || p.Index > 32 {
					continue
				}
				for len(st.Calls) <= p.Index {
					st.Calls = append(st.Calls, ToolCall{Type: "function"})
				}
				call := &st.Calls[p.Index]
				if p.ID != "" {
					call.ID = p.ID
				}
				call.Function.Name += p.Function.Name
				call.Function.Arguments += p.Function.Arguments
			}
			st.Truncated = st.Truncated || c.Finish == "length"
		}
		if t := ch.Timings; t != nil {
			st.PromptTokens, st.PromptTPS, st.Tokens, st.TPS = t.PromptN, t.PromptTPS, t.PredN, t.PredTPS
		}
	}
	if err := sc.Err(); err != nil {
		return st, s.explain(ctx, err)
	}
	if !finished {
		return st, s.explain(ctx, io.ErrUnexpectedEOF)
	}
	return st, nil
}

// explain replaces a connection error with the reason the server went away.
func (s *Server) explain(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case <-s.dead:
		return fmt.Errorf("the engine stopped unexpectedly:\n%s", s.failure())
	case <-time.After(300 * time.Millisecond):
		return err
	}
}

// Forward passes a client's request on to the model, streaming the answer back.
func (s *Server) Forward(w http.ResponseWriter, r *http.Request) {
	to, _ := url.Parse(s.url)
	p := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(to)
			r.Out.Header.Del("X-Api-Key")
			r.Out.Header.Del("Origin") // else the engine lets that web page read the answer
			r.Out.Header.Set("Authorization", "Bearer "+s.key)
		},
		ModifyResponse: func(r *http.Response) error {
			for h := range r.Header {
				if strings.HasPrefix(h, "Access-Control-") {
					r.Header.Del(h)
				}
			}
			return nil
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	p.ServeHTTP(w, r)
}
