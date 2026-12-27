package devices

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSimulatorSetAppearanceGoesThroughSimctl(t *testing.T) {
	_, log := fakeXcrunForClear(t, "UDID", "0")
	device := SimulatorDevice{Simulator: Simulator{UDID: "UDID"}}

	if err := device.SetAppearance("dark"); err != nil {
		t.Fatal(err)
	}

	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(calls)); got != "simctl ui UDID appearance dark" {
		t.Fatalf("unexpected xcrun calls:\n%s", got)
	}
}

func TestSimulatorSetAppearanceSaysHowToBootAShutDownSimulator(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("simulators exist only on macOS")
	}
	home := t.TempDir()
	simulator := filepath.Join(home, "Library", "Developer", "CoreSimulator", "Devices", "UDID")
	if err := os.MkdirAll(simulator, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<plist version="1.0"><dict><key>UDID</key><string>UDID</string><key>state</key><integer>1</integer></dict></plist>`
	if err := os.WriteFile(filepath.Join(simulator, "device.plist"), []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "xcrun"), []byte("#!/bin/sh\nexit 149\n"), 0o755); err != nil { // #nosec G306 -- has to be executable
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))

	err := SimulatorDevice{Simulator: Simulator{UDID: "UDID"}}.SetAppearance("dark")

	if err == nil || !strings.Contains(err.Error(), "mobilecli device boot --device UDID") {
		t.Fatalf("expected the error to say how to boot the simulator, got: %v", err)
	}
}

// Appearance is applied via adb on Android, via DeviceKit on iOS and via simctl
// on the simulator, and forwarded over RPC for remote devices. Callers rely on the
// AppearanceConfigurable type assertion, so pin down who satisfies it.
func TestAppearanceConfigurableImplementers(t *testing.T) {
	implementers := map[string]any{
		"AndroidDevice":   (*AndroidDevice)(nil),
		"IOSDevice":       (*IOSDevice)(nil),
		"SimulatorDevice": SimulatorDevice{},
		"RemoteDevice":    (*RemoteDevice)(nil),
	}

	for name, device := range implementers {
		if _, ok := device.(AppearanceConfigurable); !ok {
			t.Errorf("%s should implement AppearanceConfigurable", name)
		}
	}
}
