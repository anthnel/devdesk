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
- Container management with real-time metrics, on Docker or Podman (`app.container_engine`); `g` groups the containers by Compose project (a sort by project then name, no project last, a second `g` gives back the exact previous sort; the footer of a selected container says `shop — 3 of 4 running`, derived, from the list in memory, OC-57, DEVDESK-872)
- OCI resource management (image scanning, container launching, network inspection)
- Network diagnostics (DNS, route, ICMP, TCP, TLS, HTTP; a Proxy row says whether a proxy variable applies, the checks themselves stay direct, DEVDESK-582) + real-time port monitoring (`K` stops a process: SIGTERM, up to 5 s, then a confirmed SIGKILL on Linux and macOS, at once on Windows; DevDesk itself, its direct parent, PID 1 and Windows PIDs 0 and 4 are refused; the identity is checked at each signal, DEVDESK-711) + this machine's interfaces + local port forwarding (unprivileged, loopback only) + a path trace under Diagnostics (Trace Path button, or `H` on the route row; no separate tab since DEVDESK-471) (native path trace, on native Linux, native Windows (IPv4 only, ICMP echoes through `iphlpapi`, DEVDESK-486) and WSL2: on macOS and WSL1 the button, `H`, `enter` and `ctrl+o` are greyed and the footer says why, DEVDESK-334; the column starts with this machine, its interface and its gateway; `ctrl+o` can start it from a running Docker Engine container instead (container and network rows, hops still traced from this machine); `H` on the Diagnostics route row opens the trace level on that host without starting it (greyed with the reason on an unsupported platform or a target the trace refuses; its interface and gateway rows reuse the Local route check's reading of the same address, read once, DEVDESK-473), and in the trace level `enter` starts or restarts it, `ctrl+o` picks the source, `esc` cancels then goes back where it came from; under WSL2 the source row says `WSL2 (VM), not the Windows host` with the networking mode, and in NAT mode the gateway and TTL 1 hop are tagged `Windows host (virtual switch)` only when proven, DEVDESK-333; the interface row says `no route` when the kernel proves there is none and `undetermined` when the routing table could not be read, a no-route error keeps the local rows, a trace that ends on the hop limit or the deadline folds its silent tail into one `silent` row and marks the `last to answer` hop, and the target refuses a `:port`, DEVDESK-335)
- Local Kubernetes clusters (`:clusters` / `:k8s`, read only for now): the clusters of the cluster tool on the engine in use, their `Origin` (a display, never a proof), how many nodes run and their state, and with `→` the nodes of a cluster (role, state, published ports, container ID); the list is read when the view opens and on `ctrl+r`, never on a timer; `N`, `D` and `Y` are greyed with their reason (OC-62a and OC-62b, DEVDESK-879); the machinery that creates one (the lane, the `provision` job, the bilan) is in place and the form that opens it is OC-63a2 (OC-63a1, DEVDESK-880)
- Multi-context configuration management via YAML
- Local workspaces management with git metadata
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
mise run test-slow    # Rank the 10 slowest packages and tests under -race (needs jq; heavy, manual; DEVDESK-958: the CI `Test` job warns past 10 min and has a 20 min limit)

# Code Quality
mise run fmt          # Format code
mise run vet          # Run go vet
mise run lint         # MANDATORY before commits - golangci-lint
mise run tidy         # Tidy dependencies
mise run check        # fmt + vet + lint + test in one go
mise run ci           # the five checks in order (fmt-check, vet, lint, build, test-race), stops at the first failure; unlike check it rewrites no file and also runs build and test-race. `test-race` is the only test run (`-race` covers `go test`); `mise run test` stays available alone for the fast local loop. CI runs fmt-check, vet, lint and build in the `Lint and build` job and `test-race` in the `Test` job, on every pull request, docs-only ones included (the docs-only shortcut applies to `Lint and build` only); the whole CI targets under 10 minutes, so run this locally before a PR to catch a red check early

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
| [`viewer.md`](../docs/architecture/viewer.md) | `internal/viewer` + `internal/ui/viewer` — kinds, displays, colouring, search, follow |
| [`scanning.md`](../docs/architecture/scanning.md) | Trivy, Gitleaks, plumber, `scan.Categorize`, the `:sec` inventory, the two scan caches, image signatures (`internal/trust`, the cosign verifier) |
| [`registries.md`](../docs/architecture/registries.md) | the registry/group model and the discovered-members cache |
| [`network.md`](../docs/architecture/network.md) | `internal/docker` and `internal/oci` (typed `StatusError`, `...Context` variants), `internal/netproxy` (the proxy entry point every HTTP and TLS connection goes through, and its guard test, DEVDESK-581), the proxy passed to scanner containers (`netproxy.Forward`, `scan.containerRun.cmd`, the `TestContainerGuard*` guard, DEVDESK-583), `internal/imagesearch` and the registry browser's image search level, image updates (`internal/imageupdate`, the Update column), verified pulls (`internal/imagepull`), the recorded engine fixtures and their replay (`internal/enginefixture`, `fakecli.Fixtures`, DEVDESK-805), the engine contract tests (`requireEngine`, `internal/testutil/enginecontract`, guard G5, `mise run engine-contract`, DEVDESK-806), the typed engine unavailability (`docker.UnavailableError`, `ClassifyUnavailable`, `engine.Unresolved`, and the views that show it, DEVDESK-822), the netdiag view, `internal/ports` (the signal seam `realOS.kill`, the process identity check, DEVDESK-709, DEVDESK-711), `internal/netiface`, `internal/nettrace` (the path trace: unprivileged UDP + `IP_RECVERR` on Linux, ICMP echo through `iphlpapi` on native Windows) |
| [`mcp.md`](../docs/architecture/mcp.md) | the MCP server the TUI serves over HTTP |
| [`templates.md`](../docs/architecture/templates.md) | `internal/template` + `internal/ui/templates` — the repository-template catalog, its three sources, how files are fetched, and the `:templates` view |
| [`ui-components.md`](../docs/architecture/ui-components.md) | `components.FooterMessage`, `internal/ui/datatable`, and the activity indicator column (`internal/ui/indicator`, `datatable.IndicatorColumn`, the row sentences `components.DescribeRow`), and `components.EngineDown` (the derived "engine missing, stopped or refusing access" state, DEVDESK-822) |
| [`agent-usage.md`](../docs/architecture/agent-usage.md) | `internal/agentusage` — per-agent token counts from Claude Code transcripts: format, aggregation rules, tolerance, privacy (`cwd` amendment), caps, ccusage cross-check; `ListSessions`; incremental reading (`ReadDelta`, `Aggregate`, `Activity.Settled`); tool calls and time span per agent (DEVDESK-46); per-model tokens, `Billed`, and the cost estimate (`internal/agentusage/pricing`, prices from `agent_usage.prices`, DEVDESK-47); the `:agent-usage` view and its agents level and State/Tools/Duration/Est. cost columns; the Breakdown column and tab, `Usage.Categories`/`ModelTotals` (DEVDESK-98) (`internal/ui/agentusageview`) |
| [`clusters.md`](../docs/architecture/clusters.md) | `internal/cluster` — the backend interface (`Backend`, `Stopper`), the neutral types, the two name rules, the error classes and their sentences, the `Provide`/`Open` registry, `internal/cluster/clustertest` (the fake and `CheckBackend`), `internal/logredact`, guard G10 (no text names the cluster tool) and the backend import guard (OC-59a, DEVDESK-874), and the first backend `internal/kind` (OC-59b1, DEVDESK-970: the runner, the child's environment, `Open`, `Detect`, `List`, `docker.ListLabeledContainers`, `cluster.Env.Configured` and `ClassEngineNotSupported`, guard G6; OC-59b2: `Delete`, the dedicated kubeconfig, `ClassKubeconfigUnsafe`, guard G4; OC-59b3a: the prerequisites of a creation, the ancestors of `~/.kube`, `secureCreated`, `NameLimiter`, the native configuration, `createArgv`, the proxy Warn; OC-59b3b: `Create`, its order, `classifyCreate`, the steps, `NodesMayRemain`, `ImageRepository`, `start`/`readClusters`; OC-61a: the prerequisites, `Assess`, `CheckPrerequisites`, `CreateAvailability`, `shared.State.Clusters`, the router's lazy detection and the user page `docs-site/docs/reference/clusters.md`; OC-62a: the Clusters view `internal/ui/clusters`, `cluster.ReadOrigin`, `Fake.ListCalls`; OC-62b: its nodes level, the `Type` column of `:jobs`) |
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

**Nexus tests replay recorded fixtures (DEVDESK-511, DEVDESK-580).** Three campaigns
in `internal/nexusfixture/fixtures/` (`catalog`, `cachedonly`, `access`) replay through
`fakenexus`: `mise run test` needs no bench, cluster or secret. A `record: pending` file is never
versioned (`TestNoPendingFixtureIsVersioned`); `DEVDESK_FIXTURE_RECORDING=1` only in a local recording session.
`nexus-bench record` without `--state` applies no state filter and can overwrite an `upstream-cut` fixture.
Bench writes go only through `nexus-bench:*` tasks and the guarded `DEVDESK_NEXUS_BENCH_SCENARIOS=1` test.
Dated measures live in `docs/measurements/`; a measure contradicting a criterion or the code is frozen and noted, never fixed in the same PR.

**Scanner containers and the proxy (DEVDESK-583, D164).** Every `run --rm` a scanner
issues goes through `containerRun{…}.cmd()` (`internal/scan/container_run.go`): the proxy
variables travel as `-e NAME` with the value in the child environment, never in argv. The
guard `TestContainerGuard*` (`internal/netproxy/container_guard_test.go`) fails on any other
`"run"` literal; only the two permanent exceptions in that file are allowed. The tests of
`internal/scan`, `internal/app` and `internal/ui/security` neutralise the seams
`proxyForward` / `containerForward` in their `TestMain`, so a developer's `HTTPS_PROXY` does not
change an exact argv. The `TestMain` of `internal/app`
also replaces `detectTools` (`internal/app/scan_tools.go`, production value `scan.Detect`) with an
empty report, so `App.Init` never runs the `trivy`, `gitleaks` and `plumber` of the machine
(DEVDESK-645); `TestInitDoesNotRunTheScannersOfTheHost` and `TestDetectToolsIsScanDetectInProduction`
guard it.
A forge token follows the same rule (DEVDESK-945, S9): plumber's `GH_TOKEN` / `GITLAB_TOKEN` is `-e NAME` in argv and
`NAME=value` in `containerRun.Env`, never `-e NAME=value`; the static guard `TestNoSecretIsPutInAnArgv`
(`internal/engineguard/secret_argv_guard_test.go`, `docs/architecture/network.md`, "Guard S9") fails on a word list that puts a
dynamic value after `-e`, `--password`, `--token`, `-H Authorization...`, `--creds`, `--build-arg K=`, `-u user:` or `login -p`, with no exception today.
The renderers (helm, kustomize) run with the network cut (DEVDESK-767, D180):
`containerRun.Offline` (`--network none`, no proxy) from an image, `offlineEnviron` from a binary,
except kustomize with `scan.tools.kustomize.allow_remote_bases: true`; a refused remote base is the
K8S-RENDER finding `Overlay does not build: remote base blocked` (`remoteBlocked`). A native kustomize is first gated (`internal/scan/kustomize_gate.go`, DEVDESK-771): only local-path references pass, else that finding or `Overlay not built: its references could not be checked`, and kustomize is not started.

**Tests and the host secret store (DEVDESK-610).** By default `credentials.Select` and
`KeyringAvailable` reach the real keyring of the machine (Secret Service over D-Bus on
Linux); a locked keyring blocks the whole suite until the timeout. A test binary that can
reach them isolates the store: `fakekeyring.Install()` in `TestMain`, then
`fakekeyring.Fresh(t)` (or `FreshUnreachable(t, err)` for a locked keyring) per test, from
`internal/testutil/fakekeyring`. `isolateHome(t)` already calls `Fresh` in `internal/app` and
`internal/ui/setup`. Two guards enforce it: at run time, any keyring or `git credential` call
in a test binary without the fake panics with `DEVDESK-610` and the operation; statically,
`TestHostStoreGuard*` (`internal/credentials/hoststore_guard_test.go`) fails on K1 (go-keyring
imported outside `internal/credentials`), K2 (`SwapHostStoreForTest` in non-test code) and K3
(`fakekeyring` imported by non-test code). The seam is `credentials.HostStore` and
`SwapHostStoreForTest`, reserved for tests (it panics outside a test binary). Limits: the
runtime guard only sees the paths a test runs; the static one misses an aliased package
name, a dynamic import and an external binary; `gitHelperUsable` reads the git config
unguarded; `Install` and `Fresh` are global, so no `t.Parallel`. See
`docs/architecture/configuration.md`, "Testing code that reaches the secret store".

**Tests and real signals (DEVDESK-708, DEVDESK-711).** A test must never signal a real process. In
`internal/ports` the only place that does is `realOS.kill(pid, want, sig)` (`internal/ports/procos.go`),
reached through the `procOS` seam, which also holds `identity` and `probe` (`Probe` reads the state, it
sends no signal). `selfPID`, `parentPID`, `goos` and `now` are seams too. A test substitutes them
(`useFakeOS(t, self, parent, goos)` in `seams_test.go`); in `internal/ui/netdiag` it replaces `processOps`
on the model, so `ports.Kill`, `ports.Terminate` and `ports.Probe` are never reached.
`IdentityForTest` and `DeferredIdentityForTest` panic outside a test binary.
Two guards enforce it: at run time, a real signal in a test binary panics with `DEVDESK-708`
unless the test called `allowRealSignals(t)`, which only a test that kills a child it
started itself may do (`TestKillEndsARealChildProcess`, `TestTerminateEndsARealChildProcess` in
`stop_real_test.go`); statically, `TestOnlyRealOSSendsASignal`
fails on a signalling call (`os.FindProcess`, `syscall.Kill`, `unix.Kill`,
`windows.TerminateProcess`, `.Kill(` or `.Signal(`) outside `(realOS) kill`. Limits: the static
guard misses an aliased import, another package and an external binary; the seams are global, so
no `t.Parallel`. See `docs/architecture/network.md`, "Seams and the signal guard".

**Tests and the fake CLI (OC-02, DEVDESK-797).** A test that needs `docker`, `podman`, `kind`, `kubectl`
or a scanner on `PATH` installs `fakecli.Install(t, scenario, tools...)` from `internal/testutil/fakecli`;
the test binary answers as the tool (`os.Exit(fakecli.Main(m))` in `TestMain`, or `fakecli.AsTool()` first
when `TestMain` prepares state). Strict: an undeclared argv fails the test with the argv received;
`(*Fake).Invocations()` is the journal. Do not write another fake binary: `TestFakeCLIGuardWalk` fails on a
`_test.go` that sets `PATH` and copies the test binary or writes a `#!` script (F2; the exceptions are the
files of `legacyFakes`, which only shrinks, and a fake reached through `engine.Shape.Binary` or a configured
path rather than `PATH` is not seen by the guard) and on a non-test file importing `fakecli` (F1).
`Install` fails the test if the package has no `TestMain` calling `fakecli.Main` or `fakecli.AsTool`. `Install` uses
`t.Setenv`, so no `t.Parallel`. See `docs/architecture/network.md`, "Tests and the fake CLI".

**Tests and the real engine (DEVDESK-798, OC-03a; DEVDESK-799, OC-03b).** In a test binary, `cliRunner.LookPath`, `Run` and
`Build` call `engineguard.Check`: an engine binary resolved outside a directory `fakecli` declared
(`fakecli.AllowFakeCLIDir`, called by `Install` and `InstallAt`) **panics** with a message naming DEVDESK-799 and
`docs/architecture/network.md`, as the DEVDESK-610 and DEVDESK-708 guards do. A test installs `fakecli.Install` (or declares the
directory of a script engine with `fakecli.AllowFakeCLIDir`), or uses a seam of its package. The survey of OC-03a is opt-in: only
with `DEVDESK_ENGINE_SURVEY` set is a reach recorded instead of refused, which `mise run engine-survey` does to list every
offender at once (heavy: the whole suite, outside `ci`, `check` and `test`); `engineguard.SurveyMode(t)` is that mode for the
tests of the guard itself. A test that reaches a real engine on purpose calls `engineguard.AllowRealEngine(t)`,
which fails unless `DEVDESK_ENGINE_CONTRACT=1` and `CI` is empty. A panic in a goroutine ends the test binary. No `t.Parallel`. See
`docs/architecture/network.md`, "Tests and the real engine".

**Tests and engine launches (DEVDESK-802, OC-05, G2).** Guard G2 is static: `TestOnlyTheRunnersStartTheEngine`
(`internal/engineguard/launch_guard_test.go`) reads every non-test `.go` file of the module with `go/parser` and fails,
with file and line, on a site outside the runners: an `exec.Command`/`CommandContext` whose binary folds to `docker`,
`podman`, `kind` or `kubectl` (literal, file-level constant, path, `engine.Docker`, `config.EnginePodman`), or a read of
`engine.Shape.Binary`. The runners are `internal/docker/exec.go`, `internal/scan/container_run.go` and
`internal/kind/runner.go` (required since OC-59b1). Three named exceptions in
`launchExceptions`: `imageIsLocal` (`internal/scan/scanner.go`) and `Detect` (`internal/scan/toolbox.go`), both
**temporary** (they start or probe the engine from `internal/scan`, to move behind the runner), and
`(*App).resolveContainerEngine` (`internal/app/configuration.go`), **permanent** (reads `Shape.Binary` for a log line only,
nothing is started). The log pager (`V`) is not an exception since OC-84: it goes through `docker.LogsCmd`. To add one: key =
file + function (not a line), `Sites` = the exact number of sites in it, a reason a reviewer can disagree with; the list is a
debt register and does not grow for convenience. To remove one: delete the entry; an exception whose code is gone, whose
count differs or which sits in a runner fails the test. Limits: a binary name built at run time (`exec.Command(tc.Name, ...)`),
a constant from another file, a dot import of `engine`, a function value, `syscall.Exec`, a shell line (`sh -c "docker ..."`)
and an external script are not seen; a runner is exempt as a whole; `_test.go` files are not scanned (they are G1's, at run
time). See `docs/architecture/network.md`, "Tests and the real engine".

**Tests and destructive verbs (DEVDESK-803, OC-06, G3).** Guard G3 is static and run-time.
`TestDestructiveVerbsStayInTheirPackage` (`internal/engineguard/destructive_guard_test.go`) fails, with file and line,
on a literal or a call that builds the argv of a destructive subcommand (`rm`, `stop`, `kill`, `rmi`, `prune`,
`volume rm`, `network rm`, `system prune`, kind `delete cluster`...) outside `internal/docker` and `internal/kind` (inside them there is no force option and no prune but the networks one, see OC-22 below);
`kill` is covered by `KillContainer` (OC-30, DEVDESK-828: bare `kill <id>`, never a signal; `-s` and `--signal` are refused next to a destructive verb by guard F/P);
`TestNoExportedDockerFunctionTakesAnArgv` keeps any exported `internal/docker` function from taking an argv. Other
packages call `docker.RemoveContainer(id)` and its siblings, which validate the identifier first (`IsContainerID`,
`IsImageID`, `IsVolumeName`, `IsNetworkRef`, each with its `ErrInvalid...` sentinel) and build nothing for a malformed
one (`internal/docker/destructive_ids_test.go`). A test passing an ID to these functions uses a valid one (12 to 64
lowercase hex for a container or an image; for a network that or a name; for a volume a name; not `abc`). The vocabulary includes `compose down`, `network disconnect`, `image untag`, and the verb is read at any position of the
constant words. `internal/kind` is exempt and has its own `TestEveryDestructiveFunctionIsCovered` since OC-59b1 (its table holds `deleteArgv` since OC-59b2, and `destructiveMustSee` is a table by home)
(`TestAnExemptHomeHasItsRunTimeInvariant`). Limits: an argv built word by word, a verb from a variable
and a shell line are not seen; `ShellCmd` and `DetectShell` validate the ID since OC-18. See `docs/architecture/network.md`, "Guard G3".

**Tests and what is destroyed (DEVDESK-820, OC-22, S2/C2).** `P` and `D` destroy what the confirmation showed, one identifier at a time, never forced:
`docker.RemoveContainers`, `RemoveImages` and `RemoveVolumes` (`internal/docker/removal.go`) run one bare argv per target (`rm <id>`, `rmi <id>`,
`volume rm <name>`), keep going after a refusal and return a `RemovalReport` (`RemovalRemoved`, `RemovalGone`, `RemovalRefused` with `ReasonRunning`,
`ReasonInUse` or `ReasonOther`; `ClassifyRemoval` reads the engine's text and never reads "engine binary not found" as "already gone"; the footer line is
`components.FooterMessage.Removal(kind, report)`, text `components.RemovalSummary`, one grammar for `P` and `D` (OC-27, DEVDESK-825, D189): `Removed 3 containers`, `Removed 2 of 3 containers — 1 could not be removed (running), 1 already gone`, `1 network could not be removed (in use)`, reasons in the order `running`, `in use`, `see logs`; a `P` that finds nothing says `Nothing to prune` (Info, no confirmation); an image bilan adds ` (up to <size>)`, the sum of the `Image.Size` frozen when the confirmation opened, only when the size of every removed image was read, never "freed"). `RemoveContainer(id)` and `RemoveImage(id)` have no force
parameter and `PruneContainers`, `PruneImages` and `PruneVolumes` are gone (`PruneNetworks` is the one prune left, registered in `pruneExceptions`).
The views freeze the list when the confirmation opens (containers exited/created/dead whatever the state filter; images `<none>:<none>` that the engine says no container was created from (`docker.ImagesInUse(ctx, ids)`, one `ps -a --filter ancestor=<id without sha256:>` each, a 60 s deadline for the loop, fail closed; podman answers an empty list for `ancestor=sha256:<64 hex>`: the count of the image list is joined by `repo:tag`, shared by every dangling image, and podman always says 0);
volumes `docker.UnusedVolumes` from `docker.ListVolumeUsers`: one `ps -a -q --no-trunc` and at most one grouped `inspect --format {{json .}}` (podman rejects a template naming `.Id`), joined by Id, fail closed, a volume
a stopped container mounts is never unused; the confirmation of `P` on Volumes marks an anonymous volume (64 lowercase hex digits) `<first 12 digits>… (anonymous)`, display only, the full name is what `volume rm` receives, and says `Their data cannot be recovered.` on a line of its own for every volume list, `components.RemovalPreviewWarning`, OC-28, DEVDESK-826); nothing to remove opens no confirmation, an answer that arrives while another confirmation is open or on another tab is dropped (the router sends the answers of a `P` to their view wherever the user is, `Abandoned` off screen: no confirmation opens, `internal/app/prune_routing_test.go`), and a second `P` while one runs is refused; the bilan outlives the list refresh (`FooterMessage.ClearUnlessRemoval`), and names are drawn through `components.Printable`. Guard F/P is static: `TestNoDestructiveArgvForcesOrPrunes`
(`internal/engineguard/destroy_previewed_guard_test.go`) fails on `-f`, `--force`, `-v`, `--volumes`, `-a`, `--all`, `--depend`, `--filter` next to a destructive
verb and on any prune argv, in `internal/docker` and `internal/kind`; test code is not scanned, so the contracts build `rm -f` and `<kind> prune -f` with
`forceRemoveContainerForTest`, `forceRemoveImageForTest` and `pruneKindForTest` (`internal/docker/removal_helpers_test.go`), and the versioned fixtures
are untouched. A test of a removal stubs the argv strictly (`stubStrict`, `fakecli`) and asserts the exact `rm <id>`. `ClassifyRemoval` reads the engine's words only, never DevDesk's label. Not versioned fixtures yet (probed 2026-11 on docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11 rootless, in `removal_probe_test.go` and `volume_users_test.go`): the "No such ..."
answers of `rm`, `rmi`, `volume rm` and `network rm`, and the inspect of `ListVolumeUsers` (OC-09 scenarios to add). Limit: the frozen lists hold short IDs, a container name equal to another's short ID could be resolved first by the engine (DEVDESK-949, which also holds `network prune` and the unrecorded contract scenarios). See
`docs/architecture/network.md`, "Guard F and P".

**Tests and interpreters (DEVDESK-816, OC-18, I1).** The shell of `T` is `<engine> exec -it <id> <shell>` as an argv array, never through an interpreter, and `DetectShell(id) (string, error)` / `ShellCmd(id, shell) (*exec.Cmd, error)` refuse a malformed ID with `ErrInvalidContainerID` before building or running anything; the containers view shows `container ID refused` at level Error and starts nothing. Guard I1 is static: `TestNoInterpreterIsGivenAConstructedCommandLine` (`internal/engineguard/interpreter_guard_test.go`) fails, with file and line, on a word list that holds a shell or Windows command interpreter (`sh`, `bash`, `cmd`, `powershell`..., any case), its flag (`-c`, `/c`, `-Command`, `-enc`...) and then a word that is not a constant. `ShellCmd` accepts only `/bin/bash` and `/bin/sh` (`ErrInvalidShell`). Register `interpreterExceptions` (key = file + function, `Sites` exact, a reason): `internal/testutil/stepshell` `Run` (permanent, test helper) and `internal/docker/launch.go` `VerifyEntrypoint` (**temporary**, the launch form's entrypoint spliced into `sh -c "command -v "+entrypoint` in a throwaway container; DEVDESK-947). Limits: a constant script, a binary or a flag in a variable, a list built word by word and a script file are not seen; only the word after the flag is judged (`cmd /c start <url>`, DEVDESK-940, is outside); `python -c`, `node -e`, `wsl -e`, `ssh` and the like are not interpreters here. See `docs/architecture/network.md`, "Guard I1".

**Tests and image pulls (DEVDESK-808, OC-10, G8).** Guard G8 is static and run-time: every pull goes through
`imagepull.Pull`, so no path skips the signature check or `trust.yaml` (S6). `TestEveryPullGoesThroughImagepull`
(`internal/engineguard/pull_guard_test.go`) fails, with file and line, on an argv that spells a pull outside
`docker.PullImageContext` (a `[]string` literal, `exec.Command(Context)` or an argv helper with the word `pull`, or
`--pull`/`--pull=<value>` other than `never` and `false`), and on a name of `docker.PullImage` or
`docker.PullImageContext` outside `internal/imagepull` (that package is the home of the reference rule only, not
exempt from the argv one). Three permanent exceptions in `pullExceptions`: `PullImageContext` (the one place that
spells the verb), `PullImage` (its context-free wrapper, no production caller) and the `pullImageContext` test seam of
`internal/ui/oci_resources/image_update.go` (feeds `imagepull.Deps` only). To add one: key = file + function, `Sites` =
the exact count, a reason a reviewer can disagree with; to remove one: delete the entry (an entry whose code is gone,
whose count differs or without a reason fails; `pullMustSee` fails when the detector stops seeing the module's two
known sites). `TestNoPullBypassesTheSignatureCheck` (`internal/ui/oci_resources/pull_verify_test.go`) is a textual test
that covers part of G8 on its own, for that one package. The paths to `imagepull.Pull` are `pullOneImageCmd` (registry
browser and MCP `image_pull_start`, via `ImagePullRequestedMsg`) and `G` (`updateImageCmd`). A launch never pulls: `run --pull=never` (`noImplicitPull`, `internal/docker/launch.go`) is held by
`internal/docker/launch_pull_test.go`, exact argv on both engines. Limits: the scanners' own `run --rm`
(`internal/scan/container_run.go`) pulls their tool images unverified, `scan.image_verification` off makes
`imagepull.Pull` pull the tag as before, kind's pulls (OC-71) and the `skopeo copy` of `internal/nexusbench` (a development tool) are out of scope,
a `[]string{"git", "pull"}` or the two-word `"--pull", "never"` is reported (words, not programs), and a verb from a variable, an argv built word by word, a shell line and a function value are
not seen. See `docs/architecture/network.md`, "Guard G8".

**Tests and launch environment values (DEVDESK-812, OC-14, S9).** A value typed in the launch form never enters argv:
`buildLaunchArgs` emits `-e NAME`, and `LaunchContainer` / `BuildLaunchCmd` give the child `os.Environ()` plus the typed
entries (`dockerCmd.Env`, `cmd.Env`). A test of a launch asserts the argv with `fakecli` (`Invocation.Args`) **and** the
child's environment (`Invocation.Env`), on both engines, never `-e KEY=VALUE`; an entry with no `=` or a name `docker.ValidEnvName`
refuses makes both functions return `docker.ErrInvalidLaunchEnv` and start nothing (`internal/docker/launch_env_test.go`; the
form half is `internal/ui/oci_resources/launch_env_test.go`). A name the engine client or the loader reads (`DOCKER_HOST`, `HOME`, `PATH`,
`LD_*`, `*_PROXY`, ...; `docker.ReservedEnvName`, case-insensitive, exact match plus the `LD_`/`DYLD_` prefixes and the `_PROXY` suffix) is
refused the same way with `docker.ErrReservedLaunchEnv` (OC-15, DEVDESK-813; `launch_reserved_test.go` in both packages): a test that types a
variable uses an ordinary name. A launch log line takes `docker.LaunchLogText(err)`, never the engine's
output. The preview and `ctrl+y` show `-e NAME` and never a value (OC-16, DEVDESK-814; an entry that is not `NAME=VALUE` shows as `-e <invalid>`; the clipboard seam is `writeClipboard`, `launch_preview_names_test.go`); the container inspect hides the values of the sensitive `Config.Env` entries behind `********` until `m` reveals them, and `Y`, `/` and the display only see what is shown, OC-13, DEVDESK-811, `internal/ui/containers/inspect_mask.go`, `viewer.Maskable`. The launch cache `launch-options.json` keeps the names of the variables and never a value (OC-17, DEVDESK-815; `LaunchOptionsEntry.EnvNames`, `cache.EnvNames`; an older file is migrated on the read and rewritten 0600; the form comes back with `NAME=` and a hint; `launch_options_names_test.go`, `launch_cache_names_test.go`). See
`docs/architecture/network.md`, "A launch passes environment values to the child".

**Tests and a refused launch (DEVDESK-824, OC-26, criterion 3).** `docker.ClassifyLaunch(err)` (`internal/docker/launch_refusal.go`) reads only the output kept by a `*LaunchError`, never its label, for the exit codes 125 and 126 only, on the first four non-empty lines anchored at their start, and confirms the value the launch ASKED for (`LaunchError.name`, `LaunchError.bindings` from `docker.HostBindings`); the sentences are `docker.NameTakenMessage` and `PortTakenMessage`, with no word of the engine, and a name that is not `docker.IsContainerName` is never classified. The eight fixtures of the campaign `launch` (`name-taken`, `port-taken`) are the table; a new class is a new recorded fixture, never a guessed text. The view says it through `m.footer.Error` in `handleContainerLaunchComplete` and logs `docker.LaunchLogText` plus `(refused: name taken)` or `(refused: port taken)`. A test replays a fixture with `useFixtures` (`internal/docker`) or `fakecli.Fixtures` (the view). Criteria 1 and 2 are checked BEFORE the launch (the form, not the model): the submit validates the syntax, then ONE command (`launchPreflightCmd(seq, checkName, checkPorts)`, plain values) reads fresh names (`docker.ListContainerUsageContext`, `ContainerUsage.NameTaken`) and this machine's sockets (`ports.Listeners`, `ports.InUse`) under 5 s, and its `LaunchPreflightMsg` (no launch option on it) underlines the field (Rule 140) with the same sentences; a read that fails or times out lets the engine decide (fail-open), a remote engine (`docker.EnginePortsAreLocal`) skips the ports. A test never reads the real table: `ports.Listeners` **panics** in a test binary unless the `connections` seam is replaced (DEVDESK-824), and `TestMain` of `internal/ui/oci_resources` neutralises the form's two seams `launchUsageRead` and `launchListenersRead` (`useUsageRead`, `useListenersRead`, `pressEnterThroughCheck`, `deliver`); a test that presses enter on a launch form with a name or a host port in another package must replace them too. See `docs/architecture/network.md`, "A launch the engine refused for a name or a port already taken" and "A launch checks its name and its host ports first".

**Tests and the canary (DEVDESK-821, OC-23, S8).** To prove a value is nowhere it must not be, a test types `SECRET=canary` where a secret could be typed and asserts absence on named surfaces with `internal/testutil/canary`: `canary.Home(t)` (isolated HOME, XDG and profile variables, plus its `Files` surface that reads names and contents), `canary.CaptureLog`, `canary.Recorder` for a clipboard seam, `canary.Text/Lines/Static/Environ`, `canary.Surfaces` + `Add`, `canary.AssertAbsent(t, ...)`, `canary.AssertPresent` (the proof the test can see the value, e.g. `Invocation.Env`, the revealed inspect) and `canary.AssertWired(t, home, surface)` (proves a Files surface reads the directory the code writes to; `TMPDIR` is not isolated, see network.md). A story that adds a place that can hold a value adds a `Surface` to the list. Only `_test.go` files import it (`TestOnlyTestsImportCanary`, C2). Tests: `internal/ui/oci_resources/canary_launch_test.go`, `internal/ui/viewer/canary_inspect_test.go`, `internal/app/canary_launch_test.go`. A canary test uses `fakecli` for the engine (its package `TestMain` calls `fakecli.AsTool`), never a real clipboard, keyring or HOME. See `docs/architecture/network.md`, "The canary test".

**Tests and compose (DEVDESK-865, OC-50, S7/G9).** DevDesk never reads a Compose file or a `.env`, never searches for one and never starts `compose`: a
Compose project is read from the `com.docker.compose.*` labels the engine reports. Guard G9 is static and run-time. `TestNoComposeFileIsRead`
(`internal/engineguard/compose_guard_test.go`, reusing the helpers of G2, G3 and G8) reads every non-test `.go` file and fails, with file, line and
function, on a literal or folded constant that names a Compose file (`compose`, `docker-compose`, `podman-compose` with `.yml`/`.yaml` and their
override or `-`/`_` variants such as `docker-compose-prod.yml`), a `.env` or `.env.<anything>`, or a glob that matches one, and on an argv word `compose`, `docker-compose`, `podman-compose` or
`compose-spec`. Three permanent exceptions in `composeExceptions`: `internal/ui/fileicon/fileicon.go` `<package level>` (6 sites, the name-to-icon
tables, nothing is opened) and `internal/scan/buildcontext.go` `<package level>` and `isSensitiveName` (1 each, `CheckBuildContext` lists the names of
a build context to report a `.env` that would be copied into the image, never reads its content, runs from a scan of a directory, never from an action on a container project). To add
one: key = file + function, `Sites` exact, a reason; an entry whose code is gone, whose count differs or without a reason fails;
`composeMustSee` fails when the detector goes blind. Run time: a canary test that opens the view and the router with a decoy directory
(`composeDecoyDir(t)`: `.env`, `compose.yaml`, `docker-compose.override.yml`... holding `SECRET=canary`, declared in `_test.go` files of
`internal/ui/containers` and `internal/app`, duplicated on purpose so no non-test file spells those names) and asserts the canary surfaces stay
clean; OC-53 and OC-54 add their actions to it. Limits: a name built at run time, `COMPOSE_FILE`, a constant from another file, a shell line, an
external binary (Trivy, Gitleaks, plumber, kubeconform, git read what they are pointed at) and a generic walk of `*.yaml` that decides by content
(`k8s.Discover`) are not seen, nor an argv that is a named slice type, an array, `append([]string{"docker"}, "compose")` or the argument of a helper outside `argvCallees` (none in the module today); `versions.env` and `.envrc` are not `.env`; a bare `docker-compose`, `podman-compose` or a literal starting with `compose.`, `docker-compose.` or `podman-compose.` is a name outside an argv. See `docs/architecture/network.md`, "Guard G9".

**Tests and sensitive mounts (DEVDESK-818, OC-20, S4).** `docker.SensitiveMounts(opts)` (`internal/docker/launch_mounts.go`) is a reader that flags a bind mount equal to, under or an ancestor of `/etc`, `$HOME` (itself), `~/.ssh`, `~/.devdesk` or an engine socket (Docker, Podman and containerd at their usual places, `$XDG_RUNTIME_DIR`, the `unix://` path of `DOCKER_HOST`/`CONTAINER_HOST`, any socket file), or equal to `/` or under `/proc` (root, which also asks for the named engine-socket choice), a `type=glob` expanded, and one it cannot read (`unverified`), on `Volumes` (`-v`) and the new `Mounts` (`--mount VALUE`, emitted after the `-v` pairs), after expansion of `~`, resolution of links (a `..` after a link is read both ways, link first and path cleaned first) and normalization, `--mount` keys and `type` in any case (`glob` and `volume-opt=device=` included); one fixed reason per category, nil on Windows. The launcher does not call it: the launch form does, at the submit, and opens a `ChoiceModal` over the form (Cancel by default, `Mount anyway`, or `Mount the engine socket` with an Error footer derived on every render when a socket is among the mounts; no letter answers). The Volumes field takes `--mount` values (a `type=` token starts one and runs on over `key=value`, `readonly` and `ro`; `splitVolumeField`). A test of a mount sets `HOME`, `XDG_RUNTIME_DIR`, `DOCKER_HOST`, `CONTAINER_HOST` and the working directory itself (`newMountEnv`, `isolateMountHost`). See `docs/architecture/network.md`, "A launch asks before it mounts something sensitive of the host".

**Tests and privileged launch options (DEVDESK-819, OC-21, S4).** No input produces `--privileged`, `--pid=host` or `--cap-add=SYS_ADMIN`: `buildLaunchArgs` emits a closed list of flags, and `LaunchContainer` / `BuildLaunchCmd` return `docker.ErrInvalidLaunchOption` (never holding the value) and build nothing when `Image`, `Name`, `Entrypoint`, `User`, `Network` or an entry of `Ports`, `Volumes` or `Mounts` starts with `-` (`Env` values stay free: they travel in the environment). `docker.SharesHostNetwork` (`host`, trimmed, any case) is read by the launch form, not the launcher: the host network goes behind the same modal as the sensitive mounts (`holdForConfirmation`, one modal for every reason, Cancel by default, title `Host network`, action `Use the host network`, `Mount and use the host network` with mounts), the footer warns at level Warning while the Network field holds it and the preview shows the line in `theme.ColorFooterWarn`. The form underlines a Name, Entrypoint, User, Volumes or Additional ports value that starts with a dash (Rule 140, `<Label> cannot start with a dash`, the first on screen in the footer); Network and Image say it in the footer alone. A test of a launch uses a value that does not start with a dash and a network other than `host`, or answers the modal. `container:<id>` and `none` are not classified; `VerifyEntrypoint` is DEVDESK-947. See `docs/architecture/network.md`, "A launch refuses what reads as a flag and asks before the host network".

**Tests and an unavailable engine (DEVDESK-822, OC-24).** A read that cannot ask the engine returns `*docker.UnavailableError` (`ErrEngineNotFound`, `ErrEngineUnreachable`, `ErrEnginePermissionDenied`, `Reason`, `Engine`, `Label`), and `UserMessage()` is one fixed sentence per class and engine, never a fragment of the engine's text (`docker.UnavailableMessage(err)`). `docker.ClassifyUnavailable` reads only `Stderr` of an `*exec.ExitError` and `Output` of an `*engineError` (never DevDesk's label, never an error built from text), on at most three lines, anchored at their start, permission before unreachable; its markers come from the probes of `docs/measurements/2026-11-28-engine-unavailable.md` and are narrow on purpose (an unknown text keeps `... — check logs`), unlike `notReachableMarkers` of the removal, which is wide the other way. A test of a class uses the probed text of `unavailable_probe_test.go` (a dated table, not versioned fixtures; add a probe there, never a guessed text), `stubStrict` with an `*exec.ExitError{Stderr: ...}` in `internal/docker`, and for a binary that is absent `fakecli.Install` with only the OTHER engine (or the stub's `missing`): never a real engine (G1). `Error()` holds no word of the engine: the cause (one line, URLs reduced to scheme and host, control and bidi characters dropped, 200 bytes) is `LogText()` / `docker.LogText(err)`, and an MCP client gets the sentence (`agentFacingError`, `imagesRefusal`). `internal/mcp` has a `TestMain` for `fakecli` since this change. The Podman sentences and the Podman classes are proposed and to be validated (plan Q2). `engine.Unresolved(preference)` keeps the configured engine current when `Resolve` fails. The views say it through `components.EngineDown` (`docs/architecture/ui-components.md`): `Observe(err)` holds the sentence of an `*UnavailableError` found in the chain (anything else is ignored and keeps the generic `... — check logs`), `Status()` is `{Text, LevelError}` with no timer, `Clear()` on the first list that succeeds. `:containers` has one, `:oci` one per tab (`imagesDown`, `networksDown`, `volumesDown`, only the active tab's is shown); a classified failed list empties the table (Rule 139) and sets **no** footer message, `status()` returns the load of an empty table first and the state after it (a `ctrl+r` shows the dot, then the state; `WantsBlink` is false while the state is shown), and a `Removal` bilan set before survives (`ClearUnlessRemoval`). A view that shows these errors logs `docker.LogText(err)`, never `%v`. The viewer reads `UserMessage()` through `errors.As` and imports no `docker` (`TestTheViewerDoesNotImportDocker`). A test of a view installs `fakecli` with the probed stderr (`engine_down_probes_test.go` of the view), or only the other engine for an absent binary; a test that feeds a router the list of a view with no engine on `PATH` skips that list message (`feedWithoutTheList`), since an engine that cannot be asked now empties the table. See `docs/architecture/network.md`, "Engine unavailability".

**Tests and who uses what (DEVDESK-823, OC-25).** `docker.ListContainerUsage()` (`internal/docker/container_usage.go`) is ONE `ps -a -q --no-trunc` and ONE grouped `inspect --format {{json .}}` for every container, stopped ones included; `ImageUsers(id)`, `VolumeUsers(name)` and `NetworkUsers(n)` return `known == false` for a usage never read, a malformed question or (images, networks) an unreadable `Image` / `NetworkSettings` of any container (never "unused"; `VolumeUsers` is the OC-22 computation (`ListVolumeUsers` is now that same read)). Joins: image on `Image` without `sha256:`, network on the NAME (key of `NetworkSettings.Networks`), volume on `Mounts[].Name`; never `Config.Image`, `ImageName`, `ancestor` or `network inspect .Containers` (measurement `docs/measurements/2026-11-28-container-usage-shapes.md`). A test of it stubs the runner strictly (`usageEngine`, two argv only) from the probed shapes, not from versioned fixtures. `docker.StopAndRemoveContainer(id)` is `StopContainer` then `RemoveContainer`, spells no verb and no option, and is in `destructiveComposed` (G3) and read by `TestStopAndRemoveContainerReusesTheValidatedWrappers`. `components.InUseRefusal` is the footer sentence of the refusal. The views: `:oci` reads the usage with the lists (`Init`, `refreshReads`, after each removal; ONE read in flight, `usageReading` set in `Update`) as `ContainerUsageMsg`, a failed read is an unknown usage (logged with `docker.LogText`, no footer), and `D` is greyed with the `InUseRefusal` sentence by one computation for the header and the handler (`imageDelete`, `volumeDelete`, `networkDelete` in `availability.go`), pressing it asks the engine nothing and an unknown usage keeps `D` active; the target of `D` is frozen when the modal opens (`:oci` `deleteTarget`, `:containers` `deleteTarget`), never the row under the cursor at `Yes`; a network is refused WITHOUT running `network rm` when the usage re-read in the same Cmd (`removeNetworkIfUnused`) says used (`1 network could not be removed (in use)`) or unknown (`1 network could not be removed (see logs)`), because `network rm` does not protect a stopped attached container; `:containers` offers `Stop and delete` (Cancel by default) on a `running` container only, one Cmd `docker.StopAndRemoveContainer(id)` on the ID frozen at the opening (the short one, 12 hex, as in OC-22: DEVDESK-949), outcome `ContainerStopRemoveMsg` routed by `routeAnswer` (`internal/app/delete_routing_test.go`). A test of these views stubs the engine with `fakecli` (the `usageMachine` of `usage_machine_test.go`, `engineWith`), asserts the journal is unchanged by a refused `D`, and never `-f`. See `docs/architecture/network.md`, "Who uses an image, a volume or a network".

**Tests and `K` (DEVDESK-827, OC-29; DEVDESK-952).** `K` offers the actions of the state of the row, from one table, `lifecycleActions(state, engineName)` (`internal/ui/containers/availability.go`): running Stop, Restart, Pause and `Kill (SIGKILL)`; exited and stopped Start, Restart; created Start; paused Resume and, on Docker only, Stop (Podman refuses `stop` of a paused container, code 125, `docs/measurements/2026-11-28-container-lifecycle.md`); dead, restarting, removing, an unknown state (through `Printable`) and no row open no modal and say why at level Warn, never in silence. `K` is greyed by the same computation (`Model.lifecycle()`, Rule 130). The modal freezes the container and the offered actions (`lifecycleTarget`); the pick runs `<verb> <id>` on that ID, after reading it again in the list in memory (gone or no longer valid: Warn, no engine call). A test of `K` installs `fakecli` strictly (`installEngine`, `verbOK`) on both engines (`forEachEngine`), asserts the exact journal (`wantJournal`) and reads the buttons with `ChoiceModal.Choices()`; a new state or engine cell is a row of `matrix()` in `availability_test.go`, never a loosened assertion. `ContainerActionMsg` is routed by `routeAnswer`. `Kill (SIGKILL)` (OC-30, DEVDESK-828) is offered on `running` only (a paused container's kill is not measured), after `Pause`, and opens a second `ConfirmModal` (No by default, `WithoutYesShortcut()`, header without `y/n`) that says the process gets no time to stop cleanly; Yes runs `kill <id>` on the frozen ID after the same in-memory re-check, and esc on either modal runs nothing (`kill_test.go`). See `docs/architecture/network.md`, "`K` per state". Not recorded yet: contracts and fixtures of the five verbs (DEVDESK-955).

**Tests and the success line (DEVDESK-832, OC-34).** An action that worked ends with `<Past> '<name>'` at level Info through `FooterMessage.Succeeded(past, kind, name)` (`internal/ui/components/removal_footer.go`): `Stopped`, `Started`, `Restarted`, `Resumed`, `Paused`, `Killed` on `:containers` (K; `past` of `lifecycleWords`) and `Deleted` for a `D` of one container, image, volume or network; the name goes through `Printable` (`Deleted the volume` when nothing is left of it). It is set when the engine answers, protected from the list refresh like a removal bilan (`ClearUnlessRemoval`), replaces an Info but never a Warn or an Error, and arms one timer (nil when it yields). A failure shows only its error; `P` keeps `Removed N <type>`; creations and pulls are silent. A new action of K or D needs its past tense (`TestEveryKAndDActionHasASuccessMessage`). See `docs/architecture/ui-components.md` and `network.md`, "`K` per state".

**Tests and the greyed keys of Containers (DEVDESK-829, OC-31).** Every key of the header that acts on the selected row has one availability read by the header and by its handler (Rule 130): `Model.lifecycle()` (`K`), `shell()` (`T`, greyed unless `running`, `Shell needs a running container`) and `needsRow()` (`Space`, `D`, `L`, `J`, `enter`: greyed with no row, `No container selected`; `Space` marks a row since OC-56 and the pause is a button of `K`, see `ui-components.md`, "`Marking`"), all in `internal/ui/containers/availability.go`, reasons in named constants, recomputed at every render. A greyed key says its reason at level Warn (`Model.refuse`) and starts nothing; `T` is greyed on a paused container too (`exec` on a paused container is not measured; both engines are expected to refuse it); `L` and `enter` stay lit on a stopped container; a busy row and a shell detection under way do not grey. A new key that acts on a row gets an availability, a row of `actionKeys`/`actsOn`/`reasonFor` in `greyed_keys_test.go` and a count in `wantGreyed` of `TestNoGreyedKeyOfContainersAnswersInSilence`. See `docs/architecture/network.md`, "`K` per state".

**Tests and engine contracts (DEVDESK-806, OC-09a1).** A contract is a `TestContract*` function of a
`*_contract_test.go` file of the package it contracts (today `internal/docker/engine_contract_test.go`); it reaches a real
docker or podman, outside CI, in the test VMs: `DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract -- <docker|podman> <n|n1>
[--mode rootful|rootless] [--no-reset]` (`tools/engine-vms/contract.sh verify`, which acts on the Incus host; run by hand, never
by a test). The task never sets the variable; the user sets it for the one command and never exports it (an exported variable opens the gate for every later `go test`). The gate is `enginecontract.Decide`
(`internal/testutil/enginecontract`): the variable not `1` skips, `CI` (or `GITHUB_ACTIONS`, `GITLAB_CI`, `BUILDKITE`, `TF_BUILD`) set refuses (even with the variable), then the tool
(`DEVDESK_ENGINE_CONTRACT_TOOL`, docker or podman, no default); a plain `go test` skips every contract. Every contract starts
with `requireEngine(t)` (defined in `contract_support_test.go`, its first statement `enginecontract.Require(t, probeEngine)`):
gate, `AllowRealEngine`, probe, N and N-1 check, banner. Do not call `engineguard.AllowRealEngine` yourself. Guards: G5
`TestGuardContractTestsCallRequireEngine` (`internal/engineguard/contract_guard_test.go`: R1 first statement, R2 only
`TestContract*` functions and no `t.Parallel` in a contract file, R3 where `requireEngine` and `AllowRealEngine` may be
called, R4 the definition starts with `enginecontract.Require(`; `contractExceptions` is empty), C1
`TestOnlyTestsImportEngineContract` (only `_test.go` files import `enginecontract`), `TestNothingOpensTheContractGate`
(`mise.toml` and the workflows never set the variable) and the child-process test
`TestEveryContractIsSkippedOrRefusedOutsideAContractRun`. The production function that reports a missing binary is
`engineAvailable()` (it was `requireEngine()`). The probe templates are the plan's, **to be confirmed on the test VMs**.
Recording (OC-09a3, DEVDESK-944): `DEVDESK_ENGINE_CONTRACT=1 mise run engine-contract:record -- <docker|podman> <n|n1> [--mode ...] [--keep-out <dir>]`
(`contract.sh record`; `--no-reset` is refused, `--keep-out` is the dry run) sets `DEVDESK_FIXTURE_RECORDING` and `DEVDESK_FIXTURE_OUT` in the VM only,
`c.exchange` redacts and writes through `Session.Record` (lab mark required, leak check before the write), and the one output directory comes back by
a tar that is **listed and refused when an entry is not `<campaign>/<name>.cli`, then extracted strictly** (new `mktemp -d`, no `--same-owner`)
before `engine-fixture-import --require-denylist` checks it all again (a recording needs `DEVDESK_FIXTURE_DENYLIST` with at least one term; the
strict extraction is `tools/engine-vms/unpack_recorded.sh`, with a 16 MiB cap on the archive and on the sizes it announces). In verify mode `Session.Verify` with fixtures for the engine but none for the scenario fails, and with **no** recorded fixture at all fails (`enginecontract.RequireFixtures` is true since OC-09b2; it used to log and go on, never skip: a skip ends
the contract). See `docs/architecture/network.md`, "Engine contracts" (Recording).
Resources (OC-09a2, DEVDESK-943): everything a contract creates carries the label `devdesk.test=<run id>` and the name
`ddc-<run id>-<role>` (`c.container`, `c.volume`, `c.network`, from `DEVDESK_ENGINE_CONTRACT_IMAGE`, never pulled), and every call
goes through the recorder of the contract and its allow list `contractArgvRule`, which reads options and not only verbs (`run` and
`create`: a list of options up to the image, `--name` under `ddc-<run>-`, the label, `--pull=never`, named volumes of the run only,
no `--privileged`, `--replace`, bind mount, host namespace, `--cap-add`, `--device`, `--security-opt`, published port; a destructive
verb names only resources of the run and takes only its own options, so no `--force` on `network rm` or `--depend` on `rm`;
`--host`, `-H`, `--context`, `--connection`, `--url`, `--remote`, `--root`, `--runroot`, `--storage-driver` are refused at any
position; every `prune`, `system`, `pull`, `rmi` and `pod create` are refused (but inside the three windows below); an unknown verb or option is refused: add it there
with its reason). `Require` also refuses `DOCKER_HOST`, `DOCKER_CONTEXT`, `CONTAINER_HOST` and `CONTAINER_CONNECTION` (not the
`~/.docker/config.json` context), and the image must be `repository@sha256:<64 hex>` (`contract.sh`: the exact alpine pin). The cleanup (`cleanupNow`, registered by `startContract`) lists by the
label filter, **inspects the label of each candidate again**, removes only a label equal to the run through `Remove*` (G3), and
reports anything else without touching it. Creating or removing needs the lab mark on top of the gate: `DEVDESK_ENGINE_CONTRACT_RUN`
valid and `/etc/dd/current` holding `n` or `n1` (`enginecontract.CheckLab`; root can forge the file on a dev machine, it stops an
accident, not an adversary). `contract.sh` pulls `CONTRACT_IMAGE` (`versions.env`, pinned by digest) into the VM, the only pull,
and checks a label-less sentinel container after the contracts (`vm_as_mode`). See `docs/architecture/network.md`, "Engine contracts".
First scenarios (OC-09b1, DEVDESK-807): nine more contracts in `containers_`, `images_`, `networks_`, `volumes_` and `launch_contract_test.go`
(`ps-health`, `inspect-absent`, `rmi-used`, `rm-used` for a network and a volume, `volumes/ls`, `volumes/prune-unused`, `name-taken`,
`port-taken`), with helpers in `contract_support_test.go`: `healthContainer`, `waitHealthy`, `portHolder` (port 18080 on loopback),
`usedVolume`, `usedNetwork`, `usedImage`, `public`, and three **windows** for the argv `contractArgvRule` refuses, each one argv, once, for one call, never a
loosening of the rule: `expectPrune` (`<kind> prune -f` of container, network or volume, only when a read right before shows the whole
store is this run's), `expectRefusal` (one `run` that names the window's name and optionally one loopback port; what the engine leaves
behind under that name is removed by id) and `expectRmiRefusal` (`rmi <id>` only after the ancestor filter shows a container of the run uses the image). Comparers
`enginecontract.Tolerating(Durations, Timestamps, Health)`, `SameUpToDurations` and `SameUpToDurationsAndHealth` leave the values that move with the clock out
of a comparison; `contract.sh` passes the sentinel's id as `DEVDESK_ENGINE_CONTRACT_SENTINEL` and the recorder redacts it to the role `sentinel`.
Their fixtures are versioned since OC-09b2 (40 files, ten scenarios, docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11; `minVersionedFixtures = 40`,
`RequireFixtures = true`): the verify mode compares. Recording adds `Redaction.Anonymous` (`c.anonymous(n)`: the endpoint ids of docker's refusals, replaced in
order of appearance, a word beyond n still refused), `FixedTimestamps`/`FixedDurations` (`c.normalize(...)`: fixed values in a recording only, `ps-health`) and the
comparer `SameUpToContainerIDs` (`rmi-used` names the sentinel or the container of the run). Never edit a `.cli` by hand: record again.

**Tests and recorded CLI exchanges (DEVDESK-805, OC-08a).** `internal/enginefixture` holds what a docker or podman
answered to one argv, one `.cli` text file per exchange (`# key: value` headers in a fixed order, stdout and stderr of
declared length, base64 for what is not safe text, LF only, `Format(Parse(b)) == b`; `record: pending` is never loaded).
`Parse`, `Load`/`LoadFS`, `ForConfig(fixtures, tool, version, mode)`, then `NewReplay`: the key is the tool and the exact
argv, the test picks its configuration, `Answer` returns a copy, `Unused()` lists what nothing asked. In `internal/docker`
a test calls `useFixtures(t, f...)` (`fixture_runner_test.go`, in memory; a non-zero exit is a `*fixtureExit`, read its code
through `interface{ ExitCode() int }`, not `ExitError.ExitCode()`, which is -1 there); a view test calls
`fakecli.Install(t, fakecli.Fixtures(t, f...), "docker")`, and `fixture_equivalence_test.go` holds the two paths equal.
`fakecli` carries the bytes of a `Reply` unchanged. Only `_test.go` files and `internal/testutil/fakecli` import
`enginefixture` (guard E1, `TestOnlyTestsImportEngineFixture`). **Real fixtures are versioned since OC-09b2** (`fixtures/<campaign>/`, 40 files): the
mechanisms also run on `internal/enginefixture/testdata/synthetic` (`recorded-by: synthetic`). The recorder (OC-09a3, DEVDESK-944) is
`enginefixture.Redact` (ids, home, run id, host, user to placeholders; a short user such as `dd` is left for `CheckLeaks` to refuse),
`enginecontract.Session.Record`/`Verify` and `enginefixture.Import`, run on the workstation by `internal/enginefixture/cmd/engine-fixture-import`
(all or nothing, one configuration, N and N-1, leak check with `DEVDESK_FIXTURE_DENYLIST`; an unchanged fixture is not rewritten, a `skip` one is
kept, nothing is deleted); `mise run engine-contract:record` runs the whole chain. See `docs/architecture/network.md`,
"Recorded fixtures".

**Guards on recorded fixtures (DEVDESK-942, OC-08b).** `TestFixturesLeakNothing` runs `enginefixture.CheckLeaksAs` on every
`.cli` file of the tree (`fixtures/*/*.cli`, `testdata/*/*.cli`, pending files included), with the external deny list
(`DEVDESK_FIXTURE_DENYLIST`, a file outside the repository, one term per line) and the identities of the machine
(`MachineIdentities`); a failure names file, line and rule, never the text found. Rules: `secret-token-format`,
`jwt-like-value`, `host-not-allowed`, `private-or-link-local-address` (the engines' default networks are allowed),
`public-address` (a public IPv4 or a global IPv6 address, documentation ranges and loopback allowed; OC-09a3), `internal-name`, `personal-path`
(`fixture-user` and `ImageHomes` allowed), `lab-identity`, `local-identity`, `exact-term`, `sensitive-env-value`, `invisible-character`; names are matched at the word, a dot included as a boundary. The detectors
are shared with Nexus in `internal/fixtureleak` (do not declare one again in either fixture package). `TestFixturesAreNotStale`
reads N and N-1 from `tools/engine-vms/versions.env` (`ParseVersions`): a bump edits that file, `versions_test.go` and
`network.md`, then records again; `minVersionedFixtures` is 40 (OC-09b2) and never goes down. `TestNoPendingFixtureIsVersioned`
refuses a `record: pending` file under `fixtures/`, and `DEVDESK_FIXTURE_RECORDING=1` when `CI` is set (a local session
only); `TestRecordingSessionIsNeverSetByTheStandardChecks` keeps that variable out of `mise.toml` (outside the recorder
tasks) and out of `.github/workflows`. A `record: skip: <reason>` fixture is kept and checked, left out of `ForConfig`
and refused by `NewReplay`. Exception lists, exported and kept by hand, each entry with its reason: `ImageHomes`,
`AllowedInternalNames`, `AllowedSensitiveEnvNames`. Limits: an arbitrary host name or an FQDN whose short name is not in
`MachineIdentities` is seen only through the deny list, a local network in `172.17.x` passes, the short lab term `dd` has strict
boundaries (and still matches the command `dd`), `GPG_KEY` is allowed by name. See `docs/architecture/network.md`, "Recorded fixtures".

**Tests and `K` on a Compose project (DEVDESK-868, OC-53).** `K` on a container whose `Project` equals exactly (case and spaces) that of at least one other container of the list in memory opens a scope `ChoiceModal` (`This container` / `All N containers of '<project>'`, Cancel by default), then a verb `ChoiceModal` (`Stop`, `Restart`, `Start`) that is the confirmation; `This container` is the OC-29 modal unchanged. The members are frozen at the opening (`frozenProject`, list order, every state), at most 8 names then `and M more`, through `Printable`. The verb pick returns ONE Cmd (`resolveProjectCmd`, `internal/ui/containers/project_scope.go`) that calls `docker.ResolveContainerIDs` (`internal/docker/container_full_ids.go`): ONE `ps -a -q --no-trunc`, a join by prefix on the 12 hex, fail closed with a nil map (malformed ID, context over, engine unavailable, failing `ps`, a line that is not a full ID, a short ID two containers share: nothing is run, an Error footer in DevDesk's words); a member the engine no longer holds is `BatchTarget{Gone: true}`, no argv, `already gone` in the bilan. The read is numbered (`projectSeq`, `Model.reading`) and its answer, `ProjectResolvedMsg{Seq, Request}` or `ProjectActionFailedMsg{Seq}`, is dropped when the number is not the current one (view rebuilt, older read, `esc`); `esc` abandons the read, the status says `Reading the containers of '...'`, and the header has ONE `esc` entry (`escShortcut`). A valid answer calls `handleBatchRequest` directly with the shared request (never re-emitted as a message: a rebuilt view would take it); `ProjectResolvedMsg` and `ProjectActionFailedMsg` are routed by `routeAnswer`; the modals draw the project cut at 14 cells and names at 40, the confirmation lists up to 20 names (running first, then the others), and no scope is offered for a project that may have been cut at 256 bytes (`docker.ProjectMayBeCut`); the engine receives exactly `<verb> <64 hex>` per member, never `compose`, never the project name (G9, `TestComposeDecoyReachesNothingWhenAProjectActionRuns`), and `Project` is a container's own text: the frozen list shown is a display, never a proof. More than 500 members: `batchTooManyMessage`; `K` while a lot runs on a project container: `batchBusyMessage`. `esc` is in `GetShortcuts` while a read or a lot runs. The start order is not guaranteed (the help says so). Update the test of a new key of the lot in `help_keys_test.go` (state `Batch`). See `docs/architecture/network.md`, "Actions on a Compose project".

**Tests and `D` on a Compose project (DEVDESK-869, OC-54).** `D` on a container with a project scope (same detection as `K`) opens the same scope modal; `This container` is the OC-25 path unchanged (`openDeleteModal`, short ID, no full-ID read), `All N` opens ONE `ChoiceModal` whose only action is `Delete` (Cancel by default, up to 20 names, says each running container is stopped just before it is deleted and `Volumes are not deleted.`, no `projectNamesNote`), and `Delete` goes through `startProjectRead(scope, docker.BatchDelete)`: the OC-53 read, then ONE OC-52 batch of `stop <64 hex>` and `rm <64 hex>` per frozen member, never forced, never a volume, never `compose` (`TestComposeDecoyReachesNothingWhenAProjectDeleteRuns`). A paused member is refused by Podman's `stop` (bilan `could not be deleted`, documented limit). See `docs/architecture/network.md`, "Deleting a Compose project".

**Tests and the marked selection (DEVDESK-870, OC-55).** With at least one container marked with `Space`, `K` and `D` act on the marks (`internal/ui/containers/selection.go`), never on the row under the cursor and never on a Compose scope (the order is selection, project, row; no mark leaves OC-29, OC-25 and OC-53 as they were; `P` ignores the selection). The marked containers are frozen when the key is pressed (`frozenSelection`, whatever the filters hide): `K` opens a verb `ChoiceModal` (Stop, Restart, Pause, Start, Resume that apply to at least one member, never Kill), then a one-action confirmation that lists the targets, their count, `N skipped (not running, busy)` without the names of the skipped, and `N selected rows hidden by the filter`; `D` is one confirmation (`Delete`, each running one stopped just before it is deleted, volumes not deleted) and the lot is `docker.BatchDelete`. The full IDs come from the OC-53 read (`runSelection`, one `ps -a -q --no-trunc`, `projectReading.selection`) and the lot is OC-52's. The marks of the frozen selection are cleared when the lot is launched (`launchedSelection` in `handleProjectResolved`, `datatable.UnmarkKeys`; a mark set during the read stays), never by a cancel, a refusal, an `esc` or a failed read; `K` and `D` are refused (Warn, no modal) while any read of IDs is under way (`refuseWhileReading`). A selection that cannot be read (`MarkCount() != len(Marked())`) greys `K` and `D` and is refused with `msgSelectionUnresolved`; over 500 applicable targets is `batchTooManyMessage` with no `ps`. The hidden-rows line is derived in `status()`, with no timer. See `docs/architecture/network.md`, "Actions on the marked selection".

**Tests and the cluster package (DEVDESK-874, OC-59a, G10).** `internal/cluster` describes a local Kubernetes cluster and the tool that runs it without ever naming the tool: a view, the router and a test of either reach a backend only through `cluster.Backend` and test against `clustertest.Fake` (`clustertest.Install(t, fake)` registers it under `cluster.DefaultBackend` and restores the registry in `t.Cleanup`; global state, no `t.Parallel`; `clustertest` is imported by `_test.go` files only). Only `main.go` and the backend package (`internal/kind`, OC-59b) import a backend (`TestTheViewsDoNotImportABackend`, tests included). Guard G10 (`TestNoUserFacingTextNamesTheBackend`, `internal/engineguard/cluster_guard_test.go`) fails, with file and line, on a string literal holding the word `kind` in `internal/cluster`, `internal/command`, `internal/jobs`, `internal/ui/clusters` (required since OC-62a) and `internal/ui/jobsview` (required since OC-62b; its first text column is titled `Type`, not `Kind`): say "cluster tool", never add an exception for a sentence; the one exception is `DefaultBackend` (data). A backend builds its failures with `cluster.NewError(class, op, name, cause, err)`: `Error()` is fixed, the redacted cause (`internal/logredact`) is in `LogText()` only, and a call on a context that already ended returns a bare `context.Canceled` (cancelled) or a `*cluster.Error` of `ClassTimeout` wrapping `context.DeadlineExceeded` (deadline), never anything else; `Delete` takes only the dedicated kubeconfig (`cluster.CheckKubeconfig`, `ErrKubeconfigPath`). Every backend runs `clustertest.CheckBackend`. See `docs/architecture/clusters.md` and `docs/architecture/network.md`, "Guard G10".

**Tests and the cluster backend (DEVDESK-970, OC-59b1, G6).** `internal/kind` is the only package that names the cluster tool and it is outside G10 on purpose (`toolBinary`, the `io.x-k8s.kind.*` labels and `KIND_EXPERIMENTAL_PROVIDER` are data); what keeps it neutral is run-time: every error a method returns goes through `assertNeutral` (a `*cluster.Error`, name, profile, `ErrKubeconfigPath`, `ErrInvalidEngine` or a bare `context.Canceled`, `Error()` and `UserMessage()` without the word), and the tool's words reach `LogText()` only. Its `TestMain` is `os.Exit(fakecli.Main(m))` and a test installs `kind` and the engine with `install(t, shape, exchanges, tools...)` (`fakecli`, strict: the argv, `Invocation.Env` and the order of the journal are asserted, `forEachEngine` runs both engines, no `t.Parallel`: `runner`, `commandContext` and `engine.Current` are global); the file `runner.go` is the only one that starts the tool (G2 `Required`, G1 `engineguard.Check` first), by `exec.CommandContext` and nothing else: guard G6 (`TestNoProcessIsKilledByHand`, `internal/engineguard/kill_guard_test.go`, scope `internal/kind`, `killScopes`) fails on `.Kill(`, `.Signal(`, `syscall.Kill`, `unix.Kill`, `os.FindProcess`, an assignment to `Cmd.Cancel` and any `exec.Command(` with no context, so a cancellation test replaces the `commandContext` seam with a helper process (`helperCommand`, `TestHelperProcessHangs`, no `PATH` change, no copy of the test binary: F2) and reads `WaitDelay` (5 s) and the code address of `Cancel` (`exec.CommandContext` sets a default one, so it is never asserted nil). The child's environment is `childEnviron`: `KIND_EXPERIMENTAL_PROVIDER` always set to the engine in use, `KUBECONFIG` and every other inherited `KIND_*` variable dropped (OC-59b2), the proxy through `netproxy.ContainerForward` in the environment only (S9: a canary proxy credential is in `Invocation.Env` and never in `Invocation.Args`, `Error()`, `UserMessage()` or `LogText()`). `Open` does no I/O; `checkConfigured` (no I/O) and `checkSameEngine` (before every call: a path must be the very file the tool finds on PATH) answer `ClassEngineNotSupported`; the nodes of `List` come from `docker.ListLabeledContainers` (two engine calls, never a runner of `internal/kind`, so a test installs the engine's own `ps` and one grouped `inspect`). The texts the tool printed are a dated Go table, `internal/kind/measured_test.go` (not `.cli` fixtures, plan D53): add a text **only if it was measured**, with its section of `docs/measurements/2026-11-30-cluster-kind.md` as an anchor (`TestMeasuredTextsAreInTheMeasurement`) and the leak check (`TestMeasuredTextsLeakNothing`); `kind version` and an empty `get clusters` are documented hypotheses, not measures. `logredact.Line` keeps the host and the path of a URL and replaces its identifier by `***@`: it does not reduce a URL to scheme and host. 59b1 declared `Operations == [detect list]`, 59b2 added `delete` and 59b3b adds `create` (`[detect list create delete]`; the conformance suite `clustertest.CheckBackend` runs against `Create`, which answers the context and the input before it looks at the machine); `MaxNameLength` is 49 (`<name>-control-plane` must fit a 63-byte host name). A function of `internal/kind` that spells `delete` next to `cluster` must be in `destructiveFunctions` (G3 counterpart; it is `deleteArgv`, see the next paragraph). See `docs/architecture/clusters.md` ("The cluster tool backend") and `docs/architecture/network.md` ("Guard G6", "The nodes of a cluster").

**Tests and the cluster backend: delete (DEVDESK-970, OC-59b2, G4).** `Backend.Delete` runs, in this order and nothing else (no engine call, no `get clusters`): the ended context, `cluster.CheckKubeconfig` (the zero name and any file but `<home>/.kube/devdesk-<name>.yaml`: `ErrKubeconfigPath`, nothing created, `~/.kube` included), `preflight`, `prepareKubeDir` and `inspectDedicated`, the tool (`deleteArgv`, the one function that spells `delete cluster`, one literal `{"delete","cluster","--name",n,"--kubeconfig",k}`: `Delete`'s own body holds no literal with both words, or G3's table would key on it), then `removeDedicated`. The file layer (`kubeconfig.go`, `kubeconfig_unix.go`; `kubeconfig_other.go` answers `ClassUnknown` and never lets the tool start) judges by `Lstat`, never `Stat`: a missing `~/.kube` is created 0700 by `Mkdir` then an `fchmod` on a descriptor opened `O_DIRECTORY|O_NOFOLLOW`, never a chmod through the path (a test sets umask `0o277`), an existing one is left as it is when it is a directory of the user or a link that resolves to one, the dedicated file must be a regular file of the user with the mode exactly 0600 (`fileResidue`; a link, a directory, another mode or owner is `fileUnsafe`, a state with a nil error) or absent, and anything else is `cluster.ClassKubeconfigUnsafe` (a `~/.kube` that another uid can write in (others, or a group that is not the primary one) and a dedicated file with a second hard link are refused too, no mode is changed through a path, and `Delete` recomputes the path from `os.UserHomeDir()` and refuses another with `ErrKubeconfigPath`; value 9, `ErrKubeconfigUnsafe`, log words `kubeconfig unsafe`, sentence `cluster.KubeconfigUnsafeMessage(name)` with the name and never a path), the tool NOT started and the target intact; after an exit 0 any regular file at the dedicated path goes (the tool keeps a 28-byte file, OC-58 section 5), a link is neither followed nor removed, and an absent file is a success, as is an unknown cluster (exit 0) and a second delete; after a failure, a cancel or a deadline the file is not touched. The owner comes from the seam `ownerOf` (a test swaps it with `useOwner`: a foreign owner needs root), files are made under `t.TempDir()` as the home, and a test that needs a file written or replaced while the tool "runs" replaces the runner (`stubRunner`, `useRunner`) while the others use `fakecli` strictly. Guard G4 (`TestEveryKindInvocationCarriesItsKubeconfig`, `internal/engineguard/kind_argv_guard_test.go`) reads whole `[]string` literals of `internal/kind` and fails on an invocation (`create cluster` or `delete cluster` side by side) without exactly one `--name` and one `--kubeconfig` (separate words, a value that is no option), and anywhere on `delete clusters`, `get kubeconfig`, `export kubeconfig`, `--all`, `--retain` and the glued `--name=`/`--kubeconfig=`; `kindArgvMustSee` (`delete cluster` and, since 59b3a, `create cluster`) fails the test on a blind detector; limits: an argv built word by word, a verb or option from a variable, a constant of another file. G3's `destructiveMustSee` is a table by home. `childEnviron` drops every name that starts with the exact prefix `KIND_` (an entry with no `=` included; `KIND`, `KINDLE`, `kind_x`, `XKIND_` stay) and writes the provider once. The window between the judgement and the tool, and between the tool and the removal, is accepted and written down. See `docs/architecture/clusters.md` ("`Delete` and the dedicated kubeconfig") and `docs/architecture/network.md` ("Guard G4", "Guard G3").

**Tests and the cluster backend: the prerequisites of a creation (DEVDESK-970, OC-59b3a).** `Create` was still refused when this change landed (`Operations` stayed `[detect list delete]`, 59b3b assembled it); this change delivered the pieces and each is tested alone. (1) The ancestors: `prepareKubeDir` judges `$HOME` and every parent of `~/.kube` on the **resolved** path (`checkAncestors`, `ownedByUserOrRoot`, the `StrictModes` rule: a link, an owner that is neither root nor the user or unreadable, or a parent others can write in without the sticky bit is `ClassKubeconfigUnsafe`, reason in `LogText()` only, nothing created), for `Create` and `Delete` alike, also when `~/.kube` is a link (then its target and the parents of the target too); a group write bit counts as the user's own only for the primary group AND when `groupIsPrivate(gid)` (seam, `kubeconfig_unix.go`: the group is named like the user, so a shared `users` group is refused; `useGroupPrivacy` and `isolateGroups` in the tests), the sticky bit excusing a writable parent and never `~/.kube`; the log of a file-layer I/O error holds the errno only (`errnoOf`, never the path or the user); a test builds its chain under `t.TempDir()` (`nestedHome`), calls `requireSoundTestRoot` first (it skips when the parents of the temporary directory themselves do not pass the rule on the machine) and makes a foreign owner with `useOwnerFor(t, func(info) (uid, ok, handled))`, which answers by `info.Name()` and leaves every other file to the real reading (`useOwner` swaps all files at once); `kubeFixture` makes its home 0700 since the home is judged. (2) `inspectDedicated` has a fourth state, `fileCredentials` (private regular file, one name, larger than `residueMaxBytes` = 64: the size alone, the file is never read, OC-66 criterion 4; the emptied residue is 28 bytes): `Delete` treats it like the residue, a creation (59b3b) refuses it as a name taken. (3) `secureCreated(path)` (`kubeconfig_unix.go`; `kubeconfig_other.go` answers `ClassUnknown`) opens `O_RDONLY|O_NOFOLLOW|O_NONBLOCK`, judges the descriptor (regular, the user's, one name) and `Fchmod`s it to 0600; an absent file is `ClassUnknown`, anything else not private is `ClassKubeconfigUnsafe`, a FIFO does not block (a 2 s bound in the test); `TestTheFileLayerChangesNoModeThroughAPath` covers it. (4) `cluster.NameLimiter`, `CheckNameLimit` and `ReasonNameTooLongForProfile(limit)` (`name.go`; `Request.Validate` does not call it, `Create` will) with `(*Backend).NameLimit` (49, 40 from two control planes, workers not counted); `cluster.UserMessage` of a `*NameError` or a `*ProfileError` is its fixed `Reason`. A profile that lists nodes needs a `control-plane` (`ReasonProfileNoControlPlane`, field `nodes`). (5) `nativeConfig(req)` (`config.go`) is typed structures through yaml.v3, never a template (hostile values come back as one scalar in the same place), ports and mounts on the first control plane only, `listenAddress` always written (`127.0.0.1` by default), protocol in capitals, no `apiServerPort`, addresses unmapped (`::ffff:127.0.0.1` is `127.0.0.1`); `createArgv` (`argv.go`, one literal, `--config -`, the configuration on stdin) and `waitArg` (zero or less is `cluster.DefaultWait`, `d.String()`), and G4's `kindArgvMustSee` holds `create cluster`. (6) `netproxy.Forward.HasCredentials` is `Redactor`'s reading (`Redact(v) != v`, `http://@proxy` included) and `cluster.Checks.ProxyCredentials`, set by the caller and never by `ProfileChecks`, adds `WarnProxyCredentials` last with an empty `Field`. (7) The final sentences (`MsgEngineNotSupported`, `MsgEngineUnavailable` says the TOOL could not reach the engine, `KubeconfigUnsafeMessage` and its anonymous variant, no word "file") and the dated table `measured_create_test.go` (probe texts, `File` field). `createArgv`, `nativeConfig` and `secureCreated` had only tests as callers until 59b3b, which calls them; `golangci-lint` (also `GOOS=windows`) does not report them `unused` because it analyses the tests, never add a `//nolint`. See `docs/architecture/clusters.md` ("Name limit per profile", "`Delete` and the dedicated kubeconfig", "Profiles") and `network.md`, "Guard G4".

**Tests and the cluster backend: create (DEVDESK-970, OC-59b3b).** `Backend.Create` (`internal/kind/create.go`) runs in this order and nothing else: the ended context, `req.Validate`, `cluster.CheckNameLimit`, `checkDedicatedPath`, `preflight`, `findTool` (before any engine read), `readClusters(ctx, OpCreate)` (the read `List` makes, factored out; the engine, then `get clusters`), a listed name (by the tool or by the labels) is `ClassNameTaken` with the tool not started, the file not touched and `~/.kube` not created (**the name is read before the file is judged**: a living cluster's 0600 kubeconfig looks like a residue), `nativeConfig`, `prepareDedicated` (a residue of at most 64 bytes is removed, a larger file is `ClassNameTaken` and never removed or read, anything unsafe is `ClassKubeconfigUnsafe`), `start` of `createArgv` with the configuration on stdin (`--config -`, never `--retain`, never `--image`, nothing of the profile in argv, the proxy in the environment only), then `classifyCreate` for an exit other than 0 (nothing touched afterwards) or `secureCreated` for an exit 0, a wait that expired (exit 0 and either `WARNING: Timed out waiting for Ready` or a `✗ Waiting` step line, a `✗` on another step being no timeout) being `ClassTimeout` AFTER `secureCreated` with the cluster left (the error of `secureCreated` wins, `withTimeout` logs both through `Error.Cause()`, the redacted cause as stored, `LogText()` = `Error()` + `: ` + `Cause()`) and an exit 0 with no file `ClassUnknown`. `start` is `run` without the exit code (`run` = `start` plus a non-zero exit as `ClassUnknown`); `stderrLines` and `decisiveOf` feed both; `isPreamble` also reads `ignoring unknown value "x" for KIND_EXPERIMENTAL_PROVIDER`. `classifyCreate` (pure, `classify.go`) reads only measured markers and confirms the value asked for (the quoted name, the image **repository** through `cluster.ImageRepository`, the host port; name and port are read only up to and including the first `Command Output:` line, `toolLines`), the kubeadm class needs two lines (one alone on a cut stderr is `stderr truncated: `), the Podman network race is `ClassUnknown` with `shared network race: `, and the cause is the engine's line, never the JSON of `docker info`; `NodesMayRemain` (`Error.NodesMayRemain`, `cluster.NodesMayRemain(err)`, `cluster.NodesMayAppearWithin` = 30 s) is set for a `✗ Preparing nodes` line with no `Deleted nodes:` line and is the caller's cue to read the list again (the backend neither waits nor deletes). `steps.go` (`parseStepLine`, `stepOf`, `stepsIn`) is pure and has no production caller: `progress` is never called until OC-76a (`TestCreateNeverCallsProgress`). A test installs the engine and the tool with `install(t, shape, ...)` for the order, the argv and `Invocation.Env` (fakecli sees no stdin and writes no file), the stub runner (`useCreateStub`, `stubRunner`, `engineOnly`) for stdin and for a file written while the tool "runs", and the helper process for the cancellation (`createAgainstTheHelper`, no `delete`, no file call after the kill); the dated table holds the creation texts (`measured_create_test.go`, field `File` for the probe, `providerPreamble(shape)` for the provider lines) and `classifyEntry` replays them. `List` needed no change for the third node: the balancer is `RoleLoadBalancer`, carries the cluster label and publishes the API port. See `docs/architecture/clusters.md` ("`Create`") and `network.md` ("Guard G4", "Guard G6").

**Tests and the health of a container (DEVDESK-833, OC-35).** `docker.ParseHealth` (`internal/docker/health.go`) reads the state of a healthcheck from the `Status` text the existing `ps` returns, into `Container.Facts.Health` through `ParseStatus`: the text starts with `Up `, and its last parenthesized group (opened after a space) is exactly `healthy`, `unhealthy`, `starting` or `health: starting`; anything else is `HealthNone`, shown as `-`, never an error, and nothing of the engine's text is kept. No engine call is added and the `ps` template is unchanged. The `Health` column (`columnHealth`, optional, last of the optional columns to drop, no `Less`) and the `u` token read `Facts`, never `Status`; a test of either builds a container with `Facts.Health`, and one of the parser uses the probed wordings (`(starting)` and `(unhealthy)` are not in a versioned fixture yet, DEVDESK-949). The cell is plain text (`IconOK healthy`, `IconWarning starting`, `IconError unhealthy`, `-`). `u` is cumulative with `r p s t` (OR) and reset by `z`. See `docs/architecture/network.md`, "The health of a container", and `ui-components.md`.

**Help text and keys (DEVDESK-830, OC-32, Rule 114).** A `GetHelpContent` cites only keys that are bound to an action of the view:
`testutil.AssertHelpKeysAreBound` (`internal/ui/testutil/helpkeys.go`) reads every key the help names (binding labels with their
`(Tab)` qualifier, quoted keys, ctrl chords, `Press X`, bare key words in section bodies) and fails on one that is neither advertised
by `GetShortcuts` nor does anything when sent to the view in the state the help gives (`HelpCheck`, `HelpState`). Containers, OCI and
the viewer have one (`help_keys_test.go` of each package); a new view with a help adds its own. A key spelled `k`, `j`, `l` or `h` as
an alias of an arrow is cited only if the table acts on it (none does). The footer after `T` is `reasonTerminalNotDetected`
(`internal/ui/containers/availability.go`), never `[s]`. See `docs/architecture/app-shell.md`, "The `?` help cites only keys the view acts on".

**Tests and the cluster profiles (DEVDESK-875, OC-60a).** The `kubernetes:` section (`backend:`, `profiles:`) is `config.KubernetesConfig` (`internal/config/kubernetes.go`, one file in the G10 perimeter: no sentence in it names the cluster tool; `kind` is only the value a user writes), neutral fields only, no default, no migration, and loading never fails on it (a port that is not a number is `config.PortInvalid`, written back as 0): `Validate()` reports every problem with its field (`kubernetes.profiles[1].ports[0].host_port`), `Neutral()` keeps the valid profiles. The rules live in `internal/cluster/profile.go`: `Profile.Validate/ValidateAt/ValidateContent` refuse with a `*ProfileError` whose reason is a fixed sentence (never the written value; a listen address that is not an IP, `localhost` included, an image that reads as an option, a relative or control-character path, an API address that is not a loopback address (127.0.0.0/8 or ::1) or holds a zone) and `Request.Validate` applies them; `Profile.Warnings(Checks)` warns, never refuses (image not pinned by digest, foreign registry or repository, no image while the tool pins none, a listen address open to the network, a sensitive mount). The mount check is `docker.HostPathSensitivity` (the S4 classification of `SensitiveMounts` for one path), passed as `Checks.SensitiveMount` through `Capabilities.ProfileChecks`, because `internal/cluster` imports no `internal/docker`. `config` imports `cluster` which imports `engine`, so `internal/engine/config_test.go` is the external package `engine_test`. A test of a profile writes POSIX host paths (skip on Windows) and asserts no sentence holds the word of the tool. See `docs/architecture/configuration.md` ("`kubernetes:`") and `clusters.md` ("Profiles").

**Tests and the default profile (DEVDESK-876, OC-60b).** `cluster.DefaultProfile(caps, tool)` (`internal/cluster/default_profile.go`) is pure and returns a fresh value at each call: one `control-plane` node, `APIAddress` `127.0.0.1`, no port, no mount, the name `cluster.DefaultNameBase` (`dev`, numbered by `FirstFreeName`), and the node image `caps.NodeImages[tool.Version]` by an **exact** match: a version with no entry, or `""` even when the table has a `""` key, gets a node with no image and the OC-60a Warn applies as it is, never a guessed "nearest" digest. `Capabilities.NodeImages` (`map[string]string`, version to `repo:tag@sha256:<64 hex>`) is declared by the backend; `internal/kind` holds `0.33.0` and `0.32.0` as the values of `KIND_N_NODE` and `KIND_N1_NODE` of `tools/engine-vms/versions.env`, byte for byte (a test compares them: a bump of the tool edits both together), returned through `maps.Clone`; `DefaultImage` and `DefaultImagePinned` are unchanged. `clustertest.CheckBackend` runs `checkNodeImages` for every backend: each tested version has an entry or `DefaultImagePinned`, no key is empty or untested, no value is empty, and the default profile of each version is valid and has no Warn (a digest-pinned image of the `DefaultImage` repository); a failure says `NodeImages` or `default profile`. The profile is **never saved** (decision 8e, not in the context, not by `config.Save`): generated only when a creation asks, and the static guard `TestTheDefaultProfileIsBuiltOnlyWhereACreationIsAsked` (`internal/engineguard/cluster_guard_test.go`) fails on a `cluster.DefaultProfile` use outside `internal/cluster` and `internal/ui/clusters` (limits: a dot import and a call through another package's wrapper are not seen; tests are not scanned). `DefaultProfileLabel` is `Default profile`, no word of the tool (G10). See `docs/architecture/clusters.md` ("The default profile").

**Tests and the cluster prerequisites (DEVDESK-877, OC-61a).** "Can this machine create a cluster?" is `cluster.Prerequisites` (`internal/cluster/prerequisites.go`): `Assess(Facts)` is pure and returns ONE `Problem` in a fixed order (`ProblemBackend` quoting `kubernetes.backend` as written, `ProblemNotLinked`, `ProblemEngineNotSupported`, `ProblemPlatform` (`ReasonPlatform`, tied to the platforms of the backend by `TestThePlatformSentenceNamesThePlatformsOfTheBackend`), `ProblemToolNotFound` (`MsgToolNotFound`, which sends to the Clusters page of the documentation), `ProblemToolUnanswered`); `CheckPrerequisites(ctx, platform, b, openErr)` adds the one `b.Detect`, called only when nothing blocks before it, and returns an error only for a bare cancellation; `Blocks()` is false for a tool that did not answer and for an untested version (an Info `Notice()`, nothing greyed, D14). `CreateAvailability(p, engineDown)` is the one computation of `N` read by the header and by the handler (Rule 130; `nil` is available, the `components.EngineDown` sentence of the view comes through the parameter word for word, `ReasonCreateNotOffered` last), so a view never recomputes it. No sentence names the tool (G10); the page `docs-site/docs/reference/clusters.md` does, and `internal/cluster/docs_page_test.go` holds it (title, `mkdocs.yml` entry under `Reference`, the versions of `versions.env`, the four sentences). The router answers lazily (`internal/app/cluster_prerequisites.go`): `App.Init` detects nothing (`TestInitDoesNotDetectClusterPrerequisites`), a view sends `shared.ClusterPrerequisitesRequestMsg{Refresh}` (a detection in flight is not started a second time, except by a `Refresh`, which makes the older answer stale and lets its process end on its own), `cluster.Open` runs in `Update` (no I/O) and the platform and `Detect` run in ONE `Cmd` with a 10 s deadline that reads copies (Rule 110, `TestARequestDoesNoIOInUpdate`), the answer is `shared.State.Clusters` and `shared.ClusterPrerequisitesMsg` to every view, forgotten at a context switch and at a saved `EngineChanged` (`forgetClusterPrerequisites` also clears `clusterDetecting`) and by nothing else. A test of the router installs `clustertest.Install(t, fake)` (without it `Open` answers `ErrBackendNotLinked` and no tool is reached) and counts `Fake.DetectCalls()` (cancelled calls included, outside the journal `Calls()`); the `TestMain` of `internal/app` sets the seam `clusterPlatform` (production value `machinePlatform`, `TestClusterPlatformIsTheMachinesInProduction`) to Linux so a verdict does not depend on the machine; no `t.Parallel` (global registry and seam). Detecting writes nothing and never calls `config.Save`. The end-to-end wiring of `N` and of the engine-down sentence is the Clusters view's (OC-62a, next paragraph). See `docs/architecture/clusters.md` ("Prerequisites") and `docs/architecture/app-shell.md` ("The cluster prerequisites are detected on request").

**Tests and the Clusters view (DEVDESK-879, OC-62a).** `:clusters` / `:k8s` (`command.ViewClusters`; `:kind` is an unknown command, no spelling names the tool) is `internal/ui/clusters`, clusters level here (the nodes level is OC-62b, next paragraph; `Y` is OC-66). The view takes its backend ONLY from `shared.ClusterPrerequisitesMsg` (`State.Backend`; it never calls `cluster.Open`) and `Init` sends `ClusterPrerequisitesRequestMsg{Refresh: false}` on every entry; each answer that does not block (`Blocks()`) starts ONE read, numbered in `Update` (`startList`: `listSeq`, `listing`) and run in a `Cmd` (`listClustersCmd`: `Backend.List` under `listTimeout` = 30 s, then `os.UserHomeDir` and `cluster.ReadOrigin` per cluster; Rule 110, `Fake.ListCalls()` proves it), whose `ClustersListedMsg{Seq, Rows, Err}` is dropped when the number is not the current one; a blocking answer starts nothing, empties the table, makes the read in flight stale and clears the engine state; `ctrl+r` sends `Refresh: true` and the answer reads again; there is no polling (`TestNothingReadsTheListWhileTheViewStaysOpen`). `cluster.ReadOrigin(home, ref)` (`internal/cluster/origin.go`) is an `os.Lstat` of `~/.kube/devdesk-<ref>.yaml` and never an `Open` (OC-66 criterion 4; a FIFO test proves it): `OriginDevDesk` for a regular file, `OriginOther` for none, a link, a directory, a FIFO or a refused name (zero `Ref`: no I/O, path `""`), `OriginUnknown` (the zero value, shown `-`) for a relative home or any other error; it is a display, never a proof, and no decision of security reads it. Names (`Cluster.Name`, `Node.Name`), IDs and the tool line go through `components.Printable` in `Cell`, `Search`, the footer line and the header. A failed read: a cancellation says nothing; an `*docker.UnavailableError` in the chain (`components.EngineDown`) empties the table and is the derived state (no message, no timer) and the reason of `N`; any other failure keeps the rows, posts `cluster.UserMessage(err)` at Error, and logs `cluster.LogText(err)` (never `%v`). `status()` order: the load of an empty table, the engine, a notice at Error, the selected row (`dev — 3 of 3 nodes running`, a `RowDetail{Glyph, Lead}` with no `Text`), a notice at Info; a version not tested is posted as an Info once per detection (the identity of the `*shared.ClusterState`: a rebroadcast does not repost it); `ctrl+r` during a read is ignored (`Already reading the clusters`); the `Nodes` column is not searchable; `listClustersCmd` checks `ctx.Err()` before each `ReadOrigin` (seams `readOrigin`, `listContext`). `N` is `cluster.CreateAvailability(prereq, engineDown.Text())`, then `reasonDetecting` while the router has not answered with a backend, and, while nothing blocks, greyed with `ReasonCreateNotOffered` (OC-63a2 replaces it); `D` and `Y` say `No cluster selected` or `... is not available yet` (OC-65, OC-66): one `availability()` read by `GetShortcuts` and `handleKeyMsg`, and the code spells `keymap.New`, `keymap.Delete`, `keymap.Copy`, never `"N"`, `"D"`, `"Y"`. A test of the view builds a model with `newModel` (`FastTimers`, `HOME` isolated), answers with `answerOf(fake, prereq)` (`cluster.Assess(Facts{...})` for the verdict), runs the read with `listedBy` or builds rows by hand (`loaded`), and counts `Fake.ListCalls()`; a test of the router installs `clustertest.Install(t, fake)` and pumps the messages (`pump`). No `t.Parallel` (global registry and `HOME`). See `docs/architecture/clusters.md` ("The Clusters view") and `app-shell.md`.

**Tests and the Clusters view: the nodes level (DEVDESK-879, OC-62b).** `→` on a cluster opens its nodes (`levelNodes`, `Model.openName`, `Model.nodeTable`, a `datatable` over `nodeRow{Node}`), `←` and `esc` go back with the cursor on that cluster, and **opening and closing read nothing**: the nodes are filled from `table.Items()` (`fillNodes`), so `Fake.ListCalls()` and the `Cmd` of the key press prove it (`noReadIn`, no `ClustersListedMsg`, no `ClusterPrerequisitesRequestMsg`) and a read in flight goes on. Columns: the activity column (`observedNode`: running is `indicator.Idle`, stopped `indicator.Skipped`), `Name`, `Role` (a dim dash for `RoleOther`), `State`, then `Ports` (`127.0.0.1:41234/tcp, [::1]:80/tcp`, an invalid address left out: `80/tcp`) and `ID` (12 cells), both `Optional`, so a narrow terminal keeps the three that identify a node; the nodes open sorted by Name and `.` walks Name, Role and State only. Each level has its own filter bar and sort (`filterBar()`, a **pointer receiver**: a copy of the model would hand out a bar nobody keeps), and opening a cluster builds a fresh nodes table; the table is resized while closed (`resize` does both), so the router's guard reads it at the right width. `GetFooterHeight` takes one more line inside a cluster for the breadcrumb (`theme.RenderTrail([Clusters, <name>])`, Rule 123), the title is `Clusters`, then `theme.IconChevronRight`, then the name cut to `maxNameCells` (`TestTheTitleOfAnOpenClusterIsBounded`, `TestTheTitleLineOfAnOpenClusterFitsTheFrame`), the header is the same at both levels, and the footer line of the selected node is derived (`<node> — <role>, running`, no timer). One `availability()` carries `Open` (`No cluster selected`, `This cluster has no node`, `Already inside a cluster`), `Close` (`Already at the top level`: greyed, says nothing when pressed, as in `:jobs`), `Sort` (always available) and the same `Create`; `D` and `Y` say `Go back to the list of clusters first` inside a cluster. A new list follows the open cluster (`syncNodes`, cursor kept on its node); a cluster that is gone returns to the clusters with the Info `Cluster '<name>' is no longer listed`; a verdict that blocks or an engine that cannot be asked closes the nodes silently (`clearRows`), a failure that keeps the rows keeps them. Names of cluster, node and container ID go through `components.Printable` (cell, search, title, breadcrumb, footer). The help (`GetHelpContent`) gains `→`, `esc`, a Nodes section (Role, State, Ports, ID and the three roles) and a legend per level (`clustersLegend`, `nodesLegend`). `:jobs` titles its column `Type` (`runColumnKind` keeps its name: an identifier is not a text), its help says "type", and `internal/ui/jobsview` is in G10 (`Required`; `TestJobsViewIsInThePerimeter`; `stopRefusal` builds `"A " + string(kind)` at run time, outside the guard's sight). A test of the nodes level builds the model with `opened(t, m, name)` / `openedDev`, never calls `t.Parallel`, and asserts the cells without the activity column (`nodeCellsByName`). See `docs/architecture/clusters.md` ("The Clusters view") and `app-shell.md` ("The activity-column guard", `:jobs`).

**Tests and the cluster creation machinery (DEVDESK-880, OC-63a1, G11a).** A cluster is created by ONE call, `Backend.Create` in `runCreationCmd` (`internal/ui/clusters/create_run.go`), on a `confirmedCreation{backend, name, profile}` whose type is unexported (the Create button of the form, OC-63a2, will be the one non-test constructor, guard G11b): guard G11a (`TestAClusterIsCreatedFromOneCallSite`, `internal/engineguard/cluster_create_guard_test.go`) fails on any non-test `X.Create(a, b, c)` with three arguments outside four permanent exceptions (`runCreationCmd`, two functions of `clustertest/conformance.go`, go-github's `CreateRepository`); no MCP tool creates a cluster. The chain: `startCreation` (Update, no I/O: queued `jobs.KindProvision` run `cluster:<name>`, `jobs.StartCancellable`, a queue context a `K` of `:jobs` can cancel) then `waitForLaneCmd` (`operations.Acquire`, the process-wide `cluster.Lane`, FIFO, `release` acts once) then `ClusterCreateStartedMsg` (a `jobs.Reporter`, running, a `jobs.Continuer` and a `jobs.Abandoner`: `routeWork` runs `Next()` whatever view is alive but only when `Apply` moved the run, else it calls `Abandon()`, which gives the lane back and creates nothing, so a view destroyed by a context switch never keeps the lane and a run cancelled from `:jobs` never creates; `startCreation` refuses a name already queued or running (`inFlight` + `beingCreated`, Warn `Cluster 'dev' is already being created`); `ClusterCreatedMsg.Context` is the router's context, and a view of another context shows and reads nothing) then `runCreationCmd` (`defer release()` in the same goroutine as `Create`; a panic is recovered into a `ClassUnknown` failure; the dedicated path comes from `userHomeDir` + `cluster.KubeconfigPath`; `createContext()` is independent of the queue's, `createTimeout` 15 min, so cancelling a started run cuts nothing; no progress callback) then `ClusterCreatedMsg{Name, Err}` (done, skipped for a cancellation, failed with `cluster.UserMessage(err)`); both messages have one `case` of `App.update` calling `routeWork(command.ViewClusters, msg)` (a test reads the router's sources: the router cannot build a `ClusterCreateStartedMsg`) and a creation is never abandoned (`abandonBatches` stays `lifecycle` only). The view keeps the copy of `jobs.ChangedMsg` (`runs`, `failures`, `jobsContext`), gives each row its activity (`refreshActivity`, `ClusterRow.activity`, target `Cluster.Ref.JobTarget()`), says `Creating cluster 'dev' — 1m12s` (`creationLine`, `Item.RunningSince` of the registry's clock, `theme.CompactDuration`) or `Waiting to create cluster 'dev' — another cluster operation runs first` after the Error notice and before the selected row, never invents a row, and answers a creation with an Info `Cluster 'dev' is ready` (cursor onto it once, `selectAfterList`) or the Error `Failed to provision cluster 'dev' — <fixed sentence>` (cause in the log through `cluster.LogText`), reading the list again and, for `cluster.NodesMayRemain` or a deadline, 30 s later (`relistAfter`, `clustersRelistMsg`, a `Cmd` on its own `time.NewTimer`: the activity guard bans `tea.Tick` in this package); `routeFooterClear` also reaches `:clusters` off screen; a name is taken whatever the context (`beingCreated`). `secretenv.DefaultPatterns` gained `PROXY` (a node created behind an authenticated proxy carries its credentials; `NO_PROXY` is masked too; the viewer's help names it); `:jobs` titles nothing new but its `Type` column is 9 cells and its help lists every `jobs.Kinds()`. A test builds the value the form will build with `confirmedFor(t, backend, name, profile)` in a `_test.go` (`create_helpers_test.go`), swaps the seams with `useLane`, `useCreateContext`, `useHome`, `useNow`, `useRelistAfter`, holds a creation with `clustertest.Fake.HoldCreate` and reads `CreateCalls()` and `Requests()`; no `t.Parallel` (global lane, seams, registry). See `docs/architecture/clusters.md` ("Creating a cluster: the machinery"), `app-shell.md` and `network.md` ("Guard G11a").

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
