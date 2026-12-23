package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func ad(light, dark string) lipgloss.AdaptiveColor {
	return lipgloss.AdaptiveColor{Light: light, Dark: dark}
}

var (
	cText   = ad("#1f2328", "#e6e6e6")
	cMuted  = ad("#6a7079", "#8a8f98")
	cFaint  = ad("#b4b9c0", "#4a4e57")
	cAccent = ad("#b4540a", "#fab283")
	cBlue   = ad("#2563a8", "#7db4f0")
	cGreen  = ad("#1f7a3d", "#7fd88f")
	cYellow = ad("#8a6100", "#e5c07b")
	cRed    = ad("#b3261e", "#e06c75")
	cSelBg  = ad("#f3d9c4", "#3a2f28")

	sText   = lipgloss.NewStyle().Foreground(cText)
	sBold   = sText.Bold(true)
	sMuted  = lipgloss.NewStyle().Foreground(cMuted)
	sFaint  = lipgloss.NewStyle().Foreground(cFaint)
	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sBlue   = lipgloss.NewStyle().Foreground(cBlue)
	sGreen  = lipgloss.NewStyle().Foreground(cGreen)
	sYellow = lipgloss.NewStyle().Foreground(cYellow)
	sRed    = lipgloss.NewStyle().Foreground(cRed)
	sBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).Padding(0, 1)
)

// fit pads or truncates s to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// right pads s on the left to w cells.
func right(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	return strings.Repeat(" ", max(0, w-ansi.StringWidth(s))) + s
}

// spread places l and r at the two ends of a line of width w.
func spread(l, r string, w int) string {
	rw := ansi.StringWidth(r)
	return fit(l, max(0, w-rw-1)) + " " + ansi.Truncate(r, max(0, w), "")
}

// block forces s to exactly h lines of width w.
func block(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range out {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out[i] = fit(l, w)
	}
	return strings.Join(out, "\n")
}

// overlay draws box centred on top of bg, which must be w by h.
func overlay(bg, box string, w, h int) string {
	base, top := strings.Split(bg, "\n"), strings.Split(box, "\n")
	bw := lipgloss.Width(box)
	x, y := max(0, (w-bw)/2), max(0, (h-len(top))/2)
	for i, l := range top {
		if y+i >= len(base) {
			break
		}
		row := base[y+i]
		base[y+i] = ansi.Truncate(row, x, "") + "\x1b[0m" + fit(l, min(bw, w)) + "\x1b[0m" + ansi.TruncateLeft(row, x+bw, "")
	}
	return strings.Join(base, "\n")
}

func bar(p float64, w int) string {
	n := int(p*float64(w) + 0.5)
	n = min(max(n, 0), w)
	return sAccent.Render(strings.Repeat("━", n)) + sFaint.Render(strings.Repeat("━", w-n))
}
