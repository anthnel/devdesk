package gitview

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33a (DEVDESK-935, D243), step 7: the commit of the view RUNS the hooks of the repository, names them in the field
// before the commit, compares what it named with what is there right before git, and says what the hooks did. These tests
// drive the key the way commit_helpers_test.go does, on real repositories of the harness and the real git, with real hook
// scripts (a hook of a test writes ONLY inside the temporary repository, or to its standard error, or to the marker of a
// sentinel the harness keeps in its own temporary directory). The pure decisions (the sentences, the verdict) are the tests of
// internal/ui/gitgraph/commit_hooks_test.go; the measured facts are docs/measurements/2026-12-12-commit-hooks.md, which wins
// over the plan where they differ. The user's answers (Q1 a, Q2 b, Q5 a, Q6 a, Q7 a, Q9 a) are what is held.
//
// The contract the code is written against (package gitview; nothing here needs a new symbol, everything is read from the
// screen, the footer, the result of the write and the repository):
//
//   - the press of N reads the identity AND the hooks (reader.commitHooks, once) in its numbered Cmd; an Unknown probe refuses
//     with commit-hooks-unknown (Q2 b) and opens nothing; otherwise the field opens with the lines of gitgraph.HooksLine
//     between the identity and the message (Q5 a), and the fingerprint of the hooks (CommitHooks.Print) is FROZEN with the
//     field (and with the target of the question of a detached HEAD);
//   - in the Cmd, right before git, the hooks are read again: a different Print is the refusal `repository-changed` (Warn,
//     RereadEverything), git is not started, no hook runs and the draft is kept; an Unknown is commit-hooks-unknown;
//   - a commit whose field named a hook (Announced) reads the index digest and the status before git, and after it, and
//     `gitgraph.JudgeCommitRun` says what happened. A commit that is "made" is HEAD advanced on the old HEAD, nothing else.
//     The main sentence is the footer message (Error when nothing was committed, Warn when the commit was made and a hook
//     failed), the Info notices come in front of the success sentence (withNotices), the Warn effects (the hook changed the
//     staged files; the hook modified N files) are NOT said by the timed message: they are a line of the footer of their own,
//     derived at every render with no timer, kept through the reread the result triggers, until the next write or the next
//     press of N (kept.go is the model, the mechanism is the coder's);
//   - what the hooks printed is GitOpResultMsg.Output (SafeOutput), for the panel of step 8, and nowhere else: not the
//     journal, not the footer, not a file.
//
// A commit with no hook announced does no read more than before GG-33a.

// ── Helpers ─────────────────────────────────────────────────────────────────────────────────────────────────

// shHook is a hook script: a shebang and a body.
func shHook(body string) string { return "#!/bin/sh\n" + body + "\n" }

// footerBlock is the footer as the terminal shows it, without colour, one string.
func footerBlock(m Model) string { return strings.Join(footerLines(m), "\n") }

const textIndexChanged = "The hook changed the staged files — check them before committing again"

// withHook builds the repository of a test and writes the hook after it, so the harness's own commits never ran it.
func withHook(t *testing.T, build func(*testing.T) *gitrepo.Repo, name, script string) *gitrepo.Repo {
	t.Helper()
	r := build(t)
	r.WriteHook(name, script)
	return r
}

// failedWith is the check of a commit that did not happen: a failure with the registry's sentence at Error, nothing
// committed, the draft kept, git started once.
func failedWith(t *testing.T, f *flow, res GitOpResultMsg, r *gitrepo.Repo, commits int, code gitgraph.Code, want string) {
	t.Helper()
	if res.Outcome != OutcomeFailed || res.Refusal.Code != code || res.Refusal.Text != want {
		t.Fatalf("outcome %v, refusal %q (%s), want a failure with %q (%s)", res.Outcome, res.Refusal.Text, res.Refusal.Code, want, code)
	}
	if f.g.footer != want || f.g.level != components.LevelError {
		t.Errorf("footer %q at %v, want %q at Error", f.g.footer, f.g.level, want)
	}
	if got := commitCount(r); got != commits {
		t.Errorf("%d commit(s) before, %d after: nothing was to be committed", commits, got)
	}
	if f.m.commitDraft != "msg" {
		t.Errorf("the message was lost: draft %q", f.m.commitDraft)
	}
	if res.Snapshot.Reread == 0 {
		t.Error("nothing is read again after a command that ran hooks: they may have changed anything")
	}
}

// lowerCommitDeadline makes the commit started by the view carry a short time limit, through the seam the view starts git by.
func lowerCommitDeadline(t *testing.T, d time.Duration) *commitSpies {
	t.Helper()
	spies := &commitSpies{}
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		s.Timeout = d
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		return old(ctx, s)
	}
	t.Cleanup(func() { commitRun = old })
	return spies
}

// processGone says the process is gone or only a zombie nobody reaped (Linux).
func processGone(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	s := string(b)
	i := strings.LastIndex(s, ")")
	return i >= 0 && len(s) > i+2 && s[i+2] == 'Z'
}

// assertProcessEnds waits (at most 5 s) for the pid a hook wrote to be gone.
func assertProcessEnds(t *testing.T, r *gitrepo.Repo, file string) {
	t.Helper()
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc: the grandchild of the hook cannot be looked at")
	}
	b, err := os.ReadFile(r.Path(file))
	if err != nil {
		t.Fatalf("the hook did not write its child's pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("pid %q: %v", b, err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if processGone(pid) {
			return
		}
	}
	t.Errorf("the child of the hook (pid %d) is still alive: stopping the commit left a process behind", pid)
}

// ── What the field says before the commit (Q5 a, Q6 a) ──────────────────────────────────────────────────────

func TestTheFieldNamesTheHooksThatWillRun(t *testing.T) {
	r := stagedOnly(t)
	r.WriteHook("commit-msg", shHook("exit 0"))
	r.WriteHook("pre-commit", shHook("exit 0"))
	f := formOpen(t, r)
	screen := f.screen()
	const want = "This repository's hooks will run: pre-commit, commit-msg"
	if !strings.Contains(screen, want) {
		t.Fatalf("the field does not say %q:\n%s", want, screen)
	}
	// between who the commit is by and the message, and never a second line for the same hooks
	author, hooks, message := strings.Index(screen, "Author"), strings.Index(screen, want), strings.Index(screen, "Message")
	if author < 0 || author >= hooks || hooks >= message {
		t.Errorf("the line of the hooks is not between the identity and the message (%d, %d, %d)", author, hooks, message)
	}
	if strings.Count(screen, "hooks will run") != 1 {
		t.Error("the hooks are said more than once")
	}
	// the field stays the confirmation: enter commits, no question and no button more
	f.typ("msg")
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter did not commit (footer %q at %v)", text, level)
	}
}

func TestTheFieldSaysNothingOfHooksARepositoryDoesNotHave(t *testing.T) {
	f := formOpen(t, stagedOnly(t))
	if s := f.screen(); strings.Contains(s, "will run") || strings.Contains(s, "hook") {
		t.Errorf("the field talks of hooks in a repository that has none:\n%s", s)
	}
}

// A full list is cut by the registry's own rule (72 cells, `and N more`), whatever the number of hooks.
func TestTheFieldCutsALongListOfHooksAsTheRegistryDoes(t *testing.T) {
	r := stagedOnly(t)
	for _, h := range []string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"} {
		r.WriteHook(h, shHook("exit 0"))
	}
	hooks, err := gitread.ReadCommitHooks(context.Background(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	lines := gitgraph.HooksLine(hooks)
	if len(lines) != 1 || !strings.Contains(lines[0], " more") {
		t.Fatalf("HooksLine = %q: the case does not cut", lines)
	}
	f := formOpen(t, r)
	if !strings.Contains(f.screen(), lines[0]) {
		t.Errorf("the field does not say %q:\n%s", lines[0], f.screen())
	}
}

func TestTheFieldSaysAHookThatIsNotExecutableIsSkipped(t *testing.T) {
	r := stagedOnly(t)
	path := r.WriteHook("pre-commit", shHook("exit 0"))
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	f := formOpen(t, r)
	screen := f.screen()
	if !strings.Contains(screen, "pre-commit is not executable: git will skip it") {
		t.Errorf("the field does not say the hook is skipped:\n%s", screen)
	}
	if strings.Contains(screen, "hooks will run") {
		t.Error("a hook git skips is named among the hooks that will run")
	}
}

// ── A hook no longer greys N, and N still refuses what it cannot rule out (Q2 b) ────────────────────────────

func TestAHookDoesNotGreyNAndTheFieldOpens(t *testing.T) {
	cases := map[string]map[string]string{
		"a pre-commit hook":           {"pre-commit": shHook("exit 0")},
		"a commit-msg hook":           {"commit-msg": shHook("exit 0")},
		"two hooks":                   {"commit-msg": shHook("exit 0"), "pre-commit": shHook("exit 0")},
		"the post-commit of Git LFS":  {"post-commit": shHook("exit 0")},
		"a reference-transaction one": {"reference-transaction": shHook("exit 0")},
	}
	for name, hooks := range cases {
		t.Run(name, func(t *testing.T) {
			r := stagedOnly(t)
			for h, body := range hooks {
				r.WriteHook(h, body)
			}
			m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
			if got := reasonOf(m, keymap.New); got != "" {
				t.Fatalf("N is greyed with %q: a hook is announced, no longer refused", got)
			}
			f := newFlow(t, m)
			f.key(keymap.New)
			if f.m.commitForm == nil {
				text, level := f.said()
				t.Errorf("N did not open the field (footer %q at %v)", text, level)
			}
		})
	}
}

// What the opening read may be out of date: the press reads the hooks again, and an Unknown answer refuses, with the
// registry's sentence, and opens nothing.
func TestNRefusesWhenThePressCannotRuleTheHooksOut(t *testing.T) {
	r := stagedOnly(t)
	spies := countCommits(t)
	f := onChanges(t, r)
	base := f.m.reads.commitHooks
	var reads int
	f.m.reads.commitHooks = func(ctx context.Context, repo string) (gitread.CommitHooks, error) {
		reads++
		h, err := base(ctx, repo)
		h.Unknown = true
		return h, err
	}
	f.key(keymap.New)
	want := gitgraph.ReasonCommitHooksUnknown
	if text, level := f.said(); text != want.Text || level != want.Level {
		t.Errorf("footer %q at %v, want %q at %v", text, level, want.Text, want.Level)
	}
	if f.m.commitForm != nil || spies.count() != 0 {
		t.Errorf("the field opened (%v) or git started (%d)", f.m.commitForm != nil, spies.count())
	}
	if reads != 1 {
		t.Errorf("the press read the hooks %d time(s), want once", reads)
	}
}

// ── A hook that changed since the field named it is never run (the fingerprint, Q2 of the plan §2.1) ─────────

// hookRefusedBeforeGit is what a hook changed after the field opened ends in: the write started, its Cmd refused before git with
// repository-changed, no hook ran, the draft is kept and the view reads everything again.
func hookRefusedBeforeGit(t *testing.T, f *flow, r *gitrepo.Repo, spies *commitSpies, prog *gitrepo.Sentinel, commits int) {
	t.Helper()
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	res := f.result()
	want := gitgraph.ReasonRepositoryChanged
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
		t.Fatalf("outcome %v, refusal %+v, want repository-changed", res.Outcome, res.Refusal)
	}
	if f.g.footer != want.Text || f.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, want.Text)
	}
	if spies.count() != 0 || commitCount(r) != commits {
		t.Errorf("git started %d time(s) or a commit was made", spies.count())
	}
	prog.NoSentinel(t)
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the view reads %b again, want everything", res.Snapshot.Reread)
	}
	if f.m.commitDraft != "msg" {
		t.Errorf("the message was lost: draft %q", f.m.commitDraft)
	}
}

func TestAHookAddedAfterTheFieldOpenedRefusesTheCommitBeforeGit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	spies := countCommits(t)
	f := typed(t, r, "msg")
	commits := commitCount(r)
	r.WriteHook("pre-commit", prog.ScriptText())
	hookRefusedBeforeGit(t, f, r, spies, prog, commits)
}

func TestAHookEditedAfterTheFieldOpenedRefusesTheCommitBeforeGit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	path := r.WriteHook("pre-commit", prog.ScriptText())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	spies := countCommits(t)
	f := typed(t, r, "msg")
	commits := commitCount(r)
	time.Sleep(30 * time.Millisecond)
	// the same size (`exit 0` to `exit 1`), then the date of modification put back: only the date of the change of the inode
	// shows it
	edited := strings.Replace(prog.ScriptText(), "exit 0", "exit 1", 1)
	if len(edited) != len(prog.ScriptText()) {
		t.Fatal("the edit changes the size")
	}
	if err := os.WriteFile(path, []byte(edited), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	hookRefusedBeforeGit(t, f, r, spies, prog, commits)
}

// The same size and the same modification date as before, a rename over it: the inode is another, the commit is refused.
func TestAHookReplacedByARenameAfterTheFieldOpenedRefusesTheCommitBeforeGit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	path := r.WriteHook("pre-commit", shHook("exit 0"))
	spies := countCommits(t)
	f := typed(t, r, "msg")
	commits := commitCount(r)
	other := path + ".new"
	if err := os.WriteFile(other, []byte(prog.ScriptText()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	hookRefusedBeforeGit(t, f, r, spies, prog, commits)
}

func TestAHookMadeExecutableAfterTheFieldOpenedRefusesTheCommitBeforeGit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	path := r.WriteHook("pre-commit", prog.ScriptText())
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	spies := countCommits(t)
	f := typed(t, r, "msg")
	if !strings.Contains(f.screen(), "pre-commit is not executable") {
		t.Fatal("the field does not say the hook is skipped: the case proves nothing")
	}
	commits := commitCount(r)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	hookRefusedBeforeGit(t, f, r, spies, prog, commits)
}

// What the field named is also what the question of a detached HEAD holds: the hooks frozen with the field are compared in the
// Cmd that follows the pick.
func TestTheHooksOfTheFieldAreComparedAfterTheQuestionOfADetachedHeadToo(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := detachedWorld(t)
	spies := countCommits(t)
	f := asksDetached(t, r, "msg")
	commits := commitCount(r)
	r.WriteHook("pre-commit", prog.ScriptText())
	f.key("left", "enter") // Cancel to Commit
	if !f.started() {
		text, level := f.said()
		t.Fatalf("the pick started no write (footer %q at %v)", text, level)
	}
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
		t.Fatalf("outcome %v, refusal %+v, want repository-changed", res.Outcome, res.Refusal)
	}
	if spies.count() != 0 || commitCount(r) != commits {
		t.Error("git started or a commit was made")
	}
	prog.NoSentinel(t)
}

// ── The hooks run: every one of the six, as the control shows (the raw command starts each) ─────────────────

func TestACommitRunsTheHooksOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	for _, hook := range []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "reference-transaction", "post-index-change"} {
		t.Run(hook, func(t *testing.T) {
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw := stagedOnly(t)
			raw.WriteHook(hook, control.ScriptText())
			if res := rawCommit(raw); res.Err != nil {
				t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
			}
			control.SentinelExists(t)

			r := stagedOnly(t)
			r.WriteHook(hook, prog.ScriptText())
			commits := commitCount(r)
			outcome, footer := commitThroughTheView(t, r)
			if outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			prog.SentinelExists(t)
			if got := commitCount(r); got != commits+1 {
				t.Errorf("commits %d -> %d", commits, got)
			}
		})
	}
}

// ── What a hook that fails says ─────────────────────────────────────────────────────────────────────────────

func TestAPreCommitThatFailsCommitsNothingAndSaysItsExitCode(t *testing.T) {
	r := withHook(t, committable, "pre-commit", shHook(`echo "lint says no" >&2; exit 3`))
	spies := countCommits(t)
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed")
	if !strings.Contains(res.Output, "lint says no") {
		t.Errorf("the output of the hook is not kept for the panel: %q", res.Output)
	}
	if strings.Contains(f.g.footer, "lint says no") || strings.Contains(res.Detail, "lint says no") {
		t.Error("the words of the hook are in what the footer shows")
	}
	if spies.count() != 1 {
		t.Errorf("git started %d time(s), want once", spies.count())
	}
	// what was staged still is
	if got := r.Git("diff", "--cached", "--name-only"); got != "b.txt" {
		t.Errorf("the staged files are %q, want b.txt as before", got)
	}
}

// git does not restore the index after a hook that staged a file and failed (measured): DevDesk does not either, and says it.
func TestAHookThatStagesAFileAndFailsIsSaid(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(`echo c > c; git add c; exit 3`))
	spies := countCommits(t)
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed")
	if spies.count() != 1 {
		t.Errorf("git started %d time(s): DevDesk started something to put the index back", spies.count())
	}
	// not restored: the file the hook staged is still staged
	if got := strings.Fields(r.Git("diff", "--cached", "--name-only")); !slices.Equal(got, []string{"b.txt", "c"}) {
		t.Errorf("the staged files are %v, want b.txt and c (git does not restore the index, nor does the view)", got)
	}
	// the status is read again and shows it
	staged := map[string]bool{}
	for _, row := range changeFiles(f.m) {
		if row.Area == areaStaged {
			staged[row.File.Path] = true
		}
	}
	if !staged["b.txt"] || !staged["c"] {
		t.Errorf("the Changes level lists %v as staged, want b.txt and c: the status was not read again", staged)
	}
	block := footerBlock(f.m)
	if !strings.Contains(block, textIndexChanged) {
		t.Errorf("the footer does not say the staged files changed:\n%s", block)
	}
	if strings.Contains(block, "modified") {
		t.Errorf("a file of the work tree is said modified when the hook touched none:\n%s", block)
	}
}

func TestAHookThatReformatsAndFailsSaysHowManyFiles(t *testing.T) {
	r := withHook(t, committable, "pre-commit", shHook(`echo formatted > b.txt; echo new > created.txt; exit 1`))
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 1) — nothing was committed")
	block := footerBlock(f.m)
	// b.txt (staged, now changed again) and created.txt: the a.txt and u.txt the user already had changed are not the hook's
	if !strings.Contains(block, "The hook modified 2 files in the working tree") {
		t.Errorf("the footer does not count the files of the hook:\n%s", block)
	}
	if strings.Contains(block, "changed the staged files") {
		t.Errorf("the staged files are said changed: the hook only touched the work tree:\n%s", block)
	}
	got := porcelain(t, r)
	for _, want := range []string{"AM b.txt", "?? created.txt"} {
		if !slices.Contains(got, want) {
			t.Errorf("the status is %q, want it to hold %q", got, want)
		}
	}
}

// ── A post-commit that fails: the commit is made, git exits 0, trace2 says it ───────────────────────────────

func TestAPostCommitThatFailsLeavesTheCommitMadeAndSaysIt(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook(`echo "post says no" >&2; exit 5`))
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v): the commit was made", res.Outcome, res.Refusal)
	}
	want := "Committed " + short7(r.Head()) + " on main — post-commit hook failed (exit 5)"
	if f.g.footer != want || f.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, want)
	}
	if got := commitCount(r); got != commits+1 {
		t.Errorf("commits %d -> %d: nothing is undone", commits, got)
	}
	if got := lastMessage(r); got != "msg" {
		t.Errorf("message %q", got)
	}
	if !strings.Contains(res.Output, "post says no") {
		t.Errorf("the output of the hook is not kept: %q", res.Output)
	}
	// the message was typed and the commit was made: no draft is left
	if f.m.commitDraft != "" {
		t.Errorf("draft %q after a commit that was made", f.m.commitDraft)
	}
}

// M8: a hook that stages more files and succeeds gets them into the commit, as git does, and the view says so.
func TestAHookThatStagesMoreFilesAndSucceedsIsCommittedAsGitDoes(t *testing.T) {
	r := withHook(t, committable, "pre-commit", shHook(`echo c > c; git add c`))
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if got := filesOfHead(r); !slices.Equal(got, []string{"b.txt", "c"}) {
		t.Fatalf("the commit holds %v: the control of the hook (b.txt and c, as git does) is not what the case sets up", got)
	}
	if !strings.Contains(f.g.footer, "The hooks added 1 file to the commit") || !strings.Contains(f.g.footer, "Committed "+short7(r.Head())+" on main") {
		t.Errorf("footer %q: it must say the hooks added a file and that the commit was made", f.g.footer)
	}
	if f.g.level != components.LevelInfo {
		t.Errorf("level %v, want Info: the commit was made as git makes it", f.g.level)
	}
}

// Q6 a: git skipped a hook that is not executable; it says so with two hint lines, and the view says it too, as an Info.
func TestAHookGitSkippedIsSaidAfterTheCommit(t *testing.T) {
	r := stagedOnly(t)
	path := r.WriteHook("pre-commit", shHook("exit 1"))
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v): git skips a hook that is not executable and commits", res.Outcome, res.Refusal)
	}
	if !strings.Contains(f.g.footer, "Git skipped pre-commit: it is not executable") || !strings.Contains(f.g.footer, "Committed ") {
		t.Errorf("footer %q", f.g.footer)
	}
	if f.g.level != components.LevelInfo {
		t.Errorf("level %v, want Info", f.g.level)
	}
}

// ── The other ways a hook ends ──────────────────────────────────────────────────────────────────────────────

func TestAHookKilledBySignalIsSaid(t *testing.T) {
	cases := []struct {
		name, body string
		code       gitgraph.Code
		want       string
	}{
		// trace2 says 143 for both; only the line git printed (`died of signal 15`) tells them apart
		{"a signal", `kill -TERM $$`, gitgraph.CodeCommitHookSignal, "pre-commit hook was stopped by signal 15 — nothing was committed"},
		{"an exit with the same code", `exit 143`, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 143) — nothing was committed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := withHook(t, stagedOnly, "pre-commit", shHook(tc.body))
			commits := commitCount(r)
			f, res := committed(t, r, "msg")
			failedWith(t, f, res, r, commits, tc.code, tc.want)
		})
	}
}

func TestAHookThatNeverEndsIsStoppedAfterTheLimit(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("sleep 300 &\necho $! > hook-child.pid\nwait"))
	spies := lowerCommitDeadline(t, time.Second)
	commits := commitCount(r)
	start := time.Now()
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHooksTimeout, "Commit hooks ran past 1 minute and were stopped — nothing was committed")
	if spent := time.Since(start); spent > 30*time.Second {
		t.Errorf("the hook was waited for %v: the limit did not stop it", spent)
	}
	if specs := spies.all(); len(specs) != 1 || specs[0].Timeout != time.Second {
		t.Errorf("the commit started with %+v", specs)
	}
	assertProcessEnds(t, r, "hook-child.pid")
}

// A hook that dies with a lock of git's behind it (what a SIGKILL during reference-transaction leaves, measured): the
// machinery of GG-10 says it at the next commit, with the registry's sentence, before git is asked again. The leftover is
// made by the hook itself, inside the repository, since the executor ends the group with SIGTERM first and git cleans up.
func TestALockALimitStoppedHookLeftBehindIsSaidByTheNextCommit(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("touch .git/refs/heads/main.lock\nsleep 300 &\nwait"))
	lowerCommitDeadline(t, time.Second)
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeCommitHooksTimeout {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	if _, err := os.Stat(r.Path(".git", "refs", "heads", "main.lock")); err != nil {
		t.Fatalf("the lock the hook made is not there: the case proves nothing (%v)", err)
	}
	spies := countCommits(t)
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the field again (footer %q at %v)", text, level)
	}
	f.key("enter")
	again := f.result()
	if again.Outcome != OutcomeRefused || again.Refusal.Code != gitgraph.CodeLockHeld || !strings.Contains(f.g.footer, "refs/heads/main.lock") {
		t.Errorf("outcome %v, refusal %+v, footer %q, want the lock of the branch", again.Outcome, again.Refusal, f.g.footer)
	}
	if spies.count() != 0 || commitCount(r) != commits {
		t.Errorf("git started %d time(s) or a commit was made", spies.count())
	}
}

// M7: no terminal reaches a hook. A hook that wants one fails, and says it itself.
func TestAHookThatOpensTheTerminalFails(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(
		`if (exec </dev/tty) 2>/dev/null; then echo "tty: opened" >&2; else echo "tty: unavailable" >&2; exit 1; fi`))
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 1) — nothing was committed")
	if !strings.Contains(res.Output, "tty: unavailable") {
		t.Errorf("the hook reached a terminal, or its words are lost: %q", res.Output)
	}
}

// reference-transaction refuses `prepared`: git exits 128, not 1, and runs the hook again with `aborted` (exit 0): the hook
// that failed is the run whose code is not 0, and the sentence names it, not git's exit code.
func TestAReferenceTransactionThatRefusesIsBlamedNotGit(t *testing.T) {
	r := withHook(t, stagedOnly, "reference-transaction", shHook(`[ "$1" = prepared ] && { echo "rt refuses" >&2; exit 1; }; exit 0`))
	before := r.Head()
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "reference-transaction hook failed (exit 1) — nothing was committed")
	if r.Head() != before {
		t.Error("HEAD moved")
	}
	if strings.Contains(f.g.footer, "128") {
		t.Errorf("git's exit code is in the sentence: %q", f.g.footer)
	}
}

// A hook whose interpreter does not exist: trace2 says -1, and the sentence never says `exit -1`.
func TestAHookWhoseInterpreterIsMissingCouldNotBeStarted(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", "#!/nonexistent/interpreter\n")
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookNotStarted, "pre-commit hook could not be started — nothing was committed")
	if strings.Contains(f.g.footer, "-1") {
		t.Errorf("the sentence says -1: %q", f.g.footer)
	}
}

// A hook that forges and then erases its own trace cannot make a failed commit look made, and cannot make it nameless but for the
// generic sentence: what is left of the trace is an exit with no start.
func TestAHookThatErasesItsTraceCannotHideThatTheCommitFailed(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(
		`printf '{"event":"child_exit","sid":"forged","child_id":0,"code":0}\n' >> "$GIT_TRACE2_EVENT"; : > "$GIT_TRACE2_EVENT"; exit 3`))
	commits := commitCount(r)
	f, res := committed(t, r, "msg")
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed")
}

// ── The hooks print: where it goes and where it does not ────────────────────────────────────────────────────

func TestTheLogNeverHoldsTheHookOutput(t *testing.T) {
	cases := map[string]struct {
		hook, body string
		ok         bool
	}{
		"a hook that fails":    {"pre-commit", `echo "token=` + canary.Value + `" >&2; exit 3`, false},
		"a hook that succeeds": {"post-commit", `echo "token=` + canary.Value + `" >&2`, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, tc.hook, shHook(tc.body))
			logs := canary.CaptureLog(t, "log")
			f, res := committed(t, r, "msg")
			if (res.Outcome == OutcomeDone) != tc.ok {
				t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
			}
			// the output is kept for the panel, and is the only place it is
			canary.AssertPresent(t, canary.Static("result output", res.Output))
			canary.AssertAbsent(t,
				logs,
				canary.Static("footer", f.g.footer),
				canary.Static("detail", res.Detail),
				canary.Static("refusal", res.Refusal.Text),
				canary.Static("log text", res.LogText()),
				canary.Static("registry detail", res.Transition().Detail),
				canary.Static("screen", screen(f.m)),
			)
		})
	}
}

// ── The line of the footer that says what the hooks did: no timer, and the reread keeps it ──────────────────

func TestTheHookLineHasNoTimerAndGoesWhenTheNextFieldOpens(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(`echo c > c; git add c; exit 3`))
	f, _ := committed(t, r, "msg")
	// the result triggered a reread and the timed message of the footer expired with it (the tests run the timers short):
	// the line is still there
	if block := footerBlock(f.m); !strings.Contains(block, textIndexChanged) {
		t.Fatalf("the line is not there after the reread:\n%s", block)
	}
	f.feedAll(components.ClearFooterMsg{ID: f.m.footer.ID()})
	block := footerBlock(f.m)
	if !strings.Contains(block, textIndexChanged) {
		t.Errorf("the line went with the expiry of the message:\n%s", block)
	}
	if got, want := len(footerLines(f.m)), f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
	}
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the field (footer %q at %v)", text, level)
	}
	if block := footerBlock(f.m); strings.Contains(block, textIndexChanged) {
		t.Errorf("the line stays once the next commit is being written:\n%s", block)
	}
	if got, want := len(footerLines(f.m)), f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d once the line is gone", got, want)
	}
}

func TestAHookThatDidNothingLeavesNoLineInTheFooter(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	f := onChanges(t, r)
	base := f.m.GetFooterHeight()
	f.key(keymap.New)
	f.typ("msg")
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if block := footerBlock(f.m); strings.Contains(block, "The hook") {
		t.Errorf("the footer says something of a hook that did nothing:\n%s", block)
	}
	if got := f.m.GetFooterHeight(); got != base {
		t.Errorf("the footer budget is %d, was %d: a line is reserved for nothing", got, base)
	}
}

// ── What the commit costs ───────────────────────────────────────────────────────────────────────────────────

// sortedSubs are the commands the Cmd of a commit ran through gitread, as `<subcommand>:<processes>`, sorted.
func sortedSubs(t *testing.T, f *flow) (GitOpResultMsg, []string) {
	t.Helper()
	var events []gitreadEvent
	stop := observeReads(&events)
	res := f.run.work().(GitOpResultMsg)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, fmt.Sprintf("%s:%d", e.Sub, e.Processes))
		}
	}
	slices.Sort(subs)
	return res, subs
}

func totalProcesses(subs []string) int {
	n := 0
	for _, s := range subs {
		p, err := strconv.Atoi(s[strings.LastIndex(s, ":")+1:])
		if err == nil {
			n += p
		}
	}
	return n
}

// baselineCommitReads is what the Cmd of a commit read before GG-33a (measured on this change's parent: the check of the
// write (status, HEAD, the locks), the identity, the hooks, the operation and the new HEAD): 16 processes.
var baselineCommitReads = []string{"config:2", "config:2", "rev-parse:1", "rev-parse:2", "rev-parse:2", "status:3", "symbolic-ref:2", "symbolic-ref:2"}

// Q7 and the plan's cost line: a commit whose field named no hook does no read more than it did, so a repository without hooks
// pays nothing for the story.
func TestNoHookNoExtraRead(t *testing.T) {
	r := committable(t)
	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	res, subs := sortedSubs(t, f)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if !slices.Equal(subs, baselineCommitReads) {
		t.Errorf("the commit read %q, want %q: a repository with no hook pays nothing more", subs, baselineCommitReads)
	}
	for _, s := range subs {
		if strings.HasPrefix(s, "ls-files") {
			t.Errorf("a commit with no hook read the index (%s)", s)
		}
	}
}

// With a hook announced the commit reads the index and the status before git (3 processes each) and what it needs after: a
// bounded cost on top of the baseline, never an unbounded one, and nothing but those commands.
func TestWhatACommitWithHooksCostsInProcesses(t *testing.T) {
	r := withHook(t, committable, "pre-commit", shHook("exit 0"))
	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		t.Fatal("the commit did not start")
	}
	res, subs := sortedSubs(t, f)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	extra := slices.Clone(subs)
	for _, b := range baselineCommitReads {
		if i := slices.Index(extra, b); i >= 0 {
			extra = slices.Delete(extra, i, i+1)
		} else {
			t.Errorf("the baseline read %q is not made any more: %q", b, subs)
		}
	}
	if !slices.Contains(extra, "ls-files:3") {
		t.Errorf("the index was not read before git (extra reads %q)", extra)
	}
	if !slices.Contains(extra, "status:3") {
		t.Errorf("the status was not read before git (extra reads %q)", extra)
	}
	if got := totalProcesses(extra); got > 16 {
		t.Errorf("the hooks cost %d processes more (%q), want 16 at most: the index and the status before and after, HEAD once, and the hooks read again right before git", got, extra)
	}
	if !slices.Contains(extra, "config:2") {
		t.Errorf("the hooks were not read again right before git (extra reads %q)", extra)
	}
	for _, s := range extra {
		switch sub := s[:strings.Index(s, ":")]; sub {
		case "ls-files", "status", "log", "rev-parse", "symbolic-ref", "config":
		default:
			t.Errorf("the commit started %q, which only the index, the status and HEAD justify", s)
		}
	}
}
