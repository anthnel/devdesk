package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-45 (DEVDESK-856): the sizes `system df -v` gave reach the OCI view wherever the user is. The
// read can last up to its 5 s deadline, and a view that never hears the answer stays at "one read in
// flight" for good: no later ctrl+r or tick could read the sizes again. The usage read of OC-25 is
// not routed (it goes to the active view only); this one must be, like the answers of a `P`.

// seedOCIVolumes opens the OCI view on the Volumes tab under docker, with the engine out of reach
// (the commands are never run).
func seedOCIVolumes(t *testing.T, a *App) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(engine.Docker))
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewOCIResources)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		ociresources.VolumesListMsg{Volumes: []docker.Volume{{Name: "pgdata", Driver: "local"}, {Name: "spare", Driver: "local"}}},
		testutil.Key("tab"), testutil.Key("tab"),
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)
}

func TestVolumeSizesAnswerReachesTheOCIViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIVolumes(t, a)

	a.Update(ociresources.VolumeSizesMsg{Sizes: docker.VolumeSizes{"pgdata": 1_500_000}})

	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
	}
	a.currentView = command.ViewOCIResources
	body := ociBody(a)
	if !strings.Contains(body, "1.5 MB") {
		t.Errorf("back on the view the Size column does not show 1.5 MB: the answer sent while it was off screen was dropped:\n%s", body)
	}
}

// A failed or slow answer is heard off screen too: it ends the wait, so that a ctrl+r on the way
// back can read again. The footer of the view says it, not the footer of the view on screen.
func TestVolumeSizesFailureReachesTheOCIViewOffScreen(t *testing.T) {
	for name, err := range map[string]error{
		"slow":   fmt.Errorf("docker system df failed: %w", context.DeadlineExceeded),
		"failed": fmt.Errorf("docker system df failed: boom"),
	} {
		t.Run(name, func(t *testing.T) {
			a := routerAt(t, &bareView{}, 180, 40)
			seedOCIVolumes(t, a)

			a.Update(ociresources.VolumeSizesMsg{Err: err})

			if a.currentView != command.ViewDashboard {
				t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
			}
			if !strings.Contains(ociFooter(a), "Volume sizes") {
				t.Errorf("the OCI view did not hear the failure: footer = %q", ociFooter(a))
			}
		})
	}
}
