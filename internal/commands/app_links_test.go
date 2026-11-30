package commands

import (
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	_ devices.AppLinksApprovable = (*devices.AndroidDevice)(nil)
	_ devices.AppLinksApprovable = (*devices.RemoteDevice)(nil)
)

func TestParseAppLinksApproval(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  devices.AppLinksApproval
	}{
		{name: "all approves every declared domain", input: "all", want: devices.AppLinksApproval{All: true}},
		{name: "none approves no domain", input: "none", want: devices.AppLinksApproval{}},
		{name: "a single domain", input: "example.com", want: devices.AppLinksApproval{Domains: []string{"example.com"}}},
		{name: "a list keeps its order", input: "b.example.com,a.example.com", want: devices.AppLinksApproval{Domains: []string{"b.example.com", "a.example.com"}}},
		{name: "spaces around entries are trimmed", input: " a.example.com , b.example.com ", want: devices.AppLinksApproval{Domains: []string{"a.example.com", "b.example.com"}}},
		{name: "duplicates are dropped", input: "a.example.com,b.example.com,a.example.com", want: devices.AppLinksApproval{Domains: []string{"a.example.com", "b.example.com"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAppLinksApproval(tt.input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseAppLinksApprovalRejects(t *testing.T) {
	for _, input := range []string{"", ",", "a.example.com,", "a.example.com,,b.example.com", " , ", "all,a.example.com", "a.example.com,none", "ALL", "None"} {
		t.Run(input, func(t *testing.T) {
			_, err := ParseAppLinksApproval(input)

			assert.Error(t, err)
		})
	}
}

func TestAppLinksApprovalRoundTripsThroughItsString(t *testing.T) {
	for _, input := range []string{"all", "none", "a.example.com,b.example.com"} {
		approval, err := ParseAppLinksApproval(input)
		require.NoError(t, err)

		assert.Equal(t, input, approval.String())
	}
}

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
		assert.Contains(t, err.Error(), "only supported on Android")
	}
}

func TestIOSDevicesDoNotApproveAppLinks(t *testing.T) {
	_, simulatorApproves := any(devices.SimulatorDevice{}).(devices.AppLinksApprovable)
	_, realDeviceApproves := any(&devices.IOSDevice{}).(devices.AppLinksApprovable)

	assert.False(t, simulatorApproves)
	assert.False(t, realDeviceApproves)
}

func TestAppLinksCommandRejectsBadDomainsBeforeLookingForADevice(t *testing.T) {
	resp := AppLinksCommand(AppLinksRequest{DeviceID: "__nope__", BundleID: "com.example", Domains: "all,a.example.com"})

	assert.Equal(t, "error", resp.Status)
	assert.Contains(t, resp.Error, "all and none must be given alone")
}
