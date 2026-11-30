# kind on Docker and on rootless Podman: what the local cluster tool does, measured (the cluster backend measurement)

Measurement note of 2026-11-30. No DevDesk code was touched. The first sections give texts, durations and observed states; the last one
draws what they mean for the design. A result that contradicts an assumption of `docs/architecture/clusters.md` is noted in the last section,
not corrected anywhere else.

Reading convention: **Measured** = observed, text reproduced as is. **Not measured** = said so. A value between angle brackets is a placeholder
for something that varies (a name, an id, a port); no certificate, token, address of a real network or host name of the lab is reproduced.

## Machine, versions, method

| | |
|---|---|
| Machine | the disposable Incus VMs of `tools/engine-vms` (one per engine): 2 vCPU, 3 GiB RAM, Ubuntu 24.04, kernel 6.8, cgroup v2, restored from the `clean` snapshot, line chosen with `dd-use n` / `dd-use n1` |
| Docker | N = 29.10.1, N-1 = 28.5.2, rootful |
| Podman | N = 6.2.1, N-1 = 5.8.11, **rootless** (user uid 2000, `KIND_EXPERIMENTAL_PROVIDER=podman`). Rootful Podman is out of scope and was not measured |
| kind | N = 0.33.0 with node image `kindest/node:v1.37.0` (digest pinned in `versions.env`), N-1 = 0.32.0 with `kindest/node:v1.36.1`; kubectl 1.37.3 |
| Date and order | all runs on 2026-11-30 between 06:54 and 12:35 UTC: Docker N, Docker N-1, Podman N (full), Podman N-1 (reduced, see below) |

Method. Shell sections run inside the VM; every `kind` call is given `--kubeconfig <fresh file>`; durations are `date +%s.%N` before and after;
memory is `free -m` (column `used`) in the VM, with the cluster idle 70 s after `kubectl wait --for=condition=Ready node`. kind's stderr is captured
**without a terminal**, which is what a child process of DevDesk sees. The scripts were kept outside the repository.

Not every row has the same depth: Docker N and N-1 and Podman N ran the whole campaign; **Podman N-1 ran a reduced one** (creation durations and
stderr, labels and defaults, kubeconfig edits, stop/start, SIGKILL, one parallel creation, name length: no repetitions,
no two-cluster tests, no memory) because of the time the lab took.

### Reliability of `kind create` on this VM (read this before the tables)

On these 2 vCPU VMs a creation fails often, with one signature: `kubeadm init` cannot create the admin `ClusterRoleBinding` because the API server
does not answer in time. Counted over the whole campaign (attempts that were not a deliberate failure):

| Situation | Attempts | Failed |
|---|---|---|
| First creation right after a snapshot restore (cold cache) | 4 (one per line) | 2 on Docker, 1 on Podman N, 1 on Podman N-1 at the start of the first section |
| Creation with the node image absent (after `rmi`) | 8 | **8** (97 to 126 s); the retry, image now present, then works |
| Single creation, nothing else running, image present | about 40 | about 5 |
| Second cluster created while one runs | about 12 | about 7 on Docker (Docker N-1: 3 of 3 for the same cluster), 1 on Podman |
| Two creations started together | see section 7 | Docker: all 10 full parallel runs (20 creations) failed; Podman: one of the two ends fast on the network, the other runs |

Every failed creation removed its own node (`Deleted nodes: [...]`) and wrote no kubeconfig. The failure is a resource limit of the VM, not a
property of kind: it must not be read as "kind is unreliable", but a backend that creates clusters on a small machine has to expect it and report it.

## 1. Create and delete: durations and exact stderr

### Durations

| | Docker N | Docker N-1 | Podman N | Podman N-1 |
|---|---|---|---|---|
| `create`, image present (ok runs) | 69.6, 74.3, 77, 78.5, 85.2 s | 68.7 s | 91.6 to 102 s | 91.6 s |
| `create`, image absent, first try | failed 3 of 3 after 94 to 99 s | failed 2 of 2 after 77 to 94 s | failed 2 of 2 after 118 to 126 s | failed 2 of 2 after 97 to 118 s |
| image pull alone (`pull` of the pinned digest, about 940 MB) | 23.5 s | not measured | 18.2 s | not measured |
| `delete cluster` (one node) | 0.9 to 2.7 s (5.4 to 6.9 s while another create runs) | 0.9 to 1.6 s | 2.2 to 12.7 s | 2.3 to 12.7 s |

So a creation that has to pull the image **cannot be timed to success here**: the absent-image creation failed every time, and the figure to
plan with is "pull (about 20 s) plus one retried creation (70 to 100 s)". The `delete` is slow on Podman when the node was running: `podman stop`
waits 10 s then kills (the line `level=warning msg="StopSignal (37) failed to stop container <node> in 10 seconds, resorting to SIGKILL"` appears
on stderr of `podman stop`, see section 2).

### stderr of a successful creation, exact

kind prints, without a terminal, one line when a step starts (` • ... ...`) and one when it ends (` ✓ ...` or ` ✗ ...`), then a footer. Docker, kind 0.33.0:

```
Creating cluster "<name>" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✓ Preparing nodes 📦 
 • Writing configuration 📜  ...
 ✓ Writing configuration 📜
 • Starting control-plane 🕹️  ...
 ✓ Starting control-plane 🕹️
 • Installing CNI 🔌  ...
 ✓ Installing CNI 🔌
 • Installing StorageClass 💾  ...
 ✓ Installing StorageClass 💾
Set kubectl context to "kind-<name>"
You can now use your cluster with:

kubectl cluster-info --context kind-<name> --kubeconfig <file>

<closing line>
```

Differences by line, all measured:

| | Output |
|---|---|
| kind 0.32.0 (node v1.36.1) | the same steps and wording; the first step reads `Ensuring node image (kindest/node:v1.36.1) 🖼  ...` with a **different emoji encoding** (`🖼 ` without the variation selector, so the end-of-line spaces differ) |
| Podman (both lines) | the same lines, **preceded by two lines on every call, not only create** (also `delete`, `get clusters`): `using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling experimental podman provider` |
| Closing line | random: `Not sure what to do next? 😅  Check out https://kind.sigs.k8s.io/docs/user/quick-start/`, `Thanks for using kind! 😊`, `Have a nice day! 👋`, `Have a question, bug, or feature request? Let us know! https://kind.sigs.k8s.io/#community 🙂` (and others possibly). It carries no information |
| Steps not printed | there is **no** `Waiting ... for control-plane = Ready` step by default (no `--wait`); a node is `NotReady` for about 25 s after the command returns |
| Trailing spaces | `Preparing nodes 📦 ` has a trailing space on its end line and `📦   ...` three on its start line: a matcher must not rely on them |

The seven step names a parser can rely on, in order: `Ensuring node image (<image>)`, `Preparing nodes`, `Writing configuration`,
`Starting control-plane`, `Installing CNI`, `Installing StorageClass`; the emoji is not stable between kind versions, the text before it is.
`Ensuring node image` prints `(kindest/node:vX.Y.Z)` without the digest even when the image is pinned by digest in the configuration (default image
only was run; a `--image` with a digest was not).

### stderr of a failed creation

kubeadm timeout (the usual failure):

```
 • Starting control-plane 🕹️  ...
 ✗ Starting control-plane 🕹️
Deleted nodes: ["<name>-control-plane"]
ERROR: failed to create cluster: failed to init node with kubeadm: command "<docker|podman> exec --privileged <name>-control-plane kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6" failed with error: exit status 1

Command Output: <about 200 lines of kubeadm output ending with a Go stack trace; the line that matters:>
error: error execution phase wait-control-plane: cannot obtain client without bootstrap: could not bootstrap the admin user in file admin.conf: unable to create ClusterRoleBinding: <one of the three causes below>
```

Causes seen after `unable to create ClusterRoleBinding: `: `context deadline exceeded`; `client rate limiter Wait returned an error: rate: Wait(n=1) would
exceed context deadline`; `Post "https://<node address>:6443/apis/rbac.authorization.k8s.io/v1/clusterrolebindings?timeout=10s": dial tcp <node address>:6443: connect: connection refused`.
The command line inside the error names the engine binary (`docker exec ...`, `podman exec ...`). The error text carries the node address on a private
bridge network; a log line must go through redaction.

Other failures at earlier steps are in sections 4 and 6 (name, port).

### stderr of a delete

```
Deleting cluster "<name>" ...
Deleted nodes: ["<name>-control-plane"]
```

For a cluster that does not exist (every engine and line): `Deleting cluster "<name>" ...` only, **exit 0**.

## 2. Stopped then restarted nodes

`<engine> stop <name>-control-plane` then `<engine> start <name>-control-plane`, cluster created with a kubeconfig of its own:

| | Docker N | Docker N-1 | Podman N | Podman N-1 |
|---|---|---|---|---|
| `stop` | 11.1 s, exit state 137 | 11.2 s | 11.5 s, plus the SIGKILL warning above | 11.6 s, same warning |
| `start` | 0.6 s | 0.6 s | 0.4 s | 0.5 s |
| API port in the node's port bindings after start | same | same | same | same |
| First answer of the API server | at t+7 s: `Error from server (Forbidden): nodes is forbidden: User "kubernetes-admin" cannot list resource "nodes" in API group "" at the cluster scope` (RBAC not up yet) | t+6 s, same text | t+8 s, same text | t+6 s, same text |
| Node `Ready` | t+12 s | t+11 s | t+13 s | t+12 s |
| Pods | one `coredns` pod `0/1` at t+30 s, all 9 `Running` at 90 s | all 9 `Running` | all 9 `Running` | all 9 `Running` |

**The cluster survives a stop and start of its node container, on Docker and on rootless Podman, on both lines**, with the same kubeconfig (the API
server keeps its host port). The 10 s `stop` is the container's init not handling the stop signal.

## 3. `kind create` killed with SIGKILL

`kill -9` of the `kind` process, then observation, then `kind delete cluster --name k --kubeconfig <file>`. Identical on the four configurations:

| Killed after | What is left | `kind get clusters` | kubeconfig file |
|---|---|---|---|
| 6 s (during `Preparing nodes`) | the node container, **running** (`k-control-plane`, still running 45 s later), the shared `kind` network | lists `k` | **never written** |
| 30 s (during `Starting control-plane`) | the same; kubeadm keeps running inside the node | lists `k` | never written |

`kind delete cluster --name k --kubeconfig <file>`: exit 0, removes the node (0.9 to 2.3 s on Docker, 2.2 to 12.7 s on Podman because of the stop
timeout), does **not** create `<file>`, leaves the `kind` network. A second delete exits 0. Creating `k` again after that works. Nothing else is left
(no other container, no volume was looked for beyond the node and the network list; `podman volume ls` and `docker volume ls` after a delete were
**not measured**: the node's `/var` anonymous volume on Podman is named in the `run` line, whether it is removed was not checked).

## 4. Labels, provider, defaults, names, kubeconfig

| Point | Docker N / N-1 | Podman N / N-1 (rootless) |
|---|---|---|
| Node label | `io.x-k8s.kind.cluster=<name>` and `io.x-k8s.kind.role=control-plane`, read with `inspect` and `ps --filter label=io.x-k8s.kind.cluster=<name>` | same on both lines |
| Provider | Docker is the only engine in the VM; no variable needed. `KIND_EXPERIMENTAL_PROVIDER` never set here | needs `KIND_EXPERIMENTAL_PROVIDER=podman` in the campaign; the two stderr lines above name it. **Not measured**: what kind picks when Docker and Podman are both installed, and what it does with Podman and no variable (no VM holds both; the Podman VM was only run with the variable set) |
| API server address | published on `127.0.0.1`, random high port chosen at creation (examples 36331, 36421, 38645), fixed for the life of the node | same, `127.0.0.1` |
| `networking.listenAddress` / `apiServerAddress` defaults | `127.0.0.1` (node `HostConfig.PortBindings` shows `"HostIp":"127.0.0.1"`); an `extraPortMappings` entry with no `listenAddress` also reads `127.0.0.1` in the engine's error (section 6) | same; **differs**: the Podman error for a mapping without address names `0.0.0.0:<port>` (`rootlessport listen tcp4 0.0.0.0:<port>`), so a mapping with no explicit `listenAddress` is published on all interfaces on rootless Podman |
| Kubeconfig mode | new file `600`, its new directory `755`; an existing file keeps its mode (`644` stayed `644`) | same |
| Context, cluster, user names | `kind-<name>` for the three; it becomes the current context | same |
| Proxy | with `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` (or only the lower-case ones) in kind's environment the node gets all six variables, both cases. `NO_PROXY` becomes: the node network's IPv6 subnet (`fc00:f853:ccd:e793::/64`), its IPv4 subnet, then the user's entries, `10.96.0.0/16`, `10.244.0.0/16`, `<name>-control-plane`, `.svc`, `.svc.cluster`, `.svc.cluster.local`. Without the variables the node has `HTTP_PROXY=`, `HTTPS_PROXY=`, `NO_PROXY=` set empty. Nothing about it on stderr. No systemd drop-in for containerd was found (`/etc/systemd/system/containerd.service.d` absent) | same |
| Allowed characters | `^[a-z0-9.-]+$`, checked by kind before anything starts: `Abc`, `a_b`, `a b`, `a/b` fail at once with ``ERROR: failed to create cluster: '<name>' is not a valid cluster name, cluster names must match `^[a-z0-9.-]+$` `` | same text |
| Leading digit | `1abc` creates | same |
| Dot | `a.b` creates | same |
| Trailing dash | `abc-` is accepted by kind and creates (`abc--control-plane`); Docker N-1 failed once on it at the kubeadm step (instability, not a refusal) | creates on Podman N; Podman N-1 not run |
| Leading dash | `-abc` passes kind and the engine refuses: Docker `docker: Error response from daemon: invalid container name (-abc-control-plane): only [a-zA-Z0-9][a-zA-Z0-9_.-] are allowed` | Podman `Error: running container create option: names must match [a-zA-Z0-9][a-zA-Z0-9_.-]*: invalid argument` |
| **Longest name** | **49 characters work** (48 and 49 created, 49 twice per line). **50 fails late, every time** (3 of 3 on N, 2 of 3 on N-1, 1 attempt lost to the timeout): `error: error execution phase mark-control-plane: nodes "<name>-control-plane" not found` (the node name is 64 characters, the hostname is cut at 63). **51 and over fail at once**: Docker 29 `docker: Error response from daemon: hostname "<name>-control-plane" is too long (maximum 64 bytes)`; Docker 28 `docker: Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: sethostname: invalid argument` | same limits (49 ok, 50 `mark-control-plane` 3 of 3 on each line, 51 and over refused at the engine: Podman `Error: OCI runtime error: crun: sethostname: Invalid argument`) |

The limit is **49 characters** because the node is named `<name>-control-plane` (14 characters) and a hostname is 63 at most. A cluster with
extra nodes is not covered: `<name>-worker`, `<name>-worker2`, `<name>-control-plane2`... were not run.

## 5. `kind delete cluster --kubeconfig <file>`

Same result on the four configurations (run on Podman N-1 too):

| Case | Result |
|---|---|
| File holds an unrelated context `other` plus `kind-x` and `kind-y`; delete `x` (not current) | context, cluster and user `kind-x` removed, `kind-y` and `other` kept, current context unchanged (`kind-y`) |
| Delete `y` (the current context) | `kind-y` removed, `other` kept, **`current-context` becomes empty** (it does not fall back to `other`), the file is rewritten and keeps its mode (`644`) |
| Delete the only cluster of a file made by kind | the file is **kept**, now 28 bytes, `apiVersion: v1` and `kind: Config`, mode still `600` |
| Delete a real cluster, `--kubeconfig` names an absent file | the cluster is deleted, exit 0, the absent file is **not created**; the file the cluster was created with still holds six mentions of `kind-<name>` |
| Delete an unknown cluster, file in a directory that does not exist | exit 0, the **directory is created** (empty), no file |
| Delete an unknown cluster, absent file in an existing directory | exit 0, nothing created |

## 6. Two clusters

Measured on Docker N and on Podman N (Docker N-1: the second cluster failed 3 of 3 for lack of CPU, so only the port test and the memory run
give data; Podman N-1: not run).

| Point | Result |
|---|---|
| `kind get clusters` | one name per line (`p`, `q`) |
| `kind get nodes --name p` | `p-control-plane` only; `<engine> ps --filter label=io.x-k8s.kind.cluster=p` lists only `p-control-plane`. A name with no node: `No kind nodes found for cluster "p".` on stderr, exit 0; `kind get kubeconfig --name r` for it: `ERROR: could not locate any control plane nodes for cluster named 'r'. Use the --name option to select a different cluster` |
| API ports | two different random high host ports on `127.0.0.1` |
| Same `hostPort` in two configurations | the second create fails at `Preparing nodes` in 8 to 17 s (`✗ Preparing nodes 📦`, `Deleted nodes: ["r-control-plane"]`, `ERROR: failed to create cluster: command "<engine> run --name r-control-plane ... --publish=127.0.0.1:18081:30080/TCP ..." failed with error: exit status 125`). The engine's words: **Docker** `docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (<id>): Bind for 127.0.0.1:18081 failed: port is already allocated`; **Podman** `Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use` (without `listenAddress`: `rootlessport listen tcp4 0.0.0.0:18081: bind: address already in use`). Left after the failure: nothing of the second cluster (no container, no kubeconfig); the first cluster and the network are untouched |
| Network `kind` | **stays** after the first delete (one member left) and **stays after the last one (zero members)**: kind never removes it, on either engine. Podman: `kind` is a bridge with an IPv6 subnet |
| A cluster deleted while another is created | Docker: deleting `p` 25 s into the creation of `s` — `s` failed 2 of 2 (kubeadm timeout; the delete itself took 5 to 7 s); deleting `p` 5 s after `s` started — `s` succeeded. Podman N: `s` succeeded in both cases (the delete took 18.8 s). With one run per case on Podman and CPU starvation on Docker this does not show that a delete harms a creation; it shows it did not on Podman |

## 7. Two creations started together

Network `kind` absent at the start (removed with `network rm kind` before each run), two `kind create cluster` with different names launched at the
same instant.

| | Docker N | Docker N-1 | Podman N | Podman N-1 |
|---|---|---|---|---|
| Full creations, network absent | 3 runs: **both fail** (79 to 80 s, kubeadm timeout) | 3 runs: both fail (78 to 81 s) | 3 runs: **one fails in 0 s** on the network, the other succeeds (96 to 104 s) | 1 run: one fails in 0 s on the network, the other succeeds (86 s) |
| Full creations, network present | 2 runs: both fail (80 s) | 2 runs: both fail (77 to 79 s) | 2 runs: one fails (kubeadm, 106 to 109 s), one succeeds (135 to 138 s) | not run |
| Probe: stop once every create has passed `Preparing nodes` (the step that creates the network) | 2 clusters, 10 of 10 pass, 3 clusters, 5 of 5 pass | 15 of 15 pass | 2 clusters: **10 of 10 had one that failed on the network**; 3 clusters: 3 of 5 had one or two that failed | not run |
| Second create started 40 s after the first | 2 runs: first failed once, second ok; both ok | not run | not run | not run |

The Podman failure, exact (the loser of the race, `Preparing nodes` step, exit code of the call 1):

```
ERROR: failed to create cluster: failed to ensure podman network: command "podman network create -d=bridge --ipv6 --subnet fc00:f853:ccd:e793::/64 kind" failed with error: exit status 125

Command Output: Error: netavark: network already exists kind                      <- Podman 6.2.1
Command Output: Error: network name kind already used: network already exists    <- Podman 5.8.11
```

Reading: **on Podman two simultaneous first creations are not safe**: one of them loses the race for the `kind` network, immediately and every time
a race was set up (14 of 14 two-cluster runs: 10 probes, 3 full runs on N, 1 on N-1; the two three-cluster runs without a loser were a matter of timing, not of a safe path). **On Docker no network race
was ever observed** (30 of 30 probes), but the two full creations could not complete at the same time on this 2 vCPU VM, with or without the
network, because of the kubeadm timeout; that says nothing about a larger machine. Once the network exists, two Podman creations did not collide on
it.

## 8. Memory per idle cluster

`free -m`, `used` column, in the VM, cluster idle 70 s after Ready (the engine alone is the baseline).

| | Docker N | Docker N-1 | Podman N | Podman N-1 |
|---|---|---|---|---|
| Engine, no cluster | 442 MiB | 460 MiB | 379 MiB | not measured |
| One idle cluster | 945 MiB (**+503**) | 934 MiB (**+474**) | 892 MiB (**+513**) | not measured |
| Two idle clusters | 1441 MiB (+999) | 1414 MiB (+954) | 1386 MiB (+1007) | not measured |
| `available` with two clusters | about 1450 MiB | 1473 MiB | 1501 MiB | |
| Engine's own figure for the node | `docker stats` 503 to 765 MiB | 503 to 731 MiB | `podman stats` unreliable (10 to 99 MiB, rootless) | |
| Node cgroup `memory.current` (page cache included) | 1108 MiB | 1078 MiB | 1272 MiB | |

**Two clusters fit in 3 GiB** (about 500 MiB each at rest, 1.0 GiB for two on top of the engine, the VM keeps 1.4 to 1.5 GiB available); a third was not
tried in a full creation (the probe of section 7 started three nodes, none was left running long). The same VMs did not have the CPU to create the second one
reliably. Memory is therefore not what limits two clusters here, the CPU is.

## What this means for the design

One line per point. "Feeds" names the decision the measure supports.

**Step table (feeds the table of kind steps to neutral steps).**
- kind's own step names are stable between 0.32 and 0.33 and between Docker and Podman: `Ensuring node image`, `Preparing nodes`, `Writing configuration`,
  `Starting control-plane`, `Installing CNI`, `Installing StorageClass`. Match on the text between the bullet and the first ` (` or emoji; do not match the emoji
  (it changed between 0.32.0 and 0.33.0) nor trailing spaces. Each step has a start line (` • `) and an end line (` ✓ ` or ` ✗ `); a `✗` is followed by
  `Deleted nodes: [...]` then `ERROR: ...`. The footer (`Set kubectl context ...`, `You can now use...`, a random closing line) is not a step.
- Podman adds two lines before everything, on every command: ignore them, do not read them as steps. They name the provider; they are a reason
  to always start the tool with the provider set explicitly.
- The neutral steps of `clusters.md` are `Preparing node image`, `Starting control plane`, `Installing network`, `Waiting for the cluster`. Mapping from this measure: `Ensuring node image`, `Preparing nodes` and `Writing configuration` to `Preparing node image`; `Starting control-plane` to `Starting control plane`; `Installing CNI` to `Installing network`; `Installing StorageClass` has no neutral step (fold it into `Installing network`, or add one); `Waiting for the cluster` has **no kind line at all** (DevDesk's own poll). There is no "waiting for ready" step by default
  and the node is not Ready for about 25 s after the command returns: DevDesk has to do its own readiness wait (a `Ready` poll) or the cluster will read
  as not ready.
- The step durations were not measured one by one (kind prints no timestamps); do not promise a per-step progress estimate, only the whole (70 to 100 s).

**OC-64 cleanup after an interrupted creation (feeds the cleanup design).**
- A creation killed by SIGKILL leaves **a running node container and the shared network, and no kubeconfig**. `kind get clusters` lists it. A
  `kind delete cluster --name <n> --kubeconfig <file>` removes the node (exit 0, also when run twice, also for an unknown name) and creates no file: it is
  safe and idempotent to run it after any interruption, on both engines. Delete must be given the dedicated kubeconfig path; run on an absent
  directory it creates the empty directory.
- A creation that fails by itself removes its own node: nothing to clean after an `ERROR`, but the cause text is long and carries the node address.
- The `kind` network is never removed by kind (after the last delete it stays, zero members). If DevDesk wants no residue it has to decide that itself;
  the measure does not say it is harmful, only that it stays.
- The dedicated kubeconfig, after the last delete, is a 28-byte file, not a removed one: DevDesk removes the file itself if it wants it gone. Deleting
  with `current-context` pointing at the deleted cluster leaves `current-context` empty.

**OC-70 start of a stopped cluster (feeds the start action).**
- Stopping the node container and starting it again brings the cluster back, with the same kubeconfig and the same API port, on Docker and rootless Podman
  alike, for both kind lines. A `start` is therefore `<engine> start <name>-control-plane` for each node of the cluster (read by label
  `io.x-k8s.kind.cluster=<name>`), no `kind` call needed. Podman's stop takes 11 s (10 s of waiting), Docker's 11 s too.
- After the start the API answers within 6 to 8 s but replies `Forbidden` for a few seconds more: a readiness check must wait for the node `Ready`
  (11 to 13 s) and, to be safe, for the pods (about 90 s for all pods `Running`); treat `Forbidden` right after a start as "not ready yet", not as an
  error.

**Parallel versus queue (feeds the decision to serialize creations).**
- On **Podman rootless two first creations at the same time are unsafe**: the second fails in 0 s with the netavark text above, every time one is
  set up. On Docker the network step did not race (30 of 30). Whatever the engine, the two full creations did not complete together on a 2 vCPU VM
  (Docker: 10 of 10 parallel runs failed).
- Recommendation from the data: **queue the creations** (one at a time) at least while the `kind` network may not exist yet. A second creation started
  after the first one has passed `Preparing nodes` is not exposed to the race (Podman, network present: no network failure). Two creations of one
  kind still did not both succeed on a small machine, so a queue also protects against the CPU timeout. The measure cannot show that parallel creation
  is safe on a larger machine.

**Two clusters.**
- Distinct names are enough to keep clusters apart: `kind get nodes --name` and the `io.x-k8s.kind.cluster=<name>` label filter see only their own
  nodes, each cluster gets its own random high API port on `127.0.0.1`, and a deletion of one leaves the other.
- Port conflicts between clusters are detected at the engine and fail fast (8 to 17 s), leave nothing behind, and are worded by the engine: Docker
  `Bind for <address>:<port> failed: port is already allocated`, Podman `rootlessport listen tcp<4>? <address>:<port>: bind: address already in use`.
  A profile check done by DevDesk before creation (is the port taken by another cluster of the list, or by a listener of this machine) gives the
  fixed sentence; classifying the engine's words would need the two texts above (Docker 28 and 29 gave the same text, Podman 5.8.11 and 6.2.1 the same).

**Memory Warn threshold (feeds the warning before a creation).**
- About 500 MiB per idle cluster, about 1.0 GiB for two on top of the engine (about 380 to 460 MiB). On a 3 GiB machine two clusters leave about
  1.4 GiB available; a third would leave about 0.9 GiB, which is the region to warn in. A rule such as "warn when `available` memory minus 700 MiB
  (one cluster plus a margin) is under 1 GiB" fits these numbers; the figures come from one small VM, one node per cluster, an idle cluster with no
  workload, and are lower bounds for anything that runs pods.

**Names (feeds the name rule of the cluster type).**
- The neutral name rule must be at least as strict as `^[a-z0-9.-]+$` and **at most 49 characters** (50 passes the engine and fails in `kubeadm`, 51
  and over are refused by the engine). Advisable: refuse a leading and a trailing dash and a trailing or leading dot too (a trailing dash and dots
  were accepted here, but a leading dash is refused by the engine and a name ending in a dash gives `abc--control-plane`). The limit is for a
  control-plane only node; with more nodes the longest suffix takes more of the 63.
- A refused name costs nothing when kind rejects it (immediately); a name the engine rejects costs a few seconds and leaves nothing behind.

**Kubeconfig.**
- A kubeconfig written by kind in a new file is `0600`; an existing file keeps its mode (`0644` stayed `0644`): DevDesk should create the dedicated file
  itself with `0600` before the call if it wants the guarantee. Context, cluster and user are all `kind-<name>`.
- `delete cluster --kubeconfig <file>` removes exactly those three entries, empties `current-context` when it was that context and **keeps a 28-byte empty
  file**; given an absent file or a missing directory it does not fail, and can create the directory. Only the dedicated path may be passed.

**Contradictions with the assumptions (noted, not corrected).**
- `clusters.md` sets `MaxNameLength` = 50 for a name DevDesk creates (`^[a-z]([a-z0-9-]{0,48}[a-z0-9])?$`): **a 50-character name fails** with kind on both engines
  (`mark-control-plane`, 3 of 3 per line); the working maximum for a control-plane-only cluster is **49**. The pattern's other restrictions (no leading digit,
  no trailing dash, no dot) are stricter than kind and not contradicted.
- `clusters.md` leaves serialization to the caller (`cluster.Lane`, one cluster operation at a time): the Podman race on the `kind` network supports it.
- The `Waiting for the cluster` step of `clusters.md` has no counterpart in kind's output.
- A deletion of a cluster is not "instant and silent": on Podman it takes up to 12.7 s (the engine's stop timeout) and prints a warning from the
  engine on stop.

## Not measured, and limits

- Docker and Podman together on one machine: which provider kind picks by default, and with `KIND_EXPERIMENTAL_PROVIDER` unset on a Podman-only machine.
- Rootful Podman (out of scope for the story).
- Per-step durations; a creation with an image given by digest in a `--image` argument (only the default image was used); multi-node clusters;
  `kind export` and `kind load` (not used).
- Podman N-1: two-cluster tests, memory, repeated parallel and name tests other than the length and the characters (reduced campaign).
- Docker N-1 pull time alone; Docker N-1 two-cluster coexistence (the second cluster failed 3 of 3 for lack of CPU, with `p` still up).
- Whether a Podman delete removes the anonymous volume of the node: not checked.
- All durations were taken on 2 vCPU VMs that failed creations about one time in eight at rest and nearly always under load; absolute figures are
  not representative of a developer machine, and a failure rate measured here is an upper bound.
