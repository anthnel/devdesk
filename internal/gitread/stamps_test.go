package gitread

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-33a (DEVDESK-935, D243): how many files of the work tree a hook touched is read from the status before and after, and
// from the `lstat` stamps of the paths the status lists (a hook that reformats an already modified file leaves its status
// letters as they were). The contract the tests hold (`stamps.go`):
//
//	type PathStamp struct{ Missing bool; Dev, Ino, Mode uint64; Size, MtimeNs, CtimeNs int64 }
//	var stampPath func(path string) (PathStamp, error) // the `lstat` of ONE absolute path: the seam, nothing else is called on a path
//	func StampPaths(top string, paths []string) (map[string]PathStamp, bool)
//
// paths are relative to top (an absolute path), as the status prints them. The map is keyed by the path as given; a path
// that does not exist is an entry with Missing (a deletion is a change). Only `lstat` is used on Linux and macOS (on
// Windows the path is also opened for its attributes alone, fstat_windows.go): a link is stamped as itself and never
// followed, a FIFO is never opened, nothing is read. A path that is refused (empty, absolute, holding a
// NUL or a `..` component, or reached through a link: a component that is a symbolic link) has no entry and makes the
// second result false, as does a list of more than MaxFiles paths (at most MaxFiles are stamped); the other paths are
// still stamped. A top that is not an absolute path stamps nothing and answers false.

// recordStamps replaces the seam with a recorder that delegates to the real one.
func recordStamps(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	orig := stampPath
	stampPath = func(p string) (PathStamp, error) {
		mu.Lock()
		calls = append(calls, p)
		mu.Unlock()
		return orig(p)
	}
	t.Cleanup(func() { stampPath = orig })
	return &calls
}

func stampsOf(t *testing.T, r *gitrepo.Repo, paths ...string) map[string]PathStamp {
	t.Helper()
	m, ok := StampPaths(r.Root, paths)
	if !ok {
		t.Fatalf("StampPaths(%q) = %v, false", paths, m)
	}
	return m
}

func TestTheStampsOfPathsThatWereNotTouchedAreTheSame(t *testing.T) {
	r := gitrepo.New(t)
	hostile := "a\nb.txt"
	r.WriteFile(hostile, "x\n")
	r.WriteFile("esc\x1b[31m.txt", "x\n")
	paths := []string{"README.md", "src/a.txt", hostile, "esc\x1b[31m.txt", "src"}
	first, second := stampsOf(t, r, paths...), stampsOf(t, r, paths...)
	if len(first) != len(paths) {
		t.Fatalf("%d stamps for %d paths: %v", len(first), len(paths), first)
	}
	for _, p := range paths {
		if first[p].Missing || first[p] == (PathStamp{}) {
			t.Errorf("%q: stamp %+v, want the stamp of a file that is there", p, first[p])
		}
		if first[p] != second[p] {
			t.Errorf("%q: %+v then %+v with nothing touched", p, first[p], second[p])
		}
	}
}

func TestAStampMovesWhenAFileIsTouched(t *testing.T) {
	for name, mutate := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"another content": func(t *testing.T, r *gitrepo.Repo) { r.WriteFile("README.md", "# something else, longer\n") },
		"the same size and the same mtime": func(t *testing.T, r *gitrepo.Repo) {
			old, err := os.Stat(r.Path("README.md"))
			if err != nil {
				t.Fatal(err)
			}
			text, _ := os.ReadFile(r.Path("README.md"))
			other := []byte(strings.Repeat("z", len(text)))
			if err := os.WriteFile(r.Path("README.md"), other, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(r.Path("README.md"), old.ModTime(), old.ModTime()); err != nil {
				t.Fatal(err)
			}
			if now, _ := os.Stat(r.Path("README.md")); now.Size() != old.Size() || !now.ModTime().Equal(old.ModTime()) {
				t.Fatal("control: size and mtime must be equal for the test to mean anything")
			}
		},
		"a chmod": func(t *testing.T, r *gitrepo.Repo) {
			// NTFS has no mode bit: os.Chmod only sets or clears the read-only attribute, and 0o755 leaves the file writable,
			// so there is no change to see. The rewrite under the same size and mtime above is the case Windows holds
			// (DEVDESK-1059).
			skip.OnWindows(t, "os.Chmod only sets or clears the read-only attribute on Windows, and 0o755 leaves the file writable: nothing changes")
			if err := os.Chmod(r.Path("README.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a replacement by a rename": func(t *testing.T, r *gitrepo.Repo) {
			text, _ := os.ReadFile(r.Path("README.md"))
			if err := os.WriteFile(r.Path("README.md.new"), text, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(r.Path("README.md.new"), r.Path("README.md")); err != nil {
				t.Fatal(err)
			}
		},
		"a deletion": func(t *testing.T, r *gitrepo.Repo) {
			if err := os.Remove(r.Path("README.md")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			before := stampsOf(t, r, "README.md", "src/a.txt")
			pause()
			mutate(t, r)
			after := stampsOf(t, r, "README.md", "src/a.txt")
			if after["README.md"] == before["README.md"] {
				t.Errorf("the stamp did not move: %+v", before["README.md"])
			}
			if after["src/a.txt"] != before["src/a.txt"] {
				t.Errorf("the stamp of a file nobody touched moved: %+v then %+v", before["src/a.txt"], after["src/a.txt"])
			}
		})
	}
}

func TestAMissingPathIsAnEntryAndACreationChangesIt(t *testing.T) {
	r := gitrepo.New(t)
	before := stampsOf(t, r, "hook-made.txt")
	if got, ok := before["hook-made.txt"]; !ok || !got.Missing {
		t.Fatalf("stamp of a file that is not there = %+v (present %v), want an entry with Missing", got, ok)
	}
	r.WriteFile("hook-made.txt", "x\n")
	if after := stampsOf(t, r, "hook-made.txt"); after["hook-made.txt"] == before["hook-made.txt"] || after["hook-made.txt"].Missing {
		t.Errorf("the creation of the file did not show: %+v", after["hook-made.txt"])
	}
}

// The paths of a status are the repository's own text: one that could leave the work tree is not stamped at all.
func TestAPathThatCouldLeaveTheWorkTreeIsRefusedAndNeverStamped(t *testing.T) {
	skip.OnWindows(t, "the links and the paths are POSIX")
	r := gitrepo.New(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, r.Path("linkdir")); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"empty":                      "",
		"a parent":                   "../x",
		"a parent in the middle":     "src/../../x",
		"an absolute path":           filepath.Join(outside, "secret"),
		"a NUL":                      "src/a\x00.txt",
		"through a link to a folder": "linkdir/secret",
	} {
		t.Run(name, func(t *testing.T) {
			calls := recordStamps(t)
			got, ok := StampPaths(r.Root, []string{"README.md", p})
			if ok {
				t.Errorf("ok = true for %q, want false: a path was refused", p)
			}
			if _, has := got[p]; has {
				t.Errorf("the refused path %q has a stamp: %+v", p, got[p])
			}
			if _, has := got["README.md"]; !has {
				t.Errorf("the other path was not stamped: %v", got)
			}
			for _, c := range *calls {
				if p != "" && strings.HasSuffix(c, p) && !strings.HasSuffix(c, "README.md") {
					t.Errorf("the file system was asked about the refused path: %q", c)
				}
				if strings.Contains(c, "secret") || strings.Contains(c, "..") {
					t.Errorf("the file system was asked about a place the path leads out to: %q", c)
				}
			}
		})
	}
	t.Run("a top that is not absolute", func(t *testing.T) {
		got, ok := StampPaths("relative/top", []string{"README.md"})
		if ok || len(got) != 0 {
			t.Errorf("StampPaths = %v, %v, want nothing and false", got, ok)
		}
	})
}

// A link is stamped as itself: what it points at is never followed, so a change of the target's content is not a change
// of the link, and a link pointed elsewhere is.
func TestALinkIsStampedAsItselfAndNeverFollowed(t *testing.T) {
	skip.OnWindows(t, "the links are POSIX")
	r := gitrepo.New(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "target")
	if err := os.WriteFile(target, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, r.Path("link")); err != nil {
		t.Fatal(err)
	}
	before := stampsOf(t, r, "link")
	pause()
	if err := os.WriteFile(target, []byte("something else entirely"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := stampsOf(t, r, "link"); after["link"] != before["link"] {
		t.Errorf("the stamp of a link moved with what it points at: %+v then %+v", before["link"], after["link"])
	}
	other := filepath.Join(outside, "other")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pause()
	if err := os.Remove(r.Path("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, r.Path("link")); err != nil {
		t.Fatal(err)
	}
	if after := stampsOf(t, r, "link"); after["link"] == before["link"] {
		t.Errorf("a link pointed elsewhere has the stamp it had: %+v", after["link"])
	}
	// a dangling link is a link, not a missing file
	if err := os.Remove(r.Path("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "nothing"), r.Path("dangling")); err != nil {
		t.Fatal(err)
	}
	if got := stampsOf(t, r, "dangling"); got["dangling"].Missing {
		t.Errorf("a dangling link was stamped as missing: %+v", got["dangling"])
	}
}

// Nothing is opened or read: a FIFO would block an open, a file nobody can read is stamped all the same.
func TestStampingOpensAndReadsNothing(t *testing.T) {
	skip.OnWindows(t, "a FIFO is POSIX")
	r := gitrepo.New(t)
	if err := makeFIFO(r.Path("fifo"), 0o644); err != nil {
		t.Skipf("cannot make a FIFO here: %v", err)
	}
	if err := os.WriteFile(r.Path("unreadable"), []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	done := make(chan map[string]PathStamp, 1)
	go func() { m, _ := StampPaths(r.Root, []string{"fifo", "unreadable"}); done <- m }()
	select {
	case got := <-done:
		for _, p := range []string{"fifo", "unreadable"} {
			if s, ok := got[p]; !ok || s.Missing {
				t.Errorf("%s: %+v (present %v), want the stamp of a file that is there", p, s, ok)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StampPaths did not come back: it opened the FIFO")
	}
}

// The seam is the one system call: `lstat` of the absolute path, once per path, nothing on a path given twice.
func TestStampPathIsTheOnlyCallAndIsMadeOncePerPath(t *testing.T) {
	r := gitrepo.New(t)
	calls := recordStamps(t)
	_, ok := StampPaths(r.Root, []string{"README.md", "src/a.txt", "README.md"})
	if !ok {
		t.Fatal("ok = false")
	}
	want := map[string]bool{r.Path("README.md"): true, r.Path("src", "a.txt"): true}
	if len(*calls) != 2 {
		t.Errorf("stampPath was called %d times (%q), want once per distinct path", len(*calls), *calls)
	}
	for _, c := range *calls {
		if !want[c] {
			t.Errorf("stampPath called with %q, want the absolute path under the top", c)
		}
	}
}

// At most MaxFiles paths are stamped: a status that was cut at its cap is not a reason to stat without end.
func TestStampingIsBoundedByTheCapOfTheStatus(t *testing.T) {
	r := gitrepo.New(t)
	calls := recordStamps(t)
	paths := make([]string, MaxFiles+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("many/f%d", i)
	}
	got, ok := StampPaths(r.Root, paths)
	if ok {
		t.Error("ok = true for more than MaxFiles paths, want false")
	}
	if len(got) > MaxFiles || len(*calls) > MaxFiles {
		t.Errorf("%d stamps and %d calls for %d paths, want at most %d", len(got), len(*calls), len(paths), MaxFiles)
	}
	if len(got) == 0 {
		t.Error("nothing was stamped: the first MaxFiles paths were to be")
	}
	if got, ok := StampPaths(r.Root, paths[:MaxFiles]); !ok || len(got) != MaxFiles {
		t.Errorf("exactly MaxFiles paths: %d stamps, ok %v, want all of them and true", len(got), ok)
	}
}
