package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit/mjpeg"
	"github.com/mobile-next/mobilecli/internal/utils"
	"howett.net/plist"
)

// simctl device states
const (
	simStateBooted   = "Booted"
	simStateShutdown = "Shutdown"
)

const (
	LOW_DEVICEKIT_PORT  = 13001
	HIGH_DEVICEKIT_PORT = 13200
)

// AppInfo corresponds to the structure from plutil output
type AppInfo struct {
	CFBundleIdentifier  string `json:"CFBundleIdentifier"`
	CFBundleDisplayName string `json:"CFBundleDisplayName"`
	CFBundleVersion     string `json:"CFBundleVersion"`
	CFBundleExecutable  string `json:"CFBundleExecutable"`
	Path                string `json:"Path"`
}

// devicePlist represents the structure of device.plist
type devicePlist struct {
	UDID       string `plist:"UDID"`
	Name       string `plist:"name"`
	Runtime    string `plist:"runtime"`
	State      int    `plist:"state"`
	DeviceType string `plist:"deviceType"`
}

// Simulator represents an iOS simulator device
type Simulator struct {
	Name       string `json:"name"`
	UDID       string `json:"udid"`
	State      string `json:"state"`
	Runtime    string `json:"runtime"`
	DeviceType string `json:"deviceType"`
}

// SimulatorDevice wraps a Simulator to implement the AnyDevice interface
type SimulatorDevice struct {
	Simulator
	deviceKitClient *devicekit.DeviceKitClient
	// host pid of the DeviceKit agent deviceKitClient talks to, 0 if not known
	deviceKitPID int
	// shared by every avc capture of this simulator; a pointer, because many
	// methods take the device by value
	avc *simulatorAvc
}

func newSimulatorDevice(sim Simulator) *SimulatorDevice {
	return &SimulatorDevice{Simulator: sim, avc: &simulatorAvc{}}
}

// parseSimulatorVersion parses iOS version from simulator runtime string
// e.g., "com.apple.CoreSimulator.SimRuntime.iOS-18-6" -> "18.6"
func parseSimulatorVersion(runtime string) string {
	// Use regex to extract iOS version from runtime string
	re := regexp.MustCompile(`iOS-(\d+)-(\d+)`)
	matches := re.FindStringSubmatch(runtime)
	if len(matches) == 3 {
		return matches[1] + "." + matches[2]
	}

	// Fallback: return the original runtime string if parsing fails
	return runtime
}

func (s SimulatorDevice) ID() string         { return s.UDID }
func (s SimulatorDevice) Name() string       { return s.Simulator.Name }
func (s SimulatorDevice) Platform() string   { return PlatformIOS }
func (s SimulatorDevice) DeviceType() string { return DeviceTypeSimulator }
func (s SimulatorDevice) Version() string    { return parseSimulatorVersion(s.Runtime) }
func (s SimulatorDevice) State() string {
	if s.Simulator.State == simStateBooted {
		return StateOnline
	}
	return StateOffline
}

func (s SimulatorDevice) TakeScreenshot(opts ScreenshotOptions) ([]byte, error) {
	data, err := s.deviceKitClient.TakeScreenshot()
	if err != nil {
		return nil, err
	}
	return utils.ProcessScreenshot(data, opts.Format, opts.Quality, opts.Scale, opts.MaxSize, opts.Clip, opts.ScreenWidthPoints, opts.ScreenHeightPoints)
}

// Reboot shuts down and then boots the iOS simulator.
func (s SimulatorDevice) Reboot() error {
	utils.Verbose("Attempting to reboot simulator: %s (%s)", s.Name(), s.UDID)

	// Shutdown the simulator
	utils.Verbose("SimulatorDevice: Shutting down %s...", s.UDID)
	output, err := runSimctl("shutdown", s.UDID)
	if err != nil {
		// Don't stop if shutdown fails for a simulator that might already be off
		utils.Verbose("SimulatorDevice: Shutdown command for %s may have failed (could be already off): %v\nOutput: %s", s.UDID, err, string(output))
	} else {
		utils.Verbose("SimulatorDevice: Shutdown successful for %s.", s.UDID)
	}

	// Boot the simulator
	utils.Verbose("SimulatorDevice: Booting %s...", s.UDID)
	output, err = runSimctl("boot", s.UDID)
	if err != nil {
		return fmt.Errorf("SimulatorDevice: failed to boot simulator %s: %v\nOutput: %s", s.UDID, err, string(output))
	}
	utils.Verbose("SimulatorDevice: Boot command successful for %s.", s.UDID)
	return nil
}

// runSimctl executes xcrun simctl with the provided arguments
func runSimctl(args ...string) ([]byte, error) {
	return runSimctlWithEnv(nil, args...)
}

// runSimctlWithEnv runs simctl with extra environment variables added to the
// current environment.
func runSimctlWithEnv(env []string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"simctl"}, args...)
	cmd := exec.CommandContext(context.Background(), "xcrun", fullArgs...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("failed to execute xcrun simctl command: %w", err)
	}
	return output, nil
}

// getSimulators reads simulator information from the filesystem
func GetSimulators() ([]Simulator, error) {
	if runtime.GOOS != "darwin" {
		return []Simulator{}, nil
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get user home directory: %w", err)
	}

	devicesPath := filepath.Join(homeDir, "Library", "Developer", "CoreSimulator", "Devices")
	entries, err := os.ReadDir(devicesPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read devices directory: %w", err)
	}

	var simulators []Simulator

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		plistPath := filepath.Join(devicesPath, entry.Name(), "device.plist")
		data, err := os.ReadFile(plistPath)
		if err != nil {
			// skip devices without device.plist
			continue
		}

		var device devicePlist
		if _, err := plist.Unmarshal(data, &device); err != nil {
			// skip devices with invalid plist
			continue
		}

		// convert state integer to string
		// state 1 = Shutdown (offline)
		// state 3 = Booted (online)
		stateStr := simStateShutdown
		if device.State == 3 {
			stateStr = simStateBooted
		}

		simulator := Simulator{
			Name:       device.Name,
			UDID:       device.UDID,
			State:      stateStr,
			Runtime:    device.Runtime,
			DeviceType: device.DeviceType,
		}

		simulators = append(simulators, simulator)
	}

	return simulators, nil
}

// filterSimulatorsByDownloadsDirectory filters simulators that have been booted at least once
// by checking if the Downloads directory exists
func filterSimulatorsByDownloadsDirectory(simulators []Simulator) []Simulator {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil
	}

	var filteredDevices []Simulator
	for _, device := range simulators {
		downloadsPath := fmt.Sprintf("%s/Library/Developer/CoreSimulator/Devices/%s/data/Downloads", homeDir, device.UDID)
		if _, err := os.Stat(downloadsPath); err == nil {
			filteredDevices = append(filteredDevices, device)
		}
	}
	return filteredDevices
}

func (s SimulatorDevice) LaunchAppWithEnv(bundleID string, env map[string]string) error {
	return s.launchAppWithEnv(bundleID, env, "")
}

func (s SimulatorDevice) launchAppWithEnv(bundleID string, env map[string]string, stderrPath string) error {
	// Build simctl command
	fullArgs := []string{"simctl", "launch"}
	if stderrPath != "" {
		fullArgs = append(fullArgs, "--stderr="+stderrPath)
	}
	fullArgs = append(fullArgs, s.UDID, bundleID)
	cmd := exec.CommandContext(context.Background(), "xcrun", fullArgs...)

	// Set environment variables with SIMCTL_CHILD_ prefix for this command only
	cmd.Env = os.Environ()
	for key, value := range env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("SIMCTL_CHILD_%s=%s", key, value))
	}

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to launch app with env: %w", err)
	}

	return nil
}

func simulatorAgentDiagnosticPaths(homeDir string, udid string, launchID int64) (string, string) {
	filename := fmt.Sprintf("devicekit-agent-%d.stderr", launchID)
	simulatorPath := filepath.Join("/private/tmp", filename)
	hostPath := filepath.Join(homeDir, "Library", "Developer", "CoreSimulator", "Devices", udid, "data", "tmp", filename)
	return simulatorPath, hostPath
}

func removeSimulatorAgentDiagnostics(homeDir string, udid string, exceptPath string) {
	diagnosticsDirectory := filepath.Join(homeDir, "Library", "Developer", "CoreSimulator", "Devices", udid, "data", "tmp")
	entries, err := os.ReadDir(diagnosticsDirectory)
	if err != nil {
		if !os.IsNotExist(err) {
			utils.Verbose("Failed to read DeviceKit agent startup diagnostics: %v", err)
		}
		return
	}

	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "devicekit-agent-") || !strings.HasSuffix(entry.Name(), ".stderr") {
			continue
		}

		diagnosticPath := filepath.Join(diagnosticsDirectory, entry.Name())
		if diagnosticPath == exceptPath {
			continue
		}

		if err := os.Remove(diagnosticPath); err != nil && !os.IsNotExist(err) {
			utils.Verbose("Failed to remove DeviceKit agent startup diagnostics: %v", err)
		}
	}
}

func (s SimulatorDevice) LaunchApp(bundleID string, opts LaunchOptions) error {
	if opts.Activity != "" {
		return fmt.Errorf("--activity is not supported on iOS")
	}
	_, err := runSimctlWithEnv(simctlLaunchEnv(opts.Env), simctlLaunchArgs(s.UDID, bundleID, opts)...)
	return err
}

// simctlLaunchArgs builds the `simctl launch` command line. Everything after the
// bundle id is passed to the app as its arguments.
func simctlLaunchArgs(udid, bundleID string, opts LaunchOptions) []string {
	args := []string{"launch", udid, bundleID}
	if len(opts.Locales) > 0 {
		args = append(args, "-AppleLanguages", "("+strings.Join(opts.Locales, ", ")+")")
	}
	return append(args, opts.Arguments...)
}

// simctlLaunchEnv turns app environment variables into the SIMCTL_CHILD_ form
// that simctl launch passes to the launched app, sorted for stable output.
func simctlLaunchEnv(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	result := make([]string, 0, len(keys))
	for _, k := range keys {
		result = append(result, "SIMCTL_CHILD_"+k+"="+env[k])
	}
	return result
}

// TerminateApp stops a running app. `xcrun simctl terminate` exits with
// status 3 (ESRCH, "found nothing to terminate") both for an installed app
// that is not running and for a bundle that is not installed; report those
// the same way IOSDevice does so callers can tell the two apart.
func (s SimulatorDevice) TerminateApp(bundleID string) error {
	_, err := runSimctl("terminate", s.UDID, bundleID)
	if err != nil {
		if !isSimctlNothingToTerminate(err) {
			return err
		}
		installed, listErr := s.isAppInstalled(bundleID)
		if listErr != nil {
			return err
		}
		return terminateErrorForMissingProcess(bundleID, installed)
	}

	if strings.HasSuffix(bundleID, agentRunnerBundleID) {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			utils.Verbose("Failed to locate DeviceKit agent startup diagnostics: %v", err)
		} else {
			removeSimulatorAgentDiagnostics(homeDir, s.UDID, "")
		}
	}

	return nil
}

// isSimctlNothingToTerminate reports whether a runSimctl error is simctl's
// exit status 3, which it uses for "found nothing to terminate".
func isSimctlNothingToTerminate(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 3
}

// isLaunchctlNoProcessToSignal reports whether a runSimctl error is `launchctl
// kill`'s exit status 3, "No process to signal", which simctl spawn passes on.
func isLaunchctlNoProcessToSignal(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 3
}

// terminateErrorForMissingProcess mirrors IOSDevice.TerminateApp's errors for
// an app that has no running process.
func terminateErrorForMissingProcess(bundleID string, installed bool) error {
	if !installed {
		return fmt.Errorf("%s not installed", bundleID)
	}
	return fmt.Errorf("process of %s not found", bundleID)
}

func (s SimulatorDevice) isAppInstalled(bundleID string) (bool, error) {
	apps, err := s.ListApps(false)
	if err != nil {
		return false, err
	}
	for _, app := range apps {
		if app.PackageName == bundleID {
			return true, nil
		}
	}
	return false, nil
}

func InstallApp(udid string, appPath string) error {
	utils.Verbose("Installing app from %s to simulator %s", appPath, udid)
	output, err := runSimctl("install", udid, appPath)
	if err != nil {
		return fmt.Errorf("failed to install app from %s: %v\n%s", appPath, err, output)
	}

	utils.Verbose("Successfully installed app from %s", appPath)
	return nil
}

func UninstallApp(udid string, bundleID string) error {
	utils.Verbose("Uninstalling app %s from simulator %s", bundleID, udid)
	output, err := runSimctl("uninstall", udid, bundleID)
	if err != nil {
		return fmt.Errorf("failed to uninstall app %s: %v\n%s", bundleID, err, output)
	}

	utils.Verbose("Successfully uninstalled app %s", bundleID)
	return nil
}

func (s SimulatorDevice) ListInstalledApps() (map[string]any, error) {
	output, err := runSimctl("listapps", s.UDID)
	if err != nil {
		return nil, fmt.Errorf("failed to list installed apps: %v\n%s", err, output)
	}

	var apps map[string]any
	err = utils.ConvertPlistToJSON(output, &apps)
	if err != nil {
		return nil, err
	}

	return apps, nil
}

func (s SimulatorDevice) WaitUntilAppExists(bundleID string) error {
	startTime := time.Now()
	for {
		installedApps, err := s.ListInstalledApps()
		if err != nil {
			return fmt.Errorf("failed to list installed apps: %v", err)
		}

		_, ok := installedApps[bundleID]
		if ok {
			return nil
		}

		if time.Since(startTime) > 10*time.Second {
			return fmt.Errorf("app %s not found after 10 seconds", bundleID)
		}

		time.Sleep(100 * time.Millisecond)
	}
}

// findInstalledAgentBundleID returns the bundle id of the installed agent, or an
// empty string if it is not installed. The runner bundle id can carry a
// signing/team prefix, so it is matched on suffix rather than exact equality.
func (s SimulatorDevice) findInstalledAgentBundleID() (string, error) {
	installedApps, err := s.ListInstalledApps()
	if err != nil {
		return "", err
	}

	for bundleID := range installedApps {
		if strings.HasSuffix(bundleID, agentRunnerBundleID) {
			return bundleID, nil
		}
	}
	return "", nil
}

func (s *SimulatorDevice) getState() (string, error) {
	simulators, err := GetSimulators()
	if err != nil {
		return "", err
	}

	for _, sim := range simulators {
		if sim.UDID == s.UDID {
			return sim.State, nil
		}
	}

	return "", fmt.Errorf("simulator %s not found", s.UDID)
}

// Boot boots the iOS simulator
func (s *SimulatorDevice) Boot(opts BootOptions) error {
	state, err := s.getState()
	if err != nil {
		return fmt.Errorf("failed to get simulator state: %w", err)
	}

	if state == simStateBooted {
		return fmt.Errorf("simulator is already running")
	}

	if state == "Booting" {
		utils.Verbose("Simulator is already booting, waiting for boot to complete...")
	} else {
		utils.Verbose("Booting simulator %s...", s.UDID)
		output, err := runSimctl("boot", s.UDID)
		if err != nil {
			return fmt.Errorf("failed to boot simulator %s: %w\n%s", s.UDID, err, output)
		}

		utils.Verbose("Waiting for simulator to finish booting...")
	}

	output, err := runSimctl("bootstatus", s.UDID)
	if err != nil {
		return fmt.Errorf("failed to wait for boot status %s: %w\n%s", s.UDID, err, output)
	}

	utils.Verbose("Simulator booted successfully")
	s.Simulator.State = simStateBooted

	if opts.Headed {
		return s.showWindow()
	}

	return nil
}

// simulatorWindowCommand returns the "open" arguments that show the simulator's
// window, using the app that ships with the Xcode at developerDir. Xcode up to 26
// ships Simulator.app; Xcode 27 replaced it with Device Hub.
func simulatorWindowCommand(developerDir, udid string) ([]string, error) {
	simulatorApp := filepath.Join(developerDir, "Applications", "Simulator.app")
	if _, err := os.Stat(simulatorApp); err == nil {
		return []string{simulatorApp, "--args", "-CurrentDeviceUDID", udid}, nil
	}

	// Device Hub opens on its last selected device, so ask it for this device's window
	deviceHubApp := filepath.Join(filepath.Dir(developerDir), "Applications", "DeviceHub.app")
	if _, err := os.Stat(deviceHubApp); err == nil {
		return []string{"-a", deviceHubApp, "devices://device/open?id=" + udid}, nil
	}

	return nil, fmt.Errorf("neither Simulator.app nor DeviceHub.app found in the Xcode at %s", developerDir)
}

// showWindow opens the app that shows simulator windows: Simulator.app, or Device Hub
func (s *SimulatorDevice) showWindow() error {
	output, err := exec.CommandContext(context.Background(), "xcode-select", "-p").Output()
	if err != nil {
		return fmt.Errorf("simulator %s booted, but failed to locate Xcode to show its window: %w", s.UDID, err)
	}

	openArgs, err := simulatorWindowCommand(strings.TrimSpace(string(output)), s.UDID)
	if err != nil {
		return fmt.Errorf("simulator %s booted, but failed to show its window: %w", s.UDID, err)
	}

	output, err = exec.CommandContext(context.Background(), "open", openArgs...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("simulator %s booted, but failed to show its window: %w\n%s", s.UDID, err, output)
	}

	return nil
}

// Shutdown shuts down the iOS simulator
func (s *SimulatorDevice) Shutdown() error {
	state, err := s.getState()
	if err != nil {
		return fmt.Errorf("failed to get simulator state: %w", err)
	}

	if state == simStateShutdown {
		return fmt.Errorf("simulator is already offline")
	}

	utils.Verbose("Shutting down simulator %s...", s.UDID)
	output, err := runSimctl("shutdown", s.UDID)
	if err != nil {
		return fmt.Errorf("failed to shutdown simulator %s: %w\n%s", s.UDID, err, output)
	}

	utils.Verbose("Simulator shut down successfully")
	s.Simulator.State = simStateShutdown
	return nil
}

func (s *SimulatorDevice) StartAgent(config StartAgentConfig) error {
	// Every request comes through here. Finding the agent costs a scan of all
	// host processes with their environment (~100 ms, more than a UI dump), so
	// the agent found last time is used as long as it still runs and answers.
	if s.isKnownAgentServing() {
		return nil
	}

	if err := s.waitUntilBooted(config); err != nil {
		return err
	}

	isConnected, err := s.connectToRunningAgent()
	if err != nil || isConnected {
		return err
	}

	agentBundleID, err := s.findInstalledAgentBundleID()
	if err != nil {
		return err
	}

	if agentBundleID == "" {
		return fmt.Errorf("agent is not installed, use 'mobilecli agent install --device %s' to install it", s.UDID)
	}

	config.reportProgress("Starting Agent")
	return s.launchAgent(agentBundleID, config)
}

// waitUntilBooted checks simulator state - it must be booted before the agent can start.
func (s *SimulatorDevice) waitUntilBooted(config StartAgentConfig) error {
	state, err := s.getState()
	if err != nil {
		return fmt.Errorf("failed to get simulator state: %w", err)
	}

	switch state {
	case simStateBooted:
		// already booted, continue to the agent
	case simStateShutdown:
		// simulator is offline, user should boot it first
		return fmt.Errorf("simulator is offline, use 'mobilecli device boot --device %s' to start the simulator", s.UDID)
	case "Booting":
		// simulator is already booting, just wait for it to finish
		config.reportProgress("Waiting for Simulator to boot")

		utils.Verbose("Simulator is booting, waiting for boot to complete...")
		output, err := runSimctl("bootstatus", s.UDID)
		if err != nil {
			return fmt.Errorf("failed to wait for boot status: %w\n%s", err, output)
		}

		utils.Verbose("Simulator booted successfully")
		s.Simulator.State = simStateBooted
	case "ShuttingDown":
		return fmt.Errorf("simulator is shutting down, please try again")
	default:
		return fmt.Errorf("unexpected simulator state: %s", state)
	}

	return nil
}

// isKnownAgentServing reports whether the agent this device connected to
// before still runs and answers. The process check keeps a port that another
// simulator's agent took over from being mistaken for this one: the port is
// only free for someone else once this agent's process is gone.
func (s *SimulatorDevice) isKnownAgentServing() bool {
	if s.deviceKitClient == nil || s.deviceKitPID == 0 || !utils.ProcessExists(s.deviceKitPID) {
		return false
	}
	_, err := s.deviceKitClient.GetStatus()
	return err == nil
}

// connectToRunningAgent reports whether an agent left running by an earlier
// mobilecli (it keeps running on the simulator between runs) is now connected.
func (s *SimulatorDevice) connectToRunningAgent() (bool, error) {
	pid, currentPort, err := s.findDeviceKitAgent("DEVICEKIT_LISTEN_PORT")
	if err != nil {
		utils.Verbose("Failed to get existing agent port: %v", err)
		return false, nil
	}

	// reuse the existing client only if it points to the same port
	if s.deviceKitClient != nil && s.deviceKitClient.Port() == currentPort {
		if _, err := s.deviceKitClient.GetStatus(); err == nil {
			s.deviceKitPID = pid
			return true, nil
		}
	}

	utils.Verbose("DeviceKit agent is already running on port %d", currentPort)

	// create new client or update with new port
	s.deviceKitClient = devicekit.NewDeviceKitClient(fmt.Sprintf("localhost:%d", currentPort))
	if _, err := s.deviceKitClient.GetStatus(); err == nil {
		s.deviceKitPID = pid
		return true, nil
	}

	// TODO: it's running, but we failed to get status, we might as well kill the process and try again
	return false, fmt.Errorf("DeviceKit agent is running but not accessible on port %d", currentPort)
}

func (s *SimulatorDevice) launchAgent(agentBundleID string, config StartAgentConfig) error {
	// find available port
	usePort, err := utils.FindAvailablePortInRange(LOW_DEVICEKIT_PORT, HIGH_DEVICEKIT_PORT)
	if err != nil {
		return fmt.Errorf("failed to find available port: %w", err)
	}

	utils.Verbose("Starting agent with DEVICEKIT_LISTEN_PORT=%d", usePort)

	env := map[string]string{
		"DEVICEKIT_LISTEN_PORT": strconv.Itoa(usePort),
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("failed to locate simulator startup diagnostics: %w", err)
	}

	simulatorStderrPath, hostStderrPath := simulatorAgentDiagnosticPaths(homeDir, s.UDID, time.Now().UnixNano())

	// simctl can only launch the agent in front of the app that is there now
	frontApp := s.findFrontApp()

	err = s.launchAppWithEnv(agentBundleID, env, simulatorStderrPath)
	if err != nil {
		return err
	}
	removeSimulatorAgentDiagnostics(homeDir, s.UDID, hostStderrPath)

	// update the DeviceKit client to use the actual port
	s.deviceKitClient = devicekit.NewDeviceKitClient(fmt.Sprintf("localhost:%d", usePort))

	config.reportProgress("Waiting for agent to start")

	err = s.deviceKitClient.WaitForAgentWithDiagnostics(func() (string, error) {
		contents, err := os.ReadFile(hostStderrPath)
		if os.IsNotExist(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return string(contents), nil
	})
	if err != nil {
		if err := s.TerminateApp(agentBundleID); err != nil {
			utils.Verbose("failed to terminate agent: %v", err)
		}
		return err
	}

	s.restoreFrontApp(frontApp)
	return nil
}

func (s SimulatorDevice) PressButton(key string) error {
	return s.deviceKitClient.PressButton(key)
}

func (s SimulatorDevice) IsKeyboardVisible() (bool, error) {
	return s.deviceKitClient.IsKeyboardVisible()
}

func (s SimulatorDevice) SendKeys(text string) error {
	return s.deviceKitClient.SendKeys(text)
}

func (s SimulatorDevice) PressKeys(combos []KeyCombo) error {
	return s.deviceKitClient.PressKeys(toDeviceKitKeyCombos(combos))
}

// Fill presses the HID clear key, which empties the focused field in one event, then types
func (s SimulatorDevice) Fill(text string) error {
	if err := s.PressKeys([]KeyCombo{{Key: "clear"}}); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	return s.SendKeys(text)
}

func (s SimulatorDevice) Tap(x, y int) error {
	return s.deviceKitClient.Tap(x, y)
}

func (s SimulatorDevice) LongPress(x, y, duration int) error {
	return s.deviceKitClient.LongPress(x, y, duration)
}

// SetPickerValue turns the picker wheel at x,y to value
func (s SimulatorDevice) SetPickerValue(x, y int, value string) error {
	return s.deviceKitClient.SetPickerValue(x, y, value)
}

func (s SimulatorDevice) Swipe(x1, y1, x2, y2, duration int) error {
	return s.deviceKitClient.Swipe(x1, y1, x2, y2, duration)
}

func (s SimulatorDevice) GetClipboard() (string, error) {
	return s.deviceKitClient.GetClipboard()
}

func (s SimulatorDevice) SetClipboard(text string) error {
	return s.deviceKitClient.SetClipboard(text)
}

func (s SimulatorDevice) Gesture(actions []devicekit.TapAction) error {
	return s.deviceKitClient.Gesture(actions)
}

func (s *SimulatorDevice) OpenURL(url string) error {
	// #nosec G204 -- udid is controlled, no shell interpretation
	return exec.CommandContext(context.Background(), "xcrun", "simctl", "openurl", s.ID(), url).Run()
}

func (s *SimulatorDevice) ListApps(onlyLaunchable bool) ([]InstalledAppInfo, error) {
	output, err := runSimctl("listapps", s.ID())
	if err != nil {
		return nil, fmt.Errorf("failed to list apps: %w\n%s", err, output)
	}

	var appsMap map[string]AppInfo
	err = utils.ConvertPlistToJSON(output, &appsMap)
	if err != nil {
		return nil, err
	}

	var apps []InstalledAppInfo
	for _, app := range appsMap {
		version := app.CFBundleVersion
		if app.Path != "" {
			metadata, metadataErr := utils.ParseAppMetadata(app.Path)
			if metadataErr != nil {
				utils.Verbose("failed to read app metadata at %s, using build version %s: %v", app.Path, app.CFBundleVersion, metadataErr)
			} else if metadata.Version != "" {
				version = metadata.Version
			}
		}

		apps = append(apps, InstalledAppInfo{
			PackageName: app.CFBundleIdentifier,
			AppName:     app.CFBundleDisplayName,
			Version:     version,
			VersionCode: app.CFBundleVersion,
			Executable:  app.CFBundleExecutable,
		})
	}

	return apps, nil
}

func (s *SimulatorDevice) GetForegroundApp() (*ForegroundAppInfo, error) {
	return deviceKitForegroundApp(s.deviceKitClient, s.ListApps)
}

func (s *SimulatorDevice) Info() (*FullDeviceInfo, error) {
	windowSize, err := s.deviceKitClient.GetWindowSize()
	if err != nil {
		return nil, fmt.Errorf("failed to get window size from DeviceKit agent: %w", err)
	}

	return &FullDeviceInfo{
		DeviceInfo: DeviceInfo{
			ID:       s.UDID,
			Name:     s.Simulator.Name,
			Platform: PlatformIOS,
			Type:     DeviceTypeSimulator,
			Version:  parseSimulatorVersion(s.Runtime),
			State:    s.State(),
			Model:    s.Simulator.DeviceType,
		},
		ScreenSize: &ScreenSize{
			Width:  windowSize.ScreenSize.Width,
			Height: windowSize.ScreenSize.Height,
			Scale:  windowSize.Scale,
		},
	}, nil
}

func (s *SimulatorDevice) StartScreenCapture(config ScreenCaptureConfig) error {
	if config.Format == FormatAVC {
		return s.startSharedAvcCapture(config)
	}

	mjpegPort, err := s.getDeviceKitMjpegPort()
	if err != nil {
		return fmt.Errorf("failed to get MJPEG port: %w", err)
	}

	if config.OnProgress != nil {
		config.OnProgress("Starting video stream")
	}

	mjpegURL := buildMjpegURL(mjpegPort, config.FPS, config.Scale)
	mjpegClient := mjpeg.NewDeviceKitMjpegClient(mjpegURL)
	return mjpegClient.StartScreenCapture(config.Format, config.OnData)
}

// ScreenRecord records the simulator screen to a local MP4 file using xcrun simctl.
// blocks until Ctrl+C is pressed, stopChan is closed, or the time limit is reached.
// when stopChan is nil, behavior is unchanged (CLI usage).
func (s *SimulatorDevice) ScreenRecord(localOutput string, timeLimit int, stopChan <-chan struct{}) error {
	if stopChan == nil {
		stopChan = make(chan struct{})
	}

	args := []string{"simctl", "io", s.UDID, "recordVideo", "--codec=h264", "--force", localOutput}

	utils.Verbose("Running: xcrun %s", strings.Join(args, " "))
	cmd := exec.CommandContext(context.Background(), "xcrun", args...)

	// handle Ctrl+C: send SIGINT to the simctl process so it finalizes the video
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	if err := cmd.Start(); err != nil {
		signal.Stop(sigChan)
		return fmt.Errorf("failed to start simctl recordVideo: %w", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	// SIGINT lets simctl finalize the MP4; kill it if the signal can't be delivered
	interrupt := func() {
		if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
			utils.Verbose("failed to interrupt simctl recordVideo: %v", err)
			_ = cmd.Process.Kill()
		}
	}

	// if time limit is set, stop recording after the specified duration
	var timer *time.Timer
	if timeLimit > 0 {
		timer = time.AfterFunc(time.Duration(timeLimit)*time.Second, interrupt)
	}

	var stopErr error
	select {
	case <-sigChan:
		interrupt()
		stopErr = awaitRecordVideoExit(cmd, done)
	case <-stopChan:
		interrupt()
		stopErr = awaitRecordVideoExit(cmd, done)
	case <-done:
	}

	if timer != nil {
		timer.Stop()
	}

	signal.Stop(sigChan)
	close(sigChan)
	return stopErr
}

// awaitRecordVideoExit waits for the interrupted simctl recordVideo (cmd,
// whose Wait result arrives on done) to exit. A simctl that has not finalized
// the video within recordingStopTimeout is killed and reported as an error:
// the file it leaves behind is not a complete recording.
func awaitRecordVideoExit(cmd *exec.Cmd, done <-chan error) error {
	select {
	case <-done:
		return nil
	case <-time.After(recordingStopTimeout):
		utils.Info("simctl recordVideo did not stop within %s, killing it", recordingStopTimeout)
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("recording did not stop within %s and was killed", recordingStopTimeout)
	}
}

type ProcessInfo struct {
	PID     int
	Command string
}

// parsePsOutput parses the output of "ps -o pid,command" into ProcessInfo entries.
// ps right-aligns the PID column, so any PID narrower than the column width is
// emitted with leading padding (e.g. " 1637 /path/to/binary"). The padding has to
// be trimmed before the PID field is split off, otherwise those lines are silently
// dropped and only processes whose PID happens to fill the column are ever returned.
func parsePsOutput(output string) []ProcessInfo {
	lines := strings.Split(output, "\n")
	processes := make([]ProcessInfo, 0, len(lines))

	for _, line := range lines {
		// strip the right-alignment padding ps adds to the PID column
		line = strings.TrimLeft(line, " \t")
		if line == "" {
			continue
		}

		// find the first space to separate PID from the rest
		spaceIndex := strings.Index(line, " ")
		if spaceIndex == -1 {
			continue
		}

		// skips the "PID COMMAND" header, which does not parse as a number
		pid, err := strconv.Atoi(line[:spaceIndex])
		if err != nil {
			continue
		}

		// the rest of the line contains command and environment
		command := line[spaceIndex+1:]
		processes = append(processes, ProcessInfo{
			PID:     pid,
			Command: command,
		})
	}

	return processes
}

// listAllProcesses returns a list of all running processes with their PIDs and command info
func listAllProcesses() ([]ProcessInfo, error) {
	cmd := exec.CommandContext(context.Background(), "/bin/ps", "-o", "pid,command", "-E", "-ww", "-e")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to run ps command: %w", err)
	}

	return parsePsOutput(string(output)), nil
}

func findDeviceKitProcessForDevice(deviceUDID string) (int, string, error) {
	processes, err := listAllProcesses()
	if err != nil {
		return 0, "", err
	}

	devicePath := fmt.Sprintf("/Library/Developer/CoreSimulator/Devices/%s", deviceUDID)

	for _, proc := range processes {
		if strings.Contains(proc.Command, devicePath) && strings.Contains(proc.Command, "devicekit-iosUITests-Runner") {
			return proc.PID, proc.Command, nil
		}
	}

	return 0, "", fmt.Errorf("agent process not found for device %s", deviceUDID)
}

func extractEnvValue(output, envVar string) (string, error) {
	// Look for " ENVVAR=" pattern (space + envvar + equals)
	pattern := " " + envVar + "="
	pos := strings.Index(output, pattern)
	if pos == -1 {
		// Also check if it's at the beginning of the line
		pattern = envVar + "="
		if strings.HasPrefix(output, pattern) {
			pos = 0
		} else {
			return "", fmt.Errorf("%s not found in environment", envVar)
		}
	} else {
		pos++ // Skip the leading space
	}

	// Find the start of the value (after the =)
	valueStart := pos + len(envVar) + 1

	// Find the end of the value (next space)
	valueEnd := strings.Index(output[valueStart:], " ")
	if valueEnd == -1 {
		valueEnd = len(output)
	} else {
		valueEnd += valueStart
	}

	return output[valueStart:valueEnd], nil
}

func (s *SimulatorDevice) getDeviceKitEnvPort(envVar string) (int, error) {
	_, port, err := s.findDeviceKitAgent(envVar)
	return port, err
}

// findDeviceKitAgent returns the host pid of this simulator's DeviceKit agent
// and the port in its envVar.
func (s *SimulatorDevice) findDeviceKitAgent(envVar string) (int, int, error) {
	pid, processInfo, err := findDeviceKitProcessForDevice(s.UDID)
	if err != nil {
		utils.Verbose("Could not find DeviceKit agent process: %v", err)
		return 0, 0, err
	}

	utils.Verbose("Found DeviceKit agent process PID=%d", pid)

	portStr, err := extractEnvValue(processInfo, envVar)
	if err != nil {
		utils.Verbose("Could not extract %s from process info: %v", envVar, err)
		return 0, 0, err
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid %s value: %s", envVar, portStr)
	}

	utils.Verbose("Extracted %s=%d from DeviceKit agent process", envVar, port)
	return pid, port, nil
}

func (s SimulatorDevice) DumpSource(opts DumpOptions) ([]ScreenElement, error) {
	// Flutter apps render into an opaque native view, so the accessibility dump
	// misses typed/unlabeled/non-semantic widgets. When the foreground app is a
	// Flutter app with a live Dart VM service, read its render tree instead. Any
	// failure falls through to the accessibility dump.
	if elements, ok := s.tryDumpFlutterSource(); ok {
		return elements, nil
	}
	return s.deviceKitClient.GetSourceElements(devicekit.SourceOptions{StatusBar: opts.Full})
}

func (s SimulatorDevice) DumpSourceRaw(opts DumpOptions) (any, error) {
	return s.deviceKitClient.GetSourceRaw(devicekit.SourceOptions{StatusBar: opts.Full})
}

func (s *SimulatorDevice) getDeviceKitPort() (int, error) {
	return s.getDeviceKitEnvPort("DEVICEKIT_LISTEN_PORT")
}

func (s *SimulatorDevice) getDeviceKitMjpegPort() (int, error) {
	// mjpeg is served on the same port as the main agent at /mjpeg
	return s.getDeviceKitPort()
}

func (s SimulatorDevice) InstallApp(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat path: %v", err)
	}

	if info.IsDir() {
		return InstallApp(s.UDID, path)
	}

	if strings.HasSuffix(path, ".zip") {
		tmpDir, err := utils.Unzip(path)
		if err != nil {
			return fmt.Errorf("failed to unzip: %v", err)
		}

		defer func() { _ = os.RemoveAll(tmpDir) }()

		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			return fmt.Errorf("failed to read unzipped dir: %v", err)
		}

		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".app") {
				appPath := tmpDir + "/" + entry.Name()
				return InstallApp(s.UDID, appPath)
			}
		}

		return fmt.Errorf("no .app bundle found in zip file")
	}

	return InstallApp(s.UDID, path)
}

func (s SimulatorDevice) ClearApp(bundleID string) error {
	output, err := runSimctl("get_app_container", s.UDID, bundleID, "data")
	if err != nil {
		return fmt.Errorf("failed to get data container for %s: %w", bundleID, err)
	}

	containerPath := filepath.Clean(strings.TrimSpace(string(output)))
	if containerPath == "" {
		return fmt.Errorf("no data container found for %s", bundleID)
	}

	// sanity check before recursive deletion: path must be inside this simulator's app-data containers
	expectedSubpath := filepath.Join("CoreSimulator", "Devices", s.UDID, "data", "Containers", "Data", "Application") + string(os.PathSeparator)
	if !filepath.IsAbs(containerPath) || !strings.Contains(containerPath, expectedSubpath) {
		return fmt.Errorf("refusing to clear unexpected container path: %s", containerPath)
	}

	if err := s.TerminateApp(bundleID); err != nil {
		utils.Info("failed to terminate %s before clearing its data: %v", bundleID, err)
	}

	entries, err := os.ReadDir(containerPath)
	if err != nil {
		return fmt.Errorf("failed to read data container: %w", err)
	}

	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(containerPath, entry.Name())); err != nil {
			return fmt.Errorf("failed to remove %s: %w", entry.Name(), err)
		}
	}

	// cfprefsd caches the app's UserDefaults in memory, so deleting the plist alone isn't enough: the next
	// launch reads the old values back. restart it so the cache is dropped; launchd brings it back on demand.
	// so it may not be running yet after an earlier clear, and then there is no cache to drop.
	_, err = runSimctl("spawn", s.UDID, "launchctl", "kill", "SIGKILL", "user/foreground/com.apple.cfprefsd.xpc.daemon")
	if err != nil && !isLaunchctlNoProcessToSignal(err) {
		return fmt.Errorf("failed to restart cfprefsd to drop cached preferences of %s: %w", bundleID, err)
	}

	// permissions live outside the data container; reset them so the app prompts again, like `pm clear` on
	// android. notifications are not covered by simctl privacy and only reset on reinstall.
	if _, err := runSimctl("privacy", s.UDID, "reset", "all", bundleID); err != nil {
		return fmt.Errorf("failed to reset privacy permissions for %s: %w", bundleID, err)
	}

	return nil
}

func (s SimulatorDevice) UninstallApp(packageName string) (*InstalledAppInfo, error) {
	installedApps, err := s.ListInstalledApps()
	if err != nil {
		return nil, fmt.Errorf("failed to list installed apps: %v", err)
	}

	if _, exists := installedApps[packageName]; !exists {
		return nil, fmt.Errorf("package %s is not installed", packageName)
	}

	appInfo := &InstalledAppInfo{
		PackageName: packageName,
	}

	err = UninstallApp(s.UDID, packageName)
	if err != nil {
		return nil, err
	}

	return appInfo, nil
}

// GetOrientation gets the current device orientation
func (s SimulatorDevice) GetOrientation() (string, error) {
	return s.deviceKitClient.GetOrientation()
}

// SetOrientation sets the device orientation
func (s SimulatorDevice) SetOrientation(orientation string) error {
	return s.deviceKitClient.SetOrientation(orientation)
}

// SetHingeAngle folds or unfolds a foldable simulator (e.g. iPhone Duo)
func (s SimulatorDevice) SetHingeAngle(angle float64) error {
	return s.deviceKitClient.SetHingeAngle(angle)
}

// SetAppearance switches the simulator between light and dark mode
func (s SimulatorDevice) SetAppearance(appearance string) error {
	// not through the agent: on a simulator's first boot iOS often ignores its change
	_, err := runSimctl("ui", s.UDID, "appearance", appearance)
	if err != nil {
		if stateErr := s.waitUntilBooted(StartAgentConfig{}); stateErr != nil {
			return stateErr
		}
	}
	return err
}

// GetVoiceOver reports whether VoiceOver is running (iOS 27+)
func (s SimulatorDevice) GetVoiceOver() (bool, error) {
	return s.deviceKitClient.GetVoiceOver()
}

// SetVoiceOver turns VoiceOver on or off (iOS 27+)
func (s SimulatorDevice) SetVoiceOver(enabled bool) error {
	return s.deviceKitClient.SetVoiceOver(enabled)
}

// VoiceOverSpeech returns what VoiceOver speaks for the focused element
func (s SimulatorDevice) VoiceOverSpeech() (string, error) {
	return s.deviceKitClient.VoiceOverSpeech()
}

// MoveVoiceOver moves the VoiceOver cursor and returns what it speaks
func (s SimulatorDevice) MoveVoiceOver(direction string) (string, error) {
	return s.deviceKitClient.MoveVoiceOver(direction)
}

// iosSimulatorPlatform is the "platform" id crash report headers use for the iOS simulator
const iosSimulatorPlatform = 7

// crashReportHeader is the part of an .ips report's first-line JSON header we read
type crashReportHeader struct {
	Platform int `json:"platform"`
}

var diagnosticReportsDir = filepath.Join(os.Getenv("HOME"), "Library", "Logs", "DiagnosticReports")

// crashReportIsForSimulator reports whether an .ips diagnostic report at path was
// produced by the simulator with the given UDID. ~/Library/Logs/DiagnosticReports
// is shared with the host, so it also holds crashes of host processes (adb,
// CoreSimulatorBridge, chronod, …) that must not be reported as the device's.
// Simulator reports carry "platform": 7 in their first-line JSON header, and the
// body names the device as com.apple.CoreSimulator.SimDevice.<UDID>, which
// scopes the listing to this one simulator. ("is_simulated" in that header marks
// a simulated crash, such as an ExcUserFault, on any platform: not a simulator.)
func crashReportIsForSimulator(path, udid string) bool {
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}

	header := content
	if nl := bytes.IndexByte(content, '\n'); nl >= 0 {
		header = content[:nl]
	}
	var meta crashReportHeader
	if err := json.Unmarshal(header, &meta); err != nil {
		return false
	}
	if meta.Platform != iosSimulatorPlatform {
		return false
	}

	return bytes.Contains(content, []byte("SimDevice."+udid))
}

func (s SimulatorDevice) ListCrashReports() ([]CrashReport, error) {
	dir := diagnosticReportsDir
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read diagnostic reports: %w", err)
	}

	var filenames []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if crashReportIsForSimulator(filepath.Join(dir, e.Name()), s.UDID) {
			filenames = append(filenames, e.Name())
		}
	}

	return ParseCrashReports(filenames), nil
}

func (s SimulatorDevice) GetCrashReport(id string) ([]byte, error) {
	if strings.Contains(id, "/") || strings.Contains(id, "..") {
		return nil, fmt.Errorf("invalid crash id: %s", id)
	}

	return os.ReadFile(filepath.Join(diagnosticReportsDir, id))
}

// simctlLogEntry is the raw structure from xcrun simctl log stream --style json
type simctlLogEntry struct {
	Timestamp        string `json:"timestamp"`
	EventMessage     string `json:"eventMessage"`
	MessageType      string `json:"messageType"`
	Subsystem        string `json:"subsystem"`
	Category         string `json:"category"`
	ProcessImagePath string `json:"processImagePath"`
	ProcessID        int    `json:"processID"`
}

func (s *SimulatorDevice) StreamLogs(ctx context.Context, onLog func(LogEntry) bool) error {
	args := []string{"simctl", "spawn", s.UDID, "log", "stream", "--level", "info", "--style", "json"}
	utils.Verbose("Running: xcrun %s", strings.Join(args, " "))

	cmd := exec.CommandContext(ctx, "xcrun", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start log stream: %w", err)
	}

	// abort kills the stream; a failure after the caller cancelled is not an error
	abort := func(format string, cause any) error {
		_ = cmd.Process.Kill()
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf(format, cause, waitErr)
	}

	decoder := json.NewDecoder(stdout)

	// read opening '[' of the JSON array
	token, err := decoder.Token()
	if err != nil {
		return abort("failed to read opening token: %w (process exit: %v)", err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != '[' {
		return abort("expected '[', got %v (process exit: %v)", token)
	}

	// decode entries one at a time until the stream ends
	stoppedByCaller := false
	for decoder.More() {
		var raw simctlLogEntry
		if err := decoder.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return abort("failed to decode log entry: %w (process exit: %v)", err)
		}

		processName := processNameFromPath(raw.ProcessImagePath)

		if !onLog(LogEntry{
			Timestamp: raw.Timestamp,
			Message:   raw.EventMessage,
			Level:     raw.MessageType,
			Subsystem: raw.Subsystem,
			Category:  raw.Category,
			PID:       raw.ProcessID,
			Process:   processName,
		}) {
			_ = cmd.Process.Kill()
			stoppedByCaller = true
			break
		}
	}

	waitErr := cmd.Wait()
	if stoppedByCaller || ctx.Err() != nil {
		return nil
	}
	if waitErr != nil {
		return fmt.Errorf("log stream ended with error: %w", waitErr)
	}
	return nil
}
