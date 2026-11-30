package kind

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3b (DEVDESK-970), step B2 and B3 (plan E14, E34): what the failure layer (failure.go) offers
// to Create.
//
//	func (b *Backend) start(ctx context.Context, inv invocation, name cluster.Name) (outcome, error)
//	func (b *Backend) run(ctx context.Context, inv invocation, name cluster.Name) (outcome, error) // start + exit != 0
//
// start does what run did up to the exit code: a context that ended first (bare cancel, or a timeout
// that wraps the deadline), a tool that is absent (ClassToolNotFound), a tool that could not be started
// (ClassUnknown). The EXIT CODE is left to the caller: a creation classifies it itself (classifyCreate).
// run is start plus the old rule: a non-zero exit is ClassUnknown with the decisive line. Behavior of
// run does not change (every test of List, Detect and Delete stays as it is).
//
// isPreamble also knows the line the tool writes for a provider value it does not recognise (probe
// section 8), so it is never taken for the decisive line.

func TestIsPreamble(t *testing.T) {
	tests := []struct {
		line string
		want bool
	}{
		{"using podman due to KIND_EXPERIMENTAL_PROVIDER", true},
		{"using docker due to KIND_EXPERIMENTAL_PROVIDER", true},
		{"enabling experimental podman provider", true},
		{"ignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER", true},
		{"ignoring unknown value \"\" for KIND_EXPERIMENTAL_PROVIDER", true},
		{"ignoring unknown value \"bogus\" for SOMETHING_ELSE", false},
		{"ignoring unknown value bogus", false},
		{"ERROR: ignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER", false},
		{"using the cache due to something", false},
		{"ERROR: failed to create cluster: boom", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			if got := isPreamble(tt.line); got != tt.want {
				t.Errorf("isPreamble(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

func TestDecisiveLineSkipsTheUnknownProviderLine(t *testing.T) {
	out := outcome{Stderr: []byte("the real cause\nignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER\n"), ExitCode: 1}
	if got := decisiveLine(out); got != "the real cause" {
		t.Errorf("decisiveLine = %q, want the line before the provider line", got)
	}
}

func openBackend(t testing.TB, shape engine.Shape) *Backend {
	t.Helper()
	b, ok := open(t, shape).(*Backend)
	if !ok {
		t.Fatal("open did not return a *Backend")
	}
	return b
}

func TestStartLeavesTheExitCodeToTheCaller(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stderr := podmanPreamble(shape) + "ERROR: it broke\n"
		install(t, shape, []fakecli.Exchange{kindExchange(getClustersArgv(), "partial\n", stderr, 3)})
		inv := invocation{Op: cluster.OpCreate, Args: getClustersArgv()}
		name := mustNewName(t, "dev")

		out, err := openBackend(t, shape).start(context.Background(), inv, name)

		if err != nil {
			t.Fatalf("start = %v, want nil: a non-zero exit is the caller's to judge", err)
		}
		if out.ExitCode != 3 || !strings.Contains(string(out.Stderr), "ERROR: it broke") || string(out.Stdout) != "partial\n" {
			t.Errorf("outcome = {exit %d, stdout %q, stderr %q}, want the three of the tool", out.ExitCode, out.Stdout, out.Stderr)
		}
	})
}

func TestRunStillClassifiesANonZeroExit(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stderr := podmanPreamble(shape) + "ERROR: it broke\n"
		install(t, shape, []fakecli.Exchange{kindExchange(getClustersArgv(), "", stderr, 3)})
		name := mustNewName(t, "dev")

		_, err := openBackend(t, shape).run(context.Background(), invocation{Op: cluster.OpDelete, Args: getClustersArgv()}, name)

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
		if classified.Name != name || !strings.Contains(classified.LogText(), "ERROR: it broke") || strings.Contains(classified.LogText(), "using podman") {
			t.Errorf("error = %+v (log %q), want the name and the decisive line", classified, classified.LogText())
		}
		assertNeutral(t, err)
	})
}

func TestStartAnswersAnEndedContextBeforeStartingAnything(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, nil) // strict, no exchange: nothing may be started
		b := openBackend(t, shape)
		name := mustNewName(t, "dev")
		inv := invocation{Op: cluster.OpCreate, Args: getClustersArgv()}

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := b.start(cancelled, inv, name); !errors.Is(err, context.Canceled) || errors.As(err, new(*cluster.Error)) {
			t.Errorf("start with a cancelled context = %v, want a bare context.Canceled", err)
		}
		expired, stop := context.WithTimeout(context.Background(), 0)
		defer stop()
		_, err := b.start(expired, inv, name)
		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("start with an expired deadline = %v, want it to wrap context.DeadlineExceeded", err)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started for a context that ended", n)
		}
	})
}

func TestStartOfAToolThatIsAbsent(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		install(t, shape, nil, shape.Name)
		name := mustNewName(t, "dev")

		_, err := openBackend(t, shape).start(context.Background(), invocation{Op: cluster.OpCreate, Args: getClustersArgv()}, name)

		classified := wantClass(t, err, cluster.ClassToolNotFound, cluster.OpCreate)
		if classified.Name != name {
			t.Errorf("Name = %q, want %q", classified.Name, name)
		}
		assertNeutral(t, err)
	})
}
