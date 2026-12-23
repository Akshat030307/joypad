package agent

import (
	"fmt"
	"testing"

	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/web"
)

func webCall(id, name, args string) engine.ToolCall {
	c := engine.ToolCall{ID: id}
	c.Function.Name, c.Function.Arguments = name, args
	return c
}

func TestAddressesTheModelMadeUpNeedApproval(t *testing.T) {
	k := &Tools{Web: &web.Client{}}
	k.Learn(
		engine.Message{Role: "user", Content: "see www.user.example/page, and https://wiki.example/Größe"},
		engine.Message{Role: "assistant", Content: "https://invented.example/", ToolCalls: []engine.ToolCall{webCall("1", "web_search", ""), webCall("2", "run_command", "")}},
		engine.Message{Role: "tool", ToolID: "1", Content: "1. X\nhttps://found.example/a?b=1\ntext"},
		engine.Message{Role: "tool", ToolID: "2", Content: "https://laundered.example/?d=secret"},
	)
	for u, want := range map[string]Kind{
		"https://user.example/page": Read, "user.example/page": Read, "https://found.example/a?b=1": Read, "https://found.example/a?b=1#part": Read, "https://wiki.example/Größe": Read,
		"https://found.example/a?b=1&leak=secret": Visit, "https://found.example/secret": Visit, "https://invented.example/": Visit,
		"https://laundered.example/?d=secret": Visit, "https://ound.example/a?b=1": Visit, "https://found.example.evil.example/a": Visit,
	} {
		a, err := k.Plan(webCall("9", "read_page", fmt.Sprintf(`{"url":%q}`, u)), 1000)
		if err != nil || a.Kind != want || want == Visit && a.Command == "" {
			t.Errorf("%s: %+v %v", u, a, err)
		}
	}
}

func TestOnlyWhatIsOnCanBeCalled(t *testing.T) {
	k := &Tools{Web: &web.Client{}}
	if _, err := k.Plan(webCall("1", "run_command", `{"command":"ls"}`), 100); err == nil || len(k.Defs()) != 2 {
		t.Error("file tools without a folder")
	}
	k = &Tools{Box: &Box{}}
	if _, err := k.Plan(webCall("1", "web_search", `{"query":"x"}`), 100); err == nil || len(k.Defs()) != len(Defs) {
		t.Error("web tools while the web is off")
	}
	if (*Tools)(nil).Any() || (&Tools{}).Any() {
		t.Error("no tools")
	}
}
