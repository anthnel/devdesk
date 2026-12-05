//go:build linux

package gitrepo

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

// attachTTY makes the standard output of cmd a pseudo-terminal, which is what git needs
// to start a pager: without a terminal on its standard output it never pages. The
// master side is drained so nothing blocks; the returned function closes both sides
// once the command ended.
func attachTTY(cmd *exec.Cmd) (func(), error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the pseudo-terminal: %w", err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("unlocking the pseudo-terminal: %w", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("naming the pseudo-terminal: %w", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("opening the pseudo-terminal slave: %w", err)
	}
	cmd.Stdout = slave
	drained := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, master)
		close(drained)
	}()
	return func() {
		_ = slave.Close()
		select {
		case <-drained:
		case <-time.After(2 * time.Second):
		}
		_ = master.Close()
	}, nil
}
