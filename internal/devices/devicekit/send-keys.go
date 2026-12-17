package devicekit

import (
	"time"
	"unicode/utf8"
)

// slowestTypingFrequency is what the agent types at without a typing
// frequency, after the slow first character, when the keyboard is not up yet
const slowestTypingFrequency = 30

// slowStartTimeout covers the agent's wait for the keyboard and its slow first character
const slowStartTimeout = 2 * time.Second

// SendKeys types the text into the focused element. typingFrequency is in
// characters per second; 0 leaves it to the agent.
func (c *DeviceKitClient) SendKeys(text string, typingFrequency int) error {
	params := map[string]any{
		"text": text,
	}
	if typingFrequency > 0 {
		params["typingFrequency"] = typingFrequency
	}

	_, err := c.CallRPCWithTimeout("device.io.text", params, SendKeysTimeout(text, typingFrequency))
	return err
}

// SendKeysTimeout gives the agent the time it needs to type the text at the
// given speed on top of the default RPC timeout, below the http client's own timeout
func SendKeysTimeout(text string, typingFrequency int) time.Duration {
	if typingFrequency <= 0 {
		typingFrequency = slowestTypingFrequency
	}
	typing := time.Duration(utf8.RuneCountInString(text)) * time.Second / time.Duration(typingFrequency)
	timeout := defaultRPCTimeout + slowStartTimeout + typing
	if timeout > maxPressKeysTimeout {
		timeout = maxPressKeysTimeout
	}
	return timeout
}
