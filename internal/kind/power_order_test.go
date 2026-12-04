package kind

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
)

// OC-70 (DEVDESK-888): the order the nodes of a cluster are started in, and the reverse for a stop. The restart
// is measured on a cluster of ONE node only and the backend refuses the others (power_test.go), so this order
// is never exercised through Stop and Start yet: it is written and tested here, as a pure function, for the day
// the limit is lifted by a measure on several nodes. Control planes first (the API server and etcd must be back
// before anything joins them), then the load balancer (which fronts the control planes of a high-availability
// cluster), then the workers, then any node whose role is not known; by name inside a role. A stop goes the
// other way: what depends on the others stops first.

func roleNode(n int, name, role string) docker.LabeledContainer {
	labels := map[string]string{labelCluster: "dev"}
	if role != "" {
		labels[labelRole] = role
	}
	return docker.LabeledContainer{ID: nodeID(n), Name: name, State: "exited", Labels: labels}
}

func namesOf(nodes []docker.LabeledContainer) []string {
	var out []string
	for _, n := range nodes {
		out = append(out, n.Name)
	}
	return out
}

func mixedNodes() []docker.LabeledContainer {
	return []docker.LabeledContainer{
		roleNode(1, "dev-worker2", "worker"),
		roleNode(2, "dev-odd", ""),
		roleNode(3, "dev-external-load-balancer", "external-load-balancer"),
		roleNode(4, "dev-worker", "worker"),
		roleNode(5, "dev-control-plane2", "control-plane"),
		roleNode(6, "dev-control-plane", "control-plane"),
		roleNode(7, "dev-another", "something-new"),
	}
}

func TestStartOrderIsControlPlaneThenBalancerThenWorkerThenTheRestByName(t *testing.T) {
	got := namesOf(startOrder(mixedNodes()))
	want := []string{
		"dev-control-plane", "dev-control-plane2",
		"dev-external-load-balancer",
		"dev-worker", "dev-worker2",
		"dev-another", "dev-odd",
	}
	if !slices.Equal(got, want) {
		t.Errorf("startOrder = %q, want %q", got, want)
	}
}

func TestStopOrderIsTheExactReverseOfTheStartOrder(t *testing.T) {
	start := namesOf(startOrder(mixedNodes()))
	stop := namesOf(stopOrder(mixedNodes()))
	slices.Reverse(start)
	if !slices.Equal(stop, start) {
		t.Errorf("stopOrder = %q, want the reverse of startOrder %q", stop, start)
	}
	if want := "dev-odd"; stop[0] != want {
		t.Errorf("the first node stopped is %q, want %q (the unknown roles, then the workers, then the balancer, then the control planes)", stop[0], want)
	}
}

// The order is a function of the roles and the names, never of the order of the read: the engine's inspect
// lines come newest first on Docker and in the order asked on Podman.
func TestTheOrderDoesNotDependOnTheOrderOfTheRead(t *testing.T) {
	forward := mixedNodes()
	backward := slices.Clone(forward)
	slices.Reverse(backward)
	if a, b := namesOf(startOrder(forward)), namesOf(startOrder(backward)); !slices.Equal(a, b) {
		t.Errorf("startOrder depends on the input order: %q then %q", a, b)
	}
	if a, b := namesOf(stopOrder(forward)), namesOf(stopOrder(backward)); !slices.Equal(a, b) {
		t.Errorf("stopOrder depends on the input order: %q then %q", a, b)
	}
}

func TestTheOrderKeepsEveryNodeOnceAndDoesNotChangeItsInput(t *testing.T) {
	in := mixedNodes()
	before := namesOf(in)
	for name, order := range map[string]func([]docker.LabeledContainer) []docker.LabeledContainer{"startOrder": startOrder, "stopOrder": stopOrder} {
		out := order(in)
		if len(out) != len(in) {
			t.Errorf("%s returned %d nodes for %d", name, len(out), len(in))
		}
		if got, want := slices.Sorted(slices.Values(namesOf(out))), slices.Sorted(slices.Values(before)); !slices.Equal(got, want) {
			t.Errorf("%s changed the set of nodes: %q, want %q", name, got, want)
		}
	}
	if got := namesOf(in); !slices.Equal(got, before) {
		t.Errorf("the input was reordered in place: %q, want %q (it is the caller's)", got, before)
	}
	if got := startOrder(nil); len(got) != 0 {
		t.Errorf("startOrder(nil) = %v", got)
	}
}
