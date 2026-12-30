package kind

import (
	"bytes"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/anthnel/devdesk/internal/cluster"
)

// DEVDESK-1076, step 4: the two routing ports in the native configuration.

func mustConfig(t *testing.T, req cluster.Request) []byte {
	t.Helper()
	out, err := nativeConfig(req)
	if err != nil {
		t.Fatalf("nativeConfig = %v", err)
	}
	return out
}

func gatewayRouting(http, https uint16) cluster.Routing {
	return cluster.Routing{Mode: cluster.RoutingGatewayAPI, HTTPPort: http, HTTPSPort: https}
}

func TestTheRoutingPortsGoOnTheControlPlaneOnly(t *testing.T) {
	req := cluster.Request{
		Profile: cluster.Profile{Nodes: []cluster.NodeSpec{worker(""), controlPlane(""), worker("")}},
		Routing: gatewayRouting(18080, 18443),
	}
	var doc nativeCluster
	if err := yaml.Unmarshal(mustConfig(t, req), &doc); err != nil {
		t.Fatal(err)
	}
	want := []nativePort{
		{ContainerPort: 80, HostPort: 18080, ListenAddress: "127.0.0.1", Protocol: "TCP"},
		{ContainerPort: 443, HostPort: 18443, ListenAddress: "127.0.0.1", Protocol: "TCP"},
	}
	for _, n := range doc.Nodes {
		if n.Role == string(cluster.RoleControlPlane) {
			if !slices.Equal(n.ExtraPortMappings, want) {
				t.Errorf("control plane mappings = %+v, want %+v", n.ExtraPortMappings, want)
			}
		} else if len(n.ExtraPortMappings) != 0 {
			t.Errorf("a %s publishes %+v", n.Role, n.ExtraPortMappings)
		}
	}
}

// The routing ports come after those of the profile, written as the profile would write them.
func TestARoutingIsTwoMorePortsAfterThoseOfTheProfile(t *testing.T) {
	own := cluster.PortMapping{HostPort: 18081, NodePort: 30080, Protocol: "TCP"}
	routing := gatewayRouting(8080, 8443)
	got := mustConfig(t, cluster.Request{Profile: cluster.Profile{Ports: []cluster.PortMapping{own}}, Routing: routing})
	want := mustConfig(t, cluster.Request{Profile: cluster.Profile{Ports: append([]cluster.PortMapping{own}, cluster.RoutingPorts(routing)...)}})
	if !bytes.Equal(got, want) {
		t.Errorf("configuration with a routing:\n%s\nwant:\n%s", got, want)
	}
}

func TestNoRoutingLeavesTheConfigurationByteForByte(t *testing.T) {
	profile := cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane(""), worker("")}}
	got := mustConfig(t, cluster.Request{Profile: profile, Routing: cluster.Routing{HTTPPort: 8080, HTTPSPort: 8443}})
	want := mustConfig(t, cluster.Request{Profile: profile})
	if !bytes.Equal(got, want) {
		t.Errorf("RoutingNone changed the configuration:\n%s\nwant:\n%s", got, want)
	}
}

// Ingress publishes the very same two ports (DEVDESK-1093): the configuration is that of Gateway API.
func TestAnIngressRoutingGivesTheConfigurationOfGatewayAPI(t *testing.T) {
	profile := cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane(""), worker("")}}
	ingress := gatewayRouting(18080, 18443)
	ingress.Mode = cluster.RoutingIngress

	got := mustConfig(t, cluster.Request{Profile: profile, Routing: ingress})

	if want := mustConfig(t, cluster.Request{Profile: profile, Routing: gatewayRouting(18080, 18443)}); !bytes.Equal(got, want) {
		t.Errorf("configuration of Ingress:\n%s\nwant that of Gateway API:\n%s", got, want)
	}
}
