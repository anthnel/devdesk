package gitview

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-26c (DEVDESK-928): a switch git began and did not finish. Two of the three measured cases exit 0 with an
// `error:` line and HEAD moved (docs/measurements/2026-12-08-switch-cut-short.md), so the exit code alone says
// "success" for a checkout that left files of the other branch behind. These tests hold what the view does about
// it, on the texts that were measured on Linux; nothing here asserts a text git prints on Windows (none was
// measured), and "in use by another process" is a sentence only a proof can earn (a later step).

func x300() string { return strings.Repeat("x", 300) }

// measuredStderr is the standard error of a measured case with the 300-byte name written out.
func measuredStderr(id string) string {
	for _, m := range measuredSwitch {
		if m.ID == id {
			return strings.ReplaceAll(m.Stderr, "<x300>", x300())
		}
	}
	panic("no measured case " + id)
}

// ---- failedPaths ----

func TestFailedPathsReadsTheMeasuredTexts(t *testing.T) {
	want := map[string]failedPath{
		"read-only-directory":     {path: "d/f", class: failureGeneric},
		"top-level-name-too-long": {path: x300(), class: failureTooLong},
		"nested-name-too-long":    {path: "d/" + x300(), class: failureTooLong, wantsPresent: true}, // `unable to create file`
	}
	for _, m := range measuredSwitch {
		if m.Platform != "linux" {
			continue // the Windows rows are read in switch_cut_short_windows_forms_test.go, each with the set its own path needs
		}
		w, ok := want[m.ID]
		if !ok {
			t.Fatalf("no expectation for the measured case %s", m.ID)
		}
		t.Run(m.ID, func(t *testing.T) {
			set := gitread.ChangedSet{Paths: []string{"other", w.path}}
			got := failedPaths(measuredStderr(m.ID), set)
			if len(got) != 1 || got[0] != w {
				t.Errorf("failedPaths = %v, want [%v]", got, w)
			}
		})
	}
}

// What git names is confirmed against the files the switch asked for, whole and exactly: a path git names that is
// not one of them is never returned (so never shown or counted), and neither is a line of another shape.
func TestFailedPathsConfirmsEveryValueItReads(t *testing.T) {
	set := gitread.ChangedSet{Paths: []string{"d/f", "a': b", "x\nerror: unable to create file y", "with space.txt"}}
	for name, text := range map[string]string{
		"another path":               "error: unable to unlink old 'd/g': Permission denied\n",
		"a prefix of a path":         "error: unable to unlink old 'd/': Permission denied\n",
		"a path that extends one":    "error: unable to unlink old 'd/f.bak': Permission denied\n",
		"a parent of a path":         "error: unable to create file d: Permission denied\n",
		"another case":               "error: unable to unlink old 'D/F': Permission denied\n",
		"a dot segment":              "error: unable to unlink old './d/f': Permission denied\n",
		"a trailing space":           "error: unable to unlink old 'd/f ': Permission denied\n",
		"an absolute path":           "error: unable to unlink old '/d/f': Permission denied\n",
		"indented":                   "  error: unable to unlink old 'd/f': Permission denied\n",
		"after another word":         "hint: error: unable to unlink old 'd/f': Permission denied\n",
		"a warning, not an error":    "warning: unable to unlink old 'd/f': Permission denied\n",
		"a fatal line":               "fatal: unable to unlink old 'd/f': Permission denied\n",
		"no reason":                  "error: unable to unlink old 'd/f'\n",
		"a quote that is not closed": "error: unable to unlink old 'd/f: Permission denied\n",
		"a name with the separator":  "error: unable to unlink old 'a': b': Permission denied\n",
		"a name with a new line":     "error: unable to create file x\nerror: unable to create file y: File name too long\n",
		"nothing":                    "",
		"the success line":           "Switched to branch 'feat'\n",
	} {
		if got := failedPaths(text, set); len(got) != 0 {
			t.Errorf("%s: %q gave %v", name, text, got)
		}
	}
	// a name with spaces is still one name, and the reason picks the class from a closed table
	got := failedPaths("error: unable to create file with space.txt: File name too long\n", set)
	if len(got) != 1 || got[0] != (failedPath{path: "with space.txt", class: failureTooLong, wantsPresent: true}) {
		t.Errorf("a name with a space: %v", got)
	}
	// an unmeasured reason on a measured shape is the generic class: the file is confirmed, nothing is claimed about why
	got = failedPaths("error: unable to unlink old 'd/f': Something nobody measured\n", set)
	if len(got) != 1 || got[0] != (failedPath{path: "d/f", class: failureGeneric}) {
		t.Errorf("an unmeasured reason: %v", got)
	}
}

// Several lines name several files: each once, in the order git said them.
func TestFailedPathsKeepsTheOrderOfGitAndNamesAFileOnce(t *testing.T) {
	set := gitread.ChangedSet{Paths: []string{"a", "b/c", "z"}}
	text := "error: unable to unlink old 'b/c': Permission denied\n" +
		"error: unable to create file a: File name too long\n" +
		"error: unable to unlink old 'b/c': Permission denied\n" +
		"error: unable to unlink old 'nobody': Permission denied\n" +
		"Switched to branch 'feat'\n"
	got := failedPaths(text, set)
	want := []failedPath{{path: "b/c", class: failureGeneric}, {path: "a", class: failureTooLong, wantsPresent: true}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("failedPaths = %v, want %v", got, want)
	}
}

// ---- classifySwitch, with the files the switch writes ----

// classified runs classifySwitch on a repository of the harness whose HEAD is main.
func classified(t *testing.T, r *gitrepo.Repo, reads reader, set gitread.ChangedSet, res gitexec.Result, err error) error {
	t.Helper()
	isolate(t)
	return classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, res, err)
}

func asRefusal(t *testing.T, err error) *refusalError {
	t.Helper()
	var refusal *refusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("the classification is %v, want a refusalError", err)
	}
	return refusal
}

// A failed switch names the file git said it could not write, when it is one the switch writes, and reads the
// repository again whatever it says: the cause is the whole message, the state is another line.
func TestAFailedSwitchNamesTheFileGitCouldNotWrite(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	failed := &gitexec.ExitError{Sub: "switch", Code: 1}
	t.Run("a file that could not be removed", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{"d/f"}}
		got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: "error: unable to unlink old 'd/f': Permission denied\n"}, failed))
		if got.refusal.Code != gitgraph.CodeSwitchFileFailed || got.refusal.Text != "Cannot update d/f" || !got.failed || got.reread != RereadEverything {
			t.Errorf("%+v", got)
		}
		if got.refusal.Level != components.LevelError {
			t.Errorf("level %v", got.refusal.Level)
		}
	})
	t.Run("a name that is too long", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{x300()}}
		got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: measuredStderr("top-level-name-too-long")}, failed))
		text := got.refusal.Text
		if got.refusal.Code != gitgraph.CodeSwitchPathTooLong || !got.failed || got.reread != RereadEverything ||
			!strings.HasPrefix(text, "Cannot update ") || !strings.HasSuffix(text, ": its path is too long for this system") || ansi.StringWidth(text) > 80 {
			t.Errorf("%q %+v", text, got)
		}
		if strings.Contains(text, "File name too long") {
			t.Errorf("git's words reached the sentence: %q", text)
		}
	})
	t.Run("a path git names that the switch does not write", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{"d/f"}}
		got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: "error: unable to unlink old 'secret/other': Permission denied\n"}, failed))
		if got.refusal.Code != gitgraph.CodeSwitchIncomplete || got.refusal.Text != "Switch did not complete: HEAD is on main — check logs" || !got.failed {
			t.Errorf("%+v", got)
		}
		if strings.Contains(got.refusal.Text, "secret") {
			t.Errorf("a path of git's text was shown: %q", got.refusal.Text)
		}
	})
}

// With the exit code 0 the classification still happens: the switch is a success only when git said nothing it
// could not do. A line of git that names nothing of the switch, and a status that shows nothing left behind, is one.
func TestAnExitZeroIsASuccessOnlyWhenNothingWasLeftBehind(t *testing.T) {
	writable(t)
	isolate(t)
	r := gitrepo.New(t)
	r.CommitFile("d/f", "main\n", "a file")
	var statusReads, unreadable atomic.Int32
	var lastReq atomic.Value
	reads := gitReads
	reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		statusReads.Add(1)
		lastReq.Store(req)
		if unreadable.Load() == 1 {
			return gitread.Status{}, errors.New("the status cannot be read")
		}
		return gitReads.status(ctx, repo, req)
	}
	set := gitread.ChangedSet{Paths: []string{"d/f"}}
	switched := gitexec.Result{Stderr: "Switched to branch 'feat'\n"}

	t.Run("nothing to say reads nothing more", func(t *testing.T) {
		statusReads.Store(0)
		if err := classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, switched, nil); err != nil {
			t.Fatalf("a switch that said nothing wrong is %v", err)
		}
		if statusReads.Load() != 0 {
			t.Errorf("a healthy switch read the status %d times", statusReads.Load())
		}
	})
	t.Run("an error line that names a file the switch writes", func(t *testing.T) {
		statusReads.Store(0)
		res := gitexec.Result{Stderr: "error: unable to unlink old 'd/f': Permission denied\nSwitched to branch 'feat'\n"}
		got := asRefusal(t, classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, res, nil))
		if got.refusal.Code != gitgraph.CodeSwitchFileFailed || got.refusal.Text != "Cannot update d/f" || !got.failed || got.reread != RereadEverything {
			t.Errorf("%+v", got)
		}
	})
	t.Run("an error line git worded in a way nobody measured, a file not updated", func(t *testing.T) {
		statusReads.Store(0)
		unreadable.Store(0)
		r.WriteFile("d/f", "left behind\n") // modified against HEAD: what a switch leaves when it could not write it
		t.Cleanup(func() { r.WriteFile("d/f", "main\n") })
		res := gitexec.Result{Stderr: "error: something nobody measured\nSwitched to branch 'feat'\n"}
		got := asRefusal(t, classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, res, nil))
		if !got.failed || got.reread != RereadEverything || strings.HasPrefix(got.refusal.Text, "Switched") {
			t.Errorf("a partial checkout was taken for a success: %+v", got)
		}
		if statusReads.Load() != 1 {
			t.Errorf("the status was read %d times, want once", statusReads.Load())
		}
		if req, _ := lastReq.Load().(gitread.StatusRequest); req.Untracked != gitread.UntrackedAll {
			t.Errorf("the status was read with %v: a file under an untracked folder would be one entry", req.Untracked)
		}
	})
	t.Run("an error line and a status nobody can read", func(t *testing.T) {
		statusReads.Store(0)
		unreadable.Store(1)
		t.Cleanup(func() { unreadable.Store(0) })
		res := gitexec.Result{Stderr: "error: something nobody measured\nSwitched to branch 'feat'\n"}
		got := asRefusal(t, classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, res, nil))
		if got.refusal.Code != gitgraph.CodeSwitchIncomplete || !got.failed || got.reread != RereadEverything {
			t.Errorf("an unknown count is not a count: %+v", got)
		}
		if strings.Contains(got.refusal.Text, "not updated") {
			t.Errorf("a count was guessed: %q", got.refusal.Text)
		}
	})
	t.Run("an error line and a status cut at its cap", func(t *testing.T) {
		truncating := reads
		truncating.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
			st, err := gitReads.status(ctx, repo, req)
			st.Truncated = true
			return st, err
		}
		res := gitexec.Result{Stderr: "error: something nobody measured\nSwitched to branch 'feat'\n"}
		got := asRefusal(t, classifySwitch(t.Context(), r.Root, truncating, switchTarget{branch: "feat"}, set, res, nil))
		if got.refusal.Code != gitgraph.CodeSwitchIncomplete || !got.failed || strings.Contains(got.refusal.Text, "not updated") {
			t.Errorf("%+v", got)
		}
	})
	// DECISION (GG-26c review, point 1): this subtest used to say that an `error:` line that names nothing of the
	// switch, with a clean status, is the success git said it was. The status cannot see a file that was never
	// created (measurement 3 of docs/measurements/2026-12-08-switch-cut-short.md), so the rule is gone: an `error:`
	// line on a switch that exits 0 is a failure, whatever the status says. See the next test.
	t.Run("an error line that names a path outside the switch, and a clean status, is still a failure", func(t *testing.T) {
		unreadable.Store(0)
		res := gitexec.Result{Stderr: "error: unable to unlink old 'secret/other': Permission denied\nSwitched to branch 'feat'\n"}
		got := asRefusal(t, classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, res, nil))
		if got.refusal.Code != gitgraph.CodeSwitchIncomplete || !got.failed || got.reread != RereadEverything {
			t.Errorf("an error line was taken for a success: %+v", got)
		}
		if strings.Contains(got.refusal.Text, "secret") {
			t.Errorf("a path outside the switch was shown: %q", got.refusal.Text)
		}
	})
}

// An `error:` line on the standard error of a switch that exited 0 is a failure, whatever the status says: the
// status is blind to a file that was never created, and a line git printed whole but the view could not read (cut
// at the bound, a form nobody measured) names nothing. The failure carries no count when nothing is named, reads
// everything again and leaves the lines in the log (the cause), never a silent success.
func TestAnErrorLineOnAnExitZeroIsAlwaysAFailureWhateverTheStatusSays(t *testing.T) {
	writable(t)
	isolate(t)
	r := gitrepo.New(t)
	r.CommitFile("d/f", "main\n", "a file")
	set := gitread.ChangedSet{Paths: []string{"d/f", "x/new"}}
	long := "error: unable to create file " + strings.Repeat("deep/", 1000) + "x: Permission denied\n"
	if len(long) <= maxSwitchText {
		t.Fatalf("the line is %d bytes: the case is not the one above the bound", len(long))
	}
	for name, stderr := range map[string]string{
		"a line longer than the bound that names nothing": long + "Switched to branch 'feat'\n",
		"a symlink that could not be created":             "error: unable to create symlink x/new: File exists\nSwitched to branch 'feat'\n",
		"a file that could not be written":                "error: unable to write file x/new mode 100644\nSwitched to branch 'feat'\n",
		"a file that could not be created, named":         "error: unable to create file x/new: Permission denied\nSwitched to branch 'feat'\n",
		"a line nobody measured":                          unmeasuredError,
		"an error line after the bound":                   strings.Repeat("hint: x\n", 700) + "error: unable to write file x/new mode 100644\n",
	} {
		t.Run(name, func(t *testing.T) {
			var statusReads atomic.Int32
			reads := gitReads
			reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
				statusReads.Add(1)
				return gitReads.status(ctx, repo, req) // the work tree is clean: nothing the status can see
			}
			err := classifySwitch(t.Context(), r.Root, reads, switchTarget{branch: "feat"}, set, gitexec.Result{Stderr: stderr}, nil)
			if err == nil {
				t.Fatal("an error line on a switch that exited 0 was taken for a success")
			}
			got := asRefusal(t, err)
			if !got.failed || got.reread != RereadEverything || strings.HasPrefix(got.refusal.Text, "Switched") {
				t.Errorf("%+v", got)
			}
			if strings.Contains(got.refusal.Text, "not updated") {
				t.Errorf("a count was guessed: %q", got.refusal.Text)
			}
			if statusReads.Load() != 1 {
				t.Errorf("the status was read %d times, want once", statusReads.Load())
			}
			if got.cause == nil || !strings.Contains(got.LogText(), "error:") {
				t.Errorf("the lines git said are not in the log: %q", got.LogText())
			}
		})
	}
}

// ---- the real switch ----

// readOnlyDirectory is the stand-in of a locked file the measurement used: the branch changes d/f, and d is a
// directory the user cannot write in, so git cannot remove the old file and goes on.
func readOnlyDirectory(t *testing.T) *gitrepo.Repo {
	t.Helper()
	writable(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
	}
	r := gitrepo.New(t)
	r.CommitFile("d/f", "main\n", "a file in a directory")
	r.Git("switch", "-q", "-c", "feat")
	r.CommitFile("d/f", "feat\n", "the branch changes it")
	r.Git("switch", "-q", "main")
	if err := os.Chmod(r.Path("d"), 0o555); err != nil {
		t.Fatalf("the directory cannot be made read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) }) // the temporary directory must be removable
	return r
}

// The vacuous success: git exits 0, moves HEAD and leaves a file of the other branch. The view must not say
// `Switched to feat`; it names the file, says it as a failure and reads the repository again. The twin repository
// is the control: the raw command exits 0 with the error line, so the scenario is the one it claims to be.
func TestAPartialCheckoutIsNotSaidAsASuccess(t *testing.T) {
	control := readOnlyDirectory(t)
	raw := control.Try("switch", "--no-guess", "--no-overwrite-ignore", "feat")
	if raw.ExitCode != 0 || !strings.Contains(raw.Stderr, "error: unable to unlink old 'd/f': Permission denied") || head(control) != "refs/heads/feat" {
		t.Fatalf("the control is not the measured case: exit %d, stderr %q, HEAD %s", raw.ExitCode, raw.Stderr, head(control))
	}

	r := readOnlyDirectory(t)
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	after, res := s.finish(t)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v (footer %q): a checkout that left a file behind is a failure", res.Outcome, s.g.footer)
	}
	if s.g.footer != "Cannot update d/f" || s.g.level != components.LevelError {
		t.Errorf("footer %q at %v", s.g.footer, s.g.level)
	}
	if strings.HasPrefix(s.g.footer, "Switched to") || strings.Contains(s.g.footer, "Permission denied") {
		t.Errorf("footer %q", s.g.footer)
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
	if !strings.Contains(res.LogText(), "Permission denied") {
		t.Errorf("git's words are not in the log: %q", res.LogText())
	}
	if got := head(r); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q (git moved it, as the control shows)", got)
	}
	if got := read(t, r, "d/f"); got != "main\n" {
		t.Errorf("the file left behind is %q", got)
	}
	if after.facts.Head.Branch != "feat" {
		t.Errorf("the view shows %q as the branch: HEAD was not read again", after.facts.Head.Branch)
	}
}

// A name no file system can hold: the top-level case stops before git changes anything (exit 1, HEAD stays),
// and is named with a readable cause.
func TestAFileNameTooLongIsNamedAndNothingChanged(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r)
	branchAddingPath(t, r, "feat", "README.md", x300())
	m := openedWritable(t, r.Root)
	before := snapshot(t, r)
	runs := countSwitches(t)

	s := pressEnterOn(t, m, "feat")
	_, res := s.finish(t)
	text := s.g.footer
	if res.Outcome != OutcomeFailed || s.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, text, s.g.level)
	}
	if !strings.HasPrefix(text, "Cannot update ") || !strings.HasSuffix(text, ": its path is too long for this system") || !strings.Contains(text, "xxxx") {
		t.Errorf("footer %q", text)
	}
	if w := ansi.StringWidth(text); w > 80 {
		t.Errorf("the sentence is %d cells wide", w)
	}
	if strings.Contains(text, "File name too long") || strings.Contains(text, "error:") {
		t.Errorf("git's words reached the footer: %q", text)
	}
	if runs.Load() != 1 {
		t.Errorf("git was started %d times", runs.Load())
	}
	if got := head(r); got != "refs/heads/main" {
		t.Errorf("HEAD = %q", got)
	}
	if after := snapshot(t, r); after != before {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
}

// The nested case exits 0 and `status` prints nothing on its standard output for the missing file (the control
// below), so a count read from the status alone would be 0 and the partial checkout would be said as a success.
func TestANestedFileNameTooLongIsAFailureEvenThoughGitExitsZero(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r)
	branchAddingPath(t, r, "feat", "README.md", "d/"+x300())
	m := openedWritable(t, r.Root)

	s := pressEnterOn(t, m, "feat")
	_, res := s.finish(t)
	text := s.g.footer
	if res.Outcome != OutcomeFailed || s.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v: git exited 0 and the view called it a success", res.Outcome, text, s.g.level)
	}
	if !strings.HasPrefix(text, "Cannot update ") || !strings.HasSuffix(text, ": its path is too long for this system") || strings.HasPrefix(text, "Switched") {
		t.Errorf("footer %q", text)
	}
	if got := head(r); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q: git moved it", got)
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
	if raw := r.Try("status", "--porcelain"); raw.Stdout != "" {
		t.Errorf("the control: the porcelain status says %q, the case is not the measured one", raw.Stdout)
	}
}

// afterGit rewrites what the real switch printed and flags when git has run, so that a test can make the status
// unreadable for the reads that follow it only (the opening and the checks before a write read it too).
func afterGit(t *testing.T, stderr string) *atomic.Bool {
	t.Helper()
	var ran atomic.Bool
	old := switchRun
	switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		ran.Store(true)
		if stderr != "" {
			res.Stderr = stderr
		}
		return res, err
	}
	t.Cleanup(func() { switchRun = old })
	return &ran
}

const unmeasuredError = "error: something nobody measured\nSwitched to branch 'feat'\n"

// A partial state whose files cannot be counted says no count: an unreadable status or one cut at its cap is
// unknown, and an unknown is not a number. The checkout is a failure all the same, and the repository is read again.
func TestAPartialStateWithAnUnreadableStatusSaysNoCount(t *testing.T) {
	for name, tc := range map[string]struct {
		stderr string
		status func(ran *atomic.Bool) func(context.Context, string, gitread.StatusRequest) (gitread.Status, error)
		want   string
	}{
		"git's line is not understood, the status cannot be read": {unmeasuredError, func(ran *atomic.Bool) func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			return func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
				if ran.Load() {
					return gitread.Status{}, errors.New("unreadable")
				}
				return gitReads.status(ctx, repo, req)
			}
		}, "Switch did not complete: HEAD is on feat — check logs"},
		"git's line is not understood, the status is cut": {unmeasuredError, func(ran *atomic.Bool) func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			return func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
				st, err := gitReads.status(ctx, repo, req)
				st.Truncated = st.Truncated || ran.Load()
				return st, err
			}
		}, "Switch did not complete: HEAD is on feat — check logs"},
		"the file is named, the status cannot be read": {"", func(ran *atomic.Bool) func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			return func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
				if ran.Load() {
					return gitread.Status{}, errors.New("unreadable")
				}
				return gitReads.status(ctx, repo, req)
			}
		}, "Cannot update d/f"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readOnlyDirectory(t)
			m := openedWritable(t, r.Root)
			ran := afterGit(t, tc.stderr)
			m.reads.status = tc.status(ran)

			s := pressEnterOn(t, m, "feat")
			res := s.f.work().(GitOpResultMsg)
			ran.Store(false) // the reads that follow the result are the view's, not the check's
			s.g.settle(s.m, res)

			if res.Outcome != OutcomeFailed || s.g.footer != tc.want || s.g.level != components.LevelError {
				t.Fatalf("outcome %v, footer %q at %v; want a failure saying %q", res.Outcome, s.g.footer, s.g.level, tc.want)
			}
			if strings.Contains(s.g.footer, "not updated") || strings.HasPrefix(s.g.footer, "Switched") {
				t.Errorf("footer %q", s.g.footer)
			}
			if res.Snapshot.Reread != RereadEverything {
				t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
			}
		})
	}
}

// What git says in words nobody measured is not a reason to say success: the status shows the file the switch could
// not write, so the checkout is a failure that says where HEAD is, and the status was read the way the count needs
// (every untracked file, not one entry for a folder).
func TestAPartialCheckoutGitWordedInAWayNobodyMeasuredIsStillAFailure(t *testing.T) {
	r := readOnlyDirectory(t)
	m := openedWritable(t, r.Root)
	ran := afterGit(t, unmeasuredError)
	var requests []gitread.StatusRequest
	var mu sync.Mutex
	m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		if ran.Load() {
			mu.Lock()
			requests = append(requests, req)
			mu.Unlock()
		}
		return gitReads.status(ctx, repo, req)
	}
	s := pressEnterOn(t, m, "feat")
	res := s.f.work().(GitOpResultMsg)
	ran.Store(false)
	s.g.settle(s.m, res)

	if res.Outcome != OutcomeFailed || s.g.level != components.LevelError || !strings.HasPrefix(s.g.footer, "Switch did not complete: HEAD is on feat") {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, s.g.footer, s.g.level)
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
	if len(requests) == 0 {
		t.Fatal("the status was not read after git")
	}
	for _, req := range requests {
		if req.Untracked != gitread.UntrackedAll {
			t.Errorf("the status was read with %v", req.Untracked)
		}
	}
}

// What git names that the switch does not write is never shown and never counted, whatever the exit code and
// whatever the shape of the line; the same line naming a file of the switch is named, which is the control.
func TestAPathGitNamesOutsideTheSwitchIsNeverShown(t *testing.T) {
	leaks := []string{"secret", "outside", "passwd", ".bak", "f.tx:"}
	failed := &gitexec.ExitError{Sub: "switch", Code: 1}
	for name, tc := range map[string]struct {
		res  gitexec.Result
		err  error
		want string // empty: only that nothing leaked is asserted
	}{
		"a file of nobody's, removal":    {gitexec.Result{Stderr: "error: unable to unlink old 'secret/outside.txt': Permission denied\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"a file of nobody's, long":       {gitexec.Result{Stderr: "error: cannot stat 'secret/" + x300() + "': File name too long\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"a path that leaves the tree":    {gitexec.Result{Stderr: "error: unable to unlink old '../../etc/passwd': Permission denied\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"a path next to one of the set":  {gitexec.Result{Stderr: "error: unable to create file f.txt.bak: Permission denied\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"a part of one of the set":       {gitexec.Result{Stderr: "error: unable to create file f.tx: Permission denied\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"a dot segment":                  {gitexec.Result{Stderr: "error: unable to unlink old 'd/../f.txt': Permission denied\n"}, failed, "Switch did not complete: HEAD is on main — check logs"},
		"the control: a file of the set": {gitexec.Result{Stderr: "error: unable to unlink old 'f.txt': Permission denied\n"}, failed, "Cannot update f.txt"},
		"exit 0, outside the switch":     {gitexec.Result{Stderr: "error: unable to unlink old 'secret/outside.txt': Permission denied\nSwitched to branch 'feat'\n"}, nil, ""},
		"exit 0, an extension of a file": {gitexec.Result{Stderr: "error: unable to create file f.txt.bak: Permission denied\nSwitched to branch 'feat'\n"}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			branchWithFile(r, "feat", "f.txt", "x\n")
			m := openedWritable(t, r.Root)
			stubSwitch(t, tc.res, tc.err)
			s := pressEnterOn(t, m, "feat")
			_, res := s.finish(t)
			for _, leak := range leaks {
				if strings.Contains(s.g.footer, leak) {
					t.Errorf("the footer shows %q: %q", leak, s.g.footer)
				}
			}
			if strings.Contains(s.g.footer, "not updated") {
				t.Errorf("a file git named outside the switch was counted: %q", s.g.footer)
			}
			if tc.want != "" && (s.g.footer != tc.want || res.Outcome != OutcomeFailed) {
				t.Errorf("outcome %v, footer %q, want a failure saying %q", res.Outcome, s.g.footer, tc.want)
			}
		})
	}
}

// What a switch costs after git: a healthy one starts no command (the check costs a switch that went well
// nothing), and one that printed an `error:` line reads the status. The decision is the orchestrator's: only a
// switch that said something is looked at again.
func TestAHealthySwitchStartsNoCommandAfterGitAndAnErrorLineReadsTheStatus(t *testing.T) {
	var mu sync.Mutex
	var events []gitread.Event
	cut := -1
	observe := func(t *testing.T) {
		t.Helper()
		mu.Lock()
		events, cut = nil, -1
		mu.Unlock()
		stop := gitread.Observe(func(e gitread.Event) {
			mu.Lock()
			events = append(events, e)
			mu.Unlock()
		})
		t.Cleanup(stop)
		old := switchRun
		switchRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
			res, err := old(ctx, s)
			mu.Lock()
			cut = len(events)
			mu.Unlock()
			return res, err
		}
		t.Cleanup(func() { switchRun = old })
	}
	after := func() (subs []string) {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range events[cut:] {
			if e.Done {
				subs = append(subs, e.Sub)
			}
		}
		return subs
	}

	t.Run("a healthy switch", func(t *testing.T) {
		r := gitrepo.New(t)
		branchWithFile(r, "feat", "f.txt", "x\n")
		m := openedWritable(t, r.Root)
		observe(t)
		s := pressEnterOn(t, m, "feat")
		// the Cmd of the write alone: what the view reads when it settles the result is the view's, not the check's
		if res := s.f.work().(GitOpResultMsg); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v", res.Outcome)
		}
		if got := after(); len(got) != 0 {
			t.Errorf("a healthy switch started %v after git", got)
		}
	})
	t.Run("a switch that printed an error line", func(t *testing.T) {
		r := readOnlyDirectory(t)
		m := openedWritable(t, r.Root)
		observe(t)
		afterGit(t, unmeasuredError)
		s := pressEnterOn(t, m, "feat")
		res := s.f.work().(GitOpResultMsg)
		found := false
		for _, sub := range after() {
			found = found || sub == "status"
		}
		if !found {
			t.Errorf("the status was not read after an error line (read %v)", after())
		}
		if res.Outcome != OutcomeFailed {
			t.Errorf("outcome %v", res.Outcome)
		}
	})
}
