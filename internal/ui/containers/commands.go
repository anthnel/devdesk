package containers

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
)

// refreshInterval is the cadence of the view's reload. A variable so a test can
// shorten it: tea.Tick sleeps for the whole duration.
var refreshInterval = 2 * time.Second

// tickCmd returns the next tick of the periodic refresh. It is a single shot:
// each RefreshTickMsg asks for the one after it, and the chain ends by itself
// when the view stops being the active one, because the router then hands the
// tick to the view on screen, which ignores it. Init starts a new chain on the
// way back in.
func tickCmd() tea.Cmd {
	return tea.Tick(refreshInterval, func(t time.Time) tea.Msg {
		return RefreshTickMsg(t)
	})
}

// fetchContainers fetches the container list — always all of it.
//
// The scope used to be docker's: `a` flipped `--all` and refetched, so the rows
// the user could not see did not exist locally either. The state filter is the
// table's now, and a filter can only narrow what it holds, so the list has to
// arrive whole. It also means toggling a state is instant rather than a round
// trip to the daemon.
//
// nodeKey is the label key of the cluster recognizer (OC-86), "" for none: it is read as one more
// field of the same `ps`, never a second call. It is passed by value, copied in Update (Rule 110).
func fetchContainers(nodeKey string) tea.Cmd {
	return func() tea.Msg {
		// A nil context builds the command exactly as docker.ListContainers does.
		var noCtx context.Context
		list, err := docker.ListContainersWith(noCtx, docker.ListOptions{All: true, NodeLabel: nodeKey})
		return ContainersListMsg{Containers: list.Containers, LabelsRead: list.LabelsRead, Err: err}
	}
}

// fetchMetrics fetches container metrics
func fetchMetrics() tea.Cmd {
	return func() tea.Msg {
		metrics, err := docker.GetContainerMetrics()
		return ContainerMetricsMsg{Metrics: metrics, Err: err}
	}
}

// startContainer starts a stopped or created container
func startContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.StartContainer(id)
		return ContainerActionMsg{Action: "start", ID: id, Name: name, Err: err}
	}
}

// lifecycleCommands is the command each `K` action runs, by action.
var lifecycleCommands = map[lifecycleAction]func(id, name string) tea.Cmd{
	actionStop:    stopContainer,
	actionRestart: restartContainer,
	actionPause:   pauseContainer,
	actionStart:   startContainer,
	actionResume:  unpauseContainer,
	actionKill:    killContainer,
}

// lifecycleCmd is the command of one `K` action on one container.
func lifecycleCmd(a lifecycleAction, id, name string) tea.Cmd {
	return lifecycleCommands[a](id, name)
}

// stopContainer stops a container
func stopContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.StopContainer(id)
		return ContainerActionMsg{Action: "stop", ID: id, Name: name, Err: err}
	}
}

// restartContainer restarts a container
func restartContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.RestartContainer(id)
		return ContainerActionMsg{Action: "restart", ID: id, Name: name, Err: err}
	}
}

// killContainer sends SIGKILL to a running container
func killContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.KillContainer(id)
		return ContainerActionMsg{Action: "kill", ID: id, Name: name, Err: err}
	}
}

// removeContainer removes a container
func removeContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.RemoveContainer(id)
		return ContainerActionMsg{Action: removeVerb, ID: id, Name: name, Err: err}
	}
}

// pauseContainer pauses a running container
func pauseContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.PauseContainer(id)
		return ContainerActionMsg{Action: "pause", ID: id, Name: name, Err: err}
	}
}

// unpauseContainer resumes a paused container
func unpauseContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		err := docker.UnpauseContainer(id)
		return ContainerActionMsg{Action: "unpause", ID: id, Name: name, Err: err}
	}
}

// stopAndRemoveContainer stops the container, then removes the same ID, as one command:
// the answer is one bilan, and it arrives even when the user has left the view (OC-25).
func stopAndRemoveContainer(id, name string) tea.Cmd {
	return func() tea.Msg {
		return ContainerStopRemoveMsg{ID: id, Name: name, Report: docker.StopAndRemoveContainer(id)}
	}
}

// removeContainers removes the containers the confirmation showed, each by its own
// ID, and reports one result per ID (OC-22). ids is the list frozen when the
// modal opened; the command reads nothing else.
func removeContainers(ids []string) tea.Cmd {
	return func() tea.Msg {
		return ContainerPruneMsg{Report: docker.RemoveContainers(ids)}
	}
}

// Fetching the logs is the viewer's now: logsSource.Load does it, so the fetch
// sits next to the reload and the follow that share its options (sources.go).
