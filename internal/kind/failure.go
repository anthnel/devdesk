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

// start starts the tool for one operation and turns what goes wrong around it into a neutral
// error: the end of the context first (a kill by the context is no failure of the tool), then a
// tool that could not be started. The one exception is a creation whose tool exited by itself with
// a failure: that failure is read as it is, whatever the context says after (see below). The exit
// code is left to the caller: a creation reads it against its own table (classifyCreate), the
// other operations through run. The words of the tool go to the log only. When the context ended,
// only Started is kept of the outcome: it is how Create tells a cancellation that cut the tool from
// one that came before it.
func (b *Backend) start(ctx context.Context, inv invocation, name cluster.Name) (outcome, error) {
	out, err := runner.Run(ctx, b.environ(), inv)
	// A creation whose tool exited by itself with a failure is read before the end of the context: that
	// failure is its own, and calling it a cancellation would make the caller delete what somebody else
	// made. The other operations keep the end of the context first: a list or a deletion that failed as
	// the context ended is a cancellation or a timeout, which is what their callers read.
	exitedByItself := inv.Op == cluster.OpCreate && err == nil && out.Started && out.ExitCode != 0
	if ended := endedError(ctx, inv.Op, name); ended != nil && !exitedByItself {
		return outcome{Started: out.Started}, ended
	}
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return outcome{}, cluster.NewError(cluster.ClassToolNotFound, inv.Op, name, err.Error(), err)
	case err != nil:
		return outcome{}, cluster.NewError(cluster.ClassUnknown, inv.Op, name, err.Error(), err)
	}
	return out, nil
}

// run is start for an operation that has one class of failure: a non-zero exit is ClassUnknown
// with the decisive line of stderr as its cause.
func (b *Backend) run(ctx context.Context, inv invocation, name cluster.Name) (outcome, error) {
	out, err := b.start(ctx, inv, name)
	if err != nil {
		return outcome{}, err
	}
	if out.ExitCode != 0 {
		return outcome{}, cluster.NewError(cluster.ClassUnknown, inv.Op, name, decisiveLine(out), nil)
	}
	return out, nil
}

// stderrLines are the lines of stderr that carry something: trimmed, the empty ones and the
// preamble left out.
func stderrLines(stderr []byte) []string {
	var lines []string
	for line := range strings.Lines(string(stderr)) {
		if line = strings.TrimSpace(line); line != "" && !isPreamble(line) {
			lines = append(lines, line)
		}
	}
	return lines
}

// decisiveOf is the line of lines that explains a failure: the first that starts with "ERROR:",
// else the last. With no line at all, the exit code. It is not redacted.
func decisiveOf(lines []string, exitCode int) string {
	for _, line := range lines {
		if strings.HasPrefix(line, "ERROR:") {
			return line
		}
	}
	if len(lines) == 0 {
		return "exit status " + strconv.Itoa(exitCode)
	}
	return lines[len(lines)-1]
}

// decisiveLine is the line of stderr that explains a failure (decisiveOf), the preamble Podman
// adds to every call left out. It goes through the redaction of the proxy of the user
// (credentials) before NewError redacts it again (URLs, control characters, length).
func decisiveLine(out outcome) string {
	return netproxy.ContainerForward().Redactor()(decisiveOf(stderrLines(out.Stderr), out.ExitCode))
}

// isPreamble reports a line the tool writes about its provider before the call proper (OC-58,
// section 1 and probe section 8): `using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling
// experimental podman provider`, and `ignoring unknown value "x" for KIND_EXPERIMENTAL_PROVIDER`.
// Any "using <x> due to <provider variable>" is one.
func isPreamble(line string) bool {
	return line == "enabling experimental podman provider" ||
		(strings.HasPrefix(line, "using ") && strings.HasSuffix(line, " due to "+providerVariable)) ||
		(strings.HasPrefix(line, "ignoring unknown value ") && strings.HasSuffix(line, " for "+providerVariable))
}
