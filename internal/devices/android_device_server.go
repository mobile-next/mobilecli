package devices

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mobile-next/mobilecli/internal/agentassets"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// dumpUiParams is what DeviceServer's device.dump.ui reads.
type dumpUiParams struct {
	WaitUntilIdle int  `json:"waitUntilIdle"`
	Full          bool `json:"full"`
}

// deviceServerClass is the persistent on-device server (agents/android/java/DeviceServer.java).
const deviceServerClass = "com.mobilenext.mobilecli.DeviceServer"

// deviceServerKillCommand stops the server and whatever older mobilecli
// versions left holding the UiAutomation (the UiDumpServer and the devicekit
// instrumentation). Killing the server also drops any mock-location test
// providers it held, so the mock_location appop granted for them goes back too.
const deviceServerKillCommand = "pkill -f '[D]eviceServer'; pkill -f '[U]iDumpServer'; pkill -f 'com.mobilenext.[d]evicekit'; " +
	"appops set " + shellPackage + " android:mock_location default; true"

// deviceServerTarget is the localabstract socket DeviceServer binds once
// launched. Reusing one persistent process avoids paying process-fork and
// UiAutomation-connect cost on every call.
const deviceServerTarget = "localabstract:mobilecli-server"

// deviceServerTCPPortEnv makes DeviceServer listen on this TCP port on the
// device's loopback instead, reached with `adb forward tcp:N tcp:<port>`: some
// adb servers forward only to TCP ports, such as AWS Device Farm's Device Connect.
const deviceServerTCPPortEnv = "MOBILECLI_DEVICE_SERVER_TCP_PORT"

// dumpUiWaitUntilIdleMs is how long a dump waits for the UI to settle.
const dumpUiWaitUntilIdleMs = 2000

// deviceServerIdleTimeoutEnv overrides how long a DeviceServer nobody talks to
// stays up before it exits on its own (a Go duration, e.g. "5m").
const deviceServerIdleTimeoutEnv = "MOBILECLI_DEVICE_SERVER_IDLE_TIMEOUT"

// defaultDeviceServerIdleTimeout matches the daemon's own idle timeout: as long
// as the daemon is being used, the server stays warm.
const defaultDeviceServerIdleTimeout = 30 * time.Minute

// deviceServerVersionTimeout bounds each call that tells a DeviceServer from
// anything else answering on its port: device.version, or the token proof on a
// TCP port. A forward that carries every connection over a network to the
// device, as AWS Device Farm's Device Connect does, needs a few hundred
// milliseconds for one answer.
const deviceServerVersionTimeout = 2 * time.Second

// deviceServerChallengeHeader carries a random challenge. A DeviceServer started
// with a token answers it with deviceServerProof(token, challenge), so it can
// show that it holds the token before the host sends it.
const deviceServerChallengeHeader = "X-Mobilecli-Challenge"

// deviceServerTokenHeader carries the token a DeviceServer on a TCP port
// requires. It goes out only on a connection where the server has just proved
// that it holds the token.
const deviceServerTokenHeader = "X-Mobilecli-Token"

// deviceServerProofLimit caps the whole answer, head included, of a server that
// has not yet proved that it holds the token. A proof is far smaller, and
// whatever listens on the port could answer with any amount.
const deviceServerProofLimit = 4 << 10

// deviceServerStopTimeout bounds stopping a DeviceServer, adb commands
// included, and removing a forward: a device that stopped answering must not
// hold up the daemon's shutdown, a failed start, or the other devices waiting
// their turn behind it.
const deviceServerStopTimeout = 5 * time.Second

// deviceServersInUse remembers every device whose DeviceServer this process
// has talked to. While a server runs it holds the device's only UiAutomation
// and every other UiAutomator client is killed, so the daemon stops these on
// its way out instead of leaving them behind.
var deviceServersInUse = struct {
	sync.Mutex
	devices map[string]*AndroidDevice
}{devices: map[string]*AndroidDevice{}}

func deviceServerIdleTimeout() time.Duration {
	value := os.Getenv(deviceServerIdleTimeoutEnv)
	if value == "" {
		return defaultDeviceServerIdleTimeout
	}
	timeout, err := time.ParseDuration(value)
	if err != nil || timeout <= 0 {
		utils.Verbose("ignoring %s=%q: not a positive duration", deviceServerIdleTimeoutEnv, value)
		return defaultDeviceServerIdleTimeout
	}
	return timeout
}

// deviceServerTCPPort returns the port deviceServerTCPPortEnv sets, or 0 for
// the localabstract socket when it is unset or not a TCP port.
func deviceServerTCPPort() int {
	value := os.Getenv(deviceServerTCPPortEnv)
	if value == "" {
		return 0
	}
	port, err := strconv.Atoi(value)
	if err != nil || port <= 0 || port > 65535 {
		utils.Verbose("ignoring %s=%q: not a TCP port", deviceServerTCPPortEnv, value)
		return 0
	}
	return port
}

// deviceServerForwardTarget is what the host forward points at on the device:
// the TCP port deviceServerTCPPortEnv sets, else the localabstract socket.
func deviceServerForwardTarget() string {
	if port := deviceServerTCPPort(); port != 0 {
		return fmt.Sprintf("tcp:%d", port)
	}
	return deviceServerTarget
}

// deviceServerLaunchArgs returns the extra DeviceServer arguments for a TCP
// port, with a fresh token the server then requires on every request: any app
// on the device can reach a port on its loopback, unlike the localabstract
// socket. Only shell and root see the token on the server's command line.
func deviceServerLaunchArgs() (args, token string) {
	port := deviceServerTCPPort()
	if port == 0 {
		return "", ""
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // crypto/rand never fails on supported platforms
	token = hex.EncodeToString(raw)
	return fmt.Sprintf(" --tcp-port=%d --token=%s", port, token), token
}

func rememberDeviceServerInUse(d *AndroidDevice) {
	deviceServersInUse.Lock()
	defer deviceServersInUse.Unlock()
	deviceServersInUse.devices[d.getAdbIdentifier()] = d
}

// StopDeviceServersInUse stops the DeviceServer on every device this process
// has used one on, giving the devices' UiAutomation back to other tools. The
// daemon runs it when it shuts down.
func StopDeviceServersInUse() error {
	deviceServersInUse.Lock()
	servers := deviceServersInUse.devices
	deviceServersInUse.devices = map[string]*AndroidDevice{}
	deviceServersInUse.Unlock()

	var errs []error
	for _, d := range servers {
		if err := d.stopDeviceServer(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.getAdbIdentifier(), err))
		}
	}
	return errors.Join(errs...)
}

// stopDeviceServer kills the server on the device and waits for it to be gone,
// so a caller that stops the daemon can hand the device to another UI tool
// right away. The forward and the remembered port go with it.
func (d *AndroidDevice) stopDeviceServer() error {
	utils.Verbose("stopping device server on %s", d.getAdbIdentifier())
	if err := d.killDeviceServer(); err != nil {
		return err
	}

	d.serverMu.Lock()
	defer d.serverMu.Unlock()
	if d.serverPort != 0 {
		d.removeForward(d.serverPort)
		d.serverPort = 0
	}
	return nil
}

// killDeviceServer kills the server on the device and waits, within
// deviceServerStopTimeout, until it is gone.
func (d *AndroidDevice) killDeviceServer() error {
	ctx, cancel := context.WithTimeout(context.Background(), deviceServerStopTimeout)
	defer cancel()

	if out, err := d.runAdbCommandContext(ctx, "shell", deviceServerKillCommand); err != nil {
		return fmt.Errorf("stop device server: %s: %w", strings.TrimSpace(string(out)), err)
	}

	for {
		running, err := d.isDeviceServerProcessRunning(ctx)
		if err != nil {
			return fmt.Errorf("device server still running %s after being told to stop", deviceServerStopTimeout)
		}
		if !running {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// isDeviceServerProcessRunning asks the device shell; the bracket keeps pgrep
// from matching its own command line. pgrep exits 1 when nothing matches, so
// only a context that ran out is reported as an error.
func (d *AndroidDevice) isDeviceServerProcessRunning(ctx context.Context) (bool, error) {
	_, err := d.runAdbCommandContext(ctx, "shell", "pgrep -f '[c]om.mobilenext.mobilecli.DeviceServer'")
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return err == nil, nil
}

// ensureDeviceServerReady returns the port of a DeviceServer that is running,
// forwarded and built from this binary's dex, starting it if needed.
//
// The port is remembered for the lifetime of the device: checking it costs an
// `adb forward --list` process plus two round trips, which is more than most
// calls it guards. serverRequest drops it and comes back here if the server
// turns out to be gone.
func (d *AndroidDevice) ensureDeviceServerReady() (int, string, error) {
	d.serverMu.Lock()
	defer d.serverMu.Unlock()

	if d.serverPort != 0 {
		return d.serverPort, d.serverToken, nil
	}

	port, token, err := d.startDeviceServer()
	if err != nil {
		return 0, "", err
	}
	d.serverPort, d.serverToken = port, token
	rememberDeviceServerInUse(d)
	return port, token, nil
}

// forgetDeviceServer drops the remembered port, so the next call checks the
// server again and restarts it if it is really gone.
func (d *AndroidDevice) forgetDeviceServer() {
	d.serverMu.Lock()
	defer d.serverMu.Unlock()
	d.serverPort = 0
}

// startDeviceServer finds or launches the DeviceServer and returns its host
// port and the token it requires (none on the localabstract socket), reusing an
// existing forward when possible. It's launched detached
// (nohup + &) on the device shell so it outlives this CLI invocation and keeps
// serving subsequent mobilecli calls.
func (d *AndroidDevice) startDeviceServer() (int, string, error) {
	target := deviceServerForwardTarget()
	if port := d.findForward(target); port != 0 {
		// a server this daemon did not start has a token it does not know, so it is restarted
		if deviceServerIsOurs(port, d.serverToken, deviceServerVersionTimeout) {
			return port, d.serverToken, nil
		}
		utils.Verbose("no device server of this mobilecli build answers on port %d, restarting it", port)
		d.removeForward(port)
	}

	if err := d.pushTempFile(agentassets.AndroidMobilecliDEX, androidDexPath); err != nil {
		return 0, "", fmt.Errorf("push .dex: %w", err)
	}

	// Only one UiAutomation may be registered system-wide: a stale server (or the
	// legacy devicekit instrumentation from older mobilecli versions) would block
	// the new one from connecting, so clear both first. This runs as its own adb
	// shell so pkill -f can't match the launch command line below (or itself).
	_, _ = d.runAdbCommand("shell", deviceServerKillCommand)

	// nohup+& detaches the server from this adb shell session so it survives
	// after this command returns. The server exits by itself once idle, so a
	// daemon that dies without stopping it does not leave it behind for good.
	launchArgs, token := deviceServerLaunchArgs()
	launchCmd := fmt.Sprintf("CLASSPATH=%s nohup app_process / %s --idle-timeout-ms=%d%s >/dev/null 2>&1 &",
		androidDexPath, deviceServerClass, deviceServerIdleTimeout().Milliseconds(), launchArgs)
	if out, err := d.runAdbCommand("shell", launchCmd); err != nil {
		return 0, "", fmt.Errorf("launch device server: %s: %w", strings.TrimSpace(string(out)), err)
	}

	// A server this host cannot reach is killed: left running, it would hold the
	// device's only UiAutomation for its idle timeout and kill the uiautomator
	// dump the caller falls back to.
	port, err := d.addForward(target)
	if err != nil {
		return 0, "", errors.Join(err, d.killDeviceServer())
	}

	if err := waitForDeviceServer(port, token, 5*time.Second); err != nil {
		d.removeForward(port)
		return 0, "", errors.Join(err, d.killDeviceServer())
	}
	return port, token, nil
}

// waitForDeviceServer returns once the DeviceServer started with token answers
// on port, as deviceServerIsOurs tells, or an error once timeout has passed. No
// check runs past the deadline: each gets at most the time left, and a server
// that answers after the deadline is not taken.
func waitForDeviceServer(port int, token string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("device server did not start within %s on port %d", timeout, port)
		}
		if deviceServerIsOurs(port, token, min(remaining, deviceServerVersionTimeout)) && time.Now().Before(deadline) {
			return nil
		}
		time.Sleep(min(100*time.Millisecond, time.Until(deadline)))
	}
}

// addForward creates a host TCP forward to target (e.g.
// "localabstract:devicekit") on a freshly assigned local port and returns it.
func (d *AndroidDevice) addForward(target string) (int, error) {
	return forwardOnFreePort(d.runAdbCommand, target)
}

// forwardAttempts bounds the retries when adb can't bind the port we picked.
const forwardAttempts = 3

// adbPortTakenMessage is what adb prints when the local port of a forward is in use.
const adbPortTakenMessage = "cannot bind"

// forwardOnFreePort forwards a free local port to target and returns the port. The port
// was free when we probed it, but adb binds it a moment later and, with a remote adb
// server, on another host, so a taken port is retried on a new one.
func forwardOnFreePort(runAdb func(args ...string) ([]byte, error), target string) (int, error) {
	var lastErr error
	for attempt := 0; attempt < forwardAttempts; attempt++ {
		args, port, err := forwardArgs(target)
		if err != nil {
			return 0, err
		}

		out, err := runAdb(args...)
		if err == nil {
			return port, nil
		}

		lastErr = fmt.Errorf("adb forward: %s: %w", strings.TrimSpace(string(out)), err)
		if !strings.Contains(string(out), adbPortTakenMessage) {
			return 0, lastErr
		}
	}
	return 0, lastErr
}

// forwardArgs builds the adb arguments for a forward to target on a free local port that
// we pick. "tcp:0" would let adb pick, but that only works when the adb server runs on this
// machine. With a remote adb server the port adb reports is opened on the other host, and
// tooling that tunnels forwarded ports by their number has no number to tunnel, so every
// agent behind such a forward looks dead.
func forwardArgs(target string) ([]string, int, error) {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, fmt.Errorf("find a free local port: %w", err)
	}
	addr, isTCP := listener.Addr().(*net.TCPAddr)
	closeErr := listener.Close()
	if !isTCP {
		return nil, 0, fmt.Errorf("find a free local port: unexpected address %v", listener.Addr())
	}
	port := addr.Port
	if closeErr != nil {
		return nil, 0, fmt.Errorf("release local port %d: %w", port, closeErr)
	}
	return []string{"forward", fmt.Sprintf("tcp:%d", port), target}, port, nil
}

// removeForward tears down a host TCP forward created by this device, best
// effort and within deviceServerStopTimeout — used to avoid leaking a forward
// when the server it points at never became ready.
func (d *AndroidDevice) removeForward(port int) {
	ctx, cancel := context.WithTimeout(context.Background(), deviceServerStopTimeout)
	defer cancel()
	if _, err := d.runAdbCommandContext(ctx, "forward", "--remove", fmt.Sprintf("tcp:%d", port)); err != nil {
		utils.Verbose("failed to remove stale forward on port %d: %v", port, err)
	}
}

// deviceServerIsOurs reports whether this host may send its requests to the
// server answering on port. On a TCP port that is only the server started with
// token, and it has to prove that it holds the token before the token is sent:
// any app on the device can listen on that port before DeviceServer does, and
// the dex hash is public. On the localabstract socket it is a server built from
// this binary's dex. The check gives up after timeout.
func deviceServerIsOurs(port int, token string, timeout time.Duration) bool {
	if deviceServerTCPPort() == 0 {
		return deviceServerMatchesEmbeddedDex(port, timeout)
	}
	return token != "" && deviceServerProvesToken(port, token, timeout)
}

// deviceServerProvesToken reports whether the server on port proves, within
// timeout, that it holds token. The token is not sent.
func deviceServerProvesToken(port int, token string, timeout time.Duration) bool {
	conn, _, err := dialDeviceServer(port, token, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// deviceServerCall sends a JSON-RPC call to the DeviceServer on a TCP port, with
// token, on a connection where the server has first proved that it holds token.
// An app that listens on the port before DeviceServer does, or once it has gone,
// gets neither the token nor the call.
func deviceServerCall(port int, token, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	payload, err := json.Marshal(jsonRPCRequest{JSONRPC: jsonRPCVersion, ID: "1", Method: method, Params: params})
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	start := time.Now()
	defer func() {
		utils.Verbose("deviceServerCall method=%s payloadBytes=%d elapsed=%s", method, len(payload), time.Since(start))
	}()

	conn, reader, err := dialDeviceServer(port, token, timeout)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	data, err := deviceServerExchange(conn, reader, port, deviceServerTokenHeader, token, payload)
	if err != nil {
		return nil, deviceServerCallError(port, timeout, method, err)
	}
	return parseAgentResponse(data)
}

// deviceServerCallError reports a call that went out and got no full answer. It
// may have run on the device, so it is never an unreachable server: serverRequest
// would send it again and repeat a tap or a line of text.
func deviceServerCallError(port int, timeout time.Duration, method string, err error) error {
	if netErr := net.Error(nil); errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w on port %d after %s: %v", errAgentTimedOut, port, timeout, err)
	}
	return fmt.Errorf("device server on port %d gave no full answer to %s, which may have run: %v", port, method, err)
}

// dialDeviceServer connects to the DeviceServer on a TCP port and has it prove,
// on that connection, that it holds token. The token and one request may then
// go out on the connection, and reader reads the answer. Everything has to be
// done within timeout.
func dialDeviceServer(port int, token string, timeout time.Duration) (net.Conn, *bufio.Reader, error) {
	deadline := time.Now().Add(timeout)
	conn, err := (&net.Dialer{Deadline: deadline}).DialContext(context.Background(), "tcp", fmt.Sprintf("localhost:%d", port))
	if err != nil {
		return nil, nil, agentTransportError(port, timeout, err)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, nil, agentTransportError(port, timeout, err)
	}

	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // crypto/rand never fails on supported platforms
	challenge := hex.EncodeToString(raw)
	// nothing goes out after the challenge before the proof is checked, so the
	// limited reader never holds bytes that belong to the call's answer
	proofReader := bufio.NewReader(&io.LimitedReader{R: conn, N: deviceServerProofLimit})
	data, err := deviceServerExchange(conn, proofReader, port, deviceServerChallengeHeader, challenge, nil)
	if err != nil {
		err = agentTransportError(port, timeout, err)
	} else if !deviceServerProofMatches(data, token, challenge) {
		err = fmt.Errorf("%w on port %d: the server there did not prove that it holds the token", errAgentUnreachable, port)
	}
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, bufio.NewReader(conn), nil
}

// deviceServerExchange sends one request on conn, with header set to value and
// payload as its body, and returns the body of the response that reader reads
// back from conn.
func deviceServerExchange(conn net.Conn, reader *bufio.Reader, port int, header, value string, payload []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, fmt.Sprintf("http://localhost:%d/", port), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(header, value)
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(resp.Body)
}

// deviceServerProofMatches reports whether data is a JSON-RPC result carrying
// deviceServerProof(token, challenge).
func deviceServerProofMatches(data []byte, token, challenge string) bool {
	result, err := parseAgentResponse(data)
	if err != nil {
		return false
	}
	var answer struct {
		Proof string `json:"proof"`
	}
	return json.Unmarshal(result, &answer) == nil && hmac.Equal([]byte(answer.Proof), []byte(deviceServerProof(token, challenge)))
}

// deviceServerRequest sends one call to the DeviceServer on port: through
// deviceServerCall when the server requires token, else as a plain agent
// request on the localabstract socket.
func deviceServerRequest(port int, token, method string, params any) (json.RawMessage, error) {
	if token == "" {
		return agentRequest(port, method, params)
	}
	return deviceServerCall(port, token, method, params, defaultAgentTimeout)
}

// deviceServerProof is the lowercase hex HMAC-SHA256 of challenge keyed by
// token, as DeviceServer computes it (JsonRpcSocketServer.tokenProof).
func deviceServerProof(token, challenge string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(challenge))
	return hex.EncodeToString(mac.Sum(nil))
}

// deviceServerMatchesEmbeddedDex reports whether the running server was started
// from the dex embedded in this binary. A server left over from an older
// mobilecli build would otherwise keep serving old code indefinitely.
func deviceServerMatchesEmbeddedDex(port int, timeout time.Duration) bool {
	raw, err := agentRequestWithTimeout(port, "device.version", nil, timeout)
	if err != nil {
		return false
	}
	var version struct {
		DexSHA256 string `json:"dexSha256"`
	}
	if err := json.Unmarshal(raw, &version); err != nil {
		return false
	}
	return version.DexSHA256 == embeddedDexSHA256()
}

func embeddedDexSHA256() string {
	sum := sha256.Sum256(agentassets.AndroidMobilecliDEX)
	return hex.EncodeToString(sum[:])
}

// serverRequest sends a JSON-RPC call to the persistent DeviceServer, starting
// it if needed. A server that has gone away (device rebooted, another mobilecli
// build restarted it) is set up again once and the call retried, so the
// remembered port never strands a session. A call that timed out is never
// resent: the server may still be running it, and repeating a tap or a line of
// text is worse than reporting the timeout.
func (d *AndroidDevice) serverRequest(method string, params any) (json.RawMessage, error) {
	port, token, err := d.ensureDeviceServerReady()
	if err != nil {
		return nil, err
	}

	raw, err := deviceServerRequest(port, token, method, params)
	if !errors.Is(err, errAgentUnreachable) {
		return raw, err
	}

	utils.Verbose("device server on port %d is gone, starting it again", port)
	d.forgetDeviceServer()
	port, token, startErr := d.ensureDeviceServerReady()
	if startErr != nil {
		return nil, fmt.Errorf("%w (restart failed: %v)", err, startErr)
	}
	return deviceServerRequest(port, token, method, params)
}

// foregroundPackage is the app in front, as the DeviceServer sees it.
type foregroundPackage struct {
	// "" while one app hands over to the next, or when the app is too busy to answer
	Name       string `json:"packageName"`
	Debuggable bool   `json:"debuggable"`
	// when this build was installed, in ms since the epoch, 0 if unknown
	InstalledAt int64 `json:"installedAt"`
}

// foregroundPackage asks the DeviceServer for the app in front: one request,
// where GetForegroundApp and isAppDebuggable take several adb round trips. They
// answer instead when the server is unavailable or sees no app in front.
func (d *AndroidDevice) foregroundPackage() (foregroundPackage, error) {
	raw, err := d.serverRequest("device.apps.foreground", nil)
	if err == nil {
		var app foregroundPackage
		if err = json.Unmarshal(raw, &app); err == nil && app.Name != "" {
			return app, nil
		}
	}
	utils.Verbose("device server does not know the app in front, asking adb: %v", err)

	foreground, err := d.GetForegroundApp()
	if err != nil {
		return foregroundPackage{}, err
	}
	return foregroundPackage{
		Name:       foreground.PackageName,
		Debuggable: d.isAppDebuggable(foreground.PackageName),
	}, nil
}

// dumpUiNodes fetches the UI hierarchy from the DeviceServer. Callers fall back
// to uiautomator when it's unavailable.
func (d *AndroidDevice) dumpUiNodes(opts DumpOptions) ([]uiNode, error) {
	startTime := time.Now()

	raw, err := d.serverRequest("device.dump.ui", dumpUiParams{WaitUntilIdle: dumpUiWaitUntilIdleMs, Full: opts.Full})
	if err != nil {
		return nil, fmt.Errorf("device server dump.ui: %w", err)
	}

	var hierarchy uiHierarchy
	if err := json.Unmarshal(raw, &hierarchy); err != nil {
		return nil, fmt.Errorf("parse device server response: %w", err)
	}
	if len(hierarchy.Hierarchy) == 0 {
		return nil, fmt.Errorf("no hierarchy found in device server dump")
	}

	utils.Verbose("dumpUiNodes took %s", time.Since(startTime))
	return hierarchy.Hierarchy, nil
}
