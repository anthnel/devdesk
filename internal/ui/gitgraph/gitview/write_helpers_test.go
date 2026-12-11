package gitview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// The tests of a write drive the model the way the router does: the start message is admitted by a
// registry, the Cmd of the write runs, its result is applied to the registry first and handed to the
// view second, and the registry's snapshot is fed back to the view after each change. The real
// router has its own tests (internal/app); this stands in for it so that the view's half is tested
// with real repositories and the real executor, and no more.

const testContext = "ctx"

// writable skips the tests of a write where writes are greyed (D211: only Linux and WSL2) or where
// the tests cannot run the real git as they must.
func writable(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "writes of the git view are greyed outside Linux and WSL2 (D211), and the tests run the real git")
}

// linux makes the view report the platform writes are allowed on, so a test of the machinery does not
// depend on the machine it runs on.
func linux(m Model) Model {
	m.reads.platform = func() (string, wslenv.Kind) { return "linux", wslenv.KindNone }
	return m
}

// openedWritable is opened with the platform of the writes.
func openedWritable(t *testing.T, repo string) Model {
	t.Helper()
	writable(t)
	isolate(t)
	m := linux(sized(New(repo)))
	return drive(t, m, m.Init())
}

// rig is the router of a test: the registry of the process and what it tells the view.
type rig struct {
	t   *testing.T
	reg *jobs.Registry
	// footer and level are what the view said when it took the last result, before the reads it
	// asked for ran (the footer's own expiry runs with them and clears the message).
	footer string
	level  components.Level
}

func newRig(t *testing.T) *rig { return &rig{t: t, reg: jobs.New()} }

// broadcast hands the registry's snapshot to the view, as jobsChanged does.
func (g *rig) broadcast(m Model) Model {
	m, _ = feed(g.t, m, jobs.ChangedMsg{Runs: g.reg.Snapshot(), Failures: g.reg.Failures(), Context: testContext})
	return m
}

// holder starts a run of another kind on the repository, as `ws` does for a sync.
func (g *rig) holder(m Model, kind jobs.Kind, repo string) (Model, jobs.JobID) {
	id := g.reg.Start(jobs.NewImmediateRun(kind, "ws", testContext, "x", repo))
	return g.broadcast(m), id
}

// inflight is a write the router admitted and whose Cmd has not run yet.
type inflight struct {
	g    *rig
	work tea.Cmd
}

// begin asks for a write, as a story's key handler does, and lets the router admit it. busy is the
// message the router answered instead when it refused to (nil when it admitted the run).
func (g *rig) begin(m Model, w Write) (Model, *inflight, tea.Msg) {
	g.t.Helper()
	m, cmd := m.startWriteM(g.t, w)
	return g.admit(m, cmd)
}

// pressed is begin for a key: the key is pressed in the view, and the router admits the run the key
// asked for, if it asked for one (nil inflight: the key said why it did not in the footer).
func (g *rig) pressed(m Model, key string) (Model, *inflight, tea.Msg) {
	g.t.Helper()
	m, cmd := press(g.t, m, key)
	return g.admit(m, cmd)
}

// admit is what the router does with the Cmd a key returned: it admits the start message as a run of
// the registry unless another run holds the repository.
func (g *rig) admit(m Model, cmd tea.Cmd) (Model, *inflight, tea.Msg) {
	g.t.Helper()
	var start jobs.StartMsg
	got := false
	for _, msg := range msgsOf(cmd) {
		if s, ok := msg.(jobs.StartMsg); ok {
			start, got = s, true
		}
	}
	if !got {
		return m, nil, nil // refused in Update: the footer says why
	}
	run := start.Run
	run.Context = testContext
	if start.Busy != nil && g.holds(run) {
		busy := start.Busy()
		m, _ = feed(g.t, m, busy)
		return m, nil, busy
	}
	g.reg.Start(run)
	m = g.broadcast(m)
	return m, &inflight{g: g, work: start.Work(testContext)}, nil
}

func (g *rig) holds(run jobs.Run) bool {
	for _, it := range run.Items {
		if len(jobs.HeldOn(g.reg.Snapshot(), it.Target)) > 0 {
			return true
		}
	}
	return false
}

// finish runs the Cmd of the write and settles its result: the registry first, the view second.
func (f *inflight) finish(m Model) (Model, GitOpResultMsg) {
	f.g.t.Helper()
	res, ok := f.work().(GitOpResultMsg)
	if !ok {
		f.g.t.Fatal("the write did not end with a GitOpResultMsg")
	}
	return f.g.settle(m, res), res
}

// settle applies a result to the registry, tells the view the registry changed, then hands the view
// the result and runs what it asks for (the reads of what the write touched).
func (g *rig) settle(m Model, res GitOpResultMsg) Model {
	g.t.Helper()
	g.reg.Apply(res.Transition())
	m = g.broadcast(m)
	m, cmd := feed(g.t, m, res)
	g.footer, g.level = footerNow(m), m.footer.Level()
	return drive(g.t, m, cmd)
}

// run is begin and finish for a write that is not held in flight.
func (g *rig) run(m Model, w Write) (Model, GitOpResultMsg) {
	g.t.Helper()
	m, f, busy := g.begin(m, w)
	if f == nil {
		g.t.Fatalf("the write did not start (busy answer %v), footer %q", busy, footerNow(m))
	}
	return f.finish(m)
}

func msgsOf(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, msgsOf(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

// startWriteM is startWrite with the model asserted.
func (m Model) startWriteM(t *testing.T, w Write) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.startWrite(w)
	got, ok := next.(Model)
	if !ok {
		t.Fatalf("startWrite returned %T", next)
	}
	return got, cmd
}

// counted is a write whose commands are counted: how many times the story's Run was called is how a
// test proves that nothing started.
type counted struct {
	Write
	calls *atomic.Int32
}

func count(w Write) counted {
	calls := new(atomic.Int32)
	inner := w.Run
	w.Run = func(ctx context.Context, repo string) (gitexec.Result, error) {
		calls.Add(1)
		return inner(ctx, repo)
	}
	return counted{Write: w, calls: calls}
}

// branchWrite is the test's action: it creates a branch at HEAD with one WriteLocal command, as the
// create branch action of a story will. It moves refs/heads/<name>, so the lock of that reference
// is looked for.
func branchWrite(name string) Write {
	return Write{
		Op:      keymap.ActCreateBranch,
		Refs:    []string{"refs/heads/" + name},
		Touched: RereadRefs | RereadCommits,
		Done:    "Created the branch",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return makeBranchAtHead(ctx, repo, name)
		},
	}
}

// makeBranchAtHead is the one shape of a creation the executor accepts (GG-28): `branch --no-track
// --end-of-options <name> <full hash>`, the hash being the one HEAD is at.
func makeBranchAtHead(ctx context.Context, repo, name string) (gitexec.Result, error) {
	head, err := gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}})
	if err != nil {
		return head, err
	}
	return gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"},
		Revs: []string{name, strings.TrimSpace(head.Stdout)}})
}

// stageWrite stages one path with one WriteLocal command: it writes the index, so it meets index.lock.
func plainStageWrite(path string) Write {
	return Write{
		Op:      keymap.ActStage,
		Touched: RereadStatus,
		Done:    "Staged the file",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.WriteLocal, Sub: "add", Paths: []string{path}})
		},
	}
}

// unstageWrite is a write that converts no file (`restore --staged` writes the index and no file of the work
// tree, and no filter driver runs on it): the action that stands in for "a write the LFS gate does not read about".
func plainUnstageWrite(path string) Write {
	return Write{
		Op:      keymap.ActUnstage,
		Touched: RereadStatus,
		Done:    "Unstaged the file",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.WriteLocal, Sub: "restore", Opts: []string{"--staged"}, Paths: []string{path}})
		},
	}
}

func branchExists(r *gitrepo.Repo, name string) bool {
	return r.Try("rev-parse", "--verify", "--quiet", "refs/heads/"+name).Err == nil
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func lockAt(t *testing.T, r *gitrepo.Repo, rel string) string {
	t.Helper()
	p := filepath.Join(r.GitDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func removeFile(t *testing.T, p string) {
	t.Helper()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

// gitlockHeld is the lock the probe found, as the reader's function returns it.
type gitlockHeld = gitlock.Held

// failingAudit is an audit that cannot read the configuration.
func failingAudit(context.Context, string) (gitaudit.Verdict, error) {
	return gitaudit.Verdict{}, errors.New("boom")
}
