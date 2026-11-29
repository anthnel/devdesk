package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/trust"
	"github.com/anthnel/devdesk/internal/ui/components"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-48 review: the end of a pull reaches the footer of the view the user is on when the OCI
// view is not (routePullComplete / Model.FooterNotice).

// listsEngine answers the lists a successful pull asks for afterwards (it refreshes the image list).
func listsEngine(t *testing.T) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(engine.Docker))
	tool := engine.Current().Binary
	fakecli.Install(t, fakecli.Scenario{
		{Tool: tool, Args: []string{"ps"}, Prefix: true},
		{Tool: tool, Args: []string{"inspect"}, Prefix: true},
		{Tool: tool, Args: []string{"image"}, Prefix: true},
		{Tool: tool, Args: []string{"system"}, Prefix: true},
	}, tool)
}

// ociOnDashboard is a router on the dashboard with a built OCI view.
func ociOnDashboard(t *testing.T) *App {
	t.Helper()
	a, _ := pullOnDashboard(t)
	a.createView(command.ViewOCIResources)
	return a
}

// complete delivers the end of a pull and returns what came out of it, footer posts included.
func complete(t *testing.T, a *App, msg ociresources.RegistryPullCompleteMsg) outcome {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	_, cmd := a.Update(msg)
	return settle(t, a, cmd)
}

func TestTheEndOfAPullIsToldWhereTheUserIsWhenTheOCIViewIsOffScreen(t *testing.T) {
	listsEngine(t)
	a := ociOnDashboard(t)

	out := complete(t, a, ociresources.RegistryPullCompleteMsg{ImageName: "nginx:1.27"})

	if len(out.posts) != 1 || out.posts[0].Level != components.LevelInfo || out.posts[0].Text != "Image pulled: nginx:1.27" {
		t.Errorf("posts = %+v, want one Info \"Image pulled: nginx:1.27\"", out.posts)
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("currentView = %q, the relay moved the user", a.currentView)
	}
}

// On screen the view's own footer is the message: a second one would be a duplicate.
func TestTheEndOfAPullIsNotRepeatedWhenTheOCIViewIsOnScreen(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration) // the footer timer starts when the Cmd is built (DEVDESK-958)
	listsEngine(t)
	a := ociOnDashboard(t)
	a.currentView = command.ViewOCIResources

	_, cmd := a.Update(ociresources.RegistryPullCompleteMsg{ImageName: "nginx:1.27"})
	oci, ok := a.views[command.ViewOCIResources].(ociresources.Model)
	if !ok {
		t.Fatal("no OCI view")
	}
	if _, _, text := oci.FooterNotice(); text != "Image pulled: nginx:1.27" {
		t.Errorf("the view's footer = %q", text)
	}
	if out := settle(t, a, cmd); len(out.posts) != 0 {
		t.Errorf("posts = %+v, want none: the view shows it itself", out.posts)
	}
}

// What the footer of the view held before is not told again: only the message this end wrote.
func TestAnOlderFooterMessageOfTheOCIViewIsNotRelayed(t *testing.T) {
	a := ociOnDashboard(t)
	// An older message: a request the view refused sits in its footer.
	a.routeToView(command.ViewOCIResources, ociresources.ImagePullRequestedMsg{Image: "--old"})
	oci := a.views[command.ViewOCIResources].(ociresources.Model)
	if _, _, text := oci.FooterNotice(); text == "" {
		t.Fatal("setup: the view holds no older message")
	}

	out := complete(t, a, ociresources.RegistryPullCompleteMsg{ImageName: "nginx:1.27", Err: errors.New("exit status 1")})

	if len(out.posts) != 1 || out.posts[0].Text != "Pull failed — check logs" {
		t.Errorf("posts = %+v, want only the end of this pull, not the older message", out.posts)
	}
}

// No OCI view, nothing to relay, and nothing built for it: the end of a pull builds no view.
func TestTheEndOfAPullBuildsNoViewAndTellsNothingWithoutOne(t *testing.T) {
	a, _ := pullOnDashboard(t)

	out := complete(t, a, ociresources.RegistryPullCompleteMsg{ImageName: "nginx:1.27", Err: errors.New("exit status 1")})

	if _, built := a.views[command.ViewOCIResources]; built {
		t.Error("the OCI view was built by the end of a pull")
	}
	if len(out.posts) != 0 {
		t.Errorf("posts = %+v, want none", out.posts)
	}
}

// A refusal by the signature check is told with the words of the browser's own pull, and so is
// every other end: the relay is the footer of the OCI view, not a second wording.
func TestTheRelayedEndSaysWhatTheViewSays(t *testing.T) {
	blocked := &imagepull.BlockedError{Result: trust.Result{
		Verdict: trust.Unsigned, Decision: trust.Block, Rule: trust.Rule{Origin: "trust.yaml:4"},
	}}
	for name, msg := range map[string]ociresources.RegistryPullCompleteMsg{
		"signature refused": {ImageName: "registry.example.com/api:v1", Err: blocked},
		"failed":            {ImageName: "nginx:1.27", Err: errors.New("exit status 1")},
		"warned":            {ImageName: "nginx:1.27", Check: trust.Result{Decision: trust.Warn, Verdict: trust.Unsigned}},
	} {
		t.Run(name, func(t *testing.T) {
			listsEngine(t)
			a := ociOnDashboard(t)
			alone := ociresources.New(a.config)
			updated, _ := alone.Update(msg)
			_, level, text := updated.(ociresources.Model).FooterNotice()
			if text == "" {
				t.Fatal("setup: the view says nothing")
			}

			out := complete(t, a, msg)

			if len(out.posts) != 1 || out.posts[0].Level != level || out.posts[0].Text != text {
				t.Errorf("posts = %+v, want the view's own %v %q", out.posts, level, text)
			}
		})
	}
}

// A name with a terminal sequence in it is drawn through Printable, in the view and in the relay.
func TestTheRelayedEndNeverCarriesAControlCharacter(t *testing.T) {
	listsEngine(t)
	a := ociOnDashboard(t)

	out := complete(t, a, ociresources.RegistryPullCompleteMsg{ImageName: "nginx\x1b[2J\u202e:1"})

	if len(out.posts) != 1 || !plain(out.posts[0].Text) || strings.Contains(out.posts[0].Text, "\x1b") {
		t.Errorf("posts = %+v, want one plain line", out.posts)
	}
}
