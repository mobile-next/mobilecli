package devices

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeXcrunForClear puts an xcrun on PATH that knows one app container, exits with killStatus for
// `launchctl kill`, and writes every call to the returned log.
func fakeXcrunForClear(t *testing.T, udid string, killStatus string) (container string, log string) {
	t.Helper()
	dir := t.TempDir()
	container = filepath.Join(dir, "CoreSimulator", "Devices", udid, "data", "Containers", "Data", "Application", "APP")
	if err := os.MkdirAll(filepath.Join(container, "Library"), 0o755); err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(dir, "calls.log")
	script := `#!/bin/sh
echo "$*" >> "$FAKE_XCRUN_LOG"
case "$*" in
  *get_app_container*) echo "$FAKE_XCRUN_CONTAINER" ;;
  *"launchctl kill"*) exit "$FAKE_XCRUN_KILL_STATUS" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "xcrun"), []byte(script), 0o755); err != nil { // #nosec G306 -- has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_XCRUN_LOG", log)
	t.Setenv("FAKE_XCRUN_CONTAINER", container)
	t.Setenv("FAKE_XCRUN_KILL_STATUS", killStatus)
	return container, log
}

func Test_SimulatorClearApp_SucceedsWhenCfprefsdIsNotRunning(t *testing.T) {
	container, log := fakeXcrunForClear(t, "UDID", "3")
	device := SimulatorDevice{Simulator: Simulator{UDID: "UDID"}}

	if err := device.ClearApp("com.example.app"); err != nil {
		t.Fatalf("no cfprefsd to kill means no cached preferences, got error: %v", err)
	}

	entries, err := os.ReadDir(container)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected an empty data container, found %d entries", len(entries))
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "privacy UDID reset all com.example.app") {
		t.Fatalf("expected the permissions to be reset, calls were:\n%s", calls)
	}
}

func Test_SimulatorClearApp_ReportsOtherCfprefsdFailures(t *testing.T) {
	fakeXcrunForClear(t, "UDID", "1")
	device := SimulatorDevice{Simulator: Simulator{UDID: "UDID"}}

	err := device.ClearApp("com.example.app")
	if err == nil || !strings.Contains(err.Error(), "failed to restart cfprefsd") {
		t.Fatalf("expected the cfprefsd failure to be reported, got: %v", err)
	}
}
