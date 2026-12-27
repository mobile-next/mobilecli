package commands

import (
	"encoding/json"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A screen with nothing on it, such as an app that is still starting, is an
// empty list: clients read elements without checking that it is there.
func TestDumpUIResponseSendsAnEmptyElementList(t *testing.T) {
	out, err := json.Marshal(DumpUIResponse{Elements: []devices.ScreenElement{}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"elements":[]}`, string(out))
}

func TestDumpUIResponseLeavesElementsOutOfOtherFormats(t *testing.T) {
	out, err := json.Marshal(DumpUIResponse{Text: "Button \"OK\""})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"Button \"OK\""}`, string(out))

	out, err = json.Marshal(DumpUIResponse{RawData: map[string]any{"type": "Application"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"rawData":{"type":"Application"}}`, string(out))
}
