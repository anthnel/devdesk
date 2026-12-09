package gitview

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-29b (DEVDESK-1006, decision Q4 of the user): what the default branches of the remotes are is derived in Update from
// the references the view already holds, and costs no process. The contract (gitview/prune_defaults.go):
//
//	func (m Model) remoteHeads() (heads []gitgraph.RemoteHead, complete bool)
//
// heads holds one RemoteHead{Remote, Target} for every remote-tracking reference named `<remote>/HEAD` of m.refs
// (Ref.Symbolic is the full reference it points at, copied as it is; a remote name may hold slashes). complete is false
// when the list of the remote branches the view holds is not the whole one (gitread.RefList.Hidden() reports remote
// branches that were not kept, or TotalExact is false), and when a `<remote>/HEAD` is not a symbolic reference: the
// default of that remote cannot be read. The caller hands both to gitgraph.DefaultBranches, which refuses a target that is
// not under its own remote; the Targets are also the DefaultUpstreams of the selection.

// remotesWithHeads is a repository whose remotes both say what their default branch is.
func remotesWithHeads(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	rawGit(t, r, "symbolic-ref", "refs/remotes/second/HEAD", "refs/remotes/second/main")
	return r
}

func sortedHeads(heads []gitgraph.RemoteHead) []gitgraph.RemoteHead {
	out := slices.Clone(heads)
	slices.SortFunc(out, func(a, b gitgraph.RemoteHead) int { return strings.Compare(a.Remote, b.Remote) })
	return out
}

func TestTheDefaultsOfTheRemotesAreCopiedFromTheReferencesInMemory(t *testing.T) {
	r := remotesWithHeads(t)
	m := openedWritable(t, r.Root)
	deletes, _ := countDeletes(t)
	merges := countMerges(&m)

	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	heads, complete := m.remoteHeads()
	stop()

	want := []gitgraph.RemoteHead{{Remote: "origin", Target: "refs/remotes/origin/main"}, {Remote: "second", Target: "refs/remotes/second/main"}}
	if !complete || !slices.Equal(sortedHeads(heads), want) {
		t.Errorf("heads %+v, complete %v, want %+v and complete", heads, complete, want)
	}
	if len(events) != 0 || deletes.Load() != 0 || merges.Load() != 0 {
		t.Errorf("deriving the defaults started %d commands, %d deletions and %d reads of a branch", len(events), deletes.Load(), merges.Load())
	}
	names, ok := gitgraph.DefaultBranches(heads, complete)
	if !ok || !slices.Equal(names, []string{"main", "master"}) {
		t.Errorf("DefaultBranches = %q, %v", names, ok)
	}
}

// A remote with no HEAD says nothing, and that is not a cut list: a repository that was never cloned has none.
func TestARemoteWithNoHeadIsNotACutList(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	m := openedWritable(t, r.Root)
	heads, complete := m.remoteHeads()
	if !complete || !slices.Equal(heads, []gitgraph.RemoteHead{{Remote: "origin", Target: "refs/remotes/origin/main"}}) {
		t.Errorf("heads %+v, complete %v", heads, complete)
	}
	m = openedWritable(t, gitrepo.WithRemotes(t).Root)
	if heads, complete := m.remoteHeads(); !complete || len(heads) != 0 {
		t.Errorf("no HEAD at all: %+v, %v", heads, complete)
	}
}

func TestTheDefaultOfARemoteIsItsOwnNotWhatTheNameOfAnotherSays(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "update-ref", "refs/remotes/second/develop", r.Head())
	rawGit(t, r, "symbolic-ref", "refs/remotes/second/HEAD", "refs/remotes/second/develop")
	m := openedWritable(t, r.Root)
	heads, complete := m.remoteHeads()
	if !complete || !slices.Equal(heads, []gitgraph.RemoteHead{{Remote: "second", Target: "refs/remotes/second/develop"}}) {
		t.Errorf("heads %+v, complete %v", heads, complete)
	}
	if names, ok := gitgraph.DefaultBranches(heads, complete); !ok || !slices.Equal(names, []string{"develop", "main", "master"}) {
		t.Errorf("DefaultBranches = %q, %v", names, ok)
	}
}

// A remote name that holds slashes is read whole: `my/fork/HEAD` is the HEAD of `my/fork`.
func TestARemoteNamedWithSlashesHasItsHeadRead(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "update-ref", "refs/remotes/my/fork/dev", r.Head())
	rawGit(t, r, "symbolic-ref", "refs/remotes/my/fork/HEAD", "refs/remotes/my/fork/dev")
	m := openedWritable(t, r.Root)
	heads, complete := m.remoteHeads()
	if !complete || !slices.Equal(heads, []gitgraph.RemoteHead{{Remote: "my/fork", Target: "refs/remotes/my/fork/dev"}}) {
		t.Errorf("heads %+v, complete %v", heads, complete)
	}
}

// Fail closed: a list of the remote branches that was cut may hide the HEAD of a remote, and a `<remote>/HEAD` that is
// not a symbolic reference says nothing DevDesk can read as a default.
func TestTheDefaultsAreNotCompleteWhenTheRemotesWereCutOrAHeadIsNotSymbolic(t *testing.T) {
	r := remotesWithHeads(t)
	m := openedWritable(t, r.Root)
	for name, cut := range map[string]func(l *gitread.RefList){
		"remote branches that were not kept": func(l *gitread.RefList) { l.TotalRemotes = len(l.Remotes) + 7 },
		"a count that is not exact":          func(l *gitread.RefList) { l.TotalExact = false },
	} {
		t.Run(name, func(t *testing.T) {
			v := m
			cut(&v.refs)
			if _, complete := v.remoteHeads(); complete {
				t.Error("a cut list was taken for a whole one")
			}
		})
	}
	t.Run("a head that is no symbolic reference", func(t *testing.T) {
		r := remotesWithHeads(t)
		rawGit(t, r, "symbolic-ref", "--delete", "refs/remotes/second/HEAD")
		rawGit(t, r, "update-ref", "refs/remotes/second/HEAD", r.Head())
		v := openedWritable(t, r.Root)
		if _, complete := v.remoteHeads(); complete {
			t.Error("a HEAD that points at nothing was read as a default")
		}
	})
}

// A remote HEAD that points outside its own remote is copied as it is and the selection refuses to guess: P is greyed with
// the reason of the registry, no read starts and nothing is pruned.
func TestARemoteHeadThatPointsOutsideItsRemoteGreysThePrune(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	mergedBranch(t, r, "feat")
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/second/main")
	m := openedWritable(t, r.Root)
	heads, complete := m.remoteHeads()
	if !complete || !slices.Equal(heads, []gitgraph.RemoteHead{{Remote: "origin", Target: "refs/remotes/second/main"}}) {
		t.Fatalf("heads %+v, complete %v: the target is copied as it is", heads, complete)
	}
	if _, ok := gitgraph.DefaultBranches(heads, complete); ok {
		t.Fatal("DefaultBranches read a HEAD that points outside its remote")
	}
	m = onBranches(t, m, "feat")
	if a := m.availability().Prune; a.Enabled() || a.Reason != gitgraph.ReasonBranchPruneDefaultUnknown.Text {
		t.Errorf("P is %+v, want it greyed with %q", a, gitgraph.ReasonBranchPruneDefaultUnknown.Text)
	}
}
