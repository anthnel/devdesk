// Package gitread is what the git view reads from a repository: the commits of a page, the
// status, the references, the head, the state of the repository, the stashes, the worktrees
// and the text of a diff. Every read is a few `gitexec.Run` of the Read profile and
// nothing else starts git, so looking at a repository runs none of its programs (a hook, a
// filter, a diff driver, a file system monitor, a signing program or a pager), takes no
// index lock and fetches nothing.
//
// The results are plain values and the package does no input or output of its own besides
// what git does and a stat of two directories: a view calls it from a Cmd and keeps the value
// in Update.
//
// # What a value holds
//
// Everything git prints about a repository is hostile data: a commit subject, an author
// name, a file name, a branch or a tag name and the text of a diff are whatever the author
// of the repository wrote, so they may hold escape sequences, bidirectional controls, bytes
// that are not UTF-8 or a very long line. The values keep them **as git printed them**,
// because an action needs the exact name (a path to stage, a branch to switch to), and the
// view makes them drawable at the moment it draws them (components.Printable, a cut at the
// width of the column). Nothing here is fit for a terminal.
//
// # Errors
//
// The text of an error is a fixed sentence (the read and a class) and holds no word of git's:
// git's last line names a branch, a tag or a path of the repository. It is kept in
// ReadError.LogText, for the log of the view, which makes it drawable first. errors.Is finds
// the class (ErrUnreadableRepository, context.Canceled, context.DeadlineExceeded).
//
// # Bounds
//
// Each read has a cap on the bytes it accepts and, where a list can be long, on the items it
// keeps: a cap that is reached is said in the result (Truncated, Capped, Hidden), never
// silent, and what a cut left is never taken for the whole (a record cut in the middle is
// dropped, not parsed). The caps are provisional values of the measured budget of the view.
package gitread

import (
	"errors"
	"time"

	"github.com/anthnel/devdesk/internal/gitgraph"
)

// The provisional caps of the reads. A request may lower them (a test does, to avoid
// filling them); none may raise them above what is written here.
const (
	// PageSize is the number of commits of a page.
	PageSize = 500
	// MaxCommits is the number of commits a history is read to, over every page. Past it the
	// result says Capped and offers no cursor.
	MaxCommits = 5000
	// MaxFiles is the number of files of a status that are kept.
	MaxFiles = 5000
	// MaxCommitFiles is the number of files of a commit that are kept.
	MaxCommitFiles = 5000
	// MaxRefs is the number of references of one kind (local branches, remote branches,
	// tags) that are kept.
	MaxRefs = 5000
	// MaxStashes is the number of stashes that are kept.
	MaxStashes = 500
	// MaxWorktrees is the number of worktrees that are kept.
	MaxWorktrees = 500
	// MaxDiffBytes is the size of a diff that is kept: past it the text is cut at the last
	// whole line and the result says Truncated.
	MaxDiffBytes = 1 << 20
	// MaxDiffLines is the number of lines of a diff that are kept.
	MaxDiffLines = 20000
)

// The caps on what git may print to a read, past which the command is stopped. They sit
// well above what a page of the caps above needs. They are variables only so that a test
// lowers one instead of filling it.
var (
	maxLogOutput      int64 = 4 << 20
	maxStatusOutput   int64 = 8 << 20
	maxRefsOutput     int64 = 8 << 20
	maxRefsCountBytes int64 = 4 << 20
	maxStashOutput    int64 = 1 << 20
	maxWorktreeOutput int64 = 1 << 20
	maxConfigOutput   int64 = 64 << 10
	// maxCommitFilesOutput is the most the list of the files of a commit reads: about a hundred
	// thousand names; past it the count is a lower bound and the result says Truncated.
	maxCommitFilesOutput int64 = 8 << 20
)

var (
	// ErrStaleCursor is returned when the history is no longer the one the cursor was made
	// on (a reference moved, a branch was rewritten): the page would repeat or skip commits.
	// The view reads the first page again.
	ErrStaleCursor = errors.New("gitread: the history changed since the cursor was made")
	// ErrInvalidCursor is returned for a cursor that no page ever returned.
	ErrInvalidCursor = errors.New("gitread: invalid cursor")
	// ErrUnexpectedOutput is returned when git printed something that is not the format that
	// was asked for. Nothing of it is returned: a partial reading is never offered as a whole.
	ErrUnexpectedOutput = errors.New("gitread: unexpected output from git")
	// ErrRecordTooLarge is returned when the first record of a page alone is larger than the
	// cap on the output.
	ErrRecordTooLarge = errors.New("gitread: a single record is larger than allowed")
	// ErrWouldFetch is returned by ReadDiff when the caller says the repository is a partial
	// clone on a git that would download a missing object while reading: git older than 2.44.
	// From 2.44 GIT_NO_LAZY_FETCH makes such a diff fail with git's own error instead.
	ErrWouldFetch = errors.New("gitread: the diff needs objects that are not downloaded")
	// ErrInvalidRequest is returned for a request no read can answer (an empty commit, a
	// commit that is not a full hash). Nothing was started.
	ErrInvalidRequest = errors.New("gitread: invalid request")
)

// Cursor says where the next page of commits starts. The zero value is the first page.
// A cursor is only worth what a page of ReadCommits returned: Last is the commit just
// before the page, so a history that moved is recognised (ErrStaleCursor) instead of
// being read with a hole or a repeat. It holds no lane: the view keeps the
// gitgraph.LaneState of the previous page and gives it to gitgraph.Layout with the next
// page, which gives the rows one call on both pages would.
type Cursor struct {
	// Skip is the number of commits before the page.
	Skip int
	// Last is the hash of commit number Skip, the last of the page before.
	Last string
}

// First reports whether this is the cursor of the first page.
func (c Cursor) First() bool { return c.Skip == 0 && c.Last == "" }

// Commit is one commit of the history, as `git log` printed it.
type Commit struct {
	// Hash is the full hash, in lower-case hexadecimal (40 digits, 64 for a SHA-256
	// repository). Its short form is the view's to cut.
	Hash string
	// Parents are the hashes of the parents, first parent first.
	Parents []string
	// Author is the name of the author, as written (up to 128 columns).
	Author string
	// Time is the author date, in UTC; the zero value when git printed none.
	Time time.Time
	// Subject is the first paragraph of the message on one line, as written (up to 512
	// columns: a longer one ends in ".." as git cuts it).
	Subject string
}

// CommitPage is one page of the history.
type CommitPage struct {
	// Commits are the commits of the page in topological order, newest first.
	Commits []Commit
	// Next is the cursor of the following page; meaningful only when More is true.
	Next Cursor
	// More says that the history goes on past this page and that Next may be used.
	More bool
	// Capped says that the history goes on past MaxCommits: the page is the last one the
	// view offers (the list says "History truncated").
	Capped bool
	// Truncated says that git was stopped at the cap on its output: the page is shorter than
	// asked, and More is true.
	Truncated bool
}

// GraphCommits returns the page in the form gitgraph.Layout takes.
func (p CommitPage) GraphCommits() []gitgraph.Commit {
	out := make([]gitgraph.Commit, len(p.Commits))
	for i, c := range p.Commits {
		out[i] = gitgraph.Commit{Hash: c.Hash, Parents: c.Parents}
	}
	return out
}

// capOr is the cap of a read: the request's when it lowers the default, the default
// otherwise (a request never raises a cap).
func capOr(requested, def int) int {
	if requested > 0 && requested < def {
		return requested
	}
	return def
}
