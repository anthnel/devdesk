package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// OC-42 (DEVDESK-853): the inspect of an image opened from the Layers level goes through the
// router, and esc brings the user back to the level, on the same row, on the same tab. The
// engine is out of reach (PATH is emptied by seedOCILayers): the request is read, not loaded.

// inspectLayers is a history of three layers, the middle one holding a value the level masks.
func inspectLayers() ociresources.ImageLayersMsg {
	at := time.Date(2023, 3, 14, 9, 26, 53, 0, time.UTC)
	return ociresources.ImageLayersMsg{Gen: 1, ID: layersImageID, Layers: []docker.ImageLayer{
		{ID: "<missing>", CreatedAt: at, Size: 1_000_000, SizeKnown: true, CreatedBy: `CMD ["nginx"]`},
		{ID: "<missing>", CreatedAt: at, Size: 2_000_000, SizeKnown: true, CreatedBy: "ENV API_TOKEN=hunter2"},
		{ID: "<missing>", CreatedAt: at, Size: 3_000_000, SizeKnown: true, CreatedBy: "ADD file:abc123 in /"},
	}}
}

func ociRender(a *App) string {
	return a.views[command.ViewOCIResources].(interface{ Render() string }).Render()
}

func ociTitle(a *App) string {
	return ansi.Strip(a.views[command.ViewOCIResources].(interface{ GetTitle() string }).GetTitle())
}

// openInspectFromTheLevel presses enter on the level through the router and delivers the
// request to it, as the program does.
func openInspectFromTheLevel(t *testing.T, a *App) {
	t.Helper()
	_, cmd := a.Update(testutil.Key("enter"))
	open, ok := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd)
	if !ok || open.Source == nil {
		t.Fatalf("enter on the Layers level produced %T, want a uiviewer.OpenRequestMsg", testutil.Msg(cmd))
	}
	a.Update(open)
	if a.currentView != command.ViewViewer {
		t.Fatalf("current view = %s after the request, want the viewer", a.currentView)
	}
	if held, ok := a.views[command.ViewViewer].(uiviewer.Model); !ok || held.OriginView != command.ViewOCIResources {
		t.Fatalf("the viewer was not opened from the OCI view: %#v", a.views[command.ViewViewer])
	}
}

// escFromTheViewer presses esc on the viewer and delivers the way back to the router.
func escFromTheViewer(t *testing.T, a *App) {
	t.Helper()
	_, cmd := a.Update(testutil.Key("esc"))
	back, ok := testutil.MsgOf[uiviewer.BackToOriginMsg](cmd)
	if !ok {
		t.Fatalf("esc on the viewer produced %T, want a BackToOriginMsg", testutil.Msg(cmd))
	}
	a.Update(back)
}

// Criterion 1 and `esc`: the viewer opens, esc goes back to the Layers level, which is where it
// was: the same title, the same tab, the same layers, the cursor on the same row (the render
// draws the cursor, so an equal render is an equal cursor).
func TestEscFromTheImageInspectComesBackToTheLayersLevelOnTheSameRow(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCILayers(t, a)
	a.currentView = command.ViewOCIResources
	a.Update(inspectLayers())
	atTop := ociRender(a)
	a.Update(testutil.Key("down"))
	before := ociRender(a)
	if before == atTop {
		t.Fatal("setup: the render does not show the cursor, so this test could not see it move")
	}
	title := ociTitle(a)

	openInspectFromTheLevel(t, a)
	escFromTheViewer(t, a)

	if a.currentView != command.ViewOCIResources {
		t.Fatalf("current view = %s after esc, want the OCI view", a.currentView)
	}
	if got := ociTitle(a); got != title || !strings.Contains(got, "(Layers)") {
		t.Errorf("title = %q after esc, want the level's %q", got, title)
	}
	if got := ociRender(a); got != before {
		t.Errorf("the level is not as it was (cursor or rows moved):\n got: %q\nwant: %q", ansi.Strip(got), ansi.Strip(before))
	}
	if !strings.Contains(ociFooter(a), "3 layers") {
		t.Errorf("footer = %q, want the level's count", ociFooter(a))
	}
}

// OC-13, S9 (the rule of OC-41: a reveal ends with the screen): the layers revealed with `m`
// are masked again when the user comes back from the inspect, which is another screen.
// DERIVED FROM OC-41, NOT FROM THE STORY: the story does not say what happens to the reveal
// of the level while the inspect is open (see the report's questions).
func TestTheLayersAreMaskedAgainAfterTheInspect(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCILayers(t, a)
	a.currentView = command.ViewOCIResources
	a.Update(inspectLayers())
	a.Update(testutil.Key("m"))
	if !strings.Contains(ociBody(a), "hunter2") {
		t.Fatal("setup: m did not reveal the layers")
	}

	openInspectFromTheLevel(t, a)
	escFromTheViewer(t, a)

	if strings.Contains(ociBody(a)+ociFooter(a), "hunter2") {
		t.Errorf("the layers came back in the clear after the inspect:\n%s", ociBody(a))
	}
	if body := ociBody(a); !strings.Contains(body, "API_TOKEN=********") || !strings.Contains(ociTitle(a), "(Layers)") {
		t.Errorf("the level did not come back masked and open:\n%s", body)
	}
}
