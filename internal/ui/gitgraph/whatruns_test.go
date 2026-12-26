package gitgraph

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The table "what runs, action by action" of docs/architecture/git-graph.md (DEVDESK-909). It has
// two halves, both read here against the document cell for cell:
//
//   - by profile: for each thing a repository or a user can make git run, what each of the four
//     profiles does with it, with the tests that prove it;
//   - by action: for each action of the key table that writes, the commands it starts (actionRuns)
//     and the letters of its profiles, so a story that delivers an action adds its commands, its row
//     and its sentinel tests, and the suite fails on an action that writes and has none.
//
// The letters: N is neutralized (the executor switches it off), V is wanted (it runs, on purpose),
// G is a program of the user's own files that runs (the view manages no authentication, no signing
// key, no filter of its own), R is refused when the repository's own configuration holds it (the
// audit of the configuration, GX-4), and a dash is not reachable: no form of the profile starts it.

type letter string

const (
	neutralized letter = "N"
	wanted      letter = "V"
	trusted     letter = "G"
	refused     letter = "R"
	unreachable letter = "–"
)

// letterOrder is the order the letters of a cell are written in.
var letterOrder = []letter{neutralized, wanted, trusted, refused}

type group string

const (
	gHooks   group = "Hooks"
	gMonitor group = "core.fsmonitor"
	gFilters group = "Filter drivers"
	gDiff    group = "External diff and textconv"
	gSigning group = "Signing"
	gCreds   group = "Credentials and ssh"
	gOther   group = "Other"
)

// groups are the columns of the table by action, in order.
var groups = []group{gHooks, gMonitor, gFilters, gDiff, gSigning, gCreds, gOther}

// class is one thing that can make git run something. by holds a letter for Read, WriteLocal,
// Network and Commit, in that order. proof is the cell of the document: the tests, and the rows
// of the matrix of the executor, that show it.
type class struct {
	group group
	name  string
	by    [4]letter
	proof string
}

func (c class) letterOf(p gitexec.Profile) letter { return c.by[p-gitexec.Read] }

var classes = []class{
	{gHooks, "pre-commit, prepare-commit-msg, commit-msg, post-commit (the hooks folder git would use: core.hooksPath of the repository, else its hooks folder)",
		[4]letter{neutralized, neutralized, neutralized, wanted},
		"`TestEveryProfileButCommitTurnsTheHooksOff`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (the four hooks, its raw control fires), `TestACommitRunsTheAnnouncedHooksAndNothingElse`, `TestAHookAddedAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestCancellingACommitStopsTheHookAndItsChildren`"},
	{gHooks, "reference-transaction, post-index-change",
		[4]letter{neutralized, neutralized, neutralized, wanted},
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`read/post-index-change/status`, `write-local/reference-transaction/update-ref`, `write-local/post-index-change/add`), `TestTheCommitProfileRunsTheHooksOfTheRepository` (both run from a commit, the raw command is the control)"},
	{gHooks, "post-checkout, post-merge, pre-push",
		[4]letter{neutralized, neutralized, neutralized, unreachable},
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-checkout/switch`, `write-local/post-merge/merge`, `network/pre-push/push`, `write-local/core.hooksPath/switch`), `TestSyncRunsNoHookOfTheRepository`"},
	{gHooks, "hooks declared in the repository's configuration (git 2.54: hook.<name>.command and .event; turned off by name from 2.54, by event too from 2.55)",
		[4]letter{neutralized, neutralized, neutralized, refused},
		"`TestEveryProfileTurnsOffTheHooksOfTheConfiguration`, `TestEachHookTheListingNamesIsTurnedOff`, `TestAWriteSendsTheNameOfEveryHookTheConfigurationDeclares`, `TestAWriteTurnsAHookOffByItsNameAlone`, `TestClassify`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/hook.<name>.command/update-ref`, `write-local/hook.<name>.command/update-ref/include`, `write-local/hook.<name>.command/switch`, `network/hook.<name>.command/push`)"},
	{gHooks, "hooks declared in the user's configuration (git 2.54: hook.<name>.command, announced by name and fingerprinted)",
		[4]letter{neutralized, neutralized, neutralized, trusted},
		"`TestEveryProfileTurnsOffTheHooksOfTheConfiguration`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (`hook.<name>.command`: from git 2.54, its raw control fires), `TestTheFingerprintChangesWhenWhatGitWouldRunChanges`"},
	{gHooks, "a core.hooksPath of the user's own files (system, global): probed, announced and fingerprinted wherever it points",
		[4]letter{neutralized, neutralized, neutralized, trusted},
		"`TestACoreHooksPathOfTheUsersOwnFilesOutsideTheRootsIsProbed`, `TestTheFingerprintKnowsWhoSetCoreHooksPath`, `TestACoreHooksPathOfTheUsersFilesIsNotTrustedWhenItCannotBeSeenInFull`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (`core.hooksPath under ~`)"},
	{gMonitor, "core.fsmonitor",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`read/core.fsmonitor/status`, `write-local/core.fsmonitor/add`, `commit/core.fsmonitor/commit`), `TestEveryProfileSwitchesOffTheCommonVectors`, `TestTheSettingsReachTheProcessesGitStarts`"},
	{gFilters, "clean, smudge and process of the repository's configuration",
		[4]letter{neutralized, refused, refused, refused},
		"`TestTheFormsWithoutAListingCannotStartAFilter`, `TestReadEmptiesEveryFilterDriver`, `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`"},
	{gFilters, "clean, smudge and process of the user's files (git-lfs)",
		[4]letter{neutralized, trusted, unreachable, trusted},
		"`TestReadSkipsTheUsersFilterDriversAndWriteLocalKeepsThem`"},
	{gDiff, "diff.external, diff.<driver>.command, diff.<driver>.textconv",
		[4]letter{neutralized, unreachable, unreachable, unreachable},
		"`TestDiffCommandsForceTheirSwitches`, `TestProfilesNeutraliseTheVectorsTheyMean` (`read/diff.external/diff`, `read/textconv/diff`, `read/diff.command/diff`), `TestNoWriteFormReachesAnExternalDiff`"},
	{gSigning, "the programs of the signature formats and the user's key (a commit.gpgSign or a user.signingkey of the repository makes a commit sign with it)",
		[4]letter{neutralized, neutralized, neutralized, trusted},
		"`TestOnlyTheCommitProfileSigns`, `TestACommitUsesTheUsersOwnSigningProgram`, `TestAReadOfAnSSHSignedCommitIsNeverEndedByBrokenPipe`, `TestNoProgramOfASignatureFormatIsASearchedProgram`, `TestProfilesNeutraliseTheVectorsTheyMean` (`read/gpg.program/log.showSignature`, `write-local/gpg.program/merge with commit.gpgSign`, `write-local/gpg.program/tag with tag.gpgSign`, `commit/gpg.program/commit with commit.gpgSign`)"},
	{gSigning, "a signing program named by the repository's configuration",
		[4]letter{neutralized, neutralized, neutralized, refused},
		"`TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`, `TestClassify`, `TestACommitNeverRunsTheRepositorysSigningProgram`, `commit/gpg.program/commit with commit.gpgSign` of `TestProfilesNeutraliseTheVectorsTheyMean`"},
	{gCreds, "credential.helper of the repository's configuration",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestNetworkStartsTheUsersCredentialHelperAndNotTheRepositorys`, `TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/credential.helper/ls-remote`), `TestTheRepositorysCredentialHelperDoesStartUnderPlainGit` (the control)"},
	{gCreds, "credential.helper of the user's files",
		[4]letter{neutralized, neutralized, trusted, neutralized},
		"`TestNetworkStartsTheUsersCredentialHelperAndNotTheRepositorys`, `TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys`, `TestOnlyNetworkStartsTheUsersCredentialHelper`, `TestNetworkPutsBackTheHelpersOfTheUsersFilesOnly`"},
	{gCreds, "core.askPass, GIT_ASKPASS, SSH_ASKPASS",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.askPass/ls-remote`), `TestTheFixedVariablesAreSet`"},
	{gCreds, "core.sshCommand of the repository",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestNetworkUsesTheUsersSSHCommandAndNotTheRepositorys`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.sshCommand/ls-remote`)"},
	{gCreds, "the user's ssh command (GIT_SSH_COMMAND, core.sshCommand of the user's files), with BatchMode",
		[4]letter{neutralized, neutralized, trusted, neutralized},
		"`TestSSHCommandIsBatchModeAndOnlyNetworkKeepsTheUsersOwn`, `TestNetworkTakesTheSSHCommandOfTheUsersFilesOnly`"},
	{gOther, "remote.<r>.uploadpack, receivepack, core.gitProxy, protocol.ext, ext:: URLs",
		[4]letter{neutralized, unreachable, neutralized, unreachable},
		"`TestTransportProgramsAreForcedByOption`, `TestCheckNetworkRefusesAFetchOfAGroupOrOfNothing`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/uploadpack/fetch`, `network/receivepack/push`, `network/core.gitProxy/ls-remote`, `network/protocol.ext/ls-remote`)"},
	{gOther, "core.alternateRefsCommand",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.alternateRefsCommand/fetch`), `TestEveryProfileSwitchesOffTheCommonVectors`"},
	{gOther, "core.pager, pager.<command>, core.editor",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestAPagerOfTheRepositoryNeverStarts`, `TestTheFixedVariablesAreSet`, `TestACommandCannotOpenTheTerminalOrWriteOnTheScreen`"},
	{gOther, "the program of a merge strategy (pull.twohead, pull.octopus: git-merge-<name>; the audit refuses them too)",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestAMergeStartsNoStrategyProgramTheRepositoryNames`, `TestEveryProfileSwitchesOffTheCommonVectors`, `TestClassify`"},
	{gOther, "merge.<name>.driver",
		[4]letter{unreachable, refused, unreachable, unreachable},
		"`TestClassify`, `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`"},
	{gOther, "merge.<name>.driver of the user's files (a stash apply merges content)",
		[4]letter{unreachable, trusted, unreachable, unreachable},
		"`TestTheUsersOwnMergeDriverRunsDuringAPop`"},
	{gOther, "submodule recursion (submodule.recurse, --no-recurse-submodules)",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestTheRecursionOptionIsForcedWhereGitAcceptsIt`, `TestACallerCannotSpellTheRecursionOption`, `TestGitSeesTheWriteSettingsOfEveryWriteProfile`, `TestEveryProfileSwitchesOffTheCommonVectors`"},
	{gOther, "gc and maintenance (gc.auto, maintenance.auto)",
		[4]letter{neutralized, neutralized, neutralized, neutralized},
		"`TestAWriteStartsNoMaintenance`, `TestGitSeesTheWriteSettingsOfEveryWriteProfile`, `TestEveryProfileSwitchesOffTheCommonVectors`"},
	{gOther, "lazy fetch of a partial clone",
		[4]letter{neutralized, neutralized, wanted, neutralized},
		"`TestOnlyReadSkipsTheIndexLockAndOnlyNetworkMayFetchLazily`, `TestAReadOfAPartialCloneDownloadsNothingOnAnyGit`, `TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit`"},
}

// profileHeading names the four columns of the table by profile.
var profiles = []gitexec.Profile{gitexec.Read, gitexec.WriteLocal, gitexec.Network, gitexec.Commit}

func profileRow(c class) []string {
	row := []string{string(c.group), c.name}
	for _, p := range profiles {
		row = append(row, string(c.letterOf(p)))
	}
	return append(row, c.proof)
}

// cellFor is the cell of a group for an action: every letter any class of the group has in any
// of the profiles the action runs under, written in letterOrder; a dash only when nothing else
// applies.
func cellFor(g group, runs []Run) string {
	seen := map[letter]bool{}
	for _, r := range runs {
		for _, c := range classes {
			if c.group == g {
				seen[c.letterOf(r.Profile)] = true
			}
		}
	}
	var out []string
	for _, l := range letterOrder {
		if seen[l] {
			out = append(out, string(l))
		}
	}
	if len(out) == 0 {
		return string(unreachable)
	}
	return strings.Join(out, "/")
}

// writeActions are the actions of the key table that change a repository, in table order, with
// the keys and stories of their rows.
type writeAction struct {
	action  keymap.GitAction
	keys    []string
	stories []string
}

func writeActions() []writeAction {
	var out []writeAction
	for _, b := range keymap.GitBindings() {
		if b.Effect != keymap.GitWriteLocal && b.Effect != keymap.GitWriteRemote {
			continue
		}
		i := slices.IndexFunc(out, func(w writeAction) bool { return w.action == b.Action })
		if i < 0 {
			out = append(out, writeAction{action: b.Action})
			i = len(out) - 1
		}
		if !slices.Contains(out[i].keys, b.Key) {
			out[i].keys = append(out[i].keys, b.Key)
		}
		if !slices.Contains(out[i].stories, b.Story) {
			out[i].stories = append(out[i].stories, b.Story)
		}
	}
	return out
}

// delivered holds the actions whose sentinel tests exist, with the tests that show it. An action
// absent here is pending: its row says so, with the story that owes the tests. A story that
// delivers an action moves it here in the same change, and the suite checks the tests exist.
var delivered = map[keymap.GitAction]string{
	keymap.ActFetch: "`TestFRunsNoHookOfTheRepository`, `TestSyncRunsNoHookOfTheRepository`, `TestSyncRunsNoProgramTheRepositoryConfigurationNames`, " +
		"`TestFStaysAFastForwardWhateverPullIsConfiguredTo`, `TestFMovesNoTagAndDeletesNoReference`",
	keymap.ActPublish: "`TestZRunsNoHookOfTheRepository`, `TestZPushesOnlyTheCurrentBranch`, `TestZRefusesARemoteThatIsAFolderOfThisMachine`, " +
		"`TestAPushSendsOnlyTheBranchItWasGivenWhateverTheConfigurationSays`, `TestTheConfirmationSaysTheHooksOfThePushDoNotRun`, " +
		"`TestAPushWithTheHookOfGitLFSAndNoLFSFileFollowsGG24a`",
	keymap.ActCreateBranch: "`TestCreateRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringACreation`, `TestTheBranchCreationNeverForces`, `TestNoUpstreamIsSetWhateverTheConfigurationSays`, " +
		"`TestABranchNamedLikeAFileLeavesTheFileUntouched`, `TestCreateAloneIsNotGatedAndCreateAndSwitchIsGatedLikeASwitch`",
	keymap.ActDeleteBranch: "`TestADeleteRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringADeletion`, `TestTheBranchDeletionNeverForces`, `TestNoDeletionOfARemoteBranchIsSpelledAnywhere`, " +
		"`TestDeleteRunsOneSafeDeleteAndTheBranchGoesWithItsConfigurationAndItsReflog`, `TestGitIsTheLastNetWhenTheViewWasWrong`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/branch-delete`, `write-local/hook.<name>.command/branch-delete`)",
	keymap.ActPruneBranches: "`TestPruneRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAPrune`, `TestThePruneNeverForces`, `TestThePruneBuildsNoCommandOfItsOwn`, `TestNoDeletionOfARemoteBranchIsSpelledAnywhere`, " +
		"`TestPruneDeletesTheFrozenListOneSafeDeleteAtATime`, `TestGitRefusingOneBranchDoesNotStopThePrune`, `TestARepositoryLockStopsTheLotAndTheRestIsNotProcessed`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/branch-delete`, `write-local/hook.<name>.command/branch-delete`)",
	keymap.ActTrackBranch: "`TestATrackRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringATrack`, `TestTheTrackNeverForces`, `TestTheRawSwitchCreateTrackThatTheDesignDoesNotUseLeavesTheTargetInTheIndex`, " +
		"`TestWhatTheReadOfTheRefspecsSaysRefusesTheTrackingAndNothingChanges`, `TestTheRunReadsAgainBeforeItWrites`, `TestASetUpstreamThatFailsLeavesTheBranchWithoutUpstreamAndDoesNotSwitch`",
	keymap.ActStage: "`TestAStageRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStage`, `TestTheStageNeverForces`, `TestHostileNamesAreStagedLiterally`, " +
		"`TestTheCleanFilterOfTheRepositoryRefusesWithTheStorySentence`, `TestTheUsersGlobalFilterIsAllowed`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/add`, `write-local/core.fsmonitor/add`, `write-local/hook.<name>.command/add`)",
	keymap.ActUnstage: "`TestAnUnstageRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAnUnstage`, `TestTheStageNeverForces`, " +
		"`TestSpaceUnstagesAndTheContentStaysAsItIs`, `TestSpaceUnstagesOnAnUnbornBranchWithRmCached`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/restore`, `write-local/post-index-change/rm`, `write-local/core.fsmonitor/restore`)",
	keymap.ActStageAll: "`TestAStageRunsNoHookOfTheRepository`, `TestStageAllStagesExactlyTheFrozenPaths`, `TestStageAllNeverForcesAnIgnoredFile`, " +
		"`TestStageAllIsRefusedWhenTheStatusChangedSinceTheConfirmationOpened`, `TestTheStageNeverForces`",
	keymap.ActCommit: "`TestACommitRunsTheAnnouncedHooksAndNothingElse`, `TestTheCommitProfileRunsTheHooksOfTheRepository`, `TestTheCommitProfileStillNeutralisesTheRest`, `TestNoVectorRunsDuringACommit`, `TestACommitNeverStartsAnEditorOrAPager`, " +
		"`TestTheCommitNeverBypassesTheHooksOrSkipsAnyCheck`, `TestOnlyTheCommitUsesTheCommitProfile`, `TestOnlyTheCommitProfileRunsTheHooksOfTheRepository`, `TestARepositoryThatNamesAProgramIsRefusedByTheAuditBeforeAnyCommit`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`commit/filter.clean/commit`, `commit/core.fsmonitor/commit`), " +
		"`TestACommitUsesTheUsersOwnSigningProgram`, `TestACommitNeverRunsTheRepositorysSigningProgram`, `TestASignatureThatNeedsAPromptWritesNothingOnTheTerminal`, `TestALocalSigningProgramIsRefusedBeforeGitAndNeverRuns`",
	keymap.ActStash: "`TestStashPushRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStash`, `TestStashPushNeverForcesNorTakesTheIgnoredFiles`, `TestOnlyStashPushRunsWithoutLiteralPathspecs`, " +
		"`TestAStashRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStashThroughTheView`, `TestAStashStartsThreeGitCommandsInOrderAndNothingElse`, " +
		"`TestAStashRecordsNothingWhenAForeignEntryTookTheNewestPlaceBeforeTheRead`, `TestAStashRecordsNothingWhenTheHeadOfTheStackDidNotMove`, " +
		"`TestAStashRecordsNothingWhenTheSubjectDoesNotEndWithOurMessage`, `TestAStashFromALinkedWorktreeLandsInTheCommonStackAndTheCommonMemory`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/stash-push`, `write-local/hook.<name>.command/stash-push`, `write-local/post-index-change/stash-push`, `write-local/core.fsmonitor/stash-push`)",
	keymap.ActDrop: "`TestStashDropRunsNoHookOfTheRepository`, `TestStashClearIsNoFormOfAnyProfile`, `TestADropRunsNoHookOfTheRepositoryThroughTheView`, " +
		"`TestNoVectorRunsDuringADropThroughTheView`, `TestADropStartsOneWriteAndNamesTheRankReadJustBefore`, `TestTheViewNeverClearsTheStash`, `TestADropNeverTouchesAForeignEntry`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/stash-drop`, `write-local/hook.<name>.command/stash-drop`)",
	keymap.ActPop: "`TestStashApplyRunsNoHookOfTheRepository`, `TestStashPopIsNoFormOfAnyProfile`, `TestAPopRunsNoHookOfTheRepositoryThroughTheView`, " +
		"`TestNoVectorRunsDuringAPopThroughTheView`, `TestALocalMergeDriverRefusesThePopAndNeverRuns`, `TestALocalSmudgeFilterRefusesThePopAndNeverRuns`, " +
		"`TestTheUsersOwnMergeDriverRunsDuringAPop`, `TestAPopRoutedToLFSWithoutGitLFSIsRefused`, " +
		"`TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/stash-apply`, `write-local/core.fsmonitor/stash-apply`, `write-local/hook.<name>.command/stash-apply`)",
	keymap.ActSwitchBranch: "`TestASwitchRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringASwitch`, `TestTheSwitchNeverForces`, `TestASwitchThatWouldOverwriteAChangedFileIsRefusedAndChangesNothing`, `TestAnIgnoredFileTheOtherBranchTracksIsNeverReplaced`, `TestAnIgnoredFileTheTargetTracksIsRefusedBeforeGitAndStaysIntact`, `TestABranchThatRoutesAFileToLFSIsRefusedWithoutGitLFS`, `TestABranchThatRoutesAFileToAnotherDriverIsRefused`, `TestABranchNamedLikeAModifiedFileNeverRestoresIt`",
}

func runsCell(runs []Run) string {
	var parts []string
	for _, r := range runs {
		parts = append(parts, "`"+r.Sub+"` ("+r.Profile.String()+")")
	}
	return strings.Join(parts, ", ")
}

func actionRow(w writeAction) []string {
	runs, _ := ActionRuns(w.action)
	keys := make([]string, len(w.keys))
	for i, k := range w.keys {
		keys[i] = "`" + k + "`"
	}
	row := []string{string(w.action), strings.Join(keys, ", "), runsCell(runs)}
	for _, g := range groups {
		row = append(row, cellFor(g, runs))
	}
	tests, ok := delivered[w.action]
	if !ok {
		tests = "pending (" + strings.Join(w.stories, ", ") + ")"
	}
	return append(row, tests)
}

// --- the document ---

var gitDocPath = filepath.Join("..", "..", "..", "docs", "architecture", "git-graph.md")

const whatRunsHeading = "## What runs, action by action"

func whatRunsSection(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(gitDocPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "\n"+whatRunsHeading)
	if start < 0 {
		t.Fatalf("docs/architecture/git-graph.md has no %q section", whatRunsHeading)
	}
	rest := text[start+1:]
	if end := strings.Index(rest[len(whatRunsHeading):], "\n## "); end >= 0 {
		rest = rest[:len(whatRunsHeading)+end]
	}
	return rest
}

// sectionTables returns the body rows of the table under each "### " heading, each as its
// trimmed cells; the header and the separator are left out.
func sectionTables(section string) map[string][][]string {
	out := map[string][][]string{}
	heading, seen := "", 0
	for _, line := range strings.Split(section, "\n") {
		if h, ok := strings.CutPrefix(line, "### "); ok {
			heading, seen = strings.TrimSpace(h), 0
			continue
		}
		if heading == "" || !strings.HasPrefix(line, "|") {
			continue
		}
		seen++
		if seen <= 2 { // the header and the separator
			continue
		}
		raw := strings.Split(strings.TrimSpace(line), "|")
		raw = raw[1 : len(raw)-1]
		cells := make([]string, len(raw))
		for i, c := range raw {
			cells[i] = strings.TrimSpace(c)
		}
		out[heading] = append(out[heading], cells)
	}
	return out
}

func joinRows(rows [][]string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.Join(r, " | ")
	}
	return out
}

// --- the tests ---

// An action of the key table that writes declares the commands it starts, and nothing else
// does: a read or a navigation starts none here, a write that declares none is a write nobody
// has said what runs for.
func TestEveryWriteActionOfTheKeyTableDeclaresWhatItRuns(t *testing.T) {
	writes := map[keymap.GitAction]bool{}
	for _, w := range writeActions() {
		writes[w.action] = true
		runs, ok := ActionRuns(w.action)
		if !ok || len(runs) == 0 {
			t.Errorf("%q writes and declares no command (actionRuns): say which commands it starts, and add its row to the table what runs", w.action)
		}
		for _, r := range runs {
			if r.Profile == gitexec.Read {
				t.Errorf("%q: %q runs under Read, which is no write", w.action, r.Sub)
			}
			if !gitexec.Allows(r.Profile, r.Sub) {
				t.Errorf("%q: the %s profile does not list %q: add it to the closed list of the executor, with the story that needs it", w.action, r.Profile, r.Sub)
			}
		}
	}
	for a := range actionRuns {
		if !writes[a] {
			t.Errorf("%q declares commands and the key table does not say it writes", a)
		}
	}
	for _, a := range DeclaredActions() {
		if _, ok := actionRuns[a]; ok == !writes[a] {
			t.Errorf("%q: its declaration of commands and its effect in the key table disagree", a)
		}
	}
}

// Every write action has a row in the table by action of the document, the row is the one the
// declaration gives, and so is every row of the table by profile. The failure message prints
// the rows the document must hold.
func TestTheDocumentSaysWhatEveryWriteActionRuns(t *testing.T) {
	tables := sectionTables(whatRunsSection(t))

	var wantProfile [][]string
	for _, c := range classes {
		wantProfile = append(wantProfile, profileRow(c))
	}
	var wantAction [][]string
	for _, w := range writeActions() {
		wantAction = append(wantAction, actionRow(w))
	}
	for heading, want := range map[string][][]string{"By profile": wantProfile, "By action": wantAction} {
		got, expected := joinRows(tables[heading]), joinRows(want)
		if !slices.Equal(got, expected) {
			var b strings.Builder
			for _, r := range expected {
				b.WriteString("| " + r + " |\n")
			}
			t.Errorf("the table %q of %s does not say what the declaration says; its rows must be:\n%s", heading, whatRunsHeading, b.String())
		}
	}
}

// The letters are the four of the document and the dash, every class says something for every
// profile, and a class names its proof.
func TestEveryClassOfWhatRunsHasALetterPerProfileAndAProof(t *testing.T) {
	valid := []letter{neutralized, wanted, trusted, refused, unreachable}
	for _, c := range classes {
		for i, l := range c.by {
			if !slices.Contains(valid, l) {
				t.Errorf("%q: profile %d has the letter %q", c.name, i, l)
			}
		}
		if !slices.Contains(groups, c.group) {
			t.Errorf("%q: the group %q is not a column of the table by action", c.name, c.group)
		}
		if !strings.Contains(c.proof, "`Test") {
			t.Errorf("%q names no test as its proof", c.name)
		}
	}
	// Read never runs a program on purpose, and a write that is not a commit runs none of the
	// repository's hooks: the two statements the rest of the document rests on
	for _, c := range classes {
		if c.letterOf(gitexec.Read) == wanted && c.group != gOther {
			t.Errorf("%q: a read runs it on purpose", c.name)
		}
		if c.group == gHooks && c.letterOf(gitexec.Commit) == wanted && c.letterOf(gitexec.WriteLocal) == wanted {
			t.Errorf("%q: a write that is not a commit runs the repository's hooks", c.name)
		}
	}
}

var (
	testName   = regexp.MustCompile("`(Test[A-Za-z0-9_]+)`")
	matrixName = regexp.MustCompile("`((?:read|write-local|network|commit)/[^`]+)`")
	testFunc   = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)
)

// Every test the section names exists, and every row of the matrix of the executor it names is
// one of its rows: a renamed test leaves the document saying something nothing proves.
func TestEveryTestTheTableNamesExists(t *testing.T) {
	root := filepath.Join("..", "..", "..", "internal")
	have := map[string]bool{}
	var matrix string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range testFunc.FindAllStringSubmatch(string(b), -1) {
			have[m[1]] = true
		}
		if filepath.Base(path) == "matrix_test.go" && strings.Contains(path, "gitexec") {
			matrix = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if matrix == "" {
		t.Fatal("the matrix of the executor was not found")
	}
	section := whatRunsSection(t)
	var missing []string
	for _, m := range testName.FindAllStringSubmatch(section, -1) {
		if !have[m[1]] {
			missing = append(missing, m[1])
		}
	}
	for _, m := range matrixName.FindAllStringSubmatch(section, -1) {
		if !strings.Contains(matrix, `name: "`+m[1]+`"`) {
			missing = append(missing, m[1])
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("the table names tests or rows of the matrix that do not exist: %v", slices.Compact(missing))
	}
	for _, c := range classes {
		for _, m := range testName.FindAllStringSubmatch(c.proof, -1) {
			if !have[m[1]] {
				t.Errorf("%q: %s does not exist", c.name, m[1])
			}
		}
	}
	for a, tests := range delivered {
		for _, m := range testName.FindAllStringSubmatch(tests, -1) {
			if !have[m[1]] {
				t.Errorf("%q: the sentinel test %s does not exist", a, m[1])
			}
		}
	}
}

// A row that says "pending" names the story that owes the tests, which is the story of the
// action in the key table: the row cannot stay pending after its story is delivered without
// someone moving the action to delivered.
func TestAPendingRowNamesTheStoryThatOwesItsTests(t *testing.T) {
	for _, w := range writeActions() {
		row := actionRow(w)
		last := row[len(row)-1]
		if _, ok := delivered[w.action]; ok {
			continue
		}
		if !strings.HasPrefix(last, "pending (GG-") {
			t.Errorf("%q: the sentinel tests are %q, want pending with its story", w.action, last)
		}
	}
}

// F is the fetch and then `merge --ff-only`, never `git pull` (GG-22): no action declares a pull, no profile of the
// executor allows one, and the key table has no key for it. The static half, which reads the source of the key's
// code, is TestTheViewNeverPulls (internal/engineguard).
func TestNoActionRunsAPullAndNoProfileAllowsOne(t *testing.T) {
	for _, a := range DeclaredActions() {
		runs, _ := ActionRuns(a)
		for _, r := range runs {
			if strings.HasPrefix(r.Sub, "pull") {
				t.Errorf("the action %q declares %q", a, r.Sub)
			}
		}
	}
	for _, p := range []gitexec.Profile{gitexec.Read, gitexec.WriteLocal, gitexec.Network, gitexec.Commit} {
		if gitexec.Allows(p, "pull") {
			t.Errorf("the profile %s allows pull", p)
		}
	}
	fetch, _ := ActionRuns(keymap.ActFetch)
	if len(fetch) != 2 || fetch[0].Sub != "fetch" || fetch[0].Profile != gitexec.Network || fetch[1].Sub != "merge" || fetch[1].Profile != gitexec.WriteLocal {
		t.Errorf("F runs %v, want a fetch of the Network profile and a merge of WriteLocal", fetch)
	}
	for _, b := range keymap.GitBindings() {
		if strings.Contains(strings.ToLower(string(b.Action)), "pull") {
			t.Errorf("the key %q is a pull: %q", b.Key, b.Action)
		}
	}
}
