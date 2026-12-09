package gitview

import "github.com/anthnel/devdesk/internal/ui/components"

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

// showsKept says whether the footer has a line of its own for the kept sentence: not while the message is that very
// sentence, which is then the line and does not say it twice.
func (m Model) showsKept() bool { return m.kept != "" && m.footer.Text() != m.kept }

// keptLine is the kept sentence as a line of the footer, when there is one to show.
func (m Model) keptLine(width int) (string, bool) {
	if !m.showsKept() {
		return "", false
	}
	var line components.FooterMessage
	return line.View(width, components.Status{Text: m.kept}), true
}

// keptHeight is the line the kept sentence takes in the footer, for the router's budget (Rule 124).
func (m Model) keptHeight() int {
	if m.showsKept() {
		return 1
	}
	return 0
}
