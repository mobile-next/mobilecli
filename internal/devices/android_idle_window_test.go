package devices

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dumpParamsSent(t *testing.T, params any) string {
	t.Helper()
	sent, err := json.Marshal(params)
	require.NoError(t, err)
	return string(sent)
}

func TestDumpWithoutAnIdleWindowLeavesTheDefaultToTheAgent(t *testing.T) {
	assert.JSONEq(t, `{"waitUntilIdle":2000,"full":false}`, dumpParamsSent(t, newDumpUiParams(DumpOptions{})))
	assert.JSONEq(t, `{"full":false}`, dumpParamsSent(t, dumpParams(DumpOptions{}, params{})))
}

func TestDumpPassesTheIdleWindowOn(t *testing.T) {
	window := 100
	opts := DumpOptions{IdleWindow: &window}

	assert.JSONEq(t, `{"waitUntilIdle":2000,"idleWindow":100,"full":false}`, dumpParamsSent(t, newDumpUiParams(opts)))
	assert.JSONEq(t, `{"idleWindow":100,"full":false}`, dumpParamsSent(t, dumpParams(opts, params{})))
}

func TestDumpWithAnIdleWindowOfZeroDoesNotWait(t *testing.T) {
	window := 0
	opts := DumpOptions{IdleWindow: &window}

	assert.JSONEq(t, `{"waitUntilIdle":0,"idleWindow":0,"full":false}`, dumpParamsSent(t, newDumpUiParams(opts)))
	assert.JSONEq(t, `{"idleWindow":0,"full":false}`, dumpParamsSent(t, dumpParams(opts, params{})))
}
