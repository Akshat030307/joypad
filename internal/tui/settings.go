package tui

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/config"
)

type field struct {
	label, hint string
	get         func(config.Config) string
	set         func(*config.Config, string) error
}

func number(lo, hi float64, put func(*config.Config, float64)) func(*config.Config, string) error {
	return func(c *config.Config, s string) error {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || v < lo || v > hi {
			return fmt.Errorf("must be between %g and %g", lo, hi)
		}
		put(c, v)
		return nil
	}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func isOn(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("must be on or off")
}

var fields = []field{
	{"Temperature", "0 is deterministic, higher is more varied",
		func(c config.Config) string { return fmt.Sprint(c.Temperature) },
		number(0, 2, func(c *config.Config, v float64) { c.Temperature = v })},
	{"Top P", "sample from the most likely tokens adding up to this",
		func(c config.Config) string { return fmt.Sprint(c.TopP) },
		number(0, 1, func(c *config.Config, v float64) { c.TopP = v })},
	{"Top K", "sample from this many tokens, 0 for no limit",
		func(c config.Config) string { return fmt.Sprint(c.TopK) },
		number(0, 1000, func(c *config.Config, v float64) { c.TopK = int(v) })},
	{"Max tokens", "longest reply, thinking included",
		func(c config.Config) string { return fmt.Sprint(c.MaxTokens) },
		number(1, 131072, func(c *config.Config, v float64) { c.MaxTokens = int(v) })},
	{"Context", "tokens the model can see; more uses more VRAM, reloads the model",
		func(c config.Config) string { return fmt.Sprint(c.Context) },
		number(256, 1048576, func(c *config.Config, v float64) { c.Context = int(v) })},
	{"Thinking", "auto, on or off, for models that support it",
		func(c config.Config) string { return c.Thinking },
		func(c *config.Config, s string) error {
			switch s = strings.ToLower(strings.TrimSpace(s)); s {
			case "auto", "on", "off":
				c.Thinking = s
				return nil
			}
			return fmt.Errorf("must be auto, on or off")
		}},
	{"Landing page", "shelf, still (the same without motion) or simple",
		func(c config.Config) string { return c.Home },
		func(c *config.Config, s string) error {
			switch s = strings.ToLower(strings.TrimSpace(s)); s {
			case "shelf", "still", "simple":
				c.Home = s
				return nil
			}
			return fmt.Errorf("must be shelf, still or simple")
		}},
	{"Search server", "empty for DuckDuckGo, or the address of your own SearXNG",
		func(c config.Config) string { return c.SearchURL },
		func(c *config.Config, s string) error {
			s = strings.TrimSpace(s)
			if u, err := url.Parse(s); s != "" && (err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https") {
				return fmt.Errorf("must be empty or start with http:// or https://")
			}
			c.SearchURL = s
			return nil
		}},
	{"Save chats", "on or off; chats are kept on this computer only",
		func(c config.Config) string { return onOff(c.SaveChats) },
		func(c *config.Config, s string) (err error) { c.SaveChats, err = isOn(s); return }},
	{"System prompt", "instructions sent before every chat",
		func(c config.Config) string { return c.System },
		func(c *config.Config, s string) error { c.System = strings.TrimSpace(s); return nil }},
}

// settings edits the generation parameters.
type settings struct {
	in  []textinput.Model
	cur int
	err string
}

func newSettings(c config.Config) *settings {
	s := &settings{}
	for _, f := range fields {
		in := textinput.New()
		in.Prompt = ""
		in.TextStyle = sText
		in.SetValue(f.get(c))
		s.in = append(s.in, in)
	}
	s.in[0].Focus()
	return s
}

func (s *settings) focus(i int) {
	s.in[s.cur].Blur()
	s.cur = (i + len(s.in)) % len(s.in)
	s.in[s.cur].Focus()
}

func (s *settings) Update(a *App, msg tea.Msg) (dialog, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			return nil, nil
		case "up", "shift+tab":
			s.focus(s.cur - 1)
			return s, nil
		case "down", "tab":
			s.focus(s.cur + 1)
			return s, nil
		case "enter":
			c := a.cfg
			for i, f := range fields {
				if err := f.set(&c, s.in[i].Value()); err != nil {
					s.focus(i)
					s.err = f.label + " " + err.Error()
					return s, nil
				}
			}
			a.cfg = c
			a.saveConfig()
			a.toastf("settings saved")
			return nil, nil
		}
	}
	var cmd tea.Cmd
	s.in[s.cur], cmd = s.in[s.cur].Update(msg)
	return s, cmd
}

func (s *settings) View(a *App) string {
	w := max(20, min(76, a.w-6))
	out := []string{spread(sBold.Render("Settings"), sFaint.Render("esc"), w), ""}
	for i, f := range fields {
		label := sMuted.Render(fit(f.label, 16))
		if i == s.cur {
			label = sAccent.Render(fit(f.label, 16))
		}
		s.in[i].Width = w - 18
		out = append(out, label+s.in[i].View())
	}
	note := sMuted.Render(fields[s.cur].hint)
	if s.err != "" {
		note = sRed.Render(s.err)
	}
	out = append(out, "", fit(note, w), "", sFaint.Render("↑↓ move  enter save"))
	return sBox.Render(strings.Join(out, "\n"))
}
