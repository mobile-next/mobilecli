package devices

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mobile-next/mobilecli/internal/types"
)

// scrollUntilStepMargin is the time on top of the timeout for the step that
// runs over it: the DeviceServer checks the timeout before a swipe, so a call
// can end one swipe, one wait for a still screen and one look after it. The
// DeviceServer then still answers, rather than the request timing out.
const scrollUntilStepMargin = 15 * time.Second

type scrollUntilParams struct {
	Strategy   string                   `json:"strategy"`
	Value      string                   `json:"value"`
	Index      int                      `json:"index,omitempty"`
	Direction  string                   `json:"direction,omitempty"`
	MaxScrolls int                      `json:"maxScrolls"`
	Percent    float64                  `json:"percent,omitempty"`
	Duration   int                      `json:"duration,omitempty"`
	Hold       int                      `json:"hold,omitempty"`
	Area       *types.ScreenElementRect `json:"area,omitempty"`
	StopAtEnd  bool                     `json:"stopAtEnd,omitempty"`
	Timeout    int                      `json:"timeout"`
}

type scrollUntilResponse struct {
	Found        bool    `json:"found"`
	Scrolls      int     `json:"scrolls"`
	EndReached   bool    `json:"endReached"`
	Matches      int     `json:"matches"`
	NoScrollArea bool    `json:"noScrollArea"`
	TimedOut     bool    `json:"timedOut"`
	Element      *uiNode `json:"element"`
}

// ScrollUntil swipes until the element is on the screen, in one DeviceServer
// call: it looks at the screen and swipes on the device.
func (d *AndroidDevice) ScrollUntil(opts ScrollUntilOptions) (*ScrollUntilResult, error) {
	timeout := time.Duration(opts.Timeout)*time.Millisecond +
		time.Duration(max(opts.Duration, defaultSwipeDurationMs)+opts.Hold)*time.Millisecond +
		scrollUntilStepMargin
	raw, err := d.serverRequestWithTimeout("device.io.scrollUntil", scrollUntilParamsFrom(opts), timeout)
	if err != nil {
		return nil, err
	}
	return parseScrollUntilResponse(raw)
}

func scrollUntilParamsFrom(opts ScrollUntilOptions) scrollUntilParams {
	return scrollUntilParams{
		Strategy:   opts.Strategy,
		Value:      opts.Value,
		Index:      opts.Index,
		Direction:  opts.Direction,
		MaxScrolls: opts.MaxScrolls,
		Percent:    opts.Percent,
		Duration:   opts.Duration,
		Hold:       opts.Hold,
		Area:       opts.Area,
		StopAtEnd:  opts.StopAtEnd,
		Timeout:    opts.Timeout,
	}
}

// parseScrollUntilResponse turns the DeviceServer's answer into a result, with
// the element as dump ui lists it.
func parseScrollUntilResponse(raw json.RawMessage) (*ScrollUntilResult, error) {
	var response scrollUntilResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("failed to parse scroll until response: %w", err)
	}

	result := &ScrollUntilResult{
		Found:        response.Found,
		Scrolls:      response.Scrolls,
		EndReached:   response.EndReached,
		Matches:      response.Matches,
		NoScrollArea: response.NoScrollArea,
		TimedOut:     response.TimedOut,
	}
	if node := response.Element; node != nil {
		element := androidNodeAttrs{
			class:       node.Class,
			text:        node.Text,
			contentDesc: node.ContentDesc,
			resourceID:  node.ResourceID,
			rect: types.ScreenElementRect{
				X:      node.Rect.X,
				Y:      node.Rect.Y,
				Width:  node.Rect.Width,
				Height: node.Rect.Height,
			},
		}.toScreenElement(nil)
		result.Element = &element
	}
	return result, nil
}
