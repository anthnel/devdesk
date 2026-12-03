//go:build unix

package kind

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-64a1 (DEVDESK-882), step A4 (D3): the runner says whether the process was started, because the
// backend answers an interruption (what the tool began may have left nodes) only for a call that
// reached the machine. What the code is expected to offer (runner.go):
//
//	type outcome struct { ...; Started bool }   // cmd.Process != nil once cmd.Run returned or failed
//
// Run returns the outcome with Started set EVEN when it also returns the error of an ended context:
// the caller reads Started to tell "killed while it ran" from "never launched". Reading
// cmd.Process is not a signal: guard G6 is untouched.

func TestRunSaysWhetherTheProcessStarted(t *testing.T) {
	version := []string{"version"}

	t.Run("a tool that exits 0", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		install(t, shape, []fakecli.Exchange{kindExchange(version, measuredVersion033, "", 0)}, toolBinary)
		out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpDetect, Args: version})
		if err != nil || !out.Started {
			t.Errorf("Run = (Started %v, %v), want a started process and no error", out.Started, err)
		}
	})

	t.Run("a tool that exits with a code", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		install(t, shape, []fakecli.Exchange{kindExchange(version, "", "ERROR: no luck\n", 3)}, toolBinary)
		out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpDetect, Args: version})
		if err != nil || !out.Started || out.ExitCode != 3 {
			t.Errorf("Run = (Started %v, exit %d, %v), want a started process that exited 3", out.Started, out.ExitCode, err)
		}
	})

	t.Run("a context that ended before the call", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		fake := install(t, shape, []fakecli.Exchange{kindExchange(version, measuredVersion033, "", 0)}, toolBinary)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		out, err := runner.Run(ctx, os.Environ(), invocation{Op: cluster.OpDetect, Args: version})
		if !errors.Is(err, context.Canceled) || out.Started {
			t.Errorf("Run = (Started %v, %v), want no process and context.Canceled", out.Started, err)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("the tool ran %d times for a context that had ended", n)
		}
	})

	t.Run("a tool that is not on PATH", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		install(t, shape, nil, engine.Docker) // the engine only: no tool
		out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpDetect, Args: version})
		if err == nil || out.Started {
			t.Errorf("Run = (Started %v, %v), want an error and no process", out.Started, err)
		}
	})

	t.Run("a process killed by its context while it runs", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		install(t, shape, nil, toolBinary)
		h := &helperCommand{}
		previous := commandContext
		commandContext = h.command
		t.Cleanup(func() { commandContext = previous })
		t.Setenv(helperEnv, "1")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		time.AfterFunc(100*time.Millisecond, cancel)

		out, err := runner.Run(ctx, helperEnviron(), invocation{Op: cluster.OpCreate, Args: []string{"create"}})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run = %v, want context.Canceled", err)
		}
		if !out.Started {
			t.Error("Started is false for a process the context killed: the caller could not tell it from a call that never launched")
		}
	})
}
