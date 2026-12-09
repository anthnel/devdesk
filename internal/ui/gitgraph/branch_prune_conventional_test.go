package gitgraph

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
)

// GG-29b, audit M1 (decision of the user): when at least one remote does not say where its HEAD points, the default branch
// of that remote cannot be read, so the names that stand for a default or a long-lived branch by convention are kept as well
// as main and master: develop, dev, trunk and anything under release/. With every remote giving a HEAD the rule is the one
// it was. The caller says it with PruneFacts.ProtectConventional.

func TestConventionalDefaultNamesTheLongLivedBranchesByConvention(t *testing.T) {
	for name, want := range map[string]bool{
		"develop": true, "dev": true, "trunk": true, "release/1.0": true, "release/a/b": true,
		"release": false, "release/": false, "releases/1": false, "Develop": false, "devel": false, "feature/dev": false,
		"my-trunk": false, "main": false, "": false,
	} {
		if got := ConventionalDefault(name); got != want {
			t.Errorf("ConventionalDefault(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSelectPrunableKeepsTheConventionalNamesWhenARemoteHasNoHead(t *testing.T) {
	names := []string{"develop", "dev", "trunk", "release/1.0", "free", "devs", "feature/dev"}
	var merged []PruneBranch
	for _, n := range names {
		merged = append(merged, branchOf(n))
	}
	f := PruneFacts{Merged: merged, Into: "work", ProtectConventional: true}
	s := SelectPrunable(f)
	if got := prunableNames(s); !slices.Equal(got, []string{"devs", "feature/dev", "free"}) || s.Protected != 4 {
		t.Errorf("prunable %q, protected %d, want devs, feature/dev and free, and 4 protected", got, s.Protected)
	}
	partitioned(t, f, s)

	// with every remote giving a HEAD the rule does not change: the same names are prunable
	f.ProtectConventional = false
	s = SelectPrunable(f)
	if len(s.Prunable) != len(names) || s.Protected != 0 {
		t.Errorf("prunable %d, protected %d: the conventional names are only kept when a remote has no HEAD", len(s.Prunable), s.Protected)
	}
}

// A conventional name that was never pushed is protected, not counted as kept for being unpushed.
func TestAConventionalNameIsProtectedBeforeItIsCountedAsNotPushed(t *testing.T) {
	lonely := branchOf("develop")
	lonely.Upstream, lonely.UpstreamFull, lonely.UpstreamRemote = "", "", ""
	s := SelectPrunable(PruneFacts{Merged: []PruneBranch{lonely}, Into: "x", ProtectConventional: true})
	if s.Protected != 1 || s.NotPushed != 0 || len(s.Prunable) != 0 {
		t.Errorf("%+v", s)
	}
}

// B1 of the audit: git deleted a branch and warned about it: the bilan is said at Warn. The sentence stays the grammar's
// (the level and the journal say the rest: TestPruneSummaryFollowsTheGrammarOfP holds `Deleted 2 branches` for a branch
// deleted at another tip).
func TestPruneLevelOfABranchGitWarnedAbout(t *testing.T) {
	r := PruneReport{{Branch: "a", Status: PruneDeleted}, {Branch: "b", Status: PruneDeleted, Warned: true}}
	if got := PruneLevel(r); got != components.LevelWarning {
		t.Errorf("level %v, want Warn", got)
	}
	if got := PruneSummary(r); got != "Deleted 2 branches" {
		t.Errorf("summary %q", got)
	}
}
