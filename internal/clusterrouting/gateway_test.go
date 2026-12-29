package clusterrouting_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/anthnel/devdesk/internal/clusterrouting"
)

type doc = map[string]any

// documents parses a multi-document YAML; empty documents are skipped.
func documents(t *testing.T, b []byte) []doc {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out []doc
	for {
		var d doc
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("parsing: %v", err)
		}
		if d != nil {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		t.Fatal("no document")
	}
	return out
}

func plan(t *testing.T) []clusterrouting.Step {
	t.Helper()
	p := clusterrouting.Plan(clusterrouting.KindGatewayAPI)
	if len(p) != 3 {
		t.Fatalf("Plan(KindGatewayAPI) has %d steps, want 3", len(p))
	}
	return p
}

func at(v any, path ...string) any {
	for _, k := range path {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func items(v any) []any { s, _ := v.([]any); return s }

// walk calls fn for every key and value of the tree.
func walk(v any, fn func(key string, value any)) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			fn(k, e)
			walk(e, fn)
		}
	case []any:
		for _, e := range v {
			walk(e, fn)
		}
	}
}

func byKind(t *testing.T, docs []doc, kind string) doc {
	t.Helper()
	var found []doc
	for _, d := range docs {
		if d["kind"] == kind {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d document(s) of kind %s, want 1", len(found), kind)
	}
	return found[0]
}

func kinds(docs []doc) map[string]int {
	m := map[string]int{}
	for _, d := range docs {
		k, _ := d["kind"].(string)
		m[k]++
	}
	return m
}

func TestTheCRDStepHoldsTheDefinitionsAndTheirPolicy(t *testing.T) {
	docs := documents(t, plan(t)[0].Manifest)
	want := map[string]int{"CustomResourceDefinition": 10, "ValidatingAdmissionPolicy": 1, "ValidatingAdmissionPolicyBinding": 1}
	if got := kinds(docs); !reflect.DeepEqual(got, want) {
		t.Errorf("kinds = %v, want %v", got, want)
	}
	var names []string
	for _, d := range docs {
		if d["kind"] == "CustomResourceDefinition" {
			n, _ := at(d, "metadata", "name").(string)
			names = append(names, n)
		}
	}
	slices.Sort(names)
	got := clusterrouting.CRDNames()
	if !slices.Equal(got, names) {
		t.Errorf("CRDNames() = %v, want %v", got, names)
	}
	for _, n := range []string{"gatewayclasses", "gateways", "httproutes"} {
		if !slices.Contains(got, n+".gateway.networking.k8s.io") {
			t.Errorf("CRDNames() lacks %s", n)
		}
	}
	if len(got) > 0 {
		got[0] = "changed"
		if clusterrouting.CRDNames()[0] == "changed" {
			t.Error("CRDNames() shares its memory between calls")
		}
	}
}

func TestTheControllerManifest(t *testing.T) {
	docs := documents(t, plan(t)[1].Manifest)
	want := map[string]int{"Namespace": 1, "ServiceAccount": 1, "ClusterRole": 1, "ClusterRoleBinding": 1, "Deployment": 1}
	if got := kinds(docs); !reflect.DeepEqual(got, want) {
		t.Errorf("kinds = %v, want %v", got, want)
	}
	if got := at(byKind(t, docs, "Namespace"), "metadata", "name"); got != clusterrouting.Namespace {
		t.Errorf("namespace = %v", got)
	}
	dep := byKind(t, docs, "Deployment")
	if at(dep, "metadata", "name") != clusterrouting.Deployment || at(dep, "metadata", "namespace") != clusterrouting.Namespace {
		t.Errorf("deployment = %v, want %s/%s", at(dep, "metadata"), clusterrouting.Namespace, clusterrouting.Deployment)
	}

	var images, hostPorts []any
	for _, d := range docs {
		walk(d, func(k string, v any) {
			switch k {
			case "image":
				images = append(images, v)
			case "hostPort":
				hostPorts = append(hostPorts, v)
			case "nodeName", "affinity", "hostNetwork", "privileged":
				t.Errorf("the manifest sets %s", k)
			}
		})
	}
	if !reflect.DeepEqual(images, []any{clusterrouting.ControllerImage}) || !strings.Contains(clusterrouting.ControllerImage, "@sha256:") {
		t.Errorf("images = %v, want exactly the pinned %q", images, clusterrouting.ControllerImage)
	}
	if !reflect.DeepEqual(hostPorts, []any{80, 443}) {
		t.Errorf("hostPorts = %v, want 80 and 443 only", hostPorts)
	}

	pod := at(dep, "spec", "template", "spec")
	// The kubeadm label of the control plane, where the ports are mapped, and no other selector.
	if got, want := at(pod, "nodeSelector"), map[string]any{"node-role.kubernetes.io/control-plane": ""}; !reflect.DeepEqual(got, want) {
		t.Errorf("nodeSelector = %v, want %v", got, want)
	}
	if at(pod, "securityContext", "runAsNonRoot") != true {
		t.Error("runAsNonRoot is not true")
	}
	if at(pod, "securityContext", "seccompProfile", "type") != "RuntimeDefault" {
		t.Error("seccomp is not RuntimeDefault")
	}
	tolerated := slices.ContainsFunc(items(at(pod, "tolerations")), func(v any) bool {
		return at(v, "key") == "node-role.kubernetes.io/control-plane"
	})
	if !tolerated {
		t.Error("the control-plane toleration is gone")
	}
	containers := items(at(pod, "containers"))
	if len(containers) != 1 || items(at(pod, "initContainers")) != nil {
		t.Fatalf("containers = %d, want 1 and no init container", len(containers))
	}
	sc := at(containers[0], "securityContext")
	if at(sc, "readOnlyRootFilesystem") != true || at(sc, "allowPrivilegeEscalation") != false {
		t.Errorf("securityContext = %v", sc)
	}
	if !reflect.DeepEqual(at(sc, "capabilities"), map[string]any{"drop": []any{"ALL"}}) {
		t.Errorf("capabilities = %v, want drop ALL and nothing added", at(sc, "capabilities"))
	}

	var args []string
	for _, a := range items(at(containers[0], "args")) {
		s, _ := a.(string)
		args = append(args, s)
		if l := strings.ToLower(s); strings.HasPrefix(l, "--api") || strings.Contains(l, "dashboard") {
			t.Errorf("the dashboard or API is turned on: %q", s)
		}
	}
	for _, a := range []string{
		"--global.checknewversion=false",
		"--global.sendanonymoususage=false",
		"--providers.kubernetesgateway=true",
		"--providers.kubernetesgateway.statusaddress.ip=127.0.0.1",
		"--entrypoints.web.address=:80",
		"--entrypoints.websecure.address=:443",
	} {
		if !slices.Contains(args, a) {
			t.Errorf("args lack %q", a)
		}
	}
}

func TestNoServiceAndNoLoadBalancer(t *testing.T) {
	for i, s := range plan(t) {
		for _, d := range documents(t, s.Manifest) {
			if d["kind"] == "Service" {
				t.Errorf("step %d holds a Service", i)
			}
		}
		if bytes.Contains(s.Manifest, []byte("LoadBalancer")) {
			t.Errorf("step %d names LoadBalancer", i)
		}
	}
}

func TestTheGatewayClassAndGateway(t *testing.T) {
	docs := documents(t, plan(t)[2].Manifest)
	if len(docs) != 2 {
		t.Fatalf("%d documents, want the class and the gateway", len(docs))
	}
	class := byKind(t, docs, "GatewayClass")
	if at(class, "metadata", "name") != clusterrouting.GatewayClassName || at(class, "spec", "controllerName") != "traefik.io/gateway-controller" {
		t.Errorf("class = %v", class)
	}
	gw := byKind(t, docs, "Gateway")
	if at(gw, "metadata", "name") != clusterrouting.GatewayName || at(gw, "metadata", "namespace") != clusterrouting.GatewayNamespace ||
		at(gw, "spec", "gatewayClassName") != clusterrouting.GatewayClassName {
		t.Errorf("gateway = %v", gw)
	}
	l := items(at(gw, "spec", "listeners"))
	if len(l) != 1 || at(l[0], "protocol") != "HTTP" || at(l[0], "port") != 80 || at(l[0], "allowedRoutes", "namespaces", "from") != "All" {
		t.Errorf("listeners = %v, want one HTTP listener on 80 open to all namespaces", l)
	}
}

func TestThePlanOrderAndWaits(t *testing.T) {
	p := plan(t)
	var crds []string
	for _, n := range clusterrouting.CRDNames() {
		crds = append(crds, "crd/"+n)
	}
	want := [][]clusterrouting.Wait{
		{{Kind: clusterrouting.Established, Objects: crds, Timeout: 60 * time.Second}},
		{{Kind: clusterrouting.Rollout, Namespace: "devdesk-traefik", Objects: []string{"deployment/traefik"}, Timeout: 300 * time.Second}},
		{
			{Kind: clusterrouting.Accepted, Objects: []string{"gatewayclass/traefik"}, Timeout: 60 * time.Second},
			{Kind: clusterrouting.Programmed, Namespace: "default", Objects: []string{"gateway/traefik"}, Timeout: 60 * time.Second},
		},
	}
	for i, s := range p {
		if s.Name == "" || len(s.Manifest) == 0 {
			t.Errorf("step %d has no name or no manifest", i)
		}
		if !reflect.DeepEqual(s.Waits, want[i]) {
			t.Errorf("step %d waits = %+v, want %+v", i, s.Waits, want[i])
		}
	}
}

func TestThePlanSharesNoMemory(t *testing.T) {
	a, b := plan(t), plan(t)
	before := make([]clusterrouting.Step, len(b))
	for i, s := range b {
		before[i] = clusterrouting.Step{Name: s.Name, Manifest: bytes.Clone(s.Manifest)}
		for _, w := range s.Waits {
			w.Objects = slices.Clone(w.Objects)
			before[i].Waits = append(before[i].Waits, w)
		}
	}
	for i := range a {
		a[i].Name = "changed"
		a[i].Manifest[0] ^= 0xff
		for j := range a[i].Waits {
			a[i].Waits[j].Timeout = 0
			a[i].Waits[j].Objects[0] = "changed"
		}
	}
	for name, got := range map[string][]clusterrouting.Step{"the other plan": b, "a new plan": plan(t)} {
		if !reflect.DeepEqual(got, before) {
			t.Errorf("%s changed with the first one", name)
		}
	}
}

func example(t *testing.T, name string) []doc {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return documents(t, b)
}

func TestTheUserExamples(t *testing.T) {
	app := example(t, "example-app.yaml")
	byKind(t, app, "Deployment")
	byKind(t, app, "Service")

	route := byKind(t, example(t, "example-httproute.yaml"), "HTTPRoute")
	parents := items(at(route, "spec", "parentRefs"))
	if len(parents) != 1 || at(parents[0], "name") != clusterrouting.GatewayName {
		t.Errorf("parentRefs = %v, want %s", parents, clusterrouting.GatewayName)
	}

	tls := example(t, "example-tls-gateway.yaml")
	gw := byKind(t, tls, "Gateway")
	l := items(at(gw, "spec", "listeners"))
	// The entry point's port, not the host port: 8443 is refused by the controller.
	if at(gw, "spec", "gatewayClassName") != clusterrouting.GatewayClassName || len(l) != 1 ||
		at(l[0], "port") != 443 || at(l[0], "protocol") != "HTTPS" {
		t.Errorf("TLS gateway = %v", gw)
	}
	tlsRoute := byKind(t, tls, "HTTPRoute")
	parents = items(at(tlsRoute, "spec", "parentRefs"))
	if len(parents) != 1 || at(parents[0], "name") != at(gw, "metadata", "name") {
		t.Errorf("TLS route parentRefs = %v", parents)
	}
}
