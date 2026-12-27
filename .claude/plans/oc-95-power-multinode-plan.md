# OC-95 — Stop and start a cluster of several nodes (DEVDESK-998)

One PR, branch `feat/oc-95-power-multinode`, after OC-91 (#698). Effort L. Scope (the user's decision): one
control-plane and 0 to 3 workers. Clusters of several control-planes (YAML profiles only) are NOT covered and must be
refused by shape, not only by count.

## Questions for the user (the orchestrator asks)

1. **Running the lab measurement (step 0) and the recording (step 5): who, and the go.** Both act on the Incus host
   `<lab-host>` (snapshot restore, real clusters in `dd-docker` / `dd-podman`). This machine has SSH key access
   (checked read-only on 2026-12-26: both VMs RUNNING, empty, on line `n1`, snapshot `clean` present, 2 vCPU / 3 GiB
   each; the host has 4 CPUs and about 11 GiB available). Options: (a) the orchestrator runs the commands below with
   the user's explicit go; (b) the user runs them and pastes the output. **Recommended: (a)**, one engine at a time.
   Blocks step 0 and step 5 only; steps 1 to 3 start without it.
2. **If 1 control-plane + 3 workers does not fit the lab VMs** (two creations fail for resources, not for the
   kubeadm signature): (a) raise the memory of the VM concerned to 5 GiB for the measurement only, then restore
   3 GiB (`incus config set ... limits.memory`, needs a VM restart; the host has the room); (b) measure 1 + 2
   workers and ship `PowerMaxNodes = 3`; (c) stop and report. **Recommended: (a).** Conditional: asked only if it
   happens.

Decision deferred to the measurement (criterion 4, not asked now): if pass A or pass B of step 0 fails, the
orchestrator brings the result and the options listed under "Go / no-go" to the user before step 4.

Hypotheses (prudent defaults, a reviewer can overrule):
- H1. "Docker AND rootless Podman" is the lab matrix: Docker rootful (`dd-docker`; the lab has no rootless Docker)
  and Podman rootless (`dd-podman`, user `dd`). The measurement runs on line N (kind 0.33.0, Docker 29.10.1,
  Podman 6.2.1); N-1 is covered by the contract recording of step 5.
- H2. `Start` keeps its promise of D202: it returns when the API server answers (`ProbeAPIReady` on the one
  control-plane). Workers Ready is NOT waited for by the product; it is checked by the measurement and said in the
  text ("its nodes and pods can take a minute or two"). A second probe (nodes Ready) would need a new `exec kubectl`
  site under guard N1 and parsing of `get nodes`: rejected for this story, reconsidered only if step 0 shows workers
  lagging the API by more than a minute.
- H3. `Start` stops at the first refusal of the engine (a control-plane that does not start makes starting workers
  pointless); `Stop` keeps going after a refusal (stopping more is what the user asked) and returns the first failure.
  This changes the written behaviour "the nodes behind it were still tried" for `Start` only.
- H4. A node whose role is neither control-plane nor worker (the load balancer, an unknown role) makes the cluster
  not stoppable, whatever the count.
- H5. The contract reuses the cluster of `TestContractClusterWorkers` with 3 workers (`contractWorkers = 3`) and adds
  stop and start between its list and its deletion, rather than a third real cluster per run (D205/D250: one real
  cluster at a time). Its 12 `*-workers` fixtures are re-recorded (1 + 3 nodes instead of 1 + 1); the floor stays 48.
  Stop and start run no cluster tool, so they produce no cluster-tool fixture; their evidence is the contract and the
  measurement note.

---

**As built (2026-12-26, user decision):** the contract keeps 1 worker (1 + 3 creations time out on the lab VMs) and
no fixture is re-recorded; H5 and step 5 below are superseded.

## Why the bound alone is not enough (finding)

`powerNodes` (`internal/kind/power.go`) and `Model.canPower` (`internal/ui/clusters/power.go`) count **containers**
(`len(nodes)`). A profile of 3 control-planes gets a load balancer from the tool (`list_balancer_test.go`): 4
containers, which `PowerMaxNodes = 4` would accept; 2 control-planes + balancer = 3, also accepted. The creation form
is worse: `create_form_render.go` passes `controlPlanes + workers` (no balancer) to `CanStopStart`, so a 3-cp profile
would read as stoppable there too, and `clustertest.Stopping` (line 70) counts nodes the same way. Fix: judge the
**shape** (nodes by role) everywhere, through one neutral function, and make `CanStopStart` take the shape so the
compiler lists every call site.

## Go / no-go of the measurement

- **GO** when, on both engines, pass A (two stop/start cycles) shows: every node `Ready` within 2 min of the start,
  each node's InternalIP equal to its container's address, `GET /api/v1/nodes/<node>/proxy/healthz` = `ok` for every
  node (the API server reaches each kubelet by its InternalIP: the proof that no address is stale), all kube-system
  pods Running, same API host port, kubeconfig unchanged (inode, size, mtime).
- **Pass B** (addresses forced to change) passing: no limit to write. Failing while A passes: the user chooses
  (a) ship with a written limit ("if another container took a node's address while the cluster was stopped, it may
  not come back; delete it"), (b) ship nothing for several nodes (OC-95 stops after step 3, which changes no
  behaviour), (c) a later story that pins addresses. Recommended (a) if pass C shows the one-node feature already
  has the same limit, else (b).
- **Pass A failing** on either engine: no-go, criterion 4 applies, the user decides.

---

## Steps

Order: 0 first (gate of 4). 1 then 2 and 3 (2 and 3 in parallel after 1) do not change behaviour while
`PowerMaxNodes` is 1, so they can be merged-ready before step 0 ends. 4 after GO. 5 after 2 and 4 (lab). 6 last.
Every step: focused `go test ./<pkg>`, `mise run lint`; `mise run ci` before the PR. No `t.Parallel` in
`internal/kind`, `internal/ui/clusters` (seams, lane, registry).

### 0. Lab measurement — FIRST, manual, nothing versioned but the note (Q1)

No DevDesk code can stop 4 nodes yet (`PowerMaxNodes = 1`), so the engine CLI reproduces exactly what DevDesk will
do: bare `stop <name>` / `start <name>` one node at a time in `stopOrder` / `startOrder`, then the probe of
`ProbeAPIReady`. Per engine about 20 min (reset, 1 GB node image pull, creation 3 to 5 min, passes, deletion). Run
`dd-docker` then `dd-podman`, never both at once (2 vCPU each, 4 on the host).

From the development machine:
```bash
mise run engine-vms:reset -- docker n      # clean snapshot, line N (acts on the Incus host)
ssh <lab-host>
incus --project devdesk-engine-tests exec dd-docker -- bash                    # Docker, root
# Podman: mise run engine-vms:reset -- podman n, then
# incus --project devdesk-engine-tests exec --cwd /home/dd dd-podman -- runuser -u dd -- env XDG_RUNTIME_DIR=/run/user/2000 bash
```

In the VM (Podman: set `E=podman` and `export KIND_EXPERIMENTAL_PROVIDER=podman`):
```bash
set -u; E=docker; N=m95
IMG='kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5'   # KIND_N_NODE
$E pull "docker.io/$IMG"
cat >/tmp/m95.yaml <<'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
- role: worker
- role: worker
- role: worker
EOF
ms() { date +%s%3N; }
K() { $E exec $N-control-plane kubectl --kubeconfig /etc/kubernetes/admin.conf "$@"; }
snap() {   # state of the nodes, addresses, API port, kubeconfig, memory
  echo "== $1 $(date +%T)"
  for c in $($E ps -a --filter label=io.x-k8s.kind.cluster=$N --format '{{.Names}}' | sort); do
    echo "$c $($E inspect -f '{{.State.Status}} {{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' $c)"
  done
  $E port $N-control-plane; ls -li --time-style=full-iso /tmp/m95.kubeconfig; free -m | sed -n 2p
}
check() {  # what GO requires, after a start
  K get nodes -o wide          # STATUS and INTERNAL-IP, compared with the addresses of snap
  for n in $N-control-plane $N-worker $N-worker2 $N-worker3; do echo "$n kubelet $(K get --raw /api/v1/nodes/$n/proxy/healthz 2>&1)"; done
  K get pods -A -o wide --no-headers | awk '$4!="Running"{print "NOT RUNNING:",$0}'
}
STOP="$N-worker3 $N-worker2 $N-worker $N-control-plane"     # stopOrder: workers by name reversed, then the control plane
START="$N-control-plane $N-worker $N-worker2 $N-worker3"    # startOrder
cycle() {  # $1 = label
  t=$(ms); for c in $STOP; do s=$(ms); $E stop $c >/dev/null; echo "stop $c $(( $(ms)-s )) ms"; done; echo "stop total $(( $(ms)-t )) ms"
  snap "$1 stopped"; [ -n "${PRE_START:-}" ] && eval "$PRE_START"
  t=$(ms); for c in $START; do $E start $c >/dev/null; echo "start $c +$(( $(ms)-t )) ms"; done
  until [ "$($E exec $N-control-plane kubectl --kubeconfig /etc/kubernetes/admin.conf get --raw /readyz 2>/dev/null)" = ok ]; do sleep 1; done
  echo "readyz +$(( $(ms)-t )) ms"
  until K wait --for=condition=Ready node --all --timeout=5s >/dev/null 2>&1; do
    [ $(( $(ms)-t )) -gt 300000 ] && { echo "NODES NOT READY after 5 min"; break; }; sleep 1; done
  echo "all nodes Ready +$(( $(ms)-t )) ms"; sleep 30; snap "$1 started"; check
}
t=$(ms); kind create cluster --name $N --image "$IMG" --config /tmp/m95.yaml --kubeconfig /tmp/m95.kubeconfig --wait 5m; echo "create $(( $(ms)-t )) ms"
# a second attempt after the known kubeadm timeout: kind delete cluster --name $N --kubeconfig /tmp/m95.kubeconfig, then create again
sleep 70; snap created; check
cycle A1; cycle A2                                   # pass A: two plain cycles (an allocator that does not reuse addresses shows on the 2nd)
CP=$($E inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' $N-control-plane)
W1=$($E inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' $N-worker)
PRE_START="$E run -d --name m95-x1 --network kind --ip $CP --entrypoint sleep $IMG 3600 >/dev/null; $E run -d --name m95-x2 --network kind --ip $W1 --entrypoint sleep $IMG 3600 >/dev/null"
cycle B                                              # pass B: the old addresses of the control plane and worker 1 are taken
$E rm -f m95-x1 m95-x2; unset PRE_START
kind delete cluster --name $N --kubeconfig /tmp/m95.kubeconfig; $E ps -a --filter label=io.x-k8s.kind.cluster=$N
```
Optional pass C (informative, ~5 min): the same pass B on a one-node cluster (`kind create cluster --name m95c
--image "$IMG" --kubeconfig /tmp/m95c.kubeconfig`, `STOP`/`START` = `m95c-control-plane`), to know whether today's
one-node feature already has the re-addressing limit. Then `mise run engine-vms:reset -- docker n` (and podman).
The intruders carry no cluster label, so nothing DevDesk lists counts them; `--ip` needs the subnet the `kind` network
declares (if the engine refuses `--ip`, pass B is "not measured", written as such).

Deliverable: `docs/measurements/2026-12-<dd>-cluster-power-workers.md` (method, the table per engine and pass: stop
per node and total, readyz after start, all Ready after start, addresses before/after, healthz per node, memory at
rest with 4 nodes, attempts of the creation; "Not measured" list). No hostname, no lab address beyond the private
node addresses (as the 2026-11-30 note). Done when: the note exists and the go/no-go is stated in it.

### 1. The shape of a cluster for stop and start — `internal/cluster/capabilities.go` (+ new `power_shape.go`)

```go
// PowerShape is a cluster as stop and start see it: its nodes by role.
type PowerShape struct{ ControlPlanes, Workers, Others int } // Others: the load balancer and any unknown role

func ShapeOfNodes(nodes []Node) PowerShape   // a listed cluster
func (p Profile) PowerShape() PowerShape     // a profile: Topology(), Others 0 (a profile has no balancer node)
func (s PowerShape) Nodes() int

// PowerRefusal says why a backend cannot stop and start a cluster of a shape; PowerFits is none.
type PowerRefusal int
const (
	PowerFits PowerRefusal = iota
	PowerNotDeclared          // OpStop or OpStart not declared
	PowerNoNode
	PowerSeveralControlPlanes // more than PowerMaxControlPlanes
	PowerOtherRoles           // a node of a role outside PowerRoles
	PowerTooManyNodes         // more than PowerMaxNodes
)

// Capabilities gains (zero values: no limit):
//   PowerMaxControlPlanes int    // kind: 1
//   PowerRoles            []Role // the roles stop and start handle; nil = any; kind: control-plane, worker
func (c Capabilities) PowerRefusalFor(s PowerShape) PowerRefusal // checks in the order of the constants
func (c Capabilities) CanStopStart(s PowerShape) bool            // signature change: was (nodes int)
```
- `MsgPowerSeveralNodes` is renamed `MsgPowerUnsupported`, text `Stopping and starting a cluster of this size or
  layout is not supported` (its old words become false; neutral, no number, no tool word; G10).
- `clustertest.Stopping` refuses through `PowerRefusalFor(ShapeOfNodes(...))` (today `len(Nodes) > PowerMaxNodes`).
- `Capabilities` copies hand out a copy of `PowerRoles` (as `RootlessControllers`).

Tests (`power_shape_test.go`, `capabilities_test.go`, `power_availability_test.go`, `power_errors_test.go`), caps
`{Stop, Start, PowerMaxNodes 4, PowerMaxControlPlanes 1, PowerRoles cp+worker}`:
- `[cp]` Fits; `[cp,w,w,w]` Fits; `[cp,w,w,w,w]` TooManyNodes; `[cp,cp,lb]` SeveralControlPlanes;
  `[cp,cp,cp,lb]` (4 containers) SeveralControlPlanes; `[cp,lb]` OtherRoles; `[cp,other]` OtherRoles; `[]` NoNode;
  `[w]` Fits for the shape (Start's own "no control-plane" refusal stays in the backend).
- Profiles: default → Fits; `WithWorkers(3)` → Fits; a 3-cp profile → SeveralControlPlanes; `[cp, w x4]` →
  TooManyNodes. Zero caps limits → any shape with a node Fits; no OpStop → NotDeclared.
- `UserMessage` of `ClassUnsupportedCluster` for stop/start is `MsgPowerUnsupported`; `TestNoSentenceNamesTheTool`-
  style check covers it.
Done when: `go test ./internal/cluster/...` green (callers in other packages fixed in 2 and 3).

### 2. The backend — `internal/kind/power.go`, `capabilities.go` (depends 1; parallel with 3)

- `capabilities`: `PowerMaxControlPlanes: 1`, `PowerRoles: []cluster.Role{RoleControlPlane, RoleWorker}`;
  `PowerMaxNodes` stays 1 here (step 4 moves it).
- `powerNodes`: after "no node", `capabilities.PowerRefusalFor(cluster.ShapeOfNodes(nodesOf(nodes)))` (reuse
  `nodeOf` of `list.go`: one reading of a role) → `ClassUnsupportedCluster` with a log cause per refusal
  (`several control-plane nodes`, `a node of a role stop and start do not handle`, `more nodes than the limit`);
  then the paused check (unchanged order: shape before paused, as today count before paused).
- `applyToNodes(ctx, op, name, verb, ordered, want, haltOnRefusal bool)`: `Start` passes true (H3), applying one node
  at a time and building no argv after the first refusal; `Stop` false (today's report loop).
- A seam to test 4 nodes before step 4: `swapCapabilities(t, func(*cluster.Capabilities))` in a `_test.go`
  (`capabilities` is a package var).
Tests (`power_multinode_test.go` new, `forEachEngine`, hand-written `fakecli` exchanges, limit swapped to 4):
- `[cp, w, w2, w3]` running, read in reverse order → argv `stop w3`, `stop w2`, `stop w`, `stop cp`, then nil.
- all exited → `start cp`, `start w`, `start w2`, `start w3`, then the probe `exec <cp id> kubectl ...` on the
  control-plane's id; nil once `ok`.
- partial: cp running, w2 exited → Start sends only `start w2`, probes cp; cp exited, w running → Stop sends only `stop w`.
- `start cp` refused → no `start` of a worker in the journal, no probe, `ClassUnknown`, engine line in `LogText` only.
- `stop w2` refused → `stop w` and `stop cp` still sent, the call returns the first failure (`ClassUnknown`).
- engine unavailable at `stop w3` → nothing after it, `ClassEngineUnavailable`.
- deadline during the second `stop` → `ClassTimeout`, the rest not processed; deadline during the wait → `WaitingForAPI`.
- 2cp+lb (3), 3cp+lb (4), cp+lb, cp+unknown, 1cp+4w (5) → `ClassUnsupportedCluster`, journal holds only the reads.
- a paused worker → refused before any lifecycle argv (both engines).
- `TestAClusterOfSeveralNodesIsNeitherStoppedNorStarted` becomes the 1cp+4w (beyond the limit) case;
  `TestNoFunctionOfTheBackendSpellsALifecycleVerbOfTheEngine`, `assertNeutral`, G6 unchanged and green.
Done when: `go test ./internal/kind` green.

### 3. The view — `internal/ui/clusters/power.go`, `create_form_render.go`, `help.go`, `delete.go` (depends 1)

- `canPower(c)` = `caps().CanStopStart(cluster.ShapeOfNodes(c.Nodes)) && !hasPaused(c)`.
- `newPowerTarget`, the reason line by `PowerRefusalFor` (each <= 70 cells, no tool word):
  TooManyNodes `Stop and start handle up to %d nodes; this cluster has %d.` (from `PowerMaxNodes`);
  SeveralControlPlanes `Stop and start do not handle a cluster of several control planes.`;
  OtherRoles `A node of this cluster has a role stop and start do not handle.`; NoNode and paused unchanged.
- `msgStartEffect`: `Start brings its nodes back and waits until its API server answers.` when the cluster has more
  than one node (one node keeps today's sentence byte for byte); `msgStartPods` becomes `Its nodes and pods can take a
  minute or two to be ready.` for several nodes (H2).
- Create form summary: `caps.PowerRefusalFor(effective().PowerShape())`; `Stop and start` line for TooManyNodes
  (`not available for %d nodes yet; K offers Delete cluster`, unchanged) and for SeveralControlPlanes (`not available
  for several control planes; K offers Delete cluster`).
- `powerLimitHelp`: derived from `PowerMaxControlPlanes` and `PowerMaxNodes`: with 1 and N>1, `Only a cluster of one
  control plane and up to <N-1> workers can be stopped or started. For any other cluster, or one with a paused node, K
  offers Delete cluster and says why.`; the cases 0 and 1 kept. Stopping a cluster of several nodes takes about ten
  seconds per node (already said) — keep.
- `stopParagraph`: logic unchanged (reads `stoppable`); its "cannot stop" sentence stays true for several control
  planes. Check `deleteTarget.stoppable` reads the new `canPower`.
Tests (`power_choice_test.go`, `power_gesture_support_test.go`, `power_stale_test.go`, `power_help_test.go`,
`create_form_workers_test.go`, `power_delete_sentence_test.go`, `internal/app/cluster_power_gesture_test.go`), with
the fake at limit 4 / cp 1:
- 1cp+3w running → `Stop cluster`, `Delete cluster`; stopped → `Start cluster` with the plural sentence; partial 2 of
  4 → `Start cluster`, `Stop cluster`, title `— partial, 2 of 4 nodes running`.
- 3cp+lb (4 nodes) → `Delete cluster` alone and the several-control-planes line; 1cp+4w → the `up to 4 nodes` line.
- The pick: a frozen 1cp+3w, the list now 1cp+4w → `Cluster 'dev' changed — open the choice again`, nothing starts.
- Form: default profile with 3 workers and limit 4 → no `Stop and start` line; with limit 1 → the line (today);
  a 3-cp profile with limit 4 → the several-control-planes line (the bug the bound alone had).
- Delete confirmation of a running 1cp+3w with limit 4 → `msgStopWithK`; 3cp+lb → `msgCannotStop`.
- Help: the sentence derived for limits 1 and 4; G10 on every new text; `TestTheFormSaysEverythingWithoutColour` holds;
  the choice still fits 80x24 (`newPowerChoice` drops lines).
Done when: `go test ./internal/ui/clusters ./internal/app` green.

### 4. Raise the limit — after GO only (depends 0, 2, 3)

- `internal/kind/capabilities.go`: `PowerMaxNodes: 4` with the comment citing the measurement note;
  `capabilities_test.go` (`PowerMaxNodes == 4`, `PowerMaxControlPlanes == 1`, roles; the copy test).
- If step 0 measured `stop total` above 80 s on either engine: raise `stopTimeout` (`power_run.go`) to 3 min; if
  `readyz` after start above 60 s: raise `readyTimeout` and `startTimeout` together (the wait sits inside the call's
  deadline). Otherwise unchanged (estimate: 4 x ~11.5 s stop ≈ 46 s under 2 min; start ≈ 2.5 s + 6 to 8 s API).
- If the user chose the written limit of pass B: one help line and the page paragraph (step 6).
Tests: the step 2 and 3 tests that swapped the limit to 4 now also pass on the real capabilities (drop the swap where
it only stood for the constant). Done when: `go test ./internal/...` green.

### 5. Multi-node contract and fixtures — lab, Q1 (depends 2, 4)

- `contract_support_test.go`: `contractWorkers = 3` (H5).
- `workers_contract_test.go`, between `list-workers` and `delete-workers`:
  `stop-workers` (`Backend.Stop` with a 3 min context; then `List`: every node of the cluster not running, the node
  sentinel still running; the kubeconfig `Lstat` equal to before: inode, size, mode, mtime; `t.Logf` the duration),
  `start-workers` (`Backend.Start` with 4 min; nil; `List`: 4 nodes running, 1 cp + 3 workers, the API host port of
  the cp equal to the one listed before the stop, no worker publishes a port; `t.Logf` the duration). No `exec`, no
  argv in the file (`TestClusterContractScenariosSpellNoArgumentOfTheTool`); the deeper checks are step 0's.
- Replay: `recorded_replay_test.go` `create-workers` stdin = `nativeConfig(requestWorkers("w", 3))`; the hand-written
  engine half of `list-workers` with 4 nodes; `config_test.go` already covers `WithWorkers(2)`, add 3.
- Record (dry run first, then copy only the three `*-workers` files of each configuration, as OC-91 step 8):
  ```bash
  DEVDESK_ENGINE_CONTRACT=1 DEVDESK_FIXTURE_DENYLIST=/path/outside/repo/denylist \
    mise run cluster-contract:record -- kind n  --engine docker --keep-out /tmp/oc95-n-docker
  # same for: n --engine podman, n1 --engine docker, n1 --engine podman
  DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n    # then n1: the log must say "compared cluster-tool/create-workers ..."
  ```
  `git status` shows only the 12 `*-workers--*` files modified; review the diff (public text).
- Add the contract durations of stop and start (4 configurations) to the measurement note of step 0.
Done when: `go test ./internal/kind ./internal/enginefixture` green with the new fixtures; both verify runs compared
every scenario and passed `stop-workers` / `start-workers`.

### 6. Documentation (depends 4; the limit text depends on the user's pass B choice)

- `docs/backlog.md`: **D251** — stop and start a cluster of one control plane and up to 3 workers (`PowerMaxNodes`
  4, `PowerMaxControlPlanes` 1, `PowerRoles`), judged by shape; Start halts at the first refusal, Stop does not; Start
  proves the API server only; measured on the lab (note); amends D202 point 3 and its "Not measured".
- `docs/architecture/clusters.md` "Stopping and starting a cluster": the shape, the refusals and their order, H3,
  the measured figures, the re-addressing result; "Still to come": OC-95 done.
- `docs/architecture/network.md` "The API server probe": unchanged argv, one control plane probed.
- `docs/testing/clusters.md`: a note "Tests and stop and start of several nodes (DEVDESK-998, OC-95)" + Contents line;
  the contract note (workers scenario now 1 + 3, stop and start subtests).
- `docs-site/docs/reference/clusters.md` "Stopping and starting a cluster" (+ `docs_page_power_test.go`: 1 control
  plane and up to 3 workers, several control planes refused, about ten seconds per node, nodes and pods after the API).
- `.claude/CLAUDE.md` Project Overview, `:clusters`: "a cluster of one node only" → "one control plane and up to 3
  workers".
Done when: `go test ./internal/cluster -run ClustersPage` green; docs job green.

---

## Files touched

- `internal/cluster`: `capabilities.go`, `power_shape.go` (new), `errors.go`, `clustertest/stopping.go`; tests.
- `internal/kind`: `power.go`, `capabilities.go`; tests `power_multinode_test.go` (new), `power_test.go`,
  `capabilities_test.go`, `contract_support_test.go`, `workers_contract_test.go`, `recorded_replay_test.go`,
  `config_test.go`; 12 re-recorded fixtures in `internal/enginefixture/fixtures/cluster-tool/`.
- `internal/ui/clusters`: `power.go`, `create_form_render.go`, `help.go` (and `delete.go` if `stoppable` needs it);
  tests; `internal/app/cluster_power_gesture_test.go`; `power_run.go` only if step 0 says so.
- Docs: listed in step 6, plus `docs/measurements/2026-12-<dd>-cluster-power-workers.md`.

## Risks and irreversible points

- **Re-addressing (the main risk).** Nodes take an address again at start. Workers reach the control plane by name, but
  a kubelet's InternalIP and etcd's listen address are fixed at creation; pass A (two cycles) and pass B (forced) say
  whether kind recovers. Public reports disagree (a 1 cp + workers cluster recovering after a dockerd restart in
  kind issue #1685; others needing pinned addresses). Not decidable without step 0.
- **Lab capacity.** 1 + 3 nodes on 2 vCPU / 3 GiB: creation may need retries or fail (Q2). Memory per worker is not
  measured (D250 estimate 0.5 GiB per node); step 0 records it.
- **Durations.** Stop is sequential: about 46 s for 4 nodes (estimate from the one-node 11.5 s), holding the cluster
  lane that long (a creation waits). Under `stopTimeout` (2 min) with margin 2.6; step 4 adjusts on the figures.
- **Workers not Ready when Start returns** (H2): the footer says `Started` while a worker may still be NotReady for
  seconds; said in the choice and the help. A worker that never comes back is a no-go of step 0, not a product case.
- **A partial failure leaves a partial cluster** (`partial` in the list, a `ctrl+r` tells the truth): unchanged model.
- **Fixture churn:** the 12 workers fixtures are rewritten (public text, deny list, review).
- **Irreversible:** none in the product (constants and texts; no data, no migration). Lab actions are undone by the
  `clean` snapshot. The behaviour change of `Start` (H3) is a decision to record in D251.

Sources consulted for the re-addressing risk: kind issue #1685 (https://github.com/kubernetes-sigs/kind/issues/1685),
a workaround gist pinning node addresses (https://gist.github.com/DrPsychick/d99d938a3bedcd6d0aa2e71febeeff96).
