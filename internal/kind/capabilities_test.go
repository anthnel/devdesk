package kind

import (
	"bufio"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1 (DEVDESK-970), step 1.5: Capabilities (plan D37, D50, D52). The backend declares what it
// does, nothing more: 59b1 detects and lists; 59b2 adds delete and 59b3b create (OC-61a greys `N`
// and `D` by Supports). It is a pure function: no I/O.

const versionsEnv = "../../tools/engine-vms/versions.env"

// versionsOf reads the two tested versions of the tool from tools/engine-vms/versions.env
// (KIND_N_VERSION, KIND_N1_VERSION), a local parse: "NAME=value   # comment".
func versionsOf(t *testing.T) (n, n1 string) {
	t.Helper()
	f, err := os.Open(versionsEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(name) {
		case "KIND_N_VERSION":
			n = value
		case "KIND_N1_VERSION":
			n1 = value
		}
	}
	if n == "" || n1 == "" {
		t.Fatalf("%s holds KIND_N_VERSION=%q and KIND_N1_VERSION=%q", versionsEnv, n, n1)
	}
	return n, n1
}

func openDocker(t testing.TB) cluster.Backend {
	t.Helper()
	b, err := Open(cluster.Env{Engine: engine.Docker, Configured: ""})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCapabilities(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		caps := open(t, shape).Capabilities()

		wantPlatforms := []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2, cluster.PlatformWindows}
		if got := slices.Sorted(slices.Values(caps.Platforms)); !slices.Equal(got, slices.Sorted(slices.Values(wantPlatforms))) {
			t.Errorf("Platforms = %q, want %q (Linux and WSL2 since OC-61a, Windows since OC-87h)", caps.Platforms, wantPlatforms)
		}
		for _, p := range []cluster.Platform{cluster.PlatformWSL1, cluster.PlatformDarwin, cluster.PlatformOther} {
			if caps.RunsOn(p) {
				t.Errorf("the backend claims to run on %s, which no measure covers", p)
			}
		}

		wantOps := []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart}
		if got := slices.Sorted(slices.Values(caps.Operations)); !slices.Equal(got, slices.Sorted(slices.Values(wantOps))) {
			t.Errorf("Operations = %q, want %q: reads, creates, deletes, and (OC-70) stops and starts", caps.Operations, wantOps)
		}
		if caps.PowerMaxNodes != 4 {
			t.Errorf("PowerMaxNodes = %d, want 4: the restart is measured on one control plane and three workers", caps.PowerMaxNodes)
		}
		if caps.PowerMaxControlPlanes != 1 {
			t.Errorf("PowerMaxControlPlanes = %d, want 1", caps.PowerMaxControlPlanes)
		}
		if want := []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker}; !slices.Equal(caps.PowerRoles, want) {
			t.Errorf("PowerRoles = %v, want %v", caps.PowerRoles, want)
		}
		for _, op := range []cluster.Operation{cluster.OpDelete, cluster.OpCreate, cluster.OpStop, cluster.OpStart} {
			if !caps.Supports(op) {
				t.Errorf("the backend does not declare %s, which it offers: a view would grey its key", op)
			}
		}

		n, n1 := versionsOf(t)
		if got, want := slices.Sorted(slices.Values(caps.TestedVersions)), slices.Sorted(slices.Values([]string{n, n1})); !slices.Equal(got, want) {
			t.Errorf("TestedVersions = %q, want %q (KIND_N_VERSION and KIND_N1_VERSION of %s)", got, want, versionsEnv)
		}

		if caps.DefaultImage != "docker.io/kindest/node" {
			t.Errorf("DefaultImage = %q, want docker.io/kindest/node (plan D37)", caps.DefaultImage)
		}
		if caps.DefaultImagePinned {
			t.Error("DefaultImagePinned is true: that the tool pins its default image by digest is not measured (D37), false produces one Warn too many and never one too few")
		}
	})
}

// OC-87h: Podman is not supported on Windows in this version, whatever the engine the backend was opened for,
// and only there. The declaration is a copy: a caller that edits it changes nothing of the backend.
func TestWindowsRunsWithDockerOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		caps := open(t, shape).Capabilities()

		if !caps.EngineAllowedOn(cluster.PlatformWindows, engine.Docker) {
			t.Error("Docker is refused on Windows, where it is the one engine")
		}
		if caps.EngineAllowedOn(cluster.PlatformWindows, engine.Podman) {
			t.Error("Podman is allowed on Windows, which this version does not support")
		}
		for _, p := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2} {
			if !caps.EngineAllowedOn(p, engine.Podman) || !caps.EngineAllowedOn(p, engine.Docker) {
				t.Errorf("an engine is refused on %s, where both are allowed", p)
			}
		}
		for p, allowed := range caps.PlatformEngines {
			if !caps.RunsOn(p) {
				t.Errorf("PlatformEngines limits %s, where the backend does not run", p)
			}
			if len(allowed) == 0 {
				t.Errorf("PlatformEngines allows no engine on %s: the backend could not run there", p)
			}
		}
		caps.PlatformEngines[cluster.PlatformWindows][0] = "changed"
		if !open(t, shape).Capabilities().EngineAllowedOn(cluster.PlatformWindows, engine.Docker) {
			t.Error("a caller edited the declaration of the backend through the map Capabilities handed out")
		}
	})
}

// The same backend, the same declaration, whatever the engine and however often it is asked.
func TestCapabilitiesDoNotDependOnTheEngine(t *testing.T) {
	var all []cluster.Capabilities
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		all = append(all, b.Capabilities(), b.Capabilities())
	})
	for i := 1; i < len(all); i++ {
		if !slices.Equal(all[i].Operations, all[0].Operations) || !slices.Equal(all[i].Platforms, all[0].Platforms) ||
			!slices.Equal(all[i].TestedVersions, all[0].TestedVersions) || all[i].DefaultImage != all[0].DefaultImage {
			t.Errorf("Capabilities #%d = %+v differs from #0 = %+v", i, all[i], all[0])
		}
	}
}

// OC-70: the backend is a Stopper, and says so in its capabilities: CheckBackend wants Stopper <=> OpStop and
// OpStart, and a view greys `K` from the declaration (cluster.PowerAvailability).
func TestTheBackendIsAStopper(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		if _, ok := b.(cluster.Stopper); !ok {
			t.Error("the backend is not a cluster.Stopper")
		}
		caps := b.Capabilities()
		if !caps.Supports(cluster.OpStop) || !caps.Supports(cluster.OpStart) {
			t.Errorf("Operations = %q, want OpStop and OpStart", caps.Operations)
		}
		p := cluster.Prerequisites{Platform: cluster.PlatformLinux, Caps: caps}
		if a := cluster.DeleteAvailability(&p, ""); !a.Enabled() {
			t.Errorf("DeleteAvailability = %+v: declaring stop and start must not grey D", a)
		}
	})
}

// A copy of the declaration is handed out: a caller that edits it does not change the next one.
func TestTheDeclarationOfTheStopIsACopy(t *testing.T) {
	b := openDocker(t)
	first := b.Capabilities()
	first.Operations[0] = cluster.OpStop
	if len(first.PowerRoles) > 0 {
		first.PowerRoles[0] = cluster.RoleOther
	}
	if got := b.Capabilities().PowerRoles; !slices.Equal(got, []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker}) {
		t.Errorf("PowerRoles = %v after a caller changed its copy", got)
	}
	first.PowerMaxNodes = 99
	if got := b.Capabilities(); got.Operations[0] != cluster.OpDetect || got.PowerMaxNodes != 4 {
		t.Errorf("Capabilities = %+v after a caller edited its copy", got)
	}
}

// Tool.Tested reads the declaration: a tested version is one of the two lines, a version nobody
// tried is not, and an unreadable one never is.
func TestAVersionIsTestedWhenItIsOneOfTheTwoLines(t *testing.T) {
	caps := openDocker(t).Capabilities()
	n, n1 := versionsOf(t)
	for version, want := range map[string]bool{n: true, n1: true, "0.1.0": false, "99.0.0": false, "": false} {
		if got := (cluster.Tool{Path: "/x/kind", Version: version}).Tested(caps); got != want {
			t.Errorf("Tested(%q) = %v, want %v", version, got, want)
		}
	}
}

// OC-59b3b: declaring the creation is what lights `N` for this backend (OC-61a, cluster.CreateAvailability
// greys it while the backend does not support OpCreate): the very Capabilities of the backend, with the
// prerequisites of a machine that blocks nothing, give an available `N`.
func TestDeclaringTheCreationLightsTheKey(t *testing.T) {
	caps := openDocker(t).Capabilities()
	p := cluster.Prerequisites{Platform: cluster.PlatformLinux, Caps: caps}

	if a := cluster.CreateAvailability(&p, ""); !a.Enabled() {
		t.Errorf("CreateAvailability = %+v, want N offered (OC-61a: nothing blocks and the backend supports the creation)", a)
	}
	if a := cluster.CreateAvailability(&p, "the engine is down"); a.Enabled() || a.Reason != "the engine is down" {
		t.Errorf("CreateAvailability with an engine that is down = %+v, want N greyed with its sentence", a)
	}
}
