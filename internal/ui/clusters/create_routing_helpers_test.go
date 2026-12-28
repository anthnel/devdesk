package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// DEVDESK-1081 (step 5 of DEVDESK-1076): helpers of the Routing field of the creation form. They read the
// rendered form only, so the production code is free in its names.

// routingCaps is formCaps with the Gateway API declaration of the fake.
func routingCaps() cluster.Capabilities {
	c := formCaps()
	c.Routings = clustertest.New().WithRouting().Caps.Routings
	return c
}

func routingPrereq(host cluster.HostFacts) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: routingCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion}, Host: host,
	})
}

func routingBackend() *clustertest.Fake {
	f := formBackend()
	f.Caps = routingCaps()
	return f
}

// routingModel is the list, ready for `N`, on a backend that offers Gateway API, in a tall window.
func routingModel(t *testing.T, cfg *config.Config, host cluster.HostFacts, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	fake := routingBackend()
	m := readyWith(t, cfg, fake, routingPrereq(host), rows...)
	return resized(t, m, 120, 100), fake
}

// routingForm is the form open with the checks back.
func routingForm(t *testing.T, cfg *config.Config, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	m, fake := routingModel(t, cfg, cluster.HostFacts{}, rows...)
	return openedChecked(t, m), fake
}

// focusedOn reports whether the line of the field label has the focus mark.
func focusedOn(m Model, label string) bool {
	_, ok := lineHolding(m, theme.IconCircleSmall+" "+label+" ")
	return ok
}

// focusOn goes to the top of the form and walks down to the field.
func focusOn(t *testing.T, m Model, label string) Model {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
	for range 8 {
		if focusedOn(m, label) {
			return m
		}
		m, _ = press(t, m, "down")
	}
	t.Fatalf("↓ never reaches the %q field:\n%s", label, bodyText(m))
	return m
}

// withGateway chooses Gateway API.
func withGateway(t *testing.T, m Model) Model {
	t.Helper()
	m = focusOn(t, m, "Routing")
	m, _ = press(t, m, "right")
	if got := valueOf(t, m, "Routing "+theme.IconSelect); !strings.HasPrefix(got, "Gateway API") {
		t.Fatalf("→ on Routing gives %q, want Gateway API", got)
	}
	return m
}

// valueOf is what a field line shows after its chevron.
func valueOf(t *testing.T, m Model, label string) string {
	t.Helper()
	_, v, _ := strings.Cut(wantLine(t, m, label+" "+theme.IconChevronRight), theme.IconChevronRight+" ")
	return strings.TrimSpace(v)
}

// setPort replaces the text of a port field.
func setPort(t *testing.T, m Model, label, value string) Model {
	t.Helper()
	return retyped(t, focusOn(t, m, label), value)
}

// rawLine is the rendered line of a field, escape sequences kept.
func rawLine(t *testing.T, m Model, label string) string {
	t.Helper()
	for _, l := range strings.Split(m.Render(), "\n") {
		if strings.Contains(stripped(l), label+" "+theme.IconChevronRight) {
			return l
		}
	}
	t.Fatalf("no %q line:\n%s", label, bodyText(m))
	return ""
}
