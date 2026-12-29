//go:build windows

package utils

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProcessExistsAfterExitWithOpenHandle(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid

	// Keep the process object alive after Wait releases cmd's handle.
	other, err := os.FindProcess(pid)
	waitErr := cmd.Wait()
	require.NoError(t, err)
	defer other.Release()
	require.NoError(t, waitErr)

	require.False(t, ProcessExists(pid))
}
