package gitview

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-28, the button Create and switch: the checks of a switch (GG-26a, GG-26b, GG-26c, GG-27) come BEFORE the
// branch is made, so a switch that would be refused creates nothing; one that is refused after the creation (a
// race) leaves the branch and says so; and once the branch exists the switch is the switch of GG-26.

// askedToSwitch opens the form on the level the model is on, types the name and answers Create and switch.
func askedToSwitch(t *testing.T, m Model, name string) *flow {
	t.Helper()
	f := opensTheForm(t, m)
	f.typ(name)
	f.pickCreateAndSwitch()
	return f
}

func isAskingToSwitch(f *flow, name string) bool {
	return strings.Contains(modalText(f.screen()), "Create "+name+" and switch to it?")
}

func TestCreateAndSwitchOnACleanTreeStartsAtOnce(t *testing.T) {
	r := twoCommits(t)
	start := fullHash(r, "HEAD~1")
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")

	f := askedToSwitch(t, m, "feat")
	if isAskingToSwitch(f, "feat") || !f.started() {
		text, _ := f.said()
		t.Fatalf("a clean tree on a branch asked first or did not start (footer %q)", text)
	}
	res := f.result()
	if res.Outcome != OutcomeDone || res.Op != keymap.ActCreateBranch {
		t.Fatalf("outcome %v: %s", res.Outcome, res.LogText())
	}
	if f.g.footer != "Created feat and switched to it" || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v", f.g.footer, f.g.level)
	}
	if head(r) != "refs/heads/feat" || branchOf(r, "feat") != start {
		t.Errorf("HEAD = %q, feat on %s, want feat on %s", head(r), branchOf(r, "feat"), start)
	}
	if fileExists(r.Path("beta.txt")) {
		t.Error("the work tree is not the one of the commit the branch starts at")
	}
	if f.m.facts.Head.Branch != "feat" {
		t.Errorf("the view still shows %q as the branch", f.m.facts.Head.Branch)
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 {
		t.Errorf("runs = %+v", runs)
	}
}

// esc after git started says it cannot be interrupted, cancels nothing and the creation ends as a success.
func TestEscAfterCreateAndSwitchStartedSaysItCannotBeInterrupted(t *testing.T) {
	r := twoCommits(t)
	m := openedWritable(t, r.Root)
	started, release := make(chan struct{}), make(chan struct{})
	var undisturbed atomic.Bool
	old := switchRun
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		close(started)
		<-release
		undisturbed.Store(ctx.Err() == nil)
		return old(ctx, s)
	}
	t.Cleanup(func() { switchRun = old })

	f := askedToSwitch(t, branchesAt(t, m), "feat")
	if !f.started() {
		t.Fatal("nothing started")
	}
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- f.run.work().(GitOpResultMsg) }()
	waitStarted(t, started)
	afterEsc, cmd := press(t, f.m, "esc")
	if got := afterEsc.footer.Text(); got != "Switching can't be interrupted once started" {
		t.Errorf("esc says %q", got)
	}
	if afterEsc.op.stopping || !afterEsc.Uninterruptible() {
		t.Error("the operation reads stopping, or can be interrupted")
	}
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			t.Error("the registry was asked to stop the run")
		}
	}
	close(release)
	res := <-out
	f.g.settle(afterEsc, res)
	if res.Outcome != OutcomeDone || f.g.footer != "Created feat and switched to it" {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if !undisturbed.Load() || head(r) != "refs/heads/feat" {
		t.Errorf("git was given a cancelled context, or HEAD = %q", head(r))
	}
}

// ── A tree with changes: the questions of a switch ──────────────────────────────────────────────────────────

// Changes that the branches do not differ on go along: the confirmation says so, and its title is the creation's.
func TestCreateAndSwitchWithChangesAsksAndTheChangesGoAlong(t *testing.T) {
	r := twoCommits(t)
	r.WriteFile("scratch.txt", "mine\n")
	start := fullHash(r, "HEAD~1")
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")

	f := askedToSwitch(t, m, "feat")
	if f.started() || !isAskingToSwitch(f, "feat") {
		text, _ := f.said()
		t.Fatalf("no confirmation (started %v, footer %q):\n%s", f.started(), text, f.screen())
	}
	text := modalText(f.screen())
	for _, want := range []string{"Your local changes go with you: scratch.txt", "None of them differs between the two branches."} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, text)
		}
	}
	if branchExists(r, "feat") {
		t.Fatal("the branch was made before the question was answered")
	}
	// Cancel (the focus) makes nothing
	f.key("enter")
	if f.started() || branchExists(r, "feat") || isAskingToSwitch(f, "feat") {
		t.Fatal("Cancel made something, or left the question open")
	}

	// the pick: the branch is made, HEAD moves, the change stays
	f = askedToSwitch(t, graphRow(t, openedWritable(t, r.Root), "add alpha"), "feat")
	if !isAskingToSwitch(f, "feat") {
		t.Fatalf("no question:\n%s", f.screen())
	}
	f.key("left", "enter")
	res := f.result()
	if res.Outcome != OutcomeDone || f.g.footer != "Created feat and switched to it" {
		t.Fatalf("outcome %v, footer %q (%s)", res.Outcome, f.g.footer, res.LogText())
	}
	if head(r) != "refs/heads/feat" || branchOf(r, "feat") != start || read(t, r, "scratch.txt") != "mine\n" {
		t.Errorf("HEAD %q, feat on %s, scratch.txt %q", head(r), branchOf(r, "feat"), read(t, r, "scratch.txt"))
	}
}

// A changed file the two commits differ on is refused with the sentence of a switch, in the footer, before any
// command: the form stays open with its text and nothing was made.
func TestCreateAndSwitchRefusesAChangedFileTheCommitsDifferOn(t *testing.T) {
	r := twoCommits(t)
	r.WriteFile("beta.txt", "changed\n") // beta.txt is what HEAD adds to the commit the branch starts at
	before := snapshot(t, r)
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")

	f := askedToSwitch(t, m, "feat")
	want := gitgraph.SwitchOverwrite("feat", []string{"beta.txt"}, 1)
	if text, level := f.said(); text != want.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, want.Text)
	}
	if f.started() || f.m.branchForm == nil || isAskingToSwitch(f, "feat") {
		t.Errorf("started %v, form open %v: a refusal leaves the form open with the text", f.started(), f.m.branchForm != nil)
	}
	if !strings.Contains(f.screen(), "feat") {
		t.Errorf("the text is gone:\n%s", f.screen())
	}
	if branchExists(r, "feat") || snapshot(t, r) != before || len(f.g.reg.Snapshot()) != 0 {
		t.Error("something changed")
	}
	// Create alone is still there for the same form, and is not refused: it touches no file
	f.key("up") // the field
	f.key("down", "enter")
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("Create did nothing after the refusal of Create and switch (footer %q)", text)
	}
	if res := f.result(); res.Outcome != OutcomeDone || head(r) != "refs/heads/main" || read(t, r, "beta.txt") != "changed\n" {
		t.Errorf("outcome %v, HEAD %q", res.Outcome, head(r))
	}
}

// At HEAD nothing can differ, so no second question is asked: the form says the changes stay as they are, and the
// branch is made and switched to at once.
func TestCreateAndSwitchAtHeadAsksNothingMore(t *testing.T) {
	r := twoCommits(t)
	r.WriteFile("beta.txt", "changed\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := branchesAt(t, openedWritable(t, r.Root))

	f := opensTheForm(t, m)
	if !strings.Contains(f.screen(), "Your local changes stay as they are.") {
		t.Errorf("the form does not say the changes stay:\n%s", f.screen())
	}
	f.typ("feat")
	f.pickCreateAndSwitch()
	if isAskingToSwitch(f, "feat") || !f.started() {
		text, _ := f.said()
		t.Fatalf("asked, or did not start (footer %q)", text)
	}
	res := f.result()
	if res.Outcome != OutcomeDone || f.g.footer != "Created feat and switched to it" {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if head(r) != "refs/heads/feat" || read(t, r, "beta.txt") != "changed\n" || read(t, r, "scratch.txt") != "mine\n" {
		t.Error("a change of the work tree did not stay as it was")
	}
	// and a clean tree has nothing to say
	clean := opensTheForm(t, branchesAt(t, openedWritable(t, newRepo(t).Root)))
	if strings.Contains(clean.screen(), "Your local changes stay") {
		t.Errorf("a clean tree says its changes stay:\n%s", clean.screen())
	}
}

// ── A detached HEAD: GG-27 ─────────────────────────────────────────────────────────────────────────────────

// Starting at the commit HEAD is on leaves nothing behind: the new branch carries it, and nothing is asked.
func TestFromDetachedHeadNothingIsLeftBehind(t *testing.T) {
	r := orphanRepo(t, 2)
	f := askedToSwitch(t, branchesAt(t, openedWritable(t, r.Root)), "keep")
	if isAskingToSwitch(f, "keep") || !f.started() {
		text, _ := f.said()
		t.Fatalf("asked, or did not start (footer %q)", text)
	}
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v: %s", res.Outcome, res.LogText())
	}
	if isDetached(r) || head(r) != "refs/heads/keep" || branchOf(r, "keep") != r.Head() {
		t.Errorf("HEAD %q: the orphan commits are not on the new branch", head(r))
	}
}

// Starting at another commit would leave the commits of HEAD on no branch: the question of GG-27 is asked, with the
// title of the creation, and Cancel makes nothing.
func TestCreateAndSwitchFromADetachedHeadToAnotherCommitAsksWhichCommitsWouldBeLeftBehind(t *testing.T) {
	r := orphanRepo(t, 2)
	mainTip := subjectOf(r, "main")
	m := graphRow(t, openedWritable(t, r.Root), mainTip)
	before := detachedSnapshot(t, r)

	f := askedToSwitch(t, m, "feat")
	if f.started() || !isAskingToSwitch(f, "feat") {
		text, _ := f.said()
		t.Fatalf("no question (footer %q)", text)
	}
	text := modalText(f.screen())
	if !strings.Contains(text, "2 commits are on no branch and will be left behind: "+shortOf(r)+" orphan 2") {
		t.Errorf("the question does not say what would be left behind:\n%s", text)
	}
	f.key("enter") // Cancel
	if f.started() || branchExists(r, "feat") || detachedSnapshot(t, r) != before {
		t.Fatal("Cancel made something")
	}

	f = askedToSwitch(t, graphRow(t, openedWritable(t, r.Root), mainTip), "feat")
	if !isAskingToSwitch(f, "feat") {
		t.Fatalf("the question was not asked again:\n%s", f.screen())
	}
	f.key("left", "enter")
	res := f.result()
	if res.Outcome != OutcomeDone || head(r) != "refs/heads/feat" || branchOf(r, "feat") != fullHash(r, "main") {
		t.Fatalf("outcome %v, HEAD %q, feat on %s", res.Outcome, head(r), branchOf(r, "feat"))
	}
}

// The way out of GG-27's question is N: the question is closed with esc, the Branches level is still there, and N
// starts the branch at the commit HEAD is on, which keeps the commits the question named.
func TestTheHintOfTheQuestionOfAnOrphanLeadsToN(t *testing.T) {
	r := orphanRepo(t, 2)
	orphan := r.Head()
	s := pressEnterOn(t, openedWritable(t, r.Root), "main")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	text := modalText(s.modal)
	if want := gitgraph.KeepThemHint(shortOf(r)); !strings.Contains(text, want) || !strings.Contains(want, "press N") {
		t.Fatalf("the question does not carry the hint %q:\n%s", want, text)
	}
	m := pressed(t, s.m, "esc")
	if m.switchConfirm != nil || m.Level() != keymap.GitBranches {
		t.Fatalf("esc: question open %v, level %s", m.switchConfirm != nil, m.Level())
	}
	f := opensTheForm(t, m)
	if got := f.m.branchForm.startRef; got != orphan {
		t.Fatalf("N starts the branch at %s, want the detached commit %s", got, orphan)
	}
	f.typ("keep-them")
	f.pickCreate()
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if branchOf(r, "keep-them") != orphan || !isDetached(r) {
		t.Error("the branch is not on the orphan commit, or HEAD moved")
	}
	// the commits are on a branch now: the switch to main has nothing to warn about, and starts at once
	again := pressEnterOn(t, f.m, "main")
	if again.m.switchConfirm != nil || again.f == nil {
		t.Errorf("the switch still asks (footer %q)", again.after)
	}
}

// ── What greys the button, and what the Run checks before it creates ────────────────────────────────────────

func TestCreateAndSwitchIsGreyedLikeASwitchAndCreateIsNot(t *testing.T) {
	amSession := func(t *testing.T, r *gitrepo.Repo) {
		if err := os.MkdirAll(r.GitDir+"/rebase-apply", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.GitDir+"/rebase-apply/applying", nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		build func(t *testing.T) *gitrepo.Repo
		want  string
	}{
		"an unfinished operation": {func(t *testing.T) *gitrepo.Repo { r := twoCommits(t); amSession(t, r); return r },
			"An am session is in progress: finish or abort it in a terminal"},
		"unmerged entries": {func(t *testing.T) *gitrepo.Repo {
			r := newRepo(t)
			r.Git("switch", "-q", "--create", "other")
			r.CommitFile("README.md", "# other\n", "other")
			r.Git("switch", "-q", "main")
			r.CommitFile("README.md", "# main\n", "main")
			if r.Try("merge", "--no-commit", "--no-ff", "other").Err == nil {
				t.Fatal("no conflict")
			}
			if err := os.Remove(r.GitDir + "/MERGE_HEAD"); err != nil {
				t.Fatal(err)
			}
			return r
		}, "Resolve the conflicts before switching: README.md"},
		"a bare repository": {func(t *testing.T) *gitrepo.Repo { return gitrepo.Bare(t) }, gitgraph.ReasonBareRepository.Text},
		"a partial clone":   {func(t *testing.T) *gitrepo.Repo { return gitrepo.Partial(t) }, gitgraph.ReasonSwitchPartialClone.Text},
	} {
		t.Run(name, func(t *testing.T) {
			r := tc.build(t)
			f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
			f.typ("feat")
			f.key("down", "right") // Create and switch
			if testutil.ShortcutEnabled(f.m.GetShortcuts(), "enter") {
				t.Error("enter is lit on a button that is refused")
			}
			f.key("enter")
			if text, level := f.said(); text != tc.want || level != components.LevelWarning {
				t.Errorf("footer %q at %v, want %q at Warn", text, level, tc.want)
			}
			if f.started() || f.m.branchForm == nil || branchExists(r, "feat") || len(f.g.reg.Snapshot()) != 0 {
				t.Errorf("started %v, form %v: the refused button started something or lost the form", f.started(), f.m.branchForm != nil)
			}
			// the same form, the other button: creating alone reads no file, so it is not refused by any of these
			if name == "a partial clone" {
				return // a partial clone's own reads are not what this test is about
			}
			f.key("left", "enter")
			if !f.started() {
				text, _ := f.said()
				t.Fatalf("Create is refused where Create and switch is (footer %q)", text)
			}
			if res := f.result(); res.Outcome != OutcomeDone || !branchExists(r, "feat") {
				t.Errorf("outcome %v: %s", res.Outcome, res.LogText())
			}
		})
	}
}

// An operation that began after the form was opened refuses the switch in the Cmd, BEFORE the branch is made: a
// refused switch creates nothing. Creating alone is still allowed during the operation.
func TestARefusedSwitchCreatesNothing(t *testing.T) {
	t.Run("an operation that began meanwhile", func(t *testing.T) {
		r := twoCommits(t)
		m := branchesAt(t, openedWritable(t, r.Root))
		f := opensTheForm(t, m)
		f.typ("feat")
		if err := os.WriteFile(r.GitDir+"/MERGE_HEAD", []byte(r.Head()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.pickCreateAndSwitch()
		res := f.result()
		want := gitgraph.OperationInProgress(gitlock.OpMerge)
		if res.Outcome != OutcomeRefused || f.g.footer != want.Text || f.g.level != components.LevelWarning {
			t.Fatalf("outcome %v, footer %q at %v, want %q", res.Outcome, f.g.footer, f.g.level, want.Text)
		}
		if branchExists(r, "feat") || head(r) != "refs/heads/main" {
			t.Error("a branch was made for a switch that was refused")
		}
		// the same operation does not refuse a creation: it reads no file
		g := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
		g.typ("feat")
		g.pickCreate()
		if res := g.result(); res.Outcome != OutcomeDone || !branchExists(r, "feat") || head(r) != "refs/heads/main" {
			t.Errorf("outcome %v, HEAD %q", res.Outcome, head(r))
		}
	})
	t.Run("an ignored file the commit tracks", func(t *testing.T) {
		r := newRepo(t)
		r.CommitFile("build.out", "tracked once\n", "add build")
		r.Git("rm", "-q", "build.out")
		r.WriteFile(".gitignore", "build.out\n")
		commitAll(t, r, "drop build")
		r.WriteFile("build.out", "local build output\n") // ignored: the status does not see it
		before := snapshot(t, r)
		m := graphRow(t, openedWritable(t, r.Root), "add build")

		f := askedToSwitch(t, m, "feat")
		if !f.started() {
			text, _ := f.said()
			t.Fatalf("not started (footer %q)", text)
		}
		res := f.result()
		want := gitgraph.SwitchIgnored("feat", []string{"build.out"}, 1)
		if res.Outcome != OutcomeRefused || f.g.footer != want.Text {
			t.Fatalf("outcome %v, footer %q, want %q", res.Outcome, f.g.footer, want.Text)
		}
		if branchExists(r, "feat") || snapshot(t, r) != before || read(t, r, "build.out") != "local build output\n" {
			t.Error("a branch was made, or the ignored file was touched")
		}
		// the text typed is the draft of the next N
		f.key("N")
		if f.m.branchForm == nil || !strings.Contains(f.screen(), "feat") {
			t.Errorf("the draft did not come back:\n%s", f.screen())
		}
	})
}

// A switch refused after the branch exists leaves the branch, and says both: it was made, and why it was not
// switched to. Git's own refusal is read as the switch of GG-26 reads it.
func TestASwitchRefusedAfterTheCreationKeepsTheBranchAndSaysSo(t *testing.T) {
	r := twoCommits(t)
	stubSwitch(t, gitexec.Result{Stderr: "error: Your local changes to the following files would be overwritten by checkout:\n\ta.txt\n\tdir/b.txt\nAborting\n"},
		&gitexec.ExitError{Sub: "switch", Code: 1})
	m := branchesAt(t, openedWritable(t, r.Root))
	f := askedToSwitch(t, m, "feat")
	res := f.result()

	reason := gitgraph.SwitchOverwrite("feat", []string{"a.txt", "dir/b.txt"}, 2).Text
	want := gitgraph.CreatedNotSwitched("feat", reason)
	if f.g.footer != want.Text || f.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v, want %q at Warn", res.Outcome, f.g.footer, f.g.level, want.Text)
	}
	if !strings.HasPrefix(f.g.footer, "Created feat — not switched: ") {
		t.Errorf("footer %q", f.g.footer)
	}
	if !branchExists(r, "feat") || head(r) != "refs/heads/main" {
		t.Error("the branch is not there, or HEAD moved")
	}
	// the references were read again: the branch is listed
	if _, ok := f.m.localBranch("feat"); !ok {
		t.Error("the Branches level does not list the branch that was made")
	}
}

// A switch git began and did not finish is the failure of GG-26c (its outcome, its state, its log), and the footer says
// first that the branch was made: the user must not believe the creation failed. Git's words stay in the log.
func TestAFailedSwitchAfterTheCreationSaysTheBranchWasMade(t *testing.T) {
	r := twoCommits(t)
	stubSwitch(t, gitexec.Result{Stderr: "fatal: something new\n"}, &gitexec.ExitError{Sub: "switch", Code: 1, Detail: "fatal: something new"})
	f := askedToSwitch(t, branchesAt(t, openedWritable(t, r.Root)), "feat")
	res := f.result()
	want := gitgraph.CreatedNotSwitched("feat", "Switch did not complete: HEAD is on main — check logs")
	if res.Outcome != OutcomeFailed || f.g.footer != want.Text {
		t.Fatalf("outcome %v, footer %q, want %q", res.Outcome, f.g.footer, want.Text)
	}
	if strings.Contains(f.g.footer, "something new") {
		t.Error("git's words reached the footer")
	}
	if !strings.Contains(res.LogText(), "something new") {
		t.Errorf("git's words are not in the log: %s", res.LogText())
	}
	if !branchExists(r, "feat") {
		t.Error("the branch that was made is gone")
	}
}

// A lock that appears between the checks and git: the machinery's sentence for it, with the fact that the branch was
// made in front, because the branch IS there (the command ran before the switch).
func TestALockMetBySwitchAfterTheCreationSaysTheBranchWasMade(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	lock := r.Path(".git/index.lock")
	old := switchRun
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if err := os.WriteFile(lock, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return old(ctx, s)
	}
	t.Cleanup(func() { switchRun = old })

	f := askedToSwitch(t, m, "feat")
	res := f.result()
	want := gitgraph.CreatedNotSwitched("feat", gitgraph.LockHeld("index.lock").Text)
	if res.Outcome != OutcomeFailed || f.g.footer != want.Text || f.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v, want %q at Warn", res.Outcome, f.g.footer, f.g.level, want.Text)
	}
	// the fact comes first and the end is what a footer of 80 cells loses
	if !strings.HasPrefix(f.g.footer, "Created feat — not switched: Another git process") || ansi.StringWidth(f.g.footer) > 80 {
		t.Errorf("footer %q", f.g.footer)
	}
	if !strings.Contains(res.LogText(), "index.lock") {
		t.Errorf("the log lacks git's words: %s", res.LogText())
	}
	if !branchExists(r, "feat") || head(r) != "refs/heads/main" {
		t.Error("the branch is not there, or HEAD moved")
	}
	if f.m.left != nil {
		t.Error("a lock git met before it changed anything left a state to keep")
	}
	if _, ok := f.m.localBranch("feat"); !ok {
		t.Error("the Branches level does not list the branch that was made")
	}
}

// A switch cut short with exit 0 and an `error:` line (GG-26c) after the creation: the failure of that switch, with the
// fact that the branch was made first, whichever way the status reads.
func TestASwitchCutShortAfterTheCreationSaysTheBranchWasMade(t *testing.T) {
	r := twoCommits(t)
	afterGit(t, unmeasuredError)
	f := askedToSwitch(t, branchesAt(t, openedWritable(t, r.Root)), "feat")
	res := f.result()
	if res.Outcome != OutcomeFailed || !strings.HasPrefix(f.g.footer, "Created feat — not switched: Switch did not complete") {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if !branchExists(r, "feat") {
		t.Error("the branch that was made is gone")
	}
	if !strings.Contains(res.LogText(), "something nobody measured") {
		t.Errorf("git's words are not in the log: %s", res.LogText())
	}
}

// What the helper keeps of a failure that has a state: the state to recount (Model.left), the reread, the log with
// git's words; only the sentence changes. A cancellation is left alone.
func TestTheNameOfTheCreatedBranchIsPutInFrontOfAFailureThatKeepsItsState(t *testing.T) {
	left := &switchLeft{}
	cause := errors.New("switch: exit 1: git said: boom")
	failure := &refusalError{refusal: gitgraph.SwitchIncomplete("HEAD is on feat"), reread: RereadEverything, failed: true, cause: cause,
		state: gitgraph.SwitchIncomplete("HEAD is on feat"), left: left}
	switched := true
	got := afterTheBranchWasMade(t.Context(), "/repo", "feat", gitexec.Result{}, failure, &switched)
	var ref *refusalError
	if !errors.As(got, &ref) {
		t.Fatalf("%T", got)
	}
	if ref.left != left || !ref.failed || ref.reread != RereadEverything || !switched {
		t.Errorf("left %v, failed %v, reread %b, switched %v", ref.left == left, ref.failed, ref.reread, switched)
	}
	if want := gitgraph.CreatedNotSwitched("feat", failure.refusal.Text); ref.refusal != want {
		t.Errorf("refusal %+v, want %+v", ref.refusal, want)
	}
	if !strings.Contains(ref.LogText(), "boom") || !strings.Contains(ref.LogText(), failure.refusal.Text) {
		t.Errorf("the log lost the words: %s", ref.LogText())
	}
	if _, ok := ref.refusal.Checked(); !ok {
		t.Error("the sentence is not one the registry rebuilds")
	}
	for _, cancel := range []error{context.Canceled, &localStepError{err: context.Canceled}} {
		if got := afterTheBranchWasMade(t.Context(), "/repo", "feat", gitexec.Result{}, cancel, &switched); got != cancel {
			t.Errorf("a cancellation became %v", got)
		}
	}
}

// ── The state a switch cut short leaves is the switch's, whoever started it ─────────────────────────────────

func TestTheStateOfASwitchIsTakenFromAnyResultThatSwitched(t *testing.T) {
	state := &switchLeft{}
	for name, tc := range map[string]struct {
		msg  GitOpResultMsg
		kept bool
	}{
		"a switch (as before)":                         {GitOpResultMsg{Op: keymap.ActSwitchBranch, ran: true, Outcome: OutcomeFailed, left: state}, true},
		"a creation that went on to switch":            {GitOpResultMsg{Op: keymap.ActCreateBranch, switched: true, ran: true, Outcome: OutcomeFailed, left: state}, true},
		"a creation that did not switch":               {GitOpResultMsg{Op: keymap.ActCreateBranch, ran: true, Outcome: OutcomeDone, left: state}, false},
		"a creation that ran no command after refusal": {GitOpResultMsg{Op: keymap.ActCreateBranch, switched: true, Outcome: OutcomeFailed, left: state}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var m Model
			m.takeSwitchLeft(tc.msg)
			if (m.left == state) != tc.kept {
				t.Errorf("kept %v, want %v", m.left == state, tc.kept)
			}
		})
	}
}

// ── The gate of the files ───────────────────────────────────────────────────────────────────────────────────

// Creating a branch alone writes no file, so it is not gated: LFS in use with its driver declared and no git-lfs
// does not stop it, nothing about LFS or the submodules is read for it and none is said (the refusal and the notices
// described a switch that does not happen). "Create and switch" does switch, and is gated as a switch is: refused with
// the sentence of the gate, nothing made.
func TestCreateAloneIsNotGatedAndCreateAndSwitchIsGatedLikeASwitch(t *testing.T) {
	t.Run("Create and switch", func(t *testing.T) {
		r := lfsRepo(t)
		m := branchesAt(t, openedWritable(t, r.Root))
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, &scan.Report{})
		f := opensTheForm(t, m)
		f.typ("feat")
		f.pickCreateAndSwitch()
		if !f.started() {
			text, _ := f.said()
			t.Fatalf("nothing started, footer %q: the refusal is the Cmd's", text)
		}
		res := f.result()
		if res.Outcome != OutcomeRefused || f.g.footer != sentenceLFSMissing || f.g.level != components.LevelWarning {
			t.Fatalf("outcome %v, footer %q at %v", res.Outcome, f.g.footer, f.g.level)
		}
		if branchExists(r, "feat") {
			t.Error("a branch was made where the gate refused")
		}
	})
	t.Run("Create alone, with no git-lfs: made, nothing read about LFS, nothing said", func(t *testing.T) {
		r := lfsRepo(t)
		m := branchesAt(t, openedWritable(t, r.Root))
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, &scan.Report{})
		reads := 0
		m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { reads++; return gitread.LFSUse{}, nil }
		m.reads.recursion = func(context.Context, string) (bool, error) { reads++; return true, nil }
		f := opensTheForm(t, m)
		f.typ("feat")
		f.pickCreate()
		res := f.result()
		if res.Outcome != OutcomeDone || !branchExists(r, "feat") {
			t.Fatalf("outcome %v: %s", res.Outcome, res.LogText())
		}
		if reads != 0 {
			t.Errorf("%d reads of LFS or of the recursion for a write that converts no file", reads)
		}
		if len(res.Notices) != 0 || strings.Contains(f.g.footer, "LFS") || strings.Contains(f.g.footer, "Submodules") {
			t.Errorf("notices %v, footer %q: a switch that does not happen is described", res.Notices, f.g.footer)
		}
	})
	t.Run("Create and switch with git-lfs goes, and says it may download", func(t *testing.T) {
		r := lfsRepo(t)
		m := branchesAt(t, openedWritable(t, r.Root))
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, &scan.Report{GitLFSAvailable: true})
		f := opensTheForm(t, m)
		f.typ("feat")
		f.pickCreateAndSwitch()
		if res := f.result(); res.Outcome != OutcomeDone || !branchExists(r, "feat") {
			t.Errorf("outcome %v: %s", res.Outcome, res.LogText())
		}
	})
}

// What a check read of Git LFS before a write is out of date after a write that converted files: a creation that
// went on to switch is one, a creation alone is not (it writes no file), whatever Op says.
func TestWhatACheckReadOfLFSIsKeptAfterACreationAloneAndNotAfterAConvertingOne(t *testing.T) {
	for name, tc := range map[string]struct {
		msg  GitOpResultMsg
		kept bool
	}{
		"a creation alone":                  {GitOpResultMsg{Op: keymap.ActCreateBranch, Outcome: OutcomeDone}, true},
		"a creation that went on to switch": {GitOpResultMsg{Op: keymap.ActCreateBranch, Outcome: OutcomeDone, switched: true}, false},
		"a switch":                          {GitOpResultMsg{Op: keymap.ActSwitchBranch, Outcome: OutcomeDone}, false},
		"a refused creation and switch":     {GitOpResultMsg{Op: keymap.ActCreateBranch, Outcome: OutcomeRefused}, true},
	} {
		if got := teachesLFS(tc.msg); got != tc.kept {
			t.Errorf("%s: teachesLFS = %v, want %v", name, got, tc.kept)
		}
	}
}

// Write.Gate is the action the gate of the files reads when it is set, in place of Op; the result keeps Op.
func TestAWriteGateDecidesWhatTheFilesGateReads(t *testing.T) {
	setup := func(t *testing.T) (Model, *gitrepo.Repo) {
		r := lfsRepo(t)
		r.Git("add", "plain.txt")
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		return withTools(t, m, &scan.Report{}), r
	}
	t.Run("a gate that converts files refuses an action that does not", func(t *testing.T) {
		m, _ := setup(t)
		w := plainUnstageWrite("plain.txt")
		w.Gate = keymap.ActSwitchBranch
		_, res := newRig(t).run(m, w)
		if res.Outcome != OutcomeRefused || res.Refusal.Text != sentenceLFSMissing || res.Op != keymap.ActUnstage {
			t.Errorf("outcome %v, refusal %q, op %q", res.Outcome, res.Refusal.Text, res.Op)
		}
	})
	t.Run("no gate: the action decides, as before", func(t *testing.T) {
		m, _ := setup(t)
		w := plainStageWrite("plain.txt")
		_, res := newRig(t).run(m, w)
		if res.Outcome != OutcomeRefused || res.Refusal.Text != sentenceLFSMissing {
			t.Errorf("outcome %v, refusal %q", res.Outcome, res.Refusal.Text)
		}
	})
}

// ── The two halves of a switch: what is checked, and the command ────────────────────────────────────────────

func prepared(t *testing.T) (*gitrepo.Repo, switchTarget) {
	t.Helper()
	isolate(t)
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "feat.txt", "feat\n")
	basis := Basis{Head: r.Head(), Branch: "main"}
	return r, switchTarget{branch: "feat", tip: branchOf(r, "feat"), head: basis}
}

var knownTool = gitgraph.LFSTool{Known: true, Installed: true}

func TestPrepareSwitchChecksWhatTheRunOfASwitchChecksAndStartsNothing(t *testing.T) {
	t.Run("a switch that may go", func(t *testing.T) {
		r, target := prepared(t)
		runs := countSwitches(t)
		checks, err := prepareSwitch(t.Context(), gitReads, r.Root, target, knownTool)
		if err != nil || checks.refusal != nil {
			t.Fatalf("err %v, refusal %+v", err, checks.refusal)
		}
		if !strings.Contains(strings.Join(checks.set.Paths, ","), "feat.txt") {
			t.Errorf("the paths the commits differ on: %v", checks.set.Paths)
		}
		if runs.Load() != 0 || head(r) != "refs/heads/main" {
			t.Errorf("%d switches, HEAD %q: the preparation changes nothing", runs.Load(), head(r))
		}
	})
	t.Run("the branch does not have to exist: the target is the commit it will be made at", func(t *testing.T) {
		r, target := prepared(t)
		target.branch = "not-made-yet"
		if _, err := prepareSwitch(t.Context(), gitReads, r.Root, target, knownTool); err != nil {
			t.Errorf("err %v: the preparation looked for the branch", err)
		}
	})
	t.Run("an unfinished operation refuses", func(t *testing.T) {
		r, target := prepared(t)
		reads := gitReads
		reads.operation = func(context.Context, string) (gitlock.Operation, error) { return gitlock.OpMerge, nil }
		_, err := prepareSwitch(t.Context(), reads, r.Root, target, knownTool)
		var ref *refusalError
		if !errors.As(err, &ref) || ref.refusal.Code != gitgraph.CodeOperationInProgress || ref.reread != RereadEverything {
			t.Errorf("err %v", err)
		}
	})
	t.Run("a list cut at its cap is not an acceptance", func(t *testing.T) {
		r, target := prepared(t)
		reads := gitReads
		reads.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
			return gitread.ChangedSet{Paths: []string{"a"}, Truncated: true}, nil
		}
		_, err := prepareSwitch(t.Context(), reads, r.Root, target, knownTool)
		var ref *refusalError
		if !errors.As(err, &ref) || ref.refusal.Code != gitgraph.CodeSwitchUnchecked {
			t.Errorf("err %v", err)
		}
	})
	t.Run("a read that fails is a check that failed", func(t *testing.T) {
		r, target := prepared(t)
		reads := gitReads
		reads.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
			return gitread.ChangedSet{}, errors.New("boom")
		}
		_, err := prepareSwitch(t.Context(), reads, r.Root, target, knownTool)
		var ref *refusalError
		if !errors.As(err, &ref) || ref.refusal.Code != gitgraph.CodeCheckFailed {
			t.Errorf("err %v", err)
		}
	})
	t.Run("a context that ended is a cancellation, not a refusal", func(t *testing.T) {
		r, target := prepared(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := prepareSwitch(ctx, gitReads, r.Root, target, knownTool)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err %v", err)
		}
	})
}

// From a detached HEAD, what the user was told is read again by the preparation, as the Run of a switch reads it.
func TestPrepareSwitchReadsWhatWasLeftBehindAgain(t *testing.T) {
	r, target := prepared(t)
	target.head.Detached = true
	target.behind = leftBehind{state: behindSome, count: 2}
	reads := gitReads
	reads.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
		return gitread.Unreachable{Count: 3}, nil
	}
	_, err := prepareSwitch(t.Context(), reads, r.Root, target, knownTool)
	var ref *refusalError
	if !errors.As(err, &ref) || ref.refusal.Code != gitgraph.ReasonRepositoryChanged.Code {
		t.Fatalf("err %v: three commits where the question said two", err)
	}
	reads.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
		return gitread.Unreachable{Count: 2}, nil
	}
	if _, err := prepareSwitch(t.Context(), reads, r.Root, target, knownTool); err != nil {
		t.Errorf("err %v: what was told is still true", err)
	}
}

func TestExecSwitchStartsTheOneCommandOfASwitchAndReadsItsEnd(t *testing.T) {
	r, target := prepared(t)
	var got gitexec.Spec
	var uncancelled bool
	old := switchRun
	t.Cleanup(func() { switchRun = old })
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		got, uncancelled = s, ctx.Done() == nil
		return gitexec.Result{}, nil
	}
	if _, err := execSwitch(t.Context(), r.Root, gitReads, target, gitread.ChangedSet{}); err != nil {
		t.Fatalf("err %v", err)
	}
	if got.Repo != r.Root || got.Profile != gitexec.WriteLocal || got.Sub != "switch" || len(got.Revs) != 1 || got.Revs[0] != "feat" ||
		strings.Join(got.Opts, " ") != strings.Join(switchOpts, " ") || got.Timeout != switchTimeout {
		t.Errorf("spec = %+v", got)
	}
	if !uncancelled {
		t.Error("the switch can be cancelled once started: a checkout killed half way leaves files of the other branch")
	}
	// what git said is read as GG-26 reads it
	switchRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) {
		return gitexec.Result{Stderr: "error: Your local changes to the following files would be overwritten by checkout:\n\ta.txt\nAborting\n"}, &gitexec.ExitError{Sub: "switch", Code: 1}
	}
	_, err := execSwitch(t.Context(), r.Root, gitReads, target, gitread.ChangedSet{})
	var ref *refusalError
	if !errors.As(err, &ref) || ref.refusal.Code != gitgraph.CodeSwitchOverwrite {
		t.Errorf("err %v", err)
	}
}
