package kind

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970): the helpers every test of internal/kind shares. The conventions are
// the ones of CLAUDE.md ("Tests and the fake CLI", "Tests and the real engine"): the tools are
// fakecli, strict (an argv no exchange covers fails the test with the argv received), nothing
// calls t.Parallel (fakecli uses t.Setenv; runner, commandContext and the engine are globals),
// and a container ID is 64 lowercase hex digits, never "abc".

// toolWord is the word no text written by DevDesk may hold (guard G10 is the static half, and
// internal/kind is out of its perimeter on purpose, plan D22: this is the run-time net).
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

// forEachEngine runs fn once per engine DevDesk drives, in a subtest named after it, with
// engine.Current pinned to it and put back afterwards. Same name and shape as the helpers of
// internal/docker and internal/ui/containers.
func forEachEngine(t *testing.T, fn func(t *testing.T, shape engine.Shape)) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			engine.SetCurrent(engine.ShapeFor(name))
			fn(t, engine.ShapeFor(name))
		})
	}
}

// useEngine pins engine.Current for the test.
func useEngine(t testing.TB, name string) engine.Shape {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	engine.SetCurrent(engine.ShapeFor(name))
	return engine.ShapeFor(name)
}

// install puts kind and the engine of shape alone on PATH, answering the exchanges. tools
// replaces that default pair ("kind absent" is install with the engine only).
func install(t *testing.T, shape engine.Shape, exchanges []fakecli.Exchange, tools ...string) *fakecli.Fake {
	t.Helper()
	if len(tools) == 0 {
		tools = []string{toolBinary, shape.Name}
	}
	return fakecli.Install(t, fakecli.Scenario(exchanges), tools...)
}

// open opens the backend of the engine of shape, the way the router does.
func open(t testing.TB, shape engine.Shape) cluster.Backend {
	t.Helper()
	b, err := Open(cluster.Env{Engine: shape.Name, Configured: shape.Name})
	if err != nil {
		t.Fatalf("Open(%s) = %v", shape.Name, err)
	}
	return b
}

// kindExchange declares one answer of the cluster tool.
func kindExchange(args []string, stdout, stderr string, exit int) fakecli.Exchange {
	return fakecli.Exchange{Tool: toolBinary, Args: args, Reply: fakecli.Reply{Stdout: stdout, Stderr: stderr, Exit: exit}}
}

// engineExchange declares one answer of the container engine.
func engineExchange(shape engine.Shape, args []string, stdout, stderr string, exit int) fakecli.Exchange {
	return fakecli.Exchange{Tool: shape.Name, Args: args, Reply: fakecli.Reply{Stdout: stdout, Stderr: stderr, Exit: exit}}
}

// invocationsOf is the journal of one tool, in order.
func invocationsOf(f *fakecli.Fake, tool string) []fakecli.Invocation {
	var out []fakecli.Invocation
	for _, inv := range f.Invocations() {
		if inv.Tool == tool {
			out = append(out, inv)
		}
	}
	return out
}

// toolsRun is the journal reduced to the tools started, in order: ["docker", "docker", "kind"].
func toolsRun(f *fakecli.Fake) []string {
	var out []string
	for _, inv := range f.Invocations() {
		out = append(out, inv.Tool)
	}
	return out
}

// envValue reads NAME from an environment, "" and false when absent.
func envValue(env []string, name string) (string, bool) {
	for _, kv := range slices.Backward(env) {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

// envCount counts the entries named NAME.
func envCount(env []string, name string) int {
	n := 0
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k == name {
			n++
		}
	}
	return n
}

// wantClass fails the test unless err is a *cluster.Error of class, and returns it.
func wantClass(t testing.TB, err error, class cluster.Class, op cluster.Operation) *cluster.Error {
	t.Helper()
	var classified *cluster.Error
	if !errors.As(err, &classified) {
		t.Fatalf("error = %v (%T), want a *cluster.Error of class %q", err, err, class)
	}
	if classified.Class != class || classified.Op != op {
		t.Fatalf("error = %q (class %q, op %q), want class %q, op %q", classified.Error(), classified.Class, classified.Op, class, op)
	}
	return classified
}

// assertNeutral is the run-time net of plan D22: every error the backend renders is one of the
// neutral kinds, and neither Error() nor the user sentence names the tool. The words of the tool
// reach a log through LogText() only. The kinds that may come out: nil, context.Canceled
// (wrapped or not), *cluster.Error, *cluster.NameError, *cluster.ProfileError,
// cluster.ErrKubeconfigPath and cluster.ErrInvalidEngine.
func assertNeutral(t testing.TB, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var (
		classified *cluster.Error
		name       *cluster.NameError
		profile    *cluster.ProfileError
	)
	switch {
	case errors.As(err, &classified), errors.As(err, &name), errors.As(err, &profile),
		errors.Is(err, cluster.ErrKubeconfigPath), errors.Is(err, cluster.ErrInvalidEngine),
		errors.Is(err, context.Canceled):
	default:
		t.Errorf("error of type %T (%q) is not one the backend may return: wrap the tool's failure in a *cluster.Error", err, err)
	}
	for what, text := range map[string]string{"Error()": err.Error(), "UserMessage()": cluster.UserMessage(err)} {
		if toolWord.MatchString(text) {
			t.Errorf("%s = %q names the tool; its words belong in LogText() only", what, text)
		}
	}
}

// ── The helper process of the cancellation tests ─────────────────────────────

// helperEnv makes the test binary, started by a test as a child, run TestHelperProcessHangs.
const helperEnv = "GO_WANT_HELPER_PROCESS"

// TestHelperProcessHangs is not a test: it is the child the cancellation tests start in place
// of the tool (commandContext replaced), a process that sleeps until it is killed. Without the
// variable it is skipped, so a plain `go test` runs it for nothing. No PATH is changed and the
// test binary is not copied (guard F2 stays quiet).
func TestHelperProcessHangs(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		t.Skip("the child process of the cancellation tests")
	}
	time.Sleep(30 * time.Second)
}

// The children of the tests of the descendants of the tool (OC-87f, DEVDESK-985): the helper that
// starts a grandchild and tells its pid through a file, and the one that proves it ran by writing a file.
const (
	helperPIDFileEnv = "DEVDESK_HELPER_PID_FILE"    // where the helper writes the pid of its grandchild
	helperExitEnv    = "DEVDESK_HELPER_EXITS"       // "1": the helper exits by itself, leaving the grandchild
	helperMarkerEnv  = "DEVDESK_HELPER_MARKER_FILE" // the file the helper writes first: it ran
)

// TestHelperProcessSpawnsAGrandchild is not a test: it is the tool of the tests that stop the descendants, a
// child that starts a grandchild (the test binary again, sleeping) and writes the pid of that one to a file. It
// sleeps like the tool does, or exits at once when helperExitEnv is "1": the tool left behind a child that
// outlives it. Without helperEnv it is skipped.
func TestHelperProcessSpawnsAGrandchild(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		t.Skip("the child process of the descendants tests")
	}
	grandchild := exec.Command(os.Args[0], "-test.run=^TestHelperProcessHangs$") //nolint:gosec // the test binary itself
	if err := grandchild.Start(); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv(helperPIDFileEnv)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(grandchild.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(helperExitEnv) == "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

// TestHelperProcessExitsWithTheJobCode is not a test: a tool that exits by itself with the code the job object of
// the Windows runner terminates with. Without helperEnv it is skipped.
func TestHelperProcessExitsWithTheJobCode(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		t.Skip("the child process of the exit code test")
	}
	os.Exit(killedExitCode)
}

// TestHelperProcessWritesAMarker is not a test: a tool that proves it ran by writing a file before it sleeps.
func TestHelperProcessWritesAMarker(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		t.Skip("the child process of the job placement tests")
	}
	if err := os.WriteFile(os.Getenv(helperMarkerEnv), []byte("ran"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Second)
}

// helperCommand is a commandContext that starts the helper process instead of the tool, and
// records what exec.CommandContext built so a test can read WaitDelay and Cancel. run names the
// helper test it starts: TestHelperProcessHangs by default.
type helperCommand struct {
	run string
	cmd *exec.Cmd
	// cancelCode is the code address of cmd.Cancel as exec.CommandContext left it: a Cancel
	// that the runner replaced by its own function has another one.
	cancelCode uintptr
}

func (h *helperCommand) command(ctx context.Context, _ string, _ ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+cmp.Or(h.run, "TestHelperProcessHangs")+"$") //nolint:gosec // the test binary itself
	h.cmd = cmd
	h.cancelCode = reflect.ValueOf(cmd.Cancel).Pointer()
	return cmd
}

// cancelWhenRunning makes h start the helper that writes a marker file before it sleeps, and cancels as soon as that
// file exists: the cancel then reaches a tool that is really running, whatever the load of the machine, where a
// fixed delay could fire before the process was even started. Call it before the call under test: the environment
// of the child is read when that call starts, not when the command is built.
func (h *helperCommand) cancelWhenRunning(t testing.TB, cancel context.CancelFunc) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "ran")
	t.Setenv(helperMarkerEnv, marker)
	h.run = "TestHelperProcessWritesAMarker"
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		tick := time.NewTicker(2 * time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
}

// expiringContext is a context whose deadline falls when the test says so: expire ends it with
// context.DeadlineExceeded, with no clock involved, so a test that needs "the deadline fell while the backend
// waited" no longer races a real duration against the speed of the machine.
type expiringContext struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newExpiringContext() *expiringContext {
	return &expiringContext{Context: context.Background(), done: make(chan struct{})}
}

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *expiringContext) expire() { c.once.Do(func() { close(c.done) }) }

// helperEnviron is the environment of the child: the test's own plus the variable that wakes
// the helper. The runner is handed it as the whole environment of the child it starts.
func helperEnviron() []string { return append(os.Environ(), helperEnv+"=1") }

// podmanPreamble is what kind writes to stderr, before anything else, on every call under
// Podman (measurement OC-58, section 1, table "Podman (both lines)"); "" under Docker.
func podmanPreamble(shape engine.Shape) string {
	if shape.Name == engine.Podman {
		return measuredPodmanPreamble
	}
	return ""
}

// providerPreamble is what the tool writes first on every call when KIND_EXPERIMENTAL_PROVIDER is
// set, and DevDesk always sets it (probe of OC-58, section 8): under Docker ONE line, under Podman
// the two lines of podmanPreamble. The tests of Create (59b3b) put it before the text of the tool;
// those of Delete keep their own, which is the Podman one only.
func providerPreamble(shape engine.Shape) string {
	if shape.Name == engine.Podman {
		return measuredPodmanPreamble
	}
	return measuredDockerProviderLine
}

// privateHome is a home for a test that is judged like a real one (OC-59b3a: the home is an ancestor
// of ~/.kube): made private, because t.TempDir() makes it with the umask (0775 under 002, a group
// write bit the rule on a shared primary group refuses), and set as HOME.
func privateHome(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home
}
