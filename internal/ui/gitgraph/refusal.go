// Package gitgraph holds what the git view decides before it draws anything: whether the view
// may be opened from ws (availability.go), and the one registry of the reasons a key is greyed
// or an action is refused (refusal.go, actions.go). The view itself is not here yet; it reads
// these and adds nothing of its own to what a refusal says.
//
// Rule 130 and Rule 128 are the two rules it serves. A reason is computed once, by the same
// function for the header (which greys the key) and for the handler (which refuses with it),
// and it is shown in one place only, the footer, through components.FooterMessage.
package gitgraph

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// Code names a reason. It is a stable identifier for tests and logs, never shown.
type Code string

// The reasons of the registry.
const (
	CodeGitAbsent        Code = "git-absent"
	CodeGitTooOld        Code = "git-too-old"
	CodeGitVersionUnread Code = "git-version-unreadable"
	CodeWritesNeedLinux  Code = "writes-need-linux"
	// CodeWorktreesNeedNewerGit is the list of worktrees on a git that lacks `worktree list -z`.
	CodeWorktreesNeedNewerGit Code = "worktrees-need-newer-git"
	CodeNotARepository        Code = "not-a-repository"
	CodeFolderGone            Code = "folder-gone"
	CodeAuditRefused          Code = "audit-refused"
	CodeAuditUnread           Code = "audit-unreadable"
	CodeHeadDetached          Code = "head-detached"
	CodeNoUpstream            Code = "no-upstream"
	CodeNoCommit              Code = "no-commit"
	CodeBareRepository        Code = "bare-repository"
	CodeBranchElsewhere       Code = "branch-elsewhere"
	// The refusals and the failure of a switch (GG-26a): the branch is the current one or is gone, its name is
	// one a switch cannot take literally, an operation is unfinished or the index holds conflicts, the clone
	// is partial, a changed file is one the two branches differ on (or too many files to tell), and a
	// switch that git began and did not finish.
	CodeAlreadyOn           Code = "already-on"
	CodeBranchNotFound      Code = "branch-not-found"
	CodeBranchNameUnsafe    Code = "branch-name-unsafe"
	CodeOperationInProgress Code = "operation-in-progress"
	CodeConflictsUnresolved Code = "conflicts-unresolved"
	CodeSwitchPartialClone  Code = "switch-partial-clone"
	CodeSwitchOverwrite     Code = "switch-overwrite"
	CodeSwitchUnchecked     Code = "switch-unchecked"
	// CodeSwitchUnreadable is a status that misses folders git could not open (DEVDESK-1067): a changed file under
	// them cannot be compared with the branch, and it is not a matter of too many files.
	CodeSwitchUnreadable Code = "switch-unreadable"
	CodeSwitchIncomplete Code = "switch-incomplete"
	// The sentences of a switch cut short (GG-26c): git could not write a file (named when it is one the switch
	// writes), a path no file system of this machine can hold, the state a checkout that moved HEAD left, and a
	// switch that failed before it changed a file.
	CodeSwitchFileInUse   Code = "switch-file-in-use"
	CodeSwitchPathTooLong Code = "switch-path-too-long"
	CodeSwitchFileFailed  Code = "switch-file-failed"
	CodeSwitchPartial     Code = "switch-partial"
	CodeSwitchUnchanged   Code = "switch-unchanged"
	// CodeSwitchSubmodule is a switch that would delete the files of a submodule the work tree holds, and
	// CodeSwitchLFSConfig one that changes the files Git LFS is set up by while it is.
	CodeSwitchSubmodule Code = "switch-submodule"
	CodeSwitchLFSConfig Code = "switch-lfs-config"
	// CodeSwitchIgnored is a switch that would overwrite an ignored file the other branch tracks, and CodeSwitchFilter
	// one that would run a filter program of the machine, other than Git LFS, on the files it writes (GG-26b).
	CodeSwitchIgnored Code = "switch-ignored"
	CodeSwitchFilter  Code = "switch-filter"
	// CodeSwitchAttributes is a switch that changes attribute files while a folder it writes in has one no commit and
	// no index holds.
	CodeSwitchAttributes Code = "switch-attributes"
	// The refusals and the results of the creation of a branch (GG-28): a name a branch already has, a name that
	// would be a directory of another or that differs from one by case alone, a name git does not accept after the
	// local rule let it through, a creation git did not complete, and a branch made that the switch after it
	// did not reach.
	CodeBranchExists       Code = "branch-exists"
	CodeBranchNameConflict Code = "branch-name-conflict"
	CodeBranchNameRefused  Code = "branch-name-refused"
	CodeBranchNotCreated   Code = "branch-not-created"
	CodeCreatedNotSwitched Code = "created-not-switched"
	// The refusals and the failure of tracking a remote branch (GG-30): a local branch of the same name (nothing is
	// moved or replaced, and nothing is switched to implicitly), a remote branch the view cannot be sure of the remote
	// of (a closed list of reasons), and a branch made whose upstream could not be set up.
	CodeLocalBranchExists  Code = "local-branch-exists"
	CodeRemoteNotTrackable Code = "remote-not-trackable"
	CodeCreatedNotTracked  Code = "created-not-tracked"
	// The refusals and the results of the deletion of a local branch (GG-29): the current branch, commits the branch
	// holds that HEAD does not (never deleted: there is no forced delete), commits not pushed to its upstream, the
	// two things a deletion that goes on says about a branch that was never pushed or whose upstream is gone, a name
	// the executor cannot take literally, a deletion git refused as not merged although the view had judged it merged,
	// and one git did not complete.
	CodeBranchDeleteCurrent    Code = "branch-delete-current"
	CodeBranchNotMerged        Code = "branch-not-merged"
	CodeBranchNotInUpstream    Code = "branch-not-in-upstream"
	CodeBranchUnpushed         Code = "branch-unpushed"
	CodeBranchUpstreamGone     Code = "branch-upstream-gone"
	CodeBranchDeleteNameUnsafe Code = "branch-delete-name-unsafe"
	CodeBranchDeleteUnmerged   Code = "branch-delete-unmerged"
	CodeBranchNotDeleted       Code = "branch-not-deleted"
	// The reasons of the prune of the merged branches (GG-29b): nothing to delete, nothing to delete while some
	// merged branches were kept because they were never pushed, and a list of remote branches too long to find the
	// default branch in (nothing is pruned without knowing it).
	CodeBranchPruneNothing        Code = "branch-prune-nothing"
	CodeBranchPruneNothingKept    Code = "branch-prune-nothing-kept"
	CodeBranchPruneDefaultUnknown Code = "branch-prune-default-unknown"
	// The refusals and the failures of staging and unstaging (GG-31): a file the repository's own clean filter would
	// run on, a conflict (staging would mark it resolved), a submodule whose folder is missing (staging would remove
	// it), a staged file changed since on a branch with no commit (unstaging would lose what was staged), nothing to
	// stage, a status too long to stage all of, an ignored file (never forced), line endings the configuration
	// refuses to convert, a path too long for this system, and a command git did not complete.
	CodeStageCleanFilter      Code = "stage-clean-filter"
	CodeStageConflict         Code = "stage-conflict"
	CodeStageSubmoduleMissing Code = "stage-submodule-missing"
	CodeUnstageUnbornChanged  Code = "unstage-unborn-changed"
	CodeNothingToStage        Code = "nothing-to-stage"
	CodeStageStatusIncomplete Code = "stage-status-incomplete"
	CodeStageIgnored          Code = "stage-ignored"
	CodeStageLineEndings      Code = "stage-line-endings"
	CodeStagePathTooLong      Code = "stage-path-too-long"
	CodeStageFailed           Code = "stage-failed"
	CodeUnstageFailed         Code = "unstage-failed"
	// The refusals and the failure of a commit (GG-32): unmerged entries (a commit needs every file merged), nothing
	// staged, no identity in the configuration, hooks the probe could not rule out (a hook that is there is no refusal,
	// GG-33a; nor is a signature, GG-34), and a command git did not complete.
	CodeCommitUnmerged Code = "commit-unmerged"
	CodeNothingStaged  Code = "nothing-staged"
	CodeIdentityUnset  Code = "identity-unset"
	// CodeCommitHooksUnknown: the probe could not tell whether the repository has a hook a commit would start.
	CodeCommitHooksUnknown Code = "commit-hooks-unknown"
	CodeCommitNotMade      Code = "commit-not-made"
	// Signing (GG-34): a program the repository's own configuration names (refused), a signature that needed a
	// passphrase (GPG, SSH) and one that failed for another named reason; nothing was committed.
	CodeCommitSigningProgram       Code = "commit-signing-program"
	CodeCommitSigningPassphrase    Code = "commit-signing-passphrase"
	CodeCommitSigningPassphraseSSH Code = "commit-signing-passphrase-ssh"
	CodeCommitSigningFailed        Code = "commit-signing-failed"
	// The outcomes of a commit whose hooks ran (GG-33a, judged by JudgeCommitRun in commit_hooks.go): a hook that failed,
	// was stopped by a signal or could not be started (nothing was committed); the same failures after the commit was
	// made; HEAD that moved some other way; and what the hooks did besides. A commit has no time limit (D244).
	CodeCommitHookFailed        Code = "commit-hook-failed"
	CodeCommitHookSignal        Code = "commit-hook-signal"
	CodeCommitHookNotStarted    Code = "commit-hook-not-started"
	CodeCommitHookFailedUnnamed Code = "commit-hook-failed-unknown"
	CodeCommittedHookFailed     Code = "committed-hook-failed"
	CodeCommitHeadUnexpected    Code = "commit-head-unexpected"
	CodeCommitHookIndexChanged  Code = "commit-hook-index-changed"
	CodeCommitHookModifiedFiles Code = "commit-hook-modified-files"
	CodeCommitHookSkipped       Code = "commit-hook-skipped"
	CodeCommitHookAddedFiles    Code = "commit-hook-added-files"
	// CodeCommitHooksIncomplete: the trace of the hooks could not be read in full, so a hook may have run that is not named.
	CodeCommitHooksIncomplete Code = "commit-hooks-incomplete"
	// The outcomes of a commit that esc stopped, or whose hook asked for a terminal it does not have (GG-33b, D244): a hook
	// that needed interaction (the commit was not made, or was made because the hook went on without it), the stop of a
	// commit that was not made, the stop of one that was made all the same, and the lock a stop left behind.
	CodeCommitHookInteraction    Code = "commit-hook-interaction"
	CodeCommittedHookInteraction Code = "committed-hook-interaction"
	CodeCommitHooksStopped       Code = "commit-hooks-stopped"
	CodeCommittedHooksStopped    Code = "committed-hooks-stopped"
	CodeCommitStoppedLockLeft    Code = "commit-stopped-lock-left"
	// The refusal and the outcomes of a stash (GG-35, D246): nothing to stash (the key is greyed with it), an entry that exists
	// and cannot be proven the view's, and a push that failed, said with whether the files are as they were.
	CodeNothingToStash       Code = "nothing-to-stash"
	CodeStashNotRecorded     Code = "stash-not-recorded"
	CodeStashFailedUnchanged Code = "stash-failed-unchanged"
	CodeStashFailedChanged   Code = "stash-failed-changed"
	// The reasons of a drop of a stash entry (GG-36a, D247): the entry is not in the stack any more, another entry went in the
	// window between the read of the stack and the drop, git failed, DevDesk's record of its entries cannot be read, and the
	// drop worked while the record still names the entry.
	CodeStashGone             Code = "stash-gone"
	CodeStashDroppedOther     Code = "stash-dropped-other"
	CodeStashDropFailed       Code = "stash-drop-failed"
	CodeStashMemoryUnread     Code = "stash-memory-unread"
	CodeStashRecordNotUpdated Code = "stash-record-not-updated"
	// The refusals and the outcomes of a pop of a stash entry (GG-36b, D248): local changes, ignored files where the entry
	// would write, a conflict, an apply that failed (with or without a change of the files), and an apply that worked with
	// the drop not done, done on another entry, or with the entry gone already.
	CodeStashLocalChanges         Code = "stash-local-changes"
	CodeStashIgnoredInWay         Code = "stash-ignored-in-way"
	CodeStashApplyConflict        Code = "stash-apply-conflict"
	CodeStashApplyFailedUnchanged Code = "stash-apply-failed-unchanged"
	CodeStashApplyFailedChanged   Code = "stash-apply-failed-changed"
	CodeStashAppliedNotDropped    Code = "stash-applied-not-dropped"
	CodeStashAppliedDroppedOther  Code = "stash-applied-dropped-other"
	CodeStashAppliedEntryGone     Code = "stash-applied-entry-gone"
	// CodeNoHookOutput: the key that shows the output of the hooks of a commit has nothing to show yet (GG-33a).
	CodeNoHookOutput Code = "no-hook-output"
	// CodeOnlyChangesHookOutput is the cell of that key on the levels that do not commit.
	CodeOnlyChangesHookOutput Code = "only-changes-hook-output"
	// The refusals of F (GG-22): a work tree with changes, a branch that has diverged from its upstream,
	// and an upstream whose remote cannot be fetched.
	CodeLocalChanges Code = "local-changes"
	CodeDiverged     Code = "diverged"
	// CodeDivergedFetched is the same refusal found once the fetch ran: the branch was not moved, and
	// the remote-tracking references were.
	CodeDivergedFetched    Code = "diverged-after-fetch"
	CodeRemoteNotFetchable Code = "remote-not-fetchable"
	// The failures of a network operation (GG-21): a remote that did not answer, an ssh server that
	// took no key, a credential only a terminal could give, a time limit, and the rest.
	CodeCannotReach           Code = "cannot-reach"
	CodeSSHKey                Code = "ssh-passphrase"
	CodeAuthInteraction       Code = "auth-interaction"
	CodeAuthInteractionWindow Code = "auth-interaction-window"
	CodeNetworkTimeout        Code = "network-timeout"
	CodeAuthOrNetwork         Code = "auth-or-network"
	// CodeForgeRedirected is a fetch that was sent the forge token and that the forge answered with a
	// redirect, which a token never follows (DEVDESK-1031): the remote's URL is not its final one.
	CodeForgeRedirected  Code = "forge-redirected"
	CodeOperationRunning Code = "operation-running"
	// The refusals and the results of Z (GG-24a): a branch with no upstream or a gone one (creating one
	// is GG-25's), an upstream whose remote cannot be pushed to by name, a branch that pushes to another
	// remote than its upstream's, a diverged branch, nothing to send, a Git LFS repository (the hook that
	// uploads its objects is not run), the server's two refusals.
	CodePushNoUpstream     Code = "push-no-upstream"
	CodePushUpstreamGone   Code = "push-upstream-gone"
	CodeRemoteNotPushable  Code = "remote-not-pushable"
	CodePushRemoteDiffers  Code = "push-remote-differs"
	CodePushDiverged       Code = "diverged-push"
	CodeNothingToPush      Code = "nothing-to-push"
	CodePushLFS            Code = "push-lfs"
	CodePushLFSUnchecked   Code = "push-lfs-unchecked"
	CodePushRejectedBehind Code = "push-rejected-behind"
	CodePushRemoteRefused  Code = "push-remote-refused"
	// CodeRepositoryChanged is a write refused because the repository is not what the view
	// displayed when the key was pressed (GG-10).
	CodeRepositoryChanged Code = "repository-changed"
	// CodeLockHeld is a write refused, or one that failed, because another git process holds a lock.
	CodeLockHeld Code = "lock-held"
	// CodeCheckFailed is a write refused because the check made right before it could not be made.
	CodeCheckFailed Code = "check-failed"
	// CodeLFSNotInstalled is a write that restores or stages files refused because they are routed
	// to Git LFS, whose driver is declared, and the program is not on this machine (GG-12).
	CodeLFSNotInstalled Code = "lfs-not-installed"
	// CodeLFSMayDownload and CodeSubmodulesNotUpdated are notices that come with a write that ran (GG-12).
	CodeLFSMayDownload       Code = "lfs-may-download"
	CodeSubmodulesNotUpdated Code = "submodules-not-updated"

	// The reasons of the greyed cells of the key table; their sentences are the table's own.
	CodeCommitsNotDeleted  Code = "commits-not-deletable"
	CodeOnlyChangesStages  Code = "only-changes-stages"
	CodeChangesNotDropped  Code = "changes-not-discardable"
	CodeSelectFileForDiff  Code = "select-file-for-diff"
	CodeRemoteNotDeleted   Code = "remote-branch-not-deletable"
	CodeTagNotDeleted      Code = "tag-not-deletable"
	CodeTagNoAction        Code = "tag-has-no-action"
	CodeNotOurStash        Code = "not-created-by-devdesk"
	CodeOnlyBranchesPrunes Code = "only-branches-prunes"
)

// Scope says what a reason is about.
type Scope int

const (
	// ScopeMachine is a global unavailability: a tool or a platform the machine does not have.
	ScopeMachine Scope = iota
	// ScopeRepository is the state of the repository, or of the folder that should be one.
	ScopeRepository
	// ScopeOperation is another operation of the view, still running.
	ScopeOperation
	// ScopeCell is a key greyed on a kind of row because it never acts there, whatever the
	// repository holds: the sentences of the key table.
	ScopeCell
)

// Entry is one reason of the registry: its code, the level it is posted at, what it is about
// and its sentence. A sentence with %s verbs holds a subject (a version, a branch, a remote),
// which the constructor of the reason makes drawable and masks before it is put in.
type Entry struct {
	Code   Code
	Level  components.Level
	Scope  Scope
	Format string
	// samples are the subjects Sample puts in a sentence that has verbs.
	samples []string
	// closed, when set, says whether the subjects a text was found to hold are the ones the
	// sentence allows: a sentence whose subjects are drawn from a closed list (an operation, a
	// reason) is no refusal of the registry with any other word in them.
	closed func(subjects []string) bool
	// parse, when set, finds the subjects of a text instead of the generic reading: a sentence
	// whose first subject is free text and whose last is a closed phrase is cut from the end.
	parse func(text string) ([]string, bool)
}

// Fixed reports whether the sentence is the same every time.
func (e Entry) Fixed() bool { return !strings.Contains(e.Format, "%s") }

// Sample is the refusal an entry gives with its sample subjects: what a test posts.
func (e Entry) Sample() Refusal { return e.refusal(e.samples...) }

func (e Entry) refusal(subjects ...string) Refusal {
	args := make([]any, len(subjects))
	for i, s := range subjects {
		args[i] = s
	}
	return Refusal{Code: e.Code, Level: e.Level, Text: fmt.Sprintf(e.Format, args...)}
}

// Refusal is a reason ready to be shown: the key that is greyed carries Text as its reason,
// and the footer shows it at Level when the key is pressed.
type Refusal struct {
	Code  Code
	Level components.Level
	Text  string
}

// Availability is the reason as the one field the header and the handler read (Rule 130).
func (r Refusal) Availability() shortcut.Availability { return shortcut.Unavailable(r.Text) }

// Checked returns the refusal a message that crossed a goroutine may be shown as, and whether it
// is one at all. The code must be one of the registry's, the level the entry's, and the text must
// be the entry's own sentence with nothing but its subjects filled in: the text is rebuilt from the
// entry's format and the subjects found in it, each made drawable and masked as the constructors
// of the registry make them (a name through subject, a sentence of the audit through sentence), so
// a text that is not the entry's sentence is no refusal of the registry and nothing of it is kept.
func (r Refusal) Checked() (Refusal, bool) {
	e, ok := Lookup(r.Code)
	if !ok || e.Level != r.Level {
		return Refusal{}, false
	}
	if e.Fixed() {
		return e.refusal(), true
	}
	// a failure of a push says whether anything was sent, in one of two closed phrases at its end
	tail := PushTail(0)
	if networkCodes[r.Code] {
		r.Text, tail = cutPushTail(r.Text)
	}
	find := func(text string) ([]string, bool) { return subjectsOf(e.Format, text) }
	if e.parse != nil {
		find = e.parse
	}
	subjects, ok := find(r.Text)
	if !ok || (e.closed != nil && !e.closed(subjects)) {
		return Refusal{}, false
	}
	clean := subject
	if r.Code == CodeStashRecordNotUpdated || r.Code == CodeStashDroppedOther || r.Code == CodeStashAppliedDroppedOther {
		// the closed check above holds a full object name: subject would cut a SHA-256 name at 60 cells
		clean = func(s string) string { return s }
	}
	if r.Code == CodeAuditRefused || r.Code == CodeAuditUnread || r.Code == CodeAuthOrNetwork || r.Code == CodePushRemoteRefused {
		clean = sentence
	}
	for i := range subjects {
		subjects[i] = clean(subjects[i])
	}
	out := e.refusal(subjects...)
	out.Text = tail.text() + out.Text
	return out, true
}

// subjectsOf finds the subjects a text holds for a format whose sentence has %s verbs: the text
// must be the format with each verb replaced by something, and nothing else.
func subjectsOf(format, text string) ([]string, bool) {
	parts := strings.Split(format, "%s")
	var b strings.Builder
	b.WriteString("(?s)^")
	for i, p := range parts {
		if i > 0 {
			b.WriteString("(.+?)")
		}
		b.WriteString(regexp.QuoteMeta(p))
	}
	b.WriteString("$")
	m := regexp.MustCompile(b.String()).FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	return m[1:], true
}

// Post puts the refusal in the footer of a view and returns the timer that expires it
// (Rule 128): called from Update, and its Cmd returned.
func (r Refusal) Post(f *components.FooterMessage) tea.Cmd {
	switch r.Level {
	case components.LevelError:
		return f.Error(r.Text)
	case components.LevelWarning:
		return f.Warn(r.Text)
	}
	return f.Info(r.Text)
}

// Status is the refusal as a state with no timer, for a notice that stays while it is true.
func (r Refusal) Status() components.Status {
	return components.Status{Text: r.Text, Level: r.Level}
}

// The registry. A story that adds a refusal adds its row here, with the level it is posted at
// and a sentence in US English; the tests fail on a code twice, on a reason no action lists
// and on a cell of the key table the registry does not know.
var registry = []Entry{
	{Code: CodeGitAbsent, Level: components.LevelWarning, Scope: ScopeMachine,
		Format: "Git is not installed or not on the PATH"},
	{Code: CodeGitTooOld, Level: components.LevelWarning, Scope: ScopeMachine,
		Format: "Git %s is too old: DevDesk needs %s or later", samples: []string{"2.30.2", "2.32"}},
	{Code: CodeGitVersionUnread, Level: components.LevelWarning, Scope: ScopeMachine,
		Format: "Cannot read the git version — DevDesk needs %s or later", samples: []string{"2.32"}},
	{Code: CodeWritesNeedLinux, Level: components.LevelWarning, Scope: ScopeMachine,
		Format: "Git writes are available on Linux and WSL2 only for now"},

	{Code: CodeWorktreesNeedNewerGit, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Listing worktrees needs git %s or later — this git is %s", samples: []string{"2.36", "2.34.1"}},

	{Code: CodeNotARepository, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Not a git repository"},
	{Code: CodeFolderGone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Folder no longer exists"},
	{Code: CodeAuditRefused, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s", samples: []string{"Unknown setting in this repository's .git/config: foo.bar"}},
	{Code: CodeAuditUnread, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s — check logs", samples: []string{"The configuration of this repository could not be read"}},
	{Code: CodeHeadDetached, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "HEAD is detached: no branch is checked out"},
	{Code: CodeNoUpstream, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "This branch has no upstream"},
	{Code: CodeNoCommit, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "This repository has no commit yet"},
	{Code: CodeBareRepository, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "This is a bare repository"},
	{Code: CodeBranchElsewhere, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s is checked out at %s", samples: []string{"feature/x", "~/work/feature-x"}},
	{Code: CodeAlreadyOn, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Already on %s", samples: []string{"main"}},
	{Code: CodeBranchNotFound, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Branch not found"},
	{Code: CodeBranchNameUnsafe, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "This branch name cannot be switched to from DevDesk — use a terminal"},
	{Code: CodeOperationInProgress, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s is in progress: finish or abort it in a terminal", samples: []string{"A merge"},
		closed: func(s []string) bool { return slices.Contains(operationPhrases, s[0]) }},
	{Code: CodeConflictsUnresolved, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Resolve the conflicts before switching: %s", samples: []string{"a.go, b/c.go and 3 more"}},
	{Code: CodeSwitchPartialClone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Partial clone: switching may need files that are never downloaded from here — switch in a terminal"},
	{Code: CodeSwitchOverwrite, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Local changes would be overwritten by switching to %s: %s", samples: []string{"feature/x", "a.go, b/c.go and 3 more"}},
	{Code: CodeSwitchUnchecked, Level: components.LevelWarning, Scope: ScopeRepository,
		Format:  "Too many files to check before switching to %s: switch in a terminal",
		samples: []string{"feature/x"}},
	{Code: CodeSwitchUnreadable, Level: components.LevelWarning, Scope: ScopeRepository,
		Format:  "Git could not read some folders: switch to %s in a terminal",
		samples: []string{"feature/x"}},
	{Code: CodeSwitchSubmodule, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Switching to %s would delete the files of a submodule: %s — switch in a terminal", samples: []string{"feature/x", "libs/sub"}},
	{Code: CodeSwitchLFSConfig, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Switching to %s changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal", samples: []string{"feature/x"}},
	{Code: CodeSwitchIgnored, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Ignored files would be overwritten by switching to %s: %s", samples: []string{"feature/x", ".env, build/out.js and 3 more"}},
	{Code: CodeSwitchFilter, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Switching to %s would run a filter program of this machine on its files: switch in a terminal", samples: []string{"feature/x"}},
	{Code: CodeSwitchAttributes, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Switching to %s changes attribute files while one of this repository's is tracked nowhere: switch in a terminal", samples: []string{"feature/x"}},
	{Code: CodeBranchExists, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Branch %s already exists", samples: []string{"feat"}},
	{Code: CodeBranchNameConflict, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Branch %s cannot be created: branch %s is in the way", samples: []string{"a/b", "a"}},
	{Code: CodeBranchNameRefused, Level: components.LevelError, Scope: ScopeRepository,
		Format: GitRefusesThisName},
	{Code: CodeBranchNotCreated, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Branch %s was not created — check logs", samples: []string{"feat"}},
	{Code: CodeCreatedNotSwitched, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Created %s — not switched: %s", samples: []string{"feat", "Already on feat"}},
	{Code: CodeLocalBranchExists, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Local branch %s already exists", samples: []string{"feat"}},
	{Code: CodeRemoteNotTrackable, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s cannot be tracked: %s", samples: []string{"origin/HEAD", WhyTrackSymbolic},
		closed: func(s []string) bool { return slices.Contains(trackWhys, s[1]) },
		parse:  parseNotTrackable},
	{Code: CodeCreatedNotTracked, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Created %s — its upstream is not %s — not switched: check logs", samples: []string{"feat", "origin/feat"}},
	{Code: CodeBranchDeleteCurrent, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Cannot delete the current branch"},
	{Code: CodeBranchNotMerged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has %s not merged into %s", samples: []string{"feat", "3 commits", "main"},
		closed: func(s []string) bool { return isCommitCount(s[1]) },
		parse:  parseNotMerged},
	{Code: CodeBranchNotInUpstream, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has %s not pushed to %s", samples: []string{"feat", "2 commits", "origin/feat"},
		closed: func(s []string) bool { return isCommitCount(s[1]) },
		parse:  parseNotPushed},
	{Code: CodeBranchUnpushed, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has not been pushed", samples: []string{"feat"}},
	{Code: CodeBranchUpstreamGone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The upstream of %s no longer exists", samples: []string{"feat"}},
	{Code: CodeBranchDeleteNameUnsafe, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "This branch name cannot be deleted from DevDesk — use a terminal"},
	{Code: CodeBranchDeleteUnmerged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s was not deleted: it is not fully merged", samples: []string{"feat"}},
	{Code: CodeBranchNotDeleted, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s was not deleted — check logs", samples: []string{"feat"}},
	{Code: CodeBranchPruneNothing, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Nothing to prune"},
	{Code: CodeBranchPruneNothingKept, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Nothing to prune — %s kept", samples: []string{"2 not pushed branches"},
		closed: func(s []string) bool { return isPruneCount(s[0]) }},
	{Code: CodeBranchPruneDefaultUnknown, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The default branch cannot be read: too many remote branches — prune in a terminal"},
	{Code: CodeStageCleanFilter, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s a clean filter defined by the repository: staging would run it", samples: []string{oneCleanFilter},
		closed: func(s []string) bool { return isCleanFilterSubject(s[0]) }},
	{Code: CodeStageConflict, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Resolve the conflict in an editor first: staging would mark it resolved"},
	{Code: CodeStageSubmoduleMissing, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Staging a submodule whose folder is missing would remove it from the index"},
	{Code: CodeUnstageUnbornChanged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Unstaging this file on a branch with no commit would lose the version you staged"},
	{Code: CodeNothingToStage, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Nothing to stage"},
	{Code: CodeStageStatusIncomplete, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Not every change is listed: stage them from a terminal"},
	{Code: CodeStageIgnored, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s is ignored: DevDesk never forces it in", samples: []string{"a.log"}},
	{Code: CodeStageLineEndings, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Not staged: core.safecrlf refuses to convert the line endings of %s", samples: []string{"a.txt"}},
	{Code: CodeStagePathTooLong, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Cannot stage %s: its path is too long for this system", samples: []string{"deep/x.txt"}},
	{Code: CodeStageFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Staging did not complete — check logs"},
	{Code: CodeUnstageFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Unstaging did not complete — check logs"},
	{Code: CodeCommitUnmerged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Resolve the conflicts first: a commit needs every file merged"},
	{Code: CodeNothingStaged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Nothing is staged"},
	{Code: CodeIdentityUnset, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Git identity is not set (user.name, user.email)"},
	{Code: CodeCommitHooksUnknown, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Cannot tell which hooks a commit would run: commit from a terminal"},
	{Code: CodeCommitSigningProgram, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The repository sets %s: refusing to run it", samples: []string{"gpg.program"},
		closed: func(s []string) bool { return signingProgramShape(s[0]) }},
	{Code: CodeCommitSigningPassphrase, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Signing needs a passphrase: unlock your key agent, or commit from a terminal"},
	{Code: CodeCommitSigningPassphraseSSH, Level: components.LevelError, Scope: ScopeRepository,
		Format: "SSH signing needs a passphrase: unlock your key agent, or commit from a terminal"},
	{Code: CodeCommitSigningFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Signing failed: %s — nothing was committed", samples: []string{SigningReasonNoSecretKey},
		closed: func(s []string) bool { return signingReason(s[0]) }},
	{Code: CodeCommitNotMade, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Commit did not complete — check logs"},
	{Code: CodeNothingToStash, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Nothing to stash"},
	{Code: CodeStashNotRecorded, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Stashed, but the entry is not recorded as DevDesk's"},
	{Code: CodeStashFailedUnchanged, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash did not complete — your files are unchanged"},
	{Code: CodeStashFailedChanged, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash did not complete — check your files and the stash list"},
	{Code: CodeStashGone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "That stash entry no longer exists"},
	{Code: CodeStashDroppedOther, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Another stash entry was dropped (%s) — the stash list changed during the drop", samples: []string{strings.Repeat("a", 40)},
		closed: func(s []string) bool { return namedSHA(s[0]) }},
	{Code: CodeStashDropFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Drop did not complete — check the stash list"},
	{Code: CodeStashMemoryUnread, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "DevDesk's stash record cannot be read — check logs"},
	{Code: CodeStashRecordNotUpdated, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Dropped stash entry %s — DevDesk's record was not updated", samples: []string{strings.Repeat("a", 40)},
		closed: func(s []string) bool { return namedSHA(s[0]) }},
	{Code: CodeStashLocalChanges, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Working tree has local changes: commit or stash them first"},
	{Code: CodeStashIgnoredInWay, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Ignored files are in the way of this entry: %s — move them first", samples: []string{".env, d/x and 3 more"}},
	{Code: CodeStashApplyConflict, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash applied with conflicts: %s; the entry was kept", samples: []string{"a.go, b/c.go and 3 more"}},
	{Code: CodeStashApplyFailedUnchanged, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash was not applied — your files are unchanged; the entry was kept"},
	{Code: CodeStashApplyFailedChanged, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash did not apply completely — check your files; the entry was kept"},
	{Code: CodeStashAppliedNotDropped, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash applied, but its entry was not dropped — check the stash list"},
	{Code: CodeStashAppliedDroppedOther, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Stash applied, but another stash entry was dropped (%s) — the entry was kept", samples: []string{strings.Repeat("a", 40)},
		closed: func(s []string) bool { return namedSHA(s[0]) }},
	{Code: CodeStashAppliedEntryGone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Stash applied; its entry had already left the stash list"},
	{Code: CodeCommitHookFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s hook failed (exit %s) — nothing was committed", samples: []string{"pre-commit", "3"},
		closed: func(s []string) bool { return hookNamed(s[0]) && integerText.MatchString(s[1]) }},
	{Code: CodeCommitHookSignal, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s hook was stopped by signal %s — nothing was committed", samples: []string{"pre-commit", "15"},
		closed: func(s []string) bool { return hookNamed(s[0]) && integerText.MatchString(s[1]) }},
	{Code: CodeCommitHookNotStarted, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s hook could not be started — nothing was committed", samples: []string{"pre-commit"},
		closed: func(s []string) bool { return hookNamed(s[0]) }},
	{Code: CodeCommitHookFailedUnnamed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "A commit hook failed — nothing was committed"},
	{Code: CodeCommittedHookFailed, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s — %s failed (exit %s)", samples: []string{"Committed 1a2b3c4 on main", "post-commit hook", "5"},
		parse: func(text string) ([]string, bool) { return matchSubjects(committedFailedText, text) }},
	{Code: CodeCommitHookInteraction, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Hook needs interaction: commit from a terminal — nothing was committed"},
	{Code: CodeCommittedHookInteraction, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s — a hook needed a terminal", samples: []string{"Committed 1a2b3c4 on main"},
		parse: func(text string) ([]string, bool) { return matchSubjects(committedInteractionText, text) }},
	{Code: CodeCommitHooksStopped, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Commit stopped — nothing was committed"},
	{Code: CodeCommittedHooksStopped, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s — %s", samples: []string{"Committed 1a2b3c4 on main", "post-commit hook was stopped"},
		parse: func(text string) ([]string, bool) { return matchSubjects(committedStoppedText, text) }},
	{Code: CodeCommitHeadUnexpected, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "HEAD moved during the commit — check logs"},
	{Code: CodeCommitHookIndexChanged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The hook changed the staged files — check them before committing again"},
	{Code: CodeCommitHookModifiedFiles, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The hook modified %s in the working tree", samples: []string{"3 files"},
		closed: func(s []string) bool { return countText.MatchString(s[0]) }},
	{Code: CodeCommitHookSkipped, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Git skipped %s: it is not executable", samples: []string{"pre-commit"},
		closed: func(s []string) bool { return hookNamed(s[0]) }},
	{Code: CodeCommitHookAddedFiles, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "The hooks added %s to the commit", samples: []string{"2 files"},
		closed: func(s []string) bool { return countText.MatchString(s[0]) }},
	{Code: CodeCommitHooksIncomplete, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Hook results may be incomplete"},
	{Code: CodeCommitStoppedLockLeft, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Lock found: %s — %s", samples: []string{"index.lock", lockTailRepository},
		parse:  func(text string) ([]string, bool) { return matchSubjects(lockFoundText, text) },
		closed: lockFound},
	{Code: CodeNoHookOutput, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: keymap.GitReasonNoHookOutput},
	{Code: CodeSwitchIncomplete, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Switch did not complete: HEAD is on %s — check logs", samples: []string{"main"}},
	{Code: CodeSwitchFileInUse, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Cannot update %s: it is in use by another process", samples: []string{"a.txt"}},
	{Code: CodeSwitchPathTooLong, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Cannot update %s: its path is too long for this system", samples: []string{"deep/x.txt"}},
	{Code: CodeSwitchFileFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Cannot update %s", samples: []string{"a.txt"}},
	{Code: CodeSwitchPartial, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Switch did not complete: HEAD is on %s, %s not updated", samples: []string{"feat", "2 files"},
		closed: func(s []string) bool { return isFileCount(s[1]) },
		parse:  parseSwitchPartial},
	{Code: CodeSwitchUnchanged, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Switch did not complete: HEAD is on %s, no file was changed", samples: []string{"main"}},
	{Code: CodeLocalChanges, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Working tree has local changes: %s", samples: []string{"a.go, b/c.go and 3 more"}},
	{Code: CodeDiverged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has diverged from %s: nothing was changed", samples: []string{"main", "origin/main"}},
	{Code: CodeDivergedFetched, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has diverged from %s: the branch was not moved", samples: []string{"main", "origin/main"}},
	{Code: CodeRemoteNotFetchable, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The upstream cannot be fetched: %s", samples: []string{"its remote name is not valid"},
		closed: func(s []string) bool { return slices.Contains(remoteWhys, s[0]) }},
	{Code: CodeCannotReach, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Cannot reach %s: %s", samples: []string{"origin", "connection refused"},
		closed: func(s []string) bool { return slices.Contains(gitnet.Reasons(), s[1]) },
		parse:  parseCannotReach},
	{Code: CodeSSHKey, Level: components.LevelError, Scope: ScopeRepository,
		Format: "SSH key not accepted — it may need a passphrase: load it into an agent"},
	{Code: CodeAuthInteraction, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Authentication needs interaction: run git %s in a terminal once", samples: []string{"fetch"},
		closed: func(s []string) bool { return gitnet.Operation(s[0]).Valid() }},
	{Code: CodeAuthInteractionWindow, Level: components.LevelError, Scope: ScopeRepository,
		Format:  "Authentication needs interaction: run git %s in a terminal once — a Windows helper may have opened a window",
		samples: []string{"fetch"},
		closed:  func(s []string) bool { return gitnet.Operation(s[0]).Valid() }},
	{Code: CodeNetworkTimeout, Level: components.LevelError, Scope: ScopeRepository,
		Format: "%s timed out after %s s", samples: []string{"Fetch", "300"},
		closed: func(s []string) bool { return gitnet.Operation(strings.ToLower(s[0])).Valid() && isSeconds(s[1]) }},
	{Code: CodeAuthOrNetwork, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Authentication or network failure: %s", samples: []string{"Host key verification failed"}},
	{Code: CodeForgeRedirected, Level: components.LevelError, Scope: ScopeRepository,
		Format: "The forge redirected %s: set its final URL", samples: []string{"origin"}},

	{Code: CodePushNoUpstream, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "No upstream for %s: creating one is not supported yet", samples: []string{"main"}},
	{Code: CodePushUpstreamGone, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s no longer exists: creating it is not supported yet", samples: []string{"origin/main"}},
	{Code: CodeRemoteNotPushable, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "The upstream cannot be pushed to: %s", samples: []string{"its remote name is not valid"},
		closed: func(s []string) bool { return slices.Contains(pushWhys, s[0]) }},
	{Code: CodePushRemoteDiffers, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s pushes to %s, not to %s: push it in a terminal", samples: []string{"main", "fork", "origin"}},
	{Code: CodePushDiverged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has diverged from %s: nothing was pushed — merge or rebase it in a terminal", samples: []string{"main", "origin/main"}},
	{Code: CodeNothingToPush, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Nothing to push: %s has no commit %s lacks", samples: []string{"main", "origin/main"}},
	{Code: CodePushLFS, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Push is refused in a Git LFS repository: DevDesk does not run the pre-push hook that uploads LFS objects"},
	{Code: CodePushLFSUnchecked, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Push is refused: too many files to check whether this repository uses Git LFS"},
	{Code: CodePushRejectedBehind, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "%s has commits %s lacks: nothing was pushed — press F first", samples: []string{"origin/main", "main"}},
	{Code: CodePushRemoteRefused, Level: components.LevelError, Scope: ScopeRepository,
		Format: "The remote refused the push, nothing was pushed: the server said: %s", samples: []string{"pre-receive hook declined"}},

	{Code: CodeOperationRunning, Level: components.LevelWarning, Scope: ScopeOperation,
		Format: "An operation is already running on this repository"},
	{Code: CodeRepositoryChanged, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Repository changed since it was displayed — refreshed, try again"},
	{Code: CodeLockHeld, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Another git process is running in this repository (%s)", samples: []string{"index.lock"}},
	{Code: CodeCheckFailed, Level: components.LevelError, Scope: ScopeRepository,
		Format: "Could not check the repository before changing it — check logs"},
	{Code: CodeLFSNotInstalled, Level: components.LevelWarning, Scope: ScopeRepository,
		Format: "Git LFS is not installed: %s would not be restored correctly", samples: []string{"3 file(s)"}},
	{Code: CodeLFSMayDownload, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "This action may download LFS files from the network"},
	{Code: CodeSubmodulesNotUpdated, Level: components.LevelInfo, Scope: ScopeRepository,
		Format: "Submodules are not updated by DevDesk"},

	{Code: CodeCommitsNotDeleted, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonCommitsNotDeletable},
	{Code: CodeOnlyChangesStages, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonOnlyChangesStages},
	{Code: CodeChangesNotDropped, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonChangesNotDiscardable},
	{Code: CodeSelectFileForDiff, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonSelectFileForDiff},
	{Code: CodeRemoteNotDeleted, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonRemoteBranchNotDeletable},
	{Code: CodeTagNotDeleted, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonTagNotDeletable},
	{Code: CodeTagNoAction, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonTagHasNoAction},
	{Code: CodeNotOurStash, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonNotCreatedByDevDesk},
	{Code: CodeOnlyBranchesPrunes, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonOnlyBranchesPrunes},
	{Code: CodeOnlyChangesHookOutput, Level: components.LevelWarning, Scope: ScopeCell, Format: keymap.GitReasonOnlyChangesHookOutput},
}

// Entries returns the registry, in order.
func Entries() []Entry {
	out := make([]Entry, len(registry))
	for i, e := range registry {
		e.samples = append([]string(nil), e.samples...)
		out[i] = e
	}
	return out
}

// Lookup returns the entry of a code.
func Lookup(c Code) (Entry, bool) {
	for _, e := range registry {
		if e.Code == c {
			return e, true
		}
	}
	return Entry{}, false
}

// fixed is the refusal of an entry whose sentence never changes.
func fixed(c Code) Refusal {
	e, ok := Lookup(c)
	if !ok || !e.Fixed() {
		panic("gitgraph: " + string(c) + " is not a fixed reason of the registry")
	}
	return e.refusal()
}

// The reasons with a sentence that is always the same.
var (
	ReasonGitAbsent        = fixed(CodeGitAbsent)
	ReasonWritesNeedLinux  = fixed(CodeWritesNeedLinux)
	ReasonNotARepository   = fixed(CodeNotARepository)
	ReasonFolderGone       = fixed(CodeFolderGone)
	ReasonHeadDetached     = fixed(CodeHeadDetached)
	ReasonNoUpstream       = fixed(CodeNoUpstream)
	ReasonNoCommit         = fixed(CodeNoCommit)
	ReasonBareRepository   = fixed(CodeBareRepository)
	ReasonOperationRunning = fixed(CodeOperationRunning)
	// ReasonPushLFS is a push refused in a repository that routes files to Git LFS (GG-24a): the pre-push
	// hook that uploads them is not run by DevDesk, and a push without it leaves pointers the server
	// cannot resolve (GG-24b: the key is greyed with it once the view has read it).
	ReasonPushLFS = fixed(CodePushLFS)
	// ReasonPushLFSUnchecked is the same refusal for a repository too large to be examined for Git LFS
	// (more than gitread.MaxLFSPaths tracked paths): it does not say the repository uses LFS.
	ReasonPushLFSUnchecked = fixed(CodePushLFSUnchecked)
	// ReasonRepositoryChanged is a write that did nothing because what the view showed is no
	// longer what the repository holds (GG-10).
	ReasonRepositoryChanged = fixed(CodeRepositoryChanged)
	// ReasonCheckFailed is a write that did nothing because the repository could not be read
	// right before it (GG-10): a write is never started on a guess.
	ReasonCheckFailed = fixed(CodeCheckFailed)
	// ReasonLFSMayDownload and ReasonSubmodulesNotUpdated are the notices a write that touches files
	// carries (files.go).
	ReasonLFSMayDownload       = fixed(CodeLFSMayDownload)
	ReasonSubmodulesNotUpdated = fixed(CodeSubmodulesNotUpdated)
)

// build is the refusal of a code with the subjects its sentence holds.
func build(c Code, subjects ...string) Refusal {
	e, ok := Lookup(c)
	if !ok {
		panic("gitgraph: " + string(c) + " is not in the registry")
	}
	return e.refusal(subjects...)
}

// maxSubjectCells bounds a name (a branch, a remote) in a sentence of the footer.
const maxSubjectCells = 60

// subject makes a name a repository or a remote gave drawable and safe to show: escape
// sequences are stripped and the control and bidirectional characters that remain are
// replaced, then a URL loses its credentials, query and fragment, then the name is cut. The
// order is the point: masking first would let an escape sequence or a NUL inside the userinfo
// hide a password from the masking, and printing keeps nothing a mask could miss.
func subject(s string) string {
	return ansi.Truncate(logredact.URLs(components.Printable(s)), maxSubjectCells, "…")
}

// sentence makes a sentence another package wrote drawable, bounded and free of credentials:
// the same treatment as a subject, over a whole line.
func sentence(s string) string {
	return logredact.Line(components.Printable(s))
}

// GitTooOld is the refusal of a git older than the minimum: "Git 2.30.2 is too old: DevDesk
// needs 2.32 or later".
func GitTooOld(v gitversion.Version) Refusal {
	return build(CodeGitTooOld, v.String(), gitversion.Minimum.MajorMinor())
}

// ReasonGitVersionUnreadable is the refusal of a git whose version could not be read: the
// executor does not run on it, so neither does the view (D216).
var ReasonGitVersionUnreadable = build(CodeGitVersionUnread, gitversion.Minimum.MajorMinor())

// WorktreesNeedNewerGit is the refusal of the list of worktrees on a git older than the release
// that has `worktree list -z`: "Listing worktrees needs git 2.36 or later — this git is 2.34.1".
// The view builds it from what gitread.NeedsNewerGit read.
func WorktreesNeedNewerGit(needs, have gitversion.Version) Refusal {
	return build(CodeWorktreesNeedNewerGit, needs.MajorMinor(), have.String())
}

// AuditRefused is the refusal of a write because of what the audit found in the repository's
// own configuration: the sentence is the finding's, which names the key's shape and never a
// value or a path. A configuration that could not be read at all is a failure, at Error.
func AuditRefused(f gitaudit.Finding) Refusal {
	if f.Reason == gitaudit.ReasonUnreadable {
		return build(CodeAuditUnread, sentence(f.Message()))
	}
	return build(CodeAuditRefused, sentence(f.Message()))
}

// AuditUnread is the refusal of a write when the audit itself failed: a write is never made
// without a verdict.
func AuditUnread() Refusal {
	return AuditRefused(gitaudit.Finding{Reason: gitaudit.ReasonUnreadable})
}

// The files a refusal for local changes names, and how much of each: the sentence stays one line of
// the footer, and the whole list is the Changes level.
const (
	maxNamedFiles    = 3
	maxFileNameCells = 14
)

// LocalChanges is the refusal of F on a work tree with changes: "Working tree has local changes: a.go,
// b/c.go and 3 more". paths are the changed files in the order the status gave them (a file changed
// in two areas once), total is how many there are; each name is made drawable and shown by its end
// (the file name is what tells two paths apart), and the whole list is cut so that the count of the
// rest is always there.
func LocalChanges(paths []string, total int) Refusal {
	return build(CodeLocalChanges, subject(fileList(paths, total)))
}

// fileList writes the files a refusal names: up to maxNamedFiles, each made drawable and cut from its front
// (the file name is what tells two paths apart), then how many are left, and "3 files" or "a file" when no
// name is known. The count of the rest is always there, whatever the names took.
func fileList(paths []string, total int) string {
	var named []string
	for _, p := range paths {
		if len(named) == maxNamedFiles {
			break
		}
		named = append(named, endCells(components.Printable(p), maxFileNameCells))
	}
	if len(named) == 0 {
		if total <= 1 {
			return "a file"
		}
		return strconv.Itoa(total) + " files"
	}
	list := strings.Join(named, ", ")
	if rest := total - len(named); rest > 0 {
		list += " and " + strconv.Itoa(rest) + " more"
	}
	return list
}

// endCells keeps the last n cells of s, with an ellipsis in front when it cut.
func endCells(s string, n int) string {
	if ansi.StringWidth(s) <= n {
		return s
	}
	// a cut that falls inside a double-width character keeps that character whole, so the result is cut again until it fits
	cut := ansi.StringWidth(s) - (n - 1)
	out := ansi.TruncateLeft(s, cut, "")
	for ansi.StringWidth(out) > n-1 {
		cut++
		out = ansi.TruncateLeft(s, cut, "")
	}
	return "…" + out
}

// Diverged is the refusal of F on a branch that has commits its upstream lacks and the other way
// round: "main has diverged from origin/main: nothing was changed". Both names are the repository's
// own text.
func Diverged(branch, upstream string) Refusal {
	return build(CodeDiverged, subject(branch), subject(upstream))
}

// The reasons an upstream cannot be fetched, a closed list: none is a fragment of what the
// repository holds.
const (
	WhyUpstreamLocal       = "it is a local branch"
	WhyRemoteNameNotValid  = "its remote name is not valid"
	WhyRemoteNotConfigured = "its remote is not configured"
	// WhyUpstreamElsewhere is an upstream that is not under refs/remotes/<remote>/, the only place the
	// fetch writes: it would not be refreshed.
	WhyUpstreamElsewhere = "it is not tracked under its remote's own name"
	// WhyRemoteUnknown is a branch whose remote the references did not tell.
	WhyRemoteUnknown = "its remote could not be read"
)

var remoteWhys = []string{WhyUpstreamLocal, WhyRemoteNameNotValid, WhyRemoteNotConfigured, WhyUpstreamElsewhere, WhyRemoteUnknown}

// DivergedFetched is Diverged for a divergence the fetch revealed: "main has diverged from
// origin/main: the branch was not moved". It does not say nothing was changed, since the fetch
// moved the remote-tracking references.
func DivergedFetched(branch, upstream string) Refusal {
	return build(CodeDivergedFetched, subject(branch), subject(upstream))
}

// RemoteNotFetchable is the refusal of F when the remote of the upstream cannot be fetched, for one
// of the closed reasons above.
func RemoteNotFetchable(why string) Refusal {
	if !slices.Contains(remoteWhys, why) {
		panic("gitgraph: " + why + " is not a reason an upstream cannot be fetched")
	}
	return build(CodeRemoteNotFetchable, why)
}

// theRemote names the remote of a sentence when the caller has none to name.
const theRemote = "the remote"

// CannotReach is a remote that did not answer: "Cannot reach origin: connection refused". The
// remote is named without its credentials; the reason is one of gitnet's closed list.
func CannotReach(remote string, why gitnet.Reason) Refusal {
	if remote == "" {
		remote = theRemote
	}
	return build(CodeCannotReach, subject(remote), why.Text())
}

// parseCannotReach finds the remote and the reason in "Cannot reach <remote>: <reason>": the
// reason is the closed phrase at the end, so a remote that holds ": " is still read whole.
func parseCannotReach(text string) ([]string, bool) {
	rest, ok := strings.CutPrefix(text, "Cannot reach ")
	if !ok {
		return nil, false
	}
	for _, why := range gitnet.Reasons() {
		if remote, ok := strings.CutSuffix(rest, ": "+why); ok && remote != "" {
			return []string{remote, why}, true
		}
	}
	return nil, false
}

// ForgeRedirected is a fetch the forge redirected while it carried the token: "The forge redirected origin:
// set its final URL". The remote is named by its name, never by its URL (DEVDESK-1031).
func ForgeRedirected(remote string) Refusal {
	if remote == "" {
		remote = theRemote
	}
	return build(CodeForgeRedirected, subject(remote))
}

// isSeconds reports whether s is a count of seconds as the timeout sentence writes it.
func isSeconds(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && strconv.Itoa(n) == s
}

// NetworkFailure is the sentence of a network operation that failed, from what gitnet recognized:
// one reason per class, none a fragment of git's words but the fallback's first line (made
// drawable and masked). remote names the remote the operation addressed, seconds is the limit it
// ran out of, and windowHelper says the user's own credential helper is a Windows program called
// from WSL, which may have opened a window git could not report.
func NetworkFailure(f gitnet.Failure, op gitnet.Operation, remote string, seconds int, windowHelper bool) Refusal {
	switch f.Class {
	case gitnet.ClassCannotReach:
		return CannotReach(remote, f.Reason)
	case gitnet.ClassSSHKey:
		return fixed(CodeSSHKey)
	case gitnet.ClassInteraction:
		if windowHelper {
			return build(CodeAuthInteractionWindow, string(op))
		}
		return build(CodeAuthInteraction, string(op))
	case gitnet.ClassTimeout:
		return build(CodeNetworkTimeout, op.Word(), strconv.Itoa(max(seconds, 1)))
	}
	return build(CodeAuthOrNetwork, sentence(f.Line))
}

// networkCodes are the reasons of a failed network operation: the ones whose sentence a push ends with
// a tail.
var networkCodes = map[Code]bool{CodeCannotReach: true, CodeSSHKey: true, CodeAuthInteraction: true,
	CodeAuthInteractionWindow: true, CodeNetworkTimeout: true, CodeAuthOrNetwork: true}

// PushTail says, at the start of the sentence of a push that failed, whether anything was sent: the one
// fact a person who pressed Z needs after "could not reach", and the one DevDesk can say only for the
// failures that happen before a reference is updated. It comes first because the footer is cut from its
// end: a long reason or remote name loses its last words, never the fact.
type PushTail uint8

const (
	// TailNone is a sentence with no tail: a fetch's, or a failure that says nothing of what was sent.
	TailNone PushTail = iota
	// TailNothingPushed is a failure that came before any reference was updated: the remote is as it was.
	TailNothingPushed
	// TailMayHaveReached is a failure at a moment the remote may or may not have taken the branch: a time
	// limit, a transfer that stopped. F (the fetch) is the way to find out.
	TailMayHaveReached
)

func (t PushTail) text() string {
	switch t {
	case TailNothingPushed:
		return "Nothing was pushed — "
	case TailMayHaveReached:
		return "It may have reached the remote (F checks) — "
	}
	return ""
}

// cutPushTail takes the tail a sentence starts with off it.
func cutPushTail(text string) (string, PushTail) {
	for _, t := range []PushTail{TailNothingPushed, TailMayHaveReached} {
		if base, ok := strings.CutPrefix(text, t.text()); ok {
			return base, t
		}
	}
	return text, TailNone
}

// MayHaveReached is the tail of a push that ended when the user asked it to stop, as a sentence of its own.
const MayHaveReached = "it may have reached the remote: press F to check"

// WithPushTail puts the tail at the end of the sentence of a network failure. A refusal that is not one
// of the network reasons is returned as it was.
func WithPushTail(r Refusal, t PushTail) Refusal {
	if networkCodes[r.Code] {
		r.Text = t.text() + r.Text
	}
	return r
}

// maxPushFallbackCells keeps the first line git printed short enough that the tail of a push still fits
// the footer of an 80-column terminal, which is cut from its end.
const maxPushFallbackCells = 60

// PushNetworkFailure is NetworkFailure for a push: the same sentence, and a tail that says whether
// anything was sent. The first line of an unrecognized failure is cut so the tail is not.
func PushNetworkFailure(f gitnet.Failure, remote string, seconds int, windowHelper bool, t PushTail) Refusal {
	if f.Class == gitnet.ClassOther {
		f.Line = ansi.Truncate(f.Line, maxPushFallbackCells, "…")
	}
	return WithPushTail(NetworkFailure(f, gitnet.Push, remote, seconds, windowHelper), t)
}

// The reasons an upstream cannot be pushed to, besides the ones it cannot be fetched for: a closed list.
const (
	WhyBranchNameNotValid = "its branch name is not valid"
	WhyRemoteIsMirror     = "its remote is a mirror"
	// WhyRemoteIsFolder is a remote whose URL is a path on this machine: the repository it names would run its own hooks here.
	WhyRemoteIsFolder = "its remote is a folder on this machine"
	// WhyRemoteKind is an address that is no http, https, ssh or git one: a helper (`ext::`), another scheme.
	WhyRemoteKind = "its remote is not an http, https, ssh or git address"
	// WhyRemoteSeveralAddresses is a remote with more than one push address: git pushes to every one of them.
	WhyRemoteSeveralAddresses = "its remote has several addresses"
)

var pushWhys = append(slices.Clone(remoteWhys), WhyBranchNameNotValid, WhyRemoteIsMirror, WhyRemoteIsFolder, WhyRemoteKind, WhyRemoteSeveralAddresses)

// PushNoUpstream is Z on a branch that tracks nothing: "No upstream for main: creating one is not
// supported yet".
func PushNoUpstream(branch string) Refusal { return build(CodePushNoUpstream, subject(branch)) }

// PushUpstreamGone is Z on a branch whose upstream was deleted: "origin/main no longer exists:
// creating it is not supported yet".
func PushUpstreamGone(upstream string) Refusal { return build(CodePushUpstreamGone, subject(upstream)) }

// RemoteNotPushable is Z when the remote of the upstream cannot be pushed to, for one of the closed reasons.
func RemoteNotPushable(why string) Refusal {
	if !slices.Contains(pushWhys, why) {
		panic("gitgraph: " + why + " is not a reason an upstream cannot be pushed to")
	}
	return build(CodeRemoteNotPushable, why)
}

// PushRemoteDiffers is Z on a branch a plain push would send to another remote than the one its
// upstream is on ("main pushes to fork, not to origin: push it in a terminal"): the refspec would aim
// at a remote other than the one the confirmation names.
func PushRemoteDiffers(branch, pushRemote, remote string) Refusal {
	return build(CodePushRemoteDiffers, subject(branch), subject(pushRemote), subject(remote))
}

// PushDiverged is Z on a branch with commits on both sides of its upstream.
func PushDiverged(branch, upstream string) Refusal {
	return build(CodePushDiverged, subject(branch), subject(upstream))
}

// NothingToPush is Z on a branch that is not ahead of its upstream.
func NothingToPush(branch, upstream string) Refusal {
	return build(CodeNothingToPush, subject(branch), subject(upstream))
}

// PushRejectedBehind is a push the remote refused because it has commits the branch lacks.
func PushRejectedBehind(upstream, branch string) Refusal {
	return build(CodePushRejectedBehind, subject(upstream), subject(branch))
}

// PushRemoteRefused is a push the server received and refused: its reason is the server's text, shown
// behind the phrase that says so, cleaned and bounded.
func PushRemoteRefused(reason string) Refusal {
	if strings.TrimSpace(reason) == "" {
		reason = "no reason given"
	}
	return build(CodePushRemoteRefused, sentence(reason))
}

// aLockFile stands for a lock whose place is not known: git said it met one and the path it printed
// does not lie under the git directory.
const aLockFile = "a lock file"

// LockHeld is the refusal of a write because another git process holds a lock, named by its path
// below the git directory ("index.lock", "refs/heads/x.lock"; "" when it is not known where). The
// path may hold a reference name the repository chose, so it is made drawable and bounded like
// any name.
func LockHeld(rel string) Refusal {
	if rel == "" {
		rel = aLockFile
	}
	return build(CodeLockHeld, subject(rel))
}

// CellRefusal is the reason of a greyed cell of the key table: the registry holds the
// sentence the table declares.
func CellRefusal(g keymap.GitGrey) (Refusal, bool) {
	for _, e := range registry {
		if e.Scope == ScopeCell && e.Format == g.Reason {
			return e.refusal(), true
		}
	}
	return Refusal{}, false
}
