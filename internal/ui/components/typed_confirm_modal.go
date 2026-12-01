package components

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// TypedParagraph is one paragraph of the body of a TypedConfirmModal. Short, when set, replaces Text once the
// height is short (step 3 of the reduction).
type TypedParagraph struct {
	Text  string
	Short string
}

// TypedConfirm is what a confirmation that asks for a word typed again says. It names no domain: the caller
// writes every sentence that does.
type TypedConfirm struct {
	Title      string           // the question, holding the expected word; wrapped, never cut
	Body       []TypedParagraph // in reading order
	FieldLabel string           // the label of the field; the state line says it in lower case
	Expected   string           // compared byte for byte with what is typed; "" never matches
	Action     string           // the label of the action button
	ActionNote string           // the state line while the action button has the focus
	CancelNote string           // the state line while Cancel has the focus
}

// TypedConfirmFocus is the stop that has the focus.
type TypedConfirmFocus int

// The stops of the modal, in reading order. The action is a stop only while the typed text matches.
const (
	TypedFocusField TypedConfirmFocus = iota
	TypedFocusAction
	TypedFocusCancel
)

const (
	typedMaxWidth     = 78  // the widest the modal gets, borders included
	typedChrome       = 6   // border (2) and horizontal margins (2 x 2)
	typedMinContent   = 20  // below this the router wraps the line: a written limit
	typedCharLimit    = 128 // what the field takes, the longest name the application accepts
	typedBorderHeight = 2
)

// TypedConfirmModal is a centered confirmation that asks for a word typed again. The action stays off until
// what is typed equals the expected word byte for byte; enter in the field only moves on to the action, so
// two distinct enters follow the typing, and no letter answers. Cancel is where the focus goes when the word
// is wrong, and esc cancels from every stop.
type TypedConfirmModal struct {
	c      TypedConfirm
	input  textinput.Model
	focus  TypedConfirmFocus
	width  int
	height int

	generation uint64 // the number the caller gave this opening; the Yes repeats it
}

// TypedConfirmModalYesMsg is sent by enter on the action button, only when the typed text matches. Generation
// is the number the caller gave the modal that answered (0 when nobody numbered it): an answer is a message,
// so one can be in flight while its modal is closed and another opened for the same word, and the caller
// tells the two apart by it.
type TypedConfirmModalYesMsg struct {
	Typed      string
	Generation uint64
}

// TypedConfirmModalNoMsg is sent by esc from any stop and by enter on Cancel.
type TypedConfirmModalNoMsg struct{}

// NewTypedConfirmModal builds the modal with the focus in the field.
func NewTypedConfirmModal(c TypedConfirm) *TypedConfirmModal {
	ti := textinput.New()
	theme.StyleTextInput(&ti)
	ti.CharLimit = typedCharLimit
	ti.KeyMap = withoutClipboard(textinput.DefaultKeyMap())
	ti.Focus()
	m := &TypedConfirmModal{c: c, input: ti}
	m.input.SetWidth(m.fieldWidth())
	return m
}

// withoutClipboard is the key map of the field with no key that reads the clipboard: ctrl+v would make the
// input fetch the clipboard of the machine itself and insert it as it is, around the trim the bracketed paste
// gets (handlePaste), which is the one way a paste reaches the field. The map is rebuilt field by field with
// the paste binding left out, so ctrl+v matches nothing.
func withoutClipboard(d textinput.KeyMap) textinput.KeyMap {
	return textinput.KeyMap{
		CharacterForward:        d.CharacterForward,
		CharacterBackward:       d.CharacterBackward,
		WordForward:             d.WordForward,
		WordBackward:            d.WordBackward,
		DeleteWordBackward:      d.DeleteWordBackward,
		DeleteWordForward:       d.DeleteWordForward,
		DeleteAfterCursor:       d.DeleteAfterCursor,
		DeleteBeforeCursor:      d.DeleteBeforeCursor,
		DeleteCharacterBackward: d.DeleteCharacterBackward,
		DeleteCharacterForward:  d.DeleteCharacterForward,
		LineStart:               d.LineStart,
		LineEnd:                 d.LineEnd,
		AcceptSuggestion:        d.AcceptSuggestion,
		NextSuggestion:          d.NextSuggestion,
		PrevSuggestion:          d.PrevSuggestion,
	}
}

// SetGeneration gives the modal the number of its opening. The component does not count: it knows nothing of
// openings, and a modal nobody numbered answers with 0.
func (m *TypedConfirmModal) SetGeneration(generation uint64) { m.generation = generation }

// SetSize gives the zone the modal is placed in: its width is at most 78, its height is what the reduction
// fits into. A zero height means no limit.
func (m *TypedConfirmModal) SetSize(width, height int) {
	m.width, m.height = width, height
	m.input.SetWidth(m.fieldWidth())
}

// Matches reports whether what is typed equals Expected, which is not empty.
func (m *TypedConfirmModal) Matches() bool {
	return m.c.Expected != "" && m.input.Value() == m.c.Expected
}

// Typed is what the field holds.
func (m *TypedConfirmModal) Typed() string { return m.input.Value() }

// Focus is the stop that has the focus.
func (m *TypedConfirmModal) Focus() TypedConfirmFocus { return m.focus }

// Chooses reports whether ← or → moves the focus from the stop it is on: the one table of the two keys, read
// by moveAside to move and by a header to light or grey its `←→` entry, so the two cannot disagree. In the
// field the arrows move the cursor of the text, never the focus; the action reaches Cancel; Cancel reaches the
// action only while the name matches (the action is a stop only then).
func (m *TypedConfirmModal) Chooses() bool {
	_, ok := m.aside("left")
	if !ok {
		_, ok = m.aside("right")
	}
	return ok
}

// aside is the table of transitions of ← and →: the stop a key leads to, and whether it leads anywhere.
func (m *TypedConfirmModal) aside(key string) (TypedConfirmFocus, bool) {
	switch {
	case key == "right" && m.focus == TypedFocusAction:
		return TypedFocusCancel, true
	case key == "left" && m.focus == TypedFocusCancel && m.Matches():
		return TypedFocusAction, true
	}
	return m.focus, false
}

// StateText is the state line without styling: the same text the modal draws above the buttons.
func (m *TypedConfirmModal) StateText() string {
	text, _ := m.state()
	return text
}

// Update handles keys, pastes and the blink of the input. A window size is not read: the caller gives the
// zone through SetSize.
func (m *TypedConfirmModal) Update(msg tea.Msg) (*TypedConfirmModal, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		return m.handlePaste(msg)
	}
	return m.toField(msg)
}

// handleKey routes a key by the stop that has the focus. The keys that move the focus and answer are the
// same everywhere; every other key is text for the field and nothing on a button.
func (m *TypedConfirmModal) handleKey(msg tea.KeyPressMsg) (*TypedConfirmModal, tea.Cmd) {
	switch msg.String() {
	case "esc":
		return m, answerNo
	case "enter":
		return m.handleEnter()
	case "tab", "shift+tab":
		return m, nil // Rule 135: tab is for tabs
	case "down":
		return m.moveDown()
	case "up":
		return m.moveUp()
	case "left", "right":
		if m.focus == TypedFocusField {
			return m.toField(msg)
		}
		return m.moveAside(msg.String())
	}
	return m.toField(msg)
}

// handleEnter never answers Yes from the field: it moves on to the action when the name matches.
func (m *TypedConfirmModal) handleEnter() (*TypedConfirmModal, tea.Cmd) {
	switch m.focus {
	case TypedFocusAction:
		if !m.Matches() {
			return m, nil
		}
		typed, generation := m.input.Value(), m.generation
		return m, func() tea.Msg { return TypedConfirmModalYesMsg{Typed: typed, Generation: generation} }
	case TypedFocusCancel:
		return m, answerNo
	}
	if m.Matches() {
		m.setFocus(TypedFocusAction)
	}
	return m, nil
}

// moveDown goes to the next stop that is active: the action only when the name matches.
func (m *TypedConfirmModal) moveDown() (*TypedConfirmModal, tea.Cmd) {
	switch m.focus {
	case TypedFocusField:
		if m.Matches() {
			m.setFocus(TypedFocusAction)
		} else {
			m.setFocus(TypedFocusCancel)
		}
	case TypedFocusAction:
		m.setFocus(TypedFocusCancel)
	}
	return m, nil
}

// moveUp goes to the previous stop that is active.
func (m *TypedConfirmModal) moveUp() (*TypedConfirmModal, tea.Cmd) {
	switch m.focus {
	case TypedFocusAction:
		m.setFocus(TypedFocusField)
	case TypedFocusCancel:
		if m.Matches() {
			m.setFocus(TypedFocusAction)
		} else {
			m.setFocus(TypedFocusField)
		}
	}
	return m, nil
}

// moveAside moves between the two buttons; Cancel stays the end of the run, and the action is reached only
// while it is active.
func (m *TypedConfirmModal) moveAside(key string) (*TypedConfirmModal, tea.Cmd) {
	if to, ok := m.aside(key); ok {
		m.setFocus(to)
	}
	return m, nil
}

// setFocus moves the focus; the input shows its cursor only while it is the stop.
func (m *TypedConfirmModal) setFocus(f TypedConfirmFocus) {
	m.focus = f
	if f == TypedFocusField {
		m.input.Focus()
		return
	}
	m.input.Blur()
}

// handlePaste puts a paste in the field, trimmed at its edges: the spaces and the line break a copied name
// brings along are not part of it. What is typed is never trimmed. A paste is text, never a key (Rule 111).
func (m *TypedConfirmModal) handlePaste(msg tea.PasteMsg) (*TypedConfirmModal, tea.Cmd) {
	if m.focus != TypedFocusField {
		return m, nil
	}
	trimmed := strings.TrimSpace(msg.Content)
	if trimmed == "" {
		return m, nil
	}
	return m.toField(tea.PasteMsg{Content: trimmed})
}

// toField hands a message to the input while it has the focus.
func (m *TypedConfirmModal) toField(msg tea.Msg) (*TypedConfirmModal, tea.Cmd) {
	if m.focus != TypedFocusField {
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func answerNo() tea.Msg { return TypedConfirmModalNoMsg{} }

// typedLevel is how the state line is drawn.
type typedLevel int

const (
	typedHelp  typedLevel = iota // the hint and the note of Cancel
	typedMatch                   // the name matches: the plain text colour, never a success green
	typedWarn                    // a refusal, or the last warning before the action
)

// state is the line above the buttons, derived from the field and the focus at every render. Its text and
// its mark carry the state; the colour only repeats it.
func (m *TypedConfirmModal) state() (string, typedLevel) {
	return typedState(m.c, m.input.Value(), m.focus)
}

// typedState is the pure rule of the state line, in the order of its seven states.
func typedState(c TypedConfirm, typed string, focus TypedConfirmFocus) (string, typedLevel) {
	label := strings.ToLower(c.FieldLabel)
	switch {
	case focus == TypedFocusAction:
		return theme.IconWarning + " " + c.ActionNote, typedWarn
	case focus == TypedFocusCancel:
		return c.CancelNote, typedHelp
	case typed == "" || (typed != c.Expected && strings.HasPrefix(c.Expected, typed)):
		return "Type the " + label + " exactly to enable " + c.Action, typedHelp
	case typed == c.Expected:
		return theme.IconOK + " The " + label + " matches — press enter to go to " + c.Action, typedMatch
	case strings.HasPrefix(strings.ToLower(c.Expected), strings.ToLower(typed)):
		return theme.IconWarning + " The " + label + " does not match — check the case", typedWarn
	case c.Expected != "" && strings.TrimSpace(typed) == c.Expected:
		return theme.IconWarning + " The " + label + " does not match — remove the spaces around it", typedWarn
	}
	return theme.IconWarning + " The " + label + " does not match", typedWarn
}

// contentWidth is the width of the lines inside the border and the margins.
func (m *TypedConfirmModal) contentWidth() int {
	w := typedMaxWidth
	if m.width > 0 {
		w = min(m.width, typedMaxWidth)
	}
	return max(w-typedChrome, typedMinContent)
}

// fieldLabel is the label with its mark: the focused field carries the circle, the others two spaces (Rule 120).
func (m *TypedConfirmModal) fieldLabel(focused bool) string {
	text := m.c.FieldLabel + " " + theme.IconChevronRight + " "
	if focused {
		return theme.KeyStyle.Render(theme.IconCircleSmall + " " + text)
	}
	return theme.Bg("  " + text)
}

// fieldWidth is the room the typed text gets: the expected word and one cell for the cursor, within what is
// left of the line after the label. The input draws its cursor one cell beyond its width, so that cell is
// kept out of the room.
func (m *TypedConfirmModal) fieldWidth() int {
	room := m.contentWidth() - ansi.StringWidth(m.fieldLabel(true)) - 1
	return max(min(ansi.StringWidth(m.c.Expected)+1, room), 1)
}

// View renders the modal. It is a pure function of the size and the state: when the zone is short it gives
// up height in five steps, in order, until it fits (see layout).
func (m *TypedConfirmModal) View() string {
	cw := m.contentWidth()
	lines := m.fit(cw)
	block := strings.Join(lines, "\n")
	return lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Foreground(theme.ColorText).
		Border(lipgloss.NormalBorder()).
		BorderForeground(theme.ColorError).
		BorderBackground(theme.ColorBackground).
		Padding(0, 2).
		Render(block)
}

// typedLayout is what the reduction changes: the margins above the title and under the buttons, the blank
// lines between the parts, the short texts, the blank line before the field, and how many paragraphs are
// kept.
type typedLayout struct {
	margins, blanks, short, gap bool
	keep                        int
}

// fit draws the lines of the modal with the least reduction that fits the zone. The steps, each one
// cumulative: (1) the vertical margins, (2) the blank lines after the title, between the paragraphs and
// before the buttons, (3) the short text of each paragraph that has one, (4) the blank line before the field,
// (5) the paragraphs, from the last one, behind a line that says how many lines are hidden. The border, the
// title, the field, the state line and the buttons are never given up.
func (m *TypedConfirmModal) fit(cw int) []string {
	l := typedLayout{margins: true, blanks: true, gap: true, keep: len(m.c.Body)}
	fits := func(lines []string) bool { return m.height <= 0 || len(lines)+typedBorderHeight <= m.height }
	lines := m.draw(cw, l)
	for _, step := range []func(*typedLayout){
		func(l *typedLayout) { l.margins = false },
		func(l *typedLayout) { l.blanks = false },
		func(l *typedLayout) { l.short = true },
		func(l *typedLayout) { l.gap = false },
	} {
		if fits(lines) {
			return lines
		}
		step(&l)
		lines = m.draw(cw, l)
	}
	for !fits(lines) && l.keep > 0 {
		l.keep--
		lines = m.draw(cw, l)
	}
	return lines
}

// draw builds the lines inside the border for a layout, each one painted on the width of the content.
func (m *TypedConfirmModal) draw(cw int, l typedLayout) []string {
	blank := theme.EmptyLineBg(cw)
	text := lipgloss.NewStyle().Background(theme.ColorBackground).Foreground(theme.ColorText)
	var lines []string
	add := func(style lipgloss.Style, s string) {
		for _, row := range strings.Split(ansi.Wrap(s, cw, ""), "\n") {
			lines = append(lines, theme.PadWithBg(style.Render(row), cw))
		}
	}
	if l.margins {
		lines = append(lines, blank)
	}
	add(theme.TitleStyle, m.c.Title)
	if l.blanks {
		lines = append(lines, blank)
	}
	hidden := 0
	for i, p := range m.c.Body {
		body := p.Text
		if l.short && p.Short != "" {
			body = p.Short
		}
		if i >= l.keep {
			hidden += strings.Count(ansi.Wrap(body, cw, ""), "\n") + 1
			continue
		}
		if i > 0 && l.blanks {
			lines = append(lines, blank)
		}
		add(text, body)
	}
	if hidden > 0 {
		add(theme.HelpStyle, hiddenSentence(hidden))
	}
	if l.gap {
		lines = append(lines, blank)
	}
	lines = append(lines, theme.PadWithBg(m.fieldLine(), cw), m.stateLine(cw))
	if l.blanks {
		lines = append(lines, blank)
	}
	lines = append(lines, theme.PadWithBg(m.buttons(), cw))
	if l.margins {
		lines = append(lines, blank)
	}
	return lines
}

// hiddenSentence says how many lines the reduction gave up.
func hiddenSentence(n int) string {
	if n == 1 {
		return "1 line hidden — enlarge the terminal to read it"
	}
	return strconv.Itoa(n) + " lines hidden — enlarge the terminal to read them"
}

// fieldLine is the label and the typed text.
func (m *TypedConfirmModal) fieldLine() string {
	return m.fieldLabel(m.focus == TypedFocusField) + m.input.View()
}

// stateLine draws the state on one line, in the style of its level: the help colour for the hint and the note
// of Cancel, the plain text colour for a match, the warning colour for a refusal. The mark in the text is
// what says it; the colour repeats it.
func (m *TypedConfirmModal) stateLine(width int) string {
	text, level := m.state()
	style := theme.HelpStyle
	switch level {
	case typedMatch:
		style = lipgloss.NewStyle().Background(theme.ColorBackground).Foreground(theme.ColorText)
	case typedWarn:
		style = LevelWarning.Style().Background(theme.ColorBackground)
	}
	return theme.PadWithBg(style.Render(ansi.Truncate(text, width, "…")), width)
}

// buttons draws the action, off while the name does not match and never focusable then, and Cancel.
func (m *TypedConfirmModal) buttons() string {
	action := theme.RenderButton(m.c.Action, false, "disabled")
	if m.Matches() {
		action = theme.RenderButton(m.c.Action, m.focus == TypedFocusAction, "danger")
	}
	cancel := theme.RenderButton("Cancel", m.focus == TypedFocusCancel, "primary")
	return action + theme.Bg("  ") + cancel
}
