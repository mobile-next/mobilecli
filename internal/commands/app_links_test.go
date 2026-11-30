package commands

import (
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDescribeAppLinksApproval(t *testing.T) {
	assert.Equal(t, "approved all app-link domains for com.example", describeAppLinksApproval("com.example", devices.AppLinksApproval{All: true}))
	assert.Equal(t, "un-approved all app-link domains for com.example", describeAppLinksApproval("com.example", devices.AppLinksApproval{}))
	assert.Equal(t, "approved a.example.com, b.example.com for com.example", describeAppLinksApproval("com.example", devices.AppLinksApproval{Domains: []string{"a.example.com", "b.example.com"}}))
}

type fakeIOSDevice struct {
	devices.ControllableDevice
	deviceType string
}

func (d *fakeIOSDevice) Platform() string   { return "ios" }
func (d *fakeIOSDevice) DeviceType() string { return d.deviceType }

func TestAppLinksApprovalIsUnsupportedOnIOS(t *testing.T) {
	for _, deviceType := range []string{devices.DeviceTypeSimulator, devices.DeviceTypeReal} {
		_, err := appLinksApprovable(&fakeIOSDevice{deviceType: deviceType})

		require.Error(t, err)
		assert.Equal(t, "app links approval is not supported on ios "+deviceType+" devices", err.Error())
	}
}

func TestAppLinksCommandRejectsBadDomainsBeforeLookingForADevice(t *testing.T) {
	resp := AppLinksCommand(AppLinksRequest{DeviceID: "__nope__", BundleID: "com.example", Domains: "all,a.example.com"})

	assert.Equal(t, "error", resp.Status)
	assert.Contains(t, resp.Error, "all and none must be given alone")
}
