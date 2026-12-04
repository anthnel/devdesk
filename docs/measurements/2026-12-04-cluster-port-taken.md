# The text of a creation whose host port is held, measured (kind 0.33.0 and 0.32.0, Docker and Podman)

Measurement note of 2026-12-04, made by hand on the engine test machines. It reproduces the complete stderr of `kind create cluster` when the
host port a profile publishes is already held, on the four configurations the project supports. The first measurement
(`2026-11-30-cluster-kind.md`, section 6) gave the engine's words of that failure in one sentence; this one gives the whole text, because
Docker's words differ from the ones that note reports.

Reading convention: **Measured** = observed, copied byte for byte from the recorded stderr. The identifiers of 64 hexadecimal characters
(the container the engine created, the endpoint it names, the volume of a Podman node, the digest of the node image in the printed command) are
replaced by `<64hex>`; nothing else is edited. The host and user names of the machines are not in the text.

## Conditions

| | |
|---|---|
| Docker | 29.10.1 (N) and 28.5.2 (N-1), rootful, with kind 0.33.0 and 0.32.0 |
| Podman | 6.2.1 (N) and 5.8.11 (N-1), rootless, with kind 0.33.0 and 0.32.0 |
| Cluster | one `control-plane` node named `ddprobe-pt-1`, one extra port mapping, host port 18081 on `127.0.0.1`, protocol TCP (the printed `run` command shows `--publish=127.0.0.1:18081:30081/TCP`) |
| Held port | 18081 on the loopback address was already held when the creation started (how it was held is not in the recorded files) |
| Command | `kind create cluster` for that cluster name and that profile, run by hand, `KIND_EXPERIMENTAL_PROVIDER` set to the engine (the stderr starts with the provider lines), one run per configuration; the exact command line is not in the recorded files |
| After the failure | the tool exits 1; no container is left (`ps` empty), no kubeconfig file exists, and a `kind delete cluster` of the same name exits 0 |

Durations of the failed `create`: 11.3 s (Docker N), 13.6 s (Docker N-1), 12.1 s (Podman N), 12.7 s (Podman N-1).

## What the four texts have in common

The tool exits 1. stderr ends with the `ERROR: failed to create cluster: command "<engine> run ..." failed with error: exit status <n>` line,
an empty line, and `Command Output:` followed by what the engine printed. The step `Preparing nodes` fails (`✗`) and `Deleted nodes:
["ddprobe-pt-1-control-plane"]` is printed before the `ERROR` line, so the node the engine could not publish is removed by the tool.

The host port of the API server is chosen by the tool at every run, and the printed command carries it as `--publish=127.0.0.1:<port>:6443/TCP` (`/tcp` on
Podman): 45445, 38831, 34469 and 42763 in the four texts below, and four other values in the texts recorded by the contract. That port is not part of
what the profile asked for (the profile's own publish, `18081:30081`, is the same in every run), so a recording fixes it (`Redaction.FixedAPIPort`) and a
comparison never depends on it. In the four texts the publish of the API server is the **last** `--publish=` of the command, after the profile's own, and the
recorder fixes only that one: a publish of the profile, even one whose container port were 6443, and any host port the request asks for stay as they are.

## Docker

The engine exits 125 (`exit status 125` in the `ERROR` line) and prints on **two lines**: `docker run --detach` writes the identifier of the
container it created, which is on the `Command Output:` line itself, and the engine's refusal is on the **next** line, followed by an empty line
and `Run 'docker run --help' for more information`. The words that name the port are the end of that second line, which starts with `docker: ` in the two texts; DevDesk reads the line after a bare identifier only
when it starts with that prefix.

Docker 29.10.1, kind 0.33.0 (N):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddprobe-pt-1" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddprobe-pt-1-control-plane"]
ERROR: failed to create cluster: command "docker run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddprobe-pt-1 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:45445:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:<64hex>" failed with error: exit status 125

Command Output: <64hex>
docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddprobe-pt-1-control-plane (<64hex>): failed to bind host port 127.0.0.1:18081/tcp: address already in use

Run 'docker run --help' for more information
```

Docker 28.5.2, kind 0.32.0 (N-1):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddprobe-pt-1" ...
 • Ensuring node image (kindest/node:v1.36.1) 🖼  ...
 ✓ Ensuring node image (kindest/node:v1.36.1) 🖼
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddprobe-pt-1-control-plane"]
ERROR: failed to create cluster: command "docker run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddprobe-pt-1 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:38831:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.36.1@sha256:<64hex>" failed with error: exit status 125

Command Output: <64hex>
docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddprobe-pt-1-control-plane (<64hex>): failed to bind host port for 127.0.0.1:18081:172.18.0.2:30081/tcp: address already in use

Run 'docker run --help' for more information
```

What differs between N and N-1: the words after the endpoint. N says `failed to bind host port 127.0.0.1:18081/tcp: address already in use`
(the address and the host port, then the protocol); N-1 says `failed to bind host port for 127.0.0.1:18081:172.18.0.2:30081/tcp: address already in
use` (the address, the host port, the address of the node on the network of the engine and the node port, then the protocol). Neither contains the
words `Bind for` or `port is already allocated` of the first measurement. The step lines differ as in every comparison of the two lines of the tool:
the node image and the emoji of the first step.

## Podman

The engine exits 126 and prints one line on the `Command Output:` line itself, the same on both versions; the tool prints its two provider lines first.

Podman 6.2.1, kind 0.33.0 (N):

```
using podman due to KIND_EXPERIMENTAL_PROVIDER
enabling experimental podman provider
Creating cluster "ddprobe-pt-1" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddprobe-pt-1-control-plane"]
ERROR: failed to create cluster: command "podman run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --tmpfs /tmp --tmpfs /run --volume <64hex>:/var:suid,exec,dev --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --net kind --label io.x-k8s.kind.cluster=ddprobe-pt-1 -e container=podman --cgroupns=private --device /dev/fuse --publish=127.0.0.1:18081:30081/tcp --publish=127.0.0.1:34469:6443/tcp -e KUBECONFIG=/etc/kubernetes/admin.conf docker.io/kindest/node@sha256:<64hex>" failed with error: exit status 126

Command Output: Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use
```

Podman 5.8.11, kind 0.32.0 (N-1):

```
using podman due to KIND_EXPERIMENTAL_PROVIDER
enabling experimental podman provider
Creating cluster "ddprobe-pt-1" ...
 • Ensuring node image (kindest/node:v1.36.1) 🖼  ...
 ✓ Ensuring node image (kindest/node:v1.36.1) 🖼
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddprobe-pt-1-control-plane"]
ERROR: failed to create cluster: command "podman run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --tmpfs /tmp --tmpfs /run --volume <64hex>:/var:suid,exec,dev --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --net kind --label io.x-k8s.kind.cluster=ddprobe-pt-1 -e container=podman --cgroupns=private --device /dev/fuse --publish=127.0.0.1:18081:30081/tcp --publish=127.0.0.1:42763:6443/tcp -e KUBECONFIG=/etc/kubernetes/admin.conf docker.io/kindest/node@sha256:<64hex>" failed with error: exit status 126

Command Output: Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use
```

What differs between N and N-1: only the node image and the first step of the tool. The engine's words are identical.

## Expected classification

A creation whose profile asks for host port 18081 and that fails with any of these four texts is a port taken (`ClassPortTaken`): the port in the
engine's words is the host port, and it is one the profile asked for. The same four texts with a profile that does not ask for 18081 are not
(`ClassUnknown`): the node port of the Docker N-1 text (30081) is not a host port. Podman's refusals are classified by the marker already known
(`rootlessport listen tcp <address>:<port>: bind: address already in use`).

## Not measured

- How the port was held, and whether the engine's words differ when a container of another cluster holds it rather than a process.
- Whether the address of the node on the engine's network in Docker 28's refusal (`172.18.0.2`) is the same on every machine: it follows the networks the engine already has.
- IPv6 listen addresses and the UDP and SCTP protocols: only `127.0.0.1` and TCP were asked for.
- A creation with several control-plane nodes or a balancer (the failing `run` there is another command).
