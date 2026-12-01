package app

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/clusters"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a1 (DEVDESK-880), step 7: the router's half of a cluster creation. A creation outlives the
// view that started it (a context switch or a saved configuration destroys every view, plan J7, J8): the
// router runs the next step of a message that has one, whether or not a view is there to hear it, and
// a creation is never abandoned the way a batch of containers is.
//
// Needs, to go green (internal/app):
//
//	jobs.go  routeWork: after applying the Transition, ALWAYS add Next() of a jobs.Continuer to the
//	         commands it returns (even when Apply found no run), then route the message to the view
//	app.go   a case `clusters.ClusterCreateStartedMsg, clusters.ClusterCreatedMsg` ->
//	         a.routeWork(command.ViewClusters, msg); routeFooterClear also reaches command.ViewClusters
//
// The router cannot build the value a creation is made of (confirmedCreation is not exported, plan
// B1): the generic message below proves the mechanism, and the real chain, key by key, is 63a2's test
// (TestACreationOutlivesAContextSwitch).

// stepMsg is a message that reports on a provision, carries a next step and can be abandoned: what
// ClusterCreateStartedMsg is, with counters. Next() is only called for a message whose run the router
// found (Apply); otherwise Abandon() gives back what the step would have owned (review of 63a1, A).
type stepMsg struct {
	target    string
	state     jobs.ItemState
	ran       *atomic.Int32
	abandoned *atomic.Int32
}

func (m stepMsg) Abandon() {
	if m.abandoned != nil {
		m.abandoned.Add(1)
	}
}

func (m stepMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindProvision, Target: m.target, State: m.state}
}

type nextRan struct{}

func (m stepMsg) Next() tea.Cmd {
	return func() tea.Msg {
		m.ran.Add(1)
		return nextRan{}
	}
}

// plainStep is a Reporter and a Continuer that cannot be abandoned.
type plainStep struct {
	target string
	ran    *atomic.Int32
}

func (m plainStep) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindProvision, Target: m.target, State: jobs.ItemRunning}
}

func (m plainStep) Next() tea.Cmd {
	return func() tea.Msg { m.ran.Add(1); return nextRan{} }
}

var (
	_ jobs.Reporter  = stepMsg{}
	_ jobs.Continuer = stepMsg{}
	_ jobs.Abandoner = stepMsg{}
	_ jobs.Reporter  = plainStep{}
	_ jobs.Continuer = plainStep{}

	// The real message of a creation is all three: the router runs it, or gives its lane back.
	_ jobs.Reporter  = clusters.ClusterCreateStartedMsg{}
	_ jobs.Continuer = clusters.ClusterCreateStartedMsg{}
	_ jobs.Abandoner = clusters.ClusterCreateStartedMsg{}
)

// provisionApp is a router that holds one queued provision of dev, as the router admits it.
func provisionApp(t *testing.T) (*App, *int) {
	t.Helper()
	a := routerAt(t, &bareView{}, 180, 40)
	cut := 0
	run := jobs.NewRun(jobs.KindProvision, command.ViewClusters, "", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")
	a.handleStartJobs(jobs.StartMsg{Run: run, Cancel: func() { cut++ }})
	return a, &cut
}

func itemOfDev(t *testing.T, a *App) jobs.Item {
	t.Helper()
	snap := a.jobs.Snapshot()
	if len(snap) != 1 || len(snap[0].Items) != 1 {
		t.Fatalf("registry = %+v, want one run of one item", snap)
	}
	return snap[0].Items[0]
}

func TestRouteWorkRunsTheNextStepOfAContinuer(t *testing.T) {
	a, _ := provisionApp(t)
	if _, present := a.views[command.ViewClusters]; present {
		t.Fatal("setup: the clusters view exists, the test is about a view that does not")
	}
	var ran atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran})

	if got := itemOfDev(t, a).State; got != jobs.ItemRunning {
		t.Errorf("item = %q, want running: the transition is applied before anything else", got)
	}
	var seen bool
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(nextRan); ok {
			seen = true
		}
	}
	if !seen || ran.Load() != 1 {
		t.Errorf("the next step ran %d times (seen %v), want once: a creation whose view is gone would keep its lane for ever", ran.Load(), seen)
	}
}

// Review of 63a1, A (decision J7 changed, validated): Next() runs ONLY when Apply found the run and moved
// it. A run that no longer matches was cancelled from `:jobs` between the end of Acquire and the arrival of
// the start message: running Create then would start a cluster the user cancelled. The lane the step
// holds is given back by Abandon() instead.
func TestRouteWorkDoesNotRunNextWhenNoRunMatchesButAbandonsIt(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40) // the registry holds nothing
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:ghost", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 0 {
		t.Errorf("the next step ran %d times for a run the registry does not hold, want 0: Create would start a cluster nobody asked for", ran.Load())
	}
	if abandoned.Load() != 1 {
		t.Errorf("Abandon ran %d times, want once: the lane the step holds would stay taken for ever", abandoned.Load())
	}
}

func TestARunCancelledFromJobsNeitherRunsNorKeepsTheLane(t *testing.T) {
	a, _ := provisionApp(t)
	a.jobs.Cancel(a.jobs.Snapshot()[0].ID) // `K` in :jobs, while the start message was on its way
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 0 || abandoned.Load() != 1 {
		t.Errorf("next ran %d times and Abandon %d times for a cancelled run, want 0 and 1", ran.Load(), abandoned.Load())
	}
	if got := itemOfDev(t, a).State; got != jobs.ItemSkipped {
		t.Errorf("item = %q, want it left skipped: the late start message does not resurrect it", got)
	}
}

// A run the router did advance runs its step and abandons nothing.
func TestAMatchingRunRunsNextAndDoesNotAbandon(t *testing.T) {
	a, _ := provisionApp(t)
	var ran, abandoned atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
	testutil.Msgs(cmd)

	if ran.Load() != 1 || abandoned.Load() != 0 {
		t.Errorf("next ran %d times and Abandon %d times, want 1 and 0", ran.Load(), abandoned.Load())
	}
}

// A Continuer that cannot be abandoned and has no run is left alone: nothing runs, nothing panics.
func TestAContinuerWithNoRunAndNoAbandonIsDropped(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	var ran atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, plainStep{target: "cluster:ghost", ran: &ran})
	testutil.Msgs(cmd)

	if ran.Load() != 0 {
		t.Errorf("the next step ran %d times with no run to apply to, want 0", ran.Load())
	}
}

func TestRouteWorkHandsTheContinuerToTheViewToo(t *testing.T) {
	a, _ := provisionApp(t)
	view := &bareView{}
	a.views[command.ViewClusters] = view
	var ran atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran})
	testutil.Msgs(cmd)

	got := 0
	for _, msg := range view.received {
		if _, ok := msg.(stepMsg); ok {
			got++
		}
	}
	if got != 1 {
		t.Errorf("the view received the message %d times, want once (the broadcast of the registry is another message)", got)
	}
	if ran.Load() != 1 {
		t.Errorf("the next step ran %d times with the view present, want once", ran.Load())
	}
}

// After the views are destroyed (the view that began the creation no longer exists) the step still runs.
func TestTheNextStepRunsAfterTheViewsAreDestroyed(t *testing.T) {
	a, _ := provisionApp(t)
	a.createView(command.ViewClusters)
	a.reinitializeViews()
	if _, present := a.views[command.ViewClusters]; present {
		t.Fatal("setup: the clusters view survived the rebuild")
	}
	var ran atomic.Int32

	_, cmd := a.routeWork(command.ViewClusters, stepMsg{target: "cluster:dev", state: jobs.ItemRunning, ran: &ran})
	testutil.Msgs(cmd)

	if ran.Load() != 1 {
		t.Errorf("the next step ran %d times after a rebuild of the views, want once", ran.Load())
	}
}

// A Reporter that is not a Continuer adds no step: what the router did before stays as it was.
func TestAReporterThatIsNotAContinuerAddsNoStep(t *testing.T) {
	a, _ := provisionApp(t)
	_, cmd := a.routeWork(command.ViewClusters, clusters.ClusterCreatedMsg{Name: mustName(t, "dev")})
	for _, msg := range testutil.Msgs(cmd) {
		if _, isNext := msg.(nextRan); isNext {
			t.Errorf("an outcome produced %T", msg)
		}
	}
}

func mustName(t *testing.T, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// ── The messages of a creation are routed by routeWork ───────────────────────

// TestTheCreationMessagesAreRoutedByRouteWork reads the router's sources: a case that lists a creation
// message must call routeWork, on any screen. Without the case the message goes to the view on screen
// (the default), so the registry never hears the outcome and the run stays `running` for the session.
func TestTheCreationMessagesAreRoutedByRouteWork(t *testing.T) {
	want := map[string]bool{"ClusterCreateStartedMsg": false, "ClusterCreatedMsg": false}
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
					if _, tracked := want[sel.Sel.Name]; tracked {
						want[sel.Sel.Name] = true
					}
				}
			}
			return true
		})
	}
	for msg, found := range want {
		if !found {
			t.Errorf("no case of the router sends clusters.%s through routeWork", msg)
		}
	}
}

// The outcome reaches the registry whatever screen is up and whether or not the clusters view exists.
func TestAnOutcomeReachesTheRegistryWhateverScreenIsUp(t *testing.T) {
	dev := mustName(t, "dev")
	for _, tc := range []struct {
		name       string
		err        error
		wantState  jobs.ItemState
		wantDetail string
	}{
		{"done", nil, jobs.ItemDone, ""},
		{"failed", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil), jobs.ItemFailed, cluster.MsgPortTaken},
		{"skipped", context.Canceled, jobs.ItemSkipped, jobs.CancelledDetail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := provisionApp(t)

			a.Update(clusters.ClusterCreatedMsg{Name: dev, Err: tc.err})

			item := itemOfDev(t, a)
			if item.State != tc.wantState || item.Detail != tc.wantDetail {
				t.Errorf("item = %s %q, want %s %q: the outcome did not reach the registry", item.State, item.Detail, tc.wantState, tc.wantDetail)
			}
			if tc.wantState == jobs.ItemFailed {
				failures := a.jobs.Failures()
				if len(failures) != 1 || failures[0].Kind != jobs.KindProvision || failures[0].Target != "cluster:dev" {
					t.Errorf("failure memory = %+v, want the provision of dev", failures)
				}
			}
		})
	}
}

// ── A creation is never abandoned (J8) ───────────────────────────────────────

func TestNoRebuildOfTheViewsAbandonsAProvision(t *testing.T) {
	for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
		for name, rebuild := range map[string]func(*App){
			"a context switch":       func(a *App) { a.reinitializeViews() },
			"a saved configuration":  func(a *App) { a.rebuildViews() },
			"the abandon of a batch": func(a *App) { a.abandonBatches() },
		} {
			t.Run(string(state)+" after "+name, func(t *testing.T) {
				a, cut := provisionApp(t)
				if state == jobs.ItemRunning {
					id := a.jobs.Snapshot()[0].ID
					a.jobs.Advance(id, "cluster:dev", jobs.ItemRunning, "")
				}

				rebuild(a)

				run := a.jobs.Snapshot()[0]
				if run.Cancelled() || *cut != 0 {
					t.Errorf("the provision was cancelled by %s (cancelled %v, queue context cut %d times)", name, run.Cancelled(), *cut)
				}
				if got := run.Items[0].State; got != state {
					t.Errorf("item = %q after %s, want it left %q", got, name, state)
				}
				if run.Finished() {
					t.Errorf("the run reads %q: a creation continues on the engine", run.State())
				}
			})
		}
	}
}

// ── The footer ───────────────────────────────────────────────────────────────

func clustersFooterOf(a *App) string {
	view, ok := a.views[command.ViewClusters].(clusters.Model)
	if !ok {
		return ""
	}
	return ansi.Strip(view.RenderFooter(160))
}

// The sentence of a bilan set while the user is elsewhere leaves with its own timer (plan E8), as the
// ones of Containers and OCI do.
func TestAFooterClearReachesTheClustersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	a.createView(command.ViewClusters)
	if _, ok := a.views[command.ViewClusters].(clusters.Model); !ok {
		t.Fatalf("setup: the clusters view is %T", a.views[command.ViewClusters])
	}

	expiry := answeredOffScreen(t, a, clusters.ClusterCreatedMsg{Name: mustName(t, "dev")})

	wantLineLeaves(t, a, func() string { return clustersFooterOf(a) }, "Cluster 'dev' is ready — Y copies the KUBECONFIG export", expiry)
}

func TestAFailureBilanOffScreenAlsoLeavesWithItsOwnTimer(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	a.createView(command.ViewClusters)
	dev := mustName(t, "dev")
	err := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil)

	expiry := answeredOffScreen(t, a, clusters.ClusterCreatedMsg{Name: dev, Err: err})

	wantLineLeaves(t, a, func() string { return clustersFooterOf(a) },
		"Failed to provision cluster 'dev' — "+cluster.MsgPortTaken, expiry)
}

// A creation that ends while the user is in the dashboard does not move them anywhere.
func TestAnOutcomeDoesNotChangeTheScreen(t *testing.T) {
	a, _ := provisionApp(t)
	a.Update(clusters.ClusterCreatedMsg{Name: mustName(t, "dev")})
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s, want the dashboard: a bilan never takes the screen", a.currentView)
	}
}
