package gitview

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// measuredCommit is what `git commit --quiet --cleanup=whitespace --file=<message>` printed when it refused or failed, as it
// printed it (GG-32, DEVDESK-933). The texts are the dated measurement docs/measurements/2026-12-12-commit.md, taken with
// LC_ALL=C on Linux with git 2.47.3, through the executor (`gitexec.Run`, the Commit profile) the way the view starts it.
// Rules, the ones of the other measured tables (measured_stage_test.go, measured_delete_test.go):
//
//   - a text is added to this table only after it was observed; a text the design needs and nobody measured is not in it.
//     Nothing here was measured on macOS or Windows, and none on a git other than 2.47.3;
//   - the git directory of the machine is written `<git dir>` and the path of a program that is not there `<path>`;
//   - TestMeasuredCommitTextsAreInTheMeasurement fails on an anchor or a text the note does not hold,
//     TestMeasuredCommitTextsLeakNothing on a path of the machine, and TestMeasuredCommitTextsReplayOnThisGit runs the
//     scenarios on the git of the machine and fails when it words a line otherwise;
//   - TestTheViewReadsTheMeasuredCommitTexts holds what the view makes of each (classifyCommit).
var measuredCommit = []struct {
	ID       string
	Scenario string
	Exit     int
	Stdout   string
	Stderr   string
	Anchors  []string
}{
	{ID: "identity-email-env", Scenario: "user.name set, no e-mail, EMAIL in the environment, user.useConfigOnly", Exit: 128,
		Stderr: "Author identity unknown\n\n*** Please tell me who you are.\n\nRun\n\n  git config --global user.email \"you@example.com\"\n" +
			"  git config --global user.name \"Your Name\"\n\nto set your account's default identity.\nOmit --global to set the identity only in this repository.\n\n" +
			"fatal: no email was given and auto-detection is disabled\n",
		Anchors: []string{"### identity-email-env", "fatal: no email was given and auto-detection is disabled"}},
	{ID: "identity-empty-name", Scenario: "user.name is empty and user.email is a@b", Exit: 128,
		Stderr: "Author identity unknown\n\n*** Please tell me who you are.\n\nRun\n\n  git config --global user.email \"you@example.com\"\n" +
			"  git config --global user.name \"Your Name\"\n\nto set your account's default identity.\nOmit --global to set the identity only in this repository.\n\n" +
			"fatal: empty ident name (for <a@b>) not allowed\n",
		Anchors: []string{"### identity-empty-name", "fatal: empty ident name (for <a@b>) not allowed"}},
	{ID: "nothing-staged", Scenario: "an untracked file and nothing in the index", Exit: 1,
		Stdout: "On branch main\nUntracked files:\n  (use \"git add <file>...\" to include in what will be committed)\n\tu\n\n" +
			"nothing added to commit but untracked files present (use \"git add\" to track)\n",
		Anchors: []string{"### nothing-staged", "nothing added to commit but untracked files present"}},
	{ID: "nothing-staged-modified", Scenario: "a tracked file changed and not staged", Exit: 1,
		Stdout: "On branch main\nChanges not staged for commit:\n  (use \"git add <file>...\" to update what will be committed)\n" +
			"  (use \"git restore <file>...\" to discard changes in working directory)\n\tmodified:   a\n\n" +
			"no changes added to commit (use \"git add\" and/or \"git commit -a\")\n",
		Anchors: []string{"### nothing-staged-modified", "no changes added to commit"}},
	{ID: "nothing-at-all", Scenario: "a clean work tree", Exit: 1,
		Stdout:  "On branch main\nnothing to commit, working tree clean\n",
		Anchors: []string{"### nothing-at-all", "nothing to commit, working tree clean"}},
	{ID: "unmerged", Scenario: "a conflict left in the index", Exit: 128,
		Stdout: "U\ta\n",
		Stderr: "error: Committing is not possible because you have unmerged files.\nhint: Fix them up in the work tree, and then use 'git add/rm <file>'\n" +
			"hint: as appropriate to mark resolution and make a commit.\nfatal: Exiting because of an unresolved conflict.\n",
		Anchors: []string{"### unmerged", "error: Committing is not possible because you have unmerged files."}},
	{ID: "empty-message", Scenario: "a message that is only white space", Exit: 1,
		Stderr:  "Aborting commit due to empty commit message.\n",
		Anchors: []string{"### empty-message", "Aborting commit due to empty commit message."}},
	{ID: "lock-index", Scenario: "`<git dir>/index.lock` exists", Exit: 128,
		Stderr: "fatal: Unable to create '<git dir>/index.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\n" +
			"an editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\n" +
			"may have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"### lock-index", "Unable to create '<git dir>/index.lock': File exists."}},
	{ID: "lock-ref", Scenario: "`<git dir>/refs/heads/main.lock` exists", Exit: 128,
		Stderr: "fatal: cannot lock ref 'HEAD': Unable to create '<git dir>/refs/heads/main.lock': File exists.\n\n" +
			"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
			"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n",
		Anchors: []string{"### lock-ref", "cannot lock ref 'HEAD': Unable to create '<git dir>/refs/heads/main.lock': File exists."}},
	{ID: "signing-program-missing", Scenario: "commit.gpgsign is true and gpg.program is a path nothing is at", Exit: 128,
		Stderr:  "fatal: cannot exec '<path>': No such file or directory\nerror: gpg failed to sign the data:\n(no gpg output)\nfatal: failed to write commit object\n",
		Anchors: []string{"### signing-program-missing", "fatal: cannot exec '<path>': No such file or directory"}},
}

const commitMeasurementFile = "../../../../docs/measurements/2026-12-12-commit.md"

func TestMeasuredCommitTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(commitMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	for _, m := range measuredCommit {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		for _, text := range []string{m.Stdout, m.Stderr} {
			if text != "" && !strings.Contains(doc, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in the note", m.ID, strconv.Quote(text))
			}
		}
	}
	if !strings.Contains(doc, "2.47.3") {
		t.Error("the note does not say which git the texts were measured on")
	}
}

// A measured text holds nothing of the machine: no home, no temporary folder, only the git directory and the path of a
// program as placeholders.
func TestMeasuredCommitTextsLeakNothing(t *testing.T) {
	for _, m := range measuredCommit {
		for _, text := range []string{m.Stdout, m.Stderr} {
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
func TestMeasuredCommitTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t) // the harness's repositories only run where the executor's tests do
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the texts were measured on git 2.47.3, this git is %s", v)
	}
	type outcome struct {
		res gitexec.Result
		err error
		dir string
		// path is what a program that is not there was called, to be written as <path>
		path string
	}
	run := func(t *testing.T, r *gitrepo.Repo) (gitexec.Result, error) {
		t.Helper()
		return gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.Commit, Sub: "commit", Opts: []string{"--quiet"}, Message: "m"})
	}
	// the user's identity, in their global configuration, as the view reads it; the identity rows write their own
	withIdentityOfTheUser := func(t *testing.T) {
		isolate(t)
		withUserConfig(t, "[user]\n\tname = "+adaName+"\n\temail = "+adaEmail+"\n")
	}
	stagedFile := func(t *testing.T, r *gitrepo.Repo) {
		r.WriteFile("s", "staged\n")
		literalAdd(t, r, "s")
	}
	scenarios := map[string]func(t *testing.T) outcome{
		"identity-email-env": func(t *testing.T) outcome {
			isolate(t)
			withUserConfig(t, "[user]\n\tname = "+adaName+"\n")
			t.Setenv("EMAIL", adaEmail)
			r := gitrepo.New(t)
			stagedFile(t, r)
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"identity-empty-name": func(t *testing.T) outcome {
			isolate(t)
			withUserConfig(t, "[user]\n\tname =\n\temail = a@b\n")
			r := gitrepo.New(t)
			stagedFile(t, r)
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"nothing-staged": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			r.WriteFile("u", "untracked\n")
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"nothing-staged-modified": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			r.CommitFile("a", "1\n", "add a")
			r.WriteFile("a", "2\n")
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"nothing-at-all": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"unmerged": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			r.CommitFile("a", "base\n", "add a")
			r.Git("checkout", "-q", "-b", "other")
			r.CommitFile("a", "other\n", "other side")
			r.Git("checkout", "-q", "main")
			r.CommitFile("a", "main\n", "main side")
			if res := r.TryWith(identityEnv(r), "merge", "other"); res.Err == nil {
				t.Fatal("the merge did not conflict")
			}
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"empty-message": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			stagedFile(t, r)
			res, err := gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.Commit, Sub: "commit", Opts: []string{"--quiet"}, Message: "  \n\n "})
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"lock-index": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			stagedFile(t, r)
			lockAt(t, r, "index.lock")
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		"lock-ref": func(t *testing.T) outcome {
			withIdentityOfTheUser(t)
			r := gitrepo.New(t)
			stagedFile(t, r)
			lockAt(t, r, "refs/heads/main.lock")
			res, err := run(t, r)
			return outcome{res: res, err: err, dir: r.GitDir}
		},
		// the raw command's text, not the executor's: this scenario's repository names the program itself, which the executor
		// replaces by git's default since GG-34. The text is the one a user's own missing program makes (gitgraph.SigningFailure)
		"signing-program-missing": func(t *testing.T) outcome {
			const prog = "/nonexistent-devdesk-test/gpg-program"
			r := gitrepo.New(t)
			stagedFile(t, r)
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("gpg.program", prog)
			raw := r.TryWith(identityEnv(r), "commit", "--quiet", "--cleanup=whitespace", "-m", "m")
			// the harness trims the end of what it returns, git ended its last line with a line feed
			return outcome{res: gitexec.Result{Stdout: raw.Stdout, Stderr: raw.Stderr + "\n", ExitCode: raw.ExitCode},
				err: &gitexec.ExitError{Sub: "commit", Code: raw.ExitCode}, dir: r.GitDir, path: prog}
		},
	}
	for _, m := range measuredCommit {
		t.Run(m.ID, func(t *testing.T) {
			scenario, ok := scenarios[m.ID]
			if !ok {
				t.Fatalf("no scenario replays %s", m.ID)
			}
			got := scenario(t)
			var exit *gitexec.ExitError
			if !errors.As(got.err, &exit) || exit.Code != m.Exit {
				t.Fatalf("err = %v, the measured exit code is %d", got.err, m.Exit)
			}
			clean := func(s string) string {
				s = strings.ReplaceAll(s, got.dir, "<git dir>")
				s = strings.ReplaceAll(s, strings.ReplaceAll(got.dir, `\`, "/"), "<git dir>")
				if got.path != "" {
					s = strings.ReplaceAll(s, got.path, "<path>")
				}
				return s
			}
			if stderr := clean(got.res.Stderr); stderr != m.Stderr {
				t.Errorf("standard error %q, measured %q", stderr, m.Stderr)
			}
			if stdout := clean(got.res.Stdout); stdout != m.Stdout {
				t.Errorf("standard output %q, measured %q", stdout, m.Stdout)
			}
		})
	}
	if len(scenarios) != len(measuredCommit) {
		t.Errorf("%d scenarios for %d rows", len(scenarios), len(measuredCommit))
	}
}

// What the view makes of each measured failure: classifyCommit reads whole lines of both outputs (the text of a refusal to
// commit is on the standard OUTPUT), and a failure it does not read is the generic sentence. A lock is left raw: the
// machinery recognizes it (GG-10).
func TestTheViewReadsTheMeasuredCommitTexts(t *testing.T) {
	type want struct {
		code   gitgraph.Code // "" says the error is returned as it came, for the machinery to read
		reread Reads         // when set, the view reads at least these again
	}
	table := map[string]want{
		"identity-email-env":      {code: gitgraph.CodeIdentityUnset},
		"identity-empty-name":     {code: gitgraph.CodeIdentityUnset},
		"nothing-staged":          {code: gitgraph.CodeNothingStaged, reread: RereadStatus},
		"nothing-staged-modified": {code: gitgraph.CodeNothingStaged, reread: RereadStatus},
		"nothing-at-all":          {code: gitgraph.CodeNothingStaged, reread: RereadStatus},
		"unmerged":                {code: gitgraph.CodeCommitUnmerged},
		"empty-message":           {code: gitgraph.CodeCommitNotMade},
		"lock-index":              {},
		"lock-ref":                {},
		"signing-program-missing": {code: gitgraph.CodeCommitNotMade},
	}
	for _, m := range measuredCommit {
		w, ok := table[m.ID]
		if !ok {
			t.Fatalf("no expectation for %s", m.ID)
		}
		t.Run(m.ID, func(t *testing.T) {
			res := gitexec.Result{Stdout: m.Stdout, Stderr: m.Stderr, ExitCode: m.Exit}
			orig := &gitexec.ExitError{Sub: "commit", Code: m.Exit, Detail: lastLine(m.Stderr)}
			got := classifyCommit(res, orig)
			var refusal *refusalError
			if w.code == "" {
				if errors.As(got, &refusal) || !errors.Is(got, orig) {
					t.Fatalf("classifyCommit turned %q into %v; the lock is the machinery's to read", m.ID, got)
				}
				return
			}
			if !errors.As(got, &refusal) {
				t.Fatalf("classifyCommit returned %T (%v), want a refusal of the registry", got, got)
			}
			if refusal.refusal.Code != w.code {
				t.Errorf("code %q, want %q", refusal.refusal.Code, w.code)
			}
			if w.reread != 0 && refusal.reread&w.reread != w.reread {
				t.Errorf("reread %b, want at least %b", refusal.reread, w.reread)
			}
			text := refusal.refusal.Text
			for _, words := range []string{"fatal", "hint", "error:", "nothing added", "nothing to commit", "Aborting", "Author identity"} {
				if strings.Contains(text, words) {
					t.Errorf("git's words (%q) are in the sentence: %q", words, text)
				}
			}
			// the failure the registry says is not the failure that was named by accident
			if w.code == gitgraph.CodeCommitNotMade && !refusal.failed {
				t.Error("a command that failed is not a failure with the registry's sentence")
			}
			if w.code == gitgraph.CodeCommitNotMade && !strings.Contains(refusal.LogText(), lastLine(m.Stderr)) {
				// git's words are for the journal
				t.Errorf("git's last line is not in the log text: %q", refusal.LogText())
			}
		})
	}
	t.Run("nil, a cancellation and a deadline are not classified", func(t *testing.T) {
		if got := classifyCommit(gitexec.Result{}, nil); got != nil {
			t.Errorf("nil became %v", got)
		}
		for _, err := range []error{context.Canceled, gitexec.ErrTimeout, context.DeadlineExceeded} {
			var refusal *refusalError
			if got := classifyCommit(gitexec.Result{Stdout: measuredCommit[2].Stdout}, err); errors.As(got, &refusal) {
				t.Errorf("%v became a refusal", err)
			}
		}
	})
}

// A line that only CONTAINS a decisive phrase is no refusal of that kind: whole lines only, the first lines of the output.
func TestAHostileTextIsNotTakenForAMeasuredOne(t *testing.T) {
	for name, res := range map[string]gitexec.Result{
		"a hook that says it":       {Stderr: "hook: nothing to commit, working tree clean, said the hook\n", ExitCode: 1},
		"a hint with the phrase":    {Stderr: "hint: nothing added to commit but untracked files present\n", ExitCode: 1},
		"an identity in a sentence": {Stderr: "the author identity unknown is a phrase of mine\n", ExitCode: 128},
		"an unmerged hint":          {Stderr: "message: you have unmerged files and you fix them\n", ExitCode: 128},
	} {
		t.Run(name, func(t *testing.T) {
			got := classifyCommit(res, &gitexec.ExitError{Sub: "commit", Code: res.ExitCode, Detail: lastLine(res.Stderr)})
			var refusal *refusalError
			if !errors.As(got, &refusal) || refusal.refusal.Code != gitgraph.CodeCommitNotMade {
				t.Errorf("classifyCommit returned %v, want the generic failure", got)
			}
		})
	}
}

// What the user reads, end to end: the measured text goes in through the seam, the sentence of the registry comes out, git's
// words stay out of the footer, and what was typed is kept.
func TestTheViewSaysTheMeasuredCommitTextsInTheRegistrysWords(t *testing.T) {
	want := map[string]gitgraph.Refusal{
		"identity-email-env":      gitgraph.ReasonIdentityUnset,
		"nothing-staged":          gitgraph.ReasonNothingStaged,
		"nothing-at-all":          gitgraph.ReasonNothingStaged,
		"unmerged":                gitgraph.ReasonCommitUnmerged,
		"signing-program-missing": gitgraph.SigningFailed(gitgraph.SigningReasonNoProgram), // GG-34: a signer that cannot be run is named
	}
	for _, m := range measuredCommit {
		w, ok := want[m.ID]
		if !ok {
			continue
		}
		t.Run(m.ID, func(t *testing.T) {
			r := committable(t)
			if m.ID == "signing-program-missing" {
				// the text is a signer's only for a commit that signs: the scenario says commit.gpgsign is true (GG-34 reads it)
				r.SetConfig("commit.gpgsign", "true")
			}
			stubCommit(t, gitexec.Result{Stdout: m.Stdout, Stderr: m.Stderr, ExitCode: m.Exit},
				&gitexec.ExitError{Sub: "commit", Code: m.Exit, Detail: lastLine(m.Stderr)})
			f := typed(t, r, "my message")
			f.key("enter")
			res := f.result()
			if res.Refusal.Code != w.Code {
				t.Fatalf("outcome %v, refusal %+v, want %s", res.Outcome, res.Refusal, w.Code)
			}
			if f.g.footer != w.Text || f.g.level != w.Level {
				t.Errorf("footer %q at %v, want %q at %v", f.g.footer, f.g.level, w.Text, w.Level)
			}
			if f.m.commitDraft != "my message" {
				t.Errorf("the message was lost: draft %q", f.m.commitDraft)
			}
			if w.Code == gitgraph.CodeNothingStaged && res.Snapshot.Reread&RereadStatus == 0 {
				t.Error("the status is not read again after git said nothing is staged")
			}
		})
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return lines[len(lines)-1]
}
