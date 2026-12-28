package devices

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRotationUser(t *testing.T) {
	const unknown = "usage: am [subcommand] [options]\r\nError: unknown command 'get-current-user'\r\n"
	const owner = "User state[attributes:{id=0, currentUser=true, accessibilityEnabled=false}\r\n"
	const inactive = "User state[attributes:{id=0, currentUser=false, accessibilityEnabled=false}\r\n"
	const secondary = "User state[attributes:{id=10, currentUser=true, accessibilityEnabled=false}\r\n"
	for _, tc := range []struct {
		name, current, accessibility, user string
	}{
		{"owner", "0\n", "", "0"},
		{"secondary", "10\r\n", "", "10"},
		{"Android 6 owner", unknown, owner, "0"},
		{"Android 6 secondary", unknown, inactive + secondary, "10"},
		{"missing user", "", "", ""},
		{"invalid user", "-1", "", ""},
		{"no active user", unknown, inactive, ""},
		{"ambiguous user", unknown, owner + secondary, ""},
		{"invalid active user", unknown, "User state[attributes:{id=2147483648, currentUser=true,", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			user, err := rotationUser(func(args ...string) ([]byte, error) {
				cmd := strings.Join(args, " ")
				got = append(got, cmd)
				switch cmd {
				case "shell am get-current-user":
					return []byte(tc.current), nil
				case "shell dumpsys accessibility":
					return []byte(tc.accessibility), nil
				}
				return nil, nil
			})
			want := []string{"shell am get-current-user"}
			if tc.accessibility != "" {
				want = append(want, "shell dumpsys accessibility")
			}
			if user != tc.user || (err == nil) != (tc.user != "") || !slices.Equal(got, want) {
				t.Fatalf("got user %q, calls %q, error %v; want user %q, calls %q", user, got, err, tc.user, want)
			}
		})
	}
}

func TestSavedAndroidOrientation(t *testing.T) {
	for _, tc := range []struct {
		wide        bool
		angle, want string
	}{
		{false, "0", "portrait"},
		{false, "3", "landscape"},
		{true, "2", "landscape"},
		{true, "1", "portrait"},
		{true, "null", ""},
	} {
		got, err := savedAndroidOrientation(tc.wide, func(args ...string) ([]byte, error) {
			switch strings.Join(args, " ") {
			case "shell am get-current-user":
				return []byte("10"), nil
			case "shell settings --user 10 get system user_rotation":
				return []byte(tc.angle + "\r\n"), nil
			}
			t.Fatalf("unexpected command %q", args)
			return nil, nil
		})
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("wide=%v angle=%q: got %q, %v, want %q", tc.wide, tc.angle, got, err, tc.want)
		}
	}
}

func TestSetOrientationForCurrentUser(t *testing.T) {
	for _, tc := range []struct {
		name, user, request, initial, fault, final, writes, wantErr string
	}{
		{"owner", "0", "portrait", "1 1", "", "0 0", "off angle0", ""},
		{"secondary", "10", "landscape", "0 0", "", "0 1", "angle1", ""},
		{"wide owner", "0", "portrait", "1 0", "wide", "0 1", "off angle1", ""},
		{"wide secondary", "10", "landscape", "0 1", "wide", "0 0", "angle0", ""},
		{"wide override", "10", "portrait", "0 0", "override", "0 1", "angle1", ""},
		{"unknown size", "10", "portrait", "1 1", "size", "1 1", "", "unavailable"},
		{"zero width", "0", "portrait", "1 1", "zero", "1 1", "", "screen size"},
		{"bad size", "0", "landscape", "1 0", "badSize", "1 0", "", "screen size"},
		{"at target", "10", "portrait", "0 0", "", "0 0", "", ""},
		{"lock changed before no-op", "10", "portrait", "0 0", "stale", "0 1", "", "not apply"},
		{"switch during write", "10", "landscape", "0 0", "late", "0 1", "angle1", "user changed"},
		{"angle already set", "10", "landscape", "1 1", "", "0 1", "off", ""},
		{"ignored switch", "10", "landscape", "1 0", "ignoreOff", "1 0", "off", "unexpected"},
		{"ignored angle", "10", "landscape", "1 0", "ignoreAngle", "1 0", "off angle1 on", "not apply"},
		{"user lookup failed", "", "portrait", "1 0", "", "1 0", "", "unavailable"},
		{"switch before write", "10", "landscape", "1 0", "early", "1 0", "", "user changed"},
		{"switch while locking", "10", "landscape", "1 0", "switch", "1 0", "off on", "user changed"},
		{"unknown user", "10", "landscape", "1 0", "unknown", "1 0", "off on", "unavailable"},
		{"missing angle", "10", "landscape", "1 null", "deny", "1 null", "off angle1 on", "denied"},
		{"already locked", "10", "landscape", "0 0", "deny", "0 0", "angle1", "denied"},
		{"newer angle", "10", "landscape", "1 0", "manual", "0 2", "off angle1", "denied"},
		{"restore failed", "10", "landscape", "1 0", "restore", "0 0", "off angle1 on", "restore"},
		{"rollback read failed", "10", "landscape", "1 0", "lost", "0 0", "off angle1", "restore"},
		{"restore ignored", "10", "landscape", "1 0", "ignored", "0 0", "off angle1 on", "restore"},
		{"malformed read", "10", "landscape", "1", "", "1", "", "rotation"},
		{"read failed", "10", "landscape", "1 0", "read", "1 0", "", "unavailable"},
		{"disable failed", "10", "landscape", "1 0", "off", "1 0", "off", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user, state := tc.user, tc.initial
			denied := errors.New("angle denied")
			var writes []string
			settings := "settings --user " + tc.user + " "
			put := "shell " + settings + "put system "
			err := setAndroidOrientation(tc.request, func(args ...string) ([]byte, error) {
				cmd := strings.Join(args, " ")
				switch cmd {
				case "shell wm size":
					switch tc.fault {
					case "wide":
						return []byte("Physical size: 1280x800\n"), nil
					case "override":
						return []byte("Physical size: 720x1520\r\nOverride size: 1280x800\r\n"), nil
					case "size":
						return nil, errors.New("unavailable")
					case "zero":
						return []byte("Physical size: 0x800"), nil
					case "badSize":
						return []byte("unknown"), nil
					}
					return []byte("Physical size: 720x1520\n"), nil
				case "shell am get-current-user":
					if user == "" {
						return nil, errors.New("unavailable")
					}
					return []byte(user), nil
				case "shell " + settings + "get system accelerometer_rotation; " + settings + "get system user_rotation":
					switch tc.fault {
					case "stale":
						if state == "0 0" {
							state = "0 1"
							return []byte("0 0"), nil
						}
					case "early":
						user = "0"
					case "lost":
						if len(writes) >= 2 {
							return nil, errors.New("read unavailable")
						}
					case "read":
						return nil, errors.New("unavailable")
					}
					return []byte(strings.ReplaceAll(state, " ", "\r\n")), nil
				case put + "accelerometer_rotation 0":
					writes = append(writes, "off")
					switch tc.fault {
					case "switch":
						user = "0"
					case "unknown":
						user = ""
					case "ignoreOff":
						return nil, nil
					case "off":
						return nil, errors.New("unavailable")
					}
					state = "0" + state[1:]
				case put + "accelerometer_rotation 1":
					writes = append(writes, "on")
					switch tc.fault {
					case "restore":
						return nil, errors.New("write failed")
					case "ignored":
						return nil, nil
					}
					state = "1" + state[1:]
				case put + "user_rotation 0", put + "user_rotation 1":
					angle := args[len(args)-1]
					writes = append(writes, "angle"+angle)
					switch tc.fault {
					case "late":
						user = "0"
					case "ignoreAngle":
						return nil, nil
					case "manual":
						state = "0 2"
						return nil, denied
					case "deny", "restore", "ignored", "lost":
						return nil, denied
					}
					state = state[:2] + angle
				default:
					t.Fatalf("unexpected command %q", cmd)
				}
				return nil, nil
			})
			if (err == nil) != (tc.wantErr == "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %v, want %q", err, tc.wantErr)
			}
			if tc.wantErr == "restore" && !errors.Is(err, denied) {
				t.Errorf("lost original error: %v", err)
			}
			if state != tc.final || strings.Join(writes, " ") != tc.writes {
				t.Errorf("got state %q, writes %v; want %q, %q", state, writes, tc.final, tc.writes)
			}
		})
	}
}
