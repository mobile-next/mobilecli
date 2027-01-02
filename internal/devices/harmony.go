package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/google/uuid"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	harmonyDiscoveryTimeout = 5 * time.Second
	harmonyVersionCacheTTL  = 30 * time.Second
	harmonyVersionUnknown   = "unknown"
	harmonyAttrTrue         = "true"
	harmonyAttrFalse        = "false"
	harmonyHdcShell         = "shell"
	harmonyUiTest           = "uitest"
	harmonyUiInput          = "uiInput"
	harmonySceneboardBundle = "com.ohos.sceneboard"
	harmonyRemoteTmpPrefix  = "/data/local/tmp/mobilecli-"
	harmonyExitMarker       = "__MOBILECLI_RC__:"
	harmonyParamSep         = "__MOBILECLI_PARAM_SEP__"
	harmonyHdcFailMarker    = "[Fail]"
)

type harmonyLaunchTarget struct {
	moduleName  string
	abilityName string
}

type harmonyVersionCacheEntry struct {
	version   string
	expiresAt time.Time
}

// HarmonyDevice implements ControllableDevice for HarmonyOS NEXT / OpenHarmony
// devices using the HarmonyOS Device Connector (hdc) and built-in system tools
// (uitest, aa, bm, hidumper, hilog).
type HarmonyDevice struct {
	id         string
	name       string
	version    string
	state      string
	model      string
	deviceType string

	abilityCache sync.Map // bundleName -> harmonyLaunchTarget
	versionCache sync.Map // bundleName -> harmonyVersionCacheEntry

	// nowFunc allows unit tests to control clock progression for TTL caches.
	nowFunc func() time.Time

	// hdcRunner allows unit tests to intercept hdc invocations without a device.
	hdcRunner func(ctx context.Context, args ...string) ([]byte, error)
}

func (d *HarmonyDevice) ID() string         { return d.id }
func (d *HarmonyDevice) Name() string       { return d.name }
func (d *HarmonyDevice) Version() string    { return d.version }
func (d *HarmonyDevice) Platform() string   { return PlatformHarmonyOS }
func (d *HarmonyDevice) DeviceType() string { return d.deviceType }
func (d *HarmonyDevice) State() string      { return d.state }

// harmonySdkCandidates returns candidate HarmonyOS / OpenHarmony SDK roots.
func harmonySdkCandidates() []string {
	var candidates []string
	for _, env := range []string{"OHOS_SDK_HOME", "DEVECO_SDK_HOME"} {
		if p := os.Getenv(env); p != "" {
			candidates = append(candidates, p)
		}
	}

	homeDir := os.Getenv("HOME")
	switch runtime.GOOS {
	case "darwin":
		if homeDir != "" {
			candidates = append(candidates, filepath.Join(homeDir, "Library", "OpenHarmony", "Sdk"))
		}
		candidates = append(candidates, "/Applications/DevEco-Studio.app/Contents/sdk/default/openharmony")
	case goosWindows:
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "OpenHarmony", "Sdk"))
		}
		if userProfile := os.Getenv("USERPROFILE"); userProfile != "" {
			candidates = append(candidates, filepath.Join(userProfile, "AppData", "Local", "OpenHarmony", "Sdk"))
		}
	default:
		if homeDir != "" {
			candidates = append(candidates, filepath.Join(homeDir, "OpenHarmony", "Sdk"))
		}
	}

	return candidates
}

// compareSDKVersions compares two dot-separated SDK directory names numerically
// (e.g. "26.0.0" > "9.0.0"), falling back to lexicographic order for non-numeric segments.
func compareSDKVersions(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		na, errA := strconv.Atoi(sa)
		nb, errB := strconv.Atoi(sb)
		switch {
		case errA == nil && errB == nil:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case sa != sb:
			return strings.Compare(sa, sb)
		}
	}
	return 0
}

// findHdcInSDK looks for toolchains/hdc directly under sdkRoot or inside the
// highest versioned subdirectory (e.g. <sdkRoot>/26.0.0/toolchains/hdc).
func findHdcInSDK(sdkRoot string) string {
	tool := "hdc"
	if runtime.GOOS == goosWindows {
		tool = "hdc.exe"
	}

	direct := filepath.Join(sdkRoot, "toolchains", tool)
	if _, err := exec.LookPath(direct); err == nil {
		return direct
	}

	entries, err := os.ReadDir(sdkRoot)
	if err != nil {
		return ""
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return compareSDKVersions(b, a)
	})

	for _, name := range names {
		candidate := filepath.Join(sdkRoot, name, "toolchains", tool)
		if _, err := exec.LookPath(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func getHdcPath() string {
	if p := os.Getenv("HDC_PATH"); p != "" {
		return p
	}
	if p, err := exec.LookPath("hdc"); err == nil {
		return p
	}
	for _, sdk := range harmonySdkCandidates() {
		if p := findHdcInSDK(sdk); p != "" {
			return p
		}
	}
	return "hdc"
}

func (d *HarmonyDevice) runHdcCommandContext(ctx context.Context, args ...string) ([]byte, error) {
	if d.hdcRunner != nil {
		return d.hdcRunner(ctx, args...)
	}
	cmdArgs := append([]string{"-t", d.id}, args...)
	cmd := exec.CommandContext(ctx, getHdcPath(), cmdArgs...)
	return cmd.CombinedOutput()
}

func (d *HarmonyDevice) runHdcCommand(args ...string) ([]byte, error) {
	return d.runHdcCommandContext(context.Background(), args...)
}

// hdcShellArgs builds the hdc arguments to run argv safely as one shell command.
func hdcShellArgs(argv ...string) []string {
	return []string{harmonyHdcShell, shellescape.QuoteCommand(argv)}
}

func (d *HarmonyDevice) runHdcShell(argv ...string) ([]byte, error) {
	return d.runHdcCommand(hdcShellArgs(argv...)...)
}

// parseCheckedShellOutput strips the trailing exit-code marker emitted by
// runHdcShellChecked and returns the command output along with the remote exit
// code. Missing or malformed markers return an error because hdc can exit 0 on
// transport failures (e.g. "[Fail]Device not founded or connected.").
func parseCheckedShellOutput(raw []byte) ([]byte, int, error) {
	idx := bytes.LastIndex(raw, []byte(harmonyExitMarker))
	if idx == -1 {
		return raw, -1, fmt.Errorf("missing remote exit marker in hdc output: %s", strings.TrimSpace(string(raw)))
	}
	codeText := strings.TrimSpace(string(raw[idx+len(harmonyExitMarker):]))
	code, err := strconv.Atoi(codeText)
	if err != nil {
		return raw, -1, fmt.Errorf("malformed remote exit marker %q: %w", codeText, err)
	}
	out := bytes.TrimSuffix(raw[:idx], []byte("\r\n"))
	out = bytes.TrimSuffix(out, []byte("\n"))
	return out, code, nil
}

// runHdcShellChecked runs argv on the device and recovers the real remote exit
// code. `hdc shell` always exits 0 on the host even when the remote command
// fails, so commands whose exit status matters must use this helper.
func (d *HarmonyDevice) runHdcShellChecked(argv ...string) ([]byte, int, error) {
	return d.runHdcRawShellChecked(shellescape.QuoteCommand(argv))
}

func (d *HarmonyDevice) runHdcRawShellChecked(cmd string) ([]byte, int, error) {
	wrapped := fmt.Sprintf("%s; printf '\\n%s%%d\\n' $?", cmd, harmonyExitMarker)
	raw, err := d.runHdcCommand(harmonyHdcShell, wrapped)
	out, code, parseErr := parseCheckedShellOutput(raw)
	if err != nil {
		return out, code, err
	}
	if parseErr != nil {
		return out, code, parseErr
	}
	return out, code, nil
}

// parseHdcTargetsOutput parses `hdc list targets` output into device serial IDs.
func parseHdcTargetsOutput(output string) []string {
	var targets []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "[Empty]" || strings.HasPrefix(line, "[") {
			continue
		}
		targets = append(targets, line)
	}
	return targets
}

type harmonyDeviceParams struct {
	model           string
	name            string
	softwareVersion string
	fullName        string
}

func cleanHarmonyParam(raw string) string {
	val := strings.TrimSpace(raw)
	if strings.Contains(val, "Get parameter") && strings.Contains(val, "fail!") {
		return ""
	}
	return val
}

func parseHarmonyDeviceParams(output string) harmonyDeviceParams {
	parts := strings.Split(output, harmonyParamSep)
	var p harmonyDeviceParams
	if len(parts) > 0 {
		p.model = cleanHarmonyParam(parts[0])
	}
	if len(parts) > 1 {
		p.name = cleanHarmonyParam(parts[1])
	}
	if len(parts) > 2 {
		p.softwareVersion = cleanHarmonyParam(parts[2])
	}
	if len(parts) > 3 {
		p.fullName = cleanHarmonyParam(parts[3])
	}
	return p
}

// getHarmonyDeviceParams queries all discovery properties in one hdc round-trip.
func getHarmonyDeviceParams(hdcPath, deviceID string) harmonyDeviceParams {
	ctx, cancel := context.WithTimeout(context.Background(), harmonyDiscoveryTimeout)
	defer cancel()

	shellCmd := fmt.Sprintf(
		"param get const.product.model; printf '\\n%s\\n'; param get const.product.name; printf '\\n%s\\n'; param get const.product.software.version; printf '\\n%s\\n'; param get const.ohos.fullname",
		harmonyParamSep, harmonyParamSep, harmonyParamSep,
	)
	cmd := exec.CommandContext(ctx, hdcPath, "-t", deviceID, harmonyHdcShell, shellCmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return harmonyDeviceParams{}
	}
	return parseHarmonyDeviceParams(string(out))
}

var harmonyVersionRe = regexp.MustCompile(`\b(\d+\.\d+(?:\.\d+){1,2})\b`)

// parseHarmonyVersion extracts a clean OS version string from software version
// or OpenHarmony fullname parameters (e.g. "DEV-AL00 6.0.0.100(SP1...)" -> "6.0.0.100").
func parseHarmonyVersion(softwareVersion, fullName string) string {
	for _, candidate := range []string{softwareVersion, fullName} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if m := harmonyVersionRe.FindStringSubmatch(candidate); len(m) == 2 {
			return m[1]
		}
		return candidate
	}
	return harmonyVersionUnknown
}

func detectHarmonyDeviceType(targetID, model, name string) string {
	lowerID := strings.ToLower(targetID)
	lowerModel := strings.ToLower(model)
	lowerName := strings.ToLower(name)
	if strings.HasPrefix(lowerID, "127.0.0.1:") ||
		strings.HasPrefix(lowerID, "localhost:") ||
		strings.Contains(lowerModel, "emulator") ||
		strings.Contains(lowerName, "emulator") {
		return DeviceTypeEmulator
	}
	return DeviceTypeReal
}

func discoverHarmonyDevices() []ControllableDevice {
	devices, err := GetHarmonyDevices()
	if err != nil {
		utils.Verbose("Warning: Failed to get HarmonyOS devices: %v", err)
		return nil
	}
	return devices
}

// GetHarmonyDevices lists connected HarmonyOS / OpenHarmony devices via hdc.
// If hdc is not installed on the host, it returns an empty slice without error.
func GetHarmonyDevices() ([]ControllableDevice, error) {
	hdcPath := getHdcPath()
	if _, err := exec.LookPath(hdcPath); err != nil {
		utils.Verbose("hdc not found in PATH or HarmonyOS SDK; skipping HarmonyOS discovery")
		return []ControllableDevice{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), harmonyDiscoveryTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, hdcPath, "list", "targets")
	output, err := cmd.CombinedOutput()
	if err != nil {
		utils.Verbose("Failed running 'hdc list targets': %v", err)
		return []ControllableDevice{}, nil
	}

	targets := parseHdcTargetsOutput(string(output))
	result := make([]ControllableDevice, 0, len(targets))
	for _, id := range targets {
		params := getHarmonyDeviceParams(hdcPath, id)
		name := params.name
		if name == "" {
			name = params.model
		}
		if name == "" {
			name = id
		}
		result = append(result, &HarmonyDevice{
			id:         id,
			name:       name,
			version:    parseHarmonyVersion(params.softwareVersion, params.fullName),
			state:      StateOnline,
			model:      params.model,
			deviceType: detectHarmonyDeviceType(id, params.model, name),
		})
	}
	return result, nil
}

func (d *HarmonyDevice) StartAgent(_ StartAgentConfig) error {
	if d.state == StateOffline {
		return fmt.Errorf("HarmonyOS device %s is offline", d.id)
	}
	return nil
}

func (d *HarmonyDevice) Reboot() error {
	out, err := d.runHdcCommand("target", "boot")
	if err != nil || strings.Contains(string(out), harmonyHdcFailMarker) {
		return fmt.Errorf("failed to reboot HarmonyOS device %s: %s", d.id, strings.TrimSpace(string(out)))
	}
	return nil
}

func (d *HarmonyDevice) Boot(_ BootOptions) error {
	return fmt.Errorf("booting HarmonyOS emulators from mobilecli is not supported; start the emulator from DevEco Studio")
}

func (d *HarmonyDevice) Shutdown() error {
	return fmt.Errorf("shutting down HarmonyOS devices from mobilecli is not supported")
}

func (d *HarmonyDevice) StartScreenCapture(_ ScreenCaptureConfig) error {
	return fmt.Errorf("live screen streaming is not yet supported on HarmonyOS devices")
}

var (
	dmsWidthRe       = regexp.MustCompile(`(?m)^\s*Width:\s*(\d+)`)
	dmsHeightRe      = regexp.MustCompile(`(?m)^\s*Height:\s*(\d+)`)
	dmsDensityRe     = regexp.MustCompile(`(?m)^\s*(?:Density|VirtualPixelRatio):\s*([0-9.]+)`)
	dmsRotationRe    = regexp.MustCompile(`(?m)^\s*(?:ScreenRotation|Rotation):\s*(\d+)`)
	renderScreenRe   = regexp.MustCompile(`render resolution=(\d+)x(\d+)`)
	physicalScreenRe = regexp.MustCompile(`physical resolution=(\d+)x(\d+)`)
)

type harmonyScreenMetrics struct {
	width       int
	height      int
	scale       int
	rotation    int
	hasRotation bool
}

func parseHarmonyDMSOutput(output string) (harmonyScreenMetrics, bool) {
	wMatch := dmsWidthRe.FindStringSubmatch(output)
	hMatch := dmsHeightRe.FindStringSubmatch(output)
	if len(wMatch) != 2 || len(hMatch) != 2 {
		return harmonyScreenMetrics{}, false
	}

	width, errW := strconv.Atoi(wMatch[1])
	height, errH := strconv.Atoi(hMatch[1])
	if errW != nil || errH != nil || width <= 0 || height <= 0 {
		return harmonyScreenMetrics{}, false
	}

	metrics := harmonyScreenMetrics{
		width:  width,
		height: height,
		scale:  1,
	}

	if dMatch := dmsDensityRe.FindStringSubmatch(output); len(dMatch) == 2 {
		if density, err := strconv.ParseFloat(dMatch[1], 64); err == nil && density > 0 {
			metrics.scale = max(1, int(math.Round(density)))
		}
	}

	if rMatch := dmsRotationRe.FindStringSubmatch(output); len(rMatch) == 2 {
		if rot, err := strconv.Atoi(rMatch[1]); err == nil {
			metrics.rotation = rot
			metrics.hasRotation = true
		}
	}

	return metrics, true
}

func parseHarmonyRenderScreenOutput(output string) (harmonyScreenMetrics, bool) {
	for _, re := range []*regexp.Regexp{renderScreenRe, physicalScreenRe} {
		m := re.FindStringSubmatch(output)
		if len(m) == 3 {
			w, errW := strconv.Atoi(m[1])
			h, errH := strconv.Atoi(m[2])
			if errW == nil && errH == nil && w > 0 && h > 0 {
				return harmonyScreenMetrics{width: w, height: h, scale: 1}, true
			}
		}
	}
	return harmonyScreenMetrics{}, false
}

func (d *HarmonyDevice) getScreenMetrics() (harmonyScreenMetrics, error) {
	// RenderService screen query is ~4x faster than DisplayManagerService on
	// HarmonyOS, so prefer it when only screen dimensions are needed.
	if out, err := d.runHdcShell("hidumper", "-s", "RenderService", "-a", "screen"); err == nil {
		if m, ok := parseHarmonyRenderScreenOutput(string(out)); ok {
			return m, nil
		}
	}

	out, err := d.runHdcShell("hidumper", "-s", "DisplayManagerService", "-a", "-a")
	if err != nil {
		return harmonyScreenMetrics{}, fmt.Errorf("failed to query HarmonyOS screen size: %w", err)
	}
	if m, ok := parseHarmonyDMSOutput(string(out)); ok {
		return m, nil
	}
	return harmonyScreenMetrics{}, fmt.Errorf("failed to parse HarmonyOS screen size")
}

func (d *HarmonyDevice) getOrientationMetrics() (harmonyScreenMetrics, error) {
	if out, err := d.runHdcShell("hidumper", "-s", "DisplayManagerService", "-a", "-a"); err == nil {
		if m, ok := parseHarmonyDMSOutput(string(out)); ok {
			return m, nil
		}
	}
	return d.getScreenMetrics()
}

func (d *HarmonyDevice) Info() (*FullDeviceInfo, error) {
	metrics, err := d.getScreenMetrics()
	if err != nil {
		return nil, err
	}

	return &FullDeviceInfo{
		DeviceInfo: DeviceInfo{
			ID:       d.ID(),
			Name:     d.Name(),
			Platform: d.Platform(),
			Type:     d.DeviceType(),
			Version:  d.Version(),
			State:    d.State(),
			Model:    d.model,
		},
		ScreenSize: &ScreenSize{
			Width:  metrics.width,
			Height: metrics.height,
			Scale:  metrics.scale,
		},
	}, nil
}

func (d *HarmonyDevice) GetOrientation() (string, error) {
	metrics, err := d.getOrientationMetrics()
	if err != nil {
		return "", fmt.Errorf("failed to get HarmonyOS orientation: %w", err)
	}
	if metrics.hasRotation {
		if metrics.rotation%2 == 1 {
			return devicekit.OrientationLandscape, nil
		}
		return devicekit.OrientationPortrait, nil
	}
	if metrics.width > metrics.height {
		return devicekit.OrientationLandscape, nil
	}
	return devicekit.OrientationPortrait, nil
}

func (d *HarmonyDevice) SetOrientation(orientation string) error {
	if orientation != devicekit.OrientationPortrait && orientation != devicekit.OrientationLandscape {
		return fmt.Errorf("invalid orientation value '%s', must be 'portrait' or 'landscape'", orientation)
	}
	return fmt.Errorf("setting screen orientation via hdc is not supported on HarmonyOS")
}

func (d *HarmonyDevice) pullRemoteScreenshot(remotePath string) ([]byte, error) {
	tmpDir, err := os.MkdirTemp("", "mobilecli-hm-cap-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp directory for screenshot: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	localPath := filepath.Join(tmpDir, "screenshot")
	recvOut, err := d.runHdcCommand("file", "recv", remotePath, localPath)
	if err != nil {
		return nil, formatHdcExecError("failed to pull HarmonyOS screenshot", string(recvOut), err)
	}
	if strings.Contains(string(recvOut), harmonyHdcFailMarker) {
		return nil, fmt.Errorf("failed to pull HarmonyOS screenshot: %s", strings.TrimSpace(string(recvOut)))
	}

	data, err := os.ReadFile(localPath) // #nosec G304 -- path is created inside our own temp dir
	if err != nil {
		return nil, fmt.Errorf("failed to read pulled screenshot: %w", err)
	}
	return data, nil
}

func (d *HarmonyDevice) takeScreenshotWithSnapshotDisplay() ([]byte, error) {
	remotePath := fmt.Sprintf("%scap-%s.jpeg", harmonyRemoteTmpPrefix, uuid.NewString())
	defer func() {
		_, _ = d.runHdcShell("rm", "-f", "--", remotePath)
	}()

	out, code, err := d.runHdcShellChecked("snapshot_display", "-f", remotePath)
	text := strings.TrimSpace(string(out))
	if err != nil || code != 0 || strings.Contains(text, "error:") {
		return nil, fmt.Errorf("snapshot_display failed (exit %d): %s", code, text)
	}

	data, err := d.pullRemoteScreenshot(remotePath)
	if err != nil {
		return nil, err
	}
	if !utils.IsJPEG(data) {
		return nil, fmt.Errorf("unexpected screenshot format from snapshot_display (%d bytes)", len(data))
	}
	return data, nil
}

func (d *HarmonyDevice) takeScreenshotWithUiTest() ([]byte, error) {
	remotePath := fmt.Sprintf("%scap-%s.png", harmonyRemoteTmpPrefix, uuid.NewString())
	defer func() {
		_, _ = d.runHdcShell("rm", "-f", "--", remotePath)
	}()

	out, code, err := d.runHdcShellChecked(harmonyUiTest, "screenCap", "-p", remotePath)
	if err != nil || code != 0 {
		return nil, fmt.Errorf("failed to capture HarmonyOS screenshot (exit %d): %s", code, strings.TrimSpace(string(out)))
	}

	data, err := d.pullRemoteScreenshot(remotePath)
	if err != nil {
		return nil, err
	}
	if !utils.IsPNG(data) {
		return nil, fmt.Errorf("unexpected screenshot format from uitest screenCap (%d bytes)", len(data))
	}
	return data, nil
}

func (d *HarmonyDevice) TakeScreenshot(opts ScreenshotOptions) ([]byte, error) {
	var data []byte
	var err error

	// Prefer native JPEG capture via snapshot_display when JPEG is requested;
	// it is ~2x faster than capturing and transferring full-resolution PNG.
	if opts.Format == "jpeg" {
		data, err = d.takeScreenshotWithSnapshotDisplay()
		if err != nil {
			utils.Verbose("snapshot_display failed (%v), falling back to uitest screenCap", err)
		}
	}
	if len(data) == 0 {
		data, err = d.takeScreenshotWithUiTest()
		if err != nil {
			return nil, err
		}
	}

	return utils.ProcessScreenshot(
		data,
		opts.Format,
		opts.Quality,
		opts.Scale,
		opts.MaxSize,
		opts.Clip,
		opts.ScreenWidthPoints,
		opts.ScreenHeightPoints,
	)
}

func parseHarmonyBundleList(output string) []InstalledAppInfo {
	seen := make(map[string]bool)
	var apps []InstalledAppInfo
	for _, line := range strings.Split(output, "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" || strings.HasPrefix(pkg, "ID:") || strings.HasSuffix(pkg, ":") {
			continue
		}
		if seen[pkg] {
			continue
		}
		seen[pkg] = true
		apps = append(apps, InstalledAppInfo{
			PackageName: pkg,
			AppName:     pkg,
		})
	}
	return apps
}

func (d *HarmonyDevice) ListApps(_ bool) ([]InstalledAppInfo, error) {
	out, code, err := d.runHdcShellChecked("bm", "dump", "-a")
	if err != nil || code != 0 {
		return nil, fmt.Errorf("failed to list HarmonyOS apps: %s", strings.TrimSpace(string(out)))
	}
	return parseHarmonyBundleList(string(out)), nil
}

type harmonyAbilitySkill struct {
	Actions  []string `json:"actions"`
	Entities []string `json:"entities"`
}

type harmonyAbilityInfo struct {
	Name    string                `json:"name"`
	Visible bool                  `json:"visible"`
	Skills  []harmonyAbilitySkill `json:"skills"`
}

type harmonyHapModuleInfo struct {
	Name            string               `json:"name"`
	ModuleType      int                  `json:"moduleType"`
	MainElementName string               `json:"mainElementName"`
	AbilityInfos    []harmonyAbilityInfo `json:"abilityInfos"`
}

type harmonyBundleDump struct {
	Name            string                 `json:"name"`
	VersionName     string                 `json:"versionName"`
	VersionCode     int64                  `json:"versionCode"`
	EntryModuleName string                 `json:"entryModuleName"`
	MainEntry       string                 `json:"mainEntry"`
	HapModuleInfos  []harmonyHapModuleInfo `json:"hapModuleInfos"`
}

func parseHarmonyBundleDump(output string) (*harmonyBundleDump, error) {
	idx := strings.Index(output, "{")
	if idx == -1 {
		return nil, fmt.Errorf("bundle info JSON not found in bm dump output: %s", strings.TrimSpace(output))
	}
	var dump harmonyBundleDump
	if err := json.Unmarshal([]byte(output[idx:]), &dump); err != nil {
		return nil, fmt.Errorf("failed to parse bm dump JSON: %w", err)
	}
	return &dump, nil
}

func isLauncherSkill(skill harmonyAbilitySkill) bool {
	hasHomeAction := slices.Contains(skill.Actions, "action.system.home") ||
		slices.Contains(skill.Actions, "ohos.want.action.home")
	hasHomeEntity := slices.Contains(skill.Entities, "entity.system.home")
	return hasHomeAction && hasHomeEntity
}

func resolveModuleMainAbility(bundleName string, mod harmonyHapModuleInfo) string {
	if mod.MainElementName == "" {
		return ""
	}
	// Exact entry-ability names must win over shortened matches.
	for _, ab := range mod.AbilityInfos {
		if ab.Name == mod.MainElementName {
			return ab.Name
		}
	}
	shortMain := strings.TrimPrefix(mod.MainElementName, bundleName+".")
	if shortMain != mod.MainElementName {
		for _, ab := range mod.AbilityInfos {
			if ab.Name == shortMain {
				return ab.Name
			}
		}
	}
	return mod.MainElementName
}

func findLauncherSkillTarget(modules []harmonyHapModuleInfo) (harmonyLaunchTarget, bool) {
	for _, mod := range modules {
		for _, ab := range mod.AbilityInfos {
			if ab.Name == "" {
				continue
			}
			for _, skill := range ab.Skills {
				if isLauncherSkill(skill) {
					return harmonyLaunchTarget{moduleName: mod.Name, abilityName: ab.Name}, true
				}
			}
		}
	}
	return harmonyLaunchTarget{}, false
}

func findEntryModuleTarget(dump *harmonyBundleDump) (harmonyLaunchTarget, bool) {
	entryModule := dump.EntryModuleName
	if entryModule == "" {
		entryModule = dump.MainEntry
	}

	for _, mod := range dump.HapModuleInfos {
		if mod.Name == entryModule && mod.MainElementName != "" {
			return harmonyLaunchTarget{moduleName: mod.Name, abilityName: resolveModuleMainAbility(dump.Name, mod)}, true
		}
	}
	for _, mod := range dump.HapModuleInfos {
		if mod.ModuleType == 1 && mod.MainElementName != "" {
			return harmonyLaunchTarget{moduleName: mod.Name, abilityName: resolveModuleMainAbility(dump.Name, mod)}, true
		}
	}
	for _, mod := range dump.HapModuleInfos {
		if mod.MainElementName != "" {
			return harmonyLaunchTarget{moduleName: mod.Name, abilityName: resolveModuleMainAbility(dump.Name, mod)}, true
		}
	}
	return harmonyLaunchTarget{}, false
}

func findFallbackAbilityTarget(modules []harmonyHapModuleInfo) (harmonyLaunchTarget, bool) {
	var firstAny harmonyLaunchTarget
	for _, mod := range modules {
		for _, ab := range mod.AbilityInfos {
			if ab.Name == "" {
				continue
			}
			if ab.Visible {
				return harmonyLaunchTarget{moduleName: mod.Name, abilityName: ab.Name}, true
			}
			if firstAny.abilityName == "" {
				firstAny = harmonyLaunchTarget{moduleName: mod.Name, abilityName: ab.Name}
			}
		}
	}
	return firstAny, firstAny.abilityName != ""
}

func extractHarmonyLaunchTarget(dump *harmonyBundleDump) (harmonyLaunchTarget, error) {
	if target, ok := findLauncherSkillTarget(dump.HapModuleInfos); ok {
		return target, nil
	}
	if target, ok := findEntryModuleTarget(dump); ok {
		return target, nil
	}
	if target, ok := findFallbackAbilityTarget(dump.HapModuleInfos); ok {
		return target, nil
	}
	return harmonyLaunchTarget{}, fmt.Errorf("no launchable ability found")
}

func (d *HarmonyDevice) inspectBundle(bundleID string) (*harmonyBundleDump, error) {
	out, err := d.runHdcShell("bm", "dump", "-n", bundleID)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect bundle %s: %w\nOutput: %s", bundleID, err, strings.TrimSpace(string(out)))
	}
	text := string(out)
	if strings.Contains(text, "error:") || strings.Contains(text, "not found") {
		return nil, fmt.Errorf("%s not installed", bundleID)
	}
	return parseHarmonyBundleDump(text)
}

func (d *HarmonyDevice) resolveLaunchTarget(bundleID string) (harmonyLaunchTarget, error) {
	if cached, ok := d.abilityCache.Load(bundleID); ok {
		if target, valid := cached.(harmonyLaunchTarget); valid {
			return target, nil
		}
	}

	dump, err := d.inspectBundle(bundleID)
	if err != nil {
		return harmonyLaunchTarget{}, err
	}
	target, err := extractHarmonyLaunchTarget(dump)
	if err != nil {
		return harmonyLaunchTarget{}, fmt.Errorf("failed to resolve launch ability for %s: %w", bundleID, err)
	}
	d.abilityCache.Store(bundleID, target)
	return target, nil
}

func harmonyLaunchParams(arguments []string) ([]string, error) {
	params := make([]string, 0, len(arguments)*3)
	for _, argument := range arguments {
		key, value, found := strings.Cut(argument, "=")
		if !found || key == "" {
			return nil, fmt.Errorf("invalid --arg %q, on HarmonyOS each argument must be key=value", argument)
		}
		params = append(params, "--ps", key, value)
	}
	return params, nil
}

func (d *HarmonyDevice) LaunchApp(bundleID string, opts LaunchOptions) error {
	if len(opts.Env) > 0 {
		return fmt.Errorf("--env is not supported on HarmonyOS")
	}
	if len(opts.Locales) > 0 {
		return fmt.Errorf("--locale is not supported on HarmonyOS")
	}

	extraParams, err := harmonyLaunchParams(opts.Arguments)
	if err != nil {
		return err
	}

	var target harmonyLaunchTarget
	autoResolved := opts.Activity == ""
	if !autoResolved {
		target = harmonyLaunchTarget{abilityName: opts.Activity}
	} else {
		target, err = d.resolveLaunchTarget(bundleID)
		if err != nil {
			return err
		}
	}

	argv := []string{"aa", "start", "-a", target.abilityName, "-b", bundleID}
	if target.moduleName != "" {
		argv = append(argv, "-m", target.moduleName)
	}
	argv = append(argv, extraParams...)

	out, code, err := d.runHdcShellChecked(argv...)
	text := strings.TrimSpace(string(out))
	if err != nil || code != 0 || strings.Contains(text, "error:") || strings.Contains(text, "fail:") {
		if autoResolved {
			d.abilityCache.Delete(bundleID)
		}
		return fmt.Errorf("failed to launch app %s: %s", bundleID, text)
	}
	return nil
}

func (d *HarmonyDevice) TerminateApp(bundleID string) error {
	if _, err := d.inspectBundle(bundleID); err != nil {
		return err
	}
	out, code, err := d.runHdcShellChecked("aa", "force-stop", bundleID)
	text := strings.TrimSpace(string(out))
	if err != nil || code != 0 || strings.Contains(text, "error:") || strings.Contains(text, "fail:") {
		return fmt.Errorf("failed to terminate app %s: %s", bundleID, text)
	}
	return nil
}

func (d *HarmonyDevice) InstallApp(path string) error {
	out, err := d.runHdcCommand("install", "-r", path)
	text := strings.TrimSpace(string(out))
	if err != nil || strings.Contains(text, harmonyHdcFailMarker) || strings.Contains(text, "error:") || strings.Contains(text, "msg:error") {
		return fmt.Errorf("failed to install app: %s", text)
	}
	// An updated HAP may change its module, entry ability, or version; invalidate caches.
	d.abilityCache.Clear()
	d.versionCache.Clear()
	return nil
}

func (d *HarmonyDevice) UninstallApp(packageName string) (*InstalledAppInfo, error) {
	if _, err := d.inspectBundle(packageName); err != nil {
		return nil, err
	}
	out, err := d.runHdcCommand("uninstall", packageName)
	text := strings.TrimSpace(string(out))
	if err != nil || strings.Contains(text, harmonyHdcFailMarker) || strings.Contains(text, "error:") || strings.Contains(text, "msg:error") {
		return nil, fmt.Errorf("failed to uninstall app %s: %s", packageName, text)
	}
	d.abilityCache.Delete(packageName)
	d.versionCache.Delete(packageName)
	return &InstalledAppInfo{PackageName: packageName}, nil
}

func (d *HarmonyDevice) ClearApp(bundleID string) error {
	if _, err := d.inspectBundle(bundleID); err != nil {
		return err
	}
	_, _ = d.runHdcShell("aa", "force-stop", bundleID)
	// HarmonyOS `bm clean` treats -d (data) and -c (cache) as mutually exclusive,
	// so run them as separate checked commands.
	for _, flag := range []string{"-d", "-c"} {
		out, code, err := d.runHdcShellChecked("bm", "clean", "-n", bundleID, flag)
		text := strings.TrimSpace(string(out))
		if err != nil || code != 0 || strings.Contains(text, "error:") || strings.Contains(text, "fail") {
			return fmt.Errorf("failed to clear app %s: %s", bundleID, text)
		}
	}
	return nil
}

func (d *HarmonyDevice) OpenURL(url string) error {
	if !urlHasScheme(url) {
		return fmt.Errorf("failed to open URL %s: the URL needs a scheme, such as https://", url)
	}
	out, code, err := d.runHdcShellChecked("aa", "start", "-A", "ohos.want.action.viewData", "-U", url)
	text := strings.TrimSpace(string(out))
	if err != nil || code != 0 || strings.Contains(text, "error:") || strings.Contains(text, "fail:") {
		return fmt.Errorf("failed to open URL %s: %s", url, text)
	}
	return nil
}

var aaBracketValueRe = regexp.MustCompile(`\[([^\]]+)\]`)

// parseHarmonyForegroundFromMissionDump extracts the foreground bundleName and
// abilityName from `aa dump -l` output.
func parseHarmonyForegroundFromMissionDump(output string) (bundleName, abilityName string, ok bool) {
	var curBundle, curMain string
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "AbilityRecord ID"):
			curBundle = ""
			curMain = ""
		case strings.HasPrefix(trimmed, "bundle name ["):
			if m := aaBracketValueRe.FindStringSubmatch(trimmed); len(m) == 2 {
				curBundle = m[1]
			}
		case strings.HasPrefix(trimmed, "main name ["):
			if m := aaBracketValueRe.FindStringSubmatch(trimmed); len(m) == 2 {
				curMain = m[1]
			}
		case strings.HasPrefix(trimmed, "state #FOREGROUND") || strings.HasPrefix(trimmed, "state #ACTIVE"):
			if curBundle != "" {
				return curBundle, curMain, true
			}
		}
	}
	return "", "", false
}

func (d *HarmonyDevice) GetForegroundApp() (*ForegroundAppInfo, error) {
	var bundleName, abilityName string
	var found bool

	if out, err := d.runHdcShell("aa", "dump", "-l"); err == nil {
		bundleName, abilityName, found = parseHarmonyForegroundFromMissionDump(string(out))
	}

	if !found {
		// On the home screen (or when no app mission is active), fall back to the
		// active window reported by uitest dumpLayout.
		if root, err := d.dumpHarmonyLayout(); err == nil {
			bundleName, abilityName, found = extractForegroundFromLayout(root)
		}
	}

	if !found {
		return nil, fmt.Errorf("could not determine foreground app on HarmonyOS device %s", d.id)
	}

	version := d.resolveBundleVersion(bundleName)

	return &ForegroundAppInfo{
		PackageName: bundleName,
		AppName:     bundleName,
		Version:     version,
		Activity:    abilityName,
	}, nil
}

func (d *HarmonyDevice) currentTime() time.Time {
	if d.nowFunc != nil {
		return d.nowFunc()
	}
	return time.Now()
}

func (d *HarmonyDevice) resolveBundleVersion(bundleName string) string {
	now := d.currentTime()
	if cached, ok := d.versionCache.Load(bundleName); ok {
		if entry, valid := cached.(harmonyVersionCacheEntry); valid && now.Before(entry.expiresAt) {
			return entry.version
		}
	}
	dump, err := d.inspectBundle(bundleName)
	if err != nil {
		return ""
	}
	d.versionCache.Store(bundleName, harmonyVersionCacheEntry{
		version:   dump.VersionName,
		expiresAt: now.Add(harmonyVersionCacheTTL),
	})
	return dump.VersionName
}

var harmonyCrashFileRe = regexp.MustCompile(`^(?:cppcrash|jscrash|appfreeze)-([^-]+)-\d+-(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})`)

func parseHarmonyCrashFilename(name string) *CrashReport {
	m := harmonyCrashFileRe.FindStringSubmatch(name)
	if len(m) != 8 {
		return nil
	}
	return &CrashReport{
		ProcessName: m[1],
		Timestamp:   fmt.Sprintf("%s-%s-%s %s:%s:%s", m[2], m[3], m[4], m[5], m[6], m[7]),
		ID:          name,
	}
}

func (d *HarmonyDevice) ListCrashReports() ([]CrashReport, error) {
	out, code, err := d.runHdcShellChecked("ls", "/data/log/faultlog/faultlogger")
	text := string(out)
	if err != nil || code != 0 || strings.Contains(text, "Permission denied") || strings.Contains(text, "No such file") {
		return []CrashReport{}, nil
	}

	crashes := []CrashReport{}
	for _, line := range strings.Split(text, "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if report := parseHarmonyCrashFilename(name); report != nil {
			crashes = append(crashes, *report)
		}
	}
	return crashes, nil
}

func (d *HarmonyDevice) GetCrashReport(id string) ([]byte, error) {
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "..") {
		return nil, fmt.Errorf("invalid crash report id: %q", id)
	}
	remotePath := "/data/log/faultlog/faultlogger/" + id
	out, code, err := d.runHdcShellChecked("cat", remotePath)
	if err != nil || code != 0 {
		return nil, errors.Join(fmt.Errorf("failed to read crash report %s: %s", id, strings.TrimSpace(string(out))), err)
	}
	return out, nil
}
