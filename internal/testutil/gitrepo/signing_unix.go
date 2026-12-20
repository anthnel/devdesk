//go:build unix

package gitrepo

import (
	"os/exec"
	"syscall"
)

// detach runs a signer in a session of its own: no controlling terminal, so nothing it opens as /dev/tty is the
// terminal of the test run.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
