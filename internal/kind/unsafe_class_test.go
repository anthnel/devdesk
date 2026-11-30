//go:build unix

package kind

// msgKubeconfigUnsafe is the sentence of cluster.ClassKubeconfigUnsafe for cluster name (plan D28,
// Q4), written out so that a change of its wording is a visible change of the tests.
func msgKubeconfigUnsafe(name string) string {
	return "The kubeconfig file of cluster '" + name + "' is not a private file of yours — DevDesk left it untouched"
}
