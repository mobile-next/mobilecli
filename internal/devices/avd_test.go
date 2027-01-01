package devices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeAVD writes an AVD as the emulator keeps it: <name>.ini, pointing at <name>.avd,
// whose config.ini holds the given keys
func writeAVD(t *testing.T, avdDir, name string, config string) {
	t.Helper()
	avdPath := filepath.Join(avdDir, name+".avd")
	require.NoError(t, os.MkdirAll(avdPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(avdDir, name+".ini"), []byte("avd.ini.encoding=UTF-8\npath="+avdPath+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(avdPath, "config.ini"), []byte(config), 0o644))
}

// the keys of a config.ini that Android Studio wrote
const androidStudioConfig = "AvdId=Pixel_8_Pro_Android_15_API_35\n" +
	"avd.ini.displayname=Pixel 8 Pro Android 15 API 35\n" +
	"target=android-35\n"

// the keys of a config.ini that 'avdmanager create avd' wrote: no AvdId and no
// avd.ini.displayname, and placeholders in avd.id and avd.name
const avdmanagerConfig = "avd.id=<build>\n" +
	"avd.name=<build>\n" +
	"hw.device.name=pixel_4\n" +
	"target=android-30\n"

func TestReadAVDDetails(t *testing.T) {
	avdDir := t.TempDir()
	writeAVD(t, avdDir, "Pixel_8_Pro_Android_15_API_35", androidStudioConfig)
	writeAVD(t, avdDir, "Android_11_API_30", avdmanagerConfig)

	details, err := readAVDDetails(avdDir)
	require.NoError(t, err)

	assert.Equal(t, map[string]AVDInfo{
		"Pixel_8_Pro_Android_15_API_35": {
			Name:     "Pixel 8 Pro Android 15 API 35",
			Device:   "Pixel 8 Pro Android 15 API 35",
			APILevel: "35",
			AvdId:    "Pixel_8_Pro_Android_15_API_35",
		},
		"Android_11_API_30": {
			APILevel: "30",
			AvdId:    "Android_11_API_30",
		},
	}, details)
}

func TestReadAVDDetailsSkipsBrokenAVDs(t *testing.T) {
	avdDir := t.TempDir()
	// an .ini file without a path
	require.NoError(t, os.WriteFile(filepath.Join(avdDir, "No_Path.ini"), []byte("avd.ini.encoding=UTF-8\n"), 0o644))
	// an .ini file whose .avd folder has no config.ini
	require.NoError(t, os.WriteFile(filepath.Join(avdDir, "No_Config.ini"), []byte("path="+filepath.Join(avdDir, "No_Config.avd")+"\n"), 0o644))

	details, err := readAVDDetails(avdDir)
	require.NoError(t, err)
	assert.Empty(t, details)
}

func TestReadAVDDetailsWithoutAVDFolder(t *testing.T) {
	details, err := readAVDDetails(filepath.Join(t.TempDir(), "missing"))
	require.NoError(t, err)
	assert.Empty(t, details)
}

func TestOfflineAVDs(t *testing.T) {
	avdDir := t.TempDir()
	writeAVD(t, avdDir, "Pixel_8_Pro_Android_15_API_35", androidStudioConfig)
	writeAVD(t, avdDir, "Android_11_API_30", avdmanagerConfig)
	details, err := readAVDDetails(avdDir)
	require.NoError(t, err)

	offline := func(online map[string]bool) map[string]*AndroidDevice {
		devices := map[string]*AndroidDevice{}
		for _, device := range offlineAVDs(details, online) {
			androidDevice := device.(*AndroidDevice)
			devices[androidDevice.id] = androidDevice
		}
		return devices
	}

	t.Run("an AVD of avdmanager is listed, named after the AVD name", func(t *testing.T) {
		devices := offline(map[string]bool{})
		require.Contains(t, devices, "Android_11_API_30")
		device := devices["Android_11_API_30"]
		assert.Equal(t, "Android 11 API 30", device.name)
		assert.Equal(t, "11.0", device.version)
		assert.Equal(t, StateOffline, device.state)
	})

	t.Run("an AVD of Android Studio is named after its display name", func(t *testing.T) {
		devices := offline(map[string]bool{})
		require.Contains(t, devices, "Pixel_8_Pro_Android_15_API_35")
		assert.Equal(t, "Pixel 8 Pro Android 15 API 35", devices["Pixel_8_Pro_Android_15_API_35"].name)
	})

	t.Run("a running AVD of avdmanager is not listed as offline too", func(t *testing.T) {
		devices := offline(map[string]bool{"Android_11_API_30": true})
		assert.NotContains(t, devices, "Android_11_API_30")
		assert.Contains(t, devices, "Pixel_8_Pro_Android_15_API_35")
	})

	t.Run("a running AVD of Android Studio is not listed as offline too", func(t *testing.T) {
		devices := offline(map[string]bool{"Pixel_8_Pro_Android_15_API_35": true})
		assert.NotContains(t, devices, "Pixel_8_Pro_Android_15_API_35")
	})
}
