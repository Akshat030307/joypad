package history

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/Akshat030307/joypad/internal/engine"
)

func TestSaveListDelete(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	now := time.Now()
	old, recent := Info{ID: "a", Title: "one\ntwo", Updated: now}, Info{ID: "b", Updated: now.Add(time.Hour)}
	turns := []Turn{{User: true, Text: "hi\nthere"}, {Text: "yes", Stats: &engine.Stats{Tokens: 3}}, {Tool: &Step{ID: "x", State: "done"}}}
	for _, in := range []Info{old, recent} {
		if err := Save(in, turns); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := file("a")
	if st, err := os.Stat(p); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Error("other users can read chats", st.Mode(), err)
	}
	if err := os.WriteFile(dir()+"/broken.json", []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := List(); len(l) != 2 || l[0].ID != "b" || l[1].Title != old.Title {
		t.Errorf("%+v", l)
	}
	in, got, err := Load("a")
	if err != nil || in.Title != old.Title || len(got) != 3 || got[0].Text != "hi\nthere" || got[1].Stats.Tokens != 3 || got[2].Tool.ID != "x" {
		t.Error(in, got, err)
	}
	if err := Delete("a"); err != nil || len(List()) != 1 {
		t.Error("not deleted", err)
	}
	for _, id := range []string{"", "..", "../a", "/etc/passwd"} {
		if Delete(id) == nil {
			t.Errorf("%q was accepted", id)
		}
	}
}
