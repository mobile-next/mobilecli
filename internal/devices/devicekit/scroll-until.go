package devicekit

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mobile-next/mobilecli/internal/types"
)

// ScrollUntilParams are the params of the agent's device.io.scrollUntil.
// Duration, Hold and Timeout are in ms.
type ScrollUntilParams struct {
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

// ScrollUntilResult is the agent's answer, with the element as dump ui lists it.
type ScrollUntilResult struct {
	Found      bool
	Scrolls    int
	EndReached bool
	Matches    int
	TimedOut   bool
	Element    *types.ScreenElement
}

type scrollUntilResponse struct {
	Found      bool               `json:"found"`
	Scrolls    int                `json:"scrolls"`
	EndReached bool               `json:"endReached"`
	Matches    int                `json:"matches"`
	TimedOut   bool               `json:"timedOut"`
	Element    *sourceTreeElement `json:"element"`
}

// ScrollUntil swipes until an element is on the screen, in one call: the agent
// looks at the screen and swipes.
func (c *DeviceKitClient) ScrollUntil(params ScrollUntilParams, timeout time.Duration) (*ScrollUntilResult, error) {
	raw, err := c.CallRPCWithTimeout("device.io.scrollUntil", params, timeout)
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == rpcMethodNotFound {
		return nil, errors.New("scroll until is not supported by the agent on this device, run `mobilecli agent install --force`")
	}
	if err != nil {
		return nil, err
	}
	return parseScrollUntilResponse(raw)
}

func parseScrollUntilResponse(raw json.RawMessage) (*ScrollUntilResult, error) {
	var response scrollUntilResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("failed to parse scroll until response: %w", err)
	}
	result := &ScrollUntilResult{
		Found:      response.Found,
		Scrolls:    response.Scrolls,
		EndReached: response.EndReached,
		Matches:    response.Matches,
		TimedOut:   response.TimedOut,
	}
	if response.Element != nil {
		if elements := filterSourceElements(*response.Element); len(elements) > 0 {
			result.Element = &elements[0]
		}
	}
	return result, nil
}
