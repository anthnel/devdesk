//go:build !windows

package gitexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// slowStop is the threshold between a stop that ends at once (a few milliseconds) and one that waited for the grace or for
// the output a process outside the group held (about 2 s in the measurement, replayed here with both waits lowered to
// replayWait: the table says only whether a stop waited, and the 2 s of the process control are held by their own tests).
const (
	slowStop   = 300 * time.Millisecond
	replayWait = time.Second
)

// lowerReplayWaits shortens the grace and the wait for the output of a process outside the group, the two things a slow row
// waits for, so that its four rows do not spend 2 s each. A fast row still ends in milliseconds, far under slowStop. The wait
// for the output is counted from the exit of git, which a detached row reaches 400 ms before the cancellation: it still has
// replayWait less 400 ms, more than slowStop.
func lowerReplayWaits(t *testing.T) {
	t.Helper()
	oldGrace, oldDelay := termGrace, waitDelay
	termGrace, waitDelay = replayWait, replayWait
	t.Cleanup(func() { termGrace, waitDelay = oldGrace, oldDelay })
}

func onTheMeasuredGit(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "the hooks are POSIX shell scripts and a Windows commit ends with its job object")
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the rows were measured on git 2.47.3, this git is %s", v)
	}
}

// Every row of the table: a real commit, a hook that blocks, the context cancelled once the hook is there. Only the executor
// signals (SIGTERM to the group, the grace, SIGKILL), and no process outlives the test (a child that left the group, or one
// a hook left on the output after git exited, is ended by the harness with the pid its hook wrote).
func TestMeasuredStopRowsReplayOnThisGit(t *testing.T) {
	onTheMeasuredGit(t)
	lowerReplayWaits(t)
	for _, m := range measuredStops {
		t.Run(m.ID, func(t *testing.T) {
			if m.Slow && testing.Short() {
				t.Skip("the row waits for the real grace of the process control (2 s)")
			}
			o := observeStop(t, m.Case)
			if !o.Cancelled {
				t.Fatalf("the context was never cancelled: the hook was not reached (err %s, stderr %q)", o.Err, o.Stderr)
			}
			if o.Err != m.Err || o.Exit != m.Exit || o.CommandStarted != m.Started {
				t.Errorf("Run returned %s, exit %d, started %v; measured %s, %d, %v", o.Err, o.Exit, o.CommandStarted, m.Err, m.Exit, m.Started)
			}
			if got, want := stopHooksSummary(o.Hooks), stopHooksSummary(m.Hooks); got != want || o.HooksIncomplete {
				t.Errorf("trace2 says %s (incomplete %v), measured %s", got, o.HooksIncomplete, want)
			}
			if o.Stderr != m.Stderr {
				t.Errorf("standard error %q, measured %q", o.Stderr, m.Stderr)
			}
			if m.StdoutHas == "" && o.Stdout != "" || m.StdoutHas != "" && !strings.HasSuffix(o.Stdout, m.StdoutHas) {
				t.Errorf("standard output %q, measured one ending with %q", o.Stdout, m.StdoutHas)
			}
			if o.HeadMoved != m.HeadMoved || o.IndexChanged != m.IndexChanged || o.StatusChanged != m.StatusChanged {
				t.Errorf("HEAD moved %v, index changed %v, status changed %v; measured %v, %v, %v",
					o.HeadMoved, o.IndexChanged, o.StatusChanged, m.HeadMoved, m.IndexChanged, m.StatusChanged)
			}
			if got, want := stopListSummary(o.LocksAtStop), stopListSummary(m.LocksAtStop); got != want {
				t.Errorf("locks when the hook blocked: %s, measured %s", got, want)
			}
			if got, want := stopListSummary(o.LocksLeft), stopListSummary(m.LocksLeft); got != want {
				t.Errorf("locks left after the stop: %s, measured %s", got, want)
			}
			if slow := o.Stop >= slowStop; slow != m.Slow {
				t.Errorf("the stop took %v (slow = %v), measured slow = %v", o.Stop, slow, m.Slow)
			}
			if o.HookGone != m.HookGone || o.ChildGone != m.ChildGone {
				t.Errorf("hook shell gone %v, its child gone %v; measured %v, %v", o.HookGone, o.ChildGone, m.HookGone, m.ChildGone)
			}
			if m.Case.Escape && o.EscapedGone == m.EscapedSurvives {
				t.Errorf("the child outside the group is gone = %v, measured survives = %v", o.EscapedGone, m.EscapedSurvives)
			}
			if o.PipesHeld {
				t.Error("Result.PipesHeld is true for a cancelled run: finish reports the end of the context first")
			}
		})
	}
}

// The recognition rule of the plan (§0), as a test-local function: a WHOLE line of standard error holding the token /dev/tty
// and the phrase of ENXIO, case aside. The measurement shows it holds for every text measured; it does not decide the
// product, which the next step writes (gitgraph.NeedsTerminal).
func readsTheMissingTerminal(line string) bool {
	l := strings.ToLower(line)
	return strings.Contains(l, "/dev/tty") && strings.Contains(l, "no such device or address")
}

func looksUpInterpreter(t *testing.T, m measuredTerminal) string {
	t.Helper()
	switch {
	case m.Interp == "" && m.Shebang == "#!/bin/sh":
		if target, err := filepath.EvalSymlinks("/bin/sh"); err != nil || filepath.Base(target) != "dash" {
			t.Skipf("/bin/sh is %q on this machine, the row was measured with dash", target)
		}
		return ""
	case m.Interp == "python3" || m.Interp == "node":
		if _, err := exec.LookPath(m.Interp); err != nil {
			t.Skipf("%s is not on this machine", m.Interp)
		}
		return ""
	}
	p, err := exec.LookPath(m.Interp)
	if err != nil {
		t.Skipf("%s is not on this machine", m.Interp)
	}
	return p
}

// The texts a hook that asks for the terminal is told, through Run (no controlling terminal), per interpreter; and the
// standard input of a hook. Each interpreter missing from the machine skips its row with the reason.
func TestMeasuredTerminalTextsReplayOnThisGit(t *testing.T) {
	onTheMeasuredGit(t)
	useGlobalConfig(t, committer)
	for _, m := range measuredTerminals {
		t.Run(m.ID, func(t *testing.T) {
			bin := looksUpInterpreter(t, m)
			r := newRepo(t)
			spec := stagedCommitting(r, "the hook wants the terminal")
			r.WriteHook("prepare-commit-msg", strings.ReplaceAll(m.Shebang, "{bin}", bin)+"\n"+m.Body)
			head := r.Head()
			res, err := Run(t.Context(), spec)

			if got := stopErrClass(err); got != m.Err {
				t.Errorf("Run returned %s, measured %s\n%s", got, m.Err, res.Stderr)
			}
			if made := r.Head() != head; made != m.Made {
				t.Errorf("the commit was made = %v, measured %v", made, m.Made)
			}
			want := []measuredStopHook{{Name: "prepare-commit-msg", Code: m.HookCode, Ended: true}}
			var got []measuredStopHook
			for _, h := range res.Hooks {
				got = append(got, measuredStopHook(h))
			}
			if stopHooksSummary(got) != stopHooksSummary(want) {
				t.Errorf("trace2 says %s, measured %s", stopHooksSummary(got), stopHooksSummary(want))
			}
			if m.Stderr != "" && res.Stderr != m.Stderr {
				t.Errorf("standard error %q, measured %q", res.Stderr, m.Stderr)
			}
			if m.Line == "" {
				return
			}
			if !slices.Contains(strings.Split(res.Stderr, "\n"), m.Line) {
				t.Errorf("no whole line of the standard error is %q:\n%s", m.Line, res.Stderr)
			}
			if !readsTheMissingTerminal(m.Line) {
				t.Errorf("the rule of the plan does not read %q: it does not hold for this interpreter", m.Line)
			}
		})
	}
}

// B1: git hands /dev/null to the hooks of a commit as their standard input, whatever its own input is. A hook that reads
// standard input therefore sees the end of the file, here and under DevDesk, and nothing blocks. The command is raw git
// (it takes an input of its own, which Run never gives), in a repository of the harness, the hooks being the one under test.
func TestMeasuredHookStandardInputIsDevNullWhateverGitIsGiven(t *testing.T) {
	onTheMeasuredGit(t)
	r := newRepo(t)
	r.WriteFile("s", "s\n")
	r.Git("add", "--", "s")
	out := filepath.Join(t.TempDir(), "stdin.out")
	r.WriteHook("pre-commit", "#!/bin/sh\ncat > '"+out+"'\n")
	message := filepath.Join(t.TempDir(), "MESSAGE")
	if err := os.WriteFile(message, []byte("msg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-c", "maintenance.auto=false", "-c", "gc.auto=0", "commit", "--quiet", "--cleanup=whitespace", "--file="+message) //nolint:gosec // the control of a measurement: raw git, on a repository of the harness
	cmd.Dir = r.Root
	cmd.Env = r.Env()
	cmd.Stdin = strings.NewReader("data given to git\n")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the hook did not run: %v", err)
	}
	if len(b) != 0 {
		t.Errorf("the hook read %q from its standard input, measured 0 bytes", b)
	}
}
