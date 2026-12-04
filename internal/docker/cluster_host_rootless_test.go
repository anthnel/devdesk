package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-61b1 (DEVDESK-878): ReadClusterHost also reads, from a Podman, whether the engine runs without root, which
// cgroup version it sees and which controllers it may use. It is the same ONE `info --format` call; the
// template is Templates.ClusterHost (internal/engine/cluster_host_rootless_test.go). The result is
// ClusterHost{CPUs, MemTotal, Rootless RootlessState, Cgroup int, Controllers []string}.
//
// Each field is read on its own, on the tab-separated line the engine printed, in the order of the template:
//   - Rootless: exactly `true` or `false`, else RootlessUnknown.
//   - Cgroup: exactly `v1` or `v2` (1 or 2), else 0. A bare `2` is Docker's shape, not Podman's: unknown.
//   - Controllers: exactly the template's list `[a b c]` (brackets, names separated by spaces), every name
//     matching [a-z_]{1,32}, at most 32 names. `[]` is a list that is known and empty. Anything else (no
//     brackets, a JSON list, a name outside the filter, more than 32 names) is nil, as a whole: the reader
//     keeps nothing of a text it does not fully recognize.
//   - A field that is missing (a line with fewer fields) is unknown. Nothing else of the engine's text is kept,
//     so no path, user or raw output can reach a surface through it.
//   - Docker reads none of the three, whatever its line holds: the rule is Podman's only.
//
// What is measured and what is not: the five-field line of measuredRootless and measuredRootful was run as one on
// Podman 6.2.1 and 5.8.11, rootless and rootful (docs/measurements/2026-12-04-cluster-rootless.md, "The five-field
// line, run as one"). Only its first two fields differ here: the note's VM says `2` CPUs and 3027984384 bytes, these
// tests write `4` and 8 GiB. The three fields after them are the measured values. Every other line below is DERIVED from
// that shape with other values: a rootless engine with no cpu, cgroup v1 and an empty list were not observed on
// a machine (section 5 of the note). They test the reader, not the engine.

// pinEngineFor pins the engine for the test and puts the previous one back at the end, whatever stubStrict
// captured: stub restores the engine that was current when it was called, which is already the pinned one.
func pinEngineFor(t *testing.T, name string) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	useEngine(t, name)
}

// The two lines are the measured shape, run as one on both Podman versions; the CPU and memory values are not the
// VM's (see the header), the three fields after them are.
const (
	measuredRootless = "4\t8589934592\ttrue\tv2\t[cpuset cpu io memory pids]\n"
	measuredRootful  = "4\t8589934592\tfalse\tv2\t[cpuset cpu io memory hugetlb pids rdma misc]\n"
)

func names(n int, name string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = name
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func TestReadClusterHostReadsTheMeasuredPodmanFacts(t *testing.T) {
	tests := []struct {
		name        string
		out         string
		rootless    RootlessState
		controllers []string
	}{
		{"rootless, as measured on Podman 6.2.1 and 5.8.11", measuredRootless, RootlessYes, []string{"cpuset", "cpu", "io", "memory", "pids"}},
		{"rootful, as measured", measuredRootful, RootlessNo, []string{"cpuset", "cpu", "io", "memory", "hugetlb", "pids", "rdma", "misc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pinEngineFor(t, engine.Podman)
			stubStrict(t, reply{argv: hostArgv(engine.Podman), out: tt.out})

			got, err := ReadClusterHost(context.Background())

			if err != nil {
				t.Fatal(err)
			}
			if got.CPUs != 4 || got.MemTotal != 8589934592 {
				t.Errorf("CPUs, MemTotal = %d, %d, want the two numbers in front of the new fields", got.CPUs, got.MemTotal)
			}
			if got.Rootless != tt.rootless || got.Cgroup != 2 || !slices.Equal(got.Controllers, tt.controllers) {
				t.Errorf("(Rootless, Cgroup, Controllers) = (%v, %d, %v), want (%v, 2, %v)", got.Rootless, got.Cgroup, got.Controllers, tt.rootless, tt.controllers)
			}
		})
	}
}

// Derived states, not measured: the shapes the controls must act on, written with the measured placeholders.
func TestReadClusterHostReadsTheStatesTheControlsActOn(t *testing.T) {
	tests := []struct {
		name        string
		fields      string // after the CPUs and the memory
		rootless    RootlessState
		cgroup      int
		controllers []string
		known       bool // Controllers is a known list (may be empty)
	}{
		{"derived: rootless, cpu not delegated", "true\tv2\t[memory pids]", RootlessYes, 2, []string{"memory", "pids"}, true},
		{"derived: rootless, cgroup v1", "true\tv1\t[]", RootlessYes, 1, nil, true},
		{"derived: rootless, nothing delegated", "true\tv2\t[]", RootlessYes, 2, nil, true},
		{"spaces around the values are not part of them", " true \t v2 \t [cpu memory] ", RootlessYes, 2, []string{"cpu", "memory"}, true},
		{"a controller name of 32 characters", "true\tv2\t[" + strings.Repeat("a", 32) + "]", RootlessYes, 2, []string{strings.Repeat("a", 32)}, true},
		{"32 controllers", "true\tv2\t" + names(32, "cpu"), RootlessYes, 2, slices.Repeat([]string{"cpu"}, 32), true},
		{"a controller name with an underscore", "true\tv2\t[misc_ctl]", RootlessYes, 2, []string{"misc_ctl"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pinEngineFor(t, engine.Podman)
			stubStrict(t, reply{argv: hostArgv(engine.Podman), out: "4\t1000\t" + tt.fields + "\n"})

			got, err := ReadClusterHost(context.Background())

			if err != nil {
				t.Fatal(err)
			}
			if got.Rootless != tt.rootless || got.Cgroup != tt.cgroup {
				t.Errorf("(Rootless, Cgroup) = (%v, %d), want (%v, %d)", got.Rootless, got.Cgroup, tt.rootless, tt.cgroup)
			}
			if tt.known && got.Controllers == nil {
				t.Errorf("Controllers is nil (unknown), want the known list %v", tt.controllers)
			}
			if !slices.Equal(got.Controllers, tt.controllers) {
				t.Errorf("Controllers = %v, want %v", got.Controllers, tt.controllers)
			}
		})
	}
}

// What it cannot read fully is unknown, and unknown greys nothing: not knowing is not knowing it is a no.
func TestAnUnreadableRootlessFieldIsUnknown(t *testing.T) {
	cpu := []string{"cpu"} // a field that does not read leaves the others as they are
	tests := []struct {
		name        string
		fields      string
		rootless    RootlessState
		cgroup      int
		controllers []string // nil when the list itself is unreadable: it is dropped as a whole, the other fields stay
	}{
		{"a rootless word that is not a boolean", "maybe\tv2\t[cpu]", RootlessUnknown, 2, cpu},
		{"a capitalised boolean", "True\tv2\t[cpu]", RootlessUnknown, 2, cpu},
		{"an empty rootless field", "\tv2\t[cpu]", RootlessUnknown, 2, cpu},
		{"a cgroup version that does not exist", "true\tv3\t[cpu]", RootlessYes, 0, cpu},
		{"a cgroup version without its v (Docker's shape)", "true\t2\t[cpu]", RootlessYes, 0, cpu},
		{"an empty cgroup field", "true\t\t[cpu]", RootlessYes, 0, cpu},
		{"a list with no brackets", "true\tv2\tcpu memory", RootlessYes, 2, nil},
		{"a JSON list (not the measured form)", `true` + "\t" + `v2` + "\t" + `["cpu","memory"]`, RootlessYes, 2, nil},
		{"a name that is a path", "true\tv2\t[cpu /home/anyone]", RootlessYes, 2, nil},
		{"a name in capitals", "true\tv2\t[CPU memory]", RootlessYes, 2, nil},
		{"a name with a digit", "true\tv2\t[cpu2]", RootlessYes, 2, nil},
		{"a name with an escape sequence", "true\tv2\t[cpu \x1b[31m]", RootlessYes, 2, nil},
		{"a name of 33 characters", "true\tv2\t[" + strings.Repeat("a", 33) + "]", RootlessYes, 2, nil},
		{"33 names", "true\tv2\t" + names(33, "cpu"), RootlessYes, 2, nil},
		{"an empty list field", "true\tv2\t", RootlessYes, 2, nil},
		{"only the rootless field", "true", RootlessYes, 0, nil},
		{"only the two numbers (the shape before OC-61b1)", "", RootlessUnknown, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pinEngineFor(t, engine.Podman)
			line := "4\t1000"
			if tt.fields != "" {
				line += "\t" + tt.fields
			}
			stubStrict(t, reply{argv: hostArgv(engine.Podman), out: line + "\n"})

			got, err := ReadClusterHost(context.Background())

			if err != nil {
				t.Fatalf("err = %v, want none: an unreadable field is unknown, not an error", err)
			}
			if got.CPUs != 4 || got.MemTotal != 1000 {
				t.Errorf("CPUs, MemTotal = %d, %d: a field that does not read must not take the numbers with it", got.CPUs, got.MemTotal)
			}
			if got.Rootless != tt.rootless || got.Cgroup != tt.cgroup || !slices.Equal(got.Controllers, tt.controllers) || (tt.controllers == nil) != (got.Controllers == nil) {
				t.Errorf("(Rootless, Cgroup, Controllers) = (%v, %d, %v), want (%v, %d, %v)", got.Rootless, got.Cgroup, got.Controllers, tt.rootless, tt.cgroup, tt.controllers)
			}
		})
	}
}

// Docker: none of the three, whatever the line holds (the template has no such field; a stub that answers
// them anyway is not read).
func TestReadClusterHostReadsNoRootlessFieldOnDocker(t *testing.T) {
	pinEngineFor(t, engine.Docker)
	stubStrict(t, reply{argv: hostArgv(engine.Docker), out: measuredRootless})

	got, err := ReadClusterHost(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if got.CPUs != 4 || got.MemTotal != 8589934592 {
		t.Errorf("CPUs, MemTotal = %d, %d, want the numbers still read", got.CPUs, got.MemTotal)
	}
	if got.Rootless != RootlessUnknown || got.Cgroup != 0 || got.Controllers != nil {
		t.Errorf("(Rootless, Cgroup, Controllers) = (%v, %d, %v) on Docker, want (unknown, 0, nil): the rule is Podman's only", got.Rootless, got.Cgroup, got.Controllers)
	}
}

// Nothing of the engine's text is kept but the filtered values: a hostile line leaves none of itself in the
// struct, so it cannot reach a footer, a help or a log through it.
func TestNothingButFilteredValuesIsKept(t *testing.T) {
	const hostile = "/home/canary-user/.config/containers"
	pinEngineFor(t, engine.Podman)
	stubStrict(t, reply{argv: hostArgv(engine.Podman), out: "4\t1000\ttrue\tv2\t[cpu " + hostile + "]\n"})

	got, err := ReadClusterHost(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", got); strings.Contains(text, "canary-user") || strings.Contains(text, "/home") {
		t.Errorf("the result holds the engine's raw text: %s", text)
	}
}

// A failing engine gives no partial line and no fact.
func TestAFailingEngineGivesNoRootlessFact(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: hostArgv(shape.Name), err: exitWith("Error: setting up the process\n")})

		got, err := ReadClusterHost(context.Background())

		if err == nil {
			t.Fatal("a failing engine gave no error")
		}
		if got.Rootless != RootlessUnknown || got.Cgroup != 0 || got.Controllers != nil {
			t.Errorf("a failing engine came with %+v", got)
		}
	})
}

// Still ONE call per read, on both engines, with the engine's own template.
func TestTheRootlessFieldsCostNoSecondCall(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: hostArgv(shape.Name), out: measuredRootless})

		if _, err := ReadClusterHost(context.Background()); err != nil {
			t.Fatal(err)
		}

		if len(s.calls) != 1 {
			t.Errorf("%d engine calls, want exactly 1: %q", len(s.calls), callsOf(s))
		}
	})
}
