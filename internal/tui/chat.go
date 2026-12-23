package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

type turn struct {
	user     bool
	tool     *toolStep // set when this is a tool call rather than text
	text     string
	thinking string
	model    string
	stats    *engine.Stats
	stopped  bool
	cache    string // rendered form, valid for cacheW
	cacheW   int
}

type chat struct {
	turns  []turn
	input  textarea.Model
	view   viewport.Model
	run    *run
	status string // what the run is waiting for
	notice string // last error
	ask    *ask   // a change waiting for approval

	id      string // file name once saved
	created time.Time
	dirty   bool // changed since the last save
}

func newInput(placeholder string) textarea.Model {
	t := textarea.New()
	t.Placeholder = placeholder
	t.ShowLineNumbers = false
	t.Prompt = ""
	t.CharLimit = 0
	t.SetHeight(3)
	t.FocusedStyle.CursorLine = lipgloss.NewStyle()
	t.FocusedStyle.Placeholder = sFaint
	t.FocusedStyle.Text = sText
	t.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter")
	t.Focus()
	return t
}

func newChat() *chat {
	return &chat{input: newInput("Ask anything, or / for commands"), view: viewport.New(80, 20)}
}

func wrap(s string, w int) string { return ansi.Wrap(s, max(1, w), "") }

var linkRe = regexp.MustCompile(`\[(https?://[^\]\s]+)\]\((https?://[^)\s]+)\)`)

// plainLinks shortens links whose text is their own address, which would
// otherwise be printed twice.
func plainLinks(s string) string {
	return linkRe.ReplaceAllStringFunc(s, func(l string) string {
		if m := linkRe.FindStringSubmatch(l); strings.TrimSuffix(m[1], "/") == strings.TrimSuffix(m[2], "/") {
			return m[2]
		}
		return l
	})
}

// markdown renders s, falling back to plain wrapped text.
func (a *App) markdown(s string, w int) string {
	if a.md == nil || a.mdW != w {
		style := "light"
		if lipgloss.HasDarkBackground() {
			style = "dark"
		}
		r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(w),
			glamour.WithPreservedNewLines()) // models put poems and addresses on separate lines
		if err != nil {
			return wrap(s, w)
		}
		a.md, a.mdW = r, w
	}
	out, err := a.md.Render(plainLinks(s))
	if err != nil {
		return wrap(s, w)
	}
	return strings.Trim(out, "\n")
}

func border(s string, c lipgloss.TerminalColor) string {
	edge := lipgloss.NewStyle().Foreground(c).Render("┃") + " "
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = edge + l
	}
	return strings.Join(lines, "\n")
}

func statsLine(st *engine.Stats) string {
	s := fmt.Sprintf("%.1f tok/s · %d tokens · first token %.2fs", st.TPS, st.Tokens, st.TTFT.Seconds())
	if st.Truncated {
		s += " · stopped at the token limit"
	}
	return s
}

func (c *chat) render(a *App, i, w int) string {
	t := &c.turns[i]
	live := c.run != nil && i == len(c.turns)-1
	if !live && t.cache != "" && t.cacheW == w {
		return t.cache
	}
	var parts []string
	if t.tool != nil {
		parts = append(parts, border(t.tool.render(a, w-2), cFaint))
	} else if t.user {
		parts = append(parts, border(wrap(sText.Render(t.text), w-4), cBlue))
	} else {
		if th := strings.TrimSpace(t.thinking); th != "" {
			if t.text != "" && !a.showThinking {
				parts = append(parts, "  "+sFaint.Render("thought about it (ctrl+t to show)"))
			} else {
				parts = append(parts, border(sMuted.Italic(true).Render(wrap(th, w-4)), cFaint))
			}
		}
		if strings.TrimSpace(t.text) != "" {
			parts = append(parts, a.markdown(t.text, w-2))
		}
		meta := "  " + sFaint.Render(t.model)
		switch {
		case live:
			meta = "  " + a.spin() + " " + sMuted.Render(c.status)
		case t.stats != nil && len(t.stats.Calls) > 0:
			meta = "" // the steps that follow say enough
		case t.stats != nil:
			meta += sFaint.Render(" · " + statsLine(t.stats))
		case t.stopped:
			meta += sFaint.Render(" · stopped")
		}
		if meta != "" {
			parts = append(parts, meta)
		}
	}
	s := strings.Join(parts, "\n\n")
	if !live {
		t.cache, t.cacheW = s, w
	}
	return s
}

func (c *chat) refresh(a *App) {
	w := c.view.Width
	stick := c.view.AtBottom()
	var parts []string
	for i := range c.turns {
		if s := c.render(a, i, w); s != "" {
			parts = append(parts, s)
		}
	}
	if c.notice != "" {
		parts = append(parts, border(sRed.Render(wrap(c.notice, w-4)), cRed))
	}
	c.view.SetContent(strings.Join(parts, "\n\n"))
	if stick {
		c.view.GotoBottom()
	}
}

func (c *chat) forget() {
	for i := range c.turns {
		c.turns[i].cache = ""
	}
}

func (c *chat) resize(a *App, w, h int) {
	c.input.SetWidth(w - 4)
	c.view.Width, c.view.Height = w, max(1, h-lipgloss.Height(c.bottom(a, w, h)))
	c.refresh(a)
}

// load warms up the selected model so the first reply is quick.
func (c *chat) load(a *App) tea.Cmd {
	if a.model == nil || c.run != nil || a.busy() != "" {
		return nil
	}
	m, cfg, eng := *a.model, a.cfg, a.eng
	c.notice, c.status = "", "loading "+m.Name
	c.run = startRun(func(ctx context.Context, emit func(event)) {
		s, release, err := eng.Load(ctx, m, cfg.Context, cfg.Device)
		if err == nil {
			release()
		}
		emit(event{server: s, err: err})
	})
	return c.run.next()
}

func (c *chat) send(a *App) tea.Cmd {
	text := strings.TrimSpace(c.input.Value())
	if text == "" {
		return nil
	}
	if a.model == nil {
		return a.open(a.modelPicker())
	}
	if c.run != nil {
		a.toastf("still working, esc to stop")
		return nil
	}
	if b := a.busy(); b != "" {
		a.toastf("%s is still running", b)
		return nil
	}
	if a.model.Kind == models.Base && len(c.turns) == 0 {
		a.toastf("base model: it will continue your text rather than answer it")
	}
	c.input.Reset()
	c.notice = ""
	c.turns = append(c.turns, turn{user: true, text: text}, turn{model: a.model.Name + " " + a.model.Quant})
	msgs := messages(c.turns[:len(c.turns)-1])
	tools := a.tools()
	m, cfg, eng := *a.model, a.cfg, a.eng
	c.status = "loading " + m.Name
	c.run = startRun(func(ctx context.Context, emit func(event)) {
		s, release, err := eng.Load(ctx, m, cfg.Context, cfg.Device)
		if err != nil {
			emit(event{err: err})
			return
		}
		defer release()
		emit(event{server: s, status: "reading the prompt"})
		if err := converse(ctx, s, cfg, msgs, tools, emit); err != nil {
			emit(event{err: err})
		}
	})
	c.dirty = true
	c.save(a)
	c.view.GotoBottom()
	c.refresh(a)
	c.view.GotoBottom()
	return c.run.next()
}

func (c *chat) events(a *App, m eventsMsg) tea.Cmd {
	for _, e := range m.events {
		if e.status != "" {
			c.status = e.status
		}
		if e.server != nil {
			a.server = e.server
		}
		if e.begin {
			c.turns = append(c.turns, turn{model: a.model.Name + " " + a.model.Quant})
		}
		if e.step != nil {
			c.turns = append(c.turns, turn{tool: e.step})
		}
		if e.ask != nil {
			c.asked(a, e.ask)
		}
		if e.err != nil {
			c.failed(e.err)
			continue
		}
		if len(c.turns) == 0 {
			continue // loading a model, not replying
		}
		last := &c.turns[len(c.turns)-1]
		if last.tool != nil {
			if e.result != nil {
				last.tool.state, last.tool.result = e.result.state, e.result.result
			}
			continue
		}
		last.text += e.delta.Text
		last.thinking += e.delta.Thinking
		if e.delta.Text != "" {
			c.status = "writing"
		} else if e.delta.Thinking != "" {
			c.status = "thinking"
		}
		if e.stats != nil {
			last.stats = e.stats
		}
	}
	var next tea.Cmd
	if m.closed {
		c.run = nil
		if c.dirty { // loading a model changes nothing
			c.save(a)
			c.dirty = false
		}
		if c.ask != nil {
			c.ask = nil
			a.layout()
		}
	} else {
		next = m.run.next()
	}
	c.refresh(a)
	return next
}

// failed ends the reply in progress after an error or a stop.
func (c *chat) failed(err error) {
	if !errors.Is(err, context.Canceled) {
		c.notice = err.Error()
	}
	n := len(c.turns)
	if n == 0 {
		return
	}
	last := &c.turns[n-1]
	switch {
	case last.user || last.stats != nil:
	case last.tool != nil:
		if s := last.tool; s.state == "waiting" || s.state == "running" {
			s.state = "stopped"
		}
	case strings.TrimSpace(last.text) != "":
		last.stopped = true
	case n > 1 && c.turns[n-2].user:
		// Nothing came back: hand the prompt back for another try.
		if c.input.Value() == "" {
			c.input.SetValue(c.turns[n-2].text)
		}
		c.turns = c.turns[:n-2]
	default:
		c.turns = c.turns[:n-1]
	}
}

func (c *chat) stop() {
	if c.run != nil {
		c.run.cancel()
	}
}

func (c *chat) Update(a *App, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		if c.ask != nil {
			c.askKey(a, k)
			return nil
		}
		if a.onShelf() {
			if cmd, ok := a.shelf.key(a, k.String()); ok {
				return cmd
			}
		}
		switch k.String() {
		case "enter":
			return c.send(a)
		case "shift+tab":
			a.setMode((a.mode + 1) % 3)
			return nil
		case "esc":
			c.stop()
			return nil
		case "/":
			if c.input.Value() == "" {
				return a.open(a.palette())
			}
		case "ctrl+t":
			a.showThinking = !a.showThinking
			c.forget()
			c.refresh(a)
			return nil
		case "pgup", "pgdown", "ctrl+up", "ctrl+down":
			var cmd tea.Cmd
			switch k.String() {
			case "pgup":
				c.view.HalfPageUp()
			case "pgdown":
				c.view.HalfPageDown()
			case "ctrl+up":
				c.view.ScrollUp(1)
			case "ctrl+down":
				c.view.ScrollDown(1)
			}
			return cmd
		}
	}
	if m, ok := msg.(tea.MouseMsg); ok {
		if a.onShelf() {
			return a.shelf.mouse(a, m)
		}
		var cmd tea.Cmd
		c.view, cmd = c.view.Update(msg)
		return cmd
	}
	var cmd tea.Cmd
	c.input, cmd = c.input.Update(msg)
	return cmd
}

func (c *chat) View(a *App, w, h int) string {
	bottom := c.bottom(a, w, h)
	bh := h - lipgloss.Height(bottom)
	body := c.view.View()
	if len(c.turns) == 0 && c.notice == "" {
		body = c.home(a, w, bh)
	}
	return block(body, w, bh) + "\n" + bottom
}

// bottom is the input box, or the approval panel while the model is asking.
func (c *chat) bottom(a *App, w, h int) string {
	if c.ask != nil {
		return c.askView(a, w, max(12, h*2/3))
	}
	edge := lipgloss.TerminalColor(cAccent)
	if c.run != nil {
		edge = cFaint
	}
	st, where := sMuted, sFaint.Render("shift+tab")
	if a.mode != toolsOff && a.box != nil {
		st, where = sBlue, sMuted.Render(tilde(a.box.Dir))
	}
	if a.mode == toolsEdits {
		st = sYellow
	}
	left := st.Render(a.mode.label())
	if a.cfg.Web {
		if a.mode == toolsOff {
			left = ""
		} else {
			left += sFaint.Render(" · ")
		}
		left += sBlue.Render("web search on")
	}
	return footer(inputBox(c.input.View(), w, edge), w, edge, left, where)
}

func inputBox(s string, w int, edge lipgloss.TerminalColor) string {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(edge).Width(w-2).Padding(0, 1).Render(s)
}

func (c *chat) home(a *App, w, h int) string {
	if a.shelfOK(w, h) {
		return a.shelf.view(a, w, h)
	}
	lines := make([]string, 0, 12)
	if w >= logoW {
		c := newCanvas(logoW, logoH, rgb{})
		drawLogo(c, 0, 0, lipgloss.HasDarkBackground())
		lines = strings.Split(c.String(), "\n")
	} else {
		lines = append(lines, sAccent.Bold(true).Render("joypad"))
	}
	lines = append(lines, "")
	run, conv := 0, 0
	for _, m := range a.lib {
		if m.Runnable() {
			run++
		}
		if m.Kind == models.HF {
			conv++
		}
	}
	switch {
	case c.run != nil:
		lines = append(lines, a.spin()+" "+sMuted.Render(c.status))
	case a.model != nil:
		lines = append(lines, sText.Render(a.model.Name+" "+a.model.Quant))
	default:
		lines = append(lines, sText.Render("No model selected"))
	}
	found := fmt.Sprintf("%d models ready to run, %d to convert", run, conv)
	if a.scanning {
		found += ", scanning"
	}
	lines = append(lines, sMuted.Render(found))
	if n := a.othersNote(""); n != "" {
		lines = append(lines, sYellow.Render(n))
	}
	lines = append(lines, "")
	for _, k := range [][2]string{{"ctrl+o", "choose a model"}, {"ctrl+p", "all commands"}, {"ctrl+c", "quit"}} {
		lines = append(lines, sAccent.Render(right(k[0], 8))+"  "+sMuted.Render(fit(k[1], 16)))
	}
	for i, l := range lines {
		lines[i] = lipgloss.PlaceHorizontal(w, lipgloss.Center, l)
	}
	pad := max(0, (h-len(lines))/2)
	return strings.Repeat("\n", pad) + strings.Join(lines, "\n")
}

func (a *App) spin() string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return sAccent.Render(frames[int(time.Now().UnixMilli()/100)%len(frames)])
}
