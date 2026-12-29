package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1076, step 6, and DEVDESK-1079: a routed creation through the real router, in both modes: the form,
// the job, the end message, and `K` of :jobs while the routing is installed.

// routedModes are the modes the bench's backend offers, in the order → goes through them after None.
var routedModes = []cluster.RoutingMode{cluster.RoutingGatewayAPI, cluster.RoutingIngress}

// eachRoutedMode runs test once per routing the form can be asked for.
func eachRoutedMode(t *testing.T, test func(t *testing.T, mode cluster.RoutingMode)) {
	t.Helper()
	for _, mode := range routedModes {
		t.Run(mode.Label(), func(t *testing.T) { test(t, mode) })
	}
}

func newRoutedBench(t *testing.T) *creationBench {
	t.Helper()
	b := newCreationBench(t)
	b.fake.WithRouting(routedModes...)
	return b
}

// createRouted chooses the mode from the focus on Name and presses Create.
func createRouted(t *testing.T, b *creationBench, mode cluster.RoutingMode) {
	t.Helper()
	b.p.key("up")
	for range slices.Index(routedModes, mode) + 1 {
		b.p.key("right")
	}
	if frame := clustersFrame(b.a); !strings.Contains(frame, mode.Label()) || !strings.Contains(frame, "HTTP port") {
		t.Fatalf("%s was not chosen:\n%s", mode.Label(), frame)
	}
	b.p.keys("down", "down", "down", "down", "enter")
}

func assertRoutedRequest(t *testing.T, b *creationBench, mode cluster.RoutingMode) {
	t.Helper()
	reqs := b.fake.Requests()
	want := cluster.DefaultRouting(mode)
	if len(reqs) != 1 || reqs[0].Routing != want {
		t.Fatalf("requests = %+v, want one with %+v", reqs, want)
	}
}

func TestARoutedCreationThroughTheRouter(t *testing.T) {
	eachRoutedMode(t, func(t *testing.T, mode cluster.RoutingMode) {
		b := newRoutedBench(t)
		b.let()
		b.openForm()

		createRouted(t, b, mode)

		assertRoutedRequest(t, b, mode)
		if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemDone {
			t.Errorf("the provision is %q, want done", got)
		}
		if got := footerOfClusters(t, b.a); !strings.Contains(got, "Cluster 'dev-2' is ready") {
			t.Errorf("footer = %q, want the success", got)
		}
	})
}

func TestAFailedInstallThroughTheRouter(t *testing.T) {
	eachRoutedMode(t, func(t *testing.T, mode cluster.RoutingMode) {
		b := newRoutedBench(t)
		name := mustName(t, "dev-2")
		b.fake.RoutingErr = cluster.NewRoutingError(name, mode, cluster.RoutingFailureImagePull, "boom", nil)
		b.let()
		b.openForm()

		createRouted(t, b, mode)

		assertRoutedRequest(t, b, mode)
		runs := b.provisions()
		if got := provisionState(t, runs, "cluster:dev-2"); got != jobs.ItemFailed {
			t.Fatalf("the provision is %q, want failed", got)
		}
		if got, want := runs[0].Items[0].Detail, cluster.RoutingFailedMessage(mode, cluster.RoutingFailureImagePull); got != want {
			t.Errorf("detail = %q, want %q", got, want)
		}
		got := footerOfClusters(t, b.a)
		if want := "'dev-2' is ready, " + mode.Label() + " not installed: its image could not be pulled"; !strings.Contains(got, want) {
			t.Errorf("footer = %q, want %q", got, want)
		}
		if strings.Contains(got, "copies the KUBECONFIG") {
			t.Errorf("success announced: %q", got)
		}
		if line := lineWith(clustersFrame(b.a), "dev-2"); !strings.Contains(line, "running") {
			t.Errorf("the row of dev-2 is %q, want the cluster left and listed", line)
		}
	})
}

// The canaries of the walk: neither the cause of a failed install nor a kubeconfig of this machine reaches a
// surface, and both files stay as they were.
func TestARoutedCreationThroughTheRouterLeavesTheKubeconfigsAlone(t *testing.T) {
	eachRoutedMode(t, func(t *testing.T, mode cluster.RoutingMode) {
		for _, failed := range []bool{false, true} {
			t.Run(map[bool]string{false: "success", true: "failed install"}[failed], func(t *testing.T) {
				logs := canary.CaptureLog(t, "DevDesk log")
				b := newRoutedBench(t)
				kubeconfigs := writeKubeconfigs(t)
				if failed {
					cause := "apply the controller: http://user:" + canary.Value + "@127.0.0.1:3128/ refused"
					b.fake.RoutingErr = cluster.NewRoutingError(mustName(t, "dev-2"), mode, cluster.RoutingFailureNotReady, cause, nil)
				}
				b.let()
				b.openForm()

				createRouted(t, b, mode)

				assertRoutedRequest(t, b, mode)
				surfaces := canary.Surfaces{
					logs,
					canary.Text("screen", func() string { return clustersFrame(b.a) }),
					canary.Text("footer", func() string { return footerOfClusters(t, b.a) }),
					canary.Lines("runs and requests", func() []string {
						return []string{fmt.Sprintf("%+v %+v", b.provisions(), b.fake.Requests())}
					}),
				}
				surfaces.AssertAbsent(t)
				b.p.command("jobs")
				canary.AssertAbsent(t, canary.Text(":jobs", func() string { return clustersFrame(b.a) }))
				kubeconfigs.assertUntouched(t)
			})
		}
	})
}

// kubeconfigs are the two files of ~/.kube a creation must leave alone: the user's own and the dedicated one
// of a listed cluster.
type kubeconfigs struct {
	body   string
	before map[string]os.FileInfo
}

func writeKubeconfigs(t *testing.T) kubeconfigs {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	kube := filepath.Join(home, ".kube")
	if err := os.Mkdir(kube, 0o700); err != nil {
		t.Fatal(err)
	}
	k := kubeconfigs{body: "client-key-data: " + canary.Value + "\n", before: map[string]os.FileInfo{}}
	// An access time before the modification time moves on a read, even under relatime.
	accessed := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"config", "devdesk-dev.yaml"} {
		path := filepath.Join(kube, name)
		if err := os.WriteFile(path, []byte(k.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, accessed, accessed.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if k.before[path], err = os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

// assertUntouched compares the times before it reads the bytes.
func (k kubeconfigs) assertUntouched(t *testing.T) {
	t.Helper()
	for path, was := range k.before {
		after, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(was, after) || was.Mode() != after.Mode() || !was.ModTime().Equal(after.ModTime()) {
			t.Errorf("%s changed", filepath.Base(path))
		}
		if !accessTime(was).Equal(accessTime(after)) {
			t.Errorf("%s was read", filepath.Base(path))
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != k.body {
			t.Errorf("%s holds %q (%v)", filepath.Base(path), got, err)
		}
	}
}

// The checks of the form answer while another screen is up: they still reach the form.
func TestTheChecksOfARoutedFormReachItOffScreen(t *testing.T) {
	eachRoutedMode(t, func(t *testing.T, mode cluster.RoutingMode) {
		b := newRoutedBench(t)
		b.let()
		b.p.command("clusters")
		b.p.run(feedKey(t, b.a, testutil.Key("N")))
		b.p.command("jobs") // delivers what N started while :jobs is up
		b.p.command("clusters")

		createRouted(t, b, mode)

		assertRoutedRequest(t, b, mode)
	})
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
	eachRoutedMode(t, func(t *testing.T, mode cluster.RoutingMode) {
		b := newRoutedBench(t)
		backend := installingBackend{Fake: b.fake, installing: make(chan struct{})}
		clustertest.Install(t, backend)
		b.let()
		b.openForm()
		createRouted(t, b, mode)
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
	})
}
