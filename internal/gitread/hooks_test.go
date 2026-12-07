package gitread

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-24b: the hooks of a push the repository has are looked for by name, in the directory git would take
// them from, and nothing of them is opened, read or run.

const hookText = "#!/bin/sh\nexit 0\n"

func TestReadStateSeesTheHooksOfAPushByTheirNames(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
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
	w := gitrepo.Worktree(t)
	w.Main.WriteHook(HookPrePush, hookText)
	got, err := ReadState(t.Context(), w.Root)
	if err != nil || got.Hooks != (PushHooks{PrePush: true}) {
		t.Errorf("hooks = %+v (%v), want the pre-push of the common git directory", got.Hooks, err)
	}
}

func TestABareRepositoryHasNoHooksOfAPushToSay(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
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
		if got := hookExists(dir, name); got != want {
			t.Errorf("hookExists(%q) = %v, want %v", name, got, want)
		}
	}
	// on Windows no file has an execute bit and git runs a hook by its name
	defer func(g string) { hooksGOOS = g }(hooksGOOS)
	hooksGOOS = "windows"
	if !hookExists(dir, "not-executable") {
		t.Error("on Windows a regular file is a hook whatever its mode")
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
			if filepath.Separator == '\\' && filepath.IsAbs(tc.path) {
				t.Skip("POSIX paths")
			}
			got, ok := hooksDirectory(top, tc.commonDir, tc.path, tc.set)
			if got != tc.want || ok != tc.ok {
				t.Errorf("hooksDirectory = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
