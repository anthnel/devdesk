package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/clusters"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a review, finding 1, through the real router: the name of a cluster stays locked when the router
// ABANDONS the work (the view-level tests are internal/ui/clusters/abandoned_name_test.go).
//
// The window is real and short: the lane is granted (the Started message is on its way), a `K` on `:jobs`
// cancels the queued item, then the router handles the Started message, finds that the run no longer moves,
// and abandons it: the lane goes back, nothing reaches the backend, and no outcome message exists, so the
// view that started the operation never frees its name. These tests open the window by hand: the messages
// the Cmds produce are held in the program's channel and delivered one by one, and the one that matters is
// kept back until the cancellation has been routed.
//
// Only the creation can be driven from here: its form is the one way into the chain that exists today. The
// deletion has no gesture before OC-65b (`D` is greyed), and its confirmedDeletion cannot be built outside
// internal/ui/clusters, so a router test of the same window for a deletion has to wait for that gesture
// (the deletion half of the window is held, view side, by abandoned_name_test.go).

// until delivers the messages the Cmds produce, one at a time, up to the first one that satisfies stop, which
// it returns without delivering. It is p.settle with a place to stop.
func (p *program) until(stop func(tea.Msg) bool) tea.Msg {
	p.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-p.msgs:
			if stop(msg) {
				return msg
			}
			if _, ok := msg.(components.ClearFooterMsg); ok {
				continue
			}
			if strings.Contains(fmt.Sprintf("%T", msg), "link") { // a cursor blink: the chain would never end
				continue
			}
			_, cmd := p.a.Update(msg)
			p.run(cmd)
		case <-deadline:
			p.t.Fatal("the message the test waited for never came")
			return nil
		}
	}
}

func isCreateStarted(msg tea.Msg) bool {
	_, ok := msg.(clusters.ClusterCreateStartedMsg)
	return ok
}

// A creation cancelled from `:jobs` after the lane was granted, and abandoned by the router, frees its name:
// the form proposes it again and a creation on it goes through, which also proves the lane went back.
func TestAnAbandonedCreationFreesItsNameInTheRealRouter(t *testing.T) {
	b := newCreationBench(t)
	b.openForm()
	b.p.key("down") // the focus is on the Create button

	// enter confirms; hold the Started message before the router has it
	b.p.run(feedKey(t, b.a, testutil.Key("enter")))
	started := b.p.until(isCreateStarted)

	runs := b.provisions()
	if len(runs) != 1 || provisionState(t, runs, "cluster:dev-2") != jobs.ItemQueued {
		t.Fatalf("setup: provisions = %+v, want one queued run of dev-2 (the registry admitted it, the lane is granted)", runs)
	}

	// `K` on `:jobs`
	_, cmd := b.a.Update(jobs.CancelMsg{ID: runs[0].ID})
	b.p.run(cmd)
	// the router gets the Started message late
	_, cmd = b.a.Update(started)
	b.p.run(cmd)
	b.p.settle()

	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemSkipped {
		t.Fatalf("the provision is %q, want skipped: a late Started message does not resurrect a cancelled run", got)
	}
	if got := b.fake.CreateCalls(); got != 0 {
		t.Fatalf("Create was called %d times for a run cancelled before it started", got)
	}

	// The same name again.
	b.let()
	b.p.key("N")
	frame := clustersFrame(b.a)
	if !strings.Contains(frame, "dev-2") || strings.Contains(frame, "dev-3") {
		t.Errorf("the form does not propose dev-2 again (dev and ci are listed, the only run on dev-2 was abandoned); its name line: %q",
			lineWith(frame, "Name"))
	}
	b.p.key("down")
	b.p.key("enter")
	b.p.settle()

	reqs := b.fake.Requests()
	if len(reqs) != 1 || reqs[0].Name.String() != "dev-2" {
		t.Fatalf("requests = %+v, want one creation of dev-2: the name stayed held after the abandon, or the lane did not come back", reqs)
	}
	var last jobs.ItemState
	for _, r := range b.provisions() {
		for _, it := range r.Items {
			if it.Target == "cluster:dev-2" {
				last = it.State
			}
		}
	}
	if last != jobs.ItemDone {
		t.Errorf("the second run on dev-2 is %q, want done", last)
	}
}
