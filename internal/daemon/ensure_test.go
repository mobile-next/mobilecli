package daemon

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testDaemonEnv        = "MOBILECLI_TEST_DAEMON"
	testDaemonVersionEnv = "MOBILECLI_TEST_DAEMON_VERSION"
)

// TestMain lets the test binary double as the daemon executable: when
// MOBILECLI_TEST_DAEMON=1 it runs a daemon with the echo dispatcher instead of
// the tests. EnsureRunning re-execs os.Executable() with these env vars set.
func TestMain(m *testing.M) {
	if os.Getenv(testDaemonEnv) == "1" {
		paths, err := Paths()
		if err != nil {
			os.Exit(2)
		}
		err = Run(context.Background(), Options{
			Paths:       paths,
			Version:     os.Getenv(testDaemonVersionEnv),
			IdleTimeout: time.Minute,
			Dispatch:    echoDispatcher(make(chan struct{}), make(chan struct{})),
		})
		if err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// spawnArgs makes the re-exec'd test binary skip every test; TestMain does the work.
var spawnArgs = []string{"-test.run=^$"}

func setupSpawnEnv(t *testing.T, version string) {
	t.Helper()
	t.Setenv(HomeEnv, shortTempDir(t))
	t.Setenv(testDaemonEnv, "1")
	t.Setenv(testDaemonVersionEnv, version)
	t.Cleanup(func() { _ = Shutdown() })
}

func TestEnsureRunningSpawnsDaemonWhenNoneIsRunning(t *testing.T) {
	setupSpawnEnv(t, "v1")

	require.NoError(t, EnsureRunning("v1", spawnArgs))

	st, err := Status()
	require.NoError(t, err)
	assert.Equal(t, "v1", st.Version)
	assert.NotEqual(t, os.Getpid(), st.PID)
}

func TestEnsureRunningReusesDaemonWithSameVersion(t *testing.T) {
	setupSpawnEnv(t, "v1")
	require.NoError(t, EnsureRunning("v1", spawnArgs))
	first, err := Status()
	require.NoError(t, err)

	require.NoError(t, EnsureRunning("v1", spawnArgs))

	second, err := Status()
	require.NoError(t, err)
	assert.Equal(t, first.PID, second.PID)
}

func TestEnsureRunningRestartsDaemonOnVersionMismatch(t *testing.T) {
	setupSpawnEnv(t, "v1")
	require.NoError(t, EnsureRunning("v1", spawnArgs))
	old, err := Status()
	require.NoError(t, err)

	// the newly spawned daemon reports v2, and the client is v2
	t.Setenv(testDaemonVersionEnv, "v2")
	require.NoError(t, EnsureRunning("v2", spawnArgs))

	st, err := Status()
	require.NoError(t, err)
	assert.Equal(t, "v2", st.Version)
	assert.NotEqual(t, old.PID, st.PID)
	assert.False(t, utils.ProcessExists(old.PID), "old daemon should be gone")
}

// two clients of different versions can both spawn. the loser's daemon exits, but its pid
// file stays and names a version that is not the one listening
func TestEnsureRunningReplacesAnotherVersionThatThePidFileHides(t *testing.T) {
	setupSpawnEnv(t, "v1")
	require.NoError(t, EnsureRunning("v1", spawnArgs))
	old, err := Status()
	require.NoError(t, err)
	paths, err := Paths()
	require.NoError(t, err)
	require.NoError(t, writePidFile(paths.Pid, pidInfo{PID: 2_000_000_000, Version: "v2"}))

	t.Setenv(testDaemonVersionEnv, "v2")
	require.NoError(t, EnsureRunning("v2", spawnArgs))

	st, err := Status()
	require.NoError(t, err)
	assert.Equal(t, "v2", st.Version)
	assert.False(t, utils.ProcessExists(old.PID), "old daemon should be gone")
}

func TestEnsureRunningDoesNotWaitForAStuckDaemon(t *testing.T) {
	t.Setenv(HomeEnv, shortTempDir(t))
	limit := controlTimeout
	controlTimeout = 100 * time.Millisecond
	t.Cleanup(func() { controlTimeout = limit })
	paths, err := Paths()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(paths.Dir, 0o700))
	// accepts connections, by way of the backlog, and never answers
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", paths.Socket)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	start := time.Now()
	_, statusErr := Status()
	shutdownErr := Shutdown()
	err = EnsureRunning("v1", spawnArgs)

	require.Error(t, statusErr)
	require.Error(t, shutdownErr)
	require.ErrorContains(t, err, "stop outdated daemon")
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestEnsureRunningCleansStalePidFile(t *testing.T) {
	setupSpawnEnv(t, "v1")
	paths, err := Paths()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(paths.Dir, 0o700))
	require.NoError(t, writePidFile(paths.Pid, pidInfo{PID: 2_000_000_000, Version: "v1"}))
	require.NoError(t, os.WriteFile(paths.Socket, []byte("not a socket"), 0o600))

	require.NoError(t, EnsureRunning("v1", spawnArgs))

	st, err := Status()
	require.NoError(t, err)
	assert.Equal(t, "v1", st.Version)
}

func TestEnsureRunningFailsWithLogTailWhenChildDies(t *testing.T) {
	setupSpawnEnv(t, "v1")
	t.Setenv(testDaemonEnv, "0") // child runs the (empty) test set and exits immediately

	err := EnsureRunning("v1", spawnArgs)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "daemon.log")
}

func TestConcurrentEnsureRunningStartsExactlyOneDaemon(t *testing.T) {
	setupSpawnEnv(t, "v1")

	const n = 5
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- EnsureRunning("v1", spawnArgs) }()
	}
	for i := 0; i < n; i++ {
		require.NoError(t, <-errs)
	}

	st, err := Status()
	require.NoError(t, err)
	paths, err := Paths()
	require.NoError(t, err)
	info, err := readPidFile(paths.Pid)
	require.NoError(t, err)
	assert.Equal(t, st.PID, info.PID, "pid file must belong to the daemon that owns the socket")

	// after shutdown nothing may be left listening: a second daemon would still answer
	require.NoError(t, Shutdown())
	_, err = Status()
	assert.ErrorIs(t, err, ErrNotRunning)
}

func TestCleanStaleRemovesFilesWithoutKillingTheRecordedPid(t *testing.T) {
	t.Setenv(HomeEnv, shortTempDir(t))
	paths, err := Paths()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(paths.Dir, 0o700))
	// a recycled pid may belong to anything, here: this very test process
	require.NoError(t, writePidFile(paths.Pid, pidInfo{PID: os.Getpid(), Version: "v1"}))
	require.NoError(t, os.WriteFile(paths.Socket, nil, 0o600))

	cleanStale(paths)

	assert.NoFileExists(t, paths.Pid)
	assert.NoFileExists(t, paths.Socket)
}
