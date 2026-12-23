package main

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/Akshat030307/joypad/internal/engine"
)

// version is set by release builds: go build -ldflags "-X main.version=v0.1.0".
var version = ""

// appVersion falls back to what the Go toolchain recorded, which covers `go install …@v0.1.0`
// and builds from a git checkout.
func appVersion() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = ", with local changes"
			}
		}
	}
	if len(rev) > 12 {
		return "dev (" + rev[:12] + dirty + ")"
	}
	return "dev"
}

// printVersion prints what a bug report needs.
func printVersion() {
	fmt.Printf("joypad %s\n", appVersion())
	fmt.Printf("%s/%s, %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	fmt.Println(engine.Describe())
}
