package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// dialog is a modal box drawn over the current screen. Returning nil closes it.
type dialog interface {
	Update(a *App, msg tea.Msg) (dialog, tea.Cmd)
	View(a *App) string
}

type item struct {
	group    string
	title    string
	right    string // pre-styled columns at the end of the row
	detail   string // shown below the list while highlighted
	search   string // extra text the filter matches
	value    any
	disabled bool
}

// picker is a filterable list. With multi set, space toggles rows.
type picker struct {
	title  string
	help   string
	input  textinput.Model
	items  []item
	shown  []int
	cur    int
	off    int
	multi  bool
	marked map[int]bool
	wide   bool
	empty  string
	static bool // do not filter by the typed text
	onPick func(a *App, picked []item) (dialog, tea.Cmd)

	onDelete func(a *App, it item) dialog // what the delete key does, if anything
}

func newPicker(title string, items []item, onPick func(*App, []item) (dialog, tea.Cmd)) *picker {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = "type to filter"
	in.PlaceholderStyle = sFaint
	in.TextStyle = sText
	in.Focus()
	p := &picker{title: title, items: items, input: in, marked: map[int]bool{}, onPick: onPick, empty: "nothing matches"}
	p.filter()
	return p
}

func (p *picker) filter() {
	p.shown = p.shown[:0]
	words := strings.Fields(strings.ToLower(p.input.Value()))
next:
	for i, it := range p.items {
		if !p.static {
			hay := strings.ToLower(it.title + " " + it.search + " " + it.group)
			for _, w := range words {
				if !strings.Contains(hay, w) {
					continue next
				}
			}
		}
		p.shown = append(p.shown, i)
	}
	p.cur, p.off = 0, 0
}

func (p *picker) setItems(items []item) { p.items = items; p.marked = map[int]bool{}; p.filter() }

func (p *picker) current() (item, bool) {
	if p.cur < len(p.shown) {
		return p.items[p.shown[p.cur]], true
	}
	return item{}, false
}

func (p *picker) move(d int) {
	if n := len(p.shown); n > 0 {
		p.cur = min(max(p.cur+d, 0), n-1)
	}
}

func (p *picker) Update(a *App, msg tea.Msg) (dialog, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			return nil, nil
		case "up", "ctrl+k":
			if p.cur == 0 {
				p.move(len(p.shown))
			} else {
				p.move(-1)
			}
			return p, nil
		case "down", "ctrl+j":
			if p.cur == len(p.shown)-1 {
				p.cur = 0
			} else {
				p.move(1)
			}
			return p, nil
		case "delete":
			if it, ok := p.current(); ok && p.onDelete != nil {
				return p.onDelete(a, it), nil
			}
			return p, nil
		case "pgup":
			p.move(-10)
			return p, nil
		case "pgdown":
			p.move(10)
			return p, nil
		case " ":
			if p.multi {
				if it, ok := p.current(); ok && !it.disabled {
					i := p.shown[p.cur]
					p.marked[i] = !p.marked[i]
				}
				return p, nil
			}
		case "enter":
			var picked []item
			for i, it := range p.items {
				if p.marked[i] {
					picked = append(picked, it)
				}
			}
			if len(picked) == 0 {
				it, ok := p.current()
				if !ok || it.disabled {
					return p, nil
				}
				picked = []item{it}
			}
			return p.onPick(a, picked)
		}
	}
	before := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	if p.input.Value() != before && !p.static {
		p.filter()
	}
	return p, cmd
}

func (p *picker) View(a *App) string {
	w := min(76, a.w-6)
	if p.wide {
		w = min(116, a.w-6)
	}
	w = max(w, 20)
	h := max(4, min(20, a.h-12))

	// Build rows including group headings, remembering where the cursor is.
	var rows []string
	curRow, group := 0, "\x00"
	for n, i := range p.shown {
		it := p.items[i]
		if it.group != group {
			group = it.group
			if group != "" {
				if len(rows) > 0 {
					rows = append(rows, "")
				}
				rows = append(rows, sAccent.Render(group))
			}
		}
		mark := ""
		if p.multi {
			mark = "○ "
			if p.marked[i] {
				mark = "● "
			}
		}
		title := mark + it.title
		st := sText
		if it.disabled {
			st = sFaint
		}
		if n == p.cur {
			curRow = len(rows)
			st = st.Background(cSelBg).Bold(true)
			rows = append(rows, spread(st.Render(" "+title+" "), it.right, w))
		} else {
			rows = append(rows, spread(" "+st.Render(title), it.right, w))
		}
	}
	if len(rows) == 0 {
		rows = []string{sMuted.Render(p.empty)}
	}
	if curRow < p.off+1 {
		p.off = max(0, curRow-1)
	}
	if curRow >= p.off+h {
		p.off = curRow - h + 1
	}
	p.off = min(p.off, max(0, len(rows)-h))
	end := min(len(rows), p.off+h)

	p.input.Width = w - 4
	out := []string{spread(sBold.Render(p.title), sFaint.Render("esc"), w), p.input.View(), ""}
	out = append(out, strings.Split(block(strings.Join(rows[p.off:end], "\n"), w, min(h, len(rows))), "\n")...)
	if it, ok := p.current(); ok && it.detail != "" {
		out = append(out, "")
		for _, l := range strings.Split(it.detail, "\n") {
			out = append(out, fit(sMuted.Render(l), w))
		}
	}
	help := p.help
	if help == "" {
		help = "enter select"
		if p.multi {
			help = "space mark several  enter continue"
		}
	}
	out = append(out, "", sFaint.Render(help))
	return sBox.Render(strings.Join(out, "\n"))
}

// confirm asks a yes/no question.
type confirm struct {
	title, body string
	yes         string
	danger      bool // only y confirms, so a double enter cannot
	onYes       func(a *App) (dialog, tea.Cmd)
}

func (c *confirm) Update(a *App, msg tea.Msg) (dialog, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "enter", "y":
			if c.danger && k.String() == "enter" {
				return c, nil
			}
			return c.onYes(a)
		case "esc", "n":
			return nil, nil
		}
	}
	return c, nil
}

func (c *confirm) View(a *App) string {
	w := max(20, min(76, a.w-6))
	body := wrap(c.body, w)
	key := "enter"
	if c.danger {
		key = "y"
	}
	return sBox.Render(fit(sBold.Render(c.title), w) + "\n\n" + body + "\n\n" + sAccent.Render(key) + sMuted.Render(" "+c.yes+"   ") + sAccent.Render("esc") + sMuted.Render(" cancel"))
}
