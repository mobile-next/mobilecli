package devices

import (
	"strings"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/rpc"
	"github.com/stretchr/testify/assert"
)

// 35 characters at 1 a second take 35 seconds to type, longer than rpc.RPCTimeout
func TestRemoteTextWaitsForSlowTyping(t *testing.T) {
	text := strings.Repeat("a", 35)
	opts := TextOptions{TypingFrequency: 1}

	timeout := remoteTextTimeout(text, opts, false)

	assert.Greater(t, timeout, rpc.RPCTimeout)
	assert.Greater(t, timeout, devicekit.SendKeysTimeout(text, opts.TypingFrequency))
}

func TestRemoteFillAlsoWaitsForTheClear(t *testing.T) {
	text := strings.Repeat("a", 35)
	opts := TextOptions{TypingFrequency: 1}

	assert.Equal(t,
		remoteTextTimeout(text, opts, false)+devicekit.PressKeysTimeout(1),
		remoteTextTimeout(text, opts, true))
}

func TestRemoteTextNeverWaitsLessThanAnyOtherCall(t *testing.T) {
	assert.GreaterOrEqual(t, remoteTextTimeout("", TextOptions{TypingFrequency: 240}, false), rpc.RPCTimeout)
}
