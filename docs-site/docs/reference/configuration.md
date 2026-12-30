# Configuration reference

Full `config.yaml` schema, grouped by top-level key. Every field has a
default — an absent key is not an error, `config.Default()` fills it in.

## `app:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `theme` | string | `default` | A theme name, or `auto`. `""`, `default`, or `dark` all mean the built-in dark theme, and DevDesk asks the terminal nothing. The 12 bundled themes (`catppuccin-mocha`, `github-light`, ...) are embedded in the binary and need no copying; a file of the same name in `~/.devdesk/themes/` takes precedence, and other files there are offered too. `auto` picks `theme_dark` or `theme_light` from the terminal's background (see below). An unknown, unreadable or invalid theme gives the built-in theme and a footer warning. DevDesk also sets the terminal's default background to the theme's for the session (OSC 11) and resets it on exit; not under `NO_COLOR` or in 16-colour terminals |
| `theme_dark` | string | `default` | Theme used when `theme: auto` and the terminal is dark, or does not answer. Same names as `theme` (not `auto`). Editable in `:cfg` > Appearance > Dark theme |
| `theme_light` | string | `github-light` | Theme used when `theme: auto` and the terminal is light. Editable in `:cfg` > Appearance > Light theme |
| `log_file` | string | | Path to the log file |
| `default_view` | string | `dashboard` | View opened at startup |
| `workspaces_dir` | string | `~/workspaces` | Scanned by Workspaces; default clone target for the forge explorer |
| `ide_command` | string | | Command run by `O` (open in IDE) |
| `terminal_command` | string | | e.g. `kitty --directory` — empty auto-detects |
| `pager` | string | | Command `V` pipes a container log into, e.g. `less -R`. Empty uses `PAGER`, then `less -R` (`more` on Windows). Starts an executable directly, with no shell: quotes group words, nothing is expanded, and a Windows `.bat` or `.cmd` script is discouraged. `-R` is added to `less` unless the line already has it |
| `terminal_new_window` | bool | `false` | `T` opens a separate terminal window instead of suspending the TUI in place. Off by default: no window can open under WSL, and none exists to open over SSH |
| `show_hidden_files` | bool | `false` | Whether Workspaces lists dot-prefixed entries — governs both the listing and what `S`/`F`/`A` act on |
| `secret_backend` | string | `auto` | `auto` \| `keyring` \| `git-credential` — pins the credential storage backend |
| `motion` | string | `blink` | `blink` \| `static` — whether a running row's activity dot blinks; `static` keeps it a steady `●`. Per context, exact case (`Static` is invalid). Editable in `:cfg` > Appearance > Motion. Any other value behaves as `blink` and logs `WARN [config] app.motion …` |
| `when_unfocused` | string | `pause` | `pause` \| `run` — what DevDesk does while the terminal has no focus: `pause` suspends the animation and the periodic dashboard and image reads, `run` suspends nothing. Per context, exact case. Editable in `:cfg` > Appearance > When unfocused. Any other value behaves as `pause` and logs `WARN [config] app.when_unfocused …` |
| `container_engine` | string | `auto` | `auto` \| `docker` \| `podman`, or an explicit path to a binary. `auto` picks Docker if it's on PATH, Podman otherwise. A pinned engine that isn't installed is an error, not a silent fall back to the other one — see [Container engine](../explanation/network.md#container-engine-docker-or-podman) |
| `gauge_glyph` | string | `shade` | `shade` \| `block` — the fill of the load gauges, the netdiag waterfall and the Agent usage breakdown bar. `shade` draws `░` for fill and track, told apart by color. `block` draws `█` over a `░` track; `█` has an ambiguous width and breaks the columns on a terminal that draws it double-width |

**`theme: auto`.** DevDesk asks the terminal once for its background color (OSC 11). It applies `theme_dark` first, waits up to 500 ms, then switches to `theme_light` if the terminal reports a light background. No answer (older tmux, some Terminal.app versions, conhost) keeps the dark theme, with no message. The answer is kept for the run; the terminal is not asked again, and a later change of terminal color is not followed. A custom theme used by `auto` must reach a 4.5:1 text contrast; below that, or if it is unreadable or invalid, DevDesk uses `default` and shows a footer warning, once per theme. Choosing a named theme in `:cfg` replaces `auto` and is saved. The `:cfg` row `Theme in use` shows the theme applied and why.

## `forge:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `type` | string | `gitlab` (empty means this) | `gitlab` \| `github` — exactly one per context |
| `url` | string | | Forge instance URL |
| `default_parent_group` | string | | GitLab only |
| `default_visibility` | string | | Default visibility for created resources |
| `clone_method` | string | | `ssh` or `https` |
| `pull.parallel_jobs` | int | | Concurrent clones during a bulk pull |
| `pull.include_archived` | bool | `false` | Include archived projects/repositories |

## `registry:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `url` | string | | Default OCI registry |
| `username` | string | | |
| `templates_repository` | string | | Unused. Repository templates are declared in `~/.devdesk/templates.yaml` and managed with `:templates`; the key is kept so older files still load |
| `cache_dir` | string | | Discovered-members cache |
| `registries` | list | | Additional named registries (`slug`, `provider`, `url`, `username`, `alias`). A new context starts with one entry, Docker Hub (`url: docker.io`, `slug: docker-io`, `auth_mode: anonymous`); existing contexts are not migrated, and a removed entry does not come back. See [Registries](../explanation/registries.md#the-default-docker-hub-entry) |

## `scan:`

What a scan looks for and what runs it are two questions: `categories:` turns
each kind of check on or off and ticks the tools that serve it, and `tools:`
holds each tool's own settings.

```yaml
scan:
  categories:
    vuln:      { enabled: true,  tools: [trivy] }
    secret:    { enabled: true,  tools: [trivy, gitleaks] }
    misconfig: { enabled: false, tools: [trivy] }
    license:   { enabled: false, tools: [trivy] }
    ci:        { enabled: false, tools: [plumber] }
  tools:
    trivy:
      source: auto            # auto | binary | image
      binary: ""
      image: ""
      config: ""              # trivy.yaml
      args: []                # e.g. [--skip-dirs, vendor]
      server: { enabled: false, url: "" }
      ignore_unfixed: false
      ignore_eol: false
    gitleaks:    { source: auto, binary: "", image: "", config: "", history: false }
    plumber:     { source: auto, binary: "", image: "", config: "" }
    kubeconform: { source: auto, binary: "", image: "", kubernetes_version: 1.36.0 }
    helm:        { source: auto, binary: "", image: "" }
    kustomize:   { source: auto, binary: "", image: "", allow_remote_bases: false }
    cosign:      { source: auto, binary: "", image: "" }
```

### `scan.categories.<category>`

| Key | Type | Meaning |
|---|---|---|
| `enabled` | bool | Whether the scan looks for this at all |
| `tools` | list | The tools that run it. A category that is off keeps its list |

| Category | Tools it accepts | Default |
|---|---|---|
| `vuln` | `trivy` | on, `[trivy]` |
| `secret` | `trivy` (files, image layers), `gitleaks` (git history, repositories only) | on, `[trivy, gitleaks]` |
| `misconfig` | `trivy` (security rules), `kubeconform` (API schema, repositories only), `helm` and `kustomize` (render charts and overlays for kubeconform) | off, `[trivy]` |
| `license` | `trivy` (repositories only) | off, `[trivy]` |
| `ci` | `plumber` (this context's forge only) | off, `[plumber]` |

A tool is **required** when it is ticked in a category that is on — and, for
`helm` and `kustomize`, when `kubeconform` is ticked beside them. A required tool
that cannot run is reported by every scan that needed it; a tool nobody ticked
is never required, installed or not.

### `scan.tools.<tool>`

`cosign` verifies [image signatures](../explanation/signatures.md). It belongs to
no category: it runs before a pull as well as during a scan, and
`scan.image_verification` is its only switch.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `source` | string | `auto` | `auto` \| `binary` \| `image`. `binary` fails rather than falling back to an image |
| `binary` | string | | Custom executable; empty resolves the name on `PATH` |
| `image` | string | the tool's | Custom image |
| `config` | string | | `trivy`, `gitleaks` and `plumber`: a rules file (`trivy.yaml`, `.gitleaks.toml`, `.plumber.yaml`), made absolute at load and mounted when the tool runs from an image |
| `args` | list | | Extra arguments, placed after the subcommand and before DevDesk's own flags and the target. The flags DevDesk sets itself — output format and path, scanners, server, config — are refused. For `helm` they apply to `lint` and `template` alike, so only the flags the two share make sense (`--values`, `--set`) |

| Tool-specific key | Type | Default | Meaning |
|---|---|---|---|
| `trivy.server.enabled` | bool | `false` | Client/server mode |
| `trivy.server.url` | string | | Server URL — read only when `enabled` is true |
| `trivy.ignore_unfixed` | bool | `false` | Drop CVEs with no available fix |
| `trivy.ignore_eol` | bool | `false` | Drop findings for end-of-life packages |
| `gitleaks.history` | bool | `false` | Scan full git history, not just the working tree |
| `kubeconform.kubernetes_version` | string | `1.36.0` | Release to validate against: `x.y.z` or `master` |
| `kustomize.allow_remote_bases` | bool | `false` | Let kustomize fetch a remote base (a git URL or an https resource named in a `kustomization.yaml`) while it builds an overlay. Off, helm and kustomize run with the network cut and such an overlay gets a `remote base blocked` finding, and a native kustomize is run only on an overlay whose references are all paths of the repository (otherwise a `references could not be checked` finding). On, the overlay may also reach services of this machine (its loopback). The value holds for every repository scanned in this context and is read only from `~/.devdesk`; turn it on only for repositories you trust |

Default images: `aquasec/trivy`, `zricethezav/gitleaks`, `getplumber/plumber`,
`ghcr.io/yannh/kubeconform`, `alpine/helm`,
`registry.k8s.io/kustomize/kustomize:v5.8.1`.

### Other keys

| Key | Type | Default | Meaning |
|---|---|---|---|
| `base_image_track` | string | `same-line` | How far remediation may move a base image: `same-line` \| `next-major` |
| `pss_profile` | string | `all` | `all` \| `baseline` \| `restricted` — the Pod Security profile you aim at. The Misconfigurations tab labels every Pod Security finding under any value; under `baseline` or `restricted`, `p` hides what that profile does not require (`restricted` includes `baseline`, so it hides nothing). The key is optional and not written until you set it; any other value is read as `all`, with a warning. See [Pod Security profile](../explanation/scanning.md#pod-security-profile-of-a-finding) |
| `image_verification` | string | `on` | `on` \| `off` — check image signatures before every pull, in the `Sig` columns and in scans. Only `off` disables it, and it overrides `~/.devdesk/trust.yaml`. See [Image signatures](../explanation/signatures.md) |
| `cache_dir` | string | | Scan report cache |
| `max_cached_reports` | int | `50` | |
| `timeout` | int (seconds) | `300` | Per-scan timeout |
| `max_concurrent_scans` | int | `3` | |

### Older files

A file written before `categories:` and `tools:` — flat keys such as
`trivy_source`, `gitleaks_config` or `enable_vuln` — still loads: each key is
carried to its new place and leaves the file on the next save. The one change of
meaning: `enable_k8s_schema` ticks `kubeconform`, `helm` and `kustomize` under
`misconfig`, so the two renderers become required where they used to be used
only when installed. Untick them to go back.

## `network:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `check_timeout` | int (seconds) | | Per-check timeout in Network Diagnostics |
| `ping_count` | int | | ICMP echo requests per reachability probe |
| `cert_expiry_warn_days` | int | `30` | How close to expiry a TLS check warns |
| `ports_refresh_interval` | int (seconds) | `2` | Ports tab refresh rate |
| `proxy_port` | int | `8080` | The one port every named Forward route is served on (`http://api.localhost:8080`). Loopback only, 1024–65535 — a value outside that range is logged and replaced by the default |

Forwards themselves are not in `config.yaml`: they live in `~/.devdesk/forwards.yaml`, shared by every context (see [Network](../explanation/network.md#the-forward-tab-internalforward)).

## `containers:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `sensitive_env` | list of strings | `[]` | Extra Go regular expressions, matched without regard to case against environment variable names. A matching value is masked wherever DevDesk shows or copies a container's environment. They add to the built-in patterns and never remove one. An invalid entry is reported; the built-in and the valid entries still apply |

## `kubernetes:`

Used by the [Clusters](clusters.md) view. An absent section is never written.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `backend` | string | the default backend | The tool that runs the local clusters |
| `profiles` | list | `[]` | Cluster profiles proposed by the creation form, after `Default profile` |
| `profiles[].name` | string | | Profile name, unique in the file |
| `profiles[].nodes[]` | list | one control plane | `role` (`control-plane` or `worker`) and an optional `image` |
| `profiles[].ports[]` | list | | `host_port`, `node_port`, and optional `listen_address` (loopback by default) and `protocol` (TCP by default) |
| `profiles[].mounts[]` | list | | `host_path`, `node_path`, `read_only` |
| `profiles[].registries[]` | list | | `host` and `config_dir`, a directory of this machine mounted read-only on every node |
| `profiles[].api_address` | string | loopback | IP address of the API server |

A profile that is not valid is not offered; the context still loads. See
[Clusters](clusters.md) for the rules and examples.

## `agent_usage:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `prices` | map | none | Price per model, in USD per million tokens, used by the cost estimate of `:agent-usage`. DevDesk ships no price |

```yaml
agent_usage:
  prices:
    claude-example-model:   # the model name, exactly as the transcript writes it
      input: 3              # example numbers, not real prices
      output: 15
      cache_write_5m: 3.75
      cache_write_1h: 6
      cache_read: 0.3
```

Each rate is optional. A new context file carries this example as a comment.

## Files beside `config.yaml`

| File | Scope | Holds |
|---|---|---|
| `~/.devdesk/trust.yaml` | global | whom to expect image signatures from — [Trust image signatures](../how-to/trust-image-signatures.md) |
| `~/.devdesk/forwards.yaml` | global | port forwards and named routes |
| `~/.devdesk/templates.yaml` | global | the repository template catalog |

## `mcp:`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `enabled` | bool | `false` | Whether the TUI serves MCP at all |
| `listen` | string | `127.0.0.1:7777` | Bind address — loopback by design |
| `expose` | list of strings | `[]` (all) | Allow-list of tool names |

See [Enable the MCP server](../how-to/enable-the-mcp-server.md),
[Connect an AI client](../how-to/connect-an-ai-client.md) and
[MCP Server](../explanation/mcp.md).

## `status:`

| Key | Type | Meaning |
|---|---|---|
| `refresh_interval` | int (seconds) | Auto-refresh interval |
| `timeout` | int (seconds) | Per-check timeout |
| `auto_refresh` | bool | Whether checks re-run on their own |
| `components` | list | `{name, type, target, timeout}` — `type` is `http`, `https`, `icmp`, or `dns` |

## Legacy keys, migrated automatically

`gitlab:` (the shape `forge:` replaced) and a bare `docker:` section are read
once at load, migrated into `forge:`/`network:`, and not written back in
their old shape. A config file from before either rename keeps working
without manual edits.
