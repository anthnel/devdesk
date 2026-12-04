package docker

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The host facts the cluster controls read (OC-61b1, OC-61b3, DEVDESK-878): ONE `info --format`
// whose template is engine.Templates.ClusterHost, two fields on Docker (the CPU count and the
// memory), five on Podman (those two, then whether it runs rootless, the cgroup version and the
// controllers it may use). The fixtures hold what each engine answered on its lab VM; the CPU count
// and the memory are the VM's and a verification tolerates them (sameUpToHostFigures), every other
// word is compared exactly.
//
// Podman runs in the lab as a regular user (--mode rootless, the default) or as root (--mode
// rootful): the two answer a different `Security.Rootless` and a different list of controllers,
// which is what the rootless rule of N is judged on, so both are worth recording. Docker has the
// rootful VM only.
// OC-61b1, scenario system/info-cluster-host.
func TestContractInfoReadsTheHostFactsOfTheClusterControls(t *testing.T) {
	c := requireEngine(t)

	host := c.infoClusterHost("system", "info-cluster-host", "info reads the host facts the cluster controls need")

	for _, problem := range hostFactsProblems(c.s.Engine, host) {
		t.Error(problem)
	}
	t.Logf("%s %s %s: %d CPU(s), %d bytes of memory, rootless %d, cgroup v%d, controllers %q",
		c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode, host.CPUs, host.MemTotal, host.Rootless, host.Cgroup, host.Controllers)
	if c.s.Engine.Tool == enginefixture.Podman && c.s.Engine.Mode == enginefixture.Rootless && !slices.Contains(host.Controllers, "cpu") {
		// The VMs delegate cpu to the user (tools/engine-vms): a rootless engine without it is the
		// case N is greyed on, and that is a fact about the VM, not a failure of the read.
		t.Logf("the controllers the rootless engine may use do not hold cpu: the VM does not delegate it")
	}
}

// The operating system of Docker's containers (OC-87h, DEVDESK-987): the mode of Docker Desktop on Windows,
// read with ONE `info --format {{.OSType}}` that only Docker is asked. The lab VMs run Linux containers, so
// what is recorded is `linux`: the Windows containers answer is not producible there and stays unrecorded.
// Podman is never asked, so the contract ends for it.
// OC-87h, scenario system/info-os-type.
func TestContractInfoReadsTheOSTypeOfDocker(t *testing.T) {
	c := requireEngine(t)
	if c.s.Engine.Tool != enginefixture.Docker {
		t.Skip("only Docker's operating system is read: Podman is not asked")
	}

	got := c.infoEngineOS("system", "info-os-type", "info reads the operating system of the containers")

	t.Logf("%s %s %s: containers run %v", c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode, got)
}
