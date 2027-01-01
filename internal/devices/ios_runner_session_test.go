package devices

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
)

// a runner whose session stays open after it was canceled, until release is closed
func hungRunner(release chan struct{}) func(context.Context) {
	return func(context.Context) { <-release }
}

func TestRunnerSession_EndedHungSessionAllowsNewLaunch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &IOSDevice{}
		releaseOld, releaseNew := make(chan struct{}), make(chan struct{})

		assert.True(t, d.startRunnerSession(hungRunner(releaseOld)))
		old := d.runnerSession
		assert.False(t, d.startRunnerSession(hungRunner(releaseNew)), "one runner at a time")

		d.endRunnerSession(old)
		assert.True(t, d.startRunnerSession(hungRunner(releaseNew)), "the old session must not block a new launch")
		current := d.runnerSession

		// neither a second caller giving up on the old session nor its late exit
		// may end the new one
		d.endRunnerSession(old)
		close(releaseOld)
		synctest.Wait()
		assert.Same(t, current, d.runnerSession)

		close(releaseNew)
		synctest.Wait()
		assert.Nil(t, d.runnerSession, "a runner that exits frees its session")
	})
}

func TestRunnerSession_CleanupCancelsRunner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &IOSDevice{}
		canceled := false
		d.startRunnerSession(func(ctx context.Context) {
			<-ctx.Done()
			canceled = true
		})

		assert.NoError(t, d.cleanupDeviceKit())
		synctest.Wait()
		assert.True(t, canceled)
		assert.Nil(t, d.runnerSession)
	})
}
