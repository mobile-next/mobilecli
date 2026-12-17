package devices

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// On iOS 17+ only the process that set an override holds it. With none held there is
// nothing to clear, and clearing must not need the tunnel or the developer disk image:
// a test's cleanup would fail on a device that has neither.
func TestClearingAnUnsetLocationOnIOS17NeedsNoDevice(t *testing.T) {
	device := &IOSDevice{Udid: "00008030-000E6D892640802E", OSVersion: "26.5"}

	for range 50 {
		assert.NoError(t, device.ClearLocation())
	}
}
