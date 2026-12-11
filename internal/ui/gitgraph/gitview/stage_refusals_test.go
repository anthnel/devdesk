package gitview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-31 (DEVDESK-923): what stops a stage or an unstage, and how it says so. The greyed keys say their reason from the
// one availability (Rule 130); what the status cannot see is the check before the write's (GG-10), and a refusal of
// either is a sentence of the registry, never git's words.

// refusedRow is a key press that must be refused with a sentence of the registry, and start nothing.
type refusedRow struct {
	name   string
	world  func(t *testing.T) (*gitrepo.Repo, Model)
	cursor func(t *testing.T, m Model) Model
	want   gitgraph.Refusal
}

func TestSpaceIsGreyedWithItsReasonOnEveryRefusedRow(t *testing.T) {
	plain := func(t *testing.T, r *gitrepo.Repo) (*gitrepo.Repo, Model) {
		return r, onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	}
	cases := []refusedRow{
		{"a conflict (Q4)",
			func(t *testing.T) (*gitrepo.Repo, Model) { return plain(t, conflictWorld(t)) },
			func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaConflict, "c.txt") },
			gitgraph.ReasonStageConflict},
		{"a submodule whose folder is gone (Q8)",
			func(t *testing.T) (*gitrepo.Repo, Model) {
				r := gitrepo.WithSubmodule(t)
				if err := os.RemoveAll(r.Path("libs", "sub")); err != nil {
					t.Fatal(err)
				}
				return plain(t, r)
			},
			func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaUnstaged, "libs/sub") },
			gitgraph.ReasonStageSubmoduleMissing},
		{"a staged file changed since, on a branch with no commit (Q2)",
			func(t *testing.T) (*gitrepo.Repo, Model) {
				r := gitrepo.Unborn(t)
				r.WriteFile("README.md", "changed after it was staged\n")
				return plain(t, r)
			},
			func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaStaged, "README.md") },
			gitgraph.ReasonUnstageUnbornChanged},
		{"nothing to stage (Q10)",
			func(t *testing.T) (*gitrepo.Repo, Model) { return plain(t, repoWith(t, "a.txt")) },
			func(t *testing.T, m Model) Model { return allRowAt(t, m) },
			gitgraph.ReasonNothingToStage},
		{"a status that is not whole (Q11)",
			func(t *testing.T) (*gitrepo.Repo, Model) {
				r := repoWith(t, "a.txt")
				r.WriteFile("a.txt", "changed\n")
				m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
				base := m.reads.status
				m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
					st, err := base(ctx, repo, req)
					st.Truncated = true
					return st, err
				}
				return r, pressed(t, m, "ctrl+r")
			},
			func(t *testing.T, m Model) Model { return allRowAt(t, m) },
			gitgraph.ReasonStageStatusIncomplete},
		{"a platform that does not write (D211)",
			func(t *testing.T) (*gitrepo.Repo, Model) {
				r := repoWith(t, "a.txt")
				r.WriteFile("a.txt", "changed\n")
				writable(t)
				isolate(t)
				m := sized(New(r.Root))
				m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
				return r, onLevel(t, drive(t, m, m.Init()), keymap.GitChanges)
			},
			func(t *testing.T, m Model) Model { return fileRowAt(t, m, areaUnstaged, "a.txt") },
			gitgraph.Refusal{Text: gitgraph.WritesAvailability("darwin", wslenv.KindNone).Reason, Level: components.LevelWarning}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spies := countStages(t)
			r, m := tc.world(t)
			m = tc.cursor(t, m)
			if got := reasonOf(m, keymap.Space); got != tc.want.Text {
				t.Fatalf("space is greyed with %q, want %q", got, tc.want.Text)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Space) {
				t.Error("space is lit in the header")
			}
			f := newFlow(t, m)
			before := indexOf(t, r)
			f.key(keymap.Space)
			text, level := f.said()
			if f.started() || spies.count() != 0 || len(f.g.reg.Snapshot()) != 0 {
				t.Errorf("a write started for a greyed key (footer %q)", text)
			}
			if text != tc.want.Text || level != tc.want.Level {
				t.Errorf("footer %q at %v, want %q at %v", text, level, tc.want.Text, tc.want.Level)
			}
			if f.m.stageAll != nil {
				t.Error("a confirmation opened for a greyed key")
			}
			if indexOf(t, r) != before {
				t.Error("the index changed")
			}
		})
	}
}

// The other row of a file whose staged half is refused is lit: the unstaged `M` of an `AM` entry stages as any change.
func TestTheUnstagedHalfOfAFileWhoseStagedHalfIsRefusedIsLit(t *testing.T) {
	r := gitrepo.Unborn(t)
	r.WriteFile("README.md", "changed after it was staged\n")
	m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "README.md")
	if got := reasonOf(m, keymap.Space); got != "" {
		t.Errorf("space is greyed on the unstaged row: %q", got)
	}
}

// Criterion 5: another process holds index.lock, before the key is pressed or while the command runs. Nothing is
// changed, the sentence is the one of the machinery (GG-10) and the key never waits for the lock to go.
func TestAStageIsRefusedWhileTheIndexLockIsHeld(t *testing.T) {
	t.Run("before", func(t *testing.T) {
		r := repoWith(t, "a.txt")
		r.WriteFile("a.txt", "changed\n")
		spies := countStages(t)
		g := newRig(t)
		m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
		lockAt(t, r, "index.lock")
		before := indexOf(t, r)

		m, f, busy := g.pressed(m, keymap.Space)
		if f == nil {
			t.Fatalf("the key did not start the write (busy %v, footer %q)", busy, footerNow(m))
		}
		_, res := f.finish(m)
		if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeLockHeld {
			t.Fatalf("outcome %v, refusal %+v, want the lock", res.Outcome, res.Refusal)
		}
		if g.level != components.LevelError || !strings.Contains(g.footer, "index.lock") {
			t.Errorf("footer %q at %v", g.footer, g.level)
		}
		if spies.count() != 0 || indexOf(t, r) != before {
			t.Errorf("git started %d time(s) or the index changed", spies.count())
		}
	})
	t.Run("during", func(t *testing.T) {
		r := repoWith(t, "a.txt")
		r.WriteFile("a.txt", "changed\n")
		g := newRig(t)
		m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
		// the lock appears after the check and before git takes it: git's own refusal, measured (add-lock)
		stubStage(t, gitexec.Result{Stderr: lockText(r.GitDir, "index.lock")},
			&gitexec.ExitError{Sub: "add", Code: 128, Detail: lockText(r.GitDir, "index.lock")})
		m, f, _ := g.pressed(m, keymap.Space)
		if f == nil {
			t.Fatal("the key did not start the write")
		}
		_, res := f.finish(m)
		if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeLockHeld {
			t.Fatalf("outcome %v, refusal %+v, want a failure with the lock's sentence", res.Outcome, res.Refusal)
		}
		if strings.Contains(g.footer, "File exists") || strings.Contains(g.footer, "fatal") || strings.Contains(g.footer, r.GitDir) {
			t.Errorf("git's words or the git directory are in the footer: %q", g.footer)
		}
		if g.footer != res.Refusal.Text || g.level != components.LevelError {
			t.Errorf("footer %q at %v, want the sentence of the registry (%q) at Error", g.footer, g.level, res.Refusal.Text)
		}
	})
}

func lockText(gitDir, rel string) string {
	return "fatal: Unable to create '" + filepath.ToSlash(gitDir) + "/" + rel + "': File exists.\n\n" +
		"Another git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\n" +
		"are terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
}

// Criterion 5: what the view shows is not what the repository holds any more (an editor staged another file since):
// the check before the write refuses, says so, and the list is read again in full.
func TestAStageIsRefusedWhenTheRepositoryChanged(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	spies := countStages(t)
	g := newRig(t)
	m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
	r.WriteFile("appeared.txt", "after the view read the status\n")

	m, f, _ := g.pressed(m, keymap.Space)
	if f == nil {
		t.Fatalf("the key did not start the write (footer %q)", footerNow(m))
	}
	m, res := f.finish(m)
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeRepositoryChanged {
		t.Fatalf("outcome %v, refusal %+v, want repository-changed", res.Outcome, res.Refusal)
	}
	if g.level != components.LevelWarning || spies.count() != 0 {
		t.Errorf("footer %q at %v, %d start(s) of git", g.footer, g.level, spies.count())
	}
	if len(stagedOf(t, r)) != 0 {
		t.Errorf("something was staged: %q", stagedOf(t, r))
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the view reads %b again, want everything", res.Snapshot.Reread)
	}
	if !strings.Contains(stripANSI(m.Render()), "appeared.txt") {
		t.Error("the list was not read again: the new file is not shown")
	}
}

// ---- criterion 4: the clean filter ----

const storyCleanFilter = "This file has a clean filter defined by the repository: staging would run it"

// filterWorld is a repository that declares, in its own configuration, a clean filter whose program is a sentinel, and
// routes routed.txt (and everything in routed-dir/) to it through a committed .gitattributes.
func filterWorld(t *testing.T) (*gitrepo.Repo, *gitrepo.Sentinel) {
	t.Helper()
	prog := gitrepo.NewSentinel(t)
	r := gitrepo.New(t)
	r.CommitFile(".gitattributes", "routed.txt filter=up\nrouted-dir/** filter=up\n", "route a file to a filter")
	r.SetConfig("filter.up.clean", prog.Script())
	r.WriteFile("routed.txt", "routed\n")
	r.WriteFile("plain.txt", "plain\n")
	return r, prog
}

func TestTheCleanFilterOfTheRepositoryRefusesWithTheStorySentence(t *testing.T) {
	t.Run("a file the filter is routed to", func(t *testing.T) {
		r, prog := filterWorld(t)
		// the control: the raw command on a twin starts the program, so a silent sentinel below means something
		twin, control := filterWorld(t)
		if res := twin.TryWith(identityEnv(twin), "add", "--", "routed.txt"); res.Err != nil {
			t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
		}
		control.SentinelExists(t)

		spies := countStages(t)
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed.txt"))
		f.key(keymap.Space)
		if !f.started() {
			text, _ := f.said()
			t.Fatalf("the refusal is the check's, after the key: nothing started (footer %q)", text)
		}
		res := f.result()
		if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeStageCleanFilter || res.Refusal.Text != storyCleanFilter {
			t.Fatalf("outcome %v, refusal %+v, want the story sentence", res.Outcome, res.Refusal)
		}
		if f.g.footer != storyCleanFilter || f.g.level != components.LevelError {
			t.Errorf("footer %q at %v", f.g.footer, f.g.level)
		}
		prog.NoSentinel(t)
		if spies.count() != 0 || len(stagedOf(t, r)) != 0 {
			t.Errorf("git started %d time(s), staged %q", spies.count(), stagedOf(t, r))
		}
	})
	t.Run("a file it is not routed to keeps the sentence of the audit", func(t *testing.T) {
		r, prog := filterWorld(t)
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "plain.txt"))
		f.key(keymap.Space)
		res := f.result()
		if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused || !strings.Contains(res.Refusal.Text, "filter.") {
			t.Fatalf("outcome %v, refusal %+v, want the audit's sentence", res.Outcome, res.Refusal)
		}
		prog.NoSentinel(t)
	})
	t.Run("a folder is routed when the repository declares a driver (the attribute of the folder, not of its files, is read)", func(t *testing.T) {
		r, prog := filterWorld(t)
		r.WriteFile("routed-dir/inside.txt", "inside\n")
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed-dir/"))
		f.key(keymap.Space)
		res := f.result()
		if res.Refusal.Code != gitgraph.CodeStageCleanFilter {
			t.Fatalf("refusal %+v, want the story sentence", res.Refusal)
		}
		prog.NoSentinel(t)
	})
	t.Run("stage all is refused as a lot, every path of it", func(t *testing.T) {
		r, prog := filterWorld(t)
		f := newFlow(t, allRowAt(t, openedWritable(t, r.Root)))
		f.key(keymap.Space, "left", "enter")
		res := f.result()
		if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeStageCleanFilter {
			t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
		}
		if len(stagedOf(t, r)) != 0 {
			t.Errorf("part of the lot was staged: %q", stagedOf(t, r))
		}
		prog.NoSentinel(t)
	})
}

// The two reads that sharpen the sentence are the price of a refusal: a stage the audit accepts reads neither.
func TestTheFilterReadsCostNothingWhenTheAuditAccepts(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
	var drivers, paths int
	m.reads.repoFilters = func(context.Context, string) ([]string, error) { drivers++; return nil, nil }
	m.reads.pathFilters = func(context.Context, string, []string) ([]gitread.PathFilter, bool, error) {
		paths++
		return nil, false, nil
	}
	f := newFlow(t, m)
	if s := spaceOn(f); !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, footer %q", s.started, s.text)
	}
	if drivers != 0 || paths != 0 {
		t.Errorf("the filter reads ran %d and %d time(s) for a stage nothing refused", drivers, paths)
	}
}

// A read that fails leaves the sentence of the audit: the refusal stays, it is only less precise.
func TestAFilterReadThatFailsKeepsTheAuditSentence(t *testing.T) {
	r, prog := filterWorld(t)
	m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed.txt")
	m.reads.pathFilters = func(context.Context, string, []string) ([]gitread.PathFilter, bool, error) {
		return nil, false, errors.New("boom")
	}
	f := newFlow(t, m)
	f.key(keymap.Space)
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused {
		t.Errorf("outcome %v, refusal %+v, want the audit's refusal", res.Outcome, res.Refusal)
	}
	prog.NoSentinel(t)
}

// Criterion 4, the other half: a filter of the USER (the global configuration: LFS, a formatter) is theirs. The
// stage runs it, as `git add` would, and says nothing against it.
func TestTheUsersGlobalFilterIsAllowed(t *testing.T) {
	prog := gitrepo.NewSentinel(t)
	r := gitrepo.New(t)
	r.CommitFile(".gitattributes", "routed.txt filter=up\n", "route a file to a filter")
	r.WriteFile("routed.txt", "routed\n")
	m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed.txt")
	userFile(t, "[filter \"up\"]\n\tclean = "+prog.Script()+"\n")

	f := newFlow(t, m)
	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone || s.text != "Staged routed.txt" {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	prog.SentinelExists(t) // the user's own program ran: that is what they asked for
}

// Git LFS is needed (a path routed to it, a driver declared) and git-lfs is not there: the stage is refused before git,
// with the sentence of the gate, as every action that converts files.
func TestAStageOfAnLFSFileWithoutGitLFSIsRefused(t *testing.T) {
	r := lfsRepo(t)
	r.WriteFile("assets/new.bin", "a new file routed to lfs\n")
	// assets/ is a tracked folder, so the new file is listed under its own name
	m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "assets/new.bin")
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: false})
	spies := countStages(t)
	f := newFlow(t, m)
	f.key(keymap.Space)
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeLFSNotInstalled {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	if spies.count() != 0 || len(stagedOf(t, r)) != 0 {
		t.Errorf("git started %d time(s), staged %q", spies.count(), stagedOf(t, r))
	}
}

// ---- Q14 and criterion 6: line endings ----

func TestTheCRLFWarningIsSaidAtWarn(t *testing.T) {
	for _, tc := range []struct {
		name, setting, content, want string
	}{
		{"LF becomes CRLF", "true", "one\ntwo\n", "Staged f.txt — git will replace LF with CRLF in it"},
		{"CRLF becomes LF", "input", "one\r\ntwo\r\n", "Staged f.txt — git will replace CRLF with LF in it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := repoWith(t, "keep.txt")
			r.SetConfig("core.autocrlf", tc.setting)
			r.WriteFile("f.txt", tc.content)
			f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "f.txt"))
			s := spaceOn(f)
			if !s.started || s.res.Outcome != OutcomeDone {
				t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
			}
			if s.text != tc.want || s.level != components.LevelWarning {
				t.Errorf("footer %q at %v, want %q at Warn", s.text, s.level, tc.want)
			}
			if got := stagedOf(t, r); !slices.Equal(got, []string{"A  f.txt"}) {
				t.Errorf("staged = %q", got)
			}
		})
	}
}

func TestSafeCRLFRefusesAndStagesNothing(t *testing.T) {
	r := repoWith(t, "keep.txt")
	r.SetConfig("core.autocrlf", "true")
	r.SetConfig("core.safecrlf", "true")
	r.WriteFile("h.txt", "one\ntwo\n")
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "h.txt"))
	s := spaceOn(f)
	if !s.started || s.res.Outcome == OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if want := "Not staged: core.safecrlf refuses to convert the line endings of h.txt"; s.text != want || s.level != components.LevelError {
		t.Errorf("footer %q at %v, want %q at Error", s.text, s.level, want)
	}
	if s.res.Refusal.Code != gitgraph.CodeStageLineEndings {
		t.Errorf("refusal %+v", s.res.Refusal)
	}
	if len(stagedOf(t, r)) != 0 {
		t.Errorf("something was staged: %q", stagedOf(t, r))
	}
}

// ---- what git can say that the status could not ----

// An ignored file is never forced: git's refusal is named, the lot is not partly staged.
func TestAnIgnoredFileIsNamedAndNeverForced(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt"))
	// a race the status cannot show: the text is the measured one (add-ignored)
	stubStage(t, gitexec.Result{Stderr: "The following paths are ignored by one of your .gitignore files:\nign.log\nhint: Use -f if you really want to add them.\nhint: Disable this message with \"git config advice.addIgnoredFile false\"\n"},
		&gitexec.ExitError{Sub: "add", Code: 1})
	s := spaceOn(f)
	if !s.started || s.res.Outcome == OutcomeDone {
		t.Fatalf("started %v, outcome %v", s.started, s.res.Outcome)
	}
	if want := "ign.log is ignored: DevDesk never forces it in"; s.text != want || s.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", s.text, s.level, want)
	}
	if s.res.Refusal.Code != gitgraph.CodeStageIgnored {
		t.Errorf("refusal %+v", s.res.Refusal)
	}
}

// A failure no sentence of the registry reads is the generic one, and git's words stay in the log.
func TestAFailureNobodyReadsIsTheGenericSentence(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(t *testing.T) (*gitrepo.Repo, Model)
		want string
	}{
		{"stage", func(t *testing.T) (*gitrepo.Repo, Model) {
			r := repoWith(t, "a.txt")
			r.WriteFile("a.txt", "changed\n")
			return r, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
		}, "Staging did not complete — check logs"},
		{"unstage", func(t *testing.T) (*gitrepo.Repo, Model) {
			r := repoWith(t, "a.txt")
			r.WriteFile("a.txt", "changed\n")
			literalAdd(t, r, "a.txt")
			return r, fileRowAt(t, openedWritable(t, r.Root), areaStaged, "a.txt")
		}, "Unstaging did not complete — check logs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, m := tc.path(t)
			stubStage(t, gitexec.Result{Stderr: "fatal: something nobody measured: /home/someone/secret\n"}, &gitexec.ExitError{Sub: "x", Code: 128})
			s := spaceOn(newFlow(t, m))
			if s.text != tc.want || s.level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", s.text, s.level, tc.want)
			}
			if strings.Contains(s.text, "secret") {
				t.Error("git's words are in the footer")
			}
		})
	}
}

// ---- cost ----

// A stage is one command of 3 processes (the repository check, the listing of the configuration, the command), and the
// view reads the status again, the status alone.
func TestWhatAStageCostsInProcesses(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	var ran []int
	old := stageRun
	stageRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		ran = append(ran, res.Processes)
		return res, err
	}
	t.Cleanup(func() { stageRun = old })
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt"))
	f.key(keymap.Space)
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("nothing started: %q", text)
	}

	// the Cmd of the write: the check (the reads of the audit, the lock, the status and HEAD, and the one of Git LFS that
	// the gate of a stage needs) and the command; then, apart, what the view reads when the result reaches it
	// a repository that declares no program of the lfs filter is not scanned for it (stage_cost_test.go)
	skipIfTheMachineDeclaresLFS(t, r)
	res, checked := checkReads(t, f)
	for _, sub := range checked {
		if sub == "ls-files" || sub == "check-attr" {
			t.Errorf("the check of a stage scanned the tracked paths (%q): %q", sub, checked)
		}
	}
	var events []gitreadEvent
	stop := observeReads(&events)
	f.m = f.g.settle(f.m, res)
	stop()
	if !slices.Equal(ran, []int{3}) {
		t.Errorf("the stage started %v process(es), want one command of 3", ran)
	}
	var reread []string
	for _, e := range events {
		if e.Done {
			reread = append(reread, fmt.Sprintf("%s:%d", e.Sub, e.Processes))
		}
	}
	if !slices.Equal(reread, []string{"status:3"}) {
		t.Errorf("the view read %q after the result, want the status alone (3 processes)", reread)
	}
}

// Review point 2: "stage all" says it too. Two files with LF line ends and one that is already CRLF, under
// core.autocrlf=true: git warns for the first two only, and the footer counts them at Warn without naming any.
func TestTheCRLFWarningIsSaidForAStagedLotToo(t *testing.T) {
	r := repoWith(t, "keep.txt")
	r.SetConfig("core.autocrlf", "true")
	r.WriteFile("lf-one.txt", "one\ntwo\n")
	r.WriteFile("lf-two.txt", "one\ntwo\n")
	r.WriteFile("clean.txt", "one\r\ntwo\r\n")
	f := newFlow(t, allRowAt(t, openedWritable(t, r.Root)))
	f.key(keymap.Space, "left", "enter")
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("nothing started: %q", text)
	}
	res := f.result()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	want := "Staged 3 files — git will convert line endings in 2 of them"
	if f.g.footer != want || f.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, want)
	}
	for _, name := range []string{"lf-one", "lf-two", "clean"} {
		if strings.Contains(f.g.footer, name) {
			t.Errorf("the footer names %q: %q", name, f.g.footer)
		}
	}
}

// Review point 4: the audit reports the first refused setting it lists, and a `smudge` written before the `clean` of the
// same driver used to hide it, so the sentence of the story was never said. Any refused setting of a driver's clean or
// process program, wherever it sits in the listing, sharpens it.
func TestACleanFilterListedAfterASmudgeStillSharpensTheSentence(t *testing.T) {
	for _, program := range []string{"clean", "process"} {
		t.Run(program, func(t *testing.T) {
			prog := gitrepo.NewSentinel(t)
			r := gitrepo.New(t)
			r.CommitFile(".gitattributes", "routed.txt filter=up\n", "route a file to a filter")
			r.SetConfig("filter.up.smudge", prog.Script()) // listed first
			r.SetConfig("filter.up.required", "true")
			r.SetConfig("filter.up."+program, prog.Script())
			r.WriteFile("routed.txt", "routed\n")
			f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed.txt"))
			f.key(keymap.Space)
			res := f.result()
			if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeStageCleanFilter || res.Refusal.Text != storyCleanFilter {
				t.Fatalf("outcome %v, refusal %+v, want the story sentence", res.Outcome, res.Refusal)
			}
			prog.NoSentinel(t)
		})
	}
	t.Run("a smudge alone keeps the sentence of the audit", func(t *testing.T) {
		prog := gitrepo.NewSentinel(t)
		r := gitrepo.New(t)
		r.CommitFile(".gitattributes", "routed.txt filter=up\n", "route a file to a filter")
		r.SetConfig("filter.up.smudge", prog.Script())
		r.WriteFile("routed.txt", "routed\n")
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "routed.txt"))
		f.key(keymap.Space)
		res := f.result()
		if res.Refusal.Code != gitgraph.CodeAuditRefused {
			t.Errorf("refusal %+v, want the audit's: no program that runs when a file is staged is declared", res.Refusal)
		}
		prog.NoSentinel(t)
	})
}
