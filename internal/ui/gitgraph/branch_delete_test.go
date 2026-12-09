package gitgraph

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-29 (DEVDESK-931): the words and the decision of the deletion of a local branch. All of it is pure. The contract
// the tests hold, for the code to be written against (internal/ui/gitgraph/branch_delete.go):
//
//	CodeBranchDeleteCurrent    "branch-delete-current"     Warn   "Cannot delete the current branch"                       ReasonBranchDeleteCurrent
//	CodeBranchNotMerged        "branch-not-merged"         Warn   "%s has %s not merged into %s"                          BranchNotMerged(branch string, n int, capped bool, into string)
//	CodeBranchNotInUpstream    "branch-not-in-upstream"    Warn   "%s has %s not pushed to %s"                            BranchNotInUpstream(branch string, n int, upstream string)
//	CodeBranchUnpushed         "branch-unpushed"           Warn   "%s has not been pushed"                                BranchUnpushed(branch string)
//	CodeBranchUpstreamGone     "branch-upstream-gone"      Warn   "The upstream of %s no longer exists"                   BranchUpstreamGone(branch string)
//	CodeBranchDeleteNameUnsafe "branch-delete-name-unsafe" Warn   "This branch name cannot be deleted from DevDesk — use a terminal"   ReasonBranchDeleteNameUnsafe
//	CodeBranchDeleteUnmerged   "branch-delete-unmerged"    Warn   "%s was not deleted: it is not fully merged"            BranchDeleteUnmerged(branch string)
//	CodeBranchNotDeleted       "branch-not-deleted"        Error  "%s was not deleted — check logs"                       BranchNotDeleted(branch string)
//
// The count phrase of the two sentences that carry one is `1 commit`, `3 commits`, and `more than <n> commits` when
// capped (n is the cap: 1000 in production); it is a closed form, so Refusal.Checked refuses another word in that place.
// Names go through subject and share the 80 cells of the footer like BranchNameConflict's (a short one is kept whole).
// Every constructor's result survives Refusal.Checked() unchanged.
//
//	type DeleteFacts struct {
//		Branch          string // the local branch, as git names it
//		Current         bool   // checked out in this work tree
//		Worktree        string // the path of another work tree that has it ("" if none)
//		Into            string // what NotInHead is counted against, as shown: the current branch, or "HEAD" (also when "")
//		NotInHead       int    // commits of the branch HEAD does not hold (<= 0: none)
//		NotInHeadCapped bool   // more than the cap
//		Upstream        string // the upstream as shown ("origin/feat", or a local branch name); "" when none
//		UpstreamRemote  string // "." when the upstream is a local branch
//		Ahead           int    // commits ahead of the upstream
//		Gone            bool   // the upstream no longer exists
//	}
//	type DeleteVerdict struct {
//		Refusal *Refusal  // non-nil: the deletion does not go on, and says why
//		Notices []Refusal // when Refusal is nil: at most one thing to say about a deletion that goes on
//	}
//	func JudgeDelete(f DeleteFacts) DeleteVerdict
//
// The order is the contract: current, then another work tree (BranchElsewhere, the existing sentence), then a name the
// executor would not take literally (gitexec.SwitchableBranch), then commits not in HEAD (or a capped count), then
// an upstream present with commits ahead of it, else the deletion goes on, with the notice `branch-unpushed` for a
// branch with no upstream or an upstream that is a local branch, and `branch-upstream-gone` for an upstream that
// is gone. (A local upstream that is also gone is unspecified.)

func refusalOf(t *testing.T, v DeleteVerdict) Refusal {
	t.Helper()
	if v.Refusal == nil {
		t.Fatalf("the deletion was accepted: %+v", v)
	}
	if len(v.Notices) != 0 {
		t.Errorf("a refused deletion carries notices: %+v", v.Notices)
	}
	return *v.Refusal
}

func TestTheDeletionReasonsAreInTheRegistry(t *testing.T) {
	want := map[Code]struct {
		id    string
		level components.Level
	}{
		CodeBranchDeleteCurrent:    {"branch-delete-current", components.LevelWarning},
		CodeBranchNotMerged:        {"branch-not-merged", components.LevelWarning},
		CodeBranchNotInUpstream:    {"branch-not-in-upstream", components.LevelWarning},
		CodeBranchUnpushed:         {"branch-unpushed", components.LevelWarning},
		CodeBranchUpstreamGone:     {"branch-upstream-gone", components.LevelWarning},
		CodeBranchDeleteNameUnsafe: {"branch-delete-name-unsafe", components.LevelWarning},
		CodeBranchDeleteUnmerged:   {"branch-delete-unmerged", components.LevelWarning},
		CodeBranchNotDeleted:       {"branch-not-deleted", components.LevelError},
	}
	for code, w := range want {
		if string(code) != w.id {
			t.Errorf("code %q, want %q", code, w.id)
		}
		en, ok := Lookup(code)
		if !ok {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if en.Level != w.level {
			t.Errorf("%s is at level %v, want %v", w.id, en.Level, w.level)
		}
		if s := en.Sample(); s.Text == "" || s.Code != code {
			t.Errorf("%s: sample %+v", w.id, s)
		}
	}
}

func TestTheDeletionSentencesTheStoryFixes(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{ReasonBranchDeleteCurrent.Text, "Cannot delete the current branch"},
		{BranchNotMerged("feat", 1, false, "main").Text, "feat has 1 commit not merged into main"},
		{BranchNotMerged("feat", 3, false, "main").Text, "feat has 3 commits not merged into main"},
		{BranchNotMerged("feat", 1000, true, "main").Text, "feat has more than 1000 commits not merged into main"},
		{BranchNotInUpstream("feat", 1, "origin/feat").Text, "feat has 1 commit not pushed to origin/feat"},
		{BranchNotInUpstream("feat", 2, "origin/feat").Text, "feat has 2 commits not pushed to origin/feat"},
		{BranchUnpushed("feat").Text, "feat has not been pushed"},
		{BranchUpstreamGone("feat").Text, "The upstream of feat no longer exists"},
		{ReasonBranchDeleteNameUnsafe.Text, "This branch name cannot be deleted from DevDesk — use a terminal"},
		{BranchDeleteUnmerged("feat").Text, "feat was not deleted: it is not fully merged"},
		{BranchNotDeleted("feat").Text, "feat was not deleted — check logs"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	for code, r := range map[Code]Refusal{
		CodeBranchDeleteCurrent: ReasonBranchDeleteCurrent, CodeBranchNotMerged: BranchNotMerged("x", 2, false, "main"),
		CodeBranchNotInUpstream: BranchNotInUpstream("x", 2, "origin/x"), CodeBranchUnpushed: BranchUnpushed("x"),
		CodeBranchUpstreamGone: BranchUpstreamGone("x"), CodeBranchDeleteNameUnsafe: ReasonBranchDeleteNameUnsafe,
		CodeBranchDeleteUnmerged: BranchDeleteUnmerged("x"), CodeBranchNotDeleted: BranchNotDeleted("x"),
	} {
		if r.Code != code {
			t.Errorf("%s: the refusal carries %s", code, r.Code)
		}
		if en, _ := Lookup(code); r.Level != en.Level {
			t.Errorf("%s: level %v, the entry's %v", code, r.Level, en.Level)
		}
	}
}

// What crossed a goroutine is rebuilt by the registry and comes out as it went in; a text that is not the entry's own
// sentence, or whose count is not one of the closed phrases, is not kept.
func TestTheDeletionRefusalsSurviveChecked(t *testing.T) {
	for name, r := range map[string]Refusal{
		"current":     ReasonBranchDeleteCurrent,
		"not merged":  BranchNotMerged("feat", 3, false, "main"),
		"capped":      BranchNotMerged("feat", 1000, true, "main"),
		"one commit":  BranchNotMerged("feat", 1, false, "main"),
		"not pushed":  BranchNotInUpstream("feat", 2, "origin/feat"),
		"unpushed":    BranchUnpushed("feat"),
		"gone":        BranchUpstreamGone("feat"),
		"unsafe":      ReasonBranchDeleteNameUnsafe,
		"unmerged":    BranchDeleteUnmerged("feat"),
		"not deleted": BranchNotDeleted("feat"),
		// a name that holds the words of the sentence around it
		"a name made of the sentence": BranchNotMerged("x has 3 commits not merged into y", 2, false, "main"),
	} {
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("%s: Checked() = %+v, %v, want the refusal back (%+v)", name, got, ok, r)
		}
		forged := r
		forged.Text = "Everything is fine"
		if _, ok := forged.Checked(); ok && name != "current" && name != "unsafe" {
			t.Errorf("%s: a forged sentence was accepted", name)
		}
		wrongLevel := r
		wrongLevel.Level = components.LevelInfo
		if _, ok := wrongLevel.Checked(); ok {
			t.Errorf("%s: a level that is not the entry's was accepted", name)
		}
	}
	bad := BranchNotMerged("feat", 3, false, "main")
	bad.Text = "feat has banana not merged into main"
	if got, ok := bad.Checked(); ok {
		t.Errorf("a count that is not a closed phrase was kept: %q", got.Text)
	}
	bad = BranchNotInUpstream("feat", 3, "origin/feat")
	bad.Text = "feat has banana not pushed to origin/feat"
	if got, ok := bad.Checked(); ok {
		t.Errorf("a count that is not a closed phrase was kept: %q", got.Text)
	}
}

// Every name of the sentences is the repository's own text: drawable, masked, and bounded to the footer whatever the
// length, the width of the characters and the number of names.
func TestTheSentencesOfADeletionFitEightyColumns(t *testing.T) {
	hostile := "feat\x1b[31m\u202e https://user:hunter2@example.com/p"
	long := strings.Repeat("branch-", 40)
	wide := strings.Repeat("日本語", 60)
	for _, name := range []string{"feat", long, wide, hostile, strings.Repeat("n", 300)} {
		for _, other := range []string{"main", long, wide, hostile} {
			for label, r := range map[string]Refusal{
				"not merged":         BranchNotMerged(name, 12, false, other),
				"not merged, capped": BranchNotMerged(name, 1000, true, other),
				"not pushed":         BranchNotInUpstream(name, 12, other),
				"unpushed":           BranchUnpushed(name),
				"gone":               BranchUpstreamGone(name),
				"unmerged":           BranchDeleteUnmerged(name),
				"not deleted":        BranchNotDeleted(name),
			} {
				if w := ansi.StringWidth(r.Text); w > 80 {
					t.Errorf("%s: %d cells, at most 80: %.100q", label, w, r.Text)
				}
				for _, c := range r.Text {
					if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
						t.Errorf("%s: U+%04X reaches the screen in %q", label, c, r.Text)
					}
				}
				if strings.Contains(r.Text, "hunter2") {
					t.Errorf("%s: a password leaks in %q", label, r.Text)
				}
				if got, ok := r.Checked(); !ok || got.Text != r.Text {
					t.Errorf("%s: Checked() = %q, %v, want it back: %q", label, got.Text, ok, r.Text)
				}
			}
		}
	}
	// the fact survives a long name: the words after the names are what the footer keeps
	if got := BranchNotMerged(long, 3, false, long).Text; !strings.Contains(got, "3 commits not merged into ") {
		t.Errorf("the fact was cut: %q", got)
	}
	if got := BranchDeleteUnmerged(long).Text; !strings.HasSuffix(got, "it is not fully merged") {
		t.Errorf("the fact was cut: %q", got)
	}
	if got := BranchNotDeleted(long).Text; !strings.HasSuffix(got, "check logs") {
		t.Errorf("the fact was cut: %q", got)
	}
	// a name that fits is kept whole next to another that fits
	if got := BranchNotMerged("feature/some-long-name", 3, false, "release/2026-12").Text; got != "feature/some-long-name has 3 commits not merged into release/2026-12" {
		t.Errorf("a short pair of names was cut: %q", got)
	}
}

func TestJudgeDeleteAcceptsAMergedBranchAndSaysWhatItCanSay(t *testing.T) {
	for name, tc := range map[string]struct {
		facts  DeleteFacts
		notice []Code // none: no notice
	}{
		"in step with its upstream": {facts: DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"}},
		"behind its upstream":       {facts: DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"}},
		"no upstream":               {facts: DeleteFacts{Branch: "feat", Into: "main"}, notice: []Code{CodeBranchUnpushed}},
		"an upstream that is a local branch": {
			facts: DeleteFacts{Branch: "feat", Into: "main", Upstream: "dev", UpstreamRemote: "."}, notice: []Code{CodeBranchUnpushed}},
		"a gone upstream": {
			facts: DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin", Gone: true}, notice: []Code{CodeBranchUpstreamGone}},
		"detached HEAD, nothing it holds": {facts: DeleteFacts{Branch: "feat", Into: "HEAD", Upstream: "origin/feat", UpstreamRemote: "origin"}},
		"a name that starts with a dash":  {facts: DeleteFacts{Branch: "-x", Into: "main", Upstream: "origin/-x", UpstreamRemote: "origin"}},
		"a negative count":                {facts: DeleteFacts{Branch: "feat", Into: "main", NotInHead: -1, Upstream: "o/feat", UpstreamRemote: "o"}},
	} {
		t.Run(name, func(t *testing.T) {
			v := JudgeDelete(tc.facts)
			if v.Refusal != nil {
				t.Fatalf("refused: %+v", *v.Refusal)
			}
			var got []Code
			for _, n := range v.Notices {
				got = append(got, n.Code)
				if n.Level != components.LevelWarning {
					t.Errorf("notice %s is at level %v", n.Code, n.Level)
				}
				if checked, ok := n.Checked(); !ok || checked != n {
					t.Errorf("notice %+v does not survive Checked", n)
				}
			}
			if !slices.Equal(got, tc.notice) {
				t.Errorf("notices %v, want %v", got, tc.notice)
			}
		})
	}
	if v := JudgeDelete(DeleteFacts{Branch: "feat", Into: "main"}); len(v.Notices) != 1 || v.Notices[0] != BranchUnpushed("feat") {
		t.Errorf("the notice of a branch with no upstream: %+v", v.Notices)
	}
	if v := JudgeDelete(DeleteFacts{Branch: "feat", Upstream: "origin/feat", UpstreamRemote: "origin", Gone: true}); len(v.Notices) != 1 || v.Notices[0] != BranchUpstreamGone("feat") {
		t.Errorf("the notice of a gone upstream: %+v", v.Notices)
	}
}

func TestJudgeDeleteRefusesInTheOrderOfTheContract(t *testing.T) {
	// everything that can be wrong at once
	all := DeleteFacts{
		Branch: "feat", Current: true, Worktree: "/work/tree", Into: "main", NotInHead: 3,
		Upstream: "origin/feat", UpstreamRemote: "origin", Ahead: 2,
	}
	step := func(name string, mutate func(f *DeleteFacts), want Refusal) {
		t.Helper()
		got := refusalOf(t, JudgeDelete(all))
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
		mutate(&all)
	}
	step("the current branch comes first", func(f *DeleteFacts) { f.Current = false }, ReasonBranchDeleteCurrent)
	step("then another work tree", func(f *DeleteFacts) { f.Worktree = "" }, BranchElsewhere("feat", "/work/tree"))
	step("then the commits not in HEAD", func(f *DeleteFacts) { f.NotInHead = 0 }, BranchNotMerged("feat", 3, false, "main"))
	step("then the commits not in the upstream", func(f *DeleteFacts) { f.Ahead = 0 }, BranchNotInUpstream("feat", 2, "origin/feat"))
	if v := JudgeDelete(all); v.Refusal != nil {
		t.Errorf("nothing is left to refuse and it was: %+v", *v.Refusal)
	}

	// the name: after the work tree, before the commits
	unsafe := DeleteFacts{Branch: "HEAD", Into: "main", NotInHead: 2}
	if got := refusalOf(t, JudgeDelete(unsafe)); got != ReasonBranchDeleteNameUnsafe {
		t.Errorf("an unsafe name comes before the commits: %+v", got)
	}
	unsafe.Worktree = "/work/tree"
	if got := refusalOf(t, JudgeDelete(unsafe)); got != BranchElsewhere("HEAD", "/work/tree") {
		t.Errorf("another work tree comes before the name: %+v", got)
	}
	unsafe.Worktree, unsafe.Current = "", true
	if got := refusalOf(t, JudgeDelete(unsafe)); got != ReasonBranchDeleteCurrent {
		t.Errorf("the current branch comes before the name: %+v", got)
	}
}

func TestJudgeDeleteNamesWhatGitWouldExpandOrRefuse(t *testing.T) {
	for _, name := range []string{"HEAD", "-", "@", "@{-1}", "@{u}", "a..b", "a b", "a\x1bb", "a\u202eb", "", "a~1", "a:b", "x.lock"} {
		v := JudgeDelete(DeleteFacts{Branch: name, Into: "main"})
		if got := refusalOf(t, v); got != ReasonBranchDeleteNameUnsafe {
			t.Errorf("%q: %+v, want the unsafe-name refusal", name, got)
		}
	}
	for _, name := range []string{"main", "feature/x", "-x", "fonctionnalité", "日本語", "a@b", gitexecWholeHash} {
		if v := JudgeDelete(DeleteFacts{Branch: name, Into: "main"}); v.Refusal != nil {
			t.Errorf("%q was refused: %+v", name, *v.Refusal)
		}
	}
}

// gitexecWholeHash is a branch name git reads as the commit for a creation, and that a deletion takes by name.
const gitexecWholeHash = "0123456789abcdef0123456789abcdef01234567"

func TestJudgeDeleteCountsWhatIsNotInHead(t *testing.T) {
	for name, tc := range map[string]struct {
		facts DeleteFacts
		want  Refusal
	}{
		"one commit":         {DeleteFacts{Branch: "feat", Into: "main", NotInHead: 1}, BranchNotMerged("feat", 1, false, "main")},
		"several":            {DeleteFacts{Branch: "feat", Into: "main", NotInHead: 7}, BranchNotMerged("feat", 7, false, "main")},
		"capped":             {DeleteFacts{Branch: "feat", Into: "main", NotInHead: 1000, NotInHeadCapped: true}, BranchNotMerged("feat", 1000, true, "main")},
		"a lowered cap":      {DeleteFacts{Branch: "feat", Into: "main", NotInHead: 3, NotInHeadCapped: true}, BranchNotMerged("feat", 3, true, "main")},
		"detached HEAD":      {DeleteFacts{Branch: "feat", Into: "HEAD", NotInHead: 2}, BranchNotMerged("feat", 2, false, "HEAD")},
		"into nothing named": {DeleteFacts{Branch: "feat", NotInHead: 2}, BranchNotMerged("feat", 2, false, "HEAD")},
	} {
		if got := refusalOf(t, JudgeDelete(tc.facts)); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
	// a capped count is never a merged branch, whatever the number says
	if v := JudgeDelete(DeleteFacts{Branch: "feat", Into: "main", NotInHeadCapped: true}); v.Refusal == nil {
		t.Error("a capped count was taken for a merged branch")
	}
}

func TestJudgeDeleteRefusesWhatIsNotInTheUpstream(t *testing.T) {
	for name, f := range map[string]DeleteFacts{
		"a remote upstream": {Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin", Ahead: 2},
		"a local upstream":  {Branch: "feat", Into: "main", Upstream: "dev", UpstreamRemote: ".", Ahead: 2},
	} {
		got := refusalOf(t, JudgeDelete(f))
		if want := BranchNotInUpstream("feat", 2, f.Upstream); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	// behind alone is not a reason, and neither is having no upstream
	if v := JudgeDelete(DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"}); v.Refusal != nil {
		t.Errorf("%+v", *v.Refusal)
	}
	if v := JudgeDelete(DeleteFacts{Branch: "feat", Into: "main", Ahead: 3}); v.Refusal != nil {
		t.Errorf("commits ahead of nothing refused the deletion: %+v", *v.Refusal)
	}
}

// Whatever the facts, a branch with commits HEAD does not hold, or ahead of its upstream, is never accepted; a refusal
// is a refusal of the registry, one clean line, and carries no notice; a notice is one and of the registry.
func FuzzJudgeDelete(f *testing.F) {
	f.Add("feat", true, "", "main", 0, false, "", "", 0, false)
	f.Add("feat", false, "/w", "main", 0, false, "", "", 0, false)
	f.Add("HEAD", false, "", "main", 0, false, "", "", 0, false)
	f.Add("feat", false, "", "main", 3, false, "", "", 0, false)
	f.Add("feat", false, "", "main", 1000, true, "o/feat", "o", 0, false)
	f.Add("feat", false, "", "main", 0, false, "o/feat", "o", 2, false)
	f.Add("feat", false, "", "main", 0, false, "dev", ".", 1, false)
	f.Add("feat", false, "", "main", 0, false, "o/feat", "o", 0, true)
	f.Add("a\x1b[2J\u202e", false, "", "m\x00", -5, false, "u:\x1b", "o", -1, true)
	f.Add(strings.Repeat("日", 200), false, strings.Repeat("/p", 100), strings.Repeat("n", 300), 7, true, strings.Repeat("u", 300), "origin", 9, false)
	f.Fuzz(func(t *testing.T, branch string, current bool, worktree, into string, notInHead int, capped bool, upstream, remote string, ahead int, gone bool) {
		if subject(branch) == "" || (upstream != "" && subject(upstream) == "") || (into != "" && subject(into) == "") {
			return // a name with nothing drawable is no name a repository has; a registry sentence cannot hold an empty subject
		}
		if capped && notInHead <= 0 {
			notInHead = 1 // a capped count is the cap: a lower bound of at least one (unspecified otherwise)
		}
		facts := DeleteFacts{Branch: branch, Current: current, Worktree: worktree, Into: into, NotInHead: notInHead,
			NotInHeadCapped: capped, Upstream: upstream, UpstreamRemote: remote, Ahead: ahead, Gone: gone}
		v := JudgeDelete(facts)
		if v.Refusal != nil {
			if len(v.Notices) != 0 {
				t.Fatalf("a refusal with notices: %+v", v)
			}
			r := *v.Refusal
			if _, ok := Lookup(r.Code); !ok || ansi.StringWidth(r.Text) > 80 || strings.ContainsAny(r.Text, "\n\r\x1b") {
				t.Fatalf("the refusal is not one clean line of the registry: %+v", r)
			}
			if got, ok := r.Checked(); r.Code != CodeBranchElsewhere && (!ok || got.Text != r.Text) {
				t.Fatalf("the refusal does not survive Checked: %+v -> %+v, %v", r, got, ok)
			}
			return
		}
		if current || worktree != "" || notInHead > 0 || capped || !gitexec.SwitchableBranch(branch) {
			t.Fatalf("accepted %+v", facts)
		}
		if upstream != "" && !gone && ahead > 0 {
			t.Fatalf("accepted a branch ahead of its upstream: %+v", facts)
		}
		if len(v.Notices) > 1 {
			t.Fatalf("more than one notice: %+v", v.Notices)
		}
		for _, n := range v.Notices {
			if got, ok := n.Checked(); !ok || got != n {
				t.Fatalf("the notice does not survive Checked: %+v", n)
			}
		}
	})
}

// The reasons the deletion can meet: the platform, the audit, a running operation, the check before a write, a lock,
// and its own. Nothing else lists them.
func TestTheDeletionListsItsReasonsAndNoOtherActionDoes(t *testing.T) {
	own := []Code{CodeBranchDeleteCurrent, CodeBranchNotMerged, CodeBranchNotInUpstream, CodeBranchUnpushed, CodeBranchUpstreamGone,
		CodeBranchDeleteNameUnsafe, CodeBranchDeleteUnmerged, CodeBranchNotDeleted}
	want := slices.Concat(writeRefusals, []Code{CodeBranchElsewhere, CodeBranchNotFound, CodeHeadDetached, CodeOperationInProgress}, own)
	got, ok := ActionRefusals(keymap.ActDeleteBranch)
	if !ok {
		t.Fatal("the deletion of a branch has no declaration")
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(slices.Compact(got), slices.Compact(want)) {
		t.Errorf("ActionRefusals(delete branch) = %v, want %v", got, want)
	}
	for _, a := range DeclaredActions() {
		if a == keymap.ActDeleteBranch {
			continue
		}
		others, _ := ActionRefusals(a)
		for _, c := range own {
			if slices.Contains(others, c) {
				t.Errorf("%q lists %s, which is the deletion's", a, c)
			}
		}
	}
}

// What the deletion starts: the one `branch` command of the WriteLocal profile, and nothing before or after it.
func TestTheDeletionDeclaresTheBranchCommandAlone(t *testing.T) {
	runs, ok := ActionRuns(keymap.ActDeleteBranch)
	want := []Run{{gitexec.WriteLocal, "branch"}}
	if !ok || !slices.Equal(runs, want) {
		t.Errorf("ActionRuns(delete branch) = %v, %v, want %v", runs, ok, want)
	}
	for _, r := range runs {
		if !gitexec.Allows(r.Profile, r.Sub) {
			t.Errorf("the %s profile does not list %q", r.Profile, r.Sub)
		}
	}
}
