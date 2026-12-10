package devices

import (
	"os"
	"path/filepath"
	"testing"
)

const thisUDID = "4EBD52C1-C43E-4822-8654-D932AA635D3B"

func writeReport(t *testing.T, dir, name, header, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(header+"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCrashReportIsForSimulatorMatchesOnlyThisSimulator(t *testing.T) {
	dir := t.TempDir()

	// a crash from this simulator: is_simulated + this device's coalition
	sim := writeReport(t, dir, "MobileSafari.ips",
		`{"is_simulated":1,"app_name":"MobileSafari","bug_type":"309"}`,
		`{"coalitionName":"com.apple.CoreSimulator.SimDevice.`+thisUDID+`"}`)

	// a host process crash: no is_simulated
	host := writeReport(t, dir, "adb.ips",
		`{"app_name":"adb","bug_type":"309"}`,
		`{"coalitionName":"adb"}`)

	// a crash from a *different* simulator
	otherSim := writeReport(t, dir, "Other.ips",
		`{"is_simulated":1,"app_name":"Maps"}`,
		`{"coalitionName":"com.apple.CoreSimulator.SimDevice.00000000-0000-0000-0000-000000000000"}`)

	// is_simulated expressed as a boolean should also count
	simBool := writeReport(t, dir, "Bool.ips",
		`{"is_simulated":true,"app_name":"Health"}`,
		`com.apple.CoreSimulator.SimDevice.`+thisUDID)

	if !crashReportIsForSimulator(sim, thisUDID) {
		t.Error("expected this simulator's report to match")
	}
	if !crashReportIsForSimulator(simBool, thisUDID) {
		t.Error("expected is_simulated:true report to match")
	}
	if crashReportIsForSimulator(host, thisUDID) {
		t.Error("host-process report must not match")
	}
	if crashReportIsForSimulator(otherSim, thisUDID) {
		t.Error("another simulator's report must not match")
	}
	if crashReportIsForSimulator(filepath.Join(dir, "missing.ips"), thisUDID) {
		t.Error("a missing file must not match")
	}
}

// macOS 27 simulator reports, like macOS 26 ones, carry "platform": 7 and no is_simulated (#539)
func TestCrashReportIsForSimulatorAcceptsMacOS27PlatformHeader(t *testing.T) {
	dir := t.TempDir()

	macOS27 := writeReport(t, dir, "Preferences.ips",
		`{"app_name":"Preferences","platform":7,"bundleID":"com.apple.Preferences","bug_type":"309","os_version":"macOS 27.0.1 (26A434)"}`,
		`"coalitionName" : "com.apple.CoreSimulator.SimDevice.`+thisUDID+`",
"parentProc" : "launchd_sim"`)

	hostPlatform1 := writeReport(t, dir, "Host.ips",
		`{"app_name":"chronod","platform":1,"bug_type":"309"}`,
		`com.apple.CoreSimulator.SimDevice.`+thisUDID)

	otherSimMacOS27 := writeReport(t, dir, "OtherPreferences.ips",
		`{"app_name":"Preferences","platform":7,"bug_type":"309"}`,
		`com.apple.CoreSimulator.SimDevice.00000000-0000-0000-0000-000000000000`)

	if crashReportIsForSimulator(otherSimMacOS27, thisUDID) {
		t.Error("another simulator's platform 7 report must not match")
	}
	if !crashReportIsForSimulator(macOS27, thisUDID) {
		t.Error("expected a macOS 27 simulator report (platform 7, no is_simulated) to match")
	}
	if crashReportIsForSimulator(hostPlatform1, thisUDID) {
		t.Error("a platform 1 report without is_simulated must not match")
	}
}

// header and body lines copied from a real simulator crash report on macOS 26.6.2
func TestCrashReportIsForSimulatorAcceptsRealMacOS26Report(t *testing.T) {
	dir := t.TempDir()

	macOS26 := writeReport(t, dir, "intelligencetasksd-2026-12-06-030121.ips",
		`{"app_name":"intelligencetasksd","timestamp":"2026-12-06 03:01:21.00 +0100","app_version":"","slice_uuid":"b864fa4d-dd06-3137-a1af-4ff6634aa247","build_version":"","platform":7,"share_with_app_devs":0,"is_first_party":1,"bug_type":"309","os_version":"macOS 26.6.2 (25G83)","roots_installed":0,"incident_id":"CDDEE886-E3E8-4FD7-84FC-774D8891ADE0","name":"intelligencetasksd"}`,
		`"parentProc" : "launchd_sim",
"coalitionName" : "com.apple.CoreSimulator.SimDevice.`+thisUDID+`"`)

	if !crashReportIsForSimulator(macOS26, thisUDID) {
		t.Error("expected a real macOS 26 simulator report (platform 7, no is_simulated) to match")
	}
}
