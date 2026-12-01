package clusters

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a (DEVDESK-883), step A3: the two things a creation and a deletion share, extracted from
// create_run.go WITHOUT changing the behaviour of the creation (the tests of create_run_test.go stay green
// unchanged): waiting for the cluster lane without keeping it when the wait ended first, and turning a panic
// of the backend into a failed outcome.
//
//	func acquireLane(ctx context.Context, lane *cluster.Lane) (release func(), err error)
//	func recoverOperation(op cluster.Operation, name cluster.Name, msg *tea.Msg, failed func(error) tea.Msg)

// raceContext is a context that is alive for its first Err() (the one Lane.Acquire makes at the door) and
// ended for every later one: the grant of the lane raced the end of the wait.
type raceContext struct {
	context.Context
	calls atomic.Int32
}

func (c *raceContext) Err() error {
	if c.calls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func TestAcquireLaneGrantsAFreeLane(t *testing.T) {
	lane := cluster.NewLane()
	release, err := acquireLane(context.Background(), lane)
	if err != nil || release == nil {
		t.Fatalf("acquireLane on a free lane = %v, %v", release != nil, err)
	}
	if got, err := lane.Acquire(withShortDeadline(t)); err == nil {
		got()
		t.Error("the lane is free while acquireLane holds it")
	}
	release()
	release() // acts once
	next, err := lane.Acquire(withShortDeadline(t))
	if err != nil {
		t.Fatalf("the lane is still held after release: %v", err)
	}
	next()
}

func withShortDeadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func TestAcquireLaneTakesNothingWhenTheWaitEndedFirst(t *testing.T) {
	lane := cluster.NewLane()
	holder, err := lane.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		release, err := acquireLane(ctx, lane)
		if release != nil {
			release()
		}
		done <- err
	}()
	time.Sleep(20 * time.Millisecond) // lets it queue; the outcome is the same if it has not yet
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(chainBound):
		t.Fatal("acquireLane kept waiting after its context ended")
	}
	holder()
	next, err := lane.Acquire(withShortDeadline(t))
	if err != nil {
		t.Fatalf("the cancelled wait took the lane: %v", err)
	}
	next()
}

// The grant arrives and the context ends in the same instant: the lane is given back and the caller is told
// the wait failed. Without it, a deletion cancelled from :jobs at the wrong moment would hold the lane for
// the life of the process.
func TestAGrantThatRacesTheCancellationIsGivenBack(t *testing.T) {
	lane := cluster.NewLane()
	ctx := &raceContext{Context: context.Background()}

	release, err := acquireLane(ctx, lane)

	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("acquireLane = %v, want the cancellation", err)
	}
	if release != nil {
		t.Error("a release function came back with an error: the caller would run it twice")
	}
	next, err := lane.Acquire(withShortDeadline(t))
	if err != nil {
		t.Fatalf("the lane stayed held by a wait that failed: %v", err)
	}
	next()
}

// ── recoverOperation ─────────────────────────────────────────────────────────

type recoveredMsg struct{ err error }

func recovered(err error) tea.Msg { return recoveredMsg{err: err} }

// panicking runs a function that panics under recoverOperation. The outer recover keeps a missing or
// broken recoverOperation from taking the whole test binary down: the test then fails on what it saw.
func panicking(op cluster.Operation, name cluster.Name, value any) (msg tea.Msg) {
	func() {
		defer func() { _ = recover() }()
		defer recoverOperation(op, name, &msg, recovered)
		panic(value)
	}()
	return msg
}

func TestAPanicBecomesTheFailedOutcomeOfItsOperation(t *testing.T) {
	dev := existingName(t, "dev")
	for _, tc := range []struct {
		op      cluster.Operation
		wantLog string
		wantCau string
	}{
		{cluster.OpDelete, "ERROR [ui/clusters] delete dev: panic: ", "the deletion stopped unexpectedly"},
		{cluster.OpCreate, "ERROR [ui/clusters] create dev: panic: ", "the creation stopped unexpectedly"},
	} {
		t.Run(string(tc.op), func(t *testing.T) {
			logged := capturedLog(t)

			msg := panicking(tc.op, dev, "boom")

			got, ok := msg.(recoveredMsg)
			if !ok {
				t.Fatalf("the outcome is %T, want what failed built", msg)
			}
			var classified *cluster.Error
			if !errors.As(got.err, &classified) || classified.Class != cluster.ClassUnknown || classified.Op != tc.op || classified.Name != dev {
				t.Fatalf("err = %v, want a failure of class unknown on %s of dev", got.err, tc.op)
			}
			if text := cluster.LogText(got.err); !strings.Contains(text, tc.wantCau) {
				t.Errorf("LogText = %q, want the cause %q", text, tc.wantCau)
			}
			if text := cluster.UserMessage(got.err); text != cluster.MsgFailed {
				t.Errorf("UserMessage = %q, want %q: the panic is for the log", text, cluster.MsgFailed)
			}
			if log := logged.String(); !strings.Contains(log, tc.wantLog+"boom") || !strings.Contains(log, "goroutine") {
				t.Errorf("log = %q, want %q and the stack", log, tc.wantLog+"boom")
			}
		})
	}
}

func TestNoPanicLeavesTheOutcomeAlone(t *testing.T) {
	var msg tea.Msg = "already settled"
	func() {
		defer recoverOperation(cluster.OpDelete, existingName(t, "dev"), &msg, recovered)
	}()
	if msg != "already settled" {
		t.Errorf("a call that did not panic changed the outcome to %v", msg)
	}
}

// What a panic carries is untrusted text (a value built from the tool's output): the log line drops its
// control characters and escape sequences.
func TestThePanicValueIsRedactedInTheLog(t *testing.T) {
	logged := capturedLog(t)

	panicking(cluster.OpDelete, existingName(t, "dev"), "line one\x1b[2Jred\x07 https://user:hunter2@host.example/x")

	log := logged.String()
	if strings.ContainsAny(log, "\x1b\x07") {
		t.Errorf("a control character of the panic value reached the log: %q", log)
	}
	if strings.Contains(log, "hunter2") {
		t.Errorf("a credential in the panic value reached the log: %q", log)
	}
}

// ── The creation uses the same two helpers, and behaves as it did ────────────

// What the extraction must not change: the wait of a creation gives the lane back when the grant raced the
// cancellation, and a panic of Create ends the item with a failure. The tests of create_run_test.go predate
// the extraction and did not pin these two (they accept either outcome of a panic).

func TestACreationGrantThatRacesTheCancellationIsGivenBack(t *testing.T) {
	useLane(t)
	cmd := waitForLaneCmd(&raceContext{Context: context.Background()}, ctxName, confirmedFor(t, fakeBackend(), "dev", profileFor("dev")))

	msg := testutil.Msg(cmd)

	created, ok := msg.(ClusterCreatedMsg)
	if !ok || !errors.Is(created.Err, context.Canceled) {
		t.Fatalf("the wait answered %+v, want the cancellation of the creation", msg)
	}
	if !laneIsFree(t) {
		t.Error("the lane stayed held by a creation whose wait failed")
	}
}

func TestADeletionGrantThatRacesTheCancellationIsGivenBack(t *testing.T) {
	useLane(t)
	cmd := waitForLaneToDeleteCmd(&raceContext{Context: context.Background()}, ctxName, confirmedDeletionFor(t, fakeBackend(), "dev"))

	msg := testutil.Msg(cmd)

	deleted, ok := msg.(ClusterDeletedMsg)
	if !ok || !errors.Is(deleted.Err, context.Canceled) {
		t.Fatalf("the wait answered %+v, want the cancellation of the deletion", msg)
	}
	if !laneIsFree(t) {
		t.Error("the lane stayed held by a deletion whose wait failed")
	}
}

// creationPanicker is a backend whose Create panics.
type creationPanicker struct{ *clustertest.Fake }

func (creationPanicker) Create(context.Context, cluster.Request, func(cluster.Step)) error {
	panic("boom\x1b[31mred")
}

func TestAPanicOfTheBackendEndsTheCreation(t *testing.T) {
	useLane(t)
	isolateHome(t)
	logged := capturedLog(t)
	b := creationPanicker{fakeBackend()}
	_, start := startOf(t, newModel(t), confirmedFor(t, b, "dev", profileFor("dev")))

	created := createdBy(t, startedBy(t, start))

	var classified *cluster.Error
	if !errors.As(created.Err, &classified) || classified.Class != cluster.ClassUnknown || classified.Op != cluster.OpCreate {
		t.Fatalf("Err = %v, want a failure of class unknown on a creation", created.Err)
	}
	if created.Name != mustParse("dev") || created.Context != ctxName {
		t.Errorf("outcome = %q in %q, want dev in %s: the item must be settled", created.Name, created.Context, ctxName)
	}
	if got := cluster.LogText(created.Err); !strings.Contains(got, "the creation stopped unexpectedly") {
		t.Errorf("LogText = %q, want the cause named for the log", got)
	}
	if got := cluster.UserMessage(created.Err); got != cluster.MsgFailed {
		t.Errorf("UserMessage = %q, want %q", got, cluster.MsgFailed)
	}
	if !laneIsFree(t) {
		t.Error("a panic in Create left the lane held")
	}
	if log := logged.String(); !strings.Contains(log, "ERROR [ui/clusters] create dev: panic: boom") || !strings.Contains(log, "goroutine") || strings.ContainsRune(log, 0x1b) {
		t.Errorf("log = %q, want the panic, its stack and no raw escape", log)
	}
}
