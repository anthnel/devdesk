package gitview

import (
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// actionSet is what every key of the key table that is not navigation can do on the row under
// the cursor, computed once and read by both halves of the view: GetShortcuts greys the key with
// it and the handler refuses with it (Rule 130). The keys are the same at every level; what
// changes is the action each means and the reason it is greyed.
//
// Only the diff of `enter` is delivered so far; the other actions end in reasonNotYet. A story that
// delivers one makes its function return the zero Availability where the action applies and keeps
// every reason before it: the state of the repository, the cell of the table, the platform.
type actionSet struct {
	Enter   shortcut.Availability
	New     shortcut.Availability
	Delete  shortcut.Availability
	Space   shortcut.Availability
	Fetch   shortcut.Availability
	Publish shortcut.Availability
}

// availability works out what applies to the row under the cursor of the level, in this
// repository, on this machine.
func (m Model) availability() actionSet {
	return actionSet{
		Enter:   m.enterAvailability(),
		New:     m.newAvailability(),
		Delete:  m.deleteAvailability(),
		Space:   m.spaceAvailability(),
		Fetch:   m.syncAvailability(),
		Publish: m.syncAvailability(),
	}
}

// selection is the kind of the row under the cursor, and whether there is one.
type selection struct {
	target keymap.GitTarget
	has    bool
	// ref is the reference of a row of the Branches level.
	ref gitread.Ref
}

func (m Model) selection() selection {
	switch m.level {
	case keymap.GitChanges:
		row, ok := m.changes.Selected()
		if row.Area == areaStaged {
			return selection{target: keymap.GitFileStaged, has: ok}
		}
		return selection{target: keymap.GitFileToStage, has: ok}
	case keymap.GitBranches:
		row, ok := m.branches.Selected()
		s := selection{has: ok, ref: row.Ref}
		switch row.Ref.Kind {
		case gitread.RefRemote:
			s.target = keymap.GitRemoteBranch
		case gitread.RefTag:
			s.target = keymap.GitTag
		default:
			s.target = keymap.GitLocalBranch
		}
		return s
	case keymap.GitStash:
		// DevDesk has created no entry yet, so every entry is another's.
		_, ok := m.stashes.Selected()
		return selection{target: keymap.GitForeignStash, has: ok}
	}
	if m.files != nil {
		row, ok := m.files.table.Selected()
		if row.all {
			return selection{target: keymap.GitAllFiles, has: ok}
		}
		return selection{target: keymap.GitCommitFile, has: ok}
	}
	_, ok := m.graph.Selected()
	return selection{target: keymap.GitCommit, has: ok}
}

// cell is the reason the table gives for a key on the kind of row under the cursor, when the
// table greys that cell.
func (m Model) cell(key string, s selection) (shortcut.Availability, bool) {
	for _, g := range keymap.GitGreys() {
		if g.Key != key || g.Level != m.level {
			continue
		}
		if g.On != keymap.GitAny && (!s.has || g.On != s.target) {
			continue
		}
		if r, ok := gitgraph.CellRefusal(g); ok {
			return r.Availability(), true
		}
	}
	return shortcut.Availability{}, false
}

// The reasons of the state of the repository. Not knowing it yet is not knowing it is a no: until
// the first read answers, none of them applies.
func (m Model) bare() bool     { return m.haveState && m.facts.State.Bare }
func (m Model) unborn() bool   { return m.haveHead && m.facts.Head.Unborn }
func (m Model) detached() bool { return m.haveHead && m.facts.Head.Detached }

// writesRefusal is the reason a write is greyed on this platform (D211).
func (m Model) writesRefusal() (shortcut.Availability, bool) {
	if !m.haveFacts {
		return shortcut.Availability{}, false
	}
	if a := gitgraph.WritesAvailability(m.facts.GOOS, m.facts.WSL); !a.Enabled() {
		return a, true
	}
	return shortcut.Availability{}, false
}

// writeEnd is where every write of the table ends while no story delivers it: the platform, then
// the plain fact that the action is not there yet.
func (m Model) writeEnd() shortcut.Availability {
	if a, ok := m.writesRefusal(); ok {
		return a
	}
	return reasonNotYet.Availability()
}

func (m Model) noRow() shortcut.Availability { return reasonNothingSelected.Availability() }

// enterAvailability is enter: the diff at Graph and Changes, the switch or the tracking branch
// at Branches, the apply of an entry at Stash.
func (m Model) enterAvailability() shortcut.Availability {
	s := m.selection()
	if a, ok := m.cell("enter", s); ok {
		return a
	}
	if !s.has {
		return m.noRow()
	}
	switch m.level {
	case keymap.GitBranches:
		return m.switchAvailability(s)
	case keymap.GitStash:
		if m.bare() {
			return gitgraph.ReasonBareRepository.Availability()
		}
		return m.writeEnd()
	}
	return m.diffAvailability()
}

// diffAvailability is the list of the files of a commit and the diff of a commit or of a file, which
// share their reasons. Until the kind of the repository is read they are greyed. A partial clone on a git that would
// download a missing object to show it is refused with its own sentence: a read never fetches. An
// untracked file has no diff to show, so the key is greyed on it rather than lit and empty.
func (m Model) diffAvailability() shortcut.Availability {
	if !m.haveState {
		// whether a partial clone would be asked for an object is not known until the kind of repository
		// is: a read that guessed "no" could download one
		return reasonStateUnread.Availability()
	}
	if v, ok := m.gitVersion(); gitread.LazyFetchRisk(m.facts.State, versionOrZero(v, ok)) {
		return reasonDiffNeedsRemote.Availability()
	}
	if row, ok := m.changes.Selected(); ok && m.level == keymap.GitChanges && row.Area == areaUntracked {
		return reasonUntrackedNoDiff.Availability()
	}
	return shortcut.Availability{}
}

func (m Model) switchAvailability(s selection) shortcut.Availability {
	switch {
	case s.target == keymap.GitRemoteBranch:
		return reasonNotYet.Availability()
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability()
	case s.ref.Worktree != "" && !s.ref.Current:
		return gitgraph.BranchElsewhere(s.ref.Name).Availability()
	}
	return m.writeEnd()
}

// newAvailability is N: a branch at Graph and Branches, a commit at Changes, a stash at Stash.
func (m Model) newAvailability() shortcut.Availability {
	switch m.level {
	case keymap.GitChanges, keymap.GitStash:
		if m.bare() {
			return gitgraph.ReasonBareRepository.Availability()
		}
	default:
		if m.unborn() {
			return gitgraph.ReasonNoCommit.Availability()
		}
	}
	return m.writeEnd()
}

// deleteAvailability is D: a local branch at Branches, an entry of the view at Stash, nothing
// elsewhere.
func (m Model) deleteAvailability() shortcut.Availability {
	s := m.selection()
	if a, ok := m.cell(keymap.Delete, s); ok {
		return a
	}
	if (m.level == keymap.GitBranches || m.level == keymap.GitStash) && !s.has {
		return m.noRow()
	}
	return m.writeEnd()
}

// spaceAvailability is space: stage or unstage a file, at Changes only.
func (m Model) spaceAvailability() shortcut.Availability {
	s := m.selection()
	if a, ok := m.cell(keymap.Space, s); ok {
		return a
	}
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability()
	case !s.has:
		return m.noRow()
	}
	return m.writeEnd()
}

// syncAvailability is F and Z: both need a branch with commits and an upstream.
func (m Model) syncAvailability() shortcut.Availability {
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability()
	case m.unborn():
		return gitgraph.ReasonNoCommit.Availability()
	case m.detached():
		return gitgraph.ReasonHeadDetached.Availability()
	}
	if up, known := m.currentUpstream(); known && up == "" {
		return gitgraph.ReasonNoUpstream.Availability()
	}
	return m.writeEnd()
}
