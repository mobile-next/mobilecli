package commands

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// Network interception for clients of the JSON-RPC API, which can only send a
// request and get one reply. A session keeps the agent poll loop running in the
// daemon and buffers its events, and the client collects them by long polling.

const (
	// networkPollMaxWait stays well below the 30 seconds after which clients give up.
	networkPollMaxWait = 20 * time.Second

	// networkPageMaxBytes caps the encoded events of one poll reply. It leaves room
	// for the envelope, so that the whole reply is at most 8 MiB.
	networkPageMaxBytes = 8<<20 - 1024

	// networkFetchedEventMaxBytes caps one encoded response. A larger one is replaced by
	// an error, which must not happen to a body of the largest size with usual headers.
	networkFetchedEventMaxBytes = 6 << 20

	// networkBufferMaxBytes bounds the events nobody has acknowledged. The agent has at
	// most 256 requests paused, each with up to 256 KiB of body, and all of them fit.
	networkBufferMaxBytes = 128 << 20

	// networkMaxRequests bounds the requests a session remembers with their outcomes. A
	// forgotten one can no longer be answered. That takes 10,000 newer requests within the
	// 60 seconds the agent keeps one paused, which start again when a fetch ends.
	networkMaxRequests = 10_000

	// networkMaxFetchIDBytes keeps the error of a fetch, which carries the id, small.
	networkMaxFetchIDBytes = 256

	// networkEmptyPollMinWait tells a quiet app from one that no longer intercepts: the
	// agent holds a poll for about 30 seconds, but answers at once when it is disabled,
	// such as after the app was restarted.
	networkEmptyPollMinWait = time.Second
	networkMaxEmptyPolls    = 3

	networkShutdownWait = 3 * time.Second
)

// What can happen to a paused request, named like the agent's network.* methods.
const (
	networkFulfill  = "fulfill"
	networkContinue = "continue"
	networkAbort    = "abort"
	networkFetch    = "fetch"
)

// The events of the agent that the session itself looks at.
const (
	networkEventPaused  = "paused"
	networkEventFetched = "fetched"
)

// networkSessionLease is how long a session outlives its last poll. A variable for tests.
var networkSessionLease = 60 * time.Second

var (
	errNetworkSessionNotFound = errors.New("network session not found")
	errNetworkSessionClosed   = errors.New("network session closed")
	errNetworkSessionExpired  = errors.New("network session expired")
	errNetworkSessionFailed   = errors.New("network session failed")
)

// ─── Request types ────────────────────────────────────────────

// NetworkEnableRequest are the params for device.network.enable.
type NetworkEnableRequest struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
}

// NetworkEnableResponse identifies the session for the other device.network.* methods.
type NetworkEnableResponse struct {
	SessionID string `json:"sessionId"`
}

// NetworkPollRequest are the params for device.network.poll. Cursor acknowledges the
// events up to it; Timeout is in milliseconds.
type NetworkPollRequest struct {
	DeviceID  string `json:"deviceId"`
	SessionID string `json:"sessionId"`
	Cursor    *int64 `json:"cursor,omitempty"`
	Timeout   *int64 `json:"timeout,omitempty"`
}

// NetworkPollResponse is one page of events. Cursor goes into the next poll.
type NetworkPollResponse struct {
	Events []json.RawMessage `json:"events"`
	Cursor int64             `json:"cursor"`
}

// NetworkPausedRequest names one paused request of a session.
type NetworkPausedRequest struct {
	DeviceID  string `json:"deviceId"`
	SessionID string `json:"sessionId"`
	RequestID string `json:"requestId"`
}

// NetworkSessionFulfillRequest are the params for device.network.fulfill. Body is
// base64, and a pointer because an empty body is not the same as none.
type NetworkSessionFulfillRequest struct {
	NetworkPausedRequest
	Status  *int              `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

// NetworkSessionContinueRequest are the params for device.network.continue. Body is as
// in NetworkSessionFulfillRequest.
type NetworkSessionContinueRequest struct {
	NetworkPausedRequest
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

// NetworkSessionFetchRequest are the params for device.network.fetch. FetchID is chosen
// by the client, which makes repeating a call safe. Body is as in
// NetworkSessionFulfillRequest.
type NetworkSessionFetchRequest struct {
	NetworkPausedRequest
	FetchID string            `json:"fetchId"`
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

// NetworkSessionAbortRequest are the params for device.network.abort.
type NetworkSessionAbortRequest struct {
	NetworkPausedRequest
	ErrorCode string `json:"errorCode,omitempty"`
}

// NetworkDisableRequest are the params for device.network.disable.
type NetworkDisableRequest struct {
	DeviceID  string `json:"deviceId"`
	SessionID string `json:"sessionId"`
}

// ─── Session ──────────────────────────────────────────────────

type networkEvent struct {
	seq  int64
	data json.RawMessage
}

// networkCall is the outcome of one call to the agent about a request. err is set before
// done closes.
type networkCall struct {
	content [sha256.Size]byte
	done    chan struct{}
	err     error
}

func newNetworkCall(payload []byte) *networkCall {
	return &networkCall{content: sha256.Sum256(payload), done: make(chan struct{})}
}

// networkRequest is what happened to a request that was paused.
type networkRequest struct {
	answer   *networkCall            // nil until answered
	fetches  map[string]*networkCall // by fetch id
	fetching string                  // id of the running fetch, if any. stays when an answer ends it
}

type networkSession struct {
	id          string
	interceptor devices.NetworkInterceptable
	stopPolling context.CancelFunc
	unclaim     func()
	releaseOnce sync.Once
	lease       time.Duration

	mu           sync.Mutex
	endErr       error         // why the session is over; nil while it is open
	changed      chan struct{} // closed and replaced when an event arrives, closed at the end
	events       []networkEvent
	eventBytes   int
	lastSeq      int64 // newest event buffered
	delivered    int64 // newest event returned by a poll
	acked        int64 // newest event acknowledged, and dropped
	polls        int   // client polls in progress
	idleSince    time.Time
	leaseTimer   *time.Timer
	requests     map[string]*networkRequest // every request seen, by id
	requestOrder []string                   // oldest first
}

// startNetworkSession takes over an interceptor that is already enabled. unclaim gives
// the device back once the app has been released.
func startNetworkSession(interceptor devices.NetworkInterceptable, unclaim func()) *networkSession {
	ctx, cancel := context.WithCancel(context.Background())
	s := &networkSession{
		id:          uuid.NewString(),
		interceptor: interceptor,
		stopPolling: cancel,
		unclaim:     unclaim,
		lease:       networkSessionLease,
		changed:     make(chan struct{}),
		idleSince:   time.Now(),
		requests:    map[string]*networkRequest{},
	}
	s.mu.Lock()
	s.leaseTimer = time.AfterFunc(s.lease, s.expire)
	s.mu.Unlock()
	go s.collect(ctx)
	return s
}

// collect moves events from the agent into the buffer until the session ends.
func (s *networkSession) collect(ctx context.Context) {
	emptyPolls := 0
	for {
		start := time.Now()
		events, err := s.interceptor.NetworkPoll(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			_ = s.fail(fmt.Errorf("lost contact with the app: %w", err))
			return
		}
		if len(events) > 0 || time.Since(start) >= networkEmptyPollMinWait {
			emptyPolls = 0
		} else if emptyPolls++; emptyPolls == networkMaxEmptyPolls {
			_ = s.fail(errors.New("the app no longer intercepts requests, it may have been restarted"))
			return
		}
		for _, event := range events {
			if err := s.buffer(event); err != nil {
				_ = s.fail(err)
				return
			}
		}
	}
}

// networkEventHeader is the part of an event that the session itself looks at.
type networkEventHeader struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	FetchID   string `json:"fetchId,omitempty"`
}

// networkFetchError is the event of a fetch without a response.
type networkFetchError struct {
	networkEventHeader
	Error string `json:"error"`
}

func (s *networkSession) buffer(event json.RawMessage) error {
	// encoded the way the reply is, so that the size counted is the size sent
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("invalid event from the app: %w", err)
	}
	var header networkEventHeader
	if err := json.Unmarshal(data, &header); err != nil {
		return fmt.Errorf("invalid event from the app: %w", err)
	}
	if header.Type == networkEventFetched && len(data) > networkFetchedEventMaxBytes {
		if data, err = json.Marshal(networkFetchError{header, fmt.Sprintf("response is too large: %d bytes encoded, the limit is %d",
			len(data), networkFetchedEventMaxBytes)}); err != nil {
			return fmt.Errorf("replace a large response: %w", err)
		}
	}
	if len(data) > networkPageMaxBytes {
		return fmt.Errorf("an event of %d bytes is too large to return", len(data))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endErr != nil {
		return s.endErr
	}
	if s.eventBytes+len(data) > networkBufferMaxBytes {
		return fmt.Errorf("more than %d MiB of events were not acknowledged", networkBufferMaxBytes>>20)
	}
	s.lastSeq++
	s.events = append(s.events, networkEvent{seq: s.lastSeq, data: data})
	s.eventBytes += len(data)
	switch header.Type {
	case networkEventPaused:
		s.rememberLocked(header.RequestID)
	case networkEventFetched:
		s.fetchEndedLocked(header.RequestID, header.FetchID)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return nil
}

// poll acknowledges the events up to cursor and waits for the ones after it.
func (s *networkSession) poll(ctx context.Context, cursor *int64, wait time.Duration) (*NetworkPollResponse, error) {
	if err := s.beginPoll(cursor); err != nil {
		return nil, err
	}
	defer s.endPoll()

	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		page, changed, err := s.nextPage()
		if err != nil || len(page.Events) > 0 {
			return page, err
		}
		select {
		case <-changed:
		case <-timeout.C:
			return page, nil
		case <-ctx.Done():
			return nil, errNetworkSessionClosed
		}
	}
}

func (s *networkSession) beginPoll(cursor *int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endErr != nil {
		return s.endErr
	}
	if cursor != nil {
		// a cursor we never returned would drop events the client has not seen
		if *cursor < 0 || *cursor > s.delivered {
			return fmt.Errorf("invalid cursor %d, the last one returned is %d", *cursor, s.delivered)
		}
		s.acknowledgeLocked(*cursor)
	}
	s.polls++
	s.leaseTimer.Stop()
	return nil
}

func (s *networkSession) acknowledgeLocked(cursor int64) {
	count := 0
	for count < len(s.events) && s.events[count].seq <= cursor {
		s.eventBytes -= len(s.events[count].data)
		count++
	}
	s.events = slices.Delete(s.events, 0, count)
	s.acked = max(s.acked, cursor)
}

func (s *networkSession) endPoll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.polls--
	if s.polls == 0 && s.endErr == nil {
		s.idleSince = time.Now()
		s.leaseTimer.Reset(s.lease)
	}
}

// nextPage returns the oldest unacknowledged events that fit in one reply, and what to
// wait on when there are none.
func (s *networkSession) nextPage() (*NetworkPollResponse, <-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endErr != nil {
		return nil, nil, s.endErr
	}
	page := &NetworkPollResponse{Events: []json.RawMessage{}, Cursor: s.acked}
	size := 0
	for _, event := range s.events {
		size += len(event.data) + 1 // the comma
		if size > networkPageMaxBytes && len(page.Events) > 0 {
			break
		}
		page.Events = append(page.Events, event.data)
		page.Cursor = event.seq
	}
	s.delivered = max(s.delivered, page.Cursor)
	return page, s.changed, nil
}

// answer sends a decision (fulfill, continue or abort) to the app once. Repeating it, also
// while the first is still on its way, returns the outcome of the first.
func (s *networkSession) answer(requestID, action string, params map[string]any) error {
	payload, err := devices.EncodeNetworkAnswer(action, params)
	if err != nil {
		return err
	}
	answer := newNetworkCall(payload)

	s.mu.Lock()
	if s.endErr != nil {
		s.mu.Unlock()
		return s.endErr
	}
	request, seen := s.requests[requestID]
	if !seen {
		s.mu.Unlock()
		// not sent and not remembered, because the app may use this id later
		return fmt.Errorf("request is not paused: %s", requestID)
	}
	if previous := request.answer; previous != nil {
		s.mu.Unlock()
		<-previous.done
		if previous.err == nil && previous.content != answer.content {
			return fmt.Errorf("request already has a different answer: %s", requestID)
		}
		return previous.err
	}
	request.answer = answer
	s.mu.Unlock()

	s.deliver(answer, action, params)
	return answer.err
}

// fetch makes the app send a paused request, which stays paused. The response comes as an
// event. Repeating a fetch with the same id returns the outcome of the first call.
func (s *networkSession) fetch(requestID, fetchID string, params map[string]any) error {
	payload, err := devices.EncodeNetworkAnswer(networkFetch, params)
	if err != nil {
		return err
	}
	fetch := newNetworkCall(payload)

	s.mu.Lock()
	if s.endErr != nil {
		s.mu.Unlock()
		return s.endErr
	}
	request, seen := s.requests[requestID]
	if !seen {
		s.mu.Unlock()
		return fmt.Errorf("request is not paused: %s", requestID)
	}
	if previous := request.fetches[fetchID]; previous != nil {
		s.mu.Unlock()
		if previous.content != fetch.content {
			return fmt.Errorf("fetchId was already used for a different fetch: %s", fetchID)
		}
		<-previous.done
		return previous.err
	}
	if request.answer != nil {
		s.mu.Unlock()
		return fmt.Errorf("request is already answered: %s", requestID)
	}
	if request.fetching != "" {
		s.mu.Unlock()
		return fmt.Errorf("a fetch is already running for request: %s", requestID)
	}
	if request.fetches == nil {
		request.fetches = map[string]*networkCall{}
	}
	request.fetches[fetchID] = fetch
	request.fetching = fetchID
	s.mu.Unlock()

	s.deliver(fetch, networkFetch, params)
	if fetch.err != nil {
		s.mu.Lock()
		s.fetchEndedLocked(requestID, fetchID)
		s.mu.Unlock()
	}
	return fetch.err
}

// fetchEndedLocked lets the request be fetched again, and counts it as a new one, because
// the time to answer it starts again. The event of a fetch can come in before the reply to
// the call that started it.
func (s *networkSession) fetchEndedLocked(requestID, fetchID string) {
	request := s.requests[requestID]
	if request == nil || request.fetching != fetchID {
		return
	}
	request.fetching = ""
	oldest := slices.Index(s.requestOrder, requestID)
	s.requestOrder = append(slices.Delete(s.requestOrder, oldest, oldest+1), requestID)
}

// deliver sends a call to the agent and settles it.
func (s *networkSession) deliver(call *networkCall, action string, params map[string]any) {
	defer close(call.done)
	call.err = s.send(action, params)
	var agentErr *devices.AgentError
	if call.err != nil && !errors.As(call.err, &agentErr) {
		// nobody can tell whether the app got the call, so sending it again is not safe
		call.err = s.fail(fmt.Errorf("lost contact with the app: %w", call.err))
	}
}

// rememberLocked lets a request be answered, and forgets the oldest one when there are
// too many. One that is being fetched stays: that can take longer than any answer.
func (s *networkSession) rememberLocked(requestID string) {
	s.requests[requestID] = &networkRequest{}
	s.requestOrder = append(s.requestOrder, requestID)
	if len(s.requestOrder) > networkMaxRequests {
		oldest := slices.IndexFunc(s.requestOrder, func(id string) bool {
			request := s.requests[id]
			return request == nil || request.answer != nil || request.fetching == ""
		})
		delete(s.requests, s.requestOrder[oldest])
		s.requestOrder = slices.Delete(s.requestOrder, oldest, oldest+1)
	}
}

func (s *networkSession) send(action string, params map[string]any) error {
	switch action {
	case networkContinue:
		return s.interceptor.NetworkContinue(params)
	case networkFulfill:
		return s.interceptor.NetworkFulfill(params)
	case networkFetch:
		return s.interceptor.NetworkFetch(params)
	default:
		return s.interceptor.NetworkAbort(params)
	}
}

// ended returns why the session is over, or nil while it is open.
func (s *networkSession) ended() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endErr
}

func (s *networkSession) isOpen() bool {
	return s.ended() == nil
}

// expire ends the session unless a poll came in after the lease timer fired.
func (s *networkSession) expire() {
	s.mu.Lock()
	if s.polls > 0 || time.Since(s.idleSince) < s.lease {
		s.mu.Unlock()
		return
	}
	s.endLocked(fmt.Errorf("%w: no poll for %s", errNetworkSessionExpired, s.lease))
	s.mu.Unlock()
	s.release()
}

// fail ends the session without waiting for the app to be released, and returns why
// the session ended, which is not cause if it was already over.
func (s *networkSession) fail(cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLocked(fmt.Errorf("%w: %w", errNetworkSessionFailed, cause))
	go s.release()
	return s.endErr
}

// close ends the session and returns once the app has been released.
func (s *networkSession) close() {
	s.mu.Lock()
	s.endLocked(errNetworkSessionClosed)
	s.mu.Unlock()
	s.release()
}

func (s *networkSession) endLocked(reason error) {
	if s.endErr != nil {
		return
	}
	utils.Verbose("network session %s ended: %v", s.id, reason)
	s.endErr = reason
	s.events = nil
	s.eventBytes = 0
	s.requests = nil
	s.requestOrder = nil
	s.leaseTimer.Stop()
	close(s.changed)
}

// release turns interception off, so that no request stays paused, and only then lets
// the next listener in. Every caller returns after that is done.
func (s *networkSession) release() {
	s.releaseOnce.Do(func() {
		s.stopPolling()
		// if this fails the app is gone or suspended. the agent releases every request
		// 15 seconds after its last poll ended, which can take 30 seconds
		if err := s.interceptor.NetworkDisable(); err != nil {
			utils.Info("network session %s: disable interception: %v", s.id, err)
		}
		s.unclaim()
	})
}

// networkSessions holds the newest session of each device by device id. An ended one
// stays until the next, so that its client can be told why it ended.
var (
	networkSessionsMu sync.Mutex
	networkSessions   = map[string]*networkSession{}
)

func deviceNetworkSession(deviceID string) *networkSession {
	networkSessionsMu.Lock()
	defer networkSessionsMu.Unlock()
	return networkSessions[deviceID]
}

func findNetworkSession(deviceID, sessionID string) (*networkSession, error) {
	if deviceID == "" {
		return nil, fmt.Errorf("deviceId is required")
	}
	if sessionID == "" {
		return nil, fmt.Errorf("sessionId is required")
	}
	session := deviceNetworkSession(deviceID)
	if session == nil || session.id != sessionID {
		return nil, fmt.Errorf("%w: %s", errNetworkSessionNotFound, sessionID)
	}
	return session, nil
}

func allNetworkSessions() []*networkSession {
	networkSessionsMu.Lock()
	defer networkSessionsMu.Unlock()
	sessions := make([]*networkSession, 0, len(networkSessions))
	for _, session := range networkSessions {
		sessions = append(sessions, session)
	}
	return sessions
}

// HasOpenNetworkSession reports whether an app is being intercepted for an API client.
func HasOpenNetworkSession() bool {
	return slices.ContainsFunc(allNetworkSessions(), (*networkSession).isOpen)
}

// CloseNetworkSessions releases every intercepted app when the daemon stops.
func CloseNetworkSessions() {
	var wg sync.WaitGroup
	for _, session := range allNetworkSessions() {
		wg.Go(session.close)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(networkShutdownWait):
		utils.Info("timed out turning network interception off")
	}
}

// ─── Commands ─────────────────────────────────────────────────

// NetworkEnableCommand attaches to the app in front, which must be req.BundleID, and
// returns a session once its requests are being paused.
func NetworkEnableCommand(req NetworkEnableRequest) *CommandResponse {
	if req.DeviceID == "" {
		return NewErrorResponse(fmt.Errorf("deviceId is required"))
	}
	if req.BundleID == "" {
		return NewErrorResponse(fmt.Errorf("bundleId is required"))
	}
	provider, deviceID, err := networkProvider(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}
	session, err := openNetworkSession(provider, deviceID, req)
	if err != nil {
		return NewErrorResponse(err)
	}
	return NewSuccessResponse(NetworkEnableResponse{SessionID: session.id})
}

func openNetworkSession(provider devices.NetworkInterceptorProvider, deviceID string, req NetworkEnableRequest) (*networkSession, error) {
	// a client that was just told its session is over may be faster than the release
	if previous := deviceNetworkSession(deviceID); previous != nil && !previous.isOpen() {
		previous.release()
	}
	unclaim, err := claimNetworkListener(deviceID)
	if err != nil {
		return nil, err
	}
	interceptor, err := provider.NetworkInterceptor(req.BundleID)
	if err != nil {
		unclaim()
		return nil, err
	}
	// a daemon that was killed leaves a poll waiting in the app, which would take the
	// first events. disabling ends it
	if err := interceptor.NetworkDisable(); err != nil {
		unclaim()
		return nil, fmt.Errorf("reset network interception: %w", err)
	}
	// no routes: every request is paused, and which ones matter is up to the client
	if err := interceptor.NetworkEnable(nil); err != nil {
		// it may have been turned on even though the reply was lost
		_ = interceptor.NetworkDisable()
		unclaim()
		return nil, fmt.Errorf("enable network interception: %w", err)
	}
	// a session that fails right away gives the device back, so hold the lock to keep the
	// next one from being registered first and then replaced by this one
	networkSessionsMu.Lock()
	defer networkSessionsMu.Unlock()
	session := startNetworkSession(interceptor, unclaim)
	networkSessions[deviceID] = session
	return session, nil
}

// NetworkPollCommand returns the events after req.Cursor, waiting for one if there are none.
func NetworkPollCommand(ctx context.Context, req NetworkPollRequest) *CommandResponse {
	session, err := findNetworkSession(req.DeviceID, req.SessionID)
	if err != nil {
		return NewErrorResponse(err)
	}
	wait := networkPollMaxWait
	if req.Timeout != nil {
		milliseconds := min(max(*req.Timeout, 0), networkPollMaxWait.Milliseconds())
		wait = time.Duration(milliseconds) * time.Millisecond
	}
	page, err := session.poll(ctx, req.Cursor, wait)
	if err != nil {
		return NewErrorResponse(err)
	}
	return NewSuccessResponse(page)
}

// NetworkSessionFulfillCommand answers a paused request with a synthetic response.
func NetworkSessionFulfillCommand(req NetworkSessionFulfillRequest) *CommandResponse {
	return answerNetworkRequest(req.NetworkPausedRequest, networkFulfill, req.agentParams)
}

// NetworkSessionContinueCommand lets a paused request proceed, with optional overrides.
func NetworkSessionContinueCommand(req NetworkSessionContinueRequest) *CommandResponse {
	return answerNetworkRequest(req.NetworkPausedRequest, networkContinue, req.agentParams)
}

// NetworkSessionAbortCommand fails a paused request.
func NetworkSessionAbortCommand(req NetworkSessionAbortRequest) *CommandResponse {
	return answerNetworkRequest(req.NetworkPausedRequest, networkAbort, req.agentParams)
}

// NetworkSessionFetchCommand makes the app send a paused request, with optional overrides,
// and returns before the response is there.
func NetworkSessionFetchCommand(req NetworkSessionFetchRequest) *CommandResponse {
	return callAboutNetworkRequest(req.NetworkPausedRequest, req.agentParams, func(session *networkSession, params map[string]any) error {
		return session.fetch(req.RequestID, req.FetchID, params)
	})
}

func answerNetworkRequest(paused NetworkPausedRequest, action string, agentParams func() (map[string]any, error)) *CommandResponse {
	return callAboutNetworkRequest(paused, agentParams, func(session *networkSession, params map[string]any) error {
		return session.answer(paused.RequestID, action, params)
	})
}

// callAboutNetworkRequest checks the session before anything else, so that a client always
// learns that its session is over. agentParams reports everything the agent would reject,
// because a decision that reached the agent cannot be corrected.
func callAboutNetworkRequest(paused NetworkPausedRequest, agentParams func() (map[string]any, error), call func(*networkSession, map[string]any) error) *CommandResponse {
	session, err := findNetworkSession(paused.DeviceID, paused.SessionID)
	if err != nil {
		return NewErrorResponse(err)
	}
	if err := session.ended(); err != nil {
		return NewErrorResponse(err)
	}
	if paused.RequestID == "" {
		return NewErrorResponse(fmt.Errorf("requestId is required"))
	}
	params, err := agentParams()
	if err != nil {
		return NewErrorResponse(err)
	}
	params[networkRequestIDParam] = paused.RequestID
	if err := call(session, params); err != nil {
		return NewErrorResponse(err)
	}
	return NewSuccessResponse(OK)
}

func (req NetworkSessionFulfillRequest) agentParams() (map[string]any, error) {
	status := 200
	if req.Status != nil {
		status = *req.Status
	}
	if status < 100 || status > 599 {
		return nil, fmt.Errorf("status must be an HTTP status code")
	}
	params := map[string]any{"status": status}
	return params, addHeadersAndBody(params, req.Headers, req.Body)
}

func (req NetworkSessionContinueRequest) agentParams() (map[string]any, error) {
	return requestOverrides(req.URL, req.Method, req.Headers, req.Body)
}

func (req NetworkSessionFetchRequest) agentParams() (map[string]any, error) {
	if req.FetchID == "" {
		return nil, fmt.Errorf("fetchId is required")
	}
	if len(req.FetchID) > networkMaxFetchIDBytes {
		return nil, fmt.Errorf("fetchId is too long: %d bytes, the limit is %d", len(req.FetchID), networkMaxFetchIDBytes)
	}
	params, err := requestOverrides(req.URL, req.Method, req.Headers, req.Body)
	params["fetchId"] = req.FetchID
	return params, err
}

func requestOverrides(url, method string, headers map[string]string, body *string) (map[string]any, error) {
	params := map[string]any{}
	if url != "" {
		params["url"] = url
	}
	if method != "" {
		params["method"] = method
	}
	return params, addHeadersAndBody(params, headers, body)
}

func (req NetworkSessionAbortRequest) agentParams() (map[string]any, error) {
	params := map[string]any{}
	if req.ErrorCode != "" {
		params["errorCode"] = req.ErrorCode
	}
	return params, nil
}

func addHeadersAndBody(params map[string]any, headers map[string]string, body *string) error {
	if len(headers) > 0 {
		params["headers"] = headers
	}
	if body == nil {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(*body)
	if err != nil {
		return fmt.Errorf("body must be base64")
	}
	if len(decoded) > devices.MaxNetworkBodyBytes {
		return fmt.Errorf("body is too large: %d bytes, the limit is %d", len(decoded), devices.MaxNetworkBodyBytes)
	}
	// go accepts line breaks, the iOS agent does not
	params["body"] = base64.StdEncoding.EncodeToString(decoded)
	return nil
}

// NetworkDisableCommand ends a session and releases its paused requests. A session that
// is already over, or was replaced, leaves nothing to do.
func NetworkDisableCommand(req NetworkDisableRequest) *CommandResponse {
	session, err := findNetworkSession(req.DeviceID, req.SessionID)
	if errors.Is(err, errNetworkSessionNotFound) {
		return NewSuccessResponse(OK)
	}
	if err != nil {
		return NewErrorResponse(err)
	}
	session.close()
	return NewSuccessResponse(OK)
}
