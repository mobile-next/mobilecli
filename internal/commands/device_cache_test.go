package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type movingDevice struct {
	devices.ControllableDevice
	changed  func() bool
	cleanup  func()
	cleanups int
}

func (d *movingDevice) TransportChanged() bool { return d.changed() }
func (d *movingDevice) Cleanup() error {
	d.cleanups++
	if d.cleanup != nil {
		d.cleanup()
	}
	return nil
}

func newMovingDevice(t *testing.T) *movingDevice {
	t.Helper()
	id := t.Name()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		delete(deviceCache, id)
		delete(nativeRecorders, id)
	})
	return &movingDevice{
		ControllableDevice: devices.NewRemoteDevice(devices.DeviceInfo{ID: id}, ""),
		changed:            func() bool { return true },
	}
}

func TestAutoSelectionRescansOnlyAfterTransportChange(t *testing.T) {
	first := newMovingDevice(t)
	scanned := devices.NewRemoteDevice(devices.DeviceInfo{ID: first.ID()}, "")
	fresh := devices.NewRemoteDevice(devices.DeviceInfo{ID: first.ID()}, "")
	rescans := 0
	find := func(id string) (devices.ControllableDevice, error) {
		assert.Equal(t, first.ID(), id)
		rescans++
		return cacheDevice(fresh), nil
	}
	got, err := autoSelectedDevice(first, find)
	require.NoError(t, err)
	assert.Same(t, first, got)
	assert.Zero(t, rescans)

	got, err = autoSelectedDevice(scanned, find)
	require.NoError(t, err)
	assert.Same(t, fresh, got)
	assert.Equal(t, 1, first.cleanups)
	got, err = autoSelectedDevice(scanned, find)
	require.NoError(t, err)
	assert.Same(t, fresh, got)
	assert.Equal(t, 1, rescans)
}

func TestRecordingPinsDeviceEvenDuringTransportCheck(t *testing.T) {
	d := newMovingDevice(t)
	cacheDevice(d)
	var release func()
	d.changed = func() bool {
		var err error
		release, err = reserveNativeRecorder(d.ID(), d)
		require.NoError(t, err)
		return true
	}
	got, err := FindDevice(d.ID())
	require.NoError(t, err)
	assert.Same(t, d, got)
	d.changed = func() bool { return true }
	EvictDevicesNotIn(nil)
	got, err = FindDevice(d.ID())
	require.NoError(t, err)
	assert.Same(t, d, got)
	assert.Zero(t, d.cleanups)

	release()
	got, invalidated := cachedDevice(d.ID())
	assert.Nil(t, got)
	assert.True(t, invalidated)
	assert.Equal(t, 1, d.cleanups)
	_, err = reserveNativeRecorder(d.ID(), d)
	assert.ErrorContains(t, err, "changed connection")
}

func TestReplacementWaitsForPreviousRunnerCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := newMovingDevice(t)
		started, finish := make(chan struct{}), make(chan struct{})
		old.cleanup = func() {
			close(started)
			<-finish
		}
		cacheDevice(old)
		go cachedDevice(old.ID())
		<-started

		next := devices.NewRemoteDevice(devices.DeviceInfo{ID: old.ID()}, "")
		cached := make(chan devices.ControllableDevice, 1)
		go func() { cached <- cacheDevice(next) }()
		synctest.Wait()
		assert.Empty(t, cached, "a replacement could reuse a runner that is shutting down")

		// Waiting for this phone must not block other devices.
		release, err := claimNativeRecorder("other")
		require.NoError(t, err)
		release()
		close(finish)
		require.Same(t, next, <-cached)
		release, err = reserveNativeRecorder(next.ID(), next)
		require.NoError(t, err)
		release()
	})
}

func TestFirstLookupAfterRecordingFallsBackToCoreDeviceWithoutUsbmuxd(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("CoreDevice discovery requires macOS")
	}
	// Isolate discovery from local devices and simulate an unavailable usbmuxd.
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("MOBILECLI_REMOTE_ONLY", "")
	t.Setenv("MOBILECLI_IOS_TRANSPORT", "")
	t.Setenv("USBMUXD_SOCKET_ADDRESS", filepath.Join(dir, "missing.sock"))
	const xcrun = `#!/bin/sh
printf '{"info":{"outcome":"success"},"result":{"devices":[%s]}}\n' "$FAKE_CORE_DEVICES"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "xcrun"), []byte(xcrun), 0o700))
	t.Setenv("FAKE_CORE_DEVICES", `{"hardwareProperties":{"udid":"phone","reality":"physical"},
		"connectionProperties":{"transportType":"localNetwork","tunnelState":"connected"}}`)
	for name, id := range map[string]string{"by ID": "phone", "auto-select": ""} {
		t.Run(name, func(t *testing.T) {
			usb := &devices.IOSDevice{Udid: "phone"}
			cacheDevice(usb)
			t.Cleanup(func() {
				mu.Lock()
				defer mu.Unlock()
				delete(deviceCache, usb.ID())
			})
			release, err := reserveNativeRecorder(usb.ID(), usb)
			require.NoError(t, err)
			got, err := FindDeviceOrAutoSelect(id)
			release()
			require.NoError(t, err)
			require.Same(t, usb, got)

			got, err = FindDeviceOrAutoSelect(id)
			require.NoError(t, err)
			phone, ok := got.(*devices.IOSDevice)
			require.True(t, ok)
			assert.Equal(t, usb.ID(), phone.ID())
			assert.Equal(t, devices.IOSTransportCoreDevice, phone.Transport())
		})
	}

	for name, devicesJSON := range map[string]string{
		"no devices":  "",
		"other UDID":  `{"hardwareProperties":{"udid":"other","reality":"physical"}}`,
		"unavailable": `{"hardwareProperties":{"udid":"phone","reality":"physical"},"connectionProperties":{"tunnelState":"unavailable"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FAKE_CORE_DEVICES", devicesJSON)
			usb := &devices.IOSDevice{Udid: "phone"}
			assert.False(t, usb.TransportChanged())
		})
	}
}

func TestEvictDevicesNotInDropsUnpluggedDevicesOnly(t *testing.T) {
	mu.Lock()
	deviceCache = map[string]devices.ControllableDevice{"kept": nil, "unplugged": nil}
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		deviceCache = map[string]devices.ControllableDevice{}
		mu.Unlock()
	})

	EvictDevicesNotIn([]string{"kept", "new"})

	mu.RLock()
	defer mu.RUnlock()
	_, kept := deviceCache["kept"]
	_, unplugged := deviceCache["unplugged"]
	assert.True(t, kept)
	assert.False(t, unplugged)
}

func TestShouldEvictAfterListingOnlyForUnfilteredSuccessfulScans(t *testing.T) {
	all := devices.DeviceListOptions{}
	assert.True(t, shouldEvictAfterListing(all, false))
	assert.False(t, shouldEvictAfterListing(all, true), "a failed remote fetch must not evict remote devices")
	assert.False(t, shouldEvictAfterListing(devices.DeviceListOptions{Platform: "ios"}, false))
	assert.False(t, shouldEvictAfterListing(devices.DeviceListOptions{DeviceType: "simulator"}, false))
}

func TestCacheDeviceGivesEveryConcurrentLookupTheSameInstance(t *testing.T) {
	t.Cleanup(func() {
		mu.Lock()
		deviceCache = map[string]devices.ControllableDevice{}
		mu.Unlock()
	})

	winners := cacheTheSameDeviceIDConcurrently(16)

	for _, winner := range winners {
		assert.Same(t, winners[0], winner, "each lookup must share one device, or its mutexes guard nothing")
	}
}

// cacheTheSameDeviceIDConcurrently mimics a burst of first requests for one
// device: each enumerates its own instance, then caches it at the same moment.
func cacheTheSameDeviceIDConcurrently(lookups int) []devices.ControllableDevice {
	winners := make([]devices.ControllableDevice, lookups)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range winners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ownInstance := devices.NewRemoteDevice(devices.DeviceInfo{ID: "same-device"}, "")
			<-start
			winners[i] = cacheDevice(ownInstance)
		}()
	}
	close(start)
	wg.Wait()
	return winners
}
