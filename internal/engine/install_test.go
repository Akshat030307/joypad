package engine

import (
	"runtime"
	"strings"
	"testing"
)

func TestPinsLookSane(t *testing.T) {
	for _, key := range []string{"linux-amd64-cpu", "linux-arm64-cpu", "windows-amd64-cpu", "windows-arm64-cpu", "darwin-arm64-metal"} {
		if _, ok := builds[key]; !ok {
			t.Errorf("no engine for %s", key)
		}
	}
	for k, b := range builds {
		files := []struct {
			name string
			sha  string
			size int64
			url  string
		}{{"main", b.Main.SHA256, b.Main.Size, b.Main.URL}}
		if b.Runtime != nil {
			files = append(files, struct {
				name string
				sha  string
				size int64
				url  string
			}{"runtime", b.Runtime.SHA256, b.Runtime.Size, b.Runtime.URL})
		}
		for _, f := range files {
			if len(f.sha) != 64 || f.size <= 0 || !strings.Contains(f.url, "/download/"+Tag+"/") {
				t.Errorf("%s %s: %+v", k, f.name, f)
			}
		}
		if (b.CUDA > 0) != (b.Runtime != nil) {
			t.Errorf("%s: CUDA builds need their runtime and only they", k)
		}
	}
	if len(source.SHA256) != 64 || !strings.HasSuffix(source.URL, Tag+".tar.gz") {
		t.Errorf("source: %+v", source)
	}
	if len(GGUFArchs()) < 50 || !SupportedArchs()["Qwen3ForCausalLM"] {
		t.Errorf("the embedded architecture lists look wrong: %d, qwen3 %v", len(GGUFArchs()), SupportedArchs()["Qwen3ForCausalLM"])
	}
}

func TestChooseCPU(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS always uses the Metal engine")
	}
	b, err := Choose("cpu")
	if err != nil {
		t.Skip("no ready-made engine for this system:", err)
	}
	if b.ID != "cpu" || b.NeedRuntime || b.Size() != b.Main.Size {
		t.Errorf("%+v", b)
	}
}
