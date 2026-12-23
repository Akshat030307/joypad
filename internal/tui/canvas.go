package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type rgb struct{ r, g, b uint8 }

func hex(s string) rgb {
	var c rgb
	_, _ = fmt.Sscanf(s, "#%02x%02x%02x", &c.r, &c.g, &c.b)
	return c
}

// mix blends a towards b.
func mix(a, b rgb, t float64) rgb {
	t = min(max(t, 0), 1)
	f := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return rgb{f(a.r, b.r), f(a.g, b.g), f(a.b, b.b)}
}

// canvas draws shapes and text on a grid of terminal cells. A pixel is half a
// cell high, so it is square. Text goes on top.
type canvas struct {
	w, h  int // cells
	bg    rgb
	px    []rgb
	solid []bool
	text  []glyph
}

type glyph struct {
	r    rune
	c    rgb
	bold bool
}

func newCanvas(w, h int, bg rgb) *canvas {
	n := w * h
	return &canvas{w: w, h: h, bg: bg, px: make([]rgb, 2*n), solid: make([]bool, 2*n), text: make([]glyph, n)}
}

// set colours one pixel.
func (c *canvas) set(x, y int, col rgb) {
	if x >= 0 && y >= 0 && x < c.w && y < c.h*2 {
		c.px[y*c.w+x], c.solid[y*c.w+x] = col, true
	}
}

// label writes s at cell x, y and returns its width.
func (c *canvas) label(x, y int, s string, col rgb, bold bool) int {
	start := x
	for _, r := range s {
		w := runewidth.RuneWidth(r)
		if w != 1 {
			r = '?' // the grid holds one rune per cell
		}
		if y >= 0 && y < c.h && x >= 0 && x < c.w {
			c.text[y*c.w+x] = glyph{r, col, bold}
		}
		x++
	}
	return x - start
}

type colorKey struct {
	c  rgb
	bg bool
}

var colorSeq = map[colorKey]string{} // only used while drawing, on one goroutine

func seq(c rgb, bg bool) string {
	c = rgb{c.r &^ 3, c.g &^ 3, c.b &^ 3}
	k := colorKey{c, bg}
	s, ok := colorSeq[k]
	if !ok {
		s = lipgloss.ColorProfile().Color(fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b)).Sequence(bg)
		colorSeq[k] = s
	}
	return s
}

func (c *canvas) String() string {
	var sb strings.Builder
	for y := range c.h {
		if y > 0 {
			sb.WriteByte('\n')
		}
		last := ""
		for x := range c.w {
			i := y*c.w + x
			top, bot := y*2*c.w+x, (y*2+1)*c.w+x
			style, r := "", ' '
			switch g := c.text[i]; {
			case g.r != 0 && g.r != ' ':
				style, r = seq(g.c, false), g.r
				if c.solid[bot] {
					style += ";" + seq(c.px[bot], true)
				}
				if g.bold {
					style += ";1"
				}
			case c.solid[top] && c.solid[bot]:
				style, r = seq(c.px[top], false)+";"+seq(c.px[bot], true), '▀'
			case c.solid[top]:
				style, r = seq(c.px[top], false), '▀'
			case c.solid[bot]:
				style, r = seq(c.px[bot], false), '▄'
			}
			if style != last {
				sb.WriteString("\x1b[0m")
				if style != "" {
					sb.WriteString("\x1b[" + style + "m")
				}
				last = style
			}
			sb.WriteRune(r)
		}
		if last != "" {
			sb.WriteString("\x1b[0m")
		}
	}
	return sb.String()
}
