package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/containers"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), PR A, step 4: the router gives the Containers view the recognizer of the
// cluster backend, so a node of a local cluster is recognized from the first list, whether or not
// :clusters was ever opened.
//
// Contracts these tests fix (what the code must provide in internal/app, file cluster_nodes.go):
//
//	func (a *App) clusterNodes() cluster.NodeRecognizer
//	// createView: containers.New(a.config).WithClusterNodes(a.clusterNodes())
//
//   - it is cluster.NodeRecognizerFor(a.config.Kubernetes.Backend, engine.Current().Name): Open with the
//     engine alone, in Update, with NO I/O (no Detect, no List, no engine call) and independent of the
//     lazy detection of OC-61a (nothing is asked of shared.State.Clusters);
//   - a backend that is unknown, not linked or cannot be opened, and a key engine.ValidLabelKey refuses
//     (the key goes into a template), give the zero recognizer: the view then asks for nothing more and
//     recognizes nothing. A refused key is logged once; the log never holds a container's value;
//   - the view is built again at every context switch (reinitializeViews), so the recognizer follows the
//     kubernetes.backend of the new context; a saved change of engine does not touch it (the key does not
//     depend on the engine).
//
// What a test can observe of the view from here is its footer: a container carrying the value the
// recognizer knows reads `Node of cluster '<name>'`. No test here calls t.Parallel (the registry, the
// engine and the log are global).

// nodeList is a list with one node and one container that is not.
func nodeList() containers.ContainersListMsg {
	return containers.ContainersListMsg{LabelsRead: true, Containers: []docker.Container{
		{ID: "aaaa111122223333", Name: "dev-control-plane", Image: "kindest/node", State: "running", NodeLabel: "dev"},
		{ID: "bbbb111122223333", Name: "web", Image: "nginx", State: "running"},
	}}
}

type containersFooterView interface{ RenderFooter(int) string }

// containersRouter is a router on the Containers view (built by the router itself, as a command
// does), fed with nodeList. The cursor is on dev-control-plane, the first row.
func containersRouter(t *testing.T) *App {
	t.Helper()
	a := routerAt(t, &fakeView{}, 180, 40)
	delete(a.views, command.ViewDashboard)
	a.createView(command.ViewContainers)
	a.currentView = command.ViewContainers
	a.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	a.Update(nodeList())
	return a
}

// footerOfContainers is the text of the footer of the Containers view, on one line.
func footerOfContainers(t *testing.T, a *App) string {
	t.Helper()
	view, ok := a.views[command.ViewContainers].(containersFooterView)
	if !ok {
		t.Fatalf("the Containers view is %T, it renders no footer", a.views[command.ViewContainers])
	}
	return strings.Join(strings.Fields(ansi.Strip(view.RenderFooter(180))), " ")
}

func sayNode(footer string) bool { return strings.Contains(footer, "Node of cluster 'dev'") }

// keyed is a backend whose node label keys a test sets.
type keyed struct {
	cluster.Backend
	keys []string
}

func (k keyed) NodeLabelKeys() []string { return k.keys }

// provide registers b as the only backend of the registry for the test.
func provide(t *testing.T, b cluster.Backend, seen *cluster.Env) {
	t.Helper()
	previous := cluster.SwapOpenersForTest(map[string]cluster.Opener{
		cluster.DefaultBackend: func(env cluster.Env) (cluster.Backend, error) {
			if seen != nil {
				*seen = env
			}
			return b, nil
		},
	})
	t.Cleanup(func() { cluster.SwapOpenersForTest(previous) })
}

func TestTheContainersViewGetsTheNodeRecognizerOfTheBackend(t *testing.T) {
	clustertest.Install(t, clustertest.New())
	a := containersRouter(t)

	if got := a.clusterNodes().Key(); got != clustertest.NodeLabel {
		t.Errorf("clusterNodes().Key() = %q, want the key of the backend %q", got, clustertest.NodeLabel)
	}
	if got := footerOfContainers(t, a); !sayNode(got) {
		t.Errorf("footer = %q, want the view to say the first row is a node of dev: it was not given the recognizer", got)
	}
	a.Update(testutil.Key("down"))
	if got := footerOfContainers(t, a); strings.Contains(got, "Node of cluster") {
		t.Errorf("cursor on web: footer = %q, a container with no label is never a node", got)
	}
}

// The recognizer is built in Update, with no I/O: no tool, no engine, no journal entry. The lazy
// detection of OC-61a is not involved (it would start the tool).
func TestBuildingTheRecognizerRunsNoTool(t *testing.T) {
	fake := clustertest.New()
	clustertest.Install(t, fake)
	t.Setenv("PATH", t.TempDir()) // no engine, no tool: a start would fail the test through the guards

	a := containersRouter(t)
	a.clusterNodes()

	if fake.DetectCalls() != 0 || fake.ListCalls() != 0 {
		t.Errorf("Detect was called %d times and List %d: building the recognizer must start no tool", fake.DetectCalls(), fake.ListCalls())
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("the fake backend was asked %v, want nothing", calls)
	}
	if a.sharedState.Clusters != nil {
		t.Errorf("shared.State.Clusters = %+v: the recognizer must not start the detection of the prerequisites", a.sharedState.Clusters)
	}
}

// Opened for the engine in use, with nothing configured: what a label means does not depend on how
// the engine is configured.
func TestTheRecognizerIsBuiltForTheEngineInUse(t *testing.T) {
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(engine.Podman))
	var seen cluster.Env
	provide(t, clustertest.New(), &seen)
	a := routerAt(t, &fakeView{}, 180, 40)
	a.config.App.ContainerEngine = "/opt/engines/podman"

	r := a.clusterNodes()

	if seen.Engine != engine.Podman || seen.Configured != "" {
		t.Errorf("the backend was opened with %+v, want {Engine: podman, Configured: \"\"}", seen)
	}
	if r.Key() != clustertest.NodeLabel {
		t.Errorf("Key() = %q, want %q", r.Key(), clustertest.NodeLabel)
	}
}

// containersAgain builds the Containers view after a context switch, the way the router does when the
// user goes there: a switch drops every view (reinitializeViews builds only the one on screen, and with no
// forge to log in to that is the auth view), so the next time the view exists it was built from the
// configuration of the new context.
func containersAgain(t *testing.T, a *App, cfg *config.Config, name string) {
	t.Helper()
	a.Update(ContextSwitchCompleteMsg{ContextName: name, Config: cfg})
	if _, kept := a.views[command.ViewContainers]; kept {
		t.Fatal("the Containers view survived a context switch: it keeps the recognizer of the context before")
	}
	a.currentView = command.ViewContainers
	a.createView(command.ViewContainers)
	a.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	a.Update(nodeList())
}

// A context switch builds the views again, so the recognizer follows the new context's backend.
func TestAContextSwitchRebuildsTheRecognizer(t *testing.T) {
	clustertest.Install(t, clustertest.New())
	a := containersRouter(t)
	if !sayNode(footerOfContainers(t, a)) {
		t.Fatalf("setup: the view does not recognize the node: %q", footerOfContainers(t, a))
	}

	// A context whose kubernetes.backend is not one the build knows: no recognizer.
	cfg := testConfig()
	cfg.Kubernetes.Backend = "k3d"
	containersAgain(t, a, cfg, "work")
	if got := footerOfContainers(t, a); strings.Contains(got, "Node of cluster") {
		t.Errorf("after a switch to a context with an unknown backend the footer = %q, want no node line", got)
	}
	if a.clusterNodes().Key() != "" {
		t.Errorf("clusterNodes().Key() = %q with an unknown backend, want none", a.clusterNodes().Key())
	}

	// And back to a context that names the backend: it recognizes again.
	containersAgain(t, a, testConfig(), "home")
	if got := footerOfContainers(t, a); !sayNode(got) {
		t.Errorf("after a switch back the footer = %q, want the node line again", got)
	}
}

// No backend linked (a build without it, or a test that installed none): nothing is recognized and
// the view asks the engine for nothing more.
func TestNoBackendGivesAViewThatRecognizesNothing(t *testing.T) {
	previous := cluster.SwapOpenersForTest(nil)
	t.Cleanup(func() { cluster.SwapOpenersForTest(previous) })
	a := containersRouter(t)

	if got := a.clusterNodes().Key(); got != "" {
		t.Errorf("clusterNodes().Key() = %q with no backend linked, want none", got)
	}
	if got := footerOfContainers(t, a); strings.Contains(got, "Node of cluster") {
		t.Errorf("footer = %q, a build with no backend recognizes no node", got)
	}
}

func TestAnUnknownBackendGivesTheZeroRecognizer(t *testing.T) {
	clustertest.Install(t, clustertest.New())
	a := routerAt(t, &fakeView{}, 180, 40)
	a.config.Kubernetes.Backend = "k3d"

	if got := a.clusterNodes().Key(); got != "" {
		t.Errorf("clusterNodes().Key() = %q for an unknown backend, want none", got)
	}
}

// The key goes into a template: one that could break it is refused, the zero recognizer is given
// (the view asks for nothing more), and the refusal is logged ONCE.
func TestAKeyTheEngineRuleRefusesGivesTheZeroRecognizer(t *testing.T) {
	for _, key := range []string{`a"b`, `a}}{{`, `a\b`, "-a", "a b", "", strings.Repeat("a", 254)} {
		t.Run(strings.ReplaceAll(key[:min(len(key), 10)], " ", "_"), func(t *testing.T) {
			provide(t, keyed{Backend: clustertest.New(), keys: []string{key}}, nil)
			a := routerAt(t, &fakeView{}, 180, 40)
			logged := captureLog(t)

			r := a.clusterNodes()

			if r.Key() != "" {
				t.Errorf("Key() = %q for a refused key, want none", r.Key())
			}
			if name, ok := r.ClusterOf("dev"); ok || name != "" {
				t.Errorf("ClusterOf(dev) = (%q, %v) for a refused key, want (\"\", false)", name, ok)
			}
			if key != "" {
				if lines := strings.Count(strings.TrimSpace(logged.String()), "\n") + 1; strings.TrimSpace(logged.String()) == "" || lines != 1 {
					t.Errorf("the refusal was logged as %q, want exactly one line", logged.String())
				}
			}
		})
	}
}

// A key the rule accepts is carried as the backend gave it.
func TestAKeyTheEngineRuleAcceptsIsCarriedAsItIs(t *testing.T) {
	provide(t, keyed{Backend: clustertest.New(), keys: []string{"example.com/node_key-1"}}, nil)
	a := routerAt(t, &fakeView{}, 180, 40)
	logged := captureLog(t)

	if got := a.clusterNodes().Key(); got != "example.com/node_key-1" {
		t.Errorf("Key() = %q, want the key of the backend", got)
	}
	if strings.TrimSpace(logged.String()) != "" {
		t.Errorf("a valid key logged %q, want nothing", logged.String())
	}
}
