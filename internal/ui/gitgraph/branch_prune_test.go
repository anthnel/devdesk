package gitgraph

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// GG-29b (DEVDESK-1006): `P` of the Branches level deletes, in one go, the local branches HEAD already holds and that
// are safe to lose. The decision and the words are pure and live in internal/ui/gitgraph/branch_prune.go. The contract
// the tests hold, for the code to be written against:
//
//	const MaxPrune = 100                                   // the most branches one P deletes; the rest is left for another P
//	type RemoteHead struct{ Remote, Target string }        // a remote and the FULL reference its HEAD points at ("origin", "refs/remotes/origin/main")
//	func DefaultBranches(heads []RemoteHead, complete bool) (names []string, ok bool)
//	func JudgePrune(f DeleteFacts) DeleteVerdict
//	type PruneBranch struct {
//		Name, Tip, Upstream, UpstreamFull, UpstreamRemote, Worktree string
//		Current, Gone bool
//		Ahead         int
//	}
//	type PruneFacts struct {
//		Merged           []PruneBranch // what gitread.ReadMergedBranches gave (any order)
//		Into             string        // the current branch, or HEAD (as DeleteFacts.Into)
//		Defaults         []string      // the names of the default branches (DefaultBranches)
//		DefaultUpstreams []string      // the full references the HEADs of the remotes point at
//	}
//	type PruneSelection struct {
//		Prunable  []PruneBranch // sorted by name in bytes, at most MaxPrune, a copy
//		NotPushed int           // merged, not protected, and never pushed or ahead of their upstream
//		Protected int           // the current branch, one another work tree has, a default branch, a branch that tracks one, a name that is not literal
//		Over      int           // prunable branches past MaxPrune
//	}
//	func SelectPrunable(f PruneFacts) PruneSelection
//
// and, for the bilan of a lot, a pure grammar that is the one of components.RemovalSummary (P and D of the engines) with the
// verb and the nouns of a branch:
//
//	type PruneStatus int   // PruneDeleted, PruneGone, PruneMoved, PruneRefused, PruneNotProcessed
//	type PruneReason int   // PruneElsewhere, PruneNotMerged, PruneNotPushed, PruneLocked, PruneOther (fixed order)
//	type PruneResult struct { Branch, Tip string; Status PruneStatus; Reason PruneReason; MovedAfter bool }
//	type PruneReport []PruneResult
//	func PruneSummary(r PruneReport) string
//	func PruneLevel(r PruneReport) components.Level
//	func PruneKept(notPushed int) string                    // `1 not pushed branch kept`, `3 not pushed branches kept`
//
// and three reasons of the registry (refusal.go):
//
//	CodeBranchPruneNothing        "branch-prune-nothing"         Info  "Nothing to prune"                                                           ReasonBranchPruneNothing
//	CodeBranchPruneNothingKept    "branch-prune-nothing-kept"    Info  "Nothing to prune — %s kept" (%s = `2 not pushed branches`)                  BranchPruneNothingKept(n int) = "Nothing to prune — " + PruneKept(n)
//	CodeBranchPruneDefaultUnknown "branch-prune-default-unknown" Warn  "The default branch cannot be read: too many remote branches — prune in a terminal"   ReasonBranchPruneDefaultUnknown

// --- the registry ---

func TestThePruneReasonsAreInTheRegistry(t *testing.T) {
	want := map[Code]struct {
		id    string
		level components.Level
	}{
		CodeBranchPruneNothing:        {"branch-prune-nothing", components.LevelInfo},
		CodeBranchPruneNothingKept:    {"branch-prune-nothing-kept", components.LevelInfo},
		CodeBranchPruneDefaultUnknown: {"branch-prune-default-unknown", components.LevelWarning},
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

func TestThePruneSentencesTheStoryFixes(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{ReasonBranchPruneNothing.Text, "Nothing to prune"},
		{BranchPruneNothingKept(1).Text, "Nothing to prune — 1 not pushed branch kept"},
		{BranchPruneNothingKept(2).Text, "Nothing to prune — 2 not pushed branches kept"},
		{BranchPruneNothingKept(100).Text, "Nothing to prune — 100 not pushed branches kept"},
		{ReasonBranchPruneDefaultUnknown.Text, "The default branch cannot be read: too many remote branches — prune in a terminal"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	if ReasonBranchPruneNothing.Level != components.LevelInfo || BranchPruneNothingKept(3).Level != components.LevelInfo ||
		ReasonBranchPruneDefaultUnknown.Level != components.LevelWarning {
		t.Error("a level of the registry was not carried by its sentence")
	}
	// the sentence of a P that found something kept is the grammar of the bilan after the dash
	for _, n := range []int{1, 2, 7} {
		if got, want := BranchPruneNothingKept(n).Text, "Nothing to prune — "+PruneKept(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

// What crossed a goroutine is rebuilt by the registry and comes out as it went in; a count that is not the closed phrase
// is not kept.
func TestThePruneRefusalsSurviveChecked(t *testing.T) {
	for name, r := range map[string]Refusal{
		"nothing":      ReasonBranchPruneNothing,
		"nothing kept": BranchPruneNothingKept(3),
		"one kept":     BranchPruneNothingKept(1),
		"unknown":      ReasonBranchPruneDefaultUnknown,
	} {
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("%s: Checked() = %+v, %v, want the refusal back (%+v)", name, got, ok, r)
		}
		wrong := r
		wrong.Level = components.LevelError
		if _, ok := wrong.Checked(); ok {
			t.Errorf("%s: a level that is not the entry's was accepted", name)
		}
	}
	bad := BranchPruneNothingKept(3)
	bad.Text = "Nothing to prune — banana not pushed branches kept"
	if got, ok := bad.Checked(); ok {
		t.Errorf("a count that is not a closed phrase was kept: %q", got.Text)
	}
	bad.Text = "Nothing to prune — 3 not pushed branch kept" // the plural of 3 is not the singular
	if got, ok := bad.Checked(); ok {
		t.Errorf("a count with the wrong number word was kept: %q", got.Text)
	}
}

// --- the default branches ---

func TestDefaultBranchesAlwaysHoldMainAndMaster(t *testing.T) {
	names, ok := DefaultBranches(nil, true)
	if !ok || !slices.Equal(names, []string{"main", "master"}) {
		t.Errorf("DefaultBranches(nil, true) = %q, %v, want main and master", names, ok)
	}
}

func TestDefaultBranchesReadsEveryRemoteHead(t *testing.T) {
	for name, tc := range map[string]struct {
		heads []RemoteHead
		want  []string
	}{
		"one remote, another default": {
			[]RemoteHead{{"origin", "refs/remotes/origin/develop"}},
			[]string{"develop", "main", "master"}},
		"the default is main": {
			[]RemoteHead{{"origin", "refs/remotes/origin/main"}},
			[]string{"main", "master"}},
		"two remotes, two defaults": {
			[]RemoteHead{{"origin", "refs/remotes/origin/develop"}, {"upstream", "refs/remotes/upstream/trunk"}},
			[]string{"develop", "main", "master", "trunk"}},
		"two remotes, the same default, once": {
			[]RemoteHead{{"origin", "refs/remotes/origin/trunk"}, {"fork", "refs/remotes/fork/trunk"}},
			[]string{"main", "master", "trunk"}},
		"a default with a slash": {
			[]RemoteHead{{"origin", "refs/remotes/origin/release/2026"}},
			[]string{"main", "master", "release/2026"}},
		"a remote with a slash": {
			[]RemoteHead{{"my/fork", "refs/remotes/my/fork/dev"}},
			[]string{"dev", "main", "master"}},
		"sorted by bytes": {
			[]RemoteHead{{"origin", "refs/remotes/origin/Zeta"}, {"b", "refs/remotes/b/alpha"}},
			[]string{"Zeta", "alpha", "main", "master"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := DefaultBranches(tc.heads, true)
			if !ok || !slices.Equal(got, tc.want) {
				t.Errorf("%q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// The user's decision (Q4): when the list of the remote branches was cut, the default of a remote may be among the ones
// not read, and pruning without knowing it could delete it. Nothing is pruned. The same for a HEAD that points
// outside its own remote: it is not a default DevDesk can name.
func TestDefaultBranchesFailsClosedWhenTheRemotesWereCut(t *testing.T) {
	if _, ok := DefaultBranches([]RemoteHead{{"origin", "refs/remotes/origin/develop"}}, false); ok {
		t.Error("a cut list of remote branches was taken for a whole one")
	}
	if _, ok := DefaultBranches(nil, false); ok {
		t.Error("a cut list with no HEAD read was taken for a whole one")
	}
	for name, h := range map[string]RemoteHead{
		"a target outside the remote namespace": {"origin", "refs/heads/develop"},
		"a target under another remote":         {"origin", "refs/remotes/other/develop"},
		"an empty target":                       {"origin", ""},
		"a target with no branch":               {"origin", "refs/remotes/origin/"},
		"a remote that is empty":                {"", "refs/remotes/origin/main"},
	} {
		if got, ok := DefaultBranches([]RemoteHead{h}, true); ok {
			t.Errorf("%s: read as %q", name, got)
		}
	}
}

func TestDefaultBranchesHandsOutACopy(t *testing.T) {
	a, _ := DefaultBranches(nil, true)
	a[0] = "changed"
	if b, _ := DefaultBranches(nil, true); b[0] != "main" {
		t.Errorf("the second answer is %q: the first one was shared", b)
	}
}

// --- the decision of one branch ---

func TestJudgePruneIsJudgeDeleteExceptThatABranchNeverPushedIsRefused(t *testing.T) {
	// everything JudgeDelete refuses, JudgePrune refuses the same way
	for name, f := range map[string]DeleteFacts{
		"the current branch": {Branch: "feat", Current: true, Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"},
		"another work tree":  {Branch: "feat", Worktree: "/work/tree", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"},
		"an unsafe name":     {Branch: "HEAD", Into: "main", Upstream: "origin/HEAD", UpstreamRemote: "origin"},
		"not merged":         {Branch: "feat", Into: "main", NotInHead: 2, Upstream: "origin/feat", UpstreamRemote: "origin"},
		"a capped count":     {Branch: "feat", Into: "main", NotInHead: 1000, NotInHeadCapped: true, Upstream: "origin/feat", UpstreamRemote: "origin"},
		"ahead of upstream":  {Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin", Ahead: 3},
		"in step":            {Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"},
		"behind":             {Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"},
	} {
		want, got := JudgeDelete(f), JudgePrune(f)
		if (want.Refusal == nil) != (got.Refusal == nil) || len(want.Notices) != len(got.Notices) {
			t.Errorf("%s: JudgeDelete %+v, JudgePrune %+v", name, want, got)
			continue
		}
		if want.Refusal != nil && *want.Refusal != *got.Refusal {
			t.Errorf("%s: JudgePrune refuses with %+v, JudgeDelete with %+v", name, *got.Refusal, *want.Refusal)
		}
	}
	// a branch that was never pushed is refused with the sentence of the notice of D
	for name, f := range map[string]DeleteFacts{
		"no upstream":          {Branch: "feat", Into: "main"},
		"a local upstream":     {Branch: "feat", Into: "main", Upstream: "dev", UpstreamRemote: "."},
		"ahead of nothing":     {Branch: "feat", Into: "main", Ahead: 2},
		"a local upstream, up": {Branch: "feat", Into: "main", Upstream: "dev", UpstreamRemote: ".", Gone: true},
	} {
		v := JudgePrune(f)
		if v.Refusal == nil || v.Refusal.Code != CodeBranchUnpushed || *v.Refusal != BranchUnpushed("feat") || len(v.Notices) != 0 {
			t.Errorf("%s: %+v, want the refusal %q", name, v, BranchUnpushed("feat").Text)
			continue
		}
		if got, ok := v.Refusal.Checked(); !ok || got != *v.Refusal {
			t.Errorf("%s: the refusal does not survive Checked", name)
		}
	}
	// the order of JudgeDelete is kept: the current branch before the never-pushed refusal
	if v := JudgePrune(DeleteFacts{Branch: "feat", Current: true, Into: "main"}); v.Refusal == nil || *v.Refusal != ReasonBranchDeleteCurrent {
		t.Errorf("%+v", v)
	}
	if v := JudgePrune(DeleteFacts{Branch: "feat", Into: "main", NotInHead: 4}); v.Refusal == nil || v.Refusal.Code != CodeBranchNotMerged {
		t.Errorf("not merged comes before never pushed: %+v", v)
	}
}

// The user's decision (Q2): a branch whose upstream was deleted on the remote is what P is for. It goes, with the
// notice D gives (the confirmation counts them).
func TestJudgePruneAcceptsAGoneUpstreamAndSaysSo(t *testing.T) {
	v := JudgePrune(DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin", Gone: true})
	if v.Refusal != nil || len(v.Notices) != 1 || v.Notices[0] != BranchUpstreamGone("feat") {
		t.Errorf("%+v, want accepted with the notice %q", v, BranchUpstreamGone("feat").Text)
	}
	// a clean one has nothing to say
	if v := JudgePrune(DeleteFacts{Branch: "feat", Into: "main", Upstream: "origin/feat", UpstreamRemote: "origin"}); v.Refusal != nil || len(v.Notices) != 0 {
		t.Errorf("%+v", v)
	}
}

// --- the selection ---

func branchOf(name string) PruneBranch {
	return PruneBranch{
		Name: name, Tip: strings.Repeat("a", 40), Upstream: "origin/" + name, UpstreamFull: "refs/remotes/origin/" + name,
		UpstreamRemote: "origin",
	}
}

func prunableNames(s PruneSelection) []string {
	var out []string
	for _, b := range s.Prunable {
		out = append(out, b.Name)
	}
	return out
}

func partitioned(t *testing.T, f PruneFacts, s PruneSelection) {
	t.Helper()
	if got := len(s.Prunable) + s.NotPushed + s.Protected + s.Over; got != len(f.Merged) {
		t.Errorf("%d prunable + %d not pushed + %d protected + %d over = %d, for %d merged branches",
			len(s.Prunable), s.NotPushed, s.Protected, s.Over, got, len(f.Merged))
	}
}

func TestSelectPrunableKeepsOnlyWhatJudgeDeleteWouldDeleteAlone(t *testing.T) {
	merged := []PruneBranch{
		branchOf("clean"),
		func() PruneBranch { b := branchOf("behind"); return b }(),
		func() PruneBranch { b := branchOf("gone"); b.Gone = true; return b }(),
		func() PruneBranch { b := branchOf("ahead"); b.Ahead = 2; return b }(),
		func() PruneBranch {
			b := branchOf("lonely")
			b.Upstream, b.UpstreamFull, b.UpstreamRemote = "", "", ""
			return b
		}(),
		func() PruneBranch {
			b := branchOf("local-up")
			b.Upstream, b.UpstreamFull, b.UpstreamRemote = "dev", "refs/heads/dev", "."
			return b
		}(),
		func() PruneBranch { b := branchOf("here"); b.Current = true; return b }(),
		func() PruneBranch { b := branchOf("elsewhere"); b.Worktree = "/work/tree"; return b }(),
	}
	f := PruneFacts{Merged: merged, Into: "here"}
	s := SelectPrunable(f)
	if got, want := prunableNames(s), []string{"behind", "clean", "gone"}; !slices.Equal(got, want) {
		t.Errorf("prunable %q, want %q", got, want)
	}
	if s.NotPushed != 3 || s.Protected != 2 || s.Over != 0 {
		t.Errorf("not pushed %d (ahead, lonely, local-up), protected %d (here, elsewhere), over %d", s.NotPushed, s.Protected, s.Over)
	}
	partitioned(t, f, s)
	// the oracle: a branch is prunable exactly when JudgePrune accepts it, and what it accepts is what JudgeDelete accepts
	// for a branch that has an upstream
	for _, b := range merged {
		df := DeleteFacts{Branch: b.Name, Current: b.Current, Worktree: b.Worktree, Into: f.Into, Upstream: b.Upstream,
			UpstreamRemote: b.UpstreamRemote, Ahead: b.Ahead, Gone: b.Gone}
		accepted := JudgePrune(df).Refusal == nil
		if listed := slices.Contains(prunableNames(s), b.Name); listed != accepted {
			t.Errorf("%s: listed %v, JudgePrune accepts %v", b.Name, listed, accepted)
		}
	}
}

func TestSelectPrunableCurrentBranchOtherWorktreesAndDefaultBranchesAreProtected(t *testing.T) {
	cur := branchOf("work")
	cur.Current = true
	other := branchOf("feat")
	other.Worktree = "/elsewhere"
	tracksMain := branchOf("my-main") // a local branch that tracks the default of the remote
	tracksMain.Upstream, tracksMain.UpstreamFull = "origin/main", "refs/remotes/origin/main"
	tracksDev := branchOf("local-dev")
	tracksDev.Upstream, tracksDev.UpstreamFull = "upstream/trunk", "refs/remotes/upstream/trunk"
	f := PruneFacts{
		Merged:           []PruneBranch{cur, other, branchOf("main"), branchOf("develop"), tracksMain, tracksDev, branchOf("free")},
		Into:             "work",
		Defaults:         []string{"develop", "main"},
		DefaultUpstreams: []string{"refs/remotes/origin/main", "refs/remotes/upstream/trunk"},
	}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"free"}) {
		t.Errorf("prunable %q, want only free", got)
	}
	if s.Protected != 6 || s.NotPushed != 0 {
		t.Errorf("protected %d, not pushed %d, want 6 and 0", s.Protected, s.NotPushed)
	}
	partitioned(t, f, s)
	// a branch that is protected is not also counted as never pushed: the default branch of a repository with no remote
	lonely := branchOf("main")
	lonely.Upstream, lonely.UpstreamFull, lonely.UpstreamRemote = "", "", ""
	f = PruneFacts{Merged: []PruneBranch{lonely}, Into: "other", Defaults: []string{"main"}}
	if s := SelectPrunable(f); s.Protected != 1 || s.NotPushed != 0 || len(s.Prunable) != 0 {
		t.Errorf("%+v, want main protected and not counted as never pushed", s)
	}
	// a default branch whose upstream is gone is protected too
	gone := branchOf("develop")
	gone.Gone = true
	if s := SelectPrunable(PruneFacts{Merged: []PruneBranch{gone}, Into: "x", Defaults: []string{"develop"}}); s.Protected != 1 {
		t.Errorf("%+v", s)
	}
	// a branch that tracks nothing is not taken for one that tracks a default (an empty full name matches nothing)
	none := branchOf("free2")
	none.Upstream, none.UpstreamFull, none.UpstreamRemote = "", "", ""
	if s := SelectPrunable(PruneFacts{Merged: []PruneBranch{none}, Into: "x", DefaultUpstreams: []string{""}}); s.Protected != 0 || s.NotPushed != 1 {
		t.Errorf("%+v", s)
	}
}

func TestSelectPrunableMainAndMasterAreAlwaysProtected(t *testing.T) {
	f := PruneFacts{Merged: []PruneBranch{branchOf("main"), branchOf("master"), branchOf("mainline")}, Into: "x"}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"mainline"}) || s.Protected != 2 {
		t.Errorf("prunable %q, protected %d: main and master are default branches whatever the caller says", got, s.Protected)
	}
	partitioned(t, f, s)
}

func TestSelectPrunableANotPushedBranchIsKeptAndCounted(t *testing.T) {
	lonely := branchOf("lonely")
	lonely.Upstream, lonely.UpstreamFull, lonely.UpstreamRemote = "", "", ""
	ahead := branchOf("ahead")
	ahead.Ahead = 1
	local := branchOf("local")
	local.Upstream, local.UpstreamFull, local.UpstreamRemote = "main", "refs/heads/main", "."
	f := PruneFacts{Merged: []PruneBranch{lonely, ahead, local, branchOf("clean")}, Into: "x"}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"clean"}) || s.NotPushed != 3 || s.Protected != 0 {
		t.Errorf("prunable %q, not pushed %d, protected %d", got, s.NotPushed, s.Protected)
	}
	partitioned(t, f, s)
	// the sentence the confirmation and the P that finds nothing say for them
	if got := PruneKept(s.NotPushed); got != "3 not pushed branches kept" {
		t.Errorf("%q", got)
	}
}

// A branch ahead of a GONE upstream is a gone upstream, not an unpushed branch: there is no upstream to be ahead of.
func TestSelectPrunableAGoneUpstreamIsPrunable(t *testing.T) {
	gone := branchOf("gone")
	gone.Gone, gone.Ahead = true, 5
	f := PruneFacts{Merged: []PruneBranch{gone}, Into: "x"}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"gone"}) || s.NotPushed != 0 {
		t.Errorf("prunable %q, not pushed %d", got, s.NotPushed)
	}
	if v := JudgePrune(DeleteFacts{Branch: "gone", Into: "x", Upstream: gone.Upstream, UpstreamRemote: "origin", Ahead: 5, Gone: true}); v.Refusal != nil {
		t.Errorf("JudgePrune refuses the gone upstream the selection keeps: %+v", *v.Refusal)
	}
}

func TestSelectPrunableAnUnsafeNameIsProtected(t *testing.T) {
	var merged []PruneBranch
	for _, name := range []string{"HEAD", "@{-1}", "-", "@", "a..b", "a b", "a\x1bb", "a\u202eb", "", "x.lock", "a~1"} {
		merged = append(merged, branchOf(name))
	}
	merged = append(merged, branchOf("fine"), branchOf("-x"))
	f := PruneFacts{Merged: merged, Into: "x"}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"-x", "fine"}) {
		t.Errorf("prunable %q, want -x (a dash is literal) and fine", got)
	}
	if s.Protected != len(merged)-2 {
		t.Errorf("protected %d, want %d", s.Protected, len(merged)-2)
	}
	for _, b := range s.Prunable {
		if !gitexec.SwitchableBranch(b.Name) {
			t.Errorf("%q is prunable and the executor would refuse it", b.Name)
		}
	}
	partitioned(t, f, s)
}

func TestSelectPrunableStopsAtMaxPruneInNameOrder(t *testing.T) {
	if MaxPrune != 100 {
		t.Errorf("MaxPrune = %d: the confirmation says `and N more merged branches are left for another P` after 100", MaxPrune)
	}
	var merged []PruneBranch
	var names []string
	for i := 0; i < MaxPrune+27; i++ {
		name := fmt.Sprintf("b%03d", i)
		names = append(names, name)
		merged = append(merged, branchOf(name))
	}
	// handed in reverse: the selection sorts, it does not trust the order of the read
	slices.Reverse(merged)
	cur := branchOf("a-current")
	cur.Current = true
	merged = append(merged, cur)
	f := PruneFacts{Merged: merged, Into: "a-current"}
	s := SelectPrunable(f)
	if len(s.Prunable) != MaxPrune || s.Over != 27 || s.Protected != 1 {
		t.Fatalf("%d prunable, %d over, %d protected", len(s.Prunable), s.Over, s.Protected)
	}
	if got := prunableNames(s); !slices.Equal(got, names[:MaxPrune]) {
		t.Errorf("the first and the last prunable: %q ... %q, want the first %d by name", got[0], got[len(got)-1], MaxPrune)
	}
	partitioned(t, f, s)
	// exactly the cap leaves nothing over
	if s := SelectPrunable(PruneFacts{Merged: merged[:MaxPrune], Into: "x"}); len(s.Prunable) != MaxPrune || s.Over != 0 {
		t.Errorf("%d prunable, %d over", len(s.Prunable), s.Over)
	}
	// bytes, not locale: an upper-case name comes first
	s = SelectPrunable(PruneFacts{Merged: []PruneBranch{branchOf("b"), branchOf("Z"), branchOf("a")}, Into: "x"})
	if got := prunableNames(s); !slices.Equal(got, []string{"Z", "a", "b"}) {
		t.Errorf("%q", got)
	}
}

func TestSelectPrunableChangesNothingItWasGiven(t *testing.T) {
	merged := []PruneBranch{branchOf("c"), branchOf("a"), branchOf("b")}
	before := slices.Clone(merged)
	defaults := []string{"x"}
	s := SelectPrunable(PruneFacts{Merged: merged, Into: "x", Defaults: defaults})
	if !slices.Equal(merged, before) {
		t.Errorf("the input was reordered: %v", merged)
	}
	s.Prunable[0].Name = "changed"
	if merged[0].Name != "c" && merged[1].Name != "a" {
		t.Error("the selection shares its array with the input")
	}
	if got := SelectPrunable(PruneFacts{Merged: nil, Into: "x"}); len(got.Prunable) != 0 || got.NotPushed+got.Protected+got.Over != 0 {
		t.Errorf("%+v", got)
	}
}

// Whatever the facts: every branch is in exactly one bucket, what is prunable is accepted by JudgePrune (with at most the
// notice of a gone upstream), is sorted, is not protected, and does not depend on the order it was read in.
func FuzzSelectPrunable(f *testing.F) {
	f.Add("a\nb\nc", []byte{0, 1, 2}, "main", "refs/remotes/o/main")
	f.Add("main\nmaster\nfeat/x\nHEAD\n-x", []byte{0, 0x10, 0x20, 0x40, 0x80}, "", "")
	f.Add("a\nb", []byte{0xff, 0x7f}, "a", "refs/remotes/o/b")
	f.Add(strings.Repeat("n\n", 130)+"z", []byte{1}, "n", "")
	f.Add("x\x1b[2J\nfeat\u202e", []byte{0x03, 0x05}, "feat", "refs/remotes/o/feat")
	f.Fuzz(func(t *testing.T, names string, flags []byte, defaults, defaultUpstreams string) {
		var merged []PruneBranch
		for i, n := range strings.Split(names, "\n") {
			if i >= 250 {
				break
			}
			var fl byte
			if len(flags) > 0 {
				fl = flags[i%len(flags)]
			}
			b := PruneBranch{Name: n, Tip: strings.Repeat("a", 40)}
			if fl&1 != 0 {
				b.Upstream, b.UpstreamFull, b.UpstreamRemote = "o/"+n, "refs/remotes/o/"+n, "o"
			}
			if fl&2 != 0 && b.Upstream != "" {
				b.UpstreamRemote = "."
			}
			b.Current = fl&4 != 0 && i%7 == 0
			if fl&8 != 0 {
				b.Worktree = "/w"
			}
			b.Gone = fl&16 != 0
			b.Ahead = int(fl >> 5)
			if subject(b.Name) == "" || (b.Upstream != "" && subject(b.Upstream) == "") {
				return // a name with nothing drawable is no name a repository has; a registry sentence cannot hold an empty subject
			}
			merged = append(merged, b)
		}
		facts := PruneFacts{Merged: merged, Into: "x", Defaults: strings.Split(defaults, "\n"), DefaultUpstreams: strings.Split(defaultUpstreams, "\n")}
		s := SelectPrunable(facts)
		partitioned(t, facts, s)
		if len(s.Prunable) > MaxPrune {
			t.Fatalf("%d prunable", len(s.Prunable))
		}
		if !slices.IsSortedFunc(s.Prunable, func(a, b PruneBranch) int { return strings.Compare(a.Name, b.Name) }) {
			t.Fatalf("not sorted: %q", prunableNames(s))
		}
		for _, b := range s.Prunable {
			df := DeleteFacts{Branch: b.Name, Current: b.Current, Worktree: b.Worktree, Into: "x", Upstream: b.Upstream,
				UpstreamRemote: b.UpstreamRemote, Ahead: b.Ahead, Gone: b.Gone}
			v := JudgePrune(df)
			if v.Refusal != nil {
				t.Fatalf("%+v is prunable and JudgePrune refuses it: %+v", b, *v.Refusal)
			}
			for _, n := range v.Notices {
				if n.Code != CodeBranchUpstreamGone || !b.Gone {
					t.Fatalf("%+v is prunable with the notice %+v", b, n)
				}
			}
			if b.Current || b.Worktree != "" || !gitexec.SwitchableBranch(b.Name) || b.Name == "main" || b.Name == "master" ||
				slices.Contains(facts.Defaults, b.Name) || (b.UpstreamFull != "" && slices.Contains(facts.DefaultUpstreams, b.UpstreamFull)) {
				t.Fatalf("%+v is prunable and must be protected", b)
			}
		}
		// the order of the read changes nothing
		slices.Reverse(facts.Merged)
		if again := SelectPrunable(facts); !slices.Equal(prunableNames(again), prunableNames(s)) ||
			again.NotPushed != s.NotPushed || again.Protected != s.Protected || again.Over != s.Over {
			t.Fatalf("the selection depends on the order: %+v then %+v", s, again)
		}
	})
}

// --- the bilan ---

func resultsOf(status PruneStatus, reason PruneReason, n int) PruneReport {
	var out PruneReport
	for range n {
		out = append(out, PruneResult{Branch: "secret-branch-name", Tip: strings.Repeat("b", 40), Status: status, Reason: reason})
	}
	return out
}

func reportOf(parts ...PruneReport) PruneReport { return slices.Concat(parts...) }

func TestPruneSummaryFollowsTheGrammarOfP(t *testing.T) {
	deleted := func(n int) PruneReport { return resultsOf(PruneDeleted, 0, n) }
	gone := func(n int) PruneReport { return resultsOf(PruneGone, 0, n) }
	moved := func(n int) PruneReport { return resultsOf(PruneMoved, 0, n) }
	notProcessed := func(n int) PruneReport { return resultsOf(PruneNotProcessed, 0, n) }
	refused := func(r PruneReason, n int) PruneReport { return resultsOf(PruneRefused, r, n) }
	for name, tc := range map[string]struct {
		r    PruneReport
		want string
	}{
		"nothing":          {nil, "Nothing deleted"},
		"all of three":     {deleted(3), "Deleted 3 branches"},
		"all of one":       {deleted(1), "Deleted 1 branch"},
		"all of a hundred": {deleted(100), "Deleted 100 branches"},
		// the two examples of the story, to the letter
		"the story, partial": {
			reportOf(deleted(2), refused(PruneElsewhere, 1), moved(1), gone(1)),
			"Deleted 2 of 5 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone"},
		"the story, none": {refused(PruneNotMerged, 3), "3 branches could not be deleted (not merged)"},
		"not processed after the others": {
			reportOf(deleted(2), refused(PruneElsewhere, 1), moved(1), gone(1), notProcessed(2)),
			"Deleted 2 of 7 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone, 2 not processed"},
		"already gone only":     {gone(2), "2 branches already gone"},
		"one gone":              {gone(1), "1 branch already gone"},
		"deleted and gone":      {reportOf(deleted(2), gone(1)), "Deleted 2 of 3 branches — 1 already gone"},
		"skipped only":          {moved(2), "2 branches skipped (tip moved)"},
		"not processed only":    {notProcessed(4), "4 branches not processed"},
		"one refused, one left": {reportOf(deleted(1), notProcessed(1)), "Deleted 1 of 2 branches — 1 not processed"},
		"refused with every reason, in the fixed order": {
			reportOf(refused(PruneOther, 1), refused(PruneLocked, 1), refused(PruneNotPushed, 1), refused(PruneNotMerged, 1), refused(PruneElsewhere, 1)),
			"5 branches could not be deleted (checked out elsewhere, not merged, not pushed, locked, see logs)"},
		"a reason said once however many branches": {
			reportOf(deleted(1), refused(PruneLocked, 3)), "Deleted 1 of 4 branches — 3 could not be deleted (locked)"},
		"moved after the delete is still deleted": {
			PruneReport{{Branch: "b", Tip: "t", Status: PruneDeleted, MovedAfter: true}, {Branch: "c", Tip: "t", Status: PruneDeleted}},
			"Deleted 2 branches"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := PruneSummary(tc.r); got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
		})
	}
}

// The grammar is the one of components.RemovalSummary, not a second one: with the words of a branch put where the
// words of a container are, the two give the same sentence for every report of deleted, refused and already gone (a
// refusal DevDesk cannot explain is `see logs` in both).
func TestPruneSummaryHasTheShapeOfRemovalSummary(t *testing.T) {
	words := strings.NewReplacer("Removed", "Deleted", "removed", "deleted", "containers", "branches", "container", "branch")
	for removed := 0; removed <= 3; removed++ {
		for refused := 0; refused <= 3; refused++ {
			for gone := 0; gone <= 3; gone++ {
				var theirs docker.RemovalReport
				var mine PruneReport
				for range removed {
					theirs = append(theirs, docker.RemovalResult{Target: "x", Status: docker.RemovalRemoved})
					mine = append(mine, PruneResult{Branch: "x", Status: PruneDeleted})
				}
				for range refused {
					theirs = append(theirs, docker.RemovalResult{Target: "x", Status: docker.RemovalRefused, Reason: docker.ReasonOther})
					mine = append(mine, PruneResult{Branch: "x", Status: PruneRefused, Reason: PruneOther})
				}
				for range gone {
					theirs = append(theirs, docker.RemovalResult{Target: "x", Status: docker.RemovalGone})
					mine = append(mine, PruneResult{Branch: "x", Status: PruneGone})
				}
				want := words.Replace(components.RemovalSummary(components.ItemContainer, theirs, ""))
				want = strings.Replace(want, "Nothing deleted", "Nothing deleted", 1)
				if got := PruneSummary(mine); got != want {
					t.Errorf("%d deleted, %d refused, %d gone: %q, RemovalSummary says %q", removed, refused, gone, got, want)
				}
			}
		}
	}
}

func TestPruneSummaryNamesItsReasonsInAFixedOrder(t *testing.T) {
	all := []struct {
		reason PruneReason
		word   string
	}{
		{PruneElsewhere, "checked out elsewhere"}, {PruneNotMerged, "not merged"}, {PruneNotPushed, "not pushed"},
		{PruneLocked, "locked"}, {PruneOther, "see logs"},
	}
	// whatever the order the results came in, the reasons come in the order of the type
	for _, perm := range [][]int{{0, 1, 2, 3, 4}, {4, 3, 2, 1, 0}, {2, 0, 4, 1, 3}} {
		var r PruneReport
		var words []string
		for _, i := range perm {
			r = append(r, PruneResult{Branch: "x", Status: PruneRefused, Reason: all[i].reason})
		}
		for _, a := range all {
			words = append(words, a.word)
		}
		want := "5 branches could not be deleted (" + strings.Join(words, ", ") + ")"
		if got := PruneSummary(r); got != want {
			t.Errorf("order %v: %q, want %q", perm, got, want)
		}
	}
	// a subset keeps the order and says each reason once
	r := reportOf(resultsOf(PruneRefused, PruneLocked, 2), resultsOf(PruneRefused, PruneNotMerged, 1))
	if got, want := PruneSummary(r), "3 branches could not be deleted (not merged, locked)"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// What the user sees holds no branch name and no hash: they are in the log. The sentence is a count and fixed words.
func TestPruneSummaryHoldsNoNameAndNoHash(t *testing.T) {
	hostile := "feat\x1b[31m\u202e https://user:hunter2@example.com/p"
	var r PruneReport
	for i, st := range []PruneStatus{PruneDeleted, PruneGone, PruneMoved, PruneRefused, PruneNotProcessed, PruneDeleted} {
		r = append(r, PruneResult{Branch: hostile, Tip: strings.Repeat("c", 40), Status: st, Reason: PruneReason(i % 5)})
	}
	got := PruneSummary(r)
	for _, leak := range []string{"feat", "hunter2", "example.com", "cccc", "\x1b", "\u202e"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaks %q", got, leak)
		}
	}
	for _, c := range got {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			t.Errorf("U+%04X in %q", c, got)
		}
	}
}

func TestPruneLevel(t *testing.T) {
	deleted := PruneResult{Branch: "b", Status: PruneDeleted}
	for name, tc := range map[string]struct {
		r    PruneReport
		want components.Level
	}{
		"everything deleted":              {PruneReport{deleted, deleted}, components.LevelInfo},
		"already gone":                    {PruneReport{deleted, {Status: PruneGone}}, components.LevelInfo},
		"nothing":                         {nil, components.LevelInfo},
		"deleted at another tip":          {PruneReport{{Status: PruneDeleted, MovedAfter: true}}, components.LevelWarning},
		"skipped, the tip moved":          {PruneReport{deleted, {Status: PruneMoved}}, components.LevelWarning},
		"refused, checked out elsewhere":  {PruneReport{deleted, {Status: PruneRefused, Reason: PruneElsewhere}}, components.LevelWarning},
		"refused, not merged":             {PruneReport{{Status: PruneRefused, Reason: PruneNotMerged}}, components.LevelWarning},
		"refused, not pushed":             {PruneReport{{Status: PruneRefused, Reason: PruneNotPushed}}, components.LevelWarning},
		"refused, locked":                 {PruneReport{{Status: PruneRefused, Reason: PruneLocked}}, components.LevelWarning},
		"refused, see logs":               {PruneReport{deleted, {Status: PruneRefused, Reason: PruneOther}}, components.LevelError},
		"not processed":                   {PruneReport{deleted, {Status: PruneNotProcessed}}, components.LevelError},
		"an error wins over a warning":    {PruneReport{{Status: PruneMoved}, {Status: PruneRefused, Reason: PruneOther}}, components.LevelError},
		"a warning wins over the success": {PruneReport{deleted, {Status: PruneMoved}, {Status: PruneGone}}, components.LevelWarning},
	} {
		if got := PruneLevel(tc.r); got != tc.want {
			t.Errorf("%s: level %v, want %v", name, got, tc.want)
		}
	}
}

func TestPruneKeptSaysTheCountOfNotPushedBranches(t *testing.T) {
	for n, want := range map[int]string{1: "1 not pushed branch kept", 2: "2 not pushed branches kept", 100: "100 not pushed branches kept"} {
		if got := PruneKept(n); got != want {
			t.Errorf("PruneKept(%d) = %q, want %q", n, got, want)
		}
	}
	for _, n := range []int{0, -3} {
		if got := PruneKept(n); got != "" {
			t.Errorf("PruneKept(%d) = %q: there is nothing to say", n, got)
		}
	}
}

// Whatever the report, one clean line with no verb or word of git in it, whose head is the count of what was deleted, at
// a level the statuses call for. The footer cuts a long sentence at its end, so what leads must be what matters: the
// part of the sentence before the first parenthesis (the head and the counts, never the reasons) fits 80 cells for
// any report of at most MaxPrune branches. (The two sentences of the story are longer than 80 cells whole, 108 for the
// first one: they are the acceptance text and are compared to the letter, so no reduction of the grammar can be
// asserted; see the report.)
func FuzzPruneSummaryKeepsItsCountsInEightyCells(f *testing.F) {
	f.Add(uint8(3), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0), uint8(0))
	f.Add(uint8(2), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1), uint8(1))
	f.Add(uint8(40), uint8(10), uint8(10), uint8(10), uint8(10), uint8(10), uint8(10), uint8(10), uint8(0), uint8(0), uint8(0))
	f.Add(uint8(0), uint8(0), uint8(0), uint8(0), uint8(5), uint8(5), uint8(5), uint8(5), uint8(5), uint8(0), uint8(0))
	f.Add(uint8(30), uint8(20), uint8(20), uint8(30), uint8(20), uint8(20), uint8(20), uint8(20), uint8(20), uint8(20), uint8(20))
	f.Fuzz(func(t *testing.T, deleted, deletedMoved, gone, moved, notProcessed, rElsewhere, rNotMerged, rNotPushed, rLocked, rOther, extra uint8) {
		var r PruneReport
		add := func(n uint8, res PruneResult) {
			for range int(n) % 101 {
				if len(r) < 100 { // one P deletes at most MaxPrune branches
					r = append(r, res)
				}
			}
		}
		add(deleted, PruneResult{Branch: "a\x1b", Tip: "t", Status: PruneDeleted})
		add(deletedMoved, PruneResult{Branch: "b", Tip: "t", Status: PruneDeleted, MovedAfter: true})
		add(gone, PruneResult{Branch: "c", Status: PruneGone})
		add(moved, PruneResult{Branch: "d", Status: PruneMoved})
		add(notProcessed, PruneResult{Branch: "e", Status: PruneNotProcessed})
		add(rElsewhere, PruneResult{Branch: "f", Status: PruneRefused, Reason: PruneElsewhere})
		add(rNotMerged, PruneResult{Branch: "g", Status: PruneRefused, Reason: PruneNotMerged})
		add(rNotPushed, PruneResult{Branch: "h", Status: PruneRefused, Reason: PruneNotPushed})
		add(rLocked, PruneResult{Branch: "i", Status: PruneRefused, Reason: PruneLocked})
		add(rOther, PruneResult{Branch: "j", Status: PruneRefused, Reason: PruneOther})
		add(extra, PruneResult{Branch: "k", Status: PruneDeleted})
		got := PruneSummary(r)
		if lead, _, _ := strings.Cut(got, "("); ansi.StringWidth(lead) > 80 {
			t.Fatalf("the counts take %d cells before the first reason: %q", ansi.StringWidth(lead), got)
		}
		if got == "" || strings.ContainsAny(got, "\n\r\x1b%") || strings.Contains(got, "secret") {
			t.Fatalf("not one clean line: %q", got)
		}
		n, del := len(r), 0
		for _, x := range r {
			if x.Status == PruneDeleted {
				del++
			}
		}
		switch {
		case n == 0:
		case del == n:
			if want := "Deleted " + strconv.Itoa(n) + " branch"; !strings.HasPrefix(got, want) {
				t.Fatalf("everything deleted: %q", got)
			}
		case del > 0:
			if head := fmt.Sprintf("Deleted %d of %d branches", del, n); !strings.HasPrefix(got, head) {
				t.Fatalf("the head of a partial bilan is not intact (%q): %q", head, got)
			}
		}
		switch PruneLevel(r) {
		case components.LevelInfo, components.LevelWarning, components.LevelError:
		default:
			t.Fatalf("level %v", PruneLevel(r))
		}
	})
}
