package workspaces

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/fileicon"
	"github.com/anthnel/devdesk/internal/ui/fuzzy"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The column widths, defaultColumns and calculateColumns used to live here.
// calculateColumns clamped Modified at 15 *after* handing it the remainder, so
// the columns overflowed the viewport by up to 34 at narrow widths — the shape
// datatable's TestTheWorkspacesLayoutFitsANarrowTerminal was written against.
// The widths are in columns.go now and the arithmetic is the solver's.

// View is the Bubble Tea v2 face of Render: the content only. The terminal
// state (alternate screen, colours) belongs to whoever owns the program.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the view
func (m Model) Render() string {
	// Mode input - show input form overlay
	if m.mode == ModeAdding && m.input != nil {
		return lipgloss.Place(
			m.width, m.height,
			lipgloss.Center, lipgloss.Center,
			m.input.View(),
			lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
		)
	}

	// Mode confirm - show confirm modal overlay
	if m.mode == ModeConfirmingDelete && m.confirmModal != nil {
		return lipgloss.Place(
			m.width, m.height,
			lipgloss.Center, lipgloss.Center,
			m.confirmModal.View(),
			lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
		)
	}

	// Mode scan-all - show the option modal overlay
	if m.mode == ModeConfirmingScanAll && m.scanAllModal != nil {
		return lipgloss.Place(
			m.width, m.height,
			lipgloss.Center, lipgloss.Center,
			m.scanAllModal.View(),
			lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
		)
	}

	// Mode renaming - show rename input overlay
	if m.mode == ModeRenaming && m.input != nil {
		return lipgloss.Place(
			m.width, m.height,
			lipgloss.Center, lipgloss.Center,
			m.input.View(),
			lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)),
		)
	}

	// Mode fuzzy-finding - the ranked results are the whole viewport (a list
	// needs real space, per Rule 112), while the query itself lives in the
	// footer's bar slot — RenderFooter, same frame the "/" filter and the
	// viewer's own "g" (go to line) use.
	if m.mode == ModeFuzzyFinding && m.fuzzyFinder != nil {
		return m.fuzzyFinder.View()
	}

	// Content style with left padding (for non-table states only)
	contentStyle := lipgloss.NewStyle().Background(theme.ColorBackground).PaddingLeft(1)

	// Normal mode
	if m.error != "" {
		errorStyle := lipgloss.NewStyle().Background(theme.ColorBackground).Foreground(theme.ColorError)
		return contentStyle.Render(errorStyle.Render(theme.IconError + " Error: " + m.error))
	}

	return m.renderTable()
}

// renderTable renders the table content
func (m Model) renderTable() string {
	return m.table.View()
}

// GetFooterHeight returns the footer height for this view (Rule 124).
func (m Model) GetFooterHeight() int {
	switch m.mode {
	case ModeSelecting:
		return 3 // tab bar + empty line + info line (mirrors RenderFooter in ModeSelecting)
	case ModeFuzzyFinding:
		return fuzzy.FooterHeight
	case ModeNormal:
		if len(m.table.Items()) > 0 && m.error == "" {
			// filter bar (when visible) + breadcrumb tab bar + empty line + info line
			return 3 + m.table.FilterBar().ExtraHeight()
		}
	}
	return 2 // empty line + info line
}

// RenderFooter returns the footer content rendered below the viewport (Rule 124).
func (m Model) RenderFooter(width int) string {
	if m.mode == ModeSelecting {
		infoLine := m.footer.View(width, sharedcomponents.Status{Text: m.selectionMessage})
		return m.renderTabBar() + "\n" + theme.EmptyLineBg(width) + "\n" + infoLine
	}
	if m.mode == ModeFuzzyFinding && m.fuzzyFinder != nil {
		return m.fuzzyFinder.RenderFooter(width, &m.footer)
	}
	if m.mode == ModeNormal && len(m.table.Items()) > 0 && m.error == "" {
		var parts []string
		if bar := m.table.FilterBar(); bar.IsVisible() {
			parts = append(parts, bar.View())
		}
		parts = append(parts, m.renderTabBar(), theme.EmptyLineBg(width), m.renderInfoLine(width))
		return strings.Join(parts, "\n")
	}
	// An empty listing, or one that failed to load, still gets its info line:
	// Rule 124 budgets one whatever it holds, and this branch used to render a
	// second blank line instead — so a footer message posted here was
	// swallowed. That is exactly where a refusal lands (Y on an empty listing
	// has nothing to copy), and a refusal nobody can read is worse than none.
	return theme.EmptyLineBg(width) + "\n" + m.renderInfoLine(width)
}

// renderInfoLine is the footer's one line of state.
//
// A sync's progress is read from the run rather than from footerInfo because a
// batch outlives the three seconds a footer message gets: a line set when the
// first repository started would clear while the tenth was still fetching. An
// error still wins over it — it is the thing that needs answering.
func (m Model) renderInfoLine(width int) string {
	return m.footer.View(width, m.status())
}

// status is the derived footer line: the selected row's own sentence (what it
// is doing, or the failure it remembers), then the batch progress. A row with a
// running or queued detail has a dot that already moves, so the footer spinner is dropped.
func (m Model) status() sharedcomponents.Status {
	st := sharedcomponents.Status{Text: m.jobsStatusLine()}
	moving := false
	if row, ok := m.table.Selected(); ok {
		a := m.rowActivity(row.Entry)
		st.Detail = a.Detail
		moving = a.State == indicator.Running || a.State == indicator.Queued
	}
	// Only a detail whose dot moves replaces the dot; a failed row's is fixed.
	st.Activity = m.anyWorking() && (!moving || st.Detail.IsZero())
	return st
}

// renderTabBar renders the breadcrumb tab bar at the bottom of the viewport
func (m Model) renderTabBar() string {
	tabs := []theme.TabItem{{Label: theme.IconHome + " home"}}

	// Add navigation stack entries as tabs
	for _, path := range m.navigationStack {
		tabs = append(tabs, theme.TabItem{Label: theme.IconDirectory + " " + pathBaseName(path)})
	}

	// Add current directory as last tab (if not at root)
	if m.currentPath != "" {
		tabs = append(tabs, theme.TabItem{Label: theme.IconDirectory + " " + pathBaseName(m.currentPath)})
	}

	return theme.RenderTrail(tabs, m.width)
}

// pathBaseName returns the last component of a filesystem path.
//
// It splits with filepath, not on "/". The paths here are the ones os.ReadDir
// and filepath.Join produced, so on Windows they are separated by backslashes —
// and a split on "/" alone found nothing to cut, leaving the breadcrumb reading
// `󰉋 C:\Users\anthoni\workspaces\anthnell  󰉋 C:\Users\anthoni\workspaces\anthnell\devsecops`
// instead of `󰉋 anthnell  󰉋 devsecops`. Three tabs of that overflow the line
// and say less than one word each would.
func pathBaseName(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

// The Git Status markers follow starship's git_status module, the convention a
// prompt user already reads without a legend. They are plain single-width
// characters rather than Nerd Font glyphs: the cell is split in two colours at
// a rune index (branchCut), which only holds when every character is one cell
// wide, and a count glued to a double-width glyph was the hardest part of the
// old cell to read.
const (
	gitMarkModified   = "!"
	gitMarkUntracked  = "?"
	gitMarkAhead      = "⇡"
	gitMarkBehind     = "⇣"
	gitMarkDiverged   = "⇕"
	gitMarkNoUpstream = "⊘"
)

// gitBranchMaxRunes bounds the branch part of the Git Status cell. The column
// sizes to its content, so a single `feature/JIRA-1234-rewrite-the-whole-thing`
// would otherwise widen it for every row — and a cap on the column would cut
// the markers instead, which are the part worth reading.
const gitBranchMaxRunes = 24

// displayBranch shortens a branch past gitBranchMaxRunes, keeping its start:
// that is where the prefix (feature/, fix/) and the ticket number usually are.
func displayBranch(branch string) string {
	runes := []rune(branch)
	if len(runes) <= gitBranchMaxRunes {
		return branch
	}
	return string(runes[:gitBranchMaxRunes-1]) + "…"
}

// formatGitStatus renders the Git Status cell: the branch, then its markers —
// `main !3 ?2 ⇡1`, `main ⇕⇡2⇣5`, `feature ⊘`.
//
// No branch glyph: the leftmost column already shows the repository one, and a
// second copy on the same row only pushed the name further right.
func formatGitStatus(entry Entry) string {
	if entry.GitBranch == "" {
		return ""
	}
	branch := displayBranch(entry.GitBranch)
	if markers := gitMarkers(entry); markers != "" {
		return branch + " " + markers
	}
	return branch
}

// gitMarkers is the part of the cell after the branch, in starship's order:
// the working tree first, then where the branch stands against its upstream.
func gitMarkers(entry Entry) string {
	var parts []string
	if entry.GitModified > 0 {
		parts = append(parts, gitMarkModified+strconv.Itoa(entry.GitModified))
	}
	if entry.GitUntracked > 0 {
		parts = append(parts, gitMarkUntracked+strconv.Itoa(entry.GitUntracked))
	}
	switch {
	case entry.GitNoUpstream:
		// Before the counts would have read 0 anyway: with no upstream there is
		// nothing to compare against, which is not the same as being level.
		parts = append(parts, gitMarkNoUpstream)
	case entry.GitUnpushed > 0 && entry.GitUnpulled > 0:
		// The one state F refuses on for the branch's sake rather than the
		// tree's, so it gets a mark of its own and not just two arrows.
		parts = append(parts, fmt.Sprintf("%s%s%d%s%d", gitMarkDiverged,
			gitMarkAhead, entry.GitUnpushed, gitMarkBehind, entry.GitUnpulled))
	case entry.GitUnpushed > 0:
		parts = append(parts, gitMarkAhead+strconv.Itoa(entry.GitUnpushed))
	case entry.GitUnpulled > 0:
		parts = append(parts, gitMarkBehind+strconv.Itoa(entry.GitUnpulled))
	}
	return strings.Join(parts, " ")
}

// entryIcon is the glyph in the leftmost column: what this row *is*.
//
// It replaced a Type column that showed a *project* type — detectProjectType
// looked for go.mod or package.json and answered "this is a Go project", which
// is a different question and was judged not worth a column of its own.
//
// Three genres, and the first is the one that earns the column. Half the keys
// in this view act on IsGitRepo — S, F, A, D, enter — and Rule 130 shows or
// hides them accordingly, so the user watched the shortcuts change with nothing
// on the row saying why. Git Status betrays a repository only when it has a
// readable branch: one in detached HEAD, one that is empty, one git refuses to
// read all showed an empty cell and looked like any other directory.
//
// A directory holding *nested* repositories still reads as a plain directory.
// S, F and A act on it too, so a fourth glyph would be defensible; three is
// what was asked for, and the row already has no other way to say it either.
func entryIcon(entry Entry) string {
	switch {
	case entry.IsGitRepo:
		return theme.IconGitBranch
	case entry.IsDir:
		return theme.IconDirectory
	default:
		return fileicon.For(entry.Name)
	}
}

// entryIconRole colours the glyph above, and it splits the listing exactly
// where the row's *actions* split (availability.go): a repository can be
// scanned, synced and opened on its forge; a directory can be entered; a file
// can be read and nothing else.
//
// It is deliberately three roles and not one per file type. A per-language
// tint is what eza does, and it would be decoration here: what changes between
// two rows of this table is which shortcuts are lit, and `.go` versus `.rs`
// changes none of them. The colour says what the row *is for*.
func entryIconRole(entry Entry) theme.IconRole {
	switch {
	case entry.IsGitRepo:
		// The same role the explorer paints a forge repository with. One
		// colour for a repository across the three views that list one.
		return theme.IconRoleRepository
	case entry.IsDir:
		return theme.IconRoleDirectory
	default:
		return theme.IconRoleFile
	}
}

// formatScanColumns returns the SENSITIVE, C, H, M, L, SCANNED column values for an entry.
// For git repos: looks up the scan cache directly.
// For directories: aggregates sub-repo scan entries.
func (m *Model) formatScanColumns(entry Entry) (sensitive secretsCell, misc misconfigCell, c, h, med, l, scanned string) {
	dash := "-"
	empty := ""
	none := secretsCell{}
	unscanned := secretsCell{Text: dash}
	// A row with no verdict at all: the same three cases the Secrets column
	// spells with `none` and `unscanned`, one column over.
	noMisc := misconfigCell{}
	unscannedMisc := misconfigCell{Text: dash}

	if entry.IsGitRepo {
		if m.runningKind(jobs.KindScan, entry.Path) {
			return none, unscannedMisc, dash, dash, dash, dash, scanningText
		}
		scanEntry, ok := m.scanCache[entry.Path]
		if !ok {
			return unscanned, unscannedMisc, dash, dash, dash, dash, dash
		}
		return secretsFor(theme.SecretsVerdict(scanEntry.Sensitive, true)),
			misconfigFor(scanEntry.Misconfig, true),
			fmt.Sprintf("%d", scanEntry.Critical),
			fmt.Sprintf("%d", scanEntry.High),
			fmt.Sprintf("%d", scanEntry.Medium),
			fmt.Sprintf("%d", scanEntry.Low),
			theme.IconPending + " " + timeAgo(scanEntry.ScannedAt)
	}

	// Files are not scannable — return empty columns
	if !entry.IsDir {
		return none, noMisc, empty, empty, empty, empty, empty
	}

	// Directory: aggregate sub-repos
	if len(entry.SubRepoPaths) == 0 {
		return secretsFor(theme.SecretsUnknown), noMisc, empty, empty, empty, empty, empty
	}

	// Count how many sub-repos are currently scanning
	scanningCount := 0
	for _, repoPath := range entry.SubRepoPaths {
		if m.runningKind(jobs.KindScan, repoPath) {
			scanningCount++
		}
	}

	var scannedEntries []cache.WorkspaceScanEntry
	for _, repoPath := range entry.SubRepoPaths {
		if e, ok := m.scanCache[repoPath]; ok {
			scannedEntries = append(scannedEntries, e)
		}
	}

	if scanningCount == 0 && len(scannedEntries) == 0 {
		return unscanned, unscannedMisc, empty, empty, empty, empty, dash
	}
	// A directory with a scan running under it spins, and stops counting.
	//
	// It used to print "3/12" while the batch ran, incremented once per
	// repository — a counter in a six-cell column, at the far right of a row
	// the user is not looking at, for a batch whose progress belongs in the
	// footer. Worse, it was the same cell that says how much of the tree has
	// *ever* been scanned, so the two readings were indistinguishable: 3/12
	// meant "nine left to go" or "nine nobody has scanned", depending on
	// something the cell did not say.
	//
	// Now N/M means one thing — settled coverage — and the batch reports in the
	// footer, where a batch belongs (D9).
	if scanningCount > 0 {
		return none, unscannedMisc, dash, dash, dash, dash, scanningText
	}

	totalC, totalH, totalM, totalL := 0, 0, 0, 0
	verdicts := make([]theme.SecretsState, 0, len(scannedEntries))
	// Misconfigurations add up the way the severity counters do, so a directory
	// carries a real total rather than the nothing the CI grade shows there —
	// the worst of three letters is not a grade, the sum of three counts is a
	// count. `miscKnown` is whether any of them was read at all; without it a
	// directory whose repositories were all scanned with the category off would
	// print a 0 that nobody measured.
	totalMisc, miscKnown, miscPartial := 0, false, false
	worst := scan.SeverityUnknown
	for _, e := range scannedEntries {
		totalC += e.Critical
		totalH += e.High
		totalM += e.Medium
		totalL += e.Low
		verdicts = append(verdicts, theme.SecretsVerdict(e.Sensitive, true))
		if e.Misconfig == nil {
			// One repository nobody read makes the directory's total partial,
			// for the same reason an unrendered chart does.
			miscPartial = true
			continue
		}
		miscKnown = true
		totalMisc += e.Misconfig.Count
		miscPartial = miscPartial || e.Misconfig.Unrendered > 0
		worst = scan.WorseSeverity(worst, e.Misconfig.Worst)
	}

	scannedCount := len(scannedEntries)
	totalCount := len(entry.SubRepoPaths)
	scanned = theme.IconDirectory + " " + fmt.Sprintf("%d/%d", scannedCount, totalCount)

	// The directory only carries the scanned repositories: the ones that are
	// not enter the verdict through the count below, not through a verdict
	// of their own.
	if scannedCount < totalCount {
		verdicts = append(verdicts, theme.SecretsUnknown)
		miscPartial = true
	}

	miscState := theme.MisconfigVerdict(miscKnown, true, totalMisc)
	return secretsFor(foldSecrets(verdicts)),
		misconfigCell{
			Text:  theme.MisconfigCell(miscState, totalMisc, miscPartial),
			State: miscState,
			Worst: string(worst),
		},
		fmt.Sprintf("%d", totalC),
		fmt.Sprintf("%d", totalH),
		fmt.Sprintf("%d", totalM),
		fmt.Sprintf("%d", totalL),
		scanned
}

// ciCellFor is the CI grade of one row.
//
// **Only a repository is graded.** A directory aggregates its sub-repositories
// for the severity counters, because counts add up; letters do not — the worst
// of three grades is not the grade of anything, and an average is arithmetic on
// a scale that has none. So a directory shows nothing rather than a number
// nobody could act on.
//
// A repository whose remote is not this context's forge is *unavailable* rather
// than *never scanned*: a dash means "not yet", and this one never will be from
// here (§3.42). The two absences are told apart by the state, never by the
// printed cell.
func (m *Model) ciCellFor(entry Entry) ciCell {
	if !entry.IsGitRepo {
		return ciCell{State: theme.CIScoreUnavailable}
	}
	// GitRemoteURL, not GitRemote: the latter is the display path the Remote
	// column shows (`anthnel/devdesk`), which carries no host at all — a test
	// caught it reading every repository as ungradeable.
	gradeable := git.SameHost(entry.GitRemoteURL, m.config.Forge.URL)
	scanEntry, scanned := m.scanCache[entry.Path]
	if !scanned {
		return ciCell{State: theme.CIScoreVerdict(nil, false, gradeable)}
	}
	return ciCell{
		State: theme.CIScoreVerdict(scanEntry.CIScore, true, gradeable),
		Score: scanEntry.CIScore,
	}
}

// secretsCell is the Secrets column's two halves: what it prints, and the
// verdict that colours it.
//
// The two are not derived from one another. The text has cases the verdict
// does not — a dash for a repository never scanned, nothing at all for a
// file, nothing either during a scan — and those three color the same way,
// dim, because they all say "no verdict".
type secretsCell struct {
	Text  string
	State theme.SecretsState
}

// secretsFor is the cell of a target that has a verdict. Plain text
// (Rule 122): the color goes through Style.
func secretsFor(state theme.SecretsState) secretsCell {
	return secretsCell{Text: theme.SecretsIcon(state), State: state}
}

// misconfigFor is the cell of a target that has a summary — nil included, which
// is the state "nobody looked". Plain text (Rule 122): the colour goes through
// Style.
func misconfigFor(sum *scan.MisconfigSummary, scanned bool) misconfigCell {
	state := theme.MisconfigVerdict(sum != nil, scanned, sum.Total())
	return misconfigCell{
		Text:  theme.MisconfigCell(state, sum.Total(), sum.UnrenderedCount() > 0),
		State: state,
		Worst: sum.WorstSeverity(),
	}
}

// foldSecrets is the verdict a directory row carries for the repositories under
// it. A found secret outranks everything; a repository nobody looked at
// outranks "clean", because a parent cannot be more certain than what is
// unknown about its children.
func foldSecrets(states []theme.SecretsState) theme.SecretsState {
	out := theme.SecretsClean
	if len(states) == 0 {
		return theme.SecretsUnknown
	}
	for _, state := range states {
		switch state {
		case theme.SecretsFound:
			return theme.SecretsFound
		case theme.SecretsUnknown:
			out = theme.SecretsUnknown
		}
	}
	return out
}

// timeAgo is a local alias for theme.TimeAgo (Rule 127).
func timeAgo(t time.Time) string { return theme.TimeAgo(t) }

// HeaderView interface implementation

func (m Model) GetShortcuts() shortcut.Shortcuts {
	// Mode input
	if m.mode == ModeAdding {
		return []shortcut.Shortcut{
			{Key: "enter", Description: "Create"},
			{Key: "esc", Description: "Cancel"},
		}
	}

	// Mode renaming
	if m.mode == ModeRenaming {
		return []shortcut.Shortcut{
			{Key: "enter", Description: "Rename"},
			{Key: "esc", Description: "Cancel"},
		}
	}

	// Mode confirm
	if m.mode == ModeConfirmingDelete {
		return []shortcut.Shortcut{
			{Key: "y/n", Description: "Confirm"},
			{Key: "esc", Description: "Cancel"},
		}
	}

	// Selection mode
	if m.mode == ModeSelecting {
		return []shortcut.Shortcut{
			{Key: "←→", Description: "Open/Back"},
			{Key: "enter", Description: "Select"},
			{Key: "esc", Description: "Back/Cancel"},
		}
	}

	// Fuzzy-finding mode
	if m.mode == ModeFuzzyFinding {
		shortcuts := []shortcut.Shortcut{
			{Key: "enter", Description: "Jump to directory"},
			{Key: "esc", Description: "Cancel"},
		}
		if m.fuzzyFinder != nil {
			shortcuts = append(shortcuts, m.fuzzyFinder.ModeShortcut())
		}
		return shortcuts
	}

	// Normal mode — every action of this mode is listed, in one order, and the
	// ones that do not apply to the current row are greyed out (Rule 130).
	//
	// The key sequence is therefore the same on every row: this column is read
	// out of the corner of the eye, and one that re-orders itself as the cursor
	// moves cannot be. What varies is Disabled, plus enter's wording — it opens
	// a file in the viewer and a scanned repository's findings, which are two
	// actions that cannot both apply.
	a := m.actions()

	enterDescription := "Scan details"
	if entry, ok := m.selectedEntry(); ok && !entry.IsDir {
		enterDescription = "View file"
	}

	return []shortcut.Shortcut{
		{Key: "←→", Description: "Open/Back"},
		{Key: "enter", Description: enterDescription, Disabled: !a.Enter.Enabled()},
		{Key: keymap.Terminal, Description: "Terminal"},
		{Key: keymap.IDE, Description: "IDE"},
		{Key: keymap.Web, Description: "Browser", Disabled: !a.Web.Enabled()},
		{Key: keymap.Scan, Description: "Scan", Disabled: !a.Scan.Enabled()},
		{Key: keymap.Fetch, Description: "Sync", Disabled: !a.Sync.Enabled()},
		{Key: keymap.ScanAll, Description: "Scan all", Disabled: !a.All.Enabled()},
		{Key: keymap.New, Description: "New directory"},
		{Key: keymap.Copy, Description: "Copy path", Disabled: !a.Copy.Enabled()},
		{Key: keymap.Jump, Description: "Git view", Disabled: !a.Git.Enabled()},
		{Key: keymap.Rename, Description: "Rename", Disabled: !a.Rename.Enabled()},
		{Key: keymap.Delete, Description: "Delete", Disabled: !a.Delete.Enabled()},
		{Key: "ctrl+r", Description: "Refresh"},
		{Key: "/", Description: "Search"},
		{Key: "g", Description: "Fuzzy find"},
		{Key: "?", Description: "Help"},
	}
}

func (m Model) GetTitle() string {
	return theme.IconWorkspace + " Workspaces"
}

func (m Model) GetIcon() string {
	return ""
}

// GetHeaderInfo returns the key-value info for the header: the context, the
// browsed directory, and the row count — what an empty table used to say in
// its own body (Rule 139) lives here instead.
func (m Model) GetHeaderInfo(context string) []shortcut.HeaderInfo {
	dir := "~"
	if m.currentPath != "" {
		dir = pathBaseName(m.currentPath)
	}
	return []shortcut.HeaderInfo{
		{Key: "Context", Value: context, Style: theme.HeaderValueStyle},
		{Key: "Directory", Value: dir, Style: theme.HeaderValueStyle},
		{Key: "Items", Value: strconv.Itoa(len(m.table.Items())), Style: theme.HeaderValueStyle},
	}
}

// GetHelpContent returns the Workspaces view's help content
func (m Model) GetHelpContent() help.Content {
	return help.Content{
		Title:       "Workspaces",
		Description: "A drill-down file browser for your local working directories. Workspaces are folders within the configured directory (" + m.config.App.WorkspacesDir + "). Navigate into directories with → and go back with ←. Tabs at the bottom show your current path.",
		KeyBindings: []help.KeyBinding{
			{Key: "↑ / ↓", Description: "Move the selection"},
			{Key: "→", Description: "Enter selected directory"},
			{Key: "←", Description: "Go to parent directory"},
			{Key: "Esc", Description: "Go to parent directory"},
			{Key: "enter", Description: "Open a file in the viewer, or view scan details for a scanned git repo"},
			{Key: keymap.New, Description: "Create a new directory (at current level)"},
			{Key: keymap.Rename, Description: "Rename the selected entry (mv)"},
			{Key: keymap.Delete, Description: "Delete the selected entry (with confirmation). A large tree takes seconds: the row shows the running indicator and the word \"deleting\" in the Git Status column meanwhile, and every action on it — a second D included — is refused until it finishes"},
			{Key: keymap.Terminal, Description: "Open a terminal at the selected directory. In place (suspends the TUI) or in a new window, per app.terminal_new_window — the window variant is not supported on WSL"},
			{Key: keymap.IDE, Description: "Open in configured IDE"},
			{Key: keymap.Web, Description: "Open git repo remote URL in the default web browser"},
			{Key: keymap.Scan, Description: "Launch a security scan on the selected directory (or all sub-repos for non-git dirs)"},
			{Key: keymap.Fetch, Description: "Sync the selected git repo (or all sub-repos for non-git dirs): fetch, then fast-forward"},
			{Key: keymap.Copy, Description: "Copy the selected entry's absolute path to the system clipboard — a directory or a file alike. It needs a selected row and has no fallback to the browsed directory, so it is offered only when there is one"},
			{Key: keymap.Jump, Description: "Open the git view on the selected git repo: its commits, its changes, its branches and its stash. It is greyed on a row that is not a git repo and when git is missing or older than 2.32; Esc there comes back to this row"},
			{Key: keymap.ScanAll, Description: "Scan every git repo in the current view. The confirmation carries a checkbox to purge the cached results first — unchecked, only what has never been scanned is scanned"},
			{Key: "ctrl+r", Description: "Refresh the list"},
			{Key: "/", Description: "Filter the list by name, git remote or tag"},
			{Key: "g", Description: "Fuzzy find a directory anywhere under the workspaces root"},
			{Key: "tab", Description: "Switch the g prompt between fuzzy and exact matching (while it is open)"},
			{Key: "ctrl+p", Description: "Open command mode"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			indicator.Legend(),
			{
				Title: "Terminal",
				Body:  "Press T to open a terminal at the selected directory. What that means is a setting, not a second key: with app.terminal_new_window off (the default) the shell opens in place and the TUI suspends until you exit it; with it on, a separate terminal window is launched — auto-detected from the environment, or set app.terminal_command yourself. The window variant has nothing to open under WSL or through SSH, which is why it is a setting and off there.",
			},
			{
				Title: "Hidden files",
				Body:  "Entries whose name starts with a dot are left out by default. Set app.show_hidden_files in the configuration view (:config, app tab) to list them. There is no key for it here: the setting governs both what this view lists and the nested-repo discovery behind S, F and A, so with it on, a scan of a directory reaches repositories vendored under .venv or .terraform too.",
			},
			{
				Title: "Navigation",
				Body:  "The browser uses a drill-down model. Press → on a directory to see its contents. Press ← to go back. Tabs at the bottom show your current path.",
			},
			{
				Title: "Fuzzy find",
				Body:  "Press g to jump straight to a directory anywhere under the workspaces root, without drilling down level by level. Type at least 3 characters to search; move through the ranked results with ↑↓ and press Enter to land in that directory's parent listing with it selected, or Esc to cancel. Press tab to switch between fuzzy and exact matching: exact keeps only the paths that contain what you typed, literally, ignoring case; the next prompt starts in fuzzy again. The search covers directories only — not files — and does not descend into a git repository's own contents, mirroring how S, F and A discover nested repositories.",
			},
			{
				Title: "Git Status",
				Body: "Git repositories show their branch followed by starship-style markers: " +
					gitMarkModified + "N modified files, " + gitMarkUntracked + "N untracked files, " +
					gitMarkAhead + "N commits to push, " + gitMarkBehind + "N commits to pull, " +
					gitMarkDiverged + gitMarkAhead + "N" + gitMarkBehind + "M diverged (both at once — F will not fast-forward it), and " +
					gitMarkNoUpstream + " for a branch with no upstream. The markers turn orange when F would refuse the repository: uncommitted changes, or a diverged branch. The " + gitMarkBehind + " count comes from the local remote-tracking ref, so it is only as fresh as the last fetch — press F to bring it up to date.",
			},
			{
				Title: "Sync",
				Body:  "Press F on a git repo to fetch its remote and fast-forward the current branch. On a non-git directory, F syncs every nested git repo. Sync never merges, rebases, stashes or pushes: a repository with uncommitted changes, with local commits the remote does not have, or on a detached HEAD is fetched and then left exactly as it was, and the footer says which one it was and why. The fetch happens either way, so a repository it declines still ends up showing how far behind it really is. It writes its branches only under refs/remotes/<remote>/, moves no tag and deletes no reference: a tag the remote rewrote keeps the value it has here, and the remote-tracking branch of a branch the remote deleted stays, even when your own configuration asks git to prune, and a remote.<name>.fetch refspec of the repository cannot make it overwrite another branch or a tag. The git view's F is the same fetch and fast-forward; the git view refuses before fetching a dirty or diverged branch (this F fetches first and then leaves it as it was), audits the repository's configuration and has no forge token. Reading a repository and syncing it run no program the repository names: none of its hooks (a git-lfs post-merge hook included), its file system monitor, its filter drivers on a status, or the programs of its own configuration. Your own credential helper and ssh command are used. The forge token goes only to a remote of the forge's own origin (scheme, host and port), and not when the repository's own configuration rewrites that URL (url.<base>.insteadOf) or shapes the connection (a proxy, a name resolved elsewhere, a certificate store, a verification turned off, a header or a cookie): the repository is then fetched without it and the footer says so. What is not covered: a filter driver the repository defines (git-lfs after a local install) still runs when the fast-forward checks files out, the filters of your own configuration run on a clone, and a fetch refspec the repository sets (remote.<name>.fetch) is ignored by this fetch, which brings every branch of the remote and not only the ones the refspec lists.",
			},
			{
				Title: "Open in Browser",
				Body:  "Press W on a git repo to open its remote URL in the default web browser. The Remote column shows the path (without the server hostname); W opens the full URL.",
			},
			{
				Title: "CI Score",
				Body:  "With scan.enable_ci_score on, a CI column shows the grade plumber gave the repository's pipeline configuration: A to E. It is graded only when its remote is this context's forge — a repository hosted elsewhere shows an empty cell rather than a dash, because a dash means \"not scanned yet\" and this one never will be from here. A dash is a repository nobody has scanned; a question mark is a run that could not collect everything, and the CI tab of the results says which. A directory shows nothing: counts add up across nested repositories, letters do not.",
			},
			{
				Title: "Misconfigurations",
				Body:  "With the Misconfiguration category on (:config, scan tab), a CFG column shows how many misconfigurations the scan found — Trivy's rules over Dockerfiles, Terraform, Kubernetes manifests and the rest, plus kubeconform's schema validation. One column rather than four: it is coloured by the worst severity among them, because a misconfiguration backlog is read whole rather than severity by severity. A dash is a target no misconfiguration stage read, which is not the same as a zero, and a question mark after the count says the count is partial — a Helm chart or Kustomize overlay nothing could render (install helm and kustomize to close that), or, on a directory, a repository under it that nobody has scanned. A \"0?\" is the one worth stopping on: nothing was found because nothing was read.",
			},
			{
				Title: "Security Scan",
				Body:  "Press S on a git repo to scan it. On a non-git directory, S scans all nested git repos in parallel. Press A to scan every repo in the current view — its confirmation carries a checkbox to purge the cached results first, and without it only the never-scanned repos are scanned. Scans run in parallel using up to half the available CPU cores. Results are saved to disk; the table shows CVE counts (C/H/M/L), a Secrets indicator, a CFG count of misconfigurations, and the scan timestamp.",
			},
			{
				Title: "View Scan Details",
				Body:  "Press Enter on a git repo that has been scanned to open the Security view in detail mode, showing all findings from the cached scan result.",
			},
			{
				Title: "Viewing files",
				Body: "Press Enter on a file to open it read-only in the viewer. A .json or .xml opens on a navigable tree — → expands a node, ← collapses it, f shows the raw text instead — and everything else opens as text. " +
					"c turns syntax coloring on and off, w wraps long lines, / searches, ctrl+r re-reads the file from disk, and Esc comes back here with the cursor where you left it. " +
					"A file over 5 MB or one that is not text is refused, and the footer says which; a malformed JSON or XML is not refused — it opens as text with a note, because it is the file you need to look at.",
			},
		},
	}
}
