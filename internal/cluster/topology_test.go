package cluster_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-91 (DEVDESK-994), step 1: the topology of a profile and the override of its workers by the creation
// form. The profile itself is never modified, and at its own count the effective profile is the profile (H3).

func cpNode(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleControlPlane, Image: image}
}

func workerNode(image string) cluster.NodeSpec {
	return cluster.NodeSpec{Role: cluster.RoleWorker, Image: image}
}

// nodesOf builds a node list of cp control planes then w workers, without images.
func nodesOf(cp, w int) []cluster.NodeSpec {
	var out []cluster.NodeSpec
	for range cp {
		out = append(out, cpNode(""))
	}
	for range w {
		out = append(out, workerNode(""))
	}
	return out
}

func TestMaxFormWorkersIsThree(t *testing.T) {
	if cluster.MaxFormWorkers != 3 {
		t.Errorf("MaxFormWorkers = %d, want 3 (the user's decision, OC-91)", cluster.MaxFormWorkers)
	}
}

func TestProfileTopology(t *testing.T) {
	for _, tc := range []struct {
		name          string
		nodes         []cluster.NodeSpec
		wantCP, wantW int
	}{
		{"no node is one control-plane", nil, 1, 0},
		{"an empty list too", []cluster.NodeSpec{}, 1, 0},
		{"one control-plane", nodesOf(1, 0), 1, 0},
		{"a worker written first", []cluster.NodeSpec{workerNode(""), cpNode("")}, 1, 1},
		{"three control-planes", nodesOf(3, 0), 3, 0},
		{"four workers", nodesOf(1, 4), 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cp, w := (cluster.Profile{Nodes: tc.nodes}).Topology()
			if cp != tc.wantCP || w != tc.wantW {
				t.Errorf("Topology() = (%d, %d), want (%d, %d)", cp, w, tc.wantCP, tc.wantW)
			}
		})
	}
}

func TestProfileWorkersEditable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cp, w int
		want  bool
	}{
		{"no worker", 1, 0, true},
		{"one worker", 1, 1, true},
		{"two workers", 1, 2, true},
		{"three workers", 1, 3, true},
		{"four workers", 1, 4, false},
		{"two control-planes", 2, 0, false},
		{"three control-planes", 3, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (cluster.Profile{Nodes: nodesOf(tc.cp, tc.w)}).WorkersEditable(); got != tc.want {
				t.Errorf("WorkersEditable() = %v, want %v", got, tc.want)
			}
		})
	}
	if !(cluster.Profile{}).WorkersEditable() {
		t.Error("a profile with no node is one control-plane: its workers are editable")
	}
}

func TestProfileWithWorkers(t *testing.T) {
	const cpImage, ownImage = "registry.example.com/node:cp", "registry.example.com/node:own"
	for _, tc := range []struct {
		name  string
		nodes []cluster.NodeSpec
		n     int
		want  []cluster.NodeSpec
	}{
		{"own count of none", []cluster.NodeSpec{cpNode(cpImage)}, 0, []cluster.NodeSpec{cpNode(cpImage)}},
		{"added workers take the control plane's image", []cluster.NodeSpec{cpNode(cpImage)}, 2,
			[]cluster.NodeSpec{cpNode(cpImage), workerNode(cpImage), workerNode(cpImage)}},
		{"own count keeps the written order", []cluster.NodeSpec{workerNode(ownImage), cpNode(cpImage)}, 1,
			[]cluster.NodeSpec{workerNode(ownImage), cpNode(cpImage)}},
		{"own worker first, then the added ones", []cluster.NodeSpec{workerNode(ownImage), cpNode(cpImage)}, 3,
			[]cluster.NodeSpec{cpNode(cpImage), workerNode(ownImage), workerNode(cpImage), workerNode(cpImage)}},
		{"fewer keeps the first own workers", []cluster.NodeSpec{cpNode(cpImage), workerNode(ownImage), workerNode(cpImage)}, 1,
			[]cluster.NodeSpec{cpNode(cpImage), workerNode(ownImage)}},
		{"down to none", []cluster.NodeSpec{cpNode(cpImage), workerNode(ownImage)}, 0,
			[]cluster.NodeSpec{cpNode(cpImage)}},
		{"no node, two workers", nil, 2, []cluster.NodeSpec{cpNode(""), workerNode(""), workerNode("")}},
		{"no node, none", nil, 0, nil},
		{"above the maximum is unchanged", []cluster.NodeSpec{cpNode(cpImage)}, 4, []cluster.NodeSpec{cpNode(cpImage)}},
		{"a negative count is unchanged", []cluster.NodeSpec{cpNode(cpImage)}, -1, []cluster.NodeSpec{cpNode(cpImage)}},
		{"several control planes are unchanged", nodesOf(3, 0), 1, nodesOf(3, 0)},
		{"more than three workers are unchanged", nodesOf(1, 5), 1, nodesOf(1, 5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := cluster.Profile{
				Name:       "dev",
				Nodes:      slices.Clone(tc.nodes),
				Ports:      []cluster.PortMapping{mapping(8080)},
				Mounts:     []cluster.Mount{{HostPath: absPath("srv", "a"), NodePath: "/a", ReadOnly: true}},
				APIAddress: cluster.DefaultAPIAddress,
			}
			got := p.WithWorkers(tc.n)

			want := p.Clone()
			want.Nodes = tc.want
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WithWorkers(%d) = %+v, want %+v", tc.n, got, want)
			}
			if !reflect.DeepEqual(p.Nodes, tc.nodes) {
				t.Errorf("WithWorkers(%d) modified the profile: %+v", tc.n, p.Nodes)
			}
			if err := got.ValidateContent(); err != nil {
				t.Errorf("the result is refused: %v", err)
			}
		})
	}
}

// The Cmd of the checks and the confirmed creation keep the result while the form goes on (Rule 110).
func TestProfileWithWorkersSharesNoSlice(t *testing.T) {
	base := cluster.Profile{
		Nodes:  []cluster.NodeSpec{cpNode("a"), workerNode("b")},
		Ports:  []cluster.PortMapping{mapping(8080)},
		Mounts: []cluster.Mount{{HostPath: absPath("srv", "a"), NodePath: "/a"}},
	}
	for _, n := range []int{0, 1, 2, 9} {
		p := base.Clone()
		got := p.WithWorkers(n)
		if len(got.Nodes) == 0 || len(got.Ports) == 0 || len(got.Mounts) == 0 {
			t.Fatalf("WithWorkers(%d) lost a part of the profile: %+v", n, got)
		}
		got.Nodes[0].Image = "changed"
		got.Ports[0].HostPort = 1
		got.Mounts[0].NodePath = "/changed"
		if !reflect.DeepEqual(p, base) {
			t.Errorf("WithWorkers(%d) shares a slice with the profile: %+v", n, p)
		}
	}
}
