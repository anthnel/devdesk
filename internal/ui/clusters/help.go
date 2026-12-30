package clusters

import (
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// clustersLegend extends the activity legend with the states of a cluster. They live here and not in
// indicator/legend.go because this package is in guard G10's perimeter.
var clustersLegend = []indicator.LegendEntry{
	{State: indicator.Skipped, Label: "stopped (no node running)"},
	{State: indicator.Failed, Label: "partial (some nodes are not running)"},
	{State: indicator.Unknown, Label: "no node found"},
}

// nodesLegend is the legend at the nodes level: a node runs, or it is stopped.
var nodesLegend = []indicator.LegendEntry{
	{State: indicator.Skipped, Label: "stopped"},
}

// GetHelpContent returns the help for `?` (Rule 114). It cites only keys the view acts on.
func (m Model) GetHelpContent() help.Content {
	legend := clustersLegend
	if m.level == levelNodes {
		legend = nodesLegend
	}
	maxWorkers := strconv.Itoa(cluster.MaxFormWorkers)
	return help.Content{
		Title: "Clusters",
		Description: "The local Kubernetes clusters the cluster tool knows on the container engine in use, whether DevDesk created them or not, with the state of their nodes. " +
			":k8s is an alias of this view. It is not an analysis of Kubernetes manifests: that is in :sec. " +
			"A cluster is created from this view with a form (N). Deleting a cluster asks for its name to be typed again first.",
		KeyBindings: []help.KeyBinding{
			{Key: keymap.New, Description: "Create a cluster: a form to pick a profile, the workers, the Kubernetes version, the routing and a name, with what will be created and the warnings; Create starts it in the background. Greyed with the reason when this machine cannot create one"},
			{Key: keymap.Delete, Description: "Delete the selected cluster. A confirmation names it, says what is destroyed and asks you to type its name: Delete stays off until the name matches, and esc cancels from anywhere. Its nodes, workloads and data are destroyed and its DevDesk kubeconfig is removed; ~/.kube/config is not changed. A deletion waits for any other cluster operation, then cannot be stopped. Greyed with the reason when no cluster is selected, inside a cluster, or while the cluster is being created or deleted"},
			{Key: keymap.Kill, Description: "Stop, start or delete the selected cluster. K opens a choice of what its state allows; picking Stop cluster or Start cluster is the confirmation, and Delete cluster opens the confirmation of D. Greyed with the reason when no cluster is selected, inside a cluster, or while another operation runs on it"},
			{Key: keymap.Copy, Description: "Copy a line for KUBECONFIG for the selected cluster. Y opens a choice: add the cluster to your current list, or use it alone. Paste the line in your terminal (bash, zsh, dash, ksh; on native Windows PowerShell or cmd, for the shell that started DevDesk, and DevDesk asks first when it cannot tell). Only the path of the kubeconfig is copied, never its content, and no file is opened or changed. Greyed when no cluster is selected or DevDesk has no kubeconfig for it, and inside a cluster"},
			{Key: "→", Description: "Open the nodes of the selected cluster. Greyed when no cluster is selected or the cluster has no node; the nodes come from the list already read, nothing is read again"},
			{Key: "esc", Description: "Go back from the nodes to the list of clusters, the cursor on that cluster. Greyed at the list"},
			{Key: ".", Description: "Cycle the sort column. Each press toggles asc/desc, then moves to the next column"},
			{Key: "/", Description: "Filter by name, origin or state; inside a cluster, by name, role or state"},
			{Key: "ctrl+r", Description: "Detect the cluster tool again and read the list"},
			{Key: "↑/↓", Description: "Move the selection"},
			{Key: keymap.CommandMode, Description: "Open command mode"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			{
				Title: "Columns",
				Body: "Activity (first, untitled): the cluster's state as a glyph — see the legend below.\n" +
					"Name: the name of the cluster, as the tool and the container labels report it.\n" +
					"Origin: DevDesk when a kubeconfig that DevDesk writes (devdesk-<name>.yaml in ~/.kube) stands there, other when there is none, a dash when it could not be looked at. " +
					"It is a display and not a proof: anyone can create a file of that name, so nothing is decided from it.\n" +
					"Nodes: the nodes that run over the nodes the cluster has.\n" +
					"State: running (every node runs), stopped (none does) or partial (some do). A cluster the tool lists with no node is partial, with its own glyph.",
			},
			{
				Title: "Nodes",
				Body: "Press → on a cluster to list its nodes, the containers that run it. The list is the one already read, so opening a cluster reads nothing; ctrl+r reads it again.\n" +
					"Name: the container's name.\n" +
					"Role: control-plane (runs the cluster's API), worker (runs workloads), load-balancer (stands in front of several control planes), or a dash for a node with no role known to DevDesk.\n" +
					"State: running or stopped.\n" +
					"Ports: the ports the node publishes on this machine, address, port and protocol; a dash when it publishes none. Dropped first when the terminal is narrow.\n" +
					"ID: the first 12 characters of the container's identifier. Dropped first when the terminal is narrow.\n" +
					"The order of the nodes follows the sort column, Name by default. If a read finds that the cluster is gone, the view goes back to the list and says so.",
			},
			{
				Title: "Creating a cluster",
				Body: "N opens a form that is also the confirmation: the profile, the workers, the Kubernetes version, the routing, the name, what will be created and the warnings. " +
					"What will be created is grouped under titles: the cluster (nodes, the routing), the images, the ports on this machine (API server, HTTP and HTTPS of a routing, those from the profile) and the files (kubeconfig, mounts, registries), then the cluster tool and the time.\n" +
					"Only its Create button starts a creation, and it says Create anyway when there are warnings to accept. It is greyed, and the footer and a note under the button say why, when the configuration directory of a registry does not exist or is not a directory.\n" +
					"The default profile is one control-plane node on a free port, with the newest Kubernetes version offered for the tested cluster tool; it is generated when you open the form and never saved. " +
					"Your own profiles go under kubernetes.profiles in the configuration and are offered after it, with ← and →; a profile that is not valid is not offered, and the form says how many were left out.\n" +
					"Workers, changed with ← and →, goes from 0 to " + maxWorkers + ". It starts at the count of the profile, changes nothing in the configuration, and goes back to that count when you change the profile. With 0 the one node runs the workloads too. " +
					"A profile with several control-planes or more than " + maxWorkers + " workers is created as written: the field is greyed, since those nodes are set in the configuration. " +
					"A creation with workers takes longer (how much is not measured), and the memory warning counts each node with an estimate.\n" +
					"Kubernetes, changed with ← and →, offers the versions published for the tested version of the cluster tool, newest first, each pinned by digest. " +
					"A profile that names its own image starts on From profile, which keeps it; a version applies to every node and saves nothing. " +
					"Outside a tested version of the cluster tool the field is greyed, the cluster tool or the profile decides, and you can still create. " +
					"An image that is not on this machine yet is downloaded at creation.\n" +
					"The name starts as the first free one for the profile (dev, dev-2, and so on). A name is refused when a cluster of that name is listed or being created, or when a kubeconfig of that name is still in ~/.kube.\n" +
					"The warnings are read before Create. A port a profile publishes that is already taken (by another cluster, by DevDesk's proxy or by a program on this machine) is a warning, not a refusal: if it is still taken when you create, the creation fails quickly and leaves nothing behind. If a proxy variable carries credentials, they are copied into the cluster node and the first warning says so. To avoid it, create the cluster from a shell where the proxy variables carry no credentials. " +
					"If a proxy variable points at this machine (localhost or a loopback address), the cluster nodes cannot reach it and images pulled inside the cluster may fail; a warning says so. Use a proxy address the nodes can reach. " +
					"Two or more clusters already running, or an engine whose memory the clusters running and the new one would use up, also give a warning, from what the engine reports of its memory: it is not a refusal, you can still create.\n" +
					"Only one cluster operation runs at a time: the others wait, and show in :jobs, where one that is still waiting can be stopped. " +
					"A creation usually takes one to two minutes and runs in the background: you can leave this view. " +
					"A creation in progress is stopped from :jobs. What it had made is deleted; this view says how it ended and, if something is left, how to finish. Quitting DevDesk does not stop it. " +
					"If the cluster did not become ready in time it is left in place, and the footer says so. A failure is said again in the footer until the next key.\n" +
					"In the form, every letter and ? are text: open this help from the list.",
			},
			m.routingHelp(),
			{
				Title: "Deleting a cluster",
				Body: "D opens a confirmation that names the cluster, says what is destroyed and that ~/.kube/config is not changed, and asks you to type the name again. " +
					"The name is compared exactly: the line above the buttons says when it matches, when only the case differs and when there are spaces around it. " +
					"Delete stays off until the name matches. In the confirmation, ↓ goes to the next button that is on, enter in the field moves to Delete once the name matches, enter on Delete deletes and esc cancels from anywhere; every letter is text there.\n" +
					"A cluster DevDesk did not create is said so, and can be deleted all the same after that confirmation. A partial cluster is deleted like a complete one. Delete cluster in the choice of K opens this same confirmation.\n" +
					"A deletion waits for any other cluster operation, then cannot be stopped: follow it in :jobs. The list is read again when it ends. " +
					"If the footer says \"" + cluster.MsgDeleteTimeout + "\", the cluster may be half deleted: press D on the row that is left and confirm again, which finishes it.",
			},
			{
				Title: "Stopping and starting a cluster",
				Body: "K offers Stop cluster on a running cluster and Start cluster on a stopped one, then Delete cluster. Cancel has the focus when the choice opens, and picking Stop or Start is the confirmation; esc cancels.\n" +
					"Stopping keeps the cluster, its data and its kubeconfig and stops its workloads; it frees the CPU and memory its nodes use, and usually takes about 15 seconds. Starting brings its nodes back and waits until the API server answers: the row says starting until then, and the pods can need a minute or two more. If the API server does not answer in time the nodes are left running and the footer says so; press ctrl+r to read the state again.\n" +
					m.powerLimitHelp() + " A node stopped or started from :containers shows here on the next ctrl+r, and a cluster whose nodes do not all run reads partial.\n" +
					"A stop or a start waits for any other cluster operation, then cannot be stopped: follow it in :jobs. DevDesk never opens or changes the kubeconfig.",
			},
			{
				Title: "Using a cluster with kubectl",
				Body: "Y opens a choice. enter copies the line of the button that has the focus, ← and → move between the buttons and esc cancels; nothing is copied until you pick one.\n" +
					"Add to KUBECONFIG puts this cluster last in the list your shell already holds, or after the default kubectl reads when that list is empty. " +
					"The current-context you use now stays, and a context of the same name that is already in the list wins over this cluster's. kubectl lists the contexts with: kubectl config get-contexts. " +
					"kubectl writes new entries into the first file of the list that exists. Without ~/.kube/config (or any earlier file that exists), that is this cluster's file, and it is removed with the cluster; if no file of the list exists, kubectl creates the first one of the list.\n" +
					"Use this cluster only makes this cluster the whole list in that terminal.\n" +
					"Paste the line in your terminal to apply it there: nothing changes until you do, and DevDesk opens, reads and writes no kubeconfig for it. " +
					"bash, zsh, dash and ksh read both lines; fish does not read the Add line (it refuses it and runs nothing), so write the equivalent by hand.",
			},
			{
				Title: "Pasting the line",
				Body: "On native Windows the line is for PowerShell or cmd. The shell is read from the program that started DevDesk. A line for another shell does nothing or fails. " +
					"When that program is not PowerShell or cmd (a terminal host, a Unix shell, a script), Y first asks which shell you will paste in: PowerShell, cmd or Cancel. enter continues, esc cancels, and nothing is copied until you pick a line.\n" +
					"PowerShell, Use this cluster only: $env:KUBECONFIG = '<path>'\n" +
					"PowerShell, Add to KUBECONFIG: $env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { \"$env:USERPROFILE\\.kube\\config\" }) + ';' + '<path>'\n" +
					"cmd, Use this cluster only: set \"KUBECONFIG=<path>\"\n" +
					"cmd, Add to KUBECONFIG: if defined KUBECONFIG (set \"KUBECONFIG=%KUBECONFIG%;<path>\") else (set \"KUBECONFIG=%USERPROFILE%\\.kube\\config;<path>\")\n" +
					"The shell is only a guess, so one list of characters serves both shells: nothing is copied, and the footer says so, when the path of the kubeconfig holds a percent sign, a double quote, a caret, an exclamation mark, a semicolon, an ampersand, a pipe, a less-than or greater-than sign, a dollar sign, a backtick, " +
					"a typographic quote, a control character, a space other than the ordinary one, an invisible character (a zero-width or direction mark, a filler, a variation selector), or when it is a network path or starts with two backslashes and a question mark. " +
					"A space, a straight apostrophe, parentheses, an accent, a short name such as PROGRA~1, a backslash and the drive letter are fine.\n" +
					"cmd: if KUBECONFIG already holds a double quote, paste nothing; set it yourself. Delayed expansion (cmd /v:on) is not handled.\n" +
					"The line applies to that terminal window only; DevDesk reads and writes no file, and never reads your KUBECONFIG.",
			},
			{Title: rootlessTitle, Body: m.rootlessHelp()},
			indicator.Legend(legend...),
			{
				Title: "Where the list comes from",
				Body: "The cluster tool and the labels of the containers on the engine named by app.container_engine, nothing else. " +
					"The list is read when the view opens and on ctrl+r, which also detects the cluster tool again — useful after installing it. " +
					"It is never read on a timer or automatically: a cluster stopped from another view shows as running until the next read.",
			},
			{
				Title: "Cluster tool",
				Body: "The Tool entry of the header shows the version of the cluster tool found on this machine, marked (untested), or ! " +
					"on a narrow terminal, when it is not one of the tested ones, a dash when there is no tool. The creation form also shows its path. " +
					"A version that is not among the tested ones is said once per detection; nothing is refused for it.",
			},
		},
	}
}

// routingHelp is the section of the Routing field. It names only the modes the backend offers; with none
// known, it describes Gateway API.
func (m Model) routingHelp() help.Section {
	_, gateway := m.caps().RoutingSpecFor(cluster.RoutingGatewayAPI)
	_, ingress := m.caps().RoutingSpecFor(cluster.RoutingIngress)
	const (
		gatewayInstalls = "installs the Gateway API resources and a controller in the new cluster, from files that are part of DevDesk. "
		gatewayTLS      = "DevDesk creates no certificate and no HTTPS listener: the HTTPS port serves once you configure a listener with your own certificate."
		ingressInstalls = "a controller and an IngressClass named traefik, the default class, so an Ingress that names no class is served. "
	)
	ingressServes := "An Ingress without tls is served on HTTP only, and " + cluster.RoutingListenAddress().String() + ":" + strconv.Itoa(cluster.DefaultRoutingHTTPSPort) + " (with the default port) answers 404 for it. " +
		"For TLS, give the Ingress its tls section and the annotation traefik.ingress.kubernetes.io/router.entrypoints: websecure; " +
		"without that annotation an Ingress with tls is served in clear on HTTP and answers 404 on HTTPS. DevDesk creates no certificate.\n"

	title, choice := "Routing with Gateway API", "Gateway API, which "+gatewayInstalls
	certificate, ingressText := gatewayTLS+"\n", ""
	switch {
	case ingress && gateway:
		title, choice = "Routing", "Gateway API or Ingress. Gateway API "+gatewayInstalls
		certificate = "With Gateway API, " + gatewayTLS + "\n"
		ingressText = "Ingress installs instead " + ingressInstalls + "The two ports are the same. " + ingressServes
	case ingress:
		title, choice = "Routing with Ingress", "Ingress, which installs "+ingressInstalls
		certificate, ingressText = "", ingressServes
	}
	return help.Section{
		Title: title,
		Body: "Routing, changed with ← and →, is None unless you choose " + choice +
			"Two fields then give the HTTP and HTTPS ports of this machine (" + strconv.Itoa(cluster.DefaultRoutingHTTPPort) + " and " + strconv.Itoa(cluster.DefaultRoutingHTTPSPort) + " to start with). Both are published on " +
			cluster.RoutingListenAddress().String() + " only. The choice and the ports are not saved, and a change of profile resets them. " +
			certificate + ingressText +
			"The field is greyed for a profile with several control-planes, or one that already publishes node port 80 or 443. A port below 1024 on an engine that runs without root is a warning.\n" +
			"If the install fails the cluster is left in place and the footer says why: delete it (D) and create it again to retry. " +
			"Stopping the creation from :jobs during the install is a cancelled creation: what it made is deleted.",
	}
}

// powerLimitHelp says which clusters K cannot stop or start, from the limits the backend declares (a limit of
// zero nodes is no limit, or nothing known yet).
func (m Model) powerLimitHelp() string {
	const workers = "A cluster created with workers has several nodes."
	switch limit := m.caps().PowerMaxNodes; limit {
	case 0:
		if m.caps().CanStopStart(cluster.PowerShape{ControlPlanes: 1, Workers: 1}) { // stop and start are declared, with no limit
			return workers + " When K cannot stop or start a cluster, it offers Delete cluster and says why."
		}
		fallthrough // nothing is declared yet
	case 1:
		return "Only a cluster of one node can be stopped or started for now. " + workers +
			" For a cluster of several nodes, or one with a paused node, K offers Delete cluster and says why."
	default:
		if m.caps().PowerMaxControlPlanes == 1 {
			n := limit - 1
			return "Only a cluster of one control plane and up to " + strconv.Itoa(n) + " " + countNoun(n, "worker") +
				" can be stopped or started. For any other cluster, or one with a paused node, K offers Delete cluster and says why."
		}
		n := strconv.Itoa(limit)
		return "Only a cluster of up to " + n + " nodes can be stopped or started for now. " + workers +
			" For a cluster of more than " + n + " nodes, or one with a paused node, K offers Delete cluster and says why."
	}
}

// rootlessTitle is the help section that explains a greyed N on a Podman that runs without root (OC-61b1). It
// always exists, so a user who looks for it finds it, and says only what this machine's last answer says.
const rootlessTitle = "Creating a cluster as a regular user"

const (
	rootlessNotApplicable = "This does not apply to this machine."
	rootlessNeverRuns     = "DevDesk never runs these commands."
)

// rootlessHelp is the body of that section: the fact first (derived from the last answer, so it follows
// ctrl+r), then the correction, then the promise that DevDesk runs none of it. A machine that is fine, or
// whose facts were not read, is told it does not apply: no fix, no command, no scare.
func (m Model) rootlessHelp() string {
	if m.prereq == nil || m.prereq.CreateCause() == "" {
		return rootlessNotApplicable
	}
	lines := []string{keymap.New + " is greyed here: " + m.prereq.CreateCause() + "."}
	lines = append(lines, m.prereq.CreateFixes()...)
	lines = append(lines, rootlessNeverRuns)
	return strings.Join(lines, "\n")
}
