package kind

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b3a (DEVDESK-970), step A4, kind side (plan E17): what the budget of a name is for this
// backend.
//
//	const nameLimitWithBalancer = 40 // probe section 10: "<name>-external-load-balancer" must fit 63 bytes
//	func (b *Backend) NameLimit(p cluster.Profile) int
//	var _ cluster.NameLimiter = (*Backend)(nil)
//
// The tool adds a load balancer node from TWO control planes (OC-58 probe, section 10): its name is
// <name>-external-load-balancer, 23 characters, so 40 is the longest name whose balancer fits 63.
// Workers do not count (-workerN is shorter than -control-plane), and a profile with no node is one
// control plane. There is no 48 tier: the balancer does not exist with one control plane.

func profileOf(roles ...cluster.Role) cluster.Profile {
	p := cluster.Profile{Name: "p"}
	for _, r := range roles {
		p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: r})
	}
	return p
}

func TestNameLimit(t *testing.T) {
	const cp, w = cluster.RoleControlPlane, cluster.RoleWorker
	for _, tt := range []struct {
		name    string
		profile cluster.Profile
		want    int
	}{
		{"the zero profile", cluster.Profile{}, 49},
		{"one control plane", profileOf(cp), 49},
		{"one control plane and three workers", profileOf(cp, w, w, w), 49},
		{"workers first, then one control plane", profileOf(w, w, cp), 49},
		{"workers only", profileOf(w, w), 49},
		{"two control planes", profileOf(cp, cp), 40},
		{"two control planes and a worker, in any order", profileOf(cp, w, cp), 40},
		{"three control planes and a worker", profileOf(cp, cp, cp, w), 40},
		{"five control planes", profileOf(cp, cp, cp, cp, cp), 40},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				limiter, ok := open(t, shape).(cluster.NameLimiter)
				if !ok {
					t.Fatal("the backend opened is not a cluster.NameLimiter")
				}
				if got := limiter.NameLimit(tt.profile); got != tt.want {
					t.Errorf("NameLimit = %d, want %d", got, tt.want)
				}
			})
		})
	}
}

// The limits meet cluster.CheckNameLimit: 40 accepted and 41 refused with two control planes,
// 49 accepted with one, and the refusal is the sentence of the profile with the number.
func TestTheBackendBudgetIsAppliedByCheckNameLimit(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		two := profileOf(cluster.RoleControlPlane, cluster.RoleControlPlane)
		one := profileOf(cluster.RoleControlPlane, cluster.RoleWorker)
		name := func(n int) cluster.Name { return mustNewName(t, strings.Repeat("a", n)) }

		for _, n := range []int{1, 40} {
			if err := cluster.CheckNameLimit(b, name(n), two); err != nil {
				t.Errorf("%d characters, two control planes: %v, want nil", n, err)
			}
		}
		for _, n := range []int{41, 49} {
			err := cluster.CheckNameLimit(b, name(n), two)
			var nerr *cluster.NameError
			if !errors.As(err, &nerr) || nerr.Reason != "Name is longer than 40 characters, the limit for this profile" {
				t.Errorf("%d characters, two control planes: %v, want the refusal of the limit 40", n, err)
			}
			assertNeutral(t, err)
		}
		for _, n := range []int{40, 41, 49} {
			if err := cluster.CheckNameLimit(b, name(n), one); err != nil {
				t.Errorf("%d characters, one control plane: %v, want nil", n, err)
			}
		}
	})
}

func TestNameLimitDependsOnTheProfileAndNothingElse(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		limiter := open(t, shape).(cluster.NameLimiter)
		p := profileOf(cluster.RoleControlPlane, cluster.RoleControlPlane)
		p.Name = "a-very-long-name-that-is-not-the-name-of-the-request"
		p.Ports = []cluster.PortMapping{{HostPort: 80, NodePort: 80}}
		before := limiter.NameLimit(p)
		if before != 40 || limiter.NameLimit(p) != before {
			t.Errorf("NameLimit = %d then %d, want 40 twice", before, limiter.NameLimit(p))
		}
	})
}
