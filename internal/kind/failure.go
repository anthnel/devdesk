package kind

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// run starts the tool for one operation and turns what goes wrong into a neutral error: the
// end of the context first (a kill by the context is no failure of the tool), then a tool that
// could not be started, then a non-zero exit. The words of the tool go to the log only.
func (b *Backend) run(ctx context.Context, inv invocation, name cluster.Name) (outcome, error) {
	out, err := runner.Run(ctx, b.environ(), inv)
	if ended := endedError(ctx, inv.Op, name); ended != nil {
		return outcome{}, ended
	}
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return outcome{}, cluster.NewError(cluster.ClassToolNotFound, inv.Op, name, err.Error(), err)
	case err != nil:
		return outcome{}, cluster.NewError(cluster.ClassUnknown, inv.Op, name, err.Error(), err)
	case out.ExitCode != 0:
		return outcome{}, cluster.NewError(cluster.ClassUnknown, inv.Op, name, decisiveLine(out), nil)
	}
	return out, nil
}

// decisiveLine is the line of stderr that explains a failure: the first line that starts with
// "ERROR:", else the last non-empty line, the preamble Podman adds to every call left out. It
// goes through the redaction of the proxy of the user (credentials) before NewError redacts it
// again (URLs, control characters, length). With no stderr at all, the exit code.
func decisiveLine(out outcome) string {
	redact := netproxy.ContainerForward().Redactor()
	var last string
	for line := range strings.Lines(string(out.Stderr)) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || isPreamble(line):
		case strings.HasPrefix(line, "ERROR:"):
			return redact(line)
		default:
			last = line
		}
	}
	if last == "" {
		return "exit status " + strconv.Itoa(out.ExitCode)
	}
	return redact(last)
}

// isPreamble reports a line the tool writes first under Podman, on every call (OC-58, section
// 1): `using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling experimental podman
// provider`. Any "using <x> due to <provider variable>" is one.
func isPreamble(line string) bool {
	return line == "enabling experimental podman provider" ||
		(strings.HasPrefix(line, "using ") && strings.HasSuffix(line, " due to "+providerVariable))
}
