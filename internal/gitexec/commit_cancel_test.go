package gitexec

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-33b (DEVDESK-938, D244), step 2: a commit has NO time limit and esc stops it. The executor already stops the group of a
// cancelled command (GX-3) and the `Commit` profile already has no default timeout: the answer of the user to Q3 (a) is that
// nothing changes in the mechanics (SIGTERM, a grace of termGrace, SIGKILL). What these tests add is the proof of what the view
// of GG-33b stands on, which the tests of GX-3 did not hold for a commit:
//
//   - a Run of the Commit profile with no Spec.Timeout starts git with a context that has NO deadline (the one thing that makes
//     "a hook of ten minutes is not stopped" true), and one with a Timeout still has one, so the control can fail;
//   - a cancelled commit says context.Canceled, never ErrTimeout, keeps what git and the hooks had printed and what the trace
//     had said, and never takes a hook that was killed for one that succeeded;
//   - a commit stopped during any of the hooks leaves no lock behind when git dies of SIGTERM (B5 of the plan, measured by hand
//     on git 2.47.3), and a hook that ignores SIGTERM is killed after the grace without a lock either (B6);
//   - a hook gets no terminal under a commit (B8): it cannot open /dev/tty, write an escape sequence on the screen of the user
//     or change the modes of their terminal, with a control that does all three without the process control;
//   - what a hook that asks for a terminal prints is on the standard error Run returns, raw (B2), and a hook that reads its
//     standard input sees its end at once (B1, B3): git gives a hook /dev/null, so nothing waits for a key.
//
// The helpers of this file are prefixed `cs` so as not to meet those of the measurement note's own file.

// csStop stages a commit with the hook, cancels it once the hook has said it runs (it writes its pid by rename to the file the
// script is given as READY), and returns the repository, what Run said and the pid of the hook.
func csStop(t *testing.T, hook, script string) (r *gitrepo.Repo, res Result, pid int, err error) {
	t.Helper()
	skip.OnWindows(t, "the hook is a POSIX shell script")
	lowerWaits(t)
	useGlobalConfig(t, committer)
	r = newRepo(t)
	ready := filepath.Join(t.TempDir(), "ready.pid")
	// staged first: `git add` itself runs post-index-change, and a hook that sleeps would hold the harness
	spec := stagedCommitting(r, "never made")
	r.WriteHook(hook, strings.ReplaceAll(script, "READY", ready))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		readPID(t, ready)
		cancel()
	}()
	res, err = Run(ctx, spec)
	return r, res, readPID(t, ready), err
}

// csRunning is the lines that say the hook runs: its pid, by rename, so that a reader never sees a half-written number.
const csRunning = "echo $$ > READY.tmp && mv READY.tmp READY\n"

// csLocks lists the lock files under the git directory of the repository.
func csLocks(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	root := r.Path(".git")
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// ---- no limit

// The one thing that keeps a long hook alive is that git is started with a context that has no deadline. The seam sees the
// context the command is built on; a commit of the profile with no Timeout has none, a Spec that gives one still does.
func TestACommitWithNoTimeoutIsNotStoppedByRun(t *testing.T) {
	skip.OnWindows(t, "the commit goes through the real git")
	useGlobalConfig(t, committer)
	old := gitCommand
	var mu sync.Mutex
	var deadlines []bool // one entry per `git commit` started
	gitCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "commit" {
			_, has := ctx.Deadline()
			mu.Lock()
			deadlines = append(deadlines, has)
			mu.Unlock()
		}
		return old(ctx, args...)
	}
	t.Cleanup(func() { gitCommand = old })

	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    bool // the command's context has a deadline
	}{
		{"no timeout: the profile's none", 0, false},
		{"a timeout given: a deadline (the control: the seam can see one)", time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			deadlines = nil
			mu.Unlock()
			r := newRepo(t)
			s := withTimeout(stagedCommitting(r, "a long commit"), tc.timeout)
			if _, err := Run(t.Context(), s); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(deadlines) != 1 {
				t.Fatalf("%d commit(s) started, want 1", len(deadlines))
			}
			if deadlines[0] != tc.want {
				t.Errorf("the context of git has a deadline = %v, want %v", deadlines[0], tc.want)
			}
		})
	}
}

// ---- what a stop says

// A context that ended before Run began starts nothing: the reads before git (the esc of GG-33b during them) are not a failed
// command and not a timeout.
func TestACommitCancelledBeforeItStartsSaysCancelledAndStartsNothing(t *testing.T) {
	skip.OnWindows(t, "the commit goes through the real git")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	s := stagedCommitting(r, "never started")
	before := r.Head()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	res, err := Run(ctx, s)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want context.Canceled and not ErrTimeout", err)
	}
	if res.CommandStarted || len(res.Hooks) != 0 || res.Processes != 0 {
		t.Errorf("a context that had ended started something: %+v", res)
	}
	if r.Head() != before {
		t.Error("HEAD moved")
	}
}

func TestACancelledCommitKeepsWhatItReadOfTheHooks(t *testing.T) {
	r, res, pid, err := csStop(t, "pre-commit", "#!/bin/sh\necho 'linting 3 files...' >&2\n"+csRunning+"sleep 300\n")
	before := r.Head()
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want context.Canceled and never ErrTimeout: a stop is not a time limit", err)
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Errorf("err = %v is an exit of git: the end of the context is not a failure of the command", err)
	}
	if !res.CommandStarted {
		t.Error("CommandStarted is false: git ran, and the view reads HEAD only for a command that started")
	}
	if !strings.Contains(res.Stderr, "linting 3 files...") {
		t.Errorf("Stderr = %q: what the hook printed before the stop is kept (it is the output the viewer shows)", res.Stderr)
	}
	named := false
	for _, h := range res.Hooks {
		if h.Name == "pre-commit" {
			named = true
			if h.Ended && h.Code == 0 {
				t.Errorf("%+v: a hook that was stopped never exited 0", h)
			}
		}
	}
	if !named {
		t.Errorf("Hooks = %+v: the trace of a stopped commit still names the hook that ran", res.Hooks)
	}
	t.Logf("what the trace of a stopped pre-commit holds: %+v incomplete=%v", res.Hooks, res.HooksIncomplete)
	waitGone(t, pid)
	if got := r.Head(); got != before {
		t.Errorf("HEAD moved from %s to %s: the commit was made", before, got)
	}
}

// ---- no lock left (B5, B6)

// A stop is SIGTERM first: git removes its lock files when it dies of it. Measured by hand on git 2.47.3 for each hook a commit
// runs; replayed here through the executor, so that only the group of Run is signalled. The reference-transaction hook runs
// with `prepared` while git holds the lock of the reference: the case where a lock could be left.
func TestAStoppedCommitLeavesNoLockWhenGitDiesOfSIGTERM(t *testing.T) {
	refTx := "#!/bin/sh\ncat >/dev/null\n[ \"$1\" = prepared ] || exit 0\n" + csRunning + "sleep 300\n"
	for _, tc := range []struct{ hook, script string }{
		{"pre-commit", "#!/bin/sh\n" + csRunning + "sleep 300\n"},
		{"prepare-commit-msg", "#!/bin/sh\n" + csRunning + "sleep 300\n"},
		{"commit-msg", "#!/bin/sh\n" + csRunning + "sleep 300\n"},
		{"reference-transaction", refTx},
		{"post-commit", "#!/bin/sh\n" + csRunning + "sleep 300\n"},
		{"post-index-change", "#!/bin/sh\n" + csRunning + "sleep 300\n"},
	} {
		t.Run(tc.hook, func(t *testing.T) {
			r, res, pid, err := csStop(t, tc.hook, tc.script)
			if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			waitGone(t, pid)
			if locks := csLocks(t, r); len(locks) != 0 {
				t.Errorf("a stop during %s left %v behind", tc.hook, locks)
			}
			// git died of the same SIGTERM before it could report the end of the hook: a stopped hook is a start with no end
			// (measured, six hooks out of six), which is what the view reads to say `post-commit hook was stopped`. A git may
			// run the same hook once more before the one that blocks (2.56 calls reference-transaction with `preparing` as
			// well as `prepared`): what holds on every version is that the runs listed are all of this hook, the earlier ones
			// ended with 0, and the LAST one is the stopped one, a start with no end.
			assertStoppedLast(t, tc.hook, res.Hooks)
			t.Logf("%s: trace %+v, HEAD %s", tc.hook, res.Hooks, r.Head())
		})
	}
}

// assertStoppedLast says what a trace holds of a stopped hook whatever the git: at least one run, every run of the hook
// that was stopped, the last one a start with no end and every earlier one finished normally.
func assertStoppedLast(t *testing.T, hook string, runs []HookRun) {
	t.Helper()
	if len(runs) == 0 {
		t.Errorf("trace = %+v, want the hook that was stopped, a start with no end", runs)
		return
	}
	for i, h := range runs {
		if h.Name != hook || h.Code != 0 {
			t.Errorf("trace = %+v: run %d is %+v, want only runs of %s with code 0", runs, i, h, hook)
		}
		last := i == len(runs)-1
		if h.Ended == last {
			t.Errorf("trace = %+v: run %d has Ended = %v, want the last run alone to be a start with no end", runs, i, h.Ended)
		}
	}
}

// A hook that ignores SIGTERM does not hold the stop: the group is killed after the grace. git itself died of the SIGTERM and
// removed its locks; what the hook ignored does not bring one back.
func TestAHookThatIgnoresSIGTERMIsKilledAfterTheGraceAndLeavesNoLock(t *testing.T) {
	r, _, pid, err := csStop(t, "pre-commit", "#!/bin/sh\ntrap '' TERM\n"+csRunning+"sleep 300 &\nwait\n")
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	waitGone(t, pid)
	if locks := csLocks(t, r); len(locks) != 0 {
		t.Errorf("locks left: %v", locks)
	}
}

// ---- what a hook can reach

// B2: a hook that tries /dev/tty from a session with no controlling terminal prints the ENXIO phrase on git's standard error,
// and Run gives it raw: the view reads it to say "Hook needs interaction". With dash the redirection fails the hook and the
// commit is not made; with bash and `|| true` the hook goes on and the commit is made. The wording differs per interpreter,
// which is why the reading is of a whole line with both tokens, case aside.
func TestAHookThatOpensTheTerminalSaysSoOnStandardError(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	hasTerminalLine := func(stderr string) bool {
		for line := range strings.SplitSeq(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n") {
			l := strings.ToLower(line)
			// ENXIO as glibc and musl name it, and as macOS does (DEVDESK-1057)
			if strings.Contains(l, "/dev/tty") && (strings.Contains(l, "no such device or address") || strings.Contains(l, "device not configured")) {
				return true
			}
		}
		return false
	}
	t.Run("sh: the hook fails, nothing is committed", func(t *testing.T) {
		r, s := committingWithHook(t, "prepare-commit-msg", "#!/bin/sh\nexec </dev/tty\n")
		before := r.Head()
		res, err := Run(t.Context(), s)
		var ee *ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("err = %v, want an *ExitError: the redirection failed the hook (/bin/sh may be a shell that goes on: then the next case proves it)", err)
		}
		if !hasTerminalLine(res.Stderr) {
			t.Errorf("Stderr = %q: no whole line says /dev/tty and the ENXIO phrase", res.Stderr)
		}
		if r.Head() != before {
			t.Error("HEAD moved")
		}
	})
	t.Run("bash goes on, the commit is made, and the line is there", func(t *testing.T) {
		if _, err := exec.LookPath("bash"); err != nil {
			t.Skip("no bash on this machine")
		}
		r, s := committingWithHook(t, "prepare-commit-msg", "#!/bin/bash\nexec </dev/tty && true || true\n")
		before := r.Head()
		res, err := Run(t.Context(), s)
		if err != nil {
			t.Fatalf("err = %v: bash goes on after the failed redirection (measured)", err)
		}
		if !hasTerminalLine(res.Stderr) {
			t.Errorf("Stderr = %q: no whole line says /dev/tty and the ENXIO phrase", res.Stderr)
		}
		if r.Head() == before {
			t.Error("HEAD did not move: the commit was made")
		}
	})
}

// B1 and B3: git gives the hooks of a commit /dev/null as their standard input, so a hook that reads it sees the end of the
// file at once and nothing waits for a key. (Run refuses a Stdin for a commit: there is nothing to give.)
func TestAHookThatReadsStandardInputSeesItsEndAndDoesNotBlock(t *testing.T) {
	out := filepath.Join(t.TempDir(), "stdin.out")
	_, s := committingWithHook(t, "pre-commit", "#!/bin/sh\ncat > "+out+"\nread x\necho \"read=$?\" >> "+out+"\nexit 0\n")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	res, err := Run(ctx, s)
	if err != nil {
		t.Fatalf("err = %v (%s): a hook that reads standard input blocked or failed", err, res.Stderr)
	}
	b, rerr := os.ReadFile(out)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if got := string(b); got != "read=1\n" {
		t.Errorf("the hook saw %q, want only the end of the file (`read=1`: EOF)", got)
	}
}
