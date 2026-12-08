package gitview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26c (DEVDESK-928), the two texts git for Windows printed (git 2.56.1.windows.1, run 48018834972, the table
// measuredSwitch): a file another handle holds open says `Invalid argument` and exits 0 with HEAD moved, which is the
// Linux "Permission denied" case again, and a path over 260 characters with core.longpaths=false stops with exit 128
// on a line of ANOTHER shape, `fatal: cannot create directory at '<folder>': Filename too long`, whose path is a
// FOLDER on the way to the file the branch adds. The line is read as a folder only when it is verified to be a folder
// of a path the switch writes. These tests are pure or run on Linux: they replay the measured texts, never git for Windows.

var d40 = strings.Repeat("d", 40)

// folderGitNamed is the folder the measured Windows line names: `deep/` and four folders of 40 `d`.
func folderGitNamed() string { return "deep/" + strings.Join([]string{d40, d40, d40, d40}, "/") }

// longFile is the file the branch of that case adds: seven folders of 40 `d` below `deep/`.
func longFile() string {
	return "deep/" + strings.Join([]string{d40, d40, d40, d40, d40, d40, d40}, "/") + "/file.txt"
}

func windowsRow(id string) (stderr string) {
	for _, m := range measuredSwitch {
		if m.ID == id {
			return strings.ReplaceAll(strings.ReplaceAll(m.Stderr, "<d40>", d40), "<x300>", x300())
		}
	}
	panic("no measured case " + id)
}

func TestFailedPathsReadsTheMeasuredWindowsTexts(t *testing.T) {
	t.Run("a file another handle holds open: git's reason is not a lock", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{"a.txt", "m/locked.txt", "z.txt"}}
		got := failedPaths(windowsRow("windows-locked-file"), set)
		want := failedPath{path: "m/locked.txt", class: failureGeneric}
		if len(got) != 1 || got[0] != want {
			t.Errorf("failedPaths = %v, want [%v]: `Invalid argument` proves nothing about a lock", got, want)
		}
	})
	t.Run("a folder git could not create is the folder of a path the switch writes", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{"README.md", longFile()}}
		got := failedPaths(windowsRow("windows-path-too-long"), set)
		want := failedPath{path: folderGitNamed(), class: failureTooLong, wantsPresent: true}
		if len(got) != 1 || got[0] != want {
			t.Errorf("failedPaths = %v, want [%v]", got, want)
		}
	})
}

// The folder is shown only when it is verified, whole and exactly, to be a folder (`<d>/`) of a path of the set.
func TestAFolderGitNamesIsNeverShownUnlessItIsAFolderOfThePathsTheSwitchWrites(t *testing.T) {
	set := gitread.ChangedSet{Paths: []string{"deep/dd/f.txt", "top.txt", "a b/c.txt"}}
	line := func(dir string) string { return "fatal: cannot create directory at '" + dir + "': Filename too long\n" }
	for name, text := range map[string]string{
		"a folder of nobody's":            line("elsewhere/dd"),
		"a prefix that is not a folder":   line("deep/d"),
		"the file itself":                 line("top.txt"),
		"a file under no folder":          line("deep/dd/f.txt"),
		"a folder that goes on":           line("deep/dd/f.txt/x"),
		"another case":                    line("DEEP/dd"),
		"a dot segment":                   line("deep/../deep/dd"),
		"a leading dot":                   line("./deep/dd"),
		"an absolute path":                line("/deep/dd"),
		"a trailing slash":                line("deep/dd/"),
		"nothing":                         line(""),
		"a folder of the set, with space": line("a b ") + "",
		"the error prefix of a file line": "error: cannot create directory at 'deep/dd': Filename too long\n",
		"indented":                        "  " + line("deep/dd"),
		"a warning":                       "warning: cannot create directory at 'deep/dd': Filename too long\n",
		"no reason":                       "fatal: cannot create directory at 'deep/dd'\n",
		"a quote that is not closed":      "fatal: cannot create directory at 'deep/dd: Filename too long\n",
		"a name with the separator":       "fatal: cannot create directory at 'x': deep': Filename too long\n",
		"another fatal line":              "fatal: unable to unlink old 'deep/dd/f.txt': Filename too long\n",
	} {
		if got := failedPaths(text, set); len(got) != 0 {
			t.Errorf("%s: %q gave %v", name, text, got)
		}
	}
	// the controls: the same lines naming a folder of the set, and a folder with a space in it
	for dir, ok := range map[string]bool{"deep": true, "deep/dd": true, "a b": true} {
		got := failedPaths(line(dir), set)
		if want := []failedPath{{path: dir, class: failureTooLong, wantsPresent: true}}; ok && (len(got) != 1 || got[0] != want[0]) {
			t.Errorf("a folder of the set, %q: %v", dir, got)
		}
	}
	// a reason nobody measured is the generic class, and the folder is still confirmed
	got := failedPaths("fatal: cannot create directory at 'deep/dd': Something nobody measured\n", set)
	if len(got) != 1 || got[0] != (failedPath{path: "deep/dd", class: failureGeneric, wantsPresent: true}) {
		t.Errorf("an unmeasured reason: %v", got)
	}
	// a folder is named once, in the order of git's lines, with the files of the other shapes
	got = failedPaths("fatal: cannot create directory at 'deep': Filename too long\nerror: unable to unlink old 'top.txt': Permission denied\n"+line("deep"), set)
	if len(got) != 2 || got[0].path != "deep" || got[1].path != "top.txt" {
		t.Errorf("order and once each: %v", got)
	}
}

func rev(r *gitrepo.Repo, name string) string { return strings.TrimSpace(r.Git("rev-parse", name)) }

// stateOf runs classifySwitch on a failure of git like the Windows one (exit 128) and returns what it says.
func windowsFailure(t *testing.T, r *gitrepo.Repo, reads reader, target switchTarget, set gitread.ChangedSet) *refusalError {
	t.Helper()
	isolate(t)
	res := gitexec.Result{Stderr: windowsRow("windows-path-too-long"), ExitCode: 128}
	// the executor keeps the last line of the standard error, cut: the folder of the measured line did not all fit in it
	failed := &gitexec.ExitError{Sub: "switch", Code: 128, Detail: res.Stderr[:100]}
	return asRefusal(t, classifySwitch(t.Context(), r.Root, reads, target, set, res, failed))
}

// The folder is named with the sentence of its class, the cause is the whole message; and when HEAD stayed on the
// branch the switch started from at the same commit and no file of the set changed, nothing changed.
func TestAFolderTooLongIsNamedAndSaysNothingChanged(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	set := gitread.ChangedSet{Paths: []string{"README.md", longFile()}}
	target := switchTarget{branch: "feat", tip: "t", head: Basis{Branch: "main", Head: rev(r, "HEAD")}}

	got := windowsFailure(t, r, gitReads, target, set)
	want := gitgraph.SwitchPathTooLong(folderGitNamed())
	if got.refusal != want || !got.failed || got.reread != RereadEverything {
		t.Errorf("%+v, want %q", got, want.Text)
	}
	if !strings.HasPrefix(got.refusal.Text, "Cannot update ") || !strings.HasSuffix(got.refusal.Text, ": its path is too long for this system") ||
		strings.Contains(got.refusal.Text, "Filename too long") || got.refusal.Level != components.LevelError {
		t.Errorf("%q", got.refusal.Text)
	}
	if got.state != gitgraph.SwitchUnchanged("main") {
		t.Errorf("state %+v, want %q", got.state, gitgraph.SwitchUnchanged("main").Text)
	}
	if !strings.Contains(got.LogText(), "Filename too long") || !strings.Contains(got.LogText(), "HEAD is on main, no file was changed") {
		t.Errorf("the log: %q", got.LogText())
	}
}

// A count is a count of what the status says about the files of the set, and only when HEAD tells what it means.
func TestTheStateAFolderFailureLeavesIsNeverAGuessedCount(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	main := rev(r, "HEAD")
	set := gitread.ChangedSet{Paths: []string{"README.md", longFile()}}
	origin := switchTarget{branch: "feat", tip: "t", head: Basis{Branch: "main", Head: main}}

	t.Run("HEAD stayed, a file of the set is modified: nobody can tell who wrote it", func(t *testing.T) {
		r.WriteFile("README.md", "changed\n")
		t.Cleanup(func() { r.Git("checkout", "--", "README.md") })
		if got := windowsFailure(t, r, gitReads, origin, set).state; got != gitgraph.SwitchIncomplete("main") {
			t.Errorf("state %q", got.Text)
		}
	})
	t.Run("the status cannot be read", func(t *testing.T) {
		broken := gitReads
		broken.status = func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			return gitread.Status{}, errors.New("unreadable")
		}
		if got := windowsFailure(t, r, broken, origin, set).state; got != gitgraph.SwitchIncomplete("main") {
			t.Errorf("state %q", got.Text)
		}
	})
	t.Run("the status is cut", func(t *testing.T) {
		cut := gitReads
		cut.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
			st, err := gitReads.status(ctx, repo, req)
			st.Truncated = true
			return st, err
		}
		if got := windowsFailure(t, r, cut, origin, set).state; got != gitgraph.SwitchIncomplete("main") {
			t.Errorf("state %q", got.Text)
		}
	})
	t.Run("HEAD is not where the switch started", func(t *testing.T) {
		moved := origin
		moved.head.Head = strings.Repeat("0", 40)
		if got := windowsFailure(t, r, gitReads, moved, set).state; got != gitgraph.SwitchIncomplete("main") {
			t.Errorf("state %q", got.Text)
		}
	})
	t.Run("HEAD moved to the target, a file of the set is not updated: a count, and the folder is no file", func(t *testing.T) {
		r.Git("switch", "-q", "-c", "feat")
		r.CommitFile("README.md", "feat\n", "feat changes it")
		tip := rev(r, "feat")
		r.WriteFile("README.md", "left behind\n")
		t.Cleanup(func() { r.Git("checkout", "--", "README.md"); r.Git("switch", "-q", "main") })
		target := switchTarget{branch: "feat", tip: tip, head: Basis{Branch: "main", Head: main}}
		if got := windowsFailure(t, r, gitReads, target, set).state; got != gitgraph.SwitchPartial("feat", 1) {
			t.Errorf("state %q", got.Text)
		}
	})
}

// The log is the one place git's words are kept, and the reason git gave is the part that matters: it comes at the
// END of a line that names a path of 300 characters, so a bound that keeps the start of the text and drops its end
// loses exactly it (the first hosted Windows run: `... fatal: cannot create directory at 'deep/ddd`, no `Filename too
// long`). The result's log text is bounded in the MIDDLE and keeps the reason, with the credentials of a URL masked and
// nothing a terminal would act on, for the measured text of each platform.
func TestTheLogOfAPathTooLongKeepsGitsReasonWhateverTheLengthOfThePath(t *testing.T) {
	writable(t)
	r := gitrepo.New(t)
	t.Run("the measured Windows folder", func(t *testing.T) {
		set := gitread.ChangedSet{Paths: []string{"README.md", longFile()}}
		target := switchTarget{branch: "feat", tip: "t", head: Basis{Branch: "main", Head: rev(r, "HEAD")}}
		failure := windowsFailure(t, r, gitReads, target, set)
		assertTheLogKeepsTheReason(t, failure, "Filename too long")
	})
	t.Run("the measured Linux name of 300 bytes", func(t *testing.T) {
		isolate(t)
		res := gitexec.Result{Stderr: measuredStderr("top-level-name-too-long"), ExitCode: 1}
		// the executor keeps the last line of the standard error, cut at logredact.MaxBytes from its start
		failed := &gitexec.ExitError{Sub: "switch", Code: 1, Detail: logredact.Line(strings.TrimSpace(res.Stderr))}
		set := gitread.ChangedSet{Paths: []string{x300()}}
		failure := asRefusal(t, classifySwitch(t.Context(), r.Root, gitReads, switchTarget{branch: "feat"}, set, res, failed))
		assertTheLogKeepsTheReason(t, failure, "File name too long")
	})
}

func assertTheLogKeepsTheReason(t *testing.T, failure *refusalError, reason string) {
	t.Helper()
	msg, ok := refusedByTheWrite(1, "/repo", Write{Op: keymap.ActSwitchBranch}, gitexec.Result{}, failure)
	if !ok {
		t.Fatal("the failure is not the result of a write that ran")
	}
	text := msg.LogText()
	if !strings.Contains(text, reason) {
		t.Errorf("git's reason %q is not in the log: %q", reason, text)
	}
	if !strings.Contains(text, "Cannot update") || !strings.Contains(text, "HEAD is on main") {
		t.Errorf("the log lost the sentence or the state: %q", text)
	}
	if len(text) > 2048 {
		t.Errorf("the log is %d bytes: it is bounded, not unlimited", len(text))
	}
	for _, c := range text {
		if c < 0x20 || c == 0x7f {
			t.Errorf("control character %U in the log: %q", c, text)
		}
	}
}

// A long text is cut in the middle, never at its end, and what is left still starts and ends the way the text did;
// a credential in a URL is masked before the cut, so a cut never leaves half of a secret.
func TestTheLogOfAResultIsCutInTheMiddleAndMasksCredentials(t *testing.T) {
	long := "start-marker " + strings.Repeat("m", 3000) + " end-marker: Filename too long"
	got := logBody(long)
	if !strings.HasPrefix(got, "start-marker") || !strings.HasSuffix(got, "end-marker: Filename too long") || !strings.Contains(got, "…") {
		t.Errorf("%q", got)
	}
	if len(got) > 1200 {
		t.Errorf("%d bytes", len(got))
	}
	if short := logBody("a short text"); short != "a short text" {
		t.Errorf("%q", short)
	}
	secret := "see https://user:hunter2@example.com/x " + strings.Repeat("y", 3000) + " tail"
	if got := logBody(secret); strings.Contains(got, "hunter2") {
		t.Errorf("a credential reached the log: %q", got)
	}
	if got := logBody("a\x1b[31mb\x07c"); strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("%q", got)
	}
}
