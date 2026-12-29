package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
)

// Routing of a cluster creation: Gateway API (DEVDESK-1076, step 1) and Ingress (DEVDESK-1079,
// step 1). The sentences of Gateway API are held byte for byte.

const (
	msgRoutingPrefix = "The cluster is ready, but Gateway API was not installed: "
	httpField        = "routing.http_port"
	httpsField       = "routing.https_port"
)

var loopbackV4 = netip.MustParseAddr("127.0.0.1")

func gatewayRouting(httpPort, httpsPort uint16) cluster.Routing {
	return cluster.Routing{Mode: cluster.RoutingGatewayAPI, HTTPPort: httpPort, HTTPSPort: httpsPort}
}

func routingCaps() cluster.Capabilities {
	spec := func(m cluster.RoutingMode) cluster.RoutingSpec {
		return cluster.RoutingSpec{Mode: m, API: "v1", Controller: "c 1", Images: []string{"docker.io/library/x@sha256:abc"}, AddedTime: "a while"}
	}
	return cluster.Capabilities{Routings: []cluster.RoutingSpec{spec(cluster.RoutingGatewayAPI), spec(cluster.RoutingIngress)}}
}

// routedModes are the two modes the tables run for.
var routedModes = []cluster.RoutingMode{cluster.RoutingGatewayAPI, cluster.RoutingIngress}

// inMode is r with its mode replaced, None staying None.
func inMode(r cluster.Routing, m cluster.RoutingMode) cluster.Routing {
	if r.Mode != cluster.RoutingNone {
		r.Mode = m
	}
	return r
}

func published(hostPort, nodePort uint16, protocol string) cluster.Profile {
	return cluster.Profile{Ports: []cluster.PortMapping{{HostPort: hostPort, NodePort: nodePort, Protocol: protocol}}}
}

type fault struct{ field, reason string }

func faultsOf(errs []cluster.RoutingError) []fault {
	var out []fault
	for _, e := range errs {
		out = append(out, fault{e.Field, e.Reason})
	}
	return out
}

func TestRoutingModeLabelsAndDefaults(t *testing.T) {
	if got := cluster.RoutingNone.Label(); got != "None" {
		t.Errorf("RoutingNone.Label() = %q, want None", got)
	}
	if got := cluster.RoutingGatewayAPI.Label(); got != "Gateway API" {
		t.Errorf("RoutingGatewayAPI.Label() = %q, want Gateway API", got)
	}
	if cluster.DefaultRoutingHTTPPort != 8081 || cluster.DefaultRoutingHTTPSPort != 8443 {
		t.Errorf("default ports = %d, %d, want 8081, 8443", cluster.DefaultRoutingHTTPPort, cluster.DefaultRoutingHTTPSPort)
	}
	if cluster.RoutingNodeHTTPPort != 80 || cluster.RoutingNodeHTTPSPort != 443 {
		t.Errorf("node ports = %d, %d, want 80, 443", cluster.RoutingNodeHTTPPort, cluster.RoutingNodeHTTPSPort)
	}
	if cluster.RoutingListenAddress() != loopbackV4 {
		t.Errorf("RoutingListenAddress = %v, want 127.0.0.1", cluster.RoutingListenAddress())
	}
	if got, want := cluster.DefaultRouting(cluster.RoutingGatewayAPI), gatewayRouting(8081, 8443); got != want {
		t.Errorf("DefaultRouting(GatewayAPI) = %+v, want %+v", got, want)
	}
	if got := cluster.DefaultRouting(cluster.RoutingNone); got != (cluster.Routing{}) {
		t.Errorf("DefaultRouting(None) = %+v, want the zero value", got)
	}
}

func TestTheDefaultRoutingPortIsNotTheDefaultProxyPort(t *testing.T) {
	if cluster.DefaultRoutingHTTPPort == config.DefaultProxyPort || cluster.DefaultRoutingHTTPSPort == config.DefaultProxyPort {
		t.Errorf("a default routing port is the default network.proxy_port %d", config.DefaultProxyPort)
	}
}

func TestRoutingPorts(t *testing.T) {
	if got := cluster.RoutingPorts(cluster.Routing{HTTPPort: 8080, HTTPSPort: 8443}); got != nil {
		t.Errorf("RoutingPorts(None) = %v, want nil", got)
	}
	want := []cluster.PortMapping{
		{HostPort: 9080, NodePort: 80, ListenAddress: loopbackV4, Protocol: "TCP"},
		{HostPort: 9443, NodePort: 443, ListenAddress: loopbackV4, Protocol: "TCP"},
	}
	if got := cluster.RoutingPorts(gatewayRouting(9080, 9443)); !slices.Equal(got, want) {
		t.Errorf("RoutingPorts = %v, want %v", got, want)
	}
}

func TestValidateRouting(t *testing.T) {
	tests := []struct {
		name    string
		routing cluster.Routing
		profile cluster.Profile
		want    []fault
	}{
		{"None ignores its ports", cluster.Routing{}, published(8080, 80, "TCP"), nil},
		{"the defaults", gatewayRouting(8081, 8443), cluster.Profile{}, nil},
		{"the bounds of a port", gatewayRouting(1, 65535), cluster.Profile{}, nil},
		{"HTTP port zero", gatewayRouting(0, 8443), cluster.Profile{}, []fault{{httpField, cluster.ReasonRoutingPort}}},
		{"HTTPS port zero", gatewayRouting(8080, 0), cluster.Profile{}, []fault{{httpsField, cluster.ReasonRoutingPort}}},
		{"both ports zero, in document order", gatewayRouting(0, 0), cluster.Profile{},
			[]fault{{httpField, cluster.ReasonRoutingPort}, {httpsField, cluster.ReasonRoutingPort}}},
		{"the same port twice", gatewayRouting(8080, 8080), cluster.Profile{}, []fault{{httpsField, cluster.ReasonRoutingSamePorts}}},
		{"HTTP port published by the profile", gatewayRouting(8080, 8443), published(8080, 30000, "TCP"),
			[]fault{{httpField, cluster.ReasonRoutingPortInProfile}}},
		{"HTTPS port published by the profile", gatewayRouting(8080, 8443), published(8443, 30000, "TCP"),
			[]fault{{httpsField, cluster.ReasonRoutingPortInProfile}}},
		{"an empty protocol is TCP", gatewayRouting(8080, 8443), published(8080, 30000, ""),
			[]fault{{httpField, cluster.ReasonRoutingPortInProfile}}},
		{"a lower case protocol", gatewayRouting(8080, 8443), published(8080, 30000, "tcp"),
			[]fault{{httpField, cluster.ReasonRoutingPortInProfile}}},
		{"another listen address still conflicts", gatewayRouting(8080, 8443), cluster.Profile{Ports: []cluster.PortMapping{
			{HostPort: 8080, NodePort: 30000, ListenAddress: netip.MustParseAddr("192.0.2.1"), Protocol: "TCP"}}},
			[]fault{{httpField, cluster.ReasonRoutingPortInProfile}}},
		{"the same number on UDP", gatewayRouting(8080, 8443), published(8080, 30000, "UDP"), nil},
		{"node port 80 on UDP", gatewayRouting(8080, 8443), published(9000, 80, "UDP"), nil},
	}
	for _, tt := range tests {
		for _, mode := range routedModes {
			t.Run(mode.Label()+"/"+tt.name, func(t *testing.T) {
				got := faultsOf(cluster.ValidateRouting(inMode(tt.routing, mode), tt.profile, routingCaps()))
				if !slices.Equal(got, tt.want) {
					t.Errorf("ValidateRouting = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

func TestRoutingRefusal(t *testing.T) {
	cp := cluster.NodeSpec{Role: cluster.RoleControlPlane}
	worker := cluster.NodeSpec{Role: cluster.RoleWorker}
	tests := []struct {
		name    string
		mode    cluster.RoutingMode
		profile cluster.Profile
		caps    cluster.Capabilities
		refused bool
		reason  *string // the exact reason, when refused
	}{
		{"None is never refused", cluster.RoutingNone, published(9000, 80, "TCP"), cluster.Capabilities{}, false, nil},
		{"a profile with no node listed", cluster.RoutingGatewayAPI, cluster.Profile{}, routingCaps(), false, nil},
		{"one control plane and workers", cluster.RoutingGatewayAPI, cluster.Profile{Nodes: []cluster.NodeSpec{cp, worker, worker}}, routingCaps(), false, nil},
		{"two control planes", cluster.RoutingGatewayAPI, cluster.Profile{Nodes: []cluster.NodeSpec{cp, cp}}, routingCaps(), true, ptr(cluster.RoutingControlPlanesReason(cluster.RoutingGatewayAPI))},
		{"three control planes", cluster.RoutingGatewayAPI, cluster.Profile{Nodes: []cluster.NodeSpec{cp, cp, cp}}, routingCaps(), true, ptr(cluster.RoutingControlPlanesReason(cluster.RoutingGatewayAPI))},
		{"node port 80", cluster.RoutingGatewayAPI, published(9000, 80, "TCP"), routingCaps(), true, ptr(cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI))},
		{"node port 443", cluster.RoutingGatewayAPI, published(9000, 443, ""), routingCaps(), true, ptr(cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI))},
		{"node port 80 on UDP", cluster.RoutingGatewayAPI, published(9000, 80, "UDP"), routingCaps(), false, nil},
		{"a backend that does not declare the mode", cluster.RoutingGatewayAPI, cluster.Profile{}, cluster.Capabilities{}, true, ptr(cluster.RoutingNotOfferedReason(cluster.RoutingGatewayAPI))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cluster.RoutingRefusal(tt.mode, tt.profile, tt.caps)
			if !tt.refused {
				if got != "" {
					t.Errorf("RoutingRefusal = %q, want none", got)
				}
				return
			}
			if got == "" || got != *tt.reason {
				t.Errorf("RoutingRefusal = %q, want %q (not empty)", got, *tt.reason)
			}
			r := gatewayRouting(8080, 8443)
			want := fault{"routing", *tt.reason}
			if faults := faultsOf(cluster.ValidateRouting(r, tt.profile, tt.caps)); !slices.Contains(faults, want) {
				t.Errorf("ValidateRouting = %v, want it to hold %v", faults, want)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestRequestValidateAndRouting(t *testing.T) {
	cp := cluster.NodeSpec{Role: cluster.RoleControlPlane}
	tests := []struct {
		name    string
		routing cluster.Routing
		profile cluster.Profile
		refused bool
	}{
		{"None with any ports", cluster.Routing{HTTPPort: 5, HTTPSPort: 5}, published(5, 80, "TCP"), false},
		{"a valid Gateway API (the offered check is the backend's)", gatewayRouting(8080, 8443), cluster.Profile{}, false},
		{"an unknown mode", cluster.Routing{Mode: cluster.RoutingMode(99), HTTPPort: 8080, HTTPSPort: 8443}, cluster.Profile{}, true},
		{"a zero port", gatewayRouting(0, 8443), cluster.Profile{}, true},
		{"the same ports", gatewayRouting(61234, 61234), cluster.Profile{}, true},
		{"a port of the profile", gatewayRouting(61234, 8443), published(61234, 30000, "TCP"), true},
		{"node port 443 in the profile", gatewayRouting(61234, 8443), published(9000, 443, "TCP"), true},
		{"several control planes", gatewayRouting(61234, 8443), cluster.Profile{Nodes: []cluster.NodeSpec{cp, cp}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest(t)
			r.Routing, r.Profile = tt.routing, tt.profile
			err := r.Validate()
			if !tt.refused {
				if err != nil {
					t.Errorf("Validate = %v, want it accepted", err)
				}
				return
			}
			if !errors.Is(err, cluster.ErrInvalidRouting) {
				t.Fatalf("Validate = %v, want an error that Is ErrInvalidRouting", err)
			}
			var refused *cluster.RoutingError
			if !errors.As(err, &refused) || refused.Reason == "" {
				t.Fatalf("Validate = %v, want a *RoutingError with a reason", err)
			}
			if strings.Contains(err.Error(), "61234") {
				t.Errorf("Error() = %q holds the refused value", err)
			}
			if got := cluster.UserMessage(err); got != refused.Reason {
				t.Errorf("UserMessage = %q, want the reason %q", got, refused.Reason)
			}
		})
	}
}

func TestRoutingSentences(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{cluster.ReasonRoutingPort, "Port must be a number from 1 to 65535"},
		{cluster.ReasonRoutingSamePorts, "The HTTP and HTTPS ports must differ"},
		{cluster.ReasonRoutingPortInProfile, "The profile already publishes this host port"},
		{cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI), "The profile already publishes node port 80 or 443, which Gateway API needs"},
		{cluster.RoutingNotOfferedReason(cluster.RoutingGatewayAPI), "Gateway API is not offered for this cluster tool"},
		{cluster.RoutingImageNotMirroredWarning(cluster.RoutingGatewayAPI), "The Gateway API image comes from docker.io, which no registry of the profile serves"},
		{cluster.RoutingControlPlanesReason(cluster.RoutingGatewayAPI), "Gateway API needs a profile with a single control plane"},
		{cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureUnknown), "The cluster is ready, but Gateway API was not installed: check logs"},
		{cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureEngine), "The cluster is ready, but Gateway API was not installed: the container engine could not be reached"},
		{cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureImagePull), "The cluster is ready, but Gateway API was not installed: its image could not be pulled"},
		{cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureNotReady), "The cluster is ready, but Gateway API was not installed: it did not become ready in time"},
		{cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, cluster.RoutingFailureNoAnswer), "The cluster is ready and Gateway API is installed, but the HTTP port did not answer"},
		{cluster.RoutingPrivilegedPortWarning(80), "Port 80 is below 1024: an engine running without root may not be allowed to publish it"},
	} {
		if c.got != c.want {
			t.Errorf("sentence %q, want %q", c.got, c.want)
		}
	}
}

func TestRoutingSpecFor(t *testing.T) {
	caps := routingCaps()
	got, ok := caps.RoutingSpecFor(cluster.RoutingGatewayAPI)
	if !ok || got.Controller != "c 1" {
		t.Errorf("RoutingSpecFor(GatewayAPI) = (%+v, %v), want the declared spec", got, ok)
	}
	if _, ok := caps.RoutingSpecFor(cluster.RoutingNone); ok {
		t.Error("RoutingSpecFor(None) = true, want false: None is not declared")
	}
}

func TestRoutingWarnings(t *testing.T) {
	const (
		imageText = "The Gateway API image comes from docker.io, which no registry of the profile serves"
		low80     = "Port 80 is below 1024: an engine running without root may not be allowed to publish it"
		low443    = "Port 443 is below 1024: an engine running without root may not be allowed to publish it"
	)
	imageTexts := map[cluster.RoutingMode]string{
		cluster.RoutingGatewayAPI: imageText,
		cluster.RoutingIngress:    "The Ingress image comes from docker.io, which no registry of the profile serves",
	}
	holding := func(port uint16, h cluster.PortHolder) func(cluster.PortMapping) (cluster.PortHolder, bool) {
		return func(m cluster.PortMapping) (cluster.PortHolder, bool) {
			want := cluster.PortMapping{HostPort: port, ListenAddress: loopbackV4, Protocol: "TCP"}
			want.NodePort = 80
			if port == 8443 {
				want.NodePort = 443
			}
			return h, m == want
		}
	}
	machine := cluster.PortHolder{Kind: cluster.HolderMachine}
	tests := []struct {
		name    string
		routing cluster.Routing
		profile cluster.Profile
		checks  cluster.RoutingChecks
		want    []cluster.Warning
	}{
		{"nothing to say", gatewayRouting(8080, 8443), cluster.Profile{}, cluster.RoutingChecks{}, nil},
		{"None says nothing", cluster.Routing{HTTPPort: 80, HTTPSPort: 443}, cluster.Profile{Registries: []cluster.Registry{registry("ghcr.io")}},
			cluster.RoutingChecks{Rootless: cluster.KnownYes, PortHolder: holding(80, machine)}, nil},
		{"the HTTP port is held", gatewayRouting(8080, 8443), cluster.Profile{}, cluster.RoutingChecks{PortHolder: holding(8080, machine)},
			[]cluster.Warning{{Field: httpField, Text: cluster.PortInUseWarning(8080)}}},
		{"the HTTPS port is held by a cluster", gatewayRouting(8080, 8443), cluster.Profile{},
			cluster.RoutingChecks{PortHolder: holding(8443, cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: "old"})},
			[]cluster.Warning{{Field: httpsField, Text: cluster.PortUsedByClusterWarning(8443, "old")}}},
		{"the proxy", gatewayRouting(8080, 8443), cluster.Profile{},
			cluster.RoutingChecks{PortHolder: holding(8080, cluster.PortHolder{Kind: cluster.HolderProxy})},
			[]cluster.Warning{{Field: httpField, Text: cluster.PortIsProxyPortWarning(8080)}}},
		{"low ports on a rootless engine", gatewayRouting(80, 443), cluster.Profile{}, cluster.RoutingChecks{Rootless: cluster.KnownYes},
			[]cluster.Warning{{Field: httpField, Text: low80}, {Field: httpsField, Text: low443}}},
		{"port 1024 is not low", gatewayRouting(1024, 8443), cluster.Profile{}, cluster.RoutingChecks{Rootless: cluster.KnownYes}, nil},
		{"rootless not read", gatewayRouting(80, 443), cluster.Profile{}, cluster.RoutingChecks{}, nil},
		{"an engine with root", gatewayRouting(80, 443), cluster.Profile{}, cluster.RoutingChecks{Rootless: cluster.KnownNo}, nil},
		{"registries without docker.io", gatewayRouting(8080, 8443), cluster.Profile{Registries: []cluster.Registry{registry("ghcr.io")}},
			cluster.RoutingChecks{}, []cluster.Warning{{Text: imageText}}},
		{"registries with docker.io", gatewayRouting(8080, 8443),
			cluster.Profile{Registries: []cluster.Registry{registry("ghcr.io"), registry("docker.io")}}, cluster.RoutingChecks{}, nil},
	}
	for _, tt := range tests {
		for _, mode := range routedModes {
			t.Run(mode.Label()+"/"+tt.name, func(t *testing.T) {
				got := inMode(tt.routing, mode).Warnings(tt.profile, tt.checks)
				wanted := slices.Clone(tt.want)
				for i := range wanted {
					if wanted[i].Text == imageText {
						wanted[i].Text = imageTexts[mode]
					}
				}
				if len(got) != len(wanted) {
					t.Fatalf("Warnings = %+v, want %d", got, len(wanted))
				}
				for _, w := range got {
					if w.Field == "" {
						t.Errorf("warning %q names no field", w.Text)
					}
				}
				for _, want := range wanted {
					// The field of the image warning is not written by the plan: only its presence is held.
					if !slices.ContainsFunc(got, func(w cluster.Warning) bool {
						return w.Text == want.Text && (want.Field == "" || w.Field == want.Field)
					}) {
						t.Errorf("Warnings = %+v, want %+v in it", got, want)
					}
				}
			})
		}
	}
}

func TestClassRoutingFailedIsAppended(t *testing.T) {
	if cluster.ClassRoutingFailed != cluster.ClassKubeconfigInUse+1 {
		t.Errorf("ClassRoutingFailed = %d, want %d: new classes go last", cluster.ClassRoutingFailed, cluster.ClassKubeconfigInUse+1)
	}
	if got := cluster.ClassRoutingFailed.String(); got != "routing failed" {
		t.Errorf("String() = %q, want %q", got, "routing failed")
	}
}

func TestNewRoutingError(t *testing.T) {
	dev := mustName(t, "dev")
	tests := []struct {
		why  cluster.RoutingFailure
		want string // of the sentence, after the prefix
	}{
		{cluster.RoutingFailureImagePull, "its image could not be pulled"},
		{cluster.RoutingFailureNotReady, "it did not become ready in time"},
		{cluster.RoutingFailureEngine, "the container engine could not be reached"},
		{cluster.RoutingFailureUnknown, "check logs"},
		{cluster.RoutingFailure(99), "check logs"},
		// The controller is there when the port does not answer: its own sentence, not msgRoutingPrefix.
		{cluster.RoutingFailureNoAnswer, "The cluster is ready and Gateway API is installed, but the HTTP port did not answer"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(int(tt.why)), func(t *testing.T) {
			wrapped := errors.New("wrapped")
			e := cluster.NewRoutingError(dev, cluster.RoutingGatewayAPI, tt.why, "secret cause\nsecond line", wrapped)
			err := fmt.Errorf("creating: %w", e)

			if cluster.ClassOf(err) != cluster.ClassRoutingFailed || !errors.Is(err, cluster.ErrRoutingFailed) {
				t.Errorf("class = %v, want ClassRoutingFailed matching ErrRoutingFailed", cluster.ClassOf(err))
			}
			if !cluster.ClusterLeft(err) {
				t.Error("ClusterLeft = false, want true: the cluster is there")
			}
			if !errors.Is(err, wrapped) {
				t.Error("the wrapped error is lost")
			}
			if got, want := e.Error(), "cluster create failed: routing failed"; got != want {
				t.Errorf("Error() = %q, want %q", got, want)
			}
			msg := e.UserMessage()
			want := msgRoutingPrefix + tt.want
			if tt.why == cluster.RoutingFailureNoAnswer {
				want = tt.want
			}
			if msg != want {
				t.Errorf("UserMessage() = %q, want %q", msg, want)
			}
			if got := cluster.RoutingFailedMessage(cluster.RoutingGatewayAPI, tt.why); got != msg {
				t.Errorf("RoutingFailedMessage = %q, want the UserMessage %q", got, msg)
			}
			if _, _, ok := cluster.ParseRoutingFailedMessage(msg); !ok {
				t.Errorf("ParseRoutingFailedMessage(%q) = false", msg)
			}
			if toolWord.MatchString(msg) {
				t.Errorf("UserMessage() = %q names the tool", msg)
			}
			if !strings.Contains(e.LogText(), "secret cause") || strings.Contains(msg+e.Error(), "secret cause") {
				t.Errorf("the cause belongs to LogText() only: %q / %q / %q", e.LogText(), msg, e.Error())
			}
			if mode, why, ok := cluster.RoutingOf(err); !ok || mode != cluster.RoutingGatewayAPI || why != tt.why {
				t.Errorf("RoutingOf = (%v, %v, %v), want (Gateway API, %v, true)", mode, why, ok, tt.why)
			}
		})
	}
}

func TestRoutingOfAnythingElse(t *testing.T) {
	for _, err := range []error{nil, context.Canceled, errors.New("boom"),
		cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, mustName(t, "dev"), "", nil)} {
		if mode, why, ok := cluster.RoutingOf(err); ok {
			t.Errorf("RoutingOf(%v) = (%v, %v, true), want false", err, mode, why)
		}
	}
	for _, text := range []string{"", cluster.MsgFailed, cluster.MsgTimeoutLeft} {
		if _, _, ok := cluster.ParseRoutingFailedMessage(text); ok {
			t.Errorf("ParseRoutingFailedMessage(%q) = true", text)
		}
	}
}
