package clusters

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a1 (DEVDESK-882), step A5: helpers of the tests that cancel a creation. What the view package must
// provide for them to compile (internal/ui/clusters):
//
//	var createContext = func(parent context.Context) (context.Context, context.CancelFunc) // parent = the queue
//	type ClusterCreateStartedMsg: Transition().Cancel is the cancel of the queue
//	type ClusterCreatedMsg struct {
//		Name cluster.Name; Context string; Err error
//		Started bool   // Create was called: the item was running when it ended
//		Undone  bool   // a compensating delete ran
//		UndoErr error  // its outcome; nil when it removed everything
//	}
//	compensate.go: func compensateCreation(c confirmedCreation, kubeconfig string) error  (one Backend.Delete)

// spyBackend is the fake with a window on what the chain gives its two calls.
type spyBackend struct {
	*clustertest.Fake

	mu sync.Mutex
	// createCtx and deleteCtx are the contexts Create and Delete received.
	createCtx, deleteCtx context.Context
	// deleteErrAtReturn is deleteCtx.Err() as Delete was about to return (after any HoldDelete).
	deleteErrAtReturn error
	// afterCreate runs once the fake's Create has returned, before the spy returns.
	afterCreate func()
	// deletePanics makes Delete panic.
	deletePanics bool
}

func newSpy() *spyBackend { return &spyBackend{Fake: fakeBackend()} }

func (s *spyBackend) Create(ctx context.Context, req cluster.Request, progress func(cluster.Step)) error {
	s.mu.Lock()
	s.createCtx = ctx
	s.mu.Unlock()
	err := s.Fake.Create(ctx, req, progress)
	if s.afterCreate != nil {
		s.afterCreate()
	}
	return err
}

func (s *spyBackend) Delete(ctx context.Context, name cluster.Name, kubeconfig string) error {
	s.mu.Lock()
	s.deleteCtx = ctx
	s.mu.Unlock()
	if s.deletePanics {
		panic("boom in the compensation")
	}
	err := s.Fake.Delete(ctx, name, kubeconfig)
	s.mu.Lock()
	s.deleteErrAtReturn = ctx.Err()
	s.mu.Unlock()
	return err
}

func (s *spyBackend) createContext() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createCtx
}

func (s *spyBackend) deleteContext() (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteCtx, s.deleteErrAtReturn
}

// liveCreation is a creation whose Next runs in a goroutine, so a test can act while it is inside Create
// (held by Fake.HoldCreate) or inside Delete (held by Fake.HoldDelete).
type liveCreation struct {
	start   jobs.StartMsg
	started ClusterCreateStartedMsg
	done    chan ClusterCreatedMsg
}

const liveBound = 2 * time.Second

// beginCreation (the home must be isolated by the caller: the compensation's path is read from it) registers a creation of name on b, takes the lane and runs the creation in a goroutine.
func beginCreation(t *testing.T, b cluster.Backend, name string) *liveCreation {
	t.Helper()
	return beginCreationOn(t, modelAtHome(t), b, name)
}

// beginCreationOn is beginCreation on a model the test built itself: building a model neutralises the
// proxy seam (modelWithConfig), so a test that wants a proxy builds the model first, then sets the proxy.
func beginCreationOn(t *testing.T, m Model, b cluster.Backend, name string) *liveCreation {
	t.Helper()
	_, start := startOf(t, m, confirmedFor(t, b, name, profileFor(name)))
	started := startedBy(t, start)
	live := &liveCreation{start: start, started: started, done: make(chan ClusterCreatedMsg, 1)}
	go func() {
		created, _ := testutil.Msg(started.Next()).(ClusterCreatedMsg)
		live.done <- created
	}()
	return live
}

// insideCreate waits until the backend is inside Create.
func insideCreate(t *testing.T, f *clustertest.Fake) {
	t.Helper()
	select {
	case <-f.CreateStarted():
	case <-time.After(liveBound):
		t.Fatal("the creation never reached Create")
	}
}

// insideDelete waits until the backend is inside Delete.
func insideDelete(t *testing.T, f *clustertest.Fake) cluster.Name {
	t.Helper()
	select {
	case n := <-f.DeleteStarted():
		return n
	case <-time.After(liveBound):
		t.Fatal("the compensation never reached Delete")
	}
	return cluster.Name{}
}

// outcome waits for the end of the creation, lane included.
func (l *liveCreation) outcome(t *testing.T) ClusterCreatedMsg {
	t.Helper()
	select {
	case created := <-l.done:
		return created
	case <-time.After(liveBound):
		t.Fatal("the creation never ended")
	}
	return ClusterCreatedMsg{}
}

// deliver gives an outcome of the context "ctx" (what startedBy stamps) to a view of the context given, and
// returns the model after the Cmd it answered with, whose list read was delivered, and the messages that
// Cmd produced.
func deliver(t *testing.T, m Model, viewContext string, created ClusterCreatedMsg) (Model, []any) {
	t.Helper()
	useRelistAfter(t, time.Millisecond) // the delayed read is run by testutil.Msgs: it would sleep for 30 s
	m = feed(t, m, jobs.ChangedMsg{Context: viewContext})
	m, cmd := step(t, m, created)
	var out []any
	for _, msg := range testutil.Msgs(cmd) {
		out = append(out, msg)
		if listed, ok := msg.(ClustersListedMsg); ok {
			m = feed(t, m, listed)
		}
	}
	return m, out
}
