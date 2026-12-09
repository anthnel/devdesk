package gitview

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-29b, the follow-ups of the review and the audit of the prune: the conventional names kept when a remote says nothing of
// its HEAD (M1, decision of the user), what git warns about (B1), a read that was cut (B2), and the reads that never stack.

const conventionalFact = "develop, dev, trunk, release/* kept too"

// --- M1: a remote with no HEAD ---

// remotesWithoutHead reads the references in memory: no process, and only the remotes that have branches there.
func TestTheRemotesWithNoHeadAreReadFromTheReferencesInMemory(t *testing.T) {
	for name, tc := range map[string]struct {
		repo func(t *testing.T) *gitrepo.Repo
		want []string
	}{
		"every remote has a HEAD":     {remotesWithHeads, nil},
		"one has none":                {pruneWorld, []string{"second"}},
		"none has one":                {func(t *testing.T) *gitrepo.Repo { return gitrepo.WithRemotes(t) }, []string{"origin", "second"}},
		"a repository with no remote": {newRepo, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := openedWritable(t, tc.repo(t).Root)
			var events []gitread.Event
			stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
			got := m.remotesWithoutHead()
			stop()
			if !slices.Equal(got, tc.want) || len(events) != 0 {
				t.Errorf("remotes with no HEAD %q after %d commands, want %q after none", got, len(events), tc.want)
			}
		})
	}
}

// A remote named with slashes is read whole when a local branch tracks it or it has a HEAD.
func TestARemoteWithSlashesAndNoHeadIsNamedByItsTrackingBranch(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "update-ref", "refs/remotes/my/fork/dev", r.Head())
	rawGit(t, r, "config", "remote.my/fork.url", "https://example.invalid/fork.git")
	rawGit(t, r, "config", "remote.my/fork.fetch", "+refs/heads/*:refs/remotes/my/fork/*")
	rawGit(t, r, "config", "branch.main.remote", "my/fork")
	rawGit(t, r, "config", "branch.main.merge", "refs/heads/dev")
	m := openedWritable(t, r.Root)
	got := m.remotesWithoutHead()
	if !slices.Contains(got, "my/fork") || slices.Contains(got, "my") {
		t.Errorf("remotes with no HEAD %q, want my/fork read whole", got)
	}
}

// With a remote that says nothing of its HEAD the conventional names are kept and the confirmation says so, right before the
// other lines of facts; with every remote giving one they are pruned like any other name.
func TestTheConventionalNamesAreKeptWhenARemoteHasNoHeadAndTheConfirmationSaysSo(t *testing.T) {
	scene := func(t *testing.T, r *gitrepo.Repo) {
		for _, n := range []string{"develop", "dev", "trunk", "release/1.0", "feat"} {
			inStep(t, r, n)
		}
		mergedBranch(t, r, "n1")
	}
	t.Run("a remote has no HEAD", func(t *testing.T) {
		r := pruneWorld(t) // origin says its HEAD, second does not
		scene(t, r)
		p := pressPrune(t, openedWritable(t, r.Root))
		if p.f.m.pruneConfirm == nil {
			text, _ := p.f.said()
			t.Fatalf("no confirmation (footer %q)", text)
		}
		if got := namesOfTargets(p.f.m.pruneConfirm.target.branches); !slices.Equal(got, []string{"feat"}) {
			t.Errorf("the frozen list is %q, want feat alone", got)
		}
		text := modalWords(p.modal)
		line := "second has no HEAD: " + conventionalFact
		for _, want := range []string{line, "5 kept (current, default or checked out elsewhere)", "1 not pushed branch kept"} {
			if !strings.Contains(text, want) {
				t.Errorf("the confirmation does not say %q:\n%s", want, p.modal)
			}
		}
		if strings.Index(text, line) > strings.Index(text, "1 not pushed branch kept") {
			t.Errorf("the line about the HEAD does not come before the other facts:\n%s", p.modal)
		}
		if w := len([]rune(line)); w > 78 {
			t.Errorf("the line is %d cells wide", w)
		}
	})
	t.Run("every remote has a HEAD", func(t *testing.T) {
		r := remotesWithHeads(t)
		scene(t, r)
		p := pressPrune(t, openedWritable(t, r.Root))
		if p.f.m.pruneConfirm == nil {
			text, _ := p.f.said()
			t.Fatalf("no confirmation (footer %q)", text)
		}
		if got := namesOfTargets(p.f.m.pruneConfirm.target.branches); !slices.Equal(got, []string{"dev", "develop", "feat", "release/1.0", "trunk"}) {
			t.Errorf("the frozen list is %q: with every HEAD known the rule is the one it was", got)
		}
		if text := modalWords(p.modal); strings.Contains(text, "has no HEAD") || strings.Contains(text, conventionalFact) {
			t.Errorf("the confirmation talks of a HEAD nothing lacks:\n%s", p.modal)
		}
	})
	t.Run("two remotes have none", func(t *testing.T) {
		r := gitrepo.WithRemotes(t)
		scene(t, r)
		p := pressPrune(t, openedWritable(t, r.Root))
		if p.f.m.pruneConfirm == nil {
			t.Fatal("no confirmation")
		}
		if text := modalWords(p.modal); !strings.Contains(text, "2 remotes have no HEAD: "+conventionalFact) {
			t.Errorf("the confirmation does not count the remotes:\n%s", p.modal)
		}
	})
}

// A repository with no remote adds neither a protection nor a line: it has no branch that is pushed, so a branch there is
// kept as never pushed, and the sentence is the plain one.
func TestARepositoryWithNoRemoteAddsNoLineAndNoProtection(t *testing.T) {
	r := newRepo(t)
	mergedBranch(t, r, "develop")
	m := openedWritable(t, r.Root)
	if got := m.remotesWithoutHead(); len(got) != 0 {
		t.Fatalf("remotes with no HEAD %q", got)
	}
	p := pressPrune(t, m)
	if text, _ := p.f.said(); text != gitgraph.BranchPruneNothingKept(1).Text {
		t.Errorf("footer %q", text)
	}
}

// The line about the HEAD outranks the other facts when the terminal is short, and the explanation outranks it.
func TestTheLineAboutTheHeadOutranksTheOtherFactsOnAShortTerminal(t *testing.T) {
	m := openedWritable(t, hundredAndThirty(t).Root)
	for h := 11; h <= 60; h++ {
		v, _ := feed(t, m, tea.WindowSizeMsg{Width: 80, Height: h})
		p := pressPrune(t, v)
		text := modalWords(stripANSI(p.f.m.Render()))
		facts := 0
		for _, f := range factLines[:3] {
			if strings.Contains(text, f) {
				facts++
			}
		}
		if facts > 0 && !strings.Contains(text, "2 remotes have no HEAD") {
			t.Errorf("height %d shows a fact and not the line about the HEAD:\n%s", h, text)
		}
		if strings.Contains(text, "2 remotes have no HEAD") && !strings.Contains(strings.ToLower(text), "tips are written to the log") {
			t.Errorf("height %d shows the line about the HEAD and not the explanation:\n%s", h, text)
		}
	}
}

// --- B1: what git warns about ---

// Git deleted a branch merged into its upstream and not into HEAD, and said so: HEAD moved during the lot. The bilan is a
// Warn, and the journal has the line.
func TestABranchGitWarnedAboutRaisesTheBilanToWarnAndIsInTheLog(t *testing.T) {
	r := threeAndAGone(t)
	m := openedWritable(t, r.Root)
	logs := canary.CaptureLog(t, "log")
	wrapDeleteRun(t, func(_ int, s gitexec.Spec, real func() (gitexec.Result, error)) (gitexec.Result, error) {
		res, err := real()
		if s.Revs[0] == "b1" && err == nil {
			res.Stderr += "warning: deleting branch 'b1' that has been merged to\n         'refs/remotes/origin/b1', but not yet merged to HEAD\n"
		}
		return res, err
	})
	p := confirmed(t, m)
	res := p.finish(t)
	if res.Outcome != OutcomeDone || p.f.g.footer != "Deleted 4 branches" || p.f.g.level != components.LevelWarning {
		t.Errorf("outcome %v, footer %q at %v, want the success at Warn", res.Outcome, p.f.g.footer, p.f.g.level)
	}
	if log := capturedLog(t, logs); !strings.Contains(log, "WARN [ui/gitgraph] prune: git warned while deleting b1") {
		t.Errorf("the journal does not say git warned:\n%s", log)
	}
}

// --- B2: a read that was cut ---

func truncated(m *Model) {
	base := m.reads.mergedBranches
	m.reads.mergedBranches = func(ctx context.Context, repo, head string) (gitread.MergedBranches, error) {
		got, err := base(ctx, repo, head)
		got.Truncated = true
		return got, err
	}
}

func TestACutReadOfTheMergedBranchesIsSaidAsALowerBound(t *testing.T) {
	t.Run("nothing else is left", func(t *testing.T) {
		m := openedWritable(t, threeAndAGone(t).Root)
		truncated(&m)
		p := pressPrune(t, m)
		if p.f.m.pruneConfirm == nil {
			t.Fatal("no confirmation")
		}
		if text := modalWords(p.modal); !strings.Contains(text, "and more merged branches were not read: they are left for another P") {
			t.Errorf("the confirmation does not say the read was cut:\n%s", p.modal)
		}
	})
	t.Run("past the cap of a lot", func(t *testing.T) {
		m := openedWritable(t, manyOnMain(t, gitgraph.MaxPrune+30).Root)
		truncated(&m)
		m, _ = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 60})
		p := pressPrune(t, m)
		if p.f.m.pruneConfirm == nil {
			t.Fatal("no confirmation")
		}
		text := modalWords(stripANSI(p.f.m.Render()))
		if !strings.Contains(text, "and at least 30 more merged branches are left for another P") || strings.Contains(text, "and 30 more merged") {
			t.Errorf("the count is not given as a lower bound:\n%s", text)
		}
	})
	t.Run("a whole read says nothing of it", func(t *testing.T) {
		m := openedWritable(t, threeAndAGone(t).Root)
		p := pressPrune(t, m)
		if text := modalWords(p.modal); strings.Contains(text, "were not read") || strings.Contains(text, "at least") {
			t.Errorf("a read that was whole says it was cut:\n%s", p.modal)
		}
	})
}

// --- one read, one confirmation at a time ---

// A key that starts a read is ignored while another such read runs, whichever key started it, and a confirmation holds the
// keyboard: two confirmations are never open one over the other.
func TestTwoConfirmationsAreNeverStacked(t *testing.T) {
	r := threeAndAGone(t)
	inStep(t, r, "x1")
	m := openedWritable(t, r.Root)
	reads := countMergedReads(&m)

	// P while the read of D runs
	onA := onBranches(t, m, "a1")
	d, _ := press(t, onA, "D")
	if d.deletePre == nil {
		t.Fatal("D started no read")
	}
	if n, cmd := press(t, d, "P"); n.prunePre != nil || cmd != nil || reads.Load() != 0 {
		t.Error("P started a read over the read of D")
	}
	// D while the read of P runs
	pr, _ := press(t, onA, "P")
	if pr.prunePre == nil {
		t.Fatal("P started no read")
	}
	if n, cmd := press(t, pr, "D"); n.deletePre != nil || cmd != nil {
		t.Error("D started a read over the read of P")
	}
	// enter (the switch of a branch) and Z and N are ignored too
	for _, key := range []string{"enter", "Z", "N"} {
		n, cmd := press(t, pr, key)
		if n.prunePre == nil || n.pruneConfirm != nil || n.branchForm != nil || n.push != nil || n.switchPre != nil || n.op.running() {
			t.Errorf("%s over the read of P started something", key)
		}
		if cmd != nil {
			t.Errorf("%s over the read of P returned a Cmd", key)
		}
	}

	// the confirmation of D holds the keyboard: P does not open another over it
	dd := pressDeleteOn(t, onA, "a1")
	if dd.m.deleteConfirm == nil {
		t.Fatal("no confirmation of D")
	}
	if n, _ := press(t, dd.m, "P"); n.pruneConfirm != nil || n.prunePre != nil || n.deleteConfirm == nil {
		t.Error("P opened something over the confirmation of D")
	}
	// and the confirmation of P holds it against D
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		t.Fatal("no confirmation of P")
	}
	if n, _ := press(t, p.f.m, "D"); n.deleteConfirm != nil || n.deletePre != nil || n.pruneConfirm == nil {
		t.Error("D opened something over the confirmation of P")
	}
}
