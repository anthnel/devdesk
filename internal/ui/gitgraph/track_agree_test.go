package gitgraph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The centrepiece of GG-30 (DEVDESK-932, D239): the decision of ResolveTrack is compared with the real git, on a table
// of configurations, in a repository of the harness. The inputs are what the view reads (gitread.ReadRemoteFetch and a
// remote-tracking reference), the control is `git branch --set-upstream-to=<full reference>` on a branch made for the
// purpose, which is the command the view will run:
//
//   - accepted by ResolveTrack => git accepts, and writes exactly Track.Remote and Track.Merge;
//   - git refuses => ResolveTrack refuses (the decision is never looser than git's);
//   - ResolveTrack refuses and git accepts => allowed ONLY for the "strict" rows, each with the reason it gives: the
//     view refuses what is not the standard refspec of one remote (the rule that already greys F and Z), what is
//     symbolic and what cannot be a branch name, even where git would go on.
//
// Every row also pins what ResolveTrack must say (accept, or the closed reason), so a table cannot pass by every row
// being refused on both sides.

const standardRefspec = "+refs/heads/*:refs/remotes/%s/*"

type agreeRow struct {
	name string
	// setup builds the configuration and returns the full name of the remote-tracking reference to track.
	setup func(t *testing.T, r *gitrepo.Repo) string
	// accept is what ResolveTrack must say; remote and local what it must give when it accepts.
	accept        bool
	remote, local string
	// why is the closed reason ResolveTrack must give when it refuses.
	why string
	// strict says git is allowed to accept what ResolveTrack refuses (the view is stricter on purpose).
	strict bool
}

func addRemote(r *gitrepo.Repo, name, refspec string) {
	r.Git("config", "remote."+name+".url", r.Remotes["second"].Root)
	if refspec != "" {
		r.Git("config", "--add", "remote."+name+".fetch", refspec)
	}
}

func agreeRows() []agreeRow {
	std := func(name string) string { return strings.Replace(standardRefspec, "%s", name, 1) }
	ref := func(full string) func(*testing.T, *gitrepo.Repo) string {
		return func(_ *testing.T, r *gitrepo.Repo) string {
			r.Git("update-ref", full, r.Head())
			return full
		}
	}
	return []agreeRow{
		{name: "the standard remote", setup: func(*testing.T, *gitrepo.Repo) string { return "refs/remotes/origin/main" }, accept: true, remote: "origin", local: "main"},
		{name: "a slash in the branch", setup: ref("refs/remotes/origin/feat/x"), accept: true, remote: "origin", local: "feat/x"},
		{name: "another remote of the harness", setup: func(*testing.T, *gitrepo.Repo) string { return "refs/remotes/second/main" }, accept: true, remote: "second", local: "main"},
		{name: "a remote named a/b", accept: true, remote: "a/b", local: "feature-x",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "a/b", std("a/b"))
				r.Git("update-ref", "refs/remotes/a/b/feature-x", r.Head())
				return "refs/remotes/a/b/feature-x"
			}},
		{name: "a remote named a.b", accept: true, remote: "a.b", local: "x",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "a.b", std("a.b"))
				r.Git("update-ref", "refs/remotes/a.b/x", r.Head())
				return "refs/remotes/a.b/x"
			}},
		{name: "a remote a and a remote a/b, a branch only a reaches", accept: true, remote: "a", local: "main",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "a", std("a"))
				addRemote(r, "a/b", std("a/b"))
				r.Git("update-ref", "refs/remotes/a/main", r.Head())
				return "refs/remotes/a/main"
			}},
		{name: "a remote a and a remote a/b, a branch both reach", accept: false, why: planWhySeveral,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "a", std("a"))
				addRemote(r, "a/b", std("a/b"))
				r.Git("update-ref", "refs/remotes/a/b/feature-x", r.Head())
				return "refs/remotes/a/b/feature-x"
			}},
		{name: "a second remote that fetches into origin's namespace", accept: false, why: planWhySeveral,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "evil", "+refs/heads/*:refs/remotes/origin/*")
				return "refs/remotes/origin/main"
			}},
		{name: "a mirror refspec next to origin", accept: false, why: planWhySeveral,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "m", "+refs/*:refs/*")
				return "refs/remotes/origin/main"
			}},
		{name: "a mirror refspec alone reaches its own reference", accept: false, why: planWhyOwnName, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "m", "+refs/*:refs/*")
				r.Git("update-ref", "refs/remotes/m/x", r.Head())
				return "refs/remotes/m/x"
			}},
		{name: "a negative refspec that excludes it", accept: false, why: planWhyExcludes,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.AddConfig("remote.origin.fetch", "^refs/heads/main")
				return "refs/remotes/origin/main"
			}},
		{name: "a negative refspec that excludes something else", accept: false, why: planWhyExcludes, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.AddConfig("remote.origin.fetch", "^refs/heads/hidden")
				return "refs/remotes/origin/main"
			}},
		{name: "a destination elsewhere under the remote", accept: false, why: planWhyOwnName, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "n", "+refs/heads/*:refs/remotes/n/pfx/*")
				r.Git("update-ref", "refs/remotes/n/pfx/x", r.Head())
				return "refs/remotes/n/pfx/x"
			}},
		{name: "an exact refspec", accept: false, why: planWhyOwnName, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "e", "+refs/heads/main:refs/remotes/e/main")
				r.Git("update-ref", "refs/remotes/e/main", r.Head())
				return "refs/remotes/e/main"
			}},
		// git computes %(upstream) from the FIRST refspec of the remote whose SOURCE matches branch.<b>.merge, so a refspec
		// placed before the standard one that maps the branch elsewhere makes the upstream another reference than the line:
		// set-upstream-to succeeds and the branch reads as having a different (or no) upstream.
		{name: "a refspec before the standard one maps the same source elsewhere", accept: false, why: planWhyOwnName, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.UnsetConfig("remote.origin.fetch")
				r.AddConfig("remote.origin.fetch", "+refs/heads/feat:refs/heads/victim")
				r.AddConfig("remote.origin.fetch", std("origin"))
				r.Git("update-ref", "refs/remotes/origin/feat", r.Head())
				return "refs/remotes/origin/feat"
			}},
		{name: "a source that is not the branches", accept: false, why: planWhyOwnName, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.UnsetConfig("remote.second.fetch")
				r.AddConfig("remote.second.fetch", "+refs/tags/*:refs/remotes/second/*")
				return "refs/remotes/second/main"
			}},
		{name: "the standard refspec twice", accept: true, remote: "origin", local: "main",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.AddConfig("remote.origin.fetch", std("origin"))
				return "refs/remotes/origin/main"
			}},
		{name: "the standard refspec without its plus", accept: true, remote: "origin", local: "main",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.SetConfig("remote.origin.fetch", "refs/heads/*:refs/remotes/origin/*")
				return "refs/remotes/origin/main"
			}},
		{name: "a remote with a url and no refspec", accept: false, why: planWhyNoRemote,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "nf", "")
				r.Git("update-ref", "refs/remotes/nf/x", r.Head())
				return "refs/remotes/nf/x"
			}},
		{name: "the remote was removed from the configuration, its references stayed", accept: false, why: planWhyNoRemote,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				addRemote(r, "old", std("old"))
				r.Git("update-ref", "refs/remotes/old/x", r.Head())
				r.Git("config", "--remove-section", "remote.old")
				return "refs/remotes/old/x"
			}},
		{name: "a reference no remote has ever fetched", accept: false, why: planWhyNoRemote,
			setup: ref("refs/remotes/other/thing")},
		{name: "a legacy .git/remotes file is no remote", accept: true, remote: "origin", local: "main",
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				dir := filepath.Join(r.GitDir, "remotes")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				text := "URL: " + r.Remotes["second"].Root + "\nPull: refs/heads/*:refs/remotes/origin/*\n"
				if err := os.WriteFile(filepath.Join(dir, "legacy"), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				return "refs/remotes/origin/main"
			}},
		{name: "origin/HEAD, symbolic", accept: false, why: planWhySymbolic, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				r.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
				return "refs/remotes/origin/HEAD"
			}},
		{name: "origin/HEAD, a plain reference", accept: false, why: planWhyLocalName, strict: true, setup: ref("refs/remotes/origin/HEAD")},
		{name: "a local name with a leading dash", accept: false, why: planWhyLocalName, strict: true, setup: ref("refs/remotes/origin/-x")},
		{name: "a local name that is a whole hash", accept: false, why: planWhyLocalName, strict: true, setup: ref("refs/remotes/origin/" + hash40)},
		{name: "a valueless refspec", accept: false, strict: true,
			setup: func(t *testing.T, r *gitrepo.Repo) string {
				f, err := os.OpenFile(filepath.Join(r.GitDir, "config"), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				if _, err := f.WriteString("[remote \"v\"]\n\tfetch\n"); err != nil {
					t.Fatal(err)
				}
				return "refs/remotes/origin/main"
			}},
	}
}

// lineOf is the remote-tracking reference as the view reads it, built here from git so that the test does not depend
// on ReadRefs for a repository whose configuration is the point of the row (a valueless key makes git die on some
// reads of the remotes).
func lineOf(t *testing.T, r *gitrepo.Repo, full string) gitread.Ref {
	t.Helper()
	tip := r.Git("rev-parse", full+"^{commit}")
	line := gitread.Ref{Kind: gitread.RefRemote, Name: strings.TrimPrefix(full, "refs/remotes/"), Full: full, Target: tip, Commit: tip}
	if out := r.Try("symbolic-ref", full); out.Err == nil {
		line.Symbolic = strings.TrimSpace(out.Stdout)
	}
	return line
}

func TestResolveTrackAgreesWithGit(t *testing.T) {
	var accepted, strict, refusedByBoth int
	for _, tc := range agreeRows() {
		t.Run(tc.name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			full := tc.setup(t, r)
			line := lineOf(t, r, full)
			fetch, err := gitread.ReadRemoteFetch(t.Context(), r.Root)
			if err != nil {
				t.Fatalf("ReadRemoteFetch: %v", err)
			}

			track, refusal, ok := ResolveTrack(line, fetch)

			// git, on a branch made the way the view makes it
			r.Git("branch", "--no-track", "probe", r.Head())
			out := r.Try("branch", "--set-upstream-to="+full, "--end-of-options", "probe")
			gitAccepts := out.Err == nil

			if ok != tc.accept {
				t.Fatalf("ResolveTrack accepted = %v (%+v, %+v), the row says %v; git accepts = %v", ok, track, refusal, tc.accept, gitAccepts)
			}
			switch {
			case ok:
				accepted++
				if !gitAccepts {
					t.Fatalf("ResolveTrack accepts %q and git refuses it: %s", full, out.Stderr)
				}
				if got := r.Config("branch.probe.remote"); got != track.Remote {
					t.Errorf("git set the remote to %q, ResolveTrack said %q", got, track.Remote)
				}
				if got := r.Config("branch.probe.merge"); got != track.Merge {
					t.Errorf("git set the merge reference to %q, ResolveTrack said %q", got, track.Merge)
				}
				if track.Remote != tc.remote || track.Local != tc.local || track.Upstream != full || track.Tip != line.Commit {
					t.Errorf("track = %+v, want remote %q local %q upstream %q", track, tc.remote, tc.local, full)
				}
			case gitAccepts && !tc.strict:
				t.Fatalf("git accepts %q and ResolveTrack refuses it (%q), and the row is not one the view is stricter on", full, refusal.Text)
			case gitAccepts:
				strict++
			default:
				refusedByBoth++
			}
			if !ok {
				if tc.why != "" && !strings.HasSuffix(refusal.Text, ": "+tc.why) {
					t.Errorf("the refusal is %q, want the reason %q", refusal.Text, tc.why)
				}
				if refusal.Code != CodeRemoteNotTrackable {
					t.Errorf("the refusal is %+v", refusal)
				}
			}
		})
	}
	// the table must hold the three kinds of row, or it proves little
	if accepted < 8 || strict < 8 || refusedByBoth < 6 {
		t.Errorf("%d accepted rows, %d stricter than git, %d refused by both: the table proves little", accepted, strict, refusedByBoth)
	}
}

// The inputs the view really reads, not the ones this test builds: the references of ReadRefs feed ResolveTrack, an
// `origin/HEAD` is symbolic there, and the answer is the one the table gives.
func TestResolveTrackTakesTheReferencesTheViewReads(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("update-ref", "refs/remotes/origin/feat/x", r.Head())
	r.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	refs, err := gitread.ReadRefs(t.Context(), r.Root, gitread.RefsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	fetch, err := gitread.ReadRemoteFetch(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, line := range refs.Remotes {
		track, refusal, ok := ResolveTrack(line, fetch)
		seen++
		switch line.Name {
		case "origin/main", "origin/feat/x", "second/main":
			if !ok || track.Upstream != line.Full || track.Tip != line.Commit {
				t.Errorf("%s: %+v, %+v, %v", line.Name, track, refusal, ok)
			}
		case "origin/HEAD":
			if ok || !strings.HasSuffix(refusal.Text, planWhySymbolic) {
				t.Errorf("origin/HEAD: %+v, %+v, %v", track, refusal, ok)
			}
		default:
			t.Errorf("unexpected remote branch %q", line.Name)
		}
	}
	if seen != 4 {
		t.Errorf("%d remote branches read, want 4", seen)
	}
}
