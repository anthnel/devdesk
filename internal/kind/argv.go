package kind

import "github.com/anthnel/devdesk/internal/cluster"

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
