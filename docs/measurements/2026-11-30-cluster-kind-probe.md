# kind on Docker and on rootless Podman: the complementary probe (cases the first measure did not cover)

Measurement note of 2026-11-30, complement of `docs/measurements/2026-11-30-cluster-kind.md` (read that one first: machine, method, reliability
of `kind create` on 2 vCPU VMs and the step table are not repeated here). No DevDesk code was touched. The probe answers the closed list of
cases that was left open before cluster creation (OC-59b3): the shape of `--config`, the `--wait` line and its expiry, the node names of a
multi-node profile, the proxy argv, and the texts of the refusals.

Reading convention: **Measured** = observed, text reproduced as is (`<name>` is the cluster name, `<49a>` a 49-character name, `<credentials>` the
fake `<credentials>` pair the probe used). Where a value varies the placeholder says so. No kubeconfig left the VMs, no registry was logged in,
no address of the lab network or host name is reproduced.

## Machine, versions, method

Same VMs as the first measure (`tools/engine-vms`, 2 vCPU, 3 GiB, Ubuntu 24.04, restored from `clean`), 2026-11-30 between 14:45 and 16:15 UTC.

| | |
|---|---|
| Docker | N = 29.10.1 (kind 0.33.0, node v1.37.0), N-1 = 28.5.2 (kind 0.32.0, node v1.36.1), rootful |
| Podman | N = 6.2.1 (kind 0.33.0), N-1 = 5.8.11 (kind 0.32.0), rootless, `KIND_EXPERIMENTAL_PROVIDER=podman` unless a case says otherwise |
| Depth | full on Docker N and Podman N; Docker N-1 and Podman N-1: `kind version`, the pull failure, `--wait`, name taken (the cases whose text could differ) |

Every call had `--kubeconfig <fresh file>` (so `~/.kube` was never touched) and its stderr captured without a terminal. Durations are wall clock.
Long kubeadm output (about 200 lines) is not reproduced; the `ERROR:` line and the line that matters are.

## Case table (one line per case)

| # | Case | Result |
|---|---|---|
| 1 | name already taken | exit 1 in 0.1 to 0.2 s, one `ERROR:` line, nothing created, nothing changed |
| 2 | node image absent | exit 1 after 14 to 18 s, a pull error, nothing left, no kubeconfig |
| 3 | no rootless delegation | **not reproducible** (see section 3) |
| 4 | engine stopped or unreachable | exit 1 at once on `get clusters`, `get nodes`, `create`, `delete`; `kind version` still exit 0 |
| 5 | `--wait 5s` | on expiry: **exit 0**, a warning line, the cluster and its kubeconfig stay |
| 6 | `kind version` | one stdout line, nothing on stderr |
| 7 | `--config -` | **read from stdin**, accepted |
| 8 | explicit `KIND_EXPERIMENTAL_PROVIDER` | first stderr lines measured; an invalid value is ignored with a line |
| 9 | `ps --filter label=io.x-k8s.kind.cluster` | lists every node, Docker and Podman; it is what kind itself runs |
| 10 | multi-node names | `-control-plane`, `-control-planeN`, `-worker`, `-workerN`, `-external-load-balancer` from **two** control planes |
| 11 | `<kubeconfig>.lock` | **no** lock file seen (create, delete, both engines) |
| 12 | proxy in the argv | **YES**: `-e HTTPS_PROXY=<value>` in the argv of the engine's `run`, both engines |
| 13 | Podman node volume | removed by `delete` (1 before, 0 after) |

## 1. A cluster name already taken (case 1)

`kind create cluster --name pr --kubeconfig <other file>` with a cluster `pr` running. Same on Docker N, Docker N-1, Podman N, Podman N-1:

```
ERROR: failed to create cluster: node(s) already exist for a cluster with the name "pr"
```

Exit 1, 0.1 s (Docker) to 0.2 s (Podman); on Podman the two provider lines come first (`using podman due to KIND_EXPERIMENTAL_PROVIDER`,
`enabling experimental podman provider`), nothing else. Left: the running cluster, untouched; **no** `Creating cluster` line, no new container,
no new kubeconfig (the second file was not created); with the **same** kubeconfig file the file's checksum is unchanged. The refusal is made by
kind from the node list (by label), before any step.

## 2. A node image that does not exist (case 2)

`kind create cluster --name probe --image kindest/node:v0.0.0-probe --kubeconfig <file>`.

Docker N (0.33.0), exit 1, 14.6 s (N-1: 17.2 s, same words, the emoji of the first line has no variation selector):

```
Creating cluster "probe" ...
 • Ensuring node image (kindest/node:v0.0.0-probe) 🖼️  ...
 ✗ Ensuring node image (kindest/node:v0.0.0-probe) 🖼️
ERROR: failed to create cluster: failed to pull image "kindest/node:v0.0.0-probe": command "docker pull kindest/node:v0.0.0-probe" failed with error: exit status 1

Command Output: Error response from daemon: manifest for kindest/node:v0.0.0-probe not found: manifest unknown: manifest unknown
```

Podman N (6.2.1), exit 1, 14.1 s (N-1 5.8.11: 17.7 s, same text), two provider lines first, the same three step lines, then:

```
ERROR: failed to create cluster: failed to pull image "docker.io/kindest/node:v0.0.0-probe": command "podman pull docker.io/kindest/node:v0.0.0-probe" failed with error: exit status 125

Command Output: Trying to pull docker.io/kindest/node:v0.0.0-probe...
Error: unable to copy from source docker://kindest/node:v0.0.0-probe: initializing source docker://kindest/node:v0.0.0-probe: reading manifest v0.0.0-probe in docker.io/kindest/node: manifest unknown
```

The marker that is common to both engines is `failed to pull image "<image>"`. Left: nothing (no container, no volume, no kubeconfig file;
the `kind` network created by an earlier run stays, as measured before). **Limit**: this is a pull of a tag that does not exist (the registry
answered `manifest unknown`); a pull refused for a network, a rate-limit or an authentication reason was not produced (no network cut, no
login), so the other causes of `failed to pull image` have no measured text.

## 3. Rootless without delegation (case 3)

Not reproducible in the VM. The drop-in `user@.service.d/delegate.conf` (`Delegate=cpu cpuset io memory pids`) was replaced, the user manager
restarted, a creation run, and the drop-in restored (checked after: same content, controllers `cpuset cpu io memory pids`):

| User manager state | Controllers of `user@2000.service` | `kind create` (Podman N) |
|---|---|---|
| Drop-in removed | `cpu memory pids` (systemd's own default for `user@`) | **succeeds** (90.3 s) |
| `Delegate=pids` | `cpu memory pids` (systemd does not go below its default) | **succeeds** (93.0 s) |
| `Delegate=no` | the user manager does not start (`user@2000.service` fails, `/run/user/2000` absent) | `ERROR: failed to create cluster: failed to get podman info (podman info --format json): "": command "podman info --format json" failed with error: exit status 1`, then `Command Output: Failed to obtain podman configuration: lstat /run/user/2000: no such file or directory` |

So on this systemd the removal of the drop-in only costs `cpuset` and `io`, which kind does not need; and the one setting that removes more makes
the whole user session disappear, which is a different failure (no user runtime directory), not the one the story names. The error text of a
cluster that needs a controller that is not delegated was **not obtained**: no `ClassRootlessDelegation` text exists.

## 4. An engine that is stopped or unreachable, seen by kind (case 4)

Docker N: `systemctl stop docker docker.socket`, then:

| Command | Exit | stderr (the useful lines) |
|---|---|---|
| `kind version` | 0 | none (stdout `kind v0.33.0 go1.26.7 linux/amd64`) |
| `kind get clusters` | 1 | `ERROR: failed to list clusters: command "docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}'" failed with error: exit status 1`, blank line, `Command Output: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?` |
| `kind get nodes --name zz` | 1 | `ERROR: failed to list nodes: command "docker ps -a --filter label=io.x-k8s.kind.cluster=zz --format '{{.Names}}'" failed with error: exit status 1`, same `Command Output:` |
| `kind create cluster --name stopped ...` | 1 | `ERROR: failed to create cluster: failed to get docker info: command "docker info --format '{{json .}}'" failed with error: exit status 1`, then `Command Output: {"ID":"","Containers":0,...}` (the zero-valued JSON of `docker info`, one very long line), then `Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?` |
| `kind delete cluster --name stopped ...` | 1 | `Deleting cluster "stopped" ...`, then `ERROR: failed to delete cluster "stopped": error listing nodes: failed to list nodes: command "docker ps -a --filter label=io.x-k8s.kind.cluster=stopped --format '{{.Names}}'" failed with error: exit status 1`, `Command Output: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?` |

All of them in 0.0 to 0.1 s; no kubeconfig file is written; nothing was left. `delete` **fails** (exit 1) when the engine is down: it is not the
"exit 0, nothing happened" of an unknown cluster. Docker was started again afterwards and held zero containers.

Rootless Podman has no daemon to stop; the equivalent measured is an unreachable engine, `CONTAINER_HOST=unix:///nonexistent.sock` (a variable
DevDesk itself refuses to inherit, set here only to make the engine unreachable):

| Command | Exit | stderr |
|---|---|---|
| `kind get clusters` | 1 | the two provider lines, then `ERROR: failed to list clusters: command "podman ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}'" failed with error: exit status 125`, `Command Output: Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, or try `podman machine init` and `podman machine start` to manage a new Linux VM`, `Error: unable to connect to Podman socket: Get "http://d/v6.2.1/libpod/_ping": dial unix /nonexistent.sock: connect: no such file or directory` |
| `kind create cluster` | 1 | the two provider lines, `ERROR: failed to create cluster: failed to get podman info (podman info --format json): "OS: linux/amd64\nprovider: qemu\nversion: 6.2.1\n\n": command "podman info --format json" failed with error: exit status 125`, then the same `Command Output: Cannot connect to Podman...` and `Error: unable to connect...` lines, then three lines `OS: linux/amd64`, `provider: qemu`, `version: 6.2.1` |
| `kind delete cluster` | 1 | the two provider lines, `Deleting cluster "stopped" ...`, `ERROR: failed to delete cluster "stopped": error listing nodes: failed to list nodes: command "podman ps -a --filter label=io.x-k8s.kind.cluster=stopped --format '{{.Names}}'" failed with error: exit status 125`, same `Command Output` / `Error:` lines |

Where the binary of the engine is absent (measured on the VM that has only the other engine), with `KIND_EXPERIMENTAL_PROVIDER=docker` or `podman`
or `nerdctl` set to the missing one: exit 1, `ERROR: failed to list clusters: command "<engine> ps -a --filter ..." failed with error: exec: "<engine>": executable file not found in $PATH`
then `Command Output: ` empty (with `podman`: `ERROR: failed to check podman version: command "podman --version" failed with error: exec: "podman": executable file not found in $PATH`).

## 5. `--wait` (case 5)

`kind create cluster --name w5 --wait 5s --kubeconfig <file>`, Docker N, Docker N-1, Podman N, Podman N-1 (all four, one run each after a retry for the
usual kubeadm timeout). The same on the four. After `Installing StorageClass` kind prints (bytes: `≤` U+2264, `⏳` U+23F3, `⚠` U+26A0 with U+FE0F on 0.33.0 and **without** it on 0.32.0):

```
 • Waiting ≤ 5s for control-plane = Ready ⏳  ...
 ✗ Waiting ≤ 5s for control-plane = Ready ⏳
 • WARNING: Timed out waiting for Ready ⚠️
Set kubectl context to "kind-w5"
You can now use your cluster with:

kubectl cluster-info --context kind-w5 --kubeconfig <file>

<closing line>
```

- **Exit code 0** at the expiry. The end line of the waiting step is `✗` (failure mark), then the `WARNING:` line, then the normal footer. There is no
  `ERROR:` line and nothing says the cluster is not ready except the warning line.
- **The cluster stays**: the node container is running, the kubeconfig file is written (mode 0600, six mentions of `kind-w5`), the context is set.
- Duration of the whole call: 77 s (Docker N), 106 s (Docker N-1), 110.5 s (Podman N), 130.6 s (Podman N-1), the same as without `--wait`
  plus the 5 s wait: the wait starts after `Installing StorageClass`, so a wait that is shorter than the real readiness (about 25 s) costs 5 s and
  gives a warning, not an error. A wait **longer** than the readiness was not run in this probe (kind then ends the step with `✓`, not measured here).
- The format of the duration given to the flag is Go's `time.Duration` text (`5s` was accepted; `5m0s` was not tried).
- A failed creation with `--wait` (kubeadm timeout) is the same as without it: `✗ Starting control-plane`, `Deleted nodes: [...]`, `ERROR: ...`, exit 1
  (observed on the first attempt of Docker N).

## 6. `kind version` (case 6)

stdout, nothing on stderr, exit 0, 0.0 to 0.2 s, on any engine and with the engine stopped:

| kind | stdout |
|---|---|
| 0.33.0 | `kind v0.33.0 go1.26.7 linux/amd64` |
| 0.32.0 | `kind v0.32.0 go1.26.3 linux/amd64` |

`kind version --help` lists no flag beyond `-h` (global flags `-q, --quiet` and `-v, --verbosity`). A parser that takes the first `v?MAJ.MIN.PATCH` of stdout
reads `0.33.0` and `0.32.0`.

## 7. The configuration on standard input (case 7)

`kind create cluster --name <name> --config - --kubeconfig <file>` with the YAML on stdin (`kind: Cluster`, `apiVersion: kind.x-k8s.io/v1alpha4`, a
`nodes:` list) **is read and applied**, on Docker and Podman: the nodes created were the ones of the piped configuration (section 8). No refusal
text exists. No temporary file is needed. The configuration was not echoed on stderr. A configuration that is invalid (a wrong `apiVersion`, an unknown role) was **not** tried,
so the text kind gives for a rejected configuration is not known.

## 8. The provider lines (case 8)

First stderr lines of `kind get clusters` (and the same two lines on every command, before `Creating cluster`):

| `KIND_EXPERIMENTAL_PROVIDER` | Engine present | stderr, exit |
|---|---|---|
| `docker` (Docker VM) | docker | `using docker due to KIND_EXPERIMENTAL_PROVIDER` then `No kind clusters found.`, exit 0 (**one** provider line, no "enabling" line) |
| `podman` (Podman VM) | podman | `using podman due to KIND_EXPERIMENTAL_PROVIDER`, `enabling experimental podman provider`, then `No kind clusters found.`, exit 0 |
| unset (Podman VM, no docker binary) | podman only | **only** `enabling experimental podman provider`, then `No kind clusters found.`, exit 0: kind found Podman by itself, with no `using ...` line |
| `docker` (Podman VM) | none | `using docker due to KIND_EXPERIMENTAL_PROVIDER`, `ERROR: failed to list clusters: ... exec: "docker": executable file not found in $PATH`, exit 1 |
| `podman` (Docker VM) | none | `using podman due to KIND_EXPERIMENTAL_PROVIDER`, `enabling experimental podman provider`, `ERROR: failed to check podman version: command "podman --version" failed with error: exec: "podman": executable file not found in $PATH`, `Command Output: `, exit 1 |
| `nerdctl` | none | `using nerdctl due to KIND_EXPERIMENTAL_PROVIDER`, then the `ERROR: failed to list clusters: command "nerdctl ps -a ..." ... executable file not found in $PATH`, exit 1: **an unknown-but-known provider name is attempted** |
| `bogus` (Docker VM) | docker | first line `ignoring unknown value "bogus" for KIND_EXPERIMENTAL_PROVIDER`, then kind falls back to its default provider (it ran a full creation on Docker, which failed with the kubeadm timeout of the VM) |

The Docker N-1 text of the `docker` and `nerdctl` lines is the same. **Not measured**: the default pick when both engines are installed (no VM holds both).

## 9. The label filter without a value (case 9)

`<engine> ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Names}}'` against the filter with a value, one cluster then two clusters (Docker N, Podman N; Docker N-1
and Podman N-1 ran one cluster):

| Filter | One cluster `pr` | Two clusters `pr`, `w5` |
|---|---|---|
| `label=io.x-k8s.kind.cluster` | `pr-control-plane` | `w5-control-plane`, `pr-control-plane` (both) |
| `label=io.x-k8s.kind.cluster=pr` | `pr-control-plane` | `pr-control-plane` |
| `label=io.x-k8s.kind.cluster=w5` | | `w5-control-plane` |
| `label=io.x-k8s.kind.cluster=zz` | nothing | |

On Docker and on Podman alike. The filter without a value is also **what kind itself runs** for `get clusters`
(`ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}'`, visible in the engine-down error above) and `get nodes` runs the
same with `=<name>`. The two-cluster listing on Podman was taken from `kind get clusters` and `kind get nodes --name w5` (`pr` and `w5`, then
`w5-control-plane`) with the Podman `ps` filter of the one-cluster run; Podman with two clusters side by side and the bare filter was not run as a separate `ps`.

## 10. Node names of a multi-node profile (case 10)

Observed with a `ps -a` loop (0.5 s) during `Preparing nodes`, on Docker N and Podman N. The config on stdin: N times `- role: control-plane`, M times `- role: worker`.

| Profile | Nodes (label `io.x-k8s.kind.role`) |
|---|---|
| 1 control plane, 1 worker | `<name>-control-plane` (`control-plane`), `<name>-worker` (`worker`) |
| 2 control planes | `<name>-control-plane`, `<name>-control-plane2` (both `control-plane`), `<name>-external-load-balancer` (`external-load-balancer`) |
| 3 control planes, 1 worker | `<name>-control-plane`, `<name>-control-plane2`, `<name>-control-plane3`, `<name>-worker`, `<name>-external-load-balancer` |

- **The load balancer appears from two control planes** (it did not with one, with or without a worker). It is created **first** (Docker: 8.2 s into the creation with 2 control planes, the
  two control planes 1 s later; Podman: with 3 control planes the first control plane at 4.7 s, the others and the worker at 38 s, the balancer at 46 s).
- The step list gains one line between `Preparing nodes` and `Writing configuration`: ` • Configuring the external load balancer ⚖️  ...` and ` ✓ Configuring the external load balancer ⚖️`
  (bytes `E2 9A 96 EF B8 8F`). `Preparing nodes` prints one emoji per node (`📦 📦 ...`, four for 3+1).
- The cluster's **API port is published by the balancer** (`--publish=127.0.0.1:<port>:6443/tcp` in the balancer's `run`), its image is
  `docker.io/envoyproxy/envoy:v1.36.2` (pulled on first use; not part of the node image).
- Names: `-workerN` for the second worker onward was not run (one worker only), `-control-planeN` from the second (no number on the first).
- `delete cluster` lists the nodes in a random order: `Deleted nodes: ["<name>-external-load-balancer" "<name>-control-plane" "<name>-control-plane2"]`.
  Durations: Docker 5.0 to 6.1 s (3 to 5 nodes), Podman 11.3 to 13.2 s.

Name length with 2 control planes (the limit is the hostname, 64 bytes on Docker 29 and the balancer's name `-external-load-balancer` is 23 characters):

| Name length | Docker N | Podman N |
|---|---|---|
| 40 (balancer name 63) | the three nodes created, creation went on to `Starting control-plane` before being killed at 19 s (not run to the end) | same, killed at 47 s |
| 41 (balancer name 64) | the three nodes created, went on to `Starting control-plane`, killed at 20 s (not run to the end) | same, killed at 51 s |
| 49 (balancer name 72) | **fails at `Preparing nodes`, exit 1, 0 s**: `Command Output: docker: Error response from daemon: hostname "<49a>-external-load-balancer" is too long (maximum 64 bytes)` after the whole balancer `run` argv and the envoy configuration printed in the error | **fails at `Preparing nodes`, exit 1**: `Command Output: Error: OCI runtime error: crun: sethostname: Invalid argument` |

So the balancer breaks the 49-character limit of a single control plane; 40 is the largest name for which the balancer's name fits in 63 characters, 41 was
accepted by the engine at the `run` but the end of a 41 creation was not observed (the hostname limit is 64 on Docker 29, 63 for the kubeadm node object; a name over 40
is expected to hit the late `mark-control-plane` failure of the first measure on the first control plane only if the node name exceeds 63, which `<41>-control-plane` does not,
so 41 may work: **not measured to the end**). Use 40 as the conservative limit with a balancer.

### Nodes left behind by a failed multi-node creation (Docker N, 49 characters, 2 control planes)

Measured three times, **the same each time**. kind prints `✗ Preparing nodes` and exits 1 at 0 s, with **no** `Deleted nodes:` line. The control-plane
`docker run`s were still going on in the daemon: 3 s after kind returned `docker ps -a` showed nothing, 10 s after it showed
`<49a>-control-plane Created` and `<49a>-control-plane2 Created`, 30 s after both were `Up`. They carry the labels (`io.x-k8s.kind.cluster=<49a>`).
They stay until `kind delete cluster --name <49a>` (`Deleted nodes: ["<49a>-control-plane" "<49a>-control-plane2"]`, exit 0, no file created), and **while
they exist a new creation under the same name is refused** (`node(s) already exist for a cluster with the name "<49a>"`, section 1). On Podman the same failure (balancer refused)
printed `Deleted nodes: [...]` and left nothing 12 s later. An asynchronous leftover after a multi-node failure is therefore possible on Docker: a cleanup
right after the failure must not conclude from an empty `ps` that nothing is left.

## 11. Lock files (case 11)

`find` for `*.lock*` in the directory of the kubeconfig, in `~/.kube` and in `/tmp` (depth 2), every 0.1 to 0.2 s **during** a full creation (Docker N
and Podman N), during `delete cluster` (Docker N and Podman N) and after: **no lock file was ever seen**. The kubeconfig file appears
at the end of creation (mode 0600) and is rewritten by `delete` (28 bytes left, see the first measure). Limit: a lock that exists for less than the polling
interval would be missed; `--kubeconfig <file>` was always given, so the **default `~/.kube/config`** (where client-go's `.lock` is written when kind
merges into it) was not exercised.

## 12. The proxy in the argv (case 12)

`HTTPS_PROXY=http://<credentials>@127.0.0.1:3128 HTTP_PROXY=<same>` in the environment of `kind create cluster --name pr --kubeconfig <file>` (the proxy
does not exist; the node image was local, so nothing needed it), with `ps -eo args` polled every 0.2 s in the VM.

**Result: YES, the credentials appear in the argv of the engine's `run`**, on Docker N (26 samples) and Podman N (35 samples), in no other command
(the samples that held `<credentials>` are all `docker run` / `podman run`; kind itself keeps them in its environment). The form is `-e NAME=value`, twice (upper and lower case):

```
docker run --name pr-control-plane --hostname pr-control-plane --label io.x-k8s.kind.role=control-plane --privileged ... --net kind ... -e HTTP_PROXY=http://<credentials>@127.0.0.1:3128 -e http_proxy=http://<credentials>@127.0.0.1:3128 -e HTTPS_PROXY=http://<credentials>@127.0.0.1:3128 -e https_proxy=http://<credentials>@127.0.0.1:3128 -e NO_PROXY=<list> -e no_proxy=<list> ...
podman run --name pr-control-plane --hostname pr-control-plane --label io.x-k8s.kind.role=control-plane --privileged ... -e HTTP_PROXY=http://<credentials>@127.0.0.1:3128 -e http_proxy=... -e HTTPS_PROXY=... -e https_proxy=... -e NO_PROXY=<list> -e no_proxy=<list> --device /dev/fuse ...
```

That `run` is visible to any user of the machine in `ps` (the process list shows full argv), for the duration of the engine client (a fraction of a second to a few seconds; the polling
caught it 26 and 35 times). It is **kind's** argv, written by kind from its environment, and cannot be changed by DevDesk, which can only choose not to give the variables to kind. After
the creation, `inspect` of the node shows **all six variables in `Config.Env`** with the credentials in clear (`HTTP_PROXY`, `http_proxy`, `HTTPS_PROXY`, `https_proxy`, `NO_PROXY`, `no_proxy`),
on both engines.

`NO_PROXY` of the node when only `HTTP_PROXY` and `HTTPS_PROXY` were set (case 9 of the plan list): `fc00:f853:ccd:e793::/64,<node network IPv4 subnet>,10.96.0.0/16,10.244.0.0/16,pr-control-plane,.svc,.svc.cluster,.svc.cluster.local`
(Docker: `172.18.0.0/16`; Podman: `10.89.0.0/24`), so the node is protected from proxying its own network and the cluster ranges **without** the user having to write them; this repeats the first measure.

## 13. The anonymous volume of the node on Podman (case 13)

`podman volume ls -q`: 0 before the creation, **1 while the cluster runs** (the `/var` volume of the node, an anonymous 64-hex name, mounted `volume /var`), **0 after `delete cluster`**
(Podman N and N-1). `podman ps -a` after: empty. The volume is removed with the node; nothing to clean. (Docker's `/var` volume was shown as `docker volume ls` count 3 after one
failed multi-node run in an earlier part of the probe, then not looked at again: **not measured as a separate case on Docker**.)

## What this means for the design

One line per case. "Feeds" names the decision it supports.

- **1, name taken (`ClassNameTaken`).** The text is `ERROR: failed to create cluster: node(s) already exist for a cluster with the name "<name>"`, after 0.1 s, with nothing changed. Match the substring
  `node(s) already exist for a cluster with the name "` and confirm the quoted name is the one asked. The backend's check before the call (the name is in `List`) stays the first line of defence; this
  text is the safety net for a race and for a **leftover** (section 10 shows leftovers that make a name unusable until `delete`). The `D38`/C6 pre-check can therefore also see a name taken by an orphan.
- **2, image pull (`ClassImagePull`).** Marker `failed to pull image "` (both engines, 0.32 and 0.33). The text names the image, which the request holds. It says nothing about the cause beyond the
  engine's own words (`manifest unknown` here): do not promise "network" or "authentication" from it. The pull of the image happens at the first step, `Ensuring node image`, so the failure is
  fast (14 to 18 s) and leaves nothing.
- **3, delegation.** Not reproducible: the cases cannot be classified, `ClassRootlessDelegation` has no text. Keep `ClassUnknown` for it. Do not generalise from "controllers cpu memory pids work": the
  real sentence of a missing delegation (`cpu`/`memory` absent) was not obtained.
- **4, engine unreachable.** The engine's own state is read **before** the call (`docker.ListLabeledContainers`, D38): that is enough to say `engine unavailable` with DevDesk's wording. If
  the engine goes down between the pre-check and the call, kind exits 1 at once with `ERROR: failed to list clusters` / `failed to get docker info` / `failed to get podman info` and the engine's
  line (`Cannot connect to the Docker daemon at ...`, `Cannot connect to Podman...`). Match **those** engine lines, not kind's, and classify them with the OC-24 markers. Note
  that kind prints an enormous `Command Output: {"ID":"",...}` JSON line for Docker's `info`: take the **last** line, never the first `Command Output`. `delete` fails while the engine is down (exit 1): a
  compensating delete cannot succeed then, and must say so.
- **5, `--wait` (`StepWaiting`, Q2).** The step line exists: its text between the bullet and the first ` (`/emoji is `Waiting ≤ <duration> for control-plane = Ready` (start ` • ... ⏳  ...`, end ` ✓` on success,
  ` ✗` on expiry). **Expiry is exit 0**: the tool reports success, the cluster and the kubeconfig stay, the only trace is the line ` • WARNING: Timed out waiting for Ready ⚠️` and a `✗` on the waiting step.
  The backend must read stderr and classify an exit-0 creation whose stderr holds the line `WARNING: Timed out waiting for Ready` as `ClassTimeout` (the decision of Q2), **with the cluster left in place**
  and its kubeconfig secured as for a success: that is what the tool did, and `D` then removes it. The step text for the mapping is `Waiting`, to `Waiting for the cluster`. Because the wait starts after the other steps, a
  `--wait` of `DefaultWait` (`5m0s`) costs nothing extra when the cluster is ready in time (not measured here: the long case).
- **6, `kind version` (`parseVersion`).** `kind v0.33.0 go1.26.7 linux/amd64`: the planned parser (first `v?MAJ.MIN.PATCH`) is right; the hypothesis of D49 is now a measure. The tests can use these two lines.
- **7, `--config -` (D31).** Stdin works on both engines: keep it, no temporary file, no cleanup, no 0600 file to secure. The configuration is read before the first step. The rejection text for a bad configuration is not
  known: validate it in DevDesk (it is generated, so it is never invalid) and keep `ClassUnknown` otherwise.
- **8, provider lines.** Two preambles to ignore: Docker `using docker due to KIND_EXPERIMENTAL_PROVIDER` (one line), Podman `using podman due to KIND_EXPERIMENTAL_PROVIDER` + `enabling experimental podman provider`. An unknown
  value is **ignored** with `ignoring unknown value "<value>" for KIND_EXPERIMENTAL_PROVIDER` and kind uses its default: a backend that sets the variable itself must set only `docker` or `podman`, and the preamble filter
  must also skip that line. Setting the variable always (D6) is confirmed to be the way to be sure of the provider; with Podman the variable is also what removes the autodetection ambiguity.
- **9, label filter (D45).** The filter without a value works and lists the nodes of every cluster on both engines: it can be the single `ps` of `List` (it is what kind runs). The per-entry check of the label (`Config.Labels[key]` non-empty) stays as defence, but is
  not a workaround for a measured fault. An engine contract scenario (OC-09/OC-68) would make it a contract.
- **10, multi-node (D4, Q5).** The limit table of D4 is confirmed in kind: `-control-plane` (14) for one control plane, `-control-planeN` (15) from the second, `-workerN`, and `-external-load-balancer` (23) **from two control planes**.
  So: 49 with one control plane (with or without workers), 40 with two or more (balancer name ≤ 63). No 48 tier. `RoleLoadBalancer` is a role the backend must know (`external-load-balancer`): `List` will show it, and the
  step mapping needs `Configuring the external load balancer` (folded into `Preparing node image`, or `Installing network`; it comes **before** `Writing configuration`). The API port is published on the
  balancer: for a multi-control-plane cluster the host port bindings to read are the **balancer's**, not a control plane's (D46 reads the first control plane: wrong for HA). **Leftovers after an engine-refused multi-node creation (Docker)**: the nodes
  can appear 7 to 10 s **after** kind returned, with no `Deleted nodes` line. The compensating delete of OC-63a/64 must run `delete cluster` and look again (a second `List`) after a delay, or accept that a `ClassUnknown` creation failure with
  a `Preparing nodes` `✗` may be followed by orphans; and a second creation under that name is refused until the delete.
- **11, lock files.** Nothing to clean or wait for with a dedicated `--kubeconfig`. The default kubeconfig case is out of scope (the backend always passes the dedicated file); if the default was ever
  used, a lock would have to be measured then.
- **12, proxy.** **Warn the user.** A proxy variable with credentials given to kind ends up in the argv of the engine's `run` (visible in `ps` to other local users for the length of the call) and in
  `Config.Env` of the node (readable by anyone who can `inspect`). The backend's `childEnviron` already puts the proxy in the environment only (never in kind's own argv: kind has no such flag); it cannot hide it from the engine's `run`. The
  decision for 59b3: pass the proxy to kind only when it has **no credentials**, or warn (OC-63b, §8.a) that credentials will be visible and let the user decide; never put them in DevDesk's own argv or log. The `S9` guard is unaffected (it covers DevDesk's argv, not kind's child).
  `NO_PROXY` must not be forgotten: with only `HTTP(S)_PROXY` set kind adds the node network and the cluster ranges itself.
- **13, Podman volume.** Nothing left after `delete`: OC-64 criterion 5 holds for Podman. (Docker: not measured as its own case, the first measure did not look at volumes either.)

## Not measured

- A rejected configuration (text), `--wait` longer than the readiness (the `✓` form), `5m0s` as a flag value, `-workerN` from the second worker.
- A pull that fails for a network, rate-limit or authentication reason (only `manifest unknown` was produced); the image of a node by digest in `--image` was used on N-1 only for the wait case and printed `(kindest/node:v1.36.1)` without the digest, as before.
- The text of a missing rootless delegation (section 3); rootful Podman (out of scope); Docker and Podman installed together.
- A 41-character name with two control planes **to the end** (killed at the kubeadm step); the same with a 42 to 48-character name.
- A `.lock` file for the **default** kubeconfig (always a dedicated one here), and the `~/.kube` merge behaviour.
- The anonymous volume of the node on Docker as a separate case, and `ps` of two clusters on Podman N-1 and Docker N-1 (only one cluster ran there).
- Durations are those of 2 vCPU VMs; the Docker N-1 and Podman N-1 wait cases took 106 s and 131 s because of the VM's slowness, not of `--wait`.
