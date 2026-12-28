package gitgraph

import (
	"slices"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// writeRefusals are the reasons any action that changes a repository can meet: the platform
// has no measured process layer (D211), the audit of the local configuration refused or could
// not be read, another operation runs on the repository (the view's own or `ws`'s), the check made
// right before the write could not be made or found the repository changed since it was displayed,
// another git process holds a lock (GG-10, GG-11).
var writeRefusals = []Code{CodeWritesNeedLinux, CodeAuditRefused, CodeAuditUnread, CodeOperationRunning,
	CodeRepositoryChanged, CodeLockHeld, CodeCheckFailed}

// networkRefusals are the failures a command that talks to a remote can end in (GG-21): the
// remote did not answer, ssh took no key, a credential only a terminal could give, the time limit,
// and whatever else git said.
var networkRefusals = []Code{CodeCannotReach, CodeSSHKey, CodeAuthInteraction, CodeAuthInteractionWindow,
	CodeNetworkTimeout, CodeAuthOrNetwork}

// switchRefusals are the reasons a switch can meet: "create and switch" can meet every one of them, since it
// ends with a switch (GG-28).
var switchRefusals = []Code{CodeAlreadyOn, CodeBranchElsewhere, CodeBranchNotFound, CodeBranchNameUnsafe, CodeOperationInProgress,
	CodeConflictsUnresolved, CodeSwitchPartialClone, CodeSwitchOverwrite, CodeSwitchUnchecked, CodeSwitchUnreadable, CodeSwitchIncomplete, CodeSwitchFileInUse,
	CodeSwitchPathTooLong, CodeSwitchFileFailed, CodeSwitchPartial, CodeSwitchUnchanged, CodeSwitchSubmodule, CodeSwitchLFSConfig,
	CodeSwitchIgnored, CodeSwitchFilter, CodeSwitchAttributes, CodeBareRepository, CodeLFSNotInstalled}

func writes(extra ...Code) []Code { return append(slices.Clone(writeRefusals), extra...) }

// actionRefusals declares, for every action of the key table, the reasons of the registry it
// can meet. An action absent here fails the suite: a story that adds a row to the table adds
// its declaration, the reasons it needs to the registry, and says so. A present action with
// no reason is declared never refused, which only a read or a navigation may be.
//
// Only the registry's own reasons are listed. What a story words in the table's last column
// and the registry does not hold yet (a dirty tree, a diverged branch, no identity) is added with
// its action.
var actionRefusals = map[keymap.GitAction][]Code{
	keymap.ActOpenView:      {CodeGitAbsent, CodeGitTooOld, CodeGitVersionUnread, CodeNotARepository, CodeFolderGone},
	keymap.ActLeave:         nil,
	keymap.ActNextLevel:     nil,
	keymap.ActPreviousLevel: nil,
	keymap.ActFilter:        nil,
	keymap.ActHelp:          nil,
	keymap.ActRefresh:       {CodeOperationRunning, CodeWorktreesNeedNewerGit},
	keymap.ActShowDiff:      nil,
	keymap.ActShowFiles:     nil,

	keymap.ActFetch: writes(append([]Code{CodeNoUpstream, CodeHeadDetached, CodeBareRepository, CodeLFSNotInstalled,
		CodeLocalChanges, CodeDiverged, CodeDivergedFetched, CodeRemoteNotFetchable, CodeForgeRedirected}, networkRefusals...)...),
	keymap.ActPublish: writes(append([]Code{CodePushNoUpstream, CodePushUpstreamGone, CodeHeadDetached, CodeBareRepository, CodeNoCommit,
		CodeRemoteNotPushable, CodePushRemoteDiffers, CodePushDiverged, CodeNothingToPush, CodePushLFS, CodePushLFSUnchecked, CodePushRejectedBehind,
		CodePushRemoteRefused}, networkRefusals...)...),
	keymap.ActCreateBranch: writes(append(slices.Clone(switchRefusals), CodeNoCommit, CodeBranchExists, CodeBranchNameConflict,
		CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched)...),
	keymap.ActDeleteBranch: writes(CodeBranchElsewhere, CodeBranchNotFound, CodeHeadDetached, CodeOperationInProgress,
		CodeBranchDeleteCurrent, CodeBranchNotMerged, CodeBranchNotInUpstream, CodeBranchUnpushed, CodeBranchUpstreamGone,
		CodeBranchDeleteNameUnsafe, CodeBranchDeleteUnmerged, CodeBranchNotDeleted),
	keymap.ActPruneBranches: writes(CodeHeadDetached, CodeNoCommit, CodeOperationInProgress, CodeBranchPruneNothing,
		CodeBranchPruneNothingKept, CodeBranchPruneDefaultUnknown, CodeOnlyBranchesPrunes),
	keymap.ActSwitchBranch: writes(switchRefusals...),
	keymap.ActTrackBranch: writes(append(slices.Clone(switchRefusals), CodeLocalBranchExists, CodeRemoteNotTrackable, CodeCreatedNotTracked,
		CodeBranchNameConflict, CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched)...),
	keymap.ActStage: writes(CodeLFSNotInstalled, CodeStageCleanFilter, CodeStageConflict, CodeStageSubmoduleMissing, CodeStageIgnored,
		CodeStageLineEndings, CodeStagePathTooLong, CodeStageFailed),
	keymap.ActUnstage: writes(CodeUnstageUnbornChanged, CodeUnstageFailed),
	keymap.ActStageAll: writes(CodeLFSNotInstalled, CodeStageCleanFilter, CodeNothingToStage, CodeStageStatusIncomplete, CodeStageIgnored,
		CodeStageLineEndings, CodeStagePathTooLong, CodeStageFailed),
	keymap.ActCommit: writes(CodeBareRepository, CodeOperationInProgress, CodeCommitUnmerged, CodeNothingStaged, CodeIdentityUnset,
		CodeCommitHooksUnknown, CodeCommitNotMade,
		// signing: a program the repository names, a passphrase nobody can type, another failure (GG-34)
		CodeCommitSigningProgram, CodeCommitSigningPassphrase, CodeCommitSigningPassphraseSSH, CodeCommitSigningFailed,
		// what a commit whose hooks run can end in (GG-33a)
		CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted, CodeCommitHookFailedUnnamed,
		CodeCommittedHookFailed, CodeCommitHeadUnexpected, CodeCommitHookIndexChanged,
		CodeCommitHookModifiedFiles, CodeCommitHookSkipped, CodeCommitHookAddedFiles, CodeCommitHooksIncomplete,
		// a stop with esc, and a hook that asked for a terminal (GG-33b)
		CodeCommitHookInteraction, CodeCommittedHookInteraction, CodeCommitHooksStopped, CodeCommittedHooksStopped,
		CodeCommitStoppedLockLeft),
	// the key that shows the output of the hooks of the last commit is a read of text the view holds: no platform, audit or
	// lock reason applies, only that there is nothing to show yet (GG-33a)
	keymap.ActHookOutput: {CodeNoHookOutput},
	// the filters of Git LFS convert the files a stash takes; a stash needs a work tree and a commit to base an entry on, and
	// says what it made or did not (GG-35)
	keymap.ActStash: writes(CodeLFSNotInstalled, CodeBareRepository, CodeNoCommit, CodeNothingToStash, CodeStashNotRecorded,
		CodeStashFailedUnchanged, CodeStashFailedChanged),
	// an apply writes the work tree and needs it clean; the drop that follows finds the entry by SHA (GG-36b)
	keymap.ActPop: writes(CodeLFSNotInstalled, CodeBareRepository, CodeNoCommit, CodeOperationInProgress, CodeStashLocalChanges,
		CodeStashIgnoredInWay, CodeStashGone, CodeStashMemoryUnread, CodeStashApplyConflict, CodeStashApplyFailedUnchanged,
		CodeStashApplyFailedChanged, CodeStashAppliedNotDropped, CodeStashAppliedDroppedOther, CodeStashAppliedEntryGone,
		CodeStashRecordNotUpdated),
	// a drop finds its entry by SHA and gives git refs/stash@{n}, resolved from it; it reads no file of the work tree (GG-36a)
	keymap.ActDrop: writes(CodeBareRepository, CodeStashGone, CodeStashDroppedOther, CodeStashDropFailed, CodeStashMemoryUnread,
		CodeStashRecordNotUpdated),
}

// ActionRefusals returns the reasons an action can meet, and whether the action is declared at
// all. A declared action with no reason is never refused.
func ActionRefusals(a keymap.GitAction) ([]Code, bool) {
	codes, ok := actionRefusals[a]
	return slices.Clone(codes), ok
}

// DeclaredActions returns the actions that have a declaration, in the order of the key table.
func DeclaredActions() []keymap.GitAction {
	var out []keymap.GitAction
	for _, b := range keymap.GitBindings() {
		if _, ok := actionRefusals[b.Action]; ok && !slices.Contains(out, b.Action) {
			out = append(out, b.Action)
		}
	}
	var extra []keymap.GitAction
	for a := range actionRefusals {
		if !slices.Contains(out, a) {
			extra = append(extra, a)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}

// Run is one git command an action starts: the profile it runs under and the subcommand, spelled
// as gitexec.Spec.Sub spells it. The profile is what decides what the command may run (the
// section "What runs, action by action" of docs/architecture/git-graph.md reads its columns).
type Run struct {
	Profile gitexec.Profile
	Sub     string
}

// actionRuns declares, for every action of the key table that changes a repository, the commands
// it starts, in the order it starts them. It is the registry the table "what runs, action by
// action" is held to: an action of the table that writes and has no entry here fails the suite,
// as does an entry whose command the profile does not list (gitexec.Allows), so a story that
// delivers an action adds its commands here, its row to the table and its sentinel tests.
//
// The commands are what the action's story means to start, in order, and the closed lists of the
// executor hold the subcommand of each (a story that needs another adds it to rules.go with its
// profile). `F` is the fetch and then the fast-forward only: never `pull` (guard
// TestTheViewNeverPulls).
var actionRuns = map[keymap.GitAction][]Run{
	keymap.ActFetch:         {{gitexec.Network, "fetch"}, {gitexec.WriteLocal, "merge"}},
	keymap.ActPublish:       {{gitexec.Network, "push"}},
	keymap.ActCreateBranch:  {{gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "switch"}},
	keymap.ActDeleteBranch:  {{gitexec.WriteLocal, "branch"}},
	keymap.ActPruneBranches: {{gitexec.WriteLocal, "branch"}},
	keymap.ActSwitchBranch:  {{gitexec.WriteLocal, "switch"}},
	keymap.ActTrackBranch:   {{gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "switch"}},
	keymap.ActStage:         {{gitexec.WriteLocal, "add"}},
	// one or the other, never both: `restore --staged` once HEAD names a commit, `rm --cached` of one path on a branch
	// with no commit (gitgraph.UnstageForm). They share the WriteLocal profile, so the table "What runs" reads one row.
	keymap.ActUnstage:  {{gitexec.WriteLocal, "restore"}, {gitexec.WriteLocal, "rm"}},
	keymap.ActStageAll: {{gitexec.WriteLocal, "add"}},
	keymap.ActCommit:   {{gitexec.Commit, "commit"}},
	keymap.ActStash:    {{gitexec.WriteLocal, "stash push"}},
	keymap.ActPop:      {{gitexec.WriteLocal, "stash apply"}, {gitexec.WriteLocal, "stash drop"}},
	keymap.ActDrop:     {{gitexec.WriteLocal, "stash drop"}},
}

// ActionRuns returns the commands an action starts, and whether the action is declared as one
// that writes. A read or a navigation starts none here: its reads are the view's own.
func ActionRuns(a keymap.GitAction) ([]Run, bool) {
	runs, ok := actionRuns[a]
	return slices.Clone(runs), ok
}
