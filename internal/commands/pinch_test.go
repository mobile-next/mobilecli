package commands

import (
	"encoding/json"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pointerMove = "pointerMove"

// fingerPath returns the x coordinates a finger touches down at and lifts from.
func fingerPath(t *testing.T, actions []devicekit.TapAction, finger int) (startX, endX int) {
	t.Helper()
	var moves []devicekit.TapAction
	for _, a := range actions {
		if a.Button == finger && a.Type == pointerMove {
			moves = append(moves, a)
		}
	}
	require.Len(t, moves, 2, "finger %d should position once and drag once", finger)
	return moves[0].X, moves[1].X
}

func TestPinchOutSpreadsFingersAwayFromTheCenter(t *testing.T) {
	actions, err := pinchActions(640, 1428, PinchDirectionOut, 200, 300)
	require.NoError(t, err)

	leftStart, leftEnd := fingerPath(t, actions, 0)
	rightStart, rightEnd := fingerPath(t, actions, 1)
	assert.Equal(t, 610, leftStart)
	assert.Equal(t, 410, leftEnd)
	assert.Equal(t, 670, rightStart)
	assert.Equal(t, 870, rightEnd)

	for _, a := range actions {
		if a.Type == pointerMove {
			assert.Equal(t, 1428, a.Y, "fingers stay on the horizontal line through the center")
		}
	}
}

func TestPinchInBringsFingersTowardTheCenter(t *testing.T) {
	actions, err := pinchActions(640, 1428, PinchDirectionIn, 200, 300)
	require.NoError(t, err)

	leftStart, leftEnd := fingerPath(t, actions, 0)
	rightStart, rightEnd := fingerPath(t, actions, 1)
	assert.Equal(t, 410, leftStart)
	assert.Equal(t, 610, leftEnd)
	assert.Equal(t, 870, rightStart)
	assert.Equal(t, 670, rightEnd)
}

func TestPinchAppliesDefaultDistanceAndDuration(t *testing.T) {
	actions, err := pinchActions(640, 1428, PinchDirectionOut, 0, 0)
	require.NoError(t, err)

	// with no distance given, the travel auto-scales to the center so the inner
	// finger stays on-screen
	leftStart, leftEnd := fingerPath(t, actions, 0)
	assert.Equal(t, autoPinchDistance(640), leftStart-leftEnd)

	for _, a := range actions {
		if a.Type == pointerMove && a.Duration != 0 {
			assert.Equal(t, defaultPinchDurationMs, a.Duration)
		}
	}
}

func TestPinchListsEachFingerContiguously(t *testing.T) {
	actions, err := pinchActions(640, 1428, PinchDirectionOut, 200, 300)
	require.NoError(t, err)
	require.Len(t, actions, 10)

	// devicekit.ConvertActions is stateful per sequence, so finger 1 must not
	// start until finger 0 has lifted
	for i, a := range actions[:5] {
		assert.Equal(t, 0, a.Button, "action %d belongs to finger 0", i)
	}
	for i, a := range actions[5:] {
		assert.Equal(t, 1, a.Button, "action %d belongs to finger 1", i+5)
	}
	assert.Equal(t, "pointerUp", actions[4].Type)
	assert.Equal(t, pointerMove, actions[5].Type)
	assert.Equal(t, "pointerDown", actions[6].Type)

	converted := devicekit.ConvertActions(actions)
	require.Len(t, converted, 6)
	assert.Equal(t, []string{"press", "move", "release", "press", "move", "release"}, actionTypes(converted))
	assert.Equal(t, []int{0, 0, 0, 1, 1, 1}, actionButtons(converted), "the finger index survives conversion")
}

func actionTypes(actions []devicekit.GestureAction) []string {
	types := make([]string, len(actions))
	for i, a := range actions {
		types[i] = a.Type
	}
	return types
}

func actionButtons(actions []devicekit.GestureAction) []int {
	buttons := make([]int, len(actions))
	for i, a := range actions {
		buttons[i] = a.Button
	}
	return buttons
}

func TestPinchRejectsUnknownDirection(t *testing.T) {
	_, err := pinchActions(640, 1428, "sideways", 200, 300)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "direction")
}

func TestPinchRejectsAFingerThatWouldCrossTheLeftEdge(t *testing.T) {
	_, err := pinchActions(100, 1428, PinchDirectionIn, 200, 300)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "left finger at x=-130")
}

func TestPinchRejectsANegativeCenterY(t *testing.T) {
	_, err := pinchActions(640, -1, PinchDirectionOut, 200, 300)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "y must be non-negative")
}

func TestPinchCommandNamesTheDirectionBeforeLookingForADevice(t *testing.T) {
	resp := PinchCommand(PinchRequest{DeviceID: "__nope__", Direction: "sideways"})
	require.Equal(t, "error", resp.Status)
	assert.Contains(t, resp.Error, "direction")
	assert.NotContains(t, resp.Error, "__nope__")
}

type pinchDevice struct {
	devices.ControllableDevice
	gestures [][]devicekit.TapAction
}

func (d *pinchDevice) ID() string                                       { return "pinch-device" }
func (d *pinchDevice) StartAgent(config devices.StartAgentConfig) error { return nil }

func (d *pinchDevice) Info() (*devices.FullDeviceInfo, error) {
	return &devices.FullDeviceInfo{ScreenSize: &devices.ScreenSize{Width: 400, Height: 800}}, nil
}

func (d *pinchDevice) Gesture(actions []devicekit.TapAction) error {
	d.gestures = append(d.gestures, actions)
	return nil
}

func withPinchDevice(t *testing.T) *pinchDevice {
	device := &pinchDevice{}
	mu.Lock()
	deviceCache[device.ID()] = device
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		delete(deviceCache, device.ID())
		mu.Unlock()
	})
	return device
}

func TestPinchWithoutCoordinatesIsAroundTheScreenCenter(t *testing.T) {
	device := withPinchDevice(t)
	for i, params := range []string{
		`{"deviceId":"pinch-device","direction":"out"}`,
		`{"deviceId":"pinch-device","direction":"out","x":null,"y":null}`,
	} {
		resp := CLIRegistry()["cli.io.pinch"](json.RawMessage(params))
		require.Equal(t, "ok", resp.Status, resp.Error)
		require.Len(t, device.gestures, i+1)
		first := device.gestures[i][0]
		assert.Equal(t, [2]int{170, 400}, [2]int{first.X, first.Y}, params)
	}
}

func TestPinchIsAroundTheGivenCoordinates(t *testing.T) {
	device := withPinchDevice(t)
	resp := CLIRegistry()["cli.io.pinch"](json.RawMessage(`{"deviceId":"pinch-device","direction":"out","x":180,"y":300}`))
	require.Equal(t, "ok", resp.Status, resp.Error)
	require.Len(t, device.gestures, 1)
	first := device.gestures[0][0]
	assert.Equal(t, [2]int{150, 300}, [2]int{first.X, first.Y})
}

func TestPinchAtZeroIsNotTheScreenCenter(t *testing.T) {
	device := withPinchDevice(t)
	resp := CLIRegistry()["cli.io.pinch"](json.RawMessage(`{"deviceId":"pinch-device","direction":"out","x":0,"y":0}`))
	assert.Contains(t, resp.Error, "pinch centered at (0,0)")
	assert.Contains(t, resp.Error, "past the left edge")
	assert.Empty(t, device.gestures)
}

func TestPinchRejectsOneCoordinate(t *testing.T) {
	device := withPinchDevice(t)
	for params, want := range map[string]string{
		`{"deviceId":"pinch-device","direction":"out","x":180}`:          "'y' is required",
		`{"deviceId":"pinch-device","direction":"out","x":180,"y":null}`: "'y' is required",
		`{"deviceId":"pinch-device","direction":"out","y":300}`:          "'x' is required",
	} {
		resp := CLIRegistry()["cli.io.pinch"](json.RawMessage(params))
		assert.Equal(t, want, resp.Error, params)
	}
	assert.Empty(t, device.gestures)
}
