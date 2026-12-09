package devicekit

import (
	"encoding/json"
	"errors"
	"fmt"
)

type settingsState struct {
	PasswordAutoFill string `json:"passwordAutoFill"`
}

// IsPasswordAutoFillEnabled reports whether iOS Password AutoFill is on. The
// agent reads it in a few milliseconds, without opening the Settings app.
func (c *DeviceKitClient) IsPasswordAutoFillEnabled() (bool, error) {
	raw, err := c.CallRPC("device.settings.get", nil)
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == rpcMethodNotFound {
		return false, errors.New("the agent on this device cannot read Password AutoFill, run `mobilecli agent install --force`")
	}
	if err != nil {
		return false, err
	}

	return parsePasswordAutoFill(raw)
}

func parsePasswordAutoFill(raw json.RawMessage) (bool, error) {
	var state settingsState
	if err := json.Unmarshal(raw, &state); err != nil {
		return false, fmt.Errorf("failed to parse settings response: %w", err)
	}

	switch state.PasswordAutoFill {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected passwordAutoFill value %q from agent", state.PasswordAutoFill)
	}
}
