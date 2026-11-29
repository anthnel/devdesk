package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-41 (DEVDESK-852): the history of an image reaches the OCI view wherever the user is, and
// what `m` revealed does not outlive the screen. The read can last up to its 60 s deadline: an
// answer dropped because the user went to another view left the level on "Loading layers..."
// for good; a reveal kept by the cached view showed the values in the clear on the way back.

const layersImageID = "e1e1e1e1e1e1"

// seedOCILayers opens the Layers level of an image in the OCI view the router holds, with the
// engine out of reach (the read's command is never run). The first opening has Gen 1.
func seedOCILayers(t *testing.T, a *App) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewOCIResources)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		ociresources.ImagesListMsg{Images: []docker.Image{{ID: layersImageID, Repository: "nginx", Tag: "1.27"}}},
		testutil.Key("right"),
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)
	if !strings.Contains(ociFooter(a), "Loading layers") {
		t.Fatalf("setup: → did not open the level loading; footer = %q", ociFooter(a))
	}
}

func ociBody(a *App) string {
	return ansi.Strip(a.views[command.ViewOCIResources].(interface{ Render() string }).Render())
}

func layersAnswer(command string) ociresources.ImageLayersMsg {
	return ociresources.ImageLayersMsg{Gen: 1, ID: layersImageID, Layers: []docker.ImageLayer{
		{ID: "<missing>", Size: 5_000_000, SizeKnown: true, CreatedBy: command},
	}}
}

// The user went to another view while the engine was read: the view still hears the answer,
// and the layers are there when the user comes back.
func TestImageLayersAnswerReachesTheOCIViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCILayers(t, a)

	a.Update(layersAnswer("RUN echo routed"))

	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
	}
	if strings.Contains(ociFooter(a), "Loading layers") {
		t.Error("the Layers level is still loading: the answer sent while its view was off screen was dropped")
	}
	a.currentView = command.ViewOCIResources
	if body := ociBody(a); !strings.Contains(body, "RUN echo routed") {
		t.Errorf("back on the view the level does not show the layers:\n%s", body)
	}
	if !strings.Contains(ociFooter(a), "1 layer") {
		t.Errorf("footer = %q, want the count of the layers", ociFooter(a))
	}
}

// An answer for a level that is not the one open (another opening) is still dropped.
func TestImageLayersAnswerOfAnotherOpeningIsDropped(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCILayers(t, a)
	stale := layersAnswer("RUN echo stale")
	stale.Gen = 7

	a.Update(stale)

	if strings.Contains(ociBody(a), "RUN echo stale") || !strings.Contains(ociFooter(a), "Loading layers") {
		t.Error("an answer of another opening reached the level")
	}
}

// OC-13, S9: reveal, leave the view through the router, come back: the values are masked
// again, the level and its rows are where they were. The negative control proves the surface
// holds the value while revealed.
func TestTheRevealEndsWhenTheUserLeavesTheOCIView(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCILayers(t, a)
	a.currentView = command.ViewOCIResources
	a.Update(layersAnswer("ENV " + canary.Entry))

	surface := canary.Text("the OCI view, body and footer", func() string { return ociBody(a) + "\n" + ociFooter(a) })
	var masked canary.Surfaces
	masked.Add(surface)
	masked.AssertAbsent(t)

	a.Update(testutil.Key("m"))
	canary.AssertPresent(t, surface) // the control: revealed, the test can see the value

	a.switchView(command.ViewDashboard)
	a.switchView(command.ViewOCIResources)

	masked.AssertAbsent(t)
	if body := ociBody(a); !strings.Contains(body, "ENV "+canary.Name+"=********") {
		t.Errorf("the level did not come back masked on the same row:\n%s", body)
	}
}
