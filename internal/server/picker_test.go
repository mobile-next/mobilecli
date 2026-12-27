package server

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleIoPickerSetRejectsMissingValue(t *testing.T) {
	_, err := handleIoPickerSet(json.RawMessage(`{"deviceId":"sim","x":10,"y":10}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'value' is required")
}

func TestHandleIoPickerSetRejectsEmptyValue(t *testing.T) {
	_, err := handleIoPickerSet(json.RawMessage(`{"deviceId":"sim","x":10,"y":10,"value":""}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'value' is required")
}

func TestHandleIoPickerSetRejectsMissingCoordinates(t *testing.T) {
	_, err := handleIoPickerSet(json.RawMessage(`{"deviceId":"sim","x":10,"value":"a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'x' and 'y' are required")
}

func TestHandleIoPickerSetRejectsMissingDeviceID(t *testing.T) {
	_, err := handleIoPickerSet(json.RawMessage(`{"x":10,"y":10,"value":"a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'deviceId' is required")
}
