package devices

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func Test_deviceServerIdleTimeout_defaultsToThirtyMinutes(t *testing.T) {
	t.Setenv(deviceServerIdleTimeoutEnv, "")

	if got := deviceServerIdleTimeout(); got != 30*time.Minute {
		t.Errorf("got %s, want 30m", got)
	}
}

func Test_deviceServerIdleTimeout_readsTheEnvironment(t *testing.T) {
	t.Setenv(deviceServerIdleTimeoutEnv, "2s")

	if got := deviceServerIdleTimeout(); got != 2*time.Second {
		t.Errorf("got %s, want 2s", got)
	}
}

func Test_deviceServerIdleTimeout_ignoresAValueItCannotUse(t *testing.T) {
	for _, value := range []string{"soon", "-5m", "0"} {
		t.Setenv(deviceServerIdleTimeoutEnv, value)

		if got := deviceServerIdleTimeout(); got != 30*time.Minute {
			t.Errorf("%q: got %s, want the 30m default", value, got)
		}
	}
}

func Test_deviceServerForwardTarget_isTheLocalabstractSocketByDefault(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "")

	if target := deviceServerForwardTarget(); target != "localabstract:mobilecli-server" {
		t.Errorf("got %q, want the localabstract socket", target)
	}
	if args, token := deviceServerLaunchArgs(); args != "" || token != "" {
		t.Errorf("got %q %q, want no argument and no token", args, token)
	}
}

func Test_deviceServerForwardTarget_usesTheTCPPortFromTheEnvironment(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")

	if target := deviceServerForwardTarget(); target != "tcp:27100" {
		t.Errorf("got %q, want tcp:27100", target)
	}
}

func Test_deviceServerLaunchArgs_giveATCPServerAFreshTokenEachLaunch(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")

	args, token := deviceServerLaunchArgs()
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(token) {
		t.Fatalf("token %q is not 32 hex characters", token)
	}
	if args != " --tcp-port=27100 --token="+token {
		t.Errorf("got %q, want the port and the token", args)
	}
	if _, again := deviceServerLaunchArgs(); again == token {
		t.Error("two launches got the same token")
	}
}

func Test_deviceServerForwardTarget_ignoresAValueThatIsNotATCPPort(t *testing.T) {
	for _, value := range []string{"soon", "-1", "0", "65536"} {
		t.Setenv(deviceServerTCPPortEnv, value)

		if target := deviceServerForwardTarget(); target != "localabstract:mobilecli-server" {
			t.Errorf("%q: got %q, want the localabstract socket", value, target)
		}
		if args, token := deviceServerLaunchArgs(); args != "" || token != "" {
			t.Errorf("%q: got %q %q, want no argument and no token", value, args, token)
		}
	}
}

// deviceServerStub answers like DeviceServer started with token on a TCP port:
// a request without a token but with a challenge gets the HMAC-SHA256 of the
// challenge keyed by the token, device.version needs the token, and anything
// else is refused.
func deviceServerStub(t *testing.T, token string) int {
	t.Helper()
	return deviceServerStubAnsweringAfter(t, token, 0)
}

// deviceServerStubAnsweringAfter is deviceServerStub behind a forward that
// takes delay to answer each request. A forward that carries every connection
// over a network to the device, as AWS Device Farm's Device Connect does, needs
// two round trips, a few hundred milliseconds.
func deviceServerStubAnsweringAfter(t *testing.T, token string, delay time.Duration) int {
	t.Helper()
	server := deviceServerStubServer(t, token, delay)
	return tcpPort(t, server.Listener.Addr())
}

// proofFor is the HMAC-SHA256 of challenge keyed by token, in lowercase hex.
func proofFor(token, challenge string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(challenge))
	return hex.EncodeToString(mac.Sum(nil))
}

func deviceServerStubServer(t *testing.T, token string, delay time.Duration) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		if challenge := r.Header.Get("X-Mobilecli-Challenge"); challenge != "" && r.Header.Get("X-Mobilecli-Token") == "" {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":null,"result":{"proof":%q}}`, proofFor(token, challenge))
			return
		}
		if r.Header.Get("X-Mobilecli-Token") != token {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32001,"message":"Unauthorized"}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"1","result":{"dexSha256":%q}}`, embeddedDexSHA256())
	}))
	t.Cleanup(server.Close)
	return server
}

// takePort listens on port of 127.0.0.1 as an app that takes DeviceServer's port
// would, answers every read with a JSON-RPC result carrying a made-up proof, and
// returns everything it has been sent so far.
func takePort(t *testing.T, port int) func() string {
	t.Helper()
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	body := `{"jsonrpc":"2.0","id":"1","result":{"proof":"00"}}`
	reply := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	var mu sync.Mutex
	var received bytes.Buffer
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					mu.Lock()
					received.Write(buf[:n])
					mu.Unlock()
					if err != nil {
						return
					}
					_, _ = conn.Write([]byte(reply))
				}
			}()
		}
	}()
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return received.String()
	}
}

func Test_serverRequest_sendsTheCallOnTheConnectionThatProvedTheToken(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	var mu sync.Mutex
	var provedOn, calledOn []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if challenge := r.Header.Get("X-Mobilecli-Challenge"); challenge != "" && r.Header.Get("X-Mobilecli-Token") == "" {
			provedOn = append(provedOn, r.RemoteAddr)
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":null,"result":{"proof":%q}}`, proofFor("s3cret", challenge))
			return
		}
		if r.Header.Get("X-Mobilecli-Token") == "s3cret" {
			calledOn = append(calledOn, r.RemoteAddr)
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":{}}`))
	}))
	t.Cleanup(server.Close)
	device := &AndroidDevice{id: "emulator-5554", serverPort: tcpPort(t, server.Listener.Addr()), serverToken: "s3cret"}

	if _, err := device.serverRequest("device.io.tap", tapParams{X: 1, Y: 2}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calledOn) != 1 || len(provedOn) != 1 || calledOn[0] != provedOn[0] {
		t.Errorf("proved on %v, called on %v: want one call, on the connection that proved the token", provedOn, calledOn)
	}
}

func Test_serverRequest_sendsNeitherTokenNorCallToAListenerThatTookThePortLater(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	server := deviceServerStubServer(t, "s3cret", 0)
	port := tcpPort(t, server.Listener.Addr())
	if err := waitForDeviceServer(port, "s3cret", time.Second); err != nil {
		t.Fatal(err)
	}
	fakeAdbWithForward(t, "emulator-5554", port, "tcp:27100")
	device := &AndroidDevice{id: "emulator-5554", serverPort: port, serverToken: "s3cret"}

	// DeviceServer exits, and another listener takes its port
	server.Close()
	received := takePort(t, port)

	_, _ = device.serverRequest("device.io.text", textParams{Text: "hunter2"})

	got := received()
	if !strings.Contains(got, "X-Mobilecli-Challenge") {
		t.Errorf("the listener that took the port got no challenge:\n%s", got)
	}
	if strings.Contains(got, "s3cret") || strings.Contains(got, "hunter2") {
		t.Errorf("the listener that took the port got the token or the call:\n%s", got)
	}
}

// squatterStub listens where DeviceServer should, as any app on the device can
// on a TCP port of its loopback before DeviceServer does. It answers every
// request with the dex hash, which is public, and returns the tokens it was sent.
func squatterStub(t *testing.T) (int, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var tokens []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get("X-Mobilecli-Token"); token != "" {
			mu.Lock()
			tokens = append(tokens, token)
			mu.Unlock()
		}
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"1","result":{"dexSha256":%q,"proof":"00"}}`, embeddedDexSHA256())
	}))
	t.Cleanup(server.Close)
	return tcpPort(t, server.Listener.Addr()), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), tokens...)
	}
}

func Test_waitForDeviceServer_takesTheServerItStarted(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	if err := waitForDeviceServer(deviceServerStub(t, "s3cret"), "s3cret", time.Second); err != nil {
		t.Errorf("got %v, want the server taken", err)
	}
}

func Test_waitForDeviceServer_takesTheServerBehindASlowForward(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	port := deviceServerStubAnsweringAfter(t, "s3cret", 400*time.Millisecond)

	if err := waitForDeviceServer(port, "s3cret", 5*time.Second); err != nil {
		t.Errorf("got %v, want the server taken", err)
	}
}

// fakeAdbWithForward puts an adb on the SDK path whose `forward --list` shows
// serial forwarding port to target and on which no DeviceServer process runs,
// and returns the file it logs each call to.
func fakeAdbWithForward(t *testing.T, serial string, port int, target string) string {
	t.Helper()
	return fakeAdb(t, fmt.Sprintf("case \"$*\" in *'forward --list'*) echo '%s tcp:%d %s' ;; *pgrep*) exit 1 ;; esac", serial, port, target))
}

// fakeAdb puts an adb on the SDK path that logs each call to the returned file,
// then runs body: sh that sees the call as "$*" and the log as "$CALLS".
func fakeAdb(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == goosWindows {
		t.Skip("the fake adb is a shell script")
	}
	sdk := t.TempDir()
	calls := filepath.Join(sdk, "calls")
	createFakeSdk(t, sdk, false)
	script := fmt.Sprintf("#!/bin/sh\nCALLS='%s'\necho \"$*\" >> \"$CALLS\"\n%s\n", calls, body)
	if err := os.WriteFile(adbIn(sdk), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_HOME", sdk)
	return calls
}

// adbForwardFails is a fakeAdb case: `adb forward tcp:...` fails as it does
// without a device.
const adbForwardFails = `*' forward tcp:'*) echo 'adb: error: device offline' >&2; exit 1 ;;`

func Test_startDeviceServer_waitsForTheServerItAbandonsToExit(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	// the server is still there at the first two checks after it is told to stop
	calls := fakeAdb(t, "case \"$*\" in\n"+adbForwardFails+"\n"+
		`*pgrep*) [ "$(grep -c pgrep "$CALLS")" -le 2 ] && exit 0; exit 1 ;;`+"\nesac")
	device := &AndroidDevice{id: "emulator-5554"}

	_, _, err := device.startDeviceServer()

	if err == nil || !strings.Contains(err.Error(), "device offline") || strings.Contains(err.Error(), "still running") {
		t.Fatalf("got %v, want only the forward's error", err)
	}
	if log, _ := os.ReadFile(calls); strings.Count(string(log), "pgrep") < 3 {
		t.Errorf("startup returned before the server it abandoned was gone:\n%s", log)
	}
}

func Test_startDeviceServer_reportsAnAbandonedServerThatStaysUp(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	fakeAdb(t, "case \"$*\" in\n"+adbForwardFails+"\n*pgrep*) exit 0 ;;\nesac")
	device := &AndroidDevice{id: "emulator-5554"}

	_, _, err := device.startDeviceServer()

	if err == nil || !strings.Contains(err.Error(), "device offline") || !strings.Contains(err.Error(), "still running") {
		t.Errorf("got %v, want the forward's error and the server that did not stop", err)
	}
}

func Test_startDeviceServer_givesUpOnCleanupThatHangs(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	// the forward comes up but nothing answers on it; removing it hangs, and so
	// does every kill after the one before the launch
	fakeAdb(t, `case "$*" in
*'forward --list'*) ;;
*'forward --remove'*) exec sleep 30 ;;
*pkill*) [ "$(grep -c pkill "$CALLS")" -ge 2 ] && exec sleep 30 ;;
*pgrep*) exit 1 ;;
esac`)
	device := &AndroidDevice{id: "emulator-5554"}

	start := time.Now()
	_, _, err := device.startDeviceServer()

	if err == nil {
		t.Error("a server that never answered was taken")
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("startup waited %s for cleanup that hangs", elapsed)
	}
}

func Test_deviceServerProvesToken_readsOnlyASmallAnswer(t *testing.T) {
	// a listener that is not DeviceServer answers with 1 MiB, 1 KiB at a time
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_, _ = http.ReadRequest(bufio.NewReader(conn))
				_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", 1<<20)
				chunk := bytes.Repeat([]byte("x"), 1<<10)
				for i := 0; i < 1<<10; i++ {
					if _, err := conn.Write(chunk); err != nil {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
		}
	}()

	start := time.Now()
	proved := deviceServerProvesToken(tcpPort(t, listener.Addr()), "s3cret", 3*time.Second)

	if proved {
		t.Error("a listener that answered with 1 MiB proved the token")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("read its answer for %s, want it cut off after a few KiB", elapsed)
	}
}

// rawDeviceServer serves as DeviceServer started with token on a TCP port:
// it proves the token on each connection, answers the first call it gets with a
// body cut short and later calls in full. It returns its port and how many calls
// it got.
func rawDeviceServer(t *testing.T, token string) (int, func() int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var mu sync.Mutex
	calls := 0
	answer := func(conn net.Conn, body string) {
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				reader := bufio.NewReader(conn)
				for {
					req, err := http.ReadRequest(reader)
					if err != nil {
						return
					}
					_, _ = io.ReadAll(req.Body)
					if challenge := req.Header.Get("X-Mobilecli-Challenge"); challenge != "" && req.Header.Get("X-Mobilecli-Token") == "" {
						answer(conn, fmt.Sprintf(`{"jsonrpc":"2.0","id":null,"result":{"proof":%q}}`, proofFor(token, challenge)))
						continue
					}
					mu.Lock()
					calls++
					first := calls == 1
					mu.Unlock()
					if first {
						_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n{\"jsonrpc\""))
						return
					}
					answer(conn, `{"jsonrpc":"2.0","id":"1","result":{}}`)
					return
				}
			}()
		}
	}()
	return tcpPort(t, listener.Addr()), func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

func Test_serverRequest_doesNotResendACallWhoseAnswerWasCutShort(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	port, calls := rawDeviceServer(t, "s3cret")
	// a call sent again would find the server through its forward
	fakeAdbWithForward(t, "emulator-5554", port, "tcp:27100")
	device := &AndroidDevice{id: "emulator-5554", serverPort: port, serverToken: "s3cret"}

	_, err := device.serverRequest("device.io.text", textParams{Text: "hunter2"})

	if err == nil {
		t.Error("a call whose answer was cut short reported success")
	}
	if got := calls(); got != 1 {
		t.Errorf("the server got the call %d times, want once", got)
	}
}

func Test_startDeviceServer_keepsItsServerBehindASlowForward(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	port := deviceServerStubAnsweringAfter(t, "s3cret", 400*time.Millisecond)
	calls := fakeAdbWithForward(t, "emulator-5554", port, "tcp:27100")
	device := &AndroidDevice{id: "emulator-5554", serverToken: "s3cret"}

	gotPort, gotToken, err := device.startDeviceServer()

	if err != nil || gotPort != port || gotToken != "s3cret" {
		t.Fatalf("got port %d, token %q, %v; want the server on port %d kept", gotPort, gotToken, err, port)
	}
	if log, _ := os.ReadFile(calls); strings.Contains(string(log), "shell") {
		t.Errorf("the running server was restarted:\n%s", log)
	}
}

func Test_waitForDeviceServer_givesUpAtItsDeadline(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	// it answers, but only after the deadline
	port := deviceServerStubAnsweringAfter(t, "s3cret", time.Second)

	start := time.Now()
	err := waitForDeviceServer(port, "s3cret", 300*time.Millisecond)
	elapsed := time.Since(start)

	if err == nil {
		t.Error("a server that answered after the deadline was taken")
	}
	if elapsed > 800*time.Millisecond {
		t.Errorf("waited %s past a 300ms deadline", elapsed)
	}
}

func Test_waitForDeviceServer_sendsNoTokenToAListenerThatCannotProveIt(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	port, tokensSeen := squatterStub(t)

	if err := waitForDeviceServer(port, "s3cret", 300*time.Millisecond); err == nil {
		t.Error("a listener that knows only the public dex hash was taken for the device server")
	}
	if seen := tokensSeen(); len(seen) != 0 {
		t.Errorf("the token went to that listener: %q", seen)
	}
}

func Test_startDeviceServer_takesNoForwardItHasNoTokenFor(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	port, _ := squatterStub(t)
	fakeAdbWithForward(t, "emulator-5554", port, "tcp:27100")
	// a daemon that did not start the server knows no token for it
	device := &AndroidDevice{id: "emulator-5554"}

	if gotPort, _, _ := device.startDeviceServer(); gotPort == port {
		t.Error("a forward to a listener that knows only the public dex hash was taken")
	}
}

func Test_deviceServerProof_isTheHMACSHA256OfTheChallengeKeyedByTheToken(t *testing.T) {
	// computed with Python's hmac module; DeviceServer answers the same
	const want = "ac02fa7014f8161980d54650dc3313c6bd70fe641205991e2519e1dc6609190a"

	if got := deviceServerProof("s3cret", "0123456789abcdef0123456789abcdef"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func Test_waitForDeviceServer_refusesAServerWithAnotherToken(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	if err := waitForDeviceServer(deviceServerStub(t, "s3cret"), "other", 300*time.Millisecond); err == nil {
		t.Error("a server started with another token was taken")
	}
}

func Test_waitForDeviceServer_refusesAnotherHTTPServiceOnThePort(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")
	// a TCP port on the device may belong to something else that answers HTTP
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)

	if err := waitForDeviceServer(tcpPort(t, other.Listener.Addr()), "s3cret", 300*time.Millisecond); err == nil {
		t.Error("another HTTP service was taken for the device server")
	}
}
