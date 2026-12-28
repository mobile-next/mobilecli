package devices

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeNetworkAnswerLimit(t *testing.T) {
	empty, err := EncodeNetworkAnswer("fulfill", map[string]any{"body": ""})
	require.NoError(t, err)
	room := maxNetworkAnswerBytes - len(empty)

	payload, err := EncodeNetworkAnswer("fulfill", map[string]any{"body": strings.Repeat("A", room)})
	require.NoError(t, err)
	assert.Len(t, payload, maxNetworkAnswerBytes)

	_, err = EncodeNetworkAnswer("fulfill", map[string]any{"body": strings.Repeat("A", room+1)})
	assert.EqualError(t, err, "answer is too large: 1048577 bytes encoded, the limit is 1048576")
}

func TestRequireForeground(t *testing.T) {
	assert.NoError(t, requireForeground("", "com.example.other"))
	assert.NoError(t, requireForeground("com.example.app", "com.example.app"))
	assert.EqualError(t, requireForeground("com.example.app", "com.example.other"),
		"app com.example.app is not in the foreground, com.example.other is")
}
