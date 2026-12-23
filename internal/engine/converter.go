package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/fetch"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

// converterParts are what the converter needs from the llama.cpp source.
var converterParts = []string{"convert_hf_to_gguf.py", "conversion/", "gguf-py/", "requirements/", "LICENSE"}

// EnsureConverter makes sure Hugging Face models can be converted: the converter from the
// llama.cpp source, and a Python environment with what it imports. Both are set up once,
// the first time they are needed.
func EnsureConverter(ctx context.Context, j *jobs.Job) error {
	if err := ensureSource(ctx, j); err != nil {
		return err
	}
	if exists(python()) {
		return nil
	}
	venv := filepath.Join(config.DataDir(), "venv")
	j.Step("setting up the converter, once (about 1 GB)", -1)
	j.Logf("setting up the converter's Python environment in " + venv)
	uv, err := fetch.UV(ctx, filepath.Join(config.DataDir(), "bin"), func(done, total int64) {
		j.Step(fmt.Sprintf("downloading uv, %s of %s", models.Bytes(done), models.Bytes(total)), -1)
	})
	if err != nil {
		return err
	}
	req := filepath.Join(Root(), "requirements", "requirements-convert_hf_to_gguf.txt")
	steps := [][]string{
		{"venv", "-q", "--python", "3.12", venv},
		{"pip", "install", "-q", "--python", fetch.VenvPython(venv), "--index-strategy", "unsafe-best-match", "-r", req},
	}
	for _, s := range steps {
		if err := run(ctx, []string{"UV_HTTP_TIMEOUT=300"}, func(l string) { j.Logf(l) }, uv, s...); err != nil {
			os.RemoveAll(venv) // half an environment would look ready next time
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("setting up the converter failed: %w", err)
		}
	}
	return nil
}

// ensureSource downloads the converter's part of the llama.cpp source, if there is none.
func ensureSource(ctx context.Context, j *jobs.Job) error {
	if exists(filepath.Join(Root(), "convert_hf_to_gguf.py")) {
		return nil
	}
	dir := filepath.Join(engineDir(), "source-"+Tag)
	archive := filepath.Join(config.CacheDir(), "downloads", source.Name())
	j.Logf("downloading the converter from llama.cpp " + Tag)
	if err := fetch.Get(ctx, source, archive, func(done, total int64) {
		j.Step(fmt.Sprintf("downloading the converter, %s of %s", models.Bytes(done), models.Bytes(total)), -1)
	}); err != nil {
		return err
	}
	defer os.Remove(archive)
	tmp := dir + ".part"
	os.RemoveAll(tmp)
	err := fetch.Unpack(archive, tmp, func(name string) bool {
		for _, p := range converterParts {
			if name == strings.TrimSuffix(p, "/") || strings.HasPrefix(name, p) {
				return true
			}
		}
		return false
	})
	if err != nil {
		os.RemoveAll(tmp)
		return err
	}
	os.RemoveAll(dir)
	return os.Rename(tmp, dir)
}
