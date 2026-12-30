package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// DEVDESK-1081: the refusals of Create and the warnings of a routed creation.

func confirmShortcut(t *testing.T, m Model) shortcut.Shortcut {
	t.Helper()
	i := slices.IndexFunc(m.GetShortcuts(), func(s shortcut.Shortcut) bool { return s.Key == "enter" })
	if i < 0 {
		t.Fatalf("no enter shortcut: %+v", m.GetShortcuts())
	}
	return m.GetShortcuts()[i]
}

// wantRefused checks that Create is greyed with reason, that nothing is marked before enter and that enter
// underlines the field and says the reason at Error, creating nothing (Rule 140).
func wantRefused(t *testing.T, m Model, label, reason string) Model {
	t.Helper()
	m = focusOn(t, m, "Name")
	m, _ = press(t, m, "down")
	if !confirmShortcut(t, m).Disabled {
		t.Errorf("Confirm is lit on a refused Create")
	}
	if got := m.footerStatus().Text; got != reason {
		t.Errorf("footer on the button = %q, want %q", got, reason)
	}
	if strings.Contains(m.Render(), curlyUnderline) {
		t.Error("a field is underlined before any Create (Rule 140)")
	}
	m, _, started := submitted(t, m)
	if started || m.form == nil {
		t.Fatal("a refused Create started something or closed the form")
	}
	if st := m.footerStatus(); !strings.HasPrefix(st.Text, reason) || st.Level != components.LevelError {
		t.Errorf("footer after enter = %+v, want %q at Error", st, reason)
	}
	if !strings.Contains(rawLine(t, m, label), curlyUnderline) {
		t.Errorf("the %s field is not underlined", label)
	}
	return m
}

func TestAnInvalidRoutingPortGreysCreate(t *testing.T) {
	published := pinnedProfile("ports")
	published.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 30000}}

	for _, tc := range []struct {
		name, label, value, reason string
	}{
		{"same ports", "HTTPS port", "8081", cluster.ReasonRoutingSamePorts},
		{"zero", "HTTP port", "0", "HTTP port: " + cluster.ReasonRoutingPort},
		{"too high", "HTTP port", "99999", "HTTP port: " + cluster.ReasonRoutingPort},
		{"not a number", "HTTP port", "abc", "HTTP port: " + cluster.ReasonRoutingPort},
		{"empty", "HTTPS port", "", "HTTPS port: " + cluster.ReasonRoutingPort},
		{"published by the profile", "HTTP port", "9000", "HTTP port: " + cluster.ReasonRoutingPortInProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := routingForm(t, configWith(published))
			m = focusOn(t, m, "Profile")
			m, _ = press(t, m, "right")
			m = setPort(t, withGateway(t, m), tc.label, tc.value)
			m = wantRefused(t, m, tc.label, tc.reason)

			m = setPort(t, m, tc.label, "18000")
			if strings.Contains(m.Render(), curlyUnderline) || m.footerStatus().Text != "" {
				t.Errorf("after the correction: underline %v, footer %q", strings.Contains(m.Render(), curlyUnderline), m.footerStatus().Text)
			}
			m, _ = press(t, focusOn(t, m, "Name"), "down")
			if confirmShortcut(t, m).Disabled {
				t.Error("Confirm stays greyed after the correction")
			}
		})
	}
}

func TestEveryInvalidRoutingFieldIsUnderlined(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = setPort(t, withGateway(t, m), "HTTP port", "0")
	m = setPort(t, m, "HTTPS port", "0")
	m = wantRefused(t, m, "HTTP port", "HTTP port: "+cluster.ReasonRoutingPort)
	if !strings.Contains(rawLine(t, m, "HTTPS port"), curlyUnderline) {
		t.Error("the second invalid field is not underlined")
	}
}

// heldSentence is what Routing.Warnings says of a port the machine holds.
func heldSentence(t *testing.T) []cluster.Warning {
	t.Helper()
	ws := cluster.DefaultRouting(cluster.RoutingGatewayAPI).Warnings(cluster.Profile{}, cluster.RoutingChecks{
		PortHolder: func(p cluster.PortMapping) (cluster.PortHolder, bool) {
			return cluster.PortHolder{Kind: cluster.HolderMachine}, p.HostPort == 8081
		},
	})
	if len(ws) != 1 {
		t.Fatalf("setup: %v", ws)
	}
	return ws
}

func TestAHeldRoutingPortWarnsLikeAProfilePort(t *testing.T) {
	calls := useTable(t, listener("tcp", "127.0.0.1", 8081))
	m, _ := routingModel(t, config.Default(), cluster.HostFacts{})
	m, cmd := formOpened(t, m)
	if n := calls.Load(); n != 0 {
		t.Fatalf("%d socket table reads in Update, want 0 (Rule 110)", n)
	}
	m = feed(t, m, checksOf(t, cmd))
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d socket table reads in the Cmd, want 1 although no profile publishes a port", n)
	}
	want := heldSentence(t)[0].Text
	if strings.Contains(flat(m), want) {
		t.Error("None warns of a port it does not publish")
	}

	m = withGateway(t, m)
	if !strings.Contains(flat(m), want) || !strings.Contains(flat(m), "Warnings (1)") {
		t.Errorf("want one warning %q:\n%s", want, bodyText(m))
	}
	m, _ = press(t, focusOn(t, m, "Name"), "down")
	if got := m.footerStatus().Text; got != "Create anyway — 1 warning above" {
		t.Errorf("footer = %q", got)
	}

	m = setPort(t, m, "HTTP port", "9000")
	if strings.Contains(flat(m), "Warnings (") {
		t.Errorf("the warning stays after the port changed:\n%s", bodyText(m))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d socket table reads after using the form, want 1", n)
	}
}

// The default HTTP port of a routing is not DevDesk's default proxy port: the proxy warning is shown
// only for a port that is the configured one.
func TestOnlyTheProxyPortWarnsOfDevDeskProxy(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = withGateway(t, m)
	if strings.Contains(flat(m), "DevDesk's proxy port") {
		t.Errorf("the default ports warn of the proxy:\n%s", bodyText(m))
	}
	m = setPort(t, m, "HTTP port", "8080")
	if !strings.Contains(flat(m), "Port 8080 is DevDesk's proxy port") {
		t.Errorf("want the proxy port warning:\n%s", bodyText(m))
	}
}

func TestAPortAClusterHoldsWarnsUnderGatewayAPI(t *testing.T) {
	m, _ := routingForm(t, config.Default(), holding("other", 8443))
	m = withGateway(t, m)
	if !strings.Contains(flat(m), "Warnings (1)") || !strings.Contains(flat(m), "other") {
		t.Errorf("want a warning that names the cluster:\n%s", bodyText(m))
	}
}

func TestALowRoutingPortWarnsOnAKnownRootlessEngineOnly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rootless cluster.Known
		warns    bool
	}{
		{"rootless", cluster.KnownYes, true},
		{"rootful", cluster.KnownNo, false},
		{"unknown", cluster.Known(0), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := routingModel(t, config.Default(), cluster.HostFacts{Engine: "docker", Rootless: tc.rootless})
			m = setPort(t, withGateway(t, openedChecked(t, m)), "HTTP port", "80")
			want := cluster.RoutingPrivilegedPortWarning(80)
			if got := strings.Contains(flat(m), want); got != tc.warns {
				t.Errorf("warning shown = %v, want %v:\n%s", got, tc.warns, bodyText(m))
			}
			m, _ = press(t, focusOn(t, m, "Name"), "down")
			if confirmShortcut(t, m).Disabled {
				t.Error("a low port refuses Create: it is a warning only")
			}
		})
	}
}

func TestARegistryListWithoutDockerHubWarnsOfTheImage(t *testing.T) {
	useRegistryDirs(t, nil)
	m, _ := routingForm(t, configWith(registryProfile("mirror", corp(corpDir))))
	m = focusOn(t, m, "Profile")
	m, _ = press(t, m, "right")
	if strings.Contains(flat(m), cluster.RoutingImageNotMirroredWarning(cluster.RoutingGatewayAPI)) {
		t.Error("None warns of an image it does not pull")
	}
	m = withGateway(t, m)
	if !strings.Contains(flat(m), cluster.RoutingImageNotMirroredWarning(cluster.RoutingGatewayAPI)) {
		t.Errorf("want %q:\n%s", cluster.RoutingImageNotMirroredWarning(cluster.RoutingGatewayAPI), bodyText(m))
	}
}
