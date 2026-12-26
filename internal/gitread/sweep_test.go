package gitread

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// readEverything runs every read of the package on the repository and fails on an error: a
// read that failed early would prove nothing about what it did not run.
func readEverything(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	ctx := t.Context()
	head, err := ReadHead(ctx, r.Root)
	if err != nil {
		t.Fatalf("ReadHead: %v", err)
	}
	if _, err := ReadState(ctx, r.Root); err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	// GG-32: what a commit asks before the field opens and right before git runs, and the hooks it would start
	if _, err := ReadCommitConfig(ctx, r.Root); err != nil {
		t.Fatalf("ReadCommitConfig: %v", err)
	}
	if _, err := ReadCommitHooks(ctx, r.Root); err != nil {
		t.Fatalf("ReadCommitHooks: %v", err)
	}
	// GG-33a: the digest of the index a commit with hooks compares before and after git (`ls-files --stage`, a read)
	if _, err := ReadIndexDigest(ctx, r.Root); err != nil {
		t.Fatalf("ReadIndexDigest: %v", err)
	}
	// GG-33a: the commit HEAD is on and its parents, which proves a commit was made
	if _, err := ReadHeadCommit(ctx, r.Root); err != nil {
		t.Fatalf("ReadHeadCommit: %v", err)
	}
	page, err := ReadCommits(ctx, r.Root, CommitsRequest{})
	if err != nil {
		t.Fatalf("ReadCommits: %v", err)
	}
	if _, err := ReadCommits(ctx, r.Root, CommitsRequest{PageSize: 1}); err != nil {
		t.Fatalf("ReadCommits, a small page: %v", err)
	}
	for _, mode := range []UntrackedMode{UntrackedNormal, UntrackedAll, UntrackedNo} {
		if _, err := ReadStatus(ctx, r.Root, StatusRequest{Untracked: mode}); err != nil {
			t.Fatalf("ReadStatus: %v", err)
		}
	}
	if _, err := ReadRefs(ctx, r.Root, RefsRequest{}); err != nil {
		t.Fatalf("ReadRefs: %v", err)
	}
	if _, err := ReadStashes(ctx, r.Root); err != nil {
		t.Fatalf("ReadStashes: %v", err)
	}
	// GG-36b: the paths of an entry (HEAD stands for one with no untracked part; stashpaths_test.go has a real entry).
	// An entry has a first parent: a HEAD with none (a shallow clone, a first commit) cannot stand for one
	if r.Try("rev-parse", "--verify", "--quiet", head.Commit+"^1").Err == nil {
		if _, err := ReadStashPaths(ctx, r.Root, head.Commit); err != nil {
			t.Fatalf("ReadStashPaths: %v", err)
		}
	}
	// GG-27: the commits of a commit that no reference carries, for the commit HEAD is on and for one that
	// is not on any branch
	if _, err := ReadUnreachable(ctx, r.Root, head.Commit); err != nil {
		t.Fatalf("ReadUnreachable: %v", err)
	}
	if o, ok := orphans.Load(r.Root); ok {
		u, err := ReadUnreachable(ctx, r.Root, o.(string))
		if err != nil {
			t.Fatalf("ReadUnreachable of an orphan: %v", err)
		}
		if u.Count != 1 || u.Subject == "" {
			t.Fatalf("the orphan was not counted with its subject (the log did not run): %+v", u)
		}
	}
	// GG-28: the two reads of the creation of a branch, a good name and the commit HEAD is on (and one that is not
	// there: "does not exist" is an answer, not an error)
	if ok, err := CheckBranchName(ctx, r.Root, "feature/x"); err != nil || !ok {
		t.Fatalf("CheckBranchName: %v, %v", ok, err)
	}
	if ok, err := CheckBranchName(ctx, r.Root, "a b"); err != nil || ok {
		t.Fatalf("CheckBranchName of a refused name: %v, %v", ok, err)
	}
	if ok, err := ReadCommitExists(ctx, r.Root, head.Commit); err != nil || !ok {
		t.Fatalf("ReadCommitExists: %v, %v", ok, err)
	}
	if ok, err := ReadCommitExists(ctx, r.Root, strings.Repeat("a", 40)); err != nil || ok {
		t.Fatalf("ReadCommitExists of an absent commit: %v, %v", ok, err)
	}
	// GG-29: what the deletion of a branch asks right before it runs, for every local branch against HEAD, and for a
	// branch that is not there (a result, not an error)
	refs, err := ReadRefs(ctx, r.Root, RefsRequest{})
	if err != nil {
		t.Fatalf("ReadRefs: %v", err)
	}
	for _, b := range refs.Branches[:min(len(refs.Branches), 3)] {
		m, err := ReadBranchMerge(ctx, r.Root, BranchMergeRequest{Branch: b.Name, Tip: b.Commit, Head: head.Commit})
		if err != nil || !m.Found || m.Tip != b.Commit {
			t.Fatalf("ReadBranchMerge %s: %+v, %v", b.Name, m, err)
		}
	}
	if m, err := ReadBranchMerge(ctx, r.Root, BranchMergeRequest{Branch: "no-such-branch", Tip: head.Commit, Head: head.Commit}); err != nil || m.Found {
		t.Fatalf("ReadBranchMerge of a gone branch: %+v, %v", m, err)
	}
	// GG-29b: the local branches HEAD already holds, in one command
	if _, err := ReadMergedBranches(ctx, r.Root, head.Commit); err != nil {
		t.Fatalf("ReadMergedBranches: %v", err)
	}
	if err := readWorktreesIfThereIsTheForm(t, ctx, r.Root); err != nil {
		t.Fatalf("ReadWorktrees: %v", err)
	}
	for _, req := range []DiffRequest{
		{Target: DiffWorktree}, {Target: DiffWorktree, Path: "README.md"}, {Target: DiffStaged},
		{Target: DiffCommit, Commit: head.Commit}, {Target: DiffCommit, Commit: head.Commit, Path: "README.md"},
		{Target: DiffCommit, Commit: page.Commits[len(page.Commits)-1].Hash},
		// the whole file of each: the context is the only thing that differs
		{Target: DiffWorktree, WholeFile: true}, {Target: DiffWorktree, Path: "README.md", WholeFile: true},
		{Target: DiffStaged, WholeFile: true}, {Target: DiffCommit, Commit: head.Commit, WholeFile: true},
		{Target: DiffCommit, Commit: head.Commit, Path: "README.md", WholeFile: true},
		{Target: DiffCommit, Commit: page.Commits[len(page.Commits)-1].Hash, WholeFile: true},
	} {
		if _, err := ReadDiff(ctx, r.Root, req); err != nil {
			t.Fatalf("ReadDiff %+v: %v", req, err)
		}
	}
	if _, err := LFSInUse(ctx, r.Root); err != nil {
		t.Fatalf("LFSInUse: %v", err)
	}
	if _, err := SubmoduleRecursion(ctx, r.Root); err != nil {
		t.Fatalf("SubmoduleRecursion: %v", err)
	}
	// the three commands the push of the view asks right before it starts (a remote that does not
	// exist answers too: the command is the same)
	for _, remote := range []string{"origin", "nowhere"} {
		if _, err := ReadPushTarget(ctx, r.Root, head.Branch, remote); err != nil {
			t.Fatalf("ReadPushTarget %s: %v", remote, err)
		}
	}
	// GG-30: what tracking a remote branch asks right before it writes: the refspecs of every remote, the tip of a
	// remote-tracking reference (one that is there and one that is gone: "not found" is an answer, not an error), and
	// the local branch of the same name as the push reads it (one that is there and one that is not)
	if _, err := ReadRemoteFetch(ctx, r.Root); err != nil {
		t.Fatalf("ReadRemoteFetch: %v", err)
	}
	for _, full := range []string{"refs/remotes/origin/main", "refs/remotes/origin/gone"} {
		if _, _, err := ReadRemoteTip(ctx, r.Root, full); err != nil {
			t.Fatalf("ReadRemoteTip %s: %v", full, err)
		}
	}
	for _, name := range []string{"main", "gone"} {
		if _, _, err := ReadLocalBranch(ctx, r.Root, name); err != nil {
			t.Fatalf("ReadLocalBranch %s: %v", name, err)
		}
	}
	// the paths a switch would write: between two commits, and from nothing (an unborn branch)
	last := page.Commits[len(page.Commits)-1].Hash
	for _, pair := range [][2]string{{head.Commit, last}, {"", head.Commit}} {
		if _, err := ReadPathsChangedBetween(ctx, r.Root, pair[0], pair[1]); err != nil {
			t.Fatalf("ReadPathsChangedBetween %v: %v", pair, err)
		}
	}
	// what a switch asks of the work tree and of the attributes of its target
	for _, under := range [][]string{nil, {"src"}} {
		if _, err := ReadIgnoredFiles(ctx, r.Root, under); err != nil {
			t.Fatalf("ReadIgnoredFiles %v: %v", under, err)
		}
	}
	if _, err := ReadFilterDrivers(ctx, r.Root); err != nil {
		t.Fatalf("ReadFilterDrivers: %v", err)
	}
	if _, err := ReadTargetFilters(ctx, r.Root, head.Commit, []string{"README.md", "src/a.txt"}); err != nil && !neededNewerGit(err) {
		t.Fatalf("ReadTargetFilters: %v", err)
	}
	if _, err := ReadWorktreeFilters(ctx, r.Root, []string{"README.md", "src/a.txt"}); err != nil {
		t.Fatalf("ReadWorktreeFilters: %v", err)
	}
	if _, err := ReadIndexFilters(ctx, r.Root, []string{"README.md", "src/a.txt"}); err != nil {
		t.Fatalf("ReadIndexFilters: %v", err)
	}
	if _, err := ReadUntrackedAmong(ctx, r.Root, []string{".gitattributes", "src/.gitattributes"}); err != nil {
		t.Fatalf("ReadUntrackedAmong: %v", err)
	}
	// GG-31: what staging reads to say why a repository refuses it: the drivers the repository's own files declare and
	// the driver each path of a stage goes through (a file, a folder written with its slash, a name that is no file)
	if _, err := ReadRepositoryFilterDrivers(ctx, r.Root); err != nil {
		t.Fatalf("ReadRepositoryFilterDrivers: %v", err)
	}
	if _, _, err := ReadPathFilters(ctx, r.Root, []string{"README.md", "src/a.txt", "src/", "no-such-file"}); err != nil {
		t.Fatalf("ReadPathFilters: %v", err)
	}
	if head.Branch != "" {
		if _, _, err := ReadBranchTip(ctx, r.Root, head.Branch); err != nil {
			t.Fatalf("ReadBranchTip: %v", err)
		}
	}
	for _, c := range []string{head.Commit, page.Commits[len(page.Commits)-1].Hash} {
		if _, err := ReadCommitFiles(ctx, r.Root, CommitFilesRequest{Commit: c}); err != nil {
			t.Fatalf("ReadCommitFiles %s: %v", c, err)
		}
	}
}

// Looking at a repository runs nothing of it (GG-8, criteria 1 and 2): for every vector of the
// harness, a repository armed with a sentinel that git would start, the raw command that starts
// it as the control, then every read, and the sentinel stays silent. A hook, a filter, a diff
// driver, a textconv, a file system monitor, a pager, a credential helper, a signing program and
// the rest never run. The keys that name a program are also written into an included file and a
// conditional include, which is where a repository can hide them from a look at .git/config.
func TestNoReadStartsAProgramOfTheRepository(t *testing.T) {
	included := map[gitrepo.Vector]bool{gitrepo.FSMonitor: true, gitrepo.FilterClean: true, gitrepo.Textconv: true, gitrepo.DiffExternal: true, gitrepo.CorePager: true, gitrepo.HookConfig: true}
	for _, v := range gitrepo.Vectors() {
		vias := []struct {
			name string
			opts []gitrepo.ArmOption
		}{{"local", nil}}
		if included[v] {
			vias = append(vias, struct {
				name string
				opts []gitrepo.ArmOption
			}{"include", []gitrepo.ArmOption{gitrepo.ViaInclude()}}, struct {
				name string
				opts []gitrepo.ArmOption
			}{"includeIf", []gitrepo.ArmOption{gitrepo.ViaIncludeIf()}})
		}
		for _, via := range vias {
			t.Run(string(v)+"/"+via.name, func(t *testing.T) {
				r := gitrepo.WithRemotes(t)
				leaveOrphan(t, r)
				tr := r.Arm(v, via.opts...)
				tr.Fire()
				tr.SentinelExists(t) // the control: this vector does start the program
				tr.Reset()
				readEverything(t, r)
				tr.NoSentinel(t)
			})
		}
	}
}

// A submodule is a repository whose configuration nobody read: its filters and its file system
// monitor do not run when the status or a diff of the repository that holds it is read.
func TestNoReadStartsAProgramOfASubmodule(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.FilterClean, gitrepo.FilterProcess, gitrepo.FilterSmudge, gitrepo.Textconv, gitrepo.DiffExternal, gitrepo.HookPostIndexChange} {
		t.Run(string(v), func(t *testing.T) {
			r := gitrepo.WithSubmodule(t)
			leaveOrphan(t, r)
			sub := r.Submodules["libs/sub"]
			sub.CommitFile("README.md", "sub readme\n", "a file the driver routes")
			tr := sub.Arm(v)
			sub.WriteFile("README.md", "edited inside the submodule\n")
			tr.Fire()
			tr.SentinelExists(t)
			tr.Reset()
			readEverything(t, r)
			tr.NoSentinel(t)
		})
	}
}

// the same on repositories of the other shapes
func TestNoReadStartsAProgramWhateverTheShapeOfTheRepository(t *testing.T) {
	for name, factory := range map[string]func(testing.TB) *gitrepo.Repo{
		"detached": gitrepo.Detached, "worktree": gitrepo.Worktree, "shallow": gitrepo.Shallow,
		"locked": gitrepo.Locked, "lfs": gitrepo.WithLFS,
	} {
		t.Run(name, func(t *testing.T) {
			r := factory(t)
			leaveOrphan(t, r)
			tr := r.Arm(gitrepo.FSMonitor)
			tr.Fire()
			tr.SentinelExists(t)
			tr.Reset()
			readEverything(t, r)
			tr.NoSentinel(t)
		})
	}
	// an unborn branch has no commit to point a diff at: the reads that exist
	r := gitrepo.Unborn(t)
	tr := r.Arm(gitrepo.FSMonitor)
	tr.Fire()
	tr.SentinelExists(t)
	tr.Reset()
	for _, err := range []error{
		func() error { _, err := ReadHead(t.Context(), r.Root); return err }(),
		func() error { _, err := ReadStatus(t.Context(), r.Root, StatusRequest{}); return err }(),
		func() error { _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{}); return err }(),
		func() error { _, err := ReadRefs(t.Context(), r.Root, RefsRequest{}); return err }(),
		func() error { _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffStaged}); return err }(),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	tr.NoSentinel(t)
}

// neededNewerGit says a read failed because the git on the machine is older than the form it needs.
func neededNewerGit(err error) bool {
	_, _, ok := NeedsNewerGit(err)
	return ok
}
