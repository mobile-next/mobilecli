package devices

import (
	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
)

// ScrollUntil swipes until the element is on the screen, in one agent call: it
// looks at the screen and swipes on the device.
func (s SimulatorDevice) ScrollUntil(opts ScrollUntilOptions) (*ScrollUntilResult, error) {
	return scrollUntilWithDeviceKit(s.deviceKitClient, opts)
}

// ScrollUntil swipes until the element is on the screen, in one agent call: it
// looks at the screen and swipes on the device.
func (d *IOSDevice) ScrollUntil(opts ScrollUntilOptions) (*ScrollUntilResult, error) {
	return scrollUntilWithDeviceKit(d.deviceKitClient, opts)
}

func scrollUntilWithDeviceKit(client *devicekit.DeviceKitClient, opts ScrollUntilOptions) (*ScrollUntilResult, error) {
	result, err := client.ScrollUntil(devicekit.ScrollUntilParams{
		Strategy:   opts.Strategy,
		Value:      opts.Value,
		Index:      opts.Index,
		Direction:  opts.Direction,
		MaxScrolls: opts.MaxScrolls,
		Percent:    opts.Percent,
		Duration:   opts.Duration,
		Hold:       opts.Hold,
		Area:       opts.Area,
		StopAtEnd:  opts.StopAtEnd,
		Timeout:    opts.Timeout,
	}, scrollUntilTimeout(opts))
	if err != nil {
		return nil, err
	}
	return &ScrollUntilResult{
		Found:      result.Found,
		Scrolls:    result.Scrolls,
		EndReached: result.EndReached,
		Matches:    result.Matches,
		TimedOut:   result.TimedOut,
		Element:    result.Element,
	}, nil
}
