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
// The scenario is NOT recorded yet: its fixtures come from the lab (`DEVDESK_ENGINE_CONTRACT=1 mise run
// engine-contract:record -- docker n` and `... docker n1`) and are never written by hand. Until they are
// versioned the test says so and skips, and it starts asserting the day the files exist; the count it holds
// is then the two Docker configurations (N and N-1).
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
	if len(recorded) == 0 {
		t.Skip("system/info-os-type is not recorded yet: run engine-contract:record for docker n and n1 on the lab (DEVDESK-987)")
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
