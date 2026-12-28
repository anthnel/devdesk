package kind

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
)

// DEVDESK-1076, step 4: the backend declares Gateway API, and hands out a copy of the declaration.

func TestTheBackendDeclaresGatewayAPI(t *testing.T) {
	caps := openDocker(t).Capabilities()

	if len(caps.Routings) != 1 {
		t.Fatalf("Routings = %+v, want Gateway API only", caps.Routings)
	}
	spec := caps.Routings[0]
	if spec.Mode != cluster.RoutingGatewayAPI || spec.API != "v1.7.1 (Standard)" || spec.Controller != "Traefik v3.8.3" {
		t.Errorf("spec = %+v", spec)
	}
	if !slices.Equal(spec.Images, []string{clusterrouting.ControllerImage}) {
		t.Errorf("Images = %q, want the pinned controller image", spec.Images)
	}
	if spec.AddedTime == "" || toolWord.MatchString(spec.AddedTime) {
		t.Errorf("AddedTime = %q, want a sentence that names no tool", spec.AddedTime)
	}
}

func TestTheDeclarationOfTheRoutingsIsADeepCopy(t *testing.T) {
	b := openDocker(t)
	first := b.Capabilities()
	if len(first.Routings) == 0 {
		t.Fatal("no routing is declared")
	}
	first.Routings[0].Images[0] = "changed"
	first.Routings[0].Mode = cluster.RoutingNone

	spec, ok := b.Capabilities().RoutingSpecFor(cluster.RoutingGatewayAPI)
	if !ok || !slices.Equal(spec.Images, []string{clusterrouting.ControllerImage}) {
		t.Errorf("after a caller edited its copy: %+v (declared %v)", spec, ok)
	}
}
