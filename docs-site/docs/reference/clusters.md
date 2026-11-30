# Clusters

The Clusters view that shows these messages arrives in a later release.

DevDesk creates and lists local Kubernetes clusters through one external tool,
[kind](https://kind.sigs.k8s.io/). This page says what the machine needs before a
cluster can be created, and what each message about it means. DevDesk never
installs the tool, never downloads it and never changes your configuration to find
out whether it is there: it asks the tool for its path and its version, once.

## What the machine needs

| Need | Detail |
|---|---|
| A platform | Linux or WSL2. macOS, native Windows and WSL1 are not supported for now |
| The tool | the official `kind` binary, on your `PATH` |
| A container engine | Docker or Podman, chosen with `app.container_engine` (`auto`, `docker` or `podman`) |

### Install the tool

Download the official `kind` release binary for your platform from the project's
quick start page and put it on your `PATH` (for example in `/usr/local/bin`). DevDesk
uses the first `kind` it finds on `PATH` and shows its absolute path and version in the
header of the Clusters view.

### Tested versions

DevDesk is tested against two versions of the tool, the current one and the one before:

| Role | Version |
|---|---|
| Current (N) | 0.33.0 |
| Previous (N-1) | 0.32.0 |

Any other version still works as far as DevDesk can tell: nothing is greyed, and the
view only says the version was not tested. A patch version such as `0.33.1` falls in
that case.

### The container engine

The tool runs its nodes as containers, on the engine DevDesk itself uses. Set
`app.container_engine` to `auto`, `docker` or `podman`; the engine in use is the one
the rest of DevDesk shows. An explicit path to an engine binary cannot be handed to the
tool: DevDesk says so and asks you to write `docker` or `podman` instead. If the engine is
missing, stopped or refuses access, the Clusters view shows the same sentence as the
Containers view and the create key is greyed until it answers.

### The backend setting

`kubernetes.backend` names the tool DevDesk drives. Leave it out: the only accepted value
today is `kind`, which is also the default. Any other value is refused with a message that
quotes what you wrote and lists the accepted values, for example
`kubernetes.backend: unknown value "k3d" (accepted: kind)`, and nothing is run.

## What each message means

| Message | Meaning and what to do |
|---|---|
| `No cluster tool found on this machine` | There is no `kind` on `PATH`. Install it as described above, then press `ctrl+r` in the Clusters view |
| `Clusters are supported on Linux and WSL2 for now` | This machine is macOS, native Windows or WSL1. Use a Linux machine, or WSL2 on Windows |
| `The cluster tool version is not among the tested versions` | The version found is neither N nor N-1, or its version could not be read. Everything stays available; this is information, not a refusal |
| `The cluster tool did not answer when asked for its version` | The tool was found but did not answer the version question in time, or failed. Creating a cluster stays offered and will say what fails; the cause is in the log |
| `This build of DevDesk has no cluster backend` | This build of DevDesk was made without the tool's support. Install a regular release |
| `The configured container engine cannot be used for clusters` | `app.container_engine` is a path, or an engine the tool cannot use. Set it to `docker` or `podman` |

The detection runs when you open the Clusters view and again on `ctrl+r`, never at startup, and
it runs at most one command: the tool's `version`. It is forgotten when you switch context or
change the container engine in the configuration.
