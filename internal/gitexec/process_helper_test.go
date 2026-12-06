package gitexec

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The helper process of the tests of the process control (GX-3). The test binary is started
// by its own path in place of git (gitCommand replaced): no copy of the binary, no change of
// PATH and no script (guard F2). The mode says what the child does.
const (
	helperModeEnv = "GITEXEC_HELPER_MODE"
	helperPIDEnv  = "GITEXEC_HELPER_PID_FILE" // where the child writes the pid of its own child
	helperTTYEnv  = "GITEXEC_HELPER_TTY"      // "write": write on the terminal if it can be opened
	helperOutEnv  = "GITEXEC_HELPER_OUT"      // what modePrint writes on its standard output
	helperGateEnv = "GITEXEC_HELPER_GATE"     // the file modePrintGated waits for
)

const (
	modeSleep           = "sleep"             // sleeps until it is stopped
	modeGrandchild      = "grandchild"        // starts a sleeping grandchild, tells its pid, sleeps
	modeIgnoreTerm      = "ignore-term"       // as grandchild, and neither it nor its child leaves on SIGTERM
	modeLeavesPipe      = "leaves-pipe"       // starts a grandchild that keeps the output open, then exits 0
	modeOpenTerminal    = "open-terminal"     // tries to open the controlling terminal and says what happened
	modePrint           = "print"             // writes helperOutEnv and exits 0: what `git --version` would say
	modePrintExit       = "print-exit"        // the same, and exits at once: nothing of the test binary's own is after it
	modePrintGated      = "print-gated"       // as modePrint, once the file helperGateEnv exists
	modeSleepIgnoreTerm = "sleep-ignore-term" // the grandchild of modeIgnoreTerm
	// the two supervisors of the terminal test: the test binary, started with a controlling
	// terminal, that runs the open-terminal child through execute (confined) or directly (control)
	modeSuperviseConfined = "supervise-confined"
	modeSuperviseControl  = "supervise-control"
)

// extraModes are the modes only some platforms have (a process that kills itself with a signal).
var extraModes = map[string]func(){}

// TestGitexecHelper is not a test: it is the child the tests of this file start in place of git.
// Without the variable it is skipped, so a plain `go test` runs it for nothing.
func TestGitexecHelper(t *testing.T) {
	mode := os.Getenv(helperModeEnv)
	if mode == "" {
		t.Skip("the child process of the tests of the process control")
	}
	if f := extraModes[mode]; f != nil {
		f()
		return
	}
	switch mode {
	case modeSleep:
		time.Sleep(time.Minute)
	case modeSleepIgnoreTerm:
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Minute)
	case modeGrandchild, modeIgnoreTerm:
		child := modeSleep
		if mode == modeIgnoreTerm {
			signal.Ignore(syscall.SIGTERM)
			child = modeSleepIgnoreTerm
		}
		gc := helperChild(child)
		if err := gc.Start(); err != nil {
			t.Fatal(err)
		}
		writePID(t, gc.Process.Pid)
		time.Sleep(time.Minute)
	case modeLeavesPipe:
		gc := helperChild(modeSleep)
		gc.Stdout, gc.Stderr = os.Stdout, os.Stderr // it keeps the pipes of the command open
		if err := gc.Start(); err != nil {
			t.Fatal(err)
		}
		writePID(t, gc.Process.Pid)
	case modeOpenTerminal:
		openTerminal()
	case modePrint:
		_, _ = os.Stdout.WriteString(os.Getenv(helperOutEnv))
	case modePrintExit:
		_, _ = os.Stdout.WriteString(os.Getenv(helperOutEnv))
		os.Exit(0)
	case modePrintGated:
		waitForGate(os.Getenv(helperGateEnv))
		_, _ = os.Stdout.WriteString(os.Getenv(helperOutEnv))
	case modeSuperviseConfined, modeSuperviseControl:
		supervise(t, mode)
	}
}

// waitForGate returns once the file exists, or after a bound so a test that forgot to open the gate
// does not leave the child behind.
func waitForGate(path string) {
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
}

// helperChild is the grandchild: the test binary again, in the given mode.
func helperChild(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), helperModeEnv+"="+mode)
	return cmd
}

func writePID(t *testing.T, pid int) {
	t.Helper()
	path := os.Getenv(helperPIDEnv)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// useHelper replaces gitCommand by the helper in the given mode and returns the environment
// execute must be given, and the file the pid of the grandchild is written to.
func useHelper(t *testing.T, mode string, extra ...string) (env []string, pidFile string) {
	t.Helper()
	old := gitCommand
	gitCommand = func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	}
	t.Cleanup(func() { gitCommand = old })
	pidFile = filepath.Join(t.TempDir(), "grandchild.pid")
	env = append(os.Environ(), helperModeEnv+"="+mode, helperPIDEnv+"="+pidFile)
	return append(env, extra...), pidFile
}

// lowerWaits makes the waits of the process control short for the duration of a test.
func lowerWaits(t *testing.T) {
	t.Helper()
	oldDelay := waitDelay
	waitDelay = 300 * time.Millisecond
	t.Cleanup(func() { waitDelay = oldDelay })
	lowerTermGrace(t)
}

// readPID waits for the helper to say which process it started.
func readPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > 0 {
				return n
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the helper never said which process it started")
	return 0
}

// waitGone fails the test unless the process ends within a few seconds.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if processGone(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("process %d is still running", pid)
	killForTest(pid)
}
