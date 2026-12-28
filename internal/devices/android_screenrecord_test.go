package devices

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
)

const recordingPath = "/sdcard/mobilecli-rec-123.mp4"

func screenRecordPatternMatches(commandLine string) bool {
	return regexp.MustCompile(screenRecordProcessPattern(recordingPath)).MatchString(commandLine)
}

func TestScreenRecordPatternMatchesTheRecordingProcess(t *testing.T) {
	assert.True(t, screenRecordPatternMatches("screenrecord --time-limit 5 "+recordingPath))
	assert.True(t, screenRecordPatternMatches("screenrecord "+recordingPath))
}

func TestScreenRecordPatternDoesNotMatchThePgrepShellItself(t *testing.T) {
	pgrepCommandLine := "sh -c pgrep -f '" + screenRecordProcessPattern(recordingPath) + "'"
	assert.False(t, screenRecordPatternMatches(pgrepCommandLine))
}

func TestScreenRecordPatternDoesNotMatchAnotherRecording(t *testing.T) {
	assert.False(t, screenRecordPatternMatches("screenrecord /sdcard/mobilecli-rec-456.mp4"))
	assert.False(t, screenRecordPatternMatches("screenrecord /sdcard/mobilecli-rec-123xmp4"))
}

func TestRecordingHasDataWaitsForPositiveSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		ready := recordingHasData(t.Context(), func() ([]byte, error) {
			calls++
			switch calls {
			case 1:
				return nil, errors.New("file not created yet")
			case 2:
				return []byte("0\n"), nil
			default:
				return []byte("3232\r\n"), nil
			}
		})
		<-ready
		assert.Equal(t, 3, calls)
	})
}

func TestRecordingHasDataStopsProbingOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		ready := recordingHasData(ctx, func() ([]byte, error) {
			calls++
			return []byte("0"), nil
		})
		synctest.Wait()
		cancel()
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Zero(t, calls)
		select {
		case <-ready:
			t.Fatal("canceling a probe should not confirm the recording")
		default:
		}
	})
}

func TestScreenRecordRejectsAnEmptyVideoEvenOnSuccessfulExit(t *testing.T) {
	const empty = "Encoder stopping; recorded 0 frames in 0 seconds\r\nStopping encoder and muxer"
	assert.ErrorContains(t, screenRecordError(nil, empty), "no video frames")
	assert.NoError(t, screenRecordError(nil, "Encoder stopping; recorded 1 frames in 0 seconds"))
	assert.NoError(t, screenRecordError(nil, "")) // no frame count on this device

	failure := errors.New("exit status 235")
	assert.ErrorIs(t, screenRecordError(failure, empty), failure)
}
