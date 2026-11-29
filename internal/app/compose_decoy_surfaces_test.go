package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/containers"
)

// OC-50 (DEVDESK-865), criterion 2, the router's half (the view's half is
// internal/ui/containers/compose_decoy_actions_test.go): a .env holding SECRET=canary and
// Compose files that name it sit in the current directory while the router builds the
// containers and OCI views, shows a list, receives the answer of an action and opens `:jobs`;
// the value is on none of the surfaces only the router owns (the whole screen, the window
// title, the terminal progress bar, the jobs registry and its failure memory, the footer),
// nor under HOME, in the log or in the process environment. The static half is
// TestNoComposeFileIsRead in internal/engineguard.
//
// PATH is emptied: no engine is reachable, so a call a read of the decoy would cause cannot
// succeed, and the log (a surface) would show what it printed. The commands the router returns
// are never run (Init carries timers that block).
//
// Not covered: `:files`, which lists the current directory by design (the names `.env` and
// `compose.yaml` are on its screen when the user opens it there; the contents are not read
// before the user opens a file), and `:ws` and `:sec`, which work on the directories the
// configuration names, never on the current one.

func TestComposeDecoyReachesNoRouterSurface(t *testing.T) {
	a := ociRouter(t) // isolateHome inside; PATH emptied
	home, homeFiles := canary.Home(t)
	canary.AssertWired(t, home, homeFiles)
	logs := canary.CaptureLog(t, "DevDesk log")
	decoy := composeDecoyDir(t)
	canary.AssertPresent(t, decoy.Surface())

	var surfaces canary.Surfaces
	surfaces.Add(
		homeFiles, logs, canary.Environ("DevDesk process environment"),
		canary.Text("router screen", func() string { return ansi.Strip(a.Render()) }),
		canary.Text("window title", func() string { return a.View().WindowTitle }),
		canary.Text("terminal progress bar", func() string { return fmt.Sprintf("%+v", a.View().ProgressBar) }),
		canary.Text("jobs registry", func() string { return fmt.Sprintf("%+v %+v", a.jobs.Snapshot(), a.jobs.Failures()) }),
		canary.Text("router footer", func() string { return ansi.Strip(a.renderViewFooter()) }),
	)
	surfaces.AssertAbsent(t)

	id := strings.Repeat("ab", 32)
	_ = a.switchView(command.ViewContainers)
	a.Update(containers.ContainersListMsg{Containers: []docker.Container{{ID: id, Name: "web", Image: "nginx:1.27", State: "running"}}})
	a.resize(a.width, a.height)
	surfaces.AssertAbsent(t)

	// The answer of an action arrives; the screen the user is on does not matter.
	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})
	surfaces.AssertAbsent(t)

	openOCI(t, a)
	surfaces.AssertAbsent(t)

	_ = a.switchView(command.ViewJobs)
	a.resize(a.width, a.height)
	surfaces.AssertAbsent(t)

	decoy.AssertUntouched(t)
}
