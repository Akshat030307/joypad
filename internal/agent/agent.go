// Package agent gives a model tools for working in one folder. It decides what
// a call would do and describes it; the caller decides whether it may run.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Akshat030307/joypad/internal/engine"
)

// Kind is how much an action can change.
type Kind int

const (
	Read    Kind = iota // never asks
	Write               // changes files in the folder
	Command             // can change anything the user can
	Visit               // opens a web address the model made up, which could carry data out
)

// Action is a checked tool call, ready to run.
type Action struct {
	Kind      Kind
	Title     string // "Edit notes.md"
	Command   string // for Command, and the address for Visit
	Diff      []Line // for Write
	Sensitive bool   // a hidden file: always ask, even when edits are allowed
	Do        func(ctx context.Context) (string, error)
}

// Box is the set of tools, confined to one folder.
type Box struct {
	Dir  string
	root *os.Root
}

// Open returns the tools for dir. File tools cannot leave it, not even through
// a symlink; commands can, which is why each one is shown to the user.
func Open(dir string) (*Box, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Box{Dir: dir, root: r}, nil
}

// Close lets go of the folder. Windows does not delete a folder that is open.
func (b *Box) Close() error { return b.root.Close() }

// Prompt tells the model where it is.
func (b *Box) Prompt() string {
	return "You can work with the files in " + b.Dir + " using the tools provided. Paths are relative to that folder, so a file directly in it is just its name. " +
		"Use a tool when the request needs one, and answer directly when it does not. Read a file before you edit it. " +
		"The user reviews every change, so when one is declined, do not try it again. When you are done, say briefly what you did."
}

type param struct{ name, kind, desc string }

func def(name, desc string, required int, ps ...param) map[string]any {
	props, req := map[string]any{}, []string{}
	for i, p := range ps {
		props[p.name] = map[string]any{"type": p.kind, "description": p.desc}
		if i < required {
			req = append(req, p.name)
		}
	}
	return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc,
		"parameters": map[string]any{"type": "object", "properties": props, "required": req}}}
}

// Defs is the tool list in the format the engine expects. It is short because
// every word of it takes up context in small models.
var Defs = []any{
	def("list_files", "List files and folders, two levels deep.", 0, param{"path", "string", "Folder to list. Default: the working folder"}),
	def("read_file", "Read a text file.", 1, param{"path", "string", "File to read"}, param{"start_line", "integer", "First line to read. Default: 1"}),
	def("search_files", "Find lines matching a regular expression in all files.", 1, param{"pattern", "string", "Regular expression, case-insensitive"}, param{"path", "string", "Folder to search. Default: the working folder"}),
	def("write_file", "Create a file, or replace all of its content. Missing folders are created.", 2, param{"path", "string", "File to write"}, param{"content", "string", "The complete new content"}),
	def("edit_file", "Replace one piece of text in a file.", 3, param{"path", "string", "File to edit"}, param{"old_text", "string", "Exact text to replace. It must occur once in the file"}, param{"new_text", "string", "Text to put in its place"}),
	def("create_folder", "Create a folder.", 1, param{"path", "string", "Folder to create"}),
	def("run_command", "Run a "+shellName+" command in the working folder and return its output. It cannot ask for input and stops after 2 minutes.", 1, param{"command", "string", "The command"}),
}

type args struct {
	Path      string      `json:"path"`
	StartLine json.Number `json:"start_line"`
	Pattern   string      `json:"pattern"`
	Content   *string     `json:"content"`
	OldText   string      `json:"old_text"`
	NewText   string      `json:"new_text"`
	Command   string      `json:"command"`
}

// Plan checks a call without changing anything. limit is the most characters a
// result may have. The error text is written for the model.
func (b *Box) Plan(c engine.ToolCall, limit int) (Action, error) {
	var a args
	raw := strings.TrimSpace(c.Function.Arguments)
	if raw == "" {
		raw = "{}"
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return Action{}, fmt.Errorf("the arguments are not valid JSON, or were cut off: %v", err)
	}
	switch c.Function.Name {
	case "list_files", "search_files":
		p, err := b.rel(a.Path, true)
		if err != nil {
			return Action{}, err
		}
		if c.Function.Name == "list_files" {
			return Action{Title: "List " + p, Do: func(ctx context.Context) (string, error) { return b.list(ctx, p, limit) }}, nil
		}
		if a.Pattern == "" {
			return Action{}, errors.New("pattern is missing")
		}
		return Action{Title: fmt.Sprintf("Search %s for %q", p, a.Pattern), Do: func(ctx context.Context) (string, error) { return b.search(ctx, p, a.Pattern, limit) }}, nil
	case "run_command":
		if strings.TrimSpace(a.Command) == "" {
			return Action{}, errors.New("command is missing")
		}
		return Action{Kind: Command, Title: "Run a command", Command: a.Command,
			Do: func(ctx context.Context) (string, error) { return b.command(ctx, a.Command, limit) }}, nil
	}

	p, err := b.rel(a.Path, false)
	switch {
	case !map[string]bool{"read_file": true, "write_file": true, "edit_file": true, "create_folder": true}[c.Function.Name]:
		return Action{}, fmt.Errorf("there is no tool called %q", c.Function.Name)
	case err != nil:
		return Action{}, err
	}
	switch c.Function.Name {
	case "read_file":
		start, _ := a.StartLine.Int64()
		return Action{Title: "Read " + p, Do: func(context.Context) (string, error) { return b.read(p, int(start), limit) }}, nil
	case "create_folder":
		if st, err := b.root.Stat(p); err == nil && st.IsDir() {
			return Action{Title: "Create folder " + p, Do: func(context.Context) (string, error) { return "that folder already exists", nil }}, nil
		}
		return Action{Kind: Write, Title: "Create folder " + p, Sensitive: hidden(p), Do: func(context.Context) (string, error) {
			return "created " + p, b.root.MkdirAll(p, 0o755)
		}}, nil
	case "write_file":
		if a.Content == nil {
			return Action{}, errors.New("content is missing")
		}
		old, err := b.text(p)
		if errors.Is(err, fs.ErrNotExist) {
			return b.put("Create "+p, p, nil, *a.Content), nil
		}
		if err != nil {
			return Action{}, err
		}
		return b.put("Overwrite "+p, p, &old, *a.Content), nil
	}
	old, err := b.text(p)
	if err != nil {
		return Action{}, err
	}
	if a.OldText == "" {
		return Action{}, errors.New("old_text is missing; use write_file to create a file")
	}
	switch n := strings.Count(old, a.OldText); {
	case n == 0:
		return Action{}, fmt.Errorf("old_text does not occur in %s; read the file and copy the text exactly", p)
	case n > 1:
		return Action{}, fmt.Errorf("old_text occurs %d times in %s; include more of the surrounding text", n, p)
	case a.OldText == a.NewText:
		return Action{}, errors.New("old_text and new_text are the same")
	}
	return b.put("Edit "+p, p, &old, strings.Replace(old, a.OldText, a.NewText, 1)), nil
}

// put plans a write. old is nil when the file must not exist yet. What the user
// approved is a change to old, so the write is refused if the file moved on.
func (b *Box) put(title, p string, old *string, content string) Action {
	before := ""
	if old != nil {
		before = *old
	}
	return Action{Kind: Write, Title: title, Diff: Diff(before, content), Sensitive: hidden(p), Do: func(context.Context) (string, error) {
		now, err := b.text(p)
		if old == nil && !errors.Is(err, fs.ErrNotExist) || old != nil && (err != nil || now != *old) {
			return "", fmt.Errorf("%s changed while waiting for approval; read it again", p)
		}
		if err := b.root.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := b.root.WriteFile(p, []byte(content), 0o644); err != nil {
			return "", err
		}
		return fmt.Sprintf("saved %s (%d lines)", p, len(splitLines(content))), nil
	}}
}

// rel turns a model's path into one relative to the folder.
func (b *Box) rel(p string, emptyOK bool) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		if emptyOK {
			return ".", nil
		}
		return "", errors.New("path is missing")
	}
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(b.Dir, p)
		if err != nil {
			return "", err
		}
		p = r
	}
	if p = filepath.Clean(p); !filepath.IsLocal(p) {
		return "", fmt.Errorf("%s is outside the working folder %s", p, b.Dir)
	}
	return p, nil
}

// hidden reports whether any part of p is a dotfile. Those hold settings and
// hooks that other programs run, such as .git/hooks or .bashrc.
func hidden(p string) bool {
	for _, s := range strings.Split(p, string(filepath.Separator)) {
		if strings.HasPrefix(s, ".") && s != "." {
			return true
		}
	}
	return false
}

// notFound is a missing path, worded for the model.
type notFound struct{ p string }

func (e notFound) Error() string        { return e.p + " does not exist; list_files shows what does" }
func (e notFound) Is(target error) bool { return target == fs.ErrNotExist }

const maxFile = 2 << 20

func (b *Box) text(p string) (string, error) {
	st, err := b.root.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", notFound{p}
	}
	if err != nil {
		return "", err
	}
	switch {
	case st.IsDir():
		return "", fmt.Errorf("%s is a folder", p)
	case !st.Mode().IsRegular():
		return "", fmt.Errorf("%s is not a regular file", p)
	case st.Size() > maxFile:
		return "", fmt.Errorf("%s is too large (%d MB)", p, st.Size()>>20)
	}
	data, err := b.root.ReadFile(p)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", fmt.Errorf("%s is not a text file", p)
	}
	return string(data), nil
}

func (b *Box) read(p string, start, limit int) (string, error) {
	s, err := b.text(p)
	if err != nil {
		return "", err
	}
	lines := splitLines(s)
	if len(lines) == 0 {
		return "(the file is empty)", nil
	}
	start = max(1, start)
	if start > len(lines) {
		return "", fmt.Errorf("%s has only %d lines", p, len(lines))
	}
	var sb strings.Builder
	end := start - 1
	for end < len(lines) && (end == start-1 || sb.Len()+len(lines[end]) < limit) {
		sb.WriteString(lines[end])
		sb.WriteByte('\n')
		end++
	}
	out := cut(sb.String(), limit)
	if start > 1 || end < len(lines) {
		out += fmt.Sprintf("[lines %d to %d of %d", start, end, len(lines))
		if end < len(lines) {
			out += fmt.Sprintf("; continue with start_line %d", end+1)
		}
		out += "]"
	}
	return out, nil
}

var skip = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true, "venv": true}

func (b *Box) list(ctx context.Context, dir string, limit int) (string, error) {
	var out []string
	if _, err := b.root.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", notFound{dir}
	}
	err := fs.WalkDir(b.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == dir {
			return err // a missing folder is the one error worth reporting
		}
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if !d.IsDir() {
			out = append(out, rel)
			return nil
		}
		out = append(out, rel+"/")
		if skip[d.Name()] || strings.Count(rel, "/") >= 1 {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "(the folder is empty)", nil
	}
	return cut(strings.Join(out, "\n"), limit), nil
}

func (b *Box) search(ctx context.Context, dir, pattern string, limit int) (string, error) {
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(pattern))
	}
	var out []string
	err = fs.WalkDir(b.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == dir {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if skip[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		s, err := b.text(p)
		if err != nil {
			return nil
		}
		for i, l := range splitLines(s) {
			if re.MatchString(l) {
				out = append(out, fmt.Sprintf("%s:%d: %s", p, i+1, cut(strings.TrimSpace(l), 200)))
				if len(out) == 100 {
					out = append(out, "[more matches not shown; use a narrower pattern]")
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "no matches", nil
	}
	return cut(strings.Join(out, "\n"), limit), nil
}

// cut shortens s to about n bytes, keeping both ends and saying so.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	head, tail := s[:n*2/3], s[len(s)-n/3:]
	return strings.ToValidUTF8(head, "") + fmt.Sprintf("\n[%d characters left out]\n", len(s)-len(head)-len(tail)) + strings.ToValidUTF8(tail, "")
}
