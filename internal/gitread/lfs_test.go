package gitread

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func lfsUse(t *testing.T, r *gitrepo.Repo) LFSUse {
	t.Helper()
	u, err := LFSInUse(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("LFSInUse: %v", err)
	}
	return u
}

// userConfig writes the user's own global configuration, which the executor reads through HOME.
func userConfig(t *testing.T, text string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A repository with no path routed to the filter is not a repository that uses LFS, whatever the
// configuration says.
func TestLFSInUseIsFalseWithoutTheAttribute(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("filter.lfs.smudge", "git-lfs smudge -- %f")
	u := lfsUse(t, r)
	if u.InUse() || u.Active() || u.Files != 0 || !u.Complete || u.Filter {
		t.Errorf("no attribute: %+v", u)
	}
}

// The attribute alone is the use (the criterion of the actions that stay out of an LFS repository);
// the filter is what makes git run a program for it.
func TestLFSInUseCountsTheTrackedPathsOfTheAttribute(t *testing.T) {
	r := gitrepo.WithLFS(t)
	u := lfsUse(t, r)
	if !u.InUse() || u.Files != 1 || !u.Complete {
		t.Errorf("one pointer file: %+v", u)
	}
	if u.Filter || u.Active() {
		t.Errorf("the harness declares no driver, so LFS is in use and does nothing: %+v", u)
	}
}

func TestLFSIsActiveWhenTheRepositoryDeclaresTheDriver(t *testing.T) {
	for _, key := range []string{"clean", "smudge", "process"} {
		t.Run(key, func(t *testing.T) {
			r := gitrepo.WithLFS(t)
			r.SetConfig("filter.lfs."+key, "git-lfs "+key)
			if u := lfsUse(t, r); u.Files != 1 || !u.Filter || !u.Active() {
				t.Errorf("filter.lfs.%s: %+v", key, u)
			}
		})
	}
}

func TestLFSIsActiveWhenTheUserDeclaresTheDriver(t *testing.T) {
	userConfig(t, "[filter \"lfs\"]\n\tsmudge = git-lfs smudge -- %f\n\trequired = true\n")
	r := gitrepo.WithLFS(t)
	if u := lfsUse(t, r); !u.Filter || !u.Active() || u.Files != 1 {
		t.Errorf("a global driver: %+v", u)
	}
}

// A key with no value, an empty value and another driver or another key of the lfs one declare nothing git runs.
func TestAFilterThatRunsNothingIsNotAFilter(t *testing.T) {
	userConfig(t, "[filter \"lfs\"]\n\trequired = true\n\tsmudge =\n\tclean\n[filter \"other\"]\n\tsmudge = x\n")
	r := gitrepo.WithLFS(t)
	if u := lfsUse(t, r); u.Files != 1 || u.Filter || u.Active() {
		t.Errorf("nothing declared: %+v", u)
	}
}

// Only the filter attribute counts: another value, another attribute with the value lfs and an
// unset or unspecified filter are no use of it.
func TestOnlyTheFilterAttributeWithTheValueLFSCounts(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.a filter=lfs\n*.b filter=other\n*.c diff=lfs\n*.d -filter\n*.e filter=lfs2\n*.f filter=lfs\n")
	for _, n := range []string{"x.a", "x.b", "x.c", "x.d", "x.e", "x.f", "x.g"} {
		r.WriteFile(n, n+"\n")
	}
	r.Git("add", "-A")
	if u := lfsUse(t, r); u.Files != 2 || !u.Complete {
		t.Errorf("x.a and x.f only: %+v", u)
	}
}

// An untracked file is not a tracked path.
func TestAnUntrackedPathIsNotCounted(t *testing.T) {
	r := gitrepo.WithLFS(t)
	r.WriteFile("assets/other.bin", "x\n")
	if u := lfsUse(t, r); u.Files != 1 {
		t.Errorf("an untracked .bin: %+v", u)
	}
}

// A path is exact whatever it holds: a space, a line feed, a quote and a non-ASCII name go through the
// NUL-separated input and output.
func TestAwkwardPathsAreCountedExactly(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\n")
	names := []string{"a b.bin", "line\nfeed.bin", "q\"uote.bin", "é/ü.bin", "-dash.bin", "plain.txt"}
	for _, n := range names {
		r.WriteFile(n, "x\n")
	}
	r.Git("add", "-A")
	if u := lfsUse(t, r); u.Files != 5 || !u.Complete {
		t.Errorf("five .bin: %+v", u)
	}
}

// A repository with more paths than the cap is examined up to the cap and says so: the count is a lower bound
// and the filter is read, since the examination did not settle it.
func TestARepositoryOverTheCapIsNotComplete(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\n")
	for i := 0; i < 6; i++ {
		r.WriteFile("f"+strconv.Itoa(i)+".bin", "x\n")
	}
	r.SetConfig("filter.lfs.smudge", "git-lfs smudge")
	r.Git("add", "-A")
	old := maxLFSPaths
	t.Cleanup(func() { maxLFSPaths = old })
	maxLFSPaths = 4 // .gitattributes, README.md, f0, f1
	u := lfsUse(t, r)
	if u.Complete || u.Files != 2 || !u.Filter || !u.Active() {
		t.Errorf("four of seven paths: %+v", u)
	}
}

// An incomplete examination that found nothing is read as the worst case when the driver is declared,
// and as nothing when it is not.
func TestAnIncompleteExaminationWithNothingFoundDependsOnTheFilter(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 6; i++ {
		r.WriteFile("f"+strconv.Itoa(i)+".txt", "x\n")
	}
	r.Git("add", "-A")
	old := maxLFSPaths
	t.Cleanup(func() { maxLFSPaths = old })
	maxLFSPaths = 2
	if u := lfsUse(t, r); u.Complete || u.Files != 0 || u.Filter || u.Active() {
		t.Errorf("no driver: %+v", u)
	}
	r.SetConfig("filter.lfs.clean", "git-lfs clean")
	if u := lfsUse(t, r); u.Complete || u.Files != 0 || !u.Filter || !u.Active() {
		t.Errorf("a driver: %+v", u)
	}
}

// git stopped at the cap on the listing or on the attributes: what was read is whole records only and the answer
// is not complete.
func TestAnOutputCutByACapIsNotComplete(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\n")
	for i := 0; i < 40; i++ {
		r.WriteFile("assets/file-"+strconv.Itoa(i)+".bin", "x\n")
	}
	r.Git("add", "-A")
	for name, cap := range map[string]*int64{"listing": &maxLFSListOutput, "attributes": &maxLFSAttrOutput} {
		t.Run(name, func(t *testing.T) {
			old := *cap
			t.Cleanup(func() { *cap = old })
			*cap = 400
			u := lfsUse(t, r)
			if u.Complete || u.Files <= 0 || u.Files >= 40 {
				t.Errorf("cut %s: %+v", name, u)
			}
		})
	}
}

func TestWholeRecordsDropsWhatACapCutAndBoundsTheCount(t *testing.T) {
	for _, c := range []struct {
		in    string
		limit int
		want  string
		over  bool
	}{
		{"", 5, "", false},
		{"a\x00b\x00", 5, "a\x00b\x00", false},
		{"a\x00b\x00c", 5, "a\x00b\x00", false},
		{"a\x00b\x00c\x00", 2, "a\x00b\x00", true},
		{"a\x00b\x00", 2, "a\x00b\x00", false},
		{"half", 5, "", false},
	} {
		got, over := wholeRecords(c.in, c.limit)
		if got != c.want || over != c.over {
			t.Errorf("wholeRecords(%q, %d) = %q, %v; want %q, %v", c.in, c.limit, got, over, c.want, c.over)
		}
	}
}

func TestCountLFSReadsOnlyWholeTriples(t *testing.T) {
	for _, c := range []struct {
		out  string
		want int
	}{
		{"", 0},
		{"a.bin\x00filter\x00lfs\x00", 1},
		{"a.bin\x00diff\x00lfs\x00a.bin\x00filter\x00lfs\x00b.txt\x00text\x00auto\x00", 1},
		{"a.bin\x00filter\x00lfs\x00b.bin\x00filter\x00lf", 1}, // a record cut by a cap
		{"a.bin\x00filter\x00lfs\x00b.bin\x00filter\x00lfs", 1},
		{"a.bin\x00filter\x00lfs", 0},
		{"\x00filter\x00lfs\x00", 0},
		{"a\x00filter\x00lfs\x00b\x00filter\x00lfs\x00", 2},
		{"a\x00filter\x00lfs2\x00", 0},
	} {
		if got := countLFS(c.out); got != c.want {
			t.Errorf("countLFS(%q) = %d, want %d", c.out, got, c.want)
		}
	}
}

func FuzzCountLFS(f *testing.F) {
	f.Add("a.bin\x00filter\x00lfs\x00")
	f.Add("a\x00filter\x00lfs\x00b\x00x")
	f.Fuzz(func(t *testing.T, s string) {
		n := countLFS(s)
		if n < 0 || n > strings.Count(s, "\x00")/2+1 {
			t.Errorf("countLFS(%q) = %d", s, n)
		}
	})
}

// Reading how LFS is used starts no program of the repository: the three programs of the driver
// are declared in the repository, the stat data of the tracked pointer file is stale so that git
// would run the clean filter on a status (the control), and the read leaves the sentinel silent.
// The user's own file is the executor's matrix (gitexec).
func TestLFSInUseRunsNoProgramOfTheDriver(t *testing.T) {
	skip.OnWindows(t, "the sentinel is a shell script")
	r := gitrepo.WithLFS(t)
	s := gitrepo.NewSentinel(t)
	for _, k := range []string{"clean", "smudge", "process"} {
		r.SetConfig("filter.lfs."+k, s.Script())
	}
	past := time.Unix(1_000_000_000, 0)
	if err := os.Chtimes(r.Path("assets", "model.bin"), past, past); err != nil {
		t.Fatal(err)
	}
	r.Try("status", "--porcelain")
	s.SentinelExists(t) // the control: git does start the driver
	s.Reset()
	if u := lfsUse(t, r); u.Files != 1 || !u.Filter {
		t.Errorf("%+v", u)
	}
	readEverything(t, r)
	s.NoSentinel(t)
}

// An unmerged path has three entries in the index and is one path: during a conflict the count is exact.
func TestAConflictedPathIsCountedOnce(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\n")
	r.CommitFile("conflict.bin", "base\n", "base")
	r.CommitFile("other.bin", "other\n", "second")
	r.Git("checkout", "-q", "-b", "side")
	r.CommitFile("conflict.bin", "side\n", "side")
	r.Git("checkout", "-q", "main")
	r.CommitFile("conflict.bin", "main\n", "main")
	if res := r.Try("merge", "side"); res.Err == nil {
		t.Fatal("the merge did not conflict")
	}
	if got := strings.Count(r.Git("ls-files", "--cached", "--", "conflict.bin"), "conflict.bin"); got != 3 {
		t.Fatalf("the control: the index holds %d entries of the path, want 3", got)
	}
	if u := lfsUse(t, r); u.Files != 2 || !u.Complete {
		t.Errorf("conflict.bin and other.bin: %+v", u)
	}
}
