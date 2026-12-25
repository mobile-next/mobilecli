package devicekit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

var voiceOverCalls = map[string]func(*DeviceKitClient) error{
	"get":    func(c *DeviceKitClient) error { _, err := c.GetVoiceOver(); return err },
	"set":    func(c *DeviceKitClient) error { return c.SetVoiceOver(true) },
	"speech": func(c *DeviceKitClient) error { _, err := c.VoiceOverSpeech(); return err },
	"move":   func(c *DeviceKitClient) error { _, err := c.MoveVoiceOver("next"); return err },
}

func TestVoiceOverAndFoldOnAnOldAgentSayToReinstallIt(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)

	for name, call := range voiceOverCalls {
		assert.EqualError(t, call(client), "the agent on this device does not support VoiceOver, run `mobilecli agent install --force` (real devices also need `--provisioning-profile`)", name)
	}
	assert.EqualError(t, client.SetHingeAngle(90), "the agent on this device does not support folding, run `mobilecli agent install --force` (real devices also need `--provisioning-profile`)")
}

func TestVoiceOverAndFoldPassOtherAgentErrorsThrough(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"VoiceOver control requires iOS 27 or later"}}`)

	for name, call := range voiceOverCalls {
		assert.EqualError(t, call(client), "RPC error -32603: VoiceOver control requires iOS 27 or later", name)
	}
	assert.EqualError(t, client.SetHingeAngle(90), "RPC error -32603: VoiceOver control requires iOS 27 or later")
}

func TestVoiceOverAndFoldReadTheAgentAnswer(t *testing.T) {
	client := agentAnswering(t, `{"jsonrpc":"2.0","id":1,"result":{"enabled":true,"utterance":"Settings, button"}}`)

	enabled, err := client.GetVoiceOver()
	assert.NoError(t, err)
	assert.True(t, enabled)
	assert.NoError(t, client.SetVoiceOver(true))
	speech, err := client.VoiceOverSpeech()
	assert.NoError(t, err)
	assert.Equal(t, "Settings, button", speech)
	moved, err := client.MoveVoiceOver("next")
	assert.NoError(t, err)
	assert.Equal(t, "Settings, button", moved)
	assert.NoError(t, client.SetHingeAngle(90))
}
