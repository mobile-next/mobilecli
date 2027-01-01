package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

// IOSTransport is how mobilecli reaches a real iOS device.
type IOSTransport string

const (
	// IOSTransportUsbmux goes through usbmuxd (go-ios), over USB.
	IOSTransportUsbmux IOSTransport = "usbmux"
	// IOSTransportCoreDevice goes through Apple's CoreDevice tunnel, the one
	// `xcrun devicectl` uses. It reaches a device paired over Wi-Fi, which
	// usbmuxd does not list.
	IOSTransportCoreDevice IOSTransport = "coredevice"

	// iosTransportEnv=coredevice reaches every real iOS device over CoreDevice,
	// even one usbmuxd has on USB, and never calls usbmuxd.
	iosTransportEnv = "MOBILECLI_IOS_TRANSPORT"

	// Discovery and runner persistence both depend on Apple's host tools.
	coreDeviceSupported = runtime.GOOS == "darwin"

	// Resolving a sleeping tunnel happens before the runner startup timer.
	tunnelLookupTimeout = 30 * time.Second
)

func coreDeviceForced() bool {
	return os.Getenv(iosTransportEnv) == string(IOSTransportCoreDevice)
}

// coreDevice is a physical device as `devicectl list devices` reports it.
type coreDevice struct {
	UDID        string
	Name        string
	OSVersion   string
	ProductType string
	TunnelIP    string // empty while the tunnel is down
}

// coreDeviceLink is a device's CoreDevice connection: its tunnel address, read
// on demand and kept until a dial to it fails, and the runner we started.
type coreDeviceLink struct {
	// Cleanup cancels the link before waiting for the lifecycle lock.
	lifetime  context.Context
	release   context.CancelFunc
	lifecycle sync.Mutex // covers startup and shutdown through process exit
	tunnelIP  string
	runner    *exec.Cmd
	exited    <-chan error
}

// tunnelAddress returns the device's tunnel address. refresh re-reads it, which
// also brings a sleeping tunnel up; the address changes when the tunnel reconnects.
// The caller holds lifecycle.
func (l *coreDeviceLink) tunnelAddress(udid string, refresh bool) (string, error) {
	if l.tunnelIP != "" && !refresh {
		return l.tunnelIP, nil
	}
	ctx, cancel := context.WithTimeout(l.lifetime, tunnelLookupTimeout)
	defer cancel()
	result, err := runDevicectlContext(ctx, "device", "info", "details", "--device", udid)
	if err != nil {
		return "", err
	}
	ip, err := parseDevicectlTunnelIP(result)
	if err != nil {
		return "", fmt.Errorf("device %s: %w", udid, err)
	}
	l.tunnelIP = ip
	return ip, nil
}

// errUnsupportedOverCoreDevice names a feature that needs usbmuxd.
func errUnsupportedOverCoreDevice(feature, udid string) error {
	return fmt.Errorf("%s is not supported over the %s transport (device %s); it needs usbmuxd, which only reaches the device over USB", feature, IOSTransportCoreDevice, udid)
}

// runDevicectl runs `xcrun devicectl <args>` and returns its JSON result.
func runDevicectl(args ...string) (json.RawMessage, error) {
	return runDevicectlContext(context.Background(), args...)
}

func runDevicectlContext(ctx context.Context, args ...string) (json.RawMessage, error) {
	// devicectl's own flags go before a "--", which starts the app's arguments
	full := []string{"devicectl"}
	rest := []string{}
	if i := slices.Index(args, "--"); i >= 0 {
		args, rest = args[:i], args[i:]
	}
	full = append(append(append(full, args...), "--json-output", "-", "-q"), rest...)

	// Only the subprocess gets the launch environment and application arguments.
	var env string
	if i := slices.Index(args, "--environment-variables"); i >= 0 && i+1 < len(args) {
		env = args[i+1]
		args = slices.Clone(args)
		args[i+1] = "[redacted]"
	}
	command := "devicectl " + strings.Join(args, " ")
	utils.Verbose("[%s] xcrun %s", IOSTransportCoreDevice, command)
	cmd := exec.CommandContext(ctx, "xcrun", full...)
	if ctx.Done() != nil {
		// A subprocess may still hold xcrun's output pipes after cancellation.
		cmd.WaitDelay = time.Second
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", command, err)
	}
	result, err := parseDevicectlOutput(out)
	if failure, ok := err.(devicectlFailure); ok {
		err = devicectlFailure(redactDevicectlDetail(failure.Error(), env))
		if runErr != nil {
			err = fmt.Errorf("%w: %w", err, runErr)
		}
	} else if runErr != nil {
		err = runErr
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			err = fmt.Errorf("%w: %s", runErr, redactDevicectlDetail(detail, env))
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", command, err)
	}
	return result, nil
}

// devicectl can echo the original arguments or a single value in an error.
func redactDevicectlDetail(detail, env string) string {
	if env == "" {
		return detail
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(env), &values); err != nil {
		return "[redacted]"
	}
	patterns := []string{env}
	for _, value := range values {
		if value == "" {
			continue
		}
		patterns = append(patterns, value)
		// A diagnostic can quote the JSON spelling instead of the decoded value.
		quoted, _ := json.Marshal(value)
		if escaped := string(quoted[1 : len(quoted)-1]); escaped != value {
			patterns = append(patterns, escaped)
		}
	}
	// Match longer values first and never run substitutions on the mask itself.
	slices.SortFunc(patterns, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(patterns))
	for _, pattern := range patterns {
		pairs = append(pairs, pattern, "[redacted]")
	}
	return strings.NewReplacer(pairs...).Replace(detail)
}

// A device-specific failure is more informative than stderr or an exit code.
type devicectlFailure string

func (e devicectlFailure) Error() string { return string(e) }

// parseDevicectlOutput returns the result of a devicectl --json-output document,
// or devicectl's own error message when the command failed.
func parseDevicectlOutput(data []byte) (json.RawMessage, error) {
	var out struct {
		Info struct {
			Outcome string `json:"outcome"`
		} `json:"info"`
		Error *struct {
			UserInfo struct {
				Description struct {
					String string `json:"string"`
				} `json:"NSLocalizedDescription"`
			} `json:"userInfo"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid devicectl output: %w", err)
	}
	if out.Info.Outcome != "success" {
		if out.Error != nil && out.Error.UserInfo.Description.String != "" {
			return nil, devicectlFailure(out.Error.UserInfo.Description.String)
		}
		return nil, fmt.Errorf("devicectl outcome %q", out.Info.Outcome)
	}
	return out.Result, nil
}

type devicectlConnection struct {
	TransportType   string `json:"transportType"`
	TunnelState     string `json:"tunnelState"`
	TunnelIPAddress string `json:"tunnelIPAddress"`
}

// parseDevicectlDevices returns the physical devices of a `list devices` result
// that CoreDevice can reach; a device it only remembers has tunnelState "unavailable".
func parseDevicectlDevices(result json.RawMessage) ([]coreDevice, error) {
	var list struct {
		Devices []struct {
			HardwareProperties struct {
				UDID        string `json:"udid"`
				ProductType string `json:"productType"`
				Reality     string `json:"reality"`
			} `json:"hardwareProperties"`
			DeviceProperties struct {
				Name            string `json:"name"`
				OSVersionNumber string `json:"osVersionNumber"`
			} `json:"deviceProperties"`
			ConnectionProperties devicectlConnection `json:"connectionProperties"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, fmt.Errorf("invalid devicectl device list: %w", err)
	}

	var found []coreDevice
	for _, d := range list.Devices {
		if d.HardwareProperties.Reality != "physical" || d.HardwareProperties.UDID == "" {
			continue
		}
		if d.ConnectionProperties.TunnelState == "unavailable" {
			continue
		}
		found = append(found, coreDevice{
			UDID:        d.HardwareProperties.UDID,
			Name:        d.DeviceProperties.Name,
			OSVersion:   d.DeviceProperties.OSVersionNumber,
			ProductType: d.HardwareProperties.ProductType,
			TunnelIP:    d.ConnectionProperties.TunnelIPAddress,
		})
	}
	return found, nil
}

// parseDevicectlTunnelIP reads the tunnel address from a `device info details` result.
func parseDevicectlTunnelIP(result json.RawMessage) (string, error) {
	var details struct {
		ConnectionProperties devicectlConnection `json:"connectionProperties"`
	}
	if err := json.Unmarshal(result, &details); err != nil {
		return "", fmt.Errorf("invalid devicectl device details: %w", err)
	}
	ip := details.ConnectionProperties.TunnelIPAddress
	if ip == "" {
		return "", fmt.Errorf("no CoreDevice tunnel (tunnelState %q); is the device unlocked and on the same network?", details.ConnectionProperties.TunnelState)
	}
	return ip, nil
}

// listCoreDevices returns the physical devices CoreDevice can reach, or none
// where devicectl is missing.
func listCoreDevices() []coreDevice {
	if !coreDeviceSupported {
		return nil
	}
	result, err := runDevicectl("list", "devices")
	if err != nil {
		utils.Verbose("Warning: devicectl could not list devices: %v", err)
		return nil
	}
	found, err := parseDevicectlDevices(result)
	if err != nil {
		utils.Verbose("Warning: %v", err)
		return nil
	}
	return found
}

// coreDevicesToUse picks the devices to reach over CoreDevice: all of them when
// forced, else the ones usbmuxd does not have on USB.
func coreDevicesToUse(found []coreDevice, onUSB map[string]bool, forced bool) []coreDevice {
	var picked []coreDevice
	for _, d := range found {
		if forced || !onUSB[d.UDID] {
			picked = append(picked, d)
		}
	}
	return picked
}

type devicectlApp struct {
	BundleIdentifier string `json:"bundleIdentifier"`
	Name             string `json:"name"`
	Version          string `json:"version"`
	BundleVersion    string `json:"bundleVersion"`
	URL              string `json:"url"`
}

func parseDevicectlApps(result json.RawMessage) ([]devicectlApp, error) {
	var list struct {
		Apps []devicectlApp `json:"apps"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, fmt.Errorf("invalid devicectl app list: %w", err)
	}
	return list.Apps, nil
}

type devicectlProcess struct {
	Executable string `json:"executable"`
	PID        int    `json:"processIdentifier"`
}

func parseDevicectlProcesses(result json.RawMessage) ([]devicectlProcess, error) {
	var list struct {
		Processes []devicectlProcess `json:"runningProcesses"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, fmt.Errorf("invalid devicectl process list: %w", err)
	}
	return list.Processes, nil
}

// appProcessID finds the app's main process: its executable sits directly in
// the bundle (appURL), unlike its extensions under PlugIns/.
func appProcessID(appURL string, processes []devicectlProcess) (int, bool) {
	if appURL == "" {
		return 0, false
	}
	appURL = strings.TrimSuffix(appURL, "/") + "/"
	for _, p := range processes {
		rest, ok := strings.CutPrefix(p.Executable, appURL)
		if ok && rest != "" && !strings.Contains(rest, "/") {
			return p.PID, true
		}
	}
	return 0, false
}

func (d *IOSDevice) listCoreDeviceApps() ([]devicectlApp, error) {
	result, err := runDevicectl("device", "info", "apps", "--device", d.Udid, "--include-all-apps")
	if err != nil {
		return nil, err
	}
	return parseDevicectlApps(result)
}

func (d *IOSDevice) listAppsOverCoreDevice() ([]InstalledAppInfo, error) {
	apps, err := d.listCoreDeviceApps()
	if err != nil {
		return nil, err
	}
	installed := make([]InstalledAppInfo, 0, len(apps))
	for _, app := range apps {
		installed = append(installed, InstalledAppInfo{
			PackageName: app.BundleIdentifier,
			AppName:     app.Name,
			Version:     app.Version,
			VersionCode: app.BundleVersion,
		})
	}
	return installed, nil
}

func (d *IOSDevice) launchAppOverCoreDevice(bundleID string, opts LaunchOptions) error {
	args := []string{"device", "process", "launch", "--device", d.Udid}
	if len(opts.Env) > 0 {
		env, err := json.Marshal(opts.Env)
		if err != nil {
			return fmt.Errorf("encode environment: %w", err)
		}
		args = append(args, "--environment-variables", string(env))
	}
	args = append(args, bundleID)
	var appArgs []string
	if len(opts.Locales) > 0 {
		appArgs = append(appArgs, "-AppleLanguages", "("+strings.Join(opts.Locales, ", ")+")")
	}
	appArgs = append(appArgs, opts.Arguments...)
	if len(appArgs) > 0 {
		args = append(append(args, "--"), appArgs...)
	}
	if _, err := runDevicectl(args...); err != nil {
		return fmt.Errorf("launch app command failed: %w", err)
	}
	return nil
}

func (d *IOSDevice) terminateAppOverCoreDevice(bundleID string) error {
	apps, err := d.listCoreDeviceApps()
	if err != nil {
		return err
	}
	appURL := ""
	for _, app := range apps {
		if app.BundleIdentifier == bundleID {
			appURL = app.URL
			break
		}
	}
	if appURL == "" {
		return fmt.Errorf("%s not installed", bundleID)
	}

	result, err := runDevicectl("device", "info", "processes", "--device", d.Udid)
	if err != nil {
		return err
	}
	processes, err := parseDevicectlProcesses(result)
	if err != nil {
		return err
	}
	pid, ok := appProcessID(appURL, processes)
	if !ok {
		return fmt.Errorf("process of %s not found", bundleID)
	}
	if _, err := runDevicectl("device", "process", "terminate", "--device", d.Udid, "--pid", fmt.Sprint(pid)); err != nil {
		return fmt.Errorf("kill process failed: %w", err)
	}
	utils.Verbose("%s killed, Pid: %d", bundleID, pid)
	return nil
}

// installAppOverCoreDevice installs an .app, or the .app inside an .ipa:
// devicectl takes only an app bundle.
func (d *IOSDevice) installAppOverCoreDevice(path string) error {
	appPath := path
	if !strings.HasSuffix(strings.ToLower(strings.TrimSuffix(path, "/")), ".app") {
		dir, err := os.MkdirTemp("", "mobilecli-ipa-*")
		if err != nil {
			return fmt.Errorf("failed to create temp directory: %w", err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if appPath, err = extractIPAApp(path, dir); err != nil {
			return err
		}
	}
	if _, err := runDevicectl("device", "install", "app", "--device", d.Udid, appPath); err != nil {
		return fmt.Errorf("failed to install app: %w", err)
	}
	return nil
}

// extractIPAApp unpacks an .ipa into dir and returns its Payload/*.app. ditto
// keeps the executable bits that code signing needs.
func extractIPAApp(ipaPath, dir string) (string, error) {
	out, err := exec.CommandContext(context.Background(), "ditto", "-x", "-k", ipaPath, dir).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to unpack %s: %w: %s", ipaPath, err, strings.TrimSpace(string(out)))
	}
	apps, err := filepath.Glob(filepath.Join(dir, "Payload", "*.app"))
	if err != nil || len(apps) != 1 {
		return "", fmt.Errorf("expected one app bundle in %s, found %d", ipaPath, len(apps))
	}
	return apps[0], nil
}

func (d *IOSDevice) uninstallAppOverCoreDevice(bundleID string) error {
	if _, err := runDevicectl("device", "uninstall", "app", "--device", d.Udid, bundleID); err != nil {
		return fmt.Errorf("failed to uninstall app: %w", err)
	}
	return nil
}
