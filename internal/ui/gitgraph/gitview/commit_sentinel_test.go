package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933), what a commit may run. A commit is the one write whose profile leaves the hooks of the repository
// alone (the executor does not turn any of them off for it: GG-33a will name them and ask), so until then the view refuses
// to commit in a repository that has one (Q1), and everything else a repository or a user's configuration can name is
// switched off by the executor or refused by the audit. Two identical repositories are armed: the raw command that does
// the same work starts the sentinel on the first, which is the control, and the commit of the view leaves the second silent.
// The matrix of the executor (internal/gitexec, TestProfilesNeutraliseTheVectorsTheyMean) holds the same for Run alone, with
// the row `commit/filter.clean/commit` that shows what a commit does run: the user's own clean filter on a racy index.

// stageThenForget stages a new file the way the user would, with raw git, and forgets what that started: arming a
// repository commits what the index holds, so the file is staged AFTER the arming.
func stageThenForget(t *testing.T, r *gitrepo.Repo, tr *gitrepo.Trap) {
	t.Helper()
	r.WriteFile("staged.txt", "staged\n")
	literalAdd(t, r, "staged.txt")
	if tr != nil {
		tr.Reset()
	}
}

// commitThroughTheView presses N, types a message, presses enter and returns how the write ended, or Refused with the
// footer when a key or the check said no before git was asked.
func commitThroughTheView(t *testing.T, r *gitrepo.Repo) (Outcome, string) {
	t.Helper()
	f := opensOnChanges(t, r)
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, _ := f.said()
		return OutcomeRefused, text
	}
	f.typ("through the view")
	f.key("enter")
	if !f.started() {
		text, _ := f.said()
		return OutcomeRefused, text
	}
	res := f.result()
	return res.Outcome, f.g.footer
}

// rawCommit is the command that does the same work as the key, run raw on the repository.
func rawCommit(r *gitrepo.Repo) gitrepo.Result {
	return r.TryWith(identityEnv(r), "commit", "-q", "-m", "control")
}

// The six hooks a commit starts: the raw commit starts each one (the control), the view refuses to commit while one is
// there and says which, and starts nothing. Q1: husky, pre-commit and Git LFS repositories are committed from a terminal
// until GG-33a.
func TestACommitRefusesARepositoryWithAHookAndRunsNone(t *testing.T) {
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
			spies := countCommits(t)
			head := commitCount(r)
			outcome, footer := commitThroughTheView(t, r)
			if want := gitgraph.CommitHooksRefusal(hook, 0).Text; outcome != OutcomeRefused || footer != want {
				t.Errorf("outcome %v, footer %q, want the refusal %q", outcome, footer, want)
			}
			prog.NoSentinel(t)
			if spies.count() != 0 || commitCount(r) != head {
				t.Errorf("git started %d time(s) or a commit was made", spies.count())
			}
		})
	}
}

// A hook that appears after the view has displayed the repository is met by the check in the Cmd: the raw control runs it, the
// commit of the view does not start git.
func TestACommitRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
	raw := stagedOnly(t)
	raw.WriteHook("pre-commit", control.ScriptText())
	if res := rawCommit(raw); res.Err != nil {
		t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
	}
	control.SentinelExists(t)

	r := stagedOnly(t)
	f := typed(t, r, "msg")
	r.WriteHook("pre-commit", prog.ScriptText())
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCommitHooks {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	prog.NoSentinel(t)
}

// Every vector of the harness, armed on a repository the view commits in: none starts its program. The hooks of a commit
// are refused before git (Q1), the settings the audit refuses end in a refusal, the others are switched off by the executor.
// The control, the raw commit on a second armed repository, shows which of them a commit does reach.
func TestNoVectorRunsDuringACommit(t *testing.T) {
	skipNoSentinel(t)
	reached := map[gitrepo.Vector]bool{}
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			raw := withIdentity(gitrepo.New(t))
			control := raw.Arm(v)
			stageThenForget(t, raw, control)
			rawCommit(raw)
			reached[v] = len(control.Calls()) > 0

			r := withIdentity(gitrepo.New(t))
			tr := r.Arm(v)
			stageThenForget(t, r, tr)
			outcome, footer := commitThroughTheView(t, r)
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
	// a commit reaches these on any git that has them: if the control stops seeing one, the silence above proves nothing
	for _, v := range []gitrepo.Vector{gitrepo.HookPreCommit, gitrepo.HookReferenceTransaction, gitrepo.HookPostIndexChange, gitrepo.FSMonitor} {
		if !reached[v] {
			t.Errorf("the control: the raw commit did not start the %s sentinel", v)
		}
	}
	for _, v := range gitrepo.Vectors() {
		if !reached[v] {
			t.Logf("the raw commit does not reach %s", v)
		}
	}
}

// The message goes by file, so git never asks for an editor, and no program of the user's that names one is started: the
// editors and the pager the user's configuration and environment name stay silent, while the raw `git commit` with no message
// starts the editor (the control).
func TestACommitNeverStartsAnEditorOrAPager(t *testing.T) {
	skipNoSentinel(t)
	control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)

	twin := stagedOnly(t)
	twin.SetConfig("core.editor", control.Script())
	twin.SetConfig("sequence.editor", control.Script())
	twin.SetConfig("core.pager", control.Script())
	// no message: git opens its editor, whatever the quiet flag says
	twin.TryWith(append(identityEnv(twin), "GIT_EDITOR="+control.Script(), "GIT_PAGER="+control.Script()), "commit", "-q")
	control.SentinelExists(t)

	r := stagedOnly(t)
	f := opensOnChanges(t, r)
	for _, k := range []string{"GIT_EDITOR", "EDITOR", "VISUAL", "GIT_PAGER", "PAGER", "GIT_SEQUENCE_EDITOR"} {
		t.Setenv(k, prog.Script())
	}
	withUserConfig(t, "[core]\n\teditor = \""+prog.Script()+"\"\n\tpager = \""+prog.Script()+"\"\n[sequence]\n\teditor = \""+prog.Script()+"\"\n")
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, _ := f.said()
		t.Fatalf("N did not open the form (footer %q)", text)
	}
	f.typ("no editor")
	f.key("enter")
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	prog.NoSentinel(t)
	if got := lastMessage(r); got != "no editor" {
		t.Errorf("message %q", got)
	}
}

// A repository that names a program in its own configuration (a filter, a hook path, an external diff...) is refused by the
// audit before git is asked, whatever the key is: a commit is a write like the others (D209, D210).
func TestARepositoryThatNamesAProgramIsRefusedByTheAuditBeforeAnyCommit(t *testing.T) {
	skipNoSentinel(t)
	prog := gitrepo.NewSentinel(t)
	r := stagedOnly(t)
	r.SetConfig("core.fsmonitor", prog.Script())
	spies := countCommits(t)
	head := commitCount(r)
	f := formOpen(t, r) // the key does not read the audit: the check in the Cmd does
	f.typ("msg")
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused {
		t.Errorf("outcome %v, refusal %+v, want the audit's", res.Outcome, res.Refusal)
	}
	if spies.count() != 0 || commitCount(r) != head {
		t.Errorf("git started %d time(s) or a commit was made", spies.count())
	}
	prog.NoSentinel(t)
}
