package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-53 (DEVDESK-868): the lists a view freezes hold the SHORT IDs `ps` prints (12 hex), and
// DEVDESK-949 says a lot of several containers must not act on a short ID (a container can be
// NAMED like another one's short ID, and the engine resolves a name before a prefix).
// ResolveContainerIDs turns the frozen short IDs into full IDs with ONE `ps -a -q --no-trunc`
// (the read OC-22 and OC-25 already use, probed on docker 29.10.1 and 28.5.2 and podman 6.2.1
// and 5.8.11), joining by prefix, never by name, never by a filter, never with the project.
//
//	func ResolveContainerIDs(ctx context.Context, shortIDs []string) (map[string]string, error)
//
// PROPOSED (the story leaves the mechanism open): the signature and the choice of `ps` over an
// `inspect` of the short IDs (an inspect resolves a short ID the way the engine does, which is the
// very thing to avoid). The views' half is internal/ui/containers/project_scope_*_test.go.

var scopePs = []string{"ps", "-a", "-q", "--no-trunc"}

// scopeFull is a 64-hex ID of container n: the first 12 characters differ from every other's.
func scopeFull(n int) string { return usageID(n) }

func scopeShort(full string) string { return full[:12] }

// ps prints the IDs newest first, so a join by position fails.
func scopePsOf(ids ...string) string {
	var b strings.Builder
	for i := len(ids) - 1; i >= 0; i-- {
		b.WriteString(ids[i] + "\n")
	}
	return b.String()
}

// Each short ID is mapped to its full ID, whatever the order `ps` prints; the engine is asked ONE
// question, exactly `ps -a -q --no-trunc`, and the containers nobody asked about are not in the map.
func TestResolveContainerIDsMapsEachShortIDToItsFullIDWithOnePs(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		all := []string{scopeFull(1), scopeFull(2), scopeFull(3), scopeFull(4), scopeFull(5), scopeFull(6)}
		s := stubStrict(t, reply{argv: scopePs, out: scopePsOf(all...)})
		asked := []string{scopeShort(all[3]), scopeShort(all[0]), scopeShort(all[2])}

		got, err := ResolveContainerIDs(context.Background(), asked)

		if err != nil {
			t.Fatalf("ResolveContainerIDs() error = %v", err)
		}
		want := map[string]string{scopeShort(all[3]): all[3], scopeShort(all[0]): all[0], scopeShort(all[2]): all[2]}
		if len(got) != len(want) {
			t.Fatalf("ResolveContainerIDs() = %v, want %v", got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("ResolveContainerIDs()[%q] = %q, want %q", k, got[k], v)
			}
		}
		if calls := callsOf(s); len(calls) != 1 || !slices.Equal(calls[0], scopePs) {
			t.Errorf("the engine was asked %q, want exactly one %q", calls, scopePs)
		}
	})
}

// A short ID the engine no longer holds is absent from the map and is not an error: the caller
// reports the container as gone. A repeated short ID is one entry.
func TestResolveContainerIDsLeavesAGoneContainerOutOfTheMap(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: scopePs, out: scopePsOf(scopeFull(1), scopeFull(3))})

		got, err := ResolveContainerIDs(context.Background(), []string{scopeShort(scopeFull(1)), scopeShort(scopeFull(2)), scopeShort(scopeFull(1))})

		if err != nil {
			t.Fatalf("ResolveContainerIDs() error = %v", err)
		}
		if len(got) != 1 || got[scopeShort(scopeFull(1))] != scopeFull(1) {
			t.Errorf("ResolveContainerIDs() = %v, want only %q", got, scopeShort(scopeFull(1)))
		}
		if _, ok := got[scopeShort(scopeFull(2))]; ok {
			t.Error("a container the engine does not hold is in the map")
		}
	})
}

// A frozen ID that is already a full ID (a caller that read it with --no-trunc) maps to itself,
// when the engine holds it.
func TestResolveContainerIDsAcceptsAFullIDAsItsOwnShort(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: scopePs, out: scopePsOf(scopeFull(1))})

		got, err := ResolveContainerIDs(context.Background(), []string{scopeFull(1)})

		if err != nil || got[scopeFull(1)] != scopeFull(1) {
			t.Errorf("ResolveContainerIDs() = %v, %v; want the full ID mapped to itself", got, err)
		}
	})
}

// Nothing to resolve asks the engine nothing and returns an empty map.
func TestResolveContainerIDsOfNothingRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stub(t, &stubRunner{})

		got, err := ResolveContainerIDs(context.Background(), nil)

		if err != nil || len(got) != 0 {
			t.Errorf("ResolveContainerIDs(nil) = %v, %v; want an empty map and no error", got, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("the engine was asked %q for nothing", callsOf(s))
		}
	})
}

// A malformed short ID (not lowercase hex, an option, a name, 11 or 65 characters) is refused with
// ErrInvalidContainerID BEFORE anything is built: not even the `ps` runs.
func TestResolveContainerIDsRefusesAMalformedIDBeforeAskingTheEngine(t *testing.T) {
	bad := []string{"-f", "web", "ABCDEF123456", "abc", "a1a1a1a1a1a", strings.Repeat("a", 65), "a1a1a1a1a1a1 ", ""}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, id := range bad {
			t.Run(id, func(t *testing.T) {
				s := stub(t, &stubRunner{})

				got, err := ResolveContainerIDs(context.Background(), []string{scopeShort(scopeFull(1)), id})

				if !errors.Is(err, ErrInvalidContainerID) {
					t.Errorf("error = %v, want one that wraps ErrInvalidContainerID", err)
				}
				if len(got) != 0 {
					t.Errorf("ResolveContainerIDs() = %v with an error: a partial map would run on part of a list", got)
				}
				if len(s.calls) != 0 {
					t.Errorf("the engine was asked %q for a list holding %q", callsOf(s), id)
				}
			})
		}
	})
}

// It fails closed, with a nil map, whenever the answer cannot be trusted: two containers share
// the short ID asked for (the engine would be free to pick), `ps` fails, prints an option, prints a
// truncated ID (the engine ignored --no-trunc) or an ID with a prefix, or prints a blank line.
func TestResolveContainerIDsFailsClosed(t *testing.T) {
	twin := scopeFull(1)[:12] + strings.Repeat("e", 52)
	cases := []struct {
		name string
		r    reply
	}{
		{"two containers share the short ID", reply{argv: scopePs, out: scopePsOf(scopeFull(1), twin, scopeFull(2))}},
		{"ps fails", reply{argv: scopePs, err: errors.New("exit status 1")}},
		{"ps prints an option", reply{argv: scopePs, out: "-f\n"}},
		{"ps prints a truncated ID", reply{argv: scopePs, out: scopeShort(scopeFull(1)) + "\n"}},
		{"ps prints a sha256: prefix", reply{argv: scopePs, out: "sha256:" + scopeFull(1) + "\n"}},
		{"ps prints a name", reply{argv: scopePs, out: "web\n"}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				stubStrict(t, tt.r)

				got, err := ResolveContainerIDs(context.Background(), []string{scopeShort(scopeFull(1)), scopeShort(scopeFull(2))})

				if err == nil {
					t.Error("ResolveContainerIDs() error = nil, want an error: a list that was not understood must not run")
				}
				if len(got) != 0 {
					t.Errorf("ResolveContainerIDs() = %v with an error", got)
				}
			})
		}
	})
}

// An engine that is absent is the typed unavailability (OC-24), found with errors.As, and nothing
// is run.
func TestResolveContainerIDsWithNoEngineIsUnavailable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stub(t, &stubRunner{missing: true})

		_, err := ResolveContainerIDs(context.Background(), []string{scopeShort(scopeFull(1))})

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) {
			t.Errorf("error = %v, want an *UnavailableError", err)
		}
		if len(s.calls) != 0 {
			t.Errorf("the engine was asked %q although its binary is absent", callsOf(s))
		}
	})
}

// The caller's context is the call's: a context that is already over runs nothing (the lot was
// cancelled), and a live one is the one the engine call carries.
func TestResolveContainerIDsHonoursTheCallersContext(t *testing.T) {
	t.Run("already cancelled", func(t *testing.T) {
		s := stub(t, &stubRunner{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		got, err := ResolveContainerIDs(ctx, []string{scopeShort(scopeFull(1))})

		if !errors.Is(err, context.Canceled) || len(got) != 0 {
			t.Errorf("ResolveContainerIDs() = %v, %v; want a context.Canceled error and no map", got, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("the engine was asked %q after the cancellation", callsOf(s))
		}
	})
	t.Run("carried to the call", func(t *testing.T) {
		type key struct{}
		ctx := context.WithValue(context.Background(), key{}, "mine")
		s := stubStrict(t, reply{argv: scopePs, out: scopePsOf(scopeFull(1))})

		if _, err := ResolveContainerIDs(ctx, []string{scopeShort(scopeFull(1))}); err != nil {
			t.Fatalf("ResolveContainerIDs() error = %v", err)
		}

		if len(s.calls) != 1 || s.calls[0].Ctx == nil || s.calls[0].Ctx.Value(key{}) != "mine" {
			t.Errorf("the engine call does not carry the caller's context: %+v", s.calls)
		}
	})
}

// A project value that reaches the bound of parseProject may be one cut in two: no scope is
// offered for it. A 4-byte rune at the bound is backed off by at most three bytes.
func TestProjectMayBeCutAtTheBoundOfParseProject(t *testing.T) {
	for _, tt := range []struct {
		length int
		want   bool
	}{{0, false}, {100, false}, {252, false}, {253, true}, {256, true}} {
		if got := ProjectMayBeCut(strings.Repeat("p", tt.length)); got != tt.want {
			t.Errorf("ProjectMayBeCut(%d bytes) = %v, want %v", tt.length, got, tt.want)
		}
	}
	// What parseProject really returns for a longer value is flagged, whatever the rune widths.
	for _, r := range []string{"p", "é", "€", "😀"} {
		raw := strings.Repeat(r, 300)
		if got := parseProject(`"` + raw + `"`); !ProjectMayBeCut(got) {
			t.Errorf("a cut value of %q (%d bytes) is not flagged", r, len(got))
		}
	}
}
