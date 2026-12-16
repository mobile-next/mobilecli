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

// deviceInFront returns a device whose DeviceServer has the given app in front,
// showing one label, and records every method the server is asked for.
func deviceInFront(t *testing.T, app foregroundPackage, methods *[]string) *AndroidDevice {
	t.Helper()
	foreground, err := json.Marshal(app)
	require.NoError(t, err)
	results := map[string]string{
		"device.apps.foreground": string(foreground),
		"device.dump.ui": `{"hierarchy":[{"class":"android.widget.TextView","text":"Hello","enabled":true,"visible":true,` +
			`"rect":{"x":0,"y":0,"width":100,"height":50}}]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		*methods = append(*methods, req.Method)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":` + results[req.Method] + `}`))
	}))
	t.Cleanup(server.Close)
	return &AndroidDevice{id: "no-such-device", serverPort: tcpPort(t, server.Listener.Addr())}
}

// The app is asked for before the tree is read: the Flutter check can take
// seconds, and a tree read before it would be out of date.
func assertOnlyAskedForTheAppAndThenTheTree(t *testing.T, device *AndroidDevice, methods *[]string) {
	t.Helper()
	elements, err := device.DumpSource(DumpOptions{})

	require.NoError(t, err)
	require.Len(t, elements, 1)
	assert.Equal(t, "Hello", *elements[0].Text)
	assert.Equal(t, []string{"device.apps.foreground", "device.dump.ui"}, *methods)
}

func TestDumpSourceOfAReleaseAppSkipsTheFlutterCheck(t *testing.T) {
	var methods []string
	device := deviceInFront(t, foregroundPackage{Name: "com.example.app", InstalledAt: 1700000000000}, &methods)

	assertOnlyAskedForTheAppAndThenTheTree(t, device, &methods)
}

func TestDumpSourceOfADebuggableAppKnownNotToBeFlutterSkipsTheFlutterCheck(t *testing.T) {
	var methods []string
	app := foregroundPackage{Name: "com.example.app", Debuggable: true, InstalledAt: 1700000000000}
	device := deviceInFront(t, app, &methods)
	device.rememberNotFlutter(app)

	assertOnlyAskedForTheAppAndThenTheTree(t, device, &methods)
}

// A new build of the app, installed with mobilecli or not, may be Flutter where
// the old build was not.
func TestNotFlutterOnlyHoldsForTheBuildThatSaidSo(t *testing.T) {
	device := &AndroidDevice{id: "no-such-device"}
	device.rememberNotFlutter(foregroundPackage{Name: "com.example.app", InstalledAt: 1700000000000})

	assert.True(t, device.isKnownNotFlutter(foregroundPackage{Name: "com.example.app", InstalledAt: 1700000000000}))
	assert.False(t, device.isKnownNotFlutter(foregroundPackage{Name: "com.example.app", InstalledAt: 1700000099999}))
	assert.False(t, device.isKnownNotFlutter(foregroundPackage{Name: "com.example.other", InstalledAt: 1700000000000}))
}

func TestNotFlutterIsNotRememberedWithoutAnInstallTime(t *testing.T) {
	device := &AndroidDevice{id: "no-such-device"}
	device.rememberNotFlutter(foregroundPackage{Name: "com.example.app"})

	assert.False(t, device.isKnownNotFlutter(foregroundPackage{Name: "com.example.app"}))
}
