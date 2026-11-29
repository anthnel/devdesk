package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/containers"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-46 (DEVDESK-857), the router's half: `S` in the Containers view scans the image of the row
// by the action of the OCI view, wherever the user is and whether or not that view was ever built.
//
// What the router has to do, and the tests hold:
//
//   - ociresources.ContainerImageScanRequestedMsg goes to the OCI view like an agent's request
//     does (invoke.go): the view is built if it does not exist, the message is handed to it, and
//     the user STAYS where they are (unlike J, which goes somewhere; the scan runs in the
//     background and its progress is in `:jobs`). The view built for the request has the router's
//     detection of the scanners (createView does it), so the guard it applies is the real one;
//   - the run that comes back (jobs.StartMsg) is admitted by the registry like any other, and
//     every view, Containers included, gets the snapshot (a scan of its image greys S);
//   - when the scan ends (ImageScanFinishedMsg), the OCI view hears it (it already does) AND the
//     Containers view, if it exists, wherever the user is: it fills `C` and `H` from the entry
//     the message carries. The cache file is the OCI view's to write; the two views never share
//     a pointer, they share the disk and this message. A Containers view that does not exist is
//     not built for it.

// scanTargets is the Containers view with two containers, the way a session leaves it: a list,
// the image IDs the engine reported, and a detection that lets a scan run. The cursor is on the
// first row, web1.
func containersOnScreen(t *testing.T, report *scan.Report) (*App, *fakeView) {
	t.Helper()
	oci := &fakeView{}
	a := routerAt(t, oci, 180, 40)
	delete(a.views, command.ViewDashboard)
	view := containers.New(testConfig())
	a.views[command.ViewContainers] = view
	a.currentView = command.ViewContainers
	a.sharedState.Tools = report
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: 180, Height: 40},
		containers.ContainersListMsg{Containers: []docker.Container{
			{ID: "aaaa111122223333", Name: "web1", Image: "nginx:1.27", State: "running"},
			{ID: "bbbb111122223333", Name: "api1", Image: "redis:7", State: "running"},
		}},
		containers.ContainerImageIDsMsg{IDs: map[string]string{
			"aaaa111122223333": "sha256:" + hex("a"),
			"bbbb111122223333": "sha256:" + hex("b"),
		}},
		shared.ScanToolsMsg{Report: report},
	} {
		a.Update(msg)
	}
	// The table sorts by name, so the cursor starts on api1: one step down puts it on web1.
	a.Update(testutil.Key("down"))
	return a, oci
}

func hex(d string) string {
	out := ""
	for i := 0; i < 64; i++ {
		out += d
	}
	return out
}

func binaryTrivyReport() *scan.Report {
	return &scan.Report{
		Tools: map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceBinary, Binary: "/usr/bin/trivy"}},
	}
}

// startsOf are the jobs.StartMsg a command produced.
func startsOf(cmd tea.Cmd) []jobs.StartMsg {
	var out []jobs.StartMsg
	for _, msg := range testutil.Msgs(cmd) {
		if start, ok := msg.(jobs.StartMsg); ok {
			out = append(out, start)
		}
	}
	return out
}

// The whole route, from the key: S on the row of the Containers view reaches the router as a
// request, the OCI view is built for it, the user stays on Containers, a scan run is started for
// the image of the row, and the registry admits it, so `:jobs` shows it.
func TestSInContainersStartsTheScanOfTheImageInTheOCIViewAndStaysOnContainers(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no engine: the OCI view must not need one to start the run
	a, _ := containersOnScreen(t, binaryTrivyReport())
	if _, built := a.views[command.ViewOCIResources]; built {
		t.Fatal("setup: the OCI view was already built")
	}

	_, cmd := a.Update(testutil.Key("S"))
	var request ociresources.ContainerImageScanRequestedMsg
	found := false
	for _, msg := range testutil.Msgs(cmd) {
		if r, ok := msg.(ociresources.ContainerImageScanRequestedMsg); ok {
			request, found = r, true
		}
	}
	if !found {
		t.Fatalf("S in the Containers view produced no request for the OCI view: %v", testutil.Msgs(cmd))
	}
	if request.Image != "nginx:1.27" || request.ImageID != "sha256:"+hex("a") {
		t.Fatalf("the request is %+v, want the image of web1", request)
	}

	_, cmd = a.Update(request)

	if a.currentView != command.ViewContainers {
		t.Errorf("currentView = %q, want the user to stay on containers", a.currentView)
	}
	if _, built := a.views[command.ViewOCIResources].(ociresources.Model); !built {
		t.Fatalf("the OCI view was not built for the request: %T", a.views[command.ViewOCIResources])
	}
	starts := startsOf(cmd)
	if len(starts) != 1 {
		t.Fatalf("the request started %d runs, want 1", len(starts))
	}
	// Cached and named under the short ID of the image (not the tag `ps` printed), with the name as display.
	if run := starts[0].Run; run.Kind != jobs.KindScan || len(run.Items) != 1 || run.Items[0].Target != "aaaaaaaaaaaa" || run.Items[0].Display != "nginx:1.27" {
		t.Errorf("the run is %+v, want a scan of the image aaaaaaaaaaaa shown as nginx:1.27", run)
	}

	a.Update(starts[0])
	unfinished := jobs.Unfinished(a.changedMsg().Runs)
	if len(unfinished) != 1 || unfinished[0].Kind != jobs.KindScan {
		t.Fatalf("the registry holds %+v, want the scan of the request", unfinished)
	}
}

// The guard is the one of the Images tab even for a view built for the request: the router's
// detection says nothing can scan an image, and nothing starts.
func TestTheOCIViewBuiltForARequestAppliesTheRoutersDetection(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a, _ := containersOnScreen(t, &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}})

	_, cmd := a.Update(ociresources.ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: "sha256:" + hex("a")})

	if starts := startsOf(cmd); len(starts) != 0 {
		t.Errorf("a scan started although the router's detection says no scanner can scan an image: %+v", starts[0].Run)
	}
	if a.currentView != command.ViewContainers {
		t.Errorf("currentView = %q, want containers", a.currentView)
	}
}

// A request while the OCI view already exists (off screen, with its own listing) reaches the
// same view and starts the run there.
func TestARequestReachesTheExistingOCIViewWhereverTheUserIs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a, _ := containersOnScreen(t, binaryTrivyReport())
	a.createView(command.ViewOCIResources)
	before, ok := a.views[command.ViewOCIResources].(ociresources.Model)
	if !ok {
		t.Fatalf("the OCI view is %T", a.views[command.ViewOCIResources])
	}

	_, cmd := a.Update(ociresources.ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: "sha256:" + hex("a")})

	if len(startsOf(cmd)) != 1 {
		t.Fatalf("the request started %d runs, want 1", len(startsOf(cmd)))
	}
	if after, ok := a.views[command.ViewOCIResources].(ociresources.Model); !ok || after.WantsBlink() != before.WantsBlink() {
		t.Error("the OCI view was replaced or broken by the request")
	}
}

// ── The cache is shared by the message the scan ends with ────────────────────

// The end of a scan reaches the OCI view (as before) and the Containers view, on screen or not,
// and never the view that is merely current.
func TestAFinishedImageScanReachesTheContainersViewToo(t *testing.T) {
	finished := ociresources.ImageScanFinishedMsg{
		ImageName: "nginx:1.27",
		Entry:     cache.ImageScanEntry{ImageID: "sha256:" + hex("a"), Critical: 2, High: 5},
	}
	for _, onScreen := range []command.ViewType{command.ViewDashboard, command.ViewContainers, command.ViewOCIResources} {
		t.Run(string(onScreen), func(t *testing.T) {
			dashboard, oci, containersView, other := &fakeView{}, &fakeView{}, &fakeView{}, &fakeView{}
			a := router(t, dashboard)
			a.views[command.ViewOCIResources] = oci
			a.views[command.ViewContainers] = containersView
			a.views[command.ViewWorkspaces] = other
			a.currentView = onScreen

			a.Update(finished)

			if _, ok := receivedOf[ociresources.ImageScanFinishedMsg](oci); !ok {
				t.Error("the OCI view did not hear the end of its scan")
			}
			got, ok := receivedOf[ociresources.ImageScanFinishedMsg](containersView)
			if !ok {
				t.Fatal("the Containers view did not hear the end of the scan: its C and H columns would stay at \"-\" until the next read")
			}
			if got.Entry.Critical != 2 || got.ImageName != "nginx:1.27" {
				t.Errorf("the Containers view received %+v, want the message as it is", got)
			}
			if n := countOf[ociresources.ImageScanFinishedMsg](containersView); n != 1 {
				t.Errorf("the Containers view received the message %d times, want once", n)
			}
			if _, ok := receivedOf[ociresources.ImageScanFinishedMsg](other); ok {
				t.Error("a view that has nothing to do with images received the end of the scan")
			}
			if onScreen != command.ViewOCIResources && onScreen != command.ViewContainers {
				if _, ok := receivedOf[ociresources.ImageScanFinishedMsg](dashboard); ok {
					t.Error("the end of a scan was also delivered to the view on screen")
				}
			}
			if a.currentView != onScreen {
				t.Errorf("the end of a scan moved the user from %s to %s", onScreen, a.currentView)
			}
		})
	}
}

// A Containers view that does not exist is not built for the end of a scan.
func TestAFinishedImageScanDoesNotBuildTheContainersView(t *testing.T) {
	a := router(t, &fakeView{})
	a.views[command.ViewOCIResources] = &fakeView{}

	a.Update(ociresources.ImageScanFinishedMsg{ImageName: "nginx:1.27"})

	if _, built := a.views[command.ViewContainers]; built {
		t.Error("the router built the Containers view for the end of a scan")
	}
}

// countOf is how many messages of type T the view was forwarded.
func countOf[T tea.Msg](v *fakeView) int {
	n := 0
	for _, msg := range v.received {
		if _, ok := msg.(T); ok {
			n++
		}
	}
	return n
}
