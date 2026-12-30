# Local Kubernetes clusters — `internal/cluster` (OC-59a, DEVDESK-874)

This note covers the neutral package that describes a local Kubernetes cluster and the tool that runs it, the guards that keep the
tool's name out of every text DevDesk writes (G10) and out of the views (backend import guard), and the fake backend every view test
uses. The first backend, `internal/kind` (OC-59b), reads since OC-59b1 (DEVDESK-970: detect and list; delete and create come with the next
two PRs); see "The cluster tool backend". This file names the tool because it is a contributor document: no text of the interface does.

## Vocabulary

DevDesk says **cluster**, **cluster tool**, **backend**, **node** and **profile**. It never writes the name of the tool in a sentence
(D25). The word is allowed as **data**: the value a user writes in `kubernetes.backend`, a binary's path and version, a node image
reference, a context name a kubeconfig holds, a log line. The one named exception in code is `cluster.DefaultBackend = "kind"`.
The configuration section is `kubernetes:` with `backend:` and `profiles:` (OC-60a, see "Profiles").

## The package

`internal/cluster` imports no view, no router, no `internal/docker`, no `internal/kind`, no `internal/mcp`
(`TestTheClusterPackageImportsNoViewNoRouterNoEngineNoBackend`). It does no I/O of its own: every I/O is a method of a backend,
called from a `Cmd` (Rule 110).

- **`Backend`** (`backend.go`): `Capabilities`, `Detect`, `List`, `Create(ctx, req, progress)`, `Delete(ctx, name, kubeconfig)`,
  `NodeLabelKeys`, `OwnsContainer(labels)`. **`Stopper`** (`Stop`, `Start`) is implemented only by a backend that can stop and start a
  cluster without destroying it (OC-70, see "Stopping and starting a cluster"); `Capabilities().Supports(OpStop)` and `OpStart` are true exactly then (conformance suite).
- **Types** (`types.go`): `Cluster` (`Name` as reported, data shown through `components.Printable`; `Ref` a validated `Name`, zero when
  the reported name cannot be passed back: the cluster is listed and its actions are greyed), `Node`, `HostPort`, `Role`, `Profile`
  (neutral fields: `NodeSpec`, `PortMapping`, `Mount`, `APIAddress`), `Request`, `Tool`. `State` is **derived**, never stored
  (`DeriveState`: all nodes run, none runs, otherwise or with no node visible `partial`), like `jobs.Run.State`.
  `Request.Validate` is checked by every backend before it starts anything: the strict name rule, the dedicated kubeconfig path
  (`CheckKubeconfig`), an API address that is zero or loopback, and the
  `Routing` (see "Routing of a creation").
- **Names** (`name.go`): `Name` has an unexported field, so an unvalidated name does not compile as an argument. Two doors.
  `ParseNewName` (a cluster DevDesk creates): `^[a-z]([a-z0-9-]{0,47}[a-z0-9])?$`, at most `MaxNameLength` = 49 characters. OC-58
  measured it (`docs/measurements/2026-11-30-cluster-kind.md`, section 4): `<name>-control-plane` must fit a 63-byte host name, a name of 50
  characters fails late and 51 or more is refused by the engine, and it is **hard to tighten later**: names already created live in
  profiles and in `~/.kube/devdesk-<name>.yaml`. `ParseName` (a name a backend reported): safe as one argv word
  and in a file name, looser (`^[a-z0-9][a-z0-9.-]{0,127}$`, no `..`; the cap of 128 is a hypothesis OC-59b1 keeps: no node of a name over 49 characters can exist, the engine refuses it) so that a cluster
  created elsewhere can still be deleted (D17). A refusal is a `*NameError` (`errors.Is(err, ErrInvalidName)`) whose `Reason` is one of
  the `ReasonName*` sentences (underlined by the form, Rule 140) and whose `Value` is the value as written (URLs with their userinfo replaced by `***@` and their query and fragment dropped (host and path stay), cut at 64 bytes on a rune boundary, nothing trimmed or dropped) and whose `Error()` quotes it with `strconv.Quote`, so a control or bidi character shows as an escape.
  `KubeconfigPath(home, name)` is the only source of `<home>/.kube/devdesk-<name>.yaml`; `CheckKubeconfig(name, path)` accepts only that
  shape (absolute, `filepath.Clean(p) == p`, parent exactly `.kube`, file exactly `devdesk-<name>.yaml`) and refuses everything else,
  the user's own `~/.kube/config` included, with an error that matches `ErrKubeconfigPath`; `Request.Validate` and every `Delete` call
  it. `FirstFreeName(base, taken)` proposes `dev`, `dev-2` ... `dev-999`.
- **Steps** (`step.go`): `Preparing node image`, `Starting control plane`, `Installing network`, `Waiting for the cluster`.
- **Capabilities** (`capabilities.go`): platforms (`CurrentPlatform(goos, wslenv.Kind)`), operations, tested versions (N and N-1,
  data; `Tool.Tested`). Outside the tested versions nothing is greyed (D14).
- **Errors** (`errors.go`): see below.
- **Registry** (`backend.go`): see below.

### Error classes

A backend builds failures with `NewError(class, op, name, cause, err)`, where `cause` is the line of the tool's text that decided the
class and `err` the error it wraps (an `*exec.ExitError` stays reachable through `errors.As`). `Error()` is fixed (`cluster create
failed: name taken`) and holds no byte of the cause. `LogText()` is `Error()` plus the cause redacted by `logredact.Line` (first
non-empty line, URLs with their userinfo replaced by `***@` and their query and fragment dropped (host and path stay), control and bidi characters dropped, 200 bytes), and is the only place the tool's words
go. The classes and their sentences (`UserMessage()`, US English, fixed):

| Class | Sentence |
|---|---|
| `ClassToolNotFound` | `No cluster tool found on this machine — see the Clusters page of the documentation` (OC-61a: the page, `docs-site/docs/reference/clusters.md`, is the one place that names the tool; the sentence never does) |
| `ClassEngineUnavailable` | the sentence of the engine layer when the wrapped chain carries one (an error with a non-empty `UserMessage()`, such as `*docker.UnavailableError`, found without importing `docker`), else `MsgEngineUnavailable`: `The cluster tool could not reach the container engine — check logs` (OC-59b3a: it says that the TOOL could not, DevDesk's own read having succeeded; it names neither the tool nor an engine) |
| `ClassRootlessDelegation` | `The container engine cannot run a cluster as a regular user (CPU limits are not delegated)` |
| `ClassNameTaken` | `A cluster named 'dev' already exists` |
| `ClassPortTaken` | `A port the cluster needs is already in use` |
| `ClassImagePull` | `The node image could not be pulled` |
| `ClassTimeout` | `The cluster did not become ready in time` (`MsgTimeout`), and, when `Error.ClusterLeft` is set, `The cluster did not become ready in time; it was left in place` (`MsgTimeoutLeft`, OC-63a2). Only `internal/kind` sets the flag, only for a wait that expired with exit 0 (`WARNING: Timed out waiting for Ready` or a `✗ Waiting` step): the cluster stands, not ready. A timeout of a deletion says `MsgDeleteTimeout`, of a stop `MsgStopTimeout` (`Not fully stopped in time; stop it again`: some nodes may still run) and of a start `MsgStartTimeout` (`The API server did not answer in time`: the nodes run, only the proof is missing) only when `Error.WaitingForAPI` is set, chosen by `Error.Op` (OC-65a, OC-70). A start whose deadline fell elsewhere (the read of the nodes, the start of a container) keeps `MsgTimeout`: it does not know that the nodes run. `Error.WaitingForAPI` is set by `internal/kind` alone, in `waitReady`. The other timeouts keep `MsgTimeout`: a kubeadm failure (the tool removed its nodes) and a deadline of DevDesk (the tool was killed, nodes may remain) do not leave the same thing. `cluster.ClusterLeft(err)` reads the flag through the chain |
| `ClassEngineNotSupported` (OC-59b1, after `ClassTimeout`: class values are stable) | `Clusters can only use the docker or podman found on PATH — set app.container_engine to docker or podman` (OC-59b3a: names the engines on purpose, it tells the user what to write, never the tool) |
| `ClassKubeconfigUnsafe` (OC-59b2, value 9, log words `kubeconfig unsafe`, sentinel `ErrKubeconfigUnsafe`) | `KubeconfigUnsafeMessage(name)`: `The kubeconfig of cluster 'dev' is not private to you — DevDesk left it as it was` (the name, never a path; with no name: `The kubeconfig of the cluster is not private to you — DevDesk left it as it was`; OC-59b3a: the class covers the file, its directory and every parent of it, so the sentence no longer says "file"). It is not `ErrKubeconfigPath` (the wrong path): here the path was right and the file or its surroundings were not |
| `ClassKubeconfigLeft` (OC-63a2, after `ClassKubeconfigUnsafe`, log words `kubeconfig left`, sentinel `ErrKubeconfigLeft`) | `KubeconfigLeftMessage(name)`: `Cluster 'dev' is not listed, but a kubeconfig of that name is still on this machine — DevDesk left it as it was; choose another name` (with no name: `A kubeconfig of this cluster name is still on this machine — ...`). A name taken that says what is really there: a dedicated kubeconfig larger than `cluster.ResidueMaxBytes` (64) with no listed cluster. `errors.Is(err, ErrNameTaken)` is true too. `Create` returns it with the tool not started and the file intact |
| `ClassUnsupportedCluster` (OC-70, after `ClassKubeconfigLeft`, log words `cluster not supported`, sentinel `ErrClusterNotSupported`) | `Stopping and starting a cluster of this size or layout is not supported` (`MsgPowerUnsupported`): `Capabilities.PowerRefusalFor` refuses the shape of the cluster; nothing was done |
| `ClassKubeconfigInUse` (OC-87c, DEVDESK-983, log words `kubeconfig in use`, sentinel `ErrKubeconfigInUse`) | One sentence per operation, chosen by `Error.Op`: a deletion `MsgKubeconfigInUseDelete` (`The cluster is deleted, but its kubeconfig is in use by another program — delete it again later to remove it`: the tool ran first), a creation `MsgKubeconfigInUseCreate` (`The kubeconfig of this cluster name is in use by another program — nothing was created; try again later`: the residue is removed before the tool starts, so it refuses there), any other `MsgKubeconfigInUse`. Windows only (ERROR_SHARING_VIOLATION); no path, no code in the sentence |
| `ClassRoutingFailed` (DEVDESK-1076, after `ClassKubeconfigInUse`, the last class, log words `routing failed`, sentinel `ErrRoutingFailed`) | `The cluster is ready, but <mode> was not installed: <why>` (`RoutingFailedMessage`, the mode being `Gateway API` or `Ingress`): `its image could not be pulled`, `it did not become ready in time`, `the container engine could not be reached` or `check logs`; a port that did not answer has its own sentence, `The cluster is ready and <mode> is installed, but the HTTP port did not answer`. `ClusterLeft` is always set; `NewRoutingError` is the one constructor, `RoutingOf` reads the `RoutingMode` and the `RoutingFailure` through the chain, `ParseRoutingFailedMessage` reads both back from a remembered one |
| `ClassUnknown` | `The cluster operation failed — check logs` |

`cluster.UserMessage(err)` reads a `*Error` in the chain, then the fixed `Reason` of a `*NameError`, a `*ProfileError` or a `*RoutingError` (OC-59b3a: a creation returns them, never the written value; `MsgFailed` before), answers `""` for a cancellation (the caller says `Cancelled`), the timeout
sentence for a bare `context.DeadlineExceeded` and the fallback for anything else. `cluster.LogText(err)` and `cluster.ClassOf(err)`
follow the same rules. Each class has a sentinel (`ErrNameTaken`...) matched by `errors.Is`.

### The contract of a backend

- **Cancellation.** Every method honors its `context.Context` (the process is killed by `exec.CommandContext` alone, G6). A
  cancelled call returns an error that satisfies `errors.Is(err, context.Canceled)` and is **not** a `*cluster.Error` (it is not a
  failure). A backend never compensates: the compensation of a cancelled creation (OC-64) is a `Delete` run by the orchestration with a
  fresh context. A creation cancelled **after** the backend began changing the machine is a `*cluster.InterruptedError` (`errors.Is(err,
  context.Canceled)` holds, `cluster.Interrupted(err)` and `cluster.NodesMayRemain(err)` too, no sentence, `ClassUnknown`); cancelled
  **before**, it is the bare `context.Canceled`, so a caller compensates the first and never the second. A deadline set by the caller becomes `*Error{Class: ClassTimeout}` wrapping `context.DeadlineExceeded` (so it matches
  both `ErrTimeout` and `context.DeadlineExceeded`). This holds for `Detect`, `List`, `Create` and `Delete` alike, and a context that
  has already ended is answered before anything is validated, journaled or started.
  `Request.Wait` is the readiness wait handed to the tool.
- **Progress.** `progress` may be nil; it is called in order, never concurrently, never after `Create` returned, from the goroutine
  that runs `Create`, and it never touches a model. The real backend does not call it until OC-76a.
- **Kubeconfig.** After a nil error from `Create`, `req.Kubeconfig` exists, mode 0600, with the cluster's credentials. After a `ClassTimeout` from the wait (an exit 0 of the tool with the warning of an expired wait) the cluster and its 0600 kubeconfig exist too: the cluster is left, the caller refreshes the list. `Delete` receives
  the dedicated file and never `~/.kube/config`.
- **Concurrency.** The methods are safe from several `Cmd`s (`List` may run during a creation); serializing the mutations (one cluster
  operation at a time) is the caller's job (`cluster.Lane`, OC-63a1).

### Binding a backend: `Provide` and `Open`

The router must not import a backend (criterion 6), yet a real `Backend` has to reach the views. `main.go` calls
`cluster.Provide(cluster.DefaultBackend, kind.Open)` once, from `provideClusterBackends()` in `runTUI` (OC-59b1; `TestTheClusterBackendIsLinked`
and `TestMainCallsProvideClusterBackendsOnce` hold it); the router calls `cluster.Open(cfg.Kubernetes.Backend, cluster.Env{Engine, Configured})`
(OC-61a, in `Update`, at a view's request, never at startup: `Open` does no I/O). `Env.Configured` is `app.container_engine` as written (`""`, `auto`, `docker`, `podman` or a path), passed as it is and never
`engine.Shape.Binary` (a G2 site): `Engine` alone cannot tell a path the backend cannot use, since `engine.Resolve` takes a name it does not
recognize for docker.
`Open` answers, in this order: `*BackendError` (`errors.Is(err, ErrUnknownBackend)`, message `kubernetes.backend: unknown value "k3d"
(accepted: kind)`, the value quoted as written, URLs reduced, cut at 64 bytes: a value full of escapes can exceed 200 bytes once quoted) for a value outside `Backends()`; `ErrInvalidEngine` for an engine other than
exactly `docker` or `podman` (the configured engine, never detected here; empty is refused); `ErrBackendNotLinked` for a known name
nobody provided (a build without the backend, or a test without `clustertest.Install`). `ValidateBackend("")` and `ResolveBackend("")`
(`DefaultBackend`) serve `internal/config` (OC-60a). `Provide` panics on an unknown name and on a second registration.
`SwapOpenersForTest` replaces the registry and panics outside a test binary (`testing.Testing()`, as `credentials.SwapHostStoreForTest`);
only `clustertest.Install` and this package's tests call it. Global state: **no `t.Parallel`**.

## Profiles (OC-60a, DEVDESK-875)

`profile.go` checks a `Profile` before any backend sees it; the section that holds them is described in
`configuration.md` (`kubernetes:`).

- **`Profile.Validate()` / `ValidateAt(prefix)` / `ValidateContent()`** return the first fault in document order
  as a `*ProfileError{Field, Reason, Err}` (`errors.Is(err, ErrInvalidProfile)`; a name fault also wraps the
  `*NameError`). `Field` is the path of the field (`nodes[0].image`, `ports[1].listen_address`,
  `mounts[0].host_path`, `api_address`), prefixed by `ValidateAt` (`FieldAt`). `Reason` is one of the fixed
  `ReasonProfile*` sentences: a refusal never repeats the written value, since a value can be an injection into
  a file a backend writes. `Request.Validate` applies `ValidateContent` (the audit of OC-59a): every backend
  calls it before it starts anything.
- **Refused:** a role other than `control-plane` and `worker`, a profile that lists nodes and no `control-plane` (field `nodes`, `ReasonProfileNoControlPlane`, `At least one node must be a control-plane`, reported after the roles and the images of the entries; a profile with no node stays valid, the backend creates its one default control plane; `nativeConfig` refuses it again as a second wall), an image that starts with `-`, holds a character
  outside `A-Za-z0-9._/:@-` or exceeds 512 bytes, a host or node port outside 1 to 65535, a protocol outside TCP, UDP, SCTP
  (case-insensitive, empty is TCP), a zoned listen address, a host path that is not absolute or holds a control,
  line-separator, format (bidi override, zero width) or invalid character, a node path that does not start with `/`
  or holds one, an API address that is valid and not a loopback address (`127.0.0.0/8` or `::1`, the IPv4-mapped form included) or that holds a zone (`Request.Validate` says it with the
  same `ReasonProfileAPIAddress`, once). A listen address that is not loopback is **not**
  refused.
  **A host path on Windows (OC-87g).** The seam `profileGOOS` (`profile_windows_rules.go`, a package variable a test replaces) selects the
  rule: on Windows a host path must be a drive path, `C:\x` or `C:/x` in any case (`windowsAbs`), and it reaches the tool **as written**
  (the measurement shows the engine reporting it unchanged; `nativeConfig` converts nothing). A `\\?\`, `\\.\` or UNC path, with backslashes or
  slashes (`notLocalWindowsPath`), is refused before the tool with `ReasonHostPathNotLocal` ("Host path must be a path on a local drive",
  the engine refuses them after the tool started), and anything else (`C:`, `C:x`, `\x`, `/c/...`, `~`, a relative path, a control character)
  keeps `ReasonProfileHostPath`. The node path stays a POSIX path of the node whatever the host, and the rule is unchanged off Windows. Not run on
  a Windows machine (the creation validated on 2026-12-05 used no bind mount); Windows is declared in the platforms of the backend since OC-87h.
- **`Profile.Warnings(Checks)`** lists what a creation says next to the path and the version of the tool, in
  document order: a node image not pinned by a `sha256:` or `sha512:` digest (the text carries the whole
  reference), an image whose registry or repository differs from `Checks.DefaultImage` (docker.io rules: the first
  component is a registry when it holds `.` or `:` or is `localhost`; a bare name is `docker.io/library/...`;
  the text names the registry; nothing is compared when `DefaultImage` is empty), a node with no image unless
  `DefaultImagePinned`, an even number of control planes (field `nodes`, `EvenControlPlanesWarning(n)` for `n >= 2` and even, OC-91), a listen address that is valid and not loopback ("... other machines on the network can
  reach it"), and a mount for which `Checks.SensitiveMount` says why (the reason is the checker's fixed sentence).
  `Capabilities.DefaultImage` and `DefaultImagePinned` are data a backend declares (`internal/kind` declares them since OC-59b1:
  `docker.io/kindest/node`, not pinned, by hypothesis); `Capabilities.ProfileChecks(sensitive)` builds the `Checks`. The package imports no
  `internal/docker`, so the router passes `docker.HostPathSensitivity` (`internal/docker/launch_mounts.go`): the S4
  classification of `SensitiveMounts` for one path, same categories and same sentences, nothing started; on Windows (seam `hostGOOS`, OC-87g, DEVDESK-986) it applies the Windows rules of `network.md` ("A launch asks before it mounts something sensitive of the host"): a path is classified, and one DevDesk cannot place or resolve is the `unverified` Warn, never silent (not run on a Windows machine). No sentence names the tool (the tests match the word at the word, as G10 does).
- **The proxy Warn (OC-59b3a).** `Checks.ProxyCredentials` is a fact of the host, set by the caller (`netproxy.ContainerForward().HasCredentials()`, the one reading of credentials of the module: the same as `Redactor`, `NO_PROXY` aside, never the value) and **never** by `ProfileChecks` (its signature is unchanged). When it is true `Warnings` adds **last** `Warning{Field: "", Text: WarnProxyCredentials}`: an empty `Field` is a warning of the host, not of a field of the profile, and the confirmation of OC-63a already shows `Warnings`. The text (`Your proxy credentials will be copied into the cluster node — anyone who can inspect the node, or list this machine's processes while it is created, can read them`, said before the action, hence "will be") is the "argv" variant: the probe of OC-58 (section 12) saw the proxy in the argv of the engine's `run` and in `Config.Env` of the node, on both engines. DevDesk hands the proxy over as it is (without it the node pulls nothing behind a company proxy) and warns instead. The Warn belongs to this backend (another tool might not copy the proxy): a second backend will add a capability; not before.
- **The loopback proxy Warn (OC-63b, DEVDESK-881, D195).** `Checks.ProxyLoopback` (`LoopbackProxy{Variable, Display}`) is the second fact of the host, set by the caller from `netproxy.Forward.Loopback()` (`Display` is `scheme://host:port`, never a credential) and never by `ProfileChecks`; it counts only when both fields are filled. `Warnings` adds `Warning{Field: "", Text: ProxyLoopbackWarning(variable, display)}` right after the credentials Warn, so the order is the profile, the credentials, the loopback. The sentence is `<VAR> points at this machine (<display>), which the cluster nodes cannot reach — images pulled inside the cluster may fail`: the node is a container with its own network namespace, so the loopback is its own, and the creation succeeds because the node image carries the images of the control plane; the failure of a later pull inside the cluster is not measured, hence "may fail". The proxy is still handed over as it is (as for the scanners, D164). **`NO_PROXY` is never read** and there is no coverage check of it: when the tool receives a proxy it completes the node's `NO_PROXY` itself (the node network subnets, the service and pod ranges, the control-plane node name and the `.svc` suffixes, with or without a user value; OC-58 section 4 and probe section 12, case 9), so a check of the user's value would warn falsely and a check of the final list would never fire (D195). Not measured: the names of workers and of the balancer in the node's `NO_PROXY`, a proxy set at the engine level (which DevDesk does not read), pod DNS names.

- **The held-port Warn (OC-61b2, DEVDESK-878, D196).** `Checks.PortHolder func(PortMapping) (PortHolder, bool)` (`ports.go`) says who already holds a host port of the profile; nil checks no port, and it is a fact of this machine set by the caller, **never** by `ProfileChecks`. `Warnings` asks it once per port, in order, with the mapping **as written** (an unset listen address stays unset: the default is the backend's, `Capabilities.DefaultListenAddress`, declared by `internal/kind` as `127.0.0.1` and the very value `nativeConfig` writes: one source) and, for a held port, adds `Warning{Field: "ports[i].host_port", Text}` right after the listen-address Warn of that same port, so the order is port by port, then the mounts, then the facts of the host with no field. `PortHolder{Kind, Cluster}`: `HolderProxy` (`PortIsProxyPortWarning`: `Port 8080 is DevDesk's proxy port (network.proxy_port)`), `HolderCluster` (`PortUsedByClusterWarning`: `Port 8080 is already used by cluster 'dev'`, the listed name through `printable`) and `HolderMachine` (`PortInUseWarning`: `Port 8080 is already in use on this machine`, no process, user or address is ever named); the zero kind, or one this code does not know, has no sentence and says nothing. A holder sentence already said for the profile (the same port held the same way on TCP and UDP) is said once, at the first port. It is a Warn and never a refusal: the table of sockets is a snapshot, the list of clusters dates from its last read, and the tool fails fast and leaves nothing when a bind is refused, so a refusal on stale data would be a false no (D196). `Validate` is unchanged.

- **Topology and workers (OC-91, D250, `topology.go`).** `Profile.Topology()` counts control planes and workers (no node is one control
  plane). `WorkersEditable()` is true for one control plane and at most `MaxFormWorkers` (3) workers. `WithWorkers(n)` returns a copy and
  never modifies the profile: control plane first, then the profile's own workers, then added ones with the control plane's image. It
  returns the profile as written when it is not editable, `n` is outside 0..3, or `n` is its own count, so the native configuration of an
  unchanged profile does not move. Ports and mounts stay on the first control plane (`nativeConfig`).

- **Registries (OC-90, D254, `registry.go`, `registry_dir*.go`).** `Profile.Registries` is a list of `Registry{Host, ConfigDir}`.
  `validateContent` reads it after the mounts and before the API address: at most `MaxRegistries` (16), `ValidRegistryHost` (lowercase host
  name or IPv4, optional port without leading zero; no IPv6, no `_default`), no duplicate, and `ConfigDir` under the host path rule of the
  mounts (`validHostPath`) plus no `:` (`ReasonProfileConfigDirColon`; the drive colon on Windows is accepted), since both engines refuse it.
  `mounts[].host_path` has no `:` rule. `ReadRegistryDir` judges the directory by one `Lstat`, trailing separators trimmed, and never opens,
  lists or follows it (`TestRegistryDirSourcesOnlyLstat`): missing, not a directory (a path through a file included), link or junction,
  another user's directory closed to others (unix only; the user's own is fine whatever its mode, as measured), unchecked, fine.
  `RegistryDirRefusal` refuses the first two: rootful Docker would create a missing directory owned by root and rootless Podman fails.
  `Warnings` says, per registry after the mounts, the `SensitiveMount` reason then `RegistryDirWarning`, then one Warn (field `registries`)
  when a node image is not in `Checks.CheckedImages` (every image of `KubernetesImages`, filled by `ProfileChecks`) or a node has none.
  `Checks.RegistryDir` is set by the caller: the form reads it once per path in `profileChecksCmd`, and greys `Create` with the refusal
  reason (`ProfileChecksMsg.Refusals`, `createStep`).

### Name limit per profile (OC-59b3a)

`MaxNameLength` (49) is the budget of a cluster with one control plane. A backend that has a shorter budget for some profiles implements `cluster.NameLimiter` (`NameLimit(Profile) int`) and the number is **its data**: the package holds no constant that supposes the tool. `cluster.CheckNameLimit(backend, name, profile)` is nil for a backend that is no limiter, for a limit that is zero, negative or not tighter than `MaxNameLength`, and for the zero name; else a `*NameError` with `ReasonNameTooLongForProfile(limit)` (`Name is longer than 40 characters, the limit for this profile`), so `errors.Is(err, ErrInvalidName)` holds. `Request.Validate` does not call it (it has no backend); `Create` calls it right after `Validate` (59b3b) and the form of OC-63a1 will call it at each keystroke: one function, one sentence. `internal/kind` answers 40 from two control planes (the tool adds a `<name>-external-load-balancer` node, 23 characters, probe section 10) and 49 otherwise; workers do not count and there is no tier of 48. The name of a cluster that exists is never judged again, so the figure can be raised without a migration.
- **For OC-59b (the backend).** An empty `listen_address` means the backend's loopback default: write `127.0.0.1` explicitly in the
  native file (a test on the generated file), never leave the tool's own default. Generate the native file with a yaml.v3 marshaler,
  never from a template or by concatenation: a value is data. The backend receives only a `cluster.Request` (validated by
  `Request.Validate`), never a `config` type.
- **For OC-63a (the confirmation).** The profile Warn (a port open to the network, a sensitive or unverified mount, an image not pinned by digest)
  are shown in the confirmation, before any command is run.
- **Not done here:** the consumers (`N` and its confirmation, OC-63a; the greyed `N` with the validation error,
  OC-61a, now `cluster.CreateAvailability`, see "Prerequisites"), the native-file escape hatch (OC-60c).

### The default profile (OC-60b, DEVDESK-876)

`cluster.DefaultProfile(caps Capabilities, tool Tool) Profile` (`internal/cluster/default_profile.go`) is the profile a creation uses
when the user picked none. It is **pure** and returns a fresh value at each call (nothing is shared with `caps`): one `control-plane`
node, `APIAddress` `DefaultAPIAddress` (`127.0.0.1`), no host port, no mount, `Name` `DefaultNameBase` (`dev`; the view numbers the
cluster with `FirstFreeName`, so several default clusters get `dev`, `dev-2`... and never fight for a host port: the tool picks the API
port). The node image is `caps.NodeImages[tool.Version]`, an **exact** match: a version that has no entry (an unknown patch, a prefix,
`""`, even when the table has a `""` key) gets a node **with no image**, and the `Warnings` of OC-60a apply as they are ("A node has no
image..."), because a digest belongs to one version of the tool and an image nobody tried is never presented as pinned.
`DefaultProfileLabel` (`Default profile`) is the entry of `N` in OC-63a. The profile is **never saved**, in the context or anywhere
(decision 8e): it is generated only when a creation asks for it, and the static guard
`TestTheDefaultProfileIsBuiltOnlyWhereACreationIsAsked` (`internal/engineguard`) fails on a use of `cluster.DefaultProfile` outside
`internal/cluster` and `internal/ui/clusters`, so neither the router, `Init` nor `internal/config` produces it.

`Capabilities.NodeImages map[string]string` is the image of the default profile, declared by the backend like the rest: key a
`Tool.Version`, value a full reference pinned by digest (`repo:tag@sha256:<64 hex>`).

**The Kubernetes versions (OC-97, D253, `kubernetes_images.go`).** `Capabilities.KubernetesImages map[string][]KubernetesImage` is
the table: key a `Tool.Version`, value the `{Version, Image}` entries published for it, newest first. `internal/kind` declares four
for `0.33.0` and four for `0.32.0` (`kubernetesImages`, `internal/kind/capabilities.go`), and derives `nodeImages` from the first
entry of each list, so there is one literal. The values are those of `KIND_N_NODE`, `KIND_N_NODE_2` to `_4` and the `KIND_N1_`
ones of `tools/engine-vms/versions.env`, byte for byte. Tests compare the table to that file and to the user page, so a bump of the
tool edits the three together. `(*Backend).Capabilities` returns a deep copy (each slice is cloned).

- `Capabilities.KubernetesImagesFor(tool)`: the list of the **exact** version, as a copy; nil for an empty, untested or unknown one.
- `Profile.WithNodeImage(image)`: a copy whose every node has `image`; `""` is a plain copy; a profile with no node becomes one
  control plane.
- `Profile.GivesNodeImage()`: at least one node names an image.
- `Profile.KubernetesOf(images)`: the version whose image every node names exactly, else false.
`DefaultImage` and `DefaultImagePinned` are unchanged (they describe the image the tool picks when a profile gives none).

## Routing of a creation (DEVDESK-1076)

`Request.Routing` (`routing.go`) says what a creation installs to route traffic into the cluster; the zero value
(`RoutingNone`) installs nothing. The backend declares Gateway API and Ingress and installs either (see "The install" below);
the creation form offers both (see "Routing in the form"). `RoutingGatewayAPI` and `RoutingIngress` each publish two host ports on `127.0.0.1` (defaults 8081 and 8443) to node ports 80 and 443
(`RoutingPorts`, the one source of the mappings). `Capabilities.Routings` is what a backend offers (`RoutingSpec`: API,
controller, images, added time; `RoutingSpecFor`).

- **Refusals** (`*RoutingError`, a field and a fixed sentence, `errors.Is(err, ErrInvalidRouting)`): a mode not offered, a
  profile of several control planes, a profile publishing node port 80 or 443 (TCP) (`RoutingRefusal`); a port 0, two equal
  ports, a host port the profile publishes (TCP, whatever the listen address) (`ValidateRouting`, every fault).
  `Request.Validate` checks the same without the capabilities and returns the first; the offer is the backend's to check.
- **Warnings** (`Routing.Warnings`): a held port (the profile's sentences), a port below 1024 on a known rootless engine,
  a profile with registries none of which is `docker.io`.
- **Failure**: `ClassRoutingFailed`, the cluster left in place.

### The install plan (`internal/clusterrouting`)

The embedded manifests and the plan as data: no I/O, no tool name, imported by `internal/kind` alone
(`TestOnlyTheBackendImportsThePlan`). `Plan(Kind)` is its one entry point (`KindGatewayAPI`, `KindIngress`; the backend maps
a `RoutingMode` to it through `planKinds`). Guard G15 (`network.md`) recognizes this one function as the source of what is
applied in a node. `Plan(KindGatewayAPI)` returns three steps, each a manifest and its bounded waits, fresh
memory at each call: the Gateway API v1.7.1 Standard definitions (the upstream file unchanged, its SHA-256 pinned by
`TestTheManifestFilesArePinned`, as are the other files), then Established (60 s, the names of `CRDNames()`, read from the file); Traefik v3.8.3 by
digest (`hostPort` 80 and 443, on the control plane by `nodeSelector` on `node-role.kubernetes.io/control-plane`, no Service,
non-root, no capability, read-only root; its ClusterRole can get, list and watch **all Secrets of the cluster**), then the
rollout (300 s); the class and
the Gateway `default/traefik`, then Accepted and Programmed (60 s each). `manifests/README.md` has the sources, licences,
checksums and the bump procedure.
`Plan(KindIngress)` returns two steps: the IngressClass `traefik`, marked default, with no wait, then the same Deployment with
the Ingress provider (`web` the only default entry point, ClusterRole written by DevDesk, `nodes` included), then the
rollout (300 s). An unknown `Kind` gives nil; `testdata/` holds the examples. `docs_page_test.go` of the package holds the five examples equal to the user page (with the versions, the default ports and the quoted sentences of both modes). The commands that apply it are
`docker.ApplyInNode`, `WaitInNode`, `RolloutInNode` and `PodWaitingReasonsInNode` (`network.md`).

### The install (`internal/kind`)

`Capabilities.Routings` declares Gateway API and Ingress, with the same controller and image (`capabilities.go`; `Backend.Capabilities` copies the list and each `Images`).
`nativeConfig` appends `RoutingPorts` after the ports of the profile, on the first control plane; without a routing the
configuration is byte for byte unchanged. `installRouting` (`routing.go`) runs at the end of `Create`, after the file was made
private: it reads the labelled containers and takes the node of this cluster that publishes `127.0.0.1:<HTTP port>` to 80, then
for each step of the plan of the mode (`planKinds`; an empty plan is `RoutingFailureUnknown` before any read) applies the manifest (2 min bound) and runs its waits, inside the node with
`/etc/kubernetes/admin.conf` (the dedicated kubeconfig is never opened). Last, `probeRoutingPort` asks
`GET http://127.0.0.1:<port>/` with no proxy and no redirect followed, any status being an answer, 1 s apart for at most 30 s;
Each request is bounded to 5 s. The probe is skipped, and logged, when `docker.EnginePortsAreLocal()` is false (Docker
Desktop, a remote engine): the creation then succeeds without having checked the port from the host. Guard G15 (`network.md`) holds the one apply site.

| What happened | Result |
|---|---|
| the context was cancelled | `*InterruptedError` (the caller compensates, as for the tool) |
| the deadline of the caller | `RoutingFailureNotReady`, wrapping `context.DeadlineExceeded`, never compensated |
| the engine cannot be asked | `RoutingFailureEngine` |
| no node publishes the port, an apply refused | `RoutingFailureUnknown` |
| a rollout failed and a pod waits on `ErrImagePull` or `ImagePullBackOff` (one read) | `RoutingFailureImagePull` |
| another rollout or wait that failed | `RoutingFailureNotReady` |
| no answer to the probe | `RoutingFailureNoAnswer` |

Every failure is `ClassRoutingFailed`: the cluster and its kubeconfig stay, nothing is deleted or applied again. The error of a
node command holds what it printed: it is redacted whole (proxy `Redactor`, then `NewError`'s `logredact`) into the cause, and
never wrapped. The client's `Warning:` lines are dropped from it (only the first line of a cause is kept), and a failed rollout
names the waiting reasons of the pods ahead of what the command said.

## `internal/cluster/clustertest`

A non-test package imported by `_test.go` files only (`TestOnlyTestsImportClusterTest`).

- **`Fake`**: an in-memory `Backend`, safe for concurrent use. `New(clusters...)`, `SetClusters`, `Calls()` (the journal of creations
  and deletions, in order, a copy), `CreateStarted()` (each request, once validated and recorded). `ToolResult`, `DetectErr`, `ListErr`,
  `CreateErr` (returned after the request is validated and recorded), `DeleteErr`, `Caps` (default: linux and wsl2; detect, list,
  create, delete; no `TestedVersions`) and `BlockCreate` (Create waits for its context and returns its error: cancellation tests, OC-64) and
`InterruptLeaves` (OC-64: a `Create` cancelled after the request was recorded, while `HoldCreate` or `BlockCreate` waits, lists the cluster with one
stopped node and returns `cluster.NewInterrupted`; cut before, or by a deadline, it answers as without the option). A successful
  `Create` lists a running one-node cluster; `Delete` refuses the zero name without a call. The fake reads the label
  `devdesk.test/cluster` (`NodeLabel`, `NodeLabels(name)`). `WithRouting()` declares Gateway API with dummy data (none is
  declared by default); `RoutingErr` is returned after a successful creation that asked for a routing, the cluster staying listed.
- **`DetectCalls()`** (OC-61a) counts the calls of `Detect`, cancelled ones included, under the fake's lock (safe under `-race`), outside the
  journal `Calls()`: a test proves the router starts the tool once, or not at all, by counting here.
- **`ListCalls()`** (OC-62a) is the same for `List`: it counts the calls, cancelled ones included, under the lock and outside `Calls()`. A view test
  proves the list is read in a `Cmd` and never in `Update` (Rule 110) by reading it before and after the `Cmd` runs.
- **`Install(t, b)`** registers `b` (any `cluster.Backend`, so a `*Stopping` stays a `cluster.Stopper` for the router to find) under `cluster.DefaultBackend` and restores the registry in `t.Cleanup`.
- **`Stopping`** (OC-70, `stopping.go`): a `Fake` that is also a `cluster.Stopper`; `NewStopping(clusters...)` has the operations of `New` plus `OpStop` and `OpStart`. `Stop` and `Start` check the context, the name, the cluster (`ClassUnknown` when it is not listed) and the shape of the cluster (`Caps.CanStopStart(cluster.ShapeOfNodes(...))`, `ClassUnsupportedCluster`), journal the call (`PowerCalls() []PowerCall{Op, Name}`, outside `Calls()`; a refused call is not journaled), wait on `HoldStop` / `HoldStart` for a receive or for their context, return `StopErr` / `StartErr` (the nodes then do not change) and otherwise set every node of the named cluster, and only it, to not running / running. A valid call that changes nothing is journaled and succeeds. The plain `Fake` stays no `Stopper`.
- **`CheckBackend(t testing.TB, open func(t testing.TB) cluster.Backend)`** is the conformance suite every backend runs in its own
  tests (the fake here, `internal/kind` on fixtures in OC-59b): a `Stopper` exactly when `OpStop` and `OpStart` are supported;
  for a `Stopper`, `Stop` and `Start` called with a cancelled context, an expired deadline and the zero `Name` answer as the other methods do (a bare cancellation, a `ClassTimeout` that wraps the deadline, an error that `Is` `ErrInvalidName`; `checkStopperContract`); `OwnsContainer` false for nil and empty labels; `Create` with a cancelled context returns an error that `Is` `context.Canceled` and is
  not a `*cluster.Error`; `Create` refuses an invalid `Request`; `Delete` refuses the zero `Name` and a kubeconfig that is not the dedicated one; `Detect`, `List`, `Create` and `Delete` answer a cancelled
  context with a bare `context.Canceled` and an expired deadline with a `*cluster.Error` of `ClassTimeout` that wraps both `ErrTimeout`
  and `context.DeadlineExceeded`; any `*cluster.Error` returned has a fixed `Error()`; `checkNodeImages` (OC-60b): every tested version has an entry in `NodeImages` or
  `DefaultImagePinned` is true, no key is empty or outside `TestedVersions`, no value is empty, and `DefaultProfile` of each version
  is valid and has **no Warn** (so each image is valid, pinned by digest and of the repository of `DefaultImage`); a failure says
  `NodeImages` or `default profile`. `checkKubernetesImages` (OC-97): every key is a tested version and every tested version has a
  list (unless `DefaultImagePinned`); `[0].Image` equals `NodeImages`; versions are three numbers, unique and strictly descending;
  each image is pinned, of the `DefaultImage` repository, with the tag `v<Version>`; and the default profile with it is valid with no
  Warn; a failure says `KubernetesImages`. It takes a `testing.TB` and runs no `t.Run`, so a test proves it fails on a lying backend with a recording `TB`.

## Guard G10 — no text names the tool

`internal/engineguard/cluster_guard_test.go`, `TestNoUserFacingTextNamesTheBackend`, reuses the helpers of G2, G3, G8 and G9
(`scanDestructiveTree`, `constString`, `fileConsts`, `funcLabel`). It fails, with file, line and function, on a string literal (or a
concatenation of literals and file-level constants, folded) of a **declared list of packages** (`vocabularyScopes`: `internal/cluster`
with `clustertest`, `internal/command`, `internal/jobs`, and `internal/ui/clusters`, required since OC-62a) that holds the word `kind`
at the word, in any letter case (`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`). Seen: `"kind"`, `"Kind cluster"`, `"kind-dev"`,
`"ki" + "nd"`. Not seen: `kindest/node`, `kindly`, `mankind`, an identifier (`jobs.Kind`), a comment, an import path, a struct tag
(`yaml:"kind"`), a `_test.go` file. The English word *kind* (« this kind of ») is a false positive **on purpose**: rephrase, do not
add an exception. A path that is `Required` and absent, or that holds no scanned file, fails
(`TestVocabularyScopesAndExceptionsAreWellFormed`). `internal/config/kubernetes.go` is in the list since OC-60a (one file: the rest of
`internal/config` carries the `kind` YAML tag of the registries); `internal/ui/clusters` is `Required` since the view exists (OC-62a). The help of the view says
"cluster tool", and the English "any kind of" is avoided there for the same reason.

One exception, `vocabularyExceptions` (key = file + function, `Sites` exact, a reason; an exception without a reason, whose code is
gone, whose count differs or that sits outside the perimeter fails): `internal/cluster/backend.go`, `<package level>`, 1 site,
`DefaultBackend`, the value of a configuration key. `vocabularyMustSee` (sources in memory) fails the test when the detector goes blind.

**Limits** (also in the test header): a word built at run time (`strings.ToLower(x)`, `fmt.Sprintf`), read from a variable, a field, a
file or a constant of another file is not seen; a word joined by `_` (`KIND_EXPERIMENTAL_PROVIDER`) is not seen (such names live in the
backend package, out of scope); data (binary path and version, node image reference, written value, kubeconfig context name, logs)
reaches the screen without being seen, on purpose; a package outside the list is not read (the configuration view shows the value
written; the MCP tools are not in the perimeter, while `internal/ui/jobsview` is since OC-62b: its first text column is titled `Type`); non-Go text (docs-site) is not read, and
the user documentation page, `docs-site/docs/reference/clusters.md` (OC-61a), names the tool: that is wanted, and the sentence of a missing
tool sends the user there (`internal/cluster/docs_page_test.go` holds the page, its entry in `mkdocs.yml` under `Reference` and the tested versions of
`tools/engine-vms/versions.env`).

## Backend import guard

`TestTheViewsDoNotImportABackend` reads the imports of **every** `.go` file of the module, tests included, and fails on an import of a
backend package (`clusterBackendPackages`, today `internal/kind`) outside an allow list: `main.go` (the composition root) and the
backend package itself. A file under `internal/ui/` or `internal/app/` gets the message that cites criterion 6; any other says to wire the
backend in `main.go` with `cluster.Provide`. A view and the router use `cluster.Backend` and, in tests, `clustertest.Fake`.
`TestOnlyTestsImportClusterTest` keeps the fake out of the `dk` binary.

## Prerequisites (OC-61a, DEVDESK-877)

`internal/cluster/prerequisites.go`. "Can this machine create a cluster?" is a verdict, `Prerequisites{Platform, Caps, Tool, Problem}`, with
private `reason` and `logText`. Three pieces:

- **`Assess(Facts) Prerequisites`** is pure (a table test, no fake). It returns ONE `Problem`, the first in this order: `ProblemBackend`
  (`kubernetes.backend` is not a known value; the reason is `(*BackendError).Error()` as it is, quoting the value and the accepted ones: a
  datum, the one text that may hold the tool's name), `ProblemNotLinked` (`ErrBackendNotLinked`; any other error of `Open` too, with the
  generic sentence and its cause in the log), `ProblemEngineNotSupported` (`ErrInvalidEngine` or `ClassEngineNotSupported`, at the opening
  or from `Detect`), `ProblemPlatform` (`!Caps.RunsOn(Platform)`; `Detected` is ignored), `ProblemToolNotFound` (`ClassToolNotFound`),
  `ProblemToolUnanswered` (any other error of `Detect`, unclassified ones included). Caps is ignored when `OpenErr` is set, and the tool is kept
  only when `Detect` was reached and answered.
- **`CheckPrerequisites(ctx, platform, b, openErr, readHost)`** gathers the facts and adds the one call `b.Detect`, made only when `Assess` of what
  is known before it blocks nothing (no tool on a platform that is refused, none when the backend did not open, criterion 5 of the story). A
  failure of `Detect` is a verdict; the one error returned is the bare cancellation of `ctx`, which the caller drops. A deadline is a
  `ClassTimeout` of `Detect`, so `ProblemToolUnanswered`. `readHost` (nil: no read) is OC-61b3, below.
- **`CreateAvailability(p *Prerequisites, engineDown string) Availability`** is THE computation of `N` (Rule 130): the header greys with it
  and the handler refuses with it, the reason at level Warn. Order: `p.Reason()` when `p.Blocks()`, then `engineDown`, then
  `ReasonCreateNotOffered` when the backend does not declare `OpCreate`, else available. `p == nil` (not known yet) is available. An engine
  that is missing, stopped or refusing access is a **state of the view** (`components.EngineDown`, fed by its own lists, OC-24), not a
  prerequisite: a snapshot taken once would stay grey after the engine started. The view passes `m.engineDown.Text()` (`internal/ui/clusters`, OC-62a: the
  wiring is end to end, `TestClustersViewGreysCreateWithTheEngineSentence`). `Availability` mirrors `shortcut.Availability` (an empty reason is available) because `internal/cluster` imports no view.

`Blocks()` is every problem but `ProblemNone` and `ProblemToolUnanswered`: a tool that did not answer does not grey `N` (not knowing is not
knowing it is a no, the creation will say what fails). `Reason()` is empty unless it blocks. `Notice()` is the status line of the view,
derived on every frame, no timer: an Error for a blocking problem (its reason) or a tool that did not answer, an Info for a version that is
not among the tested ones or could not be read (nothing is greyed, D14), nothing otherwise. `ToolVersionWordings()` gives the values of the header entry `ToolHeaderKey` (`Tool`), longest first: `<version>`; for an untested one
`<version> (untested)`, `<version> untested`, `<version> !`, `<version>`; `version unknown`, `unknown`; none when no tool was found. The header takes the
first that fits `shortcut.HeaderValueWidth` (`…` when none does): the version alone, never cut, because a long path (a WinGet install) truncated it away
(DEVDESK-1082). `ToolLine()` (`<path> <version>`, `<path> (version unknown)`) is what the
creation form summary shows. Both are data, to draw through `components.Printable`. `LogText()` is the redacted text of the error that decided, for a tool that did not answer (and a backend
that could not be opened): the router logs it, never `%v`.

| Situation | `CreateAvailability` (Warn when pressed) | `Notice()` | `Detect` called |
|---|---|---|---|
| `kubernetes.backend: k3d` | `kubernetes.backend: unknown value "k3d" (accepted: kind)` | same, Error | no |
| no backend linked | `This build of DevDesk has no cluster backend` | same, Error | no |
| engine refused (at the opening or by `Detect`) | `MsgEngineNotSupported` | same, Error | no / yes |
| macOS, WSL1, other | `Clusters are supported on Linux, WSL2 and Windows for now` (`ReasonPlatform`) | same, Error | no |
| Podman on Windows (OC-87h) | `Podman is not supported for clusters on Windows — use Docker` (`EngineNotOnPlatformMessage`, `ProblemEngineNotSupported`) | same, Error | no |
| Docker in Windows containers mode (OC-87h) | `Docker is in Windows containers mode — switch Docker Desktop to Linux containers` (`ReasonWindowsContainers`, `ProblemEngineNotSupported`) | same, Error | yes |
| no tool | `MsgToolNotFound` | same, Error | yes |
| tool that did not answer | available | `The cluster tool did not answer when asked for its version — check logs`, Error | yes |
| version outside N and N-1, or unreadable | available | `The cluster tool version is not among the tested versions — everything stays available`, Info | yes |
| engine missing, stopped or refusing (the view) | the sentence of `EngineDown`, word for word | the view shows `EngineDown.Status()` first | n/a |
| Podman without root, `cpu` not delegated, or cgroup v1 (OC-61b1) | the sentence of `CreateReason()` (below), after the engine's | none (`Blocks()` is false) | yes |
| `create` not declared | `Creating a cluster is not available yet` (`ReasonCreateNotOffered`) | none | n/a |

**Windows (OC-87h, DEVDESK-987).** The backend declares `PlatformWindows` and `Capabilities.PlatformEngines` (`map[Platform][]string`, `{windows: [docker]}`;
`EngineAllowedOn(p, engine)`: a platform with no entry runs every engine, an unknown engine `""` is never refused). `Assess` judges it right after the platform and
before `Detect`: `Facts.Engine` (the engine in use, a new parameter of `CheckPrerequisites(ctx, platform, engineName, b, openErr, readHost)`, `""` when unknown) not in the list is
`ProblemEngineNotSupported` with `EngineNotOnPlatformMessage` (fixed words and the names of the engine and the platform, G10) and nothing is asked: no `Detect`, no host read. A Docker
Desktop in Windows containers mode is read by the one `docker.ReadEngineOS` (`internal/docker/engine_os.go`, ONE `info --format {{.OSType}}`, `linux` measured on Docker Desktop in Linux containers mode,
`docs/measurements/2026-12-02-cluster-windows.md`; `windows` is the documented value and was NEVER recorded; an answer that is not exactly one word is `EngineOSOther`, an empty one unknown, Podman is never asked) which the router calls in the
Cmd of the detection (`clusterContainerOS`, a seam replaced by the `TestMain`) **only when the platform is Windows and the engine is Docker**, after the host read, into `HostFacts.ContainerOS`; `ContainerOSWindows` blocks with
`ReasonWindowsContainers`, every other value (unknown, Linux, other) and a read that fails block nothing (D14; the failure is logged with `docker.LogText`). The template is a constant of `internal/docker`, not a field of
`engine.Templates` (a test there wants one template per engine, and Podman's `.Host.OS` was never measured). Windows is declared with its file layer only: `declaredWithoutItsLayer` (a test helper,
`internal/kind/windows_layer_test.go`) is run on every platform with the states the layer can be in, and `TestWindowsIsDeclaredOnlyWithTheNativeLayerInstalled` (a Windows build) holds `nativeFiles` and
`windowsPrivateCreation` set. The contract scenario is `system/info-os-type` (Docker only, `TestContractInfoReadsTheOSTypeOfDocker`: it ends for Podman; the lab VMs run Linux containers, so a
recording says `linux`, and the contract fails on anything else): recorded on the lab on docker 29.10.1 and 28.5.2 (`DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract:record -- docker n` and `... docker n1`),
so `minVersionedFixtures` is 50 and `TestTheRecordedOSTypeReadsAsLinux` replays both. Validated once, on one native Windows machine with Docker Desktop in Linux containers mode (2026-12-05, `docs/measurements/2026-12-05-cluster-windows-native.md`): a creation, the nodes level, a deletion, the PowerShell lines of `Y` and the access list of the kubeconfig. What is NOT validated: the cmd line of `Y`, the real `OSType` of a Windows containers mode, the cancellation of a creation, a domain account, a redirected profile, an antivirus, and any other machine. The user page `docs-site/docs/reference/clusters.md` says so.

`ReasonPlatform` is a constant because the story fixes the text; `TestThePlatformSentenceNamesThePlatformsOfTheBackend`
(`internal/kind/platform_sentence_test.go`) ties it to the platforms the backend declares, so a change of platforms is a red test and not a
sentence that lies. Since OC-59b3b the backend declares `OpCreate` (`Capabilities.Operations` is `[detect list create delete]`), which removes `ReasonCreateNotOffered` and lights `N` with no other change (`TestDeclaringTheCreationLightsTheKey`).

**State and router.** `shared.State.Clusters *shared.ClusterState{Backend, Prerequisites}` is nil until a view asked and the answer landed.
The router (`internal/app/cluster_prerequisites.go`) holds `clustersState{clusterGen, clusterDetecting}`; see `app-shell.md`, "The cluster
prerequisites are detected on request". A detection in flight is not started a second time, except by a `Refresh`, which makes the older answer stale and lets its process end on its own. The detection costs one `LookPath`, one read of `/proc/sys/kernel/osrelease` and at most one
`<tool> version`, in ONE `Cmd` with a 10 s deadline (`clusterDetectTimeout`, an assumption: `version` is near instant). It writes nothing,
creates nothing and never calls `config.Save`.

### What the engine says of this machine (OC-61b3, DEVDESK-878, D197)

`HostFacts{Engine, CPUs, MemTotal, Rootless, Cgroup, Controllers}` (`internal/cluster/resources.go`; 0, `KnownUnknown` and a nil list are unknown; the last three are OC-61b1, below) is kept in `Facts.Host` and
`Prerequisites.Host`; `Assess` keeps it as it is given, even when the tool is mute, and it never changes the verdict. `CheckPrerequisites`
calls `readHost(ctx)` once, **after** `Detect`, with the same `ctx` (so the 10 s of the detection bound the engine too), and only when
`Assess` of what is known blocks nothing: a refused platform, a backend that did not open or an absent tool read nothing, while a tool that
did not answer or an untested version do. A failure of `readHost`, a deadline included, is no verdict: `Host` stays the zero value, nothing
blocks, and the facts returned beside the error are dropped; its bare cancellation is the one error, as for `Detect`. The router
(`internal/app/cluster_prerequisites.go`) builds `readHost` in Update over the seam `clusterHostFacts` (production `readClusterHostFacts`,
which calls `docker.ReadClusterHost` and puts on the facts the engine name copied from `engine.Current()` in Update: `HostFacts.Engine` is a
label only, `ReadClusterHost` reads `engine.Current()` when the Cmd runs; an answer that a switch made stale is dropped by the generation,
`forgetClusterPrerequisites` at a saved `EngineChanged` or a context switch) and logs a failure that is no cancellation as
`ERROR [app] cluster host facts: <docker.LogText(err)>`, never the engine's words anywhere else (the first stderr line, redacted by OC-24, with
a URL reduced to `scheme://***@host:port`, so a remote engine's host name does reach the journal). The line is logged at each detection
while the engine is stopped or absent: assumed noise, in line with OC-24. The seam is neutralised in the `TestMain` of
`internal/app`. The facts are forgotten with the prerequisites (context switch, saved engine change) and read again by `ctrl+r`.

`docker.ReadClusterHost(ctx) (ClusterHost{CPUs, MemTotal, Rootless, Cgroup, Controllers}, error)` (`internal/docker/cluster_host.go`) is ONE `info --format
<Templates.ClusterHost>` (Docker `{{.NCPU}}\t{{.MemTotal}}`, the shape of `Templates.Info`; Podman the same two fields then three more, OC-61b1 below; a field of
its own so the dashboard's template cannot move it). Order: `engineAvailable()`, `ctx.Err()`, the runner with `Ctx`, then `readFailure`, so an
engine that cannot be asked is a typed `*UnavailableError` (OC-24). Unlike `FetchCapacity`, which refuses a figure it cannot read (the
dashboard divides by it), a number it cannot read, an empty field included, is unknown (0, nil): only the line end is trimmed, so a leading
tab is an empty first field. `FetchCapacity` is unchanged.

**The two Warn** (`resources.go`, added by `Profile.Warnings` with no field, after the proxy ones, from `Checks.Running`, `Pending` and
`MemTotal`, which are facts of this machine set by the caller and never by `ProfileChecks`): `RunningClustersWarning(n)` when
`Running >= RunningClustersWarnAt` (2), then `LowMemoryWarning(total, others, newNodes, otherExtraNodes)` when `total > 0` and
`total - EngineBaselineMemory - IdleClusterMemory x others - NewClusterMemory - NodeMemory x extraNodes < MemoryFloor`, strictly, with `others = Running + Pending`,
`extraNodes = (max(RunningNodes, Running) + Pending - others) + (newNodes - 1)` (`newNodes` is the topology of the profile; a pending creation counts as one node, and the load balancer the tool adds to a new cluster of several control planes is not counted, while the one of a listed cluster is)
(512 MiB, 512 MiB, 700 MiB, 1 GiB). The constants come from OC-58 section 8 (`docs/measurements/2026-11-30-cluster-kind.md`). **Measured:** the engine alone 379 to 460 MiB, an idle one-node
cluster +474 to +513 MiB, two clusters in a 3 GiB VM. **Extrapolated or proposed by the measurement:** a third cluster would leave about 0.9 GiB, the 700 MiB margin
and the 1 GiB floor (it says "would leave", the third cluster was not created in full). The formula coded is `MemTotal - 512 - 512 x others - 700 < 1 GiB`, whereas the
measurement suggested `available - 700 MiB < 1 GiB` (settled, not measured; D197); the figure used is `MemTotal` of `info`, not the `available` of the measurement, and no threshold reads
the CPU count (D197). A Warn and never a refusal: `CreateAvailability` is unchanged, `Validate` does not read the facts. No sentence names the
tool or an engine (guard G10, `TestNoResourceSentenceNamesTheTool`); with none or one other cluster the memory sentence says `no cluster runs
yet` / `1 cluster already runs`. Its `N clusters already run` counts the running clusters AND the creations queued or under way
(`Running + Pending`), while `N clusters are already running` counts the running ones only. Each node beyond the first of a cluster, new or
already there, adds `NodeMemory` (512 MiB, an estimate, the idle one-node footprint reused; no cluster of several nodes was measured); the
sentence says it is an estimate as soon as such a node counts, and says `a new cluster of N nodes` when the new one has several. With one node
everywhere, the arithmetic and the sentence are those of OC-61b3.

### Creating as a regular user on Podman (OC-61b1, DEVDESK-878, D198)

An engine that runs without root can only give the cluster tool the cgroup controllers that the user's systemd manager delegates, and on a cgroup
v1 host it gives none: the tool refuses after the user waited. The machine says so before, and `N` is greyed with the reason. The block is a field of
`Prerequisites` of its own (`create`, `internal/cluster/rootless.go`), **never a `Problem`**: a `Problem` that blocks empties the table and greys `D`
(OC-62a), and a user must still see, delete and copy the kubeconfig of a cluster that exists. `Blocks()`, `Problem`, `Reason()`, `Notice()` and
`DeleteAvailability` do not move, the list is still read, `D`, `Y` and `→` stay lit; only `CreateAvailability` reads it, in this order: what blocks, the
engine of the view (`engineDown`), `CreateReason()`, then a backend that does not declare `OpCreate`.

**What is read** (the effect, never the cause: DevDesk does not ask systemd what it was told, it asks the engine what it may use). Podman's `info` template
(`engine.Templates.ClusterHost`) is now `{{.Host.CPUs}}\t{{.Host.MemTotal}}\t{{.Host.Security.Rootless}}\t{{.Host.CgroupsVersion}}\t{{.Host.CgroupControllers}}`, still ONE call
(note the `s` of `CgroupsVersion`: the JSON field is `cgroupVersion`, the template field is not; the list prints as `[cpuset cpu io memory pids]`). Docker keeps its
two fields and reads none of the three (the rule is Podman's: Docker is never greyed by it). `docker.ReadClusterHost` reads each field on its own, so one that does not read in
full is unknown and the others stay: `Rootless` exactly `true` or `false` (`docker.RootlessYes`, `RootlessNo`, else `RootlessUnknown`), `Cgroup` exactly `v1` or `v2` (1, 2, else 0; a bare `2` is
Docker's shape and is unknown), `Controllers` exactly `[a b c]` with each name matching `^[a-z_]{1,32}$` and at most 32 names (`[]` is a list that was read and is empty; anything else, a JSON list
included, is nil as a whole, because a text that is not recognized in full is not partly believed). Nothing else of the engine's text is kept, so no path, user or raw output can reach a surface through it
(`TestNothingButFilteredValuesIsKept`). The router's adapter (`readClusterHostFacts`) copies the three into `cluster.HostFacts{Rootless Known, Cgroup, Controllers}` and `Assess` keeps its own copy of the list.

**The rule** (`assessRootless`, pure; the requirement is the backend's declaration `Capabilities.RootlessCgroup` and `RootlessControllers`, data, `internal/kind`: 2 and `cpu, memory, pids`):
it applies only when the engine named in the facts is Podman AND it is known to run without root. Cgroup 1 with a requirement of 2 is "cgroup v1". Otherwise, cgroup 2 with a KNOWN list and a required
controller missing is "not delegated" (the missing ones in the backend's order). Every fact unknown (rootless, cgroup version, the list), Docker, a rootful Podman and a backend that declares no requirement grey nothing
(D14, Rule 130); a known empty list is a list, so it greys. It is computed by `Assess` even when the tool is mute or its version untested (those block nothing, so the machine's own limit is still said).

| Case | `CreateReason()` (footer, Warn, pressing `N`) | First line of the `?` help section |
|---|---|---|
| CPU alone not delegated | `Cannot create a cluster as a regular user: CPU is not delegated (see ?)` | `N is greyed here: the engine runs without root and CPU is not delegated to your user.` |
| cgroup v1 | `Cannot create a cluster as a regular user: cgroup v2 is needed (see ?)` | `N is greyed here: the engine runs without root and this machine uses cgroup v1.` |
| memory or process count alone, or several | `Cannot create a cluster as a regular user: limits not delegated (see ?)` | `... and CPU, memory, process count are not delegated to your user.` (the ones missing, in that order) |
| anything else | none | `This does not apply to this machine.` |

`CreateCause()` is the fact for the first line, `CreateFixes()` the correction lines, `CreateLog()` the fixed words of the journal. The footer sentences are 70 to 71 cells (the 78 of an 80 column footer), the fact first, and none holds a path, a user, a
controller of the engine's list or the tool. The help section `Creating a cluster as a regular user` (`internal/ui/clusters/help.go`) is always there: the derived line, the fix (`add a drop-in for user@.service with Delegate=yes, log in again, then press ctrl+r`, or `boot with cgroup v2
(systemd.unified_cgroup_hierarchy=1), then press ctrl+r`), then `DevDesk never runs these commands.` as the last line. The user page (`docs-site/docs/reference/clusters.md`, "Podman without root") holds the drop-in as text. The router logs
`Cluster prerequisites for context <name>: <problem>, create: none|not delegated|cgroup v1`. **Guard G13** (`docs/architecture/network.md`) keeps the correction a text: nothing in the module starts `systemctl`, `systemd-run`, `loginctl` or `busctl` (a privilege wrapper included) or changes anything under `/sys` or `/etc`.

**Measured and not measured** (`docs/measurements/2026-12-04-cluster-rootless.md`). Measured: the template and its output on Podman 6.2.1 and 5.8.11, rootless and rootful (`true v2 [cpuset cpu io memory pids]`, `false v2 [cpuset cpu io memory hugetlb pids rdma misc]`), and that the rootless list equals what
`user@<uid>.service` delegates. The template field is `CgroupsVersion` (with an `s`), as measured; the JSON field is `cgroupVersion`. **Not measured, derived:** a rootless Podman with `cpu` missing, a cgroup v1 host and an empty list (the lab could not produce them without a change of its configuration, section 5 of the note): the tests that cover them say `derived` and test the rule, they are not observations. The tool's own requirement (cgroup v2, the three controllers)
is read in its source, not replayed on the tested versions. The five-field line was run as one on both Podman versions, rootless and rootful (the note's last section; the tests write other CPU and memory values), and it is also recorded as the contract scenario `system/info-cluster-host` on the four configurations (docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11), so `minVersionedFixtures` was 48 then (50 since `system/info-os-type`). The tests of `internal/docker` and `internal/app` that spell the line write other CPU and memory values.
**Blast radius:** the five fields are ONE template. A Podman older than 5.8.11 that lacks one of them makes `info` itself fail, so `ReadClusterHost` returns an error and the memory Warn of OC-61b3 is lost with the rootless block (fail-open: `Host` stays the zero value, nothing is greyed, nothing blocks). **Dropped:** `systemd-run --scope --user -p Delegate=yes` was considered; a scope under the user manager can only delegate what that manager already has, and the missing controller is exactly that, so the option was dropped until it is measured and is shipped nowhere (D198).

## The Clusters view (OC-62, DEVDESK-879)

`internal/ui/clusters`, opened by `:clusters` or `:k8s` (`command.ViewClusters`; no spelling is the name of the tool, `TestKindIsNotACommand`). OC-62a is
the clusters level, OC-62b the nodes level (below), both read only; the export copy `Y` is OC-66, and its choice of two lines OC-67 ("The export copy", below), creation is OC-63a (the machinery is OC-63a1, below; the gesture is OC-63a2) and deletion OC-65 (the machinery is OC-65a, the gesture OC-65b, "Deleting a cluster: the gesture", below).

**The flow.** The view takes its backend ONLY from `shared.ClusterPrerequisitesMsg` (`State.Backend`), so it lists with the very backend
whose tool was found, and it never calls `cluster.Open`. `Init` sends `shared.ClusterPrerequisitesRequestMsg{Refresh: false}` (the router
calls `Init` on every entry, so each entry asks again; a known answer is sent again and nothing runs). Each answer that does not block
(`Prerequisites.Blocks()` false) starts ONE read: `startList` numbers it (`listSeq`, `listing`) in `Update` and returns the `Cmd`
(`listClustersCmd`) that calls `Backend.List` under `listTimeout` (30 s), then `os.UserHomeDir` and `cluster.ReadOrigin` per cluster. The
answer is `ClustersListedMsg{Seq, Rows, Err}`; one whose number is not the current one is dropped. A verdict that blocks starts nothing
(no process), makes a read in flight stale, empties the table and ends the state of the engine. **No polling**: the list is read on entry
and on `ctrl+r` (`requestPrerequisites(true)`: the router detects again, and its answer reads again; **ignored while a read is in flight**, with the Info
`Already reading the clusters`, since a second one would only start a second process), so a cluster stopped from another view
shows as running until then. An answer that arrives while another view is on screen is lost, and the next entry reads.

**Bounded reads.** `listClustersCmd` checks `ctx.Err()` before each `ReadOrigin` (seams `readOrigin` and `listContext`) and answers with the context's
error when it ended, so the clusters after it are not looked at. Known limit: an `os.Lstat` on a hard NFS mount blocks and nothing can interrupt
it; the check only happens between two clusters. The prerequisites are logged by the router, once, not by the view; the view logs only `list:`.
`ClusterRow.Kubeconfig` carries no authority: `Y` and `D` recompute and recheck the path when they act.

**Rule 110.** `Update` does no I/O: `TestAnAnswerListsOnceInTheCmdNotInUpdate` counts `Fake.ListCalls()` before and after the `Cmd`, and the
FIFO test (`TestTheListNeverOpensTheDedicatedKubeconfig`) proves the dedicated file is never opened.

**Rows.** `ClusterRow{Cluster, Origin, Kubeconfig}`. Columns: activity, `Name`, `Origin`, `Nodes` (`3/3 running`, a dimmed `-` for no node),
`State` (`cluster.DeriveState`, never stored). No API, engine or version column: the version of the tool is in the header, every cluster listed
is on the engine in use. Sorts: `Name` (default), `Origin` (DevDesk first), `Nodes` (by nodes that run, then by nodes), `State`. The filter matches
name, origin (the cell's text, `-` for unknown) and state word; the `Nodes` column is not searchable, or `/running` would find a stopped
cluster through `0/3 running`. The activity glyph: `running` at rest (the Kubernetes icon, role `container`), `stopped` skipped, `partial` with a node failed,
no node unknown (`◌`: a cluster the tool lists with no node is not "stopped"); the State word takes the colour of the glyph (`observedCluster`,
`indicator.Style`). The legend is `clustersLegend`, in this package and not in `indicator/legend.go`, because the package is in G10's perimeter.

**`Origin` and `cluster.ReadOrigin(home, ref) (Origin, path)`** (`internal/cluster/origin.go`). `os.Lstat` of `<home>/.kube/devdesk-<ref>.yaml`
and nothing else, never `Open` (OC-66 criterion 4: a kubeconfig is a secret DevDesk does not read, log, show, cache or copy). A regular file is
`OriginDevDesk` (`DevDesk`); an absent file, a link, a directory, a FIFO, or a name that `ParseName` refused (zero `Ref`, no I/O, path `""`) is
`OriginOther` (`other`); a home that is not absolute, or any other error (`EACCES`), is `OriginUnknown` (the zero value, shown as a dimmed `-`):
not knowing is not knowing it is a no. The path comes from `cluster.KubeconfigPath`, one source for the origin and for what OC-66 will copy.
**It is a display, never a proof**: anyone can create a file of that name, so no decision of security (OC-65 deleting, OC-66 copying) rests on it.

**Untrusted text.** `Cluster.Name`, `Node.Name`, container IDs, the tool version and the tool line are data: `components.Printable` in `Cell`, `Search`, the
footer line and the header (`TestUntrustedNamesAreDrawnPrintable`), so the width measured and the text searched are those drawn.

**The status line** (`status()`, derived, no timer), in this order: the load of an empty table (`Loading clusters...`, the shared dot; a new
view is loading until something answers), the state of the engine (`components.EngineDown`), a notice at level Error (what blocks, a tool that did not
answer), the selected cluster (`dev — 3 of 3 nodes running`, `solo — 1 of 1 node running`, `empty — no node found`, the name cut at 40 cells; as
a `RowDetail{Glyph (not Idle), Lead}` with no `Text`, so the glyph is in the footer once), a notice at level Info. This differs from the order of
`Prerequisites` above (engine before notice, load first): a `ctrl+r` must show the dot even when the engine is down. A version that was not
tested is also posted as `footer.Info` (3 s) when a NEW detection arrives (identity of the `*shared.ClusterState`, `noticed`), so it is seen with a row
selected; the same answer broadcast again on each entry does not post it, nor arm a timer, but still reads the list. The body is always `table.View()`
(Rule 139). The header always has the same two entries, `Clusters` (`<n> (<r> running)`, rows on screen, a cluster running when every node runs) and
`Tool` (`ToolVersionWordings()` through `Printable` and fitted to the column, a dimmed `-` until there is one).

**Failures** (`handleListed`). A cancellation says nothing. An `*docker.UnavailableError` in the chain (`EngineDown.Observe`; the backend wraps it in a
`ClassEngineUnavailable`) is the state of the view: the table is emptied, no message, `N` is greyed with that sentence; a list that succeeds ends it.
Any other failure keeps the rows and posts `cluster.UserMessage(err)` at level Error with its timer (`MsgEngineUnavailable` is that, an event, not a
state), the log line being `ERROR [ui/clusters] list: <cluster.LogText(err)>`, never `%v`.

**The keys** (`availability`, one computation read by `GetShortcuts` and `handleKeyMsg`, Rule 130; the code spells `keymap.New`, `keymap.Delete`,
`keymap.Copy`). `N`: `cluster.CreateAvailability(prereq, engineDown.Text())`, and while nothing blocks, greyed with
`ReasonCreateNotOffered` (since OC-63a2 `N` opens the creation form instead, see "Creating a cluster: the form"; `ReasonCreateNotOffered` stays for a backend that does not offer `create`); before the router has answered with a backend, `N` says `reasonDetecting` (`The cluster tool is still being detected`), since the form will need the capabilities of that answer. `D` has its own computation since OC-65b, `deleteAvailability` ("Deleting a cluster: the gesture", below). `Y` has its own computation, `copyAvailability` (OC-66, below), and `K` its own, `powerAvailability` (OC-70, "The gesture", below). A refusal is
the reason at level Warn and starts nothing. `.` sorts, `/` filters, `ctrl+r` refreshes, `esc` says nothing at this level.

**Tests.** `internal/ui/clusters` (the view on hand-made rows and on a `clustertest.Fake`), `internal/app/clusters_view_test.go` (through the router, with
`clustertest.Install`; `TestClustersViewGreysCreateWithTheEngineSentence` is the end-to-end check of OC-61a criterion 6), the activity guard
(`migratedTables[ViewClusters] = {"clusters"}`, `migratedSources` the whole package, `seedClustersFooter`, `footerFrameConsumers["ui/clusters"]`),
G10 (`Required`) and `TestTheViewsDoNotImportABackend` (the view imports no `internal/kind`).

**The nodes level (OC-62b).** `→` on a cluster opens its nodes (`levelNodes`, `Model.openName` is the `Cluster.Name`, `Model.nodeTable` a second
`datatable` over `nodeRow{Node}`); `←` and `esc` go back, the cursor staying on that cluster. The nodes come from the rows of the list already read
(`fillNodes` over `table.Items()`): opening and closing read nothing, ask the router for nothing and leave a read in flight alone
(`TestOpeningAndClosingTheNodesReadsNothing`). Columns: the activity column (running is at rest, stopped is `indicator.Skipped`), `Name`, `Role`
(`control-plane`, `worker`, `load-balancer`, a dim dash for a node with no known role), `State` (`running` or `stopped`), `Ports` and `ID`
(12 characters), the last two `Optional`, so a narrow terminal keeps the three that identify a node. The nodes open sorted by Name; `.` walks Name,
Role and State (Ports and ID have no `Less`); `/` filters by name, role and state. Each level has its own filter bar and sort; opening a cluster
starts a fresh nodes table, so a filter on one cluster is never applied to another. Under the table a breadcrumb (`theme.RenderTrail`,
`Clusters`, then the cluster, Rule 123) takes a line of `GetFooterHeight`, the title is `Clusters`, then `theme.IconChevronRight`, then the name cut to `maxNameCells` (40 cells, like the footer line, so an untrusted name never widens the frame's title line), and the footer line of the selected
node is derived (`dev-control-plane — control-plane, running`, no timer). The header is the same at both levels. One `availability()` holds the
drill (`Open`: `No cluster selected`, `This cluster has no node`, `Already inside a cluster`; `Close`: `Already at the top level`, which is greyed
and says nothing when pressed, as in `:jobs`) and `D` and `Y` say `Go back to the list of clusters first` inside a cluster; `N` does not depend on
a row and keeps its sentence at both levels. A new list follows the open cluster (`syncNodes`: the nodes are filled again from the new rows, the
cursor staying on its node); a cluster the list no longer holds takes the view back to the clusters with the Info
`Cluster '<name>' is no longer listed`; what empties the list (a verdict that blocks, an engine that cannot be asked, `clearRows`) closes the nodes silently, and a failure that
keeps the rows keeps the nodes. A cluster that stays listed but has no node any more while it is open keeps the view at the nodes level on purpose: the table is empty (Rule 139), `→` is greyed (`Already inside a cluster`), nothing is said, and `esc` goes back to the list. The name of the cluster and of each node is untrusted text, drawn through `components.Printable` in the cells, the
search, the title, the breadcrumb and the footer. The nodes table is the activity guard's `clusters/nodes`, resized while closed
(`TestTheNodesTableIsSizedBeforeItIsOpened`), and `filterBar()` has a pointer receiver because the bar lives in the model.

## Creating a cluster: the machinery (OC-63a1, DEVDESK-880)

OC-63a is split in two. **63a1 (this section) is the machinery**: the registry kind, the lane, the chain that creates, the bilan and the guard.
**63a2 is the gesture** (next section): the form `N` opens, its Warn, the name checks. Before 63a2 `N` stayed greyed and nothing in the application built the
value a creation is made of. What a user could see of 63a1 alone was: `PROXY` joins the masked
environment patterns, so the inspect of a container, an image, a volume and the layers hides `HTTPS_PROXY`, `NO_PROXY` and the like; `N` says
`The cluster tool is still being detected` before the router has answered; and the `Type` column and the help of `:jobs` know `provision`. Every
other part is tested by tests that build the value themselves.

**One call site (guard G11a).** `Backend.Create` is called in one place, `runCreationCmd` (`internal/ui/clusters/create_run.go`), on a
`confirmedCreation{backend, name, profile}`: a type of the package with unexported fields, so no other package (the router, the MCP server, a
second view) can make one. Its one constructor outside tests is `(*createForm).confirm` (OC-63a2, guard G11b). The static half is
`TestAClusterIsCreatedFromOneCallSite` (`internal/engineguard/cluster_create_guard_test.go`): any non-test `X.Create(a, b, c)` with three
arguments where `X` is not an imported package must be in `createCallExceptions` (key = file + function, exact `Sites`, a reason); the four
permanent entries are `runCreationCmd`, the two functions of `clustertest/conformance.go` and `(*Forge).CreateRepository` of go-github. Its limits
are in `network.md` ("Guard G11"). No MCP tool creates a cluster; `jobs_list` and `jobs_get` only report a run of type `provision`.

**The chain.** One creation is four steps and only the first runs in `Update`:

1. `Model.startCreation` (Update) copies the profile (`Profile.Clone`), creates the context of the queue and returns `jobs.StartCancellable` of a run
   `jobs.NewRun(KindProvision, ViewClusters, "", name, name.JobTarget())` (`cluster:<name>`, display `cluster '<name>'`): the item is **queued**.
2. `waitForLaneCmd` waits on `operations.Acquire(queue)`; a wait that ends first (the run cancelled from `:jobs`, which can stop a run that has a
   queued item) answers `ClusterCreatedMsg{Err: context.Canceled}`, which is the registry's `skipped`, and nothing is launched. A grant that
   races a cancellation is given back. The router's `Work(contextName)` hands the stamped context to this step, and every `ClusterCreatedMsg`
   carries it (`Context`): a view of another context (the views are rebuilt on a switch, but one may be held) shows nothing, reads nothing and
   arms no cursor for a creation that is not its own.
3. `ClusterCreateStartedMsg{creation, context, release}` is a `jobs.Reporter` (the item is `running`), a `jobs.Continuer` **and a `jobs.Abandoner`**.
   Decision J7, **as amended by the review**: `routeWork` runs `Next()` whatever view is alive, but **only when `Apply` found the run and moved it**; when it
   did not (the run was cancelled from `:jobs` between the end of `Acquire` and the arrival of this message, so `FindItem` no longer sees it), it calls
   `Abandon()`, which gives the lane back and starts nothing. A cancelled creation therefore never runs, and a view destroyed by a context switch or a
   saved configuration (`reinitializeViews`) never keeps the lane. `Next()` of a zero value, or with no `release`, starts nothing; with no backend it
   gives the lane back.
4. `runCreationCmd` does `defer release()`, computes the dedicated path (`os.UserHomeDir`, `cluster.KubeconfigPath`: never taken from a list), and
   calls `Create` under `createContext(queue)` (`createTimeout` = 15 min; the longest creation measured on the test VMs, 2 vCPU, took 227 s with the node image already pulled, `docs/measurements/2026-12-04-cluster-contract-durations.md`; since OC-64 the context **derives from
   the queue's**, so `K` in `:jobs` kills the tool: decision J5 of 63a1 is replaced, see "Cancelling a creation") with `Wait: cluster.DefaultWait` and no
   progress callback (OC-63c stays blocked on OC-76a). The lane is released in the same goroutine, whatever happens, after the compensation when there
   is one; a panic in the backend is recovered into a `ClassUnknown` failure (logged with its stack, redacted) so the lane and the item are never left
   behind. The outcome is `ClusterCreatedMsg{Name, Context, Err, Started, Undone, UndoErr}`, a `jobs.Reporter`: done, skipped for a cancellation,
   failed with `Detail = cluster.UserMessage(err)` (or `cluster.MsgCancelLeftover` when a compensation failed).

Both messages have one `case` in `App.update` (`routeWork(command.ViewClusters, msg)`; a test reads the router's sources for it, because the
router cannot build a `ClusterCreateStartedMsg`). A creation is **not** abandoned by `abandonBatches` (it cancels `lifecycle` runs only): the cluster
exists on the engine, not in a context, and the run stays attached to the context it was started in.

**The lane (`cluster.Lane`).** A first-come-first-served lock for the operations that change clusters: `Acquire(ctx) (release, error)`, a
`release` that acts once (a stale second call cannot hand away a lane someone else holds), a waiter that gives up leaves the queue and a grant
that races the end of its context is given back. Listing never takes it. The one instance is the package variable `operations` of
`internal/ui/clusters`, so it outlives the views (one per process). A deletion (OC-65) will go through the same lane; the second creation waits
`queued` in `:jobs`. Quitting DevDesk does not stop a tool already started (it is a child process that may finish alone; OC-64 cancels from `:jobs`, not at exit).

**What the view says.** The view keeps the copy of the registry of `jobs.ChangedMsg` (`runs`, `failures`, `jobsContext`) and derives everything
from it, with no timer:

- the first column (`ClusterRow.activity`, set by `refreshActivity` and by `setRows` through `components.RowState` on the target
  `Cluster.Ref.JobTarget()`, the kind `provision`, observed state `observedCluster`): a row that appears after the creation started is lit too.
  `stateStyle` keeps `observedCluster` (the word `State` is the cluster's state);
- the status line (`creationLine`), after the Error notice and before the selected row: `Creating cluster 'dev' — 1m12s` (the time counts from
  `jobs.Item.RunningSince`, the registry's stamp of the first `running`, so the wait for the lane is not counted; `theme.CompactDuration`, which
  `agentusageview.formatDuration` now calls), or `Waiting to create cluster 'dev' — another cluster operation runs first`, then ` · N more waiting`.
  Only the current context's creations are shown; the name is drawn through `components.Printable` and cut at 40 cells; the dot makes
  `WantsBlink` true. **No row is invented** for a cluster that is not listed yet. The selected row's own line is `components.DescribeRow`
  (so `… : last provision failed — <sentence>` after a failure);
- `beingCreated(name)`: queued or running, in **any** context, because a name is taken on the engine (the form of 63a2 refuses the name with this).

**One creation per name.** `startCreation` refuses a name already queued or running, decided in the same `Update` (`Model.inFlight`, copied on write,
freed by the outcome) and from the registry copy for every context (`beingCreated`): no `StartMsg`, a Warn `Cluster 'dev' is already being created`.

**An abandoned run frees its name (`releaseVanishedNames`).** A run cancelled from `:jobs` after the lane was granted and before the router handled
its start message is abandoned (`Abandon()`): nothing is created and no `ClusterCreatedMsg` or `ClusterDeletedMsg` exists to free the name. Each
`jobs.ChangedMsg` therefore records, in `Model.shown` (copied on write, set in `Update` only), the held names (`inFlight`, `deleting`) the registry has
shown queued or running; a held name that was shown and is no longer held by the registry is freed, for creations and deletions alike. A name the
registry has not shown yet is never freed (the confirmation holds it one message before the registry hears of the run, and an earlier run of the same
name that ended is not this one); the outcome message still frees it and clears its `shown` entry.

**The bilan (`handleCreated`).** A cancellation says nothing. A success is an Info `Cluster 'dev' is ready — Y copies the KUBECONFIG export` (the hint is true: the list read after the creation finds the file the tool wrote) and
the cursor goes onto the cluster when the list comes back (`selectAfterList`, once, armed only when the read really goes out). A failure is the Error
`components.FailureEvent(KindProvision, 'cluster 'dev'', cluster.UserMessage(err))` (`Failed to provision cluster 'dev' — A port the cluster
needs is already in use`), the cause going to the log as `ERROR [ui/clusters] create <name>: <cluster.LogText(err)>`, never `%v`. Both read the list
again (a failed creation may leave a cluster behind); when `cluster.NodesMayRemain(err)` or the error wraps `context.DeadlineExceeded`, a second
read follows `relistAfter` (`NodesMayAppearWithin`, 30 s) later through `clustersRelistMsg`, a `Cmd` on a timer of its own (the activity guard
forbids `tea.Tick` in this package; a message that arrives while another view is on screen is lost and the next entry reads).

**The export copy (`Y`, OC-66, DEVDESK-884; the choice, OC-67, DEVDESK-885, D201).** `Y` on a cluster opens a choice and copies one of two lines that point
the user's `KUBECONFIG` at the dedicated kubeconfig; it never copies the content of the file and nothing is opened, read or written, whatever is picked
(`internal/ui/clusters/export.go`, `copy_choice.go`). DevDesk merges nothing (D201): kubectl merges the files the `KUBECONFIG` list names, and `Y` only
puts one more path in that list.

*The availability.* The file is not opened, not looked at, not stat'ed by `Y`: the `Origin` the list read is what greys it (`copyAvailability`, read by the
header and by the handler, Rule 130): `No cluster selected` with no row, `Go back to the list of clusters first` inside a cluster, `DevDesk has no
kubeconfig for this cluster` for `OriginOther`; `OriginDevDesk` and `OriginUnknown` act (not knowing is not knowing it is a no). `openCopyChoice` reads
that availability, freezes the row (`copyTarget{ref, name}`) and opens the choice.

*The choice.* A `components.ChoiceModal` made `Safe()` (the actions destroy nothing: ordinary buttons, a calm frame, the focus on the first one):
`Add to KUBECONFIG` (focused), `Use this cluster only`, `Cancel`. It is a mode: while it is open `InEditMode()` is true (a letter, `D`, `q` and `?` do
nothing), the header is `enter` (`Copy` on an action, `Cancel` on Cancel, read from `ChoiceModal.Focus()`), `esc` `Cancel` and `←→` `Choose`, the footer
is two lines and `Render` places it over the table. `enter` picks, `esc` and Cancel copy nothing and say nothing, a paste goes nowhere. Its message is
three lines, one sentence each (the modal folds nothing); where the height the router gives does not hold them (12 lines at 80x24) the short form of
two lines is used, `newCopyChoice` measures it, and a resize builds the choice again and keeps the focus on the button it was on (`ChoiceModal.SetFocus`). The name in the title
is cut to `copiedNameCells` (20) cells. `viewEnteredMsg` closes the choice, as it closes the confirmation of a deletion. A `ChoiceModalPickedMsg` or
`ChoiceModalCancelledMsg` that arrives with no choice open is ignored. The choice does not read the availability again on the frozen cluster: a copy
destroys nothing, and a cluster gone since is only a line that names a path that is not there (the limit below).

*The lines.* The path is computed again when a button is picked, from `userHomeDir()` (the environment: no I/O in `Update`, Rule 110) and the validated
`Ref` of the frozen cluster through `cluster.KubeconfigPath`, never `ClusterRow.Kubeconfig`. `quotedPath(path)` quotes it for a POSIX shell (single
quotes, an apostrophe becomes `'\''`) and refuses, returning no text, a path with a control, format (bidi, zero width), line or paragraph separator
character or bytes that are not UTF-8, and a path that holds `os.PathListSeparator` (`KUBECONFIG` is a list, kubectl splits it on that separator, so
the path would become two entries) or a backslash (fish reads `\'` and `\\` between apostrophes, so the POSIX quoting no longer protects the path); both
lines share it, so they refuse the same paths. `exportLine(path)` is `export KUBECONFIG='<path>'` (`Use this cluster only`: the list becomes this
cluster, in that shell). `addLine(path)` is `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'<path>'` (`Add to KUBECONFIG`): the double-quoted half
is expanded by the user's shell on purpose, the list in force or, when the variable is empty or unset, the default kubectl reads; the path is the
single-quoted half and is never expanded. `${KUBECONFIG:-...}` treats empty and unset alike, as kubectl does; the separator is a literal `:`, since a
path with `os.PathListSeparator` is refused. A relative or empty home, a zero `Ref` or a refused path is the Warn `The kubeconfig path cannot be copied
safely`, no write. Otherwise a `Cmd` writes the line through the seam `writeClipboard` (`clipboard.WriteAll`; the `TestMain` of the package replaces it
with a panic, `useClipboard` installs a recorder) and answers `KubeconfigExportCopiedMsg{Cluster, Variant, Err}`, which carries the name and the kind of
line and never the line.

*What kubectl does with it* (client-go `clientcmd` loader). The list is split on `:` and de-duplicated, so pasting a line twice changes nothing. An
absent file is ignored; if every file is absent kubectl has no configuration (it does not fall back to `~/.kube/config`). The first file that sets a
value wins and later files never change it: the `current-context` and an entry of `contexts`, `clusters` or `users` of the same name come from the first
file that has them. `kubectl config use-context` and the entries kubectl creates are written into the first file of the list that exists, and a change to
an existing entry into the file that defines it; when no file of the list exists kubectl creates the first one of the list. The consequences of putting the cluster **last**: the current-context and, while another file of the list exists, the files other tools write
into stay the user's (putting it first would make kubectl, `aws eks update-kubeconfig` and the like write into the file `D` deletes); a context of the
same name already in an earlier file wins over the cluster's, so `--context` reaches the older entry (it may fail, or reach another cluster: DevDesk cannot tell
without reading `~/.kube/config`, so the page advises `kubectl config view --minify --context <name>` before acting, and `Use this cluster only` avoids it); and without `~/.kube/config` the first existing file of the list is the cluster's, so what kubectl
creates goes there and `D` removes it. The name of the context is the cluster tool's own and DevDesk does not read the file to learn it, so no text of
the view names it: the choice says "this cluster", the help says `kubectl config get-contexts` lists it, and the user page gives the measured name.

*Other shells.* fish rejects `${` before it runs anything (the Add line fails, no file is created; fish is not tested on the other line); the equivalent for fish is written by hand from the user
page. PowerShell and cmd have their own lines on native Windows (next paragraph); `quotedPath` is unchanged and still refuses a Windows path, which a POSIX shell is never given.

*Native Windows: PowerShell and cmd (OC-87e; `export_shell.go` pure, `export_shell_windows.go` native; the PowerShell lines were run once on a Windows machine on 2026-12-05, the cmd lines never).* Under `exportGOOS == "windows"` (a seam on
`runtime.GOOS`) `Y` writes a PowerShell or a cmd line, and the shell is deduced from the program that started DevDesk (`shellKind`: `shellPOSIX`, the zero value, so a message or a target built
without a shell keeps its old behavior; `shellPowerShell`, `shellCmd`, `shellUnknown`). `shellOfImage` reads the file name of the parent (`pwsh.exe`, `powershell.exe` give PowerShell, `cmd.exe` gives cmd, any
other name or none is unknown). The parent is read ONCE, at start-up, by an `init` of the Windows file into the variable `parentShell` (never in Update, Rule 110): a snapshot of the process list
(`CreateToolhelp32Snapshot`, names and numbers only, no data of any program), then the creation time of both processes (`OpenProcess` with `PROCESS_QUERY_LIMITED_INFORMATION`, `GetProcessTimes`) so that a parent that ended and
left its number to a newer process is not believed; anything that cannot be read (a dead parent, access denied, a failing snapshot) is unknown. `exportShell()` is POSIX whatever the parent
off Windows. The lines (pure, `shellLine`): PowerShell only `$env:KUBECONFIG = '<p>'` (an apostrophe in the path is written twice), PowerShell add `$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + '<p>'`
(PowerShell 5.1 has no `??`; an empty value is false, so it falls back as an unset one does), cmd only `set "KUBECONFIG=<p>"`, cmd add `if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;<p>") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;<p>")`
(cmd leaves `%X%` as it is when `X` is not defined, hence `if defined`). `windowsPathVerdict` judges the path with ONE list for both shells, because the shell is only a guess from the parent: a cmd line pasted into PowerShell would run `$(...)` inside its double quotes, and a PowerShell
line pasted into cmd would run what follows an `&` (the apostrophes do not protect anything in cmd), so each line must be safe in the other shell too. It refuses an empty or non-UTF-8 path; `% ^ ! " & | < > $`, the backtick and `;` (also the separator of the list on
Windows); a control, format, line or paragraph separator character; a space other than U+0020 (`Zs`), a `Other_Default_Ignorable_Code_Point`, the Hangul fillers U+115F, U+1160, U+3164 and U+FFA0, the variation selectors U+FE00 to U+FE0F and U+E0100 to U+E01EF
(characters that hide in a name); the typographic quotes U+2018 to U+201F (PowerShell reads them as quotes); a network or extended-length path (two leading separators of either kind: UNC, `\\?\`, `\\.\`); and anything that is not a drive letter, a colon and a separator.
A backslash, the drive letter, spaces, a straight apostrophe (doubled by the PowerShell lines, harmless in cmd), parentheses, accents and a short `PROGRA~1` name are never refused. The refusals are Warn, nothing is written, and none holds the path, the characters or the tool:
`Not copied: the kubeconfig path has a character unsafe in Windows shells` (one sentence for both shells, so it never suggests that one is more permissive), `Not copied: the kubeconfig path is a network or extended-length path`; a path that is not absolute, a home
that cannot be read and every POSIX refusal keep `The kubeconfig path cannot be copied safely`. `KubeconfigExportCopiedMsg` gained `Shell`, and the footer says `... — paste it in PowerShell`, `... in cmd` or `... in your terminal`. `kubeconfigPathOf` is `cluster.KubeconfigPath` as a variable so a test on another platform
can give the path a Windows machine would (the real one wants a home that is absolute for the machine running it).

*The choice of a shell.* `copyTarget` gained `shell` and `step`. With an unknown shell `openCopyChoice` opens a first choice, `stepShell`: the message `DevDesk cannot tell which shell you use.` / `Which one will you paste the line in?`, three
buttons `PowerShell` (focused, `Safe()`), `cmd`, `Cancel`, no default line and no refusal (a line for the wrong shell does nothing or fails silently: `set` in PowerShell creates a variable and leaves `KUBECONFIG` as it was). The header is
`enter` (`Continue`, `Cancel` on Cancel), `esc` `Cancel`, `←→` `Choose`. A pick records the shell, moves to `stepLine` and builds the usual choice for it, copying nothing (`handleShellPicked`); Cancel and `esc` copy and say
nothing at either step. Nothing is remembered: the next `Y` asks again. The usual choice keeps its buttons (Rule 101) and names the shell in its first sentence: `Copies a PowerShell line; paste it in your terminal. No file changes.` (or `cmd`), the
short form for a height that does not hold the long one `PowerShell line; paste it in your terminal. No file changes.`; the POSIX sentences are unchanged byte for byte. The help has the section `Pasting the line` (the four lines, what is
refused (one list for both shells), the limits: the shell is read from the program that started DevDesk; in cmd a double quote already in `KUBECONFIG` breaks the line and delayed expansion is not handled; the line applies to that terminal only), and the help check
tries its keys in the choice of a shell and in the usual choice for PowerShell (`windowsChoiceHelpStates`). Tests: the pure half runs everywhere (`export_shell_test.go`: the exact bytes of each line, the hostile paths refused for both shells and the legitimate ones accepted, `shellOfImage`;
`export_shell_view_test.go`: the choice, the pick, the footer, the width at 80x24 with a 20-cell name, the canary in `export_shell_help_test.go`), the seams are `useShell` and `useWindows`; `export_windows_test.go` (`//go:build windows`, never run
yet) runs each line in `powershell.exe`, `pwsh` when it is installed and `cmd.exe` with a profile folder whose name holds `'`, a space, `$`, `é`, `&` and parentheses, and reads the variable back through the test binary started as a helper, and runs
the parent reader under `cmd.exe`, PowerShell and the test binary. Not verified: that kubectl reads `%USERPROFILE%\.kube\config` (not `HOME`) as the default on Windows, and the `else` branch of the cmd line followed by `&`.

*The footer.* `handleExportCopied` says Info `Copied: adds 'dev' to KUBECONFIG — paste it in your terminal` or `Copied: only 'dev' in KUBECONFIG — paste it in
your terminal` (name through `components.Printable`, cut to 20 cells so the advice at the end survives an 80-column footer) or the Error `Could not reach
the clipboard — check logs`, the log line `ERROR [ui/clusters] copy kubeconfig export: <cause>` holding the cause alone, never the line or the home. The
router sends the message with `routeAnswer(command.ViewClusters, ...)` (`TestTheAnswerOfYReachesTheClustersViewOffScreen`); the choice itself needs
nothing from the router (a modal message reaches the view on screen only, and the view ignores it with no choice open). The canary test
`canary_kubeconfig_test.go` walks both lines and the choice with a kubeconfig whose client key holds the canary, and with a `~/.kube/config` that holds
it too, and asserts it is nowhere.

Known limit: `Y` acts on the `Origin` the list read and does no `stat` (nor `open`) of its own. A file removed since the last read, or a residue
`devdesk-<name>.yaml` left by another cluster of the same name, gives a path that does not point at this cluster: `Origin` is a display, never a proof.
`ctrl+r` reads the list again. A home whose path holds `:` or `\` makes `Y` refuse with the Warn above. A `$HOME` of the shell that differs from the home
of DevDesk (`sudo`, another user) changes the half the shell expands, as it changes what kubectl reads; the path of the cluster stays DevDesk's.

**Related changes.** `jobs.KindProvision` (last of `Kinds()`, verb `Creating`, `Cancellable()` true since OC-64, `Compensates()` true); `jobs.Item.RunningSince`; `jobs.Continuer`; `Name.JobTarget`/`JobDisplay`; `clustertest.Fake.HoldCreate`, `CreateCalls`
and `Requests` (copies); `secretenv` masks `PROXY` (a node created behind an authenticated proxy carries its credentials in `Config.Env`, shown by
the inspect of OC-13; `NO_PROXY` is masked too, on purpose; see `configuration.md`); the `Type` column of `:jobs` is 9 cells wide (`provision`) and its
help lists every type of `jobs.Kinds()`; the description of the MCP field `kind` does too. Tests: `internal/ui/clusters/create_*_test.go`
(`confirmedFor` builds the value in a `_test.go`; `useLane`, `useCreateContext`, `useHome`, `useNow`, `useRelistAfter`), `internal/app/cluster_create_routing_test.go`,
`internal/cluster/lane_test.go`.

## Creating a cluster: the form (OC-63a2, DEVDESK-880)

`N` opens the creation form in the viewport of `:clusters`. It **is** the confirmation (decision G1): it shows what the creation will do, and only its
button starts it. No modal follows. The machinery it starts is the one above; user-facing words are in `docs-site/docs/reference/clusters.md`.
Files: `internal/ui/clusters/create_form.go` (the model, the keys, the name), `create_form_render.go` (the body, the window), `create_checks.go`
(the checks), `internal/cluster/dedicated.go` (`ReadDedicatedFiles`).

**Opening (`openCreateForm`, Update, no I/O).** `N` is `m.createAvailability()`, the one computation of the header and of the handler (Rule 130). The
form lists `DefaultProfile(caps, tool)` first (generated, never saved, label `Default profile`), then the valid profiles of the context in file
order (`config.KubernetesConfig.Neutral()` is read once by `New(cfg)`; the number of invalid ones is `dropped`, said by a note under `Profile`). With
one profile the focus starts on `Name`, else on `Profile`. Opening acknowledges the failures (`failuresSeen`, below), clears the footer, numbers the
checks (`nextChecksSeq`, below) and returns the checks and the cursor blink in one `tea.Batch`.

**The checks run in a `Cmd` (Rule 110; G12).** `Profile.Warnings` reads the file system through the mount reader, so Update never calls it.
`profileChecksCmd(seq, variants, caps, facts)` copies every variant of every choice (`variantsOf`: per worker count 0..3 for an editable profile, else the profile's own, one per value of the Kubernetes field, flattened; `variantIndex` is the one reader of that order) and the facts (`formFacts.clone`), builds `caps.ProfileChecks(hostPathSensitivity)`, sets
`Checks.ProxyCredentials` and `Checks.ProxyLoopback` from `facts.proxy`, `Checks.PortHolder` from `portHolderOf` (below) and answers ONE `ProfileChecksMsg{Seq, Warnings}`, `Warnings[choice][variant]`, in the form's order, so moving `Workers` or `Kubernetes` reads nothing again. The mount reader is asked once per path (`readOnce`). `facts` is
`Model.formFacts()`, copied in Update, which reads no file and asks no engine: `proxy` is `readHostProxy(proxyForward())` (the seam on `netproxy.ContainerForward`; a pure reading of the snapshot in memory: `HasCredentials()` and `Loopback()`), `proxyPort` is `network.proxy_port` kept by `New(cfg)` (range-checked as an `int` before it becomes a `uint16`, 0 outside 1..65535: a value never wraps onto another port), and `clusters` are the host ports of the nodes of every listed cluster, taken from `m.table.Items()` (the list in memory: opening the form reads no list). The Cmd never reads the proxy seam, and the value of a proxy is never passed, only a boolean and the name and display form of a loopback proxy.

**The resources (OC-61b3, `create_ports.go`).** `formFacts` also carries `running` (the listed clusters whose state is `running`, every node running: a partial or stopped one does not count), `pending` and `memTotal` (`m.prereq.Host.MemTotal`, 0 when the prerequisites are not known), copied in Update by `Model.formFacts()` from the list in memory, `inFlight` and the registry copy: no engine is asked when the form opens, the memory is the one the last detection read. `pending` is the number of creations of other names queued or under way, `inFlight` united by name with the `provision` items of the registry copy, **whatever the context** (the cluster lives on the engine; a deletion is not a creation), a name once, and a name already listed as running is not counted twice. `profileChecksCmd` hands the three to `Checks`; `clone()` keeps them. `runningNodes` is the number of nodes of the clusters counted in `running`. The memory warning depends on the variant; the running-clusters one does not. The help ("Creating a cluster") says they are not a refusal. See D197 in `docs/backlog.md`.

**The ports of a profile (OC-61b2, `create_ports.go`).** The Cmd reads the table of this machine's sockets (`ports.Listeners`, the seam `listenersRead`) **once for every profile**, and only when at least one profile publishes a host port **and** `enginePortsLocal()` (`docker.EnginePortsAreLocal`, which reads `~/.docker/config.json`, hence a seam and the Cmd only) says the engine binds on this machine; under `portsReadTimeout` (5 s, the bound of the launch check) and given up at the deadline even by a reader that ignores its context. A read that fails or times out leaves `tableRead` false: the machine warns nothing, the proxy and the clusters still do, and the log says `checks: socket table` with the errno alone or the bound, never the error (it may hold a path). A remote engine skips the table but not the clusters. `portHolderOf(listen, facts, table, tableRead)` answers, in this order: **the proxy** (TCP on `127.0.0.1` at `proxyPort`), **a node of a listed cluster** (the first cluster of the list wins when two hold the port), **the machine** (the table); the address judged is the port's, else `caps.DefaultListenAddress`, else the loopback when the backend declared none or an invalid one; the protocol is lower-cased, TCP when unset; the overlap of addresses is `ports.InUse`'s, the rule of the launch form (a wildcard socket holds the port for every address it covers). Settled cases: a UDP or SCTP port is never the proxy's (it is TCP), SCTP is not in the table, and the ports of a node are those the last list read for it, whatever its state: a stopped node keeps its published ports (`nodeOf` reads `HostConfig`, OC-58 sections 2 and 4), so a stopped cluster still holds them and a restart would conflict. Limits: two creations started together (neither is listed yet) that publish the same host port are not told apart, since the Warn reads a snapshot; `proxyPort` is read once by `New(cfg)`, and the router builds the view again from the current configuration after a saved configuration (`rebuildViews`) and a context switch (`reinitializeViews`), which also closes an open form, so a changed `network.proxy_port` is read on the next opening and never in an open form. The seams are neutralised for the whole package by `init` in the tests, replaced by `useListeners` and `usePortsLocal`, and `SwapPortsSeamsForTest(read, local)` (it panics outside a test binary, as `SwapSettleWaitForTest` does) is for the router's `TestMain`: `ports.Listeners` panics in a test binary that reaches it unreplaced (DEVDESK-824). Held ports come after the facts of the host, port by port, a port's listen-address Warn before its holder's; the count on the button counts what is said. `handleChecks` drops an answer whose `Seq`
is not the open form's and one whose `Warnings` do not hold exactly one entry per variant of every choice (`covers`; an empty answer would show no warning for profiles nobody
checked). `Seq` comes from a **package** counter (`checksSeq`, `nextChecksSeq`, atomic, moved only in Update), not from the model: the router builds the
view again at a context switch, a saved configuration or a theme, and a counter that restarts at 0 in every `Model` would hand a late answer of the old
view the number of the new form's opening. **The router** carries `clusters.ProfileChecksMsg` with `routeAnswer(command.ViewClusters, msg)` (`internal/app/app.go`), on screen or
not, so an answer that arrives while the user is on another view reaches the view and the button does not stay on `Checking the profile...` for good.
Until the answer is in, the button is `disabled` and reads `Checking the profile...`, the body says so where the warnings go, and `enter` on it says
`reasonChecking` (`The profile is still being checked`) at level Warn.

**The stops.** `fieldProfile`, `fieldWorkers`, `fieldKubernetes`, `fieldRouting`, then `fieldHTTPPort` and `fieldHTTPSPort` (only with a routing: `move` skips them under `None`), `fieldName`, `fieldCreate`; `↑` and `↓` move with no wrap, `enter` moves on and creates from the button, `esc` closes
from any stop and creates nothing, `←` and `→` cycle the profile (Rule 132, `profileStep()` is the one availability read by the header and the handler:
greyed with one profile, and outside `Profile`; on `Name` the keys belong to the input).

**Workers (OC-91, D250).** `createForm.workers` is the profile's own count at opening and after every profile change. On `Workers`, `←` and `→`
cycle 0..`MaxFormWorkers` with no Cmd; `workersStep()` is the one availability read by the header (`←→ Change workers`) and the handler, greyed
with `reasonWorkersControlPlanes` or `reasonWorkersMany`, the value then dim with `(set by the profile)`. `effective()` =
`profile().WithWorkers(workers)` feeds the summary, the name limit and `confirm`; `currentWarnings` reads the variant of the count and says an
identical sentence once. With several nodes the `Time` line reads `longer with several nodes (not measured); ...`, and a `Stop, start` line is
added to the `Cluster` group when `caps.PowerRefusalFor(p.PowerShape())` is not `PowerFits` (`not available for several control planes; K offers Delete cluster`, else `not available for N nodes yet; K offers Delete cluster`). The help of `K` derives its sentence from `PowerMaxNodes` and `PowerMaxControlPlanes` (`powerLimitHelp`). `InEditMode()` is true while the form is open, so a letter, `?`,
`D`, `q` or `:` typed in `Name` is text and the router does not take it (Rule 135); the help is opened from the list, and says so. A paste goes to
`Name` only (Rule 111; newlines become spaces).

**Kubernetes (OC-97, D253).** Each `profileChoice` carries its `images []imageChoice{label, image, kubernetes}`, built by
`newCreateForm` with `imageChoicesOf(own, caps.KubernetesImagesFor(tool))`: `From profile` first when the profile names an image on
some node (never for the default profile, whose image is generated), then the versions, newest first; with neither, the one value
`Cluster tool default`. `createForm.image` indexes them, starts at 0 and is reset with the workers at a profile change
(`resetFields`). `effective()` = `profile().WithWorkers(workers).WithNodeImage(images[image].image)`, so at the start value of the
default profile it equals `DefaultProfile`, and a profile with no image on a tested tool is pinned to the newest version.
`←` and `→` run no Cmd. `kubernetesStep()` is the one availability read by the header (`←→ Change version`), the handler and the dim
note under the field; it greys in this order with `reasonKubernetesUnknownTool` (no version read), `reasonKubernetesUntested`,
`reasonKubernetesOne` (fewer than two values). Creation stays possible. The summary has a `Kubernetes` line, after `Nodes`,
only when the chosen value has no version number (`From profile`, `Cluster tool default`): `<version>, from the profile`
(`KubernetesOf`), else `from the profile`, else `msgToolChooses`. A version shown by the field is not repeated.

**Routing in the form (DEVDESK-1081, `create_routing.go`, `create_routing_bilan.go`).** `Routing` cycles `None` and the modes of
`caps.Routings`, `None` at opening and after every profile change (`resetFields`, which also restores the ports 8081 and 8443);
nothing is saved. `routingStep(delta)` judges the direction pressed, and `routingArrows()` (either direction) is the one availability read by the header (`←→ Change routing`), the handler and the dim note:
`reasonNoRouting` when the backend offers none, else `cluster.RoutingRefusal` of the next value. The ports are `textinput`s of 5
characters; anything that is not a port reads as 0, which the rules refuse. `createStep()` is the refusal of the profile, else the
first fault of `cluster.ValidateRouting`; a refused `enter` underlines the port fields (Rule 140). `confirm` freezes
`routing()`; `runCreationCmd` puts it in `Request.Routing` and gives the context `createTimeoutFor` (20 min with a routing, else 15).

The warnings of the routing are computed in Update and in render from memory (`routingWarnings`): the checks answer now carries the
socket table (`ProfileChecksMsg.Table`, `TableRead`), read also when only the backend offers a routing, so a port typed later is
judged with no other read. They follow the warnings of the variant. **The default HTTP port is 8081, not 8080**, which is
DevDesk's default `network.proxy_port`: the proxy warning is shown only for the configured proxy port.

The summary adds, only with a routing: the mode in `Cluster`, the images of the routing in `Images` (when a registry of the
profile serves `docker.io`, `(through registry docker.io of the profile)` once under the last one), `HTTP` and `HTTPS` in
`Ports on this machine` (`HTTPS` says `(needs a certificate you configure)`) and what the install adds to `Time`.

**The end of a routed creation.** `ClusterCreatedMsg.Routing` (the mode, `RoutingNone` for none) is set by `runCreationCmd`, and every sentence below names its `Label()` (a remembered failure reads it back from its detail). A `ClassRoutingFailed` error keeps its
fixed sentence in `:jobs`; a wait that expired with the cluster left in place reads `MsgTimeoutLeft` followed by `; <label>
was not installed`. `routingFooter` gives the footer and `failureLine` a shorter sentence, the name cut so the reason stays at 80
columns (`routingShortReasons` for the one that is too long). The list is read again and the cursor goes to the cluster.

**The name.** `proposeName` takes the first free name of the profile on screen (`cluster.FirstFreeName(profile.Name, m.nameTaken)`) while the user has not
edited it (`pristine`); it follows the profile, a list that arrives and a registry change. `nameTaken` is a listed cluster, a creation in flight in any
context (`nameInFlight` = `inFlight` + `beingCreated`) or a dedicated kubeconfig that is not a residue. `nameErrors` judges the value, one sentence in
this order and with no I/O: `cluster.ParseNewName`, `cluster.CheckNameLimit(backend, name, profile)`, a listed cluster (`NameTakenMessage`), a creation
under way (`NameBeingCreatedMessage`), then the file read at the last list: `DedicatedHeld` is `KubeconfigLeftMessage`, `DedicatedOther` is
`KubeconfigUnsafeMessage`. Rule 140: nothing is invalid before the first refused `Create`; after it `revalidate` runs after every change, the input
is underlined through `components.InvalidMarks` (only when the state changes: restyling an input resets the blink of its cursor) and the footer
says the error, derived.

**`ReadDedicatedFiles(home)`** (`internal/cluster/dedicated.go`) is what the list read adds (`listClustersCmd` calls it after a successful `List`, in
the `Cmd`; the seam is `readDedicated`): the entries of `<home>/.kube` named `devdesk-<name>.yaml` for a name `ParseName` accepts, judged by the `lstat` of
their directory entry, **never opened** (a FIFO does not block, an unreadable file is still judged; OC-66 criterion 4): `DedicatedResidue` (a regular
file of at most `ResidueMaxBytes` = 64, a creation replaces it), `DedicatedHeld` (a larger regular file, which may hold credentials), `DedicatedOther`
(anything that is not a regular file). At most 1 000 entries; a missing `~/.kube` is an empty map; a directory that cannot be read, or a relative home,
is an error. `~/.kube` itself is judged by its `Lstat` before anything opens it: only a directory, or a link that resolves to one, is opened; anything
else (a FIFO, a regular file) is an error at once and never an `Open`, which on a FIFO with no writer would block the one read of the list for ever.
The result is `ClustersListedMsg.Dedicated`; an error is logged (no footer, and **no path**: the line holds the fixed words `dedicated kubeconfigs` and the
errno alone, `errnoText`, since the text of a `*fs.PathError` holds the home of the user and their name) and leaves nil, and a failed list keeps the files of the last
good one. `ResidueMaxBytes` is shared with `internal/kind` (`residueMaxBytes = cluster.ResidueMaxBytes`).

**A refused Create and a skipped install.** A refused Create moves the focus to the first invalid field, and a port reason starts with `HTTP port:` or
`HTTPS port:` (not the sentence that names both). When the kubeconfig cannot be secured on a routed creation, `internal/kind` sets
`Error.RoutingSkipped`: the `:jobs` detail ends with `; <mode> was not installed` and the footer says it too.

**The body (`create_form_render.go`).** One list of painted lines: a blank line (Rule 131), `Profile` (`IconSelect`, `›`, the value, `(2 of 3)` in dim
with two or more), an optional note (invalid profiles), the other fields, `Name`, every value of the top fields at one column (`fieldLead`), a blank line,
`What will be created` (`SubTitleStyle`), the summary, a blank line, then, only while there is something to say, `Checking the profile...` or a `Warnings (n)` title under `theme.IconWarning` with one `theme.IconCircle` bullet per warning, followed by a blank line (with no warning there is neither, DEVDESK-1082), and the button.
`Create anyway` when there is at least one warning, `Create` otherwise. Once the checks are in, a greyed `Create` is followed by `createStep().Reason` as a dim note (`dimNote`), whatever field has the focus, in addition to the footer. The usable width is the frame less the two columns of border the router's viewport takes off (`usableWidth` = `max(width-2, 1)`): every line is painted on
it (Rule 115) and the content is at most `maxContentCells` = 100 wide within it (`contentWidth` = `min(usableWidth, 100)`).

**The summary (`create_summary.go`, DEVDESK-1094).** `summary()` returns `summaryGroup{title, entries, images}`: `Cluster` (`Nodes`,
`Kubernetes`, the routing mode, `Stop, start`), `Images`, `Ports on this machine` (`API server`, `HTTP`, `HTTPS`, `From profile`), `Files` (`Kubeconfig`,
`Mounts`, `Registries`), then an untitled group with `Cluster tool` and `Time`. Titles are `theme.DetailLabelStyle`, with no blank line between groups;
labels and chevrons are `theme.DimStyle`, values `textStyle()`, all values at one column (entries of a group at indent 4, the untitled ones at indent 2).
`From profile`, `Mounts` and `Registries` have one value per line, `none` for an empty list of ports or mounts (`Registries` is left out instead), and
`(read-only, every node)` once after the last registry. An image has no label (indent 4, one per distinct node image with `(N nodes)` when shared, then
the routing's), its note at indent 6; `splitImage(ref, suffix, room)` keeps one line when it fits, else cuts before `@sha256:` and loses no character.
A node image the tool chooses reads `node image chosen by the cluster tool`. Nothing is left out to make it shorter.

A value is **never shortened**: sentences wrap at word boundaries with `ansi.Wrap`, data (image, ports, mounts, kubeconfig,
tool line) are cut at the column with `ansi.Hardwrap`, both on the plain text before it is styled, so no escape sequence is cut and no character is lost.
There is no `theme.ShortPath` on the kubeconfig (it reduces middle segments, `~/.kube` would read `~/.k`). The warnings of the host (those with no `Field`: the proxy credentials, a proxy on the loopback, the clusters running, then the memory) are shown
first (a stable partition on `Field == ""`; no warning of a profile has an empty field, `TestEveryProfileWarningNamesItsField`), then those of the profile in `Profile.Warnings`' order. Everything the form says is drawn through `components.Printable`
(the profile name, the image, the host paths, the tool line, which `theme.FoldHome` folds). **The `Cluster tool` row shows the path the user's machine
reported: it is data and may contain the name of the tool; G10 covers the labels and sentences of DevDesk, not data.**

**The window (R4).** When the body is taller than the viewport, `windowAt(n, h, top)` shows `h` lines exactly: a hint **replaces** the first or last line
of the window, never adds one (`↑ Profile, Workers, Kubernetes, Routing and Name above`, with `ports` before `and Name` when a routing is chosen / `↑ More above`; `↓ 2 warnings and Create below` / `1 warning and Create below` /
`Create below` when there is no warning / `More below`, with `theme.IconArrowUp` and `theme.IconArrowDown`). Under three lines there is no hint. `followFocus` runs in
Update (after a key, a checks answer, a list, a resize), never in a render: the button puts the window at the bottom, or, when the reason under it is taller than that, as low as keeps the button in the window,
`Profile` and `Name` bring the window to the top when they fit. `pgup` and `pgdown` scroll by one window without moving the focus. `enter` on a button that
is out of the window only brings it back (`focusVisible`): a barrier is not crossed blind.

**The footer of the form (`formStatus`, derived, no timer).** After a timed message when there is one (`FooterMessage.View` always draws it first):
the error of the field (Rule 140), then `Checking the profile...` with the activity dot while the checks are out, then, with the focus on the button, an Info
`Create anyway — 2 warnings above`, `Create anyway — 1 warning above` or `Create`, else empty. `footerStatus()` is `formStatus()` while the
form is open and `status()` otherwise; `WantsBlink` and the footer render read that one function. The title is `Clusters › New cluster`, the shortcuts are
`←→ Change profile` (greyed by `profileStep`), `enter Confirm`, `esc Cancel`.

**The barrier (guard G11b).** `(*createForm).confirm(backend)` is the one non-test place that writes a `confirmedCreation`: `ParseNewName` of the typed
name, the backend the model was judged with, `profile.Clone()` of the profile on screen. `submitCreate` runs, in this order: `createAvailability()` again
(Rule 130), the checks are in, the refusal of the profile (`profileRefusal`), `validation.Submit(formErrors)` (the ports, then the name), `confirm`, then `m.form = nil` and `startCreation` (the machinery above, no change). The
guard is `TestAConfirmedCreationIsBuiltOnlyByTheCreateButton` (`internal/engineguard/cluster_create_form_guard_test.go`, helpers of G11a): a composite literal,
`new(confirmedCreation)` or a `var c confirmedCreation` in a function of non-test code fails with file, line and function, outside the one permanent
exception `(*createForm).confirm`. See `network.md`, "Guard G11b".

**After the creation: what the footer says (`jobs.go`).**

- `creationLine`: `Creating cluster 'dev' — 1m12s · runs in the background, see :jobs`; with others waiting, `Creating cluster 'dev' — 1m12s · 2 more waiting ·
  see :jobs`; nothing running, `Waiting to create cluster 'dev' — another cluster operation runs first · see :jobs` (with ` · 1 more waiting` before the hint). The
  duration always comes before the hint, so the cut of a narrow footer removes `see :jobs` and never the name or the time. The duration is read from the clock at
  each render (`now()`, a seam), and it **advances without a key**: while a run is unfinished the router keeps the 500 ms animation chain, even under
  `app.motion: static` (`cadence`: `running` wins), and each tick sends `jobs.FrameMsg` to the view on screen, which makes Bubble Tea render again. No timer
  in the view (the activity guard forbids `tea.Tick`). One exception: a terminal without focus under `app.when_unfocused: pause` has no chain, and the time
  catches up on return.
- `failureLine` (R18): the failure of `jobs.KindProvision` with the highest `Seq` that is of this context (`jobsContext`) and above `failuresSeen`, as
  `components.FailureEvent(...)` at Error, **derived, with no timer**. `failuresSeen` is the read acknowledgement: set in Update only, by the first
  `jobs.ChangedMsg` the view receives (`jobsFed`: a view born after a failure, for example rebuilt by `reinitializeViews`, does not repeat it), by opening the
  form and by a key outside the form **only when `status()` showed the failure** (`acknowledgeShownFailure`): one that the state of the engine, a notice at
  Error or the load of an empty table stood in front of was not read, so the key leaves it and it is said once nothing hides it. A failure is therefore said at the end of the creation (`handleCreated` still posts the timed Error), and again,
  when the timed one has expired or the user was on another view, until the next key. A success of the same name clears the failure in the registry
  (`record`: a `done` clears the key) and the line disappears. `status()` order: the load of an empty table, the engine, a notice at Error, **`failureLine`**,
  `creationLine`, the selected row, a notice at Info (Rule 128: an unread failure comes before a progress). Limit, accepted: a failure that happened in a context
  that was left is said again only if the view was not rebuilt in between (`:jobs` and the tab progress bar say it otherwise).
- A timeout that left the cluster says `MsgTimeoutLeft` (see "Error classes"): the sentence is born in `cluster.UserMessage`, so `Item.Detail` of `:jobs` and the
  footer say the same.

**`ClassKubeconfigLeft` and `Create`.** `prepareDedicated` refuses a dedicated kubeconfig larger than `ResidueMaxBytes` with `ClassKubeconfigLeft` (it was
`ClassNameTaken` in 59b3b), the tool not started and the file intact; a listed cluster of that name is still `ClassNameTaken`, read before the file is judged.

**Tests.** `internal/ui/clusters/create_form_*_test.go` (open, availability, submit, render, footer, window, help), `create_checks_test.go`, `create_failure_test.go`,
`create_jobs_test.go`, `dedicated_read_test.go`, `canary_create_test.go` (a proxy credential is announced and never reaches a surface: log, footer, files,
`Invocation.Args`), `internal/app/cluster_create_test.go` (the gesture through the router), `internal/cluster/dedicated_test.go`.
Helpers: `useSensitivity` (the mount reader), `useProxy` (the proxy forward, `newModel` sets an empty one), `useReadDedicated`, `confirmedFor`, `useTable` / `useListeners` / `usePortsLocal` (the socket table, OC-61b2; `create_ports_test.go`, `canary_create_ports_test.go`). No `t.Parallel`.

**Still to come in this area.** OC-63c (progress while it runs, after OC-76a). OC-64b (the measured verification of the compensation) is done: see "Cancelling a creation".

## Deleting a cluster: the machinery (OC-65a, DEVDESK-883)

OC-65 is split in two, like OC-63. **65a (this section) is the machinery**: the chain that deletes, the shared lane, the registry reading that
now covers deletions, the bilan and the guard. **65b is the gesture** (the modal that asks for the name again, `D`, the guard on the one place that
builds the confirmed value) is delivered by 65b, in the next section. With 65a alone `D` stayed greyed and nothing in the application built the
value a deletion is made of; the chain was tested by tests that build it themselves.

**One call site (guard G12a).** `Backend.Delete` is called in one place, `runDeletionCmd` (`internal/ui/clusters/delete_run.go`), on a
`confirmedDeletion{backend, name}`: a type of the package with unexported fields, so no other package (the router, the MCP server, a second view) can
make one. The static half is `TestAClusterIsDeletedFromOneCallSite` (`internal/engineguard/cluster_delete_guard_test.go`): any non-test
`X.Delete(a, b, c)` with three arguments where `X` is not an imported package must be in `deleteCallExceptions` (key = file + function, exact `Sites`,
a reason). The five permanent entries are `runDeletionCmd`, three functions of `clustertest/conformance.go` and `(*Forge).DeleteRepository` of
go-github. Its limits are in `network.md` ("Guard G12a"). No MCP tool deletes a cluster.

**The chain.** One deletion is four steps and only the first runs in `Update`:

1. `Model.startDeletion` (Update) refuses the zero name, a missing backend, a name being created (`inFlight` or `beingCreated`) and a name already
   being deleted (`deleting` or `beingDeleted`), each with a Warn and nothing registered. Otherwise it marks the name in `deleting`, creates the
   context of the queue and returns a `jobs.StartMsg` of a run `jobs.NewRun(KindDelete, ViewClusters, "", name, name.JobTarget())`
   (`cluster:<name>`, display `cluster '<name>'`): the item is **queued**. It does no I/O.
2. `waitForLaneToDeleteCmd` waits for the lane with `acquireLane(queue, operations)`. A wait that ends first (the run cancelled from `:jobs`, which can
   stop a run that has a queued item) answers `ClusterDeletedMsg{Err: context.Canceled}`, the registry's `skipped`, and nothing is launched.
3. `ClusterDeleteStartedMsg{deletion, context, release}` is a `jobs.Reporter` (the item is `running`, with no `Cancel`), a `jobs.Continuer` and a
   `jobs.Abandoner`, as for a creation: `routeWork` runs `Next()` whatever view is alive but only when `Apply` moved the run, else it calls `Abandon()`,
   which gives the lane back and deletes nothing. A view destroyed by a context switch never keeps the lane, and a deletion cancelled from `:jobs`
   while the message was on its way never runs. A zero value or a message with no `release` starts nothing; with no backend it gives the lane back.
4. `runDeletionCmd` calls `Backend.Delete(ctx, name, kubeconfig)` and gives the lane back in the same goroutine (`defer release()`), and a panic of
   the backend is recovered into a `ClassUnknown` failure (`recoverOperation`, `the deletion stopped unexpectedly`). The kubeconfig path is computed in
   the `Cmd` (`userHomeDir` + `cluster.KubeconfigPath`), never taken from a row or a modal; a home that cannot be found is a `ClassUnknown` failure.
   It reads copies and touches no model (Rule 110). The outcome is `ClusterDeletedMsg{Name, Context, Err}`.

**Not cancellable once started.** `deleteContext()` is independent of the context of the queue, so a `K` of `:jobs` on a `running` deletion cuts nothing
(`:jobs` greys it: `A delete cannot be stopped once it has started`, `jobs.KindDelete.Cancellable()` is false). It is bounded by `deleteTimeout`,
2 minutes: the deletions measured on the test VMs (2 vCPU, one node) took 3.0 to 4.0 s on Docker and 12.0 to 13.3 s on Podman, 18.8 s while a creation ran, so the limit is about 9 times the slowest
standalone one (`docs/measurements/2026-12-04-cluster-contract-durations.md`; a cluster with one worker took 1.7 to 13.5 s, `2026-12-26-cluster-workers.md`; more nodes were not measured). At the deadline the tool is
killed by its context (guard G6) and the error is a `ClassTimeout` whose operation is `OpDelete`: `(*Error).UserMessage` says `MsgDeleteTimeout`
(`Not fully deleted in time; delete it again`, which names no key because `:jobs` and the log read it too) instead of the sentence of a creation. The tool is idempotent, so deleting
the cluster again finishes the job.

**The lane is shared with the creation.** `internal/ui/clusters/lane.go` holds what both chains need: `acquireLane` (waits on the process-wide
`cluster.Lane` `operations`; a grant that raced the end of the context is given back and reported as the cancellation, with no release function) and
`recoverOperation` (the panic to a failed outcome, one cause per operation). A creation and a deletion therefore queue in arrival order, one cluster
operation at a time (`List` never takes the lane). `create_run.go` calls the same two helpers; its behaviour is unchanged.

**What the view reads from the registry.** The copy of `jobs.ChangedMsg` now serves both kinds (`jobs.go`):

- `clusterKinds` is `provision` and `delete`. A `delete` run is also what `:ws`, the file browser and the forge explorer start, so the kind is not
  enough: only a target that starts with `cluster:` (`isClusterTarget`) is about a cluster; the others have absolute or forge paths as targets.
- `pendingOperations` lists the unfinished creations and deletions of a cluster whatever the context (the cluster lives on the engine);
  `beingCreated(name)` and `beingDeleted(name)` ask it. `refreshActivity` and `rowQuery` give a row the activity of either kind.
- `operationLine` replaces `creationLine` (`Creating cluster 'dev' — 1m12s`, `Deleting cluster 'dev' — 4s`, `Waiting to create cluster 'dev' — another
  cluster operation runs first`, `Waiting to delete cluster 'dev' — …`): the operation of the current context that runs, else the first that waits,
  then ` · N more waiting` counting both kinds. The elapsed time counts from `Item.RunningSince`, so it follows the router's animation frame and the view
  holds no timer. A name goes through `components.Printable` and is cut at `maxNameCells`.
- `unreadFailure` and `failureLine` say again the latest unread failure of either kind, of this context, on a cluster target.
- `status()` order is unchanged: the load of an empty table, the engine, a notice at Error, `failureLine`, `operationLine`, the selected row, a notice
  at Info. The sections above that still say `creationLine` describe 63a1 and 63a2 as delivered.

**The bilan (`handleDeleted`).** The name leaves `deleting` whatever the outcome. A cancellation says nothing (`:jobs` shows it `skipped`). A
deletion of another context says nothing and reads nothing (`msg.Context != jobsContext`). Otherwise:

- success: Info `Deleted cluster 'dev'`, through `FooterMessage.Succeeded("Deleted cluster", components.ItemCluster, name)`; `ItemCluster` is the noun
  `cluster` / `clusters`, and the line keeps the protection of a success line against the list refresh and a Warn or an Error already shown;
- failure: Error `Failed to delete cluster 'dev' — <fixed sentence of the class>` (`components.FailureEvent(KindDelete, JobDisplay, cluster.UserMessage(err))`),
  and the cause in the log, `ERROR [ui/clusters] delete <name>: <cluster.LogText(err)>`, never on screen.

In both cases the list is read **again at once** (`startList()`): a failed deletion may leave a half-deleted cluster, and the list shows it as it is.
A deletion that timed out (`cluster.ClassOf(err) == ClassTimeout`, the class decides, not the wrapped error) is read again 30 s later too (`relistLaterCmd`, `relistAfter`): the engine may still be removing nodes when the tool was stopped; no other failure schedules a delayed read. **A cluster the tool does not know is a success**: the backend returns
nil (the tool exits 0) and the view says `Deleted cluster 'dev'`, because the final state is the one asked for and the view cannot tell "deleted" from
"already gone"; the list read confirms it. A successful `KindDelete` on `cluster:<name>` also forgets the failure memory of that target in that context
(`Registry.Forget`, exact match: `cluster:dev-2` is untouched), so an old creation failure of `dev` is not said again after `dev` is deleted.

**Availability.** `cluster.DeleteAvailability(p *Prerequisites, engineDown string) Availability` (`internal/cluster/prerequisites.go`) is the part of
`D` that does not depend on the row, with the order and the contract of `CreateAvailability`: what blocks (`p.Reason()`), the engine sentence passed in
word for word, then `ReasonDeleteNotOffered` (`Deleting a cluster is not available yet`) when the backend does not declare `OpDelete`; `nil` means
available. The view reads it through `deleteAvailability` since 65b.

**The fake.** `clustertest.Fake` gained `HoldDelete chan struct{}` (`Delete` records the call, then waits for a receive or for its context, like
`HoldCreate`), `DeleteCalls()` (every call, refused and cancelled ones included) and `DeleteStarted()` (a buffered channel of the names, filled after the
call is recorded). `Delete` still refuses the zero name and a kubeconfig that is not the dedicated one, and removes the cluster from its list on success.

**Out of scope here.** The modal that asks for the name again, the `D` key and its availability on a row, the frozen target, the guard on the one
constructor of `confirmedDeletion` (65b, done: next section); stopping a started creation and the compensating delete it needs (OC-64a1, done: "Cancelling a creation", its own entry in
`deleteCallExceptions`); a deletion of several clusters (never offered); the outcome of `~/.kube/config` (never read or changed by DevDesk).

Tests: `internal/ui/clusters/delete_run_test.go` (the chain; `confirmedDeletionFor` builds the value in a `_test.go`, `useDeleteContext`, `useLane`,
`HoldDelete`), `delete_jobs_test.go` (the lines, the activity, the bilan, the failure memory), `lane_test.go`, `internal/app/cluster_delete_routing_test.go`,
`internal/jobs/cluster_delete_forget_test.go`, `internal/ui/jobsview/cluster_delete_test.go`, `internal/cluster/delete_availability_test.go`,
`errors_delete_test.go`, `clustertest/fake_delete_test.go`, `internal/engineguard/cluster_delete_guard_test.go`.

## Deleting a cluster: the gesture (OC-65b, DEVDESK-883)

65b is what makes `D` delete. The only way into the chain of 65a is now the answer of a confirmation that asks for the name again; there is no other
constructor of `confirmedDeletion` outside the tests (guard G12b, `network.md`), no MCP tool and no multiple deletion.

**`D` (`availability.go`, Rule 130).** ONE computation, `deleteAvailability`, read by the header (`GetShortcuts`), by the key (`openDeleteModal`) and, through
`deleteAvailabilityFor(ref)`, by the confirmation on the target it froze. The reasons, in order: inside a cluster (`Go back to the list of clusters first`), no row
(`No cluster selected`), a name that does not pass the rule (`DevDesk cannot delete a cluster with this name`), `cluster.DeleteAvailability(prereq, engine sentence)`
(what blocks, the engine, `ReasonDeleteNotOffered`), no answer of the router with a backend (`The cluster tool is still being detected`), a creation of the same name queued or running in any
context (`This cluster is still being created — wait for the creation to end`), then its deletion (`This cluster is already being deleted`). It does **not** grey for an
origin `other` or unknown (a cluster DevDesk did not create may be deleted after the confirmation; not knowing is not a no), a stopped or `partial` cluster (it is offered like a
complete one), another cluster's operation (the lane makes the deletion wait), a read in flight or an unread failure. A refusal says its reason at Warn and opens nothing.

**The target is frozen** when the modal opens (`deleteTarget{ref, origin, nodes, kubeconfig, generation, state, stopsHere, stoppable}`): a list that arrives, a cursor that moves or a row that disappears change nothing of what
is deleted. The name typed is compared with `ref.String()` byte for byte (no trim, no case fold) and the answer is taken only while the confirmation is open: `handleDeleteConfirmed`
drops a `TypedConfirmModalYesMsg` with no confirmation open, from another opening, with an empty `Typed` or with another name than the frozen one (the confirmation stays open in the last two cases). Each opening takes a number from `deleteGeneration`, a counter of the **package** (never 0, moved only in Update by `nextDeleteGeneration`, like `checksSeq`: a view the router builds again restarts nothing), the modal carries it (`SetGeneration`) and its Yes repeats it, so a Yes in flight from a confirmation that was cancelled cannot answer one opened afterwards on a cluster of the same name; it then
closes the modal, **reads the availability again on the frozen target** (R7: a creation of the same name that started meanwhile, prerequisites that now block, a backend that went away,
a deletion queued by another view say their reason at Warn, close the modal and start nothing: this is judged **first**, since prerequisites that block empty the rows and the reason must be theirs), then **compares the frozen target with the row of the same name in the last list in memory** (`stillListedAs`): a row that is gone, an origin that is not the frozen one or another number of nodes means the name no longer proves it is the same cluster (one deleted and created again, or another created under the name by someone else), and the view says `Cluster 'dev' changed — open the deletion again` at Warn (name through `components.Printable`), closes the modal and builds no `confirmedDeletion`; `D` then opens a new confirmation that says what the cluster is now. Only an unchanged row goes on to `startDeletion(confirmedDeletion{backend, ref})`. It posts no timed message: the footer
says `Deleting cluster 'dev' — 4s ...` (derived, `operationLine`) as soon as the router admitted the run. The Yes and No messages are not routed by `routeAnswer`: a Yes that reaches another view
deletes nothing, and it is `Model.Update`, with the modal open, that handles them.

**The confirmation** is `components.TypedConfirmModal` (`ui-components.md`), placed by `renderDeleteModal` in the zone the router gives the view (`usableWidth` x `m.height`, `SetSize` at the opening
and at every `tea.WindowSizeMsg`; `lipgloss.Place` with the background style). While it is open it has the keyboard (`InEditMode()` is true, every letter is text, `ctrl+r` reads nothing, a paste goes to the
field), the footer is two lines (`GetFooterHeight` 2, `RenderFooter` the blank line and the message, no breadcrumb and no filter bar; the router lays the view out again when the footer height changes) and the header is
`enter` (Continue, greyed until the name matches / Delete / Cancel by the focus), `esc` Cancel, `←→` Choose (greyed in the field): the same three keys at every stop, `↑↓` not listed (Rule 138). Its text, in
reading order (`deleteConfirm`, a pure function of the target): the title `Delete cluster 'dev'?` (the one carrier of the name, folded, never cut), what is destroyed (`Its 3 nodes, the workloads they run and their data are
destroyed.`, `Its node, ...`, `The workloads it runs and their data are destroyed.` for 0), for an origin `other` `This cluster was not created by DevDesk — check that it is yours.`, for an origin the list could not read (the dash) `DevDesk could not tell who created this cluster — check that it is yours.` (a paragraph of its own, in the same position, `msgOriginUnknown`; a cluster DevDesk created says nothing more), what is true about stopping (`stopParagraph`: the sentence `Stopping a cluster is not available yet: deleting it is the only way to free its resources.` word for word while the backend cannot stop,
`To keep it and free its resources, cancel and stop it with K instead.` or `DevDesk cannot stop it: deleting it is the only way to free its resources.` once it can, nothing for a stopped cluster; see "The gesture" of OC-70, below), then the kubeconfigs: `~/.kube/devdesk-dev.yaml is deleted too. ~/.kube/config is not changed.` for DevDesk,
`~/.kube/devdesk-dev.yaml, if any, is deleted too. ...` when the origin is unknown, `Its kubeconfig, if any, is deleted too. ...` when the home cannot be read, and for `other` `~/.kube/config is not changed: any entry of this cluster in it stays.`
The two first have a short form (`Its kubeconfig is deleted too. ...`) the reduction uses at step 3. The path shown is computed when the modal opens from `userHomeDir()` and `cluster.KubeconfigPath`, folded under `~` with `theme.FoldHomeAt(home, path)` against **that same home** (not `theme.FoldHome`, which reads the environment's: with a seam or a home that differs the path would stay whole or fold to something else),
for display only (R8): `runDeletionCmd` computes its own again. The field is `Cluster name`, the buttons `Delete` and `Cancel`, the notes `Press enter to delete the cluster — this cannot be undone` and `Nothing will be deleted`.
No text names the cluster tool (G10, plus the run-time `TestNoTextOfTheDeletionNamesTheTool`).

**Entering the view again closes it.** The palette works from a focused field, so a confirmation can be open when the user goes elsewhere; the router keeps the view and calls its `Init` again on the way back. `Init` cannot change the model, so it returns, with the request for the prerequisites, a private message (`viewEnteredMsg`) that the router hands to the view on screen like any message, and `handleViewEntered` closes the confirmation and its frozen target: the view is entered afresh and `D` opens a new one, empty. No footer message, nothing started.

**Height at 80x24.** The router gives the view 78 x 12 (24 less the header, the title line, the bottom border and a two-line footer); the modal gives up height in the five steps of `ui-components.md` and the
six reference cases (DevDesk, `-` and `other` with a name of 3 or 49 characters) fit without hiding a paragraph (at step 2, except `-` with a name of 49 characters, whose extra origin paragraph takes the `Short` texts and drops the blank line before the field, step 4), so the origin sentence and the criterion 1 sentence are always whole there and the buttons are in the frame. Below 80x24, or for an `other` cluster
whose name is longer than 54 characters (DevDesk creates 49 at most), step 5 can hide the last paragraphs behind `N lines hidden — enlarge the terminal to read them`; the title, the field, the state line and the buttons are never hidden.

**Timeout.** A deletion that hit its 2-minute deadline says `cluster.MsgDeleteTimeout` (`Not fully deleted in time; delete it again`: no key named, since `:jobs` and the log read it too) and is read again at once and 30 s
later (`relistLaterCmd`): `D` stays available on the `partial` row that is left, and the tool is idempotent, so deleting again finishes it.

**Known limits.** A cluster of the same name, the same origin and the same number of nodes as the one the confirmation described cannot be told apart from it by what the list holds (`stillListedAs`): it is deleted under that confirmation. The read 30 s after a deletion that timed out (`relistLaterCmd`) is lost when another view is on screen when it fires, as the one after a creation is: the next entry reads. `msgDeleteActionNote` (`Press enter to delete the cluster — this cannot be undone`, 55 cells plus the mark) is cut at the width of the line under about 65 columns (the state line is `ansi.Truncate`d, never wrapped); the title, the field and the buttons are never cut. A cluster the tool does not know (deleted meanwhile) is a success (R12); deleting an `other` cluster creates `~/.kube` (0700) when it is missing, because `Delete` always passes the dedicated path (R17);
on a rootful engine shared by several users the tool lists the clusters of all of them, and an `other` cluster may belong to someone else: DevDesk cannot know (`Origin` is a display, never a proof), the modal says it was not
created by DevDesk and asks for the name; the confirmation does not read `~/.kube/config`, so it cannot say whether an entry of the cluster is in it. Between the story and what is delivered (for the product owner): the focus starts in the
field, not on a Cancel button (criterion 1, "default Cancel": nothing deletes without the exact name, `esc` cancels from every stop and the first `down` of a wrong name lands on Cancel); criterion 6 reads
`... — check that it is yours.` after the sentence of the story; criterion 7's full sentence is said for `other` only (DevDesk merges nothing, D201: `~/.kube/config` is never touched, and the user page says what a `KUBECONFIG` list that names the deleted file becomes).

Tests: `internal/ui/clusters/delete_availability_test.go`, `delete_modal_test.go`, `delete_flow_test.go`, `canary_delete_test.go`, `delete_help_test.go`, `internal/app/cluster_delete_modal_test.go`,
`internal/ui/components/typed_confirm_modal_test.go`, `internal/engineguard/cluster_delete_confirm_guard_test.go`.

## Cancelling a creation (OC-64a1, OC-64a2 and OC-64b, DEVDESK-882)

`K` in `:jobs` on a running `provision` kills the tool and deletes what it made. The story is cut in three pull requests: **64a1** (cancel and
compensate, seen from `:jobs`), **64a2** (what `:clusters` says: the status line while it stops, the bilans, the sentences about what is left, a cluster
that came back; section "What `:clusters` says" below) and **64b** (a measured probe of what the engine leaves, `docs/measurements/2026-12-03-cluster-cancel.md`, and the
verification under the lane that follows it: section "The verification (OC-64b)" below).

**The flow.** `K` is pressed in `:jobs`; there is **no confirmation**, so the effect is said at that instant: Info `Cancelling — removing anything it made: cluster 'dev'` (`jobsview.stopNotice`; only for a kind that `Compensates()` whose item is `running`; the fact
comes first and the name last, because the footer cuts the END of a line wider than the screen: the name goes through `components.Printable` and is cut
with an ellipsis to what is left of 78 cells after the fact, so the fact is never cut at 80 columns; a `queued` creation says nothing, it is stopped before the
tool starts). The router's `Registry.Cancel` stamps `Run.CancelledAt()` (the registry's clock, first call only) and cuts the context of the queue.
`waitForLaneCmd` gave the running transition the cancel of a context derived from that queue (`ClusterCreateStartedMsg.queue`, `.cancel`; the
transition's `Cancel` is that function), and `Create` runs in `createContext(queue)`: the cut reaches the tool, which `internal/kind` kills through
`exec.CommandContext` (guard G6 unchanged: nothing is killed by hand). `Create` then answers `*cluster.InterruptedError` when the `create` invocation had
started (`outcome.Started`, read from `cmd.Process != nil` after `Run`, kept even when `Run` returns the error of the ended context), and the bare
`context.Canceled` when the context ended before the tool was launched.

**When to compensate (D5).** In `runCreationCmd`, in the goroutine that ran `Create` and **before** `release()` (no other operation can start between
the cut and the clean-up): when `cluster.Interrupted(err)`, or when `Create` returned nil while the queue was already cancelled (E6: the cluster is
complete, the user asked to stop; `Err` becomes `context.Canceled`). **Never** for a deadline (a slow cluster is not a broken one, E10), a classified
failure, or a bare cancellation (E3: nothing was made, and a `Delete` could remove the dedicated kubeconfig of a cluster of that name that lives on the
other engine). `compensateCreation(c, kubeconfig)` (`internal/ui/clusters/compensate.go`) is **one** `Backend.Delete(ctx, name, kubeconfig)` under
`deleteContext()` (2 min, independent of the queue: a second `K`, greyed anyway, cuts nothing), on the path `runCreationCmd` computed, a panic recovered
into a `ClassUnknown` failure (`panicFailure`, shared with `recoverOperation`), and, since 64b, a verification that the name is gone (next section: at most
two `Delete`, from ONE call site). It builds no `confirmedDeletion` (G12b unchanged) and has its own entry in
guard G12a. The journal says `ERROR [ui/clusters] cancel dev: compensation: <cluster.LogText(err)>` or `INFO [ui/clusters] cancel dev: compensated`,
never a path.

**The outcome.** `ClusterCreatedMsg` gained `Started` (Create was called: the item was running), `Undone` (a compensation ran) and `UndoErr` (how it
ended). `Transition()`: a compensation that failed is `ItemFailed` with `Detail = cluster.MsgCancelLeftover` (`May be partially deleted; delete it from
:clusters`, which names no key because `:jobs` and the log read it too); any other cancellation is `ItemSkipped` (`CancelledDetail`); the rest is as before.
`handleCreated` of a view of the same context reads the list at once and again after `cluster.NodesMayAppearWithin` (`relistLaterCmd`) as soon as `Undone`,
and says what 64a2 describes below (`handleCompensated`, `leftover.go`).

**The verification (OC-64b).** The probe of 2026-12-03 showed that, on Docker, a `delete` that exits 0 does not prove the cluster is gone: when the tool is
killed before its node container exists (up to about 4 s after it started), the `delete` finds nothing (0.02 to 0.05 s, exit 0) and the node appears 0.4 to
3.8 s **after** it, created by the engine client the dead tool left behind (an orphan `run`, alive up to 5.2 s, 10 of 10 trials; the node's volume comes with it and
a second `delete` removes both). From 5 s on the first `delete` finds the node. Rootless Podman showed no late node (0 of 31, not proof it cannot happen: the
sampler resolved about 1 s). A cancelled creation never leaves the dedicated kubeconfig (absent at every cut, 59 trials), so there is no residue to remove. So
`compensateCreation` does, under the lane and in the same goroutine as `Create`, on `deleteContext()` and with ONE call site of `Backend.Delete` (guard G12a
unchanged, `Sites: 1`): `Delete`; **one** wait, `settleWait(ctx, compensationSettle)` (10 s: 2.6 times the observed 3.8 s, about twice the client's 5.2 s, a margin
on a loaded host and not a bound); `List`; a name not listed is the clean bill (ONE `Delete` in all); a name still listed with an attempt left gets a second `Delete`
(`compensationAttempts` = 2, the same dedicated path, the home directory not asked again) and a second `List`, with no second wait. A name still listed after the
last attempt is a `ClassUnknown` failure whose log text says `nodes appeared after the compensation`. A wait or a read that fails, expires or panics is a failure
whose log text says `could not verify the compensation` and carries the redacted reason, never a clean bill. Neither phrase is in `Error()` or
`UserMessage()` (G10, and a cause stays in the log). `Undone` keeps its meaning of 64a1 (a compensation ran): a verification that fails is `Undone` with an
`UndoErr`, so the run reads `cancelled, partial` with `cluster.MsgCancelLeftover` and the sentences of 64a2 apply unchanged; the clean bill is `Undone` with no
`UndoErr` and now means the name was not listed after the settle. Nothing is verified (no wait, no read) when the first `Delete` failed (its error is returned as it
is), on a deadline, a clean failure of `Create`, a cancellation before the tool or while the creation waited for the lane, or a creation that succeeded and was not cancelled (a `Create` that succeeded with the queue already cancelled, E6, is compensated and verified like an interruption). The wait
keeps the lane 10 s more per cancelled creation, so the `Cancelling the creation of cluster 'dev'` line of `:clusters` and the `stopping` state of `:jobs` last that
much longer; every text still says what is true. `settleWait` is a seam (`SwapSettleWaitForTest`, which panics outside a test binary): the `TestMain` of
`internal/ui/clusters` and of `internal/app` neutralise it so no test waits. `clustertest.Fake.ReappearAfterDelete` (the first N successful `Delete` are each
followed by the name listed again with one stopped control-plane node, listed or not before) models the late node. Not covered: the late node on Docker N-1 and
Podman rootful (not measured), a busier engine than the probe's (the client's life grows with the load), a kill in the middle of `kubeadm init`, a node created
after the second `Delete` (two attempts, then `cancelled, partial`; the read at `NodesMayAppearWithin` is the net). A gap the probe leaves in the code, noted and
not changed here: `cluster.NodesMayAppearWithin` (30 s) is longer than the observed 3.8 s (after the verification it is a safety net, no more).
Tests: `internal/ui/clusters/compensate_verify_test.go`, `internal/cluster/clustertest/fake_reappear_test.go`, `internal/app/cluster_cancel_verify_test.go`.

**What `:jobs` says (`internal/jobs`, `internal/ui/jobsview`, `components.DescribeRun`).**
- `Kind.Cancellable()` is true for `provision` (D7: the line says `provision  yes ... compensating delete ... (OC-64)`), `Kind.Compensates()` is true for
  `provision` only (a walk over `Kinds()` keeps every kind answering).
- `Registry.CancelItem` on a run with **one** target is `Cancel(id)` (D7: stopping the only target is stopping the run, so the run reads `cancelled`
  instead of `done` with a skipped item); with several targets it is unchanged.
- `Run.Stoppable()` and `Run.ItemStoppable()` are false once the run was asked to stop (D8): `K` is greyed with `This run is already stopping`
  (`reasonRunStopping`, runs and targets levels, before the kind's refusal; a settled run still says `This run has already finished`).
- The `State` cell reads `stopping` for an unsettled run that was asked to stop (every kind) and `cancelled, partial` for `Run.Leftover()` (cancelled, a
  kind that compensates, an item `failed`); `RunState`, the sort (`Less` compares `State()`) and `Summarize` are unchanged. `/stopping` and `/partial`
  find them. The column is `SizingContent` (10 to 18 cells) and is measured again (`runTable.Remeasure()`) when a partial row appears or goes. Colour:
  the Failed indicator's where it reaches 4.5:1 on the table background and on the selected row, the text colour where it does not
  (`runStateCellStyle`); the words carry the meaning, never the colour.
- The footer sentence of a stopping run is `Provision of dev is stopping` and of a leftover `Provision of dev was cancelled — May be partially deleted; delete
  it from :clusters` (`DescribeRun`; `DescribeRunItem` says the same for the failed target of such a run). They read the run's label, like the other sentences
  of `DescribeRun`.
- The help of `:jobs` says a creation can be stopped, what follows, and what `cancelled, partial` means.

**What `:clusters` says (OC-64a2, `internal/ui/clusters/{jobs,leftover,availability}.go`).** There is no gesture to cancel in this view: it says what is happening and
what is left, every sentence derived (no timer) from the registry copy, the list in memory and the one availability of `D` (Rule 130). The user is in
`:jobs` when they press `K`, so each sentence puts the name and the main fact first: the footer cuts the END of a line at 80 columns.
- **While it stops.** `operationLine` reads the run's `Cancelled()` and `CancelledAt()`: `Cancelling the creation of cluster 'dev' — 6s · removing anything
  it made`, with the activity dot, the time counted from the key (not from the start of the creation), then ` · N more waiting` when other operations wait, and
  no `see :jobs` hint (nothing is left to do there). Only a creation that RUNS says it: a queued one that was stopped never ran. `D` on that name is greyed
  with `reasonBeingCancelled` (`This cluster's creation is being cancelled — wait for it to end`), tested before `reasonBeingCreated` in
  `deleteAvailabilityFor`, so the header, the key, the confirmation's re-check (R7) and `startDeletion` all say it, whatever the context.
- **When it ended clean.** `handleCreated`: a stop that began (`Started`) and left nothing says Info `Cancelled the creation of cluster 'dev'` (E3, E4, E5, E6);
  E1 (it never ran) says nothing. A compensation that worked also arms `awaitingReturn[name]` (see below). A creation that finished before the key was
  processed (E7) says Info `Cluster 'dev' was created before the cancellation arrived — D deletes it` instead of `is ready`, when the LATEST creation run of that
  name in the context was asked to stop (`latestRunCancelled`: an older cancelled run of the same name does not count); `… — delete it once D is available`
  when `D` is greyed for that cluster. The outcome can reach the view BEFORE the registry's broadcast that ends the run, so the availability is read on a copy
  of the model whose registry copy holds no creation of that name (`withoutCreationsOf`): the answer is the one `D` will have once the registry has caught up,
  whatever the order of the two messages. These two bilans are ordinary Info messages (3 s), unlike the derived lines below.
- **When the clean-up failed (criterion 3).** No timed message. `failureLine` replaces the generic failure (`Failed to provision … — May be partially deleted;
  …`) with `leftoverSentence(name)`, derived at every render for the failure the registry remembers (`Kind == provision`, `Detail == cluster.MsgCancelLeftover`),
  in this order: V2 the kubeconfig is not safe (`leftoverClass[name]` kept from the outcome, or the file the list read is `DedicatedOther`) →
  `cluster.KubeconfigUnsafeMessage(name)`; V4 `D` is greyed for that cluster (`deleteAvailabilityFor`) → `Cluster 'dev' may be partially deleted — delete it
  once D is available`; V1 a row of that name is listed → `Cluster 'dev' may be partially deleted — press D to finish` (the sentence of the criterion,
  said only when `D` is lit, so it never promises a greyed key); V3 no row yet → `… — press ctrl+r, then D on it` (the key is `keymap.Refresh`). The engine's
  state is in front of it in `status()` and a key does not read what was not shown (`acknowledgeShownFailure`), so it comes back when the engine answers. The
  cursor goes onto the row once the list comes back (`selectAfterList`). A successful `D` forgets the failure (`Registry.Forget`) and `leftoverClass[name]`.
  The variant can change once while a read is in flight (V3, then V1): the sentence is true of the list on screen.
- **When it came back.** After a clean compensation `handleRelist` gives the delayed read (30 s) its number (`awaitingReturn[name] = listSeq`; 0 until that read starts) and the first read that WORKED
  from that one on looks (`noteReturns`, before `setRows`: `seq != 0 && msg.Seq >= seq`, so a delayed read that another read replaced before it answered, or one that
  failed, loses nothing: the return is said at the first successful read after it): a name it lists is `cameBack[name]`, the cursor goes onto it, and `cameBackLine` (in `status()`
  after `failureLine`, before `operationLine`) says Warn `Cluster 'dev' came back after the cancellation — press D to delete it`, or `… — delete it once D is
  available` when `D` is greyed, or V2. A name that read does not list is forgotten, and so is the entry of any read that listed it (said once). A read that failed
  purges nothing; a verdict that blocks (`handlePrerequisites`) empties `awaitingReturn`. The immediate read, a `ctrl+r` before the delayed read starts, the delayed
  read of a failed creation and a view rebuilt in between look for nothing. One key reads each line only if it was the one on screen (`handleKeyMsg` takes ONE
  `status()` before anything changes and passes its text to `acknowledgeShownFailure` and `acknowledgeShownReturn`): a failure in front of a return takes the first key,
  the return the next. The line goes with its row and with a successful `D`.
  This is the minimal part of B2; 64b's verification under the lane makes it rarer.
- **Limits.** `leftoverClass`, `awaitingReturn` and `cameBack` live in the view: a context switch rebuilds it and the memory is lost (E11, nothing is said). `Origin`
  and homonyms: `D` acts on the name, whoever made the cluster (the confirmation of 65b says so). `leftoverClass[name]` is also dropped when a read that worked no longer lists a cluster
  the previous list held (`forgetGoneLeftovers`); a name never listed keeps it. Names in the new sentences go through `components.Printable` and are cut (`shownName`).
- **Help.** `Creating a cluster` says `A creation in progress is stopped from :jobs. What it had made is deleted; this view says how it ended and, if something
  is left, how to finish.` and cites no `K` (not bound here, Rule 114, `help_keys_test.go`).
Tests: `internal/ui/clusters/cancel_{status,bilan,leftover,cameback,help}_test.go` with `cancel_view_helpers_test.go` (`cancelledRegistry`, `cancelledCreation`, `received`).

**MCP.** `jobs_cancel` refuses a run of a kind that compensates with a `running` item (`job 12 is a cluster creation that has started: it cannot be
stopped from here — stop it from the :jobs view in DevDesk`; the registry is untouched, nothing is cut) and accepts a `queued` one; its description says
both (`mcp.md`).

**The truth table, in short.** E1 `K` while queued: the queue is cut, nothing runs, nothing is compensated. E2 the lane was granted but the started message
not yet applied: `Abandon()` gives the lane back. E3 running, before the `create` invocation: bare cancellation, no compensation. E4 the tool was running:
killed, `Interrupted`, compensated. E5 the tool ended with 0 as the context ended: `Run` returns the error of the context, so it is
E4; but a tool that **exited by itself with a failure** is read as that failure (`Run` answers its exit code with a nil error, and `start` reads it before the end of
the context **for a creation only**: a list, a detection or a deletion whose tool failed as the context ended keeps the bare cancellation or `ClassTimeout`, which
their callers read), never as an interruption, so the compensation never deletes the cluster of whoever made the name just before (a second DevDesk, say). E6 `Create`
returned nil with the queue cancelled: compensated, `Err` is `context.Canceled`. E7 the cancellation was pressed before the result was read: the `Cmd` had already
built a success, so the cluster is kept and the run reads `cancelled` with a `done` item (the user deletes it with `D`). E10 a deadline: never compensated. E12 a dedicated kubeconfig that is not safe:
`Delete` refuses (`ClassKubeconfigUnsafe`), the run reads `cancelled, partial`.

**Limits, written down.** E7 (above). E8: a tool killed during `Preparing nodes` while an engine child is still running may let the `Delete` pass before the
container exists (measured, on Docker, section "The verification"); the verification under the lane of 64b deletes again after the settle, and the list is read
again at once and 30 s later. E11: a context switch rebuilds the views, the
`Cmd` goes on and its outcome reaches the registry through `routeWork`; a view of another context shows nothing. E13: a cluster of the same name created
outside DevDesk between the `get clusters` of `Create` and its `create`, with `K` pressed at that moment, is deleted by the compensation (a window of a few
seconds). **Same-name conflict (E13, restated).** If another actor (a second DevDesk or the tool's own CLI) creates a cluster of the same name between the read of the list
and the launch of the tool, and the user cancels before the tool has noticed the conflict (before it printed that the nodes already exist), the tool is killed and
the compensation deletes that cluster and its dedicated kubeconfig: a kill does not tell whether the tool had seen the conflict. Once the tool has failed by itself
the conflict is read as such and nothing is deleted. The window is a few seconds and DevDesk cannot close it; since 64b it also includes the 10 s wait and the interval up to the second read: a cluster of the same name
created by another actor during them is deleted by the second `Delete`, with the dedicated kubeconfig of that homonym (the same path `~/.kube/devdesk-<name>.yaml`).
Quitting DevDesk during the verification interrupts it (the `Cmd` dies with the process): a late node would be neither detected nor deleted, and the next
read of the list (`ctrl+r`) shows it, `D` deletes it. A node left by the kill after the compensation
(an orphan the engine brings up late) is looked for since 64b ("The verification"), for two attempts. Others: the engine can change during a compensation (`app.container_engine` saved while it runs): the `Delete` runs on the backend and engine it was built with, and
the next list is read on the new engine; the lane (`cluster.Lane`) is per process, so two DevDesk instances do not wait for each other and a compensation of one can
race an operation of the other; between the moment the lane is granted and the moment the item is `running` (queued to running, E2) a `K` abandons the run and
nothing is compensated, which is right because nothing was made; nodes may appear after the compensation (the engine finishes a node the tool had begun), which
the verification of 64b catches in the 10 s that follow the first `delete`, and the read 30 s later shows otherwise (and says, "When it came back"). A failure of the
compensation is not retried (the verification retries a `delete` that worked, never one that failed): it is `cancelled, partial`, and the manual procedure is `D` on the cluster in `:clusters` (`ctrl+r` first
when it is not listed), documented in the user page.

Tests: `internal/jobs/cancel_stopping_test.go`, `internal/cluster/interrupted_test.go`, `clustertest/fake_interrupt_test.go`,
`internal/kind/{runner_started,create_cancel}_test.go` (the helper process of G6 for the kill), `internal/ui/clusters/create_cancel{,_helpers}_test.go`
(`beginCreation`, `spyBackend`, a held `Create` and `Delete`), `internal/ui/jobsview/cancel_view_test.go`,
`internal/ui/components/job_activity_stopping_test.go`, `internal/app/cluster_cancel_test.go`, `internal/mcp/jobs_cancel_creation_test.go`.

## Decisions to remember

- **`jobs.Kind`.** OC-63a1 added a kind `provision` (verb `Creating`), non-cancellable at first; OC-64a1 made it cancellable with the
  compensating delete (`Kind.Compensates()`) and updated the D7 table. A cluster deletion keeps `KindDelete`. Not done in OC-59a. The `:jobs` column that was
  titled `Kind` is titled `Type` since OC-62b (a homonym of the tool's name once a cluster has jobs), and `internal/ui/jobsview` is in guard
  G10; the identifier `jobs.Kind`, the constant `runColumnKind` and the wire name `kind` of the MCP tools did not change.
- **One cluster operation at a time** is not enforced by the jobs registry: it is the process-wide lane (`cluster.Lane`, OC-63a1), held by `operations` of the Clusters view.
- **A second backend** is a package, one line in `main.go` and one name in `Backends()`. The strict name rule becomes the strictest of
  the linked backends: changing it can invalidate existing profiles.
- **`logredact`.** The redaction of a tool's line (`logredact.Line`, `logredact.URLs`) was extracted from `internal/docker` so that
  `docker.UnavailableError` and `cluster.Error` redact the same way; `docker` keeps its unexported `redactCause` as a thin wrapper.

## The cluster tool backend (`internal/kind`, OC-59b, DEVDESK-970)

`internal/kind` is the only package that names the tool, and it is outside the perimeter of G10 on purpose: it holds data (the binary
name, the `io.x-k8s.kind.*` labels, the provider variable). Nothing it returns names the tool: every error is a `*cluster.Error`, a
`*cluster.NameError`, a `*cluster.ProfileError`, `cluster.ErrKubeconfigPath`, `cluster.ErrInvalidEngine` or a bare `context.Canceled`
(`assertNeutral` in its tests is the run-time net), and the tool's words reach a log through `LogText()` only. OC-59b is delivered in three
PRs along the operations `Capabilities().Operations` declares: **59b1** `detect` and `list`, **59b2** `delete`, **59b3** `create`, itself split in two:
**59b3a** (OC-59b3a) delivered the pieces a creation needs and tests them alone (the ancestors of `~/.kube`, the fourth state of the dedicated file, `secureCreated`, the name limit, the native configuration, the argv, the proxy Warn, the final sentences) and **59b3b** (OC-59b3b, "`Create`" below) assembles `Create` and declares `create`.

- **The runner** (`runner.go`) is the one file that starts the tool (guard G2: `exec.CommandContext(ctx, toolBinary, ...)` with
  `toolBinary = "kind"`, found on PATH: no download, no checksum). `LookPath` and `Run` begin with `engineguard.Check` (G1), so a test
  reaches them through `fakecli.Install(t, ..., "kind")`. A cancel kills the process through `exec.CommandContext` and nothing else
  (guard G6, see `network.md`): `Cmd.Cancel` is never assigned and `WaitDelay` is 5 s, so a grandchild that keeps a pipe does not hold
  `Run` after the kill. The child gets exactly the environment it is handed (a nil one becomes empty, never the whole environment of
  DevDesk). Memory is bounded: stdout 1 MiB, stderr its first 64 KiB and its last 64 KiB joined by one line that says how much was left
  out (the cause of a kubeadm failure is at the end). A non-zero exit is not an error of `Run`: the code is in the `outcome`.
  The seam `commandContext` is `func(ctx, _ string, args ...string) *exec.Cmd` that still spells the `exec.CommandContext` site G2 and
  G6 read; a test replaces it to start a helper process in place of the tool.
  **Descendants on Windows (OC-87f, DEVDESK-985).** `exec.CommandContext` ends the tool and nothing it started: the measurement
  `docs/measurements/2026-12-02-cluster-windows.md` saw the `docker run` of the node outlive the end of the tool. So `Run` starts the
  tool through `startInJob` (`runner_windows.go`; `runner_other.go` is `cmd.Start()` and nothing else): suspended
  (`CREATE_SUSPENDED|CREATE_NO_WINDOW`, so the tool and its children get a hidden console of their own and never touch DevDesk's),
  placed in a job object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` (no breakaway, so every descendant is born in it), then its one
  thread resumed. `context.AfterFunc` on the caller's context calls `closeJob` (`TerminateJobObject`, then `CloseHandle`), `Run` calls it
  again after `Wait`, so a child left behind by a normal exit (a `docker logs -f`) does not live on either, and if DevDesk dies the last
  handle closes with it. Access is minimal: `PROCESS_SET_QUOTA|PROCESS_TERMINATE` on the tool's process, `THREAD_SUSPEND_RESUME` on its
  thread, both closed on every path; no file is opened (guard N-W1 reads the file). A failure of any step is a `*jobError` (the step and the
  Win32 code, nothing else, `ClassUnknown` through `start`) and fails closed: the tool was never resumed, so `Run` ends it through the
  context of the command (still the one mechanism), waits for it, and answers `Started == false`, which a creation reads as "nothing
  ran, nothing to compensate". **Why a code and not `Exited()`:** on Windows `ProcessState.Exited()` is true for every ended process, so
  the old test "a process the context killed was signalled" read a cancelled tool as a tool that exited 1 and the cancellation test
  failed on the runner. The job object ends its processes with `killedExitCode` (`0xDE5C0DE`; `-1` outside Windows, the code of a
  signalled process) and `Run` reads that, never the 1 Go's own kill leaves: that 1 is what a tool such as kind exits with on its own,
  and a name taken by somebody else must never be mistaken for a cancellation (OC-64a1). The code counts only when DevDesk itself cut
  the job: the cancellation records it (`jobObject.cutByContext`, before the termination, under the lock) and `exitedOnItsOwn` (pure,
  `runner_exit.go`) reads it, so a tool that exits with that value by itself, with no cancellation, keeps its code. If the
  termination itself fails (`terminateFailed`), the tree still dies, by the closing of the handle (`KILL_ON_JOB_CLOSE`) or by Go's own
  kill, with another code; that is read as cut by the context all the same, so the compensation of a cancelled creation is not skipped. The
  price: a tool that fails by itself in the very instant a cancellation lands, when the termination also failed, is read as cut. To keep Go's kill from winning the race, the
  command is built (`commandScope`) with a context the caller's cancellation does not reach: the job is ended first, then that
  context is cancelled and `exec.CommandContext` finds the process gone. Limits, written: the job does not stop work already given to the
  engine (measured: it goes on; OC-64b's verification stays the answer), a tool that exits by itself with exactly `0xDE5C0DE` in the
  instant the cut lands is read as cut (and without a cut it keeps its code), only the first thread of the process is resumed (a process
  created suspended has one, so no step fails after the tool began to run), a failed `TerminateJobObject` or `CloseHandle` is not reported (closing the handle kills anyway), `internal/docker`'s own
  runner has no job object (a cancelled `docker info` may leave its plugins a moment; OC-76a), and none of it has run on a Windows
  machine: `runner_windows_test.go` (`TestCancelEndsTheGrandchildOnWindows`, `TestAGrandchildDoesNotOutliveANormalExit`,
  `TestCloseJobEndsTheProcessAndIsIdempotent`, `TestAFailedJobPlacementStartsNothing`) is native and runs in the job `Test (Windows)`
  first. Windows is in the platforms of the backend since OC-87h.
- **The environment of the tool** (`env.go`, `childEnviron`): the provider variable `KIND_EXPERIMENTAL_PROVIDER` is **always** set to the
  engine DevDesk resolved, Docker included (what the tool picks alone with both engines installed is not measured), whatever the user's
  environment held; `KUBECONFIG` is dropped, so no file but `--kubeconfig` can be read or written; **every inherited variable whose name
  starts with the exact prefix `KIND_` is dropped** (OC-59b2: `KIND_CLUSTER_NAME` names the cluster a command without `--name` acts on,
  `KIND_EXPERIMENTAL_DOCKER_NETWORK` and `KIND_EXPERIMENTAL_PODMAN_NETWORK` pick the network a node joins; an entry with no `=` is a name
  too, and the provider is then written once, last, by DevDesk; `KIND`, `KINDLE`, `kind_x` and `XKIND_` are other names and stay);
  where `envGOOS` (a seam, `runtime.GOOS`) is `windows` names are read without regard to case (OC-87f, DEVDESK-985): `KUBECONFIG` and `kind_x` go
  too, and once the proxy is added the entries of one name are merged, the last one winning and the order kept (`lastOfEachName`; `HTTPS_PROXY`
  and `https_proxy` are one entry there), while an entry with no name (`=C:=C:\x`) stays and is never merged; `KIND`, `KINDLE` and `XKIND_` still stay.
  Linux and macOS keep the exact rule;
  the proxy of the user goes through
  `netproxy.ContainerForward().Environ` (both casings, `NO_PROXY` as written: the tool completes it for the node itself, OC-58 section 4).
  A value never enters argv (S9). Known limit: the tool copies the proxy values into the environment of the node it creates, and if it
  passes them in the argv of its own `docker run`, they are visible in the process table of the host for the length of the call; DevDesk
  does not control that argv.
- **`Open`** does no I/O (it is called from `Update`): `Engine` must be `docker` or `podman` (`ErrInvalidEngine`), and `Configured` must
  be empty, `auto`, the name of the engine, or a path whose file name is exactly that engine (any case, with or without `.exe`);
  anything else (`nerdctl`, a wrapper, the other engine) is `ClassEngineNotSupported`. **Before every call**, in the `Cmd`,
  `preflight` checks that `engine.Current()` is still the engine the backend was opened for (else `ClassUnknown`, log `engine changed
  since the backend was opened`, nothing started) and that an engine configured by a path is **the very file** the tool finds on PATH under
  the engine's name (`checkSameEngine`, `os.SameFile`): the tool starts the engine by name, so otherwise DevDesk and the tool would talk
  to two engines (`ClassEngineNotSupported`, the reason in the log; a tool that cannot find the engine at all is the same refusal).
- **`Detect`** looks the tool up on PATH (absolute path; `ClassToolNotFound` otherwise), runs `version` once and reads the first
  `v?MAJOR.MINOR.PATCH` of stdout not preceded by a letter or a digit (`go1.25.1` is not a version), normalized `0.33.0`. A version it
  cannot read is `Tool{Path, ""}` and no error: a tool that is not tested, never a refusal. The output of `version` is **not measured**.
- **`List`** costs one process of the tool and two engine calls whatever the number of clusters, the engine first: the nodes through
  `docker.ListLabeledContainers` (see `network.md`), then `get clusters`. The clusters are the **union** of the names the tool lists and the
  values of the label `io.x-k8s.kind.cluster`, nodes grouped by the exact value of the label (so `p` and `p-2` never mix), clusters and
  nodes sorted by name, a name with no node `Nodes == nil` (`partial`), `Ref` the `ParseName` of the name or the zero `Name` for a name
  the rules refuse (the cluster is listed, its actions are greyed). A node runs only when `State.Status` is `running` (a paused node
  reads `Running` true under Podman), its role is read from `io.x-k8s.kind.role` (only `control-plane` is measured, `worker` and
  `external-load-balancer` are the tool's own words), and its host ports are those of `HostConfig.PortBindings`, which a stopped node
  keeps. An engine that cannot be asked is `ClassEngineUnavailable` carrying the sentence of the engine layer (OC-24), and the tool is
  not started; a cut `get clusters` is `ClassUnknown`, never a half-read list.
- **A failure of the tool** is `ClassUnknown`; the cause is the line that decided: the first `ERROR:` line of stderr, else its last
  non-empty line, the two-line Podman preamble left out, passed through the redaction of the proxy credentials and then `logredact.Line`
  (which replaces the identifier of a URL by `***@` and keeps its host and path: it does not reduce a URL to scheme and host). The class
  of a failure is **never** read from a text nobody measured; the classification of `create` (port taken, kubeadm timeout) arrives
  with 59b3, on measured texts only.
- **Labels and capabilities.** `NodeLabelKeys()` is the two labels; `OwnsContainer` answers the value of the cluster label when it is
  not empty. `Capabilities`: Linux, WSL2 and (OC-87h) Windows with Docker only (`PlatformEngines`); `Operations` `[detect list create delete stop start]` (OC-70 added the last two; OC-95: `PowerMaxNodes` 4, `PowerMaxControlPlanes` 1, `PowerRoles` control plane and worker); `TestedVersions` `0.33.0` and `0.32.0` (a test holds them
  equal to `KIND_N_VERSION` and `KIND_N1_VERSION` of `tools/engine-vms/versions.env`); `DefaultImage` `docker.io/kindest/node`,
  `DefaultImagePinned` false (that the tool pins it by digest is not measured: a Warn too many, never one too few); `NodeImages` (the first entry of `KubernetesImages`, OC-97) the two
  digests of `versions.env` (OC-60b, see "The default profile"); a `Stopper` since OC-70 (see "Stopping and starting a cluster").
- **The measured texts** are a dated Go table, `internal/kind/measured_test.go`, not `.cli` fixtures: the format of a recorded fixture
  names a tool `docker` or `podman` and a recorder `synthetic` or `contract`, so a hand-written one for the cluster tool would break
  `recorded-by` and count towards `minVersionedFixtures`; OC-68 extends the format and records real ones. A text is added to the table
  **only if it was measured**, with the section of `docs/measurements/2026-11-30-cluster-kind.md` that holds it (a test checks the
  anchors against the measurement), and `TestMeasuredTextsLeakNothing` runs the `internal/fixtureleak` detectors over it. What the
  measurement does not hold (the output of `version`, an empty `get clusters`, the filter `label=<key>` without a value, `--wait`) is
  written as a hypothesis where it is used.

### `Delete` and the dedicated kubeconfig (OC-59b2)

`Delete(ctx, name, kubeconfig)` does these things in this order, and nothing else is started (no engine call, no `get clusters`: the tool
is idempotent, measurement section 3 and 5, and DevDesk asks it every time): (1) a context that ended is answered first
(`endedError`); (2) the input is validated (`cluster.CheckKubeconfig`: the zero name, any file but `<home>/.kube/devdesk-<name>.yaml`,
`ErrKubeconfigPath`, not classified; then `checkDedicatedPath`: the path must be **exactly** `cluster.KubeconfigPath(os.UserHomeDir(), name)`,
recomputed, so another directory called `.kube` or the same home written through a link is refused with `ErrKubeconfigPath`, and an empty or
relative home is refused the same way, before any input or output), and `~/.kube` is **not** created for input that is refused; (3) `preflight` (the engine in use,
an engine configured by a path); (4) `prepareKubeDir` and `inspectDedicated`, which refuse with `ClassKubeconfigUnsafe` **before the tool
starts**; (5) the tool, `delete cluster --name <n> --kubeconfig <path>` (`deleteArgv`, `argv.go`, the one function that spells the verb:
G3 and G4, see `network.md`); (6) after an exit 0, `removeDedicated`. A cluster the tool does not know is exit 0 and so a success, a second
`Delete` too, and no file is created. After a failure of the tool, a cancel or a deadline the file is not touched (the tool may not have
run to its end); a cancel kills the process through the context only (G6) and `Delete` does not compensate.

The files (`kubeconfig.go`, `kubeconfig_unix.go`, `kubeconfig_other.go`) judge with **`Lstat`**: a link is a state,
not a door to another file. The one exception is deliberate: when `~/.kube` itself is a link, `os.Stat` reads its target, which is judged as a
directory (a link to a file or to nothing is refused); the dedicated file is never read through `Stat`.

- `prepareKubeDir`: **every parent of `~/.kube` is judged too** (OC-59b3a, `checkAncestors`, the `StrictModes` rule of OpenSSH on the **resolved** path; it holds whether `~/.kube` is a link or not, and so for `Delete` as for a creation). The home is resolved with `filepath.EvalSymlinks` and judged with its own parents **first, whatever `~/.kube` is** (missing, a directory or a link: `$HOME` is the first parent, and a home another uid can write in could rename the link as well as the directory); a missing `~/.kube` is then created; an existing one is resolved and, when it is a link, what it reaches is judged too (the target, then its parents). From the parent of that path up to `/`, each `Lstat`ed: a link is refused (it appeared after the resolution), an owner that is neither root nor the user (or that cannot be read, `ownedByUserOrRoot`) is refused, and a parent that others can write in (`othersCanWrite`, the same rule as for the directory) is refused **unless it carries the sticky bit**, so `/tmp` stays an acceptable parent and a loose `/home` does not. A path that cannot be resolved (a dangling link, a home that does not exist) is `ClassKubeconfigUnsafe` too. Nothing is created, changed or started on a refusal; the reason (`a parent of the kubeconfig directory can be changed by another user`...) is in `LogText()` only. This is visible for `Delete`, which shipped without it: a home under a directory of a service uid, or under one others can write in with no sticky bit, is now refused (accepted, lot 5 point 5.3). A missing `~/.kube` is created `0700` whatever the umask (`createPrivateDir`: `Mkdir`, then the directory is opened
  `O_DIRECTORY|O_NOFOLLOW`, checked to be a directory of the user and given `0700` by `Fchmod` on the descriptor: **no mode is ever
  changed through a path**, `TestTheFileLayerChangesNoModeThroughAPath`; the tool would create it `0755`, measurement section 5, while the
  directory holds kubeconfigs); an existing one is **left exactly as it is** (no chmod, its other files untouched) when it is a directory of
  the current user or a link that resolves to one (`~/.kube` into dotfiles is common; the link is kept, nothing is written through it) **and
  no one else can write in it** (`othersCanWrite`): a write bit for others refuses it, the sticky bit does not excuse it (it excuses a writable *parent*, never `~/.kube`), and a write bit
  for the group refuses it unless the group is the user's own: the primary group (`os.Getgid()`) **and** private (`groupIsPrivate`, a seam: its name is the name of the user, the convention of Debian, Ubuntu and Fedora; a group that cannot be read counts as foreign, and so does a shared primary group such as `users`).
  `0700`, `0750`, `0755`, and `0770`/`0775` of a private primary group are accepted. The rule is the same for `$HOME` and the parents. A regular file, a link to a file
  or to nothing, a directory of another user or one others can write in is `ClassKubeconfigUnsafe`, never replaced.
- `inspectDedicated`: `fileAbsent`; `fileResidue` (a regular file of the user, mode exactly `0600`, one name, **at most `residueMaxBytes` = 64 bytes**: what the tool leaves, 28 bytes measured); `fileCredentials` (the same, **larger**: a kubeconfig that holds a cluster carries a certificate in base64 and is over 1 KiB, so the size tells it from the residue **without reading the file**, OC-66 criterion 4; the kubeconfig of a cluster of the same name on the other engine, or of one deleted outside DevDesk. `Delete` treats it like the residue; a creation (59b3b) refuses it as a name taken and never replaces it); `fileUnsafe`
  for anything else (a link, even to a perfect file, a directory, a pipe, another mode, another owner, an owner that cannot be read, a file
  with more than one name: a hard link to `~/.kube/config` would be rewritten by the tool through the dedicated name), as a
  state with a nil error. A file system that cannot be read is an error, `ClassUnknown`. `Delete` turns `fileUnsafe` into
  `ClassKubeconfigUnsafe` with the name and the operation, the tool not started, the target untouched: the tool rewrites a file in place
  and would write through a link.
- `removeDedicated`: after an exit 0, a **regular file** at the dedicated path is removed whatever it holds (the 28-byte
  `apiVersion: v1` / `kind: Config` file the tool keeps after the last delete, mode `0600`, is what is expected); an absent one is a
  success; a link is neither followed nor removed and a directory is not removed (`ClassKubeconfigUnsafe`, the target intact). Only the
  dedicated file of this cluster goes: `~/.kube/config` and the other `devdesk-*.yaml` are never touched.
- The owner and the group are read through the seams `ownerOf` and `groupOf` (`Stat_t.Uid` and `Gid` on unix) and compared with `os.Getuid()`
  and `os.Getgid()`; a test replaces the seams because a foreign owner or group cannot be made without root. The link count is read from
  `Stat_t.Nlink` behind `linkCount` in `kubeconfig_unix.go`. On a platform with no owner to read (`kubeconfig_other.go`, `fileChecksSupported` false: the
  backend is not declared there) every file operation answers `ClassUnknown` and `Delete` never starts the tool.
- `secureCreated(path)` (OC-59b3a, run after a creation the tool reported as done): the file is opened `O_RDONLY|O_NOFOLLOW|O_NONBLOCK` (a link is refused, a named pipe does not block the open), judged **on the descriptor** (a regular file of the user with one name) and, when its mode is not exactly `0600`, changed with `Fchmod` on that descriptor, never through the path. An absent file is `ClassUnknown` (log `no kubeconfig after a creation the tool reported as done`: "not private to you" would be false); anything that is not a private regular file of the user is `ClassKubeconfigUnsafe` and nothing is changed. On a platform with no owner to read it answers `ClassUnknown`.
- Errors of this layer are `*cluster.Error` with no operation and no name; `Delete` sets both (`withOperation`). The reason is in the log
  (`LogText`), never a path in a sentence.

The model and the window that stays open. No other uid can write in the directory (a directory others can write in is refused), so no one
else can swap the dedicated file or its directory; and no mode is changed through a path. What is accepted (D29) is the **same uid** replacing
the file between the judgement and the tool, or between the tool and the removal. The tool is not given a link it could be told about, and the
removal re-reads the type by `Lstat` and unlinks a name (`os.Remove`), so a link planted there is not followed and costs a residue file at
worst. An `Unlinkat` on a held directory descriptor would close the window; it was not retained, for the platform-specific code it needs. When
a link appears between the tool and `removeDedicated`, the cluster is **already deleted** when the `ClassKubeconfigUnsafe` error comes out: the
view reads the list again, and a second `Delete` refuses upstream (the file is still a link) until the user removes the link.

### The dedicated kubeconfig on Windows (OC-87c, DEVDESK-983)

Windows has no mode and no uid: the file layer judges the **access list** instead. The judge is pure (`internal/kind/acl_judge.go`, untagged,
tested from SDDL strings on every platform), the reader is thin (`internal/kind/kubeconfig_windows.go`, tag `windows`, installed as `nativeFiles`
by an `init`, consulted by `prepareKubeDir`, `inspectDedicated` and `removeDedicated` before the unix rules). It was cross-compiled and linted
(`GOOS=windows go vet`, `golangci-lint`), then run once on one native Windows machine with Docker Desktop on 2026-12-05
(`docs/measurements/2026-12-05-cluster-windows-native.md`): the first creation was refused by `judgeHome` before the tool started (the profile belongs to SYSTEM and carries a non-inheritable entry for an AppContainer capability SID, a case the judge did not allow yet; `judgeHome` and DEVDESK-983 are that fix), the second one created the cluster. Read this section as "validated once on one machine", not as "Windows is supported everywhere": one machine, versions not recorded, no domain account, no redirected profile, no antivirus, no Windows containers mode.

- **Facts by handle, never by path.** `openObject` is the one open: READ_CONTROL and FILE_READ_ATTRIBUTES to judge (`accessJudge`, `accessHold`),
  DELETE added to remove (`accessRemove`), WRITE_DAC for the protection of the created file (`accessSecure`, OC-87d), `FILE_FLAG_OPEN_REPARSE_POINT` always, backup
  semantics for a directory only, OPEN_EXISTING. `readFacts` reads the type, the attributes, the link count, the size, the volume flags
  (FILE_PERSISTENT_ACLS), the final path, the owner and the DACL. A DACL that is absent or present with no list is NULL (everyone), a present empty one grants nobody.
  The content is never read; the size alone tells the 28-byte residue from a kubeconfig that holds credentials.
- **Who is trusted** (`newTrust`, from the SID of the user alone, so the same file is judged the same way elevated or not): owners are the
  user and BUILTIN\Administrators; entries may name the user, SYSTEM and Administrators; the profile may also be owned by SYSTEM (`HomeOwners`), the parents
  by SYSTEM or NT SERVICE\TrustedInstaller (`Ancestors`). SYSTEM never owns the user's file or `~\.kube`, and a process that runs as SYSTEM is refused
  (`reasonSystemAccount`). **Administrators can read the key.**
- **The file** (`judgeDedicated`): a disk file with exactly one name, not a reparse point, on a volume that keeps ACLs and is not a network share,
  an owner in the trusted owners, a DACL that exists, no entry of a type the judge cannot read (even inherit-only), and no allow entry that applies
  (not inherit-only) for a principal that is not trusted, whatever its mask. A deny entry never refuses. The measured DACL the tool leaves (three
  principals, FullControl, inherited, not protected) passes: a protected DACL is not required to judge, only after the creation (`judgeSecuredFile`, below).
- **`~\.kube` and the profile** (`judgeKubeDir`, `judgeHome`, one function `judgeDir`): the same, plus every inheritable entry (inherit-only included) names a trusted principal
  or CREATOR OWNER. A file the tool writes inherits them before anything protects it. CREATOR OWNER is admitted ONLY because no principal that is not trusted can
  create there; CREATOR GROUP and OWNER RIGHTS are refused.
- **What the profile admits that `~\.kube` does not (DEVDESK-983).** The first creation run on a real Windows 11 machine (a local account, Docker Desktop) was refused
  with `the object belongs to a principal that is not trusted`: the stock profile `C:\Users\<name>` is owned by **SYSTEM** (the User Profile Service, which runs
  as SYSTEM, creates it) and carries an entry that is **not inheritable** for an AppContainer capability SID (`S-1-15-3-...`) with SYNCHRONIZE and FILE_TRAVERSE
  alone (`0x100020`). The measured chain is in `acl_judge_profile_test.go`: `C:\` owned by TrustedInstaller, `C:\Users` owned by SYSTEM, the profile owned by SYSTEM,
  `~\.kube` owned by the user with three inherited entries; it passes as a whole. `judgeHome` now takes the owners `HomeOwners` (the user, Administrators, SYSTEM;
  TrustedInstaller stays a parent's owner) and lets an entry that applies to the profile alone grant a principal that is not trusted `profileToleratedRights`
  (SYNCHRONIZE, FILE_TRAVERSE, FILE_READ_ATTRIBUTES once the generic bits are mapped) and nothing more. Still refused on the profile: another owner (Users,
  Everyone, TrustedInstaller, another account, a capability, an owner not read); an applicable entry for a principal that is not trusted that holds anything else
  (FILE_LIST_DIRECTORY and READ_CONTROL included, a possible false refusal, written down; and every right that writes, adds a file or a folder, deletes, changes
  the DACL or the owner, MAXIMUM_ALLOWED, GENERIC_WRITE, GENERIC_ALL); any inheritable entry for a principal that is not trusted, whatever it grants. `~\.kube`,
  the file and `judgeSecuredFile` are unchanged: owner the user or Administrators, no entry for a principal that is not trusted. **Why this does not lower the
  protection:** SYSTEM is already trusted and holds full control of the profile, so owning it (the implicit READ_CONTROL and WRITE_DAC) gives it nothing and gives
  nobody else anything; the tolerated rights do not let anyone create `.kube` (FILE_ADD_SUBDIRECTORY) or a file, delete or rename `.kube` (FILE_DELETE_CHILD on the
  profile, DELETE on `.kube`, which `judgeKubeDir` refuses to anyone untrusted), change the DACL or the owner of the profile, or list it; traverse is granted to every
  user anyway by the privilege to bypass traverse checking; and the key is read through `~\.kube` and the file, whose own judges did not move. A tolerated entry
  is not inheritable, so nothing created in the profile receives it.
- **The parents up to the root of the volume** (`judgeAncestor`, `ancestorPaths`): owner in the trusted owners or TrustedInstaller, no reparse point (a
  redirected profile is refused in this version), and no applicable allow entry for a principal that is not trusted whose mask, after
  `FILE_GENERIC_MAPPING` (`mapGeneric`), holds DELETE, WRITE_DAC, WRITE_OWNER, FILE_DELETE_CHILD, FILE_ADD_FILE or MAXIMUM_ALLOWED. FILE_ADD_FILE is a conservative
  choice. The stock `C:\` has two entries for Authenticated Users: `(A;;LC;;;AU)`, which **applies to `C:\` itself** (`LC` is 0x4, FILE_ADD_SUBDIRECTORY
  on a folder; measured, DEVDESK-983) and passes only because that bit is not in `rightsToReplace` (a sibling folder does not change the path), and Modify
  as an inherit-only entry (`OICIIO`), which does not apply to `C:\`. `stockRootDACL` is reconstructed; the chain of one real Windows 11 machine (`measuredRootDACL`, `measuredUsersDACL`, DEVDESK-983) is measured.
- **The path, before any I/O** (`checkProfilePath`): the profile path is `X:\...` or it is refused (no `\\?\`, `\\.\`, UNC, rooted, relative, forward slashes,
  `.` or `..` components, an alternate-stream colon, wildcards, control characters). Every object opened has its final path (`GetFinalPathNameByHandle`) compared with the
  path asked for by `finalPathMatches`: only a difference of ASCII case is tolerated, so a junction in the middle of the path, an 8.3 name or a redirection is refused,
  `\\?\UNC\` is a network share.
- **The order of `prepareKubeDirACL`:** the profile path, the trust, `~\.kube` opened and **held** (shared for read and write, not for delete, so it
  cannot be renamed or removed until `releaseKubeDir`, which `Delete` and `Create` defer; the file inside is not held, the tool rewrites it; what the hold does
  to the tool is not verified), `~\.kube` judged, the profile judged, each parent judged. A missing `~\.kube` is made by `createPrivateDir` (below), after the profile and every parent have passed (whoever can create a folder in the profile could put their own `.kube` first), opened again by handle and held as any other; the profile and the parents are judged once more after the hold, as for an existing directory. `prepareKubeDirACL` serves `Delete` as well as `Create`, so **`Delete` also creates `~\.kube` when it is missing** (private, as on unix, where `prepareKubeDir` makes it 0700 for a deletion too) before it judges the file and runs the tool.
- **Removal by handle** (`removeDedicatedACL`): the file is opened with DELETE, judged on that handle (disk file, not a directory, not a reparse point, at the path asked for), and deleted by
  `SetFileInformationByHandle` with `FileDispositionInfoEx` (DELETE and POSIX semantics only: the flag that ignores a read-only attribute is not set, because a read-only file is refused at the open with DELETE access and the attribute could be changed only with a right to write attributes, which this layer never holds), falling back to `FileDispositionInfo` when the file system refuses
  the flags. `os.Remove` is not used: it judges by path. A sharing violation (another program holds the file without sharing delete, measured on a
  delete in OC-87a section 7) is `ClassKubeconfigInUse`, and its sentence says what had happened: `MsgKubeconfigInUseDelete` ("the cluster is deleted") only from this removal, which runs after the tool; a deletion that meets the same violation BEFORE the tool (`prepareKubeDir`, `inspectDedicated`: `beforeTheTool`) has deleted nothing and says the neutral `MsgKubeconfigInUse` (nothing was changed), with no operation on the error; a creation says `MsgKubeconfigInUseCreate`; access denied (a read-only file cannot be opened with DELETE) and a pending deletion are `ClassUnknown`; never a success. An absent file is a success.
- **What is not delivered:** a run of this layer beyond the one machine of 2026-12-05 (`Y` for PowerShell and cmd is OC-87e, "The export copy"; the cmd line was not run).
- **The private creation (OC-87d, DEVDESK-984, D207; `acl_private.go` pure, `kubeconfig_private_windows.go` native, run once on one Windows machine on 2026-12-05).** "Private" is a **protected DACL with three principals** (the user, SYSTEM, Administrators: **Administrators and SYSTEM can read the key**, which is not the unix `0600`). The descriptors are built from those three identifiers and nothing else (`privateDirSDDL`, `privateFileSDDL`, `privateFileDACLSpec`); the user's SID goes through `validUserSID` first (`S-1-<n>` and one to fifteen sub-authorities, ASCII digits, 32 bits each, and not a well-known principal, a built-in group (`S-1-5-32-*`), LOCAL SERVICE or NETWORK SERVICE (`S-1-5-19`, `S-1-5-20`), a service or virtual account (`S-1-5-80-`, `-82-`, `-83-`) or a logon session (`S-1-5-5-`); the error holds no part of the value, and a process that runs as such an account is refused, the safe side). `createPrivateDir` makes `~\.kube` with ONE `CreateDirectory` that carries the protected descriptor (entries `OICI`), so it is never visible with an inherited list; an existing directory is `fs.ErrExist` and untouched; the new one is opened again by handle and judged by `judgeKubeDir`, a replaced one is `ClassKubeconfigUnsafe`. `secureCreated` opens the file with READ_CONTROL, FILE_READ_ATTRIBUTES and WRITE_DAC (no right to data), judges it (`judgeDedicated`: what the tool leaves passes), sets the protected DACL with ONE `SetSecurityInfo(DACL|PROTECTED_DACL)` on that handle and reads it back through the same handle: `judgeSecuredFile` is `judgeDedicated` plus a protected DACL (`reasonNotProtected`) plus the list DevDesk set, compared with `privateFileDACLSpec`: exactly one allow entry that applies and holds the full mask for each of the user, SYSTEM and Administrators, and no other entry, a deny entry included (`reasonNotAsSet`; a missing or reduced entry of the user is `reasonNoUserAccess`, so the protection never locks the user out; the order of the entries does not matter). An absent file is `ClassUnknown`; a directory, a link, a foreign owner or a second name is `ClassKubeconfigUnsafe` and nothing is changed; a DACL that cannot be written is `ClassKubeconfigUnsafe` (`reasonNotProtectable` and the Win32 code) and the cluster is left. The log holds the code alone. `windowsPrivateCreation` (set by an `init` of the native file) makes `privateCreationDelivered()` true on Windows (`createGOOS != "windows" || windowsPrivateCreation`, `createGOOS` still a seam on `runtime.GOOS`), so **`Create` is no longer refused before the tool by DevDesk on Windows**; the layer was cross-compiled and linted, then run once on one Windows machine (2026-12-05: the file the tool wrote got the three entries `(F)` and no inherited one, read with `icacls`; the deletion removed it), and Windows is declared in `Platforms` since OC-87h. Guards: N-W1 (the handle of `secureCreated` asks WRITE_DAC and no data right) and N-W2 (`network.md`: no access list through a path; `SetSecurityInfo` and `CreateDirectory` in their registered writer only). Not verified: the file the tool writes inheriting entries `judgeDedicated` accepts under a real profile, the exact mask Windows reads back for `FA`, an antivirus holding the handle.
- **Names** (`cluster.ReadDedicatedFiles`): on Windows the prefix, the suffix and the name are compared without regard to ASCII case and the name is lowered before `ParseName`;
  a byte of 0x80 or more is refused before anything is folded (`strings.EqualFold` folds U+017F and U+212A). A per-directory case-sensitive folder may hold two names this confuses: a display, never a proof.
- **Logs and errors:** a failed call is `classifyWinFileError(code)`: the Win32 code alone, no path, no SID, no localized message; every refusal reason is a fixed phrase of `aclReasons`.
  A refusal also names, in the log only (`cluster.LogText`, never `Error()` or the sentence), the object it judged and, for a refused owner, who owns it
  (`refusalCause`, `unsafeObject`, DEVDESK-983): `profile: <reason>`, `kube directory: <reason>`, `file: <reason>` or `ancestor <n> from the root: <reason>` (0 is the
  root of the volume, so the rank tells the depth of the profile and nothing of its name), then ` (owner: <label>)` where the label is `user`, `SYSTEM`,
  `TrustedInstaller`, `Administrators`, `Users`, `Everyone`, `Authenticated Users`, `unread` or `other` (`ownerLabel`): never a SID, a path or a user name, which
  `TestARefusalNamesItsObjectAndNoIdentity` holds for every object, reason and owner.
- **Guard N-W1** (`network.md`) keeps every handle of this layer free of any right to data.
- **Known false refusals, with the repair** (`icacls` on the file or the directory, then delete again): an entry for OWNER RIGHTS or a logon-session SID, a group added by an enterprise policy, a redirected or OneDrive profile, FAT, a network share, a read-only residue.
  **Not verified:** the DACLs of `C:\` and `C:\Users` beyond the one machine measured (DEVDESK-983 and the run of 2026-12-05 are the same first run), the `TokenOwner` question (moot: the owners do not depend on it), that an open for attributes never conflicts with an antivirus or the tool, the effect of the hold on `~\.kube`,
  the final path of a mapped drive, `SUBST` or a Dev Drive, the DACL the tool gives a `~\.kube` it creates, a standard account and a real antivirus.

### `Create` (OC-59b3b)

`Backend.Create` (`create.go`) runs, in this order and nothing else: (1) the ended context (`endedError`); (2) `req.Validate()`; (3)
`cluster.CheckNameLimit(b, name, profile)` (a routing mode the capabilities do not list is refused between (1) and (2), a
`*RoutingError`); (4) `checkDedicatedPath` (the path of THIS home); (5) `preflight`; (6) `findTool`; (7)
`readClusters(ctx, OpCreate)`: the engine, then `get clusters`, the same read as `List` (`List` calls it too, with `OpList`, so a failure
carries the operation asked for); (8) a name that is listed, by the tool or by the labels of the engine, is `ClassNameTaken`, the tool is **not**
started, the file is **not** touched and `~/.kube` is not even created: **the name is read before the file is judged**, because a cluster
of that name that is alive has a 0600 kubeconfig that can look like a residue, and removing it would lose its credentials; (9) the native
configuration is built (`nativeConfig`, a refusal of the profile comes back as it is, before anything on disk changes; see "Registry directories" below); (10) `prepareDedicated` (the directory and its parents,
then the judgement of the file): absent, nothing; `fileResidue` (at most 64 bytes, what the tool keeps after a deletion), removed so the tool
writes a new file; `fileCredentials` (larger, never read), **never removed**, `ClassKubeconfigLeft` with the log `a dedicated kubeconfig with credentials
exists while no cluster of this name is listed` (the kubeconfig of a cluster of that name on the other engine, or deleted outside DevDesk);
`fileUnsafe`, `ClassKubeconfigUnsafe`; (11) `start` with `createArgv` (`create cluster --name <n> --kubeconfig <path> --config - --wait <d>`,
never `--retain`, never `--image`: the image of each node is in the configuration) and the configuration on **stdin** (nothing on disk, nothing
of the profile in the argv; the proxy is in the environment only, S9); (12) an exit code other than 0 is classified by `classifyCreate` and
**nothing is touched afterwards**; (13) an exit 0, with or without the warning of an expired wait, runs `secureCreated` (0600 through the
descriptor). A wait that expired is `ClassTimeout` **after** `secureCreated`; the tool shows it by **two** signals, either of which is enough (probe
section 5): an exit 0 and a line that holds `WARNING: Timed out waiting for Ready`, or an exit 0 and a `✗ Waiting ...` step line (`waitFailedLine`,
through `parseStepLine`: a `✗` on another step is no timeout, and a `• Waiting` or `✓ Waiting` alone stays a success). The cluster is left, the cluster and its private kubeconfig stay (the caller refreshes the list and the user deletes it from there); an
error of `secureCreated` wins over that timeout and its log says both (`withTimeout`, which reads `Error.Cause()`, the redacted cause as stored, "" when there is none: the log is `Error()` + `: ` + `Cause()` and a failure with no cause adds no separator); an exit 0 with no file is `ClassUnknown` (`no kubeconfig
after a creation the tool reported as done`), never `ClassKubeconfigUnsafe`. A cancel or a deadline during the tool is the bare `context.Canceled`
or a `ClassTimeout` wrapping `DeadlineExceeded`: no file call after it, no compensation. `progress` is **never** called: stderr is read at the end
(`stepsIn` exists and is tested, the streamed reading is OC-76a). (14) With a routing (DEVDESK-1076), and only after an exit 0, a
file made private and a wait that did not expire, `installRouting` runs (see "The install"); otherwise the log says `install
skipped`. The port confirmation of `ClassPortTaken` reads the ports of the routing too.

**Registry directories (OC-90).** `checkCreatable` refuses a missing or non-directory `config_dir` (`checkRegistryDirs`, a
`*ProfileError` on `registries[i].config_dir`) right after the name limit, before the tool. A link or an unchecked path goes on. A directory
removed between this check and the start of the nodes is not caught. `nativeConfig` mounts each `config_dir` read-only on **every** node,
after the ports and user mounts of the first control plane, at `registryNodePath(host)` (`registry_path.go`):
`/etc/containerd/certs.d/<host>`, a port written `<host>_<port>_`. No runtime patch is emitted: the pinned node images read that directory by
default (`docs/measurements/2026-12-27-cluster-registry-mirror.md`). A user mount whose cleaned node path **equals** a registry's is refused
(`ReasonRegistryNodePathTaken`); a mount on a parent or a child of it is not. The path reaches the tool on stdin only (S9); a failed engine
run may still quote it in the log, as for user mounts.

`start` and `run` (`failure.go`): `start` is the context, the tool that is absent and a failure to launch; the exit code is left to the caller.
`run` is `start` plus "a non-zero exit is `ClassUnknown` with the decisive line" (every other operation). `stderrLines` (trimmed, no empty line,
no preamble: `isPreamble` also reads `ignoring unknown value "x" for KIND_EXPERIMENTAL_PROVIDER`, probe section 8) feeds `decisiveOf`.

**Classification** (`classify.go`, `classifyCreate(req, defaultImage, out) (verdict, bool)`): a pure function of the request and of stderr.
Every marker is a piece of a measured text; what no marker matches is `ClassUnknown` with the decisive line; a class that needs the value
asked for confirms it. First that applies wins:

| Condition | Confirmation | Class |
|---|---|---|
| exit 0 and a line holds `WARNING: Timed out waiting for Ready`, or a `✗ Waiting ...` step line | none | `ClassTimeout` (after `secureCreated`) |
| exit 0 otherwise | none | success |
| (name and port rows) only the lines up to and including the first `Command Output:` line are read (`toolLines`), plus the one line after it when the `Command Output:` line holds nothing but a 64-hex identifier **and** that line starts with `docker: ` (Docker prints the identifier of the container `run --detach` created there, and its refusal on the next line, prefixed `docker: `; Podman prints no identifier there; a node that prints an identifier then a sentence of the tool or of the engine without that prefix is not the engine): what follows is the output of a node or a container, which another party writes | none | none |
| the line is exactly `ERROR: failed to create cluster: node(s) already exist for a cluster with the name "<n>"` | `<n>` is the name asked for | `ClassNameTaken` |
| a line (after `Command Output: `) starts `Cannot connect to the Docker daemon at `, `failed to connect to the docker API at ` (Docker Desktop on Windows, OC-87h: read by its start only, the end is a message of Windows in the language of the system) or `Cannot connect to Podman.`, or an `ERROR:` line holds `executable file not found in $PATH` or `%PATH%` with `exec: "docker"` or `exec: "podman"` | none | `ClassEngineUnavailable`, nothing wrapped, so `MsgEngineUnavailable`; the cause is the engine's line, never the very long JSON line of the engine information |
| a line starts `ERROR: failed to create cluster: failed to pull image "<ref>"` | the **repository** of `<ref>` (`cluster.ImageRepository`) is one a node asked for, or the default image for a node with none (or no node) | `ClassImagePull`; the image of the balancer is the tool's own and stays `ClassUnknown` |
| Docker `failed to bind host port <a>:<p>/<proto>: address already in use` (29.10.1) or `failed to bind host port for <a>:<p>:<node address>:<node port>/<proto>: address already in use` (28.5.2); Docker `Bind for <a>:<p> failed: port is already allocated` (older engines, Docker Desktop on Windows); Podman `rootlessport listen tcp\|tcp4 <a>:<p>: bind: address already in use`; Docker Desktop on Windows `ports are not available: exposing port TCP <a>:<p> -> ` (OC-87h, a port held by a Windows process, the localized end of the line is never read) | `<p>`, the first port after the host address (never the node port, and for the last marker the one before the arrow, never the `0` after it), is one of the `HostPort` asked for (`portTakenMarkers`); the four texts of `docs/measurements/2026-12-04-cluster-port-taken.md` are in the dated table | `ClassPortTaken` |
| a line starts `ERROR: failed to create cluster: failed to init node with kubeadm` **and** a line holds `error execution phase wait-control-plane` | none | `ClassTimeout`, cause the second line |
| the first of those alone and a cut stderr | none | `ClassUnknown`, cause `stderr truncated: ...` |
| a line holds `failed to ensure podman network` and a line `network already exists` (two creations racing for the shared network) | none | `ClassUnknown`, cause `shared network race: ...`, no new try: DevDesk cannot say who the other creator is |
| anything else (rootless delegation, which was not reproduced, a refused configuration, a refused name, the image of the balancer...) | none | `ClassUnknown`, cause `decisiveOf` |

The cause goes through `netproxy.ContainerForward().Redactor()` and then `NewError` (`logredact`); a credential of the proxy is in the
environment the stub receives and in no argv, stdin, `Error()`, `UserMessage()` or `LogText()` (`TestCreateNeverLeaksACredential`).

**`NodesMayRemain` and `NodesMayAppearWithin`** (`internal/cluster/errors.go`). On Docker, after a creation that failed while the nodes were
prepared, a node can appear 7 to 10 s after the tool returned, with no `Deleted nodes:` line (probe section 10, end). The backend does not wait,
does not read again and does not delete (the compensation of OC-64 is the caller's, see "Cancelling a creation"): when a failure carries a `✗ Preparing nodes` line and no line
that starts with `Deleted nodes:`, it sets `Error.NodesMayRemain`, and `cluster.NodesMayRemain(err)` reads the flag through the chain.
`cluster.NodesMayAppearWithin` (30 s) is data for the caller, which reads the list again after that delay (the Clusters view does since OC-63a1: `clustersRelistMsg`). The flag changes
nothing the user reads. The only measured trigger (a name of 41 to 49 with two control planes) is refused upstream by `CheckNameLimit`: the
flag is a net.

**`ImageRepository`** (`cluster.ImageRepository(ref) (registry, repo string, ok bool)`, the exported `splitReference`): the registry and the
repository of an image reference, without tag or digest, `docker.io` and `library/` supplied the way the engines do, `ok` false for an empty
reference. `index.docker.io/...` stays its own registry. It is what makes the same image compare equal whether Docker prints `kindest/node` or
Podman `docker.io/kindest/node`.

**The steps** (`steps.go`): `parseStepLine` reads ` • `, ` ✓ ` or ` ✗ ` followed by a text, cut at the first ` (` or the first non-ASCII rune (the
emoji, which changes between the two versions, and the `≤` of the wait: the emoji is never read); `stepOf` is an exact table
(`Ensuring node image`, `Preparing nodes`, `Configuring the external load balancer` and `Writing configuration` are `StepPreparingImage`,
`Starting control-plane` `StepStartingControlPlane`, `Installing CNI` and `Installing StorageClass` `StepInstallingNetwork`, `Waiting`
`StepWaiting`); a text the table does not know is ignored, the step of the workers (`Joining worker nodes`, recorded 2026-12-26, not mapped) and the warning of the wait included;
`stepsIn` folds a step that repeats at once.

**`List` with a third node.** A cluster of two control planes has a third container, `<name>-external-load-balancer`, with the cluster label and
the role `external-load-balancer` (`RoleLoadBalancer`); it is the balancer that publishes the API port. `nodeOf` reads the bindings of every node,
so `List` needed no change (`TestListShowsTheLoadBalancerAndItsAPIPort`), and `OwnsContainer` recognises the balancer by its label.

### Known limits

- **A private primary group is a convention of names, and a named POSIX ACL is not seen.** A group write bit is accepted only for the
  primary group when it is named like the user (`groupIsPrivate`): a shared primary group (`users`, `domain users`) is refused. The
  convention does not see the members someone added to a private group, and a named-user ACL shows in the mode only as the group bits.
  Neither is detected.
- **The check of the parents can refuse a machine that is sound.** The rule is that of OpenSSH's `StrictModes`: a parent owned by neither
  root nor the user is refused, so a NFS home with an owner shown as `nobody`, a rootless toolbox or distrobox, AFS, or a home under the
  directory of a team that belongs to a service uid is `ClassKubeconfigUnsafe` (the reason is in the log). The user gets the sentence
  and nothing is started; no setting turns the check off.
- **`Delete` of a name the tool does not know removes the dedicated file when it is a `fileCredentials`** (the kubeconfig of a cluster of
  the same name alive on the OTHER engine, which `delete cluster` does not see): its access is lost, nothing leaks. The confirmation of
  OC-65b says where the cluster comes from (`Origin`).
- **`delete cluster --name` removes every cluster of that name in the engine, DevDesk's or not**: the tool knows no owner. The `Origin` column
  of the view (OC-62a) shows where the cluster comes from (a dedicated kubeconfig exists or not) and the confirmation of OC-65b says it
  again before the deletion (`This cluster was not created by DevDesk — check that it is yours.`); it is a display, not a proof (see "The Clusters view").
- **`LogText()` of an I/O error holds a path** (the text of the file system error): a local log, accepted. `Error()` and `UserMessage()` never do.
- **A container that disappears between `ps` and `inspect`** makes the read fail (closed, `ClassUnknown`, nothing listed): the same
  fail-closed rule as OC-25. A retry belongs to the callers that run during a creation or a deletion.
- **`ps --filter label=<key>` without a value** is measured (probe of OC-58, section 9): it lists the nodes of every cluster, which is
  what the tool itself runs. The label of each entry is still read again (defense).
- **The proxy reaches the process table.** The tool copies the proxy variables into the environment of the node and the engine's own `run`
  carries them in its argv, for the length of the call (probe section 12, both engines); DevDesk's own argv holds none (S9). A proxy with
  credentials gets the Warn of "Profiles" (`WarnProxyCredentials`), not a refusal.
- **The text of an expired wait is the tool's own.** If the `WARNING: Timed out waiting for Ready` text changes, the second signal (a `✗ Waiting`
  step line, which is the step table's text and not the warning's) still makes the exit 0 a timeout; the dated table and `TestedVersions` are the
  net (OC-68).
- **A dedicated kubeconfig of more than 64 bytes with no cluster listed is announced as "name taken".** The file is neither read nor removed
  (it may hold the credentials of a cluster on the other engine, or of one deleted outside DevDesk); the sentence does not say why. The view of
  OC-63a has to say it better.
- **A foreign node image can make the tool print a line of a class.** Only the lines before the first output of a node count for the name and
  the port (`toolLines`: up to and including the first `Command Output:` line, and the line after a bare identifier when it starts with `docker: `); the other markers are read on the whole stderr, and no action
  depends on the class (it picks a sentence and, for `NodesMayRemain`, a re-read of the list).
- **Conditions for the callers (OC-63a, OC-63a2, OC-64).** The confirmation is the only barrier: no path, the MCP server included, may call
  `Create` without it. One creation at a time per name. `Delete` is offered only for a name that is listed on the current engine. After a cancel,
  a deadline or `NodesMayRemain`, the list is read again (after `NodesMayAppearWithin` for the flag), because privileged nodes can remain with
  their published ports.
- **`::1` as the API address and the wait written as `5m0s` have not been run against the tool** (`ValidateContent` accepts `::1`, the tool may
  want an IP family; `time.ParseDuration(d.String())` is tested, the tool parses a Go duration, `5s` was measured). A failure would be
  `ClassUnknown` with the words in the log.
- **A creation does not serialize itself.** Two creations at once on Podman race for the shared network (`shared network race`); the one-at-a-time
  rule is the caller's (`cluster.Lane`, OC-63a1).
- **The names `List` returns are untrusted text** (`Cluster.Name`, `Node.Name`): the view draws them through `components.Printable`; only
  `Cluster.Ref` is a validated `Name`.
- **The stream of the Podman preamble for `get clusters` is not measured**, so `parseClusterNames` drops its two lines and any line with a
  space or a tab whatever the stream: a sentence of the tool is never a cluster.

## Stopping and starting a cluster (OC-70, DEVDESK-888, D202)

The backend half. A stop and a start keep the cluster, its data, its kubeconfig and its API port: only the node containers stop and start
(one node, both engines, N and N-1: `docs/measurements/2026-11-30-cluster-kind.md`, section 2; one control plane and three workers, both engines, line N:
`docs/measurements/2026-12-26-cluster-power-workers.md`, OC-95, D251).

- **Neutral pieces (`internal/cluster`).** `Node.Paused` (the engine holds the node paused, which is not `Running`); the shape of a cluster,
  `PowerShape{ControlPlanes, Workers, Others}` (`power_shape.go`; `ShapeOfNodes` for a listed cluster, `Profile.PowerShape()` for a profile,
  which has no load balancer node; `Others` is the balancer and any unknown role); `Capabilities.PowerMaxNodes`, `PowerMaxControlPlanes`
  (zero is no limit) and `PowerRoles` (nil is any); `PowerRefusalFor(shape)` and `CanStopStart(shape)`;
  `ClassUnsupportedCluster`; the sentences of "Error classes";
  `ReasonStopNotOffered` (`Stopping a cluster is not available yet`) and `PowerAvailability(p, engineDown)`, the part of the stop and start
  key that does not depend on the row, with the order and the contract of `DeleteAvailability` (what blocks, the engine, then a backend that does
  not declare BOTH `OpStop` and `OpStart`; `nil` is available). `powerAvailabilityFor` reads it ("The gesture", below), and `startPower` reads `ReasonStopNotOffered`.
- **`Backend.Stop` and `Backend.Start` (`internal/kind/power.go`) call the engine, never the cluster tool.** They do not look for the tool
  (it may be absent from `PATH`), start none, open, read or create no file and make no directory (`~/.kube` included): the dedicated kubeconfig is
  never touched (`TestStopAndStartNeverTouchTheKubeconfig` puts a FIFO at its path). The nodes are read as `List` reads them (one `ps`, one grouped
  `inspect`, `docker.ListLabeledContainers`), kept when the value of the cluster label equals the name exactly (`dev` is not `devx`), and acted on by
  `docker.ApplyToContainers(BatchStop | BatchStart, ids)`: a bare `stop <full id>` or `start <full id>` per node, the identifier validated, never
  forced. The order of both calls: the context that ended (nothing else is done), the zero name (`ErrInvalidName`), `preflight`, the nodes (none:
  `ClassUnknown`, cause `no node of the cluster`; a shape the capabilities refuse: `ClassUnsupportedCluster`, with a cause per refusal in the log;
  one paused: `ClassUnknown`, cause `a node is paused`, because Docker refuses to start a paused container and Podman to stop one), then the engine. `Start` also refuses, before it starts
  anything, a cluster with no control-plane node (`no control-plane node`: nothing could prove its API server answers).
- **The shape, and the order of the refusals.** The backend declares one control plane (`PowerMaxControlPlanes` 1), workers
  (`PowerRoles` `control-plane` and `worker`) and 4 nodes (`PowerMaxNodes`). `PowerRefusalFor` checks, and names the first that applies:
  `PowerNotDeclared` (`OpStop` or `OpStart` missing), `PowerNoNode`, `PowerSeveralControlPlanes`, `PowerOtherRoles` (the load balancer or an
  unknown role), `PowerTooManyNodes`; the paused node is judged after the shape. Several control planes are not offered: they come with a load
  balancer and depend on each other's address, and nothing was measured. Counting containers would not do: 2 control planes and the balancer are 3.
- **The order of the nodes.** `startOrder` (control planes, then the load balancer, then the workers, then any other role, by name in each role,
  independent of the order of the read, a copy) and `stopOrder`, its exact reverse. One node at a time.
- **Measured on one control plane and three workers** (D251): a stop takes 13 to 15 s (the control plane 11 s of it) against the 2 minutes of
  `stopTimeout`; `/readyz` answers 15 to 25 s after the start and every node is `Ready` 19 to 26 s after it. The nodes can take another address
  at start (Podman gave all four a new one at every start) and the cluster recovers, also when the previous addresses of the control plane and
  of a worker are taken by other containers. About 1.2 to 1.3 GiB used on the VM with the four nodes at rest, 0.4 to 0.5 GiB stopped.
- **Idempotent.** `Stop` of a cluster none of whose nodes runs and `Start` of one that runs call no lifecycle verb; `Start` still waits for the API.
  `Stop` stops the nodes that run and the ones that are `restarting` (`Start` starts every node that does not run, restarting ones included).
  A node the engine no longer knows counts as done. A refusal of the engine is the failure of the call (`ClassUnknown`, the engine's line redacted
  in `LogText()` only; `ClassEngineUnavailable` carrying the sentence of the engine layer when it cannot be asked), and the two calls differ on
  what follows: **`Start` stops at the first refusal**, a worker's as well as the control plane's, asks nothing behind it and does not probe
  (`applyUntilRefused`); **`Stop` keeps going**, tries every node and returns the first failure (an unreachable engine or an ended context stops the call). The list read again says what is left
  (`partial` is the truth).
- **`Start` returns `nil` only once the API server answers.** A container that runs proves nothing: it runs 0.6 s after `start`, the API server
  answers 6 to 8 s later and is Ready 11 to 13 s later. `waitReady` probes the first control plane with `docker.ProbeAPIReady(id,
  "/etc/kubernetes/admin.conf")` at once and then every `readyPoll` (1 s, a seam with `probeAPI`) until it says ready, fails or the context ends. A
  probe that fails ends the wait (`ClassEngineUnavailable` or `ClassUnknown`). The wait has a ceiling of its own, `readyTimeout` (3 minutes, a seam), on
  top of the deadline of the caller: the shorter wins, so a context with no deadline cannot wait for good. A deadline of either, while waiting, is
  `ClassTimeout` with `WaitingForAPI` (`MsgStartTimeout`); one that falls earlier (the read of the nodes, the `start` of a container) is a plain
  `ClassTimeout` (`MsgTimeout`); a cancellation is a bare `context.Canceled`. The probe is an `exec` in the node, not a connection: a TCP connection to the published port proves nothing (the engine's proxy
  accepts before the API server listens) and a TLS handshake from the host needs the CA of the kubeconfig DevDesk never reads. See `network.md`, "The
  API server probe".
- **Guards.** G2 and G3 do not read `internal/kind` for the lifecycle verbs, so `TestNoFunctionOfTheBackendSpellsALifecycleVerbOfTheEngine` does: no
  `[]string` literal of the package holds `stop`, `start`, `kill`, `restart`, `pause`, `unpause`, `rm` or `exec`. The probe's argv is held by guard N1
  (`network.md`). G4 and G6 are unchanged (nothing starts or kills the tool). Every error goes through `assertNeutral`.
- **The label alone says a container is a node of the cluster.** `Stop` and `Start` act on every container that carries the cluster label with the
  value of the name, whatever its name, image or network: a container whose image sets that label is acted on too (accepted, as for the protection of
  a node in `:containers`, `docs/backlog.md` D200).
- **Not measured.** The delay of `/readyz` through `exec` (expected between the 6 to 8 s of the API answer and the 11 to 13 s of `Ready`; the wait
  is bounded by the caller, so it does not need the figure; with 1 control plane and 3 workers it answered within 25 s); several control planes; rootless Docker and line N-1 with workers; a loaded cluster (volumes, workloads after a start); a port of the API taken by
  another program during the stop (a `start` that fails then is `ClassUnknown`, its text in the log: no class until it is measured); `exec` of
  `kubectl` in a node image that is not the tool's own.

### The machinery (OC-70, DEVDESK-888)

What runs a stop or a start once something asks for one. The only thing that asks is the pick of the choice `K` opens ("The gesture", below): it builds
the value that starts a run.

- **Two run kinds.** `jobs.KindStop` (`stop`, verb `Stopping`) and `jobs.KindStart` (`start`, verb `Starting`) are two values of `jobs.Kinds()` that follow `provision` (`git-write` was appended after them),
  after `provision`. The values are read by the MCP field `kind` and by `:jobs`, so they cannot change. Neither is cancellable once started
  (`Kind.Cancellable()` false: an engine call that went out is finished by the daemon whatever is cut, and cutting the wait for the API server undoes
  nothing) and neither compensates (`Kind.Compensates()` is true for `provision` alone). A run waiting for the lane is stopped like any queue.
  One run, one item, target `cluster:<name>`, display `cluster '<name>'`: `components.FailureEvent` says `Failed to stop cluster 'dev' — ...` and
  `Failed to start cluster 'dev' — ...` with no table of its own.
- **One call site (`power_run.go`).** `confirmedPower{backend, name, op}` is unexported, so no other package can build one; `runPowerCmd` is the one place
  in the application that asks a backend whether it is a `cluster.Stopper` and calls `Stop` or `Start` (guard G14a, `network.md`). A backend that is not
  a `Stopper` fails the item with `ClassUnknown`: the view never holds one. The chain copies the deletion's: `startPower` (Update, no I/O: a queued run,
  `jobs.StartMsg` with a queue context that has a `Cancel`) then `waitForLaneToPowerCmd` (`acquireLane` on the same process-wide `operations` lane as a
  creation and a deletion, FIFO, so a stop waits behind a creation and the other way round) then `ClusterPowerStartedMsg` (a `jobs.Reporter`, running,
  with **no** `Cancel`; a `jobs.Continuer` and a `jobs.Abandoner`: `routeWork` runs `Next()` whatever view is alive but only when `Apply` moved the run,
  else `Abandon()` gives the lane back and nothing is called) then `runPowerCmd` (`defer release()` in the goroutine of the call; a panic is recovered
  into a `ClassUnknown` failure through `recoverOperation`, whose `operationCause` has an entry for each operation; no I/O of the view's) then
  `ClusterPowerDoneMsg{Name, Op, Context, Err}` (done, skipped for a cancellation, failed with `cluster.UserMessage(err)`).
  A start keeps the lane while the backend waits for the API server, so a creation can wait about 15 s behind it; that is accepted (the measurement saw
  two creations at once fail on a small machine, and a restart loads the machine as much as the end of a creation).
- **The call's context is independent of the queue's.** `powerContext(op)` is bounded by `stopTimeout` (2 min) and `startTimeout` (3 min) and never
  derives from the queue, so cancelling a started run cuts nothing and `:jobs` greys `K` on it (`A stop cannot be stopped once it has started`, `A start
  cannot be stopped once it has started`). The deadline's sentences are the backend's: `MsgStopTimeout`, `MsgStartTimeout`.
- **Refusals of `startPower`** (Warn, no run, nothing called): the zero name or an operation that is neither stop nor start
  (`reasonPowerUnsafeName`), no backend (`reasonDetecting`), a backend that does not declare both operations (`cluster.ReasonStopNotOffered`), a name being
  created, cancelled, deleted, stopped or started (`reasonBeingCreated`, `reasonBeingCancelled`, `reasonBeingDeleted`, `reasonBeingStopped`,
  `reasonBeingStarted`).
- **Crossed availabilities.** A name being stopped or started greys `D` (`deleteAvailabilityFor` reads `poweringOp(name)`: the name this view started
  and has no outcome for, else the registry copy) and `startDeletion` refuses it again with the same sentence; a name being created, cancelled or deleted
  is what a power refuses. The compensation of a cancelled creation is unchanged (`compensate.go`).
- **The row says what is under way.** `ClusterRow.pending` is `stopping` while a `stop` run of the cluster is running in the registry copy and `starting`
  while a `start` one is (`pendingWord`, set by `withActivity` like `activity`); `stateCell` shows it in place of the state read from the containers, and
  the search reads the same word, so a `ctrl+r` during the wait for the API server does not say `running` before the API answers. A run that only waits
  leaves the state of the containers, and the footer says `Waiting to stop cluster 'dev' — another cluster operation runs first`. The footer line of a run
  that goes on is `Stopping cluster 'dev' — 4s` or `Starting cluster 'dev' — 9s` (`operationWords`, `operationLine`, the same line and ` · N more waiting`
  as a creation or a deletion, with the same ` · runs in the background, see :jobs` after the duration: a stop or a start that has started cannot be stopped, so
  that hint is the only pointer to `:jobs`; `clusterKinds` gained the two kinds), and a failure of either is said again by `failureLine` until it is seen.
- **The outcome.** `handlePowerDone` frees the name, says nothing for a cancellation or another context, and otherwise says Info `Stopped cluster
  'dev'` or `Started cluster 'dev'` (`FooterMessage.Succeeded`) or Error `Failed to stop cluster 'dev' — <fixed sentence>` (the cause in the log through
  `cluster.LogText`), then reads the list again at once so the row shows what the containers say, and again 30 s later after a `ClassTimeout` only
  (`relistLaterCmd`, `relistAfter`, as `handleDeleted` does: the engine finishes the call whatever the deadline, so the nodes may still be moving; no other
  failure schedules a delayed read). A run the router abandons emits no outcome: the view
  frees its name when the registry showed it and no longer holds it (`sweepPowering`, as for the other two).
- **A step with no backend still settles its run.** `ClusterPowerStartedMsg.Next()` with a backend that is nil gives the lane back and answers a
  `ClusterPowerDoneMsg` failed with a `ClassUnknown` error, never nothing: the run was admitted as running, and a missing outcome would leave it running
  for good. A message with no lane to give back (`release` nil) starts nothing and answers nothing.
- **The failure memory crosses the two kinds.** A `done` stop or start clears the remembered failure of the OTHER kind on the same target and context
  (`Registry.record`, exact match, as a successful deletion forgets a target), so the line of an old failed stop is not said again after a start that
  worked, and the other way round. A failed or skipped run forgets nothing, and neither does it touch the failure of a creation.
- **The router.** `ClusterPowerStartedMsg` and `ClusterPowerDoneMsg` share one case of `App.update` (`routeWork(command.ViewClusters, msg)`), next to the
  deletion's; neither is abandoned by `abandonBatches`. `jobs_cancel` of the MCP server refuses a run of a kind that answers
  `Kind.RefusesCancelOnceStarted()` (a stop or a start; every other kind keeps D7) whose item is running
  (`job N is a cluster operation that has started: it cannot be stopped`) and accepts a queued one; no MCP tool stops or starts a cluster.
- **Tests.** The fake that is a `Stopper` is `clustertest.NewStopping` (`PowerCalls`, `HoldStop`, `HoldStart`); a test builds the value with
  `confirmedPowerFor(t, backend, name, op)` in a `_test.go`, swaps `useLane`, `usePowerContext`, `useHome` and `useNow`, and proves that a queued run
  calls nothing, that the lane is held until the call returns, and that `Transition().Cancel` of a started run is nil. No `t.Parallel` (lane, seams,
  registry).

### The gesture (OC-70, DEVDESK-888)

`K` on a cluster of `:clusters` (`keymap.Kill`, `internal/ui/clusters/power.go`) opens ONE choice (`components.ChoiceModal`, not `Safe()`: `Cancel` has the
focus and is last, the buttons and the frame are the modal's danger colours, the label carries the meaning) whose buttons follow the state of the cluster and what the backend can
stop. Picking `Stop cluster` or `Start cluster` IS the confirmation (a stop and a start are reversible and Cancel was the default): no second modal, one queued run
(`startPower`). `Delete cluster` deletes nothing: it opens the confirmation of `D`, which asks for the name again (OC-65b).

- **One availability (Rule 130).** `powerAvailability` / `powerAvailabilityFor(ref)` (`availability.go`), read by the header (`GetShortcuts`: `K Stop or start`, after `D`, before `Y`), by the
  key and, again on the frozen cluster, by the pick. Reasons in order: inside a cluster (`reasonGoBack`), no row (`reasonNoCluster`), a name the rule refuses
  (`reasonPowerUnsafeName`, `DevDesk cannot act on a cluster with this name`: `K` is greyed and no choice opens), `cluster.PowerAvailability(prereq, engine sentence)` (what blocks, the engine,
  `ReasonStopNotOffered`), then `nameHeld(name)`, which `deleteAvailabilityFor` shares: no backend yet (`reasonDetecting`), a creation of the name being cancelled, created, then its deletion, stop and start (every
  context: the cluster lives on the engine). A cluster that cannot be stopped (several nodes, a paused node) does **not** grey `K`: the choice opens with `Delete cluster` alone and says why.
  Another cluster's operation greys nothing (the lane makes this one wait). `D` gained `reasonBeingStopped` and `reasonBeingStarted` in the machinery; both keys say the same words for the same name.
- **The buttons, by state** (`newPowerTarget`, a pure function of the row and `Capabilities`): `running` and stoppable: `Stop cluster`; `stopped` and stoppable: `Start cluster`; `partial` and
  stoppable: `Start cluster` then `Stop cluster`; each followed by `Delete cluster`, offered wherever `D` is lit (`deleteAvailabilityFor`). Stoppable is `Model.canPower` = `Capabilities.CanStopStart(cluster.ShapeOfNodes(nodes))` and no
  node paused: the limits are read from the capabilities, never written in the view. A cluster listed with no node reads `partial` and offers `Delete cluster` alone.
- **The text** (a title of one line, then a message of lines in order of priority; no text names the cluster tool, G10). Title: `Cluster 'dev' — running`, `— stopped`, `— partial, 2 of 3 nodes running` (name through
  `components.Printable`, cut at `copiedNameCells`). Lines: running, `Stop keeps the cluster and its data; its workloads stop until started.` then `It frees the CPU and memory its nodes use.`; stopped,
  `Start brings its node back and waits until its API server answers.` then `Its pods can take a minute or two to be ready.` (several nodes: `its nodes` and `Its nodes and pods`); stoppable `partial`, `Start brings the stopped nodes back; Stop stops the running ones.`;
  no node, `This cluster has no node.` (`reasonNoNodes`; the title then says `partial` with no count); a shape the backend refuses (`powerReason`), `Stop and start do not handle a cluster of several control planes.`, `A node of this cluster has a role stop and start do not handle.` or `Stop and start handle up to 4 nodes; this cluster has 5.`; a paused node, `A paused node blocks stop and start — resume it from :containers.`. An origin `other` or unknown adds a line in second place
  (`This cluster was not created by DevDesk — check that it is yours.`, `DevDesk cannot tell who created this cluster — check it is yours.`); a cluster of DevDesk's says nothing of its origin. Nothing promises
  what was not measured (no line tells to start the nodes of a cluster by hand).
- **Fits 80x24.** The router gives the view 78 x 12 and a `ChoiceModal` is `N + 10` lines high, so the message keeps as many lines as `lipgloss.Height` allows: `newPowerChoice` drops the last line while the frame is
  too high, down to one, so the effect or the reason is always whole; the focus survives a resize (`resizePowerChoice`, `ChoiceModal.SetFocus`).
- **The header while it is open** is a mode: `enter` says what the focus does (`Stop cluster`, `Start cluster`, `Continue` on `Delete cluster`, `Cancel`), `esc Cancel`, `←→ Choose`; `InEditMode()` is
  true (no letter reaches the router, none answers the choice, Rule 135), the footer is two lines, and `viewEnteredMsg` closes it.
- **The target is frozen** when it opens (`powerTarget{row, title, buttons, lines, generation}`): a list that arrives, a cursor that moves or a registry that changes cannot change what is stopped. The answer is
  numbered like the confirmation of a deletion: each opening takes a number from `powerGeneration` (a counter of the package, never 0, moved in Update), `toPowerChoice` wraps the choice's own answer in
  `clusterPowerPickedMsg{generation, label}` or `clusterPowerCancelledMsg{generation}`, and an answer with no choice open or from another opening does nothing.
- **The pick** (`handlePowerPicked`, the one place that builds a `confirmedPower`: guard G14b, `network.md`): the answer must carry the number of the open choice and name a button it offered; the choice closes;
  `Delete cluster` goes to `continueToDeletion` (the availability of `D` on the frozen cluster, then the same comparison, then `openDeleteConfirmation` on a target frozen from the same row); a stop or a
  start reads `powerAvailabilityFor` again (whatever stands in the way now is said at Warn and nothing starts), then compares the frozen row with the one of the same name in the last list
  (`listedAsDescribed`: same origin, same number of nodes, same state, same paused or not, and the same set of `Node.ContainerID`): a row that is gone or different says `Cluster 'dev' changed — open the choice again`
  at Warn and starts nothing, for `Delete cluster` too (so the confirmation never opens on a stale origin). A stop or a start also needs the backend of the opening (`powerTarget.backend`) to be still the one in
  `Model.backend` and `canPower` to hold on the row as listed now, with the capabilities in force now (a new answer of the router that lowers `PowerMaxNodes`, or brings another backend, refuses it with the same
  sentence); only then does it reach `startPower(confirmedPower{backend, name, op})`. **Written limit:** a cluster deleted and created again under the same name, with the same origin, state, node count and
  the same container identifiers, cannot be told apart by what the list holds; a new cluster has new containers, so this needs the engine to reuse an identifier, and the last list is the only evidence the view has
  (`ctrl+r` reads it again). The pick posts no message: the footer line is `operationLine` (`Stopping cluster 'dev' — 4s`), then the bilan of the machinery.
- **What the confirmation of `D` says about stopping** (`stopParagraph`, a function of what `deleteTarget` froze: `state`, `stopsHere` (the backend declares `OpStop`), `stoppable`): a stopped cluster, nothing;
  a backend that cannot stop, `Stopping a cluster is not available yet: deleting it is the only way to free its resources.` (word for word, as before); one that can and can stop this cluster,
  `To keep it and free its resources, cancel and stop it with K instead.` (K is not a key of the confirmation, where every letter is text, hence "cancel and"); one that can but cannot stop this one (a shape
  it refuses, a paused node), `DevDesk cannot stop it: deleting it is the only way to free its resources.`. Each has a short form for the height of 80x24. `stillListedAs` does not compare the state: a cluster
  stopped meanwhile is still the cluster to delete, and the sentence that is then out of date has no effect.
- **Help (Rule 114).** The binding of `K`, the section `Stopping and starting a cluster` (what is kept, the limit of the shape, `partial`, `:containers`, `:jobs`) and a sentence in `Deleting a cluster`;
  `help_keys_test.go` tries the keys of the section inside the open choice. The user page is `docs-site/docs/reference/clusters.md` ("Stopping and starting a cluster").
- **Tests.** `gestureBase(t, max, rows...)` builds a model on a `clustertest.Stopping` that declares the limit; `kOpens`, `pick`, `buttonsOf` and `actionsOf` read the screen, `registrationIn` finds the run;
  `nothingRan` asserts the backend was asked nothing (the pick registers a run and no more: Update does no I/O, Rule 110). The canary test `canary_power_test.go` walks the whole gesture with a kubeconfig that holds a
  canary and asserts it is on no surface and that the file did not move. The router tests are `internal/app/cluster_power_gesture_test.go`. No `t.Parallel`.

## The node recognizer (OC-86a, DEVDESK-973)

`internal/cluster/nodes.go`. The Containers view tells the nodes of a cluster from the value of ONE label, and never sees a backend.
`cluster.NodeRecognizer` holds the first key of `Backend.NodeLabelKeys()` and the backend's `OwnsContainer`: `Key()` is the label to ask the
engine for ("" for the zero value, which recognizes nothing) and `ClusterOf(value)` is `OwnsContainer({Key(): value})` with exactly that one
label, so the backend decides what a node is. An empty value is never a node. `RecognizerOf(Backend)` copies the key (zero for a nil backend or no
usable key); `NodeRecognizerFor(backendValue, engineName)` is `Open` with `Env{Engine, Configured: ""}` (what a label means does not depend on how
the engine is configured), does no I/O and returns Open's error with the zero value.

**The contract on the interface:** `NodeLabelKeys()[0]` is the label whose value names the cluster. It was implicit; `clustertest.CheckBackend` now
holds it (`checkNodeLabelKey`: a non-empty first key, `OwnsContainer({keys[0]: "c1"}) == ("c1", true)`, an empty value is no node, no other key names
one, an empty list is reported and not indexed). For `internal/kind` that key is `io.x-k8s.kind.cluster` (`labelCluster`) and passes `engine.ValidLabelKey`.
The router builds the recognizer (`app-shell.md`, "The node recognizer is built by the router") and `network.md` ("Cluster nodes in the container list")
holds the engine side.

**What the recognizer is used for (OC-86b).** The Containers view protects what it recognizes: `D` is greyed on a node, a selection or a project is
deleted without its nodes, `P` keeps the stopped ones, and `K` names the cluster in its confirmations (`network.md`, "The protection of a node"). The
recognizer is the only thing that decides: a container is a node because `ClusterOf(label)` says so, so a container whose image sets the label is
protected too (accepted, `docs/backlog.md` D200). OC-72 (rename, deferred) will have to refuse a node for the same reason.

## The cluster tool contract (OC-68, DEVDESK-886)

`internal/kind` holds the contracts of the tool against the real one, in the test VMs: `TestContractClusterToolAnswersItsVersion`,
`TestContractClusterListEmpty`, `TestContractClusterLifecycle` (the list with only the node sentinel, one creation of one node, the steps after
it, the deletion) and `TestContractClusterCreateRefusedForATakenPort`. They go through `cluster.Backend`, never an argument of the tool, and every
run of the tool goes through the allow list `clusterArgvRule` of the recorder (the words of `createArgv` and `deleteArgv`, a role under
`ddc-<run>-`, the configuration the contract built on stdin). They run only as `DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind <n|n1>
[--engine docker|podman]` (D205: a suite of its own, `DEVDESK_CLUSTER_CONTRACT_TOOL=kind` written by the script in the VM); the engine suite never
reaches them. The one real cluster of the lifecycle is created through `Backend.Create`, retried only for the kubeadm signature, and the second
cluster of the story is the node sentinel `contract.sh` starts, a container that carries the labels of a node and is not ours: `List` must show it,
the cleanup must leave it alone, the run fails if it is gone. The home of a contract is a temporary directory, so no dedicated kubeconfig reaches the
real one. Fixtures of the campaign `cluster-tool` (`<scenario>--kind-<version>-<provider>-<provider version>-<mode>.cli`) are recorded with
`mise run cluster-contract:record`; they are versioned (56 files: four configurations, fourteen scenarios), so `VerifyCluster` fails when it finds none (`enginecontract.ClusterRequireFixtures` is
true), and `go test` replays them through the code of `internal/kind` (`recorded_replay_test.go`: `tool-version` through `Detect`, the three lists through `List`, `create-name-taken` and `create-port-taken` through `Create` and `classifyCreate`, `create-one-node` through `Create` with the tool stubbed to write its file, the two deletions through `Delete`; the argv and the configuration sent are compared with the recorded ones, the engine half of a list is written by hand because the campaign records no engine exchange). The unconfirmed hypotheses H1 to H5 (the answer of `version`, the empty list, the `✓ Waiting` line, the refusal of a taken port, the volumes a deletion leaves on Podman: asserted on Docker only) are listed in
`docs/architecture/network.md`, "The cluster tool contract". `TestContractClusterMirror` (`create-mirror`, role `m`: one control plane, one worker, one registry `ddc-probe.invalid`) checks in each node that the engine reports the mount read-only and that `crictl pull` is refused on `127.0.0.1:9`, not on a name lookup; the probe is behavioural because the runtime does not report the directory it reads. It is what holds that implicit default at each bump of the tool. `internal/kind` stays outside G10 and G2, G3, G4 and G6 read non-test files only: a contract
file spells no argument of the tool.

## Still to come

OC-76a (streamed reading of stderr: the `progress` callback of `Create` is never called until then, `stepsIn` is ready) (OC-64b, the verification of the compensation, is done),
OC-95 is done (stop and start of one control plane and up to 3 workers, D251); still to come: stop and start of several control planes (not planned), a measurement of the duration of a creation of several nodes, OC-60c (native file), a measurement of the rootless states on a machine that has them (OC-61b1 shipped without them: the ports are OC-61b2 and the memory OC-61b3, done), OC-63
to OC-66 (create, cancel, delete), OC-70 (done: the backend, the machinery and the gesture, see "Stopping and starting a cluster"), OC-86c (the contract and fixtures of the node label; OC-86a, the reading, and OC-86b, the protection, are done: see "The node recognizer").
