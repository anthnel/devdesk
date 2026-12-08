package fileinuse

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GG-26c (DEVDESK-928): `InUse(path)` is the one proof the git view accepts that a file is held by another program.
// Git for Windows says `Invalid argument` for a file another handle holds open (measured, git 2.56.1.windows.1), the
// same words it can say for other failures, so a sentence that says "in use by another process" needs a proof of its
// own. The proof is the system's: opening the file with the right to delete it, sharing everything, fails with
// ERROR_SHARING_VIOLATION while another handle holds it without FILE_SHARE_DELETE. Anything else (the open worked,
// another error, no Windows) proves nothing and is false.
//
// The contract the tests below hold, in the names the code must have:
//
//	package fileinuse                                  // internal/fileinuse, a leaf: it imports nothing of this module
//	const ErrorSharingViolation uint32 = 32            // ERROR_SHARING_VIOLATION
//	func SharingViolation(code uint32) bool            // pure and untagged: the Win32 code the open failed with, is it the proof?
//	func InUse(path string) bool                       // untagged; true only on Windows and only on that proof
//
// and, in fileinuse_windows.go (guard N-W1 reads it):
//
//	const probeAccess uint32 = 0x00010000 | 0x0080     // DELETE | FILE_READ_ATTRIBUTES, a literal the guard can fold
//	const probeShare = FILE_SHARE_READ|WRITE|DELETE     // 7
//	func openForProbe(path string, access uint32) (windows.Handle, error) // the one raw open; `access` is its parameter

// The decision on the code of the failure of the open is pure, so Linux holds it.
func TestOnlyASharingViolationProvesAFileIsInUse(t *testing.T) {
	if ErrorSharingViolation != 32 {
		t.Fatalf("ErrorSharingViolation = %d, ERROR_SHARING_VIOLATION is 32", ErrorSharingViolation)
	}
	for code, want := range map[uint32]bool{
		32:         true, // ERROR_SHARING_VIOLATION: another handle holds the file without FILE_SHARE_DELETE
		0:          false,
		1:          false,
		2:          false, // ERROR_FILE_NOT_FOUND
		3:          false, // ERROR_PATH_NOT_FOUND
		5:          false, // ERROR_ACCESS_DENIED: a permission, a read-only file, a directory: not a proof of a lock
		19:         false, // ERROR_WRITE_PROTECT
		31:         false, // ERROR_GEN_FAILURE
		33:         false, // ERROR_LOCK_VIOLATION is a byte-range lock, not the sharing of the file
		80:         false, // ERROR_FILE_EXISTS
		87:         false, // ERROR_INVALID_PARAMETER: what git printed, EINVAL, is no proof either
		123:        false, // ERROR_INVALID_NAME
		183:        false,
		206:        false, // ERROR_FILENAME_EXCED_RANGE
		995:        false,
		1224:       false, // ERROR_USER_MAPPED_FILE
		32 + 256:   false,
		0xFFFFFFFF: false,
		1 << 31:    false,
	} {
		if got := SharingViolation(code); got != want {
			t.Errorf("SharingViolation(%d) = %v, want %v", code, got, want)
		}
	}
}

// Whatever the input, the answer is a plain false for what cannot be opened as a file: no panic, no wait.
func TestAnInputThatIsNoFileIsNeverInUse(t *testing.T) {
	dir := t.TempDir()
	for name, path := range map[string]string{
		"empty":        "",
		"a nul byte":   "a\x00b",
		"absent":       filepath.Join(dir, "absent.txt"),
		"a directory":  dir,
		"under a file": filepath.Join(dir, "f", "g"),
	} {
		if name == "under a file" {
			if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if InUse(path) {
			t.Errorf("%s: %q is said to be in use", name, path)
		}
	}
}

// The package is a leaf of the module: it is a probe and has no use for anything of DevDesk, and the guard that reads
// it (N-W1) reads the whole of it.
func TestFileinuseIsALeafOfTheModule(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		seen++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path := strings.Trim(imp.Path.Value, `"`); strings.HasPrefix(path, "github.com/anthnel/devdesk") {
				t.Errorf("%s imports %s: the probe is a leaf", name, path)
			}
		}
	}
	if seen < 3 {
		t.Errorf("%d non-test files read; the package is fileinuse.go, fileinuse_other.go and fileinuse_windows.go", seen)
	}
}

// The three files exist under the names the guard and the build tags rely on.
func TestFileinuseHasItsThreeFiles(t *testing.T) {
	for _, name := range []string{"fileinuse.go", "fileinuse_other.go", "fileinuse_windows.go"} {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
