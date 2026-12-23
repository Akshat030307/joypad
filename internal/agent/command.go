package agent

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Akshat030307/joypad/internal/proc"
)

var commandTimeout = 2 * time.Minute // shortened in tests

// capture keeps the first megabyte written to it.
type capture struct {
	mu sync.Mutex
	b  []byte
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.b = append(c.b, p[:min(len(p), max(0, 1<<20-len(c.b)))]...)
	return len(p), nil
}

// command runs a shell command. Anything it leaves in the background is stopped
// with it.
func (b *Box) command(ctx context.Context, command string, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out := &capture{}
	cmd := exec.Command(shellProgram, append(shellArgs, command)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = b.Dir, out, out
	cmd.WaitDelay = time.Second // do not wait for background children to close the output
	done, err := proc.Spawn(cmd)
	if err != nil {
		return "", err
	}
	note := ""
	select {
	case <-done:
		if code := cmd.ProcessState.ExitCode(); code != 0 {
			note = fmt.Sprintf("[exit code %d]", code)
		}
	case <-ctx.Done():
		proc.Terminate(cmd, done)
		note = "[stopped]"
		if ctx.Err() == context.DeadlineExceeded {
			note = fmt.Sprintf("[stopped after %s]", commandTimeout)
		}
	}
	proc.KillGroup(cmd)
	out.mu.Lock()
	s := strings.TrimRight(strings.ToValidUTF8(string(out.b), "?"), "\n")
	out.mu.Unlock()
	s = cut(Clean(s), limit)
	if s == "" && note == "" {
		return "(no output)", nil
	}
	return strings.TrimSpace(s + "\n" + note), nil
}
