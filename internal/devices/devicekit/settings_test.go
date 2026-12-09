package devicekit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func agentReportingPasswordAutoFill(t *testing.T, value string) *DeviceKitClient {
	return agentAnswering(t, `{"jsonrpc":"2.0","id":1,"result":{"passwordAutoFill":"`+value+`"}}`)
}

func TestPasswordAutoFillReadsOnAsEnabled(t *testing.T) {
	enabled, err := agentReportingPasswordAutoFill(t, "on").IsPasswordAutoFillEnabled()

	require.NoError(t, err)
	assert.True(t, enabled)
}

func TestPasswordAutoFillReadsOffAsDisabled(t *testing.T) {
	enabled, err := agentReportingPasswordAutoFill(t, "off").IsPasswordAutoFillEnabled()

	require.NoError(t, err)
	assert.False(t, enabled)
}

func TestPasswordAutoFillRejectsAnUnknownValue(t *testing.T) {
	_, err := agentReportingPasswordAutoFill(t, "maybe").IsPasswordAutoFillEnabled()

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"maybe"`)
}

func TestAnAgentWithoutTheSettingsReadGetsTheInstallInstruction(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)

	_, err := client.IsPasswordAutoFillEnabled()

	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "agent install"), err.Error())
}
