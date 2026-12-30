# Project structure

```
devdesk/
├── main.go
├── go.mod
├── mise.toml
├── themes/              # Bundled theme JSON files
├── tools/               # Development tools (engine test VMs)
├── docs/                # Architecture and testing notes, backlog
├── docs-site/           # This documentation site
├── internal/
│   ├── agentusage/      # Claude Code transcript reader; pricing/ estimates the cost
│   ├── app/             # Router, header, cross-view messages
│   ├── browser/         # Opens a URL in the default browser
│   ├── cache/           # Scan result caching (images + workspaces)
│   ├── clipboard/       # Writes text to the system clipboard
│   ├── cluster/         # Local Kubernetes clusters: backend interface and neutral types
│   ├── clusterrouting/  # Embedded manifests of the Gateway API and Ingress routing
│   ├── command/         # Command parser + completion
│   ├── config/          # YAML config + multi-context
│   ├── contextcmd/      # Arguments of the :ctx command
│   ├── credentials/     # Credential storage (keyring, git-credential, memory)
│   ├── diffview/        # Two-column layout of a unified diff
│   ├── docker/          # Docker and Podman CLI wrapper, netdiag runners
│   ├── dockerfile/      # Dockerfile FROM parser, with the byte range of each image
│   ├── engine/          # What differs between Docker and Podman
│   ├── fileinuse/       # Whether another program holds a file open
│   ├── forge/           # GitLab/GitHub abstraction: github/, gitlab/, session/
│   ├── forgeindex/      # Index of every namespace and repository of a forge session
│   ├── forgetoken/      # The forge token a sync may offer
│   ├── forward/         # Local port forwarding
│   ├── fsbrowse/        # Filesystem side of the file browser
│   ├── git/             # Status and sync of a working copy
│   ├── gitaudit/        # Audit of a repository's own git configuration
│   ├── gitexec/         # The one place git is started
│   ├── gitgraph/        # Lane layout of the commit graph
│   ├── gitlock/         # Git lock detection
│   ├── gitnet/          # Why a network operation of git failed
│   ├── gitread/         # What the git view reads from a repository
│   ├── gitversion/      # Git version check
│   ├── imagepull/       # The one pull path: resolve to a digest, verify its signature, pull by digest
│   ├── imagesearch/     # Image search against a registry
│   ├── imageupdate/     # Whether a registry holds a newer image (patch tag or new digest)
│   ├── inspectmask/     # Masks sensitive values in an engine inspect
│   ├── jobs/            # Background job registry backing the :jobs view
│   ├── k8s/             # Reads Kubernetes manifests, charts and overlays
│   ├── kind/            # The cluster backend
│   ├── logredact/       # Makes a tool's output safe to log
│   ├── mcp/             # MCP server, served over HTTP by the running TUI
│   ├── metrics/         # Machine metrics sampling
│   ├── netcheck/        # Reachability and TLS checks of a target
│   ├── netiface/        # Network interfaces of this machine
│   ├── netproxy/        # Which proxy a connection goes through
│   ├── nettrace/        # Path trace, hop by hop
│   ├── oci/             # OCI registry client
│   ├── pager/           # Which pager the log viewer pipes into
│   ├── patch/           # Byte-range edits, diffs, and write-if-unchanged
│   ├── ports/           # Socket table and process stop
│   ├── registrymgr/     # Registries and groups
│   ├── remediation/     # Base-image candidates and the built-in misconfiguration fix catalog
│   ├── sameorigin/      # Keeps a credential on the origin it was configured for
│   ├── scan/            # Trivy, Gitleaks, plumber, kubeconform and cosign integration
│   ├── secretenv/       # Which environment variable names are sensitive
│   ├── shared/          # Cross-view shared state
│   ├── stashmem/        # Remembers the stash entries DevDesk made
│   ├── status/          # Status checker factory (HTTP/ICMP/DNS/SSL)
│   ├── template/        # Repository template catalog, fetchers and cache
│   ├── termtitle/       # Saves and restores the terminal title
│   ├── trust/           # Image signature policy (trust.yaml, built-in rules) and verdicts
│   ├── version/         # Which build is running
│   ├── viewer/          # Parses documents for the read-only viewer
│   ├── wslenv/          # WSL2 detection
│   ├── testutil/        # Test helpers (with enginefixture/, engineguard/, fixtureleak/, nexus*/ for tests and benches)
│   └── ui/
│       ├── about/           # The :about screen
│       ├── agentusageview/  # Claude Code sessions (:agent-usage)
│       ├── clusters/        # Local Kubernetes clusters (:clusters)
│       ├── cmdsuggest/      # Command suggestions under the command line
│       ├── components/      # Reusable modals (confirm, report, selector, filter bar)
│       ├── configuration/   # Configuration view (:cfg)
│       ├── containers/      # Containers view
│       ├── dashboard/       # Overview dashboard
│       ├── datatable/       # Shared table mechanism
│       ├── filebrowser/     # File browser (:files)
│       ├── fileicon/        # File icons
│       ├── forge/           # Forge auth + explorer views (GitLab/GitHub)
│       ├── fuzzy/           # The "g" prompt
│       ├── gitgraph/        # Git view: gitview/, lanedraw/, availability
│       ├── help/            # In-app help overlay
│       ├── indicator/       # Activity states of a table row
│       ├── jobsview/        # Background jobs view
│       ├── keymap/          # Keyboard vocabulary
│       ├── netdiag/         # Network diagnostics, ports, interfaces, forwards
│       ├── oci_resources/   # OCI resource manager (images, launch, networks, volumes)
│       ├── overlay/         # Draws a box over rendered lines
│       ├── registryalias/   # Display aliases of registries
│       ├── security/        # Security scanner view
│       ├── setup/           # The dk setup wizard
│       ├── shortcut/        # Keybinding display
│       ├── sigcol/          # The Sig column shared by the Images and Remediation tabs
│       ├── status/          # System status view
│       ├── teaexec/         # Terminal hand-off to child processes
│       ├── templates/       # Repository template catalog view (:templates)
│       ├── terminal/        # Terminal emulator detection
│       ├── theme/           # Colors, styles, icons, theme manager
│       ├── updatecol/       # The Update column shared by images, containers and remediation
│       ├── viewer/          # Read-only document viewer
│       └── workspaces/      # Local workspace manager
└── .claude/
    ├── CLAUDE.md     # AI implementation guidance
    ├── skills/       # On-demand skills (git-worktree-pr, release-flow)
    └── rules/        # Detailed TUI coding rules
```

## Entry point and router

```
main.go
└── internal/app/app.go
```

`app.go` is the router: it owns view switching, command mode, and
`shared.State` — everything more than one view needs to read (the forge
session, tool availability, dashboard stats). Views are lazy-loaded; each is
a self-contained [Bubble Tea](https://github.com/charmbracelet/bubbletea)
model with its own `Init`/`Update`/`View` cycle.

## Where the "why" for each area lives

`docs/architecture/` in the repository holds one file per subsystem — read
alongside this reference, or as the source for the
[Explanation](../explanation/index.md) section of this site, which adapts
them for an external reader.
