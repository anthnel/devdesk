package gitread

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// DEVDESK-1067: a folder git cannot open while it reads the work tree is left out of the status with an exit of 0 and
// one warning line on the standard error. On Windows with core.longpaths=false that is a path over the limit
// (`Filename too long`); on Linux a folder with no read right gives the same line (`Permission denied`), which is
// how the mechanism is tested here.

// unreadableDir makes a folder with a file in it that this user cannot list, and skips when the user can list it
// all the same (root).
func unreadableDir(t *testing.T, r *gitrepo.Repo, rel string) {
	t.Helper()
	skip.OnWindows(t, "a folder with no read right is POSIX; the Windows case is a path over the limit (stage_windows_test.go)")
	r.WriteFile(rel+"/inside.txt", "x\n")
	dir := r.Path(rel)
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this user can list a folder with no read right (root): git would read it")
	}
}

func TestAFolderGitCannotOpenMakesTheStatusNotWhole(t *testing.T) {
	for _, mode := range []UntrackedMode{UntrackedNormal, UntrackedAll} {
		t.Run(mode.option(), func(t *testing.T) {
			r := gitrepo.New(t)
			r.WriteFile("ok.txt", "ok\n")
			unreadableDir(t, r, "sub/deep")
			st := readStatus(t, r, StatusRequest{Untracked: mode})
			if _, ok := byPath(st)["ok.txt"]; !ok {
				t.Errorf("ok.txt is not in the status: %+v", st.Files)
			}
			for _, f := range st.Files {
				if strings.HasPrefix(f.Path, "sub/") {
					t.Errorf("git listed %q although it could not open sub/deep: the scenario is not the one of the bug", f.Path)
				}
			}
			if !slices.Equal(st.Unreadable, []string{"sub/deep/"}) || st.UnreadableTotal != 1 {
				t.Errorf("unreadable = %q (total %d), want [sub/deep/] (1)", st.Unreadable, st.UnreadableTotal)
			}
			if st.Whole() {
				t.Error("a status with a folder git could not open says it is whole")
			}
		})
	}
}

// With core.untrackedCache=true, the user's own `git status` that ran while the folder was unreadable records it in the
// index as holding nothing; a status that trusts that cache neither opens the folder again nor warns, and the folder is
// gone from the list in silence. The read turns the cache off (the Read profile's core.untrackedCache=false) and writes
// no index, so the user's cache is left as it was.
func TestTheUntrackedCacheDoesNotHideAFolderGitCannotOpen(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("core.untrackedCache", "true")
	r.WriteFile("ok.txt", "ok\n")
	unreadableDir(t, r, "sub/deep")
	// the cache trusts a folder only when it was not changed in the same second as the index: put the work tree in the past
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{"ok.txt", "sub", "sub/deep", "."} {
		if err := os.Chtimes(r.Path(p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		_ = r.Try("status", "--porcelain") // the user's status, which writes the cache into the index
	}
	control := r.Try("status", "--porcelain", "--untracked-files=normal")
	if strings.Contains(control.Stderr, "could not open directory") {
		t.Fatalf("control: the cached status still warns (%q): the scenario of the cache is not reproduced", control.Stderr)
	}
	index := filepath.Join(r.Root, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	st := readStatus(t, r, StatusRequest{})
	if !slices.Equal(st.Unreadable, []string{"sub/deep/"}) || st.Whole() {
		t.Errorf("unreadable = %q, whole %v: the cache hid the folder git cannot open", st.Unreadable, st.Whole())
	}
	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the read changed the index (err %v)", err)
	}
}

func TestAStatusWhoseStandardErrorWasCutIsNotWhole(t *testing.T) {
	st := Status{StderrCut: true}
	if st.Whole() {
		t.Error("a status whose standard error was cut says it is whole: a warning may be in the part that was dropped")
	}
}

func TestAnOrdinaryStatusIsWholeAndNamesNoUnreadableFolder(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("ok.txt", "ok\n")
	st := readStatus(t, r, StatusRequest{Untracked: UntrackedAll})
	if len(st.Unreadable) != 0 || st.UnreadableTotal != 0 || !st.Whole() {
		t.Errorf("unreadable = %q (total %d), whole %v", st.Unreadable, st.UnreadableTotal, st.Whole())
	}
}

func TestUnreadableFoldersReadsGitsLinesOnly(t *testing.T) {
	var many strings.Builder
	for i := range MaxUnreadable + 3 {
		many.WriteString("warning: could not open directory 'd" + strconv.Itoa(i) + "/': Permission denied\n")
	}
	for _, c := range []struct {
		name   string
		stderr string
		paths  []string
		total  int
	}{
		{"none", "", nil, 0},
		{"another warning", "warning: in the working copy of 'f.txt', LF will be replaced by CRLF\n", nil, 0},
		{"windows long path", "warning: could not open directory 'a/b/c/': Filename too long\r\n", []string{"a/b/c/"}, 1},
		{"no newline at the end", "warning: could not open directory 'x/': Permission denied", []string{"x/"}, 1},
		{"a name that holds the separator", "warning: could not open directory 'we': ird/': Permission denied\n", []string{"we': ird/"}, 1},
		{"a line with no separator is counted, not named", "warning: could not open directory 'cut\n", nil, 1},
		{"an empty path is counted, not named", "warning: could not open directory '': Permission denied\n", nil, 1},
		{"indented is not git's line", "  warning: could not open directory 'x/': Permission denied\n", nil, 0},
		{"a hostile name is kept raw", "warning: could not open directory 'e\x1b[31m/': Permission denied\n", []string{"e\x1b[31m/"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			paths, total := unreadableFolders(c.stderr)
			if !slices.Equal(paths, c.paths) || total != c.total {
				t.Errorf("got %q (%d), want %q (%d)", paths, total, c.paths, c.total)
			}
		})
	}
	paths, total := unreadableFolders(many.String())
	if len(paths) != MaxUnreadable || total != MaxUnreadable+3 || paths[0] != "d0/" {
		t.Errorf("past the cap: %d paths (first %q), total %d", len(paths), paths[0], total)
	}
}
