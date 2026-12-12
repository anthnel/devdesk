//go:build !windows

package gitexec

import (
	"context"
	"errors"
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

// modeKillSelf is a child that is ended by a signal, as a git is when it writes to a program that
// has already left (SIGPIPE).
const modeKillSelf = "kill-self"

func init() {
	extraModes[modeKillSelf] = func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		select {} // the signal ends the process before this is reached
	}
}

// A command that a signal ended is said so: "exit -1" alone, with nothing on the standard error,
// left a failure of the macOS job unexplained. The text is the one of the standard library for the
// signal ("broken pipe", "terminated"), never a word of git's.
func TestACommandEndedByASignalSaysWhich(t *testing.T) {
	env, _ := useHelper(t, modeKillSelf)
	_, _, code, err := execute(t.Context(), t.TempDir(), env, nil, 1<<20)
	if err == nil || code != -1 {
		t.Fatalf("code %d, err %v: the child was not ended by a signal", code, err)
	}
	if got := killedBy(err); got != "terminated" {
		t.Errorf("killedBy = %q, want terminated", got)
	}
	if got := killedBy(errors.New("exit status 1")); got != "" {
		t.Errorf("killedBy of another error = %q", got)
	}
	e := &ExitError{Sub: "log", Code: -1, Signal: "broken pipe"}
	if want := "git log was ended by a signal (broken pipe)"; e.Error() != want {
		t.Errorf("Error() = %q, want %q", e.Error(), want)
	}
	e = &ExitError{Sub: "log", Code: 128, Detail: "fatal: x"}
	if want := "git log failed (exit 128): fatal: x"; e.Error() != want {
		t.Errorf("Error() = %q, want %q", e.Error(), want)
	}
}

// GG-9: the commands of the three profiles that write are started the way the process control
// starts every command, in a session of their own, so a hook, an ssh or a credential helper they
// start has no terminal to open (TestACommandCannotOpenTheTerminalOrWriteOnTheScreen is the
// proof of what that means; this one is that every write goes through it).
func TestEveryWriteStartsItsCommandInASessionOfItsOwn(t *testing.T) {
	useGlobalConfig(t, committer)
	realGit := gitCommand
	for _, c := range []struct {
		p    Profile
		sub  string
		opts []string
		revs func(r string) []string
	}{
		{WriteLocal, "branch", []string{"--list"}, nil},
		{Network, "ls-remote", nil, func(r string) []string { return []string{r} }},
		// a commit carries its message in the Spec (GG-32) and needs something staged
		{Commit, "commit", nil, nil},
	} {
		t.Run(c.p.String(), func(t *testing.T) {
			r := newRepo(t)
			var cmds []*exec.Cmd
			recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
				cmd := realGit(ctx, args...)
				cmds = append(cmds, cmd)
				return cmd
			})
			s := Spec{Repo: r.Root, Profile: c.p, Sub: c.sub, Opts: c.opts}
			if c.revs != nil {
				s.Revs = c.revs(r.Root)
			}
			if c.p == Commit {
				s = stagedCommitting(r, "m")
			}
			mustRun(t, s)
			if len(cmds) == 0 {
				t.Fatal("nothing was started")
			}
			for _, cmd := range cmds {
				if cmd.Process == nil {
					continue // the probe of the version answered from memory
				}
				if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
					t.Errorf("git %v was started in the session of DevDesk, with its terminal", cmd.Args[1:])
				}
				if cmd.Stdin != nil {
					t.Errorf("git %v has a standard input", cmd.Args[1:])
				}
			}
		})
	}
}
