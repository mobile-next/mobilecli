package devices

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// Flutter support for the iOS simulator. The render-tree walk is identical Dart
// to Android (same `_ReusableRenderView` root, same `invoke`/localToGlobal), so
// the whole flutterVM client and dumpRenderTree are reused verbatim. Only two
// things are iOS-specific: detecting Flutter (the app bundle embeds
// Flutter.framework) and obtaining the Dart VM service URI. On the simulator the
// app runs natively on the Mac, so its VM service listens on the Mac's own
// 127.0.0.1 — we connect directly, no port forwarding and no code injection.
//
// iOS reports layout in logical points (matching the existing DeviceKit dump),
// so unlike Android we do not scale by the device pixel ratio (dpr = 1.0).

// vmServiceLineURL pulls the service URL out of the engine's log line
// "The Dart VM service is listening on http://127.0.0.1:PORT/TOKEN/".
var vmServiceLineURL = regexp.MustCompile(`http://127\.0\.0\.1:\d+/[A-Za-z0-9_=-]*/`)

// tryDumpFlutterSource returns the Flutter render tree for the foreground app,
// or ok=false to signal the caller should use the accessibility dump.
func (s *SimulatorDevice) tryDumpFlutterSource() ([]types.ScreenElement, bool) {
	bundleID, pid, mayBeFlutter := s.foregroundFlutterCandidate()
	if !mayBeFlutter {
		return nil, false
	}
	uri := rememberedVMServiceURI(s.UDID, pid, func() string { return s.flutterVMServiceURI(bundleID, pid) })
	if uri == "" {
		utils.Verbose("flutter: no Dart VM service of %s (pid %d) could be confirmed on this simulator (release build, or the launch log rotated out)", bundleID, pid)
		return nil, false
	}
	start := time.Now()
	elements, err := dumpFlutterSourceFromURI(uri, 1.0)
	if err != nil {
		forgetVMServiceURI(s.UDID)
		utils.Verbose("flutter: render-tree dump failed, falling back: %v", err)
		return nil, false
	}
	utils.Verbose("flutter: render-tree dump produced %d elements in %s", len(elements), time.Since(start))
	return elements, true
}

// simulatorFlutterCandidates caches the verdict of foregroundFlutterCandidate,
// and simulatorVMServices the Dart VM service confirmed to be the app's, both
// keyed by simulator udid. SimulatorDevice methods run against a copy of the
// device, so the caches cannot live in the struct the way they do for a real
// device.
var (
	simulatorFlutterMu         sync.Mutex
	simulatorFlutterCandidates = map[string]flutterCandidate{}
	simulatorVMServices        = map[string]simulatorVMService{}
)

type simulatorVMService struct {
	pid int
	uri string
}

// cachedFlutterCandidate returns the verdict remembered for the process running
// on a simulator, and whether there is one. A different pid means the app was
// relaunched or reinstalled, which is a miss: the bundle may be another build.
func cachedFlutterCandidate(udid string, pid int) (isCandidate bool, ok bool) {
	if pid == 0 {
		return false, false
	}

	simulatorFlutterMu.Lock()
	defer simulatorFlutterMu.Unlock()

	cached, exists := simulatorFlutterCandidates[udid]
	if !exists || cached.pid != pid {
		return false, false
	}
	return cached.isCandidate, true
}

// rememberFlutterCandidate stores the verdict for a process. A pid of 0 means
// the agent did not report one, and a verdict that cannot be invalidated is
// worse than no verdict at all, so it is dropped.
func rememberFlutterCandidate(udid string, pid int, isCandidate bool) {
	if pid == 0 {
		return
	}

	simulatorFlutterMu.Lock()
	defer simulatorFlutterMu.Unlock()
	simulatorFlutterCandidates[udid] = flutterCandidate{pid: pid, isCandidate: isCandidate}
}

// rememberedVMServiceURI returns the Dart VM service remembered for the process
// running on a simulator, or remembers what lookUp finds. Finding nothing is not
// remembered: the app may still be starting.
func rememberedVMServiceURI(udid string, pid int, lookUp func() string) string {
	if pid <= 0 {
		return ""
	}

	simulatorFlutterMu.Lock()
	cached := simulatorVMServices[udid]
	simulatorFlutterMu.Unlock()
	if cached.pid == pid {
		return cached.uri
	}

	uri := lookUp()
	if uri == "" {
		return ""
	}

	simulatorFlutterMu.Lock()
	defer simulatorFlutterMu.Unlock()
	simulatorVMServices[udid] = simulatorVMService{pid: pid, uri: uri}
	return uri
}

func forgetVMServiceURI(udid string) {
	simulatorFlutterMu.Lock()
	defer simulatorFlutterMu.Unlock()
	delete(simulatorVMServices, udid)
}

// foregroundFlutterCandidate decides whether looking for a Dart VM is worth it,
// and names the foreground app and its pid. Reading the app bundle costs a simctl
// call, more than the whole accessibility dump of a light screen, and every dump
// would pay it; the answer cannot change while the process runs, so it is
// remembered per process id, as on a real device. A relaunched or reinstalled app
// gets a new pid and is looked at again.
func (s *SimulatorDevice) foregroundFlutterCandidate() (bundleID string, pid int, mayBeFlutter bool) {
	activeApp, err := s.deviceKitClient.GetActiveAppIdentity()
	if err != nil {
		utils.Verbose("flutter: cannot tell the foreground app, skipping the flutter dump: %v", err)
		return "", 0, false
	}
	if activeApp.BundleID == "" {
		utils.Verbose("flutter: no foreground app, skipping the flutter dump")
		return "", 0, false
	}

	if isCandidate, ok := cachedFlutterCandidate(s.UDID, activeApp.ProcessID); ok {
		return activeApp.BundleID, activeApp.ProcessID, isCandidate
	}

	isCandidate, err := s.isFlutterAppBundle(activeApp.BundleID)
	if err != nil {
		// a failed lookup is not a verdict: remembering it would leave a Flutter
		// app on the accessibility dump until it is relaunched
		utils.Verbose("flutter: cannot read %s's app bundle, skipping the flutter dump: %v", activeApp.BundleID, err)
		return activeApp.BundleID, activeApp.ProcessID, false
	}
	rememberFlutterCandidate(s.UDID, activeApp.ProcessID, isCandidate)

	return activeApp.BundleID, activeApp.ProcessID, isCandidate
}

// isFlutterAppBundle reports whether the installed app embeds Flutter.framework.
// An error means the bundle could not be found, not that it is not Flutter.
func (s *SimulatorDevice) isFlutterAppBundle(bundleID string) (bool, error) {
	out, err := runSimctl("get_app_container", s.UDID, bundleID, "app")
	if err != nil {
		return false, err
	}
	appPath := strings.TrimSpace(string(out))
	if appPath == "" {
		return false, fmt.Errorf("simctl reported no app container for %s", bundleID)
	}
	return isDirectory(filepath.Join(appPath, "Frameworks", "Flutter.framework")), nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// flutterVMServiceURI recovers the Dart VM service URI (with its auth token) of
// process pid, or "" when no service can be confirmed to be that process's: every
// booted simulator shares the Mac's loopback and mDNS, so another simulator's app
// is just as reachable. Primary source is mDNS: the Flutter engine advertises
// `_dartVmService._tcp` with the port and auth code for as long as the app runs —
// this is what `flutter attach` uses, and it survives log rotation. The simulator
// log is a fallback for when VM-service publication is disabled or denied.
func (s *SimulatorDevice) flutterVMServiceURI(bundleID string, pid int) string {
	utils.Verbose("flutter: looking up the Dart VM service of %s (pid %d)", bundleID, pid)
	if uri := flutterVMServiceURIFromMDNS(pid); uri != "" {
		return uri
	}
	utils.Verbose("flutter: mDNS lookup failed for %s, trying simulator log", bundleID)
	return s.flutterVMServiceURIFromLog(pid)
}

// flutterVMServiceURIFromMDNS picks, among the Dart VM services advertised on the
// Mac's loopback, the one process pid listens on, or returns "" if none shows up
// in time.
func flutterVMServiceURIFromMDNS(pid int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "/usr/bin/dns-sd", "-i", "lo0", "-Z", "_dartVmService._tcp", "local.")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ""
	}
	if err := cmd.Start(); err != nil {
		return ""
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	return ownVMServiceURI(stdout, func(port string) bool { return isListeningOn(ctx, pid, port) })
}

// ownVMServiceURI finds the service whose port isListening accepts in what
// `dns-sd -Z` prints: a SRV line with the port, then a TXT line with the auth
// code, for each service.
func ownVMServiceURI(zone io.Reader, isListening func(port string) bool) string {
	var port string
	scanner := bufio.NewScanner(zone)
	for scanner.Scan() {
		line := scanner.Text()
		if m := mdnsServicePort.FindStringSubmatch(line); m != nil {
			port = m[1]
		}
		if m := mdnsAuthCode.FindStringSubmatch(line); m != nil && isListening(port) {
			return fmt.Sprintf("http://127.0.0.1:%s/%s/", port, m[1])
		}
	}
	return ""
}

// isListeningOn reports whether process pid listens on a TCP port. Without -a,
// lsof matches either the pid or the port.
func isListeningOn(ctx context.Context, pid int, port string) bool {
	return exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid),
		"-iTCP:"+port, "-sTCP:LISTEN", "-t").Run() == nil
}

var (
	mdnsServicePort = regexp.MustCompile(`\sSRV\s+\d+\s+\d+\s+(\d+)\s`)
	mdnsPortLine    = regexp.MustCompile(`can be reached at \S+?:(\d+)`)
	mdnsAuthCode    = regexp.MustCompile(`authCode=([A-Za-z0-9_=+/\-]+)`)
)

// resolveDartVMServiceMDNS resolves the app's Dart VM service via Bonjour and
// returns http://127.0.0.1:<port>/<authCode>/, or "" if not found in time.
func resolveDartVMServiceMDNS(bundleID string, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// -L resolves a specific instance (the bundle id) to host:port + TXT record.
	// dns-sd streams until killed, so we read until we have both fields. Use the
	// absolute system path rather than relying on PATH.
	cmd := exec.CommandContext(ctx, "/usr/bin/dns-sd", "-L", bundleID, "_dartVmService._tcp", "local.")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ""
	}
	if err := cmd.Start(); err != nil {
		return ""
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	var port, auth string
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if m := mdnsPortLine.FindStringSubmatch(line); m != nil {
			port = m[1]
		}
		if m := mdnsAuthCode.FindStringSubmatch(line); m != nil {
			auth = m[1]
		}
		if port != "" && auth != "" {
			return fmt.Sprintf("http://127.0.0.1:%s/%s/", port, auth)
		}
	}
	return ""
}

// flutterVMServiceURIFromLog scrapes the URI (with token) from what process pid
// wrote to the simulator log, where the engine prints it once at launch. Fragile —
// the line rotates out of the log buffer over time — so it is only a fallback for
// mDNS.
func (s *SimulatorDevice) flutterVMServiceURIFromLog(pid int) string {
	out, err := runSimctl("spawn", s.UDID, "log", "show", "--last", "30m",
		"--style", "compact", "--predicate",
		fmt.Sprintf(`processIdentifier == %d AND eventMessage CONTAINS "Dart VM service is listening"`, pid))
	if err != nil {
		utils.Verbose("flutter: reading simulator log failed: %v", err)
		return ""
	}
	matches := vmServiceLineURL.FindAllString(string(out), -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1] // newest listener wins
}

// dumpFlutterSourceFromURI connects to a Dart VM service already reachable at
// uri's host:port (the iOS-simulator case — the app runs on the Mac) and walks
// the render tree. dpr is 1.0 for iOS (points) and the device pixel ratio for
// Android (physical pixels). While `flutter run` is attached, the service refuses
// the connection and redirects to the DDS that took it over, which is read instead.
func dumpFlutterSourceFromURI(uri string, dpr float64) ([]types.ScreenElement, error) {
	wsURL, err := vmServiceWebSocketURL(uri)
	if err != nil {
		return nil, err
	}
	elements, err := dumpFlutterTreeOverWS(wsURL, dpr)
	if !errors.Is(err, websocket.ErrBadHandshake) {
		return elements, err
	}
	ddsURL, redirectErr := vmServiceWebSocketURL(vmServiceRedirect(wsURL))
	if redirectErr != nil {
		return nil, err
	}
	return dumpFlutterTreeOverWS(ddsURL, dpr)
}

func vmServiceWebSocketURL(uri string) (string, error) {
	m := vmServiceURIPattern.FindStringSubmatch(strings.TrimSpace(uri))
	if m == nil {
		return "", fmt.Errorf("unexpected Dart VM service URI: %q", uri)
	}
	// m[2] is the auth token; it is empty when the app was launched with
	// --disable-service-auth-codes (the no-log variant), which changes the path.
	if m[2] == "" {
		return fmt.Sprintf("ws://127.0.0.1:%s/ws", m[1]), nil
	}
	return fmt.Sprintf("ws://127.0.0.1:%s/%s/ws", m[1], m[2]), nil
}

// vmServiceRedirect returns where a VM service that refuses the WebSocket
// upgrade sends its clients, or "" if it names no other address.
func vmServiceRedirect(wsURL string) string {
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		_ = conn.Close()
		return ""
	}
	if resp == nil {
		return ""
	}
	return resp.Header.Get("Location")
}

// dumpFlutterTreeOverWS is the platform-neutral core: dial the Dart VM service
// WebSocket, bind the isolate, and walk the render tree. Android reaches it
// through an adb-forwarded local port; iOS connects to the Mac directly.
func dumpFlutterTreeOverWS(wsURL string, dpr float64) ([]types.ScreenElement, error) {
	vm, err := dialFlutterVM(wsURL)
	if err != nil {
		return nil, err
	}
	defer vm.close()
	if err := vm.resolveIsolate(); err != nil {
		return nil, err
	}
	return vm.dumpRenderTree(dpr)
}
