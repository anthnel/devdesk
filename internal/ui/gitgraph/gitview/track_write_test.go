package gitview

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-30, the write: three commands (`branch --no-track`, `branch --set-upstream-to`, the switch of GG-26a), each read
// again before it runs, each failure leaving a named state. The contract of production is in track_helpers_test.go.

const trackedFooter = "Created feature-x tracking origin/feature-x and switched to it"

// notTrackedText is the registry's sentence: the two names share the cells the footer leaves them, so the upstream may be
// cut (`origin/featur…`); it is never written out here.
var notTrackedText = gitgraph.CreatedNotTracked("feature-x", "origin/feature-x").Text

// Story criterion 1: enter on origin/feature-x with no local branch makes feature-x at the SAME commit, its upstream is
// exactly the line, HEAD switches, and the rules of GG-26a hold (a clean tree on a branch asks nothing). The three
// commands started git in this order and no other command of the tracking did.
func TestEnterOnARemoteBranchCreatesTheLocalBranchWithItsUpstreamAndSwitches(t *testing.T) {
	r, tip := trackWorld(t)
	m := openedWritable(t, r.Root)
	cmds := countTrackCommands(t)
	reads := countTrackReads(&m)

	s := pressTrackOn(t, m, "origin/feature-x")
	if s.f == nil || s.modal != "" {
		t.Fatalf("a clean tree on a branch asked first or did not start (footer %q):\n%s", s.after, s.modal)
	}
	if !s.m.status().Activity {
		t.Errorf("while it runs the footer shows no activity: %+v", s.m.status())
	}
	m, res := s.finish(t)
	if res.Outcome != OutcomeDone || res.Op != keymap.ActTrackBranch {
		t.Fatalf("outcome %v, op %v (%q)", res.Outcome, res.Op, res.LogText())
	}
	if s.g.footer != trackedFooter || s.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", s.g.footer, s.g.level, trackedFooter)
	}
	if s.g.footer != gitgraph.BranchTrackedAndSwitched("feature-x", "origin/feature-x") {
		t.Errorf("the sentence is not the registry's: %q", s.g.footer)
	}
	trackedBranchIs(t, r, "feature-x", "origin", tip)
	if head(r) != "refs/heads/feature-x" || read(t, r, "feature-x.txt") != "feature-x on origin\n" {
		t.Errorf("HEAD %q: the work tree is not the branch's", head(r))
	}
	if remoteTip(t, r, "refs/remotes/origin/feature-x") != tip {
		t.Error("the remote-tracking reference moved")
	}
	if m.facts.Head.Branch != "feature-x" {
		t.Errorf("the view still shows %q as the branch", m.facts.Head.Branch)
	}
	row, ok := m.localBranch("feature-x")
	if !ok || !row.Current || row.Upstream != "origin/feature-x" {
		t.Errorf("the references were not read again: %+v, %v", row, ok)
	}
	// the commands, in order: the upstream, then the switch, each once, each exactly the shape the executor holds
	if got := strings.Join(cmds.order, " "); got != "set-upstream switch" {
		t.Fatalf("the commands ran as %q", got)
	}
	up := cmds.specs["set-upstream"][0]
	if up.Repo != r.Root || up.Profile != gitexec.WriteLocal || up.Sub != "branch" || strings.Join(up.Opts, " ") != "--set-upstream-to=refs/remotes/origin/feature-x" ||
		strings.Join(up.Revs, " ") != "feature-x" || len(up.Paths) != 0 {
		t.Errorf("the second command was %+v", up)
	}
	sw := cmds.specs["switch"][0]
	if sw.Sub != "switch" || strings.Join(sw.Revs, " ") != "feature-x" || len(sw.Paths) != 0 {
		t.Errorf("the third command was %+v", sw)
	}
	// the Run read again what the press had read (the refspecs, the tip of the line) and read the branch back
	if reads.fetch.Load() != 2 || reads.tip.Load() < 1 || reads.local.Load() < 1 {
		t.Errorf("reads: %d of the refspecs (the press and the Run), %d of the tip, %d of the branch", reads.fetch.Load(), reads.tip.Load(), reads.local.Load())
	}
	if runs := s.g.reg.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite {
		t.Errorf("runs = %+v", runs)
	}
}

// Story criterion 3: the branch is on two remotes at different commits; the remote is the one of the LINE, never guessed.
// Pressing each row makes the local branch at that remote's commit, with that remote written, and leaves the other
// remote's reference alone.
func TestTheRemoteOfTheRowIsUsedWhenTwoRemotesHaveTheBranch(t *testing.T) {
	for _, remote := range []string{"origin", "second"} {
		t.Run(remote, func(t *testing.T) {
			r, originTip := trackWorld(t)
			secondTip := publishBranch(t, r, "second", "feature-x", "feature-x2.txt")
			if originTip == secondTip {
				t.Fatal("the world is wrong: the two remotes hold the same commit")
			}
			tips := map[string]string{"origin": originTip, "second": secondTip}
			other := map[string]string{"origin": "second", "second": "origin"}[remote]
			m := openedWritable(t, r.Root)

			s := pressTrackOn(t, m, remote+"/feature-x")
			if _, res := s.finish(t); res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v (%q), footer %q", res.Outcome, res.LogText(), s.g.footer)
			}
			trackedBranchIs(t, r, "feature-x", remote, tips[remote])
			if s.g.footer != gitgraph.BranchTrackedAndSwitched("feature-x", remote+"/feature-x") {
				t.Errorf("footer %q", s.g.footer)
			}
			if got := remoteTip(t, r, "refs/remotes/"+other+"/feature-x"); got != tips[other] {
				t.Errorf("the reference of %s moved", other)
			}
		})
	}
}

// The local name is the name without the remote's prefix, whatever slashes it holds: `origin/feat/x` is `feat/x`.
func TestASlashInTheBranchNameGivesTheLocalName(t *testing.T) {
	r, _ := trackWorld(t)
	tip := publishBranch(t, r, "origin", "feat/x", "fx.txt")
	m := openedWritable(t, r.Root)
	s := pressTrackOn(t, m, "origin/feat/x")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q), footer %q", res.Outcome, res.LogText(), s.g.footer)
	}
	trackedBranchIs(t, r, "feat/x", "origin", tip)
	if head(r) != "refs/heads/feat/x" || branchExists(r, "x") {
		t.Errorf("HEAD %q, a branch `x` exists: %v", head(r), branchExists(r, "x"))
	}
}

// A remote whose name holds a slash is the remote when the refspecs say so: `a/b/feature-x` is the branch `feature-x` of
// the remote `a/b`, read from the configuration and not from where the first slash is.
func TestARemoteNamedWithASlashIsTracked(t *testing.T) {
	r, _ := trackWorld(t)
	tip := publishBranch(t, r, "second", "feature-x", "feature-x2.txt")
	rawGit(t, r, "remote", "add", "a/b", r.Remotes["second"].Root)
	rawGit(t, r, "fetch", "-q", "a/b")
	m := openedWritable(t, r.Root)

	s := pressTrackOn(t, m, "a/b/feature-x")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q), footer %q", res.Outcome, res.LogText(), s.g.footer)
	}
	trackedBranchIs(t, r, "feature-x", "a/b", tip)
	if s.g.footer != gitgraph.BranchTrackedAndSwitched("feature-x", "a/b/feature-x") {
		t.Errorf("footer %q", s.g.footer)
	}
}

// The Run reads again what the press decided on and refuses when it differs, with NOTHING made: the commit the line was
// at, the refspecs of every remote and the absence of the local name are checked in the Run, whatever changed between
// the press and the write.
func TestTheRunReadsAgainBeforeItWrites(t *testing.T) {
	for _, c := range []struct {
		name     string
		change   func(t *testing.T, r *gitrepo.Repo)
		sentence string
		level    components.Level
	}{
		{"the remote branch moved", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "refs/remotes/origin/feature-x", "main")
		}, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"the remote branch is gone", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/feature-x")
		}, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"a second remote now maps into the same references", func(t *testing.T, r *gitrepo.Repo) { withEvilRemote(t, r) },
			gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"the remote now excludes the branch", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--add", "remote.origin.fetch", "^refs/heads/feature-x")
		}, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"the section of the remote is gone", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--remove-section", "remote.origin")
		}, gitgraph.ReasonRepositoryChanged.Text, components.LevelWarning},
		{"a local branch of that name appeared", func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "branch", "feature-x", "main") },
			gitgraph.LocalBranchExists("feature-x").Text, components.LevelWarning},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := trackWorld(t)
			m := openedWritable(t, r.Root)
			s := pressTrackOn(t, m, "origin/feature-x")
			if s.f == nil {
				t.Fatalf("nothing started (footer %q)", s.after)
			}
			cmds := countTrackCommands(t)
			c.change(t, r)
			check := untouched(t, r)

			_, res := s.f.finish(s.m)
			if res.Outcome != OutcomeRefused || s.g.footer != c.sentence || s.g.level != c.level {
				t.Fatalf("outcome %v, footer %q at %v, want a refusal %q at %v (%q)", res.Outcome, s.g.footer, s.g.level, c.sentence, c.level, res.LogText())
			}
			if cmds.count("set-upstream")+cmds.count("switch") != 0 {
				t.Errorf("git was started after the refusal: %v", cmds.order)
			}
			if c.name != "a local branch of that name appeared" && branchExists(r, "feature-x") {
				t.Error("the branch was made")
			}
			check()
		})
	}
}

// The second command fails: the branch EXISTS at the commit of the line with no upstream, HEAD, the index and the work
// tree are as they were, the switch never started, and the sentence says exactly that, at Error, with git's words in the
// log and nowhere else. A config.lock met by git (measured: exit 1, nothing written) is the same state, said with the
// lock's own sentence (the machinery's `lock-held`) and the state on the line the footer keeps for it.
func TestASetUpstreamThatFailsLeavesTheBranchWithoutUpstreamAndDoesNotSwitch(t *testing.T) {
	failure := &gitexec.ExitError{Sub: "branch", Code: 128,
		Detail: "fatal: cannot set up tracking information; starting point 'refs/remotes/origin/feature-x' is not a branch"}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, r *gitrepo.Repo)
		words string
		lock  bool
	}{
		{"git refuses", func(t *testing.T, r *gitrepo.Repo) {
			stubTrackRun(t, gitexec.Result{Stderr: failure.Detail + "\n"}, failure)
		}, "cannot set up tracking information", false},
		{"the configuration is locked by another process after the checks", func(t *testing.T, r *gitrepo.Repo) {
			old := trackRun
			trackRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
				lockAt(t, r, "config.lock")
				return old(ctx, s)
			}
			t.Cleanup(func() { trackRun = old; _ = os.Remove(r.Path(".git/config.lock")) })
		}, "could not lock config file", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, tip := trackWorld(t)
			m := openedWritable(t, r.Root)
			before := snapshot(t, r)
			c.setup(t, r)
			switches := countSwitches(t)

			s := pressTrackOn(t, m, "origin/feature-x")
			m, res := s.finish(t)
			wantCode, wantFooter := gitgraph.CodeCreatedNotTracked, notTrackedText
			if c.lock {
				wantCode, wantFooter = gitgraph.CodeLockHeld, gitgraph.LockHeld("config.lock").Text
			}
			if res.Outcome != OutcomeFailed || res.Refusal.Code != wantCode {
				t.Fatalf("outcome %v, refusal %+v (%q)", res.Outcome, res.Refusal, res.LogText())
			}
			if s.g.footer != wantFooter || s.g.level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", s.g.footer, s.g.level, wantFooter)
			}
			if wantKept := map[bool]string{true: notTrackedText, false: ""}[c.lock]; m.kept != wantKept {
				t.Errorf("the line the footer keeps is %q, want %q: the state a lock leaves must stay said", m.kept, wantKept)
			}
			if strings.Contains(s.g.footer, c.words) {
				t.Error("git's words reached the footer")
			}
			if !strings.Contains(res.LogText(), c.words) {
				t.Errorf("git's words are not in the log: %s", res.LogText())
			}
			if !branchExists(r, "feature-x") || branchOf(r, "feature-x") != tip || upstreamOf(r, "feature-x") != "" || branchConfig(r, "feature-x") != "" {
				t.Errorf("the branch must exist at %s with no upstream: exists %v, upstream %q, configuration %q",
					tip, branchExists(r, "feature-x"), upstreamOf(r, "feature-x"), branchConfig(r, "feature-x"))
			}
			if got := snapshot(t, r); got != before {
				t.Error("HEAD, the index or the work tree changed")
			}
			if switches.Load() != 0 {
				t.Error("the switch started although the upstream was not set")
			}
			if _, ok := m.localBranch("feature-x"); !ok {
				t.Error("the Branches level does not list the branch that was made")
			}
			if m.left != nil {
				t.Error("a state of a switch cut short was kept for a switch that never ran")
			}
		})
	}
}

// A config.lock that is there BEFORE the key is pressed is the machinery's: the check right before a write finds it and
// says so, and not even the branch is made.
func TestAConfigLockThatIsThereBeforeTheWriteStopsItBeforeTheBranchIsMade(t *testing.T) {
	r, _ := trackWorld(t)
	m := openedWritable(t, r.Root)
	lockAt(t, r, "config.lock")
	s := pressTrackOn(t, m, "origin/feature-x")
	_, res := s.finish(t)
	if res.Outcome != OutcomeRefused && res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if res.Refusal.Code != gitgraph.CodeLockHeld || s.g.footer != gitgraph.LockHeld("config.lock").Text {
		t.Errorf("refusal %+v, footer %q", res.Refusal, s.g.footer)
	}
	if branchExists(r, "feature-x") {
		t.Error("the branch was made under a lock on the configuration")
	}
}

// The upstream is read back after it was written and compared with the line: a branch whose upstream is not the line (a
// hook or another tool rewrote it, or git printed success for something else) or cannot be read is not switched to, and
// says that its upstream is not set. The read is the one `for-each-ref` of the branch.
func TestAnUpstreamReadBackThatDiffersDoesNotSwitch(t *testing.T) {
	for name, back := range map[string]func(ctx context.Context, repo, name string) (gitread.Ref, bool, error){
		"no upstream": func(ctx context.Context, repo, name string) (gitread.Ref, bool, error) {
			ref, ok, err := gitread.ReadLocalBranch(ctx, repo, name)
			ref.Upstream, ref.UpstreamFull, ref.UpstreamRef, ref.UpstreamRemote = "", "", "", ""
			return ref, ok, err
		},
		"another remote": func(ctx context.Context, repo, name string) (gitread.Ref, bool, error) {
			ref, ok, err := gitread.ReadLocalBranch(ctx, repo, name)
			ref.UpstreamRemote, ref.UpstreamFull, ref.Upstream = "second", "refs/remotes/second/feature-x", "second/feature-x"
			return ref, ok, err
		},
		"another reference of the remote": func(ctx context.Context, repo, name string) (gitread.Ref, bool, error) {
			ref, ok, err := gitread.ReadLocalBranch(ctx, repo, name)
			ref.UpstreamRef = "refs/heads/other"
			return ref, ok, err
		},
		"the branch is not there": func(context.Context, string, string) (gitread.Ref, bool, error) { return gitread.Ref{}, false, nil },
		"a read that fails": func(context.Context, string, string) (gitread.Ref, bool, error) {
			return gitread.Ref{}, false, errors.New("boom")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := trackWorld(t)
			m := openedTweaked(t, r.Root, func(rd *reader) { rd.localBranch = back })
			switches := countSwitches(t)

			s := pressTrackOn(t, m, "origin/feature-x")
			_, res := s.finish(t)
			if res.Outcome != OutcomeFailed || s.g.footer != notTrackedText || s.g.level != components.LevelError {
				t.Fatalf("outcome %v, footer %q at %v, want a failure %q (%q)", res.Outcome, s.g.footer, s.g.level, notTrackedText, res.LogText())
			}
			if switches.Load() != 0 || head(r) != "refs/heads/main" {
				t.Errorf("the switch started or HEAD moved: %d switches, HEAD %q", switches.Load(), head(r))
			}
			if !branchExists(r, "feature-x") {
				t.Error("the branch that was made is gone")
			}
		})
	}
}

// The switch refused or failed AFTER the upstream was set (the checks before the branch are the switch's own, so this is
// a race or something no read can tell): the branch is kept WITH its upstream, nothing else changed, and the footer says
// first that the branch was made.
func TestASwitchRefusedAfterTheTrackKeepsTheBranchAndItsUpstream(t *testing.T) {
	r, tip := trackWorld(t)
	stubSwitch(t, gitexec.Result{Stderr: "error: Your local changes to the following files would be overwritten by checkout:\n\ta.txt\n\tdir/b.txt\nAborting\n"},
		&gitexec.ExitError{Sub: "switch", Code: 1})
	m := openedWritable(t, r.Root)
	before := snapshot(t, r)

	s := pressTrackOn(t, m, "origin/feature-x")
	m, res := s.finish(t)
	reason := gitgraph.SwitchOverwrite("feature-x", []string{"a.txt", "dir/b.txt"}, 2).Text
	want := gitgraph.CreatedNotSwitched("feature-x", reason)
	if s.g.footer != want.Text || s.g.level != components.LevelWarning || res.Refusal.Code != gitgraph.CodeCreatedNotSwitched {
		t.Fatalf("outcome %v, footer %q at %v, want %q at Warn", res.Outcome, s.g.footer, s.g.level, want.Text)
	}
	if !strings.HasPrefix(s.g.footer, "Created feature-x — not switched: ") {
		t.Errorf("footer %q", s.g.footer)
	}
	trackedBranchIs(t, r, "feature-x", "origin", tip)
	if head(r) != "refs/heads/main" || snapshot(t, r) != before {
		t.Errorf("HEAD %q or the work tree changed", head(r))
	}
	if row, ok := m.localBranch("feature-x"); !ok || row.Upstream != "origin/feature-x" {
		t.Errorf("the Branches level does not list the branch with its upstream: %+v, %v", row, ok)
	}
}

// esc once the first command started says that it cannot be interrupted, cancels nothing, and the tracking ends as a
// success: git is given a context nothing cancels, in the second command and in the switch.
func TestEscWhileTheTrackRunsSaysItCannotBeInterrupted(t *testing.T) {
	for _, seam := range []string{"set-upstream", "switch"} {
		t.Run(seam, func(t *testing.T) {
			r, tip := trackWorld(t)
			m := openedWritable(t, r.Root)
			started, release := make(chan struct{}), make(chan struct{})
			var undisturbed atomic.Bool
			oldTrack, oldSwitch := trackRun, switchRun
			hold := func(old func(context.Context, gitexec.Spec) (gitexec.Result, error)) func(context.Context, gitexec.Spec) (gitexec.Result, error) {
				return func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
					close(started)
					<-release
					undisturbed.Store(ctx.Err() == nil)
					return old(ctx, s)
				}
			}
			if seam == "set-upstream" {
				trackRun = hold(oldTrack)
			} else {
				switchRun = hold(oldSwitch)
			}
			t.Cleanup(func() { trackRun, switchRun = oldTrack, oldSwitch })

			s := pressTrackOn(t, m, "origin/feature-x")
			if s.f == nil {
				t.Fatalf("nothing started (footer %q)", s.after)
			}
			out := make(chan GitOpResultMsg, 1)
			go func() { out <- s.f.work().(GitOpResultMsg) }()
			waitStarted(t, started)
			afterEsc, cmd := press(t, s.m, "esc")
			if got := afterEsc.footer.Text(); got != noteUninterruptible {
				t.Errorf("esc says %q, want %q", got, noteUninterruptible)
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
			s.g.settle(afterEsc, res)
			if res.Outcome != OutcomeDone || s.g.footer != trackedFooter {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
			}
			if !undisturbed.Load() || head(r) != "refs/heads/feature-x" {
				t.Errorf("git was given a cancelled context, or HEAD = %q", head(r))
			}
			trackedBranchIs(t, r, "feature-x", "origin", tip)
		})
	}
}

// A repository that routes files to Git LFS with no git-lfs is refused like a switch, BEFORE the branch is made: the gate
// of the switch is the one of the tracking. With git-lfs the tracking goes.
func TestATrackInAnLFSRepositoryWithoutGitLFSIsRefused(t *testing.T) {
	build := func(t *testing.T) *gitrepo.Repo {
		r := gitrepo.WithLFS(t) // clean: a tree with changes would ask first
		fakeRemoteBranch(t, r, "origin", "feat", "HEAD")
		return r
	}
	t.Run("without git-lfs", func(t *testing.T) {
		r := build(t)
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, &scan.Report{})
		s := pressTrackOn(t, m, "origin/feat")
		if s.f == nil {
			t.Fatalf("nothing started, footer %q: the refusal is the Cmd's", s.after)
		}
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused || s.g.footer != sentenceLFSMissing || s.g.level != components.LevelWarning {
			t.Fatalf("outcome %v, footer %q at %v", res.Outcome, s.g.footer, s.g.level)
		}
		if branchExists(r, "feat") {
			t.Error("a branch was made where the gate refused")
		}
	})
	t.Run("with git-lfs", func(t *testing.T) {
		r := build(t)
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, &scan.Report{GitLFSAvailable: true})
		s := pressTrackOn(t, m, "origin/feat")
		if _, res := s.finish(t); res.Outcome != OutcomeDone || !branchExists(r, "feat") || upstreamOf(r, "feat") != "refs/remotes/origin/feat" {
			t.Errorf("outcome %v (%q), upstream %q", res.Outcome, res.LogText(), upstreamOf(r, "feat"))
		}
	})
}

// The registry's run is the repository's: a tracking is refused while another operation holds the repository.
func TestATrackIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r, _ := trackWorld(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	m = onBranches(t, m, "origin/feature-x")
	m, cmd := press(t, m, "enter")
	m, f, busy := g.deliverTrack(m, cmd)
	if f != nil {
		t.Fatal("a write started on a repository another operation holds")
	}
	if busy == nil && !strings.HasPrefix(footerNow(m), gitgraph.ReasonOperationRunning.Text) {
		t.Errorf("neither the router nor the footer said it: footer %q", footerNow(m))
	}
	if branchExists(r, "feature-x") {
		t.Error("the branch was made")
	}
}

// What a tracking costs, counted by the executor and not assumed: the press reads the refspecs of the remotes with ONE
// command of two processes more than the read of a switch on the same tree, and nothing else.
func TestWhatATrackCostsInProcesses(t *testing.T) {
	cost := func(t *testing.T, branch string) (commands, processes int, subs []string) {
		r, tip := trackWorld(t)
		rawGit(t, r, "branch", "loc", tip) // a local branch at the very commit of the remote one: the same switch
		r.WriteFile("scratch.txt", "mine\n")
		m := openedWritable(t, r.Root)
		m = onBranches(t, m, branch)
		var (
			mu     sync.Mutex
			events []gitread.Event
		)
		stop := gitread.Observe(func(e gitread.Event) {
			if e.Done {
				mu.Lock()
				events = append(events, e)
				mu.Unlock()
			}
		})
		defer stop()
		m, cmd := press(t, m, "enter")
		for _, msg := range msgsOf(cmd) {
			feed(t, m, msg)
		}
		for _, e := range events {
			commands++
			processes += e.Processes
			subs = append(subs, e.Sub)
		}
		return commands, processes, subs
	}
	sc, sp, subs := cost(t, "loc")
	tc, tp, tsubs := cost(t, "origin/feature-x")
	if tc != sc+1 || tp != sp+2 {
		t.Errorf("a tracking read %d commands in %d processes, a switch %d in %d: want one command of two processes more\ntracking %v\nswitch   %v",
			tc, tp, sc, sp, tsubs, subs)
	}
}

// The upstream was SET by git (the command succeeded) and reads back as another reference: the sentence must not say the
// branch has no upstream, since its configuration holds one. The words say what is true in both cases, that it is not the
// line's.
func TestTheSentenceOfAnUpstreamThatReadsBackDifferentlyDoesNotSayItIsMissing(t *testing.T) {
	r, _ := trackWorld(t)
	m := openedTweaked(t, r.Root, func(rd *reader) {
		rd.localBranch = func(ctx context.Context, repo, name string) (gitread.Ref, bool, error) {
			ref, ok, err := gitread.ReadLocalBranch(ctx, repo, name)
			ref.UpstreamFull, ref.UpstreamRemote = "refs/heads/victim", "."
			return ref, ok, err
		}
	})
	s := pressTrackOn(t, m, "origin/feature-x")
	_, res := s.finish(t)
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeCreatedNotTracked {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	if strings.Contains(s.g.footer, "without") || !strings.Contains(s.g.footer, "its upstream is not origin/") || !strings.HasSuffix(s.g.footer, "check logs") {
		t.Errorf("footer %q", s.g.footer)
	}
	if upstreamOf(r, "feature-x") == "" || head(r) != "refs/heads/main" {
		t.Errorf("the configuration holds an upstream (%q) and HEAD stays on main (%q)", upstreamOf(r, "feature-x"), head(r))
	}
}
