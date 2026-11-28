package containers

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823): the list comes from `ps` without `--no-trunc`, so the ID `D` freezes
// in production is the SHORT one, 12 hex. `Stop and delete` runs `stop <id12>` then
// `rm <id12>`, on that ID and no other (the limit it shares with OC-22's frozen lists is
// DEVDESK-949).
func TestStopAndDeleteRunsOnTheShortIDOfTheList(t *testing.T) {
	const short = "3f9a1c0b7d2e"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, stopOK(short), fakecli.Exchange{Args: []string{"rm", short}})
		m := feed(t, loadedModel(t), ContainersListMsg{Containers: []docker.Container{
			{ID: short, Name: "web", Image: "nginx", State: "running"},
		}})
		m = selectNamed(t, m, "web")

		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.choiceModal == nil {
			t.Fatal("D on a running container opened no choice modal")
		}
		m, cmd := step(t, m, sharedcomponents.ChoiceModalPickedMsg{Index: 0, Label: choiceStopAndDelete})
		m = settle(t, m, cmd)

		calls := destructiveCalls(fake)
		if len(calls) != 2 || !slices.Equal(calls[0], []string{"stop", short}) || !slices.Equal(calls[1], []string{"rm", short}) {
			t.Errorf("destructive calls = %q, want exactly [stop %s] then [rm %s]", calls, short, short)
		}
		// OC-34 (DEVDESK-832): one container deleted is `Deleted '<name>'`.
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 'web'")
	})
}
