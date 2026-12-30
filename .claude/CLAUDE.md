# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

> [!IMPORTANT]
> **AI Collaboration Rule**:
> - **Planning**, **Brainstorming**, **Implementation** and **Bug fixes** are all
>   in scope. Planning is no longer delegated to Gemini (Antigravity).
> - Implementation plans go in `.claude/plans/` (see
>   [rules/planning.md](rules/planning.md)); design decisions that outlive a plan
>   are recorded in `docs/backlog.md`. Open work (stories, tasks, bugs) is tracked
>   in Plane, see the `## Plane` section of the root `CLAUDE.md`.
> - Always refer to [project-context.md](../project-context.md) for global project rules.
>   It sits in this repository, at the root. The absolute path this line used to
>   carry named a GitLab checkout that is no longer where DevDesk lives.

## Project Overview

DevDesk is a terminal-based TUI (Text User Interface) application built with Go and Bubble Tea framework. It provides DevSecOps functionality including:
- System status monitoring (HTTP/HTTPS, ICMP, DNS, SSL checks)
- GitLab integration (authentication, project explorer, multi-select clone)
- Security scanning (Trivy CVE/secret/license/misconfig + Gitleaks secrets)
- Container management with real-time metrics, on Docker or Podman (`app.container_engine`); `g` groups the containers by Compose project (a sort by project then name, no project last, a second `g` gives back the exact previous sort; the footer of a selected container says `shop — 3 of 4 running`, derived, from the list in memory, OC-57, DEVDESK-872); a container that carries the label of a local cluster's node is recognized from the same `ps` (one more field, no call more) and the footer of a selected node says `Node of cluster 'dev'`, OC-86a, DEVDESK-973; a node is protected: `D` is greyed on it (`Node of cluster 'dev' — delete the cluster from :clusters`), a selection or a Compose project is deleted without its nodes (`N skipped (cluster node)`), `P` keeps the stopped ones, `K` still acts and names the cluster, OC-86b
- OCI resource management (image scanning, container launching, network inspection)
- Network diagnostics (DNS, route, ICMP, TCP, TLS, HTTP; a Proxy row says whether a proxy variable applies, the checks themselves stay direct, DEVDESK-582) + real-time port monitoring (`K` stops a process: SIGTERM, up to 5 s, then a confirmed SIGKILL on Linux and macOS, at once on Windows; DevDesk itself, its direct parent, PID 1 and Windows PIDs 0 and 4 are refused; the identity is checked at each signal, DEVDESK-711) + this machine's interfaces + local port forwarding (unprivileged, loopback only) + a path trace under Diagnostics (Trace Path button, or `H` on the route row; no separate tab since DEVDESK-471) (native path trace, on native Linux, native Windows (IPv4 only, ICMP echoes through `iphlpapi`, DEVDESK-486) and WSL2: on macOS and WSL1 the button, `H`, `enter` and `ctrl+o` are greyed and the footer says why, DEVDESK-334; the column starts with this machine, its interface and its gateway; `ctrl+o` can start it from a running Docker Engine container instead (container and network rows, hops still traced from this machine); `H` on the Diagnostics route row opens the trace level on that host without starting it (greyed with the reason on an unsupported platform or a target the trace refuses; its interface and gateway rows reuse the Local route check's reading of the same address, read once, DEVDESK-473), and in the trace level `enter` starts or restarts it, `ctrl+o` picks the source, `esc` cancels then goes back where it came from; under WSL2 the source row says `WSL2 (VM), not the Windows host` with the networking mode, and in NAT mode the gateway and TTL 1 hop are tagged `Windows host (virtual switch)` only when proven, DEVDESK-333; the interface row says `no route` when the kernel proves there is none and `undetermined` when the routing table could not be read, a no-route error keeps the local rows, a trace that ends on the hop limit or the deadline folds its silent tail into one `silent` row and marks the `last to answer` hop, and the target refuses a `:port`, DEVDESK-335)
- Local Kubernetes clusters (`:clusters` / `:k8s`): the clusters of the cluster tool on the engine in use, their `Origin` (a display, never a proof), how many nodes run and their state, and with `→` the nodes of a cluster (role, state, published ports, container ID); the list is read when the view opens and on `ctrl+r`, never on a timer (OC-62a and OC-62b, DEVDESK-879); `Y` opens a choice of two lines to paste, `Add to KUBECONFIG` (the cluster is added last to the list in force) or `Use this cluster only`, never the content, with no file opened or written (OC-66, OC-67, DEVDESK-884, DEVDESK-885, D201); `N` opens the creation form (profile, workers 0 to 3 for a profile of one control plane, greyed otherwise (D250), Kubernetes version among the 4 published for the tested version of the cluster tool, pinned by digest, greyed with its reason otherwise (D253), name, what will be created, warnings, `Create` / `Create anyway`), which is the confirmation, a profile's `registries` mounts one directory per registry read-only on every node, never opened by DevDesk, and `Create` is greyed when it is missing or not a directory (OC-90, DEVDESK-993, D254), and a creation runs in the background as a `provision` job (OC-63a1 and OC-63a2, DEVDESK-880); the form's `Routing` field (`None` by default, `Gateway API` or `Ingress`, never saved) installs pinned Gateway API definitions and a controller in the new cluster and publishes the HTTP and HTTPS ports on 127.0.0.1 (8081 and 8443, editable), greyed for several control planes or a profile publishing node port 80 or 443; a failed install keeps the cluster, says so, and the retry is `D` then create (DEVDESK-1076, DEVDESK-1081, D257); `D` opens a confirmation that asks for the name again and deletes the cluster in the background as a `delete` job, `~/.kube/config` untouched (OC-65a and OC-65b, DEVDESK-883); `K` opens a choice of what the state of the cluster allows, `Stop cluster` or `Start cluster` (the pick is the confirmation, a cluster of one control plane and up to 3 workers, queued as a `stop` or `start` job, the row reads `stopping` or `starting`) and `Delete cluster` (which opens the confirmation of `D`) (OC-70, DEVDESK-888, D202; OC-95, DEVDESK-998, D251); `K` in `:jobs` on a running creation kills the tool and deletes what it made, with no confirmation (the effect is said at the key), the run reads `stopping` then `cancelled`, or `cancelled, partial` when that clean-up failed and the user finishes with `D`; `:clusters` says how it went (a `Cancelling the creation of cluster 'dev' — 6s` line, a bilan, what is left, a cluster that came back) (OC-64a1 and OC-64a2, DEVDESK-882)
- Multi-context configuration management via YAML
- Local workspaces management with git metadata; `ws` keeps the rows of every directory it read for the life of the view, so `←`, `esc` and a directory seen again show at once with no git command, and `ctrl+r`, the return from a terminal opened in place and a create, rename or delete read again (`internal/ui/workspaces/listings.go`, `docs/architecture/workspaces.md`)
- Claude Code session list (`:agent-usage` / `:au`): sessions found on this machine, by project and date, and per session the agent tree (orchestrator and sub-agents: types, models, tokens, share of the total; sortable by Total; also per agent a state (running / idle / done / unknown, idle after 5 min without a transcript line) shown as a status dot in the first column (the `running` dot blinks, DEVDESK-151) and as text, tool calls and duration; and an indicative cost per agent, `Est. cost` (orange from 75 % and red from 90 % of the session's estimated cost, when at least two agents are priced), from prices you write in the context YAML (`agent_usage.prices`, none shipped), with the session's `Billed` cost and `Unattributed` in the header, DEVDESK-47; a `Breakdown` colour bar per agent and, with `tab` inside a session, a Breakdown tab splitting the whole session's tokens by category, model and agent, as a percentage of tokens, DEVDESK-98). An open session updates live: read again every 2 s while active, only what was appended; paused after 5 min with no write and no unfinished sub-agent, when its transcript is gone, or while the terminal is not focused (header `Updates › paused`, then `paused (terminal not focused)`; `app.when_unfocused: run` keeps it live); `ctrl+r` reads it again in full. The sessions list itself is not live.

## Build and Development Commands

Tasks live in `mise.toml` — there is no Makefile. `mise tasks` lists them all.

```bash
# Development (fastest)
mise run dev          # Run directly with go run
go run .

# Build
mise run build        # Build binary to bin/dk
mise run run          # Build and run

# Testing
mise run test         # Run all tests
mise run cover        # Coverage per package
go test -v ./...      # Run all tests with verbose output
go test ./internal/command  # Run tests for specific package
mise run test-race    # Detect race conditions (critical for Bubble Tea Cmds)
mise run test-windows # Native Windows tests of the cluster stack and the test machinery (the git packages run in git-platforms.yml, D252), no -race (DEVDESK-981); runs in the CI job `Test (Windows)`, NOT required but red when a test fails (D206, D249)
mise run test-slow    # Rank the 10 slowest packages and tests under -race (needs jq; heavy, manual; DEVDESK-958: each CI test shard warns past 10 min and has a 20 min limit)

# Code Quality
mise run fmt          # Format code
mise run vet          # Run go vet
mise run lint         # MANDATORY before commits - golangci-lint
mise run tidy         # Tidy dependencies
mise run check        # fmt + vet + lint + test in one go
mise run ci           # the five checks in order (fmt-check, vet, lint, build, test-race), stops at the first failure; unlike check it rewrites no file and also runs build and test-race. `test-race` is the only test run (`-race` covers `go test`); `mise run test` stays available alone for the fast local loop. CI runs fmt-check, vet, lint and build in the `Lint and build` job and `test-race` in four parallel jobs `Test shard (containers | gitview | oci | rest)` (`mise run test-race:<shard>`, the packages chosen by `.github/scripts/test-shard.sh`, `rest` being the complement of the three heavy ones, so together they are exactly `test-race`), on every pull request, docs-only ones included (the docs-only shortcut applies to `Lint and build` only); the required check `Test` is a last job that only waits for the four shards (`if: always()`, red unless every shard is `success`: guarded by `internal/ui/testutil/mise_ci_guard_test.go`), and a package that `mise run test-slow` shows to be heavy gets a shard of its own (script, `mise.toml` and the matrix of `ci.yml` together); the whole CI targets under 10 minutes, so run this locally before a PR to catch a red check early

# CI also has `.github/workflows/windows.yml`: the job `Test (Windows)` runs `mise run test-windows` on a hosted `windows-latest` runner. It is not required by `main-protection`, but a failing test turns the job and the run red (D249, DEVDESK-1057): no `continue-on-error` on the job nor on its test step, every other step keeps it, and the summary step (`if: always()`) still writes the job summary and a warning. Do not give it a required name or add it to ci.yml (guarded). A test that cannot run on Windows is skipped with `skip.OnWindows(t, reason)` (`internal/testutil/skip`, imported by `_test.go` files only), never a bare `runtime.GOOS` test; the grep lists what the job's packages skip.
# And `.github/workflows/git-platforms.yml` (GG-4, DEVDESK-903, D211, D214): the job `Git (ubuntu-latest)` runs `mise run test-git` (the one list of the git packages, no -race), macOS and Windows run it split in three jobs each (`Git (<os>, packages)` = `test-git:rest`, `Git (<os>, gitview 1/2)` and `2/2`, D252, guarded by `git_shards_guard_test.go`), and the weekly `Git 2.32 (minimum)` builds git 2.32.7 from the kernel.org tarball (pinned SHA-256) and runs `mise run test-git-minimum` (`gitexec`, `gitaudit` and `gitread`; its summary counts the skips that say the form or the setting is absent from that git, D216); filtered by paths, so never required (D211: a red run blocks the ungreying of the git view's writes on that platform, not a merge); red when a test fails, same rules as the Windows job (D249: no `continue-on-error` on a job nor its test step, every other step keeps it), not in ci.yml; guarded by `internal/ui/testutil/git_platforms_guard_test.go`. WSL is a manual list in `docs/architecture/git-graph.md` ("Platforms").

# Installation
mise run install      # Install to $GOPATH/bin
```

`test-race` needs cgo and therefore a C compiler (`gcc`/`clang`) on `PATH`.

## Git, worktrees, pull requests — absolute rules

- Work happens in a worktree under `.worktrees/<branch>`, created from `origin/main`; the main checkout stays clean, on `main`.
- Never push directly to `main`: the Entire mirror rejects it, and so does the `main-protection` ruleset. Everything goes through a PR, merged once `Lint and build` and `Test` are green.
- Always use `gh -R anthnel/devdesk` (`origin` is `entire://`). There is one remote, `origin`; do not add a second one pointing at GitHub.
- A red `Entire Gates` check caused by Approvals alone does not block a merge (Findings, Checks, Up to date must stay green).
- In a sandbox, only commit; the host pushes, opens the PR and merges. Whoever creates a worktree removes it (never `git worktree prune` from the other side). The sandbox creates its own worktree; the host never creates one for it.
- Before creating a worktree or branch, pushing, opening/merging a PR or removing a worktree, load the `git-worktree-pr` skill.

## Releases

Only merging the release-please PR publishes a release; never merge it without the user's explicit agreement. After every merge on main, the orchestrating session loads the `release-flow` skill and checks the triggers.

## Architecture

The deep notes live in `docs/architecture/`, one file per area, and they are
**not** `@`-imported: an `@` would inline all of it into every session, which is
the thing this split exists to avoid. Read the file that covers what you are
touching, and update it in the same commit as the code.

| File | Covers |
|---|---|
| [`app-shell.md`](../docs/architecture/app-shell.md) | the router and its views, `ctrl+p` and the command parser, the keyboard vocabulary (`internal/ui/keymap`), greyed shortcuts, `shared.State`, cross-view messages, `netdiag.BackgroundMsg` (netdiag's own work, routed on or off screen), the jobs registry (`internal/jobs`), the one animation tick (blink phase, `app.motion`), the failure memory (`jobs.FailureKey`, `ChangedMsg.Failures`), the activity-column guard (`activity_guard_test.go`, `:clusters` migrated since OC-62a, `clusters/nodes` since OC-62b), `jobs.Continuer` and `jobs.KindProvision` (OC-63a1), the tab progress bar (OSC 9;4, `terminalProgress`), the window title (`windowTitle`, restored by `internal/termtitle`), the terminal hand-off to child processes (the exec wrapper `internal/ui/teaexec`, use it instead of `tea.ExecProcess`, D121) and the `:jobs` view |
| [`configuration.md`](../docs/architecture/configuration.md) | the config schema, the contexts, the migrations (`gitlab:` → `forge:`, `docker:` → `network:`), `agent_usage.prices`, and the configuration view |
| [`forge.md`](../docs/architecture/forge.md) | `internal/forge` and its two backends, `forge.Vocabulary`, the explorer's clone pipeline, and how the explorer reads the forge index (`internal/forgeindex`) and its `g` |
| [`workspaces.md`](../docs/architecture/workspaces.md) | the `ws` file icons (`internal/ui/fileicon`) and the sync (`F`) |
| [`filebrowser.md`](../docs/architecture/filebrowser.md) | `:files` (`internal/ui/filebrowser`, `internal/fsbrowse`), the path picker a form's path field opens with enter, and `theme.ShortPath` |
| [`viewer.md`](../docs/architecture/viewer.md) | `internal/viewer` + `internal/ui/viewer` — kinds, displays, colouring, search, follow, and the diff of the git view (`KindDiff`, `Annotated`, `Cancellable`, `Visible`) |
| [`scanning.md`](../docs/architecture/scanning.md) | Trivy, Gitleaks, plumber, `scan.Categorize`, the `:sec` inventory, the two scan caches, image signatures (`internal/trust`, the cosign verifier) |
| [`registries.md`](../docs/architecture/registries.md) | the registry/group model and the discovered-members cache |
| [`network.md`](../docs/architecture/network.md) | `internal/docker` and `internal/oci` (typed `StatusError`, `...Context` variants), `internal/netproxy` (the proxy entry point every HTTP and TLS connection goes through, and its guard test, DEVDESK-581), the proxy passed to scanner containers (`netproxy.Forward`, `scan.containerRun.cmd`, the `TestContainerGuard*` guard, DEVDESK-583), `internal/imagesearch` and the registry browser's image search level, image updates (`internal/imageupdate`, the Update column), verified pulls (`internal/imagepull`), the recorded engine fixtures and their replay (`internal/enginefixture`, `fakecli.Fixtures`, DEVDESK-805), the engine contract tests (`requireEngine`, `internal/testutil/enginecontract`, guard G5, `mise run engine-contract`, DEVDESK-806), the typed engine unavailability (`docker.UnavailableError`, `ClassifyUnavailable`, `engine.Unresolved`, and the views that show it, DEVDESK-822), the netdiag view, `internal/ports` (the signal seam `realOS.kill`, the process identity check, DEVDESK-709, DEVDESK-711), `internal/netiface`, `internal/nettrace` (the path trace: unprivileged UDP + `IP_RECVERR` on Linux, ICMP echo through `iphlpapi` on native Windows) |
| [`mcp.md`](../docs/architecture/mcp.md) | the MCP server the TUI serves over HTTP |
| [`templates.md`](../docs/architecture/templates.md) | `internal/template` + `internal/ui/templates` — the repository-template catalog, its three sources, how files are fetched, and the `:templates` view |
| [`ui-components.md`](../docs/architecture/ui-components.md) | `components.FooterMessage`, `internal/ui/datatable`, and the activity indicator column (`internal/ui/indicator`, `datatable.IndicatorColumn`, the row sentences `components.DescribeRow`), and `components.EngineDown` (the derived "engine missing, stopped or refusing access" state, DEVDESK-822), and `components.TypedConfirmModal` (a confirmation that asks for a name typed again, OC-65b) |
| [`git-graph.md`](../docs/architecture/git-graph.md) | the git graph view: its test harness `internal/testutil/gitrepo` (real temporary repositories cut off from the machine, the atypical-repository factories, the trap helpers, the root registry the git executor's guard reads, DEVDESK-891); the single git executor `internal/gitexec` and the audit of the local configuration `internal/gitaudit` (DEVDESK-897, DEVDESK-902); the key table of the view (`internal/ui/keymap`); the availability of the view and its registry of refusals (`internal/gitversion`, `internal/ui/gitgraph`, `gitgraphtest`: the entry key greyed with a fixed reason for git absent, too old or not a repository, an unreadable version refused like an old one (D216), writes greyed outside Linux and WSL2, the reasons and the declaration of what each action can meet, the model test of a level's help), the reads of the view (`internal/gitread`, DEVDESK-907: the commits of a page with a cursor, the status, the references, the head, the state of the repository, the stashes, the worktrees and the files of a commit, the text of a diff, all of the `Read` profile, bounded, with the hostile text kept raw and the sweep that shows none of them starts a program of the repository), the stash memory of the entries DevDesk made (`internal/stashmem`, DEVDESK-924), the view itself (`internal/ui/gitgraph/gitview`, DEVDESK-908, DEVDESK-910: opened by `J` from `ws`, four levels of tables filled by the reads, `Update` reading nothing, the answers routed to it wherever the user is, the keys of the table greyed with their reason until their story, the footer's derived line and the atypical repositories: empty, unborn, shallow, bare, linked, partial, detached, gone, another user's; DEVDESK-911: the branch, upstream and `⇡n ⇣m` of the header, the files of the status, the refresh on the focus of the terminal; DEVDESK-918: the lanes drawn in the Graph column by `internal/ui/gitgraph/lanedraw`, two glyph sets chosen by the width condition, eight theme lane colours, the grouping of extra lanes; DEVDESK-913: the Branches level, one table of branches, remote branches and tags with their tracking, read-only; DEVDESK-925: the next pages of the Graph level read on demand with the kept lane state; DEVDESK-920: `F`, the fetch of the upstream's remote and then the fast-forward only, the same function as `F` of `ws`, which forces no tag and prunes nothing any more, D224; DEVDESK-921: `Z`, the push of the current branch to its upstream by one explicit refspec, never forced, nothing else sent, a folder of this machine refused, D226; DEVDESK-931: `D`, the safe delete of a merged local branch, D237; DEVDESK-1006: `P`, the prune of the merged local branches in one write, D238; DEVDESK-932: `enter` on a remote branch, the tracking branch, D239; DEVDESK-923: `space`, stage and unstage, D241; DEVDESK-933: `N` at the Changes level, commit, D242; DEVDESK-935: the hooks a commit runs, named in the field, fingerprinted and compared again right before git, their output in the viewer behind `V`, D243; DEVDESK-938: a commit with no time limit that `esc` stops, HEAD saying what was done, a hook that needs a terminal named, D244; DEVDESK-936: a commit signs with the user's own programs, no terminal, a failed signature named, a program of the repository refused, D245; DEVDESK-924: `N` at the Stash level stashes the work in progress, untracked files included, behind a confirmation, and remembers the entry by its full SHA in DevDesk's data folder, D246; DEVDESK-934: `D` at the Stash level drops only an entry DevDesk made, by `refs/stash@{n}`, D247; DEVDESK-937: `enter` at the Stash level pops an entry DevDesk made, D248), and `internal/gitgraph`, the pure layout of the lanes of a commit graph (`Layout`, `LaneState`, `Row`, `Cell`, the algorithm, the caps `MaxLanes` and `LaneCap`, shallow histories, the invariants the fuzz targets hold) with `internal/gitgraph/synth` (synthetic histories) and the benchmarks of the layout and of a commit table |
| [`agent-usage.md`](../docs/architecture/agent-usage.md) | `internal/agentusage` — per-agent token counts from Claude Code transcripts: format, aggregation rules, tolerance, privacy (`cwd` amendment), caps, ccusage cross-check; `ListSessions`; incremental reading (`ReadDelta`, `Aggregate`, `Activity.Settled`); tool calls and time span per agent (DEVDESK-46); per-model tokens, `Billed`, and the cost estimate (`internal/agentusage/pricing`, prices from `agent_usage.prices`, DEVDESK-47); the `:agent-usage` view and its agents level and State/Tools/Duration/Est. cost columns; the Breakdown column and tab, `Usage.Categories`/`ModelTotals` (DEVDESK-98) (`internal/ui/agentusageview`) |
| [`clusters.md`](../docs/architecture/clusters.md) | `internal/cluster` — the backend interface (`Backend`, `Stopper`), the neutral types, the two name rules, the error classes and their sentences, the `Provide`/`Open` registry, `internal/cluster/clustertest` (the fake and `CheckBackend`), `internal/logredact`, guard G10 (no text names the cluster tool) and the backend import guard (OC-59a, DEVDESK-874), and the first backend `internal/kind` (OC-59b1, DEVDESK-970: the runner, the child's environment, `Open`, `Detect`, `List`, `docker.ListLabeledContainers`, `cluster.Env.Configured` and `ClassEngineNotSupported`, guard G6; OC-59b2: `Delete`, the dedicated kubeconfig, `ClassKubeconfigUnsafe`, guard G4; OC-59b3a: the prerequisites of a creation, the ancestors of `~/.kube`, `secureCreated`, `NameLimiter`, the native configuration, `createArgv`, the proxy Warn; OC-59b3b: `Create`, its order, `classifyCreate`, the steps, `NodesMayRemain`, `ImageRepository`, `start`/`readClusters`; OC-61a: the prerequisites, `Assess`, `CheckPrerequisites`, `CreateAvailability`, `shared.State.Clusters`, the router's lazy detection and the user page `docs-site/docs/reference/clusters.md`; OC-61b3: `HostFacts`, `docker.ReadClusterHost`, the two resource Warn; OC-61b1: the rootless Podman block of `N`, `CreateReason`, guard G13; OC-62a: the Clusters view `internal/ui/clusters`, `cluster.ReadOrigin`, `Fake.ListCalls`; OC-62b: its nodes level, the `Type` column of `:jobs`; OC-65a: the deletion machinery, guard G12a; OC-65b: the deletion gesture, `components.TypedConfirmModal`, guard G12b) |
| [`nexus-bench.md`](../docs/architecture/nexus-bench.md) | `internal/nexusbench` — the disposable Nexus Community bench on the k0s cluster (DEVDESK-504, NX-01; seed, DEVDESK-505; `cut-upstream`, `restore-upstream` and `reset`, DEVDESK-534; recorded fixtures `internal/nexusfixture` (campaigns `catalog`, `cachedonly`, `access`) and `nexus-bench record`, DEVDESK-511, DEVDESK-580): decisions, the `NEXUS_BENCH_*` parameters and their validation, manifests, preflight, deployment, provisioning, destruction, the `nexus-bench` command (`cmd/nexus-bench`) and its `mise run nexus-bench:*` tasks, the upstream cut, restore and reset, the recorded fixtures (format, redaction, the `fakenexus` replay server, `record`, the stale test), what is still to come (NX-03 onward); a development tool outside `mise run ci` |

### Status Monitoring System

**Factory Pattern for Checkers:**
- `internal/status/checker.go` - Main orchestrator
- `internal/status/http_checker.go` - HTTP/HTTPS checks
- `internal/status/icmp_checker.go` - ICMP ping checks
- `internal/status/dns_checker.go` - DNS resolution checks

Each checker implements `CheckerInterface`. The main `Checker.CheckOne()` uses a factory pattern to instantiate the right checker based on `component.Type`.

**Parallel Execution:**
- `CheckAll()` runs all component checks concurrently using goroutines and sync.WaitGroup
- Results are collected and returned as `[]ComponentStatus`

### Component CRUD Operations

Status view supports adding/editing/deleting monitors:
- `internal/ui/status/components/component_form.go` - Form component
- `internal/ui/status/components/confirm_modal.go` - Confirmation dialog
- Changes persist to `~/.devdesk/config.yaml` via `config.Save()`

State flags in Model: `creating`, `editing`, `confirming`, `selectedIdx`

### Credentials Management

No secret DevDesk holds is written to a file DevDesk owns. `internal/credentials`
implements the `Storage` interface three ways and `Select()` picks exactly one —
writing to several at once is what let the old "secure" option store a token in
the credential manager *and* in plaintext:

| Storage | Backend | Notes |
|---------|---------|-------|
| `KeyringStorage` | Windows Credential Manager / macOS Keychain / Secret Service | via `zalando/go-keyring`, no cgo. The default. |
| `GitCredentialStorage` | git's configured credential helper | Only when no configured helper is `store` (plaintext) or `cache` (memory with a timeout), by name, path or shell command: `approve` reaches every helper. Context-aware. |
| `MemoryStorage` | this process | Last resort, and deliberately worse: the auth view says nothing was saved. |

`Select(context, preference)` returns a `Selection{Storage, Backend, Detail}`.
The order is keyring → git credential → memory; `app.secret_backend` in the
context config pins the head of it (`auto`, `keyring`, `git-credential`). A
pinned backend that is unreachable falls through to memory rather than silently
to the other one. Every host store operation (the probe, `Save`, `Load`,
`Delete`) is bounded to 3 s: a store that does not answer, such as a locked
Secret Service waiting on an unlock prompt over SSH, is skipped like an absent
one, `Detail` says so, and it is not asked again while that call is stuck
(`internal/credentials/hoststore_bound.go`, DEVDESK-745).

The router resolves one `Selection` per context and keeps it in
`shared.State.Secrets`. It must be reused for the lifetime of the context — a
second `Select()` call yields a fresh `MemoryStorage` that cannot see what the
first one holds.

`MigrateLegacySecrets` runs at startup and on every context switch: a
`gitlab.token` or `registry.password` left in a context file by an older build
is moved into the store and deleted from the YAML, with the result reported in
the auth view. It takes the `Selection` and moves nothing when it does not
persist (memory), and removes a secret from the YAML only once it reads back
from the store; otherwise it stays and the note says so (DEVDESK-745).

**The one declared exception (DEVDESK-884, D194):** the dedicated kubeconfig of a local cluster,
`~/.kube/devdesk-<name>.yaml`, holds the cluster administrator's client key and is written by the cluster
tool, not by DevDesk. DevDesk never reads its content, never logs, caches, displays or copies it: existence is
judged by `Lstat`, `Y` copies only a line that names the path, `export KUBECONFIG=...` (D201: DevDesk merges nothing and writes into no file of the user, `~/.kube/config` included). A handle or a descriptor DevDesk opens on it (the unix `secureCreated`, `O_RDONLY` and never read; the Windows layer, below) is there to judge it or to make it private, and carries no right to its data. On unix the file is `0600` exactly, owned by the user,
one name, in a `~/.kube` created `0700` whose ancestors pass the StrictModes rule. On Windows (OC-87c, DEVDESK-983) "private" is a DACL: the owner is the user or Administrators, every entry that applies names the user, SYSTEM or Administrators, there is one name, and the directory, the profile (which SYSTEM may own and an untrusted principal may only traverse) and every parent pass the access-list rules of `internal/kind/acl_judge.go`; that is NOT the same as unix (Administrators can read the key, and a DACL that only inherits what the tool left is accepted) and it was validated once, on one machine, on 2026-12-05 (Windows is declared in the platforms of the backend since OC-87h). What DevDesk makes private on Windows (OC-87d, DEVDESK-984, D207): a missing `~\.kube` is created with its descriptor in the one call (a protected DACL, three principals) and the file the tool wrote gets a protected DACL of the same three principals through the handle that was judged; **Administrators and SYSTEM can read the key**, and it was run once, on one native Windows machine with Docker Desktop (2026-12-05, `docs/measurements/2026-12-05-cluster-windows-native.md`: the file got the three entries and no inherited one, the deletion removed it). The file is removed with its
cluster and never merged into `~/.kube/config` without a confirmed action. See `docs/architecture/configuration.md`
("The dedicated kubeconfig").

## Testing

Test files follow Go conventions (`*_test.go`):
- `internal/command/parser_test.go` - Command parser tests
- `internal/app/app_test.go` - App router tests

Use table-driven tests where appropriate.

**A test must not really wait (DEVDESK-958).** A footer message arms a 3 s timer when its Cmd is built, and `testutil.Msgs`/`MsgOf` sleep for a `tea.Tick` they run, so a view test that runs the Cmds of a key press waited 3 s per press until `testutil.FastTimers(t, &components.FooterMsgDuration)` was called first: `newTestModel` / `newModel` of `oci_resources`, `containers`, `netdiag` and `configuration` do it, so build the model through them. A test that builds a model without going through `newTestModel`/`newModel` does not get `FastTimers`. Likewise lower a cap instead of filling it (`lowerCaps` in `internal/agentusage`). Find the waits with `go test -blockprofile`; find the heavy tests with `mise run test-slow`.

**`go test` does not detect races or explore fuzz targets.** `mise run test` runs
only the fuzz seeds, so `internal/agentusage` concurrency tests
(`TestConcurrent*`) need `mise run test-race`. To explore `FuzzIncrementalMatchesFull`
run `go test -fuzz=FuzzIncrementalMatchesFull -fuzztime=60s ./internal/agentusage`.

**HOME is shared across a test process.** `TestMain` in `internal/app` sets
`HOME` once for the whole process, so under `go test -count=N` a test finds
the files its own previous run wrote (context config, forge index cache), and
it fails from `-count=2` while `-count=1` passes (DEVDESK-36). A test that
writes under HOME isolates it with `t.Setenv("HOME", t.TempDir())` and
`USERPROFILE` too; in `internal/app`, call `isolateHome(t)` from
`harness_test.go` (already done by `routerAt`). `internal/ui/setup` is fixed
(DEVDESK-38): its `isolateHome(t)` helper in `model_test.go` is called by the
tests that write under HOME. Other packages whose TestMain does
`os.Setenv("HOME", …)` may have the same default. To find them:
`grep -rn 'os.Setenv("HOME"' --include=*_test.go`, then `go test -count=2` on each package.

**Never get a "free" port by `net.Listen("tcp", "127.0.0.1:0")`, reading the
port, then `Close()`, and letting the code under test bind it later.** Between
the close and the bind, any `bind(0)` can be handed that very port: an
`httptest.NewServer` in the same test, another test, another process on the
runner. The symptom is an intermittent `address already in use`, mostly in CI
(Linux gave the just-closed port back to about 1 `bind(0)` in 7,000; DEVDESK-35,
D85 in `docs/backlog.md`).

- If the code under test takes a port, call `loopback.ReservePort(t)`
  (`internal/testutil/loopback`). On Linux it holds a socket bound with
  `SO_REUSEADDR`, never listening, until `t.Cleanup`: `bind(0)` and `connect()`
  cannot take the port, but `net.Listen` can.
- Otherwise let the server bind `:0` and read the real port, or keep the
  listener open and hand it to the code under test.
- Off Linux, `ReservePort` keeps the old behavior and the window stays open
  (on Windows Go does not set `SO_REUSEADDR`). That is known, not a local bug.
- `internal/testutil/loopback` is imported from `_test.go` files only; nothing
  enforces it yet.

**Test input and colour (DEVDESK-199).** Build keys only through
`internal/ui/testutil` (`Key`, `Keys`, `Type`, `Paste`, `Text`, `IsText`), never a
literal `tea.KeyPressMsg` or `tea.Key*`. `Key` returns a
`tea.KeyPressMsg` (`Keys` and `Type` return a message list), `Paste` a `tea.PasteMsg`; `Key` is strict: an unknown name
panics. The space key is built as a key (`Key("space")`), never matched through
`String()` (v1 `" "`, v2 `"space"`). Lip Gloss v2 has no global colour profile (`Style.Render` always emits full
colour), so a test needs no setup to check styling; it reads the SGR or strips it
with `ansi.Strip`. `internal/ui/testutil/source_guard_test.go` fails the suite on a
hand-built key, a `colorprofile` import outside `internal/app/profile_test.go` and
`internal/app/redraw_measure_test.go` or `SetColorProfile` in any `_test.go`. Paste tests
(`internal/app/paste_test.go`, `wrapped_input_test.go`, `component_form_test.go`):
a paste reaches the focused field, newlines become spaces in single-line fields,
and no key action fires (Rule 111).

**Painted frames (DEVDESK-976).** A test that says a view paints its whole frame calls `testutil.AssertPainted(t, frame, width, height, bg)` (`internal/ui/testutil/cells.go`): exactly `height` rows of `width` cells, each carrying the background `bg`, failing with the positions of the first bare cells (`details_paint_test.go` for the `:sec` detail).

**Space and key API (DEVDESK-200).** Production code matches the space key as
`keymap.Space`, never `" "`/`"space"`, and reads keys through `String()` only
(no `.Runes`, `.Alt`, `.Paste`, `tea.KeyType` or `tea.Key<Name>`). Update
handlers switch on `tea.KeyPressMsg`, never the `tea.KeyMsg` interface (it also
matches releases). A paste is a `tea.PasteMsg`, not a key (Rule 111). Guards in
`internal/ui/keymap` (`space_scan_test.go`, `legacy_key_scan_test.go`,
`viewport_keymap_scan_test.go`) fail the suite otherwise; limits are listed in
`docs/architecture/app-shell.md`.

**Platform stubs (DEVDESK-1057).** A test that puts a view on Linux (`linux(m)`, `gitview.SwapPlatformForTest`) must also swap every other probe that reads `runtime.GOOS` (`gitread.SwapHooksPlatformForTest`): otherwise it passes on Linux and fails on macOS only.

**Git 2.32 is the floor (DEVDESK-1057).** `git check-attr` rejects `--end-of-options`, and a `%00` cuts a conditional `for-each-ref` format. Check a git change with `mise run test-git-minimum` (git 2.32.7 first on PATH, see `docs/architecture/git-graph.md`, "Platforms").

**A green run proves little here.** The git-platform and Windows jobs are `continue-on-error`-free only since D249: before, a green run could hide tests that never ran. Check the log shows the tests ran, not only skipped.

**Windows traps (DEVDESK-1066).** `DirEntry.Info()` is stale for a folder on NTFS: snapshot it with `os.Lstat`. `"/x"` is not an absolute path on Windows: use a name that is absolute on each platform. A test whose commands read the system git config gets `core.autocrlf=true` on Git for Windows: set it to `false` first. `os.ErrNotExist` also matches a bad network path on Windows, so do not read it as "absent" alone. Details: `docs/testing/git-view-foundations.md` ("Since DEVDESK-1066") and `docs/architecture/git-graph.md` ("Platforms").

**Credentials and redirects (DEVDESK-1031, D255).** A token sent as git `http.<origin>/.extraHeader` follows a 3xx to another host on the POST unless `followRedirects=false` goes with it, and a more specific user setting overrides that: run `git config --get-urlmatch` before sending. A redirect test whose target answers 404 proves nothing (git stops before the POST): use a real smart-HTTP target (`gitrepo.HTTPHandler`). Go's `net/http` forwards custom headers across origins too.
The forge API clients (GitHub, GitLab) follow no redirect to another origin and refuse a redirected write on its own origin, in the transport (`internal/sameorigin`, D256, DEVDESK-1075). Every new send of a credential must be listed in `credentialSites` of `internal/sameorigin/credential_guard_test.go`, or the guard fails.

**A view's Cmds on goroutines must finish inside the test (DEVDESK-1018).** A test that runs a view's Cmds (`Init()`, a batch) on goroutines must wait for all of them before it returns: a late one runs after `t.Setenv` restored `PATH`, reaches the real docker, and the G1 guard panic kills the whole test binary, flaky in CI only. A fixed window is not a wait: shorten the ticks with `testutil.FastTimers`, then wait (`collect` in `internal/ui/oci_resources` and `internal/ui/dashboard`, DEVDESK-1095). Details: `docs/testing/engine-containers-security.md` ("Tests and a view's Cmds on goroutines").


### Where the other test rules are

The test-by-test guards and limits of each area (the "Tests and ..." notes, one per story) live in `docs/testing/`, **not** `@`-imported (same reason as `docs/architecture/`). Before touching an area, read its file; update it in the same commit as the code. Each file starts with a table of contents of its notes.

| File | Covers |
|---|---|
| [`git-view-foundations.md`](../docs/testing/git-view-foundations.md) | The single git executor (`internal/gitexec`), the config audit, the test harness, the reads (`internal/gitread`), the availability of the view, diffs, the opening, the rendering of the levels (status, commits, lanes, branches, pagination, files of a commit) and the git version floor |
| [`git-view-actions.md`](../docs/testing/git-view-actions.md) | What a write can run, the recheck/lock/serialization of a write, network failures, `F`, `Z`, switch, create/delete/prune/track a branch, stage, commit, stash, commit hooks, stopping a commit, submodules and Git LFS |
| [`clusters.md`](../docs/testing/clusters.md) | `internal/cluster`, its backend `internal/kind`, the Windows file layer, the profiles, the prerequisites, the `:clusters` view and every gesture (create, delete, stop and start, cancel, export), the cluster tool contract |
| [`engine-containers-security.md`](../docs/testing/engine-containers-security.md) | The test guards on the engine (G1 to G9, fakecli, fixtures, contracts), destructive actions, launches, mounts, Compose, `:containers` and `:oci` actions, scan caches, scanner containers and the proxy, the host secret store, real signals, the canary |

## Dependencies

Go 1.27 (`go 1.27.3` in `go.mod`). Key libraries (versions as in `go.mod`):
- `charm.land/bubbletea/v2` (v2.1.1) - TUI framework (v2: `tea.KeyPressMsg`, `tea.PasteMsg`, `View() tea.View`)
- `charm.land/bubbles/v2` (v2.2.2) - Pre-built TUI components (table, textinput, viewport)
- `charm.land/lipgloss/v2` (v2.0.6) - Styling (no global colour profile; colours are `image/color.Color`)
- `github.com/charmbracelet/colorprofile` (v0.4.3) - colour profile `main.go` forces under Windows Terminal (replaces `termenv`)
- `github.com/NimbleMarkets/ntcharts/v2` (v2.9.0) - dashboard sparkline
- `github.com/charmbracelet/x/ansi` - ANSI-safe width, strip and cut
- `gitlab.com/gitlab-org/api/client-go` - GitLab API client
- `github.com/prometheus-community/pro-bing` - ICMP ping functionality (maintained fork of go-ping/ping)
- `github.com/google/go-github/v68` - GitHub API client (§3.6)
- `github.com/libp2p/go-netroute` - which interface a destination leaves by, on all three platforms (§3.44)
- `golang.org/x/sys` - direct (Rule 303): the socket calls of `internal/nettrace` (`IP_TTL`, `IP_RECVERR`, `recvmsg` on the error queue); `x/sys/windows` serves `iphlpapi` (the Windows path trace, `IcmpSendEcho2`)
- `github.com/zalando/go-keyring` - host secret manager (wincred / Keychain / Secret Service), no cgo
- `gopkg.in/yaml.v3` - YAML configuration

## Code Conventions

- Comments: **English only** (Rule 307) — existing French comments are not rewritten wholesale, but any new or edited comment is in English
- Commit messages: **English only** (Rule 307)
- UI text and logs: **English US only** (Rule 129)
- Bubbletea models define their own message types
- Use `theme` package for consistent styling (`internal/ui/theme/`)
- Config changes must call `config.Save()` to persist
- All colors defined in `theme/colors.go`, all styles in `theme/styles.go`
- Message naming: `[ComponentName][Action]Msg` (e.g., `ComponentFormSubmitMsg`)
- Context names: the rule exists twice (`config.ValidateContextName`, `contextcmd.ValidName`); change both or neither (`TestContextNameRulesAgree`). Creation refuses `-`, `new`, `list` (`config.ValidateNewContextName`); loading does not (D91)
- Finding text: any new `Resolution`, `Steps` or `Repro` of a scan finding follows the convention in `docs/architecture/scanning.md` ("Writing a Resolution, Steps and Repro for a new finding"); `Repro` only through `localRepro`, `Steps` only from a `*Steps` function (guards in `internal/scan`)

## Critical Bubble Tea Rules

**NEVER modify model state inside a Cmd** (Rule 110) - Race condition:
- `Update()` is the ONLY place to modify model state
- `View()` is read-only
- `Cmd` functions do I/O and return messages

**NEVER use `style.Render()` inside `table.Row{}`** (Rule 122) - ANSI sequences corrupt all subsequent rows:
- Use plain text: `theme.IconError + " error"` not `theme.StatusErrorStyle.Render(...)`
- Apply row styling via `table.SetStyles(theme.TableStylesForState("error"))`

**Views render through `Render()`** (Bubble Tea v2): a top-level view implements
`Render() string` and `View() tea.View { return tea.NewView(m.Render()) }`; only the
router (`App.View()`) sets terminal state such as `AltScreen` and `BackgroundColor`. Components keep
`View() string`. Colours are `color.Color`; hex literals stay in `theme/colors.go`.

**Update() case extraction**: If a case block exceeds 5 lines, extract to `handle[MessageType]()` method returning `(tea.Model, tea.Cmd)`
