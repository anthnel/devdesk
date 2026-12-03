package clusters

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64b (DEVDESK-882): the compensation of a cancelled creation is VERIFIED under the lane.
//
// The measurement of 2026-12-03 (docs/measurements/2026-12-03-cluster-cancel.md, sections 2 to 4): on Docker,
// when the tool is killed before the node container exists (up to about 4 s after it started), the
// compensating `delete` exits 0 having removed nothing, and the node appears 0.4 to 3.8 s AFTER it, made by
// the engine client the dead tool left behind (alive up to 5.2 s). From 5 s on the delete finds the node.
// So a delete that exits 0 does not prove the cluster is gone: the compensation waits, reads the list, and
// deletes again when the name is still listed.
//
// These tests hold compensateCreation to this, in the same goroutine as Create and before the lane is given
// back, on a context of its own (deleteContext(), never the queue's), with ONE call site of Backend.Delete:
//
//	attempt 1: Delete(name, kubeconfig); settleWait(ctx, compensationSettle); List
//	  - the name is not listed                       -> clean (Undone, no UndoErr): ONE delete in all
//	  - the name is listed, attempts are left        -> attempt 2: Delete (the same path), List (no second settle)
//	  - the name is still listed after the last one  -> UndoErr, ClassUnknown, cause "nodes appeared after the
//	                                                    compensation" (LogText only)
//	  - the settle or the List fails or expires      -> UndoErr, cause "could not verify" (never "clean")
//
// compensationSettle (10 s) and compensationAttempts (2) are the measured values, and settleWait is the seam
// a test replaces so that nothing really sleeps (SwapSettleWaitForTest is its exported form, for the router's
// tests). Undone keeps its meaning of OC-64a1 ("a compensating delete ran"; ClusterCreatedMsg.Transition
// reads Undone && UndoErr != nil as `failed` with cluster.MsgCancelLeftover): a verification that fails is
// Undone with an UndoErr, which is what makes the run read `cancelled, partial`. The clean bill is
// Undone && UndoErr == nil and it means the name is not listed. Nothing is verified when the compensation
// itself failed (UndoErr already set after the first Delete) nor when nothing was compensated (deadline,
// clean failure, a cancel before the tool started or while waiting for the lane, a creation that succeeded
// and was not cancelled). clustertest.Fake.ReappearAfterDelete models the late node.

// ── A backend that journals the order of what the compensation does ─────────

// orderSpy journals create, delete, settle and list in the order they happen, with the context each got.
type orderSpy struct {
	*clustertest.Fake

	mu      sync.Mutex
	events  []string
	counts  map[string]int
	seen    map[string][]seenCall
	settles []time.Duration
	// gate runs at the start of each event, with the number of that kind (1 for the first delete...), and
	// may block: a test holds the compensation at a precise point to prove the lane.
	gate func(event string, n int, ctx context.Context)
	// listFn, when set, answers a list call (n from 1) instead of the fake: a non-nil error fails it.
	listFn func(ctx context.Context, n int) error
	// listPanics makes List panic.
	listPanics bool
	// settleErr is what the replaced settle returns.
	settleErr error
	// afterCreate runs once the fake's Create has returned, before the spy returns.
	afterCreate func()
}

// seenCall is what a context looked like when the call began.
type seenCall struct {
	errAtCall  error
	hasDeadine bool
	left       time.Duration
}

func newOrderSpy() *orderSpy {
	return &orderSpy{Fake: fakeBackend(), counts: map[string]int{}, seen: map[string][]seenCall{}}
}

// record journals an event and returns its number among the events of its kind.
func (s *orderSpy) record(event string, ctx context.Context) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	s.counts[event]++
	call := seenCall{}
	if ctx != nil {
		call.errAtCall = ctx.Err()
		if deadline, ok := ctx.Deadline(); ok {
			call.hasDeadine, call.left = true, time.Until(deadline)
		}
	}
	s.seen[event] = append(s.seen[event], call)
	return s.counts[event]
}

func (s *orderSpy) journal() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

func (s *orderSpy) count(event string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[event]
}

func (s *orderSpy) enter(event string, ctx context.Context) int {
	n := s.record(event, ctx)
	if s.gate != nil {
		s.gate(event, n, ctx)
	}
	return n
}

func (s *orderSpy) Create(ctx context.Context, req cluster.Request, progress func(cluster.Step)) error {
	s.record("create", ctx)
	err := s.Fake.Create(ctx, req, progress)
	if s.afterCreate != nil {
		s.afterCreate()
	}
	return err
}

func (s *orderSpy) Delete(ctx context.Context, name cluster.Name, kubeconfig string) error {
	s.enter("delete", ctx)
	return s.Fake.Delete(ctx, name, kubeconfig)
}

func (s *orderSpy) List(ctx context.Context) ([]cluster.Cluster, error) {
	n := s.enter("list", ctx)
	if s.listPanics {
		panic("boom in the verification read")
	}
	if s.listFn != nil {
		if err := s.listFn(ctx, n); err != nil {
			return nil, err
		}
	}
	return s.Fake.List(ctx)
}

// listedNow reads the fake directly: it is not an event of the compensation.
func (s *orderSpy) listedNow(t *testing.T) []string {
	t.Helper()
	listed, err := s.Fake.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range listed {
		out = append(out, c.Name)
	}
	return out
}

// useSettleWait replaces the settle seam for the test.
func useSettleWait(t *testing.T, f func(ctx context.Context, d time.Duration) error) {
	t.Helper()
	previous := settleWait
	settleWait = f
	t.Cleanup(func() { settleWait = previous })
}

// settleThrough replaces the settle by one that journals on the spy and returns at once.
func settleThrough(t *testing.T, s *orderSpy) {
	t.Helper()
	useSettleWait(t, func(ctx context.Context, d time.Duration) error {
		s.enter("settle", ctx)
		s.mu.Lock()
		s.settles = append(s.settles, d)
		s.mu.Unlock()
		return s.settleErr
	})
}

// verified builds the scene every test starts from: its own lane, a home of its own, a spy whose settle is
// a journal entry. The home is returned because the dedicated path is read from it.
func verified(t *testing.T) (home string, spy *orderSpy) {
	t.Helper()
	useLane(t)
	home = isolateHome(t)
	spy = newOrderSpy()
	settleThrough(t, spy)
	return home, spy
}

// cancelledAndVerified starts a creation of dev on spy, presses K once the tool runs, and returns its outcome.
func cancelledAndVerified(t *testing.T, spy *orderSpy) ClusterCreatedMsg {
	t.Helper()
	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)
	live.started.Transition().Cancel()
	return live.outcome(t)
}

var (
	// the common case: the node was there, the delete removed it, the list confirms.
	verifiedOnce = []string{"create", "delete", "settle", "list"}
	// the late node: the first delete found nothing or too early, the second one removes it.
	verifiedTwice = []string{"create", "delete", "settle", "list", "delete", "list"}
)

func assertJournal(t *testing.T, spy *orderSpy, want []string) {
	t.Helper()
	if got := spy.journal(); !slices.Equal(got, want) {
		t.Errorf("the backend saw %v, want %v", got, want)
	}
}

func assertClean(t *testing.T, spy *orderSpy, created ClusterCreatedMsg) {
	t.Helper()
	if !created.Started || !created.Undone || created.UndoErr != nil {
		t.Errorf("outcome Started=%v Undone=%v UndoErr=%v, want started, undone and no error", created.Started, created.Undone, created.UndoErr)
	}
	if got := spy.listedNow(t); len(got) != 0 {
		t.Errorf("the backend still lists %v although the compensation says it removed everything", got)
	}
	if tr := created.Transition(); tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail {
		t.Errorf("Transition = %s %q, want skipped with the cancelled detail", tr.State, tr.Detail)
	}
}

// assertLeftover checks a compensation that could not be proved: failed, with the sentence that says what may
// be left and where to finish, and a cause that stays in the log.
func assertLeftover(t *testing.T, created ClusterCreatedMsg) {
	t.Helper()
	if !created.Undone || created.UndoErr == nil {
		t.Fatalf("outcome Undone=%v UndoErr=%v, want a compensation that ran and could not be proved", created.Undone, created.UndoErr)
	}
	tr := created.Transition()
	if tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgCancelLeftover || tr.Target != "cluster:dev" {
		t.Errorf("Transition = %s %q on %q, want failed with %q (the run reads `cancelled, partial`)", tr.State, tr.Detail, tr.Target, cluster.MsgCancelLeftover)
	}
	for _, text := range []string{created.UndoErr.Error(), cluster.UserMessage(created.UndoErr)} {
		if strings.Contains(strings.ToLower(text), "kind") {
			t.Errorf("a sentence names the cluster tool (G10): %q", text)
		}
	}
}

// ── The common case: one delete, a settle, a read ────────────────────────────

func TestACompensationThatRemovedEverythingDeletesOnceAndReadsTheListAfterTheSettle(t *testing.T) {
	_, spy := verified(t)

	created := cancelledAndVerified(t, spy)

	assertJournal(t, spy, verifiedOnce)
	assertClean(t, spy, created)
	if got := spy.DeleteCalls(); got != 1 {
		t.Errorf("Delete was called %d times, want ONE when the name is not listed after the settle", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after the verification")
	}
}

// ── The late node (E8): a second delete ──────────────────────────────────────

func TestANodeThatAppearsAfterTheCompensationIsDeletedAgain(t *testing.T) {
	home, spy := verified(t)
	homeCalls := useHome(t, home, nil)
	spy.ReappearAfterDelete = 1

	created := cancelledAndVerified(t, spy)

	assertJournal(t, spy, verifiedTwice)
	assertClean(t, spy, created)
	if got := spy.DeleteCalls(); got != 2 {
		t.Errorf("Delete was called %d times, want 2: the late node is deleted by the second attempt", got)
	}
	if !cluster.Interrupted(created.Err) || !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want the interruption the backend reported, unchanged by the verification", created.Err)
	}
	// Both deletes carry the dedicated path the creation computed, once.
	want, err := cluster.KubeconfigPath(home, mustParse("dev"))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range spy.Calls() {
		if c.Op == cluster.OpDelete {
			paths = append(paths, c.Kubeconfig)
		}
	}
	if len(paths) != 2 || paths[0] != want || paths[1] != want || want != filepath.Join(home, ".kube", "devdesk-dev.yaml") {
		t.Errorf("the deletes were given %v, want the same dedicated path twice: %q", paths, want)
	}
	if *homeCalls != 1 {
		t.Errorf("the home directory was asked %d times, want once: the path is computed by runCreationCmd and reused", *homeCalls)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after the second attempt")
	}
}

// ── A creation that succeeded after the cancel is verified too ──────────────

// Create returned nil while the queue was already cancelled: the cluster is complete and the user asked to
// stop, so it is compensated, and that compensation is verified like the one of an interruption.
func TestACreationThatSucceededAfterTheCancelIsVerifiedToo(t *testing.T) {
	_, spy := verified(t)
	spy.ReappearAfterDelete = 1
	_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))
	spy.afterCreate = start.Cancel // the cancel lands just as the tool returns

	created := createdBy(t, startedBy(t, start))

	assertJournal(t, spy, verifiedTwice)
	assertClean(t, spy, created)
	if !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled: the creation succeeded but the user had stopped it", created.Err)
	}
	if got := spy.DeleteCalls(); got != 2 {
		t.Errorf("Delete was called %d times, want 2: the late node is deleted by the second attempt", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after the verification")
	}
}

// ── Gives up after two attempts ──────────────────────────────────────────────

func TestTheCompensationGivesUpAfterTwoAttempts(t *testing.T) {
	_, spy := verified(t)
	logs := capturedLog(t)
	spy.ReappearAfterDelete = 5 // the node comes back after every delete: no bound in the code would end

	created := cancelledAndVerified(t, spy)

	assertJournal(t, spy, verifiedTwice)
	assertLeftover(t, created)
	if got := spy.DeleteCalls(); got != compensationAttempts {
		t.Errorf("Delete was called %d times, want %d (compensationAttempts) and no more", got, compensationAttempts)
	}
	if got := cluster.ClassOf(created.UndoErr); got != cluster.ClassUnknown {
		t.Errorf("UndoErr class = %v, want ClassUnknown", got)
	}
	const cause = "nodes appeared after the compensation"
	if got := cluster.LogText(created.UndoErr); !strings.Contains(got, cause) {
		t.Errorf("LogText = %q, want the cause %q", got, cause)
	}
	for _, text := range []string{created.UndoErr.Error(), cluster.UserMessage(created.UndoErr)} {
		if strings.Contains(text, cause) {
			t.Errorf("a fixed sentence carries the cause: %q (the cause is for the log)", text)
		}
	}
	if want := "ERROR [ui/clusters] cancel dev: compensation: " + cluster.LogText(created.UndoErr); !strings.Contains(logs.String(), want) {
		t.Errorf("the journal lacks %q:\n%s", want, logs.String())
	}
	if got := spy.listedNow(t); !slices.Equal(got, []string{"dev"}) {
		t.Errorf("the backend lists %v, want the late node still there: what the user finishes with D", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after the verification gave up")
	}
}

// The clean bill is the proof the name is gone: Undone && no UndoErr is never said for a listed name, however
// many times it reappears.
func TestTheTotalOfCallsIsBounded(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reappear  int
		listFails bool
		wantClean bool
	}{
		{"it never reappears", 0, false, true},
		{"it reappears once", 1, false, true},
		{"it reappears twice", 2, false, false},
		{"it always reappears", 9, false, false},
		{"the read always fails", 0, true, false},
		{"the read always fails and the node reappears", 9, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, spy := verified(t)
			spy.ReappearAfterDelete = tc.reappear
			if tc.listFails {
				spy.listFn = func(context.Context, int) error {
					return cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "the read failed", nil)
				}
			}

			created := cancelledAndVerified(t, spy)

			if got := spy.count("delete"); got > compensationAttempts {
				t.Errorf("%d deletes, want at most %d", got, compensationAttempts)
			}
			if got := spy.count("list"); got > compensationAttempts {
				t.Errorf("%d reads of the list, want at most %d", got, compensationAttempts)
			}
			if got := spy.count("settle"); got < 1 || got > compensationAttempts {
				t.Errorf("%d settles, want between 1 and %d", got, compensationAttempts)
			}
			if clean := created.Undone && created.UndoErr == nil; clean != tc.wantClean {
				t.Errorf("clean = %v (Undone=%v UndoErr=%v), want %v", clean, created.Undone, created.UndoErr, tc.wantClean)
			}
			if created.Undone && created.UndoErr == nil {
				if got := spy.listedNow(t); len(got) != 0 {
					t.Errorf("a clean bill was given while the backend lists %v", got)
				}
			}
			if !laneIsFree(t) {
				t.Error("the lane is held")
			}
		})
	}
}

// ── The settle is a seam ─────────────────────────────────────────────────────

func TestTheSettleWaitIsASeam(t *testing.T) {
	if compensationSettle != 10*time.Second {
		t.Errorf("compensationSettle = %v, want 10s: the measured maximum is 3.8 s after the delete and the orphan client lives up to 5.2 s (docs/measurements/2026-12-03-cluster-cancel.md, section 4)", compensationSettle)
	}
	if compensationAttempts != 2 {
		t.Errorf("compensationAttempts = %d, want 2: one orphan process exits once, a third pass would find nothing", compensationAttempts)
	}
	if got, want := reflect.ValueOf(productionSettleWait).Pointer(), reflect.ValueOf(waitSettle).Pointer(); got != want {
		t.Error("the production value of settleWait is not waitSettle: the seam must default to the real wait")
	}

	_, spy := verified(t)
	started := time.Now()
	created := cancelledAndVerified(t, spy)

	assertClean(t, spy, created)
	spy.mu.Lock()
	settles := slices.Clone(spy.settles)
	spy.mu.Unlock()
	if !slices.Equal(settles, []time.Duration{compensationSettle}) {
		t.Errorf("the settle was asked to wait %v, want exactly one wait of compensationSettle", settles)
	}
	if elapsed := time.Since(started); elapsed > compensationSettle/2 {
		t.Errorf("the scenario took %v: a test must never really wait (DEVDESK-958)", elapsed)
	}
}

func TestTheRealSettleWaitStopsWithItsContext(t *testing.T) {
	if err := waitSettle(context.Background(), time.Millisecond); err != nil {
		t.Errorf("a wait that ran to its end = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	err := waitSettle(ctx, time.Hour)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Errorf("a wait on a cancelled context = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("a wait on a cancelled context took %v, want it to return at once", elapsed)
	}

	short, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelShort()
	if err := waitSettle(short, time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a wait longer than its deadline = %v, want context.DeadlineExceeded", err)
	}
}

func TestTheExportedSwapReplacesAndRestoresTheSeam(t *testing.T) {
	var called time.Duration
	previous := SwapSettleWaitForTest(func(_ context.Context, d time.Duration) error { called = d; return nil })
	t.Cleanup(func() { SwapSettleWaitForTest(previous) })

	if err := settleWait(context.Background(), 3*time.Second); err != nil || called != 3*time.Second {
		t.Errorf("settleWait after the swap = (%v, called with %v), want the replacement", err, called)
	}
	if got := SwapSettleWaitForTest(previous); got == nil {
		t.Error("the swap returned no previous wait to restore")
	}
}

// ── The verification keeps the lane ──────────────────────────────────────────

func TestTheVerificationKeepsTheLane(t *testing.T) {
	for _, tc := range []struct {
		name     string
		event    string
		n        int
		reappear int
		want     []string
	}{
		{"while it settles", "settle", 1, 0, verifiedOnce},
		{"while it reads the list the first time", "list", 1, 0, verifiedOnce},
		{"while the second delete runs", "delete", 2, 1, verifiedTwice},
		{"while it reads the list the second time", "list", 2, 1, verifiedTwice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, spy := verified(t)
			spy.ReappearAfterDelete = tc.reappear
			reached, release := make(chan struct{}), make(chan struct{})
			var once, onceRelease sync.Once
			letGo := func() { onceRelease.Do(func() { close(release) }) }
			t.Cleanup(letGo)
			spy.gate = func(event string, n int, _ context.Context) {
				if event == tc.event && n == tc.n {
					once.Do(func() { close(reached) })
					<-release
				}
			}

			spy.InterruptLeaves = true
			spy.HoldCreate = make(chan struct{})
			live := beginCreation(t, spy, "dev")
			insideCreate(t, spy.Fake)
			live.started.Transition().Cancel()
			select {
			case <-reached:
			case <-time.After(liveBound):
				t.Fatalf("the compensation never reached %s number %d", tc.event, tc.n)
			}

			// Another operation waits for the lane behind the cancelled creation.
			_, startB := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev-2", profileFor("dev-2")))
			answerB := make(chan any, 1)
			go func() { answerB <- testutil.Msg(startB.Work("ctx")) }()

			select {
			case got := <-answerB:
				t.Fatalf("another operation got the lane (%T) %s: it could slip in between the cut and the clean-up", got, tc.name)
			case <-time.After(150 * time.Millisecond):
			}
			if !laneIsHeld(t) {
				t.Errorf("the lane is free %s", tc.name)
			}

			letGo()
			created := live.outcome(t)
			assertClean(t, spy, created)
			select {
			case got := <-answerB:
				started, ok := got.(ClusterCreateStartedMsg)
				if !ok {
					t.Fatalf("the waiting operation answered %T, want ClusterCreateStartedMsg", got)
				}
				if journal := spy.journal(); !slices.Equal(journal, tc.want) {
					t.Errorf("the lane changed hands after %v, want the whole verification %v first", journal, tc.want)
				}
				started.Abandon()
			case <-time.After(liveBound):
				t.Fatal("the lane was never given back after the verification")
			}
		})
	}
}

// ── A second K cuts nothing; the verification owes nothing to the queue ─────

func TestTheVerificationRunsOnContextsThatTheQueueDoesNotCut(t *testing.T) {
	_, spy := verified(t)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	spy.gate = func(event string, n int, ctx context.Context) {
		if event != "settle" {
			return
		}
		close(reached)
		<-release
		if err := ctx.Err(); err != nil {
			t.Errorf("the settle context ended with %v after a second K: the queue's cancel must cut nothing now", err)
		}
	}
	spy.ReappearAfterDelete = 1

	spy.InterruptLeaves = true
	spy.HoldCreate = make(chan struct{})
	live := beginCreation(t, spy, "dev")
	insideCreate(t, spy.Fake)
	live.started.Transition().Cancel()
	select {
	case <-reached:
	case <-time.After(liveBound):
		t.Fatal("the compensation never reached the settle")
	}
	// The user presses K again, and the registry cancels again: neither may reach the verification.
	live.started.Transition().Cancel()
	live.start.Cancel()
	once.Do(func() { close(release) })

	created := live.outcome(t)

	assertJournal(t, spy, verifiedTwice)
	assertClean(t, spy, created)
	spy.mu.Lock()
	defer spy.mu.Unlock()
	for _, event := range []string{"delete", "settle", "list"} {
		for i, call := range spy.seen[event] {
			if call.errAtCall != nil {
				t.Errorf("%s number %d began on an ended context (%v): the queue's cancellation reached it", event, i+1, call.errAtCall)
			}
			if !call.hasDeadine || call.left <= 0 || call.left > deleteTimeout {
				t.Errorf("%s number %d has a deadline of %v (set %v), want one within deleteTimeout: the verification is bounded", event, i+1, call.left, call.hasDeadine)
			}
		}
	}
}

// ── No compensation, no verification ─────────────────────────────────────────

func TestNothingIsVerifiedWhenNothingWasCompensated(t *testing.T) {
	t.Run("a deadline", func(t *testing.T) {
		_, spy := verified(t)
		useCreateContext(t, func(parent context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, 50*time.Millisecond)
		})
		spy.InterruptLeaves = true
		spy.HoldCreate = make(chan struct{})
		_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))

		created := createdBy(t, startedBy(t, start))

		if created.Undone || cluster.ClassOf(created.Err) != cluster.ClassTimeout {
			t.Errorf("outcome Undone=%v Err=%v, want a timeout that was not compensated", created.Undone, created.Err)
		}
		assertJournal(t, spy, []string{"create"})
	})

	t.Run("a creation that failed by itself", func(t *testing.T) {
		_, spy := verified(t)
		spy.CreateErr = cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, mustParse("dev"), "the tool failed", nil)
		_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))

		created := createdBy(t, startedBy(t, start))

		if created.Undone || created.Err == nil {
			t.Errorf("outcome Undone=%v Err=%v, want a failure that was not compensated", created.Undone, created.Err)
		}
		assertJournal(t, spy, []string{"create"})
	})

	t.Run("a creation that succeeded", func(t *testing.T) {
		_, spy := verified(t)
		_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))

		created := createdBy(t, startedBy(t, start))

		if created.Err != nil || created.Undone {
			t.Errorf("outcome Err=%v Undone=%v, want a creation that was kept", created.Err, created.Undone)
		}
		assertJournal(t, spy, []string{"create"})
	})

	t.Run("a cancel before the tool began (the bare cancellation)", func(t *testing.T) {
		_, spy := verified(t)
		spy.HoldCreate = make(chan struct{}) // no InterruptLeaves: the backend says nothing was made
		live := beginCreation(t, spy, "dev")
		insideCreate(t, spy.Fake)
		live.started.Transition().Cancel()

		created := live.outcome(t)

		if created.Undone || created.UndoErr != nil || !errors.Is(created.Err, context.Canceled) {
			t.Errorf("outcome Undone=%v UndoErr=%v Err=%v, want a bare cancellation, not compensated", created.Undone, created.UndoErr, created.Err)
		}
		assertJournal(t, spy, []string{"create"})
	})

	t.Run("a cancel while the creation waited for the lane", func(t *testing.T) {
		_, spy := verified(t)
		_, start := startOf(t, modelAtHome(t), confirmedFor(t, spy, "dev", profileFor("dev")))
		start.Cancel()

		created, _ := testutil.Msg(start.Work("ctx")).(ClusterCreatedMsg)

		if created.Started || created.Undone {
			t.Errorf("outcome Started=%v Undone=%v, want a creation that never started", created.Started, created.Undone)
		}
		assertJournal(t, spy, nil)
	})

	t.Run("the compensation itself failed", func(t *testing.T) {
		_, spy := verified(t)
		spy.DeleteErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), "the tool was slow", nil)

		created := cancelledAndVerified(t, spy)

		if !created.Undone || cluster.ClassOf(created.UndoErr) != cluster.ClassTimeout {
			t.Errorf("outcome Undone=%v UndoErr=%v, want the error of the delete, as the backend gave it", created.Undone, created.UndoErr)
		}
		// Nothing to verify: the first delete already said it failed, and a second one is not attempted.
		assertJournal(t, spy, []string{"create", "delete"})
		if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.MsgCancelLeftover {
			t.Errorf("Transition = %s %q, want failed with the leftover sentence", tr.State, tr.Detail)
		}
	})
}

// ── A verification that cannot be done is never a clean bill ────────────────

func TestAVerificationThatCannotBeDoneIsNeverACleanBill(t *testing.T) {
	t.Run("the read fails", func(t *testing.T) {
		_, spy := verified(t)
		logs := capturedLog(t)
		spy.listFn = func(context.Context, int) error {
			return cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "the engine did not answer", nil)
		}

		created := cancelledAndVerified(t, spy)

		assertLeftover(t, created)
		if got := cluster.LogText(created.UndoErr); !strings.Contains(got, "could not verify") {
			t.Errorf("LogText = %q, want the cause %q", got, "could not verify")
		}
		if want := "ERROR [ui/clusters] cancel dev: compensation: " + cluster.LogText(created.UndoErr); !strings.Contains(logs.String(), want) {
			t.Errorf("the journal lacks %q:\n%s", want, logs.String())
		}
		if got := spy.count("delete"); got < 1 || got > compensationAttempts {
			t.Errorf("%d deletes, want between 1 and %d", got, compensationAttempts)
		}
		if got := spy.count("list"); got < 1 || got > compensationAttempts {
			t.Errorf("%d reads, want between 1 and %d", got, compensationAttempts)
		}
		if !laneIsFree(t) {
			t.Error("the lane is held")
		}
	})

	t.Run("the read expires", func(t *testing.T) {
		_, spy := verified(t)
		useDeleteContext(t, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 200*time.Millisecond)
		})
		spy.listFn = func(ctx context.Context, _ int) error {
			<-ctx.Done() // a read that never answers: only the bound of the compensation ends it
			return cluster.NewError(cluster.ClassTimeout, cluster.OpList, cluster.Name{}, "", ctx.Err())
		}

		created := cancelledAndVerified(t, spy)

		assertLeftover(t, created)
		if !laneIsFree(t) {
			t.Error("the lane is held after a verification that expired")
		}
	})

	t.Run("the read panics", func(t *testing.T) {
		_, spy := verified(t)
		spy.listPanics = true

		created := cancelledAndVerified(t, spy)

		assertLeftover(t, created)
		if !laneIsFree(t) {
			t.Error("the lane is held after a panic of the backend")
		}
	})

	t.Run("the settle is cut", func(t *testing.T) {
		_, spy := verified(t)
		spy.settleErr = context.DeadlineExceeded

		created := cancelledAndVerified(t, spy)

		assertLeftover(t, created)
		if got := spy.count("delete"); got > compensationAttempts {
			t.Errorf("%d deletes, want at most %d", got, compensationAttempts)
		}
		if !laneIsFree(t) {
			t.Error("the lane is held")
		}
	})
}
