package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func readDiff(t *testing.T, r *gitrepo.Repo, req DiffRequest) Diff {
	t.Helper()
	d, err := ReadDiff(t.Context(), r.Root, req)
	if err != nil {
		t.Fatalf("ReadDiff: %v", err)
	}
	return d
}

func TestReadDiffOfTheThreeTargets(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "# changed in the work tree\n")
	r.WriteFile("src/a.txt", "changed and staged\n")
	rawGit(t, r, "add", "--", "src/a.txt")

	d := readDiff(t, r, DiffRequest{Target: DiffWorktree})
	if !strings.Contains(d.Text, "+# changed in the work tree") || strings.Contains(d.Text, "changed and staged") || d.Truncated {
		t.Errorf("worktree:\n%s", d.Text)
	}
	if d.Lines != strings.Count(d.Text, "\n") || d.Lines == 0 {
		t.Errorf("lines = %d", d.Lines)
	}
	d = readDiff(t, r, DiffRequest{Target: DiffStaged})
	if !strings.Contains(d.Text, "+changed and staged") || strings.Contains(d.Text, "in the work tree") {
		t.Errorf("staged:\n%s", d.Text)
	}
	d = readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: r.Head()})
	if !strings.Contains(d.Text, "b/src/b.txt") || !strings.Contains(d.Text, "+b") || strings.HasPrefix(d.Text, "\n") || strings.Contains(d.Text, "commit "+r.Head()) {
		t.Errorf("commit shows the diff and no header:\n%s", d.Text)
	}
	// a path limits the diff, and is a file name
	d = readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "README.md"})
	if !strings.Contains(d.Text, "README.md") || strings.Contains(d.Text, "a.txt") {
		t.Errorf("path:\n%s", d.Text)
	}
	if d := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: r.Head(), Path: "README.md"}); d.Text != "" || d.Lines != 0 {
		t.Errorf("a path the commit did not touch: %q", d.Text)
	}
}

func TestReadDiffOfARootAndOfAMergeCommit(t *testing.T) {
	r := gitrepo.New(t)
	h := branched(t, r)
	root := rawGit(t, r, "rev-list", "--max-parents=0", "HEAD")
	if d := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: root}); !strings.Contains(d.Text, "new file mode") || !strings.Contains(d.Text, "README.md") {
		t.Errorf("a root commit is a diff against nothing:\n%s", d.Text)
	}
	// a merge is compared with its first parent: what the side branch brought
	d := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: h["merge"]})
	if !strings.Contains(d.Text, "s1.txt") || !strings.Contains(d.Text, "s2.txt") || strings.Contains(d.Text, "m1.txt") {
		t.Errorf("merge against its first parent:\n%s", d.Text)
	}
}

func TestReadDiffContext(t *testing.T) {
	r := gitrepo.New(t)
	body := strings.Repeat("line\n", 40)
	r.CommitFile("long.txt", body, "long")
	r.WriteFile("long.txt", strings.Repeat("line\n", 20)+"middle\n"+strings.Repeat("line\n", 19))
	small := readDiff(t, r, DiffRequest{Target: DiffWorktree, Context: 1})
	large := readDiff(t, r, DiffRequest{Target: DiffWorktree, Context: 10})
	def := readDiff(t, r, DiffRequest{Target: DiffWorktree, Context: 0})
	if small.Lines >= def.Lines || def.Lines >= large.Lines {
		t.Errorf("context 1, default, 10: %d %d %d lines", small.Lines, def.Lines, large.Lines)
	}
}

// WholeFile shows every line of the file, the unchanged ones among the changed ones, for each target:
// one hunk of the whole file, and the same text as the default for a file that is added or removed.
func TestReadDiffWholeFile(t *testing.T) {
	r := gitrepo.New(t)
	body := strings.Repeat("line\n", 40)
	r.CommitFile("long.txt", body, "long")
	r.WriteFile("long.txt", strings.Repeat("line\n", 20)+"middle\n"+strings.Repeat("line\n", 19))
	specs := recordSpecs(t)

	hunks := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "long.txt"})
	whole := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "long.txt", WholeFile: true})
	if hunks.Lines >= 20 || whole.Lines != 5+41 || !strings.Contains(whole.Text, "@@ -1,40 +1,40 @@") || !strings.Contains(whole.Text, "-line\n+middle\n") {
		t.Errorf("work tree: %d lines (hunks mode %d):\n%s", whole.Lines, hunks.Lines, whole.Text)
	}
	if got := strings.Count(whole.Text, "\n line"); got != 39 {
		t.Errorf("%d unchanged lines shown, want 39", got)
	}

	// the number is the executor's and ours: the request cannot ask for another
	last := specs.all()[len(specs.all())-1]
	if !slices.Contains(last.Opts, "-U1000000") || slices.ContainsFunc(last.Opts, func(o string) bool { return strings.HasPrefix(o, "--unified") }) {
		t.Errorf("options %q", last.Opts)
	}
	a := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "long.txt", WholeFile: true, Context: 1})
	if a.Text != whole.Text {
		t.Error("a Context beside WholeFile changed the read")
	}

	// the index and a commit
	rawGit(t, r, "add", "--", "long.txt")
	if d := readDiff(t, r, DiffRequest{Target: DiffStaged, Path: "long.txt", WholeFile: true}); d.Lines != 46 {
		t.Errorf("staged: %d lines", d.Lines)
	}
	r.CommitFile("long.txt", strings.Repeat("line\n", 20)+"middle\n"+strings.Repeat("line\n", 19), "the edit")
	if d := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: r.Head(), Path: "long.txt", WholeFile: true}); d.Lines != 46 {
		t.Errorf("commit: %d lines", d.Lines)
	}
	// a commit: one hunk for the file it changed
	d := readDiff(t, r, DiffRequest{Target: DiffCommit, Commit: r.Head(), WholeFile: true})
	if strings.Count(d.Text, "@@ -1,40 +1,40 @@") != 1 || strings.Count(d.Text, "diff --git") != 1 {
		t.Errorf("commit:\n%s", d.Text)
	}

	// a file that is added or removed is the same diff as before
	r.WriteFile("fresh.txt", "one\ntwo\n")
	rawGit(t, r, "add", "--", "fresh.txt")
	if d, h := readDiff(t, r, DiffRequest{Target: DiffStaged, Path: "fresh.txt", WholeFile: true}), readDiff(t, r, DiffRequest{Target: DiffStaged, Path: "fresh.txt"}); d.Text != h.Text {
		t.Errorf("an added file:\n%s\nagainst\n%s", d.Text, h.Text)
	}
}

// a binary file and a submodule say what they are, whole file or not
func TestReadDiffWholeFileOfABinaryFileAndASubmodule(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.WriteFile("bin.dat", "a\x00c\n")
	if d := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "bin.dat", WholeFile: true}); !strings.Contains(d.Text, "Binary files") || strings.Contains(d.Text, "@@") {
		t.Errorf("binary:\n%s", d.Text)
	}
	r.Submodules["libs/sub"].CommitFile("lib2.txt", "x\n", "moves the submodule")
	if d := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "libs/sub", WholeFile: true}); !strings.Contains(d.Text, "Subproject commit") {
		t.Errorf("submodule:\n%s", d.Text)
	}
}

// a file longer than the cap is cut like any diff, and the cut is said
func TestReadDiffWholeFileIsBounded(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile("big.txt", strings.Repeat("a line that stays\n", 30000), "big")
	r.WriteFile("big.txt", strings.Repeat("a line that stays\n", 29999)+"changed\n")
	d := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "big.txt", WholeFile: true})
	if !d.Truncated || d.Lines != MaxDiffLines || len(d.Text) > MaxDiffBytes || strings.Contains(d.Text, "+changed") {
		t.Errorf("truncated=%v lines=%d len=%d", d.Truncated, d.Lines, len(d.Text))
	}
	if h := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "big.txt"}); h.Truncated || !strings.Contains(h.Text, "+changed") {
		t.Errorf("the changed lines alone fit: truncated=%v", h.Truncated)
	}
	// the text that is kept is whole lines of the file, in order
	if !strings.HasSuffix(d.Text, "\n") {
		t.Error("cut inside a line")
	}
}

// what the repository wrote in a file is the text of the diff, not understood by anything
func TestReadDiffKeepsTheContentRawAndUncolored(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("color.ui", "always")
	r.SetConfig("color.diff", "always")
	r.WriteFile("README.md", "esc\x1b[2Jseq\nbidi\u202e\nbad\xff\xfe\n")
	d := readDiff(t, r, DiffRequest{Target: DiffWorktree})
	if !strings.Contains(d.Text, "esc\x1b[2Jseq") || !strings.Contains(d.Text, "bad\xff\xfe") {
		t.Errorf("the content must reach the view as it is:\n%q", d.Text)
	}
}

// color.ui=always in the repository must not put an escape sequence of git's own in the text
func TestReadDiffIsNeverColoredByGit(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("color.ui", "always")
	r.SetConfig("color.diff", "always")
	r.WriteFile("README.md", "plain content\n")
	r.WriteFile("src/a.txt", "more\n")
	rawGit(t, r, "add", "--", "src/a.txt")
	for _, req := range []DiffRequest{{Target: DiffWorktree}, {Target: DiffStaged}, {Target: DiffCommit, Commit: r.Head()}} {
		d := readDiff(t, r, req)
		if d.Text == "" || strings.Contains(d.Text, "\x1b") {
			t.Errorf("%+v: %q", req, d.Text)
		}
	}
	// the control: this repository does make git color a diff
	if raw := rawGit(t, r, "diff"); !strings.Contains(raw, "\x1b") {
		t.Fatal("control: the configuration did not make git color its diff")
	}
}

func TestReadDiffOfABinaryFileAndASubmodule(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.WriteFile("bin.dat", "a\x00c\n")
	d := readDiff(t, r, DiffRequest{Target: DiffWorktree})
	if !strings.Contains(d.Text, "Binary files") {
		t.Errorf("binary:\n%s", d.Text)
	}
	sub := r.Submodules["libs/sub"]
	sub.CommitFile("lib2.txt", "x\n", "moves the submodule")
	d = readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "libs/sub"})
	if !strings.Contains(d.Text, "Subproject commit") {
		t.Errorf("submodule:\n%s", d.Text)
	}
}

func TestReadDiffPathsAreFileNames(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := gitrepo.New(t)
	out := filepath.Join(t.TempDir(), "x")
	hostile := []string{"-p", "--output=" + out, "*", ":(top)README.md", "--stat", "a b"}
	for _, n := range hostile {
		r.CommitFile(n, "one\n", "a file called "+n)
	}
	for _, n := range hostile {
		r.WriteFile(n, "two\n")
	}
	for _, n := range hostile {
		d := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: n})
		if !strings.Contains(d.Text, "+two") || strings.Count(d.Text, "diff --git") != 1 {
			t.Errorf("%q: the diff of that file only was expected:\n%s", n, d.Text)
		}
	}
	// a pathspec that is no file name matches nothing, instead of everything
	for _, n := range []string{"*", ":(top)nothing", ":/", ":(glob)**"} {
		if n == "*" {
			continue // a file called * exists above
		}
		if d := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: n}); d.Text != "" {
			t.Errorf("%q matched a file:\n%s", n, d.Text)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("%s was written", out)
	}
}

// a rename shows as the removal of the old name and the addition of the new one, whatever the
// names are: both are file names
func TestReadDiffOfARenameNamesBothHalves(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "mv", "--", "README.md", "-moved.md")
	d := readDiff(t, r, DiffRequest{Target: DiffStaged, Path: "-moved.md", From: "README.md"})
	if !strings.Contains(d.Text, "deleted file mode") || !strings.Contains(d.Text, "new file mode") || strings.Contains(d.Text, "a.txt") {
		t.Errorf("rename:\n%s", d.Text)
	}
	if only := readDiff(t, r, DiffRequest{Target: DiffStaged, Path: "-moved.md"}); strings.Contains(only.Text, "deleted file mode") {
		t.Errorf("the new name alone shows the removal:\n%s", only.Text)
	}
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffStaged, From: "README.md"}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("an old name with no path: %v", err)
	}
}

func TestReadDiffIsBounded(t *testing.T) {
	r := gitrepo.New(t)
	// 3 MB of changed lines
	r.WriteFile("README.md", strings.Repeat("a line of the new content of this file\n", 80000))
	d := readDiff(t, r, DiffRequest{Target: DiffWorktree})
	if !d.Truncated || len(d.Text) > MaxDiffBytes || len(d.Text) < MaxDiffBytes/2 || !strings.HasSuffix(d.Text, "\n") {
		t.Errorf("default cap: truncated=%v len=%d", d.Truncated, len(d.Text))
	}
	// the caps of the request
	d = readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxBytes: 5000})
	if !d.Truncated || len(d.Text) > 5000 || !strings.HasSuffix(d.Text, "\n") {
		t.Errorf("bytes: truncated=%v len=%d", d.Truncated, len(d.Text))
	}
	d = readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxLines: 30})
	if !d.Truncated || d.Lines != 30 || strings.Count(d.Text, "\n") != 30 {
		t.Errorf("lines: truncated=%v lines=%d", d.Truncated, d.Lines)
	}
	// a request never raises the cap
	d = readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxBytes: 1 << 30, MaxLines: 1 << 30})
	if !d.Truncated || len(d.Text) > MaxDiffBytes {
		t.Errorf("raised: %v %d", d.Truncated, len(d.Text))
	}
	// a diff that fits is not truncated, and neither is one that is exactly the cap
	small := readDiff(t, r, DiffRequest{Target: DiffWorktree, Path: "src/a.txt"})
	if small.Truncated || small.Text != "" {
		t.Errorf("small: %+v", small)
	}
	r.WriteFile("README.md", "# one line changed\n")
	whole := readDiff(t, r, DiffRequest{Target: DiffWorktree})
	exact := readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxBytes: int64(len(whole.Text)), MaxLines: whole.Lines})
	if exact.Truncated || exact.Text != whole.Text {
		t.Errorf("a diff of exactly the cap: truncated=%v", exact.Truncated)
	}
	if one := readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxLines: whole.Lines - 1}); !one.Truncated || one.Lines != whole.Lines-1 {
		t.Errorf("a diff one line over the cap: truncated=%v lines=%d", one.Truncated, one.Lines)
	}
	under := readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxBytes: int64(len(whole.Text)) - 1})
	if !under.Truncated {
		t.Error("a diff one byte over the cap is not whole")
	}
}

// a single line longer than the cap is cut on a character, never in the middle of one
func TestReadDiffCutsALongLineOnACharacter(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", strings.Repeat("é", 3000)+"\n")
	d := readDiff(t, r, DiffRequest{Target: DiffWorktree, MaxBytes: 1001})
	if !d.Truncated || !utf8.ValidString(d.Text) {
		t.Errorf("truncated=%v valid=%v", d.Truncated, utf8.ValidString(d.Text))
	}
}

func TestReadDiffRefusesWhatItCannotAnswer(t *testing.T) {
	r := gitrepo.New(t)
	for name, req := range map[string]DiffRequest{
		"no target":                  {},
		"an unknown target":          {Target: 9},
		"a commit with no hash":      {Target: DiffCommit},
		"a commit that is a name":    {Target: DiffCommit, Commit: "main"},
		"a commit that is an option": {Target: DiffCommit, Commit: "--output=/tmp/x"},
		"a hash on another target":   {Target: DiffWorktree, Commit: r.Head()},
	} {
		if _, err := ReadDiff(t.Context(), r.Root, req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: %v, want ErrInvalidRequest", name, err)
		}
	}
	specs := recordSpecs(t)
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffCommit, Commit: r.Head(), LazyFetchRisk: true}); !errors.Is(err, ErrWouldFetch) {
		t.Errorf("a diff that would fetch: %v", err)
	}
	if n := len(specs.all()); n != 0 {
		t.Errorf("%d commands were started for a request that is refused", n)
	}
}
