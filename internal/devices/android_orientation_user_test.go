package devices

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSetOrientationUsesOneAndroidUser(t *testing.T) {
	const unknown = "usage: am [subcommand] [options]\r\nError: unknown command 'get-current-user'\r\n"
	const owner = "User state[attributes:{id=0, currentUser=true, accessibilityEnabled=false}\r\n"
	const inactive = "User state[attributes:{id=0, currentUser=false, accessibilityEnabled=false}\r\n"
	const secondary = "User state[attributes:{id=10, currentUser=true, accessibilityEnabled=false}\r\n"
	for _, tc := range []struct {
		name, orientation, current, accessibility, user, angle string
	}{
		{"owner", "portrait", "0\n", "", "0", "0"},
		{"secondary", "landscape", "10\r\n", "", "10", "1"},
		{"Android 6 owner", "portrait", unknown, owner, "0", "0"},
		{"Android 6 secondary", "landscape", unknown, inactive + secondary, "10", "1"},
		{"missing user", "portrait", "", "", "", ""},
		{"invalid user", "portrait", "-1", "", "", ""},
		{"no active user", "portrait", unknown, inactive, "", ""},
		{"ambiguous user", "portrait", unknown, owner + secondary, "", ""},
		{"invalid active user", "portrait", unknown, "User state[attributes:{id=2147483648, currentUser=true,", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			err := setAndroidOrientation(tc.orientation, func(args ...string) ([]byte, error) {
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
			if tc.user != "" {
				put := "shell settings --user " + tc.user + " put system "
				want = append(want, put+"accelerometer_rotation 0", "shell am get-current-user")
				if tc.accessibility != "" {
					want = append(want, "shell dumpsys accessibility")
				}
				want = append(want, put+"user_rotation "+tc.angle)
			}
			if (err == nil) != (tc.user != "") || !slices.Equal(got, want) {
				t.Fatalf("got %q, error %v; want %q", got, err, want)
			}
		})
	}
}

func TestSetOrientationStopsOnADBError(t *testing.T) {
	for fail := 1; fail <= 4; fail++ {
		var calls int
		denied := errors.New("denied")
		err := setAndroidOrientation("portrait", func(args ...string) ([]byte, error) {
			calls++
			if calls == fail {
				return nil, denied
			}
			return []byte("10"), nil
		})
		if !errors.Is(err, denied) || calls != fail {
			t.Fatalf("failure on call %d: got %d calls and error %v", fail, calls, err)
		}
	}
}

func TestSetOrientationStopsWhenUserChanges(t *testing.T) {
	user := "10"
	err := setAndroidOrientation("landscape", func(args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "shell am get-current-user":
			return []byte(user), nil
		case "shell settings --user 10 put system accelerometer_rotation 0":
			user = "0"
			return nil, nil
		default:
			t.Fatalf("unexpected command after user switch: %v", args)
			return nil, nil
		}
	})
	if err == nil || !strings.Contains(err.Error(), "user changed") {
		t.Fatalf("expected user switch error, got %v", err)
	}
}
