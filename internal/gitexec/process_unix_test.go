//go:build !windows

package gitexec

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// openTerminal is the child of the terminal tests: it tries to open the controlling terminal and says what
// happened. If it can, it writes on it, which is what a hook that prints a prompt would do.
func openTerminal() {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		os.Stdout.WriteString("tty: cannot be opened\n") //nolint:errcheck // the child's report
		return
	}
	defer f.Close()                        //nolint:errcheck // the child's own descriptor
	os.Stdout.WriteString("tty: opened\n") //nolint:errcheck // the child's report
	if os.Getenv(helperTTYEnv) == "write" {
		f.WriteString("LEAK-ON-THE-SCREEN\n") //nolint:errcheck // the point of the test is whether it lands
	}
}

// refused runs f, which must panic with the identifier of the guard.
func refused(t *testing.T, name string, f func()) {
	t.Helper()
	got := panicOf(f)
	if !strings.Contains(got, "DEVDESK-GG") || !strings.Contains(got, "process group") {
		t.Errorf("%s: panic = %q, want one that names DEVDESK-GG and the process group", name, got)
	}
}

// GX-3, criterion 5, the run-time half: a test that would signal what is not the group of a
// command this package started (pid 1 and below, DevDesk, its own group) panics before any
// signal is sent. The static half is guard G6 (the one function that signals is signalGroup).
func TestNoSignalGoesToAGroupThatIsNotACommandsOwn(t *testing.T) {
	refused(t, "pid 0", func() { _ = signalGroup(0, syscall.SIGKILL) })
	refused(t, "pid 1", func() { _ = signalGroup(1, syscall.SIGKILL) })
	refused(t, "a negative pid", func() { _ = signalGroup(-1, syscall.SIGKILL) })
	refused(t, "DevDesk itself", func() { _ = signalGroup(os.Getpid(), syscall.SIGTERM) })
	refused(t, "the group of DevDesk", func() { _ = signalGroup(syscall.Getpgrp(), syscall.SIGTERM) })
	refused(t, "terminateGroup", func() { _ = terminateGroup(os.Getpid()) })
}

// A group with no member left is os.ErrProcessDone, which is what exec expects of a Cancel,
// and signal 0 reports it as ESRCH for the wait loop.
func TestAGroupThatIsGoneIsNotAFailure(t *testing.T) {
	// the group of a command that ended and was waited for: nothing is left in it
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), helperModeEnv+"="+modeOpenTerminal)
	confine(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := signalGroup(pid, syscall.SIGTERM); !isDone(err) {
		t.Errorf("a group that is gone: err = %v, want os.ErrProcessDone", err)
	}
	if err := signalGroup(pid, 0); err != syscall.ESRCH {
		t.Errorf("signal 0 on a group that is gone: err = %v, want ESRCH", err)
	}
}

func isDone(err error) bool { return err == os.ErrProcessDone }
