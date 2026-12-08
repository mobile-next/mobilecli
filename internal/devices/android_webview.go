package devices

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/agentassets"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// WebViewInfo describes an embedded WebView found inside a running app.
type WebViewInfo struct {
	ID          string         `json:"id"`
	URL         string         `json:"url"`
	Title       string         `json:"title"`
	BundleID    string         `json:"bundleId"`
	ProcessName string         `json:"processName"`
	Bounds      map[string]any `json:"bounds,omitempty"`
	IsVisible   bool           `json:"isVisible"`
}

const agentSubDir = "mobilecli"

var errAppNotDebuggable = errors.New("webview injection requires a debug build")

// pushTempFile writes data to a host temp file then pushes it to the device
// at remotePath using adb push.
func (d *AndroidDevice) pushTempFile(data []byte, remotePath string) (err error) {
	tmp, err := os.CreateTemp("", "mobilecli-agent-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}

	// push to a sibling then rename: a process that has the old file mapped
	// (a running DeviceServer or capture stream) keeps its inode instead of
	// seeing the bytes change underneath it
	staging, err := stagingPathFor(remotePath)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			d.removeStaging(staging)
		}
	}()

	out, err := d.runAdbCommand("push", tmp.Name(), staging)
	if err != nil {
		return fmt.Errorf("adb push to %s: %s: %w", staging, strings.TrimSpace(string(out)), err)
	}
	if out, err := d.runAdbCommand("shell", "mv", "-f", staging, remotePath); err != nil {
		return fmt.Errorf("move %s into place: %s: %w", remotePath, strings.TrimSpace(string(out)), err)
	}
	return nil
}

// stagingPathFor returns a sibling of dest that no other install is using.
//
// A fixed "<dest>.tmp" is shared by every install of that file, so two at once
// move or chmod each other's staging file away. A lock would only cover this
// process, and a mobilewright server and a CLI are two. A name nobody else has
// needs no lock.
func stagingPathFor(dest string) (string, error) {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", fmt.Errorf("name staging file for %s: %w", dest, err)
	}
	return dest + "." + hex.EncodeToString(suffix) + ".tmp", nil
}

// removeStaging deletes a staging file left by a failed install, since its
// name is never reused and nothing would overwrite it. runAs is the optional
// "run-as <pkg>" prefix for a file inside an app's data directory.
func (d *AndroidDevice) removeStaging(staging string, runAs ...string) {
	args := append(append([]string{"shell"}, runAs...), "rm", "-f", staging)
	if out, err := d.runAdbCommand(args...); err != nil {
		utils.Verbose("failed to remove staging file %s: %s: %v", staging, strings.TrimSpace(string(out)), err)
	}
}

// getAppDataDir returns the data directory of the given package by running
// pwd as the app user.
func (d *AndroidDevice) getAppDataDir(pkg string) (string, error) {
	out, err := d.runAdbCommand("shell", "run-as", pkg, "pwd")
	if err != nil {
		// fall back to the conventional path
		return "/data/data/" + pkg, nil
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "/data/data/" + pkg, nil
	}
	return dir, nil
}

// copyToAppDir copies a file from /data/local/tmp into the app's data directory
// using run-as, then sets the given chmod mode.
//
// The copy is staged next to destPath and renamed into place. The app may
// still have the previous file mapped (an agent attached earlier), and writing
// over that inode discards its relocated pages: the next call into the mapped
// agent jumps to a raw link-time address and the app dies with SIGSEGV.
func (d *AndroidDevice) copyToAppDir(pkg, tmpPath, destPath, mode string) (err error) {
	if out, err := d.runAdbCommand("shell", "run-as", pkg, "mkdir", "-p", destPath[:strings.LastIndex(destPath, "/")]); err != nil {
		return fmt.Errorf("mkdir in app dir: %s: %w", strings.TrimSpace(string(out)), err)
	}
	staging, err := stagingPathFor(destPath)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			d.removeStaging(staging, "run-as", pkg)
		}
	}()

	if out, err := d.runAdbCommand("shell", "run-as", pkg, "cp", tmpPath, staging); err != nil {
		return fmt.Errorf("cp to app dir: %s: %w", strings.TrimSpace(string(out)), err)
	}
	if out, err := d.runAdbCommand("shell", "run-as", pkg, "chmod", mode, staging); err != nil {
		return fmt.Errorf("chmod %s %s: %s: %w", mode, staging, strings.TrimSpace(string(out)), err)
	}
	if out, err := d.runAdbCommand("shell", "run-as", pkg, "mv", "-f", staging, destPath); err != nil {
		return fmt.Errorf("move %s into place: %s: %w", destPath, strings.TrimSpace(string(out)), err)
	}
	return nil
}

// installWebViewKit pushes mobilecli.so and mobilecli.dex to the app's data
// directory and returns the agent directory path.
func (d *AndroidDevice) installWebViewKit(pkg string) (string, error) {
	dataDir, err := d.getAppDataDir(pkg)
	if err != nil {
		return "", err
	}
	agentDir := dataDir + "/" + agentSubDir

	const tmpSO = "/data/local/tmp/mobilecli.so"

	abi, err := d.appABI(pkg)
	if err != nil {
		return "", err
	}
	so, err := agentSOForABI(abi)
	if err != nil {
		return "", err
	}
	if err := d.pushTempFile(so, tmpSO); err != nil {
		return "", fmt.Errorf("push .so: %w", err)
	}
	if err := d.copyToAppDir(pkg, tmpSO, agentDir+"/mobilecli.so", "755"); err != nil {
		return "", fmt.Errorf("install .so: %w", err)
	}

	if err := d.pushTempFile(agentassets.AndroidMobilecliDEX, androidDexPath); err != nil {
		return "", fmt.Errorf("push .dex: %w", err)
	}
	if err := d.copyToAppDir(pkg, androidDexPath, agentDir+"/mobilecli.dex", "444"); err != nil {
		return "", fmt.Errorf("install .dex: %w", err)
	}

	return agentDir, nil
}

// appABI returns the ABI the app's process runs as, which the agent .so must
// match. A 64-bit app runs as the device's primary ABI even when its native code
// is for another one (arm64 under translation on an x86_64 emulator), and ART
// won't load an agent through that translation, so only a 32-bit package ABI
// overrides the device's.
func (d *AndroidDevice) appABI(pkg string) (string, error) {
	out, err := d.runAdbCommand("shell", "getprop", "ro.product.cpu.abi")
	if err != nil {
		return "", fmt.Errorf("read device ABI: %w", err)
	}
	packageABI := ""
	if dumpsys, err := d.runAdbCommand("shell", "dumpsys", "package", pkg); err == nil {
		packageABI = primaryCPUABI(string(dumpsys))
	}
	return processABI(packageABI, strings.TrimSpace(string(out))), nil
}

// processABI is the ABI an app process runs as: its package ABI when that is
// 32-bit, otherwise the device's.
func processABI(packageABI, deviceABI string) string {
	if packageABI == "armeabi" || packageABI == "armeabi-v7a" || packageABI == "x86" {
		return packageABI
	}
	return deviceABI
}

var primaryCPUABIPattern = regexp.MustCompile(`primaryCpuAbi=(\S+)`)

// primaryCPUABI reads primaryCpuAbi from `dumpsys package` output, or "" when it
// is missing or null.
func primaryCPUABI(dumpsys string) string {
	m := primaryCPUABIPattern.FindStringSubmatch(dumpsys)
	if m == nil || m[1] == "null" {
		return ""
	}
	return m[1]
}

// agentSOForABI returns the agent .so built for abi.
func agentSOForABI(abi string) ([]byte, error) {
	so, ok := agentassets.AndroidMobilecliSO[abi]
	if !ok {
		return nil, fmt.Errorf("no in-app agent for ABI %q (only arm64-v8a and x86_64)", abi)
	}
	return so, nil
}

// webViewSocketTarget is the abstract socket the in-app agent listens on.
func webViewSocketTarget(pkg string) string {
	return "localabstract:mobilecli." + pkg
}

// forwardWebViewSocket creates an adb forward from a random local TCP port to
// the agent's local abstract socket and returns the assigned port.
func (d *AndroidDevice) forwardWebViewSocket(pkg string) (int, error) {
	return d.addForward(webViewSocketTarget(pkg))
}

// getProcessPID returns the PID of the running process for the given package.
func (d *AndroidDevice) getProcessPID(pkg string) (string, error) {
	out, err := d.runAdbCommand("shell", "pidof", "-s", pkg)
	if err != nil {
		return "", fmt.Errorf("pidof %s: %s: %w", pkg, strings.TrimSpace(string(out)), err)
	}
	pid := strings.TrimSpace(string(out))
	if pid == "" {
		return "", fmt.Errorf("no running process found for %s — is the app open?", pkg)
	}
	return pid, nil
}

// attachJVMTIAgent attaches the .so to the running process via am attach-agent,
// passing the dex path as the agent option (agent.so=<dex_path>).
func (d *AndroidDevice) attachJVMTIAgent(pid, soPath, dexPath string) error {
	agentArg := soPath + "=" + dexPath
	out, err := d.runAdbCommand("shell", "am", "attach-agent", pid, agentArg)
	if err != nil {
		return fmt.Errorf("am attach-agent: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// isAppDebuggable returns true when run-as can execute commands as the app user.
func (d *AndroidDevice) isAppDebuggable(pkg string) bool {
	_, err := d.runAdbCommand("shell", "run-as", pkg, "true")
	return err == nil
}

// runAsRefusals are how run-as says it will never run as an app: the app is
// not debuggable, or is part of the system image ("not an application").
// Both hold for as long as that build is installed.
var runAsRefusals = []string{"not debuggable", "not an application"}

// checkAppDebuggable is isAppDebuggable that tells a refusal by run-as apart
// from a check that failed: refused is true only when run-as answered that it
// will not run as pkg. Any other failure, such as adb losing the device, says
// nothing about the app.
func (d *AndroidDevice) checkAppDebuggable(pkg string) (debuggable, refused bool) {
	out, err := d.runAdbCommand("shell", "run-as", pkg, "true")
	if err == nil {
		return true, false
	}
	return false, isRunAsRefusal(string(out))
}

func isRunAsRefusal(output string) bool {
	output = strings.ToLower(output)
	for _, refusal := range runAsRefusals {
		if strings.Contains(output, refusal) {
			return true
		}
	}
	return false
}

// ensureAgentReady ensures the webview agent is running and reachable.
// It reuses an existing adb forward when possible, only creating a new one
// on the first call or after the forward has been removed.
func (d *AndroidDevice) ensureAgentReady(pkg string) (int, error) {
	// fast path: reuse an existing forward if the agent is still up
	if port := d.findForward(webViewSocketTarget(pkg)); port != 0 {
		if isAgentReady(port) {
			return port, nil
		}
		// forward exists but agent is gone (app restarted) — re-attach to the
		// new process; the existing forward still maps the same socket name
		agentDir, err := d.installWebViewKit(pkg)
		if err != nil {
			return 0, fmt.Errorf("install webview kit: %w", err)
		}
		if err := d.attachAgentAndWait(pkg, port, agentDir); err != nil {
			return 0, err
		}
		return port, nil
	}

	// no existing forward: full setup
	if !d.isAppDebuggable(pkg) {
		return 0, fmt.Errorf("%w: %s is not debuggable", errAppNotDebuggable, pkg)
	}

	agentDir, err := d.installWebViewKit(pkg)
	if err != nil {
		return 0, fmt.Errorf("install webview kit: %w", err)
	}

	port, err := d.forwardWebViewSocket(pkg)
	if err != nil {
		return 0, fmt.Errorf("forward socket: %w", err)
	}

	if !isAgentReady(port) {
		if err := d.attachAgentAndWait(pkg, port, agentDir); err != nil {
			return 0, err
		}
	}

	return port, nil
}

// attachAgentAndWait gets the current PID, attaches the JVMTI agent, and waits
// up to 5 seconds for the agent to start accepting connections on port.
func (d *AndroidDevice) attachAgentAndWait(pkg string, port int, agentDir string) error {
	pid, err := d.getProcessPID(pkg)
	if err != nil {
		return err
	}
	if err := d.attachJVMTIAgent(pid, agentDir+"/mobilecli.so", agentDir+"/mobilecli.dex"); err != nil {
		return fmt.Errorf("attach agent: %w", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !isAgentReady(port) {
		if time.Now().After(deadline) {
			return fmt.Errorf("agent did not start within 5s on port %d", port)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

// webViews resolves the foreground app and returns what drives its webviews:
// the agent injected into a debuggable app, or the DevTools server of a browser.
func (d *AndroidDevice) webViews() (WebViewable, error) {
	// Foreground detection can momentarily fail right after a launch or in-app
	// navigation — mCurrentFocus is briefly null during the window transition —
	// so retry for a short while instead of failing on the first miss.
	var foreground *ForegroundAppInfo
	var err error
	deadline := time.Now().Add(3 * time.Second)
	for {
		foreground, err = d.GetForegroundApp()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("could not determine foreground app: %w", err)
		}
		time.Sleep(150 * time.Millisecond)
	}

	port, err := d.ensureAgentReady(foreground.PackageName)
	if err == nil {
		return agentWebViews{port: port}, nil
	}
	if errors.Is(err, errAppNotDebuggable) {
		if browser, found := d.devtoolsBrowserOf(foreground.PackageName); found {
			return browser, nil
		}
	}
	return nil, err
}

// devtoolsBrowserOf returns the DevTools server of pkg, if it runs one.
func (d *AndroidDevice) devtoolsBrowserOf(pkg string) (cdpBrowser, bool) {
	out, err := d.runAdbCommand("shell", "cat", "/proc/net/unix")
	if err != nil {
		utils.Verbose("failed to list unix sockets: %s: %v", strings.TrimSpace(string(out)), err)
		return cdpBrowser{}, false
	}
	return findDevtoolsBrowser(pkg, devtoolsSocketNames(string(out)), d.connectDevtoolsSocket)
}

// connectDevtoolsSocket forwards a local port to a DevTools socket, reusing an
// existing forward. release undoes a forward that this call created.
func (d *AndroidDevice) connectDevtoolsSocket(socket string) (cdpBrowser, func(), error) {
	target := "localabstract:" + socket
	if port := d.findForward(target); port != 0 {
		return cdpBrowser{addr: fmt.Sprintf("127.0.0.1:%d", port)}, func() {}, nil
	}
	port, err := d.addForward(target)
	if err != nil {
		return cdpBrowser{}, nil, err
	}
	return cdpBrowser{addr: fmt.Sprintf("127.0.0.1:%d", port)}, func() { d.removeForward(port) }, nil
}

func (d *AndroidDevice) ListWebViews() ([]WebViewInfo, error) {
	webviews, err := d.webViews()
	if err != nil {
		return nil, err
	}
	return webviews.ListWebViews()
}

func (d *AndroidDevice) WebViewGoto(webviewID, url string) error {
	webviews, err := d.webViews()
	if err != nil {
		return err
	}
	return webviews.WebViewGoto(webviewID, url)
}

func (d *AndroidDevice) WebViewReload(webviewID string) error {
	webviews, err := d.webViews()
	if err != nil {
		return err
	}
	return webviews.WebViewReload(webviewID)
}

func (d *AndroidDevice) WebViewGoBack(webviewID string) error {
	webviews, err := d.webViews()
	if err != nil {
		return err
	}
	return webviews.WebViewGoBack(webviewID)
}

func (d *AndroidDevice) WebViewGoForward(webviewID string) error {
	webviews, err := d.webViews()
	if err != nil {
		return err
	}
	return webviews.WebViewGoForward(webviewID)
}

func (d *AndroidDevice) WebViewContent(webviewID string) (string, error) {
	webviews, err := d.webViews()
	if err != nil {
		return "", err
	}
	return webviews.WebViewContent(webviewID)
}

func (d *AndroidDevice) WebViewEvaluate(webviewID, expression string, args []any) (any, error) {
	webviews, err := d.webViews()
	if err != nil {
		return nil, err
	}
	return webviews.WebViewEvaluate(webviewID, expression, args)
}

func (d *AndroidDevice) WebViewWaitForLoadState(webviewID, state string, timeoutMs int) error {
	webviews, err := d.webViews()
	if err != nil {
		return err
	}
	return webviews.WebViewWaitForLoadState(webviewID, state, timeoutMs)
}

// agentWebViews drives the embedded webviews of a debuggable app through the
// agent injected into it, which listens on a forwarded local port.
type agentWebViews struct {
	port int
}

func (a agentWebViews) ListWebViews() ([]WebViewInfo, error) {
	result, err := agentRequest(a.port, "device.webview.list", nil)
	if err != nil {
		return nil, err
	}
	var webviews []WebViewInfo
	if err := json.Unmarshal(result, &webviews); err != nil {
		return nil, fmt.Errorf("parse webview list: %w", err)
	}
	return webviews, nil
}

func (a agentWebViews) WebViewGoto(webviewID, url string) error {
	_, err := agentRequest(a.port, "device.webview.goto", map[string]any{"id": webviewID, "url": url})
	return err
}

func (a agentWebViews) WebViewReload(webviewID string) error {
	_, err := agentRequest(a.port, "device.webview.reload", map[string]any{"id": webviewID})
	return err
}

func (a agentWebViews) WebViewGoBack(webviewID string) error {
	_, err := agentRequest(a.port, "device.webview.goBack", map[string]any{"id": webviewID})
	return err
}

func (a agentWebViews) WebViewGoForward(webviewID string) error {
	_, err := agentRequest(a.port, "device.webview.goForward", map[string]any{"id": webviewID})
	return err
}

func (a agentWebViews) WebViewContent(webviewID string) (string, error) {
	result, err := a.WebViewEvaluate(webviewID, "return document.documentElement.outerHTML", nil)
	if err != nil {
		return "", err
	}
	content, ok := result.(string)
	if !ok {
		return "", fmt.Errorf("unexpected content type %T", result)
	}
	return content, nil
}

func (a agentWebViews) WebViewEvaluate(webviewID, expression string, args []any) (any, error) {
	return webViewEvaluate(a.port, webviewID, expression, args)
}

func (a agentWebViews) WebViewWaitForLoadState(webviewID, state string, timeoutMs int) error {
	return webViewWaitForLoadState(a.port, webviewID, state, timeoutMs)
}
