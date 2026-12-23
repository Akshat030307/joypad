package fetch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// UV returns the uv program: one already installed, or a copy kept in dir, which is
// downloaded the first time. uv sets up the Python environments for converting and
// fine-tuning, and fetches Python itself when the computer has none.
func UV(ctx context.Context, dir string, progress Progress) (string, error) {
	if p, err := exec.LookPath("uv"); err == nil {
		return p, nil
	}
	name := "uv"
	if runtime.GOOS == "windows" {
		name = "uv.exe"
	}
	exe := filepath.Join(dir, name)
	if _, err := os.Stat(exe); err == nil {
		return exe, nil
	}
	f, ok := uvFiles[runtime.GOOS+"-"+runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("uv is needed to install Python packages; see https://docs.astral.sh/uv/")
	}
	archive := filepath.Join(dir, f.Name())
	if err := Get(ctx, f, archive, progress); err != nil {
		return "", err
	}
	defer os.Remove(archive)
	tmp := filepath.Join(dir, "uv.part")
	defer os.RemoveAll(tmp)
	if err := Unpack(archive, tmp, func(n string) bool { return n == name }); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(tmp, name), exe); err != nil {
		return "", fmt.Errorf("the uv download had no %s: %w", name, err)
	}
	return exe, nil
}

// VenvPython is the Python program of the virtual environment in dir.
func VenvPython(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "Scripts", "python.exe")
	}
	return filepath.Join(dir, "bin", "python")
}
