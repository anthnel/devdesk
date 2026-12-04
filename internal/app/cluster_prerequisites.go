package app

import (
	"context"
	"errors"
	"log"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// The cluster prerequisites (OC-61a): can this machine create a cluster, answered once per context.
//
// Lazy on purpose: App.Init starts nothing, so a user who never opens :clusters never runs the
// tool. A view asks with shared.ClusterPrerequisitesRequestMsg (from its Init, with Refresh on
// ctrl+r); the router answers from shared.State.Clusters or starts ONE Cmd, and hands the answer
// to every view with shared.ClusterPrerequisitesMsg.
//
// Rule 110: cluster.Open does no I/O and runs in Update. The platform (it reads /proc to tell WSL
// from Linux), Detect (one `version`) and the read of what the engine says of this machine (one
// `info`, OC-61b3) run in the Cmd, which reads copies only.
//
// The answer is forgotten at a context switch (kubernetes.backend may differ) and when a saved
// configuration changes the engine (the backend was opened for the old one); nothing else.

// clusterDetectTimeout bounds the Cmd: a `version` is near instant, 10 s is a safe ceiling.
const clusterDetectTimeout = 10 * time.Second

// clusterPlatform reads the platform of this machine. A variable so a test can set it: TestMain
// replaces it with Linux, so the verdict, and the one Detect call, do not depend on where the
// tests run. TestClusterPlatformIsTheMachinesInProduction pins the production value.
var clusterPlatform = machinePlatform

// clusterHostFacts reads what the engine says of this machine (OC-61b3). A variable so a test can set
// it: the TestMain of this package replaces it with an empty read, so a detection never reaches the
// engine of the machine. engineName is copied in Update, never read in the Cmd.
var clusterHostFacts = readClusterHostFacts

// readClusterHostFacts is the production value of clusterHostFacts: ONE `info` of the engine in use.
func readClusterHostFacts(ctx context.Context, engineName string) (cluster.HostFacts, error) {
	host, err := docker.ReadClusterHost(ctx)
	if err != nil {
		return cluster.HostFacts{}, err
	}
	facts := cluster.HostFacts{
		Engine: engineName, CPUs: host.CPUs, MemTotal: host.MemTotal,
		Cgroup: host.Cgroup, Controllers: host.Controllers,
	}
	switch host.Rootless {
	case docker.RootlessYes:
		facts.Rootless = cluster.KnownYes
	case docker.RootlessNo:
		facts.Rootless = cluster.KnownNo
	}
	return facts, nil
}

// clusterContainerOS reads the operating system of the containers Docker runs: on Windows, the mode of
// Docker Desktop (OC-87h). A variable so a test can set it: the TestMain of this package replaces it with an
// unknown answer. Only a detection on Windows with Docker calls it, in the Cmd, once. It asks Docker, the
// only engine with a mode, so it takes no engine name.
var clusterContainerOS = readClusterContainerOS

// readClusterContainerOS is the production value of clusterContainerOS: ONE `info --format {{.OSType}}`.
func readClusterContainerOS(ctx context.Context) (cluster.ContainerOS, error) {
	engineOS, err := docker.ReadEngineOS(ctx)
	if err != nil {
		return cluster.ContainerOSUnknown, err
	}
	switch engineOS {
	case docker.EngineOSLinux:
		return cluster.ContainerOSLinux, nil
	case docker.EngineOSWindows:
		return cluster.ContainerOSWindows, nil
	case docker.EngineOSOther:
		return cluster.ContainerOSOther, nil
	}
	return cluster.ContainerOSUnknown, nil
}

// engineHostReader is the readHost of CheckPrerequisites: the facts of the engine (one `info`) and, on Windows
// with Docker, the operating system of its containers (another `info`). The two reads are independent:
// facts that cannot be read stay unknown and the mode of Docker Desktop is still asked, since a Windows
// containers answer blocks a creation whatever the CPUs and the memory are. A read that fails blocks
// nothing (D14); only a cancellation is returned.
func engineHostReader(onPlatform cluster.Platform, engineName string) func(context.Context) (cluster.HostFacts, error) {
	return func(ctx context.Context) (cluster.HostFacts, error) {
		facts, err := clusterHostFacts(ctx, engineName)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return facts, err
			}
			log.Printf("ERROR [app] cluster host facts: %s", docker.LogText(err))
			facts = cluster.HostFacts{}
		}
		if onPlatform != cluster.PlatformWindows || engineName != engine.Docker {
			return facts, nil
		}
		engineOS, osErr := clusterContainerOS(ctx)
		switch {
		case errors.Is(osErr, context.Canceled):
			return facts, osErr
		case osErr != nil:
			log.Printf("ERROR [app] cluster container OS: %s", docker.LogText(osErr))
		default:
			facts.ContainerOS = engineOS
		}
		return facts, nil
	}
}

// machinePlatform is the platform of this machine. It reads /proc under Linux: I/O, so a Cmd only.
func machinePlatform() cluster.Platform {
	return cluster.CurrentPlatform(runtime.GOOS, wslenv.DetectKind())
}

// clusterPrerequisitesDetectedMsg is a detection that finished. gen is the request it answers: one
// that is not the latest is dropped. ok is false when the detection was cancelled: nothing to keep.
type clusterPrerequisitesDetectedMsg struct {
	gen   int
	state shared.ClusterState
	ok    bool
}

// clustersState is the router's bookkeeping of the cluster prerequisites.
type clustersState struct {
	// clusterGen numbers the detections; only the latest one's answer is kept.
	clusterGen int
	// clusterDetecting is true from the start of a detection to its answer.
	clusterDetecting bool
}

// handleClusterPrerequisitesRequest answers a view's request: a detection when there is none known
// or under way (or when Refresh asks), the known answer again otherwise.
func (a *App) handleClusterPrerequisitesRequest(msg shared.ClusterPrerequisitesRequestMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Refresh:
		return a, a.detectClusterPrerequisites()
	case a.sharedState.Clusters != nil:
		return a, a.broadcast(shared.ClusterPrerequisitesMsg{State: a.sharedState.Clusters})
	case a.clusterDetecting:
		return a, nil // the answer in flight is broadcast when it lands
	}
	return a, a.detectClusterPrerequisites()
}

// detectClusterPrerequisites opens the backend (no I/O) and returns the Cmd that judges the
// platform and runs Detect. The Cmd reads copies: the generation, the backend, the error of Open
// and the platform function.
func (a *App) detectClusterPrerequisites() tea.Cmd {
	a.clusterGen++
	a.clusterDetecting = true
	gen, platform, engineName := a.clusterGen, clusterPlatform, engine.Current().Name
	backend, openErr := cluster.Open(a.config.Kubernetes.Backend, cluster.Env{
		Engine:     engineName,
		Configured: a.config.App.ContainerEngine,
	})
	if openErr != nil {
		backend = nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), clusterDetectTimeout)
		defer cancel()
		onPlatform := platform()
		readHost := engineHostReader(onPlatform, engineName)
		p, err := cluster.CheckPrerequisites(ctx, onPlatform, engineName, backend, openErr, readHost)
		if err != nil {
			return clusterPrerequisitesDetectedMsg{gen: gen}
		}
		return clusterPrerequisitesDetectedMsg{gen: gen, ok: true, state: shared.ClusterState{Backend: backend, Prerequisites: p}}
	}
}

// handleClusterPrerequisitesDetected keeps the latest answer, logs it and hands it to every view.
func (a *App) handleClusterPrerequisitesDetected(msg clusterPrerequisitesDetectedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != a.clusterGen {
		return a, nil
	}
	a.clusterDetecting = false
	if !msg.ok {
		return a, nil
	}
	state := msg.state
	a.sharedState.Clusters = &state
	p := state.Prerequisites
	// The block of a creation is said in fixed words: never a controller, a path or the engine's text.
	log.Printf("Cluster prerequisites for context %s: %s, create: %s", a.currentContext, p.Problem, p.CreateLog())
	if text := p.LogText(); text != "" {
		log.Printf("ERROR [app] cluster prerequisites: %s", text)
	}
	return a, a.broadcast(shared.ClusterPrerequisitesMsg{State: a.sharedState.Clusters})
}

// forgetClusterPrerequisites drops the answer and retires any detection in flight, for a context
// whose kubernetes.backend may differ or an engine the opened backend was not made for. The views
// are rebuilt and ask again.
func (a *App) forgetClusterPrerequisites() {
	a.clusterGen++
	a.clusterDetecting = false
	a.sharedState.Clusters = nil
}
