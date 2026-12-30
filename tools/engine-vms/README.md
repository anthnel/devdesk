# engine-vms: disposable Docker and Podman test VMs on Incus

OC-85 (DEVDESK-795). Two throwaway Incus virtual machines, run outside CI, for the
measurements and fixture recordings of DevDesk (OC-01, OC-09b, OC-58, OC-68) against
the engine matrix. Nothing here is part of `mise run ci`.

## What exists

On the Incus host (default `jakku.home.arpa`, reached over SSH), in the dedicated
project `devdesk-engine-tests` (label `user.devdesk=engine-tests`):

| VM | Engine | Also installed |
|---|---|---|
| `dd-docker` | Docker Engine, rootful | kind (docker provider), kubectl |
| `dd-podman` | Podman, rootful and rootless (user `dd`) | kind (podman provider, rootless), kubectl, `docker-compose` (pinned) |

Each VM holds both lines of the matrix, "N" (latest stable) and "N-1" (previous
major for Docker and Podman, previous minor for kind). `versions.env` pins them
(chosen 2026-11-26): Docker 29.10.1 / 28.5.2, Podman 6.2.1 / 5.8.11, kind 0.33.0
(node v1.37.0) / 0.32.0 (node v1.36.1), kubectl 1.37.3. Node images are pinned by digest.
Switch inside a VM with `dd-use n` or `dd-use n1`; a snapshot `clean` holds the
line N state.

Why full VMs and not system containers: kind and rootless Podman need a real
systemd, cgroup v2 with delegated controllers, a kernel of their own and the
ability to load modules; an Incus container shares the host kernel and its cgroup
tree, which would measure the host and not the engine. Ubuntu 24.04 (kernel 6.8,
cgroup v2). User `dd` (uid 2000) has linger enabled and the controllers `cpu
cpuset io memory pids` delegated (`user@.service.d/delegate.conf`). Ports stay
above 1024. One VM per engine rather than per version: the lines are interchangeable
and this fits the resource ceiling.

Size: 2 vCPU, 3 GiB RAM and a 30 GiB thin disk per VM, set in the `dd-engine`
profile. Stay within half of the host's free resources; stop the VMs when idle
(`reset.sh --stop`).

## Use

```bash
mise run engine-vms:create                 # idempotent: project, profile, VMs, clean snapshot
mise run engine-vms:verify -- --smoke      # versions vs versions.env, run a container, make and delete a kind cluster
mise run engine-vms:verify -- --matrix     # check both lines (n and n1)
mise run engine-vms:reset -- podman n1     # restore the clean snapshot, then select line n1
mise run engine-vms:destroy                # asks first; removes only this project
```

The same scripts run directly (`tools/engine-vms/create.sh`). Variables:
`DD_ENGINE_VMS_HOST` (SSH host, or `local`), `DD_ENGINE_VMS_PROJECT` (must start with
`devdesk-engine-tests`), `DD_ENGINE_VMS_POOL`, `DD_ENGINE_VMS_NETWORK`, `DD_ENGINE_VMS_IMAGE`.

Access from the development machine:

```bash
ssh jakku.home.arpa
incus --project devdesk-engine-tests exec dd-docker -- bash
incus --project devdesk-engine-tests exec --cwd /home/dd dd-podman -- runuser -u dd -- \
  env XDG_RUNTIME_DIR=/run/user/2000 bash       # rootless shell
```

Compose providers in `dd-podman`: the standalone `docker-compose` is pinned in `versions.env`
and installed by `provision.sh` in `/usr/local/bin` (idempotent, sum checked, hard failure on a
mismatch). `podman-compose` is not provisioned: install the Ubuntu package without its
dependencies (`apt-get download podman-compose`, then `dpkg -i --force-depends`, after
`apt-get install python3-yaml python3-dotenv`); a plain `apt-get install podman-compose` pulls the
Ubuntu `podman` and `crun`, which then shadow the pinned static runtime. `docker-compose` talks
to the Podman API socket, which the static build does not start: run
`podman system service --time 900 unix://$XDG_RUNTIME_DIR/podman/podman.sock` first.
`create.sh` skips a VM that already has its `clean` snapshot, so a VM created before the pin
gets `docker-compose` only by running `vm/provision.sh` in it again (the snapshot does not hold it).
The two providers coexist. `podman compose` runs
the first provider it finds, `docker-compose` before `podman-compose`, so always choose one
explicitly per command: `PODMAN_COMPOSE_PROVIDER=/usr/local/bin/docker-compose podman compose ...`
(or `PODMAN_COMPOSE_PROVIDER=podman-compose`). `compose_providers` in `containers.conf` would
do the same but is not set, so nothing depends on a hidden default.

Run the campaigns inside the VM, restore with `reset.sh` afterwards.

## Contract runs

OC-09a1 (DEVDESK-806), labels and cleanup OC-09a2 (DEVDESK-943), recording OC-09a3 (DEVDESK-944). `contract.sh` runs the engine contract tests (the `*_contract_test.go` files, see
`docs/architecture/network.md`, "Engine contracts") against the engine of a VM:

```bash
DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract -- docker n        # Docker line N, rootful
DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract -- podman n1 --mode rootless
DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract -- podman n --mode rootful --no-reset
```

**Do not export `DEVDESK_ENGINE_CONTRACT`.** Set it for the one command, as above: an exported variable stays in
your shell and opens the contract gate for every later `go test`, which would then reach your own engine. No task
sets it for you.

Usage: `contract.sh verify <docker|podman> <n|n1> [--mode rootful|rootless] [--no-reset]` and
`contract.sh record <docker|podman> <n|n1> [--mode rootful|rootless] [--keep-out <dir>]` (below).

- **The gate comes first and applies on your machine.** Without `DEVDESK_ENGINE_CONTRACT=1` it prints `skipped` and
  exits 0; with `CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, `BUILDKITE` or `TF_BUILD` set it prints `refused` and exits 1, even
  with the variable; invalid arguments exit 2. None of
  these reaches the VM host. The Go tests apply the same gate again inside the VM.
- **Steps.** It builds one `linux/amd64` test binary per package that has a contract (`-trimpath`; only files known to
  git count), restores the VM's clean snapshot on the requested line (skipped with `--no-reset`, the line installed
  in the VM must still match), copies the binaries and `versions.env` to `/tmp/ddc-<run>`, runs
  `-test.run '^TestContract'` with an explicit environment (`env -i`), and removes the directory, also on failure.
  Nothing is copied back; the exit code is the contracts'. It prints how many contracts passed, were skipped and
  failed; when none passed (an engine outside N and N-1 is skipped in verify mode) the exit code stays 0 and it says
  `nothing was done by verify`.
- **The image.** `CONTRACT_IMAGE` in `versions.env` (`docker.io/library/alpine@sha256:...`, pinned by the digest of
  the multi-arch index; the date and the source are in the comment, trust on first use like the other sums) is the
  only image the contracts start. After the reset `contract.sh` pulls it into the VM, once, as the user of the mode
  (`vm_as_mode`); this script is the only place anything is pulled, the contracts run with `--pull=never` and the Go
  code never pulls. The script requires exactly `docker.io/library/alpine@sha256:<64 hex>` (and fails
  at once otherwise); the contracts get it as `DEVDESK_ENGINE_CONTRACT_IMAGE`, and their Go side accepts any
  `repository@sha256:<64 hex>`. Bumping it means reading the digest of
  the new index again from the registry and updating the comment.
- **The lab mark.** A contract that creates or removes a resource refuses to run unless
  `DEVDESK_ENGINE_CONTRACT_RUN` is set (the script sets it) and `/etc/dd/current` exists and holds `n` or `n1`:
  the file `dd-use.sh` writes in each VM. It keeps a contract that creates something from running on your own
  engine by accident. It is not a defence against someone who creates that file as root on their own machine.
- **The sentinel.** After the pull the script starts a container named `ddc-sentinel-<run>` with **no label**, in the
  store the contracts use (the user's for rootless podman, root's otherwise). The contracts label what they create
  with `devdesk.test=<run>` and remove only that. When they are done, pass or fail, the script inspects the sentinel:
  if it is gone the cleanup touched something without the label, and the run fails with that message. It then removes
  the sentinel by its id. It removes nothing else in the engine, and never prunes. If the engine does not answer after
  the contracts the failure says so, instead of blaming the cleanup; if the sentinel's creation printed no id, the
  script removes it by name before it stops. The sentinel is a container only: no sentinel network or volume.
- **The engine of the shell.** A contract run by hand refuses `DOCKER_HOST`, `DOCKER_CONTEXT`, `CONTAINER_HOST` and
  `CONTAINER_CONNECTION`; the contracts of `contract.sh` run under `env -i`. The current context of
  `~/.docker/config.json` and podman's system connections are not checked.
- **Mode.** Docker is rootful only (`--mode rootless` with docker is refused). Podman defaults to rootless, the
  mode the user `dd` runs; `--mode rootful` runs it as root. Rootless runs go through the user session of `dd`.
- **Acts on the Incus host** (`DD_ENGINE_VMS_HOST`, `DD_ENGINE_VMS_PROJECT`, as above): never run it against a host
  you do not own. It touches only the VM of the requested engine.
- The probe templates the contracts use (`version` and `info` formats) were written from the plan and have **not been
  confirmed on the VMs yet**: the first run on Docker 29.10.1 / 28.5.2 and Podman 6.2.1 / 5.8.11 is that
  confirmation, and a template an engine rejects fails the contract with the engine's own message.
- The label filters and the `inspect` templates of the cleanup are, like the probe, **not confirmed on the VMs yet**.
- **Recording** (`mise run engine-contract:record`, OC-09a3). Same gate, same steps, with the action `record`: the test binary
  runs with `DEVDESK_FIXTURE_RECORDING=1` and `DEVDESK_FIXTURE_OUT=/tmp/ddc-<run>/out` in its explicit environment (set by
  the script in the VM only, never read from your shell), the output directory is made for the user of the mode, and the
  contracts write each exchange, redacted and leak-checked, as a `.cli` fixture. When the contracts and the sentinel check
  passed, **the output directory, and nothing else**, comes back as a tar and is imported on your machine by
  `go run ./internal/enginefixture/cmd/engine-fixture-import --from <dir>`, which checks everything again (format,
  one configuration, N and N-1, leak check with your deny list and your own identities; a public IP address is a leak) and
  writes into `internal/enginefixture/fixtures`. It prints `engine-contract:record: <tool> <version> <mode>: N written,
  N unchanged, N kept, N not produced by this run`. A fixture identical to the existing one but for its date is not
  rewritten; one marked `record: skip: ...` is never touched; nothing is deleted.
  - **`--keep-out <dir>`** (absolute) sends the result to `<dir>` instead of the repository: the dry run, nothing is
    versioned (`DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract:record -- podman n --mode rootless --keep-out /tmp/oc09a-dry`).
  - **`--no-reset` is refused** (exit 2): the fixtures describe what a clean VM answers, so a recording always restores
    the clean snapshot first.
  - **The tar is untrusted input.** It is listed and refused when an entry is not `<campaign>/<name>.cli` (absolute path,
    `..`, a link, a special file, an odd name), when it is over 16 MiB or when the sizes it announces add up to more (a sparse file), then extracted into a new private temporary
    directory without `--same-owner` or `--same-permissions`; the importer reads every file again.
  - **A recording needs a deny list.** `DEVDESK_FIXTURE_DENYLIST` must name a file outside the repository with at least one term
    per line (your domains, project and customer names). The script refuses before it touches the VM when it is unset, unreadable
    or has no term, and the import runs with `--require-denylist`. Review the diff before committing: the fixtures are public
    text kept in the history. The import reports `written`, `unchanged`, `kept` against the target directory, so with
    `--keep-out` against that directory and not the repository.
- **The sentinel reaches the contracts** (OC-09b1, DEVDESK-807). Besides the run id and the image, the explicit environment of the
  contracts carries `DEVDESK_ENGINE_CONTRACT_SENTINEL=<id of the sentinel container>`, only when it is a full 64-hex id (the script
  stops otherwise): a `ps` a contract records lists the sentinel, and the recorder redacts its id and its name to a stable role, so
  two recordings give one fixture. A container, a volume or a network of the VM's own would show in a recorded list and make the fixture
  vary: a freshly reset VM has none.
- **The first scenarios** (OC-09b1) are contracts of `internal/docker` (`containers_`, `images_`, `networks_`, `volumes_` and
  `launch_contract_test.go`, see `docs/architecture/network.md`, "Engine contracts"). They use **port 18080 on 127.0.0.1** (the port
  holder of `launch/port-taken`), so a VM that listens there fails that contract naming the port; the lab VMs have nothing on it.
  Two of them send an argv the standard rule refuses, each in a narrow window: a launch that the engine refuses, and an `rmi` of an image a
  container of the run uses (it never removes the pinned image: it reads the use of the image first, and is reported if it ever
  succeeds). A process killed while such a launch is open can leave a container with no label that the cleanup by label does not
  see; `reset.sh` (the default of `contract.sh`) removes it.
- Not confirmed on the VMs yet: a real recording on the four configurations, the scenarios of OC-09b1 (the wording of the refusals,
  `inspect` of a missing container, the health state of podman, the id of the image with docker's containerd image store, the
  forms of the creation time in `ps`).

### The cluster tool contracts (`cluster-contract`, OC-68)

`contract.sh --suite cluster` runs the contracts of the cluster tool (`internal/kind`, see `docs/architecture/network.md`, "The cluster tool
contract") against a tool and its engine in the same VM. They are a suite of their own: `mise run engine-contract` never builds or runs them,
and they create real clusters.

```bash
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n                      # line N, on Docker then on rootless Podman
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n1 --engine podman    # line N-1, rootless Podman only
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract:record -- kind n --engine docker --keep-out /tmp/oc68-dry
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n --engine docker --all-node-images
```

Usage: `contract.sh --suite cluster verify kind <n|n1> [--engine docker|podman] [--mode rootful|rootless] [--no-reset] [--all-node-images]` and
`contract.sh --suite cluster record kind <n|n1> [--engine docker|podman] [--mode rootful|rootless] [--keep-out <dir>]`. The same rules as above
hold: do not export `DEVDESK_ENGINE_CONTRACT`, the gate applies first on your machine (CI markers refuse), `record` needs
`DEVDESK_FIXTURE_DENYLIST` and refuses `--no-reset`.

- **The registry directory (OC-90, `create-mirror`).** `TestContractClusterMirror` creates a cluster of one control plane and one worker
  with one registry, `ddc-probe.invalid`, whose directory and `hosts.toml` the test writes under its temporary home. In each node it checks
  that the engine reports the mount read-only and that `crictl pull` is refused on `127.0.0.1:9` rather than on a name lookup, which shows
  the node's runtime read the directory. Nothing listens there and no image is pulled.
- **Gateway API (DEVDESK-1076, `create-gateway`).** `TestContractClusterGatewayAPI` creates a cluster of one control plane and one worker with
  the ports 18080 and 18443, applies the examples of the user page inside the node, checks both routes (the certificate is made by the test),
  stops and starts the cluster, then deletes it. It pulls the Traefik and `whoami` images from Docker Hub inside the nodes, so the VM needs
  that registry. Only the creation is recorded; the commands run inside the node are not.
- **Ingress (DEVDESK-1093, `create-ingress`).** `TestContractClusterIngress` creates the same shape of cluster with the ports 18081 and 18443
  and applies the Ingress examples of the user page inside the node. It requires a 200 through an Ingress (a missing RBAC rule leaves the rollout
  and the backend's probe green), the test's own certificate on 18443 with the controller's Deployment and pod unchanged, a 404 on 18443 for an
  Ingress without `tls`, both routes again after stop and start, and nothing left after the deletion. Only the creation is recorded.
- **The engine.** Without `--engine` the script passes the line on Docker (rootful), then on rootless Podman, one VM after the other, and the
  exit code is the last failure. With `--engine` only that VM. Rootful Podman is refused (never measured with the tool), and `--mode` needs `--engine`.
- **How long.** Measured on 2026-12-04 on VMs of 2 vCPU and 3 GiB (`docs/measurements/2026-12-04-cluster-contract-durations.md`): the creation of the one
  real cluster takes 102 to 227 s (the node image is already pulled), its deletion 3 to 4 s on Docker and 12 to 13 s on Podman, the whole lifecycle 105 to 240 s,
  the rest of a verify (restore of the snapshot, build, pulls) was not timed, so 4 to 6 minutes per engine is still an estimate. About
  half of the passes needed a second attempt of the creation (the kubeadm signature), which adds the time of the failed attempt. The test binary of this suite is given 60 minutes (30 for the engine suite). A recording is the same plus the import.
- **The node image is downloaded at every pass.** After the reset the script pulls, by digest and by its qualified name (`docker.io/<image>`), the node image of the line (`KIND_N_NODE` or
  `KIND_N1_NODE` of `versions.env`, about 1 GB) as well as `CONTRACT_IMAGE`: the snapshot is clean, so nothing is cached, and the contracts never
  pull. Expect that download on every run and every engine.
- **Every Kubernetes version (`--all-node-images`, OC-97).** Off by default: run it for a change of the node image table and at each bump of the
  tool. It is for `verify` only (`record` refuses it). The script also pulls `KIND_<line>_NODE_2` to `_4` by digest, and
  `TestContractClusterVersions` (skipped otherwise) creates one cluster per version of the line, the default included, reads
  `gitVersion` from `/version` inside the control-plane node and deletes it: four clusters more, one at a time. **Disk:** four node images of
  about 1 GB each per line, next to the engine store; check the free space of the VM first (the peak use is not measured).
  **Duration:** the four creations took 6 to 14 minutes per engine on 2026-12-27
  (`docs/measurements/2026-12-27-cluster-kubernetes-versions.md`). The binary gets 200 minutes. In the log,
  each `kubernetes-<version>` subtest must say PASS, not SKIP.
- **The node sentinel.** Next to the label-less sentinel of the engine suite, the script starts `ddc-nodesentinel-<run>`, a container that carries the
  labels the tool puts on a node of a cluster named `ddc-sentinel-<run>`, after running the empty-list contract alone and first. The contracts must
  list it and never touch it; the script checks it is still running afterwards and removes it by id.
- **Confirmed by the recording of 2026-12-04**: that `kind version` answers the version of the line, that `get clusters` says nothing on stdout and exits 0
  when there is no cluster, and the class of a creation whose host port is held (port **18081** on 127.0.0.1, so a VM that listens there skips that
  contract). **Not confirmed**: the order of the names `get clusters` prints, the size of the kubeconfig a creation writes, the real wait behind the
  `✓ Waiting` and `Ready after` lines, and that a deletion leaves the volumes of the engine as they were (asserted on Docker only; on Podman the
  difference is logged). The fixtures of the cluster tool are versioned and `go test` replays them.

## Threat model and limits

- The VMs are disposable and hold no secret: no registry credential, no token. Do
  not log in to a registry in them; use public images only.
- A kubeconfig made by kind stays in the VM (`~dd/.kube`); never copy it out with
  `incus file pull` or `kind export`. The API server listens on loopback only.
  Recorded fixtures must be redacted like any other (docs/architecture/nexus-bench.md).
- Membership of the `docker` group, and rootful Podman, equal root inside the VM,
  not on the host. The VM boundary is the isolation; the VMs share the host's
  network bridge (`incusbr0`) and outbound access to docker.io, quay.io, ghcr.io and
  registry.k8s.io (no proxy is configured). Do not expose the engine sockets.
- Downloads (kubectl, kind, Podman static build, docker-compose) are checked against the sha256
  in `versions.env`, taken from the release pages on 2026-11-26 (trust on first use).
  The Podman build is the third-party `mgoltzsche/podman-static`, not an
  official packaging. Docker comes from the signed Docker apt repository.
- Cleanup: `destroy.sh` deletes the two VMs, the profile, the images and the project,
  and refuses to go on if the project holds anything else. No script touches another
  project, instance, volume, network or profile.
- Docker's rate limits on anonymous pulls apply to the shared host address.
- Other `incus` users on the host can see and delete these VMs; they have no
  further protection than the project.

## Known behavior

- The first `kind create cluster` after a snapshot restore often fails once (cold
  disk cache, kubeadm times out) and works on the second try; `verify.sh --smoke`
  retries once. Run one campaign at a time per VM: the VMs have 2 vCPU and 3 GiB.
- Verified on 2026-11-27 with `verify.sh --smoke --matrix`: both engines, lines N
  and N-1, a kind cluster created and deleted in each (rootless for Podman).
