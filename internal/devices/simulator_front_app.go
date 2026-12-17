package devices

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	// apps of a simulator are processes of the host. the one in front runs at this
	// priority or above: it is BASEPRI_FOREGROUND of the macOS kernel (osfmk/kern/sched.h
	// in xnu). BASEPRI_BACKGROUND, the most an app in the background gets, is 46. this is
	// not an API, but it held on iOS 17.0, 18.3, 26.5 and 27.2 simulators
	frontAppPriority = 47

	// draws the widgets of the home screen. it is in front when the home screen is,
	// and can stay so for a few seconds after an app was opened
	homeScreenWidgetRenderer = "com.apple.chrono.WidgetRenderer-Default"

	// an app that just left the front keeps its priority for up to a second, so only
	// an app that is in front in every sample counts
	frontAppMinSamples     = 2
	frontAppSampleInterval = 200 * time.Millisecond
	frontAppSampleTime     = 1500 * time.Millisecond

	findFrontAppTimeout    = 3 * time.Second
	restoreFrontAppTimeout = 3 * time.Second

	// the agent sees an app in front up to about 0.1s after its priority went up
	frontAppSettleTime = 200 * time.Millisecond
)

// simulatorApp is an app that runs on a simulator, with its pid on the host.
type simulatorApp struct {
	bundleID string
	pid      int
}

// parseAppsInFront returns the apps of a simulator that have the priority of an app
// in front, from the output of `ps -o pid=,pri=,command= -E`. An app has its bundle
// id in its environment: XPC_SERVICE_NAME=UIKitApplication:<bundle id>[<instance>]
func parseAppsInFront(psOutput, udid string) []simulatorApp {
	var apps []simulatorApp
	for _, line := range strings.Split(psOutput, "\n") {
		var pid, priority int
		if _, err := fmt.Sscan(line, &pid, &priority); err != nil || priority < frontAppPriority {
			continue
		}
		if processUDID, err := extractEnvValue(line, "SIMULATOR_UDID"); err != nil || processUDID != udid {
			continue
		}
		service, err := extractEnvValue(line, "XPC_SERVICE_NAME")
		if err != nil {
			continue
		}
		if label, isApp := strings.CutPrefix(service, "UIKitApplication:"); isApp {
			bundleID, _, _ := strings.Cut(label, "[")
			apps = append(apps, simulatorApp{bundleID: bundleID, pid: pid})
		}
	}
	return apps
}

func (s *SimulatorDevice) listAppsInFront(ctx context.Context) ([]simulatorApp, error) {
	output, err := exec.CommandContext(ctx, "/bin/ps", "-o", "pid=,pri=,command=", "-E", "-ww", "-e").Output()
	if err != nil {
		return nil, fmt.Errorf("failed to run ps command: %w", err)
	}
	return parseAppsInFront(string(output), s.UDID), nil
}

// findFrontApp returns the app in front without the help of the agent, or nil when
// it is the home screen or cannot be told.
func (s *SimulatorDevice) findFrontApp() *simulatorApp {
	ctx, cancel := context.WithTimeout(context.Background(), findFrontAppTimeout)
	defer cancel()

	candidates, err := sampleAppsInFront(func() ([]simulatorApp, error) {
		return s.listAppsInFront(ctx)
	}, wallClock)
	if err != nil {
		utils.Verbose("cannot tell which app is in front: %v", err)
		return nil
	}
	return pickFrontApp(candidates)
}

// sampleClock is the time sampleAppsInFront goes by, so that tests run it without waiting.
type sampleClock struct {
	now   func() time.Time
	sleep func(time.Duration)
}

var wallClock = sampleClock{now: time.Now, sleep: time.Sleep}

// sampleAppsInFront returns the apps that are in front in every sample, taken until
// the answer is settled or the time for it is up.
func sampleAppsInFront(listAppsInFront func() ([]simulatorApp, error), clock sampleClock) ([]simulatorApp, error) {
	var candidates []simulatorApp
	startedAt := clock.now()
	for sample := 1; ; sample++ {
		inFront, err := listAppsInFront()
		if err != nil {
			return nil, err
		}
		if sample == 1 {
			candidates = inFront
		} else {
			candidates = appsInBoth(candidates, inFront)
		}
		// by what is in front now: an app that came up since the first sample is not a
		// candidate, but it shows that the screen is changing
		if isFrontAppSettled(inFront, sample) || clock.now().Sub(startedAt) >= frontAppSampleTime {
			return candidates, nil
		}
		// a sample can only take candidates away, so once none could be brought back,
		// more samples would not change the answer
		if sample >= frontAppMinSamples && len(restorableApps(candidates)) == 0 {
			return candidates, nil
		}
		clock.sleep(frontAppSampleInterval)
	}
}

// isFrontAppSettled reports whether more samples would not change the answer. The widget
// renderer counts here, although it is never the answer: next to one app
// it means that the app was just opened, or that it was just left for the home screen.
// Only time tells which, as an app that was left drops out within a second.
func isFrontAppSettled(inFront []simulatorApp, samples int) bool {
	return len(inFront) <= 1 && samples >= frontAppMinSamples
}

// pickFrontApp returns the app among the candidates that is in front, or nil when
// that is the home screen or when there is more than one.
func pickFrontApp(candidates []simulatorApp) *simulatorApp {
	apps := restorableApps(candidates)
	if len(apps) != 1 {
		utils.Verbose("no single app is in front: %v", apps)
		return nil
	}
	return &apps[0]
}

// restorableApps returns the candidates that could be brought back to the front: neither
// the home screen's widget renderer nor the agent itself.
func restorableApps(candidates []simulatorApp) []simulatorApp {
	return slices.DeleteFunc(slices.Clone(candidates), func(app simulatorApp) bool {
		return app.bundleID == homeScreenWidgetRenderer || strings.HasSuffix(app.bundleID, agentRunnerBundleID)
	})
}

func appsInBoth(a, b []simulatorApp) []simulatorApp {
	var both []simulatorApp
	for _, app := range a {
		if slices.Contains(b, app) {
			both = append(both, app)
		}
	}
	return both
}

// restoreFrontApp brings an app back that launching the agent moved to the
// background. Best effort: when it fails, the home screen stays in front.
func (s *SimulatorDevice) restoreFrontApp(app *simulatorApp) {
	// launching an app that is not running anymore would start it again
	if app == nil || !utils.ProcessExists(app.pid) {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), restoreFrontAppTimeout)
	defer cancel()

	if err := exec.CommandContext(ctx, "xcrun", "simctl", "launch", s.UDID, app.bundleID).Run(); err != nil {
		utils.Verbose("failed to bring %s back to the front: %v", app.bundleID, err)
		return
	}

	// not through the agent, which could hang for longer than the timeout
	for {
		inFront, err := s.listAppsInFront(ctx)
		if err != nil {
			utils.Verbose("%s did not come back to the front within %s: %v", app.bundleID, restoreFrontAppTimeout, err)
			return
		}
		if slices.Contains(inFront, *app) {
			time.Sleep(frontAppSettleTime)
			return
		}
		time.Sleep(frontAppSampleInterval)
	}
}
