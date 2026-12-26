package commands

import (
	"fmt"

	"github.com/mobile-next/mobilecli/internal/devices"
)

type FillRequest struct {
	DeviceID string `json:"deviceId"`
	Text     string `json:"text"`
	// characters per second on iOS; 0 leaves it to the agent
	TypingFrequency int `json:"typingFrequency,omitempty"`
}

// FillCommand replaces the focused text field's text on the specified device; "" clears it.
func FillCommand(req FillRequest) *CommandResponse {
	if err := validateTypingFrequency(req.TypingFrequency); err != nil {
		return NewErrorResponse(err)
	}

	targetDevice, err := FindDeviceWithAgent(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}

	if err := targetDevice.Fill(req.Text, devices.TextOptions{TypingFrequency: req.TypingFrequency}); err != nil {
		return NewErrorResponse(fmt.Errorf("failed to fill text on device %s: %v", targetDevice.ID(), err))
	}

	return NewSuccessResponse(MessageResult{
		Message: fmt.Sprintf("Filled the focused text field on device %s", targetDevice.ID()),
	})
}

// validateTypingFrequency accepts 0, which leaves the speed to the agent, or at least 1 character per second
func validateTypingFrequency(typingFrequency int) error {
	if typingFrequency < 0 {
		return fmt.Errorf("typingFrequency must be at least 1 character per second, or 0 for the default")
	}
	return nil
}
