package theme

import (
	"math"
	"testing"
	"time"
	"unicode/utf8"
)

// OC-63a1 (DEVDESK-880), step 5 (plan X5): the elapsed time of a creation in the footer, and the
// Duration column of :agent-usage, are written by ONE function (Rule 201: no copy). It moves here from
// agentusageview.formatDuration, whose behaviour it keeps byte for byte and extends with a negative
// duration (a clock that went back): 0s.
//
// Needs: func CompactDuration(d time.Duration) string in internal/ui/theme/duration.go.

func TestCompactDuration(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name string
		d    time.Duration
		want string
	}{
		{"zero", 0, "0s"},
		{"negative", -5 * time.Second, "0s"},
		{"a negative day", -day, "0s"},
		{"under a second", 999 * time.Millisecond, "0s"},
		{"one second", time.Second, "1s"},
		{"seconds, floored", 59900 * time.Millisecond, "59s"},
		{"59 seconds", 59 * time.Second, "59s"},
		{"one minute", time.Minute, "1m00s"},
		{"61 seconds", 61 * time.Second, "1m01s"},
		{"72 seconds", 72 * time.Second, "1m12s"},
		{"just under an hour", 59*time.Minute + 59*time.Second, "59m59s"},
		{"one hour", time.Hour, "1h00m"},
		{"three hours five", 3*time.Hour + 5*time.Minute, "3h05m"},
		{"seconds dropped from an hour", time.Hour + 5*time.Minute + 59*time.Second, "1h05m"},
		{"just under a day", 23*time.Hour + 59*time.Minute, "23h59m"},
		{"one day", day, "1d00h"},
		{"fifty hours", 50 * time.Hour, "2d02h"},
		{"two days three hours", 51 * time.Hour, "2d03h"},
		{"99 days 23 hours", 99*day + 23*time.Hour, "99d23h"},
		{"100 days", 100 * day, ">99d"},
		{"200 days", 200 * day, ">99d"},
		{"the largest duration", time.Duration(math.MaxInt64), ">99d"},
		{"the smallest duration", time.Duration(math.MinInt64), "0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CompactDuration(tc.d)
			if got != tc.want {
				t.Errorf("CompactDuration(%v) = %q, want %q", tc.d, got, tc.want)
			}
			if utf8.RuneCountInString(got) > 6 {
				t.Errorf("%q is wider than 6 cells: the footer and the column budget six", got)
			}
		})
	}
}
