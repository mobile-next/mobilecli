package agentassets

import _ "embed"

// SimCapture is the macOS tool that streams a booted iOS simulator's screen as
// H.264. Only embedded on macOS: simulators exist nowhere else.
//
//go:embed data/ios/simcapture
var SimCapture []byte
