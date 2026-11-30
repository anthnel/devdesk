package clusters

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a1 (DEVDESK-880), the machinery of a cluster creation: what the view must provide for the
// tests of this PR to compile. The plan is .claude/plans/2026-12-01-oc-63a-create-from-the-view-plan.md,
// sections 3 and 4.5. There is no form yet (63a2): a creation is started by a test that builds the
// value the form's Create button will build, here in a _test.go file. That is the one place, besides
// (*createForm).confirm of 63a2, where a confirmedCreation literal may be written (guard G11b, 63a2).
//
//	package clusters (internal/ui/clusters)
//	  type confirmedCreation struct { backend cluster.Backend; name cluster.Name; profile cluster.Profile }
//	  var operations *cluster.Lane                 // the process-wide lane, cluster.NewLane() (J2)
//	  var createContext func() (context.Context, context.CancelFunc) // 15 min (createTimeout), a seam
//	  var userHomeDir func() (string, error)       // os.UserHomeDir, a seam
//	  var relistAfter time.Duration                // cluster.NodesMayAppearWithin, a seam
//	  var now func() time.Time                     // time.Now, a seam
//	  const createTimeout = 15 * time.Minute
//	  const reasonDetecting = "The cluster tool is still being detected"
//	  func (m Model) startCreation(c confirmedCreation) (tea.Model, tea.Cmd)
//	  func waitForLaneCmd(ctx context.Context, c confirmedCreation) tea.Cmd
//	  func runCreationCmd(c confirmedCreation, release func()) tea.Cmd
//	  type ClusterCreateStartedMsg struct{ creation confirmedCreation; release func() }
//	    (Transition() jobs.Transition, Next() tea.Cmd: jobs.Reporter and jobs.Continuer)
//	  type ClusterCreatedMsg struct{ Name cluster.Name; Err error }   (Transition(): jobs.Reporter)
//	  type clustersRelistMsg struct{ name cluster.Name }
//	  Model fields: runs []jobs.Run, failures []jobs.Failure, jobsContext string, selectAfterList string
//	  Model methods: handleJobsChanged, handleCreated, refreshActivity, creationLine() (components.Status, bool),
//	                 beingCreated(name string) bool
//	  ClusterRow: an unexported field `activity indicator.State`, read by the activity column

// ── The seams ────────────────────────────────────────────────────────────────

// useLane gives the test a lane of its own: the process-wide one would carry a creation from one test
// into the next. Global state, no t.Parallel.
func useLane(t *testing.T) {
	t.Helper()
	previous := operations
	operations = cluster.NewLane()
	t.Cleanup(func() { operations = previous })
}

// useCreateContext replaces the context Create runs in (production: 15 minutes).
func useCreateContext(t *testing.T, f func() (context.Context, context.CancelFunc)) {
	t.Helper()
	previous := createContext
	createContext = f
	t.Cleanup(func() { createContext = previous })
}

// useHome replaces os.UserHomeDir for the creation chain; calls counts how often it was asked.
func useHome(t *testing.T, home string, err error) (calls *int) {
	t.Helper()
	previous := userHomeDir
	calls = new(int)
	userHomeDir = func() (string, error) { *calls++; return home, err }
	t.Cleanup(func() { userHomeDir = previous })
	return calls
}

// useNow stands the clock of the footer still.
func useNow(t *testing.T, at time.Time) {
	t.Helper()
	previous := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = previous })
}

// useRelistAfter shortens the delay of the second read after a failed creation.
func useRelistAfter(t *testing.T, d time.Duration) {
	t.Helper()
	previous := relistAfter
	relistAfter = d
	t.Cleanup(func() { relistAfter = previous })
}

// ── What the Create button will freeze ───────────────────────────────────────

// profileFor is a valid profile: one control plane and a worker, a port on the loopback.
func profileFor(name string) cluster.Profile {
	return cluster.Profile{
		Name:       name,
		Nodes:      []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleWorker}},
		Ports:      []cluster.PortMapping{{HostPort: 8080, NodePort: 80, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "TCP"}},
		APIAddress: netip.MustParseAddr("127.0.0.1"),
	}
}

// nameOfCluster parses a new cluster name.
func nameOfCluster(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName(s)
	if err != nil {
		t.Fatalf("ParseNewName(%q): %v", s, err)
	}
	return n
}

// confirmedFor builds what the form's Create button freezes, in a _test.go file.
func confirmedFor(t testing.TB, b cluster.Backend, name string, profile cluster.Profile) confirmedCreation {
	t.Helper()
	return confirmedCreation{backend: b, name: nameOfCluster(t, name), profile: profile}
}

// startOf runs startCreation and returns the registration the router would receive.
func startOf(t *testing.T, m Model, c confirmedCreation) (Model, jobs.StartMsg) {
	t.Helper()
	next, cmd := m.startCreation(c)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("startCreation returned %T, want clusters.Model", next)
	}
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatal("startCreation asked the router for no run (no jobs.StartMsg)")
	}
	return model, start
}

// startedBy runs the Work of a registration: it waits for the lane, then says the creation started.
func startedBy(t *testing.T, start jobs.StartMsg) ClusterCreateStartedMsg {
	t.Helper()
	msg := testutil.Msg(start.Work("ctx"))
	started, ok := msg.(ClusterCreateStartedMsg)
	if !ok {
		t.Fatalf("the work answered %T, want ClusterCreateStartedMsg", msg)
	}
	return started
}

// createdBy runs the next step of a started creation and returns its outcome.
func createdBy(t *testing.T, started ClusterCreateStartedMsg) ClusterCreatedMsg {
	t.Helper()
	msg := testutil.Msg(started.Next())
	created, ok := msg.(ClusterCreatedMsg)
	if !ok {
		t.Fatalf("the creation answered %T, want ClusterCreatedMsg", msg)
	}
	return created
}

// laneIsFree reports whether the lane can be taken at once (it is given back at once when it can).
func laneIsFree(t *testing.T) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := operations.Acquire(ctx)
	if err != nil {
		return false
	}
	release()
	return true
}

// laneIsHeld reports whether the lane stays taken for a short while (a wait that ends by its deadline).
func laneIsHeld(t *testing.T) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	release, err := operations.Acquire(ctx)
	if err == nil {
		release()
		return false
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// ── Models ───────────────────────────────────────────────────────────────────

// loadedOn is a model that was answered with fake and whose first read delivered rows.
func loadedOn(t *testing.T, fake *clustertest.Fake, rows ...ClusterRow) Model {
	t.Helper()
	m, _ := step(t, newModel(t), answerOf(fake, prereqOK()))
	if m.listSeq == 0 {
		t.Fatal("the answer started no read")
	}
	return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
}

// ── The registry, as the router would broadcast it ───────────────────────────

// registryAt is a registry whose clock the test moves.
type registryAt struct {
	*jobs.Registry
	clock time.Time
}

func newRegistryAt(at time.Time) *registryAt {
	r := &registryAt{Registry: jobs.New(), clock: at}
	r.SetClock(func() time.Time { return r.clock })
	return r
}

// provision admits a creation of name in a context, queued.
func (r *registryAt) provision(contextName, name string) jobs.JobID {
	n, err := cluster.ParseNewName(name)
	if err != nil {
		panic(err)
	}
	run := jobs.NewRun(jobs.KindProvision, command.ViewClusters, contextName, name, n.JobTarget()).
		WithDisplay(n.JobTarget(), n.JobDisplay())
	return r.Start(run)
}

// start moves the creation to running at the registry's clock.
func (r *registryAt) start(id jobs.JobID, name string) {
	r.Advance(id, mustParse(name).JobTarget(), jobs.ItemRunning, "")
}

// finish settles the creation.
func (r *registryAt) finish(id jobs.JobID, name string, state jobs.ItemState, detail string) {
	r.Advance(id, mustParse(name).JobTarget(), state, detail)
}

// changed is the broadcast of the registry to a view of a context.
func (r *registryAt) changed(contextName string) jobs.ChangedMsg {
	return jobs.ChangedMsg{Runs: r.Snapshot(), Failures: r.Failures(), Context: contextName}
}

// mustParse parses a cluster name a test wrote itself.
func mustParse(name string) cluster.Name {
	n, err := cluster.ParseNewName(name)
	if err != nil {
		panic(err)
	}
	return n
}

// ── Words ────────────────────────────────────────────────────────────────────

// toolWord is the guard G10's word, at the word and in any case: no text of the creation holds it.
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)
