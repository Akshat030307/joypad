package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

type side struct {
	model  models.Model
	server *engine.Server
	text   string
	think  string
	status string
	err    string
	stats  *engine.Stats
	view   viewport.Model
}

// compare sends one prompt to two models. Replies are generated one after the
// other even when both fit in VRAM, so that the speeds are comparable.
type compare struct {
	sides  [2]side
	prompt string
	input  textarea.Model
	run    *run
	both   bool
}

func newCompare(a, b models.Model) *compare {
	c := &compare{input: newInput("One prompt for both models")}
	c.sides[0].model, c.sides[1].model = a, b
	for i := range c.sides {
		c.sides[i].view = viewport.New(10, 10)
	}
	return c
}

func (c *compare) send(a *App) tea.Cmd {
	text := strings.TrimSpace(c.input.Value())
	if text == "" {
		return nil
	}
	if b := a.busy(); b != "" {
		a.toastf("%s is still running", b)
		return nil
	}
	c.prompt = text
	c.input.Reset()
	var ms [2]models.Model
	for i := range c.sides {
		s := &c.sides[i]
		s.text, s.think, s.err, s.stats, s.status, s.server = "", "", "", nil, "waiting", nil
		ms[i] = s.model
	}
	cfg, eng := a.cfg, a.eng
	need := a.need(ms[0]) + a.need(ms[1])
	c.both = need <= a.vram()
	if cfg.Device == config.CPU {
		c.both = need <= freeRAM()+a.ourRAM()
	}
	both := c.both
	c.run = startRun(func(ctx context.Context, emit func(event)) {
		for i, m := range ms {
			emit(event{side: i, status: "loading"})
			var keep []string
			if both {
				keep = []string{ms[1-i].Path}
			}
			s, release, err := eng.Load(ctx, m, cfg.Context, cfg.Device, keep...)
			if err == nil {
				emit(event{side: i, server: s, status: "reading the prompt"})
				var st engine.Stats
				st, err = s.Generate(ctx, cfg, []engine.Message{{Role: "user", Content: text}}, nil, func(d engine.Delta) { emit(event{side: i, delta: d}) })
				release()
				if err == nil {
					emit(event{side: i, stats: &st})
				}
			}
			if err != nil {
				emit(event{side: i, err: err})
			}
			if ctx.Err() != nil {
				return
			}
		}
	})
	c.refresh(a)
	return c.run.next()
}

func (c *compare) events(a *App, m eventsMsg) tea.Cmd {
	for _, e := range m.events {
		s := &c.sides[e.side]
		if e.status != "" {
			s.status = e.status
		}
		if e.server != nil {
			s.server = e.server
		}
		if e.delta.Text != "" {
			s.status = "writing"
		} else if e.delta.Thinking != "" {
			s.status = "thinking"
		}
		s.text += e.delta.Text
		s.think += e.delta.Thinking
		if e.stats != nil {
			s.stats, s.status = e.stats, ""
		}
		if e.err != nil {
			s.status = "stopped"
			if !errors.Is(e.err, context.Canceled) {
				s.status, s.err = "failed", e.err.Error()
			}
		}
	}
	var next tea.Cmd
	if m.closed {
		c.run = nil
		for i := range c.sides {
			if c.sides[i].status == "waiting" {
				c.sides[i].status = "not run"
			}
		}
	} else {
		next = m.run.next()
	}
	c.refresh(a)
	return next
}

func (c *compare) refresh(a *App) {
	for i := range c.sides {
		s := &c.sides[i]
		w := s.view.Width
		stick := s.view.AtBottom()
		var parts []string
		if th := strings.TrimSpace(s.think); th != "" && (a.showThinking || s.text == "") {
			parts = append(parts, border(sMuted.Italic(true).Render(wrap(th, w-4)), cFaint))
		} else if th != "" {
			parts = append(parts, sFaint.Render("thought about it (ctrl+t to show)"))
		}
		if strings.TrimSpace(s.text) != "" {
			parts = append(parts, a.markdown(s.text, w-2))
		}
		if s.err != "" {
			parts = append(parts, sRed.Render(wrap(s.err, w)))
		}
		s.view.SetContent(strings.Join(parts, "\n\n"))
		if stick && c.run != nil {
			s.view.GotoBottom()
		}
	}
}

func (c *compare) resize(a *App, w, h int) {
	c.input.SetWidth(w - 4)
	for i := range c.sides {
		c.sides[i].view.Width = (w - 3) / 2
		c.sides[i].view.Height = max(1, h-5-5)
	}
	c.refresh(a)
}

func (c *compare) Update(a *App, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter":
			return c.send(a)
		case "esc":
			if c.run != nil {
				c.run.cancel()
			} else {
				a.show(screenChat)
			}
			return nil
		case "/":
			if c.input.Value() == "" {
				return a.open(a.palette())
			}
		case "ctrl+t":
			a.showThinking = !a.showThinking
			c.refresh(a)
			return nil
		case "pgup", "pgdown":
			for i := range c.sides {
				if k.String() == "pgup" {
					c.sides[i].view.HalfPageUp()
				} else {
					c.sides[i].view.HalfPageDown()
				}
			}
			return nil
		}
	}
	if _, ok := msg.(tea.MouseMsg); ok {
		for i := range c.sides {
			c.sides[i].view, _ = c.sides[i].view.Update(msg)
		}
		return nil
	}
	var cmd tea.Cmd
	c.input, cmd = c.input.Update(msg)
	return cmd
}

func (c *compare) View(a *App, w, h int) string {
	cw := (w - 3) / 2
	prompt := sMuted.Render("Same prompt, no chat history. Replies run one after the other so speeds are fair.")
	if c.prompt != "" {
		prompt = sBlue.Render("┃ ") + sText.Render(strings.ReplaceAll(c.prompt, "\n", " "))
	}
	var cols [2][]string
	for i := range c.sides {
		s := &c.sides[i]
		name := spread(sBold.Render(s.model.Name)+" "+sAccent.Render(s.model.Quant), sMuted.Render(models.Bytes(s.model.Size)), cw)
		var line string
		switch {
		case s.stats != nil:
			line = sGreen.Render(fmt.Sprintf("%.1f tok/s", s.stats.TPS)) + sMuted.Render(fmt.Sprintf(" · %d tokens · first %.2fs", s.stats.Tokens, s.stats.TTFT.Seconds()))
			if s.server != nil && (s.server.GPULayers == 0 || s.server.GPULayers < s.server.Layers) {
				line += sYellow.Render(" · " + s.server.Place())
			}
		case c.run != nil && s.status != "waiting" && s.status != "failed":
			line = a.spin() + " " + sMuted.Render(s.status)
		default:
			line = sMuted.Render(s.status)
		}
		cols[i] = append([]string{name, fit(line, cw), sFaint.Render(strings.Repeat("─", cw))}, strings.Split(block(s.view.View(), cw, h-5-5), "\n")...)
	}
	out := []string{fit(prompt, w), ""}
	for i := range cols[0] {
		out = append(out, fit(cols[0][i], cw)+sFaint.Render(" │ ")+fit(cols[1][i], cw))
	}
	return block(strings.Join(out, "\n"), w, h-5) + "\n" + inputBox(c.input.View(), w, cAccent)
}
