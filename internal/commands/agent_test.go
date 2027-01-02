package commands

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
)

func TestAgentCommandsFailCleanlyForUnknownDevice(t *testing.T) {
	reg := CLIRegistry()
	for _, method := range []string{"cli.agent.status", "cli.agent.install", "cli.agent.uninstall"} {
		resp := reg[method](json.RawMessage(`{"deviceId":"__nope__"}`))
		assert.Equal(t, "error", resp.Status, method)
		assert.Contains(t, resp.Error, "__nope__", method)
	}
}

type fakeAgentDevice struct {
	devices.ControllableDevice
	deviceType string
	calls      []string
}

func (d *fakeAgentDevice) ID() string {
	return "fake-device"
}

func (d *fakeAgentDevice) UninstallApp(packageName string) (*devices.InstalledAppInfo, error) {
	d.calls = append(d.calls, "uninstall "+packageName)
	return nil, nil
}

func (d *fakeAgentDevice) InstallApp(path string) error {
	d.calls = append(d.calls, "install "+path)
	return nil
}

func (d *fakeAgentDevice) DeviceType() string {
	return d.deviceType
}

func TestRealDeviceNeedsAProvisioningProfile(t *testing.T) {
	realDevice := &fakeAgentDevice{deviceType: devices.DeviceTypeReal}

	assert.Error(t, requireProvisioningProfile(realDevice, ""))
	assert.NoError(t, requireProvisioningProfile(realDevice, "/path/to/profile.mobileprovision"))
}

func TestSimulatorDoesNotNeedAProvisioningProfile(t *testing.T) {
	simulator := &fakeAgentDevice{deviceType: devices.DeviceTypeSimulator}

	assert.NoError(t, requireProvisioningProfile(simulator, ""))
}

func TestAgentMatchesAppUsesSuffixOnIOSOnly(t *testing.T) {
	assert.True(t, agentMatchesApp("ios", "TEAM123.com.mobilenext.devicekit-iosUITests.xctrunner", iosRunnerBundleID))
	assert.False(t, agentMatchesApp("android", "x.com.example.app", "com.example.app"))
	assert.True(t, agentMatchesApp("android", "com.example.app", "com.example.app"))
}

func TestPlatformNeedsNoAgent(t *testing.T) {
	assert.True(t, platformNeedsNoAgent(devices.PlatformAndroid))
	assert.True(t, platformNeedsNoAgent(devices.PlatformHarmonyOS))
	assert.False(t, platformNeedsNoAgent(devices.PlatformIOS))

	resp := noAgentNeededResponse(devices.PlatformHarmonyOS)
	assert.Equal(t, "ok", resp.Status)
	assert.Equal(t, AgentMessageResponse{Message: noAgentForHarmonyOS}, resp.Data)
}

func TestOldAgentIsRemovedRightBeforeTheNewOneIsInstalled(t *testing.T) {
	device := &fakeAgentDevice{}

	assert.NoError(t, replaceAgent(device, &devices.InstalledAppInfo{PackageName: "com.old.agent"}, "new.ipa"))
	assert.Equal(t, []string{"uninstall com.old.agent", "install new.ipa"}, device.calls)
}

func TestNothingIsRemovedWithoutAnOldAgent(t *testing.T) {
	device := &fakeAgentDevice{}

	assert.NoError(t, replaceAgent(device, nil, "new.ipa"))
	assert.Equal(t, []string{"install new.ipa"}, device.calls)
}

// a failed download or signature must not leave the device with no agent
func TestOldAgentStaysWhenTheNewOneCannotBePrepared(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("agent"))
	}))
	t.Cleanup(server.Close)
	const agentSHA256 = "d4f0bc5a29de06b510f9aa428f1eedba926012b591fef7a518e776a7c9bd1824"
	agentChecksums["signed-badly.ipa"] = agentSHA256
	t.Cleanup(func() { delete(agentChecksums, "signed-badly.ipa") })
	oldAgent := &devices.InstalledAppInfo{PackageName: "com.old.agent"}
	failToSign := func(string) (string, error) { return "", errors.New("no signing identity") }

	for name, wantErr := range map[string]string{"unknown.ipa": "no pinned checksum", "signed-badly.ipa": "no signing identity"} {
		device := &fakeAgentDevice{}
		err := downloadAndInstallAgent(device, oldAgent, server.URL, filepath.Join(t.TempDir(), name), failToSign)
		assert.ErrorContains(t, err, wantErr)
		assert.Empty(t, device.calls, name)
	}
}
