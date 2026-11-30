package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3b (DEVDESK-970), step B2 (plan E10, E11): a failed creation may leave nodes that the
// engine is still creating after the tool returned (measured on Docker, probe section 10, end: 3 s
// nothing, 10 s `Created`, 30 s `Up`, and no `Deleted nodes:` line). The backend does not wait,
// does not read again and does not delete (that would be the compensation of OC-64): it says so,
// and the caller reads the list again after NodesMayAppearWithin. What the code is expected to offer
// (errors.go):
//
//	type Error struct { ...; NodesMayRemain bool; ... }      // exported field, set by the backend
//	const NodesMayAppearWithin = 30 * time.Second
//	func NodesMayRemain(err error) bool                      // a *Error in the chain with the flag set
//
// The flag changes nothing of what the user reads: Error() stays the fixed words of the class and
// UserMessage() the fixed sentence.

func TestNodesMayAppearWithinIsThirtySeconds(t *testing.T) {
	if cluster.NodesMayAppearWithin != 30*time.Second {
		t.Errorf("NodesMayAppearWithin = %v, want 30s (probe section 10: `Up` at 30 s)", cluster.NodesMayAppearWithin)
	}
}

func TestNodesMayRemain(t *testing.T) {
	dev := mustName(t, "dev")
	flagged := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "a line of the tool", nil)
	flagged.NodesMayRemain = true
	plain := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, "a line of the tool", nil)

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"an error of no class", errors.New("boom"), false},
		{"a cancellation", context.Canceled, false},
		{"a deadline", context.DeadlineExceeded, false},
		{"a *Error without the flag", plain, false},
		{"a *Error with the flag", flagged, true},
		{"the flagged error, wrapped once", fmt.Errorf("creating: %w", flagged), true},
		{"the flagged error, wrapped twice", fmt.Errorf("a: %w", fmt.Errorf("b: %w", flagged)), true},
		{"the plain error, wrapped", fmt.Errorf("creating: %w", plain), false},
		{"a joined error that holds the flagged one", errors.Join(errors.New("other"), flagged), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.NodesMayRemain(tt.err); got != tt.want {
				t.Errorf("NodesMayRemain = %v, want %v", got, tt.want)
			}
		})
	}
}

// The flag is for the caller that reads the list again; what the user reads and what errors.Is
// matches does not move with it, for any class.
func TestTheFlagChangesNothingTheUserReads(t *testing.T) {
	dev := mustName(t, "dev")
	for _, class := range allClasses {
		plain := cluster.NewError(class, cluster.OpCreate, dev, "the same line", nil)
		flagged := cluster.NewError(class, cluster.OpCreate, dev, "the same line", nil)
		flagged.NodesMayRemain = true

		if plain.Error() != flagged.Error() {
			t.Errorf("%s: Error() = %q with the flag, %q without", class, flagged.Error(), plain.Error())
		}
		if plain.UserMessage() != flagged.UserMessage() {
			t.Errorf("%s: UserMessage() = %q with the flag, %q without", class, flagged.UserMessage(), plain.UserMessage())
		}
		if plain.LogText() != flagged.LogText() {
			t.Errorf("%s: LogText() = %q with the flag, %q without", class, flagged.LogText(), plain.LogText())
		}
		if cluster.ClassOf(flagged) != class {
			t.Errorf("%s: ClassOf = %v with the flag", class, cluster.ClassOf(flagged))
		}
	}
	e := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil)
	e.NodesMayRemain = true
	if !errors.Is(e, cluster.ErrTimeout) {
		t.Error("a flagged ClassTimeout no longer matches ErrTimeout")
	}
}
