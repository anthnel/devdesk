//go:build race

package fakecli_test

import (
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// Under -race, the cost itself: without atexit_sleep_ms=0 each successful call
// sleeps one second at exit, so calls of a race build take at least calls seconds
// in all. The bound is that floor, not a guess at how fast a machine is.
func TestSuccessfulToolCallsDoNotPayTheRaceExitSleep(t *testing.T) {
	const calls = 5
	fakecli.Install(t, fakecli.Scenario{{Prefix: true}}, "docker")

	start := time.Now()
	for range calls {
		if res := run(t, "docker", "ps"); res.exit != 0 {
			t.Fatalf("setup: the tool exited %d, want 0 (only a 0 exit sleeps)", res.exit)
		}
	}
	if took := time.Since(start); took >= calls*time.Second {
		t.Errorf("%d successful tool calls took %v: each paid the race runtime's exit sleep", calls, took)
	}
}
