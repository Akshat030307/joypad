//go:build unix

package proc

import (
	"os/exec"
	"syscall"
)

func stop(cmd *exec.Cmd, kill bool) {
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	_ = syscall.Kill(-cmd.Process.Pid, sig)
}

func afterStart(*exec.Cmd) {}
