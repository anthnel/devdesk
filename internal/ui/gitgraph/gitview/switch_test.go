package gitview

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-26a: enter on a local branch of the Branches level, on real repositories and the real git. The key is
// pressed in the view, the router's part is the rig's, and what is asserted is read from the repository, the
// registry and the footer: a switch that is refused must leave every byte of the work tree and the index as it
// was.

// onBranches puts the view on the Branches level with the cursor on the named reference.
func onBranches(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = onLevel(t, m, keymap.GitBranches)
	m.branches.SetCursor(indexOfRef(m, name))
	if row, ok := m.branches.Selected(); !ok || row.Ref.Name != name {
		t.Fatalf("the cursor is not on %q", name)
	}
	return m
}

// deliver runs the Cmd a key returned the way the runtime does for what the view's own Cmds answer: the
// answers of the switch are fed back, the start of a run is admitted by the registry, and the rest (the timers of
// the footer) is left alone so that the footer can be read.
func (g *rig) deliver(m Model, cmd tea.Cmd) (Model, *inflight, tea.Msg) {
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
			case switchReadMsg, switchPickedMsg, switchCancelledMsg:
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

// switched is what pressing enter on a branch (and, when the key asks, Switch) came to.
type switched struct {
	m     Model
	g     *rig
	f     *inflight
	busy  tea.Msg
	modal string // the confirmation as it was drawn, empty when none opened
	after string // the footer right after the last key
	level components.Level
}

// pressEnterOn presses enter on the branch. A confirmation is left open (then f is nil); see confirm.
func pressEnterOn(t *testing.T, m Model, name string) switched {
	t.Helper()
	m = onBranches(t, m, name)
	g := newRig(t)
	m, cmd := press(t, m, "enter")
	s := switched{g: g}
	s.m, s.f, s.busy = g.deliver(m, cmd)
	if s.m.switchConfirm != nil {
		s.modal = stripANSI(screen(s.m))
	}
	s.after, s.level = footerNow(s.m), s.m.footer.Level()
	return s
}

// confirm picks Switch in an open confirmation: the focus is on Cancel, so left moves to Switch.
func (s switched) confirm(t *testing.T) switched {
	t.Helper()
	if s.m.switchConfirm == nil {
		t.Fatalf("no confirmation is open (footer %q)", s.after)
	}
	m, _ := press(t, s.m, "left")
	m, cmd := press(t, m, "enter")
	s.m, s.f, s.busy = s.g.deliver(m, cmd)
	s.modal = ""
	s.after, s.level = footerNow(s.m), s.m.footer.Level()
	return s
}

func (s switched) finish(t *testing.T) (Model, GitOpResultMsg) {
	t.Helper()
	if s.f == nil {
		t.Fatalf("nothing started (footer %q)", s.after)
	}
	return s.f.finish(s.m)
}

// refused asserts that nothing started and the footer says sentence at level.
func (s switched) refused(t *testing.T, sentence string, level components.Level) {
	t.Helper()
	if s.f != nil || s.busy != nil {
		t.Fatalf("a write started: footer %q", s.after)
	}
	if !strings.HasPrefix(s.after, sentence) || s.level != level {
		t.Errorf("footer = %q at %v, want %q at %v", s.after, s.level, sentence, level)
	}
	if runs := s.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
}

// branchWithFile makes a branch with one more commit than main: file on it holds content.
func branchWithFile(r *gitrepo.Repo, branch, file, content string) string {
	r.Git("switch", "-q", "--create", branch)
	tip := r.CommitFile(file, content, "on "+branch)
	r.Git("switch", "-q", "main")
	return tip
}

func head(r *gitrepo.Repo) string { return r.Git("symbolic-ref", "HEAD") }

func read(t *testing.T, r *gitrepo.Repo, rel string) string {
	t.Helper()
	b, err := os.ReadFile(r.Path(rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What the repository holds that a refused switch must not change: the status in full, the index and the bytes
// of every file of the work tree.
func snapshot(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(r.Git("status", "--porcelain=v2", "-z", "--untracked-files=all"))
	b.WriteString("\n" + r.Git("ls-files", "--stage"))
	b.WriteString("\n" + head(r))
	entries := strings.Split(r.Git("ls-files", "-z", "--cached", "--others", "--ignored", "--exclude-standard"), "\x00")
	for _, e := range entries {
		if e == "" {
			continue
		}
		if data, err := os.ReadFile(r.Path(e)); err == nil {
			b.WriteString("\n" + e + "=" + string(data))
		}
	}
	return b.String()
}

// T1: a clean repository switches at once, with no question, and the graph, the status and the references
// are read again.
func TestEnterSwitchesACleanRepositoryAtOnce(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "feat.txt", "feat\n")
	m := openedWritable(t, r.Root)

	s := pressEnterOn(t, m, "feat")
	if s.modal != "" {
		t.Fatalf("a clean tree asked first:\n%s", s.modal)
	}
	if s.m.status().Text != "Switching to feat..." {
		t.Errorf("while it runs the footer says %q", s.m.status().Text)
	}
	m, res := s.finish(t)
	if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" || s.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, s.g.footer, s.g.level, res.LogText())
	}
	if got := head(r); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q", got)
	}
	if m.facts.Head.Branch != "feat" {
		t.Errorf("the view still shows %q as the branch", m.facts.Head.Branch)
	}
	if got := read(t, r, "feat.txt"); got != "feat\n" {
		t.Errorf("the work tree does not hold the branch: %q", got)
	}
	var current string
	for _, row := range m.branches.Items() {
		if row.Ref.Current {
			current = row.Ref.Name
		}
	}
	if current != "feat" {
		t.Errorf("the references were not read again: the current branch is %q", current)
	}
	if hasFile := func() bool {
		for _, row := range m.graph.Items() {
			if strings.Contains(row.Commit.Subject, "on feat") {
				return true
			}
		}
		return false
	}(); !hasFile {
		t.Error("the graph was not read again")
	}
}

// T2: a branch named like a modified file never restores the file. The file is tracked on main and modified in
// the work tree; the branch of the same name either holds the same blob (the switch goes, the file keeps its
// modification: the content is compared before and after) or another (the switch is refused, nothing changes).
func TestABranchNamedLikeAModifiedFileNeverRestoresIt(t *testing.T) {
	for _, tc := range []struct {
		branch, file string
		differs      bool
	}{
		{"README", "README", false},
		{"README", "README", true},
		{"src", "src/a.txt", false},
		{"src", "src/a.txt", true},
	} {
		t.Run(tc.branch+map[bool]string{false: "/same blob", true: "/another blob"}[tc.differs], func(t *testing.T) {
			r := gitrepo.New(t)
			r.CommitFile("README", "base\n", "add README")
			if tc.differs {
				r.Git("switch", "-q", "--create", tc.branch)
				r.CommitFile(tc.file, "the branch's own content\n", "the branch edits it")
				r.Git("switch", "-q", "main")
			} else {
				r.Git("branch", tc.branch)
			}
			const local = "the content before the switch\nand a local modification\n"
			r.WriteFile(tc.file, local)
			before := snapshot(t, r)
			m := openedWritable(t, r.Root)

			s := pressEnterOn(t, m, tc.branch)
			if tc.differs {
				s.refused(t, "Local changes would be overwritten by switching to "+tc.branch+": "+tc.file, components.LevelWarning)
				if after := snapshot(t, r); after != before {
					t.Errorf("a refused switch changed the repository:\n%s\n---\n%s", before, after)
				}
				if got := read(t, r, tc.file); got != local {
					t.Errorf("the file changed: %q", got)
				}
				return
			}
			// the branches agree on the file: it goes along, after a confirmation that names it
			if !strings.Contains(s.modal, "Your local changes go with you: "+tc.file) {
				t.Fatalf("the confirmation does not name the file (footer %q):\n%s", s.after, s.modal)
			}
			s = s.confirm(t)
			if _, res := s.finish(t); res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v: %q", res.Outcome, res.LogText())
			}
			if got := head(r); got != "refs/heads/"+tc.branch {
				t.Errorf("HEAD = %q", got)
			}
			if got := read(t, r, tc.file); got != local {
				t.Errorf("the file was restored or changed: %q", got)
			}
		})
	}
}

// countSwitches counts the starts of git by the switch: a refusal made before git is asked starts none.
func countSwitches(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	old := switchRun
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		n.Add(1)
		return old(ctx, s)
	}
	t.Cleanup(func() { switchRun = old })
	return &n
}

// T3: a changed file that the two branches differ on is refused before git is asked: staged, not staged, not
// tracked, a directory that is the other branch's file, a file that is its directory. Every byte of the
// repository is as it was and git was never started.
func TestASwitchThatWouldOverwriteAChangedFileIsRefusedAndChangesNothing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		branch   func(r *gitrepo.Repo)
		local    func(r *gitrepo.Repo)
		sentence string
	}{
		{"a staged file",
			func(r *gitrepo.Repo) { r.CommitFile("src/a.txt", "the branch\n", "edit") },
			func(r *gitrepo.Repo) { r.WriteFile("src/a.txt", "staged here\n"); r.Git("add", "--", "src/a.txt") },
			"src/a.txt"},
		{"a file not staged",
			func(r *gitrepo.Repo) { r.CommitFile("src/a.txt", "the branch\n", "edit") },
			func(r *gitrepo.Repo) { r.WriteFile("src/a.txt", "edited here\n") },
			"src/a.txt"},
		{"a file git does not track that the branch adds",
			func(r *gitrepo.Repo) { r.CommitFile("new.txt", "the branch\n", "add") },
			func(r *gitrepo.Repo) { r.WriteFile("new.txt", "mine\n") },
			"new.txt"},
		{"a directory of untracked files where the branch has a file under it",
			func(r *gitrepo.Repo) { r.CommitFile("docs/guide.md", "the branch\n", "add") },
			func(r *gitrepo.Repo) {
				r.WriteFile("docs/notes.md", "mine\n")
				r.WriteFile("docs/guide.md", "mine too\n")
			},
			"docs/"},
		{"an untracked file where the branch has a directory",
			func(r *gitrepo.Repo) { r.CommitFile("tool/main.go", "package main\n", "add") },
			func(r *gitrepo.Repo) { r.WriteFile("tool", "a file called like the directory\n") },
			"tool"},
		{"a modified file the branch replaced with a directory",
			func(r *gitrepo.Repo) {
				r.Git("rm", "-q", "README.md")
				r.CommitFile("README.md/inner.txt", "x\n", "turn it into a directory")
			},
			func(r *gitrepo.Repo) { r.WriteFile("README.md", "edited\n") },
			"README.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gitrepo.New(t)
			r.Git("switch", "-q", "--create", "feat")
			tc.branch(r)
			r.Git("switch", "-q", "main")
			tc.local(r)
			before := snapshot(t, r)
			runs := countSwitches(t)
			m := openedWritable(t, r.Root)

			s := pressEnterOn(t, m, "feat")
			s.refused(t, "Local changes would be overwritten by switching to feat: "+tc.sentence, components.LevelWarning)
			if after := snapshot(t, r); after != before {
				t.Errorf("a refused switch changed the repository:\n%s\n---\n%s", before, after)
			}
			if runs.Load() != 0 {
				t.Error("git was started for a switch that was refused")
			}
			if s.m.switchConfirm != nil {
				t.Error("a confirmation opened for a refusal")
			}
		})
	}
}

// T4: changes the branches do not differ on go along, after a confirmation that names them; Cancel and esc do
// nothing; Switch moves HEAD and leaves the changes as they were.
func TestChangesThatGoAlongAreNamedAndKept(t *testing.T) {
	setup := func(t *testing.T) (*gitrepo.Repo, Model) {
		t.Helper()
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "feat.txt", "feat\n")
		r.WriteFile("src/a.txt", "edited here\n")
		r.WriteFile("scratch.txt", "untracked\n")
		return r, openedWritable(t, r.Root)
	}
	t.Run("Cancel and esc do nothing", func(t *testing.T) {
		r, m := setup(t)
		before := snapshot(t, r)
		runs := countSwitches(t)
		s := pressEnterOn(t, m, "feat")
		for _, want := range []string{"Switch to feat?", "Your local changes go with you: src/a.txt, scratch.txt", "None of them differs between the two branches."} {
			if !strings.Contains(s.modal, want) {
				t.Errorf("the confirmation does not say %q:\n%s", want, s.modal)
			}
		}
		if got, want := s.m.switchConfirm.modal.Focus(), len(s.m.switchConfirm.modal.Choices()); got != want {
			t.Errorf("the focus is on button %d, want Cancel (%d)", got, want)
		}
		if !s.m.InEditMode() {
			t.Error("the confirmation does not hold the keyboard")
		}
		// enter on the focused Cancel
		m1, cmd := press(t, s.m, "enter")
		m1, f, _ := s.g.deliver(m1, cmd)
		if f != nil || m1.switchConfirm != nil {
			t.Error("Cancel started a write or left the confirmation open")
		}
		// esc
		m2, cmd := press(t, s.m, "esc")
		m2, f, _ = s.g.deliver(m2, cmd)
		if f != nil || m2.switchConfirm != nil {
			t.Error("esc started a write or left the confirmation open")
		}
		if after := snapshot(t, r); after != before || runs.Load() != 0 {
			t.Error("a cancelled switch changed the repository")
		}
	})
	t.Run("Switch moves HEAD and keeps the changes", func(t *testing.T) {
		r, m := setup(t)
		s := pressEnterOn(t, m, "feat").confirm(t)
		m, res := s.finish(t)
		if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" {
			t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
		}
		if got := head(r); got != "refs/heads/feat" {
			t.Errorf("HEAD = %q", got)
		}
		if got := read(t, r, "src/a.txt"); got != "edited here\n" {
			t.Errorf("the modified file changed: %q", got)
		}
		if got := read(t, r, "scratch.txt"); got != "untracked\n" {
			t.Errorf("the untracked file changed: %q", got)
		}
		if !m.dirty() {
			t.Error("the changes are not in the status read again")
		}
	})
}

// T5: an ignored file the other branch tracks is never replaced: git refuses (--no-overwrite-ignore), the view
// says what git said as the registry says it, and the file is as it was. Plain git replaces it (the control).
func TestAnIgnoredFileTheOtherBranchTracksIsNeverReplaced(t *testing.T) {
	build := func() *gitrepo.Repo {
		r := gitrepo.New(t)
		r.Git("switch", "-q", "--create", "feat")
		r.CommitFile("ign", "tracked on feat\n", "track ign")
		r.Git("switch", "-q", "main")
		r.WriteFile(".git/info/exclude", "ign\n")
		r.WriteFile("ign", "mine, ignored\n")
		return r
	}
	control := build()
	if out := control.Try("switch", "-q", "feat"); out.Err != nil || read(t, control, "ign") != "tracked on feat\n" {
		t.Fatalf("control: plain git did not replace the ignored file (%v, %q)", out.Err, read(t, control, "ign"))
	}

	r := build()
	before := snapshot(t, r)
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.modal != "" || s.f == nil {
		t.Fatalf("the ignored file is no change of the status: the switch starts at once (footer %q)", s.after)
	}
	_, res := s.finish(t)
	if res.Outcome != OutcomeRefused || s.g.footer != "Local changes would be overwritten by switching to feat: ign" || s.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, s.g.footer, s.g.level, res.LogText())
	}
	if after := snapshot(t, r); after != before {
		t.Errorf("a refused switch changed the repository:\n%s\n---\n%s", before, after)
	}
}

// T6: a name is literal. A branch called -x is switched to and no option is given; HEAD and - are greyed; a tag
// of the same name as the branch never wins.
func TestABranchNameIsLiteral(t *testing.T) {
	t.Run("a leading dash", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "tmp", "x.txt", "x\n")
		r.Git("update-ref", "refs/heads/-x", r.Git("rev-parse", "tmp"))
		var spec gitexec.Spec
		old := switchRun
		switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) { spec = s; return old(ctx, s) }
		t.Cleanup(func() { switchRun = old })
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "-x")
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if got := head(r); got != "refs/heads/-x" {
			t.Errorf("HEAD = %q", got)
		}
		if spec.Sub != "switch" || spec.Profile != gitexec.WriteLocal || len(spec.Revs) != 1 || spec.Revs[0] != "-x" || len(spec.Paths) != 0 ||
			strings.Join(spec.Opts, " ") != "--no-guess --no-overwrite-ignore" || spec.Timeout != 5*time.Minute {
			t.Errorf("the command is %+v", spec)
		}
	})
	t.Run("names the executor cannot take literally are greyed", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("update-ref", "refs/heads/HEAD", r.Head())
		r.Git("update-ref", "refs/heads/-", r.Head())
		m := openedWritable(t, r.Root)
		for _, name := range []string{"HEAD", "-"} {
			m = onBranches(t, m, name)
			if got := reasonOf(m, "enter"); got != gitgraph.ReasonBranchNameUnsafe.Text {
				t.Errorf("%q: enter says %q", name, got)
			}
			s := pressEnterOn(t, m, name)
			s.refused(t, gitgraph.ReasonBranchNameUnsafe.Text, components.LevelWarning)
		}
	})
	t.Run("a tag of the name does not win", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "feat.txt", "on the branch\n")
		r.Git("tag", "feat", "main~1")
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "feat")
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if got := head(r); got != "refs/heads/feat" || read(t, r, "feat.txt") != "on the branch\n" {
			t.Errorf("HEAD = %q: the tag won", got)
		}
	})
}

// T7: a remote branch is not switched to by enter (the story that tracks one is not delivered), and the view
// never builds a switch that guesses.
func TestEnterOnARemoteBranchIsGreyedAndCreatesNothing(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Remotes["origin"].Git("branch", "newbranch", "main")
	r.Git("fetch", "-q", "origin")
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "origin/newbranch")
	if got := reasonOf(m, "enter"); got != reasonNotYet.Text {
		t.Errorf("enter on a remote branch says %q", got)
	}
	s := pressEnterOn(t, m, "origin/newbranch")
	s.refused(t, reasonNotYet.Text, components.LevelWarning)
	if branchExists(r, "newbranch") {
		t.Error("a local branch was created")
	}
}

// T8: the refusals the view knows before it asks git, and the two it learns right before.
func TestTheRefusalsOfASwitchAreSaidAndStartNothing(t *testing.T) {
	t.Run("the current branch", func(t *testing.T) {
		r := gitrepo.New(t)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "main")
		s.refused(t, "Already on main", components.LevelWarning)
	})
	t.Run("a branch checked out in another worktree", func(t *testing.T) {
		r := gitrepo.Worktree(t)
		m := openedWritable(t, r.Root)
		want := gitgraph.BranchElsewhere("main", r.Main.Root).Text
		s := pressEnterOn(t, m, "main")
		s.refused(t, want, components.LevelWarning)
		if !strings.HasPrefix(want, "main is checked out at ") {
			t.Errorf("the sentence is %q", want)
		}
	})
	t.Run("a bare repository", func(t *testing.T) {
		r := gitrepo.Bare(t)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "main")
		s.refused(t, gitgraph.ReasonBareRepository.Text, components.LevelWarning)
	})
	t.Run("a partial clone", func(t *testing.T) {
		r := gitrepo.Partial(t)
		r.Git("branch", "other")
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "other")
		s.refused(t, gitgraph.ReasonSwitchPartialClone.Text, components.LevelWarning)
	})
	t.Run("a platform that has no writes", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("branch", "other")
		m := openedWritable(t, r.Root)
		m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
		m = drive(t, m, m.Init())
		s := pressEnterOn(t, m, "other")
		s.refused(t, gitgraph.ReasonWritesNeedLinux.Text, components.LevelWarning)
	})
	t.Run("a branch deleted since the list was read", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		m := openedWritable(t, r.Root)
		r.Git("branch", "-D", "-q", "feat")
		s := pressEnterOn(t, m, "feat")
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused || s.g.footer != "Branch not found" {
			t.Fatalf("outcome %v, footer %q", res.Outcome, s.g.footer)
		}
		if head(r) != "refs/heads/main" {
			t.Error("HEAD moved")
		}
	})
	t.Run("a branch that moved since the list was read", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		m := openedWritable(t, r.Root)
		r.Git("update-ref", "refs/heads/feat", "main~1")
		s := pressEnterOn(t, m, "feat")
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused || s.g.footer != gitgraph.ReasonRepositoryChanged.Text {
			t.Fatalf("outcome %v, footer %q", res.Outcome, s.g.footer)
		}
		if head(r) != "refs/heads/main" {
			t.Error("HEAD moved")
		}
	})
	t.Run("an index lock", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		m := openedWritable(t, r.Root)
		lockAt(t, r, "index.lock")
		s := pressEnterOn(t, m, "feat")
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused || !strings.HasPrefix(s.g.footer, "Another git process is running in this repository (index.lock)") || s.g.level != components.LevelError {
			t.Fatalf("outcome %v, footer %q at %v", res.Outcome, s.g.footer, s.g.level)
		}
	})
}

// An unfinished operation greys the key, and an operation that began after the view was read refuses the Run.
func TestAnUnfinishedOperationRefusesTheSwitch(t *testing.T) {
	conflict := func(r *gitrepo.Repo) {
		r.Git("switch", "-q", "--create", "other")
		r.CommitFile("README.md", "# other\n", "other")
		r.Git("switch", "-q", "main")
		r.CommitFile("README.md", "# main\n", "main")
		r.Git("branch", "spare")
	}
	for name, tc := range map[string]struct {
		start func(t *testing.T, r *gitrepo.Repo)
		want  string
	}{
		"a merge": {func(t *testing.T, r *gitrepo.Repo) {
			conflict(r)
			if r.Try("merge", "--no-commit", "--no-ff", "other").Err == nil {
				t.Fatal("no conflict")
			}
		}, "A merge is in progress: finish or abort it in a terminal"},
		"a cherry-pick": {func(t *testing.T, r *gitrepo.Repo) {
			conflict(r)
			if r.Try("cherry-pick", "other").Err == nil {
				t.Fatal("no conflict")
			}
		}, "A cherry-pick is in progress: finish or abort it in a terminal"},
		"a revert": {func(t *testing.T, r *gitrepo.Repo) {
			r.CommitFile("README.md", "# edit\n", "edit")
			r.CommitFile("README.md", "# later\n", "later")
			r.Git("branch", "spare")
			if r.Try("revert", "HEAD~1").Err == nil {
				t.Fatal("no conflict")
			}
		}, "A revert is in progress: finish or abort it in a terminal"},
		"a rebase": {func(t *testing.T, r *gitrepo.Repo) {
			conflict(r)
			r.Git("switch", "-q", "other")
			if r.Try("rebase", "main").Err == nil {
				t.Fatal("no conflict")
			}
		}, "A rebase is in progress: finish or abort it in a terminal"},
		"an am session": {func(t *testing.T, r *gitrepo.Repo) {
			r.Git("branch", "spare")
			if err := os.MkdirAll(r.GitDir+"/rebase-apply", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.GitDir+"/rebase-apply/applying", nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "An am session is in progress: finish or abort it in a terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			tc.start(t, r)
			m := openedWritable(t, r.Root)
			if got := reasonOf(onBranches(t, m, "spare"), "enter"); got != tc.want {
				t.Errorf("enter says %q, want %q", got, tc.want)
			}
			s := pressEnterOn(t, m, "spare")
			s.refused(t, tc.want, components.LevelWarning)
		})
	}
	t.Run("one that began after the view was read", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("branch", "spare")
		runs := countSwitches(t)
		m := openedWritable(t, r.Root)
		if err := os.WriteFile(r.GitDir+"/MERGE_HEAD", []byte(r.Head()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := pressEnterOn(t, m, "spare")
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused || s.g.footer != "A merge is in progress: finish or abort it in a terminal" || runs.Load() != 0 {
			t.Fatalf("outcome %v, footer %q, %d switches", res.Outcome, s.g.footer, runs.Load())
		}
	})
	t.Run("unmerged entries alone", func(t *testing.T) {
		r := gitrepo.New(t)
		conflict(r)
		if r.Try("merge", "--no-commit", "--no-ff", "other").Err == nil {
			t.Fatal("no conflict")
		}
		if err := os.Remove(r.GitDir + "/MERGE_HEAD"); err != nil {
			t.Fatal(err)
		}
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "spare")
		s.refused(t, "Resolve the conflicts before switching: README.md", components.LevelWarning)
	})
}

// T9: a detached HEAD asks, and the answer moves HEAD onto the branch; an unborn branch is compared with
// nothing, so every path of the target differs from it.
func TestASwitchFromADetachedOrUnbornHead(t *testing.T) {
	t.Run("detached", func(t *testing.T) {
		r := gitrepo.Detached(t)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "main")
		if !strings.Contains(s.modal, "HEAD is detached at "+r.Git("rev-parse", "--short=7", "HEAD")) {
			t.Fatalf("no question about the detached HEAD:\n%s", s.modal)
		}
		s = s.confirm(t)
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if got := head(r); got != "refs/heads/main" {
			t.Errorf("HEAD = %q", got)
		}
	})
	t.Run("unborn with a file the target has", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("switch", "-q", "--orphan", "fresh")
		r.WriteFile("README.md", "mine\n")
		before := snapshot(t, r)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "main")
		s.refused(t, "Local changes would be overwritten by switching to main: README.md", components.LevelWarning)
		if snapshot(t, r) != before {
			t.Error("the repository changed")
		}
	})
	t.Run("unborn with a file of its own", func(t *testing.T) {
		r := gitrepo.New(t)
		r.Git("switch", "-q", "--orphan", "fresh")
		r.WriteFile("mine.txt", "mine\n")
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "main")
		if !strings.Contains(s.modal, "Your local changes go with you: mine.txt") {
			t.Fatalf("no question:\n%s (%q)", s.modal, s.after)
		}
		s = s.confirm(t)
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if got := read(t, r, "mine.txt"); got != "mine\n" || head(r) != "refs/heads/main" {
			t.Errorf("HEAD %q, file %q", head(r), got)
		}
	})
}

// switchThroughTheView presses enter on the branch, answers the question when there is one and runs the write,
// and returns how it ended.
func switchThroughTheView(t *testing.T, r *gitrepo.Repo, branch string) (Outcome, string) {
	t.Helper()
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, branch)
	if s.modal != "" {
		s = s.confirm(t)
	}
	if s.f == nil {
		return OutcomeRefused, s.after
	}
	_, res := s.finish(t)
	return res.Outcome, s.g.footer
}

// T10: a switch runs no program the repository names. For each hook a checkout meets, two identical
// repositories are armed: the raw command starts the sentinel on the first (the control) and the switch of the
// view leaves the second silent.
func TestASwitchRunsNoHookOfTheRepository(t *testing.T) {
	for _, hook := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		t.Run(hook, func(t *testing.T) {
			build := func() *gitrepo.Repo {
				r := gitrepo.New(t)
				branchWithFile(r, "feat", "feat.txt", "x\n")
				return r
			}
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw := build()
			raw.WriteHook(hook, control.ScriptText())
			if out := raw.Try("switch", "-q", "feat"); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			control.SentinelExists(t)

			r := build()
			r.WriteHook(hook, prog.ScriptText())
			if outcome, footer := switchThroughTheView(t, r, "feat"); outcome != OutcomeDone || footer != "Switched to feat" {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			prog.NoSentinel(t)
		})
	}
}

// Every vector of the harness, armed on a repository the view switches: none of them starts its program. A
// vector the repository's own configuration holds is refused by the audit before git is asked (a switch that
// ends refused says so), the others are switched off by the executor. The control, a raw switch on a second
// armed repository, shows which of them a checkout does reach.
func TestNoVectorRunsDuringASwitch(t *testing.T) {
	reached := map[gitrepo.Vector]bool{}
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			build := func() *gitrepo.Repo {
				r := gitrepo.New(t)
				branchWithFile(r, "feat", "feat.txt", "x\n")
				return r
			}
			raw := build()
			control := raw.Arm(v)
			raw.Try("switch", "-q", "feat")
			reached[v] = len(control.Calls()) > 0

			r := build()
			tr := r.Arm(v)
			outcome, footer := switchThroughTheView(t, r, "feat")
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
	// a checkout reaches these on any git that has them: if the control stops seeing one, the silence above
	// proves nothing about it
	for _, v := range []gitrepo.Vector{gitrepo.HookPostCheckout, gitrepo.HookReferenceTransaction, gitrepo.HookPostIndexChange, gitrepo.FSMonitor} {
		if !reached[v] {
			t.Errorf("the control: a plain `git switch` did not start the %s sentinel", v)
		}
	}
	// the others a plain switch does not start, each for a reason that says why the vector is no concern of it
	for _, v := range gitrepo.Vectors() {
		if !reached[v] {
			t.Logf("a plain `git switch` does not reach %s", v)
		}
	}
}

// T11: the switch of the view never forces. The source of the file that builds it holds no spelling of an
// option that forces, discards, merges, stashes, detaches, creates or ignores where a branch is checked out,
// nor the subcommands that would do the same work (`checkout`, `restore`), and no other file of the package
// builds a `switch`.
func TestTheSwitchNeverForces(t *testing.T) {
	forbidden := []string{"-f", "--force", "--discard-changes", "-B", "-c", "-C", "--force-create", "--orphan", "--detach", "-d",
		"--merge", "-m", "--conflict", "--overwrite-ignore", "--ignore-other-worktrees", "--guess", "--autostash", "--create"}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	builds := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(n.Value)
				if err != nil {
					return true
				}
				if name == "switch.go" {
					if slices.Contains(forbidden, s) {
						t.Errorf("switch.go: the literal %q spells what a switch never does", s)
					}
					if s == "checkout" || s == "restore" {
						t.Errorf("switch.go: the subcommand %q does the work of a switch that never loses any", s)
					}
				}
				if s == "switch" && name != "switch.go" {
					t.Errorf("%s: a `switch` is built outside switch.go", name)
				}
				if s == "switch" {
					builds++
				}
			}
			return true
		})
	}
	if builds != 1 {
		t.Errorf("%d places spell the `switch` subcommand, want the one of runSwitch", builds)
	}
}

// stubSwitch makes git answer the switch with a failure no repository can be made to produce.
func stubSwitch(t *testing.T, res gitexec.Result, err error) {
	t.Helper()
	old := switchRun
	switchRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return res, err }
	t.Cleanup(func() { switchRun = old })
}

// T12: a switch git began and did not finish says where HEAD is, in one fixed sentence, and git's own words are
// in the log and nowhere else; what git said that the registry has a sentence for is said as the registry says it.
func TestAFailedSwitchSaysWhereHeadIsAndKeepsGitsWordsForTheLog(t *testing.T) {
	for name, tc := range map[string]struct {
		res  gitexec.Result
		err  error
		want string
		out  Outcome
		lvl  components.Level
	}{
		"text nobody knows": {gitexec.Result{Stderr: "fatal: something new\nsecret-token=hunter2\n"}, &gitexec.ExitError{Sub: "switch", Code: 1, Detail: "fatal: something new"},
			"Switch did not complete: HEAD is on main — check logs", OutcomeFailed, components.LevelError},
		"a time limit": {gitexec.Result{}, gitexec.ErrTimeout,
			"Switch did not complete: HEAD is on main — check logs", OutcomeFailed, components.LevelError},
		"a signal": {gitexec.Result{}, &gitexec.ExitError{Sub: "switch", Code: -1, Signal: "killed"},
			"Switch did not complete: HEAD is on main — check logs", OutcomeFailed, components.LevelError},
		"files it would overwrite": {gitexec.Result{Stderr: "error: Your local changes to the following files would be overwritten by checkout:\n\ta.txt\n\tdir/b.txt\nPlease commit your changes or stash them before you switch branches.\nAborting\n"},
			&gitexec.ExitError{Sub: "switch", Code: 1},
			"Local changes would be overwritten by switching to feat: a.txt, dir/b.txt", OutcomeRefused, components.LevelWarning},
		"untracked files it would overwrite": {gitexec.Result{Stderr: "error: The following untracked working tree files would be overwritten by checkout:\n\tnew.txt\nPlease move or remove them before you switch branches.\nAborting\n"},
			&gitexec.ExitError{Sub: "switch", Code: 1},
			"Local changes would be overwritten by switching to feat: new.txt", OutcomeRefused, components.LevelWarning},
		"the directories that would lose untracked files": {gitexec.Result{Stderr: "error: Updating the following directories would lose untracked files in them:\n\tdocs\n\nAborting\n"},
			&gitexec.ExitError{Sub: "switch", Code: 1},
			"Local changes would be overwritten by switching to feat: docs", OutcomeRefused, components.LevelWarning},
		"untracked files that would be removed": {gitexec.Result{Stderr: "error: The following untracked working tree files would be removed by checkout:\n\ta.txt\nPlease move or remove them before you switch branches.\nAborting\n"},
			&gitexec.ExitError{Sub: "switch", Code: 1},
			"Local changes would be overwritten by switching to feat: a.txt", OutcomeRefused, components.LevelWarning},
		"a branch another work tree has": {gitexec.Result{Stderr: "fatal: 'feat' is already used by worktree at '/secret/path'\n"}, &gitexec.ExitError{Sub: "switch", Code: 128},
			"feat is checked out at another worktree", OutcomeRefused, components.LevelWarning},
		"the older wording": {gitexec.Result{Stderr: "fatal: 'feat' is already checked out at '/secret/path'\n"}, &gitexec.ExitError{Sub: "switch", Code: 128},
			"feat is checked out at another worktree", OutcomeRefused, components.LevelWarning},
		"a branch that is gone": {gitexec.Result{Stderr: "fatal: invalid reference: feat\n"}, &gitexec.ExitError{Sub: "switch", Code: 128},
			"Branch not found", OutcomeRefused, components.LevelWarning},
		"a branch git named another way": {gitexec.Result{Stderr: "fatal: invalid reference: other\n"}, &gitexec.ExitError{Sub: "switch", Code: 128},
			"Switch did not complete: HEAD is on main — check logs", OutcomeFailed, components.LevelError},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			branchWithFile(r, "feat", "f.txt", "x\n")
			m := openedWritable(t, r.Root)
			stubSwitch(t, tc.res, tc.err)
			s := pressEnterOn(t, m, "feat")
			_, res := s.finish(t)
			if res.Outcome != tc.out || s.g.footer != tc.want || s.g.level != tc.lvl {
				t.Fatalf("outcome %v, footer %q at %v; want %v, %q at %v", res.Outcome, s.g.footer, s.g.level, tc.out, tc.want, tc.lvl)
			}
			for _, leak := range []string{"something new", "hunter2", "/secret/path"} {
				if strings.Contains(s.g.footer, leak) {
					t.Errorf("the footer says %q: %q", leak, s.g.footer)
				}
			}
			if tc.out == OutcomeFailed && strings.Contains(name, "text nobody") && !strings.Contains(res.LogText(), "something new") {
				t.Errorf("git's words are not in the log: %q", res.LogText())
			}
		})
	}
}

// A lock git met while it checked out is the machinery's sentence.
func TestASwitchThatMeetsALockSaysSo(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	m := openedWritable(t, r.Root)
	stubSwitch(t, gitexec.Result{Stderr: "fatal: Unable to create '" + r.GitDir + "/index.lock': File exists.\n"}, &gitexec.ExitError{Sub: "switch", Code: 128})
	s := pressEnterOn(t, m, "feat")
	_, res := s.finish(t)
	if res.Outcome != OutcomeFailed || !strings.HasPrefix(s.g.footer, "Another git process is running in this repository (index.lock)") {
		t.Fatalf("outcome %v, footer %q", res.Outcome, s.g.footer)
	}
}

// esc while the paths are being compared ends the read and does not leave the view; its answer, when it comes, does
// nothing. A second press of enter while it runs does nothing either, and the footer says what it does.
func TestEscEndsTheReadOfWhatDiffers(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "feat.txt", "x\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	m.reads.changedPaths = func(ctx context.Context, _, _, _ string) (gitread.ChangedSet, error) {
		<-ctx.Done()
		return gitread.ChangedSet{}, ctx.Err()
	}
	m = onBranches(t, m, "feat")
	m, _ = press(t, m, "enter")
	if m.switchPre == nil || m.status().Text != "Checking what differs from feat..." || !m.status().Activity {
		t.Fatalf("the read is not under way: %+v", m.status())
	}
	again, next := press(t, m, "enter")
	if next != nil || again.switchPre == nil {
		t.Error("a second press did something")
	}
	seq, gen := m.switchPre.seq, m.switchPre.gen
	m, esc := press(t, m, "esc")
	if m.switchPre != nil {
		t.Error("esc did not end the read")
	}
	for _, msg := range msgsOf(esc) {
		if _, left := msg.(LeaveMsg); left {
			t.Error("esc left the view while it ended the read")
		}
	}
	// the answer of the ended read, late
	late := switchReadMsg{seq: seq, gen: gen, repo: m.repo, checks: switchChecks{}}
	m, cmd2 := feed(t, m, late)
	if m.switchConfirm != nil || cmd2 != nil {
		t.Error("the answer of a read that was ended opened a question")
	}
}

// An answer that is not the one of the read in flight does nothing: another number, another generation, none.
func TestAnAnswerOfAnotherReadOrAnotherOpeningDoesNothing(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "feat.txt", "x\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	m.reads.changedPaths = func(ctx context.Context, _, _, _ string) (gitread.ChangedSet, error) {
		<-ctx.Done()
		return gitread.ChangedSet{}, ctx.Err()
	}
	m = onBranches(t, m, "feat")
	m, _ = press(t, m, "enter")
	for name, msg := range map[string]switchReadMsg{
		"another number":     {seq: m.switchPre.seq + 1, gen: m.gen, repo: m.repo},
		"another generation": {seq: m.switchPre.seq, gen: m.gen + 1, repo: m.repo},
		"another repository": {seq: m.switchPre.seq, gen: m.gen, repo: "/elsewhere"},
	} {
		got, cmd := feed(t, m, msg)
		if got.switchConfirm != nil || got.switchPre == nil || cmd != nil {
			t.Errorf("%s: the answer was taken", name)
		}
	}
	// a confirmation: an answer of another opening
	m.dropSwitchRead()
	opened, _ := m.openSwitch(switchTarget{branch: "feat", tip: "x", total: 1, carried: []string{"scratch.txt"}})
	model := opened.(Model)
	for _, msg := range []tea.Msg{switchPickedMsg{gen: model.switchConfirm.target.gen + 1, label: switchLabel}, switchCancelledMsg{gen: 0}} {
		got, cmd := feed(t, model, msg)
		if got.switchConfirm == nil || cmd != nil {
			t.Errorf("%T of another opening was taken", msg)
		}
	}
	// the view entered again closes the question
	got, _ := feed(t, model, enteredMsg{})
	if got.switchConfirm != nil {
		t.Error("the confirmation stayed open across an entry of the view")
	}
}

// esc once the switch runs says that it cannot be interrupted, cancels nothing and leaves the registry's run as it
// is (it does not read `stopping`): git is given a context that is never cancelled, and the result is the plain one.
func TestEscWhileTheSwitchRunsSaysItCannotBeInterrupted(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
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

	s := pressEnterOn(t, m, "feat")
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- s.f.work().(GitOpResultMsg) }()
	waitStarted(t, started)
	afterEsc, cmd := press(t, s.m, "esc")
	if got := afterEsc.footer.Text(); got != "Switching can't be interrupted once started" {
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
	close(release)
	res := <-out
	final := s.g.settle(afterEsc, res)
	if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" {
		t.Fatalf("outcome %v, footer %q", res.Outcome, s.g.footer)
	}
	if !undisturbed.Load() || head(r) != "refs/heads/feat" {
		t.Errorf("git was given a cancelled context, or HEAD = %q", head(r))
	}
	// a result of another operation changes nothing
	got, c2 := feed(t, final, GitOpResultMsg{Gen: s.m.op.gen + 100, Repo: r.Root, Op: keymap.ActSwitchBranch, Outcome: OutcomeFailed, Detail: "x"})
	if c2 != nil || got.footer.Text() != final.footer.Text() {
		t.Error("a result that was not the operation's was taken")
	}
}

// A failure after esc is the failure, with where HEAD is.
func TestAFailedSwitchAfterEscIsStillAFailure(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	m := openedWritable(t, r.Root)
	started, release := make(chan struct{}), make(chan struct{})
	old := switchRun
	switchRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) {
		close(started)
		<-release
		return gitexec.Result{Stderr: "fatal: unknown\n"}, &gitexec.ExitError{Sub: "switch", Code: 1}
	}
	t.Cleanup(func() { switchRun = old })
	s := pressEnterOn(t, m, "feat")
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- s.f.work().(GitOpResultMsg) }()
	waitStarted(t, started)
	afterEsc, _ := press(t, s.m, "esc")
	close(release)
	s.g.settle(afterEsc, <-out)
	if s.g.footer != "Switch did not complete: HEAD is on main — check logs" || s.g.level != components.LevelError {
		t.Errorf("footer %q at %v", s.g.footer, s.g.level)
	}
}

// T13 (Rule 114): the header while the question is open names the keys that answer it, the help of the Branches
// level cites enter and says what the switch refuses, and the shortcut of enter is lit exactly where it acts.
func TestTheHeaderAndTheHelpOfTheSwitch(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "feat")
	enter := func(m Model) bool {
		for _, s := range m.GetShortcuts() {
			if s.Key == "enter" {
				return !s.Disabled
			}
		}
		t.Fatal("no enter in the header")
		return false
	}
	if !enter(m) {
		t.Error("enter is greyed on a branch it can switch to")
	}
	if enter(onBranches(t, m, "main")) {
		t.Error("enter is lit on the current branch")
	}
	s := pressEnterOn(t, m, "feat")
	if keys := testutil.ShortcutKeys(s.m.GetShortcuts()); !slices.Equal(keys, []string{"←→", "enter", "esc"}) {
		t.Errorf("the header while the question is open: %v", keys)
	}
	var text strings.Builder
	c := m.GetHelpContent()
	text.WriteString(c.Description)
	for _, sec := range c.Sections {
		text.WriteString(sec.Title + " " + sec.Body)
	}
	for _, want := range []string{"Switching branches", "never forced", "README or src", "Switched to <branch>", "post-checkout", "partial clone", "Switching can't be interrupted once started", "replaces"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the help does not say %q", want)
		}
	}
	gitgraphtest.AssertHelp(t, keymap.GitBranches, m.GetHelpContent(), helpCheck(m))
}

// openedWith is openedWritable with a change to what the view reads with.
func openedTweaked(t *testing.T, repo string, tweak func(r *reader)) Model {
	t.Helper()
	writable(t)
	isolate(t)
	m := linux(sized(New(repo)))
	tweak(&m.reads)
	return drive(t, m, m.Init())
}

// Changes that cannot all be compared with the other branch are refused with nothing said of any file: a status
// cut at its cap, and a list of differences cut at its own.
func TestAChangeThatCannotBeComparedIsRefusedBeforeGitIsAsked(t *testing.T) {
	want := "Too many files to check before switching to feat: switch in a terminal"
	t.Run("a status that lists fewer files than git printed", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		runs := countSwitches(t)
		m := openedTweaked(t, r.Root, func(rd *reader) {
			real := rd.status
			rd.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
				st, err := real(ctx, repo, req)
				st.Total += 6000
				return st, err
			}
		})
		s := pressEnterOn(t, m, "feat")
		s.refused(t, want, components.LevelWarning)
		if runs.Load() != 0 {
			t.Error("git was started")
		}
	})
	t.Run("a list of differences cut at its cap", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		m := openedTweaked(t, r.Root, func(rd *reader) {
			rd.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
				return gitread.ChangedSet{Paths: []string{"f.txt"}, Truncated: true}, nil
			}
		})
		s := pressEnterOn(t, m, "feat")
		s.refused(t, want, components.LevelWarning)
	})
	t.Run("a cut list that already shows a hit says the hit", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		r.WriteFile("f.txt", "mine\n")
		m := openedTweaked(t, r.Root, func(rd *reader) {
			rd.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
				return gitread.ChangedSet{Paths: []string{"f.txt"}, Truncated: true}, nil
			}
		})
		s := pressEnterOn(t, m, "feat")
		s.refused(t, "Local changes would be overwritten by switching to feat: f.txt", components.LevelWarning)
	})
	t.Run("a read that fails", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		m := openedTweaked(t, r.Root, func(rd *reader) {
			rd.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
				return gitread.ChangedSet{}, errBoom
			}
		})
		s := pressEnterOn(t, m, "feat")
		s.refused(t, gitgraph.ReasonCheckFailed.Text, components.LevelError)
	})
}

var errBoom = errors.New("boom")

// What was frozen is compared with what the view displays when the answer comes and when Switch is picked: a
// status that changed meanwhile, a branch that moved or was deleted refuses with nothing started, and the
// repository is read again.
func TestTheQuestionIsAskedAgainWhenTheRepositoryChangedUnderIt(t *testing.T) {
	setup := func(t *testing.T) (*gitrepo.Repo, switched) {
		t.Helper()
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "feat.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "feat")
		if s.m.switchConfirm == nil {
			t.Fatalf("no question (%q)", s.after)
		}
		return r, s
	}
	t.Run("a status that changed", func(t *testing.T) {
		r, s := setup(t)
		r.WriteFile("another.txt", "new\n")
		s.m = refreshed(t, s.m)
		s = s.confirm(t)
		if s.f != nil || !strings.HasPrefix(s.after, gitgraph.ReasonRepositoryChanged.Text) {
			t.Fatalf("started %v, footer %q", s.f != nil, s.after)
		}
		if head(r) != "refs/heads/main" {
			t.Error("HEAD moved")
		}
	})
	t.Run("a branch that moved", func(t *testing.T) {
		r, s := setup(t)
		r.Git("update-ref", "refs/heads/feat", "main~1")
		s.m = refreshed(t, s.m)
		s = s.confirm(t)
		if s.f != nil || !strings.HasPrefix(s.after, gitgraph.ReasonRepositoryChanged.Text) {
			t.Fatalf("started %v, footer %q", s.f != nil, s.after)
		}
	})
	t.Run("a branch that was deleted", func(t *testing.T) {
		r, s := setup(t)
		r.Git("branch", "-D", "-q", "feat")
		s.m = refreshed(t, s.m)
		s = s.confirm(t)
		if s.f != nil || !strings.HasPrefix(s.after, "Branch not found") {
			t.Fatalf("started %v, footer %q", s.f != nil, s.after)
		}
	})
	t.Run("the status changed while the paths were read", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "feat.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		m := openedWritable(t, r.Root)
		m = onBranches(t, m, "feat")
		m, cmd := press(t, m, "enter")
		r.WriteFile("another.txt", "new\n")
		m = refreshed(t, m)
		// the read of the first generation is gone with it: its answer is dropped and nothing opens
		g := newRig(t)
		m, f, _ := g.deliver(m, cmd)
		if f != nil || m.switchConfirm != nil {
			t.Error("the answer of a read of an older generation was taken")
		}
	})
	t.Run("ctrl+r ends the read", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "feat.txt", "x\n")
		r.WriteFile("scratch.txt", "mine\n")
		m := openedWritable(t, r.Root)
		m.reads.changedPaths = func(ctx context.Context, _, _, _ string) (gitread.ChangedSet, error) {
			<-ctx.Done()
			return gitread.ChangedSet{}, ctx.Err()
		}
		m = onBranches(t, m, "feat")
		m, _ = press(t, m, "enter")
		m, _ = press(t, m, "ctrl+r")
		if m.switchPre != nil {
			t.Error("ctrl+r left the read running")
		}
	})
}

// startReadOf is ctrl+r without the key: a new generation of reads, as the focus of the terminal makes.
func startReadOf(m *Model) tea.Cmd { return m.startRead() }

// refreshed is the view after a new generation of reads was made and answered.
func refreshed(t *testing.T, m Model) Model {
	t.Helper()
	cmd := startReadOf(&m)
	return drive(t, m, cmd)
}

// A switch is one of the operations of a repository: while a sync, a scan or another write holds it, the key says so
// and starts nothing.
func TestASwitchIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	m = onBranches(t, m, "feat")
	m, cmd := press(t, m, "enter")
	if _, f, _ := g.deliver(m, cmd); f != nil {
		t.Fatal("a switch started on a repository another run holds")
	}
	if got := footerNow(m); got != gitgraph.ReasonOperationRunning.Text {
		t.Errorf("footer = %q", got)
	}
	if head(r) != "refs/heads/main" {
		t.Error("HEAD moved")
	}
}

// No letter answers the confirmation (Rule 135), and a paste is never read as keys: only the buttons do.
func TestNoLetterAnswersTheConfirmationOfASwitch(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.m.switchConfirm == nil {
		t.Fatal("no question")
	}
	m = s.m
	for _, key := range []string{"y", "s", "n", "S", "Y", "q"} {
		var cmd tea.Cmd
		m, cmd = press(t, m, key)
		var f *inflight
		if m, f, _ = s.g.deliver(m, cmd); f != nil || m.switchConfirm == nil {
			t.Fatalf("%q answered the question", key)
		}
	}
	m, _ = feed(t, m, testutil.Paste("Switch"))
	if m.switchConfirm == nil {
		t.Error("a paste closed the question")
	}
}

// The page of the documentation quotes the sentences the switch says.
func TestTheGitViewPageQuotesTheSentencesOfASwitch(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		gitgraph.AlreadyOn("main").Text,
		gitgraph.BranchElsewhere("feat", "~/work/feat").Text,
		gitgraph.ReasonBranchNameUnsafe.Text,
		gitgraph.OperationInProgress(gitlock.OpMerge).Text,
		gitgraph.ConflictsUnresolved([]string{"a.go"}, 1).Text,
		gitgraph.ReasonSwitchPartialClone.Text,
		gitgraph.SwitchOverwrite("feat", []string{"a.go", "b/c.go"}, 5).Text[:len("Local changes would be overwritten by switching to feat: ")],
		gitgraph.SwitchUnchecked("feat").Text,
		gitgraph.SwitchIncomplete("main").Text,
		gitgraph.ReasonBranchNotFound.Text,
		gitgraph.SwitchSubmodule("feat", []string{"libs/sub"}, 1).Text, gitgraph.SwitchLFSConfig("feat").Text, noteUninterruptible,
		"Switched to feat", "Switching to feat...", "Your local changes go with you:", "None of them differs between the two branches.",
		noteCheckingSwitch("feat")[:len("Checking what differs")],
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

// worktreeBranch makes a branch at main by editing a second work tree of the repository, so that the work tree
// under test is not touched: change runs in that folder, and what it leaves is committed.
func worktreeBranch(t *testing.T, r *gitrepo.Repo, name string, change func(dir string)) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "wt-"+name)
	r.Git("worktree", "add", "-q", "-b", name, dir, "main")
	change(dir)
	r.Git("-C", dir, "add", "-A")
	r.Git("-C", dir, "commit", "-q", "-m", name)
	r.Git("worktree", "remove", "--force", dir)
}

// The status of a repository is read with the content of its submodules ignored, so a submodule with a file nobody
// committed looks as clean as one that has none; a branch that turns the submodule into a file, a link, a
// directory of files or nothing makes git delete the folder with the file, with exit 0. The view refuses it, for
// a clean tree as for one with changes, with git never asked, and every byte as it was.
func TestASwitchThatReplacesASubmoduleWithFilesIsRefused(t *testing.T) {
	skip.OnWindows(t, "a symbolic link needs a privilege there")
	replacements := map[string]func(dir string){
		"a file": func(dir string) {
			mustRun(t, os.RemoveAll(filepath.Join(dir, "libs", "sub")))
			mustRun(t, os.WriteFile(filepath.Join(dir, "libs", "sub"), []byte("a file now\n"), 0o644))
		},
		"a link": func(dir string) {
			mustRun(t, os.RemoveAll(filepath.Join(dir, "libs", "sub")))
			mustRun(t, os.Symlink("../README.md", filepath.Join(dir, "libs", "sub")))
		},
		"a directory of files": func(dir string) {
			mustRun(t, os.RemoveAll(filepath.Join(dir, "libs", "sub")))
			mustRun(t, os.WriteFile(filepath.Join(dir, "libs", "sub-placeholder"), nil, 0o644))
			mustRun(t, os.Remove(filepath.Join(dir, "libs", "sub-placeholder")))
			mustRun(t, os.MkdirAll(filepath.Join(dir, "libs", "sub"), 0o755))
			mustRun(t, os.WriteFile(filepath.Join(dir, "libs", "sub", "tracked.txt"), []byte("t\n"), 0o644))
		},
	}
	// what the submodule holds that nobody committed
	holds := map[string]func(r *gitrepo.Repo){
		"an untracked file": func(r *gitrepo.Repo) { r.Submodules["libs/sub"].WriteFile("scratch.txt", "mine\n") },
		"a modified file":   func(r *gitrepo.Repo) { r.Submodules["libs/sub"].WriteFile("lib.txt", "edited inside\n") },
	}
	for rname, replace := range replacements {
		for hname, hold := range holds {
			for _, dirty := range []bool{false, true} {
				name := rname + "/" + hname + map[bool]string{false: "/clean tree", true: "/tree with changes"}[dirty]
				t.Run(name, func(t *testing.T) {
					r := gitrepo.WithSubmodule(t)
					worktreeBranch(t, r, "target", func(dir string) {
						r.Git("-C", dir, "rm", "-q", "-f", "libs/sub")
						replace(dir)
					})
					hold(r)
					if dirty {
						r.WriteFile("scratch.txt", "an unrelated change\n")
					}
					before := snapshot(t, r) + "\n" + snapshot(t, r.Submodules["libs/sub"])
					runs := countSwitches(t)
					m := openedWritable(t, r.Root)
					s := pressEnterOn(t, m, "target")
					footer := s.after
					if s.f != nil {
						_, res := s.finish(t)
						if res.Outcome != OutcomeRefused {
							t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
						}
						footer = s.g.footer
					}
					want := "Switching to target would delete the files of a submodule: libs/sub — switch in a terminal"
					if !strings.HasPrefix(footer, want) {
						t.Fatalf("footer %q, want %q", footer, want)
					}
					if after := snapshot(t, r) + "\n" + snapshot(t, r.Submodules["libs/sub"]); after != before {
						t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
					}
					if runs.Load() != 0 || s.m.switchConfirm != nil {
						t.Errorf("git was started (%d) or a question opened", runs.Load())
					}
				})
			}
		}
	}
}

func mustRun(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A submodule that stays one, at another commit, is left alone by the switch and is no obstacle; one that was never
// initialized has an empty folder and is none either.
func TestASwitchThatLeavesASubmoduleItIsAtAnotherCommitGoes(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	worktreeBranch(t, r, "moved", func(dir string) {
		r.Git("-C", dir, "update-index", "--cacheinfo", "160000,"+r.Head()+",libs/sub")
	})
	r.Submodules["libs/sub"].WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "moved")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
	}
	if got := read(t, r.Submodules["libs/sub"], "scratch.txt"); got != "mine\n" {
		t.Errorf("the submodule's file changed: %q", got)
	}
}

func TestASwitchThatReplacesAnEmptySubmoduleFolderGoes(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	worktreeBranch(t, r, "gone", func(dir string) { r.Git("-C", dir, "rm", "-q", "-f", "libs/sub") })
	mustRun(t, os.RemoveAll(r.Path("libs", "sub")))
	mustRun(t, os.MkdirAll(r.Path("libs", "sub"), 0o755))
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "gone")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
	}
}

// A branch that changes .gitattributes or .lfsconfig, in a repository the user's own configuration sets Git LFS
// up for, is refused: what the smudge would do is not what the check read. Without the filter it switches.
func TestASwitchThatChangesTheLFSSettingsIsRefusedWhereLFSIsSetUp(t *testing.T) {
	for _, file := range []string{".gitattributes", ".lfsconfig", "sub/.gitattributes"} {
		for _, declared := range []bool{true, false} {
			t.Run(file+map[bool]string{true: "/filter declared", false: "/no filter"}[declared], func(t *testing.T) {
				r := gitrepo.New(t)
				branchWithFile(r, "lfs", file, "*.bin filter=lfs diff=lfs merge=lfs -text\n")
				m := openedWritable(t, r.Root) // isolates HOME
				if !declared {
					// a machine with git-lfs installed declares the filter in its system file, which is read whatever
					// the test isolates: the pure test below holds the same decision there
					skipIfTheMachineDeclaresLFS(t, r)
				}
				if declared {
					mustRun(t, os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"), []byte("[filter \"lfs\"]\n\tsmudge = git-lfs smudge -- %f\n\tclean = git-lfs clean -- %f\n"), 0o644))
				}
				before := snapshot(t, r)
				runs := countSwitches(t)
				s := pressEnterOn(t, m, "lfs")
				if !declared {
					if _, res := s.finish(t); res.Outcome != OutcomeDone {
						t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
					}
					return
				}
				_, res := s.finish(t)
				want := "Switching to lfs changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal"
				if res.Outcome != OutcomeRefused || s.g.footer != want || runs.Load() != 0 {
					t.Fatalf("outcome %v, footer %q, %d switches", res.Outcome, s.g.footer, runs.Load())
				}
				if snapshot(t, r) != before {
					t.Error("the repository changed")
				}
			})
		}
	}
}

// What is known from the display greys the key: the changed files are not all listed.
func TestAStatusThatIsNotWholeGreysTheKeyWithItsReason(t *testing.T) {
	r := gitrepo.New(t)
	branchWithFile(r, "feat", "f.txt", "x\n")
	r.WriteFile("scratch.txt", "mine\n")
	m := openedTweaked(t, r.Root, func(rd *reader) {
		real := rd.status
		rd.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
			st, err := real(ctx, repo, req)
			st.Total += 6000
			return st, err
		}
	})
	m = onBranches(t, m, "feat")
	want := "Too many files to check before switching to feat: switch in a terminal"
	if got := reasonOf(m, "enter"); got != want {
		t.Errorf("enter says %q", got)
	}
	for _, sc := range m.GetShortcuts() {
		if sc.Key == "enter" && !sc.Disabled {
			t.Error("enter is lit")
		}
	}
}

// The smudge program of a filter driver runs when a checkout writes a file the driver is routed to. The target
// changes README.md, which the armed attribute routes through the driver of the repository: a plain `git switch`
// starts it (the control, on a second identical repository), the switch of the view never does (the audit
// refuses the driver before git is asked, and nothing else would start it).
func TestASwitchRunsNoSmudgeProgramOfTheRepository(t *testing.T) {
	build := func() (*gitrepo.Repo, *gitrepo.Trap) {
		r := gitrepo.New(t)
		tr := r.Arm(gitrepo.FilterSmudge) // commits the attribute: the target has it too
		worktreeBranch(t, r, "feat", func(dir string) {
			mustRun(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("# on the target\n"), 0o644))
		})
		tr.Reset() // the second work tree was checked out through the driver
		return r, tr
	}
	raw, control := build()
	if out := raw.Try("switch", "-q", "feat"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	control.SentinelExists(t)

	r, tr := build()
	outcome, footer := switchThroughTheView(t, r, "feat")
	tr.NoSentinel(t)
	if outcome != OutcomeRefused || !strings.Contains(footer, "filter") && !strings.Contains(footer, "setting") {
		t.Errorf("outcome %v, footer %q: the audit was expected to refuse a driver of the repository", outcome, footer)
	}
}

// The decision on the LFS settings, with the answer of the configuration given: it holds on any machine, whatever
// the system file of the one that runs it declares.
func TestTheLFSSettingsDecisionDoesNotDependOnTheMachine(t *testing.T) {
	read := func(declared bool) reader {
		return reader{
			changedPaths: func(context.Context, string, string, string) (gitread.ChangedSet, error) {
				return gitread.ChangedSet{Paths: []string{"docs/.gitattributes", "a.go"}}, nil
			},
			lfsFilter:  func(context.Context, string) (bool, error) { return declared, nil },
			holdsFiles: func(string, string) (bool, error) { return false, nil },
		}
	}
	got, err := inspectSwitch(t.Context(), read(true), "/r", "feat", "", "")
	if err != nil || got.refusal == nil || got.refusal.Code != gitgraph.CodeSwitchLFSConfig {
		t.Errorf("declared: %+v, %v", got.refusal, err)
	}
	got, err = inspectSwitch(t.Context(), read(false), "/r", "feat", "", "")
	if err != nil || got.refusal != nil {
		t.Errorf("not declared: %+v, %v", got.refusal, err)
	}
	// no settings file among the differences: the configuration is not even asked
	rd := read(true)
	rd.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
		return gitread.ChangedSet{Paths: []string{"a.go"}}, nil
	}
	rd.lfsFilter = func(context.Context, string) (bool, error) {
		t.Error("the configuration was read for nothing")
		return true, nil
	}
	if got, err := inspectSwitch(t.Context(), rd, "/r", "feat", "", ""); err != nil || got.refusal != nil {
		t.Errorf("no settings file: %+v, %v", got.refusal, err)
	}
}

// waitStarted waits for git to be started by the write the test holds, and fails the test instead of hanging when
// the write ended before it (a refusal the test did not expect).
func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the switch never reached git: it was refused before")
	}
}
