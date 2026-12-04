package kind

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-61b1 (DEVDESK-878): what the tool needs to run its nodes as a regular user is the backend's
// declaration (data), so internal/cluster judges a machine without naming the tool. The requirement is the
// one the tool itself applies before it refuses (read in its source, to be replayed on the tested versions by
// the lab measurement M1: not measured here): cgroup v2, and the memory, pids and cpu controllers.

func TestTheRootlessRequirementsAreDeclared(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		caps := open(t, shape).Capabilities()

		if caps.RootlessCgroup != 2 {
			t.Errorf("RootlessCgroup = %d, want 2: the tool needs cgroup v2 as a regular user", caps.RootlessCgroup)
		}
		got := slices.Sorted(slices.Values(caps.RootlessControllers))
		if want := []string{"cpu", "memory", "pids"}; !slices.Equal(got, want) {
			t.Errorf("RootlessControllers = %v, want the controllers %v", caps.RootlessControllers, want)
		}
	})
}

// The declaration is a copy: a caller that changes what it was given changes nothing for the next one.
func TestTheRootlessRequirementsAreHandedOutAsACopy(t *testing.T) {
	b := openDocker(t)
	first := b.Capabilities()
	first.RootlessControllers[0] = "tampered"
	first.RootlessControllers = append(first.RootlessControllers[:1], "extra")

	again := b.Capabilities()

	if slices.Contains(again.RootlessControllers, "tampered") || slices.Contains(again.RootlessControllers, "extra") || len(again.RootlessControllers) != 3 {
		t.Errorf("RootlessControllers = %v after a caller changed its copy", again.RootlessControllers)
	}
}

// The declaration does not depend on the engine or on the call: the engine is a fact of the machine, read apart.
func TestTheRootlessRequirementsDoNotDependOnTheEngine(t *testing.T) {
	var all []cluster.Capabilities
	forEachEngine(t, func(t *testing.T, shape engine.Shape) { all = append(all, open(t, shape).Capabilities()) })
	for i := 1; i < len(all); i++ {
		if all[i].RootlessCgroup != all[0].RootlessCgroup || !slices.Equal(all[i].RootlessControllers, all[0].RootlessControllers) {
			t.Errorf("capabilities #%d = (%d, %v) differ from #0 = (%d, %v)", i, all[i].RootlessCgroup, all[i].RootlessControllers, all[0].RootlessCgroup, all[0].RootlessControllers)
		}
	}
}

// The declaration and the rule together, for the backend that ships: the three states of the story, the
// measured good state, and the criterion-6 negatives, judged by the real capabilities.
func TestTheDeclaredRequirementsGreyTheStatesOfTheStory(t *testing.T) {
	caps := openDocker(t).Capabilities()
	judge := func(host cluster.HostFacts) cluster.Availability {
		p := cluster.Assess(cluster.Facts{
			Platform: cluster.PlatformLinux, Caps: caps, Detected: true,
			Tool: cluster.Tool{Path: "/usr/local/bin/x", Version: "0.33.0"}, Host: host,
		})
		return cluster.CreateAvailability(&p, "")
	}
	podman := func(rootless cluster.Known, cgroup int, controllers ...string) cluster.HostFacts {
		return cluster.HostFacts{Engine: engine.Podman, Rootless: rootless, Cgroup: cgroup, Controllers: controllers}
	}
	tests := []struct {
		name string
		host cluster.HostFacts
		want string
	}{
		{"measured: rootless Podman, cpu delegated", podman(cluster.KnownYes, 2, "cpuset", "cpu", "io", "memory", "pids"), ""},
		{"measured: rootful Podman", podman(cluster.KnownNo, 2, "cpuset", "cpu", "io", "memory", "hugetlb", "pids", "rdma", "misc"), ""},
		{"derived: rootless Podman without cpu", podman(cluster.KnownYes, 2, "cpuset", "io", "memory", "pids"),
			"Cannot create a cluster as a regular user: CPU is not delegated (see ?)"},
		{"derived: rootless Podman on cgroup v1", podman(cluster.KnownYes, 1),
			"Cannot create a cluster as a regular user: cgroup v2 is needed (see ?)"},
		{"Docker is never greyed by it", cluster.HostFacts{Engine: engine.Docker, Rootless: cluster.KnownYes, Cgroup: 1}, ""},
		{"unknown facts grey nothing", podman(cluster.KnownUnknown, 0), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := judge(tt.host).Reason; got != tt.want {
				t.Errorf("N says %q, want %q", got, tt.want)
			}
		})
	}
}
