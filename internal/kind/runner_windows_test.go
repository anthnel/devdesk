//go:build windows

package kind

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-87f (DEVDESK-985): the native half of the job object that ends the descendants of the tool. Under
// Windows exec.CommandContext ends the tool and nothing it started (the measurement 2026-12-02-cluster-windows
// saw the `docker run` of the node survive the end of the tool), so the runner starts the tool suspended,
// puts it in a job object whose closing ends the whole tree, and resumes it. These tests run only in the job
// `Test (Windows)`; nothing here was run when they were written. The helper process is the test binary started
// by its own path (no copy, no change of PATH: F2), as in the cancellation tests of runner_test.go.

// startedHelper is the helper of the descendants tests: the tool that starts a grandchild.
type startedHelper struct {
	h   *helperCommand
	env []string
	pid string // the file the pid of the grandchild is written to
}

func newGrandchildHelper(t *testing.T, exits bool) *startedHelper {
	t.Helper()
	shape := useEngine(t, engine.Docker)
	install(t, shape, nil, toolBinary) // G1: the tool the runner resolves is a fake one, though it is not started
	h := &helperCommand{run: "TestHelperProcessSpawnsAGrandchild"}
	previous := commandContext
	commandContext = h.command
	t.Cleanup(func() { commandContext = previous })
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	env := append(helperEnviron(), helperPIDFileEnv+"="+pidFile)
	if exits {
		env = append(env, helperExitEnv+"=1")
	}
	return &startedHelper{h: h, env: env, pid: pidFile}
}

// grandchildPID waits for the helper to say which process it started.
func (s *startedHelper) grandchildPID(t *testing.T) uint32 {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(s.pid); err == nil {
			if n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32); err == nil && n > 0 {
				return uint32(n)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the helper did not say which grandchild it started")
	return 0
}

// processEnded reports whether the process pid is gone within d: it is waited on through a handle that holds
// SYNCHRONIZE alone, and a pid that cannot be opened at all (invalid parameter) is a process that is gone.
func processEnded(t *testing.T, pid uint32, d time.Duration) bool {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return true
		}
		t.Fatalf("OpenProcess(%d) = %v, want a handle or an invalid parameter", pid, err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a test handle
	ev, err := windows.WaitForSingleObject(h, uint32(d.Milliseconds()))
	if err != nil {
		t.Fatalf("WaitForSingleObject(%d) = %v", pid, err)
	}
	return ev == windows.WAIT_OBJECT_0
}

// Criterion 4: cancelling a run ends the tool AND its descendants. The helper starts a grandchild console process
// that sleeps; the context is cancelled once the grandchild is known to be alive; Run answers the context's error
// before WaitDelay, and the grandchild is gone 2.2 s later (the instant the measurement probed).
func TestCancelEndsTheGrandchildOnWindows(t *testing.T) {
	s := newGrandchildHelper(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type result struct {
		out outcome
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := runner.Run(ctx, s.env, invocation{Op: cluster.OpCreate, Args: []string{"create"}})
		done <- result{out, err}
	}()

	pid := s.grandchildPID(t)
	if processEnded(t, pid, 0) {
		t.Fatalf("the grandchild %d was gone before the cancel: the test proves nothing", pid)
	}
	cancel()

	select {
	case r := <-done:
		if !errors.Is(r.err, context.Canceled) {
			t.Errorf("Run after a cancel = %v, want context.Canceled", r.err)
		}
		if !r.out.Started {
			t.Error("Started is false for a tool the context ended")
		}
	case <-time.After(waitDelay):
		t.Fatalf("Run did not answer within WaitDelay (%v): a descendant held the pipes", waitDelay)
	}
	if !processEnded(t, pid, 2200*time.Millisecond) {
		t.Errorf("the grandchild %d of the tool is still alive 2.2 s after the cancel", pid)
	}
	if code := s.h.cmd.ProcessState.ExitCode(); code != killedExitCode {
		t.Errorf("the tool ended with code %d, want %d (what the job object terminates with, which is how Run tells a kill from an exit)", code, killedExitCode)
	}
}

// A tool that exits by itself leaves nothing running either: the job object is closed after Wait on every
// path, so a `docker logs -f` left behind by a normal exit does not live on. The code of the exit is the tool's
// own, and nothing is read as a cancellation.
func TestAGrandchildDoesNotOutliveANormalExit(t *testing.T) {
	s := newGrandchildHelper(t, true)

	out, err := runner.Run(context.Background(), s.env, invocation{Op: cluster.OpCreate, Args: []string{"create"}})
	if err != nil {
		t.Fatalf("Run = %v for a tool that exited by itself", err)
	}
	if out.ExitCode != 0 {
		t.Errorf("exit code = %d, want the 0 the helper exited with", out.ExitCode)
	}
	pid := s.grandchildPID(t)
	if !processEnded(t, pid, 2200*time.Millisecond) {
		t.Errorf("the grandchild %d outlived the exit of the tool", pid)
	}
}

// startInJob on its own: the process it starts is in the job, closeJob ends it with the code Run reads, and a
// second close is harmless (the cancel and the end of Run both close).
func TestCloseJobEndsTheProcessAndIsIdempotent(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcessHangs$") //nolint:gosec // the test binary itself
	cmd.Env = helperEnviron()
	j, err := startInJob(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if j == nil {
		t.Fatal("startInJob returned no job object")
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		t.Fatalf("the tool ended before its job was closed: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	closeJob(j, true)
	closeJob(j, false)
	closeJob(nil, true)
	if cut, failed := j.cut(); !cut || failed {
		t.Errorf("cut = (%v, %v) after a cancellation that terminated the job, want (true, false)", cut, failed)
	}

	select {
	case err := <-waited:
		_ = err // the code is read from the process state below
	case <-time.After(5 * time.Second):
		t.Fatal("closing the job object did not end the process")
	}
	if code := cmd.ProcessState.ExitCode(); code != killedExitCode {
		t.Errorf("exit code after closeJob = %d, want %d", code, killedExitCode)
	}
}

// A tool that could not be put in its job object must NOT run uncontrolled: it was started suspended, so it
// never ran, and Run ends it through the context of the command and answers an error (the class of the caller
// is ClassUnknown through start), with nothing started to report. The marker is a file the helper writes first
// thing: its absence proves the process never executed a line.
func TestAFailedJobPlacementStartsNothing(t *testing.T) {
	cases := []struct {
		name string
		fail func(t *testing.T)
		step string
	}{
		{"the process cannot be opened for the job", func(t *testing.T) {
			previous := openToolProcess
			openToolProcess = func(uint32, bool, uint32) (windows.Handle, error) { return 0, windows.ERROR_ACCESS_DENIED }
			t.Cleanup(func() { openToolProcess = previous })
		}, "open the process"},
		{"its thread cannot be resumed", func(t *testing.T) {
			previous := suspendedThreads
			suspendedThreads = func(uint32) ([]windows.Handle, error) { return nil, windows.ERROR_ACCESS_DENIED }
			t.Cleanup(func() { suspendedThreads = previous })
		}, "find the thread"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			install(t, shape, nil, toolBinary)
			h := &helperCommand{run: "TestHelperProcessWritesAMarker"}
			previous := commandContext
			commandContext = h.command
			t.Cleanup(func() { commandContext = previous })
			marker := filepath.Join(t.TempDir(), "ran")
			tc.fail(t)

			start := time.Now()
			out, err := runner.Run(context.Background(), append(helperEnviron(), helperMarkerEnv+"="+marker), invocation{Op: cluster.OpCreate, Args: []string{"create"}})

			var jobErr *jobError
			if !errors.As(err, &jobErr) || jobErr.Step != tc.step {
				t.Fatalf("Run = %v, want a *jobError at step %q", err, tc.step)
			}
			if jobErr.Code != uint32(windows.ERROR_ACCESS_DENIED) {
				t.Errorf("code = %d, want the Win32 code alone (%d)", jobErr.Code, windows.ERROR_ACCESS_DENIED)
			}
			if got := err.Error(); strings.Contains(got, os.Args[0]) || strings.Contains(strings.ToLower(got), "denied") {
				t.Errorf("error %q holds a path or a localized message: the code is all the log keeps", got)
			}
			if out.Started {
				t.Error("Started is true: the tool never ran, a creation must not be compensated for it")
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("Run took %v: the suspended process was not ended", elapsed)
			}
			if h.cmd.ProcessState == nil {
				t.Fatal("the process was not waited for: a suspended process is left behind")
			}
			if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("the marker exists (%v): the tool ran uncontrolled", statErr)
			}
		})
	}
}

// A tool that exits with the very code the job object terminates with, BY ITSELF and with no cancellation, keeps its
// code: DevDesk did not cut the job, so the code means nothing else (exitedOnItsOwn). Without that condition a
// cancelled creation and a tool that failed on its own could be confused, and the caller compensates the first.
func TestAToolThatExitsWithTheJobCodeByItselfKeepsItsCode(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	install(t, shape, nil, toolBinary)
	h := &helperCommand{run: "TestHelperProcessExitsWithTheJobCode"}
	previous := commandContext
	commandContext = h.command
	t.Cleanup(func() { commandContext = previous })

	out, err := runner.Run(context.Background(), helperEnviron(), invocation{Op: cluster.OpCreate, Args: []string{"create"}})
	if err != nil {
		t.Fatalf("Run = %v for a tool that exited by itself with the job code and no cancellation", err)
	}
	if out.ExitCode != killedExitCode || !out.Started {
		t.Errorf("outcome = (exit %d, started %v), want (%d, true)", out.ExitCode, out.Started, killedExitCode)
	}
}
