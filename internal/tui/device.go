package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
)

const deviceTitle = "Run models on"

func deviceLabel(d config.Device) string {
	return map[config.Device]string{config.Auto: "auto", config.GPU: "GPU only", config.CPU: "CPU only"}[d]
}

// place says how much of a model would be on the GPU, and whether it would run
// at all with the current choice of device.
func (a *App) place(need, ram int64) (onGPU int64, ok bool) {
	switch a.cfg.Device {
	case config.CPU:
		return 0, need <= ram
	case config.GPU:
		return need, need <= a.vram()
	}
	return min(need, a.vram()), need <= a.vram()+ram
}

type holdersMsg []engine.Holder

func holdersHelp(hs []engine.Holder) string {
	s := "enter select"
	if len(hs) > 0 && hs[0].Used >= 256<<20 {
		s += "   " + hs[0].String()
	}
	return s
}

// openDevices shows the GPU switch, and looks up what else is on the GPU.
func (a *App) openDevices() tea.Cmd {
	a.dialog = a.devicePicker()
	eng := a.eng
	return func() tea.Msg { return holdersMsg(eng.Others()) }
}

func (a *App) devicePicker() *picker {
	desc := map[config.Device]string{
		config.Auto: "Puts as much of the model on the GPU as fits, and the rest on the CPU.",
		config.GPU:  "Keeps the whole model on the GPU, for full speed. If it does not fit, it is not loaded and you are told why.",
		config.CPU:  "Slower, but leaves the GPU to your other programs.",
	}
	var items []item
	cur := 0
	for i, d := range []config.Device{config.Auto, config.GPU, config.CPU} {
		it := item{title: deviceLabel(d), detail: wrap(desc[d], min(74, a.w-8)), value: d}
		if a.model != nil {
			try := *a
			try.cfg.Device = d
			it.right = sMuted.Render(a.model.Name+"  ") + try.fitBadge(try.need(*a.model), freeRAM()+a.ourRAM())
		}
		if d == config.GPU && a.gpu.Total == 0 {
			it.right, it.disabled = sFaint.Render("no NVIDIA GPU found"), true
		}
		if d == a.cfg.Device {
			cur = i
			it.right = sGreen.Render("now  ") + it.right
		}
		items = append(items, it)
	}
	p := newPicker(deviceTitle, items, func(a *App, it []item) (dialog, tea.Cmd) {
		return nil, a.setDevice(it[0].value.(config.Device))
	})
	p.help = holdersHelp(nil)
	p.move(cur)
	return p
}

// setDevice switches where models run, and reloads the current one there.
func (a *App) setDevice(d config.Device) tea.Cmd {
	if d == a.cfg.Device {
		return nil
	}
	if b := a.busyWith(); b != "" {
		a.toastf("%s is still running, switch when it is done", b)
		return nil
	}
	a.cfg.Device = d
	a.toastf("models run on: %s", strings.Replace(deviceLabel(d), "auto", "auto, GPU first", 1))
	a.saveConfig()
	a.shelf.sync(a)
	// After a failed load the notice is still up: try again on the new device.
	if a.loaded(a.model) || a.chat.notice != "" {
		return a.chat.load(a)
	}
	return nil
}
