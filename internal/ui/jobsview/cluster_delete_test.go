package jobsview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a (DEVDESK-883), step A5 (criterion 3 and 5): `:jobs` lists a cluster deletion as a run of type
// `delete` on the target `cluster:<name>`. A deletion WAITING for the cluster lane is stoppable (K
// cancels the queue, nothing is launched); one that has STARTED is not, and the key says so with the
// sentence of the kind: half deleted is worse than deleted (D7). Nothing to add to the view: this is what
// the machinery of OC-65a relies on, held here so that it cannot drift.

// clusterDeletion is a run of the Clusters view that deletes the cluster name, in state.
func clusterDeletion(id jobs.JobID, name string, state jobs.ItemState) jobs.Run {
	target := "cluster:" + name
	r := jobs.NewRun(jobs.KindDelete, command.ViewClusters, testContext, name, target).WithDisplay(target, "cluster '"+name+"'")
	r.Items[0].State = state
	r.ID = id
	r.StartedAt = startedAt
	return r
}

func TestAQueuedClusterDeletionCanBeStoppedFromJobs(t *testing.T) {
	m := withRuns(t, clusterDeletion(7, "dev", jobs.ItemQueued))

	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is greyed on a deletion that has not started: it waits for the lane and can be cancelled")
	}
	_, cmd := step(t, m, testutil.Key(keymap.Kill))
	msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd)
	if !ok || msg.ID != 7 {
		t.Errorf("K asked for %+v, want a CancelMsg of the run under the cursor", msg)
	}
}

func TestARunningClusterDeletionCannotBeStoppedFromJobs(t *testing.T) {
	m := withRuns(t, clusterDeletion(7, "dev", jobs.ItemRunning))

	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is offered on a deletion that has started: the cluster would be left half deleted")
	}
	m, cmd := step(t, m, testutil.Key(keymap.Kill))
	if _, asked := testutil.MsgOf[jobs.CancelMsg](cmd); asked {
		t.Error("a started deletion was asked to stop")
	}
	const want = "A delete cannot be stopped once it has started"
	if got := m.footer.Text(); got != want {
		t.Errorf("the refusal says %q, want %q", got, want)
	}
}

// Inside the run, the one target of a deletion is never stoppable on its own.
func TestTheTargetOfAClusterDeletionIsNeverStoppableOnItsOwn(t *testing.T) {
	for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
		m := withRuns(t, clusterDeletion(1, "dev", state))
		m, _ = step(t, m, testutil.Key("right"))
		if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
			t.Errorf("K is offered on a %s deletion target", state)
		}
	}
}

// The sentence of the row: at the level of the runs the label (`dev`), inside the run the display of the
// target (`cluster 'dev'`), so `Deleting cluster 'dev'` while it runs and `Queued: delete cluster 'dev'` while
// it waits (criterion 3); the table spells the type `delete`.
func TestTheJobsViewNamesTheClusterDeletion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state jobs.ItemState
		lead  string
	}{
		{"running", jobs.ItemRunning, "Deleting "},
		{"queued", jobs.ItemQueued, "Queued: delete "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := withRuns(t, clusterDeletion(1, "dev", tc.state))

			if detail := m.status().Detail; detail.Lead != tc.lead || detail.Target != "dev" {
				t.Errorf("the footer of the run says %q %q, want %q %q", detail.Lead, detail.Target, tc.lead, "dev")
			}
			rendered := ansi.Strip(m.Render())
			for _, want := range []string{"delete", "dev"} {
				if !strings.Contains(rendered, want) {
					t.Errorf("the table does not show %q:\n%s", want, rendered)
				}
			}

			m, _ = step(t, m, testutil.Key("right"))
			if detail := m.status().Detail; detail.Lead != tc.lead || detail.Target != "cluster 'dev'" {
				t.Errorf("the footer of the target says %q %q, want %q %q", detail.Lead, detail.Target, tc.lead, "cluster 'dev'")
			}
		})
	}
}
