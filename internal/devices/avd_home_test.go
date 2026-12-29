package devices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetAVDDetailsUsesAndroidAVDHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	add := func(dir, id string) {
		t.Helper()
		avd := filepath.Join(dir, id+".avd")
		require.NoError(t, os.MkdirAll(avd, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, id+".ini"), []byte("path="+avd+"\n"), 0o644))
		config := "AvdId=" + id + "\navd.ini.displayname=" + id + "\ntarget=android-30\n"
		require.NoError(t, os.WriteFile(filepath.Join(avd, "config.ini"), []byte(config), 0o644))
	}

	add(filepath.Join(home, ".android", "avd"), "Default")
	custom := filepath.Join(home, "custom avds")
	add(custom, "Custom")
	brackets := filepath.Join(home, "avds [1]")
	add(brackets, "Literal")
	add(filepath.Join(home, "avds 1"), "Neighbor")

	for _, tc := range []struct{ name, dir, want string }{
		{"unset", "", "Default"},
		{"populated", custom, "Custom"},
		{"empty", t.TempDir(), ""},
		{"missing", filepath.Join(home, "missing"), "Default"},
		{"file", filepath.Join(custom, "Custom.ini"), "Default"},
		{"literal path", brackets, "Literal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANDROID_AVD_HOME", tc.dir)
			got, err := getAVDDetails()
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.Equal(t, tc.want, got[tc.want].AvdId)
		})
	}
}
