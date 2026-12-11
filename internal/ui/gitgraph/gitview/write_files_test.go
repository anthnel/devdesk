package gitview

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-12: a write that converts files goes through the gate of the files in the same check as the
// audit and the lock. Proved with real repositories and the test-only writes of the machinery.

const (
	sentenceLFSMissing  = "Git LFS is not installed: 1 file(s) would not be restored correctly"
	sentenceDownload    = "This action may download LFS files from the network"
	sentenceSubmodules  = "Submodules are not updated by DevDesk"
	userDeclaresTheLFS  = "[filter \"lfs\"]\n\tclean = cat\n\tsmudge = cat\n"
	userAsksRecursion   = "[submodule]\n\trecurse = true\n"
	sentenceUnchecked   = "Could not check the repository before changing it — check logs"
	sentenceNotDetected = sentenceUnchecked
)

// userFile writes the user's own configuration: the executor reads it through HOME and the audit
// never looks at it.
func userFile(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// skipIfTheMachineDeclaresLFS skips a test that needs "no driver declared" when this machine declares
// one where the executor reads it: `Run` drops every inherited GIT_* variable and reads the real system
// file (and the global one of HOME), so a runner with git-lfs installed has `filter.lfs.*` in
// /etc/gitconfig whatever the harness isolates for its own commands. The tests that declare a driver, and
// the pure ones of the gate (`GateFiles`), hold the same logic on any machine.
func skipIfTheMachineDeclaresLFS(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	// the harness points HOME at its own directory; the executor reads the HOME of the process
	env := r.EnvWithout("GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "HOME", "USERPROFILE", "XDG_CONFIG_HOME")
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	res := r.TryWith(env, "config", "--get-regexp", "-z", `^filter\.lfs\.(clean|smudge|process)$`)
	for _, entry := range strings.Split(res.Stdout, "\x00") {
		if _, value, has := strings.Cut(entry, "\n"); res.Err == nil && has && value != "" {
			t.Skip("this machine declares the lfs filter in its system or global configuration (git-lfs is installed): the test needs none")
		}
	}
}

// withTools gives the view the router's detection of the tools.
func withTools(t *testing.T, m Model, report *scan.Report) Model {
	t.Helper()
	m, _ = feed(t, m, shared.ScanToolsMsg{Report: report})
	return m
}

// lfsRepo is a repository with a path routed to the lfs filter, a plain file to stage and a file
// that is not tracked.
func lfsRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.WithLFS(t)
	r.WriteFile("plain.txt", "plain\n")
	return r
}

func stagedPaths(r *gitrepo.Repo) string {
	return strings.TrimSpace(r.Git("diff", "--cached", "--name-only"))
}

// LFS in use, the driver declared by the user, no git-lfs on the machine: the staging is refused
// with the sentence, nothing was staged and no command ran.
func TestAStagingIsRefusedWhenLFSIsNeededAndAbsent(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: false})
	g := newRig(t)
	w := count(plainStageWrite("plain.txt"))

	m, res := g.run(m, w.Write)
	if res.Outcome != OutcomeRefused || res.Refusal.Text != sentenceLFSMissing {
		t.Fatalf("outcome = %v, refusal = %+v", res.Outcome, res.Refusal)
	}
	if g.footer != sentenceLFSMissing || g.level != components.LevelWarning {
		t.Errorf("footer = %q at %v", g.footer, g.level)
	}
	if w.calls.Load() != 0 {
		t.Error("the command ran")
	}
	if got := stagedPaths(r); got != "" {
		t.Errorf("the index changed: %q", got)
	}
	if m.Running() {
		t.Error("the operation still runs")
	}
}

// Every file-touching action of the key table that a story starts is refused the same way.
func TestEveryActionThatTouchesFilesIsRefusedWhenLFSIsNeededAndAbsent(t *testing.T) {
	for _, op := range []keymap.GitAction{keymap.ActStage, keymap.ActStageAll, keymap.ActSwitchBranch, keymap.ActTrackBranch, keymap.ActFetch, keymap.ActStash, keymap.ActPop} {
		t.Run(string(op), func(t *testing.T) {
			r := lfsRepo(t)
			m := openedWritable(t, r.Root)
			userFile(t, userDeclaresTheLFS)
			m = withTools(t, m, &scan.Report{})
			w := count(plainStageWrite("plain.txt"))
			w.Op = op
			_, res := newRig(t).run(m, w.Write)
			if res.Outcome != OutcomeRefused || res.Refusal.Text != sentenceLFSMissing || w.calls.Load() != 0 {
				t.Errorf("outcome = %v, refusal = %q, calls = %d", res.Outcome, res.Refusal.Text, w.calls.Load())
			}
		})
	}
}

// git-lfs is there: the write runs, and its sentence says it may have downloaded files. A stage is the exception
// (GG-31, Q12): `add` stores the content into .git/lfs and fetches nothing, so the notice is one a stash or a switch
// carries and a stage does not.
func TestAWriteOnLFSFilesRunsAndSaysItMayDownload(t *testing.T) {
	for _, tc := range []struct {
		op     keymap.GitAction
		notice bool
	}{{keymap.ActStash, true}, {keymap.ActSwitchBranch, true}, {keymap.ActStage, false}, {keymap.ActStageAll, false}} {
		t.Run(string(tc.op), func(t *testing.T) {
			r := lfsRepo(t)
			m := openedWritable(t, r.Root)
			userFile(t, userDeclaresTheLFS)
			m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: true})
			g := newRig(t)
			w := plainStageWrite("plain.txt")
			w.Op = tc.op
			m, res := g.run(m, w)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome = %v (%q), refusal %+v", res.Outcome, res.Detail, res.Refusal)
			}
			want := "Staged the file"
			if tc.notice {
				want = sentenceDownload + " — " + want
			}
			if g.footer != want || g.level != components.LevelInfo {
				t.Errorf("footer = %q at %v, want %q", g.footer, g.level, want)
			}
			if got := stagedPaths(r); got != "plain.txt" {
				t.Errorf("staged = %q", got)
			}
			_ = m
		})
	}
}

// The refusal and the notice need the three facts: a path routed to the filter, a declared driver,
// and, for the refusal, no git-lfs. Without a driver git does nothing to the files: the write runs, silently.
func TestLFSThatGitDoesNothingAboutIsNotSaid(t *testing.T) {
	for name, tc := range map[string]struct {
		config string
		repo   func(t *testing.T) *gitrepo.Repo
	}{
		"routed, no driver":   {"", lfsRepo},
		"a driver, no routed": {userDeclaresTheLFS, func(t *testing.T) *gitrepo.Repo { r := gitrepo.New(t); r.WriteFile("plain.txt", "p\n"); return r }},
	} {
		t.Run(name, func(t *testing.T) {
			r := tc.repo(t)
			m := openedWritable(t, r.Root)
			if tc.config != "" {
				userFile(t, tc.config)
			} else {
				skipIfTheMachineDeclaresLFS(t, r)
			}
			for _, tools := range []*scan.Report{{}, {GitLFSAvailable: true}} {
				m2 := withTools(t, m, tools)
				g := newRig(t)
				_, res := g.run(m2, plainStageWrite("plain.txt"))
				if res.Outcome != OutcomeDone || g.footer != "Staged the file" {
					t.Errorf("tools %+v: outcome = %v, footer = %q", tools, res.Outcome, g.footer)
				}
				r.Git("reset", "-q")
			}
		})
	}
}

// A detection that has not answered is not an absent git-lfs: nothing starts on a guess.
func TestAWriteOnLFSFilesWaitsForTheDetectionOfTheTools(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root) // no ScanToolsMsg
	userFile(t, userDeclaresTheLFS)
	w := count(plainStageWrite("plain.txt"))
	g := newRig(t)
	_, res := g.run(m, w.Write)
	if res.Outcome != OutcomeRefused || g.footer != sentenceNotDetected || w.calls.Load() != 0 {
		t.Errorf("outcome = %v, footer = %q, calls = %d", res.Outcome, g.footer, w.calls.Load())
	}
}

// An action that converts no file is not asked about LFS: nothing is read and nothing is refused.
func TestAWriteThatConvertsNoFileReadsNothingAboutLFS(t *testing.T) {
	r := lfsRepo(t)
	r.Git("add", "plain.txt") // something for `restore --staged` to act on
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{})
	reads := 0
	m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { reads++; return gitread.LFSUse{}, nil }
	m.reads.recursion = func(context.Context, string) (bool, error) { reads++; return false, nil }
	_, res := newRig(t).run(m, plainUnstageWrite("plain.txt"))
	if res.Outcome != OutcomeDone || reads != 0 {
		t.Errorf("outcome = %v, reads = %d", res.Outcome, reads)
	}
}

// A read that fails is a refusal that says the check could not be made, never a guess.
func TestAFailedLFSReadRefusesTheWrite(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root)
	// a stage scans only where a program of the filter is declared (GG-31), so one is
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{GitLFSAvailable: true})
	m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { return gitread.LFSUse{}, errors.New("boom") }
	w := count(plainStageWrite("plain.txt"))
	g := newRig(t)
	_, res := g.run(m, w.Write)
	if res.Outcome != OutcomeRefused || g.footer != sentenceUnchecked || g.level != components.LevelError || w.calls.Load() != 0 {
		t.Errorf("outcome = %v, footer = %q at %v, calls = %d", res.Outcome, g.footer, g.level, w.calls.Load())
	}
}

// The audit comes first: a repository whose own configuration declares the driver is refused for
// that, whatever git-lfs is (the user's drivers run on a write, the repository's never do).
func TestTheAuditIsAskedBeforeLFS(t *testing.T) {
	r := lfsRepo(t)
	r.SetConfig("filter.lfs.smudge", "git-lfs smudge -- %f")
	m := openedWritable(t, r.Root)
	m = withTools(t, m, &scan.Report{})
	g := newRig(t)
	_, res := g.run(m, plainStageWrite("plain.txt"))
	if res.Outcome != OutcomeRefused || res.Refusal.Code == "lfs-not-installed" || !strings.Contains(res.Refusal.Text, "filter.") {
		t.Errorf("outcome = %v, refusal = %+v", res.Outcome, res.Refusal)
	}
}

// A repository that changed since it was displayed is said first: the next try meets the gate.
func TestAChangedRepositoryIsSaidBeforeTheLFSRefusal(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{})
	g := newRig(t)
	m, f, _ := g.begin(m, plainStageWrite("plain.txt"))
	r.WriteFile("another.txt", "x\n")
	_, res := f.finish(m)
	if res.Outcome != OutcomeRefused || res.Refusal.Text != sentenceChanged {
		t.Errorf("outcome = %v, refusal = %+v", res.Outcome, res.Refusal)
	}
}

// --- submodules ---

// subRepo is a super-repository whose submodule is checked out at the commit its main branch
// points at, with an older branch that points at the first one. Switching to it with the recursion
// on moves the submodule; the executor must not.
func subRepo(t *testing.T) (r *gitrepo.Repo, newer, older string) {
	t.Helper()
	r = gitrepo.WithSubmodule(t)
	sub := r.Submodules["libs/sub"]
	older = sub.Head()
	r.Git("branch", "old")
	newer = sub.CommitFile("more.txt", "more\n", "a second commit")
	sub.Git("reset", "--hard", "-q") // the commit was made with plumbing: the work tree follows it
	r.Git("add", "libs/sub")
	r.Git("commit", "-q", "-m", "bump the submodule")
	return r, newer, older
}

func switchWrite(branch string) Write {
	return Write{
		Op: keymap.ActSwitchBranch, Touched: RereadEverything, Done: "Switched",
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return gitexec.Run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.WriteLocal, Sub: "switch", Opts: []string{"--no-guess", "--no-overwrite-ignore"}, Revs: []string{branch}})
		},
	}
}

// submodule.recurse=true in the user's file: the switch runs with the recursion off on the command
// line, no submodule is touched, and the footer says so. The control shows the user's setting does
// move the submodule when git runs on its own.
func TestASwitchWithRecursionOnLeavesTheSubmoduleAlone(t *testing.T) {
	r, newer, older := subRepo(t)
	sub := r.Submodules["libs/sub"]
	m := openedWritable(t, r.Root)
	userFile(t, userAsksRecursion)

	// the control: the same switch by raw git, with the setting in force, moves the submodule
	r.Git("-c", "submodule.recurse=true", "switch", "-q", "old")
	if got := sub.Head(); got != older {
		t.Fatalf("the control did not move the submodule: %s, want %s", got, older)
	}
	r.Git("-c", "submodule.recurse=true", "switch", "-q", "main")
	if got := sub.Head(); got != newer {
		t.Fatalf("the control did not bring it back: %s, want %s", got, newer)
	}
	cmd := m.startRead() // what the view shows is what the control left
	m = drive(t, m, cmd)
	m = withTools(t, m, &scan.Report{GitAvailable: true})

	g := newRig(t)
	_, res := g.run(m, switchWrite("old"))
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome = %v (%q), refusal %+v", res.Outcome, res.Detail, res.Refusal)
	}
	if got := r.Git("rev-parse", "--abbrev-ref", "HEAD"); strings.TrimSpace(got) != "old" {
		t.Errorf("HEAD = %q", got)
	}
	if got := sub.Head(); got != newer {
		t.Errorf("the submodule moved to %s, want it left at %s", got, newer)
	}
	if want := sentenceSubmodules + " — Switched"; g.footer != want || g.level != components.LevelInfo {
		t.Errorf("footer = %q at %v, want %q", g.footer, g.level, want)
	}
}

// Without the setting nothing is said, and the switch is the same.
func TestASwitchWithoutRecursionSaysNothingAboutSubmodules(t *testing.T) {
	r, newer, _ := subRepo(t)
	m := openedWritable(t, r.Root)
	m = withTools(t, m, &scan.Report{})
	g := newRig(t)
	_, res := g.run(m, switchWrite("old"))
	if res.Outcome != OutcomeDone || g.footer != "Switched" {
		t.Errorf("outcome = %v, footer = %q", res.Outcome, g.footer)
	}
	if got := r.Submodules["libs/sub"].Head(); got != newer {
		t.Errorf("the submodule moved: %s", got)
	}
}

// A notice is said only if it is the registry's own, and then with the registry's sentence, never with
// the text the message carried.
func TestNoticesAreSaidOnlyIfTheRegistrysOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		notices []gitgraph.Refusal
		want    string
	}{
		"none":      {nil, "Done"},
		"unknown":   {[]gitgraph.Refusal{{Code: "nope", Level: components.LevelInfo, Text: "hostile"}}, "Done"},
		"wrong lvl": {[]gitgraph.Refusal{{Code: gitgraph.CodeLFSMayDownload, Level: components.LevelError, Text: "x"}}, "Done"},
		"own text":  {[]gitgraph.Refusal{{Code: gitgraph.CodeLFSMayDownload, Level: components.LevelInfo, Text: "\x1b[31mhostile"}}, sentenceDownload + " — Done"},
		"two":       {[]gitgraph.Refusal{gitgraph.ReasonLFSMayDownload, gitgraph.ReasonSubmodulesNotUpdated}, sentenceDownload + " — Done"},
		"second":    {[]gitgraph.Refusal{{Code: "nope", Level: components.LevelInfo}, gitgraph.ReasonSubmodulesNotUpdated}, sentenceSubmodules + " — Done"},
	} {
		if got := withNotices("Done", tc.notices); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// The footer is cut at the width of the terminal from its end: at 80 columns the notice of a write that
// carries two (LFS and the recursion) is still whole on screen, the fact first, and the one that comes
// first by priority is the one said.
func TestTheNoticeIsWholeOnAScreenOf80Columns(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	msg := GitOpResultMsg{Gen: 1, Repo: m.repo, Op: keymap.ActSwitchBranch, Outcome: OutcomeDone, Detail: "Switched to 'a-rather-long-branch-name'",
		Notices: []gitgraph.Refusal{gitgraph.ReasonLFSMayDownload, gitgraph.ReasonSubmodulesNotUpdated}}
	m.postResult(msg, false)
	line := strings.TrimSpace(stripANSI(m.footer.View(80, components.Status{})))
	if !strings.HasPrefix(line, sentenceDownload+" — Switched") {
		t.Errorf("the footer at 80 columns is %q", line)
	}
	if strings.Contains(line, sentenceSubmodules) {
		t.Errorf("only one notice is said: %q", line)
	}
}

// The setting that gives a notice is no reason to refuse: a read that fails says so in the log and the
// write goes on without the notice.
func TestARecursionReadThatFailsDoesNotRefuseTheWrite(t *testing.T) {
	r, _, _ := subRepo(t)
	m := openedWritable(t, r.Root)
	userFile(t, userAsksRecursion)
	m = withTools(t, m, &scan.Report{})
	m.reads.recursion = func(context.Context, string) (bool, error) { return true, errors.New("boom") }
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	g := newRig(t)
	_, res := g.run(m, switchWrite("old"))
	if res.Outcome != OutcomeDone || g.footer != "Switched" {
		t.Errorf("outcome = %v, footer = %q", res.Outcome, g.footer)
	}
	if !strings.Contains(buf.String(), "the submodule recursion setting could not be read") {
		t.Errorf("the failure is not in the log: %q", buf.String())
	}
}

// A cancellation during that read is still the check's own.
func TestACancellationDuringTheRecursionReadIsACancelledWrite(t *testing.T) {
	r, _, _ := subRepo(t)
	m := openedWritable(t, r.Root)
	m.reads.recursion = func(context.Context, string) (bool, error) { return false, context.Canceled }
	_, res := newRig(t).run(m, switchWrite("old"))
	if res.Outcome != OutcomeCancelled {
		t.Errorf("outcome = %v", res.Outcome)
	}
}

// The refusal that says "check logs" has its line in the log: the detection of the tools had not answered.
func TestTheRefusalOfAnUnansweredDetectionIsInTheLog(t *testing.T) {
	r := lfsRepo(t)
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	_, res := newRig(t).run(m, plainStageWrite("plain.txt"))
	if res.Outcome != OutcomeRefused || !strings.Contains(buf.String(), "git-lfs detection has not answered") {
		t.Errorf("outcome = %v, log = %q", res.Outcome, buf.String())
	}
}

// The production reader holds both reads: a nil one is a silent skip for a test, never for the product.
func TestTheProductionReaderHoldsTheFilesReads(t *testing.T) {
	if gitReads.lfs == nil || gitReads.recursion == nil {
		t.Fatalf("the production reader skips the gate of the files: lfs=%v recursion=%v", gitReads.lfs != nil, gitReads.recursion != nil)
	}
	if m := New("/x"); m.reads.lfs == nil || m.reads.recursion == nil {
		t.Error("a view built by New has no reads for the files")
	}
}
