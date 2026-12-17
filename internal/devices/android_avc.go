package devices

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/agentassets"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// avcServerClass is the agent class that streams the screen as raw H.264.
const avcServerClass = "com.mobilenext.mobilecli.AvcServer"

// avcServerStartGrace is how long a start waits for the first video before it
// reports the capture live anyway. Startup failures (codec refused, control
// socket taken) show within it; a dozing or static screen may draw nothing for
// longer, and that is not a failure: the stream stays open until video comes.
const avcServerStartGrace = 5 * time.Second

// avcServerCleanupTimeout bounds each adb command that kills an AvcServer on
// the device, so an unresponsive adb cannot hold up a stop.
const avcServerCleanupTimeout = 2 * time.Second

// avcControlSocketTaken is the end of the error AvcServer prints when another
// server holds its control socket; must match AvcServer.stream().
const avcControlSocketTaken = avcControlSocket + " is taken"

// startSharedAvcCapture subscribes config's capture to the device's one shared
// AvcServer, starting the server when nobody else is capturing.
//
// Like real iOS devices, all concurrent avc captures of a device (a live view,
// a recording, ...) share one encoder: AvcServer's control socket has a fixed
// name, so a second server would take the first one's keyframe and bitrate
// requests. The first capture's scale, fps and bitrate start the server; later
// captures join it as it runs and their settings are ignored. A bitrate change
// made through SetAvcBitrate applies to every capture of the device: a
// recording running beside a live view follows that view's adaptive bitrate.
func (d *AndroidDevice) startSharedAvcCapture(config ScreenCaptureConfig) error {
	cancel, stopWatching := watchStop(config.StopChan)
	defer stopWatching()

	onData := config.OnData
	if config.StopMode == StopAfterAFinalFrame {
		done := make(chan struct{})
		defer close(done)
		arrived := make(chan struct{}, 1)
		onData = func(chunk []byte) bool {
			select {
			case arrived <- struct{}{}:
			default:
			}
			return config.OnData(chunk)
		}
		cancel = leaveAfterFinalFrame(cancel, d.requestFinalFrame, arrived, done, avcFinalFrameQuiet, avcFinalFrameLimit)
	}

	err := d.avcStream.subscribe(avcSource{
		start: func(emit func([]byte), ended func(error)) (func(), error) {
			launch := func() (*avcProcess, error) { return d.launchAvcServer(config, cancel) }
			return runAvcServerRetrying(launch, d.killLeftoverAvcServers, avcServerStartGrace, cancel, emit, ended)
		},
		ready:           config.OnReady,
		requestKeyFrame: func() error { return RequestAvcKeyFrame(d) },
	}, onData, cancel)

	utils.Verbose("avc stream ended")
	// stopped by its caller before it began: an ordinary end, like any other stop
	if errors.Is(err, errAvcStartCancelled) {
		return nil
	}
	return err
}

// runAvcServerRetrying is runAvcProcess, retried once after killing leftover
// servers when the control socket was taken: the kill before the launch can
// race a leftover that is still shutting down.
func runAvcServerRetrying(launch func() (*avcProcess, error), killLeftovers func(), grace time.Duration, cancel <-chan struct{}, emit func([]byte), ended func(error)) (func(), error) {
	stop, err := runAvcProcess(launch, grace, cancel, emit, ended)
	if err == nil || !strings.Contains(err.Error(), avcControlSocketTaken) {
		return stop, err
	}

	utils.Info("the screen capture control socket is taken; killing leftover servers and retrying once")
	killLeftovers()
	return runAvcProcess(launch, grace, cancel, emit, ended)
}

// launchAvcServer pushes the agent and starts `adb exec-out ... AvcServer` with
// config's settings. Any AvcServer already on the device is killed first: this
// device's hub is not running one, so it belongs to a capture that is gone (or
// to another program), and it would hold the control socket.
func (d *AndroidDevice) launchAvcServer(config ScreenCaptureConfig, cancel <-chan struct{}) (*avcProcess, error) {
	push := func() error {
		if err := d.pushTempFile(agentassets.AndroidMobilecliDEX, androidDexPath); err != nil {
			return fmt.Errorf("push .dex: %w", err)
		}
		if config.OnProgress != nil {
			config.OnProgress("Starting Agent")
		}
		return nil
	}
	start := func() (*avcProcess, error) { return d.startAvcServer(config) }
	killLeftovers := func() error {
		d.killLeftoverAvcServers()
		return nil
	}
	return launchUnlessStopped(&d.avcLaunch, cancel, start, push, killLeftovers)
}

// startAvcServer runs `adb exec-out ... AvcServer` with config's settings.
func (d *AndroidDevice) startAvcServer(config ScreenCaptureConfig) (*avcProcess, error) {
	cmdArgs := append([]string{"-s", d.getAdbIdentifier(), "exec-out"}, avcServerArgs(config)...)
	utils.Verbose("Running command: %s %s", getAdbPath(), strings.Join(cmdArgs, " "))

	// a plain pipe rather than StdoutPipe: Wait then only waits for adb itself,
	// so the process can be reaped while the stream is still being read
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	cmd := exec.CommandContext(context.Background(), getAdbPath(), cmdArgs...)
	cmd.Stdout = stdoutWriter
	if err := cmd.Start(); err != nil {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		return nil, fmt.Errorf("failed to start %s: %w", avcServerClass, err)
	}
	_ = stdoutWriter.Close()

	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()

	return &avcProcess{
		stdout:  stdoutReader,
		exited:  exited,
		exitErr: func() error { return waitErr },
		kill: func() {
			// killing adb alone leaves the server running on the device until its
			// next write fails, which a static screen may never make
			stopAvcServer(avcServerStop{
				askToQuit:  d.askAvcServerToQuit,
				killByName: func() { d.killRemoteAvcServers(avcServerAnyPattern()) },
				killHost:   func() { _ = cmd.Process.Kill() },
				exited:     exited,
				askTimeout: avcServerAskTimeout,
				quitWait:   avcServerQuitWait,
			})
			_ = stdoutReader.Close()
		},
	}, nil
}

// avcServerArgs is the device command line that starts AvcServer with
// config's settings.
func avcServerArgs(config ScreenCaptureConfig) []string {
	args := []string{
		"CLASSPATH=" + androidDexPath, "app_process", "/", avcServerClass,
		"--quality", fmt.Sprintf("%d", config.Quality),
		"--scale", fmt.Sprintf("%.4f", config.Scale),
		"--fps", fmt.Sprintf("%d", config.FPS),
	}
	if config.Bitrate > 0 {
		args = append(args, "--bitrate", fmt.Sprintf("%d", config.Bitrate))
	}
	// One server per device: a server that cannot bind the control socket must
	// fail, so the start can clear the leftover and retry, instead of streaming
	// with no way to control or stop it.
	return append(args, "--exclusive")
}

// avcServerAnyPattern is the pgrep -f pattern for every AvcServer and the
// `sh -c` wrapper adbd runs it in. toybox pgrep matches an extended regular
// expression against /proc/<pid>/cmdline with NULs as spaces; the bracket
// keeps it from matching the shell running pgrep.
func avcServerAnyPattern() string {
	return "[" + avcServerClass[:1] + "]" + regexp.QuoteMeta(avcServerClass[1:])
}

// killLeftoverAvcServers kills every AvcServer on the device. Only called while
// this device's hub runs none, so any found was not started by this capture.
func (d *AndroidDevice) killLeftoverAvcServers() {
	if killed := d.killRemoteAvcServers(avcServerAnyPattern()); killed > 0 {
		utils.Info("killed %d screen capture server process(es) left on the device by another capture", killed)
	}
}

// killRemoteAvcServers SIGKILLs the processes matching pattern on the device
// and reports how many it signaled. Best effort: the device may be gone.
func (d *AndroidDevice) killRemoteAvcServers(pattern string) int {
	ctx, cancel := context.WithTimeout(context.Background(), avcServerCleanupTimeout)
	defer cancel()

	out, err := d.runAdbCommandContext(ctx, adbShellArgs("pgrep", "-f", pattern)...)
	pids := strings.Fields(string(out))
	if err != nil || len(pids) == 0 {
		return 0
	}

	if out, err := d.runAdbCommandContext(ctx, adbShellArgs(append([]string{"kill", "-KILL"}, pids...)...)...); err != nil {
		utils.Verbose("failed to kill the screen capture server on the device: %v\n%s", err, string(out))
		return 0
	}
	return len(pids)
}
