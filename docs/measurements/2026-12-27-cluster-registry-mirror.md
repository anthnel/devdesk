# Registry directories on cluster nodes, without a runtime patch (OC-90 step 0, DEVDESK-993)

Measured on 2026-12-27 on the lab of `tools/engine-vms` (Incus, VMs `dd-docker` and `dd-podman`, 2 vCPU, 3 GiB,
Ubuntu 24.04), each VM restored to its `clean` snapshot first and again at the end. No product code.

## Verdict: GO

The 8 pinned node images and both engines read a per-host directory bind-mounted read-only under
`/etc/containerd/certs.d`, with no configuration patch. Several behaviours around the mount contradict or complete
the plan (last section); none of them blocks it.

| Configuration | Engine | Tool | A: images | B: read without patch | C: real mirror |
|---|---|---|---|---|---|
| Docker N, rootful | 29.10.1 | 0.33.0 | 8 of 8 | pass | pass |
| Docker N-1, rootful | 28.5.2 | 0.32.0 | not repeated | pass | not run |
| Podman N, rootless | 6.2.1 | 0.33.0 | not repeated | pass | pass |
| Podman N-1, rootless | 5.8.11 | 0.32.0 | not repeated | pass | not run |

## A. Node images (on `dd-docker`, no cluster)

```bash
docker run --rm --network none --entrypoint containerd <image> --version
docker run --rm --network none --entrypoint sh <image> -c 'grep -n -i -E "^version|config_path|mirrors|^imports|registry" /etc/containerd/config.toml;
  sha256sum /etc/containerd/config.toml; ls -laR /etc/containerd; ls -laR /etc/containerd/certs.d /etc/docker/certs.d'
```

| Image (digests of `versions.env`) | containerd |
|---|---|
| v1.37.0, v1.36.4, v1.35.8, v1.34.11 (line N) | v2.3.4 |
| v1.36.1, v1.35.5, v1.34.8, v1.33.12 (line N-1) | v2.3.1 |

Identical on the 8:

- `/etc/containerd/config.toml`, sha256 `8dcf97aade36701dd1051198754f390361426bb03ce3547c4753eb44f51286a6`,
  `version = 2`, no `config_path`, no `mirrors`, no `imports`.
- `/etc/containerd/certs.d` and `/etc/docker/certs.d` do not exist.
- The entrypoint edits `config.toml` with two `sed` (`restrict_oom_score_adj`, `snapshotter`) and names neither
  `certs.d` nor `config_path`.
- `containerd config dump` prints `config_path = ''`: the dump does NOT show the default applied at run time.

## B. Read without a patch (1 control plane + 1 worker, made with the tool and a hand-written configuration)

Five directories mounted read-only on both nodes: `ddc-probe.invalid` (directory `0700`, `hosts.toml` `0600`),
`mirror.ddc.invalid_5000_`, `docker.io`, `ddc-ca_5000_`, `ddc-tls_5000_`. The `hosts.toml` of the first two:

```toml
server = "http://127.0.0.1:9"
[host."http://127.0.0.1:9"]
  capabilities = ["pull","resolve"]
```

The same raw lines on each node of the four configurations:

```
pull ddc-probe.invalid/p:1        -> dial tcp 127.0.0.1:9: connect: connection refused
pull mirror.ddc.invalid:5000/p:1  -> dial tcp 127.0.0.1:9: connect: connection refused
pull control.ddc.invalid/p:1      -> dial tcp: lookup control.ddc.invalid on ...:53: no such host     (no directory: control)
touch: cannot touch '/etc/containerd/certs.d/ddc-probe.invalid/x': Read-only file system
```

- The engine's `inspect` shows the five mounts `rw=false` on both nodes.
- The `host_port_` directory name is the one read for `host:5000`.
- Rootless Podman: the user's files appear as uid 0 in the node, and the `0600` `hosts.toml` in the `0700`
  directory is read.
- **`crictl info | grep -i configPath` returns nothing** (containerd 2.3: `.config` holds no image or registry
  keys), and the journal does not print it at the default log level. The plan's check does not work. The effective
  directory was seen once, on Docker N, v1.37.0, after setting containerd's log level to `debug` in a node:

```
level=debug msg="loading host directory" dir=/etc/containerd/certs.d/ddc-dbg.invalid
```

- A cluster made without mounts has no `certs.d` in its node: the tool writes nothing there.
- Line N only, both engines: after `stop` and `start` of the two nodes through the engine, the mounts and the four
  results above are the same.

## C. A real mirror (line N, Docker rootful and rootless Podman)

A pull-through registry (`registry:3`, `REGISTRY_PROXY_REMOTEURL=https://registry-1.docker.io`) on the tool's
network, named by `docker.io/hosts.toml` (`[host."http://ddc-mirror:5000"]`, `server =
"https://registry-1.docker.io"`). Digests resolved in the VMs, as `RepoDigests[0]` printed them:
`registry@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586` (Docker),
`registry@sha256:95c869e56b878d8b286aaac5ae39772c9ce0bb4fbfff740ab105ed4e3495f78e` (Podman),
`busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028` (1.37, both).

`kubectl run` of that busybox digest reached `Ready` on the worker, on both engines. The mirror's log, from the
worker's address, user agent `containerd/v2.3.4`, all `200`: `HEAD` then `GET` of the index manifest, `GET` of the
platform manifest, `GET` of the 2 blobs, each with `?ns=docker.io`.

TLS with a throwaway test CA (not in the node's trust store), both engines, `crictl pull` on both nodes succeeded and
the registry logged the requests:

- a directory holding only `ca.crt` (no `hosts.toml`);
- a directory with `hosts.toml` naming `ca = "ca.crt"` (relative path).

No negative control (the same pull without the CA) was run.

## D. Behaviour of the host directory (line N engine `--volume`, ownership and links on N-1)

| Case | Docker rootful | Podman rootless |
|---|---|---|
| `:` in the container path | refused, `too many colons` | refused, `incorrect volume format` |
| `:` in the host path (`/x/a: b`) | refused, `too many colons` | refused, `incorrect volume format` |
| host directory missing (engine, N) | **mounted; the engine creates it on the host, owned by root** | refused, `statfs ...: no such file or directory` |
| host directory missing (tool creating a cluster, N-1) | **exit 0, cluster created, `nope` now exists, `root root`** | exit 1, `podman run` fails with the same `statfs`, no cluster left |
| host path is a file | mounted as a file | mounted as a file |
| host path is a link to a directory | followed | followed |
| directory `0000` owned by the user (engine only) | readable in the container | readable in the container |
| directory `0700` owned by real root (engine only) | readable | **`Permission denied`** |
| link inside the directory to a host file outside it (engine only) | dangling: `No such file or directory` | dangling |

## Not measured

- Docker Desktop on Windows and macOS (no such machine in the lab); Windows paths.
- SELinux hosts and relabelling; AppArmor is what these VMs run.
- Rootful Podman.
- C (real mirror, TLS) on line N-1; A on the Podman VM.
- A mirror needing credentials or a header in `hosts.toml`.
- An IPv6 host, `_default`, `host:443` against `host`.
- An unreadable or file-typed directory through a pull of a real cluster (engine containers only).
- A change of `hosts.toml` on the host between two pulls (only a directory written inside a running node was read
  without a restart).

## Incidents

- The kubeadm first-creation flake happened on Podman N (succeeded on the second try).
- With one creation running on each VM at the same time, both N-1 creations failed twice in `wait-control-plane`
  (`context deadline exceeded`); each succeeded on the first try when run alone. Inferred: load of the Incus host.
- The `versions.env` inside the VM snapshots predates OC-97 (no `KIND_*_NODE_2` to `_4`): the repository's file was
  used.

## For the design

1. A missing directory is not "the nodes will not read it": on rootful Docker the creation succeeds AND creates a
   root-owned directory on the user's machine; on rootless Podman the creation fails. The Warn sentence of the plan
   is wrong for both, and a `Create anyway` on it has two different outcomes. To decide: an engine-neutral sentence,
   or a refusal.
2. The contract probe (plan step 6) must be behavioural (refused on `127.0.0.1:9`); it cannot read `configPath`.
3. A `:` in `config_dir` must be refused (or warned). The plan's step 4 test uses `/a: b` as a value that passes:
   the engine refuses it. `mounts[].host_path` has no such check today either (read in `internal/cluster/profile.go`;
   not run through DevDesk).
4. A link inside the directory that points outside it (a `ca.crt` linked to the system store, for example) dangles
   in the node. The `Lstat` of the directory cannot see it: the user page should say to copy the files.
5. The planned "permissions do not let you list it" Warn does not match what the node can read: rootful reads
   everything, and a `0000` directory of the user was readable on both. The case seen to fail is a directory of
   another user under rootless Podman.
