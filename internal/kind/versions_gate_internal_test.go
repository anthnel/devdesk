package kind

import (
	"strings"
	"testing"
)

// The check of every node image is opt-in: only the exact value "all" runs it, and the skip names it.
func TestTheVersionsCheckRunsOnlyWhenAsked(t *testing.T) {
	for value, runs := range map[string]bool{"": false, "1": false, "ALL": false, "all ": false, "all": true} {
		reason := everyNodeImageSkip(func(name string) string {
			if name == "DEVDESK_CLUSTER_CONTRACT_IMAGES" {
				return value
			}
			return ""
		})
		if (reason == "") != runs {
			t.Errorf("value %q: skip reason = %q, want it to run: %v", value, reason, runs)
		}
		if !runs && !strings.Contains(reason, "DEVDESK_CLUSTER_CONTRACT_IMAGES=all") {
			t.Errorf("value %q: the skip reason does not name the flag: %q", value, reason)
		}
	}
}
