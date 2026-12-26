// Package gitview is the git view: the screen `J` opens from `ws` on a repository. It has four
// levels, switched with tab (Graph, Changes, Branches, Stash), and each is a table filled from
// one read of internal/gitread.
//
// The view reads and acts on nothing else. A read is a Cmd with a copy of what it needs and a
// context that ends the git processes when the view is left; every answer carries the number of
// the generation of reads it belongs to, and one that is not the current is dropped (Rule 110).
// Nothing is read on a timer: the view reads when it is entered and on ctrl+r.
//
// Every value a repository gives (a subject, a name, a path) is untrusted text and goes through
// components.Printable before it is drawn. The reasons a key is greyed or an action refused are
// the registry's (internal/ui/gitgraph); the few the registry does not hold are in reasons.go.
// No sentence of this package names the cluster tool (guard G10), and nothing here starts a
// process: git is started by gitread, which starts it through the executor.
//
// Each level has a file (level_graph.go, level_changes.go, level_branches.go, level_stash.go), so
// the stories of the levels do not touch each other. The actions of the key table are in the
// header, greyed with their reason, until their story delivers them.
package gitview

import (
	"context"
	"path/filepath"

	"github.com/anthnel/devdesk/internal/credentials"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/lanedraw"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// Model is the git view.
type Model struct {
	// reads is what the view reads a repository with: gitread in production.
	reads reader
	// repo is the absolute path of the repository, name its folder name made drawable.
	repo string
	name string
	// level is the table on screen.
	level keymap.GitLevel

	graph    datatable.Model[commitRow]
	changes  datatable.Model[changeRow]
	branches datatable.Model[refRow]
	stashes  datatable.Model[stashRow]
	footer   components.FooterMessage

	// tools is the router's detection of git, nil until it answers.
	tools *scan.Report

	// gen numbers the generation of reads whose answers are current, pending says which of its
	// reads have not answered, and cancel ends the processes of the generation.
	gen     int
	pending part
	ctx     context.Context
	cancel  context.CancelFunc

	// facts is what the reads of the generation have learned so far. haveFacts says the folder and
	// the platform are known, haveState and haveHead that the kind of repository and where HEAD
	// is are: they arrive one by one, and what an older generation read stays until its answer.
	facts      repoFacts
	haveFacts  bool
	haveState  bool
	haveHead   bool
	statusSlow bool
	// stopSlow ends the wait that says the status is slow, when the status answers first.
	stopSlow context.CancelFunc
	// repoFail is why the repository cannot be read at all, levelFail why one level could not be.
	repoFail  *gitgraph.Refusal
	levelFail [4]*gitgraph.Refusal

	// What the last read of each level says about what it does not show.
	page           pageInfo
	paging         paging
	statusInfo     statusInfo
	refs           gitread.RefList
	refsRead       bool
	stashTruncated bool
	// stashOwned is DevDesk's record of the stash entries it made, stashOwnedRead whether it has answered and
	// stashOwnedErr why it could not be read (level_stash.go).
	stashOwned     []stashmem.Entry
	stashOwnedRead bool
	stashOwnedErr  error

	// op is the write that runs, if one does (operation.go), and opOutput what the last one
	// printed, drawable.
	op       operation
	opOutput string

	// jobs is the router's last copy of the registry, every context included: the one place the
	// view asks whether `ws` or another view holds the repository (write.go). It is a copy,
	// replaced by every jobs.ChangedMsg, never a lock of the view's own.
	jobs []jobs.Run

	// push is the confirmation of Z while it is open, nil otherwise (push.go).
	push *pushConfirm
	// stageAll is the confirmation of "stage all" while it is open, nil otherwise, and stageCursor where the cursor of
	// the Changes level goes when the list is read again after a stage or an unstage (stage.go, stage_all.go).
	stageAll    *stageAllConfirm
	stageCursor *stageCursor
	// stashConfirm is the confirmation of N at the Stash level while it is open, nil otherwise (stash.go, GG-35 step 5).
	stashConfirm *stashConfirm
	// stashDrop is the confirmation of D at the Stash level while it is open, nil otherwise (stash_drop_confirm.go).
	stashDrop *stashDropConfirm
	// stashPop is the confirmation of enter at the Stash level while it is open, nil otherwise (stash_pop_confirm.go).
	stashPop *stashPopConfirm
	// lfs is what a check before a write learned of how the repository uses Git LFS (lfs.go).
	lfs lfsKnowledge
	// lfsRead is the read of how the repository uses LFS a press of Z waits for, nil when none runs (lfs.go).
	lfsRead *pushLFSRead

	// switchConfirm is the confirmation of a switch while it is open, nil otherwise, and switchPre the read of what
	// the two branches differ on a press of enter waits for, nil when none runs (switch.go).
	switchConfirm *switchConfirm
	switchPre     *switchPreRead
	// trackPre is the read the key of a tracking waits for: the refspecs of the remotes and what a switch reads
	// (GG-30, track_branch.go); nil when none runs.
	trackPre *trackRead
	// deleteConfirm is the confirmation of the deletion of a branch and deletePre the read its key waits for (GG-29,
	// delete_branch.go); kept is the sentence the last write that ran left on a line of the footer (kept.go).
	deleteConfirm *deleteConfirm
	deletePre     *deleteRead
	kept          string
	// hookEffects are what the hooks of the last commit did to the staged files and to the work tree, one line each, kept
	// until the next write or the next press of N (hook_effects.go, GG-33a).
	hookEffects []string
	// hookOut is what the hooks of the last commit that ran some printed, the document the key shows (hook_output.go,
	// GG-33a), and hookSaying says the footer is to tell which key shows it: a state with no timer, kept until the next
	// write or the next press of N.
	hookOut    hookOutput
	hookSaying bool
	// pruneConfirm is the confirmation of the prune of the merged branches and prunePre the read its key waits for (GG-29b,
	// prune_branches.go).
	pruneConfirm *pruneConfirm
	prunePre     *pruneRead
	// left is the state a switch git cut short left, said on a line of the footer for as long as it is true (switch_state.go).
	left *switchLeft

	// branchForm is the form that makes a branch while it is open, nil otherwise, and branchDraft the name a creation that
	// was refused leaves for the next form (branch_form.go).
	branchForm  *branchForm
	branchDraft string

	// commitForm is the field of a commit while it is open, nil otherwise, commitDraft the raw text a field that was closed
	// or whose commit did not happen leaves for the next one, commitAsk the question of a detached HEAD while it is open,
	// commitPre the read of the identity a press of N waits for and commitKnown what the last such read said, forgotten
	// by the next full read (commit.go, commit_form.go).
	commitForm  *commitForm
	commitDraft string
	commitAsk   *commitConfirm
	commitPre   *commitRead
	commitKnown *gitread.CommitConfig

	// files is the list of the files of a commit when it is open on the Graph level, nil otherwise.
	files *commitFiles

	// forge is where F finds the forge token, as `ws` does (DEVDESK-1030): the store and the forge URL of the
	// context, copied by the router when it builds the view. Nothing is read from the store until a fetch runs.
	forge forgeSource

	// resuming says a diff was opened in the viewer and the router will enter the view again when
	// the user comes back: that entry reads nothing, the tables are as they were left.
	resuming bool

	width, height int
	// graphCells is the most cells the lanes of the Graph level may take in a window of this
	// width (graphBudget): the drawing is made again when it changes.
	graphCells int
}

// New builds the view of the repository at repo, an absolute path. It reads nothing: the reads
// start when the view is entered. A view built with no repository (the router builds one to
// check its contract) goes back to the workspaces list as soon as it is entered.
func New(repo string) Model {
	return Model{
		reads:    gitReads,
		repo:     repo,
		name:     components.Printable(filepath.Base(repo)),
		level:    keymap.GitGraph,
		graph:    newGraphTable(),
		changes:  newChangesTable(),
		branches: newBranchesTable(),
		stashes:  newStashTable(),

		graphCells: lanedraw.MaxCells,
	}
}

// forgeSource is the secret store and the forge URL of the context the view was opened in.
type forgeSource struct {
	storage credentials.Storage
	url     string
}

// WithForgeToken gives the view the secret store and the forge URL of the context, so that F offers the
// forge token to the forge's remote as F of `ws` does (DEVDESK-1030). It reads nothing: the token is
// loaded in the Cmd of a fetch, and only for a remote on the forge's host.
func (m Model) WithForgeToken(storage credentials.Storage, forgeURL string) Model {
	m.forge = forgeSource{storage: storage, url: forgeURL}
	return m
}

// Repo is the repository the view shows.
func (m Model) Repo() string { return m.repo }

// Level is the level on screen.
func (m Model) Level() keymap.GitLevel { return m.level }

// Cancel ends the git processes of the view: the reads under way and the write that runs. The
// router calls it when it replaces or drops the view.
func (m Model) Cancel() {
	m.cancelReads()
	if m.branchForm != nil {
		m.branchForm.cancel()
	}
	if m.op.cancel != nil {
		m.op.cancel()
	}
}

// cancelReads ends the git processes of the reads of the current generation, and only those: a
// refresh replaces its reads and leaves the write that runs alone.
func (m Model) cancelReads() {
	if m.cancel != nil {
		m.cancel()
	}
}

// CancelAll ends the reads of the generation and the read of the files of a commit. The router calls it
// when it drops the view. Cancel does not end the files: a refresh starts a new generation and the files
// of a commit hash do not depend on it, so it must not take the list's read with it.
func (m Model) CancelAll() {
	m.Cancel()
	if m.files != nil {
		m.files.cancel()
	}
}

// Cancelled reports whether the reads of the current generation were ended: by a refresh that
// replaced them, by esc, or by the router dropping the view.
func (m Model) Cancelled() bool { return m.ctx != nil && m.ctx.Err() != nil }

// levelIndex is the position of a level in the tab row.
func levelIndex(l keymap.GitLevel) int {
	for i, x := range keymap.GitLevels() {
		if x == l {
			return i
		}
	}
	return 0
}

// shift is the level n places after the current one, wrapping around the row.
func (m Model) shift(n int) keymap.GitLevel {
	levels := keymap.GitLevels()
	return levels[(levelIndex(m.level)+n+len(levels))%len(levels)]
}

// numberedReadRunning reports whether a read a key started, that a confirmation or a write waits for, is running: the
// Cmd of D, of enter on a branch, of Z or of P. A second key that starts such a read is ignored until it answers or esc
// ends it, so two confirmations are never opened one over the other.
func (m Model) numberedReadRunning() bool {
	return m.lfsRead != nil || m.switchPre != nil || m.trackPre != nil || m.deletePre != nil || m.prunePre != nil || m.commitPre != nil
}

// reading reports whether a read of the current generation has not answered.
func (m Model) reading() bool { return m.pending != 0 }

// activeRows is the number of rows the table of the level holds, whether the filter lets them through or not.
func (m *Model) activeRows(l keymap.GitLevel) int {
	if l == keymap.GitGraph && m.files != nil {
		return len(m.files.table.Items())
	}
	switch l {
	case keymap.GitChanges:
		return m.changeFileCount()
	case keymap.GitBranches:
		return len(m.branches.Items())
	case keymap.GitStash:
		return len(m.stashes.Items())
	}
	return len(m.graph.Items())
}

// filterBar is the filter bar of the level on screen: each level has its own (Rule 136). It
// points into the model, so it has a pointer receiver.
func (m *Model) filterBar() *components.FilterBar {
	if m.onFiles() {
		return m.files.table.FilterBar()
	}
	switch m.level {
	case keymap.GitChanges:
		return m.changes.FilterBar()
	case keymap.GitBranches:
		return m.branches.FilterBar()
	case keymap.GitStash:
		return m.stashes.FilterBar()
	}
	return m.graph.FilterBar()
}

// InEditMode tells the router the filter has the keyboard: a letter is text, and ? and q are not
// keys of the router.
func (m Model) InEditMode() bool {
	return m.push != nil || m.stageAll != nil || m.switchConfirm != nil || m.deleteConfirm != nil || m.pruneConfirm != nil || m.stashConfirm != nil || m.stashDrop != nil || m.stashPop != nil || m.branchForm != nil || m.commitForm != nil || m.commitAsk != nil || m.filterBar().InEditMode()
}

// gitVersion is the version the detection read, and whether it could be.
func (m Model) gitVersion() (gitversion.Version, bool) {
	if m.tools == nil {
		return gitversion.Version{}, false
	}
	v, err := gitversion.Parse(m.tools.GitVersion)
	return v, err == nil
}

// facts of the router's detection and of the row, as the registry's availability reads them.
func (m Model) entryFacts() gitgraph.Facts { return gitgraph.FactsOf(m.tools, true) }
