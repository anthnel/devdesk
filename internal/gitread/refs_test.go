package gitread

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func readRefs(t *testing.T, r *gitrepo.Repo, req RefsRequest) RefList {
	t.Helper()
	l, err := ReadRefs(t.Context(), r.Root, req)
	if err != nil {
		t.Fatalf("ReadRefs: %v", err)
	}
	return l
}

func refNames(refs []Ref) string { return names(refs) }

func TestReadRefsOfARepositoryWithRemotesAndTags(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	head := r.Head()
	rawGit(t, r, "tag", "light")
	rawGit(t, r, "tag", "-a", "-m", "annotated", "ann")
	r.CommitFile("local.txt", "x\n", "ahead")
	setRef(t, r, "refs/heads/side", head)
	// a symbolic remote head, as a clone makes
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	l := readRefs(t, r, RefsRequest{})
	if refNames(l.Branches) != "main side" || refNames(l.Remotes) != "origin/HEAD origin/main second/main" || refNames(l.Tags) != "ann light" {
		t.Fatalf("branches %q remotes %q tags %q", refNames(l.Branches), refNames(l.Remotes), refNames(l.Tags))
	}
	if l.TotalBranches != 2 || l.TotalRemotes != 3 || l.TotalTags != 2 || !l.TotalExact || l.Skipped != 0 {
		t.Errorf("totals: %+v", l)
	}
	main := l.Branches[0]
	if !main.Current || main.Upstream != "origin/main" || main.Track != (Track{Ahead: 1}) || main.Commit != r.Head() {
		t.Errorf("main: %+v", main)
	}
	if main.UpstreamRemote != "origin" {
		t.Errorf("main tracks a branch of the remote %q", main.UpstreamRemote)
	}
	if side := l.Branches[1]; side.Current || side.Upstream != "" || side.UpstreamRemote != "" || side.Commit != head {
		t.Errorf("side: %+v", side)
	}
	if hd := l.Remotes[0]; hd.Symbolic != "refs/remotes/origin/main" {
		t.Errorf("origin/HEAD: %+v", hd)
	}
	ann, light := l.Tags[0], l.Tags[1]
	if !ann.Annotated || ann.Commit != head || ann.Target == head {
		t.Errorf("annotated tag: %+v", ann)
	}
	if light.Annotated || light.Commit != head || light.Target != head {
		t.Errorf("lightweight tag: %+v", light)
	}
	if got := l.ByCommit()[head]; len(got) < 4 {
		t.Errorf("labels of a commit: %v", refNames(got))
	}
}

func TestReadRefsOfOtherShapes(t *testing.T) {
	// a branch checked out in another worktree is known by the path of that worktree
	w := gitrepo.Worktree(t)
	l := readRefs(t, w, RefsRequest{})
	for _, b := range l.Branches {
		switch b.Name {
		case "feature":
			if !b.Current || b.Worktree != "" {
				t.Errorf("feature: %+v", b)
			}
		case "main":
			if b.Current || b.Worktree == "" {
				t.Errorf("main is checked out in the main worktree: %+v", b)
			}
		}
	}
	// a gone upstream
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/main")
	if l := readRefs(t, r, RefsRequest{}); !l.Branches[0].Track.Gone || l.Branches[0].Upstream != "origin/main" {
		t.Errorf("gone: %+v", l.Branches[0])
	}
	// no commit, nothing to list; a detached head has no current branch
	if l := readRefs(t, gitrepo.Empty(t), RefsRequest{}); l.TotalBranches != 0 || len(l.Tags) != 0 || !l.TotalExact {
		t.Errorf("empty: %+v", l)
	}
	for _, b := range readRefs(t, gitrepo.Detached(t), RefsRequest{}).Branches {
		if b.Current {
			t.Errorf("a detached head marks %s current", b.Name)
		}
	}
	// a bare repository has refs too
	if l := readRefs(t, gitrepo.Bare(t), RefsRequest{}); refNames(l.Branches) != "main" {
		t.Errorf("bare: %q", refNames(l.Branches))
	}
}

func TestReadRefsKeepsTheNamesOfTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	for _, n := range []string{"-p", "--output=x", "unié", "a/b/c", "-", "--help", "@x"} {
		if res := r.Try("update-ref", "refs/heads/"+n, r.Head()); res.Err != nil {
			t.Fatalf("git refuses the name %q: %v", n, res.Err)
		}
	}
	l := readRefs(t, r, RefsRequest{})
	if refNames(l.Branches) != "- --help --output=x -p @x a/b/c main unié" {
		t.Errorf("branches = %q", refNames(l.Branches))
	}
	if _, err := os.Stat(r.Path("x")); err == nil {
		t.Error("a file x was written")
	}
}

func TestReadRefsCapsEachKindAndCountsTheRest(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 30; i++ {
		setRef(t, r, fmt.Sprintf("refs/heads/b%02d", i), r.Head())
		rawGit(t, r, "tag", fmt.Sprintf("t%02d", i))
	}
	l := readRefs(t, r, RefsRequest{MaxPerKind: 10})
	if len(l.Branches) != 10 || l.TotalBranches != 31 || len(l.Tags) != 10 || l.TotalTags != 30 || !l.TotalExact {
		t.Errorf("branches %d/%d tags %d/%d exact=%v", len(l.Branches), l.TotalBranches, len(l.Tags), l.TotalTags, l.TotalExact)
	}
	if hb, hr, ht := l.Hidden(); hb != 21 || hr != 0 || ht != 20 {
		t.Errorf("hidden = %d %d %d", hb, hr, ht)
	}
	if l.Branches[0].Name != "b00" {
		t.Errorf("sorted by name: %v", refNames(l.Branches))
	}
}

// a repository with a hundred thousand branches: the cap holds and the count is exact
func TestReadRefsOfAHundredThousandBranches(t *testing.T) {
	r := gitrepo.New(t)
	// the objects packed, as in a repository that has a hundred thousand branches: for-each-ref reads the object of each
	// reference again for %(objecttype), %(*objectname) and %(contents:subject), and a loose object is a file opened each
	// time. Measured on git 2.47.3 (Linux), 100,000 references to one commit: 1.5 s loose, 1.0 s packed, and the atoms that
	// read the object 0.52 s against 0.06 s; on the Windows runner, where opening a file costs far more, the loose case
	// passed the 30 s of the profile (DEVDESK-1066)
	r.Git("repack", "-a", "-d", "-q")
	var sb strings.Builder
	sb.WriteString("# pack-refs with: peeled fully-peeled sorted \n")
	head := r.Head()
	n := 100000
	if gitrepo.GitVersion(t).Less(gitversion.Version{Major: 2, Minor: 33}) {
		// measured on git 2.32.7 (the `Git 2.32 (minimum)` job): a hundred thousand references
		// do not fit the 30 s of the profile there (ErrTimeout, which the view says; the cause is
		// not established, `%(worktreepath)` is the suspect) where git 2.47 takes about 1 s; the
		// cap holds on a fifth of them and the limit is written in docs/architecture/git-graph.md.
		n = 20000
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "%s refs/heads/branch-%06d\n", head, i)
	}
	if err := os.WriteFile(r.Path(".git", "packed-refs"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	l := readRefs(t, r, RefsRequest{})
	if len(l.Branches) != MaxRefs || l.TotalBranches != n+1 || !l.TotalExact {
		t.Errorf("kept %d of %d, exact=%v", len(l.Branches), l.TotalBranches, l.TotalExact)
	}
}

func TestReadRefsTagsThatPointAtNoCommit(t *testing.T) {
	r := gitrepo.New(t)
	setRef(t, r, "refs/tags/of-tree", rawGit(t, r, "write-tree"))
	l := readRefs(t, r, RefsRequest{})
	if len(l.Tags) != 1 || l.Tags[0].Commit != "" || l.Tags[0].Target == "" {
		t.Errorf("%+v", l.Tags)
	}
	if _, ok := l.ByCommit()[""]; ok {
		t.Error("a reference that ends at no commit is grouped under an empty hash")
	}
}

func TestReadRefsOutputCap(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 50; i++ {
		setRef(t, r, fmt.Sprintf("refs/heads/b%02d", i), r.Head())
	}
	old, oldCount := maxRefsOutput, maxRefsCountBytes
	t.Cleanup(func() { maxRefsOutput, maxRefsCountBytes = old, oldCount })
	maxRefsOutput, maxRefsCountBytes = 2000, 40
	l := readRefs(t, r, RefsRequest{})
	if l.TotalExact || l.TotalBranches < len(l.Branches) || len(l.Branches) == 0 {
		t.Errorf("a count that was cut is not exact: %+v", l)
	}
}

// The remote of an upstream is what `branch.<name>.remote` says, a remote whose name holds a slash
// included, and "." for an upstream that is a local branch: the name cannot be got by cutting the
// upstream at its first slash.
func TestReadRefsNamesTheRemoteOfAnUpstream(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "remote", "add", "up/stream", "/nonexistent")
	setRef(t, r, "refs/remotes/up/stream/main", r.Head())
	rawGit(t, r, "config", "branch.main.remote", "up/stream")
	rawGit(t, r, "config", "branch.main.merge", "refs/heads/main")
	setRef(t, r, "refs/heads/local", r.Head())
	rawGit(t, r, "config", "branch.local.remote", ".")
	rawGit(t, r, "config", "branch.local.merge", "refs/heads/main")

	l := readRefs(t, r, RefsRequest{})

	got := map[string][2]string{}
	for _, b := range l.Branches {
		got[b.Name] = [2]string{b.Upstream, b.UpstreamRemote}
	}
	if got["main"] != [2]string{"up/stream/main", "up/stream"} || got["local"] != [2]string{"main", "."} {
		t.Errorf("upstreams and their remotes: %v", got)
	}
}

// A branch says where a push of it goes (the reference its upstream names on the remote, the whole
// name of the upstream, the remote a plain push would use) and what its tip says, from the one
// command that reads the references.
func TestReadRefsSaysWhereABranchPushesAndWhatItsTipSays(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.CommitFile("local.txt", "x\n", "the tip of main")
	rawGit(t, r, "config", "remote.pushDefault", "second")
	rawGit(t, r, "branch", "lone")
	l := readRefs(t, r, RefsRequest{})
	var main, lone Ref
	for _, b := range l.Branches {
		switch b.Name {
		case "main":
			main = b
		case "lone":
			lone = b
		}
	}
	if main.UpstreamFull != "refs/remotes/origin/main" || main.UpstreamRef != "refs/heads/main" || main.UpstreamRemote != "origin" ||
		main.PushRemote != "second" || main.Subject != "the tip of main" {
		t.Errorf("main: %+v", main)
	}
	if lone.UpstreamFull != "" || lone.UpstreamRef != "" || lone.PushRemote != "second" || lone.Subject != "the tip of main" {
		t.Errorf("a branch with no upstream: %+v", lone)
	}
}
