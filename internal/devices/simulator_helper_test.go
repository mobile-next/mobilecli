package devices

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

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
	require.ErrorIs(t, err, errSimHelperRefused)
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
	require.True(t, shouldFallBackToLLDB(errSimHelperRefused))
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

	_, err = animationsFromLLDBOutput("error: attach failed: Not allowed to attach to process.\n")
	require.ErrorContains(t, err, "Not allowed to attach")
}
