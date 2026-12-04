package kind

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b1 (DEVDESK-970), step 1.5: ended.go, the one answer to a context that ended, shared by
// the four methods (the contract of OC-59a, docs/architecture/clusters.md): answered BEFORE
// anything is validated, journaled or started, and the backend never compensates.
//
//	func endedError(ctx context.Context, op cluster.Operation, name cluster.Name) error // nil, Canceled, or *Error{ClassTimeout}

func TestEndedErrorOfALiveContextIsNil(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	for _, c := range []context.Context{context.Background(), ctx} {
		if err := endedError(c, cluster.OpList, cluster.Name{}); err != nil {
			t.Errorf("endedError of a live context = %v, want nil", err)
		}
	}
}

// A cancel is the caller's own decision: a bare context.Canceled, never a classified failure,
// so the view says "Cancelled" and not "failed".
func TestEndedErrorOfACancelIsABareCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := endedError(ctx, cluster.OpCreate, mustNewName(t, "dev"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("endedError = %v, want context.Canceled", err)
	}
	var classified *cluster.Error
	if errors.As(err, &classified) {
		t.Errorf("a cancel is classified as %q: it is not a failure of the tool", classified.Class)
	}
	if got := cluster.UserMessage(err); got != "" {
		t.Errorf("UserMessage = %q, want empty: the caller says Cancelled", got)
	}
}

// A deadline is a failure: ClassTimeout, wrapping DeadlineExceeded, with the operation and the
// name it was asked for, and a fixed text.
func TestEndedErrorOfAPassedDeadlineIsATimeout(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	dev := mustNewName(t, "dev")
	for _, op := range []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart} {
		err := endedError(ctx, op, dev)
		classified := wantClass(t, err, cluster.ClassTimeout, op)
		if classified.Name != dev {
			t.Errorf("%s: Name = %q, want %q", op, classified.Name, dev)
		}
		if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v must match ErrTimeout and wrap context.DeadlineExceeded", op, err)
		}
		// A deletion that ran out of time may have left nodes behind, a stop some nodes running and a start an API
		// server that did not answer: each has its own sentence.
		want := cluster.MsgTimeout
		switch op {
		case cluster.OpDelete:
			want = cluster.MsgDeleteTimeout
		case cluster.OpStop:
			want = cluster.MsgStopTimeout
		case cluster.OpStart:
			// endedError knows nothing of the wait for the API server: it is the deadline of the read of the nodes
			// or of the start of a container, which says the generic sentence (waitReady flags its own).
			want = cluster.MsgTimeout
		}
		if got := cluster.UserMessage(err); got != want {
			t.Errorf("%s: UserMessage = %q, want %q", op, got, want)
		}
		assertNeutral(t, err)
	}
}

func mustNewName(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
