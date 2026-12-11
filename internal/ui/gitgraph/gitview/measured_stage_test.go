package gitview

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// measuredStage is what `git add`, `git restore --staged` and `git rm --cached` printed, as they printed it (GG-31,
// DEVDESK-923). The texts are the dated measurement docs/measurements/2026-12-11-stage-unstage.md, taken with LC_ALL=C on
// Linux with git 2.47.3, through the executor (`gitexec.Run`, `WriteLocal`) the way the view starts them. Rules, the ones
// of the other measured tables (measured_delete_test.go, measured_switch_test.go):
//
//   - a text is added to this table only after it was observed; a text the design needs and nobody measured is not in it
//     (the failure of a path that is too long is not: it is a Windows probe, stage_probe_windows_test.go; the standard output
//     of `rm --cached` without --quiet, which prints `rm '<path>'`, is not either: the note ran it with -q). Nothing here was
//     measured on macOS or Windows, and none on a git other than 2.47.3;
//   - the git directory of the machine is written `<git dir>`;
//   - TestMeasuredStageTextsAreInTheMeasurement fails on an anchor or a text the note does not hold,
//     TestMeasuredStageTextsLeakNothing on a path of the machine, and TestMeasuredStageTextsReplayOnThisGit runs the
//     scenarios on the git of the machine and fails when it words a line otherwise;
//   - TestTheViewReadsTheMeasuredTexts holds what the view makes of each (classifyStage).
var measuredStage = []struct {
	ID       string
	Scenario string
	Exit     int
	Stdout   string
	Stderr   string
	// FirstLine, when set, is the only part of the standard error the row holds (the 14 hints of an embedded repository
	// are not copied here).
	FirstLine string
	Anchors   []string
}{
	{ID: "add-ignored", Scenario: "`add -- ign` where ign is ignored", Exit: 1,
		Stderr: "The following paths are ignored by one of your .gitignore files:\nign\nhint: Use -f if you really want to add them.\n" +
			"hint: Disable this message with \"git config advice.addIgnoredFile false\"\n",
		Anchors: []string{"### add-ignored", "The following paths are ignored by one of your .gitignore files:"}},
	{ID: "add-missing", Scenario: "`add -- one nope` where nope does not exist: all or nothing", Exit: 128,
		Stderr:  "fatal: pathspec 'nope' did not match any files\n",
		Anchors: []string{"### add-missing", "fatal: pathspec 'nope' did not match any files"}},
	{ID: "add-lock", Scenario: "`<git dir>/index.lock` exists", Exit: 128,
		Stderr: "fatal: Unable to create '<git dir>/index.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\n" +
			"an editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\n" +
			"may have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"### add-lock", "Unable to create '<git dir>/index.lock': File exists."}},
	{ID: "add-autocrlf", Scenario: "core.autocrlf=true and a file with LF line ends", Exit: 0,
		Stderr:  "warning: in the working copy of 'f', LF will be replaced by CRLF the next time Git touches it\n",
		Anchors: []string{"### add-autocrlf", "LF will be replaced by CRLF the next time Git touches it"}},
	{ID: "add-autocrlf-input", Scenario: "core.autocrlf=input and a file with CRLF line ends", Exit: 0,
		Stderr:  "warning: in the working copy of 'g', CRLF will be replaced by LF the next time Git touches it\n",
		Anchors: []string{"### add-autocrlf-input", "CRLF will be replaced by LF the next time Git touches it"}},
	{ID: "add-safecrlf", Scenario: "core.safecrlf=true with core.autocrlf=true and a file with LF line ends", Exit: 128,
		Stderr:  "fatal: LF would be replaced by CRLF in h\n",
		Anchors: []string{"### add-safecrlf", "fatal: LF would be replaced by CRLF in h"}},
	{ID: "add-embedded", Scenario: "a folder that is a repository of its own", Exit: 0,
		FirstLine: "warning: adding embedded git repository: inner\n",
		Anchors:   []string{"### add-embedded", "warning: adding embedded git repository: inner"}},
	{ID: "restore-unborn", Scenario: "`restore --staged` on a branch with no commit", Exit: 128,
		Stderr:  "fatal: could not resolve HEAD\n",
		Anchors: []string{"### restore-unborn", "fatal: could not resolve HEAD"}},
	{ID: "restore-missing", Scenario: "`restore --staged -- one nope` where nope is known to neither the index nor HEAD: all or nothing", Exit: 1,
		Stderr:  "error: pathspec 'nope' did not match any file(s) known to git\n",
		Anchors: []string{"### restore-missing", "error: pathspec 'nope' did not match any file(s) known to git"}},
	{ID: "rm-cached-unborn-AM", Scenario: "`rm --cached` of a file staged and changed since, on a branch with no commit", Exit: 1,
		Stderr:  "error: the following file has staged content different from both the\nfile and the HEAD:\n    f\n(use -f to force removal)\n",
		Anchors: []string{"### rm-cached-unborn-AM", "the following file has staged content different from both the"}},
}

const stageMeasurementFile = "../../../../docs/measurements/2026-12-11-stage-unstage.md"

func TestMeasuredStageTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(stageMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	for _, m := range measuredStage {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		for _, text := range []string{m.Stdout, m.Stderr, m.FirstLine} {
			if text != "" && !strings.Contains(doc, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in the note", m.ID, strconv.Quote(text))
			}
		}
	}
	if !strings.Contains(doc, "2.47.3") {
		t.Error("the note does not say which git the texts were measured on")
	}
}

// A measured text holds nothing of the machine: no home, no temporary folder, only the git directory as a placeholder.
func TestMeasuredStageTextsLeakNothing(t *testing.T) {
	for _, m := range measuredStage {
		for _, text := range []string{m.Stdout, m.Stderr, m.FirstLine} {
			for _, bad := range []string{"/home/", "/tmp/", "/var/", "/Users/", `C:\`, os.TempDir()} {
				if bad != "" && strings.Contains(text, bad) {
					t.Errorf("%s holds %q: %s", m.ID, bad, strconv.Quote(text))
				}
			}
		}
	}
}

// The scenarios, run on the git of the machine through the executor: the table is not a memory of what git once said, it is
// what this git says, and the test fails on a git that words a line otherwise.
func TestMeasuredStageTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t) // the harness's repositories only run where the executor's tests do
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the texts were measured on git 2.47.3, this git is %s", v)
	}
	run := func(t *testing.T, r *gitrepo.Repo, sub string, opts []string, paths ...string) (gitexec.Result, error) {
		t.Helper()
		return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: sub, Opts: opts, Paths: paths})
	}
	type outcome struct {
		res gitexec.Result
		err error
		dir string
	}
	scenarios := map[string]func(t *testing.T) outcome{
		"add-ignored": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.CommitFile(".gitignore", "ign\n", "ignore")
			r.WriteFile("ign", "i\n")
			res, err := run(t, r, "add", nil, "ign")
			return outcome{res, err, r.GitDir}
		},
		"add-missing": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.WriteFile("one", "1\n")
			res, err := run(t, r, "add", nil, "one", "nope")
			return outcome{res, err, r.GitDir}
		},
		"add-lock": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.WriteFile("f", "f\n")
			lockAt(t, r, "index.lock")
			res, err := run(t, r, "add", nil, "f")
			return outcome{res, err, r.GitDir}
		},
		"add-autocrlf": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.SetConfig("core.autocrlf", "true")
			r.WriteFile("f", "one\ntwo\n")
			res, err := run(t, r, "add", nil, "f")
			return outcome{res, err, r.GitDir}
		},
		"add-autocrlf-input": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.SetConfig("core.autocrlf", "input")
			r.WriteFile("g", "one\r\ntwo\r\n")
			res, err := run(t, r, "add", nil, "g")
			return outcome{res, err, r.GitDir}
		},
		"add-safecrlf": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			r.SetConfig("core.autocrlf", "true")
			r.SetConfig("core.safecrlf", "true")
			r.WriteFile("h", "one\ntwo\n")
			res, err := run(t, r, "add", nil, "h")
			return outcome{res, err, r.GitDir}
		},
		"add-embedded": func(t *testing.T) outcome {
			r := gitrepo.New(t)
			inner := r.Path("inner")
			if err := os.MkdirAll(inner, 0o755); err != nil {
				t.Fatal(err)
			}
			rawGit(t, r, "-C", inner, "init", "-q")
			if err := os.WriteFile(r.Path("inner", "f"), []byte("f\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			rawGit(t, r, "-C", inner, "add", "f")
			rawGit(t, r, "-C", inner, "commit", "-q", "-m", "inner")
			res, err := run(t, r, "add", nil, "inner/")
			return outcome{res, err, r.GitDir}
		},
		"restore-unborn": func(t *testing.T) outcome {
			r := gitrepo.Unborn(t)
			res, err := run(t, r, "restore", []string{"--staged"}, "README.md")
			return outcome{res, err, r.GitDir}
		},
		"restore-missing": func(t *testing.T) outcome {
			r := repoWith(t, "one")
			r.WriteFile("one", "staged\n")
			literalAdd(t, r, "one")
			res, err := run(t, r, "restore", []string{"--staged"}, "one", "nope")
			if got := stagedOf(t, r); len(got) != 1 || got[0] != "M  one" {
				t.Errorf("the lot was not all or nothing: staged %q", got)
			}
			return outcome{res, err, r.GitDir}
		},
		"rm-cached-unborn-AM": func(t *testing.T) outcome {
			r := gitrepo.Unborn(t)
			r.WriteFile("f", "staged\n")
			literalAdd(t, r, "f")
			r.WriteFile("f", "changed since\n")
			res, err := run(t, r, "rm", []string{"--cached"}, "f")
			return outcome{res, err, r.GitDir}
		},
	}
	for _, m := range measuredStage {
		t.Run(m.ID, func(t *testing.T) {
			scenario, ok := scenarios[m.ID]
			if !ok {
				t.Fatalf("no scenario replays %s", m.ID)
			}
			got := scenario(t)
			if (got.err == nil) != (m.Exit == 0) {
				t.Errorf("err = %v, the measured exit code is %d", got.err, m.Exit)
			}
			stderr := strings.ReplaceAll(got.res.Stderr, got.dir, "<git dir>")
			stderr = strings.ReplaceAll(stderr, strings.ReplaceAll(got.dir, `\`, "/"), "<git dir>")
			switch {
			case m.FirstLine != "":
				if first, _, _ := strings.Cut(stderr, "\n"); first+"\n" != m.FirstLine {
					t.Errorf("first line of the standard error %q, measured %q", first+"\n", m.FirstLine)
				}
			case stderr != m.Stderr:
				t.Errorf("standard error %q, measured %q", stderr, m.Stderr)
			}
			if got.res.Stdout != m.Stdout {
				t.Errorf("standard output %q, measured %q", got.res.Stdout, m.Stdout)
			}
		})
	}
	if len(scenarios) != len(measuredStage) {
		t.Errorf("%d scenarios for %d rows", len(scenarios), len(measuredStage))
	}
}

// What the view makes of each measured failure: classifyStage reads whole lines of the standard error, and a failure it
// does not read is the generic sentence of its action. The lock is left raw: the machinery recognizes it (GG-10).
func TestTheViewReadsTheMeasuredTexts(t *testing.T) {
	type want struct {
		op     keymap.GitAction
		code   gitgraph.Code // "" says the error is returned as it came, for the machinery to read
		text   string        // exact, when set
		reread Reads         // when set
	}
	table := map[string]want{
		"add-ignored":         {op: keymap.ActStage, code: gitgraph.CodeStageIgnored, text: "ign is ignored: DevDesk never forces it in"},
		"add-missing":         {op: keymap.ActStage, code: gitgraph.CodeRepositoryChanged, reread: RereadEverything},
		"add-lock":            {op: keymap.ActStage},
		"add-safecrlf":        {op: keymap.ActStage, code: gitgraph.CodeStageLineEndings, text: "Not staged: core.safecrlf refuses to convert the line endings of h"},
		"restore-unborn":      {op: keymap.ActUnstage, code: gitgraph.CodeUnstageFailed, text: "Unstaging did not complete — check logs"},
		"restore-missing":     {op: keymap.ActUnstage, code: gitgraph.CodeRepositoryChanged, reread: RereadEverything},
		"rm-cached-unborn-AM": {op: keymap.ActUnstage, code: gitgraph.CodeUnstageUnbornChanged},
	}
	for _, m := range measuredStage {
		w, ok := table[m.ID]
		if !ok {
			continue
		}
		t.Run(m.ID, func(t *testing.T) {
			res := gitexec.Result{Stderr: m.Stderr}
			orig := &gitexec.ExitError{Sub: "x", Code: m.Exit, Detail: m.Stderr}
			got := classifyStage(w.op, res, orig)
			if w.code == "" {
				var refusal *refusalError
				if errors.As(got, &refusal) || !errors.Is(got, orig) {
					t.Fatalf("classifyStage turned %q into %v; the lock is the machinery's to read", m.ID, got)
				}
				return
			}
			var refusal *refusalError
			if !errors.As(got, &refusal) {
				t.Fatalf("classifyStage returned %T (%v), want a refusal of the registry", got, got)
			}
			if refusal.refusal.Code != w.code {
				t.Errorf("code %q, want %q", refusal.refusal.Code, w.code)
			}
			if w.text != "" && refusal.refusal.Text != w.text {
				t.Errorf("text %q, want %q", refusal.refusal.Text, w.text)
			}
			if w.reread != 0 && refusal.reread != w.reread {
				t.Errorf("reread %b, want %b", refusal.reread, w.reread)
			}
			if strings.Contains(refusal.refusal.Text, "fatal") || strings.Contains(refusal.refusal.Text, "hint") {
				t.Errorf("git's words are in the sentence: %q", refusal.refusal.Text)
			}
		})
	}
	t.Run("nil, a cancellation and a deadline are not classified", func(t *testing.T) {
		if got := classifyStage(keymap.ActStage, gitexec.Result{}, nil); got != nil {
			t.Errorf("nil became %v", got)
		}
		for _, err := range []error{errors.New("context canceled"), gitexec.ErrTimeout} {
			var refusal *refusalError
			if got := classifyStage(keymap.ActStage, gitexec.Result{Stderr: "fatal: could not resolve HEAD\n"}, err); errors.As(got, &refusal) {
				t.Errorf("%v became a refusal", err)
			}
		}
	})
}
