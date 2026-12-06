package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
)

// The basis of a write (GG-10): what the display showed, as a value that is compared. The digest of
// the status must not depend on the order git printed the entries in, must change when anything the
// view shows changes, and must say what the read did not keep.

func file(path string, index, worktree byte) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileOrdinary, Index: index, Worktree: worktree, Path: path}
}

func status(files ...gitread.StatusFile) gitread.Status {
	return gitread.Status{Files: files, Total: len(files)}
}

func TestTheDigestOfAStatusDoesNotDependOnTheOrderOfTheEntries(t *testing.T) {
	a := status(file("a.txt", '.', 'M'), file("b.txt", 'A', '.'), file("dir/c.txt", 'M', 'M'))
	b := status(file("dir/c.txt", 'M', 'M'), file("a.txt", '.', 'M'), file("b.txt", 'A', '.'))
	if DigestOf(a) != DigestOf(b) {
		t.Error("two orders of the same entries have two digests")
	}
	// the input is not reordered: the view keeps showing the order git printed
	if a.Files[0].Path != "a.txt" || b.Files[0].Path != "dir/c.txt" {
		t.Error("DigestOf sorted the status in place")
	}
}

// Everything the Changes level shows is in the digest.
func TestTheDigestChangesWithEverythingTheViewShows(t *testing.T) {
	base := status(file("a.txt", '.', 'M'), file("b.txt", 'A', '.'))
	want := DigestOf(base)
	for name, changed := range map[string]gitread.Status{
		"a file appears":     status(file("a.txt", '.', 'M'), file("b.txt", 'A', '.'), file("c.txt", '.', 'M')),
		"a file goes":        status(file("a.txt", '.', 'M')),
		"a path changes":     status(file("a.txt", '.', 'M'), file("b2.txt", 'A', '.')),
		"the index letter":   status(file("a.txt", 'M', 'M'), file("b.txt", 'A', '.')),
		"the work tree one":  status(file("a.txt", '.', 'D'), file("b.txt", 'A', '.')),
		"the kind":           status(gitread.StatusFile{Kind: gitread.FileUntracked, Path: "a.txt"}, file("b.txt", 'A', '.')),
		"a rename's origin":  status(gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M', Path: "a.txt", From: "old.txt"}, file("b.txt", 'A', '.')),
		"a rename's score":   status(gitread.StatusFile{Kind: gitread.FileRenamed, Index: 'R', Worktree: '.', Path: "a.txt", From: "o", Score: 90}, file("b.txt", 'A', '.')),
		"the index object":   status(gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M', Path: "a.txt", IndexID: "b"}, file("b.txt", 'A', '.')),
		"the work tree mode": status(gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M', Path: "a.txt", WorktreeMode: "100755"}, file("b.txt", 'A', '.')),
		"a submodule's bits": status(gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M', Path: "a.txt", Submodule: gitread.Submodule{Is: true, CommitChanged: true}}, file("b.txt", 'A', '.')),
	} {
		if DigestOf(changed) == want {
			t.Errorf("%s: the digest did not change", name)
		}
	}
	// the two text fields run into the others no more than the paths do
	if DigestOf(status(gitread.StatusFile{Kind: gitread.FileOrdinary, IndexID: "ab", WorktreeMode: "c"})) ==
		DigestOf(status(gitread.StatusFile{Kind: gitread.FileOrdinary, IndexID: "a", WorktreeMode: "bc"})) {
		t.Error("the object name and the mode are not length-prefixed")
	}
	// a path that moves a character from one field to the next is not the same list
	if DigestOf(status(gitread.StatusFile{Kind: gitread.FileOrdinary, Path: "ab", From: "c"})) ==
		DigestOf(status(gitread.StatusFile{Kind: gitread.FileOrdinary, Path: "a", From: "bc"})) {
		t.Error("the fields run into each other: a path and an origin are not length-prefixed")
	}
}

// The files past the cap are counted: the number of entries git printed and the cut are in the
// digest, so a status that grew past MaxFiles is not the one that did not.
func TestTheDigestCountsWhatTheReadDidNotKeep(t *testing.T) {
	kept := []gitread.StatusFile{file("a.txt", '.', 'M')}
	base := gitread.Status{Files: kept, Total: 1}
	for name, st := range map[string]gitread.Status{
		"files not shown":   {Files: kept, Total: 7},
		"a cut status":      {Files: kept, Total: 1, Truncated: true},
		"records not known": {Files: kept, Total: 1, Skipped: 2},
	} {
		if DigestOf(st) == DigestOf(base) {
			t.Errorf("%s: the digest did not change", name)
		}
	}
	if d := DigestOf(gitread.Status{Files: kept, Total: 7}); d.Entries != 1 || d.Total != 7 {
		t.Errorf("digest = %+v, want 1 entry hashed of 7", d)
	}
}

func TestTheBasisFollowsHeadTheBranchAndTheStatus(t *testing.T) {
	head := gitread.HeadInfo{Branch: "main", Full: "refs/heads/main", Commit: "a1"}
	st := status(file("a.txt", '.', 'M'))
	base := BasisOf(head, st, false)
	for name, other := range map[string]Basis{
		"HEAD moved":     BasisOf(gitread.HeadInfo{Branch: "main", Commit: "b2"}, st, false),
		"the branch":     BasisOf(gitread.HeadInfo{Branch: "other", Commit: "a1"}, st, false),
		"detached":       BasisOf(gitread.HeadInfo{Detached: true, Commit: "a1"}, st, false),
		"unborn":         BasisOf(gitread.HeadInfo{Branch: "main", Unborn: true}, st, false),
		"the status":     BasisOf(head, status(file("a.txt", '.', 'D')), false),
		"a bare":         BasisOf(head, st, true),
		"nothing listed": BasisOf(head, status(), false),
	} {
		if other == base {
			t.Errorf("%s: the basis did not change", name)
		}
	}
	if BasisOf(head, st, false) != base {
		t.Error("the same reads give two bases")
	}
	// a bare repository has no status: whatever the read says, the basis holds none
	if BasisOf(head, st, true) != BasisOf(head, status(), true) {
		t.Error("the status of a bare repository is in its basis")
	}
}

// The basis the view holds is the one the recheck rebuilds from the same reads.
func TestTheBasisTheViewHoldsIsTheOneTheReadsRebuild(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("scratch.txt", "x\n")
	m := openedWritable(t, r.Root)
	held, ok := m.basis()
	if !ok {
		t.Fatal("the opened view has no basis")
	}
	head, err := gitread.ReadHead(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt := BasisOf(head, st, false); rebuilt != held {
		t.Errorf("the view holds %+v, the reads give %+v", held, rebuilt)
	}
}
