package gitview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-10 (DEVDESK-914) and GG-11 (DEVDESK-915): what a write goes through before and while it runs,
// proved with a test-only action (a branch created with one WriteLocal command) on real repositories.
// No key of the view starts a write yet.

const (
	sentenceChanged = "Repository changed since it was displayed — refreshed, try again"
	sentenceBusy    = "An operation is already running on this repository"
)

func sentenceLock(where string) string {
	return "Another git process is running in this repository (" + where + ")"
}

// A repository nobody touched is written to: the check passes, the command runs once, the result is
// said, the place and the registry are free, and what the write touched is read again.
func TestAWriteOnARepositoryNobodyChangedRuns(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := count(branchWrite("topic"))

	m, res := g.run(m, w.Write)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome = %v (%q)", res.Outcome, res.Detail)
	}
	if !branchExists(r, "topic") {
		t.Error("the branch was not created")
	}
	if g.footer != "Created the branch" || g.level != components.LevelInfo {
		t.Errorf("footer = %q at %v", g.footer, g.level)
	}
	if m.Running() {
		t.Error("the operation still runs after its result")
	}
	if got := jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root); len(got) != 0 {
		t.Errorf("the registry still holds the repository: %+v", got)
	}
	// what the write touched was read again: the new branch is in the Branches table
	found := false
	for _, row := range m.branches.Items() {
		found = found || row.Ref.Name == "topic"
	}
	if !found {
		t.Error("the references were not read again after the write")
	}
}

// The run of the registry is of the kind and on the target the contract names: the path of the
// repository, the one `ws` finds a row by.
func TestTheRunIsAGitWriteOnThePathOfTheRepository(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, f, _ := g.begin(m, branchWrite("topic"))
	if f == nil {
		t.Fatalf("the write did not start: %q", footerNow(m))
	}
	runs := g.reg.Snapshot()
	if len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Origin != command.ViewGit ||
		len(runs[0].Items) != 1 || runs[0].Items[0].Target != r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if got := jobs.ActiveOn(runs, testContext, r.Root, jobs.KindGitWrite); len(got) != 1 {
		t.Errorf("ActiveOn on the target of the repository = %+v", got)
	}
	f.finish(m)
}

// ── GG-10, criteria 1 and 3: what changed since the display ──────────────────

func TestARepositoryThatChangedSinceItWasDisplayedIsNotWritten(t *testing.T) {
	for name, change := range map[string]func(r *gitrepo.Repo){
		"HEAD moved":             func(r *gitrepo.Repo) { r.CommitFile("new.txt", "n\n", "an editor's commit") },
		"the branch changed":     func(r *gitrepo.Repo) { r.Git("branch", "other"); r.Git("symbolic-ref", "HEAD", "refs/heads/other") },
		"HEAD was detached":      func(r *gitrepo.Repo) { r.Git("checkout", "--detach", "main~1") },
		"a file was created":     func(r *gitrepo.Repo) { r.WriteFile("scratch.txt", "x\n") },
		"a tracked file changed": func(r *gitrepo.Repo) { r.WriteFile("README.md", "changed\n") },
		"a file was staged":      func(r *gitrepo.Repo) { r.WriteFile("staged.txt", "x\n"); r.Git("add", "--", "staged.txt") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			g := newRig(t)
			w := count(branchWrite("topic"))
			change(r) // another process, between the display and the key

			m, f, _ := g.begin(m, w.Write)
			if f == nil {
				t.Fatalf("the write was refused in Update: %q", footerNow(m))
			}
			m, res := f.finish(m)

			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
				t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
			}
			if w.calls.Load() != 0 {
				t.Errorf("the commands of the write ran %d time(s)", w.calls.Load())
			}
			if branchExists(r, "topic") {
				t.Error("the write was made")
			}
			if g.footer != sentenceChanged || g.level != components.LevelWarning {
				t.Errorf("footer = %q at %v, want the Warn %q", g.footer, g.level, sentenceChanged)
			}
			if m.Running() || len(jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root)) != 0 {
				t.Error("a refused write still holds the place or the repository")
			}
		})
	}
}

// A file staged again with other content keeps its letters; the object name the index holds is what
// tells, and it comes with the status at no process more.
func TestAFileStagedAgainWithOtherContentIsAChange(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", "one\n")
	r.Git("add", "--", "README.md")
	m := openedWritable(t, r.Root)
	g := newRig(t)
	r.WriteFile("README.md", "two\n") // the letters stay M. , the index holds another object
	r.Git("add", "--", "README.md")
	w := count(branchWrite("topic"))
	_, res := g.run(m, w.Write)
	if res.Refusal.Code != gitgraph.CodeRepositoryChanged || w.calls.Load() != 0 {
		t.Fatalf("result = %v %+v after %d call(s)", res.Outcome, res.Refusal, w.calls.Load())
	}
}

// "Refreshed": the view reads the repository again, and what it shows afterwards is what the other
// process made, so the next try is made on a picture that is true.
func TestAChangedRepositoryIsReadAgainAndTheNextTryRuns(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	head := r.CommitFile("new.txt", "n\n", "an editor's commit")

	m, res := g.run(m, branchWrite("topic"))
	if res.Outcome != OutcomeRefused {
		t.Fatalf("outcome = %v", res.Outcome)
	}
	if m.facts.Head.Commit != head {
		t.Errorf("the view still shows HEAD %q, the repository is at %q: it was not read again", m.facts.Head.Commit, head)
	}
	m, res = g.run(m, branchWrite("topic"))
	if res.Outcome != OutcomeDone || !branchExists(r, "topic") {
		t.Fatalf("the second try did not run: %v %q", res.Outcome, res.Detail)
	}
	_ = m
}

// A write does not start on a picture the view is still making, or could not make.
func TestAWriteWaitsForTheViewToHaveAPicture(t *testing.T) {
	writable(t)
	isolate(t)
	r := newRepo(t)
	m := linux(sized(New(r.Root)))
	m, _ = feed(t, m, FactsReadMsg{gen: 0}) // nothing read yet
	g := newRig(t)
	m, f, _ := g.begin(m, branchWrite("topic"))
	if f != nil {
		t.Fatal("a write started before anything was read")
	}
	if got := footerNow(m); got != reasonStateUnread.Text {
		t.Errorf("footer = %q, want %q", got, reasonStateUnread.Text)
	}
	if m.Running() {
		t.Error("a write that did not start holds the place")
	}
}

// ── The audit, right before the write ────────────────────────────────────────

// A setting that names a program appears in the repository's configuration between the display and
// the key: the audit read right before the write refuses it, the program does not run, the commands
// do not start, and the view says what the audit found.
func TestTheAuditIsReadAgainRightBeforeTheWrite(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := count(branchWrite("topic"))
	trap := r.Arm(gitrepo.FSMonitor)

	_, res := g.run(m, w.Write)

	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused {
		t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
	}
	if w.calls.Load() != 0 || branchExists(r, "topic") {
		t.Error("a write started on a repository whose configuration names a program")
	}
	trap.NoSentinel(t)
	if !strings.Contains(g.footer, "core.fsmonitor") || g.level != components.LevelWarning {
		t.Errorf("footer = %q at %v: the audit's sentence names the key at Warn", g.footer, g.level)
	}
}

// A configuration that cannot be read is not a verdict: nothing starts.
func TestAnAuditThatFailsRefusesTheWrite(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := count(branchWrite("topic"))
	m.reads.audit = failingAudit
	m, res := g.run(m, w.Write)
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditUnread || res.Refusal.Level != components.LevelError {
		t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
	}
	if w.calls.Load() != 0 {
		t.Error("a write started with no verdict")
	}
	if !strings.Contains(g.footer, "check logs") || g.level != components.LevelError {
		t.Errorf("footer = %q at %v", g.footer, g.level)
	}
}

// The state that cannot be read right before the write is a refusal, never a guess.
func TestAReadThatFailsRightBeforeTheWriteRefusesIt(t *testing.T) {
	for name, break_ := range map[string]func(m *Model){
		"the status": func(m *Model) {
			m.reads.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
				return gitread.Status{}, errors.New("boom")
			}
		},
		"HEAD": func(m *Model) {
			m.reads.head = func(context.Context, string) (gitread.HeadInfo, error) { return gitread.HeadInfo{}, errors.New("boom") }
		},
		"the locks": func(m *Model) {
			m.reads.locks = func(context.Context, string, []string) (gitlockHeld, bool, error) {
				return gitlockHeld{}, false, errors.New("boom")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			g := newRig(t)
			w := count(branchWrite("topic"))
			break_(&m)
			m, res := g.run(m, w.Write)
			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCheckFailed {
				t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
			}
			if w.calls.Load() != 0 || branchExists(r, "topic") {
				t.Error("a write started on a check that failed")
			}
			if g.level != components.LevelError || !strings.HasSuffix(g.footer, "check logs") {
				t.Errorf("footer = %q at %v", g.footer, g.level)
			}
		})
	}
}

// ── GG-10, criterion 2: a lock before the write ──────────────────────────────

func TestAWriteIsRefusedOnALockAndSaysWhere(t *testing.T) {
	for _, tc := range []struct {
		where string
		write func() Write
	}{
		{"index.lock", func() Write { return plainStageWrite("README.md") }},
		{"HEAD.lock", func() Write { return branchWrite("topic") }},
		{"refs/heads/topic.lock", func() Write { return branchWrite("topic") }},
		{"packed-refs.lock", func() Write { return branchWrite("topic") }},
	} {
		t.Run(tc.where, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			g := newRig(t)
			w := count(tc.write())
			lock := lockAt(t, r, tc.where)

			m, res := g.run(m, w.Write)

			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeLockHeld {
				t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
			}
			if g.footer != sentenceLock(tc.where) || g.level != components.LevelError {
				t.Errorf("footer = %q at %v, want the Error %q", g.footer, g.level, sentenceLock(tc.where))
			}
			if w.calls.Load() != 0 || branchExists(r, "topic") {
				t.Error("the commands of the write ran")
			}
			if !fileExists(lock) {
				t.Error("the lock was removed")
			}
			if m.Running() || len(jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root)) != 0 {
				t.Error("a refused write still holds the place or the repository")
			}
		})
	}
}

// A lock and a change together: the lock is what the user can act on (another process is running),
// and re-reading a repository a process is writing to would show a picture it is about to change, so the
// lock is said and nothing is read again.
func TestALockIsSaidBeforeAChange(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	r.WriteFile("scratch.txt", "x\n") // a change since the display
	lockAt(t, r, "index.lock")
	m, res := g.run(m, branchWrite("topic"))
	if res.Refusal.Code != gitgraph.CodeLockHeld || g.footer != sentenceLock("index.lock") {
		t.Fatalf("refusal = %+v, footer %q", res.Refusal, g.footer)
	}
	if res.Snapshot.Reread != 0 {
		t.Errorf("a lock asked for a re-read (%v)", res.Snapshot.Reread)
	}
	_ = m
}

// A lock the write has no business with does not stop it: the one on a reference it does not move.
func TestALockOnAnotherReferenceDoesNotRefuseTheWrite(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	lockAt(t, r, "refs/heads/other.lock")
	_, res := g.run(m, branchWrite("topic"))
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome = %v: %q", res.Outcome, res.Detail)
	}
}

// A stale lock, as a crashed git leaves it, is there when the view opens: the view opens and reads,
// the write is refused, the lock is still there, and once the user removed it the next write runs.
func TestAStaleLockRefusesTheWriteAndNothingRemovesIt(t *testing.T) {
	writable(t)
	r := gitrepo.Locked(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, res := g.run(m, plainStageWrite("README.md"))
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeLockHeld {
		t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
	}
	if !fileExists(r.GitDir + "/index.lock") {
		t.Fatal("the stale lock was removed")
	}
	removeFile(t, r.GitDir+"/index.lock")
	_, res = g.run(m, plainStageWrite("README.md"))
	if res.Outcome != OutcomeDone {
		t.Fatalf("after the lock was removed: %v %q", res.Outcome, res.Detail)
	}
}

// ── GG-10, criterion 5: a lock that appears while the command runs ──────────

// The check passed; another process takes the lock before git does. Git's refusal is recognized,
// the user is told as for a lock before the write, git's words are in the log only, nothing was
// deleted, and the view reads again what the write touches.
func TestALockThatAppearsDuringTheWriteIsRecognized(t *testing.T) {
	for _, tc := range []struct {
		where string
		write func(lock func()) Write
	}{
		{"index.lock", func(lock func()) Write {
			w := plainStageWrite("README.md")
			w.Touched = RereadStatus
			run := w.Run
			w.Run = func(ctx context.Context, repo string) (gitexec.Result, error) { lock(); return run(ctx, repo) }
			return w
		}},
		{"refs/heads/topic.lock", func(lock func()) Write {
			w := branchWrite("topic")
			run := w.Run
			w.Run = func(ctx context.Context, repo string) (gitexec.Result, error) { lock(); return run(ctx, repo) }
			return w
		}},
	} {
		t.Run(tc.where, func(t *testing.T) {
			r := newRepo(t)
			r.WriteFile("README.md", "edited\n") // stage has something to do; the view shows it
			m := openedWritable(t, r.Root)
			g := newRig(t)
			var lock string
			w := tc.write(func() { lock = lockAt(t, r, tc.where) })

			m, res := g.run(m, w)

			if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeLockHeld {
				t.Fatalf("result = %v %+v (%q)", res.Outcome, res.Refusal, res.Detail)
			}
			if g.footer != sentenceLock(tc.where) || g.level != components.LevelError {
				t.Errorf("footer = %q at %v, want the Error %q", g.footer, g.level, sentenceLock(tc.where))
			}
			if strings.Contains(res.Detail, r.Root) || strings.Contains(g.footer, r.Root) {
				t.Errorf("a path of git's text reached the footer: %q", res.Detail)
			}
			if !strings.Contains(res.LogText(), "failed") && res.LogText() == "" {
				t.Error("the log text is empty")
			}
			if !fileExists(lock) {
				t.Error("the lock was removed")
			}
			if m.Running() || len(jobs.ActiveOn(g.reg.Snapshot(), testContext, r.Root)) != 0 {
				t.Error("a failed write still holds the place or the repository")
			}
			if res.Snapshot.Reread == 0 {
				t.Error("a failed write reads nothing again: a half state would stay hidden")
			}
		})
	}
}

// A failure that is not a lock stays what it was: one fixed sentence, git's words in the log.
func TestAFailureThatIsNotALockIsNotTranslated(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	w := Write{Op: keymap.ActCreateBranch, Done: "x", Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
		return makeBranchAtHead(ctx, repo, "main") // a branch that exists: git refuses, and says so in words that are no lock
	}}
	_, res := g.run(m, w)
	if res.Outcome != OutcomeFailed || res.Refusal.Code != "" {
		t.Fatalf("result = %v %+v", res.Outcome, res.Refusal)
	}
	if g.footer != detailGitFailed {
		t.Errorf("footer = %q", g.footer)
	}
}

func TestADeclaredWriteIsRequired(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	for name, w := range map[string]Write{
		"an action that does not write": {Op: keymap.ActRefresh, Run: branchWrite("x").Run},
		"no command":                    {Op: keymap.ActCreateBranch},
	} {
		t.Run(name, func(t *testing.T) {
			m2, f, _ := g.begin(m, w)
			if f != nil || m2.Running() {
				t.Error("an undeclared write started")
			}
			if m2.footer.Level() != components.LevelError {
				t.Errorf("footer = %q at %v", footerNow(m2), m2.footer.Level())
			}
		})
	}
}
