package keymap

// The key table of the git view.
//
// The view itself does not exist yet: this file is the vocabulary it will be
// built against. Every key the view binds has a row here with a name, a meaning
// per level, what it acts on, what it does to the repository, whether it asks
// first and when it is greyed or refused. A story that adds an action adds its
// row (and its line in docs/architecture/git-graph.md) in the same change;
// gitgraph_test.go fails when a cell is claimed twice, when a key is neither lit
// nor greyed on a kind of row (Rule 130), when a write spends a letter without
// asking, and when the document and this table say different things.
//
// Nothing here is read at run time by a view: a view binds `case keymap.Fetch`
// like any other, and its tests read this table to know what to expect. The
// constants of the vocabulary are not aliased here (the key scan resolves the
// constants of keymap.go only), so a row names its key through them.

// GitLevel is one of the four levels of the view, switched with tab.
type GitLevel string

// The levels of the view, in the order of its tab row.
const (
	GitGraph    GitLevel = "Graph"
	GitChanges  GitLevel = "Changes"
	GitBranches GitLevel = "Branches"
	GitStash    GitLevel = "Stash"
)

// GitLevels returns the levels in tab order.
func GitLevels() []GitLevel {
	return []GitLevel{GitGraph, GitChanges, GitBranches, GitStash}
}

// GitTarget is what the cursor is on. A key acts, or is greyed, per kind of row:
// that is the grain of Rule 130, and the grain at which two keys must not claim
// the same cell.
type GitTarget string

// The kinds of row. GitAny is a key that acts whatever row the cursor is on;
// GitRepository is the row of the workspaces list.
const (
	GitAny          GitTarget = "any row"
	GitRepository   GitTarget = "repository row"
	GitCommit       GitTarget = "commit"
	GitCommitFile   GitTarget = "file of a commit"
	GitAllFiles     GitTarget = "All files row"
	GitFileToStage  GitTarget = "unstaged or untracked file"
	GitFileStaged   GitTarget = "staged file"
	GitAllChanges   GitTarget = "All changes row"
	GitLocalBranch  GitTarget = "local branch"
	GitRemoteBranch GitTarget = "remote branch"
	GitTag          GitTarget = "tag"
	GitOwnStash     GitTarget = "stash entry of the view"
	GitForeignStash GitTarget = "other stash entry"
)

// GitTargets returns the kinds of row a level lists.
func GitTargets(l GitLevel) []GitTarget {
	switch l {
	case GitGraph:
		// the files of a commit are a sub-level of Graph that enter opens and esc closes: they are
		// rows of the Graph level, with their own cells, not a fifth level of the tab row
		return []GitTarget{GitCommit, GitCommitFile, GitAllFiles}
	case GitChanges:
		return []GitTarget{GitFileToStage, GitFileStaged, GitAllChanges}
	case GitBranches:
		return []GitTarget{GitLocalBranch, GitRemoteBranch, GitTag}
	case GitStash:
		return []GitTarget{GitOwnStash, GitForeignStash}
	}
	return nil
}

// GitAction names what a key does. The names are the labels of the table and of
// the header; two rows may share one when the same act has a different meaning
// per level.
type GitAction string

// The actions of the table.
const (
	ActOpenView      GitAction = "Open the git view"
	ActLeave         GitAction = "Leave the view"
	ActNextLevel     GitAction = "Next level"
	ActPreviousLevel GitAction = "Previous level"
	ActFilter        GitAction = "Filter rows"
	ActRefresh       GitAction = "Read again"
	ActHelp          GitAction = "Open the help"
	ActFetch         GitAction = "Fetch and fast-forward"
	ActPublish       GitAction = "Publish"
	ActShowDiff      GitAction = "Show diff"
	ActShowFiles     GitAction = "Show files of the commit"
	ActCreateBranch  GitAction = "Create branch"
	ActDeleteBranch  GitAction = "Delete branch"
	ActPruneBranches GitAction = "Prune merged branches"
	ActSwitchBranch  GitAction = "Switch branch"
	ActTrackBranch   GitAction = "Track remote branch"
	ActStage         GitAction = "Stage"
	ActUnstage       GitAction = "Unstage"
	ActStageAll      GitAction = "Stage all"
	ActCommit        GitAction = "Commit"
	ActHookOutput    GitAction = "Show hook output"
	ActStash         GitAction = "Stash changes"
	ActPop           GitAction = "Pop stash entry"
	ActDrop          GitAction = "Drop stash entry"
)

// GitScope says whose key it is: the workspaces list, or the view.
type GitScope string

// The two scopes. Only the entry consumes a key of ws.
const (
	GitScopeWorkspaces GitScope = "ws"
	GitScopeView       GitScope = "view"
)

// GitEffect is what a key does to the repository.
type GitEffect string

// The effects, from harmless to reaching a remote.
const (
	GitNavigate    GitEffect = "navigate"
	GitRead        GitEffect = "read"
	GitWriteLocal  GitEffect = "local write"
	GitWriteRemote GitEffect = "remote write"
)

// GitConfirm is whether a key asks before it acts. The risky actions ask on
// enter or on their own form, so no capital letter is spent for them.
type GitConfirm string

// The confirmation policies.
const (
	GitNoConfirm        GitConfirm = "no"
	GitAlwaysConfirm    GitConfirm = "always"
	GitConfirmWhenRisky GitConfirm = "when risky"
	GitFormConfirms     GitConfirm = "the form"
)

// GitBinding is one row of the table: a key, on a kind of row, at some levels.
type GitBinding struct {
	Key    string
	Action GitAction
	Scope  GitScope
	// Levels is empty for "every level" (and for a workspaces key).
	Levels []GitLevel
	On     GitTarget
	Effect GitEffect
	// Confirm is the policy; Why explains a write that asks nothing.
	Confirm GitConfirm
	Why     string
	// Family ties an uppercase key to the meaning the vocabulary gives it.
	Family string
	// Meaning says what the key does at these levels.
	Meaning string
	// When says when the key is greyed or refused.
	When string
	// Story owns the behavior.
	Story string
}

// LevelList returns the levels a view binding acts at: all of them when none is
// listed, none for a workspaces key.
func (b GitBinding) LevelList() []GitLevel {
	if b.Scope == GitScopeWorkspaces {
		return nil
	}
	if len(b.Levels) == 0 {
		return GitLevels()
	}
	return append([]GitLevel(nil), b.Levels...)
}

// GitGrey is a key the header shows greyed on a kind of row, with the reason the
// footer gives when it is pressed (Rule 130: grey says "not now", the key says why).
type GitGrey struct {
	Key    string
	Level  GitLevel
	On     GitTarget
	Reason string
	Story  string
}

// GitReservation is an action the table keeps a key for and no story delivers.
// It is not bound, not in a help text and not declared as a toggle: the story
// that delivers it moves the row into the table.
type GitReservation struct {
	Key    string
	Action string
	// Levels is empty for "every level".
	Levels []GitLevel
	Why    string
	Needs  string
}

// LevelList returns the levels a reservation concerns.
func (r GitReservation) LevelList() []GitLevel {
	if len(r.Levels) == 0 {
		return GitLevels()
	}
	return append([]GitLevel(nil), r.Levels...)
}

const (
	keyEsc      = "esc"
	keyEnter    = "enter"
	keyTab      = "tab"
	keyShiftTab = "shift+tab"
	keyFilter   = "/"
	keyHelp     = "?"
)

// actionFamily is the meaning the vocabulary gives each uppercase key the table
// uses. A row whose family differs is an exception, and exceptions are declared.
var actionFamily = map[string]string{
	New:      "create",
	Delete:   "delete",
	Prune:    "prune",
	Fetch:    "sync",
	Publish:  "publish",
	Jump:     "jump",
	Copy:     "copy",
	Terminal: "terminal",
	IDE:      "ide",
	Pager:    "pager",
}

// gitExceptions are the keys of the table that deviate from the vocabulary.
// There is none: the same key means the same family everywhere, `N` creates
// (a branch, a commit, a stash), `D` deletes (a branch, a stash entry), `F`
// catches up with the source as in ws.
var gitExceptions []Exception

// GitExceptions returns the declared exceptions of the table; it is empty.
func GitExceptions() []Exception {
	return append([]Exception(nil), gitExceptions...)
}

// GitEntry returns the key that opens the view from ws and the key kept free in
// ws as its fallback. Jump is the vocabulary's own "open the related resource
// in the view that owns it"; Logs stays a fallback only because ws binds
// nothing on it.
func GitEntry() (key, fallback string) {
	return Jump, Logs
}

// gitBindings is the table. The order is the order of the document.
var gitBindings = []GitBinding{
	// --- the workspaces list ---
	{
		Key: Jump, Action: ActOpenView, Scope: GitScopeWorkspaces, On: GitRepository,
		Effect: GitNavigate, Confirm: GitNoConfirm, Family: "jump",
		Meaning: "Open the git view on the repository of the selected row; esc comes back to the same row with its status read again",
		When:    "Greyed on a row that is not a git repository and when git is missing or too old; refused when the folder no longer exists",
		Story:   "GG-13",
	},

	// --- every level ---
	{
		Key: keyEsc, Action: ActLeave, Scope: GitScopeView, On: GitAny,
		Effect: GitNavigate, Confirm: GitNoConfirm,
		Meaning: "Close the open form or confirmation; else cancel the operation that runs; else, in the files of a commit, go back to the commits; else go back to ws",
		When:    "Never greyed",
		Story:   "GG-13",
	},
	{
		Key: keyTab, Action: ActNextLevel, Scope: GitScopeView, On: GitAny,
		Effect: GitNavigate, Confirm: GitNoConfirm,
		Meaning: "Go to the next level of Graph, Changes, Branches and Stash; the files of a commit, if open, are closed; it does nothing while a form is open",
		When:    "Never greyed",
		Story:   "GG-13",
	},
	{
		Key: keyShiftTab, Action: ActPreviousLevel, Scope: GitScopeView, On: GitAny,
		Effect: GitNavigate, Confirm: GitNoConfirm,
		Meaning: "Go to the previous level",
		When:    "Never greyed",
		Story:   "GG-13",
	},
	{
		Key: keyFilter, Action: ActFilter, Scope: GitScopeView, On: GitAny,
		Effect: GitNavigate, Confirm: GitNoConfirm,
		Meaning: "Filter the rows of the level by the text typed; the search holds the keyboard until enter or esc",
		When:    "Never greyed",
		Story:   "GG-13",
	},
	{
		Key: Refresh, Action: ActRefresh, Scope: GitScopeView, On: GitAny,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "Read the repository again; nothing reads it on a timer",
		When:    "Ignored while a read is under way",
		Story:   "GG-15",
	},
	{
		Key: keyHelp, Action: ActHelp, Scope: GitScopeView, On: GitAny,
		Effect: GitNavigate, Confirm: GitNoConfirm,
		Meaning: "Open the help of the level; it cites only the keys of this table",
		When:    "Never greyed",
		Story:   "GG-5",
	},
	{
		Key: Fetch, Action: ActFetch, Scope: GitScopeView, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitNoConfirm,
		Why:    "fast-forward only, so nothing is lost; a dirty tree or a diverged branch is refused untouched",
		Family: "sync",
		Meaning: "Fetch the remote of the upstream, then fast-forward the current branch: " +
			"the same key and the same action as F in ws, and no separate pull key",
		When:  "Greyed with no upstream or a gone one (as ws skips a branch with no upstream), on a detached HEAD, on a bare repository, when the upstream is a local branch, is not tracked under its remote's own name or has a remote name that is not valid or not read, outside Linux and WSL2, with local changes and on a diverged branch (the footer says which files or branches when the key is pressed); refused while another operation runs and when the network or the authentication fails",
		Story: "GG-22",
	},
	{
		Key: Publish, Action: ActPublish, Scope: GitScopeView, On: GitAny,
		Effect: GitWriteRemote, Confirm: GitAlwaysConfirm, Family: "publish",
		Meaning: "Push the current branch to its upstream, fast-forward only, by an explicit refspec, after a confirmation that names the commits and the destination; never forced, never more than the current branch",
		When:    "Greyed on a detached HEAD, on a bare repository, with no upstream or a gone one, with nothing to send, on a diverged branch, with a push remote other than the upstream, when the upstream is a local branch or is not tracked under its remote's own name, outside Linux and WSL2 and, in a repository that routes files to Git LFS, once the view has read that (a press of Z reads it once, and says the refusal at Error; a refused F teaches it too); refused (nothing is sent) when the remote is a folder on this machine, a mirror or not configured, when the remote has commits the branch lacks or its server refuses the update, while an operation is already running on the repository and when the network or the authentication fails",
		Story:   "GG-24a",
	},

	// --- Graph ---
	{
		Key: keyEnter, Action: ActShowFiles, Scope: GitScopeView, Levels: []GitLevel{GitGraph}, On: GitCommit,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "List the files the selected commit changed against its first parent (a root commit against nothing, a merge against its first parent), with the status of each; esc comes back to the commits on the same row",
		When:    "Greyed on a partial clone whose list would download an object and until the kind of the repository is read; a commit that changed no file lists only All files, whose diff says no differences, and a list over 5000 files says how many are not shown",
		Story:   "GG-41",
	},
	{
		Key: keyEnter, Action: ActShowDiff, Scope: GitScopeView, Levels: []GitLevel{GitGraph}, On: GitCommitFile,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "Open the diff of the selected file of the commit in the viewer; esc there comes back to the list on the same row",
		When:    "A binary file, a deleted file, a diff over 1 MiB and a submodule are shown as such, not refused; greyed on a partial clone whose diff would download an object",
		Story:   "GG-41",
	},
	{
		Key: keyEnter, Action: ActShowDiff, Scope: GitScopeView, Levels: []GitLevel{GitGraph}, On: GitAllFiles,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "Open the diff of the whole commit against its first parent in the viewer; esc there comes back to the list on the same row",
		When:    "A binary file, a diff over 1 MiB and a submodule are shown as such, not refused; greyed on a partial clone whose diff would download an object",
		Story:   "GG-19",
	},
	{
		Key: New, Action: ActCreateBranch, Scope: GitScopeView, Levels: []GitLevel{GitGraph}, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitFormConfirms, Family: "create",
		Meaning: "Create a branch at the selected commit; the form is the confirmation",
		When:    "Greyed on a repository with no commit; a name git refuses or one that exists underlines the field",
		Story:   "GG-28",
	},

	// --- Changes ---
	{
		Key: keyEnter, Action: ActShowDiff, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitFileToStage,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "Open the diff of the working-tree changes of the file in the viewer; esc there comes back here",
		When:    "Greyed on an untracked file, which has nothing to compare with, and on a partial clone whose diff would download an object; a binary file, a diff over 1 MiB and a submodule are shown as such, not refused",
		Story:   "GG-19",
	},
	{
		Key: keyEnter, Action: ActShowDiff, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitFileStaged,
		Effect: GitRead, Confirm: GitNoConfirm,
		Meaning: "Open the diff of the staged changes of the file in the viewer; esc there comes back here",
		When:    "Greyed on a partial clone whose diff would download an object; a binary file, a diff over 1 MiB and a submodule are shown as such, not refused",
		Story:   "GG-19",
	},
	{
		Key: Space, Action: ActStage, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitFileToStage,
		Effect: GitWriteLocal, Confirm: GitNoConfirm,
		Why:     "it moves one file into the index and the same key moves it back; no content changes",
		Meaning: "Stage the file; ignored files are never forced in",
		When:    "Greyed on a conflict (resolve it in an editor first) and on a submodule whose folder is missing; refused while another git process holds the index lock, when the repository changed since it was displayed and when the repository defines a clean filter for the file",
		Story:   "GG-31",
	},
	{
		Key: Space, Action: ActUnstage, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitFileStaged,
		Effect: GitWriteLocal, Confirm: GitNoConfirm,
		Why:     "it moves one file out of the index and the same key moves it back; no content changes",
		Meaning: "Unstage the file; its content stays as it is",
		When:    "Greyed on a staged file changed since, on a branch with no commit; refused while another git process holds the index lock and when the repository changed since it was displayed",
		Story:   "GG-31",
	},
	{
		Key: Space, Action: ActStageAll, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitAllChanges,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm,
		Meaning: "Stage every change listed, after a confirmation that names the number of files; ignored files are never forced in",
		When:    "Greyed when there is nothing to stage and when the status lists fewer files than there are; refused while another git process holds the index lock, when the repository changed since it was displayed and when the repository defines a clean filter for a file of the lot",
		Story:   "GG-31",
	},
	{
		Key: New, Action: ActCommit, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitFormConfirms, Family: "create",
		Meaning: "Commit what is staged with a one-line message; the form is the confirmation and names the hooks git will run, and a detached HEAD asks first",
		When:    "Greyed when nothing is staged, with unresolved conflicts, during a merge, rebase, cherry-pick, revert or am, in a bare repository, in a repository whose hooks cannot be listed and, once a press found it, when the git identity is not set or the repository's own configuration names a signing program (GG-34); refused while another git process holds the repository, when the repository or its hooks changed since the field was shown; an empty or too long message underlines the field",
		Story:   "GG-32",
	},
	{
		Key: Pager, Action: ActHookOutput, Scope: GitScopeView, Levels: []GitLevel{GitChanges}, On: GitAny,
		Effect: GitRead, Confirm: GitNoConfirm, Family: "pager",
		Meaning: "Show in the viewer the output the hooks of the last commit printed; it opens by itself when a hook failed and this view is on screen; esc there comes back here",
		When:    "Greyed with " + GitReasonNoHookOutput + " until a commit of this view ran hooks that printed something",
		Story:   "GG-33a",
	},

	// --- Branches ---
	{
		Key: keyEnter, Action: ActSwitchBranch, Scope: GitScopeView, Levels: []GitLevel{GitBranches}, On: GitLocalBranch,
		Effect: GitWriteLocal, Confirm: GitConfirmWhenRisky,
		Meaning: "Switch to the local branch, never forced; a confirmation first when local changes are carried over or HEAD is detached",
		When:    "Greyed on the current branch, on a branch checked out in another worktree, during a merge, rebase, cherry-pick, revert or am, with unresolved conflicts and in a partial clone; refused when local changes or ignored files would be overwritten, a submodule would lose its files or Git LFS or another filter program would be needed",
		Story:   "GG-26a",
	},
	{
		Key: keyEnter, Action: ActTrackBranch, Scope: GitScopeView, Levels: []GitLevel{GitBranches}, On: GitRemoteBranch,
		Effect: GitWriteLocal, Confirm: GitConfirmWhenRisky,
		Meaning: "Track the remote branch of the row: create the local branch of the same name without the remote's prefix, set its upstream to that remote branch, then switch to it under the rules of switching",
		When:    "Greyed on origin/HEAD, which only points at another remote branch, and when a local branch of that name already exists; refused when the remote of the branch cannot be told from the refspecs of every remote, and under the rules of switching",
		Story:   "GG-30",
	},
	{
		Key: Delete, Action: ActDeleteBranch, Scope: GitScopeView, Levels: []GitLevel{GitBranches}, On: GitLocalBranch,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm, Family: "delete",
		Meaning: "Delete the local branch, only when it is merged: the safe delete, never forced, after a confirmation that shows the tip",
		When:    "Greyed on the current branch; refused when it is not merged into HEAD and when it is checked out in another worktree",
		Story:   "GG-29",
	},
	{
		Key: Prune, Action: ActPruneBranches, Scope: GitScopeView, Levels: []GitLevel{GitBranches}, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm, Family: "prune",
		Meaning: "Delete in one go the local branches HEAD already holds, each one only if it is still merged and has not moved, never forced, after a confirmation that lists them",
		When:    "Greyed with a detached HEAD, on a repository with no commit and during a merge, rebase, cherry-pick, revert or am; says why when nothing is to be pruned or when the default branch cannot be read",
		Story:   "GG-29b",
	},
	{
		Key: New, Action: ActCreateBranch, Scope: GitScopeView, Levels: []GitLevel{GitBranches}, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitFormConfirms, Family: "create",
		Meaning: "Create a branch at HEAD; the form is the confirmation",
		When:    "Greyed on a repository with no commit; a name git refuses or one that exists underlines the field",
		Story:   "GG-28",
	},

	// --- Stash ---
	{
		Key: New, Action: ActStash, Scope: GitScopeView, Levels: []GitLevel{GitStash}, On: GitAny,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm, Family: "create",
		Meaning: "Stash the staged, unstaged and untracked changes (never the ignored files) as an entry the view recognizes by its SHA, after a confirmation that lists the files",
		When:    "Greyed when there is nothing to stash",
		Story:   "GG-35",
	},
	{
		Key: keyEnter, Action: ActPop, Scope: GitScopeView, Levels: []GitLevel{GitStash}, On: GitOwnStash,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm,
		Meaning: "Apply the entry, then drop it only when the apply succeeded; the confirmation names the message, the branch and the worktree of origin",
		When:    "Refused with local changes in the working tree; a conflict keeps the entry",
		Story:   "GG-36b",
	},
	{
		Key: Delete, Action: ActDrop, Scope: GitScopeView, Levels: []GitLevel{GitStash}, On: GitOwnStash,
		Effect: GitWriteLocal, Confirm: GitAlwaysConfirm, Family: "delete",
		Meaning: "Drop the entry, found by its SHA at the moment of the action, after a confirmation that says it cannot be restored by normal means",
		When:    "Refused when the entry no longer exists",
		Story:   "GG-36a",
	},
}

// The sentences a greyed cell of the table gives when its key is pressed. They are written
// here, once, and the refusal registry of the view (internal/ui/gitgraph) takes them from
// here: the table and the registry cannot say two things about one cell, and a test of the
// view fails when a cell has a sentence the registry does not hold.
const (
	GitReasonCommitsNotDeletable      = "Commits cannot be deleted here"
	GitReasonOnlyChangesStages        = "Only the Changes level stages files"
	GitReasonChangesNotDiscardable    = "Changes cannot be discarded here"
	GitReasonSelectFileForDiff        = "Select a file to see its diff"
	GitReasonRemoteBranchNotDeletable = "Remote branches cannot be deleted here"
	GitReasonTagNotDeletable          = "Tags cannot be deleted here"
	GitReasonTagHasNoAction           = "Tags have no action here"
	GitReasonNotCreatedByDevDesk      = "Not created by DevDesk"
	GitReasonOnlyBranchesPrunes       = "Only the Branches level prunes branches"
	GitReasonNoHookOutput             = "No hook output yet"
	GitReasonOnlyChangesHookOutput    = "Only the Changes level shows the hook output"
)

// gitGreys are the cells where the header shows a key greyed.
var gitGreys = []GitGrey{
	{Delete, GitGraph, GitAny, GitReasonCommitsNotDeletable, "GG-16"},
	{Space, GitGraph, GitAny, GitReasonOnlyChangesStages, "GG-16"},

	{Prune, GitGraph, GitAny, GitReasonOnlyBranchesPrunes, "GG-29b"},
	{Prune, GitChanges, GitAny, GitReasonOnlyBranchesPrunes, "GG-29b"},
	{Prune, GitStash, GitAny, GitReasonOnlyBranchesPrunes, "GG-29b"},

	{Pager, GitGraph, GitAny, GitReasonOnlyChangesHookOutput, "GG-33a"},
	{Pager, GitBranches, GitAny, GitReasonOnlyChangesHookOutput, "GG-33a"},
	{Pager, GitStash, GitAny, GitReasonOnlyChangesHookOutput, "GG-33a"},

	{Delete, GitChanges, GitAny, GitReasonChangesNotDiscardable, "GG-31"},
	{keyEnter, GitChanges, GitAllChanges, GitReasonSelectFileForDiff, "GG-19"},

	{Delete, GitBranches, GitRemoteBranch, GitReasonRemoteBranchNotDeletable, "GG-29"},
	{Delete, GitBranches, GitTag, GitReasonTagNotDeletable, "GG-18"},
	{keyEnter, GitBranches, GitTag, GitReasonTagHasNoAction, "GG-18"},
	{Space, GitBranches, GitAny, GitReasonOnlyChangesStages, "GG-18"},

	{Delete, GitStash, GitForeignStash, GitReasonNotCreatedByDevDesk, "GG-36a"},
	{keyEnter, GitStash, GitForeignStash, GitReasonNotCreatedByDevDesk, "GG-36b"},
	{Space, GitStash, GitAny, GitReasonOnlyChangesStages, "GG-35"},
}

// gitReserved are the actions the table keeps a key for and no story delivers.
var gitReserved = []GitReservation{
	{
		Key: Copy, Action: "Copy the SHA", Levels: []GitLevel{GitGraph, GitBranches, GitStash},
		Why:   "No story delivers it; Y already copies a path in ws and the vocabulary's Copy means the obvious thing",
		Needs: "A story that copies the SHA of the commit, the tip of the branch or the stash entry through the clipboard seam and says what was copied",
	},
	{
		Key: Terminal, Action: "Open a terminal on the repository",
		Why:   "No story delivers it; T already opens a terminal in ws",
		Needs: "A story that opens the terminal at the repository root through the exec wrapper and changes nothing in the repository",
	},
	{
		Key: IDE, Action: "Open the repository in the IDE",
		Why:   "No story delivers it; O already opens the IDE in ws",
		Needs: "A story that opens the configured IDE on the repository root, and decides whether the IDE-open log notes it",
	},
	{
		Key: "a", Action: "Current branch or all references", Levels: []GitLevel{GitGraph},
		Why:   "No story delivers it; the history is read with every branch, remote branch, tag and HEAD",
		Needs: "A story that adds the toggle, declares the git view's surface with a in localToggles, and changes the one log read of the Graph level",
	},
}

// GitBindings returns the table.
func GitBindings() []GitBinding {
	out := make([]GitBinding, len(gitBindings))
	for i, b := range gitBindings {
		b.Levels = append([]GitLevel(nil), b.Levels...)
		out[i] = b
	}
	return out
}

// GitGreys returns the greyed cells.
func GitGreys() []GitGrey {
	return append([]GitGrey(nil), gitGreys...)
}

// GitReserved returns the reserved actions.
func GitReserved() []GitReservation {
	out := make([]GitReservation, len(gitReserved))
	for i, r := range gitReserved {
		r.Levels = append([]GitLevel(nil), r.Levels...)
		out[i] = r
	}
	return out
}

// GitHelpKeys returns the keys the help of a level may cite: the keys the level
// binds and the ones it greys, once each, in table order. A reserved key is not
// in it, and neither is the key of ws.
func GitHelpKeys(l GitLevel) []string {
	var out []string
	seen := map[string]bool{}
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	for _, b := range gitBindings {
		for _, bl := range b.LevelList() {
			if bl == l {
				add(b.Key)
			}
		}
	}
	for _, g := range gitGreys {
		if g.Level == l {
			add(g.Key)
		}
	}
	return out
}
