package docker

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-29 (DEVDESK-827), criterion 6, at the engine boundary: the verbs `K` offers (the five of
// OC-29 and `kill`, OC-30, DEVDESK-828) each
// build the bare argv `<verb> <id>` on both engines, with no option of any kind (no `-t`,
// no `-a`, no `-i`, never a force), and a failure carries the engine's words only in the log
// text. The recorded fixtures of these verbs follow (DEVDESK-955); until then the argv is
// held here, strictly (stubStrict: any other argv fails the test).
//
// The verbs, with their functions. `stop` and `kill` are destructive for guard G3 (they only ever spell
// in this package), the other four are not.
var lifecycleVerbs = []struct {
	name string
	verb string
	call func(id string) error
}{
	{"StartContainer", "start", StartContainer},
	{"StopContainer", "stop", StopContainer},
	{"RestartContainer", "restart", RestartContainer},
	{"PauseContainer", "pause", PauseContainer},
	{"UnpauseContainer", "unpause", UnpauseContainer},
	{"KillContainer", "kill", KillContainer}, // OC-30, DEVDESK-828: SIGKILL, no `--signal`, no option
}

// The argv is exactly [verb, id], one run, output merged (both engines write their refusals
// to stderr), no word that could be read as an option.
func TestLifecycleVerbsBuildTheBareArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, fn := range lifecycleVerbs {
			for _, id := range goodIDs[kindContainer] {
				t.Run(fn.name+"/"+id[:12]+"/"+shape.Name, func(t *testing.T) {
					want := []string{fn.verb, id}
					s := stubStrict(t, reply{argv: want})

					if err := fn.call(id); err != nil {
						t.Fatalf("%s(%q) = %v, want nil", fn.name, id, err)
					}

					if len(s.calls) != 1 {
						t.Fatalf("%s(%q) ran %d invocations, want exactly one", fn.name, id, len(s.calls))
					}
					got := s.calls[0]
					if !slices.Equal(got.Args, want) {
						t.Errorf("%s(%q) ran %q, want exactly %q", fn.name, id, got.Args, want)
					}
					if !got.Combined {
						t.Errorf("%s(%q) did not merge stderr into its output: a refusal would be read as silence", fn.name, id)
					}
					for _, word := range got.Args[:len(got.Args)-1] {
						if strings.HasPrefix(word, "-") {
							t.Errorf("%s(%q) passes the option %q: the verbs take none here", fn.name, id, word)
						}
					}
				})
			}
		}
	})
}

// A failed verb is an *engineError: the engine's words stay in the log text, and the view
// puts none of them in the footer (internal/ui/containers, lifecycle_target_test.go).
func TestALifecycleFailureIsAnEngineErrorWhoseLogTextHoldsTheCause(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, fn := range lifecycleVerbs {
			t.Run(fn.name+"/"+shape.Name, func(t *testing.T) {
				id := goodIDs[kindContainer][0]
				cause := "Error response from daemon: container " + id + " is not paused"
				stubStrict(t, reply{argv: []string{fn.verb, id}, out: cause + "\n", err: errExit})

				err := fn.call(id)

				var failed *engineError
				if !errors.As(err, &failed) {
					t.Fatalf("%s(%q) = %v (%T), want an *engineError", fn.name, id, err, err)
				}
				if !strings.Contains(LogText(err), cause) {
					t.Errorf("LogText = %q, want it to hold the engine's words %q", LogText(err), cause)
				}
				if !errors.Is(err, errExit) {
					t.Errorf("%s(%q) lost the exit error: %v", fn.name, id, err)
				}
			})
		}
	})
}

// Podman writes a warning on stderr when `stop` or `restart` had to resort to SIGKILL, and
// exits 0 (measured 2026-11-28, docs/measurements/2026-11-28-container-lifecycle.md): the
// exit code decides, never the presence of text on stderr.
func TestAZeroExitWithAWarningOnStderrIsNotAFailure(t *testing.T) {
	const warning = `time="2026-11-28T10:00:00Z" level=warning msg="StopSignal SIGTERM failed to stop container ddc-x-c1 in 10 seconds, resorting to SIGKILL"` + "\n"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, fn := range lifecycleVerbs {
			if fn.verb != "stop" && fn.verb != "restart" {
				continue
			}
			t.Run(fn.name+"/"+shape.Name, func(t *testing.T) {
				id := goodIDs[kindContainer][0]
				stubStrict(t, reply{argv: []string{fn.verb, id}, out: warning + id + "\n"})

				if err := fn.call(id); err != nil {
					t.Errorf("%s(%q) = %v: a warning with exit code 0 is not a failure", fn.name, id, err)
				}
			})
		}
	})
}
