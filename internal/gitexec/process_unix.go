//go:build !windows

package gitexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// termGrace is how long the group has, after SIGTERM, to leave before SIGKILL: git removes
// its lock files on SIGTERM (an index.lock left behind blocks the next command), a hook may
// clean up. A variable only so that a test does not really wait.
var termGrace = 2 * time.Second

// procGroup is the Unix side of a command's group: nothing to hold, the group is the
// command's own process group and cmd.Cancel reaches it.
type procGroup struct{}

// start starts cmd in a new session.
func start(cmd *exec.Cmd) (*procGroup, error) {
	confine(cmd)
	return &procGroup{}, cmd.Start()
}

// interrupt does nothing: the end of the context reaches the group through cmd.Cancel.
func (*procGroup) interrupt() {}

// release does nothing: nothing was opened.
func (*procGroup) release() {}

// confine puts cmd in a session of its own (Setsid: the command is the leader of a new
// process group and has no controlling terminal, so /dev/tty cannot be opened by it or by a
// hook, an ssh or a credential helper it starts) and makes the end of its context end the
// whole group instead of git alone. It is one of the two functions of this package that
// signal a process (guard G6, internal/engineguard/kill_guard_test.go).
func confine(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return terminateGroup(cmd.Process.Pid) }
}

// terminateGroup asks the group of pid to leave (SIGTERM), waits up to termGrace for it to
// be empty, then kills what is left (SIGKILL). It returns os.ErrProcessDone for a group that
// was already gone, as exec expects of a Cancel.
func terminateGroup(pid int) error {
	if err := signalGroup(pid, syscall.SIGTERM); err != nil {
		return err
	}
	for deadline := time.Now().Add(termGrace); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if errors.Is(signalGroup(pid, 0), syscall.ESRCH) {
			return nil
		}
	}
	if err := signalGroup(pid, syscall.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// errUnsafeTarget is returned for a process group DevDesk must never signal.
var errUnsafeTarget = errors.New("gitexec: refusing to signal that process group")

// signalGroup sends sig to the process group whose leader is pid (signal 0 only asks whether
// it has members). It is the one place that does, and it refuses what is not the group of a
// command this package started: pid 1 and below (kill(-1) reaches every process the user
// owns), DevDesk itself and its own group. In a test binary a refusal panics with
// DEVDESK-GG, so a test that would signal the wrong group cannot pass; elsewhere it is an
// error and nothing is sent. A group that has no member left is os.ErrProcessDone.
func signalGroup(pid int, sig syscall.Signal) error {
	if pid <= 1 || pid == os.Getpid() || pid == syscall.Getpgrp() {
		if testing.Testing() {
			panic(fmt.Sprintf("gitexec: DEVDESK-GG (GX-3): a test tried to signal the process group %d, which is not a command's own; "+
				"see docs/architecture/git-graph.md, \"Process control\"", pid))
		}
		return errUnsafeTarget
	}
	if err := syscall.Kill(-pid, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			if sig == 0 {
				return syscall.ESRCH
			}
			return os.ErrProcessDone
		}
		return err
	}
	return nil
}
