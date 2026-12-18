package gitview

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// What the hooks of a commit printed is shown in the document viewer and nowhere else (GG-33a, D243): not in the footer, not
// in the journal, not in a file. The result of the commit carries it, already made safe and cut to head and tail
// (SafeOutput); the view keeps the last one that had hooks behind it (hookOutput) and the key shows it at any time. It
// opens by itself when a hook failed, the commit not made or post-commit failed, and the view is on screen (Q4 a): the user
// is looking at the failure, and the words that explain it are one screen away. Otherwise the footer says which key
// shows it, on a line of its own with no timer.
//
// The key is the vocabulary's Pager, `V`: the story asked for `L`, which is the fallback entry key of the view in ws and
// which TestOneEntryKeyAndOneFallback holds free of the view.
//
// The document is opened the way a diff is (diff.go): the view asks the router, which keeps this view while the viewer is
// on screen and enters it again on esc, and resuming says that entry reads nothing. The source holds the text, so loading
// it starts nothing and reads nothing (Rule 110).

// hookOutput is the output of the hooks of the last commit that ran some in this view, and the name the document is shown
// under. The zero value is "nothing yet": the key is greyed.
type hookOutput struct {
	name string
	text string
}

// hookOutputSource is the document: plain text, loaded from memory.
type hookOutputSource struct{ hookOutput }

var _ viewer.Source = hookOutputSource{}

func (s hookOutputSource) Name() string          { return s.name }
func (s hookOutputSource) Kind() viewer.Kind     { return viewer.KindPlain }
func (s hookOutputSource) Load() ([]byte, error) { return []byte(s.text), nil }

// hookOutputHeld says a commit of this view ran hooks that printed something.
func (m Model) hookOutputHeld() bool { return strings.TrimSpace(m.hookOut.text) != "" }

// openHookOutput is the request that makes the router show the output in the viewer.
func openHookOutput(o hookOutput) tea.Cmd {
	return func() tea.Msg { return uiviewer.OpenRequestMsg{Source: hookOutputSource{o}} }
}

// hookOutputAvailability is the key that shows the output: the level, then whether a commit left anything to show. It is
// the one reading of the header and of the key (Rule 130).
func (m Model) hookOutputAvailability() shortcut.Availability {
	if a, greyed := m.cell(keymap.Pager, selection{}); greyed {
		return a
	}
	if !m.hookOutputHeld() {
		return gitgraph.ReasonNoHookOutput.Availability()
	}
	return shortcut.Availability{}
}

// handleHookOutput is the key: it asks the router to open what the last commit's hooks printed. It reads nothing.
func (m Model) handleHookOutput(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if !a.Enabled() {
		return m.refuse(a)
	}
	m.resuming = true
	m.hookSaying = false
	return m, openHookOutput(m.hookOut)
}

// takeHookOutput keeps the output a commit with hooks printed, from its result, and returns the Cmd that opens it when
// the commit says it is to open by itself and the view is on screen. A commit with no hook announced says nothing of
// hooks (msg.outputName empty): what was held stays. One that ran hooks replaces it, with nothing when they printed
// nothing, so the key never shows the output of an older commit as if it were this one's.
func (m *Model) takeHookOutput(msg GitOpResultMsg) tea.Cmd {
	m.hookSaying = false
	if msg.outputName == "" {
		return nil
	}
	m.hookOut = hookOutput{}
	if strings.TrimSpace(msg.Output) == "" {
		return nil
	}
	m.hookOut = hookOutput{name: msg.outputName, text: msg.Output}
	if msg.outputOpens && !msg.OffScreen {
		m.resuming = true
		return openHookOutput(m.hookOut)
	}
	m.hookSaying = true
	return nil
}

// keyThatShowsTheOutput is the line of the footer that says which key shows the output, kept until the next write or the next
// press of N: a state, not an event, so it has no timer (Rules 110, 128).
func keyThatShowsTheOutput() string { return keymap.Pager + " shows the hook output" }

// hookOutputLine is that line, when it is to be shown.
func (m Model) hookOutputLine(width int) (string, bool) {
	if !m.hookSaying || !m.hookOutputHeld() {
		return "", false
	}
	var line components.FooterMessage
	return line.View(width, components.Status{Text: keyThatShowsTheOutput(), Level: components.LevelInfo}), true
}

// hookOutputHeight is the budget of that line (Rule 124).
func (m Model) hookOutputHeight() int {
	if m.hookSaying && m.hookOutputHeld() {
		return 1
	}
	return 0
}
