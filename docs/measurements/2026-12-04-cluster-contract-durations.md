# How long a cluster creation, a deletion and a lifecycle take, measured (kind 0.33.0 and 0.32.0, Docker and Podman)

Measurement note of 2026-12-04. It reports the durations the cluster tool contracts logged on the engine test machines, on the four configurations the
project supports, in two kinds of run: the verification of the contracts against the recorded fixtures, and the recording of those fixtures. It gives
what the figures say about the two time limits the Clusters view puts on a creation and on a deletion, and what they do not say. The limits themselves
are not changed by this note.

Reading convention: **Measured** = the duration the contract logged for the step, in seconds, as printed. Nothing is rounded except in the
"What the figures say" section, where the arithmetic is shown.

## Conditions

| | |
|---|---|
| Machines | the engine test VMs, **2 vCPU and 3 GiB of memory each**, restored from a clean snapshot before each pass |
| Engines | Docker 29.10.1 (N) and 28.5.2 (N-1), rootful; Podman 6.2.1 (N) and 5.8.11 (N-1), rootless |
| Tool | kind 0.33.0 on the N engines, kind 0.32.0 on the N-1 engines (the line of each engine) |
| Cluster | one `control-plane` node, the default profile of the tool under test, `--wait 5m0s` |
| Node image | pulled by digest by the script **before** the contracts, so no figure below includes the download of the node image (about 1 GB) |
| Steps | `create-one-node` (a creation through `Backend.Create`), `delete-one-node` (a deletion through `Backend.Delete`), `lifecycle` (the whole contract: the lists, the creation, the refused creation, the deletion, the deletion of an unknown cluster) |
| "n attempts" | the creation of the contract is retried once when the tool fails with the kubeadm signature below; the figure is the one the contract logged for that run |

## Verification of the contracts

| Configuration | `create-one-node` | `delete-one-node` | `lifecycle` |
|---|---|---|---|
| Docker 29.10.1, kind 0.33.0 | 176.46 s (2 attempts) | 3.76 s | 180.60 s |
| Podman 6.2.1, kind 0.33.0 | 131.16 s (1 attempt) | 11.96 s | 143.91 s |
| Docker 28.5.2, kind 0.32.0 | 101.80 s (1 attempt) | 3.01 s | 105.10 s |
| Podman 5.8.11, kind 0.32.0 | 206.93 s (2 attempts) | 12.84 s | 220.48 s |

## Recording of the fixtures

| Configuration | `create-one-node` | `delete-one-node` | `lifecycle` |
|---|---|---|---|
| Docker N | 170.56 s | 3.97 s | 174.86 s |
| Podman N | 226.56 s | 12.61 s | 239.98 s |
| Docker N-1 | 179.83 s (2 attempts) | 3.58 s | 183.68 s |
| Podman N-1 | 219.41 s (2 attempts) | 13.32 s | 233.40 s |

Other steps, over all the runs: the creation of a cluster whose host port is held fails after 8 to 14 s in this pass (11.3, 13.6, 12.1 and 12.7 s in `2026-12-04-cluster-port-taken.md`, 8 to 17 s in `2026-11-30-cluster-kind.md`); the list of clusters when there is none
(`list-empty`) takes 0.26 to 0.83 s.

## The kubeadm timeout

On about half of the passes on Docker N-1, Podman N-1 and Docker N, the first creation failed with the tool's `failed to init node with kubeadm` error
and, below it, `error execution phase wait-control-plane` with `could not bootstrap the admin user` and `unable to create ClusterRoleBinding`. The contract
deleted what the attempt left and tried again, and the second attempt worked every time (the "2 attempts" above). The failure is the kubeadm class of
`classifyCreate` (`ClassTimeout`): it is not the time limit of DevDesk. The earlier estimate, up to one creation in eight, was made on fewer runs and
is replaced by this observation for these machines; DevDesk itself does not retry a creation.

## What the figures say

**`createTimeout` (15 minutes, `internal/ui/clusters/create_run.go`).** The longest creation recorded is 226.56 s (3 min 47 s), 239.98 s for the longest
complete lifecycle. 900 s / 226.56 s is a margin of about 4 on these machines, and the `--wait` of the tool (5 minutes) was never reached by a
creation that worked. The limit covers one attempt with no retry. What the figures do not say: they are for a VM with 2 vCPU and 3 GiB (a faster
machine will be faster, a slower or busier one slower), for one node (a cluster of several nodes was not measured), and with the node image already
pulled. A first creation on a machine that must download the image also spends the download inside the same 15 minutes: with about 4 minutes left for
the creation itself, the other 11 minutes allow roughly 1 GB at 1.5 MB/s or more; slower than that was not measured.

**`deleteTimeout` (2 minutes, `internal/ui/clusters/delete_run.go`).** The longest deletion recorded is 13.32 s (Podman N-1); Docker took 3.0 to
4.0 s and Podman 12.0 to 13.3 s. 120 s / 13.32 s is a margin of about 9. An earlier measurement (`2026-11-30-cluster-kind.md`) saw 18.8 s while a
creation ran at the same time, which leaves a margin of about 6. The same limits apply: 2 vCPU, one node, no other load than that one case.

## Not confirmed

These are the points the runs did not settle, and no code or document should rely on them:

- the order in which `get clusters` prints several names (the recorded lists hold two names, the cluster of the run and the node sentinel, which is
  not enough to tell a sort from the order the engine returns them in; `List` sorts them itself);
- the size of the kubeconfig the tool creates: that it is larger than the 64 bytes of the residue a deletion keeps (DevDesk never reads the file; the
  contract judges it by its size);
- the `✓ Waiting` step line followed by `Ready after ...`: the recorded text of `create-one-node` holds both lines (their durations are fixed by the
  recorder), but the real wait was not measured;
- the volumes of the engine after a deletion on Podman: the contract only logs the difference there, and asserts it on Docker alone.
