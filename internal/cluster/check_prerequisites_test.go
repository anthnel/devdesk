package cluster_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-61a (DEVDESK-877), step 61a.3: CheckPrerequisites judges the platform and the backend, then runs
// Detect only when nothing blocks before it. It adds nothing but that one call to Assess.

// readyFake is a backend that is fine on Linux and WSL2 and finds a tool of a tested version.
func readyFake() *clustertest.Fake {
	f := clustertest.New()
	f.ToolResult = cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"}
	f.Caps.TestedVersions = []string{"1.0.0"}
	return f
}

func TestCheckPrerequisitesDetectsOnlyWhenNothingBlocksBefore(t *testing.T) {
	tests := []struct {
		name      string
		platform  cluster.Platform
		openErr   error
		calls     int
		wantProb  cluster.Problem
		wantTool  cluster.Tool
		wantBlock bool
	}{
		{"linux", cluster.PlatformLinux, nil, 1, cluster.ProblemNone, cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"}, false},
		{"wsl2", cluster.PlatformWSL2, nil, 1, cluster.ProblemNone, cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"}, false},
		{"darwin", cluster.PlatformDarwin, nil, 0, cluster.ProblemPlatform, cluster.Tool{}, true},
		{"native windows", cluster.PlatformWindows, nil, 0, cluster.ProblemPlatform, cluster.Tool{}, true},
		{"wsl1", cluster.PlatformWSL1, nil, 0, cluster.ProblemPlatform, cluster.Tool{}, true},
		{"another platform", cluster.PlatformOther, nil, 0, cluster.ProblemPlatform, cluster.Tool{}, true},
		// A backend that did not open is judged first, whatever the platform; Detect is never reached.
		{"a backend that did not open", cluster.PlatformLinux, &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}}, 0, cluster.ProblemBackend, cluster.Tool{}, true},
		{"a backend that is not linked", cluster.PlatformLinux, cluster.ErrBackendNotLinked, 0, cluster.ProblemNotLinked, cluster.Tool{}, true},
		{"an engine refused at the opening", cluster.PlatformLinux, cluster.ErrInvalidEngine, 0, cluster.ProblemEngineNotSupported, cluster.Tool{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFake()
			var b cluster.Backend = f
			if tt.openErr != nil {
				b = nil // Open returned no backend
			}
			p, err := cluster.CheckPrerequisites(context.Background(), tt.platform, "", b, tt.openErr, nil)
			if err != nil {
				t.Fatalf("CheckPrerequisites: %v", err)
			}
			if p.Problem != tt.wantProb || p.Blocks() != tt.wantBlock {
				t.Errorf("Problem = %v, Blocks() = %v, want %v and %v", p.Problem, p.Blocks(), tt.wantProb, tt.wantBlock)
			}
			if p.Tool != tt.wantTool {
				t.Errorf("Tool = %+v, want %+v", p.Tool, tt.wantTool)
			}
			if p.Platform != tt.platform {
				t.Errorf("Platform = %q, want %q", p.Platform, tt.platform)
			}
			if got := f.DetectCalls(); got != tt.calls {
				t.Errorf("Detect was called %d times, want %d", got, tt.calls)
			}
		})
	}
}

// With an error from Open the backend is not asked anything, even when one is handed over.
func TestCheckPrerequisitesDoesNotAskABackendThatFailedToOpen(t *testing.T) {
	f := readyFake()
	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, cluster.ErrBackendNotLinked, nil)
	if err != nil || p.Problem != cluster.ProblemNotLinked {
		t.Fatalf("CheckPrerequisites = (%v, %v), want ProblemNotLinked", p.Problem, err)
	}
	if f.DetectCalls() != 0 {
		t.Errorf("Detect was called %d times on a backend whose opening failed", f.DetectCalls())
	}
}

func TestCheckPrerequisitesReadsTheCapabilitiesOfTheBackend(t *testing.T) {
	f := readyFake()
	f.Caps.Platforms = []cluster.Platform{cluster.PlatformLinux} // WSL2 is no longer one of them
	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformWSL2, "", f, nil, nil)
	if err != nil || p.Problem != cluster.ProblemPlatform {
		t.Fatalf("CheckPrerequisites = (%v, %v), want ProblemPlatform: the platform is judged on what the backend declares", p.Problem, err)
	}
	if f.DetectCalls() != 0 {
		t.Errorf("Detect was called %d times on a platform the backend does not run on", f.DetectCalls())
	}
	if !p.Caps.RunsOn(cluster.PlatformLinux) || p.Caps.RunsOn(cluster.PlatformWSL2) {
		t.Errorf("Caps = %+v, want the capabilities of the backend", p.Caps)
	}
}

// What Detect says is classified like Assess classifies it.
func TestCheckPrerequisitesClassifiesWhatDetectSays(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want cluster.Problem
	}{
		{"no tool", detectFailure(cluster.ClassToolNotFound, ""), cluster.ProblemToolNotFound},
		{"an engine the tool cannot use", detectFailure(cluster.ClassEngineNotSupported, ""), cluster.ProblemEngineNotSupported},
		{"an unknown failure", detectFailure(cluster.ClassUnknown, "boom"), cluster.ProblemToolUnanswered},
		{"a deadline of the tool", detectFailure(cluster.ClassTimeout, ""), cluster.ProblemToolUnanswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFake()
			f.DetectErr = tt.err
			p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, nil)
			if err != nil {
				t.Fatalf("CheckPrerequisites: %v (a failure of Detect is a verdict, not an error)", err)
			}
			if p.Problem != tt.want {
				t.Errorf("Problem = %v, want %v", p.Problem, tt.want)
			}
			if f.DetectCalls() != 1 {
				t.Errorf("Detect was called %d times, want 1", f.DetectCalls())
			}
		})
	}
}

// A context that ended before the call is a cancellation: the caller drops the answer. The error is
// the bare context.Canceled, never a classified failure.
func TestCheckPrerequisitesCancelled(t *testing.T) {
	f := readyFake()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := cluster.CheckPrerequisites(ctx, cluster.PlatformLinux, "", f, nil, nil)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	var classified *cluster.Error
	if errors.As(err, &classified) {
		t.Errorf("err = %v is a classified failure: a cancellation is no failure", err)
	}
}

// A deadline is a ClassTimeout of Detect: the tool did not answer in time, and that is a verdict.
func TestCheckPrerequisitesDeadline(t *testing.T) {
	f := readyFake()
	f.DetectErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDetect, cluster.Name{}, "", context.DeadlineExceeded)

	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, nil)

	if err != nil {
		t.Fatalf("err = %v, want none: a deadline is ProblemToolUnanswered", err)
	}
	if p.Problem != cluster.ProblemToolUnanswered || p.Blocks() {
		t.Errorf("Problem = %v, Blocks() = %v, want ProblemToolUnanswered that does not block", p.Problem, p.Blocks())
	}
	if got, want := p.Notice(), (cluster.Notice{Text: sentenceUnanswered, Level: cluster.NoticeError}); got != want {
		t.Errorf("Notice() = %+v, want %+v", got, want)
	}
}

// The same with a context whose own deadline passed: the fake answers as a backend must.
func TestCheckPrerequisitesWithAContextWhoseDeadlinePassed(t *testing.T) {
	f := readyFake()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	p, err := cluster.CheckPrerequisites(ctx, cluster.PlatformLinux, "", f, nil, nil)

	if err != nil {
		t.Fatalf("err = %v, want none", err)
	}
	if p.Problem != cluster.ProblemToolUnanswered {
		t.Errorf("Problem = %v, want ProblemToolUnanswered", p.Problem)
	}
}

// Criterion 5: the controls change nothing — no cluster is created, none is deleted, nothing is listed.
func TestCheckPrerequisitesChangesNothing(t *testing.T) {
	f := readyFake()
	listed := cluster.Cluster{Name: "dev", Nodes: []cluster.Node{{Name: "dev-control-plane", Running: true}}}
	f.SetClusters(listed)

	for _, platform := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformDarwin} {
		if _, err := cluster.CheckPrerequisites(context.Background(), platform, "", f, nil, nil); err != nil {
			t.Fatal(err)
		}
	}

	if calls := f.Calls(); len(calls) != 0 {
		t.Errorf("the journal holds %v, want no creation and no deletion", calls)
	}
	got, err := f.List(context.Background())
	if err != nil || len(got) != 1 || got[0].Name != "dev" {
		t.Errorf("the clusters after the controls = (%v, %v), want the one that was there", got, err)
	}
}

// The verdict is the one Assess gives for the same facts.
func TestCheckPrerequisitesIsAssessOfWhatItFound(t *testing.T) {
	f := readyFake()
	f.ToolResult = cluster.Tool{Path: "/x", Version: "0.31.0"} // not tested
	got, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: f.Capabilities(), Detected: true, Tool: f.ToolResult,
	})
	if got.Problem != want.Problem || got.Notice() != want.Notice() || got.ToolLine() != want.ToolLine() || got.Tool != want.Tool {
		t.Errorf("CheckPrerequisites = %+v, Assess of the same facts = %+v", got, want)
	}
	if got.Notice().Level != cluster.NoticeInfo {
		t.Errorf("Notice() = %+v, want the Info of an untested version", got.Notice())
	}
}
