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

const fakeAdbScript = `#!/bin/sh
dir=${0%/*}
case "$*" in
  devices) printf 'List of devices attached\nFAKE123\tdevice\n' ;;
  *"getprop ro.build.version.release" | *"shell getprop")
    echo "$*" >>"$dir/version-reads"
    read -r outcome <"$dir/version-read"
    case $outcome in
      fails) exit 255 ;;
      stalls) exec sleep 30 ;;
      fallback-stalls)
        case "$*" in *release) exit 255 ;; esac
        exec sleep 30 ;;
      starts-server) echo '* daemon started successfully' >&2 ;;
    esac
    echo 16 ;;
  *"getprop ro.product.model") echo Pixel ;;
  *"shell wm size"*) echo 'Physical size: 1080x2424' ;;
esac
`

// fakeAdb stands in for adb with one connected device, FAKE123.
type fakeAdb struct {
	t   *testing.T
	dir string
}

func useFakeAdb(t *testing.T, versionRead string) fakeAdb {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake adb is a shell script")
	}
	sdk := t.TempDir()
	adb := fakeAdb{t: t, dir: filepath.Join(sdk, "platform-tools")}
	require.NoError(t, os.Mkdir(adb.dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(adb.dir, "adb"), []byte(fakeAdbScript), 0o755))
	t.Setenv("ANDROID_HOME", sdk)
	adb.setVersionRead(versionRead)
	return adb
}

// setVersionRead makes reading the Android version give 16 ("works"), give 16
// after starting the adb server ("starts-server"), exit with an error
// ("fails"), not answer ("stalls"), or exit with an error and then not answer
// when all properties are read instead ("fallback-stalls").
func (a fakeAdb) setVersionRead(outcome string) {
	a.t.Helper()
	require.NoError(a.t, os.WriteFile(filepath.Join(a.dir, "version-read"), []byte(outcome+"\n"), 0o600))
}

func (a fakeAdb) versionReads() int {
	a.t.Helper()
	log, err := os.ReadFile(filepath.Join(a.dir, "version-reads"))
	require.NoError(a.t, err)
	return strings.Count(string(log), "\n")
}

func cacheConnectedAndroidDevice(t *testing.T) devices.ControllableDevice {
	t.Helper()
	connected, err := devices.GetAndroidDevices()
	require.NoError(t, err)
	require.Len(t, connected, 1)
	t.Cleanup(func() { EvictDevicesNotIn(nil) })
	return cacheDevice(connected[0])
}

func versionFromInfoCommand(t *testing.T) string {
	t.Helper()
	response := InfoCommand("FAKE123")
	require.Empty(t, response.Error)
	info, ok := response.Data.(DeviceInfoResponse)
	require.True(t, ok)
	return info.Device.Version
}

func TestInfoReportsTheAndroidVersionOnceItCanBeRead(t *testing.T) {
	adb := useFakeAdb(t, "fails")
	device := cacheConnectedAndroidDevice(t)
	require.Equal(t, "unknown", device.Version())

	adb.setVersionRead("works")
	assert.Equal(t, "16", versionFromInfoCommand(t))
	assert.Equal(t, "16", device.Version(), "the cached device must be updated, not replaced")

	adb.setVersionRead("fails")
	assert.Equal(t, "16", versionFromInfoCommand(t))
}

func TestInfoKeepsAdbServerMessagesOutOfTheAndroidVersion(t *testing.T) {
	adb := useFakeAdb(t, "fails")
	cacheConnectedAndroidDevice(t)

	adb.setVersionRead("starts-server")
	assert.Equal(t, "16", versionFromInfoCommand(t))
}

func TestInfoDoesNotReadAKnownAndroidVersionAgain(t *testing.T) {
	adb := useFakeAdb(t, "works")
	cacheConnectedAndroidDevice(t)
	reads := adb.versionReads()

	assert.Equal(t, "16", versionFromInfoCommand(t))
	assert.Equal(t, reads, adb.versionReads())
}

func TestInfoStillAnswersWhenTheAndroidVersionCannotBeRead(t *testing.T) {
	for _, outcome := range []string{"fails", "stalls", "fallback-stalls"} {
		t.Run(outcome, func(t *testing.T) {
			adb := useFakeAdb(t, "fails")
			cacheConnectedAndroidDevice(t)
			reads := adb.versionReads()
			adb.setVersionRead(outcome)

			start := time.Now()
			assert.Equal(t, "unknown", versionFromInfoCommand(t))
			assert.Less(t, time.Since(start), 3*time.Second, "all reads together get 1 s")
			assert.Greater(t, adb.versionReads(), reads)
		})
	}
}

func TestOnlyTheInfoCommandReadsAnUnknownAndroidVersionAgain(t *testing.T) {
	adb := useFakeAdb(t, "fails")
	device := cacheConnectedAndroidDevice(t)
	reads := adb.versionReads()

	_, err := device.Info()
	require.NoError(t, err)
	assert.Equal(t, reads, adb.versionReads(), "pinch and clipped screenshots call Info for the screen size only")
}

func TestConcurrentInfoCommandsCanUpdateTheAndroidVersion(t *testing.T) {
	adb := useFakeAdb(t, "fails")
	device := cacheConnectedAndroidDevice(t)
	adb.setVersionRead("works")

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { InfoCommand("FAKE123") })
		wg.Go(func() { assert.Contains(t, []string{"unknown", "16"}, device.Version()) })
	}
	wg.Wait()
	assert.Equal(t, "16", versionFromInfoCommand(t))
}
