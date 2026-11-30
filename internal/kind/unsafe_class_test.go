//go:build unix

package kind

// msgKubeconfigUnsafe is the sentence of cluster.ClassKubeconfigUnsafe for cluster name (plan D28,
// Q4), written out so that a change of its wording is a visible change of the tests.
func msgKubeconfigUnsafe(name string) string {
	return "The kubeconfig of cluster '" + name + "' is not private to you — DevDesk left it as it was"
}
