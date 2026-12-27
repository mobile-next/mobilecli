package server

import (
	"encoding/json"
	"fmt"
	"strings"
)

// maxLoggedParams keeps log lines short: whoever reads our log line by line may give up on
// a long one, and we block once nobody reads the pipe any more.
const maxLoggedParams = 256

// paramsForLog returns the params of a request without secrets and cut to a short line.
func paramsForLog(params json.RawMessage) string {
	text := string(withoutPassword(params))
	if len(text) > maxLoggedParams {
		return fmt.Sprintf("%s…(%d bytes total)", text[:maxLoggedParams], len(params))
	}
	return text
}

// withoutPassword hides the p12Password of device.apps.install. Names are compared like
// encoding/json does when it fills the request, which ignores case.
func withoutPassword(params json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(params, &fields); err != nil {
		return params
	}
	found := false
	for name := range fields {
		if strings.EqualFold(name, "p12Password") {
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
