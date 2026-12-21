package devices

import (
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

func TestResolveLauncherActivity(t *testing.T) {
	const pkg = "com.example"
	const chooser = "priority=0 preferredOrder=0 match=0x0 specificIndex=-1 isDefault=false\r\nandroid/com.android.internal.app.ResolverActivity\r\n"
	const query = "cmd package query-activities --components -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p com.example"
	tests := []struct {
		name, resolved, activities, want string
	}{
		{"keeps the preferred activity", "com.example/.Preferred", "", "com.example/.Preferred"},
		{"picks the first launcher in package manager order", chooser, "com.example/.Home$Alias\r\ncom.example/.Second\r\n", "com.example/.Home$Alias"},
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
			got, err := resolveLauncherActivity(pkg, shell)
			if got != tt.want || (err != nil) != (tt.want == "") {
				t.Fatalf("got %q, %v, want %q", got, err, tt.want)
			}
			if queried != (tt.activities != "") {
				t.Fatalf("queried activities: %v", queried)
			}
		})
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
