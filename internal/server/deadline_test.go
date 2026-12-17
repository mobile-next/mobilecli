package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/daemon"
	"github.com/stretchr/testify/assert"
)

// A connection that is closed before the forwarded call gives up leaves the caller with
// an opaque EOF instead of the result or the error, and any forwarded method can be slow:
// the first one for a device starts its agent.
func TestWriteDeadlineOutlastsEveryForwardedCall(t *testing.T) {
	forwarded := 0
	for method := range GetMethodRegistry() {
		deadline, ok := writeDeadline(method, nil)
		if httpOnlyMethods[method] {
			assert.False(t, ok, "%s is not forwarded, so the default WriteTimeout applies", method)
			continue
		}
		forwarded++
		assert.True(t, ok, method)
		assert.Greater(t, deadline, rpcTimeout(method, nil), method)
	}
	assert.NotZero(t, forwarded)
}

func TestNoWriteDeadlineForUnknownMethods(t *testing.T) {
	for _, method := range []string{"", "nope.nope"} {
		_, ok := writeDeadline(method, nil)
		assert.False(t, ok, method)
	}
}

func TestRPCTimeoutIsLongerForSlowMethods(t *testing.T) {
	assert.Equal(t, daemon.DefaultCallTimeout, rpcTimeout("device.io.tap", nil))
	for method, want := range map[string]time.Duration{
		"device.boot":           3 * time.Minute,
		"device.apps.install":   3 * time.Minute,
		"device.apps.uninstall": 3 * time.Minute,
		"device.io.picker.set":  90 * time.Second,
		"device.network.enable": 90 * time.Second,
		"device.io.text":        2 * time.Minute,
		"device.io.fill":        2 * time.Minute,
	} {
		assert.Equal(t, want, rpcTimeout(method, nil), method)
	}
	for method := range GetMethodRegistry() {
		if strings.HasPrefix(method, "device.webview.") {
			assert.GreaterOrEqual(t, rpcTimeout(method, nil), 90*time.Second, method)
		}
	}
}

func TestRPCTimeoutCoversTheWaitTheCallerAsksFor(t *testing.T) {
	const method = "device.webview.waitForLoadState"
	byDefault := daemon.DefaultCallTimeout + 30*time.Second

	assert.Equal(t, daemon.DefaultCallTimeout+2*time.Minute, rpcTimeout(method, json.RawMessage(`{"timeout":120000}`)))
	for _, params := range []string{`{}`, `{"timeout":0}`, `{"timeout":500}`, `{"timeout":-1}`, `{"timeout":"long"}`, `null`, ``} {
		assert.Equal(t, byDefault, rpcTimeout(method, json.RawMessage(params)), params)
	}
}
