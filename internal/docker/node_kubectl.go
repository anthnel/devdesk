package docker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The commands DevDesk runs inside a node of a local cluster, with the client and the credentials
// the node already holds. nodeKubectl builds the one argv; the functions below it, and getFromNode,
// are its only callers (guard N1), and each builds its words from constants and validated values.

// ErrInvalidNodeCommand is returned for a manifest, a condition, a namespace, an object or a timeout
// that would not be a plain word of the command. It never holds the value.
var ErrInvalidNodeCommand = errors.New("invalid command for a node")

const (
	// nodeWaitMargin is how long the exec outlives the client's own timeout, so the client answers first.
	nodeWaitMargin = 15 * time.Second
	// The bounds of the client's timeout, written in whole seconds.
	minNodeWait    = time.Second
	maxNodeWait    = 10 * time.Minute
	maxNodeObjects = 16
	// maxWaitingReasons bounds what PodWaitingReasonsInNode brings back.
	maxWaitingReasons = 16
)

var (
	nodeNamespaceRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	nodeNameRE      = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	nodeObjectRE    = regexp.MustCompile(`^[a-z]+/[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	// waitingReasonRE is a plain token: what a node answers is text of the node.
	waitingReasonRE = regexp.MustCompile(`^[A-Za-z]{1,64}$`)
)

// NodeWait is one `wait` run inside a node.
type NodeWait struct {
	Condition string // Established, Accepted or Programmed
	Namespace string // empty for objects of the whole cluster
	Objects   []string
	Timeout   time.Duration
}

func (w NodeWait) valid() bool {
	switch w.Condition {
	case "Established", "Accepted", "Programmed":
	default:
		return false
	}
	if w.Namespace != "" && !nodeNamespaceRE.MatchString(w.Namespace) {
		return false
	}
	if len(w.Objects) == 0 || len(w.Objects) > maxNodeObjects || !validNodeTimeout(w.Timeout) {
		return false
	}
	return !slices.ContainsFunc(w.Objects, func(o string) bool { return !nodeObjectRE.MatchString(o) })
}

func validNodeTimeout(d time.Duration) bool { return d >= minNodeWait && d <= maxNodeWait }

func timeoutFlag(d time.Duration) string {
	return "--timeout=" + strconv.Itoa(int(d/time.Second)) + "s"
}

func invalidNodeCommand() error { return fmt.Errorf("%s: %w", cmdLabel("exec"), ErrInvalidNodeCommand) }

// ApplyInNode applies manifest, given on the standard input, inside the node. See nodeFailure for
// the two errors.
func ApplyInNode(ctx context.Context, id, kubeconfig string, manifest []byte, deadline time.Duration) (failed, err error) {
	if len(manifest) == 0 {
		return nil, invalidNodeCommand()
	}
	_, failed, err = nodeKubectl(ctx, id, kubeconfig, manifest, deadline, "apply", "--server-side", "-f", "-")
	return nodeFailure(failed), err
}

// WaitInNode waits for a condition inside the node.
func WaitInNode(ctx context.Context, id, kubeconfig string, w NodeWait) (failed, err error) {
	if !w.valid() {
		return nil, invalidNodeCommand()
	}
	var words []string
	if w.Namespace != "" {
		words = append(words, "-n", w.Namespace)
	}
	words = append(words, "wait", "--for=condition="+w.Condition, timeoutFlag(w.Timeout))
	words = append(words, w.Objects...)
	_, failed, err = nodeKubectl(ctx, id, kubeconfig, nil, w.Timeout+nodeWaitMargin, words...)
	return nodeFailure(failed), err
}

// RolloutInNode waits for a deployment to be rolled out inside the node.
func RolloutInNode(ctx context.Context, id, kubeconfig, namespace, deployment string, timeout time.Duration) (failed, err error) {
	if !nodeNamespaceRE.MatchString(namespace) || !nodeNameRE.MatchString(deployment) || !validNodeTimeout(timeout) {
		return nil, invalidNodeCommand()
	}
	_, failed, err = nodeKubectl(ctx, id, kubeconfig, nil, timeout+nodeWaitMargin,
		"-n", namespace, "rollout", "status", "deployment/"+deployment, timeoutFlag(timeout))
	return nodeFailure(failed), err
}

// PodWaitingReasonsInNode reads why the containers of a namespace wait: at most maxWaitingReasons
// plain tokens, anything else dropped. A command that ran and failed is an error.
func PodWaitingReasonsInNode(ctx context.Context, id, kubeconfig, namespace string) ([]string, error) {
	if !nodeNamespaceRE.MatchString(namespace) {
		return nil, invalidNodeCommand()
	}
	out, failed, err := nodeKubectl(ctx, id, kubeconfig, nil, probeTimeout,
		"-n", namespace, "get", "pods", "-o", "jsonpath={.items[*].status.containerStatuses[*].state.waiting.reason}")
	if err != nil {
		return nil, err
	}
	if failed != nil {
		return nil, nodeFailure(failed)
	}
	var reasons []string
	for _, word := range strings.Fields(string(out)) {
		if len(reasons) < maxWaitingReasons && waitingReasonRE.MatchString(word) {
			reasons = append(reasons, word)
		}
	}
	return reasons, nil
}

// nodeFailure adds what the command wrote on its standard error to the failed of nodeKubectl
// (nil stays nil), without its warning lines. The standard output is never part of it.
func nodeFailure(failed error) error {
	if failed == nil {
		return nil
	}
	said := failed.Error()
	var exit *exec.ExitError
	if errors.As(failed, &exit) && len(exit.Stderr) > 0 {
		said = withoutWarnings(strings.TrimSpace(string(exit.Stderr)))
	}
	return &engineError{Label: cmdLabel("exec"), Output: said, Err: failed}
}

// withoutWarnings drops the client's "Warning:" lines, which would stand before the error where only
// the first line is kept; a text of warnings alone is returned as it is.
func withoutWarnings(said string) string {
	lines := slices.DeleteFunc(strings.Split(said, "\n"), func(line string) bool {
		return strings.HasPrefix(strings.TrimSpace(line), "Warning:")
	})
	if len(lines) == 0 {
		return said
	}
	return strings.Join(lines, "\n")
}

// nodeKubectl runs `exec [-i] <id> kubectl --kubeconfig <kubeconfig> <words...>` in a container of a
// local cluster, -i only with a standard input. No -t, no -u, no environment. The words are the
// caller's, already validated.
//
// failed is the error of a command that ran and failed, or that the deadline cut; err is everything
// that means the command could not be asked. A shorter deadline of the caller wins over deadline.
func nodeKubectl(ctx context.Context, id, kubeconfig string, stdin []byte, deadline time.Duration, words ...string) (out []byte, failed, err error) {
	if err := requireContainerID("exec", id); err != nil {
		return nil, nil, err
	}
	if len(kubeconfig) > maxNodeKubeconfigPath || !nodeKubeconfigRE.MatchString(kubeconfig) {
		return nil, nil, fmt.Errorf("%s: %w", cmdLabel("exec"), ErrInvalidNodeKubeconfig)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := engineAvailable(); err != nil {
		return nil, nil, err
	}

	// One literal holds the whole command, so guard N1 sees it; -i goes when there is no input.
	args := []string{"exec", "-i", id, "kubectl", "--kubeconfig", kubeconfig}
	if len(stdin) == 0 {
		args = slices.Delete(args, 1, 2)
	}
	execCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	out, err = runner.Run(dockerCmd{Args: append(args, words...), Stdin: string(stdin), Ctx: execCtx})
	if err != nil {
		if ended := ctx.Err(); ended != nil {
			return nil, nil, ended
		}
		var exit *exec.ExitError
		isExit := errors.As(err, &exit)
		// 126 and 127 are the exit codes of the command ("cannot run", "not found"), never the engine's:
		// whatever the node printed, the command failed. The engine's own failures (a daemon that cannot
		// be asked) are told by their words alone, anchored at the start of a line, which kubectl does
		// not print.
		byTheCommand := isExit && (exit.ExitCode() == 126 || exit.ExitCode() == 127)
		if !byTheCommand && ClassifyUnavailable(err) != UnavailabilityUnknown {
			return nil, nil, readFailure(cmdLabel("exec"), err)
		}
		// A command that ran and failed, or that the deadline cut.
		if isExit || execCtx.Err() != nil {
			return nil, err, nil
		}
		return nil, nil, wrapErr(cmdLabel("exec"), err)
	}
	return out, nil, nil
}
