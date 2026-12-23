package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/engine"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
	"github.com/Akshat030307/joypad/internal/train"
)

func finetune(args []string) error {
	var words []string
	data, passes, maxLen := "", 2, 1024
	for i := 0; i < len(args); i++ {
		value := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch a := args[i]; a {
		case "--data":
			data, err = value()
		case "--passes", "--max-len":
			var v string
			if v, err = value(); err == nil {
				n, e := strconv.Atoi(v)
				if e != nil || n < 1 || a == "--passes" && n > 10 || a == "--max-len" && (n < 64 || n > 32768) {
					return fmt.Errorf("%s %s is out of range", a, v)
				}
				if a == "--passes" {
					passes = n
				} else {
					maxLen = n
				}
			}
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown option %s", a)
			}
			words = append(words, a)
		}
		if err != nil {
			return err
		}
	}
	if len(words) == 0 || data == "" {
		return errors.New("for example: joypad finetune qwen3-1.7b --data examples.jsonl")
	}
	if err := ready(); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ms, err := scan()
	if err != nil {
		return err
	}
	convertible := engine.SupportedArchs()
	var found []models.Model
	for _, m := range models.Find(ms, strings.Join(words, " ")) {
		if ok, _ := train.Trainable(m, convertible); ok {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		return fmt.Errorf("%d models that can be trained match %q; see joypad list", len(found), strings.Join(words, " "))
	}
	d, err := train.Inspect(data)
	if err != nil {
		return err
	}
	p := train.NewPlan(found[0], d, passes, cfg.Device)
	p.MaxLen = maxLen
	fmt.Printf("Fine-tuning %s %s on %s (%s), %d passes. The result will be %s.\n", p.Base.Name, p.Base.Quant, data, d.Format, passes, p.Name)
	if !train.Ready() {
		fmt.Printf("First the training tools are installed into %s (about %s).\n", train.Dir(), models.Bytes(train.InstallSize))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	m := &jobs.Manager{}
	defer m.Shutdown()
	j := m.Start("finetune", func(ctx context.Context, j *jobs.Job) error {
		_, err := train.Run(ctx, j, p, func(context.Context) (func(), error) { return func() {}, nil })
		return err
	})
	shown := 0
	for {
		v := j.View()
		for _, l := range v.Log[min(shown, len(v.Log)):] {
			if isTerminal() {
				fmt.Fprint(os.Stderr, "\r\x1b[K")
			}
			fmt.Println(l)
		}
		shown = len(v.Log) // the log keeps its latest lines only, which is plenty here
		if v.Status != jobs.Running {
			if isTerminal() {
				fmt.Fprint(os.Stderr, "\r\x1b[K")
			}
			if v.Status == jobs.Cancelled {
				return errors.New("stopped; nothing was saved")
			} else if v.Err != "" {
				return errors.New(v.Err)
			}
			fmt.Println(v.Result)
			return nil
		}
		if isTerminal() && v.Step != "" {
			fmt.Fprint(os.Stderr, "\r\x1b[K"+ansi.Truncate(fmt.Sprintf("%3.0f%%  %s", max(0, v.Progress)*100, v.Step), 78, "…"))
		}
		select {
		case <-ctx.Done():
			m.Shutdown()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
