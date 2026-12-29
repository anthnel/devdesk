package clusterrouting

import "time"

// WaitKind is what a Wait waits for.
type WaitKind int

// The kinds of wait.
const (
	Established WaitKind = iota + 1
	Rollout
	Accepted
	Programmed
)

// Wait is one bounded wait after a manifest was applied. Objects are "kind/name"; Namespace is
// empty for objects of the whole cluster.
type Wait struct {
	Kind      WaitKind
	Namespace string
	Objects   []string
	Timeout   time.Duration
}

// Step is one manifest and what to wait for.
type Step struct {
	Name     string
	Manifest []byte
	Waits    []Wait
}

// Kind is which routing a plan installs.
type Kind int

// The kinds of plan.
const (
	KindGatewayAPI Kind = iota + 1
	KindIngress
)

// Plan is the install of k, in order, nil for an unknown kind. Each call returns its own memory.
func Plan(k Kind) []Step {
	switch k {
	case KindGatewayAPI:
		return gatewayAPIPlan()
	case KindIngress:
		return ingressPlan()
	}
	return nil
}

func gatewayAPIPlan() []Step {
	names := crdNames()
	crds := make([]string, len(names))
	for i, n := range names {
		crds[i] = "crd/" + n
	}
	return []Step{
		{
			Name: "definitions", Manifest: []byte(crdManifest),
			Waits: []Wait{{Kind: Established, Objects: crds, Timeout: establishedTimeout}},
		},
		controllerStep(controllerManifest),
		{
			Name: "gateway", Manifest: []byte(gatewayManifest),
			Waits: []Wait{
				{Kind: Accepted, Objects: []string{"gatewayclass/" + GatewayClassName}, Timeout: gatewayTimeout},
				{Kind: Programmed, Namespace: GatewayNamespace, Objects: []string{"gateway/" + GatewayName}, Timeout: gatewayTimeout},
			},
		},
	}
}

func ingressPlan() []Step {
	return []Step{
		// No wait: a server-side apply that exits 0 is proof enough for the class.
		{Name: "ingress class", Manifest: []byte(ingressClassManifest)},
		controllerStep(ingressControllerManifest),
	}
}

// controllerStep applies a controller, which both kinds name the same, and waits for its rollout.
func controllerStep(manifest string) Step {
	return Step{
		Name: "controller", Manifest: []byte(manifest),
		Waits: []Wait{{Kind: Rollout, Namespace: Namespace, Objects: []string{"deployment/" + Deployment}, Timeout: rolloutTimeout}},
	}
}
