package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

// QuantType is an output format offered by the quantizer. Types that need an
// importance matrix to be usable (IQ1, IQ2) are left out.
type QuantType struct {
	Name string
	Bits float64 // average bits per weight, for size estimates
	Desc string
}

var QuantTypes = []QuantType{
	{"Q8_0", 8.5, "nearly identical to the original"},
	{"Q6_K", 6.6, "very close to the original"},
	{"Q5_K_M", 5.7, "low quality loss"},
	{"Q5_K_S", 5.55, "low quality loss, slightly smaller"},
	{"Q4_K_M", 4.9, "best balance of size and quality"},
	{"Q4_K_S", 4.65, "a little smaller than Q4_K_M"},
	{"IQ4_XS", 4.3, "smallest good 4-bit, slower on CPU"},
	{"Q3_K_L", 4.2, "noticeable quality loss"},
	{"Q3_K_M", 3.9, "noticeable quality loss"},
	{"Q3_K_S", 3.5, "high quality loss"},
	{"Q2_K", 3.0, "very high quality loss, last resort"},
	{"F16", 16, "no quantization, 16-bit GGUF"},
}

func (q QuantType) Size(params uint64) int64 { return int64(float64(params) * q.Bits / 8) }

// QuantPath is where a quantized copy of m will be written.
func QuantPath(m models.Model, q QuantType) string {
	base := filepath.Base(m.Name)
	return filepath.Join(config.ModelsDir(), base, base+"-"+q.Name+".gguf")
}

// DiskNeeded is the peak extra disk space used while producing types from m.
func DiskNeeded(m models.Model, types []QuantType) int64 {
	var n int64
	temp := m.Kind == models.HF
	for _, t := range types {
		n += t.Size(m.Params)
		if t.Name == "F16" {
			temp = false // the intermediate file is the requested output
		}
	}
	if temp {
		n += int64(m.Params) * 2
	}
	return n
}

const diskReserve = 2 << 30

// PlanQuantize checks that a job can run before starting it.
func PlanQuantize(m models.Model, types []QuantType) error {
	if len(types) == 0 {
		return errors.New("choose at least one type")
	}
	for _, t := range types {
		if p := QuantPath(m, t); exists(p) {
			return fmt.Errorf("%s already exists", p)
		}
		if t.Name == "F16" && m.Kind != models.HF && m.Quant != "F32" && m.Quant != "BF16" {
			return errors.New("F16 output only makes sense from an unquantized source")
		}
	}
	need, free := DiskNeeded(m, types), FreeDisk(config.ModelsDir())
	if need+diskReserve > free {
		return fmt.Errorf("needs about %s plus a 2 GB reserve, but only %s is free", models.Bytes(need), models.Bytes(free))
	}
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

var (
	percentRe = regexp.MustCompile(`(\d+)%\|`)
	tensorRe  = regexp.MustCompile(`^\[\s*(\d+)/\s*(\d+)\]`)
)

// Quantize converts m if needed and writes one file per type. Outputs appear
// under their final name only once complete.
func Quantize(ctx context.Context, j *jobs.Job, m models.Model, types []QuantType) error {
	dir := filepath.Dir(QuantPath(m, types[0]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	defer os.Remove(dir) // only succeeds if nothing was written

	total, step := float64(len(types)), 0.0
	src, f16 := m.Path, ""
	keepF16 := false
	if m.Kind == models.HF {
		for _, t := range types {
			keepF16 = keepF16 || t.Name == "F16"
		}
		if !keepF16 {
			total++
		}
		if err := EnsureConverter(ctx, j); err != nil {
			return err
		}
		f16 = filepath.Join(dir, filepath.Base(m.Name)+"-F16.gguf.part")
		defer os.Remove(f16)
		label := "converting to 16-bit GGUF"
		outtype := "auto" // keeps BF16 weights exact for the quantizer
		if keepF16 {
			outtype = "f16"
		}
		j.Step(label, 0)
		err := run(ctx, []string{"HF_HUB_OFFLINE=1", "PYTHONUNBUFFERED=1"}, func(l string) {
			if p := percentRe.FindStringSubmatch(l); p != nil {
				n, _ := strconv.Atoi(p[1])
				j.Step(label, float64(n)/100/total)
				return
			}
			j.Logf(l)
		}, python(), filepath.Join(Root(), "convert_hf_to_gguf.py"), m.Path, "--outfile", f16, "--outtype", outtype)
		if err != nil {
			return fmt.Errorf("conversion failed: %w", err)
		}
		src, step = f16, 1
	}

	var made []string
	for _, t := range types {
		out := QuantPath(m, t)
		if t.Name == "F16" && f16 != "" {
			continue // renamed at the end, after the other types have read it
		}
		part := out + ".part"
		defer os.Remove(part)
		label := "quantizing to " + t.Name
		j.Step(label, step/total)
		args := []string{}
		if !m.FullPrecision() {
			args = append(args, "--allow-requantize")
		}
		args = append(args, src, part, t.Name, strconv.Itoa(max(1, runtime.NumCPU()-2)))
		base := step
		err := run(ctx, nil, func(l string) {
			if p := tensorRe.FindStringSubmatch(l); p != nil {
				a, _ := strconv.ParseFloat(p[1], 64)
				b, _ := strconv.ParseFloat(p[2], 64)
				j.Step(label, (base+a/b)/total)
			}
			j.Logf(l)
		}, tool("llama-quantize"), args...)
		if err != nil {
			return fmt.Errorf("quantizing to %s failed: %w", t.Name, err)
		}
		if err := os.Rename(part, out); err != nil {
			return err
		}
		made = append(made, describe(out))
		step++
	}
	if keepF16 {
		out := strings.TrimSuffix(f16, ".part")
		if err := os.Rename(f16, out); err != nil {
			return err
		}
		made = append(made, describe(out))
	}
	j.Step("done", 1)
	j.Result(strings.Join(made, ", "))
	return nil
}

func describe(p string) string {
	if info, err := os.Stat(p); err == nil {
		return fmt.Sprintf("%s (%s)", filepath.Base(p), models.Bytes(info.Size()))
	}
	return filepath.Base(p)
}
