package cli

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/commands"
	"github.com/mobile-next/mobilecli/internal/daemon"
	"github.com/mobile-next/mobilecli/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoordinatesAreParsedAsAPoint(t *testing.T) {
	target, err := parseScreenPoint("150,300")

	require.NoError(t, err)
	assert.Equal(t, screenPoint{X: 150, Y: 300}, target)
}

func TestSpacesAroundCoordinatesAreIgnored(t *testing.T) {
	target, err := parseScreenPoint(" 150 , 300 ")

	require.NoError(t, err)
	assert.Equal(t, screenPoint{X: 150, Y: 300}, target)
}

func TestAnElementRefIsPassedThroughForTheDeviceToResolve(t *testing.T) {
	target, err := parseScreenPoint("@e45")

	require.NoError(t, err)
	assert.Equal(t, screenPoint{Ref: "@e45"}, target)
}

func TestSomethingThatIsNeitherCoordinatesNorARefIsRejected(t *testing.T) {
	for _, arg := range []string{"150", "150,300,450", "left,300", ""} {
		_, err := parseScreenPoint(arg)

		assert.Error(t, err, "expected %q to be rejected", arg)
	}
}

func TestADragIsParsedAsWhereItStartsAndWhereItEnds(t *testing.T) {
	cases := map[string][2]screenPoint{
		"10,10,50,50":     {{X: 10, Y: 10}, {X: 50, Y: 50}},
		"@e1,@e2":         {{Ref: "@e1"}, {Ref: "@e2"}},
		"@e1,300,400":     {{Ref: "@e1"}, {X: 300, Y: 400}},
		"300,400,@e2":     {{X: 300, Y: 400}, {Ref: "@e2"}},
		" 10 , 10 , @e2 ": {{X: 10, Y: 10}, {Ref: "@e2"}},
	}

	for arg, want := range cases {
		from, to, err := parseDragPoints(arg)

		require.NoError(t, err, "expected %q to parse", arg)
		assert.Equal(t, want, [2]screenPoint{from, to}, "for %q", arg)
	}
}

func TestADragThatDoesNotNameExactlyTwoPointsIsRejected(t *testing.T) {
	for _, arg := range []string{"", "@e1", "10,10", "10,10,50", "10,10,50,50,60", "@e1,@e2,@e3", "@e1,300", "left,10,50,50"} {
		_, _, err := parseDragPoints(arg)

		assert.Error(t, err, "expected %q to be rejected", arg)
	}
}

func startRecordingDaemon(t *testing.T) *[]string {
	t.Helper()
	root := ""
	if runtime.GOOS == "darwin" {
		root = "/tmp"
	}
	dir, err := os.MkdirTemp(root, "mcli-cli")
	require.NoError(t, err)
	t.Setenv(daemon.HomeEnv, dir)
	paths, err := daemon.Paths()
	require.NoError(t, err)

	var sent []string
	record := func(_ context.Context, _ string, params json.RawMessage, _ func(any) error) (any, error) {
		sent = append(sent, string(params))
		return commands.NewSuccessResponse(nil), nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, daemon.Options{Paths: paths, Version: utils.Version, Dispatch: record})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = os.RemoveAll(dir)
	})
	require.NoError(t, daemon.WaitForSocket(paths.Socket, 5*time.Second))
	return &sent
}

func TestPinchSendsCoordinatesAsGivenAndNullWhenOmitted(t *testing.T) {
	sent := startRecordingDaemon(t)

	require.NoError(t, ioPinchCmd.RunE(ioPinchCmd, nil))
	require.NoError(t, ioPinchCmd.RunE(ioPinchCmd, []string{"0,0"}))
	require.NoError(t, ioPinchCmd.RunE(ioPinchCmd, []string{"180,300"}))

	require.Len(t, *sent, 3)
	assert.Contains(t, (*sent)[0], `"x":null,"y":null`)
	assert.Contains(t, (*sent)[1], `"x":0,"y":0`)
	assert.Contains(t, (*sent)[2], `"x":180,"y":300`)
}
