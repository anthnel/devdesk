package clusterrouting_test

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
)

// The Gateway API section of the user page is held to what the code applies and says (DEVDESK-1081).
func TestTheUserPageMatchesTheInstall(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	page := read("../../docs-site/docs/reference/clusters.md")

	for _, name := range []string{"example-app.yaml", "example-httproute.yaml", "example-tls-gateway.yaml"} {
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
		cluster.RoutingControlPlanesReason(cluster.RoutingGatewayAPI), cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI), cluster.ReasonRoutingPortInProfile,
		cluster.ReasonRoutingSamePorts, cluster.ReasonRoutingPort, cluster.RoutingImageNotMirroredWarning(cluster.RoutingGatewayAPI),
		cluster.RoutingPrivilegedPortWarning(80),
	}
	for _, why := range []cluster.RoutingFailure{
		cluster.RoutingFailureUnknown, cluster.RoutingFailureEngine, cluster.RoutingFailureImagePull,
		cluster.RoutingFailureNotReady, cluster.RoutingFailureNoAnswer,
	} {
		wants = append(wants, cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, why))
	}
	for _, want := range wants {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}
