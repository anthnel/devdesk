package jobs

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
)

// OC-70 (DEVDESK-888): stopping and starting a local cluster are runs of their own kinds, `stop` and `start`,
// declared after `provision`. `:jobs` lists them ("stop", "start"), shows them queued while another cluster
// operation holds the lane, and `K` there stops them only while they wait: once the engine call has gone out
// the daemon finishes it whatever we cut, and a start's wait for the API server only reads, so there is nothing
// to cut and nothing to compensate.
//
// The irreversible part: the values "stop" and "start" are read by the MCP server (field kind of jobs_list).

func TestTheStopAndStartKindsAreDeclaredLikeEveryOther(t *testing.T) {
	kinds := Kinds()
	for _, tc := range []struct {
		kind  Kind
		value string
		verb  string
	}{
		{KindStop, "stop", "Stopping"},
		{KindStart, "start", "Starting"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			if !slices.Contains(kinds, tc.kind) {
				t.Fatalf("Kinds() = %v does not hold %q: a kind outside it has no verb and no icon in `:jobs`", kinds, tc.kind)
			}
			if string(tc.kind) != tc.value {
				t.Errorf("the kind is %q, want %q (the MCP field kind and the footer sentences are built from it)", tc.kind, tc.value)
			}
			if got := tc.kind.Verb(); got != tc.verb {
				t.Errorf("Verb() = %q, want %q (the default, Working, is a kind added without answering)", got, tc.verb)
			}
			if tc.kind.Cancellable() {
				t.Errorf("%q.Cancellable() = true: an engine call that went out is finished by the daemon whatever we cut", tc.kind)
			}
			if tc.kind.Compensates() {
				t.Errorf("%q.Compensates() = true: only a creation is followed by a compensating delete (OC-64)", tc.kind)
			}
			if !tc.kind.Remembered() {
				t.Errorf("a failed %s is not remembered: its row would not say it failed", tc.kind)
			}
		})
	}
	// Appended after provision, in this order: the order of Kinds() is the order a footer lists the runs.
	if i := slices.Index(kinds, KindStop); i < 0 || i+1 >= len(kinds) || kinds[i+1] != KindStart || kinds[i-1] != KindProvision {
		t.Errorf("Kinds() = %v, want ... provision, stop, start", kinds)
	}
}

// The D7 comment of Cancellable is the table the review reads: both kinds are in it, with their reason, and
// both say no.
func TestTheCancellationTableDocumentsStopAndStart(t *testing.T) {
	src := readSource(t, "jobs.go")
	for _, word := range []string{"stop", "start"} {
		found := false
		for _, l := range strings.Split(src, "\n") {
			fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "//"))
			if len(fields) >= 3 && fields[0] == word {
				found = true
				if fields[1] != "no" {
					t.Errorf("the D7 line of %s says %q, want no", word, fields[1])
				}
			}
		}
		if !found {
			t.Errorf("the D7 table of Kind.Cancellable (jobs.go) has no line for %s: `%s  no  <why>`", word, word)
		}
	}
}

// What `K` of `:jobs` finds: a stop or a start that waits for the lane is stoppable (the queue stops, nothing
// goes out), one that has started is not, at the run level and at the item level, and a settled one never is.
func TestAStopOrStartIsStoppableOnlyWhileItWaits(t *testing.T) {
	for _, kind := range []Kind{KindStop, KindStart} {
		t.Run(string(kind), func(t *testing.T) {
			run := NewRun(kind, command.ViewClusters, "ctx", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")
			if !run.Stoppable() {
				t.Error("a queued run is not Stoppable: a stop waiting for the lane could not be cancelled")
			}

			r := at(noon)
			id := r.Start(run)
			r.Advance(id, "cluster:dev", ItemRunning, "")
			started := r.Snapshot()[0]
			if started.Stoppable() || started.ItemStoppable(started.Items[0]) {
				t.Errorf("a started %s is stoppable: it cannot be cut (D7)", kind)
			}

			r.Advance(id, "cluster:dev", ItemDone, "")
			done := r.Snapshot()[0]
			if done.Stoppable() || done.ItemStoppable(done.Items[0]) {
				t.Error("a settled run is Stoppable")
			}
		})
	}
}

// Cancelling a queued one skips it with the cancelled detail and cuts the context of the queue, so the Cmd that
// waits for the lane returns without taking it; the run reads cancelled and has no leftover (no compensation).
func TestCancellingAQueuedStopOrStartSkipsItWithNoLeftover(t *testing.T) {
	for _, kind := range []Kind{KindStop, KindStart} {
		t.Run(string(kind), func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(kind, command.ViewClusters, "ctx", "dev", "cluster:dev"))
			cut := 0
			r.AttachRun(id, func() { cut++ })

			if !r.Cancel(id) {
				t.Fatal("Cancel refused a queued run")
			}
			run := r.Snapshot()[0]
			if cut != 1 {
				t.Errorf("the queue context was cancelled %d times, want once", cut)
			}
			if got := run.Items[0]; got.State != ItemSkipped || got.Detail != CancelledDetail {
				t.Errorf("item = %q %q, want skipped %q", got.State, got.Detail, CancelledDetail)
			}
			if run.State() != RunCancelled || run.Leftover() {
				t.Errorf("State = %q, Leftover = %v, want cancelled with nothing left behind", run.State(), run.Leftover())
			}
		})
	}
}

// A started one reports its own outcome, and a failure is kept in the failure memory with the kind: the line
// of the row says `last stop failed`.
func TestAFailedStopOrStartIsRemembered(t *testing.T) {
	for _, kind := range []Kind{KindStop, KindStart} {
		t.Run(string(kind), func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(kind, command.ViewClusters, "ctx", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'"))
			r.Advance(id, "cluster:dev", ItemRunning, "")
			r.Advance(id, "cluster:dev", ItemFailed, "The API server did not answer in time")

			got := r.Failures()
			if len(got) != 1 || got[0].Kind != kind || got[0].Target != "cluster:dev" || got[0].Detail != "The API server did not answer in time" {
				t.Fatalf("Failures() = %+v, want the %s of cluster:dev with its sentence", got, kind)
			}
		})
	}
}

// The refusal of a cancellation once a run has started is a property of the kind, answered for every kind: it is
// the cluster stop and start and the git write (GG-11). A clone or a deletion in flight is waited out and stays cancellable as a
// queue (D7); a kind added without answering is a hole this walk makes visible.
func TestOnlyAStopAndAStartRefuseACancellationOnceStarted(t *testing.T) {
	want := map[Kind]bool{
		KindScan: false, KindSync: false, KindClone: false, KindPull: false, KindCreate: false, KindDelete: false,
		KindIndex: false, KindLifecycle: false, KindProvision: false, KindStop: true, KindStart: true,
		KindGitWrite: true,
	}
	kinds := Kinds()
	if len(kinds) != len(want) {
		t.Fatalf("Kinds() returns %d kinds, the table holds %d: a kind was added without answering RefusesCancelOnceStarted", len(kinds), len(want))
	}
	for _, k := range kinds {
		expected, ok := want[k]
		if !ok {
			t.Errorf("kind %q is not in the table", k)
			continue
		}
		if got := k.RefusesCancelOnceStarted(); got != expected {
			t.Errorf("%q.RefusesCancelOnceStarted() = %v, want %v", k, got, expected)
		}
	}
}
