package docker

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-61b3 (DEVDESK-878), step 3.1: what the engine says of this machine, for the cluster controls.
//
// Expected production API (internal/docker/cluster_host.go, internal/engine/engine.go):
//
//	type ClusterHost struct { CPUs int; MemTotal int64 } // 61b1 adds Rootless, Cgroup, Controllers
//	func ReadClusterHost(ctx context.Context) (ClusterHost, error)
//
// ONE `<engine> info --format <Templates.ClusterHost>`, the template that is the Info one measured on both
// engines (§3.67) in this change. FetchCapacity and the dashboard do not change. The read goes through the
// runner with the context, fails with the typed classes of OC-24 (an engine that cannot be asked is an
// *UnavailableError), and treats a number it cannot read as unknown (0, nil), unlike FetchCapacity, which
// refuses it: the caller (the cluster controls) must never grey anything for a figure it could not read.

// clusterHostTemplate is the template of each engine, spelled here from the measurement (§3.67) and not read
// from Templates.ClusterHost, so a template that drifts from the measured one fails the test.
func clusterHostTemplate(name string) string {
	if name == engine.Podman {
		// OC-61b1: CPUs and memory, then the three fields a rootless Podman is judged on, as measured.
		return "{{.Host.CPUs}}\t{{.Host.MemTotal}}\t{{.Host.Security.Rootless}}\t{{.Host.CgroupsVersion}}\t{{.Host.CgroupControllers}}"
	}
	return "{{.NCPU}}\t{{.MemTotal}}"
}

func hostArgv(name string) []string { return []string{"info", "--format", clusterHostTemplate(name)} }

func TestReadClusterHostAsksTheEnginesOwnTemplate(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: hostArgv(shape.Name), out: "8\t16777216000\n"})

		got, err := ReadClusterHost(context.Background())

		if err != nil {
			t.Fatal(err)
		}
		if got.CPUs != 8 || got.MemTotal != 16777216000 {
			t.Errorf("ReadClusterHost = %+v, want 8 CPUs and 16777216000 bytes", got)
		}
		// ONE call: the cost is one process on top of the detection (about 240 ms measured).
		if len(s.calls) != 1 {
			t.Errorf("%d engine calls, want exactly 1: %q", len(s.calls), callsOf(s))
		}
	})
}

func TestTheClusterHostTemplateIsTheMeasuredOne(t *testing.T) {
	for _, name := range engine.Names() {
		got := engine.ShapeFor(name).Templates.ClusterHost
		if want := clusterHostTemplate(name); got != want {
			t.Errorf("%s: Templates.ClusterHost = %q, want %q (the Info shape measured in §3.67, then the rootless fields measured on 2026-12-04)", name, got, want)
		}
	}
}

// What the dashboard reads is unchanged.
func TestFetchCapacityStillReadsItsOwnTemplate(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: []string{"info", "--format", shape.Templates.Info}, out: "4\t2048\n"})

		got, err := FetchCapacity()

		if err != nil || got.Cores != 4 || got.MemTotal != 2048 {
			t.Errorf("FetchCapacity = (%+v, %v), want 4 cores and 2048 bytes", got, err)
		}
	})
}

// A figure it cannot read is unknown, not an error: the controls never grey for something not read.
func TestAnUnreadableNumberIsUnknownNotAnError(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want ClusterHost
	}{
		{"an unreadable CPU count", "abc\t16000\n", ClusterHost{CPUs: 0, MemTotal: 16000}},
		{"an unreadable memory", "4\txyz\n", ClusterHost{CPUs: 4, MemTotal: 0}},
		{"two unreadable numbers", "abc\txyz\n", ClusterHost{}},
		{"an empty field", "\t16000\n", ClusterHost{CPUs: 0, MemTotal: 16000}},
		{"spaces around the numbers", " 4 \t 16000 \n", ClusterHost{CPUs: 4, MemTotal: 16000}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				stubStrict(t, reply{argv: hostArgv(shape.Name), out: tt.out})

				got, err := ReadClusterHost(context.Background())

				if err != nil {
					t.Fatalf("err = %v, want none: an unreadable number is unknown", err)
				}
				if got.CPUs != tt.want.CPUs || got.MemTotal != tt.want.MemTotal {
					t.Errorf("ReadClusterHost(%q) = %+v, want %+v", tt.out, got, tt.want)
				}
			})
		}
	})
}

// An engine that cannot be asked is typed, with the probed class, the engine and the label (OC-24).
func TestReadClusterHostClassifiesAnUnavailableEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, p := range probedAnswers {
			if p.engine != shape.Name || p.want == UnavailabilityUnknown {
				continue
			}
			t.Run(p.String(), func(t *testing.T) {
				stubStrict(t, reply{argv: hostArgv(shape.Name), err: exitWith(p.stderr)})

				got, err := ReadClusterHost(context.Background())

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) {
					t.Fatalf("error = %v, want an *UnavailableError", err)
				}
				if unavailable.Reason != p.want || unavailable.Engine != shape.Name {
					t.Errorf("(Reason, Engine) = (%d, %q), want (%d, %q)", unavailable.Reason, unavailable.Engine, p.want, shape.Name)
				}
				if want := shape.Name + " info"; unavailable.Label != want {
					t.Errorf("Label = %q, want %q", unavailable.Label, want)
				}
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Error("errors.As(*exec.ExitError) is false: the cause chain is cut")
				}
				if got.CPUs != 0 || got.MemTotal != 0 {
					t.Errorf("an unavailable engine came with %+v", got)
				}
			})
		}
	})
}

// Any other failure is an error too, with nothing read, and its text is the log's, not the footer's.
func TestReadClusterHostReturnsAnErrorForAFailingEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: hostArgv(shape.Name), err: exitWith("some other failure\n")})

		got, err := ReadClusterHost(context.Background())

		if err == nil {
			t.Fatal("a failing engine gave no error")
		}
		if got.CPUs != 0 || got.MemTotal != 0 {
			t.Errorf("a failing engine came with %+v", got)
		}
		if LogText(err) == "" {
			t.Error("LogText(err) is empty: the line of the journal would say nothing")
		}
	})
}

func TestReadClusterHostWithoutTheEngineBinary(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t) // nothing may run once the binary is absent
		s.missing = true

		_, err := ReadClusterHost(context.Background())

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound || unavailable.Engine != shape.Name {
			t.Fatalf("error = %v, want an *UnavailableError of reason EngineNotFound for %s", err, shape.Name)
		}
		if len(s.calls) != 0 {
			t.Errorf("ran %q with no binary", callsOf(s))
		}
	})
}

func TestReadClusterHostWithAnEndedContextCallsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for name, mk := range map[string]func() (context.Context, context.CancelFunc){
			"cancelled": func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			"deadline passed": func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			},
		} {
			t.Run(name, func(t *testing.T) {
				ctx, cancel := mk()
				defer cancel()
				s := stubStrict(t)

				got, err := ReadClusterHost(ctx)

				if err == nil || !errors.Is(err, ctx.Err()) {
					t.Fatalf("error = %v, want one that matches %v", err, ctx.Err())
				}
				if got.CPUs != 0 || got.MemTotal != 0 {
					t.Errorf("an ended context came with %+v", got)
				}
				if len(s.calls) != 0 {
					t.Errorf("an ended context ran %q", callsOf(s))
				}
			})
		}
	})
}

// ctx kills the read: the call carries it (cliRunner uses exec.CommandContext when Ctx is set), so the
// 10 s bound of the detection also bounds the engine.
func TestReadClusterHostHandsTheContextToTheEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: hostArgv(shape.Name), out: "1\t1\n"})
		type key struct{}
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "asked"))
		defer cancel()

		if _, err := ReadClusterHost(ctx); err != nil {
			t.Fatal(err)
		}

		if len(s.calls) != 1 {
			t.Fatalf("%d calls, want 1", len(s.calls))
		}
		if s.calls[0].Ctx == nil || s.calls[0].Ctx.Value(key{}) != "asked" {
			t.Errorf("the call carries the context %v, want the one that was given", s.calls[0].Ctx)
		}
	})
}
