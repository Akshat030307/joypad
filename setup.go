package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/models"
)

// setup downloads the engine: joypad setup [--cpu | --gpu] [--yes].
func setup(args []string) error {
	want, yes := "", false
	for _, a := range args {
		switch a {
		case "--cpu":
			want = "cpu"
		case "--gpu":
			want = "gpu"
		case "--yes", "-y":
			yes = true
		default:
			return fmt.Errorf("unknown option %q; use --cpu, --gpu or --yes", a)
		}
	}
	return installEngine(want, yes, false)
}

// ready makes sure there is an engine, offering to download one the first time.
func ready() error {
	err := engine.Check()
	if !errors.Is(err, engine.ErrMissing) {
		return err
	}
	if err := installEngine("", false, true); err != nil {
		return err
	}
	return engine.Check()
}

// checkOnly is for commands other programs start, which must not stop to ask.
func checkOnly() error {
	if err := engine.Check(); errors.Is(err, engine.ErrMissing) {
		return errors.New("the llama.cpp engine is not installed yet; run: joypad setup")
	} else {
		return err
	}
}

func installEngine(want string, yes, first bool) error {
	b, err := engine.Choose(want)
	if err != nil {
		return err
	}
	if first {
		fmt.Println("Joypad runs models with llama.cpp, which it downloads once.")
		fmt.Println()
	}
	fmt.Printf("  llama.cpp %s for %s, %s\n", engine.Tag, b.Label, b.Why)
	size := models.Bytes(b.Size()) + " to download"
	if b.NeedRuntime {
		size += ", including NVIDIA's CUDA libraries, which this computer does not have"
	}
	fmt.Printf("  %s, into %s\n", size, tilde(filepath.Join(config.DataDir(), "engine")))
	if !yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("run `joypad setup --yes` to download it without being asked")
		}
		other := "`joypad setup --cpu` for the processor-only engine"
		if want == "cpu" {
			other = "`joypad setup --gpu` for the GPU engine"
		}
		fmt.Printf("\nDownload it now? Or run %s. [Y/n] ", other)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a == "n" || a == "no" {
			return errors.New("nothing was downloaded; run `joypad setup` when you are ready")
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var last time.Time
	lastLabel := ""
	err = engine.Install(ctx, b, func(label string, done, total int64) {
		if label != lastLabel && lastLabel != "" {
			fmt.Fprintln(os.Stderr)
		}
		if label == lastLabel && time.Since(last) < 200*time.Millisecond && done < total {
			return
		}
		lastLabel, last = label, time.Now()
		if total > 0 {
			fmt.Fprintf(os.Stderr, "\r  %s  %3.0f%% of %s ", label, 100*float64(done)/float64(total), models.Bytes(total))
		} else {
			fmt.Fprintf(os.Stderr, "\r  %s…", label)
		}
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("stopped; running `joypad setup` again continues the download")
		}
		return err
	}
	fmt.Println("Ready.")
	return nil
}

func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}
