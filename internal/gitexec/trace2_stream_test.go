package gitexec

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The trace2 file is read as a stream and its end is said (GG-33a review). Every git a hook starts writes its events to the
// same file (measured: 400 `git rev-parse` are about 992 KiB), and the `child_exit` of the hook is the LAST line, so a cap
// of 1 MiB made a failed hook or a failed post-commit vanish without a word. The file is read line by line with a memory
// that does not grow with it, up to a cap far above what a hook plausibly writes; when the cap is reached before the end
// Result.HooksIncomplete says so. A hook can also swap the file for a FIFO or a link: the file is opened without following a
// link or blocking, and judged by its descriptor, and one that is not the regular file git made is no trace at all.

// floodThenExit is a hook body that starts n git commands (each writes its own events to the trace file) and exits with code.
func floodThenExit(n, code int) string {
	return "#!/bin/sh\ni=0\nwhile [ $i -lt " + strconv.Itoa(n) + " ]; do git rev-parse HEAD >/dev/null; i=$((i+1)); done\nexit " + strconv.Itoa(code) + "\n"
}

func TestAFailedHookIsSeenAfterAFloodOfEventsFromTheGitsItStarted(t *testing.T) {
	if testing.Short() {
		t.Skip("2 000 git processes")
	}
	_, s := committingWithHook(t, "pre-commit", floodThenExit(2000, 3))
	res, err := Run(t.Context(), s)
	if err == nil {
		t.Fatal("the hook exits 3: Run must fail")
	}
	if want := []HookRun{{"pre-commit", 3, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v: the exit of the hook is the last line of a file of several MiB", res.Hooks, want)
	}
	if res.HooksIncomplete {
		t.Error("HooksIncomplete: the whole file was read")
	}
}

func TestAFailedPostCommitIsSeenWhenTheTraceIsOverOneMiB(t *testing.T) {
	_, s := committingWithHook(t, "post-commit", floodThenExit(1500, 5))
	res, err := Run(t.Context(), s)
	if err != nil {
		t.Fatalf("err = %v, want nil: git exits 0 when post-commit fails", err)
	}
	if want := []HookRun{{"post-commit", 5, true}}; !slices.Equal(res.Hooks, want) {
		t.Errorf("Hooks = %+v, want %+v", res.Hooks, want)
	}
	if res.HooksIncomplete {
		t.Error("HooksIncomplete: the whole file was read")
	}
}

// With the cap lowered (a variable, as the other caps of the package are) the end of the file is not reached: the result says
// so instead of keeping silent about a hook it may not have seen.
func TestAHookWhoseEndIsPastTheCapIsSaidIncomplete(t *testing.T) {
	old := maxTraceBytes
	maxTraceBytes = 16 << 10
	t.Cleanup(func() { maxTraceBytes = old })
	_, s := committingWithHook(t, "post-commit", floodThenExit(100, 5))
	res, err := Run(t.Context(), s)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !res.HooksIncomplete {
		t.Errorf("HooksIncomplete is false with a trace past the cap: Hooks = %+v", res.Hooks)
	}
	if slices.ContainsFunc(res.Hooks, func(h HookRun) bool {
		return h.Name != "post-commit" && h.Name != "post-index-change" && h.Name != "reference-transaction"
	}) {
		t.Errorf("Hooks = %+v", res.Hooks)
	}
}

func TestTheCapIsNotAnIncompleteReadWhenTheStreamEndsAtIt(t *testing.T) {
	trace := versionLine(sidPre) + startLine(sidPre, 0, "hook", "pre-commit", "x") + exitLine(sidPre, 0, 3)
	runs, incomplete := scanHookTrace(strings.NewReader(trace), len(trace))
	if incomplete || !slices.Equal(runs, []HookRun{{"pre-commit", 3, true}}) {
		t.Errorf("a stream of exactly max bytes: %+v incomplete=%v, want it whole", runs, incomplete)
	}
	runs, incomplete = scanHookTrace(strings.NewReader(trace), len(trace)-1)
	if !incomplete {
		t.Errorf("a stream of max+1 bytes is read as complete: %+v", runs)
	}
	if _, incomplete := scanHookTrace(strings.NewReader(""), 10); incomplete {
		t.Error("an empty stream is incomplete")
	}
}

func TestParseHookTraceKeepsAConstantAmountOfMemory(t *testing.T) {
	// 40 MiB of lines that are none of the parser's business: nothing is kept for them
	filler := `{"event":"region_enter","sid":"` + sidPre + `","thread":"main","category":"index","label":"do_read_index"}` + "\n"
	head := versionLine(sidPre) + startLine(sidPre, 0, "hook", "pre-commit", "x")
	tail := exitLine(sidPre, 0, 3)
	r := io.MultiReader(strings.NewReader(head), strings.NewReader(strings.Repeat(filler, (40<<20)/len(filler))), strings.NewReader(tail))
	runs, incomplete := scanHookTrace(r, 64<<20)
	if incomplete || !slices.Equal(runs, []HookRun{{"pre-commit", 3, true}}) {
		t.Errorf("got %+v incomplete=%v", runs, incomplete)
	}
}

// ---- a hook that swaps the file ----

// swapHook is a hook that replaces the trace file with what `swap` (shell) makes of it.
func swapHook(swap string) string {
	return "#!/bin/sh\n" + swap + "\nexit 3\n"
}

// runsWithin runs Run in a goroutine and fails when it does not return in time: a FIFO in the place of the file would
// block an open for ever.
func runsWithin(t *testing.T, s Spec, d time.Duration) (Result, error) {
	t.Helper()
	type answer struct {
		res Result
		err error
	}
	done := make(chan answer, 1)
	go func() {
		res, err := Run(t.Context(), s)
		done <- answer{res, err}
	}()
	select {
	case a := <-done:
		return a.res, a.err
	case <-time.After(d):
		t.Fatalf("Run did not return in %v: the trace file was opened without a guard", d)
		return Result{}, nil
	}
}

func TestAHookThatReplacesTheTraceFileWithAFIFODoesNotBlockRun(t *testing.T) {
	skip.OnWindows(t, "a FIFO and a POSIX shell")
	if _, err := os.Stat("/usr/bin/mkfifo"); err != nil {
		if _, err := os.Stat("/bin/mkfifo"); err != nil {
			t.Skip("no mkfifo")
		}
	}
	_, s := committingWithHook(t, "pre-commit", swapHook(`rm -f "$GIT_TRACE2_EVENT"; mkfifo "$GIT_TRACE2_EVENT"`))
	res, err := runsWithin(t, s, 20*time.Second)
	if err == nil {
		t.Fatal("the hook exits 3: Run must fail")
	}
	if len(res.Hooks) != 0 {
		t.Errorf("Hooks = %+v, want none: a FIFO is no trace", res.Hooks)
	}
	if !res.HooksIncomplete {
		t.Error("HooksIncomplete is false: the trace could not be read")
	}
}

func TestAHookThatReplacesTheTraceFileWithALinkIsNotFollowed(t *testing.T) {
	skip.OnWindows(t, "a symbolic link and a POSIX shell")
	forged := filepath.Join(t.TempDir(), "forged.json")
	forgedText := versionLine("forged") + startLine("forged", 0, "hook", "commit-msg", "x") + exitLine("forged", 0, 0)
	script := "cat > '" + forged + "' <<'EOF'\n" + forgedText + "EOF\n" +
		`rm -f "$GIT_TRACE2_EVENT"; ln -s '` + forged + `' "$GIT_TRACE2_EVENT"`
	_, s := committingWithHook(t, "pre-commit", swapHook(script))
	res, err := runsWithin(t, s, 20*time.Second)
	if err == nil {
		t.Fatal("the hook exits 3: Run must fail")
	}
	if len(res.Hooks) != 0 {
		t.Errorf("Hooks = %+v, want none: the file a link names was read", res.Hooks)
	}
	if !res.HooksIncomplete {
		t.Error("HooksIncomplete is false: the trace could not be read")
	}
}

func TestAHookThatReplacesTheTraceFileWithASecondNameForAnotherFileIsNotRead(t *testing.T) {
	skip.OnWindows(t, "hard links and a POSIX shell")
	other := filepath.Join(t.TempDir(), "other.json")
	script := `rm -f "$GIT_TRACE2_EVENT"; printf '' > '` + other + `'; ln '` + other + `' "$GIT_TRACE2_EVENT"`
	_, s := committingWithHook(t, "pre-commit", swapHook(script))
	res, _ := runsWithin(t, s, 20*time.Second)
	if len(res.Hooks) != 0 || !res.HooksIncomplete {
		t.Errorf("Hooks = %+v incomplete=%v, want none and incomplete: a file with two names is not the one git made", res.Hooks, res.HooksIncomplete)
	}
}

func TestARunThatSwappedTheTraceFileLeavesNothingBehind(t *testing.T) {
	skip.OnWindows(t, "a FIFO and a POSIX shell")
	r, s := committingWithHook(t, "pre-commit", swapHook(`rm -f "$GIT_TRACE2_EVENT"; mkfifo "$GIT_TRACE2_EVENT"`))
	calls := recordGit(t, nil)
	_, _ = runsWithin(t, s, 20*time.Second)
	var msg string
	for _, a := range calls.all() {
		if len(a) > 0 && a[0] == "commit" {
			for _, w := range a {
				if p, ok := strings.CutPrefix(w, "--file="); ok {
					msg = p
				}
			}
		}
	}
	if msg == "" {
		t.Fatal("no commit command was built")
	}
	if _, err := os.Lstat(filepath.Dir(msg)); !os.IsNotExist(err) {
		t.Errorf("the private directory is still there: %v", err)
	}
	_ = r
}

// ---- what the trace file must not hold ----

// The trace2 file is readable by every hook. trace2 copies the configuration keys and the environment variables the USER
// named in trace2.configParams and trace2.envVars of their own configuration (and in GIT_TRACE2_CONFIG_PARAMS and
// GIT_TRACE2_ENV_VARS): a secret there would land in a file the repository's code reads. The executor sets both variables to
// a name that matches nothing (an EMPTY value does not do it: git then falls back to the configuration, measured).
func TestTheTraceFileHoldsNothingOfTheUsersConfigurationOrEnvironment(t *testing.T) {
	skip.OnWindows(t, "a POSIX shell hook")
	const canary = "devdesk-trace2-canary-7f3a"
	useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = "+canary+"@example.invalid\n[trace2]\n\tconfigParams = user.*\n\tenvVars = DEVDESK_TRACE2_CANARY\n")
	t.Setenv("DEVDESK_TRACE2_CANARY", canary)

	// the control: a raw commit with the file named by hand writes both to the file
	control := newRepo(t)
	staged := stagedCommitting(control, "control")
	controlTrace := filepath.Join(t.TempDir(), "control.json")
	cmd := exec.Command("git", "-C", control.Root, "commit", "--quiet", "--message=control")
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TRACE2_EVENT="+controlTrace)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the control commit failed: %v\n%s", err, out)
	}
	_ = staged
	if b, _ := os.ReadFile(controlTrace); strings.Count(string(b), canary) < 2 {
		t.Fatalf("the control trace holds the canary %d time(s), want the key and the variable: the test proves nothing\n%s", strings.Count(string(b), canary), b)
	}

	seen := filepath.Join(t.TempDir(), "trace-as-the-hook-saw-it")
	_, s := committingWithHook(t, "pre-commit", "#!/bin/sh\ncp \"$GIT_TRACE2_EVENT\" '"+seen+"'\nexit 0\n")
	// committingWithHook replaced the global configuration: put the canary one back
	useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = "+canary+"@example.invalid\n[trace2]\n\tconfigParams = user.*\n\tenvVars = DEVDESK_TRACE2_CANARY\n")
	t.Setenv("DEVDESK_TRACE2_CANARY", canary)
	if _, err := Run(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the hook saw no trace file: %v", err)
	}
	if !strings.Contains(string(b), `"event":"version"`) {
		t.Fatalf("the hook copied something that is not a trace: %q", b)
	}
	if strings.Contains(string(b), canary) || strings.Contains(string(b), `"def_param"`) {
		t.Errorf("the trace a hook can read holds the user's configuration or environment:\n%s", b)
	}
}

func TestTheTwoVariablesThatKeepTheUsersValuesOutOfTheTraceAreSetForTheCommitAlone(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		for _, e := range environment([]string{"GIT_TRACE2_CONFIG_PARAMS=*", "GIT_TRACE2_ENV_VARS=*"}, p, nil, "") {
			if strings.HasPrefix(e, "GIT_TRACE") {
				t.Errorf("%s: environment() carries %q: the trace is switched on in Run, for the commit only", p, e)
			}
		}
	}
}

// git never started (the program cannot be run): there is no trace file to miss, so the result does not say the trace is
// incomplete.
func TestARunWhoseGitNeverStartedDoesNotSayTheTraceIsIncomplete(t *testing.T) {
	skip.OnWindows(t, "a POSIX path")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	s := stagedCommitting(r, "git cannot start")
	recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "commit" {
			return exec.CommandContext(ctx, "/nonexistent/devdesk-git", args...) //nolint:gosec // a program that does not exist
		}
		return exec.CommandContext(ctx, "git", args...) //nolint:gosec // the real git, for the check of the repository
	})
	res, err := Run(t.Context(), s)
	if err == nil {
		t.Fatal("the program does not exist: Run must fail")
	}
	if res.HooksIncomplete || len(res.Hooks) != 0 {
		t.Errorf("HooksIncomplete = %v, Hooks = %+v: git never ran, so there was no trace to read", res.HooksIncomplete, res.Hooks)
	}
}
