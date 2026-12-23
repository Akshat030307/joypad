//go:build unix && !linux

package proc

import "syscall"

// Without a parent-death signal, children are stopped on quit but not if the app crashes.
func attrs() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
