package cluster_test

import (
	"net/netip"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63b (DEVDESK-881), step 1: the Warn of a proxy on this machine's loopback.
//
// The cluster tool gives the node a proxy as it finds it, and the node is a container with a network
// namespace of its own: a proxy at 127.0.0.1 is the node's own loopback, not the machine's. The creation
// succeeds (the node image carries the images of the control plane) and the pulls made INSIDE the cluster
// afterwards may fail, so the form says it before the action. The rule never reads NO_PROXY: the tool
// completes it for the node itself (measured), so a check of the user's value would warn falsely.
//
// Expected production API (internal/cluster/profile.go):
//
//	type LoopbackProxy struct{ Variable, Display string } // zero value: no such proxy
//	type Checks struct { ...; ProxyLoopback LoopbackProxy } // a fact of the host, set by the caller
//	func ProxyLoopbackWarning(variable, display string) string
//
// Profile.Warnings adds Warning{Field: "", Text: ProxyLoopbackWarning(...)} right after the Warn of the
// credentials (profile warnings first, then the credentials, then the loopback). Capabilities.ProfileChecks
// keeps its signature and never sets the field.

const wantLoopbackWarning = "HTTPS_PROXY points at this machine (http://127.0.0.1:3128), which the cluster nodes cannot reach — images pulled inside the cluster may fail"

var loopbackFact = cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: "http://127.0.0.1:3128"}

func TestTheLoopbackProxyWarningIsTheAgreedSentence(t *testing.T) {
	if got := cluster.ProxyLoopbackWarning("HTTPS_PROXY", "http://127.0.0.1:3128"); got != wantLoopbackWarning {
		t.Errorf("ProxyLoopbackWarning = %q, want %q", got, wantLoopbackWarning)
	}
	// The variable and the address are the ones given, not constants.
	want := "http_proxy points at this machine (http://localhost:8080), which the cluster nodes cannot reach — images pulled inside the cluster may fail"
	if got := cluster.ProxyLoopbackWarning("http_proxy", "http://localhost:8080"); got != want {
		t.Errorf("ProxyLoopbackWarning = %q, want %q", got, want)
	}
}

func TestTheLoopbackProxyWarningNamesNoTool(t *testing.T) {
	for _, tc := range [][2]string{
		{"HTTPS_PROXY", "http://127.0.0.1:3128"}, {"http_proxy", "http://localhost:8080"}, {"HTTP_PROXY", "socks5://[::1]:1080"},
	} {
		text := cluster.ProxyLoopbackWarning(tc[0], tc[1])
		if toolWord.MatchString(text) {
			t.Errorf("%q names the tool (guard G10)", text)
		}
		// It says nothing of NO_PROXY: the rule never reads it.
		if strings.Contains(strings.ToUpper(text), "NO_PROXY") {
			t.Errorf("%q cites NO_PROXY", text)
		}
	}
}

func TestTheLoopbackProxyWarningDropsUnprintable(t *testing.T) {
	const want = "HTTPS_PROXY points at this machine (http://127.0.0.1:3128), which the cluster nodes cannot reach — images pulled inside the cluster may fail"
	for _, tc := range []struct {
		name, variable, display string
	}{
		{"an escape in the variable", "HTTPS_\x1bPROXY", "http://127.0.0.1:3128"},
		{"a newline in the address", "HTTPS_PROXY", "http://127.0.0.1:\n3128"},
		{"a bidi override in the address", "HTTPS_PROXY", "http://127.0.0.1:3128\u202e"},
		{"a carriage return and a NUL", "HTTPS_PROXY\r", "http://127.0.0.1\x00:3128"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cluster.ProxyLoopbackWarning(tc.variable, tc.display); got != want {
				t.Errorf("ProxyLoopbackWarning = %q, want %q", got, want)
			}
			// The same through Warnings: what reaches a line of the form is printable too.
			got := cluster.Profile{}.Warnings(cluster.Checks{ProxyLoopback: cluster.LoopbackProxy{Variable: tc.variable, Display: tc.display}})
			if len(got) != 1 || got[0].Text != want {
				t.Fatalf("Warnings = %+v, want one Warning with the clean sentence", got)
			}
			for _, r := range got[0].Text {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					t.Errorf("the Warning holds U+%04X", r)
				}
			}
		})
	}
}

func TestWarningsSayTheLoopbackProxyAfterTheCredentials(t *testing.T) {
	p := cluster.Profile{
		Nodes:  []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "ghcr.io/x/node:1"}},
		Ports:  []cluster.PortMapping{{HostPort: 80, NodePort: 80, ListenAddress: netip.MustParseAddr("0.0.0.0")}},
		Mounts: []cluster.Mount{{HostPath: "/etc", NodePath: "/etc"}},
	}
	checks := cluster.Checks{
		DefaultImage:   "docker.io/acme/node",
		SensitiveMount: func(string) (string, bool) { return "Mounts the machine's configuration", true },
	}
	without := p.Warnings(checks)
	if len(without) < 3 {
		t.Fatalf("the control profile has %d warnings, want the image, the port and the mount: %+v", len(without), without)
	}

	t.Run("credentials then loopback, after every warning of the profile", func(t *testing.T) {
		checks := checks
		checks.ProxyCredentials = true
		checks.ProxyLoopback = loopbackFact
		got := p.Warnings(checks)
		if len(got) != len(without)+2 {
			t.Fatalf("%d warnings with both facts, want %d: %+v", len(got), len(without)+2, got)
		}
		for i := range without {
			if got[i] != without[i] {
				t.Errorf("warning %d of the profile changed or moved: %+v then %+v", i, without[i], got[i])
			}
		}
		creds, loop := got[len(got)-2], got[len(got)-1]
		if creds.Field != "" || creds.Text != cluster.WarnProxyCredentials {
			t.Errorf("second to last = %+v, want the credentials warning with no field", creds)
		}
		if loop.Field != "" || loop.Text != wantLoopbackWarning {
			t.Errorf("last = %+v, want the loopback warning with no field", loop)
		}
	})
	t.Run("loopback alone comes last", func(t *testing.T) {
		checks := checks
		checks.ProxyLoopback = loopbackFact
		got := p.Warnings(checks)
		if len(got) != len(without)+1 {
			t.Fatalf("%d warnings, want %d: %+v", len(got), len(without)+1, got)
		}
		for i := range without {
			if got[i] != without[i] {
				t.Errorf("warning %d of the profile changed or moved: %+v then %+v", i, without[i], got[i])
			}
		}
		if last := got[len(got)-1]; last.Field != "" || last.Text != wantLoopbackWarning {
			t.Errorf("last = %+v, want the loopback warning with no field", last)
		}
	})
	t.Run("on its own", func(t *testing.T) {
		got := cluster.Profile{}.Warnings(cluster.Checks{ProxyLoopback: loopbackFact})
		if len(got) != 1 || got[0].Field != "" || got[0].Text != wantLoopbackWarning {
			t.Errorf("Warnings = %+v, want one Warning with no field and the loopback sentence", got)
		}
	})
	t.Run("the credentials warning does not move", func(t *testing.T) {
		got := cluster.Profile{}.Warnings(cluster.Checks{ProxyCredentials: true, ProxyLoopback: loopbackFact})
		if len(got) != 2 || got[0].Text != cluster.WarnProxyCredentials || got[1].Text != wantLoopbackWarning {
			t.Errorf("Warnings = %+v, want the credentials sentence then the loopback one", got)
		}
	})
}

// Criterion 2, the side of the rule: a half-filled fact is no fact.
func TestNoLoopbackProxyNoWarning(t *testing.T) {
	for name, fact := range map[string]cluster.LoopbackProxy{
		"the zero value":   {},
		"a variable alone": {Variable: "HTTPS_PROXY"},
		"an address alone": {Display: "http://127.0.0.1:3128"},
	} {
		t.Run(name, func(t *testing.T) {
			got := cluster.Profile{}.Warnings(cluster.Checks{ProxyLoopback: fact})
			if len(got) != 0 {
				t.Errorf("Warnings = %+v, want none", got)
			}
			// Nor beside the other facts: the credentials warning stays alone.
			got = cluster.Profile{}.Warnings(cluster.Checks{ProxyCredentials: true, ProxyLoopback: fact})
			if len(got) != 1 || got[0].Text != cluster.WarnProxyCredentials {
				t.Errorf("Warnings = %+v, want only the credentials warning", got)
			}
		})
	}
	// Not set: the sentence is nowhere, whatever else the profile says.
	p := cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "ghcr.io/x/node:1"}}}
	for _, w := range p.Warnings(cluster.Checks{DefaultImage: "docker.io/acme/node", ProxyCredentials: true}) {
		if strings.Contains(w.Text, "points at this machine") {
			t.Errorf("the loopback warning is there without the fact: %+v", w)
		}
	}
}

// Like the credentials fact, the loopback one is the caller's: the capabilities of a backend know nothing
// of the proxy of the host.
func TestProfileChecksNeverSetsTheLoopbackProxyFact(t *testing.T) {
	caps := cluster.Capabilities{DefaultImage: "docker.io/acme/node", DefaultImagePinned: true}
	for name, sensitive := range map[string]func(string) (string, bool){
		"no reader of mounts": nil,
		"a reader":            func(string) (string, bool) { return "x", true },
	} {
		got := caps.ProfileChecks(sensitive)
		if got.ProxyLoopback != (cluster.LoopbackProxy{}) {
			t.Errorf("%s: ProfileChecks set ProxyLoopback to %+v", name, got.ProxyLoopback)
		}
		if got.ProxyCredentials {
			t.Errorf("%s: ProfileChecks set ProxyCredentials", name)
		}
	}
}

// The form puts the warnings that have no field first (the facts of the host) and the rest after them: it
// relies on no warning of the profile having an empty field. This fixes that, on a profile that triggers
// every warning of the profile there is.
func TestEveryProfileWarningNamesItsField(t *testing.T) {
	p := cluster.Profile{
		Nodes: []cluster.NodeSpec{
			{Role: cluster.RoleControlPlane},                                 // no image while the tool pins none
			{Role: cluster.RoleWorker, Image: "docker.io/other/node:latest"}, // not pinned, another repository
			{Role: cluster.RoleWorker, Image: "ghcr.io/x/node:1"},            // not pinned, another registry
		},
		Ports: []cluster.PortMapping{
			{HostPort: 80, NodePort: 80, ListenAddress: netip.MustParseAddr("0.0.0.0")},
			{HostPort: 81, NodePort: 81, ListenAddress: netip.MustParseAddr("::")},
		},
		Mounts: []cluster.Mount{{HostPath: "/etc", NodePath: "/etc"}, {HostPath: "/home", NodePath: "/h"}},
	}
	checks := cluster.Checks{
		DefaultImage:   "docker.io/acme/node",
		SensitiveMount: func(string) (string, bool) { return "Mounts the machine's configuration", true },
	}
	got := p.Warnings(checks)
	if len(got) < 8 {
		t.Fatalf("setup: %d warnings, want the image of each node, the registry, the repository, the two ports and the two mounts: %+v", len(got), got)
	}
	for _, w := range got {
		if w.Field == "" {
			t.Errorf("a warning about the profile has no field: %+v", w)
		}
	}
	// And the facts of the host are exactly the ones with no field.
	checks.ProxyCredentials = true
	checks.ProxyLoopback = loopbackFact
	var empty []string
	for _, w := range p.Warnings(checks) {
		if w.Field == "" {
			empty = append(empty, w.Text)
		}
	}
	if len(empty) != 2 || empty[0] != cluster.WarnProxyCredentials || empty[1] != wantLoopbackWarning {
		t.Errorf("the warnings with no field are %q, want the credentials sentence then the loopback one", empty)
	}
}
