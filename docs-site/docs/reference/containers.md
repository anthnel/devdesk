# Containers

`:containers` (aliases `:cont`, `:ct`) lists the containers of the engine set in
`app.container_engine` (Docker or Podman), with live CPU, memory, network and
block I/O figures read every 2 s. It opens on the running containers. Press `?`
in the view for every column.

## Keys

| Key | Does |
|---|---|
| `enter` | Open the engine's `inspect` in the [viewer](../explanation/viewer.md). Sensitive environment values are masked. |
| `L` | Open the last 500 log lines in the viewer |
| `T` | Open a shell in a running container |
| `K` | Choose an action that fits the state: stop, restart, pause, kill, start, resume. Kill asks a second time. |
| `D` | Delete, after a confirmation. A running container is offered *Stop and delete*, never a forced removal. |
| `P` | Remove the stopped containers listed in the confirmation |
| `Space` | Mark the container; `K` and `D` then act on the marked ones |
| `esc` | Clear the marks, or cancel an action on several containers |
| `J` | Go to the container's image in the OCI view |
| `S` | Scan the image the container was created from. The counts show in the `C`, `H` and `Scanned` columns. |
| `r` `p` `s` `t` | Show running, paused, stopped, or in-transition containers (cumulative) |
| `u` | Add the unhealthy running containers |
| `z` | Reset the filters and the search |
| `g` | Group by Compose project; press again to restore the previous order |
| `.` | Cycle the sort column |
| `/` | Search by name, image, state or Compose project |
| `ctrl+r` | Refresh |

A key with nothing to act on is greyed, and pressing it says why in the footer.

## Health, updates and Compose

- **Health** shows the container's healthcheck (healthy, starting, unhealthy),
  or `-` when there is none or it is not running.
- **Update** marks a container whose image is behind its registry. Pulling the
  new image does not clear it; recreating the container does.
- **Project** is the `com.docker.compose.project` label. On a container that
  shares its project with others, `K` and `D` first ask whether to act on this
  container or on the whole project. DevDesk runs no compose command and reads no
  compose file, so the start order is not guaranteed. Volumes are never deleted.

## Cluster nodes

A node of a [local cluster](clusters.md) cannot be deleted here: `D` is greyed on
it, a selection or a project is deleted without its nodes, and `P` keeps the
stopped ones. `K` still works and names the cluster.

## Launching a container

In `:oci`, on the Images tab, `N` offers **Run container** (or **Add tag**).
Launching never pulls an image.

- **Ports** are pre-filled from the image and published on `127.0.0.1` only. To
  expose one on the network, type the address (`0.0.0.0:8080:80`) in
  *Additional ports*; the footer warns.
- **Confirmations.** A mount of a sensitive part of the host (`/`, `/etc`, your
  home, `~/.ssh`, `~/.devdesk`, the engine socket, a folder holding one of them,
  or a path that cannot be read) asks first, and so does the `host` network.
  Cancel is the default.
- **Resources:** restart policy (`no`, `on-failure`, `unless-stopped`,
  `always`), memory limit (`512m`, `2g`), CPU limit (`1.5`), working directory.
- **Hardening** (off by default, `space` toggles): read-only root, drop all
  capabilities, no new privileges.
- **Names and ports.** Before creating anything, the form refuses a container name
  or a host port already in use. The port check is skipped when the engine is
  remote.
- **Environment values** are passed outside the command line, are not shown in
  the preview or the copied command (`ctrl+y`), and are not saved: only the names
  are remembered for the next launch.
