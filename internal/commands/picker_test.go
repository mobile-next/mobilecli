package commands

import (
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"

	"github.com/stretchr/testify/assert"
)

// every iOS device type, local or on a fleet, has to reach the agent's picker call
var (
	_ pickerController = devices.SimulatorDevice{}
	_ pickerController = (*devices.IOSDevice)(nil)
	_ pickerController = (*devices.RemoteDevice)(nil)
)

func TestAndroidHasNoPickerWheels(t *testing.T) {
	var device devices.ControllableDevice = &devices.AndroidDevice{}

	_, ok := device.(pickerController)

	assert.False(t, ok)
}

func TestPickerRejectsEmptyValueBeforeLookingUpDevice(t *testing.T) {
	response := PickerSetCommand(PickerSetRequest{DeviceID: "__nope__", X: 10, Y: 10})

	assert.Equal(t, "error", response.Status)
	assert.Contains(t, response.Error, "value is required")
}

func TestPickerRejectsNegativeCoordinatesBeforeLookingUpDevice(t *testing.T) {
	response := PickerSetCommand(PickerSetRequest{DeviceID: "__nope__", X: -1, Y: 10, Value: "a"})

	assert.Equal(t, "error", response.Status)
	assert.Contains(t, response.Error, "non-negative")
}
