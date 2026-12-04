package cluster

import (
	"slices"
	"strings"
)

// The block of a creation on a rootless Podman (OC-61b1, DEVDESK-878). An engine that runs without root can
// only give the cluster tool the cgroup controllers that the user's systemd manager delegates, and on a
// cgroup v1 host it gives none: the tool then fails after the user waited. The machine says so before.
//
// It is a field of Prerequisites and NOT a Problem (D198): a Problem that blocks empties the table and greys
// `D` (OC-62a), and a user must still see and delete a cluster that exists. Only `N` reads it, through
// CreateAvailability. DevDesk reads the effect (which controllers the engine may use), never the cause (what
// systemd was told), and never runs the correction: it shows it (guard G13).

// Footer sentences of a greyed `N` (US English, fixed, 78 cells at most for an 80 column footer, the fact
// first; `?` is the help key, where the correction is). None names the tool, a controller of the engine's
// list, a path or a user.
const (
	reasonRootlessPrefix = "Cannot create a cluster as a regular user: "
	// ReasonCPUNotDelegated is said when the CPU controller alone is missing.
	ReasonCPUNotDelegated = reasonRootlessPrefix + "CPU is not delegated (see ?)"
	// ReasonCgroupV1 is said on a cgroup v1 host; the tool needs v2.
	ReasonCgroupV1 = reasonRootlessPrefix + "cgroup v2 is needed (see ?)"
	// ReasonLimitsNotDelegated is said for any other controller, or several: the help line names them.
	ReasonLimitsNotDelegated = reasonRootlessPrefix + "limits not delegated (see ?)"
)

// Fixes shown in the help and on the Clusters page. DevDesk never runs them.
const (
	fixDelegation = "Fix (needs administrator rights): add a drop-in for user@.service with Delegate=yes, log in again, then press ctrl+r."
	fixCgroupV1   = "Fix: boot with cgroup v2 (systemd.unified_cgroup_hierarchy=1), then press ctrl+r."
)

const causeLead = "the engine runs without root and "

// createBlock is what stands in the way of a creation on this machine, and nothing else: the zero value
// stands in the way of nothing.
type createBlock struct {
	cgroupV1 bool
	missing  []string // controllers the backend needs and the engine may not use, in the backend's order
}

// assessRootless is the rule, pure. It applies to a Podman known to run without root, and to nothing else:
// Docker, a rootful Podman, an engine that is not named, any fact that could not be read and a backend that
// declares no requirement leave `N` as it is (not knowing is not knowing it is a no, D14, Rule 130).
func assessRootless(caps Capabilities, host HostFacts) createBlock {
	if host.Engine != enginePodman || host.Rootless != KnownYes {
		return createBlock{}
	}
	if host.Cgroup == 1 && caps.RootlessCgroup == 2 {
		return createBlock{cgroupV1: true}
	}
	// A list that is nil was not read: only a list that was, even an empty one, can say a controller is absent.
	if host.Cgroup != 2 || host.Controllers == nil {
		return createBlock{}
	}
	var missing []string
	for _, name := range caps.RootlessControllers {
		if !slices.Contains(host.Controllers, name) {
			missing = append(missing, name)
		}
	}
	return createBlock{missing: missing}
}

// enginePodman is the name `engine.Podman` carries in HostFacts.Engine. internal/cluster reads the name from
// the facts it is given and does not import the engine package for one word.
const enginePodman = "podman"

// limitNames are the words of a controller in a sentence: the engine's own words never reach a surface.
var limitNames = map[string]string{"cpu": "CPU", "memory": "memory", "pids": "process count"}

func limitName(controller string) string {
	if name, ok := limitNames[controller]; ok {
		return name
	}
	return controller
}

// CreateReason is the footer sentence of a greyed `N` when the machine cannot create as a regular user, ""
// when nothing stands in the way. The CPU alone gets its own sentence; any other limit, or several, is
// ReasonLimitsNotDelegated and the help line (CreateCause) names them.
func (p Prerequisites) CreateReason() string {
	b := p.create
	switch {
	case b.cgroupV1:
		return ReasonCgroupV1
	case len(b.missing) == 1 && b.missing[0] == "cpu":
		return ReasonCPUNotDelegated
	case len(b.missing) > 0:
		return ReasonLimitsNotDelegated
	}
	return ""
}

// CreateCause is the fact, without the key, for the first line of the help ("N is greyed here: " is the
// view's): "" when nothing stands in the way.
func (p Prerequisites) CreateCause() string {
	b := p.create
	switch {
	case b.cgroupV1:
		return causeLead + "this machine uses cgroup v1"
	case len(b.missing) == 1:
		return causeLead + limitName(b.missing[0]) + " is not delegated to your user"
	case len(b.missing) > 1:
		names := make([]string, len(b.missing))
		for i, name := range b.missing {
			names[i] = limitName(name)
		}
		return causeLead + strings.Join(names, ", ") + " are not delegated to your user"
	}
	return ""
}

// CreateFixes are the correction lines of the help, one cause one fix, nil when nothing stands in the way.
// They are text: DevDesk never runs them.
func (p Prerequisites) CreateFixes() []string {
	b := p.create
	switch {
	case b.cgroupV1:
		return []string{fixCgroupV1}
	case len(b.missing) > 0:
		return []string{fixDelegation}
	}
	return nil
}

// CreateLog is the block as a fixed word for the journal (none, not delegated, cgroup v1): never a
// controller, a path or a word of the engine.
func (p Prerequisites) CreateLog() string {
	switch b := p.create; {
	case b.cgroupV1:
		return "cgroup v1"
	case len(b.missing) > 0:
		return "not delegated"
	}
	return "none"
}
