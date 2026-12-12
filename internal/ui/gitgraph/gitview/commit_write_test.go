package gitview

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933): the write. `enter` in the field commits what is staged, in one `commit` of the Commit profile, and
// says what happened in the registry's words. The contract is in commit_helpers_test.go.

// ── The commit ──────────────────────────────────────────────────────────────────────────────────────────────

func TestNCommitsTheStagedFilesOnlyAndLeavesTheRestAsItIs(t *testing.T) {
	r := committable(t)
	spies := countCommits(t)
	before := r.Head()
	f := typed(t, r, "add b")
	f.key("enter")

	// the key starts the write at once: nothing is asked on a branch that is not detached, the default one included (Q6)
	if !f.started() || f.m.InEditMode() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v), keyboard held %v", text, level, f.m.InEditMode())
	}
	if spies.count() != 0 {
		t.Error("Update started git: the command belongs to the Cmd (Rule 110)")
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Items[0].Target != r.Root {
		t.Errorf("runs = %+v, want one git-write on the repository", runs)
	}
	res := f.result()
	if res.Outcome != OutcomeDone || res.Op != keymap.ActCommit {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}

	if commitCount(r) < 2 || strings.TrimSpace(r.Git("rev-parse", "HEAD~1")) != before {
		t.Error("the commit is not one new commit on the old head")
	}
	if files := filesOfHead(r); len(files) != 1 || files[0] != "b.txt" {
		t.Errorf("the commit holds %v, want the staged b.txt alone", files)
	}
	if got := lastMessage(r); got != "add b" {
		t.Errorf("message %q", got)
	}
	// what was not staged is untouched, byte for byte
	if got := r.Git("show", "HEAD:a.txt"); got != "base a" { // Repo.Git trims the output
		t.Errorf("a.txt in the commit is %q: an unstaged change went in", got)
	}
	if got := fileContent(t, r, "a.txt"); got != "changed a\n" {
		t.Errorf("a.txt in the work tree is %q", got)
	}
	if got := porcelain(t, r); len(got) != 2 || got[0] != " M a.txt" || got[1] != "?? u.txt" {
		t.Errorf("the status after the commit is %q, want the unstaged change and the untracked file", got)
	}
	// who: the identity of the configuration, for the author and the committer
	if got := strings.TrimSpace(r.Git("log", "-1", "--format=%an <%ae>|%cn <%ce>")); got != adaLine+"|"+adaLine {
		t.Errorf("author and committer are %q", got)
	}

	specs := spies.all()
	if len(specs) != 1 {
		t.Fatalf("git was started %d times for the commit, want once", len(specs))
	}
	s := specs[0]
	if s.Profile != gitexec.Commit || s.Sub != "commit" || s.Message != "add b" || s.Repo != r.Root {
		t.Errorf("spec %+v", s)
	}
	if len(s.Revs) != 0 || len(s.Paths) != 0 || s.Stdin != nil {
		t.Errorf("the commit carries revisions %v, paths %v or an input: it commits what is staged and nothing else", s.Revs, s.Paths)
	}
	for _, o := range s.Opts {
		if o != "--quiet" && o != "-q" {
			t.Errorf("the commit carries the option %q: --quiet is the one the view may give", o)
		}
	}
	if s.Timeout != commitDeadline {
		t.Errorf("the deadline is %v, want %v", s.Timeout, commitDeadline)
	}

	// the sentence, the place and the draft (Q9)
	short := short7(r.Head())
	want := gitgraph.Committed(short, gitgraph.CommitPlace{Branch: "main"})
	if f.g.footer != want || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
	}
	if f.m.Level() != keymap.GitChanges || f.m.commitForm != nil || f.m.commitDraft != "" {
		t.Errorf("level %s, form open %v, draft %q", f.m.Level(), f.m.commitForm != nil, f.m.commitDraft)
	}
	if got := selectedFile(f.m); got != "all" {
		t.Errorf("the cursor is on %q, want the first row (All changes)", got)
	}
	for _, row := range changeFiles(f.m) {
		if row.Area == areaStaged {
			t.Errorf("%s is still listed as staged: the list was not read again", row.File.Path)
		}
	}
	// the Graph level has the new commit, read again with the rest
	graph := onLevel(t, f.m, keymap.GitGraph)
	if rows := graph.graph.Items(); len(rows) == 0 || rows[0].Commit.Subject != "add b" {
		t.Error("the Graph level does not list the new commit first")
	}
	// nothing is staged any more: the key says so
	if got := reasonOf(f.m, keymap.New); got != gitgraph.ReasonNothingStaged.Text {
		t.Errorf("N is greyed with %q after the commit, want %q", got, gitgraph.ReasonNothingStaged.Text)
	}
}

func TestTheSuccessSaysAShortHashOfTheNewCommitAndTheBranch(t *testing.T) {
	r := stagedOnly(t)
	r.Git("checkout", "-q", "-b", "feature/x")
	f, res := committed(t, r, "on a feature branch")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	head := r.Head()
	if got, want := f.g.footer, "Committed "+short7(head)+" on feature/x"; got != want {
		t.Errorf("footer %q, want %q", got, want)
	}
	if strings.Contains(f.g.footer, "on a feature branch") {
		t.Error("the subject is in the footer: the line says the hash and the branch")
	}
}

// Q5: the first commit of a branch is made, as a root commit.
func TestTheFirstCommitOfABranchWithNoCommit(t *testing.T) {
	r := withIdentity(gitrepo.Unborn(t)) // README.md is staged, on the orphan branch the harness calls `unborn`
	f, res := committed(t, r, "initial import")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if parents := strings.Fields(r.Git("rev-list", "--parents", "-n1", "HEAD")); len(parents) != 1 {
		t.Errorf("the commit has parents: %v", parents)
	}
	want := gitgraph.Committed(short7(r.Head()), gitgraph.CommitPlace{Branch: "unborn", Unborn: true})
	if f.g.footer != want || !strings.Contains(want, "first commit on unborn") {
		t.Errorf("footer %q, want %q", f.g.footer, want)
	}
	if got := lastMessage(r); got != "initial import" {
		t.Errorf("message %q", got)
	}
}

// ── A detached HEAD asks first (Q13) ────────────────────────────────────────────────────────────────────────

func detachedWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := stagedOnly(t)
	r.Git("checkout", "-q", "--detach")
	return r
}

// asksDetached types the message in a detached repository and presses enter: the question is open, nothing started.
func asksDetached(t *testing.T, r *gitrepo.Repo, message string) *flow {
	t.Helper()
	f := typed(t, r, message)
	f.key("enter")
	if f.started() {
		t.Fatal("the commit started before the question was answered")
	}
	return f
}

func TestADetachedHeadAsksAfterEnterAndCancelIsFocused(t *testing.T) {
	r := detachedWorld(t)
	spies := countCommits(t)
	f := asksDetached(t, r, "on a detached head")
	screen := f.screen()
	for _, want := range []string{gitgraph.DetachedCommitTitle, gitgraph.DetachedCommitQuestion, gitgraph.DetachedCommitHint} {
		if !strings.Contains(screen, want) {
			t.Errorf("the question does not say %q:\n%s", want, screen)
		}
	}
	if !f.m.InEditMode() || spies.count() != 0 {
		t.Errorf("keyboard held %v, %d start(s) of git", f.m.InEditMode(), spies.count())
	}
	// Cancel has the focus: enter answers it
	commits := commitCount(r)
	f.key("enter")
	if f.started() || spies.count() != 0 || commitCount(r) != commits {
		t.Error("enter on the default button committed")
	}
	if f.m.InEditMode() && f.m.commitForm == nil {
		t.Error("the question is still open after Cancel")
	}
	if got := keptMessage(f.m); got != "on a detached head" {
		t.Errorf("the message typed is lost after Cancel: %q", got)
	}
}

func TestNoLetterAnswersTheQuestionOfTheDetachedHead(t *testing.T) {
	r := detachedWorld(t)
	spies := countCommits(t)
	f := asksDetached(t, r, "msg")
	f.key("y", "Y", "c", "C", "n", "space")
	if f.started() || spies.count() != 0 {
		t.Error("a letter answered the question")
	}
	if !strings.Contains(f.screen(), gitgraph.DetachedCommitQuestion) {
		t.Error("a letter closed the question")
	}
}

func TestADetachedHeadCommitsAfterTheConfirmation(t *testing.T) {
	r := detachedWorld(t)
	old := r.Head()
	f := asksDetached(t, r, "kept on no branch")
	f.key("left", "enter") // Cancel to Commit
	if !f.started() {
		text, level := f.said()
		t.Fatalf("the confirmation did not start the commit (footer %q at %v)", text, level)
	}
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if strings.TrimSpace(r.Git("rev-parse", "HEAD~1")) != old {
		t.Error("the commit is not on the detached head")
	}
	if res := r.Try("symbolic-ref", "-q", "--short", "HEAD"); res.Err == nil {
		t.Errorf("HEAD is on %q: a branch was made or switched to", strings.TrimSpace(res.Stdout))
	}
	if want := gitgraph.Committed(short7(r.Head()), gitgraph.CommitPlace{Detached: true}); f.g.footer != want {
		t.Errorf("footer %q, want %q", f.g.footer, want)
	}
}

func TestEscClosesTheQuestionOfTheDetachedHeadAndCommitsNothing(t *testing.T) {
	r := detachedWorld(t)
	spies := countCommits(t)
	f := asksDetached(t, r, "not now")
	f.key("esc")
	if f.started() || spies.count() != 0 {
		t.Error("esc committed")
	}
	if strings.Contains(f.screen(), gitgraph.DetachedCommitQuestion) {
		t.Error("the question is still open")
	}
	if got := keptMessage(f.m); got != "not now" {
		t.Errorf("the message typed is lost: %q", got)
	}
}

// An answer that is not the open question's does nothing (the number of its opening, as for every confirmation).
func TestAnAnswerOfAnotherQuestionOfTheDetachedHeadDoesNothing(t *testing.T) {
	r := detachedWorld(t)
	spies := countCommits(t)
	f := asksDetached(t, r, "msg")
	f.feedAll(commitPickedMsg{gen: 0, label: commitLabel})
	if f.started() || spies.count() != 0 {
		t.Error("an answer with another number started the commit")
	}
	if !strings.Contains(f.screen(), gitgraph.DetachedCommitQuestion) {
		t.Error("the question was closed by an answer of another opening")
	}
	f.feedAll(commitCancelledMsg{gen: 0})
	if !strings.Contains(f.screen(), gitgraph.DetachedCommitQuestion) {
		t.Error("a cancellation of another opening closed the question")
	}
	// and a pick with no question open starts nothing
	g := formOpen(t, detachedWorld(t))
	g.feedAll(commitPickedMsg{gen: 1, label: commitLabel})
	if g.started() {
		t.Error("a pick with no question open started a commit")
	}
}

// ── What the check before the write holds ───────────────────────────────────────────────────────────────────

func TestACommitIsRefusedWhenTheRepositoryChangedAndNothingIsCommitted(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"a new file": func(t *testing.T, r *gitrepo.Repo) { r.WriteFile("appeared.txt", "after the view read the status\n") },
		"another file staged behind it": func(t *testing.T, r *gitrepo.Repo) {
			r.WriteFile("sneaked.txt", "staged by another process\n")
			literalAdd(t, r, "sneaked.txt")
		},
		"the staged file unstaged behind it": func(t *testing.T, r *gitrepo.Repo) { r.Git("restore", "--staged", "--", "b.txt") },
	} {
		t.Run(name, func(t *testing.T) {
			r := committable(t)
			spies := countCommits(t)
			f := typed(t, r, "msg")
			commits := commitCount(r)
			change(t, r)
			f.key("enter")
			if !f.started() {
				text, _ := f.said()
				t.Fatalf("the key did not start the write: %q", text)
			}
			res := f.result()
			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
				t.Fatalf("outcome %v, refusal %+v, want repository-changed", res.Outcome, res.Refusal)
			}
			if f.g.level != components.LevelWarning || spies.count() != 0 || commitCount(r) != commits {
				t.Errorf("footer %q at %v, %d start(s) of git, commits %d -> %d", f.g.footer, f.g.level, spies.count(), commits, commitCount(r))
			}
			if res.Snapshot.Reread != RereadEverything {
				t.Errorf("the view reads %b again, want everything", res.Snapshot.Reread)
			}
			if f.m.commitDraft != "msg" {
				t.Errorf("the message was lost: draft %q", f.m.commitDraft)
			}
		})
	}
}

func TestACommitIsRefusedWhileALockIsHeld(t *testing.T) {
	for _, lock := range []string{"index.lock", "refs/heads/main.lock"} {
		t.Run(lock, func(t *testing.T) {
			r := committable(t)
			spies := countCommits(t)
			f := typed(t, r, "msg")
			commits := commitCount(r)
			lockAt(t, r, lock)
			f.key("enter")
			res := f.result()
			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeLockHeld {
				t.Fatalf("outcome %v, refusal %+v, want the lock", res.Outcome, res.Refusal)
			}
			if f.g.level != components.LevelError || !strings.Contains(f.g.footer, lock) {
				t.Errorf("footer %q at %v", f.g.footer, f.g.level)
			}
			if spies.count() != 0 || commitCount(r) != commits {
				t.Errorf("git started %d time(s) or a commit was made", spies.count())
			}
		})
	}
}

// A lock another process takes after the check and before git: git's own refusal is read by the machinery of GG-10.
func TestALockMetByGitIsSaidWithTheRegistrysSentence(t *testing.T) {
	for name, text := range map[string]func(r *gitrepo.Repo) string{
		"the index": func(r *gitrepo.Repo) string { return lockText(r.GitDir, "index.lock") },
		"the branch": func(r *gitrepo.Repo) string {
			return "fatal: cannot lock ref 'HEAD': Unable to create '" + strings.ReplaceAll(r.GitDir, `\`, "/") +
				"/refs/heads/main.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\n" +
				"an editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\n" +
				"may have crashed in this repository earlier:\nremove the file manually to continue.\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := committable(t)
			stderr := text(r)
			stubCommit(t, gitexecResultOf(stderr), exitErrorOf(128, stderr))
			f := typed(t, r, "msg")
			f.key("enter")
			res := f.result()
			if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeLockHeld {
				t.Fatalf("outcome %v, refusal %+v, want a failure with the lock's sentence", res.Outcome, res.Refusal)
			}
			if strings.Contains(f.g.footer, "File exists") || strings.Contains(f.g.footer, "fatal") || strings.Contains(f.g.footer, r.GitDir) {
				t.Errorf("git's words or the git directory are in the footer: %q", f.g.footer)
			}
			if f.m.commitDraft != "msg" {
				t.Errorf("the message was lost: %q", f.m.commitDraft)
			}
		})
	}
}

// Q1: a hook added after the view read the repository is met by the check in the Cmd, before git.
func TestAHookAddedAfterTheViewReadTheRepositoryRefusesTheCommitBeforeGit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	spies := countCommits(t)
	f := typed(t, r, "msg")
	commits := commitCount(r)
	r.WriteHook("pre-commit", prog.ScriptText())

	f.key("enter")
	res := f.result()
	want := gitgraph.CommitHooksRefusal("pre-commit", 0)
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCommitHooks || res.Refusal.Text != want.Text {
		t.Fatalf("outcome %v, refusal %+v, want %q", res.Outcome, res.Refusal, want.Text)
	}
	if f.g.footer != want.Text || f.g.level != want.Level {
		t.Errorf("footer %q at %v", f.g.footer, f.g.level)
	}
	if spies.count() != 0 || commitCount(r) != commits {
		t.Error("git was started or a commit was made")
	}
	prog.NoSentinel(t)
	// the repository is read again, so the key is greyed with the same sentence
	if got := reasonOf(f.m, keymap.New); got != want.Text {
		t.Errorf("N is greyed with %q after the refusal, want %q", got, want.Text)
	}
}

// Q3 and Q2 once more in the Cmd: what the press read may be out of date when enter is pressed.
func TestAnIdentityOrASigningSettingThatChangedSinceThePressRefusesTheCommit(t *testing.T) {
	cases := map[string]struct {
		change func(r *gitrepo.Repo)
		want   gitgraph.Refusal
	}{
		"the identity was removed": {func(r *gitrepo.Repo) { r.UnsetConfig("user.name") }, gitgraph.ReasonIdentityUnset},
		"signing was switched on":  {func(r *gitrepo.Repo) { r.SetConfig("commit.gpgsign", "true") }, gitgraph.ReasonCommitSigning},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := stagedOnly(t)
			spies := countCommits(t)
			f := typed(t, r, "msg")
			commits := commitCount(r)
			tc.change(r)
			f.key("enter")
			res := f.result()
			if res.Outcome != OutcomeRefused || res.Refusal.Code != tc.want.Code {
				t.Fatalf("outcome %v, refusal %+v, want %s", res.Outcome, res.Refusal, tc.want.Code)
			}
			if f.g.footer != tc.want.Text || f.g.level != tc.want.Level {
				t.Errorf("footer %q at %v", f.g.footer, f.g.level)
			}
			if spies.count() != 0 || commitCount(r) != commits {
				t.Error("git was started or a commit was made")
			}
			// the next press does not open a form over what is known to be refused
			f.key(keymap.New)
			if f.m.commitForm != nil {
				t.Error("the form opened again over a refused identity or signing")
			}
		})
	}
}

// ── What git says when it refuses or fails ──────────────────────────────────────────────────────────────────

func TestAFailureGitWordsIsGenericAndKeepsItsWordsInTheLog(t *testing.T) {
	r := committable(t)
	logged := captureLog(t)
	const git = "fatal: something nobody measured\nhint: the canary"
	stubCommit(t, gitexecResultOf(git+"\n"), exitErrorOf(128, "hint: the canary"))
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	want := gitgraph.ReasonCommitNotMade
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeCommitNotMade {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	if f.g.footer != want.Text || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want %q at Error", f.g.footer, f.g.level, want.Text)
	}
	if strings.Contains(f.g.footer, "nobody measured") || strings.Contains(res.Detail, "nobody measured") {
		t.Error("git's words are in what is shown")
	}
	if !strings.Contains(logged(), "something nobody measured") && !strings.Contains(res.LogText(), "something nobody measured") {
		t.Error("git's words are in no log: the user cannot find what happened")
	}
	if res.Snapshot.Reread == 0 {
		t.Error("nothing is read again after a command that failed: it may have changed the repository")
	}
}

// ── esc while it runs ───────────────────────────────────────────────────────────────────────────────────────

func TestEscWhileTheCommitRunsSaysItCannotBeInterruptedAndCancelsNothing(t *testing.T) {
	r := committable(t)
	started, release := make(chan struct{}), make(chan struct{})
	var undisturbed atomic.Bool
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		close(started)
		<-release
		undisturbed.Store(ctx.Err() == nil)
		return old(ctx, s)
	}
	t.Cleanup(func() { commitRun = old })

	f := typed(t, r, "not interrupted")
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- f.run.work().(GitOpResultMsg) }()
	waitStarted(t, started)

	afterEsc, cmd := press(t, f.m, "esc")
	if got := afterEsc.footer.Text(); got != "A commit can't be interrupted once started" {
		t.Errorf("esc says %q", got)
	}
	if afterEsc.op.stopping {
		t.Error("the operation reads stopping")
	}
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			t.Error("the registry was asked to stop the run")
		}
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunRunning {
		t.Errorf("the run was marked: %+v", runs)
	}
	close(release)
	res := <-out
	f.m = f.g.settle(afterEsc, res)
	if res.Outcome != OutcomeDone || !undisturbed.Load() {
		t.Errorf("outcome %v, git saw a cancelled context: %v", res.Outcome, !undisturbed.Load())
	}
	if got := lastMessage(r); got != "not interrupted" {
		t.Errorf("message %q", got)
	}
	if want := "Committed " + short7(r.Head()) + " on main"; f.g.footer != want {
		t.Errorf("footer %q, want %q", f.g.footer, want)
	}
}

// A second N while the write runs is refused with the registry's sentence and opens nothing.
func TestAnotherNWhileTheCommitRunsIsRefused(t *testing.T) {
	r := committable(t)
	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	second := newFlow(t, f.m)
	second.g = f.g
	second.key(keymap.New)
	if text, _ := second.said(); text != gitgraph.ReasonOperationRunning.Text || second.m.commitForm != nil {
		t.Errorf("a second N: footer %q, form %v", text, second.m.commitForm != nil)
	}
	f.result()
}

// ── What the write reads ────────────────────────────────────────────────────────────────────────────────────

func TestWhatACommitReadsAndWhatItNeverScans(t *testing.T) {
	r := committable(t)
	var cfg, hooks int
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	baseCfg, baseHooks := m.reads.commitConfig, m.reads.commitHooks
	m.reads.commitConfig = func(ctx context.Context, repo string) (gitread.CommitConfig, error) {
		cfg++
		return baseCfg(ctx, repo)
	}
	m.reads.commitHooks = func(ctx context.Context, repo string) (gitread.CommitHooks, error) {
		hooks++
		return baseHooks(ctx, repo)
	}
	f := newFlow(t, m)
	f.key(keymap.New)
	if cfg != 1 || hooks != 0 {
		t.Fatalf("the press read the configuration %d time(s) and the hooks %d time(s), want 1 and 0", cfg, hooks)
	}
	f.typ("msg")
	f.key("enter")
	var events []gitreadEvent
	stop := observeReads(&events)
	res := f.run.work().(GitOpResultMsg)
	stop()
	f.m = f.g.settle(f.m, res)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if cfg != 2 || hooks != 1 {
		t.Errorf("the write read the configuration %d time(s) in all and the hooks %d, want 2 and 1: they are read again before git", cfg, hooks)
	}
	for _, e := range events {
		if e.Done && (e.Sub == "ls-files" || e.Sub == "check-attr") {
			t.Errorf("a commit scanned the paths of the repository (%s): it converts no file", e.Sub)
		}
	}
}

// ── The registry and the canary ─────────────────────────────────────────────────────────────────────────────

func TestTheCommitIsAGitWriteRunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	r := committable(t)
	f := typed(t, r, "msg")
	if len(f.g.reg.Snapshot()) != 0 {
		t.Fatal("a run was registered before enter")
	}
	f.key("enter")
	runs := f.g.reg.Snapshot()
	if len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v, want one running git-write", runs)
	}
	if held := jobs.HeldOn(runs, r.Root); len(held) != 1 {
		t.Errorf("the repository is held %d time(s) while the commit runs", len(held))
	}
	f.result()
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(jobs.HeldOn(f.g.reg.Snapshot(), r.Root)) != 0 || f.m.Running() {
		t.Error("the repository or the place is still held after the result")
	}
}

// S8: a message typed with SECRET=canary is in the commit and nowhere it must not be: no log, no footer, no file under HOME
// or the temporary directory once the commit ended, nothing in the argument list or the environment of the process.
func TestACommitMessageIsOnlyInTheCommit(t *testing.T) {
	r := committable(t)
	logs := canary.CaptureLog(t, "log")
	tmp := tmpDirOf(t)
	spies := countCommits(t)
	f := typed(t, r, "wip "+canary.Entry)
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	canary.AssertPresent(t, canary.Static("git log", lastMessage(r)))

	if left := leftInTmp(t, tmp); len(left) != 0 {
		t.Errorf("the message file is still there: %v", left)
	}
	var spec []string
	for _, s := range spies.all() {
		spec = append(spec, s.Repo, s.Sub, strings.Join(s.Opts, " "), strings.Join(s.Revs, " "), strings.Join(s.Paths, " "))
	}
	canary.AssertAbsent(t,
		logs,
		canary.Static("footer", f.g.footer),
		canary.Static("detail", res.Detail),
		canary.Static("refusal", res.Refusal.Text),
		canary.Static("output", res.Output),
		canary.Static("log text", res.LogText()),
		canary.Static("registry detail", res.Transition().Detail),
		canary.Static("screen", screen(f.m)),
		canary.Lines("what the executor was given besides the message", func() []string { return spec }),
		canary.Environ("environment"),
		canary.Files("temporary directory", tmp),
	)
}

func fileContent(t *testing.T, r *gitrepo.Repo, rel string) string {
	t.Helper()
	b, err := os.ReadFile(r.Path(rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
