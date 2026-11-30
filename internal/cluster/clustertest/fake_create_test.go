package clustertest_test

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-63a1 (DEVDESK-880), step 4: what a test needs of the fake to prove the cluster lane and the
// exact request of a creation (plan 63a X8). Without them a test of "two creations" would sleep, and
// "the exact request" would be rebuilt from the journal, which keeps a name and a path only.
//
// Needs, to compile and go green (internal/cluster/clustertest/fake.go):
//
//	Fake.HoldCreate chan struct{}          // when non-nil, Create waits after it recorded the request,
//	                                       // for a receive on the channel or for its context to end
//	func (f *Fake) CreateCalls() int       // every call of Create, cancelled ones included (like ListCalls)
//	func (f *Fake) Requests() []cluster.Request // the requests Create recorded, in order, as a copy

const heldBound = 2 * time.Second

func profileOf(name string) cluster.Profile {
	return cluster.Profile{
		Name:       name,
		Nodes:      []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleWorker}},
		Ports:      []cluster.PortMapping{{HostPort: 8080, NodePort: 80, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "TCP"}},
		APIAddress: netip.MustParseAddr("127.0.0.1"),
	}
}

func TestFakeHoldsCreateUntilReleased(t *testing.T) {
	f := clustertest.New()
	f.HoldCreate = make(chan struct{})
	req := request(t, "dev")

	done := make(chan error, 1)
	go func() { done <- f.Create(context.Background(), req, nil) }()

	select {
	case <-f.CreateStarted(): // the request is recorded: Create is now at the barrier
	case <-time.After(heldBound):
		t.Fatal("Create did not start")
	}
	select {
	case err := <-done:
		t.Fatalf("Create returned %v before HoldCreate was released", err)
	default:
	}
	if got := f.CreateCalls(); got != 1 {
		t.Errorf("CreateCalls() = %d while held, want 1: the call counts as soon as it starts", got)
	}
	if got := len(f.Requests()); got != 1 {
		t.Errorf("Requests() holds %d requests while held, want 1: the request is recorded BEFORE the barrier", got)
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("List = %v while the creation is held, want none: the cluster exists once Create returns", listed)
	}

	select {
	case f.HoldCreate <- struct{}{}:
	case <-time.After(heldBound):
		t.Fatal("Create never received from HoldCreate")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Create = %v after the release", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Create did not return after HoldCreate was released")
	}
	if listed, _ := f.List(context.Background()); len(listed) != 1 {
		t.Errorf("List = %v after the release, want the new cluster", listed)
	}
}

// Releasing the barrier does not skip what the fake would do next: CreateErr is still returned.
func TestFakeReleasedCreateStillReturnsItsError(t *testing.T) {
	f := clustertest.New()
	f.HoldCreate = make(chan struct{})
	f.CreateErr = cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, cluster.Name{}, "", nil)
	done := make(chan error, 1)
	go func() { done <- f.Create(context.Background(), request(t, "dev"), nil) }()
	<-f.CreateStarted()
	f.HoldCreate <- struct{}{}
	select {
	case err := <-done:
		if !errors.Is(err, cluster.ErrPortTaken) {
			t.Errorf("Create = %v, want the configured CreateErr", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Create did not return")
	}
}

func TestFakeHeldCreateEndsWithItsContext(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		f := clustertest.New()
		f.HoldCreate = make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- f.Create(ctx, request(t, "dev"), nil) }()
		<-f.CreateStarted()
		cancel()
		select {
		case err := <-done:
			var ce *cluster.Error
			if !errors.Is(err, context.Canceled) || errors.As(err, &ce) {
				t.Errorf("Create = %v, want a bare context.Canceled", err)
			}
		case <-time.After(heldBound):
			t.Fatal("a held Create did not return when its context was cancelled")
		}
		if listed, _ := f.List(context.Background()); len(listed) != 0 {
			t.Errorf("a cancelled creation added %v", listed)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		f := clustertest.New()
		f.HoldCreate = make(chan struct{})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		select {
		case err := <-func() chan error {
			ch := make(chan error, 1)
			go func() { ch <- f.Create(ctx, request(t, "dev"), nil) }()
			return ch
		}():
			if cluster.ClassOf(err) != cluster.ClassTimeout || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Create = %v, want a timeout wrapping the deadline", err)
			}
		case <-time.After(heldBound):
			t.Fatal("a held Create did not return when its deadline passed")
		}
	})
}

// Without the barrier, nothing changes: Create does not wait.
func TestFakeWithoutHoldCreateDoesNotWait(t *testing.T) {
	f := clustertest.New()
	done := make(chan error, 1)
	go func() { done <- f.Create(context.Background(), request(t, "dev"), nil) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Create = %v", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Create waited with HoldCreate nil")
	}
}

func TestFakeCountsCreateCallsAndKeepsRequests(t *testing.T) {
	f := clustertest.New()
	if f.CreateCalls() != 0 || len(f.Requests()) != 0 {
		t.Fatalf("a new fake has CreateCalls() = %d and %d requests, want none", f.CreateCalls(), len(f.Requests()))
	}

	first, second := request(t, "dev"), request(t, "dev-2")
	first.Profile, first.Wait = profileOf("dev"), 5*time.Minute
	second.Profile, second.Wait = profileOf("dev-2"), 7*time.Minute
	if err := f.Create(context.Background(), first, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.Create(context.Background(), second, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.CreateCalls(); got != 2 {
		t.Errorf("CreateCalls() = %d after two creations, want 2", got)
	}

	got := f.Requests()
	if len(got) != 2 {
		t.Fatalf("Requests() holds %d requests, want 2", len(got))
	}
	for i, want := range []cluster.Request{first, second} {
		r := got[i]
		if r.Name != want.Name || r.Kubeconfig != want.Kubeconfig || r.Wait != want.Wait ||
			r.Profile.Name != want.Profile.Name || len(r.Profile.Nodes) != 2 || len(r.Profile.Ports) != 1 ||
			r.Profile.Ports[0].HostPort != 8080 || r.Profile.APIAddress != want.Profile.APIAddress {
			t.Errorf("Requests()[%d] = %+v, want %+v: name, path, wait and profile are all kept", i, r, want)
		}
	}

	// A copy: editing what was handed out does not change what the fake keeps.
	got[0] = cluster.Request{}
	if again := f.Requests(); again[0].Name != first.Name {
		t.Errorf("Requests()[0].Name = %q after the returned slice was edited, want %q", again[0].Name, first.Name)
	}
}

// A call that does not get as far as being recorded counts, and is not a request: a cancelled
// context answers before anything is validated or journaled (ended), an invalid request is refused.
func TestFakeCountsACancelledCreateButRecordsNoRequestForIt(t *testing.T) {
	f := clustertest.New()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.Create(cancelled, request(t, "dev"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create(cancelled) = %v", err)
	}
	if got := f.CreateCalls(); got != 1 {
		t.Errorf("CreateCalls() = %d, want 1: cancelled ones are included", got)
	}
	if got := f.Requests(); len(got) != 0 {
		t.Errorf("Requests() = %v, want none for a call that never started", got)
	}
	_ = f.Create(context.Background(), cluster.Request{}, nil) // refused by Validate
	if got := f.Requests(); len(got) != 0 {
		t.Errorf("Requests() = %v after an invalid request, want none: it is recorded after validation", got)
	}
}

func TestFakeCreateCountersAreSafeForConcurrentUse(t *testing.T) {
	f := clustertest.New()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = f.Create(context.Background(), request(t, "c"+string(rune('a'+i))), nil)
			_ = f.CreateCalls()
			_ = f.Requests()
		}()
	}
	wg.Wait()
	if f.CreateCalls() != 20 || len(f.Requests()) != 20 {
		t.Errorf("CreateCalls() = %d and %d requests, want 20 of each", f.CreateCalls(), len(f.Requests()))
	}
}

// The suite every backend runs still passes on a fake that holds its creations: it only calls Create
// with an ended context or an invalid request, which answer before the barrier.
func TestTheFakeStillConformsWithAHeldCreate(t *testing.T) {
	problems := problemsOf(t, func(testing.TB) cluster.Backend {
		f := clustertest.New()
		f.HoldCreate = make(chan struct{})
		return f
	})
	if len(problems) != 0 {
		t.Errorf("CheckBackend reported on the fake with HoldCreate set: %q", problems)
	}
}
