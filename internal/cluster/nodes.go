package cluster

// NodeRecognizer tells which containers are nodes of a local cluster, from the value of the one
// label the backend names first in NodeLabelKeys (OC-86). The Containers view never sees a backend:
// it asks the engine for that label's value and gives it back to ClusterOf. The zero value
// recognizes nothing.
type NodeRecognizer struct {
	key  string
	owns func(labels map[string]string) (string, bool)
}

// RecognizerOf builds the recognizer of b. It is the zero value for a nil backend and for one that
// names no usable key; the key is copied, so a backend that changes its keys later does not move it.
func RecognizerOf(b Backend) NodeRecognizer {
	if b == nil {
		return NodeRecognizer{}
	}
	keys := b.NodeLabelKeys()
	if len(keys) == 0 || keys[0] == "" {
		return NodeRecognizer{}
	}
	return NodeRecognizer{key: keys[0], owns: b.OwnsContainer}
}

// Key is the label key to ask the engine for, "" when the recognizer recognizes nothing.
func (r NodeRecognizer) Key() string { return r.key }

// ClusterOf returns the cluster a label value names: the backend decides, with exactly the one label
// {Key(): value}. An empty value is no node whatever the backend answers.
func (r NodeRecognizer) ClusterOf(value string) (string, bool) {
	if r.key == "" || r.owns == nil || value == "" {
		return "", false
	}
	return r.owns(map[string]string{r.key: value})
}

// NodeRecognizerFor opens the backend of kubernetes.backend for the engine in use and builds its
// recognizer. Configured is left empty: what a label means does not depend on how the engine is
// configured. It does no I/O (Open starts no tool), so a router may call it in Update. Its errors are
// Open's, with the zero recognizer. The engine is the one the caller names when it builds the
// recognizer: a caller that builds it before the engine is resolved gets the key of that earlier
// engine, which is the same for every backend whose label keys do not depend on the engine.
func NodeRecognizerFor(backendValue, engineName string) (NodeRecognizer, error) {
	b, err := Open(backendValue, Env{Engine: engineName, Configured: ""})
	if err != nil {
		return NodeRecognizer{}, err
	}
	return RecognizerOf(b), nil
}
