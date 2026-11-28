package fakecli_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// A tool is the test binary, race-instrumented under -race, and a race binary that
// exits 0 sleeps atexit_sleep_ms (one second by default) before it ends. Install
// gives the processes the code under test starts atexit_sleep_ms=0, after whatever
// the developer set (PR #550: a view package spent minutes of its -race run in that
// sleep, one second per engine call).
func TestAToolDoesNotSleepAtExitUnderTheRaceDetector(t *testing.T) {
	for _, tc := range []struct {
		name, developer, want string
	}{
		{"nothing set", "", "GORACE=atexit_sleep_ms=0"},
		{"options of the developer kept", "halt_on_error=1", "GORACE=halt_on_error=1 atexit_sleep_ms=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GORACE", tc.developer)
			f := fakecli.Install(t, fakecli.Scenario{{Prefix: true}}, "docker")

			run(t, "docker", "ps")

			got := f.Invocations()
			if len(got) != 1 {
				t.Fatalf("journal has %d entries, want 1", len(got))
			}
			var race []string
			for _, kv := range got[0].Env {
				if strings.HasPrefix(kv, "GORACE=") {
					race = append(race, kv)
				}
			}
			if len(race) != 1 || race[0] != tc.want {
				t.Errorf("the tool's race options = %q, want [%q]", race, tc.want)
			}
		})
	}
}
