package app

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/clusters"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65a (DEVDESK-883), step A5: the router's half of a cluster deletion. It is the half of a creation
// (cluster_create_routing_test.go) for a run of kind delete: a deletion outlives the view that started it,
// because the step that runs it holds the cluster lane; the router runs that step whether a view is there
// or not and gives the lane back when the run was cancelled meanwhile; and the outcome reaches the registry
// whatever screen is up.
//
// Needs, to go green (internal/app/app.go): a case
// `clusters.ClusterDeleteStartedMsg, clusters.ClusterDeletedMsg` -> a.routeWork(command.ViewClusters, msg).
//
// The router cannot build the value a deletion is made of (confirmedDeletion is not exported, plan R4): the
// generic message below proves the mechanism for the kind delete, and the real chain, key by key, is 65b's.

// deleteStepMsg is a message that reports on a deletion, carries a next step and can be abandoned: what
// ClusterDeleteStartedMsg is, with counters.
type deleteStepMsg struct {
	target    string
	state     jobs.ItemState
	ran       *atomic.Int32
	abandoned *atomic.Int32
}

func (m deleteStepMsg) Abandon() {
	if m.abandoned != nil {
		m.abandoned.Add(1)
	}
}

func (m deleteStepMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindDelete, Target: m.target, State: m.state}
}

func (m deleteStepMsg) Next() tea.Cmd {
	return func() tea.Msg {
		m.ran.Add(1)
		return nextRan{}
	}
}

var (
	_ jobs.Reporter  = deleteStepMsg{}
	_ jobs.Continuer = deleteStepMsg{}
	_ jobs.Abandoner = deleteStepMsg{}

	// The real messages of a deletion: the router runs the first, or gives its lane back.
	_ jobs.Reporter  = clusters.ClusterDeleteStartedMsg{}
	_ jobs.Continuer = clusters.ClusterDeleteStartedMsg{}
	_ jobs.Abandoner = clusters.ClusterDeleteStartedMsg{}
	_ jobs.Reporter  = clusters.ClusterDeletedMsg{}
)

// deleteApp is a router that holds one queued deletion of dev, as the router admits it.
func deleteApp(t *testing.T) (*App, *int) {
	t.Helper()
	a := routerAt(t, &bareView{}, 180, 40)
	cut := 0
	run := jobs.NewRun(jobs.KindDelete, command.ViewClusters, "", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")
	a.handleStartJobs(jobs.StartMsg{Run: run, Cancel: func() { cut++ }})
	return a, &cut
}

func TestTheNextStepOfADeletionRunsAfterTheViewsAreDestroyed(t *testing.T) {
	a, _ := deleteApp(t)
	a.createView(command.ViewClusters)
	a.reinitializeViews() // a context switch: every view is built again
	if _, present := a.views[command.ViewClusters]; present {
		t.Fatal("setup: the clusters view survived the rebuild")
	}
	var ran atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, deleteStepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran})
	testutil.Msgs(cmd)

	if got := itemOfDev(t, a).State; got != jobs.ItemRunning {
		t.Errorf("item = %q, want running: the transition is applied before anything else", got)
	}
	if ran.Load() != 1 {
		t.Errorf("the next step ran %d times after a rebuild of the views, want once: the deletion would never go out, and its lane would stay taken", ran.Load())
	}
}

// A run cancelled from `:jobs` between the end of Acquire and the arrival of the start message must not
// delete: the lane the step holds is given back by Abandon.
func TestADeletionCancelledFromJobsNeitherRunsNorKeepsTheLane(t *testing.T) {
	a, _ := deleteApp(t)
	a.jobs.Cancel(a.jobs.Snapshot()[0].ID)
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, deleteStepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 0 || abandoned.Load() != 1 {
		t.Errorf("next ran %d times and Abandon %d times for a cancelled deletion, want 0 and 1", ran.Load(), abandoned.Load())
	}
	if got := itemOfDev(t, a).State; got != jobs.ItemSkipped {
		t.Errorf("item = %q, want it left skipped: the late start message does not resurrect it", got)
	}
}

func TestADeletionTheRegistryDoesNotHoldIsAbandoned(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, deleteStepMsg{target: "cluster:ghost", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 0 || abandoned.Load() != 1 {
		t.Errorf("next ran %d times and Abandon %d times for a run the registry does not hold, want 0 and 1", ran.Load(), abandoned.Load())
	}
}

func TestAMatchingDeletionRunsItsNextStepAndDoesNotAbandon(t *testing.T) {
	a, _ := deleteApp(t)
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, deleteStepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 1 || abandoned.Load() != 0 {
		t.Errorf("next ran %d times and Abandon %d times, want 1 and 0", ran.Load(), abandoned.Load())
	}
}

// ── The messages of a deletion are routed by routeWork ───────────────────────

// routedByRouteWork lists the names of the messages that a case of the router sends through routeWork: a
// case that lists a message must call routeWork, on any screen. Without the case the message goes to the
// view on screen (the default), so the registry never hears the outcome and the run stays `running` for the
// session, and the lane is held by nobody who can give it back.
func routedByRouteWork(t *testing.T) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			clause, ok := n.(*ast.CaseClause)
			if !ok {
				return true
			}
			routed := false
			for _, stmt := range clause.Body {
				ast.Inspect(stmt, func(m ast.Node) bool {
					if call, ok := m.(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "routeWork" {
							routed = true
						}
					}
					return true
				})
			}
			for _, expr := range clause.List {
				if sel, ok := expr.(*ast.SelectorExpr); ok && routed {
					found[sel.Sel.Name] = true
				}
			}
			return true
		})
	}
	return found
}

func TestTheDeletionMessagesAreRoutedByRouteWork(t *testing.T) {
	routed := routedByRouteWork(t)
	for _, msg := range []string{"ClusterDeleteStartedMsg", "ClusterDeletedMsg"} {
		if !routed[msg] {
			t.Errorf("no case of the router sends clusters.%s through routeWork", msg)
		}
	}
}

// The outcome reaches the registry whatever screen is up and whether or not the clusters view exists.
func TestADeletionOutcomeReachesTheRegistryWhateverScreenIsUp(t *testing.T) {
	dev := mustName(t, "dev")
	for _, tc := range []struct {
		name       string
		err        error
		wantState  jobs.ItemState
		wantDetail string
	}{
		{"done", nil, jobs.ItemDone, ""},
		{"failed", cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "secret cause", nil), jobs.ItemFailed, cluster.MsgFailed},
		{"timed out", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.MsgDeleteTimeout},
		{"unsafe kubeconfig", cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "", nil), jobs.ItemFailed, cluster.KubeconfigUnsafeMessage(dev)},
		{"skipped", context.Canceled, jobs.ItemSkipped, jobs.CancelledDetail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := deleteApp(t)

			a.Update(clusters.ClusterDeletedMsg{Name: dev, Err: tc.err})

			item := itemOfDev(t, a)
			if item.State != tc.wantState || item.Detail != tc.wantDetail {
				t.Errorf("item = %s %q, want %s %q: the outcome did not reach the registry", item.State, item.Detail, tc.wantState, tc.wantDetail)
			}
			if tc.wantState == jobs.ItemFailed {
				failures := a.jobs.Failures()
				if len(failures) != 1 || failures[0].Kind != jobs.KindDelete || failures[0].Target != "cluster:dev" || failures[0].Detail != tc.wantDetail {
					t.Errorf("failure memory = %+v, want the deletion of dev with %q", failures, tc.wantDetail)
				}
			}
		})
	}
}

// A deletion that worked forgets the failure of the creation of the same cluster in the router's registry,
// the one `:jobs` and the progress bar read: the row of a cluster that is gone is not marked.
func TestASuccessfulDeletionForgetsTheFailedCreationOfThatCluster(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	for _, name := range []string{"dev", "dev-2"} {
		target := "cluster:" + name
		a.handleStartJobs(jobs.StartMsg{Run: jobs.NewRun(jobs.KindProvision, command.ViewClusters, "", name, target).WithDisplay(target, "cluster '"+name+"'")})
	}
	for _, run := range a.jobs.Snapshot() {
		target := run.Items[0].Target
		a.jobs.Advance(run.ID, target, jobs.ItemRunning, "")
		a.jobs.Advance(run.ID, target, jobs.ItemFailed, "creation failed")
	}
	if got := len(a.jobs.Failures()); got != 2 {
		t.Fatalf("setup: %d failures, want 2", got)
	}
	a.handleStartJobs(jobs.StartMsg{Run: jobs.NewRun(jobs.KindDelete, command.ViewClusters, "", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")})

	a.Update(clusters.ClusterDeletedMsg{Name: mustName(t, "dev")})

	var left []string
	for _, f := range a.jobs.Failures() {
		left = append(left, f.Target)
	}
	if len(left) != 1 || left[0] != "cluster:dev-2" {
		t.Errorf("failures after the deletion of dev = %v, want only the one of dev-2", left)
	}
}

// ── A deletion is never abandoned ────────────────────────────────────────────

func TestNoRebuildOfTheViewsAbandonsADeletion(t *testing.T) {
	for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
		for name, rebuild := range map[string]func(*App){
			"a context switch":       func(a *App) { a.reinitializeViews() },
			"a saved configuration":  func(a *App) { a.rebuildViews() },
			"the abandon of a batch": func(a *App) { a.abandonBatches() },
		} {
			t.Run(string(state)+" after "+name, func(t *testing.T) {
				a, cut := deleteApp(t)
				if state == jobs.ItemRunning {
					a.jobs.Advance(a.jobs.Snapshot()[0].ID, "cluster:dev", jobs.ItemRunning, "")
				}

				rebuild(a)

				run := a.jobs.Snapshot()[0]
				if run.Cancelled() || *cut != 0 {
					t.Errorf("the deletion was cancelled by %s (cancelled %v, queue context cut %d times)", name, run.Cancelled(), *cut)
				}
				if got := run.Items[0].State; got != state {
					t.Errorf("item = %q after %s, want it left %q", got, name, state)
				}
				if run.Finished() {
					t.Errorf("the run reads %q: a deletion continues on the engine", run.State())
				}
			})
		}
	}
}

// ── The footer ───────────────────────────────────────────────────────────────

// The sentence of a bilan set while the user is elsewhere leaves with its own timer, as the one of a creation.
func TestADeletionBilanOffScreenLeavesWithItsOwnTimer(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	a.createView(command.ViewClusters)
	if _, ok := a.views[command.ViewClusters].(clusters.Model); !ok {
		t.Fatalf("setup: the clusters view is %T", a.views[command.ViewClusters])
	}

	expiry := answeredOffScreen(t, a, clusters.ClusterDeletedMsg{Name: mustName(t, "dev")})

	wantLineLeaves(t, a, func() string { return clustersFooterOf(a) }, "Deleted cluster 'dev'", expiry)
}

func TestAFailedDeletionBilanOffScreenAlsoLeavesWithItsOwnTimer(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	a.createView(command.ViewClusters)
	dev := mustName(t, "dev")
	err := cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil)

	expiry := answeredOffScreenBesidesTheRelist(t, a, clusters.ClusterDeletedMsg{Name: dev, Err: err})

	wantLineLeaves(t, a, func() string { return clustersFooterOf(a) },
		"Failed to delete cluster 'dev' — "+cluster.MsgDeleteTimeout, expiry)
}

// answeredOffScreenBesidesTheRelist is answeredOffScreen for an answer that also schedules the delayed read of
// a deletion that timed out (cluster.NodesMayAppearWithin, 30 s, a seam this package cannot reach): running
// that Cmd to its end, as testutil.Msgs does, made this one test wait 30 s for real. The Cmds run side by side
// and the ones still running after unansweredWithin are counted rather than awaited: exactly one may be, the
// relist, so a second Cmd that does not answer (a footer expiry on a real timer included) still fails.
func answeredOffScreenBesidesTheRelist(t *testing.T, a *App, msg tea.Msg) components.ClearFooterMsg {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	_, cmd := a.update(msg)
	got, pending := boundedMsgs(cmd, unansweredWithin)
	var clears []components.ClearFooterMsg
	for _, m := range got {
		if c, ok := m.(components.ClearFooterMsg); ok {
			clears = append(clears, c)
		}
	}
	if len(clears) != 1 {
		t.Fatalf("the answer armed %d footer expiries (%v), want exactly one", len(clears), clears)
	}
	if pending != 1 {
		t.Fatalf("%d Cmds of the answer were still running after %v, want exactly one (the delayed read of a deletion that timed out)", pending, unansweredWithin)
	}
	return clears[0]
}

// unansweredWithin bounds the wait of boundedMsgs: far above a FastTimers expiry, far below the relist.
const unansweredWithin = 2 * time.Second

// boundedMsgs runs cmd, a batch's Cmds side by side, and returns the messages that came back within d and the
// number of Cmds that had not answered by then (their goroutines end on their own).
func boundedMsgs(cmd tea.Cmd, d time.Duration) ([]tea.Msg, int) {
	if cmd == nil {
		return nil, 0
	}
	answer := make(chan tea.Msg, 1)
	go func() { answer <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-answer:
	case <-time.After(d):
		return nil, 1
	}
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		if msg == nil {
			return nil, 0
		}
		return []tea.Msg{msg}, 0
	}
	type result struct {
		msgs    []tea.Msg
		pending int
	}
	results := make([]result, len(batch))
	var wg sync.WaitGroup
	for i, c := range batch {
		wg.Add(1)
		go func() { defer wg.Done(); r, p := boundedMsgs(c, d); results[i] = result{r, p} }()
	}
	wg.Wait()
	var out []tea.Msg
	pending := 0
	for _, r := range results {
		out = append(out, r.msgs...)
		pending += r.pending
	}
	return out, pending
}

// A deletion that ends while the user is in the dashboard does not move them anywhere.
func TestADeletionOutcomeDoesNotChangeTheScreen(t *testing.T) {
	a, _ := deleteApp(t)
	a.Update(clusters.ClusterDeletedMsg{Name: mustName(t, "dev")})
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s, want the dashboard: a bilan never takes the screen", a.currentView)
	}
}
