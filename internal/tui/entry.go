package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// entry asks for one line of text.
type entry struct {
	title, hint, err string
	in               textinput.Model
	onEnter          func(a *App, value string) (dialog, tea.Cmd, error)
}

func newEntry(title, hint, placeholder string, onEnter func(*App, string) (dialog, tea.Cmd, error)) *entry {
	in := textinput.New()
	in.Prompt, in.Placeholder = "", placeholder
	in.PlaceholderStyle, in.TextStyle = sFaint, sText
	in.Focus()
	return &entry{title: title, hint: hint, in: in, onEnter: onEnter}
}

func (e *entry) Update(a *App, msg tea.Msg) (dialog, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			return nil, nil
		case "enter":
			d, cmd, err := e.onEnter(a, strings.TrimSpace(e.in.Value()))
			if err != nil {
				e.err = err.Error()
				return e, nil
			}
			return d, cmd
		}
		e.err = ""
	}
	var cmd tea.Cmd
	e.in, cmd = e.in.Update(msg)
	return e, cmd
}

func (e *entry) View(a *App) string {
	w := max(20, min(84, a.w-6))
	e.in.Width = w - 1
	note := sMuted.Render(wrap(e.hint, w))
	if e.err != "" {
		note = sRed.Render(wrap(e.err, w))
	}
	return sBox.Render(strings.Join([]string{spread(sBold.Render(e.title), sFaint.Render("esc"), w), "", e.in.View(), "", note, "", sFaint.Render("enter continue")}, "\n"))
}
