package ociresources

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-46 (DEVDESK-857): the Containers view's `S` asks THIS view to scan the image of a container
// (ContainerImageScanRequestedMsg), so the scan has one implementation (scanOneImageCmd), one
// guard (imageScan's checks) and one place in `:jobs`.
//
// What the tests hold:
//
//   - the request is self-sufficient: it names the image and carries its ID, and it does NOT wait
//     for the image list, nor ask the engine for it. The router builds this view for it when the
//     user never opened the OCI view, and a view built that way is never handed the answer of a
//     listing it asks for while it is off screen, so a request that waited would never be served;
//   - the run is the one of `S` on the Images tab (jobs.KindScan, origin this view, target the
//     image name, which is also the cache key), and what the scanner is given is the image ID, so
//     a tag that moved cannot redirect the scan to another image;
//   - the cache entry of EVERY scan records the ID of the image it describes (ImageScanEntry.ImageID,
//     which no scan filled until now): it is what the Containers view joins on (criterion 3);
//   - the guard of the Images tab holds here too (no scanner, no socket, already scanning), and
//     nothing starts for a request that names no image.

const (
	nginxID = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func containerRequest() ContainerImageScanRequestedMsg {
	return ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: nginxID}
}

// A request for an image the view has never listed starts a scan run: no list, no engine call.
func TestAContainerImageScanRequestStartsTheScanRunWithoutAList(t *testing.T) {
	noDocker(t) // an empty PATH: a read of the images or of the engine would fail loudly
	m := newTestModel(t)

	_, cmd := step(t, m, containerRequest())

	msgs := testutil.Msgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("the request produced %d messages (%v), want the one start of the run: it must not ask for the image list", len(msgs), msgs)
	}
	start, ok := msgs[0].(jobs.StartMsg)
	if !ok {
		t.Fatalf("the request produced %T, want jobs.StartMsg", msgs[0])
	}
	if start.Run.Kind != jobs.KindScan {
		t.Errorf("Run.Kind = %v, want jobs.KindScan, the kind of S on the Images tab", start.Run.Kind)
	}
	if start.Run.Origin != command.ViewOCIResources {
		t.Errorf("Run.Origin = %q, want the OCI view: `:jobs` sends the user back where the scan lives", start.Run.Origin)
	}
	if len(start.Run.Items) != 1 || start.Run.Items[0].Target != "nginx:1.27" {
		t.Errorf("Run.Items = %+v, want one item targeting nginx:1.27 (the cache key)", start.Run.Items)
	}
	if start.Work == nil {
		t.Error("the run has no work")
	}
}

// The work of the run scans the image BY ID, and caches the counts under the name with the ID
// in the entry. The scan itself is the one of the Images tab: the same messages, the same cache
// file, the same full report for Enter (Rule 126).
func TestTheRequestedScanIsRunByIDAndTheEntryRecordsTheID(t *testing.T) {
	fake := installFakeTrivy(t, trivyReport)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	m := newTestModel(t)
	// The default categories run Trivy once for the vulnerabilities and once for the secrets,
	// and the fake prints the same report to both: one stage, so the counts are the report's.
	m.config.Scan.Categories = vulnScan().Categories
	_, cmd := step(t, m, containerRequest())
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}

	var done ImageScanFinishedMsg
	for _, msg := range testutil.Msgs(start.Work("")) {
		if f, ok := msg.(ImageScanFinishedMsg); ok {
			done = f
		}
	}
	if done.ImageName != "nginx:1.27" || done.Err != nil {
		t.Fatalf("the scan finished with %+v, want a success for nginx:1.27", done)
	}
	if !docker.SameImageID(done.Entry.ImageID, nginxID) {
		t.Errorf("Entry.ImageID = %q, want the ID of the image the container runs (%s)", done.Entry.ImageID, nginxID)
	}
	if done.Entry.Critical != 1 || done.Entry.High != 2 {
		t.Errorf("Entry = %+v, want the counts of the report (1 critical, 2 high)", done.Entry)
	}

	var asked []string
	for _, inv := range fake.Invocations() {
		if inv.Tool == "trivy" && len(inv.Args) > 0 && inv.Args[0] == "image" {
			asked = inv.Args
		}
	}
	if asked == nil {
		t.Fatalf("trivy was never asked to scan an image: %+v", fake.Invocations())
	}
	if target := asked[len(asked)-1]; !strings.Contains(target, "aaaaaaaaaaaa") {
		t.Errorf("trivy was asked to scan %q, want the image ID as the target (a tag could name another image by now)", target)
	}

	cached, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatalf("reopening the scan cache: %v", err)
	}
	entry := cached.Get("nginx:1.27")
	if entry == nil || !docker.SameImageID(entry.ImageID, nginxID) {
		t.Errorf("the cache on disk holds %+v under nginx:1.27, want an entry that records the image ID", entry)
	}
	if _, err := cache.LoadImageScanResult("nginx:1.27"); err != nil {
		t.Errorf("the full report was not saved under the name: %v", err)
	}
}

// Every scan records the ID, not only the ones a container asks for: S on the Images tab gives
// the entry the ID of the row (criterion 3 reads entries written by any path).
func TestAScanFromTheImagesTabRecordsTheIDOfTheImage(t *testing.T) {
	installFakeTrivy(t, trivyReport)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	m := imagesModel(t, docker.Image{ID: "bbbbbbbbbbbb", Repository: "api", Tag: "v1"})

	_, cmd := step(t, m, testutil.Key(keymap.Scan))
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("S produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	var done ImageScanFinishedMsg
	for _, msg := range testutil.Msgs(start.Work("")) {
		if f, ok := msg.(ImageScanFinishedMsg); ok {
			done = f
		}
	}
	if done.Err != nil || done.ImageName != "api:v1" {
		t.Fatalf("the scan finished with %+v", done)
	}
	if !docker.SameImageID(done.Entry.ImageID, "bbbbbbbbbbbb") {
		t.Errorf("Entry.ImageID = %q, want the ID of the scanned row (bbbbbbbbbbbb)", done.Entry.ImageID)
	}
}

// ── The guard of the Images tab ──────────────────────────────────────────────

func TestAContainerImageScanRequestIsRefusedByTheGuardOfTheImagesTab(t *testing.T) {
	cases := []struct {
		name string
		deps *scan.Report
		jobs []jobs.Run
		msg  ContainerImageScanRequestedMsg
	}{
		{"no scanner can scan an image", &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}, nil, containerRequest()},
		{
			"trivy in a container and no socket",
			&scan.Report{
				Tools:           map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceContainer}},
				EngineAvailable: true,
			},
			nil, containerRequest(),
		},
		{"the image is already being scanned", nil, runningScan("nginx:1.27"), containerRequest()},
		{"the request names no image", nil, nil, ContainerImageScanRequestedMsg{ImageID: nginxID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noDocker(t)
			m := newTestModel(t)
			m.deps = tc.deps
			m = feed(t, m, jobs.ChangedMsg{Runs: tc.jobs})

			_, cmd := step(t, m, tc.msg)

			for _, msg := range testutil.Msgs(cmd) {
				if start, ok := msg.(jobs.StartMsg); ok {
					t.Errorf("a scan was started although the Images tab would have refused it: %+v", start.Run)
				}
			}
		})
	}
}

// With a detection that allows it, or none yet (not knowing is not knowing it is a no), the
// request runs.
func TestAContainerImageScanRequestRunsWhenTheGuardAllows(t *testing.T) {
	noDocker(t)
	for name, deps := range map[string]*scan.Report{
		"no detection yet": nil,
		"trivy as a binary": {
			Tools: map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceBinary, Binary: "/usr/bin/trivy"}},
		},
		"trivy in a container with the socket": {
			Tools:           map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceContainer}},
			EngineAvailable: true,
			ImageScanSocket: "/var/run/docker.sock",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t)
			m.deps = deps
			_, cmd := step(t, m, containerRequest())
			if _, ok := testutil.MsgOf[jobs.StartMsg](cmd); !ok {
				t.Errorf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
			}
		})
	}
}

// runningScan is a registry snapshot with a scan of the named image under way.
func runningScan(name string) []jobs.Run {
	run := jobs.NewRun(jobs.KindScan, command.ViewOCIResources, "", "images", name)
	run.Items[0].State = jobs.ItemRunning
	return []jobs.Run{run}
}
