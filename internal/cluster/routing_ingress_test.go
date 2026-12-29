package cluster_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The Ingress mode of a routing and the sentences that name their mode (DEVDESK-1079, step 1).

const msgNotOfferedNoLabel = "This routing is not offered for this cluster tool"

var routingFailures = []cluster.RoutingFailure{
	cluster.RoutingFailureUnknown,
	cluster.RoutingFailureEngine,
	cluster.RoutingFailureImagePull,
	cluster.RoutingFailureNotReady,
	cluster.RoutingFailureNoAnswer,
}

func TestRoutingIngressModeIsAppended(t *testing.T) {
	// The values are stable: a new mode goes last.
	if cluster.RoutingNone != 0 || cluster.RoutingGatewayAPI != 1 || cluster.RoutingIngress != 2 {
		t.Errorf("modes = %d, %d, %d, want 0, 1, 2", cluster.RoutingNone, cluster.RoutingGatewayAPI, cluster.RoutingIngress)
	}
	if got := cluster.RoutingIngress.Label(); got != "Ingress" {
		t.Errorf("RoutingIngress.Label() = %q, want Ingress", got)
	}
	got, want := cluster.DefaultRouting(cluster.RoutingIngress),
		cluster.Routing{Mode: cluster.RoutingIngress, HTTPPort: 8081, HTTPSPort: 8443}
	if got != want {
		t.Errorf("DefaultRouting(Ingress) = %+v, want %+v", got, want)
	}
}

func TestRoutingModesListsEveryOfferableMode(t *testing.T) {
	want := []cluster.RoutingMode{cluster.RoutingGatewayAPI, cluster.RoutingIngress}
	got := cluster.RoutingModes()
	if !slices.Equal(got, want) {
		t.Fatalf("RoutingModes() = %v, want %v", got, want)
	}
	got[0] = cluster.RoutingNone
	if again := cluster.RoutingModes(); !slices.Equal(again, want) {
		t.Errorf("RoutingModes() = %v after a write, want fresh memory", again)
	}
}

func TestIngressPublishesTheSameTwoMappings(t *testing.T) {
	got := cluster.RoutingPorts(cluster.Routing{Mode: cluster.RoutingIngress, HTTPPort: 9080, HTTPSPort: 9443})
	want := cluster.RoutingPorts(gatewayRouting(9080, 9443))
	if len(got) != 2 || !slices.Equal(got, want) {
		t.Errorf("RoutingPorts(Ingress) = %v, want %v", got, want)
	}
}

func TestIngressRefusals(t *testing.T) {
	cp := cluster.NodeSpec{Role: cluster.RoleControlPlane}
	gatewayOnly := cluster.Capabilities{Routings: []cluster.RoutingSpec{{Mode: cluster.RoutingGatewayAPI}}}
	tests := []struct {
		name    string
		profile cluster.Profile
		caps    cluster.Capabilities
		want    string
	}{
		{"two control planes", cluster.Profile{Nodes: []cluster.NodeSpec{cp, cp}}, routingCaps(),
			"Ingress needs a profile with a single control plane"},
		{"node port 80", published(9000, 80, "TCP"), routingCaps(),
			"The profile already publishes node port 80 or 443, which Ingress needs"},
		{"node port 443", published(9000, 443, "TCP"), routingCaps(),
			"The profile already publishes node port 80 or 443, which Ingress needs"},
		{"a backend that offers Gateway API only", cluster.Profile{}, gatewayOnly,
			"Ingress is not offered for this cluster tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.RoutingRefusal(cluster.RoutingIngress, tt.profile, tt.caps); got != tt.want {
				t.Errorf("RoutingRefusal = %q, want %q", got, tt.want)
			}
			r := cluster.DefaultRouting(cluster.RoutingIngress)
			faults := faultsOf(cluster.ValidateRouting(r, tt.profile, tt.caps))
			if want := (fault{"routing", tt.want}); !slices.Contains(faults, want) {
				t.Errorf("ValidateRouting = %v, want it to hold %v", faults, want)
			}
		})
	}
}

func TestTheReasonFunctionsMatchTheRefusals(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{cluster.RoutingNodePortsReason(cluster.RoutingIngress), "The profile already publishes node port 80 or 443, which Ingress needs"},
		{cluster.RoutingControlPlanesReason(cluster.RoutingIngress), "Ingress needs a profile with a single control plane"},
		{cluster.RoutingNotOfferedReason(cluster.RoutingIngress), "Ingress is not offered for this cluster tool"},
		{cluster.RoutingImageNotMirroredWarning(cluster.RoutingIngress), "The Ingress image comes from docker.io, which no registry of the profile serves"},
	} {
		if c.got != c.want {
			t.Errorf("sentence %q, want %q", c.got, c.want)
		}
		if toolWord.MatchString(c.got) {
			t.Errorf("sentence %q names the tool", c.got)
		}
	}
}

func TestRequestValidateRefusesAModeNoBackendKnows(t *testing.T) {
	r := validRequest(t)
	r.Routing = cluster.Routing{Mode: cluster.RoutingMode(99), HTTPPort: 61234, HTTPSPort: 61235}
	err := r.Validate()
	var refused *cluster.RoutingError
	if !errors.Is(err, cluster.ErrInvalidRouting) || !errors.As(err, &refused) {
		t.Fatalf("Validate = %v, want a *RoutingError that Is ErrInvalidRouting", err)
	}
	if refused.Field != "routing" || refused.Reason != msgNotOfferedNoLabel {
		t.Errorf("RoutingError = %+v, want the field routing and %q", refused, msgNotOfferedNoLabel)
	}
	for _, value := range []string{"99", "61234", "61235"} {
		if strings.Contains(err.Error()+cluster.UserMessage(err), value) {
			t.Errorf("the text %q holds the refused value %s", err, value)
		}
	}
}

func TestRequestValidateAndIngress(t *testing.T) {
	cp := cluster.NodeSpec{Role: cluster.RoleControlPlane}
	ingress := func(httpPort, httpsPort uint16) cluster.Routing {
		return cluster.Routing{Mode: cluster.RoutingIngress, HTTPPort: httpPort, HTTPSPort: httpsPort}
	}
	tests := []struct {
		name    string
		routing cluster.Routing
		profile cluster.Profile
		reason  string // "" when accepted
	}{
		{"valid", ingress(8080, 8443), cluster.Profile{}, ""},
		{"a zero port", ingress(0, 8443), cluster.Profile{}, cluster.ReasonRoutingPort},
		{"the same ports", ingress(61234, 61234), cluster.Profile{}, cluster.ReasonRoutingSamePorts},
		{"a port of the profile", ingress(61234, 8443), published(61234, 30000, "TCP"), cluster.ReasonRoutingPortInProfile},
		{"node port 443", ingress(61234, 8443), published(9000, 443, "TCP"),
			"The profile already publishes node port 80 or 443, which Ingress needs"},
		{"several control planes", ingress(61234, 8443), cluster.Profile{Nodes: []cluster.NodeSpec{cp, cp}},
			"Ingress needs a profile with a single control plane"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest(t)
			r.Routing, r.Profile = tt.routing, tt.profile
			err := r.Validate()
			if tt.reason == "" {
				if err != nil {
					t.Errorf("Validate = %v, want it accepted", err)
				}
				return
			}
			if !errors.Is(err, cluster.ErrInvalidRouting) {
				t.Fatalf("Validate = %v, want an error that Is ErrInvalidRouting", err)
			}
			if got := cluster.UserMessage(err); got != tt.reason {
				t.Errorf("UserMessage = %q, want %q", got, tt.reason)
			}
		})
	}
}

func TestIngressFailureSentences(t *testing.T) {
	const prefix = "The cluster is ready, but Ingress was not installed: "
	want := map[cluster.RoutingFailure]string{
		cluster.RoutingFailureUnknown:   prefix + "check logs",
		cluster.RoutingFailureEngine:    prefix + "the container engine could not be reached",
		cluster.RoutingFailureImagePull: prefix + "its image could not be pulled",
		cluster.RoutingFailureNotReady:  prefix + "it did not become ready in time",
		cluster.RoutingFailureNoAnswer:  "The cluster is ready and Ingress is installed, but the HTTP port did not answer",
	}
	for why, sentence := range want {
		if got := cluster.RoutingFailedMessage(cluster.RoutingIngress, why); got != sentence {
			t.Errorf("RoutingFailedMessage(Ingress, %d) = %q, want %q", why, got, sentence)
		}
		if toolWord.MatchString(sentence) {
			t.Errorf("sentence %q names the tool", sentence)
		}
	}
	if got := cluster.RoutingFailedMessage(cluster.RoutingIngress, cluster.RoutingFailure(99)); got != prefix+"check logs" {
		t.Errorf("RoutingFailedMessage of an unknown failure = %q", got)
	}
}

func TestParseRoutingFailedMessageRoundTrips(t *testing.T) {
	for _, mode := range cluster.RoutingModes() {
		for _, why := range routingFailures {
			t.Run(fmt.Sprintf("%s/%d", mode.Label(), why), func(t *testing.T) {
				text := cluster.RoutingFailedMessage(mode, why)
				gotMode, gotWhy, ok := cluster.ParseRoutingFailedMessage(text)
				if !ok || gotMode != mode || gotWhy != why {
					t.Errorf("ParseRoutingFailedMessage(%q) = (%v, %v, %v), want (%v, %v, true)", text, gotMode, gotWhy, ok, mode, why)
				}
			})
		}
	}
}

func TestParseRoutingFailedMessageRefusesAForeignText(t *testing.T) {
	for _, text := range []string{
		"",
		cluster.MsgFailed,
		cluster.MsgTimeoutLeft,
		"The cluster is ready, but Ingress was not installed: ",
		"The cluster is ready, but Ingress was not installed: something else",
		"The cluster is ready, but Nothing was not installed: check logs",
		cluster.RoutingFailedMessage(cluster.RoutingIngress, cluster.RoutingFailureUnknown) + " ",
	} {
		if mode, why, ok := cluster.ParseRoutingFailedMessage(text); ok {
			t.Errorf("ParseRoutingFailedMessage(%q) = (%v, %v, true), want false", text, mode, why)
		}
	}
}

func TestARoutingErrorKeepsItsMode(t *testing.T) {
	dev := mustName(t, "dev")
	for _, mode := range cluster.RoutingModes() {
		for _, why := range routingFailures {
			t.Run(fmt.Sprintf("%s/%d", mode.Label(), why), func(t *testing.T) {
				e := cluster.NewRoutingError(dev, mode, why, "", nil)
				err := fmt.Errorf("creating: %w", e)
				gotMode, gotWhy, ok := cluster.RoutingOf(err)
				if !ok || gotMode != mode || gotWhy != why {
					t.Errorf("RoutingOf = (%v, %v, %v), want (%v, %v, true)", gotMode, gotWhy, ok, mode, why)
				}
				if got, want := e.UserMessage(), cluster.RoutingFailedMessage(mode, why); got != want {
					t.Errorf("UserMessage = %q, want %q", got, want)
				}
				if !cluster.ClusterLeft(err) {
					t.Error("ClusterLeft = false, want true: the cluster is there")
				}
				if !errors.Is(err, cluster.ErrRoutingFailed) {
					t.Errorf("%v is not ErrRoutingFailed", err)
				}
			})
		}
	}
}
