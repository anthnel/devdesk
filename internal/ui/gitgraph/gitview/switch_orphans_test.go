package gitview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-27 (DEVDESK-929): a switch from a detached HEAD asks first when commits would be left on no branch,
// and only then. The contract these tests hold for the code to be written against:
//
//   - reader gains `unreachable func(ctx context.Context, repo, commit string) (gitread.Unreachable, error)`,
//     the production value is gitread.ReadUnreachable (TestTheProductionReaderHoldsTheUnreachableRead);
//   - the read is made ONCE in the Cmd that precedes the decision (a detached HEAD already reads before it
//     asks), for the commit HEAD is on, and once more in the Run right before git;
//   - a result with no commit left behind and a clean tree is no question at all: the write starts at once;
//   - a result with commits left behind, or a read that failed, opens the confirmation with the lines of
//     gitgraph.LeftBehind (or LeftBehindUnknown for a failed read) and gitgraph.KeepThemHint, which
//     replace the older line about the reflog; a tree with changes keeps its own lines before them;
//   - the Run reads again and, when what it finds is not what the user was told (none now where they were
//     told some is the only harmless difference), refuses with gitgraph.ReasonRepositoryChanged, Warn, and
//     starts no git.

// orphanRepo is a repository whose HEAD is detached with n commits no reference carries ("orphan 1", ...).
func orphanRepo(t *testing.T, n int) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.Git("checkout", "-q", "--detach", "HEAD")
	for i := 1; i <= n; i++ {
		r.CommitFile("orphan.txt", strings.Repeat("o", i)+"\n", "orphan "+string(rune('0'+i)))
	}
	return r
}

// shortOf is the hash as the view abbreviates it everywhere (shortHash: the header says `HEAD detached at <8 cells>`)
func shortOf(r *gitrepo.Repo) string { return r.Head()[:shortHashCells] }

// detachedSnapshot is what a refused or cancelled question must leave as it was; `snapshot` reads the branch
// HEAD names, which a detached HEAD does not have.
func detachedSnapshot(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(r.Git("status", "--porcelain=v2", "-z", "--untracked-files=all"))
	b.WriteString("\n" + r.Git("ls-files", "--stage") + "\n" + r.Head())
	for _, f := range []string{"orphan.txt", "README.md", "mine.txt"} {
		if data, err := readFile(r, f); err == nil {
			b.WriteString("\n" + f + "=" + data)
		}
	}
	return b.String()
}

func readFile(r *gitrepo.Repo, rel string) (string, error) {
	b, err := os.ReadFile(r.Path(rel))
	return string(b), err
}

func isDetached(r *gitrepo.Repo) bool { return r.Try("symbolic-ref", "-q", "HEAD").Err != nil }

// modalText is what the confirmation says, without its frame, its colours and its line breaks: the lines of
// the box with the border and the padding taken off, joined by one space.
func modalText(modal string) string {
	return strings.Join(strings.Fields(strings.Join(modalLines(modal), " ")), " ")
}

func modalLines(modal string) []string {
	var out []string
	for _, l := range strings.Split(stripANSI(modal), "\n") {
		if l = strings.Trim(l, " │┃┌┐└┘╭╮╰╯─"); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// stashAll stashes a change to a tracked file: the stash commit has HEAD for its parent.
func stashAll(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	r.WriteFile("README.md", "changed and stashed\n")
	env := append(r.Env(), "GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
		"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail)
	if res := r.TryWith(env, "stash", "push"); res.Err != nil {
		t.Fatalf("stash: %v\n%s", res.Err, res.Stderr)
	}
}

// refusedOrStopped says nothing was switched and the footer says sentence: whether the refusal came from the
// view before a write, or from the check or the Run of a write that was admitted.
func refusedOrStopped(t *testing.T, s switched, sentence string) {
	t.Helper()
	footer := s.after
	if s.f != nil {
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused {
			t.Fatalf("outcome %v (%q), want a refusal", res.Outcome, res.LogText())
		}
		footer = s.g.footer
	}
	if !strings.HasPrefix(footer, sentence) {
		t.Errorf("footer = %q, want %q", footer, sentence)
	}
}

// ---- criterion 1: the question says what would be left behind, and nothing changes before the yes

func TestASwitchFromADetachedHeadAsksWhichCommitsWouldBeLeftBehind(t *testing.T) {
	r := orphanRepo(t, 2)
	short := shortOf(r)
	before := detachedSnapshot(t, r)
	runs := countSwitches(t)

	s := pressEnterOn(t, openedWritable(t, r.Root), "main")
	if s.f != nil || s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	text := modalText(s.modal)
	for _, want := range []string{
		"2 commits are on no branch and will be left behind: " + short + " orphan 2",
		"To keep them, cancel and press N: it creates a branch at " + short + ".",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the question lacks %q:\n%s", want, text)
		}
	}
	for _, gone := range []string{"reflog", "could not tell"} {
		if strings.Contains(text, gone) {
			t.Errorf("the question holds %q:\n%s", gone, text)
		}
	}
	// the one key it promises is N (GG-28): no other "press"
	if n := strings.Count(text, "press "); n != 1 {
		t.Errorf("the question promises %d keys, want the one of the hint:\n%s", n, text)
	}
	// nothing changed to ask it
	if runs.Load() != 0 || len(s.g.reg.Snapshot()) != 0 || detachedSnapshot(t, r) != before || !isDetached(r) {
		t.Errorf("the repository or the registry changed while the question is open (%d switches)", runs.Load())
	}
	// the question fits a modal of 80 columns: the lines of text are wrapped at 68 cells
	for _, l := range modalLines(s.modal) {
		if w := ansi.StringWidth(l); w > 68 {
			t.Errorf("a line of %d cells in the question: %q", w, l)
		}
	}
}

func TestTheQuestionOfOneCommitSaysSo(t *testing.T) {
	r := orphanRepo(t, 1)
	s := pressEnterOn(t, openedWritable(t, r.Root), "main")
	if text := modalText(s.modal); !strings.Contains(text, "1 commit is on no branch and will be left behind: "+shortOf(r)+" orphan 1") {
		t.Errorf("one commit:\n%s", text)
	}
}

// ---- criterion 2: No and esc change nothing; the yes switches and the commits stay in the reflog

func TestNoAndEscChangeNothingAndYesSwitches(t *testing.T) {
	for name, key := range map[string]string{"No (Cancel has the focus)": "enter", "esc": "esc"} {
		t.Run(name, func(t *testing.T) {
			r := orphanRepo(t, 2)
			before := detachedSnapshot(t, r)
			tip := r.Head()
			runs := countSwitches(t)
			s := pressEnterOn(t, openedWritable(t, r.Root), "main")
			if s.m.switchConfirm == nil {
				t.Fatalf("no question (footer %q)", s.after)
			}
			m, cmd := press(t, s.m, key)
			m, f, busy := s.g.deliver(m, cmd)
			if m.switchConfirm != nil || f != nil || busy != nil {
				t.Fatalf("the question is still open or a write started (%v, %v)", f != nil, busy)
			}
			if runs.Load() != 0 || len(s.g.reg.Snapshot()) != 0 || detachedSnapshot(t, r) != before || !isDetached(r) || r.Head() != tip {
				t.Errorf("something changed (%d switches)", runs.Load())
			}
		})
	}
	t.Run("Switch", func(t *testing.T) {
		r := orphanRepo(t, 2)
		tip := r.Head()
		s := pressEnterOn(t, openedWritable(t, r.Root), "main").confirm(t)
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if got := head(r); got != "refs/heads/main" {
			t.Errorf("HEAD = %q", got)
		}
		if out := r.Try("cat-file", "-e", tip+"^{commit}"); out.Err != nil {
			t.Error("the commit is gone")
		}
	})
}

// ---- criterion 3: no question when something carries the commits

func TestADetachedHeadWhoseCommitsAreCarriedAsksNothing(t *testing.T) {
	for name, carry := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"a branch": func(t *testing.T, r *gitrepo.Repo) { r.Git("branch", "keep") },
		"a tag":    func(t *testing.T, r *gitrepo.Repo) { r.Git("tag", "keep") },
		"an annotated tag": func(t *testing.T, r *gitrepo.Repo) {
			env := append(r.Env(), "GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail)
			if res := r.TryWith(env, "tag", "-a", "-m", "keep", "keep"); res.Err != nil {
				t.Fatal(res.Err, res.Stderr)
			}
		},
		"a remote branch": func(t *testing.T, r *gitrepo.Repo) { r.Git("update-ref", "refs/remotes/origin/keep", r.Head()) },
		"a stash":         func(t *testing.T, r *gitrepo.Repo) { stashAll(t, r) },
	} {
		t.Run(name, func(t *testing.T) {
			r := orphanRepo(t, 2)
			carry(t, r)
			s := pressEnterOn(t, openedWritable(t, r.Root), "main")
			if s.modal != "" || s.m.switchConfirm != nil {
				t.Fatalf("a question although something carries the commits:\n%s", s.modal)
			}
			if _, res := s.finish(t); res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
			}
			if got := head(r); got != "refs/heads/main" {
				t.Errorf("HEAD = %q", got)
			}
		})
	}
	t.Run("a detached HEAD on a commit of main", func(t *testing.T) {
		r := gitrepo.Detached(t)
		s := pressEnterOn(t, openedWritable(t, r.Root), "main")
		if s.modal != "" {
			t.Fatalf("a question although main carries the commit:\n%s", s.modal)
		}
		if _, res := s.finish(t); res.Outcome != OutcomeDone || head(r) != "refs/heads/main" {
			t.Fatalf("outcome %v, HEAD %q", res.Outcome, head(r))
		}
	})
}

// A tree with changes asks about them, and says about the commits only what is true of them.
func TestTheQuestionOfATreeWithChangesSaysOnlyWhatIsTrueOfTheCommits(t *testing.T) {
	t.Run("carried: the changes alone", func(t *testing.T) {
		r := gitrepo.Detached(t)
		r.WriteFile("mine.txt", "mine\n")
		s := pressEnterOn(t, openedWritable(t, r.Root), "main")
		text := modalText(s.modal)
		if !strings.Contains(text, "Your local changes go with you: mine.txt") {
			t.Fatalf("no question about the changes:\n%s", text)
		}
		for _, gone := range []string{"left behind", "reflog", "could not tell", "To keep them"} {
			if strings.Contains(text, gone) {
				t.Errorf("the question holds %q:\n%s", gone, text)
			}
		}
	})
	t.Run("not carried: both", func(t *testing.T) {
		r := orphanRepo(t, 2)
		r.WriteFile("mine.txt", "mine\n")
		s := pressEnterOn(t, openedWritable(t, r.Root), "main")
		text := modalText(s.modal)
		for _, want := range []string{
			"Your local changes go with you: mine.txt",
			"2 commits are on no branch and will be left behind: " + shortOf(r) + " orphan 2",
			"To keep them, cancel and press N: it creates a branch at " + shortOf(r) + ".",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the question lacks %q:\n%s", want, text)
			}
		}
		if i, j := strings.Index(text, "Your local changes"), strings.Index(text, "left behind"); i < 0 || j < i {
			t.Errorf("the changes come first, then the commits:\n%s", text)
		}
	})
}

// An attached HEAD is never asked about commits: the read is not made, and costs nothing.
func TestAnAttachedHeadReadsNothingAboutCommitsLeftBehind(t *testing.T) {
	for name, setup := range map[string]func(r *gitrepo.Repo){
		"a clean tree":        func(r *gitrepo.Repo) {},
		"a tree with changes": func(r *gitrepo.Repo) { r.WriteFile("scratch.txt", "mine\n") },
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			branchWithFile(r, "feat", "feat.txt", "x\n")
			setup(r)
			m := openedWritable(t, r.Root)
			subs, _ := observedBy(t, func() { pressEnterOn(t, m, "feat") })
			for _, banned := range []string{"rev-list", "stash list"} {
				if slices.Contains(subs, banned) {
					t.Errorf("an attached HEAD ran %s: %q", banned, subs)
				}
			}
		})
	}
}

// ---- a read that failed: the question is generic, never a guessed zero

func unreachableFails(rd *reader) {
	rd.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
		return gitread.Unreachable{}, errors.New("the read failed")
	}
}

func TestAReadThatFailedAsksTheGenericQuestionAndNeverGuessesZero(t *testing.T) {
	// the commit is carried by main: the answer would have been "no question", which is what a failed read must not say
	r := gitrepo.Detached(t)
	short := shortOf(r)
	s := pressEnterOn(t, openedTweaked(t, r.Root, unreachableFails), "main")
	if s.f != nil || s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	text := modalText(s.modal)
	if !strings.Contains(text, gitgraph.LeftBehindUnknown(short)) {
		t.Errorf("not the generic question:\n%s", text)
	}
	for _, gone := range []string{"commits are on no branch", "commit is on no branch", "To keep them", "0 commit"} {
		if strings.Contains(text, gone) {
			t.Errorf("the generic question holds %q:\n%s", gone, text)
		}
	}
	// the user was told; the Run reads again, fails again and the switch they confirmed goes on
	s = s.confirm(t)
	if _, res := s.finish(t); res.Outcome != OutcomeDone || head(r) != "refs/heads/main" {
		t.Errorf("outcome %v, HEAD %q", res.Outcome, head(r))
	}
}

// A symbolic reference under a namespace that leads to HEAD is followed by git when it walks the branches, so it
// "carries" the commits made on the detached HEAD (a plain rev-list says none is left behind) while only the
// reflog holds them. The read refuses such a repository, so the question is the generic one and never "no
// question".
func TestASymbolicReferenceToHeadMakesTheQuestionGenericNeverNone(t *testing.T) {
	for _, rel := range []string{"refs/heads/y", "refs/remotes/o/x"} {
		t.Run(rel, func(t *testing.T) {
			r := orphanRepo(t, 2)
			short := shortOf(r)
			path := r.Path(".git", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("ref: HEAD\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := r.Git("rev-list", "--count", "HEAD", "--not", "--branches", "--tags", "--remotes"); strings.TrimSpace(got) != "0" {
				t.Fatalf("the control is not fooled: %q", got)
			}
			s := pressEnterOn(t, openedWritable(t, r.Root), "main")
			if s.f != nil || s.m.switchConfirm == nil {
				t.Fatalf("no question although the commits are only in the reflog (footer %q)", s.after)
			}
			text := modalText(s.modal)
			if !strings.Contains(text, gitgraph.LeftBehindUnknown(short)) {
				t.Errorf("not the generic question:\n%s", text)
			}
			if strings.Contains(text, "commits are on no branch") {
				t.Errorf("the question claims a count it could not read:\n%s", text)
			}
		})
	}
}

// The Run reads the commits again and cannot: the user was told commits are left behind, the repository did not
// necessarily change, so the sentence is the check's (`check-failed`, Error, the cause in the log) and not
// `Repository changed since it was displayed`. Nothing starts.
func TestARereadThatFailsInTheRunIsACheckThatFailedNotAChangedRepository(t *testing.T) {
	r := orphanRepo(t, 2)
	runs := countSwitches(t)
	var calls atomic.Int32
	flaky := func(rd *reader) {
		rd.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
			if calls.Add(1) == 1 {
				return gitread.Unreachable{Count: 2, Subject: "orphan 2"}, nil
			}
			return gitread.Unreachable{}, errors.New("a broken reference: token-in-the-cause")
		}
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	s := pressEnterOn(t, openedTweaked(t, r.Root, flaky), "main")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	s = s.confirm(t)
	if s.f == nil {
		t.Fatalf("the switch did not start (footer %q)", s.after)
	}
	_, res := s.finish(t)
	if res.Outcome != OutcomeRefused {
		t.Fatalf("outcome %v (%q), want a refusal", res.Outcome, res.LogText())
	}
	if !strings.HasPrefix(s.g.footer, gitgraph.ReasonCheckFailed.Text) || strings.HasPrefix(s.g.footer, gitgraph.ReasonRepositoryChanged.Text) {
		t.Errorf("footer = %q, want %q", s.g.footer, gitgraph.ReasonCheckFailed.Text)
	}
	if runs.Load() != 0 || !isDetached(r) {
		t.Errorf("git started or HEAD moved (%d switches)", runs.Load())
	}
	if out := buf.String(); !strings.Contains(out, "ERROR [ui/gitgraph]") || !strings.Contains(out, "token-in-the-cause") {
		t.Errorf("the cause is not in the log: %q", out)
	}
}

// A read of the question that fails leaves a line in the log, as every failed read does, and the question stays
// the generic one.
func TestAReadOfTheQuestionThatFailsIsInTheLog(t *testing.T) {
	r := gitrepo.Detached(t)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	failing := func(rd *reader) {
		rd.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
			return gitread.Unreachable{}, errors.New("the stash list was cut \x1b[31m")
		}
	}
	s := pressEnterOn(t, openedTweaked(t, r.Root, failing), "main")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	out := buf.String()
	if !strings.Contains(out, "ERROR [ui/gitgraph]") || !strings.Contains(out, "the stash list was cut") {
		t.Errorf("the failure is not in the log: %q", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("an escape sequence reached the log: %q", out)
	}
	if !strings.Contains(modalText(s.modal), gitgraph.LeftBehindUnknown(shortOf(r))) {
		t.Errorf("the question is not the generic one")
	}
}

// ---- the cap

func TestAMoreThanTheCapCountSaysMoreThan1000(t *testing.T) {
	r := gitrepo.Detached(t)
	short := shortOf(r)
	capped := func(rd *reader) {
		rd.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
			return gitread.Unreachable{Count: gitread.MaxUnreachable, Capped: true, Subject: "the tip"}, nil
		}
	}
	s := pressEnterOn(t, openedTweaked(t, r.Root, capped), "main")
	if text := modalText(s.modal); !strings.Contains(text, "More than 1000 commits are on no branch and will be left behind: "+short+" the tip") {
		t.Fatalf("the capped question:\n%s", text)
	}
	s = s.confirm(t)
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Errorf("outcome %v (%q)", res.Outcome, res.LogText())
	}
}

// ---- a hostile subject never reaches the terminal as anything but text

func TestAHostileSubjectOfTheCommitIsDrawableAndMasked(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("checkout", "-q", "--detach", "HEAD")
	r.CommitFile("orphan.txt", "x\n", "evil \x1b[31mred\x1b[0m \x1b]0;PWNED\x07 \u202e https://user:hunter2@example.com/x?token=sekret99")
	s := pressEnterOn(t, openedWritable(t, r.Root), "main")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	raw := screen(s.m)
	for _, bad := range []string{"\x1b[31m", "\x1b]0;", "\x07", "\u202e", "hunter2", "sekret99"} {
		if strings.Contains(raw, bad) {
			t.Errorf("%q reaches the terminal", bad)
		}
	}
	if text := modalText(s.modal); !strings.Contains(text, "1 commit is on no branch and will be left behind: "+shortOf(r)+" evil") {
		t.Errorf("the sentence is lost:\n%s", text)
	}
}

// ---- the repository moved after the question

func TestTheQuestionIsNotTheAnswerWhenHeadMovedAfterIt(t *testing.T) {
	setup := func(t *testing.T) (*gitrepo.Repo, switched) {
		t.Helper()
		r := orphanRepo(t, 2)
		s := pressEnterOn(t, openedWritable(t, r.Root), "main")
		if s.m.switchConfirm == nil {
			t.Fatalf("no question (footer %q)", s.after)
		}
		r.CommitFile("orphan.txt", "a third\n", "orphan 3")
		return r, s
	}
	for name, view := range map[string]func(t *testing.T, m Model) Model{
		"the view still shows the old HEAD":  func(t *testing.T, m Model) Model { return m },
		"the view read the repository again": refreshed,
	} {
		t.Run(name, func(t *testing.T) {
			r, s := setup(t)
			runs := countSwitches(t)
			s.m = view(t, s.m)
			tip := r.Head()
			s = s.confirm(t)
			refusedOrStopped(t, s, gitgraph.ReasonRepositoryChanged.Text)
			if runs.Load() != 0 || !isDetached(r) || r.Head() != tip {
				t.Errorf("git started or HEAD moved (%d switches)", runs.Load())
			}
		})
	}
}

// What the user was told is what is true when the switch starts: a reference that carried the commits and was
// deleted after the question (a tree with changes asked, and said nothing of commits) makes the Run refuse.
func TestAReferenceDeletedAfterTheQuestionRefusesTheSwitch(t *testing.T) {
	r := orphanRepo(t, 1)
	r.Git("branch", "keep")
	r.WriteFile("mine.txt", "mine\n")
	before := detachedSnapshot(t, r)
	runs := countSwitches(t)
	s := pressEnterOn(t, openedWritable(t, r.Root), "main")
	text := modalText(s.modal)
	if s.m.switchConfirm == nil || strings.Contains(text, "left behind") {
		t.Fatalf("the first question: %q (footer %q)", text, s.after)
	}
	r.Git("branch", "-D", "keep")
	s = s.confirm(t)
	refusedOrStopped(t, s, gitgraph.ReasonRepositoryChanged.Text)
	if runs.Load() != 0 || !isDetached(r) || detachedSnapshot(t, r) != before {
		t.Errorf("git started or the repository changed (%d switches)", runs.Load())
	}
}

// The same for a switch that started at once: nothing was asked because nothing was left behind, and what the Run
// reads before git says otherwise.
func TestACommitLeftOnNoBranchBetweenTheReadAndTheRunRefusesTheSwitch(t *testing.T) {
	r := gitrepo.Detached(t)
	runs := countSwitches(t)
	var calls atomic.Int32
	late := func(rd *reader) {
		rd.unreachable = func(context.Context, string, string) (gitread.Unreachable, error) {
			if calls.Add(1) == 1 {
				return gitread.Unreachable{}, nil
			}
			return gitread.Unreachable{Count: 2, Subject: "late"}, nil
		}
	}
	s := pressEnterOn(t, openedTweaked(t, r.Root, late), "main")
	if s.modal != "" || s.f == nil {
		t.Fatalf("the switch did not start at once (footer %q)", s.after)
	}
	refusedOrStopped(t, s, gitgraph.ReasonRepositoryChanged.Text)
	if runs.Load() != 0 || !isDetached(r) {
		t.Errorf("git started or HEAD moved (%d switches)", runs.Load())
	}
	if n := calls.Load(); n < 2 {
		t.Errorf("the Run did not read again: %d reads", n)
	}
}

// ---- a linked work tree shares the references and has a HEAD of its own

func TestTheQuestionInALinkedWorkTree(t *testing.T) {
	t.Run("commits only this tree has", func(t *testing.T) {
		w := gitrepo.Worktree(t)
		w.Main.Git("branch", "spare")
		w.Git("checkout", "-q", "--detach", "HEAD")
		w.CommitFile("linked.txt", "x\n", "only in the linked tree")
		s := pressEnterOn(t, openedWritable(t, w.Root), "spare")
		if text := modalText(s.modal); !strings.Contains(text, "1 commit is on no branch and will be left behind: "+shortOf(w)+" only in the linked tree") {
			t.Fatalf("the question:\n%s (footer %q)", text, s.after)
		}
	})
	t.Run("the main tree's detached HEAD carries nothing", func(t *testing.T) {
		w := gitrepo.Worktree(t)
		w.Main.Git("branch", "spare")
		w.Git("checkout", "-q", "--detach", "HEAD")
		tip := w.CommitFile("linked.txt", "x\n", "only in the linked tree")
		w.Main.Git("checkout", "-q", "--detach", tip)
		s := pressEnterOn(t, openedWritable(t, w.Root), "spare")
		if s.m.switchConfirm == nil {
			t.Fatalf("no question although only a detached HEAD holds the commit (footer %q)", s.after)
		}
	})
	t.Run("a branch of the shared namespace carries them", func(t *testing.T) {
		w := gitrepo.Worktree(t)
		w.Main.Git("branch", "spare")
		w.Git("checkout", "-q", "--detach", "HEAD") // the commit of branch feature
		s := pressEnterOn(t, openedWritable(t, w.Root), "spare")
		if s.modal != "" || s.f == nil {
			t.Fatalf("a question although feature carries the commit:\n%s", s.modal)
		}
	})
}

// ---- what it costs

// observedBy runs f and returns the subcommands of the git commands the reads started during it, and how many
// processes the commands of GG-27's read started.
func observedBy(t *testing.T, f func()) (subs []string, orphanProcesses int) {
	t.Helper()
	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	defer stop()
	f()
	stop()
	for _, e := range events {
		if !e.Done {
			continue
		}
		subs = append(subs, e.Sub)
		if slices.Contains([]string{"rev-list", "stash list", "log", "for-each-ref"}, e.Sub) {
			orphanProcesses += e.Processes
		}
	}
	return subs, orphanProcesses
}

// The read is `stash list`, the symbolic references (a `for-each-ref`) and `rev-list` (six processes) and, only
// when something is left behind, the subject (two more): the whole overhead of a detached HEAD, and nothing for an attached one.
func TestWhatTheReadOfTheCommitsLeftBehindCostsInProcesses(t *testing.T) {
	count := func(t *testing.T, r *gitrepo.Repo) (subs []string, n int) {
		t.Helper()
		m := openedWritable(t, r.Root)
		return observedBy(t, func() { pressEnterOn(t, m, "main") })
	}
	t.Run("carried", func(t *testing.T) {
		subs, n := count(t, gitrepo.Detached(t))
		if n != 6 || slices.Index(subs, "rev-list") < 0 || slices.Index(subs, "stash list") < 0 || slices.Index(subs, "for-each-ref") < 0 || slices.Contains(subs, "log") {
			t.Errorf("commands %q, %d processes, want stash list, for-each-ref and rev-list, 6", subs, n)
		}
	})
	t.Run("left behind", func(t *testing.T) {
		subs, n := count(t, orphanRepo(t, 2))
		if n != 8 || !slices.Contains(subs, "log") {
			t.Errorf("commands %q, %d processes, want stash list, for-each-ref, rev-list and log, 8", subs, n)
		}
	})
	t.Run("read once before the question", func(t *testing.T) {
		subs, _ := count(t, orphanRepo(t, 2))
		for _, sub := range []string{"rev-list", "stash list"} {
			if got := strings.Count(strings.Join(subs, "|"), sub); got != 1 {
				t.Errorf("%s ran %d times before the question: %q", sub, got, subs)
			}
		}
	})
}

func TestTheProductionReaderHoldsTheUnreachableRead(t *testing.T) {
	if gitReads.unreachable == nil {
		t.Fatal("the production reader has no read of the commits left on no branch: a nil read would pass for no commit left")
	}
}

// ---- the help (Rule 114) and the documentation say when a detached HEAD asks

func switchingSection(t *testing.T) string {
	t.Helper()
	for _, s := range opened(t, newRepo(t).Root).GetHelpContent().Sections {
		if s.Title == "Switching branches" {
			return s.Body
		}
	}
	t.Fatal("the help has no `Switching branches` section")
	return ""
}

// The keys the help cites are checked by TestTheHelpOfEveryLevelIsTheTableAndOnlyKeysTheViewActsOn; this holds the
// words: a detached HEAD no longer asks every time, and says how to keep the commits without promising a key.
func TestTheHelpSaysWhenADetachedHeadAsks(t *testing.T) {
	body := switchingSection(t)
	for _, want := range []string{
		"on no branch",
		"stash",
		"create a branch at",
		"could not tell",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the help of the switch lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "A detached HEAD asks too") {
		t.Error("the help still says a detached HEAD always asks")
	}
}

func TestTheDocumentationSaysWhatTheDetachedQuestionSays(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, want := range []string{
		"commits are on no branch and will be left behind",
		"To keep them, cancel and press N: it creates a branch at",
		"could not tell whether commits would be left on no branch",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the user page lacks %q", want)
		}
	}
	// the generic line the page used to quote is gone with the story that counts the commits
	if strings.Contains(page, "commits that are on no branch can only be found again in the reflog") {
		t.Error("the user page still quotes the generic question about the reflog")
	}
	arch := readDoc(t, "../../../../docs/architecture/git-graph.md")
	if strings.Contains(arch, "It is generic until GG-27") {
		t.Error("the architecture note still says the question is generic until GG-27")
	}
}
