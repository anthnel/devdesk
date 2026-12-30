package kind

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
)

// DEVDESK-1076 and DEVDESK-1093: the backend declares Gateway API then Ingress, and hands out a copy of the
// declaration.

func TestTheBackendDeclaresItsRoutings(t *testing.T) {
	caps := openDocker(t).Capabilities()

	want := []struct {
		mode cluster.RoutingMode
		api  string
	}{
		{cluster.RoutingGatewayAPI, "v1.7.1 (Standard)"},
		{cluster.RoutingIngress, "IngressClass traefik (default)"},
	}
	if len(caps.Routings) != len(want) {
		t.Fatalf("Routings = %+v, want Gateway API then Ingress", caps.Routings)
	}
	for i, w := range want {
		spec := caps.Routings[i]
		if spec.Mode != w.mode || spec.API != w.api || spec.Controller != "Traefik v3.8.3" {
			t.Errorf("spec %d = %+v, want mode %v and API %q", i, spec, w.mode, w.api)
		}
		if !slices.Equal(spec.Images, []string{clusterrouting.ControllerImage}) {
			t.Errorf("Images of %v = %q, want the pinned controller image", w.mode, spec.Images)
		}
		if spec.AddedTime == "" || spec.AddedTime != caps.Routings[0].AddedTime || toolWord.MatchString(spec.AddedTime) {
			t.Errorf("AddedTime of %v = %q, want the same sentence for both, naming no tool", w.mode, spec.AddedTime)
		}
	}
}

func TestTheDeclarationOfTheRoutingsIsADeepCopy(t *testing.T) {
	b := openDocker(t)
	first := b.Capabilities()
	if len(first.Routings) != 2 {
		t.Fatalf("Routings = %+v, want two", first.Routings)
	}
	for i := range first.Routings {
		first.Routings[i].Images[0] = "changed"
		first.Routings[i].Mode = cluster.RoutingNone
	}

	for _, mode := range cluster.RoutingModes() {
		spec, ok := b.Capabilities().RoutingSpecFor(mode)
		if !ok || !slices.Equal(spec.Images, []string{clusterrouting.ControllerImage}) {
			t.Errorf("after a caller edited its copy, %v: %+v (declared %v)", mode, spec, ok)
		}
	}
}
