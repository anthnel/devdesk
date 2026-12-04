//go:build windows

package clusters

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The shell `Y` writes for on Windows is the program that started DevDesk. It is read once, when the process
// starts, and never in Update (Rule 110): a snapshot of the process list, which holds names and numbers and
// no data of any program, and the creation time of the two processes, to tell the parent from a later process
// that was handed its number. Whatever cannot be read (a parent that is gone, access denied, a snapshot that
// fails) is an unknown shell, and `Y` then asks.
func init() { parentShell = readParentShell() }

// readParentShell is the shell of the parent process, unknown when it cannot be told.
func readParentShell() shellKind {
	image, ok := parentImage()
	if !ok {
		return shellUnknown
	}
	return shellOfImage(image)
}

// parentImage is the file name of the program that started this process.
func parentImage() (string, bool) {
	self := windows.GetCurrentProcessId()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", false
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()

	entries := map[uint32]windows.ProcessEntry32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		entries[entry.ProcessID] = entry
	}
	me, ok := entries[self]
	if !ok || me.ParentProcessID == 0 {
		return "", false
	}
	parent, ok := entries[me.ParentProcessID]
	if !ok || !startedBefore(parent.ProcessID, self) {
		return "", false
	}
	return windows.UTF16ToString(parent.ExeFile[:]), true
}

// startedBefore reports whether the process parent was created before the process child. A parent that ended
// can leave its number to a newer process; a process created after its supposed child is not its parent.
func startedBefore(parent, child uint32) bool {
	parentTime, ok := creationTime(parent)
	if !ok {
		return false
	}
	childTime, ok := creationTime(child)
	if !ok {
		return false
	}
	return parentTime.Nanoseconds() <= childTime.Nanoseconds()
}

// creationTime is when a process was created, read with the one right that only asks for information.
func creationTime(pid uint32) (windows.Filetime, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return windows.Filetime{}, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return windows.Filetime{}, false
	}
	return created, true
}
