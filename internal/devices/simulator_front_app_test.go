package devices

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseRunningApps(t *testing.T) {
	list := "PID\tStatus\tLabel\n" +
		"98448\t0\tUIKitApplication:com.apple.Preferences[af43][rb-legacy]\n" +
		"-\t9\tUIKitApplication:com.apple.mobilesafari[4881][rb-legacy]\n" +
		"93361\t0\tcom.apple.SpringBoard\n" +
		"94166\t0\tUIKitApplication:com.apple.chrono.WidgetRenderer-Default[3fa6][rb-legacy]\n" +
		"not a process\n"

	assert.Equal(t, []simulatorApp{
		{bundleID: "com.apple.Preferences", pid: 98448},
		{bundleID: "com.apple.chrono.WidgetRenderer-Default", pid: 94166},
	}, parseRunningApps(list))
	assert.Empty(t, parseRunningApps(""))
}

func TestAppsInFront(t *testing.T) {
	settings := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	safari := simulatorApp{bundleID: "com.apple.mobilesafari", pid: 20}
	apps := []simulatorApp{settings, safari}

	tests := []struct {
		name       string
		priorities string
		expected   []simulatorApp
	}{
		{"one in front", "   10  47\n   20   4\n", []simulatorApp{settings}},
		{"higher than needed", "   10   4\n   20  53\n", []simulatorApp{safari}},
		{"one works in the background", "   10  47\n   20  46\n", []simulatorApp{settings}},
		{"none in front", "   10   4\n   20  31\n", nil},
		{"just switched", "   10  47\n   20  47\n", []simulatorApp{settings, safari}},
		{"one has exited", "   20  47\n", []simulatorApp{safari}},
		{"empty", "", nil},
		{"malformed", "ps: illegal argument\n", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, appsInFront(apps, tt.priorities))
		})
	}
}
