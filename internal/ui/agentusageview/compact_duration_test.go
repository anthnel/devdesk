package agentusageview

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a1 (DEVDESK-880), step 5 (plan X5): formatDuration keeps its signature and its tests
// (TestFormatDuration in activity_columns_test.go is unchanged and must stay green) but stops
// holding its own copy of the formatting: a known duration is theme.CompactDuration, an unknown one
// is the placeholder.

func TestFormatDurationIsTheSharedCompactDuration(t *testing.T) {
	for _, d := range []time.Duration{
		0, 400 * time.Millisecond, 59 * time.Second, 61 * time.Second, time.Hour + 5*time.Minute,
		51 * time.Hour, 99*24*time.Hour + 5*time.Hour, 120 * 24 * time.Hour, -time.Second,
	} {
		if got, want := formatDuration(d, true), theme.CompactDuration(d); got != want {
			t.Errorf("formatDuration(%v, true) = %q, want theme.CompactDuration = %q", d, got, want)
		}
	}
	if got := formatDuration(time.Hour, false); got != noValue {
		t.Errorf("formatDuration(_, false) = %q, want the placeholder %q", got, noValue)
	}
}

// No second copy: the thresholds of the formatting are in theme/duration.go, and nowhere else in
// the view.
func TestTheViewHoldsNoCopyOfTheDurationFormatting(t *testing.T) {
	src, err := os.ReadFile("agents.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`">99d"`, `"%dm%02ds"`, `"%dh%02dm"`, `"%dd%02dh"`} {
		if strings.Contains(string(src), marker) {
			t.Errorf("agents.go still holds %s: the formatting moved to theme.CompactDuration", marker)
		}
	}
}
