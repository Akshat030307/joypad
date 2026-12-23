package agent

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Line is one line of a diff. Op is '+', '-', ' ' or '@' for skipped lines.
type Line struct {
	Op   byte
	Text string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Diff compares two texts line by line, with three lines of context.
func Diff(old, new string) []Line {
	a, b := splitLines(old), splitLines(new)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < len(a)-pre && post < len(b)-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	var all []Line
	add := func(op byte, ls []string) {
		for _, l := range ls {
			all = append(all, Line{op, l})
		}
	}
	add(' ', a[:pre])
	x, y := a[pre:len(a)-post], b[pre:len(b)-post]
	if len(x)*len(y) > 4_000_000 {
		add('-', x)
		add('+', y)
	} else {
		// Longest common subsequence, from the end so the walk below goes forward.
		t := make([][]int32, len(x)+1)
		for i := range t {
			t[i] = make([]int32, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					t[i][j] = t[i+1][j+1] + 1
				} else {
					t[i][j] = max(t[i+1][j], t[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				add(' ', x[i:i+1])
				i, j = i+1, j+1
			case i < len(x) && (j == len(y) || t[i+1][j] >= t[i][j+1]):
				add('-', x[i:i+1])
				i++
			default:
				add('+', y[j:j+1])
				j++
			}
		}
	}
	add(' ', a[len(a)-post:])
	if len(all) > 0 && strings.TrimSuffix(old, "\n") == strings.TrimSuffix(new, "\n") && old != new {
		all = append(all, Line{'+', "[only the line break at the end changes]"})
	}

	// Keep lines close to a change.
	keep := make([]bool, len(all))
	for i, l := range all {
		if l.Op != ' ' {
			for k := max(0, i-3); k < min(len(all), i+4); k++ {
				keep[k] = true
			}
		}
	}
	var out []Line
	for i := 0; i < len(all); {
		if keep[i] {
			out = append(out, all[i])
			i++
			continue
		}
		n := i
		for i < len(all) && !keep[i] {
			i++
		}
		out = append(out, Line{'@', fmt.Sprintf("unchanged lines: %d", i-n)})
	}
	return out
}

// Count returns the added and removed lines of a diff.
func Count(d []Line) (add, del int) {
	for _, l := range d {
		switch l.Op {
		case '+':
			add++
		case '-':
			del++
		}
	}
	return
}

// Clean removes terminal control sequences from program output.
func Clean(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\r\n", "\n")
	return Reveal(s)
}

// Reveal makes characters that could disguise text visible: control codes that
// move the cursor, and invisible or direction-changing Unicode. Whatever the
// user approves must be exactly what they see.
func Reveal(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			sb.WriteRune(r)
		case r == '\t':
			sb.WriteString("    ")
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r),
			unicode.Is(unicode.Co, r), r != ' ' && unicode.Is(unicode.Zs, r), unicode.Is(unicode.Variation_Selector, r),
			r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0: // blank Hangul fillers
			fmt.Fprintf(&sb, "<U+%04X>", r)
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
