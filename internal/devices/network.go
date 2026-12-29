package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// networkPollTimeout bounds one network.poll call. It must exceed the agent's
// own poll hold (~30s) so a quiet window returns empty rather than erroring.
const networkPollTimeout = 35 * time.Second

// agentNetwork relays the NetworkInterceptable surface to the in-app agent over
// its forwarded RPC port, the same channel agentWebViews uses. It holds no
// interception logic itself — the agent does the work; this just forwards JSON.
type agentNetwork struct {
	port int
}

func (a agentNetwork) NetworkEnable(routes []NetworkRoute) error {
	if routes == nil {
		routes = []NetworkRoute{}
	}
	_, err := agentRequest(a.port, "network.enable", map[string]any{"routes": routes})
	return err
}

func (a agentNetwork) NetworkPoll(ctx context.Context) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result, err := agentRequestContext(ctx, a.port, "network.poll", map[string]any{}, networkPollTimeout)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("parse network events: %w", err)
	}
	return payload.Events, nil
}

func (a agentNetwork) NetworkContinue(params map[string]any) error {
	_, err := agentRequest(a.port, "network.continue", params)
	return err
}

func (a agentNetwork) NetworkFulfill(params map[string]any) error {
	_, err := agentRequest(a.port, "network.fulfill", params)
	return err
}

func (a agentNetwork) NetworkAbort(params map[string]any) error {
	_, err := agentRequest(a.port, "network.abort", params)
	return err
}

func (a agentNetwork) NetworkFetch(params map[string]any) error {
	_, err := agentRequest(a.port, "network.fetch", params)
	return err
}

func (a agentNetwork) NetworkDisable() error {
	_, err := agentRequest(a.port, "network.disable", map[string]any{})
	return err
}

// maxNetworkAnswerBytes is the largest message the agents accept (see
// JsonRpcSocketServer.java and server.m). It has room for a base64 body of
// MaxNetworkBodyBytes and the headers.
const maxNetworkAnswerBytes = 6 << 20

// MaxNetworkBodyBytes is the largest body of a fetched or fulfilled response. The
// agents have the same limit for what they fetch (see Network.java and network.m).
const MaxNetworkBodyBytes = 4 << 20

// EncodeNetworkAnswer returns the message an answer is sent to the agent as, or an
// error when it is over the size the agent accepts. action is continue, fulfill, abort
// or fetch.
func EncodeNetworkAnswer(action string, params map[string]any) ([]byte, error) {
	payload, err := json.Marshal(jsonRPCRequest{JSONRPC: jsonRPCVersion, ID: "1", Method: "network." + action, Params: params})
	if err != nil {
		return nil, fmt.Errorf("marshal answer: %w", err)
	}
	if len(payload) > maxNetworkAnswerBytes {
		return nil, fmt.Errorf("answer is too large: %d bytes encoded, the limit is %d", len(payload), maxNetworkAnswerBytes)
	}
	return payload, nil
}

// requireForeground fails when the caller asked for an app that is not the one in front.
func requireForeground(wanted, foreground string) error {
	if wanted != "" && wanted != foreground {
		return fmt.Errorf("app %s is not in the foreground, %s is", wanted, foreground)
	}
	return nil
}

// NetworkInterceptor attaches to the debuggable foreground app on Android and
// returns a relay to its in-app agent. It mirrors webViews()' foreground
// resolution but only takes the agent path (a browser cannot be intercepted this
// way).
func (d *AndroidDevice) NetworkInterceptor(bundleID string) (NetworkInterceptable, error) {
	var foreground *ForegroundAppInfo
	var err error
	deadline := time.Now().Add(3 * time.Second)
	for {
		foreground, err = d.GetForegroundApp()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("could not determine foreground app: %w", err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err := requireForeground(bundleID, foreground.PackageName); err != nil {
		return nil, err
	}
	port, err := d.ensureAgentReady(foreground.PackageName)
	if err != nil {
		return nil, err
	}
	return agentNetwork{port: port}, nil
}

// NetworkInterceptor attaches to the debuggable foreground app in the simulator
// and returns a relay to its in-app agent.
func (s *SimulatorDevice) NetworkInterceptor(bundleID string) (NetworkInterceptable, error) {
	port, err := s.ensureIOSAgentReadyFor(bundleID)
	if err != nil {
		return nil, err
	}
	return agentNetwork{port: port}, nil
}

// NetworkInterceptor maps the agent dylib into the foreground app on a real iOS
// device (signing-free, over the debugserver) and returns a relay to its in-app
// agent. The agent's dispatcher routes network.* RPC to MobileNetwork.
func (d *IOSDevice) NetworkInterceptor(bundleID string) (NetworkInterceptable, error) {
	port, err := d.ensureIOSDeviceAgentReadyFor(bundleID)
	if err != nil {
		return nil, err
	}
	return agentNetwork{port: port}, nil
}
