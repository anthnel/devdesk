# DEVDESK-1076: Gateway API (Traefik) at cluster creation

Status: plan (architect, 2026-12-28). Scope restricted by the user on 2026-12-28 to Gateway API; the Ingress mode is
DEVDESK-1079 (later): the design leaves room for a third value (`RoutingIngress`) and builds none of it.
Measured basis: `docs/measurements/2026-12-28-cluster-gateway-api.md` (GO). The manifests that worked are in the
session scratchpad (`traefik-spike/manifests/`): step 2 copies the three that ship (CRDs, controller, class and
Gateway), the example ones become test data of the user page.

## Questions bloquantes

1. **A profile that already publishes node port 80 or 443 (TCP), or a host port equal to one of the two ports.**
   - (a) **Recommended.** Node port 80/443 in the profile: the value `Gateway API` is greyed with its reason
     (`The profile already publishes node port 80 or 443, which Gateway API needs`), creation with `None` unchanged.
     Host port equal to the HTTP or HTTPS port field: that field is invalid (`The profile already publishes this host
     port`) and Create is greyed. Both are certain conflicts computed from the profile alone, not from a stale snapshot,
     so a refusal is not a false no (D196 is about snapshots).
   - (b) A Warn for both, creation allowed (`Create anyway`): the node port case gives a Traefik pod Pending forever
     (hostPort conflict), the host port case a tool failure `ClassPortTaken`.
2. **Several control planes.** The ports go on the first control plane (`nativeConfig`); Traefik must run there.
   Decided (User decision 2): `Gateway API` is greyed for a profile of several control planes
   (`ReasonRoutingControlPlanes`), also refused by `Request.Validate`. No node label added by DevDesk and no change to the native config;
   the Deployment selects the standard kubeadm label `node-role.kubernetes.io/control-plane: ""`.
3. **A port below 1024 on an engine that runs without root.** The story says "said before creation".
   - (a) **Recommended.** A Warn (`Port 80 is below 1024: an engine running without root may not be allowed to publish
     it`), creation allowed: the host may have lowered `ip_unprivileged_port_start`, which DevDesk does not read. Known
     only for Podman (`HostFacts.Rootless`); Docker rootless is not detected today (D14, nothing said).
   - (b) A refusal (Create greyed) on a rootless Podman for a port < 1024.
4. **One pull request or two.** Estimate: about 4 500 lines of Go and tests over ~45 files, plus a 1.19 MB embedded
   CRD file. **Recommended: two PRs**, as OC-63a1/63a2: PR A = steps 1 to 4 and 7 (the machinery, nothing a user can
   reach: the form does not offer the value yet), PR B = steps 5, 6, 8 (the form, the view, the docs). One PR is
   possible but over the large-diff threshold.

Hypotheses taken (prudent option, no product consequence; each is said in the docs):
- Hypothesis: the field is labelled `Routing`, values `None` and `Gateway API` (a third, `Ingress`, will fit). The port
  fields `HTTP port` and `HTTPS port` appear under it only when `Gateway API` is chosen; `↑↓` skip absent fields. UX may rename.
- Hypothesis: the choice and the ports are never saved (as workers and the Kubernetes version, D250, D253): no
  configuration schema change, no `config.Save`.
- Hypothesis: a port field that becomes invalid greys Create at once (Rule 130, reason at Warn on `enter`); the
  underline and the footer Error follow the first refused `enter` on Create (Rule 140 unchanged).
- Hypothesis: a host port of the profile conflicts with a routing port on the same number and TCP whatever the
  listen addresses (stricter than the socket overlap, simpler; documented).
- Hypothesis: an install that fails leaves a **failed** `provision` run (Detail = the fixed sentence), never `done`:
  success is never announced, and `:jobs`, the MCP `jobs_get` and the failure memory all say it.
- Hypothesis: `createTimeout` becomes 20 min when Gateway API is chosen (15 min otherwise, unchanged): the install
  adds up to ~9 min of bounded waits on a slow pull.
- Hypothesis: after the in-node waits, DevDesk asks `GET http://127.0.0.1:<HTTP port>/` from this machine (any HTTP
  answer, a 404 expected, retried 1 s apart for at most 30 s), through `netproxy.NewTransport` with a selector that
  returns no proxy; skipped (logged) when `docker.EnginePortsAreLocal()` is false.
- Hypothesis: the CRD file is embedded raw (+1.19 MB binary), so its SHA-256 equals the upstream release asset's.
- Hypothesis: no fixture records the in-node `exec` exchanges (as the API probe today); the tool side of a Gateway
  creation is recorded as a new scenario `create-gateway` (4 files, 52 -> 56).

## Exigences non fonctionnelles

- **Security.** What is applied in the node is only embedded, checksum-pinned manifests, through one call site
  (guard G15, step 4) and one argv site (guard N1, step 3). The admin kubeconfig used is the node's
  (`/etc/kubernetes/admin.conf`): the dedicated kubeconfig is never opened, `~/.kube/config` never written (canary,
  step 6). No proxy value passed, shown or logged (kubectl output only through `logredact.Line` and the proxy
  `Redactor`; pod reasons filtered to tokens). Ports published on `127.0.0.1` only. The controller runs non-root,
  no capability, read-only root, seccomp RuntimeDefault, and reads Secrets cluster wide (needed for the user's TLS
  Secret): said in the docs. Node ports 80/443 are reachable from other containers of the node network: said.
- **Offline / mirror.** No network access by DevDesk at view or form opening (manifests embedded). Inside the node,
  only the Traefik image is pulled, by digest; with a profile registry for `docker.io` it goes through it (OC-90).
- **Cost.** One more socket-table read at form opening when the backend offers Gateway API (bounded 5 s, existing
  `readSocketTable`); install 8 to 52 s measured on a 2 vCPU VM; +64.7 MB image in the node; +~64 MiB RAM request.
- **Exploitability.** Every failure has a fixed sentence and the cause in the log (`ERROR [ui/clusters] create <name>:
  <LogText>`). Retry = `D` then create again (no re-apply: not measured).
- **Compatibility.** `None` gives the same native configuration, argv, stdin and fixtures byte for byte.

## Options compared (where the install runs)

| | A. Inside `Backend.Create`, after `secureCreated` (chosen) | B. A new optional interface `cluster.RoutingInstaller`, called by `runCreationCmd` after `Create` |
|---|---|---|
| Call sites | `Create` stays the one call (G11a unchanged) | a second backend call site, a new guard |
| `K` in `:jobs` during install | `Create` returns `*InterruptedError` -> the existing compensation (OC-64), unchanged | E6 path (`Create` nil + queue cancelled) also compensates, but the chain gains a step |
| Knowledge | the backend knows the node, its admin kubeconfig, the port mapping | the view must not know them; the interface carries them anyway |
| Contract | `Create` may now return a `ClassRoutingFailed` with `ClusterLeft` | `Create` unchanged |

Recommendation: **A**. The node, its kubeconfig path and the node that carries the mapping are backend data; the
cancellation and the lane need no change. Cost: `Create` grows a phase; its doc comment and `clusters.md` say so.

Where the manifests live: a neutral package `internal/clusterrouting` (no tool name, no I/O, embeds the files, exposes
the install plan as data). `internal/kind` executes the plan through `internal/docker`. The view reads only
`Capabilities` (no import of `clusterrouting`, no import of the backend).

## Data flow

Form (`Routing` field, ports) -> `confirmedCreation.routing` -> `cluster.Request.Routing` -> `kind.Create`:
`Validate` (routing rules) -> `nativeConfig` (+2 port mappings on the control plane) -> the
tool (stdin) -> `secureCreated` -> `installRouting`: find the node that publishes the HTTP port -> apply CRDs, wait
Established -> apply controller, rollout status -> apply class + Gateway, wait Accepted, Programmed -> host GET ->
nil, or `ClassRoutingFailed{Reason}` (cluster left), or `*InterruptedError` (cancel) -> `ClusterCreatedMsg`.

---

## Step 0. Lab complement (go/no-go on the open points) — parallel with 1 to 3

Who: us, `tools/engine-vms`. Output: `docs/measurements/2026-12-NN-cluster-gateway-api-2.md`. No product code.
B. Registries (OC-90): a profile with `docker.io -> <pull-through registry on the node network>`, the node's outbound
   cut except the mirror; the Traefik digest is pulled through it (mirror log), Docker and rootless Podman line N.
C. A pull that fails (mirror stopped): the text of `get pods -o jsonpath={...state.waiting.reason}` (`ErrImagePull`,
   `ImagePullBackOff` expected) after the rollout times out.
D. `kubectl wait --for=condition=Established crd/<name> ...` by name (the spike used `--all`).
Outcomes: B fails -> the summary says the image comes from docker.io (no mirror claim).
C gives other words -> the image reason stays `ReasonRoutingUnknown` until measured. Done when the note has a verdict.

## Step 1. Neutral types, rules and sentences (`internal/cluster`) — no dependency; parallel with 2, 3

Files: new `routing.go`, `routing_test.go`; `types.go` (`Request.Routing`, `Validate`), `capabilities.go`,
`errors.go` (class), `clustertest/fake.go` (+ `fake_routing_test.go`), `clustertest/conformance.go`.

```go
type RoutingMode int
const (
    RoutingNone RoutingMode = iota // the zero value: the creation of today, byte for byte
    RoutingGatewayAPI
    // RoutingIngress is DEVDESK-1079: not declared here until it is built.
)
func (m RoutingMode) Label() string // "None", "Gateway API"
type Routing struct {
    Mode      RoutingMode
    HTTPPort  uint16 // host port on 127.0.0.1 -> node port 80
    HTTPSPort uint16 // host port on 127.0.0.1 -> node port 443
}
const DefaultRoutingHTTPPort, DefaultRoutingHTTPSPort = 8080, 8443
const RoutingNodeHTTPPort, RoutingNodeHTTPSPort = 80, 443
func RoutingListenAddress() netip.Addr                // 127.0.0.1, not mutable
func DefaultRouting(m RoutingMode) Routing
// RoutingPorts is the one source of the two mappings (TCP, 127.0.0.1); nil for RoutingNone.
func RoutingPorts(r Routing) []PortMapping
// RoutingError: Field is "routing", "routing.http_port" or "routing.https_port"; Reason a fixed sentence.
type RoutingError struct{ Field, Reason string } // Is(ErrInvalidRouting)
// ValidateRouting returns every fault (the form underlines each field), document order.
func ValidateRouting(r Routing, p Profile, caps Capabilities) []RoutingError
// RoutingRefusal is why the mode cannot be chosen for p ("" when it can): read by the form's ←→ and by Validate.
func RoutingRefusal(m RoutingMode, p Profile, caps Capabilities) string
type RoutingChecks struct {
    PortHolder func(PortMapping) (PortHolder, bool) // the socket snapshot, the proxy, the clusters
    Rootless   Known                                  // HostFacts.Rootless
}
func (r Routing) Warnings(p Profile, c RoutingChecks) []Warning
// Capabilities gains:
Routings []RoutingSpec // what the backend offers, in the order of the field
type RoutingSpec struct {
    Mode       RoutingMode
    API        string   // "v1.7.1 (Standard)"
    Controller string   // "Traefik v3.8.3"
    Images     []string // pinned by digest, pulled inside the node
    AddedTime  string   // "about 10 s to 1 min more, image pull included (measured on a test VM)"
}
func (c Capabilities) RoutingSpecFor(m RoutingMode) (RoutingSpec, bool)
// Error gains a class (appended last: values are stable) and a reason:
ClassRoutingFailed // sentinel ErrRoutingFailed, log words "routing failed"; ClusterLeft always true
type RoutingFailure int // RoutingFailureUnknown, ...Engine, ...ImagePull, ...NotReady, ...NoAnswer
func NewRoutingError(name Name, why RoutingFailure, cause string, err error) *Error
func RoutingFailedMessage(why RoutingFailure) string // the UserMessage
func RoutingOf(err error) (RoutingFailure, bool)     // reads the chain
func IsRoutingFailedMessage(text string) bool         // one of those sentences (a remembered failure)
```
Fixed sentences (no tool word, G10): `ReasonRoutingPort` `Port must be a number from 1 to 65535`,
`ReasonRoutingSamePorts` `The HTTP and HTTPS ports must differ`, `ReasonRoutingPortInProfile` `The profile already
publishes this host port`, `ReasonRoutingNodePorts` (Q1), `ReasonRoutingControlPlanes` `Gateway API needs a profile with a single control
plane` (Q2, also checked by `Request.Validate`), `ReasonRoutingNotOffered` `Gateway API is not offered for
this cluster tool`, `RoutingPrivilegedPortWarning(p)` (Q3), `RoutingImageNotMirroredWarning` `The Gateway API image
comes from docker.io, which no registry of the profile serves`, the holder sentences reused (`holderWarning`, so
"Port 8080 is already in use on this machine" is word for word the profile one). UserMessage:
`The cluster is ready, but Gateway API was not installed: <why>` with why `its image could not be pulled`, `it did
not become ready in time`, `the container engine could not be reached`, `check logs`. No answer on the port has its own
sentence: `The cluster is ready and Gateway API is installed, but the HTTP port did not answer`.

`Request.Validate` adds: mode known; for a mode other than None, `ValidateRouting(..., caps-free part)` (ports and
profile conflicts; the offered check is the backend's: `Create` refuses a mode its capabilities do not list).
`Clone`: Routing is values only.

Tests (entry -> result):
- `RoutingPorts(None)` nil; GatewayAPI -> `{8080,80,127.0.0.1,TCP}`, `{8443,443,...}` in that order.
- one port 0 -> its field, `ReasonRoutingPort`; both 0 -> the two port faults only; 8080/8080 -> `routing.https_port`, `ReasonRoutingSamePorts`;
  profile host port 8443 TCP -> `routing.https_port`, `ReasonRoutingPortInProfile`; same number UDP -> valid.
- profile node port 80 or 443 TCP -> `RoutingRefusal` = `ReasonRoutingNodePorts`; node port 80 UDP -> "".
- caps without the mode -> `ReasonRoutingNotOffered`.
- `Request.Validate`: None with any ports -> nil (ports ignored); GatewayAPI invalid -> `ErrInvalidRouting`, never the
  value in the text.
- `Warnings`: holder TCP 8080 machine -> `PortInUseWarning(8080)` field `routing.http_port`; proxy, cluster; rootless
  known + port 80 -> privileged Warn; rootless unknown -> none; profile registries without `docker.io` -> the image Warn;
  with `docker.io` or no registries -> none.
- `NewRoutingError`: `ClusterLeft(err)` true, `ClassOf` = `ClassRoutingFailed`, `Error()` fixed, cause only in
  `LogText()`; each `RoutingFailure` has its sentence; an unknown value says `check logs`.
- G10 run on the new sentences; `TestEveryProfileWarningNamesItsField` style: every routing Warn has a field.
- `clustertest.Fake`: `Requests()` keeps `Routing`; option `RoutingErr` (returned after a successful creation, the
  cluster stays listed); `Caps` default declares no routing (existing tests untouched), `WithRouting()` declares
  Gateway API. `CheckBackend`: a backend that declares a routing mode refuses an invalid `Routing` before anything.
Done when: `go test ./internal/cluster/...` and G10 green; no existing test changed.

## Step 2. Embedded manifests and the install plan (`internal/clusterrouting`) — parallel with 1, 3

Files: new package `internal/clusterrouting/`: `doc.go`, `gateway.go`, `manifests/gateway-api-v1.7.1-standard-install.yaml`
(the upstream file unchanged), `manifests/traefik-v3.8.3-gateway.yaml` (the spike's controller,
`nodeSelector` on the kubeadm control-plane label, toleration kept), `manifests/gateway.yaml` (class + `default/traefik`),
`manifests/README.md` (sources, tags, licences Apache-2.0 and MIT, checksums, the bump procedure),
`testdata/example-app.yaml`, `example-httproute.yaml`, `example-tls-gateway.yaml` (the user page's examples), tests
`gateway_test.go`, `pin_test.go`.

```go
const (
    GatewayAPIVersion = "v1.7.1"; GatewayAPIChannel = "Standard"
    ControllerName = "Traefik"; ControllerVersion = "v3.8.3"
    ControllerImage = "docker.io/library/traefik:v3.8.3@sha256:1b619d8d...0a09"
    Namespace = "devdesk-traefik"; Deployment = "traefik"
    GatewayClassName = "traefik"; GatewayNamespace = "default"; GatewayName = "traefik"
)
type Wait struct { Kind WaitKind /* Established, Rollout, Accepted, Programmed */; Namespace string; Objects []string; Timeout time.Duration }
type Step struct { Name string; Manifest []byte; Waits []Wait }
func GatewayAPIPlan() []Step   // 3 steps, fresh copies
func CRDNames() []string       // read from the embedded file at init, sorted
```
Timeouts: Established 60 s, Rollout 300 s, Accepted 60 s, Programmed 60 s (spike: 60/300/120/120; the two last
halved: they answered in seconds; hypothesis, said).

Tests:
- SHA-256 of the CRD file = `cf9ea2a1d53aec68bacc6cc47985cdd8143b6fb217ef6e6944693555acb67f54`.
- every document of the three files parses (yaml.v3 multi-doc); the CRD file holds 10 CRDs = `CRDNames()`, plus one
  ValidatingAdmissionPolicy and its binding, nothing else.
- controller: exactly one image, equal to `ControllerImage`, pinned by digest; no `Service`, no `LoadBalancer`
  anywhere in the three files; `hostPort` 80 and 443 only; `runAsNonRoot`, `readOnlyRootFilesystem`, capabilities
  drop ALL, `allowPrivilegeEscalation: false`; `nodeSelector` on the control-plane label only; namespace and names
  equal the constants; `--global.checknewversion=false`, `--global.sendanonymoususage=false`, no dashboard/api flag.
- Gateway: one HTTP listener on 80, `from: All`; class controller `traefik.io/gateway-controller`.
- the plan: order and waits as above; `GatewayAPIPlan()` twice returns slices that share no memory.
- the user page examples in `testdata/` parse and name `GatewayName` and listener port 443 (the TLS one).
Done when: package tests green; nothing outside the package imports it but `internal/kind` (import guard test here).

## Step 3. In-node kubectl, one argv site (`internal/docker`) — parallel with 1, 2. **Security review.**

Files: new `node_kubectl.go`, `node_kubectl_test.go`; `apiserver_probe.go` (`getFromNode` goes through the new
site); `internal/engineguard/node_exec_guard_test.go` (exception `nodeKubectl`, 1 site, replaces `getFromNode`).

```go
// nodeKubectl is the ONE []string literal that spells exec + kubectl (guard N1):
//   exec [-i] <id> kubectl --kubeconfig <kc> <words...>
// id: requireContainerID; kc: nodeKubeconfigRE; words: built by the functions below only.
func nodeKubectl(ctx context.Context, id, kubeconfig string, stdin []byte, deadline time.Duration, words ...string) (out []byte, failed, err error)
func ApplyInNode(ctx context.Context, id, kubeconfig string, manifest []byte, deadline time.Duration) (failed, err error)
    // words: apply --server-side -f -    (stdin = manifest, -i); empty manifest refused, nothing built
type NodeWait struct { Condition string /* Established|Accepted|Programmed */; Namespace string; Objects []string; Timeout time.Duration }
func WaitInNode(ctx, id, kubeconfig string, w NodeWait) (failed, err error)
    // words: [-n ns] wait --for=condition=<C> --timeout=<s>s <objects...>
func RolloutInNode(ctx, id, kubeconfig, namespace, deployment string, timeout time.Duration) (failed, err error)
    // words: -n <ns> rollout status deployment/<name> --timeout=<s>s
func PodWaitingReasonsInNode(ctx, id, kubeconfig, namespace string) ([]string, error)
    // words: -n <ns> get pods -o jsonpath={.items[*].status.containerStatuses[*].state.waiting.reason}
    // answer: tokens ^[A-Za-z]{1,64}$ only, at most 16, anything else dropped
var ErrInvalidNodeCommand = errors.New("invalid command for a node") // never holds a value
```
Validation: condition from the closed set; namespace a DNS label; object `^[a-z]+/[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`;
1..16 objects; timeout 1 s..10 min, written in whole seconds; exec deadline = timeout + 15 s (the caller's shorter one
wins); `failed` = a command that ran and exited non-zero or whose own deadline cut it, with stderr combined for the
log; `err` = cannot ask (typed `*UnavailableError`, `ctx.Err()`). Errors never carry the manifest or stdout.

Tests: the exact argv of each function on both engines (`stubStrict`, Docker and Podman); `-i` only for apply, the
manifest only on stdin and in no argv word; every refused input builds no call (malformed ID, kubeconfig, object with
space/`;`/upper case/`--x`, namespace `-n`, condition outside the set, 0 or 17 objects, timeout 0 or 11 min, empty
manifest); ended context -> its error, no call; engine absent -> `*UnavailableError`; exit 1 -> `failed`, exit 126/127
-> `failed`; `PodWaitingReasons` drops `a b`, `\x1b[31m`, 65-letter tokens, keeps `ImagePullBackOff`; the probe's
existing tests unchanged (same argv: proof the refactor did not move it); N1: one site, the detector still sees it.
Done when: `go test ./internal/docker/... ./internal/engineguard/...` green.

## Step 4. The backend: native configuration and the install (`internal/kind`) — depends on 1, 2, 3. **Security review.**

Files: `config.go` (+ `config_routing_test.go`), `capabilities.go`, new `routing.go`, `routing_probe.go`,
`routing_test.go`, `routing_cancel_test.go`, `create.go`, `create_test.go` (S9 case), new guard
`internal/engineguard/node_apply_guard_test.go` (G15).

- When `req.Routing.Mode == GatewayAPI`: `cluster.RoutingPorts(req.Routing)` appended after the profile ports on the
  control plane (there is one, step 1). No node label. None: the bytes of every existing golden unchanged.
- `capabilities.Routings = [{GatewayAPI, "v1.7.1 (Standard)", "Traefik v3.8.3", [ControllerImage], <time text>}]`.
- `Create`: a mode not in `Routings` -> `*cluster.RoutingError` before anything (with the `Validate` faults).
  After `secureCreated` returned nil and no timeout: `installRouting(ctx, name, req.Routing, profile)`. A timeout of
  the tool's wait or a `secureCreated` failure: no install, the existing error (log: `install skipped`).
- `installRouting` (`routing.go`): read the nodes (`powerNodes`-like read, label = name) and pick the control plane
  whose `HostPorts` hold `127.0.0.1:<HTTPPort>/tcp` (none: `RoutingFailureUnknown`, cause `no node publishes the
  routing port`); for each `clusterrouting` step: `docker.ApplyInNode` then its waits (`WaitInNode` /
  `RolloutInNode`); then `probeRoutingPort` (hypothesis above, seam `routingProbe`). Mapping:
  `ctx` cancelled -> `cluster.NewInterrupted(OpCreate, name)` (the caller compensates, OC-64 unchanged);
  `*docker.UnavailableError` -> `RoutingFailureEngine`; a rollout that failed -> one `PodWaitingReasonsInNode`, and
  `ErrImagePull`/`ImagePullBackOff` -> `RoutingFailureImagePull`, else `RoutingFailureNotReady`; a wait that failed ->
  `NotReady`; the probe with no answer in 30 s -> `RoutingFailureNoAnswer`; the caller's deadline -> `NotReady`
  wrapping `context.DeadlineExceeded` (never compensated, E10). Cause: the stage words + the kubectl line through
  `netproxy.ContainerForward().Redactor()` then `logredact.Line`. The log line `INFO [kind] create <name>: Gateway API
  installed in <d>` on success.
- `probeRoutingPort`: `GET http://127.0.0.1:<port>/`, any HTTP status = answered, 1 s apart, 30 s; transport
  `netproxy.NewTransport(noProxy)`; skipped when the engine's ports are not local (seam).
- **G15** (`TestAManifestIsAppliedInANodeFromOneCallSite`): `docker.ApplyInNode` is called by `installRouting` only,
  and its manifest argument is a field of a `clusterrouting.Step` (static read, like G11a, exceptions map with reason).

Tests (stubs: `fakecli` for the tool, seams `applyInNode`, `waitInNode`, `rolloutInNode`, `podReasons`,
`routingProbe`, `readRoutingNodes`):
- golden native config: 1 CP + GatewayAPI -> two mappings `127.0.0.1` TCP; 1 CP + 1 worker -> only the CP has them;
  profile ports first, routing after; several CPs -> refused; None -> every existing golden byte for byte.
- order of calls: CRDs apply, Established on `CRDNames()`, controller apply, rollout, class+Gateway apply, Accepted,
  Programmed, probe; each manifest the one of `clusterrouting`, node ID the one with the mapping.
- each failure stage -> its `RoutingFailure`, `cluster.ClusterLeft` true, nothing deleted (no `delete` argv), the
  kubeconfig untouched (FIFO at its path, as `TestStopAndStartNeverTouchTheKubeconfig`).
- cancel during apply / wait / probe -> `cluster.Interrupted(err)` true; deadline -> not interrupted, DeadlineExceeded.
- tool wait timeout -> `ClassTimeout`, no install call; `secureCreated` failure -> no install call.
- mode not offered -> refused before `get clusters` (no tool call).
- S9 extended: a proxy credential is in no argv, stdin of the tool, manifest, `Error()`, `UserMessage()`, `LogText()`.
- `assertNeutral` on every error; G10 unaffected (`internal/kind` out of scope), `TestNoFunctionOfTheBackendSpellsALifecycleVerbOfTheEngine` green (no `exec` literal here).
- `CheckBackend` on the real backend (fixtures) still green.
Done when: `go test ./internal/kind/... ./internal/engineguard/...` green, `mise run test-windows` packages compile.

## Step 5. The form, the run and what the view says (`internal/ui/clusters`) — depends on 1 (works on the Fake); parallel with 4

Files: `create_form.go`, `create_form_render.go`, `create_checks.go`, `create_ports.go`, `create_run.go`,
`jobs.go` (bilan, `failureLine`), `help.go`; tests `create_routing_form_test.go`, `create_routing_checks_test.go`,
`create_routing_run_test.go`, `create_routing_bilan_test.go`, width/window/help/key-set test updates.

- Fields: `fieldRouting` after `fieldKubernetes`, then `fieldHTTPPort`, `fieldHTTPSPort` (present only when the mode
  is not None), `fieldName`, `fieldCreate`. `routingStep()` (Rule 130, one computation for header `←→ Change
  routing`, handler and dim note): greyed with `cluster.RoutingRefusal` of the next value or `reasonRoutingOne` when
  the backend offers none. A profile change resets the mode to None and the ports to the defaults (`resetFields`).
  The ports are `textinput` (digits, `CharLimit` 5); `InEditMode` true on them; a paste goes to the focused field.
- `confirmedCreation.routing`; `confirm` copies it; `runCreationCmd` sets `Request.Routing` and uses
  `createTimeoutFor(routing)` (seam `createContext` takes the timeout).
- Checks: `ProfileChecksMsg` gains `Table []ports.Listener`, `TableRead bool`; `readSocketTable` also reads when
  `caps.Routings` is not empty. In Update (pure): `routingWarnings()` = `Routing.Warnings(effective, RoutingChecks{
  portHolderOf(snapshot), prereq.Host.Rootless})`, appended after the variant's warnings (host first, unchanged
  partition), counted on the button. `createStep`: the variant's refusal, then the first `ValidateRouting` fault.
- Summary (`What will be created`), only when Gateway API: `Gateway API › v1.7.1 (Standard), Traefik v3.8.3`,
  `Image › <ControllerImage>` (+ `, through registry docker.io of the profile` when one is listed), `Routes › 127.0.0.1:8080
  HTTP, 127.0.0.1:8443 HTTPS (for a certificate you configure)`, and the `Time` line gains the added time. All data
  through `components.Printable`, hard-wrapped, never shortened.
- Bilan (`handleCreated`): `cluster.RoutingOf(err)` -> Error `Cluster 'dev' is ready but Gateway API is not
  installed — <why>` (name cut so `<why>` survives 80 columns; fact first), cursor onto the row, list read again.
  `failureLine` says the same sentence for a remembered failure whose Detail is a routing sentence
  (`cluster.IsRoutingFailedMessage`), as `leftoverSentence` does for `MsgCancelLeftover`. Success: unchanged.
- `RoutingFailureNoAnswer`: Gateway API is installed; the bilan and the failure line say the HTTP port did not
  answer, never `is not installed`.
- The tool's wait expires (`ClassTimeout`, `ClusterLeft`) with Gateway API chosen: the install is skipped, so the
  end-of-run message says Gateway API was not installed.
- Help: the field, the ports, `127.0.0.1` only, the HTTPS port and the user's certificate, retry = `D` then create,
  `K` in `:jobs` during the install = a cancelled creation.

Tests:
- None by default; ←→ cycles None/Gateway API; port fields appear/disappear; ↑↓ skip them under None; key set of the
  form unchanged between states of one mode (Rule 130 test).
- profile with node port 80 -> `←→` greyed with `ReasonRoutingNodePorts`, enter on it says it at Warn.
- `8080`/`8080`, `0`, `99999`, `abc`, a profile host port -> Create greyed with the reason; after enter on Create the
  field is underlined (`StyleInvalidField`) and the footer says it at Error; fixed -> lit again.
- snapshot holds 8080 -> the held-port sentence, word for word the profile's; the socket reader is called only in the
  Cmd (count before/after), once per opening, also when no profile publishes a port.
- rootless known + port 80 -> the Warn; unknown -> none.
- the Fake receives `Routing{GatewayAPI, 8080, 8443}` for each workers/Kubernetes variant; None -> the zero Routing,
  and the request equals today's (golden).
- Fake `RoutingErr` -> the Error sentence at 80x24 with a 20-cell name keeps `<why>`; `:jobs` item failed with the
  UserMessage; `failureLine` repeats it until read; never `is ready — Y copies`.
- `HoldCreate` + cancel during the create -> compensation as today (`Undone`), with routing on.
- width 80x24: the summary entries fit; window hints count the new stops.
Done when: package tests green under `-race`; the activity guard and G10 green.

## Step 6. Router, canary, cancellation end to end (`internal/app`, `internal/ui/clusters`) — depends on 5 (and 4 for the canary through kind)

Files: `internal/app/cluster_create_routing_test.go`, `internal/ui/clusters/canary_create_routing_test.go`,
`internal/kind/canary_routing_test.go`.
- Router: `N`, choose Gateway API, Create, through `clustertest.Install`; the checks message routed off screen.
- Canary (`canary.Home`): a dedicated kubeconfig (FIFO, then a file whose client key holds `canary.Value`) and a
  `~/.kube/config` holding it; proxy credentials holding a second canary. Walk N -> Gateway API -> Create -> failure
  and success bilans. Assert: no canary on any surface (body, footer, header, help, log, run, messages, argv, the
  stdin of the tool, the manifests sent), the files' mode/mtime/atime unchanged, `~/.kube/config` bytes unchanged.
Done when: green under `-race`.

## Step 7. Lab contract, fixtures (`internal/kind`) — depends on 0 and 4

Files: new `gateway_contract_test.go`; `contract_support_test.go` (`clusterArgvRule` accepts the routing ports
on stdin for role `g`), `recorded_replay_test.go` (scenario `create-gateway`), fixtures (+4), `tools/engine-vms/README.md`.
`TestContractClusterGatewayAPI`, role `g`, one CP + one worker, through `Backend.Create` with `Routing{GatewayAPI,
18080, 18443}`:
1. GatewayClass Accepted, Gateway Programmed (address 127.0.0.1), no Service of type LoadBalancer in any namespace.
2. the user page's example (`testdata/example-app.yaml`, `example-httproute.yaml`) applied in the node -> 200 on
   `127.0.0.1:18080` with its host name.
3. the TLS example: a self-signed certificate made by the test, a `kubernetes.io/tls` Secret, `example-tls-gateway.yaml`
   -> 200 on `127.0.0.1:18443`, the certificate served is the test's.
4. `Stop` then `Start` -> the route answers again within 90 s.
5. `Delete` -> no container, volume or network of the cluster left (engine `ps -a`, `volume ls` by label).
Record: Docker and Podman, N and N-1 (`mise run cluster-contract:record`); `TestTheRecordedCampaignIsWhole`: 14
scenarios, 56 files, the 52 existing unchanged. Done when the four runs pass and fixtures are committed.

## Step 8. Documentation and decision — depends on 5 and 7

- `docs-site/docs/reference/clusters.md`: "Gateway API" section: what is installed (versions, image, namespace,
  Gateway `default/traefik`), the ports, the example app + HTTPRoute, the TLS example (listener port **443**, not the
  host port; Secret in `default`), what DevDesk never does (no certificate, no HTTPS listener, no uninstall, no
  update, no existing cluster), failure = `D` then create, mirrors, limits (not run on Windows, macOS, WSL2, arm64,
  SELinux; no Gateway API with several control planes; Docker rootless not detected; controller reads Secrets cluster wide;
  node ports reachable from the node network). `docs_page_routing_test.go`: the YAML blocks equal `testdata/`, the
  versions equal the constants, the sentences quoted equal the code.
- `docs/architecture/clusters.md`: "Profiles" (routing rules), "`Create`" (phase 14, `installRouting`, G15),
  "Error classes" (`ClassRoutingFailed`), the form, the contract; `network.md`: N1 moved to `nodeKubectl`, the in-node
  kubectl family, the loopback probe in the netproxy guard; `docs/testing/clusters.md`: a note "Tests and Gateway API".
- `docs/backlog.md`: D257 (draft below). `.claude/CLAUDE.md`: one clause in the `:clusters` bullet.

## Parallelism

0 || 1 || 2 || 3 -> 4 (needs 1, 2, 3); 5 (needs 1) || 4 -> 6 (needs 5, 4) ; 7 (needs 0, 4) -> 8.
PR A: 1, 2, 3, 4, 7. PR B: 5, 6, 8.

## Security review

Steps 3 (a new in-node command family, stdin into a node with the admin kubeconfig, guard N1 moved), 4 (what is
applied, G15, the install's errors and logs, the loopback HTTP probe and the netproxy guard, cancellation and
compensation), and the manifests of step 2 (RBAC: Secrets list/watch cluster wide; hostPort; pod sysctl).

## Draft decision (for the archivist) — D257

**D257 — A cluster can be created with Gateway API: the backend installs pinned Gateway API CRDs (v1.7.1 Standard) and
one Traefik controller (v3.8.3, by digest) from manifests embedded in DevDesk, applied inside the node with the node's
admin kubeconfig; ports on 127.0.0.1 only; an install that fails leaves the cluster and says so. DEVDESK-1076, 2026-12-28.**
- Decision: (1) a form choice, never saved, `None` the default and byte-for-byte today's creation; (2) the install
  runs in `Backend.Create` after the kubeconfig is private; (3) host ports (8080, 8443 by default, editable) -> node
  80/443 on the control plane (one only: several are refused); no node label, no Service, no LoadBalancer;
  (4) one in-node command site (N1) and one apply site (G15), embedded manifests checksum-pinned; (5) a failure after
  the cluster exists is `ClassRoutingFailed` (cluster left, fixed reason, cause in the log), retry = delete and create;
  a cancellation is compensated as any creation; (6) DevDesk creates no certificate and no HTTPS listener.
- Alternatives rejected: a NodePort Service (uses NodePort range, measured equal, one more object); a host
  `kubectl` and kubeconfig (DevDesk never reads the dedicated one); downloading manifests (offline, pinning); deleting
  the cluster on install failure (the story keeps it); re-apply on retry (not measured).
- Limits: Docker Desktop (Windows, macOS), WSL2, arm64, SELinux not run; no Gateway API with several control planes;
  Docker rootless not detected; a bump of Traefik or the CRDs re-pins three files and the contract.

## Risks and irreversible points

- **Pinned third-party artefacts.** A Traefik or CRD bump is a manual procedure (README of `manifests/`, contract
  re-run); a stale pin ages without a CVE signal. Net: the contract at each bump of the cluster tool.
- **hostPort is a runtime assumption.** The single-node stop/start is not measured (step 7.4).
- **Unmeasured failure texts.** The image-pull reason words come from step 0 C; until measured, a pull failure says
  `it did not become ready in time`.
- **Binary size +1.2 MB**, repository +1.2 MB per bump.
- **Irreversible**: the names created in the cluster (`devdesk-traefik`, `GatewayClass traefik`, `default/traefik`) become a user contract (their routes name `traefik`); DEVDESK-1079 must
  keep them. The class `ClassRoutingFailed` value is appended and stable.

## User decisions (2026-12-28) — they override anything above

1. A profile publishing node port 80/443, or a host port equal to one of the two port fields, is **refused**.
2. A profile with several control planes: **Gateway API is greyed with a reason**. No node label, no selector through the native config; drop the two-control-plane measure from step 0.
3. A port below 1024 on a rootless engine: **warning only**.
4. **Two PRs.** PR A: steps 1–4 and 7. PR B: steps 5, 6 and 8.
5. The default HTTP port on the host is **8081**, not 8080 (8080 is DevDesk's default `network.proxy_port`). HTTPS stays 8443.
