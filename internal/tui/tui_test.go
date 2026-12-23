package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/Akshat030307/joypad/internal/agent"
	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/history"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/weekly"
)

func testApp(t *testing.T, n int) *App {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	lipgloss.SetColorProfile(termenv.TrueColor)
	a := &App{cfg: config.Default(), eng: engine.New(), jobs: &jobs.Manager{}, chat: newChat(), commands: map[string]bool{},
		gpu: engine.GPU{Name: "GPU", Total: 6 << 30, Used: 1 << 30}, shelf: &shelf{bg: rgb{16, 16, 16}, dark: true}}
	kinds := []models.Kind{models.Chat, models.HF, models.Base}
	for i := range n {
		a.lib = append(a.lib, models.Model{Path: fmt.Sprint("/m", i), Name: strings.Repeat("長い", i%9) + fmt.Sprint("model-", i),
			Kind: kinds[i%3], Arch: "qwen3", Size: int64(i) << 29, Params: uint64(i) * 1e9})
		a.shelf.week.Picks = append(a.shelf.week.Picks, weekly.Pick{Repo: fmt.Sprint("o/r", i), File: "f.gguf", Name: fmt.Sprint("pick-", i), Params: 4e9})
	}
	return a
}

func TestShelfFillsItsSpace(t *testing.T) {
	for _, n := range []int{0, 1, 12, 60} {
		a := testApp(t, n)
		a.shelf.sync(a)
		for _, size := range [][2]int{{60, 18}, {84, 23}, {84, 70}, {126, 33}, {300, 18}, {300, 90}} {
			for _, k := range []string{"", "right", "down", "end", "left", "home", "up"} {
				a.shelf.key(a, k)
				out := strings.Split(a.shelf.view(a, size[0], size[1]), "\n")
				if len(out) != size[1] {
					t.Fatalf("%d models at %v: %d lines", n, size, len(out))
				}
				for i, l := range out {
					if w := ansi.StringWidth(l); w > size[0] {
						t.Fatalf("%d models at %v: line %d is %d wide", n, size, i, w)
					}
				}
			}
		}
		// Going right from the start reaches every cartridge.
		a.shelf.key(a, "home")
		seen := map[string]bool{}
		for range a.shelf.carts {
			seen[a.shelf.sel] = true
			a.shelf.key(a, "right")
		}
		if len(seen) != len(a.shelf.carts) {
			t.Errorf("%d models: reached %d of %d", n, len(seen), len(a.shelf.carts))
		}
	}
}

func TestDeleteKeyNeedsAClearYes(t *testing.T) {
	a := testApp(t, 0)
	file := filepath.Join(t.TempDir(), "fake.gguf")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.lib = []models.Model{{Path: file, Name: "fake", Kind: models.Chat, Format: "gguf"}}
	a.shelf.sync(a)
	a.shelf.key(a, "delete")
	if a.dialog == nil {
		t.Fatal("did not ask")
	}
	a.dialog, _ = a.dialog.Update(a, tea.KeyMsg{Type: tea.KeyEnter})
	if _, err := os.Stat(file); err != nil || a.dialog == nil {
		t.Fatal("enter must not delete")
	}
	a.dialog, _ = a.dialog.Update(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if _, err := os.Stat(file); err == nil || a.dialog != nil || len(a.shelf.carts) != 0 {
		t.Error("y did not delete")
	}
}

func TestSpritesHaveAFace(t *testing.T) {
	for n := 6; n <= 12; n++ {
		for i := range 200 {
			s := newSprite(fmt.Sprint("model", i), "Q4_K_M", n)
			eyes := 0
			for y := range n {
				for x := range n {
					if s.at(x, y) == eye {
						eyes++
					}
					if s.at(x, y) != s.at(n-1-x, y) {
						t.Fatalf("size %d, model %d is not symmetrical", n, i)
					}
				}
			}
			if eyes != 2 {
				t.Fatalf("size %d, model %d has %d eyes", n, i, eyes)
			}
		}
	}
}

func call(id string) engine.ToolCall { return engine.ToolCall{ID: id, Type: "function"} }

func TestEveryToolCallHasAResult(t *testing.T) {
	turns := []turn{
		{user: true, text: "hi"},
		{text: "ok", thinking: "old", stats: &engine.Stats{Calls: []engine.ToolCall{call("1"), call("2"), call("3")}}},
		{tool: &toolStep{id: "1", result: "one"}},
		{tool: &toolStep{id: "2", state: "stopped"}},
		{user: true, text: "go on"},
		{text: "sure", thinking: "new"},
	}
	var got []string
	for _, m := range messages(turns) {
		got = append(got, m.Role+m.ToolID+m.Reasoning)
	}
	if s := strings.Join(got, " "); s != "user assistant tool1 tool2 tool3 user assistantnew" {
		t.Error(s)
	}
}

func TestShortenKeepsTheLatestResult(t *testing.T) {
	big := strings.Repeat("x", 9000)
	in := []engine.Message{{Role: "user", Content: big}, {Role: "tool", Content: big}, {Role: "tool", Content: big}}
	out := shorten(in, 8192)
	if out[0].Content != big || len(out[1].Content) > 100 || out[2].Content != big || in[1].Content != big {
		t.Error("wrong messages were shortened")
	}
}

func TestWhatNeedsApproval(t *testing.T) {
	for _, c := range []struct {
		mode toolMode
		act  agent.Action
		auto bool
	}{
		{toolsAsk, agent.Action{Kind: agent.Write}, false},
		{toolsEdits, agent.Action{Kind: agent.Write}, true},
		{toolsEdits, agent.Action{Kind: agent.Write, Sensitive: true}, false},
		{toolsEdits, agent.Action{Kind: agent.Command, Command: "make"}, false},
		{toolsAsk, agent.Action{Kind: agent.Command, Command: "ls"}, true},
		{toolsAsk, agent.Action{Kind: agent.Command, Command: "ls; make"}, false},
		{toolsEdits, agent.Action{Kind: agent.Visit, Command: "https://a.example/?x=1"}, false},
	} {
		a := testApp(t, 0)
		box, err := agent.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { box.Close() })
		a.box = box
		a.mode, a.w, a.h = c.mode, 100, 30
		a.commands["ls"] = true
		q := &ask{action: c.act, reply: make(chan bool, 1)}
		a.chat.asked(a, q)
		if auto := len(q.reply) == 1; auto != c.auto || (a.chat.ask == nil) != c.auto {
			t.Errorf("%v %q in mode %d: auto %v", c.act.Kind, c.act.Command, c.mode, auto)
		}
	}
}

func TestDeviceDecidesWhatFits(t *testing.T) {
	a := testApp(t, 0)
	a.others = 4 << 30 // leaves 2 GB
	for _, c := range []struct {
		dev   config.Device
		need  int64
		badge string
	}{
		{config.Auto, 1 << 30, "fits GPU"}, {config.Auto, 3 << 30, "GPU+CPU"}, {config.Auto, 11 << 30, "too big"},
		{config.GPU, 1 << 30, "fits GPU"}, {config.GPU, 3 << 30, "no room"},
		{config.CPU, 1 << 30, "CPU"}, {config.CPU, 9 << 30, "too big"},
	} {
		a.cfg.Device = c.dev
		if got := strings.TrimSpace(ansi.Strip(a.fitBadge(c.need, 8<<30))); got != c.badge {
			t.Errorf("%s with %d GB: %q, want %q", c.dev, c.need>>30, got, c.badge)
		}
	}
}

func TestDeviceSwitch(t *testing.T) {
	a := testApp(t, 0)
	a.w, a.h = 100, 30
	pick := func(keys ...tea.KeyType) {
		a.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
		for _, k := range keys {
			a.Update(tea.KeyMsg{Type: k})
		}
	}
	pick(tea.KeyDown, tea.KeyDown, tea.KeyEnter)
	if c, _ := config.Load(); a.cfg.Device != config.CPU || c.Device != config.CPU || a.dialog != nil {
		t.Fatalf("CPU only was not chosen and saved: %q, %q", a.cfg.Device, c.Device)
	}
	a.chat.run = &run{}
	pick(tea.KeyUp, tea.KeyEnter)
	if a.cfg.Device != config.CPU {
		t.Error("switched in the middle of a reply")
	}
	a.chat.run, a.gpu = nil, engine.GPU{}
	pick(tea.KeyUp, tea.KeyEnter)
	if a.cfg.Device != config.CPU {
		t.Error("chose a GPU that is not there")
	}
}

func TestChatsSurviveARestart(t *testing.T) {
	a := testApp(t, 0)
	a.w, a.h = 100, 30
	a.layout()
	full := []turn{
		{user: true, text: "fix  it\nplease"},
		{text: "ok", thinking: "hm", model: "M", stats: &engine.Stats{Tokens: 2, Calls: []engine.ToolCall{call("1")}}},
		{tool: &toolStep{id: "1", title: "Edit a", state: "done", result: "one", diff: []agent.Line{{Op: '+', Text: "x"}}}},
		{text: "half a rep"},
	}
	a.chat.turns = full
	a.chat.save(a)
	a.chat.save(a)
	l := history.List()
	if len(l) != 1 || l[0].Title != "fix it please" || l[0].Turns != 1 {
		t.Fatalf("%+v", l)
	}
	b := &App{cfg: a.cfg, eng: a.eng, jobs: a.jobs, chat: newChat(), commands: a.commands, shelf: a.shelf, w: 100, h: 30}
	b.layout()
	b.resume(l[0].ID)
	if fmt.Sprint(messages(b.chat.turns)) != fmt.Sprint(messages(full)) || !b.chat.turns[3].stopped || b.chat.turns[2].tool.diff[0].Text != "x" {
		t.Errorf("%+v", b.chat.turns)
	}
	// Deleting it needs a clear yes, and empties the screen.
	b.dialog = b.chatsPicker()
	for _, k := range []tea.KeyMsg{{Type: tea.KeyDelete}, {Type: tea.KeyEnter}} {
		b.Update(k)
	}
	if len(history.List()) != 1 {
		t.Fatal("enter must not delete")
	}
	b.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if len(history.List()) != 0 || len(b.chat.turns) != 0 || b.chat.id != "" {
		t.Error("not deleted")
	}
	a.cfg.SaveChats = false
	a.chat.id = ""
	a.chat.save(a)
	if len(history.List()) != 0 {
		t.Error("saved although saving is off")
	}
}

func TestLogoLettersAreWhole(t *testing.T) {
	if len(letters) != 6*logoLetters {
		t.Fatal(len(letters))
	}
	w := logoLetters - 1
	for i, l := range letters {
		if len(l) != len(letters[i%logoLetters]) {
			t.Errorf("letter %d, row %d is %d wide", i%logoLetters, i/logoLetters, len(l))
		}
		if i < logoLetters {
			w += len(l)
		}
	}
	if w != logoW {
		t.Error("width", w)
	}
}

func TestOpeningAnInventedAddress(t *testing.T) {
	a := testApp(t, 0)
	a.w, a.h = 100, 30
	visit := func() *ask {
		return &ask{action: agent.Action{Kind: agent.Visit, Title: "Open a web page", Command: "https://a.example/?x=secret"}, reply: make(chan bool, 1)}
	}
	q := visit()
	a.chat.asked(a, q)
	out := ansi.Strip(a.chat.askView(a, 96, 14))
	t.Log("\n" + out)
	if !strings.Contains(out, "https://a.example/?x=secret") || !strings.Contains(out, "sent to that site") {
		t.Error("the panel does not say what is at stake")
	}
	a.chat.ask.armed = time.Time{}
	a.chat.askKey(a, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if !<-q.reply || !a.anyPage || a.mode != toolsOff {
		t.Error("a must allow pages and nothing else")
	}
	q = visit()
	if a.chat.asked(a, q); len(q.reply) != 1 {
		t.Error("asked again")
	}
}

func TestLinksArePrintedOnce(t *testing.T) {
	a := testApp(t, 0)
	for _, s := range []string{"See [https://a.example/b](https://a.example/b/).", "See https://a.example/b now", "See <https://a.example/b>."} {
		if n := strings.Count(ansi.Strip(a.markdown(s, 80)), "a.example"); n != 1 {
			t.Errorf("%q: %d times", s, n)
		}
	}
	if s := "[docs](https://a.example)"; plainLinks(s) != s {
		t.Error("changed a normal link")
	}
}

func TestLineBreaksAreKept(t *testing.T) {
	a := testApp(t, 0)
	lines := func(s string, w int) []string {
		var out []string
		for _, l := range strings.Split(ansi.Strip(a.markdown(s, w)), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	if got := lines("Silent screen glows bright,\nThoughts unfold in quiet code,\nAI dreams of sky.", 80); len(got) != 3 {
		t.Errorf("a haiku should keep its three lines: %q", got)
	}
	if got := lines(strings.Repeat("word ", 40), 40); len(got) < 4 {
		t.Errorf("long lines should still wrap: %q", got)
	}
	if got := lines("Uses:\n\n- one\n- two\n\nDone.", 80); len(got) != 4 || !strings.HasSuffix(got[1], "one") || got[3] != "Done." {
		t.Errorf("lists: %q", got)
	}
}
