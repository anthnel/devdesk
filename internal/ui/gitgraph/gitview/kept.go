package gitview

import (
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// A write may leave a sentence that stays on a line of the footer of its own once its message has expired (GG-29):
// the commit a deleted branch was on, which is what a user needs to get it back. The line is derived at every
// render, so it has no timer (Rules 110, 128); the write gives its text with Write.Keep, the result carries it and
// the view holds it in Model.kept, until another write that ran replaces it or the repository is read again.

// takeKept keeps what a write that ran left. A write that did not run (refused by the check, cancelled) says
// nothing of the picture the kept sentence describes and leaves it; one that ran replaces it, so a failure, which
// keeps nothing, clears it.
func (m *Model) takeKept(msg GitOpResultMsg) {
	if msg.ran && (msg.Outcome == OutcomeDone || msg.Outcome == OutcomeFailed) {
		m.kept = msg.kept
	}
}

// keptLine is the kept line of the footer, when a sentence is kept. The line is reserved for as long as something is
// kept, so that the table does not lose a row when the message expires: while the message is that very sentence the
// sentence is not said twice and the line is a blank one in its place.
func (m Model) keptLine(width int) (string, bool) {
	switch {
	case m.kept == "":
		return "", false
	case m.footer.Text() == m.kept:
		return theme.EmptyLineBg(width), true
	}
	var line components.FooterMessage
	return line.View(width, components.Status{Text: m.kept}), true
}

// keptHeight is the line the kept sentence takes in the footer, for the router's budget (Rule 124): one for as long
// as a sentence is kept, whether it is drawn or not.
func (m Model) keptHeight() int {
	if m.kept != "" {
		return 1
	}
	return 0
}
