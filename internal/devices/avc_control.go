package devices

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// avcControlSocket is the localabstract name AvcServer binds for its live
// encoder control channel. Must match CONTROL_SOCKET in agents/android/java/AvcServer.java.
//
// The channel is a JSON-RPC socket in the capture process (shell uid), reached
// via `adb forward` + POST — the same transport as the webview agent. Stdin
// can't be used: AvcServer is launched with `adb exec-out`, which does not
// forward host stdin to the device process.
const avcControlSocket = "mobilecli-avc"

// avcControllable is a device whose running avc encoder takes live changes.
// Every encoder accepts the same JSON-RPC payloads; only the transport differs:
// Android a localabstract control socket, real iOS devices the live stream conn,
// iOS simulators the capture tool's stdin.
type avcControllable interface {
	sendAvcControl(method string, params map[string]any) error
}

// SetAvcBitrate changes the bitrate of an in-flight AVC capture without
// restarting the stream. Every avc capture of a device shares one encoder, so
// this also sets a running recording's bitrate: a recording follows the live
// view's adaptive bitrate.
func SetAvcBitrate(device ControllableDevice, bitrate int) error {
	return sendAvcControl(device, "screencapture.setBitrate", map[string]any{"bps": bitrate})
}

// RequestAvcKeyFrame asks the in-flight AVC encoder for an immediate sync
// frame (e.g. in response to a viewer PLI).
func RequestAvcKeyFrame(device ControllableDevice) error {
	return sendAvcControl(device, "screencapture.requestKeyFrame", nil)
}

func sendAvcControl(device ControllableDevice, method string, params map[string]any) error {
	encoder, ok := device.(avcControllable)
	if !ok {
		return fmt.Errorf("live encoder control is not supported for this device type")
	}
	return encoder.sendAvcControl(method, params)
}

// avcControlMessage is the JSON-RPC request for a live encoder change, for the
// encoders that read it from a stream. They send no response.
func avcControlMessage(method string, params map[string]any) ([]byte, error) {
	message, err := json.Marshal(map[string]any{
		"jsonrpc": jsonRPCVersion,
		"method":  method,
		"params":  params,
		"id":      1,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal %s: %w", method, err)
	}
	return message, nil
}

// sendAvcControl sends a live encoder change to AvcServer's control socket.
func (d *AndroidDevice) sendAvcControl(method string, params map[string]any) error {
	port, err := d.ensureControlForward()
	if err != nil {
		return err
	}
	if _, err := agentRequest(port, method, params); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

// ensureControlForward returns a host TCP port forwarded to the AvcServer control
// socket, reusing an existing forward when present so the ~2/sec bitrate updates
// don't churn adb forwards.
func (d *AndroidDevice) ensureControlForward() (int, error) {
	target := "localabstract:" + avcControlSocket
	if port := d.findForward(target); port != 0 {
		return port, nil
	}
	return d.addForward(target)
}

// findForward returns the host TCP port of an existing adb forward for this
// device to target (e.g. "localabstract:mobilecli-avc"), or 0 if none.
func (d *AndroidDevice) findForward(target string) int {
	out, err := d.runAdbCommand("forward", "--list")
	if err != nil {
		return 0
	}
	serial := d.getAdbIdentifier()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		// `adb forward --list` prints: "<serial> <local> <remote>"
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != serial || fields[2] != target {
			continue
		}
		if port, err := strconv.Atoi(strings.TrimPrefix(fields[1], "tcp:")); err == nil && port > 0 {
			return port
		}
	}
	return 0
}
