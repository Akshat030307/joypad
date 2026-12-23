package tui

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/history"
	"github.com/Akshat030307/joypad/internal/models"
)

// save writes the chat to disk, or removes it when nothing is left of it.
func (c *chat) save(a *App) {
	if !a.cfg.SaveChats {
		return
	}
	var out []history.Turn
	var first string
	in := history.Info{ID: c.id, Created: c.created, Updated: time.Now()}
	for i, t := range c.turns {
		h := history.Turn{User: t.user, Text: t.text, Thinking: t.thinking, Model: t.model, Stats: t.stats, Stopped: t.stopped}
		if s := t.tool; s != nil {
			h.Tool = &history.Step{ID: s.id, Title: s.title, Command: s.command, Diff: s.diff, State: s.state, Result: s.result}
			if s.state == "running" || s.state == "waiting" {
				h.Tool.State = "stopped"
			}
		} else if !t.user && t.stats == nil {
			if i == len(c.turns)-1 && t.text == "" {
				break // nothing has arrived yet
			}
			h.Stopped = true
		}
		if t.user {
			in.Turns++
			if first == "" {
				first = t.text
			}
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		if c.id != "" {
			_ = history.Delete(c.id)
			c.id = ""
		}
		return
	}
	if c.id == "" {
		c.id, c.created = history.NewID(), time.Now()
		in.ID, in.Created = c.id, c.created
	}
	in.Title = history.Title(first)
	if a.model != nil {
		in.Model, in.Name = a.model.Path, a.model.Name+" "+a.model.Quant
	}
	if a.box != nil {
		in.Dir = a.box.Dir
	}
	if err := history.Save(in, out); err != nil {
		a.toastf("could not save this chat: %v", err)
	}
}

// clear starts an empty chat. The old one is already on disk.
func (c *chat) clear() {
	c.turns, c.notice, c.id = nil, "", ""
}

// resume opens a saved chat, with the model it last used if that is still here.
func (a *App) resume(id string) tea.Cmd {
	c := a.chat
	if c.run != nil {
		a.toastf("still working, esc to stop")
		return nil
	}
	in, turns, err := history.Load(id)
	if err != nil {
		a.toastf("could not open that chat: %v", err)
		return nil
	}
	c.clear()
	c.id, c.created = in.ID, in.Created
	for _, h := range turns {
		t := turn{user: h.User, text: h.Text, thinking: h.Thinking, model: h.Model, stats: h.Stats, stopped: h.Stopped}
		if s := h.Tool; s != nil {
			t.tool = &toolStep{id: s.ID, title: s.Title, command: s.Command, diff: s.Diff, state: s.State, result: s.Result}
		}
		c.turns = append(c.turns, t)
	}
	a.show(screenChat)
	c.view.GotoBottom()
	if a.mode != toolsOff && a.box != nil && in.Dir != "" && in.Dir != a.box.Dir {
		a.toastf("this chat was about %s, but tools work in %s", tilde(in.Dir), tilde(a.box.Dir))
	}
	for _, m := range a.lib {
		if m.Path == in.Model && m.Runnable() {
			return a.use(m)
		}
	}
	if a.model != nil {
		a.toastf("%s is gone, so this continues with %s", in.Name, a.model.Name)
	} else {
		a.toastf("%s is gone; ctrl+o to choose another model", in.Name)
	}
	return nil
}

func ago(t time.Time) string {
	now := time.Now()
	day := func(t time.Time) time.Time { y, m, d := t.Date(); return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	switch n := int(day(now).Sub(day(t)).Hours() / 24); {
	case n <= 0:
		return t.Format("15:04")
	case n == 1:
		return "yesterday"
	case n < 7:
		return t.Format("Monday")
	case t.Year() == now.Year():
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

func (a *App) chatsPicker() *picker {
	var items []item
	for _, in := range history.List() {
		it := item{title: in.Title, right: sMuted.Render(in.Name+"  ") + sFaint.Render(right(ago(in.Updated), 11)), search: in.Name + " " + in.Dir, value: in}
		n := "1 message"
		if in.Turns != 1 {
			n = fmt.Sprintf("%d messages", in.Turns)
		}
		it.detail = n + " · " + tilde(in.Dir)
		if in.ID == a.chat.id {
			it.detail += " · open now"
		}
		items = append(items, it)
	}
	p := newPicker("Chats", items, func(a *App, it []item) (dialog, tea.Cmd) {
		if id := it[0].value.(history.Info).ID; id != a.chat.id {
			return nil, a.resume(id)
		}
		a.show(screenChat)
		return nil, nil
	})
	p.wide, p.empty = true, "no saved chats yet"
	p.help = "enter open  del delete"
	if !a.cfg.SaveChats {
		p.help += "   saving is off, see /settings"
	}
	p.onDelete = func(a *App, it item) dialog {
		in := it.value.(history.Info)
		if in.ID == a.chat.id && a.chat.run != nil {
			a.toastf("still working, esc to stop")
			return p
		}
		return &confirm{title: "Permanently delete this chat?", body: in.Title, yes: "delete", danger: true, onYes: func(a *App) (dialog, tea.Cmd) {
			if err := history.Delete(in.ID); err != nil {
				a.toastf("could not delete it: %v", err)
			} else if in.ID == a.chat.id {
				a.chat.clear()
				a.chat.refresh(a)
			}
			return a.chatsPicker(), nil
		}}
	}
	return p
}

// need estimates the memory m takes with the current settings.
func (a *App) need(m models.Model) int64 {
	return a.tuning(m).Need(m, a.cfg.Context)
}
