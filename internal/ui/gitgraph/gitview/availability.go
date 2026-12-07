package gitview

import (
	"strings"

	"github.com/anthnel/devdesk/internal/git"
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
// The diff of `enter` and `F` are delivered so far; the other actions end in reasonNotYet. A story
// that delivers one makes its function return the zero Availability where the action applies and keeps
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
		Fetch:   m.fetchAvailability(),
		Publish: m.publishAvailability(),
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

// syncPreconditions is what F and Z share: both need a branch with commits and an upstream. It
// reports the reason, and whether there is one.
func (m Model) syncPreconditions() (shortcut.Availability, bool) {
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability(), true
	case m.unborn():
		return gitgraph.ReasonNoCommit.Availability(), true
	case m.detached():
		return gitgraph.ReasonHeadDetached.Availability(), true
	}
	if t := m.tracking(); t.Known && (t.Upstream == "" || t.Gone) {
		return gitgraph.ReasonNoUpstream.Availability(), true
	}
	return shortcut.Availability{}, false
}

// fetchAvailability is F: the fetch of the remote of the upstream and the fast-forward. Beyond what it
// shares with Z, it is greyed when that remote cannot be fetched by name (the upstream is a local
// branch, or the name the configuration gives is not one a command may take: git.ValidRemoteName; or
// the references did not tell it, or the upstream is not under the remote's own name, which the fetch
// does not refresh), on a platform that does not write (D211), and, from what the view displays, on a
// work tree with changes and on a branch with commits on both sides of its upstream: the keys of the
// table are greyed for what is known before the press, and the footer says the reason with the files or
// the branches when the key is pressed (Rule 130; one computation for the header, the key and the
// check of startWrite). Not knowing the remote or the status yet is not knowing it is a no.
func (m Model) fetchAvailability() shortcut.Availability {
	if a, ok := m.syncPreconditions(); ok {
		return a
	}
	t := m.tracking()
	switch {
	case t.RemoteKnown && t.Remote == ".":
		return gitgraph.RemoteNotFetchable(gitgraph.WhyUpstreamLocal).Availability()
	case t.RemoteKnown && !git.ValidRemoteName(t.Remote):
		return gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteNameNotValid).Availability()
	case t.RemoteKnown && !strings.HasPrefix(t.Upstream, t.Remote+"/"):
		return gitgraph.RemoteNotFetchable(gitgraph.WhyUpstreamElsewhere).Availability()
	case t.Known && !t.RemoteKnown && m.haveHead && m.pending&partRefs == 0:
		// the references have answered (or failed) and the branch is not in them: the status
		// header names the upstream and not its remote, so the remote will not be known
		return gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteUnknown).Availability()
	}
	if a, ok := m.writesRefusal(); ok {
		return a
	}
	if r, refused := fetchRefusal(m); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// publishAvailability is Z: no story has delivered it, so it ends where every write does.
func (m Model) publishAvailability() shortcut.Availability {
	if a, ok := m.syncPreconditions(); ok {
		return a
	}
	return m.writeEnd()
}
