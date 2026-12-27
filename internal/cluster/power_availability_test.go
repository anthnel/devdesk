package cluster_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-70 (DEVDESK-888): PowerAvailability is the part of `K` for a stop or a start that does not depend on the
// row, with the order and the contract of DeleteAvailability (Rule 130: one computation, read by the header
// and by the handler). Order: what blocks, the engine, then a backend that does not declare OpStop and OpStart.
//
// Needs, in internal/cluster/prerequisites.go: PowerAvailability(p *Prerequisites, engineDown string)
// Availability and ReasonStopNotOffered; in capabilities.go: (Capabilities).CanStopStart(s PowerShape) bool.

const sentenceStop = "Stopping a cluster is not available yet"

func TestPowerAvailabilityFollowsTheOrderOfDeleteAvailability(t *testing.T) {
	ok := cluster.Assess(facts(withPower))
	untested := cluster.Assess(facts(func(f *cluster.Facts) { withPower(f); f.Tool.Version = "0.31.0" }))
	mute := cluster.Assess(facts(func(f *cluster.Facts) {
		withPower(f)
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassUnknown, "boom")
	}))
	darwin := cluster.Assess(facts(func(f *cluster.Facts) {
		withPower(f)
		f.Platform = cluster.PlatformDarwin
		f.Detected = false
		f.Tool = cluster.Tool{}
	}))
	absent := cluster.Assess(facts(func(f *cluster.Facts) {
		withPower(f)
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
	}))
	badBackend := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}}})
	noPower := cluster.Assess(facts(nil)) // detects, lists, creates, deletes: no stop, no start
	onlyStop := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop)
	}))
	onlyStart := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStart)
	}))
	darwinNoPower := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Platform = cluster.PlatformDarwin
		f.Detected = false
		f.Tool = cluster.Tool{}
	}))

	tests := []struct {
		name       string
		p          *cluster.Prerequisites
		engineDown string
		want       string // the Reason; "" is available
	}{
		// Not knowing is not knowing it is a no.
		{"not known yet", nil, "", ""},
		{"not known yet, engine down", nil, sentenceEngineDown, sentenceEngineDown},
		{"everything is fine", &ok, "", ""},
		{"engine down on a machine that is fine", &ok, sentenceEngineDown, sentenceEngineDown},
		// What blocks comes before the engine.
		{"platform refused and engine down", &darwin, sentenceEngineDown, sentencePlatform},
		{"platform refused", &darwin, "", sentencePlatform},
		{"tool absent", &absent, "", sentenceToolAbsent},
		{"tool absent and engine down", &absent, sentenceEngineDown, sentenceToolAbsent},
		{"invalid backend", &badBackend, "", badBackend.Reason()},
		{"invalid backend and engine down", &badBackend, sentenceEngineDown, badBackend.Reason()},
		// D14: an untested version greys nothing; a tool that did not answer stays offered.
		{"untested version", &untested, "", ""},
		{"untested version and engine down", &untested, sentenceEngineDown, sentenceEngineDown},
		{"tool that did not answer", &mute, "", ""},
		{"tool that did not answer and engine down", &mute, sentenceEngineDown, sentenceEngineDown},
		// The backend does not declare the pair: in last place, and both halves are needed.
		{"no stop, no start", &noPower, "", sentenceStop},
		{"no stop, no start, engine down", &noPower, sentenceEngineDown, sentenceEngineDown},
		{"only stop is declared", &onlyStop, "", sentenceStop},
		{"only start is declared", &onlyStart, "", sentenceStop},
		{"not declared and platform refused", &darwinNoPower, "", sentencePlatform},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cluster.PowerAvailability(tt.p, tt.engineDown)
			if got.Reason != tt.want {
				t.Errorf("Reason = %q, want %q", got.Reason, tt.want)
			}
			if got.Enabled() != (tt.want == "") {
				t.Errorf("Enabled() = %v for the reason %q, want %v", got.Enabled(), got.Reason, tt.want == "")
			}
		})
	}
}

func TestTheStopSentenceIsTheDocumentedOne(t *testing.T) {
	if cluster.ReasonStopNotOffered != sentenceStop {
		t.Errorf("ReasonStopNotOffered = %q, want %q", cluster.ReasonStopNotOffered, sentenceStop)
	}
}

// Stopping, creating and deleting are three questions: a backend that declares one answers each its own way.
func TestPowerAvailabilityIsNeitherCreateNorDeleteAvailability(t *testing.T) {
	onlyPower := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpStop, cluster.OpStart)
	}))
	withoutPower := cluster.Assess(facts(nil))
	if got := cluster.PowerAvailability(&onlyPower, "").Reason; got != "" {
		t.Errorf("a backend that only stops and starts: K says %q, want available", got)
	}
	if got := cluster.CreateAvailability(&onlyPower, "").Reason; got != cluster.ReasonCreateNotOffered {
		t.Errorf("a backend that only stops and starts: N says %q, want %q", got, cluster.ReasonCreateNotOffered)
	}
	if got := cluster.DeleteAvailability(&onlyPower, "").Reason; got != cluster.ReasonDeleteNotOffered {
		t.Errorf("a backend that only stops and starts: D says %q, want %q", got, cluster.ReasonDeleteNotOffered)
	}
	if got := cluster.DeleteAvailability(&withoutPower, "").Reason; got != "" {
		t.Errorf("a backend that deletes but does not stop: D says %q, want available", got)
	}
	if got := cluster.PowerAvailability(&withoutPower, "").Reason; got != cluster.ReasonStopNotOffered {
		t.Errorf("a backend that deletes but does not stop: K says %q, want %q", got, cluster.ReasonStopNotOffered)
	}
}

// The node limit of a backend: a cluster of more nodes than PowerMaxNodes is not stopped or started, and the
// view that reads CanStopStart says so before it calls the backend (the backend refuses too, with
// ClassUnsupportedCluster).
func TestCanStopStartReadsThePowerNodeLimit(t *testing.T) {
	both := []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpStop, cluster.OpStart}
	tests := []struct {
		name  string
		ops   []cluster.Operation
		limit int
		nodes int
		want  bool
	}{
		{"one node, limit one", both, 1, 1, true},
		{"two nodes, limit one", both, 1, 2, false},
		{"three nodes, limit one", both, 1, 3, false},
		{"no limit declared, many nodes", both, 0, 7, true},
		{"limit three, three nodes", both, 3, 3, true},
		{"limit three, four nodes", both, 3, 4, false},
		{"no node", both, 0, 0, false},
		{"no node, limit one", both, 1, 0, false},
		{"no stop declared", []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpStart}, 1, 1, false},
		{"no start declared", []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpStop}, 1, 1, false},
		{"neither declared", []cluster.Operation{cluster.OpDetect, cluster.OpList}, 0, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caps := testedCaps(tt.ops...)
			caps.PowerMaxNodes = tt.limit
			if got := caps.CanStopStart(shapeOfSize(tt.nodes)); got != tt.want {
				t.Errorf("CanStopStart(%d) with limit %d = %v, want %v", tt.nodes, tt.limit, got, tt.want)
			}
		})
	}
}

// shapeOfSize is a cluster of one control plane and nodes-1 workers, or of no node.
func shapeOfSize(nodes int) cluster.PowerShape {
	if nodes == 0 {
		return cluster.PowerShape{}
	}
	return cluster.PowerShape{ControlPlanes: 1, Workers: nodes - 1}
}

func withPower(f *cluster.Facts) {
	f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart)
}
