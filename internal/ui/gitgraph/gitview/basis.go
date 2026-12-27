package gitview

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitread"
)

// What the view displayed when a write was asked for, as a value that can be compared (GG-10).
// Right before the command starts, the write reads the same things again (recheck.go) and builds
// the same value from them: if the two differ, the repository is not what the user was looking at
// and nothing is started.
//
// The basis is deliberately what the view shows and nothing more: where HEAD is, the branch, and
// the list of changed files. A story whose write depends on more (the branches, a stash entry, the
// content of a file about to be discarded) adds to the basis what that write depends on, with the
// read that fills it; the zero value of a field it does not use is equal on both sides.

// StatusDigest is a fixed-size summary of a status: a hash of every entry read, in a fixed order,
// and what the read says it did not keep. Two statuses of the same work tree that show the same
// files in the same states have the same digest, whatever order git printed them in.
//
// It covers the entries the Changes level shows, with what the status prints of each at no process
// more: the letters, the path, the object name the index holds (a file staged again with other
// content is another entry) and the mode in the work tree. The files past gitread.MaxFiles are not
// listed by the read (Hidden), so a change among them that leaves their number as it was is not seen:
// the count (Total) and the cut (Truncated) are in the digest, the names are not. And a file that was
// modified and is modified again has the same letters, object name and mode as before: the digest
// does not see the content of a work tree file, which only a stat of that file would (a write whose
// danger is that content adds one to its basis).
type StatusDigest struct {
	Sum [sha256.Size]byte
	// Entries is the number of files hashed, Total the number git printed (Entries plus Hidden).
	Entries int
	Total   int
	// Truncated says git was stopped at the cap on its output: the status was incomplete.
	Truncated bool
	// Skipped is the number of records of a kind the read does not know.
	Skipped int
	// Unreadable is the number of folders git said it could not open (DEVDESK-1067): the status
	// left them out, so it was incomplete. Their paths are in Sum.
	Unreadable int
	// StderrCut says git's standard error was longer than the executor keeps: a warning of a folder it
	// could not open may have been dropped, so the status is not known to be whole.
	StderrCut bool
}

// DigestOf summarizes a status. The files are sorted on a copy (path, old path, kind, letters), so
// the order git printed them in does not matter, and each field is written with its length so that
// no two different lists have the same bytes.
func DigestOf(st gitread.Status) StatusDigest {
	files := slices.Clone(st.Files)
	slices.SortFunc(files, func(a, b gitread.StatusFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.From, b.From); c != 0 {
			return c
		}
		return compareTail(a, b)
	})
	h := sha256.New()
	var buf [binary.MaxVarintLen64]byte
	text := func(s string) {
		n := binary.PutUvarint(buf[:], uint64(len(s)))
		h.Write(buf[:n])
		h.Write([]byte(s))
	}
	for _, f := range files {
		h.Write([]byte{byte(f.Kind), f.Index, f.Worktree, byte(f.Score), submoduleBits(f.Submodule)})
		text(f.Path)
		text(f.From)
		text(f.IndexID)
		text(f.WorktreeMode)
	}
	for _, p := range st.Unreadable {
		text(p)
	}
	d := StatusDigest{Entries: len(files), Total: st.Total, Truncated: st.Truncated, Skipped: st.Skipped, Unreadable: st.UnreadableTotal,
		StderrCut: st.StderrCut}
	copy(d.Sum[:], h.Sum(nil))
	return d
}

func compareTail(a, b gitread.StatusFile) int {
	key := func(f gitread.StatusFile) []int {
		return []int{int(f.Kind), int(f.Index), int(f.Worktree), f.Score, int(submoduleBits(f.Submodule))}
	}
	if c := slices.Compare(key(a), key(b)); c != 0 {
		return c
	}
	if c := strings.Compare(a.IndexID, b.IndexID); c != 0 {
		return c
	}
	return strings.Compare(a.WorktreeMode, b.WorktreeMode)
}

func submoduleBits(s gitread.Submodule) byte {
	var b byte
	for i, set := range []bool{s.Is, s.CommitChanged, s.ModifiedContent, s.Untracked} {
		if set {
			b |= 1 << i
		}
	}
	return b
}

// Basis is what the view showed of the repository when a write was asked for.
type Basis struct {
	// Head is the commit HEAD resolves to ("" when the branch has no commit yet), Branch the
	// short name of the current branch ("" when HEAD is detached).
	Head     string
	Branch   string
	Detached bool
	Unborn   bool
	// Bare says there is no work tree, hence no status to compare.
	Bare bool
	// Status is the digest of the changed files.
	Status StatusDigest
}

// BasisOf builds the basis from what a read of HEAD and of the status said, which is how the view
// builds it from what it holds and how the recheck builds it from what it has just read: the same
// function on both sides, so the two cannot disagree on what a basis is. A bare repository has no
// status and passes the zero Status.
func BasisOf(head gitread.HeadInfo, st gitread.Status, bare bool) Basis {
	b := headBasis(head, bare)
	if !bare {
		b.Status = DigestOf(st)
	}
	return b
}

// headBasis is the part of a basis that HEAD gives; the view adds the digest it already holds.
func headBasis(head gitread.HeadInfo, bare bool) Basis {
	return Basis{Head: head.Commit, Branch: head.Branch, Detached: head.Detached, Unborn: head.Unborn, Bare: bare}
}
