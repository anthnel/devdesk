package gitview

import (
	"strings"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// noteStatusSlow is what the footer says when the read of the status has run past
// statusSlowAfter. A fixed sentence: it names nothing of the repository.
const noteStatusSlow = "Reading the status is slow — run git status once in a terminal"

// status is the derived line of the footer, with no timer for its text (Rule 128). In this order: what
// the write that runs says of itself ("Fetching origin..."), the load of the level on screen while its table is empty (the dot, never a body: Rule 139), the read of
// a next page of commits (the dot, with the rows kept), why the
// repository cannot be read, why the level could not be read, what stops git from being used at all
// (a git that is absent, too old or whose version cannot be read), what the repository is, and a
// notice that blocks nothing. A message a key posted takes precedence over all of it, and expires.
//
// The load is the load of THIS level: the reads answer one by one, so a level that has its answer
// (or its rows) does not say "Reading" because another is still under way.
func (m Model) status() components.Status {
	if m.op.running() && m.op.progress != nil {
		return m.op.progress(m.op.progressNow())
	}
	if m.op.running() && m.op.label != "" {
		return components.Status{Text: m.op.label, Activity: true}
	}
	if m.lfsRead != nil {
		return components.Status{Text: noteCheckingLFS, Activity: true}
	}
	if m.deletePre != nil {
		return components.Status{Text: noteCheckingDelete(m.deletePre.target.branch), Activity: true}
	}
	if m.prunePre != nil {
		return components.Status{Text: notePruneChecking, Activity: true}
	}
	if m.switchPre != nil {
		return components.Status{Text: noteCheckingSwitch(m.switchPre.target.branch), Activity: true}
	}
	if m.trackPre != nil {
		return components.Status{Text: noteCheckingTrack(m.trackPre.line.Name), Activity: true}
	}
	if m.commitPre != nil {
		return components.Status{Text: noteCheckingIdentity, Activity: true}
	}
	if m.stashConfirm != nil && m.stashConfirm.checking {
		return components.Status{Text: noteCheckingStash, Activity: true}
	}
	if m.branchForm != nil {
		return m.branchFormStatus()
	}
	if m.commitForm != nil {
		return m.commitFormStatus()
	}
	if m.levelLoading() {
		if m.level == keymap.GitChanges && m.statusSlow {
			return components.Status{Text: noteStatusSlow, Activity: true}
		}
		return components.Status{Text: "Reading the repository...", Activity: true}
	}
	if m.onFiles() {
		if st, ok := m.files.status(); ok && m.repoFail == nil {
			return st
		}
	}
	if m.level == keymap.GitGraph && m.files == nil && m.paging.reading {
		return components.Status{Text: noteReadingMore, Activity: true}
	}
	if m.repoFail != nil {
		return m.repoFail.Status()
	}
	if r := m.levelFail[levelIndex(m.level)]; r != nil {
		st := r.Status()
		if m.levelStale(m.level) {
			st.Text = noteStale + " · " + st.Text
		}
		return st
	}
	verdict := gitgraph.Assess(m.entryFacts())
	if r, blocked := verdict.Refusal(); blocked {
		return r.Status()
	}
	text, level := m.notes()
	// the slow-status note is an Info and never takes the place of a Warn (a detached HEAD)
	if m.statusSlow && level != components.LevelWarning && (m.level == keymap.GitChanges || text == "") {
		return components.Status{Text: noteStatusSlow, Level: components.LevelInfo}
	}
	if text != "" {
		return components.Status{Text: text, Level: level}
	}
	if r, ok := verdict.Notice(); ok {
		return r.Status()
	}
	return components.Status{}
}

// noteStale says the table on screen is the last one that could be read: the read that was meant to
// refresh it failed, and the rows are kept rather than emptied (GG-10): an empty list would say the
// repository has nothing, which is a claim the view cannot make.
const noteStale = "Showing the last known state"

// levelStale reports whether a level holds rows an older read made because the read that was to
// replace them failed (the rows held, whether a filter lets them through or not). A level that never had rows shows none, and is not stale: it says why it
// could not be read. A failed page of more commits is not a stale level: the rows it keeps are
// current, only incomplete.
func (m Model) levelStale(l keymap.GitLevel) bool {
	r := m.levelFail[levelIndex(l)]
	return r != nil && r.Code == codeCannotRead && m.activeRows(l) > 0
}

// Stale reports whether any level shows the last known state instead of a fresh one.
func (m Model) Stale() bool {
	for _, l := range keymap.GitLevels() {
		if m.levelStale(l) {
			return true
		}
	}
	return false
}

// notes says what the repository is when it is not an ordinary one, and what the level does not
// show, joined in one line. The line is a Warn when HEAD is detached or when the Changes level misses
// a folder git could not read, and an Info otherwise.
func (m Model) notes() (string, components.Level) {
	var out []string
	level := components.LevelInfo
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	f := m.facts
	// a folder git could not read is a change the table may be missing (DEVDESK-1067): a Warn, and first, so that
	// the notes of the repository after it cannot push it past the 80 cells of the footer
	unreadable := m.level == keymap.GitChanges && m.statusUnreadable()
	if unreadable {
		level = components.LevelWarning
		add(m.levelNote())
	}
	if m.haveState && f.State.Bare {
		add(noteBare)
	}
	if m.haveHead && f.Head.Unborn && (!m.haveState || !f.State.Bare) {
		if m.activeRows(keymap.GitGraph) == 0 {
			add(noteNoCommits)
		} else {
			add(noteBranchNone)
		}
	}
	if m.haveHead && f.Head.Detached {
		level = components.LevelWarning
		add(m.detachedSentence())
	}
	if m.haveState && f.State.Shallow && m.level == keymap.GitGraph && m.files == nil {
		add(noteShallow)
	}
	if m.haveState && f.State.Partial {
		add(notePartial)
	}
	if m.haveState && f.State.Linked {
		add(m.linkedNote())
	}
	if !unreadable {
		add(m.levelNote())
	}
	return strings.Join(out, " · "), level
}

// linkedNote says the work tree is a linked one and, when the list of the work trees could be
// read, of which repository.
func (m Model) linkedNote() string {
	if m.facts.Main == "" {
		return "Linked worktree"
	}
	return "Linked worktree of " + gitgraph.Subject(baseName(m.facts.Main))
}

// levelNote says what the table on screen does not hold.
func (m Model) levelNote() string {
	if m.onFiles() {
		return m.files.note()
	}
	switch m.level {
	case keymap.GitChanges:
		return m.statusInfo.note()
	case keymap.GitBranches:
		return refsNote(m.refs)
	case keymap.GitStash:
		if m.stashTruncated {
			return "The list of stashes is cut short"
		}
		return ""
	}
	return m.graphNote()
}

// WantsBlink reports whether the activity dot of the footer is on screen, so the router keeps
// its animation going (Rule 128).
func (m Model) WantsBlink() bool { return m.status().Activity }

// levelLoading reports whether the level on screen is waiting for a read and has no row to show:
// that is the one case the footer says "Reading" for, with the dot. A level whose read answered
// with nothing says what the repository is instead.
func (m Model) levelLoading() bool {
	if m.onFiles() {
		return false // the list says it is being read itself (commitFiles.status)
	}
	return m.activeRows(m.level) == 0 && m.pending&m.levelParts() != 0
}

// levelParts is the reads whose answer fills the level on screen. The status waits for the kind
// of the repository, which says whether there is a status to read, so Changes waits for both.
func (m Model) levelParts() part {
	switch m.level {
	case keymap.GitChanges:
		return partFacts | partState | partStatus
	case keymap.GitBranches:
		return partFacts | partRefs
	case keymap.GitStash:
		return partFacts | partStashes
	}
	return partFacts | partCommits
}
