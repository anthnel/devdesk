package docker

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The recorded answers of `info --format {{.OSType}}` (scenario system/info-os-type, OC-87h, DEVDESK-987):
// every recorded Docker fixture replays through ReadEngineOS as Linux, the one mode the lab VMs run.
//
// The fixtures come from the lab (`DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract:record -- docker n` and
// `... docker n1`) and are never written by hand; the count the test holds is the two Docker configurations
// (N and N-1), so a missing file fails it.
const osTypeScenarioName = "info-os-type"

func TestTheRecordedOSTypeReadsAsLinux(t *testing.T) {
	all, err := enginefixture.Load("system")
	if err != nil {
		t.Fatalf("loading the recorded fixtures: %v", err)
	}
	var recorded []enginefixture.Fixture
	for _, f := range all {
		if f.Scenario == osTypeScenarioName && f.Meta.Tool == enginefixture.Docker {
			recorded = append(recorded, f)
		}
	}
	if len(recorded) != 2 {
		t.Fatalf("%d recorded info-os-type fixtures, want 2 (docker N and N-1)", len(recorded))
	}
	for _, f := range recorded {
		t.Run(f.Name, func(t *testing.T) {
			useFixtures(t, f)
			useEngine(t, engine.Docker)

			got, err := ReadEngineOS(context.Background())

			if err != nil || got != EngineOSLinux {
				t.Errorf("ReadEngineOS = (%v, %v) from %s, want (Linux, nil)", got, err, f.Name)
			}
		})
	}
}
