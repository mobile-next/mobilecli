package devices

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestParseAppsInFront(t *testing.T) {
	const (
		settings     = "40197  47 /Runtimes/iOS 18.3.simruntime/Preferences.app/Preferences SIMULATOR_UDID=ABC-123 XPC_SERVICE_NAME=UIKitApplication:com.apple.Preferences[87cf][rb-legacy] HOME=/x\n"
		safari       = "76377  53 /Runtimes/iOS 18.3.simruntime/MobileSafari.app/MobileSafari XPC_SERVICE_NAME=UIKitApplication:com.apple.mobilesafari[4881][rb-legacy] SIMULATOR_UDID=ABC-123\n"
		inBackground = " 1637  46 /Runtimes/iOS 18.3.simruntime/Maps.app/Maps SIMULATOR_UDID=ABC-123 XPC_SERVICE_NAME=UIKitApplication:com.apple.Maps[3fa6][rb-legacy]\n"
		otherDevice  = "  324  47 /Runtimes/iOS 18.3.simruntime/Maps.app/Maps SIMULATOR_UDID=DEF-456 XPC_SERVICE_NAME=UIKitApplication:com.apple.Maps[11aa][rb-legacy]\n"
		notAnApp     = "93361  47 /Runtimes/iOS 18.3.simruntime/SpringBoard.app/SpringBoard SIMULATOR_UDID=ABC-123 XPC_SERVICE_NAME=com.apple.SpringBoard\n"
		hostProcess  = "    1  47 /sbin/launchd\n"
	)
	settingsApp := simulatorApp{bundleID: "com.apple.Preferences", pid: 40197}
	safariApp := simulatorApp{bundleID: "com.apple.mobilesafari", pid: 76377}

	tests := []struct {
		name     string
		psOutput string
		expected []simulatorApp
	}{
		{"app in front", hostProcess + notAnApp + settings, []simulatorApp{settingsApp}},
		{"higher than needed", safari, []simulatorApp{safariApp}},
		{"another app works in the background", inBackground + settings, []simulatorApp{settingsApp}},
		{"another simulator", otherDevice + settings, []simulatorApp{settingsApp}},
		{"just switched", settings + safari, []simulatorApp{settingsApp, safariApp}},
		{"none in front", hostProcess + notAnApp + inBackground + otherDevice, nil},
		{"empty", "", nil},
		{"malformed", "ps: illegal argument\n", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, parseAppsInFront(tt.psOutput, "ABC-123"))
		})
	}
}

func TestAppsInBoth(t *testing.T) {
	settings := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	safari := simulatorApp{bundleID: "com.apple.mobilesafari", pid: 20}
	restartedSafari := simulatorApp{bundleID: "com.apple.mobilesafari", pid: 30}

	assert.Equal(t, []simulatorApp{settings}, appsInBoth([]simulatorApp{settings, safari}, []simulatorApp{settings}))
	assert.Empty(t, appsInBoth([]simulatorApp{safari}, []simulatorApp{restartedSafari}))
	assert.Empty(t, appsInBoth(nil, []simulatorApp{settings}))
}

func TestFrontAppIsNotSettledRightAfterGoingToTheHomeScreen(t *testing.T) {
	justLeft := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	widgets := simulatorApp{bundleID: homeScreenWidgetRenderer, pid: 30}

	// settling here would bring the app back that was just left
	assert.False(t, isFrontAppSettled([]simulatorApp{justLeft, widgets}, frontAppMinSamples))
	assert.True(t, isFrontAppSettled([]simulatorApp{widgets}, frontAppMinSamples))

	assert.True(t, isFrontAppSettled([]simulatorApp{justLeft}, frontAppMinSamples))
	assert.False(t, isFrontAppSettled([]simulatorApp{justLeft}, frontAppMinSamples-1))
}

func TestAppLeftForTheHomeScreenWhileSamplingIsNotInFront(t *testing.T) {
	justLeft := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	widgets := simulatorApp{bundleID: homeScreenWidgetRenderer, pid: 30}
	samples := [][]simulatorApp{{justLeft}, {justLeft, widgets}, {widgets}}

	taken := 0
	candidates, err := sampleAppsInFront(func() ([]simulatorApp, error) {
		taken++
		return samples[min(taken, len(samples))-1], nil
	}, fakeClock())

	assert.NoError(t, err)
	assert.Nil(t, pickFrontApp(candidates))
	assert.Equal(t, len(samples), taken)
}

func TestAppThatStaysInFrontIsFoundWithTheFewestSamples(t *testing.T) {
	settings := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}

	taken := 0
	candidates, err := sampleAppsInFront(func() ([]simulatorApp, error) {
		taken++
		return []simulatorApp{settings}, nil
	}, fakeClock())

	assert.NoError(t, err)
	assert.Equal(t, &settings, pickFrontApp(candidates))
	assert.Equal(t, frontAppMinSamples, taken)
}

// fakeClock moves only when the sampler sleeps, so a test does not depend on how fast
// the machine runs it.
func fakeClock() sampleClock {
	now := time.Unix(0, 0)
	return sampleClock{
		now:   func() time.Time { return now },
		sleep: func(d time.Duration) { now = now.Add(d) },
	}
}

func TestSamplingStopsWhenNoAppCanBeBroughtBack(t *testing.T) {
	widgets := simulatorApp{bundleID: homeScreenWidgetRenderer, pid: 30}
	opened := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}

	// an app opened after the first sample is not a candidate, and the widget renderer
	// is never the answer
	taken := 0
	candidates, err := sampleAppsInFront(func() ([]simulatorApp, error) {
		taken++
		if taken == 1 {
			return []simulatorApp{widgets}, nil
		}
		return []simulatorApp{widgets, opened}, nil
	}, fakeClock())

	assert.NoError(t, err)
	assert.Nil(t, pickFrontApp(candidates))
	assert.Equal(t, frontAppMinSamples, taken)
}

func TestSamplingEndsWhenItsTimeIsUp(t *testing.T) {
	justLeft := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	widgets := simulatorApp{bundleID: homeScreenWidgetRenderer, pid: 30}

	taken := 0
	candidates, err := sampleAppsInFront(func() ([]simulatorApp, error) {
		taken++
		return []simulatorApp{justLeft, widgets}, nil
	}, fakeClock())

	assert.NoError(t, err)
	assert.Equal(t, &justLeft, pickFrontApp(candidates))
	// one sample, then one more after each interval until the time is up
	intervals := (frontAppSampleTime + frontAppSampleInterval - 1) / frontAppSampleInterval
	assert.Equal(t, 1+int(intervals), taken)
}

func TestPickFrontApp(t *testing.T) {
	settings := simulatorApp{bundleID: "com.apple.Preferences", pid: 10}
	safari := simulatorApp{bundleID: "com.apple.mobilesafari", pid: 20}
	widgets := simulatorApp{bundleID: homeScreenWidgetRenderer, pid: 30}
	agent := simulatorApp{bundleID: agentRunnerBundleID, pid: 40}

	assert.Equal(t, &settings, pickFrontApp([]simulatorApp{settings}))
	assert.Equal(t, &settings, pickFrontApp([]simulatorApp{widgets, settings}), "opened from the home screen")
	assert.Nil(t, pickFrontApp([]simulatorApp{widgets}), "home screen")
	assert.Nil(t, pickFrontApp([]simulatorApp{agent}))
	assert.Nil(t, pickFrontApp([]simulatorApp{settings, safari}))
	assert.Nil(t, pickFrontApp(nil))
}
