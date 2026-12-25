package commands

import (
	"fmt"
	"math"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/types"
)

const (
	defaultScrollUntilDirection  = "up"
	defaultScrollUntilMaxScrolls = 10
	defaultScrollUntilTimeoutMs  = 60_000

	// MaxScrollUntilScrolls and MaxScrollUntilTimeoutMs bound one call, also on a
	// list that never ends: the device serves one request at a time, so a longer
	// call would keep every other one waiting. The Android DeviceServer and the iOS
	// agent have the same limits.
	MaxScrollUntilScrolls   = 100
	MaxScrollUntilTimeoutMs = 300_000

	// MaxScrollUntilGestureMs is the longest swipe, duration plus hold, as the
	// devices' limit on a gesture. A duration of 0 counts as
	// defaultScrollUntilSwipeMs, the longest default: 1000 ms on Android, 100 ms
	// on iOS.
	MaxScrollUntilGestureMs   = 30_000
	defaultScrollUntilSwipeMs = 1_000
)

// ScrollUntilRequest is device.io.scrollUntil: swipe until an element is on
// the screen. MaxScrolls nil swipes at most 10 times, Timeout 0 allows 60s.
// The swipes end at MaxScrolls or once Timeout has passed, whichever comes first.
type ScrollUntilRequest struct {
	DeviceID   string
	Strategy   string
	Value      string
	Index      int
	Direction  string
	MaxScrolls *int
	Percent    *float64
	Duration   int
	Hold       int
	Area       *types.ScreenElementRect
	StopAtEnd  bool
	Timeout    int
}

var scrollUntilStrategies = map[string]bool{"accessibility id": true, "id": true, "class name": true, "text": true}

var scrollUntilDirections = map[string]bool{"up": true, "down": true, "left": true, "right": true}

// scrollUntilOptions checks a request and fills in its defaults.
func scrollUntilOptions(req ScrollUntilRequest) (devices.ScrollUntilOptions, error) {
	opts := devices.ScrollUntilOptions{
		Strategy:   req.Strategy,
		Value:      req.Value,
		Index:      req.Index,
		Direction:  req.Direction,
		MaxScrolls: defaultScrollUntilMaxScrolls,
		Duration:   req.Duration,
		Hold:       req.Hold,
		Area:       req.Area,
		StopAtEnd:  req.StopAtEnd,
		Timeout:    req.Timeout,
	}
	if opts.Direction == "" {
		opts.Direction = defaultScrollUntilDirection
	}
	if req.MaxScrolls != nil {
		opts.MaxScrolls = *req.MaxScrolls
	}
	if req.Percent != nil {
		opts.Percent = *req.Percent
	}
	if opts.Timeout == 0 {
		opts.Timeout = defaultScrollUntilTimeoutMs
	}

	switch {
	case !scrollUntilStrategies[opts.Strategy]:
		return opts, fmt.Errorf("'strategy' must be one of: accessibility id, id, class name, text; got %q", opts.Strategy)
	case opts.Value == "":
		return opts, fmt.Errorf("'value' is required")
	case opts.Index < 0:
		return opts, fmt.Errorf("'index' must not be negative")
	case !scrollUntilDirections[opts.Direction]:
		return opts, fmt.Errorf("'direction' must be one of: up, down, left, right; got %q", opts.Direction)
	case opts.MaxScrolls < 0 || opts.MaxScrolls > MaxScrollUntilScrolls:
		return opts, fmt.Errorf("'maxScrolls' must be from 0 to %d, got %d", MaxScrollUntilScrolls, opts.MaxScrolls)
	case opts.Timeout > MaxScrollUntilTimeoutMs:
		return opts, fmt.Errorf("'timeout' must be at most %d ms, got %d", MaxScrollUntilTimeoutMs, opts.Timeout)
	case req.Percent != nil && (opts.Percent <= 0 || opts.Percent > 1):
		return opts, fmt.Errorf("'percent' must be more than 0 and at most 1")
	case opts.Duration < 0 || opts.Hold < 0 || opts.Timeout < 0:
		return opts, fmt.Errorf("'duration', 'hold' and 'timeout' must not be negative")
	case !fitsInt32(opts.Index, opts.Duration, opts.Hold):
		return opts, fmt.Errorf("'index', 'duration' and 'hold' must be at most %d", math.MaxInt32)
	case scrollUntilSwipeMs(opts.Duration)+opts.Hold > MaxScrollUntilGestureMs:
		return opts, fmt.Errorf("'duration' plus 'hold' must be at most %d ms", MaxScrollUntilGestureMs)
	case opts.Area != nil && (opts.Area.Width <= 0 || opts.Area.Height <= 0):
		return opts, fmt.Errorf("'area' must have a width and a height")
	case opts.Area != nil && !fitsInt32(opts.Area.X, opts.Area.Y, opts.Area.Width, opts.Area.Height,
		opts.Area.X+opts.Area.Width, opts.Area.Y+opts.Area.Height):
		return opts, fmt.Errorf("'area' must lie within the int range, up to %d", math.MaxInt32)
	}
	return opts, nil
}

// scrollUntilSwipeMs is the time of one swipe on the device: a duration of 0
// takes its default.
func scrollUntilSwipeMs(duration int) int {
	if duration == 0 {
		return defaultScrollUntilSwipeMs
	}
	return duration
}

// fitsInt32 reports whether every value fits the device's int, which keeps
// only the low 32 bits of a larger number.
func fitsInt32(values ...int) bool {
	for _, v := range values {
		if v > math.MaxInt32 || v < math.MinInt32 {
			return false
		}
	}
	return true
}

// ScrollUntilCommand swipes until an element is on the screen, on a device
// that can do that in one call.
func ScrollUntilCommand(req ScrollUntilRequest) *CommandResponse {
	opts, err := scrollUntilOptions(req)
	if err != nil {
		return NewErrorResponse(err)
	}

	device, err := FindDeviceWithAgent(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}
	scroller, ok := device.(devices.ScrollUntiler)
	if !ok {
		return NewErrorResponse(fmt.Errorf("scroll until is not supported on %s (%s)", device.ID(), device.Platform()))
	}

	result, err := scroller.ScrollUntil(opts)
	if err != nil {
		return NewErrorResponse(fmt.Errorf("failed to scroll on device %s: %w", device.ID(), err))
	}
	return NewSuccessResponse(result)
}
