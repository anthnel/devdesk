package clusters

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// What the form draws (OC-63a2, section E of the plan): one list of body lines, each painted on the whole
// width, of which a window is shown when the body is taller than the viewport. The content is at most
// maxContentCells wide whatever the terminal gives (R5); a value is never shortened: a sentence wraps at
// word boundaries (ansi.Wrap) and a datum (image, path, port, tool line) is cut at the column and carried on
// the next line (ansi.Hardwrap), so no character is lost and the one place that could be misread, the path
// of the kubeconfig, never becomes another path (R6). The text is cut before it is styled, so no escape
// sequence is ever cut in the middle.

// maxContentCells is the widest the content of the form gets.
const maxContentCells = 100

// The words of the form that more than one place needs.
const (
	msgToolChooses   = "chosen by the cluster tool"
	msgCheckingLabel = "Checking the profile..."
	msgTime          = "usually 1 to 2 min; waits up to %d min for it to be ready"
	msgTimeSeveral   = "longer with several nodes (not measured); waits up to %d min for it to be ready"
	msgNoStopStart   = "not available for %d nodes yet; K offers Delete cluster"
	msgNoStopPlanes  = "not available for several control planes; K offers Delete cluster"
	msgSetByProfile  = " (set by the profile)"
	namePlaceholder  = "name"
)

// textStyle is the colour of a value the form shows as information: the normal text colour on the
// background of the application, not the dim tone of the decoration.
func textStyle() lipgloss.Style {
	return lipgloss.NewStyle().Background(theme.ColorBackground).Foreground(theme.ColorText)
}

// formBody is the whole body of the form, line by line, and where its landmarks are.
type formBody struct {
	lines   []string
	profile int // the line of the Profile field
	workers int // the line of the Workers field
	kube    int // the line of the Kubernetes field
	routing int // the line of the Routing field
	http    int // the line of the HTTP port field, when a routing is chosen
	https   int // the line of the HTTPS port field, when a routing is chosen
	name    int // the line of the Name field
	header  int // the line of the header of the warnings
}

// frameBorders is what the router's viewport takes off the frame: one column of border on each side.
const frameBorders = 2

// usableWidth is the width the form may paint: the frame less the borders the router draws around it.
func (f *createForm) usableWidth() int { return max(f.width-frameBorders, 1) }

// contentWidth is the width the content may use.
func (f *createForm) contentWidth() int { return min(f.usableWidth(), maxContentCells) }

// paint draws a line on the whole usable width (Rule 115).
func (f *createForm) paint(line string) string { return theme.PadWithBg(line, f.usableWidth()) }

// blank is an empty painted line.
func (f *createForm) blank() string { return theme.EmptyLineBg(f.usableWidth()) }

// body builds every line of the form for the current state.
func (f *createForm) body() formBody {
	var b formBody
	add := func(line string) { b.lines = append(b.lines, f.paint(line)) }

	b.lines = append(b.lines, f.blank()) // Rule 131: a blank line above the form
	b.profile = len(b.lines)
	add(f.profileLine())
	for _, line := range f.noteLines() {
		add(line)
	}
	b.workers = len(b.lines)
	add(f.workersLine())
	b.kube = len(b.lines)
	add(f.kubernetesLine())
	if a := f.kubernetesStep(); !a.Enabled() {
		for _, line := range f.dimNote(a.Reason) {
			add(line)
		}
	}
	b.routing = len(b.lines)
	add(f.routingLine())
	if a := f.routingArrows(); !a.Enabled() {
		for _, line := range f.dimNote(a.Reason) {
			add(line)
		}
	}
	if f.mode != cluster.RoutingNone {
		b.http = len(b.lines)
		add(f.portLine("HTTP port", fieldHTTPPort, f.httpPort))
		b.https = len(b.lines)
		add(f.portLine("HTTPS port", fieldHTTPSPort, f.httpsPort))
	}
	b.name = len(b.lines)
	add(f.nameLine())
	b.lines = append(b.lines, f.blank())

	add(theme.SubTitleStyle.Render("  What will be created"))
	for _, line := range f.summaryLines() {
		add(line)
	}
	b.lines = append(b.lines, f.blank())

	b.header = len(b.lines)
	if warnings := f.warningLines(); len(warnings) > 0 {
		for _, line := range warnings {
			add(line)
		}
		b.lines = append(b.lines, f.blank())
	}
	add(theme.Bg("  ") + f.button())
	return b
}

// fieldPrefix is the label of a field: the mark of the focus and the label, or two spaces and the label
// (Rule 120). The caller adds what follows.
func fieldPrefix(text string, focused bool) string {
	if focused {
		return theme.KeyStyle.Render(theme.IconCircleSmall + " " + text)
	}
	return theme.Bg("  " + text)
}

// profileLine is the cycle field of the profile (Rule 132): the select icon, the chevron and the value,
// with the position among the choices when there are several.
func (f *createForm) profileLine() string {
	line := fieldPrefix("Profile "+theme.IconSelect+" "+theme.IconChevronRight+" ", f.focus == fieldProfile) +
		textStyle().Render(components.Printable(f.choices[f.idx].label))
	if n := len(f.choices); n > 1 {
		line += theme.DimStyle.Render("  (" + strconv.Itoa(f.idx+1) + " of " + strconv.Itoa(n) + ")")
	}
	return line
}

// workersLine is the cycle field of the workers (Rule 132), dim with its origin when the profile alone sets
// them.
func (f *createForm) workersLine() string {
	line := fieldPrefix("Workers "+theme.IconSelect+" "+theme.IconChevronRight+" ", f.focus == fieldWorkers)
	value := strconv.Itoa(f.workers)
	if !f.workersStep().Enabled() {
		return line + theme.DimStyle.Render(value+msgSetByProfile)
	}
	return line + textStyle().Render(value)
}

// kubernetesLine is the cycle field of the Kubernetes version (Rule 132), dim when ←→ cannot change it.
func (f *createForm) kubernetesLine() string {
	line := fieldPrefix("Kubernetes "+theme.IconSelect+" "+theme.IconChevronRight+" ", f.focus == fieldKubernetes)
	images := f.choice().images
	value := components.Printable(images[f.image].label)
	if !f.kubernetesStep().Enabled() {
		return line + theme.DimStyle.Render(value)
	}
	return line + textStyle().Render(value) +
		theme.DimStyle.Render("  ("+strconv.Itoa(f.image+1)+" of "+strconv.Itoa(len(images))+")")
}

// noteLines is the dim note under the Profile field: the profiles of the context that are not offered, or
// where one writes one's own. At most one.
func (f *createForm) noteLines() []string {
	var note string
	switch {
	case f.dropped == 1:
		note = "1 profile of this context is not valid and is not offered — see the configuration view"
	case f.dropped > 1:
		note = strconv.Itoa(f.dropped) + " profiles of this context are not valid and are not offered — see the configuration view"
	case len(f.choices) == 1:
		note = "Your own profiles go under kubernetes.profiles in the configuration"
	default:
		return nil
	}
	return f.dimNote(note)
}

// dimNote wraps a sentence in the dim tone, indented under a field.
func (f *createForm) dimNote(note string) []string {
	room := max(f.contentWidth()-4, 8)
	var out []string
	for _, piece := range strings.Split(ansi.Wrap(note, room, ""), "\n") {
		out = append(out, theme.DimStyle.Render("    "+piece))
	}
	return out
}

// nameLine is the text field of the name on one line (Rule 120), with its input cut to what is left of the
// content width.
func (f *createForm) nameLine() string {
	prefix := fieldPrefix("Name "+theme.IconChevronRight, f.focus == fieldName)
	room := max(f.contentWidth()-ansi.StringWidth(prefix)-1, 4)
	return prefix + theme.Bg(" ") + components.ClampField(f.name.View(), room)
}

// summaryEntry is one line of "What will be created": a label and a value, which is a sentence (cut at
// words) or a datum (cut at the column).
type summaryEntry struct {
	label, value string
	datum        bool
	note         string // a sentence that follows the value, on its own lines
}

// summaryLines draws the entries, the labels padded to the longest one shown and the continuation lines
// hung under the value.
func (f *createForm) summaryLines() []string {
	entries := f.summary()
	labelWidth := 0
	for _, e := range entries {
		labelWidth = max(labelWidth, ansi.StringWidth(e.label))
	}
	column := 2 + labelWidth + 1 + ansi.StringWidth(theme.IconChevronRight) + 1
	room := max(f.contentWidth()-column, 8)
	var out []string
	for _, e := range entries {
		pieces := splitValue(e.value, room, e.datum)
		if e.note != "" {
			pieces = append(pieces, splitValue(e.note, room, false)...)
		}
		label := e.label + strings.Repeat(" ", labelWidth-ansi.StringWidth(e.label))
		out = append(out, theme.Bg("  "+label+" "+theme.IconChevronRight+" ")+textStyle().Render(pieces[0]))
		for _, piece := range pieces[1:] {
			out = append(out, theme.Bg(strings.Repeat(" ", column))+textStyle().Render(piece))
		}
	}
	return out
}

// splitValue cuts a value to room cells without losing a character: at word boundaries for a sentence,
// at the column for a datum.
func splitValue(value string, room int, datum bool) []string {
	if datum {
		return strings.Split(ansi.Hardwrap(value, room, true), "\n")
	}
	return strings.Split(ansi.Wrap(value, room, ""), "\n")
}

// summary is what the creation will do, read from the profile on screen and the name typed.
func (f *createForm) summary() []summaryEntry {
	p := f.effective()
	entries := []summaryEntry{
		{label: "Nodes", value: describeNodes(p.Nodes)},
		{label: "Kubernetes", value: f.kubernetesText(p)},
	}
	entries = append(entries, describeImages(p.Nodes)...)
	api := cluster.DefaultAPIAddress
	if p.APIAddress.IsValid() {
		api = p.APIAddress
	}
	entries = append(entries, summaryEntry{label: "API server", value: api.String() + ", on a free port"})

	ports, mounts := describePorts(p.Ports), describeMounts(p.Mounts)
	both, portsLabel, mountsLabel := "Ports and mounts", "Ports", "Mounts"
	if f.mode != cluster.RoutingNone { // the routing publishes ports of its own, listed under Routes
		both, portsLabel, mountsLabel = "Profile ports and mounts", "Profile ports", "Profile mounts"
	}
	if len(p.Ports) == 0 && len(p.Mounts) == 0 {
		entries = append(entries, summaryEntry{label: both, value: "none"})
	} else {
		entries = append(entries,
			summaryEntry{label: portsLabel, value: ports, datum: len(p.Ports) > 0},
			summaryEntry{label: mountsLabel, value: mounts, datum: len(p.Mounts) > 0})
	}

	if len(p.Registries) > 0 {
		entries = append(entries, summaryEntry{label: "Registries", value: describeRegistries(p.Registries), datum: true})
	}

	entries = append(entries, f.routingSummary(p)...)

	tool := f.toolLine
	if tool == "" {
		tool = "-"
	}
	entries = append(entries,
		summaryEntry{label: "Kubeconfig", value: f.kubeconfigText(), datum: true},
		summaryEntry{label: "Cluster tool", value: tool, datum: true},
		summaryEntry{label: "Time", value: fmt.Sprintf(msgTime, int(cluster.DefaultWait.Minutes()))})
	controlPlanes, workers := p.Topology()
	if nodes := controlPlanes + workers; nodes > 1 {
		entries[len(entries)-1].value = fmt.Sprintf(msgTimeSeveral, int(cluster.DefaultWait.Minutes()))
		switch f.caps.PowerRefusalFor(p.PowerShape()) {
		case cluster.PowerFits:
		case cluster.PowerSeveralControlPlanes:
			entries = append(entries, summaryEntry{label: "Stop and start", value: msgNoStopPlanes})
		default:
			entries = append(entries, summaryEntry{label: "Stop and start", value: fmt.Sprintf(msgNoStopStart, nodes)})
		}
	}
	if added := f.routingTime(); added != "" {
		i := slices.IndexFunc(entries, func(e summaryEntry) bool { return e.label == "Time" })
		entries[i].value += added
	}
	return entries
}

// kubernetesText is the version of the summary: the one chosen, else what the images of p say about it.
func (f *createForm) kubernetesText(p cluster.Profile) string {
	if v := f.choice().images[f.image].kubernetes; v != "" {
		return v
	}
	if v, ok := p.KubernetesOf(f.caps.KubernetesImagesFor(f.tool)); ok {
		return v + ", from the profile"
	}
	if p.GivesNodeImage() {
		return "from the profile"
	}
	return msgToolChooses
}

// kubeconfigText is the dedicated path as ~ form: the name typed when the rule of new names accepts it, a
// placeholder otherwise. It is never shortened (R6).
func (f *createForm) kubeconfigText() string {
	name := "<name>"
	if n, err := cluster.ParseNewName(f.name.Value()); err == nil {
		name = n.String()
	}
	return "~/.kube/devdesk-" + name + ".yaml"
}

// describeNodes counts the nodes by role: "1 control-plane", "2 control-planes, 1 worker". A profile with
// no node is one control-plane.
func describeNodes(nodes []cluster.NodeSpec) string {
	if len(nodes) == 0 {
		return "1 control-plane"
	}
	counts := map[cluster.Role]int{}
	order := []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker}
	for _, n := range nodes {
		if counts[n.Role] == 0 && n.Role != cluster.RoleControlPlane && n.Role != cluster.RoleWorker {
			order = append(order, n.Role)
		}
		counts[n.Role]++
	}
	var parts []string
	for _, role := range order {
		n := counts[role]
		if n == 0 {
			continue
		}
		word := string(role)
		if word == "" {
			word = "node"
		}
		if n > 1 {
			word += "s"
		}
		parts = append(parts, strconv.Itoa(n)+" "+word)
	}
	return strings.Join(parts, ", ")
}

// describeImages is one entry per distinct image, in the order of the nodes, with the number of nodes that
// share it; a node with no image says the tool chooses (information, so in the normal colour).
func describeImages(nodes []cluster.NodeSpec) []summaryEntry {
	if len(nodes) == 0 {
		return []summaryEntry{{label: "Node image", value: msgToolChooses}}
	}
	var order []string
	counts := map[string]int{}
	for _, n := range nodes {
		if counts[n.Image] == 0 {
			order = append(order, n.Image)
		}
		counts[n.Image]++
	}
	out := make([]summaryEntry, 0, len(order))
	for _, image := range order {
		value, datum := components.Printable(image), true
		if image == "" {
			value, datum = msgToolChooses, false
		}
		if n := counts[image]; n > 1 {
			value += " (" + strconv.Itoa(n) + " nodes)"
		}
		out = append(out, summaryEntry{label: "Node image", value: value, datum: datum})
	}
	return out
}

// describePorts is "127.0.0.1:8080 → node 80/TCP", an empty address being the loopback one and a missing
// protocol TCP; "none" for no port.
func describePorts(ports []cluster.PortMapping) string {
	if len(ports) == 0 {
		return "none"
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		listen := p.ListenAddress
		if !listen.IsValid() {
			listen = cluster.DefaultAPIAddress
		}
		protocol := strings.ToUpper(p.Protocol)
		if protocol == "" {
			protocol = "TCP"
		}
		parts[i] = netip.AddrPortFrom(listen.Unmap(), p.HostPort).String() + " → node " + strconv.Itoa(int(p.NodePort)) + "/" + protocol
	}
	return strings.Join(parts, ", ")
}

// describeMounts is "/host → /node (read-only)"; "none" for no mount. The host path is the user's text
// and is drawn printable.
func describeMounts(mounts []cluster.Mount) string {
	if len(mounts) == 0 {
		return "none"
	}
	parts := make([]string, len(mounts))
	for i, m := range mounts {
		parts[i] = components.Printable(m.HostPath) + " → " + components.Printable(m.NodePath)
		if m.ReadOnly {
			parts[i] += " (read-only)"
		}
	}
	return strings.Join(parts, ", ")
}

// describeRegistries is "host → ~/dir (read-only, every node)". The path is the user's text and is drawn
// printable.
func describeRegistries(registries []cluster.Registry) string {
	parts := make([]string, len(registries))
	for i, r := range registries {
		parts[i] = components.Printable(r.Host) + " → " + components.Printable(theme.FoldHome(r.ConfigDir))
	}
	return strings.Join(parts, ", ") + " (read-only, every node)"
}

// warningLines is the header of the warnings and one bullet per warning, the one about the credentials of
// the proxy first (R12); nothing when there is none. A sentence that wraps hangs under its own text, not
// under the bullet.
func (f *createForm) warningLines() []string {
	if !f.checked() {
		return []string{theme.DimStyle.Render("  " + msgCheckingLabel)}
	}
	warnings := f.currentWarnings()
	if len(warnings) == 0 {
		return nil
	}
	out := []string{theme.PreviewWarnStyle.Render("  " + theme.IconWarning + " Warnings (" + strconv.Itoa(len(warnings)) + ")")}
	indent := 2 + ansi.StringWidth(theme.IconCircle) + 1
	room := max(f.contentWidth()-indent, 8)
	for _, w := range warnings {
		for i, piece := range strings.Split(ansi.Wrap(components.Printable(w.Text), room, ""), "\n") {
			lead := strings.Repeat(" ", indent)
			if i == 0 {
				lead = "  " + theme.IconCircle + " "
			}
			out = append(out, theme.PreviewWarnStyle.Render(lead+piece))
		}
	}
	return out
}

// currentWarnings are the warnings of the profile on screen: the facts of the host (no field: the proxy
// credentials, then a proxy on the loopback) first, then those of the profile, each in the order
// Profile.Warnings gave them, then those of the routing. No warning of a profile has an empty field. A sentence several nodes share is
// said once.
func (f *createForm) currentWarnings() []cluster.Warning {
	if f.idx >= len(f.warnings) {
		return nil
	}
	variant := f.choice().variantIndex(f.workers, f.image)
	var first, rest []cluster.Warning
	said := map[string]bool{}
	for _, w := range slices.Concat(f.warnings[f.idx][variant], f.routingWarnings()) {
		if said[w.Text] {
			continue
		}
		said[w.Text] = true
		if w.Field == "" {
			first = append(first, w)
		} else {
			rest = append(rest, w)
		}
	}
	return append(first, rest...)
}

// button is the one button: disabled while the checks are out, Create anyway when there are warnings to
// accept, greyed when the creation would be refused. It is the only way to start a creation.
func (f *createForm) button() string {
	focused := f.focus == fieldCreate
	switch {
	case !f.checked():
		return theme.RenderButton(msgCheckingLabel, focused, "disabled")
	case !f.createStep().Enabled():
		return theme.RenderButton("Create", focused, "disabled")
	case len(f.currentWarnings()) > 0:
		return theme.RenderButton("Create anyway", focused, "primary")
	}
	return theme.RenderButton("Create", focused, "primary")
}

// ── The window ───────────────────────────────────────────────────────────────

// window says which lines of a body of n lines a viewport of h lines shows from top. A hint, when there
// is one, REPLACES a line of the window, so the frame is always exactly h lines. Under three lines there
// is no room for a hint and the window is plain.
type window struct {
	top, room int
	up, down  bool
}

func windowAt(n, h, top int) window {
	if n <= h {
		return window{room: n}
	}
	top = min(max(top, 0), maxTop(n, h))
	if h < 3 {
		return window{top: top, room: h}
	}
	w := window{top: top, up: top > 0}
	w.room = h
	if w.up {
		w.room--
	}
	if top+w.room < n {
		w.down = true
		w.room--
	}
	return w
}

// maxTop is the last window: the one whose last line is the last line of the body.
func maxTop(n, h int) int {
	if h < 3 {
		return n - h
	}
	return n - (h - 1)
}

// fits reports whether the whole body is shown.
func (f *createForm) fits(n int) bool { return f.height <= 0 || n <= f.height }

// view is the form as the router draws it: the whole body when it fits, else a window of exactly the
// height the router gave, with a hint on each side that hides something.
func (f *createForm) view() string {
	b := f.body()
	if f.fits(len(b.lines)) {
		return strings.Join(b.lines, "\n")
	}
	w := windowAt(len(b.lines), f.height, f.top)
	out := make([]string, 0, f.height)
	if w.up {
		out = append(out, f.hint(theme.IconArrowUp+" "+f.upHint(b, w)))
	}
	out = append(out, b.lines[w.top:w.top+w.room]...)
	if w.down {
		out = append(out, f.hint(theme.IconArrowDown+" "+f.downHint(b, w)))
	}
	return strings.Join(out, "\n")
}

// hint draws a hint line: dim, indented, painted.
func (f *createForm) hint(text string) string {
	return f.paint(theme.DimStyle.Render("  " + text))
}

// upHint says what is above the window: the Name line when it is hidden, else only that there is more.
func (f *createForm) upHint(b formBody, w window) string {
	if b.name < w.top {
		if f.mode != cluster.RoutingNone {
			return "Profile, Workers, Kubernetes, Routing, ports and Name above"
		}
		return "Profile, Workers, Kubernetes, Routing and Name above"
	}
	return "More above"
}

// downHint says what is below the window: the count of the warnings and the button when the header of the
// warnings is hidden, else only that there is more.
func (f *createForm) downHint(b formBody, w window) string {
	if b.header < w.top+w.room || !f.checked() {
		return "More below"
	}
	switch n := len(f.currentWarnings()); n {
	case 0:
		return "Create below"
	case 1:
		return "1 warning and Create below"
	default:
		return strconv.Itoa(n) + " warnings and Create below"
	}
}

// focusLine is the body line the focus is on.
func (f *createForm) focusLine(b formBody) int {
	switch f.focus {
	case fieldProfile:
		return b.profile
	case fieldWorkers:
		return b.workers
	case fieldKubernetes:
		return b.kube
	case fieldRouting:
		return b.routing
	case fieldHTTPPort:
		return b.http
	case fieldHTTPSPort:
		return b.https
	case fieldName:
		return b.name
	}
	return len(b.lines) - 1
}

// followFocus moves the window by the least that shows the focus: the button puts the window at the
// bottom, a field at the top when it is there. It runs after every update and resize, never in a render.
func (f *createForm) followFocus() {
	b := f.body()
	n, h := len(b.lines), f.height
	if f.fits(n) {
		f.top = 0
		return
	}
	last := maxTop(n, h)
	if f.focus == fieldCreate {
		f.top = last
		return
	}
	line := f.focusLine(b)
	for top := 0; top <= last; top++ {
		if w := windowAt(n, h, top); line >= w.top && line < w.top+w.room {
			f.top = top
			return
		}
	}
	f.top = last
}

// scroll moves the window by one window, without moving the focus.
func (f *createForm) scroll(direction int) {
	n := len(f.body().lines)
	if f.fits(n) {
		return
	}
	w := windowAt(n, f.height, f.top)
	f.top = min(max(f.top+direction*max(w.room, 1), 0), maxTop(n, f.height))
}

// focusVisible reports whether the line of the focus is in the window (hints excluded).
func (f *createForm) focusVisible() bool {
	b := f.body()
	n := len(b.lines)
	if f.fits(n) {
		return true
	}
	w := windowAt(n, f.height, f.top)
	line := f.focusLine(b)
	return line >= w.top && line < w.top+w.room
}
