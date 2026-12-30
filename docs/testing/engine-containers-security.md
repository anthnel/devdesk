# Tests and guards: Engine, containers, scanners and secrets

Moved verbatim from `.claude/CLAUDE.md` (its "Testing" section) so that the file loaded in every session stays small. Covers the test guards on the engine (G1 to G9, fakecli, fixtures, contracts), destructive actions, launches, mounts, Compose, `:containers` and `:oci` actions, scan caches, scanner containers and the proxy, the host secret store, real signals, the canary. Read it when you touch what it covers, and update it in the same commit as the code.

## Contents

- Nexus tests replay recorded fixtures (DEVDESK-511, DEVDESK-580).
- Scanner containers and the proxy (DEVDESK-583, D164).
- Tests and the host secret store (DEVDESK-610).
- Tests and real signals (DEVDESK-708, DEVDESK-711).
- Tests and the fake CLI (OC-02, DEVDESK-797).
- Tests and the real engine (DEVDESK-798, OC-03a; DEVDESK-799, OC-03b).
- Tests and a view's Cmds on goroutines (DEVDESK-1018).
- Tests and engine launches (DEVDESK-802, OC-05, G2).
- Tests and destructive verbs (DEVDESK-803, OC-06, G3).
- Tests and what is destroyed (DEVDESK-820, OC-22, S2/C2).
- Tests and interpreters (DEVDESK-816, OC-18, I1).
- Tests and image pulls (DEVDESK-808, OC-10, G8).
- Tests and launch environment values (DEVDESK-812, OC-14, S9).
- Tests and a refused launch (DEVDESK-824, OC-26, criterion 3).
- Tests and the canary (DEVDESK-821, OC-23, S8).
- Tests and compose (DEVDESK-865, OC-50, S7/G9).
- Tests and sensitive mounts (DEVDESK-818, OC-20, S4).
- Tests and privileged launch options (DEVDESK-819, OC-21, S4).
- Tests and an unavailable engine (DEVDESK-822, OC-24).
- Tests and a scan that names an image replaced behind its tag (DEVDESK-975; D240).
- Tests and who uses what (DEVDESK-823, OC-25).
- Tests and `K` (DEVDESK-827, OC-29; DEVDESK-952).
- Tests and the success line (DEVDESK-832, OC-34).
- Tests and the greyed keys of Containers (DEVDESK-829, OC-31).
- Tests and engine contracts (DEVDESK-806, OC-09a1).
- Tests and recorded CLI exchanges (DEVDESK-805, OC-08a).
- Guards on recorded fixtures (DEVDESK-942, OC-08b).
- Tests and `K` on a Compose project (DEVDESK-868, OC-53).
- Tests and `D` on a Compose project (DEVDESK-869, OC-54).
- Tests and the marked selection (DEVDESK-870, OC-55).
- Tests and the health of a container (DEVDESK-833, OC-35).
- Help text and keys (DEVDESK-830, OC-32, Rule 114).
- Tests and the Remediation diff (DEVDESK-1045).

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

**Tests and a view's Cmds on goroutines (DEVDESK-1018).** A test that runs a view's Cmds on goroutines waits for all of them
before it returns (`collect` in `internal/ui/oci_resources`, guarded by `TestCollectWaitsForEveryCmd`): a Cmd still running
after the test resolves `docker` on the `PATH` its cleanup restored, and the guard above panics and ends the binary. Shorten
a tick it starts with `testutil.FastTimers` rather than abandon it. `internal/ui/dashboard`'s `collect` waits the same way since
DEVDESK-1095 (its own `TestCollectWaitsForEveryCmd`): `isolateFocusTest` shortens the three clocks, the slow one through
`defaultRefreshInterval`, a var, and `focusModel` configures no slow clock so that var applies.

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

**Tests and sensitive mounts (DEVDESK-818, OC-20, S4).** `docker.SensitiveMounts(opts)` (`internal/docker/launch_mounts.go`) is a reader that flags a bind mount equal to, under or an ancestor of `/etc`, `$HOME` (itself), `~/.ssh`, `~/.devdesk` or an engine socket (Docker, Podman and containerd at their usual places, `$XDG_RUNTIME_DIR`, the `unix://` path of `DOCKER_HOST`/`CONTAINER_HOST`, any socket file), or equal to `/` or under `/proc` (root, which also asks for the named engine-socket choice), a `type=glob` expanded, and one it cannot read (`unverified`), on `Volumes` (`-v`) and the new `Mounts` (`--mount VALUE`, emitted after the `-v` pairs), after expansion of `~`, resolution of links (a `..` after a link is read both ways, link first and path cleaned first) and normalization, `--mount` keys and `type` in any case (`glob` and `volume-opt=device=` included); one fixed reason per category. On Windows (`hostGOOS`, OC-87g, DEVDESK-986) the pure rules of `launch_mounts_windows_rules.go` apply (drive paths compared without case, as written and as resolved by the `resolveWindowsPath` seam, the sensitive places resolved too; the profile and the system directory are read from the system (`profileDirectory`, `windowsDirectory`), and when either is unknown every drive path not otherwise placed is `unverified`; named pipes and the engine's POSIX paths are engine sockets, a path it cannot place or resolve is `unverified`, never safe; `type=npipe` is a bind), tested on Linux with the seams and never run on a Windows machine; `HostPathSensitivity` follows them and a profile host path is a drive path there (`profileGOOS`, `ReasonHostPathNotLocal`). The launcher does not call it: the launch form does, at the submit, and opens a `ChoiceModal` over the form (Cancel by default, `Mount anyway`, or `Mount the engine socket` with an Error footer derived on every render when a socket is among the mounts; no letter answers). The Volumes field takes `--mount` values (a `type=` token starts one and runs on over `key=value`, `readonly` and `ro`; `splitVolumeField`). A test of a mount sets `HOME`, `XDG_RUNTIME_DIR`, `DOCKER_HOST`, `CONTAINER_HOST` and the working directory itself (`newMountEnv`, `isolateMountHost`). See `docs/architecture/network.md`, "A launch asks before it mounts something sensitive of the host".

**Tests and privileged launch options (DEVDESK-819, OC-21, S4).** No input produces `--privileged`, `--pid=host` or `--cap-add=SYS_ADMIN`: `buildLaunchArgs` emits a closed list of flags, and `LaunchContainer` / `BuildLaunchCmd` return `docker.ErrInvalidLaunchOption` (never holding the value) and build nothing when `Image`, `Name`, `Entrypoint`, `User`, `Network` or an entry of `Ports`, `Volumes` or `Mounts` starts with `-` (`Env` values stay free: they travel in the environment). `docker.SharesHostNetwork` (`host`, trimmed, any case) is read by the launch form, not the launcher: the host network goes behind the same modal as the sensitive mounts (`holdForConfirmation`, one modal for every reason, Cancel by default, title `Host network`, action `Use the host network`, `Mount and use the host network` with mounts), the footer warns at level Warning while the Network field holds it and the preview shows the line in `theme.ColorFooterWarn`. The form underlines a Name, Entrypoint, User, Volumes or Additional ports value that starts with a dash (Rule 140, `<Label> cannot start with a dash`, the first on screen in the footer); Network and Image say it in the footer alone. A test of a launch uses a value that does not start with a dash and a network other than `host`, or answers the modal. `container:<id>` and `none` are not classified; `VerifyEntrypoint` is DEVDESK-947. See `docs/architecture/network.md`, "A launch refuses what reads as a flag and asks before the host network".

**Tests and an unavailable engine (DEVDESK-822, OC-24).** A read that cannot ask the engine returns `*docker.UnavailableError` (`ErrEngineNotFound`, `ErrEngineUnreachable`, `ErrEnginePermissionDenied`, `Reason`, `Engine`, `Label`), and `UserMessage()` is one fixed sentence per class and engine, never a fragment of the engine's text (`docker.UnavailableMessage(err)`). `docker.ClassifyUnavailable` reads only `Stderr` of an `*exec.ExitError` and `Output` of an `*engineError` (never DevDesk's label, never an error built from text), on at most three lines, anchored at their start, permission before unreachable; its markers come from the probes of `docs/measurements/2026-11-28-engine-unavailable.md` and are narrow on purpose (an unknown text keeps `... — check logs`), unlike `notReachableMarkers` of the removal, which is wide the other way. A test of a class uses the probed text of `unavailable_probe_test.go` (a dated table, not versioned fixtures; add a probe there, never a guessed text), `stubStrict` with an `*exec.ExitError{Stderr: ...}` in `internal/docker`, and for a binary that is absent `fakecli.Install` with only the OTHER engine (or the stub's `missing`): never a real engine (G1). `Error()` holds no word of the engine: the cause (one line, URLs reduced to scheme and host, control and bidi characters dropped, 200 bytes) is `LogText()` / `docker.LogText(err)`, and an MCP client gets the sentence (`agentFacingError`, `imagesRefusal`). `internal/mcp` has a `TestMain` for `fakecli` since this change. The Podman sentences and the Podman classes are proposed and to be validated (plan Q2). `engine.Unresolved(preference)` keeps the configured engine current when `Resolve` fails. The views say it through `components.EngineDown` (`docs/architecture/ui-components.md`): `Observe(err)` holds the sentence of an `*UnavailableError` found in the chain (anything else is ignored and keeps the generic `... — check logs`), `Status()` is `{Text, LevelError}` with no timer, `Clear()` on the first list that succeeds. `:containers` has one, `:oci` one per tab (`imagesDown`, `networksDown`, `volumesDown`, only the active tab's is shown); a classified failed list empties the table (Rule 139) and sets **no** footer message, `status()` returns the load of an empty table first and the state after it (a `ctrl+r` shows the dot, then the state; `WantsBlink` is false while the state is shown), and a `Removal` bilan set before survives (`ClearUnlessRemoval`). A view that shows these errors logs `docker.LogText(err)`, never `%v`. The viewer reads `UserMessage()` through `errors.As` and imports no `docker` (`TestTheViewerDoesNotImportDocker`). A test of a view installs `fakecli` with the probed stderr (`engine_down_probes_test.go` of the view), or only the other engine for an absent binary; a test that feeds a router the list of a view with no engine on `PATH` skips that list message (`feedWithoutTheList`), since an engine that cannot be asked now empties the table. See `docs/architecture/network.md`, "Engine unavailability".

**Tests and a scan that names an image replaced behind its tag (DEVDESK-975; D240).** A scan entry of an image is read by the ID of the image, never by its name alone: `cache.ImageStale(name, entry, docker.ImageIndex, known)` (`internal/cache/stale.go`, pure; `ImageGone` plus "the name now designates another image than the one the entry records", `docker.SameImageID` so a full `sha256:` ID, the short ID of `image ls` and Podman's unprefixed form agree) is the one reader of the `:sec` inventory (`loadInventoryCmd`), the dashboard posture (`readPosture`) and MCP `scan_inventory` and `scan_result`; `cache.LookupImageScan` and `ImageScanEntry.Describes` (`image_match.go`) are the reader for a listed image (the Images tab `lookupScan`, the registry browser `browserScanCache`, MCP `images_list.scanned`). It **hides, never deletes**: the entry and its result file stay (`TestTheInventoryHidesAStaleScanAndDeletesNothing`, `TestTheMCPServerHidesAStaleScanAndDeletesNothing` compare the bytes), and `known == false` hides nothing (`TestImageStaleKeepsEverythingWhenTheImagesCannotBeListed`, never `0 CRITICAL`). `docker.ImageNames` (a var, the seam) returns a `docker.ImageIndex` (`map[string][]string`, tag, `<none>` or short ID to the IDs it names) from the same `image ls`; a test that replaces it uses that type (`stubImages` in `internal/mcp`, and every `scan_result` test of that package must stub it: its `TestMain` is `fakecli.Main`, a real `docker` on PATH trips G1). An entry with no ID cannot be told at read time, so `G` marks it: `updateImageCmd` calls the seam `claimScanImageID` (`cache.ImageScanCache.ClaimImageID(key, id)`: only an entry with no ID, never an overwrite, nothing for a missing key or a string `docker.IsImageID` refuses; `TestClaimImageIDStampsOnlyAnEntryWithoutAnID`) after a pull that changed the image and before the removal, `RegistryPullCompleteMsg.Stamped` carries the ID and `applyStamp` mirrors it in `Update` (Rule 110); no mark on a failed or refused pull, an image in use or an unchanged one (`TestAnUnchangedPullMarksNothing`), and a failed mark is logged and fails nothing; `TestANewBuildMarksTheScanOfTheReplacedImageThatHadNoID`, `TestAfterARestartTheMarkedScanStaysHidden` (disk, a new model and `loadInventoryCmd` on the same HOME), `TestAnEntryClaimedByAnUpdateIsHiddenAfterARestart` (`internal/ui/security`). The rescan of `:sec` records the ID (seam `imageIDOf`, neutralised by the `TestMain` of `internal/ui/security`, G1; read before the scan, never replaces a recorded ID with none): `TestARescanFromTheInventoryRecordsTheIDOfTheImage`, `TestARescanNeverReplacesARecordedIDWithNone`. `enter` on an Images row with no scan follows `S`, guard included, and never sends `ScanDetailsRequestMsg` for the name (the user's decision): `TestEnterNeverOpensTheScanOfTheImageATagNamedBefore`. MCP: `TestImagesListSaysUnscannedForAnImageWhoseTagMovedSinceItsScan`, `TestScanResultRefusesTheScanOfAnImageTheNameNoLongerNames`; the dashboard: `TestThePostureDoesNotCountTheScanOfAnImageTheNameNoLongerNames`. Containers and `ws` are unchanged (they joined by ID). Limits: an entry with no ID whose tag moved outside DevDesk is undetectable; a `:sec` view already loaded reconciles at its next load; the key `<none>` is shared (the last scan wins); orphan result files are never deleted; a valid scan can be hidden out of caution (the registry browser's remote scan, marked at `G`; a tag that moves during a `:sec` rescan); a concurrent write of the index can overwrite a mark; `enter` on a never-scanned row starts a scan, which departs from the letter of Rule 126 (a separate story). See `docs/architecture/scanning.md` ("The security inventory", "Scan Cache"), `network.md` (§3.88), `mcp.md` and `docs/backlog.md` D240.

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
Their fixtures are versioned since OC-09b2 (50 files, thirteen scenarios, docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11, the last scenario Docker only; `minVersionedFixtures = 50`,
`RequireFixtures = true`): the verify mode compares. Recording adds `Redaction.Anonymous` (`c.anonymous(n)`: the endpoint ids of docker's refusals, replaced in
order of appearance, a word beyond n still refused), `FixedTimestamps`/`FixedDurations` (`c.normalize(...)`: fixed values in a recording only, `ps-health` and `volumes/ls`) and the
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
`enginefixture` (guard E1, `TestOnlyTestsImportEngineFixture`). **Real fixtures are versioned since OC-09b2** (`fixtures/<campaign>/`, 50 files): the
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
`network.md`, then records again; `minVersionedFixtures` is 50 (OC-09b2, OC-86c, OC-87h) and never goes down. `TestNoPendingFixtureIsVersioned`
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

**Tests and the health of a container (DEVDESK-833, OC-35).** `docker.ParseHealth` (`internal/docker/health.go`) reads the state of a healthcheck from the `Status` text the existing `ps` returns, into `Container.Facts.Health` through `ParseStatus`: the text starts with `Up `, and its last parenthesized group (opened after a space) is exactly `healthy`, `unhealthy`, `starting` or `health: starting`; anything else is `HealthNone`, shown as `-`, never an error, and nothing of the engine's text is kept. No engine call is added and the `ps` template is unchanged. The `Health` column (`columnHealth`, optional, last of the optional columns to drop, no `Less`) and the `u` token read `Facts`, never `Status`; a test of either builds a container with `Facts.Health`, and one of the parser uses the probed wordings (`(starting)` and `(unhealthy)` are not in a versioned fixture yet, DEVDESK-949). The cell is plain text (`IconOK healthy`, `IconWarning starting`, `IconError unhealthy`, `-`). `u` is cumulative with `r p s t` (OR) and reset by `z`. See `docs/architecture/network.md`, "The health of a container", and `ui-components.md`.

**Help text and keys (DEVDESK-830, OC-32, Rule 114).** A `GetHelpContent` cites only keys that are bound to an action of the view:
`testutil.AssertHelpKeysAreBound` (`internal/ui/testutil/helpkeys.go`) reads every key the help names (binding labels with their
`(Tab)` qualifier, quoted keys, ctrl chords, `Press X`, bare key words in section bodies) and fails on one that is neither advertised
by `GetShortcuts` nor does anything when sent to the view in the state the help gives (`HelpCheck`, `HelpState`). Containers, OCI and
the viewer have one (`help_keys_test.go` of each package); a new view with a help adds its own. A key spelled `k`, `j`, `l` or `h` as
an alias of an arrow is cited only if the table acts on it (none does). The footer after `T` is `reasonTerminalNotDetected`
(`internal/ui/containers/availability.go`), never `[s]`. See `docs/architecture/app-shell.md`, "The `?` help cites only keys the view acts on".

**Tests and the Remediation diff (DEVDESK-1045).** `remediation_diff_test.go` (`internal/ui/security`) drives the source and a real viewer. No-git: a repository armed with sentinels (`core.fsmonitor`, a textconv, a `post-checkout` hook) and, as the whole `PATH`, a `fakecli` `git` with an empty scenario (skipped on Windows, for the sentinels); its journal and the sentinels must stay empty. Lower `remediationDiffCaps` (`lowerRemediationCaps`) instead of filling them; `TestRemediationDiffCapsAreTheGitViewCaps` imports `gitread` from the test only. The guard `TestTheRemediationDiffIsTheViewersDiff` walks every non-test file of `internal/ui/security` for a second diff engine (and refuses `os/exec`, `internal/git`, `teaexec` in `remediation_diff.go`); `TestTheRemediationDiffGuardSeesWhatItForbids` plants one source per rule. `internal/app/remediation_diff_routing_test.go` holds the round trip: `enter`, `ctrl+r`, `ctrl+o` writes nothing, `esc` gives the tab back byte for byte. `internal/patch`: `FuzzUnifiedAppliesBack` (the hunks applied to the file give `Rewrite`'s result), `TestDiffOutputIsUnchanged`.
