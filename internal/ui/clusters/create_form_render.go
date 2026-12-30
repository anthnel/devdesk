package clusters

import (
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

// topLabelCells is the width of the longest label of the top fields, which all start their value at the same
// column.
const topLabelCells = len("HTTPS port")

// The words of the form that more than one place needs.
const (
	msgCheckingLabel = "Checking the profile..."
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
	button  int // the line of the button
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
	b.button = len(b.lines)
	add(theme.Bg("  ") + f.button())
	// A greyed Create says why under itself too, wherever the focus is; while the checks are out, the
	// button says it.
	if a := f.createStep(); f.checked() && !a.Enabled() {
		for _, line := range f.dimNote(a.Reason) {
			add(line)
		}
	}
	return b
}

// fieldLead is what precedes the value of a top field: the mark of the focus or two spaces, the label, the
// select icon of a cycle field or as many spaces, and the chevron with a space on each side (Rule 120).
func fieldLead(label string, cycle, focused bool) string {
	icon := theme.IconSelect
	if !cycle {
		icon = strings.Repeat(" ", ansi.StringWidth(theme.IconSelect))
	}
	text := label + strings.Repeat(" ", topLabelCells-len(label)) + " " + icon + " " + theme.IconChevronRight + " "
	if focused {
		return theme.KeyStyle.Render(theme.IconCircleSmall + " " + text)
	}
	return theme.Bg("  " + text)
}

// profileLine is the cycle field of the profile (Rule 132): the select icon, the chevron and the value,
// with the position among the choices when there are several.
func (f *createForm) profileLine() string {
	line := fieldLead("Profile", true, f.focus == fieldProfile) +
		textStyle().Render(components.Printable(f.choices[f.idx].label))
	if n := len(f.choices); n > 1 {
		line += theme.DimStyle.Render("  (" + strconv.Itoa(f.idx+1) + " of " + strconv.Itoa(n) + ")")
	}
	return line
}

// workersLine is the cycle field of the workers (Rule 132), dim with its origin when the profile alone sets
// them.
func (f *createForm) workersLine() string {
	line := fieldLead("Workers", true, f.focus == fieldWorkers)
	value := strconv.Itoa(f.workers)
	if !f.workersStep().Enabled() {
		return line + theme.DimStyle.Render(value+msgSetByProfile)
	}
	return line + textStyle().Render(value)
}

// kubernetesLine is the cycle field of the Kubernetes version (Rule 132), dim when ←→ cannot change it.
func (f *createForm) kubernetesLine() string {
	line := fieldLead("Kubernetes", true, f.focus == fieldKubernetes)
	images := f.choice().images
	value := components.Printable(images[f.image].label)
	if !f.kubernetesStep().Enabled() {
		return line + theme.DimStyle.Render(value)
	}
	return line + textStyle().Render(value) +
		theme.DimStyle.Render("  ("+strconv.Itoa(f.image+1)+" of "+strconv.Itoa(len(images))+")")
}

// noteLines is the dim note under the Profile field: the profiles of the context that are not offered. At
// most one.
func (f *createForm) noteLines() []string {
	var note string
	switch {
	case f.dropped == 1:
		note = "1 profile of this context is not valid and is not offered — see the configuration view"
	case f.dropped > 1:
		note = strconv.Itoa(f.dropped) + " profiles of this context are not valid and are not offered — see the configuration view"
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
	prefix := fieldLead("Name", false, f.focus == fieldName)
	room := max(f.contentWidth()-ansi.StringWidth(prefix), 4)
	return prefix + components.ClampField(f.name.View(), room)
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
	return b.button
}

// followFocus moves the window by the least that shows the focus: a field at the top when it is there; the
// button puts the window at the bottom, or as low as keeps the button in it when the reason under it is
// taller than that. It runs after every update and resize, never in a render.
func (f *createForm) followFocus() {
	b := f.body()
	n, h := len(b.lines), f.height
	if f.fits(n) {
		f.top = 0
		return
	}
	last := maxTop(n, h)
	line := f.focusLine(b)
	if f.focus == fieldCreate {
		top := last
		for ; top > 0; top-- {
			if w := windowAt(n, h, top); line >= w.top && line < w.top+w.room {
				break
			}
		}
		f.top = top
		return
	}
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
