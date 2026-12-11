package gitview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923), criterion 5: a stage and an unstage run no program the repository names. Two identical
// repositories are armed: the raw command that does the same work starts the sentinel on the first, which is the control,
// and the stage of the view leaves the second silent. A vector the repository's own configuration holds (a filter, a hook
// path) is refused by the audit before git is asked (the outcome is then Refused), the others are switched off by the
// executor. `post-index-change` is the hook a write of the index meets: measured on `add`, `restore --staged` and
// `rm --cached` alike (docs/measurements/2026-12-11-stage-unstage.md, filters-add, filters-restore, filters-rm).

// stageKind says what a test presses space on.
type stageKind int

const (
	stageFile     stageKind = iota // `add -- new.txt`
	stageAllRow                    // the lot, after the confirmation
	unstageFile                    // `restore --staged -- staged.txt`
	unstageUnborn                  // `rm --cached -- README.md` on a branch with no commit (the form HEAD's absence forces)
)

// stageSentinelWorld is a repository with a file to stage and a file already staged.
func stageSentinelWorld(t *testing.T) *gitrepo.Repo { return worldOf(t, stageFile) }

// worldOf is the repository a kind presses space in: the one above, or a branch with no commit whose README.md is staged.
func worldOf(t *testing.T, kind stageKind) *gitrepo.Repo {
	t.Helper()
	if kind == unstageUnborn {
		return gitrepo.Unborn(t)
	}
	r := gitrepo.New(t)
	r.WriteFile("new.txt", "new\n")
	r.WriteFile("staged.txt", "staged\n")
	literalAdd(t, r, "staged.txt")
	return r
}

// stageThroughTheView presses space on the row the kind says, answers the question when there is one and runs the write,
// and returns how it ended.
func stageThroughTheView(t *testing.T, r *gitrepo.Repo, kind stageKind) (Outcome, string) {
	t.Helper()
	m := openedWritable(t, r.Root)
	switch kind {
	case stageFile:
		m = fileRowAt(t, m, areaUntracked, "new.txt")
	case unstageFile:
		m = fileRowAt(t, m, areaStaged, "staged.txt")
	case unstageUnborn:
		m = fileRowAt(t, m, areaStaged, "README.md")
	case stageAllRow:
		m = allRowAt(t, m)
	}
	f := newFlow(t, m)
	f.key(keymap.Space)
	if f.m.stageAll != nil {
		f.key("left", "enter")
	}
	if !f.started() {
		text, _ := f.said()
		return OutcomeRefused, text
	}
	res := f.result()
	return res.Outcome, f.g.footer
}

// rawStage is the command that does the same work as the key, run raw on the repository.
func rawStage(r *gitrepo.Repo, kind stageKind) gitrepo.Result {
	switch kind {
	case unstageUnborn:
		return r.TryWith(identityEnv(r), "rm", "--cached", "-q", "--", "README.md")
	case unstageFile:
		return r.TryWith(identityEnv(r), "restore", "--staged", "--", "staged.txt")
	case stageAllRow:
		return r.TryWith(identityEnv(r), "add", "--", "new.txt")
	}
	return r.TryWith(identityEnv(r), "add", "--", "new.txt")
}

func TestAStageRunsNoHookOfTheRepository(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind stageKind
	}{{"a file", stageFile}, {"all changes", stageAllRow}} {
		t.Run(tc.name, func(t *testing.T) {
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw := stageSentinelWorld(t)
			raw.WriteHook("post-index-change", control.ScriptText())
			if out := rawStage(raw, tc.kind); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			control.SentinelExists(t)

			r := stageSentinelWorld(t)
			r.WriteHook("post-index-change", prog.ScriptText())
			if outcome, footer := stageThroughTheView(t, r, tc.kind); outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			prog.NoSentinel(t)
		})
	}
}

func TestAnUnstageRunsNoHookOfTheRepository(t *testing.T) {
	// the second is the form of a branch with no commit, `rm --cached`, which starts the same hook (measured: filters-rm)
	for _, kind := range []stageKind{unstageFile, unstageUnborn} {
		t.Run(map[stageKind]string{unstageFile: "restore", unstageUnborn: "unborn"}[kind], func(t *testing.T) {
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw := worldOf(t, kind)
			raw.WriteHook("post-index-change", control.ScriptText())
			if out := rawStage(raw, kind); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			control.SentinelExists(t)

			r := worldOf(t, kind)
			r.WriteHook("post-index-change", prog.ScriptText())
			if outcome, footer := stageThroughTheView(t, r, kind); outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			prog.NoSentinel(t)
		})
	}
}

// Every vector of the harness, armed on a repository the view stages in: none starts its program. The control, the raw
// command on a second armed repository, shows which of them a staging does reach.
func testNoVectorRuns(t *testing.T, kind stageKind, mustReach ...gitrepo.Vector) {
	t.Helper()
	skipNoSentinel(t)
	reached := map[gitrepo.Vector]bool{}
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			if kind == unstageUnborn && armsWithACommit(v) {
				t.Skip("the harness arms this vector with a commit or on HEAD, which a branch with no commit cannot hold")
			}
			raw := worldOf(t, kind)
			control := raw.Arm(v)
			if kind == unstageUnborn && !stillUnborn(raw) {
				t.Skip("arming this vector commits, so the branch is no longer one with no commit")
			}
			rawStage(raw, kind)
			reached[v] = len(control.Calls()) > 0

			r := worldOf(t, kind)
			tr := r.Arm(v)
			if kind == unstageFile {
				// arming a vector commits what the index holds (the harness commits with the index it finds), which
				// takes the staged file with it: stage it again, then forget what that raw `add` started
				r.WriteFile("staged.txt", "staged again\n")
				literalAdd(t, r, "staged.txt")
				tr.Reset()
			}
			outcome, footer := stageThroughTheView(t, r, kind)
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
	// a staging reaches these on any git that has them: if the control stops seeing one, the silence above proves nothing
	for _, v := range mustReach {
		if !reached[v] {
			t.Errorf("the control: the raw command did not start the %s sentinel", v)
		}
	}
	for _, v := range gitrepo.Vectors() {
		if !reached[v] {
			t.Logf("the raw command does not reach %s", v)
		}
	}
}

func TestNoVectorRunsDuringAStage(t *testing.T) {
	testNoVectorRuns(t, stageFile, gitrepo.HookPostIndexChange, gitrepo.FSMonitor)
}

func TestNoVectorRunsDuringAnUnstage(t *testing.T) {
	t.Run("restore", func(t *testing.T) { testNoVectorRuns(t, unstageFile, gitrepo.HookPostIndexChange) })
	// `rm --cached` on a branch with no commit: the vectors whose arming commits are skipped, the others run
	t.Run("unborn", func(t *testing.T) { testNoVectorRuns(t, unstageUnborn, gitrepo.HookPostIndexChange) })
}

// armsWithACommit says the harness cannot arm the vector on a repository with no commit: it needs a signed commit or reads HEAD.
func armsWithACommit(v gitrepo.Vector) bool {
	return v == gitrepo.GPGProgram || v == gitrepo.GPGSSHProgram || v == gitrepo.HookPostMerge
}

// stillUnborn says HEAD names no commit yet.
func stillUnborn(r *gitrepo.Repo) bool {
	return r.Try("rev-parse", "--verify", "-q", "HEAD").Err != nil
}

// The static half of "a stage never forces, never widens and never reaches the work tree" (GG-31, D240). The source of the
// two files that build the commands holds no spelling of an option that forces an ignored file in, stages by a widening
// (`-A`, `-u`), records an intent, reads the paths from a file, restores the work tree or another commit, or resets; the
// only subcommands it builds are add, restore and rm. The executor's half is the closed shape of each form (internal/gitexec,
// stage_test.go).
func TestTheStageNeverForces(t *testing.T) {
	forbidden := []string{"-f", "--force", "-A", "--all", "-u", "--update", "-N", "--intent-to-add", "--pathspec-from-file",
		"--pathspec-file-nul", "--worktree", "-W", "--source", "-s", "-r", "--ignore-unmatch", "--renormalize", "--chmod",
		"--ignore-errors", "--sparse", "--no-recurse-submodules", "--recurse-submodules", "-n", "--dry-run", "-p", "--patch",
		"-i", "--interactive", "-e", "--edit"}
	forbiddenSubs := []string{"reset", "checkout", "switch", "stash", "commit", "update-index", "apply", "mv"}
	seen := map[string]bool{}
	files := 0
	for _, file := range []string{"stage.go", "stage_all.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			if file == "stage.go" {
				t.Fatalf("the stage and the unstage are built in %s: %v", file, err)
			}
			continue // the confirmation may live in stage.go too
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Sub" {
					if lit, ok := kv.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						seen[s] = true
						if !slices.Contains([]string{"add", "restore", "rm"}, s) {
							t.Errorf("%s builds the subcommand %q: only add, restore and rm are built here", file, s)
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
			if slices.Contains(forbidden, s) {
				t.Errorf("%s: the literal %q spells what a stage never does", file, s)
			}
			if slices.Contains(forbiddenSubs, s) {
				t.Errorf("%s: the subcommand %q is not what a stage builds", file, s)
			}
			return true
		})
	}
	if files == 0 {
		t.Fatal("no file of the stage was read")
	}
	for _, sub := range []string{"add", "restore", "rm"} {
		if !seen[sub] {
			t.Errorf("the guard saw no `Sub: %q`: it went blind, or the form is built elsewhere", sub)
		}
	}
}
