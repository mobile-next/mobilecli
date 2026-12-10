package devices

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		if challenge := r.Header.Get("X-Mobilecli-Challenge"); challenge != "" && r.Header.Get("X-Mobilecli-Token") == "" {
			mac := hmac.New(sha256.New, []byte(token))
			_, _ = mac.Write([]byte(challenge))
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":null,"result":{"proof":%q}}`, hex.EncodeToString(mac.Sum(nil)))
			return
		}
		if r.Header.Get("X-Mobilecli-Token") != token {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32001,"message":"Unauthorized"}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"1","result":{"dexSha256":%q}}`, embeddedDexSHA256())
	}))
	t.Cleanup(server.Close)
	return tcpPort(t, server.Listener.Addr())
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
// serial forwarding port to target, and returns the file it logs each call to.
func fakeAdbWithForward(t *testing.T, serial string, port int, target string) string {
	t.Helper()
	if runtime.GOOS == goosWindows {
		t.Skip("the fake adb is a shell script")
	}
	sdk := t.TempDir()
	calls := filepath.Join(sdk, "calls")
	createFakeSdk(t, sdk, false)
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\ncase \"$*\" in *'forward --list'*) echo '%s tcp:%d %s' ;; esac\n",
		calls, serial, port, target)
	if err := os.WriteFile(adbIn(sdk), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_HOME", sdk)
	return calls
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
