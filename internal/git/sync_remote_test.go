package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-22 (DEVDESK-920): the remote a sync fetches, the settings of `git pull` it does not obey, and
// what `ws` and the git view share.

func TestValidRemoteName(t *testing.T) {
	for _, name := range []string{"origin", "upstream", "my-fork", "a/b", "fork.2", "ünï", "x_y", "A1"} {
		if !ValidRemoteName(name) {
			t.Errorf("%q is refused", name)
		}
	}
	for name, why := range map[string]string{
		"":                "empty",
		"-x":              "an option",
		"--upload-pack=x": "an option",
		"/a":              "a leading slash",
		"a/":              "a trailing slash",
		"a//b":            "an empty component",
		"a..b":            "two dots",
		".hidden":         "a leading dot",
		"a/.b":            "a component that starts with a dot",
		"x.lock":          "a lock name",
		"a/x.lock":        "a lock name in a component",
		"trailing.":       "a trailing dot",
		"a b":             "a space",
		"a\tb":            "a tab",
		"a\nb":            "a line feed",
		"a\x00b":          "a NUL",
		"a\x1b[31mb":      "an escape sequence",
		"a\x7fb":          "a DEL",
		"a\u0085b":        "a C1 control",
		"a\u202eb":        "a bidirectional mark",
		"a\u200bb":        "a zero-width space",
		"a:b":             "a colon",
		"evil: connection refused https://u:pw@h": "a sentence with a URL",
		"a~b":      "a tilde",
		"a^b":      "a caret",
		"a?b":      "a question mark",
		"a*b":      "a star",
		"a[b":      "a bracket",
		"a\\b":     "a backslash",
		"a@{b":     "@{",
		"@":        "@ alone",
		"\xff\xfe": "bytes that are not UTF-8",
		strings.Repeat("a", MaxRemoteNameBytes+1): "too long",
	} {
		if ValidRemoteName(name) {
			t.Errorf("%q (%s) is accepted", name, why)
		}
	}
	if !ValidRemoteName(strings.Repeat("a", MaxRemoteNameBytes)) {
		t.Error("a name of the longest length is refused")
	}
}

func FuzzValidRemoteName(f *testing.F) {
	for _, s := range []string{"origin", "-x", "a b", "a\x1bb", "a..b", "x.lock", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if !ValidRemoteName(name) {
			return
		}
		// what is accepted can never be read as an option or hold what a terminal would act on
		if name[0] == '-' || strings.ContainsAny(name, "\x00\x1b\n\r\t ") {
			t.Fatalf("%q is accepted", name)
		}
	})
}

// A remote whose name is not valid is not fetched: the repository's own text never reaches a
// command. The name is configured, so the sync finds it, and refuses it before anything starts.
func TestSyncRefusesARemoteWhoseNameIsNotValidAndFetchesNothing(t *testing.T) {
	for _, name := range []string{"-x", "evil: connection refused https://u:pw@h", "a\x1b[31mb", "a..b", "x.lock", "a b"} {
		t.Run(strings.NewReplacer("\x1b", "ESC", " ", "_", ":", "").Replace(name), func(t *testing.T) {
			upstream, working := clonePair(t)
			upstream.CommitFile("second.txt", "two\n", "add second.txt")
			head := working.Head()
			working.Git("config", "remote."+name+".url", upstream.Root)
			working.Git("config", "remote."+name+".fetch", "+refs/heads/*:refs/remotes/hostile/*")
			working.Git("config", "branch.main.remote", name)

			_, err := Sync(working.Root, SyncOptions{})

			if !errors.Is(err, ErrInvalidRemoteName) {
				t.Fatalf("Sync() = %v, want ErrInvalidRemoteName", err)
			}
			if strings.Contains(err.Error(), "pw") || strings.Contains(err.Error(), "\x1b") {
				t.Errorf("the error holds the repository's text: %q", err.Error())
			}
			if out := working.Git("for-each-ref", "refs/remotes/hostile"); out != "" {
				t.Errorf("a fetch ran for a name that is not valid: %q", out)
			}
			if working.Head() != head {
				t.Error("the branch moved")
			}
		})
	}
}

// A caller that showed a remote before it asked gets that one or nothing.
func TestSyncFetchesTheRemoteTheCallerShowedOrNothing(t *testing.T) {
	t.Run("the same", func(t *testing.T) {
		upstream, working := clonePair(t)
		upstream.CommitFile("second.txt", "two\n", "add second.txt")
		result, err := Sync(working.Root, SyncOptions{Remote: "origin"})
		if err != nil || result.Outcome != SyncUpdated || result.Remote != "origin" {
			t.Fatalf("Sync = %+v, %v", result, err)
		}
	})
	t.Run("another one now", func(t *testing.T) {
		upstream, working := clonePair(t)
		upstream.CommitFile("second.txt", "two\n", "add second.txt")
		working.Git("remote", "add", "second", upstream.Root)
		working.Git("config", "branch.main.remote", "second")
		tracking := working.Git("for-each-ref", "refs/remotes")
		_, err := Sync(working.Root, SyncOptions{Remote: "origin"})
		if !errors.Is(err, ErrRemoteChanged) {
			t.Fatalf("Sync() = %v, want ErrRemoteChanged", err)
		}
		if working.Git("for-each-ref", "refs/remotes") != tracking {
			t.Error("something was fetched")
		}
	})
	t.Run("a remote nothing configures", func(t *testing.T) {
		upstream, working := clonePair(t)
		upstream.CommitFile("second.txt", "two\n", "add second.txt")
		working.Git("config", "branch.main.remote", "nowhere")
		_, err := Sync(working.Root, SyncOptions{Remote: "nowhere"})
		if !errors.Is(err, ErrRemoteNotConfigured) {
			t.Fatalf("Sync() = %v, want ErrRemoteNotConfigured", err)
		}
	})
}

// The settings of `git pull` are not the sync's: it fast-forwards with `merge --ff-only` and nothing
// else, so no merge commit, no rebase and no stash can come out of it.
func TestSyncStaysFastForwardOnlyWhateverPullIsConfiguredTo(t *testing.T) {
	for name, set := range map[string][][2]string{
		"pull.rebase=true":         {{"pull.rebase", "true"}},
		"pull.ff=false":            {{"pull.ff", "false"}},
		"pull.ff=only":             {{"pull.ff", "only"}},
		"branch.main.rebase=true":  {{"branch.main.rebase", "true"}},
		"branch.main.mergeOptions": {{"branch.main.mergeOptions", "--no-ff --autostash"}},
		"merge.ff=false":           {{"merge.ff", "false"}},
		"rebase.autoStash":         {{"rebase.autoStash", "true"}, {"merge.autoStash", "true"}},
	} {
		t.Run(name, func(t *testing.T) {
			upstream, working := clonePair(t)
			for _, kv := range set {
				working.Git("config", kv[0], kv[1])
			}
			upstream.CommitFile("a.txt", "1\n", "a")
			upstream.CommitFile("b.txt", "2\n", "b")
			before := working.Head()

			result, err := Sync(working.Root, SyncOptions{})

			if err != nil || result.Outcome != SyncUpdated || result.Behind != 2 {
				t.Fatalf("Sync = %+v, %v", result, err)
			}
			if working.Head() != upstream.Head() {
				t.Errorf("HEAD = %s, want the upstream's %s", working.Head(), upstream.Head())
			}
			if n := strings.TrimSpace(working.Git("rev-list", "--merges", "--count", before+"..HEAD")); n != "0" {
				t.Errorf("%s merge commits", n)
			}
			if working.Try("merge-base", "--is-ancestor", before, "HEAD").Err != nil {
				t.Error("the old HEAD is not an ancestor: the branch was rebased")
			}
			if working.Git("stash", "list") != "" {
				t.Error("a stash was made")
			}
		})
	}
}

// A diverged branch is refused whatever `git pull` would have done: with `pull.rebase=true` the local
// commit is neither rebased nor merged.
func TestSyncRefusesADivergedBranchEvenWhenPullWouldRebase(t *testing.T) {
	upstream, working := clonePair(t)
	working.Git("config", "pull.rebase", "true")
	working.Git("config", "branch.main.rebase", "true")
	upstream.CommitFile("theirs.txt", "them\n", "theirs")
	working.CommitFile("mine.txt", "me\n", "mine")
	head := working.Head()

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil || result.Outcome != SyncSkipped || result.Skip != SkipDiverged {
		t.Fatalf("Sync = %+v, %v", result, err)
	}
	if working.Head() != head {
		t.Error("the local commit was rebased or merged")
	}
}

// The reason of each skip is a value a caller acts on, and `Remote` says which remote was fetched.
func TestSyncSaysWhySkippedAsAValue(t *testing.T) {
	_, working := clonePair(t)
	working.Git("checkout", "--detach", working.Head())
	if r, err := Sync(working.Root, SyncOptions{}); err != nil || r.Skip != SkipDetached {
		t.Errorf("detached: %+v, %v", r, err)
	}
	_, working = clonePair(t)
	working.Git("branch", "--unset-upstream")
	if r, err := Sync(working.Root, SyncOptions{}); err != nil || r.Skip != SkipNoUpstream || r.Remote != "origin" {
		t.Errorf("no upstream: %+v, %v", r, err)
	}
	upstream, working := clonePair(t)
	upstream.CommitFile("b.txt", "b\n", "b")
	working.WriteFile("README.md", "edited\n")
	if r, err := Sync(working.Root, SyncOptions{}); err != nil || r.Skip != SkipDirty {
		t.Errorf("dirty: %+v, %v", r, err)
	}
}

// What a sync returns for a command that failed carries the executor's own error and what the command
// printed, so the git view can name a failure of the network, and says the same line `ws` has always
// shown.
func TestASyncErrorCarriesTheExecutorsErrorAndTheOutput(t *testing.T) {
	_, working := clonePair(t)
	working.Git("remote", "set-url", "origin", working.Path("no-such-remote"))

	_, err := Sync(working.Root, SyncOptions{})

	var syncErr *SyncError
	if !errors.As(err, &syncErr) || syncErr.Step != StepFetch {
		t.Fatalf("Sync() = %v, want a *SyncError of the fetch", err)
	}
	var exit *gitexec.ExitError
	if !errors.As(err, &exit) || syncErr.Result.Stderr == "" {
		t.Errorf("no executor error or output: %v, %q", exit, syncErr.Result.Stderr)
	}
	if err.Error() != lastLine(syncErr.Result.Stderr) {
		t.Errorf("Error() = %q, want the last line git printed", err.Error())
	}
}

// A cancelled context ends a sync: nothing is fetched or merged after it.
func TestSyncStopsWithItsContext(t *testing.T) {
	upstream, working := clonePair(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	head := working.Head()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := SyncContext(ctx, working.Root, SyncOptions{})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("SyncContext() = %v, want a cancellation", err)
	}
	if working.Head() != head {
		t.Error("the branch moved")
	}
}

// unsafeFetchSetups are the configurations that would make a plain `git fetch` write outside
// refs/remotes/<remote>/: a forced refspec to another local branch, to every local branch, to the tags
// or to everything, a mirror, and a repository that fetches every tag. Each is a line of the
// repository's own configuration, which the audit classes as safe and `F` of `ws` is not audited for.
var unsafeFetchSetups = map[string][][3]string{
	"a forced refspec onto another local branch": {{"--add", "remote.origin.fetch", "+refs/heads/main:refs/heads/feature"}},
	"a forced refspec onto every local branch":   {{"--add", "remote.origin.fetch", "+refs/heads/*:refs/heads/*"}},
	"a forced refspec onto the tags":             {{"--add", "remote.origin.fetch", "+refs/tags/*:refs/tags/*"}},
	"everything onto everything":                 {{"", "remote.origin.fetch", "+refs/*:refs/*"}, {"", "remote.origin.mirror", "true"}},
	"every tag":                                  {{"", "remote.origin.tagOpt", "--tags"}},
}

// onlyTheRemoteTrackingNamespaceMoves is the proof the sync writes under refs/remotes/<remote>/ and
// nowhere else, whatever the configuration of the repository says: a local branch other than the
// current one that holds unpushed work, and a local tag, keep their values while the remote moved both.
func onlyTheRemoteTrackingNamespaceMoves(t *testing.T, setup [][3]string) (upstream, working *gitrepo.Repo, err error) {
	t.Helper()
	upstream, working = clonePair(t)
	upstream.Git("tag", "v1")
	working.Git("fetch", "--tags", "--quiet")
	working.Git("checkout", "-q", "-b", "feature")
	working.CommitFile("work.txt", "local unpushed work\n", "local unpushed work")
	working.Git("checkout", "-q", "main")
	feature, tag := working.Git("rev-parse", "feature"), working.Git("rev-parse", "v1")
	upstream.CommitFile("second.txt", "two\n", "second")
	upstream.Git("tag", "-f", "v1")
	upstream.Git("tag", "v2") // a new tag, on a commit the fetch brings
	for _, c := range setup {
		args := []string{"config"}
		if c[0] != "" {
			args = append(args, c[0])
		}
		working.Git(append(args, c[1], c[2])...)
	}

	_, err = Sync(working.Root, SyncOptions{})

	if got := working.Git("rev-parse", "feature"); got != feature {
		t.Errorf("another local branch moved: %s, want %s (its unpushed work is only in the reflog now)", got, feature)
	}
	if got := working.Git("rev-parse", "v1"); got != tag {
		t.Errorf("a local tag moved: %s, want %s", got, tag)
	}
	return upstream, working, err
}

func TestSyncWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays(t *testing.T) {
	for name, setup := range unsafeFetchSetups {
		t.Run(name, func(t *testing.T) {
			upstream, working, err := onlyTheRemoteTrackingNamespaceMoves(t, setup)
			if name == "every tag" {
				// git itself refuses a tag the remote moved when every tag is fetched: see the test below
				if err == nil {
					t.Error("the sync did not fail on a moved tag with tagOpt = --tags")
				}
				return
			}
			if name == "everything onto everything" {
				// the upstream of the branch is then main itself, which no fetch of ours refreshes
				result, err := Sync(working.Root, SyncOptions{})
				if err != nil || result.Skip != SkipUpstreamElsewhere {
					t.Errorf("a second Sync = %+v, %v, want it to leave a branch whose upstream is not refreshed", result, err)
				}
				if got := working.Git("rev-parse", "refs/remotes/origin/main"); got != upstream.Head() {
					t.Errorf("origin/main = %s, want %s", got, upstream.Head())
				}
				return
			}
			if err != nil {
				t.Fatalf("Sync() error = %v", err)
			}
			if working.Head() != upstream.Head() {
				t.Errorf("HEAD = %s, want the fast-forward to the upstream's %s", working.Head(), upstream.Head())
			}
			if got := working.Git("rev-parse", "refs/remotes/origin/main"); got != upstream.Head() {
				t.Errorf("origin/main = %s, want %s", got, upstream.Head())
			}
		})
	}
}

// The tags git follows by itself are still brought, and never forced: the one that is new arrives,
// the one the remote moved does not.
func TestSyncBringsANewTagAndNeverAMovedOne(t *testing.T) {
	upstream, working, err := onlyTheRemoteTrackingNamespaceMoves(t, nil)
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if got := working.Git("tag", "--list", "v2"); got != "v2" {
		t.Errorf("a new tag on the commits the fetch brought was not followed: %q", got)
	}
	if working.Git("rev-parse", "v2") != upstream.Git("rev-parse", "v2") {
		t.Error("the new tag is not the remote's")
	}
}

// An upstream that lives outside refs/remotes/<remote>/ is not refreshed by a fetch that writes only
// there, so the branch is not moved to a value that is as old as someone else's last fetch.
func TestSyncDoesNotFastForwardToAnUpstreamTheFetchDoesNotRefresh(t *testing.T) {
	upstream, working := clonePair(t)
	working.Git("config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/other/*")
	working.Git("update-ref", "refs/remotes/other/main", upstream.Head())
	upstream.CommitFile("second.txt", "two\n", "second")
	head := working.Head()

	result, err := Sync(working.Root, SyncOptions{})

	if err != nil || result.Outcome != SyncSkipped || result.Skip != SkipUpstreamElsewhere {
		t.Fatalf("Sync = %+v, %v", result, err)
	}
	if working.Head() != head {
		t.Error("the branch moved")
	}
}

// A stop asked for between the fetch and the fast-forward is honored: nothing is moved and the work
// tree is as it was, whichever read the stop met.
func TestSyncStopsBetweenTheFetchAndTheFastForward(t *testing.T) {
	for _, step := range []string{"fetched", "ready"} {
		t.Run(step, func(t *testing.T) {
			upstream, working := clonePair(t)
			upstream.CommitFile("second.txt", "two\n", "second")
			head := working.Head()
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(SwapSyncStepForTest(func(at string) {
				if at == step {
					cancel()
				}
			}))

			result, err := SyncContext(ctx, working.Root, SyncOptions{})

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("SyncContext() = %+v, %v, want a cancellation (not a detached HEAD, nor no upstream)", result, err)
			}
			if working.Head() != head || working.Git("status", "--porcelain") != "" {
				t.Error("the branch moved or the work tree changed")
			}
		})
	}
}

// A stop that arrives once the fast-forward has started does not interrupt it: a process group ended in
// the middle of the writing of the work tree would leave it half updated. The merge completes and the
// work tree is whole.
func TestSyncDoesNotInterruptTheFastForwardOnceItStarted(t *testing.T) {
	upstream, working := clonePair(t)
	for i := range 20 {
		upstream.CommitFile(fmt.Sprintf("f%02d.txt", i), "x\n", "add")
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(SwapSyncStepForTest(func(at string) {
		if at == "merging" {
			cancel()
		}
	}))

	result, err := SyncContext(ctx, working.Root, SyncOptions{})

	if err != nil || result.Outcome != SyncUpdated {
		t.Fatalf("SyncContext() = %+v, %v: the stop interrupted the merge", result, err)
	}
	if working.Head() != upstream.Head() || working.Git("status", "--porcelain") != "" {
		t.Errorf("the work tree is not whole: HEAD %s, status %q", working.Head(), working.Git("status", "--porcelain"))
	}
}

// The branch rule of a push is the remote-name rule with one difference, the leading dash: a name
// is a branch exactly when it is a valid name, or a valid name after a dash.
func TestValidBranchRefIsValidRemoteNameButForTheDash(t *testing.T) {
	for _, name := range []string{"main", "feature/x", "a.b", "a b", "a..b", "x.lock", ".x", "a/", "/a", "é", "a\x1bb", "a\u202eb", "@", "a@{b", "", "-", "-x", "-x/y", "a/-b"} {
		want := ValidRemoteName(name)
		if rest, dashed := strings.CutPrefix(name, "-"); dashed {
			want = ValidRemoteName("x" + rest) // the dash is the one thing a branch may start with
		}
		if got := ValidBranchRef("refs/heads/" + name); got != want {
			t.Errorf("refs/heads/%q: ValidBranchRef = %v, want %v", name, got, want)
		}
	}
	for _, ref := range []string{"main", "refs/tags/v1", "refs/remotes/origin/main", "refs/heads/"} {
		if ValidBranchRef(ref) {
			t.Errorf("%q is accepted", ref)
		}
	}
}

func FuzzValidBranchRefAgreesWithTheRemoteNameRule(f *testing.F) {
	for _, s := range []string{"main", "-x", "a b", "a..b", "x.lock", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if strings.HasPrefix(name, "-") {
			return
		}
		if ValidBranchRef("refs/heads/"+name) != ValidRemoteName(name) {
			t.Fatalf("%q: the two rules disagree", name)
		}
	})
}
