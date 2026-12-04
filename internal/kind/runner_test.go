package kind

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970), step 1.4: runner.go, the one file that starts the cluster tool (guard
// G2, plan D14). What the code is expected to offer:
//
//	const toolBinary = "kind"
//	type invocation struct { Op cluster.Operation; Args []string; Stdin []byte }
//	type outcome struct { Stdout, Stderr []byte; Truncated bool; ExitCode int }
//	type toolRunner interface {
//		LookPath() (string, error)
//		Run(ctx context.Context, env []string, inv invocation) (outcome, error)
//	}
//	type execRunner struct{}
//	var runner toolRunner = execRunner{}
//	var commandContext = exec.CommandContext
//	const (waitDelay = 5 * time.Second; stdoutCap = 1 << 20; stderrHead = 64 << 10; stderrTail = 64 << 10)
//
// Run starts the tool with exec.CommandContext (a cancel kills it, SIGKILL, the case measured by
// OC-58 section 3), sets WaitDelay, hands the child exactly env and nothing of DevDesk's own
// environment, and reads the output bounded. Every path starts with engineguard.Check (G1), so a
// test that reaches it installs fakecli with the tool.
//
// One thing the tests below read differently from the plan: exec.CommandContext sets a default
// Cmd.Cancel (it kills the process), so "no custom Cancel" cannot be asserted as a nil Cancel
// (plan 1.4 says so). The test compares the code address of Cancel before and after Run: a Cancel
// the runner replaced is another function.

func TestTheToolIsStartedByItsBinaryName(t *testing.T) {
	if toolBinary != "kind" {
		t.Errorf("toolBinary = %q, want %q: data, the one word of the tool outside tests", toolBinary, "kind")
	}
	if waitDelay != 5*time.Second {
		t.Errorf("waitDelay = %v, want 5s (plan D17)", waitDelay)
	}
	if stdoutCap != 1<<20 || stderrHead != 64<<10 || stderrTail != 64<<10 {
		t.Errorf("caps = (%d, %d, %d), want (1 MiB, 64 KiB, 64 KiB) (criterion 9)", stdoutCap, stderrHead, stderrTail)
	}
}

func TestLookPathFindsTheToolOnPathOnly(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	fake := install(t, shape, nil, toolBinary)
	path, err := runner.LookPath()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != fake.Dir() || !strings.HasPrefix(filepath.Base(path), toolBinary) {
		t.Errorf("LookPath = %q, want the tool in %s", path, fake.Dir())
	}

	install(t, shape, nil, engine.Docker) // no tool this time
	if path, err := runner.LookPath(); err == nil {
		t.Errorf("LookPath = %q with no tool on PATH, want an error", path)
	}
}

func TestRunPassesArgvAndEnvironment(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	fake := install(t, shape, []fakecli.Exchange{kindExchange([]string{"version"}, measuredVersion033, "", 0)}, toolBinary)
	process := canary.Environ("DevDesk process environment")

	// The proxy of the user's machine, with a credential, in the environment of the child.
	base := append(os.Environ(), "HTTPS_PROXY=http://user:"+canary.Value+"@proxy:3128")
	fwd := netproxy.ForwardFromLookup(func(name string) (string, bool) { return envValue(base, name) })
	env := childEnviron(base, engine.Docker, fwd)

	out, err := runner.Run(context.Background(), env, invocation{Op: cluster.OpDetect, Args: []string{"version"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(out.Stdout) != measuredVersion033 || out.ExitCode != 0 || out.Truncated {
		t.Errorf("outcome = (%q, exit %d, truncated %v), want the stdout of the tool, exit 0", out.Stdout, out.ExitCode, out.Truncated)
	}

	journal := fake.Invocations()
	if len(journal) != 1 {
		t.Fatalf("%d invocations, want 1: %+v", len(journal), journal)
	}
	inv := journal[0]
	if inv.Tool != toolBinary || !inv.Matched || len(inv.Args) != 1 || inv.Args[0] != "version" {
		t.Errorf("invocation = %+v, want `kind version`", inv)
	}
	if v, ok := envValue(inv.Env, providerVariable); !ok || v != engine.Docker {
		t.Errorf("the child has %s=%q (present %v), want %s=docker", providerVariable, v, ok, engine.Docker)
	}
	// S9: the value is in the environment of the child, never in the argv, and never in DevDesk's own.
	canary.AssertPresent(t, canary.Lines("child environment", func() []string { return inv.Env }))
	canary.AssertAbsent(t,
		canary.Lines("argv of the tool", func() []string { return append([]string{inv.Tool}, inv.Args...) }),
		process,
	)
}

// The child gets exactly the environment it is handed: nothing of DevDesk's own leaks in.
func TestRunHandsTheChildExactlyTheEnvironmentItIsGiven(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	fake := install(t, shape, []fakecli.Exchange{kindExchange([]string{"version"}, measuredVersion033, "", 0)}, toolBinary)
	t.Setenv("DEVDESK_ONLY_IN_THE_PARENT", "1")

	env := []string{"FAKECLI_STATE=" + os.Getenv("FAKECLI_STATE"), "FAKECLI_TOOLS=" + os.Getenv("FAKECLI_TOOLS"), "ONLY_IN_THE_CHILD=1"}
	if _, err := runner.Run(context.Background(), env, invocation{Op: cluster.OpDetect, Args: []string{"version"}}); err != nil {
		t.Fatal(err)
	}
	inv := fake.Invocations()
	if len(inv) != 1 {
		t.Fatalf("%d invocations, want 1", len(inv))
	}
	if envCount(inv[0].Env, "DEVDESK_ONLY_IN_THE_PARENT") != 0 {
		t.Errorf("the environment of DevDesk reached the child: %q", inv[0].Env)
	}
	if v, ok := envValue(inv[0].Env, "ONLY_IN_THE_CHILD"); !ok || v != "1" {
		t.Errorf("the variable given to Run is not in the child: %q", inv[0].Env)
	}
}

func TestRunReportsTheExitCodeAndTheStderr(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	install(t, shape, []fakecli.Exchange{kindExchange([]string{"get", "clusters"}, "", "ERROR: no luck\n", 3)}, toolBinary)

	out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	// The plan leaves open whether a non-zero exit is also an error (classify takes both).
	// What a caller needs either way: the exit code and the text.
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Errorf("error = %v (%T), want nil or an *exec.ExitError for a tool that exits 3", err, err)
	}
	if out.ExitCode != 3 || string(out.Stderr) != "ERROR: no luck\n" {
		t.Errorf("outcome = (exit %d, stderr %q), want (3, %q)", out.ExitCode, out.Stderr, "ERROR: no luck\n")
	}
}

// A tool that fails by itself with the code Go's own kill leaves (1) is its own failure, whatever the context
// does: Run answers the code and no error. It is the case a cancellation must never be confused with (a name
// taken by somebody else, OC-64a1), and the reason the context-killed process is read by the code the job
// object terminates with and not by 1 (OC-87f, DEVDESK-985).
func TestAToolThatExitsOneByItselfKeepsItsCode(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	install(t, shape, []fakecli.Exchange{kindExchange([]string{"get", "clusters"}, "", "ERROR: no luck\n", 1)}, toolBinary)

	out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	if err != nil {
		t.Fatalf("Run = %v for a tool that exited 1 by itself", err)
	}
	if out.ExitCode != 1 || !out.Started {
		t.Errorf("outcome = (exit %d, started %v), want (1, true)", out.ExitCode, out.Started)
	}
}

// ── Bounded memory (criterion 9) ─────────────────────────────────────────────

// filler is `n` bytes of numbered 64-byte lines, "filler, not measured" (plan D53): a line is
// 64 bytes, so the cuts at 64 KiB fall on a line boundary and the head and the tail are exact.
func filler(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "filler, not measured %07d%s\n", i, strings.Repeat(".", 35))
	}
	return b.String()
}

func TestRunBoundsStderrToItsHeadAndItsTail(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	text := filler(1 << 20)
	if len(text) != 1<<20 || len(text)%64 != 0 {
		t.Fatalf("the filler is %d bytes, want 1 MiB of 64-byte lines", len(text))
	}
	install(t, shape, []fakecli.Exchange{kindExchange([]string{"get", "clusters"}, "", text, 0)}, toolBinary)

	out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated {
		t.Error("Truncated is false for 1 MiB of stderr")
	}
	got := out.Stderr
	const marker = 512 // room for the one joining line
	if len(got) > stderrHead+stderrTail+marker {
		t.Fatalf("stderr is %d bytes, want at most head %d + tail %d + one line", len(got), stderrHead, stderrTail)
	}
	if !bytes.HasPrefix(got, []byte(text[:stderrHead])) {
		t.Error("the first 64 KiB of stderr are not kept")
	}
	if !bytes.HasSuffix(got, []byte(text[len(text)-stderrTail:])) {
		t.Error("the last 64 KiB of stderr are not kept: the end of a kubeadm failure is where its cause is")
	}
	middle := string(got[stderrHead : len(got)-stderrTail])
	if middle == "" || strings.Count(middle, "\n") > 1 || strings.Contains(middle, "filler, not measured") {
		t.Errorf("the head and the tail are joined by %q, want one line that says the text was cut", middle)
	}
}

func TestRunBoundsStdout(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	text := filler(1<<20 + 1<<19)
	install(t, shape, []fakecli.Exchange{kindExchange([]string{"get", "clusters"}, text, "", 0)}, toolBinary)

	out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Stdout) > stdoutCap || !out.Truncated {
		t.Errorf("stdout is %d bytes (truncated %v), want at most %d and Truncated", len(out.Stdout), out.Truncated, stdoutCap)
	}
}

func TestRunDoesNotCutWhatFits(t *testing.T) {
	shape := useEngine(t, engine.Podman)
	install(t, shape, []fakecli.Exchange{kindExchange([]string{"get", "clusters"}, measuredGetClusters, measuredPodmanPreamble, 0)}, toolBinary)

	out, err := runner.Run(context.Background(), os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Truncated || string(out.Stdout) != measuredGetClusters || string(out.Stderr) != measuredPodmanPreamble {
		t.Errorf("outcome = (%q, %q, truncated %v), want the texts as the tool wrote them", out.Stdout, out.Stderr, out.Truncated)
	}
}

// ── An ended context (the contract of OC-59a) ────────────────────────────────

func TestRunAnswersAnEndedContextWithoutStarting(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	fake := install(t, shape, nil, toolBinary) // strict, and no exchange: nothing may run

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.Run(ctx, os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}}); !errors.Is(err, context.Canceled) {
		t.Errorf("Run with a cancelled context = %v, want context.Canceled", err)
	}
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	if _, err := runner.Run(expired, os.Environ(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run with an expired deadline = %v, want context.DeadlineExceeded", err)
	}
	if n := len(fake.Invocations()); n != 0 {
		t.Errorf("%d invocations for contexts that had ended, want none", n)
	}
}

// Criterion 4 and guard G6: a cancel kills the process through exec.CommandContext and nothing
// else, and Run gives the caller its answer promptly. The child is a helper process that sleeps
// 30 s (helper_test.go); Run is cancelled at 100 ms and has 3 s to answer (risk R11: wide margins,
// no sleep on the happy path).
func TestRunKillsTheToolWhenCancelled(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	install(t, shape, nil, toolBinary) // G1: the tool the runner resolves is a fake one, though it is not started
	h := &helperCommand{}
	previous := commandContext
	commandContext = h.command
	t.Cleanup(func() { commandContext = previous })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)

	start := time.Now()
	_, err := runner.Run(ctx, helperEnviron(), invocation{Op: cluster.OpList, Args: []string{"get", "clusters"}})
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run after a cancel = %v, want an error that matches context.Canceled", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Run took %v to answer a cancel, want less than 3s", elapsed)
	}
	if h.cmd == nil {
		t.Fatal("the runner did not go through commandContext")
	}
	// Exited() is true for any ended process on Windows, so what says "the context killed it" is the code
	// the kill leaves: -1 for a signal on Unix, the code of the job object's termination on Windows
	// (runner_windows.go): Run answers the error of the context only for that.
	if h.cmd.ProcessState == nil || h.cmd.ProcessState.ExitCode() != killedExitCode {
		t.Errorf("process state = %v, want the process killed by the context (exit code %d)", h.cmd.ProcessState, killedExitCode)
	}
	if h.cmd.WaitDelay != waitDelay {
		t.Errorf("WaitDelay = %v, want %v: a grandchild that keeps a pipe must not hold Run after the kill", h.cmd.WaitDelay, waitDelay)
	}
	if got := reflect.ValueOf(h.cmd.Cancel).Pointer(); got != h.cancelCode {
		t.Error("the runner replaced Cmd.Cancel: the cancellation is the one of exec.CommandContext and nothing else (G6)")
	}
}
