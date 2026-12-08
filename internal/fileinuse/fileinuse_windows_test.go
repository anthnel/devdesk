//go:build windows

package fileinuse

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// GG-26c (DEVDESK-928): the probe on a real Windows file system. Nothing here runs anywhere else (the build tag, never
// a test of runtime.GOOS): the job `Git (windows-latest)` runs it with `mise run test-git`, and so does the job
// `Test (Windows)` when the package is on its list.

func newFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(path, []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// holdWith opens the file the way a program that does not share does, and returns the way to let go.
func holdWith(t *testing.T, path string, access, share uint32) (release func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("the file cannot be held (access %#x, share %#x): %v", access, share, err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			_ = windows.CloseHandle(h)
		}
	}
	t.Cleanup(release)
	return release
}

// The case the story is about: a file another handle holds open, which Go's os.Open does without FILE_SHARE_DELETE,
// so git can neither delete nor rename it.
func TestAFileAnotherHandleHoldsOpenIsProvenInUse(t *testing.T) {
	path := newFile(t)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if !InUse(path) {
		t.Error("a file held open by os.Open is not proven in use")
	}
	// the control: the system itself refuses to delete it, so the proof is of the thing git ran into
	if err := os.Remove(path); err == nil {
		t.Error("the control: the held file was deleted, so the scenario is not the one it claims to be")
	}
}

func TestAFileNobodyHoldsIsNotInUse(t *testing.T) {
	path := newFile(t)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !InUse(path) {
		t.Fatal("the file held open is not proven in use: the scenario is not the one it claims to be")
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if InUse(path) {
		t.Error("a file whose handle was closed is still in use")
	}
	if InUse(path) {
		t.Error("the answer changed with no change of the file: the probe leaves a handle open")
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("the file cannot be deleted after the probe: %v", err)
	}
}

func TestAnAbsentFileIsNotInUse(t *testing.T) {
	if InUse(filepath.Join(t.TempDir(), "absent.txt")) {
		t.Error("an absent file is in use")
	}
	if InUse(filepath.Join(t.TempDir(), "no", "such", "folder", "absent.txt")) {
		t.Error("a file in a folder that is absent is in use")
	}
}

// A folder is no file the switch writes, and the probe says false for one even when another handle holds it the way
// Go's os.Open does (a folder opened that way blocks an open that asks for DELETE, so a probe that opened folders
// would say true).
func TestADirectoryIsNeverInUse(t *testing.T) {
	dir := t.TempDir()
	if InUse(dir) {
		t.Error("a directory nobody holds is in use")
	}
	held, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if InUse(dir) {
		t.Error("a directory another handle holds is said to be in use: the probe judges files only")
	}
}

// What git could not delete is what the probe asks about: a handle that shares DELETE does not stop a deletion
// (the file goes away when the last handle closes), and a handle that shares nothing does.
func TestOnlyAHandleThatDoesNotShareDeleteIsInUse(t *testing.T) {
	const genericRead = 0x80000000
	for name, tc := range map[string]struct {
		share uint32
		want  bool
	}{
		"shares everything":       {windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE, false},
		"shares read and delete":  {windows.FILE_SHARE_READ | windows.FILE_SHARE_DELETE, false},
		"shares read and write":   {windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE, true}, // what os.Open does
		"shares nothing":          {0, true},
		"shares read alone":       {windows.FILE_SHARE_READ, true},
		"shares write and delete": {windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := newFile(t)
			release := holdWith(t, path, genericRead, tc.share)
			if got := InUse(path); got != tc.want {
				t.Errorf("InUse = %v while the file is held with share %#x, want %v", got, tc.share, tc.want)
			}
			release()
			if InUse(path) {
				t.Error("still in use after the handle was closed")
			}
		})
	}
}

// The probe never asks for a right to the data: a file whose holder denies every other reader (FILE_SHARE_WRITE and
// FILE_SHARE_DELETE, no FILE_SHARE_READ) can still be probed, and is not in use, since the probe asks to read neither
// its data nor to write it. The control shows the scenario would refuse an open that asked for the data.
func TestTheProbeAsksForNoRightToTheData(t *testing.T) {
	path := newFile(t)
	holdWith(t, path, windows.GENERIC_READ, windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)

	if _, err := os.Open(path); err == nil {
		t.Fatal("the control: an open that asks to read the data succeeded, so the holder does not deny readers and the test proves nothing")
	} else if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("the control: opening the data failed with %v, want a sharing violation", err)
	}
	if InUse(path) {
		t.Error("the probe was refused (or said true) by a holder that only denies the reading of the data: it asks for more than DELETE and FILE_READ_ATTRIBUTES")
	}
}

// The two words the guard of the Windows file layer folds are the ones the build uses: DELETE and
// FILE_READ_ATTRIBUTES, nothing else, shared with everyone.
func TestTheProbeOpensWithDeleteAndAttributesAndSharesEverything(t *testing.T) {
	if want := uint32(windows.DELETE | windows.FILE_READ_ATTRIBUTES); probeAccess != want {
		t.Errorf("probeAccess = %#x, want DELETE|FILE_READ_ATTRIBUTES = %#x", probeAccess, want)
	}
	if want := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE); probeShare != want {
		t.Errorf("probeShare = %#x, want all three FILE_SHARE flags = %#x", probeShare, want)
	}
}

// The way the open fails is read from the code, never from a text.
func TestTheOpenOfAHeldFileFailsWithASharingViolation(t *testing.T) {
	path := newFile(t)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	h, err := openForProbe(path, probeAccess)
	if err == nil {
		_ = windows.CloseHandle(h)
		t.Fatal("the open of a held file succeeded")
	}
	var code windows.Errno
	if !errors.As(err, &code) || !SharingViolation(uint32(code)) {
		t.Errorf("the open failed with %v, want ERROR_SHARING_VIOLATION", err)
	}
	// a file nobody holds opens, and the caller closes it
	free := newFile(t)
	h, err = openForProbe(free, probeAccess)
	if err != nil {
		t.Fatalf("a free file does not open: %v", err)
	}
	_ = windows.CloseHandle(h)
}

// A read-only file cannot be opened with the right to delete it and says ERROR_ACCESS_DENIED, which is no proof of a
// lock: it is false. The limit is written here: a file that is read-only AND held is not proven either (the system
// may answer with either code), so the view says the generic sentence for it.
func TestAReadOnlyFileIsNotProvenInUse(t *testing.T) {
	path := newFile(t)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o666) })
	if InUse(path) {
		t.Error("a read-only file nobody holds is said to be in use")
	}
}
