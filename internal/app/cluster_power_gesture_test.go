package app

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), the gesture through the real router, with clustertest.Stopping as the backend: `K` opens
// the choice, a pick is the confirmation, the lane, one Stop or Start on the cluster that was frozen, the row
// that says stopping or starting, the bilan. `Delete cluster` opens the confirmation that asks for the name.

// powerBench is :clusters on a backend that stops and starts clusters of one node, and holds its starts until
// the test releases them.
type powerBench struct {
	a       *App
	fake    *clustertest.Stopping
	p       *program
	hold    chan struct{}
	release sync.Once
}

func oneNodeCluster(name string, running bool) cluster.Cluster {
	c := cluster.Cluster{Name: name, Nodes: []cluster.Node{{Name: name + "-control-plane", Role: cluster.RoleControlPlane, Running: running}}}
	c.Ref, _ = cluster.ParseName(name)
	return c
}

func newPowerBench(t *testing.T) *powerBench {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	fake := clustertest.NewStopping(oneNodeCluster("dev", true), oneNodeCluster("ci", false))
	fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: benchToolVersion}
	fake.Caps.TestedVersions = []string{benchToolVersion}
	fake.Caps.PowerMaxNodes = 1
	clustertest.Install(t, fake)
	useClusterPlatform(t, cluster.PlatformLinux)
	b := &powerBench{a: trueColorRouter(t, &fakeView{}, 180, 40), fake: fake, hold: make(chan struct{})}
	fake.HoldStart = b.hold
	b.p = newProgram(t, b.a)
	t.Cleanup(b.let)
	return b
}

func (b *powerBench) let() { b.release.Do(func() { close(b.hold) }) }

// open puts :clusters on screen with the cursor on name.
func (b *powerBench) open(name string) {
	b.p.t.Helper()
	b.p.command("clusters")
	for range 6 {
		if strings.Contains(footerOfClusters(b.p.t, b.a), name+" — ") {
			return
		}
		b.p.key("down")
	}
	b.p.t.Fatalf("the cursor never reached %s:\n%s", name, clustersFrame(b.a))
}

// choose presses K and the keys that reach a button from Cancel, where the choice opens, then enter.
func (b *powerBench) choose(title string, leftPresses int) {
	b.p.t.Helper()
	b.p.key("K")
	if !strings.Contains(joinedFrame(clustersFrame(b.a)), title) {
		b.p.t.Fatalf("K did not open the choice %q:\n%s", title, clustersFrame(b.a))
	}
	for range leftPresses {
		b.p.key("left")
	}
	b.p.key("enter")
}

func (b *powerBench) runsOf(kind jobs.Kind) []jobs.Run {
	var out []jobs.Run
	for _, r := range b.a.jobs.Snapshot() {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// A stop from the key to the bilan: one Stop on dev, nothing on ci, the run done in the registry, the bilan said
// and the list read again.
func TestStoppingAClusterFromTheView(t *testing.T) {
	b := newPowerBench(t)
	b.open("dev")
	listsBefore := b.fake.ListCalls()

	b.choose("Cluster 'dev' — running", 2) // Cancel, Delete cluster, Stop cluster

	calls := b.fake.PowerCalls()
	if len(calls) != 1 || calls[0] != (clustertest.PowerCall{Op: cluster.OpStop, Name: "dev"}) {
		t.Fatalf("the backend saw %v, want exactly one stop of dev", calls)
	}
	if b.fake.DeleteCalls() != 0 {
		t.Error("a stop deleted something")
	}
	runs := b.runsOf(jobs.KindStop)
	if len(runs) != 1 || runs[0].Items[0].Target != "cluster:dev" || runs[0].Items[0].State != jobs.ItemDone {
		t.Errorf("the registry holds %+v, want one finished stop of cluster:dev", runs)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Stopped cluster 'dev'") {
		t.Errorf("the footer of the Clusters view is %q, want the bilan", got)
	}
	if b.fake.ListCalls() <= listsBefore {
		t.Error("the list was not read again after the stop")
	}
	if strings.Contains(clustersFrame(b.a), "Cluster 'dev' — running") {
		t.Error("the choice is still open after the pick")
	}
}

// While a start waits for the API server the row says starting, whatever the containers say; the other cluster
// keeps its state; the end is said.
func TestStartingAClusterFromTheView(t *testing.T) {
	b := newPowerBench(t)
	b.open("ci")

	b.choose("Cluster 'ci' — stopped", 2) // Cancel, Delete cluster, Start cluster

	frame := clustersFrame(b.a)
	if !strings.Contains(frame, "starting") {
		t.Errorf("no row reads starting while the start is held:\n%s", frame)
	}
	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Starting cluster 'ci' — ") {
		t.Errorf("the footer is %q, want the line of the start under way", got)
	}
	if runs := b.runsOf(jobs.KindStart); len(runs) != 1 || runs[0].Items[0].State != jobs.ItemRunning {
		t.Errorf("the registry holds %+v, want one running start", runs)
	}

	b.let()
	b.p.settle()

	if got := footerOfClusters(t, b.a); !strings.Contains(got, "Started cluster 'ci'") {
		t.Errorf("the footer after the start is %q, want the bilan", got)
	}
	calls := b.fake.PowerCalls()
	if len(calls) != 1 || calls[0] != (clustertest.PowerCall{Op: cluster.OpStart, Name: "ci"}) {
		t.Errorf("the backend saw %v, want exactly one start of ci", calls)
	}
}

// `Delete cluster` opens the confirmation that asks for the name: it deletes nothing, stops nothing, and the
// deletion that follows needs the name typed.
func TestDeleteClusterFromKOpensTheNamedConfirmationThroughTheRouter(t *testing.T) {
	b := newPowerBench(t)
	b.open("dev")

	b.choose("Cluster 'dev' — running", 1) // Cancel, Delete cluster

	if !strings.Contains(joinedFrame(clustersFrame(b.a)), "Delete cluster 'dev'?") {
		t.Fatalf("Delete cluster opened no confirmation:\n%s", clustersFrame(b.a))
	}
	if b.fake.DeleteCalls() != 0 || len(b.fake.PowerCalls()) != 0 {
		t.Errorf("the backend was reached: %d deletions, %v power calls", b.fake.DeleteCalls(), b.fake.PowerCalls())
	}
	if len(b.runsOf(jobs.KindDelete)) != 0 || len(b.runsOf(jobs.KindStop)) != 0 {
		t.Error("a run was registered before the name was typed")
	}
}

// Cancel, and esc, change nothing anywhere.
func TestCancellingTheChoiceOfKChangesNothingThroughTheRouter(t *testing.T) {
	b := newPowerBench(t)
	b.open("dev")
	for _, close := range []string{"esc", "enter"} { // esc cancels from anywhere, enter on Cancel, which has the focus
		b.p.key("K")
		if !strings.Contains(joinedFrame(clustersFrame(b.a)), "Cluster 'dev' — running") {
			t.Fatalf("K did not open the choice before %q:\n%s", close, clustersFrame(b.a))
		}
		b.p.key(close)
	}
	if len(b.fake.PowerCalls()) != 0 || b.fake.DeleteCalls() != 0 || len(b.a.jobs.Snapshot()) != 0 {
		t.Errorf("a cancelled choice reached the backend or the registry: %v, %d, %d runs", b.fake.PowerCalls(), b.fake.DeleteCalls(), len(b.a.jobs.Snapshot()))
	}
	if strings.Contains(joinedFrame(clustersFrame(b.a)), "Cluster 'dev' — running") {
		t.Error("the choice is still open")
	}
}

// shapedCluster is a running cluster whose nodes have the roles given.
func shapedCluster(name string, roles ...cluster.Role) cluster.Cluster {
	c := cluster.Cluster{Name: name}
	c.Ref, _ = cluster.ParseName(name)
	for i, r := range roles {
		c.Nodes = append(c.Nodes, cluster.Node{Name: name + "-" + strconv.Itoa(i), Role: r, Running: true})
	}
	return c
}

// OC-95 (DEVDESK-998), through the router: a backend of four nodes and one control plane stops a cluster of
// three workers, and offers only the deletion of one with several control planes, four containers too.
func TestStopAndStartOfSeveralNodesThroughTheRouter(t *testing.T) {
	const cp, wk, lb = cluster.RoleControlPlane, cluster.RoleWorker, cluster.RoleLoadBalancer
	bench := func(t *testing.T) *powerBench {
		b := newPowerBench(t)
		b.fake.Caps.PowerMaxNodes = 4
		b.fake.Caps.PowerMaxControlPlanes = 1
		b.fake.Caps.PowerRoles = []cluster.Role{cp, wk}
		b.fake.SetClusters(shapedCluster("multi", cp, wk, wk, wk), shapedCluster("ha", cp, cp, cp, lb))
		return b
	}
	t.Run("three workers are stopped", func(t *testing.T) {
		b := bench(t)
		b.open("multi")
		b.choose("Cluster 'multi' — running", 2) // Cancel, Delete cluster, Stop cluster
		calls := b.fake.PowerCalls()
		if len(calls) != 1 || calls[0] != (clustertest.PowerCall{Op: cluster.OpStop, Name: "multi"}) {
			t.Fatalf("the backend saw %v, want one stop of multi", calls)
		}
	})
	t.Run("several control planes offer the deletion only", func(t *testing.T) {
		b := bench(t)
		b.open("ha")
		b.p.key("K")
		frame := joinedFrame(clustersFrame(b.a))
		if !strings.Contains(frame, "Delete cluster") || strings.Contains(frame, "Stop cluster") {
			t.Fatalf("the choice of ha:\n%s", clustersFrame(b.a))
		}
		if !strings.Contains(frame, "several control planes") {
			t.Errorf("the choice does not say why:\n%s", clustersFrame(b.a))
		}
	})
}
