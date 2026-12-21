//go:build windows

package utils

import (
	"os/exec"
	"syscall"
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
	// Another process can still hold a handle after exit, keeping the PID
	// valid. A terminated process is signaled even while that handle is open.
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	status, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && status == syscall.WAIT_TIMEOUT
}
