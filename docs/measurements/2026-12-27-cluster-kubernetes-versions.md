# Every Kubernetes version of the node image table (OC-97, DEVDESK-1058)

Date: 2026-12-27. Result: **GO**. Each of the 8 images of the table created a cluster whose API server answered the
version of its tag, on Docker and on Podman.

## Method

Test VMs of `tools/engine-vms` (2 vCPU, 3 GiB, restored to their clean snapshot before each run).
`contract.sh --suite cluster verify kind <line> --engine <engine> --all-node-images`. `TestContractClusterVersions`
creates one cluster per version of the line from the default profile, reads `gitVersion` from `/version` inside the
control-plane node, then deletes it.

| Line | Cluster tool | Docker (rootful) | Podman (rootless) |
|---|---|---|---|
| N | 0.33.0 | 29.10.1 | 6.2.1 |
| N-1 | 0.32.0 | 28.5.2 | 5.8.11 |

The line N runs of the two engines ran at the same time (one VM each, same host); the line N-1 runs ran one after
the other.

## Duration of each version (creation, check and deletion)

| Line | Kubernetes | Docker | Podman |
|---|---|---|---|
| N | 1.37.0 | 233 s | 379 s |
| N | 1.36.4 | 142 s | 189 s |
| N | 1.35.8 | 124 s | 165 s |
| N | 1.34.11 | 110 s | 97 s |
| N-1 | 1.36.1 | 99 s | 138 s |
| N-1 | 1.35.5 | 101 s | 142 s |
| N-1 | 1.34.8 | 87 s | 127 s |
| N-1 | 1.33.12 | 84 s | 156 s |

The whole versions check took 372 to 831 s per engine.

## The other contracts, and the failures

- Line N-1: 6 contracts passed, 0 failed, 12 scenarios compared, on both engines.
- Line N, first pass: all four versions passed, but `TestContractClusterLifecycle/create-one-node` (the default
  cluster, not part of OC-97) failed on both engines: both attempts timed out in `kubeadm` (`wait-control-plane`,
  "could not bootstrap the admin user"). Both VMs were creating their first cluster after a restore, at the same time.
- Line N, run again without `--all-node-images`, one engine at a time: 5 passed, 1 skipped (the versions check),
  0 failed, on both engines. The first Docker rerun did not start: the VM could not reach Docker Hub right after the
  restore.
- The `kubeadm` timeout is the one already known at the first creation after a restore. It occurred on the first
  creation of most runs and sometimes on the first of the versions check, and the retry passed everywhere except in
  the first line N pass above.

## Disk

After the runs, `/` of `dd-docker` held 1.7 GB and of `dd-podman` 2.1 GB of 29 GB. This was read after later
restores, so it is **not** the peak with four node images; no run failed for lack of space.

## Not measured

The peak disk use, the size of each image and the time of the image pulls.
