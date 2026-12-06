package gitexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// The probe of the version of git is shared: callers that ask while the answer is not known
// share one `git --version` process per binary, run under a context of its own.

// probesIdle reports whether no probe is under way.
func probesIdle() bool {
	versions.Lock()
	defer versions.Unlock()
	return len(versions.flying) == 0
}

// settleProbes waits for the probes under way to end, so none outlives the test that started it.
func settleProbes(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if probesIdle() {
			return
		}
	}
	t.Error("a probe of the version of git is still running")
}

// probeWaiters is the number of callers on the probe under way, 0 when there is none.
func probeWaiters() int {
	versions.Lock()
	defer versions.Unlock()
	n := 0
	for _, f := range versions.flying {
		n += f.waiters
	}
	return n
}

// awaitWaiters waits until n callers are on the probe under way.
func awaitWaiters(t *testing.T, n int) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if probeWaiters() >= n {
			return
		}
	}
	t.Fatalf("%d callers are on the probe, want %d", probeWaiters(), n)
}

// gatedGit answers `git --version` with text once release is called, from the test binary
// started by its path; every other command is the real git. Release is also called when the test
// ends, so a failed test leaves no child waiting.
func gatedGit(t *testing.T, text string) (calls *gitCalls, release func()) {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "gate")
	t.Setenv(helperModeEnv, modePrintGated)
	t.Setenv(helperOutEnv, text)
	t.Setenv(helperGateEnv, gate)
	calls = recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
		if len(args) == 1 && args[0] == "--version" {
			return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
		}
		return exec.CommandContext(ctx, "git", args...) //nolint:gosec // the real git, for the commands after the probe
	})
	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := os.WriteFile(gate, nil, 0o600); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(release)
	return calls, release
}

type versionAnswer struct {
	have string
	err  error
}

// askTogether runs n calls of Version at once and returns a function that collects the answers.
func askTogether(n int, ctxs func(i int) context.Context) func() []versionAnswer {
	answers := make([]versionAnswer, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			have, err := Version(ctxs(i))
			answers[i] = versionAnswer{have.String(), err}
		}()
	}
	return func() []versionAnswer {
		wg.Wait()
		return answers
	}
}

func TestConcurrentFirstCallsShareOneVersionProbe(t *testing.T) {
	const n = 8
	calls, release := gatedGit(t, "git version 2.39.5\n")
	collect := askTogether(n, func(int) context.Context { return t.Context() })
	awaitWaiters(t, n)
	release()
	for i, a := range collect() {
		if a.err != nil || a.have != "2.39.5" {
			t.Errorf("caller %d: %q, %v", i, a.have, a.err)
		}
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d `git --version` processes for %d concurrent callers, want 1", got, n)
	}
	// and what was read is kept: the next caller starts nothing
	if have, err := Version(t.Context()); err != nil || have != v(2, 39, 5) {
		t.Errorf("Version = %v, %v", have, err)
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d probes after the answer was cached, want 1", got)
	}
}

func TestConcurrentFirstRunsShareOneVersionProbe(t *testing.T) {
	const n = 8
	r := newRepo(t)
	calls, release := gatedGit(t, "git version 2.39.5\n")
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-n1"}})
		}()
	}
	awaitWaiters(t, n)
	release()
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("run %d: %v", i, err)
		}
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d `git --version` processes for %d concurrent runs, want 1", got, n)
	}
}

// A caller whose context ends stops waiting and gets its own error; the probe goes on for the
// others and its answer is kept.
func TestACallerThatCancelsWhileWaitingLeavesTheOthersTheirAnswer(t *testing.T) {
	calls, release := gatedGit(t, "git version 2.39.5\n")
	cancelled, cancel := context.WithCancel(t.Context())
	collect := askTogether(4, func(i int) context.Context {
		if i == 0 {
			return cancelled
		}
		return t.Context()
	})
	awaitWaiters(t, 4)
	cancel()
	release()
	answers := collect()
	if !errors.Is(answers[0].err, context.Canceled) {
		t.Errorf("the caller that cancelled got %q, %v, want context.Canceled", answers[0].have, answers[0].err)
	}
	for i, a := range answers[1:] {
		if a.err != nil || a.have != "2.39.5" {
			t.Errorf("caller %d: %q, %v", i+1, a.have, a.err)
		}
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d probes, want 1", got)
	}
}

// The caller that cancels is answered at once, not when the probe ends.
func TestACancelledCallerIsAnsweredWhileTheProbeIsStillRunning(t *testing.T) {
	calls, release := gatedGit(t, "git version 2.39.5\n")
	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := Version(ctx)
		got <- err
	}()
	awaitWaiters(t, 1)
	cancel()
	select {
	case err := <-got:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the caller is still waiting for a probe it no longer wants")
	}
	if probesIdle() {
		t.Error("the cancellation of its only caller stopped the probe")
	}
	// the probe ends on its own and what it read is kept for the next caller
	release()
	settleProbes(t)
	if have, err := Version(t.Context()); err != nil || have != v(2, 39, 5) {
		t.Errorf("Version = %v, %v", have, err)
	}
	if n := calls.versionCalls(); n != 1 {
		t.Errorf("%d probes, want the one the cancelled caller started", n)
	}
}

// A caller that is already over starts nothing.
func TestACallerWhoseContextHasEndedStartsNoProbe(t *testing.T) {
	calls := recordGit(t, saying(t, "git version 2.39.5\n"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Version(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := calls.started(); n != 0 {
		t.Errorf("%d processes started for a caller that was over", n)
	}
}

// A failure is delivered to every caller on the probe, is not kept, and the next caller asks again.
func TestAProbeFailureReachesEveryWaiterAndIsNotKept(t *testing.T) {
	const n = 6
	calls, release := gatedGit(t, "git version banana")
	collect := askTogether(n, func(int) context.Context { return t.Context() })
	awaitWaiters(t, n)
	release()
	for i, a := range collect() {
		if !errors.Is(a.err, ErrGitVersionUnreadable) {
			t.Errorf("caller %d: %v, want ErrGitVersionUnreadable", i, a.err)
		}
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d probes for the failing round, want 1", got)
	}
	settleProbes(t)
	if _, err := Version(t.Context()); !errors.Is(err, ErrGitVersionUnreadable) {
		t.Errorf("second round: %v", err)
	}
	if got := calls.versionCalls(); got != 2 {
		t.Errorf("%d probes over two rounds, want 2: a failure is asked again", got)
	}
}

// The shared probe is bounded by probeTimeout, whatever the callers' contexts (none has a
// deadline here), and its failure is the unreadable version, not a caller's error.
func TestTheSharedProbeIsBoundedByItsOwnTimeout(t *testing.T) {
	lowerWaits(t)
	old := probeTimeout
	probeTimeout = 300 * time.Millisecond
	t.Cleanup(func() { probeTimeout = old })
	t.Setenv(helperModeEnv, modeSleep)
	calls := recordGit(t, func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	})
	start := time.Now()
	collect := askTogether(3, func(int) context.Context { return t.Context() })
	awaitWaiters(t, 3) // all three are on the one probe before it can fail
	for i, a := range collect() {
		if !errors.Is(a.err, ErrGitVersionUnreadable) || errors.Is(a.err, context.DeadlineExceeded) {
			t.Errorf("caller %d: %v, want ErrGitVersionUnreadable", i, a.err)
		}
	}
	if got := calls.versionCalls(); got != 1 {
		t.Errorf("%d probes for three callers, want 1", got)
	}
	if took := time.Since(start); took > 25*time.Second {
		t.Errorf("the probe took %v: its timeout did not bound it", took)
	}
}

// A probe that panics ends its flight: the waiters get the refusal of an unreadable version, the
// binary survives, nothing is cached and the next caller asks again.
func TestAProbeThatPanicsEndsItsFlightAndRefuses(t *testing.T) {
	calls := recordGit(t, saying(t, "git version 2.39.5\n"))
	hold := make(chan struct{})
	old := probeRead
	probeRead = func(context.Context, context.CancelFunc, *exec.Cmd, []string) (gitversion.Version, error) {
		<-hold
		panic("the probe failed in a way nobody planned")
	}
	t.Cleanup(func() { probeRead = old })
	collect := askTogether(3, func(int) context.Context { return t.Context() })
	awaitWaiters(t, 3)
	close(hold)
	for i, a := range collect() {
		if !errors.Is(a.err, ErrGitVersionUnreadable) {
			t.Errorf("caller %d: %v, want ErrGitVersionUnreadable", i, a.err)
		}
	}
	settleProbes(t)
	probeRead = old
	if have, err := Version(t.Context()); err != nil || have != v(2, 39, 5) {
		t.Errorf("Version after the panic = %v, %v", have, err)
	}
	if n := calls.versionCalls(); n != 1 {
		t.Errorf("%d processes started, want the one of the second round", n)
	}
}
