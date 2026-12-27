package kind

import (
	"os"
	"strconv"
	"testing"
)

// Every Kubernetes version offered for the tool under test makes a cluster whose API server says that
// version. Nothing is recorded: the argv is that of create-one-node and the configuration is covered
// offline. One real cluster at a time.
func TestContractClusterVersions(t *testing.T) {
	c := requireEngine(t)
	if reason := everyNodeImageSkip(os.Getenv); reason != "" {
		t.Skip(reason)
	}
	entries := c.b.Capabilities().KubernetesImagesFor(c.tool)
	if len(entries) == 0 {
		t.Fatalf("no Kubernetes version for the tool %s: nothing would be checked", c.toolVersion)
	}
	for i, entry := range entries {
		deleted := false
		t.Run("kubernetes-"+entry.Version, func(t *testing.T) { deleted = c.in(t).checkKubernetesImage("k"+strconv.Itoa(i), entry) })
		if !deleted {
			return // the cluster of the failed version is left to the cleanup, not piled upon
		}
	}
}
