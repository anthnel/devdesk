package gitread

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-32 (DEVDESK-933, D242), the review of the security: the executor lets the hooks of a commit run, so a probe that
// cannot see must not say "no hook". The hooks of a commit are three-valued: present, ABSENT (proven: the directory git
// would use was resolved and probed in full) and unknown (CommitHooks.Unknown). The probe of a push keeps its
// behavior (a push runs none of them, so not seeing one costs nothing).

func unknownOf(t *testing.T, r *gitrepo.Repo) CommitHooks {
	t.Helper()
	got, err := ReadState(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	return got.CommitHooks
}

// The control: a hooks folder that was probed in full and holds nothing, or does not exist, is proof of absence.
func TestAHooksFolderProbedInFullIsProofOfNoHook(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	if got := unknownOf(t, r); got.Unknown || got.Any() {
		t.Errorf("an ordinary repository: %+v, want absent and proven", got)
	}
	r.SetConfig("core.hooksPath", "no-such-folder")
	if got := unknownOf(t, r); got.Unknown || got.Any() {
		t.Errorf("a hooks folder that does not exist: %+v, want absent and proven (git finds none)", got)
	}
}

// (a) a core.hooksPath outside the work tree, the common git directory and the home, (e) a `~user` one, a value git cannot
// resolve: unknown for a commit, and nothing is asked of the file system.
func TestAHooksPathTheProbeCannotSeeIsUnknownForACommit(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, HookPreCommit), []byte(hookText), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"a place outside the roots":      outside,
		"a shared folder of the machine": "/usr/local/share/git-hooks",
		"a UNC path":                     `\\fileserver\share\hooks`,
		"an empty value":                 "",
		"an automount":                   "/net/fileserver/hooks",
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			r.SetConfig("core.hooksPath", path)
			calls := countStats(t)
			got := unknownOf(t, r)
			if !got.Unknown {
				t.Errorf("CommitHooks = %+v, want unknown: the probe could not see the hooks git will run", got)
			}
			if *calls != 0 {
				t.Errorf("the file system was asked %d times about %q", *calls, path)
			}
		})
	}
	t.Run("another user's home", func(t *testing.T) {
		if got := probeHooks(t.TempDir(), ".git", "~bob/hooks", hooksSet).commit; !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown", got)
		}
	})
	t.Run("a key with no value", func(t *testing.T) {
		if got := probeHooks(t.TempDir(), ".git", "", hooksUnknown).commit; !got.Unknown {
			t.Errorf("CommitHooks = %+v, want unknown", got)
		}
	})
}

// (b) a hook that is a link to a target outside the roots: git runs it, the probe does not follow it.
func TestAHookThatIsALinkOutOfTheRootsIsUnknownForACommit(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	outside := t.TempDir()
	target := filepath.Join(outside, "shared-hook")
	if err := os.WriteFile(target, []byte(hookText), 0o755); err != nil {
		t.Fatal(err)
	}
	r := gitrepo.New(t)
	if err := os.MkdirAll(filepath.Join(r.GitDir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(r.GitDir, "hooks", HookPreCommit)); err != nil {
		t.Fatal(err)
	}
	got := unknownOf(t, r)
	if !got.Unknown {
		t.Errorf("CommitHooks = %+v, want unknown", got)
	}
	// the push is as before: nothing is said of what cannot be seen
	if s, err := ReadState(t.Context(), r.Root); err != nil || s.Hooks.Any() {
		t.Errorf("the hooks of a push = %+v (%v), want none", s.Hooks, err)
	}
}

// (c) a probe that takes more than the bound, or too many probes stuck: unknown, never none.
func TestAProbeThatTimesOutIsUnknownForACommit(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	release := make(chan struct{})
	oldL, oldT, oldMax := lstatHook, hooksProbeTimeout, maxStuckProbes
	lstatHook = func(p string) (os.FileInfo, error) { <-release; return os.Lstat(p) }
	hooksProbeTimeout, maxStuckProbes = 20*time.Millisecond, 2
	t.Cleanup(func() {
		close(release)
		deadline := time.Now().Add(5 * time.Second)
		for probesInFlight.Load() != 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		lstatHook, hooksProbeTimeout, maxStuckProbes = oldL, oldT, oldMax
	})
	for i := range 4 { // the first two time out, the others find the bound reached
		if got := unknownOf(t, r); !got.Unknown || got.Any() {
			t.Fatalf("read %d: %+v, want unknown", i, got)
		}
	}
}

// (d) a call that fails otherwise than "it is not there": the hook may be there, so unknown.
func TestAnLstatThatFailsOtherwiseThanNotFoundIsUnknownForACommit(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	oldL := lstatHook
	t.Cleanup(func() { lstatHook = oldL })
	for name, errno := range map[string]error{"permission denied": syscall.EACCES, "i/o error": syscall.EIO, "too many links": syscall.ELOOP} {
		t.Run(name, func(t *testing.T) {
			lstatHook = func(p string) (os.FileInfo, error) { return nil, &os.PathError{Op: "lstat", Path: p, Err: errno} }
			if got := unknownOf(t, r); !got.Unknown {
				t.Errorf("CommitHooks = %+v, want unknown", got)
			}
		})
	}
	// "not found" is proof of absence
	lstatHook = func(p string) (os.FileInfo, error) {
		return nil, &os.PathError{Op: "lstat", Path: p, Err: syscall.ENOENT}
	}
	if got := unknownOf(t, r); got.Unknown || got.Any() {
		t.Errorf("not found: CommitHooks = %+v, want absent and proven", got)
	}
	// and so is a file where the hooks folder should be: nothing can be below a file
	lstatHook = oldL
	r2 := gitrepo.New(t)
	if err := os.RemoveAll(filepath.Join(r2.GitDir, "hooks")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r2.GitDir, "hooks"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := unknownOf(t, r2); got.Unknown || got.Any() {
		t.Errorf("a file for the hooks folder: CommitHooks = %+v, want absent and proven", got)
	}
}

// (f) a `..` that follows a link: the probe resolves it on the text and the system through the link, so it cannot say
// which folder git uses.
func TestADotDotAfterALinkIsUnknownForACommit(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	elsewhere := filepath.Join(r.Root, "deep", "er")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(r.Root, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("lnk/../hooks", filepath.Join(r.Root, "tl")); err != nil {
		t.Fatal(err)
	}
	for name, hp := range map[string]string{
		"in the setting":     "lnk/../hooks",
		"in a link's target": "tl",
		"after a plain name": "deep/../lnk/..",
		"absolute":           r.Root + "/lnk/../hooks", // not Join: it would clean the dots away
	} {
		t.Run(name, func(t *testing.T) {
			r.SetConfig("core.hooksPath", hp)
			if got := unknownOf(t, r); !got.Unknown {
				t.Errorf("CommitHooks = %+v, want unknown", got)
			}
		})
	}
}

// An event the reader does not recognize counts: a hook of the configuration with an event written in another case, a
// name of an event git may have added since, or no event at all, is counted (fail closed), and only an event git is known
// to start for something else than a commit is left out. The scope of the command line is never counted.
func TestAHookOfTheConfigurationWhoseEventCannotBeReadCountsAsOne(t *testing.T) {
	entry := func(scope, key, value string) string { return scope + "\x00" + key + "\n" + value + "\x00" }
	valueless := func(scope, key string) string { return scope + "\x00" + key + "\x00" }
	for name, tc := range map[string]struct {
		out  string
		want []string
	}{
		"a commit event":                {entry("local", "hook.a.event", "pre-commit"), []string{"a"}},
		"another case":                  {entry("local", "hook.a.event", "PRE-COMMIT"), []string{"a"}},
		"an event nobody knows":         {entry("local", "hook.a.event", "post-future-thing"), []string{"a"}},
		"an empty event":                {entry("global", "hook.a.event", ""), []string{"a"}},
		"no value":                      {valueless("local", "hook.a.event"), []string{"a"}},
		"a dotted name":                 {entry("local", "hook.my.dotted.event", "no-such"), []string{"my.dotted"}},
		"an event of a push":            {entry("local", "hook.a.event", "pre-push"), nil},
		"an event of a push, any case":  {entry("local", "hook.a.event", "Pre-Push"), nil},
		"another event git runs":        {entry("local", "hook.a.event", "post-merge"), nil},
		"the command line":              {entry("command", "hook.a.event", "pre-commit"), nil},
		"the command line, no value":    {valueless("command", "hook.a.event"), nil},
		"two events, one of a commit":   {entry("local", "hook.a.event", "pre-push") + entry("local", "hook.a.event", "commit-msg"), []string{"a"}},
		"the same hook twice is one":    {entry("local", "hook.a.event", "pre-commit") + entry("global", "hook.a.event", "bogus"), []string{"a"}},
		"two hooks keep their order":    {entry("local", "hook.b.event", "bogus") + entry("local", "hook.a.event", "pre-commit"), []string{"b", "a"}},
		"an empty name is no hook":      {entry("local", "hook..event", "pre-commit"), nil},
		"a key that only ends in event": {entry("local", "hook.a.preevent", "pre-commit"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseStateConfig(tc.out)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.configured, tc.want) {
				t.Errorf("configured = %q, want %q", got.configured, tc.want)
			}
		})
	}
}
