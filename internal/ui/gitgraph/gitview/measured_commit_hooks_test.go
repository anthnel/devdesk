package gitview

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// measuredHook is what `git commit --quiet --cleanup=whitespace --file=<message>` did when a hook of the repository ran
// (GG-33a, DEVDESK-935), as it did it. The facts are the dated measurement docs/measurements/2026-12-12-commit-hooks.md,
// taken with LC_ALL=C on Linux with git 2.47.3 and run by hand on raw git in throwaway repositories: the command is raw on
// purpose (the Commit profile of the executor neutralizes the hooks today, and a table of what git does is not a table of
// what the executor allows). Rules, the ones of the other measured tables (measured_commit_test.go):
//
//   - a row is added only after it was observed; a text the design needs and nobody measured is not in it. Nothing here was
//     measured on macOS or Windows, and no row of this table on a git other than 2.47.3 (the trace of 2.32.7 is in
//     internal/gitexec/measured_trace2_test.go);
//   - TestMeasuredHookTextsAreInTheMeasurement fails on a row whose section of the note does not hold its text, its exit code,
//     its facts and its trace, TestMeasuredHookTextsLeakNothing on a path or a name of the machine, and
//     TestMeasuredHookTextsReplayOnThisGit runs every row on the git of the machine and fails when it does otherwise;
//   - the trace is the (hook name, exit code) pairs trace2 gave for the top-level command, in the order of the events: it is
//     what the executor will read to say `pre-commit hook failed (exit 3)`, and it is a datum a hook can forge, never a proof.
type measuredHook struct {
	ID       string
	Scenario string
	// the repository: the files staged (the default is `s`), the configuration, the extra environment and where git is
	// started from
	Staged map[string]string
	Config [][2]string
	Env    []string
	Subdir string
	// HooksPath is the directory of the hooks when core.hooksPath names one (relative to the top of the work tree)
	HooksPath string
	Hooks     []hookFile

	// what git did
	Exit         int
	Stdout       string
	Stderr       string
	HeadMoved    bool
	IndexChanged bool // the digest of `ls-files --stage -z` differs after the command
	Committed    []string
	Message      string
	Trace        []measuredRun
	Anchors      []string
	// Minor is the minor version of git 2.x the row was measured on, 47 (2.47.3) when it is 0: the replay runs a row only on
	// that git and skips it on another.
	Minor int
}

// hookFile is a hook as the test writes it: `#!/bin/sh` and the body, unless Raw gives the whole file.
type hookFile struct {
	Name    string
	Body    string
	Raw     string
	NotExec bool
}

// measuredRun is one hook run as trace2 reports it: the name git gives and the exit code (143 for a hook a signal ended, -1
// for one git could not execute).
type measuredRun struct {
	Name string
	Code int
}

var measuredHooks = []measuredHook{
	{ID: "pre-commit-exit-3", Scenario: "a pre-commit that says why and exits 3",
		Hooks: []hookFile{{Name: "pre-commit", Body: `echo "pre says no" >&2; exit 3`}},
		Exit:  1, Stderr: "pre says no\n",
		Trace:   []measuredRun{{"pre-commit", 3}},
		Anchors: []string{"### pre-commit-exit-3"}},
	{ID: "pre-commit-killed-by-signal", Scenario: "a pre-commit that kills itself with SIGTERM",
		Hooks: []hookFile{{Name: "pre-commit", Body: `kill -TERM $$`}},
		Exit:  1, Stderr: "error: .git/hooks/pre-commit died of signal 15\n",
		Trace:   []measuredRun{{"pre-commit", 143}},
		Anchors: []string{"### pre-commit-killed-by-signal", "died of signal 15"}},
	{ID: "pre-commit-exit-143", Scenario: "a pre-commit that exits 143 by itself, which is what a SIGTERM looks like in trace2",
		Hooks: []hookFile{{Name: "pre-commit", Body: `exit 143`}},
		Exit:  1, Stderr: "",
		Trace:   []measuredRun{{"pre-commit", 143}},
		Anchors: []string{"### pre-commit-exit-143"}},
	{ID: "commit-msg-exit-2", Scenario: "a commit-msg that says why and exits 2",
		Hooks: []hookFile{{Name: "commit-msg", Body: `echo "cm says no" >&2; exit 2`}},
		Exit:  1, Stderr: "cm says no\n",
		Trace:   []measuredRun{{"commit-msg", 2}},
		Anchors: []string{"### commit-msg-exit-2"}},
	{ID: "prepare-commit-msg-exit-4", Scenario: "a prepare-commit-msg that exits 4 and says nothing",
		Hooks: []hookFile{{Name: "prepare-commit-msg", Body: `exit 4`}},
		Exit:  1, Stderr: "",
		Trace:   []measuredRun{{"prepare-commit-msg", 4}},
		Anchors: []string{"### prepare-commit-msg-exit-4"}},
	{ID: "post-commit-exit-5", Scenario: "a post-commit that says why and exits 5: the commit is made and git exits 0",
		Hooks: []hookFile{{Name: "post-commit", Body: `echo "post says no" >&2; exit 5`}},
		Exit:  0, Stderr: "post says no\n", HeadMoved: true,
		Trace:   []measuredRun{{"post-commit", 5}},
		Anchors: []string{"### post-commit-exit-5"}},
	{ID: "post-index-change-exit-1", Scenario: "a post-index-change that fails: git ignores it",
		Hooks: []hookFile{{Name: "post-index-change", Body: `echo "pic fails" >&2; exit 1`}},
		Exit:  0, Stderr: "pic fails\n", HeadMoved: true,
		Trace:   []measuredRun{{"post-index-change", 1}},
		Anchors: []string{"### post-index-change-exit-1"}},
	{ID: "reference-transaction-refuses", Scenario: "a reference-transaction that refuses the `prepared` state",
		Hooks: []hookFile{{Name: "reference-transaction", Body: `[ "$1" = prepared ] && { echo "rt refuses" >&2; exit 1; }; exit 0`}},
		Exit:  128, Stderr: "rt refuses\nfatal: ref updates aborted by hook\n",
		Trace:   []measuredRun{{"reference-transaction", 1}, {"reference-transaction", 0}},
		Anchors: []string{"### reference-transaction-refuses", "fatal: ref updates aborted by hook"}},
	{ID: "hook-not-executable", Scenario: "a pre-commit that is not executable",
		Hooks: []hookFile{{Name: "pre-commit", Body: `echo ran >&2`, NotExec: true}},
		Exit:  0, HeadMoved: true,
		Stderr: "hint: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable.\n" +
			"hint: You can disable this warning with `git config advice.ignoredHook false`.\n",
		Trace:   nil,
		Anchors: []string{"### hook-not-executable", "was ignored because it's not set as executable."}},
	// git 2.56.1 words the advice line with `git config set` (measured 2026-12-18); the first line did not change
	{ID: "hook-not-executable-git-2-56", Scenario: "a pre-commit that is not executable, on git 2.56.1", Minor: 56,
		Hooks: []hookFile{{Name: "pre-commit", Body: `echo ran >&2`, NotExec: true}},
		Exit:  0, HeadMoved: true,
		Stderr: "hint: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable.\n" +
			"hint: You can disable this warning with `git config set advice.ignoredHook false`.\n",
		Trace:   nil,
		Anchors: []string{"### hook-not-executable-git-2-56", "git config set advice.ignoredHook false"}},
	{ID: "hook-not-executable-advice-off", Scenario: "the same with advice.ignoredHook=false",
		Hooks:  []hookFile{{Name: "pre-commit", Body: `echo ran >&2`, NotExec: true}},
		Config: [][2]string{{"advice.ignoredHook", "false"}},
		Exit:   0, HeadMoved: true, Stderr: "",
		Anchors: []string{"### hook-not-executable-advice-off"}},
	{ID: "hook-bad-interpreter", Scenario: "a pre-commit whose shebang names a program that is not there",
		Hooks: []hookFile{{Name: "pre-commit", Raw: "#!/nonexistent/interp\n"}},
		Exit:  1, Stderr: "fatal: cannot exec '.git/hooks/pre-commit': No such file or directory\n",
		Trace:   []measuredRun{{"pre-commit", -1}},
		Anchors: []string{"### hook-bad-interpreter", "fatal: cannot exec '.git/hooks/pre-commit'"}},
	{ID: "hook-without-shebang", Scenario: "an executable pre-commit with no shebang",
		Hooks: []hookFile{{Name: "pre-commit", Raw: "echo \"no shebang ran\" >&2\n"}},
		Exit:  0, Stderr: "no shebang ran\n", HeadMoved: true,
		Trace:   []measuredRun{{"pre-commit", 0}},
		Anchors: []string{"### hook-without-shebang"}},
	{ID: "pre-commit-stages-a-file-and-fails", Scenario: "a pre-commit that stages a new file, edits a tracked one and exits 3",
		Hooks: []hookFile{{Name: "pre-commit", Body: `echo c > c; git add c; echo changed > b; exit 3`}},
		Exit:  1, Stderr: "", IndexChanged: true,
		Trace:   []measuredRun{{"pre-commit", 3}},
		Anchors: []string{"### pre-commit-stages-a-file-and-fails"}},
	{ID: "pre-commit-reformats-and-fails", Scenario: "a pre-commit that rewrites a staged file, creates another and exits 1",
		Staged: map[string]string{"a": "staged-a\n", "s": "s\n"},
		Hooks:  []hookFile{{Name: "pre-commit", Body: `echo "formatted by hook" > a; echo new > created; exit 1`}},
		Exit:   1, Stderr: "", IndexChanged: false,
		Trace:   []measuredRun{{"pre-commit", 1}},
		Anchors: []string{"### pre-commit-reformats-and-fails"}},
	{ID: "pre-commit-stages-a-file-and-succeeds", Scenario: "a pre-commit that stages another file and succeeds",
		Hooks: []hookFile{{Name: "pre-commit", Body: `echo c > c; git add c`}},
		Exit:  0, Stderr: "", HeadMoved: true, IndexChanged: true,
		Committed: []string{"c", "s"},
		Trace:     []measuredRun{{"pre-commit", 0}},
		Anchors:   []string{"### pre-commit-stages-a-file-and-succeeds"}},
	{ID: "commit-msg-rewrites-the-message", Scenario: "a commit-msg that rewrites the message file",
		Hooks: []hookFile{{Name: "commit-msg", Body: `echo "rewritten by hook" > "$1"`}},
		Exit:  0, Stderr: "", HeadMoved: true, Message: "rewritten by hook",
		Trace:   []measuredRun{{"commit-msg", 0}},
		Anchors: []string{"### commit-msg-rewrites-the-message"}},
	{ID: "all-six-hooks", Scenario: "the six hooks a commit runs, each printing a line on standard output and one on standard error",
		Hooks: []hookFile{
			{Name: "pre-commit", Body: `echo "OUT-pre-commit"; echo "ERR-pre-commit" >&2`},
			{Name: "prepare-commit-msg", Body: `echo "OUT-prepare-commit-msg"; echo "ERR-prepare-commit-msg" >&2`},
			{Name: "commit-msg", Body: `echo "OUT-commit-msg"; echo "ERR-commit-msg" >&2`},
			{Name: "post-commit", Body: `echo "OUT-post-commit"; echo "ERR-post-commit" >&2`},
			{Name: "reference-transaction", Body: `echo "OUT-reference-transaction"; echo "ERR-reference-transaction" >&2`},
			{Name: "post-index-change", Body: `echo "OUT-post-index-change"; echo "ERR-post-index-change" >&2`},
		},
		Exit: 0, HeadMoved: true,
		Stdout: "",
		Stderr: "OUT-post-index-change\nERR-post-index-change\nOUT-pre-commit\nERR-pre-commit\nOUT-prepare-commit-msg\nERR-prepare-commit-msg\n" +
			"OUT-commit-msg\nERR-commit-msg\n" +
			"OUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\n" +
			"OUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\n" +
			"OUT-reference-transaction\nERR-reference-transaction\nOUT-post-commit\nERR-post-commit\n",
		Trace: []measuredRun{{"post-index-change", 0}, {"pre-commit", 0}, {"prepare-commit-msg", 0}, {"commit-msg", 0},
			{"reference-transaction", 0}, {"reference-transaction", 0}, {"reference-transaction", 0}, {"reference-transaction", 0},
			{"reference-transaction", 0}, {"post-commit", 0}},
		Anchors: []string{"### all-six-hooks"}},
	{ID: "hook-output-with-escape-sequences-and-crlf", Scenario: "a pre-commit that prints a title sequence, a colour and two CRLF lines, then fails",
		Hooks: []hookFile{{Name: "pre-commit", Body: `printf '\033]0;pwn\007\033[31mred\033[0m\r\nline2\r\n' >&2; exit 1`}},
		Exit:  1, Stderr: "\x1b]0;pwn\a\x1b[31mred\x1b[0m\r\nline2\r\n",
		Trace:   []measuredRun{{"pre-commit", 1}},
		Anchors: []string{"### hook-output-with-escape-sequences-and-crlf"}},
	{ID: "glob-pathspec-in-a-hook", Scenario: "a pre-commit that lists the staged .go files with a glob",
		Staged: map[string]string{"x.go": "pkg\n"},
		Hooks:  []hookFile{{Name: "pre-commit", Body: `echo "seen: [$(git diff --cached --name-only -- "*.go" | tr "\n" " ")]" >&2`}},
		Exit:   0, Stderr: "seen: [x.go ]\n", HeadMoved: true,
		Trace:   []measuredRun{{"pre-commit", 0}},
		Anchors: []string{"### glob-pathspec-in-a-hook"}},
	{ID: "literal-pathspecs-blind-a-hook", Scenario: "the same hook with GIT_LITERAL_PATHSPECS=1 in the environment",
		Staged: map[string]string{"x.go": "pkg\n"},
		Env:    []string{"GIT_LITERAL_PATHSPECS=1"},
		Hooks:  []hookFile{{Name: "pre-commit", Body: `echo "seen: [$(git diff --cached --name-only -- "*.go" | tr "\n" " ")]" >&2`}},
		Exit:   0, Stderr: "seen: []\n", HeadMoved: true,
		Trace:   []measuredRun{{"pre-commit", 0}},
		Anchors: []string{"### literal-pathspecs-blind-a-hook"}},
	{ID: "protocols-off-in-a-hook", Scenario: "a pre-commit that asks a remote with GIT_ALLOW_PROTOCOL=none in the environment",
		Env:   []string{"GIT_ALLOW_PROTOCOL=none"},
		Hooks: []hookFile{{Name: "pre-commit", Body: `git ls-remote https://example.invalid/x.git 2>&1 | head -1 >&2`}},
		Exit:  0, Stderr: "fatal: transport 'https' not allowed\n", HeadMoved: true,
		Trace:   []measuredRun{{"pre-commit", 0}},
		Anchors: []string{"### protocols-off-in-a-hook", "fatal: transport 'https' not allowed"}},
	{ID: "hooks-path-relative-from-a-subdirectory", Scenario: "core.hooksPath=hk (relative), git started from a subdirectory of the work tree",
		Config: [][2]string{{"core.hooksPath", "hk"}}, HooksPath: "hk", Subdir: "sub",
		Hooks: []hookFile{{Name: "pre-commit", Body: `[ -f .git/HEAD ] && echo "cwd is the top of the work tree" >&2`}},
		Exit:  0, Stderr: "cwd is the top of the work tree\n", HeadMoved: true,
		Trace:   []measuredRun{{"pre-commit", 0}},
		Anchors: []string{"### hooks-path-relative-from-a-subdirectory"}},
}

const commitHooksMeasurementFile = "../../../../docs/measurements/2026-12-12-commit-hooks.md"

// sectionOf returns the text of the "### <id>" section of the note, up to the next heading of level 2 or 3.
func sectionOf(t *testing.T, doc, id string) string {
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

func traceSummary(runs []measuredRun) string {
	if len(runs) == 0 {
		return "(no hook event)"
	}
	parts := make([]string, len(runs))
	for i, r := range runs {
		parts[i] = r.Name + "=" + strconv.Itoa(r.Code)
	}
	return strings.Join(parts, ", ")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func TestMeasuredHookTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(commitHooksMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	if !strings.Contains(doc, "2.47.3") {
		t.Error("the note does not say which git the facts were measured on")
	}
	for _, m := range measuredHooks {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		sec := sectionOf(t, doc, m.ID)
		for _, text := range []string{m.Stdout, m.Stderr} {
			if text != "" && !strings.Contains(sec, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in its section of the note", m.ID, strconv.Quote(text))
			}
		}
		for _, line := range []string{
			fmt.Sprintf("exit code: %d", m.Exit),
			"head moved: " + yesNo(m.HeadMoved),
			"index changed: " + yesNo(m.IndexChanged),
			"trace: " + traceSummary(m.Trace),
		} {
			if !strings.Contains(sec, line) {
				t.Errorf("%s: its section of the note has no line %q", m.ID, line)
			}
		}
		if m.Message != "" && !strings.Contains(sec, strconv.Quote(m.Message)) {
			t.Errorf("%s: the message %s is not in its section of the note", m.ID, strconv.Quote(m.Message))
		}
		if len(m.Committed) > 0 && !strings.Contains(sec, "committed: "+strings.Join(m.Committed, ", ")) {
			t.Errorf("%s: its section of the note does not list what the commit holds (%v)", m.ID, m.Committed)
		}
		for _, h := range m.Hooks {
			body := h.Body
			if h.Raw != "" {
				body = h.Raw
			}
			if !strings.Contains(sec, strings.TrimRight(body, "\n")) {
				t.Errorf("%s: the text of the %s hook is not in its section of the note", m.ID, h.Name)
			}
		}
	}
	for _, id := range []string{"write-tree-rewrites-the-index", "locks-held-during-the-hooks"} {
		sectionOf(t, doc, id)
	}
}

// A measured text holds nothing of the machine: no home, no temporary folder, no name of the user.
func TestMeasuredHookTextsLeakNothing(t *testing.T) {
	bad := []string{"/home/", "/tmp/", "/var/", "/Users/", `C:\`, os.TempDir()}
	if u := os.Getenv("USER"); len(u) >= 4 {
		bad = append(bad, u)
	}
	if h := os.Getenv("HOME"); len(h) >= 4 {
		bad = append(bad, h)
	}
	for _, m := range measuredHooks {
		texts := []string{m.Stdout, m.Stderr, m.Message, m.Scenario}
		for _, h := range m.Hooks {
			texts = append(texts, h.Body, h.Raw)
		}
		texts = append(texts, m.Committed...)
		for _, r := range m.Trace {
			texts = append(texts, r.Name)
		}
		for _, text := range texts {
			for _, b := range bad {
				if b != "" && b != "/" && strings.Contains(text, b) {
					t.Errorf("%s holds %q: %s", m.ID, b, strconv.Quote(text))
				}
			}
		}
	}
}

// writeHookFile writes a hook of the table in a directory: executable unless the row says so.
func writeHookFile(t *testing.T, dir string, h hookFile) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := h.Raw
	if text == "" {
		text = "#!/bin/sh\n" + h.Body + "\n"
	}
	mode := os.FileMode(0o755)
	if h.NotExec {
		mode = 0o644
	}
	if err := os.WriteFile(filepath.Join(dir, h.Name), []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// topLevelHookRuns reads a trace2 event file: the hooks the top-level command started, in the order it started them, with the
// code each ended with. A hook a git of the hook started is not the command's, and a line of another session is ignored.
func topLevelHookRuns(t *testing.T, file string) []measuredRun {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatalf("no trace2 file: %v", err)
	}
	defer func() { _ = f.Close() }()
	type event struct {
		Event string `json:"event"`
		SID   string `json:"sid"`
		ID    int    `json:"child_id"`
		Class string `json:"child_class"`
		Hook  string `json:"hook_name"`
		Code  int    `json:"code"`
	}
	var top string
	names := map[int]string{}
	var order []int
	codes := map[int]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if top == "" && e.Event == "version" {
			top = e.SID
		}
		if e.SID != top {
			continue
		}
		switch {
		case e.Event == "child_start" && e.Class == "hook":
			names[e.ID] = e.Hook
			order = append(order, e.ID)
		case e.Event == "child_exit":
			if _, ok := names[e.ID]; ok {
				codes[e.ID] = e.Code
			}
		}
	}
	var runs []measuredRun
	for _, id := range order {
		runs = append(runs, measuredRun{Name: names[id], Code: codes[id]})
	}
	return runs
}

// A hook of the table, the commit it runs on the git of the machine, and what came of it.
func TestMeasuredHookTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t) // the harness's hooks are POSIX shell scripts, which no trap arms on Windows
	v := gitrepo.GitVersion(t)
	for _, m := range measuredHooks {
		t.Run(m.ID, func(t *testing.T) {
			if want := cmp.Or(m.Minor, 47); v.Major != 2 || v.Minor != want {
				t.Skipf("the row was measured on git 2.%d, this git is %s", want, v)
			}
			r := gitrepo.New(t)
			r.CommitFile("a", "1\n", "add a")
			r.CommitFile("b", "1\n", "add b")
			staged := m.Staged
			if staged == nil {
				staged = map[string]string{"s": "s\n"}
			}
			names := make([]string, 0, len(staged))
			for name := range staged {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				r.WriteFile(name, staged[name])
			}
			literalAdd(t, r, names...)
			for _, kv := range m.Config {
				r.SetConfig(kv[0], kv[1])
			}
			dir := filepath.Join(r.GitDir, "hooks")
			if m.HooksPath != "" {
				dir = r.Path(m.HooksPath)
			}
			for _, h := range m.Hooks {
				writeHookFile(t, dir, h)
			}
			if m.Subdir != "" {
				if err := os.MkdirAll(r.Path(m.Subdir), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			headBefore := r.Head()
			indexBefore := r.Git("ls-files", "--stage", "-z")
			message := filepath.Join(t.TempDir(), "MESSAGE")
			if err := os.WriteFile(message, []byte("msg\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			trace := filepath.Join(t.TempDir(), "trace2.json")
			env := append(identityEnv(r), "GIT_TRACE2_EVENT="+trace)
			env = append(env, m.Env...)
			args := []string{"-c", "maintenance.auto=false", "-c", "gc.auto=0"}
			if m.Subdir != "" {
				args = append(args, "-C", m.Subdir)
			}
			args = append(args, "commit", "--quiet", "--cleanup=whitespace", "--file="+message)
			res := r.TryWith(env, args...)

			if res.ExitCode != m.Exit {
				t.Errorf("exit code %d, measured %d\nstderr: %q", res.ExitCode, m.Exit, res.Stderr)
			}
			// the harness trims the final line breaks of what it returns: compare against the measured text trimmed the same way
			if got, want := res.Stderr, strings.TrimRight(m.Stderr, "\r\n"); got != want {
				t.Errorf("standard error %q, measured %q", got, want)
			}
			if got, want := res.Stdout, strings.TrimRight(m.Stdout, "\r\n"); got != want {
				t.Errorf("standard output %q, measured %q", got, want)
			}
			if moved := r.Head() != headBefore; moved != m.HeadMoved {
				t.Errorf("HEAD moved = %v, measured %v", moved, m.HeadMoved)
			}
			if changed := r.Git("ls-files", "--stage", "-z") != indexBefore; changed != m.IndexChanged {
				t.Errorf("the staged files changed = %v, measured %v", changed, m.IndexChanged)
			}
			if m.HeadMoved {
				if m.Committed != nil {
					got := strings.Fields(r.Git("diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD"))
					slices.Sort(got)
					if !slices.Equal(got, m.Committed) {
						t.Errorf("the commit holds %v, measured %v", got, m.Committed)
					}
				}
				if m.Message != "" {
					if got := strings.TrimSpace(r.Git("log", "-1", "--format=%B")); got != m.Message {
						t.Errorf("the commit message is %q, measured %q", got, m.Message)
					}
				}
			}
			if got := traceSummary(topLevelHookRuns(t, trace)); got != traceSummary(m.Trace) {
				t.Errorf("trace2 says %s, measured %s", got, traceSummary(m.Trace))
			}
		})
	}
}

// write-tree is a write, not a read: it takes index.lock, rewrites the index and runs post-index-change, where
// `ls-files --stage` writes nothing. This is why the plan reads the staged files with the second and never with the first.
func TestMeasuredHookWriteTreeRewritesTheIndex(t *testing.T) {
	skipNoSentinel(t)
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the facts were measured on git 2.47.3, this git is %s", v)
	}
	r := gitrepo.New(t)
	r.WriteFile("s", "s\n")
	literalAdd(t, r, "s")
	log := filepath.Join(t.TempDir(), "post-index-change.log")
	r.WriteHook("post-index-change", "#!/bin/sh\necho \"$*\" >> '"+log+"'\n")
	index := filepath.Join(r.GitDir, "index")
	stat := func() os.FileInfo {
		fi, err := os.Stat(index)
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	ran := func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			return ""
		}
		return string(b)
	}

	before := stat()
	r.Git("ls-files", "--stage", "-z")
	if !os.SameFile(before, stat()) {
		t.Error("ls-files --stage rewrote the index")
	}
	if got := ran(); got != "" {
		t.Errorf("ls-files --stage ran post-index-change: %q", got)
	}

	r.Git("write-tree")
	if os.SameFile(before, stat()) {
		t.Error("write-tree left the index as it was: it is measured to rewrite it")
	}
	if got := ran(); got != "0 0\n" {
		t.Errorf("post-index-change ran with %q, measured %q", got, "0 0\n")
	}

	lock := filepath.Join(r.GitDir, "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.Try("write-tree")
	if res.ExitCode != 128 || !strings.Contains(res.Stderr, "index.lock': File exists.") {
		t.Errorf("write-tree under an index.lock: exit %d, %q; measured 128 and the lock text", res.ExitCode, res.Stderr)
	}
}

// Which lock files exist while a hook runs: none for the four hooks of the plan, and the reference locks for
// reference-transaction, which is why a group killed in the middle of that one leaves HEAD.lock behind.
func TestMeasuredHookLocksHeldDuringTheHooks(t *testing.T) {
	skipNoSentinel(t)
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the facts were measured on git 2.47.3, this git is %s", v)
	}
	r := gitrepo.New(t)
	r.WriteFile("s", "s\n")
	literalAdd(t, r, "s")
	log := filepath.Join(t.TempDir(), "locks.log")
	body := `echo "$(basename "$0") $*: $(cd "$(git rev-parse --absolute-git-dir)" && find . -name "*.lock" | sort | tr "\n" " ")" >> '` + log + `'`
	for _, name := range []string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"} {
		writeHookFile(t, filepath.Join(r.GitDir, "hooks"), hookFile{Name: name, Body: body})
	}
	message := filepath.Join(t.TempDir(), "MESSAGE")
	if err := os.WriteFile(message, []byte("msg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.TryWith(identityEnv(r), "-c", "maintenance.auto=false", "-c", "gc.auto=0", "commit", "--quiet", "--cleanup=whitespace", "--file="+message)
	if res.Err != nil {
		t.Fatalf("commit: %v\n%s", res.Err, res.Stderr)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"post-index-change 0 0: ",
		"pre-commit : ",
		"prepare-commit-msg .git/COMMIT_EDITMSG message: ",
		"commit-msg .git/COMMIT_EDITMSG: ",
		"reference-transaction prepared: ./HEAD.lock ./refs/heads/main.lock ",
		"reference-transaction committed: ",
		"reference-transaction aborted: ./AUTO_MERGE.lock ./packed-refs.lock ",
		"reference-transaction prepared: ./AUTO_MERGE.lock ./packed-refs.lock ",
		"reference-transaction committed: ",
		"post-commit : ",
	}
	got := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if !slices.Equal(got, want) {
		t.Errorf("locks held while the hooks ran:\n got %q\nwant %q", got, want)
	}
}
