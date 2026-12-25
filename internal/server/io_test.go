package server

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

var tapAndLongPressHandlers = map[string]func(json.RawMessage) (any, error){
	"device.io.tap":       handleIoTap,
	"device.io.longpress": handleIoLongPress,
}

func TestIoTapAndLongPressRejectMissingCoordinates(t *testing.T) {
	for method, handler := range tapAndLongPressHandlers {
		for params, want := range map[string]string{
			`{"deviceId":"__nope__"}`:                  "'x' is required",
			`{"deviceId":"__nope__","ref":"@e1"}`:      "'x' is required",
			`{"deviceId":"__nope__","y":200}`:          "'x' is required",
			`{"deviceId":"__nope__","x":null,"y":200}`: "'x' is required",
			`{"deviceId":"__nope__","x":200}`:          "'y' is required",
			`{"deviceId":"__nope__","x":200,"y":null}`: "'y' is required",
		} {
			_, err := handler(json.RawMessage(params))
			assert.EqualError(t, err, want, "%s %s", method, params)
		}
	}
}

func TestIoTapAndLongPressAcceptZeroCoordinates(t *testing.T) {
	for method, handler := range tapAndLongPressHandlers {
		_, err := handler(json.RawMessage(`{"deviceId":"__nope__","x":0,"y":0}`))
		assert.ErrorContains(t, err, "device not found", method)
	}
}

func TestIoTapAndLongPressRejectNegativeCoordinates(t *testing.T) {
	for method, handler := range tapAndLongPressHandlers {
		_, err := handler(json.RawMessage(`{"x":-1,"y":-2}`))
		assert.EqualError(t, err, "x and y coordinates must be non-negative, got x=-1, y=-2", method)
	}
}
