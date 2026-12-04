package clustertest_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

var _ cluster.Backend = (*clustertest.Fake)(nil)

func name(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func request(t testing.TB, s string) cluster.Request {
	t.Helper()
	n := name(t, s)
	kubeconfig, err := cluster.KubeconfigPath(t.TempDir(), n)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: n, Kubeconfig: kubeconfig}
}

// dedicated is the kubeconfig the creation of n would write: the only path Delete accepts.
func dedicated(t testing.TB, n cluster.Name) string {
	t.Helper()
	p, err := cluster.KubeconfigPath(t.TempDir(), n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func nodeOf(clusterName string, running bool) cluster.Node {
	return cluster.Node{Name: clusterName + "-control-plane", Role: cluster.RoleControlPlane, Running: running}
}

func TestNewListsTheClustersItWasGiven(t *testing.T) {
	a := cluster.Cluster{Name: "a", Nodes: []cluster.Node{nodeOf("a", true)}}
	b := cluster.Cluster{Name: "b", Nodes: []cluster.Node{nodeOf("b", false)}}
	f := clustertest.New(a, b)

	got, err := f.List(context.Background())
	if err != nil || len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("List = (%v, %v), want a and b", got, err)
	}
	got[0].Name = "changed"
	if again, _ := f.List(context.Background()); again[0].Name != "a" {
		t.Error("List returns the fake's own slice: a caller can change what the fake holds")
	}

	f.SetClusters(b)
	if got, _ := f.List(context.Background()); len(got) != 1 || got[0].Name != "b" {
		t.Errorf("after SetClusters(b), List = %v", got)
	}
}

func TestTheFakeReturnsWhatItIsToldTo(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")

	f := clustertest.New()
	f.ToolResult = cluster.Tool{Path: "/usr/local/bin/x", Version: "1.2.3"}
	if tool, err := f.Detect(ctx); err != nil || tool != f.ToolResult {
		t.Errorf("Detect = (%v, %v), want the ToolResult", tool, err)
	}
	f.DetectErr = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil)
	if _, err := f.Detect(ctx); err != f.DetectErr {
		t.Errorf("Detect error = %v, want DetectErr as is", err)
	}
	f.ListErr = boom
	if _, err := f.List(ctx); !errors.Is(err, boom) {
		t.Errorf("List error = %v, want ListErr", err)
	}
}

func TestCreateRecordsAndAddsARunningCluster(t *testing.T) {
	f := clustertest.New()
	req := request(t, "dev")

	var steps []cluster.Step
	if err := f.Create(context.Background(), req, func(s cluster.Step) { steps = append(steps, s) }); err != nil {
		t.Fatal(err)
	}
	_ = steps // the fake may report steps or not (nil progress is legal too)

	want := []clustertest.Call{{Op: cluster.OpCreate, Name: "dev", Kubeconfig: req.Kubeconfig}}
	if got := f.Calls(); !slices.Equal(got, want) {
		t.Errorf("Calls = %v, want %v", got, want)
	}
	listed, err := f.List(context.Background())
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = (%v, %v), want the new cluster", listed, err)
	}
	c := listed[0]
	if c.Name != "dev" || c.Ref != req.Name || c.State() != cluster.StateRunning || len(c.Nodes) != 1 {
		t.Errorf("listed %+v, want a running one-node cluster named dev with its Ref", c)
	}
	if err := f.Create(context.Background(), req, nil); err != nil { // progress may be nil
		t.Errorf("Create with a nil progress = %v", err)
	}
}

func TestCreateRefusesAnInvalidRequestWithoutCallingAnything(t *testing.T) {
	f := clustertest.New()
	if err := f.Create(context.Background(), cluster.Request{}, nil); err == nil {
		t.Fatal("Create accepted a zero Request")
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("Calls = %v, want none for a refused request", calls)
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("List = %v, want none", listed)
	}
}

func TestCreateErrReturnedAsIsAfterTheRequestIsRecorded(t *testing.T) {
	f := clustertest.New()
	req := request(t, "dev")
	f.CreateErr = cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, req.Name, "name in use", nil)

	if err := f.Create(context.Background(), req, nil); err != f.CreateErr {
		t.Errorf("Create error = %v, want CreateErr as is", err)
	}
	if got := f.Calls(); len(got) != 1 || got[0].Op != cluster.OpCreate {
		t.Errorf("Calls = %v, want the request recorded", got)
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("a failed creation added %v", listed)
	}
}

func TestCreateWithACancelledContext(t *testing.T) {
	for _, block := range []bool{false, true} {
		t.Run(fmt.Sprintf("BlockCreate=%v", block), func(t *testing.T) {
			f := clustertest.New()
			f.BlockCreate = block
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			err := f.Create(ctx, request(t, "dev"), nil)
			var ce *cluster.Error
			if !errors.Is(err, context.Canceled) || errors.As(err, &ce) {
				t.Errorf("Create error = %v, want one that Is context.Canceled and is not a *cluster.Error", err)
			}
			if listed, _ := f.List(context.Background()); len(listed) != 0 {
				t.Errorf("a cancelled creation added %v", listed)
			}
			// A creation that never starts is neither journaled nor announced.
			if calls := f.Calls(); len(calls) != 0 {
				t.Errorf("Calls = %v, want none for a context that was already cancelled", calls)
			}
			select {
			case started := <-f.CreateStarted():
				t.Errorf("CreateStarted announced %v for a context that was already cancelled", started)
			default:
			}
		})
	}
}

// Every method answers a context that has already ended without doing anything: a cancellation
// is the bare context.Canceled, a deadline is a *cluster.Error of ClassTimeout that wraps it.
func TestEveryMethodAnswersAnEndedContext(t *testing.T) {
	dev := name(t, "dev")
	req := request(t, "dev")
	kubeconfig := dedicated(t, dev)
	methods := map[string]func(ctx context.Context, f *clustertest.Fake) error{
		"Detect": func(ctx context.Context, f *clustertest.Fake) error { _, err := f.Detect(ctx); return err },
		"List":   func(ctx context.Context, f *clustertest.Fake) error { _, err := f.List(ctx); return err },
		"Create": func(ctx context.Context, f *clustertest.Fake) error { return f.Create(ctx, req, nil) },
		"Delete": func(ctx context.Context, f *clustertest.Fake) error { return f.Delete(ctx, dev, kubeconfig) },
	}
	for method, call := range methods {
		t.Run(method+"/cancelled", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err := call(ctx, clustertest.New(cluster.Cluster{Name: "dev", Ref: dev}))
			var ce *cluster.Error
			if !errors.Is(err, context.Canceled) || errors.As(err, &ce) {
				t.Errorf("error = %v, want a bare context.Canceled, not a *cluster.Error", err)
			}
		})
		t.Run(method+"/deadline", func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancel()
			err := call(ctx, clustertest.New(cluster.Cluster{Name: "dev", Ref: dev}))
			var ce *cluster.Error
			if !errors.As(err, &ce) || ce.Class != cluster.ClassTimeout || cluster.ClassOf(err) != cluster.ClassTimeout {
				t.Errorf("error = %v, want a *cluster.Error of ClassTimeout", err)
			}
			if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v, want it to match ErrTimeout and to wrap context.DeadlineExceeded", err)
			}
		})
	}
	t.Run("Delete of an ended context does not remove or journal", func(t *testing.T) {
		f := clustertest.New(cluster.Cluster{Name: "dev", Ref: dev})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = f.Delete(ctx, dev, kubeconfig)
		if listed, _ := f.List(context.Background()); len(listed) != 1 || len(f.Calls()) != 0 {
			t.Errorf("List = %v, Calls = %v, want the cluster kept and nothing journaled", listed, f.Calls())
		}
	})
}

func TestBlockCreateWaitsForTheContext(t *testing.T) {
	f := clustertest.New()
	f.BlockCreate = true
	req := request(t, "dev")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- f.Create(ctx, req, nil) }()

	select {
	case got := <-f.CreateStarted():
		if got.Name != req.Name {
			t.Errorf("CreateStarted delivered %v, want the request of dev", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Create did not signal CreateStarted")
	}
	select {
	case err := <-done:
		t.Fatalf("Create returned %v before its context ended", err)
	default:
	}

	cancel()
	select {
	case err := <-done:
		var ce *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &ce) {
			t.Errorf("Create error = %v, want a bare context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Create did not return after its context was cancelled")
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("a cancelled creation added %v", listed)
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	dev := cluster.Cluster{Name: "dev", Ref: name(t, "dev"), Nodes: []cluster.Node{nodeOf("dev", true)}}
	other := cluster.Cluster{Name: "other", Ref: name(t, "other"), Nodes: []cluster.Node{nodeOf("other", true)}}

	t.Run("removes the one cluster and journals it", func(t *testing.T) {
		f := clustertest.New(dev, other)
		kubeconfig := dedicated(t, dev.Ref)
		if err := f.Delete(ctx, dev.Ref, kubeconfig); err != nil {
			t.Fatal(err)
		}
		listed, _ := f.List(ctx)
		if len(listed) != 1 || listed[0].Name != "other" {
			t.Errorf("List = %v, want only other", listed)
		}
		want := []clustertest.Call{{Op: cluster.OpDelete, Name: "dev", Kubeconfig: kubeconfig}}
		if got := f.Calls(); !slices.Equal(got, want) {
			t.Errorf("Calls = %v, want %v", got, want)
		}
	})
	t.Run("a zero name is refused without a call", func(t *testing.T) {
		f := clustertest.New(dev)
		if err := f.Delete(ctx, cluster.Name{}, ""); err == nil {
			t.Fatal("Delete accepted the zero Name")
		}
		if len(f.Calls()) != 0 {
			t.Errorf("Calls = %v, want none", f.Calls())
		}
		if listed, _ := f.List(ctx); len(listed) != 1 {
			t.Errorf("List = %v, want the cluster untouched", listed)
		}
	})
	t.Run("a kubeconfig that is not the dedicated one is refused without a call", func(t *testing.T) {
		home := t.TempDir()
		sep := string(filepath.Separator)
		for label, kubeconfig := range map[string]string{
			"another file of the home":  filepath.Join(home, ".ssh", "config"),
			"the user's own kubeconfig": filepath.Join(home, ".kube", "config"),
			"a dot-dot":                 home + sep + ".kube" + sep + ".." + sep + "x",
			"another cluster's file":    dedicated(t, name(t, "other")),
			"a relative path":           filepath.Join(".kube", "devdesk-dev.yaml"),
			"an empty path":             "",
		} {
			f := clustertest.New(dev)
			err := f.Delete(ctx, dev.Ref, kubeconfig)
			if err == nil || !errors.Is(err, cluster.ErrKubeconfigPath) {
				t.Errorf("%s: Delete(%q) = %v, want an error that matches ErrKubeconfigPath", label, kubeconfig, err)
			}
			if len(f.Calls()) != 0 {
				t.Errorf("%s: Calls = %v, want none", label, f.Calls())
			}
			if listed, _ := f.List(ctx); len(listed) != 1 {
				t.Errorf("%s: List = %v, want the cluster untouched", label, listed)
			}
		}
	})
	t.Run("DeleteErr is returned as is", func(t *testing.T) {
		f := clustertest.New(dev)
		f.DeleteErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev.Ref, "x", nil)
		if err := f.Delete(ctx, dev.Ref, dedicated(t, dev.Ref)); err != f.DeleteErr {
			t.Errorf("Delete error = %v, want DeleteErr", err)
		}
	})
}

func TestTheJournalIsInOrderAndACopy(t *testing.T) {
	f := clustertest.New()
	req := request(t, "dev")
	if err := f.Create(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(context.Background(), req.Name, req.Kubeconfig); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if len(calls) != 2 || calls[0].Op != cluster.OpCreate || calls[1].Op != cluster.OpDelete {
		t.Fatalf("Calls = %v, want create then delete", calls)
	}
	calls[0].Name = "changed"
	if f.Calls()[0].Name != "dev" {
		t.Error("Calls returns the journal itself")
	}
}

func TestTheFakeCapabilities(t *testing.T) {
	caps := clustertest.New().Capabilities()
	for _, p := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2} {
		if !caps.RunsOn(p) {
			t.Errorf("the fake does not run on %s", p)
		}
	}
	for _, p := range []cluster.Platform{cluster.PlatformDarwin, cluster.PlatformWSL1, cluster.PlatformWindows} {
		if caps.RunsOn(p) {
			t.Errorf("the fake runs on %s", p)
		}
	}
	for _, op := range []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete} {
		if !caps.Supports(op) {
			t.Errorf("the fake does not support %s", op)
		}
	}
	if caps.Supports(cluster.OpStop) || caps.Supports(cluster.OpStart) {
		t.Error("the fake claims to stop and start clusters")
	}
	if _, isStopper := any(clustertest.New()).(cluster.Stopper); isStopper {
		t.Error("the fake is a Stopper while it does not claim OpStop")
	}

	custom := cluster.Capabilities{Platforms: []cluster.Platform{cluster.PlatformDarwin}}
	f := clustertest.New()
	f.Caps = custom
	if got := f.Capabilities(); !got.RunsOn(cluster.PlatformDarwin) || got.RunsOn(cluster.PlatformLinux) {
		t.Errorf("Capabilities = %v, want the Caps field", got)
	}
}

func TestOwnsContainer(t *testing.T) {
	f := clustertest.New()
	if got := f.NodeLabelKeys(); !slices.Equal(got, []string{clustertest.NodeLabel}) {
		t.Errorf("NodeLabelKeys = %q, want [%q]", got, clustertest.NodeLabel)
	}
	if clustertest.NodeLabel != "devdesk.test/cluster" {
		t.Errorf("NodeLabel = %q", clustertest.NodeLabel)
	}
	tests := []struct {
		name   string
		labels map[string]string
		want   string
		ok     bool
	}{
		{"a node of dev", clustertest.NodeLabels("dev"), "dev", true},
		{"a node of another cluster", clustertest.NodeLabels("other"), "other", true},
		{"nil labels", nil, "", false},
		{"empty labels", map[string]string{}, "", false},
		{"other labels", map[string]string{"com.docker.compose.project": "shop"}, "", false},
		{"the key with an empty value", map[string]string{clustertest.NodeLabel: ""}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := f.OwnsContainer(tt.labels)
			if got != tt.want || ok != tt.ok {
				t.Errorf("OwnsContainer = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestInstallRegistersTheFakeAndTheCleanupRemovesIt(t *testing.T) {
	prev := cluster.SwapOpenersForTest(map[string]cluster.Opener{}) // start from an empty registry
	t.Cleanup(func() { cluster.SwapOpenersForTest(prev) })

	f := clustertest.New()
	t.Run("installed", func(t *testing.T) {
		clustertest.Install(t, f)
		for _, value := range []string{"", cluster.DefaultBackend} {
			b, err := cluster.Open(value, cluster.Env{Engine: engine.Podman})
			if err != nil || b != cluster.Backend(f) {
				t.Errorf("Open(%q) = (%v, %v), want the fake", value, b, err)
			}
		}
	})
	if _, err := cluster.Open("", cluster.Env{Engine: engine.Docker}); !errors.Is(err, cluster.ErrBackendNotLinked) {
		t.Errorf("after the test's cleanup, Open = %v, want ErrBackendNotLinked", err)
	}
}

// A *Stopping installed through Install is opened as itself: the router finds its cluster.Stopper.
func TestInstallKeepsAStoppingFakeAStopper(t *testing.T) {
	prev := cluster.SwapOpenersForTest(map[string]cluster.Opener{})
	t.Cleanup(func() { cluster.SwapOpenersForTest(prev) })

	s := clustertest.NewStopping()
	clustertest.Install(t, s)
	b, err := cluster.Open("", cluster.Env{Engine: engine.Docker})
	if err != nil || b != cluster.Backend(s) {
		t.Fatalf("Open = (%v, %v), want the stopping fake", b, err)
	}
	if _, ok := b.(cluster.Stopper); !ok {
		t.Error("the installed backend lost its cluster.Stopper")
	}
}

// Run with -race (mise run test-race): List may run while a creation does.
func TestConcurrentCreateAndList(t *testing.T) {
	f := clustertest.New()
	const creations = 8
	var wg sync.WaitGroup
	for i := range creations {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = f.Create(context.Background(), request(t, fmt.Sprintf("c%d", i)), nil)
		}()
		go func() {
			defer wg.Done()
			_, _ = f.List(context.Background())
			_ = f.Calls()
		}()
	}
	wg.Wait()
	if listed, _ := f.List(context.Background()); len(listed) != creations {
		t.Errorf("List = %d clusters, want %d", len(listed), creations)
	}
	if got := len(f.Calls()); got != creations {
		t.Errorf("Calls = %d, want %d", got, creations)
	}
}
