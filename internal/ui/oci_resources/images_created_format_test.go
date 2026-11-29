package ociresources

import (
	"testing"
	"time"
)

// OC-39 (DEVDESK-850): the Created cell reads the CreatedAt of `image ls --format`. Docker
// prints "2026-02-07 12:14:13 +0100 CET"; podman's CreatedAt of a ps row has the same shape
// (recorded fixtures), and no image ls fixture holds one yet. A text that does not read is
// no date: the cell shows a dash, never the engine's words.
func TestCreatedAtIsReadInTheShapesTheEnginesPrint(t *testing.T) {
	want := time.Date(2026, 2, 7, 12, 14, 13, 0, time.FixedZone("CET", 3600))
	for name, text := range map[string]string{
		"docker":                "2026-02-07 12:14:13 +0100 CET",
		"without the zone name": "2026-02-07 12:14:13 +0100",
		"surrounding blanks":    " 2026-02-07 12:14:13 +0100 CET ",
		"fractional seconds":    "2026-02-07 12:14:13.123456789 +0100 CET",
	} {
		got := imageCreated(text)
		if !got.Truncate(time.Second).Equal(want) {
			t.Errorf("%s: imageCreated(%q) = %v, want %v", name, text, got, want)
		}
	}
}

func TestACreatedAtThatDoesNotReadShowsADash(t *testing.T) {
	// "3 weeks ago" is invented, a shape no engine is known to print for CreatedAt: it must
	// not be shown as is.
	for _, text := range []string{"", "3 weeks ago", "not a date", "<none>", "2026-02-07"} {
		row := imageRow{Created: imageCreated(text)}
		if got := timeAgo(row.Created); got != "-" {
			t.Errorf("Created cell for %q = %q, want a dash", text, got)
		}
	}
}
