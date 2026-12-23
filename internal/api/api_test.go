package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

// TestMain doubles as a stand-in for llama-server: it answers with its model
// name, after waiting for as long as the prompt says.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ENGINE") == "" {
		os.Exit(m.Run())
	}
	arg := func(name string) string {
		for i, a := range os.Args {
			if a == name {
				return os.Args[i+1]
			}
		}
		return ""
	}
	fmt.Println("offloaded 5/9 layers to GPU")
	http.HandleFunc("/health", func(http.ResponseWriter, *http.Request) {})
	http.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+os.Getenv("LLAMA_API_KEY") || r.Header.Get("Origin") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var req struct{ Wait int }
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		fmt.Fprint(w, "start ")
		w.(http.Flusher).Flush()
		time.Sleep(time.Duration(req.Wait) * time.Millisecond)
		fmt.Fprint(w, arg("--alias"))
	})
	_ = http.ListenAndServe(net.JoinHostPort("127.0.0.1", arg("--port")), nil)
}

func setup(t *testing.T) (*Server, *engine.Engine, string) {
	t.Helper()
	dir := t.TempDir()
	for _, v := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(v, dir)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "build", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(bin, "llama-server")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	if err := os.Symlink(self, fake); err != nil {
		// Windows allows symlinks only in developer mode; a copy works as well.
		b, rerr := os.ReadFile(self)
		if rerr != nil || os.WriteFile(fake, b, 0o755) != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JOYPAD_LLAMA_CPP", dir)
	t.Setenv("FAKE_ENGINE", "1")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	ms := []models.Model{{Path: "/a", Name: "Alpha", Quant: "Q4", Kind: models.Chat}, {Path: "/b", Name: "Beta", Quant: "Q8", Kind: models.Chat},
		{Path: "/b2", Name: "Beta", Quant: "Q8", Kind: models.Chat}, {Path: "/c", Name: "Raw", Kind: models.HF}}
	eng := engine.New()
	s, err := Start(eng, port, State{Models: ms, Current: "/b", Context: 4096, Device: config.Auto}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); eng.Unload() })
	if _, err := Start(eng, port, State{}, nil); err == nil || !strings.Contains(err.Error(), "is taken") {
		t.Error("second server on the same port:", err)
	}
	return s, eng, URL(port)
}

func ask(ctx context.Context, t *testing.T, s *Server, method, url, body string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if s != nil {
		req.Header.Set("Authorization", "Bearer "+s.key)
		req.Header.Set("Origin", "http://evil.example")
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error(), nil
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b), r.Header
}

func TestRequests(t *testing.T) {
	s, _, url := setup(t)
	ctx := context.Background()
	chat := url + "/chat/completions"
	if c, _, _ := ask(ctx, t, nil, "GET", url+"/models", ""); c != 401 {
		t.Error("no key:", c)
	}
	if c, b, _ := ask(ctx, t, s, "GET", url+"/models", ""); c != 200 || strings.Count(b, `"object":"model"`) != 3 || !strings.Contains(b, `"beta:q8-2"`) {
		t.Error(c, b)
	}
	for _, x := range []struct {
		model, want string
		code        int
	}{{"alpha:q4", "start alpha:q4", 200}, {"Alpha", "start alpha:q4", 200}, {"joypad", "start beta:q8", 200}, {"", "start beta:q8", 200},
		{"beta", "no model called", 404}, {"raw", "no model called", 404}} {
		c, b, h := ask(ctx, t, s, "POST", chat, fmt.Sprintf(`{"model":%q}`, x.model))
		if c != x.code || !strings.Contains(b, x.want) || h.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%q: %d %s", x.model, c, b)
		}
	}
	if c, _, _ := ask(ctx, t, s, "POST", chat, "nonsense"); c != 400 {
		t.Error("bad JSON:", c)
	}
	if c, _, _ := ask(ctx, t, s, "POST", url+"/../slots", "{}"); c != 404 {
		t.Error("other paths:", c)
	}
}

func TestSwapWaitsForTheRequestInProgress(t *testing.T) {
	s, eng, url := setup(t)
	chat := url + "/chat/completions"
	slow := make(chan string, 1)
	go func() {
		_, b, _ := ask(context.Background(), t, s, "POST", chat, `{"model":"alpha","wait":1500}`)
		slow <- b
	}()
	for s.Active() == 0 || len(eng.Loaded()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	// A client that gives up must not swap the model later.
	short, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if c, _, _ := ask(short, t, s, "POST", chat, `{"model":"joypad"}`); c != 0 {
		t.Error("did not wait:", c)
	}
	// The same model can be used meanwhile.
	began := time.Now()
	if _, b, _ := ask(context.Background(), t, s, "POST", chat, `{"model":"alpha"}`); b != "start alpha:q4" || time.Since(began) > time.Second {
		t.Error("same model:", b, time.Since(began))
	}
	if _, b, _ := ask(context.Background(), t, s, "POST", chat, `{"model":"joypad"}`); b != "start beta:q8" {
		t.Error("after waiting:", b)
	}
	select {
	case b := <-slow:
		if b != "start alpha:q4" {
			t.Errorf("the first request was cut off: %q", b)
		}
	default:
		t.Error("swapped before the first request was done")
	}
	release, err := eng.Reserve(context.Background(), "test")
	if err != nil || len(eng.Loaded()) != 0 {
		t.Fatal(err, eng.Loaded())
	}
	if c, _, h := ask(context.Background(), t, s, "POST", chat, `{"model":"alpha"}`); c != 503 || h.Get("Retry-After") == "" {
		t.Error("during a benchmark:", c)
	}
	release()
}

func TestKeyIsPrivateAndStable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := Key()
	b, _ := Key()
	st, _ := os.Stat(filepath.Join(config.ConfigDir(), "api-key"))
	if err != nil || a != b || len(a) < 32 || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Error(a == b, len(a), st.Mode(), err)
	}
}
