package docker

import (
	"context"
	"strconv"
	"strings"
)

// ClusterHost is what the engine says of the machine it runs on, for the cluster controls.
// A figure it could not read is 0: the controls never refuse for a number they did not read.
type ClusterHost struct {
	CPUs     int
	MemTotal int64
}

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
	out, err := runner.Run(dockerCmd{Args: []string{"info", "--format", templates().ClusterHost}, Ctx: ctx})
	if err != nil {
		return ClusterHost{}, readFailure(cmdLabel("info"), err)
	}
	// Only the line end goes: a leading tab is an empty first field, not padding.
	fields := strings.SplitN(strings.TrimRight(string(out), "\r\n"), "\t", 2)
	var host ClusterHost
	if n, err := strconv.Atoi(strings.TrimSpace(fields[0])); err == nil && n > 0 {
		host.CPUs = n
	}
	if len(fields) > 1 {
		if n, err := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64); err == nil && n > 0 {
			host.MemTotal = n
		}
	}
	return host, nil
}
