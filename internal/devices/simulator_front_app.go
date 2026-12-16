package devices

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	frontAppLogTimeout   = 5 * time.Second
	frontAppLogPredicate = `subsystem == "com.apple.SpringBoard" AND eventMessage BEGINSWITH "Front display did change"`

	restoreFrontAppTimeout  = 3 * time.Second
	restoreFrontAppInterval = 100 * time.Millisecond
)

// springboard logs every change of the app in front. the last minute takes under a
// second to read and is enough for an app that was just opened; an hour takes a few
// seconds, and more on a simulator that logged a lot.
var frontAppLogWindows = []string{"1m", "1h"}

// an app is logged as <SBApplication: 0x600003d39fe0; com.apple.Preferences>, the
// home screen as (null)
var frontAppLogLine = regexp.MustCompile(`Front display did change: <SBApplication: 0x[0-9a-f]+; ([^\s>]+)>`)

// parseFrontApp returns the bundle id of the app in front according to the last
// change in springboard's log, or "" when that is the home screen or not readable.
// isLogged is false when the log has no change at all.
func parseFrontApp(log string) (bundleID string, isLogged bool) {
	lastChange := ""
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "Front display did change: ") {
			lastChange = line
		}
	}
	if lastChange == "" {
		return "", false
	}

	match := frontAppLogLine.FindStringSubmatch(lastChange)
	if match == nil {
		return "", true
	}
	return match[1], true
}

// frontAppWithoutAgent returns the bundle id of the app in front without the help
// of the agent, or "" when it is the home screen or cannot be told.
func (s *SimulatorDevice) frontAppWithoutAgent() string {
	ctx, cancel := context.WithTimeout(context.Background(), frontAppLogTimeout)
	defer cancel()

	for _, window := range frontAppLogWindows {
		cmd := exec.CommandContext(ctx, "xcrun", "simctl", "spawn", s.UDID, "log", "show",
			"--last", window, "--style", "compact", "--predicate", frontAppLogPredicate)
		// a child that outlives the killed xcrun would keep the output open
		cmd.WaitDelay = time.Second
		output, err := cmd.Output()
		if err != nil {
			utils.Verbose("cannot tell which app is in front: %v", err)
			return ""
		}
		if bundleID, isLogged := parseFrontApp(string(output)); isLogged {
			return bundleID
		}
	}
	return ""
}

// restoreFrontApp brings an app back that launching the agent moved to the
// background. Best effort: when it fails, the home screen stays in front.
func (s *SimulatorDevice) restoreFrontApp(bundleID string) {
	if bundleID == "" || strings.HasSuffix(bundleID, agentRunnerBundleID) {
		return
	}

	// launching an app that is not running anymore would start it again
	list, err := runSimctl("spawn", s.UDID, "launchctl", "list")
	if err != nil || !isAppInLaunchctlList(string(list), bundleID) {
		utils.Verbose("not bringing %s back to the front, it is not running: %v", bundleID, err)
		return
	}

	if _, err := runSimctl("launch", s.UDID, bundleID); err != nil {
		utils.Verbose("failed to bring %s back to the front: %v", bundleID, err)
		return
	}

	deadline := time.Now().Add(restoreFrontAppTimeout)
	for time.Now().Before(deadline) {
		activeApp, err := s.deviceKitClient.GetActiveAppIdentity()
		if err == nil && activeApp.BundleID == bundleID {
			return
		}
		time.Sleep(restoreFrontAppInterval)
	}
	utils.Verbose("%s did not come back to the front within %s", bundleID, restoreFrontAppTimeout)
}

// isAppInLaunchctlList reports whether `launchctl list` has the app with a pid. An
// app is listed as UIKitApplication:<bundle id>[<instance>], after its pid and its
// last exit status; the pid is "-" when it does not run.
func isAppInLaunchctlList(list, bundleID string) bool {
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] != "-" && strings.HasPrefix(fields[2], "UIKitApplication:"+bundleID+"[") {
			return true
		}
	}
	return false
}
