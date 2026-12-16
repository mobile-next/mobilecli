package devices

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mobile-next/mobilecli/internal/agentassets"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// simCaptureStartGrace is how long a start waits for the first video. The tool
// captures the current screen right away, also when nothing moves on it.
const simCaptureStartGrace = 5 * time.Second

// simCaptureQuitWait is how long the tool may take to exit after its stdin
// closed, before it is killed.
const simCaptureQuitWait = 1 * time.Second

// simCaptureStderrLimit bounds what is kept of the tool's error output.
const simCaptureStderrLimit = 4 << 10

var errNoSimulatorAvcStream = errors.New("no active H.264 capture stream")

// simulatorAvc is the one H.264 stream of a simulator, shared by all its avc
// captures, and the stdin of the tool producing it, which takes live encoder
// changes.
type simulatorAvc struct {
	stream  avcHub
	starts  sync.Mutex // held by a launch, so an abandoned one cannot overlap the next
	mu      sync.Mutex // guards control, and serializes writes to it
	control io.WriteCloser
}

// ScreenCaptureNeedsAgent tells whether capturing the device's screen in format
// goes through the agent. H.264 from a simulator does not: the host reads the
// simulator's framebuffer, so nothing has to be installed or started on it.
func ScreenCaptureNeedsAgent(device ControllableDevice, format string) bool {
	_, isSimulator := device.(*SimulatorDevice)
	return !isSimulator || format != FormatAVC
}

// startSharedAvcCapture subscribes config's capture to the simulator's one
// shared encoder, starting it when nobody else is capturing. Like on real
// devices, the first capture's scale, fps and bitrate apply to all.
func (s *SimulatorDevice) startSharedAvcCapture(config ScreenCaptureConfig) error {
	if s.avc == nil {
		return fmt.Errorf("simulator %s cannot be captured", s.UDID)
	}
	cancel, stopWatching := watchStop(config.StopChan)
	defer stopWatching()

	err := s.avc.stream.subscribe(avcSource{
		start: func(emit func([]byte), ended func(error)) (func(), error) {
			if config.OnProgress != nil {
				config.OnProgress("Starting video stream")
			}
			prepare := func() (*exec.Cmd, error) { return s.simCaptureCommand(config) }
			launch := func() (*avcServerProcess, error) { return s.avc.launchUnlessStopped(cancel, prepare) }
			return runAvcServer(launch, simCaptureStartGrace, cancel, emit, ended)
		},
		ready:           config.OnReady,
		requestKeyFrame: func() error { return RequestAvcKeyFrame(s) },
	}, config.OnData, cancel)

	utils.Verbose("simulator avc stream ended")
	// stopped by its caller before it began: an ordinary end, like any other stop
	if errors.Is(err, errAvcStartCancelled) {
		return nil
	}
	return err
}

// simCaptureCommand is the capture tool, installed and with config's settings.
func (s *SimulatorDevice) simCaptureCommand(config ScreenCaptureConfig) (*exec.Cmd, error) {
	toolPath, err := installSimCapture(agentassets.SimCapture)
	if err != nil {
		return nil, err
	}
	developerDir, err := exec.CommandContext(context.Background(), "xcode-select", "-p").Output()
	if err != nil {
		return nil, fmt.Errorf("failed to locate Xcode: %w", err)
	}

	args := simCaptureArgs(s.UDID, strings.TrimSpace(string(developerDir)), config)
	utils.Verbose("Running command: %s %s", toolPath, strings.Join(args, " "))
	return exec.CommandContext(context.Background(), toolPath, args...), nil //nolint:gosec // our own embedded tool
}

func simCaptureArgs(udid, developerDir string, config ScreenCaptureConfig) []string {
	args := []string{"--udid", udid, "--developer-dir", developerDir}
	// zero leaves the tool's own default
	if config.Scale > 0 {
		args = append(args, "--scale", fmt.Sprintf("%.4f", config.Scale))
	}
	if config.FPS > 0 {
		args = append(args, "--fps", fmt.Sprintf("%d", config.FPS))
	}
	if config.Bitrate > 0 {
		args = append(args, "--bitrate", fmt.Sprintf("%d", config.Bitrate))
	}
	return args
}

// launchUnlessStopped prepares and launches the tool, one at a time, and gives up
// once cancel is closed. A capture that is stopped while it starts returns at
// once (see runAvcServer), so the next one may already be starting: an abandoned
// launch must not take the control channel from it.
func (a *simulatorAvc) launchUnlessStopped(cancel <-chan struct{}, prepare func() (*exec.Cmd, error)) (*avcServerProcess, error) {
	var cmd *exec.Cmd
	push := func() (err error) {
		cmd, err = prepare()
		return err
	}
	noLeftovers := func() {} // the tool exits with the mobilecli that started it
	return launchUnlessStopped(&a.starts, cancel, push, noLeftovers, func() (*avcServerProcess, error) { return a.launch(cmd) })
}

// launch starts cmd, whose stdout is the stream, and makes its stdin the
// control channel for as long as it runs.
func (a *simulatorAvc) launch(cmd *exec.Cmd) (*avcServerProcess, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to create stdin pipe: %w", err)
	}
	// a plain pipe rather than StdoutPipe: Wait then only waits for the process,
	// so it can be reaped while the stream is still being read
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	stderr := &limitedBuffer{limit: simCaptureStderrLimit}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		return nil, fmt.Errorf("failed to start the simulator capture tool: %w", err)
	}
	_ = stdoutWriter.Close()

	a.mu.Lock()
	a.control = stdin
	a.mu.Unlock()

	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = simCaptureExitError(cmd.Wait(), stderr.String())
		close(exited)
	}()

	return &avcServerProcess{
		stdout:  stdoutReader,
		exited:  exited,
		exitErr: func() error { return exitErr },
		kill: func() {
			a.closeControl(stdin)
			select {
			case <-exited:
			case <-time.After(simCaptureQuitWait):
				_ = cmd.Process.Kill()
				<-exited
			}
			_ = stdoutReader.Close()
		},
	}, nil
}

// simCaptureExitError is why the tool exited: what it printed when there is
// something, since its exit code says nothing more.
func simCaptureExitError(waitErr error, stderr string) error {
	if message := strings.TrimSpace(stderr); waitErr != nil && message != "" {
		return errors.New(message)
	}
	return waitErr
}

// closeControl closes stdin, which makes the tool exit, and forgets it unless a
// newer tool's stdin took its place.
func (a *simulatorAvc) closeControl(stdin io.WriteCloser) {
	// closed before taking the lock: it unblocks a send that is stuck on it
	_ = stdin.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.control == stdin {
		a.control = nil
	}
}

// sendAvcControl sends a live encoder change to the running capture, as one line
// of JSON-RPC. The tool does not respond.
func (s *SimulatorDevice) sendAvcControl(method string, params map[string]any) error {
	if s.avc == nil {
		return errNoSimulatorAvcStream
	}
	message, err := json.Marshal(map[string]any{
		"jsonrpc": jsonRPCVersion,
		"method":  method,
		"params":  params,
		"id":      1,
	})
	if err != nil {
		return fmt.Errorf("marshal %s: %w", method, err)
	}

	s.avc.mu.Lock()
	defer s.avc.mu.Unlock()
	if s.avc.control == nil {
		return errNoSimulatorAvcStream
	}
	if _, err := s.avc.control.Write(append(message, '\n')); err != nil {
		return fmt.Errorf("send %s: %w", method, err)
	}
	return nil
}

// installSimCapture writes the embedded tool to the user's cache directory and
// returns its path. It is kept there under a name of its own per version: macOS
// checks an executable it has not seen before, which delays its first start.
func installSimCapture(tool []byte) (string, error) {
	if len(tool) == 0 {
		return "", errors.New("capturing a simulator is only supported on macOS")
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("failed to locate the cache directory: %w", err)
	}
	return installTool(filepath.Join(cacheDir, "mobilecli"), "simcapture", tool)
}

// installTool makes dir hold tool as an executable named after its contents.
func installTool(dir, name string, tool []byte) (string, error) {
	sum := sha256.Sum256(tool)
	path := filepath.Join(dir, name+"-"+hex.EncodeToString(sum[:8]))
	if installed, err := os.ReadFile(path); err == nil && bytes.Equal(installed, tool) { //nolint:gosec // path is built from our own names
		return path, nil
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("failed to create %s: %w", dir, err)
	}
	// renamed into place, so another mobilecli never runs a half-written file
	temp, err := os.CreateTemp(dir, name+"-*.tmp")
	if err != nil {
		return "", fmt.Errorf("failed to install %s: %w", name, err)
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(tool)
	err = errors.Join(err, temp.Chmod(0o700), temp.Close())
	if err != nil {
		return "", fmt.Errorf("failed to install %s: %w", name, err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return "", fmt.Errorf("failed to install %s: %w", name, err)
	}
	return path, nil
}

// limitedBuffer keeps the first limit bytes written to it and drops the rest.
// exec.Cmd is done writing to it once Wait returned.
type limitedBuffer struct {
	kept  bytes.Buffer // not embedded: io.Copy would use its ReadFrom, which has no limit
	limit int
}

func (b *limitedBuffer) String() string { return b.kept.String() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.kept.Len(); room > 0 {
		_, _ = b.kept.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
