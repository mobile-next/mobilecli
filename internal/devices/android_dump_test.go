package devices

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDeviceServer answers device.dump.ui with one labeled node in the given
// package and records every method it is asked for.
func fakeDeviceServer(t *testing.T, pkg string, methods *[]string) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		*methods = append(*methods, req.Method)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":{"package":"` + pkg + `","packageUpdated":1700000000000,"hierarchy":[` +
			`{"class":"android.widget.TextView","text":"Hello","enabled":true,"visible":true,` +
			`"rect":{"x":0,"y":0,"width":100,"height":50}}]}}`))
	}))
	t.Cleanup(server.Close)
	return tcpPort(t, server.Listener.Addr())
}

func TestDumpUiNodesKeepsTheForegroundPackageOfTheDump(t *testing.T) {
	var methods []string
	device := &AndroidDevice{id: "no-such-device", serverPort: fakeDeviceServer(t, "com.example.app", &methods)}

	hierarchy, err := device.dumpUiNodes(DumpOptions{})

	require.NoError(t, err)
	assert.Equal(t, "com.example.app", hierarchy.Package)
	assert.Equal(t, int64(1700000000000), hierarchy.PackageUpdated)
	assert.Len(t, hierarchy.Hierarchy, 1)
}

// An app known not to be a debuggable Flutter app is dumped with the one call
// to the DeviceServer, without the adb round trips of the Flutter check.
func TestDumpSourceOfAnAppKnownNotToBeFlutterIsOneServerCall(t *testing.T) {
	var methods []string
	device := &AndroidDevice{id: "no-such-device", serverPort: fakeDeviceServer(t, "com.example.app", &methods)}
	device.rememberNotFlutter("com.example.app", 1700000000000)

	elements, err := device.DumpSource(DumpOptions{})

	require.NoError(t, err)
	require.Len(t, elements, 1)
	assert.Equal(t, "Hello", *elements[0].Text)
	assert.Equal(t, []string{"device.dump.ui"}, methods)
}

// A new build of the app, even one installed without mobilecli (gradle, adb),
// may be debuggable or Flutter where the old build was not.
func TestFlutterVerdictOnlyHoldsForTheInstallItWasCheckedIn(t *testing.T) {
	device := &AndroidDevice{id: "no-such-device"}
	device.rememberNotFlutter("com.example.app", 1700000000000)

	assert.True(t, device.isKnownNotFlutter("com.example.app", 1700000000000))
	assert.False(t, device.isKnownNotFlutter("com.example.app", 1700000099999))
	assert.False(t, device.isKnownNotFlutter("com.example.other", 1700000000000))
}

func TestFlutterVerdictsAreForgottenWhenAppsChange(t *testing.T) {
	device := &AndroidDevice{id: "no-such-device"}
	device.rememberNotFlutter("com.example.app", 1700000000000)
	require.True(t, device.isKnownNotFlutter("com.example.app", 1700000000000))

	device.forgetFlutterVerdicts()

	assert.False(t, device.isKnownNotFlutter("com.example.app", 1700000000000))
}

// Without an install time a reinstall of the app could not be told apart, so
// nothing is remembered and the app is checked on every dump.
func TestFlutterVerdictIsNotRememberedWithoutAnInstallTime(t *testing.T) {
	device := &AndroidDevice{id: "no-such-device"}
	device.rememberNotFlutter("com.example.app", 0)

	assert.False(t, device.isKnownNotFlutter("com.example.app", 0))
}

// Only run-as refusing the app is a verdict on it; a failed adb call is not.
func TestOnlyARunAsRefusalCountsAsNotDebuggable(t *testing.T) {
	// as printed by run-as on Android 17 (API 37)
	assert.True(t, isRunAsRefusal("run-as: package not debuggable: com.wdiodemoapp\n"))
	assert.True(t, isRunAsRefusal("run-as: package not an application: com.android.settings\n"))
	// older Android releases
	assert.True(t, isRunAsRefusal("run-as: Package 'com.example.app' is not debuggable\n"))

	assert.False(t, isRunAsRefusal("adb: device 'emulator-5554' not found\n"))
	assert.False(t, isRunAsRefusal("error: closed\n"))
	assert.False(t, isRunAsRefusal("run-as: unknown package: com.example.app\n"))
	assert.False(t, isRunAsRefusal(""))
}
