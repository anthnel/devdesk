package cluster_test

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a review (I1): a profile that lists nodes must list a control plane. A tool that is given
// workers only has no API server to create; the refusal belongs to the neutral rules, with a fixed
// sentence, on the field `nodes` (the list, not one entry), and a profile with no node at all stays
// valid (the backend then creates its one default control plane).

const reasonNoControlPlane = "At least one node must be a control-plane"

func TestAProfileThatListsNodesNeedsAControlPlane(t *testing.T) {
	cp, w := cluster.NodeSpec{Role: cluster.RoleControlPlane}, cluster.NodeSpec{Role: cluster.RoleWorker}
	for _, tt := range []struct {
		name  string
		nodes []cluster.NodeSpec
		want  bool // accepted
	}{
		{"no node at all", nil, true},
		{"an empty list", []cluster.NodeSpec{}, true},
		{"one control plane", []cluster.NodeSpec{cp}, true},
		{"a worker then a control plane", []cluster.NodeSpec{w, cp}, true},
		{"two control planes and a worker", []cluster.NodeSpec{cp, cp, w}, true},
		{"one worker", []cluster.NodeSpec{w}, false},
		{"three workers", []cluster.NodeSpec{w, w, w}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Profile{Name: "dev", Nodes: tt.nodes}
			for what, err := range map[string]error{"Validate": p.Validate(), "ValidateContent": p.ValidateContent()} {
				if tt.want {
					if err != nil {
						t.Errorf("%s = %v, want the profile accepted", what, err)
					}
					continue
				}
				var perr *cluster.ProfileError
				if !errors.As(err, &perr) {
					t.Fatalf("%s = %v, want a *cluster.ProfileError", what, err)
				}
				if perr.Field != "nodes" || perr.Reason != reasonNoControlPlane {
					t.Errorf("%s: Field = %q, Reason = %q, want %q and %q", what, perr.Field, perr.Reason, "nodes", reasonNoControlPlane)
				}
				if !errors.Is(err, cluster.ErrInvalidProfile) {
					t.Errorf("%s: errors.Is(err, ErrInvalidProfile) is false", what)
				}
				if got := cluster.UserMessage(err); got != reasonNoControlPlane {
					t.Errorf("%s: UserMessage = %q, want the reason", what, got)
				}
				if theToolWord.MatchString(err.Error()) {
					t.Errorf("%s: %q names the tool", what, err)
				}
			}
		})
	}
}

func TestTheMissingControlPlaneIsReportedUnderThePrefix(t *testing.T) {
	p := cluster.Profile{Name: "dev", Nodes: []cluster.NodeSpec{{Role: cluster.RoleWorker}}}
	var perr *cluster.ProfileError
	if err := p.ValidateAt("kubernetes.profiles[2]"); !errors.As(err, &perr) || perr.Field != "kubernetes.profiles[2].nodes" || perr.Reason != reasonNoControlPlane {
		t.Errorf("ValidateAt = %v, want the field kubernetes.profiles[2].nodes and the reason", err)
	}
}

// A request is refused by the one choke point every backend calls.
func TestARequestWithWorkersOnlyIsRefused(t *testing.T) {
	req := validRequestWith(t, cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleWorker}}})
	var perr *cluster.ProfileError
	if err := req.Validate(); !errors.As(err, &perr) || perr.Field != "nodes" || perr.Reason != reasonNoControlPlane {
		t.Errorf("Request.Validate = %v, want the refusal of the missing control plane", err)
	}
	ok := validRequestWith(t, cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleWorker}, {Role: cluster.RoleControlPlane}}})
	if err := ok.Validate(); err != nil {
		t.Errorf("Request.Validate of a profile with a control plane = %v", err)
	}
}

// The role of an entry is judged first (document order): a role that is not one is reported as such.
func TestABadRoleIsReportedBeforeTheMissingControlPlane(t *testing.T) {
	p := cluster.Profile{Name: "dev", Nodes: []cluster.NodeSpec{{Role: cluster.RoleWorker}, {Role: "master"}}}
	var perr *cluster.ProfileError
	if err := p.Validate(); !errors.As(err, &perr) || perr.Field != "nodes[1].role" {
		t.Errorf("Validate = %v, want the field nodes[1].role first", err)
	}
}

func validRequestWith(t *testing.T, p cluster.Profile) cluster.Request {
	t.Helper()
	name := mustName(t, "dev")
	path, err := cluster.KubeconfigPath(absPath("home", "u"), name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: path, Profile: p}
}
