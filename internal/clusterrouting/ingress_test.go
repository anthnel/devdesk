package clusterrouting_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/clusterrouting"
)

// DEVDESK-1079: the Ingress install. The manifests are those measured on the lab
// (docs/measurements/2026-12-29-cluster-ingress.md).

func ingressPlan(t *testing.T) []clusterrouting.Step {
	t.Helper()
	p := clusterrouting.Plan(clusterrouting.KindIngress)
	if len(p) != 2 {
		t.Fatalf("Plan(KindIngress) has %d steps, want the class and the controller", len(p))
	}
	return p
}

func TestTheIngressPlanOrderAndWaits(t *testing.T) {
	want := []struct {
		name  string
		waits []clusterrouting.Wait
	}{
		// A server-side apply that exits 0 is proof enough for the class.
		{"ingress class", nil},
		{"controller", []clusterrouting.Wait{{
			Kind: clusterrouting.Rollout, Namespace: "devdesk-traefik", Objects: []string{"deployment/traefik"}, Timeout: 300 * time.Second,
		}}},
	}
	for i, s := range ingressPlan(t) {
		if s.Name != want[i].name || len(s.Manifest) == 0 {
			t.Errorf("step %d = %q (%d bytes), want %q with a manifest", i, s.Name, len(s.Manifest), want[i].name)
		}
		if !reflect.DeepEqual(s.Waits, want[i].waits) {
			t.Errorf("step %d waits = %+v, want %+v", i, s.Waits, want[i].waits)
		}
	}
}

func TestThePlanOfEachKind(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind clusterrouting.Kind
		want []string
	}{
		{"Gateway API", clusterrouting.KindGatewayAPI, []string{"definitions", "controller", "gateway"}},
		{"Ingress", clusterrouting.KindIngress, []string{"ingress class", "controller"}},
		{"zero", clusterrouting.Kind(0), nil},
		{"unknown", clusterrouting.Kind(99), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := clusterrouting.Plan(tc.kind)
			if tc.want == nil && p != nil {
				t.Fatalf("Plan(%d) = %d steps, want nil", tc.kind, len(p))
			}
			var names []string
			for _, s := range p {
				names = append(names, s.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("steps = %v, want %v", names, tc.want)
			}
		})
	}
}

func TestTheIngressPlanSharesNoMemory(t *testing.T) {
	a, b := ingressPlan(t), ingressPlan(t)
	for i := range a {
		a[i].Name = "changed"
		a[i].Manifest[0] ^= 0xff
		for j := range a[i].Waits {
			a[i].Waits[j].Timeout = 0
			a[i].Waits[j].Objects[0] = "changed"
		}
	}
	for name, got := range map[string][]clusterrouting.Step{"the other plan": b, "a new plan": ingressPlan(t)} {
		if got[0].Name != "ingress class" || got[1].Name != "controller" {
			t.Errorf("%s: names changed with the first one", name)
		}
		for i, s := range got {
			if !bytes.HasPrefix(s.Manifest, b[i].Manifest) || s.Manifest[0] == a[i].Manifest[0] {
				t.Errorf("%s: the manifest of step %d changed with the first one", name, i)
			}
		}
		if w := got[1].Waits[0]; w.Timeout != 300*time.Second || w.Objects[0] != "deployment/traefik" {
			t.Errorf("%s: waits changed with the first one: %+v", name, w)
		}
	}
}

func TestTheIngressClass(t *testing.T) {
	docs := documents(t, ingressPlan(t)[0].Manifest)
	if len(docs) != 1 {
		t.Fatalf("%d documents, want the class only", len(docs))
	}
	class := byKind(t, docs, "IngressClass")
	if clusterrouting.IngressClassName != "traefik" || clusterrouting.IngressController != "traefik.io/ingress-controller" {
		t.Errorf("constants = %q, %q", clusterrouting.IngressClassName, clusterrouting.IngressController)
	}
	if at(class, "apiVersion") != "networking.k8s.io/v1" || at(class, "metadata", "name") != clusterrouting.IngressClassName ||
		at(class, "spec", "controller") != clusterrouting.IngressController {
		t.Errorf("class = %v", class)
	}
	// The default class: an Ingress without ingressClassName is served.
	want := map[string]any{"ingressclass.kubernetes.io/is-default-class": "true"}
	if got := at(class, "metadata", "annotations"); !reflect.DeepEqual(got, want) {
		t.Errorf("annotations = %v, want %v", got, want)
	}
}

// Both controllers are the same Deployment in the same namespace: they differ in their arguments
// only. TestTheControllerManifest holds the invariants of the Gateway API one.
func TestTheTwoControllersDifferInTheirArgumentsOnly(t *testing.T) {
	gateway := documents(t, plan(t)[1].Manifest)
	ingress := documents(t, ingressPlan(t)[1].Manifest)

	if got, want := kinds(ingress), kinds(gateway); !reflect.DeepEqual(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	for _, kind := range []string{"Namespace", "ServiceAccount"} {
		if got, want := byKind(t, ingress, kind), byKind(t, gateway, kind); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", kind, got, want)
		}
	}

	withoutArgs := func(docs []doc) doc {
		d := byKind(t, docs, "Deployment")
		containers := items(at(d, "spec", "template", "spec", "containers"))
		if len(containers) != 1 {
			t.Fatalf("containers = %d, want 1", len(containers))
		}
		c, ok := containers[0].(map[string]any)
		if !ok {
			t.Fatal("the container is not a mapping")
		}
		delete(c, "args")
		return d
	}
	if got, want := withoutArgs(ingress), withoutArgs(gateway); !reflect.DeepEqual(got, want) {
		t.Errorf("deployment without args = %v, want %v", got, want)
	}
}

func TestTheIngressControllerArguments(t *testing.T) {
	dep := byKind(t, documents(t, ingressPlan(t)[1].Manifest), "Deployment")
	containers := items(at(dep, "spec", "template", "spec", "containers"))
	if len(containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(containers))
	}
	var args []string
	for _, a := range items(at(containers[0], "args")) {
		s, _ := a.(string)
		args = append(args, s)
	}
	want := []string{
		"--global.checknewversion=false",
		"--global.sendanonymoususage=false",
		"--entrypoints.web.address=:80",
		// The HTTP entry point is the only default one: an Ingress without annotation is served on HTTP only.
		"--entrypoints.web.asDefault=true",
		"--entrypoints.websecure.address=:443",
		"--entrypoints.websecure.http.tls=true",
		"--ping=true",
		"--ping.entrypoint=ping",
		"--entrypoints.ping.address=:8082",
		"--providers.kubernetesingress=true",
		"--providers.kubernetesingress.ingressendpoint.ip=127.0.0.1",
	}
	if !slices.Equal(args, want) {
		t.Errorf("args = %q, want %q", args, want)
	}
}

// The ClusterRole is written by DevDesk. Without nodes list,watch nothing is routed (measured).
// Secrets are read cluster wide, for the TLS Secret of the user, and never written.
func TestTheIngressRBAC(t *testing.T) {
	docs := documents(t, ingressPlan(t)[1].Manifest)
	role := byKind(t, docs, "ClusterRole")

	got := map[string]string{}
	for _, r := range items(at(role, "rules")) {
		for key := range r.(map[string]any) {
			if key != "apiGroups" && key != "resources" && key != "verbs" {
				t.Errorf("a rule sets %s", key)
			}
		}
		var verbs []string
		for _, v := range items(at(r, "verbs")) {
			s, _ := v.(string)
			verbs = append(verbs, s)
		}
		slices.Sort(verbs)
		for _, g := range items(at(r, "apiGroups")) {
			for _, res := range items(at(r, "resources")) {
				group, _ := g.(string)
				resource, _ := res.(string)
				got[group+"/"+resource] = strings.Join(verbs, ",")
			}
		}
	}
	want := map[string]string{
		"/namespaces":                        "list,watch",
		"/nodes":                             "list,watch",
		"/services":                          "list,watch",
		"/secrets":                           "list,watch",
		"discovery.k8s.io/endpointslices":    "list,watch",
		"networking.k8s.io/ingresses":        "list,watch",
		"networking.k8s.io/ingressclasses":   "list,watch",
		"networking.k8s.io/ingresses/status": "update",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rules = %v, want %v", got, want)
	}

	binding := byKind(t, docs, "ClusterRoleBinding")
	if at(binding, "roleRef", "kind") != "ClusterRole" || at(binding, "roleRef", "name") != at(role, "metadata", "name") {
		t.Errorf("roleRef = %v", at(binding, "roleRef"))
	}
	subjects := items(at(binding, "subjects"))
	if len(subjects) != 1 || at(subjects[0], "kind") != "ServiceAccount" || at(subjects[0], "name") != "traefik" ||
		at(subjects[0], "namespace") != clusterrouting.Namespace {
		t.Errorf("subjects = %v", subjects)
	}
}

func TestTheIngressInstallHoldsNothingOfTheGatewayAPI(t *testing.T) {
	for i, s := range ingressPlan(t) {
		for _, word := range []string{"gateway.networking.k8s.io", "kubernetesgateway", "LoadBalancer", "CustomResourceDefinition"} {
			if bytes.Contains(s.Manifest, []byte(word)) {
				t.Errorf("step %d names %s", i, word)
			}
		}
		for _, d := range documents(t, s.Manifest) {
			if d["kind"] == "Service" {
				t.Errorf("step %d holds a Service", i)
			}
		}
	}
}

func TestTheIngressUserExamples(t *testing.T) {
	// The class is the default one: no example names it.
	check := func(name, object, host string) doc {
		ing := byKind(t, example(t, name), "Ingress")
		if at(ing, "apiVersion") != "networking.k8s.io/v1" || at(ing, "metadata", "name") != object ||
			at(ing, "metadata", "namespace") != "default" {
			t.Errorf("%s: metadata = %v", name, at(ing, "metadata"))
		}
		if at(ing, "spec", "ingressClassName") != nil {
			t.Errorf("%s sets ingressClassName", name)
		}
		rules := items(at(ing, "spec", "rules"))
		if len(rules) != 1 || at(rules[0], "host") != host {
			t.Fatalf("%s: rules = %v, want one for %s", name, rules, host)
		}
		paths := items(at(rules[0], "http", "paths"))
		if len(paths) != 1 || at(paths[0], "backend", "service", "name") != "whoami" ||
			at(paths[0], "backend", "service", "port", "number") != 80 {
			t.Errorf("%s: paths = %v, want the service of example-app.yaml", name, paths)
		}
		return ing
	}

	plain := check("example-ingress.yaml", "whoami", "whoami.localhost")
	if at(plain, "spec", "tls") != nil || at(plain, "metadata", "annotations") != nil {
		t.Errorf("the plain Ingress has TLS or annotations: %v", plain)
	}

	secured := check("example-tls-ingress.yaml", "whoami-tls", "secure.localhost")
	// Served on HTTPS only.
	want := map[string]any{"traefik.ingress.kubernetes.io/router.entrypoints": "websecure"}
	if got := at(secured, "metadata", "annotations"); !reflect.DeepEqual(got, want) {
		t.Errorf("annotations = %v, want %v", got, want)
	}
	tls := items(at(secured, "spec", "tls"))
	if len(tls) != 1 || at(tls[0], "secretName") != "whoami-tls" || !reflect.DeepEqual(at(tls[0], "hosts"), []any{"secure.localhost"}) {
		t.Errorf("tls = %v", tls)
	}
}
