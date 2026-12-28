package devices

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSetOrientationUsesOneAndroidUser(t *testing.T) {
	for _, tc := range []struct {
		name, orientation, current, policy, user, angle string
	}{
		{"owner", "portrait", "0\n", "", "0", "0"},
		{"secondary", "landscape", "10\r\n", "", "10", "1"},
		{"older Android", "landscape", "Error: unknown command 'get-current-user'", "  currentUser=11\r\n", "11", "1"},
		{"missing user", "portrait", "", "", "", ""},
		{"invalid user", "portrait", "-1", "", "", ""},
		{"unknown policy", "portrait", "Error: unknown command 'get-current-user'", "  currentUser=-10000\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			err := setAndroidOrientation(tc.orientation, func(args ...string) ([]byte, error) {
				cmd := strings.Join(args, " ")
				got = append(got, cmd)
				switch cmd {
				case "shell am get-current-user":
					return []byte(tc.current), nil
				case "shell dumpsys window policy":
					return []byte(tc.policy), nil
				}
				return nil, nil
			})
			want := []string{"shell am get-current-user"}
			if tc.policy != "" {
				want = append(want, "shell dumpsys window policy")
			}
			if tc.user != "" {
				put := "shell settings --user " + tc.user + " put system "
				want = append(want, put+"accelerometer_rotation 0", put+"user_rotation "+tc.angle)
			}
			if (err == nil) != (tc.user != "") || !slices.Equal(got, want) {
				t.Fatalf("got %q, error %v; want %q", got, err, want)
			}
		})
	}
}

func TestSetOrientationStopsOnADBError(t *testing.T) {
	for fail := 1; fail <= 3; fail++ {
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
