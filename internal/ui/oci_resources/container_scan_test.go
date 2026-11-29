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
	nginxID    = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	nginxShort = "aaaaaaaaaaaa"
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
	// The key is the short ID of the image, not the tag `ps` prints: the entry belongs to that image
	// and to no tag; the name stays readable in `:jobs` as the display.
	if len(start.Run.Items) != 1 || start.Run.Items[0].Target != nginxShort || start.Run.Items[0].Display != "nginx:1.27" {
		t.Errorf("Run.Items = %+v, want one item targeting %s (the cache key) displayed as nginx:1.27", start.Run.Items, nginxShort)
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
	if done.ImageName != nginxShort || done.Err != nil {
		t.Fatalf("the scan finished with %+v, want a success cached under %s", done, nginxShort)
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
	entry := cached.Get(nginxShort)
	if entry == nil || !docker.SameImageID(entry.ImageID, nginxID) {
		t.Errorf("the cache on disk holds %+v under %s, want an entry that records the image ID", entry, nginxShort)
	}
	if _, err := cache.LoadImageScanResult(nginxShort); err != nil {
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
		{"the image is already being scanned", nil, runningScan(nginxShort), containerRequest()},
		{"the request names no image", nil, nil, ContainerImageScanRequestedMsg{ImageID: nginxID}},
		{"the request names an image that reads as a flag", nil, nil, ContainerImageScanRequestedMsg{Image: "--help", ImageID: nginxID}},
		{"the request carries no image ID", nil, nil, ContainerImageScanRequestedMsg{Image: "nginx:1.27"}},
		{"the request carries a malformed image ID", nil, nil, ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: "--format={{.Id}}"}},
		{"the request carries a short image ID", nil, nil, ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: "abc"}},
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

// When the image listed under the name `ps` printed is this very image, the scan is cached and
// named under that name too, so the Images tab finds it by name.
func TestARequestForTheImageListedUnderItsNameIsCachedUnderTheName(t *testing.T) {
	noDocker(t)
	m := imagesModel(t, docker.Image{ID: "aaaaaaaaaaaa", Repository: "nginx", Tag: "1.27"})

	_, cmd := step(t, m, containerRequest())

	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
	}
	if got := start.Run.Items[0].Target; got != "nginx:1.27" {
		t.Errorf("Run target = %q, want the name of the listed image, which is the image", got)
	}
}

// The scenario of the retag, on both engines: a container runs image X by the tag nginx:1.27, and
// the tag has since moved to image Y. The scan the container asked for belongs to X: the Images
// row of Y stays unscanned, the row of X (now untagged) shows it, and an older entry cached under
// the tag that records X does not read as Y's either.
func TestTheScanOfAContainersImageSurvivesARetag(t *testing.T) {
	x := docker.Image{ID: "aaaaaaaaaaaa", Repository: "<none>", Tag: "<none>"}
	y := docker.Image{ID: "bbbbbbbbbbbb", Repository: "nginx", Tag: "1.27"}
	for _, name := range []string{"docker", "podman"} {
		t.Run(name, func(t *testing.T) {
			withEngine(t, name)
			noDocker(t)
			// Docker prints an image ID with its sha256: prefix, Podman without it.
			id := nginxID
			if name == "podman" {
				id = strings.TrimPrefix(nginxID, "sha256:")
			}
			m := imagesModel(t, y, x)
			if len(m.imageRows()) != 2 {
				t.Fatalf("setup: %d rows, want 2", len(m.imageRows()))
			}

			_, cmd := step(t, m, ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: id})
			start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
			if !ok {
				t.Fatalf("the request produced %T, want jobs.StartMsg", testutil.Msg(cmd))
			}
			key := start.Run.Items[0].Target
			if key == "nginx:1.27" {
				t.Fatalf("the run is cached under the tag, which names Y now")
			}
			done := ImageScanFinishedMsg{ImageName: key, Entry: cache.ImageScanEntry{ImageID: id, Critical: 3, High: 4}}
			m = feed(t, m, done)

			rows := map[string]imageRow{}
			for _, r := range m.imageRows() {
				rows[r.Image.ID] = r
			}
			if rows[y.ID].Scanned {
				t.Errorf("the row of nginx:1.27 (image Y) shows the scan of image X: %+v", rows[y.ID].Entry)
			}
			if r := rows[x.ID]; !r.Scanned || r.Entry.Critical != 3 {
				t.Errorf("the row of image X shows %+v (scanned %v), want the scan its container asked for", r.Entry, r.Scanned)
			}

			// An entry the tag held before the retag, recorded for X, is not Y's.
			m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{
				"nginx:1.27": {ImageID: id, Critical: 9},
				key:          done.Entry,
			}})
			for _, r := range m.imageRows() {
				if r.Image.ID == y.ID && r.Scanned {
					t.Errorf("the old entry of the tag reads as the scan of Y: %+v", r.Entry)
				}
			}
			// The browser reads names: the tag's old entry is not served there either.
			if _, ok := m.browserScanCache()["nginx:1.27"]; ok {
				t.Error("the registry browser would read the scan of X under the tag now carried by Y")
			}
			// An entry that records no ID (written before this change) is still read by name.
			m = feed(t, m, ScanCacheLoadedMsg{Entries: map[string]cache.ImageScanEntry{"nginx:1.27": {Critical: 1}}})
			for _, r := range m.imageRows() {
				if r.Image.ID == y.ID && !r.Scanned {
					t.Error("an entry without an ID is no longer read by name")
				}
			}
		})
	}
}
