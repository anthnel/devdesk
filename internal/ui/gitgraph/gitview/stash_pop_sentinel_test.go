package gitview

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-36b (DEVDESK-937, D248), step 6: a pop through the view runs no program the repository names (the raw command is the
// control). A stash apply is the first write of the view that merges content, so a merge driver is in reach: the
// repository's is refused, the user's own runs.

// popThroughTheView presses enter and Apply on the recorded entry and returns how it ended.
func popThroughTheView(t *testing.T, r *gitrepo.Repo, sha string) (Outcome, *flow) {
	t.Helper()
	f := openStash(t, r).askPop(sha).pickApply()
	_, _, res := outcomeOf(f)
	if res == nil {
		return OutcomeRefused, f
	}
	return res.Outcome, f
}

// assertPopped says the entry of stashedChange was applied and dropped.
func assertPopped(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	if got := readFileOf(t, r, "a.txt"); got != "popped a\n" {
		t.Errorf("a.txt is %q, want the entry applied", got)
	}
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the pop is done and the stack holds %v", got)
	}
}

// stashedChange records an entry that changes a.txt and holds u.txt.
func stashedChange(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	r.WriteFile("a.txt", "popped a\n")
	r.WriteFile("u.txt", "untracked body\n")
	return stashNow(t, r, "main", r.Root, "armed")
}

func TestAPopRunsNoHookOfTheRepositoryThroughTheView(t *testing.T) {
	skipNoSentinel(t)
	hooks := []string{"pre-commit", "post-commit", "pre-merge-commit", "post-checkout", "post-merge",
		"reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, string, *gitrepo.Sentinel) {
		t.Helper()
		r := stashBase(t)
		sha := stashedChange(t, r)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		s.Reset()
		return r, sha, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			isolated(t)
			cr, _, cs := build(t, name)
			cr.Try("stash", "pop")
			controlFired = controlFired || len(cs.Calls()) > 0

			r, sha, s := build(t, name)
			if outcome, f := popThroughTheView(t, r, sha); outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, f.g.footer)
			}
			assertPopped(t, r)
			s.NoSentinel(t)
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

func TestNoVectorRunsDuringAPopThroughTheView(t *testing.T) {
	skipNoSentinel(t)
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			isolated(t)
			r := stashBase(t)
			sha := stashedChange(t, r) // before arming: arming commits, the entry stays
			tr := r.Arm(v)
			// these traps leave a change of README.md, and a pop asks for a clean tree: the committed content is written back
			// without git, which would start a filter of another trap
			if v == gitrepo.DiffExternal || v == gitrepo.Textconv || v == gitrepo.DiffCommand {
				r.WriteFile("README.md", "changed by the trap\n")
			}
			tr.Reset()
			outcome, f := popThroughTheView(t, r, sha)
			tr.NoSentinel(t)
			switch outcome {
			case OutcomeDone:
				assertPopped(t, r)
			case OutcomeRefused:
				if got := stackOf(r); !slices.Contains(got, sha) {
					t.Errorf("refused and the stack is %v", got)
				}
			default:
				t.Errorf("outcome %v, footer %q", outcome, f.g.footer)
			}
		})
	}
}

// mergeWorld is an entry and a commit that both change m.txt, on different lines, under the attribute merge=trap: applying
// the entry merges the content, which is when git starts the driver of that name.
func mergeWorld(t *testing.T) (*gitrepo.Repo, string) {
	t.Helper()
	r := stashBase(t)
	commitFileAs(r, ".gitattributes", "m.txt merge=trap\n")
	commitFileAs(r, "m.txt", "one\n2\n3\n4\n5\n6\nlast\n")
	r.WriteFile("m.txt", "stashed\n2\n3\n4\n5\n6\nlast\n")
	sha := stashNow(t, r, "main", r.Root, "to merge")
	r.CommitFile("m.txt", "one\n2\n3\n4\n5\n6\ncommitted\n", "move m.txt")
	return r, sha
}

// refusedByTheAudit says the pop was refused with the audit's sentence, which names the key, and that nothing moved.
func refusedByTheAudit(t *testing.T, r *gitrepo.Repo, sha, key, file, want string) {
	t.Helper()
	spies := countStash(t)
	f := openStash(t, r).askPop(sha).pickApply()
	text, _, res := outcomeOf(f)
	if res == nil || res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused ||
		!strings.Contains(res.Refusal.Text, key) || text != res.Refusal.Text {
		t.Fatalf("result %+v, footer %q, want the audit's refusal naming %s", res, text, key)
	}
	if got := writeSpecs(spies); len(got) != 0 {
		t.Errorf("git was started to write: %v", got)
	}
	if got := readFileOf(t, r, file); got != want {
		t.Errorf("%s is %q, want it untouched", file, got)
	}
	stillHeld(t, popWorld{r: r, sha: sha})
}

func TestALocalMergeDriverRefusesThePopAndNeverRuns(t *testing.T) {
	skipNoSentinel(t)
	isolated(t)
	build := func() (*gitrepo.Repo, string, *gitrepo.Sentinel) {
		r, sha := mergeWorld(t)
		s := gitrepo.NewSentinel(t)
		r.SetConfig("merge.trap.driver", s.Script()+" %O %A %B")
		return r, sha, s
	}
	cr, _, cs := build()
	cr.Try("stash", "apply")
	cs.SentinelExists(t)

	r, sha, s := build()
	refusedByTheAudit(t, r, sha, "merge.<name>.driver", "m.txt", "one\n2\n3\n4\n5\n6\ncommitted\n")
	s.NoSentinel(t)
}

func TestALocalSmudgeFilterRefusesThePopAndNeverRuns(t *testing.T) {
	skipNoSentinel(t)
	isolated(t)
	build := func() (*gitrepo.Repo, string, *gitrepo.Sentinel) {
		r := stashBase(t)
		commitFileAs(r, ".gitattributes", "a.txt filter=trapf\n")
		sha := stashedChange(t, r)
		s := gitrepo.NewSentinel(t)
		r.SetConfig("filter.trapf.smudge", s.Script()) // after the stash, so that only the apply could start it
		return r, sha, s
	}
	cr, _, cs := build()
	cr.Try("stash", "apply")
	cs.SentinelExists(t)

	r, sha, s := build()
	refusedByTheAudit(t, r, sha, "filter.<name>.smudge", "a.txt", "base a\n")
	s.NoSentinel(t)
}

func TestTheUsersOwnMergeDriverRunsDuringAPop(t *testing.T) {
	skipNoSentinel(t)
	isolated(t)
	r, sha := mergeWorld(t)
	s := gitrepo.NewSentinel(t)
	userFile(t, "[merge \"trap\"]\n\tdriver = "+s.Script()+" %O %A %B\n")
	if outcome, f := popThroughTheView(t, r, sha); outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", outcome, f.g.footer)
	}
	s.SentinelExists(t)
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the stack is %v", got)
	}
}

func TestAPopRoutedToLFSWithoutGitLFSIsRefused(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	commitFileAs(r, ".gitattributes", gitattributesLFS)
	commitFileAs(r, "big.bin", "a pointer\n")
	r.WriteFile("big.bin", "another pointer\n")
	sha := stashNow(t, r, "main", r.Root, "lfs work")
	userFile(t, userDeclaresTheLFS)

	const want = "Git LFS is not installed: 1 file(s) would not be restored correctly"
	spies := countStash(t)
	f := openStash(t, r)
	f.m = withTools(t, f.m, lfsMachine(false))
	f.askPop(sha).pickApply()
	text, _, res := outcomeOf(f)
	if res == nil || res.Outcome != OutcomeRefused || text != want {
		t.Fatalf("result %+v, footer %q, want %q", res, text, want)
	}
	if got := writeSpecs(spies); len(got) != 0 {
		t.Errorf("git was started to write: %v", got)
	}
	if got := readFileOf(t, r, "big.bin"); got != "a pointer\n" {
		t.Errorf("big.bin is %q, want it untouched", got)
	}
	stillHeld(t, popWorld{r: r, sha: sha})
}
