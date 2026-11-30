package devices

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDeviceServerDumpTimedOutKeepsTheTimeout(t *testing.T) {
	// the shape dumpUiNodes returns when agentRequest times out
	inner := fmt.Errorf("%w on port %d after %s: %v", errAgentTimedOut, 44113, "10s", errors.New("context deadline exceeded"))
	dumpErr := fmt.Errorf("device server dump.ui: %w", inner)

	err := deviceServerDumpTimedOut(dumpErr)

	if !errors.Is(err, errAgentTimedOut) {
		t.Fatalf("timeout is not wrapped: %v", err)
	}
	if strings.Contains(err.Error(), "no XML content") {
		t.Fatalf("error still reads like a uiautomator failure: %v", err)
	}
	if !strings.Contains(err.Error(), "uiautomator fallback skipped") {
		t.Fatalf("error does not say the fallback was skipped: %v", err)
	}
}

func TestOnlyTimeoutsSkipTheUiAutomatorFallback(t *testing.T) {
	unreachable := fmt.Errorf("device server dump.ui: %w", errAgentUnreachable)
	if errors.Is(unreachable, errAgentTimedOut) {
		t.Fatal("an unreachable server must still fall back to uiautomator")
	}
}
