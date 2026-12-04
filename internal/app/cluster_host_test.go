package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/configuration"
)

// OC-61b3 (DEVDESK-878), step 3.3: the facts of the engine (its CPUs and memory) are read in the Cmd of the
// detection of OC-61a, once per detection, never in Update (Rule 110, criterion 5).
//
// Expected production API (internal/app/cluster_prerequisites.go):
//
//	// clusterHostFacts reads what the engine says of this machine. A variable so a test can set it: TestMain
//	// replaces it with an empty read (harness_test.go), so a detection never reaches the engine of the machine.
//	// engineName is engine.Current().Name copied in Update, never read in the Cmd.
//	var clusterHostFacts = readClusterHostFacts
//	func readClusterHostFacts(ctx context.Context, engineName string) (cluster.HostFacts, error) // docker.ReadClusterHost
//
// detectClusterPrerequisites passes CheckPrerequisites a readHost closure over clusterHostFacts and the engine
// name; a failure that is no cancellation is logged in the Cmd as `ERROR [app] cluster host facts: <LogText>`
// (docker.LogText(err), never the engine's words in any footer) and the verdict goes on without the facts.

// productionClusterHostFacts is the seam before TestMain replaces it: a package-level initialiser of a
// _test.go file runs before TestMain.
var productionClusterHostFacts = clusterHostFacts

// hostRead is what the seam saw.
type hostRead struct {
	engine string
	ctx    context.Context
}

// hostReader replaces the seam with one that answers facts and err, and records its calls.
type hostReader struct {
	mu    sync.Mutex
	reads []hostRead
}

func useClusterHost(t testing.TB, facts cluster.HostFacts, err error) *hostReader {
	t.Helper()
	r := &hostReader{}
	previous := clusterHostFacts
	t.Cleanup(func() { clusterHostFacts = previous })
	clusterHostFacts = func(ctx context.Context, engineName string) (cluster.HostFacts, error) {
		r.mu.Lock()
		r.reads = append(r.reads, hostRead{engineName, ctx})
		r.mu.Unlock()
		return facts, err
	}
	return r
}

func (r *hostReader) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reads)
}

// useProductionClusterHost puts the real read back for the test, which then reaches the engine on PATH:
// the test installs a fake one (fakecli) first or fails on the guard of the real engine.
func useProductionClusterHost(t testing.TB) {
	t.Helper()
	previous := clusterHostFacts
	t.Cleanup(func() { clusterHostFacts = previous })
	clusterHostFacts = productionClusterHostFacts
}

func pinEngine(t *testing.T, name string) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(name))
}

const gibibyte = int64(1) << 30

// ── Rule 110: no read in Update, one in the Cmd ──────────────────────────────

func TestTheDetectionReadsTheEngineOnceInTheCmd(t *testing.T) {
	b := newClusterBench(t)
	reader := useClusterHost(t, cluster.HostFacts{Engine: "docker", CPUs: 6, MemTotal: 8 * gibibyte}, nil)

	cmd := b.request(false)

	if cmd == nil {
		t.Fatal("a request with nothing known started no detection")
	}
	if got := reader.calls(); got != 0 {
		t.Fatalf("Update read the engine %d times, want 0 (Rule 110)", got)
	}

	b.a.Update(runDetection(t, cmd))

	if got := reader.calls(); got != 1 {
		t.Errorf("the Cmd read the engine %d times, want exactly 1", got)
	}
	state := b.a.sharedState.Clusters
	if state == nil {
		t.Fatal("no answer was kept")
	}
	host := state.Prerequisites.Host
	if host.CPUs != 6 || host.MemTotal != 8*gibibyte || host.Engine != "docker" {
		t.Errorf("Host = %+v, want what the engine said", host)
	}
	// The same state every view hears.
	for _, answer := range b.answers() {
		if answer.State != state {
			t.Errorf("a view was handed %+v, want the router's own state", answer.State)
		}
	}
}

// The name of the engine put on the facts is the one of the request, copied in Update: it is a label, since
// docker.ReadClusterHost reads engine.Current() when the Cmd runs. A switch that lands before the Cmd runs is
// not read through this label: the answer is stale and dropped by the generation (a saved EngineChanged or a
// context switch forgets the prerequisites), see TestHostFactsAreForgottenWithThePrerequisites.
func TestTheEngineAskedIsTheOneCopiedInUpdate(t *testing.T) {
	b := newClusterBench(t)
	pinEngine(t, engine.Podman)
	reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)

	cmd := b.request(false)
	engine.SetCurrent(engine.ShapeFor(engine.Docker)) // the engine changes before the Cmd runs
	b.a.Update(runDetection(t, cmd))

	if len(reader.reads) != 1 || reader.reads[0].engine != engine.Podman {
		t.Errorf("the read asked %+v, want one read for podman: the name is copied in Update", reader.reads)
	}
}

// It shares the 10 s deadline of the detection: the context handed to the seam has one.
func TestTheHostReadIsBoundedByTheDetectionDeadline(t *testing.T) {
	b := newClusterBench(t)
	reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)

	b.a.Update(runDetection(t, b.request(false)))

	if len(reader.reads) != 1 {
		t.Fatalf("%d reads, want 1", len(reader.reads))
	}
	deadline, ok := reader.reads[0].ctx.Deadline()
	if !ok {
		t.Fatal("the read got a context with no deadline")
	}
	if deadline.IsZero() {
		t.Error("the deadline is the zero time")
	}
}

func TestInitDoesNotReadTheEngineForClusters(t *testing.T) {
	b := newClusterBench(t)
	reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)

	appInit(t, b.a)

	if got := reader.calls(); got != 0 {
		t.Errorf("App.Init read the engine %d times for the clusters, want 0: a user who never opens :clusters never asks", got)
	}
}

// Nothing is asked of the engine when the detection stops before it: a platform that is refused.
func TestAnUnsupportedPlatformReadsNoEngine(t *testing.T) {
	b := newClusterBench(t)
	useClusterPlatform(t, cluster.PlatformDarwin)
	reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)

	b.detectNow(t, false)

	if got := reader.calls(); got != 0 {
		t.Errorf("the engine was read %d times on a platform that is refused, want 0", got)
	}
	if h := b.a.sharedState.Clusters.Prerequisites.Host; h.CPUs != 0 || h.MemTotal != 0 {
		t.Errorf("Host = %+v for a verdict that read nothing", h)
	}
}

// ── Forgotten with the prerequisites, read again on ctrl+r ───────────────────

func TestHostFactsAreForgottenWithThePrerequisites(t *testing.T) {
	t.Run("a context switch", func(t *testing.T) {
		b := newClusterBench(t)
		reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)
		b.detectNow(t, false)

		b.a.Update(ContextSwitchCompleteMsg{ContextName: "work", Config: testConfig()})

		if b.a.sharedState.Clusters != nil {
			t.Fatal("the facts of the previous context survived the switch")
		}
		b.detectNow(t, false)
		if got := reader.calls(); got != 2 {
			t.Errorf("the engine was read %d times, want 2: the new context reads again", got)
		}
	})
	t.Run("an engine change", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir()) // no engine on PATH: the configured one stays current, unresolved
		pinEngine(t, engine.Docker)
		b := newClusterBench(t)
		reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)
		b.detectNow(t, false)

		cfg := testConfig()
		cfg.App.ContainerEngine = engine.Podman
		b.a.Update(configuration.ConfigSavedMsg{Config: cfg, EngineChanged: true})

		if b.a.sharedState.Clusters != nil {
			t.Fatal("the facts of the previous engine survived the change")
		}
		b.detectNow(t, false)
		if got := reader.calls(); got != 2 {
			t.Errorf("the engine was read %d times, want 2", got)
		}
		if got := reader.reads[1].engine; got != engine.Podman {
			t.Errorf("the second read asked %q, want the new engine", got)
		}
	})
	t.Run("another save keeps them", func(t *testing.T) {
		b := newClusterBench(t)
		reader := useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: gibibyte}, nil)
		b.detectNow(t, false)
		state := b.a.sharedState.Clusters

		b.a.Update(configuration.ConfigSavedMsg{Config: testConfig(), ThemeChanged: true})
		b.request(false)

		if b.a.sharedState.Clusters != state || reader.calls() != 1 {
			t.Errorf("a save that did not change the engine dropped the facts or read again (%d reads)", reader.calls())
		}
	})
}

func TestCtrlRReadsTheHostFactsAgain(t *testing.T) {
	b := newClusterBench(t)
	useClusterHost(t, cluster.HostFacts{CPUs: 2, MemTotal: 2 * gibibyte}, nil)
	b.detectNow(t, false)
	if got := b.a.sharedState.Clusters.Prerequisites.Host.MemTotal; got != 2*gibibyte {
		t.Fatalf("setup: MemTotal = %d", got)
	}
	reader := useClusterHost(t, cluster.HostFacts{CPUs: 8, MemTotal: 16 * gibibyte}, nil) // Docker Desktop was given more

	b.detectNow(t, true)

	if got := reader.calls(); got != 1 {
		t.Errorf("a Refresh read the engine %d times, want 1", got)
	}
	if got := b.a.sharedState.Clusters.Prerequisites.Host; got.CPUs != 8 || got.MemTotal != 16*gibibyte {
		t.Errorf("Host = %+v after ctrl+r, want the new facts", got)
	}
	// A request with nothing to refresh reads nothing.
	b.request(false)
	if got := reader.calls(); got != 1 {
		t.Errorf("a plain request read the engine again (%d reads)", got)
	}
}

// ── A read that fails ────────────────────────────────────────────────────────

func TestAHostReadFailureLogsOneLineAndBlocksNothing(t *testing.T) {
	b := newClusterBench(t)
	cause := errors.New("info: exit status 125")
	useClusterHost(t, cluster.HostFacts{CPUs: 4, MemTotal: 5 * gibibyte}, cause) // facts beside an error are dropped
	logs := captureClusterLog(t)

	b.detectNow(t, false)

	state := b.a.sharedState.Clusters
	if state == nil {
		t.Fatal("a failed read of the engine dropped the whole answer")
	}
	p := state.Prerequisites
	if p.Blocks() || p.Problem != cluster.ProblemNone {
		t.Errorf("Problem = %v, Blocks() = %v: an engine that did not answer is no verdict", p.Problem, p.Blocks())
	}
	if p.Host.CPUs != 0 || p.Host.MemTotal != 0 {
		t.Errorf("Host = %+v, want the zero value after a failed read", p.Host)
	}
	if p.Tool.Path != benchToolPath {
		t.Errorf("Tool = %+v: the tool Detect found was lost", p.Tool)
	}
	if a := cluster.CreateAvailability(&p, ""); !a.Enabled() {
		t.Errorf("CreateAvailability = %+v, want N lit", a)
	}
	want := "ERROR [app] cluster host facts: " + docker.LogText(cause)
	if got := strings.Count(logs.String(), "cluster host facts:"); got != 1 {
		t.Errorf("the journal holds %d lines about the host facts, want 1:\n%s", got, logs)
	}
	if !strings.Contains(logs.String(), want) {
		t.Errorf("the journal lacks %q:\n%s", want, logs)
	}
}

// A read that was cancelled has nothing to keep, as a cancelled Detect: no answer, no line.
func TestACancelledHostReadKeepsNothing(t *testing.T) {
	b := newClusterBench(t)
	useClusterHost(t, cluster.HostFacts{}, fmt.Errorf("docker info: %w", context.Canceled))
	logs := captureClusterLog(t)

	msg := runDetection(t, b.request(false))

	if msg.ok {
		t.Error("a cancelled read produced an answer to keep")
	}
	b.a.Update(msg)
	if b.a.sharedState.Clusters != nil {
		t.Error("a cancelled detection was kept")
	}
	if strings.Contains(logs.String(), "cluster host facts") {
		t.Errorf("a cancellation was logged as a failure:\n%s", logs)
	}
	// And the next request detects again.
	if cmd := b.request(false); cmd == nil {
		t.Error("after a cancelled read a request started nothing")
	}
}

// ── The seam and the real read ───────────────────────────────────────────────

func TestClusterHostFactsIsTheEnginesInProduction(t *testing.T) {
	got := reflect.ValueOf(productionClusterHostFacts).Pointer()
	want := reflect.ValueOf(readClusterHostFacts).Pointer()
	if got != want {
		t.Error("production clusterHostFacts is not readClusterHostFacts: the router would not read the engine")
	}
	if reflect.ValueOf(clusterHostFacts).Pointer() == want {
		t.Error("clusterHostFacts is still the real read in the tests: TestMain must neutralise it")
	}
}

// The adapter, through the real docker.ReadClusterHost and a fake engine: ONE `info`, the engine's own
// template, the engine named in the facts. Strict: any other argv fails the test.
func TestTheRealReadAsksTheEngineOneInfo(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			useProductionClusterHost(t)
			b := newClusterBench(t) // fake backend; Install of the backend before the engine's PATH
			template := "{{.NCPU}}\t{{.MemTotal}}"
			if name == engine.Podman {
				template = "{{.Host.CPUs}}\t{{.Host.MemTotal}}"
			}
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"info", "--format", template}, Reply: fakecli.Reply{Stdout: "4\t8589934592\n"}},
			}, name)

			b.detectNow(t, false)

			calls := fake.Invocations()
			if len(calls) != 1 {
				t.Fatalf("the engine was started %d times, want exactly one info: %+v", len(calls), calls)
			}
			host := b.a.sharedState.Clusters.Prerequisites.Host
			if host.CPUs != 4 || host.MemTotal != 8*gibibyte || host.Engine != name {
				t.Errorf("Host = %+v, want 4 CPUs, 8 GiB and the engine %q", host, name)
			}
		})
	}
}

// ── Criterion 5 and the canary: what the engine says stays out of the surfaces ──

// A refusal of the engine is read as a state, not as text: the words of its stderr, a host name in them
// included, reach no screen, no title, no footer and no state of the router.
func TestAnEngineRefusalLeavesNoWordOfTheEngineOnASurface(t *testing.T) {
	const canaryHost = "canary-host.invalid"
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			useProductionClusterHost(t)
			b := newClusterBench(t)
			template := "{{.NCPU}}\t{{.MemTotal}}"
			if name == engine.Podman {
				template = "{{.Host.CPUs}}\t{{.Host.MemTotal}}"
			}
			fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"info", "--format", template}, Reply: fakecli.Reply{
					Stderr: "Cannot connect to the Docker daemon at tcp://" + canaryHost + ":2375. Is the docker daemon running?\n", Exit: 1,
				}},
			}, name)

			b.detectNow(t, false)

			p := b.a.sharedState.Clusters.Prerequisites
			if p.Blocks() || p.Host.MemTotal != 0 {
				t.Fatalf("Prerequisites = %+v, want no block and unknown facts", p)
			}
			surfaces := map[string]string{
				"router screen":   ansi.Strip(b.a.Render()),
				"window title":    b.a.View().WindowTitle,
				"router footer":   ansi.Strip(b.a.renderViewFooter()),
				"shared state":    fmt.Sprintf("%+v", *b.a.sharedState.Clusters),
				"jobs registry":   fmt.Sprintf("%+v %+v", b.a.jobs.Snapshot(), b.a.jobs.Failures()),
				"the notice":      p.Notice().Text,
				"the create text": cluster.CreateAvailability(&p, "").Reason,
			}
			for what, text := range surfaces {
				if strings.Contains(text, canaryHost) || strings.Contains(text, "daemon") {
					t.Errorf("%s holds a word of the engine: %q", what, text)
				}
			}
		})
	}
}

// What the journal may hold of a refusal (OC-24): one line, the first of the engine's stderr, with a URL
// reduced (logredact.Line keeps its scheme, host and path and replaces the identifier by `***@`). So the
// host of a URL legitimately reaches the journal, and the credentials of that URL, as any secret the engine
// printed with it, must not: the canary is the password of the URL, and the host is a name that is not it.
func TestAnEngineRefusalReachesTheJournalWithoutItsCredentials(t *testing.T) {
	const host = "engine-host.invalid"
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, name)
			useProductionClusterHost(t)
			b := newClusterBench(t)
			journal := canary.CaptureLog(t, "journal")
			template := "{{.NCPU}}\t{{.MemTotal}}"
			if name == engine.Podman {
				template = "{{.Host.CPUs}}\t{{.Host.MemTotal}}"
			}
			fakecli.Install(t, fakecli.Scenario{
				{Tool: name, Args: []string{"info", "--format", template}, Reply: fakecli.Reply{
					Stderr: "Cannot connect to the Docker daemon at tcp://user:" + canary.Value + "@" + host + ":2375. Is the docker daemon running?\n" +
						"a second line the journal never needs\n",
					Exit: 1,
				}},
			}, name)

			b.detectNow(t, false)

			canary.AssertAbsent(t, journal)
			parts, err := journal.Read()
			if err != nil {
				t.Fatal(err)
			}
			var text string
			for _, p := range parts {
				text += p.Text
			}
			if got := strings.Count(text, "ERROR [app] cluster host facts:"); got != 1 {
				t.Errorf("the journal holds %d lines about the host facts, want 1:\n%s", got, text)
			}
			// What is true today, written down: the URL is reduced (identifier gone) and its host stays, so a
			// remote engine's name is in the journal, as it is for every other read of OC-24.
			if !strings.Contains(text, "tcp://***@"+host) {
				t.Errorf("the journal lacks the reduced URL tcp://***@%s:\n%s", host, text)
			}
			if strings.Contains(text, "a second line") {
				t.Errorf("the journal holds more than the first line of the engine's text:\n%s", text)
			}
		})
	}
}
