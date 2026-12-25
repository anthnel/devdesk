package gitview

import (
	"sync/atomic"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
)

// Answer is implemented by every message the view's own Cmds return: the answer of a read now,
// the outcome of a write or a diff in the stories to come. The router hands every Answer back to
// the view wherever the user is (routeAnswer), so a story that adds a message adds it here, with
// the unexported method, and touches nothing in the router.
type Answer interface{ gitviewAnswer() }

// LeaveMsg asks the router to go back to the workspaces list, on the row of Repo. The router
// drops the view: it holds one repository at a time.
type LeaveMsg struct{ Repo string }

// part says which read of a generation an answer is.
type part uint8

const (
	// partFacts is the stat of the folder: what git needs nothing for.
	partFacts part = 1 << iota
	partState
	partHead
	partWorktrees
	partCommits
	partStatus
	partRefs
	partStashes
)

// readGen numbers the generations of reads of the whole process. It is moved only in Update
// (nextGen), and it is the package's rather than the model's: the router builds the view again
// (a context switch) and a model-local counter restarted at 0 could take a late answer of the old
// view for one of the new.
var readGen atomic.Int64

func nextGen() int { return int(readGen.Add(1)) }

// FactsReadMsg is the answer of the first read of a generation: whether the folder is there,
// whose it is and what the platform is. It needs no git, and the reads of git start from it,
// so a folder that is gone starts none.
type FactsReadMsg struct {
	gen   int
	Facts repoFacts
	Err   error
}

// StateReadMsg is the answer of the read of the kind of the repository. The status and the list
// of the work trees start from it. Foreign is read only when the read failed.
type StateReadMsg struct {
	gen     int
	State   gitread.RepoState
	Foreign bool
	Err     error
}

// HeadReadMsg is the answer of the read of where HEAD is.
type HeadReadMsg struct {
	gen     int
	Head    gitread.HeadInfo
	Foreign bool
	Err     error
}

// WorktreesReadMsg is the answer of the read of the work trees of a linked one: the path of the
// main one, empty when the list could not be read.
type WorktreesReadMsg struct {
	gen  int
	Main string
}

// StatusSlowMsg says the read of the status was still under way when its time ran out.
type StatusSlowMsg struct{ gen int }

// CommitsReadMsg is the answer of the read of the first page of the history.
type CommitsReadMsg struct {
	gen  int
	Page gitread.CommitPage
	Err  error
}

// MoreCommitsReadMsg is the answer of the read of a page after the first. gen numbers the
// generation of reads, seq the request in it, and From is the cursor the page was asked from: an
// answer that is not the current request of the current generation is dropped.
type MoreCommitsReadMsg struct {
	gen  int
	seq  int
	From gitread.Cursor
	Page gitread.CommitPage
	Err  error
}

// StatusReadMsg is the answer of the read of the status of the work tree.
type StatusReadMsg struct {
	gen    int
	Status gitread.Status
	Err    error
}

// RefsReadMsg is the answer of the read of the references.
type RefsReadMsg struct {
	gen  int
	Refs gitread.RefList
	Err  error
}

// StashesReadMsg is the answer of the read of the stash list.
type StashesReadMsg struct {
	gen  int
	List gitread.StashList
	Err  error
}

// StashMemoryReadMsg is the answer of the read of DevDesk's record of its stash entries.
type StashMemoryReadMsg struct {
	gen   int
	Owned []stashmem.Entry
	Err   error
}

// CommitFilesReadMsg is the answer of the read of the files of a commit. seq numbers the read, process
// wide: an answer that is not the one of the list on screen is dropped.
type CommitFilesReadMsg struct {
	seq   int
	Files gitread.CommitFiles
	Err   error
}

// enteredMsg is the view's own signal that it was entered: Init cannot change the model, so it
// returns it as a Cmd and Update starts the reads.
type enteredMsg struct{}

func (FactsReadMsg) gitviewAnswer()       {}
func (StateReadMsg) gitviewAnswer()       {}
func (HeadReadMsg) gitviewAnswer()        {}
func (WorktreesReadMsg) gitviewAnswer()   {}
func (StatusSlowMsg) gitviewAnswer()      {}
func (CommitsReadMsg) gitviewAnswer()     {}
func (MoreCommitsReadMsg) gitviewAnswer() {}
func (StatusReadMsg) gitviewAnswer()      {}
func (RefsReadMsg) gitviewAnswer()        {}
func (StashesReadMsg) gitviewAnswer()     {}
func (StashMemoryReadMsg) gitviewAnswer() {}
func (CommitFilesReadMsg) gitviewAnswer() {}
func (enteredMsg) gitviewAnswer()         {}
