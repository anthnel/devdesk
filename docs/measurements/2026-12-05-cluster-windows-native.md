# Local clusters on native Windows: the first real run (OC-87)

Measurement note of 2026-12-05. It records the first run of the clusters on a native Windows machine. No DevDesk code was touched by this note.
Same convention as `docs/measurements/2026-12-04-cluster-rootless.md`: **Measured** = observed, reproduced as the person who ran it reported it; **Not measured** = not done, written as such. Nothing is guessed.

The facts come from one person, who ran DevDesk by hand and reported what they saw. No output was recorded by a tool, and no fixture was made.

## Machine, method

| Item | Value |
|---|---|
| Machine | One native Windows machine (not WSL), a normal user account |
| Windows version | not recorded |
| Docker Desktop version | not recorded |
| Container mode | Docker Desktop in Linux containers mode |
| Cluster tool version | not recorded |
| Account | the signed-in user of the machine; the name is left out of this note and written `<user>` |

Every path below shows `<user>` for the account name, and the SID of the account is not given. The AppContainer capability SID that appears in section 1 is a well-known identifier, the same on every machine.

## 1. First creation: refused before the tool started

Measured. Pressing `N`, then `Create` for the cluster `dev` was refused. The DevDesk log says:

```
ERROR [ui/clusters] create dev: cluster create failed: kubeconfig unsafe: the object belongs to a principal that is not trusted
```

This is the fail-closed path: the file layer judged the folders on the way to the dedicated kubeconfig and refused one, so the cluster tool was **not started** and nothing was created.

The cause was read from the output of `Get-Acl` on the folders, supplied by the person who ran it:

| Object | Owner | DACL, as relevant |
|---|---|---|
| `C:\` | TrustedInstaller | not given |
| `C:\Users` | SYSTEM | not given |
| `C:\Users\<user>` (the profile) | SYSTEM (`NT AUTHORITY\SYSTEM`) | holds a non-inheritable entry `(A;;0x100020;;;S-1-15-3-65536-…)` for an AppContainer capability SID |
| `C:\Users\<user>\.kube` | the user | purely inherited: SYSTEM, Administrators and the user in full control (FA) |

`C:\Users\<user>\.kube` already existed: another tool had created it before DevDesk ran.

The profile is therefore owned by SYSTEM, which the judge did not accept as an owner, and it carries a traverse-only entry for a principal that is not trusted. The mask `0x100020` is SYNCHRONIZE (`0x100000`) plus FILE_EXECUTE / FILE_TRAVERSE (`0x20`). The trailing part of the capability SID is cut here on purpose.

Not measured: whether other Windows versions or other profiles show the same shape.

## 2. The fix and the second creation

A fix was delivered for this case (`judgeHome`, DEVDESK-983: the profile folder may be owned by SYSTEM, and may let an untrusted principal traverse it and read its attributes, nothing more; the other folders and the file keep the strict rule). After it, the same creation was run again.

Measured, second attempt, **succeeded**:

- The cluster `dev` was created, with one `control-plane` node.
- `kubectl get nodes` showed the node `Ready`, age 73 s, with Kubernetes v1.34.0 on the node.
- The `:clusters` view listed the cluster. At the nodes level (`→`) it showed one node: `dev-control-plane`, role `control-plane`, state `running`, published port `127.0.0.1:54672/tcp`, container ID `<id>` (12 characters).

Not measured: how long the whole creation took as seen from DevDesk (only the node age, 73 s, was read), the output of the tool, and the DevDesk log of the success.

## 3. The access list of the file the tool wrote

Measured, with `icacls` on the dedicated kubeconfig `C:\Users\<user>\.kube\devdesk-dev.yaml` after the creation:

- three entries, each in full control `(F)`: the user, `NT AUTHORITY\SYSTEM` and `BUILTIN\Administrators`;
- **no inherited entry**, no `(I)` mark.

This is the protected DACL of three principals that D207 decides. The localized names of SYSTEM and Administrators were read in the machine's language; they are the same two principals.

Not measured: the DACL of a `.kube` folder that DevDesk creates itself (here the folder already existed, and DevDesk left it as it was), the owner of the file, and the descriptor read through a handle.

## 4. The `Y` lines under PowerShell

Measured. `Y`, then `Use this cluster only`, copied this line, pasted into PowerShell:

```
$env:KUBECONFIG = 'C:\Users\<user>\.kube\devdesk-dev.yaml'
```

`kubectl config get-contexts` then showed one context, `kind-dev`. The name of the context comes from the cluster tool, not from DevDesk, as `docs/architecture/clusters.md` says.

The `Add to KUBECONFIG` variant was tried and accepted by the person who ran it. No output of it was reported, so nothing more is written here.

Not measured: the cmd line of `Y` (both variants), a shell started by Windows Terminal with an unknown parent (the choice of shell), the paste of a path with a space or a non-ASCII character.

## 5. Deletion

Measured. `D` on the cluster, with the name typed again, was accepted. Afterwards the kubeconfig file was gone and the cluster was gone (no longer in the list).

Not measured: the time it took, the state of the Docker volumes afterwards, and a deletion while another program holds the file open.

## 6. The rest of the Kubernetes checks

The person who ran it reports that "all the k8s tests are OK". The list of those checks was not given, so it is not repeated here and nothing is added to it.

## What this validates, and what it does not

Validated **once, on one machine**, on 2026-12-05: the file layer of the dedicated kubeconfig on a real profile (the judgement of `C:\` down to `.kube`, once `judgeHome` was in), a creation with one node through Docker Desktop in Linux containers mode, the nodes level, the protected DACL on the created file, the PowerShell lines of `Y`, and a deletion that asks for the name again. The start of the tool and the removal both ran to the end on Windows, which also means the Windows way of starting the tool (a job object, `runner_windows.go`) completed without a failure; this is read from the code path, not from a separate observation.

**Not tested:**

- the cmd variant of `Y`;
- Docker Desktop in Windows containers mode (the refusal `Docker is in Windows containers mode` is written from the documentation, not observed);
- Podman on Windows (refused by construction, `Podman is not supported for clusters on Windows`);
- a domain account;
- a profile redirected to OneDrive or another share;
- an antivirus holding the file or a handle;
- the cancellation of a creation (a `K` in `:jobs` on a running creation, and the end of the tool and its children by the job object);
- a cluster of several nodes, stop and start (`K`), and the container list protection of a node on Windows;
- any other version of Windows, Docker Desktop or the cluster tool (none was recorded for this run), and any other machine.

So the claim is "validated once on one native Windows machine with Docker Desktop", and no more.
