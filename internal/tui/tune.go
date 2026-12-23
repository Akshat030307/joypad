package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

func (a *App) tuning(m models.Model) engine.Tuning { return engine.TuningFor(m, a.cfg.Device) }

func speedText(s engine.Speed) string {
	t := fmt.Sprintf("%.1f tok/s, reads %.0f", s.Reply, s.Read)
	if s.Layers > 0 && s.GPULayers < s.Layers {
		t += fmt.Sprintf(", %d/%d layers on GPU", s.GPULayers, s.Layers)
	}
	return t
}

func (a *App) tunePicker() *picker {
	p := a.pickFrom("Tune: choose a model", models.Model.Runnable, func(a *App, it []item) (dialog, tea.Cmd) {
		m := it[0].value.(models.Model)
		if t, ok := engine.TunedFor(m, a.cfg.Device); ok {
			return a.tunedPicker(m, t), nil
		}
		return nil, a.startTune(m)
	})
	for i := range p.items {
		it := &p.items[i]
		m := it.value.(models.Model)
		it.right = sFaint.Render("not tuned")
		if t, ok := engine.TunedFor(m, a.cfg.Device); ok {
			it.right = sGreen.Render("tuned")
			it.detail += "\n" + t.Use.String()
		} else {
			it.detail += "\nTries about ten settings and keeps the fastest. Takes a few minutes."
		}
		it.right = sAccent.Render(m.Quant) + "  " + it.right
	}
	p.help = "enter tune, or see the result   for: " + deviceLabel(a.cfg.Device)
	return p
}

// tunedPicker shows what tuning found and lets the user choose.
func (a *App) tunedPicker(m models.Model, t engine.Tuned) *picker {
	type pick struct {
		use   engine.Tuning
		again bool
	}
	var items []item
	add := func(title string, s engine.Speed, use engine.Tuning, detail string) {
		it := item{title: title, right: sMuted.Render(speedText(s)), detail: detail, value: pick{use: use}}
		if use == t.Use {
			it.right = sGreen.Render("in use  ") + it.right
		}
		items = append(items, it)
	}
	best := t.Choices[0]
	if best.Tuning != (engine.Tuning{}) {
		d := best.Tuning.String()
		if best.Tuning.KV != "" {
			d += ".\nCompressing the context memory can change answers very slightly."
		}
		add(fmt.Sprintf("Fastest with %d context", t.Ctx), best.Speed, best.Tuning, d)
	}
	for _, c := range t.Choices[1:] {
		add(fmt.Sprintf("Smaller context, %d", c.Tuning.Ctx), c.Speed, c.Tuning, "The model sees less of a long chat, which leaves more room for it on the GPU.\n"+c.Tuning.String())
	}
	add("Default settings", t.Default, engine.Tuning{}, fmt.Sprintf("Measured %s, with a context of %d.", t.When.Format("2 January"), t.Ctx))
	items = append(items, item{title: "Tune again", detail: "Worth it after changing the context size, or when the GPU has more or less free memory.", value: pick{again: true}})
	p := newPicker("Tuning of "+m.Name+" "+m.Quant+", "+deviceLabel(t.Device), items, func(a *App, it []item) (dialog, tea.Cmd) {
		v := it[0].value.(pick)
		if v.again {
			return nil, a.startTune(m)
		}
		if b := a.busyWith(); b != "" {
			a.toastf("%s is still running", b)
			return a.dialog, nil
		}
		t.Use = v.use
		if err := engine.SaveTuned(t); err != nil {
			a.toastf("could not save: %v", err)
			return nil, nil
		}
		a.shelf.sync(a)
		a.toastf("saved for %s", m.Name)
		if a.loaded(&m) && a.loaded(a.model) {
			return nil, a.chat.load(a)
		}
		return nil, nil
	})
	p.wide = true
	return p
}

func (a *App) startTune(m models.Model) tea.Cmd {
	if b := a.busyWith(); b != "" {
		a.toastf("%s is still running", b)
		return nil
	}
	dev, size := a.cfg.Device, a.cfg.Context
	if m.CtxTrain > 0 {
		size = min(size, int(m.CtxTrain))
	}
	a.jobs.Start("Tune "+m.Name+" "+m.Quant+", "+deviceLabel(dev), func(ctx context.Context, j *jobs.Job) error { return a.eng.Tune(ctx, j, m, size, dev) })
	a.jobCur = 0
	a.show(screenJobs)
	return nil
}
