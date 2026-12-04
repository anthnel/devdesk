package cluster_test

import (
	"context"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// Windows commissioning (OC-87h, DEVDESK-987). Two things stand in the way of a creation on a machine
// whose platform is Windows once the backend declares it:
//
//   - Podman, which is not supported there in this version (a decision, not a measurement): refused by
//     the engine's name alone, before the tool is asked anything;
//   - Docker Desktop in Windows containers mode, which cannot run the Linux node containers: refused by
//     the operating system the engine reports (HostFacts.ContainerOS).
//
// Neither is judged for a reading that did not come: an unknown engine or an unknown operating system
// blocks nothing (D14). The texts the engine printed for `windows` are INVENTED where a test spells them
// (the one measured value is `linux`); no sentence names the cluster tool (G10).

const (
	sentencePodmanOnWindows  = "Podman is not supported for clusters on Windows — use Docker"
	sentenceWindowsContainer = "Docker is in Windows containers mode — switch Docker Desktop to Linux containers"
)

// windowsCaps is a backend that runs on Windows with Docker only there.
func windowsCaps() cluster.Capabilities {
	caps := testedCaps()
	caps.Platforms = append(caps.Platforms, cluster.PlatformWindows)
	caps.PlatformEngines = map[cluster.Platform][]string{cluster.PlatformWindows: {"docker"}}
	return caps
}

func TestEngineAllowedOn(t *testing.T) {
	caps := windowsCaps()
	tests := []struct {
		platform cluster.Platform
		engine   string
		want     bool
	}{
		{cluster.PlatformWindows, "docker", true},
		{cluster.PlatformWindows, "podman", false},
		{cluster.PlatformWindows, "", true}, // not known: not refused
		{cluster.PlatformLinux, "podman", true},
		{cluster.PlatformWSL2, "podman", true},
	}
	for _, tt := range tests {
		if got := caps.EngineAllowedOn(tt.platform, tt.engine); got != tt.want {
			t.Errorf("EngineAllowedOn(%s, %q) = %v, want %v", tt.platform, tt.engine, got, tt.want)
		}
	}
	if !testedCaps().EngineAllowedOn(cluster.PlatformWindows, "podman") {
		t.Error("a backend that declares no engine for a platform allows every engine there")
	}
}

func TestAssessRefusesPodmanOnWindows(t *testing.T) {
	f := facts(func(f *cluster.Facts) {
		f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, windowsCaps(), "podman"
		f.Detected = false
	})

	p := cluster.Assess(f)

	if p.Problem != cluster.ProblemEngineNotSupported || !p.Blocks() || p.Reason() != sentencePodmanOnWindows {
		t.Errorf("Problem = %v, Reason = %q, want ProblemEngineNotSupported and %q", p.Problem, p.Reason(), sentencePodmanOnWindows)
	}
	if got, want := p.Notice(), (cluster.Notice{Text: sentencePodmanOnWindows, Level: cluster.NoticeError}); got != want {
		t.Errorf("Notice = %+v, want %+v", got, want)
	}
	if got := cluster.CreateAvailability(&p, "").Reason; got != sentencePodmanOnWindows {
		t.Errorf("CreateAvailability = %q, want %q", got, sentencePodmanOnWindows)
	}
	if got := cluster.DeleteAvailability(&p, "").Reason; got != sentencePodmanOnWindows {
		t.Errorf("DeleteAvailability = %q, want %q", got, sentencePodmanOnWindows)
	}
}

func TestAssessLetsDockerAndAnUnknownEngineThroughOnWindows(t *testing.T) {
	for _, engine := range []string{"docker", ""} {
		f := facts(func(f *cluster.Facts) {
			f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, windowsCaps(), engine
		})

		p := cluster.Assess(f)

		if p.Blocks() {
			t.Errorf("engine %q: Problem = %v (%q), want nothing blocked", engine, p.Problem, p.Reason())
		}
	}
}

// The same Podman on Linux and WSL2 is untouched, even with a backend that declares Windows.
func TestAssessAllowsPodmanWhereTheBackendDoesNotLimitIt(t *testing.T) {
	for _, platform := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2} {
		f := facts(func(f *cluster.Facts) {
			f.Platform, f.Caps, f.Engine = platform, windowsCaps(), "podman"
		})
		if p := cluster.Assess(f); p.Blocks() {
			t.Errorf("%s with podman: Problem = %v, want nothing blocked", platform, p.Problem)
		}
	}
}

// A platform the backend does not run on says the platform sentence, not the engine's.
func TestAssessSaysThePlatformBeforeTheEngine(t *testing.T) {
	f := facts(func(f *cluster.Facts) {
		f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, testedCaps(), "podman"
	})

	if p := cluster.Assess(f); p.Problem != cluster.ProblemPlatform {
		t.Errorf("Problem = %v, want ProblemPlatform: the backend does not declare Windows", p.Problem)
	}
}

func TestAssessRefusesWindowsContainers(t *testing.T) {
	f := facts(func(f *cluster.Facts) {
		f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, windowsCaps(), "docker"
		f.Host = cluster.HostFacts{Engine: "docker", CPUs: 8, ContainerOS: cluster.ContainerOSWindows}
	})

	p := cluster.Assess(f)

	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != sentenceWindowsContainer {
		t.Errorf("Problem = %v, Reason = %q, want ProblemEngineNotSupported and %q", p.Problem, p.Reason(), sentenceWindowsContainer)
	}
	if got := cluster.CreateAvailability(&p, "").Reason; got != sentenceWindowsContainer {
		t.Errorf("CreateAvailability = %q, want %q", got, sentenceWindowsContainer)
	}
}

func TestOnlyWindowsContainersBlockOnTheOperatingSystem(t *testing.T) {
	for _, os := range []cluster.ContainerOS{cluster.ContainerOSUnknown, cluster.ContainerOSLinux, cluster.ContainerOSOther} {
		f := facts(func(f *cluster.Facts) {
			f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, windowsCaps(), "docker"
			f.Host = cluster.HostFacts{Engine: "docker", ContainerOS: os}
		})
		if p := cluster.Assess(f); p.Blocks() {
			t.Errorf("ContainerOS %d: Problem = %v (%q), want nothing blocked", os, p.Problem, p.Reason())
		}
	}
}

// What stands in the way of a Podman on Windows is known before anything is asked: no Detect, no read.
func TestCheckPrerequisitesStopsAPodmanOnWindowsBeforeAskingAnything(t *testing.T) {
	f := readyFake()
	f.Caps = windowsCaps()
	read, reads := counting(cluster.HostFacts{}, nil)

	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformWindows, "podman", f, nil, read)

	if err != nil {
		t.Fatal(err)
	}
	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != sentencePodmanOnWindows {
		t.Errorf("Problem = %v, Reason = %q, want the Podman sentence", p.Problem, p.Reason())
	}
	if f.DetectCalls() != 0 || *reads != 0 {
		t.Errorf("Detect called %d times and the host read %d times, want none", f.DetectCalls(), *reads)
	}
}

// Windows containers are found by the one read of the machine, after Detect, and they block.
func TestCheckPrerequisitesBlocksOnWindowsContainersAfterTheRead(t *testing.T) {
	f := readyFake()
	f.Caps = windowsCaps()
	read, reads := counting(cluster.HostFacts{Engine: "docker", ContainerOS: cluster.ContainerOSWindows}, nil)

	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformWindows, "docker", f, nil, read)

	if err != nil {
		t.Fatal(err)
	}
	if p.Problem != cluster.ProblemEngineNotSupported || p.Reason() != sentenceWindowsContainer {
		t.Errorf("Problem = %v, Reason = %q, want the Windows containers sentence", p.Problem, p.Reason())
	}
	if f.DetectCalls() != 1 || *reads != 1 {
		t.Errorf("Detect called %d times and the host read %d times, want 1 and 1", f.DetectCalls(), *reads)
	}
}

func TestNoSentenceOfTheWindowsRulesNamesTheTool(t *testing.T) {
	for _, s := range []string{sentencePodmanOnWindows, sentenceWindowsContainer, cluster.ReasonPlatform} {
		if strings.Contains(strings.ToLower(s), "kind") {
			t.Errorf("%q names the cluster tool", s)
		}
	}
}

// The text is built, so what the test spells is what a user reads.
func TestTheEngineSentenceIsFixedPerEngineAndPlatform(t *testing.T) {
	caps := windowsCaps()
	f := facts(func(f *cluster.Facts) { f.Platform, f.Caps, f.Engine = cluster.PlatformWindows, caps, "podman" })
	if got := cluster.Assess(f).Reason(); got != sentencePodmanOnWindows {
		t.Errorf("Reason = %q, want %q", got, sentencePodmanOnWindows)
	}
	if got := cluster.EngineNotOnPlatformMessage("podman", cluster.PlatformWindows, []string{"docker"}); got != sentencePodmanOnWindows {
		t.Errorf("EngineNotOnPlatformMessage = %q, want %q", got, sentencePodmanOnWindows)
	}
}
