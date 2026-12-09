package gitview

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// GG-30 (DEVDESK-932, D239): `enter` on a remote branch of the Branches level makes the local branch of the same name
// without the remote's prefix, at the commit the line showed, sets its upstream to the line's own reference, then
// switches to it, in three commands (`branch --no-track`, `branch --set-upstream-to`, the switch of GG-26a). The tests
// drive the key the way the router does (the rig), on real repositories and the real git, and read the result from the
// repository, the registry and the footer. What they hold of production, in internal/ui/gitgraph/gitview (the file is
// track_branch.go; the names marked (plan) are the plan's, the others are what the tests needed and the plan did not fix):
//
//	reader.remoteFetch  func(ctx context.Context, repo string) (gitread.RemoteFetch, error)            // (plan) production: gitread.ReadRemoteFetch
//	reader.remoteTip    func(ctx context.Context, repo, full string) (string, bool, error)              // (plan) production: gitread.ReadRemoteTip
//	reader.localBranch  func(ctx context.Context, repo, name string) (gitread.Ref, bool, error)         // (plan) production: gitread.ReadLocalBranch
//	                    // a nil one is a check that failed (gitgraph.ReasonCheckFailed), never a yes. remoteFetch is read ONCE by the
//	                    // press (in its Cmd, never in Update), remoteTip and localBranch only by the Run: localBranch ONCE, after the
//	                    // upstream was set, to read it back.
//	var trackRun = gitexec.Run                                                                         // (plan) the one start of `branch --set-upstream-to`
//	Model.trackPre *trackPreRead                  // the read the key waits for, {seq, gen int, ...}; nil otherwise
//	type trackReadMsg struct { seq, gen int; repo string; ... }                                         // (plan) an Answer; the answer of that read
//	var trackReadSeq atomic.Int64                                                                       // (plan) moved in Update only; the package's, not the model's
//	Model.dropTrackRead()                                                                              // (plan) like dropSwitchRead; esc, ctrl+r, a new generation and beginOperation call it
//	switchTarget.track gitgraph.Track             // (plan) set (with create) for a tracking: the confirmation and the pick are the switch's
//	                    // (Model.switchConfirm, switchPickedMsg, switchCancelledMsg), its title is `Track <origin/feat> as <feat> and
//	                    // switch to it?` and its first button `Track and switch`, Cancel having the focus, not Safe()
//	Model.numberedReadRunning() is true while trackPre is set (one numbered read at a time, whichever key started it)
//	func createChecks(ctx context.Context, reads reader, repo string, t switchTarget) error            // (plan) the checks of runCreate, in its order
//	func makeBranch(ctx context.Context, repo, name, start string) (gitexec.Result, error)            // (plan) the command `branch --no-track`
//
// The sentences are the registry's (gitgraph.LocalBranchExists, RemoteNotTrackable, CreatedNotTracked, CreatedNotSwitched,
// BranchTrackedAndSwitched), written by the tests through those constructors and, for the two the story fixes, as text.

// tracked is what pressing enter on a remote branch (and, when the key asks, Track and switch) came to.
type tracked struct {
	m     Model
	g     *rig
	f     *inflight
	busy  tea.Msg
	modal string // the confirmation as it was drawn, empty when none opened
	after string // the footer right after the last key
	level components.Level
}

// deliverTrack runs the Cmd a key returned the way the runtime does for what the view's own Cmds answer: the answers of
// the tracking are fed back, the start of a run is admitted by the registry, and the rest (the timers of the footer) is
// left alone so that the footer can be read.
func (g *rig) deliverTrack(m Model, cmd tea.Cmd) (Model, *inflight, tea.Msg) {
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
			case trackReadMsg, switchPickedMsg, switchCancelledMsg:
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

// pressTrackOn presses enter on the remote branch. A confirmation is left open (then f is nil); see confirm.
func pressTrackOn(t *testing.T, m Model, name string) tracked {
	t.Helper()
	m = onBranches(t, m, name)
	g := newRig(t)
	m, cmd := press(t, m, "enter")
	s := tracked{g: g}
	s.m, s.f, s.busy = g.deliverTrack(m, cmd)
	if s.m.switchConfirm != nil {
		s.modal = stripANSI(screen(s.m))
	}
	s.after, s.level = footerNow(s.m), s.m.footer.Level()
	return s
}

// confirm picks Track and switch in an open confirmation: the focus is on Cancel, so left moves to the button.
func (s tracked) confirm(t *testing.T) tracked {
	t.Helper()
	if s.m.switchConfirm == nil {
		t.Fatalf("no confirmation is open (footer %q)", s.after)
	}
	m, _ := press(t, s.m, "left")
	m, cmd := press(t, m, "enter")
	s.m, s.f, s.busy = s.g.deliverTrack(m, cmd)
	s.modal = ""
	s.after, s.level = footerNow(s.m), s.m.footer.Level()
	return s
}

func (s tracked) finish(t *testing.T) (Model, GitOpResultMsg) {
	t.Helper()
	if s.f == nil {
		t.Fatalf("nothing started (footer %q)", s.after)
	}
	return s.f.finish(s.m)
}

// refused asserts that nothing started, no confirmation is open and the footer says sentence at level.
func (s tracked) refused(t *testing.T, sentence string, level components.Level) {
	t.Helper()
	if s.f != nil || s.busy != nil {
		t.Fatalf("a write started: footer %q", s.after)
	}
	if s.m.switchConfirm != nil {
		t.Errorf("a confirmation is open for a refused tracking:\n%s", s.modal)
	}
	if !strings.HasPrefix(s.after, sentence) || s.level != level {
		t.Errorf("footer = %q at %v, want %q at %v", s.after, s.level, sentence, level)
	}
	if runs := s.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
}

// trackReads counts the reads of the tracking: what the press reads and what the Run reads again.
type trackReads struct{ fetch, tip, local atomic.Int32 }

func (c *trackReads) total() int { return int(c.fetch.Load() + c.tip.Load() + c.local.Load()) }

// countTrackReads wraps the three reads of the tracking of the model's reader, which must be the production one (or one
// the test replaced before): a test that replaces a read does it before this.
func countTrackReads(m *Model) *trackReads {
	c := &trackReads{}
	base := m.reads
	if base.remoteFetch != nil {
		m.reads.remoteFetch = func(ctx context.Context, repo string) (gitread.RemoteFetch, error) {
			c.fetch.Add(1)
			return base.remoteFetch(ctx, repo)
		}
	}
	if base.remoteTip != nil {
		m.reads.remoteTip = func(ctx context.Context, repo, full string) (string, bool, error) {
			c.tip.Add(1)
			return base.remoteTip(ctx, repo, full)
		}
	}
	if base.localBranch != nil {
		m.reads.localBranch = func(ctx context.Context, repo, name string) (gitread.Ref, bool, error) {
			c.local.Add(1)
			return base.localBranch(ctx, repo, name)
		}
	}
	return c
}

// trackCommands records, in the order they started, the starts of git by the second and the third command of a tracking:
// "set-upstream" for trackRun and "switch" for switchRun, with the Specs they were started with.
type trackCommands struct {
	mu    sync.Mutex
	order []string
	specs map[string][]gitexec.Spec
}

func (c *trackCommands) record(label string, s gitexec.Spec) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order = append(c.order, label)
	c.specs[label] = append(c.specs[label], s)
}

func (c *trackCommands) count(label string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.specs[label])
}

// countTrackCommands wraps trackRun and switchRun (global seams: no t.Parallel) and restores them when the test ends.
func countTrackCommands(t *testing.T) *trackCommands {
	t.Helper()
	c := &trackCommands{specs: map[string][]gitexec.Spec{}}
	oldTrack, oldSwitch := trackRun, switchRun
	trackRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		c.record("set-upstream", s)
		return oldTrack(ctx, s)
	}
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		c.record("switch", s)
		return oldSwitch(ctx, s)
	}
	t.Cleanup(func() { trackRun, switchRun = oldTrack, oldSwitch })
	return c
}

// stubTrackRun makes git answer the second command with a failure no repository can be made to produce on demand.
func stubTrackRun(t *testing.T, res gitexec.Result, err error) {
	t.Helper()
	old := trackRun
	trackRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return res, err }
	t.Cleanup(func() { trackRun = old })
}

// fakeRemoteBranch makes refs/remotes/<remote>/<name> at rev without any server: the tracking never contacts the remote, it
// reads the reference, so a repository that holds the reference and the remote's section of the configuration is the
// repository of the story. It returns the commit.
func fakeRemoteBranch(t *testing.T, r *gitrepo.Repo, remote, name, rev string) string {
	t.Helper()
	if r.Try("config", "--get", "remote."+remote+".url").Err != nil {
		rawGit(t, r, "remote", "add", remote, "/nonexistent/"+remote+".git")
	}
	tip := rawGit(t, r, "rev-parse", "--verify", rev+"^{commit}")
	rawGit(t, r, "update-ref", "refs/remotes/"+remote+"/"+name, tip)
	return tip
}

// withEvilRemote adds a remote whose refspec maps into refs/remotes/origin/*: two remotes now map into the references of
// origin, which git calls ambiguous and which the view must never resolve by guessing.
func withEvilRemote(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	rawGit(t, r, "remote", "add", "evil", r.Remotes["second"].Root)
	rawGit(t, r, "config", "--add", "remote.evil.fetch", "+refs/heads/*:refs/remotes/origin/*")
}

// trackedBranchIs asserts what a tracking leaves: the local branch at tip, its configuration and its upstream the line's own.
func trackedBranchIs(t *testing.T, r *gitrepo.Repo, local, remote, tip string) {
	t.Helper()
	if !branchExists(r, local) {
		t.Fatalf("the local branch %s was not made", local)
	}
	if got := branchOf(r, local); got != tip {
		t.Errorf("%s is at %s, want the commit of the line %s", local, got, tip)
	}
	cfg := branchConfig(r, local)
	for _, want := range []string{"branch." + local + ".remote " + remote, "branch." + local + ".merge refs/heads/" + local} {
		if !strings.Contains(cfg, want) {
			t.Errorf("the configuration lacks %q:\n%s", want, cfg)
		}
	}
	if got, want := upstreamOf(r, local), "refs/remotes/"+remote+"/"+local; got != want {
		t.Errorf("the upstream is %q, want %q", got, want)
	}
}

// openedWithoutTheRemotes is openedWritable with the reads of the tracking counted from the first one.
func openedWithoutTheRemotes(t *testing.T, root string) (Model, *trackReads) {
	t.Helper()
	var counted *trackReads
	m := openedTweaked(t, root, func(r *reader) {
		probe := Model{reads: *r}
		counted = countTrackReads(&probe)
		*r = probe.reads
	})
	return m, counted
}
