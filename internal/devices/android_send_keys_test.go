package devices

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentRequest is one JSON-RPC call the device server received.
type sentRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// requestsFromTyping sends text to a fake device server and returns, in order,
// what the server was asked to do, each as "method params".
func requestsFromTyping(t *testing.T, text string) []string {
	t.Helper()
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request sentRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		requests = append(requests, request.Method+" "+string(request.Params))
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":{}}`))
	}))
	defer server.Close()

	device := &AndroidDevice{id: "no-such-device", serverPort: tcpPort(t, server.Listener.Addr())}
	require.NoError(t, device.SendKeys(text))
	return requests
}

func TestAndroidSendKeysPressesADeleteKeyForEachDeleteCharacter(t *testing.T) {
	const (
		backspace     = `{"keycode":"KEYCODE_DEL"}`
		forwardDelete = `{"keycode":"KEYCODE_FORWARD_DEL"}`
	)
	types := func(text string) string { return `device.io.text {"text":"` + text + `"}` }
	presses := func(keys string) string { return `device.io.keys {"keys":[` + keys + `]}` }

	tests := []struct {
		name string
		text string
		want []string
	}{
		{"empty text", "", nil},
		{"plain text", "hello world\n", []string{types(`hello world\n`)}},
		{"one backspace", "\b", []string{presses(backspace)}},
		{"repeated backspace", "\b\b\b", []string{presses(backspace + "," + backspace + "," + backspace)}},
		{"text then backspaces", "hello\b\b", []string{types("hello"), presses(backspace + "," + backspace)}},
		{"backspace between letters", "a\bb", []string{types("a"), presses(backspace), types("b")}},
		{"one forward delete", "\x7f", []string{presses(forwardDelete)}},
		{"both delete characters", "a\b\x7fb", []string{types("a"), presses(backspace + "," + forwardDelete), types("b")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, requestsFromTyping(t, tt.text))
		})
	}
}

func TestAndroidSendKeysDoesNotPasteADeleteCharacterWithNonASCIIText(t *testing.T) {
	requests := requestsFromTyping(t, "é\b")

	require.NotEmpty(t, requests)
	assert.Contains(t, requests[0], "é")
	for _, request := range requests {
		assert.NotContains(t, request, `\b`)
	}
	assert.Equal(t, `device.io.keys {"keys":[{"keycode":"KEYCODE_DEL"}]}`, requests[len(requests)-1])
}
