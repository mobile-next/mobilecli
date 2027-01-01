# Network interception

`mobilecli network` lets you pause the HTTP requests an app makes and decide what
happens to each one: let it through, change it, answer it with a fake response,
or make it fail. It is the mobile equivalent of Playwright's `route()`.

Typical uses: return a fixed API response so a test does not depend on a backend,
simulate a server error or a dropped connection, or rewrite a request to point at
a staging server.

## Requirements

- A **debuggable app you own**: an Android build with `android:debuggable="true"`,
  or an iOS build with the `get-task-allow` entitlement (any Debug build). App
  Store and release builds cannot be attached to.
- The app must be in the **foreground** when `network listen` starts. mobilecli
  attaches to whichever app is in front.
- The app must use a [supported network stack](#what-is-intercepted). Requests
  sent through anything else are not seen at all.

No proxy, no certificate, and no change to the app are needed. mobilecli loads a
small agent into the running app, and the agent hooks the app's HTTP client from
the inside, so HTTPS requests are seen in clear text.

## Quick start

Open the app, then start a listener. Each `--pause` is a URL pattern; only
requests that match one are paused.

```
mobilecli network listen --device <id> --pause '**/api/**'
```

The listener prints one JSON object per line for every paused request, and keeps
running until you press Ctrl+C:

```json
{"type":"paused","requestId":"12","method":"GET","url":"https://api.example.com/api/user","headers":{"accept":"*/*"},"body":null,"stack":"okhttp"}
```

The app is now waiting. From another terminal, answer with the `requestId`:

```
# fake the response
mobilecli network fulfill --device <id> --id 12 --status 200 \
    --header content-type=application/json --body '{"name":"Test User"}'
```

Every paused request takes exactly one answer: `continue`, `fulfill` or `abort`.

## Commands

### `network listen`

```
mobilecli network listen --device <id> [--pause <pattern>]...
```

Turns interception on and streams paused requests as newline-delimited JSON on
stdout. Stopping it (Ctrl+C) turns interception off and releases anything still
paused.

`--pause` takes a glob that is matched against the **whole URL**, scheme and query
string included:

| Pattern | Matches |
|---|---|
| `*` | any run of characters except `/` |
| `**` | any run of characters, `/` included |
| `?` | exactly one character |

Prefix the pattern with an HTTP method to restrict it: `--pause 'POST **/login'`.
Repeat `--pause` for several routes. With no `--pause` at all, every request is
paused.

Only one listener can run per device. A second `network listen` on the same
device is refused, even for a different app.

### `network continue`

```
mobilecli network continue --device <id> --id <requestId>
    [--url <url>] [--method <method>] [--header key=value]... [--body <text|@file>]
```

Lets the request go to the real server. With no other flags the request is sent
unchanged. Each flag overrides one part of it:

- `--header` replaces a header of the same name (case-insensitive) or adds a new
  one. Headers you do not mention are kept.
- `--body` takes literal text, or `@path` to read the body from a file.

### `network fulfill`

```
mobilecli network fulfill --device <id> --id <requestId>
    [--status <code>] [--header key=value]... [--body <text|@file>]
```

Answers the request with a response you supply. The request never reaches the
server. `--status` defaults to 200.

### `network abort`

```
mobilecli network abort --device <id> --id <requestId> [--error <code>]
```

Makes the request fail in the app as a network error. `--error` is a hint for the
kind of failure:

| `--error` | iOS error the app sees | Android error the app sees |
|---|---|---|
| `timedout` | `NSURLErrorTimedOut` | `IOException` with the code in its message |
| `connectionrefused` | `NSURLErrorCannotConnectToHost` | `IOException` with the code in its message |
| anything else, or omitted | `NSURLErrorNetworkConnectionLost` | `IOException` with the code in its message |

On Android every abort is a plain `IOException`; the code only appears in the
message (`mobilecli network abort: timedout`).

## The paused event

| Field | Meaning |
|---|---|
| `type` | `paused` |
| `requestId` | Use this as `--id`. Unique while the app process lives. |
| `method`, `url`, `headers` | The request as the app built it. |
| `body` | The request body, **base64-encoded**, or `null` when there is none. |
| `bodyTruncated` | Present and `true` when the body is larger than 256 KiB, or on iOS a stream of unknown length. `body` then has only its start, or is `null`. Only the event is cut short; the app still sends the full body. |
| `stack` | Which hook caught the request: `okhttp` on Android, `urlsession` on iOS. |

## Scripting it

The listener and the answers are separate commands, so a script reads the stream
and answers each event. This one fakes every matching response:

```bash
mobilecli network listen --device "$DEVICE" --pause '**/api/user' |
while read -r line; do
    id=$(echo "$line" | jq -r 'select(.type == "paused") | .requestId')
    [ -n "$id" ] || continue
    mobilecli network fulfill --device "$DEVICE" --id "$id" --status 200 \
        --header content-type=application/json --body '{"name":"Test User"}'
done
```

## From the JSON-RPC API

A client of `mobilecli server` uses seven methods, over WebSocket or HTTP. They
have no stream, so the client opens a session and polls it. All parameters are in
[openrpc.md](openrpc.md).

| Method | Params | Returns |
|---|---|---|
| `device.network.enable` | `{deviceId, bundleId}` | `{sessionId}` |
| `device.network.poll` | `{deviceId, sessionId, cursor?, timeout?}` | `{events, cursor}` |
| `device.network.fulfill` | `{deviceId, sessionId, requestId, status?, headers?, body?}` | `{status:"ok"}` |
| `device.network.continue` | `{deviceId, sessionId, requestId, url?, method?, headers?, body?}` | `{status:"ok"}` |
| `device.network.abort` | `{deviceId, sessionId, requestId, errorCode?}` | `{status:"ok"}` |
| `device.network.fetch` | `{deviceId, sessionId, requestId, fetchId, url?, method?, headers?, body?}` | `{status:"ok"}` |
| `device.network.disable` | `{deviceId, sessionId}` | `{status:"ok"}` |

- `enable` returns once interception is on. `bundleId` must be the app in front.
  After that the session stays with that app, also when a permission dialog covers it.
- Every request that [can be intercepted](#what-is-intercepted) is paused, and the
  client decides what happens to each one. It has to `continue` the ones it does not
  care about. The API has no URL patterns: `--pause` belongs to `network listen`.
- Another app in front is different: the system may suspend the one behind it, on iOS
  within seconds. A short visit is fine, but the session fails if the app stays
  suspended for more than about 30 seconds, or if you answer one of its requests
  meanwhile.
- `poll` waits up to 20 seconds (`timeout`, in milliseconds) for a
  [paused](#the-paused-event) or [fetched](#fetching-the-real-response) event. Pass the `cursor` of each reply to the next
  poll. Until you do, the same events are returned again, so a poll whose reply was
  lost can be repeated. A reply is at most 8 MiB, and the rest comes with the next
  poll.
- `fulfill`, `continue` and `abort` answer one paused request, like the commands of the
  same name. `body` is base64, and `""` is an empty body. `status` is 200 when omitted.
  Repeating a call returns the outcome of the first one, for the last 10,000 requests of
  the session. A different answer to the same request is refused. A body over 4 MiB, or an
  answer over 6 MiB once encoded, is refused too, and the request stays paused, so it can
  still be answered.
- `fetch` gets the real response of a paused request, see
  [below](#fetching-the-real-response).
- `disable` ends the session and lets paused requests continue, except those that were
  [fetched](#fetching-the-real-response). It is safe to repeat, and also succeeds for a
  session that is not known. If the app cannot be reached, its requests are released by
  themselves within about 45 seconds.

Keep polling, even while answering: 60 seconds without a poll ends the session.
Starting a session is refused while another one, or a `network listen`, is running on
the device. So after a client crashes, the next one may have to wait up to 80 seconds:
the last poll, and then the 60 seconds.

Every error has code `-32000`, and `data` says what happened. These mean the session
you asked for is over:

| `data` starts with | Reason |
|---|---|
| `network session not found` | Unknown session ID, one replaced by a newer session, or the daemon was restarted |
| `network session closed` | `disable` was called, or the daemon is stopping |
| `network session expired` | Nobody polled for 60 seconds |
| `network session failed` | Lost contact with the app, such as when it was closed or restarted, or more than 128 MiB of events were not acknowledged |

### Fetching the real response

`device.network.fetch` makes the app send a paused request and gives the response to you
instead of the app. The request stays paused. Then answer it, for example with `fulfill`
and a changed body. It is what Playwright's `route.fetch()` does.

```json
{"method":"device.network.fetch","params":{"deviceId":"...","sessionId":"...","requestId":"12","fetchId":"a"}}
```

`url`, `method`, `headers` and `body` change what is sent, like in `continue`. The call
returns at once, and the response comes with a `poll`:

```json
{"type":"fetched","requestId":"12","fetchId":"a","url":"https://api.example.com/api/user","status":200,"statusText":"OK","headers":{"content-type":"application/json"},"body":"eyJuYW1lIjoiQW5uYSJ9"}
```

A fetch without a response gives an error instead:

```json
{"type":"fetched","requestId":"12","fetchId":"a","error":"Could not connect to the server."}
```

| Field | Meaning |
|---|---|
| `requestId`, `fetchId` | The ones the fetch was called with. |
| `url` | Where the response came from, after redirects. |
| `status`, `statusText` | The status line. `statusText` is empty with HTTP/2, which has none, and on iOS, which does not tell. |
| `headers` | The response headers. The values of a repeated header are joined with `, `, and those of `set-cookie` with a line break. iOS joins cookies with a comma too. |
| `body` | The whole body, **base64-encoded**, and `""` when it is empty. |
| `error` | Why there is no response. Then only the IDs and `canceled` come with it. |
| `canceled` | Present and `true` when the app cancelled the request, or stopped waiting for it, during the fetch. The request is over then and cannot be answered. |

- You choose the `fetchId`, at most 256 bytes. Repeating a call with the same `fetchId` never sends the
  request again, and one with other content is refused. Use a new `fetchId` to fetch the
  request once more, after the event of the previous fetch.
- Every fetch gives one event, unless you answer the request before it, or the session ends.
- `fulfill`, `continue` and `abort` work during a fetch as well, and win over its result.
  `abort` ends the fetch. On iOS the others do too, but on Android the app gets the answer
  only once the fetch is over.
- `continue` after a fetch sends the request again.
- A request that was fetched is never sent again by itself. If the session ends or no
  answer comes in time, it **fails** in the app instead of continuing.
- The 60 seconds to answer start again when a fetch ends. The timeout of the app itself
  keeps running, so the app may give up during a slow fetch.
- The body can be at most 4 MiB, and the whole event 6 MiB once encoded. The app holds at
  most 16 MiB of response bodies that were not polled yet. Past a limit the fetch gives
  an error, and the request can still be answered.
- A request body that can only be sent once cannot be fetched, unless you pass another
  `body`. On iOS that is one that reaches the agent as a stream with no known length or
  over 256 KiB, and `URLSession` hands on most bodies as a stream.
- On Android a fetch needs OkHttp 3.9 or later.
- iOS decompresses the body, and removes `content-encoding` and `content-length`. OkHttp
  does the same, except when the app or your `headers` set `accept-encoding`: then the body
  is as the server sent it, and `content-encoding` says how.
- The request comes from the app, with its cookies and its access to servers that your
  machine cannot reach. On iOS the [known limits](#ios) of `continue` apply.

## It never leaves the app stuck

A paused request continues **unchanged** whenever no answer can arrive:

- the listener stops or crashes, or the API session ends,
- no answer comes within about 60 seconds,
- more than 256 requests are already paused in the app (extra matching requests
  are not paused at all).

The exception is a request that was [fetched](#fetching-the-real-response): it may have
reached the server already, so it fails instead.

So a test that dies halfway does not leave the app hanging on its network calls.

## What is intercepted

This is the honest list. "Tested" means the mobilecli end-to-end suite exercises
it against the playground app. "Expected" means it sits on top of a tested stack
and should work, but nobody has checked.

### Android

| Network stack | Status |
|---|---|
| OkHttp (`okhttp3`) | **Supported, tested.** |
| Ktor with the OkHttp engine, which `ktor-client-engine-defaults` has | **Supported, tested.** |
| Libraries built on OkHttp: Retrofit, Coil, Apollo, Glide's OkHttp integration, React Native `fetch` | Expected to work, not tested. |
| `HttpURLConnection` (and Volley, which uses it by default) | **Not intercepted.** Requests pass through untouched. |
| Cronet | Not intercepted. |
| Ktor with the CIO or Android engine | Not intercepted. |
| Flutter (`dart:io`, `http`, `dio`) | Not intercepted. Dart does its own networking, outside Java. |
| WebView page traffic | Not intercepted. |

The hook looks for the class `okhttp3.OkHttpClient` by name. A build whose
minifier has renamed OkHttp's classes is not intercepted. Debug builds are
normally not minified.

### iOS

| Network stack | Status |
|---|---|
| `URLSession.shared` data tasks | **Supported, tested.** |
| Data tasks on your own `URLSession` (default or ephemeral configuration) | **Supported, tested.** |
| Alamofire | **Supported, tested**, HTTP and HTTPS. |
| Ktor with the Darwin engine, which `ktor-client-engine-defaults` has | **Supported, tested.** |
| Other libraries built on `URLSession` data tasks, React Native `fetch` | Expected to work, not tested. |
| Upload tasks, download tasks, background sessions | Not intercepted. |
| WebSockets | Not intercepted. |
| `WKWebView` page traffic | Not intercepted. It runs in a separate process. |
| Flutter (`dart:io`, `http`, `dio`) | Not intercepted. |
| Network.framework, gRPC and other non-`URLSession` clients | Not intercepted. |

Known limits on iOS:

- A request you `continue` or fetch is re-sent by a session the agent owns. It uses the
  app's shared cookie store and credentials. If the app's session has a private
  cookie store, or handles authentication or certificate pinning in delegate
  callbacks, those do not apply to the re-sent request.
- Only `http` and `https` URLs are considered.
- Invalidating a `URLSession` (`invalidateAndCancel()`) does not cancel its intercepted
  requests if the app made the session, or its configuration, before mobilecli attached.
  Cancelling a request does.

### Versions tested

"Unit tests" run the hook in a real client on a computer, for every change. "Device tests"
load it into the playground app on an Android emulator or an iOS simulator. OkHttp older than
4.12 may work, but is not tested.

| Library | Version | Unit tests | Device tests |
|---|---|---|---|
| OkHttp | 4.12.0 | Yes | Yes |
| OkHttp | 5.0.0 | Yes | No |
| OkHttp | 5.5.1 | Yes | Yes |
| Ktor | 3.6.3 | No | Yes |

There is no version of `URLSession` to list, because it is part of iOS.

### Devices

| Device | Status |
|---|---|
| Android emulator | Tested. |
| Android real device | Tested. |
| iOS simulator | Tested. |
| iOS real device | Tested. The agent is loaded over the debugger connection with no re-signing. |

Attaching to an app on a real iOS device pauses it for a few seconds the first
time. A simulator app is not paused, unless it runs as x86_64: that takes `lldb`,
and about 5 seconds. After that the agent stays loaded until the app exits. On a
simulator the agent is found again after the mobilecli daemon restarts; on a real
device, restart the app after restarting the daemon.

## What is coming later

None of this exists yet:

- **Capture without pausing**: `request`, `response`, `finished` and `failed`
  events for every request, so you can log traffic without answering it.
- **HAR recording**, built on those events.
- **`HttpURLConnection`** on Android.
- **WebView traffic**, through the Chrome DevTools `Fetch` domain on Android.
- Under consideration: Cronet, Ktor CIO, and Flutter's `dart:io`.

## Protocol reference

The CLI commands are thin wrappers. The host talks to the in-app agent over the
same forwarded RPC socket that drives webviews, with these methods:

| Method | Params | Returns |
|---|---|---|
| `network.enable` | `{routes: [{url, method?}]}` | `{status:"ok"}` |
| `network.poll` | `{}`, long-polls up to about 30 s | `{events: [...]}` |
| `network.continue` | `{requestId, url?, method?, headers?, body?}` | `{status:"ok"}` |
| `network.fulfill` | `{requestId, status, headers?, body?}` | `{status:"ok"}` |
| `network.abort` | `{requestId, errorCode?}` | `{status:"ok"}` |
| `network.fetch` | `{requestId, fetchId, url?, method?, headers?, body?}` | `{status:"ok"}`, and a `fetched` event later |
| `network.disable` | `{}` | `{status:"ok"}` |

Bodies are base64 in both directions at this level; the CLI encodes `--body` for
you. A message to the agent can be at most 6 MiB, and one poll returns at most 8 MiB. The
model follows the Chrome DevTools `Fetch` domain, which is what
Playwright's `route()` is built on.

The daemon runs one poll loop per `network listen` and relays each event to the
CLI. For `device.network.*` it runs the same loop and buffers the events until they
are acknowledged. The in-app hooks live in `agents/android/java/` (`Network.java`,
`OkHttpHook.java`) and `agents/ios/injected/network.m`. The host side lives in
`internal/devices/network.go`, `internal/commands/network.go`,
`internal/commands/network_session.go` and `internal/cli/network.go`.
