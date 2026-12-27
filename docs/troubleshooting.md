# Troubleshooting

## iPad: the agent stops responding, or taps and the UI dump stop working

On iPad, the agent needs apps to run full screen. With multitasking on (windowed
apps, Stage Manager, Split View or Slide Over), the agent doesn't get the
callbacks it relies on. It can stop responding after about 30 seconds, and taps,
UI dumps and screen streaming can fail.

Turn multitasking off before you automate an iPad, on real devices and simulators.

**iPadOS 26 and later:** Settings → Multitasking & Gestures → **Full Screen Apps**.

<img src="screenshots/ipad-multitasking-full-screen-apps.png" alt="Settings, Multitasking & Gestures, with Full Screen Apps selected" width="500">

**iPadOS 17 and 18:** Settings → Multitasking & Gestures (on iPadOS 17: Home Screen
& Multitasking). Turn off **Stage Manager** and **Allow Multiple Apps**.

See [#428](https://github.com/mobile-next/mobilecli/issues/428).

## iOS simulator: "macOS does not allow control of this app"

`device settings apply --animations`, `network listen` and the webview commands
work inside the app in front, so macOS must let mobilecli control it.

- Apple's own apps, such as Settings, can never be controlled. Use an app that you
  installed.
- For any other app, check that developer tools may control other processes, with
  `DevToolsSecurity -status`. It is usually on already where Xcode is used. If it is
  off, turn it on once per Mac with `sudo DevToolsSecurity -enable`.
