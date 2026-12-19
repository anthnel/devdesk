package gitexec

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The dated measurements of GG-33b (DEVDESK-938, step 0), docs/measurements/2026-12-19-commit-stop.md, taken on Linux with
// git 2.47.3 and LC_ALL=C: what a commit does when its context ends (the esc of the git view) while one of its hooks runs,
// and what a hook that asks for a terminal is told. They are facts about git and about the process control of this package
// (SIGTERM to the group, termGrace, SIGKILL, waitDelay), and they decide the design: nothing here is a behaviour of the product
// that someone chose. The tables hold NO production type on purpose; only the executor signals anything, through the end of the
// context of a real Run (the harness is measured_commit_stop_support_test.go).
//
// Rules, the ones of the other measured tables (measured_commit_hooks_test.go of the git view):
//
//   - a row is added only after it was observed; a text the design needs and nobody measured is not in it. Nothing here was
//     measured on macOS or Windows (a Windows commit ends with its job object, there is no polite signal), and no row on a git
//     other than 2.47.3;
//   - TestMeasuredStopTextsAreInTheMeasurement fails on a row whose section of the note does not hold its facts,
//     TestMeasuredStopTextsLeakNothing on a path or a name of the machine, and TestMeasuredStopRowsReplayOnThisGit and
//     TestMeasuredTerminalTextsReplayOnThisGit run every row on the git of the machine and fail when it does otherwise;
//   - the trace is what Run read of the trace2 file of git (Result.Hooks): an event a hook can forge, never a proof, and the
//     only trace there is (the file is private to Run and removed with it).

// stopCase says what the hook of a measurement does and how the context ends.
type stopCase struct {
	// Hook is the name of the hook file that blocks.
	Hook string
	// State is, for reference-transaction only, the state the hook blocks on (git calls it several times per commit; it
	// blocks on the first call with this state and lets every other go).
	State string
	// IgnoreTerm makes the hook (and so its children) ignore SIGTERM: only SIGKILL after the grace ends them.
	IgnoreTerm bool
	// Escape makes the hook start a second sleeping child in a session of its own (setsid): it leaves the group.
	Escape bool
	// NoGrace sets termGrace to 0 for the case: the SIGTERM is followed at once by the SIGKILL.
	NoGrace bool
	// StageInHook makes the hook stage a new file and change a tracked one before it blocks.
	StageInHook bool
	// Detach makes the hook leave a sleeping child on the output and exit 0 at once: git finishes (the commit is made)
	// while the output is still held, and the test cancels the context 400 ms later, after git has exited.
	Detach bool
}

// measuredStopHook is a hook run as Run read it from the trace of git.
type measuredStopHook struct {
	Name  string
	Code  int
	Ended bool
}

func stopHooksSummary(hs []measuredStopHook) string {
	if len(hs) == 0 {
		return "(no hook event)"
	}
	parts := make([]string, len(hs))
	for i, h := range hs {
		if h.Ended {
			parts[i] = fmt.Sprintf("%s=%d", h.Name, h.Code)
		} else {
			parts[i] = h.Name + "=not ended"
		}
	}
	return strings.Join(parts, ", ")
}

func stopListSummary(l []string) string {
	if len(l) == 0 {
		return "(none)"
	}
	return strings.Join(l, ", ")
}

// measuredStop is what Run did, and what was left, when the context of a commit ended while a hook ran.
type measuredStop struct {
	ID       string
	Scenario string
	Case     stopCase

	// what Run returned
	Err     string // the class of the error: canceled, exit N, nil
	Exit    int    // Result.ExitCode: -1 for a git a signal ended
	Started bool   // Result.CommandStarted
	Hooks   []measuredStopHook
	Stderr  string
	// StdoutHas is a text the standard output holds (git's summary line of a commit it finished: its hash is not kept); the
	// output of every other row is empty, since git never got to print it.
	StdoutHas string

	// what the repository and the processes were afterwards
	HeadMoved, IndexChanged, StatusChanged bool
	LocksAtStop, LocksLeft                 []string
	// Slow says the stop took more than a second: the grace ran out (SIGKILL) or Run waited for an output a process outside
	// the group still held (waitDelay).
	Slow bool
	// HookGone and ChildGone: the hook's shell and the sleeping child it started in its group were gone when Run returned.
	HookGone, ChildGone bool
	// EscapedSurvives says the child the hook started in a session of its own was still running.
	EscapedSurvives bool

	Anchors []string
}

var measuredStops = []measuredStop{
	{ID: "post-index-change", Scenario: "esc while post-index-change runs, the first hook of a commit",
		Case: stopCase{Hook: "post-index-change"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:    []measuredStopHook{{"post-index-change", 0, false}},
		Stderr:   "hook post-index-change running\n",
		HookGone: true, ChildGone: true,
		Anchors: []string{"### post-index-change"}},
	{ID: "pre-commit", Scenario: "esc while pre-commit runs",
		Case: stopCase{Hook: "pre-commit"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:    []measuredStopHook{{"pre-commit", 0, false}},
		Stderr:   "hook pre-commit running\n",
		HookGone: true, ChildGone: true,
		Anchors: []string{"### pre-commit"}},
	{ID: "prepare-commit-msg", Scenario: "esc while prepare-commit-msg runs",
		Case: stopCase{Hook: "prepare-commit-msg"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:    []measuredStopHook{{"prepare-commit-msg", 0, false}},
		Stderr:   "hook prepare-commit-msg running\n",
		HookGone: true, ChildGone: true,
		Anchors: []string{"### prepare-commit-msg"}},
	{ID: "commit-msg", Scenario: "esc while commit-msg runs",
		Case: stopCase{Hook: "commit-msg"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:    []measuredStopHook{{"commit-msg", 0, false}},
		Stderr:   "hook commit-msg running\n",
		HookGone: true, ChildGone: true,
		Anchors: []string{"### commit-msg"}},
	{ID: "reference-transaction-prepared", Scenario: "esc while reference-transaction runs in the prepared state, with HEAD.lock and the branch lock held",
		Case: stopCase{Hook: "reference-transaction", State: "prepared"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:       []measuredStopHook{{"reference-transaction", 0, false}},
		Stderr:      "hook reference-transaction running\n",
		LocksAtStop: []string{"./HEAD.lock", "./refs/heads/main.lock"},
		HookGone:    true, ChildGone: true,
		Anchors: []string{"### reference-transaction-prepared"}},
	{ID: "reference-transaction-committed", Scenario: "esc while reference-transaction runs in the committed state: the branch has moved",
		Case: stopCase{Hook: "reference-transaction", State: "committed"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:     []measuredStopHook{{"reference-transaction", 0, true}, {"reference-transaction", 0, false}},
		Stderr:    "hook reference-transaction running\n",
		HeadMoved: true, StatusChanged: true,
		HookGone: true, ChildGone: true,
		Anchors: []string{"### reference-transaction-committed"}},
	{ID: "post-commit", Scenario: "esc while post-commit runs: the commit is made",
		Case: stopCase{Hook: "post-commit"},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:     []measuredStopHook{{"post-commit", 0, false}},
		Stderr:    "hook post-commit running\n",
		HeadMoved: true, StatusChanged: true,
		HookGone: true, ChildGone: true,
		Anchors: []string{"### post-commit"}},
	{ID: "pre-commit-stages-a-file", Scenario: "esc while pre-commit runs after it staged a new file and edited a tracked one",
		Case: stopCase{Hook: "pre-commit", StageInHook: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:        []measuredStopHook{{"pre-commit", 0, false}},
		Stderr:       "hook pre-commit running\n",
		IndexChanged: true, StatusChanged: true,
		HookGone: true, ChildGone: true,
		Anchors: []string{"### pre-commit-stages-a-file"}},
	{ID: "pre-commit-ignores-sigterm", Scenario: "esc while a pre-commit that ignores SIGTERM runs: SIGKILL after the grace",
		Case: stopCase{Hook: "pre-commit", IgnoreTerm: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:  []measuredStopHook{{"pre-commit", 0, false}},
		Stderr: "hook pre-commit running\n",
		Slow:   true, HookGone: true, ChildGone: true,
		Anchors: []string{"### pre-commit-ignores-sigterm"}},
	{ID: "reference-transaction-committed-ignores-sigterm", Scenario: "esc while a reference-transaction (committed) that ignores SIGTERM runs",
		Case: stopCase{Hook: "reference-transaction", State: "committed", IgnoreTerm: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:     []measuredStopHook{{"reference-transaction", 0, true}, {"reference-transaction", 0, false}},
		Stderr:    "hook reference-transaction running\n",
		HeadMoved: true, StatusChanged: true,
		Slow: true, HookGone: true, ChildGone: true,
		Anchors: []string{"### reference-transaction-committed-ignores-sigterm"}},
	{ID: "pre-commit-child-leaves-the-group", Scenario: "esc while a pre-commit runs that started a child in a session of its own",
		Case: stopCase{Hook: "pre-commit", Escape: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:  []measuredStopHook{{"pre-commit", 0, false}},
		Stderr: "hook pre-commit running\n",
		Slow:   true, HookGone: true, ChildGone: true, EscapedSurvives: true,
		Anchors: []string{"### pre-commit-child-leaves-the-group"}},
	{ID: "post-commit-esc-after-git-exited", Scenario: "esc after git exited: the post-commit left a child on the output and exited 0, the commit is made",
		Case: stopCase{Hook: "post-commit", Detach: true},
		Err:  "canceled", Exit: 0, Started: true,
		Hooks:     []measuredStopHook{{"post-commit", 0, true}},
		Stderr:    "hook post-commit running\n",
		StdoutHas: "] the commit esc stops\n 1 file changed, 1 insertion(+)\n create mode 100644 commit-staged.txt\n",
		HeadMoved: true, StatusChanged: true,
		Slow: true, HookGone: true, ChildGone: false,
		Anchors: []string{"### post-commit-esc-after-git-exited"}},
	{ID: "reference-transaction-prepared-term-and-kill-at-once", Scenario: "SIGTERM followed at once by SIGKILL (grace 0) while reference-transaction holds the reference locks",
		Case: stopCase{Hook: "reference-transaction", State: "prepared", NoGrace: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:       []measuredStopHook{{"reference-transaction", 0, false}},
		Stderr:      "hook reference-transaction running\n",
		LocksAtStop: []string{"./HEAD.lock", "./refs/heads/main.lock"},
		LocksLeft:   []string{"./HEAD.lock", "./refs/heads/main.lock"},
		HookGone:    true, ChildGone: true,
		Anchors: []string{"### reference-transaction-prepared-term-and-kill-at-once"}},
	{ID: "reference-transaction-committed-term-and-kill-at-once", Scenario: "SIGTERM followed at once by SIGKILL (grace 0) while reference-transaction (committed) runs",
		Case: stopCase{Hook: "reference-transaction", State: "committed", NoGrace: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:     []measuredStopHook{{"reference-transaction", 0, true}, {"reference-transaction", 0, false}},
		Stderr:    "hook reference-transaction running\n",
		HeadMoved: true, StatusChanged: true,
		HookGone: true, ChildGone: true,
		Anchors: []string{"### reference-transaction-committed-term-and-kill-at-once"}},
	{ID: "pre-commit-term-and-kill-at-once", Scenario: "SIGTERM followed at once by SIGKILL (grace 0) while pre-commit runs",
		Case: stopCase{Hook: "pre-commit", NoGrace: true},
		Err:  "canceled", Exit: -1, Started: true,
		Hooks:    []measuredStopHook{{"pre-commit", 0, false}},
		Stderr:   "hook pre-commit running\n",
		HookGone: true, ChildGone: true,
		Anchors: []string{"### pre-commit-term-and-kill-at-once"}},
}

// measuredTerminal is what a hook of a commit that asks for the terminal is told, per interpreter. The hook runs under Run,
// which gives git a session of its own (no controlling terminal): /dev/tty cannot be opened (ENXIO). Interp is the program
// looked up on this machine ("" for /bin/sh, which must be dash here); the shebang is built from it.
type measuredTerminal struct {
	ID       string
	Scenario string
	Interp   string
	Shebang  string // "{bin}" stands for the path of Interp
	Body     string
	// the outcome of the commit and of the hook
	Err      string // nil, or exit 1: git exits 1 for a hook that failed
	Made     bool
	HookCode int
	// Stderr is the whole standard error when it holds nothing of the machine; Line is the whole line the recognition rule
	// of the plan reads (the token /dev/tty and the ENXIO phrase, case aside).
	Stderr  string
	Line    string
	Anchors []string
}

var measuredTerminals = []measuredTerminal{
	{ID: "dash-opens-the-terminal", Scenario: "dash: `exec </dev/tty`, the failed redirection of a special builtin ends the hook",
		Shebang: "#!/bin/sh", Body: "exec </dev/tty\n",
		Err: "exit 1", HookCode: 2,
		Stderr:  ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address",
		Anchors: []string{"### dash-opens-the-terminal"}},
	{ID: "dash-writes-the-terminal", Scenario: "dash: `echo hi >/dev/tty`",
		Shebang: "#!/bin/sh", Body: "echo hi >/dev/tty\n",
		Err: "exit 1", HookCode: 2,
		Stderr:  ".git/hooks/prepare-commit-msg: 2: cannot create /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: 2: cannot create /dev/tty: No such device or address",
		Anchors: []string{"### dash-writes-the-terminal"}},
	{ID: "dash-opens-the-terminal-or-true", Scenario: "dash: `exec </dev/tty || true` still ends the hook",
		Shebang: "#!/bin/sh", Body: "exec </dev/tty || true\n",
		Err: "exit 1", HookCode: 2,
		Stderr:  ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address",
		Anchors: []string{"### dash-opens-the-terminal-or-true"}},
	{ID: "bash-opens-the-terminal", Scenario: "bash: `exec </dev/tty` as the last command: the hook exits with the status of the failed redirection",
		Interp: "bash", Shebang: "#!{bin}", Body: "exec </dev/tty\n",
		Err: "exit 1", HookCode: 1,
		Stderr:  ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address",
		Anchors: []string{"### bash-opens-the-terminal"}},
	{ID: "bash-goes-on", Scenario: "bash: `exec </dev/tty` followed by another command: bash goes on, the commit is made",
		Interp: "bash", Shebang: "#!{bin}", Body: "exec </dev/tty\necho continued >&2\n",
		Err: "nil", Made: true, HookCode: 0,
		Stderr:  ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\ncontinued\n",
		Line:    ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address",
		Anchors: []string{"### bash-goes-on"}},
	{ID: "bash-commitizen-style", Scenario: "bash: `exec </dev/tty && cz || true`, the pattern of husky and commitizen: the commit is made",
		Interp: "bash", Shebang: "#!{bin}", Body: "exec </dev/tty && cz || true\n",
		Err: "nil", Made: true, HookCode: 0,
		Stderr:  ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address",
		Anchors: []string{"### bash-commitizen-style"}},
	{ID: "zsh-opens-the-terminal", Scenario: "zsh: `exec </dev/tty`, the phrase is in lower case",
		Interp: "zsh", Shebang: "#!{bin}", Body: "exec </dev/tty\n",
		Err: "exit 1", HookCode: 1,
		Stderr:  ".git/hooks/prepare-commit-msg:2: no such device or address: /dev/tty\n",
		Line:    ".git/hooks/prepare-commit-msg:2: no such device or address: /dev/tty",
		Anchors: []string{"### zsh-opens-the-terminal"}},
	{ID: "busybox-opens-the-terminal", Scenario: "busybox sh: `exec </dev/tty`",
		Interp: "busybox", Shebang: "#!{bin} sh", Body: "exec </dev/tty\n",
		Err: "exit 1", HookCode: 1,
		Stderr:  ".git/hooks/prepare-commit-msg: line 2: can't open /dev/tty: No such device or address\n",
		Line:    ".git/hooks/prepare-commit-msg: line 2: can't open /dev/tty: No such device or address",
		Anchors: []string{"### busybox-opens-the-terminal"}},
	{ID: "python-opens-the-terminal", Scenario: "python3: `open('/dev/tty')`, a traceback whose last line carries the rule",
		Interp: "python3", Shebang: "#!/usr/bin/env python3", Body: "open('/dev/tty')\n",
		Err: "exit 1", HookCode: 1,
		Line:    "OSError: [Errno 6] No such device or address: '/dev/tty'",
		Anchors: []string{"### python-opens-the-terminal"}},
	{ID: "node-opens-the-terminal", Scenario: "node: `fs.openSync('/dev/tty')`, a stack whose error line carries the rule",
		Interp: "node", Shebang: "#!/usr/bin/env node", Body: "require('fs').openSync('/dev/tty','r')\n",
		Err: "exit 1", HookCode: 1,
		Line:    "Error: ENXIO: no such device or address, open '/dev/tty'",
		Anchors: []string{"### node-opens-the-terminal"}},
	{ID: "dash-reads-standard-input", Scenario: "dash: `read x`, the standard input of a commit hook is /dev/null: end of file at once, nothing blocks",
		Shebang: "#!/bin/sh", Body: "read x\necho \"read rc=$?\" >&2\n",
		Err: "nil", Made: true, HookCode: 0,
		Stderr:  "read rc=1\n",
		Anchors: []string{"### dash-reads-standard-input"}},
}

const commitStopMeasurementFile = "../../docs/measurements/2026-12-19-commit-stop.md"

// stopSectionOf returns the text of the "### <id>" section of the note, up to the next heading of level 2 or 3.
func stopSectionOf(t *testing.T, doc, id string) string {
	t.Helper()
	head := "### " + id + "\n"
	i := strings.Index(doc, head)
	if i < 0 {
		t.Fatalf("the note has no section %q", "### "+id)
	}
	rest := doc[i+len(head):]
	end := len(rest)
	for _, mark := range []string{"\n### ", "\n## "} {
		if j := strings.Index(rest, mark); j >= 0 && j < end {
			end = j
		}
	}
	return rest[:end]
}

func stopYesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func stopSpeed(slow bool) string {
	if slow {
		return "slow"
	}
	return "fast"
}

func TestMeasuredStopTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(commitStopMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	if !strings.Contains(doc, "2.47.3") {
		t.Error("the note does not say which git the facts were measured on")
	}
	for _, m := range measuredStops {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		sec := stopSectionOf(t, doc, m.ID)
		hook := "hook: " + m.Case.Hook
		if m.Case.State != "" {
			hook += " (state " + m.Case.State + ")"
		}
		lines := []string{
			hook,
			"result: " + m.Err,
			fmt.Sprintf("exit code: %d", m.Exit),
			"command started: " + stopYesNo(m.Started),
			"trace: " + stopHooksSummary(m.Hooks),
			"head moved: " + stopYesNo(m.HeadMoved),
			"index changed: " + stopYesNo(m.IndexChanged),
			"status changed: " + stopYesNo(m.StatusChanged),
			"locks when the hook blocked: " + stopListSummary(m.LocksAtStop),
			"locks left after the stop: " + stopListSummary(m.LocksLeft),
			"stop: " + stopSpeed(m.Slow),
			"hook shell gone: " + stopYesNo(m.HookGone),
			"hook child gone: " + stopYesNo(m.ChildGone),
		}
		if m.Case.Escape {
			lines = append(lines, "child outside the group survives: "+stopYesNo(m.EscapedSurvives))
		}
		for _, line := range lines {
			if !strings.Contains(sec, line) {
				t.Errorf("%s: its section of the note has no line %q", m.ID, line)
			}
		}
		if m.Stderr != "" && !strings.Contains(sec, "standard error: "+strconv.Quote(m.Stderr)) {
			t.Errorf("%s: the standard error %s is not in its section of the note", m.ID, strconv.Quote(m.Stderr))
		}
		if m.StdoutHas != "" && !strings.Contains(sec, "standard output ends with: "+strconv.Quote(m.StdoutHas)) {
			t.Errorf("%s: the standard output %s is not in its section of the note", m.ID, strconv.Quote(m.StdoutHas))
		}
	}
	for _, m := range measuredTerminals {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		sec := stopSectionOf(t, doc, m.ID)
		for _, line := range []string{
			"result: " + m.Err,
			"commit made: " + stopYesNo(m.Made),
			fmt.Sprintf("hook code in the trace: %d", m.HookCode),
			"hook: " + strings.TrimRight(m.Shebang+" / "+strings.ReplaceAll(strings.TrimRight(m.Body, "\n"), "\n", " ; "), " "),
		} {
			if !strings.Contains(sec, line) {
				t.Errorf("%s: its section of the note has no line %q", m.ID, line)
			}
		}
		if m.Stderr != "" && !strings.Contains(sec, "standard error: "+strconv.Quote(m.Stderr)) {
			t.Errorf("%s: the standard error %s is not in its section of the note", m.ID, strconv.Quote(m.Stderr))
		}
		if m.Line != "" && !strings.Contains(sec, "line read by the rule: "+strconv.Quote(m.Line)) {
			t.Errorf("%s: the line %s is not in its section of the note", m.ID, strconv.Quote(m.Line))
		}
	}
	for _, id := range []string{"standard-input-of-a-hook-is-dev-null", "the-terminal-of-devdesk-under-a-pty"} {
		stopSectionOf(t, doc, id)
	}
}

// A measured text holds nothing of the machine: no home, no temporary folder, no name of the user.
func TestMeasuredStopTextsLeakNothing(t *testing.T) {
	bad := []string{"/home/", "/tmp/", "/var/", "/Users/", `C:\`, os.TempDir()}
	if u := os.Getenv("USER"); len(u) >= 4 {
		bad = append(bad, u)
	}
	if h := os.Getenv("HOME"); len(h) >= 4 {
		bad = append(bad, h)
	}
	check := func(id string, texts ...string) {
		for _, text := range texts {
			for _, b := range bad {
				if b != "" && b != "/" && strings.Contains(text, b) {
					t.Errorf("%s holds %q: %s", id, b, strconv.Quote(text))
				}
			}
		}
	}
	for _, m := range measuredStops {
		texts := []string{m.Scenario, m.Stderr, m.StdoutHas}
		for _, h := range m.Hooks {
			texts = append(texts, h.Name)
		}
		check(m.ID, texts...)
		check(m.ID, m.LocksAtStop...)
		check(m.ID, m.LocksLeft...)
	}
	for _, m := range measuredTerminals {
		check(m.ID, m.Scenario, m.Shebang, m.Body, m.Stderr, m.Line)
	}
}
