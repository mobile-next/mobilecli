package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const deviceNameAdbScript = `#!/bin/sh
dir=${0%/*}
case "$*" in
  devices) printf 'List of devices attached\n%s\tdevice\n' "$(cat "$dir/serial")" ;;
  *"settings get global device_name")
    outcome=$(cat "$dir/name-read")
    echo "$*" >>"$dir/name-reads"
    case $outcome in held-*) until [ -e "$dir/$outcome" ]; do sleep 0.01; done ;; esac
    case ${outcome#held-} in
      works) echo 'Lab phone 7' ;;
      starts-server) echo '* daemon started successfully' >&2; echo 'Lab phone 7' ;;
      unset) echo null ;;
      blank) echo ;;
      fails) echo 'cmd: Failure calling service settings' >&2; exit 224 ;;
      stalls) exec sleep 30 ;;
    esac ;;
  *"getprop ro.boot.qemu.avd_name") cat "$dir/avd-name" ;;
  *"getprop ro.product.model") cat "$dir/model" ;;
  *"getprop ro.build.version.release") echo 16 ;;
  *"shell wm size"*) echo 'Physical size: 1080x2424' ;;
esac
`

// deviceNameAdb stands in for adb with one connected device; the files in dir say what it answers.
type deviceNameAdb struct {
	t   *testing.T
	dir string
}

func useDeviceNameAdb(t *testing.T, serial, nameRead string) deviceNameAdb {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	sdk := t.TempDir()
	adb := deviceNameAdb{t: t, dir: filepath.Join(sdk, "platform-tools")}
	require.NoError(t, os.Mkdir(adb.dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(adb.dir, "adb"), []byte(deviceNameAdbScript), 0o755))
	adb.set("serial", serial)
	adb.set("avd-name", "")
	adb.set("model", "Pixel")
	adb.set("name-read", nameRead)
	adb.set("name-reads", "")
	t.Setenv("ANDROID_HOME", sdk)
	return adb
}

func (a deviceNameAdb) set(file, content string) {
	a.t.Helper()
	require.NoError(a.t, os.WriteFile(filepath.Join(a.dir, file), []byte(content), 0o600))
}

func (a deviceNameAdb) nameReads() int {
	a.t.Helper()
	log, err := os.ReadFile(filepath.Join(a.dir, "name-reads"))
	require.NoError(a.t, err)
	return strings.Count(string(log), "\n")
}

func (a deviceNameAdb) cacheDevice() devices.ControllableDevice {
	a.t.Helper()
	connected, err := devices.GetAndroidDevices()
	require.NoError(a.t, err)
	require.Len(a.t, connected, 1)
	a.t.Cleanup(func() { EvictDevicesNotIn(nil) })
	return cacheDevice(connected[0])
}

func deviceNameFromInfoCommand(t *testing.T, device devices.ControllableDevice) string {
	t.Helper()
	response := InfoCommand(device.ID())
	require.Empty(t, response.Error)
	info, ok := response.Data.(DeviceInfoResponse)
	require.True(t, ok)
	return info.Device.Name
}

func TestInfoReportsTheAndroidDeviceNameOnceItCanBeRead(t *testing.T) {
	cases := []struct{ name, serial, nameRead, want string }{
		{"name set", "FAKE123", "works", "Lab phone 7"},
		{"adb server starting", "FAKE123", "starts-server", "Lab phone 7"},
		{"name not set", "FAKE123", "unset", "Pixel"},
		{"emulator without an AVD name", "emulator-5600", "works", "Lab phone 7"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adb := useDeviceNameAdb(t, tc.serial, "fails")
			device := adb.cacheDevice()
			require.Equal(t, "Pixel", device.Name())

			adb.set("name-read", tc.nameRead)
			assert.Equal(t, tc.want, deviceNameFromInfoCommand(t, device))
			assert.Equal(t, tc.want, deviceNameFromInfoCommand(t, device))
			assert.Equal(t, tc.want, device.Name(), "the cached device must be updated, not replaced")
			assert.Equal(t, 2, adb.nameReads(), "one read by the listing, one by the first device info")
		})
	}
}

func TestInfoDoesNotReadAnAnsweredAndroidDeviceNameAgain(t *testing.T) {
	for nameRead, name := range map[string]string{"works": "Lab phone 7", "unset": "Pixel", "blank": "Pixel"} {
		t.Run(nameRead, func(t *testing.T) {
			adb := useDeviceNameAdb(t, "FAKE123", nameRead)
			device := adb.cacheDevice()

			assert.Equal(t, name, deviceNameFromInfoCommand(t, device))
			assert.Equal(t, 1, adb.nameReads(), "only the listing reads the name")
		})
	}
}

func TestInfoStillAnswersWhenTheAndroidDeviceNameCannotBeRead(t *testing.T) {
	for _, nameRead := range []string{"fails", "stalls"} {
		t.Run(nameRead, func(t *testing.T) {
			adb := useDeviceNameAdb(t, "FAKE123", "fails")
			device := adb.cacheDevice()
			adb.set("name-read", nameRead)

			start := time.Now()
			assert.Equal(t, "Pixel", deviceNameFromInfoCommand(t, device))
			assert.Less(t, time.Since(start), 3*time.Second, "the read gets 1 s")
			assert.Equal(t, 2, adb.nameReads())
		})
	}
}

func TestOnlyTheInfoCommandReadsAnUnreadAndroidDeviceNameAgain(t *testing.T) {
	adb := useDeviceNameAdb(t, "FAKE123", "fails")
	device := adb.cacheDevice()

	_, err := device.Info()
	require.NoError(t, err)
	assert.Equal(t, 1, adb.nameReads(), "pinch and clipped screenshots call Info for the screen size only")
}

func TestAndroidDeviceWithoutNameAndModelIsCalledByItsID(t *testing.T) {
	for _, nameRead := range []string{"unset", "fails"} {
		t.Run(nameRead, func(t *testing.T) {
			adb := useDeviceNameAdb(t, "FAKE123", nameRead)
			adb.set("model", "")

			assert.Equal(t, "FAKE123", deviceNameFromInfoCommand(t, adb.cacheDevice()))
		})
	}
}

func TestAdbServerMessagesStayOutOfTheAndroidDeviceName(t *testing.T) {
	adb := useDeviceNameAdb(t, "FAKE123", "starts-server")
	assert.Equal(t, "Lab phone 7", adb.cacheDevice().Name())
}

func TestEmulatorIsCalledByItsAVDNameWithoutReadingTheDeviceName(t *testing.T) {
	adb := useDeviceNameAdb(t, "emulator-5600", "works")
	adb.set("avd-name", "Fake_AVD")

	assert.Equal(t, "Fake AVD", deviceNameFromInfoCommand(t, adb.cacheDevice()))
	assert.Zero(t, adb.nameReads())
}

func TestConcurrentInfoCommandsCanUpdateTheAndroidDeviceName(t *testing.T) {
	adb := useDeviceNameAdb(t, "FAKE123", "fails")
	device := adb.cacheDevice()
	adb.set("name-read", "works")

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { InfoCommand("FAKE123") })
		wg.Go(func() { assert.Contains(t, []string{"Pixel", "Lab phone 7"}, device.Name()) })
	}
	wg.Wait()
	assert.Equal(t, "Lab phone 7", device.Name())
}

func TestAReadThatFoundNoNameDoesNotReplaceTheAndroidDeviceName(t *testing.T) {
	cases := []struct {
		name string
		ends []string
	}{
		{"first read ends first", []string{"held-unset", "held-works"}},
		{"first read ends last", []string{"held-works", "held-unset"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adb := useDeviceNameAdb(t, "FAKE123", "fails")
			device := adb.cacheDevice()

			ended := map[string]chan struct{}{}
			for i, nameRead := range []string{"held-unset", "held-works"} {
				adb.set("name-read", nameRead)
				done := make(chan struct{})
				ended[nameRead] = done
				go func() {
					defer close(done)
					InfoCommand("FAKE123")
				}()
				require.Eventually(t, func() bool { return adb.nameReads() == i+2 }, 5*time.Second, 10*time.Millisecond)
			}

			for _, nameRead := range tc.ends {
				adb.set(nameRead, "")
				<-ended[nameRead]
			}
			assert.Equal(t, "Lab phone 7", device.Name())
		})
	}
}

func TestAHangingReadNeitherBlocksNorErasesTheAndroidDeviceName(t *testing.T) {
	adb := useDeviceNameAdb(t, "FAKE123", "fails")
	device := adb.cacheDevice()

	var wg sync.WaitGroup
	adb.set("name-read", "stalls")
	wg.Go(func() { InfoCommand("FAKE123") })
	require.Eventually(t, func() bool { return adb.nameReads() == 2 }, 5*time.Second, 10*time.Millisecond)

	start := time.Now()
	device.Name()
	assert.Less(t, time.Since(start), 500*time.Millisecond, "a hanging read must not hold the lock")

	adb.set("name-read", "works")
	require.Equal(t, "Lab phone 7", deviceNameFromInfoCommand(t, device))
	wg.Wait()
	assert.Equal(t, "Lab phone 7", device.Name())
}
