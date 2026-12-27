# OC-90 (DEVDESK-993): private registry or mirror, a configuration directory mounted on every node

Status: plan (architect, 2026-12-27). Should, effort M (it holds if step 0 is GO; see "Questions bloquantes").
Depends on nothing merged; OC-89 (the measurement) was cancelled, so step 0 is its replacement.

## Questions bloquantes

1. **`_default` (one directory for every registry).** The node's runtime also reads a catch-all directory named
   `_default`. Accept `host: _default`?
   - (a) No: `host` is a host name or IPv4 address with an optional port, nothing else. **Recommended**: it keeps
     criterion 2 as written (strict charset), and a catch-all redirects images the user did not name.
   - (b) Yes, as the one named exception to the charset (a word, not a host), with its own Warn.
2. **Only if step 0 is PARTIAL** (some of the 8 node images of D253, or one engine, do not read the directory
   without a patch). What does DevDesk do with a profile that has `registries` and such an image or engine?
   - (a) A Warn by image digest (or engine) that says the directories will not be read, creation still allowed (D14).
     **Recommended.**
   - (b) Grey that Kubernetes value in the form when the profile has registries (Rule 130, with the reason).
   - (c) Stop OC-90 and go back to the PM.
   If step 0 is NO-GO (the default images do not read it), criterion 2 cannot be met: the only ways out are
   amending D194 §1 to allow ONE fixed patch DevDesk generates (the user's decision, not free text), or cancelling.

Hypotheses taken (no product consequence, prudent option, say so in the docs):
- Hypothesis: an IPv6 literal host (`[::1]:5000`) is refused (not measured; the directory name of the runtime for it is not checked).
- Hypothesis: at most 16 registries per profile (`cluster.MaxRegistries`), refused beyond: bounds the mounts per node.
- Hypothesis: a `config_dir` that is a symbolic link (or a Windows junction) is a Warn, not a refusal: DevDesk does not follow it; the engine will.
- Hypothesis: the registry mounts carry no SELinux relabel, as user mounts today (criterion 1, "keep their current rule").
- Hypothesis: a profile node image that is not one of the D253 table, with registries, gets a Warn ("not checked"), never a refusal.

## What the sources already prove (2026-12-27)

| Fact | Source | Verdict |
|---|---|---|
| containerd 2.2+ (CRI images plugin) sets `config_path = "/etc/containerd/certs.d:/etc/docker/certs.d"` on Linux when the config gives no `config_path` and no `mirrors` | `containerd/plugins/cri/images/plugin.go`, branches release/2.2, release/2.3, tag v2.4.3 (absent in release/2.1) | verified in source |
| kind base image v0.32.0 builds containerd **v2.3.1**, v0.33.0 builds **v2.3.4**; v0.30.0 had 2.1.4, v0.31.0 2.2.0 | `images/base/Dockerfile` `ARG CONTAINERD_VERSION` at each tag | verified in source |
| the base `config.toml` (v0.32.0, v0.33.0) is `version = 2`, has no `config_path` and no `mirrors` | `images/base/files/etc/containerd/config.toml` at the tags | verified in source |
| kind docs: "the containerd config patch is not necessary with images from kind v0.27.0+" | kind.sigs.k8s.io/docs/user/local-registry | stated, not explained |
| updates under the directory need no restart; `hosts.toml` is optional (a bare `ca.crt` falls back to the Docker cert pattern) | `containerd/docs/hosts.md` | documented |
| directory name of a host with a port: the runtime looks for `host_port_` first, then `host:port` | `core/remotes/docker/config/hosts.go` `hostDirectory`, release/2.1 and v2.4.3 | verified in source |
| kind passes a mount as `--volume=<host>:<container>[:ro]` | `pkg/cluster/internal/providers/docker/provision.go` `generateMountBindings`, v0.33.0 | verified in source |

Consequences for the design: (1) no patch is needed IF every pinned node image really carries containerd >= 2.2
with that config (only the images can say: step 0). (2) The node path of `reg:5000` must be
`/etc/containerd/certs.d/reg_5000_`: a `:` in the container path breaks the `--volume` split. (3) A mount per host
under `certs.d`, never on `certs.d` itself, so whatever the image ships there stays visible.

What only the lab can prove: the containerd version and config inside each of the 8 pinned digests; the effective
`configPath` of a running node; that a per-host read-only bind mount is read on Docker rootful and rootless Podman
(user namespace ownership); that a real mirror is used; that nothing in kind's provisioning writes `certs.d`.
Never provable here: Docker Desktop on Windows and macOS (no such machine in the lab).

## Exigences non fonctionnelles

- Security: DevDesk never opens the directory (Lstat only, criterion 3); its path reaches the tool on stdin only (S9);
  the mount is read-only; no free text reaches the runtime config (D194 §1). The directory content may hold an
  `Authorization` header: it is visible inside the node, the page says so.
- Cost: no new process, no network; one `Lstat` per directory in the checks Cmd (cached per path, `readOnce`).
- Compatibility: a profile without `registries` gives the same YAML, the same native configuration and the same
  fixtures byte for byte (criterion 4).
- Exploitability: DevDesk does not verify after creation that pulls go through the mirror; the page shows how.

## Options compared

| | A. Per-host bind mount under `certs.d` (chosen) | B. One mount of a parent directory on `certs.d` | C. A generated runtime config patch |
|---|---|---|---|
| Patch emitted | none | none | yes: contradicts D194 §1 and criterion 2 |
| Hides image content | no | yes, all of `certs.d` | no |
| User model | one directory per registry, named in YAML | one tree whose sub-folder names must match the runtime's naming | none on disk |
| Validation | host strict, path checked, each mount explicit | the host names are folder names DevDesk must not read | values typed |
| Port naming trap | DevDesk computes `host_port_` | the user must know `host_port_` | n/a |

Recommendation: **A**. B pushes the runtime's naming onto the user and needs a directory listing (a read DevDesk
must not do). C is refused by the story.

## Design

- `cluster.Registry{Host, ConfigDir}` and `Profile.Registries`, neutral; validated in `validateContent` (document
  order: after `mounts`, before `api_address`), so `Request.Validate` is the wall every backend calls.
- `internal/kind` alone knows the node location: `registryConfigRoot = "/etc/containerd/certs.d"` and
  `registryNodePath(host)`. `nativeConfig` adds one `nativeMount{ReadOnly: true}` per registry to **every** node of
  `doc.Nodes`, after the user mounts of the first control plane; no other key changes.
- No backend capability flag (precedent of the proxy Warn, `clusters.md` "Profiles": "a second backend will add a
  capability; not before"). Known compromise: the directory's format is the runtime's (`hosts.toml`); a backend on
  another runtime would have to say how it reads it.
- Host facts (Lstat) are read in the one checks Cmd at opening (`profileChecksCmd`, D250 (3)), never in Update.

Data flow: context YAML `kubernetes.profiles[i].registries` -> `config.ClusterProfile.neutral` (`~` expanded at load,
like `mounts[].host_path`) -> `cluster.Profile` -> form (summary + Warnings computed in the Cmd) -> `cluster.Request`
-> `kind.Create` -> `nativeConfig` -> stdin of `create cluster --config -`.

Windows: `config_dir` follows the host path rule of OC-87g (`profileGOOS`): a drive path `C:\x` or `C:/x`, as
written; `\\?\`, `\\.\` and UNC refused with `ReasonHostPathNotLocal`. The node path stays POSIX. The Lstat check runs
on Windows too (absent, not a directory, link); the permission heuristic is unix only. Not run on a Windows machine.

---

## Step 0. Lab spike (go/no-go) — before any code

Who: us, on `tools/engine-vms` (Incus). Output: `docs/measurements/2026-12-NN-cluster-registry-dirs.md` (dated,
commands, raw lines, verdict). No product code.

A. Image facts, the 8 digests of `versions.env` (`KIND_N_NODE*`, `KIND_N1_NODE*`), on `dd-docker`, no cluster:
   `docker run --rm --entrypoint containerd <img> --version`;
   `docker run --rm --entrypoint sh <img> -c 'grep -n -i -E "^version|config_path|mirrors" /etc/containerd/config.toml; ls -la /etc/containerd/certs.d /etc/docker/certs.d'`.
   Pass: containerd >= 2.2.0, no `config_path`, no `mirrors`, `certs.d` absent or empty.
B. Read without patch, a cluster of 1 control plane + 1 worker created by hand (kind config, `extraMounts` on BOTH
   nodes, read-only), on Docker rootful line N, rootless Podman line N, and one N-1 run:
   host dirs `ddc-probe.invalid` and `mirror.ddc.invalid_5000_`, each with a `hosts.toml` whose `server` and `[host]`
   are `http://127.0.0.1:9`. In each node: `crictl info | grep -i configPath` contains `/etc/containerd/certs.d`;
   `crictl pull ddc-probe.invalid/p:1` and `crictl pull mirror.ddc.invalid:5000/p:1` fail on `127.0.0.1:9`
   (connection refused), NOT on a name lookup; `touch` in the mount fails (read-only). Also confirm a container path
   with `:` is refused by the engine (justifies `host_port_`).
C. A real mirror, Docker rootful and rootless Podman line N: a pull-through registry (pinned digest, pulled by the
   spike script only) on the node network, `docker.io/hosts.toml` pointing at it; a pod with a pinned busybox
   digest starts and the mirror's log shows the manifest and blob requests. Optional: an https mirror with `ca.crt`.
D. Windows / macOS Desktop: not available; written as not measured.

Outcomes:
- **GO**: A, B, C pass everywhere -> steps 1 to 7 as written.
- **PARTIAL-IMAGES**: some digests fail A or B -> Question 2; the answer adds a table keyed by digest in step 2.
- **PARTIAL-ENGINE**: rootless Podman fails B or C (ownership in the user namespace) -> Question 2 by engine
  (Warn on rootless Podman, or out of scope there).
- **NO-GO**: B fails on the default image of either line -> stop; Question 2, last paragraph.

Done when: the measurement file exists with a verdict, and the orchestrator has the user's answer if not GO.

---

## Step 1. Neutral type and validation (`internal/cluster`) — depends on 0 (GO)

Files: `internal/cluster/types.go`, `profile.go`, new `registry.go`, tests `profile_registries_test.go`,
`types_test.go` (Clone).

Interfaces:
```go
type Registry struct {
    Host      string // "registry.corp:5000", "docker.io": lowercase host or IPv4, optional port
    ConfigDir string // absolute host path of a directory DevDesk never reads
}
// Profile gains: Registries []Registry   (Clone clones it; WithWorkers / WithNodeImage keep it)
const MaxRegistries = 16
const (
    ReasonProfileRegistryHost      = "Registry host must be a lowercase host name or IPv4 address, with an optional port"
    ReasonProfileConfigDir         = "Configuration directory must be an absolute path without control characters"
    ReasonProfileRegistryDuplicate = "Registry host is listed twice"
    ReasonProfileTooManyRegistries = "A profile lists at most 16 registries"
)
func ValidRegistryHost(s string) bool
```
Host rule: labels `[a-z0-9]([a-z0-9-]*[a-z0-9])?` joined by `.`, total <= 253 bytes, optional `:` + 1..65535 with no
leading zero; an IPv4 literal passes as labels; nothing else (no `_`, `/`, `..`, uppercase, `[`, space, wildcard).
`ConfigDir` reuses the mount host path check (extract `validHostPath(path) (reason string, ok bool)` used by
`mounts[i].host_path` too, same Windows branch). Fields: `registries[i].host`, `registries[i].config_dir`,
`registries` (count).

Tests (entry -> result):
- `registry.corp:5000`, `docker.io`, `10.0.0.5:5000`, `localhost:5000` -> valid.
- `Registry.Corp`, `reg_1`, `reg:0`, `reg:65536`, `reg:05000`, `-reg`, `reg-`, `a..b`, `reg/x`, `[::1]:5000`,
  `*.corp`, `_default`, 254 bytes, `reg\n` -> `registries[0].host`, `ReasonProfileRegistryHost`, value never echoed.
- `config_dir` relative, empty, holding U+202E or `\x00` -> `registries[0].config_dir`, `ReasonProfileConfigDir`.
- `profileGOOS = "windows"`: `C:\certs\corp` valid; `\\srv\share\x`, `\\?\C:\x` -> `ReasonHostPathNotLocal`; `/c/x` -> `ReasonProfileConfigDir`.
- same host twice -> second entry, `ReasonProfileRegistryDuplicate`; `reg` and `reg:443` -> valid (two runtime directories).
- 17 entries -> `registries`, `ReasonProfileTooManyRegistries`.
- order: a bad mount and a bad registry -> the mount is reported (document order); a bad registry and a bad API address -> the registry.
- `Clone` shares no `Registries` slice; `WithWorkers(2)` and `WithNodeImage(x)` keep the registries.
- G10 holds on the new sentences (the guard reads them; run it).

Done when: `go test ./internal/cluster/...` green, `ValidateContent` of a profile with no registries unchanged (existing tests untouched).

## Step 2. Warnings: S4, the directory check, an unchecked image (`internal/cluster`) — depends on 1; parallel with 3, 4

Files: `profile.go` (Warnings, Checks, ProfileChecks), new `registry_dir.go` (+ `registry_dir_unix.go`,
`registry_dir_windows.go` for the permission heuristic), tests `profile_registries_warn_test.go`,
`registry_dir_test.go`, `registry_dir_unix_test.go`, source guard `registry_dir_guard_test.go`.

Interfaces:
```go
type RegistryDirState int
const (
    RegistryDirFine RegistryDirState = iota
    RegistryDirMissing      // Lstat: not exist
    RegistryDirNotDir       // a regular file, a socket...
    RegistryDirLink         // a symbolic link or a junction: not followed
    RegistryDirNoAccess     // unix: the mode bits that apply to this user lack r or x
    RegistryDirUnchecked    // any other Lstat error (EACCES on a parent, ENAMETOOLONG...)
)
// ReadRegistryDir judges path by os.Lstat only (seam: var registryLstat = os.Lstat). Never opens, lists or follows.
func ReadRegistryDir(path string) RegistryDirState
// Checks gains (facts of the host, set by the caller, never by ProfileChecks):
RegistryDir func(path string) RegistryDirState
// Checks gains (from Capabilities, filled by ProfileChecks, signature unchanged):
CheckedImages []string // every image of Capabilities.KubernetesImages, flattened
func RegistryDirWarning(host string, s RegistryDirState) string // "" for RegistryDirFine
```
Sentences (fixed, host through `printable`, no tool word):
- Missing: `The configuration directory of registry '<h>' does not exist — the nodes will not read it`
- NotDir: `The configuration directory of registry '<h>' is not a directory`
- Link: `The configuration directory of registry '<h>' is a link — DevDesk did not check where it leads`
- NoAccess: `The configuration directory of registry '<h>' may not be readable: its permissions do not let you list it`
- Unchecked: `DevDesk cannot check the configuration directory of registry '<h>'`
- Unchecked image (once per profile, field `registries`, only when the profile has registries and a node image is
  not in `CheckedImages`, or a node has no image): `Registry directories were checked with the node images DevDesk lists; this node image was not checked`

Order in `Warnings`: after the mount S4 Warns: for each registry, the S4 reason of `Checks.SensitiveMount(ConfigDir)`
(field `registries[i].config_dir`), then its directory Warn; then the unchecked-image Warn; then the facts of the
host as today. The foreign-registry Warn of node images is untouched (criterion 5): its test stays as it is.

Permission heuristic (unix): owner == euid -> owner r and x; else other r and x (group ignored: may warn falsely, it
is a Warn). Windows: none.

Tests:
- recorder seam: `ReadRegistryDir("/x")` calls `registryLstat` exactly once with `/x`; no other file call.
- temp dirs: absent -> Missing; a file -> NotDir; a symlink to a dir -> Link; dir 0o000 owned by you (unix) -> NoAccess; dir 0o755 -> Fine; parent 0o000 (unix, non-root, `skip.OnWindows`) -> Unchecked.
- `Warnings` with a fake `RegistryDir` returning each state -> the sentence, the field, the order; nil `RegistryDir` -> no directory Warn.
- `SensitiveMount` flagging the config dir -> its reason on `registries[0].config_dir`.
- `CheckedImages` holds the image -> no unchecked Warn; another image or no image -> one Warn; no registries -> none.
- profile without registries -> `Warnings` identical to today (golden of an existing test, unchanged).
- source guard: `registry_dir*.go` call no `os.Open`, `os.ReadFile`, `os.ReadDir`, `os.Stat`, `filepath.Walk*`,
  `filepath.EvalSymlinks` (criterion 3).
- `clustertest.CheckBackend`'s default profile check still finds no Warn (no registries).

Done when: package tests and the G10 guard green.

## Step 3. Configuration (`internal/config`) — depends on 1; parallel with 2, 4

Files: `kubernetes.go`, `config.go` (`expandPaths`), tests `kubernetes_registries_test.go`.

```go
type ProfileRegistry struct {
    Host      string `yaml:"host"`
    ConfigDir string `yaml:"config_dir"`
}
// ClusterProfile gains: Registries []ProfileRegistry `yaml:"registries,omitempty"` (after Mounts)
```
`neutral` copies them; `expandPaths` expands `~` in `ConfigDir` like `mounts[].host_path`.

Tests: YAML with registries -> `Neutral()` gives them, `~/certs/corp` expanded; invalid host -> error on
`kubernetes.profiles[0].registries[0].host`, the context still loads, `N` greyed with the reason (existing path);
a context without registries -> `Save` writes the same bytes as before (golden of an existing context file);
round trip with registries keeps order. `TestContextNameRulesAgree` unaffected.

Done when: `go test ./internal/config/...` green.

## Step 4. Native configuration (`internal/kind`) — depends on 1; parallel with 2, 3

Files: `config.go`, new `registry_path.go`, tests `config_registries_test.go`, `registry_path_test.go`,
`create_test.go` (S9 case).

```go
const registryConfigRoot = "/etc/containerd/certs.d"
// registryNodePath is where the node's runtime reads the directory of host: "reg:5000" -> root+"/reg_5000_"
// (the runtime's own hostDirectory form: a ':' would break the engine's --volume split), "docker.io" -> root+"/docker.io".
func registryNodePath(host string) string
// cluster gains: ReasonRegistryNodePathTaken = "A mount of the profile already uses the node path of this registry"
```
`nativeConfig`: after the user mounts, for each node of `doc.Nodes` (control planes and workers), append
`nativeMount{HostPath: r.ConfigDir, ContainerPath: registryNodePath(r.Host), ReadOnly: true}` in profile order.
A user mount whose `path.Clean(NodePath)` equals a registry's node path -> `*cluster.ProfileError{Field:
"registries[i].host", Reason: ReasonRegistryNodePathTaken}`, nothing generated (before anything on disk, step 9 of Create).

Tests:
- `registryNodePath`: `docker.io`, `reg:5000` -> `_5000_`, `10.0.0.5:5000`, `localhost:5000`.
- 1 control plane + 2 workers + 2 registries -> each of the 3 nodes has 2 read-only mounts, in order; the user mounts
  and ports only on the first control plane (unchanged rule).
- no registries -> the bytes of every existing golden of `config_test.go` unchanged (`readOnly` omitted, no new key).
- YAML injection: `ConfigDir` `C:\a: b\n- x` style values (only what Validate lets through, e.g. `/a: b`) stays one scalar (re-parse the output).
- Windows `profileGOOS`: `C:\certs\corp` written as is.
- collision -> `ProfileError` on `registries[0].host`.
- S9: `Create` with a registry whose `ConfigDir` holds a marker: the marker is in the stdin the stub receives and in
  no argv, no environment, no `Error()`, `UserMessage()`, `LogText()` (extend the `TestCreateNeverLeaksACredential` pattern).
- `recorded_replay_test.go` (existing scenarios) still green: proof the fixtures did not move.

Done when: `go test ./internal/kind/...` green, `mise run test-windows` packages unaffected.

## Step 5. The creation form and the canary (`internal/ui/clusters`) — depends on 2 and 3

Files: `create_checks.go`, `create_form_render.go`, `help.go`, tests `create_registries_test.go`,
`canary_create_registries_test.go`, `create_form_help_test.go` (update), `create_form_width_test.go` (case).

- Seam `registryDirReader = cluster.ReadRegistryDir`; `profileChecksCmd` sets `checks.RegistryDir` through a
  per-path cache (same idea as `readOnce`), read in the Cmd only (Rule 110).
- Summary: a `Registries` entry only when the profile has some (`datum: true`), after `Mounts`:
  `registry.corp:5000 → ~/certs/corp, docker.io → ~/certs/hub (read-only, every node)`, through
  `components.Printable` and `theme.ShortPath`, cut like `describeMounts`. No registries -> the summary is the same
  list as today (the `Ports and mounts › none` line unchanged).
- Warnings shown as today (one list, identical sentences once); the `Create anyway` rule unchanged.
- Help body: "what will be created (... mounts, registries, ...)".
- No new key, no new field (the registries come from the profile only): the key set test is unchanged.

Tests:
- a profile with 2 registries -> the summary line; at 80x24 with a long path the line fits (width test).
- `registryDirReader` called only inside the Cmd (count before/after running it, like `ListCalls`), once per path across variants.
- a missing directory -> its Warn in the form, the button reads `Create anyway`.
- the request the fake backend receives carries the registries unchanged, for each worker count and Kubernetes value.
- **canary** (criterion 3): a home from `canary.Home`; `config_dir` = a directory whose NAME holds `canary.Value` and
  which holds a `hosts.toml` whose CONTENT holds a second canary. Walk N -> form -> Create -> bilan. Assert: the
  content canary is on no surface (body at each step, footer, header, shortcuts, help, log, run registration,
  messages, process environment) and the file's atime/mtime and mode did not change; the path canary is on no
  surface other than the summary line (it is the user's own path, shown like a mount) and, through the kind stub
  (`internal/kind` test of step 4), only on stdin. `canary.AssertPresent` first.

Done when: package tests green under `-race`.

## Step 6. Contract scenario `create-mirror` and fixtures (`internal/kind`) — depends on 0 and 4

Files: new `mirror_contract_test.go` (model: `workers_contract_test.go`), `contract_support_test.go`
(`clusterArgvRule` role `m`), `contract_rule_internal_test.go`, `recorded_replay_test.go` (scenario list, count),
`internal/enginefixture/fixtures/` (4 new `.cli`), `tools/engine-vms/README.md`.

- Role `m`: 1 control plane + 1 worker, one registry `ddc-probe.invalid` whose `config_dir` is under the contract's
  temporary home (so the recorder's home normalization covers it), with a `hosts.toml` the test writes
  (`server` and `[host]` `http://127.0.0.1:9`). Created through `Backend.Create` after the other clusters are
  deleted (one real cluster at a time, D205/D250).
- Probe (contract only, after creation): in each node, through the engine CLI, `crictl pull ddc-probe.invalid/p:1`
  fails on `127.0.0.1:9` and not on a name lookup; the engine's inspect shows the mount `RW=false` on both nodes.
  No image is pulled (nothing listens on port 9).
- Argv rule: stdin for `m` is the configuration the contract built, byte for byte (a mount nobody wrote is refused).
- Record on the four configurations (`mise run cluster-contract:record`), Docker and Podman, N and N-1.
- Replay: `create-mirror` through `Create` with the stub writing its file; argv and stdin equal to the recorded ones.
  `TestTheRecordedCampaignIsWhole`: 13 scenarios, 52 files; the 48 existing files unchanged (git diff shows none).

Done when: `DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n --engine docker` and `... --engine podman`
(and n1) pass; fixtures committed; `go test ./internal/kind/... ./internal/enginefixture/...` green.

## Step 7. Documentation and decision — depends on 5 and 6 (page test can land with 5)

- `docs-site/docs/reference/clusters.md`: a "Private registry or mirror" section: the YAML (`registries: [{host,
  config_dir}]`), one directory per registry holding what the node's runtime reads (`hosts.toml`, `ca.crt`), a
  Docker Hub mirror example and a `registry.corp:5000` example, a Windows path example (`C:\Users\me\certs\corp`);
  mounted read-only on every node; DevDesk never reads it; **the proxy is not changed: add your mirror to `NO_PROXY`
  yourself** (criterion 5); the foreign node image Warn is unchanged; how to check a pull went through the mirror;
  limits (no credentials handled, a header in `hosts.toml` is readable inside the node, SELinux hosts, Desktop
  file sharing, Windows not run, node images outside the table not checked). Test `docs_page_registries_test.go`
  (the field names, the `NO_PROXY` sentence, the Warn sentences quoted match the constants).
- `docs/architecture/clusters.md`: "Profiles" (the field, the rules, the Warns, `ReadRegistryDir`), "`Create`"
  (the mounts on every node, `registryNodePath`, the collision refusal), "The cluster tool contract" (scenario, counts).
- `docs/architecture/configuration.md`: the `registries` entry of the profile schema.
- `docs/testing/clusters.md`: the canary, the Lstat guard, the contract probe.
- `docs/backlog.md`: D254 (draft below), and the amendment line on D250's fixture count (48 -> 52).
- `.claude/CLAUDE.md`: one clause in the `:clusters` bullet.

## Parallelism

0 -> 1 -> {2, 3, 4 in parallel} -> 5 (needs 2, 3) ; 6 (needs 0, 4) can run alongside 5 -> 7.

## Draft decision (for the archivist) — D254

**D254 — A cluster profile names private registries or mirrors as `registries: [{host, config_dir}]`; each directory
is bind-mounted read-only on every node at the location the node's runtime reads for that host; DevDesk emits no
runtime patch and never reads the directory. OC-90, DEVDESK-993.**
- Decision: (1) neutral field, strict host (lowercase host or IPv4, optional port), `config_dir` under the host path
  rule (OC-87g on Windows), at most 16, no duplicate. (2) `internal/kind` mounts `config_dir` at
  `/etc/containerd/certs.d/<host, ':' written as '_port_'>` on every node, after the user mounts; a user mount on the
  same node path is refused before the tool. (3) No runtime patch: the node images of the tested tool versions carry
  a runtime that reads that directory by default (sources + step 0 measurement). (4) Lstat only: Warns for missing,
  not a directory, a link, permissions, uncheckable; S4 on the path; a Warn for a node image outside the table.
  (5) The path is on stdin only (S9). (6) No capability flag until a second backend. (7) Proxy unchanged; the user
  excludes the mirror from `NO_PROXY`.
- Alternatives rejected: one parent directory mounted on the runtime's root (hides the image's content, makes the
  user learn the runtime's naming, needs a listing); a generated runtime patch (D194 §1); `_default` (unless Q1 says otherwise).
- Limits: Docker Desktop on Windows and macOS not run; SELinux relabel not set; credentials not handled; a node image
  outside the table not checked; the runtime's default directory is an implicit default of the runtime, held only
  by the contract probe at each bump of the tool.

## Risks and irreversible points

- **Implicit default.** No line of the node image says "read certs.d": it is containerd's default since 2.2 when the
  config is silent. A future base image that sets `config_path` or `mirrors` makes the directories silently ignored.
  Net: the `create-mirror` probe at every tool bump (`TestedVersions`), and step 0's image check in the bump checklist.
- **Silent fallback.** A wrong `hosts.toml`, an unreadable mount (SELinux, rootless ownership) or a host name that does
  not match the image reference makes the runtime pull directly; DevDesk sees nothing after creation.
- **Per-image truth.** The 8 digests may not all share the release's base (they should; step 0 A checks each).
- **Windows**: path rule reused but never run with a bind mount on a Windows machine.
- **Irreversible**: the YAML names `registries`, `host`, `config_dir` become a user contract; the fixture campaign
  grows by one scenario (lab time about one more cluster of two nodes per configuration). Nothing on disk is written
  or migrated.
