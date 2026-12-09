package gitview

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-29b (DEVDESK-1006): `P` of the Branches level deletes, in one go, the local branches HEAD already holds and that are
// safe to lose, never forced. The tests drive the key the way the router does (the rig and the flow), on real
// repositories and the real git, and read the result from the repository, the registry and the footer. The contract of
// production they hold (internal/ui/gitgraph/gitview; the files are prune_branches.go and prune_defaults.go):
//
//	reader.mergedBranches func(ctx context.Context, repo, head string) (gitread.MergedBranches, error)
//	                      // production: gitread.ReadMergedBranches; a nil one is a check that failed, never "nothing to prune"
//	Model.prunePre     *pruneRead     // the read the key waits for, {seq, gen int, ...}
//	Model.pruneConfirm *pruneConfirm  // the open confirmation: {target pruneTarget{gen int; branches []deleteTarget, in name order}, modal}
//	type pruneReadMsg struct { seq, gen int; repo string; merged gitread.MergedBranches; err error }   // an Answer
//	type prunePickedMsg struct { gen int; label string }                                             // an Answer
//	type pruneCancelledMsg struct{ gen int }                                                         // an Answer
//	const pruneLabel = "Delete"
//	const notePruneChecking = "Looking for merged branches..."          // the footer while the read runs
//	const notePruneUninterruptible = "Pruning branches can't be interrupted once started"
//	var pruneReadSeq, pruneGeneration atomic.Int64                       // moved in Update only; the package's
//	func (m Model) pruneRefusal() (gitgraph.Refusal, bool)               // the ONE availability: header, key, precheck (Rule 130)
//	Model.availability().Prune  shortcut.Availability
//	func (m Model) remoteHeads() ([]gitgraph.RemoteHead, bool)           // prune_defaults_test.go
//
// What P does: the key is lit on the Branches level whatever the row (On: any), greyed with its reason otherwise. Pressing it
// starts ONE numbered Cmd (reader.mergedBranches: gitread.ReadMergedBranches, 2 processes), nothing in Update. The answer
// is judged by gitgraph.SelectPrunable with the defaults derived from the references in memory: nothing to prune is an Info
// in the footer (`Nothing to prune`, or `Nothing to prune — 2 not pushed branches kept`), else a ChoiceModal. Delete is ONE
// write (Op ActPruneBranches, Refs one per branch, Touched RereadRefs, Running `Pruning N branches...`, Uninterruptible,
// Say PruneSummary, Level PruneLevel, no Gate, nothing kept) whose Run goes through the frozen list in name order,
// once, with deleteOne and gitgraph.JudgePrune. See prune_run_test.go.

// --- the scenes ---

// pruneWorld is a repository whose origin says its default branch is main.
func pruneWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	return r
}

// inStep is a branch at HEAD whose upstream is a remote-tracking branch of its own, at the same commit: nothing to say
// about it but that it is merged and pushed.
func inStep(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	rawGit(t, r, "update-ref", "refs/remotes/origin/"+name, r.Head())
	rawGit(t, r, "branch", "--track", name, "origin/"+name)
	return branchOf(r, name)
}

// goneUpstream is a merged branch whose upstream was deleted on the remote.
func goneUpstream(t *testing.T, r *gitrepo.Repo, name string) {
	t.Helper()
	inStep(t, r, name)
	rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/"+name)
}

// aheadOfItsUpstream is case A of the measure: the commits are in HEAD and not in the upstream.
func aheadOfItsUpstream(t *testing.T, r *gitrepo.Repo, name string) {
	t.Helper()
	rawGit(t, r, "update-ref", "refs/remotes/origin/"+name, r.Head())
	r.CommitFile(name+".txt", name+"\n", name)
	rawGit(t, r, "branch", name, "HEAD")
	rawGit(t, r, "branch", "--set-upstream-to=origin/"+name, name)
}

// elsewhere is a merged branch that another work tree has checked out.
func elsewhere(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	inStep(t, r, name)
	path := filepath.Join(t.TempDir(), name)
	rawGit(t, r, "worktree", "add", "-q", path, name)
	return path
}

// mixedScene has 4 prunable branches (a1, b1, c1 and g1, whose upstream is gone), 3 that were never pushed or are ahead of
// their upstream (n1, n2, ahead1), 3 that are protected (main, the current one; wt, checked out in another work tree;
// my-main, which tracks the default branch of origin) and one that is merged into its upstream and not into HEAD
// (caseb), which `--merged` never lists.
func mixedScene(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := pruneWorld(t)
	aheadOfItsUpstream(t, r, "ahead1")
	for _, n := range []string{"a1", "b1", "c1"} {
		inStep(t, r, n)
	}
	goneUpstream(t, r, "g1")
	mergedBranch(t, r, "n1")
	mergedBranch(t, r, "n2")
	elsewhere(t, r, "wt")
	rawGit(t, r, "branch", "my-main", "origin/main")
	unmergedBranch(t, r, "caseb")
	rawGit(t, r, "push", "-q", "-u", "origin", "caseb")
	return r
}

// manyOnMain makes n merged branches that all track origin/main (no HEAD of origin is set): each is one process, and the
// default of origin is not read, so none of them is protected for it.
func manyOnMain(t *testing.T, n int) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithRemotes(t)
	for i := range n {
		rawGit(t, r, "branch", "--track", fmt.Sprintf("b%03d", i), "origin/main")
	}
	return r
}

// countMergedReads counts the reads of the merged branches.
func countMergedReads(m *Model) *atomic.Int32 {
	var n atomic.Int32
	base := m.reads.mergedBranches
	m.reads.mergedBranches = func(ctx context.Context, repo, head string) (gitread.MergedBranches, error) {
		n.Add(1)
		return base(ctx, repo, head)
	}
	return &n
}

// pruned is what pressing P (and, when the test asks, Delete) came to.
type pruned struct {
	f     *flow
	modal string // the confirmation as drawn, empty when none is open
}

func (p pruned) m() Model { return p.f.m }

// pressPrune puts the view on the Branches level and presses P.
func pressPrune(t *testing.T, m Model) pruned {
	t.Helper()
	f := newFlow(t, branchesAt(t, m))
	f.key("P")
	p := pruned{f: f}
	if f.m.pruneConfirm != nil {
		p.modal = stripANSI(screen(f.m))
	}
	return p
}

// confirm picks Delete in the open confirmation: the focus is on Cancel, so left moves to Delete.
func (p pruned) confirm(t *testing.T) pruned {
	t.Helper()
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation is open (footer %q)", text)
	}
	p.f.key("left", "enter")
	p.modal = ""
	return p
}

func (p pruned) finish(t *testing.T) GitOpResultMsg {
	t.Helper()
	return p.f.result()
}

// refusedBeforeAnyRead asserts nothing was asked of git, no confirmation is open and the footer says sentence at level.
func (p pruned) refused(t *testing.T, sentence string, level components.Level) {
	t.Helper()
	text, got := p.f.said()
	if p.f.started() || p.f.busy != nil || p.f.m.pruneConfirm != nil || p.f.m.prunePre != nil {
		t.Errorf("something started or opened for a refused key (footer %q)", text)
	}
	if !strings.HasPrefix(text, sentence) || got != level {
		t.Errorf("footer = %q at %v, want %q at %v", text, got, sentence, level)
	}
	if runs := p.f.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
}

var boxChars = strings.NewReplacer("│", " ", "╭", " ", "╮", " ", "╰", " ", "╯", " ", "─", " ", "┌", " ", "┐", " ", "└", " ", "┘", " ")

// modalWords is the text of a modal with its frame removed and its wrapping undone.
func modalWords(s string) string { return strings.Join(strings.Fields(boxChars.Replace(s)), " ") }

func namesOfTargets(ts []deleteTarget) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.branch)
	}
	return out
}

const explanation = "Each one is deleted only if it is still merged and has not moved; never forced. Their tips are written to the log."

// --- the key and the confirmation ---

// P1: P asks first and starts nothing: the read is one numbered Cmd, git is not asked to delete, the confirmation lists
// what goes and says what is kept and why, and has the focus on Cancel.
func TestPOnTheBranchesLevelOpensTheConfirmationAndStartsNothing(t *testing.T) {
	r := mixedScene(t)
	m := openedWritable(t, r.Root)
	reads := countMergedReads(&m)
	branchReads := countMerges(&m)
	deletes, _ := countDeletes(t)
	check := untouched(t, r)

	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, level := p.f.said()
		t.Fatalf("no confirmation (footer %q at %v)", text, level)
	}
	if p.f.started() || p.f.busy != nil || len(p.f.g.reg.Snapshot()) != 0 {
		t.Error("a write started before the user answered")
	}
	if reads.Load() != 1 || deletes.Load() != 0 || branchReads.Load() != 0 {
		t.Errorf("%d reads of the merged branches, %d reads of one branch and %d starts of git, want 1, 0 and 0", reads.Load(), branchReads.Load(), deletes.Load())
	}
	if got := namesOfTargets(p.f.m.pruneConfirm.target.branches); !slices.Equal(got, []string{"a1", "b1", "c1", "g1"}) {
		t.Errorf("the frozen list is %q, want the four prunable branches in name order", got)
	}
	text := modalWords(p.modal)
	for _, want := range []string{
		"Prune 4 merged branches?", "a1 b1 c1 g1",
		"3 not pushed branches kept", "1 with their upstream gone", "3 kept (current, default or checked out elsewhere)",
		explanation, "Delete", "Cancel",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, p.modal)
		}
	}
	for _, not := range []string{"caseb", "ahead1", "my-main", "wt", "n1", "and 0 more", "are left for another P"} {
		if strings.Contains(text, not) {
			t.Errorf("the confirmation names %q, which does not go (or says what there is none of):\n%s", not, p.modal)
		}
	}
	// the names come before the facts, the facts before the explanation, the explanation before the buttons
	order := []string{"a1 b1 c1 g1", "3 not pushed branches kept", "1 with their upstream gone", "3 kept (current", explanation, "Delete"}
	last := -1
	for _, s := range order {
		i := strings.Index(text, s)
		if i < last {
			t.Errorf("%q comes before what it should follow:\n%s", s, p.modal)
		}
		last = i
	}
	if !p.m().InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	// the focus is on Cancel: enter answers Cancel, no letter answers, and nothing is deleted
	for _, k := range []string{"y", "Y", "n", "P", "p", "D", "d"} {
		n, _ := press(t, p.m(), k)
		if n.pruneConfirm == nil {
			t.Errorf("the letter %q answered the confirmation", k)
		}
	}
	p.f.key("enter")
	if p.f.m.pruneConfirm != nil || p.f.started() {
		t.Error("enter on Cancel did not close the confirmation or started a write")
	}
	if !branchExists(r, "a1") {
		t.Error("a branch is gone")
	}
	check()
}

// A single branch says `branch`, not `branches`, and a count of 1 for what is kept.
func TestTheConfirmationOfOneBranchSaysBranch(t *testing.T) {
	r := pruneWorld(t)
	inStep(t, r, "only")
	mergedBranch(t, r, "lone")
	m := openedWritable(t, r.Root)
	p := pressPrune(t, m)
	text := modalWords(p.modal)
	for _, want := range []string{"Prune 1 merged branch?", "1 not pushed branch kept"} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, p.modal)
		}
	}
}

// P is lit whatever the row the cursor is on: it acts on the repository and not on a row.
func TestPIsLitOnAnyRowOfTheBranchesLevel(t *testing.T) {
	r := pruneWorld(t)
	inStep(t, r, "feat")
	rawGit(t, r, "tag", "v1")
	m := openedWritable(t, r.Root)
	for _, name := range []string{"feat", "main", "origin/main", "v1"} {
		n := onBranches(t, m, name)
		if !testutil.ShortcutEnabled(n.GetShortcuts(), keymap.Prune) {
			t.Errorf("%s: P is greyed: %+v", name, n.availability().Prune)
		}
		if p := pressPrune(t, n); p.f.m.pruneConfirm == nil {
			text, _ := p.f.said()
			t.Errorf("%s: P opened nothing (footer %q)", name, text)
		}
	}
	// the header names it, in the imperative, and the set of keys does not change from a state to another (Rule 130)
	lit := onBranches(t, m, "feat")
	for _, s := range lit.GetShortcuts() {
		if s.Key == keymap.Prune && s.Description != "Prune" {
			t.Errorf("P is named %q", s.Description)
		}
	}
	want := testutil.ShortcutKeys(lit.GetShortcuts())
	if !slices.Contains(want, keymap.Prune) {
		t.Fatalf("the header lists %v: P is not there", want)
	}
	for _, l := range keymap.GitLevels() {
		if got := testutil.ShortcutKeys(onLevel(t, m, l).GetShortcuts()); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("level %s lists %v, want %v", l, got, want)
		}
	}
}

// Nothing to prune is a fact, not a refusal: Info, no confirmation, and what was kept is said.
func TestPWithNothingToPruneSaysSoAtInfo(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, r *gitrepo.Repo)
		want  string
	}{
		"only the current branch": {func(*testing.T, *gitrepo.Repo) {}, gitgraph.ReasonBranchPruneNothing.Text},
		"only protected branches": {func(t *testing.T, r *gitrepo.Repo) {
			elsewhere(t, r, "wt")
			rawGit(t, r, "branch", "my-main", "origin/main")
		}, gitgraph.ReasonBranchPruneNothing.Text},
		"only branches not merged": {func(t *testing.T, r *gitrepo.Repo) { unmergedBranch(t, r, "un") }, gitgraph.ReasonBranchPruneNothing.Text},
		"only never pushed, two": {func(t *testing.T, r *gitrepo.Repo) {
			mergedBranch(t, r, "n1")
			mergedBranch(t, r, "n2")
		}, gitgraph.BranchPruneNothingKept(2).Text},
		"only never pushed, one": {func(t *testing.T, r *gitrepo.Repo) { mergedBranch(t, r, "n1") }, gitgraph.BranchPruneNothingKept(1).Text},
		"case A, ahead of its upstream": {func(t *testing.T, r *gitrepo.Repo) { aheadOfItsUpstream(t, r, "ahead1") },
			gitgraph.BranchPruneNothingKept(1).Text},
		"never pushed and protected": {func(t *testing.T, r *gitrepo.Repo) {
			mergedBranch(t, r, "n1")
			elsewhere(t, r, "wt")
		}, gitgraph.BranchPruneNothingKept(1).Text},
	} {
		t.Run(name, func(t *testing.T) {
			r := pruneWorld(t)
			tc.setup(t, r)
			m := openedWritable(t, r.Root)
			deletes, _ := countDeletes(t)
			branchReads := countMerges(&m)
			check := untouched(t, r)
			p := pressPrune(t, m)
			p.refused(t, tc.want, components.LevelInfo)
			if text, _ := p.f.said(); text != tc.want {
				t.Errorf("footer = %q, want %q", text, tc.want)
			}
			if deletes.Load() != 0 || branchReads.Load() != 0 {
				t.Error("a branch was read or git was asked to delete")
			}
			check()
		})
	}
}

// What is said before git is asked is read from the reads the view makes and the references it holds, with the defaults of
// the remotes: a branch that tracks the default branch of a remote, and one named like a default, is not offered.
func TestTheDefaultBranchesOfTheRemotesAreNeverOffered(t *testing.T) {
	r := pruneWorld(t)
	rawGit(t, r, "update-ref", "refs/remotes/second/develop", r.Head())
	rawGit(t, r, "symbolic-ref", "refs/remotes/second/HEAD", "refs/remotes/second/develop")
	inStep(t, r, "develop")                                 // named like the default of second
	rawGit(t, r, "branch", "tracks-default", "origin/main") // tracks the default of origin
	rawGit(t, r, "update-ref", "refs/heads/master", r.Head())
	inStep(t, r, "free")
	m := openedWritable(t, r.Root)
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation (footer %q)", text)
	}
	if got := namesOfTargets(p.f.m.pruneConfirm.target.branches); !slices.Equal(got, []string{"free"}) {
		t.Errorf("the frozen list is %q, want free alone", got)
	}
	if !strings.Contains(modalWords(p.modal), "4 kept (current, default or checked out elsewhere)") {
		t.Errorf("main, master, develop and tracks-default are not said to be kept:\n%s", p.modal)
	}
}

// --- what greys the key, one computation for the header, the key and the check ---

func TestPIsRefusedBeforeAnyReadForWhatTheViewKnows(t *testing.T) {
	type tc struct {
		name string
		repo func(t *testing.T) *gitrepo.Repo
		set  func(m *Model)
		want func() string
		// level is where the key is pressed; the default is the Branches level
		level keymap.GitLevel
	}
	linuxOnly := func(*Model) {}
	plain := func(t *testing.T) *gitrepo.Repo { return pruneWorld(t) }
	for _, c := range []tc{
		{name: "a detached HEAD", repo: func(t *testing.T) *gitrepo.Repo { r := gitrepo.Detached(t); rawGit(t, r, "branch", "side"); return r },
			set: linuxOnly, want: func() string { return gitgraph.ReasonHeadDetached.Text }},
		{name: "a repository with no commit", repo: func(t *testing.T) *gitrepo.Repo { return gitrepo.Unborn(t) }, set: linuxOnly,
			want: func() string { return gitgraph.ReasonNoCommit.Text }},
		{name: "an unfinished merge", repo: func(t *testing.T) *gitrepo.Repo {
			r := pruneWorld(t)
			rawGit(t, r, "branch", "side")
			r.WriteFile(".git/MERGE_HEAD", r.Head()+"\n")
			return r
		}, set: linuxOnly, want: func() string { return gitgraph.OperationInProgress(gitlock.OpMerge).Text }},
		{name: "a platform that has no writes", repo: plain,
			set:  func(m *Model) { m.facts.GOOS, m.facts.WSL = "windows", wslenv.KindNone },
			want: func() string { return gitgraph.WritesAvailability("windows", wslenv.KindNone).Reason }},
		{name: "a list of remote branches that was cut", repo: plain,
			set:  func(m *Model) { m.refs.TotalRemotes = len(m.refs.Remotes) + 3 },
			want: func() string { return gitgraph.ReasonBranchPruneDefaultUnknown.Text }},
		{name: "a count of the references that is not exact", repo: plain,
			set:  func(m *Model) { m.refs.TotalExact = false },
			want: func() string { return gitgraph.ReasonBranchPruneDefaultUnknown.Text }},
		{name: "the Graph level", repo: plain, set: linuxOnly, level: keymap.GitGraph,
			want: func() string { return keymap.GitReasonOnlyBranchesPrunes }},
		{name: "the Changes level", repo: plain, set: linuxOnly, level: keymap.GitChanges,
			want: func() string { return keymap.GitReasonOnlyBranchesPrunes }},
		{name: "the Stash level", repo: plain, set: linuxOnly, level: keymap.GitStash,
			want: func() string { return keymap.GitReasonOnlyBranchesPrunes }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.repo(t)
			m := openedWritable(t, r.Root)
			c.set(&m)
			level := cmpOr(c.level, keymap.GitBranches)
			m = onLevel(t, m, level)
			reads := countMergedReads(&m)
			deletes, _ := countDeletes(t)
			check := untouched(t, r)
			want := c.want()
			if a := m.availability().Prune; a.Enabled() || a.Reason != want {
				t.Errorf("the key is %+v, want it greyed with %q", a, want)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Prune) {
				t.Error("the header does not grey P")
			}
			f := newFlow(t, m)
			f.key("P")
			text, got := f.said()
			if text != want || got != components.LevelWarning {
				t.Errorf("footer = %q at %v, want %q at Warn", text, got, want)
			}
			if f.started() || f.m.pruneConfirm != nil || f.m.prunePre != nil || reads.Load() != 0 || deletes.Load() != 0 {
				t.Errorf("something started for a refusal the view knew (%d reads, %d starts of git)", reads.Load(), deletes.Load())
			}
			if len(f.g.reg.Snapshot()) != 0 {
				t.Error("a run was registered")
			}
			check()
		})
	}
}

func cmpOr(l, def keymap.GitLevel) keymap.GitLevel {
	if l == "" {
		return def
	}
	return l
}

// While another operation runs on the repository P is refused with the registry's sentence, as every write is.
func TestPIsRefusedWhileAnOperationRunsOnTheRepository(t *testing.T) {
	r := pruneWorld(t)
	inStep(t, r, "feat")
	m := openedWritable(t, r.Root)
	m = branchesAt(t, m)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	f := &flow{t: t, g: g, m: m}
	f.key("P")
	if text, level := f.said(); text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v", text, level)
	}
	if f.m.pruneConfirm != nil || f.m.prunePre != nil {
		t.Error("a read started over an operation that holds the repository")
	}
}

// --- the read ---

// The read is numbered: an answer of another read, another generation or another repository does nothing, esc and a new
// generation end it, and the answer of an ended read opens nothing.
func TestTheReadOfPIsNumberedAndEndedByEscAndByAReread(t *testing.T) {
	r := pruneWorld(t)
	inStep(t, r, "feat")
	m := branchesAt(t, openedWritable(t, r.Root))

	m, cmd := press(t, m, "P")
	read := m.prunePre
	if read == nil || cmd == nil {
		t.Fatal("P did not start the read")
	}
	if got := m.status().Text; got != notePruneChecking {
		t.Errorf("while the read runs the footer says %q", got)
	}
	if n, c := press(t, m, "P"); n.prunePre != read || c != nil {
		t.Error("a second press started another read")
	}
	for name, bad := range map[string]pruneReadMsg{
		"another read":       {seq: read.seq + 1, gen: m.gen, repo: m.repo},
		"another generation": {seq: read.seq, gen: m.gen + 1, repo: m.repo},
		"another repository": {seq: read.seq, gen: m.gen, repo: filepath.Join(m.repo, "elsewhere")},
	} {
		n, c := feed(t, m, bad)
		if n.pruneConfirm != nil || n.prunePre != read || c != nil {
			t.Errorf("%s: the answer was acted on", name)
		}
	}
	answers := msgsOf(cmd)

	ended, _ := press(t, m, "esc")
	if ended.prunePre != nil || ended.pruneConfirm != nil || ended.status().Text == notePruneChecking {
		t.Error("esc did not end the read")
	}
	for _, msg := range answers {
		if n, _ := feed(t, ended, msg); n.pruneConfirm != nil || n.prunePre != nil {
			t.Error("the answer of a read that esc ended opened something")
		}
	}
	again, cmd2 := press(t, m, "ctrl+r")
	if again.prunePre != nil {
		t.Error("ctrl+r did not end the read")
	}
	again = drive(t, again, cmd2)
	for _, msg := range answers {
		if n, _ := feed(t, again, msg); n.pruneConfirm != nil {
			t.Error("the answer of an older generation opened the confirmation")
		}
	}
}

// The reads of P never run in Update (Rule 110): pressing the key returns a Cmd and has read nothing yet.
func TestPressingPReadsNothingInUpdate(t *testing.T) {
	r := pruneWorld(t)
	inStep(t, r, "feat")
	m := branchesAt(t, openedWritable(t, r.Root))
	reads := countMergedReads(&m)
	deletes, _ := countDeletes(t)
	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	_, cmd := press(t, m, "P")
	stop()
	if cmd == nil || reads.Load() != 0 || deletes.Load() != 0 || len(events) != 0 {
		t.Errorf("Cmd %v, %d reads, %d starts of git and %d commands in Update", cmd != nil, reads.Load(), deletes.Load(), len(events))
	}
}

// A read that fails, and a view with no read at all, are refused: not knowing is not knowing there is nothing to lose.
func TestAReadThatFailsOrIsMissingRefusesThePrune(t *testing.T) {
	for name, set := range map[string]func(m *Model){
		"a read that fails": func(m *Model) {
			m.reads.mergedBranches = func(context.Context, string, string) (gitread.MergedBranches, error) {
				return gitread.MergedBranches{}, fmt.Errorf("boom")
			}
		},
		"no read at all": func(m *Model) { m.reads.mergedBranches = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := pruneWorld(t)
			inStep(t, r, "feat")
			m := openedWritable(t, r.Root)
			set(&m)
			deletes, _ := countDeletes(t)
			check := untouched(t, r)
			p := pressPrune(t, m)
			p.refused(t, gitgraph.ReasonCheckFailed.Text, components.LevelError)
			if deletes.Load() != 0 {
				t.Error("git was started")
			}
			check()
		})
	}
}

// What the production reader costs when P is pressed: ONE command and two processes, nothing about a branch.
func TestWhatPCostsInProcesses(t *testing.T) {
	r := pruneWorld(t)
	for _, n := range []string{"a1", "b1", "c1"} {
		inStep(t, r, n)
	}
	m := branchesAt(t, openedWritable(t, r.Root))
	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	f := newFlow(t, m)
	var cmd tea.Cmd
	f.m, cmd = press(t, f.m, "P")
	answers := leafMsgs(cmd)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"for-each-ref"}) || gitread.ProcessCount(events) != 2 {
		t.Errorf("%q, %d processes, want one for-each-ref and 2", subs, gitread.ProcessCount(events))
	}
	if len(answers) != 1 {
		t.Fatalf("the read answered %d messages", len(answers))
	}
	if _, ok := answers[0].(pruneReadMsg); !ok {
		t.Errorf("the answer is %T", answers[0])
	}
}

// --- the confirmation at 80x24 ---

var andMore = regexp.MustCompile(`and (\d+) more`)

// factLines are the lines of facts a scene with every kind of branch says.
var factLines = []string{
	"1 not pushed branch kept", "2 kept (current, default or checked out elsewhere)",
	"and 30 more merged branches are left for another P", explanation,
}

// hundredAndThirty is a scene with a hundred and thirty prunable branches, one that was never pushed and one that another
// work tree has: every line of facts is there.
func hundredAndThirty(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := manyOnMain(t, gitgraph.MaxPrune+30)
	mergedBranch(t, r, "z-never")
	elsewhere(t, r, "z-wt")
	return r
}

// listedNames counts the names of the frozen list the frame shows, and reads the `and N more` that follows them (-1 when
// there is none).
func listedNames(p pruned, frame string) (listed, more int) {
	text := modalWords(frame)
	for _, b := range p.f.m.pruneConfirm.target.branches {
		if strings.Contains(text, " "+b.branch+" ") {
			listed++
		}
	}
	more = -1
	for _, loc := range andMore.FindAllStringSubmatchIndex(text, -1) {
		if strings.HasPrefix(text[loc[1]:], " merged branches") {
			continue // the line of the facts, not the names
		}
		more, _ = strconv.Atoi(text[loc[2]:loc[3]])
	}
	return listed, more
}

// At a terminal tall enough, a hundred branches show their first twenty names, the exact count of the others, and every line of
// facts.
func TestTheConfirmationOfAHundredBranchesListsTwentyNamesAndTheFacts(t *testing.T) {
	m := openedWritable(t, hundredAndThirty(t).Root)
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: 100, Height: 60})
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation (footer %q)", text)
	}
	if got := len(p.f.m.pruneConfirm.target.branches); got != gitgraph.MaxPrune {
		t.Fatalf("%d branches frozen, want the cap %d", got, gitgraph.MaxPrune)
	}
	frame := stripANSI(p.f.m.Render())
	text := modalWords(frame)
	for _, want := range append([]string{"Prune 100 merged branches?", "Delete", "Cancel"}, factLines...) {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, frame)
		}
	}
	listed, more := listedNames(p, frame)
	if listed != 20 || more != gitgraph.MaxPrune-20 {
		t.Errorf("%d names listed and `and %d more`, want 20 and 80", listed, more)
	}
	// they are the first ones by name
	for i, b := range p.f.m.pruneConfirm.target.branches[:20] {
		if !strings.Contains(text, " "+b.branch+" ") {
			t.Errorf("name %d (%s) is not listed", i+1, b.branch)
		}
	}
	if strings.Contains(text, " b020 ") {
		t.Error("the twenty-first name is listed")
	}
}

// plusMore reads the `+N more` that ends a line of names (-1 when there is none).
var plusMore = regexp.MustCompile(`\+(\d+) more`)

// bodyOf is the lines of the message of a confirmation drawn in frame: the lines between the title and the buttons, the blank
// lines that separate them from both left out.
func bodyOf(t *testing.T, frame string) []string {
	t.Helper()
	var lines []string
	for _, l := range strings.Split(frame, "\n") {
		lines = append(lines, strings.TrimSpace(boxChars.Replace(l)))
	}
	title, buttons := -1, -1
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "Prune ") && title < 0:
			title = i
		case strings.Contains(l, "Delete") && strings.Contains(l, "Cancel"):
			buttons = i
		}
	}
	if title < 0 || buttons < title+4 {
		t.Fatalf("no title or no buttons in the frame:\n%s", frame)
	}
	return lines[title+2 : buttons-1]
}

// At 80x24 the viewport is a dozen lines and the frame of a modal takes eight of them: the confirmation fits whatever the
// count, with its title and its buttons, and what it keeps, in this order of importance, is a line of names with the count
// of the others on the same line, then the sentence that says nothing is forced and where the tips are written (short or
// long). The lines of facts are what gives way, from the last one; no blank line is spent between paragraphs. The criterion of the story
// asks `which` branches, and a prune that shows none is not one a user can answer.
func TestTheConfirmationFitsEightyByTwentyFourAndKeepsNamesAndTheExplanation(t *testing.T) {
	m := openedWritable(t, hundredAndThirty(t).Root)
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: 80, Height: 24 - 7 - 1 - 1 - m.GetFooterHeight() - 1})
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation (footer %q)", text)
	}
	frame := stripANSI(p.f.m.Render())
	lines := strings.Split(frame, "\n")
	if len(lines) > p.f.m.height {
		t.Errorf("the frame is %d lines for a viewport of %d: the buttons would be cut", len(lines), p.f.m.height)
	}
	for _, line := range lines {
		if w := ansi.StringWidth(line); w > 80 {
			t.Errorf("a line of the frame is %d cells wide: %q", w, line)
		}
	}
	text := modalWords(frame)
	for _, want := range []string{"Prune 100 merged branches?", "Delete", "Cancel", "b000"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not on screen at 80x24:\n%s", want, frame)
		}
	}
	if low := strings.ToLower(text); !strings.Contains(low, "never forced") || !strings.Contains(low, "tips are written to the log") {
		t.Errorf("the explanation is not on screen at 80x24:\n%s", frame)
	}
	listed, _ := listedNames(p, frame)
	if listed < 1 {
		t.Fatalf("no name is listed:\n%s", frame)
	}
	m2 := plusMore.FindStringSubmatch(text)
	if m2 == nil {
		t.Fatalf("the others are not counted on the line of names:\n%s", frame)
	}
	if n, _ := strconv.Atoi(m2[1]); n != gitgraph.MaxPrune-listed {
		t.Errorf("%d names listed and `+%s more`: the count of the others must be exact", listed, m2[1])
	}
	for _, line := range bodyOf(t, frame) {
		if line == "" {
			t.Errorf("a blank line is spent between paragraphs on a terminal that has no room:\n%s", frame)
		}
	}
	// what is shown of the facts is a prefix of them: they give way from the last one
	order := []string{"1 not pushed branch kept", "2 kept (current, default or checked out elsewhere)", "and 30 more merged branches are left for another P"}
	gone := false
	for _, f := range order {
		switch present := strings.Contains(text, f); {
		case gone && present:
			t.Errorf("%q is on screen while a fact before it is not:\n%s", f, frame)
		case !present:
			gone = true
		}
	}
}

// For every height the frame fits, from the smallest a frame can have to a tall terminal: the title, the buttons, a name, the
// count of the others and the short or the long explanation are always there, and the facts come back one by one as the room
// grows, the long explanation and the blank lines last.
func TestTheConfirmationKeepsWhatMattersAtEveryHeight(t *testing.T) {
	m := openedWritable(t, hundredAndThirty(t).Root)
	var lastFacts int
	for h := 11; h <= 60; h++ {
		v, _ := feed(t, m, tea.WindowSizeMsg{Width: 80, Height: h})
		p := pressPrune(t, v)
		if p.f.m.pruneConfirm == nil {
			t.Fatalf("height %d: no confirmation", h)
		}
		frame := stripANSI(p.f.m.Render())
		if n := len(strings.Split(frame, "\n")); n > h {
			t.Errorf("height %d: the frame is %d lines", h, n)
		}
		text := modalWords(frame)
		for _, want := range []string{"Prune 100 merged branches?", "Delete", "Cancel", "b000"} {
			if !strings.Contains(text, want) {
				t.Errorf("height %d: %q is missing:\n%s", h, want, frame)
			}
		}
		if !strings.Contains(strings.ToLower(text), "tips are written to the log") || !strings.Contains(strings.ToLower(text), "never forced") {
			t.Errorf("height %d: the explanation is missing:\n%s", h, frame)
		}
		if listed, _ := listedNames(p, frame); listed < 1 {
			t.Errorf("height %d: no name listed:\n%s", h, frame)
		}
		facts := 0
		for _, f := range factLines[:3] {
			if strings.Contains(text, f) {
				facts++
			}
		}
		if facts < lastFacts {
			t.Errorf("height %d shows %d lines of facts, fewer than the %d of a shorter terminal", h, facts, lastFacts)
		}
		lastFacts = facts
	}
	if lastFacts != 3 {
		t.Errorf("a terminal of 60 lines shows %d of the 3 facts", lastFacts)
	}
}

// The names that come are the first ones by name, and each is the repository's own text made drawable.
func TestTheNamesOfTheConfirmationAreDrawableAndBounded(t *testing.T) {
	r := pruneWorld(t)
	long := strings.Repeat("é", 70)
	for _, name := range []string{"a\u202eb", "c\u200bd", long} {
		rawGit(t, r, "update-ref", "refs/remotes/origin/"+name, r.Head())
		rawGit(t, r, "update-ref", "refs/heads/"+name, r.Head())
		rawGit(t, r, "config", "branch."+name+".remote", "origin")
		rawGit(t, r, "config", "branch."+name+".merge", "refs/heads/"+name)
	}
	m := openedWritable(t, r.Root)
	p := pressPrune(t, m)
	if p.f.m.pruneConfirm == nil {
		text, _ := p.f.said()
		t.Fatalf("no confirmation (footer %q)", text)
	}
	if strings.ContainsAny(p.modal, "\x1b\u202e\u200b") {
		t.Errorf("a name reached the screen as it is:\n%q", p.modal)
	}
	for _, line := range strings.Split(p.modal, "\n") {
		if w := ansi.StringWidth(line); w > testWidth {
			t.Errorf("a line is %d cells wide", w)
		}
	}
	if strings.Contains(p.modal, long) {
		t.Error("a name of 70 cells was not cut")
	}
}

// --- the registry and the table of the keys ---

func TestPDeclaresTheBranchCommandAlone(t *testing.T) {
	runs, ok := gitgraph.ActionRuns(keymap.ActPruneBranches)
	if !ok || len(runs) != 1 || runs[0].Sub != "branch" || runs[0].Profile != gitexec.WriteLocal {
		t.Errorf("runs = %+v", runs)
	}
	if gitgraph.TouchesFiles(keymap.ActPruneBranches) {
		t.Error("pruning branches is gated by the table: it converts no file")
	}
}
