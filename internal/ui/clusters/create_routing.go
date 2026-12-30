package clusters

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The Routing field of the creation form and its two ports (DEVDESK-1081). The ports are on screen only
// when a routing is chosen; neither the choice nor the ports are saved.

// The keys of the port fields in the form's validation: the fields a cluster.RoutingError names.
const (
	routingHTTPKey  = "routing.http_port"
	routingHTTPSKey = "routing.https_port"
)

// reasonNoRouting greys ←→ on the Routing field when the backend offers none.
const reasonNoRouting = "No routing is offered for this cluster tool"

// routingImageHost is the registry whose mirror, when the profile has one, serves the images of a routing.
const routingImageHost = "docker.io"

const portCharLimit = 5

func newPortInput() textinput.Model {
	in := textinput.New()
	in.Placeholder = "port"
	in.CharLimit = portCharLimit
	theme.StyleTextInput(&in)
	in.SetWidth(portCharLimit + 1)
	return in
}

// resetRouting goes back to no routing with the default ports.
func (f *createForm) resetRouting() {
	f.mode = cluster.RoutingNone
	f.httpPort.SetValue(strconv.Itoa(cluster.DefaultRoutingHTTPPort))
	f.httpsPort.SetValue(strconv.Itoa(cluster.DefaultRoutingHTTPSPort))
}

// routingModes are the values of the field: None, then what the backend offers.
func (f *createForm) routingModes() []cluster.RoutingMode {
	modes := []cluster.RoutingMode{cluster.RoutingNone}
	for _, spec := range f.caps.Routings {
		modes = append(modes, spec.Mode)
	}
	return modes
}

func (f *createForm) nextRouting(delta int) cluster.RoutingMode {
	modes := f.routingModes()
	i := max(slices.Index(modes, f.mode), 0)
	return modes[(i+delta+len(modes))%len(modes)]
}

// routingArrows is what the header, the line and the note under the field read: ←→ can change the routing
// when either direction can.
func (f *createForm) routingArrows() shortcut.Availability {
	a := f.routingStep(1)
	if !a.Enabled() && f.routingStep(-1).Enabled() {
		return shortcut.Availability{}
	}
	return a
}

// routingStep is the availability of one direction on the Routing field.
func (f *createForm) routingStep(delta int) shortcut.Availability {
	if len(f.caps.Routings) == 0 {
		return shortcut.Unavailable(reasonNoRouting)
	}
	return shortcut.Availability{Reason: cluster.RoutingRefusal(f.nextRouting(delta), f.profile(), f.caps)}
}

// portValue is the port typed, 0 (which the rules refuse) for anything that is not one.
func portValue(in textinput.Model) uint16 {
	n, err := strconv.ParseUint(strings.TrimSpace(in.Value()), 10, 16)
	if err != nil {
		return 0
	}
	return uint16(n)
}

// routing is what Create would ask for; the zero value when no routing is chosen.
func (f *createForm) routing() cluster.Routing {
	if f.mode == cluster.RoutingNone {
		return cluster.Routing{}
	}
	return cluster.Routing{Mode: f.mode, HTTPPort: portValue(f.httpPort), HTTPSPort: portValue(f.httpsPort)}
}

// portLabels name the port a reason is about, which the sentences of the rules do not.
var portLabels = map[string]string{routingHTTPKey: "HTTP port: ", routingHTTPSKey: "HTTPS port: "}

// focusFirstInvalid puts the focus on the field of the first fault, so a refused Create shows it.
func (f *createForm) focusFirstInvalid(faults []components.FieldError) tea.Cmd {
	switch faults[0].Key {
	case routingHTTPKey:
		f.focus = fieldHTTPPort
	case routingHTTPSKey:
		f.focus = fieldHTTPSPort
	case nameKey:
		f.focus = fieldName
	default:
		f.focus = fieldRouting
	}
	return f.focusInput()
}

// routingErrors are the faults of the routing, in the order of the fields.
func (f *createForm) routingErrors() []components.FieldError {
	var out []components.FieldError
	for _, fault := range cluster.ValidateRouting(f.routing(), f.effective(), f.caps) {
		out = append(out, components.FieldError{Key: fault.Field, Text: portText(fault)})
	}
	return out
}

// portText is the reason of a fault, led by the port it is about unless the sentence names both.
func portText(fault cluster.RoutingError) string {
	if fault.Reason == cluster.ReasonRoutingSamePorts {
		return fault.Reason
	}
	return portLabels[fault.Field] + fault.Reason
}

// routingWarnings are read in memory from the socket table of the checks, so they follow the ports typed.
func (f *createForm) routingWarnings() []cluster.Warning {
	return f.routing().Warnings(f.effective(), cluster.RoutingChecks{PortHolder: f.portHolder, Rootless: f.rootless})
}

// stepRouting cycles the routing with ←→ (Rule 132), or says why it cannot.
func (m Model) stepRouting(key string) (tea.Model, tea.Cmd) {
	f := m.form
	if a := f.routingStep(arrowDelta(key)); !a.Enabled() {
		return m.refuse(a)
	}
	f.mode = f.nextRouting(arrowDelta(key))
	m.revalidate()
	f.followFocus()
	return m, nil
}

// routingLine is the cycle field of the routing, dim when ←→ cannot change it.
func (f *createForm) routingLine() string {
	line := fieldLead("Routing", true, f.focus == fieldRouting)
	if !f.routingArrows().Enabled() {
		return line + theme.DimStyle.Render(f.mode.Label())
	}
	modes := f.routingModes()
	return line + textStyle().Render(f.mode.Label()) +
		theme.DimStyle.Render("  ("+strconv.Itoa(slices.Index(modes, f.mode)+1)+" of "+strconv.Itoa(len(modes))+")")
}

// portLine is the text field of one port on one line (Rule 120).
func (f *createForm) portLine(label string, field formField, in textinput.Model) string {
	prefix := fieldLead(label, false, f.focus == field)
	room := max(f.contentWidth()-ansi.StringWidth(prefix), 4)
	return prefix + components.ClampField(in.View(), room)
}

// chosenRouting is what the backend says it installs for the mode of the field; false without a routing.
func (f *createForm) chosenRouting() (cluster.RoutingSpec, bool) {
	if f.mode == cluster.RoutingNone {
		return cluster.RoutingSpec{}, false
	}
	return f.caps.RoutingSpecFor(f.mode)
}

// routingImages are the images a routing adds; the mirror of the profile, when it has one for their
// registry, is said once, after the last.
func (f *createForm) routingImages(p cluster.Profile) []imageItem {
	spec, ok := f.chosenRouting()
	if !ok {
		return nil
	}
	items := make([]imageItem, len(spec.Images))
	for i, image := range spec.Images {
		items[i] = imageItem{ref: components.Printable(image)}
	}
	if len(items) > 0 && slices.ContainsFunc(p.Registries, func(r cluster.Registry) bool { return r.Host == routingImageHost }) {
		items[len(items)-1].note = "(through registry " + routingImageHost + " of the profile)"
	}
	return items
}

// routingPorts are the HTTP and HTTPS ports the routing publishes; nothing without one.
func (f *createForm) routingPorts() []summaryEntry {
	if _, ok := f.chosenRouting(); !ok {
		return nil
	}
	address := cluster.RoutingListenAddress().String() + ":"
	shown := func(port uint16) string {
		if port == 0 {
			return address + "<port>"
		}
		return address + strconv.Itoa(int(port))
	}
	r := f.routing()
	return []summaryEntry{
		{label: "HTTP", values: []string{shown(r.HTTPPort)}},
		{label: "HTTPS", values: []string{shown(r.HTTPSPort) + " (needs a certificate you configure)"}},
	}
}

// routingTime is what the routing adds to the Time entry.
func (f *createForm) routingTime() string {
	spec, ok := f.chosenRouting()
	if !ok {
		return ""
	}
	return "; " + f.mode.Label() + ": " + components.Printable(spec.AddedTime)
}

// createTimeoutFor bounds one creation: an install adds several bounded waits on a slow pull.
func createTimeoutFor(r cluster.Routing) time.Duration {
	if r.Mode == cluster.RoutingNone {
		return createTimeout
	}
	return routedCreateTimeout
}
