package clusterrouting_test

import (
	"crypto/sha256"
	"encoding/hex"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/clusterrouting"
)

const (
	crdFile = "manifests/gateway-api-v1.7.1-standard-install.yaml"
	// The upstream v1.7.1 standard-install.yaml, unchanged.
	crdSHA256          = "cf9ea2a1d53aec68bacc6cc47985cdd8143b6fb217ef6e6944693555acb67f54"
	controllerFile     = "manifests/traefik-v3.8.3-gateway.yaml"
	controllerSHA256   = "a5f6b315f402a40a77c48a9b65faf660b3e59da14a0257f49d80ab1cb437fb3b"
	gatewayFile        = "manifests/gateway.yaml"
	gatewaySHA256      = "a8d72168d0784fe09a2743bf251e343db904b6262c4eb3b656477cbf4c4a411d"
	ingressFile        = "manifests/traefik-v3.8.3-ingress.yaml"
	ingressSHA256      = "f61602778c404e770c1f55959654d63c0af4d853b40524f18e293f358a65919f"
	ingressClassFile   = "manifests/ingressclass.yaml"
	ingressClassSHA256 = "1098bc9e5fdb1a481f9d86dd33bf00cde0ea511514a3be50138a8f9f9682f747"
	traefikPin         = "docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09"
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// The files are the pinned ones: the CRDs are upstream's, the others are reviewed here.
func TestTheManifestFilesArePinned(t *testing.T) {
	for file, want := range map[string]string{crdFile: crdSHA256, controllerFile: controllerSHA256, gatewayFile: gatewaySHA256,
		ingressFile: ingressSHA256, ingressClassFile: ingressClassSHA256} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := sum(b); got != want {
			t.Errorf("sha256(%s) = %s, want %s", file, got, want)
		}
	}
}

// What is embedded and applied is those same files.
func TestThePlanAppliesThePinnedFiles(t *testing.T) {
	for name, c := range map[string]struct {
		kind clusterrouting.Kind
		want []string
	}{
		"Gateway API": {clusterrouting.KindGatewayAPI, []string{crdSHA256, controllerSHA256, gatewaySHA256}},
		"Ingress":     {clusterrouting.KindIngress, []string{ingressClassSHA256, ingressSHA256}},
	} {
		plan := clusterrouting.Plan(c.kind)
		if len(plan) != len(c.want) {
			t.Errorf("%s: the plan has %d steps, want %d", name, len(plan), len(c.want))
			continue
		}
		for i, w := range c.want {
			if got := sum(plan[i].Manifest); got != w {
				t.Errorf("%s: sha256(plan[%d].Manifest) = %s, want %s", name, i, got, w)
			}
		}
	}
}

func TestTheConstantsArePinned(t *testing.T) {
	for name, c := range map[string]struct{ got, want string }{
		"GatewayAPIVersion": {clusterrouting.GatewayAPIVersion, "v1.7.1"},
		"GatewayAPIChannel": {clusterrouting.GatewayAPIChannel, "Standard"},
		"ControllerName":    {clusterrouting.ControllerName, "Traefik"},
		"ControllerVersion": {clusterrouting.ControllerVersion, "v3.8.3"},
		"ControllerImage":   {clusterrouting.ControllerImage, traefikPin},
		"Namespace":         {clusterrouting.Namespace, "devdesk-traefik"},
		"Deployment":        {clusterrouting.Deployment, "traefik"},
		"GatewayClassName":  {clusterrouting.GatewayClassName, "traefik"},
		"GatewayNamespace":  {clusterrouting.GatewayNamespace, "default"},
		"GatewayName":       {clusterrouting.GatewayName, "traefik"},
		"IngressClassName":  {clusterrouting.IngressClassName, "traefik"},
		"IngressController": {clusterrouting.IngressController, "traefik.io/ingress-controller"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
}

// importsRouting reports whether a Go source imports this package.
func importsRouting(t *testing.T, name string, src []byte) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range f.Imports {
		if p, _ := strconv.Unquote(i.Path.Value); p == "github.com/anthnel/devdesk/internal/clusterrouting" {
			return true
		}
	}
	return false
}

// Only the backend executes the plan; the view reads Capabilities.
func TestOnlyTheBackendImportsThePlan(t *testing.T) {
	if !importsRouting(t, "x.go", []byte("package x\nimport _ \"github.com/anthnel/devdesk/internal/clusterrouting\"\n")) {
		t.Fatal("the detector is blind")
	}
	read := 0
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("../..", path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasPrefix(rel, "internal/clusterrouting/") || strings.HasPrefix(rel, "internal/kind/") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		read++
		if importsRouting(t, rel, src) {
			t.Errorf("%s imports internal/clusterrouting: only internal/kind may", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if read < 100 {
		t.Fatalf("read %d files, want the whole module", read)
	}
}
