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

	// a crash from this simulator: platform 7 + this device's coalition
	sim := writeReport(t, dir, "MobileSafari.ips",
		`{"app_name":"MobileSafari","platform":7,"bug_type":"309"}`,
		`{"coalitionName":"com.apple.CoreSimulator.SimDevice.`+thisUDID+`"}`)

	// a host process crash: platform 1 (macOS)
	host := writeReport(t, dir, "adb.ips",
		`{"app_name":"adb","platform":1,"bug_type":"309"}`,
		`{"coalitionName":"adb"}`)

	// a crash from a *different* simulator
	otherSim := writeReport(t, dir, "Other.ips",
		`{"app_name":"Maps","platform":7,"bug_type":"309"}`,
		`{"coalitionName":"com.apple.CoreSimulator.SimDevice.00000000-0000-0000-0000-000000000000"}`)

	if !crashReportIsForSimulator(sim, thisUDID) {
		t.Error("expected this simulator's report to match")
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

// is_simulated marks a simulated crash (ExcUserFault) on any platform, not a simulator
func TestCrashReportIsForSimulatorIgnoresIsSimulated(t *testing.T) {
	dir := t.TempDir()

	hostFault := writeReport(t, dir, "ExcUserFault_gssc.ips",
		`{"is_simulated":1,"app_name":"gssc","platform":1,"bug_type":"308"}`,
		`com.apple.CoreSimulator.SimDevice.`+thisUDID)

	if crashReportIsForSimulator(hostFault, thisUDID) {
		t.Error("a host is_simulated report must not match")
	}
}

// the macOS 27 header from #539
func TestCrashReportIsForSimulatorAcceptsMacOS27Report(t *testing.T) {
	dir := t.TempDir()

	macOS27 := writeReport(t, dir, "Preferences.ips",
		`{"app_name":"Preferences","platform":7,"bundleID":"com.apple.Preferences","bug_type":"309","os_version":"macOS 27.0.1 (26A434)"}`,
		`"coalitionName" : "com.apple.CoreSimulator.SimDevice.`+thisUDID+`",
"parentProc" : "launchd_sim"`)

	if !crashReportIsForSimulator(macOS27, thisUDID) {
		t.Error("expected a macOS 27 simulator report to match")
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
		t.Error("expected a real macOS 26 simulator report to match")
	}
}
