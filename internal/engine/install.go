package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/fetch"
)

// build is one ready-made engine from a llama.cpp release; pins.go lists them.
type build struct {
	ID, Label string
	CUDA      int // major CUDA version, or 0
	Main      fetch.File
	Runtime   *fetch.File // the CUDA libraries, for systems that do not have them
}

// Build is the engine chosen for this computer.
type Build struct {
	build
	Why         string // why this one, in a few words
	NeedRuntime bool   // the CUDA libraries have to be downloaded too
}

// Size is how much is downloaded.
func (b Build) Size() int64 {
	n := b.Main.Size
	if b.NeedRuntime {
		n += b.Runtime.Size
	}
	return n
}

// Installed describes an engine on disk.
type Installed struct {
	Tag   string `json:"tag"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

func engineDir() string  { return filepath.Join(config.DataDir(), "engine") }
func activeFile() string { return filepath.Join(engineDir(), "active") }
func sourceBuild() string {
	return filepath.Join(config.DataDir(), "llama.cpp", "build", "bin")
}

// exe adds the extension programs have on this system.
func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// active is the downloaded engine in use, if any.
func active() (dir string, ok bool) {
	b, err := os.ReadFile(activeFile())
	name := strings.TrimSpace(string(b))
	if err != nil || name == "" || !filepath.IsLocal(name) {
		return "", false
	}
	dir = filepath.Join(engineDir(), name)
	return dir, exists(filepath.Join(dir, exe("llama-server")))
}

// Bin is the folder with llama-server and the other engine programs: a checkout named by
// JOYPAD_LLAMA_CPP, else the engine `joypad setup` downloaded, else one that
// scripts/setup.sh built.
func Bin() string {
	if p := os.Getenv("JOYPAD_LLAMA_CPP"); p != "" {
		return filepath.Join(p, "build", "bin")
	}
	if dir, ok := active(); ok {
		return dir
	}
	return sourceBuild()
}

// Describe says which engine is in use, for --version and bug reports.
func Describe() string {
	if p := os.Getenv("JOYPAD_LLAMA_CPP"); p != "" {
		return "llama.cpp " + gitTag(p) + "built in " + p + " (JOYPAD_LLAMA_CPP)"
	}
	if dir, ok := active(); ok {
		var in Installed
		if b, err := os.ReadFile(filepath.Join(dir, "build.json")); err == nil && json.Unmarshal(b, &in) == nil {
			return fmt.Sprintf("llama.cpp %s for %s, in %s", in.Tag, in.Label, dir)
		}
		return "llama.cpp in " + dir
	}
	if exists(filepath.Join(sourceBuild(), exe("llama-server"))) {
		src := filepath.Dir(filepath.Dir(sourceBuild()))
		return "llama.cpp " + gitTag(src) + "built from source in " + src
	}
	return "llama.cpp is not installed; run: joypad setup"
}

func gitTag(dir string) string {
	out, err := exec.Command("git", "-C", dir, "describe", "--tags").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out)) + " "
}

// Choose picks the engine for this computer. want is "" for the best one, "cpu" or "gpu".
func Choose(want string) (Build, error) {
	key := runtime.GOOS + "-" + runtime.GOARCH
	pick := func(suffix, why string) (Build, bool) {
		b, ok := builds[key+"-"+suffix]
		if !ok {
			return Build{}, false
		}
		out := Build{build: b, Why: why}
		out.NeedRuntime = b.Runtime != nil && !hasCUDA(b.CUDA)
		return out, true
	}
	if runtime.GOOS == "darwin" {
		if b, ok := pick("metal", "uses the Apple GPU and the processor"); ok {
			return b, nil
		}
		return Build{}, errors.New("there is no ready-made engine for Intel Macs; build it with scripts/setup.sh")
	}
	if want == "cpu" {
		if b, ok := pick("cpu", "as you asked"); ok {
			return b, nil
		}
		return Build{}, fmt.Errorf("there is no ready-made engine for %s", key)
	}
	if name, cc, driver, ok := nvidia(); ok {
		if cc >= 7.5 && driver >= 580 {
			if b, ok := pick("cuda13", "for your "+name); ok {
				return b, nil
			}
		}
		if driver >= 528 {
			if b, ok := pick("cuda12", "for your "+name); ok {
				return b, nil
			}
		}
		if want == "gpu" {
			return Build{}, fmt.Errorf("your %s needs a newer NVIDIA driver (version 528 or later) for the GPU engine", name)
		}
		if b, ok := pick("cpu", "because the NVIDIA driver is too old for the GPU engine (528 or later is needed)"); ok {
			return b, nil
		}
	}
	if want == "gpu" {
		return Build{}, errors.New("no NVIDIA GPU was found; the GPU engine needs one, with its driver installed")
	}
	if b, ok := pick("cpu", "because no NVIDIA GPU was found"); ok {
		return b, nil
	}
	return Build{}, fmt.Errorf("there is no ready-made engine for %s; build it with scripts/setup.sh", key)
}

// NVIDIA reports whether the computer has an NVIDIA GPU with its driver working.
func NVIDIA() bool { _, _, _, ok := nvidia(); return ok }

// nvidia reports the first NVIDIA GPU's name, compute capability and driver version.
func nvidia() (name string, cc float64, driver int, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,compute_cap,driver_version", "--format=csv,noheader").Output()
	if err != nil {
		return "", 0, 0, false
	}
	f := strings.Split(strings.SplitN(strings.TrimSpace(string(b)), "\n", 2)[0], ", ")
	if len(f) < 3 {
		return "", 0, 0, false
	}
	cc, _ = strconv.ParseFloat(strings.TrimSpace(f[1]), 64)
	driver, _ = strconv.Atoi(strings.SplitN(strings.TrimSpace(f[2]), ".", 2)[0])
	return strings.TrimPrefix(strings.TrimSpace(f[0]), "NVIDIA "), cc, driver, true
}

// hasCUDA reports whether the system already has the CUDA libraries of this major version.
func hasCUDA(major int) bool {
	if major == 0 {
		return true
	}
	var names, dirs []string
	if runtime.GOOS == "windows" {
		names = []string{fmt.Sprintf("cudart64_%d.dll", major), fmt.Sprintf("cublas64_%d.dll", major)}
		dirs = filepath.SplitList(os.Getenv("PATH"))
		if p := os.Getenv("CUDA_PATH"); p != "" {
			dirs = append(dirs, filepath.Join(p, "bin"), filepath.Join(p, "bin", "x64"))
		}
	} else {
		names = []string{fmt.Sprintf("libcudart.so.%d", major), fmt.Sprintf("libcublas.so.%d", major)}
		dirs = append(filepath.SplitList(os.Getenv("LD_LIBRARY_PATH")),
			"/usr/local/cuda/lib64", "/opt/cuda/lib64", "/usr/lib/x86_64-linux-gnu", "/usr/lib/aarch64-linux-gnu", "/usr/lib64", "/usr/lib")
		if out, err := exec.Command("ldconfig", "-p").Output(); err == nil {
			found := 0
			for _, n := range names {
				if strings.Contains(string(out), n+" ") {
					found++
				}
			}
			if found == len(names) {
				return true
			}
		}
	}
	for _, n := range names {
		ok := false
		for _, d := range dirs {
			if d != "" && exists(filepath.Join(d, n)) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Install downloads, checks and unpacks b, then makes it the engine in use. Other
// downloaded engines are removed. progress gets a label and the bytes so far.
func Install(ctx context.Context, b Build, progress func(label string, done, total int64)) error {
	name := Tag + "-" + b.ID
	dir := filepath.Join(engineDir(), name)
	if !exists(filepath.Join(dir, exe("llama-server"))) {
		files := []fetch.File{b.Main}
		labels := []string{"engine"}
		if b.NeedRuntime {
			files = append(files, *b.Runtime)
			labels = append(labels, "CUDA libraries")
		}
		tmp := dir + ".part"
		os.RemoveAll(tmp)
		downloads := filepath.Join(config.CacheDir(), "downloads")
		for i, f := range files {
			dest := filepath.Join(downloads, f.Name())
			label := labels[i]
			if err := fetch.Get(ctx, f, dest, func(done, total int64) { progress("downloading the "+label, done, total) }); err != nil {
				return err
			}
			progress("unpacking the "+label, 0, 0)
			if err := fetch.Unpack(dest, tmp, nil); err != nil {
				return err
			}
		}
		if !exists(filepath.Join(tmp, exe("llama-server"))) {
			os.RemoveAll(tmp)
			return fmt.Errorf("the download has no %s; please report this", exe("llama-server"))
		}
		info, _ := json.MarshalIndent(Installed{Tag: Tag, ID: b.ID, Label: b.Label}, "", "  ")
		if err := os.WriteFile(filepath.Join(tmp, "build.json"), info, 0o644); err != nil {
			return err
		}
		os.RemoveAll(dir)
		if err := os.Rename(tmp, dir); err != nil {
			return err
		}
		for _, f := range files {
			os.Remove(filepath.Join(downloads, f.Name()))
		}
	}
	if err := config.WriteFileAtomic(activeFile(), []byte(name+"\n")); err != nil {
		return err
	}
	// Engines are hundreds of megabytes; keep only the one in use and the converter source.
	entries, _ := os.ReadDir(engineDir())
	for _, e := range entries {
		if e.IsDir() && e.Name() != name && !strings.HasPrefix(e.Name(), "source-") {
			os.RemoveAll(filepath.Join(engineDir(), e.Name()))
		}
	}
	return nil
}
