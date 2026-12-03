# kind on Docker and on rootless Podman: what is left when a creation is killed, and what survives the compensating delete

Measurement note of 2026-12-03, complement of `docs/measurements/2026-11-30-cluster-kind.md` (section 3, "`kind create` killed with SIGKILL") and
`docs/measurements/2026-11-30-cluster-kind-probe.md`. Read those first: machine, reliability of `kind create` on 2 vCPU VMs and the step table are
not repeated here. No DevDesk code was touched. The probe answers the questions of OC-64b (DEVDESK-882): the cut of a creation at several
moments, the processes left, the nodes and volumes after the compensating `delete`, the dedicated kubeconfig.

Reading convention: **Measured** = observed, text reproduced as is. **Not measured** = listed as such. **Hypothesis** = a reading the numbers suggest and
no run proves. Times are wall clock, in seconds, from the start of the tool unless a column says otherwise. No kubeconfig left the VMs, no registry was
logged in, no address or host name of the lab is reproduced (the Incus host is called "the Incus host").

## Machine, versions, method

The VMs of `tools/engine-vms` (2 vCPU, 3 GiB, Ubuntu 24.04), restored from `clean` before the run, on the Incus host, in the dedicated Incus project
only. Both VMs ran their campaign **at the same time** on the same host: the timings carry that load (see "Not measured").

| | |
|---|---|
| Docker | N = 29.10.1, rootful, kind 0.33.0, node image of `KIND_N_NODE` (`tools/engine-vms/versions.env`), already pulled |
| Podman | N = 6.2.1, rootless (a non-root user), kind 0.33.0, same node image, already pulled, `KIND_EXPERIMENTAL_PROVIDER=podman` |
| N-1 | **not run** (no result of the first measure differs between N and N-1; the new late node below is not checked on N-1) |

Each call: `kind create cluster --name ddprobe-<id> --kubeconfig <fresh file in a work directory> --config - --wait 5m0s`, the configuration on stdin
(one `control-plane` node with the pinned image, as DevDesk writes it), stdin, stdout and stderr redirected to files (no terminal), `KIND_EXPERIMENTAL_PROVIDER`
set to the engine. `~/.kube` was never touched. The tool is started in the background by a bash script and killed with `kill -KILL <pid of the tool>`
(only that process: this is what `exec.CommandContext` does on a cancelled context). Moments: a fixed delay after the start (0.4 to 6 s), or the first
appearance of the line `Starting control-plane` or `Waiting` in stderr (for `Waiting`, plus 1 s). Then, in the **now** mode, `kind delete cluster --name
<name> --kubeconfig <file>` at once (what the compensation does); in the **observe** mode, nothing for 60 s, then the same `delete`.

A sampler ran every 0.5 s during the whole trial: the process list (`ps -eo pid,ppid,etimes,args` filtered on the tool and on the engine client verbs `run`,
`exec`, `logs`, `pull`, `create`, `start`, `cp`, `network`, `volume`, `inspect`, `ps`, `rm`, `stop`, `kill`), the number of containers carrying
`io.x-k8s.kind.cluster=<name>`, and every 2 s the number of volumes. Its resolution is about 0.5 s on Docker and **about 1 s on rootless Podman** (each
`podman ps` takes about 0.5 s). After the `delete`, the container count was read at 0, 5, 15, 30 and 60 s. At the end of each trial the script deleted again
and removed anything still carrying the label, so no trial depends on the one before.

Trials: Docker 31 (28 usable), Podman 33 (31 usable). A trial is **unusable** when the creation failed by itself before the moment (`kubeadm init` exit 1
on the cold VM: the tool had exited and removed its own node, "Deleted nodes" line): 3 Docker and 2 Podman, all of the `Waiting` moment, written
`missed` below.

## Case table (one line per case)

| # | Case | Result |
|---|---|---|
| 1 | Docker, kill before the node container exists (0.4 to 4 s after the start), `delete` at once | **10 of 10: the `delete` found nothing (exit 0 in 0.02 to 0.05 s) and a node appeared 0.4 to 3.8 s after it ended**, and stayed (still there 60 s later) |
| 2 | Docker, kill once the node container exists (5 s and later: 5 s, 6 s, `Starting control-plane`, `Waiting`) | 16 usable trials (10 with the `delete` at once, 6 after 60 s of observation): the `delete` removed the node (0.7 to 4.2 s), nothing came back in the 60 s that followed |
| 3 | Podman, any moment (0.4 s to `Waiting`) | 0 late node in the 23 usable trials with the `delete` at once; node removed in 4.4 to 12.3 s (5 of them were killed before the node existed, see section 2) |
| 4 | kill, then 60 s of observation, no `delete` (both engines, 8 trials each) | the node **stays running**; nothing else is created after about 5 s (Docker) |
| 5 | processes left after the kill | one engine client survives, as an orphan, in a bounded window (section 3) |
| 6 | volumes | one volume per node, removed with it by `rm -f -v` (section 5) |
| 7 | dedicated kubeconfig | **absent** at every cut and after every `delete` (section 6) |
| 8 | the shared `kind` network | stays after the `delete` on both engines (the VMs had none before the first trial) |

## 1. What was cut, and when

The first lines of the tool's stderr, with their time from the start of the tool (Docker, image local): `Ensuring node image` and `Preparing nodes` printed
within the first second; `Writing configuration` and `Starting control-plane` after the node exists; `Waiting ≤ 5m0s for control-plane = Ready` 74 to 89 s
in. The node **container** appears 4 to 5.6 s after the start on Docker (it is the engine client's `run` that creates it, for 2 to 5 s) and about 1 to 4 s on
rootless Podman. A kill before that instant is the dangerous one (section 2). On this VM:

| Moment (Docker) | Last stderr line at the kill | Container at the kill | Trials |
|---|---|---|---|
| 1 s, 2 s, 3 s, 4 s | `Preparing nodes` | none (a volume is already there from about 1 to 2 s) | 3, 2, 3, 2 now, plus 2 observe at 1 s |
| 5 s | `Preparing nodes` | present (2 of 2) | 2 |
| 6 s | `Preparing nodes` | present (3 of 3 now, 2 of 2 observe) | 5 |
| `Starting control-plane` | `Starting control-plane` | present | 3 now, 2 observe |
| `Waiting` | `Waiting ≤ 5m0s ...` | present | 2 now (+3 missed), 2 observe |

## 2. The compensating `delete` run at once

**Docker.** Kill before the node container exists (rows 1 s to 4 s: 10 trials, all of them):

| Kill at | Trials | The `delete` | Node appears, after the end of the `delete` | Still there 60 s later |
|---|---|---|---|---|
| 1 s | 3 | exit 0, 0.02 to 0.03 s, **removed nothing** | 3.3, 3.4, 3.8 s | yes (3 of 3) |
| 2 s | 2 | same | 2.3, 1.7 s | yes |
| 3 s | 3 | same | 2.3, 2.1, 0.8 s | yes |
| 4 s | 2 | same | 0.4, 0.4 s | yes |

The `delete` lists the cluster's containers by label, finds none, and exits 0: **it cannot tell "nothing made" from "not made yet"**. The container is
then created by the engine client the dead tool left behind (section 3), with the cluster label, running, with its volume. Read at 0, 5, 15, 30, 60 s
after the `delete`: 0, 1, 1, 1, 1 containers (10 of 10; the grid has 5 s steps, the finer sampler gives the 0.4 to 3.8 s above). A second `delete` removes
it (exit 0, removing the container and its volume; done by the clean-up of every one of those trials).

Kill once the container exists (5 s: 2 trials, 6 s: 3, `Starting control-plane`: 3, `Waiting`: 2, all with a container at the kill): the `delete`
**removed the node**, exit 0, 0.9 to 4.1 s, and containers read 0, 0, 0, 0, 0 at 0 to 60 s after. No late node (0 of 10).
The observe mode (kill, 60 s, `delete`): same removal, 0.7 to 4.2 s, nothing after.

**Podman (rootless).** Trials killed **before** the node container existed: five (0.4 s twice: the tool had not yet reached the node, nothing was ever
created; 1 s once, the same; 1.2 s twice: the node appeared 1.0 and 2.6 s after the kill, while the `delete` was already running, and the `delete` removed
it). In all five, nothing was found after the `delete` (0, 0, 0, 0, 0 at 0 to 60 s). Killed after the node existed: 18 usable trials with the `delete` at once, all removed, none
came back. The `delete` takes **4.4 to 12.3 s** at once after the kill (median about 6.6 s; 12.0, 12.3 s are the 10 s stop timeout) and 1.6 to 2.6 s
when the node had been quiet for 60 s (6 of 8; the two `Waiting` trials took 12.8 and 13.2 s). The node was never created after the end of a `delete` on Podman: **0 of 31** usable trials, **0 of 23** with the `delete` at once. Hypothesis: the same
race exists (the engine client `run` of the node is also a child of the tool), but it is not seen because the rootless `delete` itself takes 0.5 s to list
before it acts and the node appears within about 1 to 4 s of the start; the five cases killed before the node are too few to say it cannot happen.

## 3. Processes left after the kill

The tool itself is gone at once (exit 137) in all trials. The survivors, as orphans (parent PID 1):

| Engine | Process | Seen | Lives |
|---|---|---|---|
| Docker | the engine client's `run` that creates the node container | kill before the node exists: 12 of 12 (10 `now`, 2 observe); kill at 5 s: 2 of 2 (shorter); kill at 6 s: 2 of 5 (at most 0.8 s) | **up to 5.2 s after the kill** (4.5, 4.6, 5.0, 5.1, 5.2 s at the 1 s kill; 2.9, 3.6 s at 2 s; 2.6, 4.8, 5.0 s at 3 s; 2.2, 2.2 s at 4 s; 0.5, 1.1 s at 5 s), then it exits **by itself, having created the node** |
| Docker | the client's `exec` of the readiness `kubectl` (during `Waiting`) | 1 of 4 | 0.4 s |
| Docker | the client's `exec` of `kubeadm init` | not seen (see "Not measured") | |
| Podman | the client's `logs -f` of the node | 2 of 31 (kill at 6 s) | 0.2 s |
| Podman | the client's `run` of the node | **not seen** (sampler resolution about 1 s) | |

After the `delete`, no engine client of the tool is alive in any trial (the sampler shows only its own commands and the `delete`'s `rm`). Answer to the
question this probe was run to answer: **yes, a process survives the death of the tool, on Docker it lasts up to about 5 s, and it is exactly what creates the node
after the compensation** (10 of 10 late nodes; the 2 observe trials killed before the node show the same client). The node is created by it in the observe mode too (kill at 1 s, no `delete`: the node is there from
3.4 to 4 s after the kill and stays for the 60 s of observation, 2 of 2); nothing creates a node later than that.

## 4. The settle after the `delete`

Measured on Docker, the only place a node is created late: from the end of the `delete`, first container seen after **0.4, 0.4, 0.8, 1.7, 2.1, 2.3, 2.3,
3.3, 3.4, 3.8 s** (sampler 0.5 s); the client lives at most 5.2 s after the kill, the `delete` ending 0.05 to 0.3 s after the kill (it ran 0.02 to 0.05 s).
Nothing appeared after 3.8 s in any trial (60 s observed, 10 of 10).

- **`compensationSettle`: recommended 10 s.** Observed maximum 3.8 s after the end of the `delete`, observed life of the client 5.2 s after the kill; 10 s
  is 2.6 times the first and about twice the second, for a margin on a loaded host (these runs shared the Incus host between two VMs of 2 vCPU).
  Hypothesis: it is a margin, not a bound: the life of the client is that of an image start and grows with the load of the engine.
- **Attempts: 2** (`compensationAttempts = 2`, the value the design expected): one `delete`, the settle, a `List`, and a second `delete` when the name is listed. The
  late node comes from one orphan process that exits once, so a third pass would find nothing; the second `delete` removed the node (and its volume) in
  every trial that needed it.
- Hypothesis: on Docker a first `delete` that ran 0.02 to 0.05 s and removed nothing is the signature of the late case (every `delete` that removed a node took
  0.7 s or more); DevDesk cannot read that (`delete` exits 0 either way), so the verification must read the list after the settle, always.

## 5. Volumes

| When | Docker | Podman |
|---|---|---|
| before the creation | 0 | 0 |
| node present, creation cut | 1 | 1 |
| a volume exists before its container (Docker, kill at 1 s to 4 s) | 1 volume, 0 container for up to about 4 s | not seen |
| right after a `delete` that removed the node | **0** | **0** |
| after a `delete` that removed nothing (late case) | 1 (the late node's own, it appears with it) | n/a |
| after the second `delete` / the clean-up | 0 | 0 |

The node's volume goes with the node (`rm -f -v` is the engine call of the `delete`, seen in the process list on both engines). In **no** trial did a
volume stay without its container after a `delete` that found the node: 0 left in 59 usable trials. A volume that stays with a late node is removed
by the second `delete`. Not measured: a volume left by a node that is removed some other way than by the tool's `delete`.

## 6. The dedicated kubeconfig

`--kubeconfig <file>` pointed at a fresh file. The tool writes it only after the wait ends; therefore:

| Moment | File at the kill | After the `delete` |
|---|---|---|
| every moment, both engines (59 usable trials, including 7 at `Waiting`, 4 observed 60 s) | **absent** | **absent** (the `delete` created no file) |

So the file is **never written** by a cancelled creation and the `delete` leaves **no 28-byte residue**: the residue seen in the first measure (section 4 of
`2026-11-30-cluster-kind.md`) belongs to a **completed** creation followed by a delete. Not measured: a kill in the instant between the kubeconfig write
and the end of the tool (a window of a fraction of a second).

## 7. Durations of the `delete` after the cut

| Engine | Node present | Nothing to remove |
|---|---|---|
| Docker | 0.7 to 4.2 s (median about 2.5 s) | 0.02 to 0.05 s |
| Podman rootless | 4.4 to 12.3 s at once after the kill (1.6 to 2.6 s after 60 s of quiet, except 12.8 and 13.2 s at `Waiting`) | 0.03 to 0.04 s |

Well under `deleteTimeout` (2 min).

## Not measured

- Docker N-1 and Podman N-1, and Podman rootful (no result of the first measure differed between them; the late node on Docker N-1 is **unknown**).
- A kill in the middle of `kubeadm init` (between `Starting control-plane` and `Installing CNI`): the `starting` trials were cut within a second of
  that line, before the `exec` of `kubeadm` existed; the first measure says kubeadm goes on in the node, and the `delete` removes the node, but whether the
  `exec` client of `kubeadm` survives as an orphan was not looked at.
- A kill when the node image has to be pulled, or with a multi-node profile, a published port, a mount or a proxy; a kill by `SIGTERM` or a process-group kill.
- A busy engine or a busier VM (the late window is the life of the engine client's `run`, which depends on it); three `Waiting` trials per engine failed by
  themselves (cold `kubeadm init`), so that moment has 2 usable Docker and 1 Podman trials in the `now` mode.
- Docker Desktop and a remote engine (DEVDESK-980 measured Windows separately).
- The late node when the `delete` is slower than the node's creation on Podman (section 2).

## Contradictions with the hypotheses of `docs/architecture/clusters.md`

Noted, not corrected (project rule).

1. **"A cancelled creation: the compensation is one `Delete` and what it deletes is what the tool made"** ("Cancelling a creation", `compensateCreation`, before OC-64b). On Docker, when the cut falls in the first 4 to 5 s of the tool, that `Delete` removes **nothing** and the node is created after it (10 of 10).
   The `Undone` bilan would be true for a cluster that then appears.
2. **`cluster.NodesMayAppearWithin` = 30 s and the re-read of the list at 30 s** ("`handleCreated`", `relistAfter`): the late node appeared within 3.8 s of
   the end of the `delete`. 30 s is not wrong, it is longer than needed by a factor of 8 or more; the Warn "came back after the cancellation" is the right net,
   but it would fire in the common cancellation of the first seconds on Docker, not as an exception.
3. **"A creation cut *before* [the backend began changing the machine] is the bare `context.Canceled`, nothing was made, nothing to compensate"**
   (`Interrupted` / `InterruptedError`, `Started = cmd.Process != nil`): true for a kill before the process starts. A tool killed 0.4 to 4 s after it
   started (process started, `Started` true) is `Interrupted` and is compensated, as designed; the contradiction is only that the compensation does not
   find the node (item 1), not that it was skipped.
4. **The design (E5) expected "28 bytes of residue" after the `delete`**: not observed for a cancelled creation, the file is absent
   (section 6). It remains true after a completed creation.
5. **`docs/measurements/2026-11-30-cluster-kind.md` section 3** says that after a kill at 6 s and at 30 s the node is "left, running" and `delete` removes it:
   confirmed from 5 s on. For a kill earlier than that, on Docker, the node is **not yet there** and appears after the kill: the earlier table did not
   include a kill before the node existed.
6. **The same section says no volume was looked for**: now measured, one per node, removed with it (section 5).
7. **`deleteTimeout` = 2 min "a hypothesis to revisit with OC-68"**: the measured deletes took at most 13.2 s (Podman rootless): consistent.
