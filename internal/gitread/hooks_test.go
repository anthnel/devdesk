package gitread

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-24b: the hooks of a push the repository has are looked for by name, in the directory git would take
// them from, and nothing of them is opened, read or run.

const hookText = "#!/bin/sh\nexit 0\n"

// onLinux makes the probe run as it does where a push exists, whatever the machine of the test is.
func onLinux(t *testing.T) {
	t.Helper()
	old := hooksGOOS
	hooksGOOS = "linux"
	t.Cleanup(func() { hooksGOOS = old })
}

func TestReadStateSeesTheHooksOfAPushByTheirNames(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	for name, tc := range map[string]struct {
		hooks []string
		want  PushHooks
	}{
		"none":                         {nil, PushHooks{}},
		"pre-push":                     {[]string{HookPrePush}, PushHooks{PrePush: true}},
		"reference-transaction":        {[]string{HookReferenceTransaction}, PushHooks{ReferenceTransaction: true}},
		"both":                         {[]string{HookPrePush, HookReferenceTransaction}, PushHooks{PrePush: true, ReferenceTransaction: true}},
		"a hook a push does not start": {[]string{"post-commit", "pre-push.sample"}, PushHooks{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			for _, h := range tc.hooks {
				r.WriteHook(h, hookText)
			}
			got, err := ReadState(t.Context(), r.Root)
			if err != nil || got.Hooks != tc.want {
				t.Errorf("hooks = %+v (%v), want %+v", got.Hooks, err, tc.want)
			}
		})
	}
}

// The executor replaces core.hooksPath on its own command line, so what is in force in the process says
// nothing about the hooks: the value that counts is the last one of a scope that is not the command line's.
func TestTheHooksOfCoreHooksPathAreTheOnesLookedFor(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPrePush, hookText) // in the default directory: not the one git would use now
	dir := filepath.Join(r.Root, ".githooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("core.hooksPath", ".githooks") // relative: from the top of the work tree
	got, err := ReadState(t.Context(), r.Root)
	if err != nil || got.Hooks.Any() {
		t.Fatalf("hooks = %+v (%v): the default directory is not the one core.hooksPath names", got.Hooks, err)
	}
	if err := os.WriteFile(filepath.Join(dir, HookReferenceTransaction), []byte(hookText), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = ReadState(t.Context(), r.Root)
	if err != nil || got.Hooks != (PushHooks{ReferenceTransaction: true}) {
		t.Errorf("hooks = %+v (%v), want the reference-transaction of .githooks", got.Hooks, err)
	}
	// an absolute path
	r.SetConfig("core.hooksPath", dir)
	got, err = ReadState(t.Context(), r.Root)
	if err != nil || got.Hooks != (PushHooks{ReferenceTransaction: true}) {
		t.Errorf("an absolute path: hooks = %+v (%v)", got.Hooks, err)
	}
}

func TestTheHooksOfALinkedWorktreeAreTheCommonOnes(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	w := gitrepo.Worktree(t)
	w.Main.WriteHook(HookPrePush, hookText)
	got, err := ReadState(t.Context(), w.Root)
	if err != nil || got.Hooks != (PushHooks{PrePush: true}) {
		t.Errorf("hooks = %+v (%v), want the pre-push of the common git directory", got.Hooks, err)
	}
}

func TestABareRepositoryHasNoHooksOfAPushToSay(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.Bare(t)
	r.WriteHook(HookPrePush, hookText)
	if got, err := ReadState(t.Context(), r.Root); err != nil || got.Hooks.Any() {
		t.Errorf("hooks = %+v (%v)", got.Hooks, err)
	}
}

// What counts as a hook: a regular file git would run, a link followed as git follows it; never a file
// with no execute bit, a folder or a link to nothing. Nothing is opened (a FIFO is judged, not read).
func TestOnlyAFileGitWouldRunIsAHook(t *testing.T) {
	skip.OnWindows(t, "the execute bit and the links are POSIX")
	dir := t.TempDir()
	roots := []string{dir}
	write := func(name string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(hookText), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(dir, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("pre-push", 0o755)
	write("target", 0o755)
	write("not-executable", 0o644)
	if err := os.Symlink("target", filepath.Join(dir, "reference-transaction")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "a-folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nothing", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"pre-push": true, "reference-transaction": true, // a link to an executable file
		"not-executable": false, "a-folder": false, "dangling": false, "missing": false,
	} {
		if got := hookExists(dir, name, roots); got != want {
			t.Errorf("hookExists(%q) = %v, want %v", name, got, want)
		}
	}
}

// The probe is made only where a push exists.
func TestNothingIsProbedWhereNoPushExists(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	r := gitrepo.New(t)
	r.WriteHook(HookPrePush, hookText)
	calls := countStats(t)
	for _, goos := range []string{"windows", "darwin", "freebsd"} {
		old := hooksGOOS
		hooksGOOS = goos
		got, err := ReadState(t.Context(), r.Root)
		hooksGOOS = old
		if err != nil || got.Hooks.Any() {
			t.Errorf("%s: hooks = %+v (%v)", goos, got.Hooks, err)
		}
	}
	if *calls != 0 {
		t.Errorf("the file system was asked %d times where no push exists", *calls)
	}
}

// countStats counts the calls the probe makes on the file system.
func countStats(t *testing.T) *int {
	t.Helper()
	n := 0
	oldL, oldR := lstatHook, readlinkHook
	lstatHook = func(p string) (os.FileInfo, error) { n++; return os.Lstat(p) }
	readlinkHook = func(p string) (string, error) { n++; return os.Readlink(p) }
	t.Cleanup(func() { lstatHook, readlinkHook = oldL, oldR })
	return &n
}

// core.hooksPath is the repository's own text with no audit: a network or device path, a place outside the
// work tree, the common git directory and the home, and a link that leads out are never asked of the file
// system (a share would be connected to, an automount mounted, a stale mount would block the opening).
func TestAHooksPathThatLeavesTheTrustedRootsIsNeverStatted(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	outside := t.TempDir() // a real hooks folder with a real hook, in no trusted root
	if err := os.WriteFile(filepath.Join(outside, HookPrePush), []byte(hookText), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"a UNC path":          `\\fileserver\share\hooks`,
		"a device path":       `\\?\C:\hooks`,
		"a device namespace":  `\\.\pipe\x`,
		"two slashes":         "//fileserver/share/hooks",
		"a place outside":     outside,
		"a parent of the top": "../../../../../../../../../../" + strings.TrimPrefix(outside, "/"),
		"an automount":        "/net/fileserver/hooks",
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			r.SetConfig("core.hooksPath", path)
			calls := countStats(t)
			got, err := ReadState(t.Context(), r.Root)
			if err != nil || got.Hooks.Any() {
				t.Errorf("hooks = %+v (%v)", got.Hooks, err)
			}
			if *calls != 0 {
				t.Errorf("the file system was asked %d times about %q", *calls, path)
			}
		})
	}
	t.Run("a link that leads out of the roots", func(t *testing.T) {
		r := gitrepo.New(t)
		dir := filepath.Join(r.Root, ".githooks")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, HookPrePush), filepath.Join(dir, HookPrePush)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(r.Root, "linked-hooks")); err != nil {
			t.Fatal(err)
		}
		for _, hp := range []string{".githooks", "linked-hooks"} {
			r.SetConfig("core.hooksPath", hp)
			if got, err := ReadState(t.Context(), r.Root); err != nil || got.Hooks.Any() {
				t.Errorf("%s: hooks = %+v (%v), a link that leaves the roots was followed", hp, got.Hooks, err)
			}
		}
	})
	t.Run("the home is trusted", func(t *testing.T) {
		r := gitrepo.New(t)
		if err := os.MkdirAll(filepath.Join(home, "hooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "hooks", HookPrePush), []byte(hookText), 0o755); err != nil {
			t.Fatal(err)
		}
		r.SetConfig("core.hooksPath", "~/hooks")
		if got, err := ReadState(t.Context(), r.Root); err != nil || got.Hooks != (PushHooks{PrePush: true}) {
			t.Errorf("hooks = %+v (%v), want the pre-push of ~/hooks", got.Hooks, err)
		}
	})
}

// A key with no value says nothing of where the hooks are: no hook is asserted, and an earlier value is not
// kept (the later entry wins, as it does for git); the command line's own value, which the executor writes,
// is never the one that counts.
func TestACoreHooksPathWithNoValueIsUnknown(t *testing.T) {
	entry := func(scope, key, value string) string { return scope + "\x00" + key + "\n" + value + "\x00" }
	valueless := func(scope, key string) string { return scope + "\x00" + key + "\x00" }
	for name, tc := range map[string]struct {
		out  string
		want hooksSetting
		path string
	}{
		"a value":                    {entry("local", "core.hookspath", ".githooks"), hooksSet, ".githooks"},
		"none":                       {"", hooksDefault, ""},
		"the command line only":      {entry("command", "core.hookspath", "/tmp/empty"), hooksDefault, ""},
		"a value then the command":   {entry("local", "core.hookspath", "a") + entry("command", "core.hookspath", "/tmp/empty"), hooksSet, "a"},
		"no value":                   {valueless("local", "core.hookspath"), hooksUnknown, ""},
		"a value then no value":      {entry("global", "core.hookspath", "a") + valueless("local", "core.hookspath"), hooksUnknown, ""},
		"no value then a value":      {valueless("global", "core.hookspath") + entry("local", "core.hookspath", "b"), hooksSet, "b"},
		"no value, then the command": {valueless("local", "core.hookspath") + entry("command", "core.hookspath", "/tmp/empty"), hooksUnknown, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseStateConfig(tc.out)
			if err != nil || got.hooks != tc.want || got.hooksPath != tc.path {
				t.Errorf("parseStateConfig = %+v (%v), want %v %q", got, err, tc.want, tc.path)
			}
		})
	}
	// and an unknown setting asserts no hook and asks nothing of the file system
	onLinux(t)
	calls := countStats(t)
	if got := probePushHooks(t.TempDir(), ".git", "", hooksUnknown); got.Any() || *calls != 0 {
		t.Errorf("probe of an unknown setting: %+v, %d calls", got, *calls)
	}
}

func TestTheDirectoryOfTheHooksIsResolvedTheWayGitDoes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	top := filepath.Join(t.TempDir(), "work")
	for name, tc := range map[string]struct {
		commonDir, path string
		set             bool
		want            string
		ok              bool
	}{
		"the default, relative common dir": {".git", "", false, filepath.Join(top, ".git", "hooks"), true},
		"the default, absolute common dir": {"/x/.git", "", false, filepath.FromSlash("/x/.git/hooks"), true},
		"no common dir":                    {"", "", false, "", false},
		"a relative path":                  {".git", "tools/hooks", true, filepath.Join(top, "tools", "hooks"), true},
		"an absolute path":                 {".git", "/opt/hooks", true, filepath.FromSlash("/opt/hooks"), true},
		"the home":                         {".git", "~/hooks", true, filepath.Join(home, "hooks"), true},
		"another user's home":              {".git", "~bob/hooks", true, "", false},
		"an empty value":                   {".git", "", true, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.HasPrefix(tc.path, "/") || strings.HasPrefix(tc.commonDir, "/") {
				skip.OnWindows(t, "POSIX paths")
			}
			got, ok := hooksDirectory(top, tc.commonDir, tc.path, tc.set)
			if got != tc.want || ok != tc.ok {
				t.Errorf("hooksDirectory = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// The root of the file system is never a trusted root: `HOME=/` or a repository at `/` would trust every
// path, an automounted one included. Nothing is asked of the file system for a path under it.
func TestTheRootOfTheFileSystemIsNeverTrusted(t *testing.T) {
	skip.OnWindows(t, "POSIX paths")
	onLinux(t)
	t.Setenv("HOME", "/")
	t.Setenv("USERPROFILE", "/")
	if roots := trustedRoots("/", "/"); len(roots) != 0 {
		t.Errorf("trustedRoots(/, /) = %v, want none", roots)
	}
	if roots := trustedRoots("/work/repo", ".git"); !slices.Equal(roots, []string{"/work/repo", "/work/repo/.git"}) {
		t.Errorf("trustedRoots = %v, want the work tree and its git directory (the home is /)", roots)
	}
	r := gitrepo.New(t)
	for _, path := range []string{"/net/fileserver/share", "/proc/self/root/etc", "/etc", "/"} {
		r.SetConfig("core.hooksPath", path)
		calls := countStats(t)
		got, err := ReadState(t.Context(), r.Root)
		if err != nil || got.Hooks.Any() || *calls != 0 {
			t.Errorf("%s: hooks %+v (%v), %d file system calls", path, got.Hooks, err, *calls)
		}
	}
}

// A call that never returns (a dead hard mount) does not stop ReadState: the hooks are unknown after the
// delay, and the calls stuck are bounded, so a mount that never answers holds a few goroutines and no more.
func TestAProbeThatNeverReturnsDoesNotBlockTheRead(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPrePush, hookText)

	release := make(chan struct{})
	oldL, oldT, oldMax := lstatHook, hooksProbeTimeout, maxStuckProbes
	lstatHook = func(p string) (os.FileInfo, error) { <-release; return os.Lstat(p) }
	hooksProbeTimeout, maxStuckProbes = 20*time.Millisecond, 2
	t.Cleanup(func() {
		close(release) // the stuck calls end; none outlives the test
		deadline := time.Now().Add(5 * time.Second)
		for probesInFlight.Load() != 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		lstatHook, hooksProbeTimeout, maxStuckProbes = oldL, oldT, oldMax
		if n := probesInFlight.Load(); n != 0 {
			t.Errorf("%d probes still run after the stuck calls ended", n)
		}
	})

	for i := range 4 { // more reads than the bound: the first two time out, the others answer at once
		start := time.Now()
		got, err := ReadState(t.Context(), r.Root)
		if err != nil || got.Hooks.Any() {
			t.Fatalf("read %d: hooks %+v (%v), want none known", i, got.Hooks, err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Fatalf("read %d took %v", i, took)
		}
	}
	if n := probesInFlight.Load(); n > 2 {
		t.Errorf("%d probes in flight, the bound is 2", n)
	}
}
