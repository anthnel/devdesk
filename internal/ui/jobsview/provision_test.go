package jobsview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a1 (DEVDESK-880), step 7 (plan J10, OC-64 criterion 2 obtained for free): `:jobs` lists a
// cluster creation as a run of type `provision`. A creation WAITING for the cluster lane is stoppable
// (K cancels the queue, nothing is launched); since OC-64a1 one that has STARTED is too: the tool is
// killed by its context and what it made is deleted (stopRefusal is no longer reached for it).
//
// Needs: jobs.KindProvision (internal/jobs) and, in view.go, the Runs section of the help listing it.

func TestAQueuedProvisionCanBeStoppedFromJobs(t *testing.T) {
	m := withRuns(t, kindRun(7, jobs.KindProvision, jobs.ItemQueued))

	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is greyed on a creation that has not started: it waits for the lane and can be cancelled")
	}
	_, cmd := step(t, m, testutil.Key(keymap.Kill))
	msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd)
	if !ok || msg.ID != 7 {
		t.Errorf("K asked for %+v, want a CancelMsg of the run under the cursor", msg)
	}
}

// OC-64 (D1, D13): a creation that has started IS stoppable: K cancels it, and says what the stop
// does (the notice is checked in cancel_view_test.go). The key is lit, the router is asked.
func TestARunningProvisionCanBeStoppedFromJobs(t *testing.T) {
	m := withRuns(t, kindRun(7, jobs.KindProvision, jobs.ItemRunning))

	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is greyed on a creation that has started: it is cut by its context and compensated (OC-64)")
	}
	m, cmd := step(t, m, testutil.Key(keymap.Kill))
	msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd)
	if !ok || msg.ID != 7 {
		t.Errorf("K asked for %+v, want a CancelMsg of the run under the cursor", msg)
	}
	if !strings.HasPrefix(m.footer.Text(), "Cancelling — removing anything it made: ") {
		t.Errorf("the footer says %q, want the notice of the stop", m.footer.Text())
	}
}

// Inside the run, the one target of a creation stops its run: K there asks the router to stop the
// target, which the registry turns into the run's cancellation (D7).
func TestTheTargetOfAProvisionStopsItsRun(t *testing.T) {
	for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
		m := withRuns(t, kindRun(1, jobs.KindProvision, state))
		m, _ = step(t, m, testutil.Key("right"))
		if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Kill) {
			t.Errorf("K is greyed on a %s creation target", state)
			continue
		}
		_, cmd := step(t, m, testutil.Key(keymap.Kill))
		msg, ok := testutil.MsgOf[jobs.CancelItemMsg](cmd)
		if !ok || msg.ID != 1 || msg.Target != "targeta" {
			t.Errorf("K on a %s target asked for %+v, want the run and the target under the cursor", state, msg)
		}
	}
}

// The Type column spells the kind and the help lists it with the others.
func TestTheTypeColumnAndTheHelpNameProvision(t *testing.T) {
	m := withRuns(t, kindRun(1, jobs.KindProvision, jobs.ItemRunning))
	if !strings.Contains(ansi.Strip(m.Render()), "provision") {
		t.Errorf("the table does not show the type provision:\n%s", ansi.Strip(m.Render()))
	}

	var runs string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Runs" {
			runs = s.Body
		}
	}
	var typeLine string
	for _, line := range strings.Split(runs, "\n") {
		if strings.HasPrefix(line, "Type:") {
			typeLine = line
		}
	}
	if typeLine == "" {
		t.Fatalf("the Runs section has no Type line:\n%s", runs)
	}
	for _, kind := range jobs.Kinds() {
		if !strings.Contains(typeLine, string(kind)) {
			t.Errorf("the Type line of the help does not list %q: %s", kind, typeLine)
		}
	}
}
