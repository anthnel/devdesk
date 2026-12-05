package gitexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// committer is the identity of the commits these tests make.
const committer = "[user]\n\tname = DevDesk Test\n\temail = devdesk-test@example.invalid\n"

// GX-3 (DEVDESK-901), criterion 1: the end of the context stops git and what git started. The
// child is a helper process (the test binary, see process_helper_test.go) that starts a
// grandchild and tells its pid; the test proves the grandchild is gone, not only git.

func TestTheEndOfTheContextStopsTheCommandAndItsChildren(t *testing.T) {
	lowerWaits(t)
	env, pidFile := useHelper(t, modeGrandchild)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		readPID(t, pidFile)
		cancel()
	}()

	started := time.Now()
	_, _, _, err := execute(ctx, t.TempDir(), env, nil, 1<<20)
	if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
		t.Fatalf("execute returned %v with a context that is not over", err)
	}
	waitGone(t, readPID(t, pidFile))
	if took := time.Since(started); took > 20*time.Second {
		t.Errorf("stopping the command took %v", took)
	}
}

// A command and its child that ignore the polite signal are still stopped, once the grace is
// over: the escalation is what makes "esc stops everything" true.
func TestAChildThatIgnoresTheEndIsStillStopped(t *testing.T) {
	skip.OnWindows(t, "a job object ends every process at once: there is no polite signal to ignore")
	lowerWaits(t)
	env, pidFile := useHelper(t, modeIgnoreTerm)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		readPID(t, pidFile)
		cancel()
	}()
	_, _, _, _ = execute(ctx, t.TempDir(), env, nil, 1<<20)
	waitGone(t, readPID(t, pidFile))
}

// A grandchild that keeps the output open does not hold Run: it returns once the delay is
// over, says the pipes were held, and the command that exited with success is a success.
func TestAChildThatKeepsTheOutputOpenDoesNotHoldTheCommand(t *testing.T) {
	lowerWaits(t)
	env, pidFile := useHelper(t, modeLeavesPipe)
	started := time.Now()
	_, _, code, err := execute(t.Context(), t.TempDir(), env, nil, 1<<20)
	took := time.Since(started)
	pid := readPID(t, pidFile)
	defer killForTest(pid) // the child outlives the command by design: this test ends it
	if !errors.Is(err, errPipesHeld) || code != 0 {
		t.Errorf("err = %v, code = %d, want errPipesHeld and 0", err, code)
	}
	if took > 15*time.Second {
		t.Errorf("the command was held for %v by a child", took)
	}
}

// The same through Run: the Result says the output may be cut and the command did not fail.
// (A real hook that backgrounds a process on the output is a commit that succeeded.)
func TestRunSaysWhenADescendantHeldTheOutput(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	lowerWaits(t)
	useGlobalConfig(t, committer) // a commit needs an identity, and the runner has none
	r := newRepo(t)
	pidFile := filepath.Join(t.TempDir(), "held.pid")
	r.WriteHook("pre-commit", "#!/bin/sh\nsleep 300 &\necho $! > "+pidFile+"\nexit 0\n")
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--message=held"}})
	if b, rerr := os.ReadFile(pidFile); rerr == nil {
		defer func() { _ = os.Remove(pidFile) }()
		var pid int
		for _, c := range string(b) {
			if c >= '0' && c <= '9' {
				pid = pid*10 + int(c-'0')
			}
		}
		defer killForTest(pid)
	}
	if err != nil {
		t.Fatalf("a commit that succeeded failed: %v\n%s", err, res.Stderr)
	}
	if !res.PipesHeld {
		t.Error("Result.PipesHeld is false: the hook's background process kept the output open")
	}
}

// End to end, with a real hook: esc during a commit stops the hook's own child, the commit is
// not made and Run says it was cancelled (GX-3 criterion 1; GG-33b criterion 3 builds on it).
func TestCancellingACommitStopsTheHookAndItsChildren(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	lowerWaits(t)
	useGlobalConfig(t, committer) // a commit needs an identity, and the runner has none
	r := newRepo(t)
	pidFile := filepath.Join(t.TempDir(), "hook-child.pid")
	r.WriteHook("pre-commit", "#!/bin/sh\nsleep 300 &\necho $! > "+pidFile+".tmp\nmv "+pidFile+".tmp "+pidFile+"\nwait\n")
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")
	before := r.Head()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		readPID(t, pidFile)
		cancel()
	}()
	_, err := Run(ctx, Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--message=never made"}})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	waitGone(t, readPID(t, pidFile))
	if after := r.Head(); after != before {
		t.Errorf("HEAD moved from %s to %s: a cancelled commit was made", before, after)
	}
}

// A timeout ends the hook's children the same way, and Run says timeout, not cancelled.
func TestTheTimeoutOfACommitStopsTheHookAndItsChildren(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	lowerWaits(t)
	useGlobalConfig(t, committer) // a commit needs an identity, and the runner has none
	r := newRepo(t)
	pidFile := filepath.Join(t.TempDir(), "hook-child.pid")
	r.WriteHook("pre-commit", "#!/bin/sh\nsleep 300 &\necho $! > "+pidFile+".tmp\nmv "+pidFile+".tmp "+pidFile+"\nwait\n")
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--message=too slow"}, Timeout: 3 * time.Second})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if res.Elapsed < 2*time.Second || res.Elapsed > 15*time.Second {
		t.Errorf("Elapsed = %v, want about the timeout", res.Elapsed)
	}
	if _, serr := os.Stat(pidFile); serr != nil {
		t.Skip("the hook did not start within the timeout on this machine")
	}
	waitGone(t, readPID(t, pidFile))
}

// Criterion 4: the defaults of each profile, and a commit has none but a warning threshold.
func TestTheDefaultTimeoutsAndTheWarningThreshold(t *testing.T) {
	for _, tc := range []struct {
		p       Profile
		timeout time.Duration
		warn    time.Duration
	}{
		{Read, 30 * time.Second, 0},
		{WriteLocal, time.Minute, 0},
		{Network, 5 * time.Minute, 0},
		{Commit, 0, time.Minute},
	} {
		if got := DefaultTimeout(tc.p); got != tc.timeout {
			t.Errorf("DefaultTimeout(%s) = %v, want %v", tc.p, got, tc.timeout)
		}
		if got := WarnAfter(tc.p); got != tc.warn {
			t.Errorf("WarnAfter(%s) = %v, want %v", tc.p, got, tc.warn)
		}
	}
}
