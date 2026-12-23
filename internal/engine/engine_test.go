package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

func TestDeviceFlags(t *testing.T) {
	args, env := device(config.CPU, "all")
	if strings.Join(args, " ") != "-ngl 0 -dev none" || len(env) != 1 || env[0] != "CUDA_VISIBLE_DEVICES=" {
		t.Error(args, env)
	}
	if args, env = device(config.GPU, "all"); strings.Join(args, " ") != "-ngl all" || env != nil {
		t.Error(args, env)
	}
}

func TestParseHolders(t *testing.T) {
	hs := parseHolders("12, 90, /usr/bin/a, b\n1614, 3906, /app/llama-server\n7, [N/A], x\n\n")
	if len(hs) != 3 || hs[0].Name != "llama-server" || hs[0].Used != 3906<<20 || hs[1].Name != "a, b" || hs[2].Used != 0 {
		t.Errorf("%+v", hs)
	}
}

func TestResultsKeepGPUAndCPUApart(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for _, r := range []Result{
		{Path: "m", GPULayers: 10, Layers: 10, GenTPS: 50, Perplexity: 9},
		{Path: "m", GPULayers: 0, Layers: 10, GenTPS: 5},
		{Path: "m", GPULayers: 5, Layers: 10, GenTPS: 20},
	} {
		if err := saveResult(r); err != nil {
			t.Fatal(err)
		}
	}
	rs := LoadResults()
	if len(rs) != 2 || rs[0].Place() != "CPU" || rs[1].Place() != "50% GPU" || rs[0].Perplexity != 9 || rs[1].Perplexity != 9 {
		t.Errorf("%+v", rs)
	}
}

// machine pretends to be a computer where the settings have known effects.
func machine(t Tuning) (Speed, error) {
	s := Speed{Reply: 20, Read: 400, GPULayers: 10, Layers: 20}
	if t.KV != "" {
		s.Reply, s.GPULayers = 24, 12
	}
	if t.UBatch == 1024 {
		s.Read = 100
	}
	switch t.Threads {
	case 0:
	case 2:
		s.Reply *= 1.2
	default:
		s.Reply *= 0.8
	}
	if t.Ctx > 0 {
		s.Reply, s.GPULayers = 40, 20
	}
	return s, nil
}

func TestTuneKeepsOnlyWhatHelps(t *testing.T) {
	if n := threadCounts(); len(n) == 0 || n[0] < 1 {
		t.Error("thread counts:", n)
	}
	ctx, m := context.Background(), &jobs.Manager{}
	var got Tuned
	var err error
	run := func(measure func(Tuning) (Speed, error)) {
		j := m.Start("t", func(_ context.Context, j *jobs.Job) error { got, err = tune(ctx, j, 8192, measure); return nil })
		for j.View().Status == jobs.Running {
			time.Sleep(time.Millisecond)
		}
	}
	run(machine)
	if err != nil || got.Use.KV != "q8_0" || got.Use.UBatch != 0 || len(got.Choices) != 3 || got.Choices[2].Tuning.Ctx != 2048 || got.Use.Ctx != 0 {
		t.Errorf("%+v %v", got, err)
	}
	// Nothing helps: noise must not count as a gain.
	n := 0
	run(func(Tuning) (Speed, error) {
		n++
		return Speed{Reply: 50 + float64(n%3)/2, Read: 1000, GPULayers: 20, Layers: 20}, nil
	})
	if err != nil || got.Use != (Tuning{}) || len(got.Choices) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	// Settings a model does not support are skipped.
	run(func(tn Tuning) (Speed, error) {
		if tn != (Tuning{}) {
			return Speed{}, errors.New("no")
		}
		return machine(tn)
	})
	if err != nil || got.Use != (Tuning{}) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestTunedIsPerDeviceAndFile(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	m := models.Model{Path: "/m", Size: 10}
	want := Tuning{Threads: 4}
	for range 2 {
		if err := SaveTuned(Tuned{Path: "/m", Size: 10, Device: config.Auto, Use: want}); err != nil {
			t.Fatal(err)
		}
	}
	if TuningFor(m, config.Auto) != want || TuningFor(m, config.CPU) != (Tuning{}) || len(tuned.all) != 1 {
		t.Error("wrong tuning")
	}
	m.Size = 11
	if TuningFor(m, config.Auto) != (Tuning{}) {
		t.Error("used the tuning of a file that was replaced")
	}
}
