package weekly

import (
	"testing"

	"github.com/Akshat030307/joypad/internal/hf"
)

func TestChoose(t *testing.T) {
	gb := func(f float64) int64 { return int64(f * (1 << 30)) }
	files := func(sizes ...float64) (cs []hf.Choice) {
		for i, s := range sizes {
			cs = append(cs, hf.Choice{Label: string(rune('a'+i)) + ".gguf", Size: gb(s)})
		}
		return
	}
	for _, c := range []struct {
		name   string
		cs     []hf.Choice
		params uint64
		vram   float64
		want   string
		fit    string
	}{
		{"best that fits, but not F16", files(2.3, 2.7, 4.3, 8.0), 4e9, 10, "c.gguf", "fits GPU"},
		{"largest that fits", files(2.3, 2.7, 4.3, 8.0), 4e9, 4, "b.gguf", "fits GPU"},
		{"smallest 4-bit when shared", files(3.5, 5.5, 6.5, 9.5), 9e9, 6, "b.gguf", "GPU+CPU"},
		{"no GPU", files(2.3, 4.3), 4e9, 0, "a.gguf", "CPU"},
		{"only a tiny quant fits", files(5, 16), 27e9, 6.1, "a.gguf", "fits GPU"},
		{"nothing fits", files(16), 27e9, 6, "", ""},
		{"projector is not a model", []hf.Choice{{Label: "mmproj-F16.gguf", Size: gb(2)}}, 4e9, 6, "", ""},
	} {
		got, fit, _, ok := choose(c.cs, c.params, gb(c.vram), gb(15))
		if got.Label != c.want || fit != c.fit || ok != (c.want != "") {
			t.Errorf("%s: got %q %q", c.name, got.Label, fit)
		}
	}
}

func TestKey(t *testing.T) {
	a := hf.Trend{Repo: hf.Repo{ID: "unsloth/Qwen3.5-9B-GGUF"}, Tags: []string{"base_model:Qwen/Qwen3.5-9B", "base_model:quantized:Qwen/Qwen3.5-9B"}}
	b := hf.Trend{Repo: hf.Repo{ID: "Qwen/Qwen3.5-9B-Instruct-GGUF"}}
	c := hf.Trend{Repo: hf.Repo{ID: "org/New-9B"}, Tags: []string{"base_model:finetune:Qwen/Qwen3.5-9B"}}
	if key(a) != key(b) || key(a) == key(c) {
		t.Error(key(a), key(b), key(c))
	}
}
