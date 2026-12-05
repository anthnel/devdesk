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
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// GX-3, criterion 2: under Unix a hook, a pinentry or an ssh that opens /dev/tty gets no
// terminal. The test needs a process that HAS a controlling terminal, or the answer is "no
// terminal" with or without Setsid and proves nothing: the test binary is started as a
// supervisor with a pseudo-terminal as its controlling terminal (Setsid + Setctty), and it
// runs the open-terminal child (a) through execute, and (b) as the control, directly. In (b)
// the child opens the terminal and its bytes land on the screen; in (a) it cannot, and the
// screen (the master side of the pseudo-terminal) stays empty.

// supervise is the body of the supervisor: it runs the child and prints what the child said.
func supervise(t *testing.T, mode string) {
	t.Helper()
	if mode == modeSuperviseControl {
		child := helperChild(modeOpenTerminal)
		child.Env = append(child.Env, helperTTYEnv+"=write")
		child.Stdout = os.Stdout
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	old := gitCommand
	defer func() { gitCommand = old }()
	gitCommand = func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	}
	env := append(os.Environ(), helperModeEnv+"="+modeOpenTerminal, helperTTYEnv+"=write")
	out, _, _, err := execute(context.Background(), t.TempDir(), env, nil, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Print(out)
}

// pseudoTerminal opens a pty pair and drains the master into a buffer.
func pseudoTerminal(t *testing.T) (slave *os.File, screen func() string) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminal here:", err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		t.Skip("cannot unlock the pseudo-terminal:", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		t.Skip("cannot name the pseudo-terminal:", err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		t.Skip("cannot open the pseudo-terminal slave:", err)
	}
	var mu sync.Mutex
	var buf bytes.Buffer
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		chunk := make([]byte, 4096)
		for {
			k, err := master.Read(chunk)
			mu.Lock()
			buf.Write(chunk[:k])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
		<-drained
	})
	return slave, func() string {
		time.Sleep(100 * time.Millisecond) // what the child wrote reaches the master
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

// runSupervisor runs the supervisor of mode with a controlling terminal and returns what it
// printed on its standard output and what reached the screen.
func runSupervisor(t *testing.T, mode string) (said, screen string) {
	t.Helper()
	slave, read := pseudoTerminal(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), helperModeEnv+"="+mode)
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
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the supervisor did not end")
	}
	return stdout.String(), read()
}

func TestACommandCannotOpenTheTerminalOrWriteOnTheScreen(t *testing.T) {
	// the control: with no process control the child opens the terminal and its bytes land
	said, screen := runSupervisor(t, modeSuperviseControl)
	if !strings.Contains(said, "tty: opened") || !strings.Contains(screen, "LEAK-ON-THE-SCREEN") {
		t.Skipf("the control could not open a terminal here, so nothing is proved: said %q, screen %q", said, screen)
	}

	said, screen = runSupervisor(t, modeSuperviseConfined)
	if !strings.Contains(said, "tty: cannot be opened") {
		t.Errorf("the child of execute said %q: it must fail to open /dev/tty and say so", said)
	}
	if strings.Contains(screen, "LEAK") || strings.Contains(said, "tty: opened") {
		t.Errorf("bytes of the child reached the terminal: %q", screen)
	}
}
