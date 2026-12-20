package gitgraph

import (
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The derived line of a commit writes its times as the rest of the application does: gitgraph cannot import the theme, so
// its formatting is a copy, and this test is what keeps the copy from drifting (GG-33b).
func TestCompactDurationIsThemesCompactDuration(t *testing.T) {
	for _, d := range []time.Duration{-time.Hour, 0, 999 * time.Millisecond, time.Second, 59 * time.Second, time.Minute, 64 * time.Second,
		59*time.Minute + 59*time.Second, time.Hour, 3*time.Hour + 5*time.Minute, 23*time.Hour + 59*time.Minute, 24 * time.Hour,
		50 * time.Hour, 99*24*time.Hour + 23*time.Hour, 100 * 24 * time.Hour, time.Duration(1<<62 - 1)} {
		if got, want := compactDuration(d), theme.CompactDuration(d); got != want {
			t.Errorf("compactDuration(%v) = %q, theme.CompactDuration = %q", d, got, want)
		}
	}
}
