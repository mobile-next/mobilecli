//go:build !darwin

package agentassets

// SimHelper is only embedded on macOS, see simhelper_darwin.go.
var SimHelper []byte
