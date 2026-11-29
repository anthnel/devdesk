package cluster_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// The conformance suite every backend runs, on the fake (criterion 6: views and orchestration
// test against it and never import a backend). OC-59b runs it on its own backend, on fixtures.
func TestTheFakeBackendConforms(t *testing.T) {
	clustertest.CheckBackend(t, func(testing.TB) cluster.Backend { return clustertest.New() })
}
