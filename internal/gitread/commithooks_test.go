package gitread

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-32 (DEVDESK-933, D242; GG-33a reuses it): the hooks a commit starts the repository has, looked for by name in
// the directory git would take them from, exactly as the hooks of a push are (hooks_test.go): a probe by `stat`
// that opens nothing, reads nothing and starts nothing, so the opening of the view starts no process more. The
// contract the tests hold, for the code to be written against (`internal/gitread/hooks.go`, `state.go`):
//
//	const (HookPreCommit = "pre-commit"; HookPrepareCommitMsg = "prepare-commit-msg"; HookCommitMsg = "commit-msg";
//	       HookPostCommit = "post-commit"; HookPostIndexChange = "post-index-change") // HookReferenceTransaction exists
//	type CommitHooks struct {
//		PreCommit, PrepareCommitMsg, CommitMsg, PostCommit, ReferenceTransaction, PostIndexChange bool
//		Configured      int    // how many hooks the configuration declares for one of those events (git 2.54 or later)
//		FirstConfigured string // the name of the first of them, raw (the repository's own text)
//	}
//	func (h CommitHooks) Any() bool
//	func (h CommitHooks) Count() int    // files found and configured hooks
//	func (h CommitHooks) First() string // the first one in the order git starts them (measured), then FirstConfigured; "" when none
//	RepoState.CommitHooks CommitHooks   // set by ReadState with the same probe as RepoState.Hooks, never for a bare repository
//	func ReadCommitHooks(ctx context.Context, repo string) (CommitHooks, error)
//
// The order git starts the hooks of one commit, measured on git 2.47.3 (docs/measurements/2026-12-12-commit.md):
// post-index-change, pre-commit, prepare-commit-msg, commit-msg, reference-transaction, post-commit. A hook of
// the configuration (`hook.<name>.event`, `hook.<name>.command`) is named after the files. The struct holds no slice,
// so RepoState stays comparable with == (the tests of the view and of this package rely on it). `ReadState` finds the
// configured names with the `config --get-regexp` it already runs (the key pattern is widened, no process is
// added); `ReadCommitHooks` is the same reading for the check right before a commit: one `rev-parse` for the
// directories and one `config`, at most three processes, and the same answer.

// Every hook of a commit, in the order git starts them.
var commitHookNames = []string{HookPostIndexChange, HookPreCommit, HookPrepareCommitMsg, HookCommitMsg, HookReferenceTransaction, HookPostCommit}

func commitHooksOf(t *testing.T, r *gitrepo.Repo) CommitHooks {
	t.Helper()
	s, err := ReadState(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	return s.CommitHooks
}

// sameHooks compares what the probe found, not the fingerprint (Print: GG-33a, tested on its own in
// commithooks_print_test.go).
func sameHooks(a, b CommitHooks) bool {
	a.Print, b.Print = [32]byte{}, [32]byte{}
	return a == b
}

var allSixFiles = CommitHooks{PreCommit: true, PrepareCommitMsg: true, CommitMsg: true, PostCommit: true, ReferenceTransaction: true, PostIndexChange: true}

func TestReadStateSeesTheHooksOfACommitByTheirNames(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	for name, tc := range map[string]struct {
		hooks []string
		want  CommitHooks
	}{
		"none":                           {nil, CommitHooks{}},
		"pre-commit":                     {[]string{HookPreCommit}, CommitHooks{PreCommit: true}},
		"prepare-commit-msg":             {[]string{HookPrepareCommitMsg}, CommitHooks{PrepareCommitMsg: true}},
		"commit-msg":                     {[]string{HookCommitMsg}, CommitHooks{CommitMsg: true}},
		"post-commit":                    {[]string{HookPostCommit}, CommitHooks{PostCommit: true}},
		"reference-transaction":          {[]string{HookReferenceTransaction}, CommitHooks{ReferenceTransaction: true}},
		"post-index-change":              {[]string{HookPostIndexChange}, CommitHooks{PostIndexChange: true}},
		"two":                            {[]string{HookPreCommit, HookCommitMsg}, CommitHooks{PreCommit: true, CommitMsg: true}},
		"all six":                        {commitHookNames, allSixFiles},
		"a hook a commit does not start": {[]string{"pre-push", "pre-rebase", "post-checkout", "pre-merge-commit", "post-merge", "pre-commit.sample"}, CommitHooks{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			for _, h := range tc.hooks {
				r.WriteHook(h, hookText)
			}
			if got := commitHooksOf(t, r); !sameHooks(got, tc.want) {
				t.Errorf("CommitHooks = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// What counts as a hook is what git would run: a regular file with an execute bit; a file with none, a folder and a
// link to nothing are not hooks, as they are not for a push.
func TestOnlyAFileGitWouldRunIsAHookOfACommit(t *testing.T) {
	skip.OnWindows(t, "the execute bit and the links are POSIX")
	onLinux(t)
	r := gitrepo.New(t)
	dir := filepath.Join(r.GitDir, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, HookPreCommit), []byte(hookText), 0o644); err != nil { // no execute bit
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, HookCommitMsg), 0o755); err != nil { // a folder
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "nothing"), filepath.Join(dir, HookPostCommit)); err != nil { // a dangling link
		t.Fatal(err)
	}
	if got := commitHooksOf(t, r); got.Any() {
		t.Errorf("CommitHooks = %+v, want none: a file git would not run is no hook", got)
	}
	// a link to a hook inside the repository is followed as git follows it
	if err := os.WriteFile(filepath.Join(dir, "real-hook"), []byte(hookText), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real-hook", filepath.Join(dir, HookPrepareCommitMsg)); err != nil {
		t.Fatal(err)
	}
	if got := commitHooksOf(t, r); !sameHooks(got, CommitHooks{PrepareCommitMsg: true, NotExecutable: [6]bool{1: true}}) {
		t.Errorf("CommitHooks = %+v, want only the linked prepare-commit-msg (and the file with no execute bit noted, not run)", got)
	}
}

// core.hooksPath is the repository's own text or the user's: the directory git would use, never the one the
// executor puts on its own command line.
func TestTheHooksOfACommitAreLookedForWhereCoreHooksPathSays(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	t.Run("in the repository", func(t *testing.T) {
		r := gitrepo.New(t)
		r.WriteHook(HookPreCommit, hookText) // the default directory: not the one git would use now
		dir := filepath.Join(r.Root, ".githooks")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		r.SetConfig("core.hooksPath", ".githooks") // relative: from the top of the work tree
		if got := commitHooksOf(t, r); got.Any() {
			t.Fatalf("CommitHooks = %+v: the default directory is not the one core.hooksPath names", got)
		}
		if err := os.WriteFile(filepath.Join(dir, HookCommitMsg), []byte(hookText), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := commitHooksOf(t, r); !sameHooks(got, CommitHooks{CommitMsg: true}) {
			t.Errorf("CommitHooks = %+v, want the commit-msg of .githooks", got)
		}
	})
	t.Run("in the global configuration of the user", func(t *testing.T) {
		userConfig(t, "")
		home := os.Getenv("HOME")
		dir := filepath.Join(home, "hooks")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, HookPostCommit), []byte(hookText), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\thooksPath = "+dir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := gitrepo.New(t)
		r.WriteHook(HookPreCommit, hookText)
		if got := commitHooksOf(t, r); !sameHooks(got, CommitHooks{PostCommit: true}) {
			t.Errorf("CommitHooks = %+v, want the post-commit of the user's hooks directory", got)
		}
	})
}

func TestTheHooksOfACommitOfALinkedWorktreeAreTheCommonOnes(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	w := gitrepo.Worktree(t)
	w.Main.WriteHook(HookPreCommit, hookText)
	if got := commitHooksOf(t, w); !sameHooks(got, CommitHooks{PreCommit: true}) {
		t.Errorf("CommitHooks = %+v, want the pre-commit of the common git directory", got)
	}
}

func TestABareRepositoryHasNoHooksOfACommitToSay(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.Bare(t)
	r.WriteHook(HookPreCommit, hookText)
	if got := commitHooksOf(t, r); got.Any() {
		t.Errorf("CommitHooks = %+v", got)
	}
}

// The probe is made where a commit exists (Linux and WSL2: the writes are greyed elsewhere, D211), as for a push.
func TestNoHookOfACommitIsLookedForOffLinux(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	old := hooksGOOS
	hooksGOOS = "windows"
	t.Cleanup(func() { hooksGOOS = old })
	r := gitrepo.New(t)
	r.WriteHook(HookPreCommit, hookText)
	if got := commitHooksOf(t, r); got.Any() {
		t.Errorf("CommitHooks = %+v: nothing is asked of the file system off Linux", got)
	}
}

// core.hooksPath is the repository's own text with no audit: a place outside the roots the probe trusts is never
// asked of the file system for a commit either (the guard of the push, shared).
func TestAHooksPathThatLeavesTheTrustedRootsIsNeverStattedForACommit(t *testing.T) {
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
		"a UNC path":      `\\fileserver\share\hooks`,
		"a place outside": outside,
		"an automount":    "/net/fileserver/hooks",
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			r.SetConfig("core.hooksPath", path)
			calls := countStats(t)
			if got := commitHooksOf(t, r); got.Any() {
				t.Errorf("CommitHooks = %+v, want none", got)
			}
			if *calls != 0 {
				t.Errorf("the file system was asked %d times about %q", *calls, path)
			}
		})
	}
}

func TestFirstNamesTheHookGitStartsFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		h     CommitHooks
		first string
		count int
	}{
		"none":               {CommitHooks{}, "", 0},
		"one":                {CommitHooks{PostCommit: true}, HookPostCommit, 1},
		"pre-commit first":   {CommitHooks{PostCommit: true, CommitMsg: true, PreCommit: true}, HookPreCommit, 3},
		"the index first":    {CommitHooks{PostIndexChange: true, PreCommit: true}, HookPostIndexChange, 2},
		"all six":            {allSixFiles, HookPostIndexChange, 6},
		"a configured one":   {CommitHooks{Configured: 1, FirstConfigured: "mine"}, "mine", 1},
		"files, then config": {CommitHooks{CommitMsg: true, Configured: 2, FirstConfigured: "mine"}, HookCommitMsg, 3},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.h.First(); got != tc.first {
				t.Errorf("First = %q, want %q", got, tc.first)
			}
			if got := tc.h.Count(); got != tc.count {
				t.Errorf("Count = %d, want %d", got, tc.count)
			}
			if got := tc.h.Any(); got != (tc.count > 0) {
				t.Errorf("Any = %v, want %v", got, tc.count > 0)
			}
		})
	}
}

// The hooks of the configuration (git 2.54: `hook.<name>.event` and `hook.<name>.command`) run wherever git runs
// the event they name, whatever core.hooksPath says. An older git ignores both keys, so a hook of the
// configuration is counted only where git would run it. A name is the repository's own text and is kept raw.
func TestAHookOfTheConfigurationCountsFromGit254Only(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	newGit := !gitrepo.GitVersion(t).Less(gitversion.Version{Major: 2, Minor: 54})
	r := gitrepo.New(t)
	r.AddConfig("hook.mine.event", "pre-commit")
	r.SetConfig("hook.mine.command", "true")
	r.AddConfig("hook.my.dotted.event", "commit-msg") // the name of a hook may hold dots
	r.SetConfig("hook.my.dotted.command", "true")
	r.AddConfig("hook.elsewhere.event", "pre-push") // an event a commit does not start
	r.SetConfig("hook.elsewhere.command", "true")
	got := commitHooksOf(t, r)
	if !newGit {
		if got.Any() {
			t.Errorf("CommitHooks = %+v: this git ignores hook.<name>.event, so no hook of the configuration runs", got)
		}
		t.Skip("git older than 2.54: the hooks of the configuration are counted from 2.54 (the rest is asserted)")
	}
	if got.Configured != 2 || got.FirstConfigured != "mine" {
		t.Errorf("Configured = %d, FirstConfigured = %q, want 2 and \"mine\" (the first of the two in the order of the configuration; the hook of another event is not counted)", got.Configured, got.FirstConfigured)
	}
	if got.PreCommit || got.CommitMsg {
		t.Errorf("CommitHooks = %+v: a hook of the configuration is not a file", got)
	}
}

func TestReadCommitHooksSaysWhatReadStateSays(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit")
	onLinux(t)
	r := gitrepo.New(t)
	r.WriteHook(HookPreCommit, hookText)
	r.WriteHook(HookReferenceTransaction, hookText)
	got, err := ReadCommitHooks(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if want := commitHooksOf(t, r); !sameHooks(got, want) || !got.PreCommit || !got.ReferenceTransaction {
		t.Errorf("ReadCommitHooks = %+v, ReadState says %+v", got, want)
	}
	// a hook written after the view opened is seen by the read of the check before the commit
	r.WriteHook(HookCommitMsg, hookText)
	got, err = ReadCommitHooks(t.Context(), r.Root)
	if err != nil || !got.CommitMsg {
		t.Errorf("ReadCommitHooks = %+v (%v): the hook added since is not seen", got, err)
	}
}

func TestReadCommitHooksFailsOnARepositoryThatIsNotOne(t *testing.T) {
	if got, err := ReadCommitHooks(t.Context(), gitrepo.NotARepository(t)); err == nil || got.Any() {
		t.Errorf("ReadCommitHooks = %+v, %v, want an error and nothing", got, err)
	}
}

// ONE rev-parse for the directories and ONE config, whatever the hooks: the probe is a `stat`.
func TestReadCommitHooksCostsTwoCommandsAndAtMostThreeProcesses(t *testing.T) {
	r := gitrepo.New(t)
	// doState runs its two commands together, so the observer is called from two goroutines: the trace locks
	tr := observed(t)
	if _, err := ReadCommitHooks(t.Context(), r.Root); err != nil {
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
	if !slices.Equal(subs, []string{"config", "rev-parse"}) || ProcessCount(events) > 3 {
		t.Errorf("commands %q, %d processes, want [config rev-parse] and at most 3", subs, ProcessCount(events))
	}
}

// The opening of the view costs what it cost: the hooks of a commit are found by the `stat` of the probe and by the
// configuration read ReadState already makes (its key pattern is wider, nothing is added).
func TestTheOpeningStillCostsWhatItCost(t *testing.T) {
	r := gitrepo.New(t)
	// doState runs its two commands together, so the observer is called from two goroutines: the trace locks
	tr := observed(t)
	if _, err := ReadState(t.Context(), r.Root); err != nil {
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
}
