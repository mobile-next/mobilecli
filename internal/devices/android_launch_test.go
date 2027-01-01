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

func TestStartAndroidActivity(t *testing.T) {
	const pkg = "com.example"
	const first = "com.example/.Home$Alias"
	const second = "com.example/.Second"
	const chooser = "priority=0 preferredOrder=0 match=0x0 specificIndex=-1 isDefault=false\r\nandroid/com.android.internal.app.ResolverActivity\r\n"
	const both = first + "\r\n" + second + "\r\n"
	const denied = "java.lang.SecurityException: Permission Denial: starting Intent { cmp=com.example/.Home$Alias } not exported from uid 10132"
	const restricted = "java.lang.SecurityException: Permission Denial: starting Intent { cmp=com.example/.Home$Alias } from null (pid=1692, uid=2000) requires com.example.OWNER\r\n"
	failed := errors.New("exit status 255")
	for _, tt := range []struct {
		name, explicit, resolved, activities string
		output                               string
		err                                  error
		wantErr                              bool
		wantStarts                           []string
	}{
		{name: "preferred activity", resolved: second, wantStarts: []string{second}},
		{name: "private preferred alias", resolved: first, activities: both, output: denied, err: failed, wantStarts: []string{first, second}},
		{name: "preferred alias requires permission", resolved: first, activities: both, output: restricted, err: failed, wantStarts: []string{first, second}},
		{name: "restricted alias with zero exit", resolved: chooser, activities: both, output: restricted, wantStarts: []string{first, second}},
		{name: "explicit restricted alias", explicit: first, output: restricted, err: failed, wantErr: true, wantStarts: []string{first}},
		{name: "explicit private alias", explicit: first, output: denied, err: failed, wantErr: true, wantStarts: []string{first}},
		{name: "only private alias", resolved: first, activities: first, output: denied, wantErr: true, wantStarts: []string{first}},
		{name: "preserves package manager order", resolved: chooser, activities: both, wantStarts: []string{first}},
		{name: "private alias in chooser", resolved: chooser, activities: both, output: denied, err: failed, wantStarts: []string{first, second}},
		{
			name: "already running", resolved: first, wantStarts: []string{first},
			output: "Warning: Activity not started, intent has been delivered to currently running top-most instance.",
		},
		{
			name: "activity disappeared", resolved: chooser, activities: both, wantErr: true, wantStarts: []string{first},
			output: "Starting: Intent\r\nError type 3\r\nError: Activity class does not exist.\r\n",
		},
		{name: "timeout", resolved: first, err: errors.New("timeout"), wantErr: true, wantStarts: []string{first}},
		{
			name: "different denial", resolved: chooser, activities: both, wantErr: true, wantStarts: []string{first},
			output: "Permission Denial: starting Intent requires a permission", err: failed,
		},
		{name: "no activity after resolution", resolved: chooser, activities: "No activities found", wantErr: true},
		{name: "rejects a different package", resolved: chooser, activities: "com.example.other/.Main", wantErr: true},
		{name: "no launcher", resolved: "No activity found", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var starts []string
			queried := false
			shell := func(args ...string) ([]byte, error) {
				switch strings.Join(args, " ") {
				case "cmd package resolve-activity --brief com.example":
					if tt.explicit != "" {
						t.Fatal("unexpected resolution for explicit activity")
					}
					return []byte(tt.resolved), nil
				case "cmd package query-activities --components -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p com.example":
					queried = true
					return []byte(tt.activities), nil
				}
				component := args[len(args)-1]
				if !slices.Equal(args, []string{"am", "start", "--display", defaultDisplayID, "--es", "key", "value", "-n", component}) {
					t.Fatalf("unexpected command: %q", args)
				}
				starts = append(starts, component)
				if len(starts) == 1 {
					return []byte(tt.output), tt.err
				}
				return nil, nil
			}
			err := startAndroidActivity(pkg, tt.explicit, true, []string{"--es", "key", "value"}, shell)
			if (err != nil) != tt.wantErr || !slices.Equal(starts, tt.wantStarts) || queried != (tt.activities != "") {
				t.Fatalf("started %v, queried %v, err = %v", starts, queried, err)
			}
		})
	}
}

func TestStartAndroidActivityLaunchIntent(t *testing.T) {
	const component = "com.example/.Main"
	launcher := []string{"-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER"}
	extras := []string{"--es", "flag", "on"}
	for _, tt := range []struct {
		name     string
		explicit string
		running  bool
		extras   []string
		want     []string
	}{
		{name: "resume from home", running: true, want: launcher},
		{name: "explicit activity", explicit: component, running: true},
		{name: "new arguments for running app", running: true, extras: extras, want: extras},
		{name: "cold start with arguments", extras: extras, want: slices.Concat([]string{"--activity-clear-task"}, launcher, extras)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var started []string
			shell := func(args ...string) ([]byte, error) {
				if args[0] == "cmd" {
					return []byte(component), nil
				}
				started = args
				return nil, nil
			}
			err := startAndroidActivity("com.example", tt.explicit, tt.running, tt.extras, shell)
			want := append([]string{"am", "start", "--display", defaultDisplayID}, tt.want...)
			want = append(want, "-n", component)
			if err != nil || !slices.Equal(started, want) {
				t.Fatalf("got %q, err = %v, want %q", started, err, want)
			}
		})
	}
}

func TestStartAndroidActivityAllPrivate(t *testing.T) {
	const denied = "Permission Denial: starting Intent not exported from uid 10132"
	var calls int
	shell := func(args ...string) ([]byte, error) {
		if args[0] == "cmd" {
			if args[2] == "resolve-activity" {
				return []byte("android/com.android.internal.app.ResolverActivity"), nil
			}
			return []byte("com.example/.First\ncom.example/.Second"), nil
		}
		calls++
		// Some versions of am print the failure but return a zero status.
		return []byte(denied), nil
	}
	err := startAndroidActivity("com.example", "", false, nil, shell)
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

func TestHasAppProcess(t *testing.T) {
	for _, tt := range []struct {
		output string
		want   bool
	}{
		{"0\nUID NAME\n10123 com.example.app\n", true},
		{"10\r\n  UID NAME\r\n  1010123   com.example.app:ui  \r\n", true},
		{"0\n1010123 com.example.app:ui\n", false},
		{"10\n10123 com.example.app\n", false},
		{"10\n10123 com.example.app\n1010123 com.example.app:ui\n", true},
		{"0\n10123 com.example.application:ui\n10123 com.example.app.other\n", false},
		{"0\n10123 other:com.example.app\n", false},
		{"0\nbad com.example.app\n-1 com.example.app\n", false},
		{"unknown\n10123 com.example.app\n", false},
		{"", false},
	} {
		if got := hasAppProcess(tt.output, "com.example.app"); got != tt.want {
			t.Errorf("hasAppProcess(%q) = %v, want %v", tt.output, got, tt.want)
		}
	}
}
