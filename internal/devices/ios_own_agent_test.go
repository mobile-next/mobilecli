package devices

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
)

// TestIOSDeviceWithoutOwnForwarderFailsSafe checks that before StartAgent sets
// up this device's own forwarder there is no usable agent client: calls fail
// instead of reaching another device's agent on localhost:8100.
func TestIOSDeviceWithoutOwnForwarderFailsSafe(t *testing.T) {
	d := &IOSDevice{Udid: "test-device"}
	if c := d.ownAgentClient(); c != nil {
		t.Fatalf("ownAgentClient = %v, want nil", c)
	}
	if err := d.Tap(1, 2); err == nil {
		t.Fatal("Tap succeeded without own agent forwarder")
	}
	if _, err := d.TakeScreenshot(ScreenshotOptions{}); err == nil {
		t.Fatal("TakeScreenshot succeeded without own agent forwarder")
	}
	if err := d.StartScreenCapture(ScreenCaptureConfig{Format: FormatMJPEG}); err == nil {
		t.Fatal("StartScreenCapture succeeded without own agent forwarder")
	}
}

// TestIOSDeviceDoesNotTrustClientWithoutOwnForwarder checks that a client left
// on the device without a forwarder of its own (for example the old hardcoded
// localhost:8100 client) is never trusted: its answers can come from a
// different device's agent.
func TestIOSDeviceDoesNotTrustClientWithoutOwnForwarder(t *testing.T) {
	d := &IOSDevice{Udid: "test-device"}
	d.deviceKitClient = devicekit.NewDeviceKitClient("http://localhost:8100")

	if c := d.ownAgentClient(); c != nil {
		t.Fatalf("ownAgentClient = %v, want nil without this device's forwarder", c)
	}
}

// TestStartAgentDoesNotReuseAnotherDevicesHealthyClient reproduces the exact
// path from #507: a healthy agent from another device answers GetStatus, but
// the selected device has no forwarder of its own. StartAgent must not accept
// that answer (or even query it) and must fail while setting up the selected
// device's forwarder.
func TestStartAgentDoesNotReuseAnotherDevicesHealthyClient(t *testing.T) {
	var requests atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer foreign.Close()

	client := devicekit.NewDeviceKitClient(foreign.URL)
	if _, err := client.GetStatus(); err != nil {
		t.Fatalf("foreign test agent should be healthy: %v", err)
	}
	requests.Store(0)

	selected := &IOSDevice{
		Udid:            "missing-device-for-agent-isolation-test",
		OSVersion:       "16.0",
		deviceKitClient: client,
	}
	err := selected.StartAgent(StartAgentConfig{})
	if err == nil {
		t.Fatal("accepted another device's healthy agent without establishing the selected device's connection")
	}
	if !strings.Contains(err.Error(), "forward") {
		t.Fatalf("expected selected-device forwarding failure, got %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("queried the unbound foreign client %d times", got)
	}
}
