package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Akshat030307/joypad/internal/agent"
	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/web"
)

// toolMode is what the model may do in the working folder.
type toolMode int

const (
	toolsOff   toolMode = iota
	toolsAsk            // reads freely, asks before every change and command
	toolsEdits          // also changes files without asking; commands still ask
)

func (m toolMode) label() string {
	return [...]string{"chat only", "tools on, asks first", "tools on, file changes allowed"}[m]
}

func tilde(p string) string {
	if h, err := os.UserHomeDir(); err == nil {
		if r, err := filepath.Rel(h, p); err == nil && filepath.IsLocal(r) {
			return filepath.Clean("~/" + r)
		}
	}
	return p
}

func (a *App) setMode(m toolMode) {
	if m != toolsOff && a.box == nil {
		a.toastf("tools are unavailable: this folder cannot be opened")
		return
	}
	a.mode = m
	a.cfg.Tools = m != toolsOff // allowing edits is for this session only
	a.saveConfig()
	home, _ := os.UserHomeDir()
	if m != toolsOff && (a.box.Dir == home || a.box.Dir == "/") {
		a.toastf("the model can read everything in %s; start joypad in a project folder to narrow it", tilde(a.box.Dir))
	} else if m != toolsOff && a.model != nil && a.model.Kind == models.Base {
		a.toastf("%s is a base model and cannot use tools", a.model.Name)
	}
}

// tools returns what the model may use for the next message, or nil.
func (a *App) tools() *agent.Tools {
	t := &agent.Tools{}
	if a.mode != toolsOff {
		t.Box = a.box
	}
	if a.cfg.Web {
		t.Web = &web.Client{SearXNG: a.cfg.SearchURL}
	}
	if !t.Any() || a.model.Kind == models.Base {
		return nil
	}
	return t
}

func (a *App) toggleWeb() {
	a.cfg.Web = !a.cfg.Web
	a.saveConfig()
	c := web.Client{SearXNG: a.cfg.SearchURL}
	switch {
	case !a.cfg.Web:
		a.toastf("web search off")
	case a.model != nil && a.model.Kind == models.Base:
		a.toastf("web search on, but %s is a base model and cannot use it", a.model.Name)
	default:
		a.toastf("web search on; what the model looks up is sent to %s", c.Engine())
	}
}

// ---- the loop ----

// toolStep is one tool call as shown in the chat.
type toolStep struct {
	id, title, command string
	diff               []agent.Line
	state              string // waiting, running, done, failed, declined, stopped
	result             string
}

// ask is a change waiting for the user's decision.
type ask struct {
	action agent.Action
	reply  chan bool
	armed  time.Time // keys before this are leftovers from typing
	off    int
}

const maxSteps = 30

// converse generates a reply, running the tools the model asks for until it
// answers without one. tools is nil when they are off.
func converse(ctx context.Context, s *engine.Server, cfg config.Config, msgs []engine.Message, kit *agent.Tools, emit func(event)) error {
	var tools any
	limit := 0
	if kit.Any() {
		tools = kit.Defs()
		cfg.System = strings.TrimSpace(cfg.System + "\n\n" + kit.Prompt())
		if kit.Box != nil {
			cfg.MaxTokens = max(cfg.MaxTokens, s.Ctx/2) // files are longer than chat replies
		}
		limit = min(max(2000, s.Ctx), 24000) // characters, so about a quarter of the context
		kit.Learn(msgs...)
	}
	last, same := "", 0
	for step := 1; ; step++ {
		var text, thinking strings.Builder
		st, err := s.Generate(ctx, cfg, shorten(msgs, s.Ctx), tools, func(d engine.Delta) {
			text.WriteString(d.Text)
			thinking.WriteString(d.Thinking)
			emit(event{delta: d})
		})
		if err != nil {
			return err
		}
		for i := range st.Calls {
			if st.Calls[i].ID == "" {
				st.Calls[i].ID = fmt.Sprintf("call_%d_%d", step, i)
			}
		}
		emit(event{stats: &st})
		if len(st.Calls) == 0 || !kit.Any() {
			return nil
		}
		msgs = append(msgs, engine.Message{Role: "assistant", Content: text.String(), Reasoning: thinking.String(), ToolCalls: st.Calls})
		for _, c := range st.Calls {
			if key := c.Function.Name + c.Function.Arguments; key == last {
				same++
			} else {
				last, same = key, 1
			}
			if same > 3 {
				return errors.New("the model kept repeating the same step, so it was stopped")
			}
			result, ok, err := runTool(ctx, kit, c, limit, emit)
			if err != nil || !ok {
				return err
			}
			msgs = append(msgs, engine.Message{Role: "tool", ToolID: c.ID, Content: result})
			kit.Learn(engine.Message{ToolCalls: []engine.ToolCall{c}}, msgs[len(msgs)-1])
		}
		if step == maxSteps {
			return fmt.Errorf("stopped after %d steps; send \"continue\" to go on", maxSteps)
		}
		emit(event{begin: true, status: "reading the result"})
	}
}

// runTool runs one call. ok is false when the user declined it.
func runTool(ctx context.Context, kit *agent.Tools, c engine.ToolCall, limit int, emit func(event)) (result string, ok bool, err error) {
	act, err := kit.Plan(c, limit)
	if err != nil {
		result = "Error: " + err.Error()
		emit(event{step: &toolStep{id: c.ID, title: c.Function.Name, state: "failed", result: result}})
		return result, true, nil
	}
	s := toolStep{id: c.ID, title: act.Title, command: act.Command, diff: act.Diff, state: "running"}
	if act.Kind != agent.Read {
		s.state = "waiting"
		reply := make(chan bool, 1)
		emit(event{step: &s, ask: &ask{action: act, reply: reply}, status: "waiting for you"})
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case yes := <-reply:
			if !yes {
				emit(event{result: &toolStep{state: "declined", result: declined}})
				return declined, false, nil
			}
		}
	} else {
		emit(event{step: &s})
	}
	emit(event{result: &toolStep{state: "running"}, status: "working"})
	out, err := act.Do(ctx)
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if err != nil {
		out = "Error: " + err.Error()
		emit(event{result: &toolStep{state: "failed", result: out}})
	} else {
		emit(event{result: &toolStep{state: "done", result: out}})
	}
	return out, true, nil
}

const declined = "The user declined this."

// shorten empties old tool results when the conversation outgrows the context.
func shorten(msgs []engine.Message, ctx int) []engine.Message {
	total := 0
	for _, m := range msgs {
		total += len(m.Content)
		for _, c := range m.ToolCalls {
			total += len(c.Function.Arguments)
		}
	}
	out := append([]engine.Message(nil), msgs...)
	const gone = "[removed to save space; call the tool again if you need this]"
	for i := 0; i < len(out)-1 && total > ctx*2; i++ {
		if n := len(out[i].Content) - len(gone); out[i].Role == "tool" && n > 0 {
			out[i].Content = gone
			total -= n
		}
	}
	return out
}

// messages turns the chat into what the engine expects. Every tool call needs a
// result, so calls that never ran get one saying so.
func messages(turns []turn) []engine.Message {
	lastUser := 0
	for i, t := range turns {
		if t.user {
			lastUser = i
		}
	}
	var out []engine.Message
	for i, t := range turns {
		switch {
		case t.tool != nil:
		case t.user:
			out = append(out, engine.Message{Role: "user", Content: t.text})
		default:
			m := engine.Message{Role: "assistant", Content: t.text}
			if i > lastUser {
				m.Reasoning = t.thinking
			}
			if t.stats != nil {
				m.ToolCalls = t.stats.Calls
			}
			out = append(out, m)
			for _, c := range m.ToolCalls {
				res := "Not run: the user stopped before this step."
				for _, r := range turns[i+1:] {
					if r.tool == nil {
						break
					}
					if r.tool.id == c.ID && r.tool.result != "" {
						res = r.tool.result
					}
				}
				out = append(out, engine.Message{Role: "tool", ToolID: c.ID, Content: res})
			}
		}
	}
	return out
}

// ---- approval ----

// asked decides from the current mode, or shows the approval panel.
func (c *chat) asked(a *App, q *ask) {
	act := q.action
	switch {
	case act.Kind == agent.Write && a.mode == toolsEdits && !act.Sensitive,
		act.Kind == agent.Command && a.commands[act.Command],
		act.Kind == agent.Visit && a.anyPage:
		q.reply <- true
		return
	}
	q.armed = time.Now().Add(600 * time.Millisecond)
	c.ask = q
	a.layout()
	if a.screen != screenChat {
		a.toastf("the model is waiting for your approval in /chat")
	}
}

func (c *chat) answer(a *App, yes bool) {
	c.ask.reply <- yes
	c.ask = nil
	a.layout()
}

// askKey handles a key while the panel is open. Keys typed just before it
// appeared must not approve anything, so they are dropped until a short pause.
func (c *chat) askKey(a *App, k tea.KeyMsg) {
	if time.Now().Before(c.ask.armed) {
		c.ask.armed = time.Now().Add(600 * time.Millisecond)
		return
	}
	switch k.String() {
	case "y":
		c.answer(a, true)
	case "a":
		if act := c.ask.action; act.Kind == agent.Command {
			a.commands[act.Command] = true
		} else if act.Kind == agent.Visit {
			a.anyPage = true
		} else if act.Sensitive {
			return
		} else {
			a.mode = toolsEdits
		}
		c.answer(a, true)
	case "n":
		c.answer(a, false)
	case "esc":
		c.stop()
	case "up":
		c.ask.off--
	case "down":
		c.ask.off++
	case "pgup":
		c.ask.off -= 8
	case "pgdown":
		c.ask.off += 8
	}
}

func diffLines(d []agent.Line, w int) []string {
	var out []string
	for _, l := range d {
		st, mark := sMuted, "  "
		switch l.Op {
		case '+':
			st, mark = sGreen, "+ "
		case '-':
			st, mark = sRed, "- "
		case '@':
			out = append(out, sFaint.Render("  ⋯ "+l.Text))
			continue
		}
		for i, s := range strings.Split(ansi.Hardwrap(agent.Reveal(l.Text), max(1, w-2), true), "\n") {
			if i > 0 {
				mark = "  "
			}
			out = append(out, st.Render(mark+s))
		}
	}
	return out
}

func changes(d []agent.Line) string {
	add, del := agent.Count(d)
	s := sGreen.Render(fmt.Sprintf("+%d", add))
	if del > 0 {
		s += " " + sRed.Render(fmt.Sprintf("-%d", del))
	}
	return s
}

// askView draws the approval panel in at most h lines.
func (c *chat) askView(a *App, w, h int) string {
	act, in := c.ask.action, w-4
	var body []string
	title := sBold.Render(agent.Reveal(act.Title))
	always := "yes, and allow file changes until I quit"
	note := ""
	switch {
	case act.Kind == agent.Command || act.Kind == agent.Visit:
		for _, l := range strings.Split(ansi.Hardwrap(agent.Reveal(act.Command), max(1, in-2), true), "\n") {
			body = append(body, sText.Render("  "+l))
		}
		always = "yes, and allow this exact command until I quit"
		note = "Commands can reach outside this folder."
		if act.Kind == agent.Visit {
			always = "yes, and any other page until I quit"
			note = "The model put this address together itself. Whatever is in it is sent to that site."
		}
	default:
		body = diffLines(act.Diff, in)
		if len(act.Diff) > 0 {
			title += "  " + changes(act.Diff)
		}
		if act.Sensitive {
			always = ""
			note = "This is a hidden file. Other programs may run or trust what is in it."
		}
	}
	room := max(3, h-8)
	c.ask.off = min(max(0, c.ask.off), max(0, len(body)-room))
	from := c.ask.off
	to := min(len(body), from+room)
	out := []string{title, ""}
	out = append(out, body[from:to]...)
	if len(body) > room {
		out = append(out, sYellow.Render(fmt.Sprintf("  lines %d to %d of %d, ↑↓ to see the rest", from+1, to, len(body))))
	} else if len(body) > 0 {
		out = append(out, "")
	}
	if note != "" {
		out = append(out, sYellow.Render(fit(note, in)))
	}
	keys := sAccent.Render("y") + sText.Render(" yes")
	if always != "" {
		keys += "   " + sAccent.Render("a") + sText.Render(" "+always)
	}
	out = append(out, fit(keys+"   "+sAccent.Render("n")+sText.Render(" no"), in))
	for i := range out {
		out[i] = fit(out[i], in)
	}
	where := ""
	if a.box != nil && act.Kind != agent.Visit {
		where = sMuted.Render(tilde(a.box.Dir))
	}
	return footer(inputBox(strings.Join(out, "\n"), w, cYellow), w, cYellow, sYellow.Render("the model is asking"), where)
}

// footer writes labels into the bottom border of a box of width w.
func footer(box string, w int, edge lipgloss.TerminalColor, l, r string) string {
	lines := strings.Split(box, "\n")
	e := lipgloss.NewStyle().Foreground(edge)
	room := w - 8 - ansi.StringWidth(l) - ansi.StringWidth(r)
	if room < 1 || r == "" {
		r, room = "", w-6-ansi.StringWidth(l)
		if room < 0 {
			return box
		}
		lines[len(lines)-1] = e.Render("╰─ ") + l + " " + e.Render(strings.Repeat("─", room)+"─╯")
	} else {
		lines[len(lines)-1] = e.Render("╰─ ") + l + " " + e.Render(strings.Repeat("─", room)) + " " + r + e.Render(" ─╯")
	}
	return strings.Join(lines, "\n")
}

// render draws a finished or running step in the chat.
func (t *toolStep) render(a *App, w int) string {
	icon, state := sGreen.Render("●"), ""
	switch t.state {
	case "running":
		icon = a.spin()
	case "waiting":
		icon, state = sYellow.Render("●"), sYellow.Render("  needs your approval")
	case "failed":
		icon = sRed.Render("●")
	case "declined", "stopped":
		icon, state = sFaint.Render("●"), sMuted.Render("  "+t.state)
	}
	head := t.title
	if t.command != "" && t.title == "Open a web page" {
		head = "Open " + t.command
	} else if t.command != "" {
		head = "$ " + strings.SplitN(t.command, "\n", 2)[0]
	}
	head = icon + " " + sText.Render(agent.Reveal(head))
	if len(t.diff) > 0 {
		head += "  " + changes(t.diff)
	}
	out := []string{fit(head+state, w-2)}
	var more []string
	switch {
	case t.state == "failed":
		more = strings.Split(sRed.Render(wrap(agent.Reveal(t.result), w-6)), "\n")
	case len(t.diff) > 0 && t.state != "waiting":
		more = diffLines(t.diff, w-6)
	case t.command != "" || a.showThinking:
		if t.result != "" && t.state == "done" {
			more = strings.Split(sMuted.Render(wrap(agent.Reveal(t.result), w-6)), "\n")
		}
	}
	if n := len(more); n > 10 && !a.showThinking {
		more = append(more[:9:9], sFaint.Render(fmt.Sprintf("%d more lines (ctrl+t to show)", n-9)))
	}
	for _, l := range more {
		out = append(out, "  "+l)
	}
	return strings.Join(out, "\n")
}

func (a *App) toolsPicker() *picker {
	desc := [...]string{
		"The model can only talk.",
		"It reads, searches and lists files in this folder freely. It shows you every change and every command first.",
		"It also creates and edits files in this folder without asking, until you quit. Commands and hidden files still ask.",
	}
	var items []item
	for m := toolsOff; m <= toolsEdits; m++ {
		it := item{title: m.label(), detail: wrap(desc[m], min(74, a.w-8)), value: m}
		if m == a.mode {
			it.right = sGreen.Render("now")
		}
		items = append(items, it)
	}
	title := "Tools"
	if a.box != nil {
		title += " in " + tilde(a.box.Dir)
	}
	return newPicker(title, items, func(a *App, it []item) (dialog, tea.Cmd) {
		a.setMode(it[0].value.(toolMode))
		return nil, nil
	})
}
