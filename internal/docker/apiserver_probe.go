package docker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// ErrInvalidNodeKubeconfig is returned by ProbeAPIReady for a kubeconfig path that is not absolute, holds a
// character outside [A-Za-z0-9._/-], starts with a dash or is too long. It never holds the value.
var ErrInvalidNodeKubeconfig = errors.New("invalid node kubeconfig path")

const (
	// probeTimeout bounds one probe: a node that stops answering must not hold the wait for the API server
	// for good. A shorter deadline of the caller wins.
	probeTimeout = 10 * time.Second
	// maxNodeKubeconfigPath is far longer than any path inside a node.
	maxNodeKubeconfigPath = 255
)

// nodeKubeconfigRE is an absolute path of plain characters. A leading "/" means it cannot read as an option.
var nodeKubeconfigRE = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)

// ProbeAPIReady runs `exec <id> kubectl --kubeconfig <kubeconfig> get --raw /readyz` in a container of a local
// cluster: ready is true only for exit 0 with stdout "ok" (after a trim). It runs INSIDE the node, with the
// client and the credentials the node already holds, so nothing leaves it and no port of the host is involved:
// a connection to the published port proves nothing (the engine's proxy accepts it before the API server
// listens), and a handshake from the host needs a CA DevDesk never reads (OC-70).
//
// Any other exit of a command that ran is "not yet" (false, nil): the API server is still starting, and the
// client says so in as many ways as the server has reasons. A malformed ID or kubeconfig builds nothing; an
// engine that cannot be asked returns its *UnavailableError; an ended context returns its error.
//
// The argv is constant: no -t, no -i, no -u, no environment, and --kubeconfig and its value are two words.
func ProbeAPIReady(ctx context.Context, id, kubeconfig string) (ready bool, err error) {
	if err := requireContainerID("exec", id); err != nil {
		return false, err
	}
	if len(kubeconfig) > maxNodeKubeconfigPath || !nodeKubeconfigRE.MatchString(kubeconfig) {
		return false, fmt.Errorf("%s: %w", cmdLabel("exec"), ErrInvalidNodeKubeconfig)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := engineAvailable(); err != nil {
		return false, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := runner.Run(dockerCmd{
		Args: []string{"exec", id, "kubectl", "--kubeconfig", kubeconfig, "get", "--raw", "/readyz"},
		Ctx:  probeCtx,
	})
	if err != nil {
		if ended := ctx.Err(); ended != nil {
			return false, ended
		}
		var exit *exec.ExitError
		isExit := errors.As(err, &exit)
		// 126 and 127 are the exit codes of the command ("cannot run", "not found"), never the engine's: whatever
		// the node printed, they are "not yet". The engine's own failures (a daemon that cannot be asked) are
		// told by their words alone, anchored at the start of a line, which kubectl does not print.
		byTheCommand := isExit && (exit.ExitCode() == 126 || exit.ExitCode() == 127)
		if !byTheCommand && ClassifyUnavailable(err) != UnavailabilityUnknown {
			return false, readFailure(cmdLabel("exec"), err)
		}
		// A command that ran and failed, or that the probe's own deadline cut: not yet.
		if isExit || probeCtx.Err() != nil {
			return false, nil
		}
		return false, wrapErr(cmdLabel("exec"), err)
	}
	return strings.TrimSpace(string(out)) == "ok", nil
}
