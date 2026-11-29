package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-49 (DEVDESK-860), the answer of the `tag` an Add tag started reaches the OCI view
// wherever the user is: a failure is said, a success reads the list again, and no modal
// opens behind the user's back (DEVDESK-953).

// seedOCITagged opens the OCI view on an image, goes through N, Add tag and a typed
// reference, and presses enter: the Cmd that would run `tag` is returned and never run
// (PATH is emptied as a second guard against reaching an engine).
func seedOCITagged(t *testing.T, a *App) tea.Cmd {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewOCIResources)
	var m tea.Model = a.views[command.ViewOCIResources]
	send := func(msg tea.Msg) tea.Cmd {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		return cmd
	}
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		ociresources.ImagesListMsg{Images: []docker.Image{{ID: "a1a1a1a1a1a1", Repository: "api", Tag: "v1"}}},
		testutil.Key(keymap.New),
		testutil.Key("right"), // Add tag
	} {
		send(msg)
	}
	// enter answers with the modal's pick, which the router would hand back to the view.
	for _, msg := range testutil.Msgs(send(testutil.Key("enter"))) {
		send(msg)
	}
	for _, msg := range testutil.Type("web:dev") {
		send(msg)
	}
	cmd := send(testutil.Key("enter"))
	a.setView(command.ViewOCIResources, m)
	if ociHoldsAConfirmation(a) {
		t.Fatal("setup: the prompt is still open after a valid reference")
	}
	return cmd
}

func TestImageTagAnswerReachesTheOCIViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	if cmd := seedOCITagged(t, a); cmd == nil {
		t.Fatal("setup: enter started no tag")
	}
	if a.currentView != command.ViewDashboard {
		t.Fatalf("setup: current view = %s, want the dashboard", a.currentView)
	}

	a.Update(ociresources.ImageTagCompleteMsg{Err: errors.New("exit status 1")})

	if got := ociFooter(a); !strings.Contains(got, "Failed to add the tag") {
		t.Errorf("footer = %q, want the failure said although the view is off screen", got)
	}
	if ociHoldsAConfirmation(a) {
		t.Error("a modal opened for a user who is in another view")
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
	}
}

// A success off screen asks for the list again, so the alias is there when the user comes
// back (Init reads it too).
func TestImageTagSuccessOffScreenReadsTheListAgain(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCITagged(t, a)

	_, cmd := a.Update(ociresources.ImageTagCompleteMsg{})

	if cmd == nil {
		t.Error("a tag that worked off screen asked for nothing: the list is not read again")
	}
	if ociHoldsAConfirmation(a) {
		t.Error("a modal opened for a user who is in another view")
	}
}
