package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888): the router's half of a cluster stop and start. It is the half of a deletion
// (cluster_delete_routing_test.go) for runs of kind stop and start: the step that runs the engine call holds the
// cluster lane, so the router runs it whether a view is there or not and gives the lane back when the run was
// cancelled meanwhile; and the outcome reaches the registry whatever screen is up. The messages of the real
// chain are in cluster_power_outcome_test.go.
//
// The router cannot build the value a power is made of (confirmedPower is not exported): the generic message
// below proves the mechanism for the kinds stop and start.

// powerStepMsg is a message that reports on a stop or a start, carries a next step and can be abandoned: what
// ClusterPowerStartedMsg is, with counters.
type powerStepMsg struct {
	kind      jobs.Kind
	target    string
	state     jobs.ItemState
	ran       *atomic.Int32
	abandoned *atomic.Int32
}

func (m powerStepMsg) Abandon() {
	if m.abandoned != nil {
		m.abandoned.Add(1)
	}
}

func (m powerStepMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: m.kind, Target: m.target, State: m.state}
}

func (m powerStepMsg) Next() tea.Cmd {
	return func() tea.Msg {
		m.ran.Add(1)
		return nextRan{}
	}
}

var (
	_ jobs.Reporter  = powerStepMsg{}
	_ jobs.Continuer = powerStepMsg{}
	_ jobs.Abandoner = powerStepMsg{}
)

var powerKinds = []jobs.Kind{jobs.KindStop, jobs.KindStart}

// powerApp is a router that holds one queued stop or start of dev, as the router admits it.
func powerApp(t *testing.T, kind jobs.Kind) (*App, *int) {
	t.Helper()
	a := routerAt(t, &bareView{}, 180, 40)
	cut := 0
	run := jobs.NewRun(kind, command.ViewClusters, "", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")
	a.handleStartJobs(jobs.StartMsg{Run: run, Cancel: func() { cut++ }})
	return a, &cut
}

func TestTheNextStepOfAPowerRunsAfterTheViewsAreDestroyed(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a, _ := powerApp(t, kind)
			a.createView(command.ViewClusters)
			a.reinitializeViews() // a context switch: every view is built again
			if _, present := a.views[command.ViewClusters]; present {
				t.Fatal("setup: the clusters view survived the rebuild")
			}
			var ran atomic.Int32

			_, cmd := a.routeWork(command.ViewClusters, powerStepMsg{kind: kind, target: "cluster:dev", state: jobs.ItemRunning, ran: &ran})
			testutil.Msgs(cmd)

			if got := itemOfDev(t, a).State; got != jobs.ItemRunning {
				t.Errorf("item = %q, want running: the transition is applied before anything else", got)
			}
			if ran.Load() != 1 {
				t.Errorf("the next step ran %d times after a rebuild of the views, want once: the call would never go out, and its lane would stay taken", ran.Load())
			}
		})
	}
}

// A run cancelled from `:jobs` between the end of Acquire and the arrival of the start message must not call
// the engine: the lane the step holds is given back by Abandon.
func TestAPowerCancelledFromJobsNeitherRunsNorKeepsTheLane(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a, _ := powerApp(t, kind)
			a.jobs.Cancel(a.jobs.Snapshot()[0].ID)
			var ran, abandoned atomic.Int32

			_, cmd := a.routeWork(command.ViewClusters, powerStepMsg{kind: kind, target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
			testutil.Msgs(cmd)

			if ran.Load() != 0 || abandoned.Load() != 1 {
				t.Errorf("next ran %d times and Abandon %d times for a cancelled run, want 0 and 1", ran.Load(), abandoned.Load())
			}
			if got := itemOfDev(t, a).State; got != jobs.ItemSkipped {
				t.Errorf("item = %q, want it left skipped: the late start message does not resurrect it", got)
			}
		})
	}
}

func TestAPowerTheRegistryDoesNotHoldIsAbandoned(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a := routerAt(t, &bareView{}, 180, 40)
			var ran, abandoned atomic.Int32

			_, cmd := a.routeWork(command.ViewClusters, powerStepMsg{kind: kind, target: "cluster:ghost", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
			testutil.Msgs(cmd)

			if ran.Load() != 0 || abandoned.Load() != 1 {
				t.Errorf("next ran %d times and Abandon %d times for a run the registry does not hold, want 0 and 1", ran.Load(), abandoned.Load())
			}
		})
	}
}

func TestAMatchingPowerRunsItsNextStepAndDoesNotAbandon(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a, _ := powerApp(t, kind)
			var ran, abandoned atomic.Int32

			_, cmd := a.routeWork(command.ViewClusters, powerStepMsg{kind: kind, target: "cluster:dev", state: jobs.ItemRunning, ran: &ran, abandoned: &abandoned})
			testutil.Msgs(cmd)

			if ran.Load() != 1 || abandoned.Load() != 0 {
				t.Errorf("next ran %d times and Abandon %d times, want 1 and 0", ran.Load(), abandoned.Load())
			}
		})
	}
}

// ── The messages of a stop and a start are routed by routeWork ───────────────

func TestThePowerMessagesAreRoutedByRouteWork(t *testing.T) {
	routed := routedByRouteWork(t)
	for _, msg := range []string{"ClusterPowerStartedMsg", "ClusterPowerDoneMsg"} {
		if !routed[msg] {
			t.Errorf("no case of the router sends clusters.%s through routeWork: whatever screen the user is on, the registry must hear it", msg)
		}
	}
}

// The router cannot build what a power is made of: the lane-holding message, its outcome and the confirmed value
// are built by the Clusters view alone. A literal of any of them in the router or the MCP server would start an
// engine call that no confirmation asked for, or settle a run that nothing ran.
func TestTheRouterAndTheMCPServerBuildNoPowerMessageNorConfirmation(t *testing.T) {
	forbidden := map[string]bool{"ClusterPowerStartedMsg": true, "ClusterPowerDoneMsg": true, "confirmedPower": true}
	for _, pattern := range []string{"*.go", filepath.Join("..", "mcp", "*.go")} {
		files, err := filepath.Glob(pattern)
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
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				var id string
				switch typ := lit.Type.(type) {
				case *ast.SelectorExpr:
					id = typ.Sel.Name
				case *ast.Ident:
					id = typ.Name
				}
				if forbidden[id] {
					t.Errorf("%s:%d builds a %s: only the Clusters view builds it", name, fset.Position(lit.Pos()).Line, id)
				}
				return true
			})
		}
	}
}

// ── A stop or a start is never abandoned ─────────────────────────────────────

func TestNoRebuildOfTheViewsAbandonsAPower(t *testing.T) {
	for _, kind := range powerKinds {
		for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
			for name, rebuild := range map[string]func(*App){
				"a context switch":       func(a *App) { a.reinitializeViews() },
				"a saved configuration":  func(a *App) { a.rebuildViews() },
				"the abandon of a batch": func(a *App) { a.abandonBatches() },
			} {
				t.Run(string(kind)+" "+string(state)+" after "+name, func(t *testing.T) {
					a, cut := powerApp(t, kind)
					if state == jobs.ItemRunning {
						a.jobs.Advance(a.jobs.Snapshot()[0].ID, "cluster:dev", jobs.ItemRunning, "")
					}

					rebuild(a)

					run := a.jobs.Snapshot()[0]
					if run.Cancelled() || *cut != 0 {
						t.Errorf("the %s was cancelled by %s (cancelled %v, queue context cut %d times)", kind, name, run.Cancelled(), *cut)
					}
					if got := run.Items[0].State; got != state {
						t.Errorf("item = %q after %s, want it left %q", got, name, state)
					}
					if run.Finished() {
						t.Errorf("the run reads %q: a stop or a start continues on the engine", run.State())
					}
				})
			}
		}
	}
}

// ── jobs_cancel (MCP): the queue stops, the engine call does not ─────────────

// The MCP server cannot stop a stop or a start that has started: nothing could be cut, and a registry that read
// "cancelled" while the engine finished the call would be a lie. The refusal comes from the kind (D7), the same
// table `:jobs` greys `K` with; one that still waits is only a queue, and stopping it does nothing to a cluster.
func TestJobsCancelRefusesAStartedStopOrStart(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a := router(t, &bareView{})
			cut := 0
			id := a.jobs.Start(jobs.NewRun(kind, "", "default", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'"))
			a.jobs.AttachRun(id, func() { cut++ })
			a.jobs.Apply(jobs.Transition{Kind: kind, Target: "cluster:dev", State: jobs.ItemRunning})

			reply := make(chan error, 1)
			a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

			err := <-reply
			if err == nil || !strings.Contains(err.Error(), "job "+itoa(int(id))) || !strings.Contains(err.Error(), "has started") {
				t.Fatalf("the answer is %v, want a refusal that names the job and says it has started", err)
			}
			run := a.jobs.Snapshot()[0]
			if run.Cancelled() || run.Items[0].State != jobs.ItemRunning || cut != 0 {
				t.Errorf("cancelled=%v item=%q queue cut %d times: the registry must be unchanged by a refused cancel", run.Cancelled(), run.Items[0].State, cut)
			}
		})
	}
}

func TestJobsCancelAcceptsAQueuedStopOrStart(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a := router(t, &bareView{})
			cut := 0
			id := a.jobs.Start(jobs.NewRun(kind, "", "default", "dev", "cluster:dev"))
			a.jobs.AttachRun(id, func() { cut++ })

			reply := make(chan error, 1)
			a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

			if err := <-reply; err != nil {
				t.Fatalf("a %s that has not started was refused: %v", kind, err)
			}
			run := a.jobs.Snapshot()[0]
			if !run.Cancelled() || run.Items[0].State != jobs.ItemSkipped || cut != 1 {
				t.Errorf("run cancelled=%v item=%q queue cut %d times, want a cancelled, skipped run and one cut", run.Cancelled(), run.Items[0].State, cut)
			}
		})
	}
}

// A stop or a start that has settled keeps the general refusal: the sentence about starting is for a run in flight.
func TestAFinishedStopOrStartKeepsTheGeneralRefusal(t *testing.T) {
	for _, kind := range powerKinds {
		t.Run(string(kind), func(t *testing.T) {
			a := router(t, &bareView{})
			id := a.jobs.Start(jobs.NewRun(kind, "", "default", "dev", "cluster:dev"))
			a.jobs.Apply(jobs.Transition{Kind: kind, Target: "cluster:dev", State: jobs.ItemRunning})
			a.jobs.Apply(jobs.Transition{Kind: kind, Target: "cluster:dev", State: jobs.ItemDone})

			reply := make(chan error, 1)
			a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

			err := <-reply
			if err == nil || strings.Contains(err.Error(), "has started") {
				t.Errorf("the answer is %v, want the refusal for a run that has settled", err)
			}
		})
	}
}
