package kind

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b1 (DEVDESK-970), step 1.5: labels.go (plan D46, D48, criterion 10). The two labels the
// tool puts on the container of every node, measured by OC-58 section 4:
// io.x-k8s.kind.cluster=<name> and io.x-k8s.kind.role=control-plane. Only control-plane is
// measured (a one-node cluster); the other roles are the tool's own words, taken from its source
// and not measured (plan D46), so they are the table below and never a base for anything else.
//
//	const labelCluster = "io.x-k8s.kind.cluster"
//	const labelRole    = "io.x-k8s.kind.role"
//	func roleOf(value string) cluster.Role

func TestTheLabelsAreTheMeasuredOnes(t *testing.T) {
	if labelCluster != "io.x-k8s.kind.cluster" || labelRole != "io.x-k8s.kind.role" {
		t.Errorf("labels = (%q, %q), want the measured io.x-k8s.kind.cluster and io.x-k8s.kind.role", labelCluster, labelRole)
	}
}

func TestRoleOf(t *testing.T) {
	for value, want := range map[string]cluster.Role{
		"control-plane":          cluster.RoleControlPlane, // measured
		"worker":                 cluster.RoleWorker,
		"external-load-balancer": cluster.RoleLoadBalancer,
		"":                       cluster.RoleOther,
		"something-new":          cluster.RoleOther,
		"Control-Plane":          cluster.RoleOther, // exact, not folded
	} {
		if got := roleOf(value); got != want {
			t.Errorf("roleOf(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestNodeLabelKeys(t *testing.T) {
	b := openDocker(t)
	got := b.NodeLabelKeys()
	if want := []string{"io.x-k8s.kind.cluster", "io.x-k8s.kind.role"}; !slices.Equal(got, want) {
		t.Errorf("NodeLabelKeys = %q, want %q", got, want)
	}
}

func TestOwnsContainer(t *testing.T) {
	b := openDocker(t)
	tests := []struct {
		name   string
		labels map[string]string
		want   string
		owns   bool
	}{
		{"a node of dev", map[string]string{labelCluster: "dev"}, "dev", true},
		{"with its role and other labels", map[string]string{labelCluster: "dev", labelRole: "worker", "app": "x"}, "dev", true},
		{"a name the cluster rules would refuse is still the cluster's", map[string]string{labelCluster: "-x"}, "-x", true},
		{"an empty value", map[string]string{labelCluster: ""}, "", false},
		{"the role alone", map[string]string{labelRole: "control-plane"}, "", false},
		{"another label", map[string]string{"app": "dev"}, "", false},
		{"the key in another case", map[string]string{"IO.X-K8S.KIND.CLUSTER": "dev"}, "", false},
		{"nil", nil, "", false},
		{"empty", map[string]string{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, owns := b.OwnsContainer(tt.labels)
			if got != tt.want || owns != tt.owns {
				t.Errorf("OwnsContainer(%v) = (%q, %v), want (%q, %v)", tt.labels, got, owns, tt.want, tt.owns)
			}
		})
	}
}
