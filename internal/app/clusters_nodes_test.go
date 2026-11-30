package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-62 (DEVDESK-879), PR 62b, step 6: the nodes level of `:clusters` through the real router. The
// view opens a cluster from the list it already read: the router adds no message, no state and no
// read, and the frame is as complete at the nodes level as at the clusters level. The helpers
// (newClustersBench, openCommand, pump, devAndCI, clustersFrame) are those of clusters_view_test.go.

func pressThrough(t *testing.T, a *App, key string) {
	t.Helper()
	pump(t, a, feedKey(t, a, testutil.Key(key)))
}

func TestRightOpensTheNodesOfTheSelectedCluster(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")
	// The rows open sorted by name: ci is under the cursor, dev is not.

	pressThrough(t, b.a, "right")

	frame := clustersFrame(b.a)
	for _, want := range []string{"ci-control-plane", "ci-worker", "control-plane", "worker", "Role", "Ports"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen does not show %q at the nodes level:\n%s", want, frame)
		}
	}
	for _, not := range []string{"dev-worker", "Origin"} {
		if strings.Contains(frame, not) {
			t.Errorf("the screen shows %q: it belongs to the other cluster or to the clusters level:\n%s", not, frame)
		}
	}
	// The breadcrumb is the first line under the table, and the title says where we are.
	if footer := ansi.Strip(b.a.renderViewFooter()); !strings.Contains(footer, "Clusters") || !strings.Contains(footer, "ci") {
		t.Errorf("the footer has no breadcrumb Clusters > ci:\n%s", footer)
	}
	if got := b.fake.ListCalls(); got != 1 {
		t.Errorf("the list was read %d times, want once: opening a cluster reads nothing", got)
	}
	if got := b.fake.DetectCalls(); got != 1 {
		t.Errorf("the tool was detected %d times, want once", got)
	}
	if calls := b.fake.Calls(); len(calls) != 0 {
		t.Errorf("opening the nodes called the backend: %v", calls)
	}
}

func TestEscGoesBackToTheClustersThroughTheRouter(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")
	pressThrough(t, b.a, "right")
	if !strings.Contains(clustersFrame(b.a), "ci-control-plane") {
		t.Fatalf("setup: → did not open the nodes:\n%s", clustersFrame(b.a))
	}

	pressThrough(t, b.a, "esc")

	if b.a.currentView != command.ViewClusters {
		t.Fatalf("esc left the view (now %s): inside a cluster it goes back to the list", b.a.currentView)
	}
	frame := clustersFrame(b.a)
	for _, want := range []string{"Origin", "dev", "ci", "3/3 running"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen does not show %q after esc:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "ci-control-plane") {
		t.Errorf("the nodes are still on screen after esc:\n%s", frame)
	}
}

// The router's header shows the same two entries at both levels, and N stays greyed.
func TestTheHeaderOfTheRouterIsTheSameInsideACluster(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")
	top := ansi.Strip(b.a.renderHeader())
	pressThrough(t, b.a, "right")
	in := ansi.Strip(b.a.renderHeader())

	for _, want := range []string{"2 (1 running)", "Cluster tool"} {
		if !strings.Contains(top, want) || !strings.Contains(in, want) {
			t.Errorf("the header does not show %q at both levels:\ntop:\n%s\ninside:\n%s", want, top, in)
		}
	}
	for _, want := range []string{"Open nodes", "Go back"} {
		if !strings.Contains(in, want) {
			t.Errorf("the header does not advertise %q:\n%s", want, in)
		}
	}
}

// D and Y say why they do nothing inside a cluster, through the router, at level Warn.
func TestDeleteInsideAClusterSaysWhy(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")
	pressThrough(t, b.a, "right")

	for _, key := range []string{"D", "Y"} {
		pressThrough(t, b.a, key)
		footer := b.a.renderViewFooter()
		if !strings.Contains(footer, theme.FooterWarnStyle.Render("Go back to the list of clusters first")) {
			t.Errorf("pressing %s does not say %q at level Warn:\n%s", key, "Go back to the list of clusters first", ansi.Strip(footer))
		}
	}
}

// Rules 115 and 116 at the sizes of the terminals: the frame is the screen, whole, at the nodes level.
func TestTheNodesFrameFillsTheScreenAtEverySize(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 30}, {120, 35}, {160, 40}, {200, 50}} {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			useDefaultTheme(t)
			testutil.FastTimers(t, &components.FooterMsgDuration)
			bench := newClusterBench(t)
			bench.fake.SetClusters(devAndCI()...)
			a := trueColorRouter(t, &fakeView{}, width, height)

			openCommand(t, a, "clusters")
			pressThrough(t, a, "right")
			frame := a.Render()

			rows := testutil.Cells(frame)
			if len(rows) != height {
				t.Errorf("the frame has %d rows, want %d", len(rows), height)
			}
			for r, row := range rows {
				if len(row) != width {
					t.Errorf("row %d has %d cells, want %d (the width of the frame)", r, len(row), width)
					break
				}
			}
			if bare := testutil.BareCells(frame); len(bare) > 0 {
				t.Errorf("%d cells are on the terminal's default background (Rule 115), first %+v", len(bare), bare[0])
			}
			if !strings.Contains(ansi.Strip(frame), "ci-control-plane") {
				t.Errorf("the nodes are not on screen at %dx%d", width, height)
			}

			// And with the filter open: the bar takes its line without moving the frame.
			pressThrough(t, a, "/")
			frame = a.Render()
			if rows := testutil.Cells(frame); len(rows) != height {
				t.Errorf("with the filter open the frame has %d rows, want %d", len(rows), height)
			}
			if bare := testutil.BareCells(frame); len(bare) > 0 {
				t.Errorf("with the filter open %d cells are on the terminal's default background, first %+v", len(bare), bare[0])
			}
		})
	}
}
