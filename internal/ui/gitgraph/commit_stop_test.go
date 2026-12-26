package gitgraph

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33b (DEVDESK-938, D244), step 1: what the view says when a commit is STOPPED with esc, and when a hook asked for a
// terminal it does not have. All of it is pure. The user's answers (Q1 a: D220 kept, the result of a stopped commit is read
// and HEAD decides; Q2 a; Q3 a: SIGTERM, 2 s, SIGKILL) are what these tests hold. The contract, for the code to be written
// against (internal/ui/gitgraph/commit_stop.go, commit_hooks.go, refusal.go, actions.go):
//
//	func NeedsTerminal(stderr string) bool
//	    A WHOLE line of git's standard error holds the token /dev/tty and the ENXIO phrase "no such device or address",
//	    case aside (dash, bash, zsh, busybox, python and node, measured on git 2.47.3 under a session with no controlling
//	    terminal). CRLF is read as LF. It decides a sentence, never whether a commit was made.
//
//	type CommitProgressFacts struct {
//		Elapsed   time.Duration // since the operation began
//		Stopping  bool          // esc was pressed
//		SinceStop time.Duration // since esc, when Stopping
//		Announced bool          // the field named hooks
//		WarnAfter time.Duration // gitexec.WarnAfter(gitexec.Commit); zero is no warning
//	}
//	func CommitProgress(p CommitProgressFacts) (text string, level components.Level)
//	    The derived line of the footer while a commit runs (never a registry reason, never a timer):
//	      hooks announced, below WarnAfter  `Running commit hooks — 12s · esc stops them`        Info
//	      hooks announced, from WarnAfter   `Commit hooks still running — 1m04s · esc stops them` Warn
//	      no hook, below WarnAfter          `Committing — 2s · esc stops it`                      Info
//	      no hook, from WarnAfter           `Commit still running — 1m04s · esc stops it`         Warn
//	      after esc                         `Stopping the commit — 2s` (time since esc)           Info
//	    Times are theme.CompactDuration; at most 80 cells.
//
//	CommitRunFacts.LockLeft string
//	    The lock the probe found after a stop, relative to the git directory (`index.lock`, `refs/heads/main.lock`).
//
//	JudgeCommitRun, completed (the order is the plan's section 3.3; the main sentence):
//	  made   1. NeedsTerminal(Stderr)                  -> committed-hook-interaction  Warn  `<Committed...> — a hook needed a terminal`
//	         2. a run that ended with a code not 0     -> committed-hook-failed (GG-33a, unchanged)
//	         3. End == EndedCancel                     -> committed-hooks-stopped     Warn  `<Committed...> — <tail>`, the tail being
//	            `post-commit hook was stopped` (a run of post-commit that never ended), `a hook was stopped` (another run that never
//	            ended) or `the stop came after it was made` (none)
//	  not made, HEAD read and did not move:
//	         1. a refusal git printed (nothing staged, identity, unmerged)  (unchanged, wins over everything below)
//	         2. End == EndedCancel                     -> commit-hooks-stopped        Info  `Commit stopped — nothing was committed`
//	            (before the hook that failed: a hook ended by OUR SIGTERM has the code 143 and is not a failing hook)
//	         3. NeedsTerminal(Stderr) and (a hook that failed, or exit 1 with hooks announced, or an incomplete trace)
//	                                                   -> commit-hook-interaction     Error `Hook needs interaction: commit from a terminal — nothing was committed`
//	         4. unchanged (failedHook, commit-hook-failed-unknown, commit-not-made)
//	  HEAD moved some other way or could not be read: unchanged (commit-head-unexpected, commit-not-made), whatever End says.
//	  Effects (Warn, lines with no timer): those of GG-33a, then, when LockLeft is not empty, commit-stopped-lock-left
//	  `Lock found: index.lock — writes that need it fail until removed` (a lock under refs/ says `writes to that reference fail
//	  until removed`), whatever the outcome and whether or not a hook was announced (the lock is the probe's fact, not the
//	  trace's). It accuses nobody: another git of the user may hold it, and a reference's lock stops that reference only.
//
//	Registry: + commit-hook-interaction, committed-hook-interaction, commit-hooks-stopped, committed-hooks-stopped,
//	commit-stopped-lock-left; - commit-hooks-timeout, committed-hook-timeout (a commit has no time limit any more, D244).
//	All of them are listed by ActionRefusals(ActCommit) and by no other action.

// The codes are spelled here, not named: the tests do not depend on the names of the constants the product gives them.
const (
	codeInteraction          Code = "commit-hook-interaction"
	codeCommittedInteraction Code = "committed-hook-interaction"
	codeStopped              Code = "commit-hooks-stopped"
	codeCommittedStopped     Code = "committed-hooks-stopped"
	codeLockLeft             Code = "commit-stopped-lock-left"
)

var stopCodes = []Code{codeInteraction, codeCommittedInteraction, codeStopped, codeCommittedStopped, codeLockLeft}

const (
	textStopped         = "Commit stopped — nothing was committed"
	textInteraction     = "Hook needs interaction: commit from a terminal — nothing was committed"
	textCommittedPrefix = "Committed bbbbbbb on main"
	tailNeededTerminal  = " — a hook needed a terminal"
	tailPostCommit      = " — post-commit hook was stopped"
	tailAHook           = " — a hook was stopped"
	tailAfterItWasMade  = " — the stop came after it was made"
	textLockIndex       = "Lock found: index.lock — writes that need it fail until removed"
	tailLockRepository  = "writes that need it fail until removed"
	tailLockReference   = "writes to that reference fail until removed"
)

// The texts a hook prints when it tries /dev/tty from a session that has no controlling terminal, measured on git 2.47.3
// with `LC_ALL=C` (docs/measurements/2026-12-18-commit-hooks-stop.md will hold them in a dated table; the plan's section 0).
var terminalTexts = map[string]string{
	"dash":    ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address",
	"bash":    ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address",
	"zsh":     ".git/hooks/prepare-commit-msg:2: no such device or address: /dev/tty",
	"busybox": ".git/hooks/prepare-commit-msg: line 2: can't open /dev/tty: No such device or address",
	"python":  "OSError: [Errno 6] No such device or address: '/dev/tty'",
	"node":    "Error: ENXIO: no such device or address, open '/dev/tty'",
	// macOS names ENXIO "Device not configured": bash on the macos-26 runner (DEVDESK-1057)
	"bash on macOS": ".git/hooks/prepare-commit-msg: line 2: /dev/tty: Device not configured",
}

const dashLine = ".git/hooks/pre-commit: 2: cannot open /dev/tty: No such device or address\n"

// withLockLeft sets CommitRunFacts.LockLeft by name, so that a missing field is a failure of THIS test and not a package
// that does not compile.
func withLockLeft(t *testing.T, s string) func(*CommitRunFacts) {
	t.Helper()
	return func(f *CommitRunFacts) {
		v := reflect.ValueOf(f).Elem().FieldByName("LockLeft")
		if !v.IsValid() || v.Kind() != reflect.String {
			t.Fatal("CommitRunFacts has no LockLeft string field (GG-33b: the lock the probe found after a stop)")
		}
		v.SetString(s)
	}
}

func stopped(f *CommitRunFacts) { f.End, f.ExitCode = EndedCancel, -1 }

func unfinished(name string) gitexec.HookRun { return gitexec.HookRun{Name: name} }

func codesOf(rs []Refusal) []Code {
	var out []Code
	for _, r := range rs {
		out = append(out, r.Code)
	}
	return out
}

// ---------------------------------------------------------------------------------------------------------------------
// NeedsTerminal

func TestNeedsTerminalReadsTheMeasuredTexts(t *testing.T) {
	for name, line := range terminalTexts {
		t.Run(name, func(t *testing.T) {
			for _, stderr := range []string{
				line,
				line + "\n",
				"hint: something\n" + line + "\nhint: another\n",
				strings.ReplaceAll("lint ok\n"+line+"\nerror: the hook failed\n", "\n", "\r\n"),
			} {
				if !NeedsTerminal(stderr) {
					t.Errorf("NeedsTerminal(%q) = false", stderr)
				}
			}
		})
	}
}

func TestNeedsTerminalIgnoresTheCaseAndTheWordingAround(t *testing.T) {
	for _, s := range []string{
		"CANNOT OPEN /DEV/TTY: NO SUCH DEVICE OR ADDRESS",
		"Cannot Open /Dev/Tty: No Such Device Or Address\n",
		"x /dev/tty y no such device or address z",
	} {
		if !NeedsTerminal(s) {
			t.Errorf("NeedsTerminal(%q) = false: the case does not matter (zsh and node write the phrase in lower case)", s)
		}
	}
}

func TestNeedsTerminalIsFalseForAnythingThatIsNotWholeOnOneLine(t *testing.T) {
	for name, s := range map[string]string{
		"empty":                       "",
		"a hook that fails":           "pre-commit: lint failed\n",
		"tty: unavailable":            "tty: unavailable\n",
		"another device":              "/dev/ttyS0: Permission denied\n",
		"the phrase alone":            "ssh: no such device or address\n",
		"the token alone":             "writing to /dev/tty\n",
		"the phrase cut on two lines": "cannot open /dev/tty:\nNo such device or address\n",
		"the same, in CRLF":           "cannot open /dev/tty:\r\nNo such device or address\r\n",
		"the two on two lines":        "/dev/tty\nno such device or address\n",
		"no such file":                "cannot open /dev/tty: No such file or directory\n",
		"permission":                  "cannot open /dev/tty: Permission denied\n",
	} {
		t.Run(name, func(t *testing.T) {
			if NeedsTerminal(s) {
				t.Errorf("NeedsTerminal(%q) = true", s)
			}
		})
	}
}

func FuzzNeedsTerminal(f *testing.F) {
	for _, line := range terminalTexts {
		f.Add(line)
		f.Add("a\r\n" + line + "\r\nb")
	}
	f.Add("")
	f.Add("/dev/tty\nno such device or address")
	f.Add("\x00/dev/tty no such device or address\x00")
	f.Fuzz(func(t *testing.T, stderr string) {
		if !NeedsTerminal(stderr) {
			return
		}
		// the one invariant: a true answer has a whole line with /dev/tty and one of the two ENXIO phrases
		for line := range strings.SplitSeq(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n") {
			l := strings.ToLower(line)
			if strings.Contains(l, "/dev/tty") && (strings.Contains(l, "no such device or address") || strings.Contains(l, "device not configured")) {
				return
			}
		}
		t.Fatalf("NeedsTerminal(%q) = true and no line holds both tokens", stderr)
	})
}

// ---------------------------------------------------------------------------------------------------------------------
// The verdict of a commit that was stopped

func TestJudgeCommitRunSaysACommitWasStopped(t *testing.T) {
	for name, tc := range map[string]struct {
		f    CommitRunFacts
		want wantVerdict
	}{
		// ---- esc, and HEAD did not move: nothing was committed
		"esc during a hook that never ended": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(unfinished("pre-commit")) }),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc, the hook that our SIGTERM ended has the code 143 and is not a failing hook": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.Stderr = "error: .git/hooks/pre-commit died of signal 15\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 143))
			}),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc, the hook that our SIGKILL ended after the grace has the code 137 and is a stop too": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(hkRun("commit-msg", 137)) }),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc, a hook that never ended is a stop even after one that ended well": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), unfinished("commit-msg"))
			}),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc, post-index-change failed but git ignores it: still a stop": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HookRuns = hkRuns(hkRun("post-index-change", 3), unfinished("pre-commit"))
			}),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		// the executor returns context.Canceled even when git had finished: a hook that really failed before the stop arrived
		// failed, and the sentence says so (HEAD alone says nothing was committed)
		"esc arrived after a hook had failed on its own (exit 2): the hook failed, it was not stopped": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(hkRun("pre-commit", 2)) }),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 2) — nothing was committed", components.LevelError}},
		"esc after a hook failed with the code 1, another unfinished": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HookRuns = hkRuns(hkRun("commit-msg", 1), unfinished("post-commit"))
			}),
			wantVerdict{false, CodeCommitHookFailed, "commit-msg hook failed (exit 1) — nothing was committed", components.LevelError}},
		"esc after a hook failed, and its line about the terminal: the terminal wins as it does without a stop": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.Stderr = dashLine
				f.HookRuns = hkRuns(hkRun("pre-commit", 2))
			}),
			wantVerdict{false, codeInteraction, textInteraction, components.LevelError}},
		"esc with no trace at all": {
			notMadeFacts(stopped),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc on a commit with no hook announced (H1: the same write)": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.Announced = false }),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"esc wins over a line about the terminal": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.Stderr = dashLine
				f.HookRuns = hkRuns(unfinished("pre-commit"))
			}),
			wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},

		// ---- what git said, and what HEAD says, still win over a stop
		"esc, but git had printed a refusal": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.GitRefusal = ReasonNothingStaged }),
			wantVerdict{false, CodeNothingStaged, ReasonNothingStaged.Text, components.LevelWarning}},
		"esc, HEAD cannot be read: not made, and not said stopped": {
			notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HeadRead, f.HeadAfter, f.ParentOfAfter = false, "", ""
			}),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"esc, HEAD moved to a commit that is not a child of the old one": {
			notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.HeadAfter, f.ParentOfAfter = hashB, hashC }),
			wantVerdict{false, CodeCommitHeadUnexpected, "HEAD moved during the commit — check logs", components.LevelWarning}},

		// ---- esc, and the commit was made all the same (D220: the result of the stopped operation is read, HEAD decides)
		"esc during post-commit: the commit exists": {
			madeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), unfinished("post-commit"))
			}),
			wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailPostCommit, components.LevelWarning}},
		"esc after git had finished (a race with its end)": {
			madeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("post-commit", 0))
			}),
			wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailAfterItWasMade, components.LevelWarning}},
		"esc on a commit with no hook known, made all the same": {
			madeFacts(func(f *CommitRunFacts) { stopped(f); f.Announced = false }),
			wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailAfterItWasMade, components.LevelWarning}},
		"esc while another hook was running, the commit exists (the tail is the closed `a hook`)": {
			madeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(unfinished("reference-transaction")) }),
			wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailAHook, components.LevelWarning}},
		"esc, a hook that ended with the code of our own signal did not fail": {
			madeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(hkRun("post-commit", 143)) }),
			wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailPostCommit, components.LevelWarning}},
		"esc, and a hook of the commit had failed with a code: that sentence comes first": {
			madeFacts(func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(hkRun("post-commit", 5)) }),
			wantVerdict{true, CodeCommittedHookFailed, textCommittedPrefix + " — post-commit hook failed (exit 5)", components.LevelWarning}},
		"esc on the first commit of a branch": {
			madeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.HeadBefore, f.ParentOfAfter, f.Place = "", "", CommitPlace{Branch: "main", Unborn: true}
				f.HookRuns = hkRuns(unfinished("post-commit"))
			}),
			wantVerdict{true, codeCommittedStopped, "Committed bbbbbbb — first commit on main" + tailPostCommit, components.LevelWarning}},
	} {
		t.Run(name, func(t *testing.T) { judged(t, tc.f, tc.want) })
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// A hook that asked for a terminal

func TestJudgeCommitRunSaysAHookNeededATerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		f    CommitRunFacts
		want wantVerdict
	}{
		// ---- not made
		"dash: the redirection fails, the hook exits 2": {
			notMadeFacts(func(f *CommitRunFacts) { f.Stderr = dashLine; f.HookRuns = hkRuns(hkRun("pre-commit", 2)) }),
			wantVerdict{false, codeInteraction, textInteraction, components.LevelError}},
		"zsh, in the output of other lines, in CRLF": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.Stderr = "linting\r\n" + terminalTexts["zsh"] + "\r\nfatal: commit-msg hook\r\n"
				f.HookRuns = hkRuns(hkRun("pre-commit", 0), hkRun("commit-msg", 1))
			}),
			wantVerdict{false, codeInteraction, textInteraction, components.LevelError}},
		"git exited 1, hooks were announced and the trace names no hook": {
			notMadeFacts(func(f *CommitRunFacts) { f.Stderr = terminalTexts["busybox"] + "\n" }),
			wantVerdict{false, codeInteraction, textInteraction, components.LevelError}},
		"the trace is incomplete (a hook swapped the file): the line is still the reason": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.ExitCode = 128
				f.HooksIncomplete = true
				f.Stderr = terminalTexts["node"] + "\n"
			}),
			wantVerdict{false, codeInteraction, textInteraction, components.LevelError}},
		"a hook that failed by another reason than the line stays what it was": {
			notMadeFacts(func(f *CommitRunFacts) { f.HookRuns = hkRuns(hkRun("pre-commit", 3)) }),
			wantVerdict{false, CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed", components.LevelError}},

		// ---- not made, and the line does not explain it
		"the line, git exited 128, a complete trace and no hook that failed": {
			notMadeFacts(func(f *CommitRunFacts) { f.ExitCode = 128; f.Stderr = dashLine }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"the line, exit 1, and no hook was announced": {
			notMadeFacts(func(f *CommitRunFacts) { f.Announced = false; f.Stderr = dashLine }),
			wantVerdict{false, CodeCommitNotMade, "Commit did not complete — check logs", components.LevelError}},
		"what git refused wins over the line": {
			notMadeFacts(func(f *CommitRunFacts) {
				f.GitRefusal = ReasonNothingStaged
				f.Stderr = dashLine
				f.HookRuns = hkRuns(hkRun("pre-commit", 2))
			}),
			wantVerdict{false, CodeNothingStaged, ReasonNothingStaged.Text, components.LevelWarning}},

		// ---- made: a hook that goes on without the terminal (bash, `exec </dev/tty && cz || true`)
		"bash goes on after the failed redirection, the commit exists": {
			madeFacts(func(f *CommitRunFacts) {
				f.Stderr = terminalTexts["bash"] + "\n"
				f.HookRuns = hkRuns(hkRun("prepare-commit-msg", 0))
			}),
			wantVerdict{true, codeCommittedInteraction, textCommittedPrefix + tailNeededTerminal, components.LevelWarning}},
		"the same with no trace": {
			madeFacts(func(f *CommitRunFacts) { f.Stderr = terminalTexts["bash"] + "\n" }),
			wantVerdict{true, codeCommittedInteraction, textCommittedPrefix + tailNeededTerminal, components.LevelWarning}},
		"the line comes before a failed post-commit": {
			madeFacts(func(f *CommitRunFacts) {
				f.Stderr = terminalTexts["bash"] + "\n"
				f.HookRuns = hkRuns(hkRun("post-commit", 5))
			}),
			wantVerdict{true, codeCommittedInteraction, textCommittedPrefix + tailNeededTerminal, components.LevelWarning}},
		"the line comes before a stop that came after the commit": {
			madeFacts(func(f *CommitRunFacts) { stopped(f); f.Stderr = terminalTexts["bash"] + "\n" }),
			wantVerdict{true, codeCommittedInteraction, textCommittedPrefix + tailNeededTerminal, components.LevelWarning}},
		"no line, nothing failed: a plain success": {
			madeFacts(nil),
			wantVerdict{true, "", textCommittedPrefix, components.LevelInfo}},
	} {
		t.Run(name, func(t *testing.T) { judged(t, tc.f, tc.want) })
	}
}

// What the commit says never depends on the text of a hook for "made": HEAD decides, a line only chooses the sentence.
func TestAForgedLineNeverMakesACommitNorUnmakesOne(t *testing.T) {
	for name, stderr := range terminalTexts {
		t.Run(name, func(t *testing.T) {
			if v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { f.Stderr = stderr + "\n" })); v.Made || strings.HasPrefix(v.Sentence, "Committed") {
				t.Errorf("a commit HEAD does not show was made: %+v", v)
			}
			if v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.Stderr = stderr + "\n" })); !v.Made || !strings.HasPrefix(v.Sentence, "Committed ") {
				t.Errorf("a commit HEAD shows was unmade by a line: %+v", v)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The lock a stop left

func TestAStoppedCommitSaysTheLockItLeft(t *testing.T) {
	digest := func(b byte) gitread.IndexDigest {
		return gitread.IndexDigest{Sum: [32]byte{b}, Entries: 3, Complete: true}
	}
	for name, tc := range map[string]struct {
		f      CommitRunFacts
		want   wantVerdict
		before []Code // the effects of GG-33a that stay in front of it
	}{
		"not made, stopped": {
			f:    notMadeFacts(func(f *CommitRunFacts) { stopped(f); withLockLeft(t, "index.lock")(f) }),
			want: wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"made, stopped after the commit": {
			f:    madeFacts(func(f *CommitRunFacts) { stopped(f); withLockLeft(t, "index.lock")(f) }),
			want: wantVerdict{true, codeCommittedStopped, textCommittedPrefix + tailAfterItWasMade, components.LevelWarning}},
		"no hook was announced: the probe's fact is not the trace's": {
			f:    notMadeFacts(func(f *CommitRunFacts) { stopped(f); f.Announced = false; withLockLeft(t, "index.lock")(f) }),
			want: wantVerdict{false, codeStopped, textStopped, components.LevelInfo}},
		"after the effects of the hooks": {
			f: notMadeFacts(func(f *CommitRunFacts) {
				stopped(f)
				f.IndexBefore, f.IndexAfter = digest(1), digest(2)
				f.Touched, f.TouchedKnown = 2, true
				withLockLeft(t, "index.lock")(f)
			}),
			want:   wantVerdict{false, codeStopped, textStopped, components.LevelInfo},
			before: []Code{CodeCommitHookIndexChanged, CodeCommitHookModifiedFiles}},
	} {
		t.Run(name, func(t *testing.T) {
			v := judged(t, tc.f, tc.want)
			got := codesOf(v.Effects)
			want := append(slices.Clone(tc.before), codeLockLeft)
			if !slices.Equal(got, want) {
				t.Fatalf("effects %v, want %v", got, want)
			}
			last := v.Effects[len(v.Effects)-1]
			if last.Text != textLockIndex || last.Level != components.LevelWarning {
				t.Errorf("the lock is %q at %v, want %q at Warn", last.Text, last.Level, textLockIndex)
			}
		})
	}
	t.Run("no lock, no sentence", func(t *testing.T) {
		v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { stopped(f); withLockLeft(t, "")(f) }))
		if slices.Contains(codesOf(v.Effects), codeLockLeft) {
			t.Errorf("effects %v: a probe that found no lock says none", codesOf(v.Effects))
		}
	})
}

func TestTheLockSentenceKeepsItsEndWholeInEightyColumnsAndIsNeverHostile(t *testing.T) {
	for name, tc := range map[string]struct{ lock, tail string }{
		"a reference":      {"refs/heads/main.lock", tailLockReference},
		"a long reference": {"refs/heads/" + strings.Repeat("feature/", 12) + "end.lock", tailLockReference},
		"packed refs":      {"packed-refs.lock", tailLockRepository},
		"reftable":         {"reftable/tables.list.lock", tailLockRepository},
		"wide":             {"refs/heads/" + strings.Repeat("日本", 30) + ".lock", tailLockReference},
		"hostile":          {"refs/heads/a\x1b[2J\u202eb.lock", tailLockRepository},
		"a new line":       {"index.lock\nGit left nothing", tailLockRepository},
	} {
		t.Run(name, func(t *testing.T) {
			v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { stopped(f); withLockLeft(t, tc.lock)(f) }))
			checkRefusals(t, v) // survives Checked, one clean line of at most 80 cells
			found := false
			for _, e := range v.Effects {
				if e.Code != codeLockLeft {
					continue
				}
				found = true
				if !strings.HasPrefix(e.Text, "Lock found: ") || !strings.HasSuffix(e.Text, " — "+tc.tail) {
					t.Errorf("the sentence is not the lock's own: %q, want it to end with %q", e.Text, tc.tail)
				}
				if strings.ContainsAny(e.Text, "\x1b\u202e\n") {
					t.Errorf("a hostile name reached the sentence: %q", e.Text)
				}
				if ansi.StringWidth(e.Text) > 80 {
					t.Errorf("%d cells: %q", ansi.StringWidth(e.Text), e.Text)
				}
			}
			if !found {
				t.Error("no lock sentence")
			}
		})
	}
}

// The sentence blames nobody (another git of the user can hold the lock) and does not say more than is true: the lock of a
// reference stops that reference, not every write.
func TestTheLockSentenceAccusesNobodyAndDoesNotOverstate(t *testing.T) {
	for _, lock := range []string{"index.lock", "HEAD.lock", "refs/heads/main.lock", "packed-refs.lock"} {
		v := JudgeCommitRun(notMadeFacts(func(f *CommitRunFacts) { stopped(f); withLockLeft(t, lock)(f) }))
		for _, e := range v.Effects {
			if e.Code != codeLockLeft {
				continue
			}
			for _, banned := range []string{"Git left", "left ", "behind", "no git command"} {
				if strings.Contains(e.Text, banned) {
					t.Errorf("%q: %q says who left the lock or that nothing can write", e.Text, banned)
				}
			}
			if strings.HasPrefix(lock, "refs/") && !strings.HasSuffix(e.Text, tailLockReference) {
				t.Errorf("%q: the lock of a reference blocks that reference only", e.Text)
			}
		}
	}
}

func TestOnlyTheClosedFormOfALockIsAcceptedByChecked(t *testing.T) {
	text := func(subject, tail string) string { return "Lock found: " + subject + " — " + tail }
	for lock, tail := range map[string]string{
		"index.lock": tailLockRepository, "HEAD.lock": tailLockRepository, "packed-refs.lock": tailLockRepository,
		"reftable/tables.list.lock": tailLockRepository, "refs/heads/main.lock": tailLockReference,
		"…ds/main.lock": tailLockReference, "a lock file": tailLockRepository,
	} {
		r := Refusal{Code: codeLockLeft, Level: components.LevelWarning, Text: text(lock, tail)}
		if got, valid := r.Checked(); !valid || got != r {
			t.Errorf("%q is a lock: Checked = %+v, %v", lock, got, valid)
		}
	}
	// a cut path may carry either end (its beginning is gone)
	cut := Refusal{Code: codeLockLeft, Level: components.LevelWarning, Text: text("…ds/main.lock", tailLockRepository)}
	if got, valid := cut.Checked(); !valid || got != cut {
		t.Errorf("a cut path with the other end: Checked = %+v, %v", got, valid)
	}
	for _, bad := range []string{"", "/etc/passwd.lock", "../outside.lock", "a/../b.lock", "a\x1b[2Jb.lock", "a b.lock", "a\nb.lock", "x\u202ey.lock"} {
		r := Refusal{Code: codeLockLeft, Level: components.LevelWarning, Text: text(bad, tailLockRepository)}
		if got, valid := r.Checked(); valid {
			t.Errorf("%q is no lock of the git directory but Checked accepted it as %+v", bad, got)
		}
	}
	// the end must be the one the lock gets, and one of the two
	for name, r := range map[string]string{
		"a reference with the repository's end": text("refs/heads/main.lock", tailLockRepository),
		"the index with the reference's end":    text("index.lock", tailLockReference),
		"another end":                           text("index.lock", "no git command can write until it is removed"),
		"the old accusing sentence":             "Git left index.lock behind: no git command can write until it is removed",
		"an unnamed lock with the other end":    text("a lock file", tailLockReference),
	} {
		if got, valid := (Refusal{Code: codeLockLeft, Level: components.LevelWarning, Text: r}).Checked(); valid {
			t.Errorf("%s: %q was accepted as %+v", name, r, got)
		}
	}
	// the level is the registry's: the same text at another level is not the registry's sentence
	if _, valid := (Refusal{Code: codeLockLeft, Level: components.LevelError, Text: textLockIndex}).Checked(); valid {
		t.Error("the lock sentence at level Error was accepted")
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The sentences fit the footer

func TestTheStopSentencesFitEightyColumns(t *testing.T) {
	long := strings.Repeat("branch/", 9) + "end" // 66 cells
	places := []CommitPlace{
		{Branch: long, Staged: 3}, {Branch: long, Unborn: true}, {Detached: true, Short: "1a2b3c4"},
		{Branch: strings.Repeat("日本", 40)}, {Branch: "a\x1b[2J\u202eb"},
	}
	for _, p := range places {
		for name, mut := range map[string]func(*CommitRunFacts){
			"stopped in post-commit": func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(unfinished("post-commit")) },
			"stopped after the end":  func(f *CommitRunFacts) { stopped(f) },
			"stopped in another":     func(f *CommitRunFacts) { stopped(f); f.HookRuns = hkRuns(unfinished("commit-msg")) },
			"a terminal":             func(f *CommitRunFacts) { f.Stderr = terminalTexts["bash"] },
		} {
			v := JudgeCommitRun(madeFacts(func(f *CommitRunFacts) { f.Place = p; mut(f) }))
			if !v.Made {
				t.Fatalf("%s: not made: %+v", name, v)
			}
			checkRefusals(t, v)
			if strings.Contains(v.Sentence, long) || strings.ContainsAny(v.Sentence, "\x1b\u202e") {
				t.Errorf("%s: the branch reached the sentence whole or hostile: %q", name, v.Sentence)
			}
			tails := []string{tailPostCommit, tailAfterItWasMade, tailAHook, tailNeededTerminal}
			if !slices.ContainsFunc(tails, func(s string) bool { return strings.HasSuffix(v.Sentence, s) }) {
				t.Errorf("%s: the end of the sentence is not one of the closed tails: %q", name, v.Sentence)
			}
		}
	}
	for _, c := range stopCodes {
		e, ok := Lookup(c)
		if !ok {
			t.Errorf("%s is not in the registry", c)
			continue
		}
		if w := ansi.StringWidth(e.Sample().Text); w > 80 {
			t.Errorf("%s: %d cells: %q", c, w, e.Sample().Text)
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The registry

func TestTheStopReasonsAreInTheRegistry(t *testing.T) {
	for _, w := range []struct {
		code   Code
		level  components.Level
		fixed  bool
		sample string
	}{
		{codeInteraction, components.LevelError, true, textInteraction},
		{codeCommittedInteraction, components.LevelWarning, false, "Committed 1a2b3c4 on main" + tailNeededTerminal},
		{codeStopped, components.LevelInfo, true, textStopped},
		{codeCommittedStopped, components.LevelWarning, false, "Committed 1a2b3c4 on main" + tailPostCommit},
		{codeLockLeft, components.LevelWarning, false, textLockIndex},
	} {
		e, ok := Lookup(w.code)
		if !ok {
			t.Errorf("%s is not in the registry", w.code)
			continue
		}
		if e.Level != w.level || e.Fixed() != w.fixed || e.Scope != ScopeRepository {
			t.Errorf("%s: level %v, fixed %v, scope %v, want %v, %v and the repository's", w.code, e.Level, e.Fixed(), e.Scope, w.level, w.fixed)
		}
		s := e.Sample()
		if s.Text != w.sample {
			t.Errorf("%s: the sample is %q, want %q", w.code, s.Text, w.sample)
		}
		if again, ok := s.Checked(); !ok || again != s {
			t.Errorf("%s: the sample does not survive Checked: %+v, %v", w.code, again, ok)
		}
	}
}

// The tail of a commit that was made is one of three closed phrases: any other word is no sentence of the registry.
func TestOnlyTheThreeTailsOfAStopAreAccepted(t *testing.T) {
	for _, tail := range []string{tailPostCommit, tailAHook, tailAfterItWasMade} {
		r := Refusal{Code: codeCommittedStopped, Level: components.LevelWarning, Text: "Committed 1a2b3c4 on main" + tail}
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("%q: Checked = %+v, %v", tail, got, ok)
		}
	}
	for _, tail := range []string{" — pre-commit hook was stopped", " — the user stopped it", " — a hook needed a terminal", " — \x1b[2J", ""} {
		r := Refusal{Code: codeCommittedStopped, Level: components.LevelWarning, Text: "Committed 1a2b3c4 on main" + tail}
		if got, ok := r.Checked(); ok {
			t.Errorf("%q was accepted as %+v", tail, got)
		}
	}
}

// A commit has no time limit any more (D244): the two sentences that said it are gone, whoever might still spell them.
func TestTheTimeoutCodesAreGone(t *testing.T) {
	for _, c := range []Code{"commit-hooks-timeout", "committed-hook-timeout"} {
		if _, ok := Lookup(c); ok {
			t.Errorf("%s is still in the registry", c)
		}
		for _, e := range Entries() {
			if e.Code == c {
				t.Errorf("%s is still listed by Entries", c)
			}
		}
		if codes, _ := ActionRefusals(keymap.ActCommit); slices.Contains(codes, c) {
			t.Errorf("the commit still declares %s", c)
		}
		if got, ok := (Refusal{Code: c, Level: components.LevelError, Text: "Commit hooks ran past 1 minute and were stopped — nothing was committed"}).Checked(); ok {
			t.Errorf("a refusal of %s still survives Checked: %+v", c, got)
		}
	}
	for _, e := range Entries() {
		if strings.Contains(e.Format, "1 minute") {
			t.Errorf("%s still says a minute: %q", e.Code, e.Format)
		}
	}
}

func TestTheStopReasonsAreMetByTheCommitAlone(t *testing.T) {
	declared, ok := ActionRefusals(keymap.ActCommit)
	if !ok {
		t.Fatal("the commit declares no refusal")
	}
	for _, c := range stopCodes {
		if !slices.Contains(declared, c) {
			t.Errorf("the commit does not declare %s", c)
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
}

// ---------------------------------------------------------------------------------------------------------------------
// The derived line while a commit runs

func TestCommitProgressSaysWhatTheCommitIsDoing(t *testing.T) {
	const warn = time.Minute
	for name, tc := range map[string]struct {
		p     CommitProgressFacts
		text  string
		level components.Level
	}{
		"hooks, just started":              {CommitProgressFacts{Elapsed: 0, Announced: true, WarnAfter: warn}, "Running commit hooks — 0s · esc stops them", components.LevelInfo},
		"hooks, 12 s":                      {CommitProgressFacts{Elapsed: 12 * time.Second, Announced: true, WarnAfter: warn}, "Running commit hooks — 12s · esc stops them", components.LevelInfo},
		"hooks, 59 s is not yet a warning": {CommitProgressFacts{Elapsed: 59 * time.Second, Announced: true, WarnAfter: warn}, "Running commit hooks — 59s · esc stops them", components.LevelInfo},
		"hooks, 60 s is":                   {CommitProgressFacts{Elapsed: 60 * time.Second, Announced: true, WarnAfter: warn}, "Commit hooks still running — 1m00s · esc stops them", components.LevelWarning},
		"hooks, 1m04":                      {CommitProgressFacts{Elapsed: 64 * time.Second, Announced: true, WarnAfter: warn}, "Commit hooks still running — 1m04s · esc stops them", components.LevelWarning},
		"no hook, 2 s":                     {CommitProgressFacts{Elapsed: 2 * time.Second, WarnAfter: warn}, "Committing — 2s · esc stops it", components.LevelInfo},
		"no hook, 59 s":                    {CommitProgressFacts{Elapsed: 59 * time.Second, WarnAfter: warn}, "Committing — 59s · esc stops it", components.LevelInfo},
		"no hook, 1m04":                    {CommitProgressFacts{Elapsed: 64 * time.Second, WarnAfter: warn}, "Commit still running — 1m04s · esc stops it", components.LevelWarning},
		"hours of a hook":                  {CommitProgressFacts{Elapsed: 3*time.Hour + 5*time.Minute, Announced: true, WarnAfter: warn}, "Commit hooks still running — 3h05m · esc stops them", components.LevelWarning},
		"after esc, the time since esc":    {CommitProgressFacts{Elapsed: 70 * time.Second, Stopping: true, SinceStop: 2 * time.Second, Announced: true, WarnAfter: warn}, "Stopping the commit — 2s", components.LevelInfo},
		"after esc, at once":               {CommitProgressFacts{Elapsed: 5 * time.Second, Stopping: true, WarnAfter: warn}, "Stopping the commit — 0s", components.LevelInfo},
		"after esc, no hook known":         {CommitProgressFacts{Elapsed: 5 * time.Second, Stopping: true, SinceStop: 3 * time.Second, WarnAfter: warn}, "Stopping the commit — 3s", components.LevelInfo},
		// a threshold of zero is "no warning" (gitexec.WarnAfter of every profile but Commit): the line stays Info
		"no threshold, ten minutes":  {CommitProgressFacts{Elapsed: 10 * time.Minute, Announced: true}, "Running commit hooks — 10m00s · esc stops them", components.LevelInfo},
		"a time that went backwards": {CommitProgressFacts{Elapsed: -3 * time.Second, Announced: true, WarnAfter: warn}, "Running commit hooks — 0s · esc stops them", components.LevelInfo},
		"a stop that went backwards": {CommitProgressFacts{Elapsed: time.Second, Stopping: true, SinceStop: -time.Second, WarnAfter: warn}, "Stopping the commit — 0s", components.LevelInfo},
	} {
		t.Run(name, func(t *testing.T) {
			text, level := CommitProgress(tc.p)
			if text != tc.text || level != tc.level {
				t.Errorf("CommitProgress(%+v) = %q at %v, want %q at %v", tc.p, text, level, tc.text, tc.level)
			}
		})
	}
}

// The line is a state, derived at every render: the same facts always give the same line, and the threshold of the executor is
// the one the view reads.
func TestCommitProgressUsesTheThresholdOfTheExecutor(t *testing.T) {
	warn := gitexec.WarnAfter(gitexec.Commit)
	if warn != time.Minute {
		t.Fatalf("gitexec.WarnAfter(Commit) = %v: the lines of this story say one minute", warn)
	}
	below, _ := CommitProgress(CommitProgressFacts{Elapsed: warn - time.Nanosecond, Announced: true, WarnAfter: warn})
	_, levelAt := CommitProgress(CommitProgressFacts{Elapsed: warn, Announced: true, WarnAfter: warn})
	_, levelBelow := CommitProgress(CommitProgressFacts{Elapsed: warn - time.Nanosecond, Announced: true, WarnAfter: warn})
	if levelBelow != components.LevelInfo || levelAt != components.LevelWarning {
		t.Errorf("just below the threshold %v (%q), at it %v", levelBelow, below, levelAt)
	}
}

func TestTheCommitProgressLinesFitEightyColumns(t *testing.T) {
	for _, d := range []time.Duration{0, time.Second, 59 * time.Second, time.Minute, 59*time.Minute + 59*time.Second, 23*time.Hour + 59*time.Minute,
		50 * time.Hour, 99 * 24 * time.Hour, 1000 * 24 * time.Hour, time.Duration(1<<62 - 1), -time.Hour} {
		for _, announced := range []bool{false, true} {
			for _, stopping := range []bool{false, true} {
				text, _ := CommitProgress(CommitProgressFacts{Elapsed: d, Stopping: stopping, SinceStop: d, Announced: announced, WarnAfter: time.Minute})
				if text == "" || ansi.StringWidth(text) > 80 {
					t.Errorf("%v announced=%v stopping=%v: %d cells: %q", d, announced, stopping, ansi.StringWidth(text), text)
				}
				if strings.ContainsFunc(text, unicode.IsControl) {
					t.Errorf("a control character in %q", text)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// The verdict, as a property, with what a stop adds

func FuzzJudgeCommitRunWhenStopped(f *testing.F) {
	f.Add(uint8(3), hashA, hashB, hashA, true, "post-commit", 0, false, "", "index.lock", true)
	f.Add(uint8(3), hashA, hashA, hashC, true, "pre-commit", 143, true, "error: .git/hooks/pre-commit died of signal 15\n", "", true)
	f.Add(uint8(1), hashA, hashA, hashC, true, "pre-commit", 2, true, dashLine, "refs/heads/a\x1b[2J.lock", true)
	f.Add(uint8(0), hashA, hashB, hashA, true, "post-commit", 5, true, terminalTexts["bash"], "../x.lock", false)
	f.Add(uint8(3), hashA, hashA, hashC, true, "pre-commit", 2, true, "", "", true)
	f.Add(uint8(3), hashA, hashB, hashA, true, "post-commit", 5, true, "", "", true)
	f.Add(uint8(3), hashA, hashA, hashC, true, "commit-msg", 137, true, "", "", true)
	f.Fuzz(func(t *testing.T, end uint8, before, after, parent string, read bool, name string, runCode int, ended bool, stderr, lock string, announced bool) {
		ends := []CommitEnd{EndedClean, EndedExit, EndedSignal, EndedCancel}
		facts := CommitRunFacts{
			End: ends[int(end)%len(ends)], ExitCode: runCode, HeadBefore: before, HeadAfter: after, ParentOfAfter: parent, HeadRead: read,
			Place: mainPlace(), Stderr: stderr, Announced: announced,
			HookRuns: hkRuns(gitexec.HookRun{Name: name, Code: runCode, Ended: ended}),
		}
		withLockLeft(t, lock)(&facts)
		v := JudgeCommitRun(facts)

		// "made" is HEAD's and only HEAD's: not the end of the command, not what a hook wrote, not a lock
		wantMade := read && after != before && parent == before && after != ""
		if v.Made != wantMade {
			t.Fatalf("Made = %v for before=%q after=%q parent=%q read=%v end=%v", v.Made, before, after, parent, read, facts.End)
		}
		if v.Made != strings.HasPrefix(v.Sentence, "Committed ") {
			t.Fatalf("Made = %v and the sentence is %q", v.Made, v.Sentence)
		}
		for _, other := range []func(*CommitRunFacts){
			func(f *CommitRunFacts) { f.Stderr = "" },
			func(f *CommitRunFacts) { f.End = EndedClean },
			func(f *CommitRunFacts) { f.End = EndedCancel },
			func(f *CommitRunFacts) { withLockLeft(t, "")(f) },
		} {
			g := facts
			other(&g)
			if JudgeCommitRun(g).Made != v.Made {
				t.Fatalf("Made changed with the text of a hook, the end of the command or a lock: %+v", facts)
			}
		}
		if v.Sentence == "" {
			t.Fatalf("no sentence: %+v", v)
		}
		// a stop is never said for a commit that was not made unless the command was stopped
		if !v.Made && v.Refusal.Code == codeStopped && facts.End != EndedCancel {
			t.Fatalf("%q said stopped for a command that ended %v", v.Sentence, facts.End)
		}
		// a hook that ended with a code of its own (not the one of our signal) failed: it is never said stopped
		if !v.Made && facts.End == EndedCancel && ended && runCode != 0 && runCode != 143 && runCode != 137 &&
			name != "post-index-change" && v.Refusal.Code == codeStopped {
			t.Fatalf("%q said stopped for a hook that ended with the code %d on its own", v.Sentence, runCode)
		}
		for _, r := range append(append([]Refusal{v.Refusal}, v.Notices...), v.Effects...) {
			if strings.ContainsAny(r.Text, "\x1b\u202e\n\r") {
				t.Fatalf("%s holds a control or bidirectional character: %q", r.Code, r.Text)
			}
		}
		checkRefusals(t, v)
	})
}
