package engine

import (
	"strings"
	"testing"
)

// OC-61b1 (DEVDESK-878): what the cluster controls read of the host grows by the three fields a rootless
// Podman is judged on. The placeholders are the ones MEASURED on Podman 6.2.1 and 5.8.11, rootless and
// rootful (docs/measurements/2026-12-04-cluster-rootless.md, section 1), where the Go template prints the
// controllers as `[cpuset cpu io memory pids]`:
//
//	{{.Host.Security.Rootless}}  true | false
//	{{.Host.CgroupsVersion}}     v2   (note the s: the JSON field is cgroupVersion, the template field is not)
//	{{.Host.CgroupControllers}}  [cpuset cpu io memory pids]
//
// The five-field line (CPUs, memory, then these three) was run as one on both versions and both modes (the
// section "The five-field line, run as one" of the same note). Recording it as a contract scenario with versioned
// fixtures has not been done: it waits for the lab owner.
//
// Docker keeps its template: the rule is limited to Podman, so no rootless field is read from Docker and nothing
// can grey `N` there.

const podmanClusterHostTemplate = "{{.Host.CPUs}}\t{{.Host.MemTotal}}\t{{.Host.Security.Rootless}}\t{{.Host.CgroupsVersion}}\t{{.Host.CgroupControllers}}"

func TestPodmanClusterHostTemplateReadsTheMeasuredRootlessFields(t *testing.T) {
	got := ShapeFor(Podman).Templates.ClusterHost
	if got != podmanClusterHostTemplate {
		t.Errorf("podman ClusterHost = %q, want %q", got, podmanClusterHostTemplate)
	}
	// CPUs and memory stay first and unchanged: the readers that only know two fields read the same two.
	if prefix := ShapeFor(Podman).Templates.Info + "\t"; !strings.HasPrefix(got, prefix) {
		t.Errorf("podman ClusterHost = %q does not start with the Info template %q", got, prefix)
	}
	if strings.Contains(got, "json") {
		t.Error("the template uses json: the measured form is the Go template list `[a b c]`, which the reader parses")
	}
}

func TestDockerClusterHostTemplateReadsNoRootlessField(t *testing.T) {
	got := ShapeFor(Docker).Templates.ClusterHost
	if want := "{{.NCPU}}\t{{.MemTotal}}"; got != want {
		t.Errorf("docker ClusterHost = %q, want %q", got, want)
	}
	for _, word := range []string{"Rootless", "Cgroup", "SecurityOptions"} {
		if strings.Contains(got, word) {
			t.Errorf("docker ClusterHost = %q reads %s: the rootless rule is Podman's only (OC-61b1, H4)", got, word)
		}
	}
}

// The dashboard's template does not move because the cluster controls read more.
func TestTheInfoTemplatesAreNotTheClusterOnes(t *testing.T) {
	if got := ShapeFor(Podman).Templates.Info; got != "{{.Host.CPUs}}\t{{.Host.MemTotal}}" {
		t.Errorf("podman Info = %q: the dashboard's template changed", got)
	}
	if got := ShapeFor(Docker).Templates.Info; got != "{{.NCPU}}\t{{.MemTotal}}" {
		t.Errorf("docker Info = %q: the dashboard's template changed", got)
	}
	if ShapeFor(Podman).Templates.Info == ShapeFor(Podman).Templates.ClusterHost {
		t.Error("podman: ClusterHost equals Info, so the rootless fields are not read")
	}
}
