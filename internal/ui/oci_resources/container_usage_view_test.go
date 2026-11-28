package ociresources

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), the snapshot: `D` on an image, a volume or a network answers
// WITHOUT asking the engine, so who uses what is read BEFORE, with the lists, as one
// docker.ContainerUsage (ONE `ps -a -q --no-trunc`, ONE grouped
// `inspect --format {{json .}}`, never a call per row).
//
// Expected, option B of the plan:
//
//   - Init and every refresh (tick, focus edge, ctrl+r on the lists the router refreshes
//     through refreshReads) read it with the lists, and it is read again after each
//     removal, prune and refusal, so the next `D` sees the state the removal left;
//   - ONE read in flight at a time: a tick that arrives while a read has not answered
//     does not start another (the lists it reads are not concerned);
//   - the answer is ContainerUsageMsg{Usage, Err}; a failed read makes the usage UNKNOWN
//     (never "unused"), is logged through docker.LogText (the engine's words, redacted,
//     not err.Error()) and sets NO footer message: a message every 10 s would be noise,
//     and the lists already say an engine is away (OC-24).
//
// The engine is the test binary answering as docker or podman (fakecli, strict).

// Init reads the usage with the lists, with the two argv and nothing more.
func TestUsageIsReadWithTheListsAtInit(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
		testutil.FastTimers(t, &refreshInterval) // Init arms the tick when it is built

		msgs := testutil.Msgs(newTestModel(t).Init())

		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("Init ran %d `ps -a -q --no-trunc` and %d grouped inspect, want exactly one of each", ps, inspect)
		}
		got, ok := firstUsageMsg(msgs)
		if !ok {
			t.Fatalf("Init produced no ContainerUsageMsg; got %v", types(msgs))
		}
		if got.Err != nil {
			t.Errorf("the usage read failed: %v", got.Err)
		}
		if names, known := got.Usage.ImageUsers(fullImageID(imgNginx)); !known || len(names) != 2 {
			t.Errorf("ImageUsers(nginx) = %v, known = %v, want api and web", names, known)
		}
	})
}

// The periodic tick reads it too, once per tick.
func TestUsageIsReadWithTheTick(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
		testutil.FastTimers(t, &refreshInterval)
		m := newTestModel(t)

		_, cmd := step(t, m, RefreshTickMsg{})
		msgs := testutil.Msgs(cmd)

		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("a tick ran %d `ps` and %d `inspect`, want one of each", ps, inspect)
		}
		if _, ok := firstUsageMsg(msgs); !ok {
			t.Errorf("the tick produced no ContainerUsageMsg; got %v", types(msgs))
		}
	})
}

// A tick that arrives while a read has not answered starts no second read; the lists
// it reads are still read. Once the answer is in, the next tick reads again.
func TestOnlyOneUsageReadIsInFlight(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
		testutil.FastTimers(t, &refreshInterval)
		m := newTestModel(t)

		m, first := step(t, m, RefreshTickMsg{})
		m, second := step(t, m, RefreshTickMsg{}) // the first read has not answered
		firstMsgs, secondMsgs := testutil.Msgs(first), testutil.Msgs(second)

		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("two ticks with one read in flight ran %d `ps` and %d `inspect`, want ONE read", ps, inspect)
		}
		if !hasType[ImagesListMsg](secondMsgs) {
			t.Errorf("the second tick stopped reading the lists too; got %v", types(secondMsgs))
		}

		answer, ok := firstUsageMsg(firstMsgs)
		if !ok {
			t.Fatalf("the first tick produced no ContainerUsageMsg; got %v", types(firstMsgs))
		}
		m = feed(t, m, answer)
		_, third := step(t, m, RefreshTickMsg{})
		testutil.Msgs(third)
		if ps, _ := usageReads(fake); ps != 2 {
			t.Errorf("after the answer a tick ran %d `ps` in all, want a new read (2)", ps)
		}
	})
}

// A failed read sets no footer message, leaves what the footer said, and is logged through
// LogText: the engine's own line, URL reduced, never a credential.
func TestAFailedUsageReadSetsNoFooter(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		failing := usageReplies(shape, usageMachine())
		failing.inspect = fakecli.Reply{Exit: 1, Stderr: "Error: usage exploded at https://u:" + canary.Value + "@registry.example:2375/x\n"}
		engineWith(t, shape, failing)
		logged := engineDownLog(t)
		m := newTestModel(t)
		m.footer.Info("kept") // the timer is not run

		// The answer the view would get: the real reader, failing on the fake engine.
		usage, err := docker.ListContainerUsage()
		if err == nil {
			t.Fatal("setup: the fake engine did not make the usage read fail")
		}
		m = feed(t, m, ContainerUsageMsg{Usage: usage, Err: err})

		if got := m.footer.Text(); got != "kept" {
			t.Errorf("footer = %q, want the message it held untouched: a failed usage read says nothing", got)
		}
		if !strings.Contains(logged.String(), "exploded") {
			t.Errorf("the failed read was not logged with the engine's redacted line (docker.LogText); log = %q", logged.String())
		}
		canary.AssertAbsent(t, canary.Text("log", logged.String))
	})
}

// A removal and the refusal of one end with a new read, so the next `D` sees what it left.
func TestUsageIsReadAgainAfterARemoval(t *testing.T) {
	removed := docker.RemovalReport{{Target: imgFree, Status: docker.RemovalRemoved}}
	cases := map[string]tea.Msg{
		"image removed":    ImageActionMsg{Action: "remove", ID: imgFree, Name: "cache:v2"},
		"image refused":    ImageActionMsg{Action: "remove", ID: imgNginx, Name: "nginx:1.27", Err: errRefused},
		"volume removed":   VolumeActionMsg{Action: "remove", Name: "spare"},
		"volume refused":   VolumeActionMsg{Action: "remove", Name: "pgdata", Err: errRefused},
		"network removed":  NetworkActionMsg{Action: "remove", ID: netLonely},
		"network refused":  NetworkActionMsg{Action: "remove", ID: netApp, Err: errRefused},
		"images pruned":    PruneCompleteMsg{Report: removed},
		"volumes pruned":   VolumePruneCompleteMsg{Report: removed},
		"networks pruned":  NetworkPruneCompleteMsg{},
		"networks refused": NetworkPruneCompleteMsg{Err: errRefused},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, usageReplies(shape, usageMachine()))

				_, cmd := step(t, loadedModel(t), msg)
				msgs := testutil.Msgs(cmd)

				if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
					t.Errorf("%s ran %d `ps` and %d `inspect`, want the usage read once", name, ps, inspect)
				}
				if _, ok := firstUsageMsg(msgs); !ok {
					t.Errorf("%s produced no ContainerUsageMsg; got %v", name, types(msgs))
				}
			})
		})
	}
}

// errRefused is an error a removal can come back with; its words are the engine's and
// are never read by these tests (the bilan tests of delete_refused_fixture_test.go do).
var errRefused = &refusedError{}

type refusedError struct{}

func (*refusedError) Error() string { return "refused" }

// firstUsageMsg returns the ContainerUsageMsg among msgs.
func firstUsageMsg(msgs []tea.Msg) (ContainerUsageMsg, bool) {
	for _, msg := range msgs {
		if u, ok := msg.(ContainerUsageMsg); ok {
			return u, true
		}
	}
	return ContainerUsageMsg{}, false
}
