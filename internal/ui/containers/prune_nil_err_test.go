package containers

import (
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// A refused result with no error (a report built by something other than the removal
// functions) must not panic the view: the bilan still says the item was not removed.
func TestPruneBilanOfARefusalWithoutAnErrorDoesNotPanic(t *testing.T) {
	report := docker.RemovalReport{
		{Target: idAPI, Status: docker.RemovalRefused, Reason: docker.ReasonOther},
		{Target: idZombie, Status: docker.RemovalRefused, Reason: docker.ReasonRunning},
	}
	m := feed(t, newTestModel(t), ContainerPruneMsg{Report: report})
	footerIsExactly(t, m, sharedcomponents.LevelError, "2 containers could not be removed (running, see logs)")
}
