package devicekit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// the agent answers once the finger is up, so a swipe that lasts longer than
// the default RPC timeout has to be waited for
func TestSwipeWaitsForASwipeLongerThanTheDefaultRPCTimeout(t *testing.T) {
	previous := defaultRPCTimeout
	defaultRPCTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultRPCTimeout = previous })

	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"success":true}}`))
	}))
	defer agent.Close()

	client := NewDeviceKitClient(agent.URL)

	if err := client.Swipe(200, 400, 200, 200, 1000); err != nil {
		t.Errorf("Swipe over 1000 ms: %v", err)
	}
	if err := client.Swipe(200, 400, 200, 200, 0); err == nil {
		t.Error("a swipe without a duration should keep the default RPC timeout")
	}
}
