package gitexec

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// Which hook ran, and what it said (GG-33a, DEVDESK-935, step 2). git exits 1 whatever the code of a failed hook, and 0
// when `post-commit` fails (measured, git 2.47.3, 2026-12-12), so the name and the code of a hook are read from the trace2
// event stream: the executor sets GIT_TRACE2_EVENT for the Commit profile, to a file of the private directory the message
// file is in, reads it once git is gone (at most 1 MiB), and gives Result.Hooks. It is indicative: a hook sees the
// variable and can write to the file, so the text says what the hook did, never whether the commit exists (HEAD does).
// The contract the tests hold, for the code to be written against:
//
//	type HookRun struct { Name string; Code int; Ended bool }
//	const HookConfigured = "configured"
//	var CommitHookNames = [...]string{...}                     // the six hooks a commit runs
//	func parseHookTrace(r io.Reader, max int) []HookRun       // pure; reads at most max bytes
//	Result.Hooks []HookRun                                     // filled for the Commit profile only
//
//   - the session is the one of the first event of the stream (git writes `version` first, with its `sid`): an event of
//     another sid, a nested `parent/child` one included (a hook that runs git, git's own `maintenance`), is not ours;
//   - a run is a `child_start` with `child_class` "hook" in the session, and the `child_exit` of the same `child_id`
//     gives its code (a code of 128 + n is a signal: 143 is SIGTERM); a start with no exit is `Ended: false`, Code 0;
//     the runs are in the order they started, one entry per run (reference-transaction runs several times), at most 32;
//   - the name is `hook_name`, else (git of before 2.36 may not have it: NOT measured) the base name of `argv[0]`; a name
//     that is not in CommitHookNames, whatever it holds, is HookConfigured: a name from a repository never reaches a
//     sentence;
//   - a line that is not a JSON object is skipped and the others are kept; nothing panics, nothing is an error.

// The lines below are verbatim from git 2.47.3, trimmed to the four events the parser reads (version, child_start,
// child_exit, exit): the other events (regions, data, cmd_ancestry...) hold paths of the machine and say nothing here.
const (
	sidPre     = "20261212T211055.176495Z-He31c0ff0-P0005eb2a"
	traceExit3 = `{"event":"version","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.176539Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.177390Z","file":"run-command.c","line":733,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.178145Z","file":"run-command.c","line":989,"child_id":0,"pid":387883,"code":3,"t_rel":0.000754}
{"event":"exit","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.178174Z","file":"git.c","line":752,"t_abs":0.001818,"code":1}
`

	sidPost = "20261212T211102.818219Z-He31c0ff0-P0005ec01"
	// post-commit exits 5 and git exits 0; git's own `maintenance` child (class "?") and the nested sessions of two git
	// commands the hook ran (sid `parent/child`) are in the stream
	tracePost5 = `{"event":"version","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.818262Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.819495Z","file":"run-command.c","line":733,"child_id":0,"child_class":"?","use_shell":false,"argv":["git","maintenance","run","--auto","--quiet","--detach"]}
{"event":"exit","sid":"` + sidPost + `/20261212T211102.820444Z-He31c0ff0-P0005ec02","thread":"main","time":"2026-12-12T21:11:02.820787Z","file":"setup.c","line":1998,"t_abs":0.000482,"code":0}
{"event":"child_exit","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.820993Z","file":"run-command.c","line":989,"child_id":0,"pid":388098,"code":0,"t_rel":0.001494}
{"event":"child_start","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.821027Z","file":"run-command.c","line":733,"child_id":1,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}
{"event":"exit","sid":"` + sidPost + `/20261212T211102.821113Z-He31c0ff0-P0005ec05","thread":"main","time":"2026-12-12T21:11:02.821113Z","file":"git.c","line":752,"t_abs":0.000814,"code":0}
{"event":"exit","sid":"` + sidPost + `/20261212T211102.822739Z-He31c0ff0-P0005ec05","thread":"main","time":"2026-12-12T21:11:02.823480Z","file":"git.c","line":752,"t_abs":0.000851,"code":0}
{"event":"child_exit","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.823894Z","file":"run-command.c","line":989,"child_id":1,"pid":388100,"code":5,"t_rel":0.002861}
{"event":"exit","sid":"` + sidPost + `","thread":"main","time":"2026-12-12T21:11:02.823959Z","file":"git.c","line":752,"t_abs":0.005976,"code":0}
`

	sidSig      = "20261212T211102.843208Z-He31c0ff0-P0005ec10"
	traceSignal = `{"event":"version","sid":"` + sidSig + `","thread":"main","time":"2026-12-12T21:11:02.843250Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"` + sidSig + `","thread":"main","time":"2026-12-12T21:11:02.844395Z","file":"run-command.c","line":733,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"` + sidSig + `","thread":"main","time":"2026-12-12T21:11:02.845217Z","file":"run-command.c","line":989,"child_id":0,"pid":388113,"code":143,"t_rel":0.000822}
{"event":"exit","sid":"` + sidSig + `","thread":"main","time":"2026-12-12T21:11:02.845233Z","file":"git.c","line":752,"t_abs":0.002179,"code":1}
`

	sidMsg      = "20261212T211102.851878Z-He31c0ff0-P0005ec17"
	traceCommit = `{"event":"version","sid":"` + sidMsg + `","thread":"main","time":"2026-12-12T21:11:02.851900Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"` + sidMsg + `","thread":"main","time":"2026-12-12T21:11:02.852595Z","file":"run-command.c","line":733,"child_id":0,"child_class":"hook","hook_name":"commit-msg","use_shell":false,"argv":[".git/hooks/commit-msg",".git/COMMIT_EDITMSG"]}
{"event":"child_exit","sid":"` + sidMsg + `","thread":"main","time":"2026-12-12T21:11:02.853518Z","file":"run-command.c","line":989,"child_id":0,"pid":388120,"code":2,"t_rel":0.000919}
{"event":"exit","sid":"` + sidMsg + `","thread":"main","time":"2026-12-12T21:11:02.853538Z","file":"git.c","line":752,"t_abs":0.001785,"code":1}
`

	// git killed (timeout) while pre-commit ran: the start and nothing after it
	traceKilled = `{"event":"version","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.176539Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"` + sidPre + `","thread":"main","time":"2026-12-12T21:10:55.177390Z","file":"run-command.c","line":733,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
`
)

// hookLines builds the lines of a start and an exit in the shape git writes them (the field order and names of the
// measured lines above), for a stream the tests need more of than the measures give.
// jsonString quotes s the way git does: %q would write \x1b and \a, which are not JSON.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func startLine(sid string, id int, class, name string, argv ...string) string {
	hook := ""
	if name != "" {
		hook = `,"hook_name":` + jsonString(name)
	}
	args := make([]string, len(argv))
	for i, a := range argv {
		args[i] = jsonString(a)
	}
	return fmt.Sprintf(`{"event":"child_start","sid":%q,"thread":"main","time":"2026-12-12T21:10:55.177390Z","file":"run-command.c","line":733,"child_id":%d,"child_class":%q%s,"use_shell":false,"argv":[%s]}`+"\n",
		sid, id, class, hook, strings.Join(args, ","))
}

func exitLine(sid string, id, code int) string {
	return fmt.Sprintf(`{"event":"child_exit","sid":%q,"thread":"main","time":"2026-12-12T21:10:55.178145Z","file":"run-command.c","line":989,"child_id":%d,"pid":387883,"code":%d,"t_rel":0.000754}`+"\n", sid, id, code)
}

func versionLine(sid string) string {
	return fmt.Sprintf(`{"event":"version","sid":%q,"thread":"main","time":"2026-12-12T21:10:55.176539Z","file":"common-main.c","line":57,"evt":"4","exe":"2.47.3"}`+"\n", sid)
}

func parse(s string) []HookRun { return parseHookTrace(strings.NewReader(s), 1<<20) }

func TestParseHookTraceReadsTheMeasuredEvents(t *testing.T) {
	tests := []struct {
		name  string
		trace string
		want  []HookRun
	}{
		{"pre-commit exits 3", traceExit3, []HookRun{{"pre-commit", 3, true}}},
		{"post-commit exits 5 while git exits 0, among nested sessions and git's own child", tracePost5, []HookRun{{"post-commit", 5, true}}},
		{"a hook ended by SIGTERM", traceSignal, []HookRun{{"pre-commit", 143, true}}},
		{"commit-msg exits 2", traceCommit, []HookRun{{"commit-msg", 2, true}}},
		{"a hook git was stopped in", traceKilled, []HookRun{{"pre-commit", 0, false}}},
		{"nothing", "", nil},
		{"a session with no hook", versionLine(sidPre) + `{"event":"exit","sid":"` + sidPre + `","code":0}` + "\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parse(tt.trace); !slices.Equal(got, tt.want) {
				t.Errorf("parseHookTrace = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseHookTraceKeepsTheOrderAndEveryRunOfAHook(t *testing.T) {
	// the order git ran the six hooks in (measured, git 2.47.3), reference-transaction several times
	order := []string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction",
		"reference-transaction", "reference-transaction", "post-commit"}
	trace := versionLine(sidPre)
	for i, n := range order {
		trace += startLine(sidPre, i, "hook", n, ".git/hooks/"+n) + exitLine(sidPre, i, 0)
	}
	got := parse(trace)
	if len(got) != len(order) {
		t.Fatalf("got %d runs %+v, want %d: one entry per run", len(got), got, len(order))
	}
	for i, n := range order {
		if got[i] != (HookRun{n, 0, true}) {
			t.Errorf("run %d = %+v, want %s ended with 0", i, got[i], n)
		}
	}
}

func TestParseHookTraceAnswersEachExitToItsOwnStart(t *testing.T) {
	// two hooks started before either ends, answered in the other order
	trace := versionLine(sidPre) +
		startLine(sidPre, 0, "hook", "pre-commit", "x") + startLine(sidPre, 1, "hook", "commit-msg", "y") +
		exitLine(sidPre, 1, 7) + exitLine(sidPre, 0, 9)
	want := []HookRun{{"pre-commit", 9, true}, {"commit-msg", 7, true}}
	if got := parse(trace); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// What is not ours: the stream is written by git AND by every git a hook starts, and a hook can write to the file.
func TestParseHookTraceIgnoresWhatIsNotOfTheSessionOfTheCommand(t *testing.T) {
	forged := startLine("forged-sid", 9, "hook", "pre-commit", "x") + exitLine("forged-sid", 9, 0) +
		startLine(sidPre+"/nested", 0, "hook", "commit-msg", "x") + exitLine(sidPre+"/nested", 0, 4) +
		startLine(sidPre, 5, "?", "", "git", "gc") + exitLine(sidPre, 5, 1) +
		startLine(sidPre, 6, "transport/ssh", "", "ssh") + exitLine(sidPre, 6, 255) +
		exitLine(sidPre, 77, 1) // an exit whose start was never seen
	trace := versionLine(sidPre) + forged + startLine(sidPre, 0, "hook", "pre-commit", ".git/hooks/pre-commit") + exitLine(sidPre, 0, 3) + forged
	want := []HookRun{{"pre-commit", 3, true}}
	if got := parse(trace); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v: only the hooks of the first session count", got, want)
	}
}

func TestParseHookTraceNamesNoHookItDoesNotKnow(t *testing.T) {
	trace := versionLine(sidPre)
	names := []string{"lint-staged", "Pre-Commit", "pre-commit ", "pre-commit\x1b]0;pwn\x07", "../pre-commit", "", strings.Repeat("a", 5000), "pre-push"}
	for i, n := range names {
		trace += startLine(sidPre, i, "hook", n, "x") + exitLine(sidPre, i, 0)
	}
	got := parse(trace)
	if len(got) != len(names) {
		t.Fatalf("got %d runs, want %d", len(got), len(names))
	}
	for i, h := range got {
		if h.Name != HookConfigured {
			t.Errorf("run %d: Name = %q for the hook name %q, want %q", i, h.Name, names[i], HookConfigured)
		}
	}
}

// NOT measured: git 2.32 is not on this machine and the minimum job builds it. A trace2 of a git that does not write
// hook_name has the program in argv[0]; the name is its base name when it is one of the six, else the configured one.
func TestParseHookTraceReadsArgvZeroWhenThereIsNoHookName(t *testing.T) {
	trace := versionLine(sidPre) +
		startLine(sidPre, 0, "hook", "", ".git/hooks/pre-commit") + exitLine(sidPre, 0, 1) +
		startLine(sidPre, 1, "hook", "", "/opt/company-hooks/commit-msg", ".git/COMMIT_EDITMSG") + exitLine(sidPre, 1, 0) +
		startLine(sidPre, 2, "hook", "", "lint") + exitLine(sidPre, 2, 0)
	want := []HookRun{{"pre-commit", 1, true}, {"commit-msg", 0, true}, {HookConfigured, 0, true}}
	if got := parse(trace); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseHookTraceSkipsWhatIsNotJSONAndKeepsTheRest(t *testing.T) {
	good := startLine(sidPre, 0, "hook", "pre-commit", "x") + exitLine(sidPre, 0, 3)
	tests := map[string]string{
		"a line of garbage between":  versionLine(sidPre) + "not json at all\n" + good,
		"an array":                   versionLine(sidPre) + "[1,2,3]\n" + good,
		"an empty object and a null": versionLine(sidPre) + "{}\nnull\n" + good,
		"a binary line":              versionLine(sidPre) + "\x00\x01\xff\xfe{\n" + good,
		"blank lines and CRLF":       versionLine(sidPre) + "\n\r\n" + strings.ReplaceAll(good, "\n", "\r\n"),
		"a cut last line after":      versionLine(sidPre) + good + `{"event":"child_start","sid":"` + sidPre + `","child_id":4,"child_cl`,
	}
	for name, trace := range tests {
		t.Run(name, func(t *testing.T) {
			if got, want := parse(trace), []HookRun{{"pre-commit", 3, true}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseHookTraceKeepsAtMostThirtyTwoRuns(t *testing.T) {
	trace := versionLine(sidPre)
	for i := range 100 {
		trace += startLine(sidPre, i, "hook", "reference-transaction", "x") + exitLine(sidPre, i, i)
	}
	got := parse(trace)
	if len(got) != 32 {
		t.Fatalf("got %d runs, want 32", len(got))
	}
	if got[31].Code != 31 {
		t.Errorf("the 32nd run has the code %d, want 31: the first 32 are kept", got[31].Code)
	}
}

func TestParseHookTraceReadsNoMoreThanMax(t *testing.T) {
	filler := `{"event":"region_enter","sid":"` + sidPre + `","thread":"main","category":"index","label":"do_read_index"}` + "\n"
	first := versionLine(sidPre) + startLine(sidPre, 0, "hook", "pre-commit", "x") + exitLine(sidPre, 0, 1)
	late := startLine(sidPre, 1, "hook", "post-commit", "x") + exitLine(sidPre, 1, 0)
	const max = 8 << 10
	trace := first + strings.Repeat(filler, 2*max/len(filler)) + late // the second hook starts far past max bytes
	got := parseHookTrace(strings.NewReader(trace), max)
	if want := []HookRun{{"pre-commit", 1, true}}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v: what is past max is not read", got, want)
	}
	// a run cut in the middle of its exit line is a start with no exit: never a code read from half a line
	cut := first[:len(first)-20]
	if got := parseHookTrace(strings.NewReader(first), len(cut)); len(got) != 1 || got[0].Ended {
		t.Errorf("a stream cut inside the exit line gave %+v, want one run that did not end", got)
	}
}

func TestParseHookTraceSurvivesALineLongerThanTheLimit(t *testing.T) {
	huge := `{"event":"data","sid":"` + sidPre + `","value":"` + strings.Repeat("x", 3<<20) + `"}` + "\n"
	trace := versionLine(sidPre) + startLine(sidPre, 0, "hook", "pre-commit", "x") + exitLine(sidPre, 0, 3) + huge
	done := make(chan []HookRun, 1)
	go func() { done <- parseHookTrace(strings.NewReader(trace), 1<<20) }()
	select {
	case got := <-done:
		if want := []HookRun{{"pre-commit", 3, true}}; !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("parseHookTrace did not return on a line longer than the limit")
	}
}

func FuzzParseHookTrace(f *testing.F) {
	for _, s := range []string{traceExit3, tracePost5, traceSignal, traceCommit, traceKilled, "", "{", "null", "\x00\xff",
		versionLine(sidPre) + startLine(sidPre, 0, "hook", "x\x1b", "a") + exitLine(sidPre, 0, -1)} {
		f.Add(s)
	}
	valid := map[string]bool{HookConfigured: true}
	for _, n := range CommitHookNames {
		valid[n] = true
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := parseHookTrace(strings.NewReader(s), 1<<20)
		if len(got) > 32 {
			t.Fatalf("%d runs", len(got))
		}
		for _, h := range got {
			if !valid[h.Name] {
				t.Fatalf("Name = %q is neither one of the six hooks nor %q", h.Name, HookConfigured)
			}
			if !h.Ended && h.Code != 0 {
				t.Fatalf("a run that did not end has the code %d", h.Code)
			}
		}
	})
}

func TestCommitHookNamesAreTheSixHooksACommitRuns(t *testing.T) {
	want := []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "reference-transaction", "post-index-change"}
	got := slices.Clone(CommitHookNames[:])
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("CommitHookNames = %v, want %v (as a set)", CommitHookNames, want)
	}
}

// ---- Run: the file, its place, its life, and what it gives back ----

// committingWithHook is a staged commit on a repository with the hook given (the Commit profile runs the hooks of the repository).
func committingWithHook(t *testing.T, hook, script string) (*gitrepo.Repo, Spec) {
	t.Helper()
	skip.OnWindows(t, "the hook is a POSIX shell script")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	r.WriteHook(hook, script)
	return r, stagedCommitting(r, "with a hook")
}

func TestRunGivesTheNameAndTheCodeOfAHookThatFailed(t *testing.T) {
	_, s := committingWithHook(t, "pre-commit", "#!/bin/sh\necho 'lint says no' >&2\nexit 3\n")
	res, err := Run(t.Context(), s)
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("err = %v, want an *ExitError with the code 1: git exits 1 whatever the code of the hook", err)
	}
	if want := []HookRun{{"pre-commit", 3, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v", res.Hooks, want)
	}
}

// git exits 0 and the commit is made: only the trace says the hook failed (measured: M6)
func TestRunSeesAPostCommitThatFailedWhileGitSucceeded(t *testing.T) {
	_, s := committingWithHook(t, "post-commit", "#!/bin/sh\ngit status --short >/dev/null\necho post >&2\nexit 5\n")
	res, err := Run(t.Context(), s)
	if err != nil {
		t.Fatalf("err = %v, want nil: git exits 0 when post-commit fails", err)
	}
	if want := []HookRun{{"post-commit", 5, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v (the nested git status of the hook is another session)", res.Hooks, want)
	}
}

func TestRunSeesAHookKilledByASignal(t *testing.T) {
	_, s := committingWithHook(t, "pre-commit", "#!/bin/sh\nkill -TERM $$\n")
	res, _ := Run(t.Context(), s)
	if want := []HookRun{{"pre-commit", 143, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v", res.Hooks, want)
	}
}

func TestRunGivesTheHooksOfASuccessfulCommitInTheOrderGitRanThem(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	for _, n := range []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "reference-transaction", "post-index-change"} {
		r.WriteHook(n, "#!/bin/sh\nexit 0\n")
	}
	res, err := Run(t.Context(), stagedCommitting(r, "all the hooks"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range res.Hooks {
		if !h.Ended || h.Code != 0 {
			t.Errorf("%+v: a hook that exited 0 is Ended with the code 0", h)
		}
		if len(names) == 0 || names[len(names)-1] != h.Name {
			names = append(names, h.Name)
		}
	}
	// measured on git 2.47.3: the order of the first run of each, reference-transaction running several times
	want := []string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"}
	if !slices.Equal(names, want) {
		t.Errorf("hooks in order = %v, want %v", names, want)
	}
}

func TestRunGivesNoHookWhenNoneRan(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	res, err := Run(t.Context(), stagedCommitting(r, "no hook at all"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hooks) != 0 {
		t.Errorf("Hooks = %+v, want none", res.Hooks)
	}
}

// a hook git was stopped in is a start that never ended
func TestRunSaysAHookThatWasStoppedDidNotEnd(t *testing.T) {
	_, s := committingWithHook(t, "pre-commit", "#!/bin/sh\nsleep 300\n")
	lowerWaits(t)
	res, err := Run(t.Context(), withTimeout(s, 3*time.Second))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if want := []HookRun{{"pre-commit", 0, false}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v", res.Hooks, want)
	}
}

// A hook writes to the file it is given: what it forges is not a hook of git's.
func TestRunIgnoresWhatAHookWritesToTheTraceFile(t *testing.T) {
	_, s := committingWithHook(t, "pre-commit", `#!/bin/sh
printf '%s\n' '{"event":"child_start","sid":"forged","child_id":9,"child_class":"hook","hook_name":"commit-msg"}' \
  '{"event":"child_exit","sid":"forged","child_id":9,"code":0}' >> "$GIT_TRACE2_EVENT"
exit 3
`)
	res, _ := Run(t.Context(), s)
	if want := []HookRun{{"pre-commit", 3, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v", res.Hooks, want)
	}
}

func TestTheTraceFileLivesInThePrivateDirectoryAndIsRemoved(t *testing.T) {
	out := filepath.Join(t.TempDir(), "seen")
	r, s := committingWithHook(t, "pre-commit", `#!/bin/sh
{ printf 'var=%s\n' "$GIT_TRACE2_EVENT"
  if [ -f "$GIT_TRACE2_EVENT" ]; then echo exists; else echo missing; fi
  ls -ld "$(dirname "$GIT_TRACE2_EVENT")" | cut -c1-10
  ls "$(dirname "$GIT_TRACE2_EVENT")" | tr '\n' ' '; echo
  env | grep '^GIT_TRACE2' | sed 's/=.*//' | sort | tr '\n' ' '; echo
} > `+out+"\nexit 3\n")
	calls := recordGit(t, nil)
	if _, err := Run(t.Context(), s); err == nil {
		t.Fatal("the hook exits 3: Run must fail")
	}

	var msgPath string
	for _, a := range calls.all() {
		if len(a) > 0 && a[0] == "commit" {
			for _, w := range a {
				if p, ok := strings.CutPrefix(w, "--file="); ok {
					msgPath = p
				}
			}
		}
	}
	if msgPath == "" {
		t.Fatal("no commit command was built")
	}
	dir := filepath.Dir(msgPath)
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the hook wrote nothing: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("the hook saw %q", lines)
	}
	if want := "var=" + filepath.Join(dir, "trace2.json"); lines[0] != want {
		t.Errorf("GIT_TRACE2_EVENT = %q, want the file trace2.json next to the message file (%q)", lines[0], want)
	}
	if lines[1] != "exists" {
		t.Errorf("the trace file was %s while the hook ran: git opens it before the first hook", lines[1])
	}
	if lines[2] != "drwx------" {
		t.Errorf("the directory of the trace file is %q, want drwx------", lines[2])
	}
	if lines[3] != "MESSAGE trace2.json " {
		t.Errorf("the private directory holds %q, want the message and the trace file", lines[3])
	}
	// measured on git 2.47.3: git adds the two PARENT variables for its children itself; the executor sets the event file and
	// the two that keep the user's configuration and environment out of it
	if want := "GIT_TRACE2_CONFIG_PARAMS GIT_TRACE2_ENV_VARS GIT_TRACE2_EVENT GIT_TRACE2_PARENT_NAME GIT_TRACE2_PARENT_SID "; lines[4] != want {
		t.Errorf("the hook saw the trace2 variables %q, want %q", lines[4], want)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the private directory is still there after Run: %v", err)
	}
	_ = r
}

func TestOnlyTheCommitProfileSetsTrace2(t *testing.T) {
	// the pure half: no profile's environment carries an inherited trace2 variable, and none sets one
	base := []string{"GIT_TRACE2_EVENT=/tmp/x", "GIT_TRACE2=/tmp/y", "GIT_TRACE2_PERF=/tmp/z", "GIT_TRACE2_EVENT_NESTING=9", "GIT_TRACE=1", "PATH=/usr/bin"}
	for p := Read; p <= Commit; p++ {
		for _, e := range environment(base, p, nil, "") {
			if strings.HasPrefix(e, "GIT_TRACE") {
				t.Errorf("%s: environment() carries %q", p, e)
			}
		}
	}

	// the real half: the commands Run starts
	skip.OnWindows(t, "a POSIX shell hook is not needed, but the files are")
	useGlobalConfig(t, committer)
	for _, v := range []string{"GIT_TRACE2_EVENT", "GIT_TRACE2_PERF", "GIT_TRACE2", "GIT_TRACE"} {
		t.Setenv(v, filepath.Join(t.TempDir(), "inherited-"+v))
	}
	r := newRepo(t)
	calls := recordGit(t, nil)
	for _, s := range []Spec{
		{Repo: r.Root, Profile: Read, Sub: "rev-parse", Revs: []string{"HEAD"}},
		{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{"trace2-branch", strings.TrimSpace(r.Git("rev-parse", "HEAD"))}},
		stagedCommitting(r, "the commit profile"),
	} {
		res, err := Run(t.Context(), s)
		if err != nil {
			t.Fatalf("%s %s: %v", s.Profile, s.Sub, err)
		}
		if len(res.Hooks) != 0 {
			t.Errorf("%s %s: Hooks = %+v, want none: no hook exists", s.Profile, s.Sub, res.Hooks)
		}
	}
	traced := 0
	for _, cmd := range calls.cmds {
		if cmd.Process == nil || len(cmd.Args) < 2 {
			continue
		}
		sub := cmd.Args[1]
		var n int
		for _, e := range cmd.Env {
			name, _, _ := strings.Cut(e, "=")
			switch name {
			case "GIT_TRACE2_EVENT":
				n++
				if strings.Contains(e, "inherited-") {
					t.Errorf("git %s got the inherited trace file: %s", sub, e)
				}
			case "GIT_TRACE2", "GIT_TRACE2_PERF", "GIT_TRACE", "GIT_TRACE2_EVENT_NESTING":
				t.Errorf("git %s got %s", sub, e)
			}
		}
		if (sub == "commit") != (n == 1) || n > 1 {
			t.Errorf("git %s got %d GIT_TRACE2_EVENT variables: only the commit command gets one, once", sub, n)
		}
		if sub == "commit" {
			traced++
		}
	}
	if traced != 1 {
		t.Errorf("%d commit commands were traced, want 1", traced)
	}
	for _, v := range []string{"GIT_TRACE2_EVENT", "GIT_TRACE2_PERF", "GIT_TRACE2", "GIT_TRACE"} {
		if _, err := os.Lstat(os.Getenv(v)); err == nil {
			t.Errorf("git wrote the inherited %s file", v)
		}
	}
}
