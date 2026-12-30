package cluster

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Routing of a cluster creation (DEVDESK-1076): what a creation installs to route traffic into
// the cluster, the two host ports it publishes, what it refuses and what it warns of, and the
// failure of an install. The install itself belongs to the backend.

// RoutingMode is what a creation installs to route traffic into the cluster.
type RoutingMode int

const (
	// RoutingNone is the zero value: a creation with no routing.
	RoutingNone RoutingMode = iota
	RoutingGatewayAPI
	RoutingIngress
)

// RoutingModes are the modes a backend may offer, in the order of their values.
func RoutingModes() []RoutingMode { return []RoutingMode{RoutingGatewayAPI, RoutingIngress} }

// Label is the value of the form field.
func (m RoutingMode) Label() string {
	switch m {
	case RoutingNone:
		return "None"
	case RoutingGatewayAPI:
		return "Gateway API"
	case RoutingIngress:
		return "Ingress"
	}
	return ""
}

// Routing is the routing of one creation. The ports are on this machine; they are read only
// when Mode is not RoutingNone.
type Routing struct {
	Mode      RoutingMode
	HTTPPort  uint16
	HTTPSPort uint16
}

// The host ports a form starts with, and the node ports they reach. The HTTP one is not 8080,
// which is the default network.proxy_port.
const (
	DefaultRoutingHTTPPort  = 8081
	DefaultRoutingHTTPSPort = 8443
	RoutingNodeHTTPPort     = 80
	RoutingNodeHTTPSPort    = 443
)

// routingListenAddress is where the two ports are published.
var routingListenAddress = netip.MustParseAddr("127.0.0.1")

// RoutingListenAddress is where the two ports are published: this machine only.
func RoutingListenAddress() netip.Addr { return routingListenAddress }

// The fields of a routing, as RoutingError and Warning name them.
const (
	routingField      = "routing"
	routingHTTPField  = "routing.http_port"
	routingHTTPSField = "routing.https_port"
)

// DefaultRouting is the routing of a mode with its default ports.
func DefaultRouting(m RoutingMode) Routing {
	if m == RoutingNone {
		return Routing{}
	}
	return Routing{Mode: m, HTTPPort: DefaultRoutingHTTPPort, HTTPSPort: DefaultRoutingHTTPSPort}
}

// RoutingPorts is the one source of the two mappings, HTTP first; nil for RoutingNone.
func RoutingPorts(r Routing) []PortMapping {
	if r.Mode == RoutingNone {
		return nil
	}
	mapping := func(host, node uint16) PortMapping {
		return PortMapping{HostPort: host, NodePort: node, ListenAddress: routingListenAddress, Protocol: "TCP"}
	}
	return []PortMapping{mapping(r.HTTPPort, RoutingNodeHTTPPort), mapping(r.HTTPSPort, RoutingNodeHTTPSPort)}
}

// ErrInvalidRouting is matched by every *RoutingError.
var ErrInvalidRouting = errors.New("invalid cluster routing")

// RoutingError says which field of a routing was refused ("routing", "routing.http_port" or
// "routing.https_port") and why. Reason is one of the fixed sentences below; neither carries
// the refused value.
type RoutingError struct{ Field, Reason string }

func (e *RoutingError) Error() string { return e.Field + ": " + e.Reason }

// Is matches ErrInvalidRouting.
func (e *RoutingError) Is(target error) bool { return target == ErrInvalidRouting }

// Reasons of a refused routing that name no mode (UI text, US English, fixed, Rule 140).
const (
	ReasonRoutingPort          = "Port must be a number from 1 to 65535"
	ReasonRoutingSamePorts     = "The HTTP and HTTPS ports must differ"
	ReasonRoutingPortInProfile = "The profile already publishes this host port"
)

// RoutingNodePortsReason refuses a profile that takes a node port the mode needs.
func RoutingNodePortsReason(m RoutingMode) string {
	return "The profile already publishes node port 80 or 443, which " + m.Label() + " needs"
}

// RoutingControlPlanesReason refuses a profile with several control planes.
func RoutingControlPlanesReason(m RoutingMode) string {
	return m.Label() + " needs a profile with a single control plane"
}

// RoutingNotOfferedReason refuses a mode the backend does not declare. A mode that does not
// exist has no label to say.
func RoutingNotOfferedReason(m RoutingMode) string {
	subject := "This routing"
	if slices.Contains(RoutingModes(), m) {
		subject = m.Label()
	}
	return subject + " is not offered for this cluster tool"
}

// RoutingImageNotMirroredWarning says no registry of the profile serves the image.
func RoutingImageNotMirroredWarning(m RoutingMode) string {
	return "The " + m.Label() + " image comes from docker.io, which no registry of the profile serves"
}

// routingImageRegistry is the registry the images of a routing are pulled from.
const routingImageRegistry = "docker.io"

// firstUnprivilegedPort is the lowest port an engine without root publishes by default.
const firstUnprivilegedPort = 1024

// RoutingPrivilegedPortWarning is the sentence of a port below 1024 on a rootless engine.
func RoutingPrivilegedPortWarning(port uint16) string {
	return fmt.Sprintf("Port %d is below 1024: an engine running without root may not be allowed to publish it", port)
}

// ValidateRouting returns every fault of r for p, the mode first, then the ports in document
// order; nil for RoutingNone.
func ValidateRouting(r Routing, p Profile, caps Capabilities) []RoutingError {
	if r.Mode == RoutingNone {
		return nil
	}
	return routingFaults(r, p, RoutingRefusal(r.Mode, p, caps))
}

// RoutingRefusal is why the mode cannot be chosen for p ("" when it can).
func RoutingRefusal(m RoutingMode, p Profile, caps Capabilities) string {
	if m == RoutingNone {
		return ""
	}
	if _, offered := caps.RoutingSpecFor(m); !offered {
		return RoutingNotOfferedReason(m)
	}
	return routingProfileRefusal(m, p)
}

// routingProfileRefusal is the part of RoutingRefusal that needs the profile only.
func routingProfileRefusal(m RoutingMode, p Profile) string {
	if controlPlanes, _ := p.Topology(); controlPlanes > 1 {
		return RoutingControlPlanesReason(m)
	}
	taken := func(pm PortMapping) bool {
		return isTCP(pm) && (pm.NodePort == RoutingNodeHTTPPort || pm.NodePort == RoutingNodeHTTPSPort)
	}
	if slices.ContainsFunc(p.Ports, taken) {
		return RoutingNodePortsReason(m)
	}
	return ""
}

// routingFaults puts the refusal of the mode, when there is one, before the faults of the ports.
// A host port of the profile conflicts whatever its listen address.
func routingFaults(r Routing, p Profile, refusal string) []RoutingError {
	var out []RoutingError
	refuse := func(field, reason string) { out = append(out, RoutingError{Field: field, Reason: reason}) }
	if refusal != "" {
		refuse(routingField, refusal)
	}
	published := func(port uint16) bool {
		return slices.ContainsFunc(p.Ports, func(m PortMapping) bool { return isTCP(m) && m.HostPort == port })
	}
	check := func(field string, port uint16) {
		switch {
		case port == 0:
			refuse(field, ReasonRoutingPort)
		case published(port):
			refuse(field, ReasonRoutingPortInProfile)
		}
	}
	check(routingHTTPField, r.HTTPPort)
	if r.HTTPSPort != 0 && r.HTTPSPort == r.HTTPPort {
		refuse(routingHTTPSField, ReasonRoutingSamePorts)
		return out
	}
	check(routingHTTPSField, r.HTTPSPort)
	return out
}

// isTCP reads the protocol of a mapping as the backends do: none written is TCP.
func isTCP(m PortMapping) bool { return m.Protocol == "" || strings.EqualFold(m.Protocol, "TCP") }

// validateRouting is what Request.Validate checks: the first fault that needs no capabilities.
// Whether the mode is offered is the backend's to check.
func validateRouting(r Routing, p Profile) error {
	switch r.Mode {
	case RoutingNone:
		return nil
	case RoutingGatewayAPI, RoutingIngress:
	default:
		return &RoutingError{Field: routingField, Reason: RoutingNotOfferedReason(r.Mode)}
	}
	if faults := routingFaults(r, p, routingProfileRefusal(r.Mode, p)); len(faults) > 0 {
		return &faults[0]
	}
	return nil
}

// RoutingChecks is what Routing.Warnings needs from the host. The zero value checks nothing of
// the machine.
type RoutingChecks struct {
	// PortHolder says who already holds a host port, as Checks.PortHolder; nil checks no port.
	PortHolder func(PortMapping) (PortHolder, bool)
	// Rootless is HostFacts.Rootless: only a known yes warns of a low port.
	Rootless Known
}

// Warnings lists what a creation with this routing should say without refusing it: for each port
// who holds it and whether it is too low, then the registry of the image when the profile lists
// registries and none serves it.
func (r Routing) Warnings(p Profile, c RoutingChecks) []Warning {
	if r.Mode == RoutingNone {
		return nil
	}
	var out []Warning
	fields := []string{routingHTTPField, routingHTTPSField}
	for i, m := range RoutingPorts(r) {
		if c.PortHolder != nil {
			if holder, ok := c.PortHolder(m); ok {
				if text := holderWarning(m.HostPort, holder); text != "" {
					out = append(out, Warning{Field: fields[i], Text: text})
				}
			}
		}
		if c.Rootless == KnownYes && m.HostPort > 0 && m.HostPort < firstUnprivilegedPort {
			out = append(out, Warning{Field: fields[i], Text: RoutingPrivilegedPortWarning(m.HostPort)})
		}
	}
	served := func(reg Registry) bool { return reg.Host == routingImageRegistry }
	if len(p.Registries) > 0 && !slices.ContainsFunc(p.Registries, served) {
		out = append(out, Warning{Field: routingField, Text: RoutingImageNotMirroredWarning(r.Mode)})
	}
	return out
}

// RoutingSpec is one routing a backend offers: what the form says will be installed.
type RoutingSpec struct {
	Mode       RoutingMode
	API        string
	Controller string
	Images     []string // pinned by digest, pulled inside the node
	AddedTime  string
}

// RoutingSpecFor is the declaration of a mode.
func (c Capabilities) RoutingSpecFor(m RoutingMode) (RoutingSpec, bool) {
	i := slices.IndexFunc(c.Routings, func(s RoutingSpec) bool { return s.Mode == m })
	if i < 0 {
		return RoutingSpec{}, false
	}
	return c.Routings[i], true
}

// RoutingFailure is why an install failed.
type RoutingFailure int

const (
	RoutingFailureUnknown RoutingFailure = iota
	RoutingFailureEngine
	RoutingFailureImagePull
	RoutingFailureNotReady
	RoutingFailureNoAnswer
)

// routingFailureWords ends the sentence, one per failure that leaves it not installed.
var routingFailureWords = map[RoutingFailure]string{
	RoutingFailureUnknown:   "check logs",
	RoutingFailureEngine:    "the container engine could not be reached",
	RoutingFailureImagePull: "its image could not be pulled",
	RoutingFailureNotReady:  "it did not become ready in time",
}

// NewRoutingError is the error of a creation whose routing was not installed: the cluster is
// left in place. cause and err are NewError's.
func NewRoutingError(name Name, m RoutingMode, why RoutingFailure, cause string, err error) *Error {
	e := NewError(ClassRoutingFailed, OpCreate, name, cause, err)
	e.ClusterLeft = true
	e.routingMode, e.routing = m, why
	return e
}

// RoutingFailedMessage is the UserMessage of a failure. Every sentence says the cluster is there.
func RoutingFailedMessage(m RoutingMode, why RoutingFailure) string {
	// Everything was installed and the controller accepted it, only the port stayed silent.
	if why == RoutingFailureNoAnswer {
		return "The cluster is ready and " + m.Label() + " is installed, but the HTTP port did not answer"
	}
	words, known := routingFailureWords[why]
	if !known {
		words = routingFailureWords[RoutingFailureUnknown]
	}
	return "The cluster is ready, but " + m.Label() + " was not installed: " + words
}

// ParseRoutingFailedMessage reads the mode and the failure back from one of those sentences.
func ParseRoutingFailedMessage(text string) (RoutingMode, RoutingFailure, bool) {
	for _, m := range RoutingModes() {
		for why := RoutingFailureUnknown; why <= RoutingFailureNoAnswer; why++ {
			if text == RoutingFailedMessage(m, why) {
				return m, why, true
			}
		}
	}
	return RoutingNone, RoutingFailureUnknown, false
}

// RoutingOf reads the mode and the failure from the chain.
func RoutingOf(err error) (RoutingMode, RoutingFailure, bool) {
	var classified *Error
	if !errors.As(err, &classified) || classified.Class != ClassRoutingFailed {
		return RoutingNone, RoutingFailureUnknown, false
	}
	return classified.routingMode, classified.routing, true
}
