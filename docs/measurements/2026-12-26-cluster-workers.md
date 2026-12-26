# Creating a cluster with one worker (OC-91)

Measurement note of 2026-12-26. It records the first creation and deletion of a cluster of several nodes (one control plane, one worker) by the cluster tool contract, and the recording of the fixtures `create-workers`, `list-workers` and `delete-workers`. **Measured** = observed; **Not measured** = not done, written as such.

## Method

The cluster suite of `tools/engine-vms` (`cluster-contract:record`, `--keep-out`), one run per configuration on the lab test VMs (2 vCPU, 3 GiB), from a clean snapshot. The times are those of the subtests `create-workers` and `delete-workers`, every attempt included.

## Measured

| Line | Cluster tool | Engine | Creation | Attempts | Deletion |
|---|---|---|---|---|---|
| N | 0.33.0 | Docker 29.10.1, rootful | 142.56 s | 1 | 1.71 s |
| N | 0.33.0 | Podman 6.2.1, rootless | 139.83 s | 1 | 12.02 s |
| N-1 | 0.32.0 | Docker 28.5.2, rootful | 184.60 s | 2 | 4.45 s |
| N-1 | 0.32.0 | Podman 5.8.11, rootless | 142.11 s | 1 | 13.50 s |

The second attempt followed the `kubeadm` timeout already known for one node (`2026-12-04-cluster-contract-durations.md`).

## Not measured

- 2 or 3 workers, and several control planes.
- The memory a cluster of several nodes uses: `NodeMemory` stays an estimate.
- How much longer than one node a creation takes: one run per configuration does not separate it from the retries.
- Stop and start of several nodes.
