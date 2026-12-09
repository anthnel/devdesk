package gitview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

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

// GG-29 (DEVDESK-931): `D` on a local branch of the Branches level deletes it when it is merged, never forced. The
// tests drive the key the way the router does (the rig), on real repositories and the real git, and read the result
// from the repository, the registry and the footer. The contract of production they hold (internal/ui/gitgraph/gitview,
// the file is delete_branch.go):
//
//	reader.branchMerge  func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error)
//	                    // production: gitread.ReadBranchMerge; a nil one is a check that failed, never a "merged"
//	var deleteRun = gitexec.Run     // the one start of git by the deletion: a test counts it or makes git fail
//	Model.deleteConfirm *deleteConfirm            // the open confirmation, nil otherwise
//	Model.deletePre     *deleteRead               // the read the key waits for, {seq, gen int, ...}
//	type deleteReadMsg struct { seq, gen int; repo string; merge gitread.BranchMerge; err error }   // an Answer
//	type deletePickedMsg struct { gen int; label string }                                          // an Answer
//	type deleteCancelledMsg struct{ gen int }                                                      // an Answer
//	const deleteLabel = "Delete"
//	var deleteReadSeq, deleteGeneration atomic.Int64          // moved in Update only; the package's, not the model's
//	func noteCheckingDelete(branch string) string             // "Checking " + gitgraph.Subject(branch) + "..." (the footer while the read runs)
//	func parseDeleted(stdout string) (branch, short string, ok bool)   // the one line `Deleted branch <b> (was <short>).`
//	Write.Keep func() string; GitOpResultMsg.kept string; Model.kept string   // delete_kept_test.go
//
// The sentences: the modal's title is `Delete <branch> (was <8 hex>)?` (the branch drawable and cut at 40 cells), its
// message starts with the notice of JudgeDelete when there is one, and its buttons are Delete and Cancel, Cancel having the
// focus, no letter answering, not Safe(). The success sentence, which is also the derived line `Model.kept` keeps without a
// timer, is `Deleted <branch> (was <8 hex>) — N creates it back` (deletedText below), at most 80 cells.

// deletedText is the sentence of a success: the first 8 digits of the commit the branch was on, which is what the
// modal said, and not the abbreviation git printed (it depends on the repository).
func deletedText(name, tip string) string {
	return "Deleted " + gitgraph.Subject(name) + " (was " + tip[:8] + ") — N creates it back"
}

// deleteWorld is a repository with an upstream: main tracks origin/main and is in step with it.
func deleteWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	return gitrepo.WithRemotes(t)
}

// mergedBranch makes a branch at HEAD, which nothing distinguishes from main.
func mergedBranch(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	rawGit(t, r, "branch", name)
	return branchOf(r, name)
}

// unmergedBranch makes a branch with one commit HEAD does not hold.
func unmergedBranch(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	return branchWithFile(r, name, name+".txt", name+"\n")
}

// countDeletes counts the starts of git by the deletion and keeps the Specs it was started with.
func countDeletes(t *testing.T) (*atomic.Int32, *[]gitexec.Spec) {
	t.Helper()
	var n atomic.Int32
	var specs []gitexec.Spec
	old := deleteRun
	deleteRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		n.Add(1)
		specs = append(specs, s)
		return old(ctx, s)
	}
	t.Cleanup(func() { deleteRun = old })
	return &n, &specs
}

// stubDelete makes git answer the deletion with a text no repository can be made to produce on demand.
func stubDelete(t *testing.T, res gitexec.Result, err error) {
	t.Helper()
	old := deleteRun
	deleteRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return res, err }
	t.Cleanup(func() { deleteRun = old })
}

// countMerges counts the reads of what a branch holds that HEAD does not.
func countMerges(m *Model) *atomic.Int32 {
	var n atomic.Int32
	base := m.reads.branchMerge
	m.reads.branchMerge = func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error) {
		n.Add(1)
		return base(ctx, repo, req)
	}
	return &n
}

// deliverDelete runs the Cmd a key returned the way the runtime does for what the view's own Cmds answer: the answers
// of the deletion are fed back, the start of a run is admitted by the registry, and the rest (the timers of the footer)
// is left alone so that the footer can be read.
func (g *rig) deliverDelete(m Model, cmd tea.Cmd) (Model, *inflight, tea.Msg) {
	g.t.Helper()
	var (
		f    *inflight
		busy tea.Msg
	)
	pending := []tea.Cmd{cmd}
	for steps := 0; len(pending) > 0; steps++ {
		if steps > 50 {
			g.t.Fatal("the view keeps returning commands")
		}
		c := pending[0]
		pending = pending[1:]
		for _, msg := range msgsOf(c) {
			switch msg.(type) {
			case deleteReadMsg, deletePickedMsg, deleteCancelledMsg:
				var next tea.Cmd
				m, next = feed(g.t, m, msg)
				pending = append(pending, next)
			case jobs.StartMsg:
				m, f, busy = g.admit(m, func() tea.Msg { return msg })
			}
		}
	}
	return m, f, busy
}

// deleted is what pressing D on a branch (and, when the test asks, Delete) came to.
type deleted struct {
	m     Model
	g     *rig
	f     *inflight
	busy  tea.Msg
	modal string // the confirmation as it was drawn, empty when none opened
	after string // the footer right after the last key
	level components.Level
}

// pressDeleteOn presses D on the branch. A confirmation is left open (then f is nil); see confirm.
func pressDeleteOn(t *testing.T, m Model, name string) deleted {
	t.Helper()
	m = onBranches(t, m, name)
	g := newRig(t)
	m, cmd := press(t, m, "D")
	d := deleted{g: g}
	d.m, d.f, d.busy = g.deliverDelete(m, cmd)
	if d.m.deleteConfirm != nil {
		d.modal = stripANSI(screen(d.m))
	}
	d.after, d.level = footerNow(d.m), d.m.footer.Level()
	return d
}

// confirm picks Delete in an open confirmation: the focus is on Cancel, so left moves to Delete.
func (d deleted) confirm(t *testing.T) deleted {
	t.Helper()
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation is open (footer %q)", d.after)
	}
	m, _ := press(t, d.m, "left")
	m, cmd := press(t, m, "enter")
	d.m, d.f, d.busy = d.g.deliverDelete(m, cmd)
	d.modal = ""
	d.after, d.level = footerNow(d.m), d.m.footer.Level()
	return d
}

func (d deleted) finish(t *testing.T) (Model, GitOpResultMsg) {
	t.Helper()
	if d.f == nil {
		t.Fatalf("nothing started (footer %q)", d.after)
	}
	return d.f.finish(d.m)
}

// refused asserts that nothing started, no confirmation is open and the footer says sentence at level.
func (d deleted) refused(t *testing.T, sentence string, level components.Level) {
	t.Helper()
	if d.f != nil || d.busy != nil {
		t.Fatalf("a write started: footer %q", d.after)
	}
	if d.m.deleteConfirm != nil {
		t.Errorf("a confirmation is open for a refused deletion:\n%s", d.modal)
	}
	if !strings.HasPrefix(d.after, sentence) || d.level != level {
		t.Errorf("footer = %q at %v, want %q at %v", d.after, d.level, sentence, level)
	}
	if runs := d.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
}

// refs is what the references of the repository say, in full: a refused deletion leaves it as it was.
func refsOf(r *gitrepo.Repo) string {
	return strings.TrimSpace(r.Git("for-each-ref", "--format=%(refname) %(objectname)"))
}

// stateOf is snapshot for a repository whose HEAD may be detached (snapshot reads the branch HEAD names).
func stateOf(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	if r.Try("symbolic-ref", "-q", "HEAD").Err == nil {
		return snapshot(t, r)
	}
	return rawGit(t, r, "rev-parse", "HEAD") + "\n" + r.Git("status", "--porcelain=v2", "-z", "--untracked-files=all") + "\n" + r.Git("ls-files", "--stage")
}

// untouched is the state a refusal must leave: the references, the configuration of the branches and every byte of the
// work tree and the index.
func untouched(t *testing.T, r *gitrepo.Repo) func() {
	t.Helper()
	refs, snap := refsOf(r), stateOf(t, r)
	cfg := r.Try("config", "--get-regexp", `^branch\.`).Stdout
	return func() {
		t.Helper()
		if got := refsOf(r); got != refs {
			t.Errorf("the references changed:\n%s\nwas\n%s", got, refs)
		}
		if got := stateOf(t, r); got != snap {
			t.Error("the status, the index or the work tree changed")
		}
		if got := r.Try("config", "--get-regexp", `^branch\.`).Stdout; got != cfg {
			t.Errorf("the configuration of the branches changed:\n%s\nwas\n%s", got, cfg)
		}
	}
}

// T1: D on a merged branch asks first and starts nothing: the read is one numbered Cmd, git is not asked to delete,
// the confirmation names the commit, says what git cannot (it was never pushed), and has the focus on Cancel.
func TestDOnAMergedBranchOpensTheConfirmationAndStartsNothing(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	m := openedWritable(t, r.Root)
	merges := countMerges(&m)
	deletes, _ := countDeletes(t)
	check := untouched(t, r)

	d := pressDeleteOn(t, m, "feat")
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation (footer %q at %v)", d.after, d.level)
	}
	if d.f != nil || d.busy != nil || len(d.g.reg.Snapshot()) != 0 {
		t.Error("a write started before the user answered")
	}
	if merges.Load() != 1 || deletes.Load() != 0 {
		t.Errorf("%d reads of the branch and %d starts of git, want 1 and 0", merges.Load(), deletes.Load())
	}
	for _, want := range []string{"Delete", "feat", "(was " + tip[:8] + ")?", "Cancel", gitgraph.BranchUnpushed("feat").Text} {
		if !strings.Contains(d.modal, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, d.modal)
		}
	}
	if strings.Index(d.modal, gitgraph.BranchUnpushed("feat").Text) > strings.Index(d.modal, "Cancel") {
		t.Error("the notice comes after the buttons")
	}
	if !d.m.InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	// the focus is on Cancel: enter answers Cancel, no letter answers, and nothing is deleted
	for _, k := range []string{"y", "Y", "n", "D", "d"} {
		n, _ := press(t, d.m, k)
		if n.deleteConfirm == nil {
			t.Errorf("the letter %q answered the confirmation", k)
		}
	}
	m2, cmd := press(t, d.m, "enter")
	m2, f, _ := d.g.deliverDelete(m2, cmd)
	if f != nil || m2.deleteConfirm != nil {
		t.Error("enter on Cancel did not close the confirmation or started a write")
	}
	if !branchExists(r, "feat") {
		t.Error("the branch is gone")
	}
	check()
}

// T2: Delete starts ONE git command, `branch --delete --end-of-options <name>`, and the branch goes with its
// configuration and its reflog; nothing else of the repository moves, the remote-tracking branch stays and so does
// every other branch. The success is said with the commit it was on, and the sentence stays.
func TestDeleteRunsOneSafeDeleteAndTheBranchGoesWithItsConfigurationAndItsReflog(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	rawGit(t, r, "push", "-q", "-u", "origin", "feat")
	rawGit(t, r, "branch", "keep")
	rawGit(t, r, "config", "branch.feat.description", "a description")
	m := openedWritable(t, r.Root)
	deletes, specs := countDeletes(t)
	remote := refsOf(r.Remotes["origin"])
	tracking := rawGit(t, r, "rev-parse", "refs/remotes/origin/feat")
	snap := snapshot(t, r)
	if _, err := os.Stat(filepath.Join(r.GitDir, "logs", "refs", "heads", "feat")); err != nil {
		t.Fatalf("control: the branch has no reflog, so the test proves nothing: %v", err)
	}

	d := pressDeleteOn(t, m, "feat")
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation (footer %q)", d.after)
	}
	if strings.Contains(d.modal, "not been pushed") {
		t.Errorf("a branch in step with its upstream is told it was not pushed:\n%s", d.modal)
	}
	d = d.confirm(t)
	if d.f == nil {
		t.Fatalf("Delete started nothing (footer %q)", d.after)
	}
	if got := d.m.status().Text; got != "Deleting feat..." {
		t.Errorf("while it runs the footer says %q", got)
	}
	m, res := d.finish(t)
	if res.Outcome != OutcomeDone || d.g.footer != deletedText("feat", tip) || d.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, d.g.footer, d.g.level, res.LogText())
	}
	if deletes.Load() != 1 {
		t.Fatalf("git was started %d times", deletes.Load())
	}
	want := gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{"feat"}}
	if got := (*specs)[0]; got.Repo != want.Repo || got.Profile != want.Profile || got.Sub != want.Sub ||
		strings.Join(got.Opts, " ") != "--delete" || strings.Join(got.Revs, " ") != "feat" || len(got.Paths) != 0 {
		t.Errorf("the command was %+v, want %+v", got, want)
	}
	if branchExists(r, "feat") {
		t.Fatal("the branch is still there")
	}
	if cfg := r.Try("config", "--get-regexp", `^branch\.feat\.`).Stdout; cfg != "" {
		t.Errorf("the configuration of the branch stayed: %q", cfg)
	}
	if _, err := os.Stat(filepath.Join(r.GitDir, "logs", "refs", "heads", "feat")); err == nil {
		t.Error("the reflog of the branch stayed")
	}
	if !branchExists(r, "keep") || !branchExists(r, "main") {
		t.Error("another branch went")
	}
	if got := rawGit(t, r, "rev-parse", "refs/remotes/origin/feat"); got != tracking {
		t.Error("the remote-tracking branch moved")
	}
	if got := refsOf(r.Remotes["origin"]); got != remote {
		t.Errorf("the remote changed:\n%s\nwas\n%s", got, remote)
	}
	if got := snapshot(t, r); got != snap {
		t.Error("HEAD, the index or the work tree changed")
	}
	// the references are read again: the row is gone from the table
	for _, row := range m.branches.Visible() {
		if row.Ref.Name == "feat" {
			t.Error("the table still lists the branch")
		}
	}
	// and the sentence is kept without a timer: it is there after the footer's own expiry
	if got := stripANSI(m.RenderFooter(testWidth)); !strings.Contains(got, deletedText("feat", tip)) {
		t.Errorf("the footer does not keep %q:\n%s", deletedText("feat", tip), got)
	}
}

// T3: every refusal that is known before git is asked leaves the repository as it was, starts no process, opens no
// confirmation and says its reason at Warn; the key is greyed with the same reason (one availability for the header,
// the key and the check of startWrite, Rule 130).
func TestDIsRefusedBeforeAnyReadForWhatTheViewKnows(t *testing.T) {
	type tc struct {
		name   string
		repo   func(t *testing.T) (*gitrepo.Repo, func(m *Model))
		branch string
		want   func(m Model) string
	}
	linuxOnly := func(m *Model) {}
	for _, c := range []tc{
		{"the current branch", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) { return deleteWorld(t), linuxOnly }, "main",
			func(Model) string { return gitgraph.ReasonBranchDeleteCurrent.Text }},
		{"a branch another work tree has", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) { return gitrepo.Worktree(t), linuxOnly }, "main",
			func(m Model) string {
				ref, _ := m.localBranch("main")
				return gitgraph.BranchElsewhere("main", ref.Worktree).Text
			}},
		{"a name git would not take literally", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := newRepo(t)
			rawGit(t, r, "update-ref", "refs/heads/HEAD", r.Head())
			return r, linuxOnly
		}, "HEAD", func(Model) string { return gitgraph.ReasonBranchDeleteNameUnsafe.Text }},
		{"a detached HEAD", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := gitrepo.Detached(t)
			rawGit(t, r, "branch", "side")
			return r, linuxOnly
		}, "side", func(Model) string { return gitgraph.ReasonHeadDetached.Text }},
		{"an unfinished merge", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := newRepo(t)
			rawGit(t, r, "branch", "side")
			r.WriteFile(".git/MERGE_HEAD", r.Head()+"\n")
			return r, linuxOnly
		}, "side", func(Model) string { return gitgraph.OperationInProgress(gitlock.OpMerge).Text }},
		{"a platform that has no writes", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := newRepo(t)
			rawGit(t, r, "branch", "side")
			return r, func(m *Model) { m.facts.GOOS, m.facts.WSL = "windows", wslenv.KindNone }
		}, "side", func(Model) string { return gitgraph.WritesAvailability("windows", wslenv.KindNone).Reason }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, set := c.repo(t)
			m := openedWritable(t, r.Root)
			set(&m)
			merges := countMerges(&m)
			deletes, _ := countDeletes(t)
			check := untouched(t, r)

			if c.name == "an unfinished merge" && m.facts.State.Operation == gitlock.OpNone {
				t.Fatal("the view does not see the merge: the test proves nothing")
			}
			m = onBranches(t, m, c.branch)
			want := c.want(m)
			if a := m.availability().Delete; a.Enabled() || a.Reason != want {
				t.Errorf("the key is %+v, want it greyed with %q", a, want)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
				t.Error("the header does not grey D")
			}
			d := pressDeleteOn(t, m, c.branch)
			d.refused(t, want, components.LevelWarning)
			if merges.Load() != 0 || deletes.Load() != 0 {
				t.Errorf("%d reads and %d starts of git for a refusal the view knew", merges.Load(), deletes.Load())
			}
			check()
		})
	}
}

// The cells of the table: a remote branch and a tag are never deleted from here (a remote branch only by a push, which
// DevDesk does not do, and a tag by no key at all), and a row that is not there says so.
func TestDOnARemoteBranchOrATagIsGreyedWithTheReasonOfTheTable(t *testing.T) {
	r := deleteWorld(t)
	rawGit(t, r, "tag", "v1")
	m := openedWritable(t, r.Root)
	remote, merges, check := refsOf(r.Remotes["origin"]), countMerges(&m), untouched(t, r)
	for _, name := range []string{"origin/main", "second/main", "v1"} {
		d := pressDeleteOn(t, m, name)
		if a := d.m.availability().Delete; a.Enabled() || a.Reason == "" {
			t.Errorf("%s: D is %+v", name, a)
		} else {
			d.refused(t, a.Reason, components.LevelWarning)
		}
		if !testutil.ShortcutDisabled(d.m.GetShortcuts(), keymap.Delete) {
			t.Errorf("%s: the header does not grey D", name)
		}
	}
	if merges.Load() != 0 {
		t.Errorf("%d reads for rows that never delete", merges.Load())
	}
	if refsOf(r.Remotes["origin"]) != remote {
		t.Error("the remote changed")
	}
	check()
}

// A bare repository is a repository the branches of which are deleted like any other's: nothing there is a work tree.
func TestDInABareRepositoryDeletesAMergedBranch(t *testing.T) {
	r := gitrepo.Bare(t)
	rawGit(t, r, "branch", "side")
	m := openedWritable(t, r.Root)
	d := pressDeleteOn(t, m, "side")
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation in a bare repository (footer %q)", d.after)
	}
	d = d.confirm(t)
	if _, res := d.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	if branchExists(r, "side") {
		t.Error("the branch is still there")
	}
}

// T4: what the read says refuses without a confirmation and without git: commits HEAD does not hold (case B of the
// measure too: merged into its upstream and not into HEAD, which git deletes with a warning), commits not pushed to
// the upstream (case A: git refuses it, the view says it first), each as the registry words it, each leaving the
// repository as it was.
func TestWhatTheReadSaysRefusesTheDeletionAndLeavesTheRepositoryAsItWas(t *testing.T) {
	for _, c := range []struct {
		name   string
		branch string
		setup  func(t *testing.T, r *gitrepo.Repo)
		want   string
	}{
		{"commits HEAD does not hold", "un", func(t *testing.T, r *gitrepo.Repo) { unmergedBranch(t, r, "un") },
			gitgraph.BranchNotMerged("un", 1, false, "main").Text},
		{"merged into its upstream and not into HEAD (case B)", "b", func(t *testing.T, r *gitrepo.Repo) {
			unmergedBranch(t, r, "b")
			rawGit(t, r, "push", "-q", "-u", "origin", "b")
		}, gitgraph.BranchNotMerged("b", 1, false, "main").Text},
		{"merged into HEAD and ahead of its upstream (case A)", "a", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "switch", "-q", "-c", "a")
			rawGit(t, r, "push", "-q", "-u", "origin", "a")
			r.CommitFile("az.txt", "z\n", "az")
			rawGit(t, r, "switch", "-q", "main")
			rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge a", "a")
		}, gitgraph.BranchNotInUpstream("a", 1, "origin/a").Text},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deleteWorld(t)
			c.setup(t, r)
			m := openedWritable(t, r.Root)
			deletes, _ := countDeletes(t)
			check := untouched(t, r)
			d := pressDeleteOn(t, m, c.branch)
			d.refused(t, c.want, components.LevelWarning)
			if deletes.Load() != 0 {
				t.Error("git was started for a deletion the read refused")
			}
			if !branchExists(r, c.branch) {
				t.Error("the branch is gone")
			}
			check()
		})
	}
}

// What is said about a branch that goes: no upstream and a gone upstream are notices in the confirmation, in front.
func TestTheConfirmationSaysWhatGitCannotAboutTheUpstream(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "lone")
	mergedBranch(t, r, "orphaned")
	rawGit(t, r, "config", "branch.orphaned.remote", "origin")
	rawGit(t, r, "config", "branch.orphaned.merge", "refs/heads/orphaned")
	m := openedWritable(t, r.Root)
	for branch, want := range map[string]string{
		"lone":     gitgraph.BranchUnpushed("lone").Text,
		"orphaned": gitgraph.BranchUpstreamGone("orphaned").Text,
	} {
		d := pressDeleteOn(t, m, branch)
		if d.m.deleteConfirm == nil {
			t.Fatalf("%s: no confirmation (footer %q)", branch, d.after)
		}
		if !strings.Contains(d.modal, want) {
			t.Errorf("%s: the confirmation does not say %q:\n%s", branch, want, d.modal)
		}
	}
}

// A read that fails, and a view with no read at all, are refused: not knowing is not knowing it is merged.
func TestAReadThatFailsOrIsMissingRefusesTheDeletion(t *testing.T) {
	for name, set := range map[string]func(m *Model){
		"a read that fails": func(m *Model) {
			m.reads.branchMerge = func(context.Context, string, gitread.BranchMergeRequest) (gitread.BranchMerge, error) {
				return gitread.BranchMerge{}, errors.New("boom")
			}
		},
		"no read at all": func(m *Model) { m.reads.branchMerge = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := deleteWorld(t)
			mergedBranch(t, r, "feat")
			m := openedWritable(t, r.Root)
			set(&m)
			deletes, _ := countDeletes(t)
			check := untouched(t, r)
			d := pressDeleteOn(t, m, "feat")
			d.refused(t, gitgraph.ReasonCheckFailed.Text, components.LevelError)
			if deletes.Load() != 0 {
				t.Error("git was started")
			}
			check()
		})
	}
}

// The answer of the read is compared with what the view displays: a branch that moved, one that is gone and one that
// another work tree took are not deleted on the strength of a picture that is out of date.
func TestTheAnswerOfTheReadIsComparedWithWhatTheViewDisplays(t *testing.T) {
	t.Run("the tip moved", func(t *testing.T) {
		r := deleteWorld(t)
		mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		m.reads.branchMerge = func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error) {
			got, err := gitread.ReadBranchMerge(ctx, repo, req)
			got.Tip = strings.Repeat("a", 40)
			return got, err
		}
		check := untouched(t, r)
		pressDeleteOn(t, m, "feat").refused(t, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning)
		check()
	})
	t.Run("the branch is gone", func(t *testing.T) {
		r := deleteWorld(t)
		mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		rawGit(t, r, "branch", "-D", "feat")
		d := pressDeleteOn(t, m, "feat")
		d.refused(t, gitgraph.ReasonBranchNotFound.Text, components.LevelWarning)
	})
	t.Run("another work tree took it", func(t *testing.T) {
		r := deleteWorld(t)
		mergedBranch(t, r, "feat")
		m := openedWritable(t, r.Root)
		rawGit(t, r, "worktree", "add", "-q", filepath.Join(t.TempDir(), "elsewhere"), "feat")
		d := pressDeleteOn(t, m, "feat")
		if !strings.HasPrefix(d.after, "feat is checked out at ") || d.level != components.LevelWarning {
			t.Errorf("footer %q at %v, want the sentence of a branch another work tree has", d.after, d.level)
		}
		if d.f != nil || d.m.deleteConfirm != nil || !branchExists(r, "feat") {
			t.Error("the branch another work tree has was offered for deletion")
		}
	})
}

// The read is numbered: an answer of another read, another generation or another repository does nothing, esc and a
// new generation end it, and the answer of an ended read opens nothing.
func TestTheReadOfDIsNumberedAndEndedByEscAndByAReread(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	m := onBranches(t, openedWritable(t, r.Root), "feat")

	m, cmd := press(t, m, "D")
	read := m.deletePre
	if read == nil || cmd == nil {
		t.Fatal("D did not start the read")
	}
	if got := m.status().Text; got != noteCheckingDelete("feat") {
		t.Errorf("while the read runs the footer says %q", got)
	}
	if n, c := press(t, m, "D"); n.deletePre != read || c != nil {
		t.Error("a second press started another read")
	}
	for name, bad := range map[string]deleteReadMsg{
		"another read":       {seq: read.seq + 1, gen: m.gen, repo: m.repo},
		"another generation": {seq: read.seq, gen: m.gen + 1, repo: m.repo},
		"another repository": {seq: read.seq, gen: m.gen, repo: filepath.Join(m.repo, "elsewhere")},
	} {
		n, c := feed(t, m, bad)
		if n.deleteConfirm != nil || n.deletePre != read || c != nil {
			t.Errorf("%s: the answer was acted on", name)
		}
	}
	answers := msgsOf(cmd)

	ended, _ := press(t, m, "esc")
	if ended.deletePre != nil || ended.deleteConfirm != nil || ended.status().Text == noteCheckingDelete("feat") {
		t.Error("esc did not end the read")
	}
	for _, msg := range answers {
		if n, _ := feed(t, ended, msg); n.deleteConfirm != nil || n.deletePre != nil {
			t.Error("the answer of a read that esc ended opened something")
		}
	}
	again, cmd2 := press(t, m, "ctrl+r")
	if again.deletePre != nil {
		t.Error("ctrl+r did not end the read")
	}
	again = drive(t, again, cmd2)
	for _, msg := range answers {
		if n, _ := feed(t, again, msg); n.deleteConfirm != nil {
			t.Error("the answer of an older generation opened the confirmation")
		}
	}
}

// The pick: Delete reads the availability again and compares the frozen target (the branch, its tip, HEAD and the
// status) with the display; the check before the write and the Run read the repository once more. Whatever changed in
// between is a refusal that deletes nothing and leaves the branch where it is.
func TestWhatChangesBetweenTheQuestionAndTheAnswerIsCaughtBeforeGit(t *testing.T) {
	for _, c := range []struct {
		name  string
		after func(t *testing.T, r *gitrepo.Repo)
		want  string
		lvl   components.Level
	}{
		{"HEAD moved", func(t *testing.T, r *gitrepo.Repo) { r.CommitFile("later.txt", "l\n", "later") },
			gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"the branch moved", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "refs/heads/feat", rawGit(t, r, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "x"))
		}, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"another work tree took it", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "worktree", "add", "-q", filepath.Join(t.TempDir(), "elsewhere"), "feat")
		}, "feat is checked out at ", components.LevelWarning},
		{"a lock on the reference", func(t *testing.T, r *gitrepo.Repo) { lockAt(t, r, "refs/heads/feat.lock") },
			"Another git process is running in this repository", components.LevelError},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := deleteWorld(t)
			mergedBranch(t, r, "feat")
			m := openedWritable(t, r.Root)
			deletes, _ := countDeletes(t)
			d := pressDeleteOn(t, m, "feat")
			if d.m.deleteConfirm == nil {
				t.Fatalf("no confirmation (footer %q)", d.after)
			}
			c.after(t, r)
			refs := refsOf(r)
			d = d.confirm(t)
			if d.f != nil {
				d.m, _ = d.finish(t)
				if !strings.HasPrefix(d.g.footer, c.want) || d.g.level != c.lvl {
					t.Errorf("footer %q at %v, want %q at %v", d.g.footer, d.g.level, c.want, c.lvl)
				}
			} else if !strings.HasPrefix(d.after, c.want) || d.level != c.lvl {
				t.Errorf("footer %q at %v, want %q at %v", d.after, d.level, c.want, c.lvl)
			}
			if deletes.Load() != 0 {
				t.Error("git was asked to delete")
			}
			if !branchExists(r, "feat") || refsOf(r) != refs {
				t.Error("the branch or another reference changed")
			}
		})
	}
}

// T7, case C of the measure: the view accepted (a stale or wrong picture says merged) and git refuses, because the
// branch holds commits HEAD does not: git is the last net. The result is the registry's sentence, at Warn; the branch
// stays and so does every byte of the repository; the forced delete is spelled nowhere.
func TestGitIsTheLastNetWhenTheViewWasWrong(t *testing.T) {
	r := deleteWorld(t)
	unmergedBranch(t, r, "un")
	m := openedWritable(t, r.Root)
	m.reads.branchMerge = func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error) {
		got, err := gitread.ReadBranchMerge(ctx, repo, req)
		got.NotInHead, got.NotInHeadCapped = 0, false // a picture that says merged
		return got, err
	}
	deletes, specs := countDeletes(t)
	check := untouched(t, r)
	d := pressDeleteOn(t, m, "un")
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation (footer %q)", d.after)
	}
	d = d.confirm(t)
	m, res := d.finish(t)
	if res.Outcome == OutcomeDone || d.g.footer != gitgraph.BranchDeleteUnmerged("un").Text || d.g.level != components.LevelWarning {
		t.Errorf("outcome %v, footer %q at %v (%q)", res.Outcome, d.g.footer, d.g.level, res.LogText())
	}
	if deletes.Load() != 1 || strings.Join((*specs)[0].Opts, " ") != "--delete" {
		t.Errorf("%d starts of git with %+v", deletes.Load(), *specs)
	}
	if strings.Contains(stripANSI(screen(m)), "git branch -D") {
		t.Error("the view repeats git's advice to force")
	}
	check()
}

// T8: what git says is read from whole lines of the dated table (measured_delete_test.go), and only when it names the
// branch that was asked for; the registry's sentence comes out, git's words go to the log and nowhere else.
func TestWhatGitSaysOfADeletionIsSaidAsTheRegistrySaysIt(t *testing.T) {
	exit := &gitexec.ExitError{Sub: "branch", Code: 1}
	for name, tc := range map[string]struct {
		res  gitexec.Result
		err  error
		want string
		done bool
		lvl  components.Level
	}{
		"a success": {gitexec.Result{Stdout: "Deleted branch feat (was 1234567).\n"}, nil, "", true, components.LevelInfo},
		"a success git warns about (merged to the upstream, not to HEAD)": {
			gitexec.Result{Stdout: "Deleted branch feat (was 1234567).\n", Stderr: "warning: deleting branch 'feat' that has been merged to\n         'refs/remotes/origin/feat', but not yet merged to HEAD\n"},
			nil, "", true, components.LevelWarning},
		"not fully merged": {gitexec.Result{Stderr: "error: the branch 'feat' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D feat'\n"}, exit,
			gitgraph.BranchDeleteUnmerged("feat").Text, false, components.LevelWarning},
		"not fully merged, with the warning of an upstream": {gitexec.Result{Stderr: "warning: not deleting branch 'feat' that is not yet merged to\n         'refs/remotes/origin/feat', even though it is merged to HEAD\nerror: the branch 'feat' is not fully merged\n"}, exit,
			gitgraph.BranchDeleteUnmerged("feat").Text, false, components.LevelWarning},
		"used by a work tree": {gitexec.Result{Stderr: "error: cannot delete branch 'feat' used by worktree at '/work/tree'\n"}, exit,
			gitgraph.BranchElsewhere("feat", "/work/tree").Text, false, components.LevelWarning},
		"not found": {gitexec.Result{Stderr: "error: branch 'feat' not found\n"}, exit,
			gitgraph.ReasonBranchNotFound.Text, false, components.LevelWarning},
		"another branch named": {gitexec.Result{Stderr: "error: the branch 'other' is not fully merged\n"}, exit,
			gitgraph.BranchNotDeleted("feat").Text, false, components.LevelError},
		"a text nobody measured": {gitexec.Result{Stderr: "fatal: something new\nsecret-token=hunter2\n"}, exit,
			gitgraph.BranchNotDeleted("feat").Text, false, components.LevelError},
		"a time limit": {gitexec.Result{}, gitexec.ErrTimeout, gitgraph.BranchNotDeleted("feat").Text, false, components.LevelError},
		"a signal":     {gitexec.Result{}, &gitexec.ExitError{Sub: "branch", Code: -1, Signal: "killed"}, gitgraph.BranchNotDeleted("feat").Text, false, components.LevelError},
	} {
		t.Run(name, func(t *testing.T) {
			r := deleteWorld(t)
			tip := mergedBranch(t, r, "feat")
			m := openedWritable(t, r.Root)
			// the abbreviation git prints is the start of the commit the confirmation named: the view reads it back
			// (a line that says another commit is TestADeletionOfABranchThatMovedBeforeGitNeverClaimsTheFrozenCommit)
			tc.res.Stdout = strings.ReplaceAll(tc.res.Stdout, "1234567", tip[:7])
			stubDelete(t, tc.res, tc.err)
			d := pressDeleteOn(t, m, "feat").confirm(t)
			m, res := d.finish(t)
			want := tc.want
			if tc.done {
				want = deletedText("feat", tip)
			}
			if (res.Outcome == OutcomeDone) != tc.done || !strings.HasPrefix(d.g.footer, want) || d.g.level != tc.lvl {
				t.Errorf("outcome %v, footer %q at %v; want done %v, %q at %v", res.Outcome, d.g.footer, d.g.level, tc.done, want, tc.lvl)
			}
			if strings.Contains(stripANSI(screen(m)), "hunter2") || strings.Contains(d.g.footer, "hunter2") {
				t.Error("git's own words reached the screen")
			}
			if !tc.done && strings.Contains(d.g.footer, "git branch -D") {
				t.Errorf("the footer repeats git's advice to force: %q", d.g.footer)
			}
		})
	}
}

// parseDeleted reads the one line git prints for a success, as measured: the branch and the abbreviation, nothing
// else, and nothing when the line is not whole.
func TestParseDeleted(t *testing.T) {
	for name, tc := range map[string]struct {
		out           string
		branch, short string
		ok            bool
	}{
		"the line":                        {"Deleted branch feat (was 1234567).\n", "feat", "1234567", true},
		"a path":                          {"Deleted branch feature/x (was abcdef0123).\n", "feature/x", "abcdef0123", true},
		"a name with a space-like word":   {"Deleted branch a (was 1234567).\n", "a", "1234567", true},
		"after a warning":                 {"warning: x\nDeleted branch feat (was 1234567).\n", "feat", "1234567", true},
		"no line":                         {"", "", "", false},
		"no abbreviation":                 {"Deleted branch feat (was ).\n", "", "", false},
		"an abbreviation that is not hex": {"Deleted branch feat (was zzzzzzz).\n", "", "", false},
		"a line cut short":                {"Deleted branch feat (was 1234567", "", "", false},
		"another sentence":                {"Deleted remote-tracking branch origin/x (was 1234567).\n", "", "", false},
	} {
		branch, short, ok := parseDeleted(tc.out)
		if branch != tc.branch || short != tc.short || ok != tc.ok {
			t.Errorf("%s: (%q, %q, %v), want (%q, %q, %v)", name, branch, short, ok, tc.branch, tc.short, tc.ok)
		}
	}
}

// A branch whose name starts with a dash, or is the name of a file of the work tree, is deleted by its own name: the
// name is literal for the command and a file called like it is no path to it.
func TestABranchNamedLikeAnOptionOrAFileIsDeletedByItsOwnName(t *testing.T) {
	r := deleteWorld(t)
	for _, name := range []string{"-x", "README"} {
		head := r.Head()
		rawGit(t, r, "update-ref", "refs/heads/"+name, head)
	}
	r.WriteFile("-x", "a file called like an option\n")
	m := openedWritable(t, r.Root)
	for _, name := range []string{"-x", "README"} {
		d := pressDeleteOn(t, m, name)
		if d.m.deleteConfirm == nil {
			t.Fatalf("%s: no confirmation (footer %q)", name, d.after)
		}
		d = d.confirm(t)
		var res GitOpResultMsg
		m, res = d.finish(t)
		if res.Outcome != OutcomeDone || branchExists(r, name) {
			t.Errorf("%s: outcome %v (%q), branch still there %v", name, res.Outcome, res.LogText(), branchExists(r, name))
		}
	}
	if got := read(t, r, "-x"); got != "a file called like an option\n" {
		t.Errorf("the file changed: %q", got)
	}
	if got := read(t, r, "README.md"); got == "" {
		t.Error("README.md is gone")
	}
}

// esc while the command runs says it cannot be interrupted and cancels nothing; the deletion completes.
func TestEscWhileTheDeletionRunsSaysItCannotBeInterrupted(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	m := openedWritable(t, r.Root)
	d := pressDeleteOn(t, m, "feat").confirm(t)
	if d.f == nil {
		t.Fatalf("nothing started (footer %q)", d.after)
	}
	m, _ = press(t, d.m, "esc")
	if got := footerNow(m); got != "Deleting a branch can't be interrupted once started" {
		t.Errorf("esc says %q", got)
	}
	if m.op.stopping {
		t.Error("esc asked the deletion to stop")
	}
	if runs := d.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunRunning {
		t.Errorf("the run was marked: %+v", runs)
	}
	m, res := d.f.finish(m)
	if res.Outcome != OutcomeDone || branchExists(r, "feat") {
		t.Errorf("outcome %v, branch still there %v", res.Outcome, branchExists(r, "feat"))
	}
	_ = m
}

// While a write runs, a second D is refused with the registry's sentence and starts nothing.
func TestASecondDWhileAWriteRunsIsRefused(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	mergedBranch(t, r, "other")
	m := openedWritable(t, r.Root)
	d := pressDeleteOn(t, m, "feat").confirm(t)
	if d.f == nil {
		t.Fatalf("nothing started (footer %q)", d.after)
	}
	second := pressDeleteOn(t, d.m, "other")
	if second.f != nil || second.m.deleteConfirm != nil || !strings.HasPrefix(second.after, gitgraph.ReasonOperationRunning.Text) {
		t.Errorf("a second deletion: footer %q, confirmation %v", second.after, second.m.deleteConfirm != nil)
	}
	d.finish(t)
	if !branchExists(r, "other") {
		t.Error("the second branch went")
	}
}

// The keys of the header do not depend on the state: D is lit on a deletable local branch and the set of keys is the same
// on every row and every level (Rule 130).
func TestTheKeyOfDoesNotChangeTheSetOfKeys(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	rawGit(t, r, "tag", "v1")
	m := openedWritable(t, r.Root)
	lit := onBranches(t, m, "feat")
	if !testutil.ShortcutEnabled(lit.GetShortcuts(), keymap.Delete) {
		t.Errorf("D is greyed on a merged local branch: %+v", lit.availability().Delete)
	}
	want := testutil.ShortcutKeys(lit.GetShortcuts())
	for _, name := range []string{"main", "origin/main", "v1"} {
		n := onBranches(t, m, name)
		if got := testutil.ShortcutKeys(n.GetShortcuts()); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: the keys are %v, want %v", name, got, want)
		}
		if testutil.ShortcutEnabled(n.GetShortcuts(), keymap.Delete) {
			t.Errorf("%s: D is lit", name)
		}
	}
	for _, s := range lit.GetShortcuts() {
		if s.Key == keymap.Delete && s.Description != "Delete branch" {
			t.Errorf("D is named %q", s.Description)
		}
	}
}

// The reads of D never run in Update (Rule 110): pressing the key returns a Cmd and has read nothing yet.
func TestPressingDReadsNothingInUpdate(t *testing.T) {
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	m := onBranches(t, openedWritable(t, r.Root), "feat")
	merges := countMerges(&m)
	deletes, _ := countDeletes(t)
	_, cmd := press(t, m, "D")
	if cmd == nil || merges.Load() != 0 || deletes.Load() != 0 {
		t.Errorf("Cmd %v, %d reads and %d starts of git in Update", cmd != nil, merges.Load(), deletes.Load())
	}
}

// A hook of the repository never runs for a deletion: the reference-transaction hook is the one a reference update
// meets, and the profile turns it off (the matrix of the executor holds it for the command; this holds it for the view).
func TestADeleteRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	r := deleteWorld(t)
	mergedBranch(t, r, "feat")
	mergedBranch(t, r, "control")
	tr := r.Arm(gitrepo.HookReferenceTransaction)
	m := openedWritable(t, r.Root)
	// the control: a raw deletion fires the hook
	rawGit(t, r, "branch", "-d", "control")
	tr.SentinelExists(t)
	tr.Reset()

	d := pressDeleteOn(t, m, "feat")
	if d.m.deleteConfirm == nil {
		t.Fatalf("no confirmation (footer %q)", d.after)
	}
	d = d.confirm(t)
	if _, res := d.finish(t); res.Outcome != OutcomeDone || branchExists(r, "feat") {
		t.Fatalf("outcome %v: the deletion did not happen, so a silent sentinel proves nothing", res.Outcome)
	}
	tr.NoSentinel(t)
}

// No vector of the harness runs during a deletion: the 27 sentinel traps, armed one after the other, stay silent, with
// the raw command of the vector as the control.
func TestNoVectorRunsDuringADeletion(t *testing.T) {
	skipNoSentinel(t)
	fired := 0
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			r := deleteWorld(t)
			mergedBranch(t, r, "feat")
			tr := r.Arm(v)
			tr.Fire() // the control: the raw command of the vector starts its sentinel
			tr.SentinelExists(t)
			tr.Reset()
			m := openedWritable(t, r.Root)
			d := pressDeleteOn(t, m, "feat")
			if d.m.deleteConfirm == nil {
				// a vector the view refuses on (the audit refuses a repository whose configuration names a program)
				// is a refusal before git: silent too
				tr.NoSentinel(t)
				return
			}
			d = d.confirm(t)
			if d.f != nil {
				d.finish(t)
			}
			tr.NoSentinel(t)
			fired++
		})
	}
	if fired == 0 {
		t.Error("no vector reached the deletion: the test proves nothing")
	}
}
