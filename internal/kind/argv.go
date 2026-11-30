package kind

import (
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The argv of every invocation of the tool is built here, one []string literal per
// function, every word spelled: a reader (and guard G4) sees the whole command line in one
// place.

// versionArgv is `version`.
func versionArgv() []string { return []string{"version"} }

// getClustersArgv is `get clusters`: the names of the clusters, one per line.
func getClustersArgv() []string { return []string{"get", "clusters"} }

// deleteArgv is `delete cluster --name <n> --kubeconfig <path>`: the one function that spells the
// destructive verb of the tool (guards G3 and G4). The name and the dedicated kubeconfig are
// both given and each is one word, so the tool never acts on the cluster it names by default nor
// on the file of the user.
func deleteArgv(n cluster.Name, kubeconfig string) []string {
	return []string{"delete", "cluster", "--name", n.String(), "--kubeconfig", kubeconfig}
}

// createArgv is `create cluster --name <n> --kubeconfig <path> --config - --wait <d>`: the one
// function that spells the creation (guard G4). The name and the dedicated kubeconfig are both
// given, each one word; the configuration comes on standard input (`--config -`, probe of OC-58
// section 7), so no file holds it and no word of the user's profile is in the argv. Never
// `--image` (one image for every node would contradict the profile; the image is in the
// configuration) and never `--retain` (a failed creation must leave no node).
func createArgv(n cluster.Name, kubeconfig, wait string) []string {
	return []string{"create", "cluster", "--name", n.String(), "--kubeconfig", kubeconfig, "--config", "-", "--wait", wait}
}

// waitArg is the value of `--wait`: a Go duration, which the tool parses as such (probe section
// 5), so d.String() and ParseDuration are each other's inverse. Zero or less is the default wait:
// a Request that leaves it unset means "the default".
func waitArg(d time.Duration) string {
	if d <= 0 {
		d = cluster.DefaultWait
	}
	return d.String()
}
