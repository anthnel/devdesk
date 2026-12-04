package app

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/clusters"
)

// OC-70 (DEVDESK-888): the real messages of a stop and a start of a cluster go through the router.

var (
	_ jobs.Reporter  = clusters.ClusterPowerStartedMsg{}
	_ jobs.Continuer = clusters.ClusterPowerStartedMsg{}
	_ jobs.Abandoner = clusters.ClusterPowerStartedMsg{}
	_ jobs.Reporter  = clusters.ClusterPowerDoneMsg{}
)

var powerOps = []struct {
	op   cluster.Operation
	kind jobs.Kind
	past string
	verb string
}{
	{cluster.OpStop, jobs.KindStop, "Stopped", "stop"},
	{cluster.OpStart, jobs.KindStart, "Started", "start"},
}

// The outcome reaches the registry whatever screen is up and whether or not the clusters view exists.
func TestAPowerOutcomeReachesTheRegistryWhateverScreenIsUp(t *testing.T) {
	dev := mustName(t, "dev")
	for _, p := range powerOps {
		for _, tc := range []struct {
			name       string
			err        error
			wantState  jobs.ItemState
			wantDetail string
		}{
			{"done", nil, jobs.ItemDone, ""},
			{"failed", cluster.NewError(cluster.ClassUnknown, p.op, dev, "secret cause", nil), jobs.ItemFailed, cluster.MsgFailed},
			{"timed out", cluster.NewError(cluster.ClassTimeout, p.op, dev, "", nil), jobs.ItemFailed, map[cluster.Operation]string{
				cluster.OpStop: cluster.MsgStopTimeout, cluster.OpStart: cluster.MsgTimeout}[p.op]},
			{"skipped", context.Canceled, jobs.ItemSkipped, jobs.CancelledDetail},
		} {
			t.Run(p.verb+" "+tc.name, func(t *testing.T) {
				a, _ := powerApp(t, p.kind)

				a.Update(clusters.ClusterPowerDoneMsg{Name: dev, Op: p.op, Err: tc.err})

				item := itemOfDev(t, a)
				if item.State != tc.wantState || item.Detail != tc.wantDetail {
					t.Errorf("item = %s %q, want %s %q: the outcome did not reach the registry", item.State, item.Detail, tc.wantState, tc.wantDetail)
				}
				if tc.wantState == jobs.ItemFailed {
					failures := a.jobs.Failures()
					if len(failures) != 1 || failures[0].Kind != p.kind || failures[0].Target != "cluster:dev" || failures[0].Detail != tc.wantDetail {
						t.Errorf("failure memory = %+v, want the %s of dev with %q", failures, p.verb, tc.wantDetail)
					}
				}
			})
		}
	}
}

// A stop or a start that ends while the user is in the dashboard does not move them anywhere.
func TestAPowerOutcomeDoesNotChangeTheScreen(t *testing.T) {
	for _, p := range powerOps {
		a, _ := powerApp(t, p.kind)
		a.Update(clusters.ClusterPowerDoneMsg{Name: mustName(t, "dev"), Op: p.op})
		if a.currentView != command.ViewDashboard {
			t.Errorf("current view = %s after a %s, want the dashboard: a bilan never takes the screen", a.currentView, p.verb)
		}
	}
}

// The sentence of a bilan set while the user is elsewhere leaves with its own timer, as the one of a deletion.
func TestAPowerBilanOffScreenLeavesWithItsOwnTimer(t *testing.T) {
	for _, p := range powerOps {
		t.Run(p.verb, func(t *testing.T) {
			a := routerAt(t, &bareView{}, 180, 40)
			a.createView(command.ViewClusters)
			if _, ok := a.views[command.ViewClusters].(clusters.Model); !ok {
				t.Fatalf("setup: the clusters view is %T", a.views[command.ViewClusters])
			}

			expiry := answeredOffScreen(t, a, clusters.ClusterPowerDoneMsg{Name: mustName(t, "dev"), Op: p.op})

			wantLineLeaves(t, a, func() string { return clustersFooterOf(a) }, p.past+" cluster 'dev'", expiry)
		})
	}
}

func TestAFailedPowerBilanOffScreenAlsoLeavesWithItsOwnTimer(t *testing.T) {
	dev := mustName(t, "dev")
	err := cluster.NewError(cluster.ClassTimeout, cluster.OpStop, dev, "", nil)
	a := routerAt(t, &bareView{}, 180, 40)
	a.createView(command.ViewClusters)

	expiry := answeredOffScreen(t, a, clusters.ClusterPowerDoneMsg{Name: dev, Op: cluster.OpStop, Err: err})

	wantLineLeaves(t, a, func() string { return clustersFooterOf(a) }, "Failed to stop cluster 'dev' — "+cluster.MsgStopTimeout, expiry)
}
