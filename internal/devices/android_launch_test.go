package devices

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
	want := "am start -W --display " + defaultDisplayID + " --activity-clear-task -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_launchArgs_keepsTheTaskWhenTheAppIsRunning(t *testing.T) {
	got := strings.Join(launchArgs("com.example/.Main", true, nil), " ")
	want := "am start -W --display " + defaultDisplayID + " -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_launchArgs_passesExtrasBeforeTheComponent(t *testing.T) {
	got := strings.Join(launchArgs("com.example/.Main", true, []string{"--es", "flag", "on"}), " ")
	want := "am start -W --display " + defaultDisplayID + " --es flag on -n com.example/.Main"
	if got != want {
		t.Fatalf("launchArgs() = %q, want %q", got, want)
	}
}

func Test_runAmStart_reportsAnExpiredDeadlineAsNotDrawn(t *testing.T) {
	blockUntilKilled := func(ctx context.Context) ([]byte, error) {
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	}

	err := runAmStart(blockUntilKilled, 10*time.Millisecond)
	want := "am start did not report a first frame within 10ms"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("runAmStart() error = %v, want it to contain %q", err, want)
	}
}

func Test_runAmStart_treatsStatusTimeoutAsAFailure(t *testing.T) {
	run := func(context.Context) ([]byte, error) {
		return []byte("Starting: Intent { cmp=com.example/.Main }\nStatus: timeout\nActivity: com.example/.Main\n"), nil
	}

	if err := runAmStart(run, time.Second); err == nil {
		t.Fatalf("runAmStart() expected error for Status: timeout, got nil")
	}
}

func Test_runAmStart_succeedsOnStatusOk(t *testing.T) {
	run := func(context.Context) ([]byte, error) {
		return []byte("Starting: Intent { cmp=com.example/.Main }\nStatus: ok\nActivity: com.example/.Main\n"), nil
	}

	if err := runAmStart(run, time.Second); err != nil {
		t.Fatalf("runAmStart() unexpected error: %v", err)
	}
}

func Test_runAmStart_treatsAnErrorLineAsAFailure(t *testing.T) {
	run := func(context.Context) ([]byte, error) {
		return []byte("Starting: Intent { cmp=com.example/.Missing }\nError: Activity class {com.example/com.example.Missing} does not exist.\n"), nil
	}

	err := runAmStart(run, time.Second)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("runAmStart() error = %v, want the Error: reason", err)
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
