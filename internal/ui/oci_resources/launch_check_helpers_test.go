package ociresources

import (
	"context"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ports"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Helpers of the OC-26 (DEVDESK-824) PR 2 tests: the launch form checks the name and
// the host ports before it emits LaunchFormSubmitMsg. The submit is no longer one
// synchronous step when the form has a name or a host port to check: enter returns a
// command (the check), its answer is a LaunchPreflightMsg the router hands back to the
// form, and only then does the form emit the submit. The existing tests that press enter
// and read LaunchFormSubmitMsg go through pressEnterThroughCheck, which plays the router's
// part; no assertion of theirs is weakened.
//
// TestMain replaces the two reads of the check (a name nobody could read, no listener):
// no test reaches the engine through the check or the sockets of the machine unless it
// installs its own read with useUsageRead / useListenersRead. The seams are package
// variables, so none of these tests calls t.Parallel.

// answerCheck plays the router's part for a command a form returned: it runs it, hands
// every LaunchPreflightMsg back to the form, and returns the command that replays what
// the form emitted (and any other message the command produced, unchanged).
func answerCheck(f *LaunchForm, cmd tea.Cmd) (*LaunchForm, tea.Cmd) {
	var out []tea.Cmd
	for _, msg := range testutil.Msgs(cmd) {
		if answer, ok := msg.(LaunchPreflightMsg); ok {
			var next tea.Cmd
			f, next = f.Update(answer)
			out = append(out, next)
			continue
		}
		out = append(out, func() tea.Msg { return msg })
	}
	return f, tea.Batch(out...)
}

// pressEnterThroughCheck presses enter on the form and, when that starts the name and
// port check, answers it. The form must already have the focus it presses enter on.
func pressEnterThroughCheck(f *LaunchForm) (*LaunchForm, tea.Cmd) {
	f, cmd := f.Update(testutil.Key("enter"))
	return answerCheck(f, cmd)
}

// isolateEngineEnv unsets the four variables that send an engine CLI elsewhere, for
// one test: the check of the host ports is skipped for a remote engine, and a
// developer's own DOCKER_HOST must not decide a result.
func isolateEngineEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"DOCKER_HOST", "CONTAINER_HOST", "DOCKER_CONTEXT", "CONTAINER_CONNECTION"} {
		t.Setenv(name, "") // registers the restore
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unsetting %s: %v", name, err)
		}
	}
}

// useUsageRead replaces the read of the names for one test and counts its calls (the
// check runs it from a goroutine of its own).
func useUsageRead(t *testing.T, read func(context.Context) (docker.ContainerUsage, error)) *atomic.Int32 {
	t.Helper()
	previous := launchUsageRead
	t.Cleanup(func() { launchUsageRead = previous })
	var calls atomic.Int32
	launchUsageRead = func(ctx context.Context) (docker.ContainerUsage, error) {
		calls.Add(1)
		return read(ctx)
	}
	return &calls
}

// useListenersRead replaces the read of the sockets for one test and counts its calls.
func useListenersRead(t *testing.T, read func(context.Context) ([]ports.Listener, error)) *atomic.Int32 {
	t.Helper()
	previous := launchListenersRead
	t.Cleanup(func() { launchListenersRead = previous })
	var calls atomic.Int32
	launchListenersRead = func(ctx context.Context) ([]ports.Listener, error) {
		calls.Add(1)
		return read(ctx)
	}
	return &calls
}

// holding is a read of the sockets that answers listeners.
func holding(listeners ...ports.Listener) func(context.Context) ([]ports.Listener, error) {
	return func(context.Context) ([]ports.Listener, error) { return listeners, nil }
}

// listening is a socket of the table.
func listening(protocol, addr string, port uint16) ports.Listener {
	return ports.Listener{Protocol: protocol, Addr: netip.MustParseAddr(addr), Port: port}
}

// machineUsage reads, with the real docker.ListContainerUsage against a fake engine of
// its own, the usage of usageMachine(): web, api, db, tmp and r1..r5. It does it in a
// sub-test so the fake is gone when the caller installs the one of its own.
func machineUsage(t *testing.T, engineName string) docker.ContainerUsage {
	t.Helper()
	var usage docker.ContainerUsage
	t.Run("read the usage of the machine", func(t *testing.T) {
		useEngineNamed(t, engineName)
		shape := engine.ShapeFor(engineName)
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		var err error
		if usage, err = docker.ListContainerUsage(); err != nil {
			t.Fatalf("setup: reading the usage from the fake engine: %v", err)
		}
	})
	return usage
}

// fixedUsage is a read that answers usage.
func fixedUsage(usage docker.ContainerUsage) func(context.Context) (docker.ContainerUsage, error) {
	return func(context.Context) (docker.ContainerUsage, error) { return usage, nil }
}

// engineRuns counts the `run` the fake engine was asked for, whatever else it was asked.
func engineRuns(fake *fakecli.Fake) int {
	n := 0
	for _, inv := range fake.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "run" {
			n++
		}
	}
	return n
}

// pressLaunch goes to the Launch button of the form the model holds and presses enter
// through the model. It returns the model and the command the form returned: the check,
// when one started.
func pressLaunch(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	focusLaunchField(m.launchForm, m.launchForm.fieldSubmit())
	return step(t, m, testutil.Key("enter"))
}

// deliver runs cmd and hands every message it produced to the model, in order, except a
// LaunchFormSubmitMsg: that one is a launch the test chose not to start, and it is
// returned with what the model's own commands produced in turn (also not delivered).
// A form with nothing to check returns the submit itself, which is why it is not fed.
func deliver(t *testing.T, m Model, cmd tea.Cmd) (Model, []tea.Msg) {
	t.Helper()
	var emitted []tea.Msg
	for _, msg := range testutil.Msgs(cmd) {
		if _, isSubmit := msg.(LaunchFormSubmitMsg); isSubmit {
			emitted = append(emitted, msg)
			continue
		}
		var next tea.Cmd
		m, next = step(t, m, msg)
		emitted = append(emitted, testutil.Msgs(next)...)
	}
	return m, emitted
}

// submitIn returns the LaunchFormSubmitMsg among msgs.
func submitIn(msgs []tea.Msg) (LaunchFormSubmitMsg, bool) {
	for _, msg := range msgs {
		if submit, ok := msg.(LaunchFormSubmitMsg); ok {
			return submit, true
		}
	}
	return LaunchFormSubmitMsg{}, false
}

// statusOf is the footer line of the open form, as the model draws it.
func statusOf(m Model) sharedcomponents.Status { return m.formStatus() }
