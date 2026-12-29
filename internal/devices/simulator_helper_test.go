package devices

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const lldbOutputWhenAppIsProtected = `(lldb) process attach --pid 37596
error: attach failed: this is a non-interactive debug session, cannot get permission to debug processes.
`

func helperThatExits(script string) []byte {
	return []byte("#!/bin/sh\n" + script + "\n")
}

func runFakeSimHelper(t *testing.T, script string) (string, error) {
	t.Helper()
	return runSimHelperFrom(t.TempDir(), helperThatExits(script), "animations", "1", "off")
}

func TestSimHelperReturnsWhatTheToolPrinted(t *testing.T) {
	output, err := runFakeSimHelper(t, `echo "$@"`)
	require.NoError(t, err)
	require.Equal(t, "animations 1 off", output)
}

func TestSimHelperTellsApartWhyTheAppWasNotChanged(t *testing.T) {
	_, err := runFakeSimHelper(t, "echo 'the app runs as x86_64' >&2; exit 3")
	require.ErrorIs(t, err, errSimHelperUnsupported)
	require.ErrorContains(t, err, "the app runs as x86_64")

	_, err = runFakeSimHelper(t, "exit 4")
	require.ErrorIs(t, err, errAppControlRefused)
}

func TestSimHelperReportsAFailure(t *testing.T) {
	_, err := runFakeSimHelper(t, "echo 'dlopen crashed' >&2; exit 1")
	require.ErrorContains(t, err, "dlopen crashed")
	require.False(t, shouldFallBackToLLDB(err), "the app may have been changed already")
}

func TestSimHelperIsUnsupportedWhenNotEmbedded(t *testing.T) {
	_, err := runSimHelperFrom(t.TempDir(), nil, "animations", "1", "off")
	require.ErrorIs(t, err, errSimHelperUnsupported)
}

func TestLLDBIsTriedOnlyWhenTheAppWasNotChanged(t *testing.T) {
	require.True(t, shouldFallBackToLLDB(errSimHelperUnsupported))
	require.True(t, shouldFallBackToLLDB(errAppControlRefused))
	require.False(t, shouldFallBackToLLDB(errors.New("dlopen did not return")))
	require.False(t, shouldFallBackToLLDB(nil))
}

func TestReadsAnimationsStateFromLLDB(t *testing.T) {
	enabled, err := animationsFromLLDBOutput("(lldb) expr ...\n(BOOL) $0 = NO\n(lldb) detach\n")
	require.NoError(t, err)
	require.False(t, enabled)

	enabled, err = animationsFromLLDBOutput("(BOOL) $0 = YES\n")
	require.NoError(t, err)
	require.True(t, enabled)

	_, err = animationsFromLLDBOutput("error: attach failed: lost connection\n")
	require.ErrorContains(t, err, "lost connection")
	require.NotErrorIs(t, err, errAppControlRefused)
}

func TestRecognizesAnAppThatLLDBMayNotControl(t *testing.T) {
	_, err := animationsFromLLDBOutput(lldbOutputWhenAppIsProtected)
	require.ErrorIs(t, err, errAppControlRefused)
}

func TestLLDBIsTriedWhenTheToolCannotBeInstalled(t *testing.T) {
	notADirectory := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notADirectory, nil, 0o600))

	_, err := runSimHelperFrom(notADirectory, helperThatExits("exit 0"), "animations", "1", "off")
	require.True(t, shouldFallBackToLLDB(err), "got: %v", err)
}

func TestLLDBIsTriedWhenTheToolCannotStart(t *testing.T) {
	_, err := runSimHelperFrom(t.TempDir(), []byte("#!/no/such/interpreter\n"), "animations", "1", "off")
	require.True(t, shouldFallBackToLLDB(err), "got: %v", err)
}

func TestAnimationsOfAppleAppsAreSkippedWhenRefused(t *testing.T) {
	require.NoError(t, animationsError(errAppControlRefused, "com.apple.Preferences", "off"))
}

func TestAnimationsOfOtherAppsFailWhenRefused(t *testing.T) {
	err := animationsError(errAppControlRefused, "com.example.app", "off")
	require.ErrorIs(t, err, errAppControlRefused)
	require.ErrorContains(t, err, "com.example.app")
}

func TestOtherAnimationFailuresAreReported(t *testing.T) {
	require.NoError(t, animationsError(nil, "com.example.app", "off"))

	err := animationsError(errors.New("the app exited"), "com.apple.Preferences", "off")
	require.ErrorContains(t, err, "the app exited")
}

func TestLoadingTheAgentSaysWhenControlIsRefused(t *testing.T) {
	_, err := portFromInjectOutput(lldbOutputWhenAppIsProtected)
	require.ErrorIs(t, err, errAppControlRefused)
}
