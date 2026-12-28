package gitgraph

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// expectedLevel is the level each reason is posted at. Warn is the level of an action that
// cannot be honoured as asked while nothing failed; Info is a fact; Error is a failure.
var expectedLevel = map[Code]components.Level{
	CodeGitAbsent:             components.LevelWarning,
	CodeGitTooOld:             components.LevelWarning,
	CodeGitVersionUnread:      components.LevelWarning,
	CodeWorktreesNeedNewerGit: components.LevelWarning,
	CodeNotARepository:        components.LevelWarning,
	CodeFolderGone:            components.LevelWarning,
	CodeAuditRefused:          components.LevelWarning,
	CodeAuditUnread:           components.LevelError,
	CodeOperationRunning:      components.LevelWarning,
	CodeRepositoryChanged:     components.LevelWarning,
	CodeLockHeld:              components.LevelError,
	CodeCheckFailed:           components.LevelError,
	CodeLFSNotInstalled:       components.LevelWarning,
	CodeLFSMayDownload:        components.LevelInfo,
	CodeSubmodulesNotUpdated:  components.LevelInfo,
	CodeWritesNeedLinux:       components.LevelWarning,
	CodeHeadDetached:          components.LevelWarning,
	CodeNoUpstream:            components.LevelWarning,
	CodeNoCommit:              components.LevelWarning,
	CodeBareRepository:        components.LevelWarning,
	CodeBranchElsewhere:       components.LevelWarning,
	CodeAlreadyOn:             components.LevelWarning,
	CodeBranchNotFound:        components.LevelWarning,
	CodeBranchNameUnsafe:      components.LevelWarning,
	CodeOperationInProgress:   components.LevelWarning,
	CodeConflictsUnresolved:   components.LevelWarning,
	CodeSwitchPartialClone:    components.LevelWarning,
	CodeSwitchOverwrite:       components.LevelWarning,
	CodeSwitchUnchecked:       components.LevelWarning,
	CodeSwitchUnreadable:      components.LevelWarning,
	CodeSwitchIncomplete:      components.LevelError,
	CodeSwitchFileInUse:       components.LevelError,
	CodeSwitchPathTooLong:     components.LevelError,
	CodeSwitchFileFailed:      components.LevelError,
	CodeSwitchPartial:         components.LevelError,
	CodeSwitchUnchanged:       components.LevelError,
	CodeSwitchSubmodule:       components.LevelWarning,
	CodeSwitchLFSConfig:       components.LevelWarning,
	CodeSwitchIgnored:         components.LevelWarning,
	CodeSwitchFilter:          components.LevelWarning,
	CodeSwitchAttributes:      components.LevelWarning,
	CodeLocalChanges:          components.LevelWarning,
	CodeDiverged:              components.LevelWarning,
	CodeDivergedFetched:       components.LevelWarning,
	CodeRemoteNotFetchable:    components.LevelWarning,
	CodeCannotReach:           components.LevelError,
	CodeSSHKey:                components.LevelError,
	CodeAuthInteraction:       components.LevelError,
	CodeAuthInteractionWindow: components.LevelError,
	CodeNetworkTimeout:        components.LevelError,
	CodeAuthOrNetwork:         components.LevelError,
	CodeForgeRedirected:       components.LevelError,
	CodePushNoUpstream:        components.LevelWarning,
	CodePushUpstreamGone:      components.LevelWarning,
	CodeRemoteNotPushable:     components.LevelWarning,
	CodePushRemoteDiffers:     components.LevelWarning,
	CodePushDiverged:          components.LevelWarning,
	CodeNothingToPush:         components.LevelWarning,
	CodePushLFS:               components.LevelError,
	CodePushLFSUnchecked:      components.LevelError,
	CodePushRejectedBehind:    components.LevelWarning,
	CodePushRemoteRefused:     components.LevelError,
	CodeCommitsNotDeleted:     components.LevelWarning,
	CodeOnlyChangesStages:     components.LevelWarning,
	CodeChangesNotDropped:     components.LevelWarning,
	CodeSelectFileForDiff:     components.LevelWarning,
	CodeRemoteNotDeleted:      components.LevelWarning,
	CodeTagNotDeleted:         components.LevelWarning,
	CodeTagNoAction:           components.LevelWarning,
	CodeNotOurStash:           components.LevelWarning,
	CodeOnlyBranchesPrunes:    components.LevelWarning,
	CodeBranchExists:          components.LevelWarning,
	CodeBranchNameConflict:    components.LevelWarning,
	CodeBranchNameRefused:     components.LevelError,
	CodeBranchNotCreated:      components.LevelError,
	CodeCreatedNotSwitched:    components.LevelWarning,
	// GG-30: tracking a remote branch
	CodeLocalBranchExists:      components.LevelWarning,
	CodeRemoteNotTrackable:     components.LevelWarning,
	CodeCreatedNotTracked:      components.LevelError,
	CodeBranchDeleteCurrent:    components.LevelWarning,
	CodeBranchNotMerged:        components.LevelWarning,
	CodeBranchNotInUpstream:    components.LevelWarning,
	CodeBranchUnpushed:         components.LevelWarning,
	CodeBranchUpstreamGone:     components.LevelWarning,
	CodeBranchDeleteNameUnsafe: components.LevelWarning,
	CodeBranchDeleteUnmerged:   components.LevelWarning,
	CodeBranchNotDeleted:       components.LevelError,
	// GG-29b: the prune of the merged branches
	CodeBranchPruneNothing:        components.LevelInfo,
	CodeBranchPruneNothingKept:    components.LevelInfo,
	CodeBranchPruneDefaultUnknown: components.LevelWarning,
	// GG-31: staging and unstaging
	CodeStageCleanFilter:      components.LevelError,
	CodeStageConflict:         components.LevelWarning,
	CodeStageSubmoduleMissing: components.LevelWarning,
	CodeUnstageUnbornChanged:  components.LevelWarning,
	CodeNothingToStage:        components.LevelInfo,
	CodeStageStatusIncomplete: components.LevelWarning,
	CodeStageIgnored:          components.LevelWarning,
	CodeStageLineEndings:      components.LevelError,
	CodeStagePathTooLong:      components.LevelError,
	CodeStageFailed:           components.LevelError,
	CodeUnstageFailed:         components.LevelError,
	// GG-32: the commit
	CodeCommitUnmerged:     components.LevelWarning,
	CodeNothingStaged:      components.LevelWarning,
	CodeIdentityUnset:      components.LevelWarning,
	CodeCommitHooksUnknown: components.LevelWarning,
	// GG-34: signing (commit-signing is gone)
	CodeCommitSigningProgram:       components.LevelWarning,
	CodeCommitSigningPassphrase:    components.LevelError,
	CodeCommitSigningPassphraseSSH: components.LevelError,
	CodeCommitSigningFailed:        components.LevelError,
	CodeCommitNotMade:              components.LevelError,
	// GG-33a: a commit whose hooks run
	CodeCommitHookFailed:        components.LevelError,
	CodeCommitHookSignal:        components.LevelError,
	CodeCommitHookNotStarted:    components.LevelError,
	CodeCommitHookFailedUnnamed: components.LevelError,
	CodeCommittedHookFailed:     components.LevelWarning,
	CodeCommitHeadUnexpected:    components.LevelWarning,
	CodeCommitHookIndexChanged:  components.LevelWarning,
	CodeCommitHookModifiedFiles: components.LevelWarning,
	CodeCommitHookSkipped:       components.LevelInfo,
	CodeCommitHookAddedFiles:    components.LevelInfo,
	CodeCommitHooksIncomplete:   components.LevelInfo,
	// GG-33b: a commit stopped with esc, or whose hook asked for a terminal
	CodeCommitHookInteraction:    components.LevelError,
	CodeCommittedHookInteraction: components.LevelWarning,
	CodeCommitHooksStopped:       components.LevelInfo,
	CodeCommittedHooksStopped:    components.LevelWarning,
	CodeCommitStoppedLockLeft:    components.LevelWarning,
	CodeNoHookOutput:             components.LevelWarning,
	CodeOnlyChangesHookOutput:    components.LevelWarning,
	// GG-35: a stash
	CodeNothingToStash:       components.LevelWarning,
	CodeStashNotRecorded:     components.LevelWarning,
	CodeStashFailedUnchanged: components.LevelError,
	CodeStashFailedChanged:   components.LevelError,
	// GG-36a: a drop of a stash entry
	CodeStashGone:             components.LevelWarning,
	CodeStashDroppedOther:     components.LevelError,
	CodeStashDropFailed:       components.LevelError,
	CodeStashMemoryUnread:     components.LevelWarning,
	CodeStashRecordNotUpdated: components.LevelWarning,
	// GG-36b: a pop of a stash entry
	CodeStashLocalChanges:         components.LevelWarning,
	CodeStashIgnoredInWay:         components.LevelWarning,
	CodeStashApplyConflict:        components.LevelError,
	CodeStashApplyFailedUnchanged: components.LevelError,
	CodeStashApplyFailedChanged:   components.LevelError,
	CodeStashAppliedNotDropped:    components.LevelError,
	CodeStashAppliedDroppedOther:  components.LevelError,
	CodeStashAppliedEntryGone:     components.LevelWarning,
}

func TestEveryReasonHasALevelAndNoneIsMissingFromTheExpectation(t *testing.T) {
	seen := map[Code]bool{}
	for _, e := range Entries() {
		if seen[e.Code] {
			t.Errorf("code %q is registered twice", e.Code)
		}
		seen[e.Code] = true
		want, ok := expectedLevel[e.Code]
		if !ok {
			t.Errorf("code %q has no expected level in the test: say which level it is posted at", e.Code)
			continue
		}
		if e.Level != want {
			t.Errorf("code %q is at level %v, want %v", e.Code, e.Level, want)
		}
	}
	for code := range expectedLevel {
		if !seen[code] {
			t.Errorf("the test expects code %q, which the registry does not hold", code)
		}
	}
}

// Criterion 1: a table-driven test iterates the registry; every reason makes a non-empty
// message in components.FooterMessage at its level.
func TestEveryReasonPostsAMessageAtItsLevel(t *testing.T) {
	for _, e := range Entries() {
		t.Run(string(e.Code), func(t *testing.T) {
			r := e.Sample()
			if r.Code != e.Code || r.Level != e.Level {
				t.Fatalf("the sample is %+v for entry %+v", r, e)
			}
			if strings.TrimSpace(r.Text) == "" {
				t.Fatal("empty text")
			}
			if strings.Contains(r.Text, "%") {
				t.Errorf("text %q still holds a verb", r.Text)
			}
			var f components.FooterMessage
			cmd := r.Post(&f)
			if f.Text() != r.Text {
				t.Errorf("footer text = %q, want %q", f.Text(), r.Text)
			}
			if f.Level() != e.Level {
				t.Errorf("footer level = %v, want %v", f.Level(), e.Level)
			}
			if cmd == nil {
				t.Error("no expiry timer: a message set without its timer never clears (Rule 128)")
			}
			// The same text, as a state with no timer.
			st := r.Status()
			if st.Text != r.Text || st.Level != e.Level {
				t.Errorf("status = %+v", st)
			}
		})
	}
}

// US English, a sentence a user can read: no internal word, no placeholder, no story number,
// no leftover of the table of the document.
var internalWords = regexp.MustCompile(`(?i)\b(plan|todo|fixme|gg-\d+|gx-\d+|devdesk-\d+|oc-\d+|gitexec|gitaudit|keymap|registry|story|stories)\b`)

func TestNoReasonNamesSomethingInternal(t *testing.T) {
	for _, e := range Entries() {
		text := e.Sample().Text
		if m := internalWords.FindString(text); m != "" {
			t.Errorf("%s: %q holds the internal word %q", e.Code, text, m)
		}
		if text != strings.TrimSpace(text) || strings.ContainsAny(text, "\n\r\t") {
			t.Errorf("%s: %q is not one clean line", e.Code, text)
		}
		if strings.HasSuffix(text, ".") && !strings.Contains(text, " — ") {
			t.Errorf("%s: %q ends with a full stop: the footer sentences do not", e.Code, text)
		}
		// A British spelling would break Rule 129.
		for _, w := range []string{"colour", "behaviour", "initialise", "favour", "centre", "grey "} {
			if strings.Contains(strings.ToLower(text), w) {
				t.Errorf("%s: %q is not US English (%s)", e.Code, text, w)
			}
		}
	}
}

func TestTheSentencesTheStoriesFix(t *testing.T) {
	tests := []struct {
		got  string
		want string
	}{
		{ReasonGitAbsent.Text, "Git is not installed or not on the PATH"},
		{GitTooOld(gitversion.Version{Major: 2, Minor: 30, Patch: 2}).Text, "Git 2.30.2 is too old: DevDesk needs 2.32 or later"},
		{ReasonNotARepository.Text, "Not a git repository"},
		{ReasonFolderGone.Text, "Folder no longer exists"},
		{ReasonOperationRunning.Text, "An operation is already running on this repository"},
		{ReasonRepositoryChanged.Text, "Repository changed since it was displayed — refreshed, try again"},
		{LockHeld("index.lock").Text, "Another git process is running in this repository (index.lock)"},
		{LFSNotInstalled(gitread.LFSUse{Files: 3, Complete: true}).Text, "Git LFS is not installed: 3 file(s) would not be restored correctly"},
		{LFSNotInstalled(gitread.LFSUse{Files: 3}).Text, "Git LFS is not installed: some files would not be restored correctly"},
		{ReasonLFSMayDownload.Text, "This action may download LFS files from the network"},
		{ReasonSubmodulesNotUpdated.Text, "Submodules are not updated by DevDesk"},
		{LockHeld("refs/heads/x.lock").Text, "Another git process is running in this repository (refs/heads/x.lock)"},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	if got, want := ReasonGitVersionUnreadable.Text, "Cannot read the git version — DevDesk needs "+gitversion.Minimum.MajorMinor()+" or later"; got != want {
		t.Errorf("unreadable version: %q, want %q", got, want)
	}
}

func TestTheMinimumInTheSentenceIsTheMinimumOfTheVersionPackage(t *testing.T) {
	text := GitTooOld(gitversion.Version{Major: 1, Minor: 8, Patch: 0}).Text
	if !strings.HasSuffix(text, "needs "+gitversion.Minimum.MajorMinor()+" or later") {
		t.Errorf("text = %q", text)
	}
}

// The audit's finding carries its own sentence, which is the refusal's text.
func TestTheAuditRefusalCarriesTheMessageOfTheFinding(t *testing.T) {
	f := gitaudit.Finding{Key: "foo.bar", Class: gitaudit.Unknown, Origin: gitaudit.OriginLocal, Count: 1}
	r := AuditRefused(f)
	if r.Text != f.Message() {
		t.Errorf("text = %q, want the message %q", r.Text, f.Message())
	}
	if !strings.Contains(r.Text, "foo.bar") {
		t.Errorf("the refusal does not name the key: %q", r.Text)
	}
	if r.Code != CodeAuditRefused || r.Level != components.LevelWarning {
		t.Errorf("refusal = %+v", r)
	}
	refused := gitaudit.Finding{Key: "core.fsmonitor", Class: gitaudit.Refused, Reason: gitaudit.ReasonUnreadable}
	if r := AuditRefused(refused); r.Code != CodeAuditUnread || r.Level != components.LevelError {
		t.Errorf("an unreadable configuration is %+v, want an Error", r)
	}
	if r := AuditUnread(); r.Code != CodeAuditUnread || r.Level != components.LevelError {
		t.Errorf("AuditUnread = %+v", r)
	}
}

// Criterion 4: a cause names the resource, and a secret is never shown.
func TestAResourceIsNamedAndASecretIsMasked(t *testing.T) {
	r := CannotReach("https://user:s3cr3t@example.com/team/app.git?token=abc#frag", gitnet.ReasonRefused)
	for _, leak := range []string{"s3cr3t", "user:", "token=abc", "frag"} {
		if strings.Contains(r.Text, leak) {
			t.Errorf("the refusal leaks %q: %q", leak, r.Text)
		}
	}
	if !strings.Contains(r.Text, "example.com/team/app.git") {
		t.Errorf("the refusal does not name the remote: %q", r.Text)
	}
	if !strings.Contains(r.Text, "***@") {
		t.Errorf("the userinfo is not marked as masked: %q", r.Text)
	}

	branch := BranchElsewhere("feature/x", "/srv/wt")
	if !strings.Contains(branch.Text, "feature/x") {
		t.Errorf("the branch is not named: %q", branch.Text)
	}
}

func TestAResourceIsDrawableAndBounded(t *testing.T) {
	hostile := "evil\x1b[31m\x1b]0;title\x07 \u202e\nname" + strings.Repeat("x", 500)
	for _, r := range []Refusal{BranchElsewhere(hostile, hostile), CannotReach(hostile, gitnet.ReasonRefused), AuditRefused(gitaudit.Finding{Key: hostile, Class: gitaudit.Unknown, Count: 1})} {
		for _, c := range r.Text {
			if c < 0x20 || c == 0x7f || c == 0x202e {
				t.Errorf("%s: control or bidi character %U in %q", r.Code, c, r.Text)
			}
		}
		if strings.Contains(r.Text, "\x1b") || strings.Contains(r.Text, "title") && strings.Contains(r.Text, "]0;") {
			t.Errorf("%s: an escape sequence survives in %q", r.Code, r.Text)
		}
		if n := len([]rune(r.Text)); n > 300 {
			t.Errorf("%s: %d runes in a footer line", r.Code, n)
		}
	}
}

// A lock is named by where it is, and the name is a reference the repository chose: drawable and
// bounded like every other name, and "a lock file" when git did not say where.
func TestALockIsNamedByItsPlaceAndTheNameIsDrawable(t *testing.T) {
	hostile := "refs/heads/evil\x1b[31m\x1b]0;title\x07\u202e\n" + strings.Repeat("x", 500) + ".lock"
	r := LockHeld(hostile)
	if r.Code != CodeLockHeld || r.Level != components.LevelError {
		t.Errorf("refusal = %+v", r)
	}
	for _, c := range r.Text {
		if c < 0x20 || c == 0x7f || c == 0x202e {
			t.Errorf("control or bidi character %U in %q", c, r.Text)
		}
	}
	if strings.Contains(r.Text, "\x1b") || len([]rune(r.Text)) > 200 {
		t.Errorf("an escape sequence or an unbounded name in %q", r.Text)
	}
	if got := LockHeld("").Text; got != "Another git process is running in this repository (a lock file)" {
		t.Errorf("no place known: %q", got)
	}
	// it survives the trip through a message and a text that is not its sentence does not
	if c, ok := LockHeld("index.lock").Checked(); !ok || c.Text != "Another git process is running in this repository (index.lock)" {
		t.Errorf("Checked = %+v, %v", c, ok)
	}
	forged := Refusal{Code: CodeLockHeld, Level: components.LevelError, Text: "Delete everything (index.lock)"}
	if _, ok := forged.Checked(); ok {
		t.Error("a text that is not the sentence of the entry was taken for it")
	}
}

func TestAVerbInASubjectIsNotInterpreted(t *testing.T) {
	r := BranchElsewhere("100%s%d%v", "/srv/100%s")
	if !strings.Contains(r.Text, "100%s%d%v") {
		t.Errorf("a name holding verbs was reinterpreted: %q", r.Text)
	}
}

// Criterion 1: no reason is shown anywhere but the footer or the reason of a greyed key. The
// registry draws nothing itself: it imports no style.
func TestTheRegistryDrawsNothing(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.Contains(p, "lipgloss") || strings.HasSuffix(p, "/ui/theme") {
				t.Errorf("%s imports %s: a reason is drawn by the footer, never by the registry", name, p)
			}
		}
	}
}

// --- the cells of the table ---

// The sentences of the greyed cells are the table's own; the registry holds them as reasons
// and the test fails on either side that the other does not know.
func TestEveryGreyedCellOfTheTableIsAReasonOfTheRegistry(t *testing.T) {
	for _, g := range keymap.GitGreys() {
		r, ok := CellRefusal(g)
		if !ok {
			t.Errorf("%s at %s on %s: %q is not a reason of the registry", g.Key, g.Level, g.On, g.Reason)
			continue
		}
		if r.Text != g.Reason {
			t.Errorf("%s at %s on %s: registry says %q, table says %q", g.Key, g.Level, g.On, r.Text, g.Reason)
		}
		if r.Level != components.LevelWarning {
			t.Errorf("%q is at level %v: pressing a greyed key is a Warn (Rule 130)", r.Text, r.Level)
		}
	}
}

func TestEveryCellReasonOfTheRegistryIsUsedByTheTable(t *testing.T) {
	used := map[string]bool{}
	for _, g := range keymap.GitGreys() {
		used[g.Reason] = true
	}
	for _, e := range Entries() {
		if e.Scope != ScopeCell {
			continue
		}
		if !used[e.Sample().Text] {
			t.Errorf("%s (%q) is a cell reason that no greyed cell of the table uses", e.Code, e.Sample().Text)
		}
	}
}

func TestACellReasonIsOnlyForACell(t *testing.T) {
	cells := 0
	for _, e := range Entries() {
		if e.Scope == ScopeCell {
			cells++
		}
	}
	distinct := map[string]bool{}
	for _, g := range keymap.GitGreys() {
		distinct[g.Reason] = true
	}
	if cells != len(distinct) {
		t.Errorf("%d cell reasons for %d distinct sentences in the table", cells, len(distinct))
	}
}

// --- criterion 5: an action added with no refusal fails the suite ---

func tableActions() []keymap.GitAction {
	var out []keymap.GitAction
	for _, b := range keymap.GitBindings() {
		if !slices.Contains(out, b.Action) {
			out = append(out, b.Action)
		}
	}
	return out
}

func TestEveryActionOfTheTableDeclaresItsRefusals(t *testing.T) {
	for _, a := range tableActions() {
		if _, declared := ActionRefusals(a); !declared {
			t.Errorf("action %q has no declaration of its refusals: list the reasons it can meet, or declare it never refused", a)
		}
	}
}

func TestEveryDeclaredRefusalIsARegisteredReason(t *testing.T) {
	for _, a := range tableActions() {
		codes, _ := ActionRefusals(a)
		for _, c := range codes {
			if _, ok := Lookup(c); !ok {
				t.Errorf("action %q lists %q, which is not in the registry", a, c)
			}
		}
	}
}

func TestADeclarationNeverOutlivesItsAction(t *testing.T) {
	actions := tableActions()
	for _, a := range DeclaredActions() {
		if !slices.Contains(actions, a) {
			t.Errorf("%q is declared and is not an action of the table", a)
		}
	}
}

func TestEveryWriteMeetsThePlatformAndTheAudit(t *testing.T) {
	for _, b := range keymap.GitBindings() {
		if b.Effect != keymap.GitWriteLocal && b.Effect != keymap.GitWriteRemote {
			continue
		}
		codes, _ := ActionRefusals(b.Action)
		for _, must := range []Code{CodeWritesNeedLinux, CodeAuditRefused, CodeAuditUnread} {
			if !slices.Contains(codes, must) {
				t.Errorf("%s (%q) is a write and does not list %q", b.Key, b.Action, must)
			}
		}
	}
}

func TestAnActionThatIsNeverGreyedIsNeverRefused(t *testing.T) {
	for _, b := range keymap.GitBindings() {
		if !strings.HasPrefix(b.When, "Never greyed") {
			continue
		}
		if codes, _ := ActionRefusals(b.Action); len(codes) != 0 {
			t.Errorf("%s (%q) is never greyed and lists %v", b.Key, b.Action, codes)
		}
	}
}

func TestAnActionThatIsGreyedOrRefusedListsAReason(t *testing.T) {
	for _, b := range keymap.GitBindings() {
		if strings.HasPrefix(b.When, "Never greyed") || b.Effect == keymap.GitRead || b.Effect == keymap.GitNavigate {
			continue
		}
		if codes, _ := ActionRefusals(b.Action); len(codes) == 0 {
			t.Errorf("%s (%q) says when it is refused (%q) and lists no reason", b.Key, b.Action, b.When)
		}
	}
}

func TestNoReasonOfTheRegistryIsOrphaned(t *testing.T) {
	used := map[Code]bool{}
	for _, a := range DeclaredActions() {
		codes, _ := ActionRefusals(a)
		for _, c := range codes {
			used[c] = true
		}
	}
	for _, e := range Entries() {
		// A cell reason belongs to the table, and a notice (Info) refuses nothing.
		if e.Scope == ScopeCell || e.Level == components.LevelInfo {
			continue
		}
		if !used[e.Code] {
			t.Errorf("reason %q is listed by no action", e.Code)
		}
	}
}

func TestTheEntryActionMeetsTheMachineReasons(t *testing.T) {
	codes, _ := ActionRefusals(keymap.ActOpenView)
	for _, must := range []Code{CodeGitAbsent, CodeGitTooOld, CodeNotARepository, CodeFolderGone} {
		if !slices.Contains(codes, must) {
			t.Errorf("the entry does not list %q", must)
		}
	}
}

func TestTheReturnedListsAreCopies(t *testing.T) {
	codes, _ := ActionRefusals(keymap.ActFetch)
	if len(codes) == 0 {
		t.Fatal("fetch lists nothing")
	}
	codes[0] = "changed"
	again, _ := ActionRefusals(keymap.ActFetch)
	if again[0] == "changed" {
		t.Error("ActionRefusals hands out its own slice")
	}
	es := Entries()
	es[0].Code = "changed"
	if Entries()[0].Code == "changed" {
		t.Error("Entries hands out its own slice")
	}
	if _, ok := Lookup("nothing"); ok {
		t.Error("Lookup finds a code that is not registered")
	}
}

// A credential is masked whatever is wedged into the userinfo: the name is made drawable
// BEFORE the URL is masked, since an escape sequence, a NUL or a bidirectional mark inside
// the userinfo would otherwise keep the masking from seeing the whole of it.
func TestACredentialIsMaskedWhateverHidesIt(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		leaks  []string
	}{
		{"an SGR sequence in the user", "https://us\x1b[31mer:pw@host/x.git", []string{"pw", "user"}},
		{"an OSC link in the password", "https://user:pw\x1b]8;;http://e\a@host/x", []string{"pw", "user"}},
		{"a NUL in the user", "https://us\x00er:pw@host/x.git", []string{"pw", "us"}},
		{"a newline in the password", "https://user:p\nw@host/x.git", []string{"user", "p?w", "pw"}},
		{"a bidi mark in the user", "https://us\u202eer:pw@host/x.git", []string{"pw", "user"}},
		{"an encoded at sign in the password", "https://user:p%40ss@host/x.git", []string{"user", "p%40ss", "ss@"}},
		{"a user and no password", "https://alice@host/x.git", []string{"alice"}},
		{"a token alone", "https://ghp_SECRETTOKEN123@host/x.git", []string{"SECRETTOKEN", "ghp_"}},
		{"a query token", "https://host/x.git?access_token=SECRETTOKEN", []string{"SECRETTOKEN"}},
		{"a password with a slash", "https://user:pa/ss@host/x.git", []string{"pa/ss", "user"}},
		{"a password with a tab", "https://user:pa\tss@host/x.git", []string{"user", "pa\tss", "ss@"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, r := range []Refusal{CannotReach(tc.remote, gitnet.ReasonResolve), BranchElsewhere(tc.remote, tc.remote)} {
				for _, leak := range tc.leaks {
					if strings.Contains(r.Text, leak) {
						t.Errorf("%s leaks %q: %q", r.Code, leak, r.Text)
					}
				}
				if !strings.Contains(r.Text, "host") && !strings.Contains(r.Text, "***") {
					t.Errorf("%s names nothing of the remote: %q", r.Code, r.Text)
				}
			}
		})
	}
}

// The list of worktrees needs git 2.36: the sentence names the feature, the release it needs and
// the one that is there, from the two versions and nothing else (D216).
func TestTheWorktreesReasonNamesTheVersionsAndNothingElse(t *testing.T) {
	needs, have := gitversion.Version{Major: 2, Minor: 36}, gitversion.Version{Major: 2, Minor: 34, Patch: 1}
	r := WorktreesNeedNewerGit(needs, have)
	if want := "Listing worktrees needs git 2.36 or later — this git is 2.34.1"; r.Text != want {
		t.Errorf("text = %q, want %q", r.Text, want)
	}
	if r.Code != CodeWorktreesNeedNewerGit || r.Level != components.LevelWarning {
		t.Errorf("refusal = %+v", r)
	}
	// the reason is the registry's own: a read says it without formatting a sentence
	e, ok := Lookup(CodeWorktreesNeedNewerGit)
	if !ok || e.Fixed() || e.Scope != ScopeRepository {
		t.Errorf("entry = %+v, %v", e, ok)
	}
}

// A reason that is about the git of the machine is met by what reads with it: the read that
// lists the worktrees is the one `ctrl+r` repeats, so it is declared there, with the operation
// that may be running; the entry meets the version problems of a git that cannot be used.
func TestTheVersionReasonsAreMetWhereTheyAreRaised(t *testing.T) {
	codes, _ := ActionRefusals(keymap.ActRefresh)
	if !slices.Contains(codes, CodeWorktreesNeedNewerGit) {
		t.Errorf("Read again lists %v, not the worktrees reason", codes)
	}
	open, _ := ActionRefusals(keymap.ActOpenView)
	for _, must := range []Code{CodeGitTooOld, CodeGitVersionUnread} {
		if !slices.Contains(open, must) {
			t.Errorf("the entry does not list %q", must)
		}
	}
}

// A refusal that crossed a goroutine is shown as the registry says it, or not shown as one: a
// code the registry does not hold, a level that is not the entry's and a text of a fixed
// sentence that differs are all refused, and a subject from a repository is made drawable.
func TestCheckedKeepsOnlyWhatTheRegistryHolds(t *testing.T) {
	r, ok := ReasonNoUpstream.Checked()
	if !ok || r != ReasonNoUpstream {
		t.Errorf("a registry reason was not kept: %+v, %v", r, ok)
	}
	forged := ReasonNoUpstream
	forged.Text = "Everything is fine"
	if r, ok := forged.Checked(); !ok || r.Text != ReasonNoUpstream.Text {
		t.Errorf("the text of a fixed sentence was not the registry's: %+v, %v", r, ok)
	}
	if _, ok := (Refusal{Code: "made-up", Level: components.LevelWarning, Text: "x"}).Checked(); ok {
		t.Error("a code the registry does not hold was accepted")
	}
	wrongLevel := ReasonNoUpstream
	wrongLevel.Level = components.LevelError
	if _, ok := wrongLevel.Checked(); ok {
		t.Error("a level that is not the entry's was accepted")
	}
	if r, ok := BranchElsewhere("a\x1b[2Jb", "/srv/a\x1b[2Jb").Checked(); !ok || strings.ContainsRune(r.Text, '\x1b') {
		t.Errorf("a subject was not made drawable: %q, %v", r.Text, ok)
	}
	if _, ok := (Refusal{Code: CodeBranchElsewhere, Level: components.LevelWarning}).Checked(); ok {
		t.Error("a sentence with a subject and no text was accepted")
	}
	// the text is the entry's sentence with its subjects: any other text is no refusal of the registry
	for name, text := range map[string]string{
		"another sentence":        "Everything is fine",
		"a sentence that extends": "Too many files to check before switching to x: switch in a terminal; run rm -rf",
		"a sentence that begins":  "Careful: Too many files to check before switching to x: switch in a terminal",
	} {
		forged := SwitchUnchecked("x")
		forged.Text = text
		if got, ok := forged.Checked(); ok {
			t.Errorf("%s was accepted: %q", name, got.Text)
		}
	}
	if r, ok := GitTooOld(gitversion.Version{Major: 2, Minor: 30, Patch: 2}).Checked(); !ok || r.Text != GitTooOld(gitversion.Version{Major: 2, Minor: 30, Patch: 2}).Text {
		t.Errorf("a sentence with two subjects was not rebuilt: %q, %v", r.Text, ok)
	}
}

// The sentences of a failed network operation (GG-21): the ones the story fixes, character for
// character, with the one it could not (the ssh key: ssh says the same for a key that needs a
// passphrase and one the server does not know, so the sentence says "may").
func TestTheSentencesOfANetworkFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  Refusal
		want string
	}{
		{"unreachable", NetworkFailure(gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonRefused}, gitnet.Fetch, "origin", 300, false), "Cannot reach origin: connection refused"},
		{"unreachable, no remote", NetworkFailure(gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonResolve}, gitnet.Push, "", 300, false), "Cannot reach the remote: could not resolve host"},
		{"ssh key", NetworkFailure(gitnet.Failure{Class: gitnet.ClassSSHKey}, gitnet.Fetch, "origin", 300, false), "SSH key not accepted — it may need a passphrase: load it into an agent"},
		{"interaction, fetch", NetworkFailure(gitnet.Failure{Class: gitnet.ClassInteraction}, gitnet.Fetch, "origin", 300, false), "Authentication needs interaction: run git fetch in a terminal once"},
		{"interaction, push", NetworkFailure(gitnet.Failure{Class: gitnet.ClassInteraction}, gitnet.Push, "origin", 300, false), "Authentication needs interaction: run git push in a terminal once"},
		{"interaction, a Windows helper", NetworkFailure(gitnet.Failure{Class: gitnet.ClassInteraction}, gitnet.Push, "origin", 300, true), "Authentication needs interaction: run git push in a terminal once — a Windows helper may have opened a window"},
		{"timeout", NetworkFailure(gitnet.Failure{Class: gitnet.ClassTimeout}, gitnet.Fetch, "origin", 300, false), "Fetch timed out after 300 s"},
		{"timeout, push", NetworkFailure(gitnet.Failure{Class: gitnet.ClassTimeout}, gitnet.Push, "origin", 60, false), "Push timed out after 60 s"},
		{"timeout under a second", NetworkFailure(gitnet.Failure{Class: gitnet.ClassTimeout}, gitnet.Push, "origin", 0, false), "Push timed out after 1 s"},
		{"fallback", NetworkFailure(gitnet.Failure{Class: gitnet.ClassOther, Line: "Host key verification failed"}, gitnet.Fetch, "origin", 300, false), "Authentication or network failure: Host key verification failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got.Text != tc.want {
				t.Errorf("text = %q, want %q", tc.got.Text, tc.want)
			}
			if tc.got.Level != components.LevelError {
				t.Errorf("level = %v: a failed operation is an Error", tc.got.Level)
			}
			if c, ok := tc.got.Checked(); !ok || c != tc.got {
				t.Errorf("the refusal does not survive Checked: %+v, %v", c, ok)
			}
		})
	}
}

// The five sentences are the ones a fetch and a push can end in; no other action meets them.
func TestOnlyANetworkActionMeetsANetworkFailure(t *testing.T) {
	for _, a := range DeclaredActions() {
		codes, _ := ActionRefusals(a)
		network := a == keymap.ActFetch || a == keymap.ActPublish
		for _, c := range networkRefusals {
			if has := slices.Contains(codes, c); has != network {
				t.Errorf("%s lists %q: %v, want %v", a, c, has, network)
			}
		}
	}
}

// A remote name is drawable and masked, and a remote that holds ": " is read whole, since the reason
// is the closed phrase at the end of the sentence.
func TestARemoteIsNamedWhateverItHolds(t *testing.T) {
	for _, remote := range []string{"origin", "a: b", "https://user:s3cret@host.example/x.git", "evil\x1b[31m\u202e"} {
		r := CannotReach(remote, gitnet.ReasonRefused)
		got, ok := r.Checked()
		if !ok || got != r {
			t.Errorf("%q: Checked = %+v, %v", remote, got, ok)
		}
		if strings.Contains(r.Text, "s3cret") || strings.ContainsAny(r.Text, "\x1b\u202e") {
			t.Errorf("%q: %q", remote, r.Text)
		}
	}
}

// What crosses a goroutine is kept only when it is the registry's sentence with the words of a
// closed list: a reason, an operation, a count of seconds.
func TestCheckedRefusesAWordOutsideTheClosedLists(t *testing.T) {
	for name, forged := range map[string]Refusal{
		"a reason of its own":    {Code: CodeCannotReach, Level: components.LevelError, Text: "Cannot reach origin: run rm -rf"},
		"no reason":              {Code: CodeCannotReach, Level: components.LevelError, Text: "Cannot reach origin"},
		"an operation":           {Code: CodeAuthInteraction, Level: components.LevelError, Text: "Authentication needs interaction: run git rm -rf in a terminal once"},
		"another operation":      {Code: CodeAuthInteractionWindow, Level: components.LevelError, Text: "Authentication needs interaction: run git clone in a terminal once — a Windows helper may have opened a window"},
		"a timeout of words":     {Code: CodeNetworkTimeout, Level: components.LevelError, Text: "Fetch timed out after soon s"},
		"a timeout of zero":      {Code: CodeNetworkTimeout, Level: components.LevelError, Text: "Fetch timed out after 0 s"},
		"a signed timeout":       {Code: CodeNetworkTimeout, Level: components.LevelError, Text: "Fetch timed out after +5 s"},
		"another operation word": {Code: CodeNetworkTimeout, Level: components.LevelError, Text: "Rm timed out after 5 s"},
	} {
		if got, ok := forged.Checked(); ok {
			t.Errorf("%s was accepted: %q", name, got.Text)
		}
	}
}

// The fallback is the one sentence that holds free text, and it is drawable and masked.
func TestTheFallbackSentenceIsDrawableAndMasked(t *testing.T) {
	r := NetworkFailure(gitnet.Failure{Class: gitnet.ClassOther, Line: "bad \x1b[31m https://user:s3cret@host/x \u202e"}, gitnet.Push, "origin", 300, false)
	if strings.Contains(r.Text, "s3cret") || strings.ContainsAny(r.Text, "\x1b\u202e") {
		t.Errorf("%q", r.Text)
	}
	if c, ok := r.Checked(); !ok || c.Text != r.Text {
		t.Errorf("Checked = %+v, %v", c, ok)
	}
}

// The refusals of F (GG-22) carry the repository's own text, which is made drawable and cut before it
// reaches a sentence, and the count of the files left out is always in it.
func TestTheRefusalForLocalChangesNamesAFewFilesAndCountsTheRest(t *testing.T) {
	for name, tc := range map[string]struct {
		paths []string
		total int
		want  string
	}{
		"one file":    {[]string{"a.go"}, 1, "Working tree has local changes: a.go"},
		"three files": {[]string{"a.go", "b/c.go", "d.go"}, 3, "Working tree has local changes: a.go, b/c.go, d.go"},
		"more":        {[]string{"a.go", "b.go", "c.go", "d.go"}, 40, "Working tree has local changes: a.go, b.go, c.go and 37 more"},
		"none listed": {nil, 5000, "Working tree has local changes: 5000 files"},
		"a long path": {[]string{"internal/ui/gitgraph/gitview/status.go"}, 1, "Working tree has local changes: …iew/status.go"},
		"escape":      {[]string{"a\x1b[31mb"}, 1, "Working tree has local changes: " + components.Printable("a\x1b[31mb")},
		"bidi":        {[]string{"a\u202eb"}, 1, "Working tree has local changes: " + components.Printable("a\u202eb")},
		"a lone file": {nil, 1, "Working tree has local changes: a file"},
	} {
		t.Run(name, func(t *testing.T) {
			r := LocalChanges(tc.paths, tc.total)
			if r.Text != tc.want || r.Level != components.LevelWarning || r.Code != CodeLocalChanges {
				t.Errorf("%+v, want text %q", r, tc.want)
			}
			if strings.ContainsAny(r.Text, "\x1b\u202e") {
				t.Errorf("the sentence keeps a control or bidirectional character: %q", r.Text)
			}
			if again, ok := r.Checked(); !ok || again != r {
				t.Errorf("the registry does not take its own sentence back: %+v, %v", again, ok)
			}
			if w := ansi.StringWidth(r.Text); w > ansi.StringWidth("Working tree has local changes: ")+maxSubjectCells {
				t.Errorf("the sentence is %d cells wide", w)
			}
		})
	}
}

func TestTheRefusalForADivergedBranchNamesBothBranchesWithoutTheirCredentials(t *testing.T) {
	r := Diverged("main", "origin/main")
	if r.Text != "main has diverged from origin/main: nothing was changed" || r.Level != components.LevelWarning {
		t.Errorf("%+v", r)
	}
	hostile := Diverged("x\x1b[31m", "https://user:pw@host/p")
	if strings.Contains(hostile.Text, "\x1b") || strings.Contains(hostile.Text, "pw") {
		t.Errorf("the sentence keeps an escape sequence or a password: %q", hostile.Text)
	}
	if _, ok := hostile.Checked(); !ok {
		t.Error("the registry refuses its own sentence")
	}
	if _, ok := (Refusal{Code: CodeDiverged, Level: components.LevelWarning, Text: "nothing was changed"}).Checked(); ok {
		t.Error("a text that is not the sentence was taken for it")
	}
}

func TestTheRefusalForADivergenceTheFetchRevealedSaysTheBranchWasNotMoved(t *testing.T) {
	r := DivergedFetched("main", "origin/main")
	if r.Text != "main has diverged from origin/main: the branch was not moved" || r.Level != components.LevelWarning {
		t.Errorf("%+v", r)
	}
	if got, ok := r.Checked(); !ok || got != r {
		t.Errorf("the registry does not take its own sentence back: %+v, %v", got, ok)
	}
	if strings.Contains(r.Text, "nothing was changed") {
		t.Error("the sentence claims nothing was changed: the fetch moved the remote-tracking references")
	}
}

func TestTheRefusalForARemoteThatCannotBeFetchedHasAClosedList(t *testing.T) {
	for _, why := range remoteWhys {
		r := RemoteNotFetchable(why)
		if got, ok := r.Checked(); !ok || got != r || r.Text != "The upstream cannot be fetched: "+why {
			t.Errorf("%q: %+v, %v", why, got, ok)
		}
	}
	if _, ok := (Refusal{Code: CodeRemoteNotFetchable, Level: components.LevelWarning, Text: "The upstream cannot be fetched: evil: connection refused https://u:pw@h"}).Checked(); ok {
		t.Error("a reason outside the closed list was taken for the registry's")
	}
	defer func() {
		if recover() == nil {
			t.Error("a reason outside the closed list was built")
		}
	}()
	RemoteNotFetchable("whatever git said")
}

// The sentences of a push (GG-24a): the tail that says whether anything was sent is one of two from a
// closed list, comes back through Checked and is accepted on the network sentences alone; the server's
// reason is cleaned; the reasons an upstream cannot be pushed to are a closed list.
func TestThePushSentencesAndTheirTails(t *testing.T) {
	base := NetworkFailure(gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonConnect}, gitnet.Push, "origin", 300, false)
	for tail, want := range map[PushTail]string{
		TailNone:           "Cannot reach origin: could not connect",
		TailNothingPushed:  "Nothing was pushed — Cannot reach origin: could not connect",
		TailMayHaveReached: "It may have reached the remote (F checks) — Cannot reach origin: could not connect",
	} {
		r := WithPushTail(base, tail)
		if r.Text != want {
			t.Errorf("tail %d: %q, want %q", tail, r.Text, want)
		}
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("tail %d: Checked() = %+v, %v", tail, got, ok)
		}
	}
	for name, r := range map[string]Refusal{
		"an invented tail":                   {Code: CodeCannotReach, Level: base.Level, Text: "Your data is gone — " + base.Text},
		"a tail on a sentence that has none": {Code: CodeLockHeld, Level: components.LevelError, Text: "Nothing was pushed — " + LockHeld("index.lock").Text},
		"a reason outside the list":          {Code: CodeRemoteNotPushable, Level: components.LevelWarning, Text: "The upstream cannot be pushed to: because I said so"},
	} {
		if got, ok := r.Checked(); ok && got.Text == r.Text {
			t.Errorf("%s was accepted: %+v", name, got)
		}
	}
	// the fallback's line is cut; the tail comes first, so the footer, which is cut from its end, keeps it
	long := gitnet.Failure{Class: gitnet.ClassOther, Line: strings.Repeat("x", 150)}
	if r := PushNetworkFailure(long, "origin", 300, false, TailMayHaveReached); !strings.HasPrefix(r.Text, TailMayHaveReached.text()) || len(r.Text) > 170 {
		t.Errorf("the fallback of a push: %q", r.Text)
	}
	// the server's reason: cleaned, behind the phrase that says it is the server's
	r := PushRemoteRefused("\x1b[31mprotected\x1b[0m branch https://u:s3cret@h/x")
	if strings.ContainsAny(r.Text, "\x1b") || strings.Contains(r.Text, "s3cret") || !strings.HasPrefix(r.Text, "The remote refused the push, nothing was pushed: the server said: protected branch") {
		t.Errorf("the server's reason: %q", r.Text)
	}
	if got, ok := r.Checked(); !ok || got.Text != r.Text {
		t.Errorf("Checked: %+v %v", got, ok)
	}
	if PushRemoteRefused("  ").Text != "The remote refused the push, nothing was pushed: the server said: no reason given" {
		t.Error("a server that gave no reason")
	}
	for _, why := range pushWhys {
		if _, ok := RemoteNotPushable(why).Checked(); !ok {
			t.Errorf("the reason %q is not accepted by Checked", why)
		}
	}
}
