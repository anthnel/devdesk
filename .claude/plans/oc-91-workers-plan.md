# OC-91 + OC-88 — Workers in the `N` form, multi-node profiles documented, even control-planes warned (DEVDESK-994, DEVDESK-991)

One PR, branch `feat/oc-91-workers`. OC-95 (stop/start of several nodes, `PowerMaxNodes` raised to 4) is the NEXT PR:
nothing here reads a literal `1` for the power limit, `K` stays "delete only" beyond `PowerMaxNodes`, and every
"stop and start" text that depends on the limit is derived from `Capabilities.CanStopStart`, so OC-95 only moves
the constant and the user words.

## Questions for the user (the orchestrator asks; defaults let steps 1 to 7 start)

1. **Offline node image (OC-88 criterion 3) — the reserve "to be measured".** OC-89 is cancelled, so "to be measured"
   promises a measurement nobody plans. Options: (a) "Not tested by DevDesk" plus the known risk, stated as a risk:
   an image loaded with `docker load` / `podman load` may carry no registry digest, so a profile that pins it by
   digest may make the cluster tool try a pull and fail offline; reference it by the tag it was loaded under (the
   form then warns that it is not pinned); (b) keep "to be measured" as written in the story; (c) drop the offline
   paragraph. **Recommended: (a).** Blocks the wording of step 6 only.
2. **The lab scenario (OC-91 criterion 5).** Size: (a) 1 control-plane + 1 worker, (b) 1 + 2 workers. The lab VMs are
   2 vCPU / 3 GiB and half of the one-node creations already needed a second attempt (D205 measurement). Coverage:
   (i) the four configurations of the campaign (N and N-1, Docker rootful and rootless Podman), keeping
   `recordedScenarios` one product table, (ii) the N line only (then a second table). **Recommended: (a) and (i).**
   Blocks step 8 only.
3. *Non-blocking, default taken:* the per-node memory figure. (a) every node beyond the first counts
   `NodeMemory = 512 MiB`, the measured footprint of an idle one-node cluster reused as an estimate for a worker
   (warns earlier, the prudent side); (b) a lower worker figure (e.g. 256 MiB) that nothing measured. **Default (a).**
4. *Non-blocking, default taken:* a `Stop and start` line in "What will be created" when the cluster will have more
   nodes than the backend can stop and start (derived from `CanStopStart`): `not available for N nodes yet; K offers
   Delete cluster`. **Default: included** (it is the "reason of K" said before the creation; it disappears by itself
   when OC-95 raises the limit).

Hypotheses (prudent choice, said here so a reviewer can overrule):
- H1. Workers added by the field take the image of the profile's control-plane node (same Kubernetes version as the
  control plane); the profile's own workers keep theirs, in order, for the first `min(n, own)` workers.
- H2. Changing the profile resets the field to the new profile's own worker count: an override never survives a
  profile change.
- H3. At the profile's own count, the effective profile IS the profile (`Clone`, no reordering): the native
  configuration of every existing profile, the default one included, stays byte for byte the same.
- H4. The summary of a one-node cluster keeps `1 control-plane` (no new words), the help and the page say that this
  node also runs the workloads.
- H5. A pending creation of another name counts as one node in the memory estimate (its profile is not known to the
  form when it comes from another context).
- H6. The even control-planes Warn is in `Profile.Warnings`, so every reader of the warnings gets it; today the form
  is the only reader (the configuration view shows no profile warning).

## Decision to record as D250 in `docs/backlog.md` (step 6)

**D250 — The creation form overrides the workers of a profile of one control-plane, 0 to 3, without saving it; a
profile of several control-planes or more than 3 workers is shown as written; the memory Warn counts nodes with an
estimate per node; an even number of control-planes is a Warn. OC-91, OC-88, DEVDESK-994, DEVDESK-991, 2026-12-26.**
- Decision: (1) `Workers` is a cycle field (Rule 132) 0..`cluster.MaxFormWorkers` (3, the user's decision, no
  measurement, OC-89 cancelled), initialised from the profile, applied by `Profile.WithWorkers` to a copy; the profile
  is never written. (2) Greyed with its reason (Rule 130) for a profile of two control-planes or more, or of more
  than 3 workers: the topology is shown, never reduced. (3) The checks of every (profile, worker count) are computed
  in the one Cmd at opening (`ProfileChecksMsg.Warnings[choice][variant]`): moving the field re-reads nothing and
  never brings the button back to `Checking the profile...`. (4) `LowMemoryWarning` counts nodes: `NodeMemory`
  (512 MiB, an estimate, not measured) for every node beyond the first of a cluster; the one-node arithmetic and
  sentence are unchanged. (5) `EvenControlPlanesWarning(n)` for n even and >= 2, field `nodes`, never a refusal.
  (6) The contract campaign gets a second real cluster, created after the first is deleted (amends D205: one real
  cluster at a time, two per run).
- Alternatives rejected: re-running the checks on each field change (the button flickers, the socket table is read
  again); a separate pure memory Warn computed in Update (two places say the warnings); a field for the number of
  control-planes (out of scope: the story).

---

## Steps

Order: 1 and 2 in parallel; 3 after both; 4 after 3; 5 after 4; 6 after 2 and 4 (texts are constants of 2, 4, 5);
7 in parallel with 3..6 (it only needs step 1); 8 last, on the lab, after 7.

Every step: `go test ./<package>` focused, then `mise run lint`; `mise run ci` before the PR. No `t.Parallel` in
`internal/ui/clusters` and `internal/kind` (seams, registry).

### 1. Topology of a profile — `internal/cluster/topology.go` (+ `topology_test.go`)

```go
// MaxFormWorkers is the most workers the creation form offers (OC-91: the user's decision, not measured).
const MaxFormWorkers = 3

// Topology counts the nodes of p by role; a profile with no node is one control-plane.
func (p Profile) Topology() (controlPlanes, workers int)

// WorkersEditable reports whether the form may override the workers of p: one control-plane and at most
// MaxFormWorkers workers.
func (p Profile) WorkersEditable() bool

// WithWorkers returns a copy of p with n workers (H1, H3). p is never modified. When p is not editable, or n is
// outside 0..MaxFormWorkers, or n is p's own count, it returns p.Clone().
func (p Profile) WithWorkers(n int) Profile
```
Tests (table, `topology_test.go`):
- `Topology`: nil nodes → (1,0); `[cp]` → (1,0); `[w, cp]` → (1,1); `[cp,cp,cp]` → (3,0); `[cp,w,w,w,w]` → (1,4).
- `WorkersEditable`: (1,0..3) true; (2,0), (3,0), (1,4) false.
- `WithWorkers`: default profile `[cp img=X]`, n=0 → `reflect.DeepEqual` with `p` (H3); n=2 → `[cp X, w X, w X]`;
  `[w Y, cp X]` (own 1), n=1 → identical to input order (H3); n=3 → `[cp X, w Y, w X, w X]` (own worker first,
  then added ones with the cp image, control-plane first); nil nodes, n=2 → `[cp "", w "", w ""]`; nil nodes, n=0 →
  nil nodes kept; n=4 or n=-1 → `p.Clone()`; non-editable `[cp,cp,cp]`, n=1 → unchanged; the input slice is not
  aliased (modify the result, the input is intact); Ports/Mounts/APIAddress/Name copied.
- Every result passes `Validate()` (control-plane kept).
Done when: `go test ./internal/cluster -run 'Topology|WithWorkers|WorkersEditable'` green.

### 2. Per-node memory and the even control-planes Warn — `internal/cluster/resources.go`, `profile.go`

```go
// NodeMemory is what each node beyond the first of a cluster is counted for: the measured footprint of an idle
// one-node cluster (IdleClusterMemory) reused as an ESTIMATE for a worker or an extra control-plane, not measured.
const NodeMemory = 512 << 20

// Checks gains:
//   RunningNodes int // nodes of the clusters listed as running; below Running it is read as Running
func memoryShort(total int64, otherClusters, otherNodes, newNodes int) bool
// need = EngineBaselineMemory + IdleClusterMemory*otherClusters + NodeMemory*(otherNodes-otherClusters)
//        + NewClusterMemory + NodeMemory*(newNodes-1); otherNodes < otherClusters is read as otherClusters,
//        newNodes < 1 as 1.
func LowMemoryWarning(total int64, others, newNodes int) string
// newNodes <= 1: the sentence of today, byte for byte.
// newNodes > 1: "The engine has %.1f GiB of memory and %s: a new cluster of %d nodes may leave less than 1 GiB
//                (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"
func EvenControlPlanesWarning(n int) string
// "%d control-planes give etcd no more fault tolerance than %d — use an odd number" (n, n-1)
```
In `Profile.Warnings`: after the loop of node images, `if cp, _ := p.Topology(); cp >= 2 && cp%2 == 0` → 
`warn("nodes", EvenControlPlanesWarning(cp))`; the memory call becomes
`memoryShort(c.MemTotal, c.Running+c.Pending, max(c.RunningNodes, c.Running)+c.Pending, newNodes)` with
`newNodes = cp + workers` of `p.Topology()`, and `LowMemoryWarning(c.MemTotal, c.Running+c.Pending, newNodes)`.
Tests (`resources_test.go`, `profile_test.go`, new `profile_even_planes_test.go`):
- One-node regression: every existing case of `memoryShort`/`LowMemoryWarning` with `newNodes=1`,
  `otherNodes=otherClusters` gives the same result and the same sentence (golden strings unchanged).
- Threshold: total = need + 1 GiB → no Warn; total = need + 1 GiB - 1 → Warn, for newNodes 1, 2, 4 and other nodes
  3 of 1 cluster; `MemTotal = 0` → never.
- `RunningNodes` 0 with `Running` 2 → counted as 2 nodes (old facts keep the old figure).
- Sentence with newNodes 3 says `a new cluster of 3 nodes` and `an estimate`; none names the tool
  (extend `TestNoResourceSentenceNamesTheTool`, the G10 word match).
- Even planes: 2 cp → one Warn field `nodes`, text `2 control-planes give etcd no more fault tolerance than 1 — use an
  odd number`; 4 → `... than 3 ...`; 1 and 3 → none; nil nodes → none; it is never a refusal (`Validate()` nil);
  order: after the image Warns of the nodes, before the ports.
- `TestEveryProfileWarningNamesItsField` still holds (field `nodes`).
- `clustertest.CheckBackend` / `checkNodeImages`: the default profile still has no Warn.
Done when: `go test ./internal/cluster/...` green.

### 3. Checks by variant — `internal/ui/clusters/create_checks.go`, `create_ports.go`, `create_form.go` (depends 1, 2)

- `ProfileChecksMsg.Warnings` becomes `[][][]cluster.Warning`: `[choice][variant]`. The variants of a choice are
  `variantsOf(p cluster.Profile) []cluster.Profile`: for an editable profile `WithWorkers(0..MaxFormWorkers)` (4
  entries, index = worker count), else `[p]`.
- `profileChecksCmd(seq int, variants [][]cluster.Profile, caps, facts)`: clones every variant; the socket table is
  still read ONCE (`readSocketTable` over the flattened variants), `Checks` built once.
- `formFacts.runningNodes`: the node count of each listed cluster counted in `running`; `clone()` keeps it;
  `Checks.RunningNodes = facts.runningNodes`.
- `handleChecks`: dropped unless `len(Warnings) == len(choices)` and each `len(Warnings[i]) == len(variantsOf(choice i))`.
- `createForm.warnings` becomes `[][][]cluster.Warning`; `currentWarnings()` reads `[idx][variantIndex()]` (`variantIndex`
  is the worker count for an editable profile, 0 otherwise). Until step 4 the count is the profile's own one.
- Update the test helpers (`create_form_helpers_test.go` `checksOf` and the builders of `ProfileChecksMsg` in
  `create_*_test.go`, `rootless_test.go`, `internal/app/cluster_create*_test.go`): mechanical, the compiler lists them.
Tests (`create_checks_test.go`, `create_checks_seq_test.go`, `create_resources_test.go`):
- Default profile → 4 variants; a 3-cp profile → 1; the answer of an editable profile with 3 variants is dropped
  (button stays `Checking the profile...`).
- Socket table read once for 2 profiles x 4 variants that publish a port (`useListeners` counter = 1).
- Memory: `memTotal` just enough for 1 node and not for 2 → variant 0 has no memory Warn, variants 1..3 have it.
- `runningNodes` from a listed running cluster of 3 nodes → `Checks.RunningNodes = 3`; a stopped one is not counted.
- All existing form tests green with the profile's own count (no visible change yet).
Done when: `go test ./internal/ui/clusters ./internal/app` green.

### 4. The Workers field — `internal/ui/clusters/create_form.go`, `create_form_render.go` (depends 3)

- New stop `fieldWorkers` between `fieldProfile` and `fieldName` (`↑`/`↓` order Profile, Workers, Name, Create, no
  wrap). Initial focus unchanged (Profile with several profiles, else Name).
- `createForm.workers int`, set to the profile's own worker count by `newCreateForm` and by `stepProfile` (H2).
- `effective() cluster.Profile` = `profile().WithWorkers(f.workers)`; used by `summary()`, `confirm()` (the cloned
  profile of the `confirmedCreation`, G11b unchanged: still only `confirm` builds it), `nameErrors`
  (`CheckNameLimit` with the effective profile) and `currentWarnings` (step 3).
- `workersStep() shortcut.Availability` — the one reading of the header and of the handler (Rule 130):
  `reasonWorkersControlPlanes = "The profile has several control-planes: its nodes are set in the configuration"`,
  `reasonWorkersMany = "The profile has more than 3 workers: its nodes are set in the configuration"` (a test ties
  the `3` to `cluster.MaxFormWorkers`). On another field ←→ is not the field's (Profile, Name, Create keep today's
  behaviour).
- `stepWorkers(key)`: refused with `m.refuse(workersStep())` (Warn) when greyed; else `→` +1, `←` -1, cycling
  0..3 (Rule 132), then `revalidate()`, `followFocus()`. No Cmd, no I/O.
- `handleFormKey` `left`/`right`: Profile → `stepProfile`, Workers → `stepWorkers`, Create → `stepProfile` (refusal
  of today), Name → input.
- Shortcuts: the `←→` entry reads `Change workers` (disabled by `workersStep`) when the focus is on Workers, else
  `Change profile` as today: same key set in every state (Rule 130 test `ShortcutKeys`).
- Render: `workersLine()` = cycle field (Rule 132: prefix, `Workers`, `IconSelect`, `›`, value in `textStyle`); greyed:
  value and ` (set by the profile)` in `DimStyle`, the focus mark still drawn on the label. `formBody` gains a
  `workers` line index; `focusLine` handles it; `upHint` becomes `Profile, Workers and Name above`.
- Summary (from `effective()`): `Nodes` via `describeNodes` (`1 control-plane`, `1 control-plane, 1 worker`,
  `1 control-plane, 3 workers`, `3 control-planes`); `Node image` counts as today; `Time` for more than one node:
  `longer with several nodes (not measured); waits up to %d min for it to be ready`; `Stop and start` (Q4) when
  `!caps.CanStopStart(nodes)` and nodes > 1: `not available for %d nodes yet; K offers Delete cluster` (the form keeps
  the `cluster.Capabilities` it was built with).
Tests (`create_form_workers_test.go` new; adapt `create_form_render_test.go`, `_window_test.go`, `_help_test.go`,
`_footer_test.go`, `_submit_test.go`):
- Default profile: ↓ from Profile reaches Workers; → three times → `Nodes › 1 control-plane, 3 workers`; a fourth →
  wraps to 0 → `Nodes › 1 control-plane`; ← from 0 → 3.
- Warnings follow the variant with no new Cmd (`m.Update` returns nil Cmd) and the button never reads
  `Checking the profile...` after the first answer.
- `Create` with 2 workers → the `confirmedCreation` profile has `[cp, w, w]`; the form's `choices[idx].profile` is
  unchanged (deep equal before/after); with 0 workers on the default profile the confirmed profile deep-equals
  `DefaultProfile(caps, tool)` (H3).
- Profile change resets the field to the new profile's count (profile with 2 workers → field reads 2).
- 3-cp profile: field reads `0 (set by the profile)` dim; `→` → footer Warn `reasonWorkersControlPlanes`, value
  unchanged; header `←→ Change workers` disabled; summary `3 control-planes`; the even-planes Warn is absent (3) and
  present for a 2-cp profile. Profile `[cp, w x5]`: field `5`, `reasonWorkersMany`, summary `1 control-plane, 5 workers`.
- Name limit: a 45-character name with the default profile and 3 workers → accepted (workers do not count); with a
  2-cp profile → refused with `ReasonNameTooLongForProfile(40)`.
- `Stop and start` line present for 1 cp + 1 worker with `PowerMaxNodes` 1, absent with 0 workers, absent when the
  fake declares `PowerMaxNodes` 4 and the cluster has 4 nodes (OC-95 needs nothing here).
- Width/window: the body is one line longer; `TestTheFormSaysEverythingWithoutColour` and
  `TestNoTextOfTheFormNamesTheTool` cover the new texts; 80x24 window hints still exact.
Done when: `go test ./internal/ui/clusters` green and a manual `mise run dev` look at `:clusters` → `N` (Workers
row, greyed case with a 3-cp profile in a scratch context).

### 5. Help and the reason of K — `internal/ui/clusters/help.go` (depends 4)

- "Creating a cluster": the Workers field (0 to 3, starts at the profile's count, changes nothing in the
  configuration; with 0 the one node runs the workloads too; greyed with its reason for a profile of several
  control-planes or more than 3 workers, which is created as written); the memory warning counts each node with an
  estimate; a creation with workers takes longer (not measured).
- "Stopping and starting a cluster": the sentence about one node becomes derived from the declared limit (no new
  literal) and adds that a cluster created with workers has several nodes, so K offers Delete cluster for it, as
  `MsgPowerSeveralNodes` says (the constant is unchanged: OC-95 changes it).
Tests: `create_form_help_test.go` / `help_keys_test.go` assert the new sentences (`Workers`, `0 to 3`,
`set in the configuration`), G10 (no word of the tool), Rule 114 content present.
Done when: `go test ./internal/ui/clusters` green.

### 6. Documentation (OC-88 and OC-91) — docs only, plus one docs test (depends 2, 4, 5; Q1 for the offline text)

- `docs-site/docs/reference/clusters.md`:
  - "What the form shows": a `Workers` row; replace "The number of nodes comes from the profile, never from the form,
    which has no field for it" by the field's rules (0 to 3, initialised by the profile, not saved, greyed with its
    reason for several control-planes or more than 3 workers, the topology then shown as written; 0 = one node that
    also runs the workloads).
  - A new subsection "Profiles of several nodes" with: a YAML example 1 control-plane + 2 workers, a YAML example of 3
    control-planes, a YAML example with a node image from an internal registry (`registry.example.com/...@sha256:<64 hex>`,
    and the Warn it gets: outside the default repository); the true limits: a name of at most 40 characters from two
    control-planes, ports and mounts carried by the first control-plane only, `K` offers only `Delete cluster` beyond
    one node (derived wording: "beyond what stop and start support today, one node"), the memory warning per node with
    its estimate (0.5 GiB per node, not measured), an even number of control-planes gives a warning (quote
    `EvenControlPlanesWarning(2)`).
  - "Preparing the node image offline": `docker load -i node.tar` / `podman load -i node.tar` on the machine of the
    engine, then the reference in the profile; the reserve per Q1.
  - "Warnings": the memory paragraph per node, the sentence for several nodes quoted.
  - "Stopping and starting a cluster": a cluster created with workers is one of "several nodes".
- `docs/architecture/configuration.md` (`kubernetes:`): the two multi-node examples and the internal-registry image
  example, with the same limits (one paragraph, pointing to the page), and the even-planes Warn in "Warned, never
  refused".
- `docs/architecture/clusters.md`: "Profiles" (`Topology`, `WorkersEditable`, `WithWorkers`, `MaxFormWorkers`, the
  even-planes Warn); OC-61b3 section ("The two Warn": `NodeMemory`, `RunningNodes`, the formula and the sentence for
  several nodes, what is measured and what is estimated); "Creating a cluster: the form" (the Workers stop, the
  variants of the checks, the `Stop and start` and `Time` lines, the hints); "Still to come" (OC-95).
- `docs/testing/clusters.md`: a note "Tests and the Workers field (DEVDESK-994, OC-91)" and its line in Contents;
  amend "the cluster tool contract" note with the workers scenarios (after step 8) and the second real cluster.
- `docs/backlog.md`: D250 (above); amend D205 by a line ("Amended by D250").
- `.claude/CLAUDE.md`, Project Overview, `:clusters` line: `N` opens the creation form (profile, workers 0 to 3, name,
  ...).
- Test `internal/cluster/docs_page_workers_test.go`: the page holds `role: worker` twice in one example and three
  `role: control-plane` in another, `docker load`, `40 characters`, `first control-plane`, `EvenControlPlanesWarning(2)`,
  `MaxFormWorkers` written as a number; `configuration.md` holds both examples; no sentence of the new sections names
  the tool outside the `Cluster tool` data (reuse the word match of `docs_page_power_test.go`).
Done when: `go test ./internal/cluster -run ClustersPage` green; `mkdocs build --strict` if available locally (else
CI's docs job).

### 7. The multi-node contract, offline part — `internal/kind` tests only (depends 1; parallel with 3..6)

- `contract_support_test.go`: `clusterArgvRule` allows the role `w` for `create` and `delete`
  (`allowed = {"a","port","w"}` / `{"a","ghost","port","w"}`); the cleanup already matches any role of the run.
- `(*clusterContract).requestWorkers(role string, n int) cluster.Request`: `DefaultProfile(...).WithWorkers(n)` (the
  form's own path), recorded in `c.requests` so `stdinOf` sends its configuration.
- New `workers_contract_test.go`: `TestContractClusterWorkers` (`requireEngine(t)` first; runs after
  `TestContractClusterLifecycle`, file order, whose cluster is deleted by then), subtests and scenarios:
  `create-workers` (through `createRecorded`, `createRetrying` as the lifecycle; the kubeconfig checks of
  `create-one-node`; logs the duration with `t.Logf("creation took %s", d)`), `list-workers` (the cluster lists
  1 control-plane + n workers, all running; the API server published on the loopback by the control-plane only; a
  worker publishes no host port), `delete-workers` (the kubeconfig gone, the sentinel still running, the list equal
  to the list before the creation). n from Q2 (default 1).
- `contract_rule_internal_test.go`: `create cluster --name ddc-<run>-w ...` with the stdin of the role accepted; role
  `w` with another stdin refused; role `x` refused.
- `config_test.go`: `nativeConfig` of `DefaultProfile(...).WithWorkers(2)` → nodes `control-plane, worker, worker`,
  same image on the three, no `extraPortMappings` on the workers; `WithWorkers(0)` → bytes equal to
  `nativeConfig(DefaultProfile)` (H3, the one-node fixtures cannot move).
- `TestClusterContractScenariosSpellNoArgumentOfTheTool` must still pass on the new file (no `os/exec`, no argv).
Done when: `go test ./internal/kind` green (the contract skips without the gate) and `mise run lint`.

### 8. Lab recording — last step, run by the orchestrator with the user's access (depends 7; Q2)

Preconditions: an Incus host with the `dd-docker` / `dd-podman` VMs of `tools/engine-vms` (clean snapshots), the
user's access to it as described in `tools/engine-vms/README.md`; a deny-list file OUTSIDE the repository with at
least one term per line (domains, project and customer names). Never export the gate variable.

1. Dry run, nothing versioned, per configuration (Q2 (i): four runs; (ii): the first two only):
   ```bash
   DEVDESK_ENGINE_CONTRACT=1 DEVDESK_FIXTURE_DENYLIST=/path/outside/repo/denylist \
     mise run cluster-contract:record -- kind n  --engine docker --keep-out /tmp/oc91-n-docker
   DEVDESK_ENGINE_CONTRACT=1 DEVDESK_FIXTURE_DENYLIST=/path/outside/repo/denylist \
     mise run cluster-contract:record -- kind n  --engine podman --keep-out /tmp/oc91-n-podman
   DEVDESK_ENGINE_CONTRACT=1 DEVDESK_FIXTURE_DENYLIST=/path/outside/repo/denylist \
     mise run cluster-contract:record -- kind n1 --engine docker --keep-out /tmp/oc91-n1-docker
   DEVDESK_ENGINE_CONTRACT=1 DEVDESK_FIXTURE_DENYLIST=/path/outside/repo/denylist \
     mise run cluster-contract:record -- kind n1 --engine podman --keep-out /tmp/oc91-n1-podman
   ```
   `--keep-out` on purpose: a recording into the repository would rewrite the 36 one-node fixtures; only the new
   files are taken.
2. Copy only `create-workers--*`, `list-workers--*`, `delete-workers--*` from each `/tmp/oc91-*/cluster-tool/` into
   `internal/enginefixture/fixtures/cluster-tool/`; `git status` must show only added files (criterion: the one-node
   fixtures stay identical). Review the diff (public text).
3. Code that needs the files: add the three scenarios to `recordedScenarios` (`recorded_replay_test.go`; or a second
   table with its own configs if Q2 (ii)), raise `minClusterFixtures` to 48 (or 42) in
   `internal/enginefixture/cluster_versions_test.go`, extend `TestARecordedCreationSendsTheRecordedConfiguration` to
   `create-workers` (the recorded stdin equals `nativeConfig` of the request of step 7) and the `List` replay of
   `list-workers` (the engine half written by hand, as for `list-one`).
4. Verify against the versioned fixtures, per configuration:
   ```bash
   DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n
   DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n1
   ```
   The log must show `compared cluster-tool/<scenario> against ...` for the one-node AND the workers scenarios
   (a green run that compared nothing proves nothing).
5. Write the durations the contract logged in `docs/measurements/2026-12-<dd>-cluster-workers.md` (creation and
   deletion per configuration, attempts) and, only if measured, refine the `Time` line words (step 4) and the page.
Done when: `go test ./internal/kind ./internal/enginefixture` green with the new fixtures, the verify runs compared
every scenario, `docs/testing/clusters.md` (contract note: 36 → new count, scenarios, second cluster) updated.

---

## Files touched

- `internal/cluster`: `topology.go` (new), `resources.go`, `profile.go`, tests `topology_test.go`,
  `profile_even_planes_test.go`, `resources_test.go`, `profile_test.go`, `docs_page_workers_test.go`.
- `internal/ui/clusters`: `create_form.go`, `create_form_render.go`, `create_checks.go`, `create_ports.go`, `help.go`,
  tests `create_form_workers_test.go` (new) and the `create_*_test.go` helpers; `internal/app/cluster_create*_test.go`.
- `internal/kind` tests: `contract_support_test.go`, `workers_contract_test.go` (new), `contract_rule_internal_test.go`,
  `config_test.go`, `recorded_replay_test.go`; `internal/enginefixture/cluster_versions_test.go`; new fixtures under
  `internal/enginefixture/fixtures/cluster-tool/`.
- Docs: `docs-site/docs/reference/clusters.md`, `docs/architecture/clusters.md`, `docs/architecture/configuration.md`,
  `docs/testing/clusters.md`, `docs/backlog.md`, `.claude/CLAUDE.md`, `docs/measurements/...` (step 8).
- No production change in `internal/kind` (`nativeConfig` already writes the nodes in order and puts ports and mounts on
  the first control-plane), none in `internal/config` (profiles already accept workers).

## Risks and irreversible points

- **Test churn of the message shape** (`ProfileChecksMsg.Warnings` gains a level): about 40 sites, mechanical, guided by
  the compiler; done in step 3 before any visible change so a regression is caught on the old behaviour.
- **A creation with workers can exceed the 5 min wait** (`DefaultWait`) on a slow machine: the cluster is left and
  the footer says `MsgTimeoutLeft` (existing path). Not measured; step 8 gives the first figures.
- **Lab flakiness:** the kubeadm retry signature of `createRetrying` was measured for one node; a worker join can fail
  differently. If the dry run fails twice, record nothing and report (do not widen the retry blindly).
- **Memory estimate:** a Warn only; the per-node figure is an estimate (Q3) and the page says so.
- **D205 amended:** two real clusters per contract run, sequential; the run time grows by one creation and deletion
  per configuration.
- **Irreversible:** none in the product (nothing saved, no migration, `MaxFormWorkers` can move freely). The fixtures
  are public text in the history: review the diff before committing (deny list).
- **Not constraining OC-95:** `MsgPowerSeveralNodes` unchanged, the `Stop and start` summary line and the help derive
  from `CanStopStart`/`PowerMaxNodes`; OC-95 changes the limit and those words only.
