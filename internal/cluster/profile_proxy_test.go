package cluster_test

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a (DEVDESK-970), step A6, second half (plan E24 to E28): the Warn of a proxy with
// credentials.
//
// The tool copies the proxy variables of the user into the node: they stay in the Config.Env of the
// container, and the probe (section 12) saw them in the ARGV of the engine's `run`, on both engines,
// so any user of the machine can list them for the length of the call. DevDesk hands the proxy over
// as it is (without it the node pulls nothing behind a company proxy) and warns instead:
//
//	type Checks struct { ...; ProxyCredentials bool }   // a fact of the host, set by the caller
//	const WarnProxyCredentials = "..."
//
// Profile.Warnings adds Warning{Field: "", Text: WarnProxyCredentials} LAST when it is true; the
// confirmation of OC-63a already shows Warnings, so nothing else is wired. Capabilities.ProfileChecks
// keeps its signature and never sets the field.

// OC-63a2 (UX review R13, C8): the sentence is said BEFORE the action, so it says "will be", and "the
// node" instead of an ambiguous "it". The view shows it first (R12); Profile.Warnings still adds it last.
const wantProxyWarning = "Your proxy credentials will be copied into the cluster node — anyone who can inspect the node, or list this machine's processes while it is created, can read them"

func TestTheProxyWarningSpeaksBeforeTheCreation(t *testing.T) {
	if cluster.WarnProxyCredentials != wantProxyWarning {
		t.Errorf("WarnProxyCredentials = %q, want %q", cluster.WarnProxyCredentials, wantProxyWarning)
	}
	if toolWord.MatchString(cluster.WarnProxyCredentials) {
		t.Errorf("%q names the tool", cluster.WarnProxyCredentials)
	}
	// It names no value: it is a sentence about the fact, not a copy of the proxy.
	for _, leak := range []string{"://", "@proxy", "http"} {
		if strings.Contains(cluster.WarnProxyCredentials, leak) {
			t.Errorf("WarnProxyCredentials holds %q", leak)
		}
	}
}

func TestWarningsSayTheProxyCredentialsLast(t *testing.T) {
	t.Run("on its own", func(t *testing.T) {
		got := cluster.Profile{}.Warnings(cluster.Checks{ProxyCredentials: true})
		if len(got) != 1 || got[0].Field != "" || got[0].Text != cluster.WarnProxyCredentials {
			t.Errorf("Warnings = %+v, want one Warning with no field and the proxy sentence", got)
		}
	})
	t.Run("after every warning about the profile", func(t *testing.T) {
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
		checks.ProxyCredentials = true
		with := p.Warnings(checks)
		if len(with) != len(without)+1 {
			t.Fatalf("%d warnings with the proxy fact, want %d: %+v", len(with), len(without)+1, with)
		}
		for i := range without {
			if with[i] != without[i] {
				t.Errorf("warning %d changed: %+v then %+v", i, without[i], with[i])
			}
		}
		last := with[len(with)-1]
		if last.Field != "" || last.Text != cluster.WarnProxyCredentials {
			t.Errorf("last warning = %+v, want the proxy one, with no field (a warning of the host, not of a field)", last)
		}
		for _, w := range without {
			if w.Field == "" || w.Text == cluster.WarnProxyCredentials {
				t.Errorf("a warning about the profile has no field or is the proxy one: %+v", w)
			}
		}
	})
	t.Run("not set: no warning", func(t *testing.T) {
		for _, w := range (cluster.Profile{}).Warnings(cluster.Checks{}) {
			if w.Text == cluster.WarnProxyCredentials {
				t.Errorf("the proxy warning is there without the fact: %+v", w)
			}
		}
		if got := (cluster.Profile{}).Warnings(cluster.Checks{ProxyCredentials: false}); len(got) != 0 {
			t.Errorf("Warnings = %+v, want none for the zero profile and no fact", got)
		}
	})
}

// ProfileChecks keeps its signature (the callers of OC-60b and OC-61a depend on it) and the fact
// is the caller's: the capabilities of a backend know nothing of the proxy of the host.
func TestProfileChecksNeverSetsTheProxyFact(t *testing.T) {
	caps := cluster.Capabilities{DefaultImage: "docker.io/acme/node", DefaultImagePinned: true}
	for name, sensitive := range map[string]func(string) (string, bool){
		"no reader of mounts": nil,
		"a reader":            func(string) (string, bool) { return "x", true },
	} {
		got := caps.ProfileChecks(sensitive)
		if got.ProxyCredentials {
			t.Errorf("%s: ProfileChecks set ProxyCredentials", name)
		}
		if got.DefaultImage != "docker.io/acme/node" || !got.DefaultImagePinned || (sensitive != nil) != (got.SensitiveMount != nil) {
			t.Errorf("%s: ProfileChecks = %+v, the existing fields must stay as they were", name, got)
		}
	}
}
