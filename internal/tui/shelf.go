package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/weekly"
)

// The landing page is a shelf of game cartridges, one for each model, with the
// selected one in the middle. Models to test this week stand at the end as empty
// outlines that fill in while they download.

type cart struct {
	key     string
	name    string
	model   *models.Model
	pick    *weekly.Pick
	section int
	col     rgb
	art     sprite
	speed   float64 // measured tokens per second, or 0
	x0, x1  int     // cells covered when last drawn
}

type shelf struct {
	carts    []*cart
	sections []string // names of the sections in use, in order
	counts   []int
	sel      string
	pos      float64 // index in the middle of the screen, moving towards sel
	began    time.Time
	last     time.Time
	running  bool // a frame is already scheduled
	blur     bool
	week     weekly.List
	bg       rgb
	dark     bool

	shot    string // the last picture, reused while nothing moves
	shotKey string
	shotAt  time.Time
}

type frameMsg struct{}

const introTime = 700 * time.Millisecond

func newShelf() *shelf {
	s := &shelf{week: weekly.Load(), dark: lipgloss.HasDarkBackground(), bg: rgb{16, 16, 16}}
	if !s.dark {
		s.bg = rgb{255, 255, 255}
	}
	if c := lipgloss.DefaultRenderer().Output().BackgroundColor(); c != nil {
		if _, none := c.(termenv.NoColor); !none {
			r, g, b := termenv.ConvertToRGB(c).RGB255()
			s.bg = rgb{r, g, b}
		}
	}
	return s
}

// animate schedules the next frame unless one is on its way.
func (s *shelf) animate() tea.Cmd {
	if s.running {
		return nil
	}
	s.running, s.last = true, time.Now()
	return tea.Tick(33*time.Millisecond, func(time.Time) tea.Msg { return frameMsg{} })
}

// start plays the entrance.
func (s *shelf) start() tea.Cmd { s.began = time.Now(); return s.animate() }

// step moves the shelf towards the selection, and stops when it is there.
func (s *shelf) step(a *App) tea.Cmd {
	s.running = false
	to := float64(s.index())
	dt := time.Since(s.last).Seconds()
	s.pos += (to - s.pos) * (1 - math.Exp(-13*dt))
	if math.Abs(to-s.pos) < 0.015 || a.cfg.Home == "still" {
		s.pos = to
	}
	if s.pos == to && time.Since(s.began) > introTime+400*time.Millisecond {
		return nil
	}
	return s.animate()
}

func (a *App) shelfOK(w, h int) bool {
	p := lipgloss.ColorProfile()
	return a.cfg.Home != "simple" && w >= 60 && h >= 18 && (p == termenv.TrueColor || p == termenv.ANSI256)
}

// onShelf reports whether keys should move along the shelf.
func (a *App) onShelf() bool {
	w, h := a.bodySize()
	return a.screen == screenChat && len(a.chat.turns) == 0 && a.chat.notice == "" && a.chat.ask == nil &&
		a.chat.input.Value() == "" && a.shelfOK(w, h-5)
}

func family(arch string) (string, rgb) {
	arch = strings.ToLower(arch)
	for _, f := range []struct{ has, name, col string }{
		{"qwen", "Qwen", "#8f9bff"}, {"gemma", "Gemma", "#5cb8f5"}, {"mistral", "Mistral", "#f2777a"}, {"llama", "Llama", "#f2777a"},
		{"gpt", "GPT", "#7fd8a4"}, {"lfm", "LFM", "#4fd0c0"}, {"granite", "Granite", "#b5d35c"}, {"nemo", "Nemotron", "#b5d35c"},
		{"phi", "Phi", "#e58fd0"}, {"deepseek", "DeepSeek", "#6f8cf0"}, {"glm", "GLM", "#e58fd0"}, {"nanbeige", "Nanbeige", "#e58fd0"},
	} {
		if strings.HasPrefix(arch, f.has) {
			return f.name, hex(f.col)
		}
	}
	return arch, hex("#cdb68f")
}

// sync refills the shelf after something changed.
func (s *shelf) sync(a *App) {
	speeds := map[string]float64{}
	for _, r := range engine.LoadResults() {
		if _, ok := speeds[r.Path]; !ok || r.OnCPU() == (a.cfg.Device == config.CPU) {
			speeds[r.Path] = r.GenTPS
		}
	}
	names := []string{"Ready", "To convert", "Trending this week"}
	sections := make([][]*cart, len(names))
	add := func(n int, c *cart, label, quant, arch string, params uint64) {
		_, c.col = family(arch)
		size := 7 + int(1.1*math.Log2(1+float64(params)/5e8)+0.5)
		c.art = newSprite(label, quant, min(size, 12))
		sections[n] = append(sections[n], c)
	}
	for i := range a.lib {
		m := &a.lib[i]
		n := 0
		if m.Kind == models.HF {
			n = 1
		} else if !m.Runnable() {
			continue
		}
		add(n, &cart{key: m.Path, name: m.Name, model: m, speed: speeds[m.Path]}, m.Name, m.Quant, m.Arch, m.Params)
	}
	for i := range s.week.Picks {
		if p := &s.week.Picks[i]; !p.Have() {
			add(2, &cart{key: p.Repo + "/" + p.File, name: p.Name, pick: p}, p.Name, p.Quant, p.Arch, p.Params)
		}
	}
	was := s.index()
	s.carts, s.sections, s.counts = nil, nil, nil
	found := false
	for n, cs := range sections {
		if len(cs) == 0 {
			continue
		}
		for _, c := range cs {
			c.section = len(s.sections)
			found = found || c.key == s.sel
		}
		s.sections, s.counts = append(s.sections, names[n]), append(s.counts, len(cs))
		s.carts = append(s.carts, cs...)
	}
	if !found && len(s.carts) > 0 {
		if s.sel == "" && a.model != nil {
			s.sel = a.model.Path
		} else { // the selected one is gone: take its neighbour
			s.sel = s.carts[min(was, len(s.carts)-1)].key
		}
	}
	if !s.running { // nothing is moving, so do not slide because of a rescan
		s.pos = float64(s.index())
	}
}

// index is the position of the selection.
func (s *shelf) index() int {
	for i, c := range s.carts {
		if c.key == s.sel {
			return i
		}
	}
	return 0
}

func (s *shelf) selected() *cart {
	if len(s.carts) == 0 {
		return nil
	}
	return s.carts[s.index()]
}

func (s *shelf) move(d int) tea.Cmd {
	if len(s.carts) == 0 {
		return nil
	}
	s.sel = s.carts[min(max(s.index()+d, 0), len(s.carts)-1)].key
	return s.animate()
}

// jump goes to the first cartridge of the next section, or the previous one.
func (s *shelf) jump(d int) tea.Cmd {
	if len(s.carts) == 0 {
		return nil
	}
	to := (s.selected().section + d + len(s.sections)) % len(s.sections)
	for _, c := range s.carts {
		if c.section == to {
			s.sel = c.key
			break
		}
	}
	return s.animate()
}

// key moves along the shelf. handled is false for keys that belong to the input.
func (s *shelf) key(a *App, k string) (cmd tea.Cmd, handled bool) {
	switch k {
	case "left":
		return s.move(-1), true
	case "right":
		return s.move(1), true
	case "up":
		return s.jump(-1), true
	case "down", "tab":
		return s.jump(1), true
	case "home":
		return s.move(-len(s.carts)), true
	case "end":
		return s.move(len(s.carts)), true
	case "enter":
		return s.enter(a), true
	case "delete":
		if c := s.selected(); c != nil && c.model != nil {
			return a.open(a.confirmDelete(*c.model)), true
		}
		return nil, true
	}
	return nil, false
}

// mouse selects the cartridge under the pointer, or opens the selected one.
func (s *shelf) mouse(a *App, m tea.MouseMsg) tea.Cmd {
	if m.Action != tea.MouseActionPress {
		return nil
	}
	switch m.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelLeft:
		return s.move(-1)
	case tea.MouseButtonWheelDown, tea.MouseButtonWheelRight:
		return s.move(1)
	case tea.MouseButtonLeft:
		w, h := a.bodySize()
		g := layoutShelf(w, h-5)
		for _, c := range s.carts {
			if x := m.X - 2; x < c.x0 || x >= c.x1 || m.Y < g.top || m.Y > g.top+g.rows {
				continue
			}
			if c.key == s.sel {
				return s.enter(a)
			}
			s.sel = c.key
			return s.animate()
		}
	}
	return nil
}

func (s *shelf) enter(a *App) tea.Cmd {
	c := s.selected()
	switch {
	case c == nil:
		return a.open(a.modelPicker())
	case c.pick != nil:
		return a.open(a.confirmPick(*c.pick))
	case c.model.Kind == models.HF:
		return a.open(a.quantTypes(*c.model))
	case a.loaded(c.model):
		a.toastf("%s is ready, type a message", c.name)
		return nil
	}
	return a.use(*c.model)
}

// ourRAM is memory held by our own model, which a switch would free.
func (a *App) ourRAM() int64 {
	if s := a.server; s != nil && s.Alive() {
		return a.need(s.Model)
	}
	return 0
}

func (a *App) loaded(m *models.Model) bool {
	return m != nil && a.server != nil && a.server.Alive() && a.server.Model.Path == m.Path
}

// ---- drawing ----

// shelfLayout is the geometry of the shelf in cells.
type shelfLayout struct {
	header        int // lines above the cartridges
	logo          int // line the name starts on
	footer        int // lines below the ledge
	top           int // first line of a cartridge that is not lifted
	width, rows   int // of one cartridge
	artW, artRows int
}

func layoutShelf(w, h int) shelfLayout {
	g := shelfLayout{header: 6, footer: 5}
	if h < 28 || w < logoW {
		g.header, g.footer = 2, 3
	} else if h >= 32 {
		g.header, g.logo = 7, 1
	}
	// Besides the picture, a cartridge takes 6 lines, the lift and the ledge 1
	// each. At least three and a half should fit next to each other.
	g.artRows = min(h-g.header-g.footer-8, 24)
	g.artRows = max(3, min(g.artRows, (w*2/7-9)/2))
	g.rows = g.artRows + 6
	g.artW = g.artRows*2 + 2
	g.width = g.artW + 4
	g.top = (g.header + 1 + h - g.footer - 1 - g.rows + 1) / 2
	return g
}

// view draws the shelf. At rest it only redraws for a blink, or once a second to
// pick up changes from elsewhere.
func (s *shelf) view(a *App, w, h int) string {
	if s.running || a.chat.run != nil || a.jobs.Running() > 0 {
		s.shotKey = ""
		return s.paint(a, w, h)
	}
	key := fmt.Sprint(w, h, s.sel, s.pos, blinking(), s.blur, len(s.carts), a.loaded(a.model), a.cfg.Home, a.scanning)
	if key != s.shotKey || time.Since(s.shotAt) > time.Second {
		s.shot, s.shotKey, s.shotAt = s.paint(a, w, h), key, time.Now()
	}
	return s.shot
}

func blinking() bool { return time.Now().UnixMilli()%4200 < 160 }

func (s *shelf) paint(a *App, w, h int) string {
	g := layoutShelf(w, h)
	c := newCanvas(w, h-g.footer, s.bg)
	ink, muted, faint, accent := hex("#e6e6e6"), hex("#8a8f98"), hex("#4a4e57"), hex("#fab283")
	if !s.dark {
		ink, muted, faint, accent = hex("#1f2328"), hex("#6a7079"), hex("#b4b9c0"), hex("#b4540a")
	}
	sel := s.selected()

	// Header: the name on tall screens, then the sections.
	row := 0
	if g.header > 2 {
		drawLogo(c, (w-logoW)/2, g.logo, s.dark)
		row = g.logo + logoH + 1
	}
	total := 0
	for i, n := range s.sections {
		total += len(n) + len(fmt.Sprint(s.counts[i])) + 1 + 4
	}
	x := (w - total + 4) / 2
	for i, n := range s.sections {
		on := sel != nil && sel.section == i
		col := muted
		if on {
			col = ink
		}
		c.label(x, row, n, col, on)
		if on {
			col = accent
		} else {
			col = faint
		}
		num := fmt.Sprint(s.counts[i])
		c.label(x+len(n)+1, row, num, col, false)
		x += len(n) + 1 + len(num) + 4
	}

	// The ledge, then the cartridges from the outside in.
	ledge := g.top + g.rows
	for i := range w {
		edge := math.Abs(float64(i)-float64(w)/2) / (float64(w) / 2)
		c.set(i, ledge*2, mix(faint, s.bg, edge*edge))
	}
	gap := 3
	for i, ct := range s.carts {
		d := float64(i) - s.pos
		ct.x0 = int(math.Floor(float64(w-g.width)/2 + d*float64(g.width+gap) + 0.5))
		ct.x1 = ct.x0 + g.width
		if ct.x1 <= 0 || ct.x0 >= w {
			continue
		}
		rise := 0.0
		if a.cfg.Home != "still" {
			p := (float64(time.Since(s.began)) - math.Min(math.Abs(d), 4)*float64(100*time.Millisecond)) / float64(introTime)
			p = 1 - min(max(p, 0), 1)
			rise = p * p * p
		}
		s.draw(c, a, ct, g, math.Min(1, math.Abs(d)), rise, [3]rgb{ink, muted, accent})
	}

	center := func(l string) string {
		l = fit(l, min(w, lipgloss.Width(l)))
		return lipgloss.PlaceHorizontal(w, lipgloss.Center, l)
	}
	line, keys := s.describe(a, sel)
	out := []string{c.String(), center(line), center(s.memory(a, sel, w)), center(keys)}
	if g.footer > 3 {
		out = []string{out[0], "", out[1], out[2], "", out[3]}
	}
	return strings.Join(out, "\n")
}

// draw paints one cartridge. away is 0 for the selected one and 1 for the rest;
// rise is 1 before it has come up at the start, and 0 once it stands.
func (s *shelf) draw(c *canvas, a *App, ct *cart, g shelfLayout, away, rise float64, pal [3]rgb) {
	ink, muted, accent := pal[0], pal[1], pal[2]
	fade := func(col rgb) rgb { return mix(mix(col, s.bg, 0.45*away), s.bg, rise) }
	bottom := (g.top + g.rows) * 2
	y0 := g.top*2 + int(rise*12)
	lift := 0
	if away < 0.5 {
		lift = 1 // a whole line, so the text on it moves along
	}
	y0 -= lift * 2
	y1 := min(y0+g.rows*2, bottom)
	set := func(x, y int, col rgb) {
		if y < y1 {
			c.set(x, y, fade(col))
		}
	}

	done := -1.0
	if ct.pick != nil {
		done = a.downloading(ct.pick)
	}
	raw := ct.model != nil && ct.model.Kind == models.HF // not runnable yet, so not coloured in
	base := ct.col
	if raw {
		grey := uint8((int(base.r) + int(base.g) + int(base.b)) / 3)
		base = mix(base, rgb{grey, grey, grey}, 0.85)
	}

	fur := base
	if !raw {
		fur = ct.art.tint(base)
	}

	shell := mix(base, rgb{20, 20, 26}, 0.72)
	if ct.pick == nil {
		for y := y0; y < y1; y++ {
			for x := ct.x0; x < ct.x1; x++ {
				dx, dy := min(x-ct.x0, ct.x1-1-x), y-y0
				if dx+dy < 1 {
					continue // clipped corners
				}
				col := shell
				switch {
				case dx == 0 || dy == 0:
					col = mix(shell, base, 0.35)
				case dy < 3 && dx > 3 && (x-ct.x0)%3 == 0:
					col = mix(shell, rgb{}, 0.45) // grip
				case y >= y1-2 && dx > 2:
					col = mix(shell, rgb{}, 0.5)
					if (x-ct.x0)%3 != 0 {
						col = hex("#c9a45c") // contacts
					}
				}
				set(x, y, col)
			}
		}
	}
	if away < 0.5 || ct.pick != nil { // the frame: bright when selected, dashed when empty
		col := fade(mix(s.bg, muted, 0.8))
		if away < 0.5 {
			col = mix(accent, s.bg, rise)
		}
		for x := ct.x0; x < ct.x1; x++ {
			if ct.pick != nil && (x-ct.x0)%4 > 1 {
				continue
			}
			c.set(x, y0, col)
			c.set(x, y1-1, col)
		}
		for y := y0 + 1; y < y1-1; y++ {
			if ct.pick != nil && (y-y0)%4 > 1 {
				continue
			}
			c.set(ct.x0, y, col)
			c.set(ct.x1-1, y, col)
		}
	}

	// The picture.
	artH := g.artRows * 2
	ax, ay := ct.x0+2, y0+4
	scale := max(1, artH/12)
	size := ct.art.n * scale
	ox, oy := (g.artW-size)/2, artH-size-max(0, artH-12*scale)/2
	now := time.Now().UnixMilli()
	loading := a.chat.run != nil && a.model != nil && ct.model != nil && a.model.Path == ct.model.Path
	moving := a.cfg.Home != "still"
	if loading && moving && now/180%2 == 0 {
		oy--
	}
	awake := away < 0.5 && !(moving && !s.blur && blinking()) || ct.model != nil && a.loaded(ct.model)
	for y := range artH {
		// An empty cartridge is a silhouette, coloured in from the bottom.
		empty := ct.pick != nil && float64(artH-y)/float64(artH) > max(done, 0)
		for x := range g.artW {
			sx, sy := x-ox, y-oy
			v := none
			if sx >= 0 && sy >= 0 {
				v = ct.art.at(sx/scale, sy/scale)
			}
			if empty {
				if v != none {
					set(ax+x, ay+y, mix(s.bg, base, 0.3))
				}
				continue
			}
			col := ct.art.backdrop(x, y, artH, base)
			switch {
			case v == eye && awake:
				col = rgb{255, 255, 255}
				if scale > 1 && sy%scale >= scale/2 && (sx%scale >= scale/2) == (sx/scale < ct.art.n/2) {
					col = rgb{20, 20, 30} // pupils, looking inwards
				}
			case v == eye && sy%scale == scale-1:
				col = mix(ct.art.colour(sx/scale, sy/scale, fur), rgb{}, 0.7)
			case v != none:
				col = ct.art.colour(sx/scale, sy/scale, fur)
			}
			set(ax+x, ay+y, col)
		}
	}

	if rise > 0.35 {
		return
	}
	// The label.
	write := func(row int, text string, col rgb, bold bool) {
		r := []rune(text)
		if room := g.width - 4; len(r) > room {
			r = append(r[:room-1:room-1], '…')
		}
		c.label(ct.x0+(g.width-len(r))/2, y0/2+row, string(r), col, bold)
	}
	paper, soft := rgb{236, 236, 236}, rgb{168, 172, 182}
	if ct.pick != nil {
		paper, soft = ink, muted
	}
	row := 2 + g.artRows
	write(row+1, ct.name, fade(paper), away < 0.5)
	switch {
	case ct.pick != nil && done >= 0:
		write(row+2, fmt.Sprintf("downloading %.0f%%", done*100), fade(accent), false)
	case ct.pick != nil:
		write(row+2, "+ get  "+models.Bytes(ct.pick.Size), fade(soft), false)
	case raw:
		write(row+2, "original weights", fade(soft), false)
	default:
		write(row+2, strings.Trim(ct.model.Quant+" · "+models.Count(ct.model.Params), " ·"), fade(soft), false)
	}
}

// memory shows how the selection would fill the GPU.
func (s *shelf) memory(a *App, c *cart, w int) string {
	total := a.gpu.Total
	if c == nil || total == 0 || c.model != nil && !c.model.Runnable() {
		return ""
	}
	var need int64
	if c.pick != nil {
		need = c.pick.Size + weekly.Headroom
	} else {
		need = a.need(*c.model)
	}
	on, ok := a.place(need, freeRAM()+a.ourRAM())
	if a.cfg.Device == config.CPU {
		say := sMuted.Render("CPU only  ")
		if ok {
			return say + sGreen.Render("needs "+models.Bytes(need)+" of memory, the GPU stays free")
		}
		return say + sRed.Render("needs "+models.Bytes(need)+" of memory, more than is free")
	}
	n := min(48, w/3)
	cells := func(b int64) int { return int(float64(b)/float64(total)*float64(n) + 0.5) }
	other, mine := min(cells(a.others), n), 0
	mine = min(cells(on), n-other)
	own := lipgloss.NewStyle().Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", c.col.r, c.col.g, c.col.b)))
	bar := sMuted.Render(strings.Repeat("▬", other)) + own.Render(strings.Repeat("▬", mine)) + sFaint.Render(strings.Repeat("▬", n-other-mine))
	say := sGreen.Render("fits the GPU")
	switch {
	case !ok && a.cfg.Device == config.GPU:
		say = sRed.Render("needs " + models.Bytes(need) + ", only " + models.Bytes(a.vram()) + " is free")
	case !ok:
		say = sRed.Render("needs " + models.Bytes(need) + ", too big to run")
	case on < need:
		say = sYellow.Render(models.Bytes(need-on) + " of " + models.Bytes(need) + " spills to the CPU")
	}
	out := sMuted.Render("GPU ") + bar + "  " + say
	if more := sMuted.Render(" · " + models.Bytes(a.others) + " used by other programs"); a.others >= 1<<30 && lipgloss.Width(out+more) <= w {
		out += more
	}
	return out
}

// downloading returns how much of p has arrived, from 0 to 1, or -1 when it is
// not being downloaded.
func (a *App) downloading(p *weekly.Pick) float64 {
	for _, v := range a.jobs.Views() {
		if v.Title == p.Title() && v.Status == jobs.Running {
			return max(0, v.Progress)
		}
	}
	return -1
}

// describe returns a line about the selection and one with what can be done.
func (s *shelf) describe(a *App, b *cart) (string, string) {
	key := func(k, what string) string { return sAccent.Render(k) + sMuted.Render(" "+what) }
	look := key("←→", "browse") + "   " + key("tab", "next section") + "   " + key("/", "commands")
	dot := sFaint.Render("  ·  ")
	switch {
	case a.chat.run != nil:
		return a.spin() + " " + sText.Render(a.chat.status), key("esc", "stop")
	case b == nil && a.scanning:
		return a.spin() + " " + sText.Render("looking for models on your disk"), look
	case b == nil:
		return sText.Render("No models yet."), key("/", "then download or weekly to get one")
	case b.pick != nil:
		p := b.pick
		what := []string{sBold.Render(p.Name), sMuted.Render(strings.Join([]string{p.Quant, models.Count(p.Params), models.Bytes(p.Size)}, " · "))}
		if p.Note != "" {
			what = append(what, sMuted.Render(p.Note))
		}
		if p.Age() != "" {
			what = append(what, sMuted.Render("released "+p.Age()))
		}
		if done := a.downloading(p); done >= 0 {
			return strings.Join(append(what, sGreen.Render(fmt.Sprintf("downloading, %.0f%%", done*100))), dot), key("/", "then jobs for details") + "   " + look
		}
		return strings.Join(what, dot), key("enter", "download") + "   " + look
	}
	m := b.model
	fam, _ := family(m.Arch)
	what := []string{sBold.Render(m.Name)}
	if m.Quant != "" {
		what = append(what, sAccent.Render(m.Quant))
	}
	what = append(what, sMuted.Render(strings.Join([]string{fam, models.Count(m.Params), models.Bytes(m.Size)}, " · ")))
	if b.speed > 0 {
		what = append(what, sGreen.Render(fmt.Sprintf("%.0f tok/s", b.speed)))
	}
	do := key("enter", "load")
	switch {
	case m.Kind == models.HF:
		do = key("enter", "convert")
	case a.loaded(m):
		what = append(what, sGreen.Render("ready, type a message"))
		do = ""
	case m.Kind == models.Base:
		what = append(what, sMuted.Render("text completion only"))
	}
	if do != "" {
		do += "   "
	}
	return strings.Join(what, dot), do + key("del", "delete") + "   " + look
}
