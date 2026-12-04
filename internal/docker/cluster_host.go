package docker

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
)

// RootlessState says whether the engine runs without root. Not knowing is not a no: the zero value is
// RootlessUnknown, and nothing is refused for it.
type RootlessState int

const (
	RootlessUnknown RootlessState = iota
	RootlessYes
	RootlessNo
)

// ClusterHost is what the engine says of the machine it runs on, for the cluster controls.
// A figure it could not read is 0: the controls never refuse for a number they did not read.
//
// The last three fields are Podman's only (the rootless rule is Podman's, Docker reads none of them)
// and each one that does not read in full is unknown on its own, the others stay as read.
type ClusterHost struct {
	CPUs     int
	MemTotal int64
	// Rootless is Podman's `Host.Security.Rootless`, exactly `true` or `false`.
	Rootless RootlessState
	// Cgroup is the cgroup version the engine sees: 1 for `v1`, 2 for `v2`, 0 when unknown.
	Cgroup int
	// Controllers are the cgroup controllers the engine may use. nil is unknown; a non-nil empty list is a
	// list that was read and holds nothing. Only names that pass controllerName are kept.
	Controllers []string
}

// maxControllers bounds the list a reader keeps: the kernel has fewer than a dozen controllers.
const maxControllers = 32

// controllerName is the shape of a cgroup controller name (cpu, memory, pids, cpuset, io, hugetlb, ...).
var controllerName = regexp.MustCompile(`^[a-z_]{1,32}$`)

// podmanFields is the number of tab-separated fields of Podman's ClusterHost template.
const podmanFields = 5

// ReadClusterHost asks the engine ONE `info --format`, under ctx, so the bound of the caller bounds
// the engine too. Unlike FetchCapacity (the dashboard's denominator, which refuses a number it cannot
// read) an unreadable number is unknown here: (0, nil). An engine that cannot be asked is a typed
// *UnavailableError (OC-24).
func ReadClusterHost(ctx context.Context) (ClusterHost, error) {
	if err := engineAvailable(); err != nil {
		return ClusterHost{}, err
	}
	if err := ctx.Err(); err != nil {
		return ClusterHost{}, wrapErr(cmdLabel("info"), err)
	}
	// The engine is read once: the template that is asked and the parser that reads the answer are the same
	// engine's, whatever a saved engine change does in between.
	shape := engine.Current()
	out, err := runner.Run(dockerCmd{Args: []string{"info", "--format", shape.Templates.ClusterHost}, Ctx: ctx})
	if err != nil {
		return ClusterHost{}, readFailure(cmdLabel("info"), err)
	}
	// Only the line end goes: a leading tab is an empty first field, not padding.
	fields := strings.SplitN(strings.TrimRight(string(out), "\r\n"), "\t", podmanFields+1)
	var host ClusterHost
	if n, err := strconv.Atoi(strings.TrimSpace(fields[0])); err == nil && n > 0 {
		host.CPUs = n
	}
	if len(fields) > 1 {
		if n, err := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64); err == nil && n > 0 {
			host.MemTotal = n
		}
	}
	if shape.Name == engine.Podman {
		readRootlessFields(&host, fields)
	}
	return host, nil
}

// readRootlessFields reads the three fields after CPUs and memory, each on its own: a field that is missing
// or does not read in full stays unknown and keeps nothing of the engine's text.
func readRootlessFields(host *ClusterHost, fields []string) {
	if len(fields) > 2 {
		switch strings.TrimSpace(fields[2]) {
		case "true":
			host.Rootless = RootlessYes
		case "false":
			host.Rootless = RootlessNo
		}
	}
	if len(fields) > 3 {
		switch strings.TrimSpace(fields[3]) {
		case "v1":
			host.Cgroup = 1
		case "v2":
			host.Cgroup = 2
		}
	}
	if len(fields) > 4 {
		host.Controllers = parseControllers(fields[4])
	}
}

// parseControllers reads the list as Podman's template prints it, `[a b c]`. The whole list is dropped (nil)
// when one name is out of shape or there are too many: a text that is not fully recognized is not partly
// believed, and a name the reader keeps cannot carry a path, a user or an escape sequence.
func parseControllers(field string) []string {
	field = strings.TrimSpace(field)
	if len(field) < 2 || field[0] != '[' || field[len(field)-1] != ']' {
		return nil
	}
	names := strings.Fields(field[1 : len(field)-1])
	if len(names) > maxControllers {
		return nil
	}
	list := make([]string, 0, len(names))
	for _, name := range names {
		if !controllerName.MatchString(name) {
			return nil
		}
		list = append(list, name)
	}
	return list
}
