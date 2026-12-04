//go:build !windows

package kind

import (
	"context"
	"os/exec"
)

// OC-87f (DEVDESK-985): outside Windows the cancellation of exec.CommandContext is enough: it signals the
// tool, and the file runner_windows.go holds what Windows needs on top (a job object that ends the
// descendants). Everything here is the no-op the shared Run calls.

// killedExitCode is the exit code a process the context killed reports: -1 for a process ended by a signal.
const killedExitCode = -1

// jobObject is the Windows job object; there is none here.
type jobObject struct{}

// commandScope is the context the command is built with: the one of the caller, and nothing to cancel
// by hand (the returned function is a no-op).
func commandScope(ctx context.Context) (context.Context, context.CancelFunc) {
	return ctx, func() {}
}

// startInJob starts the command. There is no job object: the result is nil.
func startInJob(cmd *exec.Cmd) (*jobObject, error) { return nil, cmd.Start() }

// closeJob does nothing: there is no job object.
func closeJob(*jobObject, bool) {}

// endedByItself reports a tool that exited on its own: a process the context killed was signalled, so it did
// not exit.
func endedByItself(exit *exec.ExitError, _ *jobObject) bool { return exit.Exited() }
