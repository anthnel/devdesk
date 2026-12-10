package gitview

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-28, the button Create: one command, `git branch --no-track --end-of-options <name> <full hash>`, made on the
// commit the form froze, which moves nothing but the new reference. What each test asserts is read from the
// repository, the registry and the footer.

// created opens the form on the level the model is on, types the name, answers Create and runs the write.
func created(t *testing.T, m Model, name string) (*flow, GitOpResultMsg) {
	t.Helper()
	f := opensTheForm(t, m)
	f.typ(name)
	f.pickCreate()
	return f, f.result()
}

func TestCreateMakesTheBranchOnTheCommitAndTheGraphShowsIt(t *testing.T) {
	r := twoCommits(t)
	start := fullHash(r, "HEAD~1")
	before := snapshot(t, r)
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")

	f := opensTheForm(t, m)
	f.typ("feat")
	f.pickCreate()
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("Create did not start (footer %q)", text)
	}
	if f.m.branchForm != nil {
		t.Error("the form is still open while the branch is made: it is the confirmation, not a step before one")
	}
	if got := f.m.status().Text; got != "Creating feat..." {
		t.Errorf("while it runs the footer says %q", got)
	}
	res := f.result()

	if res.Outcome != OutcomeDone || res.Op != keymap.ActCreateBranch {
		t.Fatalf("outcome %v for %q: %s", res.Outcome, res.Op, res.LogText())
	}
	if f.g.footer != "Created feat at "+shortOfHash(start) || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v", f.g.footer, f.g.level)
	}
	if got := branchOf(r, "feat"); got != start {
		t.Errorf("feat is on %s, want the selected commit %s", got, start)
	}
	// the branch was made with the hash that was frozen, never with a name that could mean something else later
	if log := r.Git("reflog", "show", "--format=%gs", "feat"); !strings.Contains(log, "branch: Created from "+start) {
		t.Errorf("the reflog of feat says %q: the start was not the full hash", log)
	}
	// nothing else moved: HEAD, the index, the work tree and every other reference
	if after := snapshot(t, r); after != before {
		t.Errorf("the creation changed more than a reference:\nbefore %q\nafter  %q", before, after)
	}
	if got := namedBranches(r); got != "feat\nmain" {
		t.Errorf("branches = %q", got)
	}
	// the references were read again: the graph shows the name on that commit, and Branches lists it
	var labelled bool
	for _, row := range f.m.graph.Items() {
		if row.Commit.Hash == start && strings.Contains(row.refNames, "feat") {
			labelled = true
		}
	}
	if !labelled {
		t.Error("the graph does not show the new branch on its commit")
	}
	if _, ok := f.m.localBranch("feat"); !ok {
		t.Error("the Branches level does not list the new branch")
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunDone || len(jobs.HeldOn(runs, r.Root)) != 0 {
		t.Errorf("the registry still holds the repository: %+v", runs)
	}
	if f.m.Running() {
		t.Error("the operation still runs")
	}
}

func TestCreateOnBranchesMakesTheBranchAtHead(t *testing.T) {
	r := twoCommits(t)
	f, res := created(t, branchesAt(t, openedWritable(t, r.Root)), "feature/x")
	if res.Outcome != OutcomeDone || f.g.footer != "Created feature/x at "+shortOfHash(r.Head()) {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if branchOf(r, "feature/x") != r.Head() || head(r) != "refs/heads/main" {
		t.Errorf("feature/x is on %s, HEAD is %s", branchOf(r, "feature/x"), head(r))
	}
}

func TestCreateFromADetachedHeadSaysHeadIsStillDetached(t *testing.T) {
	r := twoCommits(t)
	r.Git("checkout", "-q", "--detach", "HEAD~1")
	f, res := created(t, branchesAt(t, openedWritable(t, r.Root)), "keep")
	want := "Created keep at " + shortOfHash(r.Head()) + " — HEAD is still detached"
	if res.Outcome != OutcomeDone || f.g.footer != want {
		t.Fatalf("outcome %v, footer %q, want %q", res.Outcome, f.g.footer, want)
	}
	if !isDetached(r) || branchOf(r, "keep") != r.Head() {
		t.Error("HEAD moved, or the branch is not on the commit HEAD is on")
	}
}

// Names git accepts that are not plain ASCII words: a path of branches, non-ASCII letters.
func TestCreateAcceptsWhatGitAccepts(t *testing.T) {
	for _, name := range []string{"feature/x", "release/1.2/rc1", "é/ü", "日本語", "a-b_c.d", "UPPER", "a@b"} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			f, res := created(t, branchesAt(t, openedWritable(t, r.Root)), name)
			if res.Outcome != OutcomeDone {
				text, _ := f.said()
				t.Fatalf("outcome %v (%q): %s", res.Outcome, text, res.LogText())
			}
			if !strings.Contains(namedBranches(r), name) {
				t.Errorf("branches = %q", namedBranches(r))
			}
		})
	}
}

// A name that is the name of a file or a folder of the repository is a branch like another: the file is not
// restored, not touched, not even looked at. The work tree holds a change to README.md that must survive.
func TestABranchNamedLikeAFileLeavesTheFileUntouched(t *testing.T) {
	for _, name := range []string{"README.md", "src", "docs"} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.CommitFile("src/main.go", "package main\n", "add src")
			r.CommitFile("docs/guide.md", "guide\n", "add docs")
			r.WriteFile("README.md", "# edited and not committed\n")
			r.WriteFile("src/new.go", "package main\n")
			before := snapshot(t, r)
			m := branchesAt(t, openedWritable(t, r.Root))

			f, res := created(t, m, name)
			if res.Outcome != OutcomeDone || f.g.footer != "Created "+name+" at "+shortOfHash(r.Head()) {
				t.Fatalf("outcome %v, footer %q (%s)", res.Outcome, f.g.footer, res.LogText())
			}
			if branchOf(r, name) != r.Head() {
				t.Errorf("the branch %s is not on HEAD", name)
			}
			if got := read(t, r, "README.md"); got != "# edited and not committed\n" {
				t.Errorf("README.md was changed: %q", got)
			}
			if after := snapshot(t, r); after != before {
				t.Errorf("the work tree or the index changed:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// A leading dash is refused with its sentence and is never given to git as an option: nothing is created, nothing
// is run, and the files that have such a name are not read.
func TestADashNameIsNeverAnOption(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("-x", "a file named like an option\n")
	before := snapshot(t, r)
	for _, name := range []string{"-x", "--force", "-f", "--delete", "-D", "--orphan", "-"} {
		f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
		f.pasteText(name)
		f.key("down", "enter")
		text, level := f.said()
		if text != "Branch names cannot start with -" || level != components.LevelError {
			t.Errorf("%q: footer %q at %v", name, text, level)
		}
		if f.started() || len(f.g.reg.Snapshot()) != 0 {
			t.Errorf("%q: a write was started", name)
		}
	}
	if after := snapshot(t, r); after != before || namedBranches(r) != "main" {
		t.Errorf("something changed: branches %q", namedBranches(r))
	}
}

// A name a branch already has, or that git stores in the way of one, is refused with the registry's sentences,
// before any command, and nothing is moved or replaced.
func TestAnExistingNameIsRefused(t *testing.T) {
	r := twoCommits(t)
	r.Git("branch", "spare", "HEAD~1")
	r.Git("branch", "lib/deep/er", "HEAD~2")
	for name, want := range map[string]string{
		"main":         gitgraph.BranchExists("main").Text,
		"spare":        gitgraph.BranchExists("spare").Text,
		"spare/child":  gitgraph.BranchNameConflict("spare/child", "spare").Text, // a branch is a file: `spare` is not a folder
		"lib/deep":     gitgraph.BranchNameConflict("lib/deep", "lib/deep/er").Text,
		"MAIN":         gitgraph.BranchNameConflict("MAIN", "main").Text, // two names that differ by case alone
		"main/another": gitgraph.BranchNameConflict("main/another", "main").Text,
	} {
		t.Run(name, func(t *testing.T) {
			before := namedBranches(r)
			tips := r.Git("for-each-ref", "refs/heads")
			f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
			f.typ(name)
			f.key("down", "enter")
			text, _ := f.said()
			if text != want {
				t.Errorf("footer %q, want %q", text, want)
			}
			if f.started() || len(f.g.reg.Snapshot()) != 0 {
				t.Error("a write was started for a name that is taken")
			}
			if namedBranches(r) != before || r.Git("for-each-ref", "refs/heads") != tips {
				t.Error("a reference moved")
			}
		})
	}
	if want := "Branch main already exists"; gitgraph.BranchExists("main").Text != want {
		t.Errorf("the sentence of an existing branch is %q, want %q", gitgraph.BranchExists("main").Text, want)
	}
}

// A branch made after the form read the list is refused at the moment of the creation, from a fresh read, and the
// branch that appeared is not moved; the text the user typed comes back the next time N is pressed.
func TestABranchCreatedMeanwhileIsRefusedFresh(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	f := opensTheForm(t, m)
	f.typ("late")
	r.Git("branch", "late", "HEAD~2") // another terminal, after the view listed the branches
	tip := branchOf(r, "late")
	f.pickCreate()
	res := f.result()

	want := gitgraph.BranchExists("late")
	if res.Outcome != OutcomeRefused || f.g.footer != want.Text {
		t.Fatalf("outcome %v, footer %q, want a refusal saying %q (%s)", res.Outcome, f.g.footer, want.Text, res.LogText())
	}
	if branchOf(r, "late") != tip {
		t.Error("the branch that appeared was moved")
	}
	// the draft: the next N opens with the name that was typed, until a creation succeeds
	f.key("N")
	if f.m.branchForm == nil || !strings.Contains(f.screen(), "late") {
		t.Fatalf("the next N did not give back the text:\n%s", f.screen())
	}
}

// A draft survives a refusal and is dropped by a success.
func TestADraftSurvivesARefusalAndEndsWithASuccess(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	f := opensTheForm(t, m)
	f.typ("draft-name")
	r.Git("branch", "draft-name") // makes the creation refuse
	f.pickCreate()
	if res := f.result(); res.Outcome != OutcomeRefused {
		t.Fatalf("outcome %v", res.Outcome)
	}
	r.Git("branch", "-D", "draft-name")
	f.key("ctrl+r") // read everything again, as a user would
	f.key("N")
	if f.m.branchForm == nil || !strings.Contains(f.screen(), "draft-name") {
		t.Fatalf("the draft did not come back:\n%s", f.screen())
	}
	f.pickCreate()
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	f.key("N")
	if f.m.branchForm == nil {
		t.Fatal("N did not open the form")
	}
	if strings.Contains(f.screen(), "draft-name") {
		t.Errorf("a draft outlived the success that used it:\n%s", f.screen())
	}
}

// The commit the form froze must still be one the repository has when the branch is made.
func TestAStartThatNoLongerExistsIsRefused(t *testing.T) {
	r := twoCommits(t)
	m := graphRow(t, openedWritable(t, r.Root), "add alpha")
	asked := ""
	m.reads.commitExists = func(_ context.Context, _, hash string) (bool, error) { asked = hash; return false, nil }
	f := opensTheForm(t, m)
	start := f.m.branchForm.startRef
	f.typ("feat")
	f.pickCreate()
	res := f.result()
	if res.Outcome != OutcomeRefused || f.g.footer != gitgraph.ReasonRepositoryChanged.Text || f.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, f.g.footer, f.g.level)
	}
	if asked != start {
		t.Errorf("the commit asked about is %q, want the frozen %q", asked, start)
	}
	if branchExists(r, "feat") {
		t.Error("a branch was made on a commit that was gone")
	}
	// the view read everything again: "refreshed, try again"
	if f.m.reading() {
		t.Error("the reads were not driven to their end")
	}
}

// A check of the commit that cannot be made refuses: never a creation on a guess.
func TestAStartThatCannotBeCheckedIsRefused(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	m.reads.commitExists = func(context.Context, string, string) (bool, error) { return false, errors.New("boom") }
	f := opensTheForm(t, m)
	f.typ("feat")
	f.pickCreate()
	res := f.result()
	if res.Outcome != OutcomeRefused || f.g.footer != gitgraph.ReasonCheckFailed.Text || branchExists(r, "feat") {
		t.Errorf("outcome %v, footer %q, branch %v", res.Outcome, f.g.footer, branchExists(r, "feat"))
	}
}

// The name is judged by git again in the Cmd, right before the command: a verdict of no then (a git that changed its
// mind, a name the view let through) refuses with the registry's sentence and starts nothing.
func TestTheNameIsCheckedByGitAgainRightBeforeTheCommand(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	f := opensTheForm(t, m)
	f.typ("feat")
	calls := 0
	f.m.reads.branchName = func(context.Context, string, string) (bool, error) { calls++; return false, nil }
	f.pickCreate()
	res := f.result()
	if calls != 1 || res.Outcome != OutcomeRefused || f.g.footer != gitgraph.GitRefusesThisName || branchExists(r, "feat") {
		t.Errorf("calls %d, outcome %v, footer %q, branch %v", calls, res.Outcome, f.g.footer, branchExists(r, "feat"))
	}
}

// A lock on the reference about to be made is found by the check before the command and said as the machinery
// says it: nothing is created through it.
func TestALockOnTheNewReferenceRefusesTheCreation(t *testing.T) {
	r := twoCommits(t)
	m := branchesAt(t, openedWritable(t, r.Root))
	f := opensTheForm(t, m)
	f.typ("feat")
	lockAt(t, r, "refs/heads/feat.lock")
	f.pickCreate()
	res := f.result()
	if res.Outcome != OutcomeRefused || !strings.HasPrefix(f.g.footer, "Another git process is running in this repository") || f.g.level != components.LevelError {
		t.Errorf("outcome %v, footer %q at %v", res.Outcome, f.g.footer, f.g.level)
	}
	if branchExists(r, "feat") {
		t.Error("a branch was made through a lock")
	}
}

// ── No upstream, whatever the configuration says ────────────────────────────────────────────────────────────

func TestNoUpstreamIsSetWhateverTheConfigurationSays(t *testing.T) {
	upstream := newRepo(t)
	upstream.CommitFile("two.txt", "two\n", "add two")
	work := upstream.Clone("working")
	// the control: git itself, given a name that follows a remote branch, would write an upstream
	work.SetConfig("branch.autoSetupMerge", "always")
	work.SetConfig("branch.autoSetupRebase", "always")
	control := work.Try("branch", "control", "origin/main")
	if control.Err != nil || work.Config("branch.control.remote") != "origin" {
		t.Fatalf("the control does not set an upstream, so the test proves nothing: %v %q", control.Err, work.Config("branch.control.remote"))
	}
	m := openedWritable(t, work.Root)
	// the user's own configuration says the same (written after the view isolated HOME)
	userFile(t, "[branch]\n\tautoSetupMerge = always\n\tautoSetupRebase = always\n")
	m = graphRow(t, m, "add two")
	if row, _ := m.graph.Selected(); !strings.Contains(row.refNames, "origin/main") {
		t.Fatalf("the commit is not the one origin/main is on: %q", row.refNames)
	}
	f, res := created(t, m, "feat")
	if res.Outcome != OutcomeDone {
		text, _ := f.said()
		t.Fatalf("outcome %v (%q): %s", res.Outcome, text, res.LogText())
	}
	for _, key := range []string{"branch.feat.remote", "branch.feat.merge", "branch.feat.rebase"} {
		if got := work.Config(key); got != "" {
			t.Errorf("%s = %q: an upstream was set", key, got)
		}
	}
	if branchOf(work, "feat") != fullHash(work, "origin/main") {
		t.Error("the branch is not on the commit of origin/main")
	}
}

// ── No program of the repository runs ───────────────────────────────────────────────────────────────────────

// A creation runs no program the repository names: for each hook a reference update meets, two identical
// repositories are armed, the raw command starts the sentinel on the first (the control) and the creation of
// the view leaves the second silent.
func TestCreateRunsNoHookOfTheRepository(t *testing.T) {
	for _, hook := range []string{"reference-transaction", "post-index-change", "post-checkout"} {
		t.Run(hook, func(t *testing.T) {
			build := func() *gitrepo.Repo { return twoCommits(t) }
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw := build()
			raw.WriteHook(hook, control.ScriptText())
			if out := raw.Try("branch", "ctl", "HEAD~1"); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			if hook == "reference-transaction" {
				control.SentinelExists(t) // a plain `git branch` does start this one: the silence below means something
			}

			r := build()
			r.WriteHook(hook, prog.ScriptText())
			f, res := created(t, branchesAt(t, openedWritable(t, r.Root)), "feat")
			if res.Outcome != OutcomeDone {
				text, _ := f.said()
				t.Fatalf("outcome %v (%q)", res.Outcome, text)
			}
			prog.NoSentinel(t)
		})
	}
}

// Every vector of the harness, armed on a repository the view creates a branch in: none starts its program. A
// vector of the repository's own configuration is refused by the audit before git is asked.
func TestNoVectorRunsDuringACreation(t *testing.T) {
	skipNoSentinel(t)
	reached := map[gitrepo.Vector]bool{}
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			raw := twoCommits(t)
			control := raw.Arm(v)
			raw.Try("branch", "ctl", "HEAD~1")
			reached[v] = len(control.Calls()) > 0

			r := twoCommits(t)
			tr := r.Arm(v)
			f := opensTheForm(t, branchesAt(t, openedWritable(t, r.Root)))
			f.typ("feat")
			f.pickCreate()
			if f.started() {
				if res := f.result(); res.Outcome != OutcomeDone && res.Outcome != OutcomeRefused {
					t.Errorf("outcome %v", res.Outcome)
				}
			}
			tr.NoSentinel(t)
		})
	}
	if !reached[gitrepo.HookReferenceTransaction] {
		t.Error("the control: a plain `git branch` did not start the reference-transaction sentinel")
	}
}

// ── A creation never forces, moves, copies, tracks or switches ──────────────────────────────────────────────

// The source of the file that builds the creation holds no spelling of an option that forces, moves, copies,
// deletes or tracks, nor the subcommands that would do other work, and the `branch` subcommand is built in that
// file alone. `--no-track` is there.
func TestTheBranchCreationNeverForces(t *testing.T) {
	forbidden := []string{"-f", "--force", "-C", "-M", "-m", "-c", "--copy", "--move", "--track", "-t", "--set-upstream-to", "--create-reflog",
		"-d", "-D", "--delete", "--edit-description", "--unset-upstream", "--recurse-submodules"}
	const file = "branch_create.go"
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("the creation of a branch is built in %s: %v", file, err)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	builds, noTrack := 0, false
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				// the command is a Spec: `Sub: "branch"`
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Sub" {
					if lit, ok := kv.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, _ := strconv.Unquote(lit.Value); s == "branch" {
							builds++
							// the deletion of a branch (GG-29) and the setting of an upstream (GG-30) are the other `branch`
							// commands of the view, each in its own file
							if name != file && name != "delete_branch.go" && name != "track_branch.go" {
								t.Errorf("%s: a `branch` command is built outside %s", name, file)
							}
						}
					}
				}
				return true
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if name == file {
				if slices.Contains(forbidden, s) {
					t.Errorf("%s: the literal %q spells what a creation never does", file, s)
				}
				if s == "checkout" || s == "switch" || s == "restore" {
					t.Errorf("%s: the subcommand %q is not the creation of a branch (a switch is switch.go's)", file, s)
				}
				if s == "--no-track" {
					noTrack = true
				}
			}
			return true
		})
	}
	if builds != 3 {
		t.Errorf("%d places spell the `branch` subcommand, want the one of the creation, the one of the deletion and the one of the upstream", builds)
	}
	if !noTrack {
		t.Errorf("%s never spells --no-track: a configuration could make the branch track its start", file)
	}
}

// The key table holds what the story says: N declares branch then switch (the second only for the button that
// switches), and the action is not gated by itself: its Write is gated as a switch when it switches (Write.Gate).
func TestCreatingABranchDeclaresBranchThenSwitch(t *testing.T) {
	runs, ok := gitgraph.ActionRuns(keymap.ActCreateBranch)
	if !ok || len(runs) != 2 || runs[0].Sub != "branch" || runs[1].Sub != "switch" {
		t.Errorf("runs = %+v", runs)
	}
	if gitgraph.TouchesFiles(keymap.ActCreateBranch) {
		t.Error("creating a branch is gated by the table: a creation alone converts no file")
	}
}

// A creation alone changes no commit, no file and no HEAD: it reads the references again and nothing else. The user
// who made a branch from a commit far down a paginated history is still there afterwards, with every page loaded,
// and the name is on the row. (Create and switch moves HEAD and the files, so it reads everything.)
func TestACreationAloneReadsOnlyTheReferencesAndKeepsThePlaceInAPaginatedHistory(t *testing.T) {
	r := gitrepo.New(t)
	tree := rawGit(t, r, "write-tree")
	parent := r.Head()
	for i := range 59 {
		parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
	}
	rawGit(t, r, "update-ref", "refs/heads/main", parent)
	rawGit(t, r, "reset", "-q", "--hard", "main")

	writable(t)
	isolate(t)
	var logs, heads, statuses atomic.Int64
	m := linux(sized(New(r.Root)))
	baseLog, baseHead, baseStatus := m.reads.commits, m.reads.head, m.reads.status
	m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		logs.Add(1)
		req.PageSize = 20
		return baseLog(ctx, repo, req)
	}
	m.reads.head = func(ctx context.Context, repo string) (gitread.HeadInfo, error) {
		heads.Add(1)
		return baseHead(ctx, repo)
	}
	m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		statuses.Add(1)
		return baseStatus(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	for len(m.graph.Items()) < 60 {
		before := len(m.graph.Items())
		var cmd tea.Cmd
		m, cmd = press(t, m, "end")
		m = driveKeepingFooter(t, m, cmd)
		if len(m.graph.Items()) == before {
			t.Fatalf("the history stopped at %d rows", before)
		}
	}
	m, _ = press(t, m, "end")
	for range 7 {
		m, _ = press(t, m, "up")
	}
	kept := mustSelected(t, m).Commit.Hash
	cursor := m.graph.Cursor()
	logsBefore, headsBefore, statusesBefore := logs.Load(), heads.Load(), statuses.Load()
	if cursor < 40 {
		t.Fatalf("the cursor is on row %d: the test needs it far down", cursor)
	}

	f := opensTheForm(t, m)
	f.typ("far")
	f.pickCreate()
	res := f.result()
	if res.Outcome != OutcomeDone {
		text, _ := f.said()
		t.Fatalf("outcome %v (%q)", res.Outcome, text)
	}
	if got := branchOf(r, "far"); got != kept {
		t.Fatalf("far is on %s, want the selected commit %s", got, kept)
	}
	if res.Snapshot.Reread != RereadRefs {
		t.Errorf("the creation asks to read %b, want the references alone (%b)", res.Snapshot.Reread, RereadRefs)
	}
	if got := len(f.m.graph.Items()); got != 60 {
		t.Errorf("%d commits are left on the Graph level, want the 60 that were loaded", got)
	}
	if now := mustSelected(t, f.m); now.Commit.Hash != kept || f.m.graph.Cursor() != cursor {
		t.Errorf("the cursor is on %s at row %d, was on %s at row %d", now.Commit.Hash, f.m.graph.Cursor(), kept, cursor)
	}
	// the check made right before the command reads HEAD and the status once each (recheck.go); the view reads no log
	// again, and no second HEAD or status
	if logs.Load() != logsBefore || heads.Load()-headsBefore > 1 || statuses.Load()-statusesBefore > 1 {
		t.Errorf("the creation read again: %d log, %d HEAD, %d status (it must read the references alone)",
			logs.Load()-logsBefore, heads.Load()-headsBefore, statuses.Load()-statusesBefore)
	}
	if row := mustSelected(t, f.m); !strings.Contains(row.refNames, "far") {
		t.Errorf("the row of the commit does not show the new branch: %q", row.refNames)
	}
	if _, ok := f.m.localBranch("far"); !ok {
		t.Error("the Branches level does not list the new branch")
	}
}

// esc after the write started cannot stop it, and says what is running: a creation alone says "Creating a branch",
// not the word of a switch that is not happening; "Create and switch" keeps the sentence of the switch. Nothing is
// cancelled and the creation ends as a success.
func TestEscAfterACreationStartedSaysWhatCannotBeInterrupted(t *testing.T) {
	for name, tc := range map[string]struct {
		pick     func(*flow) *flow
		want     string
		finished string
	}{
		"Create":            {func(f *flow) *flow { return f.pickCreate() }, "Creating a branch can't be interrupted once started", "Created feat at "},
		"Create and switch": {func(f *flow) *flow { return f.pickCreateAndSwitch() }, "Switching can't be interrupted once started", "Created feat and switched to it"},
	} {
		t.Run(name, func(t *testing.T) {
			r := twoCommits(t)
			m := branchesAt(t, openedWritable(t, r.Root))
			started, release := make(chan struct{}), make(chan struct{})
			base := m.reads.commitExists
			m.reads.commitExists = func(ctx context.Context, repo, hash string) (bool, error) {
				close(started)
				<-release
				return base(ctx, repo, hash)
			}
			f := opensTheForm(t, m)
			f.typ("feat")
			tc.pick(f)
			if !f.started() {
				text, _ := f.said()
				t.Fatalf("nothing started (footer %q)", text)
			}
			out := make(chan GitOpResultMsg, 1)
			go func() { out <- f.run.work().(GitOpResultMsg) }()
			waitStarted(t, started)
			afterEsc, cmd := press(t, f.m, "esc")
			if got := afterEsc.footer.Text(); got != tc.want {
				t.Errorf("esc says %q, want %q", got, tc.want)
			}
			if afterEsc.op.stopping || !afterEsc.Uninterruptible() {
				t.Error("the operation reads stopping, or can be interrupted")
			}
			for _, msg := range msgsOf(cmd) {
				if _, ok := msg.(jobs.CancelTargetMsg); ok {
					t.Error("the registry was asked to stop the run")
				}
			}
			close(release)
			res := <-out
			f.g.settle(afterEsc, res)
			if res.Outcome != OutcomeDone || !strings.HasPrefix(f.g.footer, tc.finished) || !branchExists(r, "feat") {
				t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
			}
		})
	}
}

// The name taken between the read of the Run (branchTip) and the command: git refuses with the whole line
// `fatal: a branch named '<name>' already exists` (measured on git 2.47.3, LC_ALL=C: the executor sets it), which is
// read as the registry's sentence, not `Branch <name> was not created — check logs`. The line is recognized whole,
// anchored, and only for the name that was asked: another name, an extra word or a line of a hook is not it.
func TestABranchTakenBetweenTheCheckAndTheCommandIsSaidAsTaken(t *testing.T) {
	for _, name := range []string{"late", "é'x", "feature/x"} {
		t.Run(name, func(t *testing.T) {
			r := twoCommits(t)
			m := branchesAt(t, openedWritable(t, r.Root))
			// the Run's own read is made to miss the branch another terminal made: the window the command closes
			m.reads.branchTip = func(context.Context, string, string) (string, bool, error) { return "", false, nil }
			f := opensTheForm(t, m)
			f.typ(name)
			r.Git("branch", name, "HEAD~2")
			tip := branchOf(r, name)
			f.pickCreate()
			res := f.result()

			want := gitgraph.BranchExists(name)
			if res.Outcome != OutcomeRefused || f.g.footer != want.Text || f.g.level != components.LevelWarning {
				t.Fatalf("outcome %v, footer %q at %v, want a refusal saying %q (%s)", res.Outcome, f.g.footer, f.g.level, want.Text, res.LogText())
			}
			if branchOf(r, name) != tip {
				t.Error("the branch that appeared was moved")
			}
			if _, ok := f.m.localBranch(name); !ok {
				t.Error("the references were not read again: the branch that appeared is not listed")
			}
		})
	}
}

func TestTheLineOfABranchThatExistsIsReadWholeAndForTheNameAsked(t *testing.T) {
	const line = "fatal: a branch named 'feat' already exists"
	for name, tc := range map[string]struct {
		text, asked string
		want        bool
	}{
		"the line":                     {line, "feat", true},
		"with a trailing newline":      {line + "\n", "feat", true},
		"with a carriage return":       {line + "\r\n", "feat", true},
		"among other lines":            {"warning: x\n" + line + "\nhint: y", "feat", true},
		"another name":                 {line, "other", false},
		"a prefix of the name":         {line, "fea", false},
		"the name with a suffix":       {"fatal: a branch named 'feat' already exists, really", "feat", false},
		"not anchored at the start":    {"x " + line, "feat", false},
		"a hook's line saying it":      {"remote: " + line, "feat", false},
		"another fatal":                {"fatal: cannot lock ref 'refs/heads/feat': 'refs/heads/feat/x' exists", "feat", false},
		"an empty text":                {"", "feat", false},
		"the name with a quote in it":  {"fatal: a branch named 'a'b' already exists", "a'b", true},
		"the quote moved":              {"fatal: a branch named 'a'b' already exists", "a", false},
		"the line cut after the start": {"fatal: a branch named 'feat' already", "feat", false},
		"a name made of the line":      {"fatal: a branch named 'x' already exists' already exists", "x' already exists", true},
	} {
		if got := branchAlreadyExists(tc.text, tc.asked); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// Rule 130: what greys N and what refuses the write are ONE reading. Whatever the model is in, the key and the check
// before the write say the same sentence, or both say nothing.
func TestTheKeyAndThePrecheckOfACreationReadTheSameAvailability(t *testing.T) {
	good := twoCommits(t)
	for name, build := range map[string]func(t *testing.T) Model{
		"a repository that writes": func(t *testing.T) Model { return branchesAt(t, openedWritable(t, good.Root)) },
		"no commit yet": func(t *testing.T) Model {
			return branchesAt(t, openedWritable(t, gitrepo.Unborn(t).Root))
		},
		"a platform that does not write": func(t *testing.T) Model {
			m := branchesAt(t, openedWritable(t, newRepo(t).Root))
			m.facts.GOOS, m.facts.WSL = "darwin", wslenv.KindNone
			return m
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t)
			key := m.newBranchAvailability()
			refusal, refused := m.createWrite(switchTarget{branch: "x", tip: fullHash(good, "HEAD")}, false).Precheck(m)
			if refused == key.Enabled() {
				t.Fatalf("the key is enabled %v and the check refuses %v (%q)", key.Enabled(), refused, refusal.Text)
			}
			if refused && (refusal.Text != key.Reason || refusal.Level != components.LevelWarning) {
				t.Errorf("the key says %q, the check says %q at %v", key.Reason, refusal.Text, refusal.Level)
			}
		})
	}
}
