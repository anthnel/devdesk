# Traefik as the Ingress controller of a local cluster (DEVDESK-1079 step 0)

Measured on 2026-12-29 on the lab of `tools/engine-vms` (`dd-docker` rootful, `dd-podman` rootless, 2 vCPU, 3 GiB
each). No product code. Manifests applied by hand with the control plane's `kubectl apply --server-side -f -`.

## Verdict: GO, with one change to the plan's RBAC

Traefik v3.8.3 needs `nodes` `list`/`watch`, which the plan did not list. Without it the rollout **succeeds** and the
loopback probe gets its 404, but nothing is ever routed (404 everywhere, no Ingress address), and the log repeats
`nodes is forbidden`. Seen on rootless Podman, v1.37.0. Neither the rollout nor the probe can catch this: the
contract must assert a 200 through an Ingress. With the rule added, A to E pass on the four runs.

`--providers.kubernetesingress.disableClusterScopeResources=true` was not tried as an alternative: it also stops the
IngressClass lookup.

| Cluster tool | Kubernetes | Engine | Install seconds (image not cached) | Route back after `start` |
|---|---|---|---|---|
| 0.33.0 | v1.37.0 | Docker 29.10.1 | 50 | 46 s |
| 0.33.0 | v1.37.0 | Podman 6.2.1 rootless | 32 | 26 s |
| 0.32.0 | v1.33.12 | Docker 28.5.2 | 45 | 34 s |
| 0.32.0 | v1.33.12 | Podman 5.8.11 rootless | 39 | 44 s |

Each cluster: 1 control plane + 1 worker, `127.0.0.1:8081 -> 80`, `127.0.0.1:8443 -> 443`.

## Args and annotation to use

Controller args, in order (the Gateway API ones with `asDefault` added and the provider replaced):

```
--global.checknewversion=false
--global.sendanonymoususage=false
--entrypoints.web.address=:80
--entrypoints.web.asDefault=true
--entrypoints.websecure.address=:443
--entrypoints.websecure.http.tls=true
--ping=true
--ping.entrypoint=ping
--entrypoints.ping.address=:8082
--providers.kubernetesingress=true
--providers.kubernetesingress.ingressendpoint.ip=127.0.0.1
```

TLS Ingress annotation: `traefik.ingress.kubernetes.io/router.entrypoints: websecure`.

## Measures (identical on the four runs)

- Empty controller: 404 on 8081 and on 8443.
- **A.** Ingress without `tls`, without annotation: 200 on 8081. On 8443: TLS handshake, certificate
  `CN=TRAEFIK DEFAULT CERT`, 404, with and without SNI.
- **B.** Secret `whoami-tls` (self-signed, made on the VM) and the annotated TLS Ingress: 200 on 8443, served leaf
  SHA-256 equal to the user's; 404 on 8081 for that host. Deployment `metadata.generation` (1), pod UID and restart
  count (0) unchanged.
- **B, without the annotation:** the same TLS Ingress gives **404 on 8443 and 200 on plain HTTP 8081**. The annotation
  is therefore required, not optional: a user who omits it serves the route in clear text only. The user
  documentation must say so.
- **C.** `ingressclass/traefik (default)`; an Ingress without `ingressClassName` gets the class `traefik`, is served,
  and shows ADDRESS `127.0.0.1`. (The API server writes the default class into the object at creation.)
- **D.** Engine `stop` of both node containers (11 to 12 s; no answer while stopped), then `start`: HTTP 200 again in
  the time of the table, the annotated TLS route 200 on 8443 too, nothing re-applied, one pod restart.
- **E.** No Service of type `LoadBalancer` (only `default/kubernetes`, `default/whoami`, `kube-system/kube-dns`).
  Traefik log empty at its default level (ERROR) after the install, and after the restart.

## Manifests tried

Apply order: IngressClass (no wait), controller, `kubectl rollout status -n devdesk-traefik deploy/traefik
--timeout=300s`. The Deployment is the one of `traefik-v3.8.3-gateway.yaml` except for the args.

### `ingressclass.yaml`

```yaml
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata:
  name: traefik
  annotations: {ingressclass.kubernetes.io/is-default-class: "true"}
spec:
  controller: traefik.io/ingress-controller
```

### Controller

```yaml
apiVersion: v1
kind: Namespace
metadata: {name: devdesk-traefik}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: traefik, namespace: devdesk-traefik}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: devdesk-traefik-ingress}
rules:
  - apiGroups: [""]
    resources: [namespaces, nodes, services, secrets]
    verbs: [list, watch]
  - apiGroups: [discovery.k8s.io]
    resources: [endpointslices]
    verbs: [list, watch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses, ingressclasses]
    verbs: [list, watch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses/status]
    verbs: [update]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: devdesk-traefik-ingress}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: devdesk-traefik-ingress}
subjects: [{kind: ServiceAccount, name: traefik, namespace: devdesk-traefik}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: traefik, namespace: devdesk-traefik}
spec:
  replicas: 1
  strategy: {type: Recreate}
  selector: {matchLabels: {app: traefik}}
  template:
    metadata: {labels: {app: traefik}}
    spec:
      serviceAccountName: traefik
      # The ports 80 and 443 are mapped on the control plane only.
      nodeSelector: {node-role.kubernetes.io/control-plane: ""}
      tolerations:
        - {key: node-role.kubernetes.io/control-plane, operator: Exists, effect: NoSchedule}
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
        sysctls:
          - {name: net.ipv4.ip_unprivileged_port_start, value: "0"}
      containers:
        - name: traefik
          image: docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09
          args:
            - --global.checknewversion=false
            - --global.sendanonymoususage=false
            - --entrypoints.web.address=:80
            - --entrypoints.web.asDefault=true
            - --entrypoints.websecure.address=:443
            - --entrypoints.websecure.http.tls=true
            - --ping=true
            - --ping.entrypoint=ping
            - --entrypoints.ping.address=:8082
            - --providers.kubernetesingress=true
            - --providers.kubernetesingress.ingressendpoint.ip=127.0.0.1
          ports:
            - {name: web, containerPort: 80, hostPort: 80}
            - {name: websecure, containerPort: 443, hostPort: 443}
          readinessProbe:
            httpGet: {path: /ping, port: 8082}
            periodSeconds: 2
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: [ALL]}
          resources:
            requests: {cpu: 50m, memory: 64Mi}
```

### TLS Ingress (test)

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: whoami-tls
  namespace: default
  annotations: {traefik.ingress.kubernetes.io/router.entrypoints: websecure}
spec:
  tls:
    - hosts: [secure.localhost]
      secretName: whoami-tls
  rules:
    - host: secure.localhost
      http:
        paths:
          - {path: /, pathType: Prefix, backend: {service: {name: whoami, port: {number: 80}}}}
```

The plain Ingress is the same without `annotations` and `tls`, host `whoami.localhost`. The application is
`internal/clusterrouting/testdata/example-app.yaml`.

## Not measured

Docker Desktop, WSL2, arm64, rootful Podman, SELinux, a proxy, a registry mirror, several control planes, a host
reboot, a Secret in another namespace, `disableClusterScopeResources`.

## Incidents

The known `kubeadm` `wait-control-plane` flake of the lab made 5 or 6 creations fail before each success, before
anything of this measure was installed; one Docker run on v1.37.0 failed 6 of 6 and was run again. The VMs were
restored to `clean` before every run (this drops their cached images), and left running on line N-1, as found. Each
lab cluster was deleted.
