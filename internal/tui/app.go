// Package tui is the terminal interface.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"github.com/Akshat030307/joypad/internal/agent"
	"github.com/Akshat030307/joypad/internal/api"
	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/hf"
	"github.com/Akshat030307/joypad/internal/history"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/weekly"
)

type screen int

const (
	screenChat screen = iota
	screenCompare
	screenBench
	screenJobs
)

type (
	scanMsg []models.Model
	gpuMsg  engine.GPU
	tickMsg time.Time
)

// App is the root of the interface.
type App struct {
	w, h   int
	cfg    config.Config
	eng    *engine.Engine
	jobs   *jobs.Manager
	lib    []models.Model
	model  *models.Model
	server *engine.Server // last server used for chat
	gpu    engine.GPU
	others int64 // VRAM used by other programs, sampled while nothing of ours is loaded

	screen  screen
	chat    *chat
	compare *compare
	dialog  dialog

	shelf    *shelf
	api      *api.Server // nil when off
	box      *agent.Box  // tools for the working folder, nil if it cannot be opened
	mode     toolMode
	commands map[string]bool // commands allowed for this session
	anyPage  bool            // so is opening any web page

	scanning     bool
	resumeLast   bool // open the latest chat once the size is known
	seenJobs     map[int]jobs.Status
	jobCur       int
	benchOff     int
	showThinking bool
	toast        string
	toastAt      time.Time
	ticks        int
	md           *glamour.TermRenderer
	mdW          int
}

// Start says what to show first.
type Start struct {
	Chats    bool // the list of earlier chats
	Continue bool // the latest chat
}

// Run starts the interface and blocks until the user quits.
func Run(start Start) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("reading config: %w", err)
	}
	a := &App{cfg: cfg, eng: engine.New(), jobs: &jobs.Manager{}, lib: models.LoadCache(), chat: newChat(), seenJobs: map[int]jobs.Status{}, commands: map[string]bool{}}
	if a.box, err = agent.Open("."); err == nil && cfg.Tools {
		a.mode = toolsAsk
	}
	a.gpu = engine.QueryGPU()
	a.others = a.gpu.Used
	a.restoreModel()
	lipgloss.HasDarkBackground() // ask the terminal once, before we take over input
	a.shelf = newShelf()
	a.shelf.sync(a)
	if cfg.API {
		a.startAPI()
	}
	if start.Chats {
		a.dialog = a.chatsPicker()
	}
	a.resumeLast = start.Continue
	_, err = tea.NewProgram(a, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus()).Run()
	signal.Ignore(os.Interrupt) // a second ctrl+c must not cut the cleanup short
	if r := a.chat.run; r != nil {
		r.cancel()
		for range r.ch { // a running command must be stopped, not abandoned
		}
		if a.chat.dirty {
			a.chat.save(a)
		}
	}
	if a.api != nil {
		a.api.Close()
	}
	if a.compare != nil && a.compare.run != nil {
		a.compare.run.cancel()
	}
	a.jobs.Shutdown()
	a.eng.Unload()
	return err
}

func (a *App) restoreModel() {
	if a.model != nil || a.cfg.LastModel == "" {
		return
	}
	for _, m := range a.lib {
		if m.Path == a.cfg.LastModel && m.Runnable() {
			a.model = &m
			return
		}
	}
}

func (a *App) scan() tea.Cmd {
	if a.scanning {
		return nil
	}
	a.scanning = true
	dirs := a.cfg.ModelDirs
	return func() tea.Msg {
		ms := models.Scan(models.Options{Dirs: dirs, Supported: engine.SupportedArchs()})
		_ = models.SaveCache(ms) // only a startup optimisation
		return scanMsg(ms)
	}
}

func tick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}
func pollGPU() tea.Msg { return gpuMsg(engine.QueryGPU()) }

func (a *App) Init() tea.Cmd { return tea.Batch(tick(), a.scan(), pollGPU, a.shelf.start()) }

func (a *App) saveConfig() {
	if err := a.cfg.Save(); err != nil {
		a.toastf("could not save settings: %v", err)
	}
}

func (a *App) toastf(f string, args ...any) {
	a.toast, a.toastAt = fmt.Sprintf(f, args...), time.Now()
}

func (a *App) open(d dialog) tea.Cmd { a.dialog = d; return nil }
func (a *App) show(s screen)         { a.screen = s; a.layout() }

// busy names whatever is using the engine, or returns "".
func (a *App) busy() string {
	switch {
	case a.eng.Busy():
		return "a benchmark or tuning"
	case a.compare != nil && a.compare.run != nil:
		return "the comparison"
	case a.chat.run != nil:
		return "the chat"
	}
	return ""
}

// busyWith is busy, but also counts other programs using our models.
func (a *App) busyWith() string {
	if b := a.busy(); b != "" {
		return b
	}
	if a.api != nil && a.api.Active() > 0 {
		return "a request from another program"
	}
	return ""
}

// vram is the GPU memory our models can use.
func (a *App) vram() int64 { return max(0, a.gpu.Total-a.others) }

// othersNote warns when other programs hold enough VRAM to slow models down.
func (a *App) othersNote(prefix string) string {
	if a.others < 1<<30 {
		return ""
	}
	return prefix + "other programs are using " + models.Bytes(a.others) + " of VRAM"
}

func freeRAM() int64 { _, free := engine.RAM(); return free }

func (a *App) fitBadge(need, ram int64) string {
	on, ok := a.place(need, ram)
	switch {
	case !ok && a.cfg.Device == config.GPU:
		return sRed.Render(fit("no room", 9))
	case !ok:
		return sRed.Render(fit("too big", 9))
	case on == need:
		return sGreen.Render(fit("fits GPU", 9))
	case on > 0:
		return sYellow.Render(fit("GPU+CPU", 9))
	}
	return sYellow.Render(fit("CPU", 9))
}

func (a *App) bodySize() (int, int) { return max(20, a.w-4), max(8, a.h-2) }

func (a *App) layout() {
	w, h := a.bodySize()
	a.chat.resize(a, w, h)
	if a.compare != nil {
		a.compare.resize(a, w, h)
	}
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := a.update(msg)
	if a.api != nil {
		a.api.Set(a.apiState())
	}
	return a, cmd
}

func (a *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
		a.layout()
		if a.resumeLast {
			a.resumeLast = false
			if l := history.List(); len(l) > 0 {
				return a, a.resume(l[0].ID)
			}
			a.toastf("no saved chats yet")
		}
		return a, nil
	case tickMsg:
		return a, a.onTick()
	case gpuMsg:
		a.gpu = engine.GPU(m)
		if a.busy() == "" && (a.server == nil || !a.server.Alive()) && a.compare == nil {
			a.others = a.gpu.Used
		}
		a.shelf.sync(a)
		return a, nil
	case frameMsg:
		return a, a.shelf.step(a)
	case tea.FocusMsg, tea.BlurMsg:
		_, a.shelf.blur = m.(tea.BlurMsg)
		return a, nil
	case weeklyMsg:
		return a, a.gotWeekly(m)
	case holdersMsg:
		if p, ok := a.dialog.(*picker); ok && p.title == deviceTitle {
			p.help = holdersHelp(m)
		}
		return a, nil
	case scanMsg:
		a.lib, a.scanning = m, false
		a.restoreModel()
		a.shelf.sync(a)
		if p, ok := a.dialog.(*picker); ok && p.title == modelsTitle {
			q, cur := p.input.Value(), p.cur
			fresh := a.modelPicker()
			fresh.input.SetValue(q)
			fresh.filter()
			fresh.move(cur)
			a.dialog = fresh
		}
		return a, nil
	case eventsMsg:
		if m.run == a.chat.run {
			return a, a.chat.events(a, m)
		}
		if a.compare != nil && m.run == a.compare.run {
			return a, a.compare.events(a, m)
		}
		return a, nil
	case tea.KeyMsg:
		switch m.String() {
		case "ctrl+c":
			return a, a.quit()
		case "ctrl+p":
			return a, a.open(a.palette())
		case "ctrl+o":
			return a, a.open(a.modelPicker())
		case "ctrl+f":
			a.toggleWeb()
			return a, nil
		case "ctrl+r":
			return a, a.open(a.chatsPicker())
		case "ctrl+g":
			return a, a.openDevices()
		}
	}

	if a.dialog != nil {
		d, cmd := a.dialog.Update(a, msg)
		a.dialog = d
		return a, cmd
	}
	k, isKey := msg.(tea.KeyMsg)
	switch a.screen {
	case screenChat:
		return a, a.chat.Update(a, msg)
	case screenCompare:
		return a, a.compare.Update(a, msg)
	case screenBench:
		if isKey {
			return a, a.benchKey(k)
		}
	case screenJobs:
		if isKey {
			return a, a.jobsKey(k)
		}
	}
	return a, nil
}

func (a *App) onTick() tea.Cmd {
	a.ticks++
	cmds := []tea.Cmd{tick()}
	if a.ticks%16 == 0 {
		cmds = append(cmds, pollGPU)
	}
	if a.toast != "" && time.Since(a.toastAt) > 8*time.Second {
		a.toast = ""
	}
	if a.chat.run != nil && a.screen == screenChat {
		a.chat.refresh(a) // keeps the spinner moving
	}
	for _, v := range a.jobs.Views() {
		if was, ok := a.seenJobs[v.ID]; v.Status != jobs.Running && (!ok || was == jobs.Running) {
			switch v.Status {
			case jobs.Done:
				a.toastf("%s: done", v.Title)
				cmds = append(cmds, a.scan())
			case jobs.Failed:
				a.toastf("%s: failed, see /jobs", v.Title)
			}
		}
		a.seenJobs[v.ID] = v.Status
	}
	return tea.Batch(cmds...)
}

func (a *App) quit() tea.Cmd {
	n := a.jobs.Running()
	if _, asking := a.dialog.(*confirm); n == 0 || asking {
		return tea.Quit
	}
	s := "1 job is"
	if n > 1 {
		s = fmt.Sprintf("%d jobs are", n)
	}
	return a.open(&confirm{title: "Quit?", body: s + " still running and will be cancelled. Downloads can be resumed later.", yes: "quit",
		onYes: func(*App) (dialog, tea.Cmd) { return nil, tea.Quit }})
}

func (a *App) View() string {
	if a.w < 60 || a.h < 16 {
		return "Please make the terminal at least 60x16."
	}
	w, h := a.bodySize()
	var body string
	switch a.screen {
	case screenChat:
		body = a.chat.View(a, w, h)
	case screenCompare:
		body = a.compare.View(a, w, h)
	case screenBench:
		body = a.benchView(w, h)
	case screenJobs:
		body = a.jobsView(w, h)
	}
	lines := strings.Split(block(body, w, h), "\n")
	for i := range lines {
		lines[i] = "  " + lines[i] + "  "
	}
	full := strings.Join(lines, "\n") + "\n" + a.statusBar() + "\n"
	full = block(full, a.w, a.h)
	if a.dialog != nil {
		full = overlay(full, a.dialog.View(a), a.w, a.h)
	}
	return full
}

func (a *App) statusBar() string {
	left := sMuted.Render("no model")
	if a.model != nil {
		left = sText.Render(a.model.Name) + " " + sAccent.Render(a.model.Quant)
		if s := a.server; s != nil && s.Alive() && s.Model.Path == a.model.Path {
			if p := s.Place(); p != "" {
				left += sMuted.Render(" · " + p)
			}
			if s.Ctx > 0 {
				left += sMuted.Render(fmt.Sprintf(" · ctx %d", s.Ctx))
			}
		} else {
			left += sFaint.Render(" · not loaded")
		}
	}
	if a.toast != "" {
		left = sYellow.Render(a.toast)
	}
	var r []string
	if n := a.jobs.Running(); n > 0 {
		r = append(r, a.spin()+sMuted.Render(fmt.Sprintf(" %d running", n)))
	}
	if a.scanning {
		r = append(r, sFaint.Render("scanning"))
	}
	if a.gpu.Total > 0 {
		r = append(r, sMuted.Render(fmt.Sprintf("VRAM %.1f/%.1f GB", float64(a.gpu.Used)/(1<<30), float64(a.gpu.Total)/(1<<30))))
	}
	if a.api != nil {
		s := sMuted.Render("API on")
		if a.api.Active() > 0 {
			s = a.spin() + sMuted.Render(" API")
		}
		r = append(r, s)
	}
	if a.cfg.Device != config.Auto {
		r = append(r, sAccent.Render(deviceLabel(a.cfg.Device)))
	}
	r = append(r, sFaint.Render("ctrl+p commands"))
	return "  " + spread(left, strings.Join(r, sFaint.Render("  ")), a.w-4) + "  "
}

// ---- dialogs ----

const modelsTitle = "Models"

type command struct {
	name, desc, key string
	run             func(a *App) (dialog, tea.Cmd)
}

func (a *App) palette() *picker {
	goTo := func(s screen) func(*App) (dialog, tea.Cmd) {
		return func(a *App) (dialog, tea.Cmd) { a.show(s); return nil, nil }
	}
	cmds := []command{
		{"/models", "choose a model", "ctrl+o", func(a *App) (dialog, tea.Cmd) { return a.modelPicker(), nil }},
		{"/new", "start a new chat", "", func(a *App) (dialog, tea.Cmd) {
			if a.chat.run != nil {
				a.toastf("still working, esc to stop")
				return nil, nil
			}
			a.chat.clear()
			a.show(screenChat)
			return nil, a.shelf.start()
		}},
		{"/chats", "open an earlier chat", "ctrl+r", func(a *App) (dialog, tea.Cmd) { return a.chatsPicker(), nil }},
		{"/chat", "back to the chat", "", goTo(screenChat)},
		{"/compare", "one prompt, two models", "", func(a *App) (dialog, tea.Cmd) { return a.comparePicker(nil), nil }},
		{"/quantize", "convert or shrink a model", "", func(a *App) (dialog, tea.Cmd) { return a.quantSource(), nil }},
		{"/weekly", "models to test this week", "", func(a *App) (dialog, tea.Cmd) {
			if l := weekly.Load(); l.Fetched.After(a.shelf.week.Fetched) {
				a.shelf.week = l // the weekly schedule ran meanwhile
				a.shelf.sync(a)
			}
			var cmd tea.Cmd
			if time.Since(a.shelf.week.Fetched) > 7*24*time.Hour {
				cmd = a.refreshWeekly()
			}
			return a.weeklyPicker(), cmd
		}},
		{"/download", "get models from Hugging Face", "", func(a *App) (dialog, tea.Cmd) { return newHub(), nil }},
		{"/delete", "remove a model from disk", "", func(a *App) (dialog, tea.Cmd) { return a.deletePicker(), nil }},
		{"/bench", "speed, memory and quality", "", goTo(screenBench)},
		{"/finetune", "teach a model from your own data", "", func(a *App) (dialog, tea.Cmd) { return a.finetunePicker(), nil }},
		{"/tune", "find the fastest settings for a model", "", func(a *App) (dialog, tea.Cmd) { return a.tunePicker(), nil }},
		{"/jobs", "progress of running work", "", goTo(screenJobs)},
		{"/tools", "let the model work in this folder", "shift+tab", func(a *App) (dialog, tea.Cmd) { return a.toolsPicker(), nil }},
		{"/gpu", "run models on the GPU, the CPU or both", "ctrl+g", func(a *App) (dialog, tea.Cmd) { cmd := a.openDevices(); return a.dialog, cmd }},
		{"/web", "let the model search the web, on or off", "ctrl+f", func(a *App) (dialog, tea.Cmd) { a.toggleWeb(); return nil, nil }},
		{"/api", "let editors and other programs use your models", "", func(a *App) (dialog, tea.Cmd) { return a.apiDialog(), nil }},
		{"/settings", "temperature, context, system prompt", "", func(a *App) (dialog, tea.Cmd) { return newSettings(a.cfg), nil }},
		{"/unload", "free the GPU memory", "", func(a *App) (dialog, tea.Cmd) {
			if b := a.busyWith(); b != "" {
				a.toastf("%s is still running", b)
				return nil, nil
			}
			a.toastf("model unloaded")
			return nil, func() tea.Msg { a.eng.Unload(); return pollGPU() }
		}},
		{"/rescan", "look for models on disk again", "", func(a *App) (dialog, tea.Cmd) { return nil, a.scan() }},
		{"/quit", "", "ctrl+c", func(a *App) (dialog, tea.Cmd) { cmd := a.quit(); return a.dialog, cmd }},
	}
	var items []item
	for _, c := range cmds {
		items = append(items, item{title: fit(c.name, 12) + c.desc, right: sFaint.Render(c.key), value: c})
	}
	return newPicker("Commands", items, func(a *App, it []item) (dialog, tea.Cmd) {
		a.dialog = nil
		return it[0].value.(command).run(a)
	})
}

var groupNames = map[models.Kind]string{
	models.Chat: "Ready to chat", models.Base: "Base models, text completion only", models.HF: "Hugging Face weights, convert to run",
	models.Embedding: "Embedding models", models.Other: "Found, but not runnable here",
}

func (a *App) modelItem(m models.Model, ram int64) item {
	badge := fit("", 9)
	if m.Runnable() {
		badge = a.fitBadge(a.need(m), ram)
	}
	cols := sAccent.Render(right(m.Quant, 8)) + sMuted.Render(right(models.Count(m.Params), 7)+right(models.Bytes(m.Size), 9)) + "  " + badge
	d := []string{strings.Replace(m.Path, os.Getenv("HOME"), "~", 1)}
	info := []string{m.Format}
	if m.Arch != "" {
		info = append(info, m.Arch)
	}
	if m.CtxTrain > 0 {
		info = append(info, fmt.Sprintf("trained for %d context", m.CtxTrain))
	}
	if m.Note != "" {
		info = append(info, m.Note)
	}
	return item{group: groupNames[m.Kind], title: m.Name, right: cols, detail: strings.Join(append(d, strings.Join(info, " · ")), "\n"),
		search: m.Quant + " " + m.Arch + " " + m.Source, value: m}
}

func (a *App) modelPicker() *picker {
	var items []item
	ram := freeRAM()
	for _, m := range a.lib {
		items = append(items, a.modelItem(m, ram))
	}
	p := newPicker(modelsTitle, items, func(a *App, it []item) (dialog, tea.Cmd) {
		m := it[0].value.(models.Model)
		switch {
		case m.Kind == models.HF:
			return a.quantTypes(m), nil
		case !m.Runnable():
			a.toastf("%s: %s", m.Name, m.Note)
			return a.dialog, nil
		}
		return nil, a.use(m)
	})
	p.wide = true
	p.help = "enter select" + a.othersNote("   ")
	if a.scanning && len(items) == 0 {
		p.empty = "scanning the disk for models"
	}
	return p
}

// use makes m the chat model and loads it.
func (a *App) use(m models.Model) tea.Cmd {
	if a.chat.run != nil {
		a.toastf("still working, esc to stop")
		return nil
	}
	a.model, a.cfg.LastModel = &m, m.Path
	a.shelf.sel = m.Path
	a.saveConfig()
	a.show(screenChat)
	return tea.Batch(a.shelf.animate(), a.chat.load(a))
}

func (a *App) pickFrom(title string, keep func(models.Model) bool, onPick func(*App, []item) (dialog, tea.Cmd)) *picker {
	var items []item
	ram := freeRAM()
	for _, m := range a.lib {
		if keep(m) {
			items = append(items, a.modelItem(m, ram))
		}
	}
	p := newPicker(title, items, onPick)
	p.wide = true
	return p
}

func (a *App) comparePicker(first *models.Model) *picker {
	title := "Compare: first model"
	if first != nil {
		title = "Compare " + first.Name + " " + first.Quant + " with"
	}
	return a.pickFrom(title, func(m models.Model) bool { return m.Runnable() && (first == nil || m.Path != first.Path) },
		func(a *App, it []item) (dialog, tea.Cmd) {
			m := it[0].value.(models.Model)
			if first == nil {
				return a.comparePicker(&m), nil
			}
			if a.compare != nil && a.compare.run != nil {
				a.compare.run.cancel()
			}
			a.compare = newCompare(*first, m)
			a.show(screenCompare)
			return nil, nil
		})
}

func (a *App) quantSource() *picker {
	return a.pickFrom("Quantize: choose the source", models.Model.Quantizable, func(a *App, it []item) (dialog, tea.Cmd) {
		return a.quantTypes(it[0].value.(models.Model)), nil
	})
}

func (a *App) quantTypes(m models.Model) *picker {
	var items []item
	for _, q := range engine.QuantTypes {
		if q.Name == "F16" && m.Kind != models.HF && m.Quant != "F32" && m.Quant != "BF16" {
			continue
		}
		it := item{title: fit(q.Name, 9) + q.Desc, right: sMuted.Render("~" + models.Bytes(q.Size(m.Params))), value: q}
		if _, err := os.Stat(engine.QuantPath(m, q)); err == nil {
			it.right, it.disabled = sFaint.Render("already made"), true
		}
		items = append(items, it)
	}
	p := newPicker("Quantize "+m.Name+" to", items, func(a *App, it []item) (dialog, tea.Cmd) {
		var types []engine.QuantType
		var names []string
		for _, i := range it {
			q := i.value.(engine.QuantType)
			types, names = append(types, q), append(names, q.Name)
		}
		if a.jobs.Active("Quantize " + m.Name + " ") {
			a.toastf("%s is already being quantized", m.Name)
			return a.dialog, nil
		}
		if err := engine.PlanQuantize(m, types); err != nil {
			a.toastf("%v", err)
			return a.dialog, nil
		}
		list := strings.Join(names, ", ")
		body := fmt.Sprintf("%s to %s.\n\nSaves to %s\nUses up to %s of disk, %s is free.", m.Name, list,
			strings.Replace(engine.QuantPath(m, types[0]), os.Getenv("HOME"), "~", 1),
			models.Bytes(engine.DiskNeeded(m, types)), models.Bytes(engine.FreeDisk(config.ModelsDir())))
		if !m.FullPrecision() {
			body += fmt.Sprintf("\n\nThe source is already quantized (%s). Quantizing it again loses more quality than starting from the original weights.", m.Quant)
		}
		return &confirm{title: "Start quantizing?", body: body, yes: "start", onYes: func(a *App) (dialog, tea.Cmd) {
			a.jobs.Start("Quantize "+m.Name+" to "+list, func(ctx context.Context, j *jobs.Job) error {
				return engine.Quantize(ctx, j, m, types)
			})
			a.jobCur = 0
			a.show(screenJobs)
			return nil, nil
		}}, nil
	})
	p.multi = true
	return p
}

func (a *App) benchPicker() *picker {
	p := a.pickFrom("Benchmark: choose models", models.Model.Runnable, func(a *App, it []item) (dialog, tea.Cmd) {
		var ms []models.Model
		for _, i := range it {
			ms = append(ms, i.value.(models.Model))
		}
		start := func(quality bool) func(*App, []item) (dialog, tea.Cmd) {
			return func(a *App, _ []item) (dialog, tea.Cmd) { return nil, a.startBench(ms, quality) }
		}
		opts := []item{
			{title: "Speed and memory", detail: "Well under a minute for most models.", value: start(false)},
			{title: "Speed, memory and quality", detail: "Adds perplexity, which shows how much quality a quant lost.\nDownloads the WikiText-2 test set (5 MB) the first time.", value: start(true)},
		}
		return newPicker("What to measure", opts, func(a *App, it []item) (dialog, tea.Cmd) {
			return it[0].value.(func(*App, []item) (dialog, tea.Cmd))(a, it)
		}), nil
	})
	p.multi = true
	return p
}

func (a *App) startBench(ms []models.Model, quality bool) tea.Cmd {
	if b := a.busyWith(); b != "" {
		a.toastf("%s is still running", b)
		return nil
	}
	title := "Benchmark " + ms[0].Name + " " + ms[0].Quant
	if len(ms) > 1 {
		title = fmt.Sprintf("Benchmark %d models", len(ms))
	}
	dev := a.cfg.Device
	if dev != config.Auto {
		title += ", " + deviceLabel(dev)
	}
	a.jobs.Start(title, func(ctx context.Context, j *jobs.Job) error { return a.eng.Bench(ctx, j, ms, quality, dev) })
	a.jobCur = 0
	a.show(screenJobs)
	return nil
}

// ---- Hugging Face ----

type (
	reposMsg struct {
		query, format string
		repos         []hf.Repo
		err           error
	}
	choicesMsg struct {
		repo    hf.Repo
		choices []hf.Choice
		err     error
	}
)

// hub searches Hugging Face. Enter searches when the text changed, and opens
// the highlighted repo otherwise.
type hub struct {
	p       *picker
	format  string
	last    string
	loading bool
}

func newHub() *hub {
	h := &hub{format: "gguf"}
	h.p = newPicker("", nil, nil)
	h.p.static, h.p.wide = true, true
	h.p.input.Placeholder = "model name, for example qwen3 4b"
	h.label()
	return h
}

func (h *hub) label() {
	h.p.title = "Download GGUF models from Hugging Face"
	other := "original weights"
	if h.format == "safetensors" {
		h.p.title = "Download original weights from Hugging Face"
		other = "GGUF"
	}
	h.p.help = "enter search or open  tab switch to " + other
	h.p.empty = "type a name and press enter"
	if h.loading {
		h.p.empty = "searching"
	} else if h.last != "" {
		h.p.empty = "no models found"
	}
}

func (h *hub) search() tea.Cmd {
	q, f := strings.TrimSpace(h.p.input.Value()), h.format
	if q == "" {
		return nil
	}
	h.last, h.loading = q, true
	h.p.setItems(nil)
	h.label()
	return func() tea.Msg {
		r, err := hf.Search(context.Background(), q, f)
		return reposMsg{q, f, r, err}
	}
}

func (h *hub) Update(a *App, msg tea.Msg) (dialog, tea.Cmd) {
	switch m := msg.(type) {
	case reposMsg:
		if m.query != h.last || m.format != h.format {
			return h, nil
		}
		h.loading = false
		var items []item
		for _, r := range m.repos {
			gated := ""
			if r.IsGated() {
				gated = sYellow.Render("needs login  ")
			}
			items = append(items, item{title: r.ID, right: gated + sMuted.Render(right(models.Count(uint64(r.Downloads)), 7)+" downloads"), value: r})
		}
		h.p.setItems(items)
		h.label()
		if m.err != nil {
			h.p.empty = "search failed: " + m.err.Error()
		}
		return h, nil
	case choicesMsg:
		h.loading = false
		h.label()
		if m.err != nil {
			a.toastf("%v", m.err)
			return h, nil
		}
		return a.choicePicker(m), nil
	case tea.KeyMsg:
		switch m.String() {
		case "tab":
			h.format = map[string]string{"gguf": "safetensors", "safetensors": "gguf"}[h.format]
			h.p.setItems(nil)
			h.last = ""
			h.label()
			return h, h.search()
		case "enter":
			if strings.TrimSpace(h.p.input.Value()) != h.last {
				return h, h.search()
			}
			it, ok := h.p.current()
			if !ok || h.loading {
				return h, nil
			}
			h.loading = true
			r := it.value.(hf.Repo)
			a.toastf("reading %s", r.ID)
			return h, func() tea.Msg {
				c, err := hf.Choices(context.Background(), r)
				return choicesMsg{r, c, err}
			}
		}
	}
	d, cmd := h.p.Update(a, msg)
	if d == nil {
		return nil, cmd
	}
	return h, cmd
}

func (h *hub) View(a *App) string { return h.p.View(a) }

func (a *App) choicePicker(m choicesMsg) *picker {
	var items []item
	ram := freeRAM()
	for _, c := range m.choices {
		items = append(items, item{title: c.Label, right: sMuted.Render(right(models.Bytes(c.Size), 9)) + "  " + a.fitBadge(c.Size+1<<30, ram), value: c})
	}
	p := newPicker(m.repo.ID, items, func(a *App, it []item) (dialog, tea.Cmd) {
		c := it[0].value.(hf.Choice)
		free := engine.FreeDisk(config.ModelsDir())
		if c.Size+2<<30 > free {
			a.toastf("needs %s plus a 2 GB reserve, only %s is free", models.Bytes(c.Size), models.Bytes(free))
			return a.dialog, nil
		}
		title := "Download " + m.repo.ID + ": " + c.Label
		if a.jobs.Active(title) {
			a.toastf("already downloading that")
			return a.dialog, nil
		}
		a.jobs.Start(title, func(ctx context.Context, j *jobs.Job) error { return hf.Download(ctx, j, m.repo, c, free) })
		a.jobCur = 0
		a.show(screenJobs)
		return nil, nil
	})
	p.wide = true
	p.help = "enter download"
	return p
}
