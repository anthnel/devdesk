package cluster_test

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

func nodes(running ...bool) []cluster.Node {
	out := make([]cluster.Node, len(running))
	for i, r := range running {
		out[i] = cluster.Node{Name: "n", Running: r}
	}
	return out
}

func TestDeriveState(t *testing.T) {
	tests := []struct {
		name  string
		nodes []cluster.Node
		want  cluster.State
	}{
		{"every node runs", nodes(true, true, true), cluster.StateRunning},
		{"one node that runs", nodes(true), cluster.StateRunning},
		{"no node runs", nodes(false, false), cluster.StateStopped},
		{"one node that stopped", nodes(false), cluster.StateStopped},
		{"some nodes run", nodes(true, false, true), cluster.StatePartial},
		{"the tool knows the cluster and no node is visible (nil)", nil, cluster.StatePartial},
		{"the tool knows the cluster and no node is visible (empty)", []cluster.Node{}, cluster.StatePartial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.DeriveState(tt.nodes); got != tt.want {
				t.Errorf("DeriveState = %q, want %q", got, tt.want)
			}
			// There is one source: Cluster.State is DeriveState of its nodes.
			if got := (cluster.Cluster{Name: "dev", Nodes: tt.nodes}).State(); got != tt.want {
				t.Errorf("Cluster.State = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTheStatesAreTheDocumentedWords(t *testing.T) {
	for state, want := range map[cluster.State]string{
		cluster.StateRunning: "running", cluster.StateStopped: "stopped", cluster.StatePartial: "partial",
	} {
		if string(state) != want {
			t.Errorf("state %q, want %q", state, want)
		}
	}
	for role, want := range map[cluster.Role]string{
		cluster.RoleControlPlane: "control-plane", cluster.RoleWorker: "worker",
		cluster.RoleLoadBalancer: "load-balancer", cluster.RoleOther: "",
	} {
		if string(role) != want {
			t.Errorf("role %q, want %q", role, want)
		}
	}
}

func TestRunningNodes(t *testing.T) {
	tests := []struct {
		name        string
		nodes       []cluster.Node
		running, in int
	}{
		{"two of three", nodes(true, false, true), 2, 3},
		{"all", nodes(true, true), 2, 2},
		{"none", nodes(false), 0, 1},
		{"no node", nil, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			running, total := (cluster.Cluster{Nodes: tt.nodes}).RunningNodes()
			if running != tt.running || total != tt.in {
				t.Errorf("RunningNodes = (%d, %d), want (%d, %d)", running, total, tt.running, tt.in)
			}
		})
	}
}

func TestToolTested(t *testing.T) {
	caps := cluster.Capabilities{TestedVersions: []string{"0.33.0", "0.32.0"}}
	tests := []struct {
		name    string
		version string
		caps    cluster.Capabilities
		want    bool
	}{
		{"N", "0.33.0", caps, true},
		{"N-1", "0.32.0", caps, true},
		{"an older one", "0.31.0", caps, false},
		{"a newer one", "0.34.0", caps, false},
		{"no version", "", caps, false},
		{"nothing is tested", "0.33.0", cluster.Capabilities{}, false},
		{"no version and nothing tested", "", cluster.Capabilities{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := cluster.Tool{Path: "/usr/bin/x", Version: tt.version}
			if got := tool.Tested(tt.caps); got != tt.want {
				t.Errorf("Tested(%q) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

func TestTheDefaultsOfTheNeutralTypes(t *testing.T) {
	if cluster.DefaultAPIAddress != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("DefaultAPIAddress = %v, want 127.0.0.1 (D9)", cluster.DefaultAPIAddress)
	}
	if cluster.DefaultWait != 5*time.Minute {
		t.Errorf("DefaultWait = %v, want 5m", cluster.DefaultWait)
	}
}

// Criterion 2: no type of the package carries a field or an identifier of the tool.
func TestNoNeutralTypeCarriesAToolSpecificName(t *testing.T) {
	word := func(s string) bool { return strings.Contains(strings.ToLower(s), "kind") }
	for _, v := range []any{
		cluster.Cluster{}, cluster.Node{}, cluster.HostPort{}, cluster.NodeSpec{}, cluster.PortMapping{},
		cluster.Mount{}, cluster.Profile{}, cluster.Request{}, cluster.Tool{}, cluster.Capabilities{},
		cluster.Env{}, cluster.BackendError{}, cluster.NameError{}, cluster.Error{},
	} {
		rt := reflect.TypeOf(v)
		if word(rt.Name()) {
			t.Errorf("type %s names the tool", rt.Name())
		}
		for i := range rt.NumField() {
			if f := rt.Field(i); word(f.Name) {
				t.Errorf("%s.%s names the tool", rt.Name(), f.Name)
			}
		}
	}
}
