package cluster_test

import (
	"net/netip"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-91 (DEVDESK-994), step 2: an even number of control planes is a Warn on the field "nodes", never a
// refusal.

func TestTheEvenControlPlanesSentence(t *testing.T) {
	for n, want := range map[int]string{
		2: "2 control-planes give etcd no more fault tolerance than 1 — use an odd number",
		4: "4 control-planes give etcd no more fault tolerance than 3 — use an odd number",
	} {
		if got := cluster.EvenControlPlanesWarning(n); got != want {
			t.Errorf("EvenControlPlanesWarning(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestProfileWarnsAboutAnEvenNumberOfControlPlanes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes []cluster.NodeSpec
		even  int // 0: no warning
	}{
		{"no node", nil, 0},
		{"one", nodesOf(1, 0), 0},
		{"one with workers", nodesOf(1, 1), 0},
		{"two", nodesOf(2, 0), 2},
		{"two with a worker", nodesOf(2, 1), 2},
		{"three", nodesOf(3, 0), 0},
		{"four", nodesOf(4, 0), 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := cluster.Profile{Name: "dev", Nodes: tc.nodes}
			got := warningsAt(p.Warnings(cluster.Checks{DefaultImagePinned: true}), "nodes")
			switch {
			case tc.even == 0:
				if len(got) != 0 {
					t.Errorf("warnings = %+v, want none", got)
				}
			case len(got) != 1 || got[0].Text != cluster.EvenControlPlanesWarning(tc.even):
				t.Errorf("warnings = %+v, want %q", got, cluster.EvenControlPlanesWarning(tc.even))
			}
			if err := p.Validate(); err != nil {
				t.Errorf("Validate() = %v: an even number is a warning, never a refusal", err)
			}
		})
	}
}

func TestTheEvenControlPlanesWarnStandsBetweenTheImagesAndThePorts(t *testing.T) {
	p := cluster.Profile{
		Nodes: nodesOf(2, 0), // no image while the tool pins none: one warning per node
		Ports: []cluster.PortMapping{{HostPort: 80, NodePort: 80, ListenAddress: netip.MustParseAddr("0.0.0.0")}},
	}
	got := p.Warnings(cluster.Checks{})
	want := []string{"nodes[0].image", "nodes[1].image", "nodes", "ports[0].listen_address"}
	if len(got) != len(want) {
		t.Fatalf("warnings = %+v, want the fields %q", got, want)
	}
	for i, w := range got {
		if w.Field != want[i] {
			t.Errorf("warning %d is on %q, want %q: %q", i, w.Field, want[i], w.Text)
		}
	}
}
