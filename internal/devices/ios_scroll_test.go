package devices

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSimulatorsAndIPhonesScrollUntilInOneCall(t *testing.T) {
	var _ ScrollUntiler = SimulatorDevice{}
	var _ ScrollUntiler = (*IOSDevice)(nil)
}

func TestScrollUntilWaitsForTheTimeoutTheLastSwipeAndOneStep(t *testing.T) {
	assert.Equal(t, 60*time.Second+time.Second+scrollUntilStepMargin,
		scrollUntilTimeout(ScrollUntilOptions{Timeout: 60000}), "a swipe without a duration counts as the longest default")
	assert.Equal(t, 5*time.Second+1700*time.Millisecond+scrollUntilStepMargin,
		scrollUntilTimeout(ScrollUntilOptions{Timeout: 5000, Duration: 1500, Hold: 200}))
}
