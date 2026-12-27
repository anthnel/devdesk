package gitlock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// lock makes an empty lock file, as git leaves one, creating the directories above it.
func lock(t *testing.T, dir string, rel string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// tree lists every entry under dir with its mode and size, the picture of what a probe must not
// change.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// os.Lstat, not the entry's Info: on Windows that is the parent folder's lazily refreshed copy, which the walk
		// itself moves for a folder it opens (DEVDESK-1066)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, rel+" "+info.Mode().String()+" "+info.ModTime().String())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNoLockIsNoLock(t *testing.T) {
	r := gitrepo.New(t)
	held, ok, err := Probe(context.Background(), r.Root, []string{"refs/heads/main"})
	if err != nil || ok {
		t.Fatalf("Probe = %v, %v, %v on a repository with no lock", held, ok, err)
	}
}

// Each lock a write may meet is found, named by its path below the git directory, and left where it
// was: nothing is deleted, opened or created.
func TestEachLockIsFoundWhereItIs(t *testing.T) {
	for _, tc := range []struct {
		rel  string
		refs []string
	}{
		{"index.lock", nil},
		{"HEAD.lock", nil},
		{"packed-refs.lock", nil},
		{"shallow.lock", nil},
		{"config.lock", nil},
		{"reftable/tables.list.lock", nil},
		{"refs/heads/x.lock", []string{"refs/heads/x"}},
		{"refs/heads/feature/deep.lock", []string{"refs/heads/feature/deep"}},
		{"refs/tags/v1.lock", []string{"refs/tags/v1"}},
	} {
		t.Run(tc.rel, func(t *testing.T) {
			r := gitrepo.New(t)
			p := lock(t, r.GitDir, tc.rel)
			before := tree(t, r.GitDir)
			held, ok, err := Probe(context.Background(), r.Root, tc.refs)
			if err != nil || !ok || held.Rel != tc.rel {
				t.Fatalf("Probe = %+v, %v, %v, want %q", held, ok, err, tc.rel)
			}
			if _, err := os.Lstat(p); err != nil {
				t.Errorf("the lock was removed or touched: %v", err)
			}
			if after := tree(t, r.GitDir); !slices.Equal(before, after) {
				t.Errorf("the probe changed the git directory:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

// A lock on a reference is looked for only when the write is going to move that reference: the
// probe does not walk refs/.
func TestARefLockIsLookedForOnlyWhenAsked(t *testing.T) {
	r := gitrepo.New(t)
	lock(t, r.GitDir, "refs/heads/x.lock")
	if _, ok, err := Probe(context.Background(), r.Root, []string{"refs/heads/y"}); err != nil || ok {
		t.Fatalf("a lock on another reference was reported: %v, %v", ok, err)
	}
	if _, ok, err := Probe(context.Background(), r.Root, nil); err != nil || ok {
		t.Fatalf("a lock on a reference nobody asked about was reported: %v, %v", ok, err)
	}
}

// The probe creates nothing: not the lock, not a directory, whatever it finds.
func TestTheProbeCreatesNothing(t *testing.T) {
	r := gitrepo.New(t)
	before := tree(t, r.GitDir)
	if _, _, err := Probe(context.Background(), r.Root, []string{"refs/heads/never/made"}); err != nil {
		t.Fatal(err)
	}
	if after := tree(t, r.GitDir); !slices.Equal(before, after) {
		t.Errorf("the probe changed the git directory:\nbefore %v\nafter  %v", before, after)
	}
	for _, name := range []string{"index.lock", "HEAD.lock", "refs/heads/never"} {
		if _, err := os.Lstat(filepath.Join(r.GitDir, filepath.FromSlash(name))); err == nil {
			t.Errorf("%s exists after a probe that found nothing", name)
		}
	}
}

// A lock that is not a plain file is a lock, and it is not followed: Lstat, never Stat or Open.
func TestALockThatIsALinkOrADirectoryIsALockAndIsNotFollowed(t *testing.T) {
	skip.OnWindows(t, "creating a symbolic link needs a privilege on Windows")
	t.Run("a dangling link", func(t *testing.T) {
		r := gitrepo.New(t)
		if err := os.Symlink(filepath.Join(r.GitDir, "nowhere"), filepath.Join(r.GitDir, "index.lock")); err != nil {
			t.Fatal(err)
		}
		held, ok, err := Probe(context.Background(), r.Root, nil)
		if err != nil || !ok || held.Rel != "index.lock" {
			t.Fatalf("Probe = %+v, %v, %v", held, ok, err)
		}
	})
	t.Run("a link to a fifo is not opened", func(t *testing.T) {
		r := gitrepo.New(t)
		if err := os.Symlink("/dev/zero", filepath.Join(r.GitDir, "HEAD.lock")); err != nil {
			t.Fatal(err)
		}
		held, ok, err := Probe(context.Background(), r.Root, nil)
		if err != nil || !ok || held.Rel != "HEAD.lock" {
			t.Fatalf("Probe = %+v, %v, %v", held, ok, err)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		r := gitrepo.New(t)
		if err := os.Mkdir(filepath.Join(r.GitDir, "index.lock"), 0o755); err != nil {
			t.Fatal(err)
		}
		held, ok, err := Probe(context.Background(), r.Root, nil)
		if err != nil || !ok || held.Rel != "index.lock" {
			t.Fatalf("Probe = %+v, %v, %v", held, ok, err)
		}
	})
}

// Of two locks the one a write meets first is named, in a fixed order.
func TestTheFirstLockInAFixedOrderIsNamed(t *testing.T) {
	r := gitrepo.New(t)
	lock(t, r.GitDir, "config.lock")
	lock(t, r.GitDir, "HEAD.lock")
	lock(t, r.GitDir, "index.lock")
	held, _, _ := Probe(context.Background(), r.Root, nil)
	if held.Rel != "index.lock" {
		t.Errorf("Rel = %q, want index.lock first", held.Rel)
	}
}

// In a linked work tree the index and HEAD are the work tree's own, in its private directory, and
// the references and the configuration are the repository's.
func TestALinkedWorkTreeHasItsOwnIndexAndSharedReferences(t *testing.T) {
	r := gitrepo.Worktree(t)
	// the lock of the main work tree's index is another repository's business
	lock(t, r.Main.GitDir, "index.lock")
	if _, ok, err := Probe(context.Background(), r.Root, nil); err != nil || ok {
		t.Fatalf("the lock of the main work tree was taken for this one's: %v, %v", ok, err)
	}
	lock(t, r.GitDir, "index.lock")
	held, ok, err := Probe(context.Background(), r.Root, nil)
	if err != nil || !ok || held.Rel != "index.lock" {
		t.Fatalf("Probe = %+v, %v, %v", held, ok, err)
	}
	if err := os.Remove(filepath.Join(r.GitDir, "index.lock")); err != nil {
		t.Fatal(err)
	}
	lock(t, r.Main.GitDir, "refs/heads/feature.lock")
	held, ok, err = Probe(context.Background(), r.Root, []string{"refs/heads/feature"})
	if err != nil || !ok || held.Rel != "refs/heads/feature.lock" {
		t.Fatalf("the lock of a shared reference: %+v, %v, %v", held, ok, err)
	}
}

func TestAReferenceNameNoLockPathCanBeMadeOfIsRefused(t *testing.T) {
	r := gitrepo.New(t)
	for _, ref := range []string{"", "main", "refs/", "refs/heads/../../x", "refs/heads//x", "refs/heads/x/", "refs/heads/x.lock",
		"refs/heads/\x00", `refs\heads\x`, "/refs/heads/x", "refs/./heads/x"} {
		if _, _, err := Probe(context.Background(), r.Root, []string{ref}); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("ref %q: err = %v, want ErrInvalidRef", ref, err)
		}
	}
}

// Not knowing is a refusal: a directory the probe may not search is an error, never "no lock".
func TestADirectoryThatCannotBeSearchedIsNotNoLock(t *testing.T) {
	skip.OnWindows(t, "directory permissions are an access list on Windows")
	if os.Geteuid() == 0 {
		t.Skip("root searches every directory")
	}
	r := gitrepo.New(t)
	dir := filepath.Join(r.GitDir, "refs", "heads")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, ok, err := Probe(context.Background(), r.Root, []string{"refs/heads/x"})
	if ok || !errors.Is(err, ErrUnreadable) {
		t.Fatalf("Probe = %v, %v, want ErrUnreadable", ok, err)
	}
	if strings.Contains(err.Error(), r.Root) {
		t.Errorf("the error names the path: %v", err)
	}
}

func TestACancelledContextIsNotNoLock(t *testing.T) {
	r := gitrepo.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok, err := Probe(ctx, r.Root, nil); ok || err == nil {
		t.Fatalf("Probe = %v, %v on a cancelled context", ok, err)
	}
}

// ── git's own refusal ────────────────────────────────────────────────────────

// gitSays is what the git of this machine printed for a lock it met, measured, not typed.
func gitSays(t *testing.T, r *gitrepo.Repo, rel string, args ...string) string {
	t.Helper()
	p := lock(t, r.GitDir, rel)
	t.Cleanup(func() { _ = os.Remove(p) })
	res := r.Try(args...)
	if res.Err == nil {
		t.Skipf("git %v did not meet the lock %s", args, rel)
	}
	return res.Stderr
}

func TestTheThreeShapesOfGitsRefusalAreRecognized(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("f.txt", "x\n")
	for _, tc := range []struct {
		name string
		rel  string
		args []string
	}{
		{"alone", "index.lock", []string{"add", "--", "f.txt"}},
		{"after cannot lock ref", "refs/heads/x.lock", []string{"update-ref", "refs/heads/x", "HEAD"}},
		{"after update_ref failed", "HEAD.lock", []string{"update-ref", "HEAD", "HEAD"}},
		{"a packed-refs lock", "packed-refs.lock", []string{"pack-refs", "--all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := gitSays(t, r, tc.rel, tc.args...)
			held, ok := InText(context.Background(), r.Root, text)
			if !ok || held.Rel != tc.rel {
				t.Fatalf("InText = %+v, %v for %q, want %q", held, ok, text, tc.rel)
			}
		})
	}
}

// The lock of the configuration file (GG-30): `git branch --set-upstream-to` that meets .git/config.lock says
// `error: could not lock config file .git/config: File exists` (measured on git 2.47.3, exit 1, nothing written), a
// shape of its own that does not say `Unable to create`. The lock is the file's name and `.lock`, below the git directory.
func TestTheLockOfTheConfigurationFileIsRecognized(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "--no-track", "feat", "HEAD")
	r.Git("update-ref", "refs/remotes/origin/feat", "HEAD")
	r.Git("config", "remote.origin.url", "/nonexistent/origin.git")
	r.Git("config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	text := gitSays(t, r, "config.lock", "branch", "--set-upstream-to=refs/remotes/origin/feat", "--end-of-options", "feat")
	if !strings.Contains(text, "could not lock config file") {
		t.Fatalf("git did not say what the test expects: %q", text)
	}
	held, ok := InText(context.Background(), r.Root, text)
	if !ok || held.Rel != "config.lock" {
		t.Fatalf("InText = %+v, %v for %q, want config.lock", held, ok, text)
	}
}

// The shape is read whole and from its start, like the others: a sentence inside another line, another verb, an extra
// word or a path that leaves the git directory is not (or is, and is named by nothing).
func TestTheConfigurationLockShapeIsReadWholeAndNeverKeepsAForeignPath(t *testing.T) {
	r := gitrepo.New(t)
	for _, tc := range []struct {
		name, text string
		ok         bool
		rel        string
	}{
		{"the measured line", "error: could not lock config file .git/config: File exists\nerror: unable to write upstream branch configuration\n", true, "config.lock"},
		{"an absolute path below the git directory", "error: could not lock config file " + r.GitDir + "/config: File exists\n", true, "config.lock"},
		{"a file outside the git directory", "error: could not lock config file /etc/gitconfig: File exists\n", true, ""},
		{"a climb", "error: could not lock config file " + r.GitDir + "/../../etc/x: File exists\n", true, ""},
		{"in the middle of a line", "hook said: error: could not lock config file .git/config: File exists\n", false, ""},
		{"an extra word", "error: could not lock config file .git/config: File exists today\n", false, ""},
		{"another verb", "error: could not write config file .git/config: File exists\n", false, ""},
		{"fatal is not the measured prefix", "fatal: could not lock config file .git/config: File exists\n", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, ok := InText(context.Background(), r.Root, tc.text)
			if ok != tc.ok || held.Rel != tc.rel {
				t.Errorf("InText = %+v, %v for %q, want %q, %v", held, ok, tc.text, tc.rel, tc.ok)
			}
		})
	}
}

func TestTheLockOfALinkedWorkTreeIsNamedBelowItsPrivateDirectory(t *testing.T) {
	r := gitrepo.Worktree(t)
	r.WriteFile("f.txt", "x\n")
	text := gitSays(t, r, "index.lock", "add", "--", "f.txt")
	held, ok := InText(context.Background(), r.Root, text)
	if !ok || held.Rel != "index.lock" {
		t.Fatalf("InText = %+v, %v for %q", held, ok, text)
	}
}

// The path git printed is data: a lock outside the git directory is recognized as a lock and named
// by nothing, and a path that climbs out of it is not kept.
func TestAPathOutsideTheGitDirectoryIsNeverKept(t *testing.T) {
	r := gitrepo.New(t)
	for name, printed := range map[string]string{
		"another directory": "/etc/passwd.lock",
		"a climb":           r.GitDir + "/../../etc/x.lock",
		"a sibling":         r.GitDir + "-evil/index.lock",
		"the directory":     r.GitDir + ".lock",
	} {
		t.Run(name, func(t *testing.T) {
			text := "fatal: Unable to create '" + printed + "': File exists.\n\nAnother git process seems to be running"
			held, ok := InText(context.Background(), r.Root, text)
			if !ok {
				t.Fatal("the sentence was not recognized")
			}
			if held.Rel != "" {
				t.Errorf("Rel = %q: a path outside the git directory was kept", held.Rel)
			}
		})
	}
}

// A folder whose name holds a quote is read to the end of git's sentence, and still has to lie under
// the git directory.
func TestAPathThatHoldsAQuoteIsReadWhole(t *testing.T) {
	r := gitrepo.New(t)
	held, ok := InText(context.Background(), r.Root, "fatal: Unable to create '"+r.GitDir+"/refs/heads/it's.lock': File exists.\n")
	if !ok || held.Rel != "refs/heads/it's.lock" {
		t.Fatalf("InText = %+v, %v", held, ok)
	}
	held, ok = InText(context.Background(), r.Root, "fatal: Unable to create '/etc/it's.lock': File exists.\n")
	if !ok || held.Rel != "" {
		t.Fatalf("a path outside the git directory with a quote: %+v, %v", held, ok)
	}
}

// A relative path, as git prints one when it is not given the absolute git directory, is read
// from the top of the work tree.
func TestARelativePathIsReadFromTheTopOfTheWorkTree(t *testing.T) {
	r := gitrepo.New(t)
	held, ok := InText(context.Background(), r.Root, "fatal: Unable to create '.git/index.lock': File exists.\n")
	if !ok || held.Rel != "index.lock" {
		t.Fatalf("InText = %+v, %v", held, ok)
	}
	held, ok = InText(context.Background(), r.Root, "fatal: Unable to create '../other/.git/index.lock': File exists.\n")
	if !ok || held.Rel != "" {
		t.Fatalf("a relative path out of the repository: %+v, %v", held, ok)
	}
}

// The measured text of git in the language of the machine: the executor runs git with LC_ALL=C, so
// the sentence is English whatever the user's locale and LANGUAGE ask for (gettext reads LANGUAGE
// only outside the C locale).
func TestTheSentenceIsEnglishWhateverTheLanguageOfTheMachine(t *testing.T) {
	t.Setenv("LANGUAGE", "fr")
	t.Setenv("LANG", "fr_FR.UTF-8")
	r := gitrepo.New(t)
	r.WriteFile("f.txt", "x\n")
	lock := lockAt(t, r, "index.lock")
	res, err := gitexec.Run(context.Background(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "add", Paths: []string{"f.txt"}})
	if err == nil {
		t.Fatal("git did not meet the lock")
	}
	held, ok := InText(context.Background(), r.Root, res.Stderr)
	if !ok || held.Rel != "index.lock" {
		t.Fatalf("InText = %+v, %v for %q", held, ok, res.Stderr)
	}
	if !fileExists(lock) {
		t.Error("the lock was removed")
	}
}

func lockAt(t *testing.T, r *gitrepo.Repo, rel string) string {
	t.Helper()
	return lock(t, r.GitDir, rel)
}

func fileExists(p string) bool { _, err := os.Lstat(p); return err == nil }

// A sentence that is not one whole line of git's, or does not begin as git's lines do, is not read: a
// name with a line break cannot add a sentence to the line of another, and a prefix git does not
// print in front of the sentence is not git's.
func TestOnlyTheWholeLinesOfGitsThreeShapesAreRead(t *testing.T) {
	r := gitrepo.New(t)
	gd := r.GitDir
	for name, text := range map[string]string{
		"a break inside a name":       "fatal: cannot lock ref 'refs/heads/x': Unable to create '" + gd + "/refs/heads/a\nb.lock': File exists.\n",
		"text after the sentence":     "fatal: Unable to create '" + gd + "/index.lock': File exists. Remove it.\n",
		"another prefix":              "warning: Unable to create '" + gd + "/index.lock': File exists.\n",
		"no prefix":                   "Unable to create '" + gd + "/index.lock': File exists.\n",
		"a space in front of the ref": "fatal: cannot lock ref 'refs/heads/a b': Unable to create '" + gd + "/index.lock': File exists.\n",
		"the two reversed":            "error: cannot lock ref 'refs/heads/x': could not delete reference refs/heads/x: Unable to create '" + gd + "/index.lock': File exists.\n",
		"another verb":                "error: could not update " + "refs/heads/x: Unable to create '" + gd + "/index.lock': File exists.\n",
	} {
		t.Run(name, func(t *testing.T) {
			if held, ok := InText(context.Background(), r.Root, text); ok {
				t.Errorf("recognized %+v in %q", held, text)
			}
		})
	}
	for name, text := range map[string]string{
		"a lock after an unrelated line":  "error: something else\nfatal: Unable to create '" + gd + "/index.lock': File exists.\n",
		"the delete shape":                "error: could not delete reference refs/heads/y: Unable to create '" + gd + "/packed-refs.lock': File exists.\n",
		"the delete shape of a branch":    "error: could not delete reference refs/heads/lk: cannot lock ref 'refs/heads/lk': Unable to create '" + gd + "/refs/heads/lk.lock': File exists.\n",
		"the update_ref shape with error": "error: cannot lock ref 'HEAD': Unable to create '" + gd + "/HEAD.lock': File exists.\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := InText(context.Background(), r.Root, text); !ok {
				t.Errorf("not recognized: %q", text)
			}
		})
	}
}

// What is not git's refusal is not recognized, and a hostile line cannot pass for it.
func TestTextThatIsNotAnAnchoredRefusalIsNotOne(t *testing.T) {
	r := gitrepo.New(t)
	for name, text := range map[string]string{
		"nothing":             "",
		"another error":       "fatal: not a git repository\n",
		"no lock suffix":      "fatal: Unable to create '" + r.GitDir + "/index': File exists.\n",
		"another cause":       "fatal: Unable to create '" + r.GitDir + "/index.lock': Permission denied.\n",
		"inside a subject":    "[a1b2c3d] fix: Unable to create '" + r.GitDir + "/index.lock': File exists.\n",
		"a hook echoing it":   "remote: Unable to create '" + r.GitDir + "/index.lock': File exists.\n",
		"past the first read": strings.Repeat("x", maxScanned) + "\nfatal: Unable to create '" + r.GitDir + "/index.lock': File exists.\n",
	} {
		t.Run(name, func(t *testing.T) {
			if held, ok := InText(context.Background(), r.Root, text); ok {
				t.Errorf("recognized %+v in %q", held, text)
			}
		})
	}
}

// A repository the check refuses still says the lock was recognized: what is not known is only
// where it is.
func TestARepositoryThatCannotBeCheckedStillRecognizesTheSentence(t *testing.T) {
	dir := gitrepo.NotARepository(t)
	held, ok := InText(context.Background(), dir, "fatal: Unable to create '/x/.git/index.lock': File exists.\n")
	if !ok || held.Rel != "" {
		t.Fatalf("InText = %+v, %v", held, ok)
	}
}
