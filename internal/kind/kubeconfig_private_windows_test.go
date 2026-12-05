//go:build windows

package kind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87d (DEVDESK-984): the native half of the private creation. These tests run only in the job
// `Test (Windows)`; nothing here was run when they were written, which is why every rule they
// assert is also held in the pure tests of acl_private_test.go. They read what the system reports
// through the production readers (openObject, readFacts), which hold no right to data.

// longTempDir is t.TempDir() spelled with long names. The temporary directory of a runner can be
// reached by an 8.3 name (`RUNNER~1`), while the final path of an opened object is always spelled
// long, so finalPathMatches would refuse the very path the test passed: a false red that says nothing
// about the code. Nothing in the production code changes for it.
func longTempDir(t *testing.T) string {
	t.Helper()
	short := t.TempDir()
	in, err := windows.UTF16PtrFromString(short)
	if err != nil {
		t.Fatal(err)
	}
	n, err := windows.GetLongPathName(in, nil, 0)
	if err != nil || n == 0 {
		t.Fatalf("GetLongPathName of the temporary directory: %v", err)
	}
	buf := make([]uint16, n)
	if n, err = windows.GetLongPathName(in, &buf[0], uint32(len(buf))); err != nil || int(n) >= len(buf)+1 {
		t.Fatalf("GetLongPathName of the temporary directory: %v", err)
	}
	return windows.UTF16ToString(buf[:n])
}

// factsOf reads the security facts of an object by handle.
func factsOf(t *testing.T, path string, directory bool) securityFacts {
	t.Helper()
	h, err := openObject(path, accessJudge, shareJudge, directory)
	if err != nil {
		t.Fatalf("open %s: %v", filepath.Base(path), err)
	}
	defer closeHandle(h)
	f, _, err := readFacts(h)
	if err != nil {
		t.Fatalf("read the facts of %s: %v", filepath.Base(path), err)
	}
	return f
}

func userTrust(t *testing.T) trust {
	t.Helper()
	tr, err := currentTrust()
	if err != nil {
		t.Skipf("the token of this process cannot be used (%v): the test needs a user account", err)
	}
	return tr
}

// writeFile writes a file of the test (a test file reads and writes freely: the guard N-W1 reads
// non-test files only).
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheWindowsLayerDeclaresThePrivateCreation(t *testing.T) {
	if !windowsPrivateCreation {
		t.Error("windowsPrivateCreation is false: Create would still refuse before the tool")
	}
	if !privateCreationDelivered() {
		t.Error("privateCreationDelivered() is false on Windows")
	}
}

// A file that inherits what its directory gives (what the tool leaves) comes out with a protected
// DACL that names the user, SYSTEM and Administrators, read back through the handle that wrote it.
func TestSecureCreatedProtectsTheDACLByHandle(t *testing.T) {
	tr := userTrust(t)
	path := filepath.Join(longTempDir(t), "devdesk-dev.yaml")
	const content = "apiVersion: v1\nkind: Config\n"
	writeFile(t, path, content)
	before := factsOf(t, path, false)
	if before.Protected {
		t.Skip("the temporary directory does not pass its access list on: the precondition (an inherited DACL) does not hold")
	}

	if err := secureCreated(path); err != nil {
		t.Fatalf("secureCreated = %v, want nil", err)
	}

	after := factsOf(t, path, false)
	if !after.Protected || !after.DACLPresent {
		t.Errorf("Protected = %v, DACLPresent = %v after secureCreated, want both true", after.Protected, after.DACLPresent)
	}
	got := principals(after.ACEs)
	want := []sid{tr.User, sidSystem, sidAdministrators}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("principals = %v, want exactly the user, SYSTEM and Administrators", got)
	}
	for _, e := range after.ACEs {
		if !e.Allow || !e.Known || e.InheritOnly || e.Mask&fileAllAccess != fileAllAccess {
			t.Errorf("entry %+v: want an allow entry for FullControl that applies to the file", e)
		}
	}
	if ok, reason := judgeSecuredFile(after, tr); !ok {
		t.Errorf("judgeSecuredFile refused what secureCreated made: %q", reason)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != content {
		t.Errorf("the content changed or cannot be read: (%q, %v)", got, err)
	}
}

// A file that is already private is left private: the second call is a no-op in effect.
func TestSecureCreatedTwiceChangesNothing(t *testing.T) {
	tr := userTrust(t)
	path := filepath.Join(longTempDir(t), "devdesk-dev.yaml")
	writeFile(t, path, "x")
	for range 2 {
		if err := secureCreated(path); err != nil {
			t.Fatalf("secureCreated = %v", err)
		}
	}
	if ok, reason := judgeSecuredFile(factsOf(t, path, false), tr); !ok {
		t.Errorf("after two calls: %q", reason)
	}
}

// Nothing there: the tool said done and wrote nothing, which is ClassUnknown, not the class of an
// unsafe file.
func TestSecureCreatedOfAnAbsentFileIsUnknown(t *testing.T) {
	err := secureCreated(filepath.Join(longTempDir(t), "devdesk-dev.yaml"))
	var classified *cluster.Error
	if !errors.As(err, &classified) || classified.Class != cluster.ClassUnknown {
		t.Errorf("secureCreated of an absent file = %v, want a *cluster.Error of ClassUnknown", err)
	}
}

// What is not the one private regular file of the user is refused and nothing is changed.
func TestSecureCreatedRefusesWhatIsNotAPlainFile(t *testing.T) {
	dir := longTempDir(t)
	for _, tc := range []struct {
		name  string
		make  func(t *testing.T) string
		isDir bool
	}{
		{"a directory", func(t *testing.T) string {
			p := filepath.Join(dir, "d")
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
			return p
		}, true},
		{"a symbolic link", func(t *testing.T) string {
			target := filepath.Join(dir, "target")
			writeFile(t, target, "x")
			p := filepath.Join(dir, "link")
			if err := os.Symlink(target, p); err != nil {
				t.Skipf("no symbolic link without the privilege: %v", err)
			}
			return p
		}, false},
		{"a file with two names", func(t *testing.T) string {
			first := filepath.Join(dir, "first")
			writeFile(t, first, "x")
			p := filepath.Join(dir, "second")
			if err := os.Link(first, p); err != nil {
				t.Skipf("no hard link here: %v", err)
			}
			return p
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.make(t)
			before := factsOf(t, p, tc.isDir)

			err := secureCreated(p)

			var classified *cluster.Error
			if !errors.As(err, &classified) || classified.Class != cluster.ClassKubeconfigUnsafe {
				t.Fatalf("secureCreated = %v, want a *cluster.Error of ClassKubeconfigUnsafe", err)
			}
			after := factsOf(t, p, tc.isDir)
			if after.Protected != before.Protected || !slices.Equal(after.ACEs, before.ACEs) {
				t.Errorf("the access list of the object changed: %+v -> %+v", before, after)
			}
		})
	}
}

// The log of a refusal holds no path, no SID, no name: the cause is the fixed object category, then
// a fixed reason (refusalCause).
func TestSecureCreatedLogsNoSIDOrPath(t *testing.T) {
	dir := longTempDir(t)
	err := secureCreated(dir)
	var classified *cluster.Error
	if !errors.As(err, &classified) {
		t.Fatalf("secureCreated of a directory = %v, want a *cluster.Error", err)
	}
	object, reason := splitRefusalCause(t, classified.Cause())
	if object != objectFile || reason != reasonNotRegular {
		t.Errorf("cause %q, want the object %q and the reason %q", classified.Cause(), objectFile, reasonNotRegular)
	}
	if strings.Contains(cluster.LogText(err), dir) {
		t.Error("the log holds the path of the object")
	}
	assertNeutral(t, err)
}

// The directory comes out private at once: its descriptor is the one DevDesk gave, protected, three
// entries that reach what is created inside, and a file made in it carries the three principals only,
// before secureCreated has run.
func TestCreatePrivateDirIsAtomicallyPrivate(t *testing.T) {
	tr := userTrust(t)
	dir := filepath.Join(longTempDir(t), ".kube")

	if err := createPrivateDir(dir); err != nil {
		t.Fatalf("createPrivateDir = %v, want nil", err)
	}

	f := factsOf(t, dir, true)
	if !f.Protected {
		t.Error("the directory inherits the profile's access list: it must be created protected")
	}
	if ok, reason := judgeKubeDir(f, tr); !ok {
		t.Errorf("judgeKubeDir refused the directory DevDesk made: %q", reason)
	}
	got := principals(f.ACEs)
	want := []sid{tr.User, sidSystem, sidAdministrators}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("principals = %v, want exactly the user, SYSTEM and Administrators", got)
	}
	inner := filepath.Join(dir, "devdesk-dev.yaml")
	writeFile(t, inner, "x")
	file := factsOf(t, inner, false)
	for _, e := range file.ACEs {
		if !tr.Trusted.Has(e.SID) {
			t.Errorf("a file made in the new directory carries an entry for %v: the directory leaks what the tool writes before it is secured", e.SID)
		}
	}
}

// A directory that exists is not made again and not changed: the creation is refused as taken.
func TestCreatePrivateDirOnAnExistingDirectoryChangesNothing(t *testing.T) {
	dir := longTempDir(t)
	before := factsOf(t, dir, true)

	err := createPrivateDir(dir)

	if err == nil || !errors.Is(err, fs.ErrExist) {
		t.Errorf("createPrivateDir of an existing directory = %v, want an error that is fs.ErrExist", err)
	}
	after := factsOf(t, dir, true)
	if after.Protected != before.Protected || !slices.Equal(after.ACEs, before.ACEs) {
		t.Error("the access list of an existing directory changed")
	}
}
