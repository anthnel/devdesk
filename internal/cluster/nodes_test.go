package cluster_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-86 (DEVDESK-973), PR A, step 3: the Containers view tells the nodes of a local cluster from
// the value of ONE label, the first key the backend names. The view never sees a backend, only
// this value.
//
// Contracts these tests fix (what the code must provide in internal/cluster, file nodes.go):
//
//	type NodeRecognizer struct{ ... }                       // the zero value recognizes nothing
//	func RecognizerOf(b Backend) NodeRecognizer             // zero for a nil b, or one with no usable key
//	func (r NodeRecognizer) Key() string                    // NodeLabelKeys()[0]; "" when it recognizes nothing
//	func (r NodeRecognizer) ClusterOf(value string) (string, bool)
//	func NodeRecognizerFor(backendValue, engineName string) (NodeRecognizer, error)
//
//   - ClusterOf asks the backend's OwnsContainer with exactly the one label {Key(): value}: the
//     backend decides what a node is, never DevDesk (an empty value, and the zero value, are
//     ("", false));
//   - NodeRecognizerFor is cluster.Open for the engine in use with Configured left empty (what a
//     label means does not depend on how the engine is configured) and does NO I/O: no Detect, no
//     List, no engine call, no journal entry on the fake. Its errors are Open's (ErrUnknownBackend,
//     ErrBackendNotLinked, ErrInvalidEngine) with the zero value.
//
// A test that installs a backend touches global state: no t.Parallel.

// nodeKeys is a backend whose node label keys and ownership a test sets.
type nodeKeys struct {
	cluster.Backend
	keys []string
	owns func(map[string]string) (string, bool)
}

func (n nodeKeys) NodeLabelKeys() []string { return n.keys }

func (n nodeKeys) OwnsContainer(labels map[string]string) (string, bool) {
	if n.owns != nil {
		return n.owns(labels)
	}
	return n.Backend.OwnsContainer(labels)
}

func TestTheZeroRecognizerRecognizesNothing(t *testing.T) {
	var r cluster.NodeRecognizer
	if got := r.Key(); got != "" {
		t.Errorf("Key() of the zero value = %q, want none", got)
	}
	for _, value := range []string{"dev", "", "x y", clustertest.NodeLabel} {
		if name, ok := r.ClusterOf(value); ok || name != "" {
			t.Errorf("ClusterOf(%q) of the zero value = (%q, %v), want (\"\", false)", value, name, ok)
		}
	}
}

func TestRecognizerOfAMissingBackendRecognizesNothing(t *testing.T) {
	r := cluster.RecognizerOf(nil)
	if r.Key() != "" {
		t.Errorf("Key() = %q for no backend, want none", r.Key())
	}
	if name, ok := r.ClusterOf("dev"); ok || name != "" {
		t.Errorf("ClusterOf(dev) = (%q, %v) for no backend, want (\"\", false)", name, ok)
	}
}

func TestRecognizerOfReadsTheFirstNodeLabelKey(t *testing.T) {
	r := cluster.RecognizerOf(clustertest.New())

	if got := r.Key(); got != clustertest.NodeLabel {
		t.Errorf("Key() = %q, want %q", got, clustertest.NodeLabel)
	}
	for value, want := range map[string]struct {
		name string
		ok   bool
	}{
		"dev":      {"dev", true},
		"a-b.c":    {"a-b.c", true},
		"-x":       {"-x", true}, // the backend decides, not the rules DevDesk applies to a name it creates
		"":         {"", false},
		"Dev Prod": {"Dev Prod", true},
	} {
		name, ok := r.ClusterOf(value)
		if name != want.name || ok != want.ok {
			t.Errorf("ClusterOf(%q) = (%q, %v), want (%q, %v)", value, name, ok, want.name, want.ok)
		}
	}
}

// With several keys (the tool names the cluster label first and others after), the first is the
// one read: the recognizer never asks about the others.
func TestRecognizerOfUsesOnlyTheFirstKey(t *testing.T) {
	const first, second = "x.test/cluster", "x.test/role"
	var asked []map[string]string
	b := nodeKeys{Backend: clustertest.New(), keys: []string{first, second}, owns: func(labels map[string]string) (string, bool) {
		asked = append(asked, maps.Clone(labels))
		v := labels[first]
		return v, v != ""
	}}

	r := cluster.RecognizerOf(b)

	if r.Key() != first {
		t.Fatalf("Key() = %q, want the first key %q", r.Key(), first)
	}
	if name, ok := r.ClusterOf("dev"); name != "dev" || !ok {
		t.Errorf("ClusterOf(dev) = (%q, %v), want (dev, true)", name, ok)
	}
	for _, labels := range asked {
		if len(labels) != 1 || labels[first] != "dev" {
			t.Errorf("OwnsContainer was asked %v, want exactly the one label {%s: dev}", labels, first)
		}
	}
	if len(asked) == 0 {
		t.Error("OwnsContainer was never asked: the backend decides what a node is")
	}
}

// OwnsContainer decides: a value it refuses is no node, and the name it answers is the cluster's.
func TestTheBackendDecidesWhichValueIsANode(t *testing.T) {
	const key = "x.test/cluster"
	b := nodeKeys{Backend: clustertest.New(), keys: []string{key}, owns: func(labels map[string]string) (string, bool) {
		v := labels[key]
		if !strings.HasPrefix(v, "k-") {
			return "", false
		}
		return strings.ToUpper(strings.TrimPrefix(v, "k-")), true
	}}
	r := cluster.RecognizerOf(b)

	if name, ok := r.ClusterOf("k-dev"); name != "DEV" || !ok {
		t.Errorf("ClusterOf(k-dev) = (%q, %v), want (DEV, true): the answer of OwnsContainer, not the value", name, ok)
	}
	if name, ok := r.ClusterOf("other"); name != "" || ok {
		t.Errorf("ClusterOf(other) = (%q, %v), want (\"\", false): the backend refused it", name, ok)
	}
}

// An empty value is no node whatever the backend answers: a container with the label empty carries no
// cluster, and the recognizer does not rely on every backend refusing it.
func TestAnEmptyValueIsNeverANode(t *testing.T) {
	const key = "x.test/cluster"
	b := nodeKeys{Backend: clustertest.New(), keys: []string{key}, owns: func(map[string]string) (string, bool) { return "claimed", true }}

	if name, ok := cluster.RecognizerOf(b).ClusterOf(""); ok || name != "" {
		t.Errorf("ClusterOf(\"\") = (%q, %v) for a backend that claims everything, want (\"\", false)", name, ok)
	}
}

// A backend that names no key (or an empty one) gives a recognizer that recognizes nothing: there is
// no label to ask the engine for.
func TestARecognizerWithNoUsableKeyRecognizesNothing(t *testing.T) {
	for name, keys := range map[string][]string{"nil": nil, "empty": {}, "an empty first key": {""}, "an empty first key then one": {"", "x.test/cluster"}} {
		b := nodeKeys{Backend: clustertest.New(), keys: keys}
		r := cluster.RecognizerOf(b)
		if r.Key() != "" {
			t.Errorf("%s: Key() = %q, want none", name, r.Key())
		}
		if got, ok := r.ClusterOf("dev"); ok || got != "" {
			t.Errorf("%s: ClusterOf(dev) = (%q, %v), want (\"\", false)", name, got, ok)
		}
	}
}

// The recognizer is a copy of what it read: a backend that changes its keys later does not move it.
func TestARecognizerDoesNotFollowTheKeysOfItsBackend(t *testing.T) {
	keys := []string{"x.test/cluster"}
	b := nodeKeys{Backend: clustertest.New(), keys: keys, owns: func(labels map[string]string) (string, bool) {
		v := labels["x.test/cluster"]
		return v, v != ""
	}}
	r := cluster.RecognizerOf(b)
	keys[0] = "x.test/other"
	if r.Key() != "x.test/cluster" {
		t.Errorf("Key() = %q after the slice of the backend changed, want the key read at the start", r.Key())
	}
}

// ── NodeRecognizerFor ───────────────────────────────────────────────────────

// The router builds it in Update: no tool, no engine, nothing on the fake but its answer to
// NodeLabelKeys.
func TestNodeRecognizerForOpensWithoutIO(t *testing.T) {
	for _, engineName := range []string{engine.Docker, engine.Podman} {
		t.Run(engineName, func(t *testing.T) {
			fake := clustertest.New()
			clustertest.Install(t, fake)

			r, err := cluster.NodeRecognizerFor("", engineName)

			if err != nil {
				t.Fatalf("NodeRecognizerFor(\"\", %s) error = %v", engineName, err)
			}
			if r.Key() != clustertest.NodeLabel {
				t.Errorf("Key() = %q, want %q", r.Key(), clustertest.NodeLabel)
			}
			if name, ok := r.ClusterOf("dev"); name != "dev" || !ok {
				t.Errorf("ClusterOf(dev) = (%q, %v), want (dev, true)", name, ok)
			}
			if calls := fake.Calls(); len(calls) != 0 {
				t.Errorf("the fake was asked %v, want nothing: no creation, no deletion", calls)
			}
			if fake.DetectCalls() != 0 || fake.ListCalls() != 0 {
				t.Errorf("Detect called %d times, List %d: building a recognizer starts no tool", fake.DetectCalls(), fake.ListCalls())
			}
		})
	}
}

// The backend is opened for the engine in use, with Configured empty: what a label means does not
// depend on how the engine is configured, and a configured path must not make the recognizer fail.
func TestNodeRecognizerForOpensForTheEngineAloneWithNothingConfigured(t *testing.T) {
	var seen cluster.Env
	isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: openerOf(clustertest.New(), &seen)})

	if _, err := cluster.NodeRecognizerFor("", engine.Podman); err != nil {
		t.Fatalf("NodeRecognizerFor error = %v", err)
	}
	if seen.Engine != engine.Podman || seen.Configured != "" {
		t.Errorf("the backend was opened with %+v, want {Engine: podman, Configured: \"\"}", seen)
	}
}

// The value is kubernetes.backend as written: "" is the default backend.
func TestNodeRecognizerForResolvesTheBackendValue(t *testing.T) {
	clustertest.Install(t, clustertest.New())
	for _, value := range []string{"", cluster.DefaultBackend} {
		r, err := cluster.NodeRecognizerFor(value, engine.Docker)
		if err != nil || r.Key() != clustertest.NodeLabel {
			t.Errorf("NodeRecognizerFor(%q) = (key %q, %v), want the key of the default backend", value, r.Key(), err)
		}
	}
}

func TestNodeRecognizerForRefusesWhatOpenRefuses(t *testing.T) {
	clustertest.Install(t, clustertest.New())

	r, err := cluster.NodeRecognizerFor("k3d", engine.Docker)
	if !errors.Is(err, cluster.ErrUnknownBackend) {
		t.Errorf("an unknown backend: error = %v, want ErrUnknownBackend", err)
	}
	if r.Key() != "" {
		t.Errorf("an unknown backend gave the key %q, want the zero recognizer", r.Key())
	}

	for _, bad := range []string{"", "lxc", "/usr/bin/docker", "auto"} {
		r, err := cluster.NodeRecognizerFor("", bad)
		if !errors.Is(err, cluster.ErrInvalidEngine) {
			t.Errorf("engine %q: error = %v, want ErrInvalidEngine", bad, err)
		}
		if r.Key() != "" {
			t.Errorf("engine %q gave the key %q, want the zero recognizer", bad, r.Key())
		}
	}
}

func TestNodeRecognizerForWithNoBackendLinkedIsTheZeroRecognizer(t *testing.T) {
	isolateOpeners(t, nil) // an empty registry: a build without the backend

	r, err := cluster.NodeRecognizerFor("", engine.Docker)

	if !errors.Is(err, cluster.ErrBackendNotLinked) {
		t.Errorf("error = %v, want ErrBackendNotLinked", err)
	}
	if r.Key() != "" {
		t.Errorf("Key() = %q, want none", r.Key())
	}
	if name, ok := r.ClusterOf("dev"); ok || name != "" {
		t.Errorf("ClusterOf(dev) = (%q, %v), want (\"\", false)", name, ok)
	}
}
