package gitexec

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The executor's half of the index digest of a commit (GG-33a, DEVDESK-935, step 5): a commit that ran hooks is judged
// by whether the staged files changed, which is the digest of `git ls-files --stage -z`. `write-tree` cannot be the
// probe (measured: it takes index.lock and rewrites the index), `ls-files --stage` writes nothing. The contract:
//
//   - `--stage` (and its short form `-s`) is in the `ls-files` rule of the Read profile (it already is: this test pins it);
//   - nothing else of the rule widens for it, and no other profile gets `ls-files`;
//   - the form is NOT in noFilterForms: ls-files reads the index and, with some options, the work tree, so it keeps the
//     listing of the configuration (3 processes), the default of the table;
//   - the output is `<mode> SP <object> SP <stage> TAB <path> NUL` per entry with -z, and the read leaves the index alone.

// the options the ls-files rule of the Read profile lists today, for the test to notice any that joins
var lsFilesOptions = []string{"--cached", "--deduplicate", "--deleted", "--directory", "--eol", "--error-unmatch",
	"--exclude-standard", "--full-name", "--ignored", "--modified", "--no-empty-directory", "--others", "--stage",
	"-c", "-d", "-m", "-s", "-z"}

func TestLsFilesStageIsAllowedAndOnlyThat(t *testing.T) {
	if !Allows(Read, "ls-files") {
		t.Fatal("the Read profile does not list ls-files")
	}
	for _, p := range []Profile{WriteLocal, Network, Commit} {
		if Allows(p, "ls-files") {
			t.Errorf("%s lists ls-files: a read is the Read profile's", p)
		}
	}
	rl, ok := rules[Read]["ls-files"]
	if !ok {
		t.Fatal("no ls-files rule")
	}
	var got []string
	for n := range rl.opts {
		got = append(got, n)
	}
	sort.Strings(got)
	if !slices.Equal(got, lsFilesOptions) {
		t.Errorf("the ls-files options are %v, want %v: widening this rule is a decision, not a side effect of GG-33a", got, lsFilesOptions)
	}
	for _, o := range []string{"--stage", "-s"} {
		if _, ok := rl.opts[o]; !ok {
			t.Errorf("%s is not in the ls-files rule", o)
		}
	}
	// what would write, show a content or reach another repository stays out
	for _, o := range []string{"--with-tree", "--recurse-submodules", "--resolve-undo", "--sparse", "--format", "--abbrev", "--debug", "--unmerged", "-u", "-o", "-i", "-k", "--killed", "--exclude-from", "--exclude-per-directory", "--exclude", "--pathspec-from-file", "--no-index"} {
		if _, ok := rl.opts[o]; ok {
			t.Errorf("%s is in the ls-files rule", o)
		}
	}
}

func TestLsFilesIsNotAFormWithoutAListing(t *testing.T) {
	if noFilterForms["ls-files"] {
		t.Error("ls-files is in noFilterForms: it keeps the listing of the configuration (3 processes), the default of the table")
	}
	if !listsConfig(Read, "ls-files") {
		t.Error("a Read ls-files does not list the configuration")
	}
}

func TestLsFilesStageReadsTheIndexAndWritesNothing(t *testing.T) {
	skip.OnWindows(t, "inodes and modes of the index are a POSIX notion")
	r := newRepo(t)
	r.WriteFile("dir/sub file.txt", "one\n")
	r.WriteFile("nl\nname.txt", "two\n")
	r.Git("add", "--", "dir/sub file.txt", "nl\nname.txt")
	index := filepath.Join(r.GitDir, "index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	bytesBefore, _ := os.ReadFile(index)

	// the index lock is held: a write would fail, a read must not
	lock := filepath.Join(r.GitDir, "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(lock) })

	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "ls-files", Opts: []string{"--stage", "-z"}})
	if err != nil {
		t.Fatalf("ls-files --stage -z with the index locked: %v\n%s", err, res.Stderr)
	}
	if res.Processes != 3 {
		t.Errorf("Processes = %d, want 3: the check, the listing of the configuration and the command", res.Processes)
	}
	entries := strings.Split(strings.TrimSuffix(res.Stdout, "\x00"), "\x00")
	var paths []string
	for _, e := range entries {
		meta, path, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || len(f[1]) < 40 || f[2] != "0" {
			t.Fatalf("entry %q is not `<mode> <object> <stage>\\t<path>`", e)
		}
		paths = append(paths, path)
	}
	for _, want := range []string{"dir/sub file.txt", "nl\nname.txt"} {
		if !slices.Contains(paths, want) {
			t.Errorf("paths %q lack %q: -z must give names raw", paths, want)
		}
	}
	after, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Error("the index file was replaced or touched by a read")
	}
	if bytesAfter, _ := os.ReadFile(index); !bytes.Equal(bytesBefore, bytesAfter) {
		t.Error("the bytes of the index changed")
	}
}

// the digest is of the staged files: a change of the work tree only does not change what --stage says (measured, M16)
func TestLsFilesStageDoesNotSeeTheWorkTreeChange(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("a.txt", "one\n")
	r.Git("add", "--", "a.txt")
	read := func() string {
		return mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "ls-files", Opts: []string{"--stage", "-z"}}).Stdout
	}
	staged := read()
	r.WriteFile("a.txt", "one\nand a change nobody staged\n")
	r.WriteFile("created.txt", "new\n")
	if got := read(); got != staged {
		t.Errorf("--stage changed with the work tree only:\n%q\n%q", staged, got)
	}
	r.WriteFile("b.txt", "two\n")
	r.Git("add", "--", "b.txt")
	if got := read(); got == staged {
		t.Error("--stage did not change when a file was staged")
	}
}
