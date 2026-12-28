# Embedded manifests of the Gateway API install

Applied inside the node of a new cluster, in the order of `GatewayAPIPlan`.

| File | Source | Licence |
|---|---|---|
| `gateway-api-v1.7.1-standard-install.yaml` | `standard-install.yaml` of the release v1.7.1 of `kubernetes-sigs/gateway-api`, unchanged | Apache-2.0 |
| `traefik-v3.8.3-gateway.yaml` | written for DevDesk; its ClusterRole is the one of `traefik/traefik` at tag v3.8.3, renamed | MIT |
| `gateway.yaml` | written for DevDesk | that of DevDesk |

SHA-256:

```
cf9ea2a1d53aec68bacc6cc47985cdd8143b6fb217ef6e6944693555acb67f54  gateway-api-v1.7.1-standard-install.yaml
a8d72168d0784fe09a2743bf251e343db904b6262c4eb3b656477cbf4c4a411d  gateway.yaml
a5f6b315f402a40a77c48a9b65faf660b3e59da14a0257f49d80ab1cb437fb3b  traefik-v3.8.3-gateway.yaml
```

The image is pinned by the digest of its multi-arch index:
`docker.io/library/traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09`.

## What Traefik can read

Its ClusterRole lets the controller get, list and watch **all Secrets of the cluster**, in every namespace: a
`Gateway` listener takes its certificate from a Secret. Whoever takes over the Traefik pod can read them all.

## Bumping a version

1. Download the new `standard-install.yaml` from the release page, unchanged, and rename the file.
2. For Traefik, take the digest of the image index from the registry, and compare the ClusterRole with the one
   published at the new tag.
3. Update the constants of `gateway.go`, the pins of `pin_test.go`, this table and the checksums.
4. Measure the install on the lab (`docs/measurements/2026-12-28-cluster-gateway-api.md` says what was measured).
