package devices

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/rpc"
	"github.com/mobile-next/mobilecli/internal/utils"
)

const artifactsHost = "mobilenexthq-artifacts.s3.us-west-2.amazonaws.com"

type params map[string]any

type RemoteDevice struct {
	deviceID   string
	name       string
	platform   string
	deviceType string
	version    string
	state      string
	model      string
	token      string
}

func NewRemoteDevice(info DeviceInfo, token string) *RemoteDevice {
	devType := info.Type
	if devType == "" {
		devType = "remote"
	}

	return &RemoteDevice{
		deviceID:   info.ID,
		name:       info.Name,
		platform:   info.Platform,
		deviceType: devType,
		version:    info.Version,
		state:      info.State,
		model:      info.Model,
		token:      token,
	}
}

func (r *RemoteDevice) ID() string         { return r.deviceID }
func (r *RemoteDevice) Name() string       { return r.name }
func (r *RemoteDevice) Platform() string   { return r.platform }
func (r *RemoteDevice) DeviceType() string { return r.deviceType }
func (r *RemoteDevice) Version() string    { return r.version }
func (r *RemoteDevice) State() string      { return r.state }

func (r *RemoteDevice) StartAgent(config StartAgentConfig) error {
	return nil
}

func (r *RemoteDevice) callRPC(method string, params params) (any, error) {
	var result any
	if err := rpc.Call(r.token, method, params, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func rpcCall[T any](r *RemoteDevice, method string, extra params) (T, error) {
	p := params{"deviceId": r.deviceID}
	for k, v := range extra {
		p[k] = v
	}
	result, err := r.callRPC(method, p)
	var zero T
	if err != nil {
		return zero, err
	}
	var out T
	if err := rpc.Remarshal(result, &out); err != nil {
		return zero, err
	}
	return out, nil
}

func (r *RemoteDevice) fireRPC(method string, extra params) error {
	p := params{"deviceId": r.deviceID}
	for k, v := range extra {
		p[k] = v
	}
	_, err := r.callRPC(method, p)
	return err
}

func (r *RemoteDevice) TakeScreenshot(opts ScreenshotOptions) ([]byte, error) {
	p := params{}
	if opts.Format != "" {
		p["format"] = opts.Format
	}
	if opts.Quality > 0 {
		p["quality"] = opts.Quality
	}
	if opts.Scale > 0 && opts.Scale != 1.0 {
		p["scale"] = opts.Scale
	}
	if opts.MaxSize > 0 {
		p["maxSize"] = opts.MaxSize
	}
	if opts.Clip != nil {
		p["clip"] = opts.Clip
	}
	resp, err := rpcCall[struct {
		Data string `json:"data"`
	}](r, "device.screenshot", p)
	if err != nil {
		return nil, err
	}

	data := resp.Data
	if strings.HasPrefix(data, "data:") {
		if idx := strings.Index(data, ","); idx != -1 {
			data = data[idx+1:]
		}
	}

	return base64.StdEncoding.DecodeString(data)
}

func (r *RemoteDevice) Tap(x, y int) error {
	return r.fireRPC("device.io.tap", params{"x": x, "y": y})
}

func (r *RemoteDevice) LongPress(x, y, duration int) error {
	return r.fireRPC("device.io.longpress", params{"x": x, "y": y, "duration": duration})
}

// SetPickerValue forwards to the fleet's mobilecli; a fleet without it answers
// "method not found", and an Android device on it answers that it has no picker wheels
func (r *RemoteDevice) SetPickerValue(x, y int, value string) error {
	p := params{"deviceId": r.deviceID, "x": x, "y": y, "value": value}
	return rpc.CallWithTimeout(r.token, "device.io.picker.set", p, nil, remotePickerTimeout)
}

// remotePickerTimeout covers the fleet starting the agent first (20s and more) and then
// stepping a long wheel (25s)
const remotePickerTimeout = 75 * time.Second

func (r *RemoteDevice) Swipe(x1, y1, x2, y2, duration int) error {
	p := params{"x1": x1, "y1": y1, "x2": x2, "y2": y2}
	if duration > 0 {
		p["duration"] = duration
	}

	return r.fireRPC("device.io.swipe", p)
}

func (r *RemoteDevice) GetClipboard() (string, error) {
	resp, err := rpcCall[struct {
		Text string `json:"text"`
	}](r, "device.clipboard.get", params{})
	if err != nil {
		return "", err
	}

	return resp.Text, nil
}

func (r *RemoteDevice) SetClipboard(text string) error {
	return r.fireRPC("device.clipboard.set", params{"text": text})
}

func (r *RemoteDevice) Gesture(actions []devicekit.TapAction) error {
	return r.fireRPC("device.io.gesture", params{"actions": actions})
}

func (r *RemoteDevice) SendKeys(text string, opts TextOptions) error {
	p := textRPCParams(text, opts)
	p["deviceId"] = r.deviceID
	return rpc.CallWithTimeout(r.token, "device.io.text", p, nil, remoteTextTimeout(text, opts, false))
}

func (r *RemoteDevice) PressKeys(combos []KeyCombo) error {
	keys := make([]string, len(combos))
	for i, combo := range combos {
		keys[i] = strings.Join(append(append([]string{}, combo.Modifiers...), combo.Key), "+")
	}
	return r.fireRPC("device.io.keys", params{"keys": keys})
}

func (r *RemoteDevice) Fill(text string, opts TextOptions) error {
	p := textRPCParams(text, opts)
	p["deviceId"] = r.deviceID
	return rpc.CallWithTimeout(r.token, "device.io.fill", p, nil, remoteTextTimeout(text, opts, true))
}

// remoteAgentStartTimeout covers the fleet starting the agent before it types,
// which can take half a minute
const remoteAgentStartTimeout = 30 * time.Second

// remoteTextTimeout waits as long as the remote side may take to type the text:
// the fleet may start the agent first, a fill clears the field before it types,
// and slow typing gets the time the agent client gives it. It is never shorter
// than rpc.RPCTimeout.
func remoteTextTimeout(text string, opts TextOptions, clearsFirst bool) time.Duration {
	timeout := remoteAgentStartTimeout + devicekit.SendKeysTimeout(text, opts.TypingFrequency)
	if clearsFirst {
		timeout += devicekit.PressKeysTimeout(1)
	}
	if timeout < rpc.RPCTimeout {
		timeout = rpc.RPCTimeout
	}
	return timeout
}

func textRPCParams(text string, opts TextOptions) params {
	p := params{"text": text}
	if opts.TypingFrequency > 0 {
		p["typingFrequency"] = opts.TypingFrequency
	}
	return p
}

func (r *RemoteDevice) PressButton(key string) error {
	return r.fireRPC("device.io.button", params{"button": key})
}

func (r *RemoteDevice) OpenURL(url string) error {
	return r.fireRPC("device.url", params{"url": url})
}

func (r *RemoteDevice) LaunchApp(bundleID string, opts LaunchOptions) error {
	p := params{"bundleId": bundleID}
	if len(opts.Locales) > 0 {
		p["locales"] = opts.Locales
	}
	if opts.Activity != "" {
		p["activity"] = opts.Activity
	}
	if len(opts.Arguments) > 0 {
		p["args"] = opts.Arguments
	}
	if len(opts.Env) > 0 {
		p["env"] = opts.Env
	}
	return r.fireRPC("device.apps.launch", p)
}

func (r *RemoteDevice) TerminateApp(bundleID string) error {
	return r.fireRPC("device.apps.terminate", params{"bundleId": bundleID})
}

func (r *RemoteDevice) Boot(_ BootOptions) error {
	return r.fireRPC("device.boot", params{})
}

func (r *RemoteDevice) Shutdown() error {
	return r.fireRPC("device.shutdown", params{})
}

func (r *RemoteDevice) Reboot() error {
	return r.fireRPC("device.reboot", params{})
}

func (r *RemoteDevice) IsKeyboardVisible() (bool, error) {
	result, err := rpcCall[keyboardStatusResult](r, "device.io.keyboard.status", nil)
	return result.Visible, err
}

func (r *RemoteDevice) HideKeyboard() (bool, error) {
	result, err := rpcCall[keyboardHideResult](r, "device.io.keyboard.hide", nil)
	return result.Dismissed, err
}

func (r *RemoteDevice) GetOrientation() (string, error) {
	resp, err := rpcCall[struct {
		Orientation string `json:"orientation"`
	}](r, "device.io.orientation.get", params{})
	if err != nil {
		return "", err
	}
	return resp.Orientation, nil
}

func (r *RemoteDevice) SetOrientation(orientation string) error {
	return r.fireRPC("device.io.orientation.set", params{"orientation": orientation})
}

func (r *RemoteDevice) SetAppearance(appearance string) error {
	return r.fireRPC("device.settings.apply", params{"appearance": appearance})
}

// The VoiceOver methods forward to the fleet's mobilecli, which drives the
// device's agent; a fleet without them answers "method not found".

func (r *RemoteDevice) GetVoiceOver() (bool, error) {
	resp, err := rpcCall[struct {
		Enabled bool `json:"enabled"`
	}](r, "device.voiceover.get", params{})
	return resp.Enabled, err
}

func (r *RemoteDevice) SetVoiceOver(enabled bool) error {
	return r.fireRPC("device.voiceover.set", params{"enabled": enabled})
}

func (r *RemoteDevice) VoiceOverSpeech() (string, error) {
	return r.voiceOverUtterance("device.voiceover.speech", params{})
}

func (r *RemoteDevice) MoveVoiceOver(direction string) (string, error) {
	return r.voiceOverUtterance("device.voiceover.move", params{"direction": direction})
}

func (r *RemoteDevice) voiceOverUtterance(method string, extra params) (string, error) {
	resp, err := rpcCall[struct {
		Utterance string `json:"utterance"`
	}](r, method, extra)
	return resp.Utterance, err
}

func (r *RemoteDevice) Info() (*FullDeviceInfo, error) {
	return rpcCall[*FullDeviceInfo](r, "device.info", params{})
}

func (r *RemoteDevice) ListApps(onlyLaunchable bool) ([]InstalledAppInfo, error) {
	return rpcCall[[]InstalledAppInfo](r, "device.apps.list", params{})
}

func (r *RemoteDevice) GetForegroundApp() (*ForegroundAppInfo, error) {
	return rpcCall[*ForegroundAppInfo](r, "device.apps.foreground", params{})
}

func (r *RemoteDevice) DumpSource(opts DumpOptions) ([]ScreenElement, error) {
	resp, err := rpcCall[struct {
		Elements []ScreenElement `json:"elements"`
	}](r, "device.dump.ui", params{"full": opts.Full})
	if err != nil {
		return nil, err
	}
	return resp.Elements, nil
}

func (r *RemoteDevice) DumpSourceRaw(opts DumpOptions) (any, error) {
	resp, err := rpcCall[struct {
		RawData any `json:"rawData"`
	}](r, "device.dump.ui", params{"format": "raw", "full": opts.Full})
	if err != nil {
		return nil, err
	}
	return resp.RawData, nil
}

type uploadResult struct {
	UploadID  string `json:"uploadId"`
	UploadURL string `json:"uploadUrl"`
}

var sanitizeRe = regexp.MustCompile(`[^0-9a-zA-Z_.]`)

func sanitizeFilename(name string) string {
	return sanitizeRe.ReplaceAllString(name, "_")
}

var uploadHTTPClient = &http.Client{Timeout: 5 * time.Minute}

func uploadFileToURL(filePath, uploadURL string) error {
	u, err := url.Parse(uploadURL)
	if err != nil {
		return fmt.Errorf("invalid upload URL: %w", err)
	}
	if u.Scheme != "https" || u.Hostname() != artifactsHost {
		return fmt.Errorf("upload URL must be https://%s/..., got: %s", artifactsHost, uploadURL)
	}

	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("failed to stat file: %w", err)
	}

	sizeMB := float64(fi.Size()) / (1024 * 1024)
	utils.Verbose("upload started, file size: %.2f MB", sizeMB)

	start := time.Now()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, u.String(), f)
	if err != nil {
		return fmt.Errorf("failed to create upload request: %w", err)
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := uploadHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to upload file: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upload failed with status %d", resp.StatusCode)
	}

	elapsed := time.Since(start).Seconds()
	speedMB := sizeMB / elapsed
	utils.Verbose("upload completed in %.1f seconds, speed: %.3f MB/sec", elapsed, speedMB)

	return nil
}

func httpGet(u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

func downloadFile(downloadURL, outputPath string, cb *ScreenRecordCallbacks) error {
	parsed, err := url.Parse(downloadURL)
	if err != nil {
		return fmt.Errorf("invalid download URL: %w", err)
	}

	if parsed.Scheme != "https" || parsed.Hostname() != artifactsHost {
		return fmt.Errorf("download URL must be https://%s/..., got: %s", artifactsHost, downloadURL)
	}

	utils.Verbose("downloading from %v", parsed)
	resp, err := httpGet(parsed.String())
	if err != nil {
		return fmt.Errorf("HTTP GET failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	f, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create output file: %w", err)
	}
	defer func() { _ = f.Close() }()

	deadline := time.NewTimer(1 * time.Minute)
	var onProgress func(float64, float64)
	if cb != nil {
		onProgress = cb.OnDownloadProgress
	}
	pr := &progressReader{
		reader:     resp.Body,
		total:      resp.ContentLength,
		onProgress: onProgress,
		deadline:   deadline,
	}
	var body io.Reader = pr

	start := time.Now()
	written, err := io.Copy(f, body)
	deadline.Stop()
	err = errors.Join(err, f.Close())
	if err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}

	// report final progress to ensure 100% is shown
	if onProgress != nil && resp.ContentLength > 0 {
		totalMB := float64(resp.ContentLength) / (1024 * 1024)
		onProgress(totalMB, totalMB)
	}

	if cb != nil && cb.OnDownloaded != nil {
		elapsed := time.Since(start).Seconds()
		if elapsed > 0 {
			writtenMB := float64(written) / (1024 * 1024)
			cb.OnDownloaded(writtenMB / elapsed)
		}
	}

	return nil
}

func (r *RemoteDevice) InstallApp(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat file: %w", err)
	}

	filename := sanitizeFilename(filepath.Base(path))

	result, err := r.callRPC("uploads.create", params{
		"filename": filename,
		"filesize": fi.Size(),
	})
	if err != nil {
		return fmt.Errorf("failed to request upload url: %w", err)
	}

	var upload uploadResult
	if err := rpc.Remarshal(result, &upload); err != nil {
		return err
	}

	if err := uploadFileToURL(path, upload.UploadURL); err != nil {
		return err
	}

	return r.fireRPC("device.apps.install", params{"uploadId": upload.UploadID})
}

func (r *RemoteDevice) UninstallApp(packageName string) (*InstalledAppInfo, error) {
	return nil, fmt.Errorf("uninstall app is not supported on remote devices")
}

func (r *RemoteDevice) ClearApp(bundleID string) error {
	return r.fireRPC("device.apps.clear", params{"bundleId": bundleID})
}

func (r *RemoteDevice) SetAppLinksApproval(bundleID string, approval AppLinksApproval) error {
	return r.fireRPC("device.apps.permissions.links", params{"bundleId": bundleID, "domains": approval.String()})
}

// ScreenRecordCallbacks provides optional progress callbacks for screen recording
type ScreenRecordCallbacks struct {
	OnRecordingEnded   func()
	OnDownloadProgress func(downloadedMB, totalMB float64)
	OnDownloaded       func(speedMBps float64)
}

type progressReader struct {
	reader     io.Reader
	total      int64
	read       int64
	onProgress func(readMB, totalMB float64)
	lastReport time.Time
	deadline   *time.Timer
}

func (pr *progressReader) Read(p []byte) (int, error) {
	if pr.deadline != nil {
		// read with a deadline: fail if no data arrives within the timeout
		type readResult struct {
			n   int
			err error
		}
		ch := make(chan readResult, 1)
		go func() {
			n, err := pr.reader.Read(p)
			ch <- readResult{n, err}
		}()
		select {
		case res := <-ch:
			if res.n > 0 {
				pr.deadline.Reset(1 * time.Minute)
			}
			pr.updateProgress(res.n)
			return res.n, res.err
		case <-pr.deadline.C:
			return 0, fmt.Errorf("download stalled for over 1 minute")
		}
	}

	n, err := pr.reader.Read(p)
	pr.updateProgress(n)
	return n, err
}

func (pr *progressReader) updateProgress(n int) {
	pr.read += int64(n)
	if pr.onProgress != nil && time.Since(pr.lastReport) >= 100*time.Millisecond {
		pr.lastReport = time.Now()
		readMB := float64(pr.read) / (1024 * 1024)
		totalMB := float64(pr.total) / (1024 * 1024)
		pr.onProgress(readMB, totalMB)
	}
}

func (r *RemoteDevice) ScreenRecord(outputPath string, timeLimit int, stopChan <-chan struct{}, cb *ScreenRecordCallbacks) error {
	started, err := rpcCall[struct {
		Status      string `json:"status"`
		Output      string `json:"output"`
		RecordingID string `json:"recordingId"`
	}](r, "device.screenrecord", params{
		"output":    outputPath,
		"timeLimit": timeLimit,
	})
	if err != nil {
		return err
	}

	if stopChan == nil {
		stopChan = make(chan struct{})
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	if timeLimit > 0 {
		timer := time.NewTimer(time.Duration(timeLimit) * time.Second)
		select {
		case <-sigChan:
		case <-stopChan:
		case <-timer.C:
		}
		timer.Stop()
	} else {
		select {
		case <-sigChan:
		case <-stopChan:
		}
	}

	signal.Stop(sigChan)
	close(sigChan)

	if cb != nil && cb.OnRecordingEnded != nil {
		cb.OnRecordingEnded()
	}

	stopResult, err := rpcCall[struct {
		Status   string `json:"status"`
		Duration int    `json:"duration"`
		URL      string `json:"url"`
	}](r, "device.screenrecord.stop", recordingStopParams(started.RecordingID))
	if err != nil {
		return err
	}

	if stopResult.URL != "" {
		err = downloadFile(stopResult.URL, outputPath, cb)
		if err != nil {
			return fmt.Errorf("failed to download recording: %w", err)
		}
	}

	return nil
}

// recordingStopParams stops only this recording when the remote named it;
// remotes that predate recording ids get a plain stop.
func recordingStopParams(recordingID string) params {
	if recordingID == "" {
		return params{}
	}
	return params{"recordingId": recordingID}
}

func (r *RemoteDevice) StartScreenCapture(config ScreenCaptureConfig) error {
	return fmt.Errorf("screen capture is not supported on remote devices")
}

func (r *RemoteDevice) ListCrashReports() ([]CrashReport, error) {
	return rpcCall[[]CrashReport](r, "device.crashes.list", params{})
}

func (r *RemoteDevice) GetCrashReport(id string) ([]byte, error) {
	type crashGetResult struct {
		Content string `json:"content"`
	}
	result, err := rpcCall[crashGetResult](r, "device.crashes.get", params{"id": id})
	if err != nil {
		return nil, err
	}
	return []byte(result.Content), nil
}

func (r *RemoteDevice) StreamLogs(ctx context.Context, onLog func(LogEntry) bool) error {
	return fmt.Errorf("device logs not yet supported for remote devices")
}
