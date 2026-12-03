//go:build unix

package kind

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-64a1 (DEVDESK-882), security review: an interruption says "the tool was KILLED by the context while it
// worked", because the caller answers it by deleting the cluster of that name and its dedicated kubeconfig.
// A tool that EXITED BY ITSELF with a failure, and whose context ended just after, is not that: the failure is
// its own, the table of classifyCreate reads it, and nothing is compensated. The case that matters is a name
// created at the same time by someone else (a second instance of DevDesk): the tool answers `node(s) already
// exist for a cluster with the name "dev"`, the user's `K` lands an instant later, and a compensation would
// delete THEIR cluster and THEIR kubeconfig.
//
// What the code is expected to do (runner.go, failure.go, create.go):
//
//   - execRunner.Run returns a nil error and the outcome with its ExitCode for a process that exited by itself
//     (cmd.ProcessState exited), even when the context ended since: the context killed nothing;
//   - start() and Create read that outcome (ExitCode != 0 with a nil error from Run) before they read the end of
//     the context, so Create answers the class of classifyCreate (here ClassNameTaken), never an interruption
//     and never a bare cancellation;
//   - a process killed by the context while it ran stays an interruption (TestACreationCutWhileTheToolRunsIsAnInterruption).

const ownNameTakenText = "ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"dev\"\n"

// helperExistsEnv wakes TestHelperProcessFailsAlreadyExist: a child that prints what the tool prints for a
// name that is taken and exits 1 on its own.
const helperExistsEnv = "GO_WANT_HELPER_EXISTS"

// TestHelperProcessFailsAlreadyExist is not a test: it is the child of the tests below, the tool that fails by
// itself. Without the variable it is skipped.
func TestHelperProcessFailsAlreadyExist(t *testing.T) {
	if os.Getenv(helperExistsEnv) != "1" {
		t.Skip("the child process of the exit tests")
	}
	_, _ = os.Stderr.WriteString(ownNameTakenText)
	os.Exit(1)
}

// selfExit makes the `create` invocation start the helper that fails by itself, with a context of ITS OWN (the
// test's ctx does not kill it), and cancels ctx just before it starts: the process exits 1 on its own and the
// context is over by the time Run looks at it.
func selfExit(t *testing.T, cancel context.CancelFunc) {
	t.Helper()
	previous := commandContext
	commandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "create" {
			cancel()
			return exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestHelperProcessFailsAlreadyExist$") //nolint:gosec // the test binary itself
		}
		return previous(ctx, name, args...)
	}
	t.Cleanup(func() { commandContext = previous })
	t.Setenv(helperExistsEnv, "1")
}

func assertTakenNotInterrupted(t *testing.T, err error) {
	t.Helper()
	if cluster.Interrupted(err) {
		t.Fatalf("Create = %v: the tool failed by itself, an interruption would delete the cluster of whoever made it", err)
	}
	if err == context.Canceled {
		t.Fatalf("Create = the bare cancellation: the failure of the tool was lost")
	}
	classified := wantClass(t, err, cluster.ClassNameTaken, cluster.OpCreate)
	if got := cluster.UserMessage(classified); got != cluster.NameTakenMessage(mustNewName(t, "dev")) {
		t.Errorf("UserMessage = %q, want the sentence of a name that is taken", got)
	}
	if cluster.NodesMayRemain(err) {
		t.Error("NodesMayRemain is set for a creation that the tool refused: the caller would look for nodes it did not make")
	}
}

// The real runner, a real child: the process exits 1 by itself and the context ended before Run looked.
func TestAToolThatFailedByItselfIsNotInterruptedByTheCancelThatFollows(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, "")))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	selfExit(t, cancel)

	err := open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)

	assertTakenNotInterrupted(t, err)
	wantNoDeleteAndNoFile(t, fake, w)
	assertNeutral(t, err)
}

// The runner on its own: it reports what the process did, whatever the context says afterwards.
func TestRunReportsTheExitOfAProcessThatExitedByItselfWhateverTheContext(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	install(t, shape, nil, toolBinary)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	selfExit(t, cancel)

	out, err := runner.Run(ctx, helperEnviron(), invocation{Op: cluster.OpCreate, Args: []string{"create"}})

	if err != nil {
		t.Errorf("Run = %v for a process that exited by itself: the context killed nothing", err)
	}
	if !out.Started || out.ExitCode != 1 {
		t.Errorf("outcome Started=%v ExitCode=%d, want a process that started and exited 1", out.Started, out.ExitCode)
	}
	if got := string(out.Stderr); got != ownNameTakenText {
		t.Errorf("stderr = %q, want what the process printed", got)
	}
}

// The same case with the stub runner: Run answered the exit code, the context ended after it. Create reads the
// outcome first.
func TestACreateWhoseExitIsKnownIsClassifiedWhateverTheContextSays(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		cancel() // the user's K lands just after the tool exited
		return outcome{Started: true, ExitCode: 1, Stderr: []byte(providerPreamble(shape) + ownNameTakenText)}, nil
	})

	err := open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)

	assertTakenNotInterrupted(t, err)
	if errors.Is(err, context.Canceled) {
		t.Errorf("Create = %v: a failure the tool reported is not a cancellation", err)
	}
	for _, call := range stub.calls {
		if len(call.Args) > 0 && call.Args[0] == "delete" {
			t.Errorf("the backend ran %q: it never compensates", call.Args)
		}
	}
	wantNoFile(t, w)
}
