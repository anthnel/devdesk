package clustertest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-70 (DEVDESK-888): the fake that stops and starts. What a view test needs to prove that a stop or a start
// goes through the cluster lane, runs once, and changes only the cluster it names.
//
// Needs, in internal/cluster/clustertest/stopping.go (a new file; the Fake stays no Stopper, the existing test
// of that is unchanged):
//
//	type PowerCall struct { Op cluster.Operation; Name string }
//	type Stopping struct {
//	    *Fake
//	    StopErr, StartErr   error         // returned after the call is validated and recorded; the nodes do not change
//	    HoldStop, HoldStart chan struct{} // when non-nil, the call waits after it recorded itself, for a receive
//	                                      // or for its context to end (like Fake.HoldCreate and Fake.HoldDelete)
//	}
//	func NewStopping(clusters ...cluster.Cluster) *Stopping // Caps: the Fake's plus OpStop and OpStart
//	func (s *Stopping) Stop(ctx, name) error  // nodes Running = false
//	func (s *Stopping) Start(ctx, name) error // nodes Running = true
//	func (s *Stopping) PowerCalls() []PowerCall // the journal of the calls that were valid, in order
//
// A call is journaled once its context, its name, its cluster and its node limit passed; a refused call is not
// (as for Create and Delete). Calls() keeps holding the creations and the deletions only.

var (
	_ cluster.Backend = (*clustertest.Stopping)(nil)
	_ cluster.Stopper = (*clustertest.Stopping)(nil)
)

func powerCluster(t testing.TB, label string, running ...bool) cluster.Cluster {
	t.Helper()
	c := cluster.Cluster{Name: label, Ref: name(t, label)}
	for i, r := range running {
		role := cluster.RoleWorker
		if i == 0 {
			role = cluster.RoleControlPlane
		}
		c.Nodes = append(c.Nodes, cluster.Node{Name: label + "-n" + string(rune('a'+i)), Role: role, Running: r})
	}
	return c
}

func listed(t testing.TB, s *clustertest.Stopping, label string) cluster.Cluster {
	t.Helper()
	all, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.Name == label {
			return c
		}
	}
	t.Fatalf("cluster %q is not listed: %v", label, all)
	return cluster.Cluster{}
}

func TestTheStoppingFakeStopsAndStartsItsNodes(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", true, true, true))
	dev := name(t, "dev")

	if err := s.Stop(context.Background(), dev); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	c := listed(t, s, "dev")
	if running, total := c.RunningNodes(); running != 0 || total != 3 || c.State() != cluster.StateStopped {
		t.Errorf("after Stop: %d of %d running, state %q, want 0 of 3 and stopped", running, total, c.State())
	}

	if err := s.Start(context.Background(), dev); err != nil {
		t.Fatalf("Start = %v", err)
	}
	c = listed(t, s, "dev")
	if running, total := c.RunningNodes(); running != 3 || total != 3 || c.State() != cluster.StateRunning {
		t.Errorf("after Start: %d of %d running, state %q, want 3 of 3 and running", running, total, c.State())
	}

	want := []clustertest.PowerCall{{Op: cluster.OpStop, Name: "dev"}, {Op: cluster.OpStart, Name: "dev"}}
	if got := s.PowerCalls(); !slices.Equal(got, want) {
		t.Errorf("PowerCalls = %v, want %v", got, want)
	}
	if got := s.Calls(); len(got) != 0 {
		t.Errorf("Calls (creations and deletions) = %v, want none: the power journal is its own", got)
	}
}

func TestTheStoppingFakeStartsAPartialClusterAndStopsOnlyTheNamedOne(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", true, false), powerCluster(t, "prod", true, true))

	if err := s.Start(context.Background(), name(t, "dev")); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, s, "dev").State(); got != cluster.StateRunning {
		t.Errorf("dev after Start = %q, want running (the stopped node came back)", got)
	}
	if err := s.Stop(context.Background(), name(t, "dev")); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, s, "dev").State(); got != cluster.StateStopped {
		t.Errorf("dev after Stop = %q, want stopped", got)
	}
	if got := listed(t, s, "prod").State(); got != cluster.StateRunning {
		t.Errorf("prod = %q, want running: it was not named", got)
	}
}

func TestTheStoppingFakeIsIdempotent(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", false))
	dev := name(t, "dev")
	for range 2 {
		if err := s.Stop(context.Background(), dev); err != nil {
			t.Fatalf("Stop of a stopped cluster = %v, want nil", err)
		}
	}
	for range 2 {
		if err := s.Start(context.Background(), dev); err != nil {
			t.Fatalf("Start of a running cluster = %v, want nil", err)
		}
	}
	if got := len(s.PowerCalls()); got != 4 {
		t.Errorf("PowerCalls = %d entries, want 4: a valid call is journaled even when it changes nothing", got)
	}
}

func TestTheStoppingFakeRefusesWhatTheContractRefuses(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", true))
	dev := name(t, "dev")
	calls := map[string]func(ctx context.Context, n cluster.Name) error{"Stop": s.Stop, "Start": s.Start}
	for method, call := range calls {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		err := call(cancelled, dev)
		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("%s with a cancelled context = %v, want a bare context.Canceled", method, err)
		}
		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		err = call(expired, dev)
		stop()
		if !errors.As(err, &classified) || classified.Class != cluster.ClassTimeout ||
			!errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with an expired deadline = %v, want a ClassTimeout that wraps context.DeadlineExceeded", method, err)
		}
		if err := call(context.Background(), cluster.Name{}); !errors.Is(err, cluster.ErrInvalidName) {
			t.Errorf("%s of the zero name = %v, want ErrInvalidName", method, err)
		}
		err = call(context.Background(), name(t, "ghost"))
		if !errors.As(err, &classified) || classified.Class != cluster.ClassUnknown {
			t.Errorf("%s of a cluster nobody listed = %v, want a *cluster.Error of ClassUnknown", method, err)
		}
	}
	if got := s.PowerCalls(); len(got) != 0 {
		t.Errorf("PowerCalls = %v, want none: a refused call is not journaled", got)
	}
	if !listed(t, s, "dev").Nodes[0].Running {
		t.Error("a refused call changed the nodes")
	}
}

func TestTheStoppingFakeHonoursTheNodeLimitOfItsCapabilities(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "big", true, true, true), powerCluster(t, "one", true))
	s.Caps.PowerMaxNodes = 1

	for _, call := range []func(context.Context, cluster.Name) error{s.Stop, s.Start} {
		err := call(context.Background(), name(t, "big"))
		var classified *cluster.Error
		if !errors.As(err, &classified) || classified.Class != cluster.ClassUnsupportedCluster || !errors.Is(err, cluster.ErrClusterNotSupported) {
			t.Errorf("a cluster of 3 nodes over a limit of 1 = %v, want ClassUnsupportedCluster", err)
		}
		if got := cluster.UserMessage(err); got != cluster.MsgPowerSeveralNodes {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgPowerSeveralNodes)
		}
	}
	if got := listed(t, s, "big").State(); got != cluster.StateRunning {
		t.Errorf("big = %q after the refusals, want it untouched", got)
	}
	if err := s.Stop(context.Background(), name(t, "one")); err != nil {
		t.Errorf("Stop of a cluster within the limit = %v", err)
	}
	if got := s.PowerCalls(); !slices.Equal(got, []clustertest.PowerCall{{Op: cluster.OpStop, Name: "one"}}) {
		t.Errorf("PowerCalls = %v, want only the call that was within the limit", got)
	}
}

func TestStopErrAndStartErrAreReturnedAfterTheCallIsRecorded(t *testing.T) {
	boom := errors.New("boom")
	s := clustertest.NewStopping(powerCluster(t, "dev", true))
	s.StopErr = boom
	if err := s.Stop(context.Background(), name(t, "dev")); !errors.Is(err, boom) {
		t.Errorf("Stop = %v, want StopErr", err)
	}
	if !listed(t, s, "dev").Nodes[0].Running {
		t.Error("a failed Stop changed the nodes")
	}

	s = clustertest.NewStopping(powerCluster(t, "dev", false))
	s.StartErr = boom
	if err := s.Start(context.Background(), name(t, "dev")); !errors.Is(err, boom) {
		t.Errorf("Start = %v, want StartErr", err)
	}
	if listed(t, s, "dev").Nodes[0].Running {
		t.Error("a failed Start changed the nodes")
	}
	if got := s.PowerCalls(); !slices.Equal(got, []clustertest.PowerCall{{Op: cluster.OpStart, Name: "dev"}}) {
		t.Errorf("PowerCalls = %v, want the failed call recorded", got)
	}
	// A failure of one verb is not the failure of the other.
	if err := s.Stop(context.Background(), name(t, "dev")); err != nil {
		t.Errorf("Stop with only StartErr set = %v, want nil", err)
	}
}

// HoldStop keeps the call at its barrier until the test lets it go or the context ends: a test holds a stop to
// prove the cluster lane, as it holds a creation (HoldCreate) or a deletion (HoldDelete).
func TestHoldStopWaitsForItsContext(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", true))
	s.HoldStop = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Stop(ctx, name(t, "dev")) }()

	waitForPowerCall(t, s, 1)
	select {
	case err := <-done:
		t.Fatalf("Stop returned %v while held", err)
	case <-time.After(50 * time.Millisecond):
	}
	if !listed(t, s, "dev").Nodes[0].Running {
		t.Error("the nodes changed while the call was held")
	}

	cancel()
	select {
	case err := <-done:
		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("a held Stop whose context ended = %v, want a bare context.Canceled", err)
		}
	case <-time.After(heldBound):
		t.Fatal("a held Stop ignored the end of its context")
	}
	if !listed(t, s, "dev").Nodes[0].Running {
		t.Error("a cancelled Stop changed the nodes")
	}
}

func TestHoldStopAndHoldStartAreLetGoByAReceive(t *testing.T) {
	s := clustertest.NewStopping(powerCluster(t, "dev", true))
	s.HoldStop = make(chan struct{})
	s.HoldStart = make(chan struct{})
	dev := name(t, "dev")

	done := make(chan error, 1)
	go func() { done <- s.Stop(context.Background(), dev) }()
	waitForPowerCall(t, s, 1)
	letGo(t, s.HoldStop)
	if err := receive(t, done); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if got := listed(t, s, "dev").State(); got != cluster.StateStopped {
		t.Errorf("after the held Stop = %q, want stopped", got)
	}

	go func() { done <- s.Start(context.Background(), dev) }()
	waitForPowerCall(t, s, 2)
	select {
	case err := <-done:
		t.Fatalf("Start returned %v while HoldStart held it: HoldStop must not hold a start", err)
	case <-time.After(50 * time.Millisecond):
	}
	letGo(t, s.HoldStart)
	if err := receive(t, done); err != nil {
		t.Fatalf("Start = %v", err)
	}
	if got := listed(t, s, "dev").State(); got != cluster.StateRunning {
		t.Errorf("after the held Start = %q, want running", got)
	}
}

// letGo releases a held call, and fails instead of blocking for good when nobody is holding on that channel.
func letGo(t *testing.T, hold chan struct{}) {
	t.Helper()
	select {
	case hold <- struct{}{}:
	case <-time.After(heldBound):
		t.Fatal("nobody waits on the channel: the call is not held by it")
	}
}

func receive(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(heldBound):
		t.Fatal("the call did not return")
		return nil
	}
}

func waitForPowerCall(t *testing.T, s *clustertest.Stopping, n int) {
	t.Helper()
	deadline := time.Now().Add(heldBound)
	for len(s.PowerCalls()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("PowerCalls has %d entries after %v, want %d", len(s.PowerCalls()), heldBound, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTheStoppingFakePassesTheConformanceSuite(t *testing.T) {
	if problems := problemsOf(t, func(testing.TB) cluster.Backend { return clustertest.NewStopping() }); len(problems) != 0 {
		t.Errorf("CheckBackend reported on the stopping fake: %q", problems)
	}
	// The fake of the other kind stays a plain backend.
	if _, isStopper := any(clustertest.New()).(cluster.Stopper); isStopper {
		t.Error("the plain fake became a Stopper")
	}
	caps := clustertest.NewStopping().Capabilities()
	if !caps.Supports(cluster.OpStop) || !caps.Supports(cluster.OpStart) || !caps.Supports(cluster.OpDelete) {
		t.Errorf("Capabilities = %+v, want the fake's operations plus OpStop and OpStart", caps.Operations)
	}
}
