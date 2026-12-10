package devices

import (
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

	target, launchArg := deviceServerForwardTarget()
	if target != "localabstract:mobilecli-server" || launchArg != "" {
		t.Errorf("got %q %q, want the localabstract socket and no argument", target, launchArg)
	}
}

func Test_deviceServerForwardTarget_usesTheTCPPortFromTheEnvironment(t *testing.T) {
	t.Setenv(deviceServerTCPPortEnv, "27100")

	target, launchArg := deviceServerForwardTarget()
	if target != "tcp:27100" || launchArg != " --tcp-port=27100" {
		t.Errorf("got %q %q, want tcp:27100 and --tcp-port=27100", target, launchArg)
	}
}

func Test_deviceServerForwardTarget_ignoresAValueThatIsNotATCPPort(t *testing.T) {
	for _, value := range []string{"soon", "-1", "0", "65536"} {
		t.Setenv(deviceServerTCPPortEnv, value)

		if target, launchArg := deviceServerForwardTarget(); target != "localabstract:mobilecli-server" || launchArg != "" {
			t.Errorf("%q: got %q %q, want the localabstract socket", value, target, launchArg)
		}
	}
}
