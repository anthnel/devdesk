package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-975, the Images tab's `enter`. `enter` on a scanned row asks the router for the report
// of the scan cached under the row's key. The router reads `image-results/<sha(name)>.json`, which
// is written under the NAME and so still holds the report of the image the tag named before an
// update: for a row that shows no scan, `enter` must never go there. Decided by the user (Q1):
// `enter` on a row that is not scanned does what `S` does, it scans the image the row is, which is
// what it already did for a row that was never scanned.

const (
	staleOld = "aaaaaaaaaaaa"
	staleNew = "bbbbbbbbbbbb"
)

// movedTag is the Images tab after `G`: the tag nginx:1.27 lists a new image, and the cache still
// holds the scan of the one it named before.
func movedTag(t *testing.T) Model {
	t.Helper()
	m := imagesModel(t, docker.Image{ID: staleNew, Repository: "nginx", Tag: "1.27"})
	m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		"nginx:1.27": {ImageID: staleOld, Critical: 9},
	}})
	if len(m.imageRows()) != 1 || m.imageRows()[0].Scanned {
		t.Fatalf("setup: the row of the new image must not read as scanned: %+v", m.imageRows())
	}
	return m
}

func TestEnterNeverOpensTheScanOfTheImageATagNamedBefore(t *testing.T) {
	m := movedTag(t)

	_, cmd := step(t, m, testutil.Key("enter"))

	for _, msg := range testutil.Msgs(cmd) {
		if req, ok := msg.(ScanDetailsRequestMsg); ok {
			t.Errorf("enter asked the router for the report of %q, which is the scan of the image the tag named before", req.ImageName)
		}
	}
}

func TestEnterOnAnUnscannedRowFollowsQ1(t *testing.T) {
	for name, m := range map[string]Model{
		"a row whose tag moved": movedTag(t),
		"a row never scanned":   imagesModel(t, docker.Image{ID: staleNew, Repository: "nginx", Tag: "1.27"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, viaS := step(t, m, testutil.Key(keymap.Scan))
			want := wantScanRun(t, viaS)

			_, cmd := step(t, m, testutil.Key("enter"))

			got, started := startedScanRun(cmd)
			if !started {
				t.Fatalf("enter on an unscanned row produced %T, want the scan of the row, as S does", testutil.Msg(cmd))
			}
			if got.Kind != jobs.KindScan || len(got.Items) != 1 || len(want.Items) != 1 || got.Items[0].Target != want.Items[0].Target {
				t.Errorf("enter started %+v, want the run S starts %+v", got, want)
			}
		})
	}
}

// The same guard as S (Rule 130): no scanner, no scan, and the reason in the footer.
func TestEnterOnAnUnscannedRowIsRefusedWhereSIs(t *testing.T) {
	m := movedTag(t)
	m.deps = &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}
	if testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Scan) {
		t.Fatal("setup: S is not greyed with no scanner")
	}

	m, cmd := step(t, m, testutil.Key("enter"))

	for _, msg := range testutil.Msgs(cmd) {
		switch msg.(type) {
		case jobs.StartMsg, ScanDetailsRequestMsg:
			t.Errorf("enter produced %T although S is refused", msg)
		}
	}
	if m.footer.Text() != reasonNoScanner {
		t.Errorf("footer = %q, want the reason S gives: %q", m.footer.Text(), reasonNoScanner)
	}
}

// A scan under way is not started twice, by S or by enter.
func TestEnterOnAnUnscannedRowDoesNotStartASecondScan(t *testing.T) {
	m := feed(t, movedTag(t), jobs.ChangedMsg{Runs: runningScan("nginx:1.27")})
	// S's own refusal for a row being scanned is the guard of imageActions, which comes before the
	// "Scan already in progress" of scanSelectedImage: enter says what S says.
	viaS, _ := step(t, m, testutil.Key(keymap.Scan))

	m, cmd := step(t, m, testutil.Key("enter"))

	if _, started := startedScanRun(cmd); started {
		t.Error("enter started a second scan of the image being scanned")
	}
	if m.footer.Text() == "" || m.footer.Text() != viaS.footer.Text() {
		t.Errorf("footer = %q, want S's own sentence %q", m.footer.Text(), viaS.footer.Text())
	}
}

// A row scanned for a container (cached under the short ID of its image) keeps its report:
// enter asks for the entry the row reads, whatever key that is.
func TestEnterOnARowScannedThroughItsShortIDAsksForThatEntry(t *testing.T) {
	m := imagesModel(t, docker.Image{ID: staleNew, Repository: "nginx", Tag: "1.27"})
	m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		staleNew: {ImageID: staleNew, Critical: 2},
	}})

	_, cmd := step(t, m, testutil.Key("enter"))

	req, ok := testutil.MsgOf[ScanDetailsRequestMsg](cmd)
	if !ok || req.ImageName != staleNew {
		t.Errorf("enter produced %T %+v, want the details of the entry cached under %s", testutil.Msg(cmd), req, staleNew)
	}
}
