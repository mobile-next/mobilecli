package commands

import (
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
)

type settingsDevice struct {
	fakeAgentDevice
}

func (d *settingsDevice) StartAgent(devices.StartAgentConfig) error {
	d.calls = append(d.calls, "start agent")
	return nil
}

func (d *settingsDevice) SetAppearance(appearance string) error {
	d.calls = append(d.calls, "appearance "+appearance)
	return nil
}

func TestAppearanceStartsTheAgentExceptOnASimulator(t *testing.T) {
	for deviceType, wantCalls := range map[string][]string{
		devices.DeviceTypeReal:      {"start agent", "appearance dark"},
		devices.DeviceTypeSimulator: {"appearance dark"},
	} {
		device := &settingsDevice{fakeAgentDevice{deviceType: deviceType}}
		mu.Lock()
		deviceCache[device.ID()] = device
		mu.Unlock()
		t.Cleanup(func() {
			mu.Lock()
			delete(deviceCache, device.ID())
			mu.Unlock()
		})

		dark := "dark"
		response := ApplySettingsCommand(ApplySettingsRequest{DeviceID: device.ID(), Appearance: &dark})

		assert.Equal(t, "ok", response.Status, response.Error)
		assert.Equal(t, wantCalls, device.calls, deviceType)
	}
}
