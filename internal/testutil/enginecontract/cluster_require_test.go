package enginecontract_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
)

// ClusterRequireFixtures is the counterpart of RequireFixtures for the cluster tool: it is false while no fixture
// of the tool is versioned, true as soon as one is, so that "no fixture" stops being a log line in the same
// change that versions the first one.
func TestClusterRequireFixturesFollowsTheVersionedFixtures(t *testing.T) {
	fixtures, err := enginefixture.Load("cluster-tool")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load(cluster-tool) = %v", err)
	}
	versioned := 0
	for _, f := range fixtures {
		if f.Meta.Tool == enginefixture.Kind && f.Meta.RecordedBy == enginefixture.RecordedByClusterContract {
			versioned++
		}
	}
	if versioned > 0 && !enginecontract.ClusterRequireFixtures {
		t.Errorf("%d fixtures of the cluster tool are versioned: ClusterRequireFixtures must be true (a Verify with none is then a failure)", versioned)
	}
	if versioned == 0 && enginecontract.ClusterRequireFixtures {
		t.Error("ClusterRequireFixtures is true while no fixture of the cluster tool is versioned: nothing can satisfy it")
	}
}

// With the requirement off, a configuration the campaign holds nothing for is logged, and the log names the task
// of the cluster suite; the same call on a configuration that has fixtures but not this scenario still fails
// (TestVerifyClusterFailsOnAScenarioNobodyRecordedWhenTheConfigurationHasFixtures).
func TestVerifyClusterLogsWhenNothingIsRecordedAndNothingIsRequired(t *testing.T) {
	if enginecontract.ClusterRequireFixtures {
		t.Skip("fixtures are required: the failure is covered by TestVerifyClusterNamesTheClusterRecorderWhenNothingIsRecorded")
	}
	ex, red := rawCreate()

	rt := verifyCluster(t, nil, clusterScenario, ex, red, nil)

	if len(rt.fatals) != 0 || len(rt.errs) != 0 || len(rt.logs) == 0 {
		t.Errorf("fatals = %q, errs = %q, logs = %q, want only a log line", rt.fatals, rt.errs, rt.logs)
	}
}
