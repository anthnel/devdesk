package cluster_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a1 (DEVDESK-880), step 3: the identity of a cluster creation in the jobs registry. The target
// is what the router addresses transitions to and what the row of the cluster is looked up by; the
// display is what `:jobs` and the footer print. No word of the cluster tool (guard G10: the cluster
// package is in its perimeter).
//
// Needs: func (n Name) JobTarget() string; func (n Name) JobDisplay() string (name.go).

func TestJobTargetAndDisplay(t *testing.T) {
	for _, tc := range []struct {
		name, target, display string
	}{
		{"dev", "cluster:dev", "cluster 'dev'"},
		{"dev-2", "cluster:dev-2", "cluster 'dev-2'"},
		{"a", "cluster:a", "cluster 'a'"},
		{strings.Repeat("a", 49), "cluster:" + strings.Repeat("a", 49), "cluster '" + strings.Repeat("a", 49) + "'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := cluster.ParseNewName(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if got := n.JobTarget(); got != tc.target {
				t.Errorf("JobTarget() = %q, want %q", got, tc.target)
			}
			if got := n.JobDisplay(); got != tc.display {
				t.Errorf("JobDisplay() = %q, want %q", got, tc.display)
			}
		})
	}
}

func TestTheZeroNameHasNoJobIdentity(t *testing.T) {
	var zero cluster.Name
	if got := zero.JobTarget(); got != "" {
		t.Errorf("zero.JobTarget() = %q, want empty: a target of \"cluster:\" would match every row", got)
	}
	if got := zero.JobDisplay(); got != "" {
		t.Errorf("zero.JobDisplay() = %q, want empty", got)
	}
}

// ParseName (a name of a listed cluster, any case the tool accepts) gives the same identity as
// ParseNewName for the same text: the row of a cluster and its creation meet on one target.
func TestAListedNameAndANewNameShareTheirJobTarget(t *testing.T) {
	listed, err := cluster.ParseName("dev")
	if err != nil {
		t.Fatal(err)
	}
	created, err := cluster.ParseNewName("dev")
	if err != nil {
		t.Fatal(err)
	}
	if listed.JobTarget() != created.JobTarget() {
		t.Errorf("%q and %q: the row and its creation would not meet", listed.JobTarget(), created.JobTarget())
	}
}
