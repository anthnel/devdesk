package app

import (
	"bytes"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/configuration"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// OC-61a (DEVDESK-877), step 61a.5: the router answers "can this machine create a cluster?" once per
// context, lazily, in ONE Cmd, and keeps the answer in shared.State.Clusters for every view.
//
//   - the view asks with shared.ClusterPrerequisitesRequestMsg (Init; Refresh on ctrl+r), the router
//     answers every view with shared.ClusterPrerequisitesMsg;
//   - cluster.Open runs in Update (it does no I/O); the platform and Detect run in the Cmd, which
//     reads copies only (Rule 110, criterion 5);
//   - App.Init detects nothing: a user who never opens :clusters never starts the tool;
//   - the answer is forgotten at a context switch and when a saved configuration changes the engine.
//
// There is no view yet (OC-62): the tests feed the router the request and the answer by hand, the way
// scan_tools_test.go does. The backend is clustertest.Fake; without clustertest.Install the registry
// is empty and Open answers ErrBackendNotLinked, so no real tool can be reached (G1).

// productionClusterPlatform is the value of the seam before TestMain replaces it: a package-level
// initialiser of a _test.go file runs before TestMain.
var productionClusterPlatform = clusterPlatform

const (
	benchToolPath    = "/opt/tool/bin/x"
	benchToolVersion = "1.0.0"
)

// clusterBench is a router, a view that records what it is sent, and a fake backend that finds a tool
// of a tested version on a Linux machine.
type clusterBench struct {
	a    *App
	view *fakeView
	fake *clustertest.Fake
}

// useClusterPlatform replaces the seam for the test and restores it.
func useClusterPlatform(t testing.TB, p cluster.Platform) {
	t.Helper()
	previous := clusterPlatform
	t.Cleanup(func() { clusterPlatform = previous })
	clusterPlatform = func() cluster.Platform { return p }
}

func newClusterBench(t *testing.T) *clusterBench {
	t.Helper()
	fake := clustertest.New()
	fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: benchToolVersion}
	fake.Caps.TestedVersions = []string{benchToolVersion}
	clustertest.Install(t, fake)
	useClusterPlatform(t, cluster.PlatformLinux)
	view := &fakeView{}
	return &clusterBench{a: router(t, view), view: view, fake: fake}
}

// request sends the router the request of a view and returns the Cmd it answered with.
func (b *clusterBench) request(refresh bool) tea.Cmd {
	_, cmd := b.a.Update(shared.ClusterPrerequisitesRequestMsg{Refresh: refresh})
	return cmd
}

// runDetection runs cmd (the detection, which is the Cmd the router returned) and returns the message it
// produced.
func runDetection(t *testing.T, cmd tea.Cmd) clusterPrerequisitesDetectedMsg {
	t.Helper()
	msg, ok := testutil.MsgOf[clusterPrerequisitesDetectedMsg](cmd)
	if !ok {
		t.Fatal("the Cmd produced no cluster-prerequisites answer")
	}
	return msg
}

// answers counts the broadcasts the view received.
func (b *clusterBench) answers() []shared.ClusterPrerequisitesMsg {
	var out []shared.ClusterPrerequisitesMsg
	for _, m := range b.view.received {
		if msg, ok := m.(shared.ClusterPrerequisitesMsg); ok {
			out = append(out, msg)
		}
	}
	return out
}

// detectNow plays one request through: the Cmd, its answer, back into the router.
func (b *clusterBench) detectNow(t *testing.T, refresh bool) {
	t.Helper()
	cmd := b.request(refresh)
	if cmd == nil {
		t.Fatal("the request started no detection")
	}
	b.a.Update(runDetection(t, cmd))
}

func captureClusterLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return &buf
}

// ── Lazy: nothing starts with the application ────────────────────────────────

func TestInitDoesNotDetectClusterPrerequisites(t *testing.T) {
	b := newClusterBench(t)

	msgs := appInit(t, b.a)

	if got := b.fake.DetectCalls(); got != 0 {
		t.Errorf("App.Init ran the tool %d times, want 0: a user who never opens :clusters never starts it", got)
	}
	if b.a.sharedState.Clusters != nil {
		t.Errorf("shared Clusters = %+v after Init, want nil until a view asks", b.a.sharedState.Clusters)
	}
	for _, m := range msgs {
		if _, ok := m.(clusterPrerequisitesDetectedMsg); ok {
			t.Error("App.Init produced a cluster-prerequisites answer")
		}
	}
}

// Rule 110, criterion 5: the router only starts the Cmd. The platform is read and the tool is run in
// the Cmd, never in Update.
func TestARequestDoesNoIOInUpdate(t *testing.T) {
	b := newClusterBench(t)
	platformReads := 0
	clusterPlatform = func() cluster.Platform { platformReads++; return cluster.PlatformLinux }

	cmd := b.request(false)

	if cmd == nil {
		t.Fatal("a request with nothing known started no detection")
	}
	if platformReads != 0 || b.fake.DetectCalls() != 0 {
		t.Fatalf("Update read the platform %d times and ran the tool %d times, want 0 and 0 (Rule 110)", platformReads, b.fake.DetectCalls())
	}

	runDetection(t, cmd)

	if platformReads != 1 || b.fake.DetectCalls() != 1 {
		t.Errorf("the Cmd read the platform %d times and ran the tool %d times, want 1 and 1", platformReads, b.fake.DetectCalls())
	}
}

// ── One detection, kept, handed to every view ────────────────────────────────

func TestARequestDetectsOnceAndKeepsTheAnswer(t *testing.T) {
	b := newClusterBench(t)
	other := &fakeView{}
	b.a.views["other"] = other // any view the router holds hears the answer, on screen or not

	cmd := b.request(false)
	if b.a.sharedState.Clusters != nil {
		t.Fatal("the answer was in shared.State before the Cmd ran")
	}
	msg := runDetection(t, cmd)
	if b.fake.DetectCalls() != 1 {
		t.Fatalf("Detect was called %d times, want 1", b.fake.DetectCalls())
	}
	b.a.Update(msg)

	state := b.a.sharedState.Clusters
	if state == nil {
		t.Fatal("shared Clusters is nil after the answer")
	}
	if state.Backend == nil {
		t.Error("the opened backend is not kept with the verdict (61a-D3)")
	}
	p := state.Prerequisites
	if p.Problem != cluster.ProblemNone || p.Blocks() {
		t.Errorf("Problem = %v, Blocks() = %v, want nothing in the way", p.Problem, p.Blocks())
	}
	// Criterion 3: the absolute path and the version, read once.
	if p.Tool != (cluster.Tool{Path: benchToolPath, Version: benchToolVersion}) {
		t.Errorf("Tool = %+v, want the one Detect found", p.Tool)
	}
	if got, want := p.ToolLine(), benchToolPath+" "+benchToolVersion; got != want {
		t.Errorf("ToolLine() = %q, want %q", got, want)
	}
	if p.Platform != cluster.PlatformLinux {
		t.Errorf("Platform = %q, want linux", p.Platform)
	}
	for name, v := range map[string]*fakeView{"the view on screen": b.view, "another view": other} {
		got := 0
		for _, m := range v.received {
			if answer, ok := m.(shared.ClusterPrerequisitesMsg); ok {
				got++
				if answer.State != state {
					t.Errorf("%s was handed %+v, want the router's own state", name, answer.State)
				}
			}
		}
		if got != 1 {
			t.Errorf("%s received %d answers, want 1", name, got)
		}
	}

	// A second request, with nothing to refresh, runs nothing: the known answer is sent again.
	again := b.request(false)
	if msgs := testutil.Msgs(again); len(msgs) != 0 {
		for _, m := range msgs {
			if _, ok := m.(clusterPrerequisitesDetectedMsg); ok {
				t.Error("a second request without Refresh started another detection")
			}
		}
	}
	if got := b.fake.DetectCalls(); got != 1 {
		t.Errorf("Detect was called %d times after the second request, want still 1", got)
	}
	if got := len(b.answers()); got != 2 {
		t.Errorf("the view received %d answers, want 2: the known one is sent again to whoever asks", got)
	}
	if b.a.sharedState.Clusters != state {
		t.Error("the second request replaced the state that was kept")
	}
}

// Two views that ask before the answer lands share one detection, and both hear it.
func TestTwoRequestsInFlightStartOneDetection(t *testing.T) {
	b := newClusterBench(t)

	first := b.request(false)
	second := b.request(false)

	for _, m := range testutil.Msgs(second) {
		if _, ok := m.(clusterPrerequisitesDetectedMsg); ok {
			t.Fatal("a second request in flight started a second detection")
		}
	}
	if got := b.fake.DetectCalls(); got != 0 {
		t.Fatalf("the second request ran the tool %d times, want 0", got)
	}
	b.a.Update(runDetection(t, first))

	if got := b.fake.DetectCalls(); got != 1 {
		t.Errorf("Detect was called %d times, want 1", got)
	}
	if b.a.sharedState.Clusters == nil || len(b.answers()) != 1 {
		t.Errorf("the one answer was kept (%v) and broadcast %d times, want kept and broadcast once",
			b.a.sharedState.Clusters != nil, len(b.answers()))
	}
}

// ctrl+r: Refresh detects again, even when an answer is known or one is in flight.
func TestRefreshDetectsAgain(t *testing.T) {
	b := newClusterBench(t)
	b.detectNow(t, false)

	cmd := b.request(true)
	if cmd == nil {
		t.Fatal("Refresh started no detection")
	}
	b.a.Update(runDetection(t, cmd))

	if got := b.fake.DetectCalls(); got != 2 {
		t.Errorf("Detect was called %d times, want 2", got)
	}
	if got := len(b.answers()); got != 2 {
		t.Errorf("the view received %d answers, want 2", got)
	}
}

// A Refresh while a detection is in flight starts a newer one; the older answer is stale.
func TestARefreshInFlightMakesTheOlderAnswerStale(t *testing.T) {
	b := newClusterBench(t)
	older := b.request(false)
	newer := b.request(true)
	if newer == nil {
		t.Fatal("Refresh started no detection")
	}
	olderMsg, newerMsg := runDetection(t, older), runDetection(t, newer)

	b.a.Update(olderMsg)
	if b.a.sharedState.Clusters != nil || len(b.answers()) != 0 {
		t.Fatal("the answer of a detection that is not the latest was kept or broadcast")
	}
	b.a.Update(newerMsg)

	if b.a.sharedState.Clusters == nil || len(b.answers()) != 1 {
		t.Errorf("the latest answer was kept = %v, broadcast %d times, want kept and once",
			b.a.sharedState.Clusters != nil, len(b.answers()))
	}
}

// A detection that was cancelled has nothing to keep and does not leave the router waiting for it:
// the next request detects.
func TestACancelledDetectionKeepsNothing(t *testing.T) {
	b := newClusterBench(t)
	_ = b.request(false)

	b.a.Update(clusterPrerequisitesDetectedMsg{gen: b.a.clusterGen, ok: false})

	if b.a.sharedState.Clusters != nil || len(b.answers()) != 0 {
		t.Error("a cancelled detection was kept or broadcast")
	}
	cmd := b.request(false)
	if cmd == nil {
		t.Fatal("after a cancelled detection a request started nothing: the router waits for an answer that will never come")
	}
	b.a.Update(runDetection(t, cmd))
	if b.a.sharedState.Clusters == nil {
		t.Error("the detection after the cancelled one was not kept")
	}
}

// ── Forgetting: a context switch, an engine change, nothing else ─────────────

func TestAStaleClusterAnswerIsDropped(t *testing.T) {
	b := newClusterBench(t)
	msg := runDetection(t, b.request(false))

	b.a.Update(ContextSwitchCompleteMsg{ContextName: "work", Config: testConfig()})
	b.a.Update(msg)

	if b.a.sharedState.Clusters != nil {
		t.Error("an answer started in the previous context was kept after the switch")
	}
}

func TestContextSwitchForgetsTheClusterPrerequisites(t *testing.T) {
	b := newClusterBench(t)
	b.detectNow(t, false)
	if b.a.sharedState.Clusters == nil {
		t.Fatal("no answer to forget")
	}

	b.a.Update(ContextSwitchCompleteMsg{ContextName: "work", Config: testConfig()})

	if b.a.sharedState.Clusters != nil {
		t.Error("the previous context's prerequisites survived the switch: kubernetes.backend may differ")
	}
}

// What the old context's detection left in flight must not stop the new context from asking.
func TestAfterAContextSwitchARequestDetectsAgain(t *testing.T) {
	b := newClusterBench(t)
	_ = b.request(false) // in flight, never delivered

	b.a.Update(ContextSwitchCompleteMsg{ContextName: "work", Config: testConfig()})
	cmd := b.request(false)

	if cmd == nil {
		t.Fatal("a request after the switch started no detection: the old one was thought to be still running")
	}
	b.a.Update(runDetection(t, cmd))
	if b.a.sharedState.Clusters == nil {
		t.Error("the detection of the new context was not kept")
	}
}

// The tool is run for the engine in use: a saved configuration that changes the engine drops the
// verdict and the backend that was opened for the old one.
func TestEngineChangeForgetsThemAndOpensTheBackendAgainForTheNewEngine(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no engine on PATH: the configured one stays current, unresolved
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(engine.Docker))

	b := newClusterBench(t)
	var envs []cluster.Env
	previousOpeners := cluster.SwapOpenersForTest(map[string]cluster.Opener{
		cluster.DefaultBackend: func(env cluster.Env) (cluster.Backend, error) {
			envs = append(envs, env)
			return b.fake, nil
		},
	})
	t.Cleanup(func() { cluster.SwapOpenersForTest(previousOpeners) })
	b.a.config.App.ContainerEngine = engine.Docker
	b.detectNow(t, false)

	cfg := testConfig()
	cfg.App.ContainerEngine = engine.Podman
	b.a.Update(configuration.ConfigSavedMsg{Config: cfg, EngineChanged: true})

	if b.a.sharedState.Clusters != nil {
		t.Fatal("the prerequisites survived a change of engine")
	}
	b.detectNow(t, false)

	want := []cluster.Env{
		{Engine: engine.Docker, Configured: engine.Docker},
		{Engine: engine.Podman, Configured: engine.Podman},
	}
	if !slices.Equal(envs, want) {
		t.Errorf("the backend was opened with %+v, want %+v", envs, want)
	}
}

// Any other save leaves the answer alone: a theme or a filter does not change what the tool is.
func TestAnotherSaveKeepsThem(t *testing.T) {
	for name, msg := range map[string]configuration.ConfigSavedMsg{
		"nothing flagged": {Config: testConfig()},
		"a theme":         {Config: testConfig(), ThemeChanged: true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newClusterBench(t)
			b.detectNow(t, false)
			state := b.a.sharedState.Clusters

			b.a.Update(msg)

			if b.a.sharedState.Clusters != state || state == nil {
				t.Errorf("a save that did not change the engine dropped the prerequisites")
			}
			if cmd := b.request(false); cmd != nil {
				for _, m := range testutil.Msgs(cmd) {
					if _, ok := m.(clusterPrerequisitesDetectedMsg); ok {
						t.Error("a request after such a save detected again")
					}
				}
			}
			if got := b.fake.DetectCalls(); got != 1 {
				t.Errorf("Detect was called %d times, want 1", got)
			}
		})
	}
}

// ── Verdicts that run no detection ───────────────────────────────────────────

// Criterion 1: macOS, native Windows, WSL1 and the others never reach the tool.
func TestUnsupportedPlatformRunsNoDetection(t *testing.T) {
	for _, platform := range []cluster.Platform{
		cluster.PlatformDarwin, cluster.PlatformWindows, cluster.PlatformWSL1, cluster.PlatformOther,
	} {
		t.Run(string(platform), func(t *testing.T) {
			b := newClusterBench(t)
			useClusterPlatform(t, platform)

			b.detectNow(t, false)

			p := b.a.sharedState.Clusters.Prerequisites
			if p.Problem != cluster.ProblemPlatform || p.Reason() != "Clusters are supported on Linux, WSL2 and Windows for now" {
				t.Errorf("Problem = %v, Reason() = %q, want the platform sentence of the story", p.Problem, p.Reason())
			}
			if got := b.fake.DetectCalls(); got != 0 {
				t.Errorf("Detect was called %d times on %s, want 0", got, platform)
			}
			if a := cluster.CreateAvailability(&p, ""); a.Enabled() || a.Reason != p.Reason() {
				t.Errorf("CreateAvailability = %+v, want N greyed with the platform sentence", a)
			}
		})
	}
}

func TestWSL2RunsTheDetection(t *testing.T) {
	b := newClusterBench(t)
	useClusterPlatform(t, cluster.PlatformWSL2)

	b.detectNow(t, false)

	if b.a.sharedState.Clusters.Prerequisites.Problem != cluster.ProblemNone || b.fake.DetectCalls() != 1 {
		t.Errorf("Problem = %v, Detect calls = %d, want none and 1", b.a.sharedState.Clusters.Prerequisites.Problem, b.fake.DetectCalls())
	}
}

// Criterion 7: an invalid kubernetes.backend is a reason, quoted as written, and no tool runs.
func TestInvalidBackendRunsNoDetection(t *testing.T) {
	b := newClusterBench(t)
	b.a.config.Kubernetes.Backend = "k3d"

	b.detectNow(t, false)

	state := b.a.sharedState.Clusters
	p := state.Prerequisites
	if p.Problem != cluster.ProblemBackend || !p.Blocks() {
		t.Fatalf("Problem = %v, Blocks() = %v, want the backend problem", p.Problem, p.Blocks())
	}
	if !strings.Contains(p.Reason(), `"k3d"`) || !strings.Contains(p.Reason(), "accepted:") {
		t.Errorf("Reason() = %q, want the value that was written and the accepted ones", p.Reason())
	}
	if state.Backend != nil {
		t.Error("a backend is kept for a kubernetes.backend that could not be opened")
	}
	if got := b.fake.DetectCalls(); got != 0 {
		t.Errorf("Detect was called %d times, want 0", got)
	}
	if a := cluster.CreateAvailability(&p, ""); a.Enabled() || a.Reason != p.Reason() {
		t.Errorf("CreateAvailability = %+v, want N greyed with the reason", a)
	}
}

// A build with no backend (or a test without clustertest.Install) says so; no runner is reached.
func TestWithoutALinkedBackendNothingRuns(t *testing.T) {
	previous := cluster.SwapOpenersForTest(nil)
	t.Cleanup(func() { cluster.SwapOpenersForTest(previous) })
	useClusterPlatform(t, cluster.PlatformLinux)
	a := router(t, &fakeView{})

	_, cmd := a.Update(shared.ClusterPrerequisitesRequestMsg{})
	a.Update(runDetection(t, cmd))

	state := a.sharedState.Clusters
	if state == nil || state.Prerequisites.Problem != cluster.ProblemNotLinked {
		t.Fatalf("shared Clusters = %+v, want ProblemNotLinked", state)
	}
	if state.Prerequisites.Reason() != "This build of DevDesk has no cluster backend" {
		t.Errorf("Reason() = %q", state.Prerequisites.Reason())
	}
	if state.Backend != nil {
		t.Error("a backend is kept although none was linked")
	}
}

// A tool that did not answer blocks nothing: N stays offered and the line says what happened.
func TestAMuteToolKeepsNOffered(t *testing.T) {
	b := newClusterBench(t)
	b.fake.ToolResult = cluster.Tool{}
	b.fake.DetectErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDetect, cluster.Name{}, "boom", nil)

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	if p.Problem != cluster.ProblemToolUnanswered || p.Blocks() {
		t.Fatalf("Problem = %v, Blocks() = %v, want a tool that did not answer and blocks nothing", p.Problem, p.Blocks())
	}
	if a := cluster.CreateAvailability(&p, ""); !a.Enabled() {
		t.Errorf("CreateAvailability = %+v, want N offered", a)
	}
	if got, want := p.Notice(), (cluster.Notice{Text: "The cluster tool did not answer when asked for its version — check logs", Level: cluster.NoticeError}); got != want {
		t.Errorf("Notice() = %+v, want %+v", got, want)
	}
}

// Criterion 4: a version outside N and N-1 is an Info and nothing is greyed.
func TestAnUntestedVersionIsAnInfoAndGreysNothing(t *testing.T) {
	b := newClusterBench(t)
	b.fake.ToolResult = cluster.Tool{Path: benchToolPath, Version: "0.31.0"}

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	want := cluster.Notice{Text: "The cluster tool version is not among the tested versions — everything stays available", Level: cluster.NoticeInfo}
	if p.Notice() != want || p.Blocks() {
		t.Errorf("Notice() = %+v, Blocks() = %v, want %+v and not blocking", p.Notice(), p.Blocks(), want)
	}
	if a := cluster.CreateAvailability(&p, ""); !a.Enabled() {
		t.Errorf("CreateAvailability = %+v, want N offered", a)
	}
}

// Criterion 2: no tool on PATH greys N with the sentence that points to the documentation.
func TestNoToolGreysN(t *testing.T) {
	b := newClusterBench(t)
	b.fake.ToolResult = cluster.Tool{}
	b.fake.DetectErr = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil)

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	a := cluster.CreateAvailability(&p, "")
	want := "No cluster tool found on this machine — see the Clusters page of the documentation"
	if a.Enabled() || a.Reason != want {
		t.Errorf("CreateAvailability = %+v, want N greyed with %q", a, want)
	}
	if p.ToolLine() != "" {
		t.Errorf("ToolLine() = %q, want none", p.ToolLine())
	}
}

// Criterion 6, as far as the router goes: the sentence of OC-24 (components.EngineDown, fed by the
// view's own lists) is handed to CreateAvailability as it is. The end-to-end wiring is OC-62's.
func TestAnEngineDownSentenceGreysN(t *testing.T) {
	b := newClusterBench(t)
	b.detectNow(t, false)
	p := b.a.sharedState.Clusters.Prerequisites
	if !cluster.CreateAvailability(&p, "").Enabled() {
		t.Fatal("N is greyed on a machine that is fine")
	}

	var down components.EngineDown
	if !down.Observe(&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker ps"}) {
		t.Fatal("the engine layer produced no sentence to relay")
	}
	got := cluster.CreateAvailability(&p, down.Text())

	if got.Enabled() || got.Reason != down.Text() || got.Reason == "" {
		t.Errorf("CreateAvailability = %+v, want N greyed with %q, word for word", got, down.Text())
	}
}

// ── The engine in use ────────────────────────────────────────────────────────

func TestTheEngineIsTheCurrentOne(t *testing.T) {
	tests := []struct {
		name       string
		current    string
		configured string
	}{
		{"podman pinned", engine.Podman, engine.Podman},
		{"docker found by auto", engine.Docker, engine.Auto},
		{"podman by path", engine.Podman, "/opt/x/podman-remote"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := engine.Current()
			t.Cleanup(func() { engine.SetCurrent(previous) })
			engine.SetCurrent(engine.ShapeFor(tt.current))
			b := newClusterBench(t)
			b.a.config.App.ContainerEngine = tt.configured
			var got []cluster.Env
			previousOpeners := cluster.SwapOpenersForTest(map[string]cluster.Opener{
				cluster.DefaultBackend: func(env cluster.Env) (cluster.Backend, error) {
					got = append(got, env)
					return b.fake, nil
				},
			})
			t.Cleanup(func() { cluster.SwapOpenersForTest(previousOpeners) })

			b.detectNow(t, false)

			want := []cluster.Env{{Engine: tt.current, Configured: tt.configured}}
			if !slices.Equal(got, want) {
				t.Errorf("the backend was opened with %+v, want %+v", got, want)
			}
		})
	}
}

// ── Logs ─────────────────────────────────────────────────────────────────────

// An unclassified failure is logged through cluster.LogText (the cause is there, redacted), never
// through %v (Rule 128).
func TestAClusterDetectionFailureIsLogged(t *testing.T) {
	b := newClusterBench(t)
	err := cluster.NewError(cluster.ClassUnknown, cluster.OpDetect, cluster.Name{}, "boom with https://u:secret@host/x", nil)
	b.fake.DetectErr = err
	logs := captureClusterLog(t)

	b.detectNow(t, false)

	out := logs.String()
	if !strings.Contains(out, cluster.LogText(err)) {
		t.Errorf("the log does not hold %q:\n%s", cluster.LogText(err), out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("the log does not hold the cause of the failure:\n%s", out)
	}
	if strings.Contains(out, "secret") {
		t.Errorf("the log holds the credential of a URL in the cause:\n%s", out)
	}
}

func TestAHealthyDetectionLogsNoError(t *testing.T) {
	b := newClusterBench(t)
	logs := captureClusterLog(t)

	b.detectNow(t, false)

	if out := logs.String(); strings.Contains(out, "ERROR") {
		t.Errorf("a detection that found the tool logged an error:\n%s", out)
	}
}

// ── Nothing is written, nothing is started ───────────────────────────────────

// Criterion 5: no file, no configuration, no process but the one Detect (here the fake).
func TestDetectingWritesNothing(t *testing.T) {
	b := newClusterBench(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	before := filesUnder(t, home)

	b.detectNow(t, false)
	b.detectNow(t, true)

	if after := filesUnder(t, home); !slices.Equal(before, after) {
		t.Errorf("the files under HOME changed: before %v, after %v", before, after)
	}
	if calls := b.fake.Calls(); len(calls) != 0 {
		t.Errorf("the journal of the backend holds %v, want no creation and no deletion", calls)
	}
	if b.a.config.Kubernetes.Backend != "" || len(b.a.config.Kubernetes.Profiles) != 0 {
		t.Errorf("the configuration was changed: %+v", b.a.config.Kubernetes)
	}
}

func filesUnder(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// ── The seam ─────────────────────────────────────────────────────────────────

// TestMain replaces clusterPlatform, so nothing else would notice a router that stopped reading the
// machine in production: this pins the real wiring (the pattern of TestDetectToolsIsScanDetectInProduction).
func TestClusterPlatformIsTheMachinesInProduction(t *testing.T) {
	got := reflect.ValueOf(productionClusterPlatform).Pointer()
	want := reflect.ValueOf(machinePlatform).Pointer()
	if got != want {
		t.Error("production clusterPlatform is not machinePlatform: the router would not read the machine")
	}
	if reflect.ValueOf(clusterPlatform).Pointer() == want {
		t.Error("clusterPlatform is still machinePlatform in the tests: TestMain must neutralise it")
	}
	if got, want := machinePlatform(), cluster.CurrentPlatform(runtime.GOOS, wslenv.DetectKind()); got != want {
		t.Errorf("machinePlatform() = %q, want cluster.CurrentPlatform(GOOS, wslenv.DetectKind()) = %q", got, want)
	}
}
