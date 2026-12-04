//go:build windows

package kind

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OC-87f (DEVDESK-985): under Windows exec.CommandContext ends the tool and nothing it started. The measurement
// 2026-12-02-cluster-windows saw the `docker run` of the node survive the end of the tool, so the runner starts the
// tool suspended, puts it in a job object whose closing ends the whole tree, and resumes it. Every descendant is born
// in the object (nothing asks for a breakaway), the end of the context closes it, and so does the end of the run, so
// nothing the tool started outlives what DevDesk believes it stopped. The object also ends the tree if DevDesk itself
// dies: the last handle closes with the process (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE).
//
// What it does NOT do: stop the work the engine was already given (measured: it goes on). The verification of a
// compensation (OC-64b) stays the answer to that.
//
// This file was written without a Windows machine and is checked by a cross-compilation only; the job
// `Test (Windows)` is the first that runs it (runner_windows_test.go). Three rules hold for everything below.
//
//   - It is the one other file, after runner.go, that touches how the tool lives and dies, and guard G6 names the two
//     functions that may spell the job object: startInJob (create, place, resume) and closeJob (terminate and close).
//     Nothing signals a process by hand and Cmd.Cancel is never assigned.
//   - It opens no file (guard N-W1): a handle on the tool's process and on its one thread, each with the narrowest
//     access, closed on every path.
//   - A failure is a classified error whose log holds the step and the Win32 code and nothing else, and never a
//     tool that runs uncontrolled: a step that fails before the resume leaves the tool suspended, so it ran nothing, and
//     only its one thread is resumed, so no step can fail after the tool began to run.

// killedExitCode is the code the job object ends its processes with. Run reads it, and not the 1 that Go's own kill
// leaves, to tell a tool the context killed from one that failed by itself: on Windows Exited() is true for every
// ended process, so the code is all there is. It counts only when DevDesk itself cut the job (see jobObject): a tool
// that exits with exactly this value on its own, with no cancellation, keeps its code; one that does it in the instant
// the context ends and the cut lands is read as cut (negligible: kind exits with small codes).
const killedExitCode = 0xDE5C0DE

// jobObject is a Windows job object that ends its processes when it is closed.
type jobObject struct {
	mu     sync.Mutex
	handle windows.Handle // 0 once closed
	// cutByContext is set by the cancellation, before the job is terminated and under mu: DevDesk ended the tree.
	// terminateFailed is set when that termination reported an error: the tree then dies by the closing of the
	// handle or by Go's own kill, with a code that is not killedExitCode, and is still a cut.
	cutByContext, terminateFailed bool
}

// cut reads what the cancellation did, for exitedOnItsOwn. Nil (no job) reports nothing.
func (job *jobObject) cut() (cutByContext, terminateFailed bool) {
	if job == nil {
		return false, false
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	return job.cutByContext, job.terminateFailed
}

// jobError is a step of the job object that failed: the step and the Win32 code, nothing else (no path, no
// localized message). It is read as ClassUnknown by the caller.
type jobError struct {
	Step string
	Code uint32
}

func (e *jobError) Error() string {
	return "job object: " + e.Step + ": win32 error " + strconv.FormatUint(uint64(e.Code), 10)
}

// The two seams of the placement, which a test fails to prove a tool that could not be placed runs nothing. Neither is
// a guarded API: they open the process and enumerate the thread, and place or resume nothing.
var (
	openToolProcess  = windows.OpenProcess
	suspendedThreads = threadsOf
)

// commandScope is the context the command is built with. Under Windows it is detached from the caller's: the end of
// the caller's context ends the job first (Run), and cancelling this one afterwards only reaps what is already gone.
func commandScope(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(context.WithoutCancel(ctx))
}

// endedByItself reports a tool that exited on its own: DevDesk did not cut its job, or it ended with some other
// code than the cut leaves (exitedOnItsOwn).
func endedByItself(exit *exec.ExitError, job *jobObject) bool {
	cut, failed := job.cut()
	return exitedOnItsOwn(exit.ExitCode(), cut, failed)
}

// startInJob starts the command suspended, puts it in a new job object and resumes it. A failure after the start
// leaves the process suspended and returns the error: the caller ends it through the context of the command, so a
// tool that could not be placed never runs. A failure of the start itself is returned as it is (a tool that is not on
// PATH stays exec.ErrNotFound).
func startInJob(cmd *exec.Cmd) (*jobObject, error) {
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	// CREATE_NO_WINDOW: the tool and its children get a console of their own, hidden, so they never touch the console
	// mode of DevDesk's.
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
	job := &jobObject{handle: handle}
	// fail closes the object, which ends whatever it already holds (the tool, if it was placed).
	fail := func(step string, err error) (*jobObject, error) {
		closeJob(job, false)
		return nil, &jobError{Step: step, Code: winCode(err)}
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail("configure", err)
	}

	// The handle holds the two rights AssignProcessToJobObject needs and no other. The pid cannot have been reused:
	// the process is ours and is still suspended.
	process, err := openToolProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fail("open the process", err)
	}
	err = windows.AssignProcessToJobObject(handle, process)
	_ = windows.CloseHandle(process) // nothing to do about a failed close: the placement is judged by its own result
	if err != nil {
		return fail("place", err)
	}

	threads, err := suspendedThreads(pid)
	if err != nil {
		return fail("find the thread", err)
	}
	defer closeHandles(threads)
	if len(threads) == 0 {
		return fail("find the thread", nil)
	}
	// Only the first thread: a process created suspended has exactly one, so there is no second resume that could
	// fail after a first one let the tool run. Its previous suspend count must be 1: more means it is still suspended.
	previous, err := windows.ResumeThread(threads[0])
	if err != nil {
		return fail("resume", err)
	}
	if previous > 1 {
		return fail("resume", nil)
	}
	return job, nil
}

// closeJob ends everything in the job object and closes it. cut is true for the cancellation of the context and false
// for the close at the end of a run or a failed placement: the cancellation is recorded BEFORE the termination, under
// the lock, so Run reads "DevDesk cut this" only for a cut that really began; a close that finds the handle already
// closed records nothing. It is safe to call twice, from two goroutines and with nil. A failed termination is
// remembered (terminateFailed) and not reported, since closing the handle ends the object anyway (it was created to
// kill on close); a failed close leaves nothing to act on.
func closeJob(job *jobObject, cut bool) {
	if job == nil {
		return
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.handle == 0 {
		return
	}
	if cut {
		job.cutByContext = true
	}
	if err := windows.TerminateJobObject(job.handle, killedExitCode); err != nil && cut {
		job.terminateFailed = true
	}
	_ = windows.CloseHandle(job.handle)
	job.handle = 0
}

// threadsOf opens, with the right to suspend and resume and no other, every thread of the process pid. A process
// that was just created suspended has exactly one.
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
