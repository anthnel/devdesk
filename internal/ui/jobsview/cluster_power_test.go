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

// OC-70 (DEVDESK-888): `:jobs` lists the stop and the start of a local cluster as runs of type `stop` and
// `start` on the target `cluster:<name>`. One that WAITS for the cluster lane is stoppable (K cancels the
// queue, nothing goes out); one that has STARTED is not, and the key says so with the sentence of the kind:
// the engine call that went out is finished by the daemon whatever we cut (D7). Nothing to add to the keys of
// the view: this is what the machinery relies on, held here so that it cannot drift. What the view must
// provide is the help: the Type line names both kinds.

var powerKinds = []struct {
	kind    jobs.Kind
	word    string // what the Type column and the sentences spell
	running string // the verb while it runs
}{
	{jobs.KindStop, "stop", "Stopping "},
	{jobs.KindStart, "start", "Starting "},
}

// clusterPower is a run of the Clusters view that stops or starts the cluster name, in state.
func clusterPower(id jobs.JobID, kind jobs.Kind, name string, state jobs.ItemState) jobs.Run {
	target := "cluster:" + name
	r := jobs.NewRun(kind, command.ViewClusters, testContext, name, target).WithDisplay(target, "cluster '"+name+"'")
	r.Items[0].State = state
	r.ID = id
	r.StartedAt = startedAt
	return r
}

func TestAQueuedClusterStopOrStartCanBeStoppedFromJobs(t *testing.T) {
	for _, k := range powerKinds {
		t.Run(k.word, func(t *testing.T) {
			m := withRuns(t, clusterPower(7, k.kind, "dev", jobs.ItemQueued))

			if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
				t.Fatalf("K is greyed on a %s that has not started: it waits for the lane and can be cancelled", k.word)
			}
			_, cmd := step(t, m, testutil.Key(keymap.Kill))
			msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd)
			if !ok || msg.ID != 7 {
				t.Errorf("K asked for %+v, want a CancelMsg of the run under the cursor", msg)
			}
		})
	}
}

func TestARunningClusterStopOrStartCannotBeStoppedFromJobs(t *testing.T) {
	for _, k := range powerKinds {
		t.Run(k.word, func(t *testing.T) {
			m := withRuns(t, clusterPower(7, k.kind, "dev", jobs.ItemRunning))

			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
				t.Fatalf("K is offered on a %s that has started: nothing could be cut", k.word)
			}
			m, cmd := step(t, m, testutil.Key(keymap.Kill))
			if _, asked := testutil.MsgOf[jobs.CancelMsg](cmd); asked {
				t.Errorf("a started %s was asked to stop", k.word)
			}
			if got, want := m.footer.Text(), "A "+k.word+" cannot be stopped once it has started"; got != want {
				t.Errorf("the refusal says %q, want %q", got, want)
			}
		})
	}
}

// Inside the run, the one target is never stoppable on its own.
func TestTheTargetOfAClusterStopOrStartIsNeverStoppableOnItsOwn(t *testing.T) {
	for _, k := range powerKinds {
		for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
			m := withRuns(t, clusterPower(1, k.kind, "dev", state))
			m, _ = step(t, m, testutil.Key("right"))
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
				t.Errorf("K is offered on a %s %s target", state, k.word)
			}
		}
	}
}

// The sentence of the row names what runs or waits (`Stopping cluster 'dev'`, `Queued: start cluster 'dev'`),
// and the table spells the type.
func TestTheJobsViewNamesTheClusterStopAndStart(t *testing.T) {
	for _, k := range powerKinds {
		for _, tc := range []struct {
			state jobs.ItemState
			lead  string
		}{
			{jobs.ItemRunning, k.running},
			{jobs.ItemQueued, "Queued: " + k.word + " "},
		} {
			t.Run(k.word+" "+string(tc.state), func(t *testing.T) {
				m := withRuns(t, clusterPower(1, k.kind, "dev", tc.state))

				if detail := m.status().Detail; detail.Lead != tc.lead || detail.Target != "dev" {
					t.Errorf("the footer of the run says %q %q, want %q %q", detail.Lead, detail.Target, tc.lead, "dev")
				}
				if rendered := ansi.Strip(m.Render()); !strings.Contains(rendered, k.word) || !strings.Contains(rendered, "dev") {
					t.Errorf("the table does not show the type %q and the name:\n%s", k.word, rendered)
				}
				m, _ = step(t, m, testutil.Key("right"))
				if detail := m.status().Detail; detail.Lead != tc.lead || detail.Target != "cluster 'dev'" {
					t.Errorf("the footer of the target says %q %q, want %q %q", detail.Lead, detail.Target, tc.lead, "cluster 'dev'")
				}
			})
		}
	}
}

// The help lists the two types with the others, as `stop and start (a local cluster)`. The walk of every kind (TestTheTypeColumnAndTheHelpNameProvision) catches a kind that is missing;
// this one holds the sentence.
func TestTheHelpNamesTheStopAndStartTypes(t *testing.T) {
	m := withRuns(t, clusterPower(1, jobs.KindStop, "dev", jobs.ItemRunning))
	var typeLine string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title != "Runs" {
			continue
		}
		for _, line := range strings.Split(s.Body, "\n") {
			if strings.HasPrefix(line, "Type:") {
				typeLine = line
			}
		}
	}
	if typeLine == "" {
		t.Fatal("the Runs section of the help has no Type line")
	}
	for _, want := range []string{"stop and start (a local cluster)", "provision (a local cluster being created)"} {
		if !strings.Contains(typeLine, want) {
			t.Errorf("the Type line of the help lacks %q: %s", want, typeLine)
		}
	}
}
