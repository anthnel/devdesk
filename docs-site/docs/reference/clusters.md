# Clusters

DevDesk creates and lists local Kubernetes clusters through one external tool,
[kind](https://kind.sigs.k8s.io/). This page says what the machine needs before a
cluster can be created, and what each message about it means. DevDesk never
installs the tool, never downloads it and never changes your configuration to find
out whether it is there: it asks the tool for its path and its version, once.

## What the machine needs

| Need | Detail |
|---|---|
| A platform | Linux or WSL2. macOS, native Windows and WSL1 are not supported for now |
| The tool | the official `kind` binary, on your `PATH` |
| A container engine | Docker or Podman, chosen with `app.container_engine` (`auto`, `docker` or `podman`) |

### Install the tool

Download the official `kind` release binary for your platform from the project's
quick start page and put it on your `PATH` (for example in `/usr/local/bin`). DevDesk
uses the first `kind` it finds on `PATH` and shows its absolute path and version in the
header of the Clusters view.

### Tested versions

DevDesk is tested against two versions of the tool, the current one and the one before:

| Role | Version |
|---|---|
| Current (N) | 0.33.0 |
| Previous (N-1) | 0.32.0 |

Any other version still works as far as DevDesk can tell: nothing is greyed, and the
view only says the version was not tested. A patch version such as `0.33.1` falls in
that case.

### The container engine

The tool runs its nodes as containers, on the engine DevDesk itself uses. Set
`app.container_engine` to `auto`, `docker` or `podman`; the engine in use is the one
the rest of DevDesk shows. An explicit path to an engine binary cannot be handed to the
tool: DevDesk says so and asks you to write `docker` or `podman` instead. If the engine is
missing, stopped or refuses access, the Clusters view shows the same sentence as the
Containers view and the create key is greyed until it answers.

### The backend setting

`kubernetes.backend` names the tool DevDesk drives. Leave it out: the only accepted value
today is `kind`, which is also the default. Any other value is refused with a message that
quotes what you wrote and lists the accepted values, for example
`kubernetes.backend: unknown value "k3d" (accepted: kind)`, and nothing is run.

## What each message means

| Message | Meaning and what to do |
|---|---|
| `No cluster tool found on this machine` | There is no `kind` on `PATH`. Install it as described above, then press `ctrl+r` in the Clusters view |
| `Clusters are supported on Linux and WSL2 for now` | This machine is macOS, native Windows or WSL1. Use a Linux machine, or WSL2 on Windows |
| `The cluster tool version is not among the tested versions` | The version found is neither N nor N-1, or its version could not be read. Everything stays available; this is information, not a refusal |
| `The cluster tool did not answer when asked for its version` | The tool was found but did not answer the version question in time, or failed. Creating a cluster stays offered and will say what fails; the cause is in the log |
| `This build of DevDesk has no cluster backend` | This build of DevDesk was made without the tool's support. Install a regular release |
| `Clusters can only use the docker or podman found on PATH` | `app.container_engine` is a path, or an engine the tool cannot use. Set it to `docker` or `podman` |

The detection runs when you open the Clusters view and again on `ctrl+r`, never at startup, and
it runs at most one command: the tool's `version`. It is forgotten when you switch context or
change the container engine in the configuration.

## The Clusters view

Open it with `:clusters` or `:k8s` (there is no `:kind` command: it is an unknown command). It lists the local
Kubernetes clusters the tool knows on the container engine in use, whether DevDesk created them or not. For now the
view only lists: creating and deleting a cluster arrive in later releases. Press `→` on a cluster to see its nodes (below), `esc` or `←` to go back.

| Column | Meaning |
|---|---|
| (first) | The state as a glyph: the cluster's own icon when every node runs, `⊖` when none does, `⊗` when only some do, `◌` when the tool lists the cluster with no node |
| Name | The name of the cluster |
| Origin | `DevDesk` when a kubeconfig that DevDesk writes (`devdesk-<name>.yaml` in `~/.kube`) stands there, `other` when there is none, `-` when it could not be looked at. DevDesk only checks that the file exists, it never opens it. Origin is not a proof of who created a cluster: anyone can create a file of that name |
| Nodes | How many nodes run, over how many the cluster has: `3/3 running` |
| State | `running` (every node runs), `stopped` (none does) or `partial` |

The header shows how many clusters are on screen, how many of them are running, and the path and version of the tool.
The footer says how many nodes of the selected cluster run. `.` sorts, `/` filters by name, origin or state.

### The nodes of a cluster

`→` on a cluster opens its nodes, the containers that run it; it is greyed when no cluster is selected or the cluster
has no node. The nodes come from the list already read, so opening a cluster reads nothing, and `esc` (or `←`) goes back
with the cursor on that cluster. A breadcrumb under the table says where you are.

| Column | Meaning |
|---|---|
| (first) | `⊖` when the node is stopped, the container icon when it runs |
| Name | The name of the node's container |
| Role | `control-plane` (runs the cluster's API), `worker` (runs workloads), `load-balancer` (stands in front of several control planes), or `-` for a node with no role DevDesk knows |
| State | `running` or `stopped` |
| Ports | The ports the node publishes on this machine, `127.0.0.1:41234/tcp`, `-` when it publishes none. Dropped first on a narrow terminal |
| ID | The first 12 characters of the container's identifier. Dropped first on a narrow terminal |

The nodes open sorted by name; `.` sorts by name, role or state and `/` filters by name, role or state. `D` and `Y` say
to go back to the list first: they act on a cluster. If a new read finds that the open cluster is gone, the view goes
back to the list and says so.

The list is read when the view opens and on `ctrl+r` (ignored while a read is under way), which also detects the tool again: it is never read on a timer, so a
cluster stopped from another view still shows as running until the next read. The keys `N` (create), `D` (delete) and `Y`
(copy the `export KUBECONFIG` line) are shown greyed; pressing one says why in the footer. When the container engine is
missing, stopped or refusing access, the table is empty and the footer shows the same sentence as the Containers view.
