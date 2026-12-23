// Package api lets other programs on this computer use the models, through the
// same HTTP interface OpenAI and Anthropic clients speak.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

// Current is the name that always means the model chosen in the app.
const Current = "joypad"

const maxBody = 64 << 20

// Key returns the key clients must send, creating it the first time. Without
// one, any web page open in a browser could reach the models.
func Key() (string, error) {
	p := filepath.Join(config.ConfigDir(), "api-key")
	if b, err := os.ReadFile(p); err == nil {
		if k := strings.TrimSpace(string(b)); len(k) >= 16 {
			return k, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	if err := os.MkdirAll(config.ConfigDir(), 0o755); err != nil {
		return "", err
	}
	k := "pg-" + hex.EncodeToString(b)
	return k, os.WriteFile(p, []byte(k+"\n"), 0o600)
}

// URL is the address clients use.
func URL(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/v1", port) }

// Entry is a model under the name clients use for it.
type Entry struct {
	ID    string
	Model models.Model
}

// Entries names every model that can generate text.
func Entries(ms []models.Model) (out []Entry) {
	seen := map[string]int{Current: 1}
	for _, m := range ms {
		if !m.Runnable() {
			continue
		}
		id := m.ID()
		if seen[id]++; seen[id] > 1 {
			id = fmt.Sprintf("%s-%d", id, seen[id])
		}
		out = append(out, Entry{id, m})
	}
	return
}

// State is what the server needs to know about the app.
type State struct {
	Models  []models.Model
	Current string // path of the chosen model
	Context int
	Device  config.Device
}

// Server answers requests until it is closed.
type Server struct {
	Log func(string) // called for every request, may be nil

	eng    *engine.Engine
	key    string
	mu     sync.Mutex
	st     State
	active atomic.Int32
	http   *http.Server
}

// Start listens on this computer only.
func Start(eng *engine.Engine, port int, st State, log func(string)) (*Server, error) {
	key, err := Key()
	if err != nil {
		return nil, fmt.Errorf("reading the API key: %w", err)
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("port %d is taken, perhaps by another copy of joypad. Set api_port in config.json to use a different one", port)
	}
	if err != nil {
		return nil, err
	}
	s := &Server{eng: eng, key: key, st: st, Log: log}
	ctx, cancel := context.WithCancel(context.Background())
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	s.http.RegisterOnShutdown(cancel)
	go func() { _ = s.http.Serve(l) }()
	return s, nil
}

// Set updates what the server knows.
func (s *Server) Set(st State) { s.mu.Lock(); s.st = st; s.mu.Unlock() }

// Active is the number of requests being answered.
func (s *Server) Active() int { return int(s.active.Load()) }

// Close stops listening and cuts off requests in progress.
func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.http.Shutdown(ctx) != nil {
		_ = s.http.Close()
	}
}

func fail(w http.ResponseWriter, code int, kind, format string, args ...any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": fmt.Sprintf(format, args...), "type": kind, "code": kind}})
}

func (s *Server) allowed(r *http.Request) bool {
	got := r.Header.Get("X-Api-Key")
	if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		got = b
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.key)) == 1
}

// generate lists the paths that are passed on to a model.
var generate = []string{"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/messages", "/v1/messages/count_tokens"}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.allowed(r) {
		fail(w, http.StatusUnauthorized, "invalid_api_key", "missing or wrong API key; run: joypad api")
		return
	}
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
		s.list(w, st)
	case r.Method == http.MethodPost && slices.Contains(generate, r.URL.Path):
		s.active.Add(1)
		defer s.active.Add(-1)
		s.pass(w, r, st)
	default:
		fail(w, http.StatusNotFound, "not_found", "%s %s is not available here", r.Method, r.URL.Path)
	}
}

func (s *Server) list(w http.ResponseWriter, st State) {
	type entry struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Owner   string `json:"owned_by"`
		Name    string `json:"name"`
		Size    int64  `json:"size,omitempty"`
		Context int64  `json:"context"`
		Loaded  bool   `json:"loaded"`
		Current bool   `json:"current"`
	}
	loaded := s.eng.Loaded()
	out := []entry{}
	for _, e := range Entries(st.Models) {
		c := int64(st.Context)
		if t := engine.TuningFor(e.Model, st.Device).Ctx; t > 0 {
			c = min(c, int64(t))
		}
		if e.Model.CtxTrain > 0 {
			c = min(c, e.Model.CtxTrain)
		}
		out = append(out, entry{e.ID, "model", e.Model.ModTime.Unix(), "local", strings.TrimSpace(e.Model.Name + " " + e.Model.Quant), e.Model.Size, c,
			slices.Contains(loaded, e.Model.Path), e.Model.Path == st.Current})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}

// find returns the model a client asked for.
func find(st State, name string) (Entry, error) {
	es := Entries(st.Models)
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == Current {
		for _, e := range es {
			if e.Model.Path == st.Current {
				return e, nil
			}
		}
		return Entry{}, errors.New("no model is chosen in joypad; choose one there, or name one from /v1/models")
	}
	var close []Entry
	for _, e := range es {
		if e.ID == name {
			return e, nil
		}
		if strings.HasPrefix(e.ID, name+":") {
			close = append(close, e)
		}
	}
	if len(close) == 1 {
		return close[0], nil
	}
	return Entry{}, fmt.Errorf("there is no model called %q; /v1/models lists them", name)
}

// pass loads the model a request names and hands the request to it.
func (s *Server) pass(w http.ResponseWriter, r *http.Request, st State) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "could not read the request: %v", err)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request_error", "the request is not valid JSON: %v", err)
		return
	}
	e, err := find(st, req.Model)
	if err != nil {
		fail(w, http.StatusNotFound, "model_not_found", "%v", err)
		return
	}
	began := time.Now()
	srv, release, err := s.eng.Load(r.Context(), e.Model, st.Context, st.Device)
	if err != nil {
		if r.Context().Err() != nil {
			return // the client went away
		}
		if errors.Is(err, engine.ErrBusy) {
			w.Header().Set("Retry-After", "30")
			fail(w, http.StatusServiceUnavailable, "busy", "%v", err)
			return
		}
		fail(w, http.StatusInternalServerError, "load_failed", "%v", err)
		return
	}
	defer release()
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	srv.Forward(w, r)
	if s.Log != nil {
		s.Log(fmt.Sprintf("%s  %s  %s  %.1fs", began.Format("15:04:05"), r.URL.Path, e.ID, time.Since(began).Seconds()))
	}
}
