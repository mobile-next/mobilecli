package devices

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func Test_parseResolveActivityOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   string
	}{
		{
			name: "brief output with launcher",
			output: `priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false
com.android.settings/.Settings`,
			want: "com.android.settings/.Settings",
		},
		{
			name: "fully qualified activity class",
			output: `priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false
com.example.app/com.example.app.MainActivity`,
			want: "com.example.app/com.example.app.MainActivity",
		},
		{
			name: "activity with inner class",
			output: `priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false
com.example/.Outer$Inner`,
			want: "com.example/.Outer$Inner",
		},
		{
			name: "no launcher activity",
			output: `priority=0 preferredOrder=0 match=0x0 specificIndex=-1 isDefault=false
{}`,
			want: "",
		},
		{
			name:   "empty output",
			output: "",
			want:   "",
		},
		{
			name:   "no activity found message",
			output: "No activity found",
			want:   "",
		},
		{
			name: "extra whitespace around component",
			output: `priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false
   com.android.settings/.Settings   `,
			want: "com.android.settings/.Settings",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseResolveActivityOutput(tt.output)
			if got != tt.want {
				t.Fatalf("parseResolveActivityOutput() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveLauncherActivities(t *testing.T) {
	const pkg = "com.example"
	const chooser = "priority=0 preferredOrder=0 match=0x0 specificIndex=-1 isDefault=false\r\nandroid/com.android.internal.app.ResolverActivity\r\n"
	const query = "cmd package query-activities --components -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p com.example"
	tests := []struct {
		name, resolved, activities, want string
	}{
		{"keeps the preferred activity", "com.example/.Preferred", "", "com.example/.Preferred"},
		{"preserves package manager order", chooser, "com.example/.Home$Alias\r\ncom.example/.Second\r\n", "com.example/.Home$Alias com.example/.Second"},
		{"no activity after resolution", chooser, "No activities found", ""},
		{"rejects a different package", chooser, "com.example.other/.Main", ""},
		{"no launcher", "No activity found", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queried := false
			shell := func(args ...string) ([]byte, error) {
				switch strings.Join(args, " ") {
				case "cmd package resolve-activity --brief com.example":
					return []byte(tt.resolved), nil
				case query:
					queried = true
					return []byte(tt.activities), nil
				default:
					t.Fatalf("unexpected command: %q", args)
					return nil, nil
				}
			}
			got, err := resolveLauncherActivities(pkg, shell)
			if !slices.Equal(got, strings.Fields(tt.want)) || (err != nil) != (tt.want == "") {
				t.Fatalf("got %q, %v, want %q", got, err, tt.want)
			}
			if queried != (tt.activities != "") {
				t.Fatalf("queried activities: %v", queried)
			}
		})
	}
}

func TestStartAndroidActivity(t *testing.T) {
	const first = "com.example/.First"
	const second = "com.example/.Second"
	const denied = "java.lang.SecurityException: Permission Denial: starting Intent { cmp=com.example/.First } not exported from uid 10132"
	failed := errors.New("exit status 255")
	for _, tt := range []struct {
		name       string
		output     string
		err        error
		wantErr    bool
		wantStarts []string
	}{
		{"first launch succeeds", "Starting: Intent", nil, false, []string{first}},
		{"already running", "Warning: Activity not started, intent has been delivered to currently running top-most instance.", nil, false, []string{first}},
		{"activity disappeared", "Starting: Intent\r\nError type 3\r\nError: Activity class does not exist.\r\n", nil, true, []string{first}},
		{"private alias", denied, failed, false, []string{first, second}},
		{"timeout", "", errors.New("timeout"), true, []string{first}},
		{"different denial", "Permission Denial: starting Intent requires a permission", failed, true, []string{first}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var starts []string
			shell := func(args ...string) ([]byte, error) {
				starts = append(starts, args[len(args)-1])
				if len(starts) == 1 {
					return []byte(tt.output), tt.err
				}
				return nil, nil
			}
			err := startAndroidActivity("com.example", []string{first, second}, false, nil, shell)
			if (err != nil) != tt.wantErr || !slices.Equal(starts, tt.wantStarts) {
				t.Fatalf("started %v, err = %v", starts, err)
			}
		})
	}
}

func TestStartAndroidActivityAllPrivate(t *testing.T) {
	const denied = "Permission Denial: starting Intent not exported from uid 10132"
	var calls int
	shell := func(args ...string) ([]byte, error) {
		calls++
		// Some versions of am print the failure but return a zero status.
		return []byte(denied), nil
	}
	err := startAndroidActivity("com.example", []string{"com.example/.First", "com.example/.Second"}, false, nil, shell)
	if calls != 2 || err == nil || !strings.Contains(err.Error(), denied) {
		t.Fatalf("got %d calls and error %v, want the final denial", calls, err)
	}
}

func Test_buildLaunchComponent(t *testing.T) {
	tests := []struct {
		name     string
		bundleID string
		activity string
		want     string
		wantErr  bool
	}{
		{
			name:     "relative activity gets package prefix",
			bundleID: "com.example.app",
			activity: ".DebugActivity",
			want:     "com.example.app/.DebugActivity",
		},
		{
			name:     "fully qualified class gets package prefix",
			bundleID: "com.example.app",
			activity: "com.example.app.DebugActivity",
			want:     "com.example.app/com.example.app.DebugActivity",
		},
		{
			name:     "full component is used as-is",
			bundleID: "com.example.app",
			activity: "com.other/.DebugActivity",
			want:     "com.other/.DebugActivity",
		},
		{
			name:     "inner class is allowed",
			bundleID: "com.example.app",
			activity: ".Outer$Inner",
			want:     "com.example.app/.Outer$Inner",
		},
		{
			name:     "activity with space is rejected",
			bundleID: "com.example.app",
			activity: ".Debug Activity",
			wantErr:  true,
		},
		{
			name:     "activity with shell metacharacter is rejected",
			bundleID: "com.example.app",
			activity: ".Debug;rm",
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildLaunchComponent(tt.bundleID, tt.activity)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("buildLaunchComponent() expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildLaunchComponent() unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("buildLaunchComponent() = %q, want %q", got, tt.want)
			}
		})
	}
}

func Test_adbShellArgs_keepsEveryQueryParameterOfAURL(t *testing.T) {
	args := adbShellArgs("am", "start", "-d", "https://example.com/?first=1&second=2")

	// unquoted, the device's sh reads `&` as "run in the background" and the url
	// reaches `am` cut off at the first parameter
	want := []string{"shell", `am start -d 'https://example.com/?first=1&second=2'`}
	if len(args) != len(want) || args[0] != want[0] || args[1] != want[1] {
		t.Errorf("got %q, want %q", args, want)
	}
}

func Test_launchArgs_clearsTheTaskWhenTheAppIsNotRunning(t *testing.T) {
	got := strings.Join(launchArgs("com.example/.Main", false, nil), " ")
	want := "am start --display " + defaultDisplayID + " --activity-clear-task -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_launchArgs_keepsTheTaskWhenTheAppIsRunning(t *testing.T) {
	got := strings.Join(launchArgs("com.example/.Main", true, nil), " ")
	want := "am start --display " + defaultDisplayID + " -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_launchArgs_passesExtrasBeforeTheComponent(t *testing.T) {
	got := strings.Join(launchArgs("com.example/.Main", true, []string{"--es", "flag", "on"}), " ")
	want := "am start --display " + defaultDisplayID + " --es flag on -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_launchExtras(t *testing.T) {
	got, err := launchExtras([]string{"apiUrl=https://x.test/?a=b", "empty="})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "--es apiUrl https://x.test/?a=b --es empty "
	if strings.Join(got, " ") != want {
		t.Errorf("launchExtras() = %q, want %q", strings.Join(got, " "), want)
	}

	for _, bad := range []string{"-FeatureX", "=value"} {
		if _, err := launchExtras([]string{bad}); err == nil {
			t.Errorf("launchExtras(%q): expected error, got nil", bad)
		}
	}
}
