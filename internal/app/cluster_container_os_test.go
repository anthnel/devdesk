package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-87h (DEVDESK-987): the detection on a native Windows machine. Docker's operating system (the mode of
// Docker Desktop) is read in the Cmd of the detection, only on Windows and only with Docker, once; Podman
// is refused on Windows before anything is asked. A Windows containers answer is INVENTED here (no engine
// in that mode was recorded); `linux` is the measured one.

// productionClusterContainerOS is the seam before TestMain replaces it.
var productionClusterContainerOS = clusterContainerOS

type osReader struct {
	mu    sync.Mutex
	reads int
}

func useContainerOS(t testing.TB, engineOS cluster.ContainerOS, err error) *osReader {
	t.Helper()
	r := &osReader{}
	previous := clusterContainerOS
	t.Cleanup(func() { clusterContainerOS = previous })
	clusterContainerOS = func(context.Context) (cluster.ContainerOS, error) {
		r.mu.Lock()
		r.reads++
		r.mu.Unlock()
		return engineOS, err
	}
	return r
}

func (r *osReader) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

// windowsBench is a bench whose backend declares Windows with Docker only there, like the real one.
func windowsBench(t *testing.T, engineName string) *clusterBench {
	t.Helper()
	pinEngine(t, engineName)
	b := newClusterBench(t)
	b.fake.Caps.Platforms = append(b.fake.Caps.Platforms, cluster.PlatformWindows)
	b.fake.Caps.PlatformEngines = map[cluster.Platform][]string{cluster.PlatformWindows: {engine.Docker}}
	useClusterPlatform(t, cluster.PlatformWindows)
	return b
}

func TestWindowsContainersBlockTheCreation(t *testing.T) {
	b := windowsBench(t, engine.Docker)
	useClusterHost(t, cluster.HostFacts{Engine: "docker", CPUs: 8, MemTotal: 16 * gibibyte}, nil)
	reader := useContainerOS(t, cluster.ContainerOSWindows, nil)

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != cluster.ReasonWindowsContainers {
		t.Fatalf("Problem = %v, Reason = %q, want the Windows containers sentence", p.Problem, p.Reason())
	}
	if a := cluster.CreateAvailability(&p, ""); a.Enabled() || a.Reason != cluster.ReasonWindowsContainers {
		t.Errorf("CreateAvailability = %+v, want N greyed with that sentence", a)
	}
	if reader.calls() != 1 {
		t.Errorf("the operating system was read %d times, want once", reader.calls())
	}
}

func TestLinuxContainersOnWindowsBlockNothing(t *testing.T) {
	for _, engineOS := range []cluster.ContainerOS{cluster.ContainerOSLinux, cluster.ContainerOSUnknown} {
		b := windowsBench(t, engine.Docker)
		useClusterHost(t, cluster.HostFacts{Engine: "docker", CPUs: 8, MemTotal: 16 * gibibyte}, nil)
		useContainerOS(t, engineOS, nil)

		b.detectNow(t, false)

		p := b.a.sharedState.Clusters.Prerequisites
		if p.Blocks() || p.Host.ContainerOS != engineOS {
			t.Errorf("ContainerOS %d: Problem = %v, Host.ContainerOS = %d, want nothing blocked and the reading kept", engineOS, p.Problem, p.Host.ContainerOS)
		}
		if got := b.fake.DetectCalls(); got != 1 {
			t.Errorf("Detect was called %d times, want 1", got)
		}
	}
}

// A read that fails leaves the operating system unknown and blocks nothing (D14).
func TestAnOperatingSystemThatCannotBeReadBlocksNothing(t *testing.T) {
	b := windowsBench(t, engine.Docker)
	useClusterHost(t, cluster.HostFacts{Engine: "docker", CPUs: 8}, nil)
	useContainerOS(t, cluster.ContainerOSUnknown, errors.New("boom"))

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	if p.Blocks() {
		t.Errorf("Problem = %v (%q), want nothing blocked", p.Problem, p.Reason())
	}
	if p.Host.CPUs != 8 {
		t.Errorf("Host = %+v, want the other facts kept", p.Host)
	}
}

// The operating system does not depend on the other facts: a failed `info` of CPUs and memory leaves them
// unknown and the mode of Docker Desktop is still read, so Windows containers still block (D14 keeps only
// what could not be read).
func TestWindowsContainersBlockWhenTheHostFactsCannotBeRead(t *testing.T) {
	b := windowsBench(t, engine.Docker)
	useClusterHost(t, cluster.HostFacts{}, errors.New("boom"))
	reader := useContainerOS(t, cluster.ContainerOSWindows, nil)

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != cluster.ReasonWindowsContainers {
		t.Fatalf("Problem = %v, Reason = %q, want the Windows containers sentence", p.Problem, p.Reason())
	}
	if reader.calls() != 1 {
		t.Errorf("the operating system was read %d times, want once", reader.calls())
	}
}

// Only a Windows machine asks: Linux and WSL2 never read the operating system.
func TestTheOperatingSystemIsReadOnWindowsOnly(t *testing.T) {
	for _, platform := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2} {
		b := newClusterBench(t)
		useClusterPlatform(t, platform)
		useClusterHost(t, cluster.HostFacts{Engine: "docker"}, nil)
		reader := useContainerOS(t, cluster.ContainerOSWindows, nil)

		b.detectNow(t, false)

		if reader.calls() != 0 {
			t.Errorf("%s: the operating system was read %d times, want none", platform, reader.calls())
		}
		if p := b.a.sharedState.Clusters.Prerequisites; p.Blocks() {
			t.Errorf("%s: Problem = %v, want nothing blocked", platform, p.Problem)
		}
	}
}

// Podman is refused on Windows before any call: no Detect, no `info`.
func TestPodmanOnWindowsIsRefusedBeforeAnythingIsAsked(t *testing.T) {
	b := windowsBench(t, engine.Podman)
	host := useClusterHost(t, cluster.HostFacts{}, nil)
	reader := useContainerOS(t, cluster.ContainerOSLinux, nil)

	b.detectNow(t, false)

	p := b.a.sharedState.Clusters.Prerequisites
	want := "Podman is not supported for clusters on Windows — use Docker"
	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != want {
		t.Fatalf("Problem = %v, Reason = %q, want %q", p.Problem, p.Reason(), want)
	}
	if got := b.fake.DetectCalls(); got != 0 || host.calls() != 0 || reader.calls() != 0 {
		t.Errorf("Detect %d, host reads %d, OS reads %d, want none of them", got, host.calls(), reader.calls())
	}
}

// The adapter through the real reader and a fake engine: the one `info --format {{.OSType}}`.
func TestTheRealReadAsksDockerItsOSType(t *testing.T) {
	pinEngine(t, engine.Docker)
	useProductionClusterHost(t)
	useProductionContainerOS(t)
	b := windowsBench(t, engine.Docker)
	fake := fakecli.Install(t, fakecli.Scenario{
		{Tool: engine.Docker, Args: []string{"info", "--format", "{{.NCPU}}\t{{.MemTotal}}"}, Reply: fakecli.Reply{Stdout: "4\t8589934592\n"}},
		{Tool: engine.Docker, Args: []string{"info", "--format", "{{.OSType}}"}, Reply: fakecli.Reply{Stdout: "windows\n"}}, // invented
	}, engine.Docker)

	b.detectNow(t, false)

	if got := len(fake.Invocations()); got != 2 {
		t.Fatalf("the engine was started %d times, want two infos: %+v", got, fake.Invocations())
	}
	p := b.a.sharedState.Clusters.Prerequisites
	if p.Reason() != cluster.ReasonWindowsContainers {
		t.Errorf("Reason = %q, want the Windows containers sentence", p.Reason())
	}
}

func useProductionContainerOS(t testing.TB) {
	t.Helper()
	previous := clusterContainerOS
	t.Cleanup(func() { clusterContainerOS = previous })
	clusterContainerOS = productionClusterContainerOS
}
