package devices

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	frontAppLogHeader = "Timestamp               Ty Process[PID:TID]\n"
	settingsInFront   = "2026-12-16 14:23:21.363 Df SpringBoard[93361:10ae3f6] [com.apple.SpringBoard:Common] Front display did change: <SBApplication: 0x600003d39fe0; com.apple.Preferences>\n"
	safariInFront     = "2026-12-16 14:25:02.101 Df SpringBoard[93361:10ae3f6] [com.apple.SpringBoard:Common] Front display did change: <SBApplication: 0x600003d0e850; com.apple.mobilesafari>\n"
	homeScreenInFront = "2026-12-16 14:26:40.007 Df SpringBoard[93361:10ae3f6] [com.apple.SpringBoard:Common] Front display did change: (null)\n"
	unknownInFront    = "2026-12-16 14:27:10.512 Df SpringBoard[93361:10ae3f6] [com.apple.SpringBoard:Common] Front display did change: com.apple.Preferences\n"
)

func TestParseFrontApp(t *testing.T) {
	tests := []struct {
		name     string
		log      string
		expected string
		isLogged bool
	}{
		{"app in front", frontAppLogHeader + settingsInFront, "com.apple.Preferences", true},
		{"last change wins", frontAppLogHeader + settingsInFront + safariInFront, "com.apple.mobilesafari", true},
		{"home screen", frontAppLogHeader + settingsInFront + homeScreenInFront, "", true},
		{"no change logged", frontAppLogHeader, "", false},
		{"empty", "", "", false},
		// an older app must not be taken for the one in front
		{"unknown message after an app", frontAppLogHeader + settingsInFront + unknownInFront, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bundleID, isLogged := parseFrontApp(tt.log)

			assert.Equal(t, tt.expected, bundleID)
			assert.Equal(t, tt.isLogged, isLogged)
		})
	}
}

func TestIsAppInLaunchctlList(t *testing.T) {
	list := "PID\tStatus\tLabel\n" +
		"98448\t0\tUIKitApplication:com.apple.Preferences[af43][rb-legacy]\n" +
		"-\t9\tUIKitApplication:com.apple.mobilesafari[4881][rb-legacy]\n" +
		"93361\t0\tcom.apple.SpringBoard\n"

	assert.True(t, isAppInLaunchctlList(list, "com.apple.Preferences"))
	assert.False(t, isAppInLaunchctlList(list, "com.apple.mobilesafari"), "it has exited")
	assert.False(t, isAppInLaunchctlList(list, "com.apple.Pref"), "another bundle id that starts the same")
	assert.False(t, isAppInLaunchctlList(list, "com.apple.SpringBoard"), "not an app")
}
