package app

import (
	"log"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// clusterNodes builds the recognizer the Containers view reads to tell the nodes of a local cluster
// (OC-86). It runs in Update and does no I/O: cluster.NodeRecognizerFor only opens the backend of
// kubernetes.backend for the engine in use, so it neither starts the tool nor waits for the lazy
// detection of the prerequisites (OC-61a). A backend that cannot be opened (unknown value, not linked
// into this build) gives the zero recognizer: the view then asks the engine for nothing more and
// recognizes nothing. The key goes into a `ps` template, so one the engine rule refuses does the same
// and is logged in one line each time the view is built; the log never holds the key. At startup the
// start view is built before the engine is resolved (New), so engine.Current() may still be the
// previous one: harmless while the key does not depend on the engine.
func (a *App) clusterNodes() cluster.NodeRecognizer {
	r, err := cluster.NodeRecognizerFor(a.config.Kubernetes.Backend, engine.Current().Name)
	if err != nil {
		return cluster.NodeRecognizer{}
	}
	if key := r.Key(); key != "" && !engine.ValidLabelKey(key) {
		log.Printf("ERROR [app] cluster nodes: the node label key of the backend is refused by the engine rule, no node is recognized")
		return cluster.NodeRecognizer{}
	}
	return r
}
