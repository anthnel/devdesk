package kind

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1 (DEVDESK-970), step 1.5: the backend runs the conformance suite every backend runs
// (clustertest.CheckBackend): with a context that ended, an invalid request, the zero name and a
// kubeconfig that is not the dedicated one, none of the four methods may start anything. Since
// OC-59b3b the suite runs against a Create that does the work: it must answer the context and the
// input BEFORE it looks at the machine (plan E1 (1) and (2)).

// TestConformance runs the suite with fakecli installed and NO exchange: the suite calls every
// method with a context that already ended, an invalid request, a zero name and a kubeconfig that
// is not the dedicated one, and none of these may start anything.
func TestConformance(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman)
		clustertest.CheckBackend(t, func(t testing.TB) cluster.Backend { return open(t, shape) })
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("the conformance suite started %d process(es) (%v), want none", n, toolsRun(fake))
		}
	})
}

func validRequest(t testing.TB) (cluster.Request, string) {
	t.Helper()
	// Delete expects the dedicated path to be the one of the user's own home (review M2 of 59b2).
	home := privateHome(t)
	name := mustNewName(t, "dev")
	path, err := cluster.KubeconfigPath(home, name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: path}, home
}

// OC-59b3b (DEVDESK-970): Create is offered. TestCreateIsNotOfferedYet (which pinned D52: a valid creation
// refused with `not supported yet`, nothing started, nothing written) is replaced by the declaration
// below and by create_test.go, which pins what Create does.
func TestCreateIsOffered(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		if !open(t, shape).Capabilities().Supports(cluster.OpCreate) {
			t.Error("the backend does not declare the creation it offers since OC-59b3b: a view would grey N")
		}
	})
}

// Validation comes first (the order CheckBackend relies on): an invalid request is refused for
// its own reason, never with the "not offered yet" failure.
func TestInvalidInputIsRefusedForItsOwnReason(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, nil, toolBinary, shape.Name)
		b := open(t, shape)
		req, home := validRequest(t)

		check := func(what string, err error, want error) {
			t.Helper()
			if err == nil {
				t.Errorf("%s was accepted", what)
				return
			}
			var classified *cluster.Error
			if errors.As(err, &classified) {
				t.Errorf("%s = %v: a classified failure, want the reason of the input", what, err)
			}
			if want != nil && !errors.Is(err, want) {
				t.Errorf("%s = %v, want an error that matches %v", what, err, want)
			}
			assertNeutral(t, err)
		}
		check("Create of the zero request", b.Create(context.Background(), cluster.Request{}, nil), cluster.ErrInvalidName)
		check("Delete of the zero name", b.Delete(context.Background(), cluster.Name{}, req.Kubeconfig), nil)
		check("Delete of ~/.ssh/config", b.Delete(context.Background(), req.Name, filepath.Join(home, ".ssh", "config")), cluster.ErrKubeconfigPath)
		check("Delete of ~/.kube/config", b.Delete(context.Background(), req.Name, filepath.Join(home, ".kube", "config")), cluster.ErrKubeconfigPath)
		bad := req
		bad.Kubeconfig = filepath.Join(home, ".kube", "config")
		check("Create with another kubeconfig", b.Create(context.Background(), bad, nil), cluster.ErrKubeconfigPath)

		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started for invalid input, want none", n)
		}
	})
}

// D9 (decision Q3), in every call: an engine configured by a path that is not the file the tool
// would find on PATH is refused, nothing started; the same file is fine.
func TestAnEngineConfiguredByAnotherPathIsRefusedByEveryCall(t *testing.T) {
	shape := useEngine(t, engine.Podman)
	fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, ""),
		kindExchange([]string{"version"}, measuredVersion033, podmanPreamble(shape), 0)))

	other := filepath.Join(t.TempDir(), "podman") // a file nobody put there: not the one on PATH
	b, err := Open(cluster.Env{Engine: engine.Podman, Configured: other})
	if err != nil {
		t.Fatalf("Open(%s) = %v: a path whose name is podman is judged at Open by its name only", other, err)
	}
	if _, err := b.List(context.Background()); !errors.Is(err, cluster.ErrEngineNotSupported) {
		t.Errorf("List with another podman = %v, want ErrEngineNotSupported", err)
	} else {
		assertNeutral(t, err)
	}
	if _, err := b.Detect(context.Background()); !errors.Is(err, cluster.ErrEngineNotSupported) {
		t.Errorf("Detect with another podman = %v, want ErrEngineNotSupported", err)
	}
	if n := len(fake.Invocations()); n != 0 {
		t.Errorf("%d process(es) started with an engine the tool would not use: %v", n, toolsRun(fake))
	}

	// The very file the tool finds on PATH, named by its path: accepted.
	onPath, err := exec.LookPath("podman")
	if err != nil {
		t.Fatal(err)
	}
	same, err := Open(cluster.Env{Engine: engine.Podman, Configured: onPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := same.List(context.Background()); err != nil {
		t.Errorf("List with the same podman, by its path = %v, want it listed", err)
	}
	if !slices.Contains(toolsRun(fake), toolBinary) {
		t.Errorf("processes started = %v, want the tool to have run", toolsRun(fake))
	}
}
