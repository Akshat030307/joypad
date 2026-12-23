package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Akshat030307/joypad/internal/engine"
)

func call(name string, args map[string]any) engine.ToolCall {
	var c engine.ToolCall
	b, _ := json.Marshal(args)
	c.Function.Name, c.Function.Arguments = name, string(b)
	return c
}

func do(t *testing.T, b *Box, name string, args map[string]any) (string, error) {
	t.Helper()
	a, err := b.Plan(call(name, args), 4000)
	if err != nil {
		return "", err
	}
	return a.Do(context.Background())
}

func box(t *testing.T) (*Box, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "work")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, dir
}

func TestCannotLeaveFolder(t *testing.T) {
	b, dir := box(t)
	outside := filepath.Dir(dir)
	for link, to := range map[string]string{"up": "..", "abs": outside, "file": "../secret"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip("symlinks need developer mode on Windows:", err)
			}
			t.Fatal(err)
		}
	}
	for _, p := range []string{"../secret", "a/../../secret", filepath.Join(outside, "secret"), "up/secret", "abs/secret", "file", "/etc/passwd", ".."} {
		for name, args := range map[string]map[string]any{
			"read_file": {"path": p}, "write_file": {"path": p, "content": "x"}, "create_folder": {"path": p + "/new"},
			"edit_file": {"path": p, "old_text": "secret", "new_text": "x"},
		} {
			if out, err := do(t, b, name, args); err == nil {
				t.Errorf("%s %s succeeded: %s", name, p, out)
			}
		}
	}
	for _, p := range []string{"up", "abs", ".."} {
		if out, _ := do(t, b, "list_files", map[string]any{"path": p}); strings.Contains(out, "secret") {
			t.Errorf("list_files %s leaked %q", p, out)
		}
	}
	if out, _ := do(t, b, "search_files", map[string]any{"pattern": "secret"}); out != "no matches" {
		t.Errorf("search leaked %q", out)
	}
	got, _ := os.ReadFile(filepath.Join(outside, "secret"))
	if es, _ := os.ReadDir(outside); string(got) != "secret" || len(es) != 2 {
		t.Errorf("outside was changed: %q, %d entries", got, len(es))
	}
}

func TestPlanChangesNothing(t *testing.T) {
	b, dir := box(t)
	for name, args := range map[string]map[string]any{
		"write_file": {"path": "a/b.txt", "content": "x"}, "create_folder": {"path": "c"}, "run_command": {"command": "touch d"},
	} {
		a, err := b.Plan(call(name, args), 4000)
		if err != nil || a.Kind == Read {
			t.Errorf("%s: kind %v, err %v; it must need approval", name, a.Kind, err)
		}
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("planning created %v", es)
	}
}

func TestWriteAndEdit(t *testing.T) {
	b, dir := box(t)
	if _, err := do(t, b, "write_file", map[string]any{"path": "a/b.txt", "content": "one\ntwo\ntwo\n"}); err != nil {
		t.Fatal(err)
	}
	if _, err := do(t, b, "edit_file", map[string]any{"path": "a/b.txt", "old_text": "two", "new_text": "x"}); err == nil {
		t.Error("ambiguous edit was accepted")
	}
	if _, err := do(t, b, "edit_file", map[string]any{"path": filepath.Join(dir, "a/b.txt"), "old_text": "one", "new_text": "1"}); err != nil {
		t.Error(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a/b.txt")); string(got) != "1\ntwo\ntwo\n" {
		t.Errorf("got %q", got)
	}
	// The file changes between showing the diff and the approval.
	a, err := b.Plan(call("write_file", map[string]any{"path": "a/b.txt", "content": "new"}), 4000)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "a/b.txt"), []byte("user's work"), 0o644)
	if _, err := a.Do(context.Background()); err == nil {
		t.Error("overwrote a file that changed after the diff was shown")
	}
	for p, want := range map[string]bool{".bashrc": true, ".git/hooks/pre-commit": true, "src/.env": true, "src/main.go": false, "./x": false} {
		if a, err := b.Plan(call("write_file", map[string]any{"path": p, "content": ""}), 4000); err != nil || a.Sensitive != want {
			t.Errorf("%s: sensitive %v, err %v", p, a.Sensitive, err)
		}
	}
}

func TestReadIsPaged(t *testing.T) {
	b, dir := box(t)
	os.WriteFile(filepath.Join(dir, "big"), []byte(strings.Repeat("line of text\n", 1000)), 0o644)
	os.WriteFile(filepath.Join(dir, "bin"), []byte{1, 0, 2}, 0o644)
	out, err := do(t, b, "read_file", map[string]any{"path": "big"})
	if err != nil || len(out) > 4200 || !strings.Contains(out, "continue with start_line 308") {
		t.Errorf("%v %d %q", err, len(out), out[max(0, len(out)-80):])
	}
	if out, _ = do(t, b, "read_file", map[string]any{"path": "big", "start_line": "999"}); !strings.Contains(out, "999 to 1000 of 1000]") {
		t.Errorf("got %q", out)
	}
	if _, err := do(t, b, "read_file", map[string]any{"path": "bin"}); err == nil {
		t.Error("read a binary file")
	}
}

func TestCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash commands; see TestCommandPowerShell")
	}
	b, dir := box(t)
	commandTimeout = time.Second
	defer func() { commandTimeout = 2 * time.Minute }()
	if out, err := do(t, b, "run_command", map[string]any{"command": "pwd; echo err >&2; exit 3"}); err != nil || out != dir+"\nerr\n[exit code 3]" {
		t.Errorf("%v %q", err, out)
	}
	began := time.Now()
	// The background loop would leave its mark if it survived.
	out, _ := do(t, b, "run_command", map[string]any{"command": "(sleep 3; touch alive) & echo started"})
	if !strings.Contains(out, "started") || time.Since(began) > 2500*time.Millisecond {
		t.Errorf("%q after %s", out, time.Since(began))
	}
	if out, _ = do(t, b, "run_command", map[string]any{"command": "sleep 30"}); !strings.Contains(out, "stopped after") {
		t.Errorf("got %q", out)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "alive")); err == nil {
		t.Error("a background process outlived its command")
	}
}

func TestDiffAndReveal(t *testing.T) {
	s := ""
	for _, l := range Diff("a\nb\nc\nd\ne\nf\ng\nh\n", "a\nb\nc\nd\ne\nX\ng\nh\n") {
		s += string(l.Op) + l.Text + "|"
	}
	if s != "@unchanged lines: 2| c| d| e|-f|+X| g| h|" {
		t.Error(s)
	}
	if got := Reveal("rm x\r\x1b[2K\u202eok\u200b\n"); got != "rm x<U+000D><U+001B>[2K<U+202E>ok<U+200B>\n" {
		t.Error(got)
	}
	if got := Clean("\x1b[31mred\x1b[0m\r\n"); got != "red\n" {
		t.Error(got)
	}
}
