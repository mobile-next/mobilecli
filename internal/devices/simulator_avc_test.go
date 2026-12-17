package devices

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// the tool is stood in for by a shell script, so these run without a simulator

func launchScript(t *testing.T, avc *simulatorAvc, script string) *avcProcess {
	t.Helper()
	proc, err := avc.launch(exec.Command("sh", "-c", script))
	require.NoError(t, err)
	return proc
}

func TestSimulatorAvcControlReachesTheTool(t *testing.T) {
	received := filepath.Join(t.TempDir(), "received")
	t.Setenv("RECEIVED", received)
	sim := newSimulatorDevice(Simulator{})
	proc := launchScript(t, sim.avc, `cat > "$RECEIVED"`)

	require.NoError(t, SetAvcBitrate(sim, 750000))
	require.NoError(t, RequestAvcKeyFrame(sim))
	proc.kill()

	sent, err := os.ReadFile(received)
	require.NoError(t, err)
	require.Equal(t, `{"id":1,"jsonrpc":"2.0","method":"screencapture.setBitrate","params":{"bps":750000}}
{"id":1,"jsonrpc":"2.0","method":"screencapture.requestKeyFrame","params":null}
`, string(sent))
}

func TestSimulatorAvcControlWithoutAStream(t *testing.T) {
	sim := newSimulatorDevice(Simulator{})
	require.ErrorIs(t, RequestAvcKeyFrame(sim), errNoSimulatorAvcStream)

	launchScript(t, sim.avc, `cat`).kill()
	require.ErrorIs(t, RequestAvcKeyFrame(sim), errNoSimulatorAvcStream)
}

func TestSimulatorAvcKillsAToolThatIgnoresItsStdin(t *testing.T) {
	proc := launchScript(t, &simulatorAvc{}, `exec sleep 60`)

	started := time.Now()
	proc.kill()

	require.Less(t, time.Since(started), 10*time.Second)
	require.True(t, isClosed(proc.exited))
}

func TestSimulatorAvcStartReportsWhatTheToolPrinted(t *testing.T) {
	avc := &simulatorAvc{}
	launch := func() (*avcProcess, error) {
		return avc.launch(exec.Command("sh", "-c", `echo "simulator X is not booted" >&2; exit 1`))
	}

	_, err := runAvcProcess(launch, 5*time.Second, nil, func([]byte) {}, func(error) {})

	require.ErrorContains(t, err, "simulator X is not booted")
}

func TestSimulatorAvcAbandonedLaunchLeavesTheNextOneItsControl(t *testing.T) {
	received := filepath.Join(t.TempDir(), "received")
	t.Setenv("RECEIVED", received)
	sim := newSimulatorDevice(Simulator{})

	// the first capture is stopped while its launch is still being prepared
	cancelled, preparing, resume := make(chan struct{}), make(chan struct{}), make(chan struct{})
	firstErr := make(chan error, 1)
	go func() {
		_, err := sim.avc.launchUnlessStopped(cancelled, func() (*exec.Cmd, error) {
			close(preparing)
			<-resume
			return exec.Command("cat"), nil
		})
		firstErr <- err
	}()
	<-preparing
	close(cancelled)

	second := make(chan *avcProcess, 1)
	go func() {
		proc, err := sim.avc.launchUnlessStopped(nil, func() (*exec.Cmd, error) {
			return exec.Command("sh", "-c", `cat > "$RECEIVED"`), nil
		})
		assert.NoError(t, err)
		second <- proc
	}()

	close(resume)
	require.ErrorIs(t, <-firstErr, errAvcStartCancelled)
	proc := <-second
	require.NotNil(t, proc)
	require.NoError(t, RequestAvcKeyFrame(sim))
	proc.kill()

	sent, err := os.ReadFile(received)
	require.NoError(t, err)
	require.Contains(t, string(sent), "screencapture.requestKeyFrame")
}

func TestSimulatorAvcKeepsLittleOfTheToolsErrors(t *testing.T) {
	proc := launchScript(t, &simulatorAvc{}, `head -c 1000000 /dev/zero | tr '\0' x >&2; exit 1`)
	<-proc.exited
	require.Len(t, proc.exitErr().Error(), simCaptureStderrLimit)
}

func TestSimCaptureArgs(t *testing.T) {
	require.Equal(t,
		[]string{"--udid", "U", "--developer-dir", "/Xcode", "--scale", "1.0000", "--fps", "30"},
		simCaptureArgs("U", "/Xcode", ScreenCaptureConfig{Scale: 1, FPS: 30}))
	require.Equal(t,
		[]string{"--udid", "U", "--developer-dir", "/Xcode", "--scale", "0.5000", "--fps", "60", "--bitrate", "2000000"},
		simCaptureArgs("U", "/Xcode", ScreenCaptureConfig{Scale: 0.5, FPS: 60, Bitrate: 2_000_000}))
}

func TestScreenCaptureProfileOf(t *testing.T) {
	simulator := newSimulatorDevice(Simulator{})
	require.Equal(t, ScreenCaptureProfile{NeedsAgent: false, DefaultFPS: 60}, ScreenCaptureProfileOf(simulator, FormatAVC))
	require.Equal(t, ScreenCaptureProfile{NeedsAgent: true, DefaultFPS: 30}, ScreenCaptureProfileOf(simulator, FormatMJPEG))
	require.Equal(t, ScreenCaptureProfile{NeedsAgent: true, DefaultFPS: 30}, ScreenCaptureProfileOf(&IOSDevice{}, FormatAVC))
	require.Equal(t, ScreenCaptureProfile{NeedsAgent: true, DefaultFPS: 30}, ScreenCaptureProfileOf(&AndroidDevice{}, FormatAVC))
}

func TestLiveEncoderControlIsRefusedOnRemoteDevices(t *testing.T) {
	require.ErrorContains(t, SetAvcBitrate(&RemoteDevice{}, 750000), "not supported")
}

func TestInstallTool(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mobilecli")

	path, err := installTool(dir, "tool", []byte("one"))
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	// a damaged file is replaced, another version gets a name of its own
	require.NoError(t, os.WriteFile(path, []byte("broken"), 0o600))
	again, err := installTool(dir, "tool", []byte("one"))
	require.NoError(t, err)
	require.Equal(t, path, again)
	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "one", string(contents))

	other, err := installTool(dir, "tool", []byte("two"))
	require.NoError(t, err)
	require.NotEqual(t, path, other)
}
