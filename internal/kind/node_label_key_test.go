package kind

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-86 (DEVDESK-973), PR A, step 3: the Containers view asks the engine for the value of
// NodeLabelKeys()[0] and reads it as the name of the cluster. For this backend that key is the
// label that holds the cluster name, and it goes into a `ps` template, so it must pass the rule
// the engine applies to a key before it builds a template (engine.ValidLabelKey).
//
// clustertest.CheckBackend holds the generic contract (conformance_test.go runs it for this
// backend); these two tests hold what is specific to the tool.

func TestTheFirstNodeLabelKeyIsTheClusterLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		keys := open(t, shape).NodeLabelKeys()
		if len(keys) == 0 {
			t.Fatal("NodeLabelKeys() is empty: the view would recognize no node")
		}
		if keys[0] != labelCluster {
			t.Errorf("NodeLabelKeys()[0] = %q, want the cluster label %q: the value of the first key names the cluster", keys[0], labelCluster)
		}
	})
}

// The first key becomes part of a template: it is the one the engine rule must accept, and the
// recognizer built from the backend carries it as it is.
func TestTheNodeLabelKeyPassesTheEngineKeyRule(t *testing.T) {
	for _, key := range openDocker(t).NodeLabelKeys() {
		if !engine.ValidLabelKey(key) {
			t.Errorf("node label key %q is refused by engine.ValidLabelKey: it could not be asked of the engine", key)
		}
	}
	if !engine.ValidLabelKey(labelCluster) {
		t.Errorf("the cluster label %q is refused by engine.ValidLabelKey", labelCluster)
	}
}

// What the view will read is the cluster name from the label value, through the backend: a node
// carries the cluster label with the cluster's name, and nothing else is a node.
func TestTheRecognizerOfThisBackendReadsTheClusterLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := cluster.RecognizerOf(open(t, shape))

		if r.Key() != labelCluster {
			t.Errorf("Key() = %q, want %q", r.Key(), labelCluster)
		}
		if name, ok := r.ClusterOf("dev"); name != "dev" || !ok {
			t.Errorf("ClusterOf(dev) = (%q, %v), want (dev, true)", name, ok)
		}
		if name, ok := r.ClusterOf(""); name != "" || ok {
			t.Errorf("ClusterOf(\"\") = (%q, %v), want (\"\", false)", name, ok)
		}
	})
}
