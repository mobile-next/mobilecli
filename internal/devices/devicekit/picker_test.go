package devicekit

import (
	"strings"
	"testing"
)

func TestSetPickerValueOnAnOldAgentSaysToReinstallIt(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)

	err := client.SetPickerValue(10, 10, "a")
	if err == nil || !strings.Contains(err.Error(), "does not support picker wheels, run `mobilecli agent install --force` (real devices also need `--provisioning-profile`)") {
		t.Errorf("error = %v, want one that says to run agent install", err)
	}
}

func TestSetPickerValuePassesOtherAgentErrorsThrough(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"No picker wheel at (10,10)"}}`)

	err := client.SetPickerValue(10, 10, "a")
	if err == nil || err.Error() != "RPC error -32602: No picker wheel at (10,10)" {
		t.Errorf("error = %v, want the agent's own message", err)
	}
}

func TestSetPickerValueSucceedsWhenTheAgentTurnedTheWheel(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"result":{"success":true}}`)

	if err := client.SetPickerValue(10, 10, "a"); err != nil {
		t.Errorf("SetPickerValue: %v", err)
	}
}
