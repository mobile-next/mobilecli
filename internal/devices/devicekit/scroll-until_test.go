package devicekit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// agentRecording is an agent that keeps the last request and gives the same
// JSON-RPC body to every request.
func agentRecording(t *testing.T, body string) (*DeviceKitClient, *map[string]any) {
	request := map[string]any{}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &request)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(agent.Close)
	return NewDeviceKitClient(agent.URL), &request
}

func paramKeys(t *testing.T, params ScrollUntilParams) []string {
	t.Helper()
	payload, err := json.Marshal(params)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(payload, &fields))
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	return keys
}

func TestScrollUntilParamsLeaveTheDefaultsToTheAgent(t *testing.T) {
	plain := ScrollUntilParams{Strategy: "accessibility id", Value: "logo", MaxScrolls: 10, Timeout: 60000}
	assert.ElementsMatch(t, []string{"strategy", "value", "maxScrolls", "timeout"}, paramKeys(t, plain))

	full := ScrollUntilParams{
		Strategy: "id", Value: "title", Index: 1, Direction: "down", MaxScrolls: 0, Percent: 0.8,
		Duration: 1500, Hold: 200, Area: &types.ScreenElementRect{X: 0, Y: 0, Width: 402, Height: 784},
		StopAtEnd: true, Timeout: 5000,
	}
	assert.ElementsMatch(t, []string{"strategy", "value", "index", "direction", "maxScrolls", "percent",
		"duration", "hold", "area", "stopAtEnd", "timeout"}, paramKeys(t, full))
}

func TestScrollUntilCallsTheAgentAndGivesTheElementAsDumpUiListsIt(t *testing.T) {
	client, request := agentRecording(t, `{"jsonrpc":"2.0","id":1,"result":{"found":true,"scrolls":1,
		"endReached":false,"matches":1,"element":{"type":"XCUIElementTypeImage","label":"WebdriverIO logo",
		"name":"WebdriverIO logo","rawIdentifier":"WebdriverIO logo","rect":{"x":76,"y":497,"width":250,"height":250}}}}`)

	result, err := client.ScrollUntil(ScrollUntilParams{Strategy: "accessibility id", Value: "WebdriverIO logo", MaxScrolls: 5, Timeout: 55000}, time.Second)

	require.NoError(t, err)
	assert.Equal(t, "device.io.scrollUntil", (*request)["method"])
	assert.Equal(t, map[string]any{"strategy": "accessibility id", "value": "WebdriverIO logo", "maxScrolls": float64(5), "timeout": float64(55000)}, (*request)["params"])
	assert.True(t, result.Found)
	assert.Equal(t, 1, result.Scrolls)
	assert.Equal(t, 1, result.Matches)
	require.NotNil(t, result.Element)
	assert.Equal(t, "Image", result.Element.Type)
	require.NotNil(t, result.Element.Identifier)
	assert.Equal(t, "WebdriverIO logo", *result.Element.Identifier)
	assert.Equal(t, types.ScreenElementRect{X: 76, Y: 497, Width: 250, Height: 250}, result.Element.Rect)
}

func TestScrollUntilWithoutTheElement(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"result":{"found":false,"scrolls":3,"endReached":true,"matches":0}}`)

	result, err := client.ScrollUntil(ScrollUntilParams{Strategy: "id", Value: "gone", MaxScrolls: 3, Timeout: 1000}, time.Second)

	require.NoError(t, err)
	assert.Equal(t, &ScrollUntilResult{Scrolls: 3, EndReached: true}, result)
}

func TestScrollUntilSaysWhenItTimedOut(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"result":{"found":false,"scrolls":4,"endReached":false,"matches":0,"timedOut":true}}`)

	result, err := client.ScrollUntil(ScrollUntilParams{Strategy: "id", Value: "far", MaxScrolls: 10, Timeout: 1000}, time.Second)

	require.NoError(t, err)
	assert.True(t, result.TimedOut)
	assert.Equal(t, 4, result.Scrolls)
}

func TestScrollUntilOnAnOldAgentSaysItIsNotSupported(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)

	_, err := client.ScrollUntil(ScrollUntilParams{Strategy: "id", Value: "a", MaxScrolls: 1, Timeout: 1000}, time.Second)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "scroll until is not supported")
	assert.Contains(t, err.Error(), "mobilecli agent install --force")
}

func TestScrollUntilPassesOtherAgentErrors(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown strategy 'xpath'"}}`)

	_, err := client.ScrollUntil(ScrollUntilParams{Strategy: "xpath", Value: "//a", MaxScrolls: 1, Timeout: 1000}, time.Second)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown strategy 'xpath'")
}

func TestScrollUntilMayTakeLongerThanTheTimeoutOfTheHttpClient(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"found":false,"scrolls":3,"endReached":true,"matches":0}}`))
	}))
	t.Cleanup(agent.Close)
	client := NewDeviceKitClient(agent.URL)
	client.httpClient.Timeout = 50 * time.Millisecond

	result, err := client.ScrollUntil(ScrollUntilParams{Strategy: "id", Value: "missing", MaxScrolls: 3, Timeout: 1000}, time.Second)

	require.NoError(t, err)
	assert.Equal(t, 3, result.Scrolls)
	assert.Equal(t, 50*time.Millisecond, client.httpClient.Timeout, "other calls keep the timeout of the client")
}
