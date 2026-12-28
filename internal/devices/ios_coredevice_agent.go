package devices

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mobile-next/mobilecli/internal/daemon"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/utils"
	"howett.net/plist"
)

const (
	agentTestBundleName = "devicekit-iosUITests.xctest"
	runnerStartTimeout  = 2 * time.Minute
	runnerStopTimeout   = 10 * time.Second
	// how long a recording waits for ffmpeg's first encoded frame
	recordingFirstFrameTimeout = 30 * time.Second
)

// deviceKitURL is DeviceKit's address on the device's side of the tunnel.
func deviceKitURL(tunnelIP string) string {
	return "http://" + net.JoinHostPort(tunnelIP, strconv.Itoa(deviceKitHTTPPort))
}

// iosAgentDir holds the re-signed runner app that `agent install` kept for a
// device, the .xctestrun that starts it and xcodebuild's log.
func iosAgentDir(udid string) (string, error) {
	dir, err := daemon.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "agents", "ios", udid), nil
}

// SaveIOSAgentRunner keeps the signed runner on macOS, even for USB installs,
// so the phone can later switch to CoreDevice. Other hosts need only the IPA.
func SaveIOSAgentRunner(udid, ipaPath string) error {
	if !coreDeviceSupported {
		return nil
	}
	dir, err := iosAgentDir(udid)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return fmt.Errorf("failed to create %s: %w", filepath.Dir(dir), err)
	}
	staging, err := os.MkdirTemp(filepath.Dir(dir), udid+".tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	app, err := extractIPAApp(ipaPath, staging)
	if err != nil {
		return err
	}
	if err := os.Rename(app, filepath.Join(staging, filepath.Base(app))); err != nil {
		return fmt.Errorf("failed to move runner app: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(staging, "Payload")); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("failed to replace %s: %w", dir, err)
	}
	if err := os.Rename(staging, dir); err != nil {
		return fmt.Errorf("failed to save runner app: %w", err)
	}
	utils.Verbose("kept the runner app in %s", dir)
	return nil
}

func savedRunnerApp(dir, udid string) (string, error) {
	apps, _ := filepath.Glob(filepath.Join(dir, "*.app"))
	if len(apps) != 1 {
		return "", fmt.Errorf("no runner app in %s; reinstall the agent with 'mobilecli agent install --force --device %s --provisioning-profile <path>'", dir, udid)
	}
	return apps[0], nil
}

// devicekitXctestrun describes the runner to `xcodebuild test-without-building`.
func devicekitXctestrun(runnerApp, runnerBundleID string) ([]byte, error) {
	return plist.MarshalIndent(map[string]any{
		"devicekit-iosUITests": map[string]any{
			"TestHostPath":                runnerApp,
			"TestHostBundleIdentifier":    runnerBundleID,
			"UITargetAppPath":             runnerApp,
			"TestBundlePath":              "__TESTHOST__/PlugIns/" + agentTestBundleName,
			"IsUITestBundle":              true,
			"IsXCTRunnerHostedTestBundle": true,
			"TestTimeoutsEnabled":         false,
		},
		"__xctestrun_metadata__": map[string]any{"FormatVersion": 1},
	}, plist.XMLFormat, "\t")
}

// useDeviceKitAt points the client at DeviceKit on tunnelIP and reports whether
// it answers there.
func (d *IOSDevice) useDeviceKitAt(tunnelIP string) bool {
	client := devicekit.NewDeviceKitClient(deviceKitURL(tunnelIP))
	d.mu.Lock()
	d.deviceKitClient = client
	d.mu.Unlock()
	_, err := client.GetStatusContext(d.coreDevice.lifetime)
	return err == nil
}

// agent returns the DeviceKit client, which useDeviceKitAt replaces when the
// tunnel moves, possibly while another command is running.
func (d *IOSDevice) agent() *devicekit.DeviceKitClient {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deviceKitClient
}

// startAgentOverCoreDevice reuses a runner that answers on the tunnel, else
// starts one with xcodebuild, listening on the tunnel address only.
func (d *IOSDevice) startAgentOverCoreDevice(config StartAgentConfig) error {
	if config.Hook != nil {
		config.Hook.Register(fmt.Sprintf("ios-device-%s", d.Udid), d.Cleanup)
	}
	// a second caller waits here, then finds the first one's runner answering
	d.coreDevice.lifecycle.Lock()
	defer d.coreDevice.lifecycle.Unlock()
	ctx := d.coreDevice.lifetime
	if ctx.Err() != nil {
		return fmt.Errorf("device %s was released", d.Udid)
	}

	tunnelIP, err := d.coreDevice.tunnelAddress(d.Udid, false)
	if err != nil {
		return err
	}
	if d.useDeviceKitAt(tunnelIP) || ctx.Err() != nil {
		return ctx.Err()
	}
	// the tunnel may have reconnected at another address
	if tunnelIP, err = d.coreDevice.tunnelAddress(d.Udid, true); err != nil {
		return err
	}
	if d.useDeviceKitAt(tunnelIP) || ctx.Err() != nil {
		return ctx.Err()
	}
	return d.launchRunnerOverCoreDevice(tunnelIP, config)
}

func (d *IOSDevice) launchRunnerOverCoreDevice(tunnelIP string, config StartAgentConfig) error {
	dir, err := iosAgentDir(d.Udid)
	if err != nil {
		return err
	}
	runnerApp, err := savedRunnerApp(dir, d.Udid)
	if err != nil {
		return err
	}
	meta, err := utils.ParseAppMetadata(runnerApp)
	if err != nil {
		return err
	}
	xctestrun, err := devicekitXctestrun(runnerApp, meta.PackageName)
	if err != nil {
		return err
	}
	xctestrunPath := filepath.Join(dir, "devicekit.xctestrun")
	if err := os.WriteFile(xctestrunPath, xctestrun, 0o600); err != nil {
		return fmt.Errorf("failed to write %s: %w", xctestrunPath, err)
	}

	logPath := filepath.Join(dir, "xcodebuild.log")
	logFile, err := os.Create(logPath) // #nosec G304 -- our own agent directory
	if err != nil {
		return fmt.Errorf("failed to create %s: %w", logPath, err)
	}
	defer func() { _ = logFile.Close() }()

	d.stopRunnerOverCoreDevice()

	config.reportProgress("Launching agent")
	// never `devicectl process launch`: on Xcode 27 that runner fails to background
	cmd := exec.CommandContext(context.Background(), "xcodebuild", "test-without-building",
		"-xctestrun", xctestrunPath, "-destination", "id="+d.Udid, "-collect-test-diagnostics", "never")
	// DeviceKit has no auth: listen on the tunnel address only, never on all interfaces
	cmd.Env = append(os.Environ(), "TEST_RUNNER_DEVICEKIT_LISTEN_HOST="+tunnelIP)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	utils.ConfigureDetachedProcAttr(cmd)
	utils.Verbose("[%s] starting the agent: %s (log: %s)", IOSTransportCoreDevice, cmd.String(), logPath)
	if d.coreDevice.lifetime.Err() != nil {
		return fmt.Errorf("device %s was released while its agent started", d.Udid)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start xcodebuild: %w", err)
	}
	d.coreDevice.trackRunner(cmd)

	config.reportProgress("Waiting for agent to start")
	if err := d.waitForRunner(logPath); err != nil {
		d.stopRunnerOverCoreDevice()
		return err
	}
	d.backgroundAgent(d.coreDevice.lifetime, meta.PackageName)
	return d.coreDevice.lifetime.Err()
}

// Wait exactly once. Closing the channel also signals shutdown if startup
// already consumed the exit status.
func (l *coreDeviceLink) trackRunner(cmd *exec.Cmd) {
	exited := make(chan error, 1)
	l.runner, l.exited = cmd, exited
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()
}

func (d *IOSDevice) waitForRunner(logPath string) error {
	ctx := d.coreDevice.lifetime
	deadline := time.After(runnerStartTimeout)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-d.coreDevice.exited:
			return fmt.Errorf("xcodebuild exited before the agent answered (%v); see %s", err, logPath)
		case <-deadline:
			return fmt.Errorf("timed out after %s waiting for the agent; see %s", runnerStartTimeout, logPath)
		case <-ctx.Done():
		case <-ticker.C:
		}
		// Cancellation and the next tick can both be ready after a slow poll.
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("device %s was released while its agent started: %w", d.Udid, err)
		}
		if _, err := d.agent().GetStatusContext(ctx); err == nil {
			return ctx.Err()
		}
	}
}

// The caller holds lifecycle until the previous runner has exited.
func (d *IOSDevice) stopRunnerOverCoreDevice() {
	cmd, exited := d.coreDevice.runner, d.coreDevice.exited
	if cmd == nil {
		return
	}
	defer func() {
		d.coreDevice.runner = nil
		d.coreDevice.exited = nil
	}()
	select {
	case <-exited:
		return // do not send shutdown to another runner on the same address
	default:
	}

	utils.Verbose("[%s] stopping the agent for device %s", IOSTransportCoreDevice, d.Udid)
	if err := d.agent().Shutdown(); err != nil {
		utils.Verbose("agent shutdown request failed: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(runnerStopTimeout):
		_ = cmd.Process.Kill()
		<-exited
	}
}

func (d *IOSDevice) infoOverCoreDevice() (*FullDeviceInfo, error) {
	windowSize, err := d.agent().GetWindowSize()
	if err != nil {
		return nil, fmt.Errorf("failed to get window size from DeviceKit agent: %w", err)
	}
	return &FullDeviceInfo{
		DeviceInfo: DeviceInfo{
			ID:       d.ID(),
			Name:     d.Name(),
			Platform: d.Platform(),
			Type:     d.DeviceType(),
			Version:  d.Version(),
			State:    d.State(),
			Model:    d.ProductType,
		},
		ScreenSize: &ScreenSize{
			Width:  windowSize.ScreenSize.Width,
			Height: windowSize.ScreenSize.Height,
			Scale:  windowSize.Scale,
		},
	}, nil
}

func findFFmpeg() (string, error) {
	if path, err := exec.LookPath("ffmpeg"); err == nil {
		return path, nil
	}
	for _, path := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("screen recording over the %s transport needs ffmpeg on PATH", IOSTransportCoreDevice)
}

// ScreenRecord records DeviceKit's MJPEG stream to an H.264 mp4 with ffmpeg,
// and calls onLive once ffmpeg has encoded the first frame. Only devices
// reached over CoreDevice record this way: the H.264 broadcast app listens on
// the device's loopback, which the tunnel does not reach.
func (d *IOSDevice) ScreenRecord(outputPath string, timeLimit int, stopChan <-chan struct{}, onLive func()) error {
	if d.coreDevice == nil {
		return fmt.Errorf("device %s records through its H.264 stream", d.Udid)
	}
	ffmpeg, err := findFFmpeg()
	if err != nil {
		return err
	}
	mjpegURL := buildMjpegURL(d.agent().BaseURL(), DefaultFramerate, DefaultScale)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-progress", "pipe:1", "-y",
		"-use_wallclock_as_timestamps", "1", "-f", "mpjpeg", "-i", mjpegURL,
		"-fps_mode", "vfr", "-enc_time_base", "1/1000", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-movflags", "+faststart",
		outputPath}
	utils.Verbose("[%s] recording: %s %v", IOSTransportCoreDevice, ffmpeg, args)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	cmd, live, done, err := startFFmpeg(ffmpeg, args)
	if err != nil {
		return err
	}

	interrupt := func() error { return stopFFmpeg(cmd, live, done, mjpegURL) }
	return waitForRecording(live, done, time.After(recordingFirstFrameTimeout), sigChan, stopChan, timeLimit, onLive, interrupt)
}

func waitForRecording(live <-chan struct{}, done <-chan error, firstFrame <-chan time.Time,
	sigChan <-chan os.Signal, stopChan <-chan struct{}, timeLimit int, onLive func(), interrupt func() error,
) error {
	// the time limit runs from the first encoded frame, so startup does not eat into it
	var limit <-chan time.Time
	notifyLive := live
	for {
		select {
		case <-notifyLive:
			notifyLive, firstFrame = nil, nil
			if timeLimit > 0 {
				limit = time.After(time.Duration(timeLimit) * time.Second)
			}
			if onLive != nil {
				onLive()
			}
		case <-firstFrame:
			// Both channels can be ready. Give the first frame priority so
			// notifyLive still signals readiness and starts the time limit.
			if !ffmpegHasFrame(live) {
				return interrupt()
			}
			firstFrame = nil
		case <-sigChan:
			return interrupt()
		case <-stopChan:
			return interrupt()
		case <-limit:
			return interrupt()
		case err := <-done:
			// live is final once done receives; a frame may have come with the exit
			if notifyLive != nil && onLive != nil && ffmpegHasFrame(live) {
				onLive()
			}
			if err != nil {
				return fmt.Errorf("ffmpeg stopped recording: %w", err)
			}
			return nil
		}
	}
}

func ffmpegHasFrame(live <-chan struct{}) bool {
	select {
	case <-live:
		return true
	default:
		return false
	}
}

// startFFmpeg starts ffmpeg with its -progress output on stdout. live closes
// once ffmpeg has encoded a frame. done receives ffmpeg's exit after its
// progress is read in full, so live is final by then.
func startFFmpeg(ffmpeg string, args []string) (*exec.Cmd, <-chan struct{}, <-chan error, error) {
	cmd := exec.CommandContext(context.Background(), ffmpeg, args...)
	cmd.Stderr = os.Stderr
	progress, progressOut, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	cmd.Stdout = progressOut
	err = cmd.Start()
	_ = progressOut.Close()
	if err != nil {
		_ = progress.Close()
		return nil, nil, nil, fmt.Errorf("failed to start ffmpeg: %w", err)
	}

	live := make(chan struct{})
	progressRead := make(chan struct{})
	go func() {
		defer close(progressRead)
		defer func() { _ = progress.Close() }()
		watchFFmpegProgress(progress, func() { close(live) })
	}()
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		<-progressRead
		done <- err
	}()
	return cmd, live, done, nil
}

// stopFFmpeg ends a recording with SIGINT, which lets ffmpeg finish the mp4.
// ffmpeg then exits 255; any other failure may have left the mp4 unfinished.
func stopFFmpeg(cmd *exec.Cmd, live <-chan struct{}, done <-chan error, mjpegURL string) error {
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		_ = cmd.Process.Kill()
	}
	var exitErr error
	select {
	case exitErr = <-done:
	case <-time.After(recordingStopTimeout):
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("ffmpeg did not stop within %s and was killed", recordingStopTimeout)
	}
	if !ffmpegHasFrame(live) {
		return fmt.Errorf("ffmpeg recorded no frames from %s", mjpegURL)
	}
	var exit *exec.ExitError
	if exitErr != nil && (!errors.As(exitErr, &exit) || exit.ExitCode() != 255) {
		return fmt.Errorf("ffmpeg failed while finishing the recording: %w", exitErr)
	}
	return nil
}

// watchFFmpegProgress reads ffmpeg's -progress output to its end, so ffmpeg
// never blocks on the pipe, and calls onFirstFrame once a frame is encoded.
func watchFFmpegProgress(progress io.Reader, onFirstFrame func()) {
	seen := false
	scanner := bufio.NewScanner(progress)
	for scanner.Scan() {
		frames, ok := strings.CutPrefix(scanner.Text(), "frame=")
		if n, err := strconv.Atoi(frames); ok && err == nil && n > 0 && !seen {
			seen = true
			onFirstFrame()
		}
	}
	_, _ = io.Copy(io.Discard, progress)
}
