package devices

import (
	"encoding/json"
	"testing"

	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScrollUntilParamsUseTheKeysDeviceServerReads(t *testing.T) {
	plain := scrollUntilParamsFrom(ScrollUntilOptions{Strategy: "accessibility id", Value: "logo", MaxScrolls: 10, Timeout: 60000})
	assert.ElementsMatch(t, []string{"strategy", "value", "maxScrolls", "timeout"}, wireKeys(t, plain),
		"defaults are left to the DeviceServer")

	full := scrollUntilParamsFrom(ScrollUntilOptions{
		Strategy: "id", Value: "title", Index: 1, Direction: "down", MaxScrolls: 0, Percent: 0.8,
		Duration: 1500, Hold: 200, Area: &types.ScreenElementRect{X: 0, Y: 373, Width: 1080, Height: 1988},
		StopAtEnd: true, Timeout: 5000,
	})
	assert.ElementsMatch(t, []string{"strategy", "value", "index", "direction", "maxScrolls", "percent",
		"duration", "hold", "area", "stopAtEnd", "timeout"}, wireKeys(t, full))
}

func TestScrollUntilSendsZeroSwipesRatherThanTheDefault(t *testing.T) {
	payload, err := json.Marshal(scrollUntilParamsFrom(ScrollUntilOptions{Strategy: "id", Value: "a", MaxScrolls: 0, Timeout: 1}))
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"maxScrolls":0`)
}

func TestScrollUntilResponseGivesTheElementAsDumpUiListsIt(t *testing.T) {
	result, err := parseScrollUntilResponse(json.RawMessage(`{"found":true,"scrolls":2,"endReached":false,"matches":1,
		"element":{"class":"android.widget.TextView","text":"Tips & support","content-desc":"","resource-id":"android:id/title",
		"rect":{"x":221,"y":2206,"width":274,"height":57}}}`))

	require.NoError(t, err)
	assert.True(t, result.Found)
	assert.Equal(t, 2, result.Scrolls)
	assert.Equal(t, 1, result.Matches)
	require.NotNil(t, result.Element)
	assert.Equal(t, "android.widget.TextView", result.Element.Type)
	require.NotNil(t, result.Element.Text)
	assert.Equal(t, "Tips & support", *result.Element.Text)
	assert.Nil(t, result.Element.Label, "an empty content-desc is no label")
	require.NotNil(t, result.Element.Identifier)
	assert.Equal(t, "android:id/title", *result.Element.Identifier)
	assert.Equal(t, types.ScreenElementRect{X: 221, Y: 2206, Width: 274, Height: 57}, result.Element.Rect)
}

func TestScrollUntilResponseWithoutTheElement(t *testing.T) {
	result, err := parseScrollUntilResponse(json.RawMessage(`{"found":false,"scrolls":0,"endReached":false,"matches":0,"noScrollArea":true}`))

	require.NoError(t, err)
	assert.False(t, result.Found)
	assert.True(t, result.NoScrollArea)
	assert.Nil(t, result.Element)

	payload, err := json.Marshal(result)
	require.NoError(t, err)
	assert.JSONEq(t, `{"found":false,"scrolls":0,"endReached":false,"matches":0,"noScrollArea":true}`, string(payload))
}
