package devices

import (
	"encoding/json"
	"testing"

	"github.com/danielpaulus/go-ios/ios/installationproxy"
)

// shapes as installation_proxy returns them for an installed app.
func TestIOSAppsListReportsTheExecutableName(t *testing.T) {
	cases := []struct {
		name string
		app  installationproxy.AppInfo
		want InstalledAppInfo
	}{
		{
			name: "Flutter app: executable is Runner, bundle name is the product name",
			app:  installationproxy.AppInfo{"CFBundleIdentifier": "com.example.shop", "CFBundleName": "Shop", "CFBundleExecutable": "Runner", "CFBundleShortVersionString": "2.1", "CFBundleVersion": "57"},
			want: InstalledAppInfo{PackageName: "com.example.shop", AppName: "Shop", Version: "2.1", VersionCode: "57", Executable: "Runner"},
		},
		{
			name: "localized bundle name, executable differs",
			app:  installationproxy.AppInfo{"CFBundleIdentifier": "com.example.talk", "CFBundleName": "토크", "CFBundleExecutable": "TalkApp"},
			want: InstalledAppInfo{PackageName: "com.example.talk", AppName: "토크", Executable: "TalkApp"},
		},
		{
			name: "no executable in the entry",
			app:  installationproxy.AppInfo{"CFBundleIdentifier": "com.example.noexec", "CFBundleName": "NoExec"},
			want: InstalledAppInfo{PackageName: "com.example.noexec", AppName: "NoExec"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := installedAppFromProxy(c.app); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestAppsListJSONCarriesExecutableOnlyWhenKnown(t *testing.T) {
	withExec, _ := json.Marshal(InstalledAppInfo{PackageName: "com.example.shop", AppName: "Shop", Executable: "Runner"})
	if string(withExec) != `{"packageName":"com.example.shop","appName":"Shop","executable":"Runner"}` {
		t.Errorf("unexpected JSON: %s", withExec)
	}
	android, _ := json.Marshal(InstalledAppInfo{PackageName: "com.example.app", AppName: "App"})
	if string(android) != `{"packageName":"com.example.app","appName":"App"}` {
		t.Errorf("an app without an executable must not gain the field: %s", android)
	}
}
