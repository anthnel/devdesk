package clusterrouting_test

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
)

// The routing sections of the user page are held to what the code applies and says (DEVDESK-1081, DEVDESK-1093).
func TestTheUserPageMatchesTheInstall(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	page := read("../../docs-site/docs/reference/clusters.md")

	for _, name := range []string{
		"example-app.yaml", "example-httproute.yaml", "example-tls-gateway.yaml",
		"example-ingress.yaml", "example-tls-ingress.yaml",
	} {
		if !strings.Contains(page, "```yaml\n"+read("testdata/"+name)+"```\n") {
			t.Errorf("the page does not hold testdata/%s as it is", name)
		}
	}

	wants := []string{
		clusterrouting.GatewayAPIVersion, clusterrouting.GatewayAPIChannel,
		clusterrouting.ControllerName + " " + clusterrouting.ControllerVersion,
		clusterrouting.Namespace,
		clusterrouting.GatewayNamespace + "/" + clusterrouting.GatewayName,
		"| HTTP port | " + strconv.Itoa(cluster.DefaultRoutingHTTPPort) + " | " + strconv.Itoa(cluster.RoutingNodeHTTPPort) + " |",
		"| HTTPS port | " + strconv.Itoa(cluster.DefaultRoutingHTTPSPort) + " | " + strconv.Itoa(cluster.RoutingNodeHTTPSPort) + " |",
		cluster.ReasonRoutingPortInProfile, cluster.ReasonRoutingSamePorts, cluster.ReasonRoutingPort,
		cluster.RoutingPrivilegedPortWarning(80),
		// What Ingress installs and serves.
		"| IngressClass | `" + clusterrouting.IngressClassName + "`, marked as the default class |",
		"**every `Ingress` without `ingressClassName` is served**",
		"traefik.ingress.kubernetes.io/router.entrypoints: websecure",
		"**The annotation is required.** Without it, an `Ingress` with `tls` is served in clear text on HTTP and answers 404 on\nHTTPS.",
		"Port 8443 is open even without a TLS `Ingress`.",
		"**every Secret of the cluster**, in every namespace, and can list the nodes",
		"No Gateway API definition is installed.",
		"does not install Ingress on an existing cluster, update it or remove it.",
	}
	for _, mode := range cluster.RoutingModes() {
		wants = append(wants, cluster.RoutingControlPlanesReason(mode), cluster.RoutingNodePortsReason(mode),
			cluster.RoutingImageNotMirroredWarning(mode))
		for _, why := range []cluster.RoutingFailure{
			cluster.RoutingFailureUnknown, cluster.RoutingFailureEngine, cluster.RoutingFailureImagePull,
			cluster.RoutingFailureNotReady, cluster.RoutingFailureNoAnswer,
		} {
			wants = append(wants, cluster.RoutingFailedMessage(mode, why))
		}
	}
	for _, want := range wants {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}
