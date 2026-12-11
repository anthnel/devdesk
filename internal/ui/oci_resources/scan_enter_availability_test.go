package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-975, Rule 130: `enter` on the Images tab is ONE availability read by the header and by the
// handler. On a row that shows a scan it opens the details; on a row that shows none it does what S
// does, so it is refused for the reasons S is, and the header says what the key will do.

func enterShortcut(t *testing.T, m Model) shortcut.Shortcut {
	t.Helper()
	for _, s := range m.GetShortcuts() {
		if s.Key == "enter" {
			return s
		}
	}
	t.Fatal("the header does not advertise enter")
	return shortcut.Shortcut{}
}

func TestEnterIsLabelledByWhatItDoesOnTheRow(t *testing.T) {
	scanned := imagesModel(t, docker.Image{ID: staleNew, Repository: "nginx", Tag: "1.27"})
	scanned = feed(t, scanned, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		"nginx:1.27": {ImageID: staleNew, Critical: 1},
	}})

	if got := enterShortcut(t, scanned); got.Description != "Scan details" || got.Disabled {
		t.Errorf("enter on a scanned row = %+v, want a lit \"Scan details\"", got)
	}
	if got := enterShortcut(t, movedTag(t)); got.Description != "Scan" || got.Disabled {
		t.Errorf("enter on a row that shows no scan = %+v, want a lit \"Scan\"", got)
	}
}

func TestEnterIsGreyedOnAnUnscannedRowWhereSIs(t *testing.T) {
	m := movedTag(t)
	m.deps = &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Scan) {
		t.Fatal("setup: S is not greyed with no scanner")
	}

	if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
		t.Error("the header lights enter on an unscanned row although S, which it follows, is greyed")
	}
	if got, want := m.imageEnter().Reason, reasonNoScanner; got != want {
		t.Errorf("the reason of enter = %q, want %q", got, want)
	}
}

// A row that shows a scan opens it even while a scan of that image runs, or with no scanner.
func TestEnterOnAScannedRowIsNotGreyedByTheScanner(t *testing.T) {
	m := imagesModel(t, docker.Image{ID: staleNew, Repository: "nginx", Tag: "1.27"})
	m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		"nginx:1.27": {ImageID: staleNew, Critical: 1},
	}})
	m.deps = &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}

	if !testutil.ShortcutEnabled(m.GetShortcuts(), "enter") {
		t.Error("enter on a scanned row is greyed because no scanner is installed")
	}
}
