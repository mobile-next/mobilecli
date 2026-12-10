package server

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleIoPickerRejectsMissingValue(t *testing.T) {
	_, err := handleIoPicker(json.RawMessage(`{"deviceId":"sim","x":10,"y":10}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'value' is required")
}

func TestHandleIoPickerRejectsEmptyValue(t *testing.T) {
	_, err := handleIoPicker(json.RawMessage(`{"deviceId":"sim","x":10,"y":10,"value":""}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'value' is required")
}

func TestHandleIoPickerRejectsMissingCoordinates(t *testing.T) {
	_, err := handleIoPicker(json.RawMessage(`{"deviceId":"sim","x":10,"value":"a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'x' and 'y' are required")
}

func TestHandleIoPickerRejectsMissingDeviceID(t *testing.T) {
	_, err := handleIoPicker(json.RawMessage(`{"x":10,"y":10,"value":"a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'deviceId' is required")
}
