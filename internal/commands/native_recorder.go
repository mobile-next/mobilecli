package commands

import (
	"fmt"

	"github.com/mobile-next/mobilecli/internal/devices"
)

// Each entry reserves one recording. A non-nil device also pins the agent
// serving its MJPEG stream. mu protects both reservations and deviceCache.
var nativeRecorders = make(map[string]devices.ControllableDevice)

// claimNativeRecorder reserves deviceID's native recorder. The returned
// release must be called once the recording has ended.
func claimNativeRecorder(deviceID string) (func(), error) {
	return reserveNativeRecorder(deviceID, nil)
}

func reserveNativeRecorder(deviceID string, pin devices.ControllableDevice) (func(), error) {
	mu.Lock()
	defer mu.Unlock()

	if _, busy := nativeRecorders[deviceID]; busy {
		return nil, fmt.Errorf("a screen recording is already in progress on device %s, and this device supports one recording at a time", deviceID)
	}
	if pin != nil && deviceCache[deviceID] != pin {
		return nil, fmt.Errorf("device %s changed connection before recording could start", deviceID)
	}

	nativeRecorders[deviceID] = pin
	release := func() {
		mu.Lock()
		defer mu.Unlock()
		delete(nativeRecorders, deviceID)
	}
	return release, nil
}
