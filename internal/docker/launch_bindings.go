package docker

import (
	"net/netip"
	"strconv"
	"strings"
)

// HostBinding is one host port a -p spec publishes, after LoopbackPort.
type HostBinding struct {
	Addr     netip.Addr
	Port     uint16
	Protocol string // "tcp" or "udp"
}

// maxCheckedRange is the widest host port range HostBindings expands (H4): a
// wider one is left to the engine, nothing is matched against it.
const maxCheckedRange = 256

// HostBindings parses spec as the engine reads -p, after LoopbackPort (applying it
// twice changes nothing, so the launcher may pass what it put in argv). ok is false
// for a spec it cannot read: the engine decides. A spec with no host port, an sctp
// spec or a range wider than maxCheckedRange returns nil, true: nothing to match.
// Only numbers and the protocol leave it, never a word of the spec.
func HostBindings(spec string) (bindings []HostBinding, ok bool) {
	looped := LoopbackPort(spec)
	addrText, hasAddr := portAddress(looped)
	if !hasAddr {
		return nil, false
	}
	addr, valid := parseBindingAddr(addrText)
	if !valid {
		return nil, false
	}
	rest := strings.TrimPrefix(looped, addrText)
	rest, found := strings.CutPrefix(rest, ":")
	if !found || strings.Count(rest, ":") != 1 {
		return nil, false
	}
	hostPart, containerPart, _ := strings.Cut(rest, ":")
	containerPart, protocol, _ := strings.Cut(containerPart, "/")
	switch strings.ToLower(protocol) {
	case "", "tcp":
		protocol = "tcp"
	case "udp":
		protocol = "udp"
	case "sctp":
		protocol = "sctp"
	default:
		return nil, false
	}
	if _, _, valid := parsePortRange(containerPart); !valid {
		return nil, false
	}
	if hostPart == "" {
		return nil, true // the engine picks the host port
	}
	first, last, valid := parsePortRange(hostPart)
	if !valid {
		return nil, false
	}
	if protocol == "sctp" || first == 0 || int(last)-int(first)+1 > maxCheckedRange {
		return nil, true
	}
	for p := int(first); p <= int(last); p++ {
		bindings = append(bindings, HostBinding{Addr: addr, Port: uint16(p), Protocol: protocol})
	}
	return bindings, true
}

// parseBindingAddr reads the address field of a -p spec: an IPv4 address, or an
// IPv6 one in brackets.
func parseBindingAddr(text string) (netip.Addr, bool) {
	if inner, bracketed := strings.CutPrefix(text, "["); bracketed {
		inner, closed := strings.CutSuffix(inner, "]")
		if !closed {
			return netip.Addr{}, false
		}
		text = inner
	}
	addr, err := netip.ParseAddr(text)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr, true
}

// parsePortRange reads "80" or "8080-8082" as an ascending range of ports.
func parsePortRange(text string) (first, last uint16, ok bool) {
	lo, hi, isRange := strings.Cut(text, "-")
	a, err := strconv.ParseUint(lo, 10, 16)
	if err != nil {
		return 0, 0, false
	}
	if !isRange {
		return uint16(a), uint16(a), true
	}
	b, err := strconv.ParseUint(hi, 10, 16)
	if err != nil || b < a {
		return 0, 0, false
	}
	return uint16(a), uint16(b), true
}
