package gitview

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-33b (DEVDESK-938, D244), step 4: a hook gets no terminal and no input, and one that asks for the terminal is named.
//
// What git and the executor do is measured (docs/measurements/2026-12-19-commit-stop.md): the hook of a commit runs in a
// session of its own, so opening /dev/tty fails with ENXIO whatever the terminal DevDesk runs in, and git gives the hook
// /dev/null as its input itself. A whole line of standard error that holds `/dev/tty` and `no such device or address` (case
// aside) is the one text that every interpreter measured writes, and the view says `Hook needs interaction: commit from a
// terminal` (nothing committed) or `<Committed ...> — a hook needed a terminal` (the hook went on without it). The text decides
// the sentence only: whether the commit was made is HEAD's word, and a hook can print the line on purpose.
//
// The contract of production they hold (package gitview; red until the story's code exists): runAnnouncedCommit and the commit
// with no hook pass gitgraph.NeedsTerminal(res.Stderr) to the verdict through CommitRunFacts.Stderr (JudgeCommitRun, pure and
// tested in internal/ui/gitgraph), and the output of the hooks opens by itself for the refusal (HookOutputTitle, Q4 a of
// GG-33a).

const (
	textNeedsInteraction = "Hook needs interaction: commit from a terminal — nothing was committed"
	titleNeedsTerminal   = "Hook output — hook needs a terminal"
)

// ttyHook is a hook that asks for the terminal, in the words of one interpreter.
type ttyHook struct {
	name   string
	hook   string
	script func(t *testing.T) string // skips the test when the interpreter is missing
	made   bool                      // the hook goes on or exits 0, so git commits
	dash   bool                      // needs /bin/sh to be dash: another sh words the failure otherwise
}

// interpreter is the path of a program, or a skip with the reason.
func interpreter(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed: its words for a terminal that is not there were not measured on this machine", name)
	}
	return p
}

func shebang(bin, body string) string { return "#!" + bin + "\n" + body + "\n" }

// isDash says /bin/sh is dash (the measured table is dash's: `exec </dev/tty || true` still ends the shell there).
func isDash() bool {
	p, err := filepath.EvalSymlinks("/bin/sh")
	return err == nil && filepath.Base(p) == "dash"
}

var ttyHooks = []ttyHook{
	{"sh opens the terminal", "prepare-commit-msg", func(*testing.T) string { return shHook("exec </dev/tty") }, false, false},
	{"sh opens the terminal in pre-commit", "pre-commit", func(*testing.T) string { return shHook("exec </dev/tty") }, false, false},
	{"sh writes the terminal", "prepare-commit-msg", func(*testing.T) string { return shHook("echo hi >/dev/tty") }, false, false},
	{"dash opens the terminal or true", "prepare-commit-msg", func(*testing.T) string { return shHook("exec </dev/tty || true") }, false, true},
	{"bash opens the terminal", "prepare-commit-msg", func(t *testing.T) string { return shebang(interpreter(t, "bash"), "exec </dev/tty") }, false, false},
	{"zsh opens the terminal", "prepare-commit-msg", func(t *testing.T) string { return shebang(interpreter(t, "zsh"), "exec </dev/tty") }, false, false},
	{"python opens the terminal", "prepare-commit-msg", func(t *testing.T) string {
		interpreter(t, "python3")
		return shebang("/usr/bin/env python3", "open('/dev/tty')")
	}, false, false},
	{"node opens the terminal", "prepare-commit-msg", func(t *testing.T) string {
		interpreter(t, "node")
		return shebang("/usr/bin/env node", "require('fs').openSync('/dev/tty','r')")
	}, false, false},
	// the hooks that go on: the commit is made with the line on standard error
	{"bash goes on", "prepare-commit-msg", func(t *testing.T) string {
		return shebang(interpreter(t, "bash"), "exec </dev/tty ; echo continued >&2")
	}, true, false},
	{"bash in the way of husky and commitizen", "prepare-commit-msg", func(t *testing.T) string {
		return shebang(interpreter(t, "bash"), "exec </dev/tty && cz || true")
	}, true, false},
}

// A hook that opens the terminal it does not have: when it fails the commit is not made and the sentence says the hook needs
// interaction, with the output of the hook opened for the user; when it goes on the commit is made and the sentence says so at
// Warn. In both, HEAD decides what was made.
func TestAHookThatOpensTheTerminalIsNamedAndHeadSaysWhatWasMade(t *testing.T) {
	linuxOnly(t)
	for _, tc := range ttyHooks {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dash && !isDash() {
				t.Skip("/bin/sh is not dash: `|| true` saves the hook there, and what it says was not measured here")
			}
			r := withHook(t, stagedOnly, tc.hook, tc.script(t))
			headBefore, commits := r.Head(), commitCount(r)
			f, res, seen := committedSeeing(t, r, "msg")

			if !strings.Contains(res.Output, "/dev/tty") {
				t.Fatalf("the output of the hook does not hold the line it printed: %q: the case proves nothing", res.Output)
			}
			if tc.made {
				want := "Committed " + short7(r.Head()) + " on main — a hook needed a terminal"
				if res.Outcome != OutcomeDone || f.g.footer != want || f.g.level != components.LevelWarning {
					t.Errorf("outcome %v, footer %q at %v, want a success saying %q at Warn", res.Outcome, f.g.footer, f.g.level, want)
				}
				if got := commitCount(r); got != commits+1 {
					t.Errorf("commits %d -> %d: the hook went on, git committed", commits, got)
				}
				// the output is one key away at least
				if len(openRequests(seen)) == 0 && !strings.Contains(footerBlock(f.m), hookOutputSaying) {
					t.Errorf("the output of the hook can be reached neither by itself nor by V:\n%s", footerBlock(f.m))
				}
				return
			}
			if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeCommitHookInteraction {
				t.Fatalf("outcome %v, refusal %q, want a failure with %s", res.Outcome, res.Refusal.Code, gitgraph.CodeCommitHookInteraction)
			}
			if f.g.footer != textNeedsInteraction || f.g.level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", f.g.footer, f.g.level, textNeedsInteraction)
			}
			if r.Head() != headBefore || commitCount(r) != commits {
				t.Error("a commit was made: the hook failed")
			}
			if f.m.commitDraft != "msg" {
				t.Errorf("the message was lost: draft %q", f.m.commitDraft)
			}
			src := theOnlyRequest(t, seen)
			if got := src.Name(); got != titleNeedsTerminal {
				t.Errorf("the document is named %q, want %q", got, titleNeedsTerminal)
			}
			if text := loadText(t, src); !strings.Contains(text, "/dev/tty") {
				t.Errorf("the document does not hold what the hook printed:\n%s", text)
			}
			if strings.Contains(f.g.footer, "/dev/tty") || strings.Contains(res.Detail, "/dev/tty") {
				t.Error("the words of the hook are in what the footer shows")
			}
		})
	}
}

// The hook that writes its own sentence about the terminal (and hides git's line) is an ordinary failed hook: no text of
// the hook is read as an interaction unless it is the line of ENXIO itself.
func TestAHookThatNamesTheTerminalInItsOwnWordsFailsLikeAnyHook(t *testing.T) {
	linuxOnly(t)
	for name, body := range map[string]string{
		"the token alone":           `echo "see /dev/tty for the prompt" >&2; exit 4`,
		"the phrase alone":          `echo "error: no such device or address" >&2; exit 4`,
		"a phrase cut on two lines": "echo \"cannot open /dev/tty: No such device\" >&2; echo \"or address\" >&2; exit 4",
		"its own sentence":          `echo "tty: unavailable" >&2; exit 4`,
	} {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, "pre-commit", shHook(body))
			commits := commitCount(r)
			f, res := committed(t, r, "msg")
			failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 4) — nothing was committed")
		})
	}
}

// A hook can print the line of ENXIO on purpose: it changes the sentence and never whether the commit was made. A hook that
// prints it and exits 0 has its commit made (HEAD advanced), and said as made; one that prints it and fails has none.
func TestALineAHookPrintsOnPurposeNeverDecidesWhetherTheCommitWasMade(t *testing.T) {
	linuxOnly(t)
	const line = `echo "hook: cannot open /dev/tty: No such device or address" >&2`
	t.Run("exit 0", func(t *testing.T) {
		r := withHook(t, stagedOnly, "pre-commit", shHook(line))
		commits := commitCount(r)
		f, res := committed(t, r, "msg")
		if res.Outcome != OutcomeDone || commitCount(r) != commits+1 {
			t.Fatalf("outcome %v, commits %d -> %d: HEAD says the commit was made", res.Outcome, commits, commitCount(r))
		}
		if want := "Committed " + short7(r.Head()) + " on main — a hook needed a terminal"; f.g.footer != want {
			t.Errorf("footer %q, want %q", f.g.footer, want)
		}
	})
	t.Run("exit 1", func(t *testing.T) {
		r := withHook(t, stagedOnly, "pre-commit", shHook(line+"; exit 1"))
		commits := commitCount(r)
		f, res := committed(t, r, "msg")
		failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookInteraction, textNeedsInteraction)
	})
}

// B3: a hook that reads its standard input sees the end of the file at once (git gives it /dev/null) and nothing blocks: the
// commit is made with the plain sentence, no interaction is said, and no key was waited for.
func TestAHookThatReadsStandardInputSeesItsEndAndDoesNotBlock(t *testing.T) {
	linuxOnly(t)
	for name, body := range map[string]string{
		"read":     `read x; echo "read rc=$?" >&2`,
		"cat":      `cat > .git/stdin.out; echo "cat read $(wc -c < .git/stdin.out) bytes" >&2`,
		"a loop":   `while read line; do echo "got $line" >&2; done; echo "loop over" >&2`,
		"a tty -s": `if [ -t 0 ]; then echo "stdin is a terminal" >&2; else echo "stdin is not a terminal" >&2; fi`,
	} {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, "pre-commit", shHook(body))
			commits := commitCount(r)
			f := typed(t, r, "msg")
			f.key("enter")
			if !f.started() {
				text, level := f.said()
				t.Fatalf("enter started no write (footer %q at %v)", text, level)
			}
			out := make(chan GitOpResultMsg, 1)
			work := f.run.work
			go func() { res, _ := work().(GitOpResultMsg); out <- res }()
			var res GitOpResultMsg
			select {
			case res = <-out:
			case <-time.After(20 * time.Second):
				f.m, _ = press(t, f.m, "esc") // the hook waits for an input nobody gives: stop it, and fail
				<-out
				t.Fatal("the hook waited for its standard input")
			}
			settleSeeing(t, f, res)
			if res.Outcome != OutcomeDone || commitCount(r) != commits+1 {
				t.Fatalf("outcome %v (%+v): a hook that reads its input sees the end of it and the commit is made", res.Outcome, res.Refusal)
			}
			if want := "Committed " + short7(r.Head()) + " on main"; f.g.footer != want || f.g.level != components.LevelInfo {
				t.Errorf("footer %q at %v, want the plain %q at Info: no terminal was asked for", f.g.footer, f.g.level, want)
			}
			if strings.Contains(res.Output, "stdin is a terminal") {
				t.Error("the hook was given a terminal as its input")
			}
			if name == "cat" {
				if b, err := os.ReadFile(r.Path(".git", "stdin.out")); err != nil || len(b) != 0 {
					t.Errorf("the hook read %d byte(s) from its input (%v), want 0", len(b), err)
				}
			}
		})
	}
}
