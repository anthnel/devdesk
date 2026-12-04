package clusters

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The machinery of a cluster stop and start (OC-70, DEVDESK-888). There is no key yet: a stop or a start is
// started by a test that builds the value the gesture will build, here in a _test.go file. That is the one
// place, besides the gesture that comes with the `K` key, where a confirmedPower literal may be written.
//
// The pieces the tests drive: confirmedPower (power_run.go), startPower, waitForLaneToPowerCmd, runPowerCmd (the
// one Stop / Start call), ClusterPowerStartedMsg and ClusterPowerDoneMsg (jobs.Reporter; the first also a
// jobs.Continuer and a jobs.Abandoner, with no Cancel), the name held by the view from startPower to the
// outcome (powering, poweringOp), and the pending word of a ClusterRow ("stopping" / "starting") that stateCell
// shows while the registry copy holds a running stop or start of the cluster.

// ── The seams ────────────────────────────────────────────────────────────────

// usePowerContext replaces the context a stop or a start runs in (production: 2 and 3 minutes).
func usePowerContext(t *testing.T, f func(op cluster.Operation) (context.Context, context.CancelFunc)) {
	t.Helper()
	previous := powerContext
	powerContext = f
	t.Cleanup(func() { powerContext = previous })
}

// ── A backend that stops and starts ──────────────────────────────────────────

// stoppable is a backend of tested caps that also stops and starts its clusters (clustertest.Stopping).
func stoppable(clusters ...cluster.Cluster) *clustertest.Stopping {
	s := clustertest.NewStopping(clusters...)
	s.Caps = testCaps()
	s.Caps.Operations = append(slices.Clone(s.Caps.Operations), cluster.OpStop, cluster.OpStart)
	s.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
	return s
}

// powerOps are the two operations of the chain, with the words the screen and the registry use for each.
var powerOps = []struct {
	op      cluster.Operation
	kind    jobs.Kind
	word    string // `stop`, `start`: the verb of the type and of the failure sentence
	running string // `Stopping`
	waiting string // `Waiting to stop`
	past    string // `Stopped`
}{
	{cluster.OpStop, jobs.KindStop, "stop", "Stopping", "Waiting to stop", "Stopped"},
	{cluster.OpStart, jobs.KindStart, "start", "Starting", "Waiting to start", "Started"},
}

// ── What the gesture will freeze ─────────────────────────────────────────────

// confirmedPowerFor builds what the choice of `Stop cluster` / `Start cluster` freezes, in a _test.go file.
func confirmedPowerFor(t testing.TB, b cluster.Backend, name string, op cluster.Operation) confirmedPower {
	t.Helper()
	return confirmedPower{backend: b, name: existingName(t, name), op: op}
}

// startPowerOf runs startPower and returns the registration the router would receive.
func startPowerOf(t *testing.T, m Model, c confirmedPower) (Model, jobs.StartMsg) {
	t.Helper()
	next, cmd := m.startPower(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startPower returned %T, want clusters.Model", next)
	}
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("startPower asked the router for no run (no jobs.StartMsg); footer %q", model.footer.Text())
	}
	return model, start
}

// powerStartedBy runs the Work of a registration: it waits for the lane, then says the stop or start began.
func powerStartedBy(t *testing.T, start jobs.StartMsg) ClusterPowerStartedMsg {
	t.Helper()
	if start.Work == nil {
		t.Fatal("the registration has no Work")
	}
	msg := testutil.Msg(start.Work(ctxName))
	started, ok := msg.(ClusterPowerStartedMsg)
	if !ok {
		t.Fatalf("the work answered %T, want ClusterPowerStartedMsg", msg)
	}
	return started
}

// poweredBy runs the next step of a started stop or start and returns its outcome.
func poweredBy(t *testing.T, started ClusterPowerStartedMsg) ClusterPowerDoneMsg {
	t.Helper()
	cmd := started.Next()
	if cmd == nil {
		t.Fatal("Next() = nil: the call would never go out")
	}
	msg := testutil.Msg(cmd)
	done, ok := msg.(ClusterPowerDoneMsg)
	if !ok {
		t.Fatalf("the step answered %T, want ClusterPowerDoneMsg", msg)
	}
	return done
}

// refusedPower runs startPower and requires a Warn with exactly want, and no registration.
func refusedPower(t *testing.T, m Model, c confirmedPower, want string) Model {
	t.Helper()
	next, cmd := m.startPower(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startPower returned %T, want clusters.Model", next)
	}
	if start, registered := testutil.MsgOf[jobs.StartMsg](cmd); registered {
		t.Fatalf("a power that must be refused registered a run: %+v", start.Run)
	}
	if got := model.footer.Text(); got != want {
		t.Errorf("footer = %q, want exactly %q", got, want)
	}
	if model.footer.Level() != components.LevelWarning {
		t.Errorf("level = %v, want Warn: nothing failed, the action cannot be honored as asked", model.footer.Level())
	}
	return model
}

// powerAccepted reports whether the model registers a run for c.
func powerAccepted(t *testing.T, m Model, c confirmedPower) bool {
	t.Helper()
	_, cmd := m.startPower(c)
	_, registered := testutil.MsgOf[jobs.StartMsg](cmd)
	return registered
}

// waitForPowerCalls waits, bounded, until the journal of the stopping fake holds n calls.
func waitForPowerCalls(t *testing.T, s *clustertest.Stopping, n int) {
	t.Helper()
	deadline := time.Now().Add(chainBound)
	for len(s.PowerCalls()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("the backend saw %d power calls after %v, want %d", len(s.PowerCalls()), chainBound, n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ── The registry, as the router would broadcast it ───────────────────────────

// power admits a stop or a start of name in a context, queued.
func (r *registryAt) power(contextName string, kind jobs.Kind, name string) jobs.JobID {
	n := mustExisting(name)
	run := jobs.NewRun(kind, command.ViewClusters, contextName, name, n.JobTarget()).
		WithDisplay(n.JobTarget(), n.JobDisplay())
	return r.Start(run)
}

// startPowered moves the stop or start to running at the registry's clock.
func (r *registryAt) startPowered(id jobs.JobID, name string) {
	r.Advance(id, mustExisting(name).JobTarget(), jobs.ItemRunning, "")
}

// finishPowered settles the stop or start.
func (r *registryAt) finishPowered(id jobs.JobID, name string, state jobs.ItemState, detail string) {
	r.Advance(id, mustExisting(name).JobTarget(), state, detail)
}

// ── Reading the State column ─────────────────────────────────────────────────

// stateOf is the text of the State cell of the row named name, as the datatable built it (Rule 122).
func stateOf(t *testing.T, m Model, name string) string {
	t.Helper()
	names, cells := namesOf(m), cellsOf(m)
	i := slices.Index(names, name)
	if i < 0 || i >= len(cells) || len(cells[i]) == 0 {
		t.Fatalf("no row %q in %q", name, names)
	}
	return cells[i][len(cells[i])-1]
}
