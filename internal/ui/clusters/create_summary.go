package clusters

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// "What will be created" (DEVDESK-1094): entries grouped under a title, then the lines of no group. Labels
// are dim and values are not, every value starts at one column, and an image has no label: it is too long
// for one.

const (
	msgToolChooses  = "chosen by the cluster tool"
	msgTime         = "usually 1 to 2 min; waits up to %d min for it to be ready"
	msgTimeSeveral  = "longer with several nodes (not measured); waits up to %d min for it to be ready"
	msgNoStopStart  = "not available for %d nodes yet; K offers Delete cluster"
	msgNoStopPlanes = "not available for several control planes; K offers Delete cluster"
)

const (
	groupedIndent     = 4 // the lines under a title
	ungroupedIndent   = 2 // the titles and the lines of no group
	mirrorIndent      = 6 // the note of an image
	summaryLabelCells = len("From profile")
	digestMark        = "@sha256:"
)

// summaryGroup is a titled part of the summary, or the untitled last one.
type summaryGroup struct {
	title   string
	entries []summaryEntry
	images  []imageItem
}

// summaryEntry is a label and its values, one per line, each a sentence (cut at words) or a datum (cut at
// the column).
type summaryEntry struct {
	label  string
	values []string
	datum  bool
	note   string // a sentence that follows the values, on its own lines
}

// imageItem is one image; an empty ref says the cluster tool chooses it.
type imageItem struct {
	ref    string
	suffix string // the count of the nodes that share it
	note   string // on its own lines, under the image
}

// summary is what the creation will do, read from the profile on screen and the name typed.
func (f *createForm) summary() []summaryGroup {
	p := f.effective()
	return []summaryGroup{
		{title: "Cluster", entries: f.clusterEntries(p)},
		{title: "Images", images: append(nodeImages(p.Nodes), f.routingImages(p)...)},
		{title: "Ports on this machine", entries: f.portEntries(p)},
		{title: "Files", entries: f.fileEntries(p)},
		{entries: f.closingEntries(p)},
	}
}

// clusterEntries says what the cluster is made of. The version is said only when the field shows no number.
func (f *createForm) clusterEntries(p cluster.Profile) []summaryEntry {
	entries := []summaryEntry{{label: "Nodes", values: []string{describeNodes(p.Nodes)}}}
	if f.choice().images[f.image].kubernetes == "" {
		entries = append(entries, summaryEntry{label: "Kubernetes", values: []string{f.kubernetesText(p)}})
	}
	if spec, ok := f.chosenRouting(); ok {
		value := components.Printable(spec.API + ", " + spec.Controller)
		entries = append(entries, summaryEntry{label: f.mode.Label(), values: []string{value}})
	}
	controlPlanes, workers := p.Topology()
	if nodes := controlPlanes + workers; nodes > 1 {
		switch f.caps.PowerRefusalFor(p.PowerShape()) {
		case cluster.PowerFits:
		case cluster.PowerSeveralControlPlanes:
			entries = append(entries, summaryEntry{label: "Stop, start", values: []string{msgNoStopPlanes}})
		default:
			entries = append(entries, summaryEntry{label: "Stop, start", values: []string{fmt.Sprintf(msgNoStopStart, nodes)}})
		}
	}
	return entries
}

// portEntries are the ports published on this machine: the API server, those of a routing, the profile's.
func (f *createForm) portEntries(p cluster.Profile) []summaryEntry {
	api := cluster.DefaultAPIAddress
	if p.APIAddress.IsValid() {
		api = p.APIAddress
	}
	entries := []summaryEntry{{label: "API server", values: []string{api.String() + ", on a free port"}}}
	entries = append(entries, f.routingPorts()...)

	published := make([]string, len(p.Ports))
	for i := range p.Ports {
		published[i] = describePorts(p.Ports[i : i+1])
	}
	return append(entries, listEntry("From profile", published))
}

// fileEntries are the files of this machine the creation writes or mounts.
func (f *createForm) fileEntries(p cluster.Profile) []summaryEntry {
	mounts := make([]string, len(p.Mounts))
	for i, m := range p.Mounts {
		mounts[i] = describeMount(m)
	}
	entries := []summaryEntry{
		{label: "Kubeconfig", values: []string{f.kubeconfigText()}, datum: true},
		listEntry("Mounts", mounts),
	}
	if len(p.Registries) > 0 {
		registries := listEntry("Registries", describeRegistries(p.Registries))
		registries.note = "(read-only, every node)"
		entries = append(entries, registries)
	}
	return entries
}

// closingEntries are the lines of no group: the tool that creates and how long it takes.
func (f *createForm) closingEntries(p cluster.Profile) []summaryEntry {
	tool := f.toolLine
	if tool == "" {
		tool = "-"
	}
	msg := msgTime
	if controlPlanes, workers := p.Topology(); controlPlanes+workers > 1 {
		msg = msgTimeSeveral
	}
	return []summaryEntry{
		{label: "Cluster tool", values: []string{tool}, datum: true},
		{label: "Time", values: []string{fmt.Sprintf(msg, int(cluster.DefaultWait.Minutes())) + f.routingTime()}},
	}
}

// listEntry is one value per line, or "none".
func listEntry(label string, values []string) summaryEntry {
	if len(values) == 0 {
		return summaryEntry{label: label, values: []string{"none"}}
	}
	return summaryEntry{label: label, values: values, datum: true}
}

// summaryLines draws the groups with no blank line between them.
func (f *createForm) summaryLines() []string {
	var out []string
	for _, g := range f.summary() {
		indent := ungroupedIndent
		if g.title != "" {
			indent = groupedIndent
			out = append(out, theme.Bg(strings.Repeat(" ", ungroupedIndent))+theme.DetailLabelStyle.Render(g.title))
		}
		for _, e := range g.entries {
			out = append(out, f.entryLines(e, indent)...)
		}
		for _, image := range g.images {
			out = append(out, f.imageLines(image)...)
		}
	}
	return out
}

// entryLines draws an entry indented by indent, its values at the column all entries share.
func (f *createForm) entryLines(e summaryEntry, indent int) []string {
	labelCells := summaryLabelCells + groupedIndent - indent
	lead := strings.Repeat(" ", indent) + e.label + strings.Repeat(" ", max(labelCells-ansi.StringWidth(e.label), 0)) +
		" " + theme.IconChevronRight + " "
	column := ansi.StringWidth(lead)
	room := max(f.contentWidth()-column, 8)

	var pieces []string
	for _, value := range e.values {
		pieces = append(pieces, splitValue(value, room, e.datum)...)
	}
	if e.note != "" {
		pieces = append(pieces, splitValue(e.note, room, false)...)
	}
	out := []string{theme.DimStyle.Render(lead) + textStyle().Render(pieces[0])}
	for _, piece := range pieces[1:] {
		out = append(out, theme.Bg(strings.Repeat(" ", column))+textStyle().Render(piece))
	}
	return out
}

// imageLines draws one image and, under it, its note.
func (f *createForm) imageLines(image imageItem) []string {
	room := max(f.contentWidth()-groupedIndent, 8)
	var pieces []string
	if image.ref == "" {
		pieces = splitValue("node image "+msgToolChooses+image.suffix, room, false)
	} else {
		pieces = splitImage(image.ref, image.suffix, room)
	}
	var out []string
	for _, piece := range pieces {
		out = append(out, theme.Bg(strings.Repeat(" ", groupedIndent))+textStyle().Render(piece))
	}
	if image.note != "" {
		for _, piece := range splitValue(image.note, max(f.contentWidth()-mirrorIndent, 8), false) {
			out = append(out, theme.Bg(strings.Repeat(" ", mirrorIndent))+textStyle().Render(piece))
		}
	}
	return out
}

// splitImage is the lines of one image: one when the reference and its suffix fit, else the name with the
// suffix, then the digest, so a pinned reference is not cut in the middle of either. A suffix that does not
// fit after the name has its own line. No character of the reference is lost.
func splitImage(ref, suffix string, room int) []string {
	if ansi.StringWidth(ref+suffix) <= room {
		return []string{ref + suffix}
	}
	name, digest, pinned := strings.Cut(ref, digestMark)
	lines := splitValue(name, room, true)
	if last := len(lines) - 1; ansi.StringWidth(lines[last]+suffix) <= room {
		lines[last] += suffix
	} else {
		lines = append(lines, splitValue(strings.TrimSpace(suffix), room, false)...)
	}
	if pinned {
		lines = append(lines, splitValue(digestMark+digest, room, true)...)
	}
	return lines
}

// splitValue cuts a value to room cells without losing a character: at word boundaries for a sentence,
// at the column for a datum.
func splitValue(value string, room int, datum bool) []string {
	if datum {
		return strings.Split(ansi.Hardwrap(value, room, true), "\n")
	}
	return strings.Split(ansi.Wrap(value, room, ""), "\n")
}

// kubernetesText is what the images of p say about the version when the field shows no number.
func (f *createForm) kubernetesText(p cluster.Profile) string {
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

// nodeImages is one item per distinct image, in the order of the nodes, with the number of nodes that share
// it; a node with no image says the tool chooses.
func nodeImages(nodes []cluster.NodeSpec) []imageItem {
	if len(nodes) == 0 {
		return []imageItem{{}}
	}
	var order []string
	counts := map[string]int{}
	for _, n := range nodes {
		if counts[n.Image] == 0 {
			order = append(order, n.Image)
		}
		counts[n.Image]++
	}
	out := make([]imageItem, 0, len(order))
	for _, image := range order {
		item := imageItem{ref: components.Printable(image)}
		if n := counts[image]; n > 1 {
			item.suffix = "  (" + strconv.Itoa(n) + " nodes)"
		}
		out = append(out, item)
	}
	return out
}

// describePorts is "127.0.0.1:8080 → node 80/TCP", an empty address being the loopback one and a missing
// protocol TCP.
func describePorts(ports []cluster.PortMapping) string {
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

// describeMount is "/host → /node (read-only)". The host path is the user's text and is drawn printable.
func describeMount(m cluster.Mount) string {
	value := components.Printable(m.HostPath) + " → " + components.Printable(m.NodePath)
	if m.ReadOnly {
		value += " (read-only)"
	}
	return value
}

// describeRegistries is one "host → ~/dir" per registry. The path is the user's text and is drawn printable.
func describeRegistries(registries []cluster.Registry) []string {
	out := make([]string, len(registries))
	for i, r := range registries {
		out[i] = components.Printable(r.Host) + " → " + components.Printable(theme.FoldHome(r.ConfigDir))
	}
	return out
}
