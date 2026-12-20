package gitview

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933) and GG-33a (DEVDESK-935), what a commit may run. A commit is the one write whose profile leaves the
// hooks of the repository alone (the executor does not turn any of them off for it): the field names them before the
// commit (commit_hooks_view_test.go: they RUN, announced and fingerprinted), and everything else a repository or a user's
// configuration can name is switched off by the executor or refused by the audit. Two identical repositories are armed: the
// raw command that does the same work starts the sentinel on the first, which is the control, and the commit of the view
// leaves the second silent, except for the three hooks a commit starts, which it runs.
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

// Every vector of the harness, armed on a repository the view commits in: none starts its program but the hooks a commit
// starts (pre-commit, reference-transaction and post-index-change are WANTED since GG-33a: the field names them and the commit
// runs them, and the view commits), the settings the audit refuses end in a refusal, the others are switched off by the
// executor. The control, the raw commit on a second armed repository, shows which of them a commit does reach.
func TestNoVectorRunsDuringACommit(t *testing.T) {
	hooksOfACommit := map[gitrepo.Vector]bool{gitrepo.HookPreCommit: true, gitrepo.HookReferenceTransaction: true, gitrepo.HookPostIndexChange: true}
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
			if hooksOfACommit[v] {
				tr.SentinelExists(t)
				if outcome != OutcomeDone {
					t.Errorf("outcome %v, footer %q: the hook runs and the commit is made", outcome, footer)
				}
				return
			}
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

// ── What a commit may run, in one picture (GG-33a, criterion 4) ─────────────────────────────────────────────

// announcedInTheTest are the hooks the first picture installs: the field names three in full and cuts a longer list
// (TestTheFieldCutsALongListOfHooksAsTheRegistryDoes), and the six of a commit are run one by one by
// TestACommitRunsTheHooksOfTheRepository.
var announcedInTheTest = []string{"pre-commit", "commit-msg", "post-commit"}

// announcedHooks reads the hooks the field names from the screen: the line `This repository's hooks will run: a, b, c`.
func announcedHooks(screen string) []string {
	const lead = "This repository's hooks will run: "
	for _, line := range strings.Split(screen, "\n") {
		if _, rest, ok := strings.Cut(line, lead); ok {
			var names []string
			for _, n := range strings.Split(strings.TrimSpace(rest), ",") {
				if n = strings.TrimSpace(n); n != "" {
					names = append(names, n)
				}
			}
			return names
		}
	}
	return nil
}

// A commit runs the hooks of the repository, the ones the field named, and nothing else a repository or a user's
// configuration can name. Three pictures, each with its control (the raw command on an identical repository starts the
// program it is the control of, so a silent sentinel is never a dead trap):
//
//   - the user's own configuration and environment arm a file system monitor, a pager, two editors and a credential helper
//     while the repository holds three hooks: exactly the hooks the field announced run, the programs stay silent;
//   - a repository that arms programs of its own next to a hook is refused whole by the audit, the hook included: nothing
//     runs, since the audit is the answer before git is asked;
//   - a configuration that makes a commit sign is refused at the key, and neither the signing program nor the hook runs.
func TestACommitRunsTheAnnouncedHooksAndNothingElse(t *testing.T) {
	skipNoSentinel(t)

	t.Run("the hooks announced run and the user's programs do not", func(t *testing.T) {
		mon, pager, editor, helper := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t), gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)

		// the controls: a raw commit starts the monitor, and a raw commit with no message starts the editor
		twin := stagedOnly(t)
		twin.SetConfig("core.fsmonitor", mon.Script())
		if res := rawCommit(twin); res.Err != nil {
			t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
		}
		mon.SentinelExists(t)
		mon.Reset()
		twin2 := stagedOnly(t)
		twin2.SetConfig("core.editor", editor.Script())
		twin2.TryWith(append(identityEnv(twin2), "GIT_EDITOR="+editor.Script()), "commit", "-q")
		editor.SentinelExists(t)
		editor.Reset()

		hooks := map[string]*gitrepo.Sentinel{}
		r := stagedOnly(t)
		for _, name := range announcedInTheTest {
			hooks[name] = gitrepo.NewSentinel(t)
			r.WriteHook(name, hooks[name].ScriptText())
		}
		f := opensOnChanges(t, r)
		quoted := func(p string) string { return "\"" + p + "\"" }
		withUserConfig(t, "[core]\n\tfsmonitor = "+quoted(mon.Script())+"\n\tpager = "+quoted(pager.Script())+"\n\teditor = "+quoted(editor.Script())+
			"\n[sequence]\n\teditor = "+quoted(editor.Script())+"\n[credential]\n\thelper = "+quoted(helper.Script())+"\n")
		for _, k := range []string{"GIT_EDITOR", "EDITOR", "VISUAL", "GIT_SEQUENCE_EDITOR"} {
			t.Setenv(k, editor.Script())
		}
		for _, k := range []string{"GIT_PAGER", "PAGER"} {
			t.Setenv(k, pager.Script())
		}

		f.key(keymap.New)
		if f.m.commitForm == nil {
			text, _ := f.said()
			t.Fatalf("N did not open the field (footer %q)", text)
		}
		announced := announcedHooks(f.screen())
		if !slices.Equal(slices.Sorted(slices.Values(announced)), slices.Sorted(slices.Values(announcedInTheTest))) {
			t.Fatalf("the field names %v, the repository has %v", announced, announcedInTheTest)
		}
		f.typ("only what was announced")
		f.key("enter")
		if res := f.result(); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
		}

		// what ran is what was announced, hook for hook
		var ran []string
		for name, s := range hooks {
			if len(s.Calls()) > 0 {
				ran = append(ran, name)
			}
		}
		if !slices.Equal(slices.Sorted(slices.Values(ran)), slices.Sorted(slices.Values(announced))) {
			t.Errorf("the hooks that ran are %v, the field announced %v", ran, announced)
		}
		for _, once := range announcedInTheTest {
			if got := len(hooks[once].Calls()); got != 1 {
				t.Errorf("%s ran %d time(s), want once", once, got)
			}
		}
		for name, s := range map[string]*gitrepo.Sentinel{"core.fsmonitor": mon, "core.pager": pager, "an editor": editor, "a credential helper": helper} {
			if calls := s.Calls(); len(calls) != 0 {
				t.Errorf("%s ran during the commit: %v", name, calls)
			}
		}
	})

	t.Run("a repository that arms programs next to a hook is refused whole", func(t *testing.T) {
		// GG-34: a signing program of the repository is refused at the press, before the audit of the Cmd is reached (the next
		// subtest); the programs the audit alone refuses are these
		vectors := []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.FilterClean, gitrepo.CorePager}
		for _, v := range vectors {
			control := stagedOnly(t)
			tr := control.Arm(v)
			tr.Fire() // the raw command may fail (the pager's pipe closes): only the sentinel counts
			tr.SentinelExists(t)
		}

		// armed first, staged after (arming commits beside the index), and what staging started is forgotten
		r := withIdentity(gitrepo.New(t))
		hook := r.Arm(gitrepo.HookPreCommit)
		traps := []*gitrepo.Trap{hook}
		for _, v := range vectors {
			traps = append(traps, r.Arm(v))
		}
		r.WriteFile("b.txt", "staged b\n")
		literalAdd(t, r, "b.txt")
		for _, tr := range traps {
			tr.Reset()
		}
		spies := countCommits(t)
		commits := commitCount(r)
		f := formOpen(t, r)
		f.typ("armed")
		f.key("enter")
		res := f.result()
		if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused {
			t.Errorf("outcome %v, refusal %+v, want the audit's", res.Outcome, res.Refusal)
		}
		if spies.count() != 0 || commitCount(r) != commits {
			t.Errorf("git started %d time(s) or a commit was made", spies.count())
		}
		for _, tr := range traps {
			tr.NoSentinel(t)
		}
	})

	t.Run("a signing program of the repository next to a hook is refused at the press and nothing runs", func(t *testing.T) {
		control := stagedOnly(t)
		ctl := control.Arm(gitrepo.GPGProgram)
		ctl.Fire() // git starts the program of the repository for a signature to verify: the trap can fire
		ctl.SentinelExists(t)

		// armed first, staged after (arming commits beside the index), and what staging started is forgotten
		r := withIdentity(gitrepo.New(t))
		hook := r.Arm(gitrepo.HookPreCommit)
		gpg := r.Arm(gitrepo.GPGProgram)
		r.WriteFile("b.txt", "staged b\n")
		literalAdd(t, r, "b.txt")
		hook.Reset()
		gpg.Reset()
		spies := countCommits(t)
		commits := commitCount(r)
		f := opensOnChanges(t, r)
		f.key(keymap.New)
		want := gitgraph.SigningProgramRefused("gpg.program")
		text, level := f.said()
		if f.m.commitForm != nil || text != want.Text || level != want.Level {
			t.Fatalf("form %v, footer %q at %v, want %q at Warn", f.m.commitForm != nil, text, level, want.Text)
		}
		if spies.count() != 0 || commitCount(r) != commits {
			t.Errorf("git started %d time(s) or a commit was made", spies.count())
		}
		hook.NoSentinel(t)
		gpg.NoSentinel(t)
	})

	// the user's own signing program, which is run, is held by TestTheGlobalSigningProgramRuns (commit_signing_test.go)
}
