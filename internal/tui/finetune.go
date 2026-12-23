package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/train"
)

func (a *App) finetunePicker() *picker {
	convertible := engine.SupportedArchs()
	p := a.pickFrom("Fine-tune: choose a model to start from", func(m models.Model) bool {
		ok, _ := train.Trainable(m, convertible)
		return ok
	}, func(a *App, it []item) (dialog, tea.Cmd) { return a.dataEntry(it[0].value.(models.Model)), nil })
	for i := range p.items {
		m := p.items[i].value.(models.Model)
		if m.Kind == models.HF {
			p.items[i].detail += "\nOriginal weights: the best place to start."
		} else {
			p.items[i].detail += "\nStarts from compressed weights. The original weights give a better result; /download can fetch them."
		}
	}
	p.empty = "no model here can be trained; /download original weights of a small model, such as Qwen/Qwen3-1.7B"
	return p
}

func (a *App) dataEntry(m models.Model) *entry {
	return newEntry("Fine-tune "+m.Name+" on",
		"A .jsonl, .json or .csv file of conversations, questions and answers, or texts; a .txt or .md file to learn its writing; or a Hugging Face dataset such as tatsu-lab/alpaca.",
		"path to a file, or a dataset name",
		func(a *App, s string) (dialog, tea.Cmd, error) {
			d, err := train.Inspect(s)
			if err != nil {
				return nil, nil, err
			}
			return a.amountPicker(m, d), nil, nil
		})
}

func (a *App) amountPicker(m models.Model, d train.Data) *picker {
	what := d.Format
	if d.Examples > 0 {
		what = fmt.Sprintf("%d examples of %s", d.Examples, d.Format)
	}
	var items []item
	for _, o := range []struct {
		epochs      int
		title, desc string
	}{
		{1, "Light", "One pass over the data. Enough for large sets, and for a first try."},
		{2, "Standard", "Two passes. A good start for a few hundred to a few thousand examples."},
		{3, "Thorough", "Three passes, for small sets. More passes can make it repeat the data word for word."},
	} {
		items = append(items, item{title: o.title, right: sMuted.Render(fmt.Sprintf("%d pass%s", o.epochs, map[bool]string{true: "es"}[o.epochs > 1])), detail: o.desc, value: o.epochs})
	}
	p := newPicker("How much to train on "+what, items, func(a *App, it []item) (dialog, tea.Cmd) {
		return a.confirmFinetune(train.NewPlan(m, d, it[0].value.(int), a.cfg.Device)), nil
	})
	p.move(1)
	return p
}

func (a *App) confirmFinetune(p train.Plan) dialog {
	var b []string
	b = append(b, fmt.Sprintf("%s, trained on %s, %d pass%s.", strings.TrimSpace(p.Base.Name+" "+p.Base.Quant), p.Data.Spec, p.Epochs, map[bool]string{true: "es"}[p.Epochs > 1]),
		fmt.Sprintf("The result is a new model, %s %s. The original stays as it is.", p.Name, p.Quant.Name), "")
	gpu := a.gpu.Total > 0 && p.Device != config.CPU
	if gpu {
		if need, free := p.GPUNeed(), a.vram(); need > free {
			b = append(b, sYellow.Render(fmt.Sprintf("It needs about %s of GPU memory and %s is free%s. It may fail or slow down.", models.Bytes(need), models.Bytes(free), a.othersNote(", because "))))
		} else {
			b = append(b, fmt.Sprintf("Trains on the GPU, using about %s of its memory.", models.Bytes(need)))
		}
	} else {
		b = append(b, sYellow.Render("Trains on the CPU, which is many times slower. Best for small models and small sets."))
	}
	if _, free := engine.RAM(); p.RAMNeed() > free {
		b = append(b, sYellow.Render(fmt.Sprintf("Afterwards it needs about %s of memory to put it together, and %s is free.", models.Bytes(p.RAMNeed()), models.Bytes(free))))
	}
	b = append(b, fmt.Sprintf("Uses up to %s of disk on the way. Chat waits while it trains.", models.Bytes(p.DiskNeed())))
	if !train.Ready() {
		b = append(b, "", fmt.Sprintf("First it installs PyTorch and the training libraries into %s, about %s.", tilde(train.Dir()), models.Bytes(train.InstallSize)))
	}
	if p.Data.Path == "" {
		b = append(b, "The dataset is downloaded from Hugging Face.")
	}
	return &confirm{title: "Start fine-tuning?", body: strings.Join(b, "\n"), yes: "start", onYes: func(a *App) (dialog, tea.Cmd) {
		if free := engine.FreeDisk(config.ModelsDir()); p.DiskNeed()+2<<30 > free {
			a.toastf("needs about %s of disk, only %s is free", models.Bytes(p.DiskNeed()), models.Bytes(free))
			return nil, nil
		}
		eng := a.eng
		a.jobs.Start("Fine-tune "+p.Name, func(ctx context.Context, j *jobs.Job) error {
			_, err := train.Run(ctx, j, p, func(ctx context.Context) (func(), error) {
				j.Step("waiting for the GPU", -1)
				return eng.Reserve(ctx, "fine-tuning")
			})
			return err
		})
		a.jobCur = 0
		a.show(screenJobs)
		return nil, nil
	}}
}
