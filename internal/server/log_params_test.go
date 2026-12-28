package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheP12PasswordIsNotLogged(t *testing.T) {
	for _, params := range []string{
		`{"p12":"a.p12","p12Password":"hunter2","path":"a.ipa"}`,
		`{"p12Password" : "hunter2"}`,
		`{"P12PASSWORD":"hunter2"}`,
		`{"p12Password":"with \"quotes\" hunter2"}`,
		`{"p12Passw\u006frd":"hunter2"}`,
		`{"path":"` + strings.Repeat("x", 240) + `","p12Password":"hunter2"}`,
	} {
		assert.NotContains(t, paramsForLog(json.RawMessage(params)), "hunter2", params)
	}
}

func TestNetworkHeadersAndBodiesAreNotLogged(t *testing.T) {
	logged := paramsForLog(json.RawMessage(`{"requestId":"1","headers":{"Authorization":"hunter2"},"Body":"hunter2","fetchId":"a"}`))
	assert.NotContains(t, logged, "hunter2")
	assert.Contains(t, logged, `"requestId":"1"`)
	assert.Equal(t, `"***"`, paramsForLog(json.RawMessage(`[{"headers":{"Authorization":"hunter2"}}]`)))
	assert.Empty(t, paramsForLog(nil))
}

func TestShortParamsAreLoggedInFull(t *testing.T) {
	assert.Equal(t, `{"deviceId":"abc"}`, paramsForLog(json.RawMessage(`{"deviceId":"abc"}`)))
}

func TestLongParamsAreCut(t *testing.T) {
	logged := paramsForLog(json.RawMessage(`{"expression":"` + strings.Repeat("x", 200_000) + `"}`))
	assert.Less(t, len(logged), 300)
	assert.Contains(t, logged, "200017 bytes total")
}
