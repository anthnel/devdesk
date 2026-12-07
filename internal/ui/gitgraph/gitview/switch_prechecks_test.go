package gitview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26b: what the status cannot say about a switch, said before git is asked: the ignored files the other branch
// tracks, the submodules, and the filter drivers the attributes of the branch put in play. The decisions are held on
// real repositories and, for the parts that depend on the machine (git-lfs, the drivers it declares), on a reader
// that answers what the test says.

const (
	sentenceIgnored  = "Ignored files would be overwritten by switching to feat: "
	sentenceFilter   = "Switching to feat would run a filter program of this machine on its files: switch in a terminal"
	sentenceNoLFS    = "Git LFS is not installed: some files would not be restored correctly"
	sentenceLFSConf  = "Switching to feat changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal"
	userDeclaresCat  = "[filter \"crypt\"]\n\tclean = cat\n\tsmudge = cat\n"
	gitattributesLFS = "*.bin filter=lfs diff=lfs merge=lfs -text\n"
)

// featWith makes the branch feat from main with the files given, each at its content, in a second work tree so that
// the work tree under test is not touched.
func featWith(t *testing.T, r *gitrepo.Repo, files map[string]string) {
	t.Helper()
	worktreeBranch(t, r, "feat", func(dir string) {
		for name, content := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			mustRun(t, os.MkdirAll(filepath.Dir(path), 0o755))
			mustRun(t, os.WriteFile(path, []byte(content), 0o644))
		}
	})
}

// refusedBeforeGit asserts the switch was refused with the sentence, git was never started, nothing was opened and
// the repository is as it was (every byte of the work tree, the index, HEAD).
func refusedBeforeGit(t *testing.T, s switched, runs interface{ Load() int32 }, sentence string, r *gitrepo.Repo, before string) {
	t.Helper()
	footer := s.after
	if s.f != nil {
		_, res := s.finish(t)
		if res.Outcome != OutcomeRefused {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		footer = s.g.footer
	}
	if !strings.HasPrefix(footer, sentence) {
		t.Fatalf("footer %q, want %q", footer, sentence)
	}
	if runs.Load() != 0 || s.m.switchConfirm != nil {
		t.Errorf("git was started (%d) or a question opened", runs.Load())
	}
	if after := snapshot(t, r); after != before {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
	}
}

// An ignored file at a path the other branch tracks is never replaced, and the view says so before git is asked:
// the same path, a file where an ignored directory is, a directory where an ignored file is, a file inside a folder
// whose files are all ignored (the folder is one entry of the listing, read again narrowly), and a deep one. For a
// clean tree and for one with a change that is no concern of the branch.
func TestAnIgnoredFileTheTargetTracksIsRefusedBeforeGitAndStaysIntact(t *testing.T) {
	for name, tc := range map[string]struct {
		exclude  string
		ignored  map[string]string // what the work tree holds that is ignored
		target   map[string]string // what the branch adds
		sentence string
	}{
		"the same file":                {"ign\n", map[string]string{"ign": "mine\n"}, map[string]string{"ign": "theirs\n"}, "ign"},
		"a file where a folder is":     {"E/\n", map[string]string{"E/y": "mine\n"}, map[string]string{"E": "theirs\n"}, "E/"},
		"a folder where a file is":     {"i5\n", map[string]string{"i5": "mine\n"}, map[string]string{"i5/x": "theirs\n"}, "i5"},
		"a file in an ignored folder":  {"D/\n", map[string]string{"D/x": "mine\n", "D/y": "mine too\n"}, map[string]string{"D/x": "theirs\n"}, "D/x"},
		"a deep file in a folder":      {"b/\n", map[string]string{"b/c/o.bin": "mine\n"}, map[string]string{"b/c/o.bin": "theirs\n"}, "b/c/o.bin"},
		"a pattern that matches a dir": {"*.log\n", map[string]string{"x.log/a": "mine\n"}, map[string]string{"x.log": "theirs\n"}, "x.log/"},
	} {
		for _, dirty := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "/clean tree", true: "/tree with changes"}[dirty], func(t *testing.T) {
				r := gitrepo.New(t)
				featWith(t, r, tc.target)
				r.WriteFile(".git/info/exclude", tc.exclude)
				for p, c := range tc.ignored {
					r.WriteFile(p, c)
				}
				if dirty {
					r.WriteFile("scratch.txt", "an unrelated change\n")
				}
				before := snapshot(t, r)
				runs := countSwitches(t)
				s := pressEnterOn(t, openedWritable(t, r.Root), "feat")
				refusedBeforeGit(t, s, runs, sentenceIgnored+tc.sentence, r, before)
				for p, c := range tc.ignored {
					if got := read(t, r, p); got != c {
						t.Errorf("%s = %q, want %q", p, got, c)
					}
				}
			})
		}
	}
}

// An ignored file the branch has no file at is not in the way: the branch adds another file next to it.
func TestAnIgnoredFileTheTargetDoesNotTrackIsLeftAlone(t *testing.T) {
	r := gitrepo.New(t)
	featWith(t, r, map[string]string{"D/x": "theirs\n", "other.log": "tracked on feat, though ignored here\n"})
	r.WriteFile(".git/info/exclude", "D/\n*.log\n")
	r.WriteFile("D/y", "mine\n")
	r.WriteFile("a.log", "mine\n")
	s := pressEnterOn(t, openedWritable(t, r.Root), "feat")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
	}
	if read(t, r, "D/y") != "mine\n" || read(t, r, "a.log") != "mine\n" || read(t, r, "D/x") != "theirs\n" {
		t.Error("an ignored file changed or the branch's file is missing")
	}
}

// A branch that adds nothing asks nothing of the work tree.
func TestNothingIsListedWhenTheTargetAddsNothing(t *testing.T) {
	r := gitrepo.New(t)
	worktreeBranch(t, r, "feat", func(dir string) {
		mustRun(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("# edited\n"), 0o644))
	})
	r.WriteFile(".git/info/exclude", "ign\n")
	r.WriteFile("ign", "mine\n")
	m := openedTweaked(t, r.Root, func(rd *reader) {
		rd.ignoredFiles = func(context.Context, string, []string) (gitread.IgnoredFiles, error) {
			t.Error("the ignored files were listed for a branch that adds no path")
			return gitread.IgnoredFiles{}, nil
		}
	})
	s := pressEnterOn(t, m, "feat")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
}

// The listing is read narrowly, and a cap is never an acceptance: a cut listing with no hit, too many folders to look
// into, and a hit seen before the cap is the truer thing to say.
func TestTheIgnoredFilesAreReadNarrowlyAndACapIsNeverAnAcceptance(t *testing.T) {
	for name, tc := range map[string]struct {
		first, second gitread.IgnoredFiles
		secondAsked   bool
		want          string
	}{
		"nothing ignored":              {gitread.IgnoredFiles{}, gitread.IgnoredFiles{}, false, ""},
		"a hit":                        {gitread.IgnoredFiles{Paths: []string{"D/x"}}, gitread.IgnoredFiles{}, false, sentenceIgnored + "D/x"},
		"a folder with the file in it": {gitread.IgnoredFiles{Paths: []string{"D/"}}, gitread.IgnoredFiles{Paths: []string{"D/x", "D/y"}}, true, sentenceIgnored + "D/x"},
		"a folder without it":          {gitread.IgnoredFiles{Paths: []string{"D/"}}, gitread.IgnoredFiles{Paths: []string{"D/y"}}, true, ""},
		"a cut listing, no hit":        {gitread.IgnoredFiles{Paths: []string{"a"}, Truncated: true}, gitread.IgnoredFiles{}, false, "Too many files to check before switching to feat: switch in a terminal"},
		"a cut listing, a hit":         {gitread.IgnoredFiles{Paths: []string{"D/x"}, Truncated: true}, gitread.IgnoredFiles{}, false, sentenceIgnored + "D/x"},
		"a cut second listing, no hit": {gitread.IgnoredFiles{Paths: []string{"D/"}}, gitread.IgnoredFiles{Paths: []string{"D/y"}, Truncated: true}, true, "Too many files to check before switching to feat: switch in a terminal"},
		"a cut second listing, a hit":  {gitread.IgnoredFiles{Paths: []string{"D/"}}, gitread.IgnoredFiles{Paths: []string{"D/x"}, Truncated: true}, true, sentenceIgnored + "D/x"},
	} {
		t.Run(name, func(t *testing.T) {
			var calls [][]string
			rd := reader{
				changedPaths: func(context.Context, string, string, string) (gitread.ChangedSet, error) {
					return gitread.ChangedSet{Paths: []string{"D/x"}, Added: []string{"D/x"}}, nil
				},
				holdsFiles:    func(string, string) (bool, error) { return false, nil },
				filterDrivers: func(context.Context, string) ([]string, error) { return nil, nil },
				ignoredFiles: func(_ context.Context, _ string, under []string) (gitread.IgnoredFiles, error) {
					calls = append(calls, under)
					if under == nil {
						return tc.first, nil
					}
					return tc.second, nil
				},
			}
			got, err := inspectSwitch(t.Context(), rd, "/r", "feat", "from", "to", gitgraph.LFSTool{})
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == "" && got.refusal != nil:
				t.Errorf("refused: %q", got.refusal.Text)
			case tc.want != "" && (got.refusal == nil || got.refusal.Text != tc.want):
				t.Errorf("refusal = %+v, want %q", got.refusal, tc.want)
			}
			if asked := len(calls) == 2; asked != tc.secondAsked || (asked && (len(calls[1]) != 1 || calls[1][0] != "D")) {
				t.Errorf("the listings asked for: %q", calls)
			}
		})
	}

	t.Run("more folders than one read may take", func(t *testing.T) {
		var dirs, adds []string
		for i := 0; i <= gitread.MaxIgnoredUnder; i++ {
			d := "d" + strings.Repeat("x", i)
			dirs, adds = append(dirs, d+"/"), append(adds, d+"/f")
		}
		rd := reader{
			changedPaths: func(context.Context, string, string, string) (gitread.ChangedSet, error) {
				return gitread.ChangedSet{Paths: adds, Added: adds}, nil
			},
			holdsFiles:    func(string, string) (bool, error) { return false, nil },
			filterDrivers: func(context.Context, string) ([]string, error) { return nil, nil },
			ignoredFiles: func(_ context.Context, _ string, under []string) (gitread.IgnoredFiles, error) {
				if under != nil {
					t.Error("a second listing was asked for with too many folders")
				}
				return gitread.IgnoredFiles{Paths: dirs}, nil
			},
		}
		got, err := inspectSwitch(t.Context(), rd, "/r", "feat", "from", "to", gitgraph.LFSTool{})
		if err != nil || got.refusal == nil || got.refusal.Code != gitgraph.CodeSwitchUnchecked {
			t.Errorf("%+v, %v", got.refusal, err)
		}
	})
}

// From an unborn HEAD every path of the branch is added: an ignored file the branch tracks is found there too.
func TestASwitchFromAnUnbornBranchChecksTheIgnoredFilesToo(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "feat")
	r.Git("checkout", "-q", "--orphan", "fresh")
	r.Git("rm", "-q", "-r", "-f", ".")
	r.WriteFile(".git/info/exclude", "README.md\n")
	r.WriteFile("README.md", "mine\n")
	before := snapshot(t, r)
	runs := countSwitches(t)
	s := pressEnterOn(t, openedWritable(t, r.Root), "feat")
	refusedBeforeGit(t, s, runs, sentenceIgnored+"README.md", r, before)
}

// ---- submodules

// A submodule left on the old commit by a switch (the recursion is off on the command line, whatever the user's
// configuration asks) shows as a modified pointer in the status, with nothing lost; the control is the same switch
// by raw git with the setting on, which moves the submodule.
func TestASubmoduleLeftOnTheOldCommitShowsAsAModifiedPointerAndRecursionIsIgnored(t *testing.T) {
	r, newer, older := subRepo(t)
	sub := r.Submodules["libs/sub"]
	sub.WriteFile("scratch.txt", "work in the submodule\n") // untracked: lives through the switch
	userFile(t, userAsksRecursion)
	m := openedWritable(t, r.Root)
	userFile(t, userAsksRecursion) // openedWritable isolates the home again

	r.Git("-c", "submodule.recurse=true", "switch", "-q", "old")
	if got := sub.Head(); got != older {
		t.Fatalf("the control did not move the submodule: %s, want %s", got, older)
	}
	r.Git("-c", "submodule.recurse=true", "switch", "-q", "main")
	m = drive(t, m, m.startRead())
	m = withTools(t, m, &scan.Report{GitAvailable: true})

	s := pressEnterOn(t, m, "old")
	m, res := s.finish(t)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
	}
	if want := sentenceSubmodules + " — Switched to old"; s.g.footer != want {
		t.Errorf("footer %q, want %q", s.g.footer, want)
	}
	if got := sub.Head(); got != newer {
		t.Errorf("the submodule moved to %s, it was to stay at %s", got, newer)
	}
	if got := read(t, sub, "scratch.txt"); got != "work in the submodule\n" {
		t.Errorf("the work in the submodule changed: %q", got)
	}
	m = onLevel(t, m, keymap.GitChanges)
	rows := m.changes.Items()
	if len(rows) != 1 || rows[0].File.Path != "libs/sub" || rows[0].what != "submodule: pointer modified" || rows[0].Area != areaUnstaged {
		t.Fatalf("the status shows %+v, want the pointer of libs/sub modified", rows)
	}
}

// Narrowing the refusal of a submodule the branch replaces was looked at and not done: a submodule that is clean and
// populated is refused as one with work in it, since proving it clean would mean a status inside a second repository
// (its nested submodules, its ignored files, the history of an embedded git directory), and nothing of it is read.
func TestACleanButPopulatedSubmoduleTheBranchReplacesIsStillRefused(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	worktreeBranch(t, r, "feat", func(dir string) {
		r.Git("-C", dir, "rm", "-q", "-f", "libs/sub")
		mustRun(t, os.WriteFile(filepath.Join(dir, "libs", "sub"), []byte("a file now\n"), 0o644))
	})
	before := snapshot(t, r) + snapshot(t, r.Submodules["libs/sub"])
	runs := countSwitches(t)
	s := pressEnterOn(t, openedWritable(t, r.Root), "feat")
	footer := s.after
	if s.f != nil {
		_, _ = s.finish(t)
		footer = s.g.footer
	}
	if want := "Switching to feat would delete the files of a submodule: libs/sub — switch in a terminal"; !strings.HasPrefix(footer, want) {
		t.Fatalf("footer %q, want %q", footer, want)
	}
	if runs.Load() != 0 {
		t.Error("git was started")
	}
	if after := snapshot(t, r) + snapshot(t, r.Submodules["libs/sub"]); after != before {
		t.Error("the repository changed")
	}
}

// ---- filter drivers and Git LFS

// fakeFilters is a reader of the decision on the drivers alone: the paths the branches differ on, the drivers the
// machine declares and the answer about the attributes of the branch, whatever the machine.
func fakeFilters(declared []string, paths []string, answer func() (gitread.TargetFilters, error)) reader {
	return reader{
		changedPaths: func(context.Context, string, string, string) (gitread.ChangedSet, error) {
			return gitread.ChangedSet{Paths: paths, Added: paths}, nil
		},
		holdsFiles: func(string, string) (bool, error) { return false, nil },
		ignoredFiles: func(context.Context, string, []string) (gitread.IgnoredFiles, error) {
			return gitread.IgnoredFiles{}, nil
		},
		filterDrivers: func(context.Context, string) ([]string, error) { return declared, nil },
		targetFilters: func(context.Context, string, string, []string) (gitread.TargetFilters, error) { return answer() },
	}
}

func routed(drivers ...string) func() (gitread.TargetFilters, error) {
	return func() (gitread.TargetFilters, error) { return gitread.TargetFilters{Drivers: drivers}, nil }
}

func TestTheDecisionOnTheDriversOfTheTargetDoesNotDependOnTheMachine(t *testing.T) {
	tool := func(installed bool) gitgraph.LFSTool { return gitgraph.LFSTool{Known: true, Installed: installed} }
	for name, tc := range map[string]struct {
		rd      reader
		tool    gitgraph.LFSTool
		want    string // the refusal, "" for none
		notices int
	}{
		"nothing declared asks nothing": {fakeFilters(nil, []string{"a.bin"}, func() (gitread.TargetFilters, error) {
			t.Error("the attributes were read where no driver is declared")
			return gitread.TargetFilters{}, nil
		}), tool(false), "", 0},
		"lfs routed, git-lfs there":    {fakeFilters([]string{"lfs"}, []string{"a.bin"}, routed("lfs")), tool(true), "", 1},
		"lfs routed, no git-lfs":       {fakeFilters([]string{"lfs"}, []string{"a.bin"}, routed("lfs")), tool(false), sentenceNoLFS, 0},
		"lfs declared, nothing routed": {fakeFilters([]string{"lfs"}, []string{".gitattributes"}, routed()), tool(false), "", 0},
		"another driver routed":        {fakeFilters([]string{"crypt"}, []string{"a.enc"}, routed("crypt")), tool(true), sentenceFilter, 0},
		"another driver, not declared": {fakeFilters([]string{"lfs"}, []string{"a.enc"}, routed("crypt")), tool(true), "", 0},
		"the server changes under lfs": {fakeFilters([]string{"lfs"}, []string{"a.bin", ".lfsconfig"}, routed("lfs")), tool(true), sentenceLFSConf, 0},
		"the server changes, no lfs":   {fakeFilters([]string{"lfs"}, []string{"a.txt", "sub/.lfsconfig"}, routed()), tool(true), "", 0},
		"a git that cannot read them, attributes changed": {fakeFilters([]string{"lfs"}, []string{"sub/.gitattributes", "a.go"}, func() (gitread.TargetFilters, error) {
			return gitread.TargetFilters{}, gitexec.ErrUnsupportedByGit{Form: "check-attr --source"}
		}), tool(true), sentenceLFSConf, 0},
		"a git that cannot read them, nothing changed": {fakeFilters([]string{"lfs"}, []string{"a.go"}, func() (gitread.TargetFilters, error) {
			return gitread.TargetFilters{}, gitexec.ErrUnsupportedByGit{Form: "check-attr --source"}
		}), tool(true), "", 0},
		"an answer that was cut, attributes changed": {fakeFilters([]string{"lfs"}, []string{".gitattributes"}, func() (gitread.TargetFilters, error) {
			return gitread.TargetFilters{Truncated: true}, nil
		}), tool(true), sentenceLFSConf, 0},
		"the detection has not answered": {fakeFilters([]string{"lfs"}, []string{"a.bin"}, routed("lfs")), gitgraph.LFSTool{}, "Could not check the repository before changing it — check logs", 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := inspectSwitch(t.Context(), tc.rd, "/r", "feat", "from", "to", tc.tool)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == "" && got.refusal != nil:
				t.Errorf("refused: %q", got.refusal.Text)
			case tc.want != "" && (got.refusal == nil || got.refusal.Text != tc.want):
				t.Errorf("refusal = %+v, want %q", got.refusal, tc.want)
			}
			if len(got.notices) != tc.notices || (tc.notices == 1 && got.notices[0].Code != gitgraph.CodeLFSMayDownload) {
				t.Errorf("notices = %+v, want %d", got.notices, tc.notices)
			}
		})
	}
	t.Run("a read that fails is not a verdict", func(t *testing.T) {
		boom := errors.New("boom")
		rd := fakeFilters([]string{"lfs"}, []string{"a.bin"}, func() (gitread.TargetFilters, error) { return gitread.TargetFilters{}, boom })
		if _, err := inspectSwitch(t.Context(), rd, "/r", "feat", "from", "to", gitgraph.LFSTool{Known: true, Installed: true}); !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a branch that writes no path asks nothing of the attributes", func(t *testing.T) {
		rd := fakeFilters([]string{"lfs"}, nil, func() (gitread.TargetFilters, error) {
			t.Error("the attributes were read for no path")
			return gitread.TargetFilters{}, nil
		})
		if got, err := inspectSwitch(t.Context(), rd, "/r", "feat", "from", "to", gitgraph.LFSTool{}); err != nil || got.refusal != nil {
			t.Errorf("%+v, %v", got.refusal, err)
		}
	})
}

// The paths a branch removes are not written, so they are not asked about.
func TestThePathsASwitchRemovesAreNotAskedAbout(t *testing.T) {
	var asked []string
	rd := fakeFilters([]string{"lfs"}, nil, nil)
	rd.changedPaths = func(context.Context, string, string, string) (gitread.ChangedSet, error) {
		return gitread.ChangedSet{Paths: []string{"gone.bin", "kept.bin", "new.bin"}, Added: []string{"new.bin"}, Removed: []string{"gone.bin"}}, nil
	}
	rd.targetFilters = func(_ context.Context, _, _ string, paths []string) (gitread.TargetFilters, error) {
		asked = paths
		return gitread.TargetFilters{}, nil
	}
	if _, err := inspectSwitch(t.Context(), rd, "/r", "feat", "from", "to", gitgraph.LFSTool{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "kept.bin,new.bin" {
		t.Errorf("asked about %q", asked)
	}
}

func requireTargetAttributes(t *testing.T) {
	t.Helper()
	r := gitrepo.New(t)
	if _, err := gitread.ReadTargetFilters(t.Context(), r.Root, r.Head(), []string{"x"}); err != nil {
		if _, _, ok := gitread.NeedsNewerGit(err); ok {
			t.Skip("absent before git 2.40: the attributes of a commit cannot be read, the decision of the old git is held by the pure tests")
		}
	}
}

func lfsMachine(installed bool) *scan.Report {
	return &scan.Report{GitAvailable: true, GitLFSAvailable: installed}
}

// A branch that adds the attributes that route a file to Git LFS and the file, on a machine that has the driver but
// no git-lfs: refused before git is asked. The attributes alone are no reason (no file they route is written).
func TestABranchThatRoutesAFileToLFSIsRefusedWithoutGitLFS(t *testing.T) {
	requireTargetAttributes(t)
	build := func(t *testing.T, files map[string]string) (*gitrepo.Repo, Model) {
		r := gitrepo.New(t)
		featWith(t, r, files)
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		return r, withTools(t, m, lfsMachine(false))
	}
	t.Run("the attributes and a file they route", func(t *testing.T) {
		r, m := build(t, map[string]string{".gitattributes": gitattributesLFS, "big.bin": "a pointer\n"})
		before := snapshot(t, r)
		runs := countSwitches(t)
		refusedBeforeGit(t, pressEnterOn(t, m, "feat"), runs, sentenceNoLFS, r, before)
	})
	t.Run("the attributes of the branch alone", func(t *testing.T) {
		_, m := build(t, map[string]string{".gitattributes": gitattributesLFS})
		s := pressEnterOn(t, m, "feat")
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
		}
	})
	t.Run("a file routed by attributes the current branch already has", func(t *testing.T) {
		// main carries the rule but no file that uses it, so the files of main do not say LFS is in use; the branch
		// adds one, and the attributes of the branch are what decide
		r := gitrepo.New(t)
		r.CommitFile(".gitattributes", gitattributesLFS, "the rule, with no file")
		featWith(t, r, map[string]string{"big.bin": "a pointer\n"})
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, lfsMachine(false))
		before := snapshot(t, r)
		runs := countSwitches(t)
		refusedBeforeGit(t, pressEnterOn(t, m, "feat"), runs, sentenceNoLFS, r, before)
	})
	t.Run("where the filter is not declared", func(t *testing.T) {
		r := gitrepo.New(t)
		featWith(t, r, map[string]string{".gitattributes": gitattributesLFS, "big.bin": "a pointer\n"})
		m := openedWritable(t, r.Root)
		skipIfTheMachineDeclaresLFS(t, r)
		s := pressEnterOn(t, withTools(t, m, lfsMachine(false)), "feat")
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
		}
	})
}

// With git-lfs installed the result says the switch may have downloaded files; for a tree with changes the
// confirmation says it too, before.
func TestABranchThatRoutesAFileToLFSAnnouncesADownloadWhereGitLFSIsThere(t *testing.T) {
	requireTargetAttributes(t)
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r) // the driver of the test is `cat`: git-lfs must not be asked to run
	featWith(t, r, map[string]string{".gitattributes": gitattributesLFS, "big.bin": "content\n"})
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, lfsMachine(true))
	s := pressEnterOn(t, m, "feat")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	if want := sentenceDownload + " — Switched to feat"; s.g.footer != want || s.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q", s.g.footer, s.g.level, want)
	}
	if read(t, r, "big.bin") != "content\n" {
		t.Error("the file is not as the branch has it")
	}

	t.Run("with changes that go along", func(t *testing.T) {
		r := gitrepo.New(t)
		featWith(t, r, map[string]string{".gitattributes": gitattributesLFS, "big.bin": "content\n"})
		r.WriteFile("scratch.txt", "mine\n")
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresTheLFS)
		m = withTools(t, m, lfsMachine(true))
		s := pressEnterOn(t, m, "feat")
		if s.modal == "" || !strings.Contains(s.modal, sentenceDownload+".") {
			t.Fatalf("the confirmation does not announce the download (footer %q):\n%s", s.after, s.modal)
		}
		s = s.confirm(t)
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
		}
		if want := sentenceDownload + " — Switched to feat"; s.g.footer != want {
			t.Errorf("footer %q, want %q", s.g.footer, want)
		}
	})
}

// A driver other than lfs the machine declares, which the attributes of the branch route a file to, is refused; where
// the machine declares none the branch switches.
func TestABranchThatRoutesAFileToAnotherDriverIsRefused(t *testing.T) {
	requireTargetAttributes(t)
	files := map[string]string{".gitattributes": "*.enc filter=crypt\n", "secret.enc": "x\n"}
	t.Run("declared", func(t *testing.T) {
		r := gitrepo.New(t)
		featWith(t, r, files)
		m := openedWritable(t, r.Root)
		userFile(t, userDeclaresCat)
		before := snapshot(t, r)
		runs := countSwitches(t)
		refusedBeforeGit(t, pressEnterOn(t, m, "feat"), runs, sentenceFilter, r, before)
	})
	t.Run("not declared", func(t *testing.T) {
		r := gitrepo.New(t)
		featWith(t, r, files)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "feat")
		if _, res := s.finish(t); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
		}
	})
}

// A branch that changes the server Git LFS talks to and routes a file to it is refused, whatever git-lfs there is.
func TestABranchThatChangesTheLFSServerIsRefused(t *testing.T) {
	requireTargetAttributes(t)
	r := gitrepo.New(t)
	featWith(t, r, map[string]string{".gitattributes": gitattributesLFS, "big.bin": "x\n", ".lfsconfig": "[lfs]\n\turl = https://lfs.example.invalid/x\n"})
	m := openedWritable(t, r.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, lfsMachine(true))
	before := snapshot(t, r)
	runs := countSwitches(t)
	refusedBeforeGit(t, pressEnterOn(t, m, "feat"), runs, sentenceLFSConf, r, before)
}

// An index.lock held, or a repository that changed under the key, is the check before a write's business, and
// nothing of the work tree is touched by it.
func TestAnIndexLockOrAChangedStateIsTheChecksBusinessAndChangesNothing(t *testing.T) {
	r := gitrepo.New(t)
	featWith(t, r, map[string]string{"added.txt": "x\n"})
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "feat")
	before := snapshot(t, r)
	r.WriteFile(".git/index.lock", "")
	runs := countSwitches(t)
	m2, cmd := press(t, m, "enter")
	g := newRig(t)
	m2, f, _ := g.deliver(m2, cmd)
	if f == nil {
		t.Fatalf("the write did not start: %q", footerNow(m2))
	}
	_, res := f.finish(m2)
	if res.Outcome == OutcomeDone {
		t.Fatalf("a switch was made with the index locked")
	}
	if !strings.Contains(g.footer, "Another git process is running in this repository (index.lock)") {
		t.Errorf("footer %q", g.footer)
	}
	if runs.Load() != 0 {
		t.Error("git was started")
	}
	_ = os.Remove(r.Path(".git/index.lock"))
	if after := snapshot(t, r); after != before {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
	}

	// a state that changed between the display and the key: the check refuses and reads it again
	r2 := gitrepo.New(t)
	featWith(t, r2, map[string]string{"added.txt": "x\n"})
	m3 := onBranches(t, openedWritable(t, r2.Root), "feat")
	r2.WriteFile("late.txt", "appeared after the display\n")
	m3, cmd = press(t, m3, "enter")
	g = newRig(t)
	m3, f, _ = g.deliver(m3, cmd)
	if f == nil {
		t.Fatalf("the write did not start: %q", footerNow(m3))
	}
	_, res = f.finish(m3)
	if res.Outcome != OutcomeRefused || g.footer != "Repository changed since it was displayed — refreshed, try again" {
		t.Errorf("outcome %v, footer %q", res.Outcome, g.footer)
	}
	if head(r2) != "refs/heads/main" {
		t.Errorf("HEAD moved to %s", head(r2))
	}
}

// What a clean tree costs: the paths of the switch are one `diff-tree` with no listing of the configuration, and
// the attributes are asked about only where a driver is declared.
func TestACleanSwitchStartsNoProcessItDoesNotNeed(t *testing.T) {
	r := gitrepo.New(t)
	skipIfTheMachineDeclaresLFS(t, r)
	featWith(t, r, map[string]string{"added.txt": "x\n"})
	m := openedWritable(t, r.Root)
	var subs []string
	m.reads.filterDrivers = func(ctx context.Context, repo string) ([]string, error) {
		subs = append(subs, "config")
		return gitread.ReadFilterDrivers(ctx, repo)
	}
	m.reads.targetFilters = func(context.Context, string, string, []string) (gitread.TargetFilters, error) {
		t.Error("the attributes were read where no driver is declared")
		return gitread.TargetFilters{}, nil
	}
	s := pressEnterOn(t, m, "feat")
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	if len(subs) == 0 {
		t.Error("the drivers were never asked")
	}
}
