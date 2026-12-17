package devicekit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// agentRecording is an agent that answers every request with success and keeps the params of the last one.
func agentRecording(t *testing.T) (*DeviceKitClient, *map[string]any) {
	var last map[string]any
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		last = body.Params
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"success":true}}`))
	}))
	t.Cleanup(agent.Close)
	return NewDeviceKitClient(agent.URL), &last
}

func TestSendKeysSendsTheTypingFrequency(t *testing.T) {
	client, last := agentRecording(t)

	if err := client.SendKeys("hello", 120); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if got := (*last)["typingFrequency"]; got != float64(120) {
		t.Errorf("typingFrequency = %v, want 120", got)
	}
}

// Without a typing frequency the agent keeps its own default, so none is sent.
func TestSendKeysLeavesTheDefaultToTheAgent(t *testing.T) {
	client, last := agentRecording(t)

	if err := client.SendKeys("hello", 0); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if _, ok := (*last)["typingFrequency"]; ok {
		t.Errorf("typingFrequency was sent: %v", *last)
	}
}

func TestSendKeysTimeoutGrowsWithTheTypingTime(t *testing.T) {
	short := sendKeysTimeout("hello", 60)
	long := sendKeysTimeout(string(make([]rune, 300)), 10)

	if want := defaultRPCTimeout + slowStartTimeout + 30*time.Second; long != want {
		t.Errorf("300 characters at 10 a second: timeout = %v, want %v", long, want)
	}
	if short >= long {
		t.Errorf("timeout for 5 characters (%v) is not shorter than for 300 (%v)", short, long)
	}
	if capped := sendKeysTimeout(string(make([]rune, 10000)), 1); capped != maxPressKeysTimeout {
		t.Errorf("timeout = %v, want the cap %v", capped, maxPressKeysTimeout)
	}
}
