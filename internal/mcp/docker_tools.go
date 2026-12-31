package mcp

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"unicode"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/charmbracelet/x/ansi"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// What the daemon holds. These are the tools whose value is not the data — an
// agent can run `docker ps` itself — but the shape: parsed ports rather than the
// string docker printed, and, for an image, whether DevDesk has ever looked at
// it.
//
// The sockets open on the machine are ports_list, in ports_tools.go: they are not
// the daemon's, and since D55 they are not read through it either.

// ── containers_list ─────────────────────────────────────────────────────────

// portBinding is one publication, after the two rows docker prints for a
// dual-stack one have been merged back into the single publication they are.
//
// Scope is a word rather than the host address, for the reason the containers
// view gives: `0.0.0.0` and `127.0.0.1` are eleven and nine characters carrying
// one bit each — reachable from the network, or from this machine only — and
// that bit is the security-relevant one, drowned in the noise of spelling it
// out. The address is kept for the one scope where it is not a constant.
type portBinding struct {
	Scope         string `json:"scope" jsonschema:"all for every interface, loopback for this machine only, address for one named address, exposed for a port the image declares and nothing published"`
	HostAddress   string `json:"host_address,omitempty" jsonschema:"only when the scope is address; the other scopes are constants the word already names"`
	HostPort      string `json:"host_port,omitempty" jsonschema:"empty when nothing is published; may be a range exactly as the container engine printed it"`
	ContainerPort string `json:"container_port"`
	Protocol      string `json:"protocol"`
}

type containerOut struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Image   string        `json:"image"`
	State   string        `json:"state" jsonschema:"running, exited, paused, created, restarting or dead"`
	Status  string        `json:"status" jsonschema:"what the container engine prints, such as Up 2 hours or Exited (0) 5 minutes ago"`
	Created string        `json:"created"`
	Ports   []portBinding `json:"ports"`
	Project string        `json:"project,omitempty" jsonschema:"the Compose project, from a container label: untrusted text set by the image or whoever started it; absent outside one"`
	Health  string        `json:"health,omitempty" jsonschema:"healthy, starting or unhealthy; absent without a healthcheck or when the container is not up"`
	Cluster string        `json:"cluster,omitempty" jsonschema:"the local Kubernetes cluster a container label claims this container is a node of: untrusted, set by the image or whoever started it, and not proof of membership (check with clusters_list); absent without the label or when its value is not a cluster name"`
}

type containersListIn struct {
	All bool `json:"all,omitempty" jsonschema:"include stopped containers; false lists only what is running"`
}

type containersListOut struct {
	Containers []containerOut `json:"containers"`
	LabelsRead *bool          `json:"labels_read,omitempty" jsonschema:"false when the engine refused to print the container labels: the project and cluster of every container are then unknown, not absent; the key is absent when they were read"`
}

func registerContainersList(s *sdk.Server, env *Env) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "containers_list",
		Description: toolDescription("containers_list"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in containersListIn) (*sdk.CallToolResult, containersListOut, error) {
		out, err := listContainers(ctx, env, in.All)
		if err != nil {
			return nil, containersListOut{}, agentFacingError(err)
		}
		return nil, out, nil
	})
}

// agentFacingError is what an agent is told when a read of the engine fails. An
// engine that could not be asked is one fixed sentence (docker.UnavailableMessage):
// the text of the engine, its socket path and the URL it was reached by are not for
// a client of the MCP server (OC-24). Any other error keeps its own text, which
// carries no engine output since *UnavailableError and the reads' errors keep
// that for the log.
func agentFacingError(err error) error {
	if message, ok := docker.UnavailableMessage(err); ok {
		log.Printf("ERROR [mcp/docker] %s", docker.LogText(err))
		return errors.New(message)
	}
	return err
}

// listContainers reports what the daemon holds.
//
// It carries no live metrics. CPU and memory come from `docker stats`, a second
// call that blocks for a second or more, and an agent asking what is running does
// not need them — a tool that always paid for them would make the common question
// the slow one.
func listContainers(ctx context.Context, env *Env, all bool) (containersListOut, error) {
	nodes := containerNodes(env)
	list, err := listDockerContainers(ctx, docker.ListOptions{All: all, NodeLabel: nodes.Key()})
	if err != nil {
		// The daemon being down is the caller's answer, not an empty list: an
		// absence read as an emptiness is what §3.37 exists to avoid, and here
		// there is no cache to fall back on.
		return containersListOut{}, err
	}

	out := make([]containerOut, 0, len(list.Containers))
	for _, c := range list.Containers {
		entry := containerOut{
			ID: c.ID, Name: c.Name, Image: c.Image,
			State: c.State, Status: c.Status, Created: c.CreatedAt,
			Ports:   make([]portBinding, 0, len(c.Ports)),
			Project: labelText(c.Project),
			Health:  c.Facts.Health.String(),
		}
		// A label that is no cluster name is omitted, not cleaned into one.
		if _, err := cluster.ParseName(c.NodeLabel); err == nil {
			entry.Cluster, _ = nodes.ClusterOf(c.NodeLabel)
		}
		for _, p := range c.Ports {
			entry.Ports = append(entry.Ports, portBinding{
				Scope:         scopeName(p.Scope),
				HostAddress:   addressOf(p),
				HostPort:      p.HostPort,
				ContainerPort: p.ContainerPort,
				Protocol:      p.Protocol,
			})
		}
		out = append(out, entry)
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	answer := containersListOut{Containers: out}
	if !list.LabelsRead {
		answer.LabelsRead = &list.LabelsRead
	}
	return answer, nil
}

// labelText is a label value made safe to hand to an agent: a label is free text a
// third-party image can set, so terminal sequences and every character that does not print
// (controls, line breaks, bidirectional and other format marks) are removed.
func labelText(value string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, ansi.Strip(value))
}

// containerNodes is the recognizer of the cluster backend, the zero value when there is none:
// the list then answers without the cluster field. It opens the backend and lists no cluster.
func containerNodes(env *Env) cluster.NodeRecognizer {
	backend, err := openCluster(env.Config.Kubernetes.Backend, cluster.Env{Engine: engine.Current().Name})
	if err != nil {
		return cluster.NodeRecognizer{}
	}
	nodes := cluster.RecognizerOf(backend)
	// The key goes into a `ps` template, so one the engine rule refuses would fail the list.
	if key := nodes.Key(); key != "" && !engine.ValidLabelKey(key) {
		log.Printf("ERROR [mcp/docker] the node label key of the cluster backend is refused by the engine rule")
		return cluster.NodeRecognizer{}
	}
	return nodes
}

// scopeName is docker.PortScope as a word. The type is an int, so a conversion
// would yield a rune — the same trap scan.Category set — and the four values are
// a vocabulary an agent reads, which makes them part of the contract.
func scopeName(scope docker.PortScope) string {
	switch scope {
	case docker.ScopeAll:
		return "all"
	case docker.ScopeLoopback:
		return "loopback"
	case docker.ScopeAddress:
		return "address"
	default:
		return "exposed"
	}
}

// addressOf returns the host address only for the one scope whose address is
// not a constant. Repeating `0.0.0.0` beside the word "all" says it twice.
func addressOf(p docker.PortBinding) string {
	if p.Scope == docker.ScopeAddress {
		return p.HostIP
	}
	return ""
}

// ── images_list ─────────────────────────────────────────────────────────────

type imageOut struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Tag        string `json:"tag,omitempty"`
	Reference  string `json:"reference" jsonschema:"repository and tag joined; this is what scan_result takes as its target for an image"`
	SizeBytes  int64  `json:"size_bytes"`
	Containers int    `json:"containers" jsonschema:"how many containers use this image"`
	Created    string `json:"created"`

	// Scanned says whether this context's scan cache has an entry for the
	// image (not for the image a moved tag named before, DEVDESK-975), and deliberately carries no counts: scan_inventory and scan_result
	// own those, and two tools reporting the same numbers is the shape D12, D24
	// and D25 each turned out to be. The flag adds what neither of them can
	// answer — which images have never been looked at.
	Scanned bool `json:"scanned" jsonschema:"whether a scan result is stored for this image; scan_result carries the findings"`
}

type imagesListOut struct {
	Images []imageOut `json:"images"`
}

func registerImagesList(s *sdk.Server, _ *Env) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "images_list",
		Description: toolDescription("images_list"),
	}, func(_ context.Context, _ *sdk.CallToolRequest, _ any) (*sdk.CallToolResult, imagesListOut, error) {
		list, err := listLocalImages()
		if err != nil {
			return nil, imagesListOut{}, agentFacingError(err)
		}
		return nil, imagesListOut{Images: list}, nil
	})
}

func listLocalImages() ([]imageOut, error) {
	list, err := listImages()
	if err != nil {
		return nil, err
	}

	scanned, err := cache.ReadImageScanEntries()
	if err != nil {
		log.Printf("ERROR [mcp/docker] read image scan cache: %v", err)
		scanned = nil
	}

	out := make([]imageOut, 0, len(list))
	for _, img := range list {
		name := img.Name()
		_, _, isScanned := cache.LookupImageScan(scanned, name, img.ID)
		out = append(out, imageOut{
			ID:         img.ID,
			Repository: img.Repository,
			Tag:        img.Tag,
			Reference:  name,
			SizeBytes:  img.Size,
			Containers: img.Containers,
			Created:    img.CreatedAt,
			Scanned:    isScanned,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Reference) < strings.ToLower(out[j].Reference)
	})
	return out, nil
}

// listImages is docker.ListImages, indirected for the tests and nothing else —
// production never reassigns it. A test cannot pull an image, so without the
// seam the projection could only be asserted against whatever the developer's
// daemon happens to hold.
//
// It stayed when the reconciliation left for docker.ImageNames: images_list
// projects the whole Image — size, age, container count — and a set of names
// answers none of that.
var listImages = docker.ListImages

// listDockerContainers is docker.ListContainersWith, indirected for the tests for
// the reason listImages is: a test cannot start a container, and without the
// seam the projection could only be asserted against whatever the developer's
// daemon happens to hold.
var listDockerContainers = docker.ListContainersWith
