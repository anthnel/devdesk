package containers

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-46 follow-up (review): the cache key of a scan a container asked for is the short ID of its
// image, the image IDs are validated, and a failed grouped read is made again with the next list.
// The Images tab's half of the retag scenario is in oci_resources/container_scan_test.go.

// A container runs image X by the tag nginx:1.27, which has since moved to image Y. The scan the
// container asked for is cached under the short ID of X: the view still shows it on that container,
// and the entry the tag held for Y is not the container's. Both engines.
func TestTheContainersViewKeepsTheScanOfItsImageAcrossARetag(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		cs := []docker.Container{
			scanContainer("c1", "onx", "nginx:1.27"), // created from X, before the tag moved
			scanContainer("c2", "ony", "nginx:1.27"), // created from Y, after
		}
		ids := map[string]string{cs[0].ID: idImgA, cs[1].ID: idImgB}
		entries := map[string]cache.ImageScanEntry{
			"aaaaaaaaaaaa": scanOf(idImgA, 3, 4, daysAgo(1)), // the scan X's container asked for
			"nginx:1.27":   scanOf(idImgB, 7, 8, daysAgo(2)), // the tag's, since the tag is Y's
		}
		m := scanned(t, 300, ids, entries, cs...)
		for name, want := range map[string][2]string{"onx": {"3", "4"}, "ony": {"7", "8"}} {
			if got := cellOf(t, m, name, "C"); got != want[0] {
				t.Errorf("%s: C = %q, want %q", name, got, want[0])
			}
			if got := cellOf(t, m, name, "H"); got != want[1] {
				t.Errorf("%s: H = %q, want %q", name, got, want[1])
			}
		}
	})
}

// A run started on the short ID of the container's image (how the OCI view names a scan a
// container asked for) greys S with the Images tab's sentence, whatever name the container prints.
func TestSIsGreyedWhileAScanOfItsImageRunsUnderItsShortID(t *testing.T) {
	m := scanReady(t, binaryTrivy())
	run := jobs.NewRun(jobs.KindScan, command.ViewOCIResources, "", "images", "aaaaaaaaaaaa")
	run.Items[0].State = jobs.ItemRunning

	busy := feed(t, m, jobs.ChangedMsg{Runs: []jobs.Run{run}})

	footerIsExactly(t, press(t, busy, keymap.Scan).model, sharedcomponents.LevelWarning, ociReasonImageScanned)
	other := jobs.NewRun(jobs.KindScan, command.ViewOCIResources, "", "images", "bbbbbbbbbbbb")
	other.Items[0].State = jobs.ItemRunning
	if _, greyed := scanShortcut(feed(t, m, jobs.ChangedMsg{Runs: []jobs.Run{other}})); greyed {
		t.Error("S is greyed by the scan of another image")
	}
}

// A value that is not an image ID is never kept: S stays greyed with "Image ID not read yet" and
// the request is never built from it.
func TestAValueThatIsNotAnImageIDIsNotKept(t *testing.T) {
	cs, _, entries := scanFixtures()
	m := scanned(t, 160, map[string]string{cs[0].ID: "--format={{.Id}}", cs[1].ID: "abc"}, entries, cs...)
	m = selectNamed(t, m, "web1")
	m = feed(t, m, shared.ScanToolsMsg{Report: binaryTrivy()})

	if _, greyed := scanShortcut(m); !greyed {
		t.Fatal("S is active on a container whose image ID is not an image ID")
	}
	got := press(t, m, keymap.Scan)
	footerIsExactly(t, got.model, sharedcomponents.LevelWarning, reasonImageIDUnknown)
	if got.acted {
		t.Error("S, greyed, built a request")
	}
}

// A grouped read that answers nothing (a container removed in between, an engine hiccup) is made
// again with the next list, once per list; a read that answered is not repeated.
func TestAFailedImageIDReadIsMadeAgainWithTheNextList(t *testing.T) {
	var calls int
	answer := map[string]string{}
	previous := containerImageIDs
	containerImageIDs = func(ids []string) map[string]string {
		calls++
		out := map[string]string{}
		for _, id := range ids {
			if v, ok := answer[id]; ok {
				out[id] = v
			}
		}
		return out
	}
	t.Cleanup(func() { containerImageIDs = previous })

	cs, _, _ := scanFixtures()
	m := activityModel(t, 200)
	list := ContainersListMsg{Containers: cs}
	read := func() {
		t.Helper()
		next, c := step(t, m, list)
		m = next
		for _, msg := range testutil.Msgs(c) {
			m = feed(t, m, msg)
		}
	}

	read()
	if calls != 1 {
		t.Fatalf("%d reads for the first list, want 1", calls)
	}
	read() // the first one answered nothing
	if calls != 2 {
		t.Fatalf("%d reads after a failed one and a new list, want 2", calls)
	}
	read() // and the second one failed too: once per list, never more
	if calls != 3 {
		t.Fatalf("%d reads, want one per list (3)", calls)
	}

	for _, c := range cs {
		answer[c.ID] = idImgA
	}
	read()
	if calls != 4 {
		t.Fatalf("%d reads, want 4", calls)
	}
	read() // answered: not repeated
	if calls != 4 {
		t.Errorf("an answered read was made again (%d reads)", calls)
	}
}
