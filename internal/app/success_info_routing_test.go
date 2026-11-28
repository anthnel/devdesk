package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/containers"
)

// OC-34 (DEVDESK-832, WCAG 4.1.3): the line an action ends with (`Stopped 'web'`, `Killed 'web'`)
// is set by the containers view when the answer reaches it, and the router delivers that answer
// wherever the user is: off screen the view holds the line, and its footer shows it on the way
// back. `Stop and delete` (`Deleted 'web'`) is delete_routing_test.go's.
//
// What the code does today (and what these tests fail on): a successful answer clears the
// footer, so nothing is there when the user comes back.

// The user left the containers view while the engine worked: the answer sets the success line
// on the view that owns it, and the screen on display is left alone.
func TestASuccessLineIsSetOffScreen(t *testing.T) {
	cases := []struct {
		name string
		seed func(*testing.T, *App, string)
		msg  func(id string) containers.ContainerActionMsg
		want string
	}{
		{"stop from K", seedKStop, func(id string) containers.ContainerActionMsg {
			return containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"}
		}, "Stopped 'web'"},
		{"kill from K", seedKKill, func(id string) containers.ContainerActionMsg {
			return containers.ContainerActionMsg{Action: "kill", ID: id, Name: "web"}
		}, "Killed 'web'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bare := &bareView{}
			a := routerAt(t, bare, 180, 40)
			id := strings.Repeat("ab", 32)
			c.seed(t, a, id)

			a.Update(c.msg(id))

			if got := containersFooter(a); !footerSays(got, c.want) {
				t.Errorf("footer = %q, want the line %q the answer ended with", got, c.want)
			}
			for _, msg := range bare.received {
				if _, ok := msg.(containers.ContainerActionMsg); ok {
					t.Errorf("the screen on display received %T, an answer that is not its own", msg)
				}
			}
			if a.currentView != command.ViewDashboard {
				t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
			}
		})
	}
}

// On screen the same line is set, through the active view.
func TestASuccessLineIsSetOnScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("ef", 32)
	seedKStop(t, a, id)
	a.currentView = command.ViewContainers

	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})

	if got := containersFooter(a); !footerSays(got, "Stopped 'web'") {
		t.Errorf("footer = %q, want `Stopped 'web'`", got)
	}
}

// A failure off screen says only its error: no success line next to it, and none of the
// engine's words.
func TestAFailureOffScreenSaysNoSuccessLine(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("cd", 32)
	seedKStop(t, a, id)

	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web", Err: errors.New("engine said no")})

	got := containersFooter(a)
	if !footerSays(got, "Action failed — check logs") || strings.Contains(got, "Stopped") || strings.Contains(got, "engine said no") {
		t.Errorf("footer = %q, want `Action failed — check logs` and no success line", got)
	}
}
