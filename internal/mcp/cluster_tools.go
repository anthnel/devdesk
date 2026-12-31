package mcp

import (
	"context"
	"errors"
	"log"
	"os"
	"runtime"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// clustersTimeout bounds one call: the detection of the tool and the listing.
const clustersTimeout = 30 * time.Second

// openCluster and clusterPlatform are seams for the tests.
var (
	openCluster     = cluster.Open
	clusterPlatform = func() cluster.Platform {
		return cluster.CurrentPlatform(runtime.GOOS, wslenv.DetectKind())
	}
)

type publishedPort struct {
	HostAddress string `json:"host_address,omitempty"`
	HostPort    uint16 `json:"host_port"`
	Protocol    string `json:"protocol"`
}

type clusterNodeOut struct {
	Name        string          `json:"name"`
	ContainerID string          `json:"container_id"`
	Role        string          `json:"role,omitempty" jsonschema:"control-plane, worker or load-balancer; absent when the node says none"`
	Running     bool            `json:"running"`
	Paused      bool            `json:"paused"`
	Ports       []publishedPort `json:"published_ports"`
}

type clusterOut struct {
	Name   string           `json:"name"`
	State  string           `json:"state" jsonschema:"running, stopped or partial (some nodes run, or there is no node)"`
	Origin string           `json:"origin,omitempty" jsonschema:"DevDesk when a kubeconfig DevDesk would have made for this name exists, other otherwise; a hint and never a proof; absent when it could not be looked at"`
	Nodes  []clusterNodeOut `json:"nodes"`
}

type clustersListIn struct{}

type clustersListOut struct {
	Context  string       `json:"context" jsonschema:"the DevDesk context that served this answer"`
	Clusters []clusterOut `json:"clusters"`
}

func registerClustersList(s *sdk.Server, env *Env) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "clusters_list",
		Description: toolDescription("clusters_list"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ clustersListIn) (*sdk.CallToolResult, clustersListOut, error) {
		ctx, cancel := context.WithTimeout(ctx, clustersTimeout)
		defer cancel()
		list, err := listClusters(ctx, env)
		if err != nil {
			return nil, clustersListOut{}, err
		}
		return nil, clustersListOut{Context: env.Context, Clusters: list}, nil
	})
}

// listClusters reads the clusters the way the :clusters view does: what stands in the way of the
// view is an error here too, never an empty list. No kubeconfig is opened.
func listClusters(ctx context.Context, env *Env) ([]clusterOut, error) {
	engineName := engine.Current().Name
	backend, openErr := openCluster(env.Config.Kubernetes.Backend, cluster.Env{
		Engine:     engineName,
		Configured: env.Config.App.ContainerEngine,
	})
	if openErr != nil {
		backend = nil
	}
	prereq, err := cluster.CheckPrerequisites(ctx, clusterPlatform(), engineName, backend, openErr, nil)
	if err != nil {
		return nil, err
	}
	if prereq.Blocks() {
		if text := prereq.LogText(); text != "" {
			log.Printf("ERROR [mcp/clusters] %s", text)
		}
		return nil, errors.New(prereq.Reason())
	}
	found, err := backend.List(ctx)
	if err != nil {
		log.Printf("ERROR [mcp/clusters] %s", cluster.LogText(err))
		if message := cluster.UserMessage(err); message != "" {
			return nil, errors.New(message)
		}
		return nil, err
	}

	home, homeErr := os.UserHomeDir()
	out := make([]clusterOut, 0, len(found))
	for _, c := range found {
		entry := clusterOut{Name: c.Name, State: string(c.State()), Nodes: make([]clusterNodeOut, 0, len(c.Nodes))}
		if homeErr == nil {
			origin, _ := cluster.ReadOrigin(home, c.Ref)
			entry.Origin = origin.String()
		}
		for _, n := range c.Nodes {
			node := clusterNodeOut{
				Name: n.Name, ContainerID: n.ContainerID, Role: string(n.Role),
				Running: n.Running, Paused: n.Paused, Ports: make([]publishedPort, 0, len(n.HostPorts)),
			}
			for _, p := range n.HostPorts {
				port := publishedPort{HostPort: p.Port, Protocol: p.Protocol}
				if p.Address.IsValid() {
					port.HostAddress = p.Address.String()
				}
				node.Ports = append(node.Ports, port)
			}
			entry.Nodes = append(entry.Nodes, node)
		}
		out = append(out, entry)
	}
	return out, nil
}
