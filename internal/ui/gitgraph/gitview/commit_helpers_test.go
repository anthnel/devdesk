package gitview

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933, D242): `N` at the Changes level commits what is staged with a one-line message. These tests
// drive the key the way the router does (the flow of branch_helpers_test.go: a rig for the registry, the Cmds run, the
// answers fed back), on real repositories of the harness and the real git, and read the result from the repository,
// the registry, the footer and the screen. The answers of the user to the fourteen questions of the plan (Q1 to Q14,
// all "as recommended") are what they hold.
//
// The contract of production they hold (package gitview unless said otherwise; red until the story's code exists):
//
//	(Model).commitAvailability() shortcut.Availability   // the ONE availability of N at the Changes level (Rule 130):
//	                                     // availability().New returns it there, so the header, the key and
//	                                     // Write.Precheck read the same thing. In this order: the platform
//	                                     // (writesRefusal), then gitgraph.CommitRefusal over the facts the view holds
//	                                     // (bare, operation, unmerged rows, a complete status with no staged row, the
//	                                     // identity/signing the last press of N read, and the hooks the probe could not
//	                                     // list: since GG-33a a repository that HAS hooks is not refused, the field names them).
//	                                     // Greyed or not, it starts nothing: the press says the reason at the registry's
//	                                     // level. N at the Stash level stays reasonNotYet.
//	Model.commitForm *commitForm          // the open form, nil otherwise; it holds the keyboard (InEditMode())
//	commitForm.input components.WrappedInput   // one logical line, folded at display (Rule 133); .Value() is the text
//	Model.commitDraft string              // the RAW text of a form that was closed with esc or whose commit did not
//	                                     // happen; kept until the view is closed (a new Model has none), cleared by a
//	                                     // commit that was made
//	reader.commitConfig func(ctx context.Context, repo string) (gitread.CommitConfig, error)   // production gitread.ReadCommitConfig
//	reader.commitHooks  func(ctx context.Context, repo string) (gitread.CommitHooks, error)    // production gitread.ReadCommitHooks
//	var commitRun = gitexec.Run          // the ONE start of git by a commit: a test counts it or keeps its Specs
//	type commitPickedMsg struct{ gen int; label string }   // an Answer: the question of a detached HEAD
//	type commitCancelledMsg struct{ gen int }              // an Answer
//	const commitLabel = "Commit"         // the button; Cancel has the focus and no letter answers
//	classifyCommit(res gitexec.Result, err error) error    // the failure of the command: a *refusalError of the registry
//	                                     // for the failures git words (nothing staged, identity, unmerged), the error as it
//	                                     // came for the others (a lock is the machinery's to read), nil for nil
//
// What the key does, from the questions of the plan:
//
//   - the press of N reads the identity and the signing ONCE, in a numbered Cmd (2 processes, reader.commitConfig),
//     never in Update and never when the view opens (Q4); since GG-33a the same Cmd reads the hooks (reader.commitHooks,
//     2 processes and a stat of each name), the field names them and a repository whose hooks cannot be listed refuses
//     with commit-hooks-unknown. A missing identity or a signing repository refuses with the registry's
//     sentence at Warn, opens nothing, and greys N with it until the next full read of the repository (Q1, Q2, Q3);
//   - the form is a title (`Commit to main · 1 staged file`, `First commit on main`, `Commit on a detached HEAD at
//     1a2b3c4`), the identity, a field and the note about what stays unstaged (Q11), no button: enter commits (Q14);
//   - the message is cleaned by gitgraph.CleanCommitMessage when enter is pressed; an empty or too long one underlines
//     the field and says it in the footer at Error and starts nothing (Q8); past 72 cells an Info hint says it;
//   - esc closes the form with no commit and the text is the draft until the view closes (criterion 7);
//   - a detached HEAD asks after enter, with the message typed (Q13), Cancel focused;
//   - the write is startWrite(commitWrite(...)): Uninterruptible with the note `A commit can't be interrupted once
//     started`, Spec{Profile: gitexec.Commit, Sub: "commit", Opts: --quiet only, Message: the cleaned text, Timeout: 1 min},
//     no Paths, no Revs, no Stdin; the success says `Committed 1a2b3c4 on main` (a 7 digit hash read from the new
//     commit), the view stays at the Changes level with the cursor on the first row, and the draft is cleared (Q9).

// ada is the identity the tests give a repository's own configuration: the view reads the configuration and nothing
// else (Q3), and the executor drops GIT_AUTHOR_* and GIT_COMMITTER_*, so the identity of the harness's environment is not
// one.
const (
	adaName  = "Ada Lovelace"
	adaEmail = "ada@example.invalid"
	adaLine  = adaName + " <" + adaEmail + ">"
)

// withIdentity gives the repository an identity in its own configuration.
func withIdentity(r *gitrepo.Repo) *gitrepo.Repo {
	r.SetConfig("user.name", adaName)
	r.SetConfig("user.email", adaEmail)
	return r
}

// committable is a repository a commit can be made in: an identity, a.txt committed, b.txt staged, a.txt changed and
// not staged, u.txt untracked.
func committable(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	commitFileAs(r, "a.txt", "base a\n")
	r.WriteFile("b.txt", "staged b\n")
	literalAdd(t, r, "b.txt")
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("u.txt", "untracked\n")
	return r
}

// stagedOnly is a repository whose one change is the staged b.txt, with an identity.
func stagedOnly(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	r.WriteFile("b.txt", "staged b\n")
	literalAdd(t, r, "b.txt")
	return r
}

// commitCount is the number of commits HEAD holds, 0 on a branch with no commit.
func commitCount(r *gitrepo.Repo) int {
	res := r.Try("rev-list", "--count", "HEAD")
	if res.Err != nil {
		return 0
	}
	n := 0
	for _, c := range strings.TrimSpace(res.Stdout) {
		n = n*10 + int(c-'0')
	}
	return n
}

// lastMessage is the message of the newest commit as git stores it, without its final line break.
func lastMessage(r *gitrepo.Repo) string {
	return strings.TrimRight(r.Git("log", "-1", "--format=%B"), "\n")
}

// filesOfHead are the paths the newest commit changed.
func filesOfHead(r *gitrepo.Repo) []string {
	out := strings.Fields(r.Git("show", "--format=", "--name-only", "HEAD"))
	slices.Sort(out)
	return out
}

// commitSpies keep the Specs the view started git with for a commit.
type commitSpies struct {
	mu    sync.Mutex
	specs []gitexec.Spec
}

func (s *commitSpies) all() []gitexec.Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.specs)
}

func (s *commitSpies) count() int { return len(s.all()) }

// countCommits replaces the seam through which a commit starts git, to count the starts and keep the Specs; git still
// runs. Global, so no t.Parallel.
func countCommits(t *testing.T) *commitSpies {
	t.Helper()
	spies := &commitSpies{}
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		return old(ctx, s)
	}
	t.Cleanup(func() { commitRun = old })
	return spies
}

// stubCommit makes git answer a commit with a text no repository produces on demand; nothing is started.
func stubCommit(t *testing.T, res gitexec.Result, err error) *commitSpies {
	t.Helper()
	spies := &commitSpies{}
	old := commitRun
	commitRun = func(_ context.Context, s gitexec.Spec) (gitexec.Result, error) {
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
	return spies
}

// onChanges opens the repository writable on the Changes level, with a flow.
func onChanges(t *testing.T, r *gitrepo.Repo) *flow { return opensOnChanges(t, r) }

// formOpen opens the repository on the Changes level, presses N and returns the flow with the form open.
func formOpen(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	f := onChanges(t, r)
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the form (footer %q at %v)", text, level)
	}
	return f
}

// typed opens the form and types the message.
func typed(t *testing.T, r *gitrepo.Repo, message string) *flow {
	t.Helper()
	f := formOpen(t, r)
	f.typ(message)
	return f
}

// commits types a message, presses enter and returns the flow with the write ended: the result and the footer the
// view said when it took it (f.g.footer).
func committed(t *testing.T, r *gitrepo.Repo, message string) (*flow, GitOpResultMsg) {
	t.Helper()
	f := typed(t, r, message)
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	return f, f.result()
}

// short7 is the abbreviation of a commit the footer says: seven digits.
func short7(h string) string { return h[:7] }

// formValue is the text in the field of the open form.
func formValue(m Model) string {
	if m.commitForm == nil {
		return ""
	}
	return m.commitForm.input.Value()
}

// keptMessage is what the view keeps of what was typed: the field of the open form, or the draft.
func keptMessage(m Model) string {
	if m.commitForm != nil {
		return formValue(m)
	}
	return m.commitDraft
}

// tmpDirOf points the temporary directory of the process at an empty directory of the test and returns it: the message
// of a commit is written under it for the length of the command.
func tmpDirOf(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

// leftInTmp are the entries of the temporary directory a commit left behind.
func leftInTmp(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

// withUserConfig writes the user's global configuration ($HOME/.gitconfig of the isolated home) after the view was opened
// (opening isolates HOME): what `git config --global` writes.
func withUserConfig(t *testing.T, text string) {
	t.Helper()
	home := os.Getenv("HOME")
	if home == "" {
		t.Fatal("HOME is not isolated")
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitDeadline is the limit the Spec of a commit carries (H3 of the plan): a commit with no hook and no signature ends in
// milliseconds, so a minute is never reached in practice, and when it is the group is stopped.
const commitDeadline = time.Minute

// gitexecResultOf is what a failed commit leaves in the Result, and exitErrorOf the error of the command: the pair a stub
// answers with.
func gitexecResultOf(stderr string) gitexec.Result {
	return gitexec.Result{Stderr: stderr, ExitCode: 128}
}

func exitErrorOf(code int, detail string) error {
	return &gitexec.ExitError{Sub: "commit", Code: code, Detail: detail}
}

// captureLog collects what the log package prints until the test ends and returns a function that reads it: the cause of a
// failure goes to the journal, never to the footer.
func captureLog(t *testing.T) func() string {
	t.Helper()
	w := &lockedBuffer{}
	log.SetOutput(w)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return w.String
}

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
