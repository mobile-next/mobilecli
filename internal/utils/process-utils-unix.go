//go:build unix

package utils

import (
	"errors"
	"os/exec"
	"syscall"
)

// ConfigureDetachedProcAttr configures the command to run in a separate process group
// on Unix systems, allowing for proper cleanup when the parent process is terminated.
func ConfigureDetachedProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
		Pgid:    0,
	}
}

// ProcessExists reports whether a process with this pid is running.
func ProcessExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	// signal 0 is not delivered, it only checks for the process
	err := syscall.Kill(pid, 0)
	// EPERM means the process exists but belongs to another user
	return err == nil || errors.Is(err, syscall.EPERM)
}
