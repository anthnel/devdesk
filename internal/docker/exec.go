package docker

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/engineguard"
)

// dockerCmd describes one CLI invocation.
type dockerCmd struct {
	// Args are passed to the binary verbatim, e.g. {"ps", "--format", "..."}.
	Args []string
	// Stdin is written to the process when non-empty. Used to keep secrets out
	// of the process list (`<engine> login --password-stdin`).
	Stdin string
	// Combined merges stderr into the returned bytes. Both engines write failure
	// detail to stderr, so mutating calls set this to produce a usable message;
	// calls that parse stdout leave it false.
	Combined bool
	// Helper runs `<engine>-credential-<Helper>` instead of the engine itself.
	Helper string
	// Ctx kills the process when it is cancelled. Nil for the invocations
	// nobody can stop — which is all of them but the pull, the one long call
	// this package makes that `K` is offered on (jobs.KindPull.Cancellable), and
	// the per-image reads of ImagesInUse, which a deadline bounds (OC-22).
	// A nil Ctx builds exactly the command it built before.
	Ctx context.Context
	// Env is the whole environment of the child when non-nil (os/exec's
	// Cmd.Env); nil leaves it the environment of DevDesk. A launch sets it to
	// carry the values of `-e NAME` without putting them in argv (OC-14).
	Env []string
}

// dockerRunner is the seam every CLI invocation in this package passes through.
//
// The package talks to the engine's CLI rather than to an SDK, which keeps the
// dependency light but makes the whole package untestable without a daemon.
// Routing through this interface lets tests exercise the argument building and
// output parsing — the parts that actually carry defects — against canned
// output.
//
// It is also what made podman cheap (§3.67): the binary name was written in
// exactly one implementation of this interface, so the engine became a value
// without any call site moving.
type dockerRunner interface {
	// LookPath reports whether the engine's binary is reachable on PATH.
	LookPath() error
	// Run executes one invocation and returns its captured output.
	Run(cmd dockerCmd) ([]byte, error)
	// Build returns a ready-to-run command without executing it, for callers
	// that hand the process to a terminal (tea.ExecProcess).
	Build(args ...string) *exec.Cmd
}

// cliRunner is the production dockerRunner: it shells out to the real binary.
//
// It holds no engine of its own and reads engine.Current() on every call. A
// field would be a second place the resolved engine lives, and the two would
// be free to disagree after a context switch — which is exactly the kind of
// drift the one-runner seam exists to prevent.
type cliRunner struct{}

func (cliRunner) LookPath() error {
	engineguard.Check("LookPath", engine.Current().Binary)
	_, err := exec.LookPath(engine.Current().Binary)
	return err
}

func (cliRunner) Build(args ...string) *exec.Cmd {
	engineguard.Check("Build", engine.Current().Binary)
	return exec.Command(engine.Current().Binary, args...) //nolint:gosec // the binary is a declared engine name or a path the user configured
}

// credentialHelperPrefix names a credential helper binary, under both engines.
//
// Podman does not have a prefix of its own: measured on 2026-09-25, podman
// 5.7.0 with `credHelpers: {"host": "fake"}` ran docker-credential-fake for
// both `get` and `store` while a podman-credential-fake sat next to it on
// PATH, never called. A podman-specific prefix (§3.67) sent every helper
// lookup to a binary no podman setup has.
const credentialHelperPrefix = "docker-credential-"

func (cliRunner) Run(dc dockerCmd) ([]byte, error) {
	shape := engine.Current()
	name := shape.Binary
	if dc.Helper != "" {
		name = credentialHelperPrefix + dc.Helper
	}
	engineguard.Check("Run", name)
	cmd := exec.Command(name, dc.Args...) //nolint:gosec // helper name comes from the engine's own auth file
	if dc.Ctx != nil {
		cmd = exec.CommandContext(dc.Ctx, name, dc.Args...) //nolint:gosec // same argument as above
	}
	if dc.Env != nil {
		cmd.Env = dc.Env
	}
	if dc.Stdin != "" {
		cmd.Stdin = strings.NewReader(dc.Stdin)
	}
	if dc.Combined {
		return cmd.CombinedOutput()
	}
	return cmd.Output()
}

// runner is swapped by tests via stubRunner. Production code never reassigns
// it — switching engines changes what cliRunner reads, not which runner is
// installed — so the package stays safe to call concurrently; tests that swap
// it must not run in parallel.
var runner dockerRunner = cliRunner{}

// engineAvailable reports the absence of the container engine, naming the one
// that was actually looked for rather than "docker" — someone who pinned podman
// is not helped by being told docker is missing. The error is an
// *UnavailableError of reason EngineNotFound (OC-24), whose text keeps the
// "<engine> not found: <why>" the logs always had.
func engineAvailable() error {
	if err := runner.LookPath(); err != nil {
		name := engine.Current().Name
		return &UnavailableError{
			Reason: EngineNotFound, Engine: name, Label: name,
			ByPath: configuredByPath(), cause: redactCause(err.Error()), err: err,
		}
	}
	return nil
}

// configuredByPath reports that app.container_engine named a file rather than
// docker or podman. It reads the binary here, in the runner file, where guard G2
// allows it.
func configuredByPath() bool {
	return strings.ContainsAny(engine.Current().Binary, `/\`)
}

// cmdLabel builds the prefix a failed invocation is reported under — "docker
// stop", "podman network create". It is what the footer shows (Rule 128), so it
// names the engine in use rather than the one this package was first written
// against.
//
// Not called `label`: every reporting helper below already takes a `label`
// parameter, and a function of that name would be shadowed inside each of them.
func cmdLabel(subcommand string) string {
	return engine.Current().Name + " " + subcommand
}

// templates is the set of --format strings for the engine in use.
func templates() engine.Templates { return engine.Current().Templates }

// dockerOutput runs `<engine> args...` and returns stdout only.
func dockerOutput(args ...string) ([]byte, error) {
	return runner.Run(dockerCmd{Args: args})
}

// dockerCombined runs `<engine> args...` and returns stdout and stderr merged.
func dockerCombined(args ...string) ([]byte, error) {
	return runner.Run(dockerCmd{Args: args, Combined: true})
}

// wrapErr reports a failed invocation whose stderr was not captured, keeping the
// underlying error for errors.Is/As.
func wrapErr(label string, err error) error {
	return fmt.Errorf("%s failed: %w", label, err)
}

// errWithOutput reports a failed invocation using the captured output, which
// carries the engine's own diagnostic.
func errWithOutput(label string, output []byte) error {
	return fmt.Errorf("%s failed: %s", label, strings.TrimSpace(string(output)))
}

// mutate runs a subcommand whose output only matters on failure, and wraps that
// output in an error prefixed with label (e.g. "docker stop failed"). Callers
// build the label with cmdLabel, so it names the engine actually in use.
//
// It leaves Ctx at its zero value: nothing stops these, which is D7's answer
// for every mutating call but the pull.
func mutate(label string, args ...string) error {
	output, err := runner.Run(dockerCmd{Args: args, Combined: true})
	return mutationError(label, output, err)
}

// mutateContext is mutate for the one call that can be stopped.
func mutateContext(ctx context.Context, label string, args ...string) error {
	output, err := runner.Run(dockerCmd{Args: args, Combined: true, Ctx: ctx})
	return mutationError(label, output, err)
}

// mutationError turns a captured invocation into the error both mutators
// report, using the engine's own diagnostic.
func mutationError(label string, output []byte, err error) error {
	if err != nil {
		return &engineError{Label: label, Output: strings.TrimSpace(string(output)), Err: err}
	}
	return nil
}

// engineError is a failed mutation: the label DevDesk gives the call ("docker rm")
// and, apart from it, what the engine printed. Its text is the one the footer and the
// logs always had, `<label> failed: <output>`; keeping the two parts apart lets
// ClassifyRemoval read the engine's words and not DevDesk's own label (OC-22).
type engineError struct {
	Label  string
	Output string
	Err    error
}

func (e *engineError) Error() string { return e.Label + " failed: " + e.Output }

func (e *engineError) Unwrap() error { return e.Err }

// LogText is the label and the redacted first line of what the engine printed: a log line
// never carries the whole output, which can run to many lines and name a registry URL with
// a credential (OC-48 review).
func (e *engineError) LogText() string {
	return e.Label + " failed: " + redactCause(firstLine(e.Output))
}

// prune runs a prune subcommand and returns its trimmed report.
func prune(label string, args ...string) (string, error) {
	output, err := dockerCombined(args...)
	if err != nil {
		return "", fmt.Errorf("%s failed: %s", label, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

// splitLines splits trimmed command output into non-empty lines.
func splitLines(output []byte) []string {
	trimmed := strings.TrimSpace(string(output))
	if trimmed == "" {
		return nil
	}
	var lines []string
	for line := range strings.SplitSeq(trimmed, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
