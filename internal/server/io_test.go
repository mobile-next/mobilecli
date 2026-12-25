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

func TestIoSwipeRejectsMissingCoordinates(t *testing.T) {
	for params, want := range map[string]string{
		`{"deviceId":"__nope__","y1":2,"x2":3,"y2":4}`:           "'x1' is required",
		`{"deviceId":"__nope__","x1":null,"y1":2,"x2":3,"y2":4}`: "'x1' is required",
		`{"deviceId":"__nope__","x1":1,"x2":3,"y2":4}`:           "'y1' is required",
		`{"deviceId":"__nope__","x1":1,"y1":null,"x2":3,"y2":4}`: "'y1' is required",
		`{"deviceId":"__nope__","x1":1,"y1":2,"y2":4}`:           "'x2' is required",
		`{"deviceId":"__nope__","x1":1,"y1":2,"x2":null,"y2":4}`: "'x2' is required",
		`{"deviceId":"__nope__","x1":1,"y1":2,"x2":3}`:           "'y2' is required",
		`{"deviceId":"__nope__","x1":1,"y1":2,"x2":3,"y2":null}`: "'y2' is required",
	} {
		_, err := handleIoSwipe(json.RawMessage(params))
		assert.EqualError(t, err, want, params)
	}
}

func TestIoSwipeAcceptsZeroCoordinates(t *testing.T) {
	_, err := handleIoSwipe(json.RawMessage(`{"deviceId":"__nope__","x1":0,"y1":0,"x2":0,"y2":0}`))
	assert.ErrorContains(t, err, "device not found")
}
