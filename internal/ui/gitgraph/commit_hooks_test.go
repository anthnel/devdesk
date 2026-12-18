package gitgraph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33a (DEVDESK-935, D243), step 6: what the view says when a commit RUNS the hooks of the repository. All of it is pure
// (no process, no view): the view copies facts and shows what these functions return. The answers of the user to the
// questions of the plan (Q1 a, Q2 b, Q3 a, Q4 a, Q5 a, Q6 a, Q7 a, Q8 a, Q9 a, Q10 a) are what these tests hold, **corrected by
// the measurement** (docs/measurements/2026-12-12-commit-hooks.md, which wins over the plan where they differ):
//
//   - `reference-transaction` runs several times (five on git 2.47.3: `prepared`, `committed`, `aborted`, ...): the hook that
//     failed is the run whose code is not 0, never "the first of that name"; its failure ends the commit with git exit 128
//     (`fatal: ref updates aborted by hook`), not 1, so the verdict never reads the exit code of git to blame a hook;
//   - a failure of `post-index-change` is ignored by git (exit 0, commit made): said like one of `post-commit`, the commit is
//     made, at Warn. When the commit is not made, a `post-index-change` that failed is NOT the hook to blame (git ignored
//     it): the blamed one is the next run whose code is not 0;
//   - a hook whose interpreter is missing has the trace2 code -1: the sentence never says "exit -1";
//   - a hook can erase its own `child_start`: a non-zero `child_exit` with no known name (HookRun.Name "") says
//     `A commit hook failed`, never a guessed name; `configured` (a hook of the configuration, whose name no list holds) and a
//     name outside the closed list of gitexec.CommitHookNames say the same: a name from the trace is shown only when it is one
//     of the six;
//   - code 143 is both `exit 143` and a SIGTERM in trace2: "stopped by signal N" only when the line git printed,
//     `error: <path> died of signal N`, confirms it (the base name of the path is the hook, N is the code minus 128);
//   - a hook that is not executable has no trace2 event: SkippedHooks reads the two `hint:` lines git prints, and with
//     `advice.ignoredHook=false` nothing is printed, so only the announcement made before the commit (HooksLine) knows;
//   - the whole output of a hook is on the standard error of git (JudgeCommitRun reads Stderr for the `died of signal` line only).
//
// THE COMMIT IS "MADE" ONLY WHEN HEAD ADVANCED AND ITS FIRST PARENT IS HeadBefore (none when HeadBefore is empty: a branch with
// no commit). Never by the trace and never by the exit code of git: a trace is a datum a hook can forge.
//
// The contract, for the code to be written against (internal/ui/gitgraph/commit_hooks.go, refusal.go, actions.go; the
// skeleton that exists declares every type and function below with a null value):
//
//	func HooksLine(h gitread.CommitHooks) []string
//	    The lines of the field, in this order (Q5 a, Q6 a), none when there is nothing to say:
//	    1. `This repository's hooks will run: pre-commit, commit-msg`: the executable file hooks in the order git starts them
//	       (post-index-change, pre-commit, prepare-commit-msg, commit-msg, reference-transaction, post-commit). The line is at
//	       most 72 cells: names are added greedily while `<names so far> and <N left> more` still fits, and the whole list is
//	       written when the whole line fits; at least one name is always there (a full list of six reads `... post-index-change
//	       and 5 more`: the names are a prefix of the list, ` and N more` never has an ellipsis);
//	    2. `Your configured hooks will run: lint` (Configured > 0): FirstConfigured through Printable and cut at 24 cells with
//	       `…`, then ` and N more` for the others (`lint and 2 more`);
//	    3. one line per NotExecutable hook, in the order of the list: `pre-commit is not executable: git will skip it` (Info).
//
//	type CommitEnd; EndedClean, EndedExit, EndedTimeout, EndedSignal, EndedCancel
//	    how the command ended: 0, an exit code (git's own, ExitCode), the time limit, git killed by a signal, a cancellation
//	type CommitRunFacts struct {
//		End CommitEnd; ExitCode int
//		HeadBefore, HeadAfter, ParentOfAfter string // full hashes; HeadBefore "" is a branch with no commit
//		HeadRead bool                               // HeadAfter and ParentOfAfter were read (a failed read is false)
//		Place CommitPlace                            // the words of the sentence `Committed ...`
//		Stderr string                                // git's standard error, hook output included, raw
//		GitRefusal Refusal                            // a refusal the view read from git's own lines (nothing staged, identity,
//		                                              // unmerged); the zero Refusal when there is none. The lock is the view's,
//		                                              // read before the verdict
//		HookRuns []gitexec.HookRun                    // gitexec.Result.Hooks
//		Announced bool                                // the field named at least one hook (the extra reads were made)
//		IndexBefore, IndexAfter gitread.IndexDigest   // ls-files --stage digests; zero (not Complete) when not read
//		Touched int; TouchedKnown bool                // HookTouched
//		AddedToCommit int; AddedKnown bool            // files the commit holds that were not staged when the field opened
//		Skipped []string                              // SkippedHooks(Stderr)
//	}
//	type CommitVerdict struct {
//		Made bool
//		Sentence string          // the line of the footer: Committed... or the refusal's text
//		Refusal Refusal          // the main sentence's registry entry; the ZERO Refusal for a plain success
//		Notices []Refusal        // Info: git skipped a hook (one per name, in order), then the hooks added files to the commit
//		Effects []Refusal        // Warn: the staged files changed (not made only), then the work tree files modified
//		Level components.Level   // the level of the main sentence (Info for a plain success)
//	}
//	func JudgeCommitRun(f CommitRunFacts) CommitVerdict
//	    Order of the MAIN sentence:
//	    1. HeadRead and HEAD advanced and the parent is HeadBefore: MADE. `Committed 1a2b3c4 on main` (Committed(HeadAfter[:7],
//	       Place)), Info and the zero Refusal; a run with a code not 0 turns it into `<Committed> — <hook> hook failed (exit 5)`
//	       (committed-hook-failed, Warn, the first such run; a name not in the closed list says `a hook`: ... — a hook hook
//	       is not written, see below); the time limit, with a run that never ended or none known, into `<Committed> — post-commit
//	       hook stopped after 1 minute` / `— a hook stopped after 1 minute` (committed-hook-timeout, Warn);
//	    2. HEAD moved any other way (a parent that is not HeadBefore; a root commit where there was one) or cannot be read:
//	       NOT made; `HEAD moved during the commit — check logs` (commit-head-unexpected, Warn) when it was read, the generic
//	       commit-not-made when it was not;
//	    3. HEAD did not move: GitRefusal (nothing-staged, identity-unset, commit-unmerged) as it is; else the hook that failed
//	       (a run, ended, code not 0, ignoring post-index-change): -1 `X hook could not be started — nothing was committed`
//	       (commit-hook-not-started), 128+N confirmed by git's own `died of signal N` line `X hook was stopped by signal N —
//	       nothing was committed` (commit-hook-signal), any other `X hook failed (exit N) — nothing was committed`
//	       (commit-hook-failed), and with no usable name `A commit hook failed — nothing was committed`
//	       (commit-hook-failed-unknown); else the time limit `Commit hooks ran past 1 minute and were stopped — nothing was
//	       committed` (commit-hooks-timeout); else an exit of git of 1 with hooks announced and no run to blame the unnamed
//	       sentence; else `Commit did not complete — check logs` (commit-not-made).
//	    Every Refusal of the verdict (main, notices, effects) survives Checked, since it crosses a goroutine in a message,
//	    and every sentence fits the 80 cells of the footer whatever the branch (the part with the branch is cut to make room).
//	    Effects and notices are given for every outcome and need Announced (a commit with no hook costs no read and says
//	    nothing more): `The hook changed the staged files — check them before committing again` (commit-hook-index-changed,
//	    only when NOT made and both digests are Complete and differ: a made commit empties the index by itself), `The hook
//	    modified 3 files in the working tree` / `1 file` (commit-hook-modified-files, TouchedKnown and Touched > 0, made or
//	    not), `Git skipped pre-commit: it is not executable` (commit-hook-skipped, Info), `The hooks added 2 files to the
//	    commit` / `1 file` (commit-hook-added-files, Info, only when made, AddedKnown and AddedToCommit > 0).
//
//	func HookTouched(before, after []gitread.StatusFile, stampsBefore, stampsAfter map[string]gitread.PathStamp, complete bool) (n int, known bool)
//	    How many files of the work tree a hook touched, each once. A path counts when it has a work tree side after
//	    (Unstaged() or untracked) that it had not before, or when its stamp in both maps changed (a file deleted by the hook
//	    changes from a present stamp to Missing). A submodule entry and an ignored entry never count. known is `complete`
//	    (the statuses and the stamps were whole); n is only meaningful then.
//
//	func SkippedHooks(stderr string) []string
//	    The hooks git skipped, from the two consecutive lines it prints for each (CRLF read as LF):
//	    `hint: The '<path>' hook was ignored because it's not set as executable.` then
//	    ``hint: You can disable this warning with `git config advice.ignoredHook false`.`` The path is never shown: its base
//	    name is, when it is one of gitexec.CommitHookNames. In the order of appearance, each once.
//
// The registry (refusal.go, ActionRefusals(ActCommit)): `commit-hooks` is gone and `CommitHooksRefusal` with it;
// `commit-hooks-unknown` stays at Warn with the sentence `Cannot tell which hooks a commit would run: commit from a terminal`.
// New codes, all met by the commit alone: commit-hook-failed, commit-hook-signal, commit-hook-not-started,
// commit-hook-failed-unknown, commit-hooks-timeout, committed-hook-failed, committed-hook-timeout, commit-head-unexpected,
// commit-hook-index-changed, commit-hook-modified-files, commit-hook-skipped, commit-hook-added-files. (The plan called
// committed-hook-failed `post-commit-failed`: the same sentence also says a failed post-index-change, so the code is general.)

var (
	hashA = strings.Repeat("a", 40)
	hashB = strings.Repeat("b", 40)
	hashC = strings.Repeat("c", 40)
)

func mainPlace() CommitPlace { return CommitPlace{Branch: "main", Staged: 1} }

// madeFacts is a commit that was made on main: HEAD went from A to B, whose first parent is A.
func madeFacts(mut func(*CommitRunFacts)) CommitRunFacts {
	f := CommitRunFacts{End: EndedClean, HeadBefore: hashA, HeadAfter: hashB, ParentOfAfter: hashA, HeadRead: true, Place: mainPlace(), Announced: true}
	if mut != nil {
		mut(&f)
	}
	return f
}

// notMadeFacts is a commit that failed: HEAD is where it was, git exited 1.
func notMadeFacts(mut func(*CommitRunFacts)) CommitRunFacts {
	f := CommitRunFacts{End: EndedExit, ExitCode: 1, HeadBefore: hashA, HeadAfter: hashA, ParentOfAfter: hashC, HeadRead: true, Place: mainPlace(), Announced: true}
	if mut != nil {
		mut(&f)
	}
	return f
}

func hkRuns(rs ...gitexec.HookRun) []gitexec.HookRun { return rs }

func hkRun(name string, code int) gitexec.HookRun {
	return gitexec.HookRun{Name: name, Code: code, Ended: true}
}

type wantVerdict struct {
	made  bool
	code  Code // "" for a plain success
	text  string
	level components.Level
}

func judged(t *testing.T, f CommitRunFacts, w wantVerdict) CommitVerdict {
	t.Helper()
	v := JudgeCommitRun(f)
	if v.Made != w.made {
		t.Errorf("Made = %v, want %v (verdict %+v)", v.Made, w.made, v)
	}
	if v.Refusal.Code != w.code {
		t.Errorf("code = %q, want %q (verdict %+v)", v.Refusal.Code, w.code, v)
	}
	if v.Sentence != w.text {
		t.Errorf("sentence = %q, want %q", v.Sentence, w.text)
	}
	if v.Level != w.level {
		t.Errorf("level = %v, want %v", v.Level, w.level)
	}
	if w.code != "" {
		if v.Refusal.Text != w.text || v.Refusal.Level != w.level {
			t.Errorf("the refusal is %+v, want text %q at %v", v.Refusal, w.text, w.level)
		}
	}
	checkRefusals(t, v)
	return v
}

// checkRefusals holds what is true of every verdict: each registry entry survives Checked (it crosses a goroutine in a
// message and is rebuilt from the registry), every sentence is one clean line of at most 80 cells.
func checkRefusals(t *testing.T, v CommitVerdict) {
	t.Helper()
	all := append(append([]Refusal{v.Refusal}, v.Notices...), v.Effects...)
	for _, r := range all {
		if r.Code == "" {
			continue
		}
		if again, ok := r.Checked(); !ok || again != r {
			t.Errorf("%s does not survive Checked: %+v, %v", r.Code, again, ok)
		}
		if w := ansi.StringWidth(r.Text); w > 80 {
			t.Errorf("%s is %d cells: %q", r.Code, w, r.Text)
		}
		if strings.ContainsFunc(r.Text, func(c rune) bool { return unicode.IsControl(c) }) {
			t.Errorf("%s holds a control character: %q", r.Code, r.Text)
		}
	}
	if w := ansi.StringWidth(v.Sentence); w > 80 {
		t.Errorf("the sentence is %d cells: %q", w, v.Sentence)
	}
}

func TestJudgeCommitRunSaysWhatHappened(t *testing.T) {
	for name, tc := range map[string]struct {
		f    CommitRunFacts
		want wantVerdict
	}{
		// ---- the commit is made
		"a commit with no hook": {
			madeFacts(func(f *CommitRunFacts) { f.Announced = false }),
			wantVerdict{true, "", "Committed bbbbbbb on main", components.LevelInfo}},
		"a commit whose hooks all passed": {
			madeFacts(func(f *CommitRunFacts) {
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("commit-msg", 0), hkRun("post-commit", 0))
			}),
			wantVerdict{true, "", "Committed bbbbbbb on main", components.LevelInfo}},
		"the first commit of a branch": {
			madeFacts(func(f *CommitRunFacts) {
				f.HeadBefore, f.ParentOfAfter, f.Place = "", "", CommitPlace{Branch: "main", Unborn: true}
			}),
			wantVerdict{true, "", "Committed bbbbbbb — first commit on main", components.LevelInfo}},
		"a commit on a detached HEAD": {
			madeFacts(func(f *CommitRunFacts) { f.Place = CommitPlace{Detached: true} }),
			wantVerdict{true, "", "Committed bbbbbbb on a detached HEAD", components.LevelInfo}},
		"post-commit failed: git exits 0, the commit exists (measured)": {
			madeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("post-commit", 5)) }),
			wantVerdict{true, CodeCommittedHookFailed, "Committed bbbbbbb on main — post-commit hook failed (exit 5)", components.LevelWarning}},
		"post-index-change failed: ignored by git, said like post-commit (measured)": {
			madeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-index-change", 1), hkRun("pre-commit", 0)) }),
			wantVerdict{true, CodeCommittedHookFailed, "Committed bbbbbbb on main — post-index-change hook failed (exit 1)", components.LevelWarning}},
		"the run that failed is named, not the first run of that name": {
			madeFacts(func(f *CommitRunFacts) {
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("reference-transaction", 0), hkRun("reference-transaction", 1), hkRun("reference-transaction", 0), hkRun("post-commit", 0))
			}),
			wantVerdict{true, CodeCommittedHookFailed, "Committed bbbbbbb on main — reference-transaction hook failed (exit 1)", components.LevelWarning}},
		"a forged trace that blames a pre-commit does not unmake a commit HEAD shows": {
			madeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 3)) }),
			wantVerdict{true, CodeCommittedHookFailed, "Committed bbbbbbb on main — pre-commit hook failed (exit 3)", components.LevelWarning}},
		"a hook that stopped being waited for during post-commit": {
			madeFacts(func(f *CommitRunFacts) {
				f.End, f.ExitCode = EndedTimeout, -1
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), gitexec.HookRun{Name: "post-commit"})
			}),
			wantVerdict{true, CodeCommittedHookTimeout, "Committed bbbbbbb on main — post-commit hook stopped after 1 minute", components.LevelWarning}},
		"the limit with no run of known name": {
			madeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedTimeout, -1 }),
			wantVerdict{true, CodeCommittedHookTimeout, "Committed bbbbbbb on main — a hook stopped after 1 minute", components.LevelWarning}},

		// ---- HEAD moved some other way, or cannot be read: never "made"
		"HEAD moved to a commit that is not a child of the old one": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode, f.HeadAfter, f.ParentOfAfter = EndedClean, 0, hashB, hashC }),
			wantVerdict{false, CodeCommitHeadUnexpected, "HEAD moved during the commit — check logs", components.LevelWarning}},
		"a root commit where HEAD had a commit": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode, f.HeadAfter, f.ParentOfAfter = EndedClean, 0, hashB, "" }),
			wantVerdict{false, CodeCommitHeadUnexpected, "HEAD moved during the commit — check logs", components.LevelWarning}},
		"a commit with a parent where the branch had none": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.End, f.ExitCode, f.HeadBefore, f.HeadAfter, f.ParentOfAfter = EndedClean, 0, "", hashB, hashC
			}),
			wantVerdict{false, CodeCommitHeadUnexpected, "HEAD moved during the commit — check logs", components.LevelWarning}},
		"HEAD that cannot be read afterwards is not a commit made": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.End, f.ExitCode, f.HeadAfter, f.ParentOfAfter, f.HeadRead = EndedClean, 0, "", "", false
			}),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"git said 0 and HEAD did not move": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedClean, 0 }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},

		// ---- not made, git said why
		"git refused: nothing staged": {
			notMadeFacts(func(f *CommitRunFacts) { f.GitRefusal = ReasonNothingStaged }),
			wantVerdict{false, CodeNothingStaged, ReasonNothingStaged.Text, components.LevelWarning}},
		"git refused: no identity": {
			notMadeFacts(func(f *CommitRunFacts) { f.GitRefusal = ReasonIdentityUnset }),
			wantVerdict{false, CodeIdentityUnset, ReasonIdentityUnset.Text, components.LevelWarning}},
		"git refused: unmerged files": {
			notMadeFacts(func(f *CommitRunFacts) { f.GitRefusal = ReasonCommitUnmerged }),
			wantVerdict{false, CodeCommitUnmerged, ReasonCommitUnmerged.Text, components.LevelWarning}},
		"what git said wins over a trace": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.GitRefusal, f.HookRuns = ReasonNothingStaged, hkRuns(hkRun("pre-commit", 3))
			}),
			wantVerdict{false, CodeNothingStaged, ReasonNothingStaged.Text, components.LevelWarning}},

		// ---- not made, a hook failed (the code is trace2's, git exits 1 whatever it is)
		"pre-commit exit 3": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-index-change", 0), hkRun("pre-commit", 3)) }),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed", components.LevelError}},
		"commit-msg exit 2": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("prepare-commit-msg", 0), hkRun("commit-msg", 2))
			}),
			wantVerdict{false, CodeCommitHookFailed, "commit-msg hook failed (exit 2) — nothing was committed", components.LevelError}},
		"prepare-commit-msg exit 4, which prints nothing": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("prepare-commit-msg", 4)) }),
			wantVerdict{false, CodeCommitHookFailed, "prepare-commit-msg hook failed (exit 4) — nothing was committed", components.LevelError}},
		"reference-transaction refuses: git exits 128 and the hook runs again with aborted (measured)": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.ExitCode = 128
				f.Stderr = "rt refuses\nfatal: ref updates aborted by hook\n"
				f.HookRuns = hkRuns(hkRun("reference-transaction", 1), hkRun("reference-transaction", 0))
			}),
			wantVerdict{false, CodeCommitHookFailed, "reference-transaction hook failed (exit 1) — nothing was committed", components.LevelError}},
		"a post-index-change that failed is not blamed: git ignored it": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-index-change", 1), hkRun("pre-commit", 3)) }),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed", components.LevelError}},
		"only a post-index-change failed and git exited 1 with hooks announced": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-index-change", 1), hkRun("pre-commit", 0)) }),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},
		"a hook that cannot be started (trace2 code -1)": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "fatal: cannot exec '.git/hooks/pre-commit': No such file or directory\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", -1))
			}),
			wantVerdict{false, CodeCommitHookNotStarted, "pre-commit hook could not be started — nothing was committed", components.LevelError}},
		"a hook ended by SIGTERM, which git confirms": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "error: .git/hooks/pre-commit died of signal 15\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, CodeCommitHookSignal, "pre-commit hook was stopped by signal 15 — nothing was committed", components.LevelError}},
		"the signal line among the output of the hook, in CRLF": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "linting...\r\n3 problems\r\nerror: .git/hooks/pre-commit died of signal 15\r\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, CodeCommitHookSignal, "pre-commit hook was stopped by signal 15 — nothing was committed", components.LevelError}},
		"SIGKILL, with a hooks directory of the user": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "error: /opt/company-hooks/commit-msg died of signal 9\n"
				f.HookRuns = hkRuns(hkRun("commit-msg", 137))
			}),
			wantVerdict{false, CodeCommitHookSignal, "commit-msg hook was stopped by signal 9 — nothing was committed", components.LevelError}},
		"exit 143 with no line of git is an exit, not a signal (the same code in trace2)": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 143)) }),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 143) — nothing was committed", components.LevelError}},
		"a signal line that disagrees with the code is not a confirmation": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "error: .git/hooks/pre-commit died of signal 9\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 143) — nothing was committed", components.LevelError}},
		"a signal line about another hook is not a confirmation": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "error: .git/hooks/commit-msg died of signal 15\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 143) — nothing was committed", components.LevelError}},
		"a signal line that is only part of a longer line is not a confirmation": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "my linter: error: .git/hooks/pre-commit died of signal 15 (not really)\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 143) — nothing was committed", components.LevelError}},

		// ---- not made, a hook failed and the trace does not give its name
		"the hook erased its own start: an exit with no name": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(gitexec.HookRun{Code: 3, Ended: true}) }),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},
		"a hook of the configuration has no name a list holds": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun(gitexec.HookConfigured, 3)) }),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},
		"a name outside the closed list is never shown": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("evil\x1b[2J\u202ehook", 3)) }),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},
		"git exited 1, hooks were announced and there is no trace": {
			notMadeFacts(nil),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},
		"a forged trace that says every hook passed does not make a failure a success": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("commit-msg", 0)) }),
			wantVerdict{false, CodeCommitHookFailedUnnamed, "A commit hook failed — nothing was committed", components.LevelError}},

		// ---- not made, and nothing says a hook did it
		"git exited 1 and no hook was announced": {
			notMadeFacts(func(f *CommitRunFacts) { f.Announced = false }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"git exited 128 with hooks announced and no trace": {
			notMadeFacts(func(f *CommitRunFacts) { f.ExitCode = 128 }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"git was killed": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedSignal, -1 }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"git was cancelled": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedCancel, -1 }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},

		// ---- the time limit
		"the limit ended a pre-commit": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.End, f.ExitCode = EndedTimeout, -1
				f.HookRuns = hkRuns(gitexec.HookRun{Name: "pre-commit"})
			}),
			wantVerdict{false, CodeCommitHooksTimeout, "Commit hooks ran past 1 minute and were stopped — nothing was committed", components.LevelError}},
		"the limit with nothing known of the hooks": {
			notMadeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode, f.Announced = EndedTimeout, -1, false }),
			wantVerdict{false, CodeCommitHooksTimeout, "Commit hooks ran past 1 minute and were stopped — nothing was committed", components.LevelError}},
	} {
		t.Run(name, func(t *testing.T) { judged(t, tc.f, tc.want) })
	}
}

// Whatever the trace says, the commit is made when HEAD says so and only then.
func TestACommitIsMadeOnlyWhenHeadSaysSo(t *testing.T) {
	for name, tc := range map[string]struct {
		f    CommitRunFacts
		made bool
	}{
		"HEAD advanced, parent is the old HEAD":          {madeFacts(nil), true},
		"the same, git exited 1 (a hook of the aborted)": {madeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedExit, 1 }), true},
		"the same, git was killed during post-commit":    {madeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedSignal, -1 }), true},
		"the same, cancelled during post-commit":         {madeFacts(func(f *CommitRunFacts) { f.End, f.ExitCode = EndedCancel, -1 }), true},
		"the first commit":                               {madeFacts(func(f *CommitRunFacts) { f.HeadBefore, f.ParentOfAfter = "", "" }), true},
		"HEAD not moved":                                 {madeFacts(func(f *CommitRunFacts) { f.HeadAfter = hashA }), false},
		"HEAD not read":                                  {madeFacts(func(f *CommitRunFacts) { f.HeadRead = false }), false},
		"another parent":                                 {madeFacts(func(f *CommitRunFacts) { f.ParentOfAfter = hashC }), false},
		"no parent where HEAD had a commit":              {madeFacts(func(f *CommitRunFacts) { f.ParentOfAfter = "" }), false},
		"a parent where the branch had no commit":        {madeFacts(func(f *CommitRunFacts) { f.HeadBefore = "" }), false},
	} {
		t.Run(name, func(t *testing.T) {
			v := JudgeCommitRun(tc.f)
			if v.Made != tc.made {
				t.Errorf("Made = %v, want %v (%+v)", v.Made, tc.made, v)
			}
			if tc.made && (v.Refusal.Code == CodeCommitNotMade || v.Refusal.Code == CodeCommitHeadUnexpected || !strings.HasPrefix(v.Sentence, "Committed ")) {
				t.Errorf("a commit that was made is said %q (%s)", v.Sentence, v.Refusal.Code)
			}
			if !tc.made && strings.HasPrefix(v.Sentence, "Committed ") {
				t.Errorf("a commit that was not made is said %q", v.Sentence)
			}
		})
	}
}

func TestAHookPassedByTheTraceIsNeverTrusted(t *testing.T) {
	// the trace can be forged by the hook: not one of these is a "made" commit
	for _, rs := range [][]gitexec.HookRun{
		hkRuns(hkRun("pre-commit", 0), hkRun("commit-msg", 0), hkRun("post-commit", 0)),
		hkRuns(hkRun("post-commit", 0)),
		nil,
	} {
		f := notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = rs })
		if v := JudgeCommitRun(f); v.Made || strings.HasPrefix(v.Sentence, "Committed") || v.Sentence == "" {
			t.Errorf("trace %+v made a commit: %+v", rs, v)
		}
	}
}

func TestTheEffectsOfTheHooksAreSaidWhateverTheOutcome(t *testing.T) {
	digest := func(b byte) gitread.IndexDigest {
		return gitread.IndexDigest{Sum: [32]byte{b}, Entries: 3, Complete: true}
	}
	changedIndex := func(f *CommitRunFacts) { f.IndexBefore, f.IndexAfter = digest(1), digest(2) }
	failed := wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed", components.LevelError}
	failedFacts := func(mut func(*CommitRunFacts)) CommitRunFacts {
		return notMadeFacts(func(f *CommitRunFacts) {
			f.HookRuns = hkRuns(hkRun("pre-commit", 3))
			if mut != nil {
				mut(f)
			}
		})
	}
	codes := func(rs []Refusal) []Code {
		var out []Code
		for _, r := range rs {
			out = append(out, r.Code)
		}
		return out
	}

	t.Run("the staged files changed and the commit failed (git does not restore the index, Q1 a)", func(t *testing.T) {
		v := judged(t, failedFacts(changedIndex), failed)
		if !slices.Equal(codes(v.Effects), []Code{CodeCommitHookIndexChanged}) {
			t.Fatalf("effects %+v", v.Effects)
		}
		if e := v.Effects[0]; e.Level != components.LevelWarning || e.Text != "The hook changed the staged files — check them before committing again" {
			t.Errorf("%+v", e)
		}
	})
	t.Run("the same digest says nothing (the hook changed the work tree, not the index: measured)", func(t *testing.T) {
		v := judged(t, failedFacts(func(f *CommitRunFacts) { f.IndexBefore, f.IndexAfter = digest(1), digest(1) }), failed)
		if len(v.Effects) != 0 {
			t.Errorf("effects %+v", v.Effects)
		}
	})
	t.Run("a digest that was cut says nothing: it says nothing about the index", func(t *testing.T) {
		for _, cut := range []func(*CommitRunFacts){
			func(f *CommitRunFacts) {
				f.IndexBefore, f.IndexAfter = digest(1), gitread.IndexDigest{Sum: [32]byte{2}}
			},
			func(f *CommitRunFacts) {
				f.IndexBefore, f.IndexAfter = gitread.IndexDigest{Sum: [32]byte{1}}, digest(2)
			},
			func(f *CommitRunFacts) { f.IndexBefore, f.IndexAfter = gitread.IndexDigest{}, gitread.IndexDigest{} },
		} {
			v := judged(t, failedFacts(cut), failed)
			if len(v.Effects) != 0 {
				t.Errorf("effects %+v", v.Effects)
			}
		}
	})
	t.Run("a made commit empties the index by itself: not an effect", func(t *testing.T) {
		v := judged(t, madeFacts(changedIndex), wantVerdict{true, "", "Committed bbbbbbb on main", components.LevelInfo})
		if len(v.Effects) != 0 {
			t.Errorf("effects %+v", v.Effects)
		}
	})
	t.Run("with no hook announced no read was made and nothing is said", func(t *testing.T) {
		f := notMadeFacts(func(f *CommitRunFacts) {
			f.Announced = false
			changedIndex(f)
			f.Touched, f.TouchedKnown = 4, true
			f.Skipped = []string{"pre-commit"}
		})
		v := JudgeCommitRun(f)
		if len(v.Effects) != 0 || len(v.Notices) != 0 {
			t.Errorf("effects %+v, notices %+v", v.Effects, v.Notices)
		}
	})

	for name, tc := range map[string]struct {
		n     int
		known bool
		want  string // "" for none
	}{
		"three files":              {3, true, "The hook modified 3 files in the working tree"},
		"one file":                 {1, true, "The hook modified 1 file in the working tree"},
		"a lot of files":           {5000, true, "The hook modified 5000 files in the working tree"},
		"none":                     {0, true, ""},
		"a count that is no count": {3, false, ""},
	} {
		for _, made := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, made=%v", name, made), func(t *testing.T) {
				var v CommitVerdict
				mut := func(f *CommitRunFacts) { f.Touched, f.TouchedKnown = tc.n, tc.known }
				if made {
					v = JudgeCommitRun(madeFacts(mut))
				} else {
					v = JudgeCommitRun(failedFacts(mut))
				}
				if v.Made != made {
					t.Fatalf("Made = %v", v.Made)
				}
				checkRefusals(t, v)
				if tc.want == "" {
					if len(v.Effects) != 0 {
						t.Errorf("effects %+v", v.Effects)
					}
					return
				}
				if len(v.Effects) != 1 || v.Effects[0].Code != CodeCommitHookModifiedFiles || v.Effects[0].Text != tc.want || v.Effects[0].Level != components.LevelWarning {
					t.Errorf("effects %+v, want %q at Warn", v.Effects, tc.want)
				}
			})
		}
	}

	t.Run("both effects, the index first", func(t *testing.T) {
		v := JudgeCommitRun(failedFacts(func(f *CommitRunFacts) { changedIndex(f); f.Touched, f.TouchedKnown = 2, true }))
		if !slices.Equal(codes(v.Effects), []Code{CodeCommitHookIndexChanged, CodeCommitHookModifiedFiles}) {
			t.Errorf("effects %+v", v.Effects)
		}
		checkRefusals(t, v)
	})
	t.Run("an effect never changes the main sentence", func(t *testing.T) {
		judged(t, failedFacts(func(f *CommitRunFacts) { changedIndex(f); f.Touched, f.TouchedKnown = 2, true }), failed)
		judged(t, madeFacts(func(f *CommitRunFacts) { f.Touched, f.TouchedKnown = 2, true }),
			wantVerdict{true, "", "Committed bbbbbbb on main", components.LevelInfo})
	})
}

func TestTheNoticesOfACommitThatRanHooks(t *testing.T) {
	codes := func(rs []Refusal) []string {
		var out []string
		for _, r := range rs {
			out = append(out, string(r.Code)+"|"+r.Text+"|"+fmt.Sprint(int(r.Level)))
		}
		return out
	}
	t.Run("a hook git skipped, one notice a name, in order (Q6 a)", func(t *testing.T) {
		v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.Skipped = []string{"pre-commit", "commit-msg"} }))
		want := []string{
			"commit-hook-skipped|Git skipped pre-commit: it is not executable|" + fmt.Sprint(int(components.LevelInfo)),
			"commit-hook-skipped|Git skipped commit-msg: it is not executable|" + fmt.Sprint(int(components.LevelInfo)),
		}
		if got := codes(v.Notices); !slices.Equal(got, want) {
			t.Errorf("notices %v, want %v", got, want)
		}
		checkRefusals(t, v)
	})
	t.Run("a skipped hook is said for a failed commit too", func(t *testing.T) {
		v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) {
			f.HookRuns, f.Skipped = hkRuns(hkRun("commit-msg", 2)), []string{"pre-commit"}
		}))
		if got := codes(v.Notices); len(got) != 1 || !strings.Contains(got[0], "Git skipped pre-commit: it is not executable") {
			t.Errorf("notices %v", got)
		}
	})
	t.Run("a name outside the closed list is not said", func(t *testing.T) {
		v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.Skipped = []string{"evil\x1b[2J", gitexec.HookConfigured, "pre-commit", ""} }))
		if got := codes(v.Notices); len(got) != 1 || !strings.Contains(got[0], "pre-commit") {
			t.Errorf("notices %v", got)
		}
	})
	t.Run("the hooks added files to the commit (Q7 a)", func(t *testing.T) {
		for _, tc := range []struct {
			n     int
			known bool
			want  string
		}{
			{2, true, "The hooks added 2 files to the commit"},
			{1, true, "The hooks added 1 file to the commit"},
			{0, true, ""},
			{2, false, ""},
		} {
			v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.AddedToCommit, f.AddedKnown = tc.n, tc.known }))
			if tc.want == "" {
				if len(v.Notices) != 0 {
					t.Errorf("%d known=%v: notices %v", tc.n, tc.known, codes(v.Notices))
				}
				continue
			}
			want := []string{"commit-hook-added-files|" + tc.want + "|" + fmt.Sprint(int(components.LevelInfo))}
			if got := codes(v.Notices); !slices.Equal(got, want) {
				t.Errorf("%d: notices %v, want %v", tc.n, got, want)
			}
			checkRefusals(t, v)
		}
	})
	t.Run("nothing was added to a commit that was not made", func(t *testing.T) {
		v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { f.AddedToCommit, f.AddedKnown = 2, true }))
		if len(v.Notices) != 0 {
			t.Errorf("notices %v", codes(v.Notices))
		}
	})
	t.Run("skipped first, then added", func(t *testing.T) {
		v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) {
			f.Skipped, f.AddedToCommit, f.AddedKnown = []string{"commit-msg"}, 1, true
		}))
		if len(v.Notices) != 2 || v.Notices[0].Code != CodeCommitHookSkipped || v.Notices[1].Code != CodeCommitHookAddedFiles {
			t.Errorf("notices %v", codes(v.Notices))
		}
	})
}

// The sentences with the branch in them are cut to make room: the end of the line is what says the hook, and the footer
// cuts from its end.
func TestTheCommitHookSentencesFitEightyColumns(t *testing.T) {
	long := strings.Repeat("branch/", 9) + "end" // 66 cells
	places := []CommitPlace{
		{Branch: long, Staged: 3}, {Branch: long, Unborn: true}, {Detached: true, Short: "1a2b3c4"},
		{Branch: strings.Repeat("日本", 40)}, {Branch: "a\x1b[2J\u202eb"},
	}
	for _, p := range places {
		for _, mut := range []func(*CommitRunFacts){
			func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-commit", 5)) },
			func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("post-index-change", 1)) },
			func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("reference-transaction", 1)) },
			func(f *CommitRunFacts) {
				f.End, f.ExitCode, f.HookRuns = EndedTimeout, -1, hkRuns(gitexec.HookRun{Name: "post-commit"})
			},
			func(f *CommitRunFacts) {
				f.Skipped, f.AddedToCommit, f.AddedKnown, f.Touched, f.TouchedKnown = []string{"reference-transaction"}, 12345, true, 12345, true
			},
		} {
			v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.Place = p; mut(f) }))
			if !v.Made {
				t.Fatalf("not made: %+v", v)
			}
			checkRefusals(t, v)
			if strings.Contains(v.Sentence, long) || strings.ContainsAny(v.Sentence, "\x1b\u202e") {
				t.Errorf("the branch reached the sentence whole or hostile: %q", v.Sentence)
			}
			if v.Refusal.Code == CodeCommittedHookFailed && !strings.HasSuffix(v.Sentence, " hook failed (exit 5)") &&
				!strings.HasSuffix(v.Sentence, " hook failed (exit 1)") {
				t.Errorf("the end of the sentence is not the hook and its code: %q", v.Sentence)
			}
			if v.Refusal.Code == CodeCommittedHookTimeout && !strings.HasSuffix(v.Sentence, " stopped after 1 minute") {
				t.Errorf("the end of the sentence is not the time limit: %q", v.Sentence)
			}
		}
	}
	for _, c := range []Code{CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted, CodeCommitHookFailedUnnamed, CodeCommitHooksTimeout,
		CodeCommittedHookFailed, CodeCommittedHookTimeout, CodeCommitHeadUnexpected, CodeCommitHookIndexChanged, CodeCommitHookModifiedFiles,
		CodeCommitHookSkipped, CodeCommitHookAddedFiles, CodeCommitHooksUnknown} {
		e, ok := Lookup(c)
		if !ok {
			t.Errorf("%s is not in the registry", c)
			continue
		}
		if w := ansi.StringWidth(e.Sample().Text); w > 80 {
			t.Errorf("%s: %d cells: %q", c, w, e.Sample().Text)
		}
	}
	for _, line := range HooksLine(gitread.CommitHooks{PostIndexChange: true, PreCommit: true, PrepareCommitMsg: true, CommitMsg: true,
		ReferenceTransaction: true, PostCommit: true, Configured: 9, FirstConfigured: strings.Repeat("h", 100),
		NotExecutable: [6]bool{true, true, true, true, true, true}}) {
		if w := ansi.StringWidth(line); w > 72 {
			t.Errorf("a line of the field is %d cells: %q", w, line)
		}
	}
}

func TestTheCommitHookReasonsAreInTheRegistry(t *testing.T) {
	for _, w := range []struct {
		code  Code
		id    string
		level components.Level
		fixed bool
	}{
		{CodeCommitHookFailed, "commit-hook-failed", components.LevelError, false},
		{CodeCommitHookSignal, "commit-hook-signal", components.LevelError, false},
		{CodeCommitHookNotStarted, "commit-hook-not-started", components.LevelError, false},
		{CodeCommitHookFailedUnnamed, "commit-hook-failed-unknown", components.LevelError, true},
		{CodeCommitHooksTimeout, "commit-hooks-timeout", components.LevelError, true},
		{CodeCommittedHookFailed, "committed-hook-failed", components.LevelWarning, false},
		{CodeCommittedHookTimeout, "committed-hook-timeout", components.LevelWarning, false},
		{CodeCommitHeadUnexpected, "commit-head-unexpected", components.LevelWarning, true},
		{CodeCommitHookIndexChanged, "commit-hook-index-changed", components.LevelWarning, true},
		{CodeCommitHookModifiedFiles, "commit-hook-modified-files", components.LevelWarning, false},
		{CodeCommitHookSkipped, "commit-hook-skipped", components.LevelInfo, false},
		{CodeCommitHookAddedFiles, "commit-hook-added-files", components.LevelInfo, false},
	} {
		if string(w.code) != w.id {
			t.Errorf("code %v is %q, want %q", w.code, string(w.code), w.id)
		}
		e, ok := Lookup(w.code)
		if !ok {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if e.Level != w.level || e.Fixed() != w.fixed {
			t.Errorf("%s: level %v, fixed %v, want %v and %v", w.id, e.Level, e.Fixed(), w.level, w.fixed)
		}
		if e.Scope != ScopeRepository {
			t.Errorf("%s: scope %v, want the repository's", w.id, e.Scope)
		}
	}
	// the fixed sentences of the plan, word for word
	for code, text := range map[Code]string{
		CodeCommitHookFailedUnnamed: "A commit hook failed — nothing was committed",
		CodeCommitHooksTimeout:      "Commit hooks ran past 1 minute and were stopped — nothing was committed",
		CodeCommitHeadUnexpected:    "HEAD moved during the commit — check logs",
		CodeCommitHookIndexChanged:  "The hook changed the staged files — check them before committing again",
		CodeCommitHooksUnknown:      "Cannot tell which hooks a commit would run: commit from a terminal",
	} {
		if e, ok := Lookup(code); !ok || e.Sample().Text != text {
			t.Errorf("%s: %+v, want %q", code, e.Sample().Text, text)
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The field names the hooks before the commit.

func TestHooksLine(t *testing.T) {
	for name, tc := range map[string]struct {
		h    gitread.CommitHooks
		want []string
	}{
		"nothing to say": {gitread.CommitHooks{}, nil},
		"one hook":       {gitread.CommitHooks{PreCommit: true}, []string{"This repository's hooks will run: pre-commit"}},
		"two hooks, in the order git starts them": {
			gitread.CommitHooks{CommitMsg: true, PreCommit: true}, []string{"This repository's hooks will run: pre-commit, commit-msg"}},
		"three hooks that fit": {
			gitread.CommitHooks{PostCommit: true, CommitMsg: true, PreCommit: true},
			[]string{"This repository's hooks will run: pre-commit, commit-msg, post-commit"}},
		"four hooks do not fit": {
			gitread.CommitHooks{ReferenceTransaction: true, PostIndexChange: true, PrepareCommitMsg: true, PreCommit: true},
			[]string{"This repository's hooks will run: post-index-change and 3 more"}},
		"all six": {
			gitread.CommitHooks{PostIndexChange: true, PreCommit: true, PrepareCommitMsg: true, CommitMsg: true, ReferenceTransaction: true, PostCommit: true},
			[]string{"This repository's hooks will run: post-index-change and 5 more"}},
		"a hook of the configuration": {
			gitread.CommitHooks{Configured: 1, FirstConfigured: "lint"}, []string{"Your configured hooks will run: lint"}},
		"three hooks of the configuration": {
			gitread.CommitHooks{Configured: 3, FirstConfigured: "lint"}, []string{"Your configured hooks will run: lint and 2 more"}},
		"files then configuration": {
			gitread.CommitHooks{PreCommit: true, Configured: 1, FirstConfigured: "lint"},
			[]string{"This repository's hooks will run: pre-commit", "Your configured hooks will run: lint"}},
		"a hook that is not executable is no hook that runs (Q6 a)": {
			gitread.CommitHooks{NotExecutable: [6]bool{false, true}}, []string{"pre-commit is not executable: git will skip it"}},
		"one line a hook that is not executable, in git's order": {
			gitread.CommitHooks{NotExecutable: [6]bool{false, false, false, true, false, true}},
			[]string{"commit-msg is not executable: git will skip it", "post-commit is not executable: git will skip it"}},
		"all three kinds": {
			gitread.CommitHooks{CommitMsg: true, Configured: 2, FirstConfigured: "lint", NotExecutable: [6]bool{false, true}},
			[]string{"This repository's hooks will run: commit-msg", "Your configured hooks will run: lint and 1 more", "pre-commit is not executable: git will skip it"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := HooksLine(tc.h)
			if !slices.Equal(got, tc.want) {
				t.Errorf("HooksLine = %q, want %q", got, tc.want)
			}
		})
	}
}

// Every one of the 64 sets of file hooks: at most 72 cells, a prefix of the list in git's order, `and N more` for the
// rest, and no name left out without that count.
func TestHooksLineOfEverySetOfHooks(t *testing.T) {
	order := []string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"}
	for mask := 1; mask < 64; mask++ {
		h := gitread.CommitHooks{
			PostIndexChange: mask&1 != 0, PreCommit: mask&2 != 0, PrepareCommitMsg: mask&4 != 0,
			CommitMsg: mask&8 != 0, ReferenceTransaction: mask&16 != 0, PostCommit: mask&32 != 0,
		}
		var present []string
		for i, n := range order {
			if mask&(1<<i) != 0 {
				present = append(present, n)
			}
		}
		lines := HooksLine(h)
		if len(lines) != 1 {
			t.Fatalf("mask %d: lines %q", mask, lines)
		}
		line := lines[0]
		if w := ansi.StringWidth(line); w > 72 {
			t.Errorf("mask %d: %d cells: %q", mask, w, line)
		}
		rest, ok := strings.CutPrefix(line, "This repository's hooks will run: ")
		if !ok {
			t.Fatalf("mask %d: %q", mask, line)
		}
		var shown []string
		if names, more, found := strings.Cut(rest, " and "); found {
			var n int
			if _, err := fmt.Sscanf(more, "%d more", &n); err != nil || n < 1 {
				t.Errorf("mask %d: the end of %q is not `and N more`", mask, line)
			}
			shown = strings.Split(names, ", ")
			if n != len(present)-len(shown) {
				t.Errorf("mask %d: %q says %d more, %d are left out", mask, line, n, len(present)-len(shown))
			}
		} else {
			shown = strings.Split(rest, ", ")
		}
		if len(shown) < 1 || !slices.Equal(shown, present[:len(shown)]) {
			t.Errorf("mask %d: %q is not a prefix of %v", mask, shown, present)
		}
	}
}

func TestHooksLineMakesTheNameOfAConfiguredHookDrawableAndShort(t *testing.T) {
	for _, first := range []string{strings.Repeat("h", 100), "bad\x1b[2J\u202e\nname", strings.Repeat("日本", 40), "lint\x07"} {
		lines := HooksLine(gitread.CommitHooks{Configured: 1, FirstConfigured: first})
		if len(lines) != 1 {
			t.Fatalf("%q: lines %q", first, lines)
		}
		rest, ok := strings.CutPrefix(lines[0], "Your configured hooks will run: ")
		if !ok {
			t.Fatalf("%q", lines[0])
		}
		if w := ansi.StringWidth(rest); w > 24 {
			t.Errorf("the name of %q is %d cells, at most 24: %q", first, w, rest)
		}
		if strings.ContainsFunc(lines[0], func(c rune) bool { return unicode.IsControl(c) || c == '\u202e' }) {
			t.Errorf("a control or bidirectional character reached %q", lines[0])
		}
	}
	long := HooksLine(gitread.CommitHooks{Configured: 4, FirstConfigured: strings.Repeat("h", 100)})[0]
	if !strings.HasSuffix(long, "… and 3 more") || ansi.StringWidth(long) > 72 {
		t.Errorf("a long name and more: %q", long)
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The commit no longer refuses a hook that is there (GG-33a: they run, and the field names them).

func TestCommitRefusalNoLongerRefusesAHook(t *testing.T) {
	ok := CommitFacts{StatusWhole: true, Staged: 2, Config: &gitread.CommitConfig{AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x"}}
	for name, h := range map[string]gitread.CommitHooks{
		"pre-commit":                    {PreCommit: true},
		"post-commit":                   {PostCommit: true},
		"post-index-change":             {PostIndexChange: true},
		"reference-transaction":         {ReferenceTransaction: true},
		"all six":                       {PostIndexChange: true, PreCommit: true, PrepareCommitMsg: true, CommitMsg: true, ReferenceTransaction: true, PostCommit: true},
		"a hook of the configuration":   {Configured: 1, FirstConfigured: "lint"},
		"a hook that is not executable": {NotExecutable: [6]bool{false, true}},
	} {
		t.Run(name, func(t *testing.T) {
			f := ok
			f.Hooks = h
			if r, refused := CommitRefusal(f); refused {
				t.Errorf("a repository with this hook is refused: %+v", r)
			}
		})
	}
	// what cannot be proven still refuses: a hook that may be there and cannot be seen runs unannounced (Q2 b)
	for name, h := range map[string]gitread.CommitHooks{
		"unknown":            {Unknown: true},
		"unknown and a hook": {Unknown: true, PreCommit: true},
	} {
		f := ok
		f.Hooks = h
		if r, refused := CommitRefusal(f); !refused || r.Code != CodeCommitHooksUnknown {
			t.Errorf("%s: %+v, %v, want commit-hooks-unknown", name, r, refused)
		}
	}
	// the code and the sentence of the old refusal are gone from the registry
	if e, found := Lookup(Code("commit-hooks")); found {
		t.Errorf("the registry still holds commit-hooks: %+v", e)
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// HookTouched: the files of the work tree a hook touched.

func hkTracked(path string, index, worktree byte) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileOrdinary, Index: index, Worktree: worktree, Path: path}
}

func hkUntracked(path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileUntracked, Path: path}
}

func hkStamp(size int64) gitread.PathStamp {
	return gitread.PathStamp{Dev: 1, Ino: 7, Mode: 0o100644, Size: size, MtimeNs: 100, CtimeNs: 100}
}

func TestHookTouched(t *testing.T) {
	gone := gitread.PathStamp{Missing: true}
	sub := gitread.StatusFile{Kind: gitread.FileOrdinary, Index: '.', Worktree: 'M', Path: "libs/sub", Submodule: gitread.Submodule{Is: true, CommitChanged: true}}
	for name, tc := range map[string]struct {
		before, after []gitread.StatusFile
		sb, sa        map[string]gitread.PathStamp
		complete      bool
		wantN         int
		wantKnown     bool
	}{
		"nothing changed": {
			before: []gitread.StatusFile{hkTracked("a", 'M', '.')}, after: []gitread.StatusFile{hkTracked("a", 'M', '.')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(1)}, complete: true, wantN: 0, wantKnown: true},
		"a staged file the hook reformatted (M. becomes MM, M. is the measured case)": {
			before: []gitread.StatusFile{hkTracked("a", 'M', '.')}, after: []gitread.StatusFile{hkTracked("a", 'M', 'M')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(2)}, complete: true, wantN: 1, wantKnown: true},
		"a file the hook created": {
			before: nil, after: []gitread.StatusFile{hkUntracked("created")},
			sb: map[string]gitread.PathStamp{}, sa: map[string]gitread.PathStamp{"created": hkStamp(5)}, complete: true, wantN: 1, wantKnown: true},
		"a tracked file the hook deleted": {
			before: []gitread.StatusFile{hkTracked("a", 'M', '.')}, after: []gitread.StatusFile{hkTracked("a", 'M', 'D')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": gone}, complete: true, wantN: 1, wantKnown: true},
		"a file already modified that the hook changed again: the same letters, another stamp": {
			before: []gitread.StatusFile{hkTracked("a", '.', 'M')}, after: []gitread.StatusFile{hkTracked("a", '.', 'M')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(9)}, complete: true, wantN: 1, wantKnown: true},
		"a file already modified that the hook did not touch": {
			before: []gitread.StatusFile{hkTracked("a", '.', 'M')}, after: []gitread.StatusFile{hkTracked("a", '.', 'M')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(1)}, complete: true, wantN: 0, wantKnown: true},
		"a modification that the hook reverted: gone from the status, its stamp changed": {
			before: []gitread.StatusFile{hkTracked("a", '.', 'M')}, after: nil,
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(2)}, complete: true, wantN: 1, wantKnown: true},
		"a path counted once whatever the lists say": {
			before: []gitread.StatusFile{hkTracked("a", '.', 'M'), hkTracked("a", 'M', '.')}, after: []gitread.StatusFile{hkTracked("a", 'M', 'M'), hkUntracked("a")},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(2)}, complete: true, wantN: 1, wantKnown: true},
		"three files": {
			before: []gitread.StatusFile{hkTracked("a", 'M', '.'), hkTracked("b", 'M', '.')},
			after:  []gitread.StatusFile{hkTracked("a", 'M', 'M'), hkTracked("b", 'M', 'M'), hkUntracked("c")},
			sb:     map[string]gitread.PathStamp{"a": hkStamp(1), "b": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(2), "b": hkStamp(2), "c": hkStamp(1)},
			complete: true, wantN: 3, wantKnown: true},
		"a submodule is never counted": {
			before: nil, after: []gitread.StatusFile{sub},
			sb: map[string]gitread.PathStamp{}, sa: map[string]gitread.PathStamp{"libs/sub": hkStamp(3)}, complete: true, wantN: 0, wantKnown: true},
		"a submodule whose stamp changed is never counted": {
			before: []gitread.StatusFile{sub}, after: []gitread.StatusFile{sub},
			sb: map[string]gitread.PathStamp{"libs/sub": hkStamp(1)}, sa: map[string]gitread.PathStamp{"libs/sub": hkStamp(2)}, complete: true, wantN: 0, wantKnown: true},
		"an ignored entry is never counted": {
			before: nil, after: []gitread.StatusFile{{Kind: gitread.FileIgnored, Path: "build/"}},
			sb: map[string]gitread.PathStamp{}, sa: map[string]gitread.PathStamp{"build/": hkStamp(1)}, complete: true, wantN: 0, wantKnown: true},
		"an untracked file that was there and did not change": {
			before: []gitread.StatusFile{hkUntracked("notes")}, after: []gitread.StatusFile{hkUntracked("notes")},
			sb: map[string]gitread.PathStamp{"notes": hkStamp(1)}, sa: map[string]gitread.PathStamp{"notes": hkStamp(1)}, complete: true, wantN: 0, wantKnown: true},
		"a path with no stamp on one side is not a change by stamp": {
			before: []gitread.StatusFile{hkTracked("a", '.', 'M')}, after: []gitread.StatusFile{hkTracked("a", '.', 'M')},
			sb: map[string]gitread.PathStamp{}, sa: map[string]gitread.PathStamp{"a": hkStamp(2)}, complete: true, wantN: 0, wantKnown: true},
		"the status was cut: the count is not known": {
			before: []gitread.StatusFile{hkTracked("a", 'M', '.')}, after: []gitread.StatusFile{hkTracked("a", 'M', 'M')},
			sb: map[string]gitread.PathStamp{"a": hkStamp(1)}, sa: map[string]gitread.PathStamp{"a": hkStamp(2)}, complete: false, wantN: 0, wantKnown: false},
	} {
		t.Run(name, func(t *testing.T) {
			n, known := HookTouched(tc.before, tc.after, tc.sb, tc.sa, tc.complete)
			if known != tc.wantKnown {
				t.Fatalf("known = %v, want %v", known, tc.wantKnown)
			}
			if known && n != tc.wantN {
				t.Errorf("n = %d, want %d", n, tc.wantN)
			}
		})
	}
}

func FuzzHookTouched(f *testing.F) {
	f.Add([]byte{}, true)
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}, true)
	f.Add([]byte{0, 1, 0, 1, 1, 0, 2, 1, 1, 3, 4, 5}, true)
	f.Add([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9}, false)
	f.Fuzz(func(t *testing.T, data []byte, complete bool) {
		kinds := []gitread.FileKind{gitread.FileOrdinary, gitread.FileRenamed, gitread.FileUnmerged, gitread.FileUntracked, gitread.FileIgnored}
		letters := []byte{'.', 'M', 'A', 'D', 'T'}
		paths := []string{"a", "b/c", "d e", "f\nname", "\x1b[2J", "g/", "../x", ""}
		var before, after []gitread.StatusFile
		sb, sa := map[string]gitread.PathStamp{}, map[string]gitread.PathStamp{}
		distinct := map[string]bool{}
		for i := 0; i+3 < len(data); i += 4 {
			path := paths[int(data[i])%len(paths)]
			file := gitread.StatusFile{Kind: kinds[int(data[i+1])%len(kinds)], Index: letters[int(data[i+1]>>3)%len(letters)], Worktree: letters[int(data[i+2])%len(letters)], Path: path}
			if data[i+2]&0x80 != 0 {
				file.Submodule.Is = true
			}
			if file.Kind == gitread.FileUntracked || file.Kind == gitread.FileIgnored {
				file.Index, file.Worktree = 0, 0
			}
			distinct[path] = true
			if data[i+3]&1 != 0 {
				before = append(before, file)
			}
			if data[i+3]&2 != 0 {
				after = append(after, file)
			}
			if data[i+3]&4 != 0 {
				sb[path] = hkStamp(int64(data[i+3] >> 4))
			}
			if data[i+3]&8 != 0 {
				sa[path] = hkStamp(int64(data[i+3] >> 5))
			}
		}
		n, known := HookTouched(before, after, sb, sa, complete)
		if known != complete {
			t.Fatalf("known = %v with complete = %v", known, complete)
		}
		if !known {
			return
		}
		if n < 0 || n > len(distinct) {
			t.Fatalf("n = %d, with %d distinct paths", n, len(distinct))
		}
		if again, _ := HookTouched(before, after, sb, sa, complete); again != n {
			t.Fatalf("not deterministic: %d then %d", n, again)
		}
		// the same status and the same stamps on both sides: nothing was touched
		if m, _ := HookTouched(before, before, sb, sb, true); m != 0 {
			t.Fatalf("an unchanged work tree counts %d files", m)
		}
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// SkippedHooks: the hint git prints for a hook that is not executable.

const (
	skipHint = "hint: The '%s' hook was ignored because it's not set as executable.\n"
	skipLine = "hint: You can disable this warning with `git config advice.ignoredHook false`.\n"
	// the second line of git 2.56.1 (measured 2026-12-18): `git config set` replaced the form of the command
	skipLineSet = "hint: You can disable this warning with `git config set advice.ignoredHook false`.\n"
)

func TestSkippedHooks(t *testing.T) {
	pair := func(path string) string { return fmt.Sprintf(skipHint, path) + skipLine }
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"the measured text":                    {pair(".git/hooks/pre-commit"), []string{"pre-commit"}},
		"the text of git 2.56":                 {fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + skipLineSet, []string{"pre-commit"}},
		"both wordings, two hooks":             {fmt.Sprintf(skipHint, "h/commit-msg") + skipLineSet + pair("h/pre-commit"), []string{"commit-msg", "pre-commit"}},
		"the 2.56 advice inside a longer line": {fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + "x" + skipLineSet, nil},
		"a longer 2.56 advice":                 {fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + strings.TrimSuffix(skipLineSet, "\n") + " Really.\n", nil},
		"another setting named in the advice":  {fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + "hint: You can disable this warning with `git config set advice.other false`.\n", nil},
		"nothing printed":                      {"", nil},
		"another output":                       {"pre says no\n", nil},
		"two hooks, in order":                  {pair(".git/hooks/commit-msg") + pair(".git/hooks/pre-commit"), []string{"commit-msg", "pre-commit"}},
		"the same hook twice":                  {pair(".git/hooks/pre-commit") + pair(".git/hooks/pre-commit"), []string{"pre-commit"}},
		"among the output of hooks":            {"linting\n" + pair(".git/hooks/post-commit") + "done\n", []string{"post-commit"}},
		"CRLF":                                 {strings.ReplaceAll(pair(".git/hooks/pre-commit"), "\n", "\r\n"), []string{"pre-commit"}},
		"a hooks directory of the user":        {pair("/opt/company-hooks/reference-transaction"), []string{"reference-transaction"}},
		"a Windows path":                       {pair(`C:\repo\.git\hooks\pre-commit`), []string{"pre-commit"}},
		"a relative core.hooksPath":            {pair("hk/prepare-commit-msg"), []string{"prepare-commit-msg"}},
		"every name of the list": {
			pair("h/post-index-change") + pair("h/pre-commit") + pair("h/prepare-commit-msg") + pair("h/commit-msg") + pair("h/reference-transaction") + pair("h/post-commit"),
			[]string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"}},
		// what is not the measured text is not read
		"a hook that is not one of the six":            {pair(".git/hooks/pre-push"), nil},
		"the name of a hook that is not the base name": {fmt.Sprintf(skipHint, ".git/hooks/pre-commit/extra") + skipLine, nil},
		"a hostile name":                                   {pair(".git/hooks/evil\x1b[2J"), nil},
		"a name with a path trick":                         {pair(".git/hooks/../pre-commit.sample"), nil},
		"the first line alone: git always prints the pair": {fmt.Sprintf(skipHint, ".git/hooks/pre-commit"), nil},
		"the pair split by another line":                   {fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + "something\n" + skipLine, nil},
		"the sentence inside a longer line":                {"x " + pair(".git/hooks/pre-commit"), nil},
		"a longer line after the sentence":                 {"hint: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable. Really.\n" + skipLine, nil},
		"another prefix":                                   {"warning: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable.\n" + skipLine, nil},
		"an empty path":                                    {pair(""), nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := SkippedHooks(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Errorf("SkippedHooks(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func FuzzSkippedHooks(f *testing.F) {
	pair := func(path string) string { return fmt.Sprintf(skipHint, path) + skipLine }
	f.Add(fmt.Sprintf(skipHint, ".git/hooks/pre-commit") + skipLineSet)
	for _, s := range []string{
		"", pair(".git/hooks/pre-commit"), strings.ReplaceAll(pair(".git/hooks/commit-msg"), "\n", "\r\n"), pair(`C:\r\.git\hooks\post-commit`),
		pair("a/b/pre-push"), pair(".git/hooks/evil\x1b[2J\u202e"), "hint: The '", "\r\r\n\n", pair("") + pair("x"),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got := SkippedHooks(in)
		if len(got) > len(gitexec.CommitHookNames) {
			t.Fatalf("%d names", len(got))
		}
		seen := map[string]bool{}
		for _, n := range got {
			if !slices.Contains(gitexec.CommitHookNames[:], n) {
				t.Fatalf("%q is not a name of the closed list", n)
			}
			if seen[n] {
				t.Fatalf("%q twice in %q", n, got)
			}
			seen[n] = true
			if !strings.Contains(in, n) {
				t.Fatalf("%q is not in the input", n)
			}
		}
		// CRLF is read as LF
		if lf := SkippedHooks(strings.ReplaceAll(in, "\r\n", "\n")); !slices.Equal(lf, got) {
			t.Fatalf("CRLF changes the answer: %q then %q", got, lf)
		}
		// what git printed for a hook of the list is found
		lines := strings.ReplaceAll(in, "\r\n", "\n")
		for _, n := range gitexec.CommitHookNames {
			if strings.Contains("\n"+lines, "\n"+pair(".git/hooks/"+n)) && !seen[n] {
				t.Fatalf("%q is printed whole and was not read: %q", n, got)
			}
		}
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// The verdict, as a property.

func FuzzJudgeCommitRun(f *testing.F) {
	f.Add(uint8(0), 0, hashA, hashB, hashA, true, "post-commit", 5, true, "", true)
	f.Add(uint8(1), 1, hashA, hashA, hashC, true, "pre-commit", 3, true, "error: .git/hooks/pre-commit died of signal 15\n", true)
	f.Add(uint8(2), -1, "", hashB, "", true, "evil\x1b[2J", -1, false, "", false)
	f.Add(uint8(1), 128, hashA, hashB, hashC, false, "reference-transaction", 1, true, "fatal: ref updates aborted by hook\n", true)
	f.Fuzz(func(t *testing.T, end uint8, code int, before, after, parent string, read bool, name string, runCode int, ended bool, stderr string, announced bool) {
		facts := CommitRunFacts{
			End: CommitEnd(end % 5), ExitCode: code, HeadBefore: before, HeadAfter: after, ParentOfAfter: parent, HeadRead: read,
			Place: mainPlace(), Stderr: stderr, Announced: announced,
			HookRuns: hkRuns(gitexec.HookRun{Name: name, Code: runCode, Ended: ended}),
		}
		v := JudgeCommitRun(facts)
		wantMade := read && after != before && parent == before && after != ""
		if v.Made != wantMade {
			t.Fatalf("Made = %v for before=%q after=%q parent=%q read=%v", v.Made, before, after, parent, read)
		}
		if v.Made != strings.HasPrefix(v.Sentence, "Committed ") {
			t.Fatalf("Made = %v and the sentence is %q", v.Made, v.Sentence)
		}
		if v.Sentence == "" {
			t.Fatalf("no sentence: %+v", v)
		}
		if !slices.Contains(gitexec.CommitHookNames[:], name) && strings.Contains(v.Sentence, name) && name != "" && strings.ContainsAny(name, "\x1b\u202e") {
			t.Fatalf("a name outside the list reached the sentence: %q", v.Sentence)
		}
		checkRefusals(t, v)
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// The registry after GG-33a.

func TestEveryCommitHookReasonIsMetByTheCommitAlone(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActCommit)
	if !ok {
		t.Fatal("the commit declares no refusal")
	}
	mine := []Code{CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted, CodeCommitHookFailedUnnamed, CodeCommitHooksTimeout,
		CodeCommittedHookFailed, CodeCommittedHookTimeout, CodeCommitHeadUnexpected, CodeCommitHookIndexChanged, CodeCommitHookModifiedFiles,
		CodeCommitHookSkipped, CodeCommitHookAddedFiles, CodeCommitHooksUnknown}
	for _, c := range mine {
		if !slices.Contains(codes, c) {
			t.Errorf("the commit does not list %s", c)
		}
		for _, a := range DeclaredActions() {
			if a == keymap.ActCommit {
				continue
			}
			if others, _ := ActionRefusals(a); slices.Contains(others, c) {
				t.Errorf("%q lists %s, a reason of the commit", a, c)
			}
		}
	}
	// the refusal of GG-32 for a hook that is there is gone from what the commit can meet
	if slices.Contains(codes, Code("commit-hooks")) {
		t.Error("the commit still lists commit-hooks")
	}
}

// The trace of the hooks could not be read in full (a hook swapped the file, or it is past the cap): the commit says it in an
// Info notice instead of keeping silent about a hook it may not have seen. Only a commit that announced a hook says it.
func TestAnIncompleteTraceOfTheHooksIsSaidAsANotice(t *testing.T) {
	e, ok := Lookup(CodeCommitHooksIncomplete)
	if !ok || string(CodeCommitHooksIncomplete) != "commit-hooks-incomplete" || e.Level != components.LevelInfo || !e.Fixed() ||
		e.Sample().Text != "Hook results may be incomplete" {
		t.Fatalf("registry entry %+v", e)
	}
	if codes, _ := ActionRefusals(keymap.ActCommit); !slices.Contains(codes, CodeCommitHooksIncomplete) {
		t.Error("the commit does not declare commit-hooks-incomplete")
	}
	codes := func(rs []Refusal) []Code {
		var out []Code
		for _, r := range rs {
			out = append(out, r.Code)
		}
		return out
	}
	for name, tc := range map[string]struct {
		facts func(*CommitRunFacts)
		want  bool
	}{
		"made, incomplete":          {func(f *CommitRunFacts) { f.HooksIncomplete = true }, true},
		"made, complete":            {func(f *CommitRunFacts) {}, false},
		"not announced, incomplete": {func(f *CommitRunFacts) { f.HooksIncomplete, f.Announced = true, false }, false},
		"made, failed, incomplete": {func(f *CommitRunFacts) {
			f.HooksIncomplete = true
			f.HookRuns = []gitexec.HookRun{{Name: "post-commit", Code: 5, Ended: true}}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			v := JudgeCommitRun(madeFacts(tc.facts))
			got := slices.ContainsFunc(v.Notices, func(r Refusal) bool { return r.Code == CodeCommitHooksIncomplete })
			if got != tc.want {
				t.Errorf("notices %v, want the notice %v", codes(v.Notices), tc.want)
			}
			checkRefusals(t, v)
		})
	}
	v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { f.HooksIncomplete = true }))
	if !slices.ContainsFunc(v.Notices, func(r Refusal) bool { return r.Code == CodeCommitHooksIncomplete }) {
		t.Errorf("a commit that was not made: notices %v", codes(v.Notices))
	}
}
