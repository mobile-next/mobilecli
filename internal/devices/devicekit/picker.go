package devicekit

import "time"

// pickerTimeout covers the agent stepping a long wheel row by row.
const pickerTimeout = 25 * time.Second

// SetPickerValue turns the picker wheel at x,y to value
func (c *DeviceKitClient) SetPickerValue(x, y int, value string) error {
	params := map[string]any{
		"x":     float64(x),
		"y":     float64(y),
		"value": value,
	}

	_, err := c.CallRPCWithTimeout("device.io.picker.set", params, pickerTimeout)
	return err
}
