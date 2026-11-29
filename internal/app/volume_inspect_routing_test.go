package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// OC-44 (DEVDESK-855), criterion 1, the router's half: `enter` on a volume of the Volumes tab
// opens `volume inspect` in the document viewer, the viewer remembers where it came from
// (:oci), and `esc` comes back to the Volumes tab (the table, the tab and the row as they
// were, the Images table is NOT what comes back).
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED.
func TestEnterOnAVolumeOpensTheViewerAndEscComesBackToTheVolumesTab(t *testing.T) {
	const doc = `[{"CreatedAt":"2026-11-28T10:00:00Z","Driver":"local","Labels":null,"Mountpoint":"/var/lib/docker/volumes/smb/_data","Name":"smb","Options":null,"Scope":"local"}]` + "\n"
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			engine.SetCurrent(engine.ShapeFor(name))
			t.Cleanup(func() { engine.SetCurrent(previous) })

			a := ociRouter(t) // PATH emptied; the Images tab lists nginx and redis
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"volume", "inspect", "smb"}, Reply: fakecli.Reply{Stdout: doc}},
			}, name)
			a.Update(ociresources.VolumesListMsg{Volumes: []docker.Volume{
				{Name: "pgdata", Driver: "local"}, {Name: "smb", Driver: "local"},
			}})
			a.Update(testutil.Key("tab"))
			a.Update(testutil.Key("tab"))
			if screen := ociScreen(a); !strings.Contains(screen, "smb") || strings.Contains(screen, "nginx") {
				t.Fatalf("setup: the router is not on the Volumes tab:\n%s", screen)
			}
			a.Update(testutil.Key("down")) // pgdata, then smb

			// enter: the request, then the viewer, which reads the document in its Init.
			_, cmd := a.Update(testutil.Key("enter"))
			var request *uiviewer.OpenRequestMsg
			for _, msg := range testutil.Msgs(cmd) {
				if r, ok := msg.(uiviewer.OpenRequestMsg); ok {
					request = &r
				}
			}
			if request == nil {
				t.Fatal("enter on a volume asked the router to open nothing")
			}
			_, open := a.Update(*request)
			if a.currentView != command.ViewViewer {
				t.Fatalf("currentView = %q, want the viewer", a.currentView)
			}
			held, ok := a.views[command.ViewViewer].(uiviewer.Model)
			if !ok || held.OriginView != command.ViewOCIResources {
				t.Fatalf("the viewer was installed as %T with origin %q, want the viewer that came from %q", a.views[command.ViewViewer], held.OriginView, command.ViewOCIResources)
			}
			for _, msg := range testutil.Msgs(open) {
				if loaded, ok := msg.(uiviewer.DocumentLoadedMsg); ok {
					a.Update(loaded)
				}
			}
			body := ansi.Strip(a.views[command.ViewViewer].Render())
			for _, want := range []string{"Driver", "local", "smb"} {
				if !strings.Contains(body, want) {
					t.Errorf("the viewer does not show %q:\n%s", want, body)
				}
			}
			if n := volumeInspects(fake); n != 1 {
				t.Errorf("the engine was asked %d `volume inspect`, want exactly 1", n)
			}

			// esc: back where it came from, on the Volumes tab.
			_, back := a.Update(testutil.Key("esc"))
			for _, msg := range testutil.Msgs(back) {
				if back, ok := msg.(uiviewer.BackToOriginMsg); ok {
					a.Update(back)
				}
			}
			if a.currentView != command.ViewOCIResources {
				t.Fatalf("after esc currentView = %q, want %q", a.currentView, command.ViewOCIResources)
			}
			if screen := ociScreen(a); !strings.Contains(screen, "smb") || strings.Contains(screen, "nginx") {
				t.Errorf("esc did not come back to the Volumes tab:\n%s", screen)
			}
		})
	}
}

func volumeInspects(f *fakecli.Fake) int {
	n := 0
	for _, inv := range f.Invocations() {
		if len(inv.Args) >= 2 && inv.Args[0] == "volume" && inv.Args[1] == "inspect" {
			n++
		}
	}
	return n
}
