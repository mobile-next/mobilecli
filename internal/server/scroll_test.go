package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/daemon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleIoScrollUntilRejectsMissingDeviceID(t *testing.T) {
	_, err := handleIoScrollUntil(json.RawMessage(`{"strategy":"id","value":"a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'deviceId' is required")
}

func TestHandleIoScrollUntilRejectsMissingParams(t *testing.T) {
	_, err := handleIoScrollUntil(nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'params' is required")
}

func TestHandleIoScrollUntilRejectsAnUnknownStrategy(t *testing.T) {
	_, err := handleIoScrollUntil(json.RawMessage(`{"deviceId":"emulator-5554","strategy":"xpath","value":"//a"}`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "'strategy'")
}

func TestRPCTimeoutOfScrollUntilCoversTheSwipesTheCallerAllows(t *testing.T) {
	const method = "device.io.scrollUntil"

	assert.Equal(t, daemon.DefaultCallTimeout+2*time.Minute+30*time.Second, rpcTimeout(method, json.RawMessage(`{"timeout":120000}`)))
	assert.Equal(t, daemon.DefaultCallTimeout+5*time.Minute+30*time.Second, rpcTimeout(method, json.RawMessage(`{"timeout":999999999}`)),
		"never more than the limit, which the handler turns away")
	for _, params := range []string{`{}`, `{"timeout":0}`, `{"timeout":-1}`, `{"timeout":"long"}`, `null`, ``} {
		assert.Equal(t, daemon.DefaultCallTimeout+90*time.Second, rpcTimeout(method, json.RawMessage(params)), params)
	}
}
