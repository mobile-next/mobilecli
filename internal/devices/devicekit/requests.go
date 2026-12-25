package devicekit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

type AgentStartupDiagnostic func() (string, error)

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
	ID      int    `json:"id"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
	ID      int             `json:"id"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCError is an error the agent itself answered with.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("RPC error %d: %s", e.Code, e.Message)
}

// explainOldAgent says to reinstall the agent when err means that it has no method
// for feature. Any other error, nil included, is returned as it is.
func explainOldAgent(err error, feature string) error {
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == rpcMethodNotFound {
		return fmt.Errorf("the agent on this device does not support %s, run `mobilecli agent install --force` (real devices also need `--provisioning-profile`)", feature)
	}
	return err
}

// a var so tests can shorten it
var defaultRPCTimeout = 10 * time.Second

// dumpUITimeout gives the agent time to snapshot a heavy screen, while keeping
// the request below the http client's own timeout
const dumpUITimeout = 55 * time.Second

func (c *DeviceKitClient) CallRPC(method string, params any) (json.RawMessage, error) {
	return c.CallRPCWithTimeout(method, params, defaultRPCTimeout)
}

func (c *DeviceKitClient) CallRPCWithTimeout(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	rpcReq := jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
		ID:      1,
	}

	jsonData, err := json.Marshal(rpcReq)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal RPC request: %w", err)
	}

	url := fmt.Sprintf("%s/rpc", c.baseURL)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create RPC request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.clientFor(timeout).Do(req)
	if err != nil {
		return nil, fmt.Errorf("RPC call %s failed: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read RPC response: %w", err)
	}

	var rpcResp jsonRPCResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return nil, fmt.Errorf("invalid RPC response: %w", err)
	}

	if rpcResp.Error != nil {
		return nil, &RPCError{Code: rpcResp.Error.Code, Message: rpcResp.Error.Message}
	}

	return rpcResp.Result, nil
}

// clientFor is the http client for a call of this timeout: the client's own
// timeout would cut off a call that may take longer, such as scroll until.
func (c *DeviceKitClient) clientFor(timeout time.Duration) *http.Client {
	if c.httpClient.Timeout == 0 || timeout <= c.httpClient.Timeout {
		return c.httpClient
	}
	longer := *c.httpClient
	longer.Timeout = timeout
	return &longer
}

func (c *DeviceKitClient) WaitForAgent() error {
	return c.WaitForAgentWithDiagnostics(nil)
}

func (c *DeviceKitClient) WaitForAgentWithDiagnostics(readDiagnostic AgentStartupDiagnostic) error {
	// Set timeout for the entire operation
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if diagnostic := readAgentStartupDiagnostic(readDiagnostic); diagnostic != "" {
				return fmt.Errorf("timed out waiting for DeviceKit agent to be ready; agent stderr:\n%s", diagnostic)
			}
			return fmt.Errorf("timed out waiting for DeviceKit agent to be ready")

		case <-ticker.C:
			_, err := c.GetStatus()
			if err != nil {
				utils.Verbose("DeviceKit agent not ready yet: %v", err)
				diagnostic := readAgentStartupDiagnostic(readDiagnostic)
				if isFatalAgentStartupDiagnostic(diagnostic) {
					return fmt.Errorf("DeviceKit agent failed to start:\n%s", diagnostic)
				}
				continue
			}

			utils.Verbose("DeviceKit agent is ready!")
			return nil
		}
	}
}

func readAgentStartupDiagnostic(readDiagnostic AgentStartupDiagnostic) string {
	if readDiagnostic == nil {
		return ""
	}

	diagnostic, err := readDiagnostic()
	if err != nil {
		utils.Verbose("Failed to read DeviceKit agent startup diagnostics: %v", err)
		return ""
	}

	return strings.TrimSpace(diagnostic)
}

func isFatalAgentStartupDiagnostic(diagnostic string) bool {
	return strings.Contains(diagnostic, "Library not loaded:") ||
		strings.Contains(diagnostic, "Termination Reason:") ||
		strings.Contains(diagnostic, "Fatal error:")
}
