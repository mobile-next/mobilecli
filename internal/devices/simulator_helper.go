package devices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/mobile-next/mobilecli/internal/agentassets"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// exit codes of simhelper, see agents/ios/simhelper/simhelper.c
const (
	simHelperExitUnsupported = 3
	simHelperExitRefused     = 4
)

// with both of these, the app was not changed
var (
	errSimHelperUnsupported = errors.New("simhelper cannot be used")
	errAppControlRefused    = errors.New("macOS does not allow control of this app")
)

// lldbAttachRefused matches what lldb prints for an app that macOS protects, such as
// Settings. The first is without a terminal, as here.
var lldbAttachRefused = regexp.MustCompile(`cannot get permission to debug processes|Not allowed to attach to process`)

// animationsFromLLDB matches the result of areAnimationsEnabled, as in: (BOOL) $0 = NO
var animationsFromLLDB = regexp.MustCompile(`\(BOOL\) \$\d+ = (YES|NO)`)

// runSimHelper runs the embedded tool that calls functions inside a simulator app.
func runSimHelper(args ...string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("%w: no cache directory: %w", errSimHelperUnsupported, err)
	}
	return runSimHelperFrom(filepath.Join(cacheDir, "mobilecli"), agentassets.SimHelper, args...)
}

// runSimHelperFrom installs tool in dir, runs it, and returns what it printed. There is
// no timeout: the tool has its own, and killing it halfway would crash the app.
func runSimHelperFrom(dir string, tool []byte, args ...string) (string, error) {
	if len(tool) == 0 {
		return "", fmt.Errorf("%w: it is only available on macOS", errSimHelperUnsupported)
	}
	toolPath, err := installTool(dir, "simhelper", tool)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errSimHelperUnsupported, err)
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(context.Background(), toolPath, args...) //nolint:gosec // our own embedded tool
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("%w: failed to start: %w", errSimHelperUnsupported, err)
	}
	if err := cmd.Wait(); err != nil {
		return "", simHelperError(err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func simHelperError(err error, message string) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("failed to run simhelper: %w", err)
	}
	switch exit.ExitCode() {
	case simHelperExitUnsupported:
		return fmt.Errorf("%w: %s", errSimHelperUnsupported, message)
	case simHelperExitRefused:
		return fmt.Errorf("%w: %s", errAppControlRefused, message)
	default:
		return fmt.Errorf("simhelper: %w: %s", err, message)
	}
}

// shouldFallBackToLLDB reports whether lldb may do what simhelper could not. After any
// other failure the app may be changed already, so nothing is tried again.
func shouldFallBackToLLDB(err error) bool {
	return errors.Is(err, errSimHelperUnsupported) || errors.Is(err, errAppControlRefused)
}

// SetAnimationsEnabled turns the UIKit animations of the app in front on or off, until
// that app exits. It is skipped when no app is in front, or when it is one of Apple's
// own, which cannot be controlled.
func (s *SimulatorDevice) SetAnimationsEnabled(enabled bool) error {
	app := s.findFrontApp()
	if app == nil {
		utils.Verbose("no app is in front on %s, animations are not changed", s.UDID)
		return nil
	}

	state := "off"
	if enabled {
		state = "on"
	}
	err := setAppAnimations(app.pid, state)
	return animationsError(err, app.bundleID, state)
}

// animationsError skips Apple's own apps, which can never be controlled. For any other
// app a refusal is an error, or the user would think that the animations changed.
func animationsError(err error, bundleID, state string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errAppControlRefused) && strings.HasPrefix(bundleID, "com.apple.") {
		utils.Verbose("animations of %s are not changed: %v", bundleID, err)
		return nil
	}
	return fmt.Errorf("failed to turn animations %s in %s: %w", state, bundleID, err)
}

func setAppAnimations(pid int, state string) error {
	_, err := runSimHelper("animations", strconv.Itoa(pid), state)
	// lldb is refused the same apps, only slower
	if errors.Is(err, errSimHelperUnsupported) {
		utils.Verbose("using lldb: %v", err)
		return setAnimationsWithLLDB(pid, state == "on")
	}
	return err
}

func setAnimationsWithLLDB(pid int, enabled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), lldbTimeout)
	defer cancel()

	const uiView = `(Class)objc_getClass("UIView")`
	out, err := exec.CommandContext(ctx, "lldb", //nolint:gosec // the arguments are a pid and a bool
		"-p", strconv.Itoa(pid),
		"-o", fmt.Sprintf("expr -l objc -- (void)[%s setAnimationsEnabled:(BOOL)%t]", uiView, enabled),
		"-o", fmt.Sprintf("expr -l objc -- (BOOL)[%s areAnimationsEnabled]", uiView),
		"-o", "detach",
		"-o", "quit",
	).CombinedOutput()
	applied, readErr := animationsFromLLDBOutput(string(out))
	if errors.Is(readErr, errAppControlRefused) {
		return readErr
	}
	if err != nil {
		return fmt.Errorf("lldb: %w\noutput:\n%s", err, out)
	}
	if readErr != nil {
		return readErr
	}
	if applied != enabled {
		return errors.New("the app did not apply the setting")
	}
	return nil
}

func animationsFromLLDBOutput(out string) (bool, error) {
	match := animationsFromLLDB.FindStringSubmatch(out)
	if match == nil && lldbAttachRefused.MatchString(out) {
		return false, errAppControlRefused
	}
	if match == nil {
		return false, fmt.Errorf("could not read the setting back from lldb output:\n%s", out)
	}
	return match[1] == "YES", nil
}
