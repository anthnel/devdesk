package kind

import "github.com/anthnel/devdesk/internal/cluster"

// classKubeconfigUnsafe is cluster.ClassKubeconfigUnsafe named by its value (the class after
// ClassEngineNotSupported, plan 4.1), so the tests of this package compile before the class
// exists in internal/cluster and fail by assertion. The coder may replace it by the symbol.
const classKubeconfigUnsafe = cluster.ClassEngineNotSupported + 1

// msgKubeconfigUnsafe is the sentence of the class for cluster name (plan D28, Q4), written out
// so that a change of its wording is a visible change of the tests.
func msgKubeconfigUnsafe(name string) string {
	return "The kubeconfig file of cluster '" + name + "' is not a private file of yours — DevDesk left it untouched"
}
