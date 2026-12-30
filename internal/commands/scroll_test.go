package commands

import (
	"math"
	"testing"

	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func intPtr(v int) *int { return &v }

func floatPtr(v float64) *float64 { return &v }

func TestScrollUntilOptionsFillInTheDefaults(t *testing.T) {
	opts, err := scrollUntilOptions(ScrollUntilRequest{Strategy: "accessibility id", Value: "logo"})

	require.NoError(t, err)
	assert.Equal(t, "up", opts.Direction)
	assert.Equal(t, 10, opts.MaxScrolls)
	assert.Equal(t, 60_000, opts.Timeout)
	assert.Zero(t, opts.Percent, "0 keeps the default of the device")
	assert.Zero(t, opts.Duration, "0 keeps the default of the device")
	assert.Nil(t, opts.Area)
}

func TestScrollUntilOptionsKeepWhatIsGiven(t *testing.T) {
	area := &types.ScreenElementRect{X: 0, Y: 373, Width: 1080, Height: 1988}
	opts, err := scrollUntilOptions(ScrollUntilRequest{
		Strategy: "id", Value: "title", Index: 2, Direction: "left", MaxScrolls: intPtr(0),
		Percent: floatPtr(0.8), Duration: 1500, Hold: 200, Area: area, StopAtEnd: true, Timeout: 5000,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, opts.Index)
	assert.Equal(t, "left", opts.Direction)
	assert.Equal(t, 0, opts.MaxScrolls, "0 swipes is a choice, not a missing value")
	assert.Equal(t, 0.8, opts.Percent)
	assert.Equal(t, 1500, opts.Duration)
	assert.Equal(t, 200, opts.Hold)
	assert.Equal(t, area, opts.Area)
	assert.True(t, opts.StopAtEnd)
	assert.Equal(t, 5000, opts.Timeout)
}

func TestScrollUntilOptionsTurnAwayWhatTheDeviceCannotUse(t *testing.T) {
	valid := ScrollUntilRequest{Strategy: "text", Value: "About"}
	for name, change := range map[string]func(r *ScrollUntilRequest){
		"unknown strategy":    func(r *ScrollUntilRequest) { r.Strategy = "xpath" },
		"no strategy":         func(r *ScrollUntilRequest) { r.Strategy = "" },
		"no value":            func(r *ScrollUntilRequest) { r.Value = "" },
		"negative index":      func(r *ScrollUntilRequest) { r.Index = -1 },
		"unknown direction":   func(r *ScrollUntilRequest) { r.Direction = "sideways" },
		"negative maxScrolls": func(r *ScrollUntilRequest) { r.MaxScrolls = intPtr(-1) },
		"maxScrolls over 100": func(r *ScrollUntilRequest) { r.MaxScrolls = intPtr(101) },
		"timeout over 5 min":  func(r *ScrollUntilRequest) { r.Timeout = 300_001 },
		"percent 0":           func(r *ScrollUntilRequest) { r.Percent = floatPtr(0) },
		"percent over 1":      func(r *ScrollUntilRequest) { r.Percent = floatPtr(1.5) },
		"negative duration":   func(r *ScrollUntilRequest) { r.Duration = -1 },
		"negative hold":       func(r *ScrollUntilRequest) { r.Hold = -1 },
		"negative timeout":    func(r *ScrollUntilRequest) { r.Timeout = -1 },
		"area without size":   func(r *ScrollUntilRequest) { r.Area = &types.ScreenElementRect{X: 1, Y: 1} },
		"index over int32":    func(r *ScrollUntilRequest) { r.Index = math.MaxInt32 + 1 },
		"hold over int32":     func(r *ScrollUntilRequest) { r.Hold = math.MaxInt32 + 1 },
		"area over int32": func(r *ScrollUntilRequest) {
			r.Area = &types.ScreenElementRect{Width: 100, Height: math.MaxInt32 + 1}
		},
		"area wider than int32": func(r *ScrollUntilRequest) {
			r.Area = &types.ScreenElementRect{X: -1_500_000_000, Width: 3_000_000_400, Height: 800}
		},
		"area that ends past int32": func(r *ScrollUntilRequest) {
			r.Area = &types.ScreenElementRect{X: math.MaxInt32 - 10, Width: 100, Height: 100}
		},
		"swipe over 30 s":          func(r *ScrollUntilRequest) { r.Duration = 30_001 },
		"default swipe and a hold": func(r *ScrollUntilRequest) { r.Hold = 29_500 },
	} {
		req := valid
		change(&req)
		_, err := scrollUntilOptions(req)
		assert.Error(t, err, name)
	}
}

func TestScrollUntilCommandChecksTheRequestBeforeItLooksForTheDevice(t *testing.T) {
	response := ScrollUntilCommand(ScrollUntilRequest{DeviceID: "no-such-device", Strategy: "css", Value: "a"})

	assert.Equal(t, "error", response.Status)
	assert.Contains(t, response.Error, "'strategy'")
}

func TestScrollUntilOptionsTakeTheLongestSwipe(t *testing.T) {
	_, err := scrollUntilOptions(ScrollUntilRequest{Strategy: "id", Value: "a", Duration: 29_000, Hold: 1_000})
	assert.NoError(t, err)

	_, err = scrollUntilOptions(ScrollUntilRequest{Strategy: "id", Value: "a", Hold: 29_000})
	assert.NoError(t, err, "the default swipe of 1 s plus the hold is 30 s")
}

func TestScrollUntilOptionsTakeTheLimitsThemselves(t *testing.T) {
	opts, err := scrollUntilOptions(ScrollUntilRequest{Strategy: "id", Value: "a", MaxScrolls: intPtr(100), Timeout: 300_000})

	require.NoError(t, err)
	assert.Equal(t, 100, opts.MaxScrolls)
	assert.Equal(t, 300_000, opts.Timeout)
}
