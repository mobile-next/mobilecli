package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// maxLoggedParams keeps log lines short: whoever reads our log line by line may give up on
// a long one, and we block once nobody reads the pipe any more.
const maxLoggedParams = 256

// paramsForLog returns the params of a request without secrets and cut to a short line.
func paramsForLog(params json.RawMessage) string {
	text := string(withoutSecrets(params))
	if len(text) > maxLoggedParams {
		return fmt.Sprintf("%s…(%d bytes total)", text[:maxLoggedParams], len(params))
	}
	return text
}

// secretParams are never logged: the p12Password of device.apps.install, and what
// device.network.fulfill, device.network.continue and device.network.fetch send to the app.
var secretParams = []string{"p12Password", "headers", "body"}

// withoutSecrets hides the values of secretParams. Names are compared like
// encoding/json does when it fills the request, which ignores case.
func withoutSecrets(params json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(params) == 0 {
		return params
	}
	if err := json.Unmarshal(params, &fields); err != nil {
		// no method takes these, and there is no telling what is in them
		return json.RawMessage(`"***"`)
	}
	found := false
	for name := range fields {
		if slices.ContainsFunc(secretParams, func(secret string) bool { return strings.EqualFold(name, secret) }) {
			fields[name] = json.RawMessage(`"***"`)
			found = true
		}
	}
	if !found {
		return params
	}
	redacted, err := json.Marshal(fields)
	if err != nil {
		return json.RawMessage(`"***"`)
	}
	return redacted
}
