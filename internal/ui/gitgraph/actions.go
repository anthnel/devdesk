package gitgraph

import (
	"slices"

	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// writeRefusals are the reasons any action that changes a repository can meet: the platform
// has no measured process layer (D211), the audit of the local configuration refused or could
// not be read, another operation of the view is running.
var writeRefusals = []Code{CodeWritesNeedLinux, CodeAuditRefused, CodeAuditUnread, CodeOperationRunning}

func writes(extra ...Code) []Code { return append(slices.Clone(writeRefusals), extra...) }

// actionRefusals declares, for every action of the key table, the reasons of the registry it
// can meet. An action absent here fails the suite: a story that adds a row to the table adds
// its declaration, the reasons it needs to the registry, and says so. A present action with
// no reason is declared never refused, which only a read or a navigation may be.
//
// Only the registry's own reasons are listed. What a story words in the table's last column
// and the registry does not hold yet (an index lock, a dirty tree, a diverged branch, no
// identity) is added with its action.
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

	keymap.ActFetch:        writes(CodeNoUpstream, CodeHeadDetached, CodeBareRepository, CodeRemoteFailed),
	keymap.ActPublish:      writes(CodeNoUpstream, CodeHeadDetached, CodeBareRepository, CodeRemoteFailed),
	keymap.ActCreateBranch: writes(CodeNoCommit),
	keymap.ActDeleteBranch: writes(CodeBranchElsewhere),
	keymap.ActSwitchBranch: writes(CodeBranchElsewhere),
	keymap.ActTrackBranch:  writes(),
	keymap.ActStage:        writes(),
	keymap.ActUnstage:      writes(),
	keymap.ActStageAll:     writes(),
	keymap.ActCommit:       writes(),
	keymap.ActStash:        writes(),
	keymap.ActPop:          writes(),
	keymap.ActDrop:         writes(),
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
