package mcp

import (
	"fmt"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolDef declares one tool. The table below is the vocabulary, in the spirit of
// internal/ui/keymap and command.AllViewNames(): a name that is not here does
// not exist, and TestTheServerRegistersExactlyTheDeclaredTools holds the table
// and what the server actually serves in step.
//
// register is a closure rather than a handler field because sdk.AddTool is
// generic over the argument and result types — a homogeneous table cannot hold
// handlers that differ in both. The closure is where the typing happens, and it
// is what the round-trip test checks.
type toolDef struct {
	Name        string
	Description string
	register    func(*sdk.Server, *Env)
}

// tools is every tool DevDesk declares.
//
// The selection rule (§3.38): expose what DevDesk knows and an agent cannot get
// as cheaply itself. An agent can run `docker ps` and `trivy` on its own; it
// cannot know what the notion of a context means here, nor what has already been
// scanned.
func tools() []toolDef {
	return []toolDef{
		{
			Name:        "context_list",
			Description: "List the DevDesk configuration contexts on this machine, and say which one this server answers for.",
			register:    registerContextList,
		},
		{
			Name:        "context_get",
			Description: "Read the configuration of the context this server answers for: where its repositories live, which forge it targets, the options its scans run with, its registries and its monitors. It carries no credential of any kind, and registries_list is what answers for its registries.",
			register:    registerContextGet,
		},
		{
			Name:        "workspaces_list",
			Description: "List the git repositories checked out under this context's workspaces directory, with their branch, their uncommitted and unpushed work, and what the scan cache knows about each. The behind count is only as fresh as the last fetch.",
			register:    registerWorkspacesList,
		},
		{
			Name:        "registries_list",
			Description: "List the OCI registries this context is configured with — their address, kind, provider and authentication mode — together with the members that discovery last found for a repository-manager group. It reads the cache and never the network, so a group nobody has probed is reported as unprobed rather than probed here. When the manager refused to list a group's members to the configured account, the entry carries members_refused (status, age, whether the probe was anonymous) instead of a discovery; the members can then be declared by hand with repo_prefix, and a discovery that is also present is older than the refusal.",
			register:    registerRegistriesList,
		},
		{
			Name:        "containers_list",
			Description: "List the containers on this machine, on whichever engine the context uses (Docker or Podman), with their state and their published ports already parsed — the scope of each publication says whether it is reachable from the network or from this machine only. It also says, when there is one, the Compose project, the healthcheck state and the local Kubernetes cluster the container is a node of. It carries no CPU or memory figures, which need a second call that blocks.",
			register:    registerContainersList,
		},
		{
			Name:        "clusters_list",
			Description: "List the local Kubernetes clusters on the engine this context uses, with their state, their origin and their nodes (role, running or paused, published ports, container ID). It reads no kubeconfig and returns none, and nothing here creates, deletes, stops or starts a cluster.",
			register:    registerClustersList,
		},
		{
			Name:        "images_list",
			Description: "List the images on this machine, on whichever engine the context uses (Docker or Podman), with their size, how many containers use each, and whether DevDesk has ever scanned it. The findings themselves come from scan_result.",
			register:    registerImagesList,
		},
		{
			Name:        "ports_list",
			Description: "List the TCP and UDP sockets open on this machine, with the process holding each one. It reads the socket table in this process — no container, no network call — and the addresses are never resolved to host names.",
			register:    registerPortsList,
		},
		{
			Name:        "net_check",
			Description: "Run DevDesk's connectivity pipeline against a host and port: name resolution, ICMP reachability, the TCP connect, the certificate — handshake, chain, hostname, expiry, version — and an HTTP response. Each check answers with a verdict, what was observed, why it matters and what to do about it. This is the one tool here that touches the network, and it can be pointed at any host.",
			register:    registerNetCheck,
		},
		{
			Name:        "forwards_list",
			Description: "List the local port forwards this DevDesk session holds — each one's local port or *.localhost name, the target it leads to, whether it is live, paused or unbound and why, and how many connections it has carried. Forwards belong to the session, not to a context, and are reopened at the next launch. It only reads: nothing is opened, paused or closed.",
			register:    registerForwardsList,
		},
		{
			Name:        "templates_list",
			Description: "List the repository templates in this machine's catalog — slug, name, tags, where the content lives and how old its cached copy is. The catalog is shared by every context. It carries no credential and no file content, and a source URL is returned without any user or password embedded in it.",
			register:    registerTemplatesList,
		},
		{
			Name:        "monitors_status",
			Description: "Check the monitors this context declares — HTTP and HTTPS endpoints, ICMP reachability, DNS resolution and SSL certificates — and report each one's status, response time and error; for a certificate, the days left, the expiry, the issuer and whether it is valid, to renew, expired or unreadable. The targets come from the context's configuration and never from an argument. This is the second tool here that touches the network, and it probes every monitor of the context, or only those of one type when asked.",
			register:    registerMonitorsStatus,
		},
		{
			Name:        "scan_inventory",
			Description: "List every image and repository this DevDesk context has scanned, with its severity counts, its secret verdict and how long ago the scan ran. Targets whose image or directory no longer exists are left out.",
			register:    registerScanInventory,
		},
		{
			Name:        "jobs_list",
			Description: "List the work this DevDesk session has started — scans, clones, syncs, pulls — with what each is doing right now. This is the one thing the disk cannot answer: a finished scan is in the cache, a running one exists only in the session. Runs do not survive a restart.",
			register:    registerJobsList,
		},
		{
			Name:        "jobs_get",
			Description: "Read one run of work in full, target by target, with the state of each and why any of them failed. It says which DevDesk context the run was launched in, which is not necessarily the one on screen now.",
			register:    registerJobsGet,
		},
		{
			Name:        "workspace_scan_start",
			Description: "Scan repositories for vulnerabilities, secrets, licences and misconfiguration, with this context's scan settings. It returns a job id at once and the scan runs on: jobs_get follows it, scan_result reads the findings once it has finished. It never purges what is already cached; nothing is deleted.",
			register:    registerWorkspaceScanStart,
		},
		{
			Name:        "workspace_sync_start",
			Description: "Fast-forward repositories that are behind their remote. It returns a job id at once. A repository with local changes that would be overwritten is left alone rather than forced, and nothing is ever reset or discarded.",
			register:    registerWorkspaceSyncStart,
		},
		{
			Name:        "template_sync_start",
			Description: "Read one template's source again and replace its cached copy, so that a preview, a scan or a repository created from it sees what the source holds now. It takes the slug of one template from templates_list and returns a job id at once; jobs_get follows it. Nothing in the catalog is changed and nothing is deleted, and a source on any host other than the forge's is fetched without the forge's credentials.",
			register:    registerTemplateSyncStart,
		},
		{
			Name:        "image_scan_start",
			Description: "Scan container images for vulnerabilities, secrets, licences and misconfiguration, with this context's scan settings. It returns a job id at once; scan_result reads the findings once it has finished. It never purges what is already cached.",
			register:    registerImageScanStart,
		},
		{
			Name:        "image_pull_start",
			Description: "Pull an image onto this machine. Its signature is checked first, against the user's rules and DevDesk's built-in ones: a refused pull fails the job, and its detail names the rule. It returns a job id at once and the download runs on, resumable by layer, so jobs_cancel can stop it. It adds an image and removes none.",
			register:    registerImagePullStart,
		},
		{
			Name:        "jobs_cancel",
			Description: "Stop a run. The queue always stops, so nothing further starts; work already in flight is cut only where cutting it leaves nothing behind — a scan and a pull stop cleanly, while a clone in progress is waited out because a cut one leaves half a repository on disk. A run that has already settled is refused rather than reported as stopped. A cluster creation that is still waiting for its turn can be stopped; one that has started cannot be stopped from here, because stopping it also deletes what it made: that is done from the :jobs view of DevDesk. A cluster stop or start that has started cannot be stopped either: the engine finishes the call whatever is cancelled. A git write that has started cannot be stopped from here either: it is stopped with esc in the git view of DevDesk, which knows what a stopped write made.",
			register:    registerJobsCancel,
		},
		{
			Name:        "scan_result",
			Description: "Read the findings of one stored scan, filtered by severity and category and returned one page at a time. The matched string of a secret finding is never included. A misconfiguration carries the span of the block it faults (line and end_line), the rule's own resolution text and its AVD id, and target_kind says whether the files are on disk at root or inside an image and therefore not editable. Nothing here writes: to check a fix, edit the file yourself, then workspace_scan_start, jobs_get, and read this again — a rule that is gone is gone.",
			register:    registerScanResult,
		},
	}
}

// exposedTools applies `mcp.expose` as an allow-list.
//
// An allow-list rather than a deny-list, for the reason §3.38 states in the
// other direction: a tool that is never registered cannot fail to be excluded,
// where a deny-list is one forgotten line away from exposing whatever arrives
// next. Empty means every declared tool — the list is a narrowing, not an
// opt-in, or enabling the server at all would require naming ten tools.
//
// A name that matches nothing is refused rather than ignored. A typo in an
// allow-list silently exposes less than the user asked for, which is the failure
// nobody notices: everything works, quietly, with a tool missing.
func exposedTools(expose []string) ([]toolDef, error) {
	all := tools()
	if len(expose) == 0 {
		return all, nil
	}

	declared := make(map[string]toolDef, len(all))
	for _, t := range all {
		declared[t.Name] = t
	}

	var unknown []string
	seen := make(map[string]bool, len(expose))
	var out []toolDef
	for _, name := range expose {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		t, ok := declared[name]
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		out = append(out, t)
	}

	if len(unknown) > 0 {
		return nil, fmt.Errorf("mcp.expose names %d tool(s) that do not exist: %s — the declared tools are: %s",
			len(unknown), strings.Join(unknown, ", "), strings.Join(toolNames(), ", "))
	}
	return out, nil
}

// toolDescription reads a tool's description off the declared table, so the
// registration and the vocabulary cannot drift into saying two different things
// about one tool.
func toolDescription(name string) string {
	for _, t := range tools() {
		if t.Name == name {
			return t.Description
		}
	}
	return ""
}

// toolNames returns every declared name, sorted, for error messages and tests.
func toolNames() []string {
	all := tools()
	names := make([]string, 0, len(all))
	for _, t := range all {
		names = append(names, t.Name)
	}
	sort.Strings(names)
	return names
}
