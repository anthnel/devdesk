package gitview

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitaudit"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// reader is what the view reads a repository with. The production value calls gitread; a test
// replaces a function to count the reads or to make one fail. Every function takes the context
// of the generation, so leaving the view ends the processes it started.
type reader struct {
	state     func(ctx context.Context, repo string) (gitread.RepoState, error)
	head      func(ctx context.Context, repo string) (gitread.HeadInfo, error)
	worktrees func(ctx context.Context, repo string) (gitread.WorktreeList, error)
	commits   func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error)
	status    func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error)
	refs      func(ctx context.Context, repo string, req gitread.RefsRequest) (gitread.RefList, error)
	stashes   func(ctx context.Context, repo string) (gitread.StashList, error)
	// owned is DevDesk's record of the stash entries it made, keyed by the common git directory (a file, no git).
	owned func(commonDir string) ([]stashmem.Entry, error)
	// stashPaths is what an apply of a stash entry would create, read right before it (stash_pop.go). A nil one is a
	// check that failed, never a yes.
	stashPaths func(ctx context.Context, repo, sha string) (gitread.StashPaths, error)
	// files is the read of the files of a commit, started by `enter` on a commit.
	files func(ctx context.Context, repo string, req gitread.CommitFilesRequest) (gitread.CommitFiles, error)
	// diff is the read of a diff. The view does not call it: it hands it to the DiffSource, which
	// the viewer reads from its own Cmd.
	diff diffReader
	// audit reads the repository's own configuration, and locks looks for the lock files a write
	// of the given references would meet. Both are the checks made right before a write
	// (recheck.go), never part of a read of the view.
	audit func(ctx context.Context, repo string) (gitaudit.Verdict, error)
	locks func(ctx context.Context, repo string, refs []string) (gitlock.Held, bool, error)
	// lfs and recursion are the reads that come with the check of an action that may touch files
	// (files.go): how the repository uses Git LFS, and whether the user's configuration asked for the
	// recursion into submodules, which the executor sets aside.
	lfs       func(ctx context.Context, repo string) (gitread.LFSUse, error)
	recursion func(ctx context.Context, repo string) (bool, error)
	// lfsFilter says whether a program of the `lfs` filter is declared: a stage asks it before the scan of lfs, which
	// can change nothing without one (recheck.go). A nil one is a stage that scans.
	lfsFilter func(ctx context.Context, repo string) (bool, error)
	// repoFilters and pathFilters are what the check before a stage reads, only when the audit refuses a repository that
	// declares a filter, to say whether a file asked for goes through it (GG-31, recheck.go): the drivers the repository's
	// own configuration declares, and the driver the attributes give each path. A nil one keeps the audit's sentence.
	repoFilters func(ctx context.Context, repo string) ([]string, error)
	pathFilters func(ctx context.Context, repo string, paths []string) ([]gitread.PathFilter, bool, error)
	// pushTarget is what the push reads right before it runs (push.go): the branch as it is now, the kind
	// of address its remote pushes to and whether the remote is a mirror.
	pushTarget func(ctx context.Context, repo, branch, remote string) (gitread.PushTarget, error)
	// unreachable counts the commits of a detached HEAD that no reference carries, which a switch from it would
	// leave on no branch (GG-27, switch_orphans.go).
	unreachable func(ctx context.Context, repo, commit string) (gitread.Unreachable, error)
	// changedPaths, branchTip and operation are what a switch reads (switch.go): the paths two commits differ on,
	// the commit a branch is on, and the unfinished operation the work tree is in the middle of.
	changedPaths func(ctx context.Context, repo, from, to string) (gitread.ChangedSet, error)
	branchTip    func(ctx context.Context, repo, branch string) (string, bool, error)
	// remoteFetch, remoteTip and localBranch are what the tracking of a remote branch reads (GG-30, track_branch.go): the
	// refspecs of every remote, the commit a remote-tracking reference is at, and a local branch with its upstream. A
	// nil one is a check that failed, never a yes.
	remoteFetch func(ctx context.Context, repo string) (gitread.RemoteFetch, error)
	remoteTip   func(ctx context.Context, repo, full string) (string, bool, error)
	localBranch func(ctx context.Context, repo, name string) (gitread.Ref, bool, error)
	// branchMerge says what a local branch holds that HEAD does not and how far it is from its upstream (GG-29): a nil
	// one is a check that failed, never a branch that is merged.
	branchMerge func(ctx context.Context, repo string, req gitread.BranchMergeRequest) (gitread.BranchMerge, error)
	operation   func(ctx context.Context, repo string) (gitlock.Operation, error)
	// mergedBranches lists the local branches HEAD already holds (GG-29b): a nil one is a check that failed, never a
	// repository with nothing to prune.
	mergedBranches func(ctx context.Context, repo, head string) (gitread.MergedBranches, error)
	// branchName says whether git accepts a name for a new branch, commitExists whether the repository holds the
	// commit a full hash names (GG-28). A nil one is a refusal (checkBranchName, checkCommit), never a yes.
	branchName   func(ctx context.Context, repo, name string) (bool, error)
	commitExists func(ctx context.Context, repo, hash string) (bool, error)
	// commitConfig is the identity and the signing a commit would have, read by a press of N and again right before the
	// commit, and commitHooks the hooks it would start, read again right before it (GG-32, commit.go). A nil one is a
	// check that failed, never a yes.
	commitConfig func(ctx context.Context, repo string) (gitread.CommitConfig, error)
	commitHooks  func(ctx context.Context, repo string) (gitread.CommitHooks, error)
	// indexDigest and stampPaths are what a commit that announced hooks reads before and after git to say what the
	// hooks did (GG-33a, commit_hooks.go): a digest of the staged files and the `lstat` of the paths of the status. A nil
	// one is "not checked", never "unchanged".
	indexDigest func(ctx context.Context, repo string) (gitread.IndexDigest, error)
	stampPaths  func(top string, paths []string) (map[string]gitread.PathStamp, bool)
	// headCommit is the commit HEAD is on and its parents, read after a commit that announced hooks to prove it was made
	// (GG-33a): a nil one leaves the commit "not proved", never made.
	headCommit func(ctx context.Context, repo string) (gitread.HeadCommit, error)
	// holdsFiles says whether the folder of a submodule has files in it, ignoredFiles lists the ignored files of the
	// work tree (the whole tree with directories collapsed, or the directories given), filterDrivers the drivers the
	// configuration gives a program a checkout runs and targetFilters the drivers the attributes of a commit give a
	// list of paths: what a switch asks about the paths the branches differ on.
	holdsFiles    func(repo, rel string) (bool, error)
	ignoredFiles  func(ctx context.Context, repo string, under []string) (gitread.IgnoredFiles, error)
	filterDrivers func(ctx context.Context, repo string) ([]string, error)
	targetFilters func(ctx context.Context, repo, commit string, paths []string) (gitread.TargetFilters, error)
	// worktreeFilters is the same read as the attributes of the work tree and the index say it.
	worktreeFilters func(ctx context.Context, repo string, paths []string) (gitread.TargetFilters, error)
	// indexFilters is the same read as the index alone says it, and untrackedAmong says which of the paths are files
	// of the work tree that the index does not track.
	indexFilters   func(ctx context.Context, repo string, paths []string) (gitread.TargetFilters, error)
	untrackedAmong func(ctx context.Context, repo string, paths []string) ([]string, error)
	// folder says whether the folder of the repository is still there: a stat and nothing else.
	folder func(repo string) error
	// foreign says whether the folder belongs to another user than the one DevDesk runs as, which
	// is what git's safe.directory check refuses.
	foreign func(repo string) bool
	// platform is the operating system and, on Linux, which WSL it is.
	platform func() (string, wslenv.Kind)
}

// statusSlowAfter is how long the read of the status may run before the footer says it is slow.
// It is a variable so that a test shortens it.
var statusSlowAfter = 500 * time.Millisecond

// SwapStatusSlowAfterForTest replaces that wait and returns the one it replaced, so that a test of
// the router, which cannot reach the variable, does not wait for it. It panics outside a test
// binary.
func SwapStatusSlowAfterForTest(d time.Duration) time.Duration {
	if !testing.Testing() {
		panic("gitview: SwapStatusSlowAfterForTest is reserved for tests")
	}
	previous := statusSlowAfter
	statusSlowAfter = d
	return previous
}

// gitReads is the reader of production.
var gitReads = reader{
	state:     gitread.ReadState,
	head:      gitread.ReadHead,
	worktrees: gitread.ReadWorktrees,
	commits:   gitread.ReadCommits,
	status:    gitread.ReadStatus,
	refs:      gitread.ReadRefs,
	stashes:   gitread.ReadStashes,
	owned:     stashmem.ReadOwned,

	stashPaths: gitread.ReadStashPaths,

	files:     gitread.ReadCommitFiles,
	diff:      gitread.ReadDiff,
	audit:     gitaudit.Audit,
	locks:     gitlock.Probe,
	lfs:       gitread.LFSInUse,
	recursion: gitread.SubmoduleRecursion,
	lfsFilter: gitread.LFSFilterDefined,

	repoFilters: gitread.ReadRepositoryFilterDrivers,
	pathFilters: gitread.ReadPathFilters,
	pushTarget:  gitread.ReadPushTarget,

	unreachable: gitread.ReadUnreachable,

	changedPaths:    gitread.ReadPathsChangedBetween,
	branchTip:       gitread.ReadBranchTip,
	remoteFetch:     gitread.ReadRemoteFetch,
	remoteTip:       gitread.ReadRemoteTip,
	localBranch:     gitread.ReadLocalBranch,
	branchMerge:     gitread.ReadBranchMerge,
	mergedBranches:  gitread.ReadMergedBranches,
	operation:       gitlock.InProgress,
	branchName:      gitread.CheckBranchName,
	commitExists:    gitread.ReadCommitExists,
	commitConfig:    gitread.ReadCommitConfig,
	commitHooks:     gitread.ReadCommitHooks,
	indexDigest:     gitread.ReadIndexDigest,
	stampPaths:      gitread.StampPaths,
	headCommit:      gitread.ReadHeadCommit,
	holdsFiles:      folderHoldsFiles,
	ignoredFiles:    gitread.ReadIgnoredFiles,
	filterDrivers:   gitread.ReadFilterDrivers,
	targetFilters:   gitread.ReadTargetFilters,
	worktreeFilters: gitread.ReadWorktreeFilters,
	indexFilters:    gitread.ReadIndexFilters,
	untrackedAmong:  gitread.ReadUntrackedAmong,
	folder:          statFolder,
	foreign:         ownedByAnotherUser,
	platform:        detectPlatform,
}

func statFolder(repo string) error {
	info, err := os.Stat(repo)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fs.ErrNotExist
	}
	return nil
}

func detectPlatform() (string, wslenv.Kind) {
	if runtime.GOOS != "linux" {
		return runtime.GOOS, wslenv.KindNone
	}
	return runtime.GOOS, wslenv.DetectKind()
}

// repoFacts is what the reads of a generation learn about the repository: whether the folder is
// there, whose it is and the platform (the first read), what kind of repository it is, where HEAD
// is, and where the main work tree is when this one is linked. They arrive one by one.
type repoFacts struct {
	// Gone says the folder no longer exists.
	Gone bool
	// Foreign says the folder belongs to another user.
	Foreign bool
	State   gitread.RepoState
	Head    gitread.HeadInfo
	// Main is the path of the main work tree of a linked one, "" when it is not linked or the
	// list of the work trees could not be read.
	Main string
	GOOS string
	WSL  wslenv.Kind
}

// readFactsCmd is the first read of a generation: the platform and a stat of the folder. It
// starts no git, and the reads that do start from its answer. It copies what it needs (Rule 110)
// and returns one message; the model is not touched.
func readFactsCmd(gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		facts, err := readFacts(repo, r)
		return FactsReadMsg{gen: gen, Facts: facts, Err: err}
	}
}

// readFacts stats the folder and reads the platform and the owner. A folder that is gone ends the
// generation without starting git.
func readFacts(repo string, r reader) (repoFacts, error) {
	var f repoFacts
	f.GOOS, f.WSL = r.platform()
	if err := r.folder(repo); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			f.Gone = true
			return f, nil
		}
		return f, err
	}
	f.Foreign = r.foreign(repo)
	return f, nil
}

// readStateCmd reads the kind of the repository. On a failure it also says whether the folder
// belongs to another user, which is how git's refusal of it is told from the others.
func readStateCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		st, err := r.state(ctx, repo)
		msg := StateReadMsg{gen: gen, State: st, Err: err}
		if err != nil {
			msg.Foreign = r.foreign(repo)
		}
		return msg
	}
}

// readHeadCmd reads where HEAD is.
func readHeadCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		h, err := r.head(ctx, repo)
		msg := HeadReadMsg{gen: gen, Head: h, Err: err}
		if err != nil {
			msg.Foreign = r.foreign(repo)
		}
		return msg
	}
}

// readWorktreesCmd lists the work trees of a linked one to name the main one. The list is a
// courtesy: a git that cannot list them (before 2.36) leaves the name out and fails nothing.
func readWorktreesCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		msg := WorktreesReadMsg{gen: gen}
		if list, err := r.worktrees(ctx, repo); err == nil && len(list.Entries) > 0 {
			msg.Main = list.Entries[0].Path
		}
		return msg
	}
}

// slowStatusCmd answers StatusSlowMsg once the read of the status has run for d, unless the read
// answers first or the generation ends: ctx is cancelled by either, so the wait never outlives
// the read it watches.
func slowStatusCmd(ctx context.Context, gen int, d time.Duration) tea.Cmd {
	return func() tea.Msg {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return StatusSlowMsg{gen: gen}
		case <-ctx.Done():
			return nil
		}
	}
}

// readCommitsCmd reads the first page of the history.
func readCommitsCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		page, err := r.commits(ctx, repo, gitread.CommitsRequest{})
		return CommitsReadMsg{gen: gen, Page: page, Err: err}
	}
}

// readMoreCommitsCmd reads the page that follows the ones shown, from the cursor the last page
// gave. It copies what it needs (Rule 110) and returns one message; the model is not touched.
func readMoreCommitsCmd(ctx context.Context, gen, seq int, repo string, r reader, from gitread.Cursor) tea.Cmd {
	return func() tea.Msg {
		page, err := r.commits(ctx, repo, gitread.CommitsRequest{Cursor: from})
		return MoreCommitsReadMsg{gen: gen, seq: seq, From: from, Page: page, Err: err}
	}
}

// readStatusCmd reads the status of the work tree.
func readStatusCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		st, err := r.status(ctx, repo, gitread.StatusRequest{})
		return StatusReadMsg{gen: gen, Status: st, Err: err}
	}
}

// readRefsCmd reads the branches, the remote branches and the tags.
func readRefsCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		refs, err := r.refs(ctx, repo, gitread.RefsRequest{})
		return RefsReadMsg{gen: gen, Refs: refs, Err: err}
	}
}

// readStashesCmd reads the stash list.
func readStashesCmd(ctx context.Context, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		list, err := r.stashes(ctx, repo)
		return StashesReadMsg{gen: gen, List: list, Err: err}
	}
}

// readStashOwnedCmd reads the record of the stash entries of the view.
func readStashOwnedCmd(gen int, common string, r reader) tea.Cmd {
	return func() tea.Msg {
		if r.owned == nil {
			return StashMemoryReadMsg{gen: gen, Err: errNoReader}
		}
		owned, err := r.owned(common)
		return StashMemoryReadMsg{gen: gen, Owned: owned, Err: err}
	}
}

// readCommitFilesCmd reads the files one commit changed. It copies what it needs (Rule 110) and returns
// one message; the model is not touched. risk is gitread.LazyFetchRisk, worked out in Update.
func readCommitFilesCmd(ctx context.Context, seq int, repo string, r reader, commit string, risk bool) tea.Cmd {
	return func() tea.Msg {
		files, err := r.files(ctx, repo, gitread.CommitFilesRequest{Commit: commit, LazyFetchRisk: risk})
		return CommitFilesReadMsg{seq: seq, Files: files, Err: err}
	}
}

// errNoReader is what a check answers when the reader has no function for it: the check cannot be made, which is a
// refusal and never an acceptance.
var errNoReader = errors.New("no reader for this check")

// checkBranchName asks git whether it accepts the name; a reader without the check cannot say.
func (r reader) checkBranchName(ctx context.Context, repo, name string) (bool, error) {
	if r.branchName == nil {
		return false, errNoReader
	}
	return r.branchName(ctx, repo, name)
}

// checkCommit asks whether the repository holds the commit; a reader without the check cannot say.
func (r reader) checkCommit(ctx context.Context, repo, hash string) (bool, error) {
	if r.commitExists == nil {
		return false, errNoReader
	}
	return r.commitExists(ctx, repo, hash)
}
