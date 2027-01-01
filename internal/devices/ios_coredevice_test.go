package devices

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/utils"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

// fixtures are real `xcrun devicectl ... --json-output` documents from an
// iPhone 15 Pro on iOS 27.2.1 (devicectl 651.32), trimmed to a few entries.
func devicectlResult(t *testing.T, name string) json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "coredevice", name))
	if err != nil {
		t.Fatal(err)
	}
	result, err := parseDevicectlOutput(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func TestParseDevicectlDevicesKeepsOnlyPhysicalDevices(t *testing.T) {
	found, err := parseDevicectlDevices(devicectlResult(t, "list-devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []coreDevice{{
		UDID:        "00008130-000A1B2C3D4E5F60",
		Name:        "iPhone",
		OSVersion:   "27.2.1",
		ProductType: "iPhone16,1",
		TunnelIP:    "fd00:1111:2222::1",
	}}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("got %+v, want %+v", found, want)
	}
}

func TestParseDevicectlDevicesSkipsUnavailableTunnels(t *testing.T) {
	result := json.RawMessage(`{"devices":[
		{"hardwareProperties":{"udid":"A","reality":"physical"},"connectionProperties":{"tunnelState":"unavailable"}},
		{"hardwareProperties":{"udid":"B","reality":"physical"},"connectionProperties":{"tunnelState":"disconnected"}}]}`)
	found, err := parseDevicectlDevices(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].UDID != "B" || found[0].TunnelIP != "" {
		t.Fatalf("got %+v, want only B with no tunnel address yet", found)
	}
}

func TestParseDevicectlTunnelIP(t *testing.T) {
	ip, err := parseDevicectlTunnelIP(devicectlResult(t, "device-details.json"))
	if err != nil {
		t.Fatal(err)
	}
	if ip != "fd00:1111:2222::1" {
		t.Fatalf("got %q", ip)
	}

	_, err = parseDevicectlTunnelIP(json.RawMessage(`{"connectionProperties":{"tunnelState":"disconnected"}}`))
	if err == nil || !strings.Contains(err.Error(), `"disconnected"`) {
		t.Fatalf("want an error naming the tunnel state, got %v", err)
	}
}

func TestParseDevicectlOutputReturnsDevicectlError(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "coredevice", "device-not-found.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = parseDevicectlOutput(data)
	if err == nil || err.Error() != "The specified device was not found. (Name: 00000000-BAD)" {
		t.Fatalf("got %v", err)
	}
}

func TestDevicectlRedactsOverlappingValues(t *testing.T) {
	const env = `{"A":"alpha","B":"alpha-middle-omega","C":"omega","D":"a\"b","EMPTY":""}`
	for _, echo := range []string{env, "alpha", "alpha-middle-omega", "omega", `a"b`, `a\"b`} {
		if got := redactDevicectlDetail("echo: "+echo, env); got != "echo: [redacted]" {
			t.Errorf("unexpected redaction %q", got)
		}
	}
}

func TestCoreDeviceLaunchDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX xcrun stub")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const stub = `#!/bin/sh
printf '%s\n' "$@" > "$ARGS_FILE"
printf '%s' "$OUTPUT"
printf 'launch failed: %s\n' "$*" >&2
exit "$STATUS"
`
	if err := os.WriteFile(filepath.Join(dir, "xcrun"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(dir, "args")
	t.Setenv("ARGS_FILE", argsFile)
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	defer utils.SetVerbose(utils.IsVerbose())
	log.SetOutput(&logs)
	utils.SetVerbose(true)

	const failure = `{"info":{"outcome":"failed"},"error":{"userInfo":{"NSLocalizedDescription":{"string":"device locked: sample-value"}}}}`
	for _, tc := range []struct{ status, output, reason string }{
		{"1", failure, "device locked"},
		{"0", failure, "device locked"},
		{"1", "", "launch failed"},
	} {
		t.Setenv("OUTPUT", tc.output)
		t.Setenv("STATUS", tc.status)
		logs.Reset()
		d := &IOSDevice{Udid: "phone"}
		opts := LaunchOptions{Env: map[string]string{"DEMO": "sample-value"}, Arguments: []string{"-flag"}}
		err := d.launchAppOverCoreDevice("example.app", opts)
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("want %q in error, got %v", tc.reason, err)
		}
		var exit *exec.ExitError
		if tc.status != "0" && !errors.As(err, &exit) {
			t.Fatalf("missing process error: %v", err)
		}
		if !strings.Contains(logs.String(), "device process launch") || strings.Contains(logs.String()+err.Error(), "sample-value") {
			t.Fatalf("unexpected diagnostics: %s / %v", logs.String(), err)
		}
		args, err := os.ReadFile(argsFile)
		if err != nil || !strings.Contains(string(args), "--environment-variables\n{\"DEMO\":\"sample-value\"}\nexample.app\n--json-output\n-\n-q\n--\n-flag\n") {
			t.Fatalf("xcrun received %q: %v", args, err)
		}
	}
}

func TestCoreDevicesToUse(t *testing.T) {
	found := []coreDevice{{UDID: "usb"}, {UDID: "wifi"}}
	onUSB := map[string]bool{"usb": true}

	if got := coreDevicesToUse(found, onUSB, false); len(got) != 1 || got[0].UDID != "wifi" {
		t.Fatalf("a device usbmuxd has on USB stays on usbmux, got %+v", got)
	}
	if got := coreDevicesToUse(found, onUSB, true); len(got) != 2 {
		t.Fatalf("forced coredevice takes every device, got %+v", got)
	}
}

func TestParseDevicectlApps(t *testing.T) {
	apps, err := parseDevicectlApps(devicectlResult(t, "device-apps.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings *devicectlApp
	for i := range apps {
		if apps[i].BundleIdentifier == "com.apple.Preferences" {
			settings = &apps[i]
		}
	}
	if len(apps) != 3 || settings == nil || settings.Name != "Settings" || settings.URL != "file:///Applications/Preferences.app/" {
		t.Fatalf("got %+v", apps)
	}
}

func TestAppProcessIDPicksTheMainExecutable(t *testing.T) {
	processes, err := parseDevicectlProcesses(devicectlResult(t, "device-processes.json"))
	if err != nil {
		t.Fatal(err)
	}
	apps, err := parseDevicectlApps(devicectlResult(t, "device-apps.json"))
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, app := range apps {
		urls[app.BundleIdentifier] = app.URL
	}

	// Notes runs with two extensions under PlugIns/
	if pid, ok := appProcessID(urls["com.apple.mobilenotes"], processes); !ok || pid != 34224 {
		t.Fatalf("got %d, %v", pid, ok)
	}
	if _, ok := appProcessID(urls["com.apple.Preferences"], processes); ok {
		t.Fatal("Settings is not running")
	}
}

func TestSaveIOSAgentRunnerOnlyOnMacOS(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MOBILECLI_HOME", home)
	ipa := filepath.Join(home, "runner.ipa")
	if runtime.GOOS != "darwin" {
		// USB installation must not need ditto, or even open the IPA here.
		t.Setenv("PATH", home)
		if err := SaveIOSAgentRunner("phone", ipa); err != nil {
			t.Fatal(err)
		}
		return
	}

	var data bytes.Buffer
	z := zip.NewWriter(&data)
	if _, err := z.Create("Payload/Runner.app/Info.plist"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ipa, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveIOSAgentRunner("phone", ipa); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents", "ios", "phone", "Runner.app", "Info.plist")); err != nil {
		t.Fatal(err)
	}
}

func TestDevicekitXctestrun(t *testing.T) {
	data, err := devicekitXctestrun("/agents/ios/X/devicekit-iosUITests-Runner.app", "team.com.mobilenext.devicekit-iosUITests.xctrunner")
	if err != nil {
		t.Fatal(err)
	}
	var run map[string]map[string]any
	if _, err := plist.Unmarshal(data, &run); err != nil {
		t.Fatal(err)
	}
	target := run["devicekit-iosUITests"]
	if target["TestHostPath"] != "/agents/ios/X/devicekit-iosUITests-Runner.app" ||
		target["TestBundlePath"] != "__TESTHOST__/PlugIns/devicekit-iosUITests.xctest" ||
		target["IsUITestBundle"] != true || target["TestTimeoutsEnabled"] != false {
		t.Fatalf("got %+v", target)
	}
}

func stubSlowTunnelLookup(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX xcrun stub")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	started := filepath.Join(dir, "started")
	t.Setenv("LOOKUP_STARTED", started)
	const stub = `#!/bin/sh
[ "$1 $2 $3 $4" = "devicectl device info details" ] || exit 1
: > "$LOOKUP_STARTED"
exec /bin/sleep 10
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "xcrun"), []byte(stub), 0o700))
	return started
}

func TestCoreDeviceCleanupCancelsTunnelLookup(t *testing.T) {
	started := stubSlowTunnelLookup(t)
	d := newCoreDeviceIOSDevice(coreDevice{UDID: "phone"})
	start := make(chan error, 1)
	go func() { start <- d.StartAgent(StartAgentConfig{}) }()
	require.Eventually(t, func() bool {
		_, err := os.Stat(started)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond, "tunnel lookup did not start")

	cleaned := make(chan error, 1)
	go func() { cleaned <- d.Cleanup() }()
	select {
	case err := <-cleaned:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup blocked on tunnel lookup")
	}
	select {
	case err := <-start:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("agent start did not return after cleanup")
	}
}

func TestDevicectlLookupDeadline(t *testing.T) {
	stubSlowTunnelLookup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := runDevicectlContext(ctx, "device", "info", "details", "--device", "phone")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestCoreDeviceReleaseInterruptsRunnerHealth(t *testing.T) {
	polling, finish := make(chan struct{}, 1), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polling <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-finish:
		}
	}))
	defer server.Close()
	defer close(finish)

	d := newCoreDeviceIOSDevice(coreDevice{UDID: "phone"})
	d.deviceKitClient = devicekit.NewDeviceKitClient(server.URL)
	result := make(chan error, 1)
	go func() { result <- d.waitForRunner("test.log") }()
	select {
	case <-polling:
	case <-time.After(5 * time.Second):
		t.Fatal("runner health check did not start")
	}
	d.coreDevice.release()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("waiting for health response after release")
	}
}

func TestCoreDeviceCleanupCancelsBackgroundAgent(t *testing.T) {
	for _, stalled := range []string{"device.apps.foreground", "device.io.button"} {
		t.Run(stalled, func(t *testing.T) {
			started, finish := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Method string
					Params struct{ Button string }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if req.Method == "device.io.button" && req.Params.Button != "home" {
					t.Errorf("unexpected button %q", req.Params.Button)
				}
				if req.Method == stalled {
					close(started)
					select {
					case <-r.Context().Done():
					case <-finish:
					}
					return
				}
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"bundleId":"test.runner"}}`)
			}))
			defer server.Close()
			defer close(finish)

			d := newCoreDeviceIOSDevice(coreDevice{UDID: "phone"})
			d.deviceKitClient = devicekit.NewDeviceKitClient(server.URL)
			go func() {
				d.coreDevice.lifecycle.Lock()
				defer d.coreDevice.lifecycle.Unlock()
				d.backgroundAgent(d.coreDevice.lifetime, "test.runner")
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("background request did not start")
			}

			cleaned := make(chan error, 1)
			go func() { cleaned <- d.Cleanup() }()
			select {
			case err := <-cleaned:
				require.NoError(t, err)
			case <-time.After(750 * time.Millisecond):
				t.Fatal("cleanup waited for the RPC or the one-second HOME delay")
			}
		})
	}
}

func TestCoreDeviceLaunchReturnsCanceledDuringBackgrounding(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX xcodebuild stub")
	}
	home := t.TempDir()
	t.Setenv("MOBILECLI_HOME", home)
	t.Setenv("PATH", home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "xcodebuild"), []byte("#!/bin/sh\nexec /bin/sleep 300\n"), 0o700))

	d := newCoreDeviceIOSDevice(coreDevice{UDID: "phone"})
	defer d.coreDevice.release()
	dir, err := iosAgentDir(d.Udid)
	require.NoError(t, err)
	app := filepath.Join(dir, "Runner.app")
	require.NoError(t, os.MkdirAll(app, 0o700))
	info, err := plist.Marshal(map[string]string{"CFBundleIdentifier": "test.runner"}, plist.XMLFormat)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(app, "Info.plist"), info, 0o600))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /rpc", func(_ http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Method != "device.apps.foreground" {
			t.Errorf("unexpected background request %q: %v", req.Method, err)
			return
		}
		// Only release once waitForRunner has accepted the health response.
		d.coreDevice.release()
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	d.deviceKitClient = devicekit.NewDeviceKitClient(server.URL)

	d.coreDevice.lifecycle.Lock()
	defer d.coreDevice.lifecycle.Unlock()
	defer func() {
		if cmd := d.coreDevice.runner; cmd != nil {
			_ = cmd.Process.Kill()
			<-d.coreDevice.exited
		}
	}()
	err = d.launchRunnerOverCoreDevice("127.0.0.1", StartAgentConfig{})
	require.ErrorIs(t, err, context.Canceled)
}

func TestCoreDeviceCleanupWaitsForRunnerExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses cat as a stand-in for xcodebuild")
	}
	shutdown := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shutdown <- struct{}{}
	}))
	defer server.Close()
	d := newCoreDeviceIOSDevice(coreDevice{UDID: "phone"})
	d.deviceKitClient = devicekit.NewDeviceKitClient(server.URL)
	cmd := exec.CommandContext(t.Context(), "cat")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d.coreDevice.trackRunner(cmd)

	done := make(chan error, 2)
	go func() { done <- d.Cleanup() }()
	select {
	case <-shutdown:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not receive shutdown")
	}
	go func() { done <- d.Cleanup() }()
	select {
	case <-done:
		t.Fatal("cleanup returned before the runner exited")
	case <-time.After(100 * time.Millisecond):
	}
	_ = input.Close()
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cleanup did not finish")
		}
	}
	if len(shutdown) != 0 {
		t.Fatal("more than one shutdown request")
	}
	if err := d.StartAgent(StartAgentConfig{}); err == nil || !strings.Contains(err.Error(), "released") {
		t.Fatalf("released device attempted to start another agent: %v", err)
	}
}

func TestDeviceKitReadDuringTunnelChange(t *testing.T) {
	d := realIPhoneWithNoKeyboardShowing(t)
	next := deviceKitReportingNoKeyboard(t)
	done := make(chan struct{})
	go func() {
		// Mirror useDeviceKitAt without binding a fixed port on the test host.
		d.mu.Lock()
		d.deviceKitClient = next
		d.mu.Unlock()
		close(done)
	}()
	visible, err := d.IsKeyboardVisible()
	<-done
	if err != nil || visible {
		t.Fatalf("keyboard visible = %v, error = %v", visible, err)
	}
}

func TestDeviceKitURLBracketsIPv6(t *testing.T) {
	if got := deviceKitURL("fd00:1111:2222::1"); got != "http://[fd00:1111:2222::1]:12004" {
		t.Fatalf("got %q", got)
	}
	if got := buildMjpegURL(deviceKitURL("fd14::1"), 30, 1); got != "http://[fd14::1]:12004/mjpeg?fps=30" {
		t.Fatalf("got %q", got)
	}
}

func TestCoreDeviceRefusesUsbmuxFeatures(t *testing.T) {
	d := newCoreDeviceIOSDevice(coreDevice{UDID: "X", TunnelIP: "fd14::1"})
	if d.Transport() != IOSTransportCoreDevice {
		t.Fatalf("got %s", d.Transport())
	}
	if _, err := d.getEnhancedDevice(); err == nil || !strings.Contains(err.Error(), "coredevice") {
		t.Fatalf("want a coredevice transport error, got %v", err)
	}
	if err := d.StreamLogs(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "device logs") {
		t.Fatalf("got %v", err)
	}
}

func TestTransportChanged(t *testing.T) {
	reached := func() bool { return true }
	unreached := func() bool { return false }
	cases := []struct {
		name    string
		current IOSTransport
		onUSB   bool
		reached func() bool
		want    bool
	}{
		{"coredevice back on USB", IOSTransportCoreDevice, true, reached, true},
		{"coredevice off USB", IOSTransportCoreDevice, false, unreached, false},
		{"usbmux on USB", IOSTransportUsbmux, true, reached, false},
		{"usbmux off USB, devicectl reaches it", IOSTransportUsbmux, false, reached, true},
		{"usbmux off USB, devicectl does not reach it", IOSTransportUsbmux, false, unreached, false},
	}
	for _, c := range cases {
		if got := transportChanged(c.current, c.onUSB, c.reached); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCoreDeviceRefusesWebviews(t *testing.T) {
	d := newCoreDeviceIOSDevice(coreDevice{UDID: "X", TunnelIP: "fd14::1"})
	_, err := d.ListWebViews()
	if err == nil || !strings.Contains(err.Error(), "webview control is not supported over the coredevice transport") {
		t.Fatalf("want a coredevice webview error, got %v", err)
	}
}

func TestWatchFFmpegProgressReportsTheFirstEncodedFrame(t *testing.T) {
	calls := 0
	watchFFmpegProgress(strings.NewReader("frame=0\nfps=0.00\nprogress=continue\nframe=0\nframe=12\nprogress=continue\nframe=40\nprogress=end\n"), func() { calls++ })
	if calls != 1 {
		t.Fatalf("got %d calls, want 1", calls)
	}
	watchFFmpegProgress(strings.NewReader("frame=0\nprogress=continue\nframe=0\nprogress=end\n"), func() { calls++ })
	if calls != 1 {
		t.Fatalf("a stream with no encoded frame reported one")
	}
}

func TestRecordingFirstFrameAtDeadline(t *testing.T) {
	// Either case can win the initial select. Only the stop after onLive
	// should interrupt the recording, even when the timer wins.
	for range 64 {
		live := make(chan struct{})
		close(live)
		deadline := make(chan time.Time, 1)
		deadline <- time.Now()
		stop := make(chan struct{})
		onLive := func() { close(stop) }
		interrupt := func() error {
			select {
			case <-stop:
				return nil
			default:
				return fmt.Errorf("interrupted before reporting the first frame")
			}
		}
		if err := waitForRecording(live, nil, deadline, nil, stop, 0, onLive, interrupt); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecordingStartupDeadlineWithoutFrames(t *testing.T) {
	deadline := make(chan time.Time, 1)
	deadline <- time.Now()
	stopped := false
	err := waitForRecording(make(chan struct{}), nil, deadline, nil, nil, 0,
		func() { t.Fatal("reported live without a frame") },
		func() error { stopped = true; return nil })
	if err != nil || !stopped {
		t.Fatalf("recording did not stop at the deadline: %v", err)
	}
}

// mjpegServer streams frames after the given delay, or none when frames is false.
func mjpegServer(t *testing.T, frames bool, delay time.Duration) *httptest.Server {
	t.Helper()
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewGray(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		flush := http.NewResponseController(w).Flush
		_ = flush()
		start := time.Now()
		for {
			if frames && time.Since(start) >= delay {
				_, _ = fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", frame.Len())
				_, _ = w.Write(frame.Bytes())
				_, _ = io.WriteString(w, "\r\n")
				_ = flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(33 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func recordFrom(t *testing.T, server *httptest.Server, timeLimit int, stop <-chan struct{}, onLive func()) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	d := newCoreDeviceIOSDevice(coreDevice{UDID: "X"})
	d.deviceKitClient = devicekit.NewDeviceKitClient(server.URL)
	output := filepath.Join(t.TempDir(), "recording.mp4")
	return output, d.ScreenRecord(output, timeLimit, stop, onLive)
}

func TestScreenRecordOverCoreDeviceIsLiveOnceFramesArrive(t *testing.T) {
	stop := make(chan struct{})
	live := make(chan struct{})
	go func() {
		select {
		case <-live:
		case <-time.After(20 * time.Second):
		}
		close(stop)
	}()
	output, err := recordFrom(t, mjpegServer(t, true, 0), 0, stop, func() { close(live) })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-live:
	default:
		t.Fatal("never reported live")
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		t.Fatalf("no recording written: %v", err)
	}
}

func TestScreenRecordOverCoreDeviceFailsWithoutFrames(t *testing.T) {
	stop := make(chan struct{})
	time.AfterFunc(2*time.Second, func() { close(stop) })
	wentLive := false
	_, err := recordFrom(t, mjpegServer(t, false, 0), 0, stop, func() { wentLive = true })
	if err == nil || wentLive {
		t.Fatalf("a stream that sent no frames recorded (err %v, live %v)", err, wentLive)
	}
}

func TestScreenRecordOverCoreDeviceTimesFromTheFirstFrame(t *testing.T) {
	live := false
	_, err := recordFrom(t, mjpegServer(t, true, 2*time.Second), 1, nil, func() { live = true })
	if err != nil || !live {
		t.Fatalf("a 1 s recording of a stream that starts after 2 s failed (err %v, live %v)", err, live)
	}
}

// stopFakeFFmpeg runs a stand-in for ffmpeg that reports an encoded frame and
// exits with the given status on SIGINT, then stops it as a recording would be.
func stopFakeFFmpeg(t *testing.T, exitOnInterrupt int) error {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in requires a POSIX shell and SIGINT")
	}
	script := filepath.Join(t.TempDir(), "ffmpeg")
	body := fmt.Sprintf("#!/bin/sh\ntrap 'exit %d' INT\necho frame=1\nwhile :; do sleep 0.05; done\n", exitOnInterrupt)
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd, live, done, err := startFFmpeg(script, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-live:
	case <-time.After(5 * time.Second):
		t.Fatal("the stand-in never reported a frame")
	}
	return stopFFmpeg(cmd, live, done, "test stream")
}

func TestStopFFmpegAcceptsTheExitAfterSIGINT(t *testing.T) {
	if err := stopFakeFFmpeg(t, 255); err != nil {
		t.Fatal(err)
	}
}

func TestStopFFmpegReportsAFailedFinish(t *testing.T) {
	if err := stopFakeFFmpeg(t, 1); err == nil {
		t.Fatal("a recording whose ffmpeg failed while finishing reported success")
	}
}
