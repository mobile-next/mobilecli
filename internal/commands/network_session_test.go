package commands

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sentAnswer struct {
	action string
	params map[string]any
}

// fakeAgent is an app that emits the events a test pushes and records what it is told.
type fakeAgent struct {
	events    chan json.RawMessage
	pollErr   chan error
	answerErr error
	holdUntil chan struct{} // answers wait for this when set

	mu       sync.Mutex
	inFront  string
	routes   []devices.NetworkRoute
	answers  []sentAnswer
	enabled  bool
	disables int
}

func (f *fakeAgent) NetworkInterceptor(bundleID string) (devices.NetworkInterceptable, error) {
	if bundleID != "" && bundleID != f.inFront {
		return nil, fmt.Errorf("app %s is not in the foreground, %s is", bundleID, f.inFront)
	}
	return f, nil
}

func (f *fakeAgent) NetworkEnable(routes []devices.NetworkRoute) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes = routes
	f.enabled = true
	return nil
}

func (f *fakeAgent) NetworkDisable() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled = false
	f.disables++
	return nil
}

func (f *fakeAgent) NetworkPoll(ctx context.Context) ([]json.RawMessage, error) {
	select {
	case event := <-f.events:
		return []json.RawMessage{event}, nil
	case err := <-f.pollErr:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *fakeAgent) record(action string, params map[string]any) error {
	f.mu.Lock()
	f.answers = append(f.answers, sentAnswer{action, params})
	f.mu.Unlock()
	if f.holdUntil != nil {
		<-f.holdUntil
	}
	return f.answerErr
}

func (f *fakeAgent) NetworkContinue(params map[string]any) error { return f.record("continue", params) }
func (f *fakeAgent) NetworkFulfill(params map[string]any) error  { return f.record("fulfill", params) }
func (f *fakeAgent) NetworkAbort(params map[string]any) error    { return f.record("abort", params) }
func (f *fakeAgent) NetworkFetch(params map[string]any) error    { return f.record("fetch", params) }

func (f *fakeAgent) sent() []sentAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentAnswer(nil), f.answers...)
}

func (f *fakeAgent) isEnabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

// pause makes the app send requests.
func (f *fakeAgent) pause(ids ...string) {
	for _, id := range ids {
		f.events <- json.RawMessage(fmt.Sprintf(`{"type":"paused","requestId":%q}`, id))
	}
}

// fetched makes the app report the response of a fetch.
func (f *fakeAgent) fetched(id, fetchID string) {
	f.events <- json.RawMessage(fmt.Sprintf(`{"type":"fetched","requestId":%q,"fetchId":%q,"status":200,"body":""}`, id, fetchID))
}

const testApp = "com.example.app"

// networkTest is one session on its own device.
type networkTest struct {
	t       *testing.T
	agent   *fakeAgent
	session *networkSession
	device  string
}

func newFakeAgent() *fakeAgent {
	return &fakeAgent{events: make(chan json.RawMessage, 64), pollErr: make(chan error, 1), inFront: testApp}
}

func startNetworkTest(t *testing.T, agent *fakeAgent) *networkTest {
	t.Helper()
	n := &networkTest{t: t, agent: agent, device: t.Name()}
	n.session = n.open()
	t.Cleanup(func() { n.session.close() })
	return n
}

func (n *networkTest) open() *networkSession {
	n.t.Helper()
	session, err := openNetworkSession(n.agent, n.device, NetworkEnableRequest{BundleID: testApp})
	require.NoError(n.t, err)
	return session
}

// pause pauses requests and waits until they can be answered.
func (n *networkTest) pause(ids ...string) {
	n.t.Helper()
	n.agent.pause(ids...)
	last := ids[len(ids)-1]
	require.Eventually(n.t, func() bool {
		n.session.mu.Lock()
		defer n.session.mu.Unlock()
		_, seen := n.session.requests[last]
		return seen
	}, 5*time.Second, time.Millisecond)
}

func (n *networkTest) poll(cursor, timeout int64) (*NetworkPollResponse, error) {
	req := NetworkPollRequest{DeviceID: n.device, SessionID: n.session.id, Timeout: &timeout}
	if cursor >= 0 {
		req.Cursor = &cursor
	}
	response := NetworkPollCommand(context.Background(), req)
	if response.Status == "error" {
		return nil, errors.New(response.Error)
	}
	page, ok := response.Data.(*NetworkPollResponse)
	require.True(n.t, ok)
	return page, nil
}

// pollFor polls until the reply has count events, so it does not depend on timing.
func (n *networkTest) pollFor(cursor int64, count int) *NetworkPollResponse {
	n.t.Helper()
	var page *NetworkPollResponse
	require.Eventually(n.t, func() bool {
		var err error
		page, err = n.poll(cursor, 0)
		require.NoError(n.t, err)
		return len(page.Events) == count
	}, 5*time.Second, time.Millisecond)
	return page
}

func (n *networkTest) paused(id string) NetworkPausedRequest {
	return NetworkPausedRequest{DeviceID: n.device, SessionID: n.session.id, RequestID: id}
}

func (n *networkTest) fulfill(id string, req NetworkSessionFulfillRequest) error {
	req.NetworkPausedRequest = n.paused(id)
	return errorOf(NetworkSessionFulfillCommand(req))
}

func (n *networkTest) proceed(id string, req NetworkSessionContinueRequest) error {
	req.NetworkPausedRequest = n.paused(id)
	return errorOf(NetworkSessionContinueCommand(req))
}

func (n *networkTest) fetch(id, fetchID string, req NetworkSessionFetchRequest) error {
	req.NetworkPausedRequest = n.paused(id)
	req.FetchID = fetchID
	return errorOf(NetworkSessionFetchCommand(req))
}

func (n *networkTest) abort(id, errorCode string) error {
	return errorOf(NetworkSessionAbortCommand(NetworkSessionAbortRequest{n.paused(id), errorCode}))
}

// answerEveryWay calls every method about a request, which have to refuse a session alike.
func (n *networkTest) answerEveryWay(id string) []error {
	badStatus, notBase64 := 0, "{}"
	return []error{
		n.fulfill(id, NetworkSessionFulfillRequest{}),
		n.proceed(id, NetworkSessionContinueRequest{}),
		n.abort(id, ""),
		n.fetch(id, "a", NetworkSessionFetchRequest{}),
		// the session comes first, also when the rest is wrong
		n.fulfill(id, NetworkSessionFulfillRequest{Status: &badStatus}),
		n.proceed(id, NetworkSessionContinueRequest{Body: &notBase64}),
		n.abort("", ""),
		n.fetch(id, "", NetworkSessionFetchRequest{}),
	}
}

func errorOf(response *CommandResponse) error {
	if response.Status == "error" {
		return errors.New(response.Error)
	}
	return nil
}

func requestIDs(t *testing.T, page *NetworkPollResponse) []string {
	t.Helper()
	ids := []string{}
	for _, raw := range page.Events {
		var event struct{ RequestID string }
		require.NoError(t, json.Unmarshal(raw, &event))
		ids = append(ids, event.RequestID)
	}
	return ids
}

func TestNetworkSessionPausesEveryRequest(t *testing.T) {
	// routes are for the client to match, also when it sends some
	var req NetworkEnableRequest
	require.NoError(t, json.Unmarshal([]byte(`{"bundleId":"`+testApp+`","routes":[{"url":"**/never-match/**"}]}`), &req))
	agent := newFakeAgent()
	session, err := openNetworkSession(agent, t.Name(), req)
	require.NoError(t, err)
	defer session.close()
	assert.Empty(t, agent.routes)
}

func TestNetworkPollReplaysEventsUntilTheyAreAcknowledged(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.agent.pause("1", "2")
	first := n.pollFor(-1, 2)
	assert.Equal(t, []string{"1", "2"}, requestIDs(t, first))

	// the reply was lost: asking again with the cursor the client still has
	again := n.pollFor(0, 2)
	assert.Equal(t, first, again)

	n.agent.pause("3")
	next := n.pollFor(first.Cursor, 1)
	assert.Equal(t, []string{"3"}, requestIDs(t, next))

	// a late repeat of an old poll must not take back or skip anything
	assert.Equal(t, next, n.pollFor(first.Cursor, 1))

	empty, err := n.poll(next.Cursor, 0)
	require.NoError(t, err)
	assert.NotNil(t, empty.Events, "events has to be [] in the reply, not null")
	assert.Equal(t, next.Cursor, empty.Cursor)
}

func TestNetworkPollRefusesACursorItNeverReturned(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.agent.pause("1")
	page := n.pollFor(-1, 1)
	_, err := n.poll(page.Cursor+1, 0)
	require.ErrorContains(t, err, "invalid cursor 2")
	assert.Equal(t, []string{"1"}, requestIDs(t, n.pollFor(-1, 1)))
}

func TestNetworkPollWaitsForAnEvent(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	go func() {
		time.Sleep(50 * time.Millisecond)
		n.agent.pause("1")
	}()
	page, err := n.poll(-1, 10_000)
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, requestIDs(t, page))
}

func TestNetworkPollPagesLargeEvents(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	const total = 30
	// & is six bytes once encoded, so counting the raw size would overshoot
	body := strings.Repeat("&", 100_000)
	for i := range total {
		n.agent.events <- json.RawMessage(fmt.Sprintf(`{"requestId":"%d","body":"%s"}`, i, body))
	}
	seen := 0
	cursor := int64(0)
	pages := 0
	for seen < total {
		page, err := n.poll(cursor, 5_000)
		require.NoError(t, err)
		require.NotEmpty(t, page.Events)
		reply, err := json.Marshal(page)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(reply), 8<<20)
		for _, id := range requestIDs(t, page) {
			assert.Equal(t, fmt.Sprint(seen), id)
			seen++
		}
		cursor = page.Cursor
		pages++
	}
	assert.Greater(t, pages, 1)
}

func TestNetworkSessionFailsWhenEventsPileUp(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	event := json.RawMessage(`{"requestId":"1"}`)
	// almost full already: really sending 128 MiB takes too long on a busy machine
	n.session.mu.Lock()
	n.session.eventBytes = networkBufferMaxBytes - len(event)
	n.session.mu.Unlock()

	n.agent.events <- event
	n.pollFor(-1, 1) // exactly full is fine

	n.agent.events <- event
	require.Eventually(t, func() bool { return !n.session.isOpen() }, 5*time.Second, 5*time.Millisecond)
	_, err := n.poll(-1, 0)
	require.ErrorContains(t, err, "network session failed: more than 128 MiB of events were not acknowledged")
}

func TestRepeatedNetworkAnswerIsSentOnce(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	require.NoError(t, n.abort("1", ""))
	require.NoError(t, n.abort("1", ""))
	assert.Len(t, n.agent.sent(), 1)

	const want = "request already has a different answer: 1"
	require.EqualError(t, n.abort("1", "timedout"), want)
	require.EqualError(t, n.proceed("1", NetworkSessionContinueRequest{}), want)
	require.EqualError(t, n.fulfill("1", NetworkSessionFulfillRequest{}), want)
	assert.Len(t, n.agent.sent(), 1)
}

func TestConcurrentNetworkAnswersShareOneOutcome(t *testing.T) {
	for _, outcome := range []error{nil, &devices.AgentError{Code: -32602, Message: "request is not paused: 1"}} {
		t.Run(fmt.Sprint(outcome), func(t *testing.T) {
			agent := newFakeAgent()
			agent.answerErr = outcome
			agent.holdUntil = make(chan struct{})
			n := startNetworkTest(t, agent)
			n.pause("1")

			results := make(chan error, 5)
			for range cap(results) {
				go func() { results <- n.proceed("1", NetworkSessionContinueRequest{}) }()
			}
			require.Eventually(t, func() bool { return len(agent.sent()) == 1 }, 5*time.Second, time.Millisecond)
			select {
			case err := <-results:
				t.Fatalf("answered before the app did: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(agent.holdUntil)
			for range cap(results) {
				err := <-results
				if outcome == nil {
					require.NoError(t, err)
				} else {
					require.EqualError(t, err, outcome.Error())
				}
			}
			assert.Len(t, agent.sent(), 1)
			assert.True(t, n.session.isOpen(), "the app saying no is not lost contact")
		})
	}
}

func TestRememberedNetworkRequestsAreBounded(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	ids := make([]string, networkMaxRequests+10)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	n.pause(ids...)
	newest := ids[len(ids)-1]
	require.NoError(t, n.abort(newest, ""))
	require.NoError(t, n.abort(newest, ""))
	require.EqualError(t, n.abort("0", ""), "request is not paused: 0")
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	assert.Len(t, n.session.requests, networkMaxRequests)
	assert.Len(t, n.session.requestOrder, networkMaxRequests)
}

func TestRequestIsRememberedDuringAndAfterAFetch(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("slow")
	require.NoError(t, n.fetch("slow", "a", NetworkSessionFetchRequest{}))
	ids := make([]string, networkMaxRequests)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	n.pause(ids...)
	n.agent.fetched("slow", "a")
	n.pause("next")
	require.NoError(t, n.abort("slow", ""))
	require.EqualError(t, n.abort("0", ""), "request is not paused: 0")
}

func TestRequestAnsweredDuringAFetchCanBeForgotten(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("answered")
	require.NoError(t, n.fetch("answered", "a", NetworkSessionFetchRequest{}))
	require.NoError(t, n.abort("answered", "")) // and so the app sends no event for the fetch
	ids := make([]string, networkMaxRequests)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	n.pause(ids...)
	require.EqualError(t, n.abort("answered", ""), "request is not paused: answered")
	require.NoError(t, n.abort("0", ""))
}

func TestAnswerToAnUnknownNetworkRequestIsNotRemembered(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	require.EqualError(t, n.abort("1", ""), "request is not paused: 1")
	assert.Empty(t, n.agent.sent())
	n.pause("1")
	require.NoError(t, n.abort("1", ""))
}

func TestNetworkAnswerParams(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("empty", "none", "continue", "abort")
	empty, status := "", 404
	require.NoError(t, n.fulfill("empty", NetworkSessionFulfillRequest{Status: &status, Body: &empty}))
	require.NoError(t, n.fulfill("none", NetworkSessionFulfillRequest{}))
	require.NoError(t, n.proceed("continue", NetworkSessionContinueRequest{Body: &empty,
		URL: "https://b.example", Method: "PUT", Headers: map[string]string{"A": "1"}}))
	require.NoError(t, n.abort("abort", "timedout"))
	assert.Equal(t, []sentAnswer{
		{"fulfill", map[string]any{"requestId": "empty", "status": 404, "body": ""}},
		{"fulfill", map[string]any{"requestId": "none", "status": 200}},
		{"continue", map[string]any{"requestId": "continue", "body": "", "url": "https://b.example", "method": "PUT", "headers": map[string]string{"A": "1"}}},
		{"abort", map[string]any{"requestId": "abort", "errorCode": "timedout"}},
	}, n.agent.sent())
}

func TestRejectedNetworkAnswerCanBeCorrected(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	largest := base64.StdEncoding.EncodeToString(make([]byte, devices.MaxNetworkBodyBytes))
	tooLarge := base64.StdEncoding.EncodeToString(make([]byte, devices.MaxNetworkBodyBytes+1))
	manyHeaders := map[string]string{"X": strings.Repeat("x", 1<<20)}
	notBase64, badStatus := "{}", 0
	for want, err := range map[string]error{
		"body is too large: 4194305 bytes":   n.fulfill("1", NetworkSessionFulfillRequest{Body: &tooLarge}),
		"answer is too large":                n.fulfill("1", NetworkSessionFulfillRequest{Body: &largest, Headers: manyHeaders}),
		"body must be base64":                n.proceed("1", NetworkSessionContinueRequest{Body: &notBase64}),
		"status must be an HTTP status code": n.fulfill("1", NetworkSessionFulfillRequest{Status: &badStatus}),
		"requestId is required":              n.abort("", ""),
	} {
		require.ErrorContains(t, err, want)
	}
	require.ErrorContains(t, n.abort("1", strings.Repeat("x", 6<<20)), "answer is too large")
	assert.Empty(t, n.agent.sent())
	require.NoError(t, n.fulfill("1", NetworkSessionFulfillRequest{Body: &largest}))
	assert.Len(t, n.agent.sent(), 1)
}

func TestNetworkFetchParams(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1", "2")
	empty, notBase64 := "", "{}"
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	require.NoError(t, n.fetch("2", "a", NetworkSessionFetchRequest{Body: &empty,
		URL: "https://b.example", Method: "PUT", Headers: map[string]string{"A": "1"}}))
	require.EqualError(t, n.fetch("1", "", NetworkSessionFetchRequest{}), "fetchId is required")
	require.EqualError(t, n.fetch("1", strings.Repeat("x", 257), NetworkSessionFetchRequest{}), "fetchId is too long: 257 bytes, the limit is 256")
	require.EqualError(t, n.fetch("1", "b", NetworkSessionFetchRequest{Body: &notBase64}), "body must be base64")
	require.EqualError(t, n.fetch("3", "a", NetworkSessionFetchRequest{}), "request is not paused: 3")
	assert.Equal(t, []sentAnswer{
		{"fetch", map[string]any{"requestId": "1", "fetchId": "a"}},
		{"fetch", map[string]any{"requestId": "2", "fetchId": "a", "body": "", "url": "https://b.example", "method": "PUT", "headers": map[string]string{"A": "1"}}},
	}, n.agent.sent())
}

func TestRepeatedNetworkFetchIsSentOnce(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	require.EqualError(t, n.fetch("1", "a", NetworkSessionFetchRequest{Method: "PUT"}), "fetchId was already used for a different fetch: a")
	require.EqualError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}), "a fetch is already running for request: 1")
	assert.Len(t, n.agent.sent(), 1)

	// once the response is there the request can be fetched again, and the old id is still known
	n.agent.fetched("1", "a")
	page := n.pollFor(-1, 2)
	assert.JSONEq(t, `{"type":"fetched","requestId":"1","fetchId":"a","status":200,"body":""}`, string(page.Events[1]))
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	require.NoError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}))
	assert.Len(t, n.agent.sent(), 2)

	// and answered, once
	require.NoError(t, n.abort("1", ""))
	require.NoError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}))
	require.EqualError(t, n.fetch("1", "c", NetworkSessionFetchRequest{}), "request is already answered: 1")
	assert.Len(t, n.agent.sent(), 3)
}

func TestConcurrentNetworkFetchesShareOneOutcome(t *testing.T) {
	agent := newFakeAgent()
	agent.holdUntil = make(chan struct{})
	n := startNetworkTest(t, agent)
	n.pause("1")
	results := make(chan error, 5)
	for range cap(results) {
		go func() { results <- n.fetch("1", "a", NetworkSessionFetchRequest{}) }()
	}
	require.Eventually(t, func() bool { return len(agent.sent()) == 1 }, 5*time.Second, time.Millisecond)
	// a fast response is there before the reply to the call
	n.agent.fetched("1", "a")
	n.pollFor(-1, 2)
	close(agent.holdUntil)
	for range cap(results) {
		require.NoError(t, <-results)
	}
	require.NoError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}))
	assert.Len(t, agent.sent(), 2)
}

func TestFetchedEventKeepsTheAnswer(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	require.NoError(t, n.fulfill("1", NetworkSessionFulfillRequest{}))
	n.agent.fetched("1", "a")
	n.agent.fetched("unknown", "a")
	n.pollFor(-1, 3)
	require.NoError(t, n.fulfill("1", NetworkSessionFulfillRequest{}))
	require.EqualError(t, n.abort("1", ""), "request already has a different answer: 1")
	require.EqualError(t, n.abort("unknown", ""), "request is not paused: unknown")
	assert.Len(t, n.agent.sent(), 2)
}

func TestRefusedNetworkFetchCanBeTriedAgain(t *testing.T) {
	agent := newFakeAgent()
	agent.answerErr = &devices.AgentError{Code: -32602, Message: "request body can only be sent once: 1"}
	n := startNetworkTest(t, agent)
	n.pause("1")
	for range 2 {
		require.EqualError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}), "agent error -32602: request body can only be sent once: 1")
	}
	assert.Len(t, agent.sent(), 1)
	agent.answerErr = nil
	require.NoError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}))
}

func TestNetworkSessionFailsWhenContactIsLostDuringAFetchCall(t *testing.T) {
	agent := newFakeAgent()
	agent.answerErr = errors.New("connection refused")
	n := startNetworkTest(t, agent)
	n.pause("1")
	const want = "network session failed: lost contact with the app: connection refused"
	require.EqualError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}), want)
	require.EqualError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}), want)
}

func TestOversizedResponseBecomesAnError(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	require.NoError(t, n.fetch("1", "a", NetworkSessionFetchRequest{}))
	n.agent.events <- json.RawMessage(`{"type":"fetched","requestId":"1","fetchId":"a","headers":{"X":"` + strings.Repeat("x", 9<<20) + `"}}`)
	page := n.pollFor(-1, 2)
	assert.JSONEq(t, `{"type":"fetched","requestId":"1","fetchId":"a",
		"error":"response is too large: 9437251 bytes encoded, the limit is 6291456"}`, string(page.Events[1]))
	// neither the session nor the request is lost
	require.NoError(t, n.fetch("1", "b", NetworkSessionFetchRequest{}))
}

func TestLargestResponseFitsInAPoll(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	n.pause("1")
	body := base64.StdEncoding.EncodeToString(make([]byte, devices.MaxNetworkBodyBytes))
	n.agent.events <- json.RawMessage(`{"type":"fetched","requestId":"1","fetchId":"a","headers":{"X":"` +
		strings.Repeat("x", 500_000) + `"},"body":"` + body + `"}`)
	page := n.pollFor(-1, 2)
	assert.Contains(t, string(page.Events[1]), body)
}

func TestNetworkSessionIsOnlyFoundByItsOwnID(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	own := n.session
	n.session = &networkSession{id: "other"}
	_, err := n.poll(-1, 0)
	require.EqualError(t, err, "network session not found: other")
	for _, err := range n.answerEveryWay("1") {
		require.EqualError(t, err, "network session not found: other")
	}

	// disabling a session that is not there must not touch the one that is
	response := NetworkDisableCommand(NetworkDisableRequest{DeviceID: n.device, SessionID: "other"})
	assert.Equal(t, "ok", response.Status)
	assert.True(t, own.isOpen())
	n.session = own
}

func TestReplacedNetworkSessionIsRefused(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	old := n.session
	old.close()
	n.session = n.open()
	response := NetworkPollCommand(context.Background(), NetworkPollRequest{DeviceID: n.device, SessionID: old.id})
	assert.Equal(t, "network session not found: "+old.id, response.Error)
	NetworkDisableCommand(NetworkDisableRequest{DeviceID: n.device, SessionID: old.id})
	assert.True(t, n.agent.isEnabled())
}

func TestDisableNetworkSessionIsRepeatable(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	waiting := make(chan error, 1)
	go func() {
		_, err := n.poll(-1, 20_000)
		waiting <- err
	}()
	assert.True(t, HasOpenNetworkSession())
	for range 2 {
		response := NetworkDisableCommand(NetworkDisableRequest{DeviceID: n.device, SessionID: n.session.id})
		assert.Equal(t, "ok", response.Status)
	}
	require.EqualError(t, <-waiting, "network session closed")
	for _, err := range n.answerEveryWay("1") {
		require.EqualError(t, err, "network session closed")
	}
	assert.Equal(t, 2, n.agent.disables, "one reset before enabling, one release")
	assert.False(t, HasOpenNetworkSession())
}

func TestNetworkSessionExpiresWithoutPolls(t *testing.T) {
	lease := networkSessionLease
	networkSessionLease = 200 * time.Millisecond
	t.Cleanup(func() { networkSessionLease = lease })
	n := startNetworkTest(t, newFakeAgent())

	// a poll in progress counts as activity, however long it takes
	_, err := n.poll(-1, 500)
	require.NoError(t, err)
	assert.True(t, n.agent.isEnabled())

	require.Eventually(t, func() bool { return !n.agent.isEnabled() }, 5*time.Second, 5*time.Millisecond)
	_, err = n.poll(-1, 0)
	require.EqualError(t, err, "network session expired: no poll for 200ms")
	require.EqualError(t, n.abort("1", ""), err.Error())
}

func TestNetworkSessionFailsWhenContactIsLost(t *testing.T) {
	t.Run("while polling", func(t *testing.T) {
		n := startNetworkTest(t, newFakeAgent())
		n.agent.pollErr <- errors.New("connection refused")
		_, err := n.poll(-1, 10_000)
		require.EqualError(t, err, "network session failed: lost contact with the app: connection refused")
		// the client may start over right away
		n.session = n.open()
	})
	t.Run("while answering", func(t *testing.T) {
		agent := newFakeAgent()
		agent.answerErr = errors.New("connection refused")
		n := startNetworkTest(t, agent)
		n.pause("1")
		const want = "network session failed: lost contact with the app: connection refused"
		require.EqualError(t, n.abort("1", ""), want)
		_, err := n.poll(-1, 0)
		require.EqualError(t, err, want)
	})
	t.Run("when the app stopped intercepting", func(t *testing.T) {
		n := startNetworkTest(t, newFakeAgent())
		for range networkMaxEmptyPolls {
			n.agent.pollErr <- nil
		}
		_, err := n.poll(-1, 10_000)
		require.ErrorContains(t, err, "network session failed: the app no longer intercepts requests")
	})
}

func TestNetworkSessionSharesTheListenerLockWithTheCLI(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	_, err := claimNetworkListener(n.device)
	require.ErrorContains(t, err, "already running")

	n.session.close()
	release, err := claimNetworkListener(n.device)
	require.NoError(t, err)
	_, err = openNetworkSession(n.agent, n.device, NetworkEnableRequest{BundleID: testApp})
	require.ErrorContains(t, err, "already running")
	release()
}

func TestNetworkEnableRefusesAnotherAppInFront(t *testing.T) {
	agent := newFakeAgent()
	agent.inFront = "com.android.permissioncontroller"
	_, err := openNetworkSession(agent, t.Name(), NetworkEnableRequest{BundleID: testApp})
	require.EqualError(t, err, "app com.example.app is not in the foreground, com.android.permissioncontroller is")
	release, err := claimNetworkListener(t.Name())
	require.NoError(t, err, "a refused session must give the device back")
	release()
}

func TestCloseNetworkSessionsReleasesTheApp(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	CloseNetworkSessions()
	assert.False(t, n.agent.isEnabled())
	assert.False(t, HasOpenNetworkSession())
}

func TestNetworkPollEndsWithItsClient(t *testing.T) {
	n := startNetworkTest(t, newFakeAgent())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := NetworkPollCommand(ctx, NetworkPollRequest{DeviceID: n.device, SessionID: n.session.id})
	assert.Equal(t, "network session closed", response.Error)
	assert.True(t, n.session.isOpen())
}
