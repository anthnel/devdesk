//go:build windows

package gitexec

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// openTerminal has no meaning here: there is no controlling terminal to open.
func openTerminal() { os.Stdout.WriteString("tty: not applicable\n") } //nolint:errcheck // the child's report

// GX-3, criterion 3: a command is started without a window and in a job object whose termination ends it. Nothing here
// was run on a Windows machine when it was written; the job `Git (windows-latest, packages)` of git-platforms.yml
// (D252) is the one that runs it.
func TestACommandIsStartedWithoutAWindowAndInAJob(t *testing.T) {
	cmd := helperChild(modeSleep)
	group, err := startCommand(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer group.release()
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Errorf("creation flags = %#x, want CREATE_NO_WINDOW", cmd.SysProcAttr.CreationFlags)
	}
	// interrupting the job ends the command: a process that is in no job (built with exec.Command, so
	// with no context to kill it) would keep sleeping
	pid := cmd.Process.Pid
	group.interrupt()
	_ = cmd.Wait()
	if !processGone(pid) {
		t.Error("the command is still running after its job was terminated")
	}
}
