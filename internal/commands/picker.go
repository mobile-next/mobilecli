package commands

import "fmt"

type PickerSetRequest struct {
	DeviceID string `json:"deviceId"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	// Ref is an element ref from the latest "dump ui"; when set it replaces X and Y
	Ref   string `json:"ref,omitempty"`
	Value string `json:"value"`
}

// pickerController is implemented by devices whose agent can turn a picker wheel:
// iOS devices and simulators. Android has no wheel to turn, a dropdown there is a
// list whose item is tapped.
type pickerController interface {
	SetPickerValue(x, y int, value string) error
}

// PickerSetCommand turns the picker wheel at a point, or at an element ref, to a value
func PickerSetCommand(req PickerSetRequest) *CommandResponse {
	if req.Value == "" {
		return NewErrorResponse(fmt.Errorf("value is required"))
	}

	if req.Ref == "" && (req.X < 0 || req.Y < 0) {
		return NewErrorResponse(fmt.Errorf("x and y coordinates must be non-negative, got x=%d, y=%d", req.X, req.Y))
	}

	targetDevice, err := FindDeviceWithAgent(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}

	controller, ok := targetDevice.(pickerController)
	if !ok {
		return NewErrorResponse(fmt.Errorf("device %s has no picker wheels, only iOS devices and simulators do; on Android tap the item in the list", targetDevice.ID()))
	}

	x, y := req.X, req.Y
	if req.Ref != "" {
		x, y, err = resolveRefTapPoint(targetDevice, req.Ref)
		if err != nil {
			return NewErrorResponse(err)
		}
	}

	if err := controller.SetPickerValue(x, y, req.Value); err != nil {
		return NewErrorResponse(fmt.Errorf("failed to set the picker wheel on device %s: %v", targetDevice.ID(), err))
	}

	return NewSuccessResponse(MessageResult{
		Message: fmt.Sprintf("Set the picker wheel at (%d,%d) on device %s to '%s'", x, y, targetDevice.ID(), req.Value),
	})
}
