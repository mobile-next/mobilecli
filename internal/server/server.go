package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/mobile-next/mobilecli/internal/commands"
	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	// Parse error: Invalid JSON was received by the server
	ErrCodeParseError = -32700

	// Invalid Request: The JSON sent is not a valid Request object
	ErrCodeInvalidRequest = -32600

	// Method not found: The method does not exist / is not available
	ErrCodeMethodNotFound = -32601

	// Server error: Internal JSON-RPC error
	ErrCodeServerError = -32000

	// Invalid params: Invalid method parameters
	ErrCodeInvalidParams = -32602

	// Internal error: Internal JSON-RPC error
	ErrCodeInternalError = -32603
)

// Server timeouts
const (
	ReadTimeout  = 10 * time.Second
	WriteTimeout = 10 * time.Second
	IdleTimeout  = 120 * time.Second
)

var okResponse = map[string]any{"status": "ok"}

// StreamSession represents a screen capture streaming session
type StreamSession struct {
	ID        string
	DeviceID  string
	Type      string // "stream" (screen capture) or "logs"
	Format    string // "mjpeg" or "avc"
	Quality   int
	Scale     float64
	FPS       int
	CreatedAt time.Time
	ExpiresAt time.Time // CreatedAt + 1 minute
	InUse     bool      // prevents duplicate connections

	// logs sessions only
	Limit   int
	Filters []string // raw key=value / key!=value strings, validated at ticket time
}

// SessionManager manages screen capture streaming sessions
type SessionManager struct {
	sessions map[string]*StreamSession
	mu       sync.RWMutex
}

// global session manager instance
var sessionManager *SessionManager

// global shutdown channel for JSON-RPC shutdown command
var shutdownChan chan os.Signal

type JSONRPCRequest struct {
	// these fields are all omitempty, so we can report back to client if they are missing
	JSONRPC string          `json:"jsonrpc,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      any             `json:"id,omitempty"`
}

// JSONRPCResponse represents a JSON-RPC response
type JSONRPCResponse struct {
	JSONRPC string `json:"jsonrpc"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
	ID      any    `json:"id"`
}

// ScreenshotParams represents the parameters for the screenshot request
type ScreenshotParams struct {
	DeviceID string                   `json:"deviceId"`
	Format   string                   `json:"format,omitempty"`  // "png" or "jpeg"
	Quality  int                      `json:"quality,omitempty"` // 1-100, only used for JPEG
	Scale    float64                  `json:"scale,omitempty"`   // 0.0-1.0, 0 or 1.0 means no scaling
	MaxSize  int                      `json:"maxSize,omitempty"` // max(width, height) in pixels, takes precedence over scale, 0 means no limit
	Clip     *types.ScreenElementRect `json:"clip,omitempty"`    // crop rect in screen points, applied before scale/maxSize
}

// DevicesParams represents the parameters for the devices request
type DevicesParams struct {
	IncludeOffline bool   `json:"includeOffline,omitempty"`
	Platform       string `json:"platform,omitempty"`
	Type           string `json:"type,omitempty"`
}

// corsMiddleware handles CORS preflight requests and adds CORS headers to responses.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// AddSession adds a new session to the manager, sweeps expired sessions first
func (sm *SessionManager) AddSession(session *StreamSession) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	// sweep expired sessions first
	now := time.Now()
	for id, s := range sm.sessions {
		// remove sessions that are expired and not in use
		if now.After(s.ExpiresAt) && !s.InUse {
			delete(sm.sessions, id)
		}
	}

	// check session limit
	if len(sm.sessions) >= 128 {
		return fmt.Errorf("session limit reached (128), please try again later")
	}

	sm.sessions[session.ID] = session
	return nil
}

// GetSession retrieves a session by ID, returns error if not found or expired for new connections
func (sm *SessionManager) GetSession(id string) (*StreamSession, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	session, exists := sm.sessions[id]
	if !exists {
		return nil, fmt.Errorf("session not found")
	}

	// check if expired for NEW connections (in-use sessions are allowed to continue)
	if time.Now().After(session.ExpiresAt) && !session.InUse {
		return nil, fmt.Errorf("session not found")
	}

	return session, nil
}

// MarkInUse atomically marks a session as in use, returns error if already in use
func (sm *SessionManager) MarkInUse(id string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, exists := sm.sessions[id]
	if !exists {
		return fmt.Errorf("session not found")
	}

	if session.InUse {
		return fmt.Errorf("session already in use")
	}

	session.InUse = true
	return nil
}

// RemoveSession removes a session from the manager
func (sm *SessionManager) RemoveSession(id string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	delete(sm.sessions, id)
}

// StartServer serves the HTTP/WebSocket front. Device work is forwarded to the
// daemon, which the caller must have started (see daemon.EnsureRunning).
func StartServer(addr string, enableCORS bool) error {
	// initialize session manager
	sessionManager = &SessionManager{
		sessions: make(map[string]*StreamSession),
	}

	// initialize shutdown channel for JSON-RPC shutdown command
	shutdownChan = make(chan os.Signal, 1)

	mux := http.NewServeMux()

	mux.HandleFunc("/", sendBanner)
	mux.HandleFunc("/rpc", handleJSONRPC)
	mux.HandleFunc("/ws", NewWebSocketHandler(enableCORS))
	mux.HandleFunc("/sessions/{id}/stream", handleStream)
	mux.HandleFunc("/sessions/{id}/logs", handleLogsStream)

	// if host is missing, default to localhost
	if !strings.Contains(addr, ":") {
		// convert addr to integer
		port, err := strconv.Atoi(addr)
		if err != nil {
			return fmt.Errorf("invalid port: %w", err)
		}

		addr = fmt.Sprintf(":%d", port)
	}

	var handler http.Handler = mux
	if enableCORS {
		handler = corsMiddleware(mux)
	}

	server := &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  ReadTimeout,
		WriteTimeout: WriteTimeout,
		IdleTimeout:  IdleTimeout,
	}

	// channel to catch server errors
	serverErr := make(chan error, 1)

	// start server in goroutine
	go func() {
		utils.Info("Starting server on http://%s...", server.Addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
		}
	}()

	// setup signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	performShutdown := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(ctx); err != nil {
			return fmt.Errorf("server shutdown error: %w", err)
		}

		utils.Info("Server stopped")
		return nil
	}

	// wait for shutdown signal or server error
	select {
	case err := <-serverErr:
		return fmt.Errorf("server error: %w", err)
	case sig := <-sigChan:
		utils.Info("Received signal %v, shutting down gracefully...", sig)
		return performShutdown()
	case <-shutdownChan:
		utils.Info("Received shutdown command via JSON-RPC, shutting down gracefully...")
		return performShutdown()
	}
}

// extendedWriteDeadline reports how long the HTTP write deadline should be
// extended for a given RPC method, and whether an extension applies at all.
// Some methods perform slow device-side work (booting a device, installing or
// uninstalling an app) that routinely exceeds the default WriteTimeout. Without
// an extension the server closes the connection mid-response, which the caller
// sees as an opaque EOF instead of the real result.
func extendedWriteDeadline(method string) (time.Duration, bool) {
	switch method {
	case "device.boot", "device.apps.install", "device.apps.uninstall":
		return 3 * time.Minute, true
	case "device.screenrecord.stop":
		return 35 * time.Second, true
	case "device.io.picker.set":
		// the deadline starts before the agent is started: a cold start can wait
		// 20s for it (WaitForAgent), then the agent may step a long wheel row by
		// row for up to 25s (devicekit.pickerTimeout), and the answer has to
		// reach the caller
		return 50 * time.Second, true
	case "device.dump.ui":
		return 60 * time.Second, true
	case "device.io.keyboard.status", "device.io.keyboard.hide":
		// status can have to start the on-device agent; hide adds injecting the
		// in-app agent and the wait for the keyboard to close
		return 60 * time.Second, true
	}
	if strings.HasPrefix(method, "device.webview.") {
		// the first call can have to start the on-device agent (up to 20s) and inject
		// the in-app one, and waitForLoadState waits up to 30s on the device
		return 60 * time.Second, true
	}
	return 0, false
}

func handleJSONRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req JSONRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSONRPCError(w, nil, ErrCodeParseError, "Parse error", "expecting jsonrpc payload")
		return
	}

	if req.JSONRPC != jsonRPCVersion {
		sendJSONRPCError(w, req.ID, ErrCodeInvalidRequest, "Invalid Request", "'jsonrpc' must be '2.0'")
		return
	}

	if req.ID == nil {
		sendJSONRPCError(w, nil, ErrCodeInvalidRequest, "Invalid Request", "'id' field is required")
		return
	}

	utils.Info("Request ID: %v, Method: %s, Params: %s", req.ID, req.Method, paramsForLog(req.Params))

	var result any
	var err error

	// HTTP-specific: extend the write deadline for long-running operations so a
	// slow device-side call can't trip the default WriteTimeout and close the
	// connection mid-response (which the caller sees as an EOF).
	if d, ok := extendedWriteDeadline(req.Method); ok {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d)); err != nil {
			utils.Verbose("failed to extend write deadline: %v", err)
		}
	}

	if req.Method == "" {
		err = fmt.Errorf("'method' is required")
	} else {
		result, err = dispatchRPC(req.Method, req.Params)
		if errors.Is(err, errMethodNotFound) {
			sendJSONRPCError(w, req.ID, ErrCodeMethodNotFound, "Method not found", fmt.Sprintf("Method '%s' not found", req.Method))
			return
		}
	}

	if err != nil {
		log.Printf("Error decoding JSON-RPC request: %v", err)
		sendJSONRPCError(w, req.ID, ErrCodeServerError, "Server error", err.Error())
		return
	}

	sendJSONRPCResponse(w, req.ID, result)
}

func sendJSONRPCResponse(w http.ResponseWriter, id any, result any) {
	response := JSONRPCResponse{
		JSONRPC: jsonRPCVersion,
		Result:  result,
		ID:      id,
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Verbose("failed to write response: %v", err)
	}
}

func handleDevicesList(params json.RawMessage) (any, error) {
	// default to showing all devices if no params provided
	opts := devices.DeviceListOptions{
		IncludeOffline: false,
		Platform:       "",
		DeviceType:     "",
	}

	// parse params if provided
	if len(params) > 0 {
		var devicesParams DevicesParams
		if err := json.Unmarshal(params, &devicesParams); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w", err)
		}

		opts.IncludeOffline = devicesParams.IncludeOffline
		opts.Platform = devicesParams.Platform
		opts.DeviceType = devicesParams.Type
	}

	response := commands.DevicesCommand(opts, commands.GetFleetToken())
	return commandResult(response)
}

func handleScreenshot(params json.RawMessage) (any, error) {
	var screenshotParams ScreenshotParams
	if err := json.Unmarshal(params, &screenshotParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	req := commands.ScreenshotRequest{
		DeviceID:   screenshotParams.DeviceID,
		Format:     screenshotParams.Format,
		Quality:    screenshotParams.Quality,
		Scale:      screenshotParams.Scale,
		MaxSize:    screenshotParams.MaxSize,
		Clip:       screenshotParams.Clip,
		OutputPath: "-", // Always return base64 data for server
	}

	response := commands.ScreenshotCommand(req)
	if response.Status == statusError {
		return nil, fmt.Errorf("%s", response.Error)
	}

	// Convert the response data to the expected server format
	if screenshotResp, ok := response.Data.(commands.ScreenshotResponse); ok {
		return map[string]any{
			"format": screenshotResp.Format,
			"data":   fmt.Sprintf("data:image/%s;base64,%s", screenshotResp.Format, screenshotResp.Data),
		}, nil
	}

	return nil, fmt.Errorf("unexpected response format")
}

type IoTapParams struct {
	DeviceID string `json:"deviceId"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
}

// IoDoubleTapParams keeps x and y as pointers so a missing coordinate is
// named instead of being read as 0.
type IoDoubleTapParams struct {
	DeviceID string `json:"deviceId"`
	X        *int   `json:"x"`
	Y        *int   `json:"y"`
}

type IoLongPressParams struct {
	DeviceID string `json:"deviceId"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Duration int    `json:"duration"`
}

type IoSwipeParams struct {
	DeviceID string `json:"deviceId"`
	X1       int    `json:"x1"`
	Y1       int    `json:"y1"`
	X2       int    `json:"x2"`
	Y2       int    `json:"y2"`
	Duration int    `json:"duration"`
}

// IoDragPointParams is one end of a drag: a ref, or both x and y. The
// coordinates are pointers so a missing one is named instead of read as 0.
type IoDragPointParams struct {
	X   *int   `json:"x"`
	Y   *int   `json:"y"`
	Ref string `json:"ref"`
}

type IoDragParams struct {
	DeviceID string             `json:"deviceId"`
	From     *IoDragPointParams `json:"from"`
	To       *IoDragPointParams `json:"to"`
	Hold     int                `json:"hold"`
	Duration int                `json:"duration"`
}

type IoPinchParams struct {
	DeviceID  string `json:"deviceId"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Direction string `json:"direction"`
	Distance  int    `json:"distance"`
	Duration  int    `json:"duration"`
}

func handleIoTap(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, x, y")
	}

	var ioTapParams IoTapParams
	if err := json.Unmarshal(params, &ioTapParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, x, y", err)
	}

	req := commands.TapRequest{
		DeviceID: ioTapParams.DeviceID,
		X:        ioTapParams.X,
		Y:        ioTapParams.Y,
	}

	response := commands.TapCommand(req)
	return okResult(response)
}

func handleIoDoubleTap(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, x, y")
	}

	var ioDoubleTapParams IoDoubleTapParams
	if err := json.Unmarshal(params, &ioDoubleTapParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, x, y", err)
	}

	if ioDoubleTapParams.X == nil {
		return nil, fmt.Errorf("'x' is required")
	}
	if ioDoubleTapParams.Y == nil {
		return nil, fmt.Errorf("'y' is required")
	}

	req := commands.DoubleTapRequest{
		DeviceID: ioDoubleTapParams.DeviceID,
		X:        *ioDoubleTapParams.X,
		Y:        *ioDoubleTapParams.Y,
	}

	response := commands.DoubleTapCommand(req)
	return okResult(response)
}

func handleIoLongPress(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, x, y")
	}

	var ioLongPressParams IoLongPressParams
	if err := json.Unmarshal(params, &ioLongPressParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, x, y", err)
	}

	// default duration to 500ms if not provided
	duration := ioLongPressParams.Duration
	if duration == 0 {
		duration = 500
	}

	req := commands.LongPressRequest{
		DeviceID: ioLongPressParams.DeviceID,
		X:        ioLongPressParams.X,
		Y:        ioLongPressParams.Y,
		Duration: duration,
	}

	response := commands.LongPressCommand(req)
	return okResult(response)
}

func handleIoSwipe(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, x1, y1, x2, y2")
	}

	var ioSwipeParams IoSwipeParams
	if err := json.Unmarshal(params, &ioSwipeParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, x1, y1, x2, y2", err)
	}

	if ioSwipeParams.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	// validate that coordinates are provided (x1,y1,x2,y2 must be present)
	var rawParams map[string]any
	if err := json.Unmarshal(params, &rawParams); err != nil {
		return nil, fmt.Errorf("invalid parameters format")
	}

	requiredFields := []string{"x1", "y1", "x2", "y2"}
	for _, field := range requiredFields {
		if _, exists := rawParams[field]; !exists {
			return nil, fmt.Errorf("'%s' is required", field)
		}
	}

	req := commands.SwipeRequest{
		DeviceID: ioSwipeParams.DeviceID,
		X1:       ioSwipeParams.X1,
		Y1:       ioSwipeParams.Y1,
		X2:       ioSwipeParams.X2,
		Y2:       ioSwipeParams.Y2,
		Duration: ioSwipeParams.Duration,
	}

	response := commands.SwipeCommand(req)
	return okResult(response)
}

// dragPoint checks that one end of a drag names a place on the screen.
func dragPoint(name string, point *IoDragPointParams) (commands.DragPoint, error) {
	if point == nil {
		return commands.DragPoint{}, fmt.Errorf("'%s' is required, with either ref or x and y", name)
	}
	if point.Ref != "" {
		return commands.DragPoint{Ref: point.Ref}, nil
	}
	if point.X == nil || point.Y == nil {
		return commands.DragPoint{}, fmt.Errorf("'%s' needs either ref or both x and y", name)
	}
	return commands.DragPoint{X: *point.X, Y: *point.Y}, nil
}

func handleIoDrag(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, from, to")
	}

	var ioDragParams IoDragParams
	if err := json.Unmarshal(params, &ioDragParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, from, to, hold, duration", err)
	}

	from, err := dragPoint("from", ioDragParams.From)
	if err != nil {
		return nil, err
	}
	to, err := dragPoint("to", ioDragParams.To)
	if err != nil {
		return nil, err
	}

	req := commands.DragRequest{
		DeviceID: ioDragParams.DeviceID,
		From:     from,
		To:       to,
		Hold:     ioDragParams.Hold,
		Duration: ioDragParams.Duration,
	}

	response := commands.DragCommand(req)
	return okResult(response)
}

func handleIoPinch(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, direction, x, y")
	}

	var ioPinchParams IoPinchParams
	if err := json.Unmarshal(params, &ioPinchParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, direction, x, y", err)
	}

	if ioPinchParams.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	// direction is checked by presence so a missing field is named, not
	// reported as an invalid empty value
	var rawParams map[string]any
	if err := json.Unmarshal(params, &rawParams); err != nil {
		return nil, fmt.Errorf("invalid parameters format")
	}
	if _, exists := rawParams["direction"]; !exists {
		return nil, fmt.Errorf("'direction' is required")
	}

	req := commands.PinchRequest{
		DeviceID:  ioPinchParams.DeviceID,
		X:         ioPinchParams.X,
		Y:         ioPinchParams.Y,
		Direction: ioPinchParams.Direction,
		Distance:  ioPinchParams.Distance,
		Duration:  ioPinchParams.Duration,
	}

	response := commands.PinchCommand(req)
	return okResult(response)
}

type ClipboardGetParams struct {
	DeviceID string `json:"deviceId"`
}

type ClipboardSetParams struct {
	DeviceID string  `json:"deviceId"`
	Text     *string `json:"text"`
}

func handleClipboardGet(params json.RawMessage) (any, error) {
	var clipboardParams ClipboardGetParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &clipboardParams); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
		}
	}

	response := commands.ClipboardGetCommand(commands.ClipboardGetRequest{
		DeviceID: clipboardParams.DeviceID,
	})
	return commandResult(response)
}

func handleClipboardSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, text")
	}

	var clipboardParams ClipboardSetParams
	if err := json.Unmarshal(params, &clipboardParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, text", err)
	}

	if clipboardParams.Text == nil {
		return nil, fmt.Errorf("'text' is required")
	}

	response := commands.ClipboardSetCommand(commands.ClipboardSetRequest{
		DeviceID: clipboardParams.DeviceID,
		Text:     *clipboardParams.Text,
	})
	return okResult(response)
}

type IoTextParams struct {
	DeviceID string `json:"deviceId"`
	Text     string `json:"text"`
}

func handleIoText(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, text")
	}

	var ioTextParams IoTextParams
	if err := json.Unmarshal(params, &ioTextParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, text", err)
	}

	req := commands.TextRequest{
		DeviceID: ioTextParams.DeviceID,
		Text:     ioTextParams.Text,
	}

	response := commands.TextCommand(req)
	return okResult(response)
}

type IoKeysParams struct {
	DeviceID string   `json:"deviceId"`
	Keys     []string `json:"keys"`
}

func handleIoKeys(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, keys")
	}

	var ioKeysParams IoKeysParams
	if err := json.Unmarshal(params, &ioKeysParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, keys", err)
	}

	req := commands.KeysRequest{
		DeviceID: ioKeysParams.DeviceID,
		Keys:     ioKeysParams.Keys,
	}

	response := commands.KeysCommand(req)
	return okResult(response)
}

type IoFillParams struct {
	DeviceID string `json:"deviceId"`
	// a pointer, so a missing text is told apart from "", which clears the field
	Text *string `json:"text"`
}

func handleIoFill(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, text")
	}

	var ioFillParams IoFillParams
	if err := json.Unmarshal(params, &ioFillParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, text", err)
	}
	if ioFillParams.Text == nil {
		return nil, fmt.Errorf("'text' is required; pass \"\" to clear the field")
	}

	req := commands.FillRequest{
		DeviceID: ioFillParams.DeviceID,
		Text:     *ioFillParams.Text,
	}

	response := commands.FillCommand(req)
	return okResult(response)
}

type IoPickerSetParams struct {
	DeviceID string  `json:"deviceId"`
	X        *int    `json:"x"`
	Y        *int    `json:"y"`
	Value    *string `json:"value"`
}

func handleIoPickerSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, x, y, value")
	}

	var ioPickerSetParams IoPickerSetParams
	if err := json.Unmarshal(params, &ioPickerSetParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, x, y, value", err)
	}

	if ioPickerSetParams.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	if ioPickerSetParams.X == nil || ioPickerSetParams.Y == nil {
		return nil, fmt.Errorf("'x' and 'y' are required")
	}

	if ioPickerSetParams.Value == nil || *ioPickerSetParams.Value == "" {
		return nil, fmt.Errorf("'value' is required")
	}

	req := commands.PickerSetRequest{
		DeviceID: ioPickerSetParams.DeviceID,
		X:        *ioPickerSetParams.X,
		Y:        *ioPickerSetParams.Y,
		Value:    *ioPickerSetParams.Value,
	}

	response := commands.PickerSetCommand(req)
	return okResult(response)
}

type IoButtonParams struct {
	DeviceID string `json:"deviceId"`
	Button   string `json:"button"`
}

type IoGestureParams struct {
	DeviceID string `json:"deviceId"`
	Actions  []any  `json:"actions"`
}

type URLParams struct {
	DeviceID string `json:"deviceId"`
	URL      string `json:"url"`
}

type InfoParams struct {
	DeviceID string `json:"deviceId"`
}

type IoOrientationGetParams struct {
	DeviceID string `json:"deviceId"`
}

type IoOrientationSetParams struct {
	DeviceID    string `json:"deviceId"`
	Orientation string `json:"orientation"`
}

// Latitude and Longitude are pointers so an omitted coordinate is an error
// rather than a silent 0, which is a real place off the coast of Africa
type LocationSetParams struct {
	DeviceID  string   `json:"deviceId"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type LocationClearParams struct {
	DeviceID string `json:"deviceId"`
}

type DeviceSettingsApplyParams struct {
	DeviceID   string  `json:"deviceId"`
	Animations *string `json:"animations,omitempty"` // "on" or "off"
	Appearance *string `json:"appearance,omitempty"` // "light" or "dark"
}

type DeviceBootParams struct {
	DeviceID string `json:"deviceId"`
	Headed   bool   `json:"headed,omitempty"`
}

type DeviceShutdownParams struct {
	DeviceID string `json:"deviceId"`
}

type DeviceRebootParams struct {
	DeviceID string `json:"deviceId"`
}

type DumpUIParams struct {
	DeviceID string `json:"deviceId"`
	Format   string `json:"format,omitempty"` // "json" or "raw"
	Full     bool   `json:"full,omitempty"`   // include the on-screen keyboard, the status bar and other normally hidden windows
}

type AppsLaunchParams struct {
	DeviceID string            `json:"deviceId"`
	BundleID string            `json:"bundleId"`
	Locales  []string          `json:"locales,omitempty"`
	Activity string            `json:"activity,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

type AppsTerminateParams struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
}

type AppsListParams struct {
	DeviceID string `json:"deviceId"`
}

type AppsForegroundParams struct {
	DeviceID string `json:"deviceId"`
}

type AppsInstallParams struct {
	DeviceID            string `json:"deviceId"`
	Path                string `json:"path"`
	ForceResign         bool   `json:"forceResign,omitempty"`
	ProvisioningProfile string `json:"provisioningProfile,omitempty"`
	SigningIdentity     string `json:"signingIdentity,omitempty"`
	P12                 string `json:"p12,omitempty"`
	P12Password         string `json:"p12Password,omitempty"`
}

type AppsUninstallParams struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
}

type AppsClearParams struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
}

type AppsPermissionsLinksParams struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
	Domains  string `json:"domains"`
}

type ScreenRecordParams struct {
	DeviceID  string `json:"deviceId"`
	Output    string `json:"output"`
	TimeLimit int    `json:"timeLimit"`
	// RecordingID names the recording for a later stop; generated when empty
	RecordingID string `json:"recordingId,omitempty"`
}

func handleIoButton(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, button")
	}

	var ioButtonParams IoButtonParams
	if err := json.Unmarshal(params, &ioButtonParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, button", err)
	}

	req := commands.ButtonRequest{
		DeviceID: ioButtonParams.DeviceID,
		Button:   ioButtonParams.Button,
	}

	response := commands.ButtonCommand(req)
	return okResult(response)
}

func parseKeyboardRequest(params json.RawMessage) (commands.KeyboardRequest, error) {
	var req commands.KeyboardRequest
	if len(params) == 0 {
		return req, fmt.Errorf("'params' is required with fields: deviceId")
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return req, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}
	return req, nil
}

func handleIoKeyboardStatus(params json.RawMessage) (any, error) {
	req, err := parseKeyboardRequest(params)
	if err != nil {
		return nil, err
	}
	return commandResult(commands.KeyboardStatusCommand(req))
}

func handleIoKeyboardHide(params json.RawMessage) (any, error) {
	req, err := parseKeyboardRequest(params)
	if err != nil {
		return nil, err
	}
	return commandResult(commands.KeyboardHideCommand(req))
}

func handleIoGesture(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, actions")
	}

	var ioGestureParams IoGestureParams
	if err := json.Unmarshal(params, &ioGestureParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, actions", err)
	}

	req := commands.GestureRequest{
		DeviceID: ioGestureParams.DeviceID,
		Actions:  ioGestureParams.Actions,
	}

	response := commands.GestureCommand(req)
	return okResult(response)
}

func handleURL(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, url")
	}

	var urlParams URLParams
	if err := json.Unmarshal(params, &urlParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, url", err)
	}

	req := commands.URLRequest{
		DeviceID: urlParams.DeviceID, // Can be empty for auto-selection
		URL:      urlParams.URL,
	}

	response := commands.URLCommand(req)
	return okResult(response)
}

func handleDeviceInfo(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var infoParams InfoParams
	if err := json.Unmarshal(params, &infoParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	targetDevice, err := commands.FindDeviceOrAutoSelect(infoParams.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("error finding device: %w", err)
	}

	err = targetDevice.StartAgent(devices.StartAgentConfig{
		Hook: commands.GetShutdownHook(),
	})
	if err != nil {
		return nil, fmt.Errorf("error starting agent: %w", err)
	}

	response := commands.InfoCommand(infoParams.DeviceID)
	return commandResult(response)
}

func handleIoOrientationGet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var orientationGetParams IoOrientationGetParams
	if err := json.Unmarshal(params, &orientationGetParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	req := commands.OrientationGetRequest{
		DeviceID: orientationGetParams.DeviceID,
	}

	response := commands.OrientationGetCommand(req)
	return commandResult(response)
}

func handleIoOrientationSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, orientation")
	}

	var orientationSetParams IoOrientationSetParams
	if err := json.Unmarshal(params, &orientationSetParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, orientation", err)
	}

	req := commands.OrientationSetRequest{
		DeviceID:    orientationSetParams.DeviceID,
		Orientation: orientationSetParams.Orientation,
	}

	response := commands.OrientationSetCommand(req)
	return okResult(response)
}

func handleFoldSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, state")
	}

	var req commands.FoldRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, state", err)
	}

	if req.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	response := commands.FoldCommand(req)
	return okResult(response)
}

type VoiceOverDeviceParams struct {
	DeviceID string `json:"deviceId"`
}

type VoiceOverSetParams struct {
	DeviceID string `json:"deviceId"`
	Enabled  *bool  `json:"enabled"`
}

func parseVoiceOverDeviceParams(params json.RawMessage) (string, error) {
	var req VoiceOverDeviceParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return "", fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
		}
	}

	if req.DeviceID == "" {
		return "", fmt.Errorf("'deviceId' is required")
	}

	return req.DeviceID, nil
}

func handleVoiceOverGet(params json.RawMessage) (any, error) {
	deviceID, err := parseVoiceOverDeviceParams(params)
	if err != nil {
		return nil, err
	}

	response := commands.VoiceOverGetCommand(commands.VoiceOverGetRequest{DeviceID: deviceID})
	return commandResult(response)
}

func handleVoiceOverSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, enabled")
	}

	var req VoiceOverSetParams
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, enabled", err)
	}

	if req.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	if req.Enabled == nil {
		return nil, fmt.Errorf("'enabled' is required")
	}

	state := "off"
	if *req.Enabled {
		state = "on"
	}

	response := commands.VoiceOverSetCommand(commands.VoiceOverSetRequest{DeviceID: req.DeviceID, State: state})
	return commandResult(response)
}

func handleVoiceOverSpeech(params json.RawMessage) (any, error) {
	deviceID, err := parseVoiceOverDeviceParams(params)
	if err != nil {
		return nil, err
	}

	response := commands.VoiceOverSpeechCommand(commands.VoiceOverSpeechRequest{DeviceID: deviceID})
	return commandResult(response)
}

func handleVoiceOverMove(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, direction")
	}

	var req commands.VoiceOverMoveRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, direction", err)
	}

	if req.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	response := commands.VoiceOverMoveCommand(req)
	return commandResult(response)
}

func handleLocationSet(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, latitude, longitude")
	}

	var locationSetParams LocationSetParams
	if err := json.Unmarshal(params, &locationSetParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, latitude, longitude", err)
	}

	if locationSetParams.Latitude == nil || locationSetParams.Longitude == nil {
		return nil, fmt.Errorf("'latitude' and 'longitude' are required")
	}

	req := commands.LocationSetRequest{
		DeviceID:  locationSetParams.DeviceID,
		Latitude:  *locationSetParams.Latitude,
		Longitude: *locationSetParams.Longitude,
	}

	response := commands.LocationSetCommand(req)
	return commandResult(response)
}

func handleLocationClear(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var locationClearParams LocationClearParams
	if err := json.Unmarshal(params, &locationClearParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	req := commands.LocationClearRequest{
		DeviceID: locationClearParams.DeviceID,
	}

	response := commands.LocationClearCommand(req)
	return okResult(response)
}

func handleSettingsApply(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var settingsParams DeviceSettingsApplyParams
	if err := json.Unmarshal(params, &settingsParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, animations, appearance", err)
	}

	req := commands.ApplySettingsRequest{
		DeviceID:   settingsParams.DeviceID,
		Animations: settingsParams.Animations,
		Appearance: settingsParams.Appearance,
	}

	response := commands.ApplySettingsCommand(req)
	return okResult(response)
}

func handleDeviceBoot(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var bootParams DeviceBootParams
	if err := json.Unmarshal(params, &bootParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	req := commands.BootRequest{
		DeviceID: bootParams.DeviceID,
		Headed:   bootParams.Headed,
	}

	response := commands.BootCommand(req)
	return commandResult(response)
}

func handleDeviceShutdown(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var shutdownParams DeviceShutdownParams
	if err := json.Unmarshal(params, &shutdownParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	req := commands.ShutdownRequest{
		DeviceID: shutdownParams.DeviceID,
	}

	response := commands.ShutdownCommand(req)
	return commandResult(response)
}

func handleDeviceReboot(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var rebootParams DeviceRebootParams
	if err := json.Unmarshal(params, &rebootParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId", err)
	}

	req := commands.RebootRequest{
		DeviceID: rebootParams.DeviceID,
	}

	response := commands.RebootCommand(req)
	return commandResult(response)
}

func handleDumpUI(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId")
	}

	var dumpUIParams DumpUIParams
	if err := json.Unmarshal(params, &dumpUIParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, format (optional)", err)
	}

	req := commands.DumpUIRequest{
		DeviceID: dumpUIParams.DeviceID,
		Format:   dumpUIParams.Format,
		Full:     dumpUIParams.Full,
	}

	response := commands.DumpUICommand(req)
	return commandResult(response)
}

func handleAppsLaunch(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, bundleId")
	}

	var appsLaunchParams AppsLaunchParams
	if err := json.Unmarshal(params, &appsLaunchParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, bundleId", err)
	}

	req := commands.AppRequest{
		DeviceID: appsLaunchParams.DeviceID,
		BundleID: appsLaunchParams.BundleID,
		Locales:  appsLaunchParams.Locales,
		Activity: appsLaunchParams.Activity,
		Args:     appsLaunchParams.Args,
		Env:      appsLaunchParams.Env,
	}

	response := commands.LaunchAppCommand(req)
	return commandResult(response)
}

func handleAppsTerminate(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, bundleId")
	}

	var appsTerminateParams AppsTerminateParams
	if err := json.Unmarshal(params, &appsTerminateParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, bundleId", err)
	}

	req := commands.AppRequest{
		DeviceID: appsTerminateParams.DeviceID,
		BundleID: appsTerminateParams.BundleID,
	}

	response := commands.TerminateAppCommand(req)
	return commandResult(response)
}

func handleAppsList(params json.RawMessage) (any, error) {
	var appsListParams AppsListParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &appsListParams); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId (optional)", err)
		}
	}

	req := commands.ListAppsRequest{
		DeviceID: appsListParams.DeviceID,
	}

	response := commands.ListAppsCommand(req)
	return commandResult(response)
}

func handleAppsForeground(params json.RawMessage) (any, error) {
	var appsForegroundParams AppsForegroundParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &appsForegroundParams); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId (optional)", err)
		}
	}

	req := commands.ForegroundAppRequest{
		DeviceID: appsForegroundParams.DeviceID,
	}

	response := commands.ForegroundAppCommand(req)
	return commandResult(response)
}

func handleAppsInstall(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, path")
	}

	var p AppsInstallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, path", err)
	}

	if p.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	req := commands.InstallAppRequest{
		DeviceID:            p.DeviceID,
		Path:                p.Path,
		ForceResign:         p.ForceResign,
		ProvisioningProfile: p.ProvisioningProfile,
		SigningIdentity:     p.SigningIdentity,
		P12:                 p.P12,
		P12Password:         p.P12Password,
	}

	response := commands.InstallAppCommand(req)
	return commandResult(response)
}

func handleAppsClear(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, bundleId")
	}

	var p AppsClearParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, bundleId", err)
	}

	if p.BundleID == "" {
		return nil, fmt.Errorf("'bundleId' is required")
	}

	req := commands.ClearAppRequest{
		DeviceID: p.DeviceID,
		BundleID: p.BundleID,
	}

	response := commands.ClearAppCommand(req)
	return commandResult(response)
}

func handleAppsPermissionsLinks(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, bundleId, domains")
	}

	var p AppsPermissionsLinksParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, bundleId, domains", err)
	}

	if p.BundleID == "" {
		return nil, fmt.Errorf("'bundleId' is required")
	}

	if p.Domains == "" {
		return nil, fmt.Errorf("'domains' is required")
	}

	req := commands.AppLinksRequest{
		DeviceID: p.DeviceID,
		BundleID: p.BundleID,
		Domains:  p.Domains,
	}

	response := commands.AppLinksCommand(req)
	return commandResult(response)
}

func handleAppsUninstall(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, bundleId")
	}

	var p AppsUninstallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, bundleId", err)
	}

	if p.DeviceID == "" {
		return nil, fmt.Errorf("'deviceId' is required")
	}

	if p.BundleID == "" {
		return nil, fmt.Errorf("'bundleId' is required")
	}

	req := commands.UninstallAppRequest{
		DeviceID:    p.DeviceID,
		PackageName: p.BundleID,
	}

	response := commands.UninstallAppCommand(req)
	return commandResult(response)
}

func handleScreenRecord(params json.RawMessage) (any, error) {
	if len(params) == 0 {
		return nil, fmt.Errorf("'params' is required with fields: deviceId, output")
	}

	var p ScreenRecordParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId, output, recordingId (optional)", err)
	}

	return recorder.start(p)
}

// ScreenRecordStopParams represents the parameters for stopping a screen recording
type ScreenRecordStopParams struct {
	DeviceID    string `json:"deviceId"`
	RecordingID string `json:"recordingId,omitempty"`
}

func handleScreenRecordStop(params json.RawMessage) (any, error) {
	var p ScreenRecordStopParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId (optional), recordingId (optional)", err)
		}
	}

	if p.RecordingID != "" {
		return recorder.stopOne(p.RecordingID, p.DeviceID)
	}
	return recorder.stopAll(p.DeviceID)
}

type CrashesListParams struct {
	DeviceID string `json:"deviceId"`
}

type CrashesGetParams struct {
	DeviceID string `json:"deviceId"`
	ID       string `json:"id"`
}

func handleCrashesList(params json.RawMessage) (any, error) {
	var p CrashesListParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId (optional)", err)
		}
	}

	response := commands.CrashesListCommand(p.DeviceID)
	return commandResult(response)
}

func handleCrashesGet(params json.RawMessage) (any, error) {
	var p CrashesGetParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w. Expected fields: deviceId (optional), id (required)", err)
		}
	}

	if p.ID == "" {
		return nil, fmt.Errorf("'id' is required")
	}

	response := commands.CrashesGetCommand(p.DeviceID, p.ID)
	return commandResult(response)
}

func handleServerInfo(params json.RawMessage) (any, error) {
	return map[string]string{
		"name":    "mobilecli",
		"version": utils.Version,
	}, nil
}

// handleServerShutdown initiates graceful server shutdown
func handleServerShutdown(params json.RawMessage) (any, error) {
	// trigger shutdown in background (after response is sent)
	go func() {
		time.Sleep(100 * time.Millisecond) // allow response to be sent
		select {
		case shutdownChan <- syscall.SIGTERM:
		default:
		}
	}()

	return map[string]string{"status": "ok"}, nil
}

func sendJSONRPCError(w http.ResponseWriter, id any, code int, message string, data any) {
	response := JSONRPCResponse{
		JSONRPC: jsonRPCVersion,
		Error: map[string]any{
			"code":    code,
			"message": message,
			"data":    data,
		},
		ID: id,
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Verbose("failed to write response: %v", err)
	}
}

func sendBanner(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(okResponse); err != nil {
		utils.Verbose("failed to write response: %v", err)
	}
}

// newJsonRpcNotification creates a JSON-RPC notification message
func newJsonRpcNotification(message string) map[string]any {
	return map[string]any{
		"jsonrpc": jsonRPCVersion,
		"method":  "notification/message",
		"params": map[string]string{
			"message": message,
		},
	}
}

// handleScreenCaptureSession creates a streaming session and returns sessionUrl
// withScreenCaptureDefaults validates a screen capture request and returns it
// with the omitted format, quality, scale and fps filled in.
func withScreenCaptureDefaults(req commands.ScreenCaptureRequest) (commands.ScreenCaptureRequest, error) {
	if req.Format == "" {
		req.Format = devices.FormatMJPEG
	}
	if req.Format != devices.FormatMJPEG && req.Format != devices.FormatAVC {
		return req, fmt.Errorf("format must be 'mjpeg' or 'avc' for screen capture")
	}

	// 0 means omitted, negative is never valid
	if req.FPS < 0 {
		return req, fmt.Errorf("fps must not be negative")
	}

	if req.Quality == 0 {
		req.Quality = devices.DefaultQuality
	}
	if req.Scale == 0.0 {
		req.Scale = devices.DefaultScale
	}
	if req.FPS == 0 {
		req.FPS = devices.DefaultFramerate
	}
	return req, nil
}

// mjpegProgressWriter sends progress messages as JSON-RPC notifications through the MJPEG stream.
func mjpegProgressWriter(w http.ResponseWriter) func(string) {
	return func(message string) {
		notification := newJsonRpcNotification(message)
		statusJSON, err := json.Marshal(notification)
		if err != nil {
			log.Printf("Failed to marshal progress message: %v", err)
			return
		}
		mimeMessage := fmt.Sprintf("--BoundaryString\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s\r\n", len(statusJSON), statusJSON)
		streamWriter(w)([]byte(mimeMessage))
	}
}

// streamWriter writes and flushes each chunk; it reports false once the viewer is gone.
func streamWriter(w http.ResponseWriter) func([]byte) bool {
	return func(data []byte) bool {
		if _, err := w.Write(data); err != nil {
			utils.Verbose("failed to write stream data: %v", err)
			return false
		}
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		return true
	}
}

func handleScreenCaptureSession(params json.RawMessage) (any, error) {
	var screenCaptureParams commands.ScreenCaptureRequest
	if err := json.Unmarshal(params, &screenCaptureParams); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	screenCaptureParams, err := withScreenCaptureDefaults(screenCaptureParams)
	if err != nil {
		return nil, err
	}

	// validate device exists (early error detection)
	target, err := resolveDevice(screenCaptureParams.DeviceID)
	if err != nil {
		return nil, err
	}

	// avc format validation based on device type
	if screenCaptureParams.Format == devices.FormatAVC {
		if target.Platform == "ios" && target.Type == "simulator" {
			return nil, fmt.Errorf("avc format is not supported on iOS simulators")
		}
	}

	// ensure session manager is initialized for non-server Execute usage
	if sessionManager == nil {
		sessionManager = &SessionManager{sessions: make(map[string]*StreamSession)}
	}

	// generate session ID
	sessionID := uuid.New().String()

	// create session entry
	session := &StreamSession{
		ID:        sessionID,
		DeviceID:  target.ID,
		Type:      sessionTypeStream,
		Format:    screenCaptureParams.Format,
		Quality:   screenCaptureParams.Quality,
		Scale:     screenCaptureParams.Scale,
		FPS:       screenCaptureParams.FPS,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(1 * time.Minute),
		InUse:     false,
	}

	// store in session manager
	if err := sessionManager.AddSession(session); err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	// return response with format and sessionUrl
	result := map[string]any{
		"format":     screenCaptureParams.Format,
		"sessionUrl": fmt.Sprintf("/sessions/%s/stream", sessionID),
	}

	return result, nil
}

// screenCaptureSetConfigRequest are params for device.screencapture.setConfiguration.
type screenCaptureSetConfigRequest struct {
	DeviceID string `json:"deviceId"`
	Bitrate  int    `json:"bitrate"`
}

// handleScreenCaptureSetConfiguration applies live encoder settings to an
// in-flight AVC capture (currently only bitrate) without restarting the stream.
func handleScreenCaptureSetConfiguration(params json.RawMessage) (any, error) {
	var req screenCaptureSetConfigRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	if req.Bitrate <= 0 {
		return nil, fmt.Errorf("bitrate must be positive")
	}

	targetDevice, err := commands.FindDeviceOrAutoSelect(req.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("error finding device: %w", err)
	}

	if err := devices.SetAvcBitrate(targetDevice, req.Bitrate); err != nil {
		return nil, err
	}

	return map[string]any{"deviceId": targetDevice.ID(), "bitrate": req.Bitrate}, nil
}

// screenCaptureKeyFrameRequest are params for device.screencapture.requestKeyFrame.
type screenCaptureKeyFrameRequest struct {
	DeviceID string `json:"deviceId"`
}

// handleScreenCaptureRequestKeyFrame asks the in-flight AVC encoder for an
// immediate sync frame, e.g. when the viewer reports a picture loss (PLI).
func handleScreenCaptureRequestKeyFrame(params json.RawMessage) (any, error) {
	var req screenCaptureKeyFrameRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	targetDevice, err := commands.FindDeviceOrAutoSelect(req.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("error finding device: %w", err)
	}

	if err := devices.RequestAvcKeyFrame(targetDevice); err != nil {
		return nil, err
	}

	return map[string]any{"deviceId": targetDevice.ID()}, nil
}

// session types, used to keep a ticket minted for one endpoint from being
// redeemed at the other.
const (
	sessionTypeStream = "stream"
	sessionTypeLogs   = "logs"
)

// claimSession looks up the session named in the request path, verifies it is of
// the expected type, and marks it in use. On failure it writes the HTTP error and
// returns a non-nil error; callers must defer sessionManager.RemoveSession.
func claimSession(w http.ResponseWriter, r *http.Request, sessionType string) (*StreamSession, error) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		http.Error(w, "Missing session ID", http.StatusBadRequest)
		return nil, fmt.Errorf("missing session id")
	}

	session, err := sessionManager.GetSession(sessionID)
	if err != nil || session.Type != sessionType {
		http.Error(w, "Invalid or expired session", http.StatusNotFound)
		return nil, fmt.Errorf("invalid session")
	}

	// mark session as in use (prevents duplicate connections)
	if err := sessionManager.MarkInUse(sessionID); err != nil {
		http.Error(w, "Session already in use", http.StatusConflict)
		return nil, err
	}

	return session, nil
}

// flushWriter flushes the underlying ResponseWriter after every write, so each
// log line reaches the client immediately instead of sitting in the buffer.
type flushWriter struct {
	w http.ResponseWriter
}

func (fw flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	if flusher, ok := fw.w.(http.Flusher); ok {
		flusher.Flush()
	}
	return n, err
}

// logsSessionRequest are params for device.logs.
type logsSessionRequest struct {
	DeviceID string   `json:"deviceId"`
	Limit    int      `json:"limit"`
	Filters  []string `json:"filters"`
}

// handleLogsSession creates a log streaming session and returns sessionUrl
func handleLogsSession(params json.RawMessage) (any, error) {
	var req logsSessionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	if req.Limit < 0 {
		return nil, fmt.Errorf("limit must not be negative")
	}

	// filters use the same key=value / key!=value syntax as the cli. validated
	// here so a bad filter fails at ticket time; the daemon parses them again
	// when the stream starts, so only the raw strings are kept on the session.
	if _, err := commands.ParseLogFilters(req.Filters); err != nil {
		return nil, err
	}

	// validate device exists (early error detection)
	resolvedDeviceID, err := resolveDeviceID(req.DeviceID)
	if err != nil {
		return nil, err
	}

	// ensure session manager is initialized for non-server Execute usage
	if sessionManager == nil {
		sessionManager = &SessionManager{sessions: make(map[string]*StreamSession)}
	}

	sessionID := uuid.New().String()

	session := &StreamSession{
		ID:        sessionID,
		DeviceID:  resolvedDeviceID,
		Type:      sessionTypeLogs,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(1 * time.Minute),
		InUse:     false,
		Limit:     req.Limit,
		Filters:   req.Filters,
	}

	if err := sessionManager.AddSession(session); err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	return map[string]any{
		"sessionUrl": fmt.Sprintf("/sessions/%s/logs", sessionID),
	}, nil
}

// handleLogsStream handles the /sessions/{id}/logs endpoint, streaming one
// JSON-encoded log entry per line until the client disconnects or the limit is hit.
func handleLogsStream(w http.ResponseWriter, r *http.Request) {
	session, err := claimSession(w, r, sessionTypeLogs)
	if err != nil {
		return
	}

	defer sessionManager.RemoveSession(session.ID)

	// set extended write deadline for long-running stream
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute)); err != nil {
		utils.Verbose("failed to extend write deadline: %v", err)
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Transfer-Encoding", "chunked")

	// r.Context() is cancelled when the client disconnects, which closes the
	// daemon connection and stops the underlying log process on the device
	err = streamFromDaemon(r.Context(), "cli.device.logs", commands.LogsStreamRequest{
		DeviceID: session.DeviceID,
		Limit:    session.Limit,
		Filters:  session.Filters,
	}, writeFlusher(w), nil)
	if err != nil {
		// can't send an http error after streaming started, just log
		log.Printf("Error streaming logs: %v", err)
	}
}

// handleStream handles the /sessions/{id}/stream endpoint for screen capture streaming
func handleStream(w http.ResponseWriter, r *http.Request) {
	session, err := claimSession(w, r, sessionTypeStream)
	if err != nil {
		return
	}
	sessionID := session.ID

	defer sessionManager.RemoveSession(sessionID)

	// set extended write deadline for long-running stream
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute)); err != nil {
		utils.Verbose("failed to extend write deadline: %v", err)
	}

	// set streaming headers based on format
	if session.Format == devices.FormatMJPEG {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=BoundaryString")
	} else {
		// avc format
		w.Header().Set("Content-Type", "video/h264")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Transfer-Encoding", "chunked")

	// progress messages are only representable inside the MJPEG multipart stream
	var onProgress func(string)
	if session.Format == devices.FormatMJPEG {
		onProgress = func(message string) {
			statusJSON, err := json.Marshal(newJsonRpcNotification(message))
			if err != nil {
				log.Printf("Failed to marshal progress message: %v", err)
				return
			}
			mimeMessage := fmt.Sprintf("--BoundaryString\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s\r\n", len(statusJSON), statusJSON)
			if _, err := (flushWriter{w: w}).Write([]byte(mimeMessage)); err != nil {
				utils.Verbose("failed to write status message: %v", err)
			}
		}
	}

	err = streamFromDaemon(r.Context(), "cli.screencapture", commands.ScreenCaptureStreamRequest{
		DeviceID: session.DeviceID,
		Format:   session.Format,
		Quality:  session.Quality,
		Scale:    session.Scale,
		FPS:      session.FPS,
	}, writeFlusher(w), onProgress)
	if err != nil {
		// can't send HTTP error after streaming started, just log
		log.Printf("Error streaming screen capture: %v", err)
	}

	// session cleaned up by defer
}

func handleScreenCapture(r *http.Request, w http.ResponseWriter, params json.RawMessage) error {

	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute)); err != nil {
		utils.Verbose("failed to extend write deadline: %v", err)
	}

	var screenCaptureParams commands.ScreenCaptureRequest
	if err := json.Unmarshal(params, &screenCaptureParams); err != nil {
		return fmt.Errorf("invalid parameters: %w", err)
	}

	screenCaptureParams, err := withScreenCaptureDefaults(screenCaptureParams)
	if err != nil {
		return err
	}

	// Find the target device
	targetDevice, err := commands.FindDeviceOrAutoSelect(screenCaptureParams.DeviceID)
	if err != nil {
		return fmt.Errorf("error finding device: %w", err)
	}

	// avc format is supported on Android and iOS real devices (not simulators)
	if screenCaptureParams.Format == devices.FormatAVC {
		if targetDevice.Platform() == "ios" && targetDevice.DeviceType() == "simulator" {
			return fmt.Errorf("avc format is not supported on iOS simulators")
		}
	}

	// Set headers for streaming response based on format
	if screenCaptureParams.Format == devices.FormatMJPEG {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=BoundaryString")
	} else {
		// avc format
		w.Header().Set("Content-Type", "video/h264")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Transfer-Encoding", "chunked")

	// progress callback sends JSON-RPC notifications through the MJPEG stream
	// only used for MJPEG format, not for AVC
	var progressCallback func(string)
	if screenCaptureParams.Format == devices.FormatMJPEG {
		progressCallback = mjpegProgressWriter(w)
	}

	err = targetDevice.StartAgent(devices.StartAgentConfig{
		OnProgress: progressCallback,
		Hook:       commands.GetShutdownHook(),
	})
	if err != nil {
		return fmt.Errorf("error starting agent: %w", err)
	}

	// a write only fails once a frame arrives; on a static screen a viewer that
	// went away would otherwise stay subscribed to the stream. r is nil in tests.
	var viewerGone <-chan struct{}
	if r != nil {
		viewerGone = r.Context().Done()
	}

	// start screen capture and stream to the response writer
	err = targetDevice.StartScreenCapture(devices.ScreenCaptureConfig{
		Format:     screenCaptureParams.Format,
		Quality:    screenCaptureParams.Quality,
		Scale:      screenCaptureParams.Scale,
		FPS:        screenCaptureParams.FPS,
		OnProgress: progressCallback,
		StopChan:   viewerGone,
		OnData:     streamWriter(w),
	})

	if err != nil {
		return fmt.Errorf("error starting screen capture: %w", err)
	}

	return nil
}

const fsSizeLimit = 1 << 20 // 1 MB

type AppsPathParams struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
}

type FsLsParams struct {
	DeviceID   string `json:"deviceId"`
	BundleID   string `json:"bundleId"`
	RemotePath string `json:"remotePath"`
}

type FsPullParams struct {
	DeviceID   string `json:"deviceId"`
	RemotePath string `json:"remotePath"`
}

type FsPushParams struct {
	DeviceID   string `json:"deviceId"`
	RemotePath string `json:"remotePath"`
	Content    string `json:"content"` // base64-encoded file contents
}

type FsMkdirParams struct {
	DeviceID   string `json:"deviceId"`
	BundleID   string `json:"bundleId"`
	RemotePath string `json:"remotePath"`
	Parents    bool   `json:"parents"`
}

type FsRmParams struct {
	DeviceID   string `json:"deviceId"`
	BundleID   string `json:"bundleId"`
	RemotePath string `json:"remotePath"`
	Recursive  bool   `json:"recursive"`
}

func handleAppsPath(params json.RawMessage) (any, error) {
	var p AppsPathParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}
	if p.BundleID == "" {
		return nil, fmt.Errorf("'bundleId' is required")
	}

	response := commands.AppPathCommand(commands.AppPathRequest{
		DeviceID: p.DeviceID,
		BundleID: p.BundleID,
	})
	return commandResult(response)
}

func handleFsLs(params json.RawMessage) (any, error) {
	var p FsLsParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("invalid parameters: %w", err)
		}
	}

	response := commands.FsListCommand(commands.FsListRequest{
		DeviceID:   p.DeviceID,
		BundleID:   p.BundleID,
		RemotePath: p.RemotePath,
	})
	return commandResult(response)
}

func handleFsPull(params json.RawMessage) (any, error) {
	var p FsPullParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}
	if p.RemotePath == "" {
		return nil, fmt.Errorf("'remotePath' is required")
	}

	// stat the file first via a single-path ListFiles so we can reject oversized
	// transfers before pulling the bytes from the device.
	statResp := commands.FsListCommand(commands.FsListRequest{
		DeviceID:   p.DeviceID,
		RemotePath: p.RemotePath,
	})
	if statResp.Status == statusError {
		return nil, fmt.Errorf("%s", statResp.Error)
	}
	if entries, ok := statResp.Data.([]devices.FileEntry); ok && len(entries) == 1 {
		e := entries[0]
		if path.Clean(e.Path) == path.Clean(p.RemotePath) {
			if e.IsDir {
				return nil, fmt.Errorf("path is a directory: %s", p.RemotePath)
			}
			if e.Size > fsSizeLimit {
				return nil, fmt.Errorf("file too large (%d bytes); maximum allowed size for JSON-RPC transfer is 1 MB", e.Size)
			}
		}
	}

	tmp, err := os.CreateTemp("", "mobilecli-pull-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	response := commands.FsPullCommand(commands.FsPullRequest{
		DeviceID:   p.DeviceID,
		RemotePath: p.RemotePath,
		LocalPath:  tmpPath,
	})
	if response.Status == statusError {
		return nil, fmt.Errorf("%s", response.Error)
	}

	data, err := os.ReadFile(tmpPath) // #nosec G304 -- tmpPath comes from os.CreateTemp, not user input
	if err != nil {
		return nil, fmt.Errorf("failed to read pulled file: %w", err)
	}
	if len(data) > fsSizeLimit {
		return nil, fmt.Errorf("file too large (%d bytes); maximum allowed size for JSON-RPC transfer is 1 MB", len(data))
	}

	return map[string]any{
		"content": base64.StdEncoding.EncodeToString(data),
		"size":    len(data),
	}, nil
}

func handleFsPush(params json.RawMessage) (any, error) {
	var p FsPushParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}
	if p.RemotePath == "" {
		return nil, fmt.Errorf("'remotePath' is required")
	}
	if p.Content == "" {
		return nil, fmt.Errorf("'content' is required")
	}

	data, err := base64.StdEncoding.DecodeString(p.Content)
	if err != nil {
		return nil, fmt.Errorf("'content' is not valid base64: %w", err)
	}
	if len(data) > fsSizeLimit {
		return nil, fmt.Errorf("file too large (%d bytes); maximum allowed size for JSON-RPC transfer is 1 MB", len(data))
	}

	tmp, err := os.CreateTemp("", "mobilecli-push-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("failed to write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("failed to write temp file: %w", err)
	}

	response := commands.FsPushCommand(commands.FsPushRequest{
		DeviceID:   p.DeviceID,
		LocalPath:  tmpPath,
		RemotePath: p.RemotePath,
	})
	return commandResult(response)
}

func handleFsMkdir(params json.RawMessage) (any, error) {
	var p FsMkdirParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}
	if p.RemotePath == "" {
		return nil, fmt.Errorf("'remotePath' is required")
	}

	response := commands.FsMkdirCommand(commands.FsMkdirRequest{
		DeviceID:   p.DeviceID,
		BundleID:   p.BundleID,
		RemotePath: p.RemotePath,
		Parents:    p.Parents,
	})
	return commandResult(response)
}

func handleFsRm(params json.RawMessage) (any, error) {
	var p FsRmParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}
	if p.RemotePath == "" {
		return nil, fmt.Errorf("'remotePath' is required")
	}

	response := commands.FsRmCommand(commands.FsRmRequest{
		DeviceID:   p.DeviceID,
		BundleID:   p.BundleID,
		RemotePath: p.RemotePath,
		Recursive:  p.Recursive,
	})
	return commandResult(response)
}

// okResult is commandResult for commands whose success carries no data.
func okResult(response *commands.CommandResponse) (any, error) {
	if response.Status == statusError {
		return nil, fmt.Errorf("%s", response.Error)
	}

	return okResponse, nil
}

// commandResult converts a command response into the (result, error) pair a
// json-rpc handler returns.
func commandResult(response *commands.CommandResponse) (any, error) {
	if response.Status == statusError {
		return nil, fmt.Errorf("%s", response.Error)
	}

	return response.Data, nil
}
