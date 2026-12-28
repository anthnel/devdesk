# Traefik as the Gateway API / Ingress controller of a local cluster (DEVDESK-1076 step 0)

Measured on 2026-12-28 on the lab of `tools/engine-vms` (VMs `dd-docker` and `dd-podman`, 2 vCPU, 3 GiB). No
product code. The manifests that ship are in `internal/clusterrouting/manifests/`.

## Verdict: GO

Traefik v3.8.3 (released 2026-12-17) served the Gateway API mode and the Ingress mode on rootful Docker and rootless
Podman, on the oldest (v1.33.12) and newest (v1.37.0) Kubernetes versions DevDesk offers.

| Kubernetes | Cluster tool | Docker | Podman (rootless) | Shape | Mode |
|---|---|---|---|---|---|
| v1.33.12 | 0.32.0 | 28.5.2 | 5.8.11 | 1 control plane + 1 worker | Gateway, TLS, stop/start, NodePort comparison |
| v1.37.0 | 0.33.0 | 29.10.1 | 6.2.1 | 1 control plane | Ingress, then Gateway on the same cluster |

The other two version/engine pairings were not run.

## Versions and artefacts

- **Traefik** image (multi-arch index, verified on the registry):
  `docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09`.
  Compressed layers: 64.7 MB (amd64, manifest
  `sha256:dcd30d229a11fabc2294845349b5a5b12b9d7a7a7fba5fde72c799394e1de56d`), 58.6 MB (arm64, not run). `crictl images`
  shows 64.7 MB. It is the only image the install adds.
- **Gateway API CRDs**: v1.7.1 (2026-12-18), **Standard** channel, `standard-install.yaml`, sha256
  `cf9ea2a1d53aec68bacc6cc47985cdd8143b6fb217ef6e6944693555acb67f54`. 10 CRDs plus a ValidatingAdmissionPolicy and
  its binding. Traefik 3.8.3 is built against and documents v1.7.0; v1.7.1 **worked** in every run. The experimental
  channel is not needed.
- RBAC of the Gateway mode: the ClusterRole Traefik publishes at tag v3.8.3, unchanged except its name. RBAC of the
  Ingress mode: written for this spike.
- `traefik/whoami:v1.11.0` is the test application only, not part of the install.

## Recommended setup (the one measured)

- Cluster: `extraPortMappings` on the control plane, `127.0.0.1:8080 -> 80` and `127.0.0.1:8443 -> 443`.
- Traefik: one Deployment (`Recreate`), pinned to the control plane (nodeSelector + toleration), `hostPort` 80 and
  443, entry points `:80` and `:443`, **no Service**. Non-root, all capabilities dropped, read-only root filesystem,
  pod sysctl `net.ipv4.ip_unprivileged_port_start=0`. Version check and anonymous usage off. No dashboard.
- `websecure` has `http.tls=true`.
- Gateway mode: `statusaddress.ip=127.0.0.1`; GatewayClass `traefik`; Gateway `default/traefik`, one HTTP listener
  on port 80, `allowedRoutes.namespaces.from: All`.
- Ingress mode: `ingressendpoint.ip=127.0.0.1`; IngressClass `traefik`, marked default.

## Measured

### Gateway API mode (both engines, both versions)

- GatewayClass `Accepted=True (Handled)`.
- Gateway `Accepted`, `ResolvedRefs`, `Programmed=True`, address `127.0.0.1`; listener the same, no error.
- No LoadBalancer Service exists, so none is Pending.
- HTTPRoute in `default`: `Accepted`, `ResolvedRefs=True`; 200 on `127.0.0.1:8080`.
- The ports listen on `127.0.0.1` only; a request to the VM's own non-loopback address on 8080 failed.

### User TLS without touching the controller (both engines)

- A `kubernetes.io/tls` Secret and a second Gateway in `default` with an HTTPS listener on **port 443** (the entry
  point's port, not the host port 8443) plus an HTTPRoute: 200 on `127.0.0.1:8443`, and the certificate served is the
  user's (checked with `openssl s_client`). It coexists with the HTTP Gateway.
- Listener port 8443 or 8080 (v1.33.12): `Accepted=False (ListenersNotValid)`, `Programmed=False (Invalid)`,
  listener `PortUnavailable: Cannot find entryPoint for Gateway: no matching entryPoint for port 8443 and protocol
  "HTTPS"`. The user documentation must say that listeners declare 80 and 443.

### Ingress mode (v1.37.0, both engines)

- IngressClass `traefik (default)`; Ingresses with no `ingressClassName` are served; status address `127.0.0.1`.
- Ingress without `tls`: 200 on 8080, and on 8443 too (because of `websecure.http.tls=true`).
- Ingress with `tls`: 200 on 8443 with the user's certificate, **and still 200 on plain HTTP 8080** (no redirect).

### Applying with the node's kubectl

- `docker|podman exec -i <control-plane> kubectl --kubeconfig=/etc/kubernetes/admin.conf apply --server-side -f -`,
  manifest on stdin, works for everything above, the CRDs included. No host kubectl and no host kubeconfig is used.
- A client-side `apply` of the Standard CRDs also exited 0 (v1.33.12). Server-side is still recommended: it writes
  no last-applied annotation, so its size limit does not apply.

### Readiness

Run in this order, each inside the node:

```
apply CRDs            -> kubectl wait --for=condition=Established crd --all --timeout=60s
apply controller      -> kubectl rollout status -n devdesk-traefik deploy/traefik --timeout=300s
apply class + gateway -> kubectl wait --for=condition=Accepted gatewayclass/traefik --timeout=120s
                         kubectl wait --for=condition=Programmed gateway/traefik --timeout=120s
host                  -> GET http://127.0.0.1:8080 answers 404
```

Ingress mode: the rollout, then the same 404. (`--all` on CRDs was used on a fresh cluster; product code should name
the CRDs.) The readiness probe is `/ping` on 8082.

Added install time, image **not** cached (includes the pull):

| Mode | Kubernetes | Docker | Podman |
|---|---|---|---|
| Gateway | v1.33.12 | 23 s | 52 s |
| Gateway | v1.37.0 (separate run) | 33 s | not run |
| Ingress | v1.37.0 | 29 s | 48 s |

With the image already in the node, the Gateway install took 8 s (Docker) and 14 s (Podman). Network speed decides
the pull time.

Traefik's log at its default level (ERROR) was empty 15 s after a Gateway install on v1.37.0 (Docker). The logs of
the other runs were only filtered for error lines, with a filter that colour codes could defeat.

### Multi-node, and stop/start (v1.33.12, both engines)

- The Traefik pod landed on the control plane (pinned), the test application on the worker; routes answered across
  nodes.
- Engine `stop` of both node containers (about 11 s), then `start`: HTTP and HTTPS answered again, about 28-30 s
  after the start, with nothing re-applied. The pod shows one restart. Port mappings unchanged.

### NodePort compared with hostPort

A NodePort Service (30080) with its own mapping (`127.0.0.1:8081`) also answered 200 on both engines.

| | hostPort (recommended) | NodePort |
|---|---|---|
| Objects | none besides the Deployment | one Service |
| Placement | pod must be on the mapped node | any node (by design; not measured, the pod was on the mapped node) |
| Node ports used | 80, 443 | two ports of the NodePort range, which user Services could want |

### Conformance report

[`traefik-traefik`, Gateway API v1.7](https://github.com/kubernetes-sigs/gateway-api/tree/main/conformance/reports/v1.7/traefik-traefik):
report for **v3.8.0** (not 3.8.3), Gateway API v1.7.0, experimental channel, dated 2026-11-18. Profiles HTTP, GRPC,
TLS and TCP: core and extended "succeeded", 0 failed, 0 skipped (HTTP: 40 core, 63 extended). Unsupported features
listed: `GatewayAddressRoutability`, `GatewayAddressRoutabilityCluster`,
`GatewayRouteHostnameIntersectionPrecedence`. No mesh or UDPRoute profile.

## Not measured

- Docker Desktop on macOS and Windows, WSL2, arm64, rootful Podman, SELinux.
- Several control planes; a profile that already maps node port 80/443 or host port 8080/8443; host ports already
  taken (classification of the failure).
- Install behind a proxy, with a private registry mirror, or offline.
- Stop/start of a single-node cluster, of an Ingress-mode cluster, or on v1.37.0; a host reboot.
- GRPCRoute, TLSRoute, TCPRoute, UDPRoute, WebSocket; a Secret in another namespace (ReferenceGrant).
- Ingress to Gateway switch as a product feature (it was done by deleting the objects, which proves nothing about
  an upgrade), and a Traefik or CRD upgrade.
- Re-applying the manifests on a cluster that already has them.

## Incidents

- The known `kubeadm` `wait-control-plane` flake of the lab hit many first creations, before anything of this spike
  was installed. The two-node Docker
  creation on v1.33.12 failed six times in a row (three runs of two attempts) before it succeeded on the next.
- Both VMs were restored to `clean` (line N) for the v1.37.0 runs, then restored again to `clean` on line N-1, the
  line they were found on, and left running. This drops images cached by earlier campaigns.

## Open points for the design

1. With several control planes, pin Traefik to the node that carries the mapping (a label), not to any control plane.
2. Decide what happens when a profile already declares node port 80/443 or one of the host ports.
3. Ingress mode serves TLS Ingresses on plain HTTP too. Accept and document, or add a redirect.
4. An install failure after the cluster was created: keep the cluster and report, or delete it. A retry needs
   re-apply to be measured.
5. The install is a new use of engine `exec` with stdin; check it against the engine guards of the tests.
6. The CRD file is large to embed and must be re-pinned with each Traefik bump.

## Complement (step 0 of the plan): registry mirror, pull failure, CRD waits

Measured on 2026-12-28, line N only: rootful Docker 29.10.1 and rootless Podman 6.2.1, cluster tool 0.33.0, node
v1.37.0, one control plane, both VMs restored to `clean` first and left on line N-1 afterwards. Gateway API manifests of
the spike, controller nodeSelector unchanged. The two-control-plane measure was dropped (user decision).

Setup: a pull-through `registry:3` (digests of `2026-12-27-cluster-registry-mirror.md`) on the tool's network, named by
a `docker.io/hosts.toml` in a directory mounted read-only on the node, as in OC-90. After the creation, the node's
default routes (IPv4 and IPv6) were deleted: `registry-1.docker.io` was then unreachable from the node. The mirror kept
its own Internet access.

### Measured

**Traefik through the mirror, node without Internet (both engines): pass.** The mirror logged, from `containerd/v2.3.4`,
all `200` with `?ns=docker.io`: `HEAD` and `GET` of the index by the pinned digest, `GET` of the amd64 manifest, then
the blobs. Then the rollout, `Accepted`, `Programmed`, and `404` on `127.0.0.1:8080`. `crictl images` shows 64.7 MB.

- Podman: the mirror is named by its container name in `hosts.toml`; it resolves with the route deleted.
- Docker: with the route deleted the node did **not** resolve the mirror's container name (its `resolv.conf` named a
  server outside the node network). `hosts.toml` was changed to the mirror's IP address while the node was running; the
  next pull used it, with no restart. Whether the name resolved before the cut was not read on Docker. This is a
  property of cutting the route this way, not of the mirror setup of OC-90 (which used the name, route intact).

**CRD waits by name (both engines).** Right after `apply --server-side`,
`kubectl wait --for=condition=Established --timeout=60s crd/<name> ...` with the ten names exits 0, one line per CRD:

```
customresourcedefinition.apiextensions.k8s.io/gateways.gateway.networking.k8s.io condition met
```

A name that does not exist fails at once (exit 1, no wait for the timeout), alone or next to an existing name:

```
Error from server (NotFound): customresourcedefinitions.apiextensions.k8s.io "ddprobe.absent.example.org" not found
```

**An image pull that fails (mirror stopped, node cut).**

`kubectl -n devdesk-traefik rollout status deployment/traefik --timeout=90s` exits 1. It never names the image or the
cause; its last lines are:

```
Waiting for deployment "traefik" rollout to finish: 0 of 1 updated replicas are available...
error: timed out waiting for the condition
```

`get pods -o jsonpath={.items[*].status.containerStatuses[*].state.waiting.reason}`, read every 2 s, printed: empty,
then `ContainerCreating`, then `ErrImagePull` and `ImagePullBackOff` **alternating**. `ErrImagePull` appeared after 4 to
8 s. Read once after the timeout it was `ImagePullBackOff` on both engines, but either word can be read. Both must map to
the image reason. `get pods` shows the same word in `STATUS` (`0/1  ImagePullBackOff`).

`state.waiting.message` and the `Failed` event carry the registry URL and the resolver address (one line, shortened
here; `[REDACTED]` is written by containerd itself):

```
Back-off pulling image "docker.io/library/traefik:v3.8.3@sha256:1b619d8d...0a09": ErrImagePull: failed to pull and unpack image "...": failed to resolve reference "...": failed to do request: Head "http://<mirror>:5000/v2/library/traefik/manifests/sha256:1b619d8d...0a09?ns=%5BREDACTED%5D": dial tcp: lookup <mirror> on <resolver>:53: <error>
```

`<error>` was `server misbehaving` (Podman) and `dial udp <resolver>:53: connect: network is unreachable` (Docker).
Event reasons seen: `Scheduled`, `Pulling`, `Failed` (messages `Failed to pull image ...`, `Error: ErrImagePull`,
`Error: ImagePullBackOff`), `BackOff`.

**A digest that does not exist (mirror up, rootless Podman).** Same two waiting words. The message differs:

```
... ErrImagePull: rpc error: code = NotFound desc = failed to pull and unpack image "...": failed to resolve reference "...": docker.io/library/traefik@sha256:000...000: not found
```

The words alone do not tell "not found" from "registry unreachable".

**Recovery without re-apply.** Once the mirror answered again, the failing Deployment pulled the image (at a back-off
retry, or at once when its pod was deleted) and the rollout succeeded.

### Not measured

- Line N-1, and any Kubernetes version but v1.37.0, for this complement.
- A mirror without Internet access (preloaded registry), a mirror with credentials or TLS.
- A stopped mirror while the node keeps its Internet access (whether the pull then falls back to `server`).
- A missing digest on Docker with a reachable mirror.
- How long a pod takes to retry by itself once the registry is back; pull time through a mirror (both runs mixed it
  with the back-off).
- Waiting reasons of an init container or of other causes (`InvalidImageName`, `CreateContainerError`...).

### Incidents

- The first creation of each engine failed (the known `kubeadm` flake); the second succeeded.
