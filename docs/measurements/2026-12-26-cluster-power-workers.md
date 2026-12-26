# Stop and start of a cluster of one control plane and three workers (OC-95, DEVDESK-998)

Date: 2026-12-26. Result: **GO**.

## Method

Test VMs of `tools/engine-vms` (2 vCPU, 3 GiB, restored to their clean snapshot), line N: cluster tool 0.33.0,
node image v1.37.0. Two engines: Docker 29.10.1 (rootful) and Podman 6.2.1 (rootless). The lab has no rootless
Docker.

DevDesk could not yet stop several nodes, so the engine CLI did what it does: `stop` one node at a time (workers,
then the control plane), `start` one at a time (control plane first), then `kubectl get --raw /readyz` inside the
control-plane node until `ok`.

- Pass A: two plain stop/start cycles.
- Pass B: while the cluster is stopped, two foreign containers take the previous addresses of the control plane and
  of the first worker (`run --ip`), so both get another one at start.

Checked after each start (30 s after all nodes are `Ready`): node `InternalIP`, `healthz` of each kubelet through
the API server, pods, API host port, kubeconfig file (inode, size, mtime).

## Results

| Engine | Cycle | Stop, total | Control-plane stop | `readyz` after start | All nodes `Ready` |
|---|---|---|---|---|---|
| Docker | A1 | 14.2 s | 10.8 s | 17.8 s | 18.6 s |
| Docker | A2 | 12.6 s | 10.6 s | 20.3 s | 20.9 s |
| Docker | B | 12.9 s | 10.6 s | 20.5 s | 21.7 s |
| Podman rootless | A1 | 14.7 s | 10.8 s | 16.3 s | 19.9 s |
| Podman rootless | A2 | 14.6 s | 10.7 s | 14.7 s | 19.1 s |
| Podman rootless | B | 14.2 s | 11.5 s | 24.8 s | 25.7 s |

In every cycle, on both engines:

- the four nodes came back `Ready`, each `InternalIP` equal to the address of its container;
- every kubelet answered `ok` through the API server;
- the API host port and the kubeconfig file did not change.

Addresses:

- Docker: the workers swapped addresses on the first plain cycle; in pass B all four nodes got a new address.
- Podman: every start gave all four nodes new addresses, so pass A already exercised the re-addressing.

Pods: in pass B, `local-path-provisioner` was in `Error` 30 s after the start on both engines. On Podman it was
`Running` 2 min later (5 restarts). On Docker it was not read again. `coredns`, `kindnet`, `kube-proxy` and the
control-plane components restart a few times after a start.

Creation: Docker needed 3 attempts (two failed while waiting for the control plane, at about 100 s; the third took
129 s); Podman succeeded at the first (236 s). Used memory of the VM with the four nodes at rest: about 1.2 to
1.3 GiB, against about 0.4 to 0.5 GiB with them stopped.

## Consequences

`PowerMaxNodes` goes from 1 to 4. The stop and start deadlines do not change (stop under 17 s against 2 min,
`readyz` under 26 s, contract runs included).

## Why the contract keeps one worker

The contract of the cluster tool (`TestContractClusterWorkers`) was tried with 1 control plane and 3 workers. When
recording on Docker, line N, the creation timed out 3 times out of 3; during this measurement it had failed 2 times
out of 3 on the same engine. The contract therefore keeps 1 worker (its fixtures are unchanged, and it now stops and
starts those 2 nodes), and this note is the proof for 3 workers.

## Contract run (1 control plane, 1 worker)

`stop-workers` and `start-workers` of `TestContractClusterWorkers` passed on 2026-12-26 in the four configurations.
`Backend.Start` returns once the API server answers.

| Line | Engine | `Stop` | `Start` |
|---|---|---|---|
| N | Docker | 15.8 s | 10.7 s |
| N | Podman rootless | 14.2 s | 20.8 s |
| N-1 | Docker | 16.7 s | 13.2 s |
| N-1 | Podman rootless | 12.5 s | 24.3 s |

## Not measured

- Rootless Docker.
- Three workers on line N-1.
- Clusters of several control planes (not offered).
- A node whose address is taken by another node of the same cluster in a chosen order; persistent volumes and
  user workloads after a start.
- A loaded cluster: the figures are for an empty one.
