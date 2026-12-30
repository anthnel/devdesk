# Clusters

DevDesk creates and lists local Kubernetes clusters through one external tool,
[kind](https://kind.sigs.k8s.io/). This page says what the machine needs before a
cluster can be created, and what each message about it means. DevDesk never
installs the tool, never downloads it and never changes your configuration to find
out whether it is there: it asks the tool for its path and its version, once.

## What the machine needs

| Need | Detail |
|---|---|
| A platform | Linux, WSL2 or Windows. macOS and WSL1 are not supported for now. See "On Windows" below |
| The tool | the official `kind` binary, on your `PATH` |
| A container engine | Docker or Podman, chosen with `app.container_engine` (`auto`, `docker` or `podman`) |

### Install the tool

Download the official `kind` release binary for your platform from the project's
quick start page and put it on your `PATH` (for example in `/usr/local/bin`). DevDesk
uses the first `kind` it finds on `PATH` and shows its version in the header of the Clusters
view. The creation form shows its absolute path too.

### Tested versions

DevDesk is tested against two versions of the tool, the current one and the one before:

| Role | Version |
|---|---|
| Current (N) | 0.33.0 |
| Previous (N-1) | 0.32.0 |

Any other version still works as far as DevDesk can tell: nothing is greyed, and the
view only says the version was not tested. A patch version such as `0.33.1` falls in
that case. One thing does depend on a tested version: the choice of the
[Kubernetes version](#kubernetes-version) in the creation form.

### The container engine

The tool runs its nodes as containers, on the engine DevDesk itself uses. Set
`app.container_engine` to `auto`, `docker` or `podman`; the engine in use is the one
the rest of DevDesk shows. An explicit path to an engine binary cannot be handed to the
tool: DevDesk says so and asks you to write `docker` or `podman` instead. If the engine is
missing, stopped or refuses access, the Clusters view shows the same sentence as the
Containers view and the create key is greyed until it answers.

### On Windows

Clusters on native Windows are declared supported. The whole chain was run once, on one native
Windows machine with Docker Desktop in Linux containers mode, on 2026-12-05: a creation, the nodes
level, `Use this cluster only` and `Add to KUBECONFIG` from PowerShell, the access list of the
kubeconfig the tool wrote, and a deletion. The first creation was refused by DevDesk because of the
access list of the profile folder, and a fix followed; the second one worked (see
`docs/measurements/2026-12-05-cluster-windows-native.md`). That is **one machine, one run**: the
versions of Windows, Docker Desktop and the cluster tool were not recorded, and the rules below that
that run did not exercise stay written from what Windows documents and tested on Linux with the
Windows parts simulated.

- **Engine: Docker Desktop in Linux containers mode.** The cluster nodes are Linux containers. If
  Docker Desktop is in Windows containers mode, `N` is greyed with `Docker is in Windows containers
  mode`; switch Docker Desktop to Linux containers. DevDesk reads the mode with one extra
  question to the engine, only on Windows and only with Docker; an answer it cannot read greys nothing.
- **Podman is not supported on Windows** in this version: with Podman in use, `N` is greyed with
  `Podman is not supported for clusters on Windows` and nothing is run. Use Docker Desktop.
- **The tool** is the official release binary for Windows on your `PATH`, as on the other platforms.
- **The kubeconfig is private to you, with two exceptions.** On Windows "private" is an access list, not
  the Unix `0600`: only you, SYSTEM and Administrators are named in it, so **Administrators and SYSTEM
  can read the cluster's key**. DevDesk creates the `.kube` folder and protects the file the tool
  writes with exactly those three entries, and it refuses a file or a folder that names anyone else.
  A false refusal is possible (for example a profile redirected by OneDrive, an entry added by a
  policy, a FAT volume or a network share); the repair is to remove the extra entry, then try again.
- **Validated once:** a creation (one control-plane node, `Ready` in 73 seconds), the nodes level, a
  deletion with the name typed again, the PowerShell lines of `Y`, and the access list DevDesk leaves
  on the kubeconfig (you, SYSTEM and Administrators with full control, no inherited entry).
- **Not validated yet:** the cmd line of `Y`, Docker Desktop in Windows containers mode (the refusal
  is written from the documentation), Podman (refused by construction), a domain account, a profile
  redirected to OneDrive or another share, an antivirus holding the file, the cancellation of a
  creation (the tool and everything it started are ended with a job object), and any Windows or
  tool version other than the one run.

### Podman without root

When the engine is Podman and runs without root (rootless), the tool can only use what your user is allowed
to control on this machine. It needs cgroup v2 and three controllers delegated to your user: `cpu`, `memory` and `pids`.
DevDesk asks the engine, in the same `info` it already reads for the memory warning, whether it runs without root, which
cgroup version it sees and which controllers it may use. If the machine uses cgroup v1, or a controller the tool needs is not
delegated, `N` is greyed and the footer says why when you press it, because the creation would fail after you waited for it.
Docker, a Podman that runs as root and any fact the engine did not give leave `N` as it is.

The verdict is read when the view opens and on `ctrl+r`. `N` is the only key affected: the list, `D` and `Y` keep working, so
a cluster that exists can still be seen, deleted and copied. DevDesk never runs the commands below, with or without your
agreement: it shows them, and an administrator runs them.

For a controller that is not delegated, ask an administrator to create
`/etc/systemd/system/user@.service.d/delegate.conf` containing:

```ini
[Service]
Delegate=yes
```

then to run `sudo systemctl daemon-reload`. You then log out and in again so that your user manager restarts, and press
`ctrl+r` in the Clusters view. For cgroup v1, boot with the kernel parameter `systemd.unified_cgroup_hierarchy=1`, then press
`ctrl+r`. The `?` help of the Clusters view says the same for this machine, and only when it applies.

### The backend setting

`kubernetes.backend` names the tool DevDesk drives. Leave it out: the only accepted value
today is `kind`, which is also the default. Any other value is refused with a message that
quotes what you wrote and lists the accepted values, for example
`kubernetes.backend: unknown value "k3d" (accepted: kind)`, and nothing is run.

## What each message means

| Message | Meaning and what to do |
|---|---|
| `No cluster tool found on this machine` | There is no `kind` on `PATH`. Install it as described above, then press `ctrl+r` in the Clusters view |
| `Clusters are supported on Linux, WSL2 and Windows for now` | This machine is macOS or WSL1. Use a Linux machine, WSL2, or Windows with Docker Desktop |
| `Podman is not supported for clusters on Windows` | DevDesk runs on Windows and the engine in use is Podman. Switch `app.container_engine` to `docker` (Docker Desktop in Linux containers mode). See "On Windows" below |
| `Docker is in Windows containers mode` | Docker Desktop runs Windows containers, and the cluster nodes are Linux containers. Switch Docker Desktop to Linux containers, then press `ctrl+r`. Only a Docker engine on Windows can say this |
| `The cluster tool version is not among the tested versions` | The version found is neither N nor N-1, or its version could not be read. Everything stays available; this is information, not a refusal |
| `Cannot create a cluster as a regular user: CPU is not delegated` | Podman runs without root and the `cpu` controller is not delegated to your user. `N` is greyed; the list, `D` and `Y` work. See "Podman without root" above |
| `Cannot create a cluster as a regular user: cgroup v2 is needed` | Podman runs without root on a machine that uses cgroup v1. `N` is greyed. See "Podman without root" above |
| `Cannot create a cluster as a regular user: limits not delegated` | `memory`, `pids` or several controllers are not delegated to your user. `N` is greyed, and the `?` help names the limits. See "Podman without root" above |
| `The cluster tool did not answer when asked for its version` | The tool was found but did not answer the version question in time, or failed. Creating a cluster stays offered and will say what fails; the cause is in the log |
| `This build of DevDesk has no cluster backend` | This build of DevDesk was made without the tool's support. Install a regular release |
| `Clusters can only use the docker or podman found on PATH` | `app.container_engine` is a path, or an engine the tool cannot use. Set it to `docker` or `podman` |

The detection runs when you open the Clusters view and again on `ctrl+r`, never at startup, and
it runs at most one command: the tool's `version`. It is forgotten when you switch context or
change the container engine in the configuration.

## The Clusters view

Open it with `:clusters` or `:k8s` (there is no `:kind` command: it is an unknown command). It lists the local
Kubernetes clusters the tool knows on the container engine in use, whether DevDesk created them or not. For now the
view lists, creates, stops, starts and deletes clusters, and `Y` copies a line that makes kubectl use a cluster ([Using a cluster with kubectl](#using-a-cluster-with-kubectl)). Press `→` on a cluster to see its nodes (below), `esc` or `←` to go back.

| Column | Meaning |
|---|---|
| (first) | The state as a glyph: the cluster's own icon when every node runs, `⊖` when none does, `⊗` when only some do, `◌` when the tool lists the cluster with no node |
| Name | The name of the cluster |
| Origin | `DevDesk` when a kubeconfig that DevDesk writes (`devdesk-<name>.yaml` in `~/.kube`) stands there, `other` when there is none, `-` when it could not be looked at. DevDesk only checks that the file exists, it never opens it. Origin is not a proof of who created a cluster: anyone can create a file of that name |
| Nodes | How many nodes run, over how many the cluster has: `3/3 running` |
| State | `running` (every node runs), `stopped` (none does) or `partial` |

The header shows how many clusters are on screen, how many of them are running, and, on the `Tool` line, the version of the tool,
followed by `(untested)` (`!` on a narrow terminal) when it is not one of the tested versions.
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
cluster stopped from another view still shows as running until the next read. `N` creates a cluster (next section). `Y` opens a choice of two lines to paste in a terminal, built from the path of the kubeconfig DevDesk wrote for the selected cluster ([Using a cluster with kubectl](#using-a-cluster-with-kubectl)): only that path, never the
content of the file, which DevDesk does not open. It is greyed when no cluster is selected or when DevDesk has no kubeconfig for it, and a path that
could not be pasted safely (a new line, a control character) is refused. `D` deletes the selected cluster (see [Deleting a cluster](#deleting-a-cluster)); a greyed key says why in the footer when it is pressed. When the container engine is
missing, stopped or refusing access, the table is empty and the footer shows the same sentence as the Containers view.

### In the container list

The Containers view (`:containers`) knows which containers are the nodes of a cluster: with a node selected, the footer says
`Node of cluster 'dev'`. A container counts as a node only because of the label the cluster tool puts on it, never because of its
name, its image or its network, so a container that merely looks like a node is not one. The label is read from the list the view
already asks the engine for, so this costs no extra call. If the engine refuses that field, the list is read without it, the view
recognizes no node, and the log says so once. An image can carry the same label: DevDesk then treats that container as a node, as the
cluster tool would, and protects that container too.

A node is deleted with its cluster, from `:clusters`, so the Containers view keeps its hands off it:

- `D` is greyed on a node and says `Node of cluster 'dev' — delete the cluster from :clusters`. A selection made only of nodes is greyed too.
- `D` on a selection, or on all the containers of a Compose project, deletes the others and leaves the nodes: the confirmation says
  `1 skipped (cluster node)`.
- `P` (prune) leaves the stopped nodes alone and says how many it kept (`2 cluster nodes kept`). With nothing else to remove it says
  `Nothing to prune — 2 cluster nodes kept`.
- `K` still stops, restarts, pauses or kills a node, because it is your machine, but its confirmations say that the container is a node of
  which cluster, and an action on several containers says how many of them are nodes.

If the engine refuses the label field, the view cannot tell a node from another container. It then greys nothing, and the confirmations of
`D` and `P` and of an action on several containers say `Cluster nodes cannot be recognized right now — check the list before you confirm.`

Only the label decides. A container named like a node, from the node image but without the label, is deleted like any other. A container that
carries the label is protected whatever its name: an image can set it, and DevDesk accepts that (the cluster tool would count it as a node too).
`docker` or `podman` on the command line remain available.

## Creating a cluster

Press `N` in the Clusters view to open the creation form. The form is the confirmation: it shows everything that will happen,
and only its `Create` button starts a creation. There is no second question after it.

`N` is greyed, with its reason in the footer, when this machine cannot create a cluster: see [What each message means](#what-each-message-means).
It also says `The cluster tool is still being detected` until the detection has answered.

### What the form shows

| Line | Meaning |
|---|---|
| Profile | What the cluster is made of. Cycle with `←` and `→` when there are several, `(2 of 3)` says where you are |
| Workers | How many worker nodes the cluster gets, 0 to 3. Cycle with `←` and `→` ([Workers](#workers)) |
| Kubernetes | The Kubernetes version of the cluster. Cycle with `←` and `→`, `(1 of 4)` says where you are ([Kubernetes version](#kubernetes-version)) |
| Routing | `None` (the default), `Gateway API` or `Ingress`. Cycle with `←` and `→` ([Routing with Gateway API](#routing-with-gateway-api), [Routing with Ingress](#routing-with-ingress)) |
| HTTP port, HTTPS port | The two ports of this machine, 8081 and 8443 to start with. Shown with `Gateway API` and `Ingress` |
| Name | The name of the cluster. It is text: every letter, `?` and `D` included, goes into it |
| What will be created | What the creation will do, in groups ([What will be created](#what-will-be-created)) |
| Warnings | What to know before you accept, one bullet per warning. The section is not shown when there is none |
| Button | `Create`, or `Create anyway` when there is at least one warning. It reads `Checking the profile...` and does nothing until the checks are back. It is greyed when a [registry directory](#private-registry-or-mirror) is missing or is not a directory, or a [routing port](#ports) is refused; the reason is then written under it |

Move between the stops (Profile, Workers, Kubernetes, Routing, the two ports when they are shown, Name, button) with `↑` and `↓`. `enter` moves to the next stop and, on the button, creates.
`esc` closes the form from any stop and creates nothing. `pgup` and `pgdown` scroll a form taller than the terminal; a line at the top or the bottom
says what is hidden, for example `2 warnings and Create below`. The form works with the keyboard only: it has no mouse support, by choice.

The content is at most 100 cells wide. A long value, a path for example, wraps onto the next line and is never shortened, so what you read is the real value.

### What will be created

The summary is grouped under titles. The `Cluster tool` and `Time` lines come last, under no title.

| Group | Lines |
|---|---|
| Cluster | `Nodes`. `Kubernetes`, only when the field shows no version number (`From profile` or `Cluster tool default`). With a routing, a `Gateway API` or `Ingress` line. `Stop, start`, only for a layout of several nodes that `K` cannot stop |
| Images | One line or more per image, with no label: the node images, then the controller image of a routing. An image that several nodes share is listed once, with their number. A long reference takes several lines, never shortened |
| Ports on this machine | `API server`. With a routing, `HTTP` and `HTTPS`. `From profile`, the ports the profile publishes, or `none` |
| Files | `Kubeconfig`, `Mounts` (or `none`) and, when the profile has some, `Registries` |

### The default profile

The first profile is always `Default profile`: one control-plane node, an API server on a free port of the loopback address, no port, no mount.
Its `Workers` field starts at 0. On a tested version of the tool, its node image is the newest Kubernetes version offered, pinned by digest.
On any other version it names no image, and the tool picks one. DevDesk generates it when the form opens and never saves it.

Your own profiles live in the configuration, under `kubernetes.profiles`, and come after it. A profile that is not valid is not offered, and the form says how
many were left out; the configuration view tells why. The `?` help of the Clusters view says where to write your own.

A profile lists its nodes under `kubernetes.profiles[].nodes[]`, each with a role, `control-plane` or `worker`. A profile that
lists nodes needs at least one control plane. The control planes always come from the profile; the form changes only the workers.

### Workers

The `Workers` field starts at the number of workers of the profile. Change it with `←` and `→`: it goes from 0 to 3 and wraps around.

- The change applies to the cluster you create only. DevDesk never writes it to the configuration, and changing the profile resets the field.
- With 0 workers on a profile of one control plane, the single node also runs the workloads. This is what the default profile does.
- A worker you add takes the node image of the control plane. A worker the profile already lists keeps its own.
  A version chosen in `Kubernetes` applies to every node, these included.
- A profile with several control planes, or more than 3 workers, is created as written. The field is greyed and reads
  `(set by the profile)`, and `←` or `→` says `The profile has several control-planes: its nodes are set in the configuration` or
  `The profile has more than 3 workers: its nodes are set in the configuration`.

With more than one node, the `Time` line reads `longer with several nodes (not measured); waits up to 5 min for it to be ready`.
For a cluster that cannot be stopped, a `Stop, start` line reads `not available for several control planes; K offers Delete cluster` or `not available for 5 nodes yet; K offers Delete cluster` (with the number of nodes).
Creations were timed on a small test machine only: how long one takes with more nodes on yours is not known.

### Kubernetes version

The `Kubernetes` field offers the versions published for the version of the cluster tool on this machine, newest
first. Change it with `←` and `→`; it wraps around. Each version is a node image pinned by digest, as published in
the release notes of that tool version. DevDesk does not offer the images of another tool version.

| Cluster tool version | Kubernetes versions, newest first |
|---|---|
| 0.33.0 | 1.37.0, 1.36.4, 1.35.8, 1.34.11 |
| 0.32.0 | 1.36.1, 1.35.5, 1.34.8, 1.33.12 |

DevDesk's lab tests created a cluster of each of these versions, on Docker and on Podman.

- **Where the field starts.** On a profile that names its own node image, `From profile`, which keeps the images of
  the profile. On any other profile, the default one included, the newest version. A profile that names no image is
  therefore pinned to the newest version; it is the version the tool would pick by default.
- **What a choice does.** It sets the image of every node of the cluster you create, even nodes for which the profile
  names another. DevDesk never writes it to the configuration, and changing the profile resets the field.
- **The summary.** When the field shows a version number, the summary has no `Kubernetes` line: the field says it.
  With `From profile` the line reads `1.36.4, from the profile` when every node names that very image of the table,
  and `from the profile` otherwise. The `Images` group shows the full reference.

To create a cluster at Kubernetes 1.35.8 with the tool at 0.33.0: press `N`, press `↓` until the cursor is on
`Kubernetes`, press `→` twice, then go down to `Create` and press `enter`.

An image that is not on this machine yet is downloaded at creation, about 1 GB. To do without the network, see
[Preparing the node image offline](#preparing-the-node-image-offline).

Your `kubectl` supports one minor version of difference with the cluster. An older cluster may need an older
`kubectl`: for example, a 1.37 `kubectl` is outside that range for a 1.34 cluster.

#### When the field is greyed

The field is dim, the reason is written under it, and `←` or `→` says it in the footer. You can still create the
cluster: the profile decides (`From profile`), or else the tool (`Cluster tool default`: the `Kubernetes` line reads
`chosen by the cluster tool`, and the `Images` group `node image chosen by the cluster tool`).

| Reason | Why |
|---|---|
| `Kubernetes versions are offered only when the version of the cluster tool can be read` | The tool did not say its version. Press `ctrl+r` in the Clusters view to ask again |
| `Kubernetes versions are offered only for a tested version of the cluster tool` | The version found is not one of the table above. Install one of them to choose |
| `There is only one Kubernetes version for this cluster tool` | There is nothing to cycle through |

### Profiles of several nodes

One control plane and two workers:

```yaml
kubernetes:
  profiles:
    - name: team
      nodes:
        - role: control-plane
        - role: worker
        - role: worker
      ports:
        - host_port: 8080
          node_port: 30080
```

Three control planes:

```yaml
kubernetes:
  profiles:
    - name: ha
      nodes:
        - role: control-plane
        - role: control-plane
        - role: control-plane
```

A node image from an internal registry. Replace the reference and the digest with yours:

```yaml
kubernetes:
  profiles:
    - name: internal
      nodes:
        - role: control-plane
          image: registry.example.com/platform/node:v1.0.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
        - role: worker
          image: registry.example.com/platform/node:v1.0.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
```

The form warns `Node image comes from the registry 'registry.example.com', outside the default node image repository`. It is a
warning, not a refusal. The examples that name no image start on the newest [Kubernetes version](#kubernetes-version), pinned by
digest. On a tool version that was not tested, their nodes get the default of the cluster tool, which DevDesk does not treat as
pinned, and the form warns about that.

Limits of a profile of several nodes:

- From two control planes, a cluster name has at most 40 characters.
- Ports and mounts go to the first control plane only.
- `K` stops and starts the cluster only with one control plane and up to 3 workers ([Stopping and starting a cluster](#stopping-and-starting-a-cluster)).
- The memory warning counts about 0.5 GiB for each node beyond the first. This figure is an estimate, not a measurement.
- An even number of control planes gets a warning: `2 control-planes give etcd no more fault tolerance than 1 — use an odd number`.

### Private registry or mirror

A profile can tell the nodes how to reach a private registry or a mirror. You write one directory per registry on this
machine, and DevDesk mounts it read-only on **every** node, control planes and workers, where the node's runtime reads it.
DevDesk adds no patch to the runtime configuration.

#### What you need

- A directory on the machine of the container engine for each registry, holding what the node's runtime reads:
  `hosts.toml`, and your CA certificate if the registry uses one.
- A registry or mirror that the nodes can reach. `localhost` inside a node is the node itself, not your machine.

#### Steps

1. Create one directory per registry, and write its `hosts.toml`. For a Docker Hub mirror, in `~/certs/hub`:

    ```toml
    server = "https://registry-1.docker.io"

    [host."https://mirror.corp.example:5000"]
      capabilities = ["pull", "resolve"]
      ca = "ca.crt"
    ```

    For a private registry, in `~/certs/corp`:

    ```toml
    server = "https://registry.corp.example:5000"

    [host."https://registry.corp.example:5000"]
      capabilities = ["pull", "resolve"]
      ca = "ca.crt"
    ```

    Drop the `ca` line if the certificate comes from a public authority.

2. **Copy** `ca.crt` into the directory. Do not link to a file outside it, the system certificate store for example:
   only the directory is mounted, so the link leads nowhere inside the node.

3. Name the directories in a profile, under `registries`:

    ```yaml
    kubernetes:
      profiles:
        - name: corp
          registries:
            - host: docker.io
              config_dir: ~/certs/hub
            - host: registry.corp.example:5000
              config_dir: ~/certs/corp
    ```

4. If you use a proxy, **add your mirror or registry to `NO_PROXY` yourself**. DevDesk passes your proxy variables to the
   nodes as they are and does not exclude the hosts of `registries`.

5. Press `N`, choose the profile, check the `Registries` line, and create the cluster.

On Windows, `config_dir` is a drive path, written in the same place of the profile (not run on a Windows machine):

```yaml
registries:
  - host: registry.corp.example:5000
    config_dir: 'C:\Users\me\certs\corp'
```

#### The fields

| Field | Rule |
|---|---|
| `host` | A lowercase host name or IPv4 address, with an optional port from 1 to 65535. No IPv6 address, no `_default`, no wildcard. `registry:443` and `registry` are two different entries |
| `config_dir` | An absolute path (`~/` is expanded) without control characters and without `:`, except the drive letter on Windows. On Windows, a path on a local drive |

A profile lists at most 16 registries, each host once. A profile that breaks a rule is not offered, as for any other field. The creation also
refuses a profile that has one of its own `mounts` on the same node path as a registry
(`A mount of the profile already uses the node path of this registry`).

#### What DevDesk does with the directory

DevDesk never opens, lists or follows it: it only looks at what is at the path. The nodes get the whole directory. A
credential you put in `hosts.toml`, such as an `Authorization` header, can be read by anyone who can get into a node.

| The form says | What it means | `Create` |
|---|---|---|
| `The configuration directory of registry '<host>' does not exist — the creation will be refused` | Create the directory, close the form with `esc` and press `N` again | Greyed: `Configuration directory of a registry does not exist` |
| `The configuration directory of registry '<host>' is not a directory — the creation will be refused` | The path is a file, or goes through one | Greyed: `Configuration directory of a registry is not a directory` |
| `The configuration directory of registry '<host>' is a link — DevDesk did not check where it leads` | The engine follows the link | `Create anyway` |
| `The configuration directory of registry '<host>' belongs to another user — with a rootless engine the nodes may not be able to read it` | Not said on Windows | `Create anyway` |
| `DevDesk cannot check the configuration directory of registry '<host>'` | For example a parent directory you cannot enter | `Create anyway` |
| `Registry directories were checked with the node images DevDesk lists; this node image was not checked` | A node names an image that is not one of the [Kubernetes versions](#kubernetes-version) offered, or no image | `Create anyway` |

The refusal exists because a missing directory is not harmless: Docker running as root creates it on your machine, owned
by root, and Podman without root fails the creation. A directory that holds sensitive files gets the same warning as a
sensitive mount.

#### Check that a pull goes through the mirror

DevDesk does not check this after the creation. A wrong `hosts.toml` or a host that does not match the image reference
gives no error: the runtime falls back to the `server` address. Pull an image on a node (here the cluster `dev`, with
`docker` or `podman`), then look for the request in the log of your mirror:

```sh
docker exec dev-control-plane crictl pull docker.io/library/busybox:1.37
```

In the lab, a Docker Hub mirror logged the requests of the node with `?ns=docker.io`.

#### Limits

- Measured on Linux only, with Docker running as root and Podman without root. **Not measured:** Docker Desktop (Windows
  and macOS), Windows paths, SELinux hosts, Podman running as root, and a mirror that asks for credentials.
- DevDesk does not handle registry credentials.
- DevDesk sets no SELinux relabel on the directory, as for the other mounts of a profile.
- A `config_dir` that is a link is only warned about.
- A directory removed between the check and the start of the creation is not caught.
- A mount of your own on a parent or a child of the node path of a registry (`/etc/containerd/certs.d`, or a folder
  inside the registry's) is not refused.
- When the container engine fails, its message, which can hold the path of the directory, may be written to the log, as
  for the other mounts.
- The other warnings, the one about a node image from another registry included, are unchanged.

#### Troubleshooting

| You see | What to do |
|---|---|
| `Create` is greyed | The footer names the reason: create the directory, or fix the path, then reopen the form |
| `Configuration directory cannot contain ':'` | Move or rename the directory: the engine reads `:` as a separator |
| The pull does not reach the mirror | Check that `host` is exactly the host of the image reference, that the node can reach the mirror, and `NO_PROXY` |
| A certificate error on a pull | Check that `ca.crt` is a real file in the directory, not a link to a file elsewhere |

### Preparing the node image offline

A node image can be loaded from a file on a machine that cannot reach the registry. **Not tested by DevDesk.**

1. On a machine that can reach the registry, save the image:

    ```sh
    docker pull registry.example.com/platform/node:v1.0.0
    docker save -o node.tar registry.example.com/platform/node:v1.0.0
    ```

2. On the machine of the engine, load it, with the same engine and the same user as DevDesk:

    ```sh
    docker load -i node.tar      # or: podman load -i node.tar
    ```

3. Write the reference in the profile, under `nodes[].image`, for each node.

Risk: a loaded image may have no registry digest. A profile that names it by digest may then make the cluster tool try to pull it,
and fail offline. In that case, name it by the tag it was loaded under. The form then warns
`Node image 'registry.example.com/platform/node:v1.0.0' is not pinned by a digest`.

### The name

The name starts as the first free one for the profile: `dev`, `dev-2`, and so on. Once you type, it stays as you wrote it. A name is refused, in the footer
and underlined, when:

- it does not follow the rule for new names: 1 to 49 characters, a lowercase letter first, then lowercase letters, digits and `-`, not ending with `-`;
- it is too long for the profile: the limit is 49 characters with one control plane and 40 from two control planes (workers are not counted);
- a cluster of that name is listed or is being created;
- a kubeconfig of that name is still in `~/.kube` and DevDesk did not leave it empty: it may hold credentials, so DevDesk does not touch it. Choose another name.

The kubeconfig of the cluster is `~/.kube/devdesk-<name>.yaml`. The form shows it, in full, as you type the name.

### Warnings

Warnings do not block anything: they are what you accept with `Create anyway`. One case is different: a [registry directory](#private-registry-or-mirror) that is missing or is not a directory is warned about and also greys `Create`. Examples: a node image that is not pinned by digest, a port open to the network,
a mount of a sensitive directory of this machine.

If a host port a profile publishes is already taken, the form says by whom, port by port, right after the warning about the address the port listens on: `Port 8080 is already used by cluster 'dev'` (a node of a cluster in the list), `Port 8080 is DevDesk's proxy port (network.proxy_port)`, or `Port 8080 is already in use on this machine` (some other program; DevDesk does not say which). A port with no address listens on `127.0.0.1`, and the check follows the same rule as the launch form: a program listening on every address holds the port for each of them. This is a warning and not a refusal, because it is a snapshot: the list of clusters dates from its last read, and programs start and stop. A stopped cluster still holds its ports: starting it again would conflict, so the form warns about them too. Two clusters created at the same moment with the same port are not told apart. If the port is still taken when you create the cluster, the creation fails quickly and leaves nothing behind. The machine is not checked when the container engine is not on it (a remote engine), and if the list of this machine's sockets cannot be read in time the form says nothing about it; the clusters and the proxy port are still checked.

If a proxy variable carries credentials, they are copied into the cluster node, where anyone who can inspect the node or list this machine's processes can read
them. This warning comes first. To avoid it, create the cluster from a shell where the proxy variables carry no credentials.

If a proxy variable points at this machine (`localhost`, `127.0.0.1` or another loopback address), the form says which variable and which address. The cluster nodes
are containers with a network of their own, so that address is theirs, not this machine's: the cluster is created, but images pulled inside the cluster may fail.
Use a proxy address the nodes can reach. DevDesk passes the proxy to the cluster as it is. The cluster tool adds the cluster's own addresses (its node network,
its services and pods, the node names) to the list of hosts the nodes do not send through the proxy, so you do not need to write them.

If two or more clusters are already running, the form says how many (`2 clusters are already running — memory and CPU may run short`). If the container engine's memory,
less what the engine itself uses and what the clusters already running, those being created and the new one need, would leave less than 1 GiB free, the form says so
(`The engine has 2.5 GiB of memory and 2 clusters already run: a new one may leave less than 1 GiB — the creation may fail or slow this machine down`). Both are
warnings, not refusals: there is no limit on the number of clusters, and you can still create one with `Create anyway`. The figures come from a small test machine with
idle one-node clusters (about 0.5 GiB each on top of the engine, 0.5 GiB for the engine, 0.7 GiB for the one being created), so a cluster that runs workloads needs
more.

Each node beyond the first of a cluster, the new one or one already there, adds about 0.5 GiB. This is an estimate, not a measurement of your machine.
For a new cluster of several nodes, the sentence is for example
`The engine has 2.0 GiB of memory and no cluster runs yet: a new cluster of 3 nodes may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down`.
The warnings follow the `Workers` field. A sentence that applies to several nodes is shown once. The memory is the total the container engine reports, which is the remote machine's when the engine is remote; it is read when the page opens and again with `ctrl+r`.
If the engine does not say, there is no memory warning.

### The cluster tool line

The `Cluster tool` line of the creation form shows the path and the version of the tool found on this machine. It is data, read from your machine, so it may contain the name
of the tool. It is not a label of DevDesk.

### While it runs

`Create` closes the form and the creation goes to the background: you can leave the Clusters view. With one node, it usually takes 1 to 2 minutes. The time
covers the node image when it has to be pulled, up to 15 minutes in all (20 with a routing, [Gateway API](#routing-with-gateway-api) or [Ingress](#routing-with-ingress)); the tool waits up to 5 minutes for the cluster to be ready.

- Only one cluster operation runs at a time. A second creation waits, and the footer says `Waiting to create cluster 'dev' — another cluster operation runs first`.
- While one runs, the footer says `Creating cluster 'dev' — 1m12s · runs in the background, see :jobs`. The time moves by itself. `:jobs` lists the creation as `provision`.
- A creation can be stopped from `:jobs` with `K`, waiting or running: see [Cancelling a creation](#cancelling-a-creation). Quitting DevDesk does not stop one that has started.
- Two creations of the same name at once are refused: the form underlines the name with `A cluster named 'dev' is already being created`.

### The result

- **Success**: `Cluster 'dev' is ready — Y copies the KUBECONFIG export`, where `Y` offers the lines of [Using a cluster with kubectl](#using-a-cluster-with-kubectl), and the cursor goes onto the new cluster once the list has been read again.
- **Failure**: `Failed to provision cluster 'dev' — <reason>`. The reason is one fixed sentence, for example `A port the cluster needs is already in use`.
  The footer message lasts a few seconds, then DevDesk says it again in the footer until you press a key, so you do not miss it when you were in another view.
  The details are in the log.
- **Timeout**: `The cluster did not become ready in time; it was left in place`. The cluster exists but is not ready. Look at it in the list, or choose another name to try again.

After a failure the list is read again, since a failed creation can leave nodes behind. When nodes may still appear, it is read once more 30 seconds later.

### Cancelling a creation

Press `K` on the creation in `:jobs` (open `:jobs`, select the run of type `provision`). There is no confirmation: the key stops the creation, and the footer says what it does.

- **While it waits** for its turn, the creation is cancelled and nothing is started or deleted.
- **While it runs**, the footer says `Cancelling — removing anything it made: cluster 'dev'`. DevDesk stops the cluster tool, then deletes what the creation had made: the nodes,
  and the kubeconfig `~/.kube/devdesk-<name>.yaml` it had written. DevDesk then waits about 10 seconds and reads the list, because on Docker a node can still appear a few seconds after the deletion (the cluster tool leaves a process that finishes creating it); if the name is listed, it deletes again. All this takes about 10 seconds longer than the deletion alone, the cluster operations that wait stay behind it, and the run reads `stopping` in the `State` column until it is over,
  then `cancelled`. `K` is greyed on a run that is already stopping (`This run is already stopping`): the deletion is not cut a second time.
- **If that deletion fails**, or if the cluster is still listed after the second try, or if the list cannot be read to check, the run reads `cancelled, partial` and says `May be partially deleted; delete it from :clusters`. Something of the cluster may be left: a node, or a kubeconfig.
  Finish it by hand: open the Clusters view, press `ctrl+r` if the cluster is not listed, select it and press `D` (see [Deleting a cluster](#deleting-a-cluster)); deleting again is safe. If the Origin column
  shows a dash, DevDesk could not tell who made it: check the name before you type it.
- **In the Clusters view** the footer says what happens, whichever view you were in when you pressed `K`; see [What the Clusters view says](#what-the-clusters-view-says-about-a-cancellation) below.
- A creation that stops because its **time ran out** (15 minutes, 20 with a routing) is not cancelled by you and is never deleted for you: it is left in place, as [The result](#the-result) says.
- A creation whose result was already in when `K` was processed (you pressed `K` before the result was read) is kept: the run reads `cancelled`, the cluster is listed, and the footer says it was created before the cancellation arrived. Delete it with `D` if you do not want it.
- If the tool had already failed by itself when you pressed `K` (for example because the name was taken at the same time by someone else), you see that failure and nothing is deleted.
- Limits: the compensation runs on the engine the creation started on, even if you change `app.container_engine` meanwhile (the list then shows the new engine, so a cluster may seem missing: `ctrl+r` after switching back); two DevDesk windows (or the tool's own command line) do not wait for each other: if someone else creates a cluster of the same name in the few seconds before yours starts, and you cancel before the tool noticed it, the deletion that follows removes that cluster too, because stopping the tool does not tell whether it had seen the conflict. Cancel from one place at a time: the same applies during the 10-second check, so a cluster of that name made by someone else in the meantime is deleted by the second try, with its kubeconfig `~/.kube/devdesk-<name>.yaml`. If you quit DevDesk while it checks, the check stops, and a node that appears late stays: `ctrl+r` in the Clusters view lists it and `D` deletes it. DevDesk checks once, about 10 seconds after the first deletion, and tries twice: a node that appears later than that, or on a slower engine than the one measured, is left, and the list read 30 seconds later shows it: press `D` again if one shows up. The wait was measured on Docker and on rootless Podman, one version of each.
- The MCP server cannot stop a creation that has started: it refuses with `job N is a cluster creation that has started: it cannot be stopped from here — stop it from the :jobs view in DevDesk`.
  It can stop one that is still waiting.

After a cancellation the list is read again at once, and again 30 seconds later: the engine may still be removing nodes the tool had begun.

#### What the Clusters view says about a cancellation

The Clusters view has no key to cancel: it tells you what is going on and what is left. Some of these sentences stay in the footer, others are short messages. The ones that describe a state stay: the `Cancelling…` line until the creation has stopped, and the `may be partially deleted` and `came back` sentences until you press a key (they come back after a view change or an engine that did not answer, so you do not miss them). `Cancelled the creation of cluster…` and `…was created before the cancellation arrived…` are ordinary Info messages that disappear after about 3 seconds, like `Cluster 'dev' is no longer listed`.

| The footer says | What it means, and what to do |
|---|---|
| `Cancelling the creation of cluster 'dev' — 6s · removing anything it made` | You pressed `K`. The time counts from the key. `D` on that cluster is greyed with `This cluster's creation is being cancelled — wait for it to end` until it is over |
| `Cancelled the creation of cluster 'dev'` | It was stopped and nothing is left. Nothing to do |
| `Cluster 'dev' may be partially deleted — press D to finish` | The deletion that follows a cancellation failed and `D` is available on the listed cluster: press `D`, then type the name |
| `Cluster 'dev' may be partially deleted — press ctrl+r, then D on it` | The cluster is not listed yet: read the list again with `ctrl+r`, then press `D` on it |
| `Cluster 'dev' may be partially deleted — delete it once D is available` | `D` is greyed for now (another deletion of that name, the cluster tool or the engine not answering): wait, the footer or the header says why |
| `The kubeconfig of cluster 'dev' is not private to you — DevDesk left it as it was` | DevDesk will not delete a kubeconfig other users could read or change: fix its owner and mode, or move it, then delete the cluster |
| `Cluster 'dev' came back after the cancellation — press D to delete it` | The engine finished a node after the cleanup, and the first list that was read successfully from 30 seconds after the cancellation on shows the cluster again. Press `D` to delete it (`delete it once D is available` when `D` is greyed) |
| `Cluster 'dev' was created before the cancellation arrived — D deletes it` | The creation had finished when `K` was processed, so the cluster is kept. Press `D` if you do not want it (`delete it once D is available` when `D` is greyed) |

If the engine cannot be asked, the footer says so first, and the sentence about what is left comes back when it answers.

### Troubleshooting

| You see | What to do |
|---|---|
| `N` is greyed | Read the reason in the footer: see [What each message means](#what-each-message-means) |
| `The profile is still being checked` | Wait for the button to read `Create` or `Create anyway` |
| The name is underlined | The footer says why: rule, length, a cluster or a creation of that name, or a kubeconfig left in `~/.kube` |
| `Cluster 'dev' is not listed, but a kubeconfig of that name is still on this machine — DevDesk left it as it was; choose another name` | A file `~/.kube/devdesk-<name>.yaml` holds more than an emptied kubeconfig. Move it yourself or use another name |
| `A port the cluster needs is already in use` | Another process holds a port the profile publishes. Change the port in the profile, or stop the process |
| `The cluster did not become ready in time; it was left in place` | Wait and press `ctrl+r`, or choose another name |
| `cancelled, partial` in `:jobs` | The deletion that follows a cancelled creation failed. In the Clusters view, `ctrl+r`, then `D` on the cluster, as [Cancelling a creation](#cancelling-a-creation) says |

## Routing with Gateway API

DevDesk can install [Gateway API](https://gateway-api.sigs.k8s.io/) in the cluster it creates, so that you reach your
services over HTTP from this machine. In the creation form, set `Routing` to `Gateway API`.

### Prerequisites

- A profile with a single control plane that publishes neither node port 80 nor 443.
- Two free ports on this machine.
- The nodes must be able to pull the controller image from `docker.io` ([Registries and offline use](#registries-and-offline-use)).

### Steps

1. Press `N` in the Clusters view.
2. Go down to `Routing` and press `→`. Two fields appear: `HTTP port` and `HTTPS port`.
3. Keep 8081 and 8443, or type other ports.
4. Go to the button, then press `enter`.

The choice and the ports are never saved, and a change of profile resets them. In `What will be created`, the form adds:

- a `Gateway API` line in `Cluster`;
- the controller image in `Images`, followed by `(through registry docker.io of the profile)` when the profile has a registry for `docker.io`;
- an `HTTP` and an `HTTPS` line in `Ports on this machine` (the second says `(needs a certificate you configure)`);
- the time the install adds, on the `Time` line.

That time was about 10 seconds to 1 minute, image pull included, on a test VM.

### What is installed

The files are part of DevDesk: the form and the view download nothing. DevDesk applies them inside the cluster's node.

| What | Detail |
|---|---|
| Gateway API definitions | v1.7.1, Standard channel |
| Controller | Traefik v3.8.3, one pod on the control plane, in the namespace `devdesk-traefik`. The image is pinned by digest |
| GatewayClass | `traefik` |
| Gateway | `default/traefik`, one HTTP listener on port 80, open to routes of every namespace |

There is no load balancer and no Service in front of the controller: it takes ports 80 and 443 of the node.

### Ports

| Port of this machine | Default | Port of the node |
|---|---|---|
| HTTP port | 8081 | 80 |
| HTTPS port | 8443 | 443 |

Both are published on `127.0.0.1` only. The default is 8081 because 8080 is DevDesk's default `network.proxy_port`.

### Expose an application over HTTP

The commands below use a cluster named `dev` and the default ports. Change them if you chose others.

1. Save this as `example-app.yaml`:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata: {name: whoami, namespace: default}
spec:
  selector: {matchLabels: {app: whoami}}
  template:
    metadata: {labels: {app: whoami}}
    spec:
      containers: [{name: whoami, image: "docker.io/traefik/whoami:v1.11.0", ports: [{containerPort: 80}]}]
---
apiVersion: v1
kind: Service
metadata: {name: whoami, namespace: default}
spec: {selector: {app: whoami}, ports: [{port: 80}]}
```

2. Save this as `example-httproute.yaml`:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {name: whoami, namespace: default}
spec:
  parentRefs: [{name: traefik}]
  hostnames: [whoami.localhost]
  rules: [{backendRefs: [{name: whoami, port: 80}]}]
```

3. Apply both, then call the service (see [Using a cluster with kubectl](#using-a-cluster-with-kubectl)):

```sh
kubectl --context kind-dev apply -f example-app.yaml -f example-httproute.yaml
kubectl --context kind-dev rollout status deployment/whoami
curl -H 'Host: whoami.localhost' http://127.0.0.1:8081/
```

The application answers with the details of the request. The route can take a few seconds to be served.
A route in another namespace names the Gateway with `parentRefs: [{name: traefik, namespace: default}]`.

### Serve HTTPS with your own certificate

DevDesk creates **no certificate and no HTTPS listener**. You add a second Gateway with your certificate.

A listener of yours declares port **80** or **443**, the ports of the node, never the port of this machine. A listener on
8443 is refused: its status reads `PortUnavailable`.

1. Make a test certificate and put it in a Secret named `my-tls`, in `default`:

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj '/CN=whoami.localhost' \
  -addext 'subjectAltName=DNS:whoami.localhost' -keyout tls.key -out tls.crt
kubectl --context kind-dev create secret tls my-tls --cert=tls.crt --key=tls.key
```

2. Save this as `example-tls-gateway.yaml`:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: my-https, namespace: default}
spec:
  gatewayClassName: traefik
  listeners:
    - name: https
      protocol: HTTPS
      port: 443
      tls: {mode: Terminate, certificateRefs: [{name: my-tls}]}
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {name: whoami-tls, namespace: default}
spec:
  parentRefs: [{name: my-https}]
  hostnames: [whoami.localhost]
  rules: [{backendRefs: [{name: whoami, port: 80}]}]
```

3. Apply it, then call the service:

```sh
kubectl --context kind-dev apply -f example-tls-gateway.yaml
curl --cacert tls.crt --resolve whoami.localhost:8443:127.0.0.1 https://whoami.localhost:8443/
```

### What to know about access

- The controller can read **every Secret of the cluster**, in every namespace.
- Other containers on the network of the nodes can reach ports 80 and 443 of the node.

### Registries and offline use

The only image the install adds is the controller's, about 65 MB, pulled from `docker.io` **inside the node**. If the
profile has a [registry](#private-registry-or-mirror) for `docker.io`, the pull goes through it. If the profile has
registries and none serves `docker.io`, the form warns: `The Gateway API image comes from docker.io, which no registry of the profile serves`.

Without a mirror, a node that cannot reach `docker.io` cannot install Gateway API. The
[offline procedure for the node image](#preparing-the-node-image-offline) does not cover this image.

### When the form stops you

| The form says | What it means and what to do |
|---|---|
| `Gateway API needs a profile with a single control plane` | `Routing` is greyed. Choose another profile |
| `The profile already publishes node port 80 or 443, which Gateway API needs` | `Routing` is greyed. Choose another profile, or remove that port from yours |
| `HTTP port: The profile already publishes this host port` (or `HTTPS port:`) | Type another port in that field |
| `The HTTP and HTTPS ports must differ` | Type another port |
| `HTTP port: Port must be a number from 1 to 65535` (or `HTTPS port:`) | Correct that field |

A refused port greys `Create`, and the reason is written under the button. Press `enter` on the button to underline the field.

These are warnings, and `Create anyway` stays offered:

- A port already held, with the same sentences as for a profile port ([Warnings](#warnings)).
- `Port 80 is below 1024: an engine running without root may not be allowed to publish it` (with your port). DevDesk only
  detects a rootless engine with Podman.

### If the install fails

The cluster is kept, and DevDesk does not report it as ready. To retry, delete it with `D`, then create it again. DevDesk
does not install Gateway API on an existing cluster, update it or remove it.

| `:jobs` says | What to check |
|---|---|
| `The cluster is ready, but Gateway API was not installed: its image could not be pulled` | The node's access to `docker.io` or to your mirror, and `NO_PROXY` |
| `The cluster is ready, but Gateway API was not installed: it did not become ready in time` | The memory of the engine, then retry |
| `The cluster is ready, but Gateway API was not installed: the container engine could not be reached` | Start the engine, then retry |
| `The cluster is ready, but Gateway API was not installed: check logs` | The cause is in the log |
| `The cluster is ready and Gateway API is installed, but the HTTP port did not answer` | Everything is installed. Try the port again, and check what holds it on this machine |

The footer says the same in a shorter form, for example `'dev' is ready, Gateway API not installed: its image could not be pulled`.
If the cluster itself is not ready in time, nothing is installed and the footer says `'dev' left in place, not ready in time: Gateway API not installed`.

`K` in `:jobs` during the install is a [cancelled creation](#cancelling-a-creation): what was made is deleted.

With Docker Desktop or a remote engine, DevDesk does not try the HTTP port after the install. Try it yourself.

### Limits

- Tried on Linux, with Docker running as root and Podman without root. **Not tried:** Docker Desktop (Windows and macOS),
  WSL2, arm64, SELinux hosts, Podman running as root.
- Stop and start were checked with one control plane and one worker, not with a single node.

## Routing with Ingress

DevDesk can install an [Ingress](https://kubernetes.io/docs/concepts/services-networking/ingress/) controller in the
cluster it creates, so that your `Ingress` objects answer on this machine. In the creation form, set `Routing` to `Ingress`.

The prerequisites and the steps are those of [Gateway API](#prerequisites), with `→` pressed until `Routing` reads
`Ingress`. Switching between `Gateway API` and `Ingress` keeps the ports you typed. In `What will be created`, the form
adds an `Ingress` line in `Cluster`, the controller image in `Images`, `HTTP` and `HTTPS` lines in
`Ports on this machine`, and the time the install adds.

### What Ingress installs

The files are part of DevDesk, and DevDesk applies them inside the cluster's node. No Gateway API definition is installed.

| What | Detail |
|---|---|
| IngressClass | `traefik`, marked as the default class |
| Controller | Traefik v3.8.3, one pod on the control plane, in the namespace `devdesk-traefik`. The image is pinned by digest |

There is no load balancer and no Service in front of the controller: it takes ports 80 and 443 of the node. The two
[ports](#ports) of this machine are the same as for Gateway API, published on `127.0.0.1` only.

Because `traefik` is the default class, **every `Ingress` without `ingressClassName` is served** on `127.0.0.1:8081`
(your HTTP port), including those of Helm charts. If you add a controller whose class is also marked as default,
Kubernetes gives an `Ingress` without a class to the newest default class.

### Expose an application with an Ingress

The commands below use a cluster named `dev` and the default ports.

1. Save `example-app.yaml`, as in step 1 of [Expose an application over HTTP](#expose-an-application-over-http).
2. Save this as `example-ingress.yaml`:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: whoami, namespace: default}
spec:
  rules:
    - host: whoami.localhost
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}
```

3. Apply both, then call the service:

```sh
kubectl --context kind-dev apply -f example-app.yaml -f example-ingress.yaml
kubectl --context kind-dev rollout status deployment/whoami
curl -H 'Host: whoami.localhost' http://127.0.0.1:8081/
```

The route can take a few seconds to be served. An `Ingress` without `tls` and without annotation is served on HTTP only:
the same host on port 8443 answers 404.

### Serve an Ingress over HTTPS

DevDesk creates **no certificate**. You give the `Ingress` a `tls` section, a Secret, and this annotation:

```
traefik.ingress.kubernetes.io/router.entrypoints: websecure
```

**The annotation is required.** Without it, an `Ingress` with `tls` is served in clear text on HTTP and answers 404 on
HTTPS. With it, the route is served on HTTPS only.

1. Make a test certificate and put it in a Secret named `whoami-tls`, in `default`, the namespace of the `Ingress`:

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj '/CN=secure.localhost' \
  -addext 'subjectAltName=DNS:secure.localhost' -keyout tls.key -out tls.crt
kubectl --context kind-dev create secret tls whoami-tls -n default --cert=tls.crt --key=tls.key
```

2. Save this as `example-tls-ingress.yaml`:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: whoami-tls
  namespace: default
  annotations: {traefik.ingress.kubernetes.io/router.entrypoints: websecure}
spec:
  tls:
    - hosts: [secure.localhost]
      secretName: whoami-tls
  rules:
    - host: secure.localhost
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}
```

3. Apply it, then call the service. It uses the application of `example-app.yaml`:

```sh
kubectl --context kind-dev apply -f example-tls-ingress.yaml
curl --cacert tls.crt --resolve secure.localhost:8443:127.0.0.1 https://secure.localhost:8443/
```

You do not change the controller.

Port 8443 is open even without a TLS `Ingress`. It presents a self-signed certificate built into the controller and
answers 404. An `Ingress` with the `websecure` annotation and no `tls` section is served with that certificate.

### What to know about access with Ingress

- The controller can read **every Secret of the cluster**, in every namespace, and can list the nodes. DevDesk itself
  reads, copies and keeps no Secret.
- Other containers on the network of the nodes can reach ports 80 and 443 of the node.

### Ingress images and offline use

The image is the same as for Gateway API, and [the same mirror rule](#registries-and-offline-use) applies. If the profile
has registries and none serves `docker.io`, the form warns: `The Ingress image comes from docker.io, which no registry of the profile serves`.

### When the form stops Ingress

| The form says | What it means and what to do |
|---|---|
| `Ingress needs a profile with a single control plane` | `Routing` is greyed. Choose another profile |
| `The profile already publishes node port 80 or 443, which Ingress needs` | `Routing` is greyed. Choose another profile, or remove that port from yours |

The refusals and warnings about the ports are [those of Gateway API](#when-the-form-stops-you).

### If the Ingress install fails

The cluster is kept, and DevDesk does not report it as ready. To retry, delete it with `D`, then create it again. DevDesk
does not install Ingress on an existing cluster, update it or remove it.

| `:jobs` says | What to check |
|---|---|
| `The cluster is ready, but Ingress was not installed: its image could not be pulled` | The node's access to `docker.io` or to your mirror, and `NO_PROXY` |
| `The cluster is ready, but Ingress was not installed: it did not become ready in time` | The memory of the engine, then retry |
| `The cluster is ready, but Ingress was not installed: the container engine could not be reached` | Start the engine, then retry |
| `The cluster is ready, but Ingress was not installed: check logs` | The cause is in the log |
| `The cluster is ready and Ingress is installed, but the HTTP port did not answer` | Everything is installed. Try the port again, and check what holds it on this machine |

The footer says the same in a shorter form. If the cluster itself is not ready in time, nothing is installed and the footer
says `'dev' left in place, not ready in time: Ingress not installed`. `K` in `:jobs` during the install is a
[cancelled creation](#cancelling-a-creation). With Docker Desktop or a remote engine, DevDesk does not try the HTTP port.

### Ingress limits

- Tried on Linux, with Docker running as root and Podman without root, one control plane and one worker, Kubernetes
  v1.37.0 and v1.33.12. **Not tried:** Docker Desktop (Windows and macOS), WSL2, arm64, SELinux hosts, Podman running as
  root, a proxy, a registry mirror with Ingress.
- An `Ingress` with its Secret was tried in `default` only.

## Using a cluster with kubectl

DevDesk writes a kubeconfig for each cluster it creates, `~/.kube/devdesk-<name>.yaml`, and never changes `~/.kube/config`: kubectl merges the files that the `KUBECONFIG`
variable lists, so using a cluster means putting that file in the list. Select the cluster in the Clusters view and press `Y`. A choice opens, and nothing is copied until you pick:

```
Use cluster 'dev' with kubectl

Paste the line in your terminal to apply it there; no file changes.
Add to KUBECONFIG: adds this cluster to your current list.
Use this cluster only: replaces your list with this cluster.

Add to KUBECONFIG  Use this cluster only  Cancel
```

`enter` copies the line of the button that has the focus (the first one, `Add to KUBECONFIG`), `left` and `right` move between the buttons, `esc` or `Cancel` copies nothing. The footer then says
`Copied: adds 'dev' to KUBECONFIG — paste it in your terminal` or `Copied: only 'dev' in KUBECONFIG — paste it in your terminal`. Paste the line in a terminal to apply it to that terminal only: closing it forgets it.
DevDesk opens, reads and writes no kubeconfig for this, `~/.kube/config` included; only the path of the cluster's file is copied, never its content.

| Button | The line copied | What it does in that terminal |
|---|---|---|
| `Add to KUBECONFIG` | `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/you/.kube/devdesk-dev.yaml'` | Puts the cluster's file **last** in the list your shell already holds, or after `~/.kube/config` (what kubectl reads by default) when the variable is empty or unset |
| `Use this cluster only` | `export KUBECONFIG='/home/you/.kube/devdesk-dev.yaml'` | Makes the cluster's file the whole list: kubectl sees this cluster and nothing else |

The path is quoted, so the shell never expands it (a `$` or a quote in your home directory changes nothing); only `${KUBECONFIG:-$HOME/.kube/config}` is expanded, as kubectl would read it.
Pasting the `Add` line twice does no harm: kubectl ignores a file that is already in the list. The lines are for bash, zsh, dash and ksh, in a shell of the same user on this machine: `$HOME` is the one of the shell where you paste, which is what kubectl reads, and the path of the cluster's file is DevDesk's. fish does not read the `Add` line: it refuses it and runs nothing, so write the equivalent
yourself, for example `set -gx KUBECONFIG "$HOME/.kube/config:$HOME/.kube/devdesk-dev.yaml"` (DevDesk does not test it). PowerShell and cmd have no `export`: see the next section.

### On native Windows: PowerShell and cmd

Native Windows is a platform DevDesk's cluster backend declares. The PowerShell lines were run on one Windows machine on 2026-12-05 (`Use this cluster only` checked with `kubectl config get-contexts`, `Add to KUBECONFIG` accepted by the person who ran it); the cmd line has not been run on a Windows machine. What `Y` does on it is
write a PowerShell or a cmd line instead of a POSIX one. The shell is **read from the program that started DevDesk**: `pwsh.exe` or `powershell.exe` gives PowerShell,
`cmd.exe` gives cmd. It is not a setting and nothing is saved. The choice is then the one above, and its first sentence names the shell
(`Copies a PowerShell line; paste it in your terminal. No file changes.`); the footer after a copy says `paste it in PowerShell` or `paste it in cmd`.

| Shell | `Add to KUBECONFIG` | `Use this cluster only` |
|---|---|---|
| PowerShell | `$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + 'C:\Users\you\.kube\devdesk-dev.yaml'` | `$env:KUBECONFIG = 'C:\Users\you\.kube\devdesk-dev.yaml'` |
| cmd | `if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;C:\Users\you\.kube\devdesk-dev.yaml") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;C:\Users\you\.kube\devdesk-dev.yaml")` | `set "KUBECONFIG=C:\Users\you\.kube\devdesk-dev.yaml"` |

The list separator on Windows is `;`. As on the other platforms, the cluster's file goes last, or after `%USERPROFILE%\.kube\config` when the variable is empty or unset.

**When DevDesk cannot tell which shell you use.** If the program that started DevDesk is neither of those (a terminal host such as Windows Terminal, a Unix shell, a script, a program that has ended or that
DevDesk is not allowed to read), `Y` first opens a choice of three buttons, `PowerShell`, `cmd` and `Cancel`, with `PowerShell` focused and no line chosen for you. A line for the wrong shell does nothing or fails (`set` in PowerShell, for example, creates a variable and leaves `KUBECONFIG` as it was),
so DevDesk asks rather than guess. Picking a shell opens the usual choice for it; nothing is copied until you pick a line, and nothing is remembered for the next `Y`.

**What is refused.** The shell is only a guess from the parent program, so one list of characters serves both shells: a line for either must be safe if it is pasted into the other. Nothing is copied, and the footer says so without repeating the path, when the path of the kubeconfig holds:

- `%`, `"`, `^`, `!`, `;`, `&`, `|`, `<`, `>`, `$` or a backtick;
- a typographic quote (U+2018 to U+201F), which PowerShell reads as a quote;
- a control character, a line or paragraph separator, a space other than the ordinary one, or a character that does not show (a zero-width or direction mark, a Hangul filler, a variation selector);
- a network path (`\\server\share`) or an extended-length path (`\\?\`), or a path that is not a drive path.

A backslash, the drive letter, a space, a straight apostrophe (written twice in the PowerShell lines), parentheses, accents and short names such as `PROGRA~1` are never refused: `C:\Users\Zoë O'Brien` and `C:\Users\John (Work)` work in both shells.
A profile folder that holds one of the refused characters, such as `C:\Users\A^B`, cannot be used by `Y`: set `KUBECONFIG` yourself.

**Limits.** In cmd, if `KUBECONFIG` already holds a double quote, paste nothing and set it yourself; delayed expansion (`cmd /v:on`) is not handled. The line applies to that terminal window only, and DevDesk never reads your `KUBECONFIG`, so it cannot warn you about its value.
If DevDesk was started from WSL (a Windows program run through interop), the parent is not a Windows shell and `Y` asks. WSL2, Linux and macOS are unchanged.

### How kubectl reads the list

- A file that is absent from the list is ignored. If every file in the list is absent, kubectl has no configuration and says so (`unset KUBECONFIG` goes back to `~/.kube/config`).
- The first file that sets a value wins: the `current-context`, and any context, cluster or user of the same name, come from the first file that has them. This is why `Add` puts the cluster **last**: your `current-context` stays,
  and nothing changes for the commands you already run. Plain `kubectl` keeps aiming at the context you use now; to aim at the new cluster, name its context: `kubectl --context kind-dev get nodes`
  (the context is named `kind-<name>` by the cluster tool, and `kubectl config get-contexts` lists it).
- If a context of the same name is already in an earlier file (a cluster of the same name that you created with the tool yourself, for example), the old one wins, and `--context kind-dev` reaches the old entry: it may fail, or reach another cluster, instead of reaching this one.
  Before you act, check which cluster the context points at: `kubectl config view --minify --context kind-dev` shows its server, or `kubectl config get-contexts` lists the contexts.
  `Use this cluster only` avoids the problem, since the list holds this cluster's file alone; or delete the old entry.
- `kubectl config use-context` and the entries kubectl creates are written into the **first file of the list that exists**, which is `~/.kube/config` in the `Add` line, so they stay. With `Use this cluster only`, or when you have no `~/.kube/config`
  or any earlier file that exists, that file is the cluster's: what kubectl writes there is deleted with the cluster by `D`. If no file of the list exists, kubectl creates the first one of the list.

## Stopping and starting a cluster

Select a cluster and press `K` (the `?` help of the view lists the keys). A choice opens with what the state of the cluster allows: `Stop cluster` on a running cluster, `Start cluster` on a stopped one, then `Delete cluster`.
`Cancel` has the focus when it opens, so a second `enter` or `esc` does nothing. Picking `Stop cluster` or `Start cluster` is the confirmation: no second question follows, because a stop and a start can be undone.
`Delete cluster` deletes nothing by itself: it opens the confirmation of `D`, which asks for the name again ([Deleting a cluster](#deleting-a-cluster)).

A stop keeps the cluster, its data and its kubeconfig and stops its workloads; it frees the CPU and memory its nodes use. A start brings its nodes back and waits until the API server answers: the row says `stopping` or `starting` while it runs, and the nodes and pods can take a minute or two more to be ready. A node stopped or started from `:containers` shows here on the next `ctrl+r`, and a cluster whose nodes do not all run reads `partial`.

DevDesk stops and starts a cluster of **one control plane and up to 3 workers** (a single node included). Nodes are stopped one at a time, workers first, at about ten seconds for the control plane; four nodes took under 15 seconds. A start begins with the control plane. `Stopped` and `Started` speak of the nodes and the API server: the workers are not waited for.

If the container engine refuses a node, a start ends there and starts no other node; a stop goes on with the other nodes. Either way the footer reports the failure and the cluster reads `partial` if its nodes differ.

For any other cluster the choice offers `Delete cluster` alone and says why:

| The first line of the choice | The cluster |
|---|---|
| `Stop and start do not handle a cluster of several control planes.` | It has several control planes |
| `Stop and start handle up to 4 nodes; this cluster has 5.` (with its number) | It has more than 3 workers |
| `A node of this cluster has a role stop and start do not handle.` | A node is neither a control plane nor a worker |
| `A paused node blocks stop and start — resume it from :containers.` | A node is paused |
| `This cluster has no node.` | The cluster tool lists it with no node |

The restart was measured with one control plane and three workers, on Docker and on rootless Podman, on an empty cluster. The nodes can get another address at start, and the cluster still came back. It was not measured on rootless Docker, nor with persistent volumes or your own workloads.

A stop or a start waits in the queue for any other cluster operation, then cannot be stopped: follow it in `:jobs`. When it ends the footer says `Stopped cluster 'dev'` or `Started cluster 'dev'`. DevDesk never opens, reads or changes the kubeconfig to stop or start a cluster.

### Troubleshooting

| Message | What to do |
|---|---|
| `Failed to stop cluster 'dev' — Not fully stopped in time; stop it again` | The stop took more than 2 minutes and some nodes may still run: press `ctrl+r`, then stop it again with `K` |
| `Failed to start cluster 'dev' — The API server did not answer in time` | The nodes run but the API server did not answer in 3 minutes: wait a little, then press `ctrl+r` to read the state again |
| `K` is greyed: `This cluster is being stopped — wait for it to end` (or `started`, `created`, `deleted`) | Another operation holds this cluster: follow it in `:jobs`, `K` is lit again when it ends |
| The choice offers only `Delete cluster` | Stop and start do not handle this cluster: the first line of the choice says why (table above) |
| A system pod, such as `local-path-provisioner`, shows `Error` just after a start | System pods restart a few times. Wait a couple of minutes, then check again |

## Deleting a cluster

Select a cluster in the Clusters view and press `D`. A confirmation opens over the table. It names the cluster, says what is destroyed and asks you to type the
name of the cluster again. Nothing is deleted until you have typed the name exactly and pressed `enter` twice: no single key deletes a cluster.

```
Delete cluster 'dev'?

Its 3 nodes, the workloads they run and their data are destroyed.
To keep it and free its resources, cancel and stop it with K instead.
~/.kube/devdesk-dev.yaml is deleted too. ~/.kube/config is not changed.

● Cluster name › dev
󰗠 The cluster name matches — press enter to go to Delete
Delete  Cancel
```

- **Type the name.** The cursor starts in the field. The `Delete` button stays off until what you typed is the name, letter for letter: the same case and no space around it.
  A pasted name is trimmed at its edges: the paste is the one your terminal delivers (`ctrl+shift+v` in most terminals), and it is cut at its edges
  before it reaches the field. `ctrl+v` does nothing in the confirmation, because DevDesk never reads the clipboard of the machine for it.
- **The line above the buttons** tells you where you are: `Type the cluster name exactly to enable Delete` while the name is empty or still incomplete,
  `The cluster name does not match` when it is wrong, `The cluster name does not match — check the case` when only the case differs,
  `The cluster name does not match — remove the spaces around it` when the name is right but spaces surround it, and `The cluster name matches — press enter to go to Delete`
  when it is right. These messages are in words, so you do not depend on the colour.
- **The keys.** `enter` in the field moves to `Delete` when the name matches (it does nothing otherwise); `enter` on `Delete` deletes. `down` goes to the next button that is on,
  and from a wrong name it goes to `Cancel`. `left` and `right` move between the buttons. `esc` cancels from anywhere, and so does `enter` on `Cancel`. Every letter is text while the confirmation
  is open, so `q`, `?` and `D` type into the field.
- **Default.** Nothing is deleted by default: you have to type the name, move to `Delete` and press `enter`. Cancelling creates nothing and changes nothing.

### What is destroyed, and what stays

- The nodes of the cluster, the workloads they run and their data are destroyed. A partial cluster, one with only some nodes running, is deleted like a complete one; so is a stopped one.
- The kubeconfig DevDesk keeps for the cluster, `~/.kube/devdesk-<name>.yaml`, is deleted with it.
- `~/.kube/config` is not changed. DevDesk never reads it: an entry of the cluster that you added to it yourself stays, and you remove it yourself.
- A shell whose `KUBECONFIG` names the deleted file keeps working: kubectl ignores a file that is absent from the list. If it was the only file in the list (the `Use this cluster only` line), kubectl has no configuration and says so: run `unset KUBECONFIG`.
  A cluster created again under the same name is reached again by the same line.
- The network the cluster tool shares between its clusters and the node image stay on the container engine.
- What the confirmation says about stopping depends on the cluster. For a running cluster that can be stopped it says `To keep it and free its resources, cancel and stop it with K instead.` (`K` is not a key of the confirmation: every letter is text there). For one that cannot be stopped, a layout stop and start do not handle or a paused node, it says `DevDesk cannot stop it: deleting it is the only way to free its resources.` With a cluster tool that does not stop clusters it says `Stopping a cluster is not available yet: deleting it is the only way to free its resources.` For a stopped cluster it says nothing about stopping. `Delete cluster` in the choice of `K` opens this same confirmation.

A cluster that DevDesk did not create, whose Origin column says `other`, can be deleted too: the confirmation says `This cluster was not created by DevDesk — check that it is yours.` Check the name before you type it.
On a container engine several people share, the tool lists the clusters of all of them, and DevDesk cannot tell whose it is.

When the Origin column shows a dash, DevDesk could not read who created the cluster, and the confirmation says `DevDesk could not tell who created this cluster — check that it is yours.` The same care applies.

### While it runs

The deletion goes to the background, in the same queue as the creations: only one cluster operation runs at a time, and the footer says `Waiting to delete cluster 'dev' — another cluster operation runs first`
while it waits, then `Deleting cluster 'dev' — 4s · runs in the background, see :jobs`. `:jobs` lists it as `delete`. A deletion that is still waiting can be stopped from `:jobs` with `K`;
a deletion that has started cannot be stopped. While a cluster is being created or deleted, `D` on it is greyed and says why; another cluster's operation does not stop you from asking.
When it ends the footer says `Deleted cluster 'dev'` and the list is read again: the row is gone and the cursor stays next to it.

### Troubleshooting

| You see | What to do |
|---|---|
| `D` is greyed | Read the reason in the footer when you press it: no cluster selected, inside a cluster (press `esc` first), the cluster is being created or deleted, or the tool cannot be used on this machine |
| `Failed to delete cluster 'dev' — Not fully deleted in time; delete it again` | The deletion took more than 2 minutes and was stopped; nodes may be left, and the list is read again 30 seconds later. Press `D` on the row that is left and confirm again: the cluster tool finishes what is left, and deleting again is safe |
| `Failed to delete cluster 'dev' — The kubeconfig of cluster 'dev' is not private to you — DevDesk left it as it was` | The kubeconfig or the folder it is in can be changed by someone else, so DevDesk did not touch it and did not start the tool. Fix the permissions of `~/.kube` and of the file, then delete again |
| `Failed to delete cluster 'dev' — The cluster operation failed — check logs` | The cause is in the log. Press `ctrl+r`, and delete again if the cluster is still listed |

#### Windows

On Windows DevDesk judges the kubeconfig by its access list instead of a mode and an owner, and this was checked on one Windows machine only (2026-12-05). Administrators and SYSTEM can read the kubeconfig, and DevDesk accepts the access list the cluster tool leaves on it. Your profile folder may belong to SYSTEM, as Windows creates it, and may let other accounts or apps pass through it, but not list it, add to it or change it. When DevDesk refuses a folder or the file, the log says which one (`profile`, `kube directory`, `file`, or a parent counted from the root of the drive) and, when the owner is the problem, who owns it (`SYSTEM`, `Users`, `other`...), never a path or an account. `The cluster is deleted, but its kubeconfig is in use by another program — delete it again later to remove it` means another program holds the file open; close it and delete the cluster again. `The kubeconfig of the cluster is in use by another program — nothing was changed` means the same before the cluster was touched: close the program and try again.
