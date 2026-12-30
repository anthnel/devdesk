# Security scanning, the inventory, and the scan cache

> DevDesk architecture notes. Referenced from `.claude/CLAUDE.md`;
> read this file when working on the code it describes.

## Security Scanning

**Categories and tools are declared once (§3.86).** `internal/scan/toolbox.go`
holds two tables: the tools (`Tool` — name, binary, default image, version
arguments) and the categories (`ToolCategory` — which tools serve each one, on
which targets, and which tool another only renders for). `scan.categories.<id>`
turns a category on and ticks its tools; `scan.Uses` answers "does this tool
run for this category", `scan.Required` "which tools does this context need",
and every stage gate, `missingToolErrors` and `Report.Missing` read those — no
copy of the category → tool link is written anywhere else. `config` declares the
identifiers and the default ticks because it cannot import `scan`;
`TestTheTablesAndTheConfigurationAgree` keeps the two in step.

**Where a scanner runs from is configured, not guessed.** Each
`scan.tools.<tool>.source` takes `auto | binary | image`:

| Value | Resolution |
|---|---|
| `auto` (default) | the binary when there is one, the Docker image otherwise |
| `binary` | `tools.<tool>.binary` when set, else the name on `PATH` — **fails rather than falling back to Docker** |
| `image` | `tools.<tool>.image`, even when a binary is installed |

`scan.Detect(cfg.Scan.Tools)` resolves every tool of the table into a `Report`
(`map[ToolID]ToolStatus`, plus the engine and its socket); `Scanner.spec(id)`
hands a `ToolSpec` to the command builders — where detection found the tool
(source, binary, image), plus what the context adds: `Args`, and for Trivy its
rules file `Config`.

**A tool's extra arguments go after its subcommand**, before DevDesk's own
flags and the target (`afterSubcommand`) — kubeconform, which has none, gets
them first: Go's `flag` package stops at the first positional argument, so a
flag after the files would be read as a file. The flags DevDesk sets itself are
`Tool.ReservedArgs`, refused by name in the configuration view (`CheckArgs`).
**Trivy's `trivy.yaml`** is passed as `--config` right after the subcommand and,
from an image, mounted at `/trivy.yaml` like gitleaks' and plumber's files; the
`--format json` DevDesk adds later wins over a `format:` in the file, since
Trivy lets the command line override it. `checkRulesFile` refuses an
unreadable one before anything starts (§3.50: `docker run -v` would create a
directory in its place). The command shown is built by the same builder, so
it carries the arguments too (D19). `ToolSpec` replaced the
`(source ToolSource, image string)` pair those builders used to take — the pair
had nowhere to carry a configured path, which is why `trivy_path` sat unread
for so long (D27). Do not add a positional `binary` parameter back; put it on
the spec.

The loud failure on `binary` is deliberate: falling back to Docker is what made
the unread path invisible, because scans kept working with something other than
what was asked for.

`internal/scan/` orchestrates Trivy + Gitleaks:
- `scanner.go` — runs both tools concurrently, streams progress via `ProgressUpdate` channel
- `trivy.go` — CVE, secret, license, misconfiguration detection
- `gitleaks.go` — secrets detection with custom config support
- `category.go` — **where a finding goes: one rule, for everyone**

**Secret scanning uses both tools, and they are not redundant.** Gitleaks reads
a repository's working tree and git history; Trivy reads the target's content.
Only Trivy's half applies to an image — Gitleaks cannot scan one — which is why
an image scan had no secret stage at all before. Both are ticked
under `scan.categories.secret` and feed the one Secrets tab; the Source column names the
tool.

Two consequences worth keeping:

- The vulnerability stage passes `--scanners vuln` **explicitly for images**.
  Trivy's default there is `vuln,secret`, so that stage was running a secret
  scan whose output nothing read — and would now report each secret twice.
- `X` (exclude — add to `.gitleaksignore`) is offered for **Gitleaks findings only**. That
  file is matched on a Gitleaks fingerprint, which a Trivy secret does not have;
  `AddToGitleaksIgnore` would fabricate one and report success for a line
  nothing will ever match.

**Every Trivy process this application starts is serialized, through a
package-level semaphore in `runTrivy` (`trivy.go`).** `Scanner.Scan` runs its
vuln, misconfig and both secret stages concurrently for one target, and a
batch scan runs several targets concurrently on top of that (`batchScanCmd`,
`internal/ui/oci_resources/commands.go`) — so a single scan of one image can
already start three Trivy processes at once, and a batch multiplies that by
its worker count. Trivy's local cache — the vulnerability database and the fs
cache, both BoltDB — allows only one writer; two of those processes racing for
it do not queue behind each other, the loser fails outright with `unable to
acquire cache or database lock ... timeout`. The semaphore turns the race into
a queue instead, and the wait respects the scan's own context, so `K` in
`:jobs` still cancels a run that has not even reached its process yet. Gitleaks
and plumber do not share this cache and are not serialized by it.

**A gitleaks exit code says nothing on its own; the report is what separates a
result from a failure** (§3.50, D56). Measured on v8.30.1: a clean repository
exits **0** and writes `[]`, secrets found exit 1 **with** the report, and any
fatal — a `--config` that is missing, or one that will not parse — exits 1 with
**nothing** on stdout. `RunGitleaks` used to read that last case as a clean
repository, on a comment describing behaviour gitleaks does not have, so a scan
that read not one byte came back with `SecretsScanned` true and a green icon in
`ws`. Do not reintroduce a tolerance keyed on the exit code alone: the failure
carries gitleaks' own diagnostic, which is the only thing that can say which
fatal it was.

**A configured rules file is mounted, and the flag names the mount.**
`gitleaksConfigMount = "/gitleaks.toml"` sits at the container root because that
is the one place nothing else can be — the target is at `containerScanPath`, so
no file of the repository lands beside it. `scan.tools.gitleaks.config` is also made
**absolute at load** (`config.ExpandPaths`): a relative path means DevDesk's
working directory in binary mode and the container's in Docker mode, and with
the file mounted those two readings would name different files.
`checkGitleaksConfig` refuses an unreadable one before anything starts — not as
a second guard against a bad configuration, but because `docker run -v` on a
host path that does not exist **creates a directory** there rather than failing
(measured on Docker Desktop 29.7.2). `scan.tools.plumber.config` (§3.42) is the same
setting for another tool and copies all four points.

**The CI score — plumber, and only this context's forge** (§3.42). `plumber`
grades a repository's CI configuration: a letter A–E, points out of 100, and the
issues that explain them. Five rules hold it together, each measured on 0.4.40
and 0.4.42 rather than read out of the documentation, which this section was
twice wrong from:

- **A context targets one forge, so it grades that forge's repositories and no
  others.** A repository of another host is not scanned anonymously — it is not
  scannable, and the cell is empty. That is §3.17's rule (`git.SameHost`, which
  moved out of `internal/ui/workspaces` so a domain package could ask it too),
  and `LoadForgeToken` is called only once the host has matched, so a foreign
  repository never reaches the secret store.
- **It is resolved per target, never per batch.** One batch holds repositories
  with different remotes and different branches; `Scanner.ciOptions` reads *this*
  repository's own remote. `OptionsFromConfig` therefore takes the whole
  `*config.Config`, because which forge a context targets is not a scan setting.
- **`--provider` is declared from the configuration, never sniffed.** And a
  GitHub context never passes `--gitlab-url`: that flag is part of how plumber
  decides to take the GitLab path at all.
- **The exit code says which of three things happened**, and the report is not
  consulted to guess: `0`/`1` a grade, `3` a **withheld** score, `2` a failure.
  Only `2` fails the stage.
- **The letter of a withheld run is never quoted.** plumber writes one anyway,
  and it flatters: on the two committed fixtures the degraded run reads **B/79**
  where the complete run reads **E/30**, because a control that did not run found
  nothing. `Result.CIVerdict()` is the one place that decides, on
  `SecretVerdict()`'s model — nil when nobody graded, and a withheld run counts
  as nobody.

**The two screens.** `ws` gains a `CI` column — title `CI`, four cells, the
letter alone — and the results view a fifth tab, `CI (n)`, carrying the issue
count like its four neighbours. Four rules, and three of them are about the
absences:

- **The column exists only when `scan.categories.ci` is on.** Off by default,
  it would otherwise be four cells of nothing on every row for the life of the
  view. It does **not** declare `Optional`: its states already include two
  absences that differ, and a column that vanished on a narrow terminal would add
  a third that looks like them.
- **A dash is "not yet", an empty cell is "never, not from here".** A repository
  whose remote is not this context's forge cannot be graded, so it shows nothing;
  one nobody has scanned shows `-`. `theme.CIScoreVerdict` is the one place that
  decides, from the **state** and never from the rendered string — which is what
  `ws` did for secrets and had to undo.
- **A directory shows nothing.** Counts add up across nested repositories;
  letters do not — the worst of three grades is the grade of nothing.
- **The grade has no line of its own, and the five tabs are the same height.**
  It had one above the table on the CI tab, which cost that tab two of its rows
  on every open to state a letter the `:sec` inventory now carries per target,
  in its own `CI` column. One tab showing fewer findings than its four
  neighbours — and a layout that jumped on every switch onto it — was not worth
  a value already on the previous screen.

**The `:sec` inventory carries the same column**, under the same four rules: on
only when the setting is, never `Optional`, never sorted, and the three absences
told apart by the state. An image is never gradeable — it has no pipeline — so
its zero value is already the truth, while a repository needs its remote, which
is a `git remote get-url` per row at load. That call is what `ciForgeURL`
suppresses when the column is off: a column nobody is showing must not pay for
it.

**A grade is coloured on all five letters, in bold** — A and B green
(`ColorOK`), then the severity colours for C, D and E. `CIScoreStyle` builds its
own style rather than borrowing `SeverityTextStyle`: the colours are the
application's vocabulary, the weight is not, and `SeverityTextStyle` sets `Bold`
on CRITICAL and HIGH alone — so a borrowed C would render lighter than a D for a
reason belonging to a CVE table, and fixing that there would embolden every
MEDIUM finding in the application. Colouring the nominal grades is the documented
exception to Rule 122's colour discipline, and it earns it: this column's three
absences are all dim, so uncoloured is already taken. A letter the tool may add
later gets the weight and no colour — the nominal green is a claim, and claiming
it for an unknown grade would be a guess.

**`plumber analyze` takes no path argument: it works on the current directory.**
So `toolCmd` carries a `Dir` and the binary path sets it to the repository; the
container gets the same thing through `-w`. Without it the tool ran wherever
DevDesk had been launched from and answered
*--project is required (could not auto-detect from git remote)* — a failure
about a repository nobody had asked it to look at. Trivy and Gitleaks take their
target in argv and set nothing there.

**A stage that fails goes to the log, not to the screen** (Rule 128). The
results view rendered a warnings panel that replaced the whole table whenever
`Result.Errors` was non-empty, so a plumber failure took every CVE and every
secret down with it; folding it to a banner above the table only moved the
problem to all five tabs at once. There is no panel any more — the table is what
the results state shows, always — and the footer carries a **status** naming the
failed stages and saying to check the logs. A status rather than a message
because it is a state of the result: a message expires after three seconds, and
the user would be left with a result that looks complete.

`internal/scan.recordStageError` is what makes that honest. Every stage used to
append to `Result.Errors` and log **nothing**, so the only copy of the reason was
on screen, in the panel that hid the findings. It now logs at the point it
records, at all six sites.

Two smaller things it needed: `toolCmd` gained an `Env` so the token reaches
plumber through the environment rather than argv, which is readable from the
process list (a containerised plumber used to get `-e GH_TOKEN=<value>` in argv
anyway; since DEVDESK-945 argv holds `-e GH_TOKEN` and the value is in
`containerRun.Env`, see "The plumber token" under the proxy section); and the security view gained the secret store, because a rescan
from `:sec` must grade what the same rescan from `ws` grades.

`--score` is not optional: an issue carries no severity of its own, it lives in
`plumberScore.codeLosses[]` indexed by `code`, so without it every finding would
be UNKNOWN. `--print=false` is what keeps stdout parseable. The JSON leaves by
two routes and the asymmetry is measured: `--output /dev/stdout` works in a
container and writes **nothing** from a native Windows binary, which therefore
writes to a temp file. A containerised plumber also needs `safe.directory`
through the environment, or git refuses the mount as dubious ownership (the image
runs as uid 65532) and plumber answers *not in a git repository*; `--provider`
alone does not lift it.

### Kubernetes manifests — kubeconform (§3.80)

Trivy's misconfiguration stage already lints Kubernetes manifests and Helm
charts for security (`KSV-*`), and the finding says so through `IaCType`.
What it does not answer is whether the API server would **accept** the
manifest at all — a wrong type, a missing required field, an unknown field,
an `apiVersion` the cluster's release no longer serves. That is kubeconform's
job: a tool of the Misconfiguration category, ticked in
`scan.categories.misconfig`, resolved like every other tool
(`scan.tools.kubeconform`, image `ghcr.io/yannh/kubeconform`).
kube-linter was weighed and left out: it overlaps Trivy on security and reports
no line, so it could feed neither the table's jump-to-line nor a fix.

- **Which files.** `k8s.Discover` (`internal/k8s`) lists them **by content**
  — a document with an `apiVersion` and a `kind` — and kubeconform is handed
  those files by name, never the directory: on a directory it reports
  "missing 'kind' key" on every CI file and Helm values file. Hidden
  directories, `node_modules` and `vendor` are skipped. A repository with no
  manifest runs nothing — kubeconform with no file argument reads stdin and
  would wait there.
- **A folder or a file whose name starts with `-` is kept, and every chart
  and overlay folder is passed as `./<folder>`** (DEVDESK-763). The names come
  from the scanned repository, so `--load-restrictor=LoadRestrictionsNone/kustomization.yaml`
  or `-x/Chart.yaml` must not become an option. Discovery keeps them (only
  `.`-hidden directories, `node_modules` and `vendor` are skipped;
  `TestDiscoverKeepsAFolderWhoseNameStartsWithADash`), dropping one would leave
  a chart unvalidated without a word. A second hole is not about dashes:
  `kustomize build` reads some ordinary names as a **remote git base** and runs
  `git fetch` even when the folder exists. Measured on kustomize 5.8.3: a
  folder `github.com/org/repo` ran `git fetch --depth=1 https://github.com/org/repo HEAD`,
  and `git@evil.example:o/r` (the `:` is legal on Linux and macOS) ran a fetch
  over SSH to that host, so the repository being scanned chose a host the scan
  contacts. With `./` in front (`./github.com/org/repo`, `./git@evil.example:o/r`)
  both are read as local folders and build with no network. helm read
  `oci:/`, `https:/` and `file:/` names locally without it, and `./` changes
  nothing for it (checked on helm 4.3.1, `lint` and `template`). So `helmArgs`
  and `kustomizeArgs` go through `asPathArg`, which puts `./` before **every
  relative folder**, a dash below the first segment (`charts/-x`) and an
  ordinary one (`charts/app` becomes `./charts/app`) included. `.`, a name
  already starting with `./` and an absolute path are left as they are: never
  `././x`, never `./` plus an absolute path. The container variants keep
  `-w /scan/<rel>` and get the same relative argument, resolved from that
  directory. `kubeconformArgs` puts `--` before its files when one starts with
  `-` (`afterOptions`; kubeconform reports the file under the name it was
  given), and nothing else changes for it. The `./` is only in the argument:
  findings, steps and file paths carry the folder's own name, and the Repro
  still refuses it (`reproLine`). The Steps write the bare name too, except where it is the
  argument of a command to copy and the bare name would not work (DEVDESK-768):
  a folder starting with `-` is shown as `./<folder>` (`typedDir`: `helm lint -x`
  fails, `helm lint ./-x` works), and for `kustomize build` so is a relative
  folder whose first segment holds a `.`, a `:` or an `@`
  (`typedKustomizeDir`, which calls `asPathArg`: `./github.com/org/repo`). An
  ordinary folder (`charts/app`, `kustomizations/dev`) stays bare, and a sentence
  or a title that names the folder keeps its own name. Tests: `TestEveryRelativeFolderIsPassedWithADotSlash`
  (argv of `helmArgs` and `kustomizeArgs`, native and container, with and
  without the user's arguments), `TestADashFolderIsRenderedAndReportedUnderItsOwnName`.
- **A folder name in a step is quoted for a POSIX shell, or the step is a text**
  (DEVDESK-772). The name comes from a repository DevDesk does not trust, and a
  step the user copies is read by a shell. `shellQuote` (steps.go) leaves a name
  made of `A-Za-z0-9` and `- _ . + @ : , /` as it is (an `=` is quoted: with zsh's
  `magic_equal_subst`, a bare `x==ls` is read as `x=/usr/bin/ls`) and wraps any other in single quotes, an apostrophe written `'\''`
  (`'a'\''b'`); `typedDir` and `typedKustomizeDir` add the `./` first, then quote
  (`'./-x $(id)'`), and kustomize keeps the `./` of a dotted first segment
  (`'./github.com/o r'`). `shellQuote` is a local helper: the one in
  `internal/ui/oci_resources` quotes only what a deny list names (a `*`, a `~`, a `#`
  or a newline stay bare), is unexported and belongs to a UI package, so scan does not
  import it. A name that is not valid UTF-8 or holds a rune `unicode.IsPrint` refuses
  (line break, control character, format character such as U+202E or U+2028, U+0085,
  U+00A0) is not `quotable`: no quote protects it, a terminal reads those before the
  shell. The command step is then one line starting `Folder name needs quoting: rename
  the folder, then ...` (`needsQuotingStep`): no name, no `run <program>`, so nothing to
  copy, and the two helm steps stay distinct. A sentence that names the folder
  (`Fix what helm lint reports in ...`, `move the file below ...`, `Copy the remote
  base that ... names`, and the field, kind and version of `schemaSteps`, which come from the
  manifest) writes it through `logWord`, so it never holds a control
  character. The finding's `File`, its title and its Repro are untouched (`reproLine`
  refuses a name that is not `PlainWords`). **Limit: POSIX shells only.** PowerShell
  and cmd read the single quotes differently, and there is no form per platform, by
  decision. A finding cached before this change keeps its old step text until the next
  scan: the caches carry no version for a finding's text and nothing migrates them.
  Tests: `steps_quoting_test.go` (pastes each step into `sh -c` through
  `internal/testutil/stepshell` and checks the one argument and the absence of a
  second command), `internal/mcp/scan_steps_quoting_test.go` (the same through
  `scan_result`), `steps_quoting_guard_test.go` (a `fmt.Sprintf` or a `+` of
  `steps.go` whose text holds `run <program>` takes only literals and protectors).
  The guard matches names and the phrase `run <program>` (programs in
  `stepsCommandPrograms`), reads `steps.go` only, and does not see a step worded
  `Type ...` or a prose step; the behavior tests are what run the result.
- **The `Running:` log masks the user's values and quotes odd paths** (DEVDESK-768).
  Every `Running:` line of the scanners and the renderers goes through
  `toolCmd.Loggable()`, not `String()` (the public `Get*Command` functions
  still use `String()`; nothing outside tests calls them). `scan.tools.*.args`
  may hold a secret, so `Loggable` writes `key=***` for every one-word
  `key=value` argument (`--token=x`, `secrets[0].password=x`, `a\.b=x`, `a,b=1`
  goes whole): a key is any run of characters but a space, `=`, `/` and `:`, and
  does not start with `.` or `/`. **A key with a `/` (`auth/token=x`) is left
  readable on purpose**: it cannot be told from a relative path
  (`charts/a=b`); helm keys use dots. In a word holding `://`, everything up to
  the last `@` before the first `/`, `?` or `#` is removed (`user:p@ss@host`
  leaves no rest) and the value of each query parameter becomes `***`. The
  arguments DevDesk wrote itself with the `key=value` shape are listed in
  `toolCmd.Verbatim` and stay readable (plumber's `--print=false` and
  `GIT_CONFIG_*`). plumber's token is not an argument of that shape any more
  (DEVDESK-945): argv names the variable (`-e GH_TOKEN`) and holds no value. A
  DevDesk argument of that shape that is not
  listed (`key=some/relative/path`) would be logged `key=***`: readability
  only. A word that is not valid UTF-8 or holds a rune that does not print
  (newline, U+2028/2029, U+202E, a C1 control, ESC) is written with `%q`, the
  working directory included, so an entry stays on one line and cannot be faked;
  printable unicode names stay bare. The same `logWord` quotes the chart in the
  `ERROR [scan/helm] lint` line. A command with nothing to mask and no such word
  is the `String()` line (`--severity HIGH` is untouched). **Limits, none
  recognised by shape:** a secret given as a bare positional argument; the
  two-word forms `--password x` and `--registry-token x`; a
  `--header "Authorization: Bearer ..."`; the scp form `user:pass@host:repo`; a
  URL password that breaks RFC 3986 (an unescaped `/`, `?` or `#`). Tests:
  `scan_log_text_test.go`.
- **Every log call of `internal/scan` quotes what the scanned repository can
  name** (DEVDESK-775). A path or a name goes through `logWord`; an error,
  whose text holds the path the system was given (a `*fs.PathError`), goes
  through `logErr`: `err.Error()` unchanged when it is valid UTF-8 and prints,
  the whole text quoted on one line otherwise, and `<nil>` for a nil error. A
  multi-line error or one with a tab, such as the stderr of a tool that an
  `exitError` carries, is therefore quoted in full on a single line; an error
  that prints on one line is logged byte for byte as before. `TestLogGuard*`
  (`log_guard_test.go`) fails on any argument of a `log.Print*`, `Fatal*` or
  `Panic*` call that is not a literal, an integer, written by `%q`, a call to
  `logWord` or `logErr`, or a `Loggable()`. **Limits:** the guard does not see
  an aliased `log` import, a logger from `log.New`, `log.Output`,
  `fmt.Fprint*(os.Stderr, ...)`, a method value, `log/slog`, a `%d` applied to
  an expression that is not an integer, or a helper of the allowed names that
  does not quote. Only the log is covered: `result.Errors` keeps the raw error
  text, shown on screen.
- **The renderers run with the network cut** (DEVDESK-767, D180). The folder name was
  the first hole; the second is the content: a `kustomization.yaml` that lists
  `git@host:o/r` or `https://host/m.yaml` makes kustomize fetch it, with the
  user's ssh agent, proxy and credentials, before anything was validated. So
  helm and kustomize run offline: **natively**, `renderer` gives the child
  `offlineEnviron(os.Environ())` (`render_network.go`): the host's proxy
  variables, `REQUEST_METHOD`, `SSH_AUTH_SOCK`, `GIT_SSH`, `GIT_SSH_COMMAND`,
  `GIT_PROXY_COMMAND`, `GIT_TERMINAL_PROMPT`, any `GIT_ALLOW_PROTOCOL` and `LC_ALL`
  are removed, then `GIT_ALLOW_PROTOCOL=devdesk-none` (a list naming no transport,
  so git refuses ssh, https **and file**: `transport 'file' not allowed`; `file`
  would have let an overlay read any git repository of this machine),
  `GIT_TERMINAL_PROMPT=0`, `HTTP(S)_PROXY` and the lower case pair set to
  the dead `http://127.0.0.1:0`, `NO_PROXY=` and `LC_ALL=C` are added; **from
  an image**, `containerRun.Offline` adds `--network none` and forwards no proxy
  (`renderScope.offline`, set by `cut()`). helm is always offline (it reads no
  remote base; `helm lint` and `template` need no network, so a chart that was
  fetched with `--dependency-update` in `scan.tools.helm.args` now fails: vendor
  the dependency in `charts/` instead). kustomize is offline unless
  `scan.tools.kustomize.allow_remote_bases: true` (default false, the
  configuration view's "Allow remote bases" under Kustomize). kubeconform keeps
  its network: it downloads the schemas it validates against.
  A fetch that was refused is a K8S-RENDER finding of its own, `Overlay does not
  build: remote base blocked` (`remoteBlocked`, `remoteBlockedResolution`; Steps
  from `renderSteps`; also raised by the gate below), still HIGH and carrying kustomize's whole message, so that
  nobody reads a cut network as a broken overlay. The Resolution says the network
  is cut for a repository that is not trusted and offers two ways out: copy the
  base into the repository, or set `allow_remote_bases: true`. With the switch on
  nothing was cut, so a failed fetch is an ordinary "does not build".
  Markers, **native, measured** on kustomize v5.8.3 and git 2.47.3 with
  `offlineEnviron`'s environment (`TestARealKustomizeIsRefusedItsRemoteBases`, which
  skips when either tool is missing or kustomize is older): `transport '<x>' not
  allowed` and `proxyconnect tcp: dial tcp 127.0.0.1:0`. **Container, not
  measured** (no engine was reachable): `accumulating resources from` together
  with `no such host`, `Could not resolve host`, `network is unreachable` or
  `no 'git' program`; to be recorded on a machine with an engine.
  **The native kustomize gate** (DEVDESK-771, `kustomize_gate.go`; the hook is
  in `renderKustomizations`, `kubeconform_render.go`). Go never applies a proxy
  to the loopback, and `GIT_ALLOW_PROTOCOL` only governs git, so a native
  kustomize with the network cut would still send a GET to
  `http://127.0.0.1:8080/x.yaml`. When `allow_remote_bases` is false and the
  source is not a container, `vetOverlay` therefore reads the overlay first and
  kustomize is started only if it says OK. It follows local bases and
  resources: `kustomization.yaml` files, depth 16, 256 kustomizations visited,
  1 MiB per file, 8 MiB in all for one overlay (`defaultGateLimits`). The YAML
  of a kustomization is released before its bases are read, and a verdict OK
  is memoised for the pass of one scan (`gateCache`, kept only once the whole
  overlay is OK), so overlays that share a base read it once. Problems are
  reported in reading order: the parent before its bases. The rule is a
  closed whitelist, not a list of what to refuse:
  - **A reference is accepted** (`localRef`) only if it is non-empty, has no
    control character, no `:` (scheme, port, drive), `@` (ssh user) or `?`
    (query), is not absolute and does not start with `/` or `\`, and its first
    segment is not `github.com` (kustomize reads it as a git repository even
    when such a folder exists). It must also stay inside the limit: the root
    of the git repository holding the target, or the scanned target without one
    (`gateLimit`), symbolic links and `..` included.
  - **The YAML is read the closed way** (`readGateYAML`): no anchor or alias,
    no `<<`, no explicit tag, no duplicate key, no second document, no
    non-regular file; an empty kustomization is "could not be checked" (`the
    kustomization file is empty`); an existing reference that is neither a
    regular file nor a directory (FIFO, socket, device) is "could not be
    checked" too, while a path that does not exist is accepted, kustomize
    reports the error. Every top-level key must be one the gate knows
    (the fields of `types.Kustomization`, with the ones that name a file or an
    address marked as such). A plugin must be of `apiVersion: builtin` and of a
    known kind (`builtinPlugins`); the file fields of an inline or file plugin
    configuration are checked like the others. An entry of `generators`,
    `transformers` or `validators` that names a **directory** is refused as
    "could not be checked" (`a plugin directory cannot be checked`), not
    followed: kustomize reads the resources of such a directory's kustomization
    as plugin configurations and runs what they say, where the gate would read
    them as plain resources, so they would escape it.
  - **Two K8S-RENDER findings, HIGH, kustomize not started** (`gateFinding`).
    A reference that is not a local path gives `Overlay does not build: remote
    base blocked`, the same title and Resolution as a fetch refused by
    kustomize (`markRemoteBlocked`, no `Repro`), with a message naming the
    field, the file and the reference (reference, field, file, kind and
    apiVersion are cut to about 200 characters in a message, `clip`). What the gate cannot judge, or cannot
    read, gives `Overlay not built: its references could not be checked`
    (`uncheckedOverlayHeadline`, `uncheckedResolution`; Steps from
    `uncheckedOverlaySteps`: remove what stops the check, build from an image,
    or set `allow_remote_bases: true`).
  - **`offlineEnviron` stays as the second barrier.** From an image nothing
    changes: `--network none` closes the loopback and the gate is not run.
    With `allow_remote_bases: true` nothing changes either, and the switch now
    includes, in its text (configuration view hint, Resolution, Steps), the
    services of this machine (its loopback).

  Limits: (1) The list of top-level fields and of plugin kinds was taken from
  kustomize **v5.8.3**. The list is closed: a newer kustomize that adds a
  top-level field has that overlay refused as "could not be checked" until the
  gate learns it. Redo the match between the gate's lists and the kustomize
  types at every version bump (the lists are in `kustomize_gate.go`; a list in
  `testdata` with a concordance test is recommended, not written). (2) `ci.yml` does not install kustomize, but the `ubuntu-latest` image carries
  5.8.3, and the `Test` job installs `kubeconform` 0.8.0 through mise, so the
  `TestARealKustomize*` tests all run in CI, including
  `TestARealKustomizeIsNotStartedOnAPluginDirectory`; a dedicated step fails on any skip. (2b) No time limit surrounds the run of kustomize:
  a plugin or a special file the gate does not cover can block the render
  (follow-up). (2c) TOCTOU:
  the repository is assumed not to change between the read of the gate and the
  run of kustomize. (3) A file name that holds `:`, `@` or `?` is refused, even
  if local. (4) A single-line inline JSON `kustomization.yaml` is refused (a
  rare false positive). (5) A plugin that is not builtin is refused, so
  `--enable-alpha-plugins` and `--enable-exec` in `scan.tools.kustomize.args`
  no longer serve. (6) With `--enable-helm`, the dependencies of a chart are not
  measured. (7) The scan cache serves a result computed before this change
  until the next rescan: an overlay that used to build with a remote base keeps
  its old result until then. (8) Windows is not measured: `GIT_ALLOW_PROTOCOL`,
  the proxy variables and the gate's path rules were not recorded there. (9) A
  user's own arguments (`scan.tools.*.args`) are not filtered. (10) The
  finding `remote base blocked` carries no `Repro`: a copied `kustomize build`
  would run the refused fetch again, with the user's ssh agent and proxy, on a
  repository that is not trusted. (11) `allow_remote_bases` is one boolean per
  context: it holds for every repository scanned in that context, and it is read
  only from `~/.devdesk` (never from the scanned repository).

  **Flux repositories** (DEVDESK-783, D184; `kustomize_flux.go`, `retryAsFlux`
  in `kubeconform_render.go`). In a Flux repository an aggregator overlay such as
  `kustomizations/dev` lists, as `resources`, Flux `Kustomization` FILES of
  neighbouring folders. kustomize's default load restrictor refuses them, and
  the scan reported a K8S-RENDER HIGH for something Flux builds: the
  kustomize-controller builds with `LoadRestrictionsNone`, bounded to the root of
  the artifact (the root of the git repository).
  - **Detection, per overlay** (`fluxOverlay(root, overlay, lim)`). The overlay
    is Flux's when its kustomization lists, in `resources` or `bases`, at least
    one FILE with a YAML document whose `apiVersion` group is exactly
    `<name>.toolkit.fluxcd.io` (`x.toolkit.fluxcd.io.evil.com` is not). Several
    documents and a leading `---` are fine. It reads with the gate's rules: a
    reference must pass `localRef`, stay inside the root once symbolic links are
    resolved, name a regular file (a named pipe is never opened) of at most 1 MiB
    (`defaultGateLimits`); a folder is not followed, even one with its own
    kustomization, and `components` and `patches` are not looked at. Anything it
    cannot read counts as not Flux.
  - **Build again, once.** kustomize runs as it always did, after the gate, which
    is unchanged and still comes first. Only when it was refused for the restrictor
    (`isLoadRestrictor(detail)`) AND the overlay is a Flux one is it run one more
    time with `--load-restrictor=LoadRestrictionsNone` added after `build` and the
    user's arguments (`kustomizeArgs(..., loadAnywhere)`). The second run keeps the
    cut network (`offlineEnviron`, `--network none`). The root of the bound is the
    one the gate and the mount use: the git root, or the scanned folder without
    git; from an image, what is mounted, so a neighbour above a target with no git
    repository is out of reach and the finding is what it was. One log line:
    `[scan/k8s] overlay "<dir>": Flux repository detected, built without the load
    restrictor (bounded to the repository)`. No new report field and no LOW finding.
  - **What does not change.** An overlay that is not Flux's is built once and its
    finding, Resolution and Steps are byte for byte DEVDESK-742's. A user who set
    `--load-restrictor` (`userSetsLoadRestrictor`: `=` or separate value) has
    chosen: nothing is added and nothing is built again.
  - **If the second build fails**, the finding is a HIGH of what the second build
    said (`Message`), its `Description` ends with `Built as Flux's
    kustomize-controller does: files outside the overlay folder allowed, within the
    repository.`, its Repro is `kustomize build --load-restrictor=LoadRestrictionsNone
    <dir>` (through `localRepro`; none from an image) and its Steps name that
    command (`fluxRenderSteps`).
  - **`allow_remote_bases: true` with a native kustomize**: the gate does not run,
    so DevDesk cannot tell what the overlay would read, and the restriction is
    kept (user decision). The HIGH stays, and its `Description` says that the
    overlay lists Flux resources and that `allow_remote_bases` is why the
    restriction stays. From an image the build again does happen (the engine's mount
    is the limit).
  - **Limits.** (1) No detection through `spec.path` of a Flux Kustomization
    (candidate C of the story): an application overlay that lists no Flux resource
    is not recognised, so it stays refused. (2) The flux CRDs are not validated by
    kubeconform; the rendered Flux documents are counted in `SkippedCustom`
    (`TestARealKustomizeBuildsAFluxAggregatorOverlay` asserts at least 7 with the
    repository as target and 4 with a folder of it, today exactly those numbers: a
    schema catalog that knows Flux would lower them). (3) The scan cache serves a
    result computed before this change: the old HIGH stays until the next scan.
    (4) The markers of `isLoadRestrictor` (`security; file`, `is not in or below`)
    are those of kustomize v5.8.x; check them at every kustomize bump, since a
    changed message means no overlay is built again.
    (5) The detection can be forged: a hostile repository can declare an
    `apiVersion: x.toolkit.fluxcd.io/v1` to lift the restriction on its own
    overlay. The bound holds (the gate of DEVDESK-771 runs before, an image sees
    only its mount), but once the restriction is lifted the build again reads
    whatever the gate accepts, that is the WHOLE git root (the `.git` folder and
    untracked files such as `.env` included), not only the overlay folder. Audit
    proof: `configMapGenerator.files: [../../.git/config]` in a subfolder is
    refused on the first pass and read on the build again. The content goes to
    kubeconform locally with the network cut, and no way out was found (kustomize
    does not copy file content into its errors). It is also Flux's own bound (the
    root of the artifact). (6) TOCTOU: the window between the gate and the build
    again (a symbolic link replaced in between is read without the restriction)
    adds to the limit 771 already accepts (the repository does not change during
    the scan); until now the first pass served as a second barrier for that case.
    (7) When the build again succeeds, only the log line says so: nothing is
    visible in the TUI (user decision: a log and a note on the finding, no report
    field).
- **Charts and Kustomize roots are set apart.** A template is not YAML until
  helm renders it, and a Kustomize patch is a fragment that fails the schema
  on its own. Their files are never validated raw. Only the **outermost**
  chart is rendered (a subchart is rendered by its parent, with its values)
  and only the Kustomize **leaves** — a base is validated through the overlays
  that use it.
- **helm and kustomize are renderers**, resolved like every tool
  (`scan.tools.helm`, image `alpine/helm`; `scan.tools.kustomize`, image
  `registry.k8s.io/kustomize/kustomize:v5.8.1`) and used only when ticked
  beside kubeconform (§3.86 revised §3.80's "never reported missing": ticked,
  they are required, and the dashboard says so). A scan does not list one
  among its errors — its charts or overlays land in `K8sUnrendered`, which is
  more precise than one line per scan.
  With helm, each chart gets `helm lint` (WARNING → LOW, ERROR → HIGH,
  `Source: helm`, shown as `helm lint`) then `helm template`; with kustomize,
  each overlay gets `kustomize build`. The rendered YAML goes to kubeconform
  **on stdin** (`toolCmd.Stdin`, `-i` in a container, no repository mount),
  and each finding is pointed back at a file: the template named by helm's
  `# Source:` comment — under the chart's *name*, re-rooted on its directory
  — or the overlay's kustomization. No line: a rendered line is no line of
  either. Without the renderer, the directory is listed in
  `Result.K8sUnrendered` and logged, which is what keeps "nothing found
  there" apart from "nobody looked there".
- **A chart or overlay that does not render is a finding, not a failed
  scan** (`K8S-RENDER`, HIGH, on `Chart.yaml` or the kustomization). Measured
  on helm 4.3.0: a missing dependency is only a WARNING for `helm lint`, and
  it is `helm template` that fails — so the render failure is reported unless
  lint already raised an ERROR. `helm lint` also names that chart by its
  **absolute** path (`/scan/charts/x` in a container), which `helmLintPath`
  brings back to the repository. The finding's Resolution is in the
  renderer's terms (`renderResolution`): helm's speaks of dependencies,
  kustomize's of `kustomize build`; a file kustomize's load restrictor refuses
  (`security; file … is not in or below …`, as `kubectl apply -k` would) gets a
  directory with its own kustomization or, when the deployment tool does the
  same, `scan.tools.kustomize.args: [--load-restrictor=LoadRestrictionsNone]`.
  The finding stays HIGH (DEVDESK-742).
- **The findings DevDesk writes carry `Steps`, and some a `Repro`**
  (DEVDESK-752). `Steps` are numbered, imperative sentences, one action each,
  alternatives as separate steps; they are shown under `Do` before the
  Resolution, which is not rewritten (the load restrictor's Resolution stays
  byte for byte DEVDESK-742's). `K8S-RENDER` (`renderSteps`, steps.go): for
  the load restrictor, `Reference a directory that has its own
  kustomization.yaml, or` / `move the file below <dir>.`; for any other
  kustomize failure `Run kustomize build <dir> and fix the first error it
  reports.`, plus a step about the mount for an image that could not find a
  path (the same condition as `mountResolution`); for a chart, `helm template`
  and `helm dependency build`. `HELM-LINT` (`helmLintSteps`) had no Resolution:
  its two steps are what the detail shows. `K8S-SCHEMA` (`schemaSteps`): one
  step naming the field, the `apiVersion` and kind and the Kubernetes release
  the validation used, and for a finding in rendered output a second one naming
  the render command (`Render it with helm and validate the output against
  Kubernetes 1.36.0.`). Secrets (Gitleaks and Trivy, `secretSteps`): revoke or
  rotate, then remove it from the file; a new slice per finding.
  `K8S-API-REMOVED`, `K8S-PARSE`, Trivy vulnerabilities, misconfigurations and
  licenses, plumber and the build context carry no `Steps`, no `Repro`.
- **`Repro` is one command, built only when the tool ran on this machine**
  (`localRepro`, repro.go): the program, the arguments DevDesk wrote and the
  paths, joined by single spaces, run from the scanned directory (the line
  carries no `cd`). It is the line DevDesk built, not a copy of the run: the
  user's own `scan.tools.*.args` are never in it (they may hold a secret, such
  as `--set password=...` or a URL with a token), nor are the flags DevDesk
  adds for itself (`-output json`, `-cache <dir>`). `K8S-RENDER`:
  `kustomize build <dir>` or `helm template <chart>`; `HELM-LINT`:
  `helm lint <chart>`; a `K8S-SCHEMA` finding of a plain file:
  `kubeconform -strict -kubernetes-version <v> <file>`. A finding
  found in rendered output has none (it was checked through a pipe), nor do
  secrets (a re-scan of the whole repository would print them). Nothing is
  quoted: `reproLine` refuses the whole line when a token is empty, holds a
  blank or is not `PlainWords`, so a path with a space gives no `Repro`; it
  also refuses a path (a positional token) that starts with `-`, which a
  shell would read as an option once pasted. `PlainWords` refuses `[` and `]`
  anywhere (a glob), and `~`, `^`, `%` and `=` at the head of a word (home
  directory, history or glob negation, job, command path in zsh) while
  keeping them inside one (`semver@^6.3.1`, `1:12.2.0~rc1-2`, `pkg==1.2`,
  `--flag=value`). The
  program is the plain tool name when `exec.LookPath` (the `lookPath` seam,
  replaced in `TestMain`) resolves to the configured binary or when none is
  configured, else the configured path.
- **`RanFrom`** is the `ToolSource` (`binary` or `container`) of the findings
  that one local command could reproduce, written next to `Repro`. It is how
  the detail tells "the tool ran in a container, there is no `Repro`" from "no
  plain command says it". Empty means unknown, as on every older result.
- **A renderer in a container sees the target's git repository**
  (`renderScope`, DEVDESK-742): `git rev-parse --show-toplevel`, run in the
  target through the runner, names the root mounted read-only at `/scan`, and
  `-w /scan/<target relative to it>` keeps every argument and finding path
  relative to the target, so an overlay's `../../base` or a chart's
  `file://../lib` outside the target builds as with a binary.
  - **Guards.** `widerScope` keeps the target alone when git fails or is
    absent, when the root is `/`, the home directory or above it (or the home
    is unknown), or when the root, symlinks resolved, is not a strict
    ancestor of the target. It also keeps the target alone when git was
    redirected, which a cloned repository can do: `git config --get
    core.worktree` set or unreadable, or a root that does not hold the `.git`
    itself (`gitDirIsHere`: a directory, or a worktree's `.git` file whose git
    directory names it back; a symlink is refused). Those git calls run
    without `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR` and `GIT_CONFIG*`;
    `GIT_CEILING_DIRECTORIES` is kept, since it can only narrow.
  - **An overlay that still fails is HIGH**, with kustomize's whole message:
    DevDesk does not walk the repository to tell a reference its mount hid
    from a broken one. When a kustomize image reports `evalsymlink failure`
    or `no such file or directory`, the Resolution adds that the reference
    may point outside what DevDesk mounts, and suggests scanning the
    enclosing directory or `scan.tools.kustomize.source: binary`
    (`mountResolution`); a binary never gets that sentence.
  - **Known limits.** The renderer container has no network (`--network none`,
    DEVDESK-767), except kustomize with `allow_remote_bases`; a native kustomize is also gated first (DEVDESK-771). helm follows symlinks inside the mount, so a hostile
    chart can bring a sibling file's content into its error, as a binary,
    which sees the whole host, already could. The enclosing git repository is
    mounted as it is: the target's neighbours under the git root become
    readable, read only, by kustomize and helm in the container, and a `.git`
    placed in a parent directory the user owns widens the mount up to it.
    helm has no fallback for a dependency outside the mount. A submodule
    always has `core.worktree` set, so it mounts the target alone. With
    `scan.tools.kustomize.args: [--load-restrictor=LoadRestrictionsNone]`, a
    file outside the mount fails only in the container, and is HIGH.
  - `readBounded` (`internal/k8s`) reads regular files only, without blocking
    on open, so a FIFO named `kustomization.yaml` is refused rather than
    waited on.
- **The finding's line comes from the file, not the tool.** kubeconform
  reports a JSON pointer; `k8s.Locate` finds the document by kind and
  `metadata.name`, then walks the pointer through `yaml.v3` nodes. An unknown
  field is reported at its parent with the key in the message, so the key is
  located first. A pointer that does not resolve gives line 0, never the
  nearest line that exists.
- **A missing schema is two different things.** No `-ignore-missing-schemas`:
  kubeconform then answers "could not find schema for X", and the group
  decides. A group Kubernetes serves itself (a closed list in
  `kubeconform_parse.go`) means the `apiVersion` was removed from the target
  release — `K8S-API-REMOVED`, on the `apiVersion` line. Any other group is a
  custom resource whose schema lives in a CRD kubeconform does not read: it is
  skipped and counted in the log. The list is closed rather than a
  `.k8s.io` suffix rule because the Gateway API and the snapshot controller
  are CRDs in `*.k8s.io` groups.
- **Exit 1 means two things too.** kubeconform exits 1 when it found problems
  and when it could not run; the JSON report on stdout is what separates them.
- **The target release** is `scan.tools.kubeconform.kubernetes_version` (x.y.z or `master`,
  checked in the configuration view with kubeconform's own pattern),
  `config.DefaultKubernetesVersion` when unset — one minor behind the newest
  for which schemas exist.
- **Schemas are cached** in `~/.devdesk/cache/kubeconform`, mounted at
  `/cache` in a container; the repository is mounted read-only at `/scan`,
  as for the other tools.

Every kubeconform finding is `Source: kubeconform`, `IaCType: kubernetes`,
severity HIGH — the API server would refuse the resource — and lands on the
Misconfigurations tab, where the Source column reads `schema`. The ids
(`K8S-SCHEMA`, `K8S-API-REMOVED`, `K8S-PARSE`) are DevDesk's: kubeconform has
none, and a re-scan needs a stable one to say a finding went away.

### The build context — DevDesk's own check (§3.81)

`internal/scan/buildcontext.go`. A `COPY . .` takes whatever no `.dockerignore`
leaves out into a layer of the image, and nothing else in the pipeline sees it:
`trivy config` and hadolint have no rule for it (verified on Trivy 0.71.2 and
hadolint 2.14.0), and the secret stages read the working tree, where `.git`
matches no pattern. It is not a secret but the vector — the history, with every
secret ever committed and "removed", is readable from the layer.

It is a stage of its own (`build-context`), and the first that runs **no
tool**: `Scanner.checksBuildContext` gates it on the Misconfiguration category
being on and the target being a directory, nothing else. It is therefore not in
`categoryTable` — there is no tool to tick, detect or report missing. It does
**not** set `MisconfigScanned`: it reads a few paths, not the Dockerfile's
rules, and a target it found nothing in has not been checked for
misconfigurations by it.

Every finding rests on three facts the check establishes, never supposes:

| Fact | Where |
|---|---|
| a `COPY`/`ADD` takes the whole context (`.`, `./`), with no `--from` and no `--exclude`, in the final stage or a stage it is built `FROM` | `dockerfile.Copy.TakesWholeContext`, `shippedStages`. A builder stage's layers are not the image's; `COPY --from` of a whole stage is left alone, since what it carries depends on that stage's paths. `COPY *` is left alone too — whether `*` takes dot files depends on the builder |
| the path exists | `.git` must be a **directory** — a worktree's `.git` is a file naming the real one, and copying it exposes a path, not a history. Sensitive files are walked like `dockerfile.Find` walks (depth 4, `node_modules`/`vendor`/… skipped) |
| no ignore file that may apply excludes it | `dockerfile.IgnoreFiles` returns the Dockerfile's own `<name>.dockerignore` (BuildKit reads it first) and the context's `.dockerignore` (every builder), whichever exist; a path is sent only if **none** excludes it, since which one applies depends on the builder |

`dockerfile.ParseIgnore` implements Docker's syntax (moby/patternmatcher): `#`
in the first column, `!`, a leading `/` dropped, `*`/`?` within a segment, `**`
across them, last match wins, a directory taking its contents. Every answer
comes with **whether it is certain**, and only a certain "not excluded" is
reported: a pattern `path.Match` rejects or a `**` inside a segment makes the
whole file uncertain, and `ExcludesTree` answers uncertain when a negation
*after* the last pattern excluding `.git` could reach below it
(`!.git/config`). Uncertain is silence — the inverse would be the false
positive the check exists not to produce.

**Only a Dockerfile at the root is checked.** Nothing in a Dockerfile says
where its build context is — `docker build -f sub/Dockerfile .` puts it
elsewhere — and at the root "the context is this directory" is the one safe
assumption. `logUncheckedDockerfiles` logs each deeper Dockerfile that copies
its whole context, with that reason. Same reflex as `fixRootUser` declining a
base it cannot identify.

| Id | Finding | Fix |
|---|---|---|
| `DEVDESK-CTX-001` | `.git` copied into the image | `ctrl+o` appends `.git` to the one ignore file that applies (`remediation.fixIgnoreGit`); declines with none — DevDesk does not **create** a `.dockerignore`, whose content would be a policy it invented — and with two, since which one the builds read is not in the files |
| `DEVDESK-CTX-002` | sensitive files copied, the first five named | none — which of them the image needs is not something the files say |

Both are `Source: build-context` (Source column `context`), `IaCType:
dockerfile`, severity HIGH, and point at the `COPY` line. The ids are DevDesk's,
in a namespace no Trivy id can collide with.

**The fix edits another file than the finding's.** `remediation.Rule.Target`
names the file to edit (nil = `f.File`), and it may read the disk, so it is
called in the Cmd that computes the fix, never by `canFixMisconfig` — the
declines it produces reach the footer as warnings. The UI carries the finding's
file apart from the written one (`MisconfigFixPreparedMsg.FindingFile`,
`misconfigFindingRef`): the verification re-scan looks for the rule in the
Dockerfile, where it was reported, not in the `.dockerignore` it wrote.

`dockerfile.IsDockerfileName` no longer takes `Dockerfile.dockerignore` for a
Dockerfile, which it did by its `Dockerfile.` prefix — `dockerfile.Find` and the
Remediation tab listed it until now.

**`scan.Categorize` is the only thing that decides a finding's family.** There
were two rules: `Result.CountFindings` switched on `Source` alone, the security
view's tabs on `Source` plus `PkgName` plus `Match`. Three inputs separated them
— a `trivy` finding with no `PkgName`, an undeclared source, and a `trivy`
finding carrying a `Match` — and each produced a finding **counted in the header
but present in no tab**, so invisible in the table. Classification is on the
source and nothing else now, which is what required Trivy secrets to have a
source of their own (`trivy-secret`) rather than being recognised by a `Match`.
`TestEveryFindingIsCountedExactlyOnce` and
`TestTheTabCountsAgreeWithTheResultCounters` are what hold the two ends together.

**`Result.SecretVerdict()` is the only thing that decides whether a target
carries a secret**, and it has three answers. There were two calculations, the
same loop copied — "a finding whose `Source` is `gitleaks`" — and both went wrong
the day Trivy started finding secrets too: a repository whose only secrets were
Trivy's read as clean, and an image had no secrets field at all. The verdict is a
`*bool` because a secret stage can fail to run three ways — the option is off,
the tool is absent (both stages require `deps.*Available`), or the stage errored
— and `false` in any of them is a green icon on a scan that **looked at
nothing**, which is D20 in one field. `Result.SecretsScanned` carries the fact,
set by a stage that *succeeds*.

Both caches hold it as `Sensitive *bool`, `nil` meaning nobody looked. The
workspace side migrated for free: its old field was always written
(`json:"sensitive"`, no `omitempty`), so an existing file decodes to a non-nil
pointer. An image entry has no key at all and decodes `nil` — the truth about it.

`theme.SecretsState` is the one iconography, used by `ws`, `oci/images` and the
`:sec` inventory. Do not decide the colour from the rendered icon string, which
is what `ws` did.

### The misconfiguration column (`CFG`)

**`Result.MisconfigVerdict()` is the third verdict of this shape**, after
`SecretVerdict()` and `CIVerdict()`, and it answers the same three-state
question: `nil` when no stage read the target, a `MisconfigSummary` otherwise.
`Result.MisconfigScanned` carries the fact, written by a stage that *succeeds* —
either of the two, Trivy's rules or kubeconform's schema validation, since both
serve the one Misconfiguration category.

Until §3.87 `MisconfigCount` existed and **nothing in the UI read it**: only
`internal/mcp/scan_tools.go` exposed it. A repository with forty misconfigurations
— Kubernetes manifests, a Dockerfile, Terraform — showed `0 0 0 0` in `ws` and in
`:sec`, because `Counts` holds vulnerabilities and nothing else.

| | |
|---|---|
| Shape | **a count**, not the verdict glyph secrets get. One secret is already an alarm, so a glyph says all there is to say; almost any repository with a Dockerfile carries misconfigurations, and a glyph would read the same on one and on two hundred |
| Colour | `SeverityTextStyle` of `MisconfigSummary.Worst`, the highest severity among them. **One column rather than four**: splitting it the way CVEs are split would spend sixteen cells in the narrowest table of the application on a question nobody asks of a misconfiguration backlog, which is read whole |
| `-` | no stage read this target — the category is off, Trivy is missing, the run failed. Dim, like a `0` |
| `0` | a stage looked and found nothing |
| `N?` | the count is **partial**. `MisconfigSummary.Unrendered` is `len(K8sUnrendered)` — a Helm chart or Kustomize overlay nothing rendered — and on a `ws` directory row, a sub-repository nobody scanned counts the same way |

`?` is the glyph the `CI` column already uses, for the same meaning: this did not
conclude. **`0?` is the case the whole marker exists for**: a bare `0` on a
repository of charts reports it clean when nothing in it was ever read, which is
D20 one category over. Before this, `K8sUnrendered` was visible only in the
*results* header (`headerUnrendered`) — invisible from the list, which is where
one decides what to open.

**Placement: after the four severity counters, before `CI`.** In `:sec` that is
not a preference — `inventoryColumnCritical` is an index, and slotting a column
in front of `CRIT` would make the column the table opens sorted by depend on a
setting. `ws` and `oci/images` follow the same order so the six columns read
alike in all three.

`theme.MisconfigState` / `MisconfigCell` / `MisconfigStyle` are the one
rendering, and `theme` takes plain values — `MisconfigVerdict(has, scanned bool,
count int)` — because it does not import `internal/scan`, which is also why
`SeverityTextStyle` takes a string. `MisconfigSummary`'s three accessors
(`Total`, `WorstSeverity`, `UnrenderedCount`) are nil-safe so a caller never
unwraps the pointer itself.

Both caches hold it as `Misconfig *scan.MisconfigSummary`, and neither has ever
written the key, so every existing file decodes to `nil` — the truth about it.
An image gets the column too: `trivy image --scanners misconfig` reads the
Dockerfile instructions baked into the layers, unlike the CI grade, which an
image has no pipeline for.

**A `ws` directory sums, unlike the `CI` column.** Counts add up across nested
repositories; letters do not — the worst of three grades is the grade of nothing.
The fold orders severities through `scan.WorseSeverity`, exported for exactly
that caller so the directory and the scanner cannot disagree on which of two
severities is worse.

The column follows `scan.categories.misconfig.enabled` and is built once, in each
view's `New`; the router drops the views on a save, so the setting and the column
stay in step. It does **not** declare `Optional`, for `CI`'s reason: its states
already include an absence, and a column that vanished on a narrow terminal would
add a second one that looks like it.

**Security view** (`internal/ui/security/model.go`) has three states:
`StateInventory` (the landing page), `StateResults` and `StateDetails` (with
remediation info).

**The findings table has one filter bar and it is drawn** (D45). The bar carries
the four severity tokens (`c` `h` `m` `l`, cumulative), the search and — since
`.` went back to the sort — the arrow saying which column is sorted. Three of
those were declared and unreachable: `RenderFooter` drew no bar in the results
state while `GetFooterHeight` counted one, so the router took two lines off the
viewport and nothing filled them; no column declared a `Less`, so `CycleSort`
returned on its first line; no column declared a `Search`, so `/` — which the
tokens alone make available — opened a query that matched nothing.

`severityRank` is what the Severity column sorts by. Alphabetically, CRITICAL
sits between no two levels it belongs with, so a descending sort would put
MEDIUM on top and bury what the view was opened for. UNKNOWN ranks below LOW: it
is the absence of a score, not a claim of something worse than critical — which
is also why it has no token.

**The scan form is gone** (phase 3), and with it `StateScanning`: there is no
screen that runs one scan and waits on it. The inventory rescans in the
background with the activity dot on the row, the way the images list does. What went
with the form, because nothing else read it:

| Gone | Why it existed |
|---|---|
| `form.go`, `renderInputView` and the seven field renderers | the form |
| `StateInput`, `StateScanning`, `renderScanningView` | its two screens |
| `startScan`, the progress channel, `scanGen`, `cancelScan` | running one scan in place |
| `deps`, `checkDependencies`, `DepsCheckedMsg` | the Start button, the last reader of "is a scanner installed" |
| `homeState` | which of the two landing states to return to |
| `SelectionRequestMsg` / `SelectionResultMsg` / `SelectionCancelledMsg` | picking a target by borrowing another view |
| `NewWithTarget`, `NewWithImageTarget`, `NewWithTargetReturnToWorkspaces` | prefilling its fields |

`NewWithPreloadedResult` is the only constructor left besides `New`.

**The explorer is the only borrower now, and it borrows two views.** The form
borrowed the workspaces view for a directory and the images view for an image;
the explorer borrows workspaces for a clone destination and, since the template
catalog, the templates view for a template (`templates.NewForSelection`, see
`templates.md`). So `ociresources.NewForSelection`, `ImageSelectedMsg`,
`SelectionCancelledMsg`, `ResetSelectionMsg` and the OCI view's `selectionMode`
are gone. `app/selection.go` remembers which view it lent (`selectionLent`) so
leaving drops that one, and each borrow has its own request and its own two
answers.

**A missing stored result rescans in the list it came from.** `enter` on a
scanned row asks the router for the result file; when it is gone,
`rescanInOrigin` hands `workspaces.ScanRequestMsg` or
`ociresources.ScanRequestMsg` to that list and stays there — the target lives
there, and so does the scan that replaces it. It used to open the form with the
target filled in. Both message types were declared and unhandled before this;
they have handlers now, which is what they were named for.

`LaunchBatchScanMsg`, `LaunchSingleImageScanMsg` and `app.handleLaunchScan` went
with the form: they carried the *options* the form had collected to whoever
would run the scan, and the options come from the configuration view now.

**The header carries the context and one count, and nothing else.**
`app_header.go`'s `buildInfoLines` renders exactly `headerMinHeight` (7) lines
and drops the rest **in silence**, and the results state used to sit at exactly
7 — an eighth field would have vanished. Most had stopped earning their line:
the Trivy and Gitleaks versions answered "can I scan?" (the dashboard's
question, from `shared.State.Tools`), `Filter` read `ALL` permanently and meant
nothing on the Secrets tab or in the details, and `Secrets`/`Licenses`
duplicated the tab bar a line below. The context replaced them and was the one
thing missing: the workspace scan cache is scoped to a context, so
identical-looking repository rows mean different things in two of them. Image
rows are shared (§3.39) and the header still names the context, because the row
that *is* scoped sits in the same table.

| State | Info |
|---|---|
| Inventory | `Context`, `Targets` |
| Results / Details | `Context`, `Findings`, `Fixable` |
| Form / Scanning | `Context` |

### What can be fixed — `Class`, `Ecosystem`, `internal/remediation` (§3.2)

A vulnerability carries Trivy's `Result.Class` (`os-pkgs` or `lang-pkgs`) and
`Result.Type` (`alpine`, `debian`, `gomod`, `npm`, …) as `Finding.Class` and
`Finding.Ecosystem`. The class is what decides the fix: a base image bump
clears an `os-pkgs` CVE and does nothing for a `lang-pkgs` one, whose fix is
the dependency itself. Both are `omitempty`, so a result cached before they
were recorded reads as **unclassified** — counted apart, never as either class,
and gone at the next scan. Nothing migrates the cache.

`scan.FixCommand(ecosystem, pkg, version)` is a table, and answers `false`
rather than inventing a command for an ecosystem outside it; the parser then
keeps the older plain sentence (`Update pkg to X`). It also answers `false` when
`pkg` or `version` is not a plain token (`plainToken`: only `A-Za-z0-9@/._+~:=^,-`, not
empty, no leading `-`), because both come from the scan, so from whoever published the
package, and the command is pasted into a shell (DEVDESK-751). Every spelling the table
produces (scoped npm names, Go module paths, Debian epochs and revisions, `+build`
metadata) passes unchanged, so a cached command keeps its bytes
(`TestFixCommandKeepsThePlainNamesAndVersionsByteForByte`); a refused value gets the
sentence, which is text and never a `Run` line. Trivy lists one fixed
version per maintained branch (`"5.7.2, 6.3.1, 7.5.2"`), so the command uses
`scan.PickFixed`: the lowest one on the installed major line, the smallest
change that clears the CVE. Versions that cannot be ordered — a Debian epoch,
a name — give no target rather than a guess; `scan.CompareVersions` is a lenient
numeric ordering, not semver. A single release letter right after the digits
(OpenSSL style) is an order too (DEVDESK-754): `1.1.1 < 1.1.1l < 1.1.1w`, so the
target of a group fixed by `1.1.1l` and `1.1.1w` is `1.1.1w`; before, two such
versions compared equal and the first in lexical order was kept. A word (`rc1`)
or a letter followed by a number (`a1`) is not a release letter and still compares
equal, and the order of versions that were already ranked does not move. The letter is a pre-release in PEP 440
(`2.0b` is older than `2.0`), so `scan.CompareVersionsIn(ecosystem, ...)` and `scan.PickFixedIn(ecosystem, ...)`
(what `Trivy`'s fix command, `remediation` and the detail's delta call, with the finding's ecosystem) do not read it
as an order for `pip`, `pipenv`, `poetry` and `python-pkg`: such a version cannot be compared, so a group fixed by
`2.0` and `2.0b` has no single target. `CompareVersions` and `PickFixed` keep the letter order (no ecosystem).

`internal/remediation` is pure — no I/O — and has three entry points:
`Summarize` (the header's `Fixable`: a count split into base image,
dependencies and unclassified), `Group` (one `Fix` per ecosystem, package
and installed version, carrying the highest version any of its CVEs needs, so
one bump clears them all) and `GroupAll` (DEVDESK-754: `Group` plus one
`Unfixed` `Fix` per package and installed version with no fixed version, and one
`Fix` per vulnerability that names no package, `Package` being its ID and with no
command; every `Fix` lists its `Members`, and `Key()` identifies it across two
scans). The CVEs of the rows that are not `Unfixed` add up to
`Summarize(...).Fixable()`, and those of the `Unfixed` rows to its `Unfixed`
(`TestGroupAllFixableCountIsSummarizeFixable`, `FuzzGroupAllInvariant`). The
UI side is `internal/ui/security/fixgroup.go` (`cveGroups`, `visibleGroups`,
`nearestFinding`, `cveGroupColumns`), pure as well. Whether a proposed bump *actually* clears the CVEs
is not decided there: that is measured by re-scanning, and it is what the next
phases of §3.2 add.

### What a misconfiguration carries — `EndLine`, `Message`, `Status` (§3.78)

A misconfiguration is the one finding whose **exact extent** is known. Trivy
reports `CauseMetadata.StartLine` *and* `EndLine`, a per-instance `Message`, a
`Status`, a `Resolution` and the rule's AVD id. All of it was decoded into
`TrivyMisconfiguration` and only `StartLine` survived into the `Finding` — a
caller could read where the problem began and not where it ended, which is
enough to display and not enough to replace.

| `Finding` field | Source |
|---|---|
| `Line` / `EndLine` | `CauseMetadata.StartLine` / `EndLine` — the faulted block |
| `Message` | the instance's wording; `Description` stays the rule's generic text |
| `Status` | what Trivy concluded for the rule on this target |
| `ID` | `AVDID` — the stable identity a re-scan is checked against |
| `IaCType` | the **result's** `Type` — `dockerfile`, `kubernetes`, `helm`, `terraform`… (§3.80). Not the misconfiguration's own `Type`, which is a label ("Kubernetes Security Check") |
| `References` | `PrimaryURL` first, then Trivy's own `References`, without duplicates (`mergeRefs`, shared with the vulnerabilities). `References[0]` is still the rule's page. The new entry is the Pod Security Standards link, with its `#baseline` or `#restricted` anchor (DEVDESK-686) |
| `SeccompOrigin` | `unconfined`, `absent`, or empty (unknown), for a KSV-0104 finding of a directory scan only; see "The Pod Security profile of a finding" below |

`IaCType` is what tells a Deployment's `KSV-*` rule from a Dockerfile's `DS*`
rule without guessing from the file name. The Misconfigurations tab shows it in
the Source column — every finding there is Trivy's, so the tool's name said
nothing — and `scan_result` projects it as `iac_type`. `helm` means the file is
a template: its lines are not the YAML the rule was evaluated on.

The new ones are `omitempty` and empty on a result cached before they were
recorded, which reads as **unknown** — an `EndLine` of zero is never a line
number. Same convention as `Class` and `Ecosystem` above, and nothing migrates
the cache for the same reason.

**DevDesk does not turn this into a patch, and for most rules it never will**:
`Resolution` is a sentence, not a replacement. What it does is hand the whole
thing to a calling agent through `scan_result` and stay the thing that measures
the result — see `mcp.md`. A finite catalog of fixes for the recurring Dockerfile
rules is phase B of §3.78 and does not exist yet.

### Writing a Resolution, Steps and Repro for a new finding (adopted)

The parser that builds a finding in `internal/scan` writes, beside its constructor, a `Resolution`
(one paragraph) and, when the fix has distinct actions, `Steps`: imperative English US sentences, one
action each, alternatives as separate steps, no key name (the same fix is read in the detail, in
`scan_result` and in the README, and a key is true in only one of them), and the tool or the
Kubernetes version named when it decides the answer. A `Repro` is built only through `localRepro`
(or a wrapper of it such as `renderRepro`), never assembled by hand, so the `PlainWords` refusal, the
"no line from a container" rule and the "never copy `scan.tools.*.args`" rule always apply. Text written
by a third party (Trivy, plumber) is never restructured: it stays in `Resolution` as the scanner wrote
it.

The reviewer checks this like the other rules; the techwriter is called in only to rewrite a text in
depth. Two tests in `internal/scan` hold what a machine can hold:

- `steps_guard_test.go` reads every list a `*Steps` function of `steps.go` returns (inputs for each
  branch, in `stepSamples`; `TestEveryStepsFunctionHasASample` finds the functions by parsing
  `steps.go`, so a new one that has no sample fails) and fails on a key name (a `ctrl+`, `alt+`,
  `shift+` or `cmd+` chord, `esc`, `ctrl`, a usual key name or a capital letter between angle brackets
  (`<Enter>`, `<Y>`; a placeholder such as `<chart>` is fine), `F1` to `F12`, "enter key" and its kin,
  "hit the key", the words press, keystroke, keybinding, shortcut), an empty or multi-line step, a step
  that does not start with a capital letter or end with a period, and a duplicate. The one exception is
  inherited, and must not serve as a model: the exact two-step alternative of a load restrictor failure
  ("Reference a directory that has its own kustomization.yaml, or" then "move the file below ..."), whose
  text is frozen by several tests and the scan cache. Any other step ending in ", or" is refused; write
  alternatives as separate sentences that each end with a period. Not checked, for lack of a reliable check: that the first word is an imperative verb,
  that a step holds one action, that the English is US; a bare "enter" or "tab" is not flagged (also a verb or a noun).
- `provenance_guard_test.go` parses the non-test sources of `internal/scan` and fails when a `Repro` of a
  `Finding` is set from anything but `localRepro` or a wrapper the guard finds by itself (a function whose
  every return is a call to a producer), and when a `Steps` is set from anything but a `*Steps` function; a second test fails on any `*Steps`
  function defined outside `steps.go` (the only file `stepSamples` covers), so a free-text producer cannot
  hide behind the name.
  A site is `Repro: x`, `f.Repro = x` or `f.Repro, f.RanFrom = a, b`; `x` must be a producer call, a name only a
  producer defined in the function, or a parameter that every caller in the package feeds that way. Each
  rule has a synthetic source that breaks it and must be flagged, so the detector can fail. Limits: it matches
  names, not types (any struct with a `Repro` or `Steps` field is held to it); an alias, a function value, a
  pointer to the field, reflection and a `Finding` built by another package are out of its sight; flow inside a
  function is ignored (a name also assigned from something else is refused); functions are keyed by name.

### The finding detail (DEVDESK-750, DEVDESK-751)

`Enter` on a finding opens a scrollable detail (`internal/ui/security/details.go`).
It used to overflow the viewport (the text width had a floor of 40 cells, `Match`,
`Run:`, `Package` and `Version` had no width at all, and the viewport itself was
given the view's width instead of two cells less), print a render failure's whole
stderr as a title, and bury the one thing a reader wants, what to do, under the
facts.

**Layout, measured.** The router hands the details state `H - 12` rows
(`shortcut.HeaderRows` 7, one blank row, a two-row footer, the title line and the
bottom border) and the viewport frame takes two columns, so the viewport is `W - 2`
wide (`sizeDetails`, called from `enter` and from `WindowSizeMsg`, so a resize
while the detail is open is right too); `Padding(1)` takes one cell and one row
on each side:

| Terminal | Viewport rows | Text rows visible (after the top padding) | Text width (capped at `maxColumnWidth`, 110) |
|---|---|---|---|
| 80x24 | 12 | 11 | 76 |
| 120x40 | 28 | 27 | 110 |
| 175x50 | 38 | 37 | 110 |

**Painting (DEVDESK-976).** The text is capped at 110 cells, but the whole frame is painted with
`ColorBackground`, width and height: a terminal wider than 114 columns used to show the terminal's own
background to the right of the text, and a short finding left bare rows under it. Three pieces, all in
`details.go`: `detailsViewportWidth()` (`max(W-2, 1)`) is read by `sizeDetails` and by
`buildDetailsContent`; the content block (the "No finding selected" one included) carries
`.Width(m.detailsViewportWidth())`, which in Lip Gloss v2 counts the padding, so the text keeps its
`min(W-4, 110)` column without being wrapped again and every line spans the viewport; and
`sizeDetails` sets `detailsViewport.Style` to a `ColorBackground` style, because `bubbles/viewport` pads the
rows under a short content with bare spaces and runs its `Style` over them. `theme.BgWrap` would skip those
empty rows, and completing the frame after `View()` is too late (the viewport has already cut it).
`testutil.AssertPainted` checks the whole frame cell by cell (`details_paint_test.go`).

**Order (DEVDESK-751, DEVDESK-753).** What to do comes before why. The header (severity, ID), the
title on one line, a blank line, then the Fix block, `Change`, `Why`, `Output` and `Refs`. A
section is emitted only when it has content, and sections are joined by exactly one
blank line (never two); the sub-fields of the Fix block follow its first line with no
blank line. The text width is `detailsTextWidth()` = `min(max(W-4, 1), maxColumnWidth)`,
`maxColumnWidth` being 110: 76, 110 and 110 cells at 80, 120 and 175 columns. Every value
is wrapped at that width, hanging under its label (`detailsText`, `details_text.go`); a
tab and a run of blank lines are normalised first. At 80x24 `Fix:` is on the fourth text
line and `Where:` on the fifth, both inside the 11 visible lines.

```
HIGH KSV-0001
Container 'api' of Deployment 'web' should…
                                                <- blank
Fix: Built-in fix unavailable: <reason>         <- the status, in the closed vocabulary below
Where: k8s/deploy.yaml:12                       <- File[:Line]; Package, Job, Script, Match follow, see below
Do: 1. <MissingFor | "Update x to 1.2">         <- numbered steps, then the Resolution, word for word
    <Resolution, wrapped, hanging>
Run: $ go get golang.org/x/net@v0.23.0          <- one line, cut with an ellipsis; omitted with no command
Repro: $ kustomize build kustomizations/dev     <- DevDesk's own findings only (DEVDESK-752)
Effect: <rule.Title | Fixed in X>
Warning: <rule.Warning>
                                                <- blank
Change: <file>                                  <- the diff the built-in fix would write, see "The Change section"
                                                <- blank
Why:                                            <- Description, Pod Security, Source, Type
Output:                                         <- Message, 8 lines at most, then "… N more lines"
Refs:
```

The facts under `Where` (DEVDESK-762) are one labelled line each: `Where:` carries the File (or,
with no file, the first fact, value only), then `Package:`, `Job:`, `Script:` and `Match:`. Every
label starts at column 0 and every value in one column, the width of the longest label present
(`Where: x` alone, `Where:   x` beside `Package:`); a value that wraps hangs under the values.

The builders are `detailsFix` (status, `detailsWhere`, `Do` from `fixSteps` and the
Resolution, `detailsRun`, `detailsRepro`, Effect, Warning), `detailsChange`, `detailsWhy`, `detailsOutput` and
`detailsReferences`, each under 50 lines. The Fix block is written in `ColorText` alone
and its labels in `theme.DetailLabelStyle` (bold, `ColorText`): `ColorDim`, `ColorSubTitleFg`,
`ColorTitleFg` and `ColorWarn` fell under 4.5:1 on several shipped themes, so the word
`Warning:` carries the warning, not a colour. The measure is frozen in
`docs/measurements/2026-11-23-sec-detail-contrast.md`; DEVDESK-764 then raised `ColorDim`, `ColorSubTitleFg` and
`ColorWarn` to 4.5:1 (`docs/measurements/2026-11-24-theme-text-contrast.md`), `ColorTitleFg` still falls under on four.
`DetailLabelStyle` is declared twice in `theme/styles.go` (the var and the rebuild in
`ApplyTheme`), like every style, or it keeps the default theme's colours.

**Display only.** `shortPaths(text, target)` removes `<target>/` and the container
mount `/scan/` from the title, the Message and the File, folds a path under HOME to
`~/`, and ignores a target that is not an absolute path (an image reference). The
finding keeps its text, the scan cache is untouched, and
`scan.renderFailure` still writes the absolute paths, which is what the cache holds. The title is `oneLine`: the first line, cut with `theme.Ellipsis`. The Message is
`cappedLines`: wrapped at `min(width, 110)` cells, 8 lines at most, then `… N more
lines` (wrapped lines, not source lines). A Message equal to the title or to the
description is not repeated. Widths are measured with `x/ansi`, as the viewport
does, never with the `runewidth`-based `theme` helpers.

**Steps and Repro in the detail (DEVDESK-752).** `fixSteps` puts `f.Steps` first, then the
steps it has always built; `hasGuidance` counts `Steps`, so a `HELM-LINT` finding with steps
and no Resolution is `Manual`, not `No guidance available` (a result cached before DEVDESK-752
still says the latter until it is scanned again). `detailsRepro` writes `Repro: $ <command>` under
`Run`, on one line cut with `theme.Ellipsis`, in `ColorText`, naming no key (Rule 134); when
`RanFrom` is `container` the line reads `Repro: none: the tool ran in a container, not on this
machine`, and with no `Repro` for any other reason there is no line. `reproCommand` is to the
`Repro` what `runCommand` is to the `FixCommand`: a `Repro` read back from a cache goes through
`scan.PlainWords` again at display time (only blanks are trimmed, so a trailing line break is
refused), and a finding that ran in a container has none whatever its cache says. `copyCommand`
is what `Y` copies: the command under `Run`, else the `Repro`, else the reason
(`reasonToolInContainer`, else `reasonNoCommand`); the header description stays `Copy cmd`.
DevDesk never runs either command: `reproCommand`, `copyCommand` and `detailsRepro` are roots of
`TestTheCopiedCommandIsNeverRun` in `never_run_guard_test.go`.

**The fix status.** `fixStatusOf(f, onDisk)` (`details_fix.go`) says it in words, in a closed
vocabulary, never in a colour or a key name (Rules 130, 134). Every label is one of the five
constants, or `Built-in fix unavailable: ` followed by a non-empty reason
(`TestEveryFixLabelIsInTheClosedVocabulary`):

| Finding | Label | Detail |
|---|---|---|
| misconfiguration, the target is an image (catalog rule or not) | `Cannot fix here` | `reasonFileNotOnDisk`, in the footer on `ctrl+o` |
| misconfiguration, catalog rule, the rule declines this instance | `Built-in fix unavailable: <reason>` | the `Declines` reason |
| misconfiguration, catalog rule, directory, no refusal | `Built-in fix available` | Effect = `rule.Title`, Warning = `rule.Warning` |
| misconfiguration, no catalog rule, some guidance (`MissingFor`, Resolution or FixCommand) | `Manual` | Do = the missing text, then the Resolution |
| misconfiguration, no catalog rule, no guidance | `No guidance available` | |
| vulnerability with `FixedIn` | `Manual` | Effect = `Fixed in <version>` |
| vulnerability without | `No fix published` | |
| secret, license, CI | `Manual` with guidance, else `No guidance available` | |

A misconfiguration's status reads `misconfigFixAvailability` (extracted from `canFixMisconfig`),
so the status line, the `ctrl+o` shortcut and the footer refusal are one computation. The
invariants are tested: `Built-in fix available` holds exactly when `ctrl+o` is enabled in the
detail, and for `Built-in fix unavailable: R` and `Cannot fix here` the footer after `ctrl+o` is
exactly `R` and `reasonFileNotOnDisk` (`TestFixStatusAndTheShortcutAgree`,
`TestTheFooterAfterCtrlOSaysTheReasonOfTheFixLine`). A vulnerability with a `FixedIn` is
`Manual` because the vocabulary has no "fix available"; DEVDESK-750's `Fix available`,
`No fix available`, `No built-in fix`, `No built-in fix here` and `No built-in fix for this instance`
are gone.

**Command or sentence.** `scan.IsFixInstruction(f)` says whether `FixCommand` is the
`Update <pkg> to <version>` sentence written for an ecosystem with no known command
(`fixInstruction`, same bytes as before: the cache is unchanged). `fixAction` shows a
command as `Run: <cmd>` and a sentence as a step under `Do`. `runCommand(f)` is the one
computation behind the `Run` line and `Y`: the trimmed `FixCommand` when `fixAction` says `Run`
and it is plain words (`scan.PlainWords`, moved from the detail so the scan and the detail agree on one definition), `("", false)` otherwise. It refuses a line break, any control
character (`unicode.IsControl`: an escape sequence, a tab, a carriage return, a NUL), any character
with no visible form or a blank other than a single space (`!unicode.IsPrint`: no-break space,
zero-width and right-to-left marks, line separator) and any shell metacharacter
(`shellMeta`: `; | & $ ` < > ( ) \ ' " { } * ? ! #`). The list is a second defense for a command that
did not come through `scan.FixCommand`, such as one read from a cache written by another build;
`TestRunCommandRefusesWhatAShellOrATerminalReadsAsMoreThanWords` holds its cases. A refused command
is not lost: `fixSteps` puts its text under `Do` like a sentence (control characters removed, see
below), `Y` is greyed with `reasonNoCommand`, and there is no `Run` line. The screen cuts the `Run`
line to the width of the column while `Y` copies all of it, which is why a tail could hide there
before this check.

**Scanner text on screen.** `normalizeText` and `oneLine` (`details_text.go`) go through
`withoutControlSpace`: an escape sequence (CSI, OSC) is removed whole with `ansi.Strip`, a tab
becomes four spaces, and every other control character (C0, C1, `\r`), line and paragraph separator
and format character (bidi and zero-width marks; the two joiners stay for emoji) is dropped. The line
feed stays for `normalizeText`. Nothing a scanner wrote can set the window title or reorder the text
(`TestNoScannerFieldReachesTheScreenWithAnEscapeSequence`).

**Actions from the detail (DEVDESK-751).** Six keys, the same for every finding, in this order:
`esc Back`, `W Open ref`, `enter Open file`, `ctrl+o Apply fix`, `Y Copy cmd`, `X Exclude`
(`detailsShortcuts`, `header.go`). The descriptions are at most ten cells: at 80 columns the
shortcut column is `78 - 19 (info) - 40 (logo) = 19` cells wide, `<ctrl+o>` takes nine of them, and
seven rows leave room for six entries beside `ctrl+p Commands` (`TestTheDetailHeaderHoldsItsSixKeysAtEveryWidth`
in `internal/app`). There is no `O`: `enter` opens the viewer, which has it. Each key is greyed,
never removed (Rule 130), by one `shortcut.Availability` that the header and the handler both read,
and a refused key puts its reason in the footer at level Warn and opens nothing. None of the
availabilities reads the disk, so a header redraw does no I/O.

| Key | Availability | Reasons | Does |
|---|---|---|---|
| `enter` | `canOpenFindingFile` (`findingFilePath`) | `reasonNoFile`, `reasonFileOutsideTarget`, `reasonFileNotOnDisk` | in the Cmd, `staysInside` follows the links, then `uiviewer.OpenRequestMsg{Source: viewer.NewFileSource(path)}`; the viewer reports a missing file. A link that leaves the target gives `FindingFileRefusedMsg` and a Warn with `reasonFileLinkOutsideTarget` |
| `ctrl+o` | `canFixMisconfig` | `reasonNotMisconfigTab`, `reasonFileNotOnDisk`, the `Declines` reason, `noFixReason`, and from the stored preview the reason it declined with or `reasonPreviewStale` | `prepareMisconfigFix`: the Misconfigurations tab's preview, confirmation (default No), write and re-scan |
| `Y` | `canCopyFixCommand` (`copyCommand`: `runCommand`, else `reproCommand`) | `reasonNoCommand`, `reasonToolInContainer` | `writeClipboard(command)` in the Cmd, then `FixCommandCopiedMsg` |
| `X` | `canExclude` | `reasonNotASecret`, `reasonNotGitleaks` | `handleIgnoreSecret`: the confirmation of the results state, byte for byte |

`subjectFinding()` is what these actions act on: the finding on screen in the details state
(`selectedFinding`), the selected row in the results state. The detail never goes back through
`findingsTable.Selected()`, because a re-scan puts the table back at the top
(`setResult` runs `updateFindingsTable`, which runs `GotoTop`). In the detail the active tab is
the one the finding was opened from, so the tab checks of `canFixMisconfig` and `canExclude` stay
true to it. `ctrl+o` is a declared exception on the surface `security/details` (`app-shell.md`).
`reasonNotMisconfigTab` reads `Only misconfigurations have a built-in fix`, a wording that holds in
the detail as well as on a tab.

**Links.** `findingFilePath` is lexical (no I/O, so the header can call it on every frame): a
parent segment or an absolute path elsewhere is refused there. A link inside the target that points
outside it is only found by looking at the disk, so the Cmd of `enter` does it: `staysInside` applies
`filepath.EvalSymlinks` to the path and to the target and tests the relation again. A part of the
path that does not exist is resolved from its longest existing prefix, so a missing file still goes
to the viewer to report; a path that cannot be resolved for another reason (a permission) is not
refused, since the viewer cannot read it either. The viewer receives the finding's own path, not the
resolved one, so there is a window between the check and the open in which the link could be
swapped; closing it would need the viewer to open through a handle, which it does not.
`TestEnterRefusesAFileReachedThroughALinkThatLeavesTheTarget` holds the cases.

**`Y` copies and DevDesk never runs.** `Y` writes exactly `runCommand(f)` (no `$`, no newline, never
cut) through the `writeClipboard` seam in the Cmd, which takes a copy of the command (Rule 110). The
result is `FixCommandCopiedMsg{Command, Err}`: Info `Command copied to the clipboard`, or Error
`Failed to copy the command — check logs` with the cause only in the log (Rule 128). The seam is a
package variable that `TestMain` replaces with a function that panics; a test that copies installs its
recorder with `stubClipboard`, so no `t.Parallel` in the package. `TestTheCopiedCommandIsNeverRun`
(`never_run_guard_test.go`) parses the package's non-test files and fails on an `exec.Command*` whose
arguments mention `FixCommand` or `runCommand`, and on `os/exec` imported by the detail's files; its
limits are those of a static scan (an aliased import, a call through another package).

**After `ctrl+o`: re-scan and refresh.** Once the write succeeds the verification re-scan starts as a
job (`:jobs`, stoppable). While `misconfigVerifying.Target` is the target on screen, `status()` in the
details state returns `verifyingStatus()` (`Re-scanning to confirm the fix...`, `Activity: true`)
ahead of the scroll position, and `WantsBlink` follows it; the fix preparation (a file read and
`git status`) is not announced. The status ends with the verification: the verdict clears
`misconfigVerifying`, and so does an `InventoryScanFinishedMsg` with an error for that target
(`handleScanFinishedForFix`), which is how a re-scan that failed or was stopped with `K` reaches the
view, since it never reaches `verifyMisconfigCmd`. The failure itself is the footer error the inventory
already sets. A re-scan stopped while still queued, before it has a worker, sends no message and
leaves the status up; stopping the run in `:jobs` has the same effect. This is a known gap. `setResult` ends with `refreshDetails()`: the same finding
(`sameFinding`: Source, rule key, File, package, version, `instanceOf`; not the line, which the fix
moves) is shown again as the re-scan read it, or, when it is gone, the details close to the results.
`sameFinding` has two limits. Two findings of the same rule, file, package, version, `Title` and
`Message` cannot be told apart, so the detail follows the first one the re-scan lists. And the
`Message` is part of the identity (`instanceOf`): a fix that changes the scanner's wording of the same
finding makes it look gone, and the detail closes with the footer's verdict rather than showing the
reworded finding.
The reason is the footer message `handleMisconfigVerified` already sets: `... cleared in ...` (Info)
when the verdict is `Cleared`, `... still reported in ...` (Warn) otherwise. A verdict for another
target changes nothing. Everything happens in `Update` (Rule 110).

**The scroll position.** In the details state `status()` returns `Lines a-b of N`
(`scrollPosition`) when the content is taller than the viewport, read from the viewport on
every render: a `Status`, not a footer message, so it does not expire after 3 s
(Rule 128), and a warning still wins over it. The footer stays two lines (Rule 124).

**The File column.** The Misconfigurations tab has a `File` column
(`SizingContent`, 16 to 40 cells, `Optional`, `TruncateHead`, no `Less` and no `Search`:
the Title search already matches `f.File`). It is the last column, so it is the first dropped
on a narrow terminal, and a long path keeps its end. `resizeFindings` hides it on the other
tabs with `SetColumnHidden` (`ui-components.md`). The cell is plain text (Rule 122):
`shortPaths(f.File, "")`. The table's columns are built once, before any result
exists, so the cell does not know the scanned target (the detail does, through
`Model.scanTarget`): it shortens a path under `/scan/`, leaves a relative path as it is
(Trivy reports relative paths) and folds any other absolute path under `~`. An absolute
`File` under the scanned directory therefore reads `~/repo/k/x.yaml` in the table and
`k/x.yaml` in the detail. Giving the cell the target would need the datatable to swap its
columns after construction; not worth it for a path Trivy does not emit.

**Limits of `shortPaths`.** Only POSIX paths starting with `/` are recognised: a
Windows path (`C:\repo\x`) is left as it is. A path containing a space is cut at its first
space, so what follows the space is not shortened. `dropBlankLines` (the Message) removes
every blank line, so it also drops the paragraph breaks of a Message that is not a stderr.
`oneLine` (the ID and the title) and `normalizeText` turn a tab into four spaces and drop
carriage returns before measuring: `x/ansi` counts a tab as no cell while lipgloss renders
it as four, so a tab-separated title used to span far past the viewport.

### Fixing a misconfiguration in place — the catalog (§3.78, phase B)

`internal/remediation/misconfig.go` holds a **deliberately finite** catalog of
rules this application fixes on its own. `FixFor(finding)` returns a `Rule`, and
`Rule.Fix(content, finding)` returns either `patch.Edit`s or **a reason for
declining**. Declining is a first-class answer: an absence sends the user to the
agent path, which works, where a doubtful edit sends them to a diff they have to
second-guess.

Ids are matched through `ruleKey`, which reduces `AVD-DS-0002` and `DS002` to
one key. Trivy uses both spellings in different fields, and matching only one
would leave the catalog silently inert the day the other reached a `Finding`.

The one rule today is the root user. It inserts the `adduser` block before the
final stage's first `CMD`/`ENTRYPOINT` — after it, the `USER` would change
nothing — and switches to the account it just created. A bare `USER 10001` is
*not* what it emits: that uid has no passwd entry, so anything asking the system
who it is degrades at run time, far from the edit. The flags are Debian's, so a
base whose distribution cannot be identified is declined; Alpine is a known gap,
not an oversight.

**`ctrl+o` is one key with one verb — write the file — and the object is the
tab's.** On the Remediation tab it writes a base image, on the Misconfigurations
tab a built-in fix; the label in the shortcut column changes with it, and
everywhere else the refusal names the tab it belongs to (Rule 130). The
confirmation shows **the diff itself** rather than a summary: a block insertion
has no one-line form that conveys what will land in the file.

**A written file is not a fixed one, and the write starts the scan that decides**
(phase B3). The finding on screen was measured before the edit, so the catalog's
own confidence is worth nothing: the verdict comes from a re-scan, exactly as a
base image bump is judged by re-scanning the candidate rather than by trusting
the tag. It is binary — the AVD id is reported for that file, or it is not — and
the comparison goes through `remediation.RuleKey`, since a match that missed
Trivy's other spelling would report every fix as successful.

**The verdict is about the occurrence that was fixed** (§3.80). A Deployment
with two containers is reported for `KSV-0001` twice in one file, and a fix
edits one of them; judged on the rule and the file alone, the untouched one
would read as the fix having failed. `holdsRule` also compares `instanceOf` —
the finding's `Title` and `Message`, which Trivy (`Container 'api' of …`) and
kubeconform (`Deployment/web: …`) make specific — and never the line, which the
fix itself moves.

**A fix that clears a whole pod is judged by scope (DEVDESK-688).** One seccomp
edit closes KSV-0030 and KSV-0104 for every container of the pod, so judging
one occurrence would be wrong in both directions: KSV-0030 has the same
`instanceOf` for every container of the file, and a KSV-0104 names one
container. A rule can declare `Rule.WorkloadRules` (the ids its edit clears for
the pod; nil for every other rule, which keeps `holdsRule` unchanged).
`Rule.ScopeOf(updated, edits)` then returns a `remediation.Scope{Rules, Line,
EndLine}`: the rules, and the lines of the document the first edit lands in, read
in the **updated** content (`k8s.DocumentSpan`, first to last line of the
document). `prepareMisconfigFixCmd` stores it in `MisconfigFixPreparedMsg`, and it
travels through `misconfigFindingRef`, `MisconfigFixWrittenMsg` and
`misconfigVerify`. `stillReported(result, v)` returns the ids of `Scope.Rules`
that the re-scan still reports in the same file at a line inside the scope (a
finding with no line, `Line <= 0`, counts as inside: the safe side); with
no scope it is `holdsRule`. So a finding of another container of the same pod
counts, and one of another workload of the file does not. If the lines cannot be
computed (`0, 0`) the whole file is read: at worst a "still reported" that is
wrong, never a "fixed" that was not measured. `MisconfigVerifiedMsg` gained
`Scope` and `Still`. The verdict reads `KSV-0030 and KSV-0104 cleared for the
whole pod in <file> — confirmed by a re-scan`, or `<ids still found> still
reported in <file> after the fix` (Warn). Limit: if the file changes between the
write and the re-scan, the lines may no longer match the workload; this is the
same class of limit as the instance comparison. The re-scan judges what Trivy
reads, not whether the workload still runs.

#### Kubernetes manifests in the catalog (§3.80)

Three rules, in `internal/remediation/k8s.go`, and they only ever touch a
finding whose `IaCType` is `kubernetes` — a Helm template or a Kustomize
overlay is declined, since the file the finding names is not the YAML that was
evaluated.

| Rule | Edit |
|---|---|
| `KSV-0017` privileged | `privileged: true` → `false` |
| `KSV-0001` allowPrivilegeEscalation | `true` → `false`; when absent, a line inserted in the container's `securityContext`, or a `securityContext` block inserted in the container |
| `KSV-0008` hostIPC, `KSV-0009` hostNetwork, `KSV-0010` hostPID | `true` → `false` on the pod spec (DEVDESK-687), see below |
| `KSV-0030`, `KSV-0104` seccomp | `securityContext.seccompProfile.type: RuntimeDefault` inserted on the pod spec (DEVDESK-688), see below |
| `K8S-API-REMOVED` | the `apiVersion` renamed, **only** for the kinds the deprecation guide marks "No notable changes" (CronJob, RBAC, storage, Lease, IngressClass, PriorityClass, RuntimeClass, APIService, CSIStorageCapacity) |

The edits are still byte ranges: `internal/k8s` turns yaml.v3's node positions
(line, and a column counted in **characters**) into offsets, so comments,
anchors and the file's line endings survive, and nothing is re-serialised. An
insertion goes above a key that begins its own line, at that key's indentation
— never above the key on a `- name:` line, which would land outside the
container. The container is found by the name in Trivy's message, inside the
document and the lines the finding reported; a file that no longer matches is
declined as stale.

**Host namespaces (DEVDESK-687).** The three fields are on the pod, not on a
container, and Trivy words the path as `spec.template.spec.<field>` even for a
Pod, so the fix finds the pod spec through `k8s.PodSpecs(DocumentAt(f.Line))`
(by kind) and not through `reportedContainer`. It is a one-token swap, and
`podSpecFlag` first refuses a stale finding (`ReasonWorkloadChanged`): the
document found at `f.Line` must be the workload the message names (Trivy words
it `Pod 'all' should not set …`, kind then `metadata.name`, checked against
`testdata/pss/trivy-0.76.2.json`), and its pod spec must start within
`[f.Line, f.EndLine]` (no upper bound when `EndLine` is 0). A message that names
no workload gives nothing to compare, so it is refused too. Then it declines
what it cannot place exactly: a pod spec or value that a
YAML alias or an aliased anchor shares (`ReasonSharedByAlias`), a key written
twice, a key written as an alias (`*k : false` with `&k hostNetwork`, which may
stand for the field) or a field that may come from a `<<` merge
(`ReasonAmbiguousField`), a
field that is not `true` any more (`ReasonHostFieldNotTrue`), and a quoted,
tagged or non-`true` spelling (`ReasonNotPlainBoolean`). The three catalog
entries carry `Rule.Warning` ("reverses an explicit choice … node agents"),
which `prepareMisconfigFixCmd` puts in the confirmation body above the diff; a
DaemonSet is offered like any other kind. The KSV-0017 and KSV-0001 fixes do
not have these guards yet (they read the container through `k8s.Entry`, which
follows aliases).

Two declines are the API server's own validation rather than caution:
`allowPrivilegeEscalation: false` is refused on a privileged container or one
adding `CAP_SYS_ADMIN`, so the fix would pass Trivy's rule and produce a
manifest nobody can apply. Left out entirely, for §3.78's `USER 1000` reason:
`runAsNonRoot`, `readOnlyRootFilesystem` and dropping `ALL` capabilities pass
their rule and can stop the container from starting. Resource limits have no
universal value.

**Seccomp (DEVDESK-688).** `KSV-0030` and `KSV-0104` share one fix,
`fixSeccomp` (`internal/remediation/k8s_seccomp.go`): one
`securityContext.seccompProfile.type: RuntimeDefault` on the **pod spec**, which
covers every container of the pod, init containers included. Container level is
never written. The pod spec is found as for the host namespaces
(`locatePodSpec`, then `podSpecEntry`, the two halves `podSpecFlag` was split
into; a field the pod spec does not set is no longer a refusal of
`podSpecEntry`, it comes back as `nil, nil, ""`, which is the normal case here).

*Insertion.* `insertBelowKey` inserts whole lines at the start of the line after
the parent key, never above its first child: a comment written above that child
stays on it, and the insertion never falls at the end of a file without a final
newline. The indentation is the one of the first child key
(`k8s.OwnLineIndent`); one nesting level is the file's own step,
`k8s.IndentStep(key, value)` (the column of the first child minus the column of
the key, block mapping only), so a file indented by 4 spaces gets 4. The line
ending is the one of the key's line (`k8s.LineEndingAt`; the file's when that
line cannot be read), so a CRLF file keeps CRLF and a stray `\r\n` in an LF file
does not mix endings. Two shapes: no
`securityContext` on the pod, then three lines under `spec:` (`securityContext:`,
`seccompProfile:`, `type: RuntimeDefault`); a block `securityContext`, then two
lines under it, and its other keys are untouched. The edit is a single
insertion (`Old` empty), so the diff shows `+` lines only. `k8s.PodSpec` gained
`Key`, the key node of the pod spec (its line and column).

*Refusals* (nothing written, no confirmation). The checks run in this order:
`seccompTarget` (stale finding), `podSpecEntry` for `securityContext` (alias,
duplicate), then `seccompRefusal`:

| Case | Reason |
|---|---|
| a container, init or ephemeral, or the pod sets `Unconfined` | `ReasonSeccompUnconfined` |
| the same with `Localhost` | `ReasonSeccompLocalhost` |
| a `seccompProfile` with no `type`, or a type the fix does not know | `ReasonSeccompNoType` |
| a seccomp annotation (`seccomp.security.alpha.kubernetes.io/` family, per container or per pod) on the pod template metadata or the document's (`k8s.HasSeccompAnnotation`) | `ReasonSeccompAnnotation` |
| `spec.os.name: windows`, case ignored | `ReasonWindowsPod` |
| `securityContext` written inline (`{...}`) | `ReasonInlineMapping` |
| `securityContext:` null (empty, `~`, `null`) | `ReasonEmptySecurityContext` |
| pod spec or `securityContext` shared through an alias | `ReasonSharedByAlias` |
| a key written twice, an alias used as a key, or a `<<` merge key in the pod spec, its `securityContext`, a container or a container's `securityContext` | `ReasonAmbiguousField` |
| the pod already has `RuntimeDefault` | `ReasonSeccompAlreadySet` |
| stale finding | `ReasonWorkloadChanged`, `ReasonContainerNotFound` |

Staleness: KSV-0104 words its container and workload
(`container "b" of deployment "three" in "demo" namespace …`), so kind (case
ignored), `metadata.name` and the container inside `[Line, EndLine]` are
checked. KSV-0030 names nothing (the same message for every container and
workload), so the only check is that one container of the pod spec starts inside
the reported lines. This is weaker, and accepted: the fix re-reads the whole
pod for any seccomp setting, so the edit is right for the workload it lands in.
A pod where some containers already have `RuntimeDefault` and another has
nothing is **offered** the fix: the pod-level setting changes nothing for those
that have one. Merge keys are refused everywhere in this scope, because a
`seccompProfile` they bring would be invisible; some valid manifests are refused
for that.

*Declines and the grey key.* `Rule.Declines func(scan.Finding) string` is a
refusal the finding alone settles, so `canFixMisconfig` greys the key with it,
without reading the file (Rule 130). It is set only for the seccomp rules, and
`seccompDeclines` answers only for KSV-0104 with `SeccompOrigin == "unconfined"`,
with the text of `MissingFor(f)` (DEVDESK-689). Every other refusal needs the
file, so it shows at the press of the key, in the footer at the Warn level, with
no modal; in the finding detail the key is lit until the preview answers
(DEVDESK-753, "The Change section"), which greys it with the reason of a refusal
the file settles. This is the same split as the host
namespaces. Widening `annotateSeccomp` to compute fixability at scan time was
rejected: a new `Finding` field in the cache and in the MCP `scan_result`, and a
value stale as soon as the file changes.

*Warning.* `Rule.Warning` (`seccompWarning`) is shown above the diff: `A workload
that ran without a seccomp filter may fail at run time under RuntimeDefault (a
blocked system call); the re-scan cannot detect that`. Trivy and the re-scan see
the manifest, not the behavior of the process; the safeguards are this text, the
modal that opens on No, and the user's version control.

*Limits.* Trivy does not read `ephemeralContainers`: a bare ephemeral container
fires nothing, and the re-scan cannot confirm anything about them. The fix does
read them, since `k8s.PodSpecs` lists them: an ephemeral `Unconfined` or
`Localhost` is refused, a bare one is covered by the pod setting. The checks
bundle can change the message formats and the annotation behavior
(`testdata/seccompfix/README.md` names the bundle the measures come from).
`k8s.SeccompTypeOf` is the exported read of one node's own
`securityContext.seccompProfile.type` (`SeccompType`, which also looks at the pod
and the annotation, is unchanged).

*Fixture.* `internal/remediation/testdata/seccompfix/` holds six manifests in
`before/` and the same files as the fix must write them in `after/` (two Pods in
one file; a CronJob at 4 spaces; a Pod in CRLF; a StatefulSet with a
`securityContext`; a Deployment of three containers; a Pod with an init
container), and the recorded Trivy 0.76.2 outputs of both
(`trivy-0.76.2-before.json`, `-after.json`; the recorded `after` has no
KSV-0030 or KSV-0104 left but the second Pod of `two-pods.yaml`).
`k8s_seccomp_trivy_test.go` applies the fix at each recorded finding and compares
the bytes; it needs no Trivy. It is separate from `testdata/pss/`, which
`TestThePodSecurityTableMatchesTrivy` reads.

Starting it on the user's behalf is acceptable because it is an ordinary job
(§3.58): it appears in `:jobs` labelled `verify fix`, and `K` stops it. A scan of
that target started from anywhere else answers the pending verification too —
the run that reports does not have to be the one the fix launched.

Three outcomes, and none of them is silent:

| | |
|---|---|
| the rule is gone | `Info`, and the new result replaces the one on screen — a footer saying "cleared" above a table still listing the rule would contradict itself |
| the rule survived its own fix | `Warn`. Not a failure: the file was written and the rule still fires, which is what the scan exists to find out |
| the result cannot be read | `Error`, logged |

### The Change section (DEVDESK-753)

The finding detail shows, under the Fix block and before `Why`, what the built-in fix would write, before
`ctrl+o` is pressed. The same computation feeds the section and the confirmation of `ctrl+o`, so what is shown
is what is written.

**One computation.** `computeMisconfigFix(target, finding, scannedAt)` (`misconfig_change.go`) is what
`prepareMisconfigFixCmd` used to do inline, and both Cmds call it: the preview of the detail
(`startChangePreview`, `details_change.go`) and the press of `ctrl+o`. Its pure part, `misconfigChangeOf`, takes
the rule, the relative path and the original bytes and returns `misconfigChange{File, Lines, Updated, Scope}`
without any I/O: `rule.Fix`, `patch.Rewrite`, `patch.Diff`, `changeLines`, `rule.ScopeOf`. The I/O part checks the
path lexically then through links, measures the files against the scan, reads the edited file and asks git
(`git.StateOf`, through `internal/git`, never `os/exec`). `MisconfigFixPreparedMsg.Lines` carries the formatted
diff next to the existing fields. `changeLines` drops the two header lines of `patch.Diff` (the file is named
by the label), indents `@@ line N @@` by two spaces so every line starts with `+`, `-` or a space, and runs each
line through `withoutControlSpace`: no ESC, OSC, bell, bidi mark or carriage return reaches the screen, while
`Updated` keeps the raw bytes that are written.

**State, kept by `Update` (Rule 110).** `Model.changePreview` holds `{Seq, Target, Finding, State, Prepared,
Failure}`; `previewSeq` numbers the requests and is never reset. `enter` on a finding calls `startChangePreview`,
which returns a Cmd only for a catalog rule on a directory that `misconfigFixAvailability` does not refuse
(never for a CVE, a secret, an image, a rule outside the catalog, or a refusal the finding alone settles) and
stores the state `previewPending`. The answer is a `ChangePreviewMsg{Seq, Target, Prepared}`; `handleChangePreview`
drops it unless the number, the target and `sameFinding` with the finding on screen all match, and unless the
detail is still open. `esc` resets the stored preview to its zero value, so a late answer finds no request. A
`WindowSizeMsg` starts nothing. The states:

| State | When | Section | `ctrl+o` |
|---|---|---|---|
| pending | asked, no answer yet | `Change: preparing the preview...`; footer `Preparing the change preview...` with the activity dot (`previewingStatus`, `WantsBlink` follows `status()`) | lit |
| ready | the change was computed | `Change: <file>`, the diff, `Git: <advice>` | lit |
| declined | the rule declines this instance, or the path is refused (outside the target, through a link) | `Change: none: DevDesk cannot write this fix` | greyed with the reason |
| expired | the file changed after the scan | `Change: stale preview: <file> changed after the scan`, no diff, no Git line | greyed with `reasonPreviewStale` |
| failed | unreadable, gone, rewrite error | `Change: preview failed: <file> cannot be read` (or `no longer exists`, or `the fix could not be computed — check logs`) | lit |

A failure puts `Could not preview the fix — check logs` in the footer at level Error, logs the cause, and never
shows `err.Error()` (`previewFailure` words the error). The detail stays usable: `W`, `enter` and scrolling work.
A failed preview leaves `ctrl+o` lit on purpose (H7): not knowing is not a no (Rule 130); the press computes the
fix again and reports its own error.

**One verdict, no disk read.** `previewVerdict(f)` is read by `canFixMisconfig` (the header and the handler of
`ctrl+o`) and by `fixStatus(f)` (the Fix line): for the stored preview of that same finding, expired and
declined give `Unavailable(reason)`, anything else is enabled. A finding other than the stored one, and any
state other than the detail, read the catalog alone. `fixStatus` turns a lit `Built-in fix available` into
`Built-in fix unavailable: <reason>` with the same reason the footer gives, so the Fix line, the grey key and the
footer after the press are one answer (`TestFixStatusAndTheShortcutAgreeOnAStoredPreview`).
`TestTheShortcutsAndTheFixLineReadNoDisk` removes the target directory and checks that `GetShortcuts`,
`canFixMisconfig`, `fixStatus` and the content do not change.

After a fix is written and the re-scan returns, `setResult` forgets the stored preview (the file was rewritten) and
`handleMisconfigVerified` asks again through `restartChangePreview` (also when the verdict has no result or could not
read it: the file was rewritten all the same), which also rebuilds the viewport content so the
section reads `preparing the preview...` rather than a diff of the previous content. `setResult` resets to the zero
value rather than to "pending": a pending state with no Cmd behind it would wait for ever.

**The section.** `detailsChange` is written in `ColorText` alone, the labels in `DetailLabelStyle`, like the Fix block:
the markers `+` and `-` carry the meaning, never a red and a green. A ready preview is `Change: <file>` (the file the
fix edits, which is the `.dockerignore` for the build-context rule), the first 8 rows of the diff each cut by `oneLine`
to the column, `… N more lines` when there are more (`moreLines`, in `ColorText`), then `Git: <gitAdvice>`, the modal's
own text. A cut row can hide the only difference (DS-0011 adds a `/` at the end of a long `COPY`); the confirmation
has the row whole. For a vulnerability with a fixed version the line is `Change: <pkg> <version> -> <fixed>`
(`versionDelta`: the version `scan.PickFixed` chooses, the whole `FixedIn` when it cannot choose, as the command
DevDesk offers does), and never a diff: DevDesk does not write lockfiles. Everything else (a CVE with no fixed version,
a secret, a licence, an image, Helm, kubeconform or render failures, a rule outside the catalog) reads
`Change: none: DevDesk cannot write this fix`. The first line is in a closed vocabulary
(`closedChange` in `details_change_test.go`, checked by `TestEveryRuleOfTheCatalogShowsItsChangeAtEveryWidth` and `TestTheSectionOfEachPreviewState`).

**Staleness.** The files the fix reads are measured against the end of the scan: a file whose modification time is
after `Result.EndTime` is refused with `reasonPreviewStale` (`The file changed after the scan — re-scan to preview the fix`),
`previewStale` being the comparison. Both the edited file and the finding's own file are checked (they differ for
the build-context rule). A zero `EndTime`, or no modification time, never makes a file stale. **Decision: `EndTime`, not
`StartTime`.** The plan (H2) proposed `StartTime` (`EndTime` when it is zero), stricter because a write during the
scan would count too; the criterion's own wording is the end of the scan, and that is what was built. A file written
while the scan was running and before it ended is therefore not flagged: a known gap. `patch.WriteIfUnchanged`
still guarantees that what is written is exactly what the confirmation showed. Limits of a time comparison: a tool
that restores modification times (`tar`, `rsync -t`), file systems with a one or two second granularity, clock skew on
a network file system.

**Hypotheses of the plan, as built.**

| | Hypothesis | Built as |
|---|---|---|
| H1 | 20 rules, not 22 | `remediation.catalog` has 20 keys (11 Dockerfile, 7 KSV, `BuildContextGitID`, `K8sAPIRemovedID`). `remediation.CatalogIDs()` lists them and the tests walk it, so the count of the criterion does not matter and a rule added without a fixture fails `TestEveryCatalogRuleHasAChangeFixture` |
| H2 | staleness threshold | see Staleness above: `EndTime`, not the plan's `StartTime` |
| H3 | the refusal is in the shared computation | so `ctrl+o` from the Misconfigurations tab is refused too, with the same Warn (see below) |
| H4 | a stale preview shows no diff | a diff computed on content the scan never read, with the scan's line numbers, may be wrong; the section says why, the modal is unreachable (the key is greyed) |
| H5 | the confirmation shows the same lines | the modal text is the rule's title, the warning, then `Lines` joined, then the file and its git advice; no `---`/`+++` header, `@@ line N @@` indented, ESC and OSC removed. The base-image modal of the Remediation tab is not touched |
| H6 | no loading state of its own | measured at about 1 ms without git and 4 ms with it (`docs/measurements/2026-11-23-sec-detail-change-preview.md`); the footer announcement was built anyway, since the computation reads the disk and starts `git` |
| H7 | a failed preview leaves `ctrl+o` lit | see the table above |

**What changes for `ctrl+o` on the Misconfigurations tab.** It goes through `computeMisconfigFix` too, so it gains
two refusals it did not have: a file whose modification time is after the end of the scan (`reasonPreviewStale`, a
Warn, nothing computed or written), and a path that reaches outside the target through a link
(`reasonFileLinkOutsideTarget`; a path that leaves it lexically gives `reasonFileOutsideTarget`). Before, `ctrl+o` could
write through a symlink that leaves the scanned directory, and on a file changed since the scan. The confirmation
text also changes format: the same formatted lines as the section, with control characters removed, where the raw
`patch.Diff` text (with its `---`/`+++` header) used to be shown and could carry an escape sequence from the file.

**What the detail trusts of the scanned tree, and what it does not (DEVDESK-753).** The scanned directory is not
trusted: the detail reads it when it opens, and `ctrl+o` writes into it.

- *Reading is typed and bounded* (`checkFile`, `readChecked`, `misconfig_change.go`). A file is declined, with a
  readable reason, when it is not a regular file (`reasonFileNotRegular`: a FIFO, a device, a directory) or is larger
  than `maxFixFileBytes` (1 MiB, `reasonFileTooLarge`). The check applies to the edited file and to the finding's own
  file (the build-context rule reads one and edits the other). A decline is a `previewDeclined`, like any refusal of the
  catalog. The type is checked on the path before anything is opened (opening a FIFO blocks until a writer comes), the
  file is then opened with `O_NONBLOCK` on Unix (`openNoBlock`, for a FIFO swapped in between), the same checks run on
  the descriptor, the read goes through `io.LimitReader` (`readBounded`, so a file that grew since the stat is cut), and
  the descriptor is measured again after the read: a size or modification time that moved is `reasonPreviewStale`.
  `Original` and `Updated` stay in the message, both for the write, so a preview holds at most twice the cap.
- *git reads run under the executor* (`internal/git`, GX-5: `git.StateOf` goes through `internal/gitexec` and its `Read`
  profile, since DEVDESK-753 only a `-c core.fsmonitor=false -c core.hooksPath=<os.DevNull>` of its own). Opening a detail
  in a repository with a trapped `.git/config` does not run its fsmonitor program, its hooks or its filter drivers, a read
  does not take the index lock, and the file is a path read literally (`TestStateOfRunsNothingTheRepositoryNames`,
  `TestStateOfReadsTheNameLiterally`). A folder of a repository is read through `gitexec.Locate`. `git.StateOf` runs under
  a 5 s timeout (`stateTimeout`); a timeout is an error, not "untracked". `Sync`, `Clone` and the status reads of the
  workspaces go through the same executor with their own profiles, and `F` no longer runs the hooks of the repository
  (`docs/architecture/workspaces.md`). A setting that names another program of a write (a clean/smudge filter on the
  checkout of `F`) is not covered by the profile.
- *Links are looked at twice.* `staysInside` refuses a path or a root that does not resolve for any reason other than
  "does not exist" (a loop of links, a permission), where it used to let it through. The write Cmd of `ctrl+o` calls it
  again right before `patch.WriteIfUnchanged` (`errLeavesTarget`, footer `Nothing was written to <file> — ...`): a link
  put in place between the confirmation and the write, to a file holding the same bytes, passes the content check and
  would have been written through. A small window remains between that check and the write itself.
- *Names and logs.* A file name comes from the repository: `shownName` (`withoutControlSpace`, on one line) is applied to
  it in the confirmation and in the footers of the write and the verdict. Logs carry the relative path and the cause
  only (`withoutPath` drops the operation and the absolute path of a `PathError` or `LinkError`).

### Group by fix — `g` on the CVE and Misconfigurations tabs (DEVDESK-754)

A scan of an image lists the same cause many times: three CVEs of one package are one move. `g` on the CVE tab
(and, since SC2, on the Misconfigurations tab, see below) swaps the body of the results from the findings table to **one row per cause**, and back. It is a display toggle
(a lowercase letter, declared in `keymap.localToggles` for `security/findings`), not a seventh tab: the tab bar
keeps its six tabs.

**The model.** `remediation.GroupAll` (pure, see "What can be fixed") returns one `Fix` per package and installed
version, fixed or not, with its `Members`; `cveGroups` (`fixgroup.go`) turns them into `fixGroup` rows: severity
(the worst of the members), `Subject` (the package, or the ID of a vulnerability that names no package),
`Change` (`1.1.1k -> 1.1.1w`; `1.2 -> abc or def` when the versions could not be ordered; `1.2 -> none`),
`Target`, `Status` (the closed vocabulary of `fixStatusOf`: `Manual` for a fixable CVE, `No fix published`
otherwise), `Command` and `Members`. `Command` is the `Fix.Command` only when `scan.PlainWords` accepts it, the
same gate as the detail's `Run` line: a group with a command that is not plain words has none, and `Y` says so.
The key of a group (`groupKey`: ecosystem, package, installed version, unfixed, position) is what a re-scan finds the
row again by. A vulnerability with no package is its own group (assumption: a CVE with no package name is its own
cause); `Fix.Position` (0 for a named package, else 1, 2, ... among the bare vulnerabilities of one ID, ecosystem and
version) keeps two of them, or one and a package named like its ID, from sharing a key. The scan's text shown in a
group (package, versions, candidates) goes through `visibleText` (`withoutControlSpace` on one line, DEVDESK-766) when
`cveGroups` builds the row, so the title, the footer sentence and the cells carry no escape sequence, control or bidi
mark, and each character removed is shown as `?` (`open?ssl`, `1.1.1?k -> 1.1.1w`): two packages that differ only by
an invisible character are two rows that do not look alike. The key keeps the raw name. Rows are ordered by worst severity, then number of CVEs, then package, then change.

**Fixable and the groups.** The header's `Fixable` is still `remediation.Summarize(...).Fixable()`, grouped or
not. The CVEs of the groups that are not `Unfixed` add up to it, and the CVEs of the `Unfixed` groups (`No fix
published`) to its `Unfixed` count: a group nobody can fix is said in words and never counted as fixable. Nothing
is ever marked done: a `fixGroup` has no such field, and a row shrinks or goes away only because a re-scan says
so.

**One table in the place of another.** `Model.groups` is a second `datatable.Model[fixGroup]` (`cveGroupColumns`:
Severity, Package, Change, CVEs, Fix, each with its `Sizing`; cells are plain text, only Severity is coloured and
it is also its word). `renderResultsView` returns `m.groups.View()` while `isGrouped()`, so the body is a table
with a header whatever it holds (Rule 139). The findings table is never touched by the switch (`updateFindingsTable`,
which calls `GotoTop`, is not called): its severity tokens, search query, sort and cursor are what the user left.
Severity tokens, the search (`/`), the tabs and `p` keep driving the findings table; the groups listed are the ones
with **at least one member the findings table shows** (`visibleGroups`), and each row's count is the whole group,
hidden members included, since one move closes them all. `.` and the cursor keys drive the groups table.
`refreshGroups` runs after every change of what the findings table shows (a token, the search typed or pasted, a tab switch, a
result) and keeps the cursor on its group by key, else at the nearest index.

**Going in and out.** In, the cursor is on the group of the selected finding (`groupIndexOf`). Out, the findings
cursor goes to the first visible member of the group under the cursor, else the finding that was selected, else the
same position (`nearestFinding`). The mode is `groupedTabs [tabCount]bool`, held per tab for the life of the view:
it survives a tab switch and reopening a result from the inventory. Only the CVE and Misconfigurations tabs group:
elsewhere `g` is greyed with `Group by fix covers the CVE and Misconfigurations tabs`, with `No vulnerability to
group` on a CVE tab with no CVE and with `No misconfiguration to group` on a Misconfigurations tab with none. In the grouped list it is never greyed, since it is the way back.

**The group level (`StateGroup`).** `enter` on a group opens a level of its own: the group's findings
(`groupTable`, the findings' columns minus File), all of them, filtered out or not. Four keys: `esc` Back, `enter`
Details, `Y` Copy cmd, `?` Help. `enter` there opens the same finding detail as from the flat table through
`openDetail(f, parent)`, which every way in uses and which sets `detailsParent`; `esc` in the detail, and
`refreshDetails` when a re-scan clears the finding, go back to `detailsParent` (the group, or the results). Tabs,
filters, the sort and the other actions do nothing one level down; `ctrl+o`, `space` and `S`, which act on one finding,
say `Open a finding's details to act on it` in the footer (Warn) instead of staying silent. The title names the group
(`Security Scanner (target) › openssl 1.1.1k -> 1.1.1w`); the header keeps its figures and in the grouped list also
says `View: Group by fix`.

**Keys.** `g` is the third entry of the results column (so it is among the seven that show at 80 columns, and `h`
moves out of them); its word is `Group by fix`, `List by finding` once on. `Y` is in the column on every tab, greyed
with `Copy the command from a group (g), or from a finding's detail` in the flat list. In the grouped list and the
group level it copies the group's command (`apk upgrade openssl`, `go get ...`) through `writeClipboard`, whole, from
the Cmd (Rule 110), as the detail's `Y` does: DevDesk never runs it (`never_run_guard_test.go` covers the new
function: `copyGroupCommand` is a root of the copy path and `.Command` on a group or a `remediation.Fix` counts as reading the command). It is greyed `No fix is published for this group` for an unfixed
group, `This group has no command to run` for one with several candidate versions or a command that is not plain
words. `space`, `ctrl+o` and `S` act on one finding, so in the grouped list they are greyed and say `Open the group
to act on one finding`. The footer says what the selected group does, derived on every frame: `3 CVEs closed by one
move to 1.1.1w`, `No fix published for 2 CVEs`, or the count and the candidate versions when none is preferred; a
failed stage's error takes precedence.

**A re-scan is the only truth (AC5, AC7).** `setResult` (what a verification re-scan hands back) rebuilds the groups
from the new result (`groupsFollowResult`), then the group level by key (`refreshGroupLevel`: members read again, the
cursor kept on the finding the user was on; a group that is gone steps back to the grouped list), then the detail
(`refreshDetails`, which returns to the group or to the results). A result opened from the inventory starts with no
group level but keeps the mode.

**Limits.** `sameFinding` ignores the line, so two instances with the same
title and message in one file are one identity for the selection (the nearest finding may be the first of them).
The group's `Fix` word comes from `fixStatusOf`, the detail's from `m.fixStatus`, which also knows a stale preview:
a group may say `Built-in fix available` while its detail says unavailable.

**The Misconfigurations tab (SC2).** `misconfigGroups(findings, onDisk)` (`fixgroup_misconfig.go`) groups the
misconfigurations (`scan.Categorize`) by `groupKey{File, Rule, Fix, Reason}`: the raw `File` of the finding,
`remediation.RuleKey` of its ID (Trivy's `AVD-DS-0002` and `DS002` are one rule), the state of the built-in fix
(`fixStatusOf(f, onDisk)`, the same computation as the detail's Fix line and the `ctrl+o` greying) and, for a
declined fix only, its reason. Separate fields, never one joined string, so no file name and rule can collide. So
one rule in one file is one row however many instances, one rule in two files is two rows, an instance the fix
declines and one it accepts are two rows, and two instances declined for different reasons are two rows
(`groupMisconfigs` takes the status function so a test can give it reasons the catalog never produces). On an image
(`onDisk` false) every row says `Cannot fix here`; its findings name no file, the File column says `(image)`, and
the rows are per rule. A finding with no file on a directory target says `(no file)`: `(image)` is said of images only
(`fileSubject(file, onDisk)`). `Subject` is the file as shown (`shortPaths`, `visibleText`), `Rule` the smallest ID
among the members (`visibleText`; one group can mix `AVD-DS-0002` and `DS002`, and the scan order must not pick), the severity the worst of the members. Order: worst severity, most findings, file, rule, state
of the fix; it reads the key, never the order of the scan. `Command` is set only when every member has the same
`runCommand` (plain words, `scan.PlainWords`); a Misconfigurations group is never `Unfixed` and is not counted in
`Fixable`. `fixStatus.Label()` renders `Built-in fix unavailable` bare, never with a dangling colon, when the reason
is empty.

**Names that look alike (DEVDESK-766).** The key holds the raw file, the row shows a cleaned one, so two files could
show the same name. `visibleText` (`details_text.go`, a pure function) is `inlineText` that puts `?` in place of every
character the cleaning removes: a bidi mark (U+202E), a zero-width mark (U+200B), any other format, control or
line-separator character, and an escape sequence (one `?` for the whole sequence); `Docker\u200bfile` shows as
`Docker?file`, with or without a neighbor. The joiners U+200C and U+200D stay, a tab or a line feed is whitespace and not
a removed character, and a name that needed no cleaning is shown exactly as before (no mark, same width). The mark
is display only: `Subject` and `Rule` carry it, the key and `Members` keep the raw name, so a re-scan finds the group by
the raw name and `enter` opens the right one. Two files that still show the same `Subject` (paths folded to one name by
`shortPaths`, such as `Dockerfile` and `/scan/Dockerfile`; two names whose removed characters all became `?`) are told
apart by `numberAlikeSubjects`: the file whose raw name is the shown name keeps it, the others get ` (2)`, ` (3)` in raw
name order, so a reversed scan lists the same rows. Several rules in one file are one file and take no suffix. The CVE
list uses the same `visibleText` through `displaySafe`; it has no suffix: its `Change`, `Target` and the CVE count are
what tell two packages apart, and two ecosystems with the same package name, version and target still show alike
(not covered).

The columns (`misconfigGroupColumns`, each with its `Sizing`): Severity (fixed 10), File (content 14..40, head
truncated, so the end of a path stays), Rule (content 10..24), Findings (fixed 8, a plain number: `ctrl+o` fixes one
finding at a time, so nothing says closed, fixed or done) and Fix (content, optional, the rest of the width; the
declined label carries its reason). `Model.groups` holds the table of the active tab: `ensureGroupsTable` builds it
again with the tab's columns when the tab it was built for (`groupsTab`) is not the one on screen, on a tab switch and
on a new result; its sort and cursor start over there, as the findings table's do. `groupedTabs` is per tab, so the two
tabs group independently. The Pod Security filter (`p`), the severity tokens and the search still drive the findings
table and the groups follow (`togglePSS` calls `refreshGroups`); the filter is dropped on leaving the tab, and the
groups with it.

In the grouped list `canFixMisconfig` refuses with `Open the group to act on one finding`: it reads the findings
table's selection, which is not what the user is looking at. The footer says `3 findings, Built-in fix available`
(count, then the Fix label). `enter` opens the group level; `enter` there opens the same detail, and `ctrl+o` in it is
the flat path's: same confirmation, same write, same verification re-scan. `handleMisconfigVerified` swaps the
result in (`setResult`): the group is rebuilt by key and the detail goes back to the group, or the group disappears
and the user is back in the grouped list. `Y` copies the group's command when it has one, else is greyed with `This
group has no command to run`.

### The Pod Security profile of a finding (DEVDESK-686)

Trivy anchors the Kubernetes rules that implement the Pod Security Standards
(PSS) to a profile: the first `References` entry that points at
`kubernetes.io/docs/concepts/security/pod-security-standards/` ends in
`#baseline` or `#restricted`. DevDesk shows that profile on every such finding
and lets the user hide, on the Misconfigurations tab, what the profile it aims at
does not require. It labels and filters; it fixes nothing, and Trivy stays the
only source of findings.

**The table.** `internal/remediation/pss.go` holds `pssProfiles`, a map from
`RuleKey` to `Profile`, written by hand. `PodSecurity(finding)` returns the
profile and whether the finding is a Pod Security one. It answers `false` for
anything that is not a Trivy misconfiguration (`Source` is not
`SourceTrivyMisconfig`), so kubeconform and build-context findings never get a
profile.

| Profile | Rules |
|---|---|
| `baseline` | KSV-0002, 0008, 0009, 0010, 0017, 0022, 0023, 0024, 0025, 0026, 0027, 0103, 0104 |
| `restricted` | KSV-0001, 0012, 0028, 0030, 0105, 0106, 0121 |

`restricted` includes `baseline`: `Profile.Covers` says a target `restricted`
requires both, and a target `baseline` only itself. KSV-0121 (forbidden volume
types) is in the table although no earlier list of the rules named it.

A rule the table lacks falls back on the anchor: `pssAnchor` reads the profile
out of `References`, and the result carries `FromTrivy` (the label says
`(from Trivy, no fix)`). This keeps a rule added by a newer check bundle visible
until the table catches up.

`TestThePodSecurityTableMatchesTrivy` compares the table with a recorded Trivy
output (`internal/remediation/testdata/pss/`, with a README naming the command,
the Trivy version and the check bundle digest). It fails both ways: a table entry
the output lacks, and an anchored rule the table lacks. It does not read Trivy's
anchors at run time as the single source: the table is maintained by hand.

**KSV-0104 is the one rule the manifest decides.** Trivy anchors it `#baseline`,
but it fires for an explicit `seccompProfile: Unconfined` (baseline forbids it)
and for a missing seccomp profile (only `restricted` asks for one). The message
is the same text for both, and the reported span is the container's block, not
the `Unconfined` line. So the scan reads the manifest again:

- `annotateSeccomp` (`internal/scan/seccomp_origin.go`) runs after the
  misconfiguration stage, outside the scan lock, only for a **directory** target
  (an image has no manifest on disk), and only for `kubernetes` findings of
  KSV-0104. Each file is read and decoded once (`k8s.IndexDocuments`, however many
  findings point into it), through `os.Root` and under the same size bound as the
  Kubernetes fixes (`k8s.ReadManifestIn`: one open, the handle must be a regular
  file, the read itself is bounded; a FIFO is refused without blocking). The scan
  context stops the work between findings.
- `seccompOrigin` finds the document at the reported line, the container by the
  name in the message (`container "app"`, lower case and double quotes, unlike
  the other KSV messages) inside the reported lines, and asks
  `k8s.SeccompType` for the type in force, in Trivy's order: the container's
  `securityContext`, then the pod's, then the container's annotation.
  `Unconfined` gives `unconfined`; no type gives `absent`. When two containers
  (an init container and a container may share a name) match inside the
  reported lines, none is picked and the origin stays empty.
- The result is `Finding.SeccompOrigin` (`omitempty`). Anything the scan cannot
  confirm leaves it empty and logs `WARN [scan] seccomp origin: …`: the file
  changed since Trivy read it, the container is not at the reported lines, the
  path leaves the scanned directory, a read error. The scan never fails on it.

`PodSecurity` then reads it: `absent` makes the profile `restricted`;
`unconfined` and empty stay `baseline`. The table applies to a cached result too
(the profile comes from the rule id); only the KSV-0104 distinction needs a new
scan.

**What the user sees** (`internal/ui/security/pss.go`).

- The Title cell on the Misconfigurations tab starts with the label,
  `baseline · Privileged`, plain text (Rule 122), under every setting including
  `all`. The sort stays on the title; the search sees the label. The details
  show a `Pod Security:` line.
- `scan.pss_profile` (see `configuration.md`) is the target. `p` toggles a
  filter token of the tab's bar. The filter is off whenever the tab opens, and
  `switchTab` turns it off on the way in and out. Under `baseline` it hides the
  `restricted` findings; under `restricted` it hides nothing; a finding outside
  Pod Security is never hidden. `matchesSeverity` reads the four severity tokens
  only, so the filter token alone is not a severity choice.
- `p` is greyed with its reason (Rule 130) outside the Misconfigurations tab,
  under `all`, and under an invalid value.
- Under `baseline` or `restricted`, the header has a `Pod Security` entry:
  `baseline · filter off`, or `baseline · filter on · 3 hidden`. When the
  filter is on and no Pod Security finding remains, it adds
  `no violation detected by Trivy for baseline`. The count is made on the whole
  tab, before the severity filter and the search. The wording is what Trivy
  found, never "compliant".
- An invalid `scan.pss_profile` shows a footer warning on entering the tab, and
  nothing is hidden.

**Limits.**

- Trivy downloads its checks bundle independently of its own version. The table
  can drift from the bundle a machine has without the recorded output showing it;
  only recording it again detects that. The anchor fallback limits the effect.
- KSV-0117 (ports below 1024) and KSV-0119 (`NET_RAW`) link the standard without
  an anchor, so they name no profile: no label, never hidden, no `pss_profile` in
  `scan_result`. KSV-0005 has no link at all.
- KSV-0104 with an unknown origin (a result cached before this field, a file
  changed since the scan, a container not found) counts as `baseline`, so it is
  shown under the filter. Nothing is hidden without proof.
- KSV-0022 keeps the profile Trivy gives it, even where the rule is stricter than the standard.
- Trivy reads `containers` and `initContainers`, not `ephemeralContainers`; the
  seccomp read follows the findings Trivy reports.
- The label says which profile requires a rule. A scan with nothing hidden is
  not a statement that the manifest meets the profile.

### What a Pod Security refusal says (DEVDESK-689)

On the Misconfigurations tab, a Pod Security finding the catalog has no fix for
is refused with a text that says what the manifest is missing, instead of
`ReasonNoFixForRule`. `remediation.MissingFor(f)` (`internal/remediation/pss_missing.go`)
returns `(text, true)` or `("", false)`; `noFixReason` in
`internal/ui/security/misconfig_write.go` reads it, after `FixFor`, for both
`canFixMisconfig` (the reason of the greyed `ctrl+o`, one `Availability` for the
header and the handler, Rule 130) and `prepareMisconfigFixCmd`. Pressing the key
shows the text in the footer through `components.FooterMessage.Warn`
(`LevelWarning`, orange, for `FooterMsgDuration`): `prepareMisconfigFix` does it
for a refusal read from `canFixMisconfig`, and `handleMisconfigFixPrepared` does it
for the `errDeclined` the Cmd returns; nothing failed, so it is not an error. No
modal, no file touched, the same set of keys.

- Shape: `<id> (<profile>): <need> (no built-in fix)`, then ` — <detail>` when the
  rule has one, for example `KSV-0012 (restricted): set runAsNonRoot to true (no
  built-in fix) — on the pod, or on every container`. The profile is the one
  `PodSecurity` returns for that finding. The need (field and value) comes first
  because the footer keeps one line and `FooterMessage.View` cuts it with an
  ellipsis: at 80 columns the prefix takes 21 to 23, so the need has to fit in
  the rest and the detail is what may be cut.
  `TestTheRefusalKeepsItsFieldAndValueAt80Columns` renders the footer at 80
  columns for the 15 rules and the three origins of KSV-0104 and requires the
  field and the value to be visible. Keep a new need short for that reason.
- Rules with a text (`missingRules`): KSV-0103, 0022, 0023, 0024, 0002, 0025, 0026,
  0027, 0028, 0012, 0105, 0106, 0121, plus KSV-0030 and KSV-0104, which have a
  fix since DEVDESK-688; their text stays for the cases where that fix declines,
  and it is what greys the key of a KSV-0104 `unconfined` in advance
  (`Rule.Declines`, see the seccomp paragraph above). The other refusals of that
  fix read the file, so they reach the footer at the press of the key. Each field and
  value was read in the source of the Trivy check. KSV-0022 says Trivy's check is
  stricter than Pod Security. KSV-0025 also covers the second rule of its check
  (a `seLinuxOptions.role` or `user` key fails). KSV-0012 has no fix of its own:
  the text says where `runAsNonRoot` can be set, on the pod or on every
  container. KSV-0028 names `emptyDir` as an allowed type and `nfs` as a refused
  one. KSV-0002's need says "the AppArmor annotation"; the full key is in the
  detail, which an 80-column footer cuts.
- KSV-0104 depends on `SeccompOrigin`: `unconfined` names `Unconfined` and
  `RuntimeDefault`, `absent` names `RuntimeDefault`, an unknown origin names
  `seccompProfile` only.
- A rule whose profile comes from Trivy (`FromTrivy`, not in the table) gets a
  fallback that cites Trivy, the profile and the rule id, says DevDesk has no fix
  and no text, and points to the check's description in Trivy. It names no field.
- Rules with a fix (KSV-0017, 0001, 0008 to 0010) and anything that is not Pod
  Security give `("", false)`: the confirmation diff, or the generic refusal for
  another KSV rule, is what the user gets.

### The tab bar fits its window (DEVDESK-765)

The results view's six tabs (`CVE`, `Secrets`, `Licenses`, `Misconfig`, `CI`, `Remediation`) sit in one footer line,
`Model.renderTabs(width)`. Nothing downstream cuts that line: `theme.PadWithBg` only pads, and the router
(`App.Render`, `padFrame`) never crops, and one line as wide as the screen leaves every other line unpadded. The bar
therefore decides its own width. With every count it measures 82 cells at one digit (the Remediation count included
once the Dockerfiles are read), 88 at two and 94 at three; the window's floor is 80.

- **Room enough** (120, 175 columns): every tab carries its count, as before.
- **Room short** (the compact form): the counts of the tabs that are not open go, the names stay in full, the
  open tab keeps its count if it has one and takes a text marker, `>` (`compactOpenMarker`, an ASCII character
  on purpose: no font gap, one cell). The marker is there because the open tab may have no count to show:
  Remediation open before the Dockerfiles are discovered, at 80 columns with two-digit counts, gives a bar with
  no count at all, where bold and colour alone would mark the tab. The marker is local to the compact form
  (`theme.RenderTabs`, shared, is untouched) and the full bar has none. The widest compact bar is 66 cells, margin
  included, with a three-digit count, so there is no step that shortens a name.
- **Side effect at 80 columns.** The full bar is 79 cells while the Remediation tab has no count and 82 once
  discovery ends (`remediationTabCount`). With one-digit counts the bar therefore goes from full to compact at that
  moment at 80 columns: the inactive counts disappear at once and the marker appears. Accepted: the alternative is a
  bar wider than the window.
- There are always six tabs. `TestTheTabBarFitsTheWindow`, `TestTheTabBarKeepsSixNamedTabsAndTheOpenCount` and
  `TestTheTabBarHidesTheInactiveCountsWhenRoomIsShort`, `TestTheCompactTabBarMarksTheOpenTabWithoutStyle` and
  `TestTheCompactTabBarMarkerIsOnTheOpenTabOnly` (`tabbar_width_test.go`) measure the line at 80, 120 and 175
  columns with counts of 1, 12 and 123 on every tab; `TestGroupedViewFitsAtEveryWidth` and
  `TestMisconfigGroupedViewFitsAtEveryWidth` measure it again with the rest of the footer.

**The other tab rows and trails, not covered (possible overflow at 80 columns).** Only the `:sec` results bar
decides its own width. The rows below go through `theme.RenderTabs` with no width check; the first four are
variable-length trails and can overflow at 80 columns. None is fixed here: each is a separate story to open.

| Where | Row | Length |
|---|---|---|
| `internal/ui/workspaces/view.go` (`renderTabBar`, ~171-185) | breadcrumb: `home`, `navigationStack`, current directory | variable (depth and folder names); possible overflow |
| `internal/ui/forge/explorer/view.go` (`renderTabBar`) | breadcrumb: `home`, `navigationStack`, current group | variable (group names); possible overflow |
| `internal/ui/jobsview/view.go` (`renderBreadcrumb`) | `Runs`, run kind and label | variable (run label); possible overflow |
| `internal/ui/oci_resources/view.go` (`renderRegistryBreadcrumb`) | `Registries`, group alias | variable (alias); possible overflow |
| `internal/ui/oci_resources/view.go` (`renderTabBar`) | four fixed tabs | constant, well under 80 |

### The Remediation tab — base images, and the tags they could move to (§3.2, phase B)

The sixth tab of the results (`TabRemediation`, `internal/ui/security/remediation.go`)
is not a category of finding: it has no entry in `tabCategory` and its body is a
table of its own, so the findings table, its filter bar and its keys sit behind
it, unused. The keys that filter or open findings are refused on it with a
reason (`reasonFindingsOnly`) rather than reaching that table — a search opened
there would take the keyboard for a table nobody can see. `esc`, `tab` and
`ctrl+r` are not the tab's and work as everywhere. The set of shortcuts is the
same on every tab; `S` (Scan) is greyed off this one and the findings keys are
greyed on it (Rule 130).

**Opening the tab reads, `S` measures.** Opening it — once per result — reads
the Dockerfiles under the repository (`dockerfile.Find`, by name, bounded in
depth and count) and lists each base image's tags; that is cheap. Nothing is
scanned until `S`, which scans every image with no result, or one older than 24
hours, once each however many stages name it. A result stands for a day because
the vulnerability database moves daily and an older count is about another one.

Four packages, each with one job:

- `internal/patch` — `Rewrite` applies `Edit{Span, Old, New}` to bytes, `Diff`
  is what the user is shown, `WriteIfUnchanged` puts it on disk only if the file
  still holds what the edit was computed from. **It knows nothing about what it
  is editing**: it lived in `internal/dockerfile` and never read a Dockerfile,
  which is why §3.78 moved it out rather than writing a second copy for
  misconfigurations.
- `internal/dockerfile` — `Parse` reads the `FROM`s with the **byte range that
  spells each image**, so a later edit replaces those bytes and nothing else. An
  image that comes from a single `ARG` default is located at that default; one
  assembled from several pieces (`node:${V}-alpine`) resolves but is not
  editable. `FROM scratch` and a reference to an earlier stage are not images.
  Every stage is read: a CVE in a build stage can reach the image that ships.
- `internal/remediation` — `ParseRef` and `Candidates`, the tag policy: a
  candidate keeps the current tag's **variant** (alpine stays alpine) and its
  **precision** (`3.18` is offered `3.21`, not `3.21.1`, which would pin what it
  left floating), is strictly newer, and — under `scan.base_image_track`
  `same-line`, the default — stays on the same major. `next-major` also takes the
  smallest higher major that exists. When there is no candidate it says why. `Discover`
  walks it, asking the registry once per repository.
- `internal/oci` — `ListRegistryTags`, the one tag lister: Bearer flow, and it
  **follows `Link: rel="next"`** across pages. Docker Hub answers a whole list in
  one response when no page size is asked (9 125 tags for `library/node`), but a
  registry that caps a response would otherwise hide the newest tags.

A candidate is scanned with `Scanner.ScanRemoteImage`: `trivy image --image-src
remote`, the vulnerability stage only, never pulled into the engine, no engine
socket mounted in container mode. Its result goes to `remediation-scans.json`,
**a cache of its own**: the inventory drops an image the engine no longer holds
(`cache.ImageGone`), which a remote-scanned candidate never is, so its entry in
the shared image cache would be invisible to the inventory yet counted by
whatever reads the file without that filter. The file is written atomically
under a lock, since scans of several candidates finish together.

The scans are not in the jobs registry (`:jobs`): the tab keeps its own set of
images in flight and shows the footer dot itself, like the inventory's load. Trivy runs one
process at a time (`scan.trivySem`), so the scans queue there rather than in
parallel, and `max_concurrent_scans` does not apply to them.

The comparison is in **CRITICAL + HIGH**, against the image as written; only a
candidate scanned on the same day as the current image has a delta, because a
count from another database says nothing about a bump. A candidate is evidence,
not a verdict: the scan says the CVEs are gone, not that the application still
runs on the new base.

The **Update** column puts an arrow on a base image whose registry holds a newer
patch tag or new content behind the same tag (§3.88, `internal/imageupdate` —
see `network.md`). It compares with the digest the Dockerfile pins, or with the
image the engine holds under that name.

#### A floating tag (§3.79)

`Ref.Floats` is true for a reference with no digest whose tag carries no
version (`SplitTag` finds none): `latest`, an untagged reference (the implicit
latest), `main`, a codename such as `bookworm-slim`, a vendor tag rebuilt in
place (`dhi.io/node:dev`). `Entry.Floating` carries it to the tab, and the
reason is `remediation.ReasonFloating` — it no longer shares one sentence with a
digest-only reference, which has its own (`ReasonPinnedByDigest`) since pinned
content is the opposite of floating content.

What changes is the cache, not the table: `remediation-scans.json` is keyed by
the reference as written, and a floating reference never changes when the
registry replaces what it points to. So `refsToScan` ignores
`remediationFreshFor` for a floating image — `S` scans it again every time — and
the count shown until then is the last one, with its age in the Scanned column.
Nothing is written for it: rewriting it to `image:tag@sha256:…` would stop it
following upstream fixes, which is a pinning policy, not a remediation
(Dependabot and Renovate keep the two apart).

The detection is a reading of the tag, not a proof. A **versioned** tag rebuilt
in place — `alpine:3.20` moving to the next patch, a `dhi.io/python:3.13`
republished — is not floating here: it gets candidates as before and keeps the
24-hour window. Knowing it changed would take the registry's digest for the tag,
compared with the one the scan measured; that is not done.

### Writing the chosen bases — `space`, `enter`, `ctrl+o` (§3.2, phase C)

DevDesk proposes; it does not decide. `space` chooses the candidate under the
cursor for its stage — **only one that has been scanned**, since a bump is
proposed with its evidence — at most one per stage, and one that cannot be
edited in place (a reference assembled from several build args) is refused with
the parser's reason. Two stages that read one `ARG` are one place in the file:
choosing different bases for both is refused when the second is chosen, and
`patch.Rewrite` refuses it again as `ErrConflict`. `enter` opens the diff in
the viewer. `ctrl+o` writes.

**The diff of `enter` is the viewer's diff (DEVDESK-1045, D259).** The source is a `KindDiff`
(`remediation_diff.go`), so it has the colours, the two columns, the search and the keys of the git view's diff
(`viewer.md`); `a` is greyed. `patch.Unified` (`internal/patch/unified.go`) computes it from the same `normalize` and
`Rewrite` as the write: `diff --git`, `---`, `+++` headers, hunks `@@ -a,b +c,d @@` with 3 lines of context
(`UnifiedContext`), one separator row per file. It runs no git. It is cut at 20 000 lines or 1 MiB
(`diff truncated at N lines`); a choice that changes nothing gives an empty document and `No changes`. What the file
holds is drawn as text (`viewer.Visible`; a CRLF line ends in `␍`). The confirmation modals, here and on the
Misconfigurations tab, still read `patch.Diff`, whose output did not change. `TestTheRemediationDiffIsTheViewersDiff`
(`remediation_diff_guard_test.go`) fails the suite if `internal/ui/security` draws, parses or computes a diff of its own.

`ctrl+o` never acts on the key alone. It computes the write first — every file
as it would become, and `git.StateOf` for each — and only then opens a
confirmation, whose default answer is No. The confirmation names each file, line
and change, and says what git will and will not be able to undo, because
"nothing is lost" is true of the ordinary case only:

| State of the file | What the confirmation says |
|---|---|
| tracked, clean | review with `git diff`, undo with `git checkout` |
| tracked, uncommitted changes | `git checkout` would discard them along with this edit |
| untracked or ignored | not tracked by git — the write cannot be undone with git |
| outside a repository | same |
| git could not be read | the write may not be undoable |

None of these blocks the write: the user decides, knowing. DevDesk makes no
commit, branch or push.

The write is `patch.Rewrite` — the bytes at the ranges `dockerfile.Parse`
located and nothing else, so comments, CRLF and a missing final newline
survive — through `WriteIfUnchanged`: the file must still hold **exactly** what
the diff was computed from (whole-content comparison, stronger than a hash), or
the write is refused with a footer error and nothing of that file is touched. It
goes through a temporary file and a rename in the same directory, keeps the
permission bits and follows a symbolic link to its target. Several files are
written one after the other, stopping at the first failure; each is whole or
absent, and the message says how many were written before it. A reference pinned
by digest loses the pin, which the confirmation says. A stage that reads its
image from an `ARG` has that ARG's default changed — a `--build-arg` on the
command line can still override it, which a file cannot show.

The write is **not exposed over MCP**: it is a gesture of the user in the TUI,
and an agent has its own tools for editing a file.

### Image signatures — `internal/trust` and the cosign verifier (§3.82)

Whether an image's content is the one its publisher released — a question no
CVE scan answers, since a tag republished with altered content shows nothing
catalogued. The decisions are §3.82's; this is where they live.

**`internal/trust` holds the policy and the decision, not the tool.** It
imports nothing of DevDesk's own:

| File | Holds |
|---|---|
| `rule.go` | `Rule`, `Source` (C user, B built-in, A continuity), `Mode` (key, keyless, `expect: none`), `Rule.Fingerprint` |
| `policy.go` | `~/.devdesk/trust.yaml`, **strict**: `KnownFields(true)`, `version: 1`, exactly one mode per rule, `notation:` refused, any error rejects the whole file |
| `match.go` | `Repository` (normalized, Docker Hub spelled out), `Lookup` — user rules first, then built-in, first match wins; `*` is one segment, a trailing `/**` any depth |
| `builtin.go` | B: distroless and Chainguard keyless, DHI in key mode with the **embedded** `keys/dhi-2.pub` |
| `verdict.go` | `Verdict` and `Decide` — §3.82's table, the only copy |
| `evaluate.go` | `Verifier`, `Evaluate` (pinned references only — a tag can move between check and use), `Continuity` |
| `cache.go` | `Cached` and `FileStore`, `~/.devdesk/cache/signature-verdicts.json` |

Three things the code does that are easy to undo by accident:

- **`trust` cannot import `internal/remediation` or `internal/cache`**: both
  import `internal/scan`, which implements `trust.Verifier`. So `Repository`
  re-reads a reference the way `remediation.ParseRef` does
  (`TestRepositoryAgreesWithRemediation` holds them in step), and the verdict
  cache lives in `trust`.
- **Continuity never believes an identity it read.** `Identities` returns
  *claims*; each is verified strictly on the image in use before being asked of
  the candidate. A permissive check passes on *one* valid signature, so a forged
  certificate next to the attacker's own valid signature would otherwise read as
  Verified (`TestContinuityNeverBelievesAClaimedIdentity`).
- **A Failed verdict is never cached**: under a user rule it blocks, and must
  not outlast the network coming back.

**`internal/scan/cosign.go` is the `Verifier`**, on the model of plumber:
`toolCmd`, the package `runner`, binary or container. Everything below was
measured on cosign v3.1.3 (§3.82, "Mesure"):

- **Only exit codes 0, 10, 11 are read as they are.** Keyless: any other code
  (1, 12…) goes through a permissive check — 0 is a mismatch, 10 unsigned,
  anything else a failure. 12 is not a mismatch: a signature blob the proxy
  would not serve gives 12 even when every identity is accepted.
- **Key mode fails closed**: every code but 0 and 11 is Unsigned. A wrong key
  exits 1 on the bundle format, the same as an unreachable registry, and there
  is no permissive check for a key. A tool that did not start, or a cancelled
  context, is still Failed — that is not an exit code.
- `--experimental-oci11` on every `verify` (DHI keeps its signature in the OCI
  referrers) and never on `download attestation`, which refuses it.
- **Credentials through the environment**, `COSIGN_REGISTRY_USERNAME` /
  `_PASSWORD`; a container gets `-e NAME` with the name alone.
- **A key is always a file DevDesk writes**, 0644 — the container's user is not
  its owner, and 0600 is refused (measured).
- `DefaultCosignImage` is **pinned by digest**: the verifier is the trust
  anchor. Bumping it means measuring the exit codes again.
- No TUF cache is mounted into the container: a fresh root is fetched each run
  (measured ~3 s, and 30 concurrent runs on an empty root all passed), which
  avoids a writable host mount the container's user could not write anyway.

**In the Remediation tab** (`remediation_signatures.go`), every image is
checked in the background once the candidates are known — `imagepull.Check`,
the pull's own sequence without the pull: the base against the rules alone, a
candidate also by continuity with the base's tag as the registry resolves it
now. The `Sig` column shows it; a `Block` greys `space` with the reason, and a
verdict landing after a choice releases it — or, under an open confirmation,
stops that image from being written. A `Warn` is repeated in the `ctrl+o`
confirmation. Four entries at a time (`signatureSlots`).

**In a scan** (`internal/scan/signature.go`), the stage `signature` runs with
the Misconfiguration category on a directory, unless `image_verification` is
`off` — the build-context stage's model, no tool ticked for it. Every `FROM` of
every Dockerfile `dockerfile.Find` returns, build stages included, each image
checked once with `trust.Check` against the rules alone. Only a proven
violation is a finding, `Source: signature`, anchored on the `FROM`:
`DEVDESK-SIG-001` (IdentityMismatch, CRITICAL), `DEVDESK-SIG-002` (Unsigned
under a rule, HIGH). A Failed that blocks — a user rule whose check could not
run — is the stage's error, once per image. `scan.SignatureDeps` is the one
production wiring (policy, cached cosign, the registry through the engine's
credentials); `imagepull.Default` builds on it, and `trust.Check` is the one
sequence, shared by the pull, the Remediation tab and this stage.

### Behind a proxy (DEVDESK-583)

A scanner that runs from an image receives the proxy variables of DevDesk's
process, forwarded by `containerRun.cmd` (`-e NAME` in argv, values in the child
environment). `network.md` ("Container scanners and the proxy") has the mechanism,
the loopback warning and the guard. What matters for scanning:

- **An image the user chose is trusted with the proxy.** `tool.Image` is
  configurable, and whatever image runs receives the proxy URL and its
  credentials, like any `docker run -e`. Point `tool.Image` only at images you
  trust.
- **Stderr redaction has limits.** `cliRunner.Run` and `waitErr` strip the proxy
  credentials from what a tool writes on stderr (streamed lines and the stored
  diagnostic). It does not remove:
  - a secret shorter than 4 bytes, except in the full value and in
    `user:password@` (a bare user name shorter than 4 bytes stays);
  - a secret split over two lines (redaction works line by line when streamed);
  - a token the tool prints in a query string it built itself;
  - a `Proxy-Authorization` header the tool prints encoded (base64).
- **The plumber token (DEVDESK-945, S9).** plumber's forge token (`GH_TOKEN`, or
  `GITLAB_TOKEN` on the GitLab path, `plumberTokenName`) used to be passed as
  `-e GH_TOKEN=<value>`, so it was readable by any local user through `ps` or
  `/proc/<pid>/cmdline` for the whole scan, and could reach audit logs. It now
  follows the proxy variables: `plumberArgs` writes `-e NAME` in `Flags` and
  `plumberTokenEnv` gives `containerRun.Env` the `NAME=value` entry, which
  `containerRun.cmd` appends to the child's environment. Neither argv, `String()`,
  `Loggable()`, `GetPlumberCommand` nor `plumberVerbatim` holds the value; an empty
  token declares nothing, and the shown command carries `-e GH_TOKEN` (a name is
  not a secret) without any value. A native plumber binary already got it through
  `cmd.Env` only (`plumberBinaryEnv`). Tests: `plumber_token_env_test.go`
  (canary token, exact argv and environment on Docker and Podman, the child's
  environment as the fake engine's journal records it). The static guard
  `TestNoSecretIsPutInAnArgv` (`internal/engineguard/secret_argv_guard_test.go`,
  `docs/architecture/network.md`, "Guard S9") keeps any other word list from
  carrying a `NAME=value` after `-e`.
- A loopback proxy cannot be reached from the container: DevDesk warns in the
  footer and forwards it unchanged.

## The security inventory

`:sec` opens on **everything the current context has scanned**, read from
`ImageScanCache` and `WorkspaceScanCache` — one `datatable` over images and
repositories, sorted by CRITICAL descending. The form it replaced asked two
questions already answered elsewhere: the options come from the configuration
view, and a target is either a known image or something under `workspaces_dir`.

| Key | Effect |
|---|---|
| `enter` | open the row's stored findings (Rule 126: reads the cache, never scans) |
| `S` | rescan the row, **overwriting** its entry |
| `A` | rescan every target; its confirmation carries a **purge** checkbox |
| `ctrl+r` | reload from the caches |

**A target is displayed folded and resolved whole.** An image shows its registry
prefix replaced by the configured alias (`nx/agent-base:1.0`), exactly as the
images tab does — `internal/ui/registryalias` is the adapter both call, and it
lives above `config` and `docker` because neither imports the other and neither
should. A repository still folds its home directory to `~`. Both foldings obey
one rule: **`scanTarget.Name` is the cache key and never moves.** It is what
`enter`, `S` and `A` resolve, and what `AddToGitleaksIgnore` writes into via
`m.targetPath` — hence `targetLabel` as a second field rather than a folding
applied in place, since an aliased reference names a directory that does not
exist. The alias rides on the row (`Display`), stamped by `setInventory` with the
row's activity (below), for the same two reasons: the rows arrive from a `Cmd`, and a
column function is built once in `New` and can reach neither.

The Target column therefore **sorts on the key and searches both names**: an
alias is a display name the user can rename, so sorting by it would move every
row of a registry the day they do, while a column showing one name and matching
only the other reads as a bug.

**Column 0 is the activity column** (DEVDESK-145, Rule 125): the kind glyph
below is the cell of a row at rest, and a dot replaces it while something
happens on the row (see "What the row says"). It is built by
`datatable.IndicatorColumn`.

**The kind glyph is a column of its own**, untitled and `datatable.IconColumnWidth`
wide, ahead of Target — the workspaces and containers shape, and what Rule 125
now requires of every icon-first table. It used to be `IconDocker + " " + name`
inside the Target cell, which spent two cells of the most disputed column in
the narrowest table on something that is not the name, and made a `SizingContent`
column measure the glyph along with it.

**And it is coloured by role** (§3.57): `IconRoleImage` against
`IconRoleRepository`, through `theme.IconStyle`. The repository takes the same
role `ws` and the explorer use — one object listed by three views, one colour.

An image takes the **highlight** rather than a third purple, and that is a
decision about this table specifically: `ColorPrimary` and `ColorSecondary` are
a mauve and a lavender one notch apart, and this column has exactly two values,
so it is the one place where they would sit on adjacent rows with nothing else
to separate them.

**The inventory runs its own scans.** With the options in the config there is
nothing to carry to whoever would run one — which is the only reason the
cross-view delegation exists. It writes to the same two caches, so a rescan here
and `S` in the images list are the same operation.

**The load reconciles: a target with nothing behind it is not listed.** A cache
outlives what it describes, and a deletion reaches it from four directions — `D`
on an image, `P`, `D` on a repository, and any `docker rmi` or `rm -rf` outside
the application, which no cascade can observe. One rule at the load covers all
four: an image absent from `docker image ls` and a repository path that is gone
are dropped from `InventoryLoadedMsg`.

Two things it deliberately does not do:

- **It never reads a failure as an absence.** `docker.ImageNames` returns a
  second value saying whether it could find out, and a failed enumeration keeps
  every image — a stopped daemon would otherwise empty the inventory, and on the
  dashboard, where nothing is listed row by row, it would read as `0 CRITICAL`:
  the one wrong answer nobody would question. `cache.RepositoryGone` tests
  `os.IsNotExist` and nothing else, so a permission error or an unmounted share
  keeps the row.
- **It hides, it does not delete.** The entry and its stored result stay on
  disk: a transient answer must not destroy a scan nobody asked to purge. `A`
  only rescans the rows that are there, so a hidden entry costs nothing while it
  waits. This covers a tag that moved too (DEVDESK-975, D240): an entry that
  records the ID of an image the name no longer designates is hidden the same
  way, and its result file stays.

**The rule belongs to the caches, not to any one reader.** There are three, and
`:sec` was only the loudest: `internal/mcp`'s `scan_inventory` had its own copy
of all of it, and the dashboard's `readPosture` — which sums the same two files
to fill the Repositories and Images trees — had none. So the dashboard counted
what the other two dropped. A repository deleted after its scan kept
contributing its CRITICALs to a box no other view could corroborate: `ws` lists
the disk and never showed it, `:sec` had already dropped it, and the one screen
announcing the number was the one you cannot drill into (D69).

One home each, and the split is by what the thing needs:

| | Where | Why there |
|---|---|---|
| `RepositoryGone(path)` | `internal/cache` | pure; `os.Stat` and `os.IsNotExist`, nothing else |
| `ImageGone(name, present, known)` | `internal/cache` | pure; the caller supplies the enumeration, so the cache stays daemon-free |
| `ImageStale(name, entry, present, known)` | `internal/cache` | pure; `ImageGone`, or the name now designates another image than the one the entry records (DEVDESK-975); the reader every view calls for an image entry |
| `ImageScanEntry.Describes(id)`, `LookupImageScan(entries, name, id)` | `internal/cache` | pure; the reader for a *listed* image (Images tab, registry browser, MCP `images_list`): the entry under the name if it records no ID or this one (an untagged name, `docker.IsUntaggedReference`, only if it records this one, and after the short ID, DEVDESK-1083), else the one under the short ID; `ImageSuperseded` hides an untagged-name entry whose image also has a short-ID entry from the readers that list every entry (`:sec`, the dashboard, MCP) |
| `docker.ImageNames()` | `internal/docker` | the daemon call, and the `(nil, false)` answer that keeps everything; it returns a `docker.ImageIndex` (see below) |

`docker.ImageIndex` is `map[string][]string`: every key an entry can be cached
under (a tag, `<none>`, a short ID) to the IDs of the local images it names. A
tag names one image, `<none>` may name several, so the rule below compares an
ID against a list, and it costs no engine call more than the set of names it
replaced (the same `image ls`).

`docker.ImageNames` is a package **var**, and that is the test seam all three
packages were each declaring for themselves: a test cannot pull an image, so
without it a reconciliation could only be asserted by checking that a fixture
happens to be absent, which it would pass for the wrong reason. `internal/mcp`
keeps a separate `listImages` seam because `images_list` projects the whole
`Image` — size, age, container count — and a set of names answers none of that.

The posture reconciles both families, and the asymmetry in *where* is
deliberate: `os.Stat` runs inside `readPosture`, because reading a path is the
same kind of act as reading the two cache files, while the daemon call is made
by the Cmd and passed in (Rule 110). That is also what makes `readPosture`
testable without touching the seam.

**A scan is read by the ID of the image, not by its name (DEVDESK-975, D240).** `G` on
the Images tab pulls the same tag again, and the tag then names another image;
the entry cached under `repo:tag` (and its result file) still describes the old
one. One rule, `cache.ImageStale`, is shared by every reader of an image entry
(the `:sec` inventory, the dashboard posture, the MCP `scan_inventory`,
`scan_result` and `images_list`): an entry is the scan of the image its name
designates when it records no ID (it cannot be told) or when its ID is one of
those the name covers now (`docker.SameImageID`: a full `sha256:` ID, the short
ID `image ls` prints and Podman's form without the prefix all match);
otherwise it is **stale** and hidden like an image that is gone. Nothing is
deleted: the entry and the result file stay. The `known` guard is unchanged: an
enumeration that failed hides nothing, so a stopped daemon never reads as
`0 CRITICAL`. A hidden image counts as unscanned (the dashboard's `unscanned`
goes up by one).

An entry written before OC-46, or by a rescan that could not read an ID, has
none, and the rule cannot tell its image: a build or scan date proves nothing.
Two writers close that gap. **`G` marks it** (`ClaimImageID`, below): just
before the pull the name designated `old.ID`, and once the pull changed the
image `G` writes that ID into the entry cached under the old name if it has
none (never overwrites one). **The rescan of `:sec` records the ID** of the image
it scans (read before the scan; an unreadable ID records none, and a recorded
ID is never replaced by nothing).

Limits, written down:

- An entry with no ID whose tag moved **outside DevDesk** (a `docker pull` in a
  terminal) cannot be detected.
- A `:sec` view already loaded reconciles at its next load (entry, `ctrl+r`);
  the dashboard at its next posture read.
- Untagged images still share the key `<none>`: the last scan wins.
- The orphan result files are never deleted.
- A valid scan can be hidden out of caution: the registry browser's remote scan
  records no ID and is marked at `G` although it may describe the new build, and
  a tag that moves during a `:sec` rescan hides that rescan (the ID is read
  before the scan).
- The cache index is rewritten whole by each Cmd, so a write that ends at the
  same moment as `G`'s mark can overwrite it; the entry then stays unmarked.

Three invariants, each with a test that fails without it:

- **The purge clears the counts, not the rows.** The rows *are* the list of what
  has been scanned; dropping them empties the view for the length of the scans
  and loses the targets on a close. A purged row prints `-`, not `0`.
- **A reload keeps an in-flight scan's marker.** The cache says nothing about a
  scan still running, so a refresh landing mid-rescan would clear the dot
  and leave the row looking settled. It holds because the state is read from the
  registry snapshot at every `setInventory`, not carried across the reload.
- **`InventoryScanFinishedMsg` is routed to the security view wherever the user
  is** (`app.routeToSecurityView`), the same reason `routeToOCIImagesView`
  exists. Everything else is forwarded to the active view only, and a lost
  completion leaves a row spinning for the life of the view.
- **"Nothing scanned yet" waits for the caches to answer** (`inventoryLoading`,
  D65). An empty table covers two opposite facts — both caches replied and there
  is nothing, or `loadInventoryCmd` is still in flight — and branching on
  `len(Items()) == 0` alone asserts the first about the second. The table stays
  on screen while it loads and the footer carries the shared activity dot (Rule 139).

**What the row says.** `setInventory` stamps each `scanTarget` with
`Activity` (`components.DescribeRow`, through `rowActivity`) and `ScanRunning`
(`scanRunning`), from the last `jobs.ChangedMsg`. The message carries the
router's `Context` (D100): a view built and not yet fed has an empty context,
which matches no run, and `enterView` feeds the snapshot on entry. Only the
**scan** kind is read (`secKinds`, D5): a sync failure in `ws` leaves the row
at its icon, a scan failure posed from `ws` or the OCI view shows here. The key
is `(KindScan, jobs.TargetKey(Name), context)`, where `Name` is the cache key:
the absolute repository path, or the raw `repo:tag`.

| Row state | Column 0 | Scanned cell |
|---|---|---|
| at rest | the repository or image icon | age of the last scan |
| queued | `◴` | unchanged (age) |
| running | `●` / `○`, blinking | `scanning`, dim, static |
| failed | `⊗`, red, until the next attempt | age of the last success, or `-` |

The blink phase is read at render (`handleFrameMsg` calls
`inventory.SetBlinkPhase`); a tick rebuilds no row. A failed row keeps its
counts and no longer prints `error` in the Scanned cell: the dot and the footer
carry the failure. The persistence is the registry's (cleared by the next
`Start` or by a successful `Apply`, never on disk, per context), so it survives
`ctrl+r`, a view switch and a rebuild of the view. `scanTarget.Failed` is gone.

**The footer** (`inventoryStatus`) composes the selected row's detail
(`DescribeRow`, e.g. `● Scanning ~/…/api`, `⊗ ~/…/api: last scan failed — check
logs`) with the batch progress (`components.JobsStatusLine`). The footer activity dot
shows only while work runs and the selected row's own dot is not moving; the load
text (`Loading scan inventory...`) replaces the progress but no longer hides the
detail. When a scan **this view ran** fails, `InventoryScanFinishedMsg` posts a
3 s `Error` built by `components.FailureEvent` (`Failed to scan <target> — check
logs`; for an image, the raw reference, not the alias); the row detail returns
afterwards. A failure posed from `ws` or OCI posts no event here. At 60 columns
`Scanned` is dropped (it is `Optional`), so `scanning` is not visible there; the
dot and the footer carry the state.

**One mark, no spinner of its own (DEVDESK-372).** The view holds no
`spinner.Model`: the inventory load, the image list fetch and the Remediation
tab's reads and scans all show the shared activity dot in the footer, and so do
scans (the router's animation). `Model.WantsBlink()` follows the footer: it is
true while `status().Activity` holds, except when the selected row's detail has
a glyph of its own, which replaces the dot (nothing to blink then). The
router's `FrameMsg` feeds the phase (`SetBlinkPhase`, in `handleFrameMsg`).
`TestNoViewImportsTheBubblesSpinner` keeps the package free of the spinner, and `TestRemovedSpinnerSymbolsStayGone` keeps the footer spinner API out (DEVDESK-377).

`esc` and `ctrl+r` return to the inventory, or to the list the results were
opened from when `OriginView` is set.


## Scan Cache

Two independent disk+memory caches in `internal/cache/`:
- `ImageScanCache` — keyed by `"repo:tag"`, metadata at `~/.devdesk/cache/image-scans.json`, full results in `image-results/<sha256>.json`
- `WorkspaceScanCache` — keyed by absolute repo path, metadata at `~/.devdesk/cache/workspace-scans.json`, full results in `workspace-results/<sha256>.json`

**Every image scan records the ID of the image it describes** (`ImageScanEntry.ImageID`, OC-46,
DEVDESK-857): `imageScanJob.ImageID` is filled by the Images tab's `S` and scan-all
(`scanJobOf`), by the rescan the router asks for when a stored report went missing
(`scanJobNamed`), by an agent's `image_scan_start` and by the Containers view's `S`, and
`scanOneImageCmd` writes it into the entry. (The registry browser's direct remote scan does not: it
scans what the registry holds, which may not be the local image of that name, so it records no ID.)
An entry written before this change has no ID.
**`G` marks it, `:sec` records it (DEVDESK-975, D240).** After a pull that changed the image,
`updateImageCmd` calls `ClaimImageID(old.Name(), old.ID)` (seam `claimScanImageID`) **before** it removes
the old image: it writes the ID of the replaced image into the entry cached under the old name only when
that entry has none, never overwrites one, and refuses a string that is not an image ID. No mark is
written when the pull fails or is refused, when containers use the image, or when the pull brought the same
image (`Unchanged`). A failed mark (a write error, or an entry that needed it and was refused) is logged and does not fail the
update, but the footer says so at Warn (`StampFailed`: `the old scan could not be marked: scan it again`); nothing
to mark (no entry, or one that records its ID) says nothing. The index is written through a temporary file and a
rename (`writeFileAtomic`), so a concurrent reader never sees it truncated; there is no file lock, so a mark can be
lost to a writer that saves at the same moment (written limit). The model mirrors it from
`RegistryPullCompleteMsg.Stamped` (Rule 110). The rescan of `:sec` (`S`, `A`) reads the ID of the image
before it scans and records it (seam `imageIDOf`). When that ID cannot be resolved and the key has no tag and no digest (`nginx`, `<none>`: the name every
dangling image shares), nothing is scanned or recorded (`docker.IsUntaggedReference`; DEVDESK-1083: the engine and the scanner would both read the key as `:latest`, so a key with no tag is never resolved through the engine: the rescan scans the ID the entry records, and is refused with `errUntaggedImageKey` when it records none; the ID is taken from the row when it is queued, `inventoryScanJob.ImageID`, since the purge of `A` deletes the entry first, and a key that is itself an image ID is its own target), since it cannot be tied to one image; a
tagged key is still recorded with no ID, and a recorded ID is never replaced with none. `enter` on an Images row with no scan follows the path
of `S`, guard included (one availability, `imageEnter`, read by the header, which says `Scan` instead of
`Scan details`, and by the handler), and never asks the router for the stored report of the name: that report is the
old image's. This departs from the letter of Rule 126 (`enter` on an unscanned row says there is no scan);
the user chose it for this fix, and aligning the two is a separate story.
Limits kept for this fix: no file lock between the writers of the index (a lost update is possible); the ID an
entry records is not validated with `docker.IsImageID` when it is read, and `Describes` compares by prefix
(`SameImageID`); the index and the stored result file of one image are written one after the other and can disagree
after a crash.

**Which key an entry is cached under, and who reads it** (`container_scan.go`). The Images tab caches
a scan under the image's name (`repo:tag`), and an image with no tag under its short ID (`scanKeyOf`,
DEVDESK-1083): its name is the bare repository (`kindest/node`), which every untagged image of that
repository shares, so a scan keyed by it ran, showed and was stored for all of them. The run's display in
`:jobs` is `imageLabel`, `kindest/node (a1ed56cfb0e7)`; Run container hands the engine the ID (`launchRef`),
since the bare repository would run `kindest/node:latest`; a rescan the router asks for under an untagged
name resolves the image through the ID the entry records, and is refused when it records none; an agent
naming an untagged name two images carry is refused and can give the short ID (two tags of one image are one match). Every start goes through `startScans`, which keeps each key once: one image listed untagged under two repositories would otherwise be queued twice and its run would never end. The activity column of a row (`rowActivity`) reads scans under the short ID too, and for an untagged row only there; pulls stay keyed by the reference.
A scan a container asked for is cached and named in `:jobs` under **the short ID (12 hex) of its image**
(`containerScanKey`, with the name `ps` printed as the run's display), because the tag `ps` prints may
name another image by now; the name is used as the key only when the image listed under it is this very
image. One reader serves every row of the Images tab (`lookupScan`, `scanEntryFor`, `scanKeyFor`; the
scan-all and agent paths, and Enter, go through it): the entry cached under the image's name counts only
if it records no ID (an old entry; never for a name with no tag, which no entry proves to be this image's)
or this image's ID, else the entry under the image's short ID is
taken, else the image is unscanned. So after a retag the row of the image the tag now names does not show
the old image's scan, and the old image (now untagged) shows the scan its container asked for.
The reader is `cache.LookupImageScan`, shared with MCP `images_list`, and `Entry.Describes(id)` is its test.
The registry browser reads by name only: it is given `browserScanCache`, the cache without the entries a
local image of that name contradicts (a name no local image carries is a remote tag and stays). The
Containers view joins on `Entry.ImageID` across all entries, whatever the key. `docker.ImageNames`, which the `:sec` inventory, the dashboard posture and the MCP tools use to drop the
entries of images that are gone or replaced (`cache.ImageGone`, `cache.ImageStale`), returns a `docker.ImageIndex`: it names each image by its tag **and by its short ID**
(`docker.ShortImageID`) and maps each name to the IDs it covers, so an entry cached under a short ID stays while its image is here. A scan running under
either key is seen as the image's (`scanningImageRow`), and `ctrl+a` purges both keys of an image.

The Containers view's `S` sends `ociresources.ContainerImageScanRequestedMsg`; the OCI view validates it
first (an image ID, `docker.IsImageID`, is required, and an image name that is empty or starts with `-`
is refused; nothing starts and the log line holds no value), then runs it with the same guard as the
Images tab (`ImageScanGuard`: no scanner, the engine socket missing, an image already being scanned) and
the same kind of run (`jobs.KindScan`, origin the OCI view), without listing the images first (the
router can build the view just for it). **The scanner is given the image ID** for a request from a
container, so a moved tag cannot redirect it; the Images tab keeps its own target (the name, or the short
ID for an untagged image). Limit, not measured: Trivy resolving an image ID through the Podman socket (a
Podman user with `podman system service`); the Docker case is the one the tests and the fake replay.
**Known limit (to follow up):** every untagged image scanned from the Images tab still shares the key
`<none>` and the last scan wins; the entry records the ID, so no row reads another image's scan, but the
loser shows as unscanned until it is scanned again (a scan a container asked for is not affected: it has
its own key). Reads of the Containers view's image IDs go through `docker.ContainerImageIDs`: only
container IDs reach the argv, in batches of 200, and only image IDs come back.

Both entries carry the four severity counts and `Sensitive *bool`, the secret
verdict written by `scan.Result.SecretVerdict()` (see Security Scanning). `nil`
is a value: it means no stage looked, and it is what every image entry written
before there was an image secret stage decodes to.

**One is scoped to a configuration context and the other is not, and the
asymmetry is the point** (§3.39). What decides it is whether the *key* is
per context:

| Cache | Key | Scoped |
|---|---|---|
| `WorkspaceScanCache` | absolute repo path, reached through `workspaces_dir` | **yes** — `workspaces_dir` is per context, so the same path may be different work |
| `ImageScanCache` | a local Docker reference | **no** — `docker image ls` answers for the machine, not for a configuration |

Scoping the image cache was the mistake. Two contexts looking at `nginx:1.25`
are looking at the same bytes, so a context switch dropped counts for images
that had not moved — and the full results beside the index were **never** scoped
at all: they are content-addressed by image name, with no context anywhere. The
index and the blobs disagreed, and the index was the one that was wrong.

So `NewImageScanCache()` takes no context — a parameter that has to be ignored
is worse than none — while `NewWorkspaceScanCache(contextName)` keeps its own.

**Which name, and when it is read** (D68). A scan's writer takes the context it
was *launched* in, handed down from `jobs.Run.Context`; it does not read the
current one. A batch of twelve repositories runs for minutes and a context
switch during it is ordinary — that is what a background scan is for — so a
writer reading `config.CurrentContextName()` when Trivy returned put the counts
under whichever context happened to be on screen. Both halves of that are
silent: the launching context loses results it asked for and rescans forever,
and the arriving one gains results for paths that may mean nothing there.

Three writers shared it — `scanOneRepoCmd`, `storeRescan`, and
`deleteScanCacheCmd`, the purge half of `ctrl+a`. The purge was the worst of the
three: it travelled in the same `tea.Batch` as the scan replacing it, each
reading the name on its own goroutine, with nothing making them agree. They now
travel in one builder (`purgeAndScan` in `ws`), so there is one name between
them rather than two that happen to match.

Reading the current context is still right for a **load** —
`loadScanCacheCmd`, `loadInventoryCmd` — and for anything that *names* the
context. The line is not "inside a `Cmd`"; it is whether the code writes a
result someone asked for under a name.

`internal/cache/scan_file.go` owns the scoped shape
(`{version, contexts: {name: {key: entry}}}`): the workspace cache writes it, and
the image cache still *reads* it in order to fold it back.
`image_scan.go` owns the flat one (`{version: 2, entries: {key: entry}}`) and
understands all three shapes it has had — v2 as it stands, v1 folded into one
map, and the bare `{key: entry}` map that predates contexts, which is already
this shape and needs only a version stamped on it.

**A collision in the fold is settled, not reported**: two contexts holding the
same image is the ordinary case — it is one image, and both saw it — so the more
recent `ScannedAt` wins. The image did not change between them; the vulnerability
database did.

The fold is **written back on the first open** rather than deferred to the next
`Set`, for the reason the context migration was: a file left in the old shape is
folded again on every open, so what it holds would depend on when it was last
read.

**A shared entry may have been produced under another context's scan options.**
`categories`, `tools.trivy.ignore_unfixed` and the rest are per context, so counts written
elsewhere can differ from what this context would produce. That is the accepted
cost: the `Scanned` column carries the age, and `S` rescans. The secret verdict
is unaffected — `Sensitive` is `nil` when no stage looked, which is what a scan
run with secrets off writes anyway.

**`Steps`, `Repro` and `RanFrom` (DEVDESK-752) need no cache version.** The three fields of
`scan.Finding` are `omitempty`, like `Class`, `EndLine` and `IaCType`: `encoding/json` ignores a
field missing from the file (an older result read by this build gives no steps, no `Repro`, no
`RanFrom`) and one it does not know (a newer result read by an older build), so
`workspace-results/*.json` and `image-results/*.json` keep their shape, and a version bump (which
would force a re-scan of every target for three optional fields) was refused. The two index files
hold no findings and are untouched. The cost is accepted: a finding scanned before DEVDESK-752
shows no steps and no `Repro` until its target is scanned again
(`internal/cache/steps_compat_test.go`).

Cache invalidation: `S` (single) overwrites; `A` (all) rescans, and purges the cache first when its checkbox is ticked.



## Who knows a scan is running — `internal/jobs`

**One bookkeeping, and it is not the view's** (§3.58). Three of them ran in
parallel before: `workspaces` kept a map of paths, `oci_resources` a map of
image names, and the `:sec` inventory a flag per row. Each knew only what *its*
view had launched, so the same repository could be scanned twice — once from
`ws`, once from `:sec` — with both runs writing the same cache entry and neither
guard seeing the other.

Every view now reads the same snapshot, broadcast by the router in
`jobs.ChangedMsg`, and asks it the same question:

| View | Reads |
|---|---|
| `ws` | `scanning(path)` — and `busy()` folds sync and delete in beside it |
| `oci` | `scanningImage(name)`, `anyScanRunning()` |
| `:sec` | `rowActivity(target)`, `scanRunning(name)` (`scanningTarget` stays for the `S` guard) |

The consequence worth stating plainly: **a scan started in one view marks the
row in every other view that lists the same target.** The `:sec` inventory lists
exactly what the other two scan, so this is not a corner case — it is the normal
reading.

`:sec` gained the most. `scanTarget.Scanning` was a flag the view set and
cleared, and `handleInventoryLoaded` carried it across every reload by hand: the
caches say nothing about a scan that has not finished writing to them, so a
refresh landing mid-rescan cleared the dot and left the row looking settled.
That reconciliation is *gone* rather than fixed: the row's activity is derived
in `setInventory` (see "The security inventory"), so a reload has nothing to
preserve. With DEVDESK-145 the failure is derived too, from the registry's
failure memory, and `scanTarget.Failed` is removed.

**A load is not a job.** Reading the caches, fetching the image list and the
Remediation tab are the view's own loads, shown by the footer dot through
`WantsBlink()`; scans are jobs in the registry and the router's animation (D5).

**`rescanCmd` had no starting message** — only a finished one — so a target went
from queued straight to done and nothing said which of a batch was actually
running. `InventoryScanStartingMsg` exists for that (D10), and like the others
it is emitted *after* the worker pool hands out a slot, which is what makes
`queued` and `running` mean different things.


## A scan can be stopped — `K` in `:jobs` (D7)

`scanner.Scan` has always taken a context and `internal/scan` has always run its
tools through `exec.CommandContext`, so cancelling one kills the Trivy and
Gitleaks processes it started. What was missing until §3.58 poste 8 is that
every launch site passed `context.Background()`, so there was nothing to cancel.

The three of them now create a cancellable context **in the Cmd** and put the
function on the message that says the scan started:

| | |
|---|---|
| `ws` | `scanOneRepoCmd` → `WorkspaceScanStartingMsg.Cancel` |
| `:sec` | `rescanOneCmd` → `InventoryScanStartingMsg.Cancel` |
| `oci` | `scanOneImageCmd` → `ImageScanStartingMsg.Cancel` |

It rides on that message and not on one of its own because the two are a single
event: the registry stores the function in the same `Update` that marks the item
running (`Transition.Cancel`), so there is no window where the row spins and `K`
does nothing.

Each body also `defer cancel()`s, whether the scan was cut or ran to the end —
the registry drops its own copy when the item settles, and a context nobody
releases holds what it closes over for the session.

**A cancelled scan reports itself failed**, through the ordinary path: the
context dies, `RunTrivy` returns the error, and `WorkspaceScanCompleteMsg`
carries it. The registry is not told twice, which is the point of asking rather
than declaring.

`scanOneImageCmd` also had the defect poste 3 fixed in `ws` and poste 4 in
`:sec`, and it is fixed here for the same reason: the starting message was
emitted **before** the semaphore, so every image in a batch reported itself
running the instant the batch was dispatched — twelve rows spinning on four
workers. D6 is decorative without that ordering.
