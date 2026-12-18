package gitview

import "github.com/anthnel/devdesk/internal/ui/components"

// What the hooks of a commit did to the staged files and to the work tree (GG-33a) is said on lines of the footer of their
// own, one for each effect, in the colour of a warning. A fact, not an event: the lines are derived at every render from
// what the result of the commit left in Model.hookEffects, so they have no timer and outlive the message that said how the
// commit ended and the reading that result starts (Rules 110, 128). They go when another write begins or the next commit
// is started with N, and Rule 124's budget is one line each (GetFooterHeight).

// hookEffectLines are the lines of the footer for the effects the last commit's hooks had.
func (m Model) hookEffectLines(width int) []string {
	lines := make([]string, 0, len(m.hookEffects))
	for _, text := range m.hookEffects {
		var line components.FooterMessage
		lines = append(lines, line.View(width, components.Status{Text: text, Level: components.LevelWarning}))
	}
	return lines
}
