package kind

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1 (DEVDESK-970), step 1.5: the backend runs the conformance suite every backend runs
// (clustertest.CheckBackend), and, in this PR, Create and Delete are validated and then refused
// (plan D52): a backend that declares only what it does, so OC-61a and OC-62 can bind to it
// before 59b2 and 59b3 deliver.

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
	home := t.TempDir()
	name := mustNewName(t, "dev")
	path, err := cluster.KubeconfigPath(home, name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: path}, home
}

// D52: a valid request is refused, ClassUnknown, with nothing started and nothing written: not
// the file, not even the ~/.kube that 59b2 will prepare.
func TestCreateAndDeleteAreNotOfferedYet(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, nil, toolBinary, shape.Name)
		b := open(t, shape)
		req, home := validRequest(t)

		progress := func(step cluster.Step) { t.Errorf("progress(%v) was called by an operation that starts nothing", step) }
		err := b.Create(context.Background(), req, progress)
		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
		if classified.UserMessage() != cluster.MsgFailed || !strings.Contains(classified.LogText(), "not supported yet") {
			t.Errorf("create: (%q, %q), want the generic sentence and a log that says not supported yet", classified.UserMessage(), classified.LogText())
		}
		assertNeutral(t, err)

		err = b.Delete(context.Background(), req.Name, req.Kubeconfig)
		classified = wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
		if classified.UserMessage() != cluster.MsgFailed || !strings.Contains(classified.LogText(), "not supported yet") {
			t.Errorf("delete: (%q, %q), want the generic sentence and a log that says not supported yet", classified.UserMessage(), classified.LogText())
		}
		assertNeutral(t, err)

		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
		if _, err := os.Stat(filepath.Join(home, ".kube")); !os.IsNotExist(err) {
			t.Errorf("~/.kube exists or cannot be read (%v): an operation that is not offered writes nothing", err)
		}
		caps := b.Capabilities()
		if caps.Supports(cluster.OpCreate) || caps.Supports(cluster.OpDelete) {
			t.Error("the backend declares an operation it refuses")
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
		kindExchange([]string{"version"}, documentedVersion033, podmanPreamble(shape), 0)))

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
	same, err := Open(cluster.Env{Engine: engine.Podman, Configured: filepath.Join(fake.Dir(), "podman")})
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
