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
	IngressClassName  = "traefik"
	IngressController = "traefik.io/ingress-controller"
)

// The bounds of the waits of the plans.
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
	//go:embed manifests/ingressclass.yaml
	ingressClassManifest string
	//go:embed manifests/traefik-v3.8.3-ingress.yaml
	ingressControllerManifest string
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

// CRDNames are the names of the embedded definitions, sorted.
func CRDNames() []string { return slices.Clone(crdNames()) }
