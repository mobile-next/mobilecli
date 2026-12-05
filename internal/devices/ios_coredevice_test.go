package devices

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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
