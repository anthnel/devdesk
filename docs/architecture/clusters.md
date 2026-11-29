# Local Kubernetes clusters — `internal/cluster` (OC-59a, DEVDESK-874)

This note covers the neutral package that describes a local Kubernetes cluster and the tool that runs it, the guards that keep the
tool's name out of every text DevDesk writes (G10) and out of the views (backend import guard), and the fake backend every view test
uses. The first backend, `internal/kind`, arrives with OC-59b; nothing in it exists yet. This file names the tool because it is a
contributor document: no text of the interface does.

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
  cluster without destroying it (OC-70); `Capabilities().Supports(OpStop)` and `OpStart` are true exactly then (conformance suite).
- **Types** (`types.go`): `Cluster` (`Name` as reported, data shown through `components.Printable`; `Ref` a validated `Name`, zero when
  the reported name cannot be passed back: the cluster is listed and its actions are greyed), `Node`, `HostPort`, `Role`, `Profile`
  (neutral fields: `NodeSpec`, `PortMapping`, `Mount`, `APIAddress`), `Request`, `Tool`. `State` is **derived**, never stored
  (`DeriveState`: all nodes run, none runs, otherwise or with no node visible `partial`), like `jobs.Run.State`.
  `Request.Validate` is checked by every backend before it starts anything: the strict name rule, the dedicated kubeconfig path
  (`CheckKubeconfig`), an API address that is zero or loopback.
- **Names** (`name.go`): `Name` has an unexported field, so an unvalidated name does not compile as an argument. Two doors.
  `ParseNewName` (a cluster DevDesk creates): `^[a-z]([a-z0-9-]{0,48}[a-z0-9])?$`, at most `MaxNameLength` = 50 characters. It is
  **provisional until OC-58** measures the real limit under Docker and Podman rootless, and it is **hard to tighten later**: names
  already created live in profiles and in `~/.kube/devdesk-<name>.yaml`. `ParseName` (a name a backend reported): safe as one argv word
  and in a file name, looser (`^[a-z0-9][a-z0-9.-]{0,127}$`, no `..`; the cap of 128 is a hypothesis for OC-59b) so that a cluster
  created elsewhere can still be deleted (D17). A refusal is a `*NameError` (`errors.Is(err, ErrInvalidName)`) whose `Reason` is one of
  the `ReasonName*` sentences (underlined by the form, Rule 140) and whose `Value` is the value as written (URLs reduced to scheme and host, cut at 64 bytes on a rune boundary, nothing trimmed or dropped) and whose `Error()` quotes it with `strconv.Quote`, so a control or bidi character shows as an escape.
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
non-empty line, URLs reduced to scheme and host, control and bidi characters dropped, 200 bytes), and is the only place the tool's words
go. The classes and their sentences (`UserMessage()`, US English, fixed):

| Class | Sentence |
|---|---|
| `ClassToolNotFound` | `No cluster tool found on this machine` |
| `ClassEngineUnavailable` | the sentence of the engine layer when the wrapped chain carries one (an error with a non-empty `UserMessage()`, such as `*docker.UnavailableError`, found without importing `docker`), else `MsgEngineUnavailable`: `The container engine could not be reached — check logs` (names neither the tool nor an engine) |
| `ClassRootlessDelegation` | `The container engine cannot run a cluster as a regular user (CPU limits are not delegated)` |
| `ClassNameTaken` | `A cluster named 'dev' already exists` |
| `ClassPortTaken` | `A port the cluster needs is already in use` |
| `ClassImagePull` | `The node image could not be pulled` |
| `ClassTimeout` | `The cluster did not become ready in time` |
| `ClassUnknown` | `The cluster operation failed — check logs` |

`cluster.UserMessage(err)` reads a `*Error` in the chain, answers `""` for a cancellation (the caller says `Cancelled`), the timeout
sentence for a bare `context.DeadlineExceeded` and the fallback for anything else. `cluster.LogText(err)` and `cluster.ClassOf(err)`
follow the same rules. Each class has a sentinel (`ErrNameTaken`...) matched by `errors.Is`.

### The contract of a backend

- **Cancellation.** Every method honors its `context.Context` (the process is killed by `exec.CommandContext` in OC-59b, G6). A
  cancelled call returns an error that satisfies `errors.Is(err, context.Canceled)` and is **not** a `*cluster.Error` (it is not a
  failure). A backend never compensates: the compensation of a cancelled creation (OC-64) is a `Delete` run by the orchestration with a
  fresh context. A deadline set by the caller becomes `*Error{Class: ClassTimeout}` wrapping `context.DeadlineExceeded` (so it matches
  both `ErrTimeout` and `context.DeadlineExceeded`). This holds for `Detect`, `List`, `Create` and `Delete` alike, and a context that
  has already ended is answered before anything is validated, journaled or started.
  `Request.Wait` is the readiness wait handed to the tool.
- **Progress.** `progress` may be nil; it is called in order, never concurrently, never after `Create` returned, from the goroutine
  that runs `Create`, and it never touches a model. The real backend does not call it until OC-76a.
- **Kubeconfig.** After a nil error from `Create`, `req.Kubeconfig` exists, mode 0600, with the cluster's credentials. `Delete` receives
  the dedicated file and never `~/.kube/config`.
- **Concurrency.** The methods are safe from several `Cmd`s (`List` may run during a creation); serializing the mutations (one cluster
  operation at a time) is the caller's job (`cluster.Lane`, OC-63a).

### Binding a backend: `Provide` and `Open`

The router must not import a backend (criterion 6), yet a real `Backend` has to reach the views. `main.go` calls
`cluster.Provide(cluster.DefaultBackend, kind.Open)` (OC-59b); the router calls `cluster.Open(cfg.Kubernetes.Backend, cluster.Env{Engine})`.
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
- **Refused:** a role other than `control-plane` and `worker`, an image that starts with `-`, holds a character
  outside `A-Za-z0-9._/:@-` or exceeds 512 bytes, a host or node port outside 1 to 65535, a protocol outside TCP, UDP, SCTP
  (case-insensitive, empty is TCP), a zoned listen address, a host path that is not absolute or holds a control,
  line-separator, format (bidi override, zero width) or invalid character, a node path that does not start with `/`
  or holds one, an API address that is valid and not a loopback address (`127.0.0.0/8` or `::1`, the IPv4-mapped form included) or that holds a zone (`Request.Validate` says it with the
  same `ReasonProfileAPIAddress`, once). A listen address that is not loopback is **not**
  refused.
- **`Profile.Warnings(Checks)`** lists what a creation says next to the path and the version of the tool, in
  document order: a node image not pinned by a `sha256:` or `sha512:` digest (the text carries the whole
  reference), an image whose registry or repository differs from `Checks.DefaultImage` (docker.io rules: the first
  component is a registry when it holds `.` or `:` or is `localhost`; a bare name is `docker.io/library/...`;
  the text names the registry; nothing is compared when `DefaultImage` is empty), a node with no image unless
  `DefaultImagePinned`, a listen address that is valid and not loopback ("... other machines on the network can
  reach it"), and a mount for which `Checks.SensitiveMount` says why (the reason is the checker's fixed sentence).
  `Capabilities.DefaultImage` and `DefaultImagePinned` are data a backend declares (OC-59b fills them from the
  measurement of OC-58); `Capabilities.ProfileChecks(sensitive)` builds the `Checks`. The package imports no
  `internal/docker`, so the router passes `docker.HostPathSensitivity` (`internal/docker/launch_mounts.go`): the S4
  classification of `SensitiveMounts` for one path, same categories and same sentences, nothing started; on Windows every path answers one fixed Warn, "could not be verified on this platform" (seam `hostGOOS`). No sentence names the tool (the tests match the word at the word, as G10 does).
- **For OC-59b (the backend).** An empty `listen_address` means the backend's loopback default: write `127.0.0.1` explicitly in the
  native file (a test on the generated file), never leave the tool's own default. Generate the native file with a yaml.v3 marshaler,
  never from a template or by concatenation: a value is data. The backend receives only a `cluster.Request` (validated by
  `Request.Validate`), never a `config` type.
- **For OC-63a (the confirmation).** The profile Warn (a port open to the network, a sensitive or unverified mount, an image not pinned by digest)
  are shown in the confirmation, before any command is run.
- **Not done here:** the consumers (`N` and its confirmation, OC-63a; the greyed `N` with the validation error,
  OC-61a), the default profile and its digest table (OC-60b), the native-file escape hatch (OC-60c).

## `internal/cluster/clustertest`

A non-test package imported by `_test.go` files only (`TestOnlyTestsImportClusterTest`).

- **`Fake`**: an in-memory `Backend`, safe for concurrent use. `New(clusters...)`, `SetClusters`, `Calls()` (the journal of creations
  and deletions, in order, a copy), `CreateStarted()` (each request, once validated and recorded). `ToolResult`, `DetectErr`, `ListErr`,
  `CreateErr` (returned after the request is validated and recorded), `DeleteErr`, `Caps` (default: linux and wsl2; detect, list,
  create, delete) and `BlockCreate` (Create waits for its context and returns its error: cancellation tests, OC-64). A successful
  `Create` lists a running one-node cluster; `Delete` refuses the zero name without a call. The fake reads the label
  `devdesk.test/cluster` (`NodeLabel`, `NodeLabels(name)`).
- **`Install(t, fake)`** registers the fake under `cluster.DefaultBackend` and restores the registry in `t.Cleanup`.
- **`CheckBackend(t testing.TB, open func(t testing.TB) cluster.Backend)`** is the conformance suite every backend runs in its own
  tests (the fake here, `internal/kind` on fixtures in OC-59b): a `Stopper` exactly when `OpStop` and `OpStart` are supported;
  `OwnsContainer` false for nil and empty labels; `Create` with a cancelled context returns an error that `Is` `context.Canceled` and is
  not a `*cluster.Error`; `Create` refuses an invalid `Request`; `Delete` refuses the zero `Name` and a kubeconfig that is not the dedicated one; `Detect`, `List`, `Create` and `Delete` answer a cancelled
  context with a bare `context.Canceled` and an expired deadline with a `*cluster.Error` of `ClassTimeout` that wraps both `ErrTimeout`
  and `context.DeadlineExceeded`; any `*cluster.Error` returned has a fixed `Error()`. It takes a `testing.TB` and runs no `t.Run`, so a test proves it fails on a lying backend with a recording `TB`.

## Guard G10 — no text names the tool

`internal/engineguard/cluster_guard_test.go`, `TestNoUserFacingTextNamesTheBackend`, reuses the helpers of G2, G3, G8 and G9
(`scanDestructiveTree`, `constString`, `fileConsts`, `funcLabel`). It fails, with file, line and function, on a string literal (or a
concatenation of literals and file-level constants, folded) of a **declared list of packages** (`vocabularyScopes`: `internal/cluster`
with `clustertest`, `internal/command`, `internal/jobs`, and `internal/ui/clusters`, optional until OC-62) that holds the word `kind`
at the word, in any letter case (`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`). Seen: `"kind"`, `"Kind cluster"`, `"kind-dev"`,
`"ki" + "nd"`. Not seen: `kindest/node`, `kindly`, `mankind`, an identifier (`jobs.Kind`), a comment, an import path, a struct tag
(`yaml:"kind"`), a `_test.go` file. The English word *kind* (« this kind of ») is a false positive **on purpose**: rephrase, do not
add an exception. A path that is `Required` and absent, or that holds no scanned file, fails
(`TestVocabularyScopesAndExceptionsAreWellFormed`). `internal/config/kubernetes.go` is in the list since OC-60a (one file: the rest of
`internal/config` carries the `kind` YAML tag of the registries); a later story sets `internal/ui/clusters` to `Required` (OC-62).

One exception, `vocabularyExceptions` (key = file + function, `Sites` exact, a reason; an exception without a reason, whose code is
gone, whose count differs or that sits outside the perimeter fails): `internal/cluster/backend.go`, `<package level>`, 1 site,
`DefaultBackend`, the value of a configuration key. `vocabularyMustSee` (sources in memory) fails the test when the detector goes blind.

**Limits** (also in the test header): a word built at run time (`strings.ToLower(x)`, `fmt.Sprintf`), read from a variable, a field, a
file or a constant of another file is not seen; a word joined by `_` (`KIND_EXPERIMENTAL_PROVIDER`) is not seen (such names live in the
backend package, out of scope); data (binary path and version, node image reference, written value, kubeconfig context name, logs)
reaches the screen without being seen, on purpose; a package outside the list is not read (the configuration view shows the value
written; `:jobs`, whose column is titled `Kind`, and the MCP tools are not in the perimeter); non-Go text (docs-site) is not read, and
the user documentation page names the tool (OC-61a).

## Backend import guard

`TestTheViewsDoNotImportABackend` reads the imports of **every** `.go` file of the module, tests included, and fails on an import of a
backend package (`clusterBackendPackages`, today `internal/kind`) outside an allow list: `main.go` (the composition root) and the
backend package itself. A file under `internal/ui/` or `internal/app/` gets the message that cites criterion 6; any other says to wire the
backend in `main.go` with `cluster.Provide`. A view and the router use `cluster.Backend` and, in tests, `clustertest.Fake`.
`TestOnlyTestsImportClusterTest` keeps the fake out of the `dk` binary.

## Decisions to remember

- **`jobs.Kind`.** OC-63a adds a kind `provision` (verb `Creating`), non-cancellable at first; OC-64 makes it cancellable with the
  compensating delete and updates the D7 table. A cluster deletion keeps `KindDelete`. Not done in OC-59a. The `:jobs` column titled
  `Kind` is a homonym left alone for now (question for OC-63a).
- **One cluster operation at a time** is not enforced by the jobs registry; OC-63a adds a process-wide lane (`cluster.Lane`).
- **A second backend** is a package, one line in `main.go` and one name in `Backends()`. The strict name rule becomes the strictest of
  the linked backends: changing it can invalidate existing profiles.
- **`logredact`.** The redaction of a tool's line (`logredact.Line`, `logredact.URLs`) was extracted from `internal/docker` so that
  `docker.UnavailableError` and `cluster.Error` redact the same way; `docker` keeps its unexported `redactCause` as a thin wrapper.

## Still to come

OC-59b (`internal/kind`: runner, classification on recorded fixtures, `List` by label, version, G4, G6, closes the name-length
criterion after OC-58), OC-60b and OC-60c (default profile, native file), OC-61 (prerequisites, greyed keys), OC-62 (the view), OC-63 to OC-67 (create,
cancel, delete, kubeconfig), OC-70 (`Stopper`), OC-86 (the container list tells which containers are nodes).
