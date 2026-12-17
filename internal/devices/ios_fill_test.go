package devices

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deviceKitRecordingText is a DeviceKit agent that answers every request with
// success and keeps the params of the last device.io.text it got.
func deviceKitRecordingText(t *testing.T) (*devicekit.DeviceKitClient, *map[string]any) {
	var lastText map[string]any
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Method == "device.io.text" {
			lastText = body.Params
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"success":true}}`))
	}))
	t.Cleanup(agent.Close)
	return devicekit.NewDeviceKitClient(agent.URL), &lastText
}

type fillable interface {
	Fill(text string, opts TextOptions) error
	SendKeys(text string, opts TextOptions) error
}

func iosDevicesWithRecordingAgent(t *testing.T) map[string]struct {
	device   fillable
	lastText *map[string]any
} {
	simulatorClient, simulatorText := deviceKitRecordingText(t)
	iPhoneClient, iPhoneText := deviceKitRecordingText(t)
	return map[string]struct {
		device   fillable
		lastText *map[string]any
	}{
		"simulator":  {&SimulatorDevice{deviceKitClient: simulatorClient}, simulatorText},
		"real phone": {&IOSDevice{deviceKitClient: iPhoneClient}, iPhoneText},
	}
}

func TestIOSFillTypesAtTheFillSpeedByDefault(t *testing.T) {
	for name, tc := range iosDevicesWithRecordingAgent(t) {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, tc.device.Fill("hello", TextOptions{}))
			assert.Equal(t, float64(FillTypingFrequency), (*tc.lastText)["typingFrequency"])
		})
	}
}

func TestIOSFillKeepsTheSpeedItIsGiven(t *testing.T) {
	for name, tc := range iosDevicesWithRecordingAgent(t) {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, tc.device.Fill("hello", TextOptions{TypingFrequency: 30}))
			assert.Equal(t, float64(30), (*tc.lastText)["typingFrequency"])
		})
	}
}

// io text keeps the agent's own default, for apps that react to every key
func TestIOSTextLeavesTheSpeedToTheAgent(t *testing.T) {
	for name, tc := range iosDevicesWithRecordingAgent(t) {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, tc.device.SendKeys("hello", TextOptions{}))
			assert.NotContains(t, *tc.lastText, "typingFrequency")
		})
	}
}
