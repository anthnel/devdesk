//go:build windows

package gitread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// DEVDESK-1059: the stamp of Windows carries the file identifier and the change time, read through a handle opened for
// the attributes alone. These run in the job `Git (windows-latest, packages)` only (git-platforms.yml, D252).

func stampOfPath(t *testing.T, path string) stamp {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := statPath(path, fi)
	if err != nil {
		t.Fatalf("statPath(%s): %v", path, err)
	}
	return s
}

func TestTheWindowsStampHasTheFileIdentifierAndTheChangeTime(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, dir} { // a folder too: a status lists one
		s := stampOfPath(t, p)
		if s.Dev == 0 || s.Ino == 0 || s.CtimeNs == 0 || s.MtimeNs == 0 {
			t.Errorf("%s: stamp %+v, want a volume, a file index, a change time and a last write", p, s)
		}
	}
	fi, _ := os.Lstat(file)
	if s := stampOfPath(t, file); s.Size != fi.Size() || s.MtimeNs != fi.ModTime().UnixNano() {
		t.Errorf("stamp %+v: the size and the mtime of the handle are not those of lstat (%d, %d)", s, fi.Size(), fi.ModTime().UnixNano())
	}
}

// Chtimes puts the mtime back; the change time is the system's and moves all the same.
func TestTheWindowsChangeTimeMovesUnderARestoredMtime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("aaaa\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Lstat(file)
	before := stampOfPath(t, file)
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(file, []byte("zzzz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	after := stampOfPath(t, file)
	if after.MtimeNs != before.MtimeNs || after.Size != before.Size {
		t.Fatalf("control: the mtime and the size must be back (%+v then %+v)", before, after)
	}
	if after.CtimeNs == before.CtimeNs {
		t.Errorf("the change time did not move: %+v", after)
	}
}

// A replacement by a rename is another file: its index differs even with the same bytes and dates.
func TestTheWindowsFileIndexChangesOnAReplacement(t *testing.T) {
	dir := t.TempDir()
	file, other := filepath.Join(dir, "f.txt"), filepath.Join(dir, "f.new")
	for _, p := range []string{file, other} {
		if err := os.WriteFile(p, []byte("same\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := stampOfPath(t, file)
	if err := os.Rename(other, file); err != nil {
		t.Fatal(err)
	}
	if after := stampOfPath(t, file); after.Ino == before.Ino {
		t.Errorf("the file index did not change on a replacement: %+v then %+v", before, after)
	}
}

// The stamp never holds a file: an open by another program with no sharing at all still lets the stamp be taken or makes
// it fail, and the other program's handle is never refused because of a stamp (the handle of the stamp is closed before
// statPath returns). What the system does with an attribute-only open against a handle that shares nothing is logged.
func TestTheWindowsStampHoldsNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Lstat(file)
	name, _ := windows.UTF16PtrFromString(file)
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, serr := statPath(file, fi)
	t.Logf("PROBE devdesk-1059: stamp under an exclusive handle: %+v, %v", s, serr)
	if serr == nil && (s.Ino == 0 || s.CtimeNs == 0) {
		t.Errorf("a stamp with no identifier or no change time came back without an error: %+v", s)
	}
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	// after a stamp, an exclusive open, a rename and a deletion still succeed
	_ = stampOfPath(t, file)
	h, err = windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("an exclusive open after a stamp failed: %v", err)
	}
	_ = windows.CloseHandle(h)
	moved := file + ".moved"
	if err := os.Rename(file, moved); err != nil {
		t.Fatalf("a rename after a stamp failed: %v", err)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatalf("a deletion after a stamp failed: %v", err)
	}
}

// Only a file or a folder that is not there is Missing: a share that went away is an error, never two equal stamps.
func TestOnlyANotFoundIsMissingOnWindows(t *testing.T) {
	for code, want := range map[windows.Errno]bool{
		windows.ERROR_FILE_NOT_FOUND: true, windows.ERROR_PATH_NOT_FOUND: true,
		windows.ERROR_BAD_NETPATH: false, windows.ERROR_BAD_NET_NAME: false, windows.ERROR_ACCESS_DENIED: false,
	} {
		if got := missingErr(&os.PathError{Op: "open", Path: "x", Err: code}); got != want {
			t.Errorf("missingErr(%d) = %v, want %v", code, got, want)
		}
	}
}

func TestTheExtendedFormOfAPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\repo\a.txt`:        `\\?\C:\repo\a.txt`,
		`C:/repo/./b/../a.txt`: `\\?\C:\repo\a.txt`,
		`\\server\share\a.txt`: `\\?\UNC\server\share\a.txt`,
		`\\?\C:\repo\a.txt`:    `\\?\C:\repo\a.txt`,
		`\\.\pipe\x`:           `\\.\pipe\x`,
		`relative\a.txt`:       `relative\a.txt`,
		`//?/C:/repo/a.txt`:    `\\?\C:\repo\a.txt`,
		`//server/share/a.txt`: `\\?\UNC\server\share\a.txt`,
	} {
		if got := fsPath(in); got != want {
			t.Errorf("fsPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// A path past 260 characters and a file called like a device are stamped as files of the work tree.
func TestALongPathAndADeviceNameAreStampedAsFiles(t *testing.T) {
	top := t.TempDir()
	deep := strings.Repeat("d", 60)
	long := filepath.Join(deep, deep, deep, deep, deep, "f.txt")
	if len(filepath.Join(top, long)) <= 260 {
		t.Fatalf("the path is %d characters, not past 260", len(filepath.Join(top, long)))
	}
	for _, rel := range []string{long, "NUL", "CON", "COM1"} {
		full := fsPath(filepath.Join(top, rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o644); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}
	got, ok := StampPaths(top, []string{filepath.ToSlash(long), "NUL", "CON", "COM1"})
	if !ok {
		t.Fatalf("StampPaths = %+v, false", got)
	}
	for p, s := range got {
		if s.Missing || s.Ino == 0 || s.CtimeNs == 0 || s.Size != 2 {
			t.Errorf("%s: stamp %+v, want the stamp of a file of 2 bytes", p, s)
		}
	}
}
