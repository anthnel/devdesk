package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-52 (DEVDESK-867), docker half: ONE function applies a lifecycle verb to a list of
// container IDs frozen at preview time (OC-22), goes on after a failure, honours a
// cancelled context, and returns the typed report the footer reads. It is the brick
// OC-53 (K on a project), OC-54 (D on a project) and OC-55 (actions on the selection)
// reuse; no key calls it in OC-52.
//
// What the code is expected to offer (docker/batch.go is a RED STUB today: the bodies
// return nothing, so every test below fails on an assertion):
//
//	type BatchVerb string // BatchStop, BatchStart, BatchRestart, BatchPause, BatchUnpause, BatchDelete
//
//	// RemovalNotProcessed joins RemovalRemoved, RemovalGone and RemovalRefused. It is the
//	// smallest generalisation of OC-22's report: the same RemovalResult, one more status.
//	// For a lifecycle verb RemovalRemoved reads "done" (a rename is question Q1).
//	const RemovalNotProcessed RemovalStatus = "not processed"
//
//	func ApplyToContainer(ctx context.Context, verb BatchVerb, id string) RemovalResult
//	func ApplyToContainers(ctx context.Context, verb BatchVerb, ids []string) RemovalReport
//
// Contract, one line each:
//   - argv: `stop <id>`, `start <id>`, `restart <id>`, `pause <id>`, `unpause <id>`; BatchDelete
//     is `stop <id>` then `rm <id>` PER TARGET, in the order of ids; never an option, never
//     `compose`, never `-f`; a verb that is not one of the six builds nothing.
//   - every invocation asks for combined output (the reason would be lost) and carries a
//     context (dockerCmd.Ctx, so a cancelled batch leaves no orphan CLI process).
//   - a target the engine refuses does not stop the batch (RemovalRefused, Err kept).
//   - "No such container" is RemovalGone, never a refusal (for BatchDelete, at `stop` or at `rm`).
//   - a malformed ID is RemovalRefused/ReasonOther wrapping ErrInvalidContainerID and builds nothing.
//   - the reason of a refusal of a lifecycle verb is ReasonOther: the engines' "container state
//     improper" is NOT "running" for a `stop` (measurement 2026-11-28-container-lifecycle.md,
//     point 5: those texts are not classes DevDesk reads). ReasonRunning is only for the `rm`
//     step of BatchDelete (the container started again between the stop and the rm).
//   - a cancelled context: the targets whose turn has not come are RemovalNotProcessed (Err
//     wraps context.Canceled) and NO argv is built for them; a call cut by the cancellation is
//     RemovalNotProcessed too (its outcome is unknown, it is never reported as done or failed).
//   - an engine that cannot be asked (OC-24): that target is RemovalRefused/ReasonOther with an
//     *UnavailableError in Err (docker.UnavailableMessage(Err) is the fixed sentence), and every
//     later target is RemovalNotProcessed, no argv built.
//
// Same seams as removal_report_test.go: stubStrict, forEachEngine, no t.Parallel.

var batchIDs = []string{"1111aaaaaaaa", "2222bbbbbbbb", "3333cccccccc", "4444dddddddd"}

// batchArgv is what one target costs, per verb.
var batchArgv = map[BatchVerb][][]string{
	BatchStop:    {{"stop"}},
	BatchStart:   {{"start"}},
	BatchRestart: {{"restart"}},
	BatchPause:   {{"pause"}},
	BatchUnpause: {{"unpause"}},
	BatchDelete:  {{"stop"}, {"rm"}},
}

var allBatchVerbs = []BatchVerb{BatchStop, BatchStart, BatchRestart, BatchPause, BatchUnpause, BatchDelete}

// argvFor is the journal of one target: its verb words followed by the id.
func argvFor(verb BatchVerb, id string) [][]string {
	var out [][]string
	for _, words := range batchArgv[verb] {
		out = append(out, append(slices.Clone(words), id))
	}
	return out
}

// okReplies declares every argv of the targets as a success.
func okReplies(verb BatchVerb, ids ...string) []reply {
	var out []reply
	for _, id := range ids {
		for _, argv := range argvFor(verb, id) {
			out = append(out, reply{argv: argv})
		}
	}
	return out
}

// journal is every argv the stub received, in order.
func journal(s *stubRunner) [][]string { return callsOf(s) }

func wantStatuses(t *testing.T, report RemovalReport, want ...RemovalStatus) {
	t.Helper()
	if len(report) != len(want) {
		t.Fatalf("report has %d results, want %d (one per target): %+v", len(report), len(want), report)
	}
	for i, w := range want {
		if report[i].Status != w {
			t.Errorf("result %d (%s) = %q, want %q (%+v)", i, report[i].Target, report[i].Status, w, report[i])
		}
	}
}

// Criterion 4 and 5: one bare argv per target, in the order of the preview, on both engines.
func TestABatchSendsOneBareArgvPerTargetInPreviewOrder(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				s := stubStrict(t, okReplies(verb, batchIDs...)...)
				var want [][]string
				for _, id := range batchIDs {
					want = append(want, argvFor(verb, id)...)
				}

				report := ApplyToContainers(context.Background(), verb, slices.Clone(batchIDs))

				if got := journal(s); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
					t.Fatalf("%s %s journal = %q, want exactly %q", shape.Name, verb, got, want)
				}
				for i, c := range s.calls {
					if !c.Combined {
						t.Errorf("invocation %d did not ask for combined output: the engine's reason would be lost", i)
					}
					if c.Ctx == nil {
						t.Errorf("invocation %d carries no context: a cancelled batch could leave its CLI process running", i)
					}
					for _, w := range c.Args {
						if w == "-f" || w == "--force" || w == "compose" || strings.HasPrefix(w, "-") {
							t.Errorf("invocation %d = %q holds %q: no option, no force, no compose, ever", i, c.Args, w)
						}
					}
				}
				wantStatuses(t, report, RemovalRemoved, RemovalRemoved, RemovalRemoved, RemovalRemoved)
				for i, r := range report {
					if r.Target != batchIDs[i] || r.Err != nil {
						t.Errorf("result %d = %+v, want %q with no error", i, r, batchIDs[i])
					}
				}
			})
		}
	})
}

// Criterion 1: four targets, one fails (an answer DevDesk does not know): the other three are
// processed, the failure is not retried and keeps its error for the log.
func TestABatchGoesOnAfterAFailure(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				var replies []reply
				var want [][]string
				for i, id := range batchIDs {
					if i == 1 {
						// The first argv of the target fails; a delete then sends no `rm` for it.
						first := argvFor(verb, id)[0]
						replies = append(replies, reply{argv: first, out: "Error: boom\n", err: errors.New("exit status 1")})
						want = append(want, first)
						continue
					}
					replies = append(replies, okReplies(verb, id)...)
					want = append(want, argvFor(verb, id)...)
				}
				s := stubStrict(t, replies...)

				report := ApplyToContainers(context.Background(), verb, slices.Clone(batchIDs))

				if got := journal(s); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
					t.Fatalf("%s journal = %q, want %q (a failure neither stops the batch nor is retried)", verb, got, want)
				}
				wantStatuses(t, report, RemovalRemoved, RemovalRefused, RemovalRemoved, RemovalRemoved)
				if report[1].Reason != ReasonOther || report[1].Err == nil {
					t.Errorf("the failure = %+v, want ReasonOther and the error kept for the log", report[1])
				}
			})
		}
	})
}

// "No such container" between the preview and the action: the container is gone, which is
// information and not a failure; the batch goes on. For a delete it is gone at the `stop` (no
// `rm` follows) or at the `rm` that follows a `stop`.
//
// NOT RECORDED for these verbs: the texts are the ones probed for `rm` (removal_probe_test.go,
// goneText); `stop`, `start`, `restart`, `pause` and `unpause` of an absent container are not in a
// versioned fixture (DEVDESK-963 is the model, DEVDESK-949 the follow-up).
func TestAContainerThatVanishedIsGoneNotAFailure(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				ids := batchIDs[:3]
				gone := goneText(shape.Name, "container", ids[1])
				replies := okReplies(verb, ids[0])
				want := argvFor(verb, ids[0])
				first := argvFor(verb, ids[1])[0]
				replies = append(replies, reply{argv: first, out: gone, err: errors.New("exit status 1")})
				want = append(want, first)
				replies = append(replies, okReplies(verb, ids[2])...)
				want = append(want, argvFor(verb, ids[2])...)
				s := stubStrict(t, replies...)

				report := ApplyToContainers(context.Background(), verb, ids)

				if got := journal(s); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
					t.Fatalf("%s journal = %q, want %q", verb, got, want)
				}
				wantStatuses(t, report, RemovalRemoved, RemovalGone, RemovalRemoved)
				if report[1].Reason != "" {
					t.Errorf("a gone container has reason %q, want none", report[1].Reason)
				}
			})
		}
	})
}

func TestADeleteWhoseRmFindsTheContainerGoneIsGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		id := batchIDs[0]
		s := stubStrict(t,
			reply{argv: []string{"stop", id}},
			reply{argv: []string{"rm", id}, out: goneText(shape.Name, "container", id), err: errors.New("exit status 1")},
		)

		report := ApplyToContainers(context.Background(), BatchDelete, []string{id})

		if len(s.calls) != 2 {
			t.Fatalf("journal = %q, want stop then rm", journal(s))
		}
		wantStatuses(t, report, RemovalGone)
	})
}

// The container started again between the `stop` and the `rm`: the engine refuses the `rm`
// with its running wording (recorded, containers/rm-running); the refusal says `running`, and the
// batch does not retry with a force option.
func TestADeleteWhoseRmIsRefusedBecauseItRunsAgainIsRunning(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := []string{batchIDs[0], batchIDs[1]}
		s := stubStrict(t,
			reply{argv: []string{"stop", ids[0]}},
			reply{argv: []string{"rm", ids[0]}, out: runningRefusal[shape.Name], err: errors.New("exit status 1")},
			reply{argv: []string{"stop", ids[1]}},
			reply{argv: []string{"rm", ids[1]}},
		)

		report := ApplyToContainers(context.Background(), BatchDelete, ids)

		if len(s.calls) != 4 {
			t.Fatalf("journal = %q, want 4 invocations (no retry, no force)", journal(s))
		}
		wantStatuses(t, report, RemovalRefused, RemovalRemoved)
		if report[0].Reason != ReasonRunning {
			t.Errorf("reason = %q, want %q", report[0].Reason, ReasonRunning)
		}
	})
}

// The bug a naive reuse of ClassifyRemoval would ship: "container state improper" is in its list
// of running markers (right for `rm`), and Podman ends EVERY refusal of a lifecycle verb with it.
// A `stop` of a paused container (Podman, code 125) is not a container that "is running": the
// reason is ReasonOther (`see logs`), as the measurement says (point 5: those texts are not
// classes DevDesk reads). Texts are the measured ones, 2026-11-28, docker 29/28 and podman 6/5.
func TestALifecycleRefusalIsNeverReadAsRunning(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		id := batchIDs[0]
		refusals := map[BatchVerb]map[string]string{
			BatchStop: {
				engine.Podman: "Error: container " + id + " is running or paused, refusing to clean up: container state improper\n",
				engine.Docker: "Error response from daemon: container " + id + " is not running\n",
			},
			BatchStart: {
				engine.Podman: `Error: unable to start container "` + id + `": container ` + id + " must be in Created or Stopped state to be started: container state improper\n",
				engine.Docker: "Error response from daemon: container " + id + " is already paused\n",
			},
			BatchRestart: {
				engine.Podman: "Error: unable to restart a container in a paused or unknown state: container state improper\n",
				engine.Docker: "Error response from daemon: container " + id + " is not running\n",
			},
			BatchPause: {
				engine.Podman: `Error: "` + id + `" is already paused: container state improper` + "\n",
				engine.Docker: "Error response from daemon: container " + id + " is already paused\n",
			},
			BatchUnpause: {
				engine.Podman: `Error: "` + id + `" is not paused, can't unpause: container state improper` + "\n",
				engine.Docker: "Error response from daemon: Container " + id + " is not paused\n",
			},
		}
		for verb, byEngine := range refusals {
			t.Run(string(verb), func(t *testing.T) {
				stubStrict(t, reply{argv: argvFor(verb, id)[0], out: byEngine[shape.Name], err: errors.New("exit status 125")})

				report := ApplyToContainers(context.Background(), verb, []string{id})

				wantStatuses(t, report, RemovalRefused)
				if report[0].Reason != ReasonOther {
					t.Errorf("%s %s: reason = %q, want %q: a state refusal of a lifecycle verb is not 'running'", shape.Name, verb, report[0].Reason, ReasonOther)
				}
			})
		}
	})
}

// A target that is not an identifier builds no argv (guard G3 at run time), is reported, and
// does not stop the batch: an option-like string is never a word of an argv.
func TestABatchRefusesAMalformedIDWithoutBuildingAnArgv(t *testing.T) {
	bad := []string{"-f", "--all", "", "has space", "$(id)", "ABCDEF123456", "abc"}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, verb := range []BatchVerb{BatchStop, BatchDelete} {
			t.Run(string(verb), func(t *testing.T) {
				first, last := batchIDs[0], batchIDs[1]
				ids := append(append([]string{first}, bad...), last)
				s := stubStrict(t, append(okReplies(verb, first), okReplies(verb, last)...)...)

				report := ApplyToContainers(context.Background(), verb, ids)

				for _, c := range s.calls {
					for _, w := range c.Args {
						if slices.Contains(bad, w) {
							t.Errorf("a malformed ID reached an argv: %q", c.Args)
						}
					}
				}
				if len(report) != len(ids) {
					t.Fatalf("report has %d results, want one per target (%d)", len(report), len(ids))
				}
				for i, r := range report[1 : len(report)-1] {
					if r.Status != RemovalRefused || r.Reason != ReasonOther || !errors.Is(r.Err, ErrInvalidContainerID) {
						t.Errorf("result for %q = %+v, want refused (other) wrapping ErrInvalidContainerID", bad[i], r)
					}
				}
				if report.Count(RemovalRemoved) != 2 {
					t.Errorf("Count(RemovalRemoved) = %d, want the 2 valid ones", report.Count(RemovalRemoved))
				}
			})
		}
	})
}

// Criterion 4: a verb that is not one of the six builds nothing, whatever it looks like. There
// is no way to reach `kill`, `exec`, `rm -f`, a prune or a compose action through a batch.
func TestAnUnknownVerbBuildsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, verb := range []BatchVerb{"", "kill", "exec", "prune", "rm", "-f", "stop -f", "compose"} {
			t.Run(string(verb), func(t *testing.T) {
				s := stubStrict(t) // no declared argv: any invocation fails the test

				report := ApplyToContainers(context.Background(), verb, batchIDs[:2])

				if len(s.calls) != 0 {
					t.Fatalf("verb %q built %q", verb, journal(s))
				}
				if len(report) != 2 || report.Count(RemovalRefused) != 2 {
					t.Errorf("report = %+v, want both targets refused", report)
				}
			})
		}
	})
}

func TestAnEmptyLifecycleBatchRunsNothingAndReportsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		s := stubStrict(t)
		if got := ApplyToContainers(context.Background(), BatchStop, nil); len(got) != 0 {
			t.Errorf("report = %+v, want empty", got)
		}
		if len(s.calls) != 0 {
			t.Errorf("journal = %q, want none", journal(s))
		}
	})
}

// ApplyToContainer is the step the view runs for each target (so that it can show progress
// between two engine calls): the same result as a batch of one.
func TestApplyToContainerIsTheStepOfTheBatch(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				id := batchIDs[0]
				s := stubStrict(t, okReplies(verb, id)...)

				r := ApplyToContainer(context.Background(), verb, id)

				if r.Target != id || r.Status != RemovalRemoved || r.Err != nil {
					t.Errorf("result = %+v, want %q removed with no error", r, id)
				}
				if len(s.calls) != len(argvFor(verb, id)) {
					t.Errorf("journal = %q, want %q", journal(s), argvFor(verb, id))
				}
			})
		}
	})
}

// ── A cancelled context (criterion 3) ────────────────────────────────────────

// Already cancelled when the batch starts: nothing is built, every target is not processed and
// says why.
func TestACancelledBatchStartsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				s := stubStrict(t) // no declared argv
				ctx, cancel := context.WithCancel(context.Background())
				cancel()

				report := ApplyToContainers(ctx, verb, slices.Clone(batchIDs))

				if len(s.calls) != 0 {
					t.Fatalf("a cancelled batch built %q", journal(s))
				}
				wantStatuses(t, report, RemovalNotProcessed, RemovalNotProcessed, RemovalNotProcessed, RemovalNotProcessed)
				for i, r := range report {
					if r.Target != batchIDs[i] || !errors.Is(r.Err, context.Canceled) {
						t.Errorf("result %d = %+v, want %q with an error wrapping context.Canceled", i, r, batchIDs[i])
					}
				}
			})
		}
	})
}

// cancelOnRun is a runner that cancels the batch's context while the engine call for trigger is
// in flight, the way `esc` or `:jobs` K does, and then answers like the CLI process does when
// exec.CommandContext kills it (cut) or like a call that finished anyway (not cut).
type cancelOnRun struct {
	*stubRunner
	trigger []string
	cancel  context.CancelFunc
	cut     bool
}

func (c *cancelOnRun) Run(dc dockerCmd) ([]byte, error) {
	out, err := c.stubRunner.Run(dc)
	if slices.Equal(dc.Args, c.trigger) {
		c.cancel()
		if c.cut {
			return nil, errors.New("signal: killed")
		}
	}
	return out, err
}

// installCancelOnRun puts a cancelOnRun (strict, over replies) in place of the stub's runner and
// restores it when the test ends.
func installCancelOnRun(t *testing.T, trigger []string, cut bool, replies ...reply) (*cancelOnRun, context.Context) {
	t.Helper()
	s := stubStrict(t, replies...)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c := &cancelOnRun{stubRunner: s, trigger: trigger, cancel: cancel, cut: cut}
	previous := runner
	runner = c
	t.Cleanup(func() { runner = previous })
	return c, ctx
}

// Cancelled while the second target's call is in flight and the call is cut: the first target
// stays done, the second is NOT reported as done or as failed (its outcome is not known), the
// third and fourth are never started.
func TestACancelDuringATargetCutsItAndStartsNoOther(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, verb := range []BatchVerb{BatchStop, BatchRestart, BatchDelete} {
			t.Run(string(verb), func(t *testing.T) {
				first := argvFor(verb, batchIDs[0])
				second := argvFor(verb, batchIDs[1])[0]
				replies := append(okReplies(verb, batchIDs[0]), reply{argv: second})
				c, ctx := installCancelOnRun(t, second, true, replies...)

				report := ApplyToContainers(ctx, verb, slices.Clone(batchIDs))

				want := append(slices.Clone(first), second)
				if got := journal(c.stubRunner); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
					t.Fatalf("journal = %q, want %q: nothing after the cut call", got, want)
				}
				wantStatuses(t, report, RemovalRemoved, RemovalNotProcessed, RemovalNotProcessed, RemovalNotProcessed)
				for i := 1; i < len(report); i++ {
					if !errors.Is(report[i].Err, context.Canceled) {
						t.Errorf("result %d err = %v, want it to wrap context.Canceled", i, report[i].Err)
					}
				}
			})
		}
	})
}

// Cancelled while the second target's call is in flight but the call finished anyway: what the
// engine did is reported (done), and nothing after it is started.
func TestACancelAfterATargetFinishedKeepsItsOutcome(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		second := argvFor(BatchStop, batchIDs[1])[0]
		replies := append(okReplies(BatchStop, batchIDs[0]), reply{argv: second})
		c, ctx := installCancelOnRun(t, second, false, replies...)

		report := ApplyToContainers(ctx, BatchStop, slices.Clone(batchIDs))

		if len(c.calls) != 2 {
			t.Fatalf("journal = %q, want exactly the first two stops", journal(c.stubRunner))
		}
		wantStatuses(t, report, RemovalRemoved, RemovalRemoved, RemovalNotProcessed, RemovalNotProcessed)
	})
}

// ── An engine that cannot be asked in the middle (OC-24) ─────────────────────

// The engine goes away after the first target: that target is refused with the typed
// unavailability (its fixed sentence is what the footer says), and every later target is not
// processed with NO argv built: asking 40 more times would only repeat the same answer.
func TestAnEngineThatGoesAwayStopsTheBatchWithItsFixedSentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, verb := range allBatchVerbs {
			t.Run(string(verb), func(t *testing.T) {
				replies := okReplies(verb, batchIDs[0])
				second := argvFor(verb, batchIDs[1])[0]
				replies = append(replies, reply{argv: second, out: unavailableText(shape.Name), err: errors.New("exit status 1")})
				s := stubStrict(t, replies...)

				report := ApplyToContainers(context.Background(), verb, slices.Clone(batchIDs))

				want := append(argvFor(verb, batchIDs[0]), second)
				if got := journal(s); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
					t.Fatalf("journal = %q, want %q: no argv after the engine said it is unreachable", got, want)
				}
				wantStatuses(t, report, RemovalRemoved, RemovalRefused, RemovalNotProcessed, RemovalNotProcessed)
				if report[1].Reason != ReasonOther {
					t.Errorf("reason = %q, want %q", report[1].Reason, ReasonOther)
				}
				got, ok := UnavailableMessage(report[1].Err)
				wantMsg := (&UnavailableError{Reason: EngineUnreachable, Engine: shape.Name}).UserMessage()
				if !ok || got != wantMsg {
					t.Errorf("UnavailableMessage(Err) = (%q, %v), want (%q, true)", got, ok, wantMsg)
				}
				if errors.Is(report[2].Err, context.Canceled) {
					t.Error("a target left unprocessed by an unavailable engine says it was cancelled")
				}
			})
		}
	})
}

// The very first call finds the engine away: the whole list is unprocessed behind it.
func TestAnEngineAwayFromTheStartLeavesEveryOtherTargetUnprocessed(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		first := argvFor(BatchStop, batchIDs[0])[0]
		s := stubStrict(t, reply{argv: first, out: unavailableText(shape.Name), err: errors.New("exit status 1")})

		report := ApplyToContainers(context.Background(), BatchStop, slices.Clone(batchIDs))

		if len(s.calls) != 1 {
			t.Fatalf("journal = %q, want only the first call", journal(s))
		}
		wantStatuses(t, report, RemovalRefused, RemovalNotProcessed, RemovalNotProcessed, RemovalNotProcessed)
	})
}

// A refusal that is not an unavailability (an unknown error) never stops the batch: only the
// classes of OC-24 do.
func TestAnUnknownErrorIsNotAnUnavailability(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		id := batchIDs[0]
		s := stubStrict(t,
			reply{argv: []string{"stop", id}, out: "Error: boom, cannot connect the dots\n", err: errors.New("exit status 1")},
			reply{argv: []string{"stop", batchIDs[1]}},
		)

		report := ApplyToContainers(context.Background(), BatchStop, []string{id, batchIDs[1]})

		if len(s.calls) != 2 {
			t.Fatalf("journal = %q, want both targets tried", journal(s))
		}
		wantStatuses(t, report, RemovalRefused, RemovalRemoved)
		if _, ok := UnavailableMessage(report[0].Err); ok {
			t.Error("an unknown error was read as an unavailable engine")
		}
	})
}

// ── Review of OC-52 ───────────────────────────────────────────────────────────

// A delete is a pair: cancelled while its `stop` is in flight, and the `stop` finished anyway,
// the `rm` follows on the SAME target (a container left stopped and reported "not processed" is
// worse than one deleted), and the targets behind are not processed.
func TestACancelDuringTheStopOfADeleteLetsTheRmFollow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		first := argvFor(BatchDelete, batchIDs[0])
		c, ctx := installCancelOnRun(t, first[0], false, okReplies(BatchDelete, batchIDs[0])...)

		report := ApplyToContainers(ctx, BatchDelete, slices.Clone(batchIDs))

		if got := journal(c.stubRunner); !slices.EqualFunc(got, first, slices.Equal[[]string]) {
			t.Fatalf("journal = %q, want stop then rm of the first target only", got)
		}
		wantStatuses(t, report, RemovalRemoved, RemovalNotProcessed, RemovalNotProcessed, RemovalNotProcessed)
		if !errors.Is(report[1].Err, context.Canceled) {
			t.Errorf("result 1 err = %v, want it to wrap context.Canceled", report[1].Err)
		}
	})
}

// A repeated ID (exact match) is applied once, at its first position.
func TestARepeatedIDIsAppliedOnce(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		s := stubStrict(t, okReplies(BatchStop, batchIDs[0], batchIDs[1])...)

		report := ApplyToContainers(context.Background(), BatchStop, []string{batchIDs[0], batchIDs[1], batchIDs[0]})

		if len(s.calls) != 2 {
			t.Fatalf("journal = %q, want one stop per distinct ID", journal(s))
		}
		wantStatuses(t, report, RemovalRemoved, RemovalRemoved)
	})
}

func TestIsBatchVerbKnowsTheSixOnly(t *testing.T) {
	for _, verb := range allBatchVerbs {
		if !IsBatchVerb(verb) {
			t.Errorf("IsBatchVerb(%q) = false", verb)
		}
	}
	for _, verb := range []BatchVerb{"", "kill", "rm", "compose", "stop -f"} {
		if IsBatchVerb(verb) {
			t.Errorf("IsBatchVerb(%q) = true", verb)
		}
	}
}

// blockingRm is a runner whose `rm` never answers by itself: it returns when its context ends,
// as a CLI killed by exec.CommandContext does.
type blockingRm struct{ *stubRunner }

func (b blockingRm) Run(dc dockerCmd) ([]byte, error) {
	if len(dc.Args) > 0 && dc.Args[0] == "rm" {
		b.calls = append(b.calls, dc)
		if dc.Ctx == nil {
			return nil, errors.New("rm has no context: a silent daemon would block it for good")
		}
		<-dc.Ctx.Done()
		return nil, errors.New("signal: killed")
	}
	return b.stubRunner.Run(dc)
}

// The `rm` of a delete is out of reach of the batch's cancellation, so it has a deadline of its
// own: a daemon that stops answering after the `stop` is a refusal, not a target blocked for good.
func TestTheRmOfADeleteEndsAtItsDeadline(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		previous := batchRmDeadline
		batchRmDeadline = 50 * time.Millisecond
		t.Cleanup(func() { batchRmDeadline = previous })
		s := stubStrict(t, reply{argv: []string{"stop", batchIDs[0]}})
		runner = blockingRm{s}
		t.Cleanup(func() { runner = s })

		done := make(chan RemovalResult, 1)
		go func() { done <- ApplyToContainer(context.Background(), BatchDelete, batchIDs[0]) }()

		select {
		case r := <-done:
			if r.Status != RemovalRefused || r.Reason != ReasonOther {
				t.Errorf("result = %+v, want a refusal (ReasonOther) once the rm overran", r)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the rm of a delete never ended: it has no deadline")
		}
	})
}
