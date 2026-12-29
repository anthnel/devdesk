package kind

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The examples of the user page (internal/clusterrouting/testdata) as the routing contracts apply them.
// A contract binary runs in a VM that holds no source file, and go:embed does not reach another package, so
// they are written here and held equal to the files by the test below.
const (
	exampleApp = `apiVersion: apps/v1
kind: Deployment
metadata: {name: whoami, namespace: default}
spec:
  selector: {matchLabels: {app: whoami}}
  template:
    metadata: {labels: {app: whoami}}
    spec:
      containers: [{name: whoami, image: "docker.io/traefik/whoami:v1.11.0", ports: [{containerPort: 80}]}]
---
apiVersion: v1
kind: Service
metadata: {name: whoami, namespace: default}
spec: {selector: {app: whoami}, ports: [{port: 80}]}
`
	exampleHTTPRoute = `apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {name: whoami, namespace: default}
spec:
  parentRefs: [{name: traefik}]
  hostnames: [whoami.localhost]
  rules: [{backendRefs: [{name: whoami, port: 80}]}]
`
	exampleTLSGateway = `apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: my-https, namespace: default}
spec:
  gatewayClassName: traefik
  listeners:
    - name: https
      protocol: HTTPS
      port: 443
      tls: {mode: Terminate, certificateRefs: [{name: my-tls}]}
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {name: whoami-tls, namespace: default}
spec:
  parentRefs: [{name: my-https}]
  hostnames: [whoami.localhost]
  rules: [{backendRefs: [{name: whoami, port: 80}]}]
`
	exampleIngress = `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: whoami, namespace: default}
spec:
  rules:
    - host: whoami.localhost
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}
`
	exampleTLSIngress = `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: whoami-tls
  namespace: default
  annotations: {traefik.ingress.kubernetes.io/router.entrypoints: websecure}
spec:
  tls:
    - hosts: [secure.localhost]
      secretName: whoami-tls
  rules:
    - host: secure.localhost
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}
`
)

func TestTheGatewayExamplesAreTheOnesOfTheTestdata(t *testing.T) {
	for name, got := range map[string]string{
		"example-app.yaml":         exampleApp,
		"example-httproute.yaml":   exampleHTTPRoute,
		"example-tls-gateway.yaml": exampleTLSGateway,
		"example-ingress.yaml":     exampleIngress,
		"example-tls-ingress.yaml": exampleTLSIngress,
	} {
		want, err := os.ReadFile(filepath.Join("..", "clusterrouting", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("the contract applies another text than testdata/%s", name)
		}
	}
}
