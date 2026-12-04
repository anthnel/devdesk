package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61b3 (DEVDESK-878), step 3.2: what the engine says of this machine is read ONCE per detection, in the
// same Cmd as Detect (the router runs CheckPrerequisites in a Cmd with a 10 s deadline, Rule 110), and kept
// in Prerequisites.Host. Facts that cannot be read are unknown, and an unknown fact greys nothing (D14).
//
// Expected production API (internal/cluster/prerequisites.go, resources.go):
//
//	type HostFacts struct { Engine string; CPUs int; MemTotal int64 /* 0: unknown; 61b1 adds more */ }
//	type Facts struct { ...; Host HostFacts }                // what Assess keeps
//	type Prerequisites struct { ...; Host HostFacts }
//	func CheckPrerequisites(ctx context.Context, platform Platform, b Backend, openErr error,
//	    readHost func(context.Context) (HostFacts, error)) (Prerequisites, error) // readHost nil: no read
//
// HostFacts will hold a slice when 61b1 lands, so a test compares its fields, never the struct with ==.
// readHost runs after Detect and only when nothing blocks (a platform refused, a backend that did not open, a
// tool that is absent: no read); a tool that did not answer or an untested version does not block, so the
// host is read. A failure of readHost is no verdict: Host stays the zero value and nothing is blocked; the
// one error returned is the bare cancellation, as for Detect.

var bigHost = cluster.HostFacts{Engine: "docker", CPUs: 8, MemTotal: 16 * gib}

// counting is a readHost that counts its calls and answers with facts.
func counting(facts cluster.HostFacts, err error) (func(context.Context) (cluster.HostFacts, error), *int) {
	calls := 0
	return func(context.Context) (cluster.HostFacts, error) { calls++; return facts, err }, &calls
}

func TestAssessKeepsTheHostFacts(t *testing.T) {
	p := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: readyFake().Caps, Detected: true,
		Tool: cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"}, Host: bigHost,
	})
	if p.Host.Engine != "docker" || p.Host.CPUs != 8 || p.Host.MemTotal != 16*gib {
		t.Errorf("Host = %+v, want the facts that were given", p.Host)
	}
	if p.Blocks() || p.Problem != cluster.ProblemNone {
		t.Errorf("Problem = %v: facts of the host must not change the verdict", p.Problem)
	}
	// No facts: the zero value, which knows nothing and says nothing.
	zero := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: readyFake().Caps, Detected: true})
	if zero.Host.CPUs != 0 || zero.Host.MemTotal != 0 || zero.Host.Engine != "" {
		t.Errorf("Host = %+v with no facts, want the zero value", zero.Host)
	}
}

func TestCheckPrerequisitesKeepsWhatTheEngineSaid(t *testing.T) {
	read, calls := counting(bigHost, nil)
	f := readyFake()

	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, read)

	if err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("the engine was read %d times, want exactly 1 per detection", *calls)
	}
	if p.Host.Engine != "docker" || p.Host.CPUs != 8 || p.Host.MemTotal != 16*gib {
		t.Errorf("Host = %+v, want the facts the engine gave", p.Host)
	}
	if p.Tool.Version != "1.0.0" || p.Blocks() {
		t.Errorf("Tool = %+v, Blocks() = %v: reading the host changed the verdict", p.Tool, p.Blocks())
	}
}

// The read happens when the controls ran to the end; it never happens before a refusal.
func TestHostFactsAreReadOnlyWhenNothingBlocks(t *testing.T) {
	tests := []struct {
		name     string
		platform cluster.Platform
		openErr  error
		detect   error
		version  string
		want     int
	}{
		{"nothing in the way", cluster.PlatformLinux, nil, nil, "1.0.0", 1},
		{"wsl2", cluster.PlatformWSL2, nil, nil, "1.0.0", 1},
		{"an untested version does not block", cluster.PlatformLinux, nil, nil, "9.9.9", 1},
		{"a tool that did not answer does not block", cluster.PlatformLinux, nil, detectFailure(cluster.ClassUnknown, "boom"), "", 1},
		{"a platform that is refused", cluster.PlatformDarwin, nil, nil, "1.0.0", 0},
		{"wsl1", cluster.PlatformWSL1, nil, nil, "1.0.0", 0},
		{"a backend that did not open", cluster.PlatformLinux, cluster.ErrBackendNotLinked, nil, "1.0.0", 0},
		{"an engine refused at the opening", cluster.PlatformLinux, cluster.ErrInvalidEngine, nil, "1.0.0", 0},
		{"no tool", cluster.PlatformLinux, nil, detectFailure(cluster.ClassToolNotFound, ""), "", 0},
		{"an engine the tool cannot use", cluster.PlatformLinux, nil, detectFailure(cluster.ClassEngineNotSupported, ""), "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFake()
			f.DetectErr = tt.detect
			if tt.version != "" {
				f.ToolResult.Version = tt.version
			}
			var b cluster.Backend = f
			if tt.openErr != nil {
				b = nil
			}
			read, calls := counting(bigHost, nil)

			p, err := cluster.CheckPrerequisites(context.Background(), tt.platform, "", b, tt.openErr, read)

			if err != nil {
				t.Fatal(err)
			}
			if *calls != tt.want {
				t.Errorf("the engine was read %d times, want %d", *calls, tt.want)
			}
			if tt.want == 0 && (p.Host.CPUs != 0 || p.Host.MemTotal != 0) {
				t.Errorf("Host = %+v for a verdict that read nothing, want the zero value", p.Host)
			}
			if tt.want == 1 && p.Host.MemTotal != 16*gib {
				t.Errorf("Host = %+v, want the facts of the read", p.Host)
			}
		})
	}
}

// A nil reader is "do not read", not a panic: the callers that know no engine (the older tests) pass none.
func TestANilHostReaderReadsNothing(t *testing.T) {
	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", readyFake(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Host.CPUs != 0 || p.Host.MemTotal != 0 || p.Blocks() {
		t.Errorf("Host = %+v, Blocks() = %v, want unknown facts and no block", p.Host, p.Blocks())
	}
}

// What the engine could not say blocks nothing: not knowing is not knowing it is a no.
func TestAHostFactsFailureBlocksNothing(t *testing.T) {
	for name, readErr := range map[string]error{
		"an unreadable answer":   errors.New("unreadable capacity"),
		"an engine that said no": fmt.Errorf("docker info: %w", errors.New("exit status 1")),
		"a deadline":             fmt.Errorf("docker info: %w", context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			// Even facts returned beside the error are dropped: a half answer is no answer.
			read, calls := counting(cluster.HostFacts{CPUs: 4, MemTotal: 5 * gib}, readErr)
			f := readyFake()

			p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, read)

			if err != nil {
				t.Fatalf("err = %v, want none: an engine that did not answer is no failure of the detection", err)
			}
			if *calls != 1 {
				t.Errorf("the engine was read %d times, want 1", *calls)
			}
			if p.Host.CPUs != 0 || p.Host.MemTotal != 0 || p.Host.Engine != "" {
				t.Errorf("Host = %+v after a failed read, want the zero value", p.Host)
			}
			if p.Blocks() || p.Problem != cluster.ProblemNone {
				t.Errorf("Problem = %v, Blocks() = %v, want nothing in the way", p.Problem, p.Blocks())
			}
			if p.Tool.Version != "1.0.0" || p.ToolLine() == "" {
				t.Errorf("Tool = %+v: the tool Detect found was lost with the failed read", p.Tool)
			}
			if a := cluster.CreateAvailability(&p, ""); !a.Enabled() {
				t.Errorf("CreateAvailability = %+v, want N lit when the host facts are unknown", a)
			}
		})
	}
}

// A cancellation is the one error: the caller drops the answer, as it does for Detect.
func TestACancelledHostReadDropsTheAnswer(t *testing.T) {
	for name, readErr := range map[string]error{
		"a bare cancellation": context.Canceled,
		"a wrapped one":       fmt.Errorf("docker info: %w", context.Canceled),
	} {
		t.Run(name, func(t *testing.T) {
			read, _ := counting(cluster.HostFacts{}, readErr)

			p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", readyFake(), nil, read)

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			var classified *cluster.Error
			if errors.As(err, &classified) {
				t.Errorf("err = %v is a classified failure: a cancellation is no failure", err)
			}
			if p.Tool != (cluster.Tool{}) || p.Host.MemTotal != 0 {
				t.Errorf("Prerequisites = %+v, want the zero value with the error", p)
			}
		})
	}
}

// The read is bounded by the deadline of the detection: it gets the context CheckPrerequisites was given.
func TestTheHostReadGetsTheContextOfTheDetection(t *testing.T) {
	type key struct{}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), key{}, "the detection"), time.Hour)
	defer cancel()
	var got context.Context
	read := func(c context.Context) (cluster.HostFacts, error) { got = c; return bigHost, nil }

	if _, err := cluster.CheckPrerequisites(ctx, cluster.PlatformLinux, "", readyFake(), nil, read); err != nil {
		t.Fatal(err)
	}

	if got == nil || got.Value(key{}) != "the detection" {
		t.Fatalf("readHost got %v, want the context of the detection", got)
	}
	if _, ok := got.Deadline(); !ok {
		t.Error("readHost got a context with no deadline: the 10 s bound of the detection does not reach it")
	}
}

// A context that is already over: the tool call answers the cancellation, so the engine is not read after it.
func TestACancelledDetectionReadsNoHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	read, calls := counting(bigHost, nil)

	_, err := cluster.CheckPrerequisites(ctx, cluster.PlatformLinux, "", readyFake(), nil, read)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if *calls != 0 {
		t.Errorf("the engine was read %d times after a cancellation", *calls)
	}
}

// Criterion 5: reading the host changes nothing, as Detect changes nothing.
func TestReadingTheHostChangesNothing(t *testing.T) {
	f := readyFake()
	read, _ := counting(bigHost, nil)
	if _, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, read); err != nil {
		t.Fatal(err)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("the journal of the backend holds %v, want nothing", calls)
	}
}
