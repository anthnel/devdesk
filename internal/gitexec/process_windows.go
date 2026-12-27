//go:build windows

package gitexec

import (
	"errors"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GX-3 (DEVDESK-901): under Windows exec.CommandContext ends git and nothing it started (the
// measurement of the cluster tool, 2026-12-02-cluster-windows, saw a child survive its parent),
// so the command is started suspended, put in a job object whose termination ends the whole
// tree, and resumed. Every descendant is born in the object (nothing asks for a breakaway), the
// end of the context terminates it, the end of the command closes it, and so does the death of
// DevDesk (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE). The command has no window (CREATE_NO_WINDOW):
// it gets a hidden console of its own and never touches the console mode of DevDesk's.
//
// The pattern is the one of internal/kind/runner_windows.go (OC-87f), without the exit code
// that file uses to tell a cut from a failure: Run reads the context for that. Like that file
// this one was written without a Windows machine and is checked by cross-compilation only; the
// job `Git (windows-latest, packages)` of git-platforms.yml (D252) is the one that runs process_windows_test.go.
//
// Guard G6 names the two functions of this file that may spell the job object, startInJob and
// closeJob, and accepts nothing else; a failure before the resume leaves the command suspended,
// so it ran nothing, and only its one thread is resumed, so no step can fail after it began.

// terminatedExitCode is the code the job's processes end with when DevDesk cuts the job.
const terminatedExitCode = 1

// procGroup is the Windows side of a command's group: its job object.
type procGroup struct {
	mu     sync.Mutex
	handle windows.Handle // 0 once closed
}

// start starts cmd suspended in a new job object.
func start(cmd *exec.Cmd) (*procGroup, error) { return startInJob(cmd) }

// interrupt terminates every process of the group: the context ended.
func (g *procGroup) interrupt() { closeJob(g) }

// release closes the job at the end of the command, which ends what a hook left behind.
func (g *procGroup) release() { closeJob(g) }

// jobError is a step of the job object that failed: the step and the Win32 code, nothing else.
type jobError struct {
	Step string
	Code uint32
}

func (e *jobError) Error() string {
	return "gitexec: job object: " + e.Step + ": win32 error " + strconv.FormatUint(uint64(e.Code), 10)
}

func winCode(err error) uint32 {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uint32(errno)
	}
	return 0
}

// startInJob starts the command suspended, puts it in a new job object and resumes its one
// thread. A failure after the start leaves the process suspended (the caller ends it through the
// context of the command, so it never runs uncontrolled), and the job, if it held it, ends with it. A failure of the start itself is returned as it is.
func startInJob(cmd *exec.Cmd) (*procGroup, error) {
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	attr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	cmd.SysProcAttr = attr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := uint32(cmd.Process.Pid) //nolint:gosec // a process id is a small positive number

	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, &jobError{Step: "create", Code: winCode(err)}
	}
	job := &procGroup{handle: handle}
	fail := func(step string, err error) (*procGroup, error) {
		closeJob(job)
		return nil, &jobError{Step: step, Code: winCode(err)}
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail("configure", err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fail("open the process", err)
	}
	err = windows.AssignProcessToJobObject(handle, process)
	_ = windows.CloseHandle(process)
	if err != nil {
		return fail("place", err)
	}
	threads, err := threadsOf(pid)
	if err != nil {
		return fail("find the thread", err)
	}
	defer closeHandles(threads)
	if len(threads) == 0 {
		return fail("find the thread", nil)
	}
	previous, err := windows.ResumeThread(threads[0])
	if err != nil {
		return fail("resume", err)
	}
	if previous > 1 {
		return fail("resume", nil)
	}
	return job, nil
}

// closeJob terminates everything in the job and closes it. It is safe to call twice, from two
// goroutines and with nil: a handle already closed does nothing. A failed termination is not
// reported, since closing the handle ends the object anyway (it kills on close).
func closeJob(job *procGroup) {
	if job == nil {
		return
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.handle == 0 {
		return
	}
	_ = windows.TerminateJobObject(job.handle, terminatedExitCode)
	_ = windows.CloseHandle(job.handle)
	job.handle = 0
}

// threadsOf opens, with the right to suspend and resume and no other, every thread of the
// process pid. A process that was just created suspended has exactly one.
func threadsOf(pid uint32) ([]windows.Handle, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot) //nolint:errcheck // a snapshot handle: nothing to do about a failed close

	var threads []windows.Handle
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	err = windows.Thread32First(snapshot, &entry)
	for err == nil {
		if entry.OwnerProcessID == pid {
			thread, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
			if openErr != nil {
				closeHandles(threads)
				return nil, openErr
			}
			threads = append(threads, thread)
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		err = windows.Thread32Next(snapshot, &entry)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		closeHandles(threads)
		return nil, err
	}
	return threads, nil
}

// closeHandles closes every handle of the list.
func closeHandles(handles []windows.Handle) {
	for _, h := range handles {
		_ = windows.CloseHandle(h)
	}
}
