package gitread

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-33a (DEVDESK-935, D243): the view lets the hooks of the repository run, names them before the commit and reads them
// again right before git starts. What it compares is a fingerprint, `CommitHooks.Print`, made of `lstat` data only: the
// probe still opens no hook. The contract the tests hold, for the code to be written against (`hooks.go`, `state.go`):
//
//	CommitHooks.NotExecutable [6]bool          // a regular file with no execute bit, indexed as commitFileHooks (git starts
//	                                           // post-index-change, pre-commit, prepare-commit-msg, commit-msg,
//	                                           // reference-transaction, post-commit); git skips it with a hint, it is no hook
//	func (h CommitHooks) NotExecutableNames() []string // the names, in that order; nil when none
//	CommitHooks.Print [32]byte                 // SHA-256, never zero once a repository was probed (a probe that could not
//	                                           // conclude, Unknown, may leave it as it likes); equal on two reads of the same
//	                                           // state; it covers, for each of the six hooks, its state, its resolved path and
//	                                           // the stamp of the final file (device, inode, mode, size, mtime, ctime), then the
//	                                           // raw core.hooksPath and its scope, then the values of every
//	                                           // hook.<name>.command and hook.<name>.event (hashed, never kept)
//	type stamp struct{ Dev, Ino, Mode uint64; Size, MtimeNs, CtimeNs int64 }
//	var hookStamp func(os.FileInfo) stamp      // the seam: the stamp of a hook file; the tests change one field
//	stateConfig.hooksScope string              // the scope (system, global, local, worktree) of the core.hooksPath in force
//
// Q2 b: a core.hooksPath whose value in force comes from the user's own files (scope system or global) is a root the probe
// trusts for the hooks directory, except a network or device path, `~user/`, an empty value and the root of the file
// system; a value of the repository (scope local or worktree) outside the roots stays Unknown.

func printOf(t *testing.T, r *gitrepo.Repo) CommitHooks {
	t.Helper()
	return commitHooksOf(t, r)
}

func hookFile(t *testing.T, r *gitrepo.Repo, name string) string {
	t.Helper()
	return filepath.Join(r.GitDir, "hooks", name)
}

func writeHookMode(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // the umask does not apply to a chmod
		t.Fatal(err)
	}
}

// pause lets the clock of the file system move: ctime is the one date a program cannot set.
func pause() { time.Sleep(25 * time.Millisecond) }

func TestTheFingerprintOfARepositoryThatWasNotChangedIsTheSameOnTwoReads(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	for name, setup := range map[string]func(r *gitrepo.Repo){
		"no hook":    func(r *gitrepo.Repo) {},
		"two hooks":  func(r *gitrepo.Repo) { r.WriteHook(HookPreCommit, hookText); r.WriteHook(HookCommitMsg, hookText) },
		"a not exec": func(r *gitrepo.Repo) { writeHookMode(t, hookFile(t, r, HookPostCommit), hookText, 0o644) },
		"a configured": func(r *gitrepo.Repo) {
			r.SetConfig("hook.lint.command", "true")
			r.AddConfig("hook.lint.event", "pre-commit")
		},
		"a hooks path": func(r *gitrepo.Repo) {
			writeHookMode(t, filepath.Join(r.Root, ".githooks", HookPreCommit), hookText, 0o755)
			r.SetConfig("core.hooksPath", ".githooks")
		},
		"a link": func(r *gitrepo.Repo) { linkedHook(t, r, HookPreCommit, "real-a") },
		"all six files": func(r *gitrepo.Repo) {
			for _, h := range commitHookNames {
				r.WriteHook(h, hookText)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			setup(r)
			first, second := printOf(t, r), printOf(t, r)
			if first.Print == ([32]byte{}) {
				t.Fatalf("the fingerprint is zero: nothing was computed (%+v)", first)
			}
			if first.Print != second.Print {
				t.Errorf("two reads of the same state gave two fingerprints: %x and %x", first.Print, second.Print)
			}
			viaCheck, err := ReadCommitHooks(t.Context(), r.Root)
			if err != nil || viaCheck.Print != first.Print {
				t.Errorf("ReadCommitHooks (the read right before git) says %x (%v), ReadState says %x", viaCheck.Print, err, first.Print)
			}
		})
	}
}

func linkedHook(t *testing.T, r *gitrepo.Repo, name, target string) {
	t.Helper()
	dir := filepath.Join(r.GitDir, "hooks")
	for _, real := range []string{"real-a", "real-b"} {
		writeHookMode(t, filepath.Join(dir, real), hookText, 0o755)
	}
	link := filepath.Join(dir, name)
	_ = os.Remove(link)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// What git would run is what the fingerprint holds: anything that changes the file git would start, or where it looks, or
// the hooks of the configuration, changes it. Each row starts from a repository that has a pre-commit hook.
func TestTheFingerprintChangesWhenWhatGitWouldRunChanges(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	const same = "#!/bin/sh\nexit 0\n"
	const other = "#!/bin/sh\nexit 1\n" // the same length
	for name, tc := range map[string]struct {
		setup  func(t *testing.T, r *gitrepo.Repo)
		mutate func(t *testing.T, r *gitrepo.Repo)
	}{
		"a hook is added": {nil, func(t *testing.T, r *gitrepo.Repo) { r.WriteHook(HookCommitMsg, hookText) }},
		"the hook is removed": {nil, func(t *testing.T, r *gitrepo.Repo) {
			if err := os.Remove(hookFile(t, r, HookPreCommit)); err != nil {
				t.Fatal(err)
			}
		}},
		"a file with no execute bit is made executable": {
			func(t *testing.T, r *gitrepo.Repo) { writeHookMode(t, hookFile(t, r, HookCommitMsg), same, 0o644) },
			func(t *testing.T, r *gitrepo.Repo) {
				if err := os.Chmod(hookFile(t, r, HookCommitMsg), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		"the hook is rewritten with the same size and the same mtime": {nil, func(t *testing.T, r *gitrepo.Repo) {
			path := hookFile(t, r, HookPreCommit)
			old, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			pause()
			if err := os.WriteFile(path, []byte(other), 0o755); err != nil { // the same inode, the same size
				t.Fatal(err)
			}
			if err := os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
				t.Fatal(err)
			}
			if now, _ := os.Stat(path); now.Size() != old.Size() || !now.ModTime().Equal(old.ModTime()) {
				t.Fatalf("control: size and mtime must be equal for the test to mean anything (%d %v -> %d %v)", old.Size(), old.ModTime(), now.Size(), now.ModTime())
			}
		}},
		"the hook is replaced by a rename with the same size and the same mtime": {nil, func(t *testing.T, r *gitrepo.Repo) {
			path := hookFile(t, r, HookPreCommit)
			old, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			tmp := path + ".new"
			writeHookMode(t, tmp, other, 0o755)
			if err := os.Chtimes(tmp, old.ModTime(), old.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, path); err != nil {
				t.Fatal(err)
			}
			if now, _ := os.Stat(path); now.Size() != old.Size() || !now.ModTime().Equal(old.ModTime()) {
				t.Fatalf("control: size and mtime must be equal for the test to mean anything")
			}
		}},
		"a link to a hook is pointed at another one with the same content": {
			func(t *testing.T, r *gitrepo.Repo) {
				if err := os.Remove(hookFile(t, r, HookPreCommit)); err != nil {
					t.Fatal(err)
				}
				linkedHook(t, r, HookPreCommit, "real-a")
			},
			func(t *testing.T, r *gitrepo.Repo) { linkedHook(t, r, HookPreCommit, "real-b") },
		},
		"core.hooksPath is spelled another way for the same folder": {
			func(t *testing.T, r *gitrepo.Repo) {
				writeHookMode(t, filepath.Join(r.Root, ".githooks", HookPreCommit), hookText, 0o755)
				r.SetConfig("core.hooksPath", ".githooks")
			},
			func(t *testing.T, r *gitrepo.Repo) {
				r.SetConfig("core.hooksPath", filepath.Join(r.Root, ".githooks")) // the folder, the files and the stamps are the same
			},
		},
		"core.hooksPath is pointed at another folder": {
			func(t *testing.T, r *gitrepo.Repo) {
				writeHookMode(t, filepath.Join(r.Root, ".githooks", HookPreCommit), hookText, 0o755)
				r.SetConfig("core.hooksPath", ".githooks")
			},
			func(t *testing.T, r *gitrepo.Repo) {
				writeHookMode(t, filepath.Join(r.Root, ".other", HookPreCommit), hookText, 0o755)
				r.SetConfig("core.hooksPath", ".other")
			},
		},
		"the command of a configured hook changes": {
			func(t *testing.T, r *gitrepo.Repo) {
				r.SetConfig("hook.lint.command", "true")
				r.AddConfig("hook.lint.event", "pre-commit")
			},
			func(t *testing.T, r *gitrepo.Repo) { r.SetConfig("hook.lint.command", "false") },
		},
		"the event of a configured hook changes": {
			func(t *testing.T, r *gitrepo.Repo) {
				r.SetConfig("hook.lint.command", "true")
				r.SetConfig("hook.lint.event", "pre-commit")
			},
			func(t *testing.T, r *gitrepo.Repo) { r.SetConfig("hook.lint.event", "commit-msg") },
		},
		"a configured hook is added": {nil, func(t *testing.T, r *gitrepo.Repo) {
			r.SetConfig("hook.lint.command", "true")
			r.AddConfig("hook.lint.event", "pre-commit")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			r.WriteHook(HookPreCommit, same)
			if tc.setup != nil {
				tc.setup(t, r)
			}
			before := printOf(t, r)
			if before.Print == ([32]byte{}) {
				t.Fatalf("the fingerprint is zero: nothing was computed")
			}
			pause()
			tc.mutate(t, r)
			if after := printOf(t, r); after.Print == before.Print {
				t.Errorf("the fingerprint did not change (%+v then %+v)", before, after)
			}
		})
	}
}

// The scope of core.hooksPath is in the fingerprint: the same value written by the repository is not the same value
// written by the user (the first is audited and refused outside the repository, the second is the user's choice).
func TestTheFingerprintKnowsWhoSetCoreHooksPath(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	r := gitrepo.New(t)
	writeHookMode(t, filepath.Join(r.Root, ".githooks", HookPreCommit), hookText, 0o755)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\thooksPath = .githooks\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	byUser := printOf(t, r)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("core.hooksPath", ".githooks")
	byRepo := printOf(t, r)
	if !sameHooks(byUser, byRepo) || !byUser.PreCommit {
		t.Fatalf("control: both read the same hook (%+v and %+v)", byUser, byRepo)
	}
	if byUser.Print == ([32]byte{}) || byUser.Print == byRepo.Print {
		t.Errorf("the fingerprint ignores the scope of core.hooksPath (%x and %x)", byUser.Print, byRepo.Print)
	}
}

// Every datum of the stamp is in the fingerprint: the test changes one field at a time through the seam.
func TestEveryFieldOfTheStampIsInTheFingerprint(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPreCommit, hookText)
	base := printOf(t, r)
	if base.Print == ([32]byte{}) {
		t.Fatal("the fingerprint is zero: nothing was computed")
	}
	orig := hookStamp
	t.Cleanup(func() { hookStamp = orig })
	for name, bump := range map[string]func(s *stamp){
		"device": func(s *stamp) { s.Dev++ }, "inode": func(s *stamp) { s.Ino++ }, "mode": func(s *stamp) { s.Mode++ },
		"size": func(s *stamp) { s.Size++ }, "mtime": func(s *stamp) { s.MtimeNs++ }, "ctime": func(s *stamp) { s.CtimeNs++ },
	} {
		t.Run(name, func(t *testing.T) {
			hookStamp = func(fi os.FileInfo) stamp { s := orig(fi); bump(&s); return s }
			if got := printOf(t, r); got.Print == base.Print {
				t.Errorf("the %s of the stamp is not in the fingerprint", name)
			}
		})
	}
	// the fingerprint of the real stamp is the same as before: the seam is a seam, not a mode
	hookStamp = orig
	if got := printOf(t, r); got.Print != base.Print {
		t.Errorf("the fingerprint moved with no change: %x then %x", base.Print, got.Print)
	}
}

// What the file system says of the hook is read with `lstat` of the real file: the data are the file's own, not made up.
func TestTheStampOfAHookIsWhatLstatSays(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPreCommit, hookText)
	var got []stamp
	orig := hookStamp
	t.Cleanup(func() { hookStamp = orig })
	hookStamp = func(fi os.FileInfo) stamp { s := orig(fi); got = append(got, s); return s }
	_ = printOf(t, r)
	info, err := os.Lstat(hookFile(t, r, HookPreCommit))
	if err != nil {
		t.Fatal(err)
	}
	want := lstatStamp(t, info)
	if !slices.Contains(got, want) {
		t.Errorf("the stamps taken are %+v, want one equal to the lstat of the hook: %+v", got, want)
	}
}

// The hooks of the configuration are hashed, never kept: the value of a command is the repository's own text.
func TestTheValueOfAConfiguredHookIsNeverKept(t *testing.T) {
	onLinux(t)
	r := gitrepo.New(t)
	secret := canary.Value
	r.SetConfig("hook.lint.command", "echo "+secret)
	r.AddConfig("hook.lint.event", "pre-commit")
	got := printOf(t, r)
	if text := fmt.Sprintf("%+v %#v", got, got); strings.Contains(text, secret) {
		t.Errorf("the value of hook.lint.command is kept: %s", text)
	}
	if got.Print == ([32]byte{}) {
		t.Error("the fingerprint is zero: the value was not even hashed")
	}
}

// `hook.<name>.command` is read by the same `config --get-regexp` and must not be taken for a key of a partial clone.
func TestAHookCommandIsNotAKeyOfAPartialClone(t *testing.T) {
	onLinux(t)
	r := gitrepo.New(t)
	r.SetConfig("hook.lint.command", "true")
	s, err := ReadState(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if s.Partial {
		t.Error("a hook.<name>.command key made the repository a partial clone")
	}
	c, err := parseStateConfig("local\x00hook.lint.command\ntrue\x00")
	if err != nil || c.partial {
		t.Errorf("parseStateConfig: %+v, %v", c, err)
	}
}

// A hook whose place is a FIFO is not a hook and is never opened: opening a FIFO for reading blocks until a writer
// comes, so a probe that opened it would never answer (the bound of the probe would make the answer Unknown).
func TestTheFingerprintOpensNoHook(t *testing.T) {
	skip.OnWindows(t, "a FIFO is POSIX")
	onLinux(t)
	r := gitrepo.New(t)
	if err := os.MkdirAll(filepath.Join(r.GitDir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(hookFile(t, r, HookPreCommit), 0o755); err != nil {
		t.Skipf("cannot make a FIFO here: %v", err)
	}
	done := make(chan CommitHooks, 1)
	go func() { done <- printOf(t, r) }()
	select {
	case got := <-done:
		if got.Unknown || got.Any() {
			t.Errorf("CommitHooks = %+v, want no hook and the probe concluded (a FIFO is not a file git runs)", got)
		}
		if got.Print == ([32]byte{}) {
			t.Error("the fingerprint is zero: a concluded probe has one")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read did not come back: the fingerprint opened the FIFO")
	}
}

// A file that is there with no execute bit is no hook (git skips it, with a hint) but the view says so.
func TestAHookWithNoExecuteBitIsNotExecutableAndIsNoHook(t *testing.T) {
	skip.OnWindows(t, "the execute bit is POSIX")
	onLinux(t)
	r := gitrepo.New(t)
	writeHookMode(t, hookFile(t, r, HookCommitMsg), hookText, 0o644)
	writeHookMode(t, hookFile(t, r, HookPreCommit), hookText, 0o600)
	r.WriteHook(HookPostCommit, hookText) // a real one next to them
	got := printOf(t, r)
	if want := []string{HookPreCommit, HookCommitMsg}; !slices.Equal(got.NotExecutableNames(), want) {
		t.Errorf("NotExecutableNames = %q, want %q (the order git starts them)", got.NotExecutableNames(), want)
	}
	if !got.NotExecutable[1] || !got.NotExecutable[3] || got.NotExecutable[0] || got.NotExecutable[2] || got.NotExecutable[4] || got.NotExecutable[5] {
		t.Errorf("NotExecutable = %v, want the second (pre-commit) and the fourth (commit-msg) of the order of git", got.NotExecutable)
	}
	if got.PreCommit || got.CommitMsg || !got.PostCommit || got.Count() != 1 || got.First() != HookPostCommit {
		t.Errorf("CommitHooks = %+v: a file with no execute bit is not a hook, the executable one is", got)
	}
	if got.Unknown {
		t.Errorf("CommitHooks = %+v: a file with no execute bit is a proven answer", got)
	}
}

func TestOnlyAFileWithNoExecuteBitIsNotExecutable(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	dir := filepath.Join(r.GitDir, "hooks")
	if err := os.MkdirAll(filepath.Join(dir, HookCommitMsg), 0o755); err != nil { // a folder
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "nothing"), hookFile(t, r, HookPostCommit)); err != nil { // a dangling link
		t.Fatal(err)
	}
	r.WriteHook(HookPreCommit, hookText) // executable
	if got := printOf(t, r); got.NotExecutableNames() != nil || got.NotExecutable != ([6]bool{}) {
		t.Errorf("NotExecutable = %v, %q: a folder, a dangling link and an executable file are not 'not executable'", got.NotExecutable, got.NotExecutableNames())
	}
	// a link to a file with no execute bit is, as git follows it
	writeHookMode(t, filepath.Join(dir, "plain"), hookText, 0o644)
	if err := os.Symlink("plain", hookFile(t, r, HookPrepareCommitMsg)); err != nil {
		t.Fatal(err)
	}
	if got := printOf(t, r); !slices.Equal(got.NotExecutableNames(), []string{HookPrepareCommitMsg}) {
		t.Errorf("NotExecutableNames = %q, want the linked prepare-commit-msg", got.NotExecutableNames())
	}
}

func TestAFileWithNoExecuteBitDoesNotMakeAnyAndAChmodChangesWhatIsSaid(t *testing.T) {
	skip.OnWindows(t, "the execute bit is POSIX")
	onLinux(t)
	r := gitrepo.New(t)
	writeHookMode(t, hookFile(t, r, HookPreCommit), hookText, 0o644)
	if got := printOf(t, r); got.Any() || !slices.Equal(got.NotExecutableNames(), []string{HookPreCommit}) {
		t.Fatalf("CommitHooks = %+v, want no hook and pre-commit not executable", got)
	}
	if err := os.Chmod(hookFile(t, r, HookPreCommit), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := printOf(t, r); !got.Any() || got.NotExecutableNames() != nil {
		t.Errorf("CommitHooks = %+v, want pre-commit now a hook and nothing 'not executable'", got)
	}
}

// Q2 b: a core.hooksPath the user's own files set (global or system) is the user's choice: a company folder outside the
// home is a root the probe trusts for the hooks, and the hooks in it are found and named. The repository's text keeps
// its limits.
func TestACoreHooksPathOfTheUsersOwnFilesOutsideTheRootsIsProbed(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	company := t.TempDir() // in no root: not the work tree, not the git directory, not the home
	writeHookMode(t, filepath.Join(company, HookPreCommit), hookText, 0o755)
	writeHookMode(t, filepath.Join(company, HookCommitMsg), hookText, 0o644)
	userConfig(t, "[core]\n\thooksPath = "+company+"\n")
	r := gitrepo.New(t)
	r.WriteHook(HookPostCommit, hookText) // the default folder is not the one git uses
	got := printOf(t, r)
	if got.Unknown {
		t.Fatalf("CommitHooks = %+v: a value of the user's global file outside the roots must be probed, not refused", got)
	}
	if !sameHooks(got, CommitHooks{PreCommit: true, NotExecutable: [6]bool{3: true}}) {
		t.Errorf("CommitHooks = %+v, want pre-commit found and commit-msg not executable, in the user's folder", got)
	}
	// what the user's folder holds is fingerprinted like any other
	before := got.Print
	pause()
	writeHookMode(t, filepath.Join(company, HookPreCommit), "#!/bin/sh\nexit 1\n", 0o755)
	if after := printOf(t, r); after.Print == before {
		t.Error("the fingerprint did not see the hook of the user's folder change")
	}
}

// (`~user/` in a file of the user is not tested through git: git itself refuses to run when it cannot expand it, so the
// executor answers an error before any probe; the probe's own refusal of it is in commithooks_unknown_test.go.)
func TestACoreHooksPathOfTheUsersFilesIsNotTrustedWhenItCannotBeSeenInFull(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	t.Run("a network path", func(t *testing.T) {
		userConfig(t, "[core]\n\thooksPath = //fileserver/share/hooks\n")
		r := gitrepo.New(t)
		calls := countStats(t)
		if got := printOf(t, r); !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown", got)
		}
		if *calls != 0 {
			t.Errorf("the file system was asked %d times about a network path", *calls)
		}
	})
	t.Run("an empty value", func(t *testing.T) {
		userConfig(t, "[core]\n\thooksPath = \n")
		r := gitrepo.New(t)
		if got := printOf(t, r); !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown", got)
		}
	})
	t.Run("the root of the file system", func(t *testing.T) {
		userConfig(t, "[core]\n\thooksPath = /\n")
		r := gitrepo.New(t)
		calls := countStats(t)
		if got := printOf(t, r); !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown: / is never a root", got)
		}
		if *calls != 0 {
			t.Errorf("the file system was asked %d times about /", *calls)
		}
	})
	t.Run("a hook that is a link out of the user's folder", func(t *testing.T) {
		company, elsewhere := t.TempDir(), t.TempDir()
		writeHookMode(t, filepath.Join(elsewhere, "shared"), hookText, 0o755)
		if err := os.Symlink(filepath.Join(elsewhere, "shared"), filepath.Join(company, HookPreCommit)); err != nil {
			t.Fatal(err)
		}
		userConfig(t, "[core]\n\thooksPath = "+company+"\n")
		r := gitrepo.New(t)
		if got := printOf(t, r); !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown: the link leaves the folder the user named", got)
		}
	})
}

// The value in force is the last one: a value of the repository that follows the user's decides, and a repository's
// folder outside the roots stays refused.
func TestARepositoryValueThatFollowsTheUsersValueStaysUnderTheOldLimits(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	company, other := t.TempDir(), t.TempDir()
	writeHookMode(t, filepath.Join(company, HookPreCommit), hookText, 0o755)
	writeHookMode(t, filepath.Join(other, HookPreCommit), hookText, 0o755)
	userConfig(t, "[core]\n\thooksPath = "+company+"\n")
	r := gitrepo.New(t)
	r.SetConfig("core.hooksPath", other)
	calls := countStats(t)
	if got := printOf(t, r); !got.Unknown {
		t.Errorf("CommitHooks = %+v, want unknown: the repository's own value, outside the roots, decides", got)
	}
	if *calls != 0 {
		t.Errorf("the file system was asked %d times about a place the repository chose", *calls)
	}
}

// The scope of the value in force is kept by the parser; the command line's scope (which the executor writes) says nothing.
func TestTheScopeOfCoreHooksPathIsKept(t *testing.T) {
	for name, tc := range map[string]struct {
		out   string
		path  string
		scope string
	}{
		"system":                  {"system\x00core.hookspath\n/opt/h\x00", "/opt/h", "system"},
		"global":                  {"global\x00core.hookspath\n/opt/h\x00", "/opt/h", "global"},
		"local after global":      {"global\x00core.hookspath\n/opt/h\x00local\x00core.hookspath\n.githooks\x00", ".githooks", "local"},
		"worktree":                {"worktree\x00core.hookspath\n.wt\x00", ".wt", "worktree"},
		"the command line's none": {"global\x00core.hookspath\n/opt/h\x00command\x00core.hookspath\n/empty\x00", "/opt/h", "global"},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := parseStateConfig(tc.out)
			if err != nil || c.hooksPath != tc.path || c.hooksScope != tc.scope {
				t.Errorf("hooksPath = %q scope %q (%v), want %q scope %q", c.hooksPath, c.hooksScope, err, tc.path, tc.scope)
			}
		})
	}
}

// The opening still costs what it cost: the fingerprint is `lstat` and the configuration read ReadState already makes.
func TestTheOpeningStillCostsWhatItCostWithHooksAndTheirConfiguration(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPreCommit, hookText)
	r.WriteHook(HookCommitMsg, hookText)
	writeHookMode(t, hookFile(t, r, HookPostCommit), hookText, 0o644)
	r.SetConfig("hook.lint.command", "true")
	r.AddConfig("hook.lint.event", "pre-commit")
	r.SetConfig("core.hooksPath", ".git/hooks")
	tr := observed(t)
	got, err := ReadState(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	events := tr.all()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	slices.Sort(subs)
	if !slices.Equal(subs, []string{"config", "rev-parse"}) || ProcessCount(events) != 3 {
		t.Errorf("ReadState: commands %q, %d processes, want [config rev-parse] and 3", subs, ProcessCount(events))
	}
	if got.CommitHooks.Print == ([32]byte{}) {
		t.Error("the opening did not bring the fingerprint")
	}
}
