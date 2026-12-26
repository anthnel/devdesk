package gitview

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// maxNameCells cuts the folder name of the repository in the title and the header, so a long one
// never widens the title line of the frame (Rule 116).
const maxNameCells = 40

// GetTitle names the view and the repository it shows. The folder name is untrusted text.
func (m Model) GetTitle() string {
	title := theme.IconGitBranch + " Git"
	if m.name != "" {
		title += " " + theme.IconChevronRight + " " + theme.TruncateWidth(m.name, maxNameCells)
	}
	return title
}

// GetIcon returns the view icon. The title carries it, as everywhere else.
func (m Model) GetIcon() string { return "" }

// GetHeaderInfo says which repository and branch this is, the upstream it tracks and how far it
// is from it (`⇡n ⇣m`), and how many rows the level on screen holds, the filter included. The
// entries are always there, with a dash until the first read answers: a header that moves is
// unreadable.
func (m Model) GetHeaderInfo(_ string) []shortcut.HeaderInfo {
	t := m.tracking()
	count := m.countLabel()
	keys := []string{"Repository", "Branch", "Upstream", "Tracking", count}
	return []shortcut.HeaderInfo{
		{Key: "Repository", Value: theme.TruncateWidth(m.name, maxNameCells), Style: theme.HeaderValueStyle},
		m.branchInfo(keys),
		{Key: "Upstream", Value: t.upstreamLabel(), Style: theme.HeaderValueStyle},
		{Key: "Tracking", Value: t.countsLabel(), Style: theme.HeaderValueStyle},
		{Key: count, Value: strconv.Itoa(m.visibleRows()), Style: theme.HeaderValueStyle},
	}
}

// branchLabel is the branch HEAD is on, in words that tell the unusual states apart.
func (m Model) branchLabel() string {
	switch {
	case !m.haveHead || m.repoFail != nil:
		return "-"
	case m.facts.Head.Detached:
		return "(detached)"
	case m.facts.Head.Unborn:
		return components.Printable(m.facts.Head.Branch) + " (no commits)"
	}
	return components.Printable(m.facts.Head.Branch)
}

func (m Model) countLabel() string {
	if m.onFiles() {
		return "Files"
	}
	switch m.level {
	case keymap.GitChanges:
		return "Changes"
	case keymap.GitBranches:
		return "References"
	case keymap.GitStash:
		return "Stashes"
	}
	return "Commits"
}

func (m Model) visibleRows() int {
	if m.onFiles() {
		return m.files.shown()
	}
	switch m.level {
	case keymap.GitChanges:
		n := len(m.changes.Visible())
		if n > 0 && m.changes.Visible()[0].all {
			n-- // `All changes` is not a change
		}
		return n
	case keymap.GitBranches:
		return len(m.branches.Visible())
	case keymap.GitStash:
		return len(m.stashes.Visible())
	}
	return len(m.graph.Visible())
}

// GetShortcuts returns the header's shortcut column (Rules 130, 137, 138). The keys are the same
// at every level and in every state; only the greying and the name of the action change.
func (m Model) GetShortcuts() shortcut.Shortcuts {
	if m.push != nil || m.stageAll != nil || m.switchConfirm != nil || m.deleteConfirm != nil || m.pruneConfirm != nil || m.stashConfirm != nil || m.stashDrop != nil || m.stashPop != nil || m.commitAsk != nil {
		return pushShortcuts()
	}
	if m.branchForm != nil {
		return m.branchFormShortcuts()
	}
	if m.commitForm != nil {
		return m.commitFormShortcuts()
	}
	a := m.availability()
	w := m.actionWords()
	return shortcut.Shortcuts{
		{Key: "enter", Description: w.enter, Disabled: !a.Enter.Enabled()},
		{Key: keymap.New, Description: w.create, Disabled: !a.New.Enabled()},
		{Key: keymap.Delete, Description: w.remove, Disabled: !a.Delete.Enabled()},
		{Key: keymap.Space, Description: m.spaceWord(), Disabled: !a.Space.Enabled()},
		{Key: keymap.Fetch, Description: "Fetch", Disabled: !a.Fetch.Enabled()},
		{Key: keymap.Publish, Description: "Publish", Disabled: !a.Publish.Enabled()},
		{Key: keymap.Prune, Description: "Prune", Disabled: !a.Prune.Enabled()},
		{Key: keymap.Pager, Description: "Hook output", Disabled: !a.HookOutput.Enabled()},
		{Key: "tab", Description: "Next level"},
		{Key: "/", Description: "Filter"},
		{Key: "ctrl+r", Description: "Refresh"},
		{Key: "esc", Description: "Go back"},
		{Key: "?", Description: "Help"},
	}
}

// words are the names of the actions of the keys that mean something else at each level.
type words struct{ enter, create, remove string }

func (m Model) actionWords() words {
	if m.onFiles() {
		return words{"Show diff", "Create branch", "Delete"}
	}
	switch m.level {
	case keymap.GitChanges:
		return words{"Show diff", "Commit", "Delete"}
	case keymap.GitBranches:
		return words{"Switch branch", "Create branch", "Delete branch"}
	case keymap.GitStash:
		return words{"Apply stash", "Stash changes", "Drop stash"}
	}
	return words{"Show files", "Create branch", "Delete"}
}

// GetFooterHeight budgets the footer (Rules 124, 136): the filter bar when it is visible, the tab
// row of the levels, the blank line, the line that says the state a switch git cut short left while
// there is one, and the message.
func (m Model) GetFooterHeight() int {
	return 3 + m.filterBar().ExtraHeight() + m.switchStateHeight() + m.keptHeight() + len(m.hookEffects) + m.hookOutputHeight()
}

// RenderFooter renders the lines below the viewport (Rule 124): the filter bar, the tab row
// (Rule 123), the blank line, the state of a switch that was cut short (a derived line of its own,
// above the message so that it stays on screen while the message is there and after it expired) and
// the message line.
func (m Model) RenderFooter(width int) string {
	var parts []string
	if bar := m.filterBar(); bar.IsVisible() {
		parts = append(parts, bar.View())
	}
	parts = append(parts, m.renderTabs(width), theme.EmptyLineBg(width))
	if line, ok := m.switchStateLine(width); ok {
		parts = append(parts, line)
	}
	if line, ok := m.keptLine(width); ok {
		parts = append(parts, line)
	}
	parts = append(parts, m.hookEffectLines(width)...)
	if line, ok := m.hookOutputLine(width); ok {
		parts = append(parts, line)
	}
	parts = append(parts, m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// renderTabs is the row of the four levels, the one on screen highlighted.
func (m Model) renderTabs(width int) string {
	var tabs []theme.TabItem
	for _, l := range keymap.GitLevels() {
		tabs = append(tabs, theme.TabItem{Label: string(l)})
	}
	return theme.PadWithBg(theme.Bg(" ")+theme.RenderTabs(tabs, levelIndex(m.level)), width)
}

// View is the Bubble Tea v2 face of Render: the content only.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the table of the level on screen, always (Rule 139): loading, a repository that
// cannot be read and a filter with no match are the footer's and the header's to say, never the
// body's.
func (m Model) Render() string {
	if m.push != nil {
		return m.renderPush()
	}
	if m.stageAll != nil {
		return m.renderStageAll()
	}
	if m.switchConfirm != nil {
		return m.renderSwitch()
	}
	if m.deleteConfirm != nil {
		return m.renderDelete()
	}
	if m.pruneConfirm != nil {
		return m.renderPrune()
	}
	if m.stashConfirm != nil {
		return m.renderStashConfirm()
	}
	if m.stashDrop != nil {
		return m.renderStashDrop()
	}
	if m.stashPop != nil {
		return m.renderStashPop()
	}
	if m.branchForm != nil {
		return m.renderBranchForm()
	}
	if m.commitAsk != nil {
		return m.renderCommitAsk()
	}
	if m.commitForm != nil {
		return m.renderCommitForm()
	}
	if m.onFiles() {
		return m.files.table.View()
	}
	switch m.level {
	case keymap.GitChanges:
		return m.changes.View()
	case keymap.GitBranches:
		return m.branches.View()
	case keymap.GitStash:
		return m.stashes.View()
	}
	return m.graph.View()
}
