package docker

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// OC-26 (DEVDESK-824), step 1: HostBindings reads the host side of a -p spec, the
// way the engine reads it after LoopbackPort, so a refusal of the engine can be
// matched with the port the launch asked for. ok is false for a spec it cannot
// read (the engine decides); a spec with nothing to match (no host port, sctp, a
// range wider than maxCheckedRange) is nil, true.

func tcp(addr string, port uint16) HostBinding {
	return HostBinding{Addr: netip.MustParseAddr(addr), Port: port, Protocol: "tcp"}
}

func udp(addr string, port uint16) HostBinding {
	return HostBinding{Addr: netip.MustParseAddr(addr), Port: port, Protocol: "udp"}
}

func TestHostBindingsReadsTheHostSideOfASpec(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		want   []HostBinding
		wantOK bool
	}{
		{"a bare host port gets the loopback", "8080:80", []HostBinding{tcp("127.0.0.1", 8080)}, true},
		{"the loopback already applied", "127.0.0.1:8080:80", []HostBinding{tcp("127.0.0.1", 8080)}, true},
		{"an explicit all-interfaces address and udp", "0.0.0.0:8080:80/udp", []HostBinding{udp("0.0.0.0", 8080)}, true},
		{"an explicit tcp suffix", "8080:80/tcp", []HostBinding{tcp("127.0.0.1", 8080)}, true},
		{"an IPv6 loopback in brackets", "[::1]:8080:80", []HostBinding{tcp("::1", 8080)}, true},
		{"the IPv6 unspecified address", "[::]:8080:80", []HostBinding{tcp("::", 8080)}, true},
		{"an IPv6 address and udp", "[::1]:8080:80/udp", []HostBinding{udp("::1", 8080)}, true},
		{"a range of three ports", "8080-8082:80-82", []HostBinding{
			tcp("127.0.0.1", 8080), tcp("127.0.0.1", 8081), tcp("127.0.0.1", 8082),
		}, true},
		{"a range with an address", "0.0.0.0:9000-9001:90-91/udp", []HostBinding{udp("0.0.0.0", 9000), udp("0.0.0.0", 9001)}, true},
		{"leading zeros are the same port", "0080:80", []HostBinding{tcp("127.0.0.1", 80)}, true},
		{"the highest port", "65535:80", []HostBinding{tcp("127.0.0.1", 65535)}, true},

		{"no host port: the engine picks", "80", nil, true},
		{"no host port after an address", "127.0.0.1::80", nil, true},
		{"no host port after an IPv6 address", "[::1]::80", nil, true},
		{"sctp is not matched", "8080:80/sctp", nil, true},
		{"a range wider than the cap", "8000-9000:80", nil, true},

		{"a host that is not a number", "abc:80", nil, false},
		{"a port above 65535", "70000:80", nil, false},
		{"a host name instead of an address", "host.lan:8080:80", nil, false},
		{"an IPv6 bracket never closed", "[::1:8080:80", nil, false},
		{"a range that runs backwards", "8082-8080:80", nil, false},
		{"a control character in the port", "80\x1b:80", nil, false},
		{"an ANSI sequence in the address", "\x1b[31m127.0.0.1:8080:80", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := HostBindings(tt.spec)
			if ok != tt.wantOK {
				t.Errorf("HostBindings(%q) ok = %v, want %v", tt.spec, ok, tt.wantOK)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("HostBindings(%q) = %v, want %v", tt.spec, got, tt.want)
			}
		})
	}
}

// The reader applies LoopbackPort itself, and applying it first changes nothing
// (LoopbackPort is idempotent), so the launcher can pass what it put in argv.
func TestHostBindingsAgreesWithTheArgvOfTheLaunch(t *testing.T) {
	for _, spec := range []string{"8080:80", "0.0.0.0:8080:80", "[::1]:8080:80/udp", "8080-8082:80-82", "80", "8080:80/sctp"} {
		raw, rawOK := HostBindings(spec)
		looped, loopedOK := HostBindings(LoopbackPort(spec))
		if rawOK != loopedOK || !slices.Equal(raw, looped) {
			t.Errorf("HostBindings(%q) = %v, %v but after LoopbackPort = %v, %v", spec, raw, rawOK, looped, loopedOK)
		}
	}
}

// The cap is maxCheckedRange ports, inclusive: one more is nothing to check.
func TestHostBindingsExpandsARangeUpToTheCapOnly(t *testing.T) {
	span := func(n int) string {
		return fmt.Sprintf("8000-%d:80-%d", 8000+n-1, 80+n-1)
	}

	atCap, ok := HostBindings(span(maxCheckedRange))
	if !ok || len(atCap) != maxCheckedRange {
		t.Errorf("a range of %d ports gave %d bindings, ok %v, want all of them", maxCheckedRange, len(atCap), ok)
	}
	if len(atCap) > 0 && (atCap[0].Port != 8000 || atCap[len(atCap)-1].Port != uint16(8000+maxCheckedRange-1)) {
		t.Errorf("the range runs from %d to %d, want 8000 to %d", atCap[0].Port, atCap[len(atCap)-1].Port, 8000+maxCheckedRange-1)
	}

	over, ok := HostBindings(span(maxCheckedRange + 1))
	if !ok || over != nil {
		t.Errorf("a range of %d ports gave %v, ok %v, want nil, true (not checked)", maxCheckedRange+1, over, ok)
	}
}

// The cap is the plan's H4: it is not loosened by a test edit.
func TestMaxCheckedRangeIsTheDeclaredCap(t *testing.T) {
	if maxCheckedRange != 256 {
		t.Errorf("maxCheckedRange = %d, want 256 (H4 of the OC-26 plan)", maxCheckedRange)
	}
}

// Nothing a spec says reaches the result but the numbers and the protocol.
func TestHostBindingsHoldNoTextOfTheSpec(t *testing.T) {
	got, _ := HostBindings("0.0.0.0:8080:80/udp")
	for _, b := range got {
		if b.Protocol != "tcp" && b.Protocol != "udp" {
			t.Errorf("protocol = %q, want tcp or udp", b.Protocol)
		}
		if strings.Contains(fmt.Sprintf("%+v", b), "80/udp") {
			t.Errorf("binding %+v holds the text of the spec", b)
		}
	}
}
