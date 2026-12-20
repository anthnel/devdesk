//go:build linux

package gitexec

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// GG-33b (DEVDESK-938), B8: a HOOK of a commit gets no terminal either. GX-3 proved it for a program Run starts
// (process_tty_linux_test.go); a hook is a grandchild of git, and the whole point of "a hook that asks a question fails
// instead of waiting for a key nobody can press" is that it cannot reach the terminal of DevDesk: not to read it, not to
// write an escape sequence on the screen of the user, not to change its modes.
//
// As in GX-3 the test needs a process that HAS a controlling terminal, or "no terminal" proves nothing: the test binary is
// started with a pseudo-terminal as its controlling terminal (Setsid + Setctty) and runs, in a repository whose pre-commit hook
// does all three, (a) a commit through Run, and (b) as the control, the raw `git commit`. In (b) the bytes reach the screen and
// the modes change; in (a) nothing does. The supervisor is a test of its own (it must make a repository of the harness in its own
// process: the guard of the executor refuses one another process made).

const supervisorEnv = "GITEXEC_COMMIT_SUPERVISOR" // "confined" or "control"

// csTerminalHook tries the terminal three ways and says what it could do on its standard error (the output of a hook is git's).
const csTerminalHook = `#!/bin/sh
if ( : >/dev/tty ) 2>/dev/null; then echo "tty: opened" >&2; else echo "tty: cannot be opened" >&2; fi
stty raw -echo </dev/tty 2>/dev/null
printf 'LEAK-ON-THE-SCREEN\033]0;pwn\007' >/dev/tty 2>/dev/null
exit 0
`

// TestGitexecCommitSupervisor is not a test: it is the supervisor the test below starts with a controlling terminal. Without
// the variable it is skipped, so a plain `go test` runs it for nothing.
func TestGitexecCommitSupervisor(t *testing.T) {
	mode := os.Getenv(supervisorEnv)
	if mode == "" {
		t.Skip("the supervisor of the terminal test of a commit")
	}
	useGlobalConfig(t, committer)
	r := newRepo(t)
	r.WriteHook("pre-commit", csTerminalHook)
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")

	first, err := unix.IoctlGetTermios(0, unix.TCGETS)
	if err != nil {
		fmt.Println("termios: unreadable")
		return
	}
	before := *first
	if mode == "control" {
		// no process control: git runs in this session, so its hook has the terminal
		res := r.Try("commit", "-m", "control")
		fmt.Print(res.Stdout, res.Stderr)
	} else {
		res, err := Run(context.Background(), committing(r, "confined"))
		if err != nil {
			fmt.Println("run:", err)
		}
		fmt.Print(res.Stderr)
	}
	after, err := unix.IoctlGetTermios(0, unix.TCGETS)
	switch {
	case err != nil:
		fmt.Println("termios: unreadable")
	case *after == before:
		fmt.Println("termios: unchanged")
	default:
		fmt.Println("termios: changed")
	}
}

// runCommitSupervisor runs the supervisor in the mode with a controlling terminal and returns what it printed and what reached
// the screen.
func runCommitSupervisor(t *testing.T, mode string) (said, screen string) {
	t.Helper()
	slave, read := pseudoTerminal(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitexecCommitSupervisor$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), supervisorEnv+"="+mode)
	cmd.Stdin = slave
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Skip("cannot give a process a controlling terminal here:", err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the supervisor failed: %v\n%s", err, stdout.String())
		}
	case <-time.After(90 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the supervisor did not end")
	}
	return stdout.String(), read()
}

func TestAHookCannotReachTheTerminalOfDevDeskThroughACommit(t *testing.T) {
	// the control: with no process control the hook opens the terminal, writes on the screen and changes its modes
	said, screen := runCommitSupervisor(t, "control")
	if !strings.Contains(said, "tty: opened") || !strings.Contains(screen, "LEAK-ON-THE-SCREEN") {
		t.Skipf("the control could not reach a terminal here, so nothing is proved: said %q, screen %q", said, screen)
	}
	if !strings.Contains(said, "termios: changed") {
		t.Logf("the control did not change the modes of the terminal here (no stty?): said %q", said)
	}

	said, screen = runCommitSupervisor(t, "confined")
	if !strings.Contains(said, "tty: cannot be opened") {
		t.Errorf("the hook of a commit through Run said %q: it must fail to open /dev/tty and say so", said)
	}
	if strings.Contains(screen, "LEAK") || strings.Contains(screen, "pwn") || strings.Contains(said, "tty: opened") {
		t.Errorf("bytes of the hook reached the terminal: %q", screen)
	}
	if strings.Contains(said, "termios: changed") {
		t.Errorf("the hook changed the modes of the terminal of DevDesk: %q", said)
	}
	if !strings.Contains(said, "termios: unchanged") {
		t.Errorf("the supervisor could not tell whether the modes changed: %q", said)
	}
}
