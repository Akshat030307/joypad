// Package proc starts child processes that cannot outlive the app.
package proc

import (
	"os/exec"
	"runtime"
	"time"
)

// Spawn starts cmd so that it can never outlive this process: it gets its own
// process group for clean cancellation and, on Linux, the kernel kills it if we crash.
// The returned channel yields the exit error once.
func Spawn(cmd *exec.Cmd) (<-chan error, error) {
	cmd.SysProcAttr = attrs()
	started, done := make(chan error, 1), make(chan error, 1)
	go func() {
		// Linux's parent-death signal fires when the creating *thread* exits, so keep it alive.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		if err == nil {
			afterStart(cmd)
		}
		started <- err
		if err == nil {
			done <- cmd.Wait()
		}
		close(done)
	}()
	return done, <-started
}

// Terminate asks a process group to stop, and kills it after a grace period.
func Terminate(cmd *exec.Cmd, done <-chan error) {
	if cmd.Process == nil {
		return
	}
	stop(cmd, false)
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		stop(cmd, true)
		<-done
	}
}

// KillGroup kills whatever is left of cmd's process group, such as background children.
func KillGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		stop(cmd, true)
	}
}
