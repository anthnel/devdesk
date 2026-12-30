# Embedded manifests of the routing installs

Applied inside the node of a new cluster, in the order of `Plan(KindGatewayAPI)` or `Plan(KindIngress)`.

| File | Source | Licence |
|---|---|---|
| `gateway-api-v1.7.1-standard-install.yaml` | `standard-install.yaml` of the release v1.7.1 of `kubernetes-sigs/gateway-api`, unchanged | Apache-2.0 |
| `traefik-v3.8.3-gateway.yaml` | written for DevDesk; its ClusterRole is the one of `traefik/traefik` at tag v3.8.3, renamed | MIT |
| `gateway.yaml` | written for DevDesk | that of DevDesk |
| `traefik-v3.8.3-ingress.yaml` | written for DevDesk, its ClusterRole included | that of DevDesk |
| `ingressclass.yaml` | written for DevDesk | that of DevDesk |

SHA-256:

```
cf9ea2a1d53aec68bacc6cc47985cdd8143b6fb217ef6e6944693555acb67f54  gateway-api-v1.7.1-standard-install.yaml
a8d72168d0784fe09a2743bf251e343db904b6262c4eb3b656477cbf4c4a411d  gateway.yaml
1098bc9e5fdb1a481f9d86dd33bf00cde0ea511514a3be50138a8f9f9682f747  ingressclass.yaml
a5f6b315f402a40a77c48a9b65faf660b3e59da14a0257f49d80ab1cb437fb3b  traefik-v3.8.3-gateway.yaml
f61602778c404e770c1f55959654d63c0af4d853b40524f18e293f358a65919f  traefik-v3.8.3-ingress.yaml
```

The image is pinned by the digest of its multi-arch index:
`docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09`.

## What Traefik can read

Both ClusterRoles let the controller read **all Secrets of the cluster**, in every namespace: a `Gateway` listener or an
`Ingress` takes its certificate from a Secret. Whoever takes over the Traefik pod can read them all.

## The Ingress ClusterRole

Traefik publishes no file for it: it is written here, so a bump has nothing upstream to compare it with.

| API group | Resources | Verbs |
|---|---|---|
| core | `namespaces`, `nodes`, `services`, `secrets` | list, watch |
| `discovery.k8s.io` | `endpointslices` | list, watch |
| `networking.k8s.io` | `ingresses`, `ingressclasses` | list, watch |
| `networking.k8s.io` | `ingresses/status` | update |

Without `nodes`, the rollout succeeds and nothing is routed (`docs/measurements/2026-12-29-cluster-ingress.md`).

## Bumping a version

1. Download the new `standard-install.yaml` from the release page, unchanged, and rename the file.
2. For Traefik, take the digest of the image index from the registry, and compare the ClusterRole with the one
   published at the new tag. The Ingress ClusterRole is checked by measuring an `Ingress` that answers.
3. Update the constants of `gateway.go`, the pins of `pin_test.go`, this table and the checksums.
4. Measure the install on the lab (`docs/measurements/2026-12-28-cluster-gateway-api.md` and
   `2026-12-29-cluster-ingress.md` say what was measured).
