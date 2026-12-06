package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func readCommitFiles(t *testing.T, r *gitrepo.Repo, req CommitFilesRequest) CommitFiles {
	t.Helper()
	got, err := ReadCommitFiles(t.Context(), r.Root, req)
	if err != nil {
		t.Fatalf("ReadCommitFiles: %v", err)
	}
	return got
}

// commitAll records every change of the work tree as one commit and returns its hash.
func commitAll(t *testing.T, r *gitrepo.Repo, message string) string {
	t.Helper()
	rawGit(t, r, "add", "-A")
	rawGit(t, r, "commit", "-q", "--allow-empty", "-m", message)
	return r.Head()
}

// byPath indexes the files of a result by path.
func filesByPath(c CommitFiles) map[string]CommitFile {
	out := map[string]CommitFile{}
	for _, f := range c.Files {
		out[f.Path] = f
	}
	return out
}

func TestReadCommitFilesNamesEveryKindOfChange(t *testing.T) {
	skip.OnWindows(t, "a symbolic link needs a privilege there")
	r := gitrepo.New(t)
	base := strings.Repeat("a line of a file that is long enough to be found again\n", 12)
	r.CommitFile("renamed-from.txt", base, "to be renamed")
	r.CommitFile("source.txt", base+"one\n", "to be copied")
	r.CommitFile("gone.txt", "bye\n", "to be deleted")
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.CommitFile("link-me.txt", "plain\n", "to become a link")

	rawGit(t, r, "mv", "renamed-from.txt", "renamed-to.txt")
	r.WriteFile("renamed-to.txt", base+"an added line\n")
	r.WriteFile("source.txt", base+"one\ntwo\n")
	r.WriteFile("copy.txt", base+"one\n") // a copy of what source.txt was
	rawGit(t, r, "rm", "-q", "gone.txt")
	r.WriteFile("bin.dat", "a\x00c\n")
	r.WriteFile("new.txt", "brand new\n")
	rawGit(t, r, "rm", "-q", "link-me.txt")
	if err := os.Symlink("new.txt", filepath.Join(r.Root, "link-me.txt")); err != nil {
		t.Fatal(err)
	}
	commit := commitAll(t, r, "every kind of change")

	rec := recordSpecs(t)
	got := readCommitFiles(t, r, CommitFilesRequest{Commit: commit})
	files := filesByPath(got)
	want := map[string]CommitFile{
		"renamed-to.txt": {Status: 'R', From: "renamed-from.txt"},
		"source.txt":     {Status: 'M'},
		"copy.txt":       {Status: 'C', From: "source.txt"},
		"gone.txt":       {Status: 'D'},
		"bin.dat":        {Status: 'M'},
		"new.txt":        {Status: 'A'},
		"link-me.txt":    {Status: 'T'},
	}
	if got.Total != len(want) || len(got.Files) != len(want) || got.Truncated || got.Hidden() != 0 {
		t.Fatalf("total=%d files=%d truncated=%v: %+v", got.Total, len(got.Files), got.Truncated, got.Files)
	}
	for path, w := range want {
		f, ok := files[path]
		if !ok || f.Status != w.Status || f.From != w.From || f.Path != path {
			t.Errorf("%s: %+v, want %+v", path, f, w)
		}
		if (w.Status == 'R' || w.Status == 'C') && (f.Score < 50 || f.Score > 100) {
			t.Errorf("%s: score %d", path, f.Score)
		}
		if w.Status != 'R' && w.Status != 'C' && f.Score != 0 {
			t.Errorf("%s: score %d on a status with none", path, f.Score)
		}
	}
	// one command of the Read profile, the log of the commit
	specs := rec.all()
	if len(specs) != 1 || specs[0].Sub != "log" || specs[0].Profile != gitexec.Read || specs[0].MaxOut == 0 {
		t.Errorf("specs = %+v", specs)
	}
}

func TestReadCommitFilesOfARootCommitAndAnEmptyOne(t *testing.T) {
	r := gitrepo.New(t)
	root := rawGit(t, r, "rev-list", "--max-parents=0", "HEAD")
	got := readCommitFiles(t, r, CommitFilesRequest{Commit: root})
	if got.Total == 0 {
		t.Fatal("a root commit is a change against nothing")
	}
	for _, f := range got.Files {
		if f.Status != 'A' {
			t.Errorf("%+v in a root commit", f)
		}
	}
	empty := commitAll(t, r, "nothing changed")
	if got := readCommitFiles(t, r, CommitFilesRequest{Commit: empty}); got.Total != 0 || len(got.Files) != 0 || got.Truncated {
		t.Errorf("an empty commit: %+v", got)
	}
}

// the settings of the repository and of the user do not change what is read
func TestReadCommitFilesIgnoresTheConfigurationOfLog(t *testing.T) {
	r := gitrepo.New(t)
	h := branched(t, r)
	root := rawGit(t, r, "rev-list", "--max-parents=0", "HEAD")
	plain := func(commit string) []CommitFile {
		return readCommitFiles(t, r, CommitFilesRequest{Commit: commit}).Files
	}
	wantRoot, wantMerge := plain(root), plain(h["merge"])
	for key, value := range map[string]string{
		"log.showRoot": "false", "log.diffMerges": "off", "diff.renames": "false", "diff.relative": "true",
		"color.ui": "always", "core.quotePath": "true", "log.follow": "true", "diff.noprefix": "true",
	} {
		r.SetConfig(key, value)
		for commit, want := range map[string][]CommitFile{root: wantRoot, h["merge"]: wantMerge} {
			got := plain(commit)
			if len(got) != len(want) || len(got) == 0 {
				t.Errorf("%s=%s: %+v, want %+v", key, value, got, want)
			}
		}
		r.UnsetConfig(key)
	}
}

// a merge is compared with its first parent: what the side branch brought, and not what main did
func TestReadCommitFilesOfAMergeIsAgainstItsFirstParent(t *testing.T) {
	r := gitrepo.New(t)
	h := branched(t, r)
	got := filesByPath(readCommitFiles(t, r, CommitFilesRequest{Commit: h["merge"]}))
	if len(got) != 2 || got["s1.txt"].Status != 'A' || got["s2.txt"].Status != 'A' {
		t.Errorf("merge: %+v", got)
	}
	// the other side of the same merge is NOT listed, and it is what the diff of the viewer shows too
	diff := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: h["merge"]})
	if !strings.Contains(diff.Text, "s1.txt") || strings.Contains(diff.Text, "m1.txt") {
		t.Errorf("the diff and the list disagree:\n%s", diff.Text)
	}
	// an octopus merge too: the first parent only
	rawGit(t, r, "branch", "o1", h["base"])
	rawGit(t, r, "branch", "o2", h["base"])
	rawGit(t, r, "checkout", "-q", "o1")
	r.CommitFile("o1.txt", "o1\n", "o1")
	rawGit(t, r, "checkout", "-q", "o2")
	r.CommitFile("o2.txt", "o2\n", "o2")
	rawGit(t, r, "checkout", "-q", "main")
	rawGit(t, r, "merge", "-q", "--no-ff", "-m", "octopus", "o1", "o2")
	octo := filesByPath(readCommitFiles(t, r, CommitFilesRequest{Commit: r.Head()}))
	if len(octo) != 2 || octo["o1.txt"].Status != 'A' || octo["o2.txt"].Status != 'A' {
		t.Errorf("octopus: %+v", octo)
	}
}

func TestReadCommitFilesOfASubmoduleBump(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	r.Submodules["libs/sub"].CommitFile("lib2.txt", "x\n", "moves the submodule")
	rawGit(t, r, "add", "libs/sub")
	commit := commitAll(t, r, "bump the submodule")
	got := readCommitFiles(t, r, CommitFilesRequest{Commit: commit})
	if len(got.Files) != 1 || got.Files[0].Path != "libs/sub" || got.Files[0].Status != 'M' {
		t.Errorf("%+v", got.Files)
	}
}

// every name is a name: nothing in it is read as an option, a pathspec or a quoting
func TestReadCommitFilesKeepsHostileNamesRaw(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	out := filepath.Join(t.TempDir(), "x")
	names := []string{
		"-x", "--output=" + out, ":(top)f", "*", "é à 日本語.txt", "esc\x1b[2Jseq.txt", "line\nfeed.txt",
		"bidi\u202e.txt", "tab\there.txt", "\"quoted\".txt", strings.Repeat("d/", 100) + strings.Repeat("n", 90),
	}
	for _, n := range names {
		r.WriteFile(n, "content of "+n+"\n")
	}
	commit := commitAll(t, r, "awkward names")
	got := filesByPath(readCommitFiles(t, r, CommitFilesRequest{Commit: commit}))
	for _, n := range names {
		if f, ok := got[n]; !ok || f.Status != 'A' {
			t.Errorf("%q is not listed as added: %+v", n, f)
		}
	}
	if len(got) != len(names) {
		t.Errorf("%d files, want %d", len(got), len(names))
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("%s was written", out)
	}
}

func TestReadCommitFilesIsBoundedAndSaysSo(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 12; i++ {
		r.WriteFile("many/f"+string(rune('a'+i))+".txt", "x\n")
	}
	commit := commitAll(t, r, "twelve files")
	got := readCommitFiles(t, r, CommitFilesRequest{Commit: commit, MaxFiles: 5})
	if len(got.Files) != 5 || got.Total != 12 || got.Hidden() != 7 || got.Truncated {
		t.Errorf("a lowered cap: files=%d total=%d hidden=%d truncated=%v", len(got.Files), got.Total, got.Hidden(), got.Truncated)
	}
	// a request never raises the cap
	if got := readCommitFiles(t, r, CommitFilesRequest{Commit: commit, MaxFiles: 1 << 30}); len(got.Files) != 12 {
		t.Errorf("%d files", len(got.Files))
	}
	// an output that git was stopped on: the records read are whole, the count is a lower bound
	old := maxCommitFilesOutput
	t.Cleanup(func() { maxCommitFilesOutput = old })
	maxCommitFilesOutput = 60
	got = readCommitFiles(t, r, CommitFilesRequest{Commit: commit})
	if !got.Truncated || got.Total == 0 || got.Total >= 12 || len(got.Files) != got.Total {
		t.Errorf("cut output: %+v", got)
	}
	for _, f := range got.Files {
		if f.Status != 'A' || !strings.HasPrefix(f.Path, "many/f") || len(f.Path) != len("many/fa.txt") {
			t.Errorf("a record that was cut was kept: %+v", f)
		}
	}
}

func TestReadCommitFilesRefusesWhatItCannotAnswer(t *testing.T) {
	r := gitrepo.New(t)
	for name, req := range map[string]CommitFilesRequest{
		"no commit":               {},
		"a name":                  {Commit: "main"},
		"an option":               {Commit: "--output=/tmp/x"},
		"a short hash":            {Commit: r.Head()[:12]},
		"an upper case hash":      {Commit: strings.ToUpper(r.Head())},
		"a revision expression":   {Commit: r.Head() + "~1"},
		"a hash with a lower tip": {Commit: r.Head() + "a"},
	} {
		if _, err := ReadCommitFiles(t.Context(), r.Root, req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: %v, want ErrInvalidRequest", name, err)
		}
	}
	rec := recordSpecs(t)
	if _, err := ReadCommitFiles(t.Context(), r.Root, CommitFilesRequest{Commit: r.Head(), LazyFetchRisk: true}); !errors.Is(err, ErrWouldFetch) {
		t.Errorf("a list that would fetch: %v", err)
	}
	if n := len(rec.all()); n != 0 {
		t.Errorf("%d commands were started for a request that is refused", n)
	}
	// a hash git does not have is a failure of the read, with a fixed sentence
	_, err := ReadCommitFiles(t.Context(), r.Root, CommitFilesRequest{Commit: strings.Repeat("a", 40)})
	var re *ReadError
	if !errors.As(err, &re) || re.Op != "commit files" {
		t.Errorf("an unknown commit: %v", err)
	}
}

// the opening of a repository starts no command for this read, and one list is two processes
func TestReadCommitFilesCostsOneCommandAndTwoProcesses(t *testing.T) {
	r := gitrepo.New(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	readCommitFiles(t, r, CommitFilesRequest{Commit: r.Head()})
	stop()
	if n := ProcessCount(events); n != 2 || len(events) != 2 {
		t.Errorf("%d events, %d processes: %+v", len(events), n, events)
	}
}

func TestParseCommitFiles(t *testing.T) {
	tok := func(s ...string) string { return strings.Join(s, "\x00") + "\x00" }
	for name, tc := range map[string]struct {
		out       string
		cut       bool
		max       int
		wantTotal int
		wantFiles int
		err       bool
	}{
		"empty":                  {out: "", max: 10},
		"one":                    {out: tok("M", "a"), max: 10, wantTotal: 1, wantFiles: 1},
		"rename and copy":        {out: tok("R100", "a", "b", "C075", "c", "d", "D", "e"), max: 10, wantTotal: 3, wantFiles: 3},
		"capped":                 {out: tok("A", "a", "A", "b", "A", "c"), max: 2, wantTotal: 3, wantFiles: 2},
		"cut in a path":          {out: tok("A", "a") + "A\x00bb", cut: true, max: 10, wantTotal: 1, wantFiles: 1},
		"cut before the new":     {out: tok("A", "a", "R090", "old"), cut: true, max: 10, wantTotal: 1, wantFiles: 1},
		"cut in a status":        {out: tok("A", "a") + "R0", cut: true, max: 10, wantTotal: 1, wantFiles: 1},
		"not cut, no end":        {out: "M\x00a", max: 10, err: true},
		"not cut, a missing new": {out: tok("R090", "old"), max: 10, err: true},
		"an unknown status":      {out: tok("X", "a"), max: 10, err: true},
		"a status with a score":  {out: tok("M100", "a"), max: 10, err: true},
		"a rename with no score": {out: tok("R", "a", "b"), max: 10, err: true},
		"a score out of range":   {out: tok("R101", "a", "b"), max: 10, err: true},
		"a signed score":         {out: tok("R+10", "a", "b"), max: 10, err: true},
		"an empty path":          {out: tok("M", ""), max: 10, err: true},
		"an empty old path":      {out: tok("R100", "", "b"), max: 10, err: true},
		"a path as a status":     {out: tok("M", "a", "b", "c"), max: 10, err: true},
		"a lower case status":    {out: tok("m", "a"), max: 10, err: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseCommitFiles(tc.out, tc.max, tc.cut)
			if (err != nil) != tc.err {
				t.Fatalf("err = %v", err)
			}
			if tc.err {
				if !errors.Is(err, ErrUnexpectedOutput) || got.Total != 0 || got.Files != nil {
					t.Errorf("an error returns nothing: %+v %v", got, err)
				}
				return
			}
			if got.Total != tc.wantTotal || len(got.Files) != tc.wantFiles || got.Truncated != tc.cut {
				t.Errorf("%+v", got)
			}
		})
	}
}

// The detection of copies compares every added file with every modified one, so its cost grows with the
// square of their number, and diff.renameLimit, which bounds it, is a setting of the repository. The Read
// profile sets it, so a repository that raises it to its maximum cannot make the list take as long as the
// timeout of the profile (30 s): 3000 modified and 3000 near-identical added files take well under it.
func TestReadCommitFilesIsBoundedWhateverTheRenameLimitOfTheRepositoryIs(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a commit of 6000 files")
	}
	r := gitrepo.New(t)
	r.SetConfig("diff.renameLimit", "32767")
	const n = 3000
	body := func(i int) string {
		var b strings.Builder
		for l := 0; l < 40; l++ {
			b.WriteString("line " + strconv.Itoa(i*40+l) + " of a file that is similar to the others\n")
		}
		return b.String()
	}
	for i := 0; i < n; i++ {
		r.WriteFile("src/f"+strconv.Itoa(i)+".txt", body(i))
	}
	commitAll(t, r, "the sources")
	for i := 0; i < n; i++ {
		r.WriteFile("src/f"+strconv.Itoa(i)+".txt", body(i)+"one more line\n")
		r.WriteFile("copy/f"+strconv.Itoa(i)+".txt", body(i)+"another line\n")
	}
	commit := commitAll(t, r, "modify every source and add a near copy of each")

	start := time.Now()
	got := readCommitFiles(t, r, CommitFilesRequest{Commit: commit})
	took := time.Since(start)
	if got.Total != 2*n || got.Truncated {
		t.Errorf("total=%d truncated=%v, want %d", got.Total, got.Truncated, 2*n)
	}
	if took > 10*time.Second {
		t.Errorf("the list took %v: the detection of copies is not bounded", took)
	}
	// past the limit the files are plain additions, which is what the list says of them
	added := 0
	for _, f := range got.Files {
		if f.Status == 'A' {
			added++
		}
	}
	if added != n {
		t.Errorf("%d added, want %d: the detection ran past its limit", added, n)
	}
	t.Logf("the list of %d files took %v", got.Total, took)
}
