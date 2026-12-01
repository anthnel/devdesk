package cluster_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-65a (DEVDESK-883), step A1: DeleteAvailability is the part of `D` that does not depend on the row, with
// the order and the contract of CreateAvailability (Rule 130: one computation, read by the header and by
// the handler). Order: what blocks, the engine, then a backend that does not declare deletion.
//
// Needs, in internal/cluster/prerequisites.go: DeleteAvailability(p *Prerequisites, engineDown string)
// Availability, and ReasonDeleteNotOffered.

const sentenceDelete = "Deleting a cluster is not available yet"

func TestDeleteAvailability(t *testing.T) {
	ok := cluster.Assess(facts(nil))
	untested := cluster.Assess(facts(func(f *cluster.Facts) { f.Tool.Version = "0.31.0" }))
	mute := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassUnknown, "boom")
	}))
	darwin := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Platform = cluster.PlatformDarwin
		f.Detected = false
		f.Tool = cluster.Tool{}
	}))
	absent := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
	}))
	badBackend := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}}})
	noDelete := func(f *cluster.Facts) { f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpCreate) }
	okNoDelete := cluster.Assess(facts(noDelete))
	darwinNoDelete := cluster.Assess(facts(func(f *cluster.Facts) {
		noDelete(f)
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
		// The backend does not declare delete: in last place.
		{"delete not declared", &okNoDelete, "", sentenceDelete},
		{"delete not declared and engine down", &okNoDelete, sentenceEngineDown, sentenceEngineDown},
		{"delete not declared and platform refused", &darwinNoDelete, "", sentencePlatform},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cluster.DeleteAvailability(tt.p, tt.engineDown)
			if got.Reason != tt.want {
				t.Errorf("Reason = %q, want %q", got.Reason, tt.want)
			}
			if got.Enabled() != (tt.want == "") {
				t.Errorf("Enabled() = %v for the reason %q, want %v", got.Enabled(), got.Reason, tt.want == "")
			}
		})
	}
}

// Creating and deleting are two questions: a backend that declares one and not the other answers each its own way.
func TestDeleteAvailabilityIsNotCreateAvailability(t *testing.T) {
	onlyCreate := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpCreate)
	}))
	onlyDelete := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpDelete)
	}))
	if got := cluster.DeleteAvailability(&onlyCreate, "").Reason; got != cluster.ReasonDeleteNotOffered {
		t.Errorf("a backend that only creates: D says %q, want %q", got, cluster.ReasonDeleteNotOffered)
	}
	if got := cluster.CreateAvailability(&onlyCreate, "").Reason; got != "" {
		t.Errorf("a backend that only creates: N says %q, want available", got)
	}
	if got := cluster.DeleteAvailability(&onlyDelete, "").Reason; got != "" {
		t.Errorf("a backend that only deletes: D says %q, want available", got)
	}
	if got := cluster.CreateAvailability(&onlyDelete, "").Reason; got != cluster.ReasonCreateNotOffered {
		t.Errorf("a backend that only deletes: N says %q, want %q", got, cluster.ReasonCreateNotOffered)
	}
}
