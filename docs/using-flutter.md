# Flutter apps

Flutter draws its whole UI into one native view. The OS accessibility tree only
sees what Flutter publishes to it: merged, typeless nodes, and nothing at all for
widgets without semantics (icon-only buttons, `CustomPaint`, app bar titles on
iOS). So for Flutter apps `mobilecli dump ui` reads the live render tree from the
Dart VM service instead, and falls back to the accessibility dump when it can't.

## Requirements

- A **debug or profile** build. Release builds have no Dart VM service.
- The app must be in the **foreground**.
- Nothing else: no `flutter run`, no extra flags, no app changes.

## How it works per platform

All three share the same walk: connect to the VM service over WebSocket, find the
root `RenderView`, walk render objects with `invoke` (no expression compiler
needed, so a normally-launched app works), read each node's bounds via
`localToGlobal`, and read labels/roles from its `debugSemantics`. Semantics are
enabled for the duration of the dump and disposed afterwards. The only
platform-specific part is getting the VM service URI (port + auth token).

| Platform | Flutter detection | VM service URI | Reaching it |
|---|---|---|---|
| Android | app is debuggable and the injected agent finds `FlutterJNI` | agent calls `FlutterJNI.getVMServiceUri()` in-process | `adb forward` to the device port |
| iOS simulator | app bundle contains `Frameworks/Flutter.framework` | mDNS `_dartVmService._tcp` (what `flutter attach` uses), only the service the foreground app's process listens on; that process's lines in the simulator log as fallback | direct, the app runs on the Mac's loopback; through `flutter run`'s DDS while it is attached |
| iOS device | app's Info.plist advertises `_dartVmService._tcp` (Flutter adds it to debug/profile builds) | mDNS `_dartVmService._tcp`, which also reaches the Mac over the USB link; the injected agent reading `engine.publisher.url` is the fallback | port forward over the go-ios tunnel |

On a real iOS device nothing is attached to the app unless mDNS finds no VM
service: injecting the agent attaches a debugger, which pauses the app for a few
seconds and only works on debuggable builds. The app only advertises over mDNS once the user has allowed the Local
Network prompt. The render-tree walk uses debug-only framework APIs
(`debugDescribeChildren`, `debugSemantics`), so a profile build on an iOS device
connects fine but yields no elements and falls back to the accessibility dump.

Coordinates: Android is scaled from logical to physical pixels using the device
density; iOS reports logical points, so no scaling.

## What you get

Elements carry the Flutter render type (`Text`, `CustomPaint`, `Image`...) and,
where semantics exist, `label`, `value`, `identifier` (from `Semantics(identifier:)`),
`placeholder`, `checked`, `selected`, `focused`, `enabled`. Types are refined to
`TextField`, `Button`, `Checkbox`, `Radio`, `Switch`, `Slider`, `Link`, `Header`
so `getByRole` works. A control such as a `CheckboxListTile` is one element, not
its inner label and box.

Only what is on screen is reported. A subtree its parent keeps offstage is left
out: the routes under the top one, the inactive children of an `IndexedStack`,
the child of an `Offstage`, a list row kept alive after it scrolled away.

## Is it working?

The dump runs in the daemon, which logs how it went only if it was started with
`-v`. Stop the running one, so that the next command starts it that way. This also
ends any recording or log stream in progress:

```sh
mobilecli daemon stop
mobilecli dump ui -v
```

Look for one of these lines in the daemon's log, `~/.mobilecli/daemon.log`:

```
flutter: render-tree dump produced 42 elements in 1.2s     # VM service path used
flutter: vmServiceUri for com.example.app: not a flutter app  # not Flutter, a11y dump used
flutter: no Dart VM service of ... could be confirmed on this simulator (release build, ...)  # sim: a11y dump used
flutter: render-tree dump failed, falling back: ...        # VM path broke, a11y dump used
```

Without the log, the tell is in the output: the accessibility dump reports generic
types (`android.view.View`, `Other`) and no `CustomPaint` or `Text` types.

## Demo app

[mobilewright-examples/flutter](https://github.com/mobile-next/mobilewright-examples/tree/main/flutter)
is a small app built to expose the gaps. Build it debug, open it, and dump:

```sh
cd mobilewright-examples/flutter
flutter build apk --debug              # or: flutter build ios --simulator --debug
mobilecli apps install build/app/outputs/flutter-apk/app-debug.apk
mobilecli apps launch com.example.flutter_demo
mobilecli dump ui --format text
```

With the VM service path these show up; with the accessibility dump they are
missing or degraded:

| Element | Accessibility dump | VM service |
|---|---|---|
| Icon-only "+" button | unlabeled view on Android, missing on iOS | `Button` with bounds |
| "Premium package" row, app bar title | missing on iOS | present |
| `ListTile` with trailing button | merged into one node | separate elements |
| `CustomPaint` chart | invisible | `CustomPaint` with bounds |
| Empty `TextField` with `labelText` | hint only, or nothing on Android <= 14 | `TextField` with label |
| Widget types, `Semantics` identifiers | lost | present |
