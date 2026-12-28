package devices

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEmulatorBootsHiddenByDefault(t *testing.T) {
	args := emulatorBootArgs("Pixel_9", BootOptions{})

	if !slices.Contains(args, "-qt-hide-window") {
		t.Fatalf("expected a hidden window by default, got %v", args)
	}
}

func TestEmulatorBootsWithWindowWhenHeaded(t *testing.T) {
	args := emulatorBootArgs("Pixel_9", BootOptions{Headed: true})

	if slices.Contains(args, "-qt-hide-window") {
		t.Fatalf("expected a visible window when headed, got %v", args)
	}
}

func TestEmulatorBootTargetsTheRequestedAvd(t *testing.T) {
	for _, opts := range []BootOptions{{}, {Headed: true}} {
		args := emulatorBootArgs("Pixel_9", opts)

		avdFlag := slices.Index(args, "-avd")
		if avdFlag == -1 || avdFlag+1 >= len(args) || args[avdFlag+1] != "Pixel_9" {
			t.Fatalf("expected -avd Pixel_9, got %v", args)
		}
	}
}

func TestEmulatorBootReportsEarlyExit(t *testing.T) {
	const helper = "MOBILECLI_TEST_EMULATOR_FAILURE"
	if os.Getenv(helper) == "1" {
		fmt.Println("INFO | unrelated startup output")
		fmt.Println("FATAL | Cannot find AVD system path")
		os.Exit(7)
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEmulatorBootReportsEarlyExit$")
	cmd.Env = append(os.Environ(), helper+"=1")
	device := &AndroidDevice{id: "MissingImage", state: StateOffline}
	err := device.bootEmulator(cmd, 5*time.Second)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("expected emulator exit status 7, got %v", err)
	}
	if strings.Contains(err.Error(), "unrelated") {
		t.Errorf("unexpected startup log in error: %v", err)
	}
	if runtime.GOOS == goosWindows {
		if !strings.Contains(err.Error(), "Cannot find AVD system path") {
			t.Errorf("missing fatal diagnostic: %v", err)
		}
	} else if cmd.Stdout != nil || cmd.Stderr != nil {
		t.Error("a detached emulator must not depend on the daemon's output pipes")
	}
	if device.state != StateOffline || device.transportID != "" {
		t.Errorf("failed boot changed device state to %v, transport %q", device.state, device.transportID)
	}
}

func TestEmulatorBootErrorWithoutFatalLine(t *testing.T) {
	cause := errors.New("exit status 1")
	err := emulatorBootError(cause, "INFO | emulator starting\n")
	if !errors.Is(err, cause) || strings.Contains(err.Error(), "INFO") {
		t.Errorf("expected just the launch failure, got %v", err)
	}
}

func TestEmulatorBootFailureInterruptsDiscovery(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("uses a shell script in place of adb")
	}
	sdk := t.TempDir()
	createFakeSdk(t, sdk, true)
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", sdk)
	// Exit the launcher only once the boot poll is blocked in adb devices.
	adb := "#!/bin/sh\ntouch \"$ANDROID_HOME/polling\"\nexec sleep 15\n"
	if err := os.WriteFile(adbIn(sdk), []byte(adb), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c",
		`while [ ! -f "$ANDROID_HOME/polling" ]; do sleep 0.1; done; exit 7`)
	start := time.Now()
	err := (&AndroidDevice{id: "Test"}).bootEmulator(cmd, 8*time.Second)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("expected the launcher error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("waited for blocked adb after launcher exit: %s", elapsed)
	}
}
