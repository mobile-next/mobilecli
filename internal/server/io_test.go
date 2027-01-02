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

func TestIoPinchRejectsOneCoordinate(t *testing.T) {
	for params, want := range map[string]string{
		`{"deviceId":"__nope__","direction":"out","y":300}`:          "'x' is required",
		`{"deviceId":"__nope__","direction":"out","x":null,"y":300}`: "'x' is required",
		`{"deviceId":"__nope__","direction":"out","x":180}`:          "'y' is required",
		`{"deviceId":"__nope__","direction":"out","x":180,"y":null}`: "'y' is required",
	} {
		_, err := handleIoPinch(json.RawMessage(params))
		assert.EqualError(t, err, want, params)
	}
}

func TestIoPinchAcceptsBothCoordinatesOrNone(t *testing.T) {
	for _, params := range []string{
		`{"deviceId":"__nope__","direction":"out"}`,
		`{"deviceId":"__nope__","direction":"out","x":null,"y":null}`,
		`{"deviceId":"__nope__","direction":"out","x":200,"y":0}`,
		`{"deviceId":"__nope__","direction":"out","x":0,"y":0}`,
	} {
		_, err := handleIoPinch(json.RawMessage(params))
		assert.ErrorContains(t, err, "device not found", params)
	}
}

func TestIoPinchNamesTheDeviceAndDirectionBeforeAMissingCoordinate(t *testing.T) {
	for params, want := range map[string]string{
		`{"direction":"out","x":180}`:                            "'deviceId' is required",
		`{"deviceId":"__nope__","x":180}`:                        "'direction' is required",
		`{"deviceId":"__nope__","direction":"sideways","x":180}`: `direction must be "in" or "out", got "sideways"`,
	} {
		_, err := handleIoPinch(json.RawMessage(params))
		assert.EqualError(t, err, want, params)
	}
}

func gestureError(actions string) error {
	_, err := handleIoGesture(json.RawMessage(`{"deviceId":"__nope__","actions":` + actions + `}`))
	return err
}

func TestIoGestureRejectsMissingCoordinates(t *testing.T) {
	for actions, want := range map[string]string{
		`[{"type":"pointerMove","y":300},{"type":"pointerDown"},{"type":"pointerUp"}]`:                                                                           "action at index 0: 'x' is required",
		`[{"type":"pointerMove","x":200,"y":null},{"type":"pointerDown"},{"type":"pointerUp"}]`:                                                                  "action at index 0: 'y' is required",
		`[{"type":"pointerMove","x":200,"y":300},{"type":"pointerDown"},{"type":"pointerMove","y":450},{"type":"pointerUp"}]`:                                    "action at index 2: 'x' is required",
		`[{"type":"pointerDown"},{"type":"pointerUp"}]`:                                                                                                          "action at index 0: 'x' is required",
		`[{"type":"pointerDown","x":200},{"type":"pointerUp"}]`:                                                                                                  "action at index 0: 'y' is required",
		`[{"type":"pointerMove","x":200,"y":300},{"type":"pointerDown"},{"type":"pointerUp"},{"type":"pointerDown","button":1},{"type":"pointerUp","button":1}]`: "action at index 3: 'x' is required",
		`[{"type":"pointerMove","x":200,"y":300},{"type":"pointerDown"},{"type":"pointerMove","x":100,"y":200,"button":1},{"type":"pointerDown","button":1}]`:    "action at index 3: 'x' is required",
	} {
		assert.EqualError(t, gestureError(actions), want, actions)
	}
}

func TestIoGestureAcceptsCoordinatesLeftOutOnPurpose(t *testing.T) {
	for _, actions := range []string{
		`[{"type":"pointerMove","x":200,"y":300,"duration":0},{"type":"pointerDown"},{"type":"pointerMove","x":200,"y":400,"duration":300},{"type":"pointerUp"}]`,
		`[{"type":"pointerMove","x":200,"y":300},{"type":"pointerDown"},{"type":"pause","duration":50},{"type":"pointerUp"},{"type":"pause","duration":200,"button":1},{"type":"pointerMove","x":200,"y":300,"button":1},{"type":"pointerDown","button":1},{"type":"pointerUp","button":1}]`,
		`[{"type":"pointerDown","x":200,"y":300},{"type":"pointerUp"}]`,
		`[{"type":"pointerMove","x":0,"y":0},{"type":"pointerDown","x":200},{"type":"pointerUp"}]`,
		`[{"type":"pointerMove","X":200.0,"y":3e2},{"type":"pointerDown"},{"type":"pointerUp"}]`,
		`[{"type":"pointerMove","x":200,"y":300},{"type":"pointerDown","button":1},{"type":"pointerUp","button":1}]`,
	} {
		assert.ErrorContains(t, gestureError(actions), "device not found", actions)
	}
}

func TestIoGestureLeavesMalformedActionsToTheCommand(t *testing.T) {
	for _, actions := range []string{
		`[5]`,
		`[null]`,
		`[{"type":"swirl"}]`,
		`[{"type":"pointerMove","x":1.5,"y":300}]`,
		`[{"type":"pointerMove","x":"a","y":300},{"type":"pointerMove","y":400}]`,
		`[{"type":"pointerMove","x":200,"y":300,"duration":"a"},{"type":"pointerDown"},{"type":"pointerMove","y":400}]`,
	} {
		assert.ErrorContains(t, gestureError(actions), "device not found", actions)
	}
	assert.EqualError(t, gestureError(`[]`), "actions array is required and cannot be empty")
}
