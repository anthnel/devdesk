# Rootless Podman, cgroups and controller delegation: what the engines say (OC-61b1)

Measurement note of 2026-12-04, for the greying of `N` on rootless Podman with no CPU delegation (DEVDESK-878). No DevDesk code was touched.
Same convention as `docs/measurements/2026-11-30-cluster-kind-probe.md`: **Measured** = observed, output reproduced as is; **Not measured** = not done, with the reason. A hypothesis is labelled.

## Machine, method

The two disposable VMs of `tools/engine-vms` on the Incus host (project `devdesk-engine-tests` only), Ubuntu 24.04, cgroup v2, systemd 255 (255.4-1ubuntu8.18).
Commands were read-only (`info`, `cat`, `stat`, `version`); a non-root user ran the rootless ones. The only state change was `dd-use n1` to read Podman N-1; both VMs were then
restored from `clean` and left stopped, as they were found. `<tab>` below is a real tab (checked with `od -c`).

## 1. Podman `info`

Template (works on Podman 6.2.1 and 5.8.11, exit 0, one line, no trailing space):

```
podman info --format '{{.Host.Security.Rootless}}<tab>{{.Host.CgroupsVersion}}<tab>{{.Host.CgroupControllers}}'
```

| Case | Output | Exit |
|---|---|---|
| Podman N 6.2.1, rootless | `true<tab>v2<tab>[cpuset cpu io memory pids]` | 0 |
| Podman N 6.2.1, rootful | `false<tab>v2<tab>[cpuset cpu io memory hugetlb pids rdma misc]` | 0 |
| Podman N-1 5.8.11, rootless | `true<tab>v2<tab>[cpuset cpu io memory pids]` | 0 |
| Podman N-1 5.8.11, rootful | `false<tab>v2<tab>[cpuset cpu io memory hugetlb pids rdma misc]` | 0 |

Bytes (rootless N): `t r u e \t v 2 \t [ c p u s e t   c p u   i o   m e m o r y   p i d s ] \n`.

JSON field names and types (`podman info --format json`, `.host`):

| Field | Type | Rootless value | Rootful value |
|---|---|---|---|
| `cgroupVersion` | string | `"v2"` | `"v2"` |
| `cgroupControllers` | list of strings | `["cpuset","cpu","io","memory","pids"]` | `["cpuset","cpu","io","memory","hugetlb","pids","rdma","misc"]` |
| `cgroupManager` | string | `"cgroupfs"` | not read |
| `security.rootless` | boolean | `true` | `false` |

In the Go template `.Host.CgroupControllers` prints as `[a b c]`; the JSON list is the unambiguous form. The controller list is the one the user may use, so rootless shows `cpu` here
because it is delegated (section 3). Not seen: the output of a rootless Podman with `cpu` missing (section 5).

A first rootless attempt failed with `cannot chdir to /root: Permission denied` / `Error: setting up the process` (exit 125, empty stdout): that was the harness running the user in root's
working directory, not a result about the engine. It shows a failing `info` gives no partial line.

## 2. Docker `info`

Docker N 29.10.1, rootful, `docker info --format '{{.CgroupVersion}}<tab>{{.SecurityOptions}}'`, exit 0:

```
2<tab>[name=apparmor,profile=default name=seccomp,profile=builtin name=cgroupns]
```

`CgroupVersion` is the text `2`, `SecurityOptions` a list printed as `[a b c]`, entries with spaces inside none here. JSON: `{"CgroupVersion":"2","CgroupDriver":"systemd","SecurityOptions":[...]}`.
Rootful Docker has no `name=rootless` entry. **Not measured:** the same on rootless Docker (the VM is rootful only), so the presence of `name=rootless` is documented behaviour of Docker, not observed here. Docker N-1: not measured (the line was not switched; Docker is not greyed).

## 3. Delegation to the non-root user (Podman VM, line N)

| Read | Output |
|---|---|
| `stat -fc %T /sys/fs/cgroup` | `cgroup2fs` |
| `systemctl --version \| head -1` | `systemd 255 (255.4-1ubuntu8.18)` |
| root `cgroup.controllers` | `cpuset cpu io memory hugetlb pids rdma misc` |
| `user@<uid>.service/cgroup.controllers` | `cpuset cpu io memory pids` |
| `user-<uid>.slice/cgroup.controllers` | `cpuset cpu io memory pids` |
| `user@<uid>.service/app.slice/cgroup.controllers` | `cpuset cpu io memory pids` |

`/proc/self/cgroup` of the harness shell reads `0::/system.slice/incus-agent.service` (the process was started by the Incus agent, not a login session), so the user-service path was
built from the uid, not taken from it. The rootless `podman info` list equals the delegated list of `user@<uid>.service`: Podman reports what the user manager delegates (the VM sets
`cpu cpuset io memory pids` in `user@.service.d/delegate.conf`, see `tools/engine-vms/README.md`).

## 4. The cluster tool

kind on both VMs: `kind v0.33.0 go1.26.7 linux/amd64`. No cluster was created. **Not measured:** what kind reads before it refuses a rootless engine with no delegation; that check is in the
tool's source and is not read here, so the architect's citation of it is a citation, not a measure.

## 5. Not measured, and what it would take

| Not measured | Why | What it would take |
|---|---|---|
| Rootless Podman with `cpu` (or `cpuset`) not delegated | needs a configuration change in the VM (`user@.service.d/delegate.conf`) | a change of the lab's systemd configuration; not done without the lab owner's agreement |
| cgroup v1 host | the VMs boot cgroup v2 | a boot parameter change or a VM with a cgroup v1 image, not done without the owner's agreement |
| systemd older than 252 (no `Delegate` of controllers by default for user services) | the VMs have 255 | a VM on Ubuntu 22.04 (systemd 249), a new VM, which this probe may not create |
| `podman info` on an engine that cannot be reached, or the exact error text | not asked | a stopped service on a VM, a state change |
| rootless Docker `SecurityOptions` (`name=rootless`) | no rootless Docker VM | a rootless Docker install in a VM |
| Podman rootless on Podman N-1 without delegation | same as the first row | same as the first row |

## What this fixes for DevDesk (hypothesis, to confirm with a real undelegated machine)

DevDesk can read `host.security.rootless` (boolean) and `host.cgroupControllers` (list of strings) from `podman info --format json`, or the tab template of section 1, which both exist
on Podman 5.8.11 and 6.2.1. A rootless engine whose list lacks `cpu` would be the greyed case; that outcome is unmeasured (section 5). A read that fails or prints another shape should
leave `N` lit (unknown is not a refusal).

## The five-field line, run as one

Template: `podman info --format '{{.Host.CPUs}}<TAB>{{.Host.MemTotal}}<TAB>{{.Host.Security.Rootless}}<TAB>{{.Host.CgroupsVersion}}<TAB>{{.Host.CgroupControllers}}'`, with real tabs (checked with `od -c`). Read-only, VMs restored to `clean` and stopped afterwards.

**Measured** (exit 0, one line, stderr empty, in every row; memory is the 3 GiB VM, about 3.03e9 bytes):

| Engine | Line |
|---|---|
| Podman 6.2.1 rootless | `2<TAB>3027984384<TAB>true<TAB>v2<TAB>[cpuset cpu io memory pids]` |
| Podman 5.8.11 rootless | `2<TAB>3027984384<TAB>true<TAB>v2<TAB>[cpuset cpu io memory pids]` |
| Podman 6.2.1 rootful (as root in the VM) | `2<TAB>3027984384<TAB>false<TAB>v2<TAB>[cpuset cpu io memory hugetlb pids rdma misc]` |
| Podman 5.8.11 rootful (as root in the VM) | same line as 6.2.1 rootful |
| Docker N, current two-field template `{{.NCPU}}<TAB>{{.MemTotal}}` | `2<TAB>3027984384`, exit 0 |

The controllers list is space-separated inside brackets, so a parser splits the fifth field on whitespace after trimming `[` and `]`.

**Not measured:** a failing run (no error text or exit code such as 125 was produced, the engine answered every time); sudo without a password (the VM user needs one, so rootful was run as root through `incus exec`, not through sudo); an undelegated or cgroup v1 host (see section 5).
