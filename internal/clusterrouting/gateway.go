package clusterrouting

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// What the install brings. A bump changes these, the manifests and their pins together
// (manifests/README.md).
const (
	GatewayAPIVersion = "v1.7.1"
	GatewayAPIChannel = "Standard"
	ControllerName    = "Traefik"
	ControllerVersion = "v3.8.3"
	ControllerImage   = "docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09"
	Namespace         = "devdesk-traefik"
	Deployment        = "traefik"
	GatewayClassName  = "traefik"
	GatewayNamespace  = "default"
	GatewayName       = "traefik"
)

// The bounds of the waits.
const (
	establishedTimeout = 60 * time.Second
	rolloutTimeout     = 300 * time.Second // the image is pulled during this one
	gatewayTimeout     = 60 * time.Second
)

// The manifests are strings, so that every plan gets its own bytes.
var (
	//go:embed manifests/gateway-api-v1.7.1-standard-install.yaml
	crdManifest string
	//go:embed manifests/traefik-v3.8.3-gateway.yaml
	controllerManifest string
	//go:embed manifests/gateway.yaml
	gatewayManifest string
)

// The definitions are large: they are parsed on first use, not at start-up.
var crdNames = sync.OnceValue(func() []string { return readCRDNames(crdManifest) })

// readCRDNames reads the names of the definitions of manifest, sorted. It panics on a manifest
// that does not parse: the file is embedded, so only a broken build can hold one.
func readCRDNames(manifest string) []string {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(manifest)))
	var names []string
	for {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
		}
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			slices.Sort(names)
			return names
		}
		if err != nil {
			panic(fmt.Sprintf("clusterrouting: embedded definitions: %v", err))
		}
		if doc.Kind == "CustomResourceDefinition" {
			names = append(names, doc.Metadata.Name)
		}
	}
}

// WaitKind is what a Wait waits for.
type WaitKind int

// The kinds of wait.
const (
	Established WaitKind = iota + 1
	Rollout
	Accepted
	Programmed
)

// Wait is one bounded wait after a manifest was applied. Objects are "kind/name"; Namespace is
// empty for objects of the whole cluster.
type Wait struct {
	Kind      WaitKind
	Namespace string
	Objects   []string
	Timeout   time.Duration
}

// Step is one manifest and what to wait for.
type Step struct {
	Name     string
	Manifest []byte
	Waits    []Wait
}

// GatewayAPIPlan is the install, in order. Each call returns its own memory.
func GatewayAPIPlan() []Step {
	names := crdNames()
	crds := make([]string, len(names))
	for i, n := range names {
		crds[i] = "crd/" + n
	}
	return []Step{
		{
			Name: "definitions", Manifest: []byte(crdManifest),
			Waits: []Wait{{Kind: Established, Objects: crds, Timeout: establishedTimeout}},
		},
		{
			Name: "controller", Manifest: []byte(controllerManifest),
			Waits: []Wait{{Kind: Rollout, Namespace: Namespace, Objects: []string{"deployment/" + Deployment}, Timeout: rolloutTimeout}},
		},
		{
			Name: "gateway", Manifest: []byte(gatewayManifest),
			Waits: []Wait{
				{Kind: Accepted, Objects: []string{"gatewayclass/" + GatewayClassName}, Timeout: gatewayTimeout},
				{Kind: Programmed, Namespace: GatewayNamespace, Objects: []string{"gateway/" + GatewayName}, Timeout: gatewayTimeout},
			},
		},
	}
}

// CRDNames are the names of the embedded definitions, sorted.
func CRDNames() []string { return slices.Clone(crdNames()) }
