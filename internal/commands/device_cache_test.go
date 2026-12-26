package commands

import (
	"sync"
	"testing"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type movingDevice struct {
	devices.ControllableDevice
	changed  func() bool
	cleanups int
}

func (d *movingDevice) TransportChanged() bool { return d.changed() }
func (d *movingDevice) Cleanup() error {
	d.cleanups++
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
