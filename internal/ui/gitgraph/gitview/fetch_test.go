package gitview

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-22 (DEVDESK-920): F in the view, the fetch of the remote of the upstream and then the
// fast-forward and nothing else, on real repositories and the real git. The key is pressed in the
// view, the router's part is the rig's, and what is asserted is read from the repositories, the
// registry and the footer.

const (
	sentenceLocalChanges = "Working tree has local changes: "
	sentenceDiverged     = "main has diverged from origin/main: nothing was changed"
	// the same refusal found once the fetch ran: the branch was not moved, the remote-tracking references were
	sentenceDivergedFetched = "main has diverged from origin/main: the branch was not moved"
)

// pair is a working copy and the repository it was cloned from, which a test advances.
func pair(t *testing.T) (upstream, working *gitrepo.Repo) {
	t.Helper()
	upstream = gitrepo.New(t)
	return upstream, upstream.Clone("working")
}

// ahead puts n commits on the upstream.
func ahead(upstream *gitrepo.Repo, n int) {
	for i := range n {
		upstream.CommitFile(fmt.Sprintf("up%d.txt", i), "x\n", fmt.Sprintf("upstream %d", i))
	}
}

// fetched is pressed F: the view after the key, the run the router admitted (nil when the key
// started nothing), and what the footer said right after the key.
type fetched struct {
	m      Model
	f      *inflight
	g      *rig
	after  string
	status string
}

// greyed checks the key is greyed in the header with this reason: the header and the key read one
// availability (Rule 130), so what the key refuses with is what the header greys it for.
func greyedKey(t *testing.T, m Model, reason string) {
	t.Helper()
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Fetch) {
		t.Errorf("F is lit although it is refused with %q", reason)
	}
	if got := m.availability().Fetch.Reason; !strings.HasPrefix(got, reason) {
		t.Errorf("the header says %q, want %q", got, reason)
	}
}

func pressF(t *testing.T, m Model) fetched {
	t.Helper()
	g := newRig(t)
	m, f, busy := g.pressed(m, "F")
	if busy != nil {
		t.Fatalf("the router refused the run: %v", busy)
	}
	return fetched{m: m, f: f, g: g, after: footerNow(m), status: m.status().Text}
}

// finish runs the Cmd of the write and settles its result.
func (p fetched) finish(t *testing.T) (Model, GitOpResultMsg) {
	t.Helper()
	if p.f == nil {
		t.Fatalf("F started nothing (footer %q)", p.after)
	}
	return p.f.finish(p.m)
}

// refused checks that F started nothing and said sentence at Warn, and that no run was registered.
func (p fetched) refused(t *testing.T, sentence string) {
	t.Helper()

	if p.f != nil {
		t.Fatalf("F started a write: footer %q", p.after)
	}
	if !strings.HasPrefix(p.after, sentence) || p.m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at %v, want %q at Warn", p.after, p.m.footer.Level(), sentence)
	}
	if runs := p.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
	if p.m.Running() {
		t.Error("the view runs an operation for a refused key")
	}
}

func trackingRef(r *gitrepo.Repo) string {
	return r.Try("rev-parse", "--verify", "--quiet", "refs/remotes/origin/main").Stdout
}

// The branch is behind and the tree is clean: F fetches, fast-forwards, says how many commits and
// reads the graph and the counts again.
func TestFFastForwardsABranchThatIsBehindItsUpstream(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	rows := len(m.graph.Items())
	ahead(up, 2)
	before := work.Head()

	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	if p.status != "Fetching origin..." {
		t.Errorf("while it runs the footer says %q", p.status)
	}
	if !p.m.WantsBlink() {
		t.Error("the activity dot of the running operation is not asked for")
	}
	m, res := p.finish(t)

	if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 2 commits" || p.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, p.g.footer, p.g.level, res.Detail)
	}
	if work.Head() != up.Head() || work.Head() == before {
		t.Errorf("HEAD = %s, want the upstream's %s", work.Head(), up.Head())
	}
	if strings.TrimSpace(work.Git("rev-list", "--merges", "--count", before+"..HEAD")) != "0" {
		t.Error("the fast-forward made a merge commit")
	}
	// the graph and the counts were read again
	if got := len(m.graph.Items()); got != rows+2 {
		t.Errorf("the graph holds %d commits, want %d", got, rows+2)
	}
	if h := headerOf(m); h["Tracking"] != "⇡0 ⇣0" {
		t.Errorf("header = %v", h)
	}
	if m.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), work.Root)) != 0 {
		t.Error("the repository or the place is still held")
	}
}

func TestFSaysOneCommitInTheSingular(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	ahead(up, 1)
	p := pressF(t, m)
	p.finish(t)
	if p.g.footer != "Fast-forwarded main: 1 commit" {
		t.Errorf("footer = %q", p.g.footer)
	}
}

func TestFSaysWhenThereIsNothingToFetch(t *testing.T) {
	_, work := pair(t)
	m := openedWritable(t, work.Root)
	head := work.Head()
	p := pressF(t, m)
	_, res := p.finish(t)
	if res.Outcome != OutcomeDone || p.g.footer != "Fetched origin: already up to date" || p.g.level != components.LevelInfo {
		t.Errorf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
	}
	if work.Head() != head {
		t.Error("HEAD moved")
	}
}

// Local commits the upstream does not have are not a reason to refuse: nothing is pulled, so the
// branch is up to date as far as F is concerned (it never pushes).
func TestFOnABranchThatIsOnlyAheadFetchesAndLeavesItAlone(t *testing.T) {
	up, work := pair(t)
	work.CommitFile("mine.txt", "m\n", "mine")
	m := openedWritable(t, work.Root)
	head := work.Head()
	ahead(up, 0)
	p := pressF(t, m)
	_, res := p.finish(t)
	if res.Outcome != OutcomeDone || p.g.footer != "Fetched origin: already up to date" || work.Head() != head {
		t.Errorf("outcome %v, footer %q, HEAD moved: %v", res.Outcome, p.g.footer, work.Head() != head)
	}
}

// A work tree with changes is refused before anything is fetched, with the files in cause: staged,
// unstaged and untracked each, and the refusal costs the repository nothing.
func TestFIsRefusedOnAWorkTreeWithChangesAndNamesTheFiles(t *testing.T) {
	for name, change := range map[string]func(r *gitrepo.Repo){
		"unstaged":  func(r *gitrepo.Repo) { r.WriteFile("README.md", "edited\n") },
		"staged":    func(r *gitrepo.Repo) { r.WriteFile("new.txt", "n\n"); r.Git("add", "new.txt") },
		"untracked": func(r *gitrepo.Repo) { r.WriteFile("scratch.txt", "s\n") },
	} {
		t.Run(name, func(t *testing.T) {
			up, work := pair(t)
			change(work)
			ahead(up, 1)
			m := openedWritable(t, work.Root)
			head, tracking := work.Head(), trackingRef(work)

			greyedKey(t, m, sentenceLocalChanges)
			p := pressF(t, m)

			p.refused(t, sentenceLocalChanges)
			if want := name; name != "unstaged" && !strings.Contains(p.after, map[string]string{"staged": "new.txt", "untracked": "scratch.txt"}[want]) {
				t.Errorf("the footer does not name the file: %q", p.after)
			}
			if name == "unstaged" && !strings.Contains(p.after, "README.md") {
				t.Errorf("the footer does not name the file: %q", p.after)
			}
			if work.Head() != head || trackingRef(work) != tracking {
				t.Error("a refused F fetched or moved something")
			}
		})
	}
}

// The files are bounded: a hundred changed files make a sentence of a few names and a count.
func TestTheRefusalForChangesNamesAFewFilesAndCountsTheRest(t *testing.T) {
	_, work := pair(t)
	for i := range 30 {
		work.WriteFile(fmt.Sprintf("untracked-%02d.txt", i), "x\n")
	}
	m := openedWritable(t, work.Root)
	greyedKey(t, m, sentenceLocalChanges)
	p := pressF(t, m)
	p.refused(t, sentenceLocalChanges)
	if !strings.Contains(p.after, "untracked-00.txt, untracked-01.txt, untracked-02.txt and 27 more") && !strings.Contains(p.after, "and 27 more") {
		t.Errorf("footer = %q", p.after)
	}
}

// A branch that has diverged is refused before anything is fetched, and a repository whose
// divergence only shows once the fetch brought what the remote has is refused after it, with the
// branch where it was.
func TestFIsRefusedOnADivergedBranch(t *testing.T) {
	t.Run("shown", func(t *testing.T) {
		up, work := pair(t)
		ahead(up, 1)
		work.Git("fetch", "--quiet")
		work.CommitFile("mine.txt", "m\n", "mine")
		m := openedWritable(t, work.Root)
		head, tracking := work.Head(), trackingRef(work)
		ahead(up, 1) // a second upstream commit nobody fetched yet: a fetch would change the tracking ref

		greyedKey(t, m, sentenceDiverged)
		p := pressF(t, m)

		p.refused(t, sentenceDiverged)
		if work.Head() != head || trackingRef(work) != tracking {
			t.Error("a refused F fetched or moved something")
		}
	})
	t.Run("found by the fetch", func(t *testing.T) {
		up, work := pair(t)
		work.CommitFile("mine.txt", "m\n", "mine")
		m := openedWritable(t, work.Root)
		head := work.Head()
		ahead(up, 1)

		p := pressF(t, m)
		if p.f == nil {
			t.Fatalf("F refused what the view could not know: %q", p.after)
		}
		m, res := p.finish(t)

		if res.Outcome != OutcomeRefused || p.g.footer != sentenceDivergedFetched || p.g.level != components.LevelWarning {
			t.Fatalf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
		}
		if work.Head() != head {
			t.Error("the branch moved")
		}
		// the fetch did happen: the counts the view shows are read again and true
		if h := headerOf(m); h["Tracking"] != "⇡1 ⇣1" {
			t.Errorf("header = %v, want the counts after the fetch", h)
		}
		if m.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), work.Root)) != 0 {
			t.Error("the repository is still held")
		}
	})
}

// F is greyed, with the registry's reason, where there is nothing to fetch: no upstream, a detached
// HEAD, a bare repository and an upstream that lives on a local branch.
func TestFIsGreyedWithItsReasonWhereThereIsNothingToFetch(t *testing.T) {
	t.Run("no upstream", func(t *testing.T) {
		m := openedWritable(t, newRepo(t).Root)
		greyedWith(t, m, gitgraph.ReasonNoUpstream.Text)
	})
	t.Run("detached", func(t *testing.T) {
		_, work := pair(t)
		work.Git("checkout", "--detach", work.Head())
		greyedWith(t, openedWritable(t, work.Root), gitgraph.ReasonHeadDetached.Text)
	})
	t.Run("bare", func(t *testing.T) {
		bare := gitrepo.Bare(t)
		greyedWith(t, openedWritable(t, bare.Root), gitgraph.ReasonBareRepository.Text)
	})
	t.Run("a local upstream", func(t *testing.T) {
		_, work := pair(t)
		work.Git("branch", "side")
		work.Git("config", "branch.main.remote", ".")
		work.Git("config", "branch.main.merge", "refs/heads/side")
		greyedWith(t, openedWritable(t, work.Root), "The upstream cannot be fetched: it is a local branch")
	})
	t.Run("a remote whose name is not valid", func(t *testing.T) {
		_, work := pair(t)
		work.Git("config", "remote.-x.url", work.Root)
		work.Git("config", "remote.-x.fetch", "+refs/heads/*:refs/remotes/-x/*")
		work.Git("update-ref", "refs/remotes/-x/main", work.Head())
		work.Git("config", "branch.main.remote", "-x")
		greyedWith(t, openedWritable(t, work.Root), "The upstream cannot be fetched: its remote name is not valid")
	})
}

func greyedWith(t *testing.T, m Model, reason string) {
	t.Helper()
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Fetch) {
		t.Fatalf("F is lit, want it greyed with %q", reason)
	}
	p := pressF(t, m)
	p.refused(t, reason)
}

// F is lit where it applies, and the platform that does not write greys it (D211).
func TestFIsLitOnARepositoryThatTracksAnUpstream(t *testing.T) {
	_, work := pair(t)
	m := openedWritable(t, work.Root)
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Fetch) {
		t.Errorf("F is greyed: %q", m.availability().Fetch.Reason)
	}
	// the header and the key read one computation: a platform that does not write says so
	m.reads.platform = nil
	m.facts.GOOS = "darwin"
	if got := m.availability().Fetch.Reason; got != gitgraph.ReasonWritesNeedLinux.Text {
		t.Errorf("on macOS F says %q", got)
	}
}

// Asked before the references told which remote the upstream is on, F says it is reading and starts
// nothing: an upstream the view does not know is not one it may fetch.
func TestFBeforeTheReferencesAreReadStartsNothing(t *testing.T) {
	_, work := pair(t)
	writable(t)
	isolate(t)
	m := linux(sized(New(work.Root)))
	p := pressF(t, m)
	p.refused(t, "Reading the repository")
}

// pull.rebase, pull.ff and the settings of the branch are the settings of `git pull`, which F never
// runs: whatever they say, the branch is fast-forwarded, no merge commit is made, nothing is rebased
// and nothing is stashed.
func TestFStaysAFastForwardWhateverPullIsConfiguredTo(t *testing.T) {
	for name, set := range map[string][][2]string{
		"pull.rebase=true":                 {{"pull.rebase", "true"}},
		"pull.ff=false":                    {{"pull.ff", "false"}},
		"pull.ff=only":                     {{"pull.ff", "only"}},
		"branch.main.rebase=true":          {{"branch.main.rebase", "true"}},
		"branch.main.mergeOptions":         {{"branch.main.mergeOptions", "--no-ff --autostash"}},
		"rebase.autoStash and merge.ff":    {{"rebase.autoStash", "true"}, {"merge.ff", "false"}, {"merge.autoStash", "true"}},
		"pull.rebase=true, branch.rebase":  {{"pull.rebase", "true"}, {"branch.main.rebase", "interactive"}},
		"merge.ff=false (no fast-forward)": {{"merge.ff", "false"}},
	} {
		t.Run(name, func(t *testing.T) {
			up, work := pair(t)
			for _, kv := range set {
				work.Git("config", kv[0], kv[1])
			}
			m := openedWritable(t, work.Root)
			ahead(up, 3)
			before := work.Head()

			p := pressF(t, m)
			_, res := p.finish(t)

			if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 3 commits" {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.Detail)
			}
			if work.Head() != up.Head() {
				t.Errorf("HEAD = %s, want the upstream's %s", work.Head(), up.Head())
			}
			if n := strings.TrimSpace(work.Git("rev-list", "--merges", "--count", before+"..HEAD")); n != "0" {
				t.Errorf("%s merge commits were made", n)
			}
			// a fast-forward replays nothing: the old HEAD is an ancestor, and the three commits are the upstream's own
			if work.Try("merge-base", "--is-ancestor", before, "HEAD").Err != nil {
				t.Error("the old HEAD is not an ancestor of the new one: the branch was rebased")
			}
			if stash := strings.TrimSpace(work.Git("stash", "list")); stash != "" {
				t.Errorf("a stash was made: %q", stash)
			}
			if !strings.Contains(work.Git("reflog", "-1", "--format=%gs"), "Fast-forward") {
				t.Errorf("the reflog does not say a fast-forward: %q", work.Git("reflog", "-1", "--format=%gs"))
			}
		})
	}
}

// With `pull.rebase=true` a diverged branch is still refused and not rebased: the local commit is
// the one it was.
func TestFDoesNotRebaseADivergedBranchWhateverPullIsConfiguredTo(t *testing.T) {
	up, work := pair(t)
	work.Git("config", "pull.rebase", "true")
	work.CommitFile("mine.txt", "m\n", "mine")
	m := openedWritable(t, work.Root)
	head := work.Head()
	ahead(up, 1)

	p := pressF(t, m)
	_, res := p.finish(t)

	if res.Outcome != OutcomeRefused || work.Head() != head {
		t.Errorf("outcome %v, HEAD moved: %v", res.Outcome, work.Head() != head)
	}
}

// A tag the remote moved keeps its local value and the remote-tracking branch of a branch the remote
// deleted stays, even when the configuration asks git to prune (the user's decision of 2026-12-07).
func TestFMovesNoTagAndDeletesNoReference(t *testing.T) {
	up, work := pair(t)
	up.Git("tag", "v1")
	up.Git("branch", "gone")
	work.Git("fetch", "--tags", "--quiet")
	work.Git("config", "fetch.prune", "true")
	work.Git("config", "fetch.pruneTags", "true")
	work.Git("tag", "local-only")
	tag := work.Git("rev-parse", "v1")
	up.CommitFile("recut.txt", "r\n", "recut")
	up.Git("tag", "-f", "v1")
	up.Git("branch", "-D", "gone")
	m := openedWritable(t, work.Root)

	p := pressF(t, m)
	_, res := p.finish(t)

	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.Detail)
	}
	if got := work.Git("rev-parse", "v1"); got != tag {
		t.Errorf("the tag the remote moved is %s here, want it left on %s", got, tag)
	}
	if up.Git("rev-parse", "v1") == tag {
		t.Fatal("the control is wrong: the remote did not move the tag")
	}
	if work.Try("rev-parse", "--verify", "--quiet", "refs/remotes/origin/gone").Err != nil {
		t.Error("the remote-tracking branch of the deleted branch was pruned")
	}
	if work.Git("tag", "--list", "local-only") != "local-only" {
		t.Error("a tag only this repository has was deleted")
	}
}

// No hook of the repository runs: a hook is a program of the repository (D209), and the
// fast-forward still happens.
func TestFRunsNoHookOfTheRepository(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	for _, hook := range []string{"post-merge", "reference-transaction"} {
		t.Run(hook, func(t *testing.T) {
			control := gitrepo.NewSentinel(t)
			upC, rawC := pair(t)
			upC.CommitFile("second.txt", "two\n", "add second.txt")
			rawC.WriteHook(hook, control.ScriptText())
			rawC.Git("fetch", "--quiet")
			rawC.Git("merge", "--ff-only", "--quiet", "@{u}")
			control.SentinelExists(t)

			prog := gitrepo.NewSentinel(t)
			up, work := pair(t)
			up.CommitFile("second.txt", "two\n", "add second.txt")
			work.WriteHook(hook, prog.ScriptText())
			m := openedWritable(t, work.Root)

			p := pressF(t, m)
			_, res := p.finish(t)

			if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 1 commit" {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.Detail)
			}
			prog.NoSentinel(t)
		})
	}
}

// Another process moved HEAD between what the view showed and the key: the check right before the
// command refuses, and nothing is fetched.
func TestFIsRefusedWhenHeadMovedSinceItWasDisplayed(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	ahead(up, 1)
	p := pressF(t, m) // the key, with the display as it was
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	work.CommitFile("elsewhere.txt", "e\n", "committed in a terminal") // the repository moves before the Cmd runs
	tracking := trackingRef(work)

	_, res := p.finish(t)

	if res.Outcome != OutcomeRefused || p.g.footer != sentenceChanged {
		t.Errorf("outcome %v, footer %q", res.Outcome, p.g.footer)
	}
	if trackingRef(work) != tracking {
		t.Error("the refused F fetched")
	}
}

// A change made in the work tree after the view showed it clean is the same: the status is part of
// the basis.
func TestFIsRefusedWhenTheWorkTreeChangedSinceItWasDisplayed(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	ahead(up, 1)
	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	work.WriteFile("README.md", "edited in an editor\n")
	tracking := trackingRef(work)

	_, res := p.finish(t)

	if res.Outcome != OutcomeRefused || p.g.footer != sentenceChanged || trackingRef(work) != tracking {
		t.Errorf("outcome %v, footer %q, fetched: %v", res.Outcome, p.g.footer, trackingRef(work) != tracking)
	}
}

// The remote the view showed is the one that is fetched or nothing is: a configuration that now says
// another remote is a repository that changed.
func TestFFetchesNothingWhenTheRemoteOfTheBranchChanged(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	ahead(up, 1)
	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	work.Git("remote", "add", "second", up.Root)
	work.Git("config", "branch.main.remote", "second")
	tracking := trackingRef(work)

	_, res := p.finish(t)

	if res.Outcome != OutcomeRefused || p.g.footer != sentenceChanged || trackingRef(work) != tracking {
		t.Errorf("outcome %v, footer %q, fetched: %v", res.Outcome, p.g.footer, trackingRef(work) != tracking)
	}
}

// `ws` holds the repository while it syncs it: F of the view is refused with the registry's sentence
// and fetches nothing, and the other way round.
func TestFIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	up, work := pair(t)
	m := openedWritable(t, work.Root)
	ahead(up, 1)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, work.Root)
	tracking := trackingRef(work)

	m, f, _ := g.pressed(m, "F")

	if f != nil || !strings.Contains(footerNow(m), sentenceBusy) {
		t.Errorf("F started a write on a held repository: %q", footerNow(m))
	}
	if trackingRef(work) != tracking {
		t.Error("it fetched")
	}
}

// A fetch that cannot reach the remote is named as GG-21 names it (a closed port over http is `could not
// connect`, over ssh `connection refused`), and the branch has not moved.
func TestFNamesAFailureOfTheNetworkAndLeavesTheBranchAlone(t *testing.T) {
	noProxy(t)
	r := trackedAt(t, fmt.Sprintf("http://127.0.0.1:%d/repo.git", closedPort(t)))
	m := openedWritable(t, r.Root)
	head := r.Head()

	p := pressF(t, m)
	m, res := p.finish(t)

	if res.Outcome != OutcomeFailed || p.g.footer != "Cannot reach origin: could not connect" || p.g.level != components.LevelError {
		t.Errorf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
	}
	if r.Head() != head {
		t.Error("the branch moved")
	}
	if m.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), r.Root)) != 0 {
		t.Error("the place or the repository is held")
	}
}

// trackedAt is a repository whose branch tracks origin/main of a remote at url that was never
// reachable: the tracking reference is made by hand.
func trackedAt(t *testing.T, url string) *gitrepo.Repo {
	t.Helper()
	r := repoWithRemote(t, url)
	r.Git("update-ref", "refs/remotes/origin/main", r.Head())
	r.Git("config", "branch.main.remote", "origin")
	r.Git("config", "branch.main.merge", "refs/heads/main")
	return r
}

// esc stops the fetch: the operation ends as cancelled, the branch is where it was and the place is
// free.
func TestEscStopsAFetchThatIsRunning(t *testing.T) {
	srv := newStallServer(t)
	r := trackedAt(t, srv.url())
	m := openedWritable(t, r.Root)
	head := r.Head()

	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	m = p.m
	done := make(chan GitOpResultMsg, 1)
	go func() { done <- p.f.work().(GitOpResultMsg) }()
	srv.waitForConnection(t)

	m, _ = press(t, m, "esc")
	if footerNow(m) != noteCancelling {
		t.Fatalf("footer after esc = %q", footerNow(m))
	}
	var res GitOpResultMsg
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the fetch did not end after esc")
	}
	m = p.g.settle(m, res)

	if res.Outcome != OutcomeCancelled || p.g.footer != DetailCancelled {
		t.Errorf("outcome %v, footer %q", res.Outcome, p.g.footer)
	}
	if r.Head() != head || m.Running() {
		t.Error("the branch moved or the place is held")
	}
}

// An audit that refuses (a program the repository's configuration names) refuses F first, and
// nothing is fetched.
func TestFIsRefusedWhenTheConfigurationOfTheRepositoryNamesAProgram(t *testing.T) {
	up, work := pair(t)
	ahead(up, 1)
	work.Git("config", "core.sshCommand", "/bin/false")
	m := openedWritable(t, work.Root)
	tracking := trackingRef(work)

	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	_, res := p.finish(t)

	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused || trackingRef(work) != tracking {
		t.Errorf("outcome %v, refusal %+v, fetched: %v", res.Outcome, res.Refusal, trackingRef(work) != tracking)
	}
}

// A fast-forward that git refuses (a folder of the work tree that cannot be written to, so a file the
// remote brings cannot be made) is a failure of the repository, never named as one of the network, and
// the branch has not moved.
func TestAFailedFastForwardIsNotNamedAsANetworkFailure(t *testing.T) {
	skip.OnWindows(t, "permissions of a folder")
	if os.Geteuid() == 0 {
		t.Skip("root writes to a folder whatever its permissions")
	}
	up := gitrepo.New(t)
	up.CommitFile("sub/a.txt", "a\n", "add sub/a.txt")
	work := up.Clone("working")
	up.CommitFile("sub/b.txt", "b\n", "add sub/b.txt")
	m := openedWritable(t, work.Root)
	head := work.Head()
	if err := os.Chmod(work.Path("sub"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(work.Path("sub"), 0o755) })

	p := pressF(t, m)
	if p.f == nil {
		t.Fatalf("F started nothing: %q", p.after)
	}
	_, res := p.finish(t)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.Detail)
	}
	for _, word := range []string{"Cannot reach", "Authentication", "network", "timed out"} {
		if strings.Contains(res.Detail, word) {
			t.Errorf("a failure of the fast-forward is named as the network's: %q", res.Detail)
		}
	}
	if work.Head() != head {
		t.Error("the branch moved although the fast-forward failed")
	}
}

// A write asked for by another path than the key (startWrite called with the Write of F) meets the
// same refusals: the Precheck reads the availability again.
func TestTheWriteOfFIsRefusedByItsPrecheckWhateverStartedIt(t *testing.T) {
	up, work := pair(t)
	work.WriteFile("scratch.txt", "s\n")
	ahead(up, 1)
	m := openedWritable(t, work.Root)
	g := newRig(t)

	m, f, _ := g.begin(m, m.fetchWrite(m.tracking()))

	if f != nil || !strings.HasPrefix(footerNow(m), sentenceLocalChanges) || len(g.reg.Snapshot()) != 0 {
		t.Errorf("a refused write started: footer %q, runs %+v", footerNow(m), g.reg.Snapshot())
	}
}

// An upstream the fetch does not refresh (it lives under another name than the remote's own) greys F
// with the registry's reason, and so does a branch whose remote the references did not tell.
func TestFIsGreyedWhenTheFetchWouldNotRefreshTheUpstream(t *testing.T) {
	t.Run("another namespace", func(t *testing.T) {
		up, work := pair(t)
		work.Git("config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/other/*")
		work.Git("update-ref", "refs/remotes/other/main", up.Head())
		greyedWith(t, openedWritable(t, work.Root), "The upstream cannot be fetched: it is not tracked under its remote's own name")
	})
	t.Run("a remote the references did not tell", func(t *testing.T) {
		_, work := pair(t)
		m := openedWritable(t, work.Root)
		m.refsRead = false // the read of the references failed: the status header names the upstream, not its remote
		m.refs = gitread.RefList{}
		greyedKey(t, m, "The upstream cannot be fetched: its remote could not be read")
	})
}

// Whatever the repository's own configuration says of its fetch, F writes under refs/remotes/<remote>/
// and nowhere else: another local branch that holds unpushed work and a local tag keep their values
// (in ws too: TestSyncWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays).
func TestFWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays(t *testing.T) {
	for name, setup := range map[string][][3]string{
		"a forced refspec onto another local branch": {{"--add", "remote.origin.fetch", "+refs/heads/main:refs/heads/feature"}},
		"a forced refspec onto the tags":             {{"--add", "remote.origin.fetch", "+refs/tags/*:refs/tags/*"}},
		"a forced refspec onto every local branch":   {{"--add", "remote.origin.fetch", "+refs/heads/*:refs/heads/*"}},
		"a mirror": {{"", "remote.origin.mirror", "true"}},
	} {
		t.Run(name, func(t *testing.T) {
			up, work := pair(t)
			up.Git("tag", "v1")
			work.Git("fetch", "--tags", "--quiet")
			work.Git("checkout", "-q", "-b", "feature")
			work.CommitFile("work.txt", "local unpushed work\n", "local unpushed work")
			work.Git("checkout", "-q", "main")
			feature, tag := work.Git("rev-parse", "feature"), work.Git("rev-parse", "v1")
			up.CommitFile("second.txt", "two\n", "second")
			up.Git("tag", "-f", "v1")
			up.Git("tag", "v2")
			for _, c := range setup {
				args := []string{"config"}
				if c[0] != "" {
					args = append(args, c[0])
				}
				work.Git(append(args, c[1], c[2])...)
			}
			m := openedWritable(t, work.Root)

			p := pressF(t, m)
			_, res := p.finish(t)

			if res.Outcome != OutcomeDone || p.g.footer != "Fast-forwarded main: 1 commit" {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.Detail)
			}
			if got := work.Git("rev-parse", "feature"); got != feature {
				t.Errorf("another local branch moved to %s: its unpushed work was overwritten", got)
			}
			if got := work.Git("rev-parse", "v1"); got != tag {
				t.Errorf("a local tag moved to %s", got)
			}
			if work.Git("tag", "--list", "v2") != "v2" {
				t.Error("a new tag was not followed")
			}
		})
	}
}

// esc between the fetch and the fast-forward ends the operation as cancelled with nothing moved, and
// esc once the fast-forward started lets it finish: the work tree is whole and the result says so.
func TestEscBetweenTheFetchAndTheFastForward(t *testing.T) {
	for _, step := range []string{"fetched", "ready"} {
		t.Run("before: "+step, func(t *testing.T) {
			up, work := pair(t)
			m := openedWritable(t, work.Root)
			ahead(up, 1)
			head := work.Head()
			p := pressF(t, m)
			if p.f == nil {
				t.Fatalf("F started nothing: %q", p.after)
			}
			cancel := p.m.op.cancel
			t.Cleanup(git.SwapSyncStepForTest(func(at string) {
				if at == step {
					cancel()
				}
			}))

			m, res := p.finish(t)

			if res.Outcome != OutcomeCancelled {
				t.Errorf("outcome %v (%q), want cancelled: not a detached HEAD, not a repository that changed", res.Outcome, res.Detail)
			}
			if work.Head() != head || work.Git("status", "--porcelain") != "" || m.Running() {
				t.Error("the branch moved, the work tree changed or the place is held")
			}
		})
	}
	t.Run("once the fast-forward started", func(t *testing.T) {
		up, work := pair(t)
		m := openedWritable(t, work.Root)
		ahead(up, 20)
		p := pressF(t, m)
		if p.f == nil {
			t.Fatalf("F started nothing: %q", p.after)
		}
		reached, release := make(chan struct{}), make(chan struct{})
		t.Cleanup(git.SwapSyncStepForTest(func(at string) {
			if at == "merging" {
				close(reached)
				<-release
			}
		}))
		done := make(chan GitOpResultMsg, 1)
		go func() { done <- p.f.work().(GitOpResultMsg) }()
		<-reached

		m, _ = press(t, p.m, "esc")
		close(release)
		res := <-done
		m = p.g.settle(m, res)

		if res.Outcome != OutcomeDone || p.g.footer != DetailDoneBeforeCancel {
			t.Errorf("outcome %v, footer %q, want the fast-forward to finish and say so", res.Outcome, p.g.footer)
		}
		if work.Head() != up.Head() || work.Git("status", "--porcelain") != "" {
			t.Errorf("the work tree is not whole: HEAD %s, status %q", work.Head(), work.Git("status", "--porcelain"))
		}
		if m.Running() {
			t.Error("the place is held")
		}
	})
}

// A lock another process holds on a remote-tracking reference the fetch would write is met before
// the fetch when the view knows the reference, and by git itself when it does not: both are said with
// the registry's sentence for a lock, never with the network's fallback.
func TestFSaysALockOnARemoteTrackingReferenceWithTheRegistrysSentence(t *testing.T) {
	t.Run("a reference the view knows", func(t *testing.T) {
		up, work := pair(t)
		up.Git("branch", "x")
		work.Git("fetch", "--quiet")
		m := openedWritable(t, work.Root)
		ahead(up, 1)
		lockAt(t, work, "refs/remotes/origin/x.lock")
		head, tracking := work.Head(), trackingRef(work)

		p := pressF(t, m)
		if p.f == nil {
			t.Fatalf("F started nothing: %q", p.after)
		}
		_, res := p.finish(t)

		if res.Outcome != OutcomeRefused || p.g.footer != sentenceLock("refs/remotes/origin/x.lock") {
			t.Errorf("outcome %v, footer %q", res.Outcome, p.g.footer)
		}
		if work.Head() != head || trackingRef(work) != tracking {
			t.Error("the check let the fetch start")
		}
	})
	t.Run("a reference the fetch creates", func(t *testing.T) {
		up, work := pair(t)
		m := openedWritable(t, work.Root)
		up.Git("branch", "fresh")
		lockAt(t, work, "refs/remotes/origin/fresh.lock")
		head := work.Head()

		p := pressF(t, m)
		if p.f == nil {
			t.Fatalf("F started nothing: %q", p.after)
		}
		_, res := p.finish(t)

		if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeLockHeld ||
			p.g.footer != sentenceLock("refs/remotes/origin/fresh.lock") || p.g.level != components.LevelError {
			t.Errorf("outcome %v, refusal %+v, footer %q at %v: the lock git met is not said as a lock", res.Outcome, res.Refusal, p.g.footer, p.g.level)
		}
		if work.Head() != head {
			t.Error("the branch moved")
		}
	})
}

// The references of the remote the view knows are declared to the check, the upstream first, and one a
// lock path cannot be made of is left out rather than refusing the key.
func TestTheFetchDeclaresTheRemoteTrackingReferencesItKnows(t *testing.T) {
	up, work := pair(t)
	up.Git("branch", "x")
	up.Git("branch", "dir/y")
	work.Git("fetch", "--quiet")
	m := openedWritable(t, work.Root)

	got := m.fetchRefs("main", "origin/main", "origin")

	want := map[string]bool{"refs/heads/main": true, "refs/remotes/origin/main": true, "refs/remotes/origin/x": true, "refs/remotes/origin/dir/y": true}
	for _, r := range got {
		delete(want, r)
	}
	if len(want) != 0 || got[0] != "refs/heads/main" || got[1] != "refs/remotes/origin/main" {
		t.Errorf("refs = %v, missing %v", got, want)
	}
	m.refs.Remotes = append(m.refs.Remotes, gitread.Ref{Kind: gitread.RefRemote, Name: "origin/bad.lock", Full: "refs/remotes/origin/bad.lock"})
	for _, r := range m.fetchRefs("main", "origin/main", "origin") {
		if strings.HasSuffix(r, ".lock") {
			t.Errorf("%q is declared: no lock path can be made of it", r)
		}
	}
}
