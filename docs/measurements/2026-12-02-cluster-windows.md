# kind with Docker Desktop on native Windows: what the local cluster tool does, measured (OC-87a)

Measurement note of 2026-12-02 (story OC-87a, DEVDESK-980, spike), two passes on the same day: a full pass, then a targeted second pass for the
points the first one left open (kill survivors, case of the provider variable, the engine stopped, the integrity level). **Draft**: not yet reviewed,
not in the repository. No DevDesk code was touched.
The first sections give texts, durations and observed states; "What this means for the design" draws what they mean for OC-87c to OC-87h;
"Not measured, and limits" lists what the two passes do not cover. A result that contradicts an assumption of `docs/architecture/clusters.md` is
noted in the **last section**, not corrected anywhere else.

Reading convention: **Measured** = observed, text reproduced byte for byte from the recorded files (stderr, stdout, notes and facts files of the
run). **Not measured** = said so. **Hypothèse:** marks a reading that the data does not prove. The run's own redaction replaced the profile
directory by `<home>`, the account by `<user>`, the machine's account domain by `<domain>`, the account's SID by `<user-sid>`, any
other machine or domain SID by `<other-sid>` and the engine ID by `<engine-id>`; those placeholders are kept as they are. Container and endpoint IDs and
host ports are random values, reproduced as recorded. The account names of Windows (`AUTORITE NT\Système`, `BUILTIN\Administrateurs`) are in
the language of the system (French); their SDDL aliases are `SY` (LocalSystem) and `BA` (BUILTIN\Administrators). Messages of Windows and of .NET
are in French for the same reason and are reproduced as they are.

## Machine, versions, method

| | |
|---|---|
| Machine | a personal Windows workstation, **not restorable**, used as it is (no snapshot); the run was made by its usual account |
| Windows | registry `ProductName` reads `Windows 10 Pro`, `DisplayVersion` `26H2`, build `26300.9974`, `AMD64` (the notes line is `windows: Windows 10 Pro 26H2 build 26300.9974 arch AMD64`); PowerShell `5.1.26100.9818`; WSL `2.7.13.0`, WSL kernel `6.18.33.2-2` |
| Account | member of `BUILTIN\Administrateurs`, running **non-elevated**: the token lists that group as `Groupe utilisé pour les refus uniquement` (deny only) and the script's elevation check (`IsInRole(Administrator)`) was false; member of `docker-users`. Not a standard account (story criterion 1 asks for one: see "Not measured"). Integrity level, recorded by pass 2: `"Étiquette obligatoire\Niveau obligatoire moyen","Nom","S-1-16-8192",""` (`S-1-16-8192`, the medium mandatory level) |
| Smart App Control | `VerifiedAndReputablePolicyState` = `0` (off); `kind-v0.33.0.exe` and `kind-v0.32.0.exe` ran without being blocked |
| Docker Desktop | `Server: Docker Desktop 4.96.3 (244472)`; engine `29.9.2` (`API version: 1.56 (minimum version 1.40)`, `OS/Arch: linux/amd64`), client `29.9.2` (`OS/Arch: windows/amd64`); containerd `v2.4.2`, runc `1.5.2`; `Storage Driver: overlayfs` (`driver-type: io.containerd.snapshotter.v1`); the engine sees `CPUs: 16`, `Total Memory: 15.18GiB` |
| Backend and mode | WSL2 (`Kernel Version: 6.18.33.2-microsoft-standard-WSL2`, `Operating System: Docker Desktop`), **Linux containers** (`OSType: linux`). The Hyper-V backend was not available to measure |
| Docker context | `desktop-linux` (current), endpoint `npipe:////./pipe/dockerDesktopLinuxEngine`. Two other contexts exist: `default` (`npipe:////./pipe/docker_engine`) and `podman-machine-default` (`npipe:////./pipe/podman-machine-default`). `docker.exe` resolved to `C:\Program Files\Docker\Docker\resources\bin\docker.exe` |
| kind | N = `kind v0.33.0 go1.26.7 windows/amd64` with node image `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5`; N-1 = `kind v0.32.0 go1.26.3 windows/amd64` with `kindest/node:v1.36.1@sha256:3489c7674813ba5d8b1a9977baea8a6e553784dab7b84759d1014dbd78f7ebd5` (stdout of `kind version`, nothing on stderr, exit 0). Official `kind-windows-amd64` release binaries, SHA256 checked against a pinned value and the published `.sha256sum`, called by full path, never on `PATH` |
| Podman | **not measured** (section 8) |
| Date and order | 2026-12-02. **Pass 1**, from 13:45:58 to about 13:59 UTC, with `-WithN1 -WithDockerStopped` and the default `-Repeats 3`: phases p0 to p11 in order, then the cleanup. **Pass 2**, from 14:27:11 to about 14:32 UTC, with `-Targeted -WithDockerStopped`: p0, p1 (kind N only), p2b (case of the provider variable), p12 (kill survivors), p11b (engine stopped), then the cleanup. p0 gives the same versions in both passes (`docker version`, `docker context ls` and the facts of `~\.kube` identical; `docker info` differs only by the order of the `Runtimes:` line) |
| State at the start (both passes) | no kind cluster, no network `kind`, neither node image present, one container of the user running; `KUBECONFIG` was set in the user's environment (only its name was logged) and was removed from the script's process; no proxy variable and no `KIND_*` variable was set |
| Cleanup | both passes: `VERDICT ddmeasure clusters left: 0; ddmeasure files left: 0; .kube\config unchanged: True; your clusters unchanged: True`; the network `kind` and both node images, absent at the start, were removed by the cleanup |

Method. One PowerShell 5.1 script (`.claude/plans/ddmeasure.ps1`, protocol `.claude/plans/2026-12-01-oc-87a-windows-measurement-protocol.md`, both
untracked) ran every call through `Start-Process` with stdin, stdout and stderr redirected to files: **no terminal**, exact bytes, which is what a child
process of DevDesk sees. Every creation used DevDesk's argv (`create cluster --name <n> --kubeconfig <file> --config - --wait 5m0s`) with the
configuration on stdin (LF, UTF-8 without BOM: `kind: Cluster`, `apiVersion: kind.x-k8s.io/v1alpha4`, `networking.apiServerAddress: "127.0.0.1"`,
one `control-plane` node whose `image` is the pinned digest, plus the extra lines of the phase); every deletion used `delete cluster --name <n>
--kubeconfig <file>`. From p3 on, `KIND_EXPERIMENTAL_PROVIDER=docker` was set in the tool's environment, as DevDesk does. A cancellation is
`Stop-Process -Force` (`TerminateProcess`). A "facts" file is `Get-Acl` (owner, SDDL, each ACE), `icacls`, `fsutil hardlink list` and the size; the
content of a kubeconfig was read only for a residue of 64 bytes at most (as hex).

### Limits of the method (read before the tables)

- **Durations** are a stopwatch around a loop that checks the exit every 500 ms: the resolution is about 0.5 s and a value is an upper bound
  (`0.5 s` means "ended before the first check").
- **The process tree, pass 1**, is a `Win32_Process` snapshot taken at each check (about every 0.5 s), recording each descendant of the tool once,
  with its command line. A process that lives less than the interval is missed; a line with an empty command line is a process that was seen but
  whose command line could not be read (Hypothèse: it had already ended). **While a trigger of p7, p8 or p9 waits its delay, no snapshot is taken**
  (the script sleeps inside the loop), so in pass 1 the processes running at the moment of a kill were never recorded (section 3).
- **The process tree, pass 2 (p12)**, is a lighter snapshot (`Get-CimInstance Win32_Process` limited to five properties) followed by a 50 ms sleep,
  and the kill is issued **in the same check** that sees the target command line, with no delay. Cost of a snapshot, recorded by the script:
  `n=564 min=67 ms avg=85 ms max=238 ms` (k1) and `n=25 min=88 ms avg=107 ms max=127 ms` (k2), so about one snapshot every 120 to 160 ms. A
  process that lives less than that can still be missed entirely, and five descendants of k2 were seen with an empty command line. After the kill,
  each survivor check also looked for descendants created between the start of the tool and 1 s after the kill that the sampling had missed: it found
  none (no `found after the kill` line in either tree). "Alive" means a process with the same PID **and** the same creation date (within 2 s).
- **Two runs of pass 1's p2 wrote the same files.** The labels `get-clusters-KIND_EXPERIMENTAL_PROVIDER-docker` and
  `get-clusters-kind_experimental_provider-docker` differ only by case, and NTFS names are case-insensitive: only one pair of files exists, under the
  first name. Pass 2 (p2b) ran the two cases again under the labels `upper` and `lower` (section 4).
- **Pass 1 did not record the integrity level** (the script filtered `whoami /groups` on the English words `Mandatory Label` and the system is in
  French); pass 2 recorded it.
- The volumes listed in the p3 notes include volumes of the user's own projects; they are not reproduced here. Whether the anonymous `/var` volume
  of each node was removed with it was not established.

### Failure rate

| Situation | Calls | Failed |
|---|---|---|
| Full creation, image absent (N: `ddmeasure-a`; N-1: `ddmeasure-n1`) | 2 | 0 |
| Full creation, image present (N, `create-a-1` to `create-a-3`) | 3 | 0 |
| Creation stopped on purpose at a step (p7: 2, p8: 3, p9: 1) | 6 | 0 failed before the kill; each reached its trigger |
| Creation meant to fail (invalid name, port taken by a cluster, port held by a Windows socket, `\\?\` mount, UNC mount, `docker.exe` off `PATH`, engine stopped) | 7 | 7, each with the expected kind of refusal |
| `delete cluster` (all phases) | 20 | 0 (all exit 0) |
| `get clusters` | 9 | 3, all meant to fail (`podman` provider with no podman, `docker.exe` off `Path`, engine stopped) |
| Pass 2: creation killed on purpose (k1, k2) | 2 | 0 failed before the kill; each reached its trigger |
| Pass 2: `delete cluster` | 3 | 1, meant to fail (engine stopped) |
| Pass 2: `get clusters` | 5 | 1, meant to fail (engine stopped) |

No creation failed by itself (the Linux VMs of the Linux measurement failed about one creation in eight at rest and every image-absent creation).
Five full creations on one machine are not a rate: this says the setup works on this workstation, nothing more.

## 1. Create and delete: durations and exact stderr

### Durations

| | kind N (0.33.0) | kind N-1 (0.32.0) |
|---|---|---|
| `create`, image absent (pull included) | 50.2 s (`Ready after 15s`) | 76 s (`Ready after 17s`) |
| image pull alone | pass 1, Hypothèse: about 20.8 s (the tree shows `docker pull kindest/node:v1.37.0@sha256:...` at t+0.9 s and the next client, `docker info`, at t+21.7 s). Pass 2 (k1, image absent again): **two** `docker pull` of the same reference, at t+0.5 s and at t+70.0 s, and the next client at t+85.3 s, so about 85 s before `Preparing nodes` | not sampled |
| `create`, image present | 29.4 s, 29.9 s, 29.3 s (each `Ready after 17s`) | **not measured** (the N-1 creation was the image-absent one) |
| `delete cluster` (one running node) | 1.5 s (4 times) | 1.5 s |
| `delete cluster` of a node whose creation was killed | 1 s (6 times in pass 1, 2 in pass 2) | |
| `delete cluster` of a cluster that does not exist | 0.5 s | |

The image of N-1 was absent before p10: the cleanup removed it, and it removes only an image that phase 0 found absent. Why the pull of pass 2 ran
twice is not in the data (nothing about it on stderr, which shows ` ✓ Ensuring node image`). Hypothèse: the first pull ended in an error and the tool
pulled again. Pull times on a personal network connection say nothing general.

### stderr of a successful creation, exact (kind 0.33.0, image absent)

`ddmeasure-a`, `--wait 5m0s`, the provider variable set. Line ends are LF (no CR); the bytes of `✓` (`e2 9c 93`) are intact; the emoji, its variation
selector and the trailing spaces are those of the Linux measurement.

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-a" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✓ Preparing nodes 📦 
 • Writing configuration 📜  ...
 ✓ Writing configuration 📜
 • Starting control-plane 🕹️  ...
 ✓ Starting control-plane 🕹️
 • Installing CNI 🔌  ...
 ✓ Installing CNI 🔌
 • Installing StorageClass 💾  ...
 ✓ Installing StorageClass 💾
 • Waiting ≤ 5m0s for control-plane = Ready ⏳  ...
 ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳
 • Ready after 15s 💚
Set kubectl context to "kind-ddmeasure-a"
You can now use your cluster with:

kubectl cluster-info --context kind-ddmeasure-a --kubeconfig '<home>\.kube\devdesk-ddmeasure-a.yaml'

Have a nice day! 👋
```

stdout of the tool: empty on every call of the run except `kind version` and a `get clusters` that found a cluster (section 3).

Differences from the Linux measurement, all measured:

| | Output |
|---|---|
| First line | `using docker due to KIND_EXPERIMENTAL_PROVIDER` on **every** call that had the variable (create, delete, get clusters): the Linux measurement ran without the variable; the probe saw the same line on Linux |
| `--wait 5m0s` | three more lines after `Installing StorageClass`: ` • Waiting ≤ 5m0s for control-plane = Ready ⏳  ...`, ` ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳`, ` • Ready after 15s 💚` (`15s` or `17s` in this run). The duration written `5m0s` was accepted |
| Footer | the path is in single quotes: `kubectl cluster-info --context kind-ddmeasure-a --kubeconfig '<home>\.kube\devdesk-ddmeasure-a.yaml'` (the Linux measurement wrote `<file>`, so the quoting cannot be compared) |
| kind 0.32.0 | the same lines; `Ensuring node image (kindest/node:v1.36.1) 🖼  ...` without the variation selector, as on Linux |
| Closing line | random, the same set as on Linux: `Have a nice day! 👋` (create-a, create-a-3), `Not sure what to do next? 😅  Check out https://kind.sigs.k8s.io/docs/user/quick-start/` (create-a-1), `Thanks for using kind! 😊` (create-a-2), `Have a question, bug, or feature request? Let us know! https://kind.sigs.k8s.io/#community 🙂` (create-n1) |
| `Ensuring node image` | `(kindest/node:v1.37.0)` without the digest, although the configuration pins it, as on Linux |

kind 0.32.0, exact:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-n1" ...
 • Ensuring node image (kindest/node:v1.36.1) 🖼  ...
 ✓ Ensuring node image (kindest/node:v1.36.1) 🖼
 • Preparing nodes 📦   ...
 ✓ Preparing nodes 📦 
 • Writing configuration 📜  ...
 ✓ Writing configuration 📜
 • Starting control-plane 🕹️  ...
 ✓ Starting control-plane 🕹️
 • Installing CNI 🔌  ...
 ✓ Installing CNI 🔌
 • Installing StorageClass 💾  ...
 ✓ Installing StorageClass 💾
 • Waiting ≤ 5m0s for control-plane = Ready ⏳  ...
 ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳
 • Ready after 17s 💚
Set kubectl context to "kind-ddmeasure-n1"
You can now use your cluster with:

kubectl cluster-info --context kind-ddmeasure-n1 --kubeconfig '<home>\ddmeasure-kube\devdesk-ddmeasure-n1.yaml'

Have a question, bug, or feature request? Let us know! https://kind.sigs.k8s.io/#community 🙂
```

### stderr of a failed creation

Name refused by the tool (`ddmeasure_Bad`, exit 1, 0.5 s, the same text as on Linux):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
ERROR: failed to create cluster: 'ddmeasure_Bad' is not a valid cluster name, cluster names must match `^[a-z0-9.-]+$`
```

Host port already published by another cluster (`ddmeasure-b` asks for `127.0.0.1:18082`, held by `ddmeasure-a`; exit 1, 3 s). The engine's
words are the Linux ones, **but they are on the line after `Command Output:`**, which holds the 64-hex ID of the container the engine created:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-b" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddmeasure-b-control-plane"]
ERROR: failed to create cluster: command "docker run --name ddmeasure-b-control-plane --hostname ddmeasure-b-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-b --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18082:30080/TCP --publish=127.0.0.1:63385:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5" failed with error: exit status 125

Command Output: 938670c0beffcccedf105bdceacd9aeae78952524b34b660a272dc79505c143d
docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddmeasure-b-control-plane (b986a1b517f8bfb4f4722f1bd4c300591fbe28c8fbf3f0cc47058a598034ad02): Bind for 127.0.0.1:18082 failed: port is already allocated

Run 'docker run --help' for more information
```

Host port held by a Windows process (a `TcpListener` of the script on `127.0.0.1:18081`; `ddmeasure-l`, exit 1, 2.5 s). Another text, whose end is
a message of Windows in the language of the system:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-l" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
Deleted nodes: ["ddmeasure-l-control-plane"]
ERROR: failed to create cluster: command "docker run --name ddmeasure-l-control-plane --hostname ddmeasure-l-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-l --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18081:30080/TCP --publish=127.0.0.1:63387:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5" failed with error: exit status 125

Command Output: ee5fb3050fccc8c15634a4d441aa10cd7286bb25c54ea338fb10053c2827cd4f
docker: Error response from daemon: ports are not available: exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081: bind: Une seule utilisation de chaque adresse de socket (protocole/adresse réseau/port) est habituellement autorisée.

Run 'docker run --help' for more information
```

After both port failures: `leftover containers of ddmeasure-b: ` (none), `leftover kubeconfig of ddmeasure-b: False`, the same for `ddmeasure-l`; the
network `kind` stays. A later `delete` of each printed only `Deleting cluster "<name>" ...` (exit 0).

### stderr of a delete

A cluster with one node (exit 0, 1.5 s):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Deleting cluster "ddmeasure-a" ...
Deleted nodes: ["ddmeasure-a-control-plane"]
```

A cluster that does not exist, or whose node is already gone (exit 0, 0.5 s):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Deleting cluster "ddmeasure-none" ...
```

## 2. The dedicated kubeconfig and its ACL

| Object | Measured |
|---|---|
| `~\.kube` before the run (it existed) | `owner: <domain>\<user>`, `inheritance-blocked: False`, `sddl: O:<user-sid>G:<other-sid>D:(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;<user-sid>)`: three ACEs, all **inherited**, all `FullControl`, `ContainerInherit, ObjectInherit`: `AUTORITE NT\Système`, `BUILTIN\Administrateurs`, `<domain>\<user>`. Unchanged after the creation (`kube-dir-after`) |
| Kubeconfig created by `create` (`~\.kube\devdesk-ddmeasure-a.yaml`, N) | `attributes: Archive`, no link type, `owner: <domain>\<user>` (the user's SID, not Administrators), `inheritance-blocked: False`, `sddl: O:<user-sid>G:<other-sid>D:(A;ID;FA;;;SY)(A;ID;FA;;;BA)(A;ID;FA;;;<user-sid>)`: the **same three principals, FullControl, inherited only**; no explicit ACE, DACL not protected. `length: 5628`. `fsutil hardlink list` gives one name (`\Users\<user>\.kube\devdesk-ddmeasure-a.yaml`), read without elevation |
| Kubeconfig created by kind N-1 (`~\ddmeasure-kube\devdesk-ddmeasure-n1.yaml`) | the same owner and the same inherited DACL; `length: 5630`; one name |
| After the last `delete` (N and N-1) | the file is **kept**, `length: 28`, `residue-hex: 61706956657273696f6e3a2076310a6b696e643a20436f6e6669670a` (`apiVersion: v1` LF `kind: Config` LF), same owner, same inherited DACL, one name |
| `delete` with the dedicated file absent, directory present (`delete-a-file-absent`) | exit 0, `file created by a delete with an absent file: False` |
| `delete` of an unknown cluster, file in a directory that does not exist (`~\ddmeasure-kube`) | exit 0, **the directory is created** (`altkube-dir-made-by-delete`): owner `<domain>\<user>`, `inheritance-blocked: False`, `D:(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;<user-sid>)`, inherited from the profile. No file was created in it: the cleanup found only the later N-1 file there |
| `delete` of an unknown cluster, path with a space (`C:\ddmeasure\ddmeasure-out\work\with space\devdesk-ddmeasure-none.yaml`, passed as one argument) | exit 0, `Deleting cluster "ddmeasure-none" ...`. Whether the directory `with space` was created by the tool was not checked (the script created it later itself) |
| `--kubeconfig` given while `KUBECONFIG` named a decoy (`work\decoy\config`, absent) | `decoy KUBECONFIG file created: False` |

So, on this machine, **the tool sets no DACL**: the file it creates and the directory it creates take the DACL inherited from the profile (SYSTEM,
Administrators, the user, all `FullControl`). Hypothèse: the mode `0600` the tool gives a new file on Linux has no effect on a Windows DACL. `~\.kube` existed, so what the
tool gives a `~\.kube` it creates itself is not measured directly; the directory it created for `delete` is the closest measure.

## 3. Killed creation and child processes

Every kill is `Stop-Process -Force` (`TerminateProcess`) of the tool alone; the exit code recorded is `-1`. Pass 1 (p7) shows what is left; pass 2
(p12) shows which child processes survive.

### What is left (pass 1, p7)

Two creations stopped after a step had started:

| | `ddmeasure-c1` | `ddmeasure-c2` |
|---|---|---|
| Trigger and kill | `tool killed at t+2,8s, 2 s after '• Preparing nodes'` | `tool killed at t+8,2s, 5 s after '• Starting control-plane'` |
| Step the kill fell in (last lines of stderr) | ` ✓ Preparing nodes 📦 ` then ` • Writing configuration 📜  ...`: during **Writing configuration** | ` • Starting control-plane 🕹️  ...`: during **Starting control-plane** |
| Containers left (read after the +15 s sample) | `ddmeasure-c1-control-plane Up 16 seconds` | `ddmeasure-c2-control-plane Up 21 seconds` |
| Network `kind` | present | present |
| Kubeconfig | `absent: <home>\.kube\devdesk-ddmeasure-c1.yaml` | `absent: <home>\.kube\devdesk-ddmeasure-c2.yaml` |
| `get clusters` afterwards | exit 0, stdout `ddmeasure-c1`, stderr the provider line | exit 0, stdout `ddmeasure-c2`, stderr the provider line |
| `delete cluster` afterwards | exit 0, 1 s, `Deleted nodes: ["ddmeasure-c1-control-plane"]`; no container left, network stays, no file created | the same for `ddmeasure-c2` |

The same picture as the Linux SIGKILL: a running node, the shared network, no kubeconfig, a `delete` that cleans it.

Pass 1 did not settle the child processes. What its trees recorded:

```
t+0,1s pid=3316 ppid=27856 docker.exe :: docker info --format "{{json .}}"
t+0,8s pid=38180 ppid=27856 docker.exe :: docker info --format "{{json .}}"
t+0,8s pid=41736 ppid=38180 docker-scout.exe :: 
```

```
t+0,7s pid=50408 ppid=48312 docker.exe :: docker info --format "{{json .}}"
t+0,7s pid=4644 ppid=50408 docker-mcp.exe :: 
t+0,7s pid=19944 ppid=50408 docker-scout.exe :: "C:\Program Files\Docker\cli-plugins\docker-scout.exe" docker-cli-plugin-metadata
t+0,7s pid=53372 ppid=50408 docker-agent.exe :: 
t+1,9s pid=51088 ppid=48312 docker.exe :: docker run --name ddmeasure-c2-control-plane --hostname ddmeasure-c2-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-c2 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:52960:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
t+2,5s pid=24124 ppid=48312 docker.exe :: 
t+3,1s pid=52940 ppid=48312 docker.exe :: docker exec --privileged ddmeasure-c2-control-plane cat /kind/version
```

Every recorded process was `alive=False` at +1 s, +5 s, +15 s and after the `delete`, but these are the processes seen **before** the trigger: no
snapshot was taken between the trigger and the kill (limits of the method), so the clients running at the moment of the kill were not in the list.
Pass 2 was made for that.

### Which child processes survive the kill (pass 2, p12)

Two creations, image absent for the first one, killed **in the check that first saw** a given command line among the descendants of the tool:

| | `ddmeasure-k1` | `ddmeasure-k2` |
|---|---|---|
| Kill (notes) | `tool killed at t+86,8s, on the first command line holding 'docker run' and 'ddmeasure-k1-control-plane'` (the `docker run` of the node, pid 17576) | `tool killed at t+3,5s, on the first command line holding 'kubeadm init'` (pid 52036: `docker exec --privileged ddmeasure-k2-control-plane kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6`) |
| Last line of the tool's stderr | ` • Preparing nodes 📦   ...` | ` • Starting control-plane 🕹️  ...` |
| Descendants recorded | 61 (`docker.exe` and the CLI plugins of six `docker info`) | 16 (5 of them seen with an empty command line) |
| Alive at +0.5 s (measured 0.7 s / 0.6 s after the kill) | **1 of 61: the `docker run` of the node** (line below) | 0 of 16; the `docker exec ... kubeadm init` client (pid 52036) and the `docker logs -f ddmeasure-k2-control-plane` client (pid 10580) are dead |
| Alive at +2 s (2.2 s after) | 0 of 61 | 0 of 16 |
| Alive at +5 s, +15 s, after the `delete` | 0 | 0 |
| Inside the node, `docker top` at +2 s | `/sbin/init`, `/usr/local/bin/containerd`, `/usr/lib/systemd/systemd-journald` | **`kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6` still running**, with `/usr/bin/kubelet ...`, `containerd`, four `containerd-shim-runc-v2` and four `/pause` |
| Inside the node, `docker top` at +15 s | the same three processes | `kubeadm init` no longer listed; `etcd ...`, `kube-apiserver ...`, `kube-controller-manager ...`, `kube-scheduler ...`, `kube-proxy ...` and `kubelet` running |
| Containers left (after the +15 s check) | `ddmeasure-k1-control-plane Up 14 seconds` | `ddmeasure-k2-control-plane Up 17 seconds` |
| Network `kind` | present | present |
| Kubeconfig | `absent: <home>\.kube\devdesk-ddmeasure-k1.yaml` | `absent: <home>\.kube\devdesk-ddmeasure-k2.yaml` |
| `get clusters` afterwards | exit 0, stdout `ddmeasure-k1`, stderr the provider line | exit 0, stdout `ddmeasure-k2`, stderr the provider line |
| `delete cluster` afterwards | exit 0, 1 s, `Deleted nodes: ["ddmeasure-k1-control-plane"]`; no container left, network stays | the same for `ddmeasure-k2` |
| Processes the script had to stop after the `delete` | none | none |

The survivor of k1, exact (`ddmeasure-k1.survivors.txt`):

```
t+0.5s (t+0,7s after the kill) pid=17576 ppid=34172 docker.exe alive=True :: docker run --name ddmeasure-k1-control-plane --hostname ddmeasure-k1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-k1 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:63587:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
t+0.5s (t+0,7s after the kill): 1 of 61 known descendants alive
t+2s (t+2,2s after the kill): 0 of 61 known descendants alive
t+5s (t+5,1s after the kill): 0 of 61 known descendants alive
t+15s (t+15,1s after the kill): 0 of 61 known descendants alive
after-delete: 0 of 61 known descendants alive
```

The counts of k2, exact:

```
t+0.5s (t+0,6s after the kill): 0 of 16 known descendants alive
t+2s (t+2,2s after the kill): 0 of 16 known descendants alive
t+5s (t+5,1s after the kill): 0 of 16 known descendants alive
t+15s (t+15,1s after the kill): 0 of 16 known descendants alive
after-delete: 0 of 16 known descendants alive
```

The tree of k2 up to the kill, exact:

```
t+0,1s pid=11980 ppid=17560 docker.exe :: docker info --format "{{json .}}"
t+0,3s pid=37644 ppid=17560 docker.exe :: 
t+0,5s pid=39016 ppid=17560 docker.exe :: docker info --format "'{{json .SecurityOptions}}'"
t+0,7s pid=31864 ppid=17560 docker.exe :: docker info --format "{{json .}}"
t+1,0s pid=42924 ppid=17560 docker.exe :: 
t+1,2s pid=38360 ppid=17560 docker.exe :: 
t+1,2s pid=45416 ppid=38360 docker-scout.exe :: 
t+1,4s pid=51416 ppid=17560 docker.exe :: 
t+1,4s pid=47000 ppid=51416 docker-scout.exe :: 
t+1,6s pid=40300 ppid=17560 docker.exe :: docker run --name ddmeasure-k2-control-plane --hostname ddmeasure-k2-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-k2 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:59569:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
t+2,3s pid=10580 ppid=17560 docker.exe :: docker logs -f ddmeasure-k2-control-plane
t+2,8s pid=49620 ppid=17560 docker.exe :: 
t+3,0s pid=47872 ppid=17560 docker.exe :: docker exec --privileged ddmeasure-k2-control-plane cat /kind/version
t+3,1s pid=16608 ppid=17560 docker.exe :: docker exec --privileged ddmeasure-k2-control-plane mkdir -p /kind
t+3,3s pid=20384 ppid=17560 docker.exe :: docker inspect --format "{{ index .Config.Labels \"io.x-k8s.kind.role\"}}" ddmeasure-k2-control-plane
t+3,5s pid=52036 ppid=17560 docker.exe :: docker exec --privileged ddmeasure-k2-control-plane kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6
```

`docker top ddmeasure-k2-control-plane` at +2 s, exact (`kubelet` line kept whole; the node address `172.18.0.2` is on the `kind` network):

```
UID                 PID                 PPID                C                   STIME               TTY                 TIME                CMD
root                1111                1088                6                   14:29               ?                   00:00:00            /sbin/init
root                1406                1088                32                  14:29               ?                   00:00:00            kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6
65535               1627                1513                3                   14:29               ?                   00:00:00            /pause
65535               1643                1554                3                   14:29               ?                   00:00:00            /pause
65535               1650                1575                3                   14:29               ?                   00:00:00            /pause
65535               1633                1517                3                   14:29               ?                   00:00:00            /pause
root                1455                1111                19                  14:29               ?                   00:00:00            /usr/bin/kubelet --bootstrap-kubeconfig=/etc/kubernetes/bootstrap-kubelet.conf --kubeconfig=/etc/kubernetes/kubelet.conf --config=/var/lib/kubelet/config.yaml --node-ip=172.18.0.2 --provider-id=kind://docker/ddmeasure-k2/ddmeasure-k2-control-plane --node-labels= --runtime-cgroups=/system.slice/containerd.service
root                1271                1111                50                  14:29               ?                   00:00:01            /usr/local/bin/containerd
root                1513                1111                0                   14:29               ?                   00:00:00            /usr/local/bin/containerd-shim-runc-v2 -namespace k8s.io -id 77fabbf371b66632eb43d790bf1e04bb8e82edfd7d7c1e78f1b9d59693f2f246 -address /run/containerd/containerd.sock
root                1517                1111                1                   14:29               ?                   00:00:00            /usr/local/bin/containerd-shim-runc-v2 -namespace k8s.io -id fd7734d3a9b91299b5e78235bd8ca9db76d4a71152b3bd7ee1e57ff5209f70d7 -address /run/containerd/containerd.sock
root                1554                1111                1                   14:29               ?                   00:00:00            /usr/local/bin/containerd-shim-runc-v2 -namespace k8s.io -id 3324e1e0a1d44443ba41600c5357a9fe0a97560b3ae7bd0ff019c6826c8c42cc -address /run/containerd/containerd.sock
root                1575                1111                1                   14:29               ?                   00:00:00            /usr/local/bin/containerd-shim-runc-v2 -namespace k8s.io -id c475db2289b7f7cf11d0d859024922601f10847c84e0f2bd3feb05eea86db438 -address /run/containerd/containerd.sock
root                1227                1111                0                   14:29               ?                   00:00:00            /usr/lib/systemd/systemd-journald
```

At +15 s the same command lists, by their `CMD` column (abridged here to the program name; the whole lines are in
`docker-top-ddmeasure-k2-t15s.stdout.txt`): `/sbin/init`, `/usr/local/bin/kube-proxy`, five `/pause`, `etcd`, `kube-scheduler`,
`kube-controller-manager`, `kube-apiserver`, `/usr/bin/kubelet`, `/usr/local/bin/containerd`, five `containerd-shim-runc-v2`,
`/usr/lib/systemd/systemd-journald`; no `kubeadm`.

What this establishes, as observations:

- **A `docker.exe` child of the tool did outlive the tool**: the `docker run` of k1 was alive 0.7 s after `TerminateProcess` of the tool and gone
  2.2 s after. The node it was creating exists afterwards and runs (`Up 14 seconds`): the client finished its work after the tool was gone.
- The `docker exec ... kubeadm init` client of k2 and its `docker logs -f` client were **dead within 0.6 s** of the kill. Their end did not stop the
  work in the node: `kubeadm init` was still running inside the node 2 s after the kill, and 15 s after it the control plane was running and
  `kubeadm init` was no longer listed. Hypothèse: `kubeadm init` ran to its end (the listing of +15 s does not say whether it ended in success or in
  error).
- No descendant of either creation was alive 2.2 s after the kill, at +5 s, at +15 s or after the `delete`, in this run.
- Why the `docker exec` and `docker logs -f` clients ended so fast while the `docker run` did not is not in the data. Hypothèse: a client that
  writes to the pipes of the dead tool fails and exits, while `docker run --detach` writes only at its end.
- Coverage: one kill on each of two command lines, once each. The sampling (about one snapshot every 120 to 160 ms) can miss a process that lives
  less than that; the search after the kill found no descendant the sampling had missed. A kill at another moment (during the pull, during
  `kubectl apply`, during the wait) was not run.

What the trees of both passes show about the shape of the tree: the tool's children are `docker.exe` processes, and each `docker info` starts
**grandchildren**, the Docker CLI plugins (`docker-scout.exe`, `docker-mcp.exe`, `docker-agent.exe` ... with the argument
`docker-cli-plugin-metadata`; 15 at once for the first `docker info` of k1, 14 in p9). k1 ran six `docker info` before its `docker run`
(`--format "{{json .}}"` three times, `--format "'{{json .SecurityOptions}}'"`, `-f {{.Driver}}`, `-f "{{json .DriverStatus }}"`), plus
`docker inspect --type=image <image>`, the two pulls, `docker network ls --filter=name=^kind$ --format={{.ID}}` and `docker network create -d=bridge -o
com.docker.network.bridge.enable_ip_masquerade=true -o com.docker.network.driver.mtu=1500 --ipv6 --subnet fc00:f853:ccd:e793::/64 kind` (the network
`kind` was absent at the start of pass 2). A full creation of pass 1 showed 32 descendants, 31 of them
`docker.exe` (p3: `ps`, `pull`, `info`, `run`, `logs -f`, `exec ... kubeadm init`, `exec -i ... kubectl apply`, then 20 `exec ... kubectl get nodes`
about every 0.6 s during the wait; some short-lived ones were missed by the 0.5 s sampling).

## 4. Environment and provider

`get clusters`, kind N, nothing else changed (p2):

| Variable, as Windows stores the name | Value | Exit | stderr |
|---|---|---|---|
| none | | 0 | `No kind clusters found.` |
| `KIND_EXPERIMENTAL_PROVIDER` | `docker` | 0 | see below |
| `kind_experimental_provider` | `docker` | 0 | see below |
| `KIND_EXPERIMENTAL_PROVIDER` | `podman` | 1 | the text below |
| `KIND_EXPERIMENTAL_PROVIDER` | `bogus` | 0 | `ignoring unknown value "bogus" for KIND_EXPERIMENTAL_PROVIDER`, then `No kind clusters found.` |

In pass 1 the two `docker` rows left **one** pair of files (limits of the method). Pass 2 (p2b) ran them again under distinct labels, each with the
variable set alone (the script's process held no other `KIND_*` variable; the upper-case one was removed before the lower-case one was set). Notes,
exact:

```
requested name KIND_EXPERIMENTAL_PROVIDER: name as stored by Windows after Set-Item: KIND_EXPERIMENTAL_PROVIDER
what a child process sees: KIND_EXPERIMENTAL_PROVIDER=docker
2026-12-02T14:27:31.0165519Z get-clusters-upper-docker exit=0 seconds=0,5 :: kind-v0.33.0.exe get clusters
requested name kind_experimental_provider: name as stored by Windows after Set-Item: kind_experimental_provider
what a child process sees: kind_experimental_provider=docker
2026-12-02T14:27:31.5446484Z get-clusters-lower-docker exit=0 seconds=0,5 :: kind-v0.33.0.exe get clusters
```

(`what a child process sees` is the output of `cmd.exe /c set KIND_EXP` started by the script: the name reaches a child with the spelling it was
stored with.) stderr of `get-clusters-upper-docker` and of `get-clusters-lower-docker`, identical, exact:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
No kind clusters found.
```

So: Windows **stores the name as it was written** (`kind_experimental_provider` stays in lower case and a child sees it so), and the tool **reads the
provider variable whatever the case of its name**: with only `kind_experimental_provider=docker` in its environment it printed `using docker due to
KIND_EXPERIMENTAL_PROVIDER`. Hypothèse: the tool reads it through the Windows environment lookup, which ignores case. Two names differing only by case
in one environment block were not built (PowerShell cannot).

`podman` as the provider, no `podman` on the `PATH` of the script's process (exit 1):

```
using podman due to KIND_EXPERIMENTAL_PROVIDER
enabling experimental podman provider
ERROR: failed to check podman version: command "podman --version" failed with error: exec: "podman": executable file not found in %PATH%

Command Output: 
```

Other points:

| Point | Measured |
|---|---|
| Name of the path variable | stored as `Path` (`path variable name as stored: Path`) |
| `KUBECONFIG` | the tool, given `--kubeconfig`, did not create the file named by `KUBECONFIG` (section 2, decoy). Whether it reads that variable was not tested further |
| Proxy, variables set | `HTTPS_PROXY` and `HTTP_PROXY` (upper case only) set to `http://ddmcanary:canary-secret-0000@127.0.0.1:9`. The canary is in the **argv of the engine's `run`**, written by the tool, as six `-e NAME=value` (both cases, `NO_PROXY` first), and in **`Config.Env` of the node**. It is in no other file of the run: the script's search reported `files holding the proxy canary: p9-proxy\proxy-env.stdout.txt, p9-proxy\proxy.tree.txt`, so not in kind's stderr or stdout (the creation was stopped before any error; no kubeconfig was written) |
| Who could read the argv | the same non-elevated account read the full command line through `Win32_Process`. Other accounts: not measured |
| `NO_PROXY` of the node | `fc00:f853:ccd:e793::/64,172.18.0.0/16,10.96.0.0/16,10.244.0.0/16,ddmeasure-p-control-plane,.svc,.svc.cluster,.svc.cluster.local` (the user wrote none), as on Linux with Docker |
| Proxy, no variable set | the node has `"HTTP_PROXY=","HTTPS_PROXY=","NO_PROXY="` (empty), as on Linux. The proxy of Docker Desktop itself (`HTTP Proxy: http.docker.internal:3128` in `docker info`) did not reach the node |
| Lower-case proxy variables alone | not measured |

The `docker run` of the proxy creation, exact (tree of p9, t+2.0 s):

```
t+2,0s pid=39788 ppid=15112 docker.exe :: docker run --name ddmeasure-p-control-plane --hostname ddmeasure-p-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-p --net kind --restart=on-failure:1 --init=false --cgroupns=private -e NO_PROXY=fc00:f853:ccd:e793::/64,172.18.0.0/16,10.96.0.0/16,10.244.0.0/16,ddmeasure-p-control-plane,.svc,.svc.cluster,.svc.cluster.local -e no_proxy=fc00:f853:ccd:e793::/64,172.18.0.0/16,10.96.0.0/16,10.244.0.0/16,ddmeasure-p-control-plane,.svc,.svc.cluster,.svc.cluster.local -e HTTP_PROXY=http://ddmcanary:canary-secret-0000@127.0.0.1:9 -e http_proxy=http://ddmcanary:canary-secret-0000@127.0.0.1:9 -e HTTPS_PROXY=http://ddmcanary:canary-secret-0000@127.0.0.1:9 -e https_proxy=http://ddmcanary:canary-secret-0000@127.0.0.1:9 --publish=127.0.0.1:49275:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
```

`Config.Env` of that node, exact:

```
["no_proxy=fc00:f853:ccd:e793::/64,172.18.0.0/16,10.96.0.0/16,10.244.0.0/16,ddmeasure-p-control-plane,.svc,.svc.cluster,.svc.cluster.local","HTTP_PROXY=http://ddmcanary:canary-secret-0000@127.0.0.1:9","http_proxy=http://ddmcanary:canary-secret-0000@127.0.0.1:9","HTTPS_PROXY=http://ddmcanary:canary-secret-0000@127.0.0.1:9","https_proxy=http://ddmcanary:canary-secret-0000@127.0.0.1:9","KUBECONFIG=/etc/kubernetes/admin.conf","KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER","NO_PROXY=fc00:f853:ccd:e793::/64,172.18.0.0/16,10.96.0.0/16,10.244.0.0/16,ddmeasure-p-control-plane,.svc,.svc.cluster,.svc.cluster.local","PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin","container=docker"]
```

## 5. Host paths and loopback

Five creations, each with one read-only `extraMounts` entry (`hostPath` single-quoted in the YAML, `containerPath: /ddm`) to a directory holding
`probe.txt` (`ddmeasure` LF). For the three that started, the script read the mounts and the file after ` ✓ Preparing nodes`, then stopped the tool and
deleted the cluster.

| Form | `hostPath` | Result | `Mounts[].Source` reported by the engine | `cat /ddm/probe.txt` in the node |
|---|---|---|---|---|
| drive letter, backslashes | `C:\ddmeasure\ddmeasure-out\work\mnt` | accepted | `"C:\\ddmeasure\\ddmeasure-out\\work\\mnt"` (JSON), i.e. the path as given | `ddmeasure` |
| drive letter, slashes | `C:/ddmeasure/ddmeasure-out/work/mnt` | accepted | `"C:/ddmeasure/ddmeasure-out/work/mnt"`, as given | `ddmeasure` |
| a space | `C:\ddmeasure\ddmeasure-out\work\with space` | accepted | `"C:\\ddmeasure\\ddmeasure-out\\work\\with space"`, as given | `ddmeasure` |
| `\\?\` prefix | `\\?\C:\ddmeasure\ddmeasure-out\work\mnt` | **refused by the engine's client**, exit 1, 1.5 s | | |
| UNC | `\\localhost\C$\ddmeasure\ddmeasure-out\work\mnt` | **refused by the engine (daemon)**, exit 1, 1.5 s | | |

In the three accepted cases the mount is `"Mode":"ro","RW":false,"Propagation":"rprivate"`. The argv the tool gave the engine was recorded only for
the two refused forms (the tree was off in p8): `'--volume=<hostPath>:/ddm:ro'` (the quotes are the tool's, in its error message). Hypothèse: the
accepted forms were passed the same way.

`\\?\` (the engine's client splits on the colons):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-m4" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
ERROR: failed to create cluster: command "docker run --name ddmeasure-m4-control-plane --hostname ddmeasure-m4-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-m4 --net kind --restart=on-failure:1 --init=false --cgroupns=private '--volume=\\?\C:\ddmeasure\ddmeasure-out\work\mnt:/ddm:ro' --publish=127.0.0.1:60905:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5" failed with error: exit status 125

Command Output: docker: invalid spec: \\?\C:\ddmeasure\ddmeasure-out\work\mnt:/ddm:ro: too many colons

Run 'docker run --help' for more information
```

UNC (the message of the engine holds a Go formatting artefact, `%!(EXTRA string=...)`, reproduced as is):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Creating cluster "ddmeasure-m5" ...
 • Ensuring node image (kindest/node:v1.37.0) 🖼️  ...
 ✓ Ensuring node image (kindest/node:v1.37.0) 🖼️
 • Preparing nodes 📦   ...
 ✗ Preparing nodes 📦 
ERROR: failed to create cluster: command "docker run --name ddmeasure-m5-control-plane --hostname ddmeasure-m5-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddmeasure-m5 --net kind --restart=on-failure:1 --init=false --cgroupns=private '--volume=\\localhost\C$\ddmeasure\ddmeasure-out\work\mnt:/ddm:ro' --publish=127.0.0.1:49270:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5" failed with error: exit status 125

Command Output: docker: Error response from daemon: \\localhost\C$\ddmeasure\ddmeasure-out\work\mnt%!(EXTRA string=is not a valid Windows path)

Run 'docker run --help' for more information
```

Both refusals: ` ✗ Preparing nodes` with **no** `Deleted nodes:` line; `leftover containers of ddmeasure-m4: ` (none) and the same for `m5`, read right
after the call; the `delete` 1.6 s later printed only `Deleting cluster "<name>" ...`.

Loopback (p3, `ddmeasure-a`, `apiServerAddress: "127.0.0.1"`, one mapping `containerPort: 30080`, `hostPort: 18082`, `listenAddress: "127.0.0.1"`):

| Point | Measured |
|---|---|
| API port, by `docker port ddmeasure-a-control-plane 6443/tcp` | `127.0.0.1:57012` (random high port) |
| `HostConfig.PortBindings` | `{"30080/tcp":[{"HostIp":"127.0.0.1","HostPort":"18082"}],"6443/tcp":[{"HostIp":"127.0.0.1","HostPort":"57012"}]}` |
| TCP connection from Windows to the API port | `tcp 127.0.0.1:57012 connected=True` |
| TCP connection from Windows to the published port | `tcp 127.0.0.1:18082 connected=True` |
| The run argv | `--publish=127.0.0.1:18082:30080/TCP --publish=127.0.0.1:57012:6443/TCP` |

A TCP connection only: no HTTP request was sent to the API server, and nothing in the cluster served NodePort 30080. Hypothèse: the connection to
18082 was accepted by Docker Desktop's port forwarder on the Windows side, so `connected=True` proves a listener on Windows, not a service behind
it. The refusal of the Windows-held port (section 1: `exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081`) shows that the
engine listens on the Windows side, on `127.0.0.1`, IPv4. Reachability from another interface or another machine, and `::1`, were not tested.

## 6. Engine states

| State | `docker version` | `docker info` | `kind get clusters` | `kind create` | `kind delete` |
|---|---|---|---|---|---|
| Running (p0) | exit 0, client and server sections | exit 0; the mode is the line `OSType: linux` (`{{.OSType}}` gives `linux`) | exit 0 | works (section 1) | works (section 1) |
| **Stopped** (Docker Desktop quit by the user; pass 1 p11, pass 2 p11b) | exit 1, client section on stdout, the line below on stderr | exit 1 in both passes, client section then `Server:` on stdout, the line below on stderr (the stdout and stderr of the two passes are identical) | exit 1 in both passes, text below (identical in both passes) | exit 1, 0.5 s, text below | **exit 1**, 0.5 s, text below (pass 2) |
| **Client absent** (every directory holding `docker.exe` removed from the process's `Path`, p2) | not run | not run | exit 1, text below | exit 1, 0.5 s, text below | not run |
| Access to the pipe refused, Windows containers mode | **not measured** | | | | |

stderr of `docker version` and of `docker info`, engine stopped (the same line for both; the end is a message of Windows in the language of the
system):

```
failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.
```

stdout of `docker version`, engine stopped:

```
Client:
 Version:           29.9.2
 API version:       1.56
 Go version:        go1.26.10
 Git commit:        a82e528
 Built:             Tue Oct 20 19:44:07 2026
 OS/Arch:           windows/amd64
 Context:           desktop-linux
```

`kind get clusters`, engine stopped:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
ERROR: failed to list clusters: command "docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}'" failed with error: exit status 1

Command Output: failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.
```

`kind create cluster`, engine stopped (the `Command Output:` line is the zero-valued JSON of `docker info`, in which `"OSType":""`; the engine's line
comes after it):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
ERROR: failed to create cluster: failed to get docker info: command "docker info --format '{{json .}}'" failed with error: exit status 1

Command Output: {"ID":"","Containers":0,"ContainersRunning":0,"ContainersPaused":0,"ContainersStopped":0,"Images":0,"Driver":"","DriverStatus":null,"Plugins":{"Volume":null,"Network":null,"Authorization":null,"Log":null},"MemoryLimit":false,"SwapLimit":false,"CpuCfsPeriod":false,"CpuCfsQuota":false,"CPUShares":false,"CPUSet":false,"PidsLimit":false,"IPv4Forwarding":false,"Debug":false,"NFd":0,"OomKillDisable":false,"NGoroutines":0,"SystemTime":"","LoggingDriver":"","CgroupDriver":"","NEventsListener":0,"KernelVersion":"","OperatingSystem":"","OSVersion":"","OSType":"","Architecture":"","IndexServerAddress":"","RegistryConfig":null,"NCPU":0,"MemTotal":0,"GenericResources":null,"DockerRootDir":"","HttpProxy":"","HttpsProxy":"","NoProxy":"","Name":"","Labels":null,"ExperimentalBuild":false,"ServerVersion":"","Runtimes":null,"DefaultRuntime":"","Swarm":{"NodeID":"","NodeAddr":"","LocalNodeState":"","ControlAvailable":false,"Error":"","RemoteManagers":null},"LiveRestoreEnabled":false,"Isolation":"","InitBinary":"","ContainerdCommit":{"ID":""},"RuncCommit":{"ID":""},"InitCommit":{"ID":""},"SecurityOptions":null,"CDISpecDirs":null,"Warnings":null,"ClientInfo":{"Debug":false,"Version":"29.9.2","DefaultAPIVersion":"1.56","GitCommit":"a82e528","GoVersion":"go1.26.10","Os":"windows","Arch":"amd64","BuildTime":"Tue Oct 20 19:44:07 2026","Context":"desktop-linux","Plugins":[{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v1.152.0","ShortDescription":"Docker AI Agent Runner","Name":"agent","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-agent.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v1.33.0","ShortDescription":"Docker AI Agent - Ask Gordon","Name":"ai","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-ai.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.38.1","ShortDescription":"Docker Buildx","Name":"buildx","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-buildx.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v5.6.1","ShortDescription":"Docker Compose","Name":"compose","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-compose.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"0.49.0","ShortDescription":"Get a shell into any image or container","Name":"debug","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-debug.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"4.96.3","ShortDescription":"Docker Desktop commands","Name":"desktop","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-desktop.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.0.9","ShortDescription":"CLI for managing Docker Hardened Images","Name":"dhi","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-dhi.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.2.32","ShortDescription":"Manages Docker extensions","Name":"extension","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-extension.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v1.4.1","ShortDescription":"Creates Docker-related starter files for your project","Name":"init","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-init.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.44.2","ShortDescription":"Docker MCP Plugin","Name":"mcp","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-mcp.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v1.2.9","ShortDescription":"Docker Model Runner","Name":"model","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-model.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.7.19","ShortDescription":"Docker Offload","Features":{"cloud-context-resolver":true},"Name":"offload","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-offload.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.3.2","ShortDescription":"Docker Pass Secrets Manager Plugin (beta)","Name":"pass","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-pass.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v0.13.0","ShortDescription":"\"docker sandbox\" is deprecated, use Docker Sandboxes instead","URL":"https://www.docker.com/products/docker-sandboxes","Hidden":true,"Name":"sandbox","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-sandbox.exe"},{"SchemaVersion":"0.1.0","Vendor":"Docker Inc.","Version":"v1.27.0","ShortDescription":"Docker Scout","Name":"scout","Path":"C:\\Program Files\\Docker\\cli-plugins\\docker-scout.exe"}],"Warnings":null}}
failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.
```

`kind delete cluster --name ddmeasure-s --kubeconfig <home>\.kube\devdesk-ddmeasure-s.yaml`, engine stopped (pass 2, exit 1; the cluster did
not exist):

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
Deleting cluster "ddmeasure-s" ...
ERROR: failed to delete cluster "ddmeasure-s": error listing nodes: failed to list nodes: command "docker ps -a --filter label=io.x-k8s.kind.cluster=ddmeasure-s --format '{{.Names}}'" failed with error: exit status 1

Command Output: failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.
```

`kind get clusters`, client absent:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
ERROR: failed to list clusters: command "docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}'" failed with error: exec: "docker": executable file not found in %PATH%

Command Output: 
```

`kind create cluster`, client absent:

```
using docker due to KIND_EXPERIMENTAL_PROVIDER
ERROR: failed to create cluster: failed to get docker info: command "docker info --format '{{json .}}'" failed with error: exec: "docker": executable file not found in %PATH%

Command Output: 
```

The Windows words are `executable file not found in %PATH%` (Linux: `$PATH`) and, for an engine that does not answer, `failed to connect to the
docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: `
followed by a localized message of Windows (Linux, probe section 4: `Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?`).

Reading of the engine-stopped texts, seven calls (`docker version`, `docker info` twice, `kind get clusters` twice, `kind create`, `kind delete`), all
exit 1:

| Point | Measured |
|---|---|
| The engine's line | always the same, exact: `failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.` |
| Where it is | alone on stderr for `docker version` and `docker info`; after `Command Output: ` on the same line for `kind get clusters` and `kind delete`; on the line **after** the JSON `Command Output:` line for `kind create` |
| The part in French | `Le fichier spécifié est introuvable.`, the message of Windows for "file not found" (the pipe does not exist while Docker Desktop is stopped). Everything before `open //./pipe/dockerDesktopLinuxEngine: ` is in English |
| Stable markers in the text | the start `failed to connect to the docker API at ` (it is the DK-B prefix of OC-24, `internal/docker/unavailable.go`, read lower-cased, which matches it), the endpoint `npipe:////./pipe/dockerDesktopLinuxEngine` (the current context's) and `check if the path is correct and if the daemon is running` |
| The tool's own words | `ERROR: failed to list clusters: ...`, `ERROR: failed to delete cluster "ddmeasure-s": error listing nodes: failed to list nodes: ...`, `ERROR: failed to create cluster: failed to get docker info: ...`, each `... failed with error: exit status 1`, as on Linux |
| `delete` with the engine stopped | **fails** (exit 1) after printing `Deleting cluster "ddmeasure-s" ...`, as on Linux (probe section 4): it is not the "exit 0, nothing happened" of an unknown cluster |

Not measured: `kind version` with the engine stopped.

## 7. A file held open

The kubeconfig of the last cycle (`~\.kube\devdesk-ddmeasure-a.yaml`, a running cluster) was opened by the script with `FileMode.Open`,
`FileAccess.Read`, `FileShare.ReadWrite`: reading and writing shared, **deleting not shared** (a simulated antivirus). While it was held:

| Call | Result |
|---|---|
| `kind delete cluster --name ddmeasure-a --kubeconfig <that file>` | **exit 0**, 1.5 s, `Deleted nodes: ["ddmeasure-a-control-plane"]`; the tool reported no error, and the file was rewritten to the 28-byte residue (same hex as section 2, same owner and DACL, one name) |
| `.NET File.Delete` of the file | `File.Delete while held: Le processus ne peut pas accéder au fichier '<home>\.kube\devdesk-ddmeasure-a.yaml', car il est en cours d'utilisation par un autre processus. hresult=0x80070020` (Win32 error 32, `ERROR_SHARING_VIOLATION`) |

After the handle was closed: a second `delete` exit 0 (`Deleting cluster "ddmeasure-a" ...` only), then the file was removed (`file gone after release: True`).

Go's `os.Remove` was not called. Hypothèse: it fails the same way (Win32 error 32), since it deletes through the same system call. A holder that
does **not** share writing (an antivirus that opens with read sharing only) was not measured: the tool's rewrite of the file might then fail.

## 8. Podman

**Not measured.** Podman was not installed or run for this measure. What the run saw: a Docker context `podman-machine-default` exists, and
`podman` was not on the `PATH` of the script's process (section 4, `exec: "podman": executable file not found in %PATH%`). No verdict for Q1 of OC-87.

## What this means for the design

One line per point; "Feeds" names the story.

**OC-87c (judging the dedicated file by its ACL).**
- A kubeconfig the tool creates in `~\.kube` is owned by the user's SID (even from a filtered administrator token), has one name, and a DACL that is
  **only inherited**: SYSTEM, BUILTIN\Administrators and the user, `FullControl`. That is exactly the "owner = me, SYSTEM and Administrators
  tolerated" reading of Q2 of OC-87; a judgement that tolerates nothing but the user would refuse every file the tool creates on this machine, before DevDesk changes its DACL.
- `~\.kube` of this profile carries the same three inherited ACEs; a directory the tool creates (for `delete`) inherits the same.
- The link count was readable without elevation (`fsutil hardlink list`): one name.
- The residue is 28 bytes and a cluster's kubeconfig 5628 to 5630 bytes: the 64-byte threshold of `ResidueMaxBytes` holds on Windows.
- A delete of a file held without `FILE_SHARE_DELETE` gives `0x80070020` (sharing violation) to .NET, after the tool deleted the cluster and exited
  0: criterion 6 of OC-87c (a locked file is a classified error, the cluster already gone) is the state this produces.
- Open: the ancestors of the profile up to the root, a redirected or OneDrive profile, FAT, a standard account, a real antivirus.

**OC-87d (making the file private).**
- The tool sets no DACL of its own: if DevDesk wants a protected DACL, it has to set it itself after `create` (by handle), as OC-87d plans. The
  tool keeps rewriting the same file in place (the residue after `delete` keeps the inherited DACL).
- The DACL a `~\.kube` gets when the **tool** creates it during `create` was not measured (it existed); the directory created during `delete`
  inherited from the profile.

**OC-87e (`Y` for PowerShell and cmd).**
- The tool accepts `--kubeconfig` with backslashes, and a path with a space as one argument (`delete` exit 0). It prints the path in single quotes in its
  footer. Nothing was measured in a real shell: criterion 5 is whole.

**OC-87f (child environment and stopping children).**
- **A child of the tool outlived it** (section 3, pass 2): `TerminateProcess` of the tool left its `docker run` alive at least 0.7 s, and
  that client created the node after the tool was gone. Other clients (`docker exec ... kubeadm init`, `docker logs -f`) ended within 0.6 s, and no
  descendant was alive 2.2 s after either kill. These are the observations the job object question of OC-87f needs; the decision is OC-87f's.
- Whatever the clients do, **the work already handed to the engine goes on**: the node created by the surviving `docker run` runs, and in k2
  `kubeadm init` kept running inside the node after its client died, until the control plane was up. Ending the client processes (by the tool's end,
  or by a job object) does not stop that work; only a `delete` does (it did, in 1 s, in every case).
- The tree has at least two levels below the tool (`docker.exe`, then the CLI plugins each `docker info` starts) and a long-lived child during a
  creation (`docker logs -f`).
- After a kill the node keeps running and no kubeconfig is written, as on Linux: OC-64's cleanup (a `delete` with the dedicated path) works here.
  A node can appear after the tool is gone (k1): a list read right at the end of the tool may not show it yet.
- The provider line is printed on every call with the variable set; an unknown value is ignored with a line; the name `Path` is stored as `Path`.
  **The tool reads the provider variable whatever the case of its name** (`kind_experimental_provider=docker` alone gives `using docker due to
  KIND_EXPERIMENTAL_PROVIDER`), and Windows passes a name to a child in the case it was stored with (section 4).
- S9: on Windows too, the tool writes the proxy values into the argv of the engine's `run` and into `Config.Env` of the node; the argv is readable by
  the same account through `Win32_Process`. DevDesk's own argv is not involved (the known limit of `clusters.md` holds as written).
- The exit code of a process ended by `Stop-Process -Force` was `-1`. Hypothèse: a cancellation through `exec.CommandContext` (exit code 1) leaves the
  same state; not measured.

**OC-87g (mounts).**
- `C:\...`, `C:/...` and a path with a space are accepted and readable in the node; the engine reports the path exactly as given (no conversion).
- `\\?\C:\...` is refused by the engine's client before anything is created (`invalid spec: ... too many colons`), UNC by the daemon (`... is not a
  valid Windows path`), each in 1.5 s, nothing left; neither has a `Deleted nodes:` line. DevDesk can pass the drive-letter forms and refuse the two
  others before the tool, or let the engine refuse them (the texts are now measured).
- Open: links, junctions, 8.3 names, mapped network drives, `/c/...` forms.

**OC-87h (enabling Windows).**
- The steps, their order and their bytes are the Linux ones; durations here: 29 to 30 s with the image present, 50 s (N) and 76 s (N-1) with it absent;
  `delete` 1.5 s. No unexpected failure in 5 full creations.
- `OSType: linux` is the field that says the mode; with the engine stopped `docker info --format '{{json .}}'` still prints JSON, with `"OSType":""`.
- The engine-stopped and client-absent texts on Windows are not the Linux ones (`%PATH%`, `failed to connect to the docker API at npipe:...` with a
  localized end). With the engine stopped, `get clusters`, `create` and `delete` all exit 1 (section 6); `delete` therefore cannot be read as a
  success when the engine is down, on Windows as on Linux. Hypothèse: in DevDesk's order (`readClusters` reads the engine before the tool starts), an engine that is stopped is seen first by
  the engine layer, whose DK-B prefix `failed to connect to the docker api at ` (OC-24, `internal/docker/unavailable.go`) matches the start of the
  Windows line; the tool's own classification would see the texts only in a race.
- A host port held by a Windows process gives a text of Docker Desktop that no marker reads today, with a localized end.
- Open: the pipe refused, Windows containers mode, Podman, a full cycle by DevDesk itself (its criterion 5), N-1 with the image present.

**Points of `clusters.md` and of the probe that this run closes (not contradictions).**
- `--wait` written `5m0s` is accepted by the tool (`clusters.md`, Known limits, said it had not been run), and a wait longer than the readiness ends the step
  with ` ✓ Waiting ...` followed by ` • Ready after <n>s 💚` (the probe, section 5, said this was not measured). Measured with the Windows binaries only.
- `kind version` output is measured (also by the probe on Linux): `kind v0.33.0 go1.26.7 windows/amd64`.

## Not measured, and limits

- **The pipe refusing access** (story criterion 6): it needs removing the account from `docker-users`, which needs elevation and changes the machine.
- **Windows containers mode** (criterion 6): switching Docker Desktop was not done.
- **Podman** (criterion 7): not installed, not run (section 8).
- **A standard account** (criterion 1): the account is a non-elevated member of Administrators. The owner of the files is the user's SID (section 2);
  whether a standard account gets the same DACL was not measured.
- **The Hyper-V backend**: only the WSL2 backend in place.
- **What `os.Environ()` and `exec.Cmd.Env` give for two names that differ only by case** (criterion 4, second half): PowerShell cannot set two such
  variables; it needs a Go program (OC-87b). Hypothèse (protocol): Go deduplicates `Env` without regard to case on Windows and keeps the last value.
- **Cancellation through a Go context** (criterion 3, second case): only `TerminateProcess` by `Stop-Process -Force` was run.
- **Survival of the children for a kill at other moments** (criterion 3): one kill on the `docker run` of the node and one on the `kubeadm init`
  client, once each; a kill during the pull, during `kubectl apply` or during the wait, and repetitions, were not run. A process shorter than the
  sampling interval (about 120 to 160 ms) can be missing from the trees.
- Lower-case proxy variables alone: not run.
- **The `KUBECONFIG` lines of `Y` in real shells** (OC-87e criterion 5).
- `kind version` with the engine stopped; the engine uninstalled (only `docker.exe` removed from the process's `Path` was run).
- kind N-1 with the image present; the pull time of N-1; per-step durations.
- What the tool gives a `~\.kube` it creates during `create` (it existed); whether `delete` created the directory `with space`.
- The ancestors of the profile (`C:\Users`, `C:\`), a redirected or OneDrive profile, FAT, network drives, links and junctions, 8.3 names.
- A holder of the file that does not share writing; Go's `os.Remove` on a held file (.NET `File.Delete` was run).
- The API server answering over HTTP (only a TCP connection), `::1`, reachability from another interface or machine.
- The visibility of the tool's argv (proxy) to another account.
- Lock files next to the kubeconfig; the anonymous `/var` volume of a node after `delete`; two clusters at once; parallel creations; memory; stop and
  start of a node; name length limits; multi-node profiles.
- Why the pull of pass 2 ran twice.
- All figures come from two runs on one workstation (16 CPUs for the engine): a lower bound of nothing and an upper bound of nothing.

## Contradictions with the assumptions (noted, not corrected)

- **`executable file not found in $PATH`.** The classification table of `clusters.md` ("Classification", row `ClassEngineUnavailable`) reads an
  `ERROR:` line with `executable file not found in $PATH`; on Windows the tool writes `executable file not found in %PATH%` (section 6, and the podman
  variant in section 4).
- **`Cannot connect to the Docker daemon at `.** The same row reads a line that starts with it; with Docker Desktop on Windows the engine's line is
  `failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open
  //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.` (after `Command Output: ` for `get clusters` and `delete`), and for `create`
  it comes on the line **after** the `Command Output:` line that holds the JSON (section 6).
- **Where the engine's words of a port taken are.** `clusters.md` ("Classification", the name and port rows) reads the port only on the lines "up
  to and including the first `Command Output:` line", and the comment of `toolLines` (`internal/kind/classify.go`) says "the measured engine words of
  a port taken are on that line". Here (Docker Desktop, engine 29.9.2) the `Command Output:` line holds the 64-hex ID of the container the engine
  created, and `Bind for 127.0.0.1:18082 failed: port is already allocated` is on the **next** line (section 1). Read as written, that rule would not
  see the port on this text. The Linux text in `measured_create_test.go` (`measuredPortTaken`) is **assembled** with the engine's words on the
  `Command Output:` line; whether Docker on Linux also prints the ID first is not established by this measure.
- **A port held by another process of the host.** The table knows two texts of a port taken (`Bind for <a>:<p> failed: port is already allocated`,
  `rootlessport listen tcp...`); on Windows a port held by a Windows process gives `docker: Error response from daemon: ports are not available:
  exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081: bind: ` and a localized message (section 1).
- **A kubeconfig "0600 exactly".** `.claude/CLAUDE.md` (D194) and `clusters.md` describe the dedicated file as `0600`, owned by the user; on Windows the
  tool's file is owned by the user but its DACL, inherited, gives `FullControl` to SYSTEM and BUILTIN\Administrators too (section 2). (On Windows the
  backend is not declared today, `kubeconfig_other.go`, so nothing relies on it yet.)
- **The exact `KIND_` prefix.** `clusters.md` ("The environment of the tool") drops the inherited names that start with the exact prefix `KIND_` and keeps
  `kind_x`. On Windows the tool read `kind_experimental_provider` as its provider variable (section 4, pass 2), and Windows hands that name to the child
  in lower case: a lower-case `kind_*` variable kept by that rule reaches a tool that reads it. Only the provider variable was measured; the other
  `KIND_*` variables are Hypothèse: read the same way.
- **A cancel "kills the process and nothing else".** `clusters.md` ("The runner") stops a cancelled run by killing the tool through
  `exec.CommandContext`, with `WaitDelay` 5 s "so a grandchild that keeps a pipe does not hold `Run` after the kill". On Windows the end of the tool
  did not end its children: a `docker run` outlived it and created the node (section 3). No child was alive 2.2 s after the kill here, inside
  `WaitDelay`; but what the clients had started in the engine went on. Not a contradiction of the text as written, which promises nothing about the
  children; noted because the runner's description reads as if the kill stopped the operation.
- **`removeDedicated` after an exit 0.** `clusters.md` removes any regular file at the dedicated path after the tool exits 0; on Windows a holder that does
  not share deletion makes that removal fail with a sharing violation **after** the cluster was deleted and the tool exited 0 (section 7), a state the
  Linux model does not have.
- **`NodesMayRemain`.** `clusters.md` sets it for a `✗ Preparing nodes` line with no `Deleted nodes:` line (measured trigger: nodes that appear later on
  Docker). The `\\?\` and UNC refusals have that shape while no node was created (none right after the call, none when `delete` ran 1.6 s later); the
  flag would be set, and the list read again 30 s later, for a failure that leaves nothing. Not wrong (the flag says "may"), but a trigger the
  assumption did not name.
- **`kind version` "not measured".** `clusters.md` ("`Detect`") says the output of `version` is not measured; the probe measured it on Linux and this run
  on Windows (`kind v0.33.0 go1.26.7 windows/amd64`).

---

<!-- Outside the body of the measurement: a working list for OC-87h, to be removed or moved before the file enters the repository. -->

### Candidate texts for `internal/kind/measured_windows_test.go`

Each is in the body above, byte for byte; in a test `<home>` becomes `C:\Users\fixture-user` (protocol, section 4), the IDs become test values.

| ID | Text (exact, abridged only where marked) | Anchor |
|---|---|---|
| version 0.33 windows | `kind v0.33.0 go1.26.7 windows/amd64` | Machine, versions, method |
| version 0.32 windows | `kind v0.32.0 go1.26.3 windows/amd64` | Machine, versions, method |
| provider line | `using docker due to KIND_EXPERIMENTAL_PROVIDER` | section 1 (first line), section 4 |
| unknown provider | `ignoring unknown value "bogus" for KIND_EXPERIMENTAL_PROVIDER` | section 4 |
| wait 5m0s, ready | ` • Waiting ≤ 5m0s for control-plane = Ready ⏳  ...`, ` ✓ Waiting ≤ 5m0s for control-plane = Ready ⏳`, ` • Ready after 15s 💚` | section 1, stderr of a successful creation |
| footer with a Windows path | `kubectl cluster-info --context kind-ddmeasure-a --kubeconfig '<home>\.kube\devdesk-ddmeasure-a.yaml'` | section 1 |
| port taken by a cluster | the whole block, `Command Output: <64 hex>` then `docker: Error response from daemon: ... Bind for 127.0.0.1:18082 failed: port is already allocated` | section 1, stderr of a failed creation |
| port held by a Windows process | the whole block, `docker: Error response from daemon: ports are not available: exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081: bind: ...` | section 1 |
| invalid name | ``ERROR: failed to create cluster: 'ddmeasure_Bad' is not a valid cluster name, cluster names must match `^[a-z0-9.-]+$` `` | section 1 |
| docker client absent, list | `ERROR: failed to list clusters: command "docker ps -a ..." failed with error: exec: "docker": executable file not found in %PATH%` + `Command Output: ` | section 6 |
| docker client absent, create | `ERROR: failed to create cluster: failed to get docker info: command "docker info --format '{{json .}}'" failed with error: exec: "docker": executable file not found in %PATH%` + `Command Output: ` | section 6 |
| podman absent | `ERROR: failed to check podman version: command "podman --version" failed with error: exec: "podman": executable file not found in %PATH%` | section 4 |
| engine stopped, list | the `get clusters` block, `Command Output: failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; ...` | section 6 |
| engine stopped, create | the `create` block (JSON line, then the engine's line) | section 6 |
| engine stopped, delete | `Deleting cluster "ddmeasure-s" ...`, then `ERROR: failed to delete cluster "ddmeasure-s": error listing nodes: failed to list nodes: command "docker ps -a --filter label=io.x-k8s.kind.cluster=ddmeasure-s --format '{{.Names}}'" failed with error: exit status 1`, blank line, `Command Output: failed to connect to the docker API at npipe:...` (whole block in section 6), exit 1 | section 6 |
| provider in lower case | the same two lines as the upper-case one (`using docker due to KIND_EXPERIMENTAL_PROVIDER`, `No kind clusters found.`) with only `kind_experimental_provider=docker` set | section 4 |
| engine stopped, docker CLI | `failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable.` | section 6 |
| `\\?\` mount refused | `Command Output: docker: invalid spec: \\?\C:\ddmeasure\ddmeasure-out\work\mnt:/ddm:ro: too many colons` | section 5 |
| UNC mount refused | `Command Output: docker: Error response from daemon: \\localhost\C$\ddmeasure\ddmeasure-out\work\mnt%!(EXTRA string=is not a valid Windows path)` | section 5 |
| residue | `apiVersion: v1\nkind: Config\n` (28 bytes, hex in section 2) | section 2 |
| delete, one node / unknown | `Deleting cluster "<n>" ...` (+ `Deleted nodes: ["<n>-control-plane"]`) after the provider line | section 1, stderr of a delete |
