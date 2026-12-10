package devices

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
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

// deviceServerStub answers device.version like DeviceServer started with token
// does, and refuses any request without that token.
func deviceServerStub(t *testing.T, token string) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Mobilecli-Token") != token {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32001,"message":"Unauthorized"}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"1","result":{"dexSha256":%q}}`, embeddedDexSHA256())
	}))
	t.Cleanup(server.Close)
	return tcpPort(t, server.Listener.Addr())
}

func Test_waitForDeviceServer_takesTheServerItStarted(t *testing.T) {
	if err := waitForDeviceServer(deviceServerStub(t, "s3cret"), "s3cret", time.Second); err != nil {
		t.Errorf("got %v, want the server taken", err)
	}
}

func Test_waitForDeviceServer_refusesAServerWithAnotherToken(t *testing.T) {
	if err := waitForDeviceServer(deviceServerStub(t, "s3cret"), "other", 300*time.Millisecond); err == nil {
		t.Error("a server started with another token was taken")
	}
}

func Test_waitForDeviceServer_refusesAnotherHTTPServiceOnThePort(t *testing.T) {
	// a TCP port on the device may belong to something else that answers HTTP
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)

	if err := waitForDeviceServer(tcpPort(t, other.Listener.Addr()), "s3cret", 300*time.Millisecond); err == nil {
		t.Error("another HTTP service was taken for the device server")
	}
}
