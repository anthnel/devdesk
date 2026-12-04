package clustertest_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-86 (DEVDESK-973), PR A, step 3: the Containers view reads the FIRST key of NodeLabelKeys as
// the label that names a node's cluster. The interface says nothing of that order today, so the
// conformance suite holds it for every backend (checkNodeLabelKey):
//
//   - NodeLabelKeys() is not empty and its first key is not empty;
//   - OwnsContainer({keys[0]: "c1"}) is ("c1", true): the value of the first key names the cluster;
//   - OwnsContainer({keys[0]: ""}) is false: an empty value is no node;
//   - OwnsContainer({keys[i]: "x"}) is false for every other key: only the first key names a node.
//
// Each case below is a backend that breaks one of these, and the suite must report it (the other
// checks are untouched: a backend that conforms stays green, TestTheFakeConforms). A backend with no
// key must not panic the suite either: the check reports it, it does not index an empty slice.

// withKeys is a conforming backend (the fake) whose node label keys and ownership a test replaces.
type withKeys struct {
	cluster.Backend
	keys []string
	owns func(map[string]string) (string, bool)
}

func (w withKeys) NodeLabelKeys() []string { return w.keys }

func (w withKeys) OwnsContainer(labels map[string]string) (string, bool) {
	if w.owns != nil {
		return w.owns(labels)
	}
	return w.Backend.OwnsContainer(labels)
}

func TestCheckBackendRefusesABackendWhoseFirstKeyIsNotTheClusterLabel(t *testing.T) {
	const cl, role = clustertest.NodeLabel, "devdesk.test/role"
	// ownsAny claims every label of any key it is given a value for.
	ownsAny := func(labels map[string]string) (string, bool) {
		for _, v := range labels {
			if v != "" {
				return v, true
			}
		}
		return "", false
	}

	tests := []struct {
		name string
		open func(testing.TB) cluster.Backend
	}{
		{"the role label is listed first and the cluster label second", func(testing.TB) cluster.Backend {
			// OwnsContainer still reads the cluster label, as a tool that lists its keys in the other order does.
			return withKeys{Backend: clustertest.New(), keys: []string{role, cl}}
		}},
		{"no key at all", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: nil}
		}},
		{"an empty list of keys", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{}}
		}},
		{"an empty first key", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{"", cl}}
		}},
		{"the first key does not name the cluster", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{"devdesk.test/other"}}
		}},
		{"an empty value is claimed", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{cl}, owns: func(labels map[string]string) (string, bool) {
				if _, ok := labels[cl]; ok {
					return labels[cl], true // even when the value is empty
				}
				return "", false
			}}
		}},
		{"a second key alone is claimed", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{cl, role}, owns: ownsAny}
		}},
		{"the cluster is named by another value than the one of the first key", func(testing.TB) cluster.Backend {
			return withKeys{Backend: clustertest.New(), keys: []string{cl}, owns: func(labels map[string]string) (string, bool) {
				if labels[cl] == "" {
					return "", false
				}
				return "someone-else", true
			}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if problems := problemsOf(t, tt.open); len(problems) == 0 {
				t.Error("CheckBackend reported nothing: the suite does not hold the contract of NodeLabelKeys()[0]")
			}
		})
	}
}

// A backend with the keys of a real tool (the cluster label first, then another that names no
// cluster by itself) conforms.
func TestCheckBackendAcceptsAFirstKeyThatNamesTheCluster(t *testing.T) {
	const cl, role = clustertest.NodeLabel, "devdesk.test/role"
	open := func(testing.TB) cluster.Backend {
		return withKeys{Backend: clustertest.New(), keys: []string{cl, role}}
	}
	if problems := problemsOf(t, open); len(problems) != 0 {
		t.Errorf("CheckBackend reported on a conforming backend with two keys: %q", problems)
	}
}
