package ociresources

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/datatable"
)

// OC-44 (DEVDESK-855), criterion 2: when `volume ls` gave a creation date, the Created column of
// the Volumes tab shows the AGE (`timeAgo`, Rule 127: "3 days ago"), and a dash when it gave
// none or one that does not read (a cell never shows the engine's text). docker.Volume.Created
// is the text of the fourth field of `volume ls` (internal/docker/volume_inspect_test.go), the
// view parses it as it parses an image's CreatedAt (imageCreated).
//
// The layouts below are the ones the engines are expected to print and are NOT RECORDED: RFC 3339
// (`volume inspect`, and a JSON `volume ls`), RFC 3339 with nanoseconds and an offset (podman's
// JSON), and the two shapes of Go's time.Time printed by a template (docker ps style, with and
// without a fraction). To be replaced by the recording of `volume ls` (DEVDESK-962 model).

func volumeCreatedModel(t *testing.T, createdAt string) Model {
	t.Helper()
	return volumesModel(t, docker.Volume{Name: "pgdata", Driver: "local", Created: createdAt})
}

func TestTheVolumesTabHasAnOptionalCreatedColumn(t *testing.T) {
	var found *datatable.Column[volumeRow]
	cols := volumeColumns()
	for i := range cols {
		if strings.TrimSpace(cols[i].Title) == "Created" {
			found = &cols[i]
		}
	}
	if found == nil {
		t.Fatalf("the Volumes tab has no Created column")
	}
	// Name and Driver outlive it on a narrow terminal, as they outlive Used by.
	if !found.Optional {
		t.Error("Created is not Optional: on a narrow terminal it would push Name or Driver out")
	}
}

func TestCreatedShowsTheAgeOfTheVolumeWhateverLayoutTheEngineUsed(t *testing.T) {
	created := time.Now().Add(-(72*time.Hour + 30*time.Minute))
	for name, text := range map[string]string{
		"RFC 3339, UTC":                   created.UTC().Format(time.RFC3339),
		"RFC 3339 with an offset":         created.In(time.FixedZone("CET", 3600)).Format(time.RFC3339),
		"RFC 3339 with nanoseconds":       created.In(time.FixedZone("CET", 3600)).Format(time.RFC3339Nano),
		"a template, without a fraction":  created.In(time.FixedZone("CET", 3600)).Format("2006-01-02 15:04:05 -0700 MST"),
		"a template, with a fraction":     created.In(time.FixedZone("CET", 3600)).Format("2006-01-02 15:04:05.999999999 -0700 MST"),
		"a template, with a fixed offset": created.UTC().Format("2006-01-02 15:04:05.000000000 -0700 MST"),
	} {
		t.Run(name, func(t *testing.T) {
			got := volumeCells(t, volumeCreatedModel(t, text), "Created")["pgdata"]

			if got != "3 days ago" {
				t.Errorf("Created of %q = %q, want %q", text, got, "3 days ago")
			}
			if got != ansi.Strip(got) {
				t.Errorf("the Created cell holds escape sequences: %q (Rule 122)", got)
			}
		})
	}
}

// A date that is not there, or does not read, is a dash: never the engine's text, never "now"
// (a zero time would read as the age of a volume created at once).
func TestCreatedIsADashWhenThereIsNoReadableDate(t *testing.T) {
	for name, text := range map[string]string{
		"none":              "",
		"blanks":            "   ",
		"a word":            "yesterday",
		"not a date":        "N/A",
		"an impossible day": "2026-13-45T10:00:00Z",
		"the zero time":     "0001-01-01 00:00:00 +0000 UTC",
	} {
		t.Run(name, func(t *testing.T) {
			got := volumeCells(t, volumeCreatedModel(t, text), "Created")["pgdata"]

			if got != "-" {
				t.Errorf("Created of %q = %q, want %q", text, got, "-")
			}
		})
	}
}

// Created reads the date of each row, not the first: two volumes, two ages.
func TestCreatedIsPerVolume(t *testing.T) {
	now := time.Now()
	m := volumesModel(t,
		docker.Volume{Name: "old", Driver: "local", Created: now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)},
		docker.Volume{Name: "undated", Driver: "local"},
	)

	got := volumeCells(t, m, "Created")

	if got["old"] != "2 days ago" || got["undated"] != "-" {
		t.Errorf("Created = %v, want old: 2 days ago, undated: -", got)
	}
}
