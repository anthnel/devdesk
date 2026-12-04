package docker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
)

// The support of the two contracts the cluster controls need (DEVDESK-973, DEVDESK-878): the
// `ps` with the ninth field, the node label (containers/ps-node-label), and the one `info` the
// controls read of the host (system/info-cluster-host). Like every contract, the scenarios are
// in *_contract_test.go files and these functions are what they call; the tests of the functions
// are in contract_cluster_internal_test.go and reach no engine.

const (
	// contractNodeLabelKey is the key a contract gives to the container it wants read as a node
	// of a cluster. The cluster tool's own key is the backend's business (the node recognizer
	// hands it to the view): the contract proves that the template DevDesk builds from ANY valid
	// key reads the value back on a real engine, so it uses a neutral key of the same shape as a
	// real one (dots, a dash) that is not the run's label key. It passes engine.ValidLabelKey.
	contractNodeLabelKey = "ddc.x-node.cluster"
	// contractNodeLabelValue is what the label holds: a name, as a node's label holds its cluster's.
	contractNodeLabelValue = "ddc-cluster"
	// contractNodeLabel is the label as `--label` takes it. It is the one label contractArgvRule
	// accepts besides the label of the run: it names nothing of the host, it is not the key the
	// cleanup filters on (so it can neither add a container to a run nor take one from it), and
	// the container that carries it is removed by the run's label like any other.
	contractNodeLabel = contractNodeLabelKey + "=" + contractNodeLabelValue
)

// nodeContainer starts a container of this run that carries the node label, and returns its id.
func (c *contract) nodeContainer(role string) string {
	c.t.Helper()
	return c.containerWith(role, []string{"--label", contractNodeLabel})
}

// psWithNodeLabel makes the `ps` of the Containers view with the node label asked for as its ninth
// field (ListContainersWith) and records or verifies it as one exchange of campaign/scenario. A fixture
// of a list holds this run and the sentinel and nothing else (exchangeListing); the CreatedAt and
// the status of each row move with the clock, so a recording fixes them and a verification
// tolerates them, as ps-health does. An engine that refuses the ninth field makes ListContainersWith
// ask a second `ps` without it: that is two exchanges, so the contract ends there, saying so.
func (c *contract) psWithNodeLabel(campaign, scenario, text string) ContainerList {
	c.t.Helper()
	c.publicImageID() // ps may print the id of the image instead of its reference
	c.normalize(enginecontract.Durations, enginecontract.Timestamps)

	var (
		list ContainerList
		err  error
	)
	c.exchangeListing("container", enginecontract.Tolerating(enginecontract.Durations, enginecontract.Timestamps),
		campaign, scenario, text, func() {
			list, err = ListContainersWith(context.Background(), ListOptions{All: true, NodeLabel: contractNodeLabelKey})
		})
	if err != nil {
		c.t.Fatalf("ListContainersWith(All, %s) = %v", contractNodeLabelKey, err)
	}
	return list
}

// nodeLabelProblems says what is wrong with the list the engine gave back: the labels must have been
// read (no fallback), the container that carries the label must hold its value in NodeLabel, and
// every other row, the plain container of the run and the sentinel included, must hold none (a label
// that is absent reads as "", never as a word of the engine). Project is the eighth field: nothing
// here carries a Compose label, so it must be empty on every row, which also proves the ninth field
// did not slide into it.
func nodeLabelProblems(list ContainerList, node, plain string) []string {
	var problems []string
	if !list.LabelsRead {
		problems = append(problems, "LabelsRead = false: the engine refused the field and the list was read without the labels")
	}
	nodeRow, found := findContainer(list.Containers, node)
	switch {
	case !found:
		problems = append(problems, fmt.Sprintf("%d row(s), none is the node container %s", len(list.Containers), node))
	case nodeRow.NodeLabel != contractNodeLabelValue:
		problems = append(problems, fmt.Sprintf("the node container %s reads NodeLabel %q, want %q", node, nodeRow.NodeLabel, contractNodeLabelValue))
	}
	if _, found := findContainer(list.Containers, plain); !found {
		problems = append(problems, fmt.Sprintf("%d row(s), none is the plain container %s", len(list.Containers), plain))
	}
	for _, row := range list.Containers {
		isNode := found && row.ID == nodeRow.ID
		if !isNode && row.NodeLabel != "" {
			problems = append(problems, fmt.Sprintf("the container %s carries no node label and reads NodeLabel %q", row.ID, row.NodeLabel))
		}
		if row.Project != "" {
			problems = append(problems, fmt.Sprintf("the container %s carries no Compose label and reads Project %q", row.ID, row.Project))
		}
	}
	return problems
}

// infoClusterHost makes the one `info --format` the cluster controls read of the host
// (ReadClusterHost) and records or verifies it as the exchange of campaign/scenario. The CPU count
// and the memory are the VM's: a verification tolerates them (sameUpToHostFigures) and keeps every
// other word of the answer, the engine's own facts, exact.
func (c *contract) infoClusterHost(campaign, scenario, text string) ClusterHost {
	c.t.Helper()
	var (
		host ClusterHost
		err  error
	)
	c.exchangeWith(sameUpToHostFigures(), campaign, scenario, text, func() {
		host, err = ReadClusterHost(context.Background())
	})
	if err != nil {
		c.t.Fatalf("ReadClusterHost = %v on %s %s %s", err, c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode)
	}
	return host
}

// hostFactsProblems says what is wrong with what ReadClusterHost read on this engine. The figures
// must be read. Docker's template has two fields, so the three facts of the rootless rule stay
// unknown on it; Podman's has five, and each must be read in full: the rootless state agrees with the
// mode the run is in (the probe reads the same field), the cgroup version is 1 or 2, and the
// controllers are a list that was read. Which controllers a rootless engine may use is the VM's
// delegation, so it is logged by the contract, never required.
func hostFactsProblems(e enginecontract.Engine, host ClusterHost) []string {
	var problems []string
	if host.CPUs <= 0 {
		problems = append(problems, fmt.Sprintf("CPUs = %d, want the count the engine reports", host.CPUs))
	}
	if host.MemTotal <= 0 {
		problems = append(problems, fmt.Sprintf("MemTotal = %d, want the memory the engine reports", host.MemTotal))
	}
	if e.Tool == enginefixture.Docker {
		if host.Rootless != RootlessUnknown || host.Cgroup != 0 || host.Controllers != nil {
			problems = append(problems, fmt.Sprintf("docker reads two fields, but Rootless = %d, Cgroup = %d, Controllers = %q: "+
				"the rootless facts are Podman's only", host.Rootless, host.Cgroup, host.Controllers))
		}
		return problems
	}
	want := RootlessNo
	if e.Mode == enginefixture.Rootless {
		want = RootlessYes
	}
	if host.Rootless != want {
		problems = append(problems, fmt.Sprintf("Rootless = %d, want %d: the run is %s", host.Rootless, want, e.Mode))
	}
	if host.Cgroup != 1 && host.Cgroup != 2 {
		problems = append(problems, fmt.Sprintf("Cgroup = %d, want 1 or 2: the field was not read in full", host.Cgroup))
	}
	if host.Controllers == nil {
		problems = append(problems, "Controllers = nil, want the list of controllers the engine may use, which was not read in full")
	}
	return problems
}

// sameUpToHostFigures is the Comparer of system/info-cluster-host: the first two fields of the
// answer, the CPU count and the memory, belong to the machine the run is on (a VM that was resized
// still answers), so each only has to be a positive integer, on both sides; every other byte, the
// engine's facts about its mode and its cgroups, and stderr are compared exactly. It cites no text.
func sameUpToHostFigures() enginecontract.Comparer {
	return func(recorded, got enginefixture.Exchange) error {
		var errs []error
		if !slices.Equal(recorded.Stderr, got.Stderr) {
			errs = append(errs, fmt.Errorf("stderr is %d bytes, recorded %d", len(got.Stderr), len(recorded.Stderr)))
		}
		want, wantErr := withoutHostFigures(recorded.Stdout)
		have, haveErr := withoutHostFigures(got.Stdout)
		switch {
		case wantErr != nil:
			errs = append(errs, fmt.Errorf("the recorded stdout: %w", wantErr))
		case haveErr != nil:
			errs = append(errs, fmt.Errorf("stdout: %w", haveErr))
		case want != have:
			errs = append(errs, errors.New("stdout differs from the recorded one beyond the CPU count and the memory"))
		}
		return errors.Join(errs...)
	}
}

// withoutHostFigures is stdout with its first two tab-separated fields, which must be positive
// integers, replaced by one placeholder. The line end is kept: a missing one still differs.
func withoutHostFigures(stdout []byte) (string, error) {
	text := string(stdout)
	line := strings.TrimRight(text, "\r\n")
	tail := text[len(line):]
	fields := strings.SplitN(line, "\t", 3)
	if len(fields) < 2 {
		return "", fmt.Errorf("%d field(s), want at least the CPU count and the memory", len(fields))
	}
	for i, name := range []string{"CPU count", "memory"} {
		if n, err := strconv.ParseInt(fields[i], 10, 64); err != nil || n <= 0 {
			return "", fmt.Errorf("the %s is not a positive integer", name)
		}
		fields[i] = "<n>"
	}
	return strings.Join(fields, "\t") + tail, nil
}

// infoEngineOS makes the one `info --format {{.OSType}}` that tells Docker's containers mode
// (ReadEngineOS) and records or verifies it as the exchange of campaign/scenario. The lab VMs run Linux
// containers, so the answer must be Linux: a recording of another one would be taken for a measure of the
// Windows containers mode, which no VM can produce. Docker only: ReadEngineOS asks Podman nothing.
func (c *contract) infoEngineOS(campaign, scenario, text string) EngineOS {
	c.t.Helper()
	var (
		got EngineOS
		err error
	)
	c.exchange(campaign, scenario, text, func() { got, err = ReadEngineOS(context.Background()) })
	if err != nil {
		c.t.Fatalf("ReadEngineOS = %v on %s %s %s", err, c.s.Engine.Tool, c.s.Engine.Version, c.s.Engine.Mode)
	}
	if got != EngineOSLinux {
		c.t.Fatalf("ReadEngineOS = %v, want Linux: the lab VMs run Linux containers", got)
	}
	return got
}
