package gitread

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func pathsBetween(t *testing.T, r *gitrepo.Repo, from, to string) ChangedSet {
	t.Helper()
	got, err := ReadPathsChangedBetween(t.Context(), r.Root, from, to)
	if err != nil {
		t.Fatalf("ReadPathsChangedBetween: %v", err)
	}
	return got
}

func TestThePathsTwoCommitsDifferOnAreListed(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	r.CommitFile("README.md", "# changed\n", "edit")
	r.CommitFile("new dir/new file.txt", "n\n", "add")
	tip := r.Head()
	got := pathsBetween(t, r, base, tip)
	slices.Sort(got.Paths)
	if want := []string{"README.md", "new dir/new file.txt"}; !slices.Equal(got.Paths, want) || got.Truncated {
		t.Errorf("paths = %q (truncated %v), want %q", got.Paths, got.Truncated, want)
	}
	if again := pathsBetween(t, r, tip, tip); len(again.Paths) != 0 {
		t.Errorf("a commit against itself differs on %q", again.Paths)
	}
}

// A rename lists the old path too: `--raw` or `--name-only` with renames detected would list the new one only, and a modified file
// at the old name would then look safe.
func TestARenameListsTheOldPathAndTheNew(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	body := strings.Repeat("a line long enough for the similarity of a rename to be found\n", 10)
	r.CommitFile("old.txt", body, "add")
	mid := r.Head()
	r.Git("mv", "old.txt", "new.txt")
	r.Git("commit", "-q", "-m", "rename")
	_ = base
	got := pathsBetween(t, r, mid, r.Head())
	slices.Sort(got.Paths)
	if want := []string{"new.txt", "old.txt"}; !slices.Equal(got.Paths, want) {
		t.Errorf("paths = %q, want %q", got.Paths, want)
	}
}

// From nothing, every path of the target differs.
func TestFromAnUnbornBranchEveryPathOfTheTargetDiffers(t *testing.T) {
	r := gitrepo.New(t)
	got := pathsBetween(t, r, "", r.Head())
	slices.Sort(got.Paths)
	if want := []string{"README.md", "src/a.txt", "src/b.txt"}; !slices.Equal(got.Paths, want) {
		t.Errorf("paths = %q, want %q", got.Paths, want)
	}
}

// A name that is hostile is read as it is, and a file called HEAD in the work tree does not make git
// refuse the revision as ambiguous.
func TestAHostilePathAndAFileCalledHEADAreRead(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	base := r.Head()
	r.CommitFile("HEAD", "a file called HEAD\n", "add")
	r.CommitFile("a\x1b[2Jb", "escape\n", "add an escape")
	r.CommitFile("-x", "dash\n", "add a dash")
	r.WriteFile("master", "an untracked file named like a branch\n")
	got := pathsBetween(t, r, base, r.Head())
	slices.Sort(got.Paths)
	if want := []string{"-x", "HEAD", "a\x1b[2Jb"}; !slices.Equal(got.Paths, want) {
		t.Errorf("paths = %q, want %q", got.Paths, want)
	}
}

func TestACutOutputIsSaidAndNeverReadAsAShorterPath(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	for _, n := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd"} {
		r.CommitFile(n, "x\n", "add "+n)
	}
	old := maxChangedOutput
	maxChangedOutput = 20 // one path and a half
	t.Cleanup(func() { maxChangedOutput = old })
	got := pathsBetween(t, r, base, r.Head())
	if !got.Truncated {
		t.Fatal("a cut output is not said")
	}
	for _, p := range got.Paths {
		if len(p) != 12 {
			t.Errorf("half a path was kept: %q", p)
		}
	}
	if len(got.Paths) == 4 {
		t.Error("nothing was cut")
	}
}

func TestOnlyAFullHashIsAnArgument(t *testing.T) {
	r := gitrepo.New(t)
	for _, pair := range [][2]string{{"main", r.Head()}, {r.Head(), "HEAD"}, {"", ""}, {"", "--output=x"}, {"-x", r.Head()}} {
		if _, err := ReadPathsChangedBetween(t.Context(), r.Root, pair[0], pair[1]); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: err = %v, want ErrInvalidRequest", pair, err)
		}
	}
}

func TestAnUnknownCommitIsAnErrorNotAnEmptyList(t *testing.T) {
	r := gitrepo.New(t)
	_, err := ReadPathsChangedBetween(t.Context(), r.Root, strings.Repeat("0", 40), r.Head())
	if err == nil {
		t.Fatal("a commit that does not exist listed no path and no error")
	}
	var re *ReadError
	if !errors.As(err, &re) {
		t.Errorf("err = %v, want a ReadError", err)
	}
}

func TestParseChangedPathsRefusesAnOutputThatIsNotTheShape(t *testing.T) {
	for _, out := range []string{"a\x00b", "a\x00\x00b\x00"} {
		if _, err := parseChangedPaths(out, false); !errors.Is(err, ErrUnexpectedOutput) {
			t.Errorf("%q: err = %v", out, err)
		}
	}
	if got, err := parseChangedPaths("", false); err != nil || len(got.Paths) != 0 {
		t.Errorf("an empty output: %v, %v", got, err)
	}
}

// The command is the Read form that lists names only; the unborn form is `ls-tree`.
func TestTheChangedPathsAreReadWithTheReadProfile(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	pathsBetween(t, r, r.Head(), r.Head())
	pathsBetween(t, r, "", r.Head())
	specs := rec.all()
	if len(specs) != 2 || specs[0].Sub != "diff" || specs[1].Sub != "ls-tree" {
		t.Fatalf("specs = %+v", specs)
	}
	for _, s := range specs {
		if s.Profile != gitexec.Read {
			t.Errorf("%s runs under %s", s.Sub, s.Profile)
		}
	}
	if !slices.Contains(specs[0].Opts, "--no-renames") {
		t.Error("the diff may collapse a rename to its new name")
	}
}

// The state says which operation the work tree is in the middle of, from the files git leaves and with no
// process more than the check of the repository already was.
func TestTheStateSaysTheOperationTheWorkTreeIsIn(t *testing.T) {
	r := gitrepo.New(t)
	st, err := ReadState(t.Context(), r.Root)
	if err != nil || st.Operation != "" {
		t.Fatalf("a clean repository: %q, %v", st.Operation, err)
	}
	r.Git("switch", "-q", "--create", "other")
	r.CommitFile("README.md", "# other\n", "other")
	r.Git("switch", "-q", "main")
	r.CommitFile("README.md", "# main\n", "main")
	if out := r.Try("merge", "--no-commit", "--no-ff", "other"); out.Err == nil {
		t.Fatal("the merge had no conflict")
	}
	if st, err = ReadState(t.Context(), r.Root); err != nil || st.Operation != "merge" {
		t.Fatalf("a merge in progress: %q, %v", st.Operation, err)
	}
	bare, err := ReadState(t.Context(), gitrepo.Bare(t).Root)
	if err != nil || bare.Operation != "" {
		t.Fatalf("a bare repository: %q, %v", bare.Operation, err)
	}
}

func TestTheTipOfABranchIsReadAndAMissingBranchIsAFact(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("update-ref", "refs/heads/-x", "HEAD")
	r.Git("update-ref", "refs/tags/README", "HEAD")
	for _, branch := range []string{"main", "-x"} {
		tip, ok, err := ReadBranchTip(t.Context(), r.Root, branch)
		if err != nil || !ok || tip != r.Head() {
			t.Errorf("%s: %q, %v, %v", branch, tip, ok, err)
		}
	}
	// a tag is not a branch, and a name nobody has is not an error
	for _, branch := range []string{"README", "nope", "main/x"} {
		if tip, ok, err := ReadBranchTip(t.Context(), r.Root, branch); err != nil || ok || tip != "" {
			t.Errorf("%s: %q, %v, %v", branch, tip, ok, err)
		}
	}
	for _, bad := range []string{"", "a..b", "x^", "a b"} {
		if _, _, err := ReadBranchTip(t.Context(), r.Root, bad); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

// A path that is a submodule in the first commit and is not one in the second is said, with the paths: the
// work tree of a submodule is no part of the status of the repository, and a switch removes it. A submodule that
// stays one, at another commit, is a path that differs and nothing more.
func TestASubmoduleTheTargetReplacesIsSaid(t *testing.T) {
	skip.OnWindows(t, "a symbolic link needs a privilege there")
	r := gitrepo.New(t)
	other := r.Head()
	r.Git("update-index", "--add", "--cacheinfo", "160000,"+other+",sub")
	r.Git("commit", "-q", "-m", "a submodule")
	withSub := r.Head()
	branch := func(name string, change func()) string {
		r.Git("switch", "-q", "--create", name, withSub)
		if err := os.RemoveAll(r.Path("sub")); err != nil {
			t.Fatal(err)
		}
		change()
		r.Git("commit", "-q", "-m", name)
		tip := r.Head()
		r.Git("switch", "-q", "main")
		return tip
	}
	asFile := branch("as-file", func() {
		r.Git("rm", "-q", "--cached", "sub")
		r.WriteFile("sub", "a file now\n")
		r.Git("add", "--", "sub")
	})
	asTree := branch("as-tree", func() {
		r.Git("rm", "-q", "--cached", "sub")
		r.WriteFile("sub/inner.txt", "x\n")
		r.Git("add", "--", "sub/inner.txt")
	})
	asLink := branch("as-link", func() {
		r.Git("rm", "-q", "--cached", "sub")
		if err := os.Symlink("README.md", r.Path("sub")); err != nil {
			t.Fatal(err)
		}
		r.Git("add", "--", "sub")
	})
	gone := branch("gone", func() { r.Git("rm", "-q", "--cached", "sub") })
	moved := branch("moved", func() { r.Git("update-index", "--cacheinfo", "160000,"+withSub+",sub") })

	for name, tip := range map[string]string{"a file": asFile, "a directory of files": asTree, "a link": asLink, "nothing": gone} {
		got := pathsBetween(t, r, withSub, tip)
		if !slices.Contains(got.Gitlinks, "sub") {
			t.Errorf("%s: the submodule is not said to be replaced: %+v", name, got)
		}
	}
	got := pathsBetween(t, r, withSub, moved)
	if !slices.Equal(got.Paths, []string{"sub"}) || len(got.Gitlinks) != 0 {
		t.Errorf("a submodule that stays one: %+v", got)
	}
	// from a commit that has no submodule, a file that appears is no replacement
	if got := pathsBetween(t, r, other, asFile); len(got.Gitlinks) != 0 {
		t.Errorf("a file added where nothing was: %+v", got)
	}
}

func TestParseRawPathsRefusesAnOutputThatIsNotTheShape(t *testing.T) {
	for _, out := range []string{":100644 100644 a b M\x00", "x 100644 100644 a b M\x00p\x00", ":100644 100644 a b M\x00p", ":100644 M\x00p\x00"} {
		if _, err := parseRawPaths(out, false); !errors.Is(err, ErrUnexpectedOutput) {
			t.Errorf("%q: err = %v", out, err)
		}
	}
	got, err := parseRawPaths(":160000 100644 a b T\x00s\x00:100644 100644 a b M\x00half", true)
	if err != nil || !got.Truncated || !slices.Equal(got.Paths, []string{"s"}) || !slices.Equal(got.Gitlinks, []string{"s"}) {
		t.Errorf("a cut output: %+v, %v", got, err)
	}
}

func TestTheLFSFilterIsAskedAlone(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("filter.lfs.smudge", "git-lfs smudge -- %f")
	if got, err := ReadLFSFilterDeclared(t.Context(), r.Root); err != nil || !got {
		t.Fatalf("a filter: %v, %v", got, err)
	}
}

// Where nothing declares the filter the answer is no. A machine with git-lfs installed declares it in its system
// file, which the executor reads whatever the harness isolates, so the test is skipped there (the one above and the
// pure ones hold the same logic on any machine).
func TestTheLFSFilterIsNotDeclaredWhereNothingDeclaresIt(t *testing.T) {
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r)
	if got, err := ReadLFSFilterDeclared(t.Context(), r.Root); err != nil || got {
		t.Fatalf("no filter: %v, %v", got, err)
	}
}
