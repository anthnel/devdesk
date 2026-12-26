package gitexec

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// missingObjects counts the objects a partial clone does not hold. `--missing=print` lists them
// and fetches nothing, on any git.
func missingObjects(t *testing.T, r *gitrepo.Repo) int {
	t.Helper()
	res := r.Try("rev-list", "--objects", "--missing=print", "--all")
	n := 0
	for _, l := range strings.Split(res.Stdout, "\n") {
		if strings.HasPrefix(l, "?") {
			n++
		}
	}
	return n
}

// A read talks to no remote: GIT_NO_LAZY_FETCH keeps a partial clone from downloading the
// missing object of a local command, but only from git 2.44, so every read also allows no
// protocol at all (`GIT_ALLOW_PROTOCOL=none`), and the fetch of a missing object fails on any
// git, the 2.32 of the minimum included. The raw command is the control: on the same
// repository it downloads. Reads that need no remote are unchanged (the whole suite reads
// through this profile).
func TestAReadOfAPartialCloneDownloadsNothingOnAnyGit(t *testing.T) {
	r := gitrepo.Partial(t)
	r.Remotes["origin"].CommitFile("README.md", "# edited at the source\n", "edit the readme")
	r.Git("fetch", "-q", "origin")
	commit := r.Git("rev-parse", "refs/remotes/origin/main")
	before := missingObjects(t, r)
	if before == 0 {
		t.Fatal("control: the clone holds every object; this test proves nothing")
	}

	for _, s := range []Spec{
		{Repo: r.Root, Profile: Read, Sub: "show", Opts: []string{"--stat"}, Revs: []string{commit}},
		{Repo: r.Root, Profile: Read, Sub: "diff", Opts: []string{"-p"}, Revs: []string{"HEAD", commit}},
		{Repo: r.Root, Profile: Read, Sub: "cat-file", Opts: []string{"-p"}, Revs: []string{commit + ":README.md"}},
	} {
		if res, err := Run(t.Context(), s); err == nil {
			t.Errorf("%s of a missing object succeeded: something downloaded it\n%s", s.Sub, res.Stdout)
		}
		if after := missingObjects(t, r); after != before {
			t.Fatalf("%s downloaded objects: %d missing before, %d after", s.Sub, before, after)
		}
	}
	// the reads that need nothing remote still work
	for _, s := range []Spec{
		{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-n1", "--format=%H"}},
		{Repo: r.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}},
	} {
		if _, err := Run(t.Context(), s); err != nil {
			t.Errorf("%s of a partial clone: %v", s.Sub, err)
		}
	}

	// the control: plain git downloads what it needs
	r.Git("show", "--stat", commit)
	if after := missingObjects(t, r); after >= before {
		t.Errorf("control: a plain git show did not download anything (%d, %d)", before, after)
	}
}

// A write that stays in the repository talks to no remote either: a switch or a restore that needs
// a blob a partial clone does not hold would download it, and GIT_NO_LAZY_FETCH stops that only
// from git 2.44. Every profile but Network allows no protocol (`GIT_ALLOW_PROTOCOL=none`), so the
// fetch of the missing object fails on any git, the 2.32 of the minimum included, and nothing is
// downloaded. The raw command is the control: on the same repository it downloads. The switch must also fail from the git
// it was measured on (measuredGit); below it (2.32.7 switches and leaves the file deleted) that is logged.
func TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit(t *testing.T) {
	// a clone whose upstream has a commit with a blob the clone was never given
	ahead := func(t *testing.T) (*gitrepo.Repo, string) {
		t.Helper()
		r := gitrepo.Partial(t)
		r.Remotes["origin"].CommitFile("README.md", "# edited at the source\n", "edit the readme")
		r.Git("fetch", "-q", "origin")
		commit := r.Git("rev-parse", "refs/remotes/origin/main")
		// a switch names a branch, never a commit: a local branch at the commit whose blob is missing
		r.Git("branch", "ahead-of-origin", commit)
		return r, commit
	}
	forms := map[string]struct {
		spec func(commit string) Spec
		raw  func(commit string) []string
	}{
		"switch": {
			func(c string) Spec {
				return Spec{Profile: WriteLocal, Sub: "switch", Opts: []string{"--no-guess", "--no-overwrite-ignore"}, Revs: []string{"ahead-of-origin"}}
			},
			func(c string) []string { return []string{"switch", "--no-guess", "ahead-of-origin"} },
		},
		// GG-31: the `restore --source=<commit>` row is gone with the option (an unstage is `restore --staged` and
		// reads no blob: TestTheStageFormsOfAPartialCloneDownloadNothing, which needs no downloading control)
	}
	for name, f := range forms {
		t.Run(name, func(t *testing.T) {
			r, commit := ahead(t)
			control, controlCommit := ahead(t)
			before := missingObjects(t, r)
			if before == 0 {
				t.Fatal("control: the clone holds every object; this test proves nothing")
			}
			s := f.spec(commit)
			s.Repo = r.Root
			if res, err := Run(t.Context(), s); err == nil {
				if !beforeMeasured(t) {
					t.Errorf("%s of a missing object succeeded: something downloaded it\n%s", name, res.Stdout)
				} else {
					// git 2.32.7 does not fail: it cannot read the blob, switches anyway and leaves the file deleted in the
					// work tree (` D README.md`, DEVDESK-1057), with nothing downloaded (checked below). That state is why the
					// view never switches a partial clone (CodeSwitchPartialClone).
					t.Logf("on git %s the %s succeeded without the missing object:\n%s", gitrepo.GitVersion(t), name, res.Stdout)
				}
			}
			if after := missingObjects(t, r); after != before {
				t.Fatalf("%s downloaded objects: %d missing before, %d after", name, before, after)
			}
			// the control: plain git, on the same repository, downloads what it needs
			if out := control.Try(f.raw(controlCommit)...); out.Err != nil {
				t.Fatalf("control: plain git failed: %v\n%s", out.Err, out.Stderr)
			}
			if after := missingObjects(t, control); after >= before {
				t.Errorf("control: plain git %s downloaded nothing (%d, %d)", name, before, after)
			}
		})
	}
}
