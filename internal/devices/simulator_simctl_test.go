package devices

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSimctlErrorSaysWhatSimctlPrinted(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'Invalid device: UDID' >&2\nexit 148\n"
	if err := os.WriteFile(filepath.Join(dir, "xcrun"), []byte(script), 0o755); err != nil { // #nosec G306 -- has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	device := &SimulatorDevice{Simulator: Simulator{UDID: "UDID"}}

	for name, run := range map[string]func() error{
		"clear location": device.ClearLocation,
		"reboot":         device.Reboot,
		"install":        func() error { return InstallApp("UDID", "some.app") },
	} {
		err := run()
		if err == nil || strings.Count(err.Error(), "Invalid device: UDID") != 1 {
			t.Errorf("%s: expected the error to give the output of simctl once, got: %v", name, err)
		}
	}

	_, err := runSimctl("shutdown", "UDID")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 148 {
		t.Errorf("expected the exit status to stay readable, got: %v", err)
	}
}
