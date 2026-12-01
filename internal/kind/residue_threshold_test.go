package kind

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a2 (DEVDESK-880), X2: the creation form refuses a name by the same threshold Create does, so the
// constant of the backend is the one of the cluster package (kubeconfig.go: const residueMaxBytes =
// cluster.ResidueMaxBytes).
func TestTheFormAndTheBackendJudgeAResidueWithOneThreshold(t *testing.T) {
	if residueMaxBytes != cluster.ResidueMaxBytes {
		t.Errorf("residueMaxBytes = %d, cluster.ResidueMaxBytes = %d: the creation form refuses a name by the same rule Create does", residueMaxBytes, cluster.ResidueMaxBytes)
	}
}
