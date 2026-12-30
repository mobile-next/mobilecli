# Mobile CLI Server API

JSON-RPC API for mobile device automation and control

**Version:** 0.0.1

## Table of Contents

- [device.apps.clear](#deviceappsclear)
- [device.apps.foreground](#deviceappsforeground)
- [device.apps.install](#deviceappsinstall)
- [device.apps.launch](#deviceappslaunch)
- [device.apps.list](#deviceappslist)
- [device.apps.path](#deviceappspath)
- [device.apps.permissions.links](#deviceappspermissionslinks)
- [device.apps.terminate](#deviceappsterminate)
- [device.apps.uninstall](#deviceappsuninstall)
- [device.boot](#deviceboot)
- [device.clipboard.get](#deviceclipboardget)
- [device.clipboard.set](#deviceclipboardset)
- [device.crashes.get](#devicecrashesget)
- [device.crashes.list](#devicecrasheslist)
- [device.dump.ui](#devicedumpui)
- [device.fold.set](#devicefoldset)
- [device.fs.ls](#devicefsls)
- [device.fs.mkdir](#devicefsmkdir)
- [device.fs.pull](#devicefspull)
- [device.fs.push](#devicefspush)
- [device.fs.rm](#devicefsrm)
- [device.info](#deviceinfo)
- [device.io.button](#deviceiobutton)
- [device.io.doubletap](#deviceiodoubletap)
- [device.io.drag](#deviceiodrag)
- [device.io.fill](#deviceiofill)
- [device.io.gesture](#deviceiogesture)
- [device.io.keys](#deviceiokeys)
- [device.io.longpress](#deviceiolongpress)
- [device.io.orientation.get](#deviceioorientationget)
- [device.io.orientation.set](#deviceioorientationset)
- [device.io.picker.set](#deviceiopickerset)
- [device.io.pinch](#deviceiopinch)
- [device.io.scrollUntil](#deviceioscrolluntil)
- [device.io.swipe](#deviceioswipe)
- [device.io.tap](#deviceiotap)
- [device.io.text](#deviceiotext)
- [device.location.clear](#devicelocationclear)
- [device.location.set](#devicelocationset)
- [device.logs](#devicelogs)
- [device.network.abort](#devicenetworkabort)
- [device.network.continue](#devicenetworkcontinue)
- [device.network.disable](#devicenetworkdisable)
- [device.network.enable](#devicenetworkenable)
- [device.network.fetch](#devicenetworkfetch)
- [device.network.fulfill](#devicenetworkfulfill)
- [device.network.poll](#devicenetworkpoll)
- [device.reboot](#devicereboot)
- [device.screencapture](#devicescreencapture)
- [device.screenshot](#devicescreenshot)
- [device.settings.apply](#devicesettingsapply)
- [device.shutdown](#deviceshutdown)
- [device.url](#deviceurl)
- [device.voiceover.get](#devicevoiceoverget)
- [device.voiceover.move](#devicevoiceovermove)
- [device.voiceover.set](#devicevoiceoverset)
- [device.voiceover.speech](#devicevoiceoverspeech)
- [device.webview.content](#devicewebviewcontent)
- [device.webview.evaluate](#devicewebviewevaluate)
- [device.webview.goBack](#devicewebviewgoback)
- [device.webview.goForward](#devicewebviewgoforward)
- [device.webview.goto](#devicewebviewgoto)
- [device.webview.list](#devicewebviewlist)
- [device.webview.query](#devicewebviewquery)
- [device.webview.reload](#devicewebviewreload)
- [device.webview.title](#devicewebviewtitle)
- [device.webview.url](#devicewebviewurl)
- [device.webview.waitForLoadState](#devicewebviewwaitforloadstate)
- [devices.list](#deviceslist)
- [server.info](#serverinfo)
- [server.shutdown](#servershutdown)
- [Error Codes](#error-codes)
- [Schemas](#schemas)

## Methods

### device.apps.clear

**Clear application data**

Clears all data (cache, preferences, databases) for an application without uninstalling it, and resets its runtime permissions so the app asks for them again (on iOS Simulator, notification permission is only reset by reinstalling). Supported on Android and iOS Simulator. Not supported on real iOS devices.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle identifier (iOS) or package name (Android) of the application to clear |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.clear",
  "params": {
    "deviceId": "string",
    "bundleId": "string"
  },
  "id": 1
}
```


### device.apps.foreground

**Get foreground application**

Returns the currently foreground (active) application on the specified device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

Foreground application information

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.foreground",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.apps.install

**Install an application**

Installs an application on the specified device from a local file path. Supports optional IPA re-signing for real iOS devices.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `path` | `string` | ✓ | Local file path to the application package (.apk, .ipa, or .app) |
| `forceResign` | `boolean` |  | Re-sign the IPA with a local provisioning profile before installing (only for .ipa files on real iOS devices) |
| `provisioningProfile` | `string` |  | Path to a .mobileprovision file to use for re-signing. If not provided, a matching profile is auto-detected on macOS. |
| `signingIdentity` | `string` |  | Signing identity name or SHA-1 hash to use for re-signing. If not provided, a matching identity is auto-detected. macOS only. |
| `p12` | `string` |  | Path to a .p12 file with the signing certificate and its private key. Required to re-sign on Linux and Windows, together with provisioningProfile. Not supported on macOS. |
| `p12Password` | `string` |  | Password of the .p12 file |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.install",
  "params": {
    "deviceId": "string",
    "path": "string",
    "forceResign": false,
    "provisioningProfile": "string",
    "signingIdentity": "string",
    "p12": "string",
    "p12Password": "string"
  },
  "id": 1
}
```


### device.apps.launch

**Launch an application**

Launches an application by bundle ID on the specified device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle ID of the application to launch |
| `locales` | Array<`string`> |  | BCP 47 locale tags to set for the app (e.g. ["fr-FR", "en-GB"]). On iOS this is a per-launch argument. On Android 13+ this is persistent. |
| `activity` | `string` |  | Android only: the activity to launch instead of the auto-resolved launcher activity. Accepts a relative class (".DebugActivity"), a fully-qualified class ("com.example.app.DebugActivity"), or a full component ("com.example.app/.DebugActivity"). Passing this for an iOS device is an error. |

#### Response

**Type:** `object`

Launch operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.launch",
  "params": {
    "deviceId": "string",
    "bundleId": "string",
    "locales": [
      "string"
    ],
    "activity": "string"
  },
  "id": 1
}
```


### device.apps.list

**List installed applications**

Returns a list of installed applications on the specified device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** Array<`object`>

List of installed applications

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.list",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.apps.path

**Get app data container path**

Returns the on-device path to an app's data container. Currently supported on Android and iOS real devices.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle identifier (iOS) or package name (Android) of the application |

#### Response

**Type:** `object`

Data container path

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.path",
  "params": {
    "deviceId": "string",
    "bundleId": "string"
  },
  "id": 1
}
```


### device.apps.permissions.links

**Approve app-link domains**

Replaces the set of approved app-link domains of an application, so links to those domains open in the app instead of the browser. Listed domains must be declared by the app with autoVerify; if any is not, nothing is changed. Supported on Android 12 and later. Not supported on iOS.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Package name of the application |
| `domains` | `string` | ✓ | "all" to approve every declared domain, "none" to approve none, or a comma-separated list of domains to approve exactly those |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.permissions.links",
  "params": {
    "deviceId": "string",
    "bundleId": "string",
    "domains": "string"
  },
  "id": 1
}
```


### device.apps.terminate

**Terminate an application**

Terminates a running application by bundle ID on the specified device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle ID of the application to terminate |

#### Response

**Type:** `object`

Terminate operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.terminate",
  "params": {
    "deviceId": "string",
    "bundleId": "string"
  },
  "id": 1
}
```


### device.apps.uninstall

**Uninstall an application**

Uninstalls an application from the specified device by its bundle/package ID

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle identifier (iOS) or package name (Android) of the application to uninstall |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.apps.uninstall",
  "params": {
    "deviceId": "string",
    "bundleId": "string"
  },
  "id": 1
}
```


### device.boot

**Boot a device**

Boots the specified device (simulators/emulators only)

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `headed` | `boolean` |  | Show the simulator or emulator window. Defaults to false, which boots the device without a window |

#### Response

**Type:** `object`

Boot operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.boot",
  "params": {
    "deviceId": "string",
    "headed": false
  },
  "id": 1
}
```


### device.clipboard.get

**Read clipboard**

Reads the text currently on the device clipboard

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

Clipboard contents

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.clipboard.get",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.clipboard.set

**Write clipboard**

Replaces the text on the device clipboard, an empty string clears it

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `text` | `string` | ✓ | Text to place on the clipboard |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.clipboard.set",
  "params": {
    "deviceId": "string",
    "text": "string"
  },
  "id": 1
}
```


### device.crashes.get

**Get a crash report**

Returns the full content of a specific crash report by ID. The ID is obtained from device.crashes.list.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | Crash report ID (from device.crashes.list) |

#### Response

**Type:** `object`

Crash report content

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.crashes.get",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.crashes.list

**List crash reports**

Returns a list of crash reports from the specified device. Supports iOS real devices (via crashreport service), iOS simulators (reads from DiagnosticReports), and Android devices (parses adb logcat crash buffer).

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** Array<`object`>

List of crash reports

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.crashes.list",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.dump.ui

**Dump UI hierarchy**

Dumps the UI hierarchy of the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `format` | enum: `json, raw` |  | Output format (json or raw) |
| `full` | `boolean` |  | Include additional elements normally left out, such as the status bar and, on Android, the on-screen keyboard |

#### Response

**Type:** `object`

UI hierarchy data

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.dump.ui",
  "params": {
    "deviceId": "string",
    "format": "json",
    "full": false
  },
  "id": 1
}
```


### device.fold.set

**Fold or unfold a foldable device**

Sets the hinge of a foldable device. Supported on foldable iOS simulators and Android emulators

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `state` | `string` | ✓ | 'folded' (0), 'half-open' (90), 'open' (180), or an angle in degrees between 0 and 180 |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fold.set",
  "params": {
    "deviceId": "string",
    "state": "string"
  },
  "id": 1
}
```


### device.fs.ls

**List files on device**

Lists files and directories at a given path on the device, or in an app's container. Defaults to the device root if no path is given. Supported on Android and iOS Simulator.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` |  | Bundle identifier to list files inside an app's container |
| `remotePath` | `string` |  | Absolute path on the device to list. Defaults to device root if omitted. |

#### Response

**Type:** Array<`object`>

List of file entries

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fs.ls",
  "params": {
    "deviceId": "string",
    "bundleId": "string",
    "remotePath": "string"
  },
  "id": 1
}
```


### device.fs.mkdir

**Create a directory on the device**

Creates a directory at the specified path on the device or in an app's container.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` |  | Bundle identifier to create directory inside an app's container |
| `remotePath` | `string` | ✓ | Absolute path of the directory to create |
| `parents` | `boolean` |  | Create parent directories as needed (like mkdir -p) |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fs.mkdir",
  "params": {
    "deviceId": "string",
    "bundleId": "string",
    "remotePath": "string",
    "parents": false
  },
  "id": 1
}
```


### device.fs.pull

**Pull a file from the device**

Downloads a file from the device and returns its contents as base64. Maximum file size is 1 MB. Supports arbitrary paths on Android and iOS Simulator.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `remotePath` | `string` | ✓ | Absolute path of the file on the device |

#### Response

**Type:** `object`

File contents

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fs.pull",
  "params": {
    "deviceId": "string",
    "remotePath": "string"
  },
  "id": 1
}
```


### device.fs.push

**Push a file to the device**

Uploads a file to the device from base64-encoded content. Maximum file size is 1 MB. For /data/user/ paths on Android, the file is staged via /data/local/tmp and copied with run-as.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `remotePath` | `string` | ✓ | Absolute destination path on the device |
| `content` | `string` | ✓ | Base64-encoded file contents to write. Maximum decoded size is 1 MB. |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fs.push",
  "params": {
    "deviceId": "string",
    "remotePath": "string",
    "content": "string"
  },
  "id": 1
}
```


### device.fs.rm

**Remove a file or directory on the device**

Removes a file or directory at the specified path on the device or in an app's container.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` |  | Bundle identifier to remove files inside an app's container |
| `remotePath` | `string` | ✓ | Absolute path of the file or directory to remove |
| `recursive` | `boolean` |  | Remove directories and their contents recursively (like rm -rf) |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.fs.rm",
  "params": {
    "deviceId": "string",
    "bundleId": "string",
    "remotePath": "string",
    "recursive": false
  },
  "id": 1
}
```


### device.info

**Get device information**

Returns detailed information about the specified device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** [`DeviceInfo`](#deviceinfo)

Device information

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.info",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.io.button

**Press device button**

Presses a physical or virtual button on the device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `button` | `string` | ✓ | Button to press, case-insensitive. All platforms: HOME, POWER (alias LOCK), ENTER. All except iOS simulators: VOLUME_UP, VOLUME_DOWN. Android only: BACK, BACKSPACE, APP_SWITCH, DPAD_UP, DPAD_DOWN, DPAD_LEFT, DPAD_RIGHT, DPAD_CENTER |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.button",
  "params": {
    "deviceId": "string",
    "button": "string"
  },
  "id": 1
}
```


### device.io.doubletap

**Perform double tap gesture**

Performs a double tap gesture at the specified coordinates on the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `x` | `integer` | ✓ | X coordinate for the double tap |
| `y` | `integer` | ✓ | Y coordinate for the double tap |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.doubletap",
  "params": {
    "deviceId": "string",
    "x": 0,
    "y": 0
  },
  "id": 1
}
```


### device.io.drag

**Perform drag gesture**

Presses one finger where the drag starts, optionally holds it still, moves it to where the drag ends and lifts it there

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `from` | `object` | ✓ | Where the drag starts: an element ref, or x and y coordinates |
| `to` | `object` | ✓ | Where the drag ends: an element ref, or x and y coordinates |
| `hold` | `integer` |  | How long the finger stays down before it moves, in milliseconds |
| `duration` | `integer` |  | How long the finger travels, in milliseconds |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.drag",
  "params": {
    "deviceId": "string",
    "from": {
      "ref": "string",
      "x": 0,
      "y": 0
    },
    "to": {
      "ref": "string",
      "x": 0,
      "y": 0
    },
    "hold": 0,
    "duration": 800
  },
  "id": 1
}
```


### device.io.fill

**Fill text field**

Replaces the text of the focused text field; an empty string clears it. Unlike device.io.text, which types key by key, this sets the text in one step: on Android through accessibility, on iOS by clearing the field and typing

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `text` | `string` | ✓ | Text to put in the field, or an empty string to clear it |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.fill",
  "params": {
    "deviceId": "string",
    "text": "string"
  },
  "id": 1
}
```


### device.io.gesture

**Perform custom gesture**

Performs a custom gesture with multiple actions on the device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `actions` | Array<`object`> | ✓ | List of gesture actions to perform: pointerMove, pointerDown, pointerUp and pause (ms), each with a button (finger index). A pause before a finger's pointerDown delays its touch-down, so a second finger can tap after the first lifts (double tap) |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.gesture",
  "params": {
    "deviceId": "string",
    "actions": [
      {}
    ]
  },
  "id": 1
}
```


### device.io.keys

**Press keyboard keys**

Presses one or more key combinations on the device, in order. Each combo is a key with optional modifiers joined by '+', e.g. "cmd+a", "ctrl+shift+z", "backspace". Modifiers: cmd/command/meta, ctrl/control, alt/opt/option, shift, fn. Keys are case-insensitive.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `keys` | Array<`string`> | ✓ | Key combinations to press, in order (e.g. ["cmd+a", "backspace"]) |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.keys",
  "params": {
    "deviceId": "string",
    "keys": [
      "string"
    ]
  },
  "id": 1
}
```


### device.io.longpress

**Perform long press gesture**

Performs a long press gesture at the specified coordinates on the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `x` | `integer` | ✓ | X coordinate for the long press |
| `y` | `integer` | ✓ | Y coordinate for the long press |
| `duration` | `integer` |  | Duration of the long press in milliseconds |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.longpress",
  "params": {
    "deviceId": "string",
    "x": 0,
    "y": 0,
    "duration": 500
  },
  "id": 1
}
```


### device.io.orientation.get

**Get device orientation**

Returns the current orientation of the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

Current device orientation

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.orientation.get",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.io.orientation.set

**Set device orientation**

Sets the orientation of the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `orientation` | `string` | ✓ | Desired orientation |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.orientation.set",
  "params": {
    "deviceId": "string",
    "orientation": "string"
  },
  "id": 1
}
```


### device.io.picker.set

**Turn a picker wheel**

Turns the picker wheel at the given coordinates to a value, iOS only. Typing does not move a wheel; this steps it until it shows the value, and fails when the wheel has no such value or there is no picker wheel at the point. On Android a dropdown is a list: tap its item instead

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `x` | `integer` | ✓ | X coordinate of a point on the picker wheel |
| `y` | `integer` | ✓ | Y coordinate of a point on the picker wheel |
| `value` | `string` | ✓ | Value to turn the wheel to, as the wheel shows it |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.picker.set",
  "params": {
    "deviceId": "string",
    "x": 0,
    "y": 0,
    "value": "string"
  },
  "id": 1
}
```


### device.io.pinch

**Perform two-finger pinch gesture**

Performs a two-finger pinch centered at (x, y) on the device screen. Direction "out" spreads the fingers apart to zoom in, "in" brings them together to zoom out. Omitting x and y pinches around the center of the screen.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `direction` | enum: `in, out` | ✓ | "in" to zoom out or "out" to zoom in |
| `x` | `integer` |  | X coordinate of the pinch center, defaults to the screen center |
| `y` | `integer` |  | Y coordinate of the pinch center, defaults to the screen center |
| `distance` | `integer` |  | Pixels each finger travels, defaults to 200 |
| `duration` | `integer` |  | Duration of the finger movement in milliseconds, defaults to 300 |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.pinch",
  "params": {
    "deviceId": "string",
    "direction": "in",
    "x": 0,
    "y": 0,
    "distance": 0,
    "duration": 0
  },
  "id": 1
}
```


### device.io.scrollUntil

**Swipe until an element is on the screen**

Looks for an element and swipes when it is not on the screen, at most maxScrolls times, in one call: the loop runs on the device. There is no look after the last swipe. Matching and the elements that count are those of device.dump.ui. Android, iOS simulators and iPhones. On iOS the swipe goes toward the element when the tree has it but it is not on the screen, whatever direction says

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `strategy` | enum: `accessibility id, id, class name, text` | ✓ | How value matches. Android: accessibility id (content-desc), id (the whole resource id or only its name), class name or text. iOS: accessibility id and id (the identifier, else the label), class name (the type, with or without XCUIElementType) or text (the label) |
| `value` | `string` | ✓ | What the strategy matches |
| `index` | `integer` |  | Which of the matching elements, in the order of device.dump.ui, default 0 |
| `direction` | enum: `up, down, left, right` |  | The way the finger goes, default up: a swipe up shows what is further down |
| `maxScrolls` | `integer` |  | The most swipes, default 10, at most 100. The swipes end here or at timeout, whichever comes first, also on a list that never ends |
| `percent` | `number` |  | The part of the area to swipe over, through its middle, more than 0 and at most 1, default 0.95 |
| `duration` | `integer` |  | Duration of a swipe in milliseconds, omitted applies the platform default of device.io.swipe |
| `hold` | `integer` |  | Milliseconds the finger stands still before it lifts, default 0. On Android, with about 200 the list does not fling on, and moves as far as the finger did; on iOS the list still moves on after the lift. duration plus hold is at most 30000 |
| `area` | [`Rect`](#rect) |  | Where to swipe, default the first android.widget.ScrollView on the screen on Android, and the whole screen on iOS |
| `stopAtEnd` | `boolean` |  | Stop once a swipe did not move the list, default false |
| `timeout` | `integer` |  | Milliseconds the swipes may take together, default 60000, at most 300000. Checked before every swipe |

#### Response

**Type:** [`ScrollUntilResult`](#scrolluntilresult)

Whether the element came onto the screen

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.scrollUntil",
  "params": {
    "deviceId": "string",
    "strategy": "accessibility id",
    "value": "string",
    "index": 0,
    "direction": "up",
    "maxScrolls": 0,
    "percent": 0,
    "duration": 0,
    "hold": 0,
    "area": {
      "x": 0,
      "y": 0,
      "width": 0,
      "height": 0
    },
    "stopAtEnd": false,
    "timeout": 0
  },
  "id": 1
}
```


### device.io.swipe

**Perform swipe gesture**

Performs a swipe gesture from one coordinate to another on the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `x1` | `integer` | ✓ | Starting X coordinate |
| `y1` | `integer` | ✓ | Starting Y coordinate |
| `x2` | `integer` | ✓ | Ending X coordinate |
| `y2` | `integer` | ✓ | Ending Y coordinate |
| `duration` | `integer` |  | Duration of the swipe in milliseconds, omitted applies the platform default |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.swipe",
  "params": {
    "deviceId": "string",
    "x1": 0,
    "y1": 0,
    "x2": 0,
    "y2": 0,
    "duration": 0
  },
  "id": 1
}
```


### device.io.tap

**Perform tap gesture**

Performs a tap gesture at the specified coordinates on the device screen

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `x` | `integer` | ✓ | X coordinate for the tap |
| `y` | `integer` | ✓ | Y coordinate for the tap |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.tap",
  "params": {
    "deviceId": "string",
    "x": 0,
    "y": 0
  },
  "id": 1
}
```


### device.io.text

**Input text**

Inputs the specified text on the device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `text` | `string` | ✓ | Text to input |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.io.text",
  "params": {
    "deviceId": "string",
    "text": "string"
  },
  "id": 1
}
```


### device.location.clear

**Clear device location override**

Removes a location override, restoring the location the device reports on its own. On Android emulators, which have no real location, it restores the coordinates the emulator boots with

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.location.clear",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.location.set

**Override device location**

Overrides the GPS location reported by the device. On iOS 17+ physical devices the override only lasts as long as the mobilecli process that set it

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `latitude` | `number` | ✓ | Latitude in degrees, between -90 and 90 |
| `longitude` | `number` | ✓ | Longitude in degrees, between -180 and 180 |

#### Response

**Type:** `object`

Simulated location

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.location.set",
  "params": {
    "deviceId": "string",
    "latitude": 0,
    "longitude": 0
  },
  "id": 1
}
```


### device.logs

**Start device log streaming**

Creates a log streaming session for the specified device and returns the URL to connect to. Supported on iOS real devices, iOS simulators, and Android devices.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `limit` | `integer` |  | Stop the stream after this many log entries (0 or omitted for unlimited) |
| `filters` | Array<`string`> |  | Filters applied to every entry, ANDed together. Each is 'key=value' to include or 'key!=value' to exclude, matched exactly. Valid keys: pid, process, tag, level, subsystem, category, message |

#### Response

**Type:** `object`

Log streaming session. Connect to sessionUrl to receive application/x-ndjson, one JSON log entry per line. The session expires one minute after creation and accepts a single connection.

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.logs",
  "params": {
    "deviceId": "string",
    "limit": 0,
    "filters": [
      "string"
    ]
  },
  "id": 1
}
```


### device.network.abort

**Abort a paused network request**

Makes a paused request fail in the app as a network error. Repeating the call returns the outcome of the first one, for the last 10,000 requests of the session, and a different answer to the same request is refused.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |
| `requestId` | `string` | ✓ | requestId of the paused request |
| `errorCode` | `string` |  | Kind of failure, such as `timedout` or `connectionrefused` |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.abort",
  "params": {
    "deviceId": "string",
    "sessionId": "string",
    "requestId": "string",
    "errorCode": "string"
  },
  "id": 1
}
```


### device.network.continue

**Continue a paused network request**

Lets a paused request go to the real server, with optional overrides, also when it was fetched already. Repeating the call returns the outcome of the first one, for the last 10,000 requests of the session, and a different answer to the same request is refused. The body can be at most 4 MiB and the encoded answer 6 MiB, larger ones are refused and the request stays paused.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |
| `requestId` | `string` | ✓ | requestId of the paused request |
| `url` | `string` |  | Replaces the URL |
| `method` | `string` |  | Replaces the HTTP method |
| `headers` | `object` |  | Request headers to add or replace. The others are kept |
| `body` | `string` |  | Replaces the request body, base64-encoded. An empty string is an empty body |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.continue",
  "params": {
    "deviceId": "string",
    "sessionId": "string",
    "requestId": "string",
    "url": "string",
    "method": "string",
    "headers": {},
    "body": "string"
  },
  "id": 1
}
```


### device.network.disable

**Stop intercepting an app's network requests**

Ends the session. Requests that are still paused continue unchanged, or fail when they were fetched. Safe to repeat.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.disable",
  "params": {
    "deviceId": "string",
    "sessionId": "string"
  },
  "id": 1
}
```


### device.network.enable

**Start intercepting an app's network requests**

Attaches to a debuggable app and pauses every HTTP request it can intercept until each is answered with device.network.fulfill, device.network.continue or device.network.abort. There is no filter: the client continues the requests it does not care about. Returns once interception is on. The session stays with this app when a permission dialog covers it, and closes when nobody polls it for 60 seconds. Only one listener can run per device, this one or `mobilecli network listen`. Attaching can take well over 10 seconds on iOS.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `bundleId` | `string` | ✓ | Bundle identifier (iOS) or package name (Android) of the app. It must be in the foreground |

#### Response

**Type:** `object`

The new session

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.enable",
  "params": {
    "deviceId": "string",
    "bundleId": "string"
  },
  "id": 1
}
```


### device.network.fetch

**Get the real response of a paused network request**

Makes the app send a paused request, with optional overrides, and gives the response to the client instead of the app. Returns at once, and the response or the error comes as a `fetched` event of device.network.poll. The request stays paused, to be answered or fetched again. It is never sent again by itself: if the session ends or no answer comes, it fails in the app. Repeating a call with the same fetchId does not send the request again. Refused while another fetch of the request is running, and once the request is answered.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |
| `requestId` | `string` | ✓ | requestId of the paused request |
| `fetchId` | `string` | ✓ | ID chosen by the client for this fetch, which its event carries. Unique for the request, at most 256 bytes |
| `url` | `string` |  | Replaces the URL |
| `method` | `string` |  | Replaces the HTTP method |
| `headers` | `object` |  | Request headers to add or replace. The others are kept |
| `body` | `string` |  | Replaces the request body, base64-encoded. An empty string is an empty body |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.fetch",
  "params": {
    "deviceId": "string",
    "sessionId": "string",
    "requestId": "string",
    "fetchId": "string",
    "url": "string",
    "method": "string",
    "headers": {},
    "body": "string"
  },
  "id": 1
}
```


### device.network.fulfill

**Fulfill a paused network request**

Answers a paused request with a response you supply. The request never reaches the server. Repeating the call returns the outcome of the first one, for the last 10,000 requests of the session, and a different answer to the same request is refused. The body can be at most 4 MiB and the encoded answer 6 MiB, larger ones are refused and the request stays paused.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |
| `requestId` | `string` | ✓ | requestId of the paused request |
| `status` | `integer` |  | HTTP status code |
| `headers` | `object` |  | Response headers |
| `body` | `string` |  | Response body, base64-encoded. An empty string is an empty body |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.fulfill",
  "params": {
    "deviceId": "string",
    "sessionId": "string",
    "requestId": "string",
    "status": 200,
    "headers": {},
    "body": "string"
  },
  "id": 1
}
```


### device.network.poll

**Wait for paused network requests and fetched responses**

Returns the events that were not acknowledged yet, waiting for one if there are none: a request that was paused, or the result of a device.network.fetch. Pass the cursor of each reply to the next call. Events are returned again until then, so a lost reply can be asked for again. A reply is at most 8 MiB, the rest comes with the next call. Fails with an error whose data starts with `network session` when the session is over.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `sessionId` | `string` | ✓ | Session ID from device.network.enable |
| `cursor` | `integer` |  | Cursor of the last reply received, which acknowledges its events. Omit on the first call |
| `timeout` | `integer` |  | How long to wait for an event, in milliseconds, at most 20000 |

#### Response

**Type:** `object`

Events, oldest first. Empty when none came in time

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.network.poll",
  "params": {
    "deviceId": "string",
    "sessionId": "string",
    "cursor": 0,
    "timeout": 20000
  },
  "id": 1
}
```


### device.reboot

**Reboot a device**

Reboots the specified device (simulators/emulators only)

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

Reboot operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.reboot",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.screencapture

**Start screen capture streaming**

Starts screen capture streaming for the specified device. Supports the MJPEG and AVC (H.264) formats on real devices, Android emulators, and iOS simulators.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `format` | enum: `mjpeg, avc` |  | Video format - 'mjpeg' for MJPEG stream or 'avc' for H.264 stream |
| `quality` | `integer` |  | Video quality (only used for MJPEG format) |
| `scale` | `number` |  | Video scale factor |

#### Response

**Type:** `object`

Streaming session. Connect to sessionUrl to receive the stream (multipart/x-mixed-replace for MJPEG, video/h264 for AVC). The session expires one minute after creation and accepts a single connection.

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.screencapture",
  "params": {
    "deviceId": "string",
    "format": "mjpeg",
    "quality": 0,
    "scale": 0
  },
  "id": 1
}
```


### device.screenshot

**Take a screenshot of a device**

Captures a screenshot from the specified device and returns it as base64 data

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `format` | enum: `png, jpeg` |  | Image format (png or jpeg) |
| `quality` | `integer` |  | Image quality (1-100, only used for JPEG) |
| `scale` | `number` |  | Scale factor for the screenshot (0.0-1.0, default 1.0) |
| `maxSize` | `integer` |  | Maximum of width/height in pixels, keeping aspect ratio; takes precedence over scale (0 means no limit) |
| `clip` | [`Rect`](#rect) |  | Optional rectangle to crop the screenshot to, in screen coordinates |

#### Response

**Type:** [`ScreenshotResult`](#screenshotresult)

Screenshot data

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.screenshot",
  "params": {
    "deviceId": "string",
    "format": "png",
    "quality": 1,
    "scale": 1,
    "maxSize": 0,
    "clip": {
      "x": 0,
      "y": 0,
      "width": 0,
      "height": 0
    }
  },
  "id": 1
}
```


### device.settings.apply

**Apply device settings**

Applies device-level settings. Only the settings provided are changed

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `animations` | enum: `on, off` |  | Toggle animations. On Android, those of the system. On an iOS simulator, the UIKit animations of the app in front, until it exits. Ignored on real iOS devices |
| `appearance` | enum: `light, dark` |  | System appearance |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.settings.apply",
  "params": {
    "deviceId": "string",
    "animations": "on",
    "appearance": "light"
  },
  "id": 1
}
```


### device.shutdown

**Shutdown a device**

Shuts down the specified device (simulators/emulators only)

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

Shutdown operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.shutdown",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.url

**Open URL**

Opens the specified URL on the device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `url` | `string` | ✓ | URL to open |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.url",
  "params": {
    "deviceId": "string",
    "url": "string"
  },
  "id": 1
}
```


### device.voiceover.get

**Get VoiceOver state**

Reports whether VoiceOver is on. Requires iOS 27 or later, on a simulator or a real device

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

VoiceOver state

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.voiceover.get",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.voiceover.move

**Move the VoiceOver cursor**

Moves the VoiceOver cursor and returns what VoiceOver speaks for the element it lands on. Requires VoiceOver to be on; 'in' and 'out' need VoiceOver's Navigation Style set to Groups

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `direction` | enum: `next, previous, in, out` | ✓ | 'next', 'previous', 'in' (into a container) or 'out' (out of a container) |

#### Response

**Type:** `object`

VoiceOver speech

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.voiceover.move",
  "params": {
    "deviceId": "string",
    "direction": "next"
  },
  "id": 1
}
```


### device.voiceover.set

**Turn VoiceOver on or off**

Turns VoiceOver on or off. Requires iOS 27 or later. VoiceOver stays on after mobilecli exits, and while it is on a tap focuses an element instead of activating it

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `enabled` | `boolean` | ✓ | true to turn VoiceOver on, false to turn it off |

#### Response

**Type:** `object`

VoiceOver state

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.voiceover.set",
  "params": {
    "deviceId": "string",
    "enabled": false
  },
  "id": 1
}
```


### device.voiceover.speech

**Read VoiceOver speech**

Returns what VoiceOver speaks for the element it is focused on. Requires VoiceOver to be on

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** `object`

VoiceOver speech

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.voiceover.speech",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.webview.content

**Get webview HTML content**

Returns the full outer HTML of the page currently loaded in the attached webview.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |

#### Response

**Type:** `string`

Full outer HTML of the page

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.content",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.webview.evaluate

**Evaluate JavaScript in webview**

Evaluates a JavaScript expression in the attached webview and returns the JSON-serialized result. Throws WebViewEvaluateError if the script throws.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |
| `expression` | `string` | ✓ | JavaScript expression to evaluate. May be a function body invoked with args. |
| `args` | `array` |  | Arguments passed to the expression when it is a function body |

#### Response

**Type:** `object`

Serialized return value

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.evaluate",
  "params": {
    "deviceId": "string",
    "id": "string",
    "expression": "string",
    "args": []
  },
  "id": 1
}
```


### device.webview.goBack

**Navigate back in webview history**

Navigates one step back in the attached webview's session history.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.goBack",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.webview.goForward

**Navigate forward in webview history**

Navigates one step forward in the attached webview's session history.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.goForward",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.webview.goto

**Navigate webview to URL**

Navigates the attached webview to the given URL and optionally waits for a load state.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |
| `url` | `string` | ✓ | URL to navigate to |
| `waitUntil` | enum: `load, domcontentloaded` |  | Load state to wait for after navigation |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.goto",
  "params": {
    "deviceId": "string",
    "id": "string",
    "url": "string",
    "waitUntil": "load"
  },
  "id": 1
}
```


### device.webview.list

**List webviews**

Returns all embedded webviews currently visible in the foreground app on the device. When the foreground app is Chrome on Android or Safari on iOS, returns its tabs instead.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |

#### Response

**Type:** Array<[`WebView`](#webview)>

List of embedded webviews

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.list",
  "params": {
    "deviceId": "string"
  },
  "id": 1
}
```


### device.webview.query

**Query DOM elements in webview**

Finds elements matching a CSS selector and returns their tag, text, id, class, value, and href.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |
| `selector` | `string` | ✓ | CSS selector to match elements against |

#### Response

**Type:** Array<`object`>

Matched DOM elements

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.query",
  "params": {
    "deviceId": "string",
    "id": "string",
    "selector": "string"
  },
  "id": 1
}
```


### device.webview.reload

**Reload webview**

Reloads the current page in the attached webview.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |
| `waitUntil` | enum: `load, domcontentloaded` |  | Load state to wait for after reload |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.reload",
  "params": {
    "deviceId": "string",
    "id": "string",
    "waitUntil": "load"
  },
  "id": 1
}
```


### device.webview.title

**Get webview title**

Returns the document title (document.title) of the page currently loaded in the attached webview.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |

#### Response

**Type:** `string`

Document title

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.title",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.webview.url

**Get webview URL**

Returns the current top-level URL (location.href) of the attached webview.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |

#### Response

**Type:** `string`

Current top-level URL

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.url",
  "params": {
    "deviceId": "string",
    "id": "string"
  },
  "id": 1
}
```


### device.webview.waitForLoadState

**Wait for webview load state**

Polls the attached webview server-side until the requested load state is reached or the timeout elapses.

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `deviceId` | `string` | ✓ | ID of the target device |
| `id` | `string` | ✓ | WebView ID from device.webview.list |
| `state` | enum: `load, domcontentloaded` |  | Load state to wait for |
| `timeout` | `integer` |  | Timeout in milliseconds |

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "device.webview.waitForLoadState",
  "params": {
    "deviceId": "string",
    "id": "string",
    "state": "load",
    "timeout": 30000
  },
  "id": 1
}
```


### devices.list

**List all connected devices**

Returns a list of all connected mobile devices (iOS and Android)

#### Parameters

| Name | Type | Required | Description |
|------|------|----------|-------------|
| `includeOffline` | `boolean` |  | Include offline devices in the list |
| `platform` | enum: `ios, android` |  | Filter devices by platform (ios or android) |
| `type` | `string` |  | Filter devices by type (device or simulator) |

#### Response

**Type:** Array<[`Device`](#device)>

List of connected devices

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "devices.list",
  "params": {
    "includeOffline": false,
    "platform": "ios",
    "type": "string"
  },
  "id": 1
}
```


### server.info

**Get server information**

Returns the server name and version

#### Response

**Type:** [`ServerInfo`](#serverinfo)

Server information

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "server.info",
  "params": {},
  "id": 1
}
```


### server.shutdown

**Shutdown the server**

Initiates a graceful server shutdown

#### Response

**Type:** [`SuccessResult`](#successresult)

Operation result

#### Example Request

```json
{
  "jsonrpc": "2.0",
  "method": "server.shutdown",
  "params": {},
  "id": 1
}
```


## Error Codes

| Code | Name | Message | Description |
|------|------|---------|-------------|
| `-32700` | **ParseError** | Parse error | Invalid JSON was received by the server |
| `-32600` | **InvalidRequest** | Invalid Request | The JSON sent is not a valid Request object |
| `-32601` | **MethodNotFound** | Method not found | The method does not exist or is not available |
| `-32602` | **InvalidParams** | Invalid params | Invalid method parameters |
| `-32603` | **InternalError** | Internal error | Internal JSON-RPC error |
| `-32000` | **ServerError** | Server error | Unexpected internal server error |
| `-32010` | **DeviceNotFound** | Device not found | The specified device does not exist |
| `-32050` | **DeviceTimeout** | Device timeout | The device did not respond in time |
| `-32100` | **WebViewNotFound** | Webview not found | The supplied webview id does not match any currently-attached webview |
| `-32101` | **WebViewSessionExpired** | Webview session expired | The session is no longer valid; the client must re-attach to the webview |
| `-32102` | **WebViewNodeNotFound** | Webview node not found | The supplied node id is stale because the DOM has mutated; the client must re-query |
| `-32103` | **WebViewNavigationFailed** | Webview navigation failed | The webview did not reach the requested load state in time |
| `-32104` | **WebViewEvaluateError** | Webview evaluate error | The script passed to device.webview.evaluate threw an exception |

## Schemas

### Device

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `id` | `string` | ✓ | Unique device identifier |
| `name` | `string` | ✓ | Device name |
| `platform` | enum: `ios, android` | ✓ | Device platform |
| `status` | `string` | ✓ | Device connection status |
| `model` | `string` | ✓ | Device model |
| `provider` | [`DeviceProvider`](#deviceprovider) |  | Provider information for this device |

### DeviceInfo

Detailed device information

`object`

### DeviceProvider

Describes where the device is provided from

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `type` | `string` | ✓ | Provider type (e.g. 'mobilenext', 'local') |
| `allocationId` | `string` |  | Allocation identifier for this device |

### NetworkEvent

An HTTP request an app is waiting on

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `type` | `string` | ✓ | Always `paused` |
| `requestId` | `string` | ✓ | Pass to device.network.fulfill, continue, abort or fetch. Unique while the app process lives |
| `method` | `string` | ✓ | HTTP method |
| `url` | `string` | ✓ | Full URL |
| `headers` | `object` | ✓ | Request headers |
| `body` | `any` | ✓ | Request body, base64-encoded, or null when there is none |
| `bodyTruncated` | `boolean` |  | true when the body is over 256 KiB and only its start is in body |
| `stack` | `string` | ✓ | Which hook caught the request: `okhttp` or `urlsession` |

### NetworkFetchedEvent

The result of a device.network.fetch: a response, or an error and then none of the response fields

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `type` | `string` | ✓ | Always `fetched` |
| `requestId` | `string` | ✓ | The paused request |
| `fetchId` | `string` | ✓ | fetchId of the call |
| `url` | `string` |  | URL of the response, after redirects |
| `status` | `integer` |  | HTTP status code |
| `statusText` | `string` |  | Reason phrase of the status line. Empty with HTTP/2, and on iOS |
| `headers` | `object` |  | Response headers. Repeated ones are joined with a comma, and `set-cookie` with a line break, except on iOS |
| `body` | `string` |  | Response body, base64-encoded |
| `error` | `string` |  | Why there is no response |
| `canceled` | `boolean` |  | true when the app cancelled the request or stopped waiting for it. It cannot be answered any more |

### Rect

Rectangle in pixels

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `x` | `integer` | ✓ |  |
| `y` | `integer` | ✓ |  |
| `width` | `integer` | ✓ |  |
| `height` | `integer` | ✓ |  |

### ScreenshotResult

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `format` | enum: `png, jpeg` | ✓ | Image format |
| `data` | `string` | ✓ | Base64 encoded image data with data URI prefix |

### ScrollUntilResult

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `found` | `boolean` | ✓ | The element is on the screen |
| `scrolls` | `integer` | ✓ | The swipes made |
| `endReached` | `boolean` | ✓ | A swipe did not move the list |
| `matches` | `integer` | ✓ | The elements that matched in the last look |
| `noScrollArea` | `boolean` |  | No area was given, and the screen has no ScrollView to swipe in (Android) |
| `timedOut` | `boolean` |  | The swipes took longer than timeout |
| `element` | `object` |  | The element that was found, as device.dump.ui lists it |

### ServerInfo

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `name` | `string` | ✓ | Server name |
| `version` | `string` | ✓ | Server version |

### SuccessResult

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `status` | enum: `ok` | ✓ | Operation status |

### WebView

An embedded webview attached to the foreground app

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `id` | `string` | ✓ | Stable handle for this webview within the device session |
| `url` | `string` | ✓ | Current top-level URL |
| `title` | `string` | ✓ | document.title |
| `bundleId` | `string` | ✓ | Bundle ID (iOS) or package name (Android) of the host app |
| `processName` | `string` |  | Host process name or identifier |
| `bounds` | [`Rect`](#rect) | ✓ | Webview position on screen, in screen coordinates |
| `isVisible` | `boolean` | ✓ | True when the webview has non-zero on-screen bounds |
