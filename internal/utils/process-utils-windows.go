//go:build windows

package utils

import (
	"os"
	"os/exec"
)

// ConfigureDetachedProcAttr is a no-op on Windows since process groups
// work differently. Context cancellation handles process termination.
func ConfigureDetachedProcAttr(cmd *exec.Cmd) {
	// No-op on Windows
}

// ProcessExists reports whether a process with this pid is running.
func ProcessExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	// on Windows FindProcess opens a handle and fails when the pid is gone
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}
