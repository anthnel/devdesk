package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-62 (DEVDESK-879), step 62a.4: the `:clusters` view through the real router. The view gets its
// backend from the router's answer (shared.ClusterPrerequisitesMsg) and lists with it; the router adds no
// message and no state for it (plan C3). Every test installs clustertest.Fake (without it Open answers
// ErrBackendNotLinked and no tool is reached, guard G1) and runs on the Linux platform of TestMain.
//
// Needs, to compile: command.ViewClusters, and a case in createView that builds clusters.New(a.config).

// clustersBench is a router with a backend that holds clusters.
type clustersBench struct {
	a    *App
	fake *clustertest.Fake
}

func devAndCI() []cluster.Cluster {
	dev := cluster.Cluster{Name: "dev", Nodes: []cluster.Node{
		{Name: "dev-control-plane", Role: cluster.RoleControlPlane, Running: true},
		{Name: "dev-worker", Role: cluster.RoleWorker, Running: true},
		{Name: "dev-worker2", Role: cluster.RoleWorker, Running: true},
	}}
	ci := cluster.Cluster{Name: "ci", Nodes: []cluster.Node{
		{Name: "ci-control-plane", Role: cluster.RoleControlPlane, Running: false},
		{Name: "ci-worker", Role: cluster.RoleWorker, Running: false},
	}}
	dev.Ref, _ = cluster.ParseName("dev")
	ci.Ref, _ = cluster.ParseName("ci")
	return []cluster.Cluster{dev, ci}
}

func newClustersBench(t *testing.T) *clustersBench {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	b := newClusterBench(t) // a fake that finds a tool of a tested version, the Linux platform, a router
	b.fake.SetClusters(devAndCI()...)
	return &clustersBench{a: b.a, fake: b.fake}
}

// pump delivers every message a Cmd produces to the router, and the Cmds those return, until nothing is
// left: the loop of the program, without a terminal. The footer timers are shortened, never fed back
// after the first round, so a posted message stays on screen.
func pump(t *testing.T, a *App, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 60 {
			t.Fatal("the router's messages never settled")
		}
		next := queue[0]
		queue = queue[1:]
		for _, msg := range testutil.Msgs(next) {
			if _, expiry := msg.(components.ClearFooterMsg); expiry {
				continue
			}
			_, c := a.Update(msg)
			queue = append(queue, c)
		}
	}
}

// openCommand types a command into the palette and runs it, as ctrl+p then enter.
func openCommand(t *testing.T, a *App, line string) {
	t.Helper()
	a.enterCommandMode()
	typeCommand(t, a, line)
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
}

func clustersFrame(a *App) string { return ansi.Strip(a.Render()) }

// ── Criterion 1 and the cost of opening ──────────────────────────────────────

func TestOpeningClustersListsTheBackendsClusters(t *testing.T) {
	b := newClustersBench(t)

	openCommand(t, b.a, "clusters")

	if b.a.currentView != command.ViewClusters {
		t.Fatalf("current view = %s, want clusters", b.a.currentView)
	}
	frame := clustersFrame(b.a)
	for _, want := range []string{"dev", "ci", "3/3 running", "0/2 running", "stopped", "Name", "Origin", "Nodes", "State"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen does not show %q:\n%s", want, frame)
		}
	}
	if got := b.fake.DetectCalls(); got != 1 {
		t.Errorf("the tool was detected %d times, want once", got)
	}
	if got := b.fake.ListCalls(); got != 1 {
		t.Errorf("the list was read %d times, want once", got)
	}
	if b.a.sharedState.Clusters == nil {
		t.Error("the prerequisites are not in shared.State: the view asked, the router answered once for everyone")
	}
}

func TestK8sIsTheSameView(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "k8s")
	if b.a.currentView != command.ViewClusters || !strings.Contains(clustersFrame(b.a), "3/3 running") {
		t.Errorf(":k8s did not open the view (current %s)", b.a.currentView)
	}
}

// Opening again does not run the tool to find it: the answer is the router's, kept; each entry reads
// the list again (V16: an answer that arrived off screen was lost, the entry reads).
func TestReturningToClustersDoesNotDetectAgain(t *testing.T) {
	b := newClustersBench(t)

	openCommand(t, b.a, "clusters")
	openCommand(t, b.a, "jobs")
	b.fake.SetClusters(append(devAndCI(), cluster.Cluster{Name: "extra", Nodes: []cluster.Node{{Name: "extra-node", Running: true}}})...)
	openCommand(t, b.a, "k8s")

	if b.a.currentView != command.ViewClusters {
		t.Fatalf("current view = %s, want clusters", b.a.currentView)
	}
	if got := b.fake.DetectCalls(); got != 1 {
		t.Errorf("the tool was detected %d times, want once: the router keeps its answer", got)
	}
	if got := b.fake.ListCalls(); got != 2 {
		t.Errorf("the list was read %d times, want twice (one per entry)", got)
	}
	if !strings.Contains(clustersFrame(b.a), "extra") {
		t.Errorf("the second entry shows the old list:\n%s", clustersFrame(b.a))
	}
}

// No polling: nothing reads the list while the view stays open (V8).
func TestNothingReadsTheListWhileTheViewStaysOpen(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")

	for _, key := range []string{"down", "up", "/", "esc", "."} {
		pump(t, b.a, feedKey(t, b.a, testutil.Key(key)))
	}

	if b.fake.ListCalls() != 1 || b.fake.DetectCalls() != 1 {
		t.Errorf("the tool was run again (list %d, detect %d) with no refresh asked", b.fake.ListCalls(), b.fake.DetectCalls())
	}
}

func TestCtrlRInClustersDetectsAgain(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")

	pump(t, b.a, feedKey(t, b.a, testutil.Key("ctrl+r")))

	if got := b.fake.DetectCalls(); got != 2 {
		t.Errorf("the tool was detected %d times, want twice: ctrl+r detects again", got)
	}
	if got := b.fake.ListCalls(); got != 2 {
		t.Errorf("the list was read %d times, want twice: and reads again", got)
	}
}

// A tool installed after the view opened is seen on ctrl+r (the Clusters page says so).
func TestCtrlRSeesAToolInstalledAfterTheOpening(t *testing.T) {
	b := newClustersBench(t)
	b.fake.DetectErr = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil)
	openCommand(t, b.a, "clusters")
	if b.fake.ListCalls() != 0 {
		t.Fatalf("the list was read %d times with no tool", b.fake.ListCalls())
	}
	if !strings.Contains(clustersFrame(b.a), cluster.MsgToolNotFound) {
		t.Fatalf("the screen does not say there is no tool:\n%s", clustersFrame(b.a))
	}

	b.fake.DetectErr = nil // installed since
	pump(t, b.a, feedKey(t, b.a, testutil.Key("ctrl+r")))

	if !strings.Contains(clustersFrame(b.a), "3/3 running") {
		t.Errorf("ctrl+r did not find the tool:\n%s", clustersFrame(b.a))
	}
}

// ── Criterion 5: a table with no row, and the reason in the footer ───────────

func TestClustersViewOnAMachineThatIsNotSupportedIsAnEmptyTable(t *testing.T) {
	b := newClustersBench(t)
	useClusterPlatform(t, cluster.PlatformDarwin)

	openCommand(t, b.a, "clusters")

	frame := clustersFrame(b.a)
	for _, want := range []string{"Name", "Origin", "Nodes", "State", cluster.ReasonPlatform} {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen does not show %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "dev") && strings.Contains(frame, "3/3") {
		t.Errorf("the table shows clusters on a machine that does not support them:\n%s", frame)
	}
	if b.fake.ListCalls() != 0 {
		t.Errorf("the tool was run %d times on a platform that is refused", b.fake.ListCalls())
	}
	// Rule 139: the reason is in the footer, at level Error, never the body.
	footer := b.a.renderViewFooter()
	if !strings.Contains(footer, theme.FooterErrorStyle.Render(cluster.ReasonPlatform)) {
		t.Errorf("the footer does not say %q at level Error:\n%s", cluster.ReasonPlatform, ansi.Strip(footer))
	}
}

// Criterion 7 of OC-62 / OC-61a: without the backend linked the view says so and reaches no tool.
func TestNoClusterToolIsReachedWithoutTheFake(t *testing.T) {
	b := newClustersBench(t)
	previous := cluster.SwapOpenersForTest(map[string]cluster.Opener{}) // the registry of a build with no backend
	t.Cleanup(func() { cluster.SwapOpenersForTest(previous) })

	openCommand(t, b.a, "clusters")

	if !strings.Contains(clustersFrame(b.a), cluster.ReasonNotLinked) {
		t.Errorf("the screen does not say %q:\n%s", cluster.ReasonNotLinked, clustersFrame(b.a))
	}
	if b.fake.DetectCalls() != 0 || b.fake.ListCalls() != 0 {
		t.Errorf("the fake was reached (detect %d, list %d) though the registry is empty", b.fake.DetectCalls(), b.fake.ListCalls())
	}
}

// OC-61a criterion 4 end to end: a version that was not tested is said when the view opens, and nothing is
// refused.
func TestAnUntestedVersionIsSaidWhenTheViewOpens(t *testing.T) {
	b := newClustersBench(t)
	b.fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: "9.9.9"}

	openCommand(t, b.a, "clusters")

	if footer := ansi.Strip(b.a.renderViewFooter()); !strings.Contains(footer, cluster.NoticeVersionUntested) {
		t.Errorf("the footer does not say the version is untested:\n%s", footer)
	}
	if !strings.Contains(clustersFrame(b.a), "3/3 running") {
		t.Error("an untested version stopped the list: nothing is refused for it (D14)")
	}
}

// ── OC-61a criterion 3 and OC-62 criterion 4: the header, as the router draws it ─

func TestTheRouterDrawsTheHeaderOfClusters(t *testing.T) {
	b := newClustersBench(t)
	openCommand(t, b.a, "clusters")

	header := ansi.Strip(b.a.renderHeader())

	for _, want := range []string{"Clusters", "2 (1 running)", cluster.ToolHeaderKey, benchToolVersion} {
		if !strings.Contains(header, want) {
			t.Errorf("the header does not show %q:\n%s", want, header)
		}
	}
	// The line of the selected row, derived, in the footer.
	if footer := ansi.Strip(b.a.renderViewFooter()); !strings.Contains(footer, "ci — 0 of 2 nodes running") {
		t.Errorf("the footer does not say the selected cluster's nodes:\n%s", footer)
	}
}

// The info column is a quarter of the terminal: the version is never cut, the marker shortens (DEVDESK-1082).
func TestTheRenderedToolEntryNeverCutsTheVersion(t *testing.T) {
	for _, tc := range []struct {
		width   int
		version string
		want    string
	}{
		{80, "0.33.0", "Tool    : 0.33.0 !"},
		{100, "0.33.0", "Tool    : 0.33.0 !"},
		{120, "0.33.0", "Tool    : 0.33.0 (untested)"},
		{80, "", "Tool    : unknown"},
		{100, "", "Tool    : unknown"},
		{120, "", "Tool    : version unknown"},
	} {
		t.Run(fmt.Sprintf("%d columns, version %q", tc.width, tc.version), func(t *testing.T) {
			b := newClustersBench(t)
			b.fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: tc.version}
			b.a.Update(testutil.Resize(tc.width, 30))
			openCommand(t, b.a, "clusters")

			header := ansi.Strip(b.a.renderHeader())

			if !strings.Contains(header, tc.want) {
				t.Errorf("the header does not show %q:\n%s", tc.want, header)
			}
		})
	}
}

// ── OC-61a criterion 6, end to end (the test the story postponed to this view) ─

func TestClustersViewGreysCreateWithTheEngineSentence(t *testing.T) {
	for _, tc := range []struct {
		engine      string
		unavailable *docker.UnavailableError
	}{
		{engine.Docker, &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker}},
		{engine.Podman, &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Podman}},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			b := newClustersBench(t)
			b.fake.ListErr = cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "", tc.unavailable)
			sentence := tc.unavailable.UserMessage()

			openCommand(t, b.a, "clusters")

			// The header the router draws: N greyed, never dropped.
			header := b.a.renderHeader()
			if !strings.Contains(header, theme.ShortcutKeyDisabledStyle.Render("<N>")) {
				t.Errorf("N is not greyed in the header:\n%s", ansi.Strip(header))
			}
			// The table is empty and the footer says the state of the engine, derived.
			if footer := ansi.Strip(b.a.renderViewFooter()); !strings.Contains(footer, sentence) {
				t.Errorf("the footer does not say %q:\n%s", sentence, footer)
			}
			if strings.Contains(clustersFrame(b.a), "3/3 running") {
				t.Error("the clusters of a backend that could not be asked are still on screen")
			}

			// N pressed through the router: the refusal is the same sentence, as a message at level Warn.
			pump(t, b.a, feedKey(t, b.a, testutil.Key("N")))
			if footer := b.a.renderViewFooter(); !strings.Contains(footer, theme.FooterWarnStyle.Render(sentence)) {
				t.Errorf("pressing N does not say %q at level Warn:\n%s", sentence, ansi.Strip(footer))
			}
			if calls := b.fake.Calls(); len(calls) != 0 {
				t.Errorf("pressing N started %v", calls)
			}
		})
	}
}

// The other criterion-6 reasons end to end: N is greyed with the reason of the router's answer.
func TestClustersViewGreysCreateWithTheReasonOfTheRoutersAnswer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(b *clustersBench, t *testing.T)
		want  string
	}{
		{"macOS", func(_ *clustersBench, t *testing.T) { useClusterPlatform(t, cluster.PlatformDarwin) }, cluster.ReasonPlatform},
		{"no tool", func(b *clustersBench, _ *testing.T) {
			b.fake.DetectErr = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil)
		}, cluster.MsgToolNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newClustersBench(t)
			tc.setup(b, t)
			openCommand(t, b.a, "clusters")

			if !strings.Contains(b.a.renderHeader(), theme.ShortcutKeyDisabledStyle.Render("<N>")) {
				t.Error("N is not greyed in the header")
			}
			pump(t, b.a, feedKey(t, b.a, testutil.Key("N")))
			if footer := b.a.renderViewFooter(); !strings.Contains(footer, theme.FooterWarnStyle.Render(tc.want)) {
				t.Errorf("pressing N does not say %q at level Warn:\n%s", tc.want, ansi.Strip(footer))
			}
		})
	}
}

// ── Rules 115 and 116 at the sizes of the terminals ──────────────────────────

func TestTheClustersFrameFillsTheScreenAtEverySize(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 30}, {120, 35}, {175, 38}} {
		width, height := size[0], size[1]
		for _, state := range []string{"with rows", "engine down", "blocked"} {
			t.Run(fmt.Sprintf("%dx%d %s", width, height, state), func(t *testing.T) {
				useDefaultTheme(t)
				testutil.FastTimers(t, &components.FooterMsgDuration)
				bench := newClusterBench(t)
				bench.fake.SetClusters(devAndCI()...)
				a := trueColorRouter(t, &fakeView{}, width, height)
				switch state {
				case "engine down":
					bench.fake.ListErr = cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "",
						&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker})
				case "blocked":
					useClusterPlatform(t, cluster.PlatformDarwin)
				}

				openCommand(t, a, "clusters")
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
				if state == "with rows" && !strings.Contains(ansi.Strip(frame), "dev") {
					t.Errorf("the rows are not on screen at %dx%d", width, height)
				}
			})
		}
	}
}

// ── The activity guard's seeds for this view ─────────────────────────────────

// seedClustersFooter puts :clusters on screen with one stopped cluster selected, whose glyph the footer
// must carry once (A-16 criterion 5).
func seedClustersFooter(t *testing.T, a *App) indicator.State {
	t.Helper()
	useClusterPlatform(t, cluster.PlatformLinux)
	fake := clustertest.New(devAndCI()[1]) // ci: 0 of 2 nodes running
	fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: benchToolVersion}
	fake.Caps.TestedVersions = []string{benchToolVersion}
	clustertest.Install(t, fake)
	testutil.FastTimers(t, &components.FooterMsgDuration)

	pump(t, a, a.switchView(command.ViewClusters))
	a.resize(a.width, a.height)
	return indicator.Skipped
}

// seedClustersLoading puts :clusters on screen before the router answered: the table is empty and the
// footer says Loading clusters... with the dot. Its Init Cmd is dropped.
func seedClustersLoading(t *testing.T, a *App) {
	t.Helper()
	delete(a.views, command.ViewClusters)
	_ = a.switchView(command.ViewClusters)
	a.resize(a.width, a.height)
}

// clustersLoadEnd is the answer that ends the load of the seeded view: a verdict that blocks, so nothing
// is read after it.
func clustersLoadEnd() tea.Msg {
	p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformDarwin})
	return shared.ClusterPrerequisitesMsg{State: &shared.ClusterState{Prerequisites: p}}
}
