package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/weekly"
)

// ---- deleting ----

func (a *App) deletePicker() *picker {
	return a.pickFrom("Delete: choose a model", func(models.Model) bool { return true }, func(a *App, it []item) (dialog, tea.Cmd) {
		return a.confirmDelete(it[0].value.(models.Model)), nil
	})
}

// confirmDelete returns the question to ask, or nil when m cannot be deleted.
func (a *App) confirmDelete(m models.Model) dialog {
	r, err := models.PlanRemoval(m)
	if err != nil {
		a.toastf("%v", err)
		return nil
	}
	var files []string
	for i, f := range r.Files {
		if i == 6 {
			files = append(files, fmt.Sprintf("and %d more files", len(r.Files)-i))
			break
		}
		files = append(files, tilde(f))
	}
	body := m.Name + " " + m.Quant + "\n\n" + strings.Join(files, "\n") + "\n\nThis frees " + models.Bytes(r.Size) + " and cannot be undone."
	return &confirm{title: "Permanently delete this model?", body: body, yes: "delete", danger: true, onYes: func(a *App) (dialog, tea.Cmd) {
		inUse := a.chat.run != nil && a.model != nil && a.model.Path == m.Path || a.compare != nil && a.compare.run != nil
		if inUse || a.eng.Busy() || a.jobs.Active("Quantize "+m.Name+" ") {
			a.toastf("%s may be in use; wait for it to finish or stop it", m.Name)
			return nil, nil
		}
		if a.loaded(&m) {
			a.eng.Unload()
		}
		if err := r.Run(false); err != nil {
			a.toastf("could not delete %s: %v", m.Name, err)
			return nil, a.scan()
		}
		if a.model != nil && a.model.Path == m.Path {
			a.model, a.cfg.LastModel = nil, ""
			a.saveConfig()
		}
		var left []models.Model
		for _, x := range a.lib {
			if x.Path != m.Path {
				left = append(left, x)
			}
		}
		a.lib = left
		a.shelf.sync(a)
		a.toastf("%s deleted, %s freed", m.Name, models.Bytes(r.Size))
		return nil, a.scan()
	}}
}

// ---- models to test this week ----

type weeklyMsg struct {
	list weekly.List
	err  error
}

const weeklyTitle = "Models to test this week"

func (a *App) refreshWeekly() tea.Cmd {
	return func() tea.Msg {
		l, err := weekly.Refresh(context.Background(), func(string) {})
		return weeklyMsg{l, err}
	}
}

func (a *App) gotWeekly(m weeklyMsg) tea.Cmd {
	p, open := a.dialog.(*picker)
	open = open && p.title == weeklyTitle
	if m.err != nil {
		a.toastf("could not refresh the weekly list: %v", m.err)
		if open {
			p.empty = "could not fetch the list: " + m.err.Error()
		}
		return nil
	}
	a.shelf.week = m.list
	a.shelf.sync(a)
	if open {
		a.dialog = a.weeklyPicker()
	}
	return nil
}

func (a *App) weeklyPicker() dialog {
	l := a.shelf.week
	var items []item
	for _, p := range l.Picks {
		it := item{title: p.Name, search: p.Repo + " " + p.Quant, value: p,
			right:  sAccent.Render(right(p.Quant, 8)) + sMuted.Render(right(models.Count(p.Params), 7)+right(models.Bytes(p.Size), 9)) + "  " + fitStyle(p.Fit),
			detail: p.Repo + "\n" + strings.Trim(fmt.Sprintf("released %s · %s downloads · %d likes · %s", p.Age(), models.Count(uint64(p.Downloads)), p.Likes, p.Note), " ·")}
		if p.Have() {
			it.disabled, it.right = true, sFaint.Render("downloaded")
		}
		items = append(items, it)
	}
	p := newPicker(weeklyTitle, items, func(a *App, it []item) (dialog, tea.Cmd) { return a.confirmPick(it[0].value.(weekly.Pick)), nil })
	p.wide = true
	p.help = "enter download"
	if !l.Fetched.IsZero() {
		p.help += "   list from " + l.Fetched.Format("Monday 2 January")
	}
	p.empty = "fetching the list, this takes about 10 seconds"
	return p
}

func fitStyle(f string) string {
	if strings.HasPrefix(f, "fits") {
		return sGreen.Render(fit(f, 9))
	}
	return sYellow.Render(fit(f, 9))
}

func (a *App) confirmPick(p weekly.Pick) dialog {
	if a.jobs.Active(p.Title()) {
		a.toastf("%s is already downloading, see /jobs", p.Name)
		return nil
	}
	body := fmt.Sprintf("%s\n%s\n\nFrom %s\n%s is free on this disk.", p.Name, p.Summary(), p.Repo, models.Bytes(engine.FreeDisk(config.ModelsDir())))
	return &confirm{title: "Download this model?", body: body, yes: "download", onYes: func(a *App) (dialog, tea.Cmd) {
		a.jobs.Start(p.Title(), p.Download)
		a.toastf("downloading %s, see /jobs", p.Name)
		return nil, nil
	}}
}
