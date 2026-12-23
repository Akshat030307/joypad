// Package desktop reaches the desktop: notifications and the trash. Paths and texts are
// passed through the environment, never pasted into a script, so nothing in them runs.
package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// run starts a helper program with extra environment variables.
func run(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
