package kind

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/netproxy"
)

// The runner every call of a cluster contract goes through. It replaces the toolRunner seam (global, like
// the stub runner: no t.Parallel) and wraps the one that starts the tool, so a contract can neither start a
// run the rule refuses nor keep an exchange that is not whole:
//
//	type reporter interface{ Helper(); Errorf(format string, args ...any) }   // a testing.TB, or a spy
//	func newRecordingRunner(r reporter, inner toolRunner, allow ruleFunc, engineName string) *recordingRunner
//	func (r *recordingRunner) LookPath() (string, error)                       // the inner one's
//	func (r *recordingRunner) Run(ctx, env, inv) (outcome, error)
//	func (r *recordingRunner) count() int
//	func (r *recordingRunner) since(n int) []clusterExchange
//	func (r *recordingRunner) discardSince(n int)
//	func (r *recordingRunner) exchanges() []clusterExchange
//
// Run, in order: the rule (argv and stdin) BEFORE anything starts: a refusal is reported and returned
// wrapping errNotContracted, and the inner runner is not called; the environment of the child, which is
// exactly what childEnviron builds (the provider variable once, equal to the engine of the run, no
// KUBECONFIG, no other KIND_ variable), refused the same way when it is not; then the inner runner. An error
// of the inner runner (a context that ended, a tool that is not there) is returned as it is and is no
// exchange. An outcome that was cut (Truncated, StdoutCut: the fixture would be incomplete) is reported
// and returned as an error wrapping errCutExchange, and is no exchange either. Anything else is kept:
// the argv, a COPY of stdin, the exit code, both streams, the duration. What it returns to the caller
// is what the inner runner returned.

// spy stands for the *testing.T the recorder reports to.
type spy struct{ reports []string }

func (s *spy) Helper() {}
func (s *spy) Errorf(format string, args ...any) {
	s.reports = append(s.reports, fmt.Sprintf(format, args...))
}

// fakeTool stands for the runner that starts the tool.
type fakeTool struct {
	calls []invocation
	envs  [][]string
	out   outcome
	err   error
}

func (f *fakeTool) LookPath() (string, error) { return "/usr/local/bin/kind", nil }

func (f *fakeTool) Run(_ context.Context, env []string, inv invocation) (outcome, error) {
	f.calls = append(f.calls, inv)
	f.envs = append(f.envs, env)
	return f.out, f.err
}

func allowAll(argv []string, stdin []byte) error { return nil }

func refuseAll(argv []string, stdin []byte) error { return errors.New("not in the allow list") }

// goodEnv is the environment the backend builds for the tool: childEnviron, the one source.
func goodEnv(engineName string) []string {
	return childEnviron([]string{"PATH=/usr/bin", "HOME=/tmp/ddc-home", "KUBECONFIG=/home/dd/.kube/config", "KIND_CLUSTER_NAME=dev", "XDG_DATA_HOME=/home/dd/.local/share"}, engineName, netproxy.Forward{})
}

func TestRecorderAcceptsTheEnvironmentTheBackendBuilds(t *testing.T) {
	for _, engineName := range []string{"docker", "podman"} {
		t.Run(engineName, func(t *testing.T) {
			tool, rep := &fakeTool{}, &spy{}
			r := newRecordingRunner(rep, tool, allowAll, engineName)

			if _, err := r.Run(context.Background(), goodEnv(engineName), invocation{Args: []string{"version"}}); err != nil {
				t.Fatalf("Run() = %v, want the environment of childEnviron accepted", err)
			}
			if len(rep.reports) != 0 || len(tool.calls) != 1 {
				t.Errorf("reports = %q, tool calls = %d, want none and one", rep.reports, len(tool.calls))
			}
		})
	}
}

func TestRecorderKeepsWhatTheToolAnsweredAndHandsItOnUnchanged(t *testing.T) {
	tool := &fakeTool{out: outcome{Stdout: []byte("out\n"), Stderr: []byte("err\n"), ExitCode: 3, Started: true}}
	r := newRecordingRunner(&spy{}, tool, allowAll, "podman")
	stdin := []byte("kind: Cluster\n")
	argv := []string{"create", "cluster"}

	got, err := r.Run(context.Background(), goodEnv("podman"), invocation{Args: argv, Stdin: stdin})
	stdin[0] = 'X' // the caller reuses its buffer
	argv[0] = "delete"

	if err != nil || got.ExitCode != 3 || string(got.Stdout) != "out\n" || string(got.Stderr) != "err\n" || !got.Started {
		t.Errorf("Run() = %+v, %v, want what the tool answered, untouched", got, err)
	}
	if r.count() != 1 {
		t.Fatalf("count() = %d, want 1", r.count())
	}
	ex := r.exchanges()[0]
	if !slices.Equal(ex.Argv, []string{"create", "cluster"}) || string(ex.Stdin) != "kind: Cluster\n" {
		t.Errorf("exchange = %+v, want the argv and a COPY of stdin as they were when the tool ran", ex)
	}
	if ex.Exit != 3 || string(ex.Stdout) != "out\n" || string(ex.Stderr) != "err\n" || ex.Duration < 0 {
		t.Errorf("exchange = %+v, want the exit code, both streams and a duration", ex)
	}
}

func TestRecorderAsksTheRuleBeforeAnythingStarts(t *testing.T) {
	tool, rep := &fakeTool{}, &spy{}
	r := newRecordingRunner(rep, tool, refuseAll, "docker")

	_, err := r.Run(context.Background(), goodEnv("docker"), invocation{Args: []string{"delete", "cluster", "--all"}})

	if !errors.Is(err, errNotContracted) {
		t.Errorf("Run() error = %v, want one that wraps errNotContracted", err)
	}
	if len(tool.calls) != 0 {
		t.Errorf("the tool was started %d time(s) for a run the rule refused", len(tool.calls))
	}
	if len(rep.reports) != 1 || !strings.Contains(rep.reports[0], "--all") || !strings.Contains(rep.reports[0], "not in the allow list") {
		t.Errorf("reports = %q, want one that names the argv and the reason: a refusal must not go unnoticed", rep.reports)
	}
	if r.count() != 0 {
		t.Errorf("count() = %d, want a refused run to be no exchange", r.count())
	}
}

func TestRecorderGivesTheRuleTheStdinOfTheRun(t *testing.T) {
	var gotArgv []string
	var gotStdin []byte
	r := newRecordingRunner(&spy{}, &fakeTool{}, func(argv []string, stdin []byte) error {
		gotArgv, gotStdin = argv, stdin
		return nil
	}, "docker")

	_, _ = r.Run(context.Background(), goodEnv("docker"), invocation{Args: []string{"create", "cluster"}, Stdin: []byte("cfg")})

	if !slices.Equal(gotArgv, []string{"create", "cluster"}) || string(gotStdin) != "cfg" {
		t.Errorf("the rule saw argv %q and stdin %q, want the ones of the run", gotArgv, gotStdin)
	}
}

func TestRecorderRefusesACutExchange(t *testing.T) {
	tests := []struct {
		name string
		out  outcome
	}{
		{"stderr cut: the cause of a failure is at its end", outcome{Stderr: []byte("head\n[output cut: 9 bytes omitted]\ntail\n"), Truncated: true}},
		{"stdout cut: the list would be incomplete", outcome{Stdout: []byte("a\n"), StdoutCut: true, Truncated: true}},
		{"only the flag the classification reads", outcome{Truncated: true}},
		{"only the flag the list reads", outcome{StdoutCut: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := &spy{}
			r := newRecordingRunner(rep, &fakeTool{out: tt.out}, allowAll, "podman")

			_, err := r.Run(context.Background(), goodEnv("podman"), invocation{Args: []string{"get", "clusters"}})

			if !errors.Is(err, errCutExchange) {
				t.Errorf("Run() error = %v, want one that wraps errCutExchange", err)
			}
			if len(rep.reports) != 1 {
				t.Errorf("reports = %q, want exactly one", rep.reports)
			}
			if r.count() != 0 {
				t.Errorf("count() = %d: a cut exchange was kept, and a fixture made of it would be incomplete", r.count())
			}
		})
	}
}

func TestRecorderKeepsNoExchangeOfARunTheContextStopped(t *testing.T) {
	for _, stop := range []error{context.Canceled, context.DeadlineExceeded, errors.New("the tool is not there")} {
		t.Run(stop.Error(), func(t *testing.T) {
			rep := &spy{}
			tool := &fakeTool{out: outcome{Stderr: []byte("half"), Started: true}, err: stop}
			r := newRecordingRunner(rep, tool, allowAll, "docker")

			got, err := r.Run(context.Background(), goodEnv("docker"), invocation{Args: []string{"create", "cluster"}})

			if !errors.Is(err, stop) || !got.Started {
				t.Errorf("Run() = %+v, %v, want the error and the outcome of the inner runner as they are", got, err)
			}
			if r.count() != 0 || len(rep.reports) != 0 {
				t.Errorf("count() = %d, reports = %q, want no exchange and nothing reported: what a killed tool printed is no answer", r.count(), rep.reports)
			}
		})
	}
}

func TestRecorderChecksTheProviderVariable(t *testing.T) {
	provider := func(v string) string { return "KIND_EXPERIMENTAL_PROVIDER=" + v }
	tests := []struct {
		name   string
		engine string
		env    []string
		want   string // what the report must name; "" for an accepted environment
	}{
		{"the engine of the run", "podman", []string{"PATH=/bin", provider("podman")}, ""},
		{"the other engine", "podman", []string{"PATH=/bin", provider("docker")}, "KIND_EXPERIMENTAL_PROVIDER"},
		{"no provider: the tool would choose by itself", "docker", []string{"PATH=/bin"}, "KIND_EXPERIMENTAL_PROVIDER"},
		{"an empty provider", "docker", []string{"PATH=/bin", provider("")}, "KIND_EXPERIMENTAL_PROVIDER"},
		{"the provider twice", "docker", []string{provider("docker"), provider("docker")}, "KIND_EXPERIMENTAL_PROVIDER"},
		{"the provider in another case", "docker", []string{"PATH=/bin", provider("Docker")}, "KIND_EXPERIMENTAL_PROVIDER"},
		{"a KUBECONFIG: the tool would write the file of the user", "docker", []string{provider("docker"), "KUBECONFIG=/home/dd/.kube/config"}, "KUBECONFIG"},
		{"a KUBECONFIG with no value", "docker", []string{provider("docker"), "KUBECONFIG"}, "KUBECONFIG"},
		{"another KIND_ variable: it names the cluster a command acts on", "docker", []string{provider("docker"), "KIND_CLUSTER_NAME=dev"}, "KIND_CLUSTER_NAME"},
		{"a KIND_ variable that is only a name", "docker", []string{provider("docker"), "KIND_EXPERIMENTAL_DOCKER_NETWORK"}, "KIND_EXPERIMENTAL_DOCKER_NETWORK"},
		{"no environment at all: the child would get the whole one", "docker", nil, "environment"},
		{"a variable that only looks like one", "docker", []string{provider("docker"), "KINDLE=1", "KIND=1", "XKIND_X=1"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool, rep := &fakeTool{}, &spy{}
			r := newRecordingRunner(rep, tool, allowAll, tt.engine)

			_, err := r.Run(context.Background(), tt.env, invocation{Args: []string{"version"}})

			if tt.want == "" {
				if err != nil || len(rep.reports) != 0 || len(tool.calls) != 1 {
					t.Errorf("Run() = %v, reports %q, tool calls %d, want the environment accepted", err, rep.reports, len(tool.calls))
				}
				return
			}
			if !errors.Is(err, errNotContracted) {
				t.Errorf("Run() error = %v, want one that wraps errNotContracted", err)
			}
			if len(tool.calls) != 0 || r.count() != 0 {
				t.Errorf("the tool was started (%d) or an exchange kept (%d) with an environment that is not the contract's", len(tool.calls), r.count())
			}
			if len(rep.reports) != 1 || !strings.Contains(rep.reports[0], tt.want) {
				t.Errorf("reports = %q, want one that names %q", rep.reports, tt.want)
			}
			// What the report says about a refused environment is the names, never a value: a proxy credential travels there.
			for _, kv := range tt.env {
				if name, value, ok := strings.Cut(kv, "="); ok && name != "KIND_EXPERIMENTAL_PROVIDER" && len(value) > 3 && strings.Contains(strings.Join(rep.reports, ""), value) {
					t.Errorf("the report quotes the value of %q: only the names may appear", kv)
				}
			}
		})
	}
}

// A contract that retries a creation must record the attempt that worked and not the ones that failed.
func TestRecorderDropsTheExchangesOfAFailedAttempt(t *testing.T) {
	r := newRecordingRunner(&spy{}, &fakeTool{}, allowAll, "docker")
	run := func(args ...string) {
		t.Helper()
		if _, err := r.Run(context.Background(), goodEnv("docker"), invocation{Args: args}); err != nil {
			t.Fatal(err)
		}
	}
	run("version")
	mark := r.count()
	run("get", "clusters")
	run("create", "cluster", "first")
	r.discardSince(mark)
	run("get", "clusters")
	run("create", "cluster", "second")

	var verbs []string
	for _, ex := range r.exchanges() {
		verbs = append(verbs, strings.Join(ex.Argv, " "))
	}
	if want := []string{"version", "get clusters", "create cluster second"}; !slices.Equal(verbs, want) {
		t.Errorf("exchanges = %q, want %q", verbs, want)
	}
	if got := r.since(mark); len(got) != 2 || strings.Join(got[1].Argv, " ") != "create cluster second" {
		t.Errorf("since(%d) = %v, want the two exchanges after the mark", mark, got)
	}
	r.discardSince(99) // a mark past the end drops nothing and does not panic
	if r.count() != 3 {
		t.Errorf("count() = %d after discardSince past the end, want 3", r.count())
	}
}

func TestRecorderFindsTheToolWhereTheInnerRunnerDoes(t *testing.T) {
	r := newRecordingRunner(&spy{}, &fakeTool{}, allowAll, "docker")

	path, err := r.LookPath()

	if err != nil || path != "/usr/local/bin/kind" {
		t.Errorf("LookPath() = %q, %v, want the inner runner's answer: the backend asks it before every call", path, err)
	}
}

func TestRecorderIsTheRunnerOfTheBackend(t *testing.T) {
	var _ toolRunner = (*recordingRunner)(nil)
	previous := runner
	runner = newRecordingRunner(&spy{}, &fakeTool{}, allowAll, "docker")
	t.Cleanup(func() { runner = previous })
	if _, ok := runner.(*recordingRunner); !ok {
		t.Errorf("runner = %T, want the recording runner", runner)
	}
}
