package viewer

import (
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/diffview"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/viewer"
)

// display is how the document is shown.
//
// One axis, and `f` is the only thing that moves along it: the document as it
// is, against the one derived view its kind has. A kind has at most one — a tree
// when it is Structured, a rendered form when it is Renderable — so the toggle
// stays binary at every moment even though there are three values here.
//
// "Plain text" is still not one of them. It is this pane with the colour off,
// and giving it a display of its own would make one screen reachable two ways —
// the shape §3.9 removed from the secret backend and the deleted `:theme`
// command took with it.
type display int

const (
	displayTree display = iota
	displayText
	displayRendered
)

// Model is the document viewer.
type Model struct {
	config *config.Config
	width  int
	height int

	// source is where the document came from, and it is kept rather than
	// discarded after the first read: reload, follow and the timestamps toggle
	// are all questions for the origin, not for the bytes.
	source viewer.Source
	// pending is the source `a` asked for while its first reading is on its way: it replaces source when
	// that reading succeeds and is dropped when it does not.
	pending viewer.Source
	doc     viewer.Document
	// notes are what an Annotated source said about its last reading: a state of
	// the document, shown in the footer for as long as it is open.
	notes []string
	// loading is set while the document is being read. The load is reported in
	// the footer with the shared activity dot, so the pane keeps whatever it
	// was already showing.
	loading bool

	display   display
	highlight bool
	wrap      bool
	// diffLayout is the layout of a diff: by the width unless `d` chose one. It lasts for as long
	// as the viewer does and is saved nowhere.
	diffLayout diffLayout
	minLevel   viewer.Level
	// showLineNumbers draws the gutter. Off by default: it spends width on
	// every line of the pane to answer a question most readings never ask.
	showLineNumbers bool
	// caseSensitive is the mode the `/` filter runs in. Nothing reads it but
	// the one call to viewer.MatchRanges, which answers both which lines
	// survive and which spans are highlighted — a second reading of this flag
	// could only be a way for those two to disagree.
	caseSensitive bool
	// showTimestamps is tracked here rather than asked of the source:
	// WithTimestamps returns a new source instead of mutating one, so nothing is
	// shared with a command already in flight (Rule 110), and there is therefore
	// nothing to read the flag back off.
	showTimestamps bool

	// following re-reads the source on its own clock, into this pane. It
	// replaced a `docker logs -f` run through tea.ExecProcess, which could only
	// be left with ctrl+c — killing the application and handing the terminal
	// back in the child's mode.
	following bool
	// raw is what the source last returned, kept only for a Maskable source:
	// the document is built from what raw is shown as, and `m` shows it the
	// other way without reading the source again. It is in memory and nowhere
	// else, and it is never drawn, searched or copied while masked.
	raw []byte
	// revealed is the state `m` toggles. Zero is masked, so a viewer that is
	// opened again, or one that never heard of `m`, starts hidden. It lives in
	// this model alone: no configuration or cache file carries it (OC-13).
	revealed bool
	// masked is how many values the current document has hidden.
	masked int
	// followGen invalidates a tick loop the user has already stopped.
	//
	// tea.Tick blocks for its whole interval, so a tick scheduled before `F`
	// turned following off still arrives after it; turning follow back on before
	// that one lands would leave two loops running and double the read rate for
	// the life of the view. A stale tick is the one that fails to match this.
	followGen int

	// The tree half.
	tree      datatable.Model[treeRow]
	collapsed map[int]bool

	// The text half. lines is the document cut into token spans; it is rebuilt
	// when the document loads and when `c` toggles, never per frame.
	lines        []docLine
	textViewport viewport.Model
	bar          components.FilterBar
	matchedLines int

	// rowOfLine is where each document line landed in the rendered pane, by
	// line number. It is the only thing that knows: a row is not a line once a
	// filter has dropped some and a wrap has split others, and `g` needs the
	// answer after both. Rebuilt with the pane, so it never describes an older
	// one.
	rowOfLine map[int]int
	// docOfRow is the line of the document at the top of each row of the pane, the other way
	// round: it is what keeps the reader on the same line when the layout of a diff changes.
	docOfRow []int
	// diff is the unified text of a diff laid out in aligned rows, read once per document. It
	// does not depend on the width; the layout that does is drawn from it (diff.go).
	diff *diffview.Doc
	// pane is what each row of a diff is, nil for any other document; rows are drawn from it as
	// they come on screen.
	pane *diffPane
	// side is how many cells of the text of a diff are scrolled off on the left.
	side int
	// fold is the headers of a diff that are not drawn, settled when the document is parsed.
	fold folding
	// longCell, longFull and lineCapped are diffview.Doc.Longest, read once per document.
	longCell, longFull int
	lineCapped         bool

	// The go-to-line prompt. It takes the filter bar's slot for as long as it
	// is open — see RenderFooter — so the footer's height does not change when
	// it opens over an active search.
	gotoInput  textinput.Model
	gotoActive bool

	// OriginView is where esc returns to. The router sets it from whatever view
	// asked for the document.
	OriginView command.ViewType

	footer components.FooterMessage
}

// New builds an empty viewer.
//
// It exists so the router can create the view like any other — the contract test
// builds every view and asks it for a title and its shortcuts. On screen it says
// there is nothing open, which is the truth and is only ever reached by opening
// the view without a document.
func New(cfg *config.Config) Model {
	gi := textinput.New()
	theme.StyleTextInput(&gi)
	// A line number and nothing else: the field refuses anything but digits, so
	// the parse below it cannot be handed something it has to explain.
	gi.CharLimit = gotoDigitLimit
	gi.Validate = digitsOnly

	return Model{
		config:       cfg,
		highlight:    true,
		collapsed:    make(map[int]bool),
		tree:         datatable.New(datatable.Config[treeRow]{Columns: treeColumns(), SortColumn: -1}),
		textViewport: viewport.New(),
		bar:          components.NewFilterBar(),
		gotoInput:    gi,
		rowOfLine:    make(map[int]int),
		display:      displayText,
	}
}

// NewWithSource builds a viewer that will load this source when it starts.
func NewWithSource(cfg *config.Config, source viewer.Source) Model {
	m := New(cfg)
	m.source = source
	m.loading = true
	return m
}

// Name is what the header calls the document.
func (m Model) Name() string {
	if m.doc.Name != "" {
		return m.doc.Name
	}
	if m.source != nil {
		return m.source.Name()
	}
	return ""
}

// hasDocument reports whether anything has been loaded. Most of the keys and
// every shortcut but esc are conditional on it (Rule 130).
func (m Model) hasDocument() bool {
	return m.doc.Name != "" || m.doc.Text != ""
}

// structured reports whether the tree display is available at all.
func (m Model) structured() bool {
	return m.doc.Kind.Structured() && m.doc.Root != nil
}

// renderable reports whether the rendered display is available at all.
func (m Model) renderable() bool {
	return m.doc.Kind.Renderable()
}

// derived is the display this document has besides its own text, and whether it
// has one at all.
//
// One function so that `f`, the opening display and the shortcuts all read the
// same answer. Three call sites deciding it with their own switch is how a view
// ends up offering a display it will then refuse to show (Rule 130).
func (m Model) derived() (display, bool) {
	switch {
	case m.structured():
		return displayTree, true
	case m.renderable():
		return displayRendered, true
	default:
		return displayText, false
	}
}

// isLog reports whether the verbosity filter applies.
func (m Model) isLog() bool { return m.doc.Kind == viewer.KindLog }

// applyDocument installs a freshly parsed document and settles every piece of
// state that depends on it.
//
// One function rather than a handful of assignments at the call sites: a
// document arrives from a first load, from a reload and from a timestamps
// toggle, and a display left pointing at a tree that the new document does not
// have would render an empty pane with nothing to say why.
//
// It returns the footer message's expiry timer, which the caller must pass on:
// a message set without one never clears (Rule 128).
func (m *Model) applyDocument(doc viewer.Document) tea.Cmd {
	m.doc = doc
	m.loading = false
	m.collapsed = make(map[int]bool)

	// A document opens on its derived display when it has one, which is what
	// the request asked for: a .json opens as json, a .xml as xml, a .md as the
	// document it is meant to read as. `f` is there for the source.
	m.display, _ = m.derived()

	// The spans come after the display, not before: a rendered document is a
	// different token stream from its source, so which one to build is the
	// display's answer to give.
	m.lines = buildLines(doc, m.highlight, m.display == displayRendered)
	m.parseDiff()

	// A verbosity filter left over from a previous document would hide lines of
	// this one for a reason the user set on something else.
	if !m.isLog() {
		m.minLevel = viewer.LevelUnknown
	}
	m.syncFilterTokens()

	m.rebuildTree()
	m.tree.GotoTop()
	m.rebuildText()

	// A followed document lands at the bottom, where the new lines are. Every
	// other arrival lands at the top: a first load, a reload and a timestamps
	// toggle are all "here is the document", and the document starts at line
	// one. Following is the one case where the interesting end is the other one,
	// and a re-read that jumped back to the top every two seconds would make the
	// pane unusable for exactly what it was turned on for.
	if m.following {
		m.scroll(scrollBottom)
	} else {
		m.scroll(scrollTop)
	}

	// A warning, not an error: nothing failed, the document simply cannot be
	// shown the way its name asked for.
	if doc.ParseErr != nil {
		return m.footer.Warn("Malformed " + doc.Name + " — showing text")
	}
	return nil
}

// reshow puts another reading of the same document on screen: same structure,
// other values. Unlike applyDocument it keeps the expansion state, the cursor and
// the scroll position, because nothing about the document's shape has changed.
func (m *Model) reshow(doc viewer.Document) {
	m.doc = doc
	m.lines = buildLines(doc, m.highlight, m.display == displayRendered)
	m.parseDiff()
	m.rebuildTree()
	m.rebuildText()
}

// toggleHighlight is `c`. It rebuilds the spans, which is the one thing that
// costs anything here — and the reason it is a key rather than something
// recomputed on every frame.
func (m *Model) toggleHighlight() {
	m.highlight = !m.highlight
	m.lines = buildLines(m.doc, m.highlight, m.display == displayRendered)
	m.numberLines()
	m.rebuildTree()
	m.rebuildText()
}

// toggleLineNumbers is `n`. The spans are untouched — the gutter is not a token
// and never enters the text a search is run against — so only the pane is
// rendered again.
func (m *Model) toggleLineNumbers() {
	m.showLineNumbers = !m.showLineNumbers
	m.rebuildText()
}

// toggleCaseSensitive is `s`. It re-filters the query already in force rather
// than asking for it again: the mode is a property of the search, not of the
// typing, and a toggle that cleared the query would make comparing the two
// readings — the whole reason to press it — a matter of retyping.
func (m *Model) toggleCaseSensitive() {
	m.caseSensitive = !m.caseSensitive
	m.syncFilterTokens()
	m.rebuildText()
}

// toggleDisplay is `f`. It does nothing for a document with no derived display,
// and the shortcut is hidden in that case rather than offered and ignored.
//
// It rebuilds the spans when it crosses the rendered boundary, because the two
// sides are not the same tokens: the rendered form is the stream with its
// markers taken out. The tree costs nothing here — it reads the parsed nodes,
// not these lines.
func (m *Model) toggleDisplay() {
	derived, ok := m.derived()
	if !ok {
		return
	}
	if m.display == derived {
		m.display = displayText
	} else {
		m.display = derived
	}

	if derived == displayRendered {
		m.lines = buildLines(m.doc, m.highlight, m.display == displayRendered)
		m.rebuildText()
		m.scroll(scrollTop)
	}
}

// maskable returns the source's masking capability, if it has one.
func (m Model) maskable() (viewer.Maskable, bool) {
	src, ok := m.source.(viewer.Maskable)
	return src, ok
}

// maskLabels says what the masked values are called: the header key and the noun the footer
// puts before "values". An environment variable unless the source says otherwise (OC-44).
func (m Model) maskLabels() (header, noun string) {
	if src, ok := m.source.(viewer.MaskLabeled); ok {
		return src.MaskLabels()
	}
	return "Env", "environment"
}

// formatLabel is what the header prints: the kind and the display, and the
// filter when there is one.
func (m Model) formatLabel() string {
	if !m.hasDocument() {
		return "-"
	}
	label := m.doc.Kind.String()
	if m.structured() {
		if m.display == displayTree {
			return label + " · tree"
		}
		return label + " · text"
	}
	if m.renderable() {
		if m.display == displayRendered {
			return label + " · rendered"
		}
		return label + " · raw"
	}
	if m.isLog() && m.minLevel != viewer.LevelUnknown {
		return label + " · " + minLevelLabel(m.minLevel)
	}
	if src, ok := m.wholeable(); ok && src.WholeFile() {
		label += " · whole file"
	}
	if m.split() {
		return label + " · two columns"
	}
	return label
}
