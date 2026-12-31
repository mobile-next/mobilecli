package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseHdcTargetsOutput(t *testing.T) {
	assert.Empty(t, parseHdcTargetsOutput("[Empty]\n"))
	assert.Empty(t, parseHdcTargetsOutput("  \n\n"))
	assert.Equal(t, []string{"HMDEVICE000001", "127.0.0.1:5555"}, parseHdcTargetsOutput("HMDEVICE000001\n127.0.0.1:5555\n"))
}

func TestParseHarmonyVersion(t *testing.T) {
	assert.Equal(t, "6.0.0.100", parseHarmonyVersion("DEV-AL00 6.0.0.100(SP1C00E100R1P1)", "OpenHarmony-6.0.2.100"))
	assert.Equal(t, "6.0.2.100", parseHarmonyVersion("", "OpenHarmony-6.0.2.100"))
	assert.Equal(t, harmonyVersionUnknown, parseHarmonyVersion("", ""))
}

func TestDetectHarmonyDeviceType(t *testing.T) {
	assert.Equal(t, DeviceTypeReal, detectHarmonyDeviceType("HMDEVICE000001", "DEV-AL00", "HarmonyOS Phone"))
	assert.Equal(t, DeviceTypeEmulator, detectHarmonyDeviceType("127.0.0.1:5555", "emulator", "HarmonyOS Emulator"))
	assert.Equal(t, DeviceTypeEmulator, detectHarmonyDeviceType("localhost:5555", "DEV-AL00", "Phone"))
}

func TestParseHarmonyDMSOutput(t *testing.T) {
	sample := `
[SCREEN PROPERTY]
Rotation:                     0
Density:                      3.25
ScreenRotation:               0
---------------- Display ID: 0 ----------------
[DISPLAY INFO]
Width:                        1216
Height:                       2688
`
	m, ok := parseHarmonyDMSOutput(sample)
	require.True(t, ok)
	assert.Equal(t, 1216, m.width)
	assert.Equal(t, 2688, m.height)
	assert.Equal(t, 3, m.scale)
	assert.True(t, m.hasRotation)
	assert.Equal(t, 0, m.rotation)
}

func TestParseHarmonyRenderScreenOutput(t *testing.T) {
	sample := `screen[0]: id=0, render resolution=1216x2688, physical resolution=1216x2688`
	m, ok := parseHarmonyRenderScreenOutput(sample)
	require.True(t, ok)
	assert.Equal(t, 1216, m.width)
	assert.Equal(t, 2688, m.height)
}

func TestParseHarmonyBundleList(t *testing.T) {
	out := "ID: 100:\n\tcom.huawei.hmos.settings\n\tcom.huawei.hmos.browser\n\tcom.huawei.hmos.settings\n"
	apps := parseHarmonyBundleList(out)
	require.Len(t, apps, 2)
	assert.Equal(t, "com.huawei.hmos.settings", apps[0].PackageName)
	assert.Equal(t, "com.huawei.hmos.browser", apps[1].PackageName)
}

func TestExtractHarmonyLaunchTarget(t *testing.T) {
	raw := `com.huawei.hmos.settings:
{
	"versionName": "6.0.0.586",
	"versionCode": 600000586,
	"entryModuleName": "phone_settings",
	"hapModuleInfos": [
		{
			"name": "phone_settings",
			"moduleType": 1,
			"mainElementName": "com.huawei.hmos.settings.MainAbility"
		}
	]
}`
	dump, err := parseHarmonyBundleDump(raw)
	require.NoError(t, err)
	assert.Equal(t, "6.0.0.586", dump.VersionName)

	target, err := extractHarmonyLaunchTarget(dump)
	require.NoError(t, err)
	assert.Equal(t, "phone_settings", target.moduleName)
	assert.Equal(t, "com.huawei.hmos.settings.MainAbility", target.abilityName)

	// When mainElementName carries the bundle prefix but abilityInfos registers the short name
	// with a home launcher skill (e.g. Calculator), prefer the registered ability name.
	shortAbilityRaw := `com.example.calc:
{
	"name": "com.example.calc",
	"entryModuleName": "phone",
	"hapModuleInfos": [
		{
			"name": "phone",
			"moduleType": 1,
			"mainElementName": "com.example.calc.CalculatorAbility",
			"abilityInfos": [
				{
					"name": "CalculatorAbility",
					"visible": true,
					"skills": [{"actions": ["action.system.home"], "entities": ["entity.system.home"]}]
				}
			]
		}
	]
}`
	calcDump, err := parseHarmonyBundleDump(shortAbilityRaw)
	require.NoError(t, err)
	calcTarget, err := extractHarmonyLaunchTarget(calcDump)
	require.NoError(t, err)
	assert.Equal(t, "phone", calcTarget.moduleName)
	assert.Equal(t, "CalculatorAbility", calcTarget.abilityName)

	// Exact entry-ability names must win over shortened matches regardless of order.
	exactWinsMod := harmonyHapModuleInfo{
		Name:            "entry",
		ModuleType:      1,
		MainElementName: "com.example.app.EntryAbility",
		AbilityInfos: []harmonyAbilityInfo{
			{Name: "EntryAbility"},
			{Name: "com.example.app.EntryAbility"},
		},
	}
	assert.Equal(t, "com.example.app.EntryAbility", resolveModuleMainAbility("com.example.app", exactWinsMod))
}

func TestParseHarmonyForegroundFromMissionDump(t *testing.T) {
	dump := `User ID #100
  current mission lists:{
    Mission ID #65  mission name #[#com.huawei.hmos.settings:phone_settings:com.huawei.hmos.settings.MainAbility]
      AbilityRecord ID #106
        app name [com.huawei.hmos.settings]
        main name [com.huawei.hmos.settings.MainAbility]
        bundle name [com.huawei.hmos.settings]
        state #BACKGROUND
    Mission ID #55  mission name #[#com.huawei.hmos.browser:entry:MainAbility]
      AbilityRecord ID #270
        app name [com.huawei.hmos.browser]
        main name [MainAbility]
        bundle name [com.huawei.hmos.browser]
        state #FOREGROUNDING
 }`
	bundle, ability, ok := parseHarmonyForegroundFromMissionDump(dump)
	require.True(t, ok)
	assert.Equal(t, "com.huawei.hmos.browser", bundle)
	assert.Equal(t, "MainAbility", ability)
}

func TestParseHarmonyBoundsAndCollectElements(t *testing.T) {
	rect := parseHarmonyBounds("[52,323][248,437]")
	assert.Equal(t, 52, rect.X)
	assert.Equal(t, 323, rect.Y)
	assert.Equal(t, 196, rect.Width)
	assert.Equal(t, 114, rect.Height)

	layoutJSON := `{
		"attributes": {"bounds": "[0,0][1216,2688]"},
		"children": [
			{
				"attributes": {"type": "root", "bundleName": "com.huawei.hmos.settings", "abilityName": "com.huawei.hmos.settings.MainAbility", "bounds": "[0,107][1216,2688]", "visible": "true"},
				"children": [
					{
						"attributes": {"type": "Row", "id": "wifi_entry", "clickable": "true", "enabled": "true", "visible": "true", "bounds": "[65,1472][1151,1628]"},
						"children": [
							{"attributes": {"type": "Text", "text": "WLAN", "id": "wifi_entry.title", "enabled": "true", "visible": "true", "bounds": "[247,1520][454,1581]"}}
						]
					},
					{
						"attributes": {"type": "Text", "text": "Hidden", "visible": "false", "bounds": "[0,0][100,100]"}
					}
				]
			},
			{
				"attributes": {"type": "WindowScene", "bundleName": "com.ohos.sceneboard", "id": "session23", "bounds": "[0,0][1216,107]", "visible": "true"},
				"children": [
					{"attributes": {"type": "Text", "text": "15:09", "id": "ClockStatusView", "visible": "true", "bounds": "[59,20][186,98]"}}
				]
			}
		]
	}`

	var root harmonyLayoutNode
	require.NoError(t, json.Unmarshal([]byte(layoutJSON), &root))

	// Default dump excludes system status bar overlay and hidden nodes.
	elements := collectHarmonyElements(root.Children, DumpOptions{Full: false}, hasNonSystemWindow(&root))
	require.Len(t, elements, 1)
	assert.Equal(t, "Row", elements[0].Type)
	require.NotNil(t, elements[0].Identifier)
	assert.Equal(t, "wifi_entry", *elements[0].Identifier)
	require.NotNil(t, elements[0].Clickable)
	assert.True(t, *elements[0].Clickable)
	require.Len(t, elements[0].Children, 1)
	require.NotNil(t, elements[0].Children[0].Text)
	assert.Equal(t, "WLAN", *elements[0].Children[0].Text)

	// Full dump includes status bar.
	fullElements := collectHarmonyElements(root.Children, DumpOptions{Full: true}, hasNonSystemWindow(&root))
	require.Len(t, fullElements, 2)
	assert.Equal(t, "15:09", *fullElements[1].Text)
}

func TestParseHilogLine(t *testing.T) {
	line := "12-31 15:09:39.845 27446 27446 W C02C02/PARAM: Selinux check name failed"
	entry := parseHilogLine(line)
	require.NotNil(t, entry)
	assert.Equal(t, "12-31 15:09:39.845", entry.Timestamp)
	assert.Equal(t, 27446, entry.PID)
	assert.Equal(t, "Warning", entry.Level)
	assert.Equal(t, "C02C02", entry.Subsystem)
	assert.Equal(t, "PARAM", entry.Tag)
	assert.Equal(t, "Selinux check name failed", entry.Message)
}

func TestParseHarmonyCrashFilename(t *testing.T) {
	r := parseHarmonyCrashFilename("cppcrash-com.example.app-20010045-20261231150939")
	require.NotNil(t, r)
	assert.Equal(t, "com.example.app", r.ProcessName)
	assert.Equal(t, "2026-12-31 15:09:39", r.Timestamp)
	assert.Nil(t, parseHarmonyCrashFilename("random.log"))
}

func TestHarmonyDeviceInputCommands(t *testing.T) {
	var recorded [][]string
	dev := &HarmonyDevice{
		id:         "test-harmony",
		name:       "HarmonyOS Phone",
		version:    "6.0.0.100",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			recorded = append(recorded, args)
			return []byte("No Error\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	require.NoError(t, dev.Tap(100, 200))
	require.NoError(t, dev.LongPress(100, 200, 1500))
	require.NoError(t, dev.LongPress(100, 200, 0))
	assert.Error(t, dev.LongPress(100, 200, 500))
	assert.Error(t, dev.LongPress(100, 200, 3000))
	require.NoError(t, dev.Swipe(100, 500, 100, 100, 500))
	require.NoError(t, dev.PressButton("HOME"))
	require.NoError(t, dev.PressButton("BACK"))
	require.NoError(t, dev.SendKeys("hello\bworld"))
	require.NoError(t, dev.Fill("蓝牙"))

	// Double-tap via Gesture
	require.NoError(t, dev.Gesture([]devicekit.TapAction{
		{Type: "pointerMove", X: 50, Y: 60, Button: 0},
		{Type: "pointerDown", Button: 0},
		{Type: "pause", Duration: 50, Button: 0},
		{Type: "pointerUp", Button: 0},
		{Type: "pause", Duration: 200, Button: 1},
		{Type: "pointerMove", X: 50, Y: 60, Button: 1},
		{Type: "pointerDown", Button: 1},
		{Type: "pause", Duration: 50, Button: 1},
		{Type: "pointerUp", Button: 1},
	}))

	// Drag with native pickup hold (1500ms) via Gesture
	require.NoError(t, dev.Gesture([]devicekit.TapAction{
		{Type: "pointerMove", X: 10, Y: 20},
		{Type: "pointerDown"},
		{Type: "pause", Duration: 1500},
		{Type: "pointerMove", X: 300, Y: 400, Duration: 800},
		{Type: "pointerUp"},
	}))

	// Drag with unsupported custom hold (500ms or 3000ms) must be rejected
	assert.Error(t, dev.Gesture([]devicekit.TapAction{
		{Type: "pointerMove", X: 10, Y: 20},
		{Type: "pointerDown"},
		{Type: "pause", Duration: 500},
		{Type: "pointerMove", X: 300, Y: 400, Duration: 800},
		{Type: "pointerUp"},
	}))
	assert.Error(t, dev.Gesture([]devicekit.TapAction{
		{Type: "pointerMove", X: 10, Y: 20},
		{Type: "pointerDown"},
		{Type: "pause", Duration: 3000},
		{Type: "pointerMove", X: 300, Y: 400, Duration: 800},
		{Type: "pointerUp"},
	}))

	// Multi-segment gesture path must be rejected instead of collapsing to click
	assert.Error(t, dev.Gesture([]devicekit.TapAction{
		{Type: "pointerMove", X: 10, Y: 20},
		{Type: "pointerDown"},
		{Type: "pointerMove", X: 100, Y: 20, Duration: 100},
		{Type: "pointerMove", X: 100, Y: 100, Duration: 100},
		{Type: "pointerMove", X: 10, Y: 20, Duration: 100},
		{Type: "pointerUp"},
	}))

	require.Len(t, recorded, 10)
	assert.Contains(t, recorded[0][1], "uitest uiInput click 100 200;")
	assert.Contains(t, recorded[1][1], "uitest uiInput longClick 100 200;")
	assert.Contains(t, recorded[2][1], "uitest uiInput longClick 100 200;")
	assert.Contains(t, recorded[3][1], "uitest uiInput swipe 100 500 100 100 800;")
	assert.Contains(t, recorded[4][1], "uitest uiInput keyEvent Home;")
	assert.Contains(t, recorded[5][1], "uitest uiInput keyEvent Back;")
	assert.Contains(t, recorded[6][1], "uitest uiInput text hello && uitest uiInput keyEvent 2055 && uitest uiInput text world;")
	assert.Contains(t, recorded[7][1], "uitest uiInput keyEvent 2072 2017 && uitest uiInput keyEvent 2055 && uitest uiInput text '蓝牙';")
	assert.Contains(t, recorded[8][1], "uitest uiInput doubleClick 50 60;")
	assert.Contains(t, recorded[9][1], "uitest uiInput drag 10 20 300 400 598;")
}

func TestHarmonyUiInputFailsOnZeroExitNativeError(t *testing.T) {
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, _ ...string) ([]byte, error) {
			return []byte("Invalid display id.\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	err := dev.Tap(10, 20)
	require.Error(t, err)
	assert.ErrorContains(t, err, "Invalid display id.")
}

func TestHarmonyUiInputFailsWhenDeviceDisconnected(t *testing.T) {
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, _ ...string) ([]byte, error) {
			// hdc exits 0 on transport failures with no remote exit marker.
			return []byte("[Fail]Device not founded or connected.\n"), nil
		},
	}

	assert.Error(t, dev.Tap(10, 20))
	assert.Error(t, dev.Swipe(10, 20, 30, 40, 500))
	assert.Error(t, dev.PressButton("HOME"))
}

func TestHarmonyDeviceLaunchAppAndURL(t *testing.T) {
	var recorded [][]string
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			recorded = append(recorded, args)
			if len(args) >= 2 && strings.Contains(args[1], "bm dump -n") {
				return []byte(`com.example.app: {"entryModuleName":"entry","hapModuleInfos":[{"name":"entry","moduleType":1,"mainElementName":"EntryAbility"}]}`), nil
			}
			return []byte("start ability successfully.\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	require.NoError(t, dev.LaunchApp("com.example.app", LaunchOptions{Arguments: []string{"env=staging"}}))
	assert.Contains(t, recorded[1][1], "aa start -a EntryAbility -b com.example.app -m entry --ps env staging")

	require.NoError(t, dev.OpenURL("https://example.com/?a=1&b=2"))
	assert.Contains(t, recorded[2][1], "ohos.want.action.viewData")
	assert.Contains(t, recorded[2][1], "'https://example.com/?a=1&b=2'")

	assert.Error(t, dev.OpenURL("example.com"))
	assert.Error(t, dev.LaunchApp("com.example.app", LaunchOptions{Env: map[string]string{"A": "1"}}))
}

func TestHarmonyInstallInvalidatesAbilityCacheAndClearRunsSeparateCleanups(t *testing.T) {
	var cleanCmds []string
	abilityName := "OldAbility"
	installShouldFail := true

	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 1 && args[0] == "install" {
				if installShouldFail {
					return []byte("[Fail]install error\n"), nil
				}
				abilityName = "NewAbility"
				return []byte("install bundle successfully.\n"), nil
			}
			if len(args) >= 2 && strings.Contains(args[1], "bm dump -n") {
				return []byte(fmt.Sprintf(`com.example.app: {"entryModuleName":"entry","hapModuleInfos":[{"name":"entry","moduleType":1,"mainElementName":"%s"}]}`, abilityName)), nil
			}
			if len(args) >= 2 && strings.Contains(args[1], "bm clean") {
				cleanCmds = append(cleanCmds, args[1])
				return []byte("clean bundle data files successfully.\n__MOBILECLI_RC__:0\n"), nil
			}
			return []byte("ok\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	target, err := dev.resolveLaunchTarget("com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "OldAbility", target.abilityName)

	// Failed install must preserve cached target.
	assert.Error(t, dev.InstallApp("/tmp/app.hap"))
	target, err = dev.resolveLaunchTarget("com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "OldAbility", target.abilityName)

	// Successful install must invalidate cached targets so new ability is resolved.
	installShouldFail = false
	require.NoError(t, dev.InstallApp("/tmp/app.hap"))
	target, err = dev.resolveLaunchTarget("com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "NewAbility", target.abilityName)

	// ClearApp must issue separate `bm clean -d` and `bm clean -c` calls.
	require.NoError(t, dev.ClearApp("com.example.app"))
	require.Len(t, cleanCmds, 2)
	assert.Contains(t, cleanCmds[0], "bm clean -n com.example.app -d;")
	assert.Contains(t, cleanCmds[1], "bm clean -n com.example.app -c;")
}

func TestExtractForegroundFromLayoutSkipsInvisibleWindows(t *testing.T) {
	root := &harmonyLayoutNode{
		Children: []harmonyLayoutNode{
			{Attributes: harmonyLayoutAttributes{BundleName: "com.hidden.app", AbilityName: "HiddenAbility", Visible: "false"}},
			{Attributes: harmonyLayoutAttributes{BundleName: "com.visible.app", AbilityName: "MainAbility", Visible: "true"}},
		},
	}

	bundle, ability, ok := extractForegroundFromLayout(root)
	require.True(t, ok)
	assert.Equal(t, "com.visible.app", bundle)
	assert.Equal(t, "MainAbility", ability)
}

func TestHarmonyPidCacheExpiryAndContextCancellation(t *testing.T) {
	now := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	cache := &harmonyPidCache{
		names: make(map[int]harmonyPidCacheEntry),
		now:   func() time.Time { return now },
	}

	calls := 0
	procName := "/system/bin/app_old"
	dev := &HarmonyDevice{
		id: "test-harmony",
		hdcRunner: func(ctx context.Context, _ ...string) ([]byte, error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			calls++
			return []byte(procName + "\x00"), nil
		},
	}

	ctx := context.Background()
	assert.Equal(t, "app_old", cache.resolveProcessName(ctx, dev, 1234))
	assert.Equal(t, "app_old", cache.resolveProcessName(ctx, dev, 1234))
	assert.Equal(t, 1, calls)

	// After TTL expires, PID reuse refreshes the process name.
	procName = "/system/bin/app_new"
	now = now.Add(harmonyPidCacheTTL + time.Second)
	assert.Equal(t, "app_new", cache.resolveProcessName(ctx, dev, 1234))
	assert.Equal(t, 2, calls)

	// Cancelled context stops lookup without caching a poisoned empty result.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	assert.Equal(t, "", cache.resolveProcessName(cancelled, dev, 9999))
	assert.Equal(t, "app_new", cache.resolveProcessName(ctx, dev, 9999))
}

func TestFindHdcInSDK(t *testing.T) {
	tmp := t.TempDir()
	v9 := filepath.Join(tmp, "9.0.0", "toolchains")
	v23 := filepath.Join(tmp, "23.0.0", "toolchains")
	v26 := filepath.Join(tmp, "26.0.0", "toolchains")
	require.NoError(t, os.MkdirAll(v9, 0o755))
	require.NoError(t, os.MkdirAll(v23, 0o755))
	require.NoError(t, os.MkdirAll(v26, 0o755))

	tool := "hdc"
	if runtime.GOOS == goosWindows {
		tool = "hdc.exe"
	}
	for _, dir := range []string{v9, v23, v26} {
		bin := filepath.Join(dir, tool)
		require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755))
	}

	// Numeric comparison must pick 26.0.0 over 9.0.0 (lexicographic sort would fail this).
	found := findHdcInSDK(tmp)
	assert.Equal(t, filepath.Join(v26, tool), found)
	assert.Equal(t, "", findHdcInSDK(fmt.Sprintf("%s/nonexistent", tmp)))
}

func TestCompareSDKVersions(t *testing.T) {
	assert.Greater(t, compareSDKVersions("26.0.0", "9.0.0"), 0)
	assert.Greater(t, compareSDKVersions("6.1.0", "6.0.2"), 0)
	assert.Equal(t, 0, compareSDKVersions("26.0.0", "26.0.0"))
	assert.Less(t, compareSDKVersions("9.1", "23.0.0"), 0)
}

func TestParseCheckedShellOutput(t *testing.T) {
	out, code, err := parseCheckedShellOutput([]byte("hello world\n__MOBILECLI_RC__:0\n"))
	require.NoError(t, err)
	assert.Equal(t, 0, code)
	assert.Equal(t, "hello world", string(out))

	out, code, err = parseCheckedShellOutput([]byte("mkdir: Permission denied\r\n__MOBILECLI_RC__:1\r\n"))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	assert.Equal(t, "mkdir: Permission denied", string(out))

	_, _, err = parseCheckedShellOutput([]byte("[Fail]Device not founded or connected.\n"))
	assert.Error(t, err)

	_, _, err = parseCheckedShellOutput([]byte("bad\n__MOBILECLI_RC__:nan\n"))
	assert.Error(t, err)
}

func TestParseHarmonyDeviceParams(t *testing.T) {
	raw := strings.Join([]string{
		"DEV-AL00",
		"HarmonyOS Phone",
		"DEV-AL00 6.0.0.100(SP1C00E100R1P1)",
		"OpenHarmony-6.0.2.100",
	}, "\n"+harmonyParamSep+"\n")

	p := parseHarmonyDeviceParams(raw)
	assert.Equal(t, "DEV-AL00", p.model)
	assert.Equal(t, "HarmonyOS Phone", p.name)
	assert.Equal(t, "6.0.0.100", parseHarmonyVersion(p.softwareVersion, p.fullName))

	// Missing parameter message should be normalized to empty string.
	assert.Equal(t, "", cleanHarmonyParam(`Get parameter "foo" fail! errNum is:106!`))
}

func TestHarmonySendKeysNewlinesAndLeadingDash(t *testing.T) {
	var recorded [][]string
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			recorded = append(recorded, args)
			return []byte("No Error\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	require.NoError(t, dev.SendKeys("-5\r\nsecond line"))
	require.Len(t, recorded, 1)
	assert.Contains(t, recorded[0][1], "uitest uiInput text -5 && uitest uiInput keyEvent 2054 && uitest uiInput text 'second line';")
}

func TestHarmonyLaunchFailureInvalidatesOnlyAutoResolvedCache(t *testing.T) {
	abilityName := "StaleAbility"
	failAutoLaunch := true
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 2 && strings.Contains(args[1], "bm dump -n") {
				return []byte(fmt.Sprintf(`com.example.app: {"entryModuleName":"entry","hapModuleInfos":[{"name":"entry","moduleType":1,"mainElementName":"%s"}]}`, abilityName)), nil
			}
			if len(args) >= 2 && strings.Contains(args[1], "aa start -a ExplicitBadAbility") {
				return []byte("error: ability not found\n__MOBILECLI_RC__:1\n"), nil
			}
			if len(args) >= 2 && strings.Contains(args[1], "aa start -a StaleAbility") && failAutoLaunch {
				return []byte("error: ability not found\n__MOBILECLI_RC__:1\n"), nil
			}
			return []byte("start ability successfully.\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	// Prime cache with StaleAbility.
	target, err := dev.resolveLaunchTarget("com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "StaleAbility", target.abilityName)

	// Failed explicit-activity launch must NOT evict the auto-resolved cache.
	assert.Error(t, dev.LaunchApp("com.example.app", LaunchOptions{Activity: "ExplicitBadAbility"}))
	_, stillCached := dev.abilityCache.Load("com.example.app")
	assert.True(t, stillCached)

	// Failed auto-resolved launch must evict the stale cache so next launch resolves FreshAbility.
	abilityName = "FreshAbility"
	assert.Error(t, dev.LaunchApp("com.example.app", LaunchOptions{}))
	_, cachedAfterFail := dev.abilityCache.Load("com.example.app")
	assert.False(t, cachedAfterFail)

	failAutoLaunch = false
	require.NoError(t, dev.LaunchApp("com.example.app", LaunchOptions{}))
	resolved, err := dev.resolveLaunchTarget("com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "FreshAbility", resolved.abilityName)
}

func TestHarmonyFsRelativeSingleFileDashOperandsAndWrappedErrors(t *testing.T) {
	var shellCmds []string
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "shell" {
				shellCmds = append(shellCmds, args[1])
				switch {
				case strings.Contains(args[1], "ls -la -- report.txt/"):
					return []byte("ls: report.txt/: Not a directory\n__MOBILECLI_RC__:1\n"), nil
				case strings.Contains(args[1], "ls -la -- report.txt;"):
					return []byte("-rw-r--r-- 1 shell shell 42 2026-12-31 12:00 report.txt\n__MOBILECLI_RC__:0\n"), nil
				case strings.Contains(args[1], "ls -la -- /data/local/tmp/report.txt/"):
					return []byte("ls: /data/local/tmp/report.txt/: Not a directory\n__MOBILECLI_RC__:1\n"), nil
				case strings.Contains(args[1], "ls -la -- /data/local/tmp/report.txt;"):
					return []byte("-rw-r--r-- 1 shell shell 42 2026-12-31 12:00 /data/local/tmp/report.txt\n__MOBILECLI_RC__:0\n"), nil
				}
				return []byte("ok\n__MOBILECLI_RC__:0\n"), nil
			}
			return []byte("ok\n"), nil
		},
	}

	// Relative single-file listing must not duplicate the filename in Path.
	relEntries, err := dev.ListFiles("", "report.txt")
	require.NoError(t, err)
	require.Len(t, relEntries, 1)
	assert.Equal(t, "report.txt", relEntries[0].Name)
	assert.Equal(t, "report.txt", relEntries[0].Path)

	// Absolute single-file listing preserves full path and basename.
	absEntries, err := dev.ListFiles("", "/data/local/tmp/report.txt")
	require.NoError(t, err)
	require.Len(t, absEntries, 1)
	assert.Equal(t, "report.txt", absEntries[0].Name)
	assert.Equal(t, "/data/local/tmp/report.txt", absEntries[0].Path)

	// Dash-prefixed paths must be separated with `--`.
	require.NoError(t, dev.Mkdir("", "-leading-dash", true))
	require.NoError(t, dev.Rm("", "-leading-dash", true))
	joined := strings.Join(shellCmds, "\n")
	assert.Contains(t, joined, "mkdir -p -- -leading-dash;")
	assert.Contains(t, joined, "rm -rf -- -leading-dash;")

	// Underlying HDC execution errors must be preserved via %w, including PullFile before "not a regular file".
	boom := errors.New("hdc binary crashed")
	errDev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, _ ...string) ([]byte, error) {
			return nil, boom
		},
	}
	assert.ErrorIs(t, errDev.PushFile("/tmp/a", "/tmp/b"), boom)
	pullErr := errDev.PullFile("/tmp/b", "/tmp/a")
	assert.ErrorIs(t, pullErr, boom)
	assert.NotContains(t, pullErr.Error(), "not a regular file")
	assert.ErrorIs(t, errDev.Mkdir("", "/tmp/d", true), boom)
	assert.ErrorIs(t, errDev.Rm("", "/tmp/d", true), boom)
}

func TestHarmonyDumpLayoutSingleTripAndJpegScreenshotFastPath(t *testing.T) {
	var dumpCalls int
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "shell" && strings.Contains(args[1], "uitest dumpLayout") {
				dumpCalls++
				return []byte(`{"attributes":{"bounds":"[0,0][100,100]"},"children":[]}` + "\n__MOBILECLI_RC__:0\n"), nil
			}
			if len(args) >= 2 && args[0] == "shell" && strings.Contains(args[1], "snapshot_display") {
				return []byte("snapshot ok\n__MOBILECLI_RC__:0\n"), nil
			}
			if len(args) >= 4 && args[0] == "file" && args[1] == "recv" {
				img := image.NewRGBA(image.Rect(0, 0, 32, 16))
				img.Set(0, 0, color.RGBA{R: 255, A: 255})
				var buf bytes.Buffer
				if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
					return nil, err
				}
				if err := os.WriteFile(args[3], buf.Bytes(), 0o600); err != nil {
					return nil, err
				}
				return []byte("FileTransfer finish\n"), nil
			}
			return []byte("ok\n__MOBILECLI_RC__:0\n"), nil
		},
	}

	root, err := dev.dumpHarmonyLayout()
	require.NoError(t, err)
	assert.NotNil(t, root)
	assert.Equal(t, 1, dumpCalls, "dumpHarmonyLayout should complete in a single hdc round-trip")

	out, err := dev.TakeScreenshot(ScreenshotOptions{Format: "jpeg", Quality: 80, MaxSize: 16})
	require.NoError(t, err)
	assert.True(t, utils.IsJPEG(out))
}

func TestHarmonyUiInputBatchSplittingAndShortCircuit(t *testing.T) {
	ops := [][]string{
		{"keyEvent", "2017"},
		{"keyEvent", "2018"},
		{"keyEvent", "2019"},
		{"keyEvent", "2020"},
	}
	batches := buildHarmonyUiInputBatches(ops, 60)
	require.Len(t, batches, 2)
	assert.Equal(t, "uitest uiInput keyEvent 2017 && uitest uiInput keyEvent 2018", batches[0])
	assert.Equal(t, "uitest uiInput keyEvent 2019 && uitest uiInput keyEvent 2020", batches[1])

	// Verify runUiInputBatch splits large inputs into bounded batches and stops on first failure.
	largeOps := make([][]string, 250)
	for i := range largeOps {
		largeOps[i] = []string{"keyEvent", "2017"}
	}
	var calls int
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			calls++
			assert.LessOrEqual(t, len(args[1]), harmonyMaxBatchCmdBytes+128)
			if calls == 1 {
				return []byte("Error: failure\n__MOBILECLI_RC__:1\n"), nil
			}
			return []byte("No Error\n__MOBILECLI_RC__:0\n"), nil
		},
	}
	assert.Error(t, dev.runUiInputBatch(largeOps))
	assert.Equal(t, 1, calls, "must stop immediately after the first failing batch")
}

func TestHarmonyVersionCacheExpiresForExternalUpdates(t *testing.T) {
	now := time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC)
	version := "1.0.0"
	inspectCalls := 0

	dev := &HarmonyDevice{
		id:      "test-harmony",
		nowFunc: func() time.Time { return now },
		hdcRunner: func(_ context.Context, _ ...string) ([]byte, error) {
			inspectCalls++
			return []byte(fmt.Sprintf(`com.example.app: {"versionName":"%s"}`, version)), nil
		},
	}

	assert.Equal(t, "1.0.0", dev.resolveBundleVersion("com.example.app"))
	assert.Equal(t, "1.0.0", dev.resolveBundleVersion("com.example.app"))
	assert.Equal(t, 1, inspectCalls)

	// External update becomes visible once TTL expires.
	version = "2.0.0"
	now = now.Add(harmonyVersionCacheTTL + time.Second)
	assert.Equal(t, "2.0.0", dev.resolveBundleVersion("com.example.app"))
	assert.Equal(t, 2, inspectCalls)
}

func TestHarmonyFilesystemAndCrashRemoteErrors(t *testing.T) {
	dev := &HarmonyDevice{
		id:         "test-harmony",
		state:      StateOnline,
		deviceType: DeviceTypeReal,
		hdcRunner: func(_ context.Context, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "shell" {
				if strings.Contains(args[1], "no-such-path") {
					return []byte("ls: /no-such-path: No such file or directory\n__MOBILECLI_RC__:1\n"), nil
				}
				if strings.Contains(args[1], "forbidden.log") {
					return []byte("cat: Permission denied\n__MOBILECLI_RC__:1\n"), nil
				}
				if strings.Contains(args[1], "bm dump -n com.missing.app") {
					return []byte("error: failed to dump bundle info.\n"), nil
				}
				return []byte("ok\n__MOBILECLI_RC__:0\n"), nil
			}
			if len(args) >= 2 && args[0] == "file" && args[1] == "send" {
				return []byte("[Fail]Transfer failed\n"), nil
			}
			return []byte(""), nil
		},
	}

	_, err := dev.ListFiles("", "/no-such-path")
	assert.Error(t, err)

	assert.Error(t, dev.Mkdir("", "/no-such-path/sub", false))
	assert.Error(t, dev.Rm("", "/no-such-path", true))
	assert.Error(t, dev.PullFile("/no-such-path", "/tmp/out"))
	assert.Error(t, dev.PushFile("/tmp/local", "/data/local/tmp/x"))

	_, err = dev.GetCrashReport("forbidden.log")
	assert.Error(t, err)
	_, err = dev.GetCrashReport("../etc/passwd")
	assert.Error(t, err)

	_, err = dev.UninstallApp("com.missing.app")
	assert.ErrorContains(t, err, "not installed")
}
