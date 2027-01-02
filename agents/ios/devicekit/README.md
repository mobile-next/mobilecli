# DeviceKit iOS

[![Swift](https://img.shields.io/badge/Swift-5.9-orange.svg?style=flat-square)](https://swift.org)
[![Platform](https://img.shields.io/badge/Platform-iOS%2015.0+-blue.svg?style=flat-square)](https://developer.apple.com/ios/)
[![License](https://img.shields.io/badge/License-FSL--1.1--Apache--2.0-lightgrey.svg?style=flat-square)](LICENSE)

Control any iOS device or simulator over a simple JSON-RPC API. Tap, swipe, stream video, inspect the UI, from any language, over localhost.

## Table of Contents

- [What You Can Build](#what-you-can-build)
- [Requirements](#requirements)
- [Installation](#installation)
- [Usage](#usage)
  - [Starting the Server](#starting-the-server)
  - [JSON-RPC API](#json-rpc-api)
  - [Streaming Endpoints](#streaming-endpoints)
- [Architecture](#architecture)
- [Building](#building)
- [Testing](#testing)
- [Communication](#communication)
- [Acknowledgements](#acknowledgements)
- [License](#license)

## What You Can Build

- **Interactive automation** — Tap, swipe, long-press, type text, press hardware buttons (home, lock, volume)
- **App control** — Launch, terminate, and detect the foreground app by bundle ID
- **Live screen visibility** — MJPEG streaming at configurable FPS and quality
- **UI inspection** — Full accessibility tree dumps for element targeting
- **Screenshots** — PNG or JPEG capture with configurable quality
- **System control** — Get/set orientation, open URLs, query screen size and scale
- **Flexible transport** — JSON-RPC 2.0 over WebSocket or HTTP, from any language

## Requirements

| Platform | Minimum Version |
|----------|----------------|
| iOS      | 15.0           |
| Swift    | 5.9            |
| Xcode    | 16.0+          |

## Installation

### Building from Source

```bash
# Clone the repository
git clone https://github.com/mobile-next/mobilecli.git
cd mobilecli/agents/ios/devicekit

# Install dependencies
brew install xcbeautify

# Build unsigned IPA for real devices
make ipa-unsigned

# Build XCUITest runner for simulators
make sim-zip
```

### Build Targets

| Target | Output | Description |
|--------|--------|-------------|
| `make ipa-unsigned` | `build/export/devicekit-ios-runner.ipa`, `build/export/devicekit-ios.ipa` | Unsigned runner and host app IPAs for arm64 devices |
| `make sim-zip-arm64` | `build/export/devicekit-ios-Sim-arm64.zip` | Simulator runner (Apple Silicon) |
| `make sim-zip-x86_64` | `build/export/devicekit-ios-Sim-x86_64.zip` | Simulator runner (Intel) |
| `make sim-zip` | Both simulator zips | arm64 + x86_64 |
| `make lint` | — | Run SwiftLint |
| `make clean` | — | Remove build artifacts |

### Building

Release builds use Xcode 27 and target iOS 15.0, the lowest Xcode 27 accepts. Agents built with older Xcode do not run on iOS 27 devices.

To build for iOS 14 with an older Xcode that still accepts it, the `ipa-unsigned` and `sim-zip*` targets pass `IPHONEOS_DEPLOYMENT_TARGET` to `xcodebuild`:

```bash
make sim-zip IPHONEOS_DEPLOYMENT_TARGET=14.0
```

## Quick Start

Once the server is running at `127.0.0.1:12004`, make your first call:

```bash
curl -X POST http://127.0.0.1:12004/rpc \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","method":"device.screenshot","params":{ "format": "png" },"id":1}'
```

Returns a base64-encoded PNG of the current screen.

## Usage

### Starting the Server

DeviceKit runs as an XCUITest. Once installed and launched on a device or simulator, it starts a server on `127.0.0.1:12004`.

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `DEVICEKIT_LISTEN_PORT` | `12004` | JSON-RPC server port |
| `DEVICEKIT_LISTEN_HOST` | `127.0.0.1` | Bind address for the JSON-RPC server: a comma-separated list of IPv4 or IPv6 literals, one listener each. |

#### Reaching a real device over Wi-Fi

Xcode keeps a private IPv6 tunnel to each paired device, reachable only from the paired Mac and kept when the device switches from USB to Wi-Fi. Add the device side of that tunnel to the listen list to reach DeviceKit without USB port forwarding, while keeping the loopback listener for existing clients. `xcodebuild` passes `TEST_RUNNER_`-prefixed variables into the test runner:

```bash
TUNNEL=$(xcrun devicectl device info details --device <udid> | awk '/Tunnel IP Address|tunnelIPAddress/{print $NF}')
# Keeps running until the server is stopped with POST /shutdown
TEST_RUNNER_DEVICEKIT_LISTEN_HOST="127.0.0.1,$TUNNEL" xcodebuild test-without-building \
  -project devicekit-ios.xcodeproj -scheme devicekit-ios -destination "id=<udid>" \
  -collect-test-diagnostics never
```

Then, from a second terminal while it runs:

```bash
TUNNEL=$(xcrun devicectl device info details --device <udid> | awk '/Tunnel IP Address|tunnelIPAddress/{print $NF}')
curl -g -X POST "http://[$TUNNEL]:12004/rpc" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","method":"device.info","params":{},"id":1}'
```

The tunnel address can change when the tunnel reconnects (for example during a long build), and a stale address fails to bind. Read it right before starting the runner, and if the tunnel reconnects while the runner is up, stop the runner (`POST /shutdown`) and start it again with the new address, since it does not rebind on its own.

Avoid binding `0.0.0.0`, `::` or the device's Wi-Fi address instead: the server has no authentication, so that exposes device control to the whole network.

If the server can't start (for example, an address that can't be bound), the test fails. `-collect-test-diagnostics never` stops `xcodebuild` from collecting a sysdiagnose on that failure, which otherwise can stall it for minutes.

**Endpoints:**

| Endpoint | Protocol | Description |
|----------|----------|-------------|
| `GET /ws` | WebSocket | JSON-RPC 2.0 |
| `POST /rpc` | HTTP | JSON-RPC 2.0 |
| `GET /health` | HTTP | Health check |
| `POST /shutdown` | HTTP | Stop the server |
| `GET /mjpeg` | HTTP | MJPEG screen stream |

### JSON-RPC API

All methods follow the [JSON-RPC 2.0](https://www.jsonrpc.org/specification) specification.

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.tap",
  "params": { "x": 100, "y": 200 },
  "id": 1
}
```

#### Input

| Method | Description |
|--------|-------------|
| `device.io.tap` | Tap at (x, y) coordinates |
| `device.io.swipe` | Swipe from (x1, y1) to (x2, y2) with an optional duration in seconds (default 0.1, max 60) |
| `device.io.longpress` | Long press at (x, y) for a duration |
| `device.io.gesture` | Multi-finger gesture with press/move/release actions |
| `device.io.picker.set` | Turn the picker wheel at (x, y) to a `value` |
| `device.io.keyboard.status` | Get whether the on-screen keyboard is visible |
| `device.io.keys` | Press `keys` in order, each a `key` and a list of `modifiers` (`command`, `control`, `option`, `shift`, `fn`, or `[]` for none) |
| `device.io.text` | Type text into the focused field |
| `device.io.button` | Press a hardware button (`home`, `lock`, `volumeUp`, `volumeDown`). The volume buttons return an error on simulators |

#### Device

| Method | Description |
|--------|-------------|
| `device.info` | Get screen size, laid out in the foreground app's orientation, and scale factor |
| `device.io.orientation.get` | Get the orientation the foreground app is drawn in (`PORTRAIT` / `LANDSCAPE`) |
| `device.io.orientation.set` | Set orientation to `PORTRAIT` or `LANDSCAPE` |
| `device.io.hinge.set` | Set the hinge `angle` of a foldable simulator, from 0 (folded) to 180 (fully open) |
| `device.settings.apply` | Set the `appearance` to `light` or `dark` |
| `device.url` | Open a URL |
| `device.clipboard.get` | Read the clipboard text |
| `device.clipboard.set` | Replace the clipboard text |

#### Apps

| Method | Description |
|--------|-------------|
| `device.apps.launch` | Launch an app by bundle ID |
| `device.apps.terminate` | Terminate an app by bundle ID |
| `device.apps.foreground` | Get the foreground app's bundle ID, name, and PID |

#### Inspection

| Method | Description |
|--------|-------------|
| `device.dump.ui` | Return the full accessibility view hierarchy |
| `device.screenshot` | Capture a screenshot (base64 PNG/JPEG) |

#### VoiceOver

These need iOS 27 or later and an agent built with Xcode 27 or later. `move` and `speech` also need VoiceOver to be on.

| Method | Description |
|--------|-------------|
| `device.voiceover.get` | Get whether VoiceOver is enabled |
| `device.voiceover.set` | Turn VoiceOver on or off (`enabled`: `true` or `false`) |
| `device.voiceover.move` | Move the VoiceOver cursor in a `direction` (`next`, `previous`, or `in` and `out` with the Groups navigation style) and return what it speaks |
| `device.voiceover.speech` | Get what VoiceOver speaks for the focused element |

### Streaming Endpoints

#### MJPEG

```
GET /mjpeg?fps=10&quality=25&scale=100
```

| Parameter | Default | Range | Description |
|-----------|---------|-------|-------------|
| `fps` | 10 | 1–60 | Frames per second |
| `quality` | 25 | 1–100 | JPEG quality (%) |
| `scale` | 100 | 10–100 | Scale factor (%) |

For H264 video and Opus audio, see the ReplayKit broadcast extension in [devicekit-ios-h264](https://github.com/mobile-next/devicekit-ios-h264).

## Testing

Tests run against a live XCUITest server on a booted simulator. You need one simulator running — the test harness picks the first booted device automatically.

The test that reads another app's text covers both layouts of the paste alert only when you run it twice on an iOS 26 or older simulator: in English (stacked buttons) and in Traditional Chinese (side by side).

```bash
# Install test dependencies (one-time)
cd tests && npm install && cd ..

# Run tests with code coverage
make test-coverage

# View coverage report as HTML
make coverage-html
```

## Architecture

```
devicekit/
  DeviceKit/                    # Host app (SwiftUI, triggers broadcast picker)
  DeviceKitTests/               # XCUITest runner (automation server)
    JSONRPC/                    #   JSON-RPC protocol + method handlers
    Streamer/                   #   MJPEG HTTP streaming
    XCTest/                     #   Private API wrappers (touch synthesis, accessibility)
```

## Dependencies

- [FlyingFox](https://github.com/swhitty/FlyingFox) — Lightweight HTTP and WebSocket server

## Communication

Questions, issues, or ideas? [Open an issue](https://github.com/mobile-next/mobilecli/issues) — all feedback is welcome.

Want to contribute? PRs are appreciated. Check open issues for good first tasks.

## Acknowledgements

DeviceKit iOS began as a fork of the iOS XCTest runner in
[Maestro](https://github.com/mobile-dev-inc/maestro) and has been substantially
rewritten and extended since. Portions of that code remain in this repository,
including parts that Maestro derived from
[WebDriverAgent](https://github.com/facebookarchive/WebDriverAgent) by Facebook,
Inc., later maintained by [Appium](https://github.com/appium/WebDriverAgent).

We are grateful to those projects and their contributors. DeviceKit iOS is not
affiliated with, or endorsed by, any of them.

## License

Code written for DeviceKit iOS is released under the
[Functional Source License 1.1, Apache 2.0 Future License](LICENSE).

Portions derived from third-party projects remain under their original licenses.
See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
