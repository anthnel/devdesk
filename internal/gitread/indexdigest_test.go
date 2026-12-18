package gitread

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-33a (DEVDESK-935, D243): what the staged files were before a commit and after a hook failed is a digest of the index,
// read with `ls-files --stage -z` of the Read profile, which writes nothing (`write-tree` would: it takes index.lock and
// rewrites the index, measured). The contract the tests hold, for the code to be written against (`indexdigest.go`):
//
//	type IndexDigest struct{ Sum [32]byte; Entries int; Complete bool }
//	var maxIndexDigestOutput int64             // 16 MiB, lowered by a test
//	func ReadIndexDigest(ctx, repo) (IndexDigest, error)
//
// Sum is a SHA-256 over the entries the listing prints (mode, object, stage, path), never the stat data and never a file's
// content, so an index rewritten with the same entries has the same Sum (measured: a hook that edits an indexed file
// rewrites the index and leaves the digest as it was); Entries counts them; Complete is false when the listing was cut by
// the cap (the digest then says nothing) and the read is no error. ONE command, `ls-files`, 3 processes (it lists the
// configuration: it is not in noFilterForms).

func digestOf(t *testing.T, r *gitrepo.Repo) IndexDigest {
	t.Helper()
	d, err := ReadIndexDigest(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadIndexDigest: %v", err)
	}
	return d
}

func trackedCount(t *testing.T, r *gitrepo.Repo) int {
	t.Helper()
	out := rawGit(t, r, "ls-files", "--stage")
	return len(strings.Fields(strings.ReplaceAll(out, "\n", " "))) / 4
}

func TestTheDigestOfTheIndexIsStableAndCountsItsEntries(t *testing.T) {
	r := gitrepo.New(t)
	first, second := digestOf(t, r), digestOf(t, r)
	if !first.Complete || first.Entries == 0 || first.Sum == ([32]byte{}) {
		t.Fatalf("digest = %+v, want a complete digest of the entries of the index", first)
	}
	if first != second {
		t.Errorf("two reads of the same index gave %+v and %+v", first, second)
	}
	if want := trackedCount(t, r); first.Entries != want {
		t.Errorf("Entries = %d, want %d (the files `git ls-files --stage` lists)", first.Entries, want)
	}
}

func TestTheDigestOfAnIndexThatHoldsNothingIsCompleteAndEmpty(t *testing.T) {
	d := digestOf(t, gitrepo.Empty(t))
	if !d.Complete || d.Entries != 0 {
		t.Errorf("digest of an unborn repository = %+v, want complete with no entries", d)
	}
}

func TestTheDigestChangesWhenWhatIsStagedChanges(t *testing.T) {
	for name, mutate := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"a new file is staged": func(t *testing.T, r *gitrepo.Repo) {
			r.WriteFile("new.txt", "n\n")
			rawGit(t, r, "add", "--", "new.txt")
		},
		"the content of a staged file changes": func(t *testing.T, r *gitrepo.Repo) {
			r.WriteFile("README.md", "# staged again\n")
			rawGit(t, r, "add", "--", "README.md")
		},
		"a file is unstaged out of the index": func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "rm", "--cached", "-q", "--", "README.md")
		},
		"the mode of a file changes": func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-index", "--chmod=+x", "--", "README.md")
		},
		"a file is renamed in the index": func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "mv", "src/a.txt", "src/moved.txt")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			before := digestOf(t, r)
			mutate(t, r)
			if after := digestOf(t, r); after.Sum == before.Sum || !after.Complete {
				t.Errorf("the digest did not change: %+v then %+v", before, after)
			}
		})
	}
}

// What a hook does to the work tree, or to the dates of the files, is not what is staged: the digest says the same.
func TestTheDigestIsTheSameWhenOnlyTheWorkTreeChanges(t *testing.T) {
	r := gitrepo.New(t)
	before := digestOf(t, r)
	if !before.Complete || before.Entries == 0 {
		t.Fatalf("digest = %+v, want a complete digest to compare with", before)
	}
	r.WriteFile("README.md", "# reformatted by a hook\n")
	r.WriteFile("created-by-a-hook.txt", "x\n")
	if err := os.Remove(r.Path("src", "a.txt")); err != nil {
		t.Fatal(err)
	}
	if after := digestOf(t, r); after != before {
		t.Errorf("the digest moved with the work tree: %+v then %+v", before, after)
	}
}

// Measured (M16): a hook that edits an indexed file makes git rewrite the index (a new inode, new stat data) and the
// listing is the same. Comparing the bytes of .git/index would call that a change.
func TestTheDigestIsTheSameWhenTheIndexIsRewrittenWithTheSameEntries(t *testing.T) {
	skip.OnWindows(t, "the file system data of Windows carry no inode")
	r := gitrepo.New(t)
	rawGit(t, r, "status", "--porcelain")
	before := digestOf(t, r)
	if !before.Complete || before.Entries == 0 {
		t.Fatalf("digest = %+v, want a complete digest to compare with", before)
	}
	idx := r.Path(".git", "index")
	inode := func() uint64 {
		fi, err := os.Stat(idx)
		if err != nil {
			t.Fatal(err)
		}
		return inodeOf(t, fi)
	}
	was := inode()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(r.Path("src", "a.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	rawGit(t, r, "update-index", "--refresh")
	if inode() == was {
		t.Fatal("control: the refresh did not rewrite the index, so the test proves nothing")
	}
	if after := digestOf(t, r); after != before {
		t.Errorf("the digest moved with an index rewritten with the same entries: %+v then %+v", before, after)
	}
}

// Reading the index writes nothing: no new inode, the same bytes, no lock left (the control: a plain `git status` does
// rewrite it).
func TestReadIndexDigestWritesNothing(t *testing.T) {
	skip.OnWindows(t, "the file system data of Windows carry no inode")
	r := gitrepo.New(t)
	r.WriteFile("staged.txt", "s\n")
	rawGit(t, r, "add", "--", "staged.txt")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(r.Path("README.md"), later, later); err != nil { // an index a refresh would rewrite
		t.Fatal(err)
	}
	idx := r.Path(".git", "index")
	statOf := func() (uint64, int64, time.Time) {
		fi, err := os.Stat(idx)
		if err != nil {
			t.Fatal(err)
		}
		return inodeOf(t, fi), fi.Size(), fi.ModTime()
	}
	bytesBefore, _ := os.ReadFile(idx)
	ino, size, mtime := statOf()
	if d := digestOf(t, r); !d.Complete {
		t.Fatalf("digest = %+v, want a complete read (a read that did nothing proves nothing)", d)
	}
	for i := 0; i < 3; i++ {
		_ = digestOf(t, r)
	}
	bytesAfter, _ := os.ReadFile(idx)
	if i2, s2, m2 := statOf(); i2 != ino || s2 != size || !m2.Equal(mtime) || !bytes.Equal(bytesBefore, bytesAfter) {
		t.Error("ReadIndexDigest rewrote the index")
	}
	rawGit(t, r, "status", "--porcelain")
	if again, _ := os.ReadFile(idx); bytes.Equal(bytesBefore, again) {
		t.Error("control: a plain git status left the stale index as it was")
	}
	if _, err := os.Stat(r.Path(".git", "index.lock")); err == nil {
		t.Error("an index.lock is left")
	}
}

// While another git command holds the index lock, the read goes on (a hook may be running one) and leaves the lock alone.
func TestReadIndexDigestGoesOnWhileTheIndexLockIsHeld(t *testing.T) {
	r := gitrepo.Locked(t)
	lock := r.Path(".git", "index.lock")
	before, err := os.Stat(lock)
	if err != nil {
		t.Fatal(err)
	}
	if d := digestOf(t, r); !d.Complete || d.Entries == 0 {
		t.Errorf("digest under a lock = %+v, want a complete digest", d)
	}
	after, err := os.Stat(lock)
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the lock of the other command was touched: %v %v", after, err)
	}
}

// A listing past the cap is not a digest: it says so and is no error (the caller says "not checked").
func TestAListingPastTheCapIsNotACompleteDigest(t *testing.T) {
	r := gitrepo.New(t)
	if d := digestOf(t, r); !d.Complete {
		t.Fatalf("control: the digest is complete without the cap: %+v", d)
	}
	old := maxIndexDigestOutput
	maxIndexDigestOutput = 16
	t.Cleanup(func() { maxIndexDigestOutput = old })
	d, err := ReadIndexDigest(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadIndexDigest past the cap: %v, want no error and Complete = false", err)
	}
	if d.Complete {
		t.Errorf("digest = %+v: a cut listing must not be complete", d)
	}
}

func TestTheDigestIsReadFromOneListingOfThreeProcesses(t *testing.T) {
	r := gitrepo.New(t)
	tr := observed(t)
	_ = digestOf(t, r)
	events := tr.all()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"ls-files"}) || ProcessCount(events) != 3 {
		t.Errorf("commands %q, %d processes, want [ls-files] and 3", subs, ProcessCount(events))
	}
}

// A name is the repository's own text: a newline, an escape sequence or a non-UTF-8 byte in a path is read as a path
// (the listing is NUL-terminated) and moves no field of the digest.
func TestTheDigestSeesAHostilePathAsOneEntry(t *testing.T) {
	r := gitrepo.New(t)
	before := digestOf(t, r)
	for _, name := range []string{"a\nb.txt", "esc\x1b[31m.txt", "tab\there.txt"} {
		r.WriteFile(name, "x\n")
		rawGit(t, r, "add", "--", name)
	}
	after := digestOf(t, r)
	if after.Entries != before.Entries+3 || after.Sum == before.Sum {
		t.Errorf("digest = %+v then %+v, want three entries more", before, after)
	}
}

func TestReadIndexDigestOfAFolderThatIsNotARepositoryIsAnError(t *testing.T) {
	if d, err := ReadIndexDigest(t.Context(), gitrepo.NotARepository(t)); err == nil || d.Complete {
		t.Errorf("ReadIndexDigest = %+v, %v, want an error and nothing complete", d, err)
	}
}
