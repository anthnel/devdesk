package app

import (
	"context"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1076, step 6: a routed creation through the real router: the form, the job, the end message,
// and `K` of :jobs while the routing is installed.

func newGatewayBench(t *testing.T) *creationBench {
	t.Helper()
	b := newCreationBench(t)
	b.fake.WithRouting()
	return b
}

// createWithGateway chooses Gateway API from the focus on Name and presses Create.
func createWithGateway(t *testing.T, b *creationBench) {
	t.Helper()
	b.p.keys("up", "right")
	if frame := clustersFrame(b.a); !strings.Contains(frame, "HTTP port") {
		t.Fatalf("Gateway API was not chosen:\n%s", frame)
	}
	b.p.keys("down", "down", "down", "down", "enter")
}

func assertRoutedRequest(t *testing.T, b *creationBench) {
	t.Helper()
	reqs := b.fake.Requests()
	want := cluster.DefaultRouting(cluster.RoutingGatewayAPI)
	if len(reqs) != 1 || reqs[0].Routing != want {
		t.Fatalf("requests = %+v, want one with %+v", reqs, want)
	}
}

func TestARoutedCreationThroughTheRouter(t *testing.T) {
	b := newGatewayBench(t)
	b.let()
	b.openForm()

	createWithGateway(t, b)

	assertRoutedRequest(t, b)
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemDone {
		t.Errorf("the provision is %q, want done", got)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Cluster 'dev-2' is ready") {
		t.Errorf("footer = %q, want the success", got)
	}
}

func TestAFailedInstallThroughTheRouter(t *testing.T) {
	b := newGatewayBench(t)
	name := mustName(t, "dev-2")
	b.fake.RoutingErr = cluster.NewRoutingError(name, cluster.RoutingFailureImagePull, "boom", nil)
	b.let()
	b.openForm()

	createWithGateway(t, b)

	assertRoutedRequest(t, b)
	runs := b.provisions()
	if got := provisionState(t, runs, "cluster:dev-2"); got != jobs.ItemFailed {
		t.Fatalf("the provision is %q, want failed", got)
	}
	if got, want := runs[0].Items[0].Detail, cluster.RoutingFailedMessage(cluster.RoutingFailureImagePull); got != want {
		t.Errorf("detail = %q, want %q", got, want)
	}
	got := footerOfClusters(t, b.a)
	if !strings.Contains(got, "'dev-2' is ready, Gateway API not installed: its image could not be pulled") {
		t.Errorf("footer = %q", got)
	}
	if strings.Contains(got, "copies the KUBECONFIG") {
		t.Errorf("success announced: %q", got)
	}
	if line := lineWith(clustersFrame(b.a), "dev-2"); !strings.Contains(line, "running") {
		t.Errorf("the row of dev-2 is %q, want the cluster left and listed", line)
	}
}

// The checks of the form answer while another screen is up: they still reach the form.
func TestTheChecksOfARoutedFormReachItOffScreen(t *testing.T) {
	b := newGatewayBench(t)
	b.let()
	b.p.command("clusters")
	b.p.run(feedKey(t, b.a, testutil.Key("N")))
	b.p.command("jobs") // delivers what N started while :jobs is up
	b.p.command("clusters")

	createWithGateway(t, b)

	assertRoutedRequest(t, b)
}

// installingBackend makes the cluster, then stays in the install of the routing until the context ends.
type installingBackend struct {
	*clustertest.Fake
	installing chan struct{}
}

func (i installingBackend) Create(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
	if err := i.Fake.Create(ctx, req, p); err != nil || req.Routing.Mode == cluster.RoutingNone {
		return err
	}
	close(i.installing)
	<-ctx.Done()
	return cluster.NewInterrupted(cluster.OpCreate, req.Name)
}

func TestKDuringTheInstallRemovesTheCluster(t *testing.T) {
	b := newGatewayBench(t)
	backend := installingBackend{Fake: b.fake, installing: make(chan struct{})}
	clustertest.Install(t, backend)
	b.let()
	b.openForm()
	createWithGateway(t, b)
	select {
	case <-backend.installing:
	default:
		t.Fatal("the install never started")
	}
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemRunning {
		t.Fatalf("the provision is %q during the install, want running", got)
	}

	b.p.command("jobs")
	b.p.key("K")
	b.p.settle()

	var journal []string
	for _, c := range b.fake.Calls() {
		journal = append(journal, string(c.Op)+" "+c.Name)
	}
	if got := strings.Join(journal, ", "); got != "create dev-2, delete dev-2" {
		t.Errorf("the backend saw %q, want the creation then its compensation", got)
	}
	runs := b.provisions()
	if runs[0].State() != jobs.RunCancelled || !runs[0].Finished() || runs[0].Leftover() {
		t.Errorf("run reads %q (finished %v, leftover %v)", runs[0].State(), runs[0].Finished(), runs[0].Leftover())
	}
	listed, err := b.fake.List(t.Context())
	if err != nil || len(listed) != 2 {
		t.Errorf("%d clusters listed (%v), want the two there before", len(listed), err)
	}
}
