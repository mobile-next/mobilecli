package devices

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	// apps of a simulator are processes of the host. the one in front runs at this
	// priority or above, one that works in the background stays below it
	frontAppPriority = 47

	// draws the widgets of the home screen, and is in front when the home screen is
	homeScreenWidgetRenderer = "com.apple.chrono.WidgetRenderer-Default"

	// an app that just left the front can keep its priority for a moment, so only an
	// app that is in front in every sample counts
	frontAppMinSamples     = 3
	frontAppMaxSamples     = 6
	frontAppSampleInterval = 100 * time.Millisecond

	// simctl answers within a second, these are for when it hangs
	findFrontAppTimeout    = 2 * time.Second
	restoreFrontAppTimeout = 2 * time.Second

	// the agent sees an app in front up to about 0.1s after its priority went up
	frontAppSettleTime = 200 * time.Millisecond
)

// simulatorApp is an app that runs on a simulator. its pid is a pid of the host.
type simulatorApp struct {
	bundleID string
	pid      int
}

// parseRunningApps returns the apps in the output of `launchctl list`. An app is
// listed as UIKitApplication:<bundle id>[<instance>], after its pid and its last
// exit status. The pid is "-" when it does not run.
func parseRunningApps(list string) []simulatorApp {
	var apps []simulatorApp
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		label, isApp := strings.CutPrefix(fields[2], "UIKitApplication:")
		bundleID, _, hasInstance := strings.Cut(label, "[")
		pid, err := strconv.Atoi(fields[0])
		if isApp && hasInstance && err == nil {
			apps = append(apps, simulatorApp{bundleID: bundleID, pid: pid})
		}
	}
	return apps
}

// appsInFront returns the apps that have the priority of an app in front, according
// to the output of `ps -o pid=,pri=`.
func appsInFront(apps []simulatorApp, priorities string) []simulatorApp {
	inFront := map[int]bool{}
	for _, line := range strings.Split(priorities, "\n") {
		var pid, priority int
		if _, err := fmt.Sscan(line, &pid, &priority); err == nil && priority >= frontAppPriority {
			inFront[pid] = true
		}
	}

	var result []simulatorApp
	for _, app := range apps {
		if inFront[app.pid] {
			result = append(result, app)
		}
	}
	return result
}

// findFrontApp returns the app in front without the help of the agent, or nil when
// it is the home screen or cannot be told.
func (s *SimulatorDevice) findFrontApp() *simulatorApp {
	ctx, cancel := context.WithTimeout(context.Background(), findFrontAppTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "xcrun", "simctl", "spawn", s.UDID, "launchctl", "list")
	// a child that outlives the killed xcrun would keep the output open
	cmd.WaitDelay = frontAppSampleInterval
	list, err := cmd.Output()
	if err != nil {
		utils.Verbose("cannot tell which app is in front: %v", err)
		return nil
	}

	apps := parseRunningApps(string(list))
	for sample := 1; sample <= frontAppMaxSamples && len(apps) > 0; sample++ {
		if len(apps) == 1 && sample > frontAppMinSamples {
			break
		}
		if sample > 1 {
			time.Sleep(frontAppSampleInterval)
		}
		apps = appsInFront(apps, hostPriorities(ctx, apps))
	}

	if len(apps) != 1 {
		utils.Verbose("cannot tell which app is in front: %d candidates", len(apps))
		return nil
	}
	if apps[0].bundleID == homeScreenWidgetRenderer || strings.HasSuffix(apps[0].bundleID, agentRunnerBundleID) {
		return nil
	}
	return &apps[0]
}

// hostPriorities returns a line with the pid and the priority of every app that
// still runs.
func hostPriorities(ctx context.Context, apps []simulatorApp) string {
	pids := make([]string, 0, len(apps))
	for _, app := range apps {
		pids = append(pids, strconv.Itoa(app.pid))
	}
	// ps fails when none of them runs anymore, which leaves no lines
	output, _ := exec.CommandContext(ctx, "ps", "-o", "pid=,pri=", "-p", strings.Join(pids, ",")).Output()
	return string(output)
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

	waitingFor := []simulatorApp{*app}
	for len(appsInFront(waitingFor, hostPriorities(ctx, waitingFor))) == 0 {
		if ctx.Err() != nil {
			utils.Verbose("%s did not come back to the front within %s", app.bundleID, restoreFrontAppTimeout)
			return
		}
		time.Sleep(frontAppSampleInterval)
	}
	time.Sleep(frontAppSettleTime)
}
