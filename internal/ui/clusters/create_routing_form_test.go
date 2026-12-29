package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-1081: the Routing choice, the two port fields, the summary and the help.

func TestRoutingIsNoneByDefaultAndShowsNoPort(t *testing.T) {
	m, _ := routingForm(t, config.Default())

	if got := valueOf(t, m, "Routing"); !strings.HasPrefix(got, "None") {
		t.Errorf("Routing = %q, want None by default", got)
	}
	wantNoLine(t, m, "HTTP port")
	wantNoLine(t, m, "HTTPS port")
	entries := summaryOf(t, m)
	for _, label := range []string{"Gateway API", "Ingress", "HTTP", "HTTPS"} {
		if hasEntry(entries, label) {
			t.Errorf("the summary of None holds %q", label)
		}
	}
	if got := parseSummary(t, m).imageText(); got != pinnedRef {
		t.Errorf("Images of None = %q, want the node image only", got)
	}
	if got := entryNamed(t, entries, "Time").full(" "); strings.Contains(got, "a few seconds more") {
		t.Errorf("Time of None = %q, want no added time", got)
	}
}

func TestArrowsCycleTheRoutingAndShowThePorts(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = focusOn(t, m, "Routing")

	for _, key := range []string{"right", "left"} {
		m, _ = press(t, m, key)
		if got := valueOf(t, m, "Routing"); !strings.HasPrefix(got, "Gateway API") {
			t.Fatalf("%q from None: Routing = %q, want Gateway API", key, got)
		}
		if got := valueOf(t, m, "HTTP port"); got != "8081" {
			t.Errorf("HTTP port = %q, want 8081", got)
		}
		if got := valueOf(t, m, "HTTPS port"); got != "8443" {
			t.Errorf("HTTPS port = %q, want 8443", got)
		}
		m, _ = press(t, m, key)
		if got := valueOf(t, m, "Routing"); !strings.HasPrefix(got, "None") {
			t.Fatalf("%q from Gateway API: Routing = %q, want None", key, got)
		}
		wantNoLine(t, m, "HTTP port")
	}
}

// walk returns the focused field at each stop from the top, down to the button.
func walk(t *testing.T, m Model) []string {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
	var out []string
	for range 10 {
		stop := "button"
		for _, label := range []string{"Profile", "Workers", "Kubernetes", "Routing", "HTTP port", "HTTPS port", "Name"} {
			if focusedOn(m, label) {
				stop = label
			}
		}
		if len(out) == 0 || out[len(out)-1] != stop {
			out = append(out, stop)
		}
		m, _ = press(t, m, "down")
	}
	return out
}

func TestTheStopsSkipTheAbsentPortFields(t *testing.T) {
	m, _ := routingForm(t, config.Default())

	want := []string{"Profile", "Workers", "Kubernetes", "Routing", "Name", "button"}
	if got := walk(t, m); !slices.Equal(got, want) {
		t.Errorf("stops under None = %v, want %v", got, want)
	}
	want = []string{"Profile", "Workers", "Kubernetes", "Routing", "HTTP port", "HTTPS port", "Name", "button"}
	if got := walk(t, withGateway(t, m)); !slices.Equal(got, want) {
		t.Errorf("stops under Gateway API = %v, want %v", got, want)
	}
}

func TestTheRoutingShortcutAndTheSetOfKeys(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	var keys []string
	check := func(at Model, where string) {
		t.Helper()
		got := testutil.ShortcutKeys(at.GetShortcuts())
		if keys == nil {
			keys = got
		} else if !slices.Equal(got, keys) {
			t.Errorf("%s: keys %v, want %v", where, got, keys)
		}
	}
	on := focusOn(t, m, "Routing")
	if s := changeShortcut(t, on); s.Description != "Change routing" || s.Disabled {
		t.Errorf("on Routing: %+v, want \"Change routing\" lit", s)
	}
	check(on, "Routing, None")
	check(focusOn(t, m, "Name"), "Name, None")
	gw := withGateway(t, m)
	check(gw, "Routing, Gateway API")
	check(focusOn(t, gw, "HTTP port"), "HTTP port")
	check(focusOn(t, gw, "HTTPS port"), "HTTPS port")
}

func TestARoutingTheProfileRefusesIsGreyedWithItsReason(t *testing.T) {
	node80 := pinnedProfile("web")
	node80.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 80}}
	node443 := pinnedProfile("tls")
	node443.Ports = []config.ProfilePort{{HostPort: 9000, NodePort: 443}}
	planes := profileNamed("ha", "control-plane", "control-plane", "control-plane")

	for _, tc := range []struct {
		name    string
		profile config.ClusterProfile
		reason  string
	}{
		{"node port 80", node80, cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI)},
		{"node port 443", node443, cluster.RoutingNodePortsReason(cluster.RoutingGatewayAPI)},
		{"several control planes", planes, cluster.RoutingControlPlanesReason(cluster.RoutingGatewayAPI)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := routingForm(t, configWith(tc.profile))
			m = focusOn(t, m, "Profile")
			m, _ = press(t, m, "right")
			m = focusOn(t, m, "Routing")
			if s := changeShortcut(t, m); s.Description != "Change routing" || !s.Disabled {
				t.Fatalf("shortcut = %+v, want \"Change routing\" greyed", s)
			}
			for _, key := range []string{"right", "left"} {
				m, _ = press(t, m, key)
				if got := m.footer.Text(); got != tc.reason {
					t.Errorf("%q: footer = %q, want %q", key, got, tc.reason)
				}
				if m.footer.Level() != components.LevelWarning {
					t.Errorf("%q: level = %v, want Warning", key, m.footer.Level())
				}
				if got := valueOf(t, m, "Routing"); !strings.HasPrefix(got, "None") {
					t.Errorf("%q changed the greyed value to %q", key, got)
				}
			}
		})
	}
}

func TestABackendThatOffersNoRoutingGreysTheField(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = resized(t, m, 120, 100)
	m = focusOn(t, openedChecked(t, m), "Routing")
	if s := changeShortcut(t, m); s.Description != "Change routing" || !s.Disabled {
		t.Fatalf("shortcut = %+v, want \"Change routing\" greyed", s)
	}
	m, _ = press(t, m, "right")
	if m.footer.Text() == "" || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q (%v), want a Warn that says why", m.footer.Text(), m.footer.Level())
	}
	wantNoLine(t, m, "HTTP port")
}

func TestChangingTheProfileResetsTheRoutingAndThePorts(t *testing.T) {
	m, _ := routingForm(t, configWith(pinnedProfile("ci")))
	m = withGateway(t, m)
	m = setPort(t, m, "HTTP port", "9090")
	m = focusOn(t, m, "Profile")
	m, _ = press(t, m, "right")

	if got := valueOf(t, m, "Routing"); !strings.HasPrefix(got, "None") {
		t.Fatalf("after a profile change Routing = %q, want None", got)
	}
	m = withGateway(t, m)
	if got := valueOf(t, m, "HTTP port"); got != "8081" {
		t.Errorf("HTTP port = %q, want the default again", got)
	}
}

func TestThePortFieldsAreTextFields(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = withGateway(t, m)

	t.Run("edit mode and five characters", func(t *testing.T) {
		at := focusOn(t, m, "HTTP port")
		if !at.InEditMode() {
			t.Error("InEditMode() = false on a port field")
		}
		at = retyped(t, at, "1234567")
		if got := valueOf(t, at, "HTTP port"); got != "12345" {
			t.Errorf("HTTP port = %q, want 5 characters at most", got)
		}
	})
	t.Run("paste", func(t *testing.T) {
		at := retyped(t, focusOn(t, m, "HTTPS port"), "")
		at = feed(t, at, testutil.Paste("9443"))
		if got := valueOf(t, at, "HTTPS port"); got != "9443" {
			t.Errorf("HTTPS port = %q after a paste, want 9443", got)
		}
	})
}

func TestTheSummarySaysWhatGatewayAPIWillDo(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = withGateway(t, m)
	entries := summaryOf(t, m)

	for label, wants := range map[string][]string{
		"Gateway API": {"v0.0.0 (Fake)", "Fake v0.0.0"},
		"HTTP":        {"127.0.0.1:8081"},
		"HTTPS":       {"127.0.0.1:8443 (needs a certificate you configure)"},
		"Time":        {"a few seconds more"},
	} {
		got := entryNamed(t, entries, label).full(" ")
		for _, want := range wants {
			if !strings.Contains(strings.Join(strings.Fields(got), " "), want) {
				t.Errorf("%s = %q, want %q", label, got, want)
			}
		}
	}

	if got := parseSummary(t, m).imageText(); got != pinnedRef+"registry.example/fake:v0.0.0" {
		t.Errorf("Images = %q, want the node image then the routing's", got)
	}

	m = setPort(t, m, "HTTP port", "18080")
	if got := entryNamed(t, summaryOf(t, m), "HTTP").full(""); got != "127.0.0.1:18080" {
		t.Errorf("HTTP = %q, want the port typed", got)
	}
}

func TestTheImageSaysWhichRegistryOfTheProfileServesIt(t *testing.T) {
	useRegistryDirs(t, nil)
	m, _ := routingForm(t, configWith(registryProfile("mirror", hub(hubDir))))
	m = focusOn(t, m, "Profile")
	m, _ = press(t, m, "right")
	m = withGateway(t, m)

	got := strings.Join(parseSummary(t, m).Mirrors, " ")
	if !strings.Contains(got, "(through registry docker.io of the profile)") {
		t.Errorf("mirror lines = %q, want the registry of the profile named on its own line:\n%s", got, bodyText(m))
	}
}

func TestTheGatewayFormFitsIn80Columns(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = resized(t, withGateway(t, m), 80, 100)

	for _, l := range bodyOf(m) {
		if w := lineWidth(l); w > 78 {
			t.Errorf("a line is %d cells wide: %q", w, l)
		}
	}
	got := entryNamed(t, summaryOf(t, m), "HTTPS").full(" ")
	if unspacedText(got) != unspacedText("127.0.0.1:8443 (needs a certificate you configure)") {
		t.Errorf("HTTPS lost a character: %q", got)
	}
}

func TestTheHelpSaysWhatGatewayAPIDoes(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	content := m.GetHelpContent()
	text := content.Description
	for _, s := range content.Sections {
		text += "\n" + s.Body
	}
	for _, want := range []string{"Gateway API", "127.0.0.1", "HTTPS", "certificate"} {
		if !strings.Contains(text, want) {
			t.Errorf("the help never says %q", want)
		}
	}
}

// The ports of the profile are "From profile", with or without a routing: HTTP and HTTPS are the routing's.
func TestThePortsOfTheProfileAreSaidToBeTheProfiles(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	for name, at := range map[string]Model{"None": m, "Gateway API": withGateway(t, m)} {
		e := entryNamed(t, summaryOf(t, at), "From profile")
		if e.full("") != "none" || e.Group != groupPorts {
			t.Errorf("%s: From profile = %q in %q, want none in %q", name, e.full(""), e.Group, groupPorts)
		}
	}
}

func TestARefusedCreateShowsTheFirstInvalidPort(t *testing.T) {
	for _, tc := range []struct{ label, reason string }{
		{"HTTP port", "HTTP port: " + cluster.ReasonRoutingPort},
		{"HTTPS port", "HTTPS port: " + cluster.ReasonRoutingPort},
	} {
		t.Run(tc.label, func(t *testing.T) {
			m, _ := routingForm(t, config.Default())
			m = withGateway(t, m)
			m = setPort(t, m, tc.label, "0")
			m = resized(t, m, 80, 24)
			m = pressEach(t, m, "down", "down", "down", "down", "enter")

			if !focusedOn(m, tc.label) {
				t.Errorf("focus is not on %q:\n%s", tc.label, bodyText(m))
			}
			if got := m.footerStatus().Text; !strings.Contains(got, tc.reason) {
				t.Errorf("status() = %q, want %q", got, tc.reason)
			}
		})
	}
}
