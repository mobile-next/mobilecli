package commands

import (
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"

	"github.com/stretchr/testify/assert"
)

// iPhones and simulators turn Password AutoFill off through the Settings app
var _ devices.PasswordAutoFillDisabler = &devices.SimulatorDevice{}
var _ devices.PasswordAutoFillDisabler = &devices.IOSDevice{}

// Android clears its autofill service
var _ devices.PasswordAutoFillDisabler = &devices.AndroidDevice{}

const unknownDeviceID = "__nope__"

func applyPasswordAutoFillToAnUnknownDevice(value string) *CommandResponse {
	return ApplySettingsCommand(ApplySettingsRequest{DeviceID: unknownDeviceID, PasswordAutoFill: &value})
}

func canTurnOffPasswordAutoFill(device any) bool {
	_, ok := device.(devices.PasswordAutoFillDisabler)
	return ok
}

func TestRemoteDevicesCannotTurnOffPasswordAutoFill(t *testing.T) {
	assert.False(t, canTurnOffPasswordAutoFill(&devices.RemoteDevice{}))
}

func TestPasswordAutoFillOnlyAcceptsOffAndChecksBeforeLookingUpTheDevice(t *testing.T) {
	for _, value := range []string{"on", "true", "disabled", "OFF", ""} {
		response := applyPasswordAutoFillToAnUnknownDevice(value)

		assert.Equal(t, "error", response.Status, "value %q", value)
		assert.Contains(t, response.Error, "must be 'off'", "value %q", value)
	}
}
