## [1.0.33](https://github.com/mobile-next/mobilecli/releases/tag/1.0.33) (2027-01-01)
* Feat(android): `device info` gives the `density` of the screen in `screenSize`: the pixels in one density-independent pixel (dp), for clients that turn dp into pixels. iOS does not have it, its `scale` already is the pixels in one point ([#742](https://github.com/mobile-next/mobilecli/pull/742)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Perf(ios): `io keys` presses a run of characters, `space` and `backspace` in one event, so 16 backspaces take under a second instead of more than 5. Needs the new agent, run `mobilecli agent install` ([#686](https://github.com/mobile-next/mobilecli/pull/686)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Perf(ios): `io picker set` waits for the animations of the app to end before it turns the wheel, instead of looking the wheel up twice, which saves about 130 ms per call. Needs the new agent ([#676](https://github.com/mobile-next/mobilecli/pull/676)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Fix(ios): `io keys forwarddelete` deletes the character after the cursor. It left the text as it was, or put a stray character in it on iOS 26. Needs the new agent ([#685](https://github.com/mobile-next/mobilecli/pull/685)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Fix(android): `io text` takes `\b` and `\x7F` anywhere in the text, and presses Backspace and forward delete for them. Text such as `hello\b\b` failed with `text has characters the keyboard cannot type` before ([#782](https://github.com/mobile-next/mobilecli/pull/782))
* Fix(android): an Android 11 (API 30) emulator is listed under its AVD name, as newer ones are, and not under its adb serial, so `device boot` finds the emulator it started. Scripts that pass the serial, such as `emulator-5556`, now get `device not found` ([#750](https://github.com/mobile-next/mobilecli/pull/750)), reported by [@YichengQiao](https://github.com/YichengQiao), thanks to [@wswebcreation](https://github.com/wswebcreation)

## [1.0.32](https://github.com/mobile-next/mobilecli/releases/tag/1.0.32) (2026-12-29)
* Fix(ios): network interception works with up to 256 requests waiting at once. With 64 or more it was lost after 10 seconds, and the requests went to the real server ([#779](https://github.com/mobile-next/mobilecli/pull/779))
* Fix(network): a `POST` can be continued or fetched as a `GET`, with `network continue --method`, `device.network.continue` and `device.network.fetch`. It failed on iOS and Android. On Android, a `GET` can become a `POST` too ([#779](https://github.com/mobile-next/mobilecli/pull/779))
* Fix(android): a changed `content-type` header reaches the server, instead of being replaced by the original one. For a request body that cannot be read, such as one over 256 KiB, changing only its type is now an error ([#779](https://github.com/mobile-next/mobilecli/pull/779))
* Fix(ios): a paused request whose body cannot be read, because it is a stream or over 256 KiB, has `bodyTruncated`, instead of looking like it has no body ([#779](https://github.com/mobile-next/mobilecli/pull/779))

## [1.0.31](https://github.com/mobile-next/mobilecli/releases/tag/1.0.31) (2026-12-28)
* Feat(server): network interception over JSON-RPC, for clients of `mobilecli server`. `device.network.enable` pauses every request of the app in front, `device.network.poll` returns them, `device.network.fulfill`, `device.network.continue` and `device.network.abort` answer them, and `device.network.disable` ends the session. See [docs/network-interception.md](https://github.com/mobile-next/mobilecli/blob/main/docs/network-interception.md#from-the-json-rpc-api) ([#764](https://github.com/mobile-next/mobilecli/pull/764))
* Feat(server): new `device.network.fetch` gets the real response of a paused request, so a client can change it before the app sees it, like Playwright's `route.fetch()` ([#766](https://github.com/mobile-next/mobilecli/pull/766))
* Feat(simulator): `device settings apply --animations=off` works on iOS simulators, where it did nothing before. It turns off the UIKit animations of the app in front, until that app exits ([#765](https://github.com/mobile-next/mobilecli/pull/765))
* Perf(simulator): the first `network listen` or `webview` command in an app starts in under a second instead of more than 5, without `lldb`. Intel Macs still use `lldb` ([#765](https://github.com/mobile-next/mobilecli/pull/765), [#768](https://github.com/mobile-next/mobilecli/pull/768))
* Fix(android): accessibility services such as TalkBack, password managers and dictation keep running while mobilecli is connected, instead of being suspended until its device server exits ([#771](https://github.com/mobile-next/mobilecli/pull/771)), reported by [@Brikas](https://github.com/Brikas), thanks to [@YichengQiao](https://github.com/YichengQiao)
* Fix(android): `dump ui` lists a web page with a title as one `WebView` instead of two nested ones, and keeps the title. Scripts that read the inner `WebView` find one level less ([#739](https://github.com/mobile-next/mobilecli/pull/739)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(android): `dump ui` no longer fails with `Killed` on emulators with a debuggable system image when an element disappears while the screen is read ([#770](https://github.com/mobile-next/mobilecli/pull/770)), reported by [@jt-chihara](https://github.com/jt-chihara), thanks to [@YichengQiao](https://github.com/YichengQiao)
* Fix(android): `devices` and `device boot` find the emulators in `ANDROID_AVD_HOME` when it is set. Run `mobilecli daemon stop` after changing it ([#775](https://github.com/mobile-next/mobilecli/pull/775)), reported by [@wswebcreation](https://github.com/wswebcreation), thanks to [@YichengQiao](https://github.com/YichengQiao)
* Fix(android): `dump ui --format raw` returns valid XML when it falls back to `uiautomator`, without the status line at the end ([#774](https://github.com/mobile-next/mobilecli/pull/774)), thanks to [@YichengQiao](https://github.com/YichengQiao)
* Fix(ios): `network continue` with an empty body no longer sends the old `Content-Length`, which left the server waiting, and a request answered just before `network listen` ends gets that answer instead of the real response ([#764](https://github.com/mobile-next/mobilecli/pull/764), [#766](https://github.com/mobile-next/mobilecli/pull/766))
* Fix(daemon): two clients starting the daemon at the same moment no longer leave a wrong or missing pid file, which could restart a working daemon or make newer methods fail with `method not found` ([#744](https://github.com/mobile-next/mobilecli/pull/744), [#764](https://github.com/mobile-next/mobilecli/pull/764))

## [1.0.30](https://github.com/mobile-next/mobilecli/releases/tag/1.0.30) (2026-12-25)
* Feat(network): new `network listen`, `continue`, `fulfill` and `abort` commands capture an app's network requests on Android and iOS, and can pause, change, answer or block them. On real iOS devices the agent is loaded into the app without re-signing it. See [docs/network-interception.md](https://github.com/mobile-next/mobilecli/blob/main/docs/network-interception.md) ([#554](https://github.com/mobile-next/mobilecli/pull/554))
* Fix(ios): a `%` in a request or response, such as a percent-encoded URL passed to `io text`, no longer crashes the agent, and neither does an app in front whose bundle ID contains `%`. Needs the new agent, run `mobilecli agent install` ([GHSA-28xg-p2fw-5rh8](https://github.com/mobile-next/mobilecli/security/advisories/GHSA-28xg-p2fw-5rh8)), reported and fixed by [@a1573595](https://github.com/a1573595)
* Fix(server): `device.io.tap`, `device.io.longpress` and `device.io.swipe` reject a missing or `null` coordinate with `'x' is required`, instead of reading it as 0 and touching the edge of the screen ([#701](https://github.com/mobile-next/mobilecli/pull/701), [#723](https://github.com/mobile-next/mobilecli/pull/723)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(ios): `io button VOLUME_UP` and `VOLUME_DOWN` fail on a simulator, which has no volume buttons, instead of reporting success and pressing nothing. Needs the new agent ([#703](https://github.com/mobile-next/mobilecli/pull/703)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(ios): `apps clear` succeeds on a simulator when `cfprefsd` is not running, such as on a second clear in a row ([#688](https://github.com/mobile-next/mobilecli/pull/688)), thanks to [@m-landowski](https://github.com/m-landowski)
* Fix(ios): `device voiceover` and `device fold` say to reinstall the agent when it is too old for them, instead of `Method not found` ([#722](https://github.com/mobile-next/mobilecli/pull/722)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(ios): when the H.264 app is missing on a real device, the error names `devicekit.h264.ipa` and how to install it, instead of `devicekit-ios` ([#720](https://github.com/mobile-next/mobilecli/pull/720)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(ios): re-signing errors on Linux and Windows name the server parameters `p12`, `p12Password` and `provisioningProfile` next to the command line flags ([#707](https://github.com/mobile-next/mobilecli/pull/707), [#721](https://github.com/mobile-next/mobilecli/pull/721)), thanks to [@a1573595](https://github.com/a1573595)
* Fix(windows): `daemon stop` and the daemon restart after an upgrade no longer wait 10 seconds and fail when another process holds a handle to the daemon that has exited ([#680](https://github.com/mobile-next/mobilecli/pull/680)), thanks to [@YichengQiao](https://github.com/YichengQiao)

## [1.0.29](https://github.com/mobile-next/mobilecli/releases/tag/1.0.29) (2026-12-17)
* Feat(simulator): `screencapture --format avc` streams iOS simulators as H.264, at 60 fps by default, with live bitrate changes and key frame requests, so a simulator can be shared over WebRTC like a real device. No agent is needed on the simulator for it ([#667](https://github.com/mobile-next/mobilecli/pull/667))
* Fix(ios): `dump ui` waits until the app's animations end before reading the screen, for at most 2 seconds, as it already does on Android. A tap on a sheet or alert that has just opened is no longer lost. This fixes tests that started failing on simulators with 1.0.28 ([#668](https://github.com/mobile-next/mobilecli/pull/668)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Fix(ios): `dump ui` always returns `elements`, as an empty list when the screen has none, instead of leaving the field out ([#668](https://github.com/mobile-next/mobilecli/pull/668)), reported by [@NginxL](https://github.com/NginxL) and [@philogical](https://github.com/philogical)
* Fix(ios): `device location clear` succeeds when no location was set, on iOS 17 and later, without starting the tunnel or mounting the developer disk image ([#669](https://github.com/mobile-next/mobilecli/pull/669), [#670](https://github.com/mobile-next/mobilecli/pull/670))
* Fix(ios): an app that was just left for the home screen is no longer brought back when the agent starts on a simulator ([#666](https://github.com/mobile-next/mobilecli/pull/666), [#670](https://github.com/mobile-next/mobilecli/pull/670))

## [1.0.28](https://github.com/mobile-next/mobilecli/releases/tag/1.0.28) (2026-12-16)
* Feat(ios): re-sign IPAs and install the agent from Linux and Windows, with a `.p12` certificate passed as `--p12` ([#657](https://github.com/mobile-next/mobilecli/pull/657))
* Feat(ios): mount the developer disk image when a device has none, such as after a restart, so commands no longer need Xcode to do it first ([#658](https://github.com/mobile-next/mobilecli/pull/658))
* Feat(ios): new `io picker set` command and `device.io.picker.set`, to turn a picker wheel to a value ([#648](https://github.com/mobile-next/mobilecli/pull/648)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Feat(ios): report the executable name in `apps list` ([#651](https://github.com/mobile-next/mobilecli/pull/651)), thanks to [@Hunta5](https://github.com/Hunta5)
* Perf(android): make `dump ui` 2 to 7 times faster for most apps, by asking the device server instead of adb which app is in front ([#647](https://github.com/mobile-next/mobilecli/pull/647)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Perf(ios): make `dump ui` faster, about 3x on a simulator. The status bar is now only part of it with `--full`, like on Android ([#656](https://github.com/mobile-next/mobilecli/pull/656)), thanks to [@wswebcreation](https://github.com/wswebcreation)
* Fix(webview): `webview wait` after a `reload` or `goto` waits for the new page instead of returning on the old one, and on Android a command no longer hangs for 10 seconds when the page changes under it ([#663](https://github.com/mobile-next/mobilecli/pull/663))
* Fix(server): keep the HTTP connection open until a slow call is done, such as one that has to start the agent first, instead of closing it without an answer ([#650](https://github.com/mobile-next/mobilecli/pull/650), [#664](https://github.com/mobile-next/mobilecli/pull/664))
* Fix(ios): `agent install` with a profile that cannot be used no longer removes the agent that is installed ([#664](https://github.com/mobile-next/mobilecli/pull/664))
* Fix(ios): keep the app in front when a command has to start the agent on a simulator ([#662](https://github.com/mobile-next/mobilecli/pull/662))
* Fix(ios): start screen recording fix for iOS 27 ([#660](https://github.com/mobile-next/mobilecli/pull/660))
* Fix(ios): taps land in the right place, and without waiting, while an app is busy, and in iPhone-only apps on an iPad in landscape ([#654](https://github.com/mobile-next/mobilecli/pull/654)), thanks to [@winchesterdeeplay](https://github.com/winchesterdeeplay)
* Fix(android): retry `dump ui` when uiautomator prints no XML ([#632](https://github.com/mobile-next/mobilecli/pull/632))

## [1.0.27](https://github.com/mobile-next/mobilecli/releases/tag/1.0.27) (2026-12-10)
* Fix(ports): check port availability on 127.0.0.1, where agents listen ([#630](https://github.com/mobile-next/mobilecli/pull/630))
* Fix(simulator): `device crashes list` lists the simulator's real crash reports, matched by platform 7 instead of `is_simulated` ([#631](https://github.com/mobile-next/mobilecli/pull/631))
* Fix(android): find chrome without waiting for frozen apps ([#638](https://github.com/mobile-next/mobilecli/pull/638))

## [1.0.26](https://github.com/mobile-next/mobilecli/releases/tag/1.0.26) (2026-12-05)
* Fix: keep executable bit on Unix release ZIPs ([#625](https://github.com/mobile-next/mobilecli/pull/625)), thanks to [@viftode4](https://github.com/viftode4)
* Feat(ios): minimum supported iOS version is now 15, required to build devicekit with Xcode 27 ([#626](https://github.com/mobile-next/mobilecli/pull/626))
* Fix(android): start late joiners at the cached key frame in case both video recording and streaming happening at the same time ([#624](https://github.com/mobile-next/mobilecli/pull/624))
* Fix(android): cap the avc stream at its frame rate ([#619](https://github.com/mobile-next/mobilecli/pull/619))
* Feat(android): `apps permissions` links to approve app-link domains ([#618](https://github.com/mobile-next/mobilecli/pull/618))

## [1.0.25](https://github.com/mobile-next/mobilecli/releases/tag/1.0.25) (2026-11-30)
* Fix(ios): device info on real iOS devices without the agent ([#604](https://github.com/mobile-next/mobilecli/pull/604))
* Fix(ios): skip revoked signing certificates when re-signing ([#571](https://github.com/mobile-next/mobilecli/pull/571))
* Fix(ios): load webview agent into x86_64 simulator apps ([#595](https://github.com/mobile-next/mobilecli/pull/595))
* Fix(devicekit): skip unresolved bundle ids and pass orientation as an integer ([#599](https://github.com/mobile-next/mobilecli/pull/599))
* Feat(android): `screenrecord` on real devices now records from the shared avc stream, like real iOS devices: no more 180-second cap, the duration is the video's own, and a recording and a live view share one encoder. Recordings are about 2 Mbps (was about 10 Mbps with `adb screenrecord`) and follow the live view's adaptive bitrate. If the stream dies mid-recording, the captured part is saved with `endReason: "stream_ended"`. Emulators still use `adb screenrecord` ([#608](https://github.com/mobile-next/mobilecli/pull/608))
* Feat(android): all avc captures of a device share one stream instead of each starting its own encoder and virtual display. Later viewers join at the next key frame and get the first viewer's scale, fps and bitrate. A viewer that falls far behind is disconnected. Starting a capture ends a stream that another mobilecli process left running on the device ([#606](https://github.com/mobile-next/mobilecli/pull/606))
* Feat(android): stamp avc frames with timecodes ([#605](https://github.com/mobile-next/mobilecli/pull/605))
* Fix(android): fill primitive boolean/long clipboard params instead of null ([#613](https://github.com/mobile-next/mobilecli/pull/613)), thanks to [@viftode4](https://github.com/viftode4)
* Fix(android): on Android 12 and 13, the stream no longer stops carrying video after a key frame request on a static screen, such as when a second viewer or a recording joins ([#609](https://github.com/mobile-next/mobilecli/pull/609), [#612](https://github.com/mobile-next/mobilecli/pull/612))
* Fix(android): fail fast when a navigation drops a webview evaluate result ([#611](https://github.com/mobile-next/mobilecli/pull/611))
* Fix(android): find adb under ANDROID_SDK_ROOT and the Linux default SDK ([#610](https://github.com/mobile-next/mobilecli/pull/610)), thanks to [@viftode4](https://github.com/viftode4)
* Fix(android): keep a stopped avc launch off the next capture ([#607](https://github.com/mobile-next/mobilecli/pull/607))
* Fix(android): keep a WebView in dump ui when it reports no label or resource-id ([#600](https://github.com/mobile-next/mobilecli/pull/600))
* Fix(android): list devices whose Android version cannot be read ([#593](https://github.com/mobile-next/mobilecli/pull/593))

## [1.0.24](https://github.com/mobile-next/mobilecli/releases/tag/1.0.24) (2026-11-17)
* Feat: pass arguments and environment variables to `apps launch` ([#531](https://github.com/mobile-next/mobilecli/pull/531))
* Feat: add `--headed` to `device boot` ([#565](https://github.com/mobile-next/mobilecli/pull/565))
* Feat: show a field's value after a colon in `snapshot` text ([#570](https://github.com/mobile-next/mobilecli/pull/570))
* Feat: show `availability` in `remote list-devices` ([#582](https://github.com/mobile-next/mobilecli/pull/582))
* Feat(io): new `io doubletap` command and `device.io.doubletap`, on iOS and Android ([#585](https://github.com/mobile-next/mobilecli/pull/585))
* Feat(io): new `io drag` command and `device.io.drag`, between coordinates or element refs, on iOS and Android ([#587](https://github.com/mobile-next/mobilecli/pull/587))
* Fix: auto-scale the default pinch distance to the screen ([#481](https://github.com/mobile-next/mobilecli/pull/481))
* Fix(screenrecord): validate the time limit and clean up interrupted recordings ([#518](https://github.com/mobile-next/mobilecli/pull/518))
* Fix(screenrecord): default output name when `--output` is omitted, readable progress when piped, JSON result ([#575](https://github.com/mobile-next/mobilecli/pull/575))
* Fix(io): list the supported button names in help and errors; `POWER` and `LOCK` work on both platforms ([#573](https://github.com/mobile-next/mobilecli/pull/573))
* Fix(flutter): leave offstage render subtrees out of the dump ([#580](https://github.com/mobile-next/mobilecli/pull/580)), thanks to [@miro-park-cupix](https://github.com/miro-park-cupix)
* Feat(ios): device.voiceover.* to drive VoiceOver and read what it speaks; requires iOS 27 or later ([#552](https://github.com/mobile-next/mobilecli/pull/552), [devicekit-ios#109](https://github.com/mobile-next/devicekit-ios/pull/109)), thanks to [@vijaysharm](https://github.com/vijaysharm)
* Feat(ios): a pause before pointerDown delays that finger in device.io.gesture, for double taps ([#553](https://github.com/mobile-next/mobilecli/pull/553), [devicekit-ios#110](https://github.com/mobile-next/devicekit-ios/pull/110)), thanks to [@vijaysharm](https://github.com/vijaysharm)
* Fix(ios): prefer the USB entry when a device is also paired over Wi-Fi ([#541](https://github.com/mobile-next/mobilecli/pull/541)), thanks to [@Raymondhou0917](https://github.com/Raymondhou0917)
* Fix(ios): support profile-derived agent bundle identifiers ([#544](https://github.com/mobile-next/mobilecli/pull/544)), thanks to [@wackazong](https://github.com/wackazong)
* Fix(ios): sign with the real application-identifier under a wildcard profile, so upgrades over an installed app succeed ([#569](https://github.com/mobile-next/mobilecli/pull/569))
* Fix(ios): lay out screen size, screenshots and the ui tree in the foreground app's orientation ([devicekit-ios#107](https://github.com/mobile-next/devicekit-ios/pull/107)), thanks to [@edusperoni](https://github.com/edusperoni)
* Fix(ios): normalize MJPEG frame orientation at every scale ([devicekit-ios#111](https://github.com/mobile-next/devicekit-ios/pull/111)), thanks to [@jorahbi](https://github.com/jorahbi)
* Fix(android): name a crash after its first frame outside the platform ([#501](https://github.com/mobile-next/mobilecli/pull/501))
* Fix(android): report an error when no app can open a URL ([#574](https://github.com/mobile-next/mobilecli/pull/574))
* Fix(android): list devices whose adb serial contains a space ([#583](https://github.com/mobile-next/mobilecli/pull/583)), thanks to [@malua](https://github.com/malua)

## [1.0.23](https://github.com/mobile-next/mobilecli/releases/tag/1.0.23) (2026-11-11)
* Feat: new `io keyboard status` and `io keyboard hide` commands ([#333](https://github.com/mobile-next/mobilecli/pull/333), [devicekit-ios#60](https://github.com/mobile-next/devicekit-ios/pull/60))
* Fix: map `screenshot --clip` to pixels when the screen is rotated ([#517](https://github.com/mobile-next/mobilecli/pull/517))
* Feat(ios): inject the agent on real devices over the debug proxy instead of lldb, much better performance ([#559](https://github.com/mobile-next/mobilecli/pull/559))
* Feat(ios): hide the keyboard on real devices via debug proxy (debuggable apps only, deterministic and desn't tap on screen) ([#560](https://github.com/mobile-next/mobilecli/pull/560))
* Fix(ios): find the agent again after the daemon exits ([#562](https://github.com/mobile-next/mobilecli/pull/562))
* Feat(android): leave System UI out of `snapshot` unless using `--full` ([#556](https://github.com/mobile-next/mobilecli/pull/556))
* Fix(android): report the screen size and orientation the display is rotated to ([#545](https://github.com/mobile-next/mobilecli/pull/545)), thanks to [@edusperoni](https://github.com/edusperoni)

## [1.0.22](https://github.com/mobile-next/mobilecli/releases/tag/1.0.22) (2026-10-31)
* Fix: re-resolve Offset.zero when it expires during a flutter dump, so widgets on large Flutter screens are no longer left out ([#546](https://github.com/mobile-next/mobilecli/pull/546)), thanks to [@aluedeke](https://github.com/aluedeke)
* Perf(ios): make dump ui ~3x faster on heavy screens: no simctl calls or view controller snapshot before every simulator dump, and a faster agent dump ([#523](https://github.com/mobile-next/mobilecli/pull/523), [devicekit-ios#105](https://github.com/mobile-next/devicekit-ios/pull/105)), thanks to [@avilashp-sportsbet](https://github.com/avilashp-sportsbet)
* Fix(android): build the in-app agent for x86_64 too and push the matching one, so it starts on x86_64 emulators ([#547](https://github.com/mobile-next/mobilecli/pull/547)), thanks to [@aluedeke](https://github.com/aluedeke)

## [1.0.21](https://github.com/mobile-next/mobilecli/releases/tag/1.0.21) (2026-10-17)
* Feat: new `io fill` command (alongside `io text`) replaces the focused text field's content; Android sets it through accessibility ACTION_SET_TEXT, iOS clears with the HID clear key then types ([#527](https://github.com/mobile-next/mobilecli/pull/527))
* Fix: restart simulator cfprefsd in apps clear so cached preferences don't survive ([#513](https://github.com/mobile-next/mobilecli/pull/513))
* Fix(ios): name the home screen SpringBoard in the foreground app on a simulator ([#502](https://github.com/mobile-next/mobilecli/pull/502))
* Fix(ios): return from safari webview goto once the new page has replaced the old one ([#519](https://github.com/mobile-next/mobilecli/pull/519))
* Fix(ios): report keyboard focus from the snapshot's hasKeyboardFocus, so the Email field reports focus too ([devicekit-ios#104](https://github.com/mobile-next/devicekit-ios/pull/104))
* Feat: report clickable on android elements ([#524](https://github.com/mobile-next/mobilecli/pull/524))
* Fix: launch a stopped android app above a leftover permission prompt ([#526](https://github.com/mobile-next/mobilecli/pull/526))
* Fix(android): resolve foreground app behind a focused system window ([#516](https://github.com/mobile-next/mobilecli/pull/516))

## [1.0.20](https://github.com/mobile-next/mobilecli/releases/tag/1.0.20) (2026-10-14)
* Feat(ios): clear key in device.io.keys sends the HID keyboard clear to wipe the focused text field ([devicekit-ios#101](https://github.com/mobile-next/devicekit-ios/pull/101))
* Fix(ios): bundle XCTest frameworks in the runner when Xcode 27 doesn't, and don't merge stale zips ([devicekit-ios#100](https://github.com/mobile-next/devicekit-ios/pull/100))

## [1.0.19](https://github.com/mobile-next/mobilecli/releases/tag/1.0.19) (2026-10-11)
* Fix: support Android (Termux) by mapping android platform to linux binaries, with token stored in a credentials file ([#499](https://github.com/mobile-next/mobilecli/pull/499), [#505](https://github.com/mobile-next/mobilecli/pull/505)), thanks to [@Jobians](https://github.com/Jobians)
* Fix(ios): stop dump ui from timing out after 10s on heavy screens ([#497](https://github.com/mobile-next/mobilecli/pull/497)), thanks to [@Cassian433](https://github.com/Cassian433)
* Fix(android): report a package that is not installed when uninstalling it ([#500](https://github.com/mobile-next/mobilecli/pull/500))

## [1.0.18](https://github.com/mobile-next/mobilecli/releases/tag/1.0.18) (2026-10-04)
* Fix: match log filters case-insensitively, message as a substring ([#483](https://github.com/mobile-next/mobilecli/pull/483))
* Fix: accept hardware button names case-insensitively ([#479](https://github.com/mobile-next/mobilecli/pull/479))
* Fix(ios): reset privacy permissions when clearing an app on ios simulator ([#486](https://github.com/mobile-next/mobilecli/pull/486))
* Fix(ios): simulator terminate reports 'process not found' / 'not installed' instead of simctl exit status 3 ([#493](https://github.com/mobile-next/mobilecli/pull/493))
* Fix(ios): list only this simulator's crash reports, not the host's ([#482](https://github.com/mobile-next/mobilecli/pull/482))
* Feat(ios): drive safari tabs with the webview commands, on real devices and simulators ([#490](https://github.com/mobile-next/mobilecli/pull/490))
* Fix(android): keep the device in touch mode while typing text ([#492](https://github.com/mobile-next/mobilecli/pull/492))
* Fix(android): report a webview behind another screen as not visible ([#488](https://github.com/mobile-next/mobilecli/pull/488))
* Feat(android): drive chrome tabs with the webview commands over cdp ([#489](https://github.com/mobile-next/mobilecli/pull/489))

## [1.0.17](https://github.com/mobile-next/mobilecli/releases/tag/1.0.17) (2026-10-01)
* Fix: reject a negative long-press duration ([#474](https://github.com/mobile-next/mobilecli/pull/474))
* Fix(npm): forward signals to the binary and exit with its status, prevent orphan server ([#475](https://github.com/mobile-next/mobilecli/pull/475))
* Feat(ios): listen on multiple addresses, including IPv6, in `DEVICEKIT_LISTEN_HOST` ([devicekit-ios#92](https://github.com/mobile-next/devicekit-ios/pull/92)), thanks to [@hillct](https://github.com/hillct)
* Fix(ios): resolve symlinks before the simulator fs sandbox check ([#477](https://github.com/mobile-next/mobilecli/pull/477))
* Fix(ios): stop webview eval from crashing the app on a non-json result ([#473](https://github.com/mobile-next/mobilecli/pull/473))
* Fix(ios): report the unfolded screen size in device info on foldables ([devicekit-ios#91](https://github.com/mobile-next/devicekit-ios/pull/91))
* Fix(ios): rotate landscape screenshots in the pixels, not with an exif tag ([devicekit-ios#93](https://github.com/mobile-next/devicekit-ios/pull/93))
* Fix(ios): fail the test run when the agent server can't start ([devicekit-ios#94](https://github.com/mobile-next/devicekit-ios/pull/94))
* Fix(android): stop the device server when the daemon exits, and when idle, freeing uiautomator ([#476](https://github.com/mobile-next/mobilecli/pull/476))
* Fix(android): keep the whole url when opening it through adb shell, values after "&" were missing ([#472](https://github.com/mobile-next/mobilecli/pull/472))
* Fix(android): quote package names before they reach adb shell, prevent injection ([#471](https://github.com/mobile-next/mobilecli/pull/471))

## [1.0.16](https://github.com/mobile-next/mobilecli/releases/tag/1.0.16) (2026-09-29)
* Feat: add `mobilecli completion` to generate shell completion scripts ([#468](https://github.com/mobile-next/mobilecli/pull/468))
* Feat: add `mobilecli snapshot`, an alias of `dump ui --format text` ([#467](https://github.com/mobile-next/mobilecli/pull/467))
* Feat: default `--device` to the `MOBILECLI_DEVICE` environment variable ([#466](https://github.com/mobile-next/mobilecli/pull/466))
* Fix(ios): tap, swipe and gestures on folded foldable simulators, and taps on the unfolded home screen ([devicekit-ios#89](https://github.com/mobile-next/devicekit-ios/pull/89))

## [1.0.15](https://github.com/mobile-next/mobilecli/releases/tag/1.0.15) (2026-09-28)
* Feat: `mobilecli device fold` to fold and unfold foldable devices like iPhone Duo and Pixel Fold ([#457](https://github.com/mobile-next/mobilecli/pull/457), [devicekit-ios#81](https://github.com/mobile-next/devicekit-ios/pull/81))
* Feat: add `mobilecli auth status` which is safe for agents to run ([#460](https://github.com/mobile-next/mobilecli/pull/460))
* Feat: report slider, text field and switch state consistently on android and ios ([#455](https://github.com/mobile-next/mobilecli/pull/455))
* Fix(ios): background the test runner on iOS 27 simulators ([devicekit-ios#84](https://github.com/mobile-next/devicekit-ios/pull/84))
* Fix(ios): use portrait screen size when mapping landscape tap and swipe coordinates ([devicekit-ios#83](https://github.com/mobile-next/devicekit-ios/pull/83)), thanks to [@hakanor](https://github.com/hakanor)
* Fix(ios): screenshot the active screen on foldable simulators ([devicekit-ios#82](https://github.com/mobile-next/devicekit-ios/pull/82))
* Fix(ios): tap, swipe and gestures on unfolded foldable simulators, and ui dump frames on the unfolded screen ([devicekit-ios#88](https://github.com/mobile-next/devicekit-ios/pull/88))
* Fix(ios): don't offset ui dump frames when the app is rotated to landscape ([devicekit-ios#86](https://github.com/mobile-next/devicekit-ios/pull/86))

## [1.0.14](https://github.com/mobile-next/mobilecli/releases/tag/1.0.14) (2026-09-27)
* Feat(ios): concurrent screen recordings per device ([#450](https://github.com/mobile-next/mobilecli/pull/450))
* Feat(screenrecord): stream the muxer instead of loading entire mp4 into memory, stop before 4GB limit ([#449](https://github.com/mobile-next/mobilecli/pull/449))
* Feat(flutter): report widget Key and keep wrapper Semantics identifier ([#451](https://github.com/mobile-next/mobilecli/pull/451))
* Feat(flutter): keep the creator-chain separator inside a string widget key ([#453](https://github.com/mobile-next/mobilecli/pull/453))

## [1.0.13](https://github.com/mobile-next/mobilecli/releases/tag/1.0.13) (2026-09-21)
* Feat(ios): Keep slider, picker, alert, list and navigation elements in the UI dump ([#440](https://github.com/mobile-next/mobilecli/pull/440))
* Fix(android): Launch apps and urls on the default display 0 ([#442](https://github.com/mobile-next/mobilecli/pull/442))
* Fix(android): Clear the accessibility cache before dumping the UI tree ([#439](https://github.com/mobile-next/mobilecli/pull/439))
* Fix(android): Fix crash when the in-app agent is installed twice ([#441](https://github.com/mobile-next/mobilecli/pull/441))
* Fix(android): Concurrent on-device file installs are safe ([#445](https://github.com/mobile-next/mobilecli/pull/445))

## [1.0.12](https://github.com/mobile-next/mobilecli/releases/tag/1.0.12) (2026-09-21)
* Fix: Recordings converted to mp4 are playable when the stream has B-frames; they used to decode as one frame lasting hundreds of hours ([#430](https://github.com/mobile-next/mobilecli/pull/430))
* Fix: npm package license was set incorrectly, see LICENSE ([#427](https://github.com/mobile-next/mobilecli/pull/427))
* Feat(ios): `screencapture` and `screenrecord` share one avc stream, so both can run at the same time ([#429](https://github.com/mobile-next/mobilecli/pull/429))
* Fix(ios): Broadcast cold start on real devices: breadcrumb button, picker in the foreground, slow UI dump ([#431](https://github.com/mobile-next/mobilecli/pull/431))
* Fix(ios): `apps install --force-resign` signs the loose dylibs of Xcode debug builds (`<Name>.debug.dylib`, `__preview.dylib`), which used to crash at launch as unsigned ([#433](https://github.com/mobile-next/mobilecli/pull/433))
* Perf(ios): Flutter detection and VM service discovery on real devices without LLDB ([#432](https://github.com/mobile-next/mobilecli/pull/432))
* Fix(android): Screen capture works on Android 12 and 13, where the hidden `createVirtualDisplay` is missing, by falling back to `SurfaceControl.createDisplay` ([#435](https://github.com/mobile-next/mobilecli/pull/435))
* Fix(android): Pick the local port for `adb forward` ourselves instead of `tcp:0`, so agents are reachable when the adb server runs on another host ([#434](https://github.com/mobile-next/mobilecli/pull/434))
* Fix(android): A viewer that joins an idle screen gets a key frame right away instead of waiting for the screen to change ([#437](https://github.com/mobile-next/mobilecli/pull/437))

## [1.0.11](https://github.com/mobile-next/mobilecli/releases/tag/1.0.11) (2026-09-16)
* Feat: Tap, long press, swipe, button, keys and text on Android now go through the embedded agent instead of `adb shell input`, which forked a JVM on the device per call, thanks to @akexorcist for finding the bottleneck and the fix in [#286](https://github.com/mobile-next/mobilecli/pull/286) ([#412](https://github.com/mobile-next/mobilecli/pull/412))
* Fix: `mobilecli io longpress` accepts an element ref like `@e5`, the way `io tap` already did ([#413](https://github.com/mobile-next/mobilecli/pull/413))
* Feat: Switch light/dark appearance with `mobilecli device settings apply --appearance=light|dark` ([#421](https://github.com/mobile-next/mobilecli/pull/421), [devicekit-ios#78](https://github.com/mobile-next/devicekit-ios/pull/78))
* Fix(ios): Restore iOS 14 support, mirror swift concurrency runtime into runner below iOS 15 ([devicekit-ios#75](https://github.com/mobile-next/devicekit-ios/pull/75), [devicekit-ios#76](https://github.com/mobile-next/devicekit-ios/pull/76)), thanks to [@hakanor](https://github.com/hakanor)
* Fix(ios): Read and write the simulator clipboard through the devicekit agent, since `simctl pbcopy` silently leaves the pasteboard empty on iOS 26.5 ([#425](https://github.com/mobile-next/mobilecli/pull/425))
* Fix(android): Detect the foreground app on devices with more than one display ([#423](https://github.com/mobile-next/mobilecli/pull/423)), thanks to [@akexorcist](https://github.com/akexorcist)

## [1.0.10](https://github.com/mobile-next/mobilecli/releases/tag/1.0.10) (2026-09-11)
* Feat: Pinch to zoom with `mobilecli io pinch` and `device.io.pinch`, and a real multi-finger `device.io.gesture` on Android through the embedded agent ([#410](https://github.com/mobile-next/mobilecli/pull/410))
* Fix: Don't hang on a locked keyring when reading credentials; time out after 3s and continue without remote devices ([#408](https://github.com/mobile-next/mobilecli/pull/408)), thanks to [@EnglandLobster](https://github.com/EnglandLobster)
* Fix(ios): Parse `ps` output for PIDs narrower than the PID column, so a running agent is no longer torn down and relaunched on every call ([#406](https://github.com/mobile-next/mobilecli/pull/406)), thanks to [@bjjeong](https://github.com/bjjeong)
* Feat(ios): Report the on-screen view controller as the activity of the foreground app ([#405](https://github.com/mobile-next/mobilecli/pull/405))
* Fix(android): Report the real app name and focused activity for the foreground app ([#403](https://github.com/mobile-next/mobilecli/pull/403))
* Fix: `auth login` opens the browser for OAuth, falling back to the device code flow only when headless ([#402](https://github.com/mobile-next/mobilecli/pull/402))
* Docs: Translate README to Japanese and Simplified Chinese ([#400](https://github.com/mobile-next/mobilecli/pull/400))

## [1.0.9](https://github.com/mobile-next/mobilecli/releases/tag/1.0.9) (2026-09-08)
* Feat: add `--full` flag to `dump ui` to include the on-screen keyboard ([#398](https://github.com/mobile-next/mobilecli/pull/398))
* Docs: teach the mobilecli skill install, element refs, command chaining and remote devices ([#397](https://github.com/mobile-next/mobilecli/pull/397))
* Fix: resolve lint findings (noctx, staticcheck, funlen, unused, unconvert) ([#395](https://github.com/mobile-next/mobilecli/pull/395), [#396](https://github.com/mobile-next/mobilecli/pull/396))

## [1.0.8](https://github.com/mobile-next/mobilecli/releases/tag/1.0.8) (2026-09-06)
* Feat: Device Kit agent for Android is now embedded in mobilecli, no APK install required ([#387](https://github.com/mobile-next/mobilecli/pull/387))
* Feat: Element refs in `dump ui` and tap by `@ref` ([#378](https://github.com/mobile-next/mobilecli/pull/378))
* Feat: Clip option for screenshots to crop to a region without sips or imagemagick ([#379](https://github.com/mobile-next/mobilecli/pull/379))
* Feat: Dump Flutter UI via the Dart VM service on Android and iOS simulator ([#365](https://github.com/mobile-next/mobilecli/pull/365))
* Feat: Dump Flutter UI via the Dart VM service on real iOS devices ([#389](https://github.com/mobile-next/mobilecli/pull/389))
* Feat: Flutter `dump ui` now reports semantics (label, value, identifier, checked/selected/focused/enabled) and element types (`TextField`, `Button`, `Checkbox`, `Radio`, `Switch`, `Slider`, `Link`, `Header`) ([#389](https://github.com/mobile-next/mobilecli/pull/389))
* Feat: Run device commands through a background daemon over a unix socket for major performance boost and keeping tunnels alive ([#384](https://github.com/mobile-next/mobilecli/pull/384))
* Feat: `--format text` for `dump ui` command ([#382](https://github.com/mobile-next/mobilecli/pull/382))

## [1.0.7](https://github.com/mobile-next/mobilecli/releases/tag/1.0.7) (2026-09-01)
* Feat: Split npm package into per-platform optional dependencies, `npx mobilecli` now downloads only the binary for the current platform ([#134](https://github.com/mobile-next/mobilecli/pull/134))
* Fix: Don't fail device listing when one iOS device is untrusted ([#373](https://github.com/mobile-next/mobilecli/pull/373))

## [1.0.6](https://github.com/mobile-next/mobilecli/releases/tag/1.0.6) (2026-08-31)
* Feat: GPS location override ([#366](https://github.com/mobile-next/mobilecli/pull/366))
* Feat: Device logs command and `device.logs` streaming session over the http api ([#195](https://github.com/mobile-next/mobilecli/pull/195))
* Feat: Scale and max-size options for screenshots ([#368](https://github.com/mobile-next/mobilecli/pull/368))
* Feat(ios): Surface enabled, selected and focused attributes in ui dump ([#369](https://github.com/mobile-next/mobilecli/pull/369), [devicekit-ios#69](https://github.com/mobile-next/devicekit-ios/pull/69))
* Feat(android): Use on-device agent to grab screenshots for better performance ([#368](https://github.com/mobile-next/mobilecli/pull/368))
* Refactor: Screen capture `sessionUrl` moved from `/stream?s=<id>` to `/sessions/<id>/stream`

## [1.0.5](https://github.com/mobile-next/mobilecli/releases/tag/1.0.5) (2026-08-26)
* Feat: Clipboard get and set commands ([#345](https://github.com/mobile-next/mobilecli/pull/345)), thanks to [@hakanor](https://github.com/hakanor)
* Feat: Add apps clear command ([#202](https://github.com/mobile-next/mobilecli/pull/202))
* Fix(ios): Use simctl pbcopy/pbpaste for simulator clipboard ([#359](https://github.com/mobile-next/mobilecli/pull/359))
* Fix(ios): Use pointer receivers on IOSDevice to stop copying its mutex ([#357](https://github.com/mobile-next/mobilecli/pull/357))
* Fix: Correct format verb in tap log and rename sessionId to allocationId in openrpc schema ([#362](https://github.com/mobile-next/mobilecli/pull/362))

## [1.0.4](https://github.com/mobile-next/mobilecli/releases/tag/1.0.4) (2026-08-24)
* Fix(ios): Start recording time limit and progress ticker when capture is live, not during setup ([#353](https://github.com/mobile-next/mobilecli/pull/353))
* Fix(ios): Search nested element tree when waiting for broadcast picker buttons ([#352](https://github.com/mobile-next/mobilecli/pull/352))
* Fix(android): Pass --scale with 4-decimal precision ([#343](https://github.com/mobile-next/mobilecli/pull/343))
* Fix(android): Align scaled capture dimensions to encoder alignment ([#354](https://github.com/mobile-next/mobilecli/pull/354), [devicekit-android#42](https://github.com/mobile-next/devicekit-android/pull/42))

## [1.0.3](https://github.com/mobile-next/mobilecli/releases/tag/1.0.3) (2026-08-24)
* Fix(ios): Re-tap record button while waiting for broadcast picker ([#350](https://github.com/mobile-next/mobilecli/pull/350))

## [1.0.2](https://github.com/mobile-next/mobilecli/releases/tag/1.0.2) (2026-08-23)
* Feat: Optional duration for swipe gestures ([#344](https://github.com/mobile-next/mobilecli/pull/344)), thanks to [@hakanor](https://github.com/hakanor)
* Feat(apps): Report version and versionCode for installed apps on all platforms ([#347](https://github.com/mobile-next/mobilecli/pull/347))
* Fix(ios): Include elements with accessibilityIdentifier in dump ui regardless of type ([#342](https://github.com/mobile-next/mobilecli/pull/342))
* Fix: Don't ack device.screenrecord until the broadcast is confirmed live ([#339](https://github.com/mobile-next/mobilecli/pull/339))

## [1.0.1](https://github.com/mobile-next/mobilecli/releases/tag/1.0.1) (2026-08-10)
* Feat(screencapture): Default FPS to 30 instead of leaving it unset ([#335](https://github.com/mobile-next/mobilecli/pull/335))
* Feat: Dump UI via persistent devicekit server on android ([#334](https://github.com/mobile-next/mobilecli/pull/334))
* Fix: Remote allocate/release fixes ([#332](https://github.com/mobile-next/mobilecli/pull/332))
* Fix: Make remote allocate --name accept a single value ([#331](https://github.com/mobile-next/mobilecli/pull/331))
* Chore: Bump devicekit-android agent to 1.2.5 ([#337](https://github.com/mobile-next/mobilecli/pull/337))

## [1.0.0](https://github.com/mobile-next/mobilecli/releases/tag/1.0.0) (2026-08-01)
* Fix(ios): Find the right iOS resigner matching provisioning profile ([#325](https://github.com/mobile-next/mobilecli/pull/325))
* Feat(android): Report selected state in Android UI dump ([#320](https://github.com/mobile-next/mobilecli/pull/320)), thanks to [@sjy](https://github.com/sjy)
* Fix(android): Add timeout on getprop in case adbd needs a kill-server ([#322](https://github.com/mobile-next/mobilecli/pull/322))
* Fix(ios): Correct iOS UI dump positions for elements in nested windows ([#321](https://github.com/mobile-next/mobilecli/pull/321), [devicekit-ios#55](https://github.com/mobile-next/devicekit-ios/pull/55))
* Fix(ios): Restore Xcode 26.5 testing support and fix simulator agent version checks and upgrades ([#324](https://github.com/mobile-next/mobilecli/pull/324), [devicekit-ios#57](https://github.com/mobile-next/devicekit-ios/pull/57))

## [0.3.89](https://github.com/mobile-next/mobilecli/releases/tag/0.3.89) (2026-07-30)
* Feat: Add windows arm64 build ([#314](https://github.com/mobile-next/mobilecli/pull/314), closes [#305](https://github.com/mobile-next/mobilecli/issues/305))
* Feat(android): Report enabled and checked state in android ui dump ([#317](https://github.com/mobile-next/mobilecli/pull/317), see [mobilewright#252](https://github.com/mobile-next/mobilewright/pull/252))
* Docs: How to run e2e tests ([#316](https://github.com/mobile-next/mobilecli/pull/316))

## [0.3.88](https://github.com/mobile-next/mobilecli/releases/tag/0.3.88) (2026-07-29)
* Fix: Remote mobilenext.ai device allocation response change ([#309](https://github.com/mobile-next/mobilecli/pull/309))
* Fix: Thread locales through device.apps.launch JSON-RPC handler ([#303](https://github.com/mobile-next/mobilecli/pull/303))
* Fix: Extend write deadline for app install/uninstall RPCs ([#304](https://github.com/mobile-next/mobilecli/pull/304))

## [0.3.87](https://github.com/mobile-next/mobilecli/releases/tag/0.3.87) (2026-07-15)
* Feat: Add mobilecli skill ([#256](https://github.com/mobile-next/mobilecli/pull/256)), thanks to [@lazynoda](https://github.com/lazynoda)
* Fix: Include multiline TextView in iOS accessibility dump ([#294](https://github.com/mobile-next/mobilecli/pull/294)), thanks to [@Ernest94](https://github.com/Ernest94)
* Fix: Upgrade golang.org/x/crypto and golang.org/x/net to address security alerts ([#301](https://github.com/mobile-next/mobilecli/pull/301))

## [0.3.86](https://github.com/mobile-next/mobilecli/releases/tag/0.3.86) (2026-07-13)
* Feat: Live bitrate + keyframe control via device socket (Android only) ([#295](https://github.com/mobile-next/mobilecli/pull/295))

## [0.3.85](https://github.com/mobile-next/mobilecli/releases/tag/0.3.85) (2026-06-17)
* Feat: Device.settings.apply with animations toggle ([#287](https://github.com/mobile-next/mobilecli/pull/287))

## [0.3.84](https://github.com/mobile-next/mobilecli/releases/tag/0.3.84) (2026-06-15)
* Fix: Include clickable and checkable elements in android view tree dump ([#284](https://github.com/mobile-next/mobilecli/pull/284))

## [0.3.83](https://github.com/mobile-next/mobilecli/releases/tag/0.3.83) (2026-06-15)
* Fix: Scale press-keys RPC timeout by key count ([#281](https://github.com/mobile-next/mobilecli/pull/281))
* Fix: Match agent bundle id by suffix to support re-signed runner ([#280](https://github.com/mobile-next/mobilecli/pull/280))
* Chore: Update devicekit-ios agent to 0.0.20 ([#282](https://github.com/mobile-next/mobilecli/pull/282))

## [0.3.82](https://github.com/mobile-next/mobilecli/releases/tag/0.3.82) (2026-06-14)
* Feat: Update agent automatically on install command when the installed version differs ([#278](https://github.com/mobile-next/mobilecli/pull/278))
* Feat: Add agent uninstall command ([#277](https://github.com/mobile-next/mobilecli/pull/277))
* Feat: Add placeholder field to android's dump ui ([#276](https://github.com/mobile-next/mobilecli/pull/276))
* Feat: Android now returns the version and versionCode of apps in list apps (requires devicekit-android installed)
* Feat: Return installed app metadata from apps install ([#274](https://github.com/mobile-next/mobilecli/pull/274))

## [0.3.81](https://github.com/mobile-next/mobilecli/releases/tag/0.3.81) (2026-06-12)
* Fix: Wait a bit for android foreground app, it might be null if there's a transition animation ([#271](https://github.com/mobile-next/mobilecli/pull/271))
* Fix: Nest elements in 'dump ui' command, it was flat ([#267](https://github.com/mobile-next/mobilecli/pull/267))
* Feat: Add --bitrate to screencapture command ([#269](https://github.com/mobile-next/mobilecli/pull/269))
* Feat: Add --activity for apps launch on android ([#272](https://github.com/mobile-next/mobilecli/pull/272))

## [0.3.80](https://github.com/mobile-next/mobilecli/releases/tag/0.3.80) (2026-06-11)
* Feat: Support --insecure-storage if keychain/gnome-keyring doesn't exist ([#266](https://github.com/mobile-next/mobilecli/pull/266))
* Fix: Add missing webview element ([#265](https://github.com/mobile-next/mobilecli/pull/265))
* Feat: Add "io keys" command for pressing keys with modifiers ([#264](https://github.com/mobile-next/mobilecli/pull/264))
* Feat: Add --provider to mobilecli auth login ([#263](https://github.com/mobile-next/mobilecli/pull/263))

## [0.3.79](https://github.com/mobile-next/mobilecli/releases/tag/0.3.79) (2026-06-09)
* Fix: Await promises in WebView JS eval via token-based poll loop ([#261](https://github.com/mobile-next/mobilecli/pull/261))
* Fix: Use callAsyncJavaScript instead of evaluateJavaScript for webview evals ([#258](https://github.com/mobile-next/mobilecli/pull/258))
* Fix: Webview race condition getting port if app not yet in foreground ([#260](https://github.com/mobile-next/mobilecli/pull/260))
* Fix: Increase websocket message size to 8MB ([#257](https://github.com/mobile-next/mobilecli/pull/257))

## [0.3.78](https://github.com/mobile-next/mobilecli/releases/tag/0.3.78) (2026-06-04)
* Android: Wrongly wrap IIFE expressions around webview evals ([#254](https://github.com/mobile-next/mobilecli/pull/254))

## [0.3.77](https://github.com/mobile-next/mobilecli/releases/tag/0.3.77) (2026-06-03)
* Feat: Add device.webview.url and device.webview.title JSON-RPC methods ([#251](https://github.com/mobile-next/mobilecli/pull/251))
* Fix: Finalize android screenrecord mp4 on ctrl-c by signaling on-device process ([#249](https://github.com/mobile-next/mobilecli/pull/249))

## [0.3.76](https://github.com/mobile-next/mobilecli/releases/tag/0.3.76) (2026-06-02)
* Feat: Webview support for real iOS devices ([#246](https://github.com/mobile-next/mobilecli/pull/246))
* Feat: Webview support for iOS simulators and Android real devices and emulators ([#244](https://github.com/mobile-next/mobilecli/pull/244))
* Fix: Recover from panics in websocket handlers to prevent server crash ([#240](https://github.com/mobile-next/mobilecli/pull/240))

## [0.3.75](https://github.com/mobile-next/mobilecli/releases/tag/0.3.75) (2026-05-26)
* General: File system support for ls, mkdir, rm, push, pull and get app path ([#228](https://github.com/mobile-next/mobilecli/pull/228))
* General: Fix websocket timeouts after around 50-60 seconds ([#239](https://github.com/mobile-next/mobilecli/pull/239))

## [0.3.74](https://github.com/mobile-next/mobilecli/releases/tag/0.3.74) (2026-05-17)
* Android: Use devicekit instrumentation for android view tree dump ([#233](https://github.com/mobile-next/mobilecli/pull/233))

## [0.3.73](https://github.com/mobile-next/mobilecli/releases/tag/0.3.73) (2026-05-12)
* Android: Include elements with `resource-id` in UI element tree dump even when text and content-desc are empty

## [0.3.72](https://github.com/mobile-next/mobilecli/releases/tag/0.3.72) (2026-05-11)
* Android: Fix launching apps installed with `-t` (test) flag ([#225](https://github.com/mobile-next/mobilecli/pull/225))

## [0.3.71](https://github.com/mobile-next/mobilecli/releases/tag/0.3.71) (2026-05-05)
* Android: Fix launching apps on emulators with `hw.keyboard = no` by passing `--pct-syskeys 0` to monkey

## [0.3.70](https://github.com/mobile-next/mobilecli/releases/tag/0.3.70) (2026-05-04)
* iOS: Fix terminating simulator runner and register shutdown hook on agent start ([#217](https://github.com/mobile-next/mobilecli/pull/217))
* iOS: Update devicekit-ios agent to 0.0.18 ([#220](https://github.com/mobile-next/mobilecli/pull/220))
* iOS: Include `placeholder` field in dump UI view tree response

## [0.3.69](https://github.com/mobile-next/mobilecli/releases/tag/0.3.69) (2026-05-01)
* iOS: update go-ios library to v1.0.211 which fixes iOS 26 on OSX Tahoe ([#212](https://github.com/mobile-next/mobilecli/pull/212))

## [0.3.68](https://github.com/mobile-next/mobilecli/releases/tag/0.3.68) (2026-05-01)
* General: Add `mobilecli remote` commands for allocating, listing, and releasing remote devices, deprecate `mobilecli fleet`
* General: Move `crashes` commands under `device crashes`, deprecate root `crashes` ([#209](https://github.com/mobile-next/mobilecli/pull/209))

## [0.3.67](https://github.com/mobile-next/mobilecli/releases/tag/0.3.67) (2026-04-27)
* General: Validate artifact host for upload and download to address codeql ssrf alerts ([#207](https://github.com/mobile-next/mobilecli/pull/207))
* iOS: Fix race condition when assigning device kit agent a random port for iOS Simulator ([#204](https://github.com/mobile-next/mobilecli/pull/204))
* iOS: Remove redundant HOME button press after launching device kit agent ([#203](https://github.com/mobile-next/mobilecli/pull/203))

## [0.3.66](https://github.com/mobile-next/mobilecli/releases/tag/0.3.66) (2026-04-16)
* General: Add `mobilecli agent install` command for automatically installing devicekit-ios and devicekit-android ([#196](https://github.com/mobile-next/mobilecli/pull/196))
* iOS: Disable HTTP keep-alives to fix real device port forwarding ([#197](https://github.com/mobile-next/mobilecli/pull/197))
* iOS: Replace WebDriverAgent with devicekit-ios agent ([#196](https://github.com/mobile-next/mobilecli/pull/196))

## [0.2.0](https://github.com/mobile-next/mobilecli/releases/tag/0.2.0) (2026-04-13)
* General: Move npm package from `@mobilenext/mobilecli` to `mobilecli` ([#191](https://github.com/mobile-next/mobilecli/pull/191))
* General: Update npm packages under 'test' directory ([#192](https://github.com/mobile-next/mobilecli/pull/192))

## [0.1.64](https://github.com/mobile-next/mobilecli/releases/tag/0.1.64) (2026-04-02)
* General: Add `--wait` and `--timeout` flags to `fleet allocate` for polling until device is ready ([#189](https://github.com/mobile-next/mobilecli/pull/189))

## [0.1.63](https://github.com/mobile-next/mobilecli/releases/tag/0.1.63) (2026-04-02)
* General: Handle provider field as object in remote devices response ([#188](https://github.com/mobile-next/mobilecli/pull/188))

## [0.1.62](https://github.com/mobile-next/mobilecli/releases/tag/0.1.62) (2026-03-27)
* General: List and fetch crash reports via CLI and JSON-RPC ([#187](https://github.com/mobile-next/mobilecli/pull/187))
* iOS: Fetch crash reports from real devices via Apple crashreport service ([#187](https://github.com/mobile-next/mobilecli/pull/187))
* iOS: Read .ips crash reports from simulator DiagnosticReports directory ([#187](https://github.com/mobile-next/mobilecli/pull/187))
* Android: Parse native and Java crash reports from adb logcat crash buffer ([#187](https://github.com/mobile-next/mobilecli/pull/187))

## [0.1.61](https://github.com/mobile-next/mobilecli/releases/tag/0.1.61) (2026-03-20)
* General: Fixed oauth login with device code flow ([#185](https://github.com/mobile-next/mobilecli/pull/185))
* iOS: Use openssl instead of security cms for resigning ([#182](https://github.com/mobile-next/mobilecli/pull/182))
* iOS: Support locale when launching apps ([#181](https://github.com/mobile-next/mobilecli/pull/181))
* Android: Support locale when launching apps ([#181](https://github.com/mobile-next/mobilecli/pull/181))

## [0.1.60](https://github.com/mobile-next/mobilecli/releases/tag/0.1.60) (2026-03-03)
* General: Provide information like time-elapsed, and download performance for screen recording ([#180](https://github.com/mobile-next/mobilecli/pull/180))
* iOS: Support mp4 screen recording across iOS real devices and iOS Simulators ([#179](https://github.com/mobile-next/mobilecli/pull/179))
* Android: Support mp4 screen recording across Android real devices and Emulators ([#179](https://github.com/mobile-next/mobilecli/pull/179))

## [0.1.59](https://github.com/mobile-next/mobilecli/releases/tag/0.1.59) (2026-02-25)
* General: Allocate remote Android and iOS devices on Mobile Fleet, see https://mobilenext.ai ([#176](https://github.com/mobile-next/mobilecli/pull/176))

## [0.1.58](https://github.com/mobile-next/mobilecli/releases/tag/0.1.58) (2026-02-14)
* iOS: Click HOME button three times after Broadcast Extension starts running ([#27afdbe](https://github.com/mobile-next/mobilecli/commit/27afdbed955aebd6649ab8645068ae83322875a3))

## [0.1.57](https://github.com/mobile-next/mobilecli/releases/tag/0.1.57) (2026-02-14)
* General: Support for daemonizing (running in background) using -d or --daemon ([#169](https://github.com/mobile-next/mobilecli/pull/169))

## [0.1.56](https://github.com/mobile-next/mobilecli/releases/tag/0.1.56) (2026-02-07)
* General: Added .model to "devices" and "device info" commands ([#166](https://github.com/mobile-next/mobilecli/pull/166))
* General: Refactored jsonrpc methods into namespaces ("device", and "devices") ([#167](https://github.com/mobile-next/mobilecli/pull/167))
* General: Added `device.apps.foreground` method to get the currently active application ([#167](https://github.com/mobile-next/mobilecli/pull/167))

**BREAKING CHANGES:**
* General: All JSON-RPC method names now use `device.*` prefix for better organization. Migration table:
  * `devices` → `devices.list`
  * `screenshot` → `device.screenshot`
  * `screencapture` → `device.screencapture`
  * `io_tap` → `device.io.tap`
  * `io_longpress` → `device.io.longpress`
  * `io_text` → `device.io.text`
  * `io_button` → `device.io.button`
  * `io_swipe` → `device.io.swipe`
  * `io_gesture` → `device.io.gesture`
  * `io_orientation_get` → `device.io.orientation.get`
  * `io_orientation_set` → `device.io.orientation.set`
  * `device_info` → `device.info`
  * `device_boot` → `device.boot`
  * `device_shutdown` → `device.shutdown`
  * `device_reboot` → `device.reboot`
  * `dump_ui` → `device.dump.ui`
  * `apps_launch` → `device.apps.launch`
  * `apps_terminate` → `device.apps.terminate`
  * `apps_list` → `device.apps.list`
  * `apps_foreground` → `device.apps.foreground`
  * `url` → `device.url`

## [0.0.55](https://github.com/mobile-next/mobilecli/releases/tag/0.0.55) (2026-02-02)
* iOS: Support getting foreground app and its version ([#165](https://github.com/mobile-next/mobilecli/pull/165))
* Android: Support getting foreground app and its version ([#165](https://github.com/mobile-next/mobilecli/pull/165))

## [0.0.54](https://github.com/mobile-next/mobilecli/releases/tag/0.0.54) (2026-02-01)

* General: Screencapture over /rpc and /ws now returns a redirect url such as /session?s= ([#161](https://github.com/mobile-next/mobilecli/pull/161))
* iOS: Many devicekit-ios start optimizations ([#162](https://github.com/mobile-next/mobilecli/pull/162))
* iOS: Fix potential race condition when checking availability of wda ([#163](https://github.com/mobile-next/mobilecli/pull/163))
* iOS: Cache ios devicename and version for faster 'devices' command ([#160](https://github.com/mobile-next/mobilecli/pull/160))

## [0.0.53](https://github.com/mobile-next/mobilecli/releases/tag/0.0.53) (2026-01-28)

* iOS: Fixed a bug where tcp forwarders were created on every request for mjpeg ([#158](https://github.com/mobile-next/mobilecli/pull/158))
* iOS: Lazily creating mjpeg tcp forwarder only when needed ([#158](https://github.com/mobile-next/mobilecli/pull/158))
* iOS: Multiple real devices would overwrite each other's wda tcp forwarder ([#158](https://github.com/mobile-next/mobilecli/pull/158))
* iOS: Keep running WebdriverAgent xcuitest as long as "mobilecli server" is running ([#158](https://github.com/mobile-next/mobilecli/pull/158))
* iOS: Graceful shutdown and improved tunnel closing ([#158](https://github.com/mobile-next/mobilecli/pull/158))
* iOS: Calling "device info" on iOS Simulator would fail after first time ([#158](https://github.com/mobile-next/mobilecli/pull/158))

## [0.0.52](https://github.com/mobile-next/mobilecli/releases/tag/0.0.52) (2026-01-27)
* General: Websocket support for jsonrpc at /ws, single connection multiple requests ([#154](https://github.com/mobile-next/mobilecli/pull/154))
* iOS: Detect devicekit-ios process already running to Start Broadcasting a 2nd time ([#156](https://github.com/mobile-next/mobilecli/pull/156))
* iOS: Return more elements in "dump ui", eg Button with no label ([#155](https://github.com/mobile-next/mobilecli/pull/155))

## [0.0.51](https://github.com/mobile-next/mobilecli/releases/tag/0.0.51) (2026-01-25)

* General: Plenty of code cleanups and refactoring for smaller and more maintained code ([#144](https://github.com/mobile-next/mobilecli/pull/144))
* General: Merged the port ranges used for wda and wda's mjpeg ([#147](https://github.com/mobile-next/mobilecli/pull/147))
* General: Graceful server shutdown on sigint/sigterm ([#151](https://github.com/mobile-next/mobilecli/pull/151))
* iOS: Support AVC screencapture on real iOS devices via `devicekit-ios` ([#145](https://github.com/mobile-next/mobilecli/pull/145))
* iOS: Include TextField/SearchField/Switch/Button elements in dump UI results ([#155](https://github.com/mobile-next/mobilecli/pull/155))

## [0.0.50](https://github.com/mobile-next/mobilecli/releases/tag/0.0.50) (2026-01-13)

* General: Add apps_launch and dump_ui methods to jsonrpc ([5163c8a](https://github.com/mobile-next/mobilecli/commit/5163c8a))
* General: Add apps_list and apps_terminate methods to jsonrpc ([#142](https://github.com/mobile-next/mobilecli/pull/142))
* iOS: Fix missing tunnel when listing apps ([#140](https://github.com/mobile-next/mobilecli/pull/140))
* iOS: Fixed potential double-tunnel creation and error ([#140](https://github.com/mobile-next/mobilecli/pull/140))

## [0.0.49](https://github.com/mobile-next/mobilecli/releases/tag/0.0.49) (2026-01-01)

* General: Add configurable --duration flag to longpress command ([#139](https://github.com/mobile-next/mobilecli/pull/139))

## [0.0.48](https://github.com/mobile-next/mobilecli/releases/tag/0.0.48) (2025-12-17)

* Android: Added "no-qt-window", "netspeed" and "netdelay" to android emulator start; fixes inconsistent frame-rate ([#137](https://github.com/mobile-next/mobilecli/pull/137))

## [0.0.47](https://github.com/mobile-next/mobilecli/releases/tag/0.0.47) (2025-12-10)

* General: Don't look for iOS simulators on windows or linux ([#133](https://github.com/mobile-next/mobilecli/pull/133))
* General: Missing 'state' in device info ([#135](https://github.com/mobile-next/mobilecli/pull/135))
* Android: Removed "no-window" again from emulator start, headless is horribly slow ([#136](https://github.com/mobile-next/mobilecli/pull/136))

## [0.0.46](https://github.com/mobile-next/mobilecli/releases/tag/0.0.46) (2025-12-08)

* General: Allow negative coordinates when swiping ([#130](https://github.com/mobile-next/mobilecli/pull/130))
* iOS: Increase timeout to 60 seconds for dump ui ([#131](https://github.com/mobile-next/mobilecli/pull/131))

## [0.0.45](https://github.com/mobile-next/mobilecli/releases/tag/0.0.45) (2025-12-07)

* General: Removed command specific flags from root help ([#129](https://github.com/mobile-next/mobilecli/pull/129))
* Android: Support avc format (h264 codec) for screencapture ([1f35139](https://github.com/mobile-next/mobilecli/commit/1f35139))

## [0.0.44](https://github.com/mobile-next/mobilecli/releases/tag/0.0.44) (2025-12-01)

* General: Bump webdriveragent to 10.2.5 ([#125](https://github.com/mobile-next/mobilecli/pull/125))
* iOS: Support non-ascii characters in io text ([#128](https://github.com/mobile-next/mobilecli/pull/128))
* iOS: Send home button after wda start in simulator ([#127](https://github.com/mobile-next/mobilecli/pull/127))

## [0.0.43](https://github.com/mobile-next/mobilecli/releases/tag/0.0.43) (2025-11-30)

* General: Now installating dependencies with --ignore-scripts ([#122](https://github.com/mobile-next/mobilecli/pull/122))
* General: Support raw view tree ui dumps with --format flag ([#121](https://github.com/mobile-next/mobilecli/pull/121))
* iOS: Kill wda if StartAgent times out launching on simulator ([#124](https://github.com/mobile-next/mobilecli/pull/124))
* iOS: Support installing wda from local directory via environment variable ([#123](https://github.com/mobile-next/mobilecli/pull/123))
* Android: Run new avd without a window, enable snapshot-loading ([#99](https://github.com/mobile-next/mobilecli/pull/99))

## [0.0.42](https://github.com/mobile-next/mobilecli/releases/tag/0.0.42) (2025-11-27)

* iOS: Fix mjpeg framerate wda race condition ([#119](https://github.com/mobile-next/mobilecli/pull/119))
* iOS: Fix multiple real devices would override each other's pointers ([#120](https://github.com/mobile-next/mobilecli/pull/120))

## [0.0.41](https://github.com/mobile-next/mobilecli/releases/tag/0.0.41) (2025-11-26)

* General: Cache preflight cors check for a day ([#114](https://github.com/mobile-next/mobilecli/pull/114))
* General: Fix wrong error message when simulator/emulator device is offline ([#107](https://github.com/mobile-next/mobilecli/pull/107))
* iOS: Optimize "simctl list" performance by eliminating it ([#115](https://github.com/mobile-next/mobilecli/pull/115))
* iOS: Add wda session caching for faster input operations ([#111](https://github.com/mobile-next/mobilecli/pull/111))
* iOS: Support scale parameter for mjpeg ([#110](https://github.com/mobile-next/mobilecli/pull/110))
* iOS: Add progress notifications on wda installation ([#109](https://github.com/mobile-next/mobilecli/pull/109))
* Android: Improve "device list" performance by removing dependency on avdmanager ([#116](https://github.com/mobile-next/mobilecli/pull/116))
* Android: Fix screenshot from multi-display Android (like Pro Fold 9) ([#113](https://github.com/mobile-next/mobilecli/pull/113))
* Android: Make sure ANDROID_HOME path is valid ([#108](https://github.com/mobile-next/mobilecli/pull/108))
* Android: Faster emulator boot (removed -no-snapshot-load) and without window ([#117](https://github.com/mobile-next/mobilecli/pull/117))

## [0.0.40](https://github.com/mobile-next/mobilecli/releases/tag/0.0.40) (2025-11-20)

* iOS: Start tunnel before apps launch and terminate on iOS 17+ ([#106](https://github.com/mobile-next/mobilecli/pull/106))

## [0.0.39](https://github.com/mobile-next/mobilecli/releases/tag/0.0.39) (2025-11-20)

* General: Bump glob from 10.4.5 to 10.5.0 in /test ([#105](https://github.com/mobile-next/mobilecli/pull/105))
* General: Bump golang.org/x/crypto from 0.41.0 to 0.45.0 ([#104](https://github.com/mobile-next/mobilecli/pull/104))
* General: Bump js-yaml from 4.1.0 to 4.1.1 in /test ([042098c](https://github.com/mobile-next/mobilecli/commit/042098c))
* General: Upgrade golang to 1.25.0 ([#102](https://github.com/mobile-next/mobilecli/pull/102))
* General: Update go-quic to 0.49.1 ([5510c06](https://github.com/mobile-next/mobilecli/commit/5510c06))

## [0.0.38](https://github.com/mobile-next/mobilecli/releases/tag/0.0.38) (2025-11-17)

* Android: Fix broken adb access to emulator-%d ([#100](https://github.com/mobile-next/mobilecli/pull/100))

## [0.0.37](https://github.com/mobile-next/mobilecli/releases/tag/0.0.37) (2025-11-15)

* General: New and more detailed --help ([#96](https://github.com/mobile-next/mobilecli/pull/96))
* General: Make device_reboot available through jsonrpc ([#97](https://github.com/mobile-next/mobilecli/pull/97))
* Android: Translate Android API levels to Android release versions in device list ([#98](https://github.com/mobile-next/mobilecli/pull/98))

## [0.0.36](https://github.com/mobile-next/mobilecli/releases/tag/0.0.36) (2025-11-14)

* General: Progammatically boot and shutdown emulators and simulators ([#95](https://github.com/mobile-next/mobilecli/pull/95))
* General: Offline devices need to be booted manually prior to use ([#95](https://github.com/mobile-next/mobilecli/pull/95))

## [0.0.35](https://github.com/mobile-next/mobilecli/releases/tag/0.0.35) (2025-11-13)

* General: Support "type", "platform" and "includeOffline" in jsonrpc for 'devices' command ([#94](https://github.com/mobile-next/mobilecli/pull/94))
* General: Changed "devices --all" to "devices --include-offline" for consistency and clarity ([#94](https://github.com/mobile-next/mobilecli/pull/94))

## [0.0.34](https://github.com/mobile-next/mobilecli/releases/tag/0.0.34) (2025-11-13)

* General: Support --type and --platform in list devices command ([#81](https://github.com/mobile-next/mobilecli/pull/81))
* iOS: List simulators that have been initialized once (they boot fast) in "devices --all" ([#81](https://github.com/mobile-next/mobilecli/pull/81))
* iOS: Add an icon and a display name for installed webdriveragent ([#93](https://github.com/mobile-next/mobilecli/pull/93))
* Android: List offline emulators in "devices --all" ([#81](https://github.com/mobile-next/mobilecli/pull/81))

## [0.0.33](https://github.com/mobile-next/mobilecli/releases/tag/0.0.33) (2025-11-01)

* General: Fix launching mobilecli using npx on macos after split to arm64/amd64 ([#91](https://github.com/mobile-next/mobilecli/pull/91))

## [0.0.32](https://github.com/mobile-next/mobilecli/releases/tag/0.0.32) (2025-11-01)

* General: Use USERPROFILE and LOCALAPPDATA on Windows to locate adb.exe without relying on PATH ([#88](https://github.com/mobile-next/mobilecli/pull/88))

## [0.0.31](https://github.com/mobile-next/mobilecli/releases/tag/0.0.31) (2025-10-23)

* Android: CRLF was getting in the way of mjpeg on Windows ([#86](https://github.com/mobile-next/mobilecli/pull/86))

## [0.0.30](https://github.com/mobile-next/mobilecli/releases/tag/0.0.30) (2025-10-23)

* General: Do not attempt fetching iOS simulators if not running on macos ([#85](https://github.com/mobile-next/mobilecli/pull/85))
* iOS: Skip tunnel creation if running on iOS 16.x and below ([#84](https://github.com/mobile-next/mobilecli/pull/84))
* Android: CRLF was getting in the way of screenshots on Windows ([#85](https://github.com/mobile-next/mobilecli/pull/85))

## [0.0.29](https://github.com/mobile-next/mobilecli/releases/tag/0.0.29) (2025-10-21)

* General: Split mac binaries into arm64 and amd64 for smaller packages ([06d7e89](https://github.com/mobile-next/mobilecli/commit/06d7e89e5cb94848ed0a12f74c80726b81c15947))

## [0.0.28](https://github.com/mobile-next/mobilecli/releases/tag/0.0.28) (2025-10-07)

* General: Statically linked binaries for linux ([#79](https://github.com/mobile-next/mobilecli/pull/79))

## [0.0.27](https://github.com/mobile-next/mobilecli/releases/tag/0.0.27) (2025-10-05)

* General: Fix potential zip-split security issue when unpacking wda ([#76](https://github.com/mobile-next/mobilecli/pull/76))
* iOS: Set MJPEG server to stream at 30 fps instead of default 10 ([#78](https://github.com/mobile-next/mobilecli/pull/78))
* iOS: Fix buggy 'device info' on an iOS device when wda wasn't running prior ([#77](https://github.com/mobile-next/mobilecli/pull/77))

## [0.0.26](https://github.com/mobile-next/mobilecli/releases/tag/0.0.26) (2025-10-02)

* iOS: Added swipe command, use "mobilecli io swipe" ([#72](https://github.com/mobile-next/mobilecli/pull/72))
* Simulator: Fixed 'mobilecli device info', it requires wda prior ([#73](https://github.com/mobile-next/mobilecli/pull/73))
* Android: Added swipe command, use "mobilecli io swipe" ([#72](https://github.com/mobile-next/mobilecli/pull/72))

## [0.0.25](https://github.com/mobile-next/mobilecli/releases/tag/0.0.25) (2025-09-26)

* General: fixed '--version' on windows and linux distributables ([#69](https://github.com/mobile-next/mobilecli/pull/69))
* General: renamed 'dump source' to 'dump ui' ([#68](https://github.com/mobile-next/mobilecli/pull/68))
* General: upgraded golang to 1.24.7 ([#66](https://github.com/mobile-next/mobilecli/pull/66))
* iOS: support orientation get and set to 'landscape' and 'portrait' ([#67](https://github.com/mobile-next/mobilecli/pull/67))
* iOS: removed a printf in 'dump ui' that was tainting the json output ([#68](https://github.com/mobile-next/mobilecli/pull/68))
* Android: support orientation get and set to 'landscape' and 'portrait' ([#67](https://github.com/mobile-next/mobilecli/pull/67))

## [0.0.24](https://github.com/mobile-next/mobilecli/releases/tag/0.0.24) (2025-09-23)

* iOS: support longpress ([#54](https://github.com/mobile-next/mobilecli/pull/54))
* iOS: dump ui hierarchy using wda's /source ([#53](https://github.com/mobile-next/mobilecli/pull/53))
* iOS: launch wda on different ports, to enable multiple simulators and real devices on the same host ([#52](https://github.com/mobile-next/mobilecli/pull/52))
* Android: support longpress ([#54](https://github.com/mobile-next/mobilecli/pull/54))
* Android: dump ui hierarchy using uiautomator ([#53](https://github.com/mobile-next/mobilecli/pull/53))

## [0.0.23](https://github.com/mobile-next/mobilecli/releases/tag/0.0.23) (2025-09-18)

* General: all logs moved to --verbose ([#48](https://github.com/mobile-next/mobilecli/pull/48))
* iOS: fixed "ENTER" io button command ([#50](https://github.com/mobile-next/mobilecli/pull/50))
* iOS: added version to device list response, for both real devices and simulators ([#51](https://github.com/mobile-next/mobilecli/pull/51))
* Android: added OS version to device list response (eg "16") ([#51](https://github.com/mobile-next/mobilecli/pull/51))

## [0.0.22](https://github.com/mobile-next/mobilecli/releases/tag/0.0.22) (2025-09-10)

* iOS: launch wda on real devices if needed ([#45](https://github.com/mobile-next/mobilecli/pull/45))
* iOS: automatically detect wda installed device, regardless on bundle identifier ([#45](https://github.com/mobile-next/mobilecli/pull/45))

## [0.0.21](https://github.com/mobile-next/mobilecli/releases/tag/0.0.21) (2025-09-08)

* Android: return the avd name if emulator supports (eg 'Pixel 5' instead of 'sdk_gphone64_arm64') ([#42](https://github.com/mobile-next/mobilecli/pull/42))
* Android: support for POWER and APP_SWITCH buttons ([#44](https://github.com/mobile-next/mobilecli/pull/44))

## [0.0.20](https://github.com/mobile-next/mobilecli/releases/tag/0.0.20) (2025-09-04)

* iOS: fixed potential race-condition in waiting for wda installation on simulator ([#41](https://github.com/mobile-next/mobilecli/pull/41))
* Android: try $HOME/Library/Android if $ANDROID_HOME is not configured ([#40](https://github.com/mobile-next/mobilecli/pull/40))
* Android: support --scale and --quality for `screencapture` mjpeg streaming ([#39](https://github.com/mobile-next/mobilecli/pull/39))

## [0.0.19](https://github.com/mobile-next/mobilecli/releases/tag/0.0.19) (2025-09-03)

* General: run tests on iOS 16, 17 and 18 simulators upon pull-request ([#35](https://github.com/mobile-next/mobilecli/pull/35))
* General: upgraded go-quic libraries for security ([5d35293](https://github.com/mobile-next/mobilecli/commit/5d35293d6bd4164c9354b365129c7ae46ceb60a7#diff-33ef32bf6c23acb95f5902d7097b7a1d5128ca061167ec0716715b0b9eeaa5f6R12))
* iOS: embedded go-ios as a library, go-ios is no longer required to be installed before ([#34](https://github.com/mobile-next/mobilecli/pull/34))

## [0.0.18](https://github.com/mobile-next/mobilecli/releases/tag/0.0.18) (2025-08-26)

* iOS: proper handling and forwarding of port 9100 ([#33](https://github.com/mobile-next/mobilecli/pull/33))
* Simulator: use localhost:9100 properly for mjpeg streaming ([#33](https://github.com/mobile-next/mobilecli/pull/33))

## [0.0.17](https://github.com/mobile-next/mobilecli/releases/tag/0.0.17) (2025-08-25)

* iOS: fix locating go-ios executable when creating tunnel ([#32](https://github.com/mobile-next/mobilecli/pull/32))

## [0.0.16](https://github.com/mobile-next/mobilecli/releases/tag/0.0.16) (2025-08-25)

* General: fix zipslip security warning ([c21e7f0](https://github.com/mobile-next/mobilecli/commit/c21e7f0d8ad22eac583ef166a5a4b836e908cf12))
* General: version command showed 'dev' after refactor of cli package ([0bb104f](https://github.com/mobile-next/mobilecli/commit/0bb104f7f078e672bd27c0455274cd2d46066827))
* iOS: check for go-ios path through GO_IOS_PATH env ([1465914](https://github.com/mobile-next/mobilecli/commit/14659146758931d6531f95b603b48fd15fe07ed0))

## [0.0.15](https://github.com/mobile-next/mobilecli/releases/tag/0.0.15) (2025-08-25)

* General: refactored all commands into "cli" package ([8115a787](https://github.com/mobile-next/mobilecli/commit/8115a7873b62b3b66a79680c3b95a3db792fa5fb))
* General: reimplemented all tests into golang, added coverage tests ([4390b11](https://github.com/mobile-next/mobilecli/commit/4390b11b11ac657ee7694298fe0902687e61d0fc))
* General: better error responses for jsonrpc protocol ([b7ca4a8](https://github.com/mobile-next/mobilecli/commit/b7ca418c8b8e31c5c2776a231bfcdae6dbed3b4c))
* iOS: automatically start webdriver agent if installed on device ([02025dd](https://github.com/mobile-next/mobilecli/commit/02025ddd13581edcbf4f932ac46dcc5e33a6e2ec))
* iOS: automatically start port forwarding for port 8100 using a dynamic source port ([02025dd](https://github.com/mobile-next/mobilecli/commit/02025ddd13581edcbf4f932ac46dcc5e33a6e2ec))
* iOS: automatically start userland tunnel for iOS 17 ([02025dd](https://github.com/mobile-next/mobilecli/commit/02025ddd13581edcbf4f932ac46dcc5e33a6e2ec))
* iOS: fixed bad parsing of go-ios output if warning was printed ([2150f27](https://github.com/mobile-next/mobilecli/commit/2150f279bae927c2a19f2558bb81afcc1df03b54))
* iOS: use "ios" and fallback to "go-ios" ([2150f27](https://github.com/mobile-next/mobilecli/commit/2150f279bae927c2a19f2558bb81afcc1df03b54))
* iOS: support multiple custom gestures to be passed to device ([b7ca418](https://github.com/mobile-next/mobilecli/commit/b7ca418c8b8e31c5c2776a231bfcdae6dbed3b4c))
* Simulator: automatically donwload webdriveragent for simulator ([0dbe361](https://github.com/mobile-next/mobilecli/commit/0dbe3612ef5758523028433f1e168ddac98544e0))
* Simulator: automatically install webdriveragent on simulator if needed ([0dbe361](https://github.com/mobile-next/mobilecli/commit/0dbe3612ef5758523028433f1e168ddac98544e0))

