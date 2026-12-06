package gitexec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func TestTheEmptyHooksDirectoryIsARealEmptyDirectory(t *testing.T) {
	d, err := emptyHooksDir()
	if err != nil {
		t.Fatal(err)
	}
	if d == os.DevNull || !filepath.IsAbs(d) {
		t.Errorf("dir = %q: the null device is NUL on Windows and no directory at all", d)
	}
	if entries, err := os.ReadDir(d); err != nil || len(entries) != 0 {
		t.Errorf("%q: %v %v", d, entries, err)
	}
	again, _ := emptyHooksDir()
	if again != d {
		t.Errorf("a second call made %q, the first %q", again, d)
	}
}

// A directory that was removed, or that something wrote a hook into, is not used again.
func TestTheEmptyHooksDirectoryIsMadeAgainWhenItIsNotEmpty(t *testing.T) {
	first, _ := emptyHooksDir()
	if err := os.WriteFile(filepath.Join(first, "pre-commit"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	second, err := emptyHooksDir()
	if err != nil || second == first {
		t.Fatalf("second = %q (%v), the polluted %q must be given up", second, err, first)
	}
	if err := os.RemoveAll(second); err != nil {
		t.Fatal(err)
	}
	third, err := emptyHooksDir()
	if err != nil || third == second {
		t.Fatalf("third = %q (%v), the removed %q must be given up", third, err, second)
	}
	if entries, err := os.ReadDir(third); err != nil || len(entries) != 0 {
		t.Errorf("%q: %v %v", third, entries, err)
	}
	_ = os.RemoveAll(first)
	_ = os.RemoveAll(third)
}

// A directory that was replaced by a link (to a directory that holds hooks, or that
// someone else can write in) or that lost its privacy is not used again.
func TestTheEmptyHooksDirectoryIsNotReusedAfterBeingReplacedOrOpened(t *testing.T) {
	skip.OnWindows(t, "the mode bits and the links of the unix judgement")
	first, _ := emptyHooksDir()
	other := t.TempDir() // empty, a normal directory: only the link makes it unfit
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, first); err != nil {
		t.Fatal(err)
	}
	second, err := emptyHooksDir()
	if err != nil || second == first {
		t.Fatalf("second = %q (%v): a link in the place of the directory was used", second, err)
	}
	_ = os.Remove(first)

	// a private file of ours in the place of the directory is no directory
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	second2, err := emptyHooksDir()
	if err != nil || second2 == second {
		t.Fatalf("second2 = %q (%v): a file in the place of the directory was used", second2, err)
	}
	_ = os.Remove(second)
	second = second2

	if err := os.Chmod(second, 0o777); err != nil {
		t.Fatal(err)
	}
	third, err := emptyHooksDir()
	if err != nil || third == second {
		t.Fatalf("third = %q (%v): a directory others can write in was used", third, err)
	}
	if fi, err := os.Stat(third); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%q: %v %v", third, fi, err)
	}
	_ = os.RemoveAll(second)
	_ = os.RemoveAll(third)
}

// A TMPDIR that is a relative path makes MkdirTemp answer a relative name, which git would resolve
// from the root of the work tree: the directory of hooks and the path of the program of a signature
// format must name the directory made, wherever the work tree is.
func TestAnEmptyHooksDirectoryIsAbsoluteWhateverTMPDIRIs(t *testing.T) {
	skip.OnWindows(t, "TMPDIR is a unix variable")
	emptyHooks.mu.Lock()
	saved := emptyHooks.dir
	emptyHooks.dir = ""
	emptyHooks.mu.Unlock()
	t.Cleanup(func() {
		emptyHooks.mu.Lock()
		emptyHooks.dir = saved
		emptyHooks.mu.Unlock()
	})
	t.Chdir(t.TempDir())
	if err := os.Mkdir("reltmp", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", "reltmp")

	d, err := emptyHooksDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(d) {
		t.Fatalf("the directory is %q: a relative name is resolved from the work tree by git", d)
	}
	if entries, err := os.ReadDir(d); err != nil || len(entries) != 0 {
		t.Errorf("%q: %v %v", d, entries, err)
	}
	cfg, _ := profileConfig(Read, d, nil)
	for _, key := range []string{"core.hooksPath", "gpg.program", "gpg.ssh.program"} {
		if got := lookup(cfg, key); len(got) != 1 || !filepath.IsAbs(got[0]) {
			t.Errorf("%s = %q is not absolute", key, got)
		}
	}
	// and a command run in a repository elsewhere finds the directory empty, not a path of its own work tree
	r := newRepo(t)
	if res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "config", Opts: []string{"--get"}, Revs: []string{"core.hooksPath"}}); err != nil || !filepath.IsAbs(res.Stdout[:len(res.Stdout)-1]) {
		t.Errorf("core.hooksPath = %q (%v)", res.Stdout, err)
	}
}
