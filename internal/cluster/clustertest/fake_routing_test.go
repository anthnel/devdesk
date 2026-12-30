package clustertest_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// The routing of the fake and of the conformance suite (DEVDESK-1076, step 1; Ingress,
// DEVDESK-1079, step 1).

func routedRequest(t testing.TB, s string) cluster.Request {
	t.Helper()
	req := request(t, s)
	req.Routing = cluster.Routing{Mode: cluster.RoutingGatewayAPI, HTTPPort: 8080, HTTPSPort: 8443}
	return req
}

func TestTheFakeDeclaresNoRoutingByDefault(t *testing.T) {
	f := clustertest.New()
	if len(f.Caps.Routings) != 0 {
		t.Errorf("Routings = %v, want none by default", f.Caps.Routings)
	}
	err := f.Create(context.Background(), routedRequest(t, "dev"), nil)
	if !errors.Is(err, cluster.ErrInvalidRouting) {
		t.Errorf("Create of an undeclared mode = %v, want ErrInvalidRouting", err)
	}
	if got := f.Requests(); len(got) != 0 {
		t.Errorf("a refused creation was recorded: %v", got)
	}
}

func TestWithRoutingDeclaresGatewayAPIAndKeepsTheRouting(t *testing.T) {
	f := clustertest.New().WithRouting()
	if _, ok := f.Caps.RoutingSpecFor(cluster.RoutingGatewayAPI); !ok {
		t.Fatalf("Routings = %v, want Gateway API declared", f.Caps.Routings)
	}
	req := routedRequest(t, "dev")
	if err := f.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if got := f.Requests(); len(got) != 1 || got[0].Routing != req.Routing {
		t.Errorf("Requests = %+v, want the routing %+v kept", got, req.Routing)
	}
}

func TestRoutingErrComesAfterTheClusterIsThere(t *testing.T) {
	f := clustertest.New().WithRouting()
	f.RoutingErr = cluster.NewRoutingError(name(t, "dev"), cluster.RoutingGatewayAPI, cluster.RoutingFailureNotReady, "", nil)

	err := f.Create(context.Background(), routedRequest(t, "dev"), nil)
	if _, why, ok := cluster.RoutingOf(err); !ok || why != cluster.RoutingFailureNotReady {
		t.Errorf("Create = %v, want the RoutingErr", err)
	}
	got, listErr := f.List(context.Background())
	if listErr != nil || len(got) != 1 || got[0].Name != "dev" {
		t.Errorf("List = (%v, %v), want the cluster left in place", got, listErr)
	}
	if err := f.Create(context.Background(), request(t, "plain"), nil); err != nil {
		t.Errorf("Create without routing = %v, want RoutingErr ignored", err)
	}
}

func TestTheFakeWithRoutingConforms(t *testing.T) {
	open := func(testing.TB) cluster.Backend { return clustertest.New().WithRouting() }
	if problems := problemsOf(t, open); len(problems) != 0 {
		t.Errorf("CheckBackend reported on the fake with routing: %q", problems)
	}
}

func TestCheckBackendFailsOnABackendThatAcceptsAnInvalidRouting(t *testing.T) {
	open := func(testing.TB) cluster.Backend {
		f := clustertest.New().WithRouting()
		// The declaration is set here too, so that the liar does not depend on WithRouting.
		f.Caps.Routings = []cluster.RoutingSpec{{Mode: cluster.RoutingGatewayAPI}}
		return lying{Backend: f, create: func(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
			if ctx.Err() == nil && req.Routing.Mode != cluster.RoutingNone {
				return nil
			}
			return f.Create(ctx, req, p)
		}}
	}
	if problems := problemsOf(t, open); len(problems) == 0 {
		t.Error("CheckBackend reported nothing on a backend that accepts an invalid routing")
	}
}

func TestWithRoutingDeclaresTheModesAsked(t *testing.T) {
	gateway, ingress := cluster.RoutingGatewayAPI, cluster.RoutingIngress
	tests := []struct {
		name  string
		modes []cluster.RoutingMode
		want  []cluster.RoutingMode
	}{
		{"no argument is Gateway API", nil, []cluster.RoutingMode{gateway}},
		{"Ingress only", []cluster.RoutingMode{ingress}, []cluster.RoutingMode{ingress}},
		{"both, in the order given", []cluster.RoutingMode{gateway, ingress}, []cluster.RoutingMode{gateway, ingress}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := clustertest.New().WithRouting(tt.modes...)
			var got []cluster.RoutingMode
			for _, spec := range f.Caps.Routings {
				got = append(got, spec.Mode)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("declared modes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTheFakeKeepsAnIngressCreation(t *testing.T) {
	f := clustertest.New().WithRouting(cluster.RoutingGatewayAPI, cluster.RoutingIngress)
	req := request(t, "dev")
	req.Routing = cluster.DefaultRouting(cluster.RoutingIngress)
	if err := f.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if got := f.Requests(); len(got) != 1 || got[0].Routing != req.Routing {
		t.Errorf("Requests = %+v, want the routing %+v kept", got, req.Routing)
	}
}

func TestTheFakeRefusesAnUndeclaredIngress(t *testing.T) {
	f := clustertest.New().WithRouting()
	req := request(t, "dev")
	req.Routing = cluster.DefaultRouting(cluster.RoutingIngress)
	err := f.Create(context.Background(), req, nil)
	if !errors.Is(err, cluster.ErrInvalidRouting) {
		t.Fatalf("Create = %v, want ErrInvalidRouting", err)
	}
	if got, want := cluster.UserMessage(err), cluster.RoutingNotOfferedReason(cluster.RoutingIngress); got != want {
		t.Errorf("UserMessage = %q, want %q", got, want)
	}
	if got := f.Requests(); len(got) != 0 {
		t.Errorf("a refused creation was recorded: %v", got)
	}
}

func TestTheFakeWithBothRoutingsConforms(t *testing.T) {
	for _, modes := range [][]cluster.RoutingMode{
		{cluster.RoutingIngress},
		{cluster.RoutingGatewayAPI, cluster.RoutingIngress},
	} {
		open := func(testing.TB) cluster.Backend { return clustertest.New().WithRouting(modes...) }
		if problems := problemsOf(t, open); len(problems) != 0 {
			t.Errorf("CheckBackend reported on the fake with %v: %q", modes, problems)
		}
	}
}

// The suite asks a backend for every mode of cluster.RoutingModes() it does not declare, and for
// one that does not exist.
func TestCheckBackendFailsOnABackendThatAcceptsAnUndeclaredMode(t *testing.T) {
	tests := []struct {
		name     string
		declared cluster.RoutingMode
		accepted cluster.RoutingMode
	}{
		{"Ingress while it declares Gateway API", cluster.RoutingGatewayAPI, cluster.RoutingIngress},
		{"Gateway API while it declares Ingress", cluster.RoutingIngress, cluster.RoutingGatewayAPI},
		{"a mode that does not exist", cluster.RoutingGatewayAPI, cluster.RoutingMode(99)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open := func(testing.TB) cluster.Backend {
				f := clustertest.New().WithRouting(tt.declared)
				return lying{Backend: f, create: func(ctx context.Context, req cluster.Request, p func(cluster.Step)) error {
					if ctx.Err() == nil && req.Routing.Mode == tt.accepted {
						return nil
					}
					return f.Create(ctx, req, p)
				}}
			}
			if problems := problemsOf(t, open); len(problems) == 0 {
				t.Errorf("CheckBackend reported nothing on a backend that accepts the mode %d", tt.accepted)
			}
		})
	}
}
