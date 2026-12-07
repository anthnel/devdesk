package git

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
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
