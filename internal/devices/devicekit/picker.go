package devicekit

import (
	"errors"
	"time"
)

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
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == rpcMethodNotFound {
		return errors.New("the agent on this device does not support picker wheels, run `mobilecli agent install --force` (real devices also need `--provisioning-profile`)")
	}
	return err
}
