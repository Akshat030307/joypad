package web

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// line returns the text in n on one line.
func line(n *html.Node) string {
	var sb strings.Builder
	for m := range n.Descendants() {
		if m.Type == html.TextNode {
			sb.WriteString(m.Data)
		}
	}
	return oneLine(sb.String())
}

// noise holds what is not part of what a page says.
var noise = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true, atom.Nav: true,
	atom.Footer: true, atom.Aside: true, atom.Form: true, atom.Button: true, atom.Select: true, atom.Iframe: true, atom.Head: true, atom.Canvas: true}

// invisible reports whether a reader would not see n. Hidden text is a common
// way to slip instructions to a model.
func invisible(n *html.Node) bool {
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden":
			return true
		case "aria-hidden":
			return a.Val == "true"
		case "style":
			s := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
			if strings.Contains(s, "display:none") || strings.Contains(s, "visibility:hidden") || strings.Contains(s, "font-size:0") || strings.Contains(s, "opacity:0;") || strings.HasSuffix(s, "opacity:0") {
				return true
			}
		}
	}
	return false
}

var blocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Main: true, atom.Ul: true, atom.Ol: true, atom.Li: true,
	atom.Table: true, atom.Tr: true, atom.Blockquote: true, atom.Pre: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.Figure: true, atom.Figcaption: true, atom.Header: true, atom.Hr: true, atom.Details: true, atom.Summary: true}

var spaced = map[atom.Atom]bool{atom.P: true, atom.Ul: true, atom.Ol: true, atom.Table: true, atom.Blockquote: true, atom.Pre: true, atom.Article: true, atom.Section: true}

// extract returns the title and the readable text of a page: its main part if
// it marks one, without menus, scripts and anything hidden.
func extract(doc *html.Node) (title, text string) {
	var body *html.Node
	var best string
	for n := range doc.Descendants() {
		switch n.DataAtom {
		case atom.Title:
			if title == "" && n.Namespace == "" {
				title = line(n)
			}
		case atom.Body:
			body = n
		}
		if n.DataAtom == atom.Main || n.DataAtom == atom.Article || attr(n, "role") == "main" {
			if t := write(n); len(t) > len(best) {
				best = t
			}
		}
	}
	if body == nil {
		body = doc
	}
	if all := write(body); len(best) < 400 && len(all) > len(best) {
		return title, all
	}
	return title, best
}

type writer struct {
	sb    strings.Builder
	lines int  // line ends owed before the next text
	space bool // a space is owed
	mark  bool // a list mark was just written, and its text goes next to it
}

func (w *writer) newline(n int) {
	if !w.mark {
		w.lines = max(w.lines, n)
	}
}

func (w *writer) text(s string) {
	if s == "" {
		return
	}
	if w.sb.Len() > 0 && w.lines > 0 {
		w.sb.WriteString(strings.Repeat("\n", w.lines))
	} else if w.space && w.sb.Len() > 0 {
		w.sb.WriteByte(' ')
	}
	w.lines, w.space, w.mark = 0, false, false
	w.sb.WriteString(s)
}

func write(n *html.Node) string {
	w := &writer{}
	w.walk(n, false, 0)
	return strings.TrimSpace(w.sb.String())
}

func (w *writer) walk(n *html.Node, pre bool, depth int) {
	if depth > 400 { // deeper than any real page
		return
	}
	if n.Type == html.TextNode {
		if pre {
			w.text(strings.TrimRight(n.Data, "\n"))
			if strings.HasSuffix(n.Data, "\n") {
				w.newline(1)
			}
			return
		}
		s := oneLine(n.Data)
		if s == "" {
			w.space = w.space || n.Data != ""
			return
		}
		w.space = w.space || strings.ContainsAny(n.Data[:1], " \n\t\r")
		w.text(s)
		w.space = strings.ContainsAny(n.Data[len(n.Data)-1:], " \n\t\r")
		return
	}
	if n.Type == html.ElementNode && (noise[n.DataAtom] || invisible(n)) {
		return
	}
	gap := 0
	if blocks[n.DataAtom] {
		gap = 1
	}
	if spaced[n.DataAtom] {
		gap = 2
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		if line(n) == "" {
			return
		}
		w.newline(2)
		w.text(strings.Repeat("#", int(n.Data[1]-'0')))
		w.space, w.mark, gap = true, true, 2
	case atom.Li:
		w.newline(1)
		w.text("-")
		w.space, w.mark = true, true
	case atom.Br:
		w.newline(1)
	case atom.Td, atom.Th:
		if n.PrevSibling != nil && w.lines == 0 {
			w.space = true
			w.text("|")
			w.space = true
		}
	case atom.Pre:
		pre = true
		w.newline(gap)
	default:
		w.newline(gap)
	}
	for c := range n.ChildNodes() {
		w.walk(c, pre, depth+1)
	}
	w.newline(gap)
}
