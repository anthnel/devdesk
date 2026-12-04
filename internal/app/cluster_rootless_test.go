package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-61b1 (DEVDESK-878): the rootless facts travel the way the CPUs and the memory do (OC-61b3): read ONCE per
// detection in the Cmd (never in Update), kept in shared.State.Clusters, handed to every view. Nothing new is
// asked: the one `info` of the engine now also says whether it runs without root, its cgroup version and its
// controllers.
//
// Expected production API:
//
//	// internal/app/cluster_prerequisites.go: readClusterHostFacts copies docker.ClusterHost.Rootless, .Cgroup and
//	// .Controllers into cluster.HostFacts (docker.RootlessYes/No/Unknown to cluster.KnownYes/No/Unknown).
//	// The journal line of the answer says the block with fixed words, never the controllers:
//	//   Cluster prerequisites for context <name>: <problem>, create: <none | not delegated | cgroup v1>
//
// Derived lines, not measured (the states were not observed on a machine, section 5 of the note of 2026-12-04):
// the rootless Podman without cpu and the cgroup v1 host. The measured lines are the two of its section 1.

// podmanClusterHostTemplate is the template of Podman's ClusterHost, spelled from the measurement (the three
// rootless placeholders) and not read from the engine package, so a template that drifts fails the test.
const podmanClusterHostTemplate = "{{.Host.CPUs}}\t{{.Host.MemTotal}}\t{{.Host.Security.Rootless}}\t{{.Host.CgroupsVersion}}\t{{.Host.CgroupControllers}}"

const (
	measuredRootlessInfo = "4\t8589934592\ttrue\tv2\t[cpuset cpu io memory pids]\n"
	derivedNoCPUInfo     = "4\t8589934592\ttrue\tv2\t[cpuset io memory pids]\n"
	derivedV1Info        = "4\t8589934592\ttrue\tv1\t[]\n"
)

const (
	sentenceNoCPU = "Cannot create a cluster as a regular user: CPU is not delegated (see ?)"
	sentenceNoV2  = "Cannot create a cluster as a regular user: cgroup v2 is needed (see ?)"
)

// rootlessBench is a bench whose backend declares what the tool needs as a regular user.
func rootlessBench(t *testing.T) *clusterBench {
	t.Helper()
	b := newClusterBench(t)
	b.fake.Caps.RootlessCgroup = 2
	b.fake.Caps.RootlessControllers = []string{"cpu", "memory", "pids"}
	return b
}

func TestTheRootlessFactsReachTheViewThroughTheDetection(t *testing.T) {
	b := rootlessBench(t)
	reader := useClusterHost(t, cluster.HostFacts{
		Engine: engine.Podman, CPUs: 4, MemTotal: 8 * gibibyte,
		Rootless: cluster.KnownYes, Cgroup: 2, Controllers: []string{"cpuset", "io", "memory", "pids"},
	}, nil)

	cmd := b.request(false)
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
	p := state.Prerequisites
	if got := p.CreateReason(); got != sentenceNoCPU {
		t.Errorf("CreateReason() = %q, want %q", got, sentenceNoCPU)
	}
	if p.Blocks() || p.Problem != cluster.ProblemNone || p.Tool.Path != benchToolPath {
		t.Errorf("Problem = %v, Blocks() = %v, Tool = %+v: a rootless block must leave the verdict as it is", p.Problem, p.Blocks(), p.Tool)
	}
	if a := cluster.CreateAvailability(&p, ""); a.Reason != sentenceNoCPU {
		t.Errorf("CreateAvailability = %+v, want N greyed with the sentence", a)
	}
	for _, answer := range b.answers() {
		if answer.State != state {
			t.Errorf("a view was handed %+v, want the router's own state", answer.State)
		}
	}
}

// ctrl+r reads the facts again: the machine was fixed (a drop-in, a new login), and N comes back.
func TestCtrlRGivesNBackWhenTheDelegationIsFixed(t *testing.T) {
	b := rootlessBench(t)
	useClusterHost(t, cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 2, Controllers: []string{"memory", "pids"}}, nil)
	b.detectNow(t, false)
	if got := b.a.sharedState.Clusters.Prerequisites.CreateReason(); got == "" {
		t.Fatal("setup: the first detection did not grey N")
	}
	useClusterHost(t, cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 2, Controllers: []string{"cpuset", "cpu", "io", "memory", "pids"}}, nil)

	b.detectNow(t, true)

	p := b.a.sharedState.Clusters.Prerequisites
	if got := p.CreateReason(); got != "" {
		t.Errorf("CreateReason() = %q after the fix and ctrl+r, want N back", got)
	}
}

// The journal says the block with fixed words, never a controller, a path or the engine's text.
func TestTheJournalSaysTheRootlessBlockInFixedWords(t *testing.T) {
	tests := []struct {
		name  string
		facts cluster.HostFacts
		want  string
	}{
		{"nothing in the way", cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownNo, Cgroup: 2}, ", create: none"},
		{"cpu not delegated", cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 2, Controllers: []string{"memory"}}, ", create: not delegated"},
		{"cgroup v1", cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 1}, ", create: cgroup v1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := rootlessBench(t)
			useClusterHost(t, tt.facts, nil)
			logs := captureClusterLog(t)

			b.detectNow(t, false)

			var lines []string
			for _, l := range strings.Split(logs.String(), "\n") {
				if strings.Contains(l, "Cluster prerequisites for context") {
					lines = append(lines, l)
				}
			}
			if len(lines) != 1 || !strings.HasSuffix(lines[0], tt.want) {
				t.Errorf("the journal holds %q, want one line ending with %q", lines, tt.want)
			}
		})
	}
}

// ── The real chain: the engine's own line, through docker.ReadClusterHost and the adapter ──

func infoScenario(name, stdout string) fakecli.Scenario {
	template := "{{.NCPU}}\t{{.MemTotal}}"
	if name == engine.Podman {
		template = podmanClusterHostTemplate
	}
	return fakecli.Scenario{{Tool: name, Args: []string{"info", "--format", template}, Reply: fakecli.Reply{Stdout: stdout}}}
}

func TestTheRealReadFeedsTheRootlessRule(t *testing.T) {
	tests := []struct {
		name   string
		engine string
		stdout string
		want   string // CreateReason
	}{
		{"measured: rootless Podman, cpu delegated", engine.Podman, measuredRootlessInfo, ""},
		{"derived: rootless Podman without cpu", engine.Podman, derivedNoCPUInfo, sentenceNoCPU},
		{"derived: rootless Podman on cgroup v1", engine.Podman, derivedV1Info, sentenceNoV2},
		{"measured: rootful Podman", engine.Podman, "4\t8589934592\tfalse\tv2\t[cpuset cpu io memory hugetlb pids rdma misc]\n", ""},
		// Docker: its template reads no such field; a line that carries them anyway is not read.
		{"Docker, whatever its line says", engine.Docker, derivedV1Info, ""},
		{"Docker, its own two fields", engine.Docker, "4\t8589934592\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pinEngine(t, tt.engine)
			useProductionClusterHost(t)
			b := rootlessBench(t)
			fake := fakecli.Install(t, infoScenario(tt.engine, tt.stdout), tt.engine)

			b.detectNow(t, false)

			if calls := fake.Invocations(); len(calls) != 1 {
				t.Fatalf("the engine was started %d times, want exactly one info: %+v", len(calls), calls)
			}
			p := b.a.sharedState.Clusters.Prerequisites
			if got := p.CreateReason(); got != tt.want {
				t.Errorf("CreateReason() = %q, want %q", got, tt.want)
			}
			if p.Host.Engine != tt.engine || p.Host.CPUs != 4 || p.Host.MemTotal != 8*gibibyte {
				t.Errorf("Host = %+v, want the engine %q and its two numbers", p.Host, tt.engine)
			}
			if tt.engine == engine.Docker && (p.Host.Rootless != cluster.KnownUnknown || p.Host.Cgroup != 0 || p.Host.Controllers != nil) {
				t.Errorf("Host = %+v on Docker, want no rootless fact", p.Host)
			}
		})
	}
}

// What the engine says never reaches a surface but through a filtered list that only the rule reads: a canary
// controller (a valid name the tool does not need) and a hostile one (rejected by the reader as a whole) are on
// no screen, no title, no footer, no state of the router and no line of the journal.
func TestNoRawEngineValueOfTheRootlessFactsReachesASurface(t *testing.T) {
	for name, line := range map[string]string{
		"a valid name":   "4\t8589934592\ttrue\tv2\t[canary_ctl memory pids]\n",
		"a hostile name": "4\t8589934592\ttrue\tv2\t[cpu /home/canary-user/.config memory pids]\n",
	} {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, engine.Podman)
			useProductionClusterHost(t)
			b := rootlessBench(t)
			fakecli.Install(t, infoScenario(engine.Podman, line), engine.Podman)
			logs := captureClusterLog(t)

			b.detectNow(t, false)

			p := b.a.sharedState.Clusters.Prerequisites
			surfaces := map[string]string{
				"router screen":   ansi.Strip(b.a.Render()),
				"window title":    b.a.View().WindowTitle,
				"router footer":   ansi.Strip(b.a.renderViewFooter()),
				"the journal":     logs.String(),
				"the notice":      p.Notice().Text,
				"the create text": p.CreateReason() + p.CreateCause() + strings.Join(p.CreateFixes(), "\n"),
				"jobs registry":   fmt.Sprintf("%+v %+v", b.a.jobs.Snapshot(), b.a.jobs.Failures()),
			}
			for what, text := range surfaces {
				if strings.Contains(text, "canary_ctl") || strings.Contains(text, "canary-user") || strings.Contains(text, "/.config") {
					t.Errorf("%s holds a word of the engine's controller list: %q", what, text)
				}
			}
		})
	}
}

// Forgotten with the prerequisites, like every fact of the host: a context switch asks the engine again.
func TestTheRootlessBlockIsForgottenWithThePrerequisites(t *testing.T) {
	b := rootlessBench(t)
	useClusterHost(t, cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 1}, nil)
	b.detectNow(t, false)

	b.a.Update(ContextSwitchCompleteMsg{ContextName: "work", Config: testConfig()})

	if b.a.sharedState.Clusters != nil {
		t.Fatal("the verdict of the previous context, rootless block included, survived the switch")
	}
}
