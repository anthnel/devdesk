package clusters

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1081: what Create hands to the backend.

// deadlineBackend records the time Create had left.
type deadlineBackend struct {
	*clustertest.Fake
	mu   sync.Mutex
	left time.Duration
}

func (d *deadlineBackend) Create(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
	if at, ok := ctx.Deadline(); ok {
		d.mu.Lock()
		d.left = time.Until(at)
		d.mu.Unlock()
	}
	return d.Fake.Create(ctx, req, p)
}

// createdNow presses Create and runs the whole creation.
func createdNow(t *testing.T, m Model) (Model, jobs.StartMsg, ClusterCreatedMsg) {
	t.Helper()
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, _ = press(t, focusOn(t, m, "Name"), "down")
	m, start, started := submitted(t, m)
	if !started {
		t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
	}
	return m, start, createdBy(t, startedBy(t, start))
}

func wantRouting(t *testing.T, fake *clustertest.Fake, want cluster.Routing) {
	t.Helper()
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("Create saw %d requests, want 1", len(reqs))
	}
	if reqs[0].Routing != want {
		t.Errorf("Routing = %+v, want %+v", reqs[0].Routing, want)
	}
}

func TestCreateSendsTheRoutingForEveryWorkerCount(t *testing.T) {
	for workers := range cluster.MaxFormWorkers + 1 {
		t.Run(strconv.Itoa(workers), func(t *testing.T) {
			m, fake := routingForm(t, config.Default())
			m = focusOn(t, m, "Workers")
			for range workers {
				m, _ = press(t, m, "right")
			}
			_, _, res := createdNow(t, withGateway(t, m))
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			wantRouting(t, fake, cluster.DefaultRouting(cluster.RoutingGatewayAPI))
			if _, got := fake.Requests()[0].Profile.Topology(); got != workers {
				t.Errorf("workers = %d, want %d", got, workers)
			}
		})
	}
}

func TestCreateSendsTheTypedPorts(t *testing.T) {
	m, fake := routingForm(t, config.Default())
	m = setPort(t, withGateway(t, m), "HTTP port", "18080")
	m = setPort(t, m, "HTTPS port", "18443")
	_, _, res := createdNow(t, m)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	wantRouting(t, fake, cluster.Routing{Mode: cluster.RoutingGatewayAPI, HTTPPort: 18080, HTTPSPort: 18443})
}

// Going to Gateway API and back leaves the request of today.
func TestCreateWithNoneSendsNoRouting(t *testing.T) {
	m, fake := routingForm(t, config.Default())
	m = setPort(t, withGateway(t, m), "HTTP port", "18080")
	m, _ = press(t, focusOn(t, m, "Routing"), "right")
	_, _, res := createdNow(t, m)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	wantRouting(t, fake, cluster.Routing{})
}

func TestARoutedCreationGetsMoreTime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		gateway bool
		want    time.Duration
	}{
		{"none", false, 15 * time.Minute},
		{"gateway", true, 20 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.FastTimers(t, new(time.Duration))
			backend := &deadlineBackend{Fake: routingBackend()}
			m := readyWith(t, config.Default(), backend, routingPrereq(cluster.HostFacts{}))
			m = openedChecked(t, resized(t, m, 120, 100))
			if tc.gateway {
				m = withGateway(t, m)
			}
			_, _, res := createdNow(t, m)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if backend.left > tc.want || backend.left < tc.want-time.Minute {
				t.Errorf("Create had %v, want about %v", backend.left, tc.want)
			}
		})
	}
}

// A cancellation during a routed creation is compensated like any other.
func TestCancellingARoutedCreationCompensates(t *testing.T) {
	m, fake := routingForm(t, config.Default())
	fake.HoldCreate = make(chan struct{})
	fake.InterruptLeaves = true
	m = withGateway(t, m)
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, _ = press(t, focusOn(t, m, "Name"), "down")
	_, start, started := submitted(t, m)
	if !started {
		t.Fatal("Create started nothing")
	}
	run := startedBy(t, start)
	done := make(chan ClusterCreatedMsg, 1)
	go func() {
		created, _ := testutil.Msg(run.Next()).(ClusterCreatedMsg)
		done <- created
	}()
	insideCreate(t, fake)
	start.Cancel()

	select {
	case res := <-done:
		if !res.Undone || res.UndoErr != nil {
			t.Errorf("Undone %v, UndoErr %v, want a compensated creation", res.Undone, res.UndoErr)
		}
	case <-time.After(liveBound):
		t.Fatal("the creation never ended")
	}
	wantRouting(t, fake, cluster.DefaultRouting(cluster.RoutingGatewayAPI))
}
