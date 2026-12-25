package devices

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A verdict that outlives the process it was taken for is the only way this
// cache can be wrong, and it would be wrong silently: a Flutter app would be
// dumped through the accessibility tree, or a native app would be probed for a
// Dart VM on every dump. The tests below pin the rules that prevent that.
func TestFlutterCandidateIsRememberedForTheSameProcess(t *testing.T) {
	t.Cleanup(func() { delete(simulatorFlutterCandidates, "udid-1") })

	if _, ok := cachedFlutterCandidate("udid-1", 100); ok {
		t.Fatal("an unknown simulator must not have a verdict")
	}

	rememberFlutterCandidate("udid-1", 100, true)

	isCandidate, ok := cachedFlutterCandidate("udid-1", 100)
	if !ok || !isCandidate {
		t.Errorf("the verdict for the same process must be reused, got (%v, %v)", isCandidate, ok)
	}
}

// A reinstall can replace a native build with a Flutter one under the same
// bundle id, so the pid, not the bundle id, is what the verdict is tied to.
func TestFlutterCandidateIsLookedAtAgainAfterTheAppRestarts(t *testing.T) {
	t.Cleanup(func() { delete(simulatorFlutterCandidates, "udid-2") })

	rememberFlutterCandidate("udid-2", 100, false)

	if _, ok := cachedFlutterCandidate("udid-2", 101); ok {
		t.Error("a relaunched or reinstalled app has a new pid and must be looked at again")
	}
}

// The agent reports pid 0 when it cannot name the foreground process. Storing
// a verdict against it would pin an answer that no app relaunch could ever
// clear, so paying the simctl call again is the cheaper mistake.
func TestFlutterCandidateIsNotRememberedWithoutAProcessID(t *testing.T) {
	t.Cleanup(func() { delete(simulatorFlutterCandidates, "udid-3") })

	rememberFlutterCandidate("udid-3", 0, true)

	if _, ok := cachedFlutterCandidate("udid-3", 0); ok {
		t.Error("a verdict that cannot be invalidated must not be stored")
	}
	if _, ok := cachedFlutterCandidate("udid-3", 100); ok {
		t.Error("a verdict stored without a pid must not be served to a real process")
	}
}

// Pids are per simulator, so two booted simulators running different apps can
// hand out the same number; the udid has to be part of the key.
func TestFlutterCandidatesAreNotSharedBetweenSimulators(t *testing.T) {
	t.Cleanup(func() {
		delete(simulatorFlutterCandidates, "udid-4")
		delete(simulatorFlutterCandidates, "udid-5")
	})

	rememberFlutterCandidate("udid-4", 100, true)

	if _, ok := cachedFlutterCandidate("udid-5", 100); ok {
		t.Error("two simulators can run the same pid; a verdict must not cross over")
	}
}

const (
	otherVMService = `_dartVmService._tcp                             PTR     com\.example\.mcpfl._dartVmService._tcp
com\.example\.mcpfl._dartVmService._tcp         SRV     0 0 62717 Mac.local. ; Replace with unicast FQDN of target host
com\.example\.mcpfl._dartVmService._tcp         TXT     "authCode=thAQyN6nAqo="

`
	ownVMService = `_dartVmService._tcp                             PTR     com\.example\.mcpfl\032(2)._dartVmService._tcp
com\.example\.mcpfl\032(2)._dartVmService._tcp  SRV     0 0 62716 Mac.local. ; Replace with unicast FQDN of target host
com\.example\.mcpfl\032(2)._dartVmService._tcp  TXT     "authCode=4Rv1yykfCuU="

`
	ownVMServiceWithoutAuthCode = `_dartVmService._tcp                             PTR     com\.example\.mcpfl\032(2)._dartVmService._tcp
com\.example\.mcpfl\032(2)._dartVmService._tcp  SRV     0 0 62716 Mac.local. ; Replace with unicast FQDN of target host
com\.example\.mcpfl\032(2)._dartVmService._tcp  TXT     "authCode="

`
	ownVMServiceAddress = "http://127.0.0.1:62716/4Rv1yykfCuU=/"
)

func isOwnPort(port string) bool { return port == "62716" }

// Bonjour names the second app to start "<bundle id> (2)", whichever simulator
// it runs on, so neither the name nor the order tells whose service it is.
func TestOwnVMServiceIsFoundWhicheverAppStartedFirst(t *testing.T) {
	assert.Equal(t, ownVMServiceAddress, ownVMServiceURI(strings.NewReader(otherVMService+ownVMService), isOwnPort))
	assert.Equal(t, ownVMServiceAddress, ownVMServiceURI(strings.NewReader(ownVMService+otherVMService), isOwnPort))
}

func TestNoVMServiceIsReturnedWhenNoneIsOwn(t *testing.T) {
	isListening := func(string) bool { return false }

	assert.Empty(t, ownVMServiceURI(strings.NewReader(otherVMService+ownVMService), isListening))
}

// dns-sd keeps running after it has listed everything.
func TestOwnVMServiceIsReturnedBeforeTheListingEnds(t *testing.T) {
	listing, dnssd := io.Pipe()
	t.Cleanup(func() { _ = listing.Close() })
	go func() { _, _ = io.WriteString(dnssd, otherVMService+ownVMService) }()

	found := make(chan string, 1)
	go func() { found <- ownVMServiceURI(listing, isOwnPort) }()

	select {
	case uri := <-found:
		assert.Equal(t, ownVMServiceAddress, uri)
	case <-time.After(2 * time.Second):
		t.Fatal("still reading after its own service was listed")
	}
}

func TestOwnPortIsNotPairedWithAnotherAuthCode(t *testing.T) {
	assert.Empty(t, ownVMServiceURI(strings.NewReader(ownVMServiceWithoutAuthCode+otherVMService), isOwnPort))
}

func TestOnlyTheProcessThatListensOwnsThePort(t *testing.T) {
	if _, err := os.Stat("/usr/sbin/lsof"); err != nil {
		t.Skipf("lsof is not available: %v", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)

	assert.True(t, isListeningOn(t.Context(), os.Getpid(), port))
	assert.False(t, isListeningOn(t.Context(), os.Getppid(), port))
}

// vmServiceLookUp answers successive lookups with uris, and counts them.
type vmServiceLookUp struct {
	uris  []string
	calls int
}

func (l *vmServiceLookUp) next() string {
	uri := l.uris[min(l.calls, len(l.uris)-1)]
	l.calls++
	return uri
}

func TestVMServiceIsLookedUpOnceForTheSameProcess(t *testing.T) {
	t.Cleanup(func() { delete(simulatorVMServices, "udid-7") })
	lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/"}}

	assert.Equal(t, "http://127.0.0.1:1/a=/", rememberedVMServiceURI("udid-7", 100, lookUp.next))
	assert.Equal(t, "http://127.0.0.1:1/a=/", rememberedVMServiceURI("udid-7", 100, lookUp.next))
	assert.Equal(t, 1, lookUp.calls)
}

func TestVMServiceIsLookedUpAgainAfterTheAppRestarts(t *testing.T) {
	t.Cleanup(func() { delete(simulatorVMServices, "udid-8") })
	lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/", "http://127.0.0.1:2/b=/"}}

	rememberedVMServiceURI("udid-8", 100, lookUp.next)

	assert.Equal(t, "http://127.0.0.1:2/b=/", rememberedVMServiceURI("udid-8", 101, lookUp.next))
	assert.Equal(t, "http://127.0.0.1:2/b=/", rememberedVMServiceURI("udid-8", 101, lookUp.next))
	assert.Equal(t, 2, lookUp.calls)
}

func TestVMServicesAreNotSharedBetweenSimulators(t *testing.T) {
	t.Cleanup(func() {
		delete(simulatorVMServices, "udid-9")
		delete(simulatorVMServices, "udid-10")
	})
	lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/", "http://127.0.0.1:2/b=/"}}

	assert.Equal(t, "http://127.0.0.1:1/a=/", rememberedVMServiceURI("udid-9", 100, lookUp.next))
	assert.Equal(t, "http://127.0.0.1:2/b=/", rememberedVMServiceURI("udid-10", 100, lookUp.next))
}

// An app that is still starting has not published its VM service yet.
func TestVMServiceThatWasNotFoundIsLookedUpAgain(t *testing.T) {
	t.Cleanup(func() { delete(simulatorVMServices, "udid-11") })
	lookUp := &vmServiceLookUp{uris: []string{"", "http://127.0.0.1:1/a=/"}}

	assert.Empty(t, rememberedVMServiceURI("udid-11", 100, lookUp.next))
	assert.Equal(t, "http://127.0.0.1:1/a=/", rememberedVMServiceURI("udid-11", 100, lookUp.next))
	assert.Equal(t, 2, lookUp.calls)
}

func TestVMServiceIsNotLookedUpWithoutAProcessID(t *testing.T) {
	t.Cleanup(func() { delete(simulatorVMServices, "udid-12") })
	lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/"}}

	assert.Empty(t, rememberedVMServiceURI("udid-12", 0, lookUp.next))
	assert.Zero(t, lookUp.calls)
}

// simulatorShowing is a simulator whose agent reports bundleID, running as pid,
// in the foreground.
func simulatorShowing(t *testing.T, udid, bundleID string, pid int) *SimulatorDevice {
	t.Helper()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"bundleId":%q,"pid":%d}}`, bundleID, pid)
	}))
	t.Cleanup(agent.Close)
	return &SimulatorDevice{
		Simulator:       Simulator{UDID: udid},
		deviceKitClient: devicekit.NewDeviceKitClient(agent.URL),
	}
}

// stubSimulatorLog stands in for xcrun: reading the log of process 4242 alone
// prints ownLog, any other read prints otherLog.
func stubSimulatorLog(t *testing.T, ownLog, otherLog string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the xcrun stand-in is a shell script")
	}
	t.Setenv("OWN_LOG", ownLog)
	t.Setenv("OTHER_LOG", otherLog)
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
*"processIdentifier == 4242 AND"*) printf '%s' "$OWN_LOG" ;;
*) printf '%s' "$OTHER_LOG" ;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "xcrun"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// fakeVMServiceURI serves a Dart VM whose render tree is one box, and returns
// its address as the engine logs it.
func fakeVMServiceURI(t *testing.T) string {
	t.Helper()
	parent := fakeRenderParent(map[string]map[string]any{})
	vm := dialFakeVM(t, func(method string, params map[string]any) (any, *vmRPCError) {
		if answer, ok := fakeRectOfParent(method, params); ok {
			return answer, nil
		}
		switch {
		case method == "getVM":
			return map[string]any{"isolates": []any{map[string]any{"id": "isolates/1"}}}, nil
		case method == "getClassList":
			return map[string]any{"classes": []any{
				map[string]any{"id": "classes/root", "name": rootRenderClass},
				map[string]any{"id": "classes/offset", "name": offsetClass},
			}}, nil
		case method == "getInstances" && params["objectId"] == "classes/root":
			return map[string]any{"instances": []any{map[string]any{"id": "objects/parent"}}}, nil
		case method == "getInstances" && params["objectId"] == "classes/offset":
			return map[string]any{"instances": []any{map[string]any{"id": "objects/zero"}}}, nil
		case method == "getObject" && params["objectId"] == "objects/zero":
			return fakeOffset("0.0", "0.0"), nil
		}
		return parent(method, params)
	})
	return fmt.Sprintf("http://%s/token=/", vm.conn.RemoteAddr())
}

func TestVMServiceFromTheLogIsTheNewestOfTheProcess(t *testing.T) {
	stubSimulatorLog(t,
		"flutter: The Dart VM service is listening on http://127.0.0.1:50001/old=/\n"+
			"flutter: The Dart VM service is listening on http://127.0.0.1:50002/new=/\n",
		"flutter: The Dart VM service is listening on http://127.0.0.1:50003/other=/\n")

	uri := (&SimulatorDevice{}).flutterVMServiceURIFromLog(4242)

	assert.Equal(t, "http://127.0.0.1:50002/new=/", uri)
}

// Showing nothing from the VM is recoverable, the accessibility tree is read
// instead; showing another process's screen is not, nobody can tell it is wrong.
func TestFlutterDumpIgnoresTheVMServiceOfAnotherProcess(t *testing.T) {
	t.Cleanup(func() { delete(simulatorFlutterCandidates, "udid-6") })
	stubSimulatorLog(t, "", "flutter: The Dart VM service is listening on "+fakeVMServiceURI(t)+"\n")
	rememberFlutterCandidate("udid-6", 4242, true)

	elements, ok := simulatorShowing(t, "udid-6", "com.example.no-such-app", 4242).tryDumpFlutterSource()

	assert.False(t, ok, "read the screen of another process: %+v", elements)
}

// vmServiceAnswering is the address of a VM service that refuses every WebSocket
// upgrade with status, and with location unless it is empty.
func vmServiceAnswering(t *testing.T, status int, location string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/own=/"
}

// While `flutter run` is attached, the app's VM service sends every client to
// the DDS that took it over.
func TestFlutterDumpFollowsTheAppsVMServiceToItsDDS(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusSeeOther} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Cleanup(func() {
				delete(simulatorFlutterCandidates, "udid-14")
				delete(simulatorVMServices, "udid-14")
			})
			own := vmServiceAnswering(t, status, fakeVMServiceURI(t))
			rememberFlutterCandidate("udid-14", 4242, true)
			rememberedVMServiceURI("udid-14", 4242, func() string { return own })

			elements, ok := simulatorShowing(t, "udid-14", "com.example.no-such-app", 4242).tryDumpFlutterSource()

			assert.True(t, ok)
			assert.Len(t, elements, 1)
			lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/"}}
			assert.Equal(t, own, rememberedVMServiceURI("udid-14", 4242, lookUp.next))
			assert.Zero(t, lookUp.calls)
		})
	}
}

func TestVMServiceThatLeadsNowhereOnThisMacIsForgotten(t *testing.T) {
	elsewhere := strings.Replace(fakeVMServiceURI(t), "127.0.0.1", "10.0.0.5", 1)
	cases := map[string]string{
		"redirect to another host": vmServiceAnswering(t, http.StatusFound, elsewhere),
		"no redirect":              vmServiceAnswering(t, http.StatusForbidden, ""),
	}
	for name, own := range cases {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() {
				delete(simulatorFlutterCandidates, "udid-15")
				delete(simulatorVMServices, "udid-15")
			})
			rememberFlutterCandidate("udid-15", 4242, true)
			rememberedVMServiceURI("udid-15", 4242, func() string { return own })

			_, ok := simulatorShowing(t, "udid-15", "com.example.no-such-app", 4242).tryDumpFlutterSource()

			assert.False(t, ok)
			lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/"}}
			rememberedVMServiceURI("udid-15", 4242, lookUp.next)
			assert.Equal(t, 1, lookUp.calls)
		})
	}
}

func TestVMServiceThatCannotBeReadIsForgotten(t *testing.T) {
	t.Cleanup(func() {
		delete(simulatorFlutterCandidates, "udid-13")
		delete(simulatorVMServices, "udid-13")
	})
	closed, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	rememberFlutterCandidate("udid-13", 4242, true)
	rememberedVMServiceURI("udid-13", 4242, func() string { return fmt.Sprintf("http://%s/gone=/", closed.Addr()) })

	_, ok := simulatorShowing(t, "udid-13", "com.example.no-such-app", 4242).tryDumpFlutterSource()

	assert.False(t, ok)
	lookUp := &vmServiceLookUp{uris: []string{"http://127.0.0.1:1/a=/"}}
	rememberedVMServiceURI("udid-13", 4242, lookUp.next)
	assert.Equal(t, 1, lookUp.calls)
}
