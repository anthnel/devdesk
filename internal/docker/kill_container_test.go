package docker

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-30 (DEVDESK-828), criterion 3, at the engine boundary: `KillContainer` sends SIGKILL and
// nothing else. Its signature takes the identifier only, so no signal can be chosen from outside;
// the bare argv `kill <id>` on both engines, the refusal of a malformed ID before anything is
// built, and the identifier tables are held by destructive_ids_test.go (destructiveByID) and
// lifecycle_argv_test.go (lifecycleVerbs), where `KillContainer` is listed next to `StopContainer`.
// What this file adds is what only `kill` has: a signal option in the identifier position.

// The signature is the pin: one identifier in, one error out. A `signal` parameter, a variadic
// option or an argv would change it and stop this file compiling.
var _ func(id string) error = KillContainer

// An identifier that reads as a signal option is refused like any other malformed one: it never
// reaches the argv, so `kill --signal=KILL <id>` or `kill -s HUP <id>` cannot be built through the ID.
func TestKillContainerRefusesAnIdentifierThatReadsAsASignalOption(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, bad := range []string{
			"--signal=KILL", "--signal", "-s", "-sHUP", "-s HUP", "-9", "-KILL",
			"0123456789ab --signal=HUP", "--signal=HUP 0123456789ab",
		} {
			t.Run(bad, func(t *testing.T) {
				s := stubStrict(t)

				err := KillContainer(bad)

				if !errors.Is(err, ErrInvalidContainerID) {
					t.Errorf("KillContainer(%q) = %v, want it to wrap ErrInvalidContainerID", bad, err)
				}
				if len(s.calls) != 0 {
					t.Errorf("KillContainer(%q) reached the runner with %q", bad, s.lastArgs())
				}
			})
		}
	})
}

// The refusal and the success are different outcomes of the same call: a valid ID the engine
// refuses (a container that is not running exits non-zero) is an *engineError, never the
// invalid-ID sentinel, so the view reads it as a failed action and not as a bad identifier.
func TestAKillTheEngineRefusesIsNotAnInvalidIDError(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		id := goodIDs[kindContainer][0]
		stubStrict(t, reply{argv: []string{"kill", id}, out: "Error: cannot kill container: " + id + ": container is not running\n", err: errExit})

		err := KillContainer(id)

		if err == nil {
			t.Fatal("KillContainer returned nil for a kill the engine refused")
		}
		if errors.Is(err, ErrInvalidContainerID) {
			t.Errorf("KillContainer(%q) = %v: a refusal of the engine is not an invalid identifier", id, err)
		}
		var failed *engineError
		if !errors.As(err, &failed) {
			t.Errorf("KillContainer(%q) = %v (%T), want an *engineError", id, err, err)
		}
	})
}
