package clusters

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62a (DEVDESK-878), findings of the review of the Clusters view, pinned as tests.
//
// Seams the production code must provide (package variables, replaced by a test and restored in
// t.Cleanup; no t.Parallel):
//
//	var readOrigin = cluster.ReadOrigin  // read.go: the only call listClustersCmd makes to ReadOrigin
//	var listContext = func() (context.Context, context.CancelFunc) {
//		return context.WithTimeout(context.Background(), listTimeout)
//	}                                    // read.go: the context of one read (the 30 s bound stays the default)

// ── B. The cursor stays on the cluster it was on (V18) ───────────────────────

func selectedName(t *testing.T, m Model) string {
	t.Helper()
	row, ok := m.table.Selected()
	if !ok {
		t.Fatal("no row is selected")
	}
	return row.Cluster.Name
}

func listedWith(t *testing.T, m Model, rows ...ClusterRow) Model {
	t.Helper()
	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK())) // a new read: a new number
	return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
}

func TestTheCursorFollowsItsClusterWhenTheListChanges(t *testing.T) {
	a := rowOf(clusterOf("bravo", 3, 0), cluster.OriginDevDesk)
	b := rowOf(clusterOf("charlie", 1, 2), cluster.OriginDevDesk)
	c := rowOf(clusterOf("delta", 0, 2), cluster.OriginOther)

	base := func(t *testing.T) Model {
		m := loaded(t, a, b, c)
		m, _ = press(t, m, "down") // the second one
		if got := selectedName(t, m); got != "charlie" {
			t.Fatalf("setup: the cursor is on %q, want charlie", got)
		}
		return m
	}

	t.Run("a cluster is added before it", func(t *testing.T) {
		m := listedWith(t, base(t), rowOf(clusterOf("alpha", 1, 0), cluster.OriginOther), a, b, c)
		if got := selectedName(t, m); got != "charlie" {
			t.Errorf("the cursor is on %q, want it to stay on charlie (it moved from row 2 to row 3)", got)
		}
	})
	t.Run("the first one is removed", func(t *testing.T) {
		m := listedWith(t, base(t), b, c)
		if got := selectedName(t, m); got != "charlie" {
			t.Errorf("the cursor is on %q, want it to stay on charlie", got)
		}
	})
	t.Run("the rows come in another order", func(t *testing.T) {
		m := listedWith(t, base(t), c, b, a)
		if got := selectedName(t, m); got != "charlie" {
			t.Errorf("the cursor is on %q, want it to stay on charlie", got)
		}
	})
	t.Run("it follows a state that changed", func(t *testing.T) {
		m := listedWith(t, base(t), a, rowOf(clusterOf("charlie", 3, 0), cluster.OriginDevDesk), c)
		if got := selectedName(t, m); got != "charlie" {
			t.Errorf("the cursor is on %q, want charlie", got)
		}
	})
	t.Run("its cluster is gone: the cursor stays on a row", func(t *testing.T) {
		m := listedWith(t, base(t), a, c)
		row, ok := m.table.Selected()
		if !ok {
			t.Fatal("no row is selected though two are listed")
		}
		if row.Cluster.Name != "bravo" && row.Cluster.Name != "delta" {
			t.Errorf("the cursor is on %q, which is not in the list", row.Cluster.Name)
		}
		if cur := m.table.Cursor(); cur < 0 || cur >= len(m.table.Visible()) {
			t.Errorf("the cursor %d is out of 0..%d", cur, len(m.table.Visible())-1)
		}
	})
	t.Run("its cluster was the last one and is gone", func(t *testing.T) {
		m := base(t)
		m, _ = press(t, m, "down") // delta, the last
		m = listedWith(t, m, a, b)
		if _, ok := m.table.Selected(); !ok || m.table.Cursor() >= len(m.table.Visible()) {
			t.Errorf("the cursor %d is past the %d rows", m.table.Cursor(), len(m.table.Visible()))
		}
	})
	t.Run("the list is empty, then comes back", func(t *testing.T) {
		m := listedWith(t, base(t))
		if _, ok := m.table.Selected(); ok {
			t.Error("a row is selected in an empty list")
		}
		_ = footerLine(m) // the footer of an empty table does not read a row that is not there
		m = listedWith(t, m, a, b)
		if _, ok := m.table.Selected(); !ok {
			t.Error("no row is selected once the list is back")
		}
	})
}

// ── C. The prerequisites are logged by the router, once, not by the view ─────

func TestTheViewDoesNotLogThePrerequisitesAgain(t *testing.T) {
	logged := capturedLog(t)
	p := prereqWithDetectError(errors.New("the tool did not answer"))
	if p.LogText() == "" {
		t.Fatal("setup: the verdict has nothing to log, the test proves nothing")
	}
	msg := answerOf(fakeBackend(), p)
	m := newModel(t)

	for range 4 { // the router broadcasts the same verdict every time a view is entered
		m = feed(t, m, msg)
	}

	if out := logged.String(); strings.Contains(out, "prerequisites:") || strings.Contains(out, p.LogText()) {
		t.Errorf("the view logged the verdict of the prerequisites:\n%s", out)
	}
}

func TestAFailedReadIsLoggedOnce(t *testing.T) {
	logged := capturedLog(t)
	err := cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "the tool said: boom", nil)
	m := loaded(t, threeClusters()...)

	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: err})
	feed(t, m, answerOf(fakeBackend(), prereqOK()), answerOf(fakeBackend(), prereqOK())) // broadcasts after it

	if n := strings.Count(logged.String(), "[ui/clusters] list: "+cluster.LogText(err)); n != 1 {
		t.Errorf("the failed read was logged %d times, want once:\n%s", n, logged.String())
	}
}

// ── D. The Info of an untested version: once per verdict, again on a new detection ──

func TestTheUntestedVersionInfoIsNotPostedAgainByARebroadcast(t *testing.T) {
	msg := answerOf(fakeBackend(clusterOf("dev", 3, 0)), prereqWithVersion(untestedVersion))
	m := newModel(t)

	m, _ = step(t, m, msg)
	if m.footer.Text() != cluster.NoticeVersionUntested {
		t.Fatalf("the first answer says %q, want %q", m.footer.Text(), cluster.NoticeVersionUntested)
	}
	m = clearMessage(t, m) // its timer fired

	for i := range 3 { // the router sends the very same verdict to the view each time it is entered
		var cmd tea.Cmd
		m, cmd = step(t, m, msg)
		if m.footer.IsSet() {
			t.Fatalf("rebroadcast %d posted %q again: the Info is for a new verdict, not for the view being entered", i+1, m.footer.Text())
		}
		for _, got := range testutil.Msgs(cmd) {
			if _, expiry := got.(components.ClearFooterMsg); expiry {
				t.Errorf("rebroadcast %d armed a footer timer for nothing", i+1)
			}
		}
	}
	if m.listSeq != 4 {
		t.Errorf("listSeq = %d, want 4: each rebroadcast still reads the list (V14)", m.listSeq)
	}
}

// ctrl+r detects again: the router answers with a verdict of its own, and the Info comes back.
func TestTheUntestedVersionInfoComesBackWithANewDetection(t *testing.T) {
	m := newModel(t)
	m, _ = step(t, m, answerOf(fakeBackend(), prereqWithVersion(untestedVersion)))
	m = clearMessage(t, m)

	// A new detection: a new verdict object, the same words.
	m, _ = step(t, m, answerOf(fakeBackend(), prereqWithVersion(untestedVersion)))

	if m.footer.Text() != cluster.NoticeVersionUntested || m.footer.Level() != components.LevelInfo {
		t.Errorf("after a new detection the footer says %q at level %v, want the Info again", m.footer.Text(), m.footer.Level())
	}
}

// ── F. ctrl+r during a read is ignored; a read that ends stops reading kubeconfigs ──

func TestCtrlRWhileTheListIsBeingReadIsIgnored(t *testing.T) {
	m := newModel(t)
	m, _ = step(t, m, answerOf(fakeBackend(clusterOf("dev", 3, 0)), prereqOK()))
	if !m.listing {
		t.Fatal("setup: no read is in flight")
	}
	seq := m.listSeq

	for i := range 3 {
		var cmd tea.Cmd
		m, cmd = press(t, m, "ctrl+r")
		for _, got := range testutil.Msgs(cmd) {
			switch got.(type) {
			case shared.ClusterPrerequisitesRequestMsg:
				t.Fatalf("ctrl+r %d asked the router to detect again while a read is in flight", i+1)
			case ClustersListedMsg:
				t.Fatalf("ctrl+r %d started a read while one is in flight", i+1)
			}
		}
		if m.footer.Text() != "Already reading the clusters" || m.footer.Level() != components.LevelInfo {
			t.Errorf("ctrl+r %d says %q at level %v, want %q at Info", i+1, m.footer.Text(), m.footer.Level(), "Already reading the clusters")
		}
	}
	if m.listSeq != seq || !m.listing {
		t.Errorf("listSeq = %d (was %d), listing = %v: the read in flight was disturbed", m.listSeq, seq, m.listing)
	}
}

func TestCtrlRWhileRowsAreOnScreenAndAReadIsInFlightIsIgnoredToo(t *testing.T) {
	m := loaded(t, threeClusters()...)
	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK())) // a refresh: rows stay, a read is in flight
	if !m.listing || len(m.table.Items()) == 0 {
		t.Fatal("setup: want rows on screen and a read in flight")
	}

	_, cmd := press(t, m, "ctrl+r")

	if slices.ContainsFunc(testutil.Msgs(cmd), func(msg tea.Msg) bool {
		_, ask := msg.(shared.ClusterPrerequisitesRequestMsg)
		return ask
	}) {
		t.Error("ctrl+r asked the router to detect again while a read is in flight")
	}
}

// Once the read has answered, ctrl+r detects again as before.
func TestCtrlRAfterTheReadEndedAsksAgain(t *testing.T) {
	m := loaded(t, threeClusters()...)
	if m.listing {
		t.Fatal("setup: the read has not ended")
	}
	_, cmd := press(t, m, "ctrl+r")
	req, ok := testutil.MsgOf[shared.ClusterPrerequisitesRequestMsg](cmd)
	if !ok || !req.Refresh {
		t.Errorf("ctrl+r produced %+v (found %v), want a request with Refresh", req, ok)
	}
}

// useReadSeams replaces the two seams of read.go and restores them.
func useReadSeams(t *testing.T, read func(string, cluster.Name) (cluster.Origin, string), ctx func() (context.Context, context.CancelFunc)) {
	t.Helper()
	previousRead, previousCtx := readOrigin, listContext
	t.Cleanup(func() { readOrigin, listContext = previousRead, previousCtx })
	readOrigin, listContext = read, ctx
}

func fourClusters() []cluster.Cluster {
	return []cluster.Cluster{clusterOf("a1", 1, 0), clusterOf("b2", 1, 0), clusterOf("c3", 1, 0), clusterOf("d4", 1, 0)}
}

func TestAReadLooksAtTheKubeconfigOfEachCluster(t *testing.T) {
	var seen []string
	useReadSeams(t,
		func(_ string, ref cluster.Name) (cluster.Origin, string) {
			seen = append(seen, ref.String())
			return cluster.OriginOther, ""
		},
		func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) })
	_, cmd := step(t, newModel(t), answerOf(fakeBackend(fourClusters()...), prereqOK()))

	msg, ok := testutil.MsgOf[ClustersListedMsg](cmd)

	if !ok || msg.Err != nil || len(msg.Rows) != 4 {
		t.Fatalf("the read produced %+v (found %v), want the 4 clusters", msg, ok)
	}
	if want := []string{"a1", "b2", "c3", "d4"}; !slices.Equal(seen, want) {
		t.Errorf("ReadOrigin was called for %q, want %q: one call per cluster, in the order of the list", seen, want)
	}
}

// A read whose context ended does no more I/O: the clusters after the one that was being looked at
// are not looked at, and the answer is the cancellation (which the view ignores).
func TestAReadWhoseContextEndedLooksAtNoMoreKubeconfigs(t *testing.T) {
	calls := 0
	var cancel context.CancelFunc
	useReadSeams(t,
		func(string, cluster.Name) (cluster.Origin, string) {
			calls++
			if calls == 1 {
				cancel() // the deadline passes, or the program quits, while the first one is looked at
			}
			return cluster.OriginOther, ""
		},
		func() (context.Context, context.CancelFunc) {
			var ctx context.Context
			ctx, cancel = context.WithCancel(context.Background())
			return ctx, cancel
		})
	_, cmd := step(t, newModel(t), answerOf(fakeBackend(fourClusters()...), prereqOK()))

	msg, ok := testutil.MsgOf[ClustersListedMsg](cmd)

	if !ok {
		t.Fatal("the read produced no answer")
	}
	if calls != 1 {
		t.Errorf("ReadOrigin was called %d times, want once: the context ended after the first cluster", calls)
	}
	if !errors.Is(msg.Err, context.Canceled) {
		t.Errorf("the answer carries %v, want the cancellation of the context", msg.Err)
	}
	if len(msg.Rows) != 0 {
		t.Errorf("the answer holds %d rows: a read that did not finish gives none", len(msg.Rows))
	}
}

func TestTheDefaultContextOfAReadHasTheDeadline(t *testing.T) {
	ctx, cancel := listContext()
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Error("the default context of a read has no deadline")
	}
}
