# Git graph

Notes on the git graph work: the code that reads and, later, changes git repositories on
the user's behalf. This file grows with each part; today it holds the test harness only.

## Test harness

`internal/testutil/gitrepo` (DEVDESK-891) builds real, temporary git repositories for tests,
driven by the `git` of the machine and cut off from everything else on it. It is the base of
every test of the git graph work, and it is imported by `_test.go` files only
(`TestOnlyTestsImportGitrepo`, modelled on the canary guard C2: every `.go` file of the module is
read with `go/parser`, imports only; it cannot see an import path built at run time or a copy of
the files).

### Isolation

Each command of a build gets one environment, `Repo.Env()`:

- the process environment, minus every `GIT_*`, `GCM_*` and `XDG_*` variable, `HOME`,
  `USERPROFILE`, `HOMEDRIVE`, `HOMEPATH`, the agents (`SSH_AUTH_SOCK`, `GPG_AGENT_INFO`,
  `GPG_TTY`, `SSH_ASKPASS`), the editors and pager, and the locale;
- the isolation (`gitrepo.Isolation(home)`): `GIT_CONFIG_GLOBAL` and `GIT_CONFIG_SYSTEM` are an
  empty file in the build's home directory, `GIT_CONFIG_NOSYSTEM=1`, and `HOME`, `USERPROFILE` and
  `XDG_CONFIG_HOME` are that directory, so a git older than 2.32 (which ignores the first two)
  finds no file of the user either. An empty file rather than the null device, which does not
  exist on Windows;
- a fixed identity (`AuthorName`, `AuthorEmail`) and date (`BaseDate`), no prompt
  (`GIT_TERMINAL_PROMPT=0`, empty askpass), no editor or pager, `LC_ALL=C`;
- `GIT_TEMPLATE_DIR` set to an empty directory, so no hook or file the user installs for every new
  repository reaches a build;
- `GIT_CEILING_DIRECTORIES` set to the build's directory, so a command run in a directory that is
  not a repository never finds the one above it (DevDesk's own).

The environment is passed to each command and never set with `os.Setenv`
(`TestOnlySetIsolationTouchesTheProcessEnvironment`): tests that build repositories may call
`t.Parallel`, and `-count=N` finds no state from the previous run. The one process-wide use is
`gitrepo.RunIsolated(m)`, the body of the `TestMain` of a package whose own code starts git and so
inherits `os.Environ` (`internal/git`, whose former hand-written isolation it replaces; it sets the
six variables of `Isolation` and nothing else).

`git` older than 2.32 is the oldest version `GIT_CONFIG_GLOBAL` isolates. Each factory starts with
`gitrepo.Require(t)`, which runs `git --version` once per test binary and skips the test with the
reason when git is absent, older than 2.32 or unreadable, never a silent failure.

### Two ways to run git

- `Repo.Git` and `Repo.Try` are raw: only the isolation protects them. A trap armed on the
  repository fires, which is what a test that proves a defence wants.
- `CommitFile`, `Clone`, `Head`, `Config`, the trap helpers and the factories are the harness's own
  commands. They put `core.fsmonitor=false`, `core.hooksPath=<an empty directory of the build>`,
  `commit.gpgsign=false`, `tag.gpgsign=false`, `gc.auto=0` and `maintenance.auto=false` on the
  command line, which beats the repository's configuration, so building or touching a trapped
  repository never runs the trap. The hooks directory is a real empty directory, not the null
  device.

### Factories

Each returns a `*Repo` (`Root`, `GitDir`, and `Main`, `Remotes`, `Submodules` where they apply) under
`t.TempDir()`, with branch `main`, the fixed identity and a clock that moves one minute per commit
from `2020-01-01T00:00:00Z`; two builds of the same factory have the same history.

| Factory | What it is |
|---|---|
| `New` | three linear commits, a clean tree |
| `Empty` | just initialised: no commit, no ref |
| `Unborn` | `HEAD` on a branch that does not exist (`checkout --orphan`), history on `main`, files staged |
| `Shallow` | `--depth=1` clone through a `file://` URL; the source is `Remotes["origin"]` |
| `Partial` | `--filter=blob:none` clone; the source allows the filter; `Remotes["origin"]` |
| `Bare` | a bare repository with the three commits; `Root == GitDir` |
| `Worktree` | a linked worktree on `feature`, its `.git` a file; `Main` is the repository it hangs from |
| `WithSubmodule` | one submodule at `libs/sub` from a local source (`protocol.file.allow=always` on that one command only) |
| `WithLFS` | `.gitattributes` routing `*.bin` to the `lfs` filter and a committed pointer file; no filter driver is configured, git-lfs is not needed |
| `Locked` | `New` plus a stale `index.lock` |
| `Detached` | `New` with `HEAD` detached one commit behind `main` |
| `WithRemotes` | two local bare remotes holding `main`, `Remotes["origin"]` (tracked) and `Remotes["second"]`; `Remotes["origin"].Clone(name)` is how a test advances an upstream |

`Repo.Clone(name)` clones any repository, bare or not, into a sibling directory.

### Trap helpers

`SetConfig`, `AddConfig`, `UnsetConfig`, `Config` (the repository's own file only) and `WriteHook`
(the default hooks directory, the common one for a worktree) write what a hostile repository would
carry. They run nothing. The scripts that write a sentinel file, one per execution vector, are
the next part's.

### The registry the execution guard reads

Every repository a factory or `Clone` creates has its root registered until the test ends
(`gitrepo.Allowed(path)`, `gitrepo.Roots()`). A path is allowed when, once its links are
resolved (its nearest existing parent is, for a path that does not exist yet), it is a registered
root or below one; a relative path never is. This is the whole of what the harness provides for the
guard that makes a test fail when it starts git on a repository the harness did not create (the
DevDesk repository included): the guard itself belongs to the single git executor, which does not
exist yet.

The hook point is `gitrepo.Registrar` (`Allow(root)`, `Forget(root)`) installed with
`gitrepo.SetRegistrar`, which returns the function that restores the previous one. The executor is
production code and cannot import `gitrepo`, so the guard has two ways in, to be chosen when it is
written: a `_test.go` file (a `TestMain`) installs a `Registrar` that feeds the executor's own list
of allowed roots, or `gitrepo` calls a test-only setter of the executor from its `init`
(the way `fakecli.AllowFakeCLIDir` feeds `engineguard`). A repository is forgotten by the
`Registrar` that was told of it, whatever was installed since.

### Limits

- Run on Linux only so far: the Windows build is checked by `GOOS=windows go vet`, never
  executed. The hook and marker tests skip on Windows.
- The harness starts git itself (`exec.CommandContext("git", ...)`), so the static guard of the
  single git executor must list `internal/testutil/gitrepo` among its exceptions.
- A dangling link inside a root is judged by its nearest existing parent, so it counts as inside.
- Nothing is read from the network: shallow and partial clones go through `file://` URLs of a
  local source, the submodule is local, LFS is a pointer file. `Partial` leaves the blobs of the
  older commits out of the clone, but a command that needs one fetches it from the local source.
