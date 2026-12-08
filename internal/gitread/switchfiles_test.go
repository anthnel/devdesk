package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func ignoredFiles(t *testing.T, r *gitrepo.Repo, under ...string) IgnoredFiles {
	t.Helper()
	got, err := ReadIgnoredFiles(t.Context(), r.Root, under)
	if err != nil {
		t.Fatalf("ReadIgnoredFiles: %v", err)
	}
	return got
}

// The ignored files are listed as the ignore files say them, a directory with only ignored files collapsed to one
// entry, and nothing that is tracked or merely untracked.
func TestTheIgnoredFilesAreListedAndADirectoryIsCollapsed(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".git/info/exclude", "build/\n*.log\nsecret\n")
	r.WriteFile("build/out.bin", "x\n")
	r.WriteFile("build/deep/more.bin", "x\n")
	r.WriteFile("a.log", "x\n")
	r.WriteFile("src/b.log", "x\n")
	r.WriteFile("secret", "x\n")
	r.WriteFile("untracked.txt", "x\n")
	got := ignoredFiles(t, r)
	slices.Sort(got.Paths)
	if want := []string{"a.log", "build/", "secret", "src/b.log"}; !slices.Equal(got.Paths, want) || got.Truncated {
		t.Errorf("ignored = %q (truncated %v), want %q", got.Paths, got.Truncated, want)
	}
	// narrowed to a directory, its files are listed one by one and nothing outside it
	under := ignoredFiles(t, r, "build")
	slices.Sort(under.Paths)
	if want := []string{"build/deep/more.bin", "build/out.bin"}; !slices.Equal(under.Paths, want) {
		t.Errorf("under build = %q, want %q", under.Paths, want)
	}
	if nothing := ignoredFiles(t, r, "src/a.txt"); len(nothing.Paths) != 0 {
		t.Errorf("a tracked file is not ignored: %q", nothing.Paths)
	}
}

// A name that looks like a pathspec is a file name, and a name that looks like an option is neither.
func TestTheIgnoredFilesOfAHostileNameAreRead(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	r.WriteFile(".git/info/exclude", "*\n!src\n!src/**\n!README.md\n")
	for _, n := range []string{"-x", "a\x1b[2Jb", "*", ":(top)q"} {
		r.WriteFile(n, "x\n")
	}
	got := ignoredFiles(t, r)
	slices.Sort(got.Paths)
	for _, n := range []string{"-x", "a\x1b[2Jb", "*", ":(top)q"} {
		if !slices.Contains(got.Paths, n) {
			t.Errorf("%q is not in %q", n, got.Paths)
		}
	}
	// a literal pathspec: the star names the file called star, not every file
	one := ignoredFiles(t, r, "*")
	if !slices.Equal(one.Paths, []string{"*"}) {
		t.Errorf("under * = %q", one.Paths)
	}
}

func TestACutListOfIgnoredFilesIsSaidAndNeverReadAsAShorterPath(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".git/info/exclude", "*.log\n")
	for _, n := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd"} {
		r.WriteFile(n+".log", "x\n")
	}
	old := maxIgnoredOutput
	maxIgnoredOutput = 20
	t.Cleanup(func() { maxIgnoredOutput = old })
	got := ignoredFiles(t, r)
	if !got.Truncated || len(got.Paths) >= 4 {
		t.Fatalf("a cut output is not said: %+v", got)
	}
	for _, p := range got.Paths {
		if len(p) != 16 {
			t.Errorf("half a path was kept: %q", p)
		}
	}
}

func TestTheIgnoredFilesRefuseWhatIsNotARequest(t *testing.T) {
	r := gitrepo.New(t)
	if _, err := ReadIgnoredFiles(t.Context(), r.Root, []string{""}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("an empty directory: %v", err)
	}
	if _, err := ReadIgnoredFiles(t.Context(), r.Root, []string{"a\x00b"}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("a NUL: %v", err)
	}
	if _, err := ReadIgnoredFiles(t.Context(), r.Root, make([]string, MaxIgnoredUnder+1)); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("too many directories: %v", err)
	}
}

// The ignored files are read without opening any file of the work tree and without changing anything.
func TestReadingTheIgnoredFilesChangesNothing(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".git/info/exclude", "ign\n")
	r.WriteFile("ign", "mine\n")
	before := r.Git("status", "--porcelain=v2", "-z", "--ignored") + r.Git("ls-files", "--stage")
	ignoredFiles(t, r)
	ignoredFiles(t, r, "ign")
	if after := r.Git("status", "--porcelain=v2", "-z", "--ignored") + r.Git("ls-files", "--stage"); after != before {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
	}
	if b, err := os.ReadFile(filepath.Join(r.Root, "ign")); err != nil || string(b) != "mine\n" {
		t.Errorf("the file changed: %q, %v", b, err)
	}
}

// What a configuration gives a program to run when a file is written, and nothing else.
func TestTheFilterDriversAreTheOnesACheckoutRuns(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("filter.lfs.smudge", "git-lfs smudge -- %f")
	r.SetConfig("filter.crypt.process", "crypt --serve")
	r.SetConfig("filter.cleanonly.clean", "cat")
	r.SetConfig("filter.empty.smudge", "")
	r.SetConfig("filter.a.b.smudge", "cat")
	got, err := ReadFilterDrivers(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lfs", "crypt", "a.b"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is a driver a checkout runs and is not in %q", want, got)
		}
	}
	for _, not := range []string{"cleanonly", "empty"} {
		if slices.Contains(got, not) {
			t.Errorf("%q gives a checkout nothing to run and is in %q", not, got)
		}
	}
}

func TestDriversOfIsPureAndSorted(t *testing.T) {
	out := "filter.z.smudge\ncat\x00filter.a.process\nx\x00filter.a.smudge\ny\x00filter.lfs.smudge\x00filter.q.smudge\n\x00filter.x.clean\nc\x00"
	if got, want := driversOf(out), []string{"a", "z"}; !slices.Equal(got, want) {
		t.Errorf("driversOf = %q, want %q", got, want)
	}
	if got := driversOf(""); len(got) != 0 {
		t.Errorf("driversOf(\"\") = %q", got)
	}
}

func TestDriversRoutedToReadsTheValuesThatNameADriver(t *testing.T) {
	out := "a.bin\x00filter\x00lfs\x00b\x00filter\x00unspecified\x00c\x00filter\x00unset\x00d\x00filter\x00set\x00e.enc\x00filter\x00crypt\x00f\x00filter\x00lfs\x00g\x00filter\x00half"
	if got, want := driversRoutedTo(out), []string{"crypt", "lfs"}; !slices.Equal(got, want) {
		t.Errorf("drivers = %q, want %q", got, want)
	}
}

func requireCheckAttrSource(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	if _, err := ReadTargetFilters(t.Context(), r.Root, r.Head(), []string{"x"}); err != nil {
		if _, _, ok := NeedsNewerGit(err); ok {
			t.Skip("absent before git 2.40: check-attr has no --source (the executor refused it before any process started)")
		}
		t.Fatal(err)
	}
}

// The attributes are the target commit's own, macros resolved, not the work tree's or the index's.
func TestTheFiltersOfATargetAreReadFromItsOwnAttributes(t *testing.T) {
	r := gitrepo.New(t)
	requireCheckAttrSource(t, r)
	base := r.Head()
	r.Git("switch", "-q", "--create", "feat")
	r.CommitFile(".gitattributes", "*.bin filter=lfs\n*.enc filter=crypt\n[attr]mm filter=viamacro\n*.m mm\n*.u -filter\n", "attributes")
	r.CommitFile("sub/.gitattributes", "x.txt filter=nested\n", "nested attributes")
	feat := r.Head()
	r.Git("switch", "-q", "main")
	paths := []string{"a.bin", "b.enc", "c.m", "d.u", "e.txt", "sub/x.txt", "README.md"}
	got, err := ReadTargetFilters(t.Context(), r.Root, feat, paths)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"crypt", "lfs", "nested", "viamacro"}; !slices.Equal(got.Drivers, want) || got.Truncated {
		t.Errorf("drivers = %q (truncated %v), want %q", got.Drivers, got.Truncated, want)
	}
	// the work tree of main has none of them, and neither does the commit it is on
	if none, err := ReadTargetFilters(t.Context(), r.Root, base, paths); err != nil || len(none.Drivers) != 0 {
		t.Errorf("the attributes of the commit that has none: %+v, %v", none, err)
	}
	// the attributes of the work tree do not count
	r.WriteFile(".gitattributes", "*.txt filter=local\n")
	if again, err := ReadTargetFilters(t.Context(), r.Root, base, []string{"e.txt"}); err != nil || len(again.Drivers) != 0 {
		t.Errorf("a work tree attribute was read: %+v, %v", again, err)
	}
}

func TestTheFiltersOfATargetStartNoProgramAndNameNothingOfTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	requireCheckAttrSource(t, r)
	for _, bad := range []string{"main", "HEAD", "--output=x", ""} {
		if _, err := ReadTargetFilters(t.Context(), r.Root, bad, []string{"a"}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"", "a\x00b"} {
		if _, err := ReadTargetFilters(t.Context(), r.Root, r.Head(), []string{bad}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("path %q: %v", bad, err)
		}
	}
	if got, err := ReadTargetFilters(t.Context(), r.Root, r.Head(), nil); err != nil || len(got.Drivers) != 0 {
		t.Errorf("no path: %+v, %v", got, err)
	}
}

func TestACutAnswerOfTheTargetFiltersIsSaid(t *testing.T) {
	r := gitrepo.New(t)
	requireCheckAttrSource(t, r)
	r.Git("switch", "-q", "--create", "feat")
	r.CommitFile(".gitattributes", "*.bin filter=lfs\n", "attributes")
	feat := r.Head()
	old := maxTargetAttrOutput
	maxTargetAttrOutput = 30
	t.Cleanup(func() { maxTargetAttrOutput = old })
	got, err := ReadTargetFilters(t.Context(), r.Root, feat, []string{"a.bin", "b.bin", "c.bin", "d.bin"})
	if err != nil || !got.Truncated {
		t.Errorf("%+v, %v", got, err)
	}
}

// On a git older than 2.40 the read is refused by the executor before anything starts, and says which git it needs.
func TestTheFiltersOfATargetNeedGitTwoForty(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	_, err := ReadTargetFilters(t.Context(), r.Root, r.Head(), []string{"a"})
	if err == nil {
		return // a git that has the option
	}
	needs, _, ok := NeedsNewerGit(err)
	if !ok || needs.MajorMinor() != "2.40" {
		t.Errorf("err = %v", err)
	}
	if len(rec.all()) != 1 {
		t.Errorf("specs = %d", len(rec.all()))
	}
}

func TestTheSwitchFilesAreReadWithTheReadProfileAndNeverNameTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	ignoredFiles(t, r)
	ignoredFiles(t, r, "src")
	if _, err := ReadFilterDrivers(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	for _, s := range rec.all() {
		if s.Profile != gitexec.Read {
			t.Errorf("%s runs under %s", s.Sub, s.Profile)
		}
		for _, o := range s.Opts {
			if strings.Contains(o, "src") {
				t.Errorf("%s: the option %q holds a name of the repository", s.Sub, o)
			}
		}
	}
}

// The work tree's attributes are read on every git from the minimum, and hold what a commit's cannot: a rule the
// branch does not change, an attribute file nobody tracks and one that is ignored.
func TestTheFiltersOfTheWorkTreeAreReadOnEveryGit(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile(".gitattributes", "*.bin filter=lfs\n", "a rule")
	r.WriteFile(".git/info/exclude", "ignored/.gitattributes\n")
	r.WriteFile("loose/.gitattributes", "*.enc filter=crypt\n") // untracked
	r.WriteFile("ignored/.gitattributes", "*.sec filter=vault\n")
	r.WriteFile("override/.gitattributes", "* -filter\n")
	paths := []string{"a.bin", "loose/b.enc", "ignored/c.sec", "override/d.bin", "plain.txt"}
	got, err := ReadWorktreeFilters(t.Context(), r.Root, paths)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"crypt", "lfs", "vault"}; !slices.Equal(got.Drivers, want) || got.Truncated {
		t.Errorf("drivers = %q (truncated %v), want %q", got.Drivers, got.Truncated, want)
	}
	for _, bad := range []string{"", "a\x00b"} {
		if _, err := ReadWorktreeFilters(t.Context(), r.Root, []string{bad}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("path %q: %v", bad, err)
		}
	}
	if none, err := ReadWorktreeFilters(t.Context(), r.Root, nil); err != nil || len(none.Drivers) != 0 {
		t.Errorf("no path: %+v, %v", none, err)
	}
}

// A staged attribute file is the one git uses at a checkout, whatever the work tree holds in its place: the user stages
// `*.dat filter=evil` and empties the file on disk. The work tree's read says nothing, the index's says the driver.
func TestTheFiltersOfTheIndexAreReadWhateverTheWorkTreeHolds(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.dat filter=evil\n")
	r.Git("add", ".gitattributes")
	r.WriteFile(".gitattributes", "")
	paths := []string{"x.dat", "plain.txt"}
	here, err := ReadWorktreeFilters(t.Context(), r.Root, paths)
	if err != nil || len(here.Drivers) != 0 {
		t.Fatalf("the work tree says %+v, %v: the control needs it to see nothing", here, err)
	}
	got, err := ReadIndexFilters(t.Context(), r.Root, paths)
	if err != nil || !slices.Equal(got.Drivers, []string{"evil"}) {
		t.Errorf("the index says %+v, %v", got, err)
	}
	for _, bad := range []string{"", "a\x00b"} {
		if _, err := ReadIndexFilters(t.Context(), r.Root, []string{bad}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("path %q: %v", bad, err)
		}
	}
}

// Which of some paths are files of the work tree that the index does not track, ignored or not.
func TestTheFilesTheIndexDoesNotTrackAreFoundAmongSomePaths(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".git/info/exclude", "ignored/.gitattributes\n")
	r.WriteFile("loose/.gitattributes", "x\n")
	r.WriteFile("ignored/.gitattributes", "x\n")
	r.CommitFile("tracked/.gitattributes", "x\n", "tracked")
	got, err := ReadUntrackedAmong(t.Context(), r.Root, []string{".gitattributes", "loose/.gitattributes", "ignored/.gitattributes", "tracked/.gitattributes", "none/.gitattributes"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"ignored/.gitattributes", "loose/.gitattributes"}; !slices.Equal(got, want) {
		t.Errorf("untracked = %q, want %q", got, want)
	}
	if none, err := ReadUntrackedAmong(t.Context(), r.Root, nil); err != nil || len(none) != 0 {
		t.Errorf("no path: %q, %v", none, err)
	}
	for _, bad := range [][]string{{""}, {"a\x00b"}, make([]string, MaxUntrackedAmong+1)} {
		if _, err := ReadUntrackedAmong(t.Context(), r.Root, bad); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// a name that looks like a pathspec is a file name
	r.WriteFile("*", "x\n")
	if got, err := ReadUntrackedAmong(t.Context(), r.Root, []string{"*"}); err != nil || !slices.Equal(got, []string{"*"}) {
		t.Errorf("a star: %q, %v", got, err)
	}
}
