package ociresources

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/secretenv"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-41 (DEVDESK-852): the Layers level of an image. `→` on a row of the Images tab opens
// it, `←` and esc go back. It is a level of the Images tab, not a tab: the image table, its
// cursor and its filters are kept untouched underneath, and leaving the level (or the tab)
// drops it, the revealed state with it.
//
// The history of an image is read once per opening (the layers of an ID never change), by
// one command (readLayersCmd), and nothing refreshes it. The instructions are masked with
// the rules of OC-12 (maskLayerCommand); `m` reveals them for as long as the level stays
// open (OC-13).

// maskedLayerValue is what replaces the value of a sensitive variable. One length whatever the
// secret's, since a length is a hint; the same text as the container inspect (OC-13).
const maskedLayerValue = "********"

// layersReadTimeout bounds one `image history`: a stuck engine ends the read with an error
// instead of leaving the level loading for good.
const layersReadTimeout = 60 * time.Second

// Reasons of the Layers level (Rule 130), written once for the header, the footer and the tests.
const (
	reasonLayersLoading = "The layers are still loading"
	reasonLayersFailed  = "The layers could not be read"
	reasonNothingMasked = "No value is masked"
)

// ImageLayersMsg is the answer of the read of one image's history. Gen is the opening it
// belongs to: an answer for a level closed or opened again since is dropped.
type ImageLayersMsg struct {
	Gen    uint64
	ID     string
	Layers []docker.ImageLayer
	Err    error
}

// layerRow is one line of the Layers table. command is what is drawn: masked or revealed,
// and made printable.
type layerRow struct {
	layer   docker.ImageLayer
	command string
}

// Leave is the router's point where a view is left (app.LeavingView): the reveal ends with
// the screen, since the router keeps this view and would show the values in the clear when
// the user comes back (OC-13, S9). The level stays open, on the same row.
func (m Model) Leave() (tea.Model, tea.Cmd, bool) {
	if m.layers.open && m.layers.revealed {
		m.layers.revealed = false
		m.layers.rebuild(m.sensitiveMatcher())
	}
	return m, nil, true
}

// layersLevel is the Layers level of the Images tab; the zero value is "not open".
type layersLevel struct {
	open bool
	// gen identifies the opening, id the image read and name how the title calls it.
	gen  uint64
	id   string
	name string
	// loading is true from the opening to the answer; failed says the answer was an error.
	loading, failed bool
	// layers are the engine's lines as read, newest first. They hold the values the table
	// masks, so a reveal needs no second read.
	layers   []docker.ImageLayer
	revealed bool
	// masked is how many values the masking hides, whether or not they are revealed now.
	masked int
	table  datatable.Model[layerRow]
}

// layerColumns describes the Layers table: no sort and no filter (the engine's order is the
// history's), no activity column (nothing runs on a layer).
func layerColumns() []datatable.Column[layerRow] {
	return []datatable.Column[layerRow]{
		{Title: "Size", Sizing: datatable.SizingFixed, MinWidth: 10, Cell: func(r layerRow) string {
			if !r.layer.SizeKnown {
				return "-"
			}
			return formatBytes(r.layer.Size)
		}},
		{Title: "Created", Sizing: datatable.SizingFixed, MinWidth: 12, Cell: func(r layerRow) string { return timeAgo(r.layer.CreatedAt) }},
		{Title: "Created by", Sizing: datatable.SizingContent, MinWidth: 20, Flex: 1, Cell: func(r layerRow) string { return r.command }},
	}
}

// newLayersLevel is the level opened on img, loading, sized for the viewport.
func newLayersLevel(img docker.Image, gen uint64, width, height int) layersLevel {
	t := datatable.New(datatable.Config[layerRow]{Columns: layerColumns(), SortColumn: -1})
	t.Resize(width, max(height-1, 1))
	return layersLevel{open: true, gen: gen, id: img.ID, name: layersName(img), loading: true, table: t}
}

// layersName is how the title calls an image: repository:tag, or its short ID when it has
// no tag. It comes from the engine, so it goes through Printable.
func layersName(img docker.Image) string {
	if name := img.Name(); name != "" && name != "<none>" {
		return sharedcomponents.Printable(name)
	}
	return sharedcomponents.Printable(shortID(img.ID))
}

// rebuild makes the rows from the layers read, masked unless revealed.
func (l *layersLevel) rebuild(matcher *secretenv.Matcher) {
	rows := make([]layerRow, len(l.layers))
	l.masked = 0
	for i, layer := range l.layers {
		command, hidden := maskLayerCommand(layer.CreatedBy, matcher)
		l.masked += hidden
		if l.revealed {
			command = layer.CreatedBy
		}
		rows[i] = layerRow{layer: layer, command: sharedcomponents.Printable(command)}
	}
	l.table.SetItems(rows)
}

// total is the sum of the sizes that were read, and whether every one was.
func (l *layersLevel) total() (sum int64, complete bool) {
	complete = true
	for _, layer := range l.layers {
		if layer.SizeKnown {
			sum += layer.Size
		} else {
			complete = false
		}
	}
	return sum, complete
}

// status is the footer line of the level, derived on every frame (Rule 128): a state, so no
// timer. Once loaded it always says that the masking can miss secrets and what m does.
func (l *layersLevel) status() sharedcomponents.Status {
	switch {
	case l.loading:
		return sharedcomponents.Status{Text: "Loading layers...", Activity: true}
	case l.failed:
		return sharedcomponents.Status{Text: "Could not read the layers — check logs", Level: sharedcomponents.LevelError}
	case len(l.layers) == 0:
		return sharedcomponents.Status{Text: "0 layers"}
	}
	noun := "layers"
	if len(l.layers) == 1 {
		noun = "layer"
	}
	sum, complete := l.total()
	size := formatBytes(sum)
	if !complete {
		size += "+" // a size the engine did not give is not counted: the total is a floor
	}
	text := fmt.Sprintf("%d %s · %s · ", len(l.layers), noun, size)
	if l.revealed {
		return sharedcomponents.Status{Text: text + "values revealed, m masks them again"}
	}
	return sharedcomponents.Status{Text: text + "masking can miss secrets, m reveals them"}
}

// layersMaskAvailability says whether `m` has something to do: reveal what is masked, or
// mask again what was revealed (Rule 130, one computation for the header and the handler).
func (m Model) layersMaskAvailability() shortcut.Availability {
	l := m.layers
	switch {
	case l.loading:
		return shortcut.Unavailable(reasonLayersLoading)
	case l.failed:
		return shortcut.Unavailable(reasonLayersFailed)
	case l.masked == 0 && !l.revealed:
		return shortcut.Unavailable(reasonNothingMasked)
	}
	return shortcut.Availability{}
}

// layersOpen reports whether → has an image to open the layers of: a row, and a local image
// behind it (the placeholder row of a pull has no ID to read a history by).
func (m Model) layersOpen() shortcut.Availability { return m.imageLocal() }

// sensitiveMatcher is the context's classification of variable names. A bad entry of
// containers.sensitive_env never lowers the masking: the matcher it comes with still
// carries the defaults and the valid entries.
func (m Model) sensitiveMatcher() *secretenv.Matcher {
	if m.config == nil {
		return nil // the default patterns
	}
	matcher, err := m.config.Containers.SensitiveEnvMatcher()
	if err != nil {
		log.Printf("WARN [oci/layers] %v", err)
	}
	return matcher
}

// openLayers opens the Layers level on the selected image. Update asks the engine nothing:
// the level shows at once, loading, and the command reads the history.
func (m Model) openLayers() (tea.Model, tea.Cmd) {
	if open := m.layersOpen(); !open.Enabled() {
		return m, m.footer.Warn(open.Reason)
	}
	img := m.getSelectedImage()
	m.layersGen++
	m.layers = newLayersLevel(*img, m.layersGen, m.width, m.height)
	m.footer.Clear()
	return m, readLayersCmd(m.layersGen, img.ID)
}

// closeLayers leaves the level: what was read and the revealed state go with it.
func (m Model) closeLayers() Model {
	m.layers = layersLevel{}
	m.footer.Clear()
	return m
}

// readLayersCmd reads the history of one image, once. It copies what it needs and returns a
// message: only Update changes the model (Rule 110).
func readLayersCmd(gen uint64, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), layersReadTimeout)
		defer cancel()
		layers, err := docker.ImageHistoryContext(ctx, id)
		return ImageLayersMsg{Gen: gen, ID: id, Layers: layers, Err: err}
	}
}

// handleImageLayers takes the answer of the read, if its level is still the one on screen.
func (m Model) handleImageLayers(msg ImageLayersMsg) (tea.Model, tea.Cmd) {
	if !m.layers.open || msg.Gen != m.layers.gen {
		return m, nil
	}
	m.layers.loading = false
	if msg.Err != nil {
		m.layers.failed = true
		// Never the engine's own line: it may repeat the instruction it could not read, and
		// the instruction may hold a secret. The classified unavailability has a redacted cause.
		logged := msg.Err.Error()
		text := "Failed to read the layers — check logs"
		if sentence, ok := docker.UnavailableMessage(msg.Err); ok {
			logged, text = docker.LogText(msg.Err), sentence
		}
		log.Printf("ERROR [oci/layers] read the history of an image: %s", logged)
		return m, m.footer.Error(text)
	}
	m.layers.layers = msg.Layers
	m.layers.rebuild(m.sensitiveMatcher())
	return m, nil
}

// handleLayersKeyMsg handles keys while the Layers level is open. Every key of the Images
// tab that acts on an image is absent here, and navigation is the table's.
func (m Model) handleLayersKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "esc":
		return m.closeLayers(), nil
	case "tab", "shift+tab":
		return m.handleNormalKeyMsg(msg) // switchTab drops the level
	case "enter":
		return m.inspectLayersImage()
	case "m":
		if mask := m.layersMaskAvailability(); !mask.Enabled() {
			return m, m.footer.Warn(mask.Reason)
		}
		m.layers.revealed = !m.layers.revealed
		m.layers.rebuild(m.sensitiveMatcher())
		return m, nil
	}
	return m, m.layers.table.Update(msg)
}

// layerShortcuts are the keys of the level: the same five whatever its state (Rule 130), `m`
// greyed while there is nothing to reveal. `enter` is the inspect of the image, lit in every
// state: it reads the image, not the layers (OC-42).
func (m Model) layerShortcuts() shortcut.Shortcuts {
	label := "Reveal values"
	if m.layers.revealed {
		label = "Mask values"
	}
	return shortcut.Shortcuts{
		{Key: "tab", Description: "Switch tab"},
		{Key: "enter", Description: "Inspect image"},
		{Key: "←", Description: "Back to images"},
		{Key: "m", Description: label, Disabled: !m.layersMaskAvailability().Enabled()},
		{Key: "?", Description: "Help"},
	}
}

// layerTitle is the part of the title the level adds: Images › nginx:1.27 (Layers).
func (m Model) layerTitle() string {
	return "Images " + theme.IconChevronRight + " " + m.layers.name + " (Layers)"
}

// ── Masking ──────────────────────────────────────────────────────────────────

// legacyNop starts an instruction the legacy builder recorded: `/bin/sh -c #(nop)  ENV A=b`.
const legacyNop = "/bin/sh -c #(nop)"

// assignmentWord is a word that starts an assignment: NAME=...
var assignmentWord = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*=`)

// layerKind says where the assignments of a command are.
type layerKind int

const (
	layerPlain     layerKind = iota // nothing is assigned
	layerEnv                        // ENV, which may also be the legacy `ENV NAME value`
	layerArg                        // ARG
	layerBuildArgs                  // the `|N NAME=value ...` prefix of a RUN
)

// maskLayerCommand hides the value of every sensitive variable an instruction of
// `image history` assigns (ENV, ARG, the `|N NAME=value` prefix of a RUN), with the rules of
// OC-12, and returns the command and how many values it hid.
//
// What is read: `ENV` and `ARG` (with or without the legacy `/bin/sh -c #(nop)` prefix) and
// the `|N` prefix of a RUN (with or without a leading `RUN`), where exactly N assignments
// follow. A value in quotes is hidden whole. An unquoted value is hidden up to the next
// assignment, so a secret with spaces in it is hidden whole too: it fails closed, and a
// harmless word after it may go with it. The free text of a RUN (`curl -H "Authorization..."`,
// `export TOKEN=...`) is not read: the footer says the masking can miss secrets.
func maskLayerCommand(command string, matcher *secretenv.Matcher) (string, int) {
	start, kind, limit := layerAssignments(command)
	if kind == layerPlain {
		return command, 0
	}
	masked, n := maskAssignments(command[start:], kind, limit, matcher)
	return command[:start] + masked, n
}

// layerAssignments finds where the assignments of a command start, what holds them, and how
// many of them there are when the instruction says (0 for no limit).
func layerAssignments(command string) (start int, kind layerKind, limit int) {
	p := 0
	if strings.HasPrefix(command, legacyNop) {
		p = skipSpaces(command, len(legacyNop))
	}
	word, next := wordAt(command, p)
	switch strings.ToUpper(word) {
	case "ENV":
		return skipSpaces(command, next), layerEnv, 0
	case "ARG":
		return skipSpaces(command, next), layerArg, 0
	case "RUN":
		p = skipSpaces(command, next)
		word, next = wordAt(command, p)
	}
	if n, ok := buildArgCount(word); ok {
		return skipSpaces(command, next), layerBuildArgs, n
	}
	return 0, layerPlain, 0
}

// buildArgCount reads the `|N` word of a RUN that received build arguments.
func buildArgCount(word string) (int, bool) {
	if len(word) < 2 || word[0] != '|' {
		return 0, false
	}
	n := 0
	for _, c := range word[1:] {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, n > 0
}

// maskAssignments hides the sensitive values among the assignments of region. limit, when
// not zero, is how many assignments the region holds: the words after them are not read.
func maskAssignments(region string, kind layerKind, limit int, matcher *secretenv.Matcher) (string, int) {
	if kind == layerEnv {
		if out, ok := maskLegacyEnv(region, matcher); ok {
			return out, 1
		}
	}
	var out strings.Builder
	hidden, seen := 0, 0
	for i := 0; i < len(region); {
		j := skipSpaces(region, i)
		out.WriteString(region[i:j])
		i = j
		if i >= len(region) {
			break
		}
		if limit > 0 && seen >= limit {
			out.WriteString(region[i:])
			break
		}
		word, end := wordAt(region, i)
		loc := assignmentWord.FindStringIndex(word)
		if loc == nil {
			out.WriteString(word)
			i = end
			continue
		}
		seen++
		name, valueStart := word[:loc[1]-1], i+loc[1]
		valueEnd := valueEndAt(region, valueStart)
		if !matcher.Sensitive(name) {
			out.WriteString(region[i:valueEnd])
			i = valueEnd
			continue
		}
		out.WriteString(name + "=" + maskedLayerValue)
		i = extendValue(region, valueStart, valueEnd)
		hidden++
	}
	return out.String(), hidden
}

// maskLegacyEnv reads `ENV NAME value`, the form with no equal sign, whose value is the
// rest of the line.
func maskLegacyEnv(region string, matcher *secretenv.Matcher) (string, bool) {
	word, end := wordAt(region, 0)
	if word == "" || strings.Contains(word, "=") || skipSpaces(region, end) >= len(region) || !matcher.Sensitive(word) {
		return "", false
	}
	return word + " " + maskedLayerValue, true
}

// extendValue is where a hidden value ends. A value in quotes, or an empty one, ends where
// it was read. An unquoted value goes on over the words that follow, up to the next
// assignment or the shell of a RUN, so a secret with spaces in it is not left half shown.
func extendValue(region string, valueStart, valueEnd int) int {
	if valueEnd == valueStart || region[valueStart] == '"' || region[valueStart] == '\'' {
		return valueEnd
	}
	for {
		p := skipSpaces(region, valueEnd)
		if p >= len(region) {
			return valueEnd
		}
		word, end := wordAt(region, p)
		if assignmentWord.MatchString(word) || word == "/bin/sh" {
			return valueEnd
		}
		valueEnd = end
	}
}

// valueEndAt is the end of the value that starts at start: the next space outside quotes,
// a backslash keeping the character after it. A quote never closed runs to the end.
func valueEndAt(s string, start int) int {
	for i := start; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t':
			return i
		case '\\':
			i++
		case '"', '\'':
			quote := s[i]
			for i++; i < len(s) && s[i] != quote; i++ {
				if quote == '"' && s[i] == '\\' {
					i++
				}
			}
		}
	}
	return len(s)
}

// isBlank reports whether c separates words: a space or a tab (an instruction may be written
// `ENV<tab>NAME=value`).
func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// wordAt is the word that starts at i, split on spaces and tabs, and where it ends.
func wordAt(s string, i int) (string, int) {
	end := i
	for end < len(s) && !isBlank(s[end]) {
		end++
	}
	return s[i:end], end
}

// skipSpaces is the index of the first byte of s at or after i that is not a space or a tab.
func skipSpaces(s string, i int) int {
	for i < len(s) && isBlank(s[i]) {
		i++
	}
	return i
}
