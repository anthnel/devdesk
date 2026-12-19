//go:build !windows

package gitexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The harness of the measurements of GG-33b (DEVDESK-938, step 0): what git and its hooks do when the context of a
// Commit Run ends (the esc of the git view). Only the executor signals anything: the test cancels the context of a
// real Run, and Run's own process control (process_unix.go: SIGTERM to the group, termGrace, SIGKILL) does the rest. No
// test here signals a process by hand, and the only processes a test ends are the ones a hook of its own repository
// started and left behind (killForTest, as the older tests of this package do).

// stopObserved is what a measurement saw.
type stopObserved struct {
	// Err is the class of the error Run returned: canceled, timeout, "exit N" or nil.
	Err string
	// Exit is Result.ExitCode, CommandStarted Result.CommandStarted.
	Exit           int
	CommandStarted bool
	// Hooks and HooksIncomplete are what Run read of the trace of git.
	Hooks           []measuredStopHook
	HooksIncomplete bool
	// Stderr is Result.Stderr, Stdout Result.Stdout.
	Stderr, Stdout string
	PipesHeld      bool
	// HeadMoved, IndexChanged and StatusChanged compare the repository before the commit and after Run (the index through the
	// digest of `ls-files --stage -z`, the files listed by `status --porcelain=v1 -z`: they change when a hook stages or edits a file and when the commit was made, since its files then leave the list).
	HeadMoved, IndexChanged, StatusChanged bool
	// LocksAtStop are the *.lock files under the git directory when the hook blocked (relative, sorted);
	// LocksLeft those after Run returned.
	LocksAtStop, LocksLeft []string
	// Stop is the time from the cancellation to the return of Run.
	Stop time.Duration
	// HookGone, ChildGone and EscapedGone say whether the hook's shell, its sleeping child and the child that left the group
	// were gone once Run returned (a short wait included).
	HookGone, ChildGone, EscapedGone bool
	// Cancelled says the test cancelled the context (the hook was reached).
	Cancelled bool
	// Elapsed is Result.Elapsed.
	Elapsed time.Duration
}

// stopScript is the hook the measurement writes. The hook records the locks it can see, tells its pid and the pid of its
// sleeping child, and waits: the test cancels the context when the pid file exists.
func stopScript(c stopCase, gitDir, dir string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	if c.Hook == "reference-transaction" {
		// git calls the hook for every state of every transaction of the commit: block on the first call of the state
		fmt.Fprintf(&b, "[ \"$1\" = %s ] || exit 0\n[ -e '%s/seen' ] && exit 0\n: > '%s/seen'\n", c.State, dir, dir)
	}
	fmt.Fprintf(&b, "echo 'hook %s running' >&2\n", c.Hook)
	if c.StageInHook {
		b.WriteString("echo c > c; git add -- c; echo changed > b\n")
	}
	if c.IgnoreTerm {
		b.WriteString("trap '' TERM\n")
	}
	fmt.Fprintf(&b, "( cd '%s' && find . -name '*.lock' | sort | tr '\\n' ' ' ) > '%s/locks'\n", gitDir, dir)
	if c.Escape {
		fmt.Fprintf(&b, "setsid sleep 300 & echo $! > '%s/escaped'\n", dir)
	}
	b.WriteString("sleep 300 &\n")
	fmt.Fprintf(&b, "echo \"$$ $!\" > '%s/pids.tmp'; mv '%s/pids.tmp' '%s/pids'\n", dir, dir, dir)
	if c.Detach {
		b.WriteString("exit 0\n")
	} else {
		b.WriteString("wait\n")
	}
	return b.String()
}

// stopLocksUnder lists the *.lock files under dir, relative and sorted.
func stopLocksUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".lock") {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, "./"+filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// stopStatus is the status of the work tree, read without the optional locks so that it never rewrites the index (which
// would run a post-index-change hook the measurement has armed).
func stopStatus(r *gitrepo.Repo) string {
	return r.Git("--no-optional-locks", "status", "--porcelain=v1", "-z")
}

func stopIndexDigest(r *gitrepo.Repo) string {
	sum := sha256.Sum256([]byte(r.Git("ls-files", "--stage", "-z")))
	return hex.EncodeToString(sum[:])
}

// stopReadInts reads a file of whitespace separated integers, or nil when it does not exist yet.
func stopReadInts(path string) []int {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(string(b)) {
		n, err := strconv.Atoi(f)
		if err != nil || n <= 0 {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func stopWaitGone(pid int) bool {
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if processGone(pid) {
			return true
		}
	}
	return processGone(pid)
}

func stopErrClass(err error) string {
	var ee *ExitError
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, ErrTimeout):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.As(err, &ee):
		return fmt.Sprintf("exit %d", ee.Code)
	}
	return "other: " + err.Error()
}

// stopStage prepares a repository with one staged file, the hook of the case, and the Spec of its commit.
func stopStage(t *testing.T, c stopCase) (r *gitrepo.Repo, spec Spec, dir string) {
	t.Helper()
	useGlobalConfig(t, committer)
	r = newRepo(t)
	dir = t.TempDir()
	// the file is staged before the hook exists: staging runs post-index-change, which would block the setup
	spec = stagedCommitting(r, "the commit esc stops")
	r.WriteHook(c.Hook, stopScript(c, r.GitDir, dir))
	return r, spec, dir
}

// observeStop commits on a repository whose hook blocks, cancels the context once the hook says it is there, and reports
// what the repository, the processes and Run's own Result looked like.
func observeStop(t *testing.T, c stopCase) stopObserved {
	t.Helper()
	if c.NoGrace {
		old := termGrace
		termGrace = 0
		t.Cleanup(func() { termGrace = old })
	}
	r, spec, dir := stopStage(t, c)
	headBefore, indexBefore, statusBefore := r.Head(), stopIndexDigest(r), stopStatus(r)
	pidsFile := filepath.Join(dir, "pids")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stop := make(chan struct{})
	at := make(chan time.Time, 1)
	go func() {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			select {
			case <-stop:
				return
			default:
			}
			if len(stopReadInts(pidsFile)) == 2 {
				if c.Detach {
					time.Sleep(400 * time.Millisecond) // git has exited by now; the child still holds the output
				}
				at <- time.Now()
				cancel()
				return
			}
		}
	}()
	res, err := Run(ctx, spec)
	close(stop)

	var o stopObserved
	select {
	case cancelledAt := <-at:
		o.Cancelled = true
		o.Stop = time.Since(cancelledAt)
	default:
	}
	pids := stopReadInts(pidsFile)
	var escaped []int
	if c.Escape {
		escaped = stopReadInts(filepath.Join(dir, "escaped"))
	}
	t.Cleanup(func() {
		// what a hook of this test's own repository left behind must not outlive the test
		for _, p := range append(slices.Clone(pids), escaped...) {
			killForTest(p)
		}
	})

	o.Err, o.Exit, o.CommandStarted = stopErrClass(err), res.ExitCode, res.CommandStarted
	o.Stderr, o.Stdout, o.PipesHeld, o.Elapsed = res.Stderr, res.Stdout, res.PipesHeld, res.Elapsed
	o.HooksIncomplete = res.HooksIncomplete
	for _, h := range res.Hooks {
		o.Hooks = append(o.Hooks, measuredStopHook(h))
	}
	o.HeadMoved = r.Head() != headBefore
	o.IndexChanged = stopIndexDigest(r) != indexBefore
	o.StatusChanged = stopStatus(r) != statusBefore
	o.LocksLeft = stopLocksUnder(t, r.GitDir)
	if b, rerr := os.ReadFile(filepath.Join(dir, "locks")); rerr == nil {
		o.LocksAtStop = strings.Fields(string(b))
		slices.Sort(o.LocksAtStop)
	}
	if len(pids) == 2 {
		o.HookGone, o.ChildGone = stopWaitGone(pids[0]), stopWaitGone(pids[1])
	}
	if len(escaped) == 1 {
		o.EscapedGone = processGone(escaped[0])
	}
	return o
}
