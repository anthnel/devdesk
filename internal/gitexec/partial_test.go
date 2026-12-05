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
