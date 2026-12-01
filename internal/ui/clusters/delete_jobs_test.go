package clusters

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-65a (DEVDESK-883), step A4: what the view says about a deletion, in the footer and in the activity
// column, and what it reads again. The view keeps the copy of the registry a jobs.ChangedMsg carries and
// derives everything from it, with no timer, as it does for a creation (create_jobs_test.go). What changes:
// the view reads two kinds (provision and delete) restricted to the targets `cluster:<name>`, because
// `:ws`, the file browser and the forge explorer delete too, and their targets are absolute paths and
// forge paths. `operationLine` is the old `creationLine`, generalized.

const (
	deletingHint   = " · runs in the background, see :jobs"
	waitingHint    = " · see :jobs"
	deleteDetail   = cluster.MsgDeleteTimeout
	deleteFailText = "Failed to delete cluster 'dev' — "
)

var dev = mustExisting("dev")

func deleteFailure(seq uint64, name, contextName string) jobs.Failure {
	n := mustExisting(name)
	return jobs.Failure{
		FailureKey: jobs.FailureKey{Kind: jobs.KindDelete, Target: n.JobTarget(), Context: contextName},
		Display:    n.JobDisplay(), Detail: deleteDetail, Seq: seq,
	}
}

// ── The activity column and the line of the row ──────────────────────────────

func TestARowShowsTheDeletionOfItsCluster(t *testing.T) {
	rows := []ClusterRow{rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), rowOf(clusterOf("ci", 3, 0), cluster.OriginDevDesk)}

	t.Run("running", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Running) {
			t.Errorf("the dev row does not show the running dot: %q", line)
		}
		if line := lineOf(m, "ci"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Queued) {
			t.Errorf("the ci row shows the activity of dev: %q", line)
		}
	})
	t.Run("queued", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.deletion(ctxName, "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Queued) {
			t.Errorf("the dev row does not show the queued mark: %q", line)
		}
	})
	t.Run("another context", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.startDeleted(reg.deletion("other", "dev"), "dev")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); hasGlyph(line, indicator.Running) {
			t.Errorf("a deletion of another context lights this one's row: %q", line)
		}
	})
	t.Run("a deletion of a directory named like the cluster", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		reg.Start(jobs.NewImmediateRun(jobs.KindDelete, command.ViewWorkspaces, ctxName, "dev", "/home/u/dev"))
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		for _, name := range []string{"dev", "ci"} {
			if line := lineOf(m, name); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Queued) {
				t.Errorf("the deletion of /home/u/dev lights the row %s: %q", name, line)
			}
		}
	})
	t.Run("failed, and the footer of the row says so", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.deletion(ctxName, "dev")
		reg.startDeleted(id, "dev")
		reg.finishDeleted(id, "dev", jobs.ItemFailed, deleteDetail)
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		m = selectName(t, m, "dev")
		if line := lineOf(m, "dev"); !hasGlyph(line, indicator.Failed) {
			t.Errorf("the dev row does not show the failure: %q", line)
		}
		if got, want := footerLine(m), ": last delete failed — "+deleteDetail; !strings.Contains(got, want) {
			t.Errorf("footer = %q, want it to say %q", got, want)
		}
	})
	t.Run("done, the row is at rest again", func(t *testing.T) {
		reg := newRegistryAt(startAt)
		id := reg.deletion(ctxName, "dev")
		reg.startDeleted(id, "dev")
		reg.finishDeleted(id, "dev", jobs.ItemDone, "")
		m := feed(t, loaded(t, rows...), reg.changed(ctxName))
		if line := lineOf(m, "dev"); hasGlyph(line, indicator.Running) || hasGlyph(line, indicator.Failed) {
			t.Errorf("a finished deletion still marks the row: %q", line)
		}
	})
}

// A creation and a deletion of the same cluster never overlap (a deletion of a cluster being created is
// refused), but a creation that failed and a deletion that ran are both memories of the row: the row says
// the newest, and the sentence says which kind it was.
func TestTheSentenceOfARowNamesTheDeletionThatRunsOrWaits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queued bool
		lead   string
	}{
		{"running", false, "Deleting "},
		{"queued", true, "Queued: delete "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			id := reg.deletion(ctxName, "dev")
			if !tc.queued {
				reg.startDeleted(id, "dev")
			}
			m := feed(t, loaded(t, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk)), reg.changed(ctxName))
			row, ok := m.table.Selected()
			if !ok {
				t.Fatal("no row selected")
			}

			detail := components.DescribeRow(m.rowQuery(row)).Detail

			if detail.Lead != tc.lead || detail.Target != "cluster 'dev'" {
				t.Errorf("the row says %q %q, want %q 'cluster 'dev''", detail.Lead, detail.Target, tc.lead)
			}
		})
	}
}

// ── What is being created or deleted, in the footer ──────────────────────────

func TestTheFooterSaysWhatIsBeingDeletedOrCreated(t *testing.T) {
	type op struct {
		kind  jobs.Kind
		name  string
		since time.Duration // how long ago it started, -1 = still queued
		ctx   string
	}
	for _, tc := range []struct {
		name  string
		ops   []op
		now   time.Duration
		want  string
		shown bool
	}{
		{"running", []op{{jobs.KindDelete, "dev", 0, ctxName}}, 72 * time.Second, "Deleting cluster 'dev' — 1m12s" + deletingHint, true},
		{"just started", []op{{jobs.KindDelete, "dev", 0, ctxName}}, 0, "Deleting cluster 'dev' — 0s" + deletingHint, true},
		{"a clock that went back", []op{{jobs.KindDelete, "dev", 0, ctxName}}, -time.Minute, "Deleting cluster 'dev' — 0s" + deletingHint, true},
		{"queued alone", []op{{jobs.KindDelete, "dev", -1, ctxName}}, time.Minute, "Waiting to delete cluster 'dev' — another cluster operation runs first" + waitingHint, true},
		{"a creation runs, a deletion waits", []op{{jobs.KindProvision, "dev", 0, ctxName}, {jobs.KindDelete, "prod", -1, ctxName}}, 72 * time.Second,
			"Creating cluster 'dev' — 1m12s · 1 more waiting" + waitingHint, true},
		{"a deletion runs, a creation waits", []op{{jobs.KindProvision, "dev", -1, ctxName}, {jobs.KindDelete, "prod", 0, ctxName}}, 72 * time.Second,
			"Deleting cluster 'prod' — 1m12s · 1 more waiting" + waitingHint, true},
		{"a deletion runs, two operations wait", []op{{jobs.KindDelete, "prod", 0, ctxName}, {jobs.KindProvision, "dev", -1, ctxName}, {jobs.KindDelete, "ci", -1, ctxName}}, 5 * time.Second,
			"Deleting cluster 'prod' — 5s · 2 more waiting" + waitingHint, true},
		{"a deletion and a creation wait, none runs", []op{{jobs.KindDelete, "dev", -1, ctxName}, {jobs.KindProvision, "prod", -1, ctxName}}, 0,
			"Waiting to delete cluster 'dev' — another cluster operation runs first · 1 more waiting" + waitingHint, true},
		{"a deletion of another context is not shown", []op{{jobs.KindDelete, "dev", 0, "other"}}, time.Minute, "", false},
		{"only the operations of this context are counted", []op{{jobs.KindDelete, "dev", 0, ctxName}, {jobs.KindDelete, "ci", -1, "other"}}, 72 * time.Second,
			"Deleting cluster 'dev' — 1m12s" + deletingHint, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistryAt(startAt)
			for _, o := range tc.ops {
				var id jobs.JobID
				if o.kind == jobs.KindDelete {
					id = reg.deletion(o.ctx, o.name)
				} else {
					id = reg.provision(o.ctx, o.name)
				}
				if o.since >= 0 {
					reg.clock = startAt.Add(o.since)
					reg.Advance(id, mustExisting(o.name).JobTarget(), jobs.ItemRunning, "")
				}
			}
			useNow(t, startAt.Add(tc.now))
			m := feed(t, loaded(t), reg.changed(ctxName))

			line, ok := m.operationLine()
			if ok != tc.shown {
				t.Fatalf("operationLine shown = %v, want %v (%q)", ok, tc.shown, line.Text)
			}
			if !tc.shown {
				if strings.Contains(m.status().Text, "cluster '") {
					t.Errorf("status = %q: an operation of another context is shown", m.status().Text)
				}
				return
			}
			if line.Text != tc.want || !line.Activity || line.Level != components.LevelInfo {
				t.Errorf("operationLine = %+v, want %q with the activity dot at level Info", line, tc.want)
			}
			if st := m.status(); st.Text != tc.want || !st.Activity {
				t.Errorf("status() = %+v, want the operation line", st)
			}
			if !m.WantsBlink() {
				t.Error("WantsBlink() = false while the footer shows the activity dot: it would stay fixed")
			}
		})
	}
}

// The deletion of a directory or an image does not say anything in the Clusters footer: the line is about
// the targets `cluster:<name>`, whatever the kind.
func TestAForeignDeletionIsNotInTheClustersFooter(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.Start(jobs.NewImmediateRun(jobs.KindDelete, command.ViewWorkspaces, ctxName, "dev", "/home/u/dev"))
	reg.Start(jobs.NewImmediateRun(jobs.KindDelete, command.ViewGitExplorer, ctxName, "group/dev", "group/dev"))
	m := feed(t, loaded(t), reg.changed(ctxName))

	if line, ok := m.operationLine(); ok {
		t.Errorf("operationLine = %q for deletions that are not clusters", line.Text)
	}
	if m.WantsBlink() {
		t.Error("WantsBlink() = true for deletions of another view: the dot would blink for nothing")
	}
}

func TestTheDeletionNameInTheFooterIsPrintableAndCut(t *testing.T) {
	long := strings.Repeat("n", 49)
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Runs: []jobs.Run{
		{ID: 1, Kind: jobs.KindDelete, Context: ctxName, Label: "x", Items: []jobs.Item{
			{Target: "cluster:de\x07v", Display: "cluster 'de\x07v'", State: jobs.ItemRunning, RunningSince: startAt}}},
	}})
	useNow(t, startAt.Add(time.Second))
	line, ok := m.operationLine()
	if !ok || line.Text != "Deleting cluster 'de?v' — 1s"+deletingHint {
		t.Errorf("operationLine = %q (%v), want the control character drawn as ?", line.Text, ok)
	}

	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, long), long)
	line, _ = feed(t, loaded(t), reg.changed(ctxName)).operationLine()
	want := "Deleting cluster '" + theme.TruncateWidth(long, maxNameCells) + "' — 1s" + deletingHint
	if line.Text != want || strings.Contains(line.Text, long) {
		t.Errorf("operationLine = %q, want %q (the name is cut at %d cells)", line.Text, want, maxNameCells)
	}
}

// The line is derived at each render: the duration moves with the frame the router sends, and the view arms
// no timer of its own.
func TestTheDeletionLineMovesWithTheFrameAndHasNoTimer(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
	m := feed(t, loaded(t), reg.changed(ctxName))

	useNow(t, startAt.Add(70*time.Second))
	if got := footerLine(m); !strings.Contains(got, "Deleting cluster 'dev' — 1m10s") {
		t.Fatalf("footer = %q, want 1m10s", got)
	}
	useNow(t, startAt.Add(72*time.Second))
	m, cmd := step(t, m, jobs.FrameMsg{Blink: false})
	if got := footerLine(m); !strings.Contains(got, "Deleting cluster 'dev' — 1m12s") {
		t.Errorf("footer = %q after a frame and no key, want 1m12s", got)
	}
	if cmd != nil {
		t.Error("the frame returned a Cmd: the view arms no timer of its own, the router owns the chain")
	}
}

// The order of the status line: the failure nobody read, then what runs or waits, then the selected row.
func TestTheDeletionLineComesBeforeTheSelectedRow(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "ci"), "ci")
	useNow(t, startAt.Add(time.Second))
	m := selectName(t, loaded(t, threeClusters()...), "dev")
	m = feed(t, m, reg.changed(ctxName))

	if st := m.status(); st.Text != "Deleting cluster 'ci' — 1s"+deletingHint || st.Detail.Lead != "" {
		t.Errorf("status() = %+v, want the deletion line and nothing of the selected row", st)
	}
	reg.finishDeleted(1, "ci", jobs.ItemDone, "")
	m = feed(t, m, reg.changed(ctxName))
	if st := m.status(); st.Text != "" || st.Detail.Lead != "dev — 3 of 3 nodes running" {
		t.Errorf("status() = %+v after the deletion ended, want the row's line back", st)
	}
}

// ── The bilan ────────────────────────────────────────────────────────────────

// settled is a model that knows the registry (so its context is the router's) and has the deletion of dev
// in flight: what the view is when the outcome arrives.
func settled(t *testing.T, fake cluster.Backend, rows ...ClusterRow) Model {
	t.Helper()
	m := loadedWith(t, newModel(t), prereqOK(), rows...)
	m, _ = step(t, m, answerOf(fake, prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
	return fed(t, m)
}

func TestADeletionSaysItWasDeletedAndReadsTheList(t *testing.T) {
	useLane(t)
	useRelistAfter(t, time.Millisecond)
	fake := fakeBackend(clusterOf("prod", 1, 0))
	m := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("prod", 1, 0), cluster.OriginDevDesk))
	m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
	before := fake.ListCalls()

	m, cmd := step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName})

	if got, want := m.footer.Text(), "Deleted cluster 'dev'"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	if m.footer.Level() != components.LevelInfo {
		t.Errorf("level = %v, want Info: a deletion that worked is a neutral fact", m.footer.Level())
	}
	if got := fake.ListCalls(); got != before {
		t.Fatalf("the list was read %d times in Update, want 0: the read is a Cmd (Rule 110)", got-before)
	}
	if len(m.deleting) != 0 {
		t.Errorf("deleting = %v after the outcome, want the name free", m.deleting)
	}
	if m.selectAfterList != "" {
		t.Errorf("selectAfterList = %q: a deletion moves no cursor to a cluster", m.selectAfterList)
	}

	// The line survives the list that comes back at once: it is protected like a removal bilan.
	listed := m
	listed, _ = step(t, listed, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("prod", 1, 0), cluster.OriginDevDesk)}})
	if got := listed.footer.Text(); got != "Deleted cluster 'dev'" {
		t.Errorf("footer = %q after the list arrived, want the bilan kept", got)
	}

	m, msgs := run(t, m, cmd)
	if got := fake.ListCalls(); got != before+1 {
		t.Errorf("the list was read %d times after the deletion, want exactly 1", got-before)
	}
	if _, ok := firstOf[ClustersListedMsg](msgs); !ok {
		t.Error("the command did not answer with the list")
	}
	for _, msg := range msgs {
		if _, later := msg.(clustersRelistMsg); later {
			t.Error("a delayed read was scheduled after a success: a deletion has no nodes that may appear")
		}
	}
	if names := namesOf(m); len(names) != 1 || names[0] != "prod" {
		t.Errorf("rows after the read = %v, want only prod", names)
	}
	if !m.deletionNameIsFree(t) {
		t.Error("the name of the deleted cluster is still held")
	}
}

// deletionNameIsFree reports whether a new deletion of dev is accepted, which it is once the outcome freed
// the name.
func (m Model) deletionNameIsFree(t *testing.T) bool {
	t.Helper()
	_, cmd := m.startDeletion(confirmedDeletionFor(t, fakeBackend(), "dev"))
	_, registered := testutil.MsgOf[jobs.StartMsg](cmd)
	return registered
}

func TestADeletionFailsWithItsFixedSentenceAndLogsItsCause(t *testing.T) {
	useRelistAfter(t, time.Millisecond) // a mutation that schedules a later read would otherwise sleep 30 s
	remain := cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "nodes may remain", nil)
	remain.NodesMayRemain = true
	// later is the delayed read of OC-65b (B0, U18): a deletion that stopped at its deadline may leave nodes
	// that the engine is still stopping, so the list is read again 30 s later. The class decides, whatever
	// the error wraps; nothing else schedules a second read (NodesMayRemain is a fact of a creation).
	for _, tc := range []struct {
		name  string
		err   error
		want  string
		later bool
	}{
		{"unknown", cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "marker-xyz", nil), "The cluster operation failed — check logs", false},
		{"kubeconfig unsafe", cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "mode 0644", nil),
			"The kubeconfig of cluster 'dev' is not private to you — DevDesk left it as it was", false},
		{"the Docker engine is down", cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpDelete, dev, "the daemon is down", dockerUnreachable()),
			"Cannot reach the Docker daemon — is it running?", false},
		{"timeout of a deletion", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "marker-xyz", context.DeadlineExceeded), cluster.MsgDeleteTimeout, true},
		{"timeout of a deletion that wraps no deadline", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "marker-xyz", nil), cluster.MsgDeleteTimeout, true},
		{"tool not found", cluster.NewError(cluster.ClassToolNotFound, cluster.OpDelete, dev, "", nil), cluster.MsgToolNotFound, false},
		{"engine not supported", cluster.NewError(cluster.ClassEngineNotSupported, cluster.OpDelete, dev, "", nil), cluster.MsgEngineNotSupported, false},
		{"nodes may remain changes nothing here", remain, cluster.MsgFailed, false},
		{"an error of no class", errors.New("marker-xyz"), cluster.MsgFailed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logged := capturedLog(t)
			fake := fakeBackend(clusterOf("dev", 1, 0))
			m := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName, Err: tc.err})

			if got, want := m.footer.Text(), deleteFailText+tc.want; got != want {
				t.Errorf("footer = %q, want exactly %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("level = %v, want Error", m.footer.Level())
			}
			if strings.Contains(m.footer.Text(), "marker-xyz") {
				t.Errorf("the cause of the tool reached the footer: %q", m.footer.Text())
			}
			if wantLog := "ERROR [ui/clusters] delete dev: " + cluster.LogText(tc.err); !strings.Contains(logged.String(), wantLog) {
				t.Errorf("log = %q, want it to hold %q (the cause goes to the log, through LogText, never %%v)", logged.String(), wantLog)
			}
			if fake.ListCalls() != before {
				t.Error("the list was read in Update")
			}
			m, msgs := run(t, m, cmd)
			if got := fake.ListCalls(); got != before+1 {
				t.Errorf("the list was read %d times after the failure, want 1: a half-deleted cluster must show as it is", got-before)
			}
			var relists int
			for _, msg := range msgs {
				if _, ok := msg.(clustersRelistMsg); ok {
					relists++
				}
			}
			switch {
			case tc.later && relists != 1:
				t.Errorf("%d delayed reads were scheduled, want exactly 1: the engine may still be stopping nodes", relists)
			case !tc.later && relists != 0:
				t.Errorf("%d delayed reads were scheduled after a failure that is not a timeout", relists)
			}
			if !m.deletionNameIsFree(t) {
				t.Error("the name is still held after the failure: the user could not try again")
			}
		})
	}
}

// OC-65b (B0, U18): a deletion that timed out reads the list now and once more later. The footer says the
// fixed sentence of OC-65b, the cause stays in the log, and the delayed message, given back to the view,
// starts one more read, which is the same read as any other.
func TestATimedOutDeletionReadsTheListAgainLater(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"it wraps the deadline", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "marker-xyz", context.DeadlineExceeded)},
		{"it wraps nothing: the class decides, not the envelope", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "marker-xyz", nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useRelistAfter(t, time.Millisecond)
			fake := fakeBackend(clusterOf("dev", 1, 0))
			m := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName, Err: tc.err})

			const want = "Failed to delete cluster 'dev' — Not fully deleted in time; delete it again"
			if got := m.footer.Text(); got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if m.footer.Level() != components.LevelError {
				t.Errorf("level = %v, want Error", m.footer.Level())
			}
			m, msgs := run(t, m, cmd)
			if got := fake.ListCalls(); got != before+1 {
				t.Errorf("the list was read %d times at once, want exactly 1", got-before)
			}
			var relist []clustersRelistMsg
			for _, msg := range msgs {
				if r, ok := msg.(clustersRelistMsg); ok {
					relist = append(relist, r)
				}
			}
			if len(relist) != 1 {
				t.Fatalf("%d delayed reads were scheduled, want exactly 1 (messages %v)", len(relist), msgs)
			}
			m, again := step(t, m, relist[0])
			if got := fake.ListCalls(); got != before+1 {
				t.Errorf("the delayed message read the list inside Update (%d reads): the read is a Cmd (Rule 110)", got-before)
			}
			m, _ = run(t, m, again)
			if got := fake.ListCalls(); got != before+2 {
				t.Errorf("the list was read %d times in all, want 2: now and later", got-before)
			}
		})
	}
}

// A cancellation never started anything (the run was stopped in the queue): `:jobs` says so, the footer does
// not, and nothing is read.
func TestACancelledDeletionSaysNothing(t *testing.T) {
	useLane(t)
	useRelistAfter(t, time.Millisecond)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
	m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
	before := fake.ListCalls()

	m, cmd := step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName, Err: context.Canceled})

	if m.footer.IsSet() {
		t.Errorf("the footer says %q: a deletion that never started is :jobs' business, nothing failed", m.footer.Text())
	}
	_, msgs := run(t, m, cmd)
	if fake.ListCalls() != before {
		t.Error("the list was read after a cancelled deletion: nothing was deleted")
	}
	for _, msg := range msgs {
		if _, ok := msg.(clustersRelistMsg); ok {
			t.Error("a delayed read was scheduled for a deletion that never started")
		}
	}
	if !m.deletionNameIsFree(t) {
		t.Error("the name of a cancelled deletion is still held")
	}
}

// The cluster lives on the engine, not in a context, but its bilan belongs to the context that asked: a view
// of another context says nothing and reads nothing. The name is free in every view.
func TestADeletionOfAnotherContextSaysNothing(t *testing.T) {
	useLane(t)
	useRelistAfter(t, time.Millisecond)
	timedOut := cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", context.DeadlineExceeded)
	for _, err := range []error{nil, errors.New("x"), context.Canceled, timedOut} {
		t.Run(fmt.Sprint(err), func(t *testing.T) {
			fake := fakeBackend(clusterOf("dev", 1, 0))
			m := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))
			m, _ = startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))
			before := fake.ListCalls()

			m, cmd := step(t, m, ClusterDeletedMsg{Name: dev, Context: "other", Err: err})

			if m.footer.IsSet() {
				t.Errorf("the footer says %q for a deletion of another context", m.footer.Text())
			}
			_, msgs := run(t, m, cmd)
			if fake.ListCalls() != before {
				t.Error("the list was read for a deletion of another context")
			}
			for _, msg := range msgs {
				if _, ok := msg.(clustersRelistMsg); ok {
					t.Error("a delayed read was scheduled for the deletion of another context")
				}
			}
			if !m.deletionNameIsFree(t) {
				t.Error("the name is still held")
			}
		})
	}
}

// The success line replaces an Info and never a Warning or an Error still on screen (Rule 128).
func TestTheDeletionSuccessLineDoesNotReplaceAWarningOrAnError(t *testing.T) {
	fake := fakeBackend()
	m := settled(t, fake)
	m, _ = step(t, m, ClusterCreatedMsg{Name: mustParse("ci"), Context: ctxName, Err: cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustParse("ci"), "", nil)})
	held, id := m.footer.Text(), m.footer.ID()
	if !strings.HasPrefix(held, "Failed to provision") || m.footer.Level() != components.LevelError {
		t.Fatalf("setup: footer = %q at %v", held, m.footer.Level())
	}

	m, _ = step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName})

	if m.footer.Text() != held || m.footer.Level() != components.LevelError || m.footer.ID() != id {
		t.Errorf("footer = %q (%v), want the error kept: a success never takes the place of one", m.footer.Text(), m.footer.Level())
	}

	// A Warning is kept too.
	m = settled(t, fake)
	m.footer.Warn("Already reading the clusters")
	warned, level := m.footer.Text(), m.footer.Level()
	if warned == "" || level != components.LevelWarning {
		t.Fatalf("setup: footer = %q at %v", warned, level)
	}
	m, _ = step(t, m, ClusterDeletedMsg{Name: dev, Context: ctxName})
	if m.footer.Text() != warned || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q (%v), want the warning %q kept", m.footer.Text(), m.footer.Level(), warned)
	}
}

// R12: the tool answers 0 for a cluster that is not there (idempotent, measured): the view cannot tell
// "deleted" from "already gone", and the state asked for is the state reached.
func TestADeletionOfAnUnknownClusterIsASuccess(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend() // no cluster at all
	m := settled(t, fake)
	m, start := startDeletionOf(t, m, confirmedDeletionFor(t, fake, "dev"))

	deleted := deletedBy(t, deletionStartedBy(t, start))
	if deleted.Err != nil {
		t.Fatalf("Delete = %v: an unknown cluster is a success", deleted.Err)
	}
	m, _ = step(t, m, deleted)

	if got, want := m.footer.Text(), "Deleted cluster 'dev'"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
}

// ── The failure nobody read ──────────────────────────────────────────────────

func TestAFailedDeletionIsSaidAgainUntilAKey(t *testing.T) {
	m := fed(t, loaded(t))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "dev", ctxName)}})

	want := deleteFailText + deleteDetail
	if st := m.status(); st.Text != want || st.Level != components.LevelError || st.Activity {
		t.Fatalf("status() = %+v, want the fixed sentence of the failure at Error with no activity dot", st)
	}
	if got := footerLine(m); got != want {
		t.Errorf("the footer says %q, want %q", got, want)
	}

	// Nothing that is not a key of the user takes it away: not the animation, not the expiry of a timer.
	m = feed(t, m, jobs.FrameMsg{Blink: true})
	m = clearMessage(t, m)
	m = feed(t, m, testutil.Resize(100, 30))
	if st := m.status(); st.Text != want {
		t.Errorf("after a frame, an expiry and a resize status() = %q, want the failure still said", st.Text)
	}
	if m.WantsBlink() {
		t.Error("WantsBlink() is true for a failure line: it has no activity dot")
	}

	m, _ = press(t, m, "down")
	if st := m.status(); strings.Contains(st.Text, "Failed to delete") {
		t.Errorf("after a key status() = %q, want the failure gone", st.Text)
	}
	// The same failure delivered again is not new.
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "dev", ctxName)}})
	if st := m.status(); strings.Contains(st.Text, "Failed to delete") {
		t.Errorf("a failure that was read is said again by a rebroadcast: %q", st.Text)
	}
}

func TestOnlyAClusterDeletionFailureOfThisContextIsSaid(t *testing.T) {
	forgeTarget := deleteFailure(5, "dev", ctxName)
	forgeTarget.Target, forgeTarget.Display = "/home/u/dev", "dev"
	scan := deleteFailure(5, "dev", ctxName)
	scan.Kind = jobs.KindScan
	for _, tc := range []struct {
		name string
		f    jobs.Failure
		want bool
	}{
		{"this context", deleteFailure(5, "dev", ctxName), true},
		{"another context", deleteFailure(5, "dev", "other"), false},
		{"a directory deleted by :ws", forgeTarget, false},
		{"another kind", scan, false},
		{"already seen", deleteFailure(0, "dev", ctxName), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fed(t, loaded(t))
			m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{tc.f}})
			if got := strings.Contains(m.status().Text, "Failed to delete"); got != tc.want {
				t.Errorf("status() = %q, said = %v, want %v", m.status().Text, got, tc.want)
			}
		})
	}
	t.Run("the highest number wins, whatever the kind", func(t *testing.T) {
		m := fed(t, loaded(t))
		m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{
			provisionFailure(4, "old", ctxName), deleteFailure(9, "new", ctxName), provisionFailure(6, "mid", ctxName)}})
		if st := m.status(); st.Text != "Failed to delete cluster 'new' — "+deleteDetail {
			t.Errorf("status() = %q, want the latest failure, a deletion", st.Text)
		}
		m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(9, "new", ctxName), provisionFailure(11, "ci", ctxName)}})
		if st := m.status(); st.Text != wantedFailureText("ci") {
			t.Errorf("status() = %q, want the failure of a creation that came after", st.Text)
		}
	})
}

// The first registry a view sees is history; what blocks is said before a failure.
func TestADeletionFailureIsNotRepeatedByAViewBornAfterIt(t *testing.T) {
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "dev", ctxName)}})
	if strings.Contains(m.status().Text, "Failed to delete") {
		t.Errorf("status() = %q: the first registry a view sees is history", m.status().Text)
	}
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "dev", ctxName), deleteFailure(9, "ci", ctxName)}})
	if st := m.status(); st.Text != "Failed to delete cluster 'ci' — "+deleteDetail {
		t.Errorf("status() = %q, want the failure that arrived after the first registry", st.Text)
	}
}

func TestAnErrorNoticeComesBeforeTheDeletionFailure(t *testing.T) {
	failures := []jobs.Failure{deleteFailure(7, "dev", ctxName)}
	m := fed(t, loadedWith(t, newModel(t), prereqWithDetectError(errToolSilent), threeClusters()...))
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: failures})
	if st := m.status(); st.Text != cluster.NoticeToolUnanswered {
		t.Errorf("status() = %q, want the notice at Error before the failure", st.Text)
	}
	// A key that did not show the failure does not read it.
	m, _ = press(t, m, "down")
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: failures})
	if _, found := m.unreadFailure(); !found {
		t.Error("a key read a failure that status() did not show")
	}
}

// The failure line is before the line of the operation that runs.
func TestTheDeletionFailureLineComesBeforeTheOperationLine(t *testing.T) {
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "ci"), "ci")
	useNow(t, startAt.Add(time.Second))
	m := fed(t, loaded(t, threeClusters()...))
	changed := reg.changed(ctxName)
	changed.Failures = []jobs.Failure{deleteFailure(7, "dev", ctxName)}
	m = feed(t, m, changed)

	if st := m.status(); st.Text != deleteFailText+deleteDetail {
		t.Fatalf("status() = %q, want the unread failure before the progress of another operation (Rule 128)", st.Text)
	}
	m, _ = press(t, m, "down")
	if st := m.status(); !strings.HasPrefix(st.Text, "Deleting cluster 'ci'") {
		t.Errorf("after a key status() = %q, want the deletion line", st.Text)
	}
}

// ── Guard G10 at run time ────────────────────────────────────────────────────

func TestNoTextOfADeletionNamesTheTool(t *testing.T) {
	useLane(t)
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "dev"), "dev")
	reg.deletion(ctxName, "ci")
	useNow(t, startAt.Add(time.Minute))

	var texts []string
	m := feed(t, loaded(t, threeClusters()...), reg.changed(ctxName))
	texts = append(texts, m.status().Text, footerLine(m), plainRender(m), beingDeletedWarning, stillCreatedWarning)
	for _, err := range []error{
		nil, context.DeadlineExceeded, cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil),
		cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "", nil),
		cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "cause", nil),
	} {
		after, _ := step(t, settled(t, fakeBackend()), ClusterDeletedMsg{Name: dev, Context: ctxName, Err: err})
		texts = append(texts, after.footer.Text())
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("a text of the deletion names the tool: %q", text)
		}
	}
}

// Inside an unfinished run, an item that ended holds nothing: the registry may one day hold a run of several
// clusters, and a name is taken only while its own item is queued or running.
func TestAnItemThatEndedInAnUnfinishedRunDoesNotHoldItsName(t *testing.T) {
	m := feed(t, loaded(t), jobs.ChangedMsg{Context: ctxName, Runs: []jobs.Run{{
		ID: 1, Kind: jobs.KindDelete, Context: ctxName, Label: "two", Items: []jobs.Item{
			{Target: "cluster:done-one", Display: "cluster 'done-one'", State: jobs.ItemDone},
			{Target: "cluster:failed-one", Display: "cluster 'failed-one'", State: jobs.ItemFailed},
			{Target: "cluster:live-one", Display: "cluster 'live-one'", State: jobs.ItemRunning, RunningSince: startAt},
			{Target: "cluster:waiting-one", Display: "cluster 'waiting-one'", State: jobs.ItemQueued},
		}},
	}})

	for name, want := range map[string]bool{"done-one": false, "failed-one": false, "live-one": true, "waiting-one": true} {
		if got := m.beingDeleted(name); got != want {
			t.Errorf("beingDeleted(%q) = %v, want %v", name, got, want)
		}
	}
	useNow(t, startAt.Add(time.Second))
	line, ok := m.operationLine()
	if !ok || line.Text != "Deleting cluster 'live-one' — 1s · 1 more waiting"+waitingHint {
		t.Errorf("operationLine = %q (%v), want the running item and the one that waits, not the ones that ended", line.Text, ok)
	}
}

// A Model is copied by value, so the names in flight are copied on write: the model an Update returned does
// not change what the model it was given says, and the outcome that frees a name frees it in its own copy.
func TestTheNamesInFlightAreCopiedOnWrite(t *testing.T) {
	useLane(t)
	fake := fakeBackend(clusterOf("dev", 1, 0), clusterOf("prod", 1, 0))
	before := settled(t, fake, rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("prod", 1, 0), cluster.OriginDevDesk))

	one, _ := startDeletionOf(t, before, confirmedDeletionFor(t, fake, "dev"))
	two, _ := startDeletionOf(t, one, confirmedDeletionFor(t, fake, "prod"))
	freed, _ := step(t, two, ClusterDeletedMsg{Name: dev, Context: ctxName})

	if len(before.deleting) != 0 {
		t.Errorf("the model that started the first deletion holds %v, want nothing", before.deleting)
	}
	if one.deleting["prod"] || !one.deleting["dev"] {
		t.Errorf("the model after the first deletion holds %v, want only dev: the second start changed it", one.deleting)
	}
	if !two.deleting["dev"] || !two.deleting["prod"] {
		t.Errorf("the model after the second deletion holds %v, want dev and prod: the outcome changed it", two.deleting)
	}
	if freed.deleting["dev"] || !freed.deleting["prod"] {
		t.Errorf("the model after the outcome of dev holds %v, want only prod", freed.deleting)
	}
}
