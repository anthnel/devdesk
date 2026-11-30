package clusters

import (
	tea "charm.land/bubbletea/v2"

	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-878), step 62a.3: how the list is read. The view gets its backend ONLY from
// shared.ClusterPrerequisitesMsg (V2); every answer that does not block starts ONE read, in a Cmd, with
// a number (V14); Update does no I/O (Rule 110); a stale answer is dropped; the table is never replaced
// by a message (Rule 139).

// ── Asking for the prerequisites ─────────────────────────────────────────────

func TestInitAsksForThePrerequisites(t *testing.T) {
	msg := testutil.Msg(newModel(t).Init())
	if got, ok := msg.(shared.ClusterPrerequisitesRequestMsg); !ok || got.Refresh {
		t.Errorf("Init() produced %#v, want shared.ClusterPrerequisitesRequestMsg{Refresh: false}", msg)
	}
}

func TestRequestPrerequisitesCarriesTheRefreshFlag(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		got := testutil.Msg(requestPrerequisites(refresh))
		if want := (shared.ClusterPrerequisitesRequestMsg{Refresh: refresh}); got != want {
			t.Errorf("requestPrerequisites(%v) produced %#v, want %#v", refresh, got, want)
		}
	}
}

// Init reads nothing: the answer of the router starts the read, so a view whose backend is not known
// asks and waits (V2), and a view rebuilt asks again.
func TestInitReadsNothing(t *testing.T) {
	for _, msg := range testutil.Msgs(newModel(t).Init()) {
		if _, ok := msg.(ClustersListedMsg); ok {
			t.Error("Init produced a list: the backend is not known before the router answers")
		}
	}
}

func TestCtrlRDetectsAgainAndLists(t *testing.T) {
	fake := fakeBackend(clusterOf("dev", 3, 0))
	m := listedBy(t, newModel(t), fake, prereqOK())
	if fake.ListCalls() != 1 {
		t.Fatalf("setup: %d reads, want 1", fake.ListCalls())
	}

	next, cmd := press(t, m, "ctrl+r")

	msgs := testutil.Msgs(cmd)
	var requests []shared.ClusterPrerequisitesRequestMsg
	for _, msg := range msgs {
		if r, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok {
			requests = append(requests, r)
		}
	}
	if len(requests) != 1 || !requests[0].Refresh {
		t.Fatalf("ctrl+r produced %#v, want one ClusterPrerequisitesRequestMsg{Refresh: true}", msgs)
	}
	if got := fake.ListCalls(); got != 1 {
		t.Errorf("ctrl+r read the list %d times itself: the read follows the answer of the router (V14)", got-1)
	}

	// The answer that follows reads again, once, with the next number.
	next, cmd = step(t, next, answerOf(fake, prereqOK()))
	if next.listSeq != 2 {
		t.Errorf("listSeq = %d, want 2: a second read", next.listSeq)
	}
	next, _ = run(t, next, cmd)
	if got := fake.ListCalls(); got != 2 {
		t.Errorf("the list was read %d times, want 2", got)
	}
	if len(next.table.Items()) != 1 {
		t.Errorf("the rows after the second read: %d, want 1", len(next.table.Items()))
	}
}

// ── An answer that blocks lists nothing ──────────────────────────────────────

func TestAnAnswerThatBlocksListsNothing(t *testing.T) {
	fake := fakeBackend(clusterOf("dev", 3, 0))
	m, cmd := step(t, newModel(t), answerOf(fake, prereqOn(cluster.PlatformDarwin)))

	if cmd != nil {
		t.Errorf("a blocking answer returned a Cmd (%d messages): no process starts when something stands in the way", len(testutil.Msgs(cmd)))
	}
	if fake.ListCalls() != 0 {
		t.Errorf("the tool was asked %d times, want 0", fake.ListCalls())
	}
	if m.listing {
		t.Error("listing is true: no read is in flight")
	}
	if len(m.table.Items()) != 0 {
		t.Errorf("the table holds %d rows, want a table with none (criterion 5)", len(m.table.Items()))
	}
	// The reason is the footer's, at level Error, derived: a state, not a message (Rule 128).
	if st := m.status(); st.Level != components.LevelError || !strings.Contains(footerLine(m), cluster.ReasonPlatform) {
		t.Errorf("the footer says %q at level %v, want %q at Error", footerLine(m), st.Level, cluster.ReasonPlatform)
	}
	if m.footer.IsSet() {
		t.Errorf("the reason was posted as a message (%q): it must be derived, a message expires after 3 s", m.footer.Text())
	}
}

// Rows from a read made before the tool went away are not shown under a reason that says nothing can be
// read.
func TestABlockingAnswerEmptiesAnOlderTable(t *testing.T) {
	m := loaded(t, threeClusters()...)
	if len(m.table.Items()) == 0 {
		t.Fatal("setup: no rows")
	}
	m = feed(t, m, answerOf(fakeBackend(), prereqWithDetectError(cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil))))
	if got := len(m.table.Items()); got != 0 {
		t.Errorf("%d rows are still shown after an answer that says no cluster tool was found", got)
	}
}

// ── One answer, one read, and the read is a Cmd ──────────────────────────────

func TestAnAnswerListsOnceInTheCmdNotInUpdate(t *testing.T) {
	fake := fakeBackend(clusterOf("dev", 3, 0), clusterOf("ci", 0, 2))
	m := newModel(t)

	m, cmd := step(t, m, answerOf(fake, prereqOK()))

	if got := fake.ListCalls(); got != 0 {
		t.Fatalf("Update read the list %d times: Rule 110 forbids I/O there", got)
	}
	if cmd == nil {
		t.Fatal("an answer that does not block started no read")
	}
	if !m.listing || m.listSeq != 1 {
		t.Errorf("listing = %v, listSeq = %d, want true and 1", m.listing, m.listSeq)
	}

	var listed []ClustersListedMsg
	for _, msg := range testutil.Msgs(cmd) {
		if l, ok := msg.(ClustersListedMsg); ok {
			listed = append(listed, l)
		}
	}
	if got := fake.ListCalls(); got != 1 {
		t.Errorf("the Cmd read the list %d times, want 1", got)
	}
	if len(listed) != 1 || listed[0].Seq != 1 || listed[0].Err != nil || len(listed[0].Rows) != 2 {
		t.Errorf("the Cmd produced %+v, want one ClustersListedMsg{Seq: 1} with the 2 clusters", listed)
	}
}

// A tool the view's own state does not know is no reason to read: the backend comes from the answer.
func TestTheBackendComesFromTheAnswerAlone(t *testing.T) {
	a, b := fakeBackend(clusterOf("from-a", 1, 0)), fakeBackend(clusterOf("from-b", 1, 0))
	m := listedBy(t, newModel(t), a, prereqOK())
	m = listedBy(t, m, b, prereqOK())

	if got := namesOf(m); !slices.Equal(got, []string{"from-b"}) {
		t.Errorf("rows = %q, want the clusters of the last backend judged", got)
	}
	if a.ListCalls() != 1 || b.ListCalls() != 1 {
		t.Errorf("reads: first backend %d, second %d, want 1 and 1", a.ListCalls(), b.ListCalls())
	}
}

// The read is bounded: a tool that hangs does not hold the view for ever (the detection has 10 s).
func TestTheReadIsBounded(t *testing.T) {
	if listTimeout != 30*time.Second {
		t.Errorf("listTimeout = %v, want 30s (a ps, an inspect and one short process)", listTimeout)
	}
	probe := &deadlineProbe{Fake: fakeBackend(clusterOf("dev", 1, 0))}
	listedBy(t, newModel(t), probe, prereqOK())

	if !probe.hasDeadline {
		t.Fatal("List was called with a context that has no deadline")
	}
	if left := time.Until(probe.deadline); left < 20*time.Second || left > 31*time.Second {
		t.Errorf("the deadline is %v away, want about %v", left, listTimeout)
	}
}

// deadlineProbe records the deadline of the context List is given.
type deadlineProbe struct {
	*clustertest.Fake
	deadline    time.Time
	hasDeadline bool
}

func (p *deadlineProbe) List(ctx context.Context) ([]cluster.Cluster, error) {
	p.deadline, p.hasDeadline = ctx.Deadline()
	return p.Fake.List(ctx)
}

// ── The origin of each row (V4): one Lstat per cluster, in the Cmd ───────────

func TestTheListFillsTheTableWithItsOrigin(t *testing.T) {
	home := isolateHome(t)
	dedicated := filepath.Join(home, ".kube", "devdesk-dev.yaml")
	if err := os.MkdirAll(filepath.Dir(dedicated), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dedicated, []byte("apiVersion: v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := fakeBackend(clusterOf("dev", 3, 0), clusterOf("ci", 0, 2))

	m := listedBy(t, modelAtHome(t), fake, prereqOK())

	rows := map[string]ClusterRow{}
	for _, r := range m.table.Items() {
		rows[r.Cluster.Name] = r
	}
	if r := rows["dev"]; r.Origin != cluster.OriginDevDesk || r.Kubeconfig != dedicated {
		t.Errorf("dev = (%v, %q), want (DevDesk, %q)", r.Origin, r.Kubeconfig, dedicated)
	}
	other := filepath.Join(home, ".kube", "devdesk-ci.yaml")
	if r := rows["ci"]; r.Origin != cluster.OriginOther || r.Kubeconfig != other {
		t.Errorf("ci = (%v, %q), want (other, %q): the path is computed even when the file is absent", r.Origin, r.Kubeconfig, other)
	}
	cells := map[string]string{}
	for _, c := range cellsOf(m) {
		cells[c[1]] = c[2]
	}
	if cells["dev"] != "DevDesk" || cells["ci"] != "other" {
		t.Errorf("the Origin cells = %v, want DevDesk and other", cells)
	}
}

// A name DevDesk would not create (the tool or the engine reported it) has no dedicated file: other,
// and no path to copy later.
func TestAClusterWithARefusedNameIsOtherWithNoPath(t *testing.T) {
	isolateHome(t)
	odd := cluster.Cluster{Name: "Weird_Name", Nodes: []cluster.Node{nodeOf("n", cluster.RoleControlPlane, true)}}
	if !odd.Ref.IsZero() {
		t.Fatal("setup: the name is accepted")
	}
	m := listedBy(t, newModel(t), fakeBackend(odd), prereqOK())

	row := m.table.Items()[0]
	if row.Origin != cluster.OriginOther || row.Kubeconfig != "" {
		t.Errorf("row = (%v, %q), want (other, \"\")", row.Origin, row.Kubeconfig)
	}
}

// Not knowing is not knowing it is a no: with no home directory the origin is unknown and shown as a
// dash.
func TestAHomeThatCannotBeFoundGivesAnUnknownOrigin(t *testing.T) {
	m := newModel(t)
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	m = listedBy(t, m, fakeBackend(clusterOf("dev", 3, 0)), prereqOK())

	if got := m.table.Items()[0].Origin; got != cluster.OriginUnknown {
		t.Errorf("origin = %v, want OriginUnknown", got)
	}
	if got := cellsOf(m)[0][2]; got != "-" {
		t.Errorf("the Origin cell = %q, want a dash", got)
	}
}

// The origin is computed in the Cmd and arrives on the row: Update recomputes nothing (Rule 110). A row
// handed to the view is shown as it came, whatever the disk says.
func TestUpdateDoesNotLookAtTheDiskForTheOrigin(t *testing.T) {
	isolateHome(t) // no kubeconfig anywhere
	m := loaded(t, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk))
	if got := cellsOf(m)[0][2]; got != "DevDesk" {
		t.Errorf("the Origin cell = %q, want the DevDesk the Cmd computed: Update must not look at ~/.kube", got)
	}
}

// ── A stale answer is dropped ────────────────────────────────────────────────

func TestAStaleListIsDropped(t *testing.T) {
	isolateHome(t)
	fake := fakeBackend(clusterOf("first", 1, 0))
	m := newModel(t)

	m, cmd1 := step(t, m, answerOf(fake, prereqOK()))
	first, ok := testutil.MsgOf[ClustersListedMsg](cmd1)
	if !ok || first.Seq != 1 {
		t.Fatalf("the first read produced %+v (found %v), want Seq 1", first, ok)
	}
	fake.SetClusters(clusterOf("second", 2, 0))
	m, cmd2 := step(t, m, answerOf(fake, prereqOK()))
	second, ok := testutil.MsgOf[ClustersListedMsg](cmd2)
	if !ok || second.Seq != 2 {
		t.Fatalf("the second read produced %+v (found %v), want Seq 2", second, ok)
	}

	// The older answer arrives while the newer read is in flight: it is dropped, and the read stays.
	m = feed(t, m, first)
	if len(m.table.Items()) != 0 || !m.listing {
		t.Errorf("a stale answer was taken: %d rows, listing = %v", len(m.table.Items()), m.listing)
	}

	m = feed(t, m, second)
	if got := namesOf(m); !slices.Equal(got, []string{"second"}) || m.listing {
		t.Errorf("rows = %q, listing = %v, want [second] and false", got, m.listing)
	}

	// And one that arrives after the newer one cannot take its place.
	m = feed(t, m, first)
	if got := namesOf(m); !slices.Equal(got, []string{"second"}) {
		t.Errorf("a stale answer replaced the rows: %q", got)
	}
}

// ── What a failed read does ──────────────────────────────────────────────────

func TestAnotherFailureKeepsTheRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"the tool is gone", cluster.NewError(cluster.ClassToolNotFound, cluster.OpList, cluster.Name{}, "", nil), cluster.MsgToolNotFound},
		{"an unclassified failure", cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "boom", errors.New("raw")), cluster.MsgFailed},
		{"a deadline", cluster.NewError(cluster.ClassTimeout, cluster.OpList, cluster.Name{}, "", context.DeadlineExceeded), cluster.MsgTimeout},
		// The tool could not reach the engine, but DevDesk's own reading of the engine was fine: the
		// fallback sentence, an event, not the state of the engine.
		{"the tool could not reach the engine", cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "cannot connect", nil), cluster.MsgEngineUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loaded(t, threeClusters()...)

			next, cmd := step(t, m, ClustersListedMsg{Seq: m.listSeq, Err: tc.err})

			if got := len(next.table.Items()); got != 3 {
				t.Errorf("%d rows are left, want the 3 seen a second ago: a failed read does not erase what was read", got)
			}
			if next.footer.Text() != tc.want || next.footer.Level() != components.LevelError {
				t.Errorf("the footer says %q at level %v, want %q at Error", next.footer.Text(), next.footer.Level(), tc.want)
			}
			if cmd == nil {
				t.Error("the message has no timer: a message expires (Rule 128)")
			}
			if next.engineDown.Active() {
				t.Errorf("the engine is held down (%q) for a failure that is not the engine's", next.engineDown.Text())
			}
			if next.listing {
				t.Error("listing is still true after the answer")
			}
		})
	}
}

func TestAFailureIsLoggedWithItsLogText(t *testing.T) {
	logged := capturedLog(t)
	err := cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "the tool said: boom", errors.New("raw wrapped detail"))
	m := loaded(t, threeClusters()...)

	feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: err})

	out := logged.String()
	if !strings.Contains(out, cluster.LogText(err)) {
		t.Errorf("the log %q does not hold cluster.LogText(err) = %q", out, cluster.LogText(err))
	}
	if !strings.Contains(out, "[ui/clusters]") || !strings.Contains(out, "list") {
		t.Errorf("the log %q does not name the view and the operation", out)
	}
	if strings.Contains(out, "raw wrapped detail") {
		t.Errorf("the log %q holds the wrapped error: only LogText goes in the log", out)
	}
}

// The sentence of the footer never holds the cause: the cause is the log's.
func TestTheFooterSentenceNeverHoldsTheCause(t *testing.T) {
	err := cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "the tool said: boom", nil)
	m := loaded(t, threeClusters()...)
	next := feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: err})
	if strings.Contains(next.footer.Text(), "boom") {
		t.Errorf("the footer %q holds the tool's words", next.footer.Text())
	}
}

func TestACancelledListSaysNothing(t *testing.T) {
	logged := capturedLog(t)
	m := loaded(t, threeClusters()...)
	before := m.Render()

	next, cmd := step(t, m, ClustersListedMsg{Seq: m.listSeq, Err: context.Canceled})

	if next.footer.IsSet() || cmd != nil {
		t.Errorf("a cancelled read said %q (Cmd %v): a cancellation is no failure", next.footer.Text(), cmd != nil)
	}
	if next.Render() != before {
		t.Error("a cancelled read changed the rows")
	}
	if logged.Len() != 0 {
		t.Errorf("a cancelled read was logged: %q", logged.String())
	}
	if next.engineDown.Active() {
		t.Error("a cancelled read put the engine down")
	}
}

// A read that succeeds ends the state of a failure and drops the message of an older one.
func TestAListThatSucceedsAfterAFailureShowsTheRows(t *testing.T) {
	m := loaded(t, threeClusters()...)
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: cluster.NewError(cluster.ClassToolNotFound, cluster.OpList, cluster.Name{}, "", nil)})
	m, _ = step(t, m, answerOf(fakeBackend(), prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: threeClusters()[:1]})
	if got := len(m.table.Items()); got != 1 {
		t.Errorf("%d rows, want the 1 of the last read", got)
	}
}

// ── V11: an untested version says it once, as an Info with its timer ─────────

func TestAnUntestedVersionSaysItOnce(t *testing.T) {
	m := newModel(t)

	m, cmd := step(t, m, answerOf(fakeBackend(clusterOf("dev", 3, 0)), prereqWithVersion(untestedVersion)))

	if m.footer.Text() != cluster.NoticeVersionUntested || m.footer.Level() != components.LevelInfo {
		t.Errorf("the footer message is %q at level %v, want %q at Info", m.footer.Text(), m.footer.Level(), cluster.NoticeVersionUntested)
	}
	// Nothing is refused for it: the read starts.
	if !m.listing || m.listSeq != 1 {
		t.Errorf("listing = %v, listSeq = %d: an untested version blocks nothing (D14)", m.listing, m.listSeq)
	}
	// The Cmd is run once (a tea.Tick can only be waited for once): it holds the read and the expiry.
	m, msgs := run(t, m, cmd)
	if !slices.ContainsFunc(msgs, func(msg tea.Msg) bool { _, ok := msg.(ClustersListedMsg); return ok }) {
		t.Errorf("no read in %v", msgs)
	}
	if !slices.ContainsFunc(msgs, func(msg tea.Msg) bool { _, ok := msg.(components.ClearFooterMsg); return ok }) {
		t.Errorf("no expiry of the message in %v: it is timed (V11)", msgs)
	}

	// When the timer fires the message goes (run fed the expiry back), and the Info stays in the status line
	// while the table has nothing else to say.
	if m.footer.IsSet() {
		t.Errorf("the message %q is still there after its timer", m.footer.Text())
	}
}

func TestTheInfoOfAnUntestedVersionIsInTheStatusLineOfAnEmptyTable(t *testing.T) {
	m := loadedWith(t, newModel(t), prereqWithVersion(untestedVersion))
	m = clearMessage(t, m)
	if got := footerLine(m); !strings.Contains(got, cluster.NoticeVersionUntested) {
		t.Errorf("the footer says %q, want %q", got, cluster.NoticeVersionUntested)
	}
	if st := m.status(); st.Level != components.LevelInfo {
		t.Errorf("level = %v, want Info", st.Level)
	}
}

// ── The loading dot ──────────────────────────────────────────────────────────

func TestTheLoadingDotShowsWhileTheTableIsEmpty(t *testing.T) {
	m := newModel(t)
	for name, state := range map[string]Model{
		"before the answer": m,
		"while the read is in flight": func() Model {
			s, _ := step(t, m, answerOf(fakeBackend(), prereqOK()))
			return s
		}(),
	} {
		st := state.status()
		if !st.Activity || !strings.Contains(footerLine(state), "Loading clusters...") {
			t.Errorf("%s: the footer says %q (Activity %v), want Loading clusters... with the dot", name, footerLine(state), st.Activity)
		}
		if !state.WantsBlink() {
			t.Errorf("%s: WantsBlink() is false: the dot would stay fixed", name)
		}
	}

	// When the read ends with nothing, there is nothing to load.
	done := loadedWith(t, m, prereqOK())
	if done.WantsBlink() || done.status().Activity {
		t.Error("the dot is still on after the read ended")
	}

	// A read with rows on screen (a ctrl+r) keeps the rows and the row's own line: no dot.
	refreshing := loaded(t, threeClusters()...)
	refreshing, _ = step(t, refreshing, answerOf(fakeBackend(), prereqOK()))
	if refreshing.WantsBlink() {
		t.Error("a refresh with rows on screen shows the loading dot: the load of an EMPTY table only")
	}
}

func TestTheFrameSetsThePhaseOfTheFooterAndOfTheTable(t *testing.T) {
	m := newModel(t)
	m = feed(t, m, jobs.FrameMsg{Blink: false})
	if m.table.BlinkPhase() {
		t.Error("the table is still on the lit phase")
	}
	if got := footerLine(m); !strings.Contains(got, "○ Loading clusters...") {
		t.Errorf("the footer says %q, want the hollow dot of the off phase", got)
	}
	m, cmd := step(t, m, jobs.FrameMsg{Blink: true})
	if !m.table.BlinkPhase() {
		t.Error("the table did not take the lit phase")
	}
	if got := footerLine(m); !strings.Contains(got, "● Loading clusters...") {
		t.Errorf("the footer says %q, want the lit dot", got)
	}
	if cmd != nil {
		t.Error("a frame returned a Cmd: the router owns the chain")
	}
}
