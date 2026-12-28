package ociresources

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1083. Two images of one repository with no local tag (a cluster tool pulls its node
// images by digest) are both listed as `kindest/node`. A scan of one of them was keyed by that
// name: the run, the indicator, the cache entry and the stored report all named both rows, so `S`
// on one row showed both scanning and the second scan overwrote the first one's result. An
// untagged image is identified by its short ID, which names exactly one image and which the
// scanner resolves locally.

var (
	nodeA = docker.Image{ID: "a1ed56cfb0e7", Repository: "kindest/node", Tag: "<none>"}
	nodeB = docker.Image{ID: "7416a61b42b1", Repository: "kindest/node", Tag: "<none>"}
)

func untaggedModel(t *testing.T) Model {
	t.Helper()
	return imagesModel(t, nodeA, nodeB)
}

func TestSOnAnUntaggedImageScansThatImageOnly(t *testing.T) {
	noDocker(t)
	m := selectImageID(t, untaggedModel(t), nodeA.ID)

	_, cmd := step(t, m, testutil.Key(keymap.Scan))

	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("S produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	if len(start.Run.Items) != 1 {
		t.Fatalf("Run.Items = %+v, want one item", start.Run.Items)
	}
	item := start.Run.Items[0]
	if item.Target != nodeA.ID {
		t.Errorf("Run target = %q, want the short ID %s: the bare repository names both untagged images", item.Target, nodeA.ID)
	}
	if !strings.Contains(item.Display, "kindest/node") || !strings.Contains(item.Display, nodeA.ID) {
		t.Errorf("Run display = %q, want the repository and the short ID, so `:jobs` tells the two apart", item.Display)
	}
}

func TestAScanOfOneUntaggedImageDoesNotShowOnTheOther(t *testing.T) {
	noDocker(t)
	m := feed(t, untaggedModel(t), jobs.ChangedMsg{Runs: runningScan(nodeA.ID)})

	if !m.scanningImageRow(nodeA) {
		t.Error("the row of the scanned image does not show its scan")
	}
	if m.scanningImageRow(nodeB) || m.scanRunningRow(nodeB) {
		t.Error("the other untagged image of the repository shows the scan of the first")
	}
	// A run started before the fix, keyed by the bare repository, names no image: neither row.
	m = feed(t, m, jobs.ChangedMsg{Runs: runningScan("kindest/node")})
	if m.scanningImageRow(nodeA) || m.scanningImageRow(nodeB) {
		t.Error("a run keyed by the bare repository was attributed to an untagged image")
	}
}

func TestACachedUntaggedNameIsReadOnlyByTheImageItRecords(t *testing.T) {
	noDocker(t)
	m := feed(t, untaggedModel(t), ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		"kindest/node": {ImageID: "sha256:" + nodeA.ID + strings.Repeat("0", 52), Critical: 7},
	}})

	if _, ok := scanEntryFor(m.scanCache, nodeA); !ok {
		t.Error("the image the entry records does not read it")
	}
	if e, ok := scanEntryFor(m.scanCache, nodeB); ok {
		t.Errorf("the other untagged image reads the entry of the first: %+v", e)
	}
}

func TestScanAllQueuesEachUntaggedImageUnderItsOwnKey(t *testing.T) {
	noDocker(t)
	_, cmd := scanAll(t, untaggedModel(t), false)

	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("A produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	var targets []string
	for _, item := range start.Run.Items {
		targets = append(targets, item.Target)
	}
	if len(targets) != 2 || targets[0] == targets[1] {
		t.Errorf("A queued %v, want one item per untagged image, each under its short ID", targets)
	}
}

// The scan the router asks for when a stored report is missing names a cache key. An untagged
// name is resolved through the ID its entry records; one that records none names no image, and
// nothing is scanned: the scanner would pull `kindest/node:latest`, another image.
func TestARescanOfAnUntaggedNameScansTheImageItsEntryRecords(t *testing.T) {
	noDocker(t)
	m := feed(t, untaggedModel(t), ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
		"kindest/node": {ImageID: nodeB.ID},
	}})

	job, ok := m.scanJobNamed("kindest/node")
	if !ok || job.Name != nodeB.ID || job.Target != nodeB.ID || job.ImageID != nodeB.ID {
		t.Errorf("scanJobNamed = (%+v, %v), want the scan of image B under its short ID", job, ok)
	}

	m.scanCache["kindest/node"] = cache.ImageScanEntry{}
	if job, ok := m.scanJobNamed("kindest/node"); ok {
		t.Errorf("an untagged name whose entry records no ID was scanned as %+v", job)
	}
}

// N then Run container on an untagged image runs that image, by ID: the bare repository would
// make the engine pull `kindest/node:latest`.
func TestRunContainerOnAnUntaggedImageNamesItsID(t *testing.T) {
	if got := launchRef(nodeA); got != nodeA.ID {
		t.Errorf("launchRef = %q, want the image ID %s", got, nodeA.ID)
	}
	tagged := docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "v1"}
	if got := launchRef(tagged); got != "api:v1" {
		t.Errorf("launchRef = %q, want the name of a tagged image", got)
	}
}

// A sentence about an untagged image (the delete confirmation, the layers title, `:jobs`) tells
// two of them apart.
func TestTheLabelOfAnUntaggedImageCarriesItsShortID(t *testing.T) {
	if a, b := imageLabel(nodeA), imageLabel(nodeB); a == b {
		t.Errorf("imageLabel gives %q for both untagged images", a)
	}
	if got := imageLabel(docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "v1"}); got != "api:v1" {
		t.Errorf("imageLabel of a tagged image = %q, want its name", got)
	}
}

// An agent that asks for an untagged name that two images carry gets a refusal, not a scan of
// whichever came last; the short ID names one.
func TestAnMCPScanOfAnAmbiguousUntaggedNameIsRefused(t *testing.T) {
	noDocker(t)
	m := untaggedModel(t)

	_, cmd := step(t, m, ImageScanRequestedMsg{Images: []string{"kindest/node"}})
	if _, ok := testutil.MsgOf[jobs.StartMsg](cmd); ok {
		t.Error("a scan of an untagged name two images carry was started")
	}

	_, cmd = step(t, m, ImageScanRequestedMsg{Images: []string{nodeB.ID}})
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("a scan by short ID produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	if got := start.Run.Items[0].Target; got != nodeB.ID {
		t.Errorf("Run target = %q, want %s", got, nodeB.ID)
	}
}

// runTargets is the targets of the run a command starts, in order.
func runTargets(t *testing.T, cmd tea.Cmd) []string {
	t.Helper()
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	var targets []string
	for _, item := range start.Run.Items {
		targets = append(targets, item.Target)
	}
	return targets
}

// One image listed untagged under two repositories has one key: a run that named it twice would
// wait for a second finish that never comes, and never end.
func TestOneImageUnderTwoUntaggedNamesIsQueuedOnce(t *testing.T) {
	noDocker(t)
	twice := docker.Image{ID: nodeA.ID, Repository: "mirror.local/kindest/node", Tag: "<none>"}
	m := imagesModel(t, nodeA, twice)

	_, cmd := scanAll(t, m, false)
	if got := runTargets(t, cmd); len(got) != 1 || got[0] != nodeA.ID {
		t.Errorf("A queued %v, want the image once, under its short ID", got)
	}
	_, cmd = scanAll(t, m, true)
	if got := runTargets(t, cmd); len(got) != 1 {
		t.Errorf("A with the purge queued %v, want the image once", got)
	}
}

func TestAnMCPRequestNamingOneImageTwiceQueuesItOnce(t *testing.T) {
	noDocker(t)
	_, cmd := step(t, untaggedModel(t), ImageScanRequestedMsg{Images: []string{nodeA.ID, nodeA.ID}})
	if got := runTargets(t, cmd); len(got) != 1 {
		t.Errorf("the request queued %v, want the image once", got)
	}
}

// Two tags of one image are one image: asking for it by ID is not ambiguous.
func TestAnMCPRequestByIDOfAnImageWithTwoTagsIsServed(t *testing.T) {
	noDocker(t)
	m := imagesModel(t,
		docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "v1"},
		docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "latest"},
	)
	_, cmd := step(t, m, ImageScanRequestedMsg{Images: []string{"bbbbbbbbbbbb"}})
	if got := runTargets(t, cmd); len(got) != 1 {
		t.Errorf("the request queued %v, want one scan of the image", got)
	}
}

// imageRowOf is the row imageRows builds for the image with that ID.
func imageRowOf(t *testing.T, m Model, id string) imageRow {
	t.Helper()
	for _, r := range m.imageRows() {
		if r.Image.ID == id {
			return r
		}
	}
	t.Fatalf("no row for %s", id)
	return imageRow{}
}

// The activity column and the failure marker of an untagged row read the scan under its short
// ID, the key every scan of it runs under: the bare repository would show nothing, or both rows.
func TestTheActivityOfAnUntaggedRowIsItsOwnScan(t *testing.T) {
	noDocker(t)
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		runs     []jobs.Run
		failures []jobs.Failure
		want     indicator.State
	}{
		{"running", []jobs.Run{ociRun(jobs.KindScan, ociCtx, jobs.ItemRunning, nodeA.ID)}, nil, indicator.Running},
		{"queued", []jobs.Run{ociRun(jobs.KindScan, ociCtx, jobs.ItemQueued, nodeA.ID)}, nil, indicator.Queued},
		{"failed", nil, []jobs.Failure{ociFailure(jobs.KindScan, ociCtx, nodeA.ID, t0)}, indicator.Failed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := feed(t, untaggedModel(t), jobs.ChangedMsg{Runs: tc.runs, Failures: tc.failures, Context: ociCtx})
			if got := imageRowOf(t, m, nodeA.ID).Activity.State; got != tc.want {
				t.Errorf("row A state = %v, want %v", got, tc.want)
			}
			if got := imageRowOf(t, m, nodeB.ID).Activity.State; got != indicator.Idle {
				t.Errorf("row B state = %v, want idle: the scan is image A's", got)
			}
		})
	}
	// A scan keyed by the bare repository names no one image: neither row shows it.
	m := feed(t, untaggedModel(t), jobs.ChangedMsg{Runs: []jobs.Run{ociRun(jobs.KindScan, ociCtx, jobs.ItemRunning, "kindest/node")}, Context: ociCtx})
	for _, id := range []string{nodeA.ID, nodeB.ID} {
		if got := imageRowOf(t, m, id).Activity.State; got != indicator.Idle {
			t.Errorf("row %s state = %v under a scan of the bare repository, want idle", id, got)
		}
	}
}

// A tagged row keeps reading its name, and also shows a scan a container asked for under its ID.
func TestTheActivityOfATaggedRowAlsoReadsItsShortID(t *testing.T) {
	noDocker(t)
	api := docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "v1"}
	for _, target := range []string{"api:v1", "bbbbbbbbbbbb"} {
		m := feed(t, imagesModel(t, api), jobs.ChangedMsg{Runs: []jobs.Run{ociRun(jobs.KindScan, ociCtx, jobs.ItemRunning, target)}, Context: ociCtx})
		if got := imageRowOf(t, m, api.ID).Activity.State; got != indicator.Running {
			t.Errorf("a scan under %q: row state = %v, want running", target, got)
		}
	}
}
