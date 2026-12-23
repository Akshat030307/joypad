package train

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akshat030307/joypad/internal/models"
)

func TestInspect(t *testing.T) {
	dir := t.TempDir()
	put := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		path, format string
		n            int
		err          string
	}{
		{put("a.jsonl", `{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"}]}`+"\n\n"+`{"messages":[]}`), "conversations", 2, ""},
		{put("b.json", `[{"instruction":"a","output":"b"},{"instruction":"c","output":"d"},{"instruction":"e","output":"f"}]`), "questions and answers", 3, ""},
		{put("c.csv", "question,answer\nq1,a1\nq2,\"a,2\"\n"), "questions and answers", 2, ""},
		{put("d.txt", "some words here"), "plain text, 3 words", 1, ""},
		{put("e.jsonl", `{"title":"x","label":1}`), "", 0, "These have: label, title"},
		{put("f.jsonl", "not json"), "", 0, "not a JSON object"},
		{put("g.json", `{"a":1}`), "", 0, "JSON list"},
		{put("h.pdf", "x"), "", 0, "use a .jsonl"},
		{put("i.jsonl", ""), "", 0, "no examples"},
		{"tatsu-lab/alpaca", "Hugging Face dataset", -1, ""},
		{"HuggingFaceH4/ultrachat_200k@train_sft", "Hugging Face dataset", -1, ""},
		{filepath.Join(dir, "missing.jsonl"), "", 0, "does not exist"},
		{"", "", 0, "type a file"},
		{dir, "", 0, "folder"},
	} {
		d, err := Inspect(c.path)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v", c.path, err)
			}
			continue
		}
		if err != nil || d.Format != c.format || d.Examples != c.n {
			t.Errorf("%s: %+v %v", c.path, d, err)
		}
	}
}

func TestPlanNamesAndTrainable(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	base := models.Model{Path: "/x.gguf", Name: "Qwen3-1.7B", Quant: "Q8_0", Params: 1.7e9, Format: "gguf", Kind: models.Chat, Arch: "qwen3"}
	p := NewPlan(base, Data{Spec: "~/data/My support tickets!.jsonl"}, 2, "auto")
	if p.Name != "Qwen3-1.7B-My-support-tickets" || p.Quant.Name != "Q8_0" {
		t.Error(p.Name, p.Quant.Name)
	}
	if err := os.MkdirAll(filepath.Join(Records(), p.Name), 0o755); err != nil {
		t.Fatal(err)
	}
	if q := NewPlan(base, Data{Spec: "~/data/My support tickets!.jsonl"}, 2, "auto"); q.Name != p.Name+"-2" {
		t.Error("reused a name:", q.Name)
	}
	if q := NewPlan(models.Model{Name: "Big", Params: 8e9}, Data{Spec: "tatsu-lab/alpaca"}, 1, "auto"); q.Name != "Big-alpaca" || q.Quant.Name != "Q4_K_M" {
		t.Error(q.Name, q.Quant.Name)
	}
	for m, want := range map[*models.Model]bool{
		&base: true,
		{Kind: models.HF, Arch: "Qwen3ForCausalLM"}:                   true,
		{Kind: models.HF, Arch: "OddForCausalLM"}:                     false,
		{Kind: models.Chat, Format: "gguf", Arch: "qwen3", Shards: 3}: false,
		{Kind: models.Chat, Format: "gguf", Arch: "rwkv7"}:            false,
		{Kind: models.Embedding, Format: "gguf", Arch: "bert"}:        false,
	} {
		if ok, why := Trainable(*m, map[string]bool{"Qwen3ForCausalLM": true}); ok != want || !ok && why == "" {
			t.Errorf("%+v: %v %q", *m, ok, why)
		}
	}
}
