package gitview

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// measuredDelete is what `git branch --delete` printed, as it printed it (GG-29, DEVDESK-931). The texts are the dated
// measurement docs/measurements/2026-12-08-branch-delete.md, taken with LC_ALL=C on Linux with git 2.47.3, through the
// executor (`gitexec.Run`, `WriteLocal`, `branch --delete --end-of-options <name>`) the way the view starts it, bar the
// row that cannot be spelled through it (`@{-1}`, which the executor refuses: it is run raw, as the proof of why).
// Rules, the ones of the other measured tables (measured_switch_test.go):
//
//   - a text is added to this table only after it was observed; a text the design needs and nobody measured is not in
//     it. Nothing here was measured on macOS or Windows, and none on a git other than 2.47.3;
//   - the abbreviation git prints is written `<short>`, a path of the machine `<path>` (the folder of a work tree,
//     the git directory);
//   - TestMeasuredDeleteTextsAreInTheMeasurement fails on an anchor or a text the note does not hold (it fails while the
//     note does not exist), and TestMeasuredDeleteTextsReplayOnThisGit runs the scenarios on the git of the machine and
//     fails when it words a line otherwise.
//
// Cases A, B and C of the story: A is a branch merged into HEAD but ahead of its upstream (git refuses; the view refuses
// first), B a branch merged into its upstream and not into HEAD (git DELETES it, with a warning; the view refuses first,
// since the commits are in no branch the user keeps), C a branch git refuses although the view accepted (a picture
// that was out of date): the text of C is the one of `not-fully-merged`.
var measuredDelete = []struct {
	ID       string
	Scenario string
	Exit     int
	Stdout   string
	Stderr   string
	Anchors  []string
	// Doc is the measurement note the row is anchored in; empty is deleteMeasurementFile (GG-29b added a second note).
	Doc string
}{
	{ID: "success", Scenario: "a branch that HEAD holds", Exit: 0,
		Stdout:  "Deleted branch feat (was <short>).\n",
		Anchors: []string{"Deleted branch feat (was <short>)."}},
	{ID: "not-fully-merged", Scenario: "a branch with a commit HEAD does not hold (case C when the view accepted it)", Exit: 1,
		Stderr: "error: the branch 'un' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D un'\n" +
			"hint: Disable this message with \"git config advice.forceDeleteBranch false\"\n",
		Anchors: []string{"error: the branch 'un' is not fully merged"}},
	{ID: "used-by-a-worktree", Scenario: "a branch another work tree has checked out", Exit: 1,
		Stderr:  "error: cannot delete branch 'g' used by worktree at '<path>'\n",
		Anchors: []string{"error: cannot delete branch 'g' used by worktree at '<path>'"}},
	{ID: "the-current-branch", Scenario: "the branch of the work tree the command runs in (the same sentence: it is used by a work tree)", Exit: 1,
		Stderr:  "error: cannot delete branch 'main' used by worktree at '<path>'\n",
		Anchors: []string{"error: cannot delete branch 'main' used by worktree at '<path>'"}},
	{ID: "not-found", Scenario: "a name no local branch has", Exit: 1,
		Stderr:  "error: branch 'nope' not found\n",
		Anchors: []string{"error: branch 'nope' not found"}},
	{ID: "merged-to-the-upstream-not-to-head", Scenario: "case B: the upstream holds the commits and HEAD does not: git deletes it and warns", Exit: 0,
		Stdout:  "Deleted branch b (was <short>).\n",
		Stderr:  "warning: deleting branch 'b' that has been merged to\n         'refs/remotes/origin/b', but not yet merged to HEAD\n",
		Anchors: []string{"warning: deleting branch 'b' that has been merged to"}},
	{ID: "merged-to-head-not-to-the-upstream", Scenario: "case A: HEAD holds the commits and the upstream does not: git refuses", Exit: 1,
		Stderr: "warning: not deleting branch 'a' that is not yet merged to\n         'refs/remotes/origin/a', even though it is merged to HEAD\n" +
			"error: the branch 'a' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D a'\n" +
			"hint: Disable this message with \"git config advice.forceDeleteBranch false\"\n",
		Anchors: []string{"warning: not deleting branch 'a' that is not yet merged to"}},
	{ID: "previous-branch", Scenario: "`@{-1}` given raw: git EXPANDS it into the previous branch and deletes that one (the reason the executor refuses it)", Exit: 0,
		Stdout:  "Deleted branch prev (was <short>).\n",
		Anchors: []string{"Deleted branch prev (was <short>)."}},
	{ID: "lock", Scenario: "the reference is locked by another process", Exit: 1,
		Stderr: "error: could not delete reference refs/heads/lk: cannot lock ref 'refs/heads/lk': Unable to create '<path>/refs/heads/lk.lock': File exists.\n\n" +
			"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
			"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"cannot lock ref 'refs/heads/lk': Unable to create '<path>/refs/heads/lk.lock': File exists."}},
	// GG-29b (DEVDESK-1006, docs/measurements/2026-12-09-branch-prune.md): what a batch meets. The lock of the branch's own
	// reference is the branch's; a lock on packed-refs is in the way of EVERY deletion (it is taken whether or not the
	// branch is packed, and git waits core.packedRefsTimeout, 1 s by default, before it gives up).
	{ID: "lock-own-ref", Scenario: "refs/heads/x.lock exists and x is a loose reference", Exit: 1, Doc: pruneMeasurementFile,
		Stderr: "error: could not delete reference refs/heads/x: cannot lock ref 'refs/heads/x': Unable to create '<path>/refs/heads/x.lock': File exists.\n\n" +
			"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
			"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"cannot lock ref 'refs/heads/x': Unable to create '<path>/refs/heads/x.lock': File exists."}},
	{ID: "lock-packed-refs-loose-ref", Scenario: "packed-refs.lock exists, the branch was never packed", Exit: 1, Doc: pruneMeasurementFile,
		Stderr: "error: could not delete reference refs/heads/x: Unable to create '<path>/packed-refs.lock': File exists.\n\n" +
			"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
			"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"Unable to create '<path>/packed-refs.lock': File exists."}},
	{ID: "lock-packed-refs-packed-ref", Scenario: "packed-refs.lock exists, the branch is in packed-refs (after pack-refs --all)", Exit: 1, Doc: pruneMeasurementFile,
		Stderr: "error: could not delete reference refs/heads/x: Unable to create '<path>/packed-refs.lock': File exists.\n\n" +
			"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
			"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"Unable to create '<path>/packed-refs.lock': File exists."}},
}

const (
	deleteMeasurementFile = "../../../../docs/measurements/2026-12-08-branch-delete.md"
	pruneMeasurementFile  = "../../../../docs/measurements/2026-12-09-branch-prune.md"
)

func TestMeasuredDeleteTextsAreInTheMeasurement(t *testing.T) {
	docs := map[string]string{}
	read := func(file string) string {
		if d, ok := docs[file]; ok {
			return d
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("the measurement note: %v", err)
		}
		docs[file] = string(raw)
		return docs[file]
	}
	for _, m := range measuredDelete {
		file := cmp.Or(m.Doc, deleteMeasurementFile)
		doc := read(file)
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in %s", m.ID, a, file)
			}
		}
		for _, text := range []string{m.Stdout, m.Stderr} {
			if text != "" && !strings.Contains(doc, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in the note", m.ID, strconv.Quote(text))
			}
		}
	}
	for _, file := range []string{deleteMeasurementFile, pruneMeasurementFile} {
		if !strings.Contains(read(file), "2.47.3") {
			t.Errorf("%s does not say which git the texts were measured on", file)
		}
	}
}

var (
	shortInLine = regexp.MustCompile(`\(was [0-9a-f]{7,40}\)`)
)

// normalized replaces what depends on the machine in a text git printed: the abbreviation and the folders.
func normalized(text string, folders ...string) string {
	text = shortInLine.ReplaceAllString(text, "(was <short>)")
	for _, f := range folders {
		text = strings.ReplaceAll(text, f, "<path>")
	}
	return text
}

// replayed is what a scenario answered, with the folders of the machine its text names.
type replayed struct {
	res     gitexec.Result
	err     error
	folders []string
}

// The scenarios, run on the git of the machine through the executor: the table is not a memory of what git once
// said, it is what this git says, and the test fails on a git that words a line otherwise.
func TestMeasuredDeleteTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t) // the harness's repositories only run where the executor's tests do
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the texts were measured on git 2.47.3, this git is %s", v)
	}
	del := func(t *testing.T, r *gitrepo.Repo, name string) (gitexec.Result, error) {
		t.Helper()
		return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{name}})
	}
	scenarios := map[string]func(t *testing.T) replayed{
		"success": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "branch", "feat")
			res, err := del(t, r, "feat")
			return replayed{res, err, nil}
		},
		"not-fully-merged": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			branchWithFile(r, "un", "u.txt", "u\n")
			res, err := del(t, r, "un")
			return replayed{res, err, nil}
		},
		"used-by-a-worktree": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			wt := filepath.Join(t.TempDir(), "wt")
			rawGit(t, r, "worktree", "add", "-q", wt, "-b", "g")
			res, err := del(t, r, "g")
			return replayed{res, err, []string{wt}}
		},
		"the-current-branch": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			res, err := del(t, r, "main")
			return replayed{res, err, []string{r.Root}}
		},
		"not-found": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			res, err := del(t, r, "nope")
			return replayed{res, err, nil}
		},
		"merged-to-the-upstream-not-to-head": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			branchWithFile(r, "b", "b.txt", "b\n")
			rawGit(t, r, "push", "-q", "-u", "origin", "b")
			res, err := del(t, r, "b")
			return replayed{res, err, nil}
		},
		"merged-to-head-not-to-the-upstream": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "switch", "-q", "-c", "a")
			rawGit(t, r, "push", "-q", "-u", "origin", "a")
			r.CommitFile("az.txt", "z\n", "az")
			rawGit(t, r, "switch", "-q", "main")
			rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge a", "a")
			res, err := del(t, r, "a")
			return replayed{res, err, nil}
		},
		"previous-branch": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "switch", "-q", "-c", "prev")
			rawGit(t, r, "switch", "-q", "main")
			// raw: the executor refuses `@{-1}` as a name, which is the point
			out := r.TryWith(identityEnv(r), "branch", "--delete", "--end-of-options", "@{-1}")
			return replayed{gitexec.Result{Stdout: out.Stdout + "\n", Stderr: out.Stderr}, out.Err, nil} // TryWith trims the last line feed
		},
		"lock": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "branch", "lk")
			lockAt(t, r, "refs/heads/lk.lock")
			res, err := del(t, r, "lk")
			return replayed{res, err, []string{r.GitDir}}
		},
		"lock-own-ref": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "branch", "x")
			lockAt(t, r, "refs/heads/x.lock")
			res, err := del(t, r, "x")
			return replayed{res, err, []string{r.GitDir}}
		},
		"lock-packed-refs-loose-ref": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "branch", "x")
			lockAt(t, r, "packed-refs.lock")
			res, err := del(t, r, "x")
			return replayed{res, err, []string{r.GitDir}}
		},
		"lock-packed-refs-packed-ref": func(t *testing.T) replayed {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "branch", "x")
			rawGit(t, r, "pack-refs", "--all")
			lockAt(t, r, "packed-refs.lock")
			res, err := del(t, r, "x")
			return replayed{res, err, []string{r.GitDir}}
		},
	}
	for _, m := range measuredDelete {
		t.Run(m.ID, func(t *testing.T) {
			run, ok := scenarios[m.ID]
			if !ok {
				t.Fatalf("no scenario replays %s", m.ID)
			}
			got := run(t)
			res, err, folders := got.res, got.err, got.folders
			if (err == nil) != (m.Exit == 0) {
				t.Errorf("err = %v, the measured exit code is %d", err, m.Exit)
			}
			if got := normalized(res.Stdout, folders...); got != m.Stdout {
				t.Errorf("standard output %q, measured %q", got, m.Stdout)
			}
			if got := normalized(res.Stderr, folders...); got != m.Stderr {
				t.Errorf("standard error %q, measured %q", got, m.Stderr)
			}
		})
	}
	if len(scenarios) != len(measuredDelete) {
		t.Errorf("%d scenarios for %d rows", len(scenarios), len(measuredDelete))
	}
}
