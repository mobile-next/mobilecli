package commands

import (
	"fmt"
	"sync"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/types"
)

// DumpUIRequest represents the parameters for dumping UI tree.
// Format is "json" (default), "text" for indented one-line-per-element output,
// or "raw" for the unprocessed agent tree.
// Full includes elements normally left out, such as the on-screen keyboard.
type DumpUIRequest struct {
	DeviceID string `json:"deviceId"`
	Format   string `json:"format"`
	Full     bool   `json:"full"`
}

// lastDumpFull holds, per device id, whether the latest dump with refs was
// full. A full dump has more elements (the status bar on iOS, System UI and the
// keyboard on Android), so its refs number a different tree: a ref is looked
// up in the same kind of dump it came from.
var lastDumpFull sync.Map

// DumpUIResponse represents the response for a dump UI command
type DumpUIResponse struct {
	// omitzero, not omitempty: a screen with nothing on it is an empty list,
	// and only the raw and text formats leave the field out
	Elements []devices.ScreenElement `json:"elements,omitzero"`
	RawData  any                     `json:"rawData,omitempty"`
	Text     string                  `json:"text,omitempty"`
}

// DumpUICommand starts an agent and dumps the UI tree from the specified device
func DumpUICommand(req DumpUIRequest) *CommandResponse {
	// Find the target device
	targetDevice, err := FindDeviceWithAgent(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}

	var response DumpUIResponse
	opts := devices.DumpOptions{Full: req.Full}

	// Check if raw format is requested
	if req.Format == "raw" {
		rawData, err := targetDevice.DumpSourceRaw(opts)
		if err != nil {
			return NewErrorResponse(fmt.Errorf("failed to dump raw UI from device %s: %w", targetDevice.ID(), err))
		}

		response = DumpUIResponse{
			RawData: rawData,
		}
	} else {
		// Dump UI tree from the device
		elements, err := targetDevice.DumpSource(opts)
		if err != nil {
			return NewErrorResponse(fmt.Errorf("failed to dump UI from device %s: %w", targetDevice.ID(), err))
		}

		types.AttachRefs(elements)
		lastDumpFull.Store(targetDevice.ID(), req.Full)
		if req.Format == "text" {
			response = DumpUIResponse{
				Text: types.FormatText(elements),
			}
		} else {
			if elements == nil {
				elements = []devices.ScreenElement{}
			}
			response = DumpUIResponse{
				Elements: elements,
			}
		}
	}

	return NewSuccessResponse(response)
}
