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
	errSimHelperUnsupported = errors.New("simhelper cannot control this app")
	errSimHelperRefused     = errors.New("macOS does not allow control of this app")
)

// animationsFromLLDB matches the result of areAnimationsEnabled, as in: (BOOL) $0 = NO
var animationsFromLLDB = regexp.MustCompile(`\(BOOL\) \$\d+ = (YES|NO)`)

// runSimHelper runs the embedded tool that calls functions inside a simulator app.
func runSimHelper(args ...string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("failed to locate the cache directory: %w", err)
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
		return "", err
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(context.Background(), toolPath, args...) //nolint:gosec // our own embedded tool
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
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
		return fmt.Errorf("%w: %s", errSimHelperRefused, message)
	default:
		return fmt.Errorf("simhelper: %w: %s", err, message)
	}
}

// shouldFallBackToLLDB reports whether lldb may do what simhelper could not. After any
// other failure the app may be changed already, so nothing is tried again.
func shouldFallBackToLLDB(err error) bool {
	return errors.Is(err, errSimHelperUnsupported) || errors.Is(err, errSimHelperRefused)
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
	_, err := runSimHelper("animations", strconv.Itoa(app.pid), state)
	if errors.Is(err, errSimHelperRefused) {
		utils.Verbose("animations of %s are not changed: %v", app.bundleID, err)
		return nil
	}
	if shouldFallBackToLLDB(err) {
		utils.Verbose("using lldb: %v", err)
		err = setAnimationsWithLLDB(app.pid, enabled)
	}
	if err != nil {
		return fmt.Errorf("failed to turn animations %s in %s: %w", state, app.bundleID, err)
	}
	return nil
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
	if err != nil {
		return fmt.Errorf("lldb: %w\noutput:\n%s", err, out)
	}
	applied, err := animationsFromLLDBOutput(string(out))
	if err != nil {
		return err
	}
	if applied != enabled {
		return errors.New("the app did not apply the setting")
	}
	return nil
}

func animationsFromLLDBOutput(out string) (bool, error) {
	match := animationsFromLLDB.FindStringSubmatch(out)
	if match == nil {
		return false, fmt.Errorf("could not read the setting back from lldb output:\n%s", out)
	}
	return match[1] == "YES", nil
}
