package agentassets

import _ "embed"

// SimHelper is the macOS tool that calls functions inside a running iOS simulator
// app. Only embedded on macOS: simulators exist nowhere else.
//
//go:embed data/ios/simhelper
var SimHelper []byte
