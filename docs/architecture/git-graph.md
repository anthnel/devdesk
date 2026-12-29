# Git graph view

Notes on the git graph view: the code that reads and changes git repositories on the user's
behalf, and what keeps it safe. One section per part.

## Test harness

`internal/testutil/gitrepo` (DEVDESK-891) builds real, temporary git repositories for tests,
driven by the `git` of the machine and cut off from everything else on it. It is the base of
every test of the git graph work, and it is imported by `_test.go` files only
(`TestOnlyTestsImportGitrepo`, modelled on the canary guard C2: every `.go` file of the module is
read with `go/parser`, imports only; it cannot see an import path built at run time or a copy of
the files).

`gitrepo.HTTPRemote(t, bare)` serves a bare repository over smart HTTP with the git of the machine (`git http-backend` behind `net/http/cgi`, pushes accepted, on the loopback, skipped with a reason where the program is absent or on Windows) and returns its URL: a push to it is a push to another machine as far as git is concerned, which a path or a `file://` address cannot say (git starts `receive-pack` here for those, and the receiving repository's hooks run on this machine). The tests of `Z` use it, since the view refuses an address that is a folder of this machine. `gitrepo.HTTPHandler(t, bare)` is the same handler without its server, for a test that wraps it to see the headers a request carried (the redirect test of the forge token, DEVDESK-1031).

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
inherits `os.Environ` (`internal/git`, whose former hand-written isolation it replaces). It unsets
what `Repo.Env()` would drop (the same rule, `dropped`) and sets the six variables of `Isolation`.

`git` older than 2.32 is the oldest version `GIT_CONFIG_GLOBAL` isolates. Each factory starts with
`gitrepo.Require(t)`, which runs `git --version` once per test binary and skips the test with the
reason when git is absent, older than 2.32 or unreadable, never a silent failure.

### Two ways to run git

- `Repo.Git` and `Repo.Try` are raw: only the isolation protects them. A trap armed on the
  repository fires, which is what a test that proves a defence wants.
- Every other method (`CommitFile`, `Clone`, `Head`, `Config`, the trap helpers, the factories) is a
  command of the harness's own. What is guaranteed of it, exactly: it puts an empty `core.fsmonitor`,
  `core.hooksPath=<an empty directory of the build>`, `commit.gpgsign=false`, `tag.gpgsign=false`,
  `gc.auto=0` and `maintenance.auto=false` on the command line, which beats the repository's
  configuration, and it runs no command that applies a clean or smudge filter. `CommitFile` builds
  its commit with plumbing (`hash-object -w --no-filters`, `update-index --cacheinfo`, `write-tree`,
  `commit-tree`, `update-ref`), never `git add` or `git commit`, so a filter, a hook, the monitor or
  a signing program armed on the repository does not run, and the content is stored as written.
  The hooks directory is a real empty directory, not the null device. `Clone` goes through git
  itself and only guarantees the same command-line neutralisation; it is not a way to test what a
  source repository's configuration does.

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

Two helpers make a directory that is not a repository but that the guard accepts: `NotARepository(t)` is an
empty registered directory (the directory a command must fail on, or the parent a `Clone` is aimed under),
and `ScratchTemp(t)` makes such a directory the temporary directory of the process (`TMPDIR`, `TMP`, `TEMP`)
for the rest of the test, for code that makes a throwaway repository there (the fetch of a remote template);
it sets the environment, so it does not combine with `t.Parallel`.

### Trap helpers

`SetConfig`, `AddConfig`, `UnsetConfig`, `Config` (the repository's own file only) and `WriteHook`
(the default hooks directory, the common one for a worktree) write what a hostile repository would
carry. They run nothing. `TryWith(env, args...)` and `EnvWithout(names...)` run raw git with the
harness's environment changed, for a trap that needs one of its variables absent.

### Sentinel traps

A trap is a vector armed on a repository with a witness script behind it (DEVDESK-898). The
`Sentinel` is an executable that appends a line to a marker file each time it is started and does
nothing else (it succeeds and prints nothing, so no command fails for its sake). `SentinelExists(t)`
and `NoSentinel(t)` assert on the marker without the test knowing a path; `Calls()` says what ran
(the script's name, so a hook names itself, and its arguments), `Reset()` forgets it.

`repo.Arm(vector, options...)` writes the configuration, hook or files that make git start the
sentinel, and runs nothing of it; `trap.Fire()` runs the raw git command that starts it (isolation
only, no executor). The pair is how a test proves a defence: arm two identical repositories, fire the
raw command of the row on the first (the positive control, without which a silent sentinel could mean
a dead trap or a command that never reaches the vector), run the code under test on the second. The
suite checks every vector against `Fire` (`TestEveryTrapIsArmedAndFiresOnRawGit`) and that arming
alone runs nothing.

| Vector | Armed as | Raw trigger |
|---|---|---|
| `core.fsmonitor` | the key, the script | `status` |
| `core.hooksPath` | the key, a directory with a `post-checkout` | `switch --create` |
| `diff.external`, `diff.<driver>.command`, `diff.<driver>.textconv` | the key, a committed `.gitattributes` for the last two, a committed and an uncommitted change of `README.md` | `diff` |
| `filter.<x>.clean`, `.smudge`, `.process` | the key, a committed `.gitattributes` | `status`, `archive HEAD`, `status` |
| `gpg.program`, `gpg.ssh.program` | the key (SSH: `gpg.format`, an empty `allowedSignersFile`), a commit object with a signature header the harness wrote | `log -1 --show-signature` |
| `credential.helper`, `core.askPass` | the key | `credential fill` (askpass: without `GIT_ASKPASS`, which the harness empties) |
| `core.pager` | the key | `--paginate log -1` on a pseudo-terminal, without `GIT_PAGER`: Linux only |
| `core.sshCommand`, `core.gitProxy` | the key | `ls-remote` of an `ssh://` or `git://` URL that does not exist |
| `protocol.ext` | `protocol.ext.allow=always` | `ls-remote "ext::<script> %S"` |
| `remote.<r>.uploadpack`, `remote.<r>.receivepack` | the key, a bare repository as the remote | `ls-remote`, `push` |
| `core.alternateRefsCommand` | the key, an `objects/info/alternates` file, a clone as the source | `fetch <the clone> main` |
| `tar.<format>.command` | the key for `tgz` and `tar.gz` | `archive --format=tgz HEAD` |
| `hook.<name>.command` (git 2.54 and later) | `hook.trap.command` and two `hook.trap.event` (`reference-transaction`, `post-index-change`); skipped, with the reason, on an older git, which has no such key | `update-ref` |
| hooks `pre-commit`, `post-checkout`, `post-merge`, `pre-push`, `reference-transaction`, `post-index-change` | `WriteHook` with the sentinel's text | `add` and `commit`, `switch --create`, `merge --ff-only`, `push`, `update-ref`, `status` |

The `post-index-change` hook runs only when a status writes the index, and a status writes it only if its refresh changed an entry, which depends on the file timestamps against the index's (a freshly written file is racily clean only inside the clock's granularity, so under load a plain `status` may write nothing and the control stays silent). The trigger of that row is therefore `Fire` after the harness has given every tracked regular file a modification time the index has never seen (`staleTrackedFiles`, content untouched, a different time at each `Fire`): every entry whose content matches the index is stale, the refresh must update it, and the index is rewritten. The control is still the raw `git status --porcelain` with no executor; only the preparation is the harness's own. The other vectors that fire through `status` (`core.fsmonitor`, the clean and process filters) do not depend on an index write and are unchanged.

`ViaInclude()` and `ViaIncludeIf()` write the configuration keys into a file the repository
includes (`include.path`, or an `includeIf "gitdir:"`) instead of `.git/config`, so a test can show
that a defence does not care where a key was written. A script path with a space, a quote or another
character a shell reads differently skips the test with the reason (the paths go into settings a
shell reads). On Windows no trap is armed: the scripts are POSIX shell, and how each vector starts
them through the shell of Git for Windows is not measured, so every test of a trap skips with that
reason (`windowsReason`), never silently; the vector is not dropped from `Vectors()`.

### The registry the execution guard reads

Every repository a factory or `Clone` creates has its root registered until the test ends
(`gitrepo.Allowed(path)`, `gitrepo.Roots()`). A path is allowed when, once its links are
resolved (its nearest existing parent is, for a path that does not exist yet), it is a registered
root or below one; a relative path never is. This is the whole of what the harness provides for the
guard that makes a test fail when it starts git on a repository the harness did not create (the DevDesk
repository included): the guard itself belongs to the single git executor ("Guards", below).

The harness feeds it from an `init`: `rootguard.SetSource(Allowed)`, a leaf package both sides import
because neither can import the other (see "Guards"). `gitrepo.Registrar` (`Allow(root)`, `Forget(root)`,
installed with `gitrepo.SetRegistrar`, which returns the function that restores the previous one) stays
for a test that wants to watch the roots come and go; the execution guard does not use it. A repository is
forgotten by the `Registrar` that was told of it, whatever was installed since.

### Limits

- Run on Linux only so far: the Windows build is checked by `GOOS=windows go vet`, never
  executed. The hook and marker tests skip on Windows, and so does every sentinel trap.
- The traps were observed on git 2.47 and, by the weekly job, on git 2.32.7. A vector whose key a git
  added later (`Vector.Since`: `gpg.ssh.program`, 2.34) is skipped by `Arm` on an older git, with the
  reason, and `TestAVectorAbsentFromThisGitIsProvenInert` shows that the raw command runs nothing there; a
  vector that starts differently on a git that has its key still fails `TestEveryTrapIsArmedAndFiresOnRawGit`,
  which is the point of the control.
- The pager trap needs a pseudo-terminal (git pages only on one) and the helper is Linux only
  (`pty_linux.go`), so it is skipped on macOS with the reason. A `Run` has no terminal, so the
  executor's `GIT_PAGER=cat` cannot be shown by a sentinel, only by its environment.
- The harness starts git itself (`exec.CommandContext("git", ...)`), so the static guard of the
  single git executor lists `internal/testutil/gitrepo` among its exceptions ("Guards").
- `Allowed` hands the path to the file system as written, without cleaning it first, so a `..`
  after a link is followed through the link's target. A path it cannot judge is refused: a link
  that cannot be resolved (dangling, or in a loop) at any level, and a `..` after a component that
  does not exist. That is the safe direction, and a dangling link that points inside a root is
  refused too.
- Paths are compared without regard to case on Windows only. On macOS, whose default file system
  ignores case, a path spelled with another case than the root is refused: the safe direction.
- Nothing is read from the network: shallow and partial clones go through `file://` URLs of a
  local source, the submodule is local, LFS is a pointer file. `Partial` leaves the blobs of the
  older commits out of the clone, but a command that needs one fetches it from the local source.

## Key table

The keys of the git view, level by level. The view is opened from `ws` and has four levels, switched with `tab`: **Graph** (the commits), **Changes** (the status of the working tree), **Branches** (local and remote branches and tags) and **Stash**. A diff is not a level: it opens in the existing viewer (`docs/architecture/viewer.md`), which keeps its own keys, and `esc` there comes back to the level it left.

The table is declared in `internal/ui/keymap/gitgraph.go` and held by `internal/ui/keymap/gitgraph_test.go`, which also reads the tables below and fails when this document and the declaration differ by one cell. The tables are generated from the declaration: change `gitgraph.go`, then the document. The view ("The view") binds `esc`, `tab`, `shift+tab`, `/` and `ctrl+r` and greys every other key of the table until the story that delivers its action; each such story binds its row, spells it through the constants of `keymap` (`keymap.Publish`, `keymap.Delete`, `keymap.Space`...) and adds nothing to the vocabulary without a row here.

The wording of a greyed reason or a refusal that a story quotes is the story's; the others are proposals the owning story may reword. The sentences of the greyed cells are constants of `keymap` (`GitReason...`) that the registry of refusals takes ("Availability and refusals"), so rewording one is one edit and a test fails on a cell the registry does not know. What is fixed is the key, the kind of row it acts on and whether it is lit or greyed there.

### Decisions

- **One entry key, `J`.** It is the vocabulary's `Jump`: open the related resource in the view that owns it. `ws` binds neither `J` nor `L`, and `J` is the only key of `ws` the view consumes. `L` (`Logs`) is the fallback: it stays unbound in `ws` and is not declared for the view.
- **`Z` is `Publish`, a generic action** (`keymap.Publish`): send local work to the remote it follows, never forcing. The git view's use is the push of the current branch, fast-forward only. It takes one of the two last free capitals, and the one that remains, `Q`, is not available for a write: it sits next to `q`, which quits.
- **`F` is the same key and the same action in `ws` and in the view**: fetch the remote of the upstream, then fast-forward the current branch. There is no separate pull key, and `G` (pull an image) is not used. It is delivered (GG-22, "F: fetch and fast-forward" under "The view"); it moves no tag and deletes no reference, in `ws` too.
- **`V` shows the output of the hooks of the last commit** (GG-33a): the vocabulary's `Pager` (open in the pager), at the Changes level only, a read that starts nothing and opens the document viewer, greyed with `No hook output yet` until a commit of this view ran hooks that printed something, and greyed on the other levels. The story asked for `L`, which is the fallback entry key of the view in `ws` and stays free of it (`TestOneEntryKeyAndOneFallback`). It opens by itself when a hook failed and the view is on screen ("Commit hooks (GG-33a)").
- **The risky actions go through a confirmation, not through a capital.** Switching a branch and applying a stash entry are `enter` on a row: the switch and the tracking branch ask first when it is risky (a detached HEAD whose commits would be left on no branch), the stash apply always asks. Publishing, stashing, dropping, deleting a branch and staging everything always ask; creating a branch and committing are a form, which is the confirmation. Only staging or unstaging one file asks nothing, because the same key moves it back and no content changes.
- **A key is greyed on a kind of row it does not act on, never removed** (Rule 130), so the header lists the same keys at every level. Pressing a greyed key says why in the footer.
- **`tab` and `shift+tab` switch levels and do nothing else** (Rule 135), and nothing in a form moves with them. `←` and `→` are not bound by the view: the levels are tabs, and nothing drills down.
- **`esc` has one order**: close the open form or confirmation; else cancel the operation that runs; else go back to `ws`.
- **`space` stages and unstages at the Changes level only.** The table has no row marking, so `space` is never a mark here; a later story that adds marking to this view takes `space` back and must say what becomes of staging.
- **The Graph level has no sort key.** The order of the history is the data; `.` sorts only a table whose columns declare a comparison, and the Graph columns declare none.
- **No lowercase letter is active.** The view is entitled to none until a story declares a surface for it in `keymap.localToggles`.

### Conflicts and exceptions

The table declares **0 exceptions**: no key means anything in the view that the vocabulary does not already give it, and no two keys claim the same cell. What the comparison found, none of it an exception:

- `N` creates a branch (Graph, Branches), a commit (Changes) or a stash entry (Stash): the vocabulary's "create a resource from this context", per level.
- `D` deletes a local branch (Branches) or drops a stash entry of the view (Stash), and is greyed everywhere else: the vocabulary's "delete the selected resource".
- `enter` has four meanings by level: it opens a diff (Graph, Changes), switches or tracks a branch (Branches) and applies a stash entry (Stash). The vocabulary's `enter` is "validate, execute or open". It is the one key where a read and a write share a letter across levels, which is why the three writes on it (switch, track, pop) ask when it matters: the switch and the track when risky, the pop always; the header names the action at each level.
- `space` is "toggle or select" in Rule 111 and "toggle a checkbox" in Rule 135. Here it toggles a file between unstaged and staged, which is the same act: a two-state switch the same key reverses, on one row. On the `All changes` row it stages everything, after a confirmation that names the number of files, because it can no longer be reversed by one press. It marks no row. 0 exceptions: it is a toggle, and only at the Changes level.
- `Y` and `N` are also `Yes` and `No` in a confirmation. A modal takes every key before the view sees it, as in every other view.
- `Z` is next to the lowercase `z`, the reset of the filters of other views. The git view has no `z`, and `Z` always asks before it pushes, so a capital typed by mistake sends nothing.
- `F` is also the follow toggle of the viewer. A diff is open in the viewer, which owns the keyboard then, so the two never answer together.
- The only control chord is `ctrl+r`, one of the three the budget keeps (`TestOnlyThreeCtrlCombinationsSurvive`).

### Letters left

After `Z` the free capitals are `Q` alone (`keymap.Free()`), and the declaration forbids it for a write. No lowercase letter, no `ctrl` chord and no `alt` chord is spent.

### Workspaces

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `J` | repository row | Open the git view | Open the git view on the repository of the selected row; esc comes back to the same row with its status read again | navigate | no | Greyed on a row that is not a git repository and when git is missing or too old; refused when the folder no longer exists | GG-13 |

### Every level

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `esc` | any row | Leave the view | Close the open form or confirmation; else cancel the operation that runs; else, in the files of a commit, go back to the commits; else go back to ws | navigate | no | Never greyed | GG-13 |
| `tab` | any row | Next level | Go to the next level of Graph, Changes, Branches and Stash; the files of a commit, if open, are closed; it does nothing while a form is open | navigate | no | Never greyed | GG-13 |
| `shift+tab` | any row | Previous level | Go to the previous level | navigate | no | Never greyed | GG-13 |
| `/` | any row | Filter rows | Filter the rows of the level by the text typed; the search holds the keyboard until enter or esc | navigate | no | Never greyed | GG-13 |
| `ctrl+r` | any row | Read again | Read the repository again; nothing reads it on a timer | read | no | Ignored while a read is under way | GG-15 |
| `?` | any row | Open the help | Open the help of the level; it cites only the keys of this table | navigate | no | Never greyed | GG-5 |
| `F` | any row | Fetch and fast-forward | Fetch the remote of the upstream, then fast-forward the current branch: the same key and the same action as F in ws, and no separate pull key | local write | no — fast-forward only, so nothing is lost; a dirty tree or a diverged branch is refused untouched | Greyed with no upstream or a gone one (as ws skips a branch with no upstream), on a detached HEAD, on a bare repository, when the upstream is a local branch, is not tracked under its remote's own name or has a remote name that is not valid or not read, outside Linux and WSL2, with local changes and on a diverged branch (the footer says which files or branches when the key is pressed); refused while another operation runs and when the network or the authentication fails | GG-22 |
| `Z` | any row | Publish | Push the current branch to its upstream, fast-forward only, by an explicit refspec, after a confirmation that names the commits and the destination; never forced, never more than the current branch | remote write | always | Greyed on a detached HEAD, on a bare repository, with no upstream or a gone one, with nothing to send, on a diverged branch, with a push remote other than the upstream, when the upstream is a local branch or is not tracked under its remote's own name, outside Linux and WSL2 and, in a repository that routes files to Git LFS, once the view has read that (a press of Z reads it once, and says the refusal at Error; a refused F teaches it too); refused (nothing is sent) when the remote is a folder on this machine, a mirror or not configured, when the remote has commits the branch lacks or its server refuses the update, while an operation is already running on the repository and when the network or the authentication fails | GG-24a |

### Graph

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `enter` | commit | Show files of the commit | List the files the selected commit changed against its first parent (a root commit against nothing, a merge against its first parent), with the status of each; esc comes back to the commits on the same row | read | no | Greyed on a partial clone whose list would download an object and until the kind of the repository is read; a commit that changed no file lists only All files, whose diff says no differences, and a list over 5000 files says how many are not shown | GG-41 |
| `enter` | file of a commit | Show diff | Open the diff of the selected file of the commit in the viewer; esc there comes back to the list on the same row | read | no | A binary file, a deleted file, a diff over 1 MiB and a submodule are shown as such, not refused; greyed on a partial clone whose diff would download an object | GG-41 |
| `enter` | All files row | Show diff | Open the diff of the whole commit against its first parent in the viewer; esc there comes back to the list on the same row | read | no | A binary file, a diff over 1 MiB and a submodule are shown as such, not refused; greyed on a partial clone whose diff would download an object | GG-19 |
| `N` | any row | Create branch | Create a branch at the selected commit; the form is the confirmation | local write | the form | Greyed on a repository with no commit; a name git refuses or one that exists underlines the field | GG-28 |
| `D` | any row | Greyed | — | — | — | Commits cannot be deleted here | GG-16 |
| `space` | any row | Greyed | — | — | — | Only the Changes level stages files | GG-16 |
| `P` | any row | Greyed | — | — | — | Only the Branches level prunes branches | GG-29b |
| `V` | any row | Greyed | — | — | — | Only the Changes level shows the hook output | GG-33a |

### Changes

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `enter` | unstaged or untracked file | Show diff | Open the diff of the working-tree changes of the file in the viewer; esc there comes back here | read | no | Greyed on an untracked file, which has nothing to compare with, and on a partial clone whose diff would download an object; a binary file, a diff over 1 MiB and a submodule are shown as such, not refused | GG-19 |
| `enter` | staged file | Show diff | Open the diff of the staged changes of the file in the viewer; esc there comes back here | read | no | Greyed on a partial clone whose diff would download an object; a binary file, a diff over 1 MiB and a submodule are shown as such, not refused | GG-19 |
| `space` | unstaged or untracked file | Stage | Stage the file; ignored files are never forced in | local write | no — it moves one file into the index and the same key moves it back; no content changes | Greyed on a conflict (resolve it in an editor first) and on a submodule whose folder is missing; refused while another git process holds the index lock, when the repository changed since it was displayed and when the repository defines a clean filter for the file | GG-31 |
| `space` | staged file | Unstage | Unstage the file; its content stays as it is | local write | no — it moves one file out of the index and the same key moves it back; no content changes | Greyed on a staged file changed since, on a branch with no commit; refused while another git process holds the index lock and when the repository changed since it was displayed | GG-31 |
| `space` | All changes row | Stage all | Stage every change listed, after a confirmation that names the number of files; ignored files are never forced in | local write | always | Greyed when there is nothing to stage and when the status lists fewer files than there are; refused while another git process holds the index lock, when the repository changed since it was displayed and when the repository defines a clean filter for a file of the lot | GG-31 |
| `N` | any row | Commit | Commit what is staged with a one-line message; the form is the confirmation and names the hooks git will run, and a detached HEAD asks first | local write | the form | Greyed when nothing is staged, with unresolved conflicts, during a merge, rebase, cherry-pick, revert or am, in a bare repository, in a repository whose hooks cannot be listed and, once a press found it, when the git identity is not set or the repository's own configuration names a signing program (GG-34); refused while another git process holds the repository, when the repository or its hooks changed since the field was shown; an empty or too long message underlines the field | GG-32 |
| `V` | any row | Show hook output | Show in the viewer the output the hooks of the last commit printed; it opens by itself when a hook failed and this view is on screen; esc there comes back here | read | no | Greyed with No hook output yet until a commit of this view ran hooks that printed something | GG-33a |
| `D` | any row | Greyed | — | — | — | Changes cannot be discarded here | GG-31 |
| `enter` | All changes row | Greyed | — | — | — | Select a file to see its diff | GG-19 |
| `P` | any row | Greyed | — | — | — | Only the Branches level prunes branches | GG-29b |

### Branches

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `enter` | local branch | Switch branch | Switch to the local branch, never forced; a confirmation first when local changes are carried over or HEAD is detached | local write | when risky | Greyed on the current branch, on a branch checked out in another worktree, during a merge, rebase, cherry-pick, revert or am, with unresolved conflicts and in a partial clone; refused when local changes or ignored files would be overwritten, a submodule would lose its files or Git LFS or another filter program would be needed | GG-26a |
| `enter` | remote branch | Track remote branch | Track the remote branch of the row: create the local branch of the same name without the remote's prefix, set its upstream to that remote branch, then switch to it under the rules of switching | local write | when risky | Greyed on origin/HEAD, which only points at another remote branch, and when a local branch of that name already exists; refused when the remote of the branch cannot be told from the refspecs of every remote, and under the rules of switching | GG-30 |
| `D` | local branch | Delete branch | Delete the local branch, only when it is merged: the safe delete, never forced, after a confirmation that shows the tip | local write | always | Greyed on the current branch; refused when it is not merged into HEAD and when it is checked out in another worktree | GG-29 |
| `P` | any row | Prune merged branches | Delete in one go the local branches HEAD already holds, each one only if it is still merged and has not moved, never forced, after a confirmation that lists them | local write | always | Greyed with a detached HEAD, on a repository with no commit and during a merge, rebase, cherry-pick, revert or am; says why when nothing is to be pruned or when the default branch cannot be read | GG-29b |
| `V` | any row | Greyed | — | — | — | Only the Changes level shows the hook output | GG-33a |
| `N` | any row | Create branch | Create a branch at HEAD; the form is the confirmation | local write | the form | Greyed on a repository with no commit; a name git refuses or one that exists underlines the field | GG-28 |
| `D` | remote branch | Greyed | — | — | — | Remote branches cannot be deleted here | GG-29 |
| `D` | tag | Greyed | — | — | — | Tags cannot be deleted here | GG-18 |
| `enter` | tag | Greyed | — | — | — | Tags have no action here | GG-18 |
| `space` | any row | Greyed | — | — | — | Only the Changes level stages files | GG-18 |

### Stash

| Key | Acts on | Action | Meaning | Effect | Confirmation | Greyed or refused when | Story |
|---|---|---|---|---|---|---|---|
| `N` | any row | Stash changes | Stash the staged, unstaged and untracked changes (never the ignored files) as an entry the view recognizes by its SHA, after a confirmation that lists the files | local write | always | Greyed when there is nothing to stash | GG-35 |
| `enter` | stash entry of the view | Pop stash entry | Apply the entry, then drop it only when the apply succeeded; the confirmation names the message, the branch and the worktree of origin | local write | always | Refused with local changes in the working tree; a conflict keeps the entry | GG-36b |
| `D` | stash entry of the view | Drop stash entry | Drop the entry, found by its SHA at the moment of the action, after a confirmation that says it cannot be restored by normal means | local write | always | Refused when the entry no longer exists | GG-36a |
| `D` | other stash entry | Greyed | — | — | — | Not created by DevDesk | GG-36a |
| `enter` | other stash entry | Greyed | — | — | — | Not created by DevDesk | GG-36b |
| `space` | any row | Greyed | — | — | — | Only the Changes level stages files | GG-35 |
| `P` | any row | Greyed | — | — | — | Only the Branches level prunes branches | GG-29b |
| `V` | any row | Greyed | — | — | — | Only the Changes level shows the hook output | GG-33a |

Keys reserved for an action no story delivers are kept apart. A reserved key is not bound, not cited by the help and not declared as a toggle; its row moves into the tables above when its story ships. `Y`, `T` and `O` are the vocabulary's own copy, terminal and IDE keys, already lit in `ws`.

### Reserved, not delivered

| Key | Levels | Action | Why it is not delivered | Needed before it is |
|---|---|---|---|---|
| `Y` | Graph, Branches, Stash | Copy the SHA | No story delivers it; Y already copies a path in ws and the vocabulary's Copy means the obvious thing | A story that copies the SHA of the commit, the tip of the branch or the stash entry through the clipboard seam and says what was copied |
| `T` | every level | Open a terminal on the repository | No story delivers it; T already opens a terminal in ws | A story that opens the terminal at the repository root through the exec wrapper and changes nothing in the repository |
| `O` | every level | Open the repository in the IDE | No story delivers it; O already opens the IDE in ws | A story that opens the configured IDE on the repository root, and decides whether the IDE-open log notes it |
| `a` | Graph | Current branch or all references | No story delivers it; the history is read with every branch, remote branch, tag and HEAD | A story that adds the toggle, declares the git view's surface with a in localToggles, and changes the one log read of the Graph level |

### What holds this table

`internal/ui/keymap/gitgraph_test.go`:

- every action has a constant, a row, a meaning, a story and an effect; a write that asks nothing says why;
- every uppercase key is an action of the vocabulary, every other key is one of Rule 111, and the only `ctrl` key is `ctrl+r`;
- no cell (a level, a key and a kind of row) holds two things, and each of `F`, `Z`, `N`, `D`, `enter` and `space` is lit or greyed, with a reason, on every kind of row of every level (Rule 130);
- every delete-family binding, the stash, staging everything and every remote write always ask, and `Z` is the only remote write;
- the table declares 0 exceptions, `Publish` is `Z`, `Q` is the only free letter and is bound by nothing, the vocabulary grew by that one action, and the entry key is `J` with `L` as fallback and neither bound by the view;
- `F` is bound in `ws` and is the one fetch key of the view, with no pull key;
- the reserved keys are not bound, not in `GitHelpKeys` and not declared as toggles, and collide with nothing the view binds;
- `GitHelpKeys(level)` is the list a level's `GetHelpContent` may cite (Rule 114), and the tables of this document equal the declaration.

## Availability and refusals

Whether the view may be opened from `ws`, and why a key is greyed or an action refused. Nothing
here draws, starts a process or reads a file: the view reads it ("The view"), and
what it does with it is fixed here so that no level says the same thing in its own words.
Three small packages carry it: `internal/gitversion` (the version of git), `internal/ui/gitgraph`
(availability, registry, help rows) and `internal/ui/gitgraph/gitgraphtest` (the model test of a
level's help).

### The entry

`gitgraph.EntryAvailability(facts)` is the one computation of the key that opens the view from
`ws` (`J`, see "Key table"): the header of `ws` greys the key with its reason and the handler
refuses with the same reason (Rule 130). It is `Assess(facts).Availability()`, so
`Assess` is what decides, and `Verdict.Refusal()` and `Verdict.Notice()` are what a view reads
when it wants the level of the sentence. The facts are copies made in `Update`, never read in a
`Cmd` or a `View`: `FactsOf(tools *scan.Report, isRepository bool)`.

The order, first match wins:

| Problem | Sentence (US English, fixed) | Level |
|---|---|---|
| git is not on the `PATH` | `Git is not installed or not on the PATH` | Warn |
| git is older than the minimum | `Git 2.30.2 is too old: DevDesk needs 2.32 or later` | Warn |
| git's answer to `--version` cannot be read (D216) | `Cannot read the git version — DevDesk needs 2.32 or later` | Warn |
| the folder of the row is gone (`Facts.FolderGone`, set by whoever stats it, off the update loop) | `Folder no longer exists` | Warn |
| the folder is not a repository | `Not a git repository` | Warn |

Git's answer that cannot be read is a problem like an old git (D216, `ProblemGitVersionUnreadable`, right after
`ProblemGitTooOld`): the executor refuses a git it cannot place at the minimum, so a lit entry would open a view
whose every read fails. It was a fail-open Info notice (D14, `Cannot read the git version — git actions stay
available`); `Verdict.Notice()` stays, and says nothing today. What an unreadable text is: `git version banana`, an
empty line, `2.50.GIT` (`gitversion.Parse` refuses a guess). A detection that has not answered yet is not an
unreadable answer (next paragraph).

A report that has not answered yet (`FactsOf(nil, ...)`, `shared.State.Tools` is nil until the
router's detection lands) says nothing about git: not knowing is not knowing that not, so only
the row's own problem applies.

**There is one detection of git, and it is not this package's.** `scan.Detect` already looks for
the binary and reads `--version` (`Report.GitAvailable`, `Report.GitVersion`, bounded by
`versionTimeout`), once at start-up, on a context switch, on a saved configuration and on
request, in a `Cmd`, and keeps the answer in `shared.State.Tools` (`app-shell.md`, "The scanners
are detected once, by the router"). The entry reads that report and starts nothing; the test
seam is the `scan.Report` value itself, so the four cases (absent, too old, unreadable, fine)
run without another git. `ws` `F` runs on the executor since GX-5, so it stands on the same floor (below).

### The version of git

`gitversion.Parse` reads the first line of the report's text, with or without its `git version `
preamble: `2.47.3`, `2.39.5 (Apple Git-154)`, `2.51.0.windows.1`, `2.50.0-rc1`, `2.43.0-1ubuntu1`
and `2.32` all read; the first two numbers must be plain digits and the third may be followed by
`-` or `+` and a suffix or by more dotted words. Anything else (`2.3x`, `v2.32.0`, an empty line,
a number of ten digits, a version on the second line) is `ErrUnreadable`, never a guess.
A release candidate reads as the release it announces (`2.50.0-rc1` is 2.50.0): `rc` is not
ordered before the release. A suffix or a dotted word that is empty (`2.40.0-`, `2.40.0.`) is
unreadable. `Minimum` is 2.32.0, the first git whose `GIT_CONFIG_GLOBAL` and `GIT_CONFIG_SYSTEM`
isolate a command from the machine's configuration; the test harness reads the same value
(`gitrepo.Require` uses `gitversion.Minimum`), so there is one number.
`FuzzParse` holds that what is read reads back as itself.

### Writes outside Linux and WSL2

The view reads wherever the process layer of `gitexec` exists; its writes are greyed on every
platform whose layer was not measured (D211): `gitgraph.WritesAvailability(goos, wsl)` is lit on
Linux and WSL2 and greyed, with `Git writes are available on Linux and WSL2 only for now`, on
WSL1, macOS, Windows and any other. It is a pure function of two values, so the Windows and macOS
cases are tested on Linux and are not observations of those machines. Reading is never greyed by
it, and `EntryAvailability` does not read the platform.

### A function that a git older than its form cannot do

The one function of the view that depends on the release is the list of worktrees: `gitread.ReadWorktrees` runs
`worktree list --porcelain -z`, and `-z` is dated 2.36 in `rules.go`. On an older git (Ubuntu 22.04 has 2.34.1) the
read is a `*gitread.ReadError` whose class is the executor's `ErrUnsupportedByGit`: `gitread.NeedsNewerGit(err)`
returns the release it needs and the version that is there, and the view greys the list with
`gitgraph.WorktreesNeedNewerGit(needs, have)` (`Listing worktrees needs git 2.36 or later — this git is 2.34.1`,
Warn, listed by `Read again`, the action that repeats the read). There is **no fallback** to the form without `-z`:
before 2.36 git quotes a path with a dangerous byte, which would make the list ambiguous. Nothing else is lost:
the branches checked out elsewhere come from `%(worktreepath)` of `for-each-ref` (2.23), so a switch is refused on
them as on any git. The entry sentence does not change: a git of 2.32 to 2.35 opens the view. The version in the
sentence is the one the executor knows (the probe or the Spec's), `Have.String()`, three numbers.

### The registry

`gitgraph.Entries()` is the list of the reasons: a `Code`, the `components.Level` it is posted
at, a scope (machine, repository, operation, cell) and a sentence. `Refusal{Code, Level, Text}` is
a reason ready to be shown, with three readers: `Availability()` (the one field the header and
the handler read), `Post(*components.FooterMessage)` (Info, Warn or Error through the one footer
component, with its timer, Rule 128) and `Status()` (the same text as a state with no timer).
**A reason is shown in the footer or as the reason of a greyed key, nowhere else:** the package
imports neither lipgloss nor the theme (`TestTheRegistryDrawsNothing`).

| Code | Level | Sentence |
|---|---|---|
| `git-absent` | Warn | `Git is not installed or not on the PATH` |
| `git-too-old` | Warn | `Git <version> is too old: DevDesk needs <minimum> or later` |
| `git-version-unreadable` | Warn | `Cannot read the git version — DevDesk needs <minimum> or later` |
| `worktrees-need-newer-git` | Warn | `Listing worktrees needs git <release> or later — this git is <version>` |
| `writes-need-linux` | Warn | `Git writes are available on Linux and WSL2 only for now` |
| `not-a-repository` | Warn | `Not a git repository` |
| `folder-gone` | Warn | `Folder no longer exists` |
| `audit-refused` | Warn | the finding's own sentence (`gitaudit.Finding.Message()`), for example `Unknown setting in this repository's .git/config: foo.bar` |
| `audit-unreadable` | Error | the same, for a configuration that could not be read, then ` — check logs` |
| `head-detached` | Warn | `HEAD is detached: no branch is checked out` |
| `no-upstream` | Warn | `This branch has no upstream` |
| `no-commit` | Warn | `This repository has no commit yet` |
| `bare-repository` | Warn | `This is a bare repository` |
| `branch-elsewhere` | Warn | `<name> is checked out at <path>` (a switch, GG-26a; the path is the one `for-each-ref` gave, `%(worktreepath)`, made drawable, credentials masked, the home folder written `~` and cut from its front at 36 cells, and the branch name at 22, so that the place is whole on an 80-column footer, which is cut from its end; the branch delete, GG-29, says it the same way) |
| `already-on` | Warn | `Already on <branch>` (a switch to the branch that is checked out) |
| `branch-not-found` | Warn | `Branch not found` (a switch to a branch deleted since the list was read: the references are read again) |
| `branch-name-unsafe` | Warn | `This branch name cannot be switched to from DevDesk — use a terminal` (`HEAD`, `-`, or a name the executor refuses: `gitexec.SwitchableBranch`) |
| `operation-in-progress` | Warn | `<A merge\|A rebase\|A cherry-pick\|A revert\|An am session\|A cherry-pick or revert> is in progress: finish or abort it in a terminal` (a switch; the operation is read from the files git leaves, `gitlock.Detect`) |
| `conflicts-unresolved` | Warn | `Resolve the conflicts before switching: <up to three files and the count of the rest>` (a switch while the index holds unmerged entries) |
| `switch-partial-clone` | Warn | `Partial clone: switching may need files that are never downloaded from here — switch in a terminal` |
| `switch-overwrite` | Warn | `Local changes would be overwritten by switching to <branch>: <up to three files and the count of the rest>` (a switch; a changed file is one the two branches differ on, `gitgraph.SwitchOverlap`; each name by its end, 14 cells, the whole cut at 60) |
| `switch-unchecked` | Warn | `Too many files to check before switching to <branch>: switch in a terminal` (the status or the list of differences was cut at its cap, so the overlap cannot be told) |
| `switch-unreadable` | Warn | `Git could not read some folders: switch to <branch> in a terminal` (DEVDESK-1067: the status misses folders git could not open, or its warnings were cut short, so a changed file in them cannot be compared with the branch) |
| `switch-submodule` | Warn | `Switching to <branch> would delete the files of a submodule: <paths> — switch in a terminal` (the branch turns a submodule whose folder holds files into a file, a link, a directory or nothing: the files of a submodule are no part of the status, "Switching a branch") |
| `switch-lfs-config` | Warn | `Switching to <branch> changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal` (the branch changes the `.lfsconfig` that says which server Git LFS talks to and routes files to the `lfs` filter, or, when the attributes of the branch could not be read in full (git before 2.40, an output cut at its cap), changes a `.gitattributes` or an `.lfsconfig` while the configuration declares the `lfs` filter) |
| `switch-ignored` | Warn | `Ignored files would be overwritten by switching to <branch>: <up to three files and the count of the rest>` (an ignored file of the work tree is at a path the branch tracks and the current commit does not, `gitgraph.IgnoredOverwrite`; checked before git is asked, which it refuses too; each name by its end, 14 cells, the whole cut at 60) |
| `switch-filter` | Warn | `Switching to <branch> would run a filter program of this machine on its files: switch in a terminal` (the attributes of the branch route files to a filter driver the machine declares and that is not Git LFS: `filter=crypt`) |
| `switch-attributes` | Warn | `Switching to <branch> changes attribute files while one of this repository's is tracked nowhere: switch in a terminal` (the branch changes, adds or removes a `.gitattributes` and the work tree holds one the index does not track, ignored or not, at the top or in a folder of a file the switch writes: git reads the new index's attribute files first and the work tree's for what it lacks, so a macro defined in one and used by the other makes a file go through a driver neither the work tree's attributes nor the commit's say alone) |
| `switch-incomplete` | Error | `Switch did not complete: HEAD is on <branch> — check logs` (git began the switch and failed or was cut; `a detached commit` or `an unknown branch` when HEAD is not on a branch or could not be read) |
| `switch-file-in-use` | Error | `Cannot update <file>: it is in use by another process` (GG-26c; said only for a cause that was proved, never from git's text: the probe of `internal/fileinuse` got a sharing violation on the file itself, Windows only; it is produced on Windows alone, and there the writes are greyed, so in production not yet) |
| `switch-path-too-long` | Error | `Cannot update <path>: its path is too long for this system` (GG-26c; the file, or the folder git could not create on the way to it, when git's own line names a path the switch writes) |
| `switch-file-failed` | Error | `Cannot update <file>` (GG-26c; git said it could not write a file of the switch and no cause was proved; git's words are in the log only) |
| `switch-partial` | Error | `Switch did not complete: HEAD is on <branch>, <n> files not updated` (GG-26c; `1 file`, `2 files`; HEAD moved and files of the other branch are still in the work tree) |
| `switch-unchanged` | Error | `Switch did not complete: HEAD is on <branch>, no file was changed` (GG-26c) |
| `branch-exists` | Warn | `Branch <name> already exists` (creating a branch, GG-28; nothing is moved or replaced, a forced creation is not offered) |
| `branch-name-conflict` | Warn | `Branch <name> cannot be created: branch <other> is in the way` (GG-28; `<other>` is a directory of the new name or the new name is one of it, or the two differ by case alone: `gitgraph.BranchConflict`, the first of the list in the order given) |
| `branch-name-refused` | Error | `Git does not accept this name` (GG-28; the local rule, `gitgraph.BranchNameProblem`, is stricter than git and let the name through, then `gitread.CheckBranchName` said no; git's words are in the log only) |
| `branch-not-created` | Error | `Branch <name> was not created — check logs` (GG-28; git began the creation and did not complete it for a cause that has no sentence of its own) |
| `created-not-switched` | Warn | `Created <name> — not switched: <reason>` (GG-28, "create and switch": the branch exists and the switch after it was refused or failed; the reason is the switch's own sentence, a lock's or the failure's, cut with an ellipsis so the line fits 80 cells, the name is kept) |
| `local-branch-exists` | Warn | `Local branch <name> already exists` (GG-30, `enter` on a remote branch whose local name is taken, whatever that branch is on: nothing is moved, replaced or switched to) |
| `remote-not-trackable` | Warn | `<name> cannot be tracked: <reason>` (GG-30; the reason is one of a closed list, `gitgraph.ResolveTrack`: `it is not a remote branch`, `it only points at another remote branch` (`origin/HEAD`), `it does not name a commit`, `the remotes could not be read in full`, `no remote fetches into it`, `several remotes fetch into it`, `its remote does not fetch it under its own name`, `its remote excludes some branches from its fetch`, `its local name cannot be a branch name`; the remote is never guessed) |
| `created-not-tracked` | Error | `Created <name> — its upstream is not <upstream> — not switched: check logs` (GG-30; the branch was made and its upstream could not be set up, or reads back as another reference than the line: HEAD and the files are as they were; the two names share the cells the line leaves, the new branch first) |
| `branch-delete-current` | Warn | `Cannot delete the current branch` (GG-29; the branch checked out in this work tree, refused before any command) |
| `branch-not-merged` | Warn | `<name> has <count> not merged into <branch>` (GG-29; the commits the branch holds that HEAD does not, counted fresh by `gitread.ReadBranchMerge`; `<count>` is a closed phrase, `1 commit`, `3 commits` or `more than 1000 commits` when the count stopped at its cap, and `<branch>` is `HEAD` for a detached HEAD; there is no forced delete) |
| `branch-not-in-upstream` | Warn | `<name> has <count> not pushed to <upstream>` (GG-29; the branch is ahead of an upstream that exists, same closed count phrase) |
| `branch-unpushed` | Warn | `<name> has not been pushed` (GG-29; a notice of a deletion that goes on: no upstream, or an upstream that is a local branch) |
| `branch-upstream-gone` | Warn | `The upstream of <name> no longer exists` (GG-29; a notice of a deletion that goes on) |
| `branch-delete-name-unsafe` | Warn | `This branch name cannot be deleted from DevDesk — use a terminal` (GG-29; `HEAD`, `@{-1}` and any name the executor cannot take literally, `gitexec.SwitchableBranch`) |
| `branch-delete-unmerged` | Warn | `<name> was not deleted: it is not fully merged` (GG-29; git refused the safe delete although the view had judged the branch merged: the branch or HEAD moved; nothing was deleted) |
| `branch-not-deleted` | Error | `<name> was not deleted — check logs` (GG-29; git did not complete the deletion for a cause that has no sentence of its own, git's words are in the log only) |
| `branch-prune-nothing` | Info | `Nothing to prune` (GG-29b; `P` found no merged branch it may delete, and none that it kept because it was never pushed) |
| `branch-prune-nothing-kept` | Info | `Nothing to prune — <count> kept` (GG-29b; `<count>` is a closed phrase, `1 not pushed branch` or `3 not pushed branches`: the merged branches `P` kept because they were never pushed or are ahead of their upstream) |
| `branch-prune-default-unknown` | Warn | `The default branch cannot be read: too many remote branches — prune in a terminal` (GG-29b; the list of remote branches was cut, so the default branch of a remote may be among the ones not read and nothing is pruned without knowing it) |
| `stage-clean-filter` | Error | `This file has a clean filter defined by the repository: staging would run it`, or `<n> files have a clean filter ...` (GG-31; the audit refuses every write in a repository whose own files declare a filter, and this sentence replaces its own when a file asked for is routed to such a filter) |
| `stage-conflict` | Warn | `Resolve the conflict in an editor first: staging would mark it resolved` (GG-31; `space` on a conflict row: `add` records it resolved and `restore --staged` erases its stages) |
| `stage-submodule-missing` | Warn | `Staging a submodule whose folder is missing would remove it from the index` (GG-31) |
| `unstage-unborn-changed` | Warn | `Unstaging this file on a branch with no commit would lose the version you staged` (GG-31; `rm --cached` refuses a staged file changed since and the executor has no force) |
| `nothing-to-stage` | Info | `Nothing to stage` (GG-31; the `All changes` row with nothing the status can stage) |
| `stage-status-incomplete` | Warn | `Not every change is listed: stage them from a terminal` (GG-31; "stage all" of a status that was cut, that misses a folder git could not open (DEVDESK-1067), or of paths too long for a command line) |
| `stage-ignored` | Warn | `<file> is ignored: DevDesk never forces it in` (GG-31; git refused an ignored file) |
| `stage-line-endings` | Error | `Not staged: core.safecrlf refuses to convert the line endings of <file>` (GG-31) |
| `stage-path-too-long` | Error | `Cannot stage <file>: its path is too long for this system` (GG-31) |
| `stage-failed` | Error | `Staging did not complete — check logs` (GG-31; git's words are in the log only) |
| `unstage-failed` | Error | `Unstaging did not complete — check logs` (GG-31; git's words are in the log only) |
| `commit-unmerged` | Warn | `Resolve the conflicts first: a commit needs every file merged` (`N` on the Changes level with unmerged entries, GG-32; the sentence of a switch says "before switching", which is false for a commit) |
| `nothing-staged` | Warn | `Nothing is staged` (GG-32; a complete status with no staged row, or git's own refusal for a commit with nothing to commit) |
| `identity-unset` | Warn | `Git identity is not set (user.name, user.email)` (GG-32; the configuration only counts, never the environment, and git is given `user.useConfigOnly`) |
| `commit-hooks-unknown` | Warn | `Cannot tell which hooks a commit would run: commit from a terminal` (GG-33a, which replaces the `commit-hooks` refusal of GG-32; the probe of the hooks could not prove which hooks a commit would start, so the field could not name them: a `core.hooksPath` of the repository outside the work tree, the git directory and the home, a link out of them, a `..` after a link, a `core.hooksPath` of the user's files that cannot be seen in full, a call that failed otherwise than "not there", a probe past its bound; a repository that HAS hooks is no longer refused, the field names them) |
| `commit-signing-program` | Warn | `The repository sets gpg.program: refusing to run it` (GG-34; the shape is one of `gpg.program`, `gpg.openpgp.program`, `gpg.x509.program`, `gpg.ssh.program`, `gpg.ssh.defaultKeyCommand`, `gpg.<name>.program`, never the subsection) |
| `commit-signing-passphrase` | Error | `Signing needs a passphrase: unlock your key agent, or commit from a terminal` (GG-34, 76 cells) |
| `commit-signing-passphrase-ssh` | Error | `SSH signing needs a passphrase: unlock your key agent, or commit from a terminal` (GG-34, 80 cells) |
| `commit-signing-failed` | Error | `Signing failed: no secret key — nothing was committed` (GG-34; the reason is one of a closed list, git's words are in the log only) |
| `commit-not-made` | Error | `Commit did not complete — check logs` (GG-32; git's words are in the log only) |
| `nothing-to-stash` | Warn | `Nothing to stash` (GG-35; `N` at the Stash level greyed with it when the Changes level lists no staged, unstaged or untracked file) |
| `stash-not-recorded` | Warn | `Stashed, but the entry is not recorded as DevDesk's` (GG-35; the entry exists, with the untracked files, and the checks cannot call it the view's) |
| `stash-failed-unchanged` | Error | `Stash did not complete — your files are unchanged` (GG-35; the work tree was read again as it was) |
| `stash-failed-changed` | Error | `Stash did not complete — check your files and the stash list` (GG-35; never says unchanged) |
| `stash-gone` | Warn | `That stash entry no longer exists` (GG-36a; the SHA is not in the stack read right before the drop) |
| `stash-dropped-other` | Error | `Another stash entry was dropped (<SHA>) — the stash list changed during the drop` (GG-36a; the line git printed names another SHA, the record is not touched) |
| `stash-drop-failed` | Error | `Drop did not complete — check the stash list` (GG-36a) |
| `stash-memory-unread` | Warn | `DevDesk's stash record cannot be read — check logs` (GG-36a; the reason `D` is greyed with when the record is unreadable, never `Not created by DevDesk`) |
| `stash-record-not-updated` | Warn | `Dropped stash entry <SHA> — DevDesk's record was not updated` (GG-36a; the entry is gone, the record still names it, harmless) |
| `stash-local-changes` | Warn | `Working tree has local changes: commit or stash them first` (GG-36b; `enter` at the Stash level is greyed with it) |
| `stash-ignored-in-way` | Warn | `Ignored files are in the way of this entry: <files> — move them first` (GG-36b; three files at most and the count of the rest) |
| `stash-apply-conflict` | Error | `Stash applied with conflicts: <files>; the entry was kept` (GG-36b) |
| `stash-apply-failed-unchanged` | Error | `Stash was not applied — your files are unchanged; the entry was kept` (GG-36b) |
| `stash-apply-failed-changed` | Error | `Stash did not apply completely — check your files; the entry was kept` (GG-36b; never says unchanged) |
| `stash-applied-not-dropped` | Error | `Stash applied, but its entry was not dropped — check the stash list` (GG-36b) |
| `stash-applied-dropped-other` | Error | `Stash applied, but another stash entry was dropped (<SHA>) — the entry was kept` (GG-36b) |
| `stash-applied-entry-gone` | Warn | `Stash applied; its entry had already left the stash list` (GG-36b) |
| `commit-hook-failed` | Error | `<hook> hook failed (exit <code>) — nothing was committed` (GG-33a; the hook and its code are trace2's, indicative: `<hook>` is one of the six names git starts for a commit, `<code>` is what git saw, and nothing the trace says decides whether the commit exists) |
| `commit-hook-signal` | Error | `<hook> hook was stopped by signal <n> — nothing was committed` (GG-33a; said only when git's own line `error: <path> died of signal <n>` confirms it: trace2 gives 128 + n for both a signal and a hook that exits 143) |
| `commit-hook-not-started` | Error | `<hook> hook could not be started — nothing was committed` (GG-33a; trace2 code -1: a bad interpreter, measured) |
| `commit-hook-failed-unknown` | Error | `A commit hook failed — nothing was committed` (GG-33a; git exited 1 with hooks announced and the trace gave no hook, or a name outside the six: a hook can erase the start of its own trace) |
| `committed-hook-failed` | Warn | `Committed 1a2b3c4 on main — post-commit hook failed (exit <code>)` (GG-33a; HEAD advanced and its first parent is the HEAD from before, so the commit stays; git exits 0 when `post-commit` fails and only trace2 says it; the branch is cut to leave the end whole) |
| `commit-head-unexpected` | Warn | `HEAD moved during the commit — check logs` (GG-33a; HEAD is not where it was and the new HEAD is not a commit whose first parent was the old one, or HEAD could not be read to prove the commit) |
| `commit-hook-index-changed` | Warn | `The hook changed the staged files — check them before committing again` (GG-33a, Q1 a; the digest of `ls-files --stage -z` differs after a commit that was not made: git does not give the index back and DevDesk never restores it) |
| `commit-hook-modified-files` | Warn | `The hook modified <n> file(s) in the working tree` (GG-33a, Q7 a; `1 file`, `3 files`; counted from the status and the `lstat` of its paths before and after, whatever the outcome, and only when both reads were complete) |
| `commit-hook-skipped` | Info | `Git skipped <hook>: it is not executable` (GG-33a, Q6 a; a regular file with no execute bit, from the probe and from git's two `hint:` lines) |
| `commit-hook-added-files` | Info | `The hooks added <n> file(s) to the commit` (GG-33a, Q7 a; a commit that was made holds files that were not staged when it began: a hook ran `git add`, measured) |
| `commit-hooks-incomplete` | Info | `Hook results may be incomplete` (GG-33a; the trace of the hooks could not be read in full: it is past the 64 MiB read ceiling, or its file was not the regular file git made (a hook deleted or replaced it, with a link or a FIFO). A notice said in front of the success or failure sentence, and only when a hook was announced; the sentence of the outcome itself is unchanged, since "made" is read from HEAD) |
| `commit-hook-interaction` | Error | `Hook needs interaction: commit from a terminal — nothing was committed` (GG-33b, D244; a whole line of git's standard error holds `/dev/tty` and the ENXIO phrase (`no such device or address`, or `device not configured` on macOS), case aside, and the commit was not made; it decides the sentence only, a hook can print the line on purpose) |
| `committed-hook-interaction` | Warn | `Committed 1a2b3c4 on main — a hook needed a terminal` (GG-33b; the same line, and HEAD says the commit exists: a hook that went on without its terminal, measured with bash after `exec </dev/tty` and with the `\|\| true` of husky v4 and commitizen) |
| `commit-hooks-stopped` | Info | `Commit stopped — nothing was committed` (GG-33b; esc ended the command and HEAD did not move; a stop before git started is the plain `Cancelled`) |
| `committed-hooks-stopped` | Warn | `Committed 1a2b3c4 on main — post-commit hook was stopped` (GG-33b; esc ended the command and HEAD moved: the end is one of three closed tails, `post-commit hook was stopped`, `a hook was stopped` or `the stop came after it was made`) |
| `commit-stopped-lock-left` | Warn | `Lock found: index.lock — writes that need it fail until removed` (GG-33b; an `Lstat` after a stop found a lock under the git directory that the check before the write had proved absent; format `Lock found: %s — %s`, the end is closed: `writes that need it fail until removed` for `index.lock`, `HEAD.lock`, `packed-refs.lock`, `reftable/tables.list.lock` and `a lock file`, `writes to that reference fail until removed` for a `refs/…` path, e.g. `Lock found: refs/heads/main.lock — writes to that reference fail until removed`; the path is cut at its front to fit 80 cells, a hostile name is `a lock file`; a line of the footer with no timer; DevDesk never removes it) |
| `no-hook-output` | Warn | `No hook output yet` (GG-33a; `V` before any commit of this view ran hooks that printed something) |
| `local-changes` | Warn | `Working tree has local changes: <up to three files and the count of the rest>` (`F`, GG-22; each name by its end, 14 cells, the whole cut at 60) |
| `diverged` | Warn | `<branch> has diverged from <upstream>: nothing was changed` (`F`; the branch and the work tree are untouched, the fetch of the second case may have moved remote-tracking references) |
| `diverged-after-fetch` | Warn | `<branch> has diverged from <upstream>: the branch was not moved` (`F`, for a divergence only the fetch revealed: the remote-tracking references moved, so it does not say nothing was changed) |
| `remote-not-fetchable` | Warn | `The upstream cannot be fetched: <reason>`, the reason one of `it is a local branch`, `its remote name is not valid`, `its remote is not configured`, `it is not tracked under its remote's own name`, `its remote could not be read` (`F`) |
| `cannot-reach` | Error | `Cannot reach <remote>: <reason>`, the reason one of `gitnet`'s closed list ("Naming the failure of a network operation") |
| `push-no-upstream` | Warn | `No upstream for <branch>: creating one is not supported yet` (`Z`; the upstream is GG-25's) |
| `push-upstream-gone` | Warn | `<upstream> no longer exists: creating it is not supported yet` (`Z`) |
| `remote-not-pushable` | Warn | `The upstream cannot be pushed to: <reason>`, the reason one of the five of `remote-not-fetchable` or `its branch name is not valid`, `its remote is a mirror`, `its remote is a folder on this machine` (`Z`, "Z: push, fast-forward only") |
| `push-remote-differs` | Warn | `<branch> pushes to <remote>, not to <upstream remote>: push it in a terminal` (`Z`: `branch.<b>.pushRemote` or `remote.pushDefault` names another remote than the upstream's) |
| `diverged-push` | Warn | `<branch> has diverged from <upstream>: nothing was pushed — merge or rebase it in a terminal` (`Z`; `F` refuses a diverged branch too, so it is not advised) |
| `nothing-to-push` | Warn | `Nothing to push: <branch> has no commit <upstream> lacks` (`Z`) |
| `push-lfs` | Error | `Push is refused in a Git LFS repository: DevDesk does not run the pre-push hook that uploads LFS objects` (`Z`: the reason of the greyed key once the view has read that the repository uses LFS, and the refusal of the check right before the command, GG-24b, D227) |
| `push-lfs-unchecked` | Error | `Push is refused: too many files to check whether this repository uses Git LFS` (`Z`, a repository of more than 250 000 tracked paths with no examined path routed to LFS: it is not said to use LFS; greyed once a check has read it, as `push-lfs` is) |
| `push-rejected-behind` | Warn | `<upstream> has commits <branch> lacks: nothing was pushed — press F first` (`Z`, the remote's refusal of a non-fast-forward) |
| `push-remote-refused` | Error | `The remote refused the push, nothing was pushed: the server said: <reason>` (`Z`; the reason is the server's text, cleaned, masked and cut at 200 bytes) |
| `ssh-passphrase` | Error | `SSH key not accepted — it may need a passphrase: load it into an agent` |
| `auth-interaction` | Error | `Authentication needs interaction: run git <fetch\|push> in a terminal once` |
| `auth-interaction-window` | Error | `Authentication needs interaction: run git <fetch\|push> in a terminal once — a Windows helper may have opened a window` (WSL, a user helper that is a `.exe`) |
| `network-timeout` | Error | `<Fetch\|Push> timed out after <n> s` |
| `auth-or-network` | Error | `Authentication or network failure: <first line of git's error>`, cleaned, masked, cut at 200 bytes |
| `forge-redirected` | Error | `The forge redirected <remote>: set its final URL` (`F`, only when the fetch was sent the forge token and git says the forge answered a 3xx it did not follow: `gitexec.Result.TokenRedirected`, DEVDESK-1031; the remote by its name, never its URL) |
| `operation-running` | Warn | `An operation is already running on this repository` |
| `repository-changed` | Warn | `Repository changed since it was displayed — refreshed, try again` |
| `lock-held` | Error | `Another git process is running in this repository (<lock>)`, the lock named by its path below the git directory (`index.lock`, `refs/heads/x.lock`), `a lock file` when git did not say where |
| `check-failed` | Error | `Could not check the repository before changing it — check logs` |
| `lfs-not-installed` | Warn | `Git LFS is not installed: <n> file(s) would not be restored correctly` (`some files` instead of `<n> file(s)` when the examination was cut), listed by the actions that convert files |
| `lfs-may-download`, `submodules-not-updated` | Info | `This action may download LFS files from the network`, `Submodules are not updated by DevDesk`: notices a write that was made carries ("Submodules and Git LFS") |
| ten cell reasons | Warn | the sentences of the greyed cells of the key table |

A name a repository or a remote supplies goes through one function (`subject`), in this order:
escape sequences are stripped and the control and bidirectional characters that remain are
replaced (`components.Printable`), then a URL loses its credentials, query and fragment
(`logredact.URLs`, so `https://user:secret@host/x.git?token=1` reads `https://***@host/x.git`),
then it is cut at 60 cells. The order is the point: masking first let an escape sequence, a NUL or
a bidirectional mark inside the userinfo hide a password from the mask
(`TestACredentialIsMaskedWhateverHidesIt`). A
sentence another package wrote (the audit's) goes through `sentence`, the same treatment over a
whole line with a bound of 200 bytes. The sentence of a reason is a `Format` with `%s` verbs for
these subjects only, so a name that holds `%s` is shown as it is. A new reason is a row of the
registry with the level it is posted at and a sentence a user can read; the tests refuse a code
twice, a reason no action lists, a sentence that names something internal and a British spelling, and
`TestTheDocumentListsEveryReasonOfTheRegistry` holds this table to the registry: its codes, their levels and
the fixed words of each sentence.

### The cells of the table

The greyed cells of the key table carry their sentences (`keymap.GitReason...` constants, one
per sentence, used by `gitGreys`), and the registry takes them from there: the table and the
registry cannot say two things about one cell. `CellRefusal(grey)` returns the reason of a
cell, and the tests fail on a cell whose sentence the registry does not hold and on a cell reason
no cell of the table uses.

### What each action can meet

`gitgraph.ActionRefusals(action)` lists the codes an action of the key table can meet, and
whether the action is declared at all. **An action added to the table without a declaration
fails the suite** (`TestEveryActionOfTheTableDeclaresItsRefusals`): its story adds the reasons it
needs to the registry and lists them. The rules held by tests: every code listed is registered;
every write lists `writes-need-linux`, `audit-refused`, `audit-unreadable`, `operation-running`,
`repository-changed`, `lock-held` and `check-failed`; an action the table says is never greyed lists nothing; an action that
changes a repository or is refused by something cannot be declared never refused; and no reason
of the registry (a notice and the cell reasons aside) is listed by no action. What the last
column of the table says in prose and the registry does not hold yet (a dirty
tree, a diverged branch, a missing identity) is added with its action; the registry holds what
exists, not a guess at what will.

### The help

`gitgraph.HelpBindings(level)` builds the key bindings of a level's help from the table, in
table order: the action and what it does for each key the level binds, then `Greyed on <kind of
row>: <reason>` for each greyed cell. It cites no key of `ws`. `gitgraph.RefusalsHelpSection()`
is the section that lists the reasons that apply to the whole view, with no key in it.

`gitgraphtest.AssertHelp(t, level, content, check)` is the model test a view's help runs (Rule
114), with a `testutil.HelpCheck` built from the model in the states a key can be tried in: every
cited key is one the level binds or greys (`keymap.GitHelpKeys`) and one the view acts on when it
is sent; every action of the level is named with its key; every greyed cell has its key and its
reason. The condition of an action that the table words in prose is its story's sentence and is
not compared; the fixed reasons are. `gitgraphtest` imports `testing` and is imported by
`_test.go` files only (`TestOnlyTestsImportTheGitGraphTestHelper`).

### Limits

- The registry holds sentences, not the checks that raise them: whether a branch is checked out
  elsewhere or an upstream exists is read by the story of the action, and the registry only gives
  the reason a name.
- `operation-running` is the reason the view gives while one of its operations runs; the router's
  jobs registry is not read here.
- A greyed key's reason is a Warn at the footer. A refusal that names a resource (a branch, a
  remote) is built by its own constructor (`BranchElsewhere`, `CannotReach`); a story that needs
  a new name adds its constructor and its row, it does not format a sentence in the view.
- Windows and macOS are inputs of a pure function: nothing here ran on those systems.
- The registry says nothing about the audit's policy: `AuditRefused(finding)` shows what
  `gitaudit.Verdict.Refusal` returned, and a write is refused for a verdict that was not read.

## Graph layout — `internal/gitgraph`

The lanes of a commit graph, computed from the parents of each commit and
nothing else. The package is **pure**: it reads no file, starts no process,
imports no view and knows nothing of git's command line. `TestThePackageImportsNothingThatReachesOutside`
holds it to an allowlist of standard-library packages (`errors`, `fmt`,
`slices`, `sort`, `strconv`, `strings`), so a new import is a decision made in
that test. What it returns describes strokes and lane identities, not glyphs or
colours: those belong to the renderer.

```go
rows, next := gitgraph.Layout(commits, state) // commits newest first
```

`commits` is a `[]gitgraph.Commit{Hash, Parents}` in topological order, children
before parents (`git log --topo-order --format='%H %P'`). `state` is a
`gitgraph.LaneState`, the zero value for the first page and the `next` of the
previous call for the following ones. The input and `state` are never modified.
The same input always gives the same output, and **two calls on consecutive
pages give the same rows and the same state as one call on both** (the
property the fuzz target and `TestLayoutPagesEqualOneCall` hold, wherever the
cut falls).

### The algorithm

A *lane* is a column that waits for one commit. One row per commit, and a merge
is drawn on the row of the merge commit, with no connection row under it
(the "pipes" algorithm; `git log --graph` prints extra connection lines, which
a table with one row per commit cannot hold).

1. A commit that a lane waits for sits in that lane's column and carries its
   identity. Any other commit is a tip: it takes the first free column.
2. Parents are read in order, with repeats, empty hashes and the commit's own
   hash left out. A parent that a lane already waits for is **linked** to that
   lane by a connector on this row: a lane never waits for the same commit
   twice, so the width follows the lanes that are really open.
3. Only the first parent can **continue** the commit's lane in its column, and
   only when no lane waits for it. When one does, it is linked and the commit's
   lane ends; a later parent does not take the lane over. Every other parent
   that no lane waits for **opens** a lane in the first free column to the right
   of the commit, else the first free one on its left, else a new one. Free
   columns are filled, so the width does not creep. (A lane waits for B; C has
   parents B and X: C links to B's lane and X opens a new lane, though X is the
   first parent no lane waits for.)
4. A commit with no parent, or whose first parent was linked, ends its lane. A
   column freed on a row is not taken again on that row.
5. A lane never changes column while it lives. Trailing free columns are
   dropped from the state.

### What a `Row` holds

| Field | Meaning |
|---|---|
| `Hash`, `Column` | the commit and its column (can be past `Cells`) |
| `Width` | the columns the row spans, whether or not `Cells` holds them |
| `Cells` | at most `MaxLanes` (10) cells, one per column |
| `Hidden`, `Grouped()` | the columns past `MaxLanes` that `Cells` leaves out: the renderer groups them (a `…`); the state still tracks every lane |
| `Dropped` | parent links neither drawn nor tracked because `LaneCap` was reached |

A `Cell` is `Flags` (`Up`, `Down`, `Node`, `Left`, `Right`, `Join`), a `Lane`
identity and a `Link` identity. `Up`/`Down`/`Left`/`Right` are strokes that
reach the edge of the cell; `Join` marks where a connector of the commit
reaches a lane, either one it opens (`Down`, no `Up`) or one already open
(`Up` and `Down`), which is what tells a link from a crossing (`Left` and
`Right` with no `Join`). `Lane` is stable from the row that opens a lane to the
row that ends it, and the first parent carries it on: a renderer that colours by
`Lane` colours a lane the same along its whole length. `Link` is the lane of the
horizontal connector through the cell, the first lane it reaches going away
from the commit, so a connector takes the colour of the lane it joins. Lane
identities start at 1.

The cells of all the rows of a call are cut from a few shared chunks, so a call
allocates a handful of times, not once per row.

### Caps

| Cap | Value | Why |
|---|---|---|
| `MaxLanes` | 10 | columns drawn per row; wider rows are grouped (a starting value; the DevDesk repository itself reaches 3) |
| `LaneCap` | 256 | lanes tracked; bounds the work of a row and the size of the state. The widest merge in the Linux kernel has 66 parents |

Past `LaneCap` a commit still gets a row, in column `LaneCap`, but nothing more
is tracked for it and the row counts the links it could not keep in `Dropped`.
Only the first 2 x `LaneCap` parents of a commit are looked at (a repeat is
found through the lanes, not by comparing parents with each other): the others
are counted in `Dropped` and read no further, so a commit with a hundred
thousand parents costs what one with 512 does (`TestAHugeMergeIsBoundedWork`).
The fuzz target holds the invariants below on histories that stay under the
cap; `FuzzLayoutHostile` feeds input no git would print (loops, repeated and
empty hashes, parents anywhere) and holds that nothing panics, that the output
is the same twice and across pages, that every row keeps its shape and that
the state waits for no commit twice.

### Shallow and partial histories

A parent that is not in the list (a shallow boundary, a filtered history, the
end of a page) keeps its lane open to the end. `LaneState.Pending()` lists the
hashes the open lanes still wait for, in column order: after the last page of
a complete history it is empty, and what it holds is what the history does not
contain. The layout does not decide whether that is a page boundary or a
boundary of the repository; the caller knows.

A list that is not in topological order is a caller's fault and never a crash
(a commit that no lane waits for is a tip), but the lanes then mean nothing.

### Invariants held by the tests

`FuzzLayoutInvariants` (seeded, and run as a plain test over 300 derived
histories on every `mise run test`) holds, on valid histories:

- a lane keeps its column and its identity as long as it lives;
- a lane that goes down on one row comes up on the next, in the same column
  with the same identity, and none appears from nowhere;
- the lane of a commit arrives (`Up`) if and only if an earlier row named it as
  a parent;
- every parent is linked exactly once: the `Join` cells of the row, plus the
  commit's own `Down`, number the commit's parents;
- no lane is left open after the root;
- the width of a row is its node's column or its last open lane, the
  horizontal strokes run from the node to the farthest `Join` and nowhere else,
  and each takes the lane of the first `Join` it reaches (`checkGeometry`);
- two pages give what one call gives.

The golden tests draw each history in ASCII, two characters a column: a linear
history, a branch that joins the main line, a merge of two parents, an octopus
merge, a link that crosses a lane, a fork that takes a free column on the left,
several roots, a new tip taking a freed column, shallow boundaries and the
degenerate inputs (repeated parent, a commit its own parent, an empty hash).

### Synthetic histories — `internal/gitgraph/synth`

`synth.Generate(synth.Spec{Seed, Commits, Branches, MergeRate, OctopusRate})`
builds a history in memory, newest first, with one root: the branches grow at
the same time, a merge takes the head of one other branch (an octopus of three
to `synth.MaxOctopusParents` heads for `OctopusRate` of the merges), and a
merged branch carries on or starts again from the merge, one time in two. The
width of the drawing is the number of branches. `synth.Standard(commits,
branches)` is the corpus the benchmarks use (merge rate 0.12, octopus rate
0.05, seed 1), over `synth.Sizes` (500, 5 000, 50 000 commits) and
`synth.BranchCounts` (2, 10, 40).

The output depends on the seed and on nothing else, the Go version included
(the random source is PCG, whose sequence the standard library fixes):
`TestTheCorpusDoesNotMove` pins the first hash and the merge counts of one
corpus, so a change of generator cannot move every benchmark without a word.
The package is test support: only `_test.go` files import it
(`TestOnlyTestsImportTheGenerator`), and it reads no repository. A benchmark
that needs a real repository (reading `git log`) belongs to the git test
harness.

### Benchmarks

Nothing in the normal suite asserts a duration; `go test` and `mise run ci`
never run a `Benchmark*`.

```bash
go test ./internal/gitgraph -run '^$' -bench . -benchmem -count=10
go test ./internal/ui/datatable -run '^$' -bench BenchmarkGraph -benchmem -count=10
```

| Benchmark | Package | Measures |
|---|---|---|
| `BenchmarkLayout` | `gitgraph` | the layout of 500, 5 000 and 50 000 commits over 2, 10 and 40 branches |
| `BenchmarkLayoutPaged` | `gitgraph` | 5 000 commits 500 at a time, each page on the state of the one before |
| `BenchmarkGraphSetItems` | `datatable` | `SetItems` over a commit table with a graph column, 500 to 10 000 rows (it rebuilds every cell of every row) |
| `BenchmarkGraphView` | `datatable` | one frame, 120x40, over a page of 500 commits |
| `BenchmarkGraphMemory` | `datatable` | the heap held after 1 page and after 10 (`heap-MB`) |

The graph cell of the `datatable` benchmarks is a stand-in drawn with box
characters from `gitgraph.Row`: it measures the table alone, with a cell that costs about what the real one
does. The renderer is `internal/ui/gitgraph/lanedraw` (below) and its own benchmarks are
`BenchmarkDrawPage` (`lanedraw`) and `BenchmarkTheGraphLevelWithLanes` (`gitview`: `SetItems`, `View` and both together over a page of 500 commits
of the synthetic corpus). The results of the layout, the conditions and the comparison with
the budget are in `docs/measurements/2026-12-05-git-graph-layout.md`.

### Rendering — `internal/ui/gitgraph/lanedraw`

`lanedraw.Draw(row, glyphs, maxCells) Drawing` turns one `gitgraph.Row` into the text of the Graph cell and says which
lane every stretch of it belongs to (`Drawing{Text, Cells, Runs []Run{Cells, Lane}}`). It imports `gitgraph` and
`go-runewidth` and nothing of the views; the colours are not here, `gitview` maps a lane to `theme.LaneStyle`.

**The cell is plain text** (Rule 122): no escape sequence, one rune and one cell per glyph (the grouping marker is two of
each), so the table measures and cuts it before colouring it. The colour goes through `Column.Spans`: one span a run,
`theme.LaneStyle(run.Lane)`, so a lane has the same colour on every row it crosses, a connector takes the colour of the
lane it joins (`Cell.Link`) and the grouping marker is dim (lane 0). On the cursor row the spans repaint
`ColorTableLineSelected` and bold, and the lane colours reach 3:1 on it on every theme
(`docs/architecture/ui-components.md`, "Lane colours"). Two columns a lane: its glyph and the stroke towards the next.

**Two glyph sets.** Unicode: `●` the commit, `│` a lane, `─` a stroke, `╮ ╭ ┬` a connector that opens a lane, `┤ ├ ┼` a connector
that joins a lane already open (`┼` only when the connector goes on past it), and a lane crossing a connector is a plain
`│` between two strokes (`├─│─●`), so a crossing is not read as a join. ASCII: `* | - + / \`, in the order the layout's own tests
draw in (`+` a join onto an open lane, `\` and `/` a connector that opens one, from the left or from the right). The ASCII
drawing of every golden history is the one `gitgraph` prints for itself.

**The set is chosen, never configured.** `lanedraw.Auto()` reads `runewidth.DefaultCondition.EastAsianWidth`, the condition
`go-runewidth` takes from the locale and `RUNEWIDTH_EASTASIAN` and the one signal the application has about how the terminal draws an
ambiguous-width character: under it `●` and the box characters are two cells on the terminal and one for the table (which measures with
`x/ansi`), so every column after the graph would shift. There it is ASCII, and only ASCII; otherwise Unicode. Neither set holds an emoji, a variation
selector or a joiner (`TestSetsHoldNoEmojiAndNoVariationSelector`), and no user setting exists (`app.gauge_glyph` is the gauge's, which has a single glyph to choose;
the lanes need the whole set to change, which the locale already says). The set is read when the rows are drawn; a locale
that changes while DevDesk runs is not noticed until the next page or window size.

**Grouping.** The budget is `maxCells`, between `MinCells` (4) and `MaxCells` (19, ten lanes without the last stroke).
A row that spans more columns than fit, or that the layout grouped past `MaxLanes`, draws the first `(maxCells-2)/2` columns and a marker
(`…`, or `..` in ASCII) for the rest, so the Commit, Subject, Author and Date columns never move. A commit whose column is in the
group is still drawn, in front of the marker (`●…`, `*.`), in the colour of its lane when the layout kept it. The view
gives the lanes what the window leaves after the columns that are never dropped: `graphBudget(width) = width - 32`
(two borders, the padding of three columns, the 8-digit hash, the 16 cells of Subject), clamped to that range.

**The column's width follows what it draws.** `commitRow` keeps the layout `Row` and the drawing; the Graph column is `SizingFixed`
and `datatable.SetColumnWidth` gives it the widest drawing, at least its 5-cell title: a linear history takes 5 cells, an
octopus 7, ten lanes 19. It is the first column, so it is never dropped, and a fixed column is never shrunk, so the solver
cuts the Subject and drops the optional columns before it touches the lanes (Rules 106 and 116). On a resize that changes the budget the
rows are drawn again from the layout they hold (`redrawLanes`, the cursor stays); a reference or HEAD answering late does not
move a lane (`relabelCommits` keeps the layout).

**The layout runs where the page arrives**, in `Update` (`setCommits`, which `handleCommits` calls), never in a render. It is pure and
bounded; on 500 commits it costs 27 to 150 µs and the drawing 50 to 260 µs (below). The `LaneState` the layout returns is kept (`Model.paging.lanes`) and the next page is laid out from it (`appendCommits`), which gives the
rows one call on both pages would give (`TestLayoutPagesEqualOneCall`, and on a real history of more than 1 000 commits with merges, `TestThePagesOfALongHistoryDrawWhatOneReadDraws`). A page that answers `ErrStaleCursor` starts again from the empty state (see "Pages and the next read").

**Measure, 500 commits, `go test -bench -count=5`** (`SetItems` is `setCommits`: layout, rows, labels, the table's `SetItems`, its measure
and the column width; `View` is the table's frame at 100x30, 28 rows):

| Synthetic history | `SetItems` | `View` | both |
|---|---|---|---|
| 2 branches | 5.4 ms | 0.67 ms | 6.3 ms |
| 10 branches | 6.3 ms | 1.2 ms | 7.8 ms |
| 40 branches | 6.6 ms | 1.1 ms | 8.2 ms |

The layout and the drawing are 2 to 5 % of that; the table's own rebuild, measure and render are the rest. The first screen has no measured threshold yet:
nothing in the suite asserts a duration.

## Executor

`internal/gitexec` is the one place DevDesk starts git (DEVDESK-897, D212). It is a leaf of the module: its only
imports of DevDesk are `internal/logredact`, `internal/gitversion` and `internal/gitexec/rootguard` (itself a leaf). `internal/git`
(the status, sync, archive and clone of `ws`) goes through it since GX-5 ("Migration of `internal/git`", below), and so
do the audit of the local configuration (`internal/gitaudit`, below) and the reads of the view (`internal/gitread`,
"Reading"). The guards that make it the only way and the control of the processes it starts are the sections
"Guards" and "Process control", and this section says what the executor does today.

```go
res, err := gitexec.Run(ctx, gitexec.Spec{
    Repo: root, Profile: gitexec.Read, Sub: "log",
    Opts: []string{"--format=%H", "-n500"}, Revs: []string{"refs/heads/main"}, Paths: []string{"src"},
})
```

### The command

The argv is built from the parts of the `Spec`, never from a string: `git <Sub> <forced options>
<Opts> --end-of-options <Revs> -- <Paths>`, each delimiter only when something follows it, bar one: `log`,
`show`, `diff` and `rev-list` get the `--` after their revisions even with no path, because git refuses
`log HEAD` as ambiguous ("both revision and filename") when the work tree holds a file called `HEAD` or `main`,
`--end-of-options` or not, and a repository that carries such a file would make every read fail
(`TestAFileNamedLikeARevisionDoesNotMakeItAmbiguous`, `closesRevs`). A value that
came from a repository (a branch, a tag, a file name) goes in `Revs` or `Paths` and is never an option
(`TestHostileRevisionsAndPathsAreLiteral`: `--output=/tmp/x`, `-p`, `:(top)x`, `*`, `:/`, `-` and
`--help` create nothing and act literally, on twenty subcommands); `GIT_LITERAL_PATHSPECS=1` makes a
path a file name. `rev-parse` prints `--end-of-options` back unless `--verify` is among the options.

- `Sub` is one or more lowercase words (`stash push`) and must be on the closed list of its profile
  (`rules`, `rules.go`): a subcommand is added by the story that needs it, with the profile it belongs
  to, which is when its vectors get looked at. Nothing there starts a configured tool (`difftool`,
  `mergetool`, `submodule foreach`, `bisect run`, `rebase --exec`, `credential`, `help`).
- `Opts` are a **closed list per subcommand and profile**, spelled in full, each classified as a flag
  (the bare name), an option that takes a value (**only the glued form**, `--grep=x`: git reads
  `--grep x` as `--grep=x`, so a bare one would swallow the `--end-of-options` and read the first
  revision as an option) or one whose value is optional and glued (`--abbrev`, `--porcelain`).
  `TestNoOptionTakesTheNextElementAsItsValue` runs every form of every option with a hostile
  revision (`--output=<file>`, `--format=tgz`, `--upload-pack=<program>`) and shows no file is written
  and no program starts, and `TestGitReadsNoValueAfterAFlag` asks git itself that a flag leaves the
  next element alone. Each starts with `-`, carries
  its value glued (`--format=%H`, `--create=name`) and is on the list of its subcommand, so an
  abbreviation git would resolve (`--upload-pac` is `--upload-pack`), a short form (`archive -o` writes a
  file, `-S` signs) and a bundle (`-zc`) are `ErrInvalidSpec`, as is any option a later git adds. A few
  are also refused by name whatever the list says, and so is any prefix of one of them:
  `--upload-pack`, `--receive-pack`, `--exec`, `--remote`, `--output`, `--ext-diff`, `--textconv`,
  `--open-files-in-pager`, `--paginate`, `--show-signature`, `--gpg-sign`, `--sign`, `--submodule`,
  `--recurse-submodules`, `--force`, `--multiple`, `-o`, `-O`, `-S`, `-f`, `-D`, `-C`, and, for the switch of GG-26a, `--discard-changes`, `--orphan`, `--ignore-other-worktrees`, `--overwrite-ignore`, `--guess`, `--merge`, `--conflict` and `--autostash`. A value is
  restricted where it matters (`archive` takes `--format=tar` or `--format=zip` only, since any other
  name may be a `tar.<format>.command` the repository defines). Some forms are closed to the one that
  reads: `config` needs `--get`, `--get-all`, `--get-regexp` or `--list`; `symbolic-ref` of `Read`
  takes the one name; `remote` takes no revision and `remote get-url` one; `commit` takes none; a
  `push` names a remote and a refspec.
- **A switch is one branch** (`checkSwitch`, `internal/gitexec/switch.go`, called from `validate`; GG-26a): exactly one revision and no path (`git switch` reads no pathspec, and refuses the closing `--`, so `switch` is not in `closesRevs`), the options `--no-guess` and `--no-overwrite-ignore` given, and the revision a name `gitexec.SwitchableBranch` accepts: not `HEAD`, not `-` (git rewrites it to the previous branch), and a name a reference can have (`@` and `@{` fail it, a `..`, a control or bidirectional character, a name over 255 bytes too). A leading dash is accepted: after `--end-of-options` it is literal (`TestASwitchNameWithALeadingDashIsLiteral`, on git 2.47; read on 2.32 from `builtin/checkout.c`, where a command with no pathspec has the option stripped and the first argument is the name). A switch that creates a branch (`--create`, `-c`, `-C`, `--force-create`) is refused by name, and so are `--track`, `-t` and `--no-track` (they create the branch of a remote one: GG-30 tracks by `branch --no-track`, `branch --set-upstream-to` and a plain switch, D239), and the rule no longer lists `--create`. The rule lists `--no-guess`, `--no-overwrite-ignore`, `--track`, `-t`, `--no-track`, `--quiet` and `-q`; `--detach` and `-d` were removed (no story detaches). `TestASwitchCannotForceDiscardMergeOrDetach` runs the options of the list of what must stay out, abbreviations (`--disc`, `--mer`, `--auto`) and bundles (`-fq`) included.
- **An upstream setting is one shape** (`checkBranchSetUpstream`, `internal/gitexec/branch.go`, called from `checkBranch` when `--set-upstream-to` is given; GG-30, D239): `Opts` is exactly `--set-upstream-to=<refs/remotes/remote/branch>` glued (`ValidRemoteTrackingRef`: never a short name, a local branch, a tag or a pattern), ONE name `CreatableBranch` accepts (without a name git acts on the current branch), no path and no other option. `--set-upstream-to` used to be exempt from `branchForms`; `--unset-upstream` still is (no production caller, a follow-up removes it). See "Tracking a remote branch (GG-30)".
- **Staging and unstaging are three shapes** (`checkAdd`, `checkRestore`, `checkRm`, `internal/gitexec/stage.go`, called from `validate`; GG-31, D241): `add -- <path>...` (no option, no revision, at least one path; `--all` is named in the refusal because `check-attr` and `branch` accept it and it cannot be a refused option for everyone), `restore --no-recurse-submodules --staged -- <path>...` (exactly `--staged`, at least one path; `--worktree`, `-W` and `--source` left the rule) and `rm --cached -- <path>` (exactly `--cached` and ONE path; `-r`, `-f`, `--ignore-unmatch` and `-n` left the rule, so a folder is never removed from the index by recursion). `-A`, `-u`, `-N`, `-n` and `-v` left the `add` rule. No form takes a revision, so no `--end-of-options` is written; every path follows the `--` that `buildArgv` always writes, and `GIT_LITERAL_PATHSPECS=1` makes it a file name. The paths stay in the argv and not in `--pathspec-from-file` (measured to work, but the executor judges structure and cannot judge a reader). `TestAStageIsOneShape`, `TestAnUnstageIsOneShape`, `TestAnUnstageOnAnUnbornBranchIsOneShape`, `FuzzAStageSpec`, `TestNoRefusedOptionIsAPrefixOfAnAllowedOption`, `TestTheStageFormsNeverForceAndNeverWidenOnGit`, `TestHostileNamesAreLiteralForEveryStageForm`. See "Staging and unstaging (GG-31)".
- **A stash drop is one shape** (`checkStashDrop`, `internal/gitexec/stash.go`, called from `validate`; GG-36a, D247): `stash drop --end-of-options refs/stash@{<n>}`, `<n>` being 0 or one to six digits without a leading zero (`checkStashRevision`), one revision, no option (`-q` would remove the line the view reads back), no path and no standard input. `stash clear` is a form of no profile (`TestStashClearIsNoFormOfAnyProfile`). See "Dropping a stash entry (GG-36a)" for why the rank and not the SHA.
- **A stash apply is one shape** (`checkStashApply`, `internal/gitexec/stash.go`; GG-36b, D248): `stash apply -q --end-of-options <full SHA>`, no `--index`, no path, no standard input. `stash pop` is a form of no profile (`TestStashPopIsNoFormOfAnyProfile`). See "Popping a stash entry (GG-36b)".
- **A stash push is one shape** (`checkStashPush`, `internal/gitexec/stash.go`, called from `validate`; GG-35, D246): `stash push --include-untracked --message=<msg>`, no revision, no path, no standard input. The rule accepts `-u`, `--include-untracked`, `--message=<msg>` and `-q`, `--quiet` only (`TestStashPushOptionsTheViewNeverSends`): `--keep-index`, `-k` and `--no-keep-index` left the list (the story never keeps the index), and `--all`, `--patch`, `--staged`, `--pathspec-from-file` and `--force` were never on it (`TestStashPushNeverForcesNorTakesTheIgnoredFiles`). **It runs without `GIT_LITERAL_PATHSPECS`** (`withoutLiteralPathspecs`, `run.go`; `TestOnlyStashPushRunsWithoutLiteralPathspecs`): with the variable git 2.47 makes the entry and leaves the untracked files in the work tree, because the pathspec it builds to remove them is read as a name. The exception is scoped to `WriteLocal` `stash push` and is safe because the form takes no pathspec, which is exactly what the check holds; every other form keeps the variable. The message is one `--message=<msg>` option, glued, and is a message whatever it looks like (`TestStashPushMessageIsAMessageWhateverItLooksLike`). **`reflog` is a `Read` form** (display only: `--format`, `-n<n>`, `-<n>`, `--max-count` and at most one revision; `expire`, `delete` and `exists` are no `Sub`, `TestReflogIsAReadFormOfTheReadProfileOnly`, `TestReflogAllowsTheDisplayAndNothingThatWrites`, `TestAReflogRevisionNamedLikeAVerbExpiresNothing`), in `closesRevs` so its revisions are closed with `--` and a work tree that holds a file named `refs/stash` cannot make it ambiguous (`TestReflogClosesItsRevisionsSoAFileNamedLikeTheReferenceIsNoPath`), and in `noFilterForms` (below).
- **`--not` is the one revision toggle of `rev-list`** (GG-27): a flag with no value, in the `Read` rule, so that `--branches --tags --remotes` between two of them are excluded and what follows is counted (`ReadUnreachable`). `--all` is not in the list and is not needed: it names `HEAD` and the `HEAD` of every work tree, which is the trap measured in "The commits a detached HEAD would leave behind".
- `diff`, `show`, `log` and `stash list` get `--no-ext-diff --no-textconv`; `status` and the same four
  get `--ignore-submodules=dirty`; `fetch` and `ls-remote` get `--upload-pack=git-upload-pack`, `push`
  gets `--receive-pack=git-receive-pack`, and `switch`, `restore`, `fetch` and `push` get `--no-recurse-submodules` ("What runs, action by action"). These are options because git keeps the first
  `remote.<name>.uploadpack`, `receivepack` and `core.gitProxy` it reads, so a value from the command
  line cannot replace the one in `.git/config`, and because `submodule.<name>.ignore` of `.git/config`
  beats a `-c diff.ignoreSubmodules` while the option of the command beats it.
- **A forge token** (`Spec.Token` with `Spec.TokenOrigin`, `Network` `fetch` and `ls-remote` only, a remote named as the
  first Rev) is offered as a Basic header of the environment, never in the argument list, scoped to the origin
  (`http.<origin>/.extraHeader`, origin = scheme, host, port). `tokenFor` asks git for the URL it would contact
  (`ls-remote --get-url <remote>`: every rewrite applied, a legacy `.git/remotes` file read) and sends the token
  only when that URL is an http(s) URL **of the origin the token was chosen for**, the repository's own configuration
  (anything but the system and global files) holds no `url.<base>.insteadOf` or `pushInsteadOf` whose prefix starts the
  remote's URL (`rewrittenLocally`, any matching local rule counts) and no setting that shapes the connection
  (`redirectsConnection`, `connection.go`: `http.proxy`, `http.<url>.proxy`, `remote.<name>.proxy`,
  `http.curloptResolve`, `http.sslVerify` or `proxySSLVerify` not true, `http.sslCAInfo`, `sslCAPath`, `sslCert`,
  `cookieFile`, `extraHeader`, `followRedirects`, `proactiveAuth`, `pinnedPubKey`, `sslBackend`...). Otherwise no
  token is sent and `Result.TokenWithheld` is true when the remote is http(s); an ssh remote has no use for it, and
  nothing is said. **A token never follows a redirect (DEVDESK-1031):** the token comes with
  `http.<origin>/.followRedirects=false`. git judges the scope of `http.<origin>/.extraHeader` once, on the URL it was
  given, and with its default `followRedirects=initial` a 3xx on the first request moves the base of every request that
  follows: measured on git 2.47.3 (curl 8.14.1) against a real smart-HTTP server behind a 302, curl strips the header
  from the redirected `GET info/refs` but git sends it on the `POST git-upload-pack` to the new base, for another host,
  another port of the same host and from https to plain http alike (the earlier note here said a redirect did not carry
  it: its witness answered 404, which stops git before that POST). The setting is scoped to the origin because git
  prefers a URL-scoped value over the generic one, and the command's own value beats an equal one of the user's files; a
  path-scoped `http.<origin>/<path>/.followRedirects`, or one scoped to a user name, of the user's own files still
  wins (measured: the token then followed the redirect), so `tokenFor` asks git, last, with the environment the command
  will run with (the token's settings appended, `withConfig`): `git config --get-urlmatch http.followredirects <URL>`
  on the URL git will contact (for a fetch the remote's, for a clone the URL cloned, every rewrite applied), and sends
  the token only when the answer is false (`false`, `no`, `off`, `0`, empty); anything else, a failed question
  included, withholds it (`TokenWithheld`, said as the other withholdings are: the footer of `F` and the log line,
  which names "the user's git configuration follows redirects for it"). The form exists since git 1.8.5.
  `TestAUserSettingThatFollowsRedirectsForTheURLWithholdsTheToken` (path `true`, path `initial`, user name `true`,
  path `false` and a generic `true` that changes nothing; fetch and clone each). **The price:** with a token, a remote URL the forge redirects
  (a path without `.git` it sends on to the one with it, a renamed or moved project) fails the fetch with git's
  `returned error: 301` or `302`; the remote must hold the final URL. Without a token nothing changes. **It is said:**
  `Result.TokenRedirected` (and `ExitError.TokenRedirected`, `gitexec.TokenRedirected(err)`) is true when the token was
  sent, the command failed and git's standard error holds one of the two measured lines (`redirect.go`: `fatal: unable to
  access '<url>': The requested URL returned error: 3xx`, and `error: RPC failed; HTTP 3xx curl <n> ...` for a POST,
  which git never follows), whole lines anchored at both ends; every command runs under `LC_ALL=C`, so the words are
  git's and curl's English whatever the locale. `internal/git` turns it into an error whose text is the fixed
  `git.RedirectedCause` (`the forge redirected this remote: set its final URL`, no URL, no token; `git.ForgeRedirected`,
  `ErrForgeRedirected`) for a clone, a sync and a remote archive, and each surface says it: `F` of the view
  (`forge-redirected`), `F` of `ws`, the explorer's clone and the template fetch.
  `TestTheTokenIsNotFollowedThroughARedirectToAnotherOrigin`, `TestARedirectInsideTheOriginIsNotFollowedWithAToken`.
  A header scoped to one origin is not offered to another (`TestTheScopedHeaderIsNotOfferedToAnotherPort`); the scope
  is a second line, the withholding above is the first (a scoped key does not protect from a proxy or a forged
  resolution of the same origin). The list of connection settings belongs to gitexec and `internal/gitaudit`
  builds its network refusals from it (`gitexec.ConnectionShapes`): one list, kept equal by
  `TestTheAuditAndTheTokenRuleShareTheirConnectionList`, since gitexec cannot import the audit. A global rewrite of the
  user's that sends the forge to another origin withholds the token too: the token is for the forge.
- **For the callers (GG-8, GG-15, GX-5):** the executor imposes `--ignore-submodules=dirty` on `status`,
  `diff`, `show`, `log` and `stash list`, so a caller does not pass `--ignore-submodules` (it is not on
  the lists and is refused); the view then reads the commit a submodule points at and not its content.
- A `fetch` names one remote that is not a group (`remotes.<group>`): `--all`, `--multiple` and a group
  fetch each member in a child process that does not get `--upload-pack`, so they are refused
  (`checkNetwork`).
- A `push` is one remote and one explicit branch refspec (GG-24a, `checkPush` in `push.go`, called by `checkNetwork`), whatever the
  caller asks: the options of its rule are `--porcelain`, `--dry-run`, `-n` and `--atomic` (no `--set-upstream`: creating an upstream is GG-25's) (no `--quiet`: a quiet
  push prints no line for the reference, and the view reads its result from that line), `--force-with-lease`, `--force-if-includes`,
  `--mirror`, `--signed`, `--repo` and `--thin` are refused by name besides `--force` and `-f`, and the executor forces `--no-follow-tags`
  after `--receive-pack` and `--no-recurse-submodules` (an option, read after the configuration, so `push.followTags` of any file loses to it)
  and `push.pushOption=` (an empty value empties every push option the files made, which a server would read: `merge_request.create`
  opens a merge request on GitLab). `Revs[0]` must be the name of a configured remote (a `url` or a `pushurl` in the listing, no leading
  dash): never a URL, a path or a group. `Revs[1]` must be `refs/heads/<a>:refs/heads/<b>` (`gitexec.ValidBranchRef`, which is
  `git.ValidRemoteName` for a branch but for the leading dash: `refs/heads/-x` is a branch and stays literal, being a revision after
  `--end-of-options`), exactly one colon, no leading `+`, no `*`, a non-empty source, nothing outside `refs/heads/`. `remote.<name>.mirror`
  true in any file is refused, and so is a remote that has more than one address (`pushAddresses`: git pushes to every `pushurl`, or to every `url` when there is no `pushurl`, in every file, so judging the first judges nothing of the others) or an empty `url` or `pushurl` (since git 2.46 an empty value empties the list read so far, so `url=A`, `url=B`, `pushurl=` would count one address while git pushes to A and B: `TestAPushToARemoteWithAnEmptyAddressStartsNothing`, with the raw push as the control). **A push is never given the `file` transport**: `GIT_ALLOW_PROTOCOL` of a `push` is `git:http:https:ssh` (`pushProtocols`, `withoutFileProtocol`), so git refuses a path and a `file://` address with `transport 'file' not allowed` before it starts anything, and the repository such an address names never runs its hooks here, whoever changed the address and when (`TestAPushToALocalPathOrFileURLStartsNothing`, raw control); `GIT_ALLOW_PROTOCOL` beats `protocol.<name>.allow` of the repository (git itself dies on a refspec next to it, `--mirror can't be combined with refspecs`; the check does not rely on it).
  `remote.<name>.push` and `push.default` are ignored by git as soon as a refspec with a colon is given, which is measured by
  `TestAPushSendsOnlyTheBranchItWasGivenWhateverTheConfigurationSays`. `TestThePushRuleHoldsNoOptionThatForcesOrWidens` and
  `TestAPushCannotForceDeleteOrPushTags` hold it; the static half for the view is `TestThePushNeverForces`.
- An invalid `Spec` is `ErrInvalidSpec` before anything is touched, and its message never quotes a
  value of a repository.

`Repo` must be absolute and the top of a work tree, or the git directory of a bare repository: `Run`
starts with `rev-parse --is-bare-repository --absolute-git-dir --show-toplevel` and compares the answer
with `Repo` by file identity (links, `..` and case do not matter). A subdirectory, a neighbour, the
`.git` directory itself, or a directory a gitfile or `core.worktree` redirects is `ErrWrongRepository`.

Four functions start git without a `Spec`: three because there is no repository at the top yet, and `Inspect`, because it is the
check of the repository itself:

- `Inspect(ctx, repo) (Inspection, error)` is the check every `Run` makes before its command, with the facts of the repository added, in ONE process:
  `rev-parse --is-bare-repository --is-shallow-repository --absolute-git-dir --git-common-dir --show-toplevel` under the `Read`
  switches (it starts no program of the repository). It compares the top with `repo` by file identity exactly as the check of a `Run` does (one function,
  `identify`, serves both: the options of the check are the first, third and last of these) and refuses the same things with the same `ErrWrongRepository`
  (a subdirectory, a neighbour, the `.git` directory, a `core.worktree` that moves the top, a repository git does not trust, an answer that is not the
  shape), after the same checks of the path, the run-time guard and the version of git. The two added facts sit **before** the top, in the one order that keeps the reading of
  a bare repository (it answers every line but the last, then `--show-toplevel` fails). `Inspection` holds `Bare`, `Shallow`, `GitDir` (absolute) and
  `CommonDir` (as git printed it, relative to the repository outside a linked work tree), kept raw, and `Elapsed` and `Processes` (1). It is built
  here and not through a `Spec` since a `Spec` cannot check itself, and it adds no option to `rules.go`: the five options are the ones
  the `rev-parse` rule lists. It is the **command** that is merged, not the guarantee: a read that uses it (`ReadState`) pays no second `rev-parse`
  for the facts, and every other command still makes its own check (D218).

- `Locate(ctx, dir) (Location, error)` finds the repository a directory belongs to: `Top` (what `Spec.Repo` must
  be), `Prefix` (the way from the top to the directory, git's own spelling, slash-separated, empty at the top)
  and `Bare`. It runs `rev-parse` under the `Read` switches (it starts no program), and answers
  `ErrNotARepository` for a directory in no repository (git's "not a git repository" and "Stopping at filesystem
  boundary"), which is a different fact from a repository git refuses to open (an `*ExitError`).
- `Init(ctx, dir)` makes an existing **empty** directory a repository, with no template (`--template=`: no hook a
  configured `init.templateDir` would copy). A directory that holds anything, a file and a relative path are
  `ErrInvalidSpec`. It is how a throwaway repository to fetch into is made.
- `Clone(ctx, CloneSpec{URL, Dir, Token, Timeout})` is `git clone --end-of-options <URL> <Dir>` under the `Network`
  switches (the repository's settings do not exist yet; the user's credential helpers and ssh command are kept, and
  the hooks a template put in the new repository do not run because `core.hooksPath` is an empty directory), run
  in a directory of its own with `GIT_CEILING_DIRECTORIES` on its parent so the configuration of whatever
  repository `Dir` lies in is not read. The default timeout is thirty minutes. There is no `clone` profile: the
  profiles describe what a command may do to a repository, and a clone has none to protect, so it is a function and
  not a row of `rules`.

All four call the run-time guard on their directory like `Run` does.

### The version of git

`gitexec` does not start a command on a git it cannot place at `gitversion.Minimum` (2.32, the one constant
of the floor; D216). The settings of every profile are `GIT_CONFIG_COUNT`, which a git older than 2.31 ignores
without a word, and the user's files are cut off by `GIT_CONFIG_GLOBAL` and `GIT_CONFIG_SYSTEM`, which one
older than 2.32 ignores too: a command started there would run with none of its hardening and nothing would
say so. A read is no exception, since it is what a `core.fsmonitor`, a filter driver or a `diff.external` of
the repository would run under, as much as a write.

- **Where the version comes from: the probe, and nothing else.** No field of a `Spec` or a `CloneSpec` carries a
  version (`TestNoSpecCarriesAVersionOfGit`): a caller that is wrong, stale or lying (a git of 2.20 on the `PATH` and
  a `Spec` that said 2.45, in the first version of this change) would disarm the floor and the dating of the forms.
  `Run`, `Clone`, `Locate` and `Init` ask git: ONE `git --version`, started through `gitCommand` (so the one place
  that names the program stays the one place, and the static guard has no new exception), in the temporary
  directory, with the environment of a read, bounded at 10 s inside the timeout of `Run`, read by
  `gitversion.Parse`. The answer is kept per binary (the resolved path, its size and its date, so a git replaced on
  the disk is asked again); only a version that was read is kept, never a failure. `gitexec.Version(ctx)` is the
  same answer for a caller that wants it (the availability of the view, `gitread.LazyFetchRisk`): a read-only view of
  what the executor judges on. Callers that ask while the answer is not known yet share ONE process per binary (a
  flight, `probeFlight`): the first opening of the view asks for the floor from several parallel reads at once, and
  they used to start one `git --version` each. The shared process runs under a context of its own, detached from
  every caller and bounded by `probeTimeout`, so no caller's cancellation stops it or fails the others; each caller
  waits on its own context and, when it ends, returns its own error and leaves the probe and the cached answer
  alone, and a caller already over starts nothing. A failure is handed to every caller waiting on that probe and is
  not kept: the next caller starts a new one. A probe that panics ends its flight the same way (the waiters get
  `ErrGitVersionUnreadable`, the binary survives; the seam `probeRead` makes a test do it). Tests: `version_flight_test.go` (`gatedGit` holds the probe with the
  helper process until the callers are on it, `probeWaiters` counts them; `settleProbes` keeps a probe from
  outliving its test and writing the cache the next one reads).
- **Below the minimum: `ErrGitTooOld{Have}`.** Fixed text (`gitexec: git 2.30.2 is too old: git 2.32 or
  later is needed`), nothing started. It is the same for the four profiles.
- **A version that cannot be read: `ErrGitVersionUnreadable`, for every profile (fail closed).** `git` that
  cannot be started, or that says something that is not a version (`git version banana`, a build of git that
  prints `2.50.GIT`), is refused, and the text quotes nothing git said. The alternative, taking an unreadable
  version for the minimum, would run a `Read` on a git that may be older than 2.31 with none of the
  settings that keep the repository's programs from running; the cost of refusing is a git that nobody has
  seen print an unreadable version, so it is a rare one and it is told at the entry of the view
  ("Availability and refusals") and at `F` of `ws`. D14's fail-open stance (an unreadable answer stops
  nothing) stays for the cluster prerequisites, where nothing is run on a repository.
- **A form newer than the minimum: `ErrUnsupportedByGit{Form, Needs, Have}`.** Each option (and, by `subRule.since`,
  each subcommand) of `rules.go` that a git newer than 2.32 added carries its release: `"-z@2.36"` in the
  option list. Run takes the newest date among the subcommand and the options a Spec uses and refuses before
  anything starts when the git is older (text `gitexec: worktree list -z needs git 2.36 or later (this git is
  2.34.1)`: the form is spelled by the code, never by a repository). It is not an `ErrInvalidSpec`: the Spec is
  fine and a view greys what this git cannot do. Dated today: `worktree list -z` (2.36). `cat-file -Z` (2.42)
  and `ls-tree --object-only` (2.36) had no caller and were **removed**: a story that needs a form adds it
  with its date.
- **`F` of `ws` stands on the same floor** (GX-5 moved it onto the executor; its own, older minimum of
  2.17, implicit and never checked, went with its own way of starting git). On a git below 2.32 every command
  of a sync is refused, and `git.SyncRefusal(err)` gives the footer of `ws` a fixed sentence at Warn, said once
  for the whole sync and not once per repository: `Git 2.30.2 is too old to sync: DevDesk needs 2.32 or later`, or
  `Cannot read the git version — DevDesk needs 2.32 or later to sync`; the generic `N failed — check logs` is
  what the user would otherwise read. Debian 11 (2.30.2) and Ubuntu 20.04 (2.25.1), both out of standard
  support, lose `F` by this decision (D216); nothing else of `ws` starts git for a write. Not measured: how
  the listing of `ws` (the git status of each row, read through the same executor) looks on such a git.
- **Outside the threat model, written down.** Three ways to make the probe say something false, all of which need
  the right to write in a directory of the `PATH` (or of the working directory when `PATH` holds `.`), and whoever has
  it replaces `git` itself and needs no trick: a binary replaced with the same size and the same modification time
  (the cache keeps the first answer), a `PATH` that changes between the probe and the command (the probe reads the
  git `exec.Command` resolves, the command resolves it again), and a fake git that prints `99.0.0`. The probe asks
  the git that will run, no more.
- **What holds it.** `TestEveryFormAboveTheMinimumDeclaresItsVersion` checks the table `knownSince` (release
  notes) against `rules.go`, then asks the git on `PATH` about every listed option: one it does not know and
  that `rules.go` does not date fails with "declare its version"; a dated one skips with `absent before git
  X.Y`. On the `Git 2.32 (minimum)` job this is the proof that nothing newer than 2.32 is admitted by mistake;
  on a recent git it proves the dated forms are the only ones. `TestEveryDatedFormIsNewerThanTheMinimum` refuses
  a date the minimum already has. Limits: only 2.32 and the git of the day are ever run (a date such as 2.36
  rests on the release notes), and an option that a git reads as the abbreviation of an older one would not
  be reported by git; the `since` is what keeps it from being sent.

### Environment

The environment is built from the process's, minus every `GIT_*` variable (`GIT_DIR`,
`GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_CONFIG*`, `GIT_EXEC_PATH`,
`GIT_EXTERNAL_DIFF`, `GIT_SSH`, `GIT_TRACE*`...), `GCM_INTERACTIVE`, `GPG_TTY`, `SSH_ASKPASS` and
`LC_ALL`, then these are set: `LC_ALL=C`, `GIT_LITERAL_PATHSPECS=1` (not for `Commit` nor for `stash push`: below), `GIT_TERMINAL_PROMPT=0`,
`GCM_INTERACTIVE=never`, `GIT_ASKPASS=` (empty: it beats `core.askPass`), `SSH_ASKPASS=`,
`GIT_EDITOR=false`, `GIT_SEQUENCE_EDITOR=false`, `GIT_PAGER=cat` (it beats `core.pager` and
`pager.<cmd>`), `GIT_ALLOW_PROTOCOL=file:git:http:https:ssh` (it beats `protocol.<name>.allow`, so
`ext::` is out; `none` for every profile but `Network`, since only a fetch, a push and a clone talk to a remote: a read or a write of a partial clone cannot download a missing object even on a git without `GIT_NO_LAZY_FETCH`, `TestAReadOfAPartialCloneDownloadsNothingOnAnyGit` and `TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit`, which prove it on 2.32.7 in the minimum job), `GIT_PROXY_COMMAND=` (it beats `core.gitProxy`) and `GIT_SSH_COMMAND` (below). `Read`
adds `GIT_OPTIONAL_LOCKS=0`; every profile but `Network` adds `GIT_NO_LAZY_FETCH=1` (git 2.44 and
later: a partial clone does not fetch the missing object of a local command).
**`Commit` is the one profile that runs the user's hooks (GG-33a, D243, Q8 a), so its environment is what a hook sees:** it leaves out `GIT_LITERAL_PATHSPECS` (a commit has no path, `checkCommit` refuses one, and with the variable a hook that lists the staged `*.go` files sees none and succeeds having checked nothing: `TestACommitHookSeesGlobPathspecsAsInATerminal`, with the raw control; every other profile keeps it, `TestTheOtherProfilesKeepGitLiteralPathspecs`), drops the variables that make a hook framework skip its hooks, a closed list by name (`HUSKY`, `HUSKY_SKIP_HOOKS`, `SKIP`, `LEFTHOOK`, `LEFTHOOK_EXCLUDE`, `SKIP_SIMPLE_GIT_HOOKS` and `OVERCOMMIT_DISABLE`: `HUSKY=0` would make the husky hooks of the repository skip themselves and the commit look checked; someone who exports `HUSKY=0` sees the hooks run from DevDesk, announced), and adds `GIT_TRACE2_EVENT=<private directory of the message>/trace2.json`, the one place the executor sets a trace variable (`TestOnlyTheCommitProfileSetsTrace2`; "Commit hooks (GG-33a)" under "The view"). `TestTheCommitEnvironmentTurnsNoHookOff` holds that the environment and the settings of a `Commit` carry no `core.hooksPath`, no `hook.*.enabled` and no `HUSKY`. The agents
**`stash push` is the one `WriteLocal` form that leaves `GIT_LITERAL_PATHSPECS` out (GG-35, D246)**: with it git 2.47 creates the entry and leaves the untracked files in the work tree. `checkStashPush` refuses every path, revision and standard input for that form, so no name from a repository can be read as a pathspec ("Stashing (GG-35)").
(`SSH_AUTH_SOCK`), the home variables, `PATH` and the proxy variables stay: they are the user's. The
identity of a commit comes from the configuration (`user.name`, `user.email`): `GIT_AUTHOR_*` and
`GIT_COMMITTER_*` are not inherited, and a machine that has none configured gets git's own refusal
(or its guess from the host name, which only some machines can make).

The settings of the profile are `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n` and `GIT_CONFIG_VALUE_n`, which
git reads after every file, so they beat `.git/config`, a file it includes and the global file, and
which the processes git starts (hooks, submodules) inherit: `TestTheSettingsReachTheProcessesGitStarts`
arms a submodule's `core.fsmonitor` and shows a status of the superproject does not start it.

### Profiles

| | `Read` | `WriteLocal` | `Network` | `Commit` |
|---|---|---|---|---|
| Subcommands | `rev-parse rev-list log show diff diff-tree for-each-ref status "stash list" "worktree list" ls-files ls-tree cat-file merge-base symbolic-ref show-ref describe check-attr archive config remote "remote get-url" reflog`, each with its options | `switch branch add restore rm merge update-ref tag "stash push\|apply\|drop" symbolic-ref` | `fetch push ls-remote` | `commit` |
| Default timeout | 30 s | 1 min | 5 min | none (the context) |
| Index lock | not taken (`GIT_OPTIONAL_LOCKS=0` stops the refresh of a `status`; a `git diff` refreshes the index by itself, takes `index.lock` and rewrites the index, a split index's shared file included, whatever that variable says, so `diff.autoRefreshIndex=false` is set too) | taken | taken | taken |
| Hooks | `core.hooksPath` is an empty directory the executor made (never the null device, which is `NUL` on Windows), and every hook the configuration declares is turned off (git 2.54 reads hooks from `hook.<name>.command` and `.event` too, which `core.hooksPath` does not reach: `hook.<event>.enabled=false` for every event git runs hooks for, and `hook.<name>.enabled=false` for each name the listing holds) | same | same | **none turned off (GG-33a, D243)**: the hooks folder git would use and the hooks the user's configuration declares run, the repository's own `hook.*` keys are refused by the audit before the command, and the view announces every hook by name, fingerprints them and compares the fingerprint again right before git ("Commit hooks (GG-33a)"); `Commit` reads the listing since GG-34 (for the signing programs of the user's own files, "Commit signing (GG-34)"), so it starts three processes |
| Every profile | `core.fsmonitor=` (empty: before git 2.36 the key is a hook program and `false` is a program git would start, in the work tree, through the shell, which only happens to do nothing; an empty value disables it on every version), `core.alternateRefsCommand=` (empty), `log.showSignature=false`, `merge.verifySignatures=false`, `gc.auto=0`, `maintenance.auto=false`, `tag.gpgSign=false`, `tag.forceSignAnnotated=false`, `push.gpgSign=false`, the submodule recursion off (`submodule.recurse`, `fetch.recurseSubmodules`, `push.recurseSubmodules`, `diff.submodule=short`, `status.submoduleSummary=false`, `submodule.propagateBranches=false`), `pull.twohead=recursive` and `pull.octopus=octopus` (built-in strategies: `git merge` starts `git-merge-<name>` for any other), `credential.helper=` (empty: clears the helpers of every file, the repository's URL-scoped ones too) |||
| Signing | `commit.gpgSign=false` and `gpg.program`, `gpg.openpgp.program`, `gpg.x509.program`, `gpg.ssh.program` set to a path nothing is at, inside the empty hooks directory (git cannot start it, so no program of a signature format runs and none is written to; `false`, a program of the `PATH`, was started by git for a signature to verify and exited before it had read the payload, which ended `git log` with SIGPIPE: `TestAReadOfAnSSHSignedCommitIsNeverEndedByBrokenPipe`; `%G?` of a signature nothing verified reads `B` or `N`, never a good grade; `--show-signature` is refused) | same | same | **the user's own programs (GG-34, D245)**: `commit.gpgSign` is the configuration's and is neither forced nor switched off, every signing program is first set to git's default (`gpg`, `gpgsm`, `ssh-keygen`, an empty `gpg.ssh.defaultKeyCommand`) and the values of the system and global files are put back in the order of the listing (`signingPrograms`), so a program of the repository never survives, with or without the audit and the view; the signer has no terminal (`GPG_TTY` dropped) and no askpass (`SSH_ASKPASS=`, `SSH_ASKPASS_REQUIRE=never`); a tag and a push never sign, in any profile |
| Log encoding | `i18n.logOutputEncoding=UTF-8` (a repository that sets UTF-16 would turn every record the readers parse into another shape) | untouched | untouched | untouched |
| Diff prefixes | `diff.mnemonicPrefix=false`, `diff.noprefix=false`, `diff.srcPrefix=a/`, `diff.dstPrefix=b/`: the viewer recognises the header of a file by git's default prefixes, whatever the user or the repository configures (GG-43, `TestReadDiffKeepsTheDefaultPrefixes`) | untouched | untouched | untouched |
| Filter drivers | every driver the configuration defines, in any file, has `clean`, `smudge` and `process` emptied and `required=false` (git-lfs's too: a read shows what git sees without it), for the forms that can start one; the forms of `noFilterForms` read no listing and need none | untouched | untouched | untouched |
| Credentials | none | none | the helpers of the **system and global** files are put back after the empty value, in order, URL-scoped ones included | none |
| ssh | `ssh -o BatchMode=yes` | same | the user's own command (`GIT_SSH_COMMAND` of the process, else `core.sshCommand` of the global or system file) with `-o BatchMode=yes` appended to the string as written, never replacing it ("Naming the failure of a network operation", D223); the repository's is never used | same as `Read` |
| Transport | | | `http.lowSpeedLimit=1000`, `http.lowSpeedTime=60`, the program options above | |

The filter listing and the helper reinjection read `git config --list --show-scope -z`, one more
process, for `Network` and for `Read` unless the form cannot start a filter driver (below). A driver defined between that read and the command is not seen.

#### The forms that read no listing (GG-38c, D217)

In `Read` the listing has one use: `filterOverrides` empties the `clean`, `smudge` and `process` programs of every filter
driver the configuration declares and sets `required` to false. Everything else the profile sets (the monitor, the hooks, the
signing programs, the pager, the askpass, the index refresh, the encoding) is forced without reading the configuration. A driver
runs only when git converts the content of a file of the work tree (a status, a diff of the work tree, an archive, a checkout)
or reads it through the attributes, so a form that reads references, the configuration, the objects of a commit or the
list of the work trees has no use for the listing, and the process that reads it costs about 81 ms on native Windows (measured over the reads of the opening, 66 to 92 ms depending on the command: `docs/measurements/2026-12-06-git-view-opening-windows.md`).

`noFilterForms` (`rules.go`) is that set, **closed, for the `Read` profile only, and keyed by the subcommand as `Sub` spells it**
(`stash list`, `remote get-url`, not `stash`): `rev-parse`, `symbolic-ref`, `for-each-ref`, `show-ref`, `rev-list`, `log`,
`stash list`, `worktree list`, `ls-tree`, `diff-tree`, `merge-base`, `config`, `remote`, `remote get-url`, `check-ref-format` (GG-28: it checks a name and reads the reflog of HEAD for `@{-n}`, no file of the work tree) and `reflog` (GG-35: it displays the newest entry of the reflog of `refs/stash`, a commit and its subject, no diff and no file of the work tree). `listsConfig(profile, sub)` is the
one decision: `Network` always lists, `WriteLocal` always lists too since GG-9 (for the name of every hook the configuration declares, which git 2.54 turns off by name only: "What runs, action by action"), `Commit` does not list (it runs the hooks, so it has none to turn off since GG-33a: `TestTheCommitProfileReadsNoListing`), and `Read` lists **unless the form is in the table**. The default is to list: a
form that is not there (`status`, `diff`, `ls-files`, `archive`, `cat-file`, `describe`, `check-attr`, and `show`, left out on
purpose as a precaution) and every form added to the Read rules later keep the listing until a test proves them. The table
does not widen what a form may do: each of these forms keeps its closed option list and its own forced options (`log`
and `stash list` still get `--no-ext-diff --no-textconv --ignore-submodules=dirty`).

`Result.Processes` is the number of git processes a `Run` started for its repository (the check, the listing when it is read, the
question about a remote's URL and the one about `http.followRedirects` when a token is sent, the command; the shared probe of the version is not counted), set when the
`Run` fails too. A `Run` of an exempt form is 2 processes and any other `Read` form 3 (an `Inspect` is 1). `TestARunOfTheReadProfileStartsThreeProcessesOneAfterAnother`
(a form that lists), `TestAReadFormWithoutAListingStartsTwoProcesses` and `TestResultProcessesIsWhatRan` pin the counts and the order of the processes;
`gitread.Event.Processes` carries it to the readers, and nothing assumes a constant any more (`gitread.LaunchesPerRun` is gone).

**What proves a form can be in the table** is `TestTheFormsWithoutAListingCannotStartAFilter`. The work tree has `.gitattributes`
with `* filter=x` and an index with no stat information (what the harness commits with plumbing), so a status has to convert every file,
and the work tree differs from the index. For each of the three programs (`clean`, `smudge`, `process`) and each place a driver can be
declared (`.git/config`, a file `include.path` names, a file an `includeIf` names, the user's global file, and the configuration of a
submodule of the repository the form runs on) two identical repositories are built. On the first, the raw command of every form runs and the sentinel must
stay silent (a form that starts a driver is removed from the table, not skipped: the test says so), then the raw command that does convert the work tree
(`status`, `archive` for `smudge`) runs and the sentinel must run (the control: without it a silent sentinel proves nothing). On the second, `Run` of every form must
leave the sentinel silent and start exactly two processes, and so must the `Run` of a form that still lists (`status`, `archive`), which starts three. `TestTheTableOfFormsWithoutAListingIsExactlyThis`
holds the table equal to the declared set (a form with no row, and a row with no form, fail) and `TestAConfigurationChangedBetweenTwoRunsStartsNothing` declares a driver
between two `Run`s of one repository: the form that does not list cannot start it, the form that lists reads it again at its own `Run`. No form was found
that starts a driver: the table holds 13 forms. The sweep of the reads (`TestNoReadStartsAProgramOfTheRepository`, the 27 vectors) is unchanged and still passes: the reads
that convert the work tree (`status`, the diff of the work tree) keep the listing.

### What is covered, what is not

`TestProfilesNeutraliseTheVectorsTheyMean` is the matrix: each row arms two identical repositories,
fires the raw command of the row on the first and requires the sentinel, then runs the same `Spec`
through `Run` on the second and requires it silent (or, for the commit's hooks, requires it to run). It
covers, per profile: `core.fsmonitor` (also through an included file and an `includeIf`), the
`post-index-change` hook of a status, `diff.external`, `diff.<driver>.command` and `textconv` through
`diff`, `show` and `log -p`, the three filter drivers through `status` and `archive`, `gpg.program`
and `gpg.ssh.program` with a local `log.showSignature=true`, in `WriteLocal` `core.fsmonitor`,
`core.hooksPath`, the `post-checkout`, `post-merge`, `reference-transaction` and `post-index-change`
hooks, in `Network` `credential.helper`, `core.askPass`, `core.sshCommand`, `core.gitProxy`,
`protocol.ext`, `remote.<r>.uploadpack` (`ls-remote` and `fetch`), `receivepack`, the `pre-push` hook
and `core.alternateRefsCommand`, in `Commit` the `pre-commit` hook (which runs) and `core.fsmonitor`.
After the security review the matrix also holds: a **submodule's** `filter.clean` and `filter.process`
(through `status` and `diff` of the superproject), `%G?` and `for-each-ref` of a signed commit for
`gpg.program` and `gpg.ssh.program`, `--show-signature` refused, `archive --format=tgz` and `tar.gz`
refused (`tar.<format>.command`), in `WriteLocal` a merge commit under `commit.gpgSign=true` and an
annotated tag under `tag.gpgSign=true`, in `Network` `fetch --all`, `--multiple` and the name of a
two-member group refused, and an abbreviated `--upload-pack` and `--receive-pack` refused (the raw
command of each reaches its vector; a row that must be refused requires `ErrInvalidSpec` and a silent
sentinel). Other tests cover the user's own helper and ssh command running while the repository's do not, a
global filter driver skipped by a read and kept by a write, the inherited variables, the repository
check, the limits and the masking of URLs.

Not covered, and why:

- **Signing in `Commit` (GG-34, D245).** The profile signs with the user's own programs and with nothing else. `commit.gpgSign` is the configuration's, never forced either way, and no option of the `commit` rule can ask for or skip a signature; the signing programs are set to git's defaults and the values of the system and global files put back, so a program named by the repository's own files (`gpg.program`, `gpg.<format>.program`, `gpg.ssh.defaultKeyCommand`, in the local or worktree scope, through an include too) is replaced even when no audit ran, and the audit and the press of `N` refuse it first with the same sentence. The other profiles never sign and no
  signature program runs in them; what the view loses is the **validity of a signature**: `%G?`,
  `%(signature)` and the like never read as a good signature in `Read` (`B`, `N` or `E`), and `--show-signature` is refused. A
  repository can make a commit sign with the user's key: its own `commit.gpgSign=true` and `user.signingkey` are settings the audit
  calls safe, and `Commit` honours them. The repository chooses to REQUIRE a signature, never the program that makes it.
- **Local filter drivers in `WriteLocal`, `Network` and `Commit`.** Emptying a driver on a write would
  store or check out the wrong content (a git-lfs pointer for a large file), so the drivers are left
  to the audit, which refuses the local ones. A write in a repository with a local driver runs it today.
- **`merge.<x>.driver` runs in `WriteLocal`**, through `merge` and also through `stash apply` and
  `stash pop` (they merge): a driver is a program of the repository that git starts on a conflict
  for a path a `.gitattributes` names, and it cannot be overridden blind. **The audit of the local
  configuration refuses it before any write, `stash` included** (next section), and so it does
  `core.worktree`, `http.proxy`, `http.sslVerify`, `http.sslCAInfo` and `gpg.ssh.defaultKeyCommand`.
- **What a submodule shows in `Read`.** `--ignore-submodules=dirty` makes the status and the diffs read
  the commit a submodule points at and nothing inside it: the content of a submodule (modified or
  untracked files) is not read, since that would run its own filter drivers, from a configuration
  nobody audited. The status level of the view (GG-15) and the reads of GG-8 show a submodule as
  "pointer modified" or "unchanged", never as "modified content" ("Submodules and Git LFS").
- **A pager.** A command started by `Run` has no terminal, so git never pages and no sentinel can show
  `GIT_PAGER=cat`; `TestEveryInheritedGitVariableIsDropped` and `TestTheFixedVariablesAreSet` check the
  environment, and the pager trap's own control (a pseudo-terminal, Linux) shows the variable is what
  stops a pager.
- **A remote that is a local path.** The `upload-pack` of such a remote runs inside the other
  repository with that repository's own configuration: git hands it no `GIT_CONFIG_COUNT`.
- **`remote.<r>.vcs`, `url.<x>.insteadOf`** (the protocol allow list bounds where it can lead),
  `core.sshCommand` set by an inherited `GIT_SSH` (dropped), `GIT_SSH_VARIANT`.
- **git older than 2.44** has no `GIT_NO_LAZY_FETCH`: a partial clone could fetch during a local command (a `switch` or a
  `merge` that needs a blob). No profile but `Network` allows a protocol, so the fetch of a missing object fails on every git
  and nothing is downloaded. The `Git 2.32 (minimum)` job runs this package on git 2.32.7 ("Platforms"), which is where the
  two tests of the partial clone prove it (on a git of 2.44 or later the variable stops the fetch first); nothing between 2.33
  and 2.43 was run.
- **A configuration read between its listing and the command** (a filter driver defined in that
  window is not seen; a form of `noFilterForms` reads no listing and needs none, since it cannot start a driver), and a repository moved between the check of `Repo` and the command: the windows
  are written down, not closed. A way to close the first from git 2.40 is `GIT_ATTR_SOURCE`, which
  fixes where the attributes come from (a lead for the stories that read: GG-8, GX-5).
- **`rev-parse` and `check-ref-format`.** `rev-parse` prints `--end-of-options` back unless `--verify`
  is given, and a reader of `rev-parse` uses `--verify`. `check-ref-format` refuses `--end-of-options` and
  `--` on the git measured (2.47.3: 129 with a fourth word), so GG-28 lists it for `Read` as the one form
  `check-ref-format --branch <name>` in exactly three words (`bareRevs`: the executor adds no delimiter for
  it, and the name is read literally all the same: a leading dash is a name git refuses). With three words git
  EXPANDS `@{-1}` into the previous branch and answers 0, so the reader (`gitread.CheckBranchName`) is true
  only when the output is the name. That form was NOT measured on git 2.32 (the minimum job): until it is, it
  is an open point of GG-28.
- **`check-attr` takes its attribute names bare** (DEVDESK-1057). git before 2.43 does not take
  `--end-of-options` in a command that keeps `--`, and check-attr is one: `check-attr -z --stdin
  --end-of-options filter` ends 255 on git 2.32.7 (`--end-of-options: not a valid attribute name`), so every
  read of the filters (stage, switch, the sweep) failed on the minimum git. `check-attr` is in `bareRevs`, its
  revisions are held to git's rule for an attribute name (`checkAttrNames`: `-._`, digits, ASCII letters, no
  leading `-`), so none can be read as an option; names are accepted only with `--stdin` and never with `-a`/`--all` (after
  which git reads a bare word as a path), and a check-attr Spec takes no path
  (`internal/gitexec/checkattr_test.go`).
- **The children of a hook** are stopped when the context ends (esc; a commit has no timeout), and are not when
  git ended by itself ("Process control").
- **Windows.** `GOOS=windows go vet` only. The traps are skipped there (above); the executor itself
  builds, the job object and `CREATE_NO_WINDOW` were never run on a Windows machine ("Process control"),
  and what the shell of Git for Windows does with each vector is not measured.

### Limits of a run

`MaxOut` (16 MiB by default) stops the command that writes more, with `ErrOutputTooLarge`; the standard
error keeps its first 64 KiB. `Timeout` (or the profile's default) bounds the whole `Run`, checks
included, and ends in `ErrTimeout` (which is also `context.DeadlineExceeded`); a cancelled context
returns its own error. The end of the context ends the whole process group, not `git` alone, and
`WaitDelay` (2 s) keeps a grandchild that holds the pipes from holding `Run` ("Process control"). The standard error of a failure has the credentials of every URL
masked (`logredact`), in `Result.Stderr` and in the `ExitError`, and the secrets of the URLs the caller
gave in `Revs` are masked wherever git echoes them, as written and percent-decoded
(`unable to look up user:p%40ss@host`). The empty hooks directory is judged at each use (`Lstat`: a
directory, not a link; mode 0700 and the user's own on unix; empty) and made again under a new name
when it is not.

Two windows that stay open, written down (a third, between the recheck of a write and its command, is in "Before a write"):

- **Between the listing of the configuration and the command (hooks declared in the configuration).** A profile that lists the
  configuration (every one but `Commit`) turns a declared hook off by its name, and git 2.54 turns a hook off by its name only. A hook
  added to `.git/config` in the time between the listing and the command is not covered on a 2.54.x; on 2.55 and later the setting by
  event covers it (`hook.<event>.enabled`). Doing it takes write access to the repository's own configuration at that moment, which
  is more than a hostile repository has, and the window is the time between two processes: accepted.
- **A hook named like an event.** On git 2.55 a `hook.<name>` whose name is an event git knows (`hook.pre-commit.command`) makes git
  fail (it reads the name as the event), so every command of a profile that sets `hook.<event>.enabled` on that repository fails
  closed with git's own message. Nothing runs and nothing is lost; the failure is the generic `check logs` one and the last line of
  git's text is in the log. The audit refuses such a repository's writes anyway (the whole `hook.*` section is refused).

## What runs, action by action

A write is a command git runs on a repository nobody audited, so the question for each action is what else that command can start: a hook, a file system monitor, a filter driver, a program of a signature format, a credential helper, an ssh command. The answer is one table, kept equal to its declaration by tests (`internal/ui/gitgraph/whatruns_test.go`), in two halves: by profile (what each of the four profiles does with each thing that can make git run something) and by action (the profiles each action of the key table runs under, and the letters that follow).

### Letters

| Letter | Meaning |
|---|---|
| N | neutralized: the executor switches it off, whatever the repository or the user configured |
| V | wanted: it runs, on purpose, and the story that runs it says so |
| G | a program of the user's own files (the system and global configuration, the environment): it runs, and the view manages no authentication, no signing key and no filter of its own |
| R | refused if the repository's own configuration holds it: the audit of the local configuration (GX-4) refuses the write before it starts, and the executor does not neutralize it |
| – | not reachable: no form of the profile starts it, which a test shows on git |

A cell of the table by action holds every letter any class of its group has in the profiles the action runs under, written in the order N, V, G, R.

### By profile

| Group | What runs | `Read` | `WriteLocal` | `Network` | `Commit` | Proof |
|---|---|---|---|---|---|---|
| Hooks | pre-commit, prepare-commit-msg, commit-msg, post-commit (the hooks folder git would use: core.hooksPath of the repository, else its hooks folder) | N | N | N | V | `TestEveryProfileButCommitTurnsTheHooksOff`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (the four hooks, its raw control fires), `TestACommitRunsTheAnnouncedHooksAndNothingElse`, `TestAHookAddedAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestCancellingACommitStopsTheHookAndItsChildren` |
| Hooks | reference-transaction, post-index-change | N | N | N | V | `TestProfilesNeutraliseTheVectorsTheyMean` (`read/post-index-change/status`, `write-local/reference-transaction/update-ref`, `write-local/post-index-change/add`), `TestTheCommitProfileRunsTheHooksOfTheRepository` (both run from a commit, the raw command is the control) |
| Hooks | post-checkout, post-merge, pre-push | N | N | N | – | `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-checkout/switch`, `write-local/post-merge/merge`, `network/pre-push/push`, `write-local/core.hooksPath/switch`), `TestSyncRunsNoHookOfTheRepository` |
| Hooks | hooks declared in the repository's configuration (git 2.54: hook.<name>.command and .event; turned off by name from 2.54, by event too from 2.55) | N | N | N | R | `TestEveryProfileTurnsOffTheHooksOfTheConfiguration`, `TestEachHookTheListingNamesIsTurnedOff`, `TestAWriteSendsTheNameOfEveryHookTheConfigurationDeclares`, `TestAWriteTurnsAHookOffByItsNameAlone`, `TestClassify`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/hook.<name>.command/update-ref`, `write-local/hook.<name>.command/update-ref/include`, `write-local/hook.<name>.command/switch`, `network/hook.<name>.command/push`) |
| Hooks | hooks declared in the user's configuration (git 2.54: hook.<name>.command, announced by name and fingerprinted) | N | N | N | G | `TestEveryProfileTurnsOffTheHooksOfTheConfiguration`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (`hook.<name>.command`: from git 2.54, its raw control fires), `TestTheFingerprintChangesWhenWhatGitWouldRunChanges` |
| Hooks | a core.hooksPath of the user's own files (system, global): probed, announced and fingerprinted wherever it points | N | N | N | G | `TestACoreHooksPathOfTheUsersOwnFilesOutsideTheRootsIsProbed`, `TestTheFingerprintKnowsWhoSetCoreHooksPath`, `TestACoreHooksPathOfTheUsersFilesIsNotTrustedWhenItCannotBeSeenInFull`, `TestTheCommitProfileRunsTheHooksOfTheRepository` (`core.hooksPath under ~`) |
| core.fsmonitor | core.fsmonitor | N | N | N | N | `TestProfilesNeutraliseTheVectorsTheyMean` (`read/core.fsmonitor/status`, `write-local/core.fsmonitor/add`, `commit/core.fsmonitor/commit`), `TestEveryProfileSwitchesOffTheCommonVectors`, `TestTheSettingsReachTheProcessesGitStarts` |
| Filter drivers | clean, smudge and process of the repository's configuration | N | R | R | R | `TestTheFormsWithoutAListingCannotStartAFilter`, `TestReadEmptiesEveryFilterDriver`, `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns` |
| Filter drivers | clean, smudge and process of the user's files (git-lfs) | N | G | – | G | `TestReadSkipsTheUsersFilterDriversAndWriteLocalKeepsThem` |
| External diff and textconv | diff.external, diff.<driver>.command, diff.<driver>.textconv | N | – | – | – | `TestDiffCommandsForceTheirSwitches`, `TestProfilesNeutraliseTheVectorsTheyMean` (`read/diff.external/diff`, `read/textconv/diff`, `read/diff.command/diff`), `TestNoWriteFormReachesAnExternalDiff` |
| Signing | the programs of the signature formats and the user's key (a commit.gpgSign or a user.signingkey of the repository makes a commit sign with it) | N | N | N | G | `TestOnlyTheCommitProfileSigns`, `TestACommitUsesTheUsersOwnSigningProgram`, `TestAReadOfAnSSHSignedCommitIsNeverEndedByBrokenPipe`, `TestNoProgramOfASignatureFormatIsASearchedProgram`, `TestProfilesNeutraliseTheVectorsTheyMean` (`read/gpg.program/log.showSignature`, `write-local/gpg.program/merge with commit.gpgSign`, `write-local/gpg.program/tag with tag.gpgSign`, `commit/gpg.program/commit with commit.gpgSign`) |
| Signing | a signing program named by the repository's configuration | N | N | N | R | `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`, `TestClassify`, `TestACommitNeverRunsTheRepositorysSigningProgram`, `commit/gpg.program/commit with commit.gpgSign` of `TestProfilesNeutraliseTheVectorsTheyMean` |
| Credentials and ssh | credential.helper of the repository's configuration | N | N | N | N | `TestNetworkStartsTheUsersCredentialHelperAndNotTheRepositorys`, `TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/credential.helper/ls-remote`), `TestTheRepositorysCredentialHelperDoesStartUnderPlainGit` (the control) |
| Credentials and ssh | credential.helper of the user's files | N | N | G | N | `TestNetworkStartsTheUsersCredentialHelperAndNotTheRepositorys`, `TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys`, `TestOnlyNetworkStartsTheUsersCredentialHelper`, `TestNetworkPutsBackTheHelpersOfTheUsersFilesOnly` |
| Credentials and ssh | core.askPass, GIT_ASKPASS, SSH_ASKPASS | N | N | N | N | `TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.askPass/ls-remote`), `TestTheFixedVariablesAreSet` |
| Credentials and ssh | core.sshCommand of the repository | N | N | N | N | `TestNetworkUsesTheUsersSSHCommandAndNotTheRepositorys`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.sshCommand/ls-remote`) |
| Credentials and ssh | the user's ssh command (GIT_SSH_COMMAND, core.sshCommand of the user's files), with BatchMode | N | N | G | N | `TestSSHCommandIsBatchModeAndOnlyNetworkKeepsTheUsersOwn`, `TestNetworkTakesTheSSHCommandOfTheUsersFilesOnly` |
| Other | remote.<r>.uploadpack, receivepack, core.gitProxy, protocol.ext, ext:: URLs | N | – | N | – | `TestTransportProgramsAreForcedByOption`, `TestCheckNetworkRefusesAFetchOfAGroupOrOfNothing`, `TestProfilesNeutraliseTheVectorsTheyMean` (`network/uploadpack/fetch`, `network/receivepack/push`, `network/core.gitProxy/ls-remote`, `network/protocol.ext/ls-remote`) |
| Other | core.alternateRefsCommand | N | N | N | N | `TestProfilesNeutraliseTheVectorsTheyMean` (`network/core.alternateRefsCommand/fetch`), `TestEveryProfileSwitchesOffTheCommonVectors` |
| Other | core.pager, pager.<command>, core.editor | N | N | N | N | `TestAPagerOfTheRepositoryNeverStarts`, `TestTheFixedVariablesAreSet`, `TestACommandCannotOpenTheTerminalOrWriteOnTheScreen` |
| Other | the program of a merge strategy (pull.twohead, pull.octopus: git-merge-<name>; the audit refuses them too) | N | N | N | N | `TestAMergeStartsNoStrategyProgramTheRepositoryNames`, `TestEveryProfileSwitchesOffTheCommonVectors`, `TestClassify` |
| Other | merge.<name>.driver | – | R | – | – | `TestClassify`, `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns` |
| Other | merge.<name>.driver of the user's files (a stash apply merges content) | – | G | – | – | `TestTheUsersOwnMergeDriverRunsDuringAPop` |
| Other | submodule recursion (submodule.recurse, --no-recurse-submodules) | N | N | N | N | `TestTheRecursionOptionIsForcedWhereGitAcceptsIt`, `TestACallerCannotSpellTheRecursionOption`, `TestGitSeesTheWriteSettingsOfEveryWriteProfile`, `TestEveryProfileSwitchesOffTheCommonVectors` |
| Other | gc and maintenance (gc.auto, maintenance.auto) | N | N | N | N | `TestAWriteStartsNoMaintenance`, `TestGitSeesTheWriteSettingsOfEveryWriteProfile`, `TestEveryProfileSwitchesOffTheCommonVectors` |
| Other | lazy fetch of a partial clone | N | N | V | N | `TestOnlyReadSkipsTheIndexLockAndOnlyNetworkMayFetchLazily`, `TestAReadOfAPartialCloneDownloadsNothingOnAnyGit`, `TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit` |

### By action

| Action | Key | Runs | Hooks | `core.fsmonitor` | Filter drivers | External diff and textconv | Signing | Credentials and ssh | Other | Sentinel tests |
|---|---|---|---|---|---|---|---|---|---|---|
| Fetch and fast-forward | `F` | `fetch` (network), `merge` (write-local) | N | N | G/R | – | N | N/G | N/V/G/R | `TestFRunsNoHookOfTheRepository`, `TestSyncRunsNoHookOfTheRepository`, `TestSyncRunsNoProgramTheRepositoryConfigurationNames`, `TestFStaysAFastForwardWhateverPullIsConfiguredTo`, `TestFMovesNoTagAndDeletesNoReference` |
| Publish | `Z` | `push` (network) | N | N | R | – | N | N/G | N/V | `TestZRunsNoHookOfTheRepository`, `TestZPushesOnlyTheCurrentBranch`, `TestZRefusesARemoteThatIsAFolderOfThisMachine`, `TestAPushSendsOnlyTheBranchItWasGivenWhateverTheConfigurationSays`, `TestTheConfirmationSaysTheHooksOfThePushDoNotRun`, `TestAPushWithTheHookOfGitLFSAndNoLFSFileFollowsGG24a` |
| Create branch | `N` | `branch` (write-local), `switch` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestCreateRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringACreation`, `TestTheBranchCreationNeverForces`, `TestNoUpstreamIsSetWhateverTheConfigurationSays`, `TestABranchNamedLikeAFileLeavesTheFileUntouched`, `TestCreateAloneIsNotGatedAndCreateAndSwitchIsGatedLikeASwitch` |
| Stage | `space` | `add` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestAStageRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStage`, `TestTheStageNeverForces`, `TestHostileNamesAreStagedLiterally`, `TestTheCleanFilterOfTheRepositoryRefusesWithTheStorySentence`, `TestTheUsersGlobalFilterIsAllowed`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/add`, `write-local/core.fsmonitor/add`, `write-local/hook.<name>.command/add`) |
| Unstage | `space` | `restore` (write-local), `rm` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestAnUnstageRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAnUnstage`, `TestTheStageNeverForces`, `TestSpaceUnstagesAndTheContentStaysAsItIs`, `TestSpaceUnstagesOnAnUnbornBranchWithRmCached`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/restore`, `write-local/post-index-change/rm`, `write-local/core.fsmonitor/restore`) |
| Stage all | `space` | `add` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestAStageRunsNoHookOfTheRepository`, `TestStageAllStagesExactlyTheFrozenPaths`, `TestStageAllNeverForcesAnIgnoredFile`, `TestStageAllIsRefusedWhenTheStatusChangedSinceTheConfirmationOpened`, `TestTheStageNeverForces` |
| Commit | `N` | `commit` (commit) | V/G/R | N | G/R | – | G/R | N | N | `TestACommitRunsTheAnnouncedHooksAndNothingElse`, `TestTheCommitProfileRunsTheHooksOfTheRepository`, `TestTheCommitProfileStillNeutralisesTheRest`, `TestNoVectorRunsDuringACommit`, `TestACommitNeverStartsAnEditorOrAPager`, `TestTheCommitNeverBypassesTheHooksOrSkipsAnyCheck`, `TestOnlyTheCommitUsesTheCommitProfile`, `TestOnlyTheCommitProfileRunsTheHooksOfTheRepository`, `TestARepositoryThatNamesAProgramIsRefusedByTheAuditBeforeAnyCommit`, `TestProfilesNeutraliseTheVectorsTheyMean` (`commit/filter.clean/commit`, `commit/core.fsmonitor/commit`), `TestACommitUsesTheUsersOwnSigningProgram`, `TestACommitNeverRunsTheRepositorysSigningProgram`, `TestASignatureThatNeedsAPromptWritesNothingOnTheTerminal`, `TestALocalSigningProgramIsRefusedBeforeGitAndNeverRuns` |
| Switch branch | `enter` | `switch` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestASwitchRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringASwitch`, `TestTheSwitchNeverForces`, `TestASwitchThatWouldOverwriteAChangedFileIsRefusedAndChangesNothing`, `TestAnIgnoredFileTheOtherBranchTracksIsNeverReplaced`, `TestAnIgnoredFileTheTargetTracksIsRefusedBeforeGitAndStaysIntact`, `TestABranchThatRoutesAFileToLFSIsRefusedWithoutGitLFS`, `TestABranchThatRoutesAFileToAnotherDriverIsRefused`, `TestABranchNamedLikeAModifiedFileNeverRestoresIt` |
| Track remote branch | `enter` | `branch` (write-local), `branch` (write-local), `switch` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestATrackRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringATrack`, `TestTheTrackNeverForces`, `TestTheRawSwitchCreateTrackThatTheDesignDoesNotUseLeavesTheTargetInTheIndex`, `TestWhatTheReadOfTheRefspecsSaysRefusesTheTrackingAndNothingChanges`, `TestTheRunReadsAgainBeforeItWrites`, `TestASetUpstreamThatFailsLeavesTheBranchWithoutUpstreamAndDoesNotSwitch` |
| Delete branch | `D` | `branch` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestADeleteRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringADeletion`, `TestTheBranchDeletionNeverForces`, `TestNoDeletionOfARemoteBranchIsSpelledAnywhere`, `TestDeleteRunsOneSafeDeleteAndTheBranchGoesWithItsConfigurationAndItsReflog`, `TestGitIsTheLastNetWhenTheViewWasWrong`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/branch-delete`, `write-local/hook.<name>.command/branch-delete`) |
| Prune merged branches | `P` | `branch` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestPruneRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAPrune`, `TestThePruneNeverForces`, `TestThePruneBuildsNoCommandOfItsOwn`, `TestNoDeletionOfARemoteBranchIsSpelledAnywhere`, `TestPruneDeletesTheFrozenListOneSafeDeleteAtATime`, `TestGitRefusingOneBranchDoesNotStopThePrune`, `TestARepositoryLockStopsTheLotAndTheRestIsNotProcessed`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/branch-delete`, `write-local/hook.<name>.command/branch-delete`) |
| Stash changes | `N` | `stash push` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestStashPushRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStash`, `TestStashPushNeverForcesNorTakesTheIgnoredFiles`, `TestOnlyStashPushRunsWithoutLiteralPathspecs`, `TestAStashRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStashThroughTheView`, `TestAStashStartsThreeGitCommandsInOrderAndNothingElse`, `TestAStashRecordsNothingWhenAForeignEntryTookTheNewestPlaceBeforeTheRead`, `TestAStashRecordsNothingWhenTheHeadOfTheStackDidNotMove`, `TestAStashRecordsNothingWhenTheSubjectDoesNotEndWithOurMessage`, `TestAStashFromALinkedWorktreeLandsInTheCommonStackAndTheCommonMemory`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/stash-push`, `write-local/hook.<name>.command/stash-push`, `write-local/post-index-change/stash-push`, `write-local/core.fsmonitor/stash-push`) |
| Pop stash entry | `enter` | `stash apply` (write-local), `stash drop` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestStashApplyRunsNoHookOfTheRepository`, `TestStashPopIsNoFormOfAnyProfile`, `TestAPopRunsNoHookOfTheRepositoryThroughTheView`, `TestNoVectorRunsDuringAPopThroughTheView`, `TestALocalMergeDriverRefusesThePopAndNeverRuns`, `TestALocalSmudgeFilterRefusesThePopAndNeverRuns`, `TestTheUsersOwnMergeDriverRunsDuringAPop`, `TestAPopRoutedToLFSWithoutGitLFSIsRefused`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/post-index-change/stash-apply`, `write-local/core.fsmonitor/stash-apply`, `write-local/hook.<name>.command/stash-apply`) |
| Drop stash entry | `D` | `stash drop` (write-local) | N | N | G/R | – | N | N | N/G/R | `TestStashDropRunsNoHookOfTheRepository`, `TestStashClearIsNoFormOfAnyProfile`, `TestADropRunsNoHookOfTheRepositoryThroughTheView`, `TestNoVectorRunsDuringADropThroughTheView`, `TestADropStartsOneWriteAndNamesTheRankReadJustBefore`, `TestTheViewNeverClearsTheStash`, `TestADropNeverTouchesAForeignEntry`, `TestProfilesNeutraliseTheVectorsTheyMean` (`write-local/reference-transaction/stash-drop`, `write-local/hook.<name>.command/stash-drop`) |

### How an action adds its row

An action of the key table that changes a repository (a local or a remote write) is registered in `internal/ui/gitgraph/actions.go` (`actionRuns`) with the commands it starts, each with its profile; the table above has one row for it, derived from the profile table. `TestEveryWriteActionOfTheKeyTableDeclaresWhatItRuns` fails on a write that declares no command, on a command the profile does not list (`gitexec.Allows`) and on a declaration for an action that does not write; `TestTheDocumentSaysWhatEveryWriteActionRuns` fails on a row that is missing or differs from the declaration, and prints the rows the document must hold; `TestEveryTestTheTableNamesExists` fails on a test or a row of the matrix of the executor that the table names and that does not exist; `TestAPendingRowNamesTheStoryThatOwesItsTests` keeps a row that has no sentinel tests naming the story that owes them.

The story that delivers an action therefore, in the same change: adds its commands to `actionRuns` (and to `rules.go`, with the profile, what it needs that the closed lists do not have); adds a class to the table by profile when the action can start something no class names; adds its sentinel tests (a trap of `internal/testutil/gitrepo` armed on two identical repositories, the raw command as the control, the code under test silent) and moves its action from pending to delivered in the declaration of the test, naming them; and begins and ends its write with the result message ("The result of a write", below).

### What the table settles

- **A commit runs every hook git runs for a commit, not only the four that carry its name, and the `Commit` profile turns none of them off (GG-33a, D243).** `reference-transaction` (the update of the branch) and `post-index-change` (the write of the index) run with `pre-commit`, `prepare-commit-msg`, `commit-msg` and `post-commit`: `TestTheCommitProfileRunsTheHooksOfTheRepository` arms each of the six, a `core.hooksPath` relative to the top of the work tree, one under `~` and (from git 2.54) a `hook.<name>.command`, and requires the sentinel from `Run(Commit)` as from the raw command on an identical repository, the control. `commitHooksOff` is gone: the Commit profile no longer sets the empty hooks directory, `hook.<event>.enabled=false` or `hook.<name>.enabled=false`, and every other profile still does (`TestEveryProfileButCommitTurnsTheHooksOff`). The directory is kept whole because a directory holding only the listed hooks would break the hooks that source a file of their neighbours (husky's `. "$(dirname "$0")/h"`, D210). What replaces the neutralization is the view's: it names the hooks in the field, takes a fingerprint when the field opens and compares it again in the Cmd right before git, so a hook added, replaced, made executable or edited after the announcement is never run unannounced ("Commit hooks (GG-33a)"). `post-checkout`, `post-merge` and `pre-push` stay neutralized in every profile that could meet them. Everything else the profile neutralized stays so while the hooks run: `TestTheCommitProfileStillNeutralisesTheRest` arms the file system monitor, the signing program, the pager, the alternate-refs command and a credential helper of the repository next to a `pre-commit` that must run in the same `Run`, with each trap's raw command as its control, and `TestACommitRunsTheAnnouncedHooksAndNothingElse` does the same through the view with the user's own programs.
- **What a hook sees is not what a terminal gives it** (`Commit` only; D243, Q8 a). The executor starts git with `LC_ALL=C` (git must speak English for the classifier), `GIT_ALLOW_PROTOCOL=none` (a hook that runs `git fetch` or `git clone` over the network is refused: the `pre-commit` framework, which clones its hook repositories on its first run, is expected to fail there: not run), `credential.helper` emptied, the signing programs of the user's own files (a hook never sees the repository's: "Commit signing (GG-34)") with `GPG_TTY` dropped, `SSH_ASKPASS_REQUIRE=never` and `DISPLAY` and `WAYLAND_DISPLAY` kept, `GIT_EDITOR=false`, `GIT_PAGER=cat`, `GIT_TERMINAL_PROMPT=0`, no askpass, no terminal (a session of its own: a hook that opens `/dev/tty` fails, measured), no standard input, `GIT_NO_LAZY_FETCH=1`, and the `GIT_*` variables of the machine dropped. It does **not** see `GIT_LITERAL_PATHSPECS=1` (a hook that lists `"*.go"` sees the files, as in a terminal) and does not inherit the variables that skip hooks (`HUSKY`, `HUSKY_SKIP_HOOKS`, `SKIP`, `LEFTHOOK`, `LEFTHOOK_EXCLUDE`, `SKIP_SIMPLE_GIT_HOOKS` and `OVERCOMMIT_DISABLE`). It does see the `GIT_INDEX_FILE`, `GIT_PREFIX`, `GIT_EXEC_PATH` and `GIT_EDITOR=:` git itself gives a hook (measured, `docs/measurements/2026-12-12-commit-hooks.md`, "environment-of-a-hook") and `GIT_TRACE2_EVENT`, which it can write to: the trace is indicative and never decides whether a commit exists.
- **A hook can be declared in the configuration (git 2.54: `hook.<name>.command` and `hook.<name>.event`), and `core.hooksPath` does not reach it.** The directory of hooks is one source and the configuration another, so a `.git/config` that declares a command for `reference-transaction` or `post-merge` would run it during a fetch, a switch, an add, a merge or the fast-forward of `F` of `ws` (which no audit gates, D209) under a profile that had only emptied the directory. What turns a hook off depends on the git: **by name from 2.54** (`hook.<name>.enabled=false`), **by event from 2.55** (`hook.<event>.enabled=false`, which turns off every hook declared for the event). A 2.54 therefore needs the name, and the name comes from a listing of the configuration. Layers, by profile: the audit refuses the whole `hook.*` section of the repository's own configuration before any write (R: `TestClassify`); every profile but `Commit` reads the listing (`listsConfig`: `Network` and the `Read` forms that list already did, **`WriteLocal` does since this change, one process more for every write**) and sends `hook.<name>.enabled=false` for each name the listing holds, in any file and the user's own included (`TestEachHookTheListingNamesIsTurnedOff`, `TestAWriteSendsTheNameOfEveryHookTheConfigurationDeclares`), and, whatever the git, `hook.<event>.enabled=false` for every event git runs hooks for (`TestEveryProfileTurnsOffTheHooksOfTheConfiguration`: the only line on 2.55 that needs no listing, ignored by 2.54); `Commit` reads no listing and runs what is declared (G for the user's configuration, R for the repository's: the audit refuses its `hook.*` keys before the command, so none can be added after the announcement and run). `TestAWriteTurnsAHookOffByItsNameAlone` takes the event settings away and requires the name alone to be enough. The rows of the matrix with the vector `hook.<name>.command` run from git 2.54 on and skip, with their reason, on an older git, which has no such key; the documented behavior is that of the 2.54 and 2.55 sources, and these rows were written against it and had not been run on such a git when this was written. An updating `F` of `ws` starts one process more (the listing before its `merge`: 29 processes counting the probe of the version, 28 before; an `F` that merges nothing is unchanged); since GG-22 the tag fetch and its two listings are gone, so an updating `F` of `ws` starts 22.
- **`--no-recurse-submodules` is the executor's.** `switch`, `restore`, `fetch` and `push` get it in front of the caller's options (`noRecurseSubs`, `profile.go`), and a caller that spells it, or `--recurse-submodules`, is refused (the option left the lists of `rules.go`). It is forced only where git accepts it: `TestTheRecursionOptionIsForcedWhereGitAcceptsIt` asks `git <form> -h` for every write form, so a form added later that accepts it and is not forced fails, and a forced form that git does not know fails. `branch` of a newer git takes `--recurse-submodules` too (to create branches in the submodules); the minimum refuses it, so it cannot be forced, and `submodule.recurse=false` and `submodule.propagateBranches=false` are what keep it off. Every profile also carries the settings (`submodule.recurse=false`, `fetch.recurseSubmodules=no`, `push.recurseSubmodules=no`, `diff.submodule=short`, `status.submoduleSummary=false`); measured on git 2.47, the setting alone already ends the recursion of a fetch even when `submodule.<name>.fetchRecurseSubmodules` asks for it, so the option is the second line, not the first. `TestGitSeesTheWriteSettingsOfEveryWriteProfile` shows that git reports the settings in force, over a repository that asks for the opposite, in each of the three write profiles.
- **No write starts a maintenance.** `gc.auto=0` and `maintenance.auto=false` are in every profile. `commit` and `merge` end with a maintenance run on a repository that has enough loose objects: `TestAWriteStartsNoMaintenance` makes one that has, shows that the raw command packs it (the control; the test skips with a reason when this git does not) and that the same command through its profile packs nothing. Either setting alone stops the run (`maintenance.auto=false` ends `maintenance run --auto`, `gc.auto=0` the `gc --auto` it would start), so that test cannot tell which one did; the test of the settings shows each reaches git.
- **No write downloads anything.** Only `Network` allows a protocol (`GIT_ALLOW_PROTOCOL`), so the fetch of a blob a partial clone lacks fails under `Read`, `WriteLocal` and `Commit` on every git, the 2.32 of the minimum included, where `GIT_NO_LAZY_FETCH` does not exist (it came with 2.44): `TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit`, with the raw command as the control. No form of those three profiles needs a transport. On a git of 2.44 or later the variable stops the fetch first, so the test proves the protocol only on the minimum job.
- **No program of a signature format runs, and none is written to.** The three programs (`gpg.program`, `gpg.x509.program`, `gpg.ssh.program`) and `gpg.openpgp.program` are a path inside the empty hooks directory where no file is, for every profile but `Commit`, which signs with the user's own programs (GG-34). They used to be `false`: a repository that verifies SSH signatures (`gpg.format=ssh` and an allowed-signers file) made git start that program for `%G?`, write the signed payload to its standard input and receive SIGPIPE when it exited without reading, which failed the read (`git log was ended by a signal (broken pipe)`, every time with a large payload and now and then with a small one): `TestAReadOfAnSSHSignedCommitIsNeverEndedByBrokenPipe` holds it, 1 MiB and 16 bytes, twenty times each. A signature that nothing verified reads `B`, never a good grade. It is the repository (`commit.gpgSign=true`, `user.signingkey`, which the audit calls safe) that can make a commit sign with the user's key; since GG-34 the `Commit` profile does, with the user's own program, and the row `commit/gpg.program/commit with commit.gpgSign` shows that a local program does not run while the global one does.
- **`pull.twohead` and `pull.octopus` name a program.** `git merge` starts `git-merge-<name>` for the strategy those settings name, found on the PATH. Every profile gives them a built-in strategy: `octopus`, a script of git's own exec path, and for two heads the one git would use by default, `ort` from git 2.34 (`recursive` before, and when the version is not known: `twoheadFor`, `TestTheStrategyOfTwoHeadsIsTheDefaultOfTheGitThatRuns`), so that no real merge loses `ort`. A fast-forward does not use either, and none starts a program of the repository: `TestAMergeStartsNoStrategyProgramTheRepositoryNames` merges two lines of history in a repository that names a strategy program, with the raw merge as the control that starts it. The audit refuses both as well (R, `TestClassify`), as it refuses `merge.<name>.driver`; `pull.rebase` and the `rebase.*` settings start nothing from a form of `WriteLocal` (neither `pull` nor `rebase` is one) and stay safe.
- **The directory of hooks is named absolutely.** A relative `TMPDIR` makes `MkdirTemp` answer a relative name, which git resolves from the root of the work tree (for `core.hooksPath` and for the path of a program nothing is at): `emptyHooksDir` returns an absolute path (`TestAnEmptyHooksDirectoryIsAbsoluteWhateverTMPDIRIs`).
- **A credential helper of the repository is not started by a fetch or a push, and the user's is.** `TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys` runs both against a server that answers 401 (git then asks for a credential), with a helper of the repository's `.git/config` (global and URL-scoped) and a helper of the user's file (global and URL-scoped): the user's sentinel runs and the repository's does not; `TestTheRepositorysCredentialHelperDoesStartUnderPlainGit` is the control. The view stores nothing and asks nothing: a command that needs a password fails with git's own message, which GG-21 names.
- **A write has a bound and no terminal.** `TestEveryWriteIsBoundedAndHasNoInput` shows that `Run` gives each write profile its deadline (`WriteLocal` 1 min, `Network` 5 min, none for `Commit` (the view warns after `WarnAfter(Commit)` and passes no deadline of its own since GG-33b: esc is the stop)), keeps the `Spec`'s own, and starts git with no standard input; `TestEveryWriteStartsItsCommandInASessionOfItsOwn` shows each is started in a session of its own (Unix), which is what `TestACommandCannotOpenTheTerminalOrWriteOnTheScreen` proves leaves it no terminal ("Process control"). The Windows half (`CREATE_NO_WINDOW` and the job object) is `TestACommandIsStartedWithoutAWindowAndInAJob`, run by the informative Windows job only.
- **A write form draws no patch**, so the external diff and textconv are not neutralized for it: `TestNoWriteFormReachesAnExternalDiff` runs `add`, `restore`, `switch`, `stash push` and the raw `stash pop`, `commit` and `merge` on a repository armed with all three, with the raw `git diff` as the control, and none of them starts the program. A write form that does is to be given the switches of `diff` (`diffSubs`) and a row in the matrix.
- **Filter drivers of the repository are refused, not neutralized, in a write** (a driver emptied on a write would store a pointer where the content belongs); the user's own (git-lfs) run. Whether a write may start is the audit's verdict, read again right before the write (GG-10); nothing here asks it.

- **`pre-push` does not run from `Z`, and the user is told.** The push row has `N` in the hooks column on purpose: a hook is a program the repository names, started on the user's machine with the user's rights, before anything is sent, and `git lfs install` writes one that uploads the LFS objects. Running it would make the view start a program of a repository nobody audited, which is exactly what every profile switches off; so the hook is neutralised (the hooks directory of `Network` is an empty one: `network/pre-push/push` of the matrix, `TestZRunsNoHookOfTheRepository` and `TestTheConfirmationSaysTheHooksOfThePushDoNotRun` with the raw command as the control), the confirmation says `This repository's pre-push hook does not run from DevDesk`, and a repository that routes files to LFS is not pushed at all, since without the hook the remote would receive pointers whose objects it does not have (`push-lfs`, the key greyed once the view knows; `TestAPushWithTheHookOfGitLFSAndNoLFSFileFollowsGG24a` shows a repository that has the hook and no LFS file pushes as any other). The reasoning and the option left out are [D227](../backlog.md).

### What this table does not prove

- It is the table of what the executor can start. Whether an action also starts something outside git (an editor, an agent, a pinentry) is the story's, and signing is GG-34's ("Commit signing (GG-34)").
- A letter is true on the git measured. Git 2.32 (the minimum job runs `gitexec`, `gitaudit` and `gitread`), macOS and Windows were not run for the rows that need a sentinel, which is skipped on Windows with a reason.
- `merge.<name>.driver` and every local `filter.*` are R because the audit says so; the table does not make a write that skipped the audit safe.

## Migration of `internal/git`

GX-5 (DEVDESK-906, D209, D215). The package `internal/git` (what `ws`, `:sec`, the scanners and the templates
ask git about a working copy) starts nothing itself: every command is a `gitexec.Run` and the clone is
`gitexec.Clone` (`exec.go`: `call`, `run`, `read`, `reason`). The static guard has no exception for it.

| Function | Commands | Profile |
|---|---|---|
| `ReadStatus` | `Locate`, `symbolic-ref --short`, `rev-parse --verify --abbrev-ref`, `remote get-url`, `status --porcelain`, `rev-list --count --left-right`, `describe`, `for-each-ref --points-at` | `Read` |
| `StateOf` | `Locate`, `ls-files --error-unmatch -- <path>`, `status --porcelain -- <path>` | `Read` |
| `ArchiveLocal` | `Locate`, `ls-tree -r`, `archive --format=tar` | `Read` |
| `ArchiveRemote` | `Init` (empty directory, no template), `fetch --depth=1 <url> <ref>`, `ls-tree`, `archive` | `Network`, then `Read` |
| `Sync`, `SyncContext` (`F`) | `symbolic-ref`, `config --get`, `remote`, `fetch --no-prune --no-prune-tags --refmap= <remote> +refs/heads/*:refs/remotes/<remote>/*`, `symbolic-ref`, `rev-parse --symbolic-full-name`, `rev-list`, `status`, `merge --ff-only` | `Read`, `Network`, `WriteLocal` |
| `Clone` | `clone --end-of-options <url> <dir>` | `gitexec.Clone` |

What the migration decided:

- **`F` forces no tag, prunes nothing and writes its branches only under `refs/remotes/<remote>/`** (GG-22, D224). The migration kept both (D74, D209: the story as first written
  removed them and the user corrected it, since neither runs a program), and the user reversed that on 2026-12-07 when
  `F` became one action of `ws` and of the view: a tag the remote moved keeps its local value, and the remote-tracking
  branch of a branch the remote deleted stays. `F` loses the hooks of the repository (the revision of DEVDESK-753), the
  file system monitor and every program the repository's configuration names; it keeps the repository's configuration
  for its remotes and its upstream, and the user's own credential helpers and ssh command. The audit of the local
  configuration does not gate `F` of `ws` (D209); it gates the view's.
- **`Clone` is a function of the executor and not a profile** (D215). A `Spec` acts on the top of an existing
  repository, and a clone has none: there is no local configuration to switch off, only the user's own files, the
  repository it brings in and the template it copies. `gitexec.Clone` has the `Network` switches (settings, environment,
  the empty hooks directory) and is the only other way to start git besides `Run`, `Locate` and `Init`, all in the one
  package the static guard exempts. A permanent exception for `internal/git` was rejected: it would leave a second
  launcher with a hand-kept copy of the neutralisation.
- **A fetch names its remote.** `Sync` fetches the remote a plain `git fetch` would use (`branch.<b>.remote`, else `origin`) and
  does nothing when it does not exist, since the executor refuses `--all` and a group; `fetch.all` is not followed. The name
  is the repository's text and is checked before it reaches a `Spec` (`git.ValidRemoteName`; GG-22).
- **The reads use the forms the `Read` profile has.** `rev-parse` takes `--verify` (it prints `--end-of-options` back
  otherwise), the tags of a commit come from `for-each-ref --points-at=<tag>^{commit} --sort=-v:refname` (the porcelain
  `tag` is a `WriteLocal` command; the filter is the same code), a path is a `Paths` element read literally, a reference is
  a `Revs` element read after `--end-of-options`. The options spelled by the code carry a tag name only as the glued value of
  a name the code fixed (`--points-at=`). One option was added to a rule, `fetch --depth=<n>` (`Network`), for the fetch of
  a template.
- **A folder of a repository is the repository.** The executor refuses a directory that is not the top, so `ReadStatus`,
  `RemoteURL`, `StateOf` and `ArchiveLocal` call `Locate` first and run at `Top`; the archive keeps `Prefix` as the root of
  the tree, as `git archive` did when run in the folder.
- **The error text is git's.** `reason` keeps the last line of the standard error (the rule of `lastLine`, transport
  failures included) with the URL credentials masked, so the Detail column and the footers read what they always read.
  `ErrOutputTooLarge` is the executor's.

Tests: the migrated paths are tested with a sentinel trap each, a raw control on a second repository and the code
under test on the first (`internal/git`: `read_hardening_test.go`, `migration_test.go`, `filestate_test.go`,
`archive_test.go`, `sync_test.go`), the token and the clone in `internal/gitexec` (`token_test.go`, `clone_test.go`,
`init_test.go`, `locate_test.go`). The tests of the packages that call `internal/git` (`ws`, MCP, the scanners, the
templates, the explorer, `:sec`) build their repositories with the harness; a repository made by hand panics.

Limits, besides those of "What is covered, what is not":

- The `WriteLocal` profile leaves the **local filter drivers** alone, so the checkout of the fast-forward runs a
  `filter.<x>.smudge` of `.git/config` (git-lfs after `git lfs install --local`); emptying it would write pointers. The
  audit refuses such a driver for the writes it gates, and `F` is not one of them (D209).
- The token goes only to the origin it was chosen for (above); a **local rule that matches counts**, not only the one git
  would pick, and a repository whose own configuration sets any connection key is fetched without it. What stays: a
  `remote.<name>.fetch` the repository sets is ignored by the fetch of `F` since GG-22 (`--refmap=` empty and a refspec of its
  own: "F: fetch and fast-forward"), which brings every branch of the remote; a local filter driver still runs on the checkout of the fast-forward; and
  the filters of the user's own configuration (git-lfs's `smudge`, usually) run on a clone, since a clone does not
  empty the drivers (they would write pointers).
- A **relative source path** given to `Clone` is no longer read from the working directory of DevDesk (the clone runs
  elsewhere); the callers pass forge URLs.
- Every command costs the check of the repository and, for `Network` and the `Read` forms outside `noFilterForms`, the listing of the configuration:
  `ReadStatus` took about 20 ms instead of 7 ms on a small repository (Linux, git 2.47).
- A fetch is bounded by five minutes, a read by thirty seconds, a clone by thirty minutes; none was.
- Not run: git 2.32, Windows, macOS.

## Config audit

`internal/gitaudit` (DEVDESK-902, GX-4; D209 and D210) says whether DevDesk may write to a
repository, from the configuration the repository carries in itself. `.git/config`, `config.worktree`
and every file they include are written by whoever made the repository, so a key there can name a
program git starts, move the work tree or redirect the network; the user's global and system files are
the user's own and are not audited. Reads need no audit: the `Read` profile switches off what could
run, and the view stays readable on a repository the audit refuses.

```go
v, err := gitaudit.Audit(ctx, root)                   // an error is a refusal: there is no verdict
if f, refused := v.Refusal(gitaudit.RefuseProgramKeys); refused { footer.Error(f.Message()) }
```

`Audit` is one `gitexec.Run` (profile `Read`, `config --list --show-scope --show-origin -z`, 1 MiB cap).
Git follows `include.path` and a matching `includeIf` and gives their entries the scope of the file that
includes them, so the audit judges the **effective** local configuration and keeps the **origin** of each
entry as one of three values, with no path: `.git/config`, `config.worktree`, or an included file. An
entry whose scope is neither `system`, `global` nor `command` (the executor's own settings) is judged,
a scope a later git adds included. The origin is read from the listing: the first local entry of a file
is its own (git lists an include's entries after the `include.path` entry of the including file), so the
origin it prints is `.git/config`, and any other origin is an included file.

### The table

Each key is reduced to its **shape**: section and variable in lower case (git compares them without
regard to case; the audit does the same and rejects a name that is not letters, digits and dashes, or
that is longer than 64 characters) and `<name>` where the subsection was (`merge.<name>.driver`). The
subsection is the repository's own text (a path, a URL that may carry a password, a driver name), so it
is **never kept**: a finding holds the shape, a class, a fixed reason and the origin, and its `Message()`
is fit for the footer and for the log. A rule may read the subsection or the value to decide (`url.<base>`
and `remote.<r>.url` for a transport helper, `core.hooksPath` for the folder) and never keeps either.

| Class | Meaning | Examples |
|---|---|---|
| Refused | a write on this repository is refused | `core.fsmonitor` (a program), `core.sshCommand`, `core.gitProxy`, `core.askPass`, `core.alternateRefsCommand`, `core.pager`, `core.editor`, `sequence.editor`, `credential.helper` and `credential.<url>.helper`, `gpg.program`, `gpg.<fmt>.program`, `gpg.<fmt>.defaultKeyCommand`, `diff.external`, `diff.<d>.command` and `textconv`, `difftool` and `mergetool` `cmd` and `path`, `merge.<d>.driver`, every `filter.*` (git-lfs's local `filter.lfs.*` included), `remote.<r>.uploadpack`, `receivepack`, `vcs`, `proxy`, `uploadpack.packObjectsHook`, `tar.<f>.command`, `trailer.<t>.command`, `interactive.diffFilter`, `browser`, `man` and `guitool` `cmd`, `web.browser`, a `pager.<cmd>` that is not a boolean, a `submodule.<s>.update` that starts with `!`, `lfs.extension.*`, `lfs.customtransfer.*`, `lfs.standalonetransferagent`, `gc.recentObjectsHook`, `sendemail.sendmailCmd`; `core.worktree`; `core.protectNTFS` or `core.protectHFS` that is not true (they keep a path that the file system reads as `.git` from being checked out); `fetch.bundleURI` and `transfer.bundleURI`; `lfs.url`, `lfs.pushurl`, `lfs.<url>.*` and `remote.<r>.lfsurl`; `http.proxy`, `http.proactiveAuth`, `http.sslCAInfo`, `sslCAPath`, `sslCert`, `sslKey`, `cookieFile`, `extraHeader`, `curloptResolve`, `followRedirects`, `pinnedPubkey`, `proxyAuthMethod`, `sslBackend`, the per-URL forms of each, and `http.sslVerify` or `http.proxySSLVerify` that is not true; `protocol.allow` and `protocol.<p>.allow` other than `never`; `url.<base>.insteadOf` or `pushInsteadOf` with a `<helper>::` base, and a `remote.<r>.url`, `pushurl` or `submodule.<s>.url` that starts `<helper>::`; `core.hooksPath` outside the repository or that cannot be judged; a key git would not print |
| Neutralized | present, and it changes nothing | the settings the executor sets itself in every profile (`gc.auto`, `maintenance.auto`, `log.showSignature`, `merge.verifySignatures`, the submodule recursion keys, `diff.submodule`, `status.submoduleSummary`, `tag.gpgSign`, `tag.forceSignAnnotated`, `push.gpgSign`), a boolean word as `core.fsmonitor` (the built-in daemon, switched off; a number is a program name before git 2.37 and is refused), an empty `credential.helper` (the documented way to empty the list), `alias.*` (the executor starts built-in subcommands, which no alias overrides) |
| Safe | git reads it (or ignores it) and it starts nothing | `core.repositoryformatversion`, `filemode`, `bare`, `autocrlf`..., `remote.<r>.url`, `fetch`, `push`, `branch.<b>.*`, `user.*`, `include.path`, `includeIf.<c>.path`, `submodule.<s>.path`..., the three exact names the GitLab CLI caches a remote's project in (`remote.<r>.glab-resolved`, `glab-resolved-base` and `glab-resolved-head`: a project name only that tool reads, no program and no URL git contacts, so a sibling name stays Unknown), the listed `color.*`, `advice.*`, `extensions.*`, `gc.*` and `maintenance.*` keys, and the closed list in `table.go`: no section is accepted whole, a key a later git adds to one is Unknown |
| Unknown | not in the table | everything else |

Some of what the table refuses the executor already neutralises (`core.sshCommand`, `credential.helper`,
`remote.<r>.uploadpack`, `core.fsmonitor`...): the audit is the second line, and the list the security
review of the executor asked for is refused before any write whatever the profile, so a repository that
sets one of them is refused even for a write that would not start it. The story text said
`core.sshCommand` and `remote.<r>.uploadpack` were to be neutralised rather than refused; the review's
list wins, and the executor still neutralises them for the git the audit does not see.

**Empty and valueless keys.** A program key is refused whatever its value, empty included: only the two
documented no-program values are accepted (`credential.helper=` empty, a boolean `core.fsmonitor`), and a
key with no `=` is a boolean true, which for a string key is what git refuses.

**Duplicates.** Every entry is judged, so it does not matter which one git keeps: the experiment
(`TestDuplicateKeysAreAllJudged`) shows git keeps the **first** `remote.<r>.uploadpack` (the program runs
even when a benign value follows) and the **last** `core.fsmonitor` (a program followed by `false` does
not run, and one preceded by `false` does), and the audit refuses both orders, counting the entries
(`Finding.Count`).

**`core.hooksPath`.** The value is read against the work tree (where git runs a hook), every link is
resolved, a missing folder is resolved through its nearest existing parent, and it passes only inside the
repository (`Verdict.HooksInRepo` says one was accepted: husky's `.husky/_` is the common case, and whoever
runs hooks announces and re-reads them). `~`, `%(prefix)/`, an element `..` (cleaning `link/..` lexically
gives the parent of the link, the system gives the parent of its target), an empty value, a dangling link
and a path that cannot be resolved are refused: an empty value is read by git as the root, and the other
three cannot be judged. Case-insensitive file systems that spell the root differently are refused (the
safe direction).

### Policy

`Verdict.Refusal(policy)`: `RefuseProgramKeys` refuses on a Refused finding and only reports an Unknown
one (the policy today); `RefuseUnknownKeys` also refuses on an Unknown finding, with the sentence
`Unknown setting in this repository's .git/config: foo.bar` (and `... in a file this repository's
.git/config includes: ...` for an included file). A refusal reads `This repository's .git/config sets
gpg.program, which names a program git would run`. The decision to go strict is the user's (D209): when,
on 20 of their repositories, it would refuse at most one (5 % or less) and none of those synced each
week. `F` of `ws` is **not** gated by the audit; it runs under the profiles instead ("Migration of `internal/git`"). A verdict
that was never read (the zero value) and an error refuse: `*gitaudit.ReadError` has a fixed text and
keeps its cause for `errors.Is` (`gitexec.ErrWrongRepository`, `ErrTimeout`, a cancelled context).

### Limits

- **A snapshot.** A key written between the read and the command is not seen. The caller of a write
  reads the audit again right before it (GG-9, GG-10); a multi-step action that changes the branch
  between two commands (a switch, then a stash) audits again between them, since an `includeIf "onbranch:"`
  can start to apply after the first.
- **An `includeIf` that does not hold is not read**, by git or by the audit
  (`TestIncludes`: git does not run it either). `Verdict.Includes` counts the include entries that
  were followed.
- **`core.worktree` that points elsewhere** is stopped by the executor's check of the repository before
  the configuration is read (`gitexec.ErrWrongRepository`), so the audit returns an error and not a
  finding that names the key; one that points back at the repository gives the finding.
- **A URL rewrite to an ordinary host is Safe** (`url.<base>.insteadOf`): where a fetch goes is the
  remote the user set, and the forge token that must not follow a rewrite is withheld by the executor (`Spec.Token`, "Executor"). Only a `<helper>::`
  base, which hands the URL to a program, is refused.
- **Hooks are files, not settings.** The audit does not look at `.git/hooks`: the profiles neutralise them,
  and a commit announces the ones it runs (GG-33a).
- **Unknown is not safe.** A key the table does not list may start a program in a later git; today it is
  reported and does not refuse, and the table accepts no section whole (only `alias`, which is Neutralized,
  and the refused `filter`, `pager` and `lfs` rules are by section). `lfs.*` is never Neutralized: git-lfs
  starts from the user's own global `filter.lfs` on a write (the executor empties filter drivers for a read
  only), so its `extension` commands, its transfer agents and the server it talks to are refused, and
  every other `lfs.*` key is Unknown.
- **The list of findings is bounded, the counts are not.** At most 64 refused and 64 unknown shapes are
  kept (`Truncated` says one bound was hit), the refused ones first; `Refusal` reads the exact counts, so a
  bound never turns a refusal into an acceptance (a verdict that holds a refused count and no finding still
  refuses).
- **A file git cannot finish reading.** A `core.attributesFile`, `core.excludesFile` or `include.path` that
  names a FIFO or `/dev/zero` can stall or flood the read: the executor's timeout and output cap bound it
  (`ErrTimeout`, `ErrOutputTooLarge`), and the audit then errors, which refuses.
- **A configuration git cannot parse.** Git refuses a whole configuration file on a line it cannot read,
  an unknown escape included, and then every command on the repository fails, the check of the top of the
  repository first: the audit errors with `ErrWrongRepository` as its cause (`gitaudit: the folder is not the
  top of a repository`, which here means "git did not find a repository it could read") and refuses
  (`TestAConfigurationGitCannotParseIsRefused`). A backslash starts an escape in a configuration value, so
  a test that writes a Windows path into a file by hand spells it with forward slashes (`configPath`, which
  git accepts on Windows); `git config` (`AddConfig`, `SetConfig`) escapes its own value.
- **Windows and git 2.32.** The package runs on Windows in the job `Git (windows-latest, packages)` (`mise run
  test-git:rest`, D252); the sentinel traps are skipped there. Git 2.32: below.

### The filter drivers (the spike of the story)

Reads: a local `filter.<x>.clean`, `smudge` or `process` is emptied by the `Read` profile with
`required=false` (`filterOverrides`), which the matrix of the executor shows disables the driver on git
2.47. Writes: a driver is neither emptied (a switch or an add would store the wrong content) nor run
without the user's knowledge: the audit refuses every local `filter.*`, and the user's own (global)
drivers run. **Measured on git 2.32 by the weekly job of `Platforms` (read its summary; until the first run it is not measured).** What
that job runs (GG-4): `go test ./internal/gitaudit/... ./internal/gitexec/...` on a git 2.32 build, in
particular the filter rows of `TestProfilesNeutraliseTheVectorsTheyMean` (does an empty `process`
disable the driver, does `required=false` stop a missing program from failing the command) and
`TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`; the form of the listing (`--show-scope` since git
2.26, `--show-origin` with `-z`) is read by `TestAuditReadsTheListing`. If the empty override does not
disable the filter at 2.32, the read must refuse a repository with a local filter instead (GG-8).

### The sample

`go run ./internal/gitaudit/cmd/gitaudit-sample [-shapes] [-scan DIR] [REPOSITORY...]` runs the audit
on the user's repositories and prints counts: how many were read, how many hold only known settings, an
unknown one or a refused one, the share outside the safe list (a warning in the first line above 20 %),
and whether the strict audit's threshold (at most one repository and 5 %) is met; a sample under 20
repositories says so. It reads only, prints no path, no value and no key name, not even in an error.
`-shapes` is opt-in and adds the shapes of the refused and unknown keys with the number of repositories
holding each (`merge.<name>.driver  3`): that list is what completes the safe table, and it names
sections the user's tools wrote. The 20 repositories are the user's to choose and run; nothing was
measured on them here.

## Guards

Three guards keep git behind the executor. They are the family of G2, G3, G6 and G9 (a static test that
reads every non-test `.go` file of the module with `go/parser`, a register of exceptions keyed by file and
function with the exact count and a reason, a detector that must still see its own synthetic sources) and of
`engineguard.Check` and `ports` (a run-time check in a test binary that panics with a named identifier).

### The static guard (`TestGitExecGuard*`, `internal/engineguard/git_launch_guard_test.go`)

It fails, with file, line and function, on a place outside `internal/gitexec` that starts git or looks it up.
A site is, once constants are folded (file-level constants and variables, the local ones of the declaration,
concatenations, a path whose last element is `git` or `git.exe`, any case):

| kind | what |
|---|---|
| `named` | `exec.Command` or `exec.CommandContext` of git |
| `variable` | the same of a variable, field or call named after git (`gitPath`, `cfg.GitBinary`, `pathToGit`): the binary a `LookPath("git")` found, started later |
| `lookup` | a call named `LookPath` given git |
| `field` | a composite literal key naming a program (`Name`, `Binary`, `Bin`, `Path`, `Cmd`, `Command`, `Program`, `Exe`, `Executable`, `Tool`) whose value is git: `toolCmd{Name: "git"}` |
| `literal` | any other call given the string `git` or `git.exe` (lower case) as an argument: `locateBinary("", "git")` |

`internal/gitexec` (every directory below it) is exempt as a whole; the guard requires that `run.go` still
carries a site. The exceptions, `gitExceptions`, each with `Sites` exact and a reason, are:

| file | function | |
|---|---|---|
| `internal/credentials/git_exec.go` | `gitCommand` | permanent: git from an empty directory made for the call, with `GIT_CEILING_DIRECTORIES`, so it finds no repository at all (DEVDESK-745) |
| `internal/nexusbench/secrets.go` | package level | permanent: `git check-ignore -q` on a secret file of the bench, a development tool |
| `internal/scan/kubeconform_render.go` | `resolveRenderScope` | permanent: which repository holds the directory a scan targets, to size a container mount. It runs `rev-parse` and `config` through the scanners' runner **without the profiles of gitexec**: none runs a program of the repository, and `gitEnviron` drops `GIT_DIR`, `GIT_WORK_TREE` and `GIT_CONFIG*`, but it is not the hardened path |
| `internal/scan/toolbox.go` | `Detect` | permanent for now: the one detection of the binary and its version (`Report.GitVersion`), which the configuration screen shows and the git view reads (GG-7 reads it, it does not write another). `git --version` opens no repository, so the executor's hardening has nothing to act on; it runs with DevDesk's own environment and is bounded by a 5 s timeout (`versionTimeout`, which every version probe of `Detect` shares) |
| `internal/testutil/gitrepo/repo.go`, `version.go` | `(*world).runWith`, package level | permanent: the harness makes the repositories and asks `git --version` once |

The first three of the table are the three the story declared; the harness and the detection are named here because
the code starts git there today. `internal/git` had two **temporary** entries until GX-5 (DEVDESK-906) moved it behind the
executor and deleted them: the register has no temporary entry left, and `TestGitExecGuardInternalGitHasNoException` fails
on any new one under `internal/git/`. A fourth permanent site is a decision: the test that
lists the permanent files fails. `internal/gitaudit` needs no exception: it imports only gitexec and starts nothing itself. The configuration screen (`internal/ui/configuration`) starts nothing: it
shows `scan.Report.GitVersion`, so there is no site there.

What it does not see (limits, the neighbouring guards say the same of themselves):

- A program name built at run time (a function result, a field, a parameter, a configured path) and a
  constant defined in another file of the package. A variable is read by its name, not by where it came from,
  so a binary returned by a helper and kept under another name is a miss; the look-up helper that was given
  `"git"` is the usual way it is caught.
- Flow is followed inside one top-level declaration, by name and without scopes.
- A renamed `os/exec` import is seen; a dot import, a function value (`start := exec.Command`),
  `syscall.Exec`, `os.StartProcess`, a plugin and cgo are not.
- An external program is not seen: a shell line (`sh -c "git ..."`), a program that starts another by name (`exec.Command("env", "git", ...)`, `xargs`, `nice`: git is an argument there), a script, a Makefile or mise task, a
  workflow, a hook, an alias, and every program that itself starts git (an editor, a credential helper, the
  scanners).
- A `"git"` passed to a call for another reason (a package name, a URL scheme) is reported like a launch; the
  way out is an exception with a reason.
- `_test.go` files are not scanned: a test that starts git on its own is the run-time guard's only when it
  goes through `Run`, `Locate`, `Init` or `Clone`. A test that makes a repository by hand and hands it to the code under
  test panics there (`DEVDESK-GG`), which is what moved the tests of `internal/git` and of its callers onto the harness.
- The exempt directory is exempt as a whole: the guard does not check what the executor does with git.

### The run-time guard (`DEVDESK-GG`, `internal/gitexec/rootguard`)

In a test binary, `gitexec.Run` panics before it starts any process when the directory is not a repository a
factory of `internal/testutil/gitrepo` made, or lies in one: the DevDesk checkout, a repository of the
developer, a directory that merely exists. The panic names `DEVDESK-GG` and the path. The check comes after
the check of the `Spec` (an invalid spec is still `ErrInvalidSpec`) and before the first `git` (the check of
the repository is one). A test of a command that must fail on a directory that is not a repository uses
`gitrepo.NotARepository(t)`, an empty directory the harness made and registered; a bare `t.TempDir()` panics.
A panic, not an error, so a test that expects a failure cannot pass on it.

The registry is the harness's (`gitrepo.Allowed`); the two sides meet in a leaf package because they cannot
import each other (gitexec is production code, and the tests of gitexec import the harness, which would
import gitexec back). `rootguard.SetSource` installs the registry (the harness does it from an `init`, so
importing the harness is enough) and panics outside a test binary; `rootguard.Check` does nothing outside
one. With no registry installed, a test binary that does not import the harness, every path is refused: the
guard fails closed. `SetSource` is called only from the harness (`TestGitExecGuardOnlyTheHarnessInstallsTheRegistry` reads every file, tests included, so no `_test.go` can disarm the guard), and `SetSource(nil)` panics with `DEVDESK-GG`. Limits: a test that starts git itself (`exec.Command` in a `_test.go`) is not seen; the
registry is global and does not combine with `t.Parallel` across tests that swap it; a symbolic link that
leads out of a root is refused and a path that cannot be judged is refused (the safe direction).

## Process control

GX-3 (DEVDESK-901). `exec.CommandContext` ends `git` and nothing it started, and a process with a terminal can
write on the screen of the TUI, so every command runs in a group of its own with no terminal and no window,
and the end of its context ends the group (`internal/gitexec/process*.go`).

| | Unix (Linux, macOS, WSL) | Windows |
|---|---|---|
| Start | `Setsid`: a new session, so the command is the leader of a process group of its own and has **no controlling terminal** | `CREATE_SUSPENDED \| CREATE_NO_WINDOW`, placed in a job object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), then its one thread is resumed |
| The context ends | `SIGTERM` to the group (git removes its lock files), then up to `termGrace` (2 s) for the group to be empty, then `SIGKILL` to the group | `TerminateJobObject`, at once: no polite signal |
| The command ends by itself | nothing is signalled: the group may be gone and its number reused | the job is closed, which ends what a hook left behind |
| Stdin | none (the null device) unless the `Spec` gives one | same |

Run returns `context.Canceled` for a cancelled context and `ErrTimeout` (also `context.DeadlineExceeded`) for
its own timeout; `Result.Elapsed` is the time Run took, checks included. `WaitDelay` (2 s) bounds the wait for
the pipes after the command was stopped **and** after it exited with success: a grandchild that keeps them open
returns Run with `Result.PipesHeld` set and the output read so far, and the command is a success (a commit whose
hook backgrounds a process did commit). The process itself is not stopped at that point.

**Timeouts per profile** (`DefaultTimeout`, a `Spec.Timeout` overrides): `Read` 30 s, `WriteLocal` 1 min,
`Network` 5 min, `Commit` none. They are the starting values of the executor, confirmed here and kept:

- `Read`, 30 s: a read of a repository that is not on a slow share takes a fraction of a second and the view
  shows its own load; the value is a ceiling for a pathological history or a network file system, not a
  budget. The measures of the graph (GG-2b) set the per-read values that need more.
- `WriteLocal`, 1 min: bounded by the disk, no network.
- `Network`, 5 min: a large fetch or push on a slow link; a stalled transfer does not wait that long, since
  `http.lowSpeedTime=60` ends it after a minute without data and ssh runs with `BatchMode`.
- `Commit`, none: its hooks are the user's own (a test suite, a linter) and an automatic stop would leave a
  half-run hook. The caller cancels the context (esc), and `WarnAfter(Commit)` is one minute, the threshold the
  view reads to say it is still working; Run never acts on it. The commit of the view passes no `Spec.Timeout`
  (GG-32 passed one minute, which stopped a hook that was only slow; GG-33b, D244, removed it: the user stops a
  commit with esc and the view only warns after a minute, "Long and interactive hooks (GG-33b)"), and the
  message travels as `Spec.Message`, in a private file the executor makes and removes ("Committing (GG-32)").

**The signal guard.** G6 (`TestNoProcessIsKilledByHand`, `internal/engineguard/kill_guard_test.go`) was
extended, not duplicated (decision D213): `internal/gitexec` is a Required scope, and the places that may
signal or place a process are named: `confine` and `signalGroup` of `process_unix.go` (the `Setsid` and `Cancel`
of a command, and the one `syscall.Kill`), `startInJob` and `closeJob` of `process_windows.go` (a second home of
the job object, `jobHomes`: each home has exactly one `TerminateJobObject`, in `closeJob`). Nothing else in the
package may call `Kill` or `Signal`, assign a `Cancel` or a `SysProcAttr`, or start a command without a context.
At run time `signalGroup` refuses what is not the group of a command this package started (pid 1 and below,
which would be `kill(-1)`, DevDesk, its own group): an error in production, a panic naming `DEVDESK-GG` in a test
binary. The test seam is `gitCommand` (a helper process, the test binary started by its path, in place of git),
never a script and never a copy of the binary (F2).

Limits, written down:

- A process a hook starts that leaves the session (`setsid` in the hook, a daemon, `git gc --auto`, which
  detaches) is not in the group and is not stopped. `gc.auto=0` and `maintenance.auto=false` are set by every
  profile; a hook that daemonises on purpose is the user's.
- On Unix the group is signalled by its number, from the cancellation of the command, while it is waited for. The
  kernel does not give a number to a new process while a group of that number has a member, so the number stays
  the command's own until the group is empty; the window that is not closed is the one after it: the poll that
  asks whether the group is empty runs every 10 ms, and a number reused by an unrelated process that became a
  group leader between two polls would be signalled (`SIGKILL` only after the whole grace has run with the group
  still non-empty, so it takes a group that outlived its leader and then a reuse inside the grace). Nothing is
  signalled after the command was waited for.
- `SIGKILL` of git (after the grace, or on Windows at once) can leave `.git/index.lock` or another lock file; the
  next write says so. Nothing removes a lock file.
- Windows: `TerminateJobObject` gives git no chance to clean up, and the whole of `process_windows.go` and its
  test were cross-compiled (`GOOS=windows go vet`) and never executed on a Windows machine. The first run is the
  job `Test (Windows)` of the git graph work; `process_windows_test.go` checks `CREATE_NO_WINDOW` and that
  terminating the job ends the command. Since D252 `internal/gitexec` runs on Windows in `Git (windows-latest, packages)` instead.
- macOS: `Setsid` and the group signal are the same calls, but nothing was run there; the pseudo-terminal test
  (`process_tty_linux_test.go`) is Linux only.
- The pseudo-terminal test needs a process with a controlling terminal, which the test binary gets as a supervisor
  (`Setsid` + `Setctty` on a pty slave); where the pty cannot be made the test skips, and where the control
  (the same child run with no process control) cannot open the terminal it skips too: a test that passed without
  being able to fail would prove nothing.
- Stdin is closed to a hook (the null device), so a hook that reads it sees an end of file; an ssh or an askpass
  that needs a terminal fails with its own message, which GG-21 reads.

## Platforms

The git packages are tested on Linux by the required `Test` job (`-race`, in `ci.yml`), and since GG-4
(DEVDESK-903) also by a separate workflow, `.github/workflows/git-platforms.yml`. It is **never
required, but red when a test fails** (D211, the same precedent as `windows.yml`, D206, amended by D249): it is
filtered by paths, and a required check that a pull request does not trigger stays pending, so it cannot be one;
a guard (`internal/ui/testutil/git_platforms_guard_test.go`) fails if a job takes a required name, carries
`continue-on-error` on the job or its test step, loses it on any other step, loses the summary or its warning,
gets a secret or a write permission, uses an action `ci.yml` does
not use, keys a cache on something a fork controls, or reaches `ci.yml` or `mise run ci`.

### What runs where

| What | Where | When | Command |
|---|---|---|---|
| the git packages, `-race` | `ubuntu`, the `Test shard (...)` jobs of `ci.yml`, gathered by the required `Test` check | every pull request | `mise run test-race:<shard>` (`gitview` has its own, the other git packages are in `rest`) |
| the git packages, no `-race` | `Git (ubuntu-latest)`; on macOS and Windows `Git (<os>, packages)`, `Git (<os>, gitview 1/2)` and `2/2` (D252) | pull request or push to main touching `internal/git*`, `internal/testutil/gitrepo`, `internal/ui/gitgraph`, the workflow, `mise.toml`, the summary script, `go.mod`, `go.sum` or what the tests of `gitexec`, `gitaudit`, `gitread` import directly; every night at 03:00 UTC on main; by hand | `mise run test-git` (ubuntu), `test-git:rest`, `test-git:gitview-1`, `test-git:gitview-2` |
| the traps, the audit and the reads on git 2.32.7 | `Git 2.32 (minimum)` (ubuntu) | every Monday at 04:00 UTC; by hand; the same paths as above | `mise run test-git-minimum` |

`mise run test-git` is the one list of packages (`gitexec`, `gitaudit`, `gitread`, `gitlock`, `gitgraph`, `gitversion`,
`testutil/gitrepo`, `ui/gitgraph`). On macOS and Windows the list is split in three jobs (D252): `test-git:rest` is every
package but `ui/gitgraph/gitview`, and gitview runs in two shards, `-run Test[A-E]` and `-skip` of the same pattern.
`TestGitShards*` (`internal/ui/testutil/git_shards_guard_test.go`) fails when a package of `test-git` is in no task or
two, or when the two shards are not complements. `Test (Windows)` runs none of the git packages any more. The git 2.32 job builds git 2.32.7 from the official tarball
on kernel.org, checks it against a SHA-256 pinned in the workflow (the sum kernel.org publishes), caches the
installation (saved only from main after a passing run, key: runner OS, version, sum), puts it first on `PATH`,
fails if `git --version` is not `git version 2.32.7`, and runs `internal/gitexec`, `internal/gitaudit`, `internal/gitlock` (the lock text, on a real lock) and
`internal/gitread` verbose (`mise run test-git-minimum`). Its summary counts the skipped tests, and among them the ones that
say this git lacks a form or a setting (`absent before git X.Y`, `is a setting of git X.Y and later`: D216): those are
proven absent or refused before they skip, and every other skip is a trap that proved nothing about 2.32. A bump of the version
edits `GIT_VERSION` and `GIT_SHA256` together.

The questions this job answers, and that no run had answered before it (read them in the job summary, never
assume): does an empty `filter.<x>.process` and `required=false` neutralise a filter on 2.32 (the filter rows of
`TestProfilesNeutraliseTheVectorsTheyMean`, GG-8 if not), do the 27 vectors of the harness fire and get refused
(`TestEveryTrapIsArmedAndFiresOnRawGit`, `TestEveryVectorOfTheHarnessIsRefusedAndNothingRuns`), does the listing
of the audit parse (`TestAuditReadsTheListing`), and does each subcommand the executor lists accept
`--end-of-options` (`rev-parse` prints it back without `--verify`, section Executor). A subcommand that does not
is reported by a failing test, not assumed.

### What has never run

Nothing in the git packages had run on macOS, native Windows or git 2.32 before this workflow; the first runs
are the evidence, and a failure there is a finding. WSL has no job (below). Windows and macOS are "not
measured" until a run exists; a green run on a hosted runner is not a run on a user's machine (antivirus,
filter drivers, a real `core.autocrlf`, a network share).

### What the first runs found (DEVDESK-1057, 2026-12-26)

The nightly runs of 2026-12-24 to 26 and the weekly git 2.32 run of 2026-12-21 were all "success" while their
`tests` steps had failed (by construction, D206/D211; since D249 such a failure turns the job and the run red,
still not required). What they showed, and what was done:

- **Windows: no test had run since 2026-12-20.** `jdx/mise-action` extracts mise with `unzip` looked up on the
  runner's PATH, and the `windows-2025-vs2026` image of 2026-12-13 no longer has one there (`Unable to locate
  executable file: unzip`, then `mise: command not found`), in `Git (windows-latest)` and in `Test (Windows)`
  alike. A step before the action, `.github/scripts/windows-unzip-path.sh`, adds to `GITHUB_PATH` one folder of the
  job holding only `unzip.cmd`, which hands the zip to `%SystemRoot%\System32\tar.exe` (never Git for Windows'
  whole `usr/bin`, whose `find`, `sort` or `link` would shadow the Windows programs of the later steps). The last Windows run that
  ran (2026-12-18, an older commit) failed in `gitexec`, `gitread` and `testutil/gitrepo`; the next run is the
  evidence.
- **Windows: the stamps of a file** (no inode, no ctime, a chmod that changes no mode bit) fail
  `TestAStampMovesWhenAFileIsTouched` there; that was DEVDESK-1059, done with DEVDESK-1066: the stamp of a path opens
  it on Windows for its attributes alone and takes the file index and the change time (`fstat_windows.go`), and the
  chmod case, which changes nothing on NTFS, is skipped with that reason.
- **macOS: the summary step itself died** on a test name that is not UTF-8 (`awk: towc: multibyte conversion
  failure`), so the job had neither summary nor warning. `go-test-summary.sh` runs under `LC_ALL=C`.
- **git 2.32: two product failures**, both fixed: `check-attr` refused `--end-of-options` (every read of the
  filters failed: section Executor, `check-attr` takes its attribute names bare) and `for-each-ref` cut a `%00`
  inside `%(then)` (every clone with an `origin/HEAD` failed `ReadUnreachable`: the symbolic-reference read).
  And four tests that assumed a newer git: `gpg.format=ssh` (2.34), the `--[no-]` spelling of `switch -h`, the
  index left dirty by a refused `switch --track` (D239's measure, 2.47.3), gpg's status on a failed signature
  (2.32 prints none). On 2.32 a switch in a partial clone whose blob is missing does not fail: it switches and
  leaves the file deleted in the work tree, nothing downloaded; the view never switches a partial clone
  (`switch-partial-clone`). `mise run test-git-minimum` passes on a local build of 2.32.7.
- **macOS: product texts.** ENXIO is `Device not configured` there (`NeedsTerminal`), and its libcurl says
  `Couldn't connect to server` (`gitnet`). The stamp of a file has the device, the inode and the ctime on macOS
  too (`fstat_darwin.go`), as the probe of the hooks needs once D211 ungreys the writes there.
- **macOS: tests that stood on Linux by half.** The view's tests set the platform of the writes (`linux(m)`,
  `SwapPlatformForTest`) but the probe of the hooks read `runtime.GOOS`, so every commit test found `N` greyed
  with `Cannot tell which hooks a commit would run`; `gitread.SwapHooksPlatformForTest` is the other half, in
  the `TestMain` of `gitview` (a test door: the engineguard forbids it in production code, so `SwapPlatformForTest`
  does not call it; `internal/app` runs on Linux only). A few tests that say a write key is lit build the
  view on Linux (`openedOnLinux`). `TestReadState` expects the platform's own answer.
- **macOS and Windows: the harness.** A gpg home under the deep temporary directory of macOS made the agent
  socket too long (`gpgHomeDir` falls back to `/tmp`); a file name the file system refuses (not UTF-8 on APFS, a
  line feed or `*` on NTFS) skips the test that needs it (`Repo.WriteFile`); the full-hash branch test made two
  spellings of one name on a file system that ignores case.

The gitview package took the whole 20 minutes on macOS (PR #697, job 160600068700: gitexec 522 s and gitread
460 s there against about 93 s and 71 s on Linux, five to six times slower; gitview 235 to 310 s on Linux, so 20
to 30 minutes on macOS): `mise run test-git` now gives go test 45 minutes, inside a 50 minute step and a 60 minute
job (`TestGitPlatformsTimeoutsAreNested` holds go test < step < job; since D252 the split jobs of macOS and Windows
have shorter clocks, 25/30/40 minutes for a gitview shard and 30/35/45 for the rest, and Ubuntu keeps 45/50/60). Not verified until the next runs: that 45
minutes is enough, and the Windows failures of 2026-12-18 that are not listed above (the include of a
`gitdir:` condition, a `logs/refs` touched by a read, a reference named after a Windows path).

What the Windows runs of 2026-12-26 showed (DEVDESK-1066): every failure below was in the tests, except the stamps (DEVDESK-1059, product, done here) and the long path of a stage (DEVDESK-1067, product, open):

- **A `logs/refs` touched by a read** (`gitread`, `gitlock`): nothing was written. The snapshots took the mtime from
  `DirEntry.Info()`, which on Windows is the copy NTFS keeps in the parent folder and refreshes lazily; the walk
  itself opens each folder and refreshed it. The snapshots use `os.Lstat`.
- **The `gitdir:` condition**: the pattern was `r.GitDir`, whose `\` wildmatch reads as escapes. The tests write
  what `git rev-parse --absolute-git-dir` prints (`gitDirCondition`).
- **A reference named after a Windows path** (`--output=C:\...`, a `:` and a `\` no reference name holds): the
  file is relative, in the repository the command runs in.
- **CRLF after a stash** (`gitexec`): `Run` drops `GIT_CONFIG_SYSTEM`/`GIT_CONFIG_NOSYSTEM` like every `GIT_*`
  variable, so it reads the system file of Git for Windows (`core.autocrlf=true`) where the harness's commands do
  not. In the product both are the user's git and agree; `useGlobalConfig` writes `core.autocrlf = false` first
  (`TestRunOfATestSeesNoSystemLineEndingConversion`).
- **`Repo: "/x"`** is absolute on Unix only: the shape tests of the stash forms were refused for their path on
  Windows, and the refusal tests passed for that wrong reason. They name `absentRepo`
  (`TestNoSpecOfATestNamesAPathAbsoluteOnUnixOnly`).
- **Hook traps with no control** (`TestStash*RunsNoHookOfTheRepository`): the sentinel skips on Windows, so the
  positive control never fired; they skip there as the view's do (`skipNoSentinel`). These three skips, like every
  sentinel skip, must be armed (the sentinel measured on Git for Windows) before D211 ungreys the writes on Windows: until
  then nothing proves on Windows that a stash runs no hook of the repository.
- **A hundred thousand references** to one loose commit passed the 30 s of the profile: `for-each-ref` reads the
  object again for each reference (`%(objecttype)`, `%(*objectname)`, `%(contents:subject)`), a file opened each
  time. The test packs the objects first. Not run on Windows since.
- **The view**: `:/x` is a folder `:` NTFS refuses at the `MkdirAll` (`TryWriteFile` reads that error as a refused
  name too); `TestTheFieldCutsALongListOfHooksAsTheRegistryDoes` read the registry before the skip of the writes.
- **The stamps** (DEVDESK-1059, done in the same branch): see the bullet above and "The stamp of a path on Windows".
- **Still red, on purpose**: `TestAPathOverTheLimitIsSaidTooLongAndNothingIsStagedInPart` (DEVDESK-1067):
  with `core.longpaths=false` the status lists no long path at all (the lot was `ok.txt` alone, `Staged 1 file`), so the
  view stages what it shows and says nothing of the file it cannot see; what to say there is an open question.

The question of a switch from a detached HEAD (GG-27, `ReadUnreachable`) is in the same case: it appears only where the writes are not greyed (Linux and WSL2, D211), and git 2.32, Windows and macOS were not run for that read.

### The stamp of a path on Windows (DEVDESK-1059)

`gitread.StampPaths` compares the files a hook may have touched by their stamps (device, inode, mode, size, mtime,
ctime). On Linux and macOS the `lstat` data carry all of it and nothing is opened. On Windows `lstat` (GetFileAttributesEx)
has no file identifier and no change time, so `statPath` (`fstat_windows.go`) opens the path with `FILE_READ_ATTRIBUTES`
alone (guard N-W1 folds `stampAccess`; `openForStamp` is its registered opener), sharing read, write and delete, with
`FILE_FLAG_OPEN_REPARSE_POINT` (a link or a junction is stamped as itself, never followed, as `lstat` does),
`FILE_FLAG_BACKUP_SEMANTICS` (a folder a status lists), the identification-only quality of service and
`FILE_FLAG_OPEN_NO_RECALL` (no cloud placeholder downloaded), and closes it before it returns. The path is in the
extended form (`fsPath`: `\\?\C:\...`, `\\?\UNC\...`, cleaned first), for the `lstat` too, so a path past 260
characters is stamped and a file called `CON`, `NUL` or `COM1` is a file, never the device. `Dev` is the volume serial
number, `Ino` the 64-bit file index (on ReFS the 128-bit identifier is not read, the dates still are), `Size` and `MtimeNs`
come from the same handle and `CtimeNs` is the change time of `FILE_BASIC_INFO` (read into an 8-byte-aligned struct),
which `os.Chtimes` cannot set back. Not every volume has them: FAT and exFAT have no change time and some SMB servers
answer zero; a zero index or change time is an error (`errNoIdentity`), so there the stamps are incomplete rather than
weaker. Any failure of the open or of a query is an error: the path gets no entry and the stamps are incomplete, never an
equal stamp. Missing is only what `missingErr` proves (`ERROR_FILE_NOT_FOUND`, `ERROR_PATH_NOT_FOUND`): `os.ErrNotExist`
also matches `ERROR_BAD_NETPATH`, and a share that went away would have made two equal "missing" stamps. The cost is one open and two queries per path, at most `MaxFiles` (5,000) paths.
The stamp of a hook (`hookStamp`, from `FileInfo` alone) stays the mode, the size and the mtime on Windows: the probe of
the hooks runs on Linux only (`hooksGOOS`, D211). Nothing is ungreyed: the commit that reads the stamps stays greyed
outside Linux and WSL2. The tests (`fstat_windows_test.go`, `TestAStampMovesWhenAFileIsTouched`) run in the Windows jobs
only; the system's answer to an attribute-only open against a handle that shares nothing is logged (`PROBE devdesk-1059`),
not asserted.

### The switch on Windows, macOS and git 2.32 (GG-26c)

The Windows half of the switch, in `internal/fileinuse` and the Windows rows of `measured_switch_test.go` (`fatal: cannot create directory at`, `Invalid argument`), runs only in the informative `Git (windows-latest, ...)` jobs, so the first run of that job is its first run on any machine: nobody has looked at it on a user's Windows machine. The writes of the view stay GREYED outside Linux and WSL2 (D211), so in production the Windows machinery is dormant: it is proved by tests that drive it through the platform seam, not by a switch a user started on Windows. The case-sensitivity test of the switch has not been confirmed on macOS at the time of writing: to be confirmed by the first macOS run of the `Git (macos-latest, ...)` jobs. Git 2.32 has not run the switch tests either (the minimum job runs the executor, the audit and the reads only).

### Ungreying rule (D211)

A `[P]` criterion does not block the merge of a story. It blocks the **ungreying of the git view's writes on its
platform**: the writes stay greyed outside Linux and WSL2 until 20 consecutive runs of that platform's job show
no failure that is not explained and fixed.

### Measuring the stability period

Not measured yet. The rule is at most 2 % of intermittent failures over 20 runs, which at that size is zero
unexplained failures. The runs are read from GitHub, for example:

```bash
gh -R anthnel/devdesk run list --workflow git-platforms.yml --branch main --limit 40 \
  --json databaseId,event,conclusion,createdAt
gh -R anthnel/devdesk run view <id> --json jobs --jq '.jobs[] | {name, conclusion}'
```

Since D249 (DEVDESK-1057) the job's `conclusion` is the verdict: a failing test makes it `failure`, and the job
summary names what failed. A run counts as a failure when that platform's job is not `success`; a job that is
`cancelled` because no runner picked it up (macOS, run 51839667968) or because a newer push replaced it is not a
test result and is said so, not counted either way. Count the last 20 runs on `main` (push, nightly, dispatch) of that job, and every failure must be
explained (a real regression, a runner image change, a flake fixed) before it is discounted. The duration of each
job is on the same view; the measure goes in `docs/measurements/` when it has been taken.

### WSL: a manual checklist

There is no WSL2 job (D211: a third-party WSL action on a Windows runner would add an unpinned dependency to a
workflow that runs a pull request's code). Whoever touches the git view copies this list into the pull request,
runs it in a WSL2 distribution, and says what they saw:

- [ ] `git --version` is 2.32 or later inside the distribution; the view says so when it is older.
- [ ] A repository on ext4 (`~/work/x`): open the view, stage, commit, switch branch, read the graph. It is the
      supported case.
- [ ] A repository under `/mnt/c/...` (drvfs): the same, and note the time to open (the status of a large
      tree is slow there) and any refusal or error text.
- [ ] Line endings: a file with CRLF checked out with `core.autocrlf=true`, then `false`; the status and a stage
      do not show every line changed, and nothing is rewritten.
- [ ] A path longer than 260 characters inside the repository, on ext4 and on `/mnt/c`.
- [ ] The lock: hold `.git/index.lock` (`touch`), start a write; the view says so and does not delete it, and
      keeps working after the lock is removed.
- [ ] A `.git` that is a file (a worktree and a submodule), opened from the view.
- [ ] A branch whose name differs from another only by case, on `/mnt/c`.
- [ ] Windows `git.exe` on `PATH` ahead of the Linux git: the view runs the Linux one, or says which it found.
- [ ] A signed commit (GG-34): `commit.gpgSign=true` with a gpg key whose agent is relayed from the Windows host (gpg4win) or run in the distribution. With the key unlocked the commit is made and signed; with it locked the footer says `Signing needs a passphrase: unlock your key agent, or commit from a terminal` and nothing is committed; note whether a window of the host opened and whether `esc` closes it.

### Limits

A hosted macOS queue or a runner image change can fail a run for a reason that is not the code. The git 2.32 build is Linux only (macOS and Windows run the git their image ships, whose version is each summary's last line). No self-hosted runner is used, on purpose.

### What git 2.32.7 showed

The first runs ([run 47534154499](https://github.com/anthnel/devdesk/actions/runs/47534154499), `gitexec` and `gitaudit`
only, git 2.32.7 built with libcurl) failed on seven things, and the run of the change that dated the forms
(`gitread` included) on three more. Each is explained and decided (D216); none hid a defence that does not hold.

| What failed | Why | Decision |
|---|---|---|
| the sentinel of `gpg.ssh.program` (three variants in the audit, one in the matrix) | the key exists from git 2.34: there is nothing to run | `Vector.Since`: `Arm` skips with the reason, and `TestAVectorAbsentFromThisGitIsProvenInert` shows the raw command runs nothing |
| the sentinel of `gpg.program` with `for-each-ref %(signature)` | the atom exists from git 2.42 | the matrix row carries `since`: it shows the raw command runs nothing, then skips |
| `worktree list -z` (`TestGitReadsNoValueAfterAFlag`, and `ReadWorktrees` in `gitread`) | the option exists from git 2.36 | dated in `rules.go`; `ErrUnsupportedByGit`; the view greys the list ("A function that a git older than its form cannot do") |
| `ls-tree --object-only`, `cat-file -Z` | 2.36 and 2.42, and no caller | removed |
| `diff --exit-code`, `diff --quiet` (the probe) | a probe artefact: git 2.32.7 reports an unknown option that follows them and ends with the status of the diff (0), where later gits end with a usage error. The executor never sends an unknown option, its lists are closed | `exitStatusIsTheDiff`: the probe reads the message and not the status for these two |
| `TestATokenIsNotSentOverAForgedResolution` | `http.curloptResolve` exists from git 2.37, so the forged resolution cannot be written; the witness's own control shows it | skips with `absent before git 2.37` after the control |
| `TestAnErrorOfAReadNamesNothingOfTheRepository`, the `commits` read | git 2.32.7 skips a branch whose object is missing, with a warning, and lists the others (git 2.47 refuses to list anything) | the read is git's; the page of the readable commits is checked on a git before 2.33 (limit below) |
| `TestReadRefsOfAHundredThousandBranches` | 100,000 references do not fit the 30 s of the `Read` profile on 2.32.7 (git 2.47: about 1 s) | the test uses 20,000 there; the limit is below |

The `ls-remote` rows and the credential tests pass once libcurl is there. The native Windows failure of `internal/gitaudit` `TestIncludes` seen in the first runs was a test defect (a hand-written `C:\U...` path in a git config file, whose `\` opens an escape), fixed by #645, not a defect of the repository-top check; the Windows job is green for `gitexec` and `gitaudit`.

The two matrix rows that read the signature status of a commit (`%G?`, with `gpg.program` and `gpg.ssh.program`) had
**never run**, on any git: the `%` and `?` of their names ended in the name of the temporary directory, which the
sentinel refuses (a character a shell reads differently), so they skipped everywhere. They are renamed and run, and the
neutralisation they claim holds. The job now ends with no failure and 16 skips, which the log names: the gpg.ssh.program
vector (5), `%(signature)`, `-z`, the forged resolution, the two worktree reads, the partial clone (no
`GIT_NO_LAZY_FETCH` before 2.44, the read refuses) and the helper process of the tests.

One of them is a **finding on macOS, not explained**: `read/gpg.ssh.program/signature status format` (`log -1 --format=%G?`
of a commit that carries an SSH signature, under `gpg.format=ssh`) ended once with git killed by a signal (`exit -1`,
nothing on the standard error) on the `macos-latest` runner. It never ran before its name was fixed, and it passed on the
next three runs of that job (the push, and two reruns of the same commit) and on Linux. `ExitError.Signal` now says which
signal ended a command (the failure of the matrix prints it), so the next occurrence names it. The hypothesis of the
security review is SIGPIPE: the neutralised program (`false`) leaves without reading the signature that git writes to its
standard input, and a pipe buffer hides the race on Linux; it is **not confirmed** (no occurrence since the message was
added), so nothing tolerates it yet. It would not concern the reads of the view, which never ask for a signature, and it
blocks the ungreying of the writes on macOS (D211) only as an unexplained intermittent failure. The other failures of the
macOS and Windows jobs (`TestReadStatusKeepsEveryNameExact`, `TestReadCommitsIsNotMisledByNamesOfTheRepository`,
`TestNoReadChangesAnythingUnderTheGitDirectory`) are the ones `main` already had before this change.

Limits found there, written down and not fixed:

- **A history read on git 2.32.7 can be shorter, silently.** With a branch whose object is missing, `git log --branches`
  skips it with a warning on the standard error and lists the others, so `ReadCommits` returns a page without the
  commits only that branch held and says nothing; git 2.47 refuses the whole listing, which the read makes an
  `ErrUnreadableRepository` ("Reading", "Limits"). The warning is in `Result.Stderr`, which `gitread` does not keep. Measured
  on one version; the release between 2.32 and 2.47 that changed it is not known.
- **A hundred thousand references time out on 2.32.7.** The cap of `MaxRefs` bounds what is kept, not what is read, and
  on this git the read of that many does not end in 30 s (`gitread.ErrTimeout`, which the view says). The cause is not
  established (`%(worktreepath)` is the suspect: it is the one atom of the format that asks for the worktrees); a
  repository with a few thousand references is not concerned.
- Only 2.32 and the git of the day are ever run. A form dated 2.36 rests on the release notes.

### Debt

The actions are pinned by tag (`@v5`, `@v4`), as in `ci.yml`, not by commit SHA, `jdx/mise-action` included; moving
both files to SHAs is one change to make for both together.

## Reading

`internal/gitread` (DEVDESK-907, GG-8) is what the git view reads from a repository, as plain values with no input
or output of their own besides git's: a view calls it from a `Cmd` and keeps the result in `Update` (Rule 110).
Every read is a few `gitexec.Run` of the `Read` profile (two at most for one fact, started together, see "Commands in parallel and the bound"; the state's check is `gitexec.Inspect`) and nothing else starts git: no hook, filter,
diff driver, `core.fsmonitor`, pager, credential helper or signing program of the repository runs, no index lock
is taken and nothing is fetched. It imports `gitexec`, `gitgraph` (for `CommitPage.GraphCommits`) and `gitversion`,
and no view and no `os/exec` (`TestThePackageStartsGitOnlyThroughTheReadProfile` reads its source: the allowed
imports, no profile but `Read`, none of `--all`, `--ext-diff`, `--textconv`, `--color`, `--output`,
`--recurse-submodules`; it adds no exception to `TestGitExecGuard*`). The audit of the local configuration is **not**
asked for a read (D209, D210: it gates the writes); the sweep below is what shows a read starts nothing.

| Call | Starts | Result |
|---|---|---|
| `ReadHead` | `symbolic-ref --quiet HEAD`, `rev-parse --verify --quiet HEAD^{commit}` (exit 1 is "detached" and "unborn") | `HeadInfo{Branch, Full, Detached, Unborn, Commit}` |
| `ReadState` | `gitexec.Inspect` (ONE `rev-parse` that checks the repository and answers `--is-bare-repository --is-shallow-repository --absolute-git-dir --git-common-dir`), `config --get-regexp -z` over `extensions.partialclone` and `remote.*.promisor` | `RepoState{Bare, Shallow, Linked, Partial, CommonDir}` (a linked worktree is a git directory that is not the common one; `CommonDir` is that common directory as an absolute clean path, from the same `rev-parse`, no process added, empty when git did not say it: GG-35, `TestReadStateSaysTheCommonDirectoryAsAnAbsolutePath`) |
| `ReadCommits` | `log --topo-order -z --branches --remotes --tags --ignore-missing HEAD` with a fixed format (ONE command: HEAD is named in it and left out by git when it does not resolve) | `CommitPage{Commits, Next, More, Capped, Truncated}` |
| `ReadStatus` | `status --porcelain=v2 -z --branch --renames --untracked-files=<mode>` | `Status{Branch, Files, Total, Truncated, Skipped}` |
| `ReadRefs` | ONE `for-each-ref` over `refs/heads/`, `refs/remotes/`, `refs/tags/` (one a kind, and a count of a kind that passes its cap, only when a kind passes it or the output is cut) | `RefList{Branches, Remotes, Tags, Total*, TotalExact}`, `ByCommit()` |
| `ReadStashes` | `stash list -z` | `StashList{Entries, Truncated}` |
| `ReadUnreachable` | `stash list -z`, `for-each-ref` over the three namespaces (the symbolic references only), `rev-list --count --max-count=<cap+1> --not --branches --tags --remotes --not <commit> ^<stash>...`, and `log --max-count=1 --format=%s -z <commit>` only when something is left (see "The commits a detached HEAD would leave behind") | `Unreachable{Count, Capped, Subject}` |
| `ReadWorktrees` | `worktree list --porcelain -z` | `WorktreeList{Entries, Truncated}` |
| `ReadDiff` | `diff -p` (work tree, or `--cached`), or `show -p -m --first-parent --format=` (a commit) | `Diff{Text, Lines, Truncated}` |
| `ReadCommitFiles` | `log --max-count=1 --format= --diff-merges=first-parent --name-status -z -M --find-copies --root <commit>` (ONE command; see "The files of a commit") | `CommitFiles{Files, Total, Truncated}`, `Hidden()` |

### Formats

Every format is explicit and machine-made, so neither the user's configuration nor the repository's changes what a
read says (`TestEveryReadUsesAStableFormat`, `TestReadStatusIgnoresTheStatusSettings`): `status.*`, `log.*`,
`format.*`, `color.*` and `diff.renames` have no effect. `LC_ALL=C` and `GIT_LITERAL_PATHSPECS=1` come from the
executor. A record is fields separated by NUL and ended by NUL where the command can (`log -z`, `status -z`,
`stash list -z`, `worktree list -z`, `for-each-ref` with `%00`), because a field cannot hold a NUL (git prints C
strings) and so the **count of fields is the structure**, whatever a subject, a name or a path holds: a line feed in
a file name, a commit subject with a separator in it or a branch called `-p` cannot move a field.

- **Commits:** `%H %P %an %at %s`, the author cut by git at 128 columns and the subject at 512 (`%<(n,trunc)`:
  a subject of five megabytes costs a kilobyte, and the padding is taken off). The list is never `--all` (that adds
  `refs/pull/`, `refs/notes/`, `refs/stash` and what other tools keep) and never `%D`: the labels of a commit are
  `RefList.ByCommit()`, from `for-each-ref`. HEAD is always named as the revision, with `--ignore-missing`, which makes git leave out a revision that does not resolve (an
  unborn branch, an empty repository) instead of refusing the command: it was a `rev-parse` first, and the answer is the same list on every shape
  (`TestReadCommitsOfAHeadThatDoesNotResolveIsWhatItWas` runs the former two commands on the shapes of repository and compares the hashes, and the cursor
  of a second page keeps reading the commit before it). `--ignore-missing` is in the `log` rule for that and nothing else, and HEAD is the only revision.
- **Status:** the untracked mode is spelled out (`normal` folds a directory into one entry, `all` lists every file,
  `no`), `--renames` too. The submodule is compared by the commit it points at (`--ignore-submodules=dirty` is the
  executor's): `Submodule.ModifiedContent` and `Untracked` stay false.
- **References:** `%(refname) %(objectname) %(objecttype) %(*objectname) %(*objecttype) %(upstream)
  %(upstream:track) %(HEAD) %(symref) %(worktreepath)`; ahead and behind come from `%(upstream:track)`, and the
  commit of an annotated tag from `%(*objectname)` (a tag of a tree, a blob or another tag has `Commit` empty).
  `ReadRefs` is ONE command over the three namespaces sorted by name, the kind of a reference read from the namespace its name starts with
  (`heads` sorts before `remotes` before `tags`, so each kind is in the order its own command gave); it asks for `3 x MaxPerKind + 1` records, and when the list
  reaches that, when a kind holds more than it keeps, or when the output was cut by the cap, each kind is read again with a command of its own and the count follows,
  which is the answer of one command a kind (`TestReadRefsOfOneCommandIsTheListOfOneCommandPerKind`).
- **Diff:** `-p --no-color --no-renames [-U<n>]` (`-U1000000` for `WholeFile`, see "Diffs"), the path in `Paths` (a file name), the commit as a full hash
  (`ErrInvalidRequest` for anything else, so a name is never a revision here). `From` is the old name of a rename
  (it needs a `Path`): both are paths, and since the diff has no rename detection a renamed file reads as the removal of
  the old name and the addition of the new one. The executor adds
  `--no-ext-diff --no-textconv`, so the text is the diff of the raw content (the viewer says so). An untracked
  file has no diff.

### Errors

What is guaranteed, exactly: the **text** of an error of `gitread` (`Error()`, `%v`, `%s`, `%+v`) is a fixed sentence,
the name of the read and a class (`gitread: commits: the repository could not be read`), and holds no word of git's.
A failure of git is a `*ReadError{Op}`; `errors.Is` finds its class (`ErrUnreadableRepository`, `context.Canceled`,
`context.DeadlineExceeded`, `gitexec.ErrWrongRepository`) and `errors.As` never reaches the `*gitexec.ExitError`, whose
`Detail` is the last line of git's standard error (`fatal: bad object <name of a branch>`, `missing object ... for
refs/tags/<name>`). That line is in `ReadError.LogText()`, which is the only place it is, and the view writes it to its
log after making it drawable (it holds names of the repository and may hold control characters) and puts the first line of it, drawable and cut, in the
footer after a fixed phrase (GG-14: `Cannot read this repository — <line>`). The errors of the
package itself (`ErrStaleCursor`, `ErrInvalidCursor`, `ErrUnexpectedOutput`, `ErrRecordTooLarge`, `ErrWouldFetch`,
`ErrInvalidRequest`) are fixed already and pass as they are. `ErrUnreadableRepository` is the class of every failure of git
that has no class of its own, so it says nothing finer than "the repository could not be read": the view says `Cannot read this
repository — ` and the first line of `LogText()`, made drawable and cut ("The view").

### Pages and cursors

`PageSize` is 500 and `MaxCommits` 5 000 (provisional: the budget of the measured layout). A page reads one commit
more than it returns, to know whether the history goes on. `Cursor{Skip, Last}` says where the next page starts
and which commit is just before it; a page after the first reads that commit too and compares it with `Last`,
and a history that moved (a new commit on a branch, a reset, a fetch) is `ErrStaleCursor`: the view reads the first
page again (see "Pages and the next read"). There is no cursor that survives a moving history, and one that said it did would repeat or skip commits;
this one costs one commit more per page. `Capped` says the history goes on past `MaxCommits` (no cursor is offered,
the list says "History truncated: use a terminal for older commits"); a request never raises either number. `CommitPage.GraphCommits()` gives the page to
`gitgraph.Layout`, which the view calls with the `LaneState` of the page before: pages end to end give the rows one
call on the whole list gives (`TestReadCommitsPagesAreOneHistory`, compared row by row). A shallow clone's boundary
commit has no parent in the list; the page does not mark it (see the limits).

### Bounds

| Read | Caps | When reached |
|---|---|---|
| Commits | 4 MiB of output a page; a record that alone is larger is `ErrRecordTooLarge` | `Truncated`: the page is the whole records read, `More` is true and `Next` continues after them |
| Status | `MaxFiles` 5 000 kept, 8 MiB of output | `Total` counts every entry read, `Hidden()` is "and n more", `Truncated` says `Total` is a lower bound |
| References | `MaxRefs` 5 000 a kind, 8 MiB | the totals are counted by a second command (two bytes a reference, 4 MiB), exact up to two million; `TotalExact` says so |
| Stashes, worktrees | 500 each, 1 MiB | `Truncated` |
| Files of a commit | `MaxCommitFiles` 5 000 kept, 8 MiB of output | `Total` counts every record read, `Hidden()` is "n not shown", `Truncated` says `Total` is a lower bound |
| Diff | 1 MiB and 20 000 lines | the text is cut at the last whole line (a single line longer than the cap is cut at a character, never inside one), `Truncated`, `Lines` counts the text kept |

A record the output was cut in the middle of is **dropped, never parsed** (a path cut in the middle would be a real
path of another file), and a record that is not in the shape asked for, on an output that was not cut, is
`ErrUnexpectedOutput` with nothing returned. The caps are variables only so that a test lowers one instead of filling
it (`maxLogOutput`, `maxStatusOutput`, ...); the parsers are fuzzed (`FuzzParseLog`, `FuzzParseStatus`,
`FuzzParseRefs`, `FuzzParseWorktrees`, `FuzzParseStashes`, `FuzzBoundDiff`).

### Commands in parallel and the bound

(DEVDESK-1000, GG-37.) A read that needs several commands starts them together: `ReadState` (the `gitexec.Inspect` and the `config --get-regexp`
of the partial clone), `ReadHead` (`symbolic-ref` and `rev-parse --verify`) and, past the caps, `ReadRefs` (one `for-each-ref` a kind) each wait for all their
commands (`together`, which returns only when every function has: no goroutine outlives the read) and then judge the results in the order the
commands used to run in, so the error a caller gets is the same. `ReadCommits` is one `log` since GG-38d (it was two in a row, the second built from the answer of
the first), and `ReadRefs` is one `for-each-ref` unless a kind is over its cap or the output was cut (then the one command, and after it one a kind). Nothing is cancelled when a sibling fails: `symbolic-ref` exits 1 for a detached HEAD, which is an answer.

**The bound.** At most `MaxInFlight` = 4 `gitexec.Run` are in flight at any time, for every read of the package at once (`internal/gitread/limit.go`,
a `limiter`: a count of slots held and a queue per class, a slot taken before the command and given back after it). A `Run` starts its processes one after another (the check of the
repository, the reading of its configuration unless the form cannot start a filter driver, then the command: 3 processes, or 2 for a form of `noFilterForms`; an `Inspect` is the check alone and is a command of the bound like a `Run`, one process,
as `Result.Processes` says and `TestARunOfTheReadProfileStartsThreeProcessesOneAfterAnother` and `TestAReadFormWithoutAListingStartsTwoProcesses` pin in `internal/gitexec`), so **at most 4 git processes run at once**. The slot is held for the whole `Run` and never while waiting for another read, so two
reads can never wait for each other; the wait for a slot ends with the context of the read (`TestACancelledReadKeepsNoSlotAndNoGoroutine`), and a context that
already ended starts nothing. `gitexec` is not changed: the bound is gitread's, in front of `gitexec.Run`.

**Who gets a slot first.** When more commands ask than there are slots, the queue has two classes. The commands of the reads that gate the opening, `ReadState`,
`ReadHead` and `ReadStatus` (what the repository is, where HEAD is, and the status that starts from the first), are served before the others (the commits, the
references, the stashes, the work trees): a slot that is given back goes to the oldest waiting command of the gating class, and to the oldest of the others only when none of the
gating class waits. Inside a class the order is the order of asking. The class is set by the read itself on the context it passes down (`gatingReads`), so the view, the
timing tool and a test get it with no setting of their own; a command already holding a slot is never taken from. The gating reads are three reads of at most five commands in all, so
the others wait for them and never starve: once none of them waits, the others run. Without it the status, which can start only after the state has answered, queued behind every read
of the opening. The queue is deterministic and tested without a clock: `enter` takes a ticket without blocking, so a test asks in a
known order and reads who holds the slot after each release (`internal/gitread/limiter_test.go`); a wait that ends with its context leaves the queue and holds nothing.

**What the tests see.** `Observe(f)` reports the start and the end of each command (`Event{ID, Sub, Done, Elapsed, Failed}`: a subcommand word the code wrote,
never a path, a name or a value) and `Depth(events)` is the longest chain of commands where each started after the one before it ended: a count of order, not
a clock. `SwapForTest(Seams{Latency, Limit})` (panics outside a test binary) gives each command a delay inside its slot and replaces the bound; with it the
tests prove that the two commands of `ReadState` and of `ReadHead` overlap, and the three of `ReadRefs` when a kind is over its cap (`readEachKind`) (`TestTheCommandsOfOneReadStartTogether`), that exactly
4 and never 5 run when many reads ask (`TestNoMoreThanMaxInFlightRunAtOnce`), and that with one slot they run one after another. `Limit()` is the bound in force.
`SetLimitForMeasurement(n)` replaces it for the commands that start after the call and returns the function that puts it back: it is for `gitread-timing -inflight`, which compares bounds
on a machine, and it is no setting of DevDesk (nothing reads it from the configuration or the environment, and `TestOnlyTheTimingToolSetsTheLimit` fails on any other caller).

### The files of a commit

`ReadCommitFiles(ctx, repo, CommitFilesRequest{Commit, MaxFiles, LazyFetchRisk})` (GG-41) is ONE `gitexec.Run` of `log` in the `Read` profile:
`log --max-count=1 --format= --diff-merges=first-parent --name-status -z -M --find-copies --root <commit>`, the revision closed with `--` by the executor like every `log`. **The form was chosen on a real
merge, a root commit and an empty one** (`TestReadCommitFilesOfAMergeIsAgainstItsFirstParent`, `...OfARootCommitAndAnEmptyOne`, `...IgnoresTheConfigurationOfLog`):

- `diff-tree` was not added for the files of a commit. It would be a new subcommand of the closed rules (and a new row of `noFilterForms` to prove), and it shows a merge as nothing without `-m` and a root as nothing without `--root`. `log` is already a form of the table, is
  proven in `noFilterForms`, and costs no listing of the configuration: 2 processes, not 3. It was added later for the paths two commits differ on (a switch, GG-26b, D229), where there is no merge or root to show.
- **First parent of a merge**: `--diff-merges=first-parent`, spelled out so `log.diffMerges` of the repository or the user cannot change it (the explicit option exists from git 2.31, under the minimum 2.32); the same comparison as `ReadDiff`'s `show -m --first-parent`, so the list and
  the diff of the whole commit say the same files. An octopus merge is compared with its first parent too. `--root` shows a root commit against nothing whatever `log.showRoot` says (a repository that sets it to `false` lists nothing without it: the test proves it). Three options were added to
  the `log` rule and nothing else: `--root`, `--find-copies` (never the short `-C`, which stays refused with the other short forms) and `--diff-merges=first-parent` (the one value, a valued option spelled glued).
- **Statuses**: `A`, `M`, `D`, `T`, and `R` and `C` with a score (`R088`) and two paths. `-M` and `--find-copies` are explicit so `diff.renames` changes nothing; a copy is found only from a file the commit also modified (no `--find-copies-harder`). **The detection is quadratic and the repository chooses its limit**: `diff.renameLimit` is a setting of the repository and the user (default 1000), and
  raised to its maximum a commit of a few thousand near-identical files took as long as the 30 s timeout of the profile (measured with this exact command: 990 modified and 990 added files took 3 s at the default, against 9 ms with `-M` alone), so the `Read` profile sets `diff.renameLimit=400`
  in the command scope (`profileConfig`, which beats the repository's and the user's files; `-l<n>` is not used, it is not in the closed list): past 400 files on each side git skips the inexact detection, an exact rename or copy is still found by hash, and the other files are listed as added
  and deleted (160 000 pairs at most, a fraction of a second). The status, which asks for renames too, falls back the same way, and no other profile sets it
  (`TestTheReadProfileBoundsTheRenameDetectionWhateverTheRepositorySays`, `TestReadCommitFilesIsBoundedWhateverTheRenameLimitOfTheRepositoryIs`: 3000 modified and 3000 added files with the limit raised to 32767 in the repository are listed as 3000 additions).
  **What the detection reads**: not only the two trees. To measure how alike two files are, git reads attributes and may read the content of a file of the work tree that is clean (matches the index) instead of its blob; it never does for a file that a filter or a
  line-ending conversion would touch, no program starts, and the output holds names and statuses only, so nothing of a file's content leaves git. The matrix of `noFilterForms` runs on a work tree where every file is routed through a driver, and the 27 vectors of the sweep stay silent. Renames and copies read blobs, so the same `LazyFetchRisk` refusal as a diff applies (`ErrWouldFetch`, nothing started); on a git with `GIT_NO_LAZY_FETCH` a missing blob fails the read instead of downloading it.
- **No line counts.** `--numstat` is mutually exclusive with `--name-status` in git (the last output format wins), so the counts would need `--raw --numstat -z`, whose second listing joins the first by position, **and git would read every blob of the commit to produce them** (and the attributes, to tell a
  binary file): for a commit of thousands of files that is the difference between a list in milliseconds and a read that reaches the 30 s timeout, so the list would fail where it is most needed. They are left out, and the user page and the help say so; a diff has them.
- **Shape**: `-z` NUL-separated records, the field count the structure (a status token, then one path, or two after `R` or `C`); `parseCommitFiles` (`FuzzParseCommitFiles`) accepts nothing else: a status letter outside `AMDTRC`, a score on a status that has none, a score above 100 or signed, an empty path, a path where a status
  is expected, a missing terminator on an output that was not cut are `ErrUnexpectedOutput` with nothing returned. An output cut at `maxCommitFilesOutput` (8 MiB, about a hundred thousand names) drops the record it cut and says `Truncated`; `Total` is then a lower bound, and `MaxCommitFiles` (5 000) bounds what is kept.
  Names are **kept raw** (the view draws them with `Printable`) and `Commit` must be a full hash (`isHash`: a name, an option or a revision expression is `ErrInvalidRequest` before anything starts).
- **Nothing of the repository runs.** `TestNoReadStartsAProgramOfTheRepository` (the 27 vectors, also through an include, a submodule, a worktree, a shallow clone, a locked index) and `TestNoReadChangesAnythingUnderTheGitDirectory` run it; `TestAReadOfAPartialCloneDownloadsNothing` runs it on a partial clone; the matrix `TestTheFormsWithoutAListingCannotStartAFilter` (`gitexec`)
  also runs this exact `Spec` (`noFilterExtras`) against every filter kind and place, because the proof of the `log` row used other options. The static guards need no exception: `log` is a form of the `Read` profile.

### The paths a switch could write, and the tip of a branch

Two reads belong to the switch of the view (GG-26a, "Switching a branch"), both of the `Read` profile and both asked from a Cmd, never when the view opens. `ReadPathsChangedBetween(ctx, repo, from, to)` lists the paths that differ between two commits, given as full hashes (`ErrInvalidRequest` for anything else): `diff-tree -r -z --raw --no-renames <from> <to>` (a form that compares two trees and has no mode that reads a work tree or the index, which is why it can be in `noFilterForms` and `diff` cannot: the read of the paths costs 2 processes instead of 3, GG-26b, D229; it is given `--ignore-submodules=dirty` like the other diff forms, so no `submodule.<name>.ignore`, `.gitmodules` or `diff.ignoreSubmodules` can drop the line of a gitlink, `TestASubmoduleIsListedWhateverTheConfigurationIgnores`, and which paths are added or removed is read from the modes of the two trees and no key of the configuration, `TestTheAddedAndRemovedPathsDoNotDependOnTheConfiguration`), or `ls-tree -r -z --name-only --full-tree <to>` for an empty `from` (an unborn branch). Tree to tree, so no file of the work tree is read and no content compared (`TestTheChangedPathsAreReadWithTheReadProfile`); the raw form prints the mode of both sides, which is how `ChangedSet.Gitlinks` says a path was a submodule in the first commit and is not in the second and `ChangedSet.Added` and `Removed` say a path is new or gone (`TestThePathsAreToldAddedRemovedOrChanged`; from an unborn first commit every path is added) (`TestASubmoduleTheTargetReplacesIsSaid`: a file, a directory of files, a link, nothing; a submodule that stays one at another commit is not listed); `--no-renames` is what makes a rename list its old path too (`TestARenameListsTheOldPathAndTheNew`); the output is NUL-separated and kept raw (`TestAHostilePathAndAFileCalledHEADAreRead`: an escape sequence, a leading dash, a file called `HEAD`), capped at 8 MiB (`maxChangedOutput`) with the half record the cap cut dropped and `Truncated` said (`TestACutOutputIsSaidAndNeverReadAsAShorterPath`). Three more reads of the same kind (GG-26b, `switchfiles.go`, all of the `Read` profile, no file of the work tree opened and no program started): `ReadIgnoredFiles(ctx, repo, under)` is `ls-files -z --others --ignored --exclude-standard`, with `--directory` (a directory whose files are all ignored is one entry with a trailing slash, so a `node_modules` is one record) when `under` is empty, and narrowed to the directories given as literal pathspecs (at most `MaxIgnoredUnder` = 64, no collapse) when not, capped at 8 MiB with `Truncated` said (`TestTheIgnoredFilesAreListedAndADirectoryIsCollapsed`, `TestTheIgnoredFilesOfAHostileNameAreRead`, `TestACutListOfIgnoredFilesIsSaidAndNeverReadAsAShorterPath`); `ReadFilterDrivers` is one `config --get-regexp -z '^filter\..+\.(smudge|process)$'` and gives the names of the drivers a checkout runs a program for (the clean program runs when a file is staged and is no concern of a checkout; an empty value gives git nothing to run; `filter.<name>.required` with no program does not make a checkout fail, measured, so it is not asked), a cut output being an error (a driver not in the list could be the one that runs); `ReadTargetFilters(ctx, repo, commit, paths)` is `check-attr -z --stdin --source=<commit> --end-of-options filter` with the paths on the standard input, which reads the `filter` attribute of every path as the commit's own attribute files say it, macros resolved by git (`TestTheFiltersOfATargetAreReadFromItsOwnAttributes`: `[attr]` macros, a nested file, `-filter`, the work tree's attributes left out), and needs **git 2.40** (`--source@2.40` in the rule: on an older git the executor refuses it before anything starts and `NeedsNewerGit` says so). `ReadWorktreeFilters(ctx, repo, paths)` is the same command with no `--source`, so it reads the attributes as git reads them when it writes a file: the `.gitattributes` files of the work tree, tracked or not and ignored or not, then the index's, on every git from the minimum (`TestTheFiltersOfTheWorkTreeAreReadOnEveryGit`, which runs in the minimum job). `ReadIndexFilters` is the same with `--cached`: the attribute files that are staged, whatever the work tree holds in their place (`TestTheFiltersOfTheIndexAreReadWhateverTheWorkTreeHolds`). `ReadUntrackedAmong(ctx, repo, paths)` is `ls-files -z --others -- <paths>` with no ignore option, at most `MaxUntrackedAmong` = 256 literal pathspecs: which of them are files of the work tree the index does not track, ignored or not (`TestTheFilesTheIndexDoesNotTrackAreFoundAmongSomePaths`). The values `unspecified`, `unset` and `set` name no driver. `ReadLFSFilterDeclared`, the one of the 26a, is gone: `ReadFilterDrivers` says the same for `lfs` and for every other driver. `ReadBranchTip(ctx, repo, branch)` is `rev-parse --verify --quiet refs/heads/<b>^{commit}`: a branch that is gone is a fact (`found` false) and not an error, and the name must be one `gitexec.ValidBranchRef` accepts. Both are in the sweep of `TestNoReadStartsAProgramOfTheRepository` (the 27 vectors) and in the argv checks of `TestEveryReadUsesAStableFormat`; `ls-tree` is in the forms that read no listing, `diff` is not.

### The commits a detached HEAD would leave behind (GG-27, DEVDESK-929)

`ReadUnreachable(ctx, repo, commit)` (`internal/gitread/unreachable.go`) counts the commits reachable from `commit`, a full hash (`ErrInvalidRequest` for anything else), that no local branch, tag, remote branch or stash carries, so that only the reflog could find them again. It is asked from a Cmd, for the commit HEAD is on, by the switch of a detached HEAD (GG-27, "Switching a branch"), never when the view opens.

**The measured trap: `--all` cannot be the question.** `rev-list --count HEAD --not --all` answers 0 on every repository, because `--all` includes `HEAD` and the `HEAD` of every work tree, so the commit asked about is always excluded by itself. The form kept is `rev-list --count --max-count=<cap+1> --not --branches --tags --remotes --not <commit> ^<stash>...`: the namespaces sit between the two `--not` toggles, so what they reach is excluded, and the commit and the negated stash commits come after the second toggle and are counted. `--not` is the one option GG-27 added to the `rev-list` rule of `Read` (`internal/gitexec/rules.go`): a flag with no value, and `--all` stays out of the closed list (`TestReadUnreachableAsksGitTheRightQuestionAndNeverForAll`).

- **The stashes are read again, fresh, by this read** (`doStashes`, `stash list -z`): a stash entry keeps the commits it was made on, and the list a view shows may be older than the press. A list of stashes that was cut (`Truncated`) proves nothing either way and fails the read (`ErrUnexpectedOutput`).
- **A cap, `MaxUnreachable` = 1000**: the command stops at 1001 (`--max-count`), `Count` is then 1000 and `Capped` true, a lower bound that the sentence says as `More than 1000 commits`. `unreachableCap` is the variable a test lowers (`TestReadUnreachableStopsAtTheCap`). The count is parsed by `parseCount`: one decimal number and its line feed, no sign, no leading zero, nothing else, nothing past cap + 1 (`FuzzParseCount`).
- **The subject** of the commit asked about is read (`log --max-count=1 --format=%s -z`) only when `Count` is above 0, kept raw (`TestReadUnreachableKeepsAHostileSubjectRaw`: the view makes it drawable and masks credentials) and is the first line only.
- **Processes: 6, or 8 with the subject** (`stash list` 2, `for-each-ref` 2, `rev-list` 2, `log` 2; the four forms are in `noFilterForms`, so none lists the configuration): `TestReadUnreachableCostsFourCommandsAndEightProcessesAtMost`. The opening of the view is unchanged (8 commands, 16 processes).
- **A symbolic reference that leads out of the namespaces is an error** (the symbolic-reference read, `checkSymrefs`). Git follows a symbolic reference while it walks `--branches`, `--tags` or `--remotes`: a loose `ref: HEAD` in `.git/refs/remotes/o/x` or `.git/refs/heads/y` (also a chain that ends there, `ORIG_HEAD`, `refs/worktree/*`, `refs/stash`, `worktrees/<w>/HEAD`) makes the commits made later on a detached HEAD "carried", so the plain `rev-list` answers 0 and a switch from a clean tree would leave them in the reflog alone, with no question (measured on git 2.47.3, `TestReadUnreachableNeverAnswersZeroWhenASymbolicReferenceLeadsOutOfTheNamespaces`, each case with the plain `rev-list` as the control that answers 0). So, before the `rev-list`, ONE `for-each-ref` over `refs/heads/ refs/tags/ refs/remotes/` with `--format=%(if)%(symref)%(then)%(refname) %(symref)%(end)` (a space and not a NUL between the two: git 2.32.7 cuts the text of a `%(then)` at a `%00`, so every clone with an `origin/HEAD` failed the read there, DEVDESK-1057; a reference name holds no space, so a record with other than exactly one space is refused) lists the symbolic references only (a plain reference is an empty line, so a repository with 100 000 branches is 100 000 bytes; the output is bounded at 4 MiB and a cut output fails the read); `parseSymrefs` reads it by structure (a name and a target, each ended by a NUL, nothing else) and `symrefTargetIsAllowed` accepts a target only when it is a full name under one of the three namespaces with no empty, `.` or `..` component. `origin/HEAD -> origin/main`, which a clone makes, is accepted and the question stays what it was (`TestReadUnreachableAcceptsASymbolicReferenceToAnotherReference`); anything else is `ErrUnexpectedOutput` with nothing returned, so the view asks the generic question (`TestASymbolicReferenceToHeadMakesTheQuestionGenericNeverNone`). No option was added to the executor: `for-each-ref` with `--format` is the form `ReadRefs` already uses. A link git cannot resolve (`ref: main-worktree/HEAD` from a reference of a linked work tree, a name with `..`) is not listed by `for-each-ref` and is not followed by the walk either, which the tests check against the control. Cost: one more command, two more processes, and the read is run before the `rev-list` and not alongside it.
- **Fail closed.** Every failure is an error with no number: a count git could not give is never a 0, which would read as "nothing to lose". The error is the usual fixed `*ReadError`, or `ErrUnexpectedOutput` for an answer that is not in the shape asked (`TestReadUnreachableFailsClosed`).
- **It over-counts, never under-counts, on purpose.** A reference git cannot read (a broken one) makes the read fail or leaves its commits counted. Notes, `refs/replace/`, bisect references and the detached `HEAD` of another work tree are **not** references here, so a commit only they reach is counted as left behind. A question that warns for nothing costs a keypress; one that stays silent loses commits.
- **Known limit: replacement objects and grafts are not neutralized.** `rev-list` and the `log` of the subject honor `refs/replace/*` (and a grafts file) like any git command, and the `Read` profile does not turn that off (`GIT_NO_REPLACE_OBJECTS` or `--no-replace-objects` would change every read of the view, which is out of this story). A replacement that rewrites the parents of a commit between the asked commit and the history a branch carries can therefore change which commits the walk reaches, and a replacement of the asked commit itself changes the subject the question prints: the count can be lower than the truth. A repository received from another person carries its `refs/replace/` along when it is cloned with `--mirror`, so this is a way a hostile repository can make the count lower than the truth. Open point: decide whether the `Read` profile should always pass `--no-replace-objects` (every read would then show the real history, at the price of ignoring a replacement the user made on purpose) or whether this one read should (a new option in the `rev-list` and `log` rules, with its test); see the report of the story.

The tests are real repositories of `gitrepo` (`unreachable_test.go`): commits no reference carries, a commit a branch holds, the branch that carried them deleted, a stash, a linked work tree (`TestReadUnreachableInALinkedWorkTree`). The sentinel sweeps (`TestNoReadStartsAProgramOfTheRepository` and its siblings), `TestNoReadChangesAnythingUnderTheGitDirectory`, `TestAReadOfAPartialCloneDownloadsNothing` and the argv test read an ORPHAN commit too (`leaveOrphan` in `support_test.go`: a child of HEAD made with `commit-tree`, referenced by nothing), so that the `log --max-count=1 --format=%s -z` of the subject, which runs only when a commit is on no reference, is started by every vector. Not run: git 2.32 for this read, Windows and macOS.

### Hostile data

A commit subject, an author name, a file name, a branch or a tag name, a stash message and the text of a diff are
whatever the author of the repository wrote: escape sequences, bidirectional controls, bytes that are not UTF-8,
very long lines, names that read as options or pathspecs. **The values are kept as git printed them**, because an
action needs the exact name (a path to stage, a branch to switch to), and **the view makes them drawable where it
draws them** (`components.Printable`, a cut at the width of a column; a diff goes through `viewer.Visible`, see
"Diffs" under "The view"). Nothing in `gitread` is fit for a terminal. A hash is validated (`isHash`: 40 or 64 lower-case
hexadecimal digits) before it reaches a `gitgraph.Commit`, a cursor or a diff request. A value of the repository goes to
git as a revision or a path only (`TestNamesOfTheRepositoryNeverReachTheOptionsOfARead`); `-p`, `--output=x`, `*`,
`:(top)x` and a file called `HEAD` act literally and write nothing (`TestReadCommitsIsNotMisledByNamesOfTheRepository`,
`TestReadDiffPathsAreFileNames`, `TestReadRefsKeepsTheNamesOfTheRepository`, `TestReadStatusKeepsEveryNameExact`).

### What a read runs, and does not

`TestNoReadStartsAProgramOfTheRepository` is the sweep: for each of the 27 vectors of the harness (and, for the keys
that name a program, also written into an included file and a conditional include), a repository armed with a
sentinel, the **raw** command that starts it as the control (the sentinel must run), then every read and the diff
of the work tree, the index and a commit, which must all succeed, and the sentinel must stay silent. It is repeated on
the submodule's own filters and monitor (`TestNoReadStartsAProgramOfASubmodule`) and on a detached head, a linked
worktree, a shallow clone, a locked index and an LFS repository. Mutations checked while writing: a status started
directly instead of through `gitexec` fails the sweep and the source guard; dropping `--no-color`, `--first-parent`,
`--renames`, `GIT_OPTIONAL_LOCKS` or the closing `--` each fails a named test.

**Which reads list the configuration (GG-38c, D217).** `ReadStatus` (`status`) and `ReadDiff` (`diff` of the work tree and of the index, and
`show` of a commit, which stays outside the table as a precaution) run with the filter drivers of the configuration emptied, so they pay for the
listing that finds them. Every other read (`ReadState`'s `Inspect` (a `rev-parse`) and `config`, `ReadHead`'s `symbolic-ref` and `rev-parse`, `ReadCommits`' `log`,
`ReadRefs`' `for-each-ref`, `ReadStashes`' `stash list`, `ReadWorktrees`' `worktree list`) is a form of
`noFilterForms` and starts two processes ("Executor"). The sweep above is what shows it: it runs every read with every driver
armed, through an include and an `includeIf` as well, and the control fires the raw command first. A configuration changed between two reads of one generation is read again
by the next read that lists and cannot be started by one that does not (`TestAConfigurationChangedBetweenTwoRunsStartsNothing`).

**No index lock (GG-8 criterion 2, the twin of GG-10 criterion 4).** `GIT_OPTIONAL_LOCKS=0` stops the refresh of a
status, but not the one of `git diff` (`diff.autoRefreshIndex`, on by default), which took `index.lock` and rewrote
`.git/index` at every diff of the work tree; the `Read` profile sets `diff.autoRefreshIndex=false` for that, and
`status` does not depend on it. `TestNoReadChangesAnythingUnderTheGitDirectory` is the proof: a repository with
`core.splitIndex=true` and a stale index (files with a new date, a modified file, a staged one, an untracked one), the
whole git directory (names, kinds, sizes, modes, dates and the hash of every file) before and after **each** read,
and the same for all of them together, and a control (a plain `git diff` changes it). The one difference allowed is
the **date** of a shared index file (`sharedindex.*`): git sets it to now whenever it reads a split index so that a gc
keeps the file; its name, size and bytes are compared and it takes no lock. Two other tests hold the rest: `TestReadStatusDoesNotRewriteTheIndex` makes a tracked file need a refresh (same content, new
date), shows that a plain `git status` rewrites the index file (the control) and that `ReadStatus` leaves it byte for
byte, and `TestReadsGoOnWhileTheIndexLockIsHeld` reads status, commits, references, stashes and a diff on a `Locked`
repository whose `index.lock` stays as it was.

**Not read in `Read`.** The validity of a signature (`%G?`, `%(signature)` read as "no signature" and
`--show-signature` is refused: the program of the format would run), the content of a submodule (modified or untracked
files inside it: the commit it points at is compared), a diff of an untracked file, the references of other tools,
the notes, and what a clean filter would change (a read shows what git sees without the filter drivers, git-lfs's
included: a repository that uses LFS can show a touched file as modified).

### Atypical repositories

`ReadState` and `ReadHead` give the facts of GG-14 without a view: empty (`Unborn` with no reference), unborn
(`Unborn` with other branches: `ReadCommits` still lists them), shallow, bare (commits, references and worktrees are
read; `ReadStatus` is git's own refusal, an error), linked worktree (`Linked`, and `Ref.Worktree` gives the path of
every branch checked out elsewhere) and partial clone. `LazyFetchRisk(state, version)` is true for a partial clone on a
git older than 2.44, which has no `GIT_NO_LAZY_FETCH`; the caller gives it to `ReadDiff`, which then refuses with
`ErrWouldFetch` before starting anything (defence in depth since `Read` allows no protocol, `GIT_ALLOW_PROTOCOL=none`, so a read cannot download on any git, the 2.32 of the minimum included). **`ErrWouldFetch` is given for git older than 2.44 only.** From 2.44 the
executor's `GIT_NO_LAZY_FETCH=1` makes a diff that needs a missing object fail with git's own error ("could not fetch ...
from promisor remote", an `ErrUnreadableRepository`), without touching the network:
`TestAReadOfAPartialCloneDownloadsNothing` counts the missing objects (`rev-list --objects --missing=print`) before and
after every read and a diff of a commit whose blob is not there, and shows that a plain `git show` of the same commit
does download. The version is the fact already detected (`gitversion`), never asked again,
and a version that could not be read counts as the old one.

### Limits, and what is left for GG-4

- **Run on git 2.32.7** by the weekly job of GG-4 (D216, "Platforms") **and not on macOS by hand**. Windows: the package ran in `Test (Windows)` and passed there; since D252 `Git (windows-latest, packages)` runs it,
  where the tests that need a file name with a line feed, a control character or a `*` are skipped (`skip.OnWindows`)
  and the sentinels are skipped by the harness: what each vector does under the shell of Git for Windows is not
  measured. On 2.32.7 the reads pass but `ReadWorktrees` (`worktree list --porcelain -z` is a form of git 2.36, so
  the read is `NeedsNewerGit` and the view greys the list), a history with a bad reference (shorter, silently) and a
  hundred thousand references (30 s): "What git 2.32.7 showed".
- **One element of a repository can make a whole read fail (fail closed).** A branch whose object is missing, a
  reference with a name git does not accept, or a tag of `packed-refs` that points to an object that is not there makes
  `git log --branches ...` refuse to list anything (`fatal: bad object`, which `--ignore-missing` does not skip for a
  wildcard), and a tag whose object is missing makes `for-each-ref` refuse the namespace; a loose branch with a missing
  object is the exception, `for-each-ref` skips it with a warning. The read is `ErrUnreadableRepository`, never a
  shorter list taken for the whole, and the view keeps what it already has and says so. Nothing isolates the bad element
  today (a read of every reference one at a time would cost a process each); a repository damaged on purpose can
  therefore blank the list of commits or of tags, and nothing else, and git itself shows the same refusal.
- **Time bounds, not size bounds.** A `diff.<driver>.xfuncname` that is an exponential regular expression, a
  `diff.orderFile` or an `include.path` that names a FIFO or a slow file can make git run or wait for as long as it
  likes; the profile's timeout of 30 s stops the command and its whole process group (`ErrTimeout`), and nothing else
  bounds it. A path that names a FIFO is never opened by `gitread` itself.
- `status.aheadBehind=false` (git 2.35) in the configuration of the repository removes the `# branch.ab` line:
  `HasCounts` is false and the view shows no arrows. `--ahead-behind` is not passed, since an older git does not know it.
- A shallow clone's boundary commits are not marked in the page (the list shows them as parentless); marking them needs
  the `shallow` file of the git directory, which no read opens yet.
- A tag of a tag has no `Commit` (one peel), so it has no label in the commit list although `log --tags` lists its commit.
- `ReadCommits` costs two processes (the check and the log: HEAD is named in it, GG-38d). A topological order needs the whole history
  walked, so a page deep in a large history costs what the first page costs plus the skip (the commit-graph file makes
  it fast, without it it is not): the `MaxCommits` cap is what bounds it.
- A repository that changes between two reads of one call (`ReadRefs` has more than one past the caps, `ReadState` two) is read as it is at each moment: the
  view reads again, it never merges two reads.
- Every read keeps the timeout of the profile (30 s) and the context of the caller: a cancelled context is
  `context.Canceled`, a timeout is `gitexec.ErrTimeout`.

## The view

`internal/ui/gitgraph/gitview` (DEVDESK-908, GG-13; the atypical repositories, DEVDESK-910, GG-14; the status, DEVDESK-911, GG-15; the commits, DEVDESK-912, GG-16) is the screen `J`
opens from `ws`. It is a package of its own, and not part of `internal/ui/gitgraph`, because the registry of
`internal/ui/gitgraph` must import neither lipgloss nor the theme (`TestTheRegistryDrawsNothing` reads every file
of that directory): the view draws, so it sits next to it. It holds a repository at a time, has the four levels of
the key table (Graph, Changes, Branches, Stash) and **reads only**: every level is a table filled from one read of
`internal/gitread`, and the keys of the actions are in the header, greyed, until their story delivers them.

| File | What it holds |
|---|---|
| `model.go`, `update.go`, `view.go`, `help.go` | the Bubble Tea model, `Update` (no I/O), the header, the footer, the help |
| `header.go` | the branch part of the header: the branch, the upstream, `⇡n ⇣m`, the detached HEAD (GG-15) |
| `diff.go`, `diff_source.go` | `enter` on a commit or a file: the request built from the row, `DiffSource` (the viewer's source), its notes and its errors (GG-19) |
| `read.go`, `messages.go` | the reads as `Cmd`s over a `reader` seam, the generation counter, the messages (one per read: facts, state, HEAD, work trees, the four levels, the slow status) |
| `availability.go`, `reasons.go`, `status.go` | the one availability of the keys, the reasons the registry does not hold yet, the derived line of the footer |
| `level_graph.go`, `level_changes.go`, `level_branches.go`, `level_stash.go` | one file per level: its rows, its columns, how a read fills it |
| `level_files.go` | the files of a commit, a sub-level of Graph: its rows, its read, its footer (GG-41) |
| `graph_refs.go` | the references of the Graph level: which names end at a commit, the cell with its cap and `+N`, the weight of the column (GG-16) |
| `owner_unix.go`, `owner_other.go` | the owner of the folder, for the one refusal of git that carries no words of its own |

### Opening and leaving

`J` in `ws` is lit on a git repository (a bare one and a linked work tree included) and greyed otherwise with the
registry's reason, from `gitgraph.EntryAvailability(FactsOf(deps, isRepository))`: `Not a git repository`, `Git is not
installed or not on the PATH`, `Git 2.30.2 is too old: DevDesk needs 2.32 or later`, `Cannot read the git version — DevDesk
needs 2.32 or later` (D216: the executor refuses a version it cannot read); an answer of the detection that
has not landed greys nothing. `ws` returns `OpenGitGraphMsg{Repo}` and marks the row
to be selected again; the router builds the view and hands it the detection of git it already holds
(`app-shell.md`, "The git view is opened from ws"). The view has no palette entry: it needs a repository.
`esc` is the router's `LeaveMsg`: the filter closes first, then the reads are cancelled and `ws` is entered again,
which reads its list (the status of the row) and puts the cursor back on the repository by its path.

### Reading

The view reads when it is entered and on `ctrl+r` and when the terminal gets the focus back (GG-15), never on a timer, and **`Update` reads nothing**
(`TestUpdateReadsNothingAndTheCmdsDo` counts the reads that reach `gitread`). A *generation* of reads starts in `Update`: the
previous one is cancelled (its context ends the git processes), a number is taken from a counter of the package
(`nextGen`, moved only in `Update`, and the package's rather than the model's: a view built again by a context switch
never takes a late answer of the old one for its own), and the first `Cmd` goes out with copies of what it needs. Every
`Cmd` returns one message with the number of its generation, and an answer with another number is dropped, whatever it answers
(`TestAnAnswerOfAnotherGenerationIsDroppedWhateverItAnswers`). A second `ctrl+r` while a read runs posts `An operation is already running on this repository`
(the registry's reason) and starts nothing. The reads go through the `reader` struct of function values (gitread in
production), which is what a test counts or makes fail.

**The order of the reads (GG-37).** The first read (`FactsReadMsg`) is a stat of the folder, the platform and the owner: it starts no git, so a folder that is
gone ends the generation with `Folder no longer exists` and git is not started. From a folder that is there, **every read that needs nothing another will say
starts at once**: `ReadState`, `ReadHead`, the first page of `ReadCommits`, `ReadRefs` and `ReadStashes`. Each answers on its own message
(`StateReadMsg`, `HeadReadMsg`, `CommitsReadMsg`, `RefsReadMsg`, `StashesReadMsg`) and fills what it is for as it arrives: the header names the branch when HEAD
answers, a level fills when its read does. Two reads start from the answer about the kind of repository: `ReadStatus` unless it is bare, and `ReadWorktrees` for
a linked work tree (`WorktreesReadMsg`). **The status waits for the state, and that was chosen on purpose:** the other choice, starting it with the others and
ignoring its failure on a bare repository, would ask git for a status of a repository that has none (`git status` fails there) and would make the failure
visible between the two answers; the price is one `Run` (two processes, the state's) of delay on a read that is not the first to be needed. A repository git cannot read
(the state or HEAD fail) ends the generation with the reason as before: the first reason stays, and what the other reads answer meanwhile is dropped
(`TestARepositoryThatCannotBeReadIsNotRescuedByTheOtherAnswers`). **A failure of the state or of HEAD ends the generation's reads at once** (`failGeneration`: it cancels the context
every read of the generation was given, so the commands still queued for a slot leave the queue and the ones running are ended by the executor, and their slots are free for the
next generation; `TestAFailureOfTheStateOrOfHeadEndsTheReadsOfTheGeneration`): the answers that come back are cancellations, which say nothing and settle the reads. A failure of the commits, the references, the stashes or the status fails its level only and cancels nothing
(`TestAFailureOfAnotherReadCancelsNothing`). No more than `gitread.MaxInFlight` git processes run, whatever the number of reads.

| Read | Starts | Fills |
|---|---|---|
| the folder | with the generation; a stat, no git | `Folder no longer exists`; the platform for `WritesAvailability`; the owner (`owner_unix.go`: a `stat`, `false` where the owner is not read) |
| `ReadState` | with the folder's answer | bare, shallow, linked, partial: the notes of the footer, and what starts next |
| `ReadHead` | with the folder's answer | the branch, a detached HEAD, an unborn branch: the header |
| `ReadCommits`, `ReadRefs`, `ReadStashes` | with the folder's answer | the Graph, Branches and Stash levels; the references also the header's upstream |
| `ReadStatus` | with the state's answer, unless bare | the Changes level and the header's second source of the upstream |
| `ReadWorktrees` | with the state's answer, for a linked work tree only | the name of the main one; a git that cannot list them (before 2.36) leaves the name out and fails nothing |

**What waits for what, counted** (`TestOpeningARepositoryWaitsForFiveProcessesInARowAtMost` and `TestAnOpeningStartsTheProcessesItIsCountedFor`, real reads on a real repository with a delay inside each command, the
order and the processes read from `gitread.Observe`, `gitread.Depth`, `gitread.ProcessDepth` and `gitread.ProcessCount`, not from a clock and not from an assumed number): an opening is 8 commands (9 for a linked work tree)
and **16 processes (18 for a linked one)**: the state's `Inspect` is one process (the check of the repository, which also says the bare, shallow and git-directory facts) and its `config --get-regexp` two; every other command but the status is a form of
`noFilterForms` and starts 2 (HEAD's `symbolic-ref` and `rev-parse --verify`, the commits' `log` with HEAD named in it, the one `for-each-ref` over the three namespaces, the `stash list`, and the `worktree list`), and the
status keeps the listing and starts 3: 1 + 2 + 2 + 2 + 2 + 2 + 2 + 3 = 16, where the same opening was 33 processes (11 x 3) before the table of D217 and 23 (11 commands) before the merges of D218. Without the bound,
the longest chain is 2 commands, the state then the status (or the work trees), **5 processes in a row instead of 21** (the state, HEAD and the three
`for-each-ref` used to run one after another before the level reads started, 3 processes each): the state's longer command is now the `config --get-regexp` (2), the status 3, so the merge of the check did
not shorten the chain, only the work. With the bound the 8 commands go through 4 slots, so the longest chain is 2 or 3
commands depending on who gets a slot first (`TestOpeningARepositoryRunsNoMoreThanFourGitCommandsAtOnce`): the bound is what a machine
where starting a process is slow pays to not start 8 at once. Every command still makes its own check of the repository (`rev-parse`, or the `Inspect` for the one that wants the facts too): it is what makes the command act on the repository
that was named, and merging one command into another never merges that guarantee (D218). The first command of a DevDesk session also asks git for its version, once per
binary (`gitexec.Version`), shared by the commands that start together before it is known; it is not one of the 16.

Every value a repository gives goes through `components.Printable` when a row is built (a subject is also cut at 200 cells, ending in `…`), so
nothing a commit, a file or a reference is named reaches a cell with an escape sequence or a bidirectional control in it
(`TestHostileTextNeverReachesACell`); the exact value stays in the row for the action that needs it. The cell is plain text and the
table colours it (Rule 122).

### The four levels

| Level | Read | Columns | Notes |
|---|---|---|---|
| Graph | the pages of `ReadCommits` (the first on opening, the next on demand), joined to `ReadRefs` and `ReadHead` | Graph (the lanes), Commit (8 digits), Refs, Subject, Author, Date | no sort (`.` is not bound). See "The commits" and "Rendering" |
| Changes | `ReadStatus` | Area, Change, Path | a file changed in the index and in the work tree is **two rows**; a rename shows `old → new`; a conflict says the two sides (`both modified`, `deleted by us`...); a submodule is a row of its own, never a file (`submodule: pointer modified`; "Submodules and Git LFS"); empty for a bare repository. See "The status" |
| Branches | `ReadRefs` | (current mark), Type, Name, Commit, Upstream, Tracking | local branches, remote branches, then tags, in one table; see "The branches" |
| Stash | `ReadStashes`, and DevDesk's record of its entries | Entry, Message, Date, Branch, SHA (7 digits) | `Branch` comes from the record only, so it is empty on an entry DevDesk did not make (never read from the subject). Such an entry is read-only: `D` and `enter` are greyed with `Not created by DevDesk`. See "Dropping a stash entry (GG-36a)" |

The body is always the table (Rule 139). What a level does not show is in the footer: `History truncated: use a terminal for older commits` (the cap of the commit list), `and N more files not shown`,
`and N more references not shown`. Each level has its own filter bar. The tab row of the levels is under the table (Rule 123).

### The keys

The keys that act are `esc`, `tab`, `shift+tab`, `/`, `ctrl+r`, `?`, the cursor keys of the table and `enter`: on a commit of Graph it lists
its files (GG-41, see "The files of a commit"), on a file of that list or of Changes it shows the diff (GG-19, see "Diffs"). `F` fetches and fast-forwards (GG-22, "F: fetch and fast-forward"), `Z` pushes (GG-24a, "Z: push, fast-forward only") and `enter` on a local branch of the Branches level switches to it (GG-26a, "Switching a branch"), `D` on one deletes it when it is merged (GG-29, "Deleting a branch (GG-29)") and `P` prunes the merged ones (GG-29b, "Pruning merged branches (GG-29b)"). `N` at the Stash level stashes the work in progress (GG-35, "Stashing (GG-35)") and `enter` there pops an entry of the view (GG-36b, "Popping a stash entry (GG-36b)"). Every other key of the table (`enter` on a remote branch, `N`, `D`,
`space`) is in the header at every level and **greyed**: `availability()` computes it once for the header and for the
handler (Rule 130), and pressing it says the reason in the footer at Warn, and starts nothing. The reason is the first that applies, in this order: the
greyed cell of the key table for the kind of row under the cursor (`Commits cannot be deleted here`, `Tags have no action here`,
`Not created by DevDesk`...); what the state of the repository says (a bare one: `This is a bare repository`, an unborn
branch: `This repository has no commit yet`, a detached HEAD, no upstream, a branch checked out in another worktree: `main is checked out at ~/work/repo`);
a partial clone on a git before 2.44, for a diff: `Diff needs objects from the remote: not downloaded from a read-only view` (`gitread.LazyFetchRisk`);
the platform, for a write (`Git writes are available on Linux and WSL2 only for now`, D211); and last
`Not available yet`. The registry's reasons are used as they are; `Nothing is selected` and `Not available yet` are the
view's own (`reasons.go`) and move to the registry with the first story that needs them in it. A story that delivers an action makes the end of
its function return the zero `Availability` where the action applies and keeps every reason before it; the audit of the local configuration
(`audit-refused`, `audit-unreadable`) and `operation-running` for a write are that story's too.

### The status

GG-15 is the Changes level and the branch part of the header, read from `ReadStatus` (`--porcelain=v2 -z --branch`, the whole record shape of
`internal/gitread`) and `ReadRefs`. Nothing reads for it that GG-13 did not already read.

**The header** has five lines at every level, with a dash until the first read answers: `Repository`, `Branch`, `Upstream`, `Tracking` and the
count of the level. `Upstream` is the name of the branch the current one tracks, `none` when it tracks nothing and `<name> (gone)` when the
upstream was deleted; `Tracking` is `⇡n ⇣m`, **both numbers always** (a branch level with its upstream reads `⇡0 ⇣0`; only the marks are those of the Git
Status column of `ws`, which prints `⇕⇡2⇣5` for both sides, only the non-zero side otherwise, and nothing when level), and a dash when there is nothing to count against (no upstream, a gone
one, a detached or unborn HEAD). The counts are `%(upstream:track)` of the current branch in `ReadRefs`, never `%(ahead-behind:)` (git 2.41). When the
list of references does not name HEAD's branch as its current one (a list cut at `MaxRefs`, or one left over from before a switch whose re-read failed) the header of the status read
(`branch.upstream`, `branch.ab`) is the second source: it counts the same way, and an upstream named with no counts is read as gone, as `[gone]` is. The names go through `Printable`.

**A detached HEAD** is `HEAD detached at <short sha>` in the header's `Branch` line, in the warning colour (`theme.HeaderWarnValueStyle`), and the
footer says the same sentence at Warn (derived, no timer). The header's column is a quarter of the terminal, so the value is the first of
`HEAD detached at <sha>`, `detached at <sha>`, `detached <sha>`, `(detached)` that fits (`Model.fit`, with `shortcut.HeaderValueWidth`): at 80 cells only the
last fits, and the footer is then the one that says it whole. No branch of the Branches level is marked current (`%(HEAD)` marks none).

**The files.** One row per file and per area (Staged, Unstaged, Untracked, Conflict), in the order of git for each area, staged first. The `Change`
column says what changed in plain words: `modified`, `added`, `deleted`, `renamed`, `copied`, `type changed`; for an unmerged entry the two letters
of the status in words (`both modified`, `both added`, `both deleted`, `added by us`, `added by them`, `deleted by us`, `deleted by them`); for a
submodule `submodule: pointer modified` (the commit it points at is not the one of the index, in the work tree or, staged, in the index), `submodule: added`, `submodule: deleted` or `submodule: folder missing` (the work tree folder is gone); the content of a submodule is invisible (see "Submodules and Git LFS"). The column is `SizingContent` (12 to 36 cells). The `Path` cell is `Printable` text, cut at its head; the row keeps
the exact path (`row.File.Path`, from the NUL-separated output) for the actions to come.

**The cap.** `ReadStatus` keeps `MaxFiles` (5 000) entries and counts the others; the view says `and N more files not shown`, or `The status is
incomplete: too many files` when git was stopped at the cap on its output (8 MiB). Measured with 10 000 untracked files at the root of a repository
whose index was locked: the whole read, with the creation of the files, is under 0.2 s, and drawing 5 000 rows (`setStatus` and one render of the table,
`BenchmarkTheChangesLevelWithTheCapOfRows`) takes about 10 ms and 4.5 MB on the development machine; the starting hypothesis of 5 000 stays. An
untracked directory is one entry (`--untracked-files=normal`): the cap counts entries, not files.

**A folder git cannot open (DEVDESK-1067).** git leaves out of its status a folder it cannot list and still exits 0: it only prints
`warning: could not open directory '<path>': <reason>` on its standard error (a folder with no read right on Linux; a path over the limit with
`core.longpaths=false` on Windows, where the reason is assumed to be `Filename too long`: the first run of `Git (windows-latest)` after this fix logs
git's exact text in `TestAPathOverTheLimitIsSaidTooLongAndNothingIsStagedInPart`). `ReadStatus` reads those lines (LC_ALL=C, so git's English
text; the reason is not read) into `Status.Unreadable` (the first `MaxUnreadable`, 16, paths, raw) and `UnreadableTotal`, and `Status.Whole()` is
false. The view keeps them in `statusInfo` and `StatusDigest.Unreadable` (the paths are in the hash, so a write's basis sees a change): the Changes
level says `Not every change is listed: git could not read sub/deep/` (`gitgraph.StatusUnreadableNote`, the path drawable and cut at its head;
`... could not read 3 folders` for more) at Warn and first in the line (so that the notes of the repository cannot push it past 80 cells),
`statusUnchecked` is true, so "stage all" is refused with `stage-status-incomplete` instead of staging what was listed and saying it staged all,
a switch with a listed change is refused with its own reason (`switch-unreadable`, `Git could not read some folders: switch to <branch> in a
terminal`, not the `switch-unchecked` of a cut status), and the stash's partial status, `NotUpdated`, the pop's "unchanged" and the hooks'
comparison treat the status as not whole. Staging one listed file is unchanged. Two holes are closed with it: the Read profile sets
`core.untrackedCache=false` (a user's `git status` run while the folder was unreadable records it in the index's untracked cache as empty, and a
status that trusts the cache neither opens it nor warns: reproduced on 2.47.3; the read writes no index, so the user's cache stays as it was), and a
standard error longer than the executor keeps (`Result.StderrDropped`) sets `Status.StderrCut`, which makes the status not whole too
(`Not every change may be listed: git's warnings were cut short`). `dirty()` (the check behind `F` and the confirmations of a switch) does not
count an unreadable folder: nothing is known to be changed in it, a "local changes" refusal would name no file, and the git command that follows
cannot read or write that folder either, so it fails there rather than losing a file.

**When it is read.** On entry (`Init`), on `ctrl+r` (refused with the registry's reason while a read is under way), and when the terminal gets the focus
back after a blur (`shared.TerminalFocusMsg{Focused, Resume}`, DEVDESK-210: `Resume` is true only on that edge, and the router sends it to the view
on screen only; with `app.when_unfocused: run` it sends nothing, so there is no read at that moment). The focus read **replaces** a read under way (the older generation's answers are dropped by their number) and says nothing in the
footer, since the message must not set one. A blur, a focus with no blur before it, the animation frame and a resize read nothing
(`TestTheStatusIsReadOnEntryOnCtrlRAndOnTheReturnOfTheFocusOnly`). "After each action" is for the stories that act: every action ends by calling `startRead`, as
`ctrl+r` does; none exists yet.

### The commits

GG-16 is the Graph level without its lanes: the commits of the first page of `ReadCommits` (`log --topo-order`, one command, 500 commits, `--branches --remotes --tags HEAD`), each with the
references that end at it. Nothing reads for it that GG-13 did not already read (`TestAHistoryOfMoreThanOnePageShowsThePageAndSaysTheRest` counts one `log` for the first page of a history of more than 500).

**The references** come from `ReadRefs` and `ReadHead`, never from `%D` of the log, and are joined to the commits **by hash in the view** (`RefList.ByCommit`, `decorator`). The reads answer one
by one in no fixed order, so a row is built again from the commits the table holds when the references or HEAD arrive (`relabelCommits`, the cursor staying on its commit, `TestTheReferencesJoinTheCommitsInAnyOrderAndTheCursorStays`);
a commit read before its references shows an empty cell until they answer, and a failed read of the references leaves the cell empty rather than invent one. The labels, in this order: `HEAD -> main` (the branch HEAD is on, said once: the
plain `main` of the same commit is left out) or `HEAD` alone when it is detached, the other local branches, the remote branches, the tags as `tag: v1.0` (git's own form: a name with a slash is a branch as often as a remote). A symbolic
reference (`origin/HEAD`) is an alias of a name that is listed itself and is left out. Until HEAD answers, the checked out branch of the reference list stands in for it. Every name goes through `components.Printable`.

**The cell is plain text and at most `maxRefsCells` (32) wide** (Rule 122: `Cell` returns no escape sequence, `TestTheReferencesAreAPlainTextCellAndTheStyleIsTheColumns` reads every cell of every column). `refsLabel` joins the names with commas
as long as they fit and replaces the rest with ` +N`, N being how many were left out (`HEAD -> main, origin/main +2`); the first name is always there, cut with an ellipsis when it alone does not fit. Widths are `ansi.StringWidth`'s and the cut is `ansi.Truncate`'s, by grapheme: the table's own measure (Rule 116), so a name in a wide script counts two cells a character and an emoji with a variation selector (`❤️`) is measured as the table draws it (`TestNamesThatAreNotASCIIKeepTheColumnsWide`: every row of the frame is as wide as the header, at 80, 100 and 160 cells, with Japanese branch and author names and accents).
The column is Optional with a floor of 16 cells, so the table never squeezes it under that: at 80 cells `HEAD -> main +4` is drawn whole while the Subject and the Author give up width (seen on a three-commit repository, not measured on a large one). **The colour is the column's `Style`**, a bold weight in the colours of the
table: no colour was added for it (the lanes have theirs since GG-17b, under "Rendering"), and the cursor row keeps its own highlight. The filter (`/`) matches the hash, the subject, the author and **every name of the commit, the ones `+N` hid included**
(`TestTheFilterSeesTheNamesTheCellCutOff`).

**A name that looks like an option or a pathspec is a name.** The view has no per-branch log: restricting the list to a branch or a tag is the filter, which is local. It starts no git and writes no file, and a branch
`--output=pwned` or a tag `-rf` (made with `update-ref`: `git branch` refuses them) is found like any other text (`TestARestrictionToANameThatLooksLikeAnOptionIsLiteralAndWritesNothing` compares the folders before and after and counts the
commands the filter started: none). What would put a name in an argument is the read, and `gitread` already closes a revision with `--end-of-options` and `--`.

**The text of a commit** (subject, author) is made drawable (`components.Printable`: escape sequences stripped, control, format and line-separator characters replaced) and **the subject is cut at 200 cells with a single `…`**, the
character the table itself draws (`cutCells`; the shared `theme.TruncateWidth` writes three dots, which is not what the story says). `TestASubjectIsMadeDrawableAndCut` covers an escape sequence, a carriage return, a line feed, a bell, a tab and a bidirectional
mark, a subject of 201 characters (cut) and one of exactly 200 (not).

**When the history goes on** past the page, nothing is said while the next page is one key away: it is read when the cursor reaches the last row (next section). The footer speaks at the ends: `End of history`, `History truncated: use a terminal for older commits` (`Capped`, the page that reaches `MaxCommits`), and a sentence while the filter is on.

### Pages and the next read

(GG-20.) The Graph level shows the first page on opening, and **the next page is read when the cursor reaches the last row**, by `up`, `down`, `pgup`, `pgdown`, `home` or `end` (`handleMove`, then `loadMore`), never on a timer and never by a render. It reads through `gitread.ReadCommits` with the `Cursor` the previous page returned (`CommitPage.Next`, kept in `Model.paging.next`: it comes from `gitread` and never from a row of the table), so a page is one `Run` of the `Read` profile (`log` is in `noFilterForms`: 2 processes) in the non-gating class of the bound, and an opening still starts 8 commands and 16 processes (`TestAnOpeningStartsTheProcessesItIsCountedFor`): pages after the first are read on demand only. The page is `--skip` + `--max-count` with the check of the commit just before it, as `ReadCommits` already did: a long-lived `git log` that streams the next page was not chosen on purpose: it would hold a process, a pipe and the history it walks open for as long as the view is, while a cursor that is checked costs one commit more per page and a process only when a page is read.

**Update builds, the Cmd reads (Rule 110).** `loadMore` numbers the request (`paging.seq`, moved in `Update`), marks it in flight (`paging.reading`) and returns `readMoreCommitsCmd`, which copies what it needs and reads with the context of the generation; the answer is `MoreCommitsReadMsg{gen, seq, From, Page, Err}`, an `Answer` the router hands back to the view wherever the user is. `handleMoreCommits` drops the answer unless its generation is current, a request is in flight, the number is the last one and `From` is the cursor the view holds (`TestAStaleAnswerIsIgnored`: an older generation, an older request, another cursor, no request under way, and an answer of a generation `ctrl+r` or a focus refresh replaced). **No new read while one is in flight, nor after the end or the cap, nor with the filter on, nor before the first page has answered** (`canLoadMore`; `TestTheEndOfTheHistoryAndTheCapStartNoRead` counts the calls of the reader seam). While a page is read the footer says `Reading more commits...` with the activity dot (`status()`, `WantsBlink` follows): the rows stay, so it is a status and not a body (Rule 139).

**The rows are appended without moving the selection.** `appendCommits` lays the page out with the kept `LaneState` (`layoutRows(page.Commits, m.paging.lanes)`), draws its rows with the glyph set and the budget in force, and puts `old rows + new rows` in the table through `replaceRows`, which keeps the cursor on its commit: the same index, the same hash and the same scroll offset (`TestTheNextPageIsAppendedWithoutMovingTheSelection`). The Graph column is sized over every row and the table measures every row again, so the frame is **identical to loading everything at once**, text and colour, around each page boundary (`TestThePagesOfALongHistoryDrawWhatOneReadDraws`: a real history of 1 100 commits with merges and a branch that stays open across both boundaries, three pages against one layout call and one table fill, compared row by row (the layout `Row`, the drawing, the open lanes), the columns, and the frames with the cursor on 0, 499, 500, 501, 999, 1000, 1001 and the last row). A reference or HEAD that answers later still labels the rows of every page (`relabelCommits` works on every row held) and a resize draws every loaded row again from the layout it keeps (`redrawLanes`). The table rebuilds the rows it holds at each append, so an append costs more the more rows there are.

**The ends.** `End of history` is said when the user presses `down` or `pgdown` on the last row of a history that has no more (`paging.hitEnd`, set in `Update` and cleared by any other move; it is not said on a repository the user only opened, and not at the moment the cursor arrives, `end` included). At the cap (`gitread.MaxCommits` = 5 000 commits, which is also the most rows the table holds) the footer says `History truncated: use a terminal for older commits` for as long as the table shows the last page. **With the filter on** (`/` typed or applied) no page is read, whatever the cursor does, and the footer says `The filter only covers the commits loaded so far — clear it to load more`; clearing it (`/` then `esc`) gives the reading back, and the next move onto the last row reads. A page that arrives while the filter is on is appended and the cursor stays on its commit (`TestAPageThatArrivesWithTheFilterOnKeepsTheCursorOnItsCommit`). A page that fails keeps the rows, says `Cannot read more commits — ...` at Error, and the next move onto the last row asks again (`TestAFailedPageKeepsTheRowsAndIsAskedAgain`); a cancellation says nothing.

**A history that changed between two pages.** `ErrStaleCursor` makes the view start a new generation as `ctrl+r` does (`startRead`: the previous one is cancelled, the references, HEAD, the status and the stashes are read again, the lanes and the cursor are forgotten) and say `History changed — reloaded` at Info once the new first page is in (`paging.reloaded`). The table shows the old rows until then, then only the new first page, with no commit twice, the lanes laid out from the empty state, and the cursor on the same commit when the new page still holds it (the user may have moved while the page was read) and else on the first row (`TestAFetchBetweenTwoPagesReloadsFromTheStart`, `TestAHistoryThatShrankReloadsToo`, against a real repository whose remote branch moves before the page is answered). This is not the case of every first page: a `ctrl+r` that finds the commit gone also puts the cursor on the first row now.

**Cancellation.** The read uses the generation's context, so `esc`, the router dropping the view (`Model.Cancel`), a context switch and a new generation all end the git process (`TestLeavingTheViewEndsTheReadOfAPage`: a reader blocked on its context, ended by each of them, and the cancellation says nothing in the footer).

**What the anchor sees, and does not.** The check is on the commit just before the page: a change that moves it is seen (a new commit on top, a branch that moves, a reset, a rebase, a shorter history); one that leaves it where it is is not. Deleting a branch whose commits all sit in later pages goes unnoticed, and the next page is consistent with the new state, not with the first page. Commits that were on screen may then be no longer reachable, and the lanes that were open for them close at the next commit that does not name them. The footer says nothing then.

**Measure, ten pages of 500 commits** (`go test -bench AppendingTenPages -benchmem -count=3`; `BenchmarkAppendingTenPages` lays out a synthetic history with the lane drawing and subjects of the length of real ones, and appends ten pages as the view does, then draws one frame; it asserts nothing):

| Synthetic history | all ten pages | per page, on average | the tenth append alone | live heap after the ten pages |
|---|---|---|---|---|
| 2 branches | 99 to 103 ms | 10 ms | 14 to 15 ms | 4.4 MB |
| 10 branches | 114 to 116 ms | 11.4 to 11.6 ms | 15 to 17 ms | 6.3 MB |
| 40 branches | 118 ms | 11.8 ms | 15 to 16 ms | 6.3 MB |

The time is the view's part (layout, rows, labels, the table's rebuild and measure); the git command of each page is not in it. The heap is what the process holds after a collection, less what it held before. The first screen has no measured threshold yet, so none of these numbers is compared with one.

**The Graph column** is the first of the table, `Graph`, `SizingFixed` and as wide as the lanes it draws (5 cells at least, the width of its title; see "Rendering" under "Graph layout") (`TestTheGraphColumnIsFirstAndDrawsEveryCommit`).
While the table loads or is empty it is still the table, with this column at 5 cells (Rule 139).

### The branches

The Branches level is ONE table of the three lists, in the order of the read (local branches, remote branches, tags, each by name), with a `Type` column
(`branch`, `remote`, `tag`) that the filter matches. It is one table and not three because `tab` and `shift+tab` already switch the levels (Rule 135 keeps them for
tabs only), so a second row of tabs inside a level would need a second pair of keys for the same job; the type and the filter separate the lists. No key is added
for the level: it is the third of the row, reached with `tab`. It reads nothing of its own: it is filled from the `ReadRefs` of the opening, so entering it starts no
process, and the opening still costs 8 commands and 16 processes. While that read has not answered and the table is empty the footer says `Reading the repository...`
(Rule 128); an empty list stays a table (Rule 139).

Columns: the current mark (`*`, the checked out branch; none on a detached HEAD), `Type`, `Name`, `Commit`, `Upstream` (optional, the first to go on a narrow terminal) and
`Tracking`. `Commit` is the 8-digit hash of the tip; for an **annotated tag** it is the commit the tag ends at (`%(*objectname)`, already read by `ReadRefs`), never the tag
object, and a tag of a tree or of a tag, which ends at no commit, shows `-`. `Upstream` and `Tracking` of a local branch come from the `%(upstream)` and
`%(upstream:track)` fields `ReadRefs` already reads (no field and no command were added, so the field count, the fuzz targets and the sentinel sweep are unchanged):
`Tracking` is `⇡n ⇣m` with both numbers, as in the header, or `gone` when the upstream was deleted, and empty for a branch that tracks nothing. For a remote branch
`Tracking` says `no local equivalent` when no local branch tracks it (`Upstream` equal to its name) and none is named like it without the name of the remote
(`origin/feature` and a local `feature`; the name of the remote is not known and may hold a slash, so each suffix after a slash is tried, `team/fork/main` matching a local `main`, and at worst the view says nothing; `lacksLocalBranch`), and `→ origin/main` for a symbolic reference such as `origin/HEAD`, which is never flagged. The words are
text, so the mark is not colour alone, and `/` finds them (`no local`). The view makes no claim when the list of local branches is cut at `MaxRefs`: the branch that
matches may be one it does not hold. Everything a name holds goes through `components.Printable` and is searched as text: a name that starts with a dash or is not
ASCII is a cell like any other (`TestNamesThatReadAsOptionsOrAreNotASCIIAreShownAsPlainText`, on a real repository whose references were made with `update-ref`).

Nothing acts here: `enter` on a tag, `D` on a tag and `space` are greyed with the reasons of the key table (`Tags have no action here`, `Tags cannot be deleted here`,
`Only the Changes level stages files`), no tag is created, deleted or moved by any key, and `enter` on a branch or a remote branch keeps the reasons of its stories (switch,
track). A remote branch with no local equivalent has no action until the story that tracks it.

**The cap.** `ReadRefs` keeps `MaxRefs` (5 000) references of a kind and counts the others exactly; the footer says `and N more references not shown` (the sum of the
three kinds, `refsNote`) and the header counts the rows shown. A repository with a few hundred tags lists them all: no cap smaller than `MaxRefs` is applied by the view.

### The files of a commit

GG-41 (DEVDESK-1004). `enter` on a commit of the Graph level opens **the files of the commit**, a sub-level of Graph and not a fifth level: the tab row
still says Graph, `tab` and `shift+tab` close it on their way to the next level, `esc` closes it and puts the cursor back on the commit (a second `esc`
leaves the view; the filter, when it holds the keyboard, takes the first `esc` as everywhere). The key table models it as two more kinds of row at the Graph
level, `file of a commit` and `All files row`, each with its `enter` cell (Rule 130 needs every action key lit or greyed on every kind of row of a level: `N`, `D`,
`space`, `F` and `Z` are already `any row`), so the help of Graph names them and `TestTheHelpOfTheGraphLevelHoldsWhileTheFilesOfACommitAreOpen` runs the help
model test with the list open. `esc` and `tab` rows say what they do there.

**Where the entry for the whole commit is: the first row.** Chosen over a key because the Changes level already has an "All changes row" in the key table, so the
table of the view has a precedent for a first row that stands for the rest, and a row needs no new key and no new help line; the cursor starts on it, so
`enter` twice is what `enter` was on a commit before the list existed. A commit that changed no file keeps that row, so the diff, which says `No differences`, stays one key away. It is a
`fileRow{all: true}` of the same table; the filter matches it only through the text `All files`.

**One read, when `enter` is pressed.** `Update` numbers the read (`filesSeq`, a counter of the package, never the model's: the router builds the view again on a context
switch and a late answer of the old one must not match) and returns `readCommitFilesCmd`, which calls `gitread.ReadCommitFiles` with copies (Rule 110) and the
`LazyFetchRisk` worked out in `Update`; the table is on screen at once, empty, and the footer says `Reading the files of the commit...` with the activity dot
(`WantsBlink`), the body staying a table (Rule 139). The read has a context of its own, not the generation's: the files of a commit hash never change, so
`ctrl+r` and the return of the focus of the terminal read the repository again and leave the list as it is, while `esc`, `tab` and leaving the view
(`Model.CancelAll`, which the router calls when it drops the view; `Model.Cancel` ends the generation only: a refresh during the read of a list must not take the list's read with it, `TestARefreshWhileTheListIsReadDoesNotEndItsRead`) end the read; a read that ends with no answer while the list is open says `Reading the files was interrupted — press esc, then enter to read them again` and never `changed no file`; an answer whose number is not the list on screen's is dropped (`TestAStaleAnswerIsIgnoredAndEscCancelsTheRead`). Opening the view starts no
command for it (`TestTheListIsReadWhenEnterIsPressedAndNeverAtTheOpening`; `TestAnOpeningStartsTheProcessesItIsCountedFor` is unchanged at 8 commands and 16
processes): a list costs ONE command and **2 processes** (the check of the repository and the `log`, which is in `noFilterForms`), against 3 for the diff.

**Rows.** `Status` (plain text, `A added`, `M modified`, `D deleted`, `R renamed 88%`, `C copied 100%`, `T type changed`; no colour of its own, like the Change column of the Changes level: a colour per status is not one of the declared exceptions of Rule 122)
and `Path` (`old → new` for a rename or a copy, cut at its head, every name through `components.Printable`: an escape sequence, a bidirectional mark or a line feed in a name is
drawn as what it is). There is no sort (git's order, by path) and no count of lines: see "The files of a commit" under Reading. **`enter` on a file** builds a
`DiffRequest{Target: DiffCommit, Commit, Path}` (`fileDiffRequest`): the path is a file name (`Paths` after `--`, `GIT_LITERAL_PATHSPECS=1`), a renamed file adds `From` so both halves show, a copy does
not (the old file is not part of what the commit did there). The document is named `src/a.txt (commit 1a2b3c4d)`. `enter` on a partial clone that would download an object is greyed
with `Diff needs objects from the remote: not downloaded from a read-only view`, as for a diff, by the same `diffAvailability`, **and `enter` on a commit or a file is greyed until the kind of the repository is read**
(`Reading the repository — try again in a moment`, `reasonStateUnread`): the risk is computed from the state, and a read that guessed "no" before it answered could download an object. It lasts for the first command of an opening, since the state is read with the others at once. A copy opens a diff that shows the file as wholly added: the request names the new path only, the old file is not part of what the commit did there.

**The footer** is derived, in the note of the level: `Commit 1a2b3c4d changed 12 files`, `changed 1 file`, `changed no file`, `changed 7312 files — 2312 not shown`, and for an output git was stopped on
`changed more than 40000 files — only the first 5000 are listed`; a failed read says `Cannot read the files of this commit — <first line of git's error>` (Error, the table stays, `esc` closes it). The count of the header is
the files, the entry for the whole commit not counted. `Model.CommitFiles()` is the one exported reader of the state, for the router's test of the way back from the viewer
(`TestTheDiffOfOneFileOfACommitComesBackToTheSameFile`: the list, the file and the cursor are as they were, no read made).

### Diffs

GG-19 (DEVDESK-919). `enter` on a row of the files of a commit (since GG-41; before it, on a commit itself) or on a file of the Changes level opens its diff in the document viewer
(`docs/architecture/viewer.md`) and nothing else: no level, no new key. What is compared is fixed by the row (`diffRequest`, `diff.go`): a commit (the `All files` row)
against its **first parent** (a root commit against nothing, `show -m --first-parent --format=`, so a merge shows what its side branch
brought), a staged row as the index against HEAD (`--cached`; a rename passes both names, `DiffRequest.From`), an unstaged or conflicted row
as the work tree against the index (a conflicted file shows git's combined diff). An **untracked file has no diff**: `enter` is greyed on it
with `Untracked file: nothing to compare it with` (`reasonUntrackedNoDiff`, one `availability()` read by the header and the key, Rule 130),
and on a partial clone that would download an object with the sentence that already existed (`reasonDiffNeedsRemote`, `gitread.LazyFetchRisk`);
`enter` with no row says `Nothing is selected`.

**The view reads nothing, the viewer does.** `Update` builds a `DiffSource` from copies (`newDiffSource`, Rule 110) and returns a Cmd that
answers `uiviewer.OpenRequestMsg{Source}`; the router puts the viewer on screen with the git view as its origin
(`handleViewerOpenRequest`), the viewer loads the source in its own Init Cmd (`loadCmd`), so the interface never waits on git, and the
footer says `Loading <name>...` with the activity dot while it does (Rule 128; the pane stays empty, it is not a table). **Nothing starts
when the key is pressed**: `TestKeyPressReadsNothingAndALoadIsOneCommand` counts the reads a key press makes (none).
The source's context is its own (`context.WithCancel(context.Background())`), not the generation's of the view: the viewer is on screen while the
view is not, and a refresh of the view must not end the read. `viewer.Cancellable` is what ends it: **`esc` in the viewer calls `Cancel`**, so the
git process (the executor's group, SIGTERM then SIGKILL) ends with it, and the answer of a read that was stopped says nothing
(`TestEscInTheViewerCancelsTheReadAndTheViewComesBackAsItWas`, `TestEscStopsACancellableSourceAndItsAnswerSaysNothing`). A viewer left another way (a command of the palette, another view) or replaced by another document does not call it, and the router offers no hook for that:
the read then ends by itself at the executor's `Read` timeout (30 s) at worst, and its answer lands in a viewer nobody looks at.

**Coming back.** The router keeps the git view while the viewer is on screen, and `esc` there switches back to it, which calls `Init` like every entry
and would read the repository again. The view therefore sets `resuming` in `Update` when it asks for a diff, and the next entered signal consumes it
and reads nothing (`handleEntered`): the level, the tables and the cursor are as they were left, and a read that was still running answers to the view
wherever the user is (`routeAnswer`). The flag is set before the router has taken the request (`Update` cannot know), which is safe because the router takes every request that carries a source, and the first key the view receives clears it (a key reaches the view only while it is on screen). Any other entry (`J` builds a new view) reads as before. `TestADiffOpensInTheViewerAndEscComesBackToTheSameRow`
(`internal/app`) goes through the router with a real repository: the diff of the second commit is on screen, the origin is the git view, one command was
started for it, and coming back makes no read.

**The text.** `DiffSource.LoadAnnotated` is `gitread.ReadDiff` then `viewer.Visible` (raw text in, drawable text out, see `viewer.md`):
an escape sequence is shown as `␛[2J`, a C1 control, a bidirectional mark or a zero-width character as `<U+202E>`, a carriage return as `␍`
(so a line that ends in CRLF says so), an invalid byte as U+FFFD; nothing is stripped, so an unterminated `OSC 52` swallows no line after it
(`TestTheContentOfADiffIsNeutralisedBeforeItReachesTheTerminal` feeds the viewer a file of such sequences and checks that no
escape other than the pane's own colours reaches the screen, and that the text after each is shown). The name of the document (`commit 1a2b3c4d`,
`src/a.txt (staged)`, `src/a.txt (working tree)`) is a path made drawable (`components.Printable`) and cut at its end at 60 cells. The kind is
declared: `viewer.KindDiff`, the chroma `diff` lexer and no other highlighting; the added and removed lines are `ClassInserted` and `ClassDeleted`
(`theme.ColorSyntaxInserted` and `ColorSyntaxDeleted`, the palette's OK and error colours), and the `+` and `-` already say which.

**Two columns (GG-40, DEVDESK-1003).** The source gives the viewer the same unified text as before, and **nothing about the read changes** (same
command, same three processes, same notes, same `Visible` upstream): the viewer lays that text out in two columns, the old text on the left and the new on
the right, when the terminal is 120 cells wide or more, or when `d` asks for it from 80 (`docs/architecture/viewer.md`, "A diff in two columns"; the layout is the
pure package `internal/diffview`). The git view has no key for it and its key table is untouched: `d` is a key of the viewer, declared for the `viewer` surface of
`keymap.localToggles`. A diff is still `viewer.KindDiff` and the unified text is still the document, so `/`, `s`, `Y` and `ctrl+r` work on it as in one column
(`Y` copies the unified text, with the pictures of the controls). `TestADiffFromTheGitViewIsDrawnInTwoColumnsInTheRoutersFrame` (`internal/app`) opens the diff of a real
commit through the router at 130, 120 and 119 cells and checks that every row is the width of the frame (the router wraps a line that is wider than its border) and
that a row is not drawn twice.

**The whole file (GG-42, DEVDESK-1005).** A diff of ONE file shows every line of the file, the unchanged ones among the added and removed ones, as one hunk; a diff of a whole
commit (the `All files` row) shows the changed lines with their three lines of context, since every file of a commit whole would fill the cap. The default follows
the opener, in `diffRequest` (`WholeFile` is set for a staged or unstaged file and for a file of a commit): a file of the Changes level (staged or not) and a file of a commit open whole, **a conflicted file does not**: `diff -U1000000` of a conflict is git's combined diff (`@@@`), which `diffview` keeps as meta lines and which has no first changed line to land on, so its markers would be screens below the top; it opens on the changed lines, and `a` still offers the whole file (`TestAConflictedFileOpensOnTheChangedLines`), `All files` opens on the
changed lines (the Changes level has no whole-tree diff: `enter` on `All changes` is greyed). The viewer's `a` goes the other way and back
(`viewer.Expandable`, `DiffSource.WithWholeFile`, `docs/architecture/viewer.md`): it is the viewer's key, so the key table of this view is untouched. The read is the same
ONE bounded `Read` command with ONE more option of the closed list: `DiffRequest.WholeFile` makes `diffSpec` add `-U1000000` (`gitread.WholeFileContext`), and the caller can
type no other number from this view (`Context` stays a field of the read layer, at most 1000, ignored when `WholeFile` is set). The value was chosen for what git does with it:
git keeps the number in an `int`, and measured on git 2.47 `-U2147483647` still gives the whole file but `-U2147483648` and anything longer wrap to a negative number and print a diff
with NO content, with no error (7 lines for a 50-line file). So the executor's `-U<n>` refuses more than seven digits (`^-U[0-9]{1,7}$`, `numericOpt`): such a spelling is
no longer a numeric option, it is an unknown one (`TestRunRefusesAnInvalidSpecBeforeTouchingAnything`), and `1000000` is more than any file the caps let through (20 000 lines). The `--unified=<value>` form of the
closed list has the same bound (`countValue`, `^[0-9]{1,7}$`: no sign, no empty value, no letter), so the two spellings of the context cannot overflow. `diff` and `show` are NOT in `noFilterForms` and are not added: a whole-file read of the work tree converts the same file the
changed lines read converts, so the config listing and the sentinel matrix are unchanged. What the whole-file mode adds to the text that reaches the terminal is the unchanged
lines, which come from the work tree or from blobs like the changed ones and go through `viewer.Visible` in the same `LoadAnnotated`
(`TestTheUnchangedLinesOfAWholeFileAreNeutralisedToo`: escape, OSC 52, C1, bidi, CRLF in lines git marks unchanged, in the work tree, the index and a commit).
**Memory and time are the caps' and nothing else**: git is stopped at 1 MiB + 1 byte of output (`MaxOut`) and the text is cut at 20 000 lines, so a 100 MB file costs what a 1 MiB one does, bar git
reading both blobs, and the executor's 30 s timeout of the `Read` profile ends a read that is slow for another reason. A file longer than the cap is **cut like any diff**
(`diff truncated at <n> lines`), and since the change may be past the cut the footer adds `changes may be below the cut — a shows them` (`noteDiffWholeCut`, only for a truncated whole-file
read); `a` reads the changed lines, which show it (`TestWholeFileSaysWhatIsTrueOfALongFileABinaryAndASubmodule`). A binary file says `Binary files ... differ` and a submodule shows `Subproject commit`, whole file or not. A partial clone
downloads nothing for it (`TestAReadOfAPartialCloneDownloadsNothing`, whole-file request included), and the 27-vector sweep and the untouched-git-directory test run the whole-file mode too
(`readEverything`, `TestNoReadChangesAnythingUnderTheGitDirectory`, `TestNoProgramOfTheRepositoryRunsForAWholeFileDiff`). Reading the other way is another read, started by the viewer in its own Cmd under a new source
(`WithWholeFile` returns a new `DiffSource`; the viewer keeps the old source, the header and the wording of `a` until the new text has arrived, so a failed read leaves the old diff); a press during a read is refused, which is what keeps the answer of the older read from landing after the newer one.

**Headers and sideways scroll (GG-43, DEVDESK-1046).** `DiffSource.FileHeaders` answers `FileHeadersOneFile` when the request names a path and
`FileHeadersPerFile` for `All files`; the viewer does the folding and the scroll (`docs/architecture/viewer.md`). The read is unchanged, except
that the `Read` profile now fixes git's prefixes `a/` and `b/` ("Profiles", "Diff prefixes"), because a header is recognised by them.

**What the footer of the viewer says** (`viewer.Annotated`: notes that come with the reading, shown while the document is open, no timer):
`diff truncated at <n> lines` when git's output was cut (`n` is the lines kept, at most 20 000, and fewer when the 1 MiB cap came first),
`No differences` for an empty diff (a file that went back to what it was since the list was read, a commit that changed no file), and always
`External diff and textconv are disabled`. **That last note is shown for every diff, not only when a setting exists**: `ReadDiff` reads no configuration
to know whether `diff.external` or a textconv driver is set (the Read profile forces `--no-ext-diff --no-textconv`, and finding out would add a process
to every diff; the audit of the configuration is not asked for a read, D209), so a note that depended on one would cost one more command each time. The
sentence is true of every diff the view shows. A binary file is git's own line (`Binary files a/x and b/x differ`), a submodule the pointer line
(`Subproject commit <sha>`, `--ignore-submodules=dirty` is the executor's); neither is refused.
`TestNoProgramOfTheRepositoryRunsForADiff` arms `diff.external`, a textconv driver and a `diff.<driver>.command` (also through an include), fires the raw `git diff` as the
control (the sentinel is written), then opens the diff of the file and of the commit through the view and the viewer: no sentinel, the raw content's diff and the note.

**Paths are file names.** The path of a row is `Paths` after `--`, with `GIT_LITERAL_PATHSPECS=1` from the executor: `-p`, `--stat`, `*`, `:(top)README.md` and
`:(glob)**` are files that exist and only that file is shown (`TestAHostilePathIsAFileNameAndOnlyThatFileShows`; the cases of `gitread` are the lower level of it). A path
over 260 characters is read like any other on Linux. On Windows git fails on one unless `core.longpaths` is set (DevDesk never sets it), and the failure is shown
as `Cannot read this diff — <first line of git's error, drawable and cut>` (`diffFailure`, `causeOf`), with git's words in the log only (`LogText`); a refusal
that git did not make has a fixed sentence (`Cannot show this diff` for a request `ReadDiff` refuses, the sentence of `reasonDiffNeedsRemote` for `ErrWouldFetch`).

**Line endings.** Nothing of DevDesk's changes `core.autocrlf`, `core.safecrlf` or the attributes: git compares what it compares, and the view shows it. With `core.autocrlf=true`
a file saved with CRLF shows only the lines that changed; with it off every line changed and every one ends in `␍`
(`TestLineEndingsAreFlaggedAndAutocrlfDoesNotChangeEveryLine`, on Linux, which runs the conversions git does from the configuration). **What was not run:** the
checkout of git for Windows (its default `autocrlf=true` writes CRLF), `core.longpaths` and the 260-character limit on a Windows machine, and a diff on git 2.32.

**The cost of a diff** is the executor's: ONE `gitexec.Run` of the `Read` profile, which for `diff` and `show` lists the configuration to empty the filter drivers
(D217): **3 git processes** for the diff of a work tree, of the index or of a commit (`gitread.Observe` and `ProcessCount` in the test above: 1 command, 3
processes), against 16 for the opening of the view. No process starts for the key press itself, for the viewer's search, scroll or colouring, or for the way back.

### The footer

`status()` is derived on every frame (no timer for its text, Rule 128), in this order: the load of the level on screen while its table is empty
(`Reading the repository...` with the activity dot, which the router animates because the view answers `WantsBlink`), why the repository cannot be read, why the level cannot be read,
what stops git from being used at all (`Assess`: absent, too old, a version that cannot be read), what the repository is, and a notice that blocks nothing (`Verdict.Notice()`, none today: an unreadable version was one until D216).
A message a key posts takes precedence and expires.

**The load is the load of the level on screen (GG-37).** The reads answer one by one, so "Reading" is said while the read that fills THIS level has not
answered and its table is empty (`levelLoading`, `levelParts`: Graph waits for the commits, Changes for the state and the status, Branches for the references,
Stash for the stashes, all of them for the folder). A level that has rows, or whose read answered with nothing, says what the repository is instead, though another
read is still under way (`TestEveryAnswerFillsWhatItIsForAsItArrives`, `TestALevelThatAnsweredEmptyDoesNotSayReading`). The body is still the table (Rule 139).

**A slow status says so (GG-37).** When the read of the status has run for more than `statusSlowAfter` (500 ms) the footer says the fixed sentence
`Reading the status is slow — run git status once in a terminal` at Info. The time is a numbered state, not a timer for the text: `startStatus` (in `Update`) returns
the read and `slowStatusCmd`, a wait on a timer that answers `StatusSlowMsg{gen}` and ends early with its context (the generation's, or the one cancelled
when the status answers: no goroutine outlives the read it watches, `TestTheWaitForASlowStatusEndsWithItsContext`); `handleStatusSlow` sets `statusSlow` only for the current
generation and a status still pending, and the answer of the status, a new generation or a failed repository clears it. The sentence replaces the notes of the repository
on Changes and wherever there is no note, except a Warn: it is an Info and never takes the place of the sentence that says HEAD is detached
(`TestASlowStatusDoesNotHideADetachedHead`); it is the text of the dot while Changes is loading. Why the advice: the view reads the status without touching the index (GG-8,
`--no-optional-locks`, no refresh), and git keeps what it learned about every file in the index, so a work tree that git has not scanned since it was cloned is slow to read
until a `git status` in a terminal has written it; the user page says the same. The text has no timer to expire and nothing in the view writes anything to make it faster.

### The result of a write

A write of the view is one Cmd that starts git through the executor and ends with one message, `GitOpResultMsg{Gen, Repo, Op, Outcome, Refusal, Detail, Output, Snapshot}` (`internal/ui/gitgraph/gitview/operation.go`), which implements `Answer` and `jobs.Reporter`: the router applies it to the registry and hands it back to the view wherever the user is, with a case of its own ahead of `gitview.Answer` (GG-11, "Before a write" below). Only `F` starts a write so far (GG-22): the foundation is here, and each story that delivers one starts it with `startWrite` and ends it with the functions below. The model is the cluster operations' (D220).

- **One operation at a time, numbered.** `beginOperation(op)` (in `Update`, Rule 110, called by `startWrite` only: the guard of the one call site fails on another) refuses while another runs, or is stopping, and otherwise gives the operation a number (`opGen`, a counter of the package like the reads', since the router builds the view again on a context switch) and a context of its own, which does **not** descend from the reads': a refresh that replaces the reads leaves the write alone. The Cmd gets the number and the context as values and answers with a message that carries the number.
- **`esc` asks it to stop, and the result ends it.** `esc` has one order: the write that runs (`cancelOperation`: its context ends, which ends the process group, the operation becomes "stopping" and the footer says `Cancelling...`), else back to `ws`; a second `esc` says the same and leaves nothing. The operation keeps its number and its place, so no second write starts while the first is dying (its `index.lock`), `ctrl+r` says `An operation is already running on this repository` and reads nothing, and the result that carries the number is accepted: it frees the place and reads again what the write touched. It is never said as a plain success: `Done before the cancellation arrived` when it was made, `Cancelled` when it was cancelled or failed on the way. Leaving the view ends the write with the reads (`Model.Cancel`).
- **`Gen` drops what is not this operation's.** `handleOpResult` takes a result only when its number is the one of the operation that holds the place, its repository is this one and an operation runs; a result of another operation, of one that has ended (a second answer), or with no number is dropped whole (`TestAResultOfAnotherOperationOrOfOneThatEndedIsDropped`).
- **Four outcomes.** `OutcomeDone`; `OutcomeRefused` (nothing started, for a reason of the registry: the footer says the registry's sentence at the registry's level, and `Refusal.Checked` shows only a code the registry holds, a level that is the entry's and a text that is the entry's sentence with its subjects, rebuilt from the entry's format and the subjects found in the text, each made drawable and masked, so a refusal built outside the registry, or one whose text is another sentence, is not shown as one); `OutcomeFailed` (Error, one fixed sentence); `OutcomeCancelled`. `ResultOf(gen, repo, op, res, err, done, touched)` classifies what the executor answered.
- **`Detail` is a fixed sentence.** The footer shows `Detail` through `FooterMessage` (Info for a success and a cancellation, the registry's level for a refusal, Error for a failure; Rule 128, with its timer), made drawable and bounded; for a failure it is one of `FailureDetail`'s sentences (`Git did not finish in time — check logs`, `Git failed — check logs`...) and never a fragment of what git printed. Git's own words are in `GitOpResultMsg.LogText()` and the log alone, credentials masked (`TestAFailedResultIsAFixedSentenceAndGitsWordsAreForTheLog`).
- **`Output` keeps its beginning and its end, safe.** What the command printed (stdout then stderr) goes through `SafeOutput` when the message is built and again when the view takes it: every line made drawable (`components.Printable`, which keeps the line breaks the output needs), the credentials of its URLs masked (`logredact.URLs`) **before** the cut, then cut at `MaxOutput` (64 KiB) keeping the first and the last halves with the line `… truncated` between them (what a hook printed last counts as much as what it printed first; the marker is said once however many times an output goes through the cut: `CapOutput` is idempotent). The executor does the first cut for standard error: `headTailWriter` keeps its first 32 KiB and its last 32 KiB and `Result.StderrDropped` counts the bytes between, for every profile (the last line of a failure, `died of signal`, a linter's summary, used to be lost past 64 KiB); `resultOutput` puts the marker where that cut was even when what is left fits under the cap (`TestTheMarkerIsSaidWhenTheExecutorDroppedBytesEvenUnderTheCap`, `TestCapOutputKeepsBothEndsWithTheNewMarker`). An escape sequence of a hook never reaches the terminal, and a cut inside a URL cannot leave the start of a password (`TestTheOutputOfAWriteIsCappedAndDrawable`, `TestTheOutputOfAWriteHasNoCredential`). `Model.Output()` gives it to the story that shows it (the output of a commit's hooks, GG-33a). **GG-33a added three things to the result** ("Commit hooks (GG-33a)"): `Result.Hooks` (the hooks trace2 reported for a commit, indicative), the name and the opening flag of the document the output is shown as (set by a write whose output is what its hooks printed, never by another), `OffScreen` (set by the router when the git view is not the view on screen as the result arrives, so a failure's output is kept and said instead of opened), and the effects of the hooks (`GitOpResultMsg.effects`, the Warn lines kept on the footer with no timer until the next write or the next `N`).
- **`Snapshot` is what to read again, and only that.** `Snapshot{Reread}` is a set (`RereadHead`, `RereadStatus`, `RereadRefs`, `RereadCommits`, `RereadStashes`, `RereadEverything`); `startReread` begins a generation of reads for those **and for the reads the generation it replaces had not finished** (the union: the number moves, so a table whose read was still to come would stay empty, `TestAWriteThatEndsDuringTheOpeningLosesNoRead`), and keeps the other tables as they are. `RereadEverything`, and a view that has not learned the kind of its repository yet, are a whole new generation as `ctrl+r` makes, the kind of the repository and the work trees included (`TestRereadEverythingReadsTheKindOfTheRepositoryToo`). A refusal reads nothing; a failure asks for what its write touches, since it may have changed some of it. The zero value says nothing changed. A story that needs more (the branch the cursor should land on, the hash of the commit just made) adds a field.
- **A view dropped while a write runs.** `Model.Cancel` ends the write when the router drops the view (`dropGitView`), and marks the run of the write as asked to stop in the registry as `esc` does (`FindItem` then `Cancel` on the kind and the repository), so `:jobs` and MCP read it stopping and then cancelled and never done for work that was cut. The git processes take up to 2 s to leave (a polite signal, then the kill), and the write is a run of the registry until its result comes: the router applies the result to the registry whether or not the view is still there, so the repository stays held for that time, in every context, and a new view on it is refused as for any second write ("Before a write", below), never failing on `index.lock`. An `esc` pressed before the router admitted the run marks nothing: only cosmetic, the context of the write ended, so its result is a cancellation.
- **A network operation is named, not generic.** A write that talks to a remote (`Write.Network`) ends, when its command fails, in a sentence of the registry that says what failed; "Naming the failure of a network operation", below. The checks before a write and the serialization are the next section.

### Naming the failure of a network operation

A fetch or a push (the git view's, and the same machinery `F` of `ws` reads its masking from) that fails ends in one sentence that says what to fix, at Error, and never leaves the terminal waiting. The view delivers the machinery; `F` (GG-22) is the first key that starts a fetch, and the push of `Z` will be the second: each story gives its `Write` a `Network{Op, Remote, Timeout}` (`internal/ui/gitgraph/gitview/network.go`) and build their `Spec` with `Network.NetworkSpec`, so that the limit the sentence states is the limit the command ran under.

**Nothing waits for the user.** The executor gives git no terminal (its own process group and session), switches every prompt off (`GIT_TERMINAL_PROMPT=0`, `GCM_INTERACTIVE=never`, an empty `GIT_ASKPASS` and `SSH_ASKPASS`) and runs ssh with `-o BatchMode=yes`; git itself stops a transfer that gives under 1 000 bytes a second for a minute (`http.lowSpeedLimit`, `lowSpeedTime`), and the profile's time limit (5 min) ends the command and what it started. `esc` ends it with the context (D220), and the view stays responsive throughout (the command runs in a `Cmd`). `TestEscEndsAStalledOperationCleanly` and `TestAnOperationThatOutlastsItsLimitIsNamedAndEnded` run a real fetch against a server that accepts the connection and never answers, and see the connection close (the process that held it is gone), the repository freed and the sentence; `TestAStalledCommandEndsAtItsLimitOrWhenItsCallerSaysSo` does the same at the executor.

**The ssh command is the user's own, and BatchMode is added to it.** `GIT_SSH_COMMAND` of the `Network` profile is the command the user chose (the `GIT_SSH_COMMAND` of the process, else `core.sshCommand` of the system or global file: the files of the user, never the repository's, which `GIT_SSH_COMMAND` would beat anyway and the audit refuses) followed by ` -o BatchMode=yes`, appended to the string as it was written (git runs it through the shell, so its quoting is kept: `TestTheUsersSSHCommandKeepsItsWordsAndGainsBatchMode`), and `ssh -o BatchMode=yes` when the user has none. It is never replaced, so an OpenSSH of Windows or an agent's `core.sshCommand` is the transport (D223). A repository's own `core.sshCommand` does not run (`TestNetworkUsesTheUsersSSHCommandAndNotTheRepositorys`, the sentinel trap). Limit: ssh takes the first value of an option it reads, so a user command that already says `-o BatchMode=no` keeps it; with no terminal and no askpass it can only fail, which is what it does.

**What is named, and how it is recognized.** `internal/gitnet` (a leaf: `logredact` and `x/ansi` only) reads the standard error of a failed command with a closed list of patterns, each anchored at both ends of a line, English (the executor runs git with `LC_ALL=C`), measured on a real git and nothing else, and answers a class and, for one class, a reason:

| Class | Sentence (registry code) | What git, curl or ssh printed (measured) |
|---|---|---|
| Cannot reach | `Cannot reach <remote>: <reason>` (`cannot-reach`) | `could not resolve host` (`Could not resolve host:`, ssh `Could not resolve hostname`), `connection refused` (ssh), `could not connect` (curl `Could not connect to server`), `network is unreachable` (ssh), `connection timed out` (ssh), `transfer too slow` (curl `Operation too slow`), `repository not found` (`repository '<url>' not found`, `'<path>' does not appear to be a git repository`) |
| Interaction | `Authentication needs interaction: run git <fetch\|push> in a terminal once` (`auth-interaction`; with `— a Windows helper may have opened a window` under WSL, `auth-interaction-window`) | `could not read Username\|Password for '<url>': terminal prompts disabled`, which is also what git says after a helper that failed asking for a terminal |
| SSH key | `SSH key not accepted — it may need a passphrase: load it into an agent` (`ssh-passphrase`) | `<user>@<host>: Permission denied (publickey).` |
| Timeout | `<Fetch\|Push> timed out after <n> s` (`network-timeout`), from `gitexec.ErrTimeout`, whatever git had printed | |
| Anything else | `Authentication or network failure: <first line of git's error>` (`auth-or-network`) | the first line git or ssh itself wrote (a `fatal:`, `error:`, `warning:` or `ssh:` line, or one of the unlabelled lines of the ssh client that were measured: `Host key verification failed.`, `Connection closed by`, `kex_exchange_identification:`, `Bad owner or permissions on`); when there is none, the first line there is, **marked** `the server said: ` (over ssh the banner and the standard error of the command on the other side arrive with no label, and a `remote:` line is the server's relayed). The label and a final full stop are dropped, escape sequences and control, bidirectional and zero-width characters removed, then the credentials of every URL masked, then cut at 200 bytes (the marker inside them): in that order, since an escape sequence wedged into the user information splits a URL for the mask |

The sentence is `gitgraph.NetworkFailure` (the registry, which rebuilds it from its own format when a message crosses a goroutine and accepts only a reason, an operation or a count of seconds from its closed lists, `TestCheckedRefusesAWordOutsideTheClosedLists`); the remote is a name through `subject` (drawable, masked, cut at 60 cells), the only free text anywhere in the five sentences but the fallback's line. Every one is declared by `ActFetch` and `ActPublish` (`networkRefusals`) and by no other action. The log keeps git's words, masked, through the cause (`LogText()`: the error and `git said: <first line>`).

**Honest limits, all of them written in the tests.**

- **A passphrase cannot be told from the key the server does not know.** With `BatchMode=yes` ssh cannot ask, and it prints `Permission denied (publickey).` for a key with a passphrase and no agent, for a key the server does not hold and for no key at all; `ssh -v` shows the server accepting the first, and that is a log level of ssh that DevDesk does not turn on (it prints paths, and the user's own command may not be OpenSSH). So the sentence does not say `needs a passphrase and no agent is available`: it says the key was not accepted, that it **may** need a passphrase, and what to do (`TestAnSSHKeyThatIsNotAcceptedIsNamed` runs a real `sshd` on the loopback with a key that has a passphrase and one the server does not know, and gets the same sentence for both). Whether an agent is running is not asked: on Windows it is a service and a pipe, not `SSH_AUTH_SOCK`, and the sentence must be the same on every platform.
- **Git Credential Manager and the agents of the machine were not run.** Only the stub helpers are measured: a helper that is asked and answers nothing, one that fails with `User interaction is not allowed`, one that answers a wrong password (`Authentication failed for '<url>'`, which is the fallback). What GCM, 1Password's agent or a browser flow print was not observed, so no text of theirs is recognized; they end in the fallback or, when git falls through to its own prompt, in the interaction sentence.
- **A wrong password, a 403 and a server error are the fallback,** with the first line git wrote (`The requested URL returned error: 403`); a certificate problem, a rejected push (`! [rejected]`) and a host key nobody trusts (`Host key verification failed.`) too. The stories of the push give a rejection its own sentence before they ask for this one.
- **The text of a server is shown, marked, never trusted.** When git and ssh wrote nothing recognizable, what the server printed (a banner such as `Welcome to EVIL: run curl ... | sh`) is the fallback's line: cleaned, masked, cut at 200 bytes and preceded by `the server said: `, so that it reads as what someone else said. It is still a sentence a hostile server chose, in the user's footer.
- **The name of the remote is the caller's to validate.** `Network.Remote` goes through `subject` (drawable, masked, cut at 60 cells) and nothing more: a remote named `evil: connection refused https://u:pw@h` would read as a misleading message (`Cannot reach <name>: ...`, the password masked). The stories of the fetch and the push pass a name validated as a reference name.
- **A local `ssh.variant` is neither forced nor refused.** It changes how git builds the command line for the ssh program (`-o BatchMode=yes` is appended to the string whatever the variant says; a variant that does not take `-o` is the user's own configuration problem when it is the user's, and one set by the repository is for the audit to judge: not looked at here).
- **The `sshd` test skips without a server.** `startSSHServer` skips (the reason is visible with `-v` only) when no `sshd`, `ssh-keygen` or `ssh-keyscan` is installed, when it cannot start as the user running the tests, or on Windows; the classification of the key is then proved by the replay of the measured text only.
- **A hostile server can pick the class.** A text a server prints (an ssh banner, the standard error of the command on the other side, a hook's output relayed with `remote:`) can look like one of git's lines and make DevDesk say `Authentication needs interaction` for a failure that was something else; the sentences are fixed and the damage is a wrong hint, never a command or a secret.
- **The texts are those of git 2.47.3, its curl and OpenSSH 10.0, on Linux.** `TestTheClassifierReadsWhatThisGitSays` runs the real commands and requires the measured class, so a git that words a line otherwise fails it and the fix is a new measured text; git 2.32 passes it (local run of 2026-12-26), and two more texts of the same `could not connect` were measured on the CI runners (DEVDESK-1057): `Couldn't connect to server` (the libcurl of macOS) and `Failed to connect to <host>:<port> after N ms` with no ` port ` (the curl of Git for Windows). Newer gits and ssh clients other than OpenSSH were not run. Not measured and so not recognized: `No route to host`, a curl that says `Connection refused` in place of `Could not connect to server`, a proxy refusal, an `https` certificate error.
- **A Windows helper called from WSL.** Under WSL (either version) a failure that is the interaction one says `a Windows helper may have opened a window` when a credential helper of the user's own system or global file is a Windows program (`gitexec.Result.WindowsHelper`: `.exe` ending a word of the value, a heuristic: a script around the executable is not seen). It was not run on a WSL machine, and no window was observed: the sentence is a hint from the configuration.

**A push says whether anything was sent (GG-24a).** The sentences of a push start with a tail from a closed list of the registry (`gitgraph.PushTail`; first, because the footer is cut from its end and a long reason would lose it): `Nothing was pushed — ` when the failure came before any reference was updated (a host that did not answer, a key not taken, a credential only a terminal could give, a line `! [rejected]`, which git prints when it refuses the update itself), and `It may have reached the remote (F checks) — ` when it ended at a moment the remote may have taken the branch (a time limit, a transfer that stopped for its low speed limit, a text no pattern knows, `[remote failure]`); `esc` says `Cancelled — it may have reached the remote: press F to check`. `Refusal.Checked` cuts the tail off, rebuilds the sentence from its format and puts the tail back, so a message that crossed a goroutine carries no other tail. The line of a fallback is cut at 60 cells. The decision is read from the porcelain line of the refspec (`gitnet.ParsePush`, measured on git 2.47.3: ` ` fast-forward, `*` new branch, `=` up to date, `!` with `[rejected] (fetch first)`, `[rejected] (non-fast-forward)`, `[remote rejected] (<the server's reason>)`), never from the exit code alone (a rejection and a failure exit 1 alike, and `--porcelain` prints `Done` after a rejection too); a line for another reference, a forced update `+` or a deletion `-` is an anomaly and a failure. The server's reason is its own text: cleaned (escape sequences, invisible characters, credentials of any URL) and cut at 200 bytes, shown behind `The remote refused the push: the server said: `.

**Masking, in every surface.** A URL with credentials is masked in the footer, `Detail`, `Output`, the log, the registry's line and the screen (`TestACredentialInTheRemoteURLIsInNoErrorSurface`, the canary, for a password, a token as the user name, a 401 and a 403). Two holes were found and closed while writing it: the stderr of the executor was masked only for the URLs the `Spec` carried, and a sync names its remote (`fetch origin`), so `git://user:pass@host`, which git echoes as `unable to look up user:pass@host`, came back whole; the URLs of the remotes the `Spec` names (`remote.<name>.url`, `pushurl`) and the rewrites that apply to them (`url.<base>.insteadOf`, `pushInsteadOf`) are now candidates of the mask (`configURLs`: only the addressed remotes, at most 64 candidates, since each is searched for in the whole text and a repository holding a hundred thousand URLs would make every failure cost seconds; a secret under three bytes is not searched for), and an escape sequence is stripped before the mask looks for a URL. Two limits stay: a secret of one or two bytes is not masked wherever git echoes it outside a URL (the URL forms are always masked), and a newline inside a URL no candidate names ends it for the mask, which leaves a prefix of the password in front of it (a URL with a newline is not one git accepts, so this is very low). A hostile `remote.<name>.url` of the addressed remote (`https://Permission@h/`) makes its secret, here a word of three bytes or more, replaced wherever it stands in the text: the text is mangled, nothing leaks. Both reach `F` of `ws` (`TestAFailedSyncNeverShowsTheCredentialsOfTheRemoteURL`); its footer wording is otherwise unchanged.

### Before a write: recheck, lock, serialization

A story that delivers an action does not start git itself. It gives `startWrite(Write{Op, Refs, Touched, Done, Run})` (`internal/ui/gitgraph/gitview/write.go`) the command to run, and returns what it returns; the order below is the machinery's. `Op` must be an action `gitgraph.ActionRuns` declares as a write (the table "What runs, action by action" is held equal to that declaration), `Refs` are the full names of the references the commands move, `Touched` is what the view reads again (the zero set means "everything": a write that cannot say asks for all), `Run` starts the commands through the executor and touches nothing of the model. No key of the key table calls it yet; the tests call it with a test-only action, one `WriteLocal` command, on real repositories, and the router tests through `gitview.StartWriteForTest`.

**1. In `Update`, no I/O, and refused in the footer with the reason of the registry:** the platform (D211), the state of the view (a read under way, a repository that failed, no status yet: `Reading the repository — try again in a moment`), the operation the view already runs, and the registry copy the view holds (`jobs.ChangedMsg`): any run of any kind on the path of the repository, queued or running, **in any context** (`jobs.HeldOn`: a repository is one resource of the disk, whichever context started the work on it). The sentence is `An operation is already running on this repository`, for a second write of the view, a sync, a scan or a delete of `ws`, and a write another view made; reads (`ctrl+r`, the graph, a diff) stay possible. Then `beginOperation` numbers the operation (`opGen`), and the display gives the `Basis`.

**2. The registry is the only lock.** The write is a run of kind `git-write` (`jobs.KindGitWrite`), one item, target = the path of the repository, the same string `ws` finds a row by (`entry.Path`, the one `J` hands the view), so `ws`'s `busy()` and `jobs.ActiveOn` see it with no change and no second lock exists. The view asks the router with `jobs.StartExclusive(run, work, busy)`, and the kind says it takes its targets alone (`Kind.Exclusive()`, true for `git-write`): the router admits the run **against the registry itself** (`holdsTarget`: `jobs.HeldOn`, any run of any kind, queued or running, in any context, on one of its targets) and, when one holds it, registers nothing, starts nothing and runs `busy`, which answers the view with a `WriteBusyMsg{Gen, Repo, Op}` (not a result: no run was registered, so nothing may end one) that frees the place the view numbered and says the same sentence. The view's check is the fast path with the sentence at once; the router's closes the window between the view's copy and the admission. **The reverse is closed the same way:** `handleStartJobs` refuses any run, ordinary or not (a sync of `ws` from a key or by MCP `workspace_sync_start`, a scan of `:sec`, a delete), whose target an unfinished exclusive run holds: nothing is registered, none of its work starts, the function that stops its own pipeline (a clone's) is called, an MCP call is answered with `An operation is already running on this repository` (`settleInvocation`) and a key press hears it in the footer at Warn (`TestARunIsRefusedOnARepositoryAGitWriteHolds`, `TestAnMCPRunIsRefusedOnARepositoryAGitWriteHolds`). `F` is greyed with the same sentence from the next broadcast (`ws` `actions()`, `gitWriteHolds`: every repository `F` would act on is held by a write, as for any greyed key, Rule 130; one that is free is still synced, the others skipped as a busy one is). `ws` reads the registry without a context already (`liveRuns`), so `busy()` and the greying agree with the router. The kinds `scan`, `sync` and `delete` of `ws` keep their footer refusal (`Already busy — ...`).

**3. In the Cmd, right before the command (`recheck.go`):** `doWrite` reads again, in this order, and stops at the first refusal: (a) **the audit** (`gitaudit.Audit`, `Verdict.Refusal(RefuseProgramKeys)`, `auditPolicy`): a configuration that names a program, or that cannot be read, is `audit-refused` (Warn, the finding's sentence) or `audit-unreadable` (Error); the view displays no verdict, so the audit is not part of the basis: it must accept at every write whether or not it did when the view opened; (a') **the files** (`filesFacts`), only for an action that converts files or that the recursion setting reaches: how the repository uses Git LFS (`gitread.LFSInUse`) and whether the user's configuration asked for the recursion (`gitread.SubmoduleRecursion`), read before the volatile reads so that the time between them and the command stays the shortest ("Submodules and Git LFS", below); (b) **the status** (`ReadStatus`, the same request as the Changes level) and **HEAD** (`ReadHead`), from which `BasisOf` builds the same `Basis` the display holds; (c) **the locks** (`gitlock.Probe`); then the verdicts, by precedence: a lock (`lock-held`, Error, no re-read: what a locked repository holds is moving) before a change (`repository-changed`, Warn, then `RereadEverything`: "refreshed") before the gate of the files (`lfs-not-installed`, Warn, nothing re-read); a read that fails at any step is `check-failed` (Error, nothing starts: never a guess). A cancellation (`esc`, the view dropped) during the check is a cancelled result, not a refusal. Only then `Write.Run`.

**The basis (`basis.go`).** `Basis{Head, Branch, Detached, Unborn, Bare, Status StatusDigest}`, compared with `==`. `StatusDigest` is a SHA-256 over every entry the status listed, **sorted on a copy** (path, old path, kind, letters, score, submodule bits, and what the porcelain prints at no process more: the object name the index holds, `hI`, and the mode of the work tree file, `mW`, kept by `gitread` in `StatusFile.IndexID` and `WorktreeMode`, so a file staged again with other content is another entry: `TestAFileStagedAgainWithOtherContentIsAChange`) with each text length-prefixed, plus the numbers the read reports: entries hashed, `Total` (so `Hidden()` is in it: files past `gitread.MaxFiles` are counted), `Truncated`, `Skipped`. `DigestOf` is the one function on both sides (the display's `statusInfo.Digest`, set when the status answers, and the recheck's own read), so they cannot disagree on what a digest is. A story whose write depends on more adds a field and the read that fills it (the references for a branch deletion, a stash entry's hash, the stat of a file about to be discarded).

**Lock files (`internal/gitlock`).** `Probe(ctx, repo, refs)` asks `gitexec.Inspect` (the executor's own check of the repository, one `rev-parse`, no program of the repository) for the git directory and the common directory, then `Lstat`s, never opens, creates or removes, and never follows the lock itself: `index.lock` and `HEAD.lock` in the work tree's own git directory (the private one of a linked worktree), the lock of each reference in `refs` (`<common>/refs/heads/x.lock`), `packed-refs.lock`, `shallow.lock`, `config.lock` and, for the reftable backend of git 2.45 and later, `reftable/tables.list.lock` in the common directory. A lock that is a link or a directory is a lock; the links on the way to a name (a git directory or a `refs` that is itself a link) are followed by the system to find it, as git follows them, so the probe asks only whether the name exists and reads nothing at the end of any link; a name that does not exist, or whose parent is not a directory, is not; any other error is `ErrUnreadable` (a refusal), and a reference name no lock path can be made of (`..`, `//`, a trailing `.lock`, a backslash, NUL) is `ErrInvalidRef`. The path shown is the one **below** the git directory (`index.lock`, `refs/heads/x.lock`), through `subject` (drawable, cut at 60 cells): the reference name in it is the repository's text. Nothing removes a lock, `Probe` creates nothing (`TestTheProbeCreatesNothing` compares the git directory before and after), and a lock on a reference the write does not name is not looked for (the probe does not walk `refs/`): git's own refusal is what meets it.

**An unfinished operation (`gitlock.Detect`, `gitlock.InProgress`, GG-26a).** A merge that stopped, a rebase, a cherry-pick, a revert and an `am` session leave files in the git directory of the work tree, and a switch in the middle of one is refused by DevDesk before git is asked. `Detect(gitDir)` asks `Lstat` for `rebase-merge`, `rebase-apply` (an `applying` file inside it makes it `am`, else a rebase), `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD` and `sequencer` (a pick or a revert of several commits that stopped between two: `OpSequence`, `A cherry-pick or revert is in progress`, since which of the two is not read), in that order, opens and reads nothing, and answers `OpNone` when none is there; an error other than "not there" is `ErrUnreadable`, which refuses. `InProgress(ctx, repo)` finds the git directory with `gitexec.Inspect` first. The opening does not pay for it: `ReadState` fills `RepoState.Operation` from the `Inspect` it already makes (the eight commands and sixteen processes of an opening are unchanged), and the Cmd of a switch asks again right before git (`TestEachUnfinishedOperationIsRecognized`, with real conflicts for a merge, a cherry-pick, a revert and a rebase; the git directory of a linked work tree is its own, `TestAnOperationIsOfTheWorkTreeItIsIn`).

**A lock that appears during the write.** `lockFailure` reads the standard error of a failed command (and the detail of the `ExitError`) with `gitlock.InText`: git's sentence in its three measured shapes, each **a whole line read from its start** (`fatal: Unable to create '<path>.lock': File exists.`; `fatal:` or `error:`, optionally `update_ref failed for ref '<ref>': `, then `cannot lock ref '<ref>': Unable to create ...`; `error: could not delete reference <ref>: Unable to create ...`), on the first 4 KiB; `LC_ALL=C` is the executor's, so the sentence is English whatever `LANGUAGE` the machine sets (`TestTheSentenceIsEnglishWhateverTheLanguageOfTheMachine`), and a name with a line break cannot add a sentence to another's line. The message of the lock of the reftable backend is not recognized (not measured): such a failure keeps the generic `Git failed — check logs`, which is safe. Git's standard error is not authenticated: a hook that prints a whole line of git's with a lock path under the git directory is read as git's, which can only make the footer say `Another git process is running` and name a lock below the git directory (no path of the line is kept anywhere else). The real text is checked on the git of the machine and, by `mise run test-git-minimum`, on git 2.32; two fuzz targets hold the reference-to-path and text-to-path mappings (`FuzzValidRef`, `FuzzInText`). The path git printed is data from the repository: it is kept only when it lies under the git directory the executor reported (or the common one, symlinks resolved), and then only the part below it, a clean relative path ending in `.lock`; any other path, a climb out of the directory or a sibling (`<gitdir>-evil/`) is recognized as a lock and named `a lock file`. The result is `OutcomeFailed` carrying the registry's `lock-held` refusal (`Refusal`, `Detail` its text), so the footer says the same Error as for a lock before the write; git's own words are in `LogText()` only. The view reads again what the write touches (`Snapshot.Reread`: a failed write may have changed some of it, and one that cannot say asks for everything), so a half-done multi-command write is shown as it is.

**The end frees the repository, whatever it was.** `GitOpResultMsg` is a `jobs.Reporter` (`Transition()`: done is `done`, a refusal and a cancellation `skipped` with the registry's sentence or `cancelled`, a failure `failed` with a fixed sentence) and is applied to the registry by `routeWork` **before** the view sees it and **whether or not the view is still there**: the router has a case for `gitview.GitOpResultMsg` ahead of `gitview.Answer`, which would have handed it to the view alone and lost it with a dropped view (`TestAWriteWhoseViewWasDroppedStillEndsItsRunAtTheRouter`). A panic in the story's command becomes a failed result (the run must settle). `TestEveryEndOfAWriteFreesTheRepository` walks done, a git failure, a refusal for a change and for a lock and for a check that failed, a panic, a cancellation and a timeout, and checks the run is settled, the repository is not held and the next write is not refused. `esc` marks the run (`jobs.CancelTarget`, `Registry.Cancel`) so `:jobs` reads `stopping`, then `cancelled` when the result settles it; the cancellation itself is the view's (D220).

**Cancellation and `:jobs` (D221).** `Kind.Cancellable()` is false, `Compensates()` false, `RefusesCancelOnceStarted()` true: a git write has no queue (it is admitted running), `K` in `:jobs` is greyed (`A git write is stopped with esc in the git view`, then `This run is already stopping` once esc marked it), and MCP `jobs_cancel` refuses it (`job N is a git write that has started: it cannot be stopped from here — stop it with esc in the git view in DevDesk`). `esc` in the view is the one way: the view is what knows what a stopped write made (`Done before the cancellation arrived`, `Cancelled`, D220). The kind is one type, "the git view changes a repository": the fetch and the push the view starts (GG-21, GG-24) are `git-write` runs too, and a distinct cancellable kind for a fetch, which cuts cleanly, stays possible and is added then. **`:jobs` can read `cancelled` for a write that was made:** the run is marked stopping when `esc` is pressed or the view dropped, and a result that says the write was made (`Done before the cancellation arrived`) settles it as the cancelled run it was marked as, though the repository holds the change; the item of the run reads `done`, and the footer of the view says what happened.

**No lane, no `Continuer`, no `Abandoner`.** The cluster operations queue behind a lane and need the registry's `Continuer` and `Abandoner` to hand the lane on. A write of the view takes its repository alone: exclusivity is per repository, a second one is refused instead of queued, the run is admitted directly running, and its work starts in the same `Update` that admits it (`StartMsg.Work`), so there is no step between admission and work to continue or to abandon.

**The stale display.** A refresh that cannot read a level (the status of a file system that does not answer) keeps the rows of the last read and says so: `status()` puts `Showing the last known state · ` before the level's `Cannot read this repository — <cause>` (Error), `Model.Stale()` is the derived flag, no timer; a level that never had rows is not stale and shows no rows. A failure of the state or of HEAD still empties every table (a repository that cannot be read shows nothing of an older reading, `failRepository`). The basis of a write is the last good digest, so a write asked for on a stale status is compared with the fresh read and refused as changed, or as unreadable if the read fails again. **Refreshes take no lock:** `Read` sets `diff.autoRefreshIndex=false` and `GIT_OPTIONAL_LOCKS=0` (GG-8, "Reading"); `TestARefreshReadsWhileEveryLockIsHeld` holds `index.lock`, `HEAD.lock`, a reference lock, `packed-refs.lock`, `shallow.lock` and `config.lock` and runs the opening, `ctrl+r` and the return of the terminal's focus, in a goroutine with a 60 s watchdog, and checks no table failed, none is stale and no lock was touched.

**Limits.**

- **The comparison is not atomic.** Between the last of the reads of the recheck and the moment git takes its own locks, a change made by another process is not seen. The window is the time of two or three processes (the executor's own check of the repository and the command), a few milliseconds; git's own `index.lock` and reference locks are what protect the files then, and a lock met at that moment is recognized and said the same way. The lock probe is `Lstat`s after the status, the shortest window the order allows, and it is itself a snapshot.
- **The digest follows what the status prints, not the content of the work tree files.** A file that was modified and is modified again has the same letters, index object and mode; a write whose danger is the content (discarding a change) adds the stat of the file to its basis ("What the writes that follow must add", below). Past `gitread.MaxFiles` the digest holds the count and the cut, not the names of the files it did not read.
- **The audit is the read farthest from the command, and the story's criterion 1 is met to the letter only in part.** It is read first (a refusal ends the question), then the status, HEAD and the locks, so a key added to the repository's configuration between the audit and the command is not seen by the audit. What protects in that window is the `WriteLocal` profile, not the audit: it lists the configuration at the command and turns the hooks off by name (D219). And the audit is not displayed and then compared as the story words it: the view shows no verdict, so it is read again and must accept at every write (D221).
- **A lock on a reference the write does not name** is not looked for before the command; if git meets it, it fails on it and the sentence is the translated one.
- **The strict audit** (`RefuseUnknownKeys`) is not switched on: `auditPolicy` is `RefuseProgramKeys` until the user decides (D210).
- **Not run:** Windows (the tests that need a link or Unix permissions skip with `skip.OnWindows`; `Lstat` of a lock, the path comparison with `\` separators and `EvalSymlinks` were never run on a Windows machine), macOS, and git 2.54 or later (the messages were measured on git 2.47; the lock tests of `internal/gitlock` also pass on a git 2.32.7 build, and `mise run test-git-minimum` runs them there).

**What the writes that follow must add (GG-31 and the destructive ones).** The machinery gives the checks every write shares; a write that destroys something adds these to its `Write` and its `Basis`, with the tests, and its story is not done without them:

1. **A mark of each file the action targets, taken from the read that showed it.** The basis of a discard, a reset, a clean, a restore or the deletion of a file holds, per targeted file, a stat from the read that listed it (`Lstat`: size, modification time in nanoseconds, mode, inode and device) with the object name the index holds (`StatusFile.IndexID`); the recheck stats the files again and compares. An action whose target is not listed (`Status.Hidden() > 0` or `Truncated`) is refused: the digest does not name those files.
2. **Git's own compare-and-swap for references, whenever it exists:** `update-ref <ref> <new> <old>`, `update-ref -d <ref> <old>`, `push --force-with-lease=<ref>:<oid>`, so that a reference moved since the display is refused by git itself, after the recheck and with no window. A branch deletion adds the reference's object name to its basis.
3. **A stash entry is named by the hash of its commit in the basis**, never by its rank: the rank moves when another process stashes, and a drop of the wrong entry cannot be undone.
4. **The admission window is closed in both directions** (above): a destructive write does not have to defend against a sync started under it.

### Submodules and Git LFS

Two things outside what DevDesk runs reach the files a switch, a fast-forward or a staging writes. The view does not manage either of them; it says what it does not do, neutralizes what it can, and refuses what would leave files wrong. One word per behavior: **shown**, **neutralized**, **refused**.

**Submodules.**

- *Shown.* A submodule is a row of the Changes level of its own, never a file: the `Change` cell starts with `submodule` (`submoduleWord`, `level_changes.go`) and says what a status can tell of it. Measured on git 2.47 (`TestEverySubmoduleStateAsTheViewShowsIt`, real repositories): a commit the submodule is on that is not the one of the index is `submodule: pointer modified` (unstaged, `.M SC..`), the same bumped in the index is a staged row `submodule: pointer modified` (`M. S...`), a staged bump moved again is two rows, a removed work tree folder is `submodule: folder missing` (`.D S...`). Two states a user may expect have **no row**, and that is the design, not a gap in the reading: modified content and untracked content (`S.M.`, `S..U` appear only when the status looks inside the submodule, which the executor forbids with `--ignore-submodules=dirty`: that would run the submodule's own filter drivers and monitor, from a configuration nobody audited) and a submodule that was never initialized (its folder is empty, which git reads as nothing changed: `git submodule status` prints it with a `-`, and DevDesk starts no `submodule` command). The words `content modified` and `untracked content` stay in `changeWord` for a status that carries them. `enter` on a submodule row opens the pointer line (`Subproject commit`), as for every diff.
- *Neutralized.* Every profile sets `submodule.recurse=false`, `fetch.recurseSubmodules=no`, `push.recurseSubmodules=no`, `diff.submodule=short`, `status.submoduleSummary=false` and `submodule.propagateBranches=false`, and the executor adds `--no-recurse-submodules` to `switch`, `restore`, `fetch` and `push` (`noRecurseSubs`, "Executor"): whatever the user's own `submodule.recurse` says, no submodule is updated. `gitread.SubmoduleRecursion` reads that setting back (`config --get-regexp --show-scope -z '^submodule\.recurse$'`, the last entry that is not of the `command` scope, which is where the executor's own `false` lives; a boolean word or a number other than zero is true) and an action that starts a `switch` or a `fetch` (`gitgraph.RecursesSubmodules`: switch, track and `F`) says `Submodules are not updated by DevDesk` at Info with its sentence when the setting is on (`TestASwitchWithRecursionOnLeavesTheSubmoduleAlone`: the control, raw git with the setting, moves the submodule; the view's switch leaves it where it was). With the setting off or unset the sentence is not said: nothing was set aside.
- *Refused.* Nothing: a submodule is never an obstacle to an action. Updating, initializing and committing a submodule are not done by DevDesk.

**Git LFS.**

- *Detection (`gitread.LFSInUse`, the one function GG-24b and GG-26b reuse).* `LFSUse{Files, Complete, Filter}`. `Files` is the number of tracked paths whose `filter` attribute is `lfs`: `ls-files -z --cached --full-name` feeds `check-attr -a -z --stdin`, and the triples `path, filter, lfs` are counted (any other attribute, any other value, and a record cut by a cap, are not). `InUse()` is `Files > 0`: the criterion of the actions that stay out of an LFS repository. `Filter` says a configuration file, any scope, gives the `lfs` driver a program: `filter.lfs.clean`, `smudge` or `process` with a value (`config --get-regexp` of the three keys; an empty value and a key with no value declare nothing). `Active()` is `Filter && (Files > 0 || !Complete)`: Git LFS will do something to a file git writes or stages. A path routed to the filter by its attributes while no driver is declared is stored and checked out as git does any file, so it is in use and not active. The attribute is read from the work tree's and the index's `.gitattributes` as git would for a staging; the attributes of the commit a switch is going to are read by the switch itself, from that commit (`ReadTargetFilters`, GG-26b, "Switching a branch"), so the detection is for the checkout that is there. Nothing starts a program: `check-attr` and `ls-files` read attributes and the index, are of the `Read` profile (which lists the configuration and empties the filter drivers for every form that is not in `noFilterForms`; `check-attr` and `ls-files` are not, and `TestOnlyTheReadProfileLeavesTheListingOut` keeps them out of it) and `TestLFSInUseRunsNoProgramOfTheDriver` shows a repository that declares the three programs, with a stale pointer file git would convert on a status, leaves the sentinel silent through the read; the read is in the sweep of the 27 vectors (`readEverything`).
- *Cap.* `MaxLFSPaths` = 250 000 tracked paths examined (the listing is read to 32 MiB and the attributes to 64 MiB, `maxLFSListOutput`, `maxLFSAttrOutput`, lowered by the tests); past a cap the answer is `Complete: false` and `Files` is a lower bound. An incomplete examination that found nothing is read as the worst case when the driver is declared (`Active()`), and as nothing when it is not.
- *Refused (`gitgraph.GateFiles`, `files.go`).* An action that converts files (`TouchesFiles`: `F` for its fast-forward, switch, track, stage, stage all, stash and pop; not unstage, commit, create or delete a branch, drop or publish, which write no file of the work tree) is refused **before it starts**, in the check of the Cmd, when `Active()` and the detection of tools (`shared.State.Tools`, `scan.Report.GitLFSAvailable`: a `LookPath` of `git-lfs` in the one detection of the router, never run, no second detection) says it is absent: `Git LFS is not installed: <n> file(s) would not be restored correctly` (Warn, `lfs-not-installed`; `some files` instead of the number when not every path was examined, since the count is then not known), the working tree and the index unchanged (`TestAStagingIsRefusedWhenLFSIsNeededAndAbsent`, every such action in `TestEveryActionThatTouchesFilesIsRefusedWhenLFSIsNeededAndAbsent`). A detection that has not answered is not "absent": the write is refused with the check-failed sentence of the registry, never started on a guess. The refusal comes after the audit (a repository that declares the driver itself is refused for that, since a repository's own driver is never run: "Filter drivers of the repository are refused, not neutralized") and after a lock or a change, and is listed in `actionRefusals` for exactly the actions that touch files (`TestEveryActionThatTouchesFilesMeetsTheLFSRefusal`).
- *Said.* With the program there, the action runs and its sentence carries `This action may download LFS files from the network` (Info, `lfs-may-download`): the driver may fetch the files it restores from the LFS server, inside the `WriteLocal` command's own limit (1 minute, "Process control"). It is said with the result and not before the command because the facts are read in the Cmd (a read in `Update` is forbidden); a story that confirms before it runs can call `GateFiles` with the facts of its own read. The notices are `GitOpResultMsg.Notices`, each rebuilt from the registry by `Refusal.Checked` before it is drawn, **in front of** the result's sentence and **only the first** of them (LFS before the submodules): the footer is cut at the width of the terminal from its end, so the fact comes first and what can be cut is the result (`TestTheNoticeIsWholeOnAScreenOf80Columns`). A read of the recursion setting that fails is no reason to refuse (it only feeds a notice): a line of the log says so and the write goes on without the notice; a read of the LFS facts that fails refuses with the check-failed sentence. An unanswered detection of the tools is refused with that same sentence and its cause is in the log (`git-lfs detection has not answered`). The count of `LFSInUse` lists each path once (`ls-files --deduplicate`, in the closed list of `rules.go`: an unmerged path has three entries in the index, `TestAConflictedPathIsCountedOnce`).

**The switch (GG-26a, GG-26b)** uses the gate as it is for the branch that is checked out: the check before the command reads the LFS use of the repository (`NeedsLFSFacts`: it is an action that converts files) and the recursion setting, `lfs-not-installed` refuses before git starts and `lfs-may-download` and `submodules-not-updated` are said with `Switched to feat`. What the attributes **of the target branch** would route to a filter driver is judged by the switch itself, on top of it (`gitgraph.GateTarget`, "Switching a branch"): the facts of the gate are the current branch's, and a branch that adds the rule for the first time, or a file a rule HEAD already has now matches, is in none of them.

**Limits.** The LFS facts are the attributes and the configuration as they are when the check runs, not what the command will find (the window of a check, "Before a write"). A `git-lfs` that git finds in its own exec path and not on the `PATH` is reported absent, and the detection of the tools is read once at start-up (and when the location of a tool changes), not at each write: a Git LFS installed while DevDesk runs is not seen until it restarts. The count is of paths, not of files that are still pointers. A user whose `filter.lfs` is declared in an include that a later configuration unsets is read as declared (the listing sees every file, not the last word of git). Not run: a real `git-lfs`, Windows and git 2.32 for these reads (the minimum job covers `gitread`).

### Z: push, fast-forward only

`Z` (GG-24a, DEVDESK-921, D226) pushes the current branch to its upstream and nothing else, in `gitview/push.go`. It is the second user of `startWrite` (`Op: ActPublish`, `Network{Op: Push}`), so it takes the registry, the check before a write, the audit, the locks and the `git-write` run as `F` does.

**The command** is `git push --no-recurse-submodules --receive-pack=git-receive-pack --no-follow-tags --porcelain --end-of-options <remote> refs/heads/<branch>:<the upstream's reference on the remote>`: the remote is `%(upstream:remotename)` and the reference `%(upstream:remoteref)` (`branch.<name>.merge`), both read with the references (`gitread.Ref.UpstreamRemote`, `UpstreamRef`, no process added). Nothing of the configuration of the push can change what is sent (`remote.<r>.push`, `push.default`, `remote.<r>.mirror`, `push.followTags`, `push.recurseSubmodules`, `push.gpgSign`, `push.pushOption`): the explicit refspec makes the first three irrelevant (measured: git ignores `remote.<r>.push` and `push.default` once a refspec with a colon is given), and the executor forces the others ("Executor"). `TestZPushesOnlyTheCurrentBranch` sets every one of them against a real server and requires that the remote's only change is `main`.

**Availability** is one computation (`publishAvailability`) read by the header, the key and the check of `startWrite` (Rule 130): bare, no commit, detached (the reasons `F` has), no upstream (`No upstream for main: creating one is not supported yet`, GG-25's) or a gone one, then the remote of the upstream (`notPushable`: a local branch, a name `git.ValidRemoteName` refuses, an upstream that is not under `refs/remotes/<remote>/` (below), a remote branch name `git.ValidBranchRef` refuses, a remote the references did not tell), then `%(push:remotename)` that is not the upstream's remote (`branch.<name>.pushRemote` or `remote.pushDefault`: `main pushes to fork, not to origin: push it in a terminal`, since the refspec would aim at a remote other than the one the confirmation names), the platform (D211), a diverged branch and a branch with nothing to send. **The upstream must be under `refs/remotes/<remote>/`** because after a push git updates the tracking reference of the first `remote.<r>.fetch` line that matches, the same one that computes `%(upstream)`: a repository with `fetch = +refs/heads/main:refs/heads/feature` first makes `%(upstream)` read `refs/heads/feature`, and a push then MOVES the local branch `feature` (measured on git 2.47.3); with the upstream under `refs/remotes/<remote>/` no local branch is rewritten (`TestZIsGreyedWhenThePushWouldUpdateALocalBranch`). **The divergence sentence** is `<branch> has diverged from <remote>/<branch>: nothing was pushed — merge or rebase it in a terminal` and does not advise `F`, which refuses a diverged branch (D224); the story's criterion 3 said `<branch> has diverged: pull first` with `F` as the advice, which sent the user to a refusal, and the user amended it (D226).

**The confirmation** is a `components.ChoiceModal` that is not `Safe()` (`Cancel` is last and has the focus, no letter answers, `InEditMode()` is true, `esc` is Cancel, and the view's header says `←→`, `enter`, `esc`): `Push 3 commits to origin/main?`, `Last: <subject>` (the subject of the branch's tip, read with the references, raw, drawn through `Printable` and cut at 60 cells), `Only main is sent: never forced, no tag.`, then one line for each hook of a push the repository has, `This repository's pre-push hook does not run from DevDesk` and `This repository's reference-transaction hook does not run from DevDesk` (GG-24b: the view says before the push leaves what it will not do). The target is frozen when it opens (`pushTarget`, numbered by `pushGeneration`, a counter of the package moved in `Update`), the answers (`pushPickedMsg`, `pushCancelledMsg`) carry the number and one that does not match does nothing, and the confirmation closes when the view is entered again. The pick reads `publishAvailability` again, compares the frozen target with what the view displays now (branch, HEAD, remote, upstream, count: `Repository changed since it was displayed — refreshed, try again` and a read of everything otherwise) and only then calls `startWrite`.

**In the Cmd**, after the check before a write, `gitread.ReadPushTarget` runs three commands of the `Read` profile (`for-each-ref` of the branch, `remote get-url --push --all` (every address a push goes to, every rewrite applied: git pushes to EVERY `pushurl`, or every `url` when there is none, and `get-url --push` alone prints the first), `config --get --type=bool remote.<r>.mirror`) and `pushRefusal` decides from them: the branch, its upstream, remote, reference and count must be what was confirmed (`repository-changed`), the push remote must be the upstream's, the remote must exist, not be a mirror, and have an address that is plainly another machine's. **An address that is a folder of this machine (a path or `file://`) is refused, and so is a remote with more than one address** (`The upstream cannot be pushed to: its remote has several addresses`: a first address on another machine would otherwise hide a second one that is a folder, whose hooks run here, reproduced on git 2.47.3) (`The upstream cannot be pushed to: its remote is a folder on this machine`): git starts `git-receive-pack` on this machine for it, and the hooks of the repository it names (`pre-receive`, `update`, `post-receive`, `reference-transaction`) run here with the settings of the executor not reaching them (measured on git 2.47.3: a `post-receive` hook of a bare repository ran under a push given `core.hooksPath` of an empty directory on the command line, for a path, and under the same setting given through `GIT_CONFIG_COUNT`, for `file://`: the receiving repository is not given the settings of the pushing command). `ext::`, `<helper>::` and any scheme but http, https, ssh and git are refused too (`ClassifyPushURL`, which never returns the URL: it may hold a credential; on Windows a drive letter and a colon is a path whatever follows, `C:dir` included). The push of the user's own backup repository on a disk is therefore done in a terminal. The tests serve a bare repository over smart HTTP (`gitrepo.HTTPRemote`, `git http-backend` behind `net/http/cgi`) so that the receiving side is another process of the test and not this machine's path.

**A repository that routes files to Git LFS is refused, and the key is greyed once the view knows it** (GG-24b, [D227](../backlog.md)). The check before the push refuses in the Cmd, before git is asked (`push-lfs`, Error): `gitgraph.GateFiles` for `ActPublish` reads `gitread.LFSUse` (`NeedsLFSFacts`, `FilesFacts.LFSRead`) and refuses when `InUse()` (the attributes alone, whether or not `git-lfs` is installed, and whether or not the repository has the hook that `git lfs install` writes), because DevDesk runs no hook and so cannot upload the objects the pointers stand for. A repository too large to be examined (more than `MaxLFSPaths` tracked paths) with no examined path routed to LFS is refused with its own sentence (`push-lfs-unchecked`, `Push is refused: too many files to check whether this repository uses Git LFS`), which does not claim it uses LFS. **The grey is learned, and the first press reads it.** The scan (`ls-files` into `check-attr`, up to 250 000 paths) is never made by the opening of the view (an opening stays at 8 commands and 16 processes), by a render or by `Update` (Rule 110). It is made by the check before a write, in a Cmd, and its answer travels back in `GitOpResultMsg.LFS`; the view keeps it (`lfsKnowledge`, `gitview/lfs.go`) and `publishAvailability` reads it through `pushLFSRefusal`, which calls the same `GateFiles` the Cmd calls, so the key and the Cmd cannot disagree on what an LFS repository is. **Only what was read when nothing was written is kept** (`teachesLFS`: a refusal, a push): an `F` that fast-forwarded may have brought or removed the paths routed to LFS, so what its check read is dropped. **Until it is known `Z` stays lit** (not knowing is not knowing it is a no), and **a press of `Z` reads it, once, on demand**: `handlePublish` starts ONE Cmd (`startPushLFSRead`, `reader.lfs`; the footer says `Checking whether this repository uses Git LFS...` with the dot), numbered by `pushLFSSeq` and by the generation, and its answer (`pushLFSReadMsg`, an `Answer`) learns the state and then either posts the refusal at Error with the exact sentence (no confirmation, no run) or opens the confirmation, after checking that the push is still the one the key was pressed for (`repository-changed` otherwise). A second press while it runs does nothing; `esc`, a new generation (`ctrl+r`, the focus) and leaving end it; an answer of another read, generation or repository is dropped. A read that fails opens the confirmation (a failure is not a no) and the check before the push reads again and refuses. A greyed `Z` says `Push is refused in a Git LFS repository: DevDesk does not run the pre-push hook that uploads LFS objects` at Error (the level of the registry; every other greyed reason says itself at Warn, `publishRefusal`), opens nothing and registers no run, and a repository known to be too large to check is greyed with its own sentence. The knowledge goes with the next full read (`ctrl+r`, the return of the terminal's focus), and it is only a shortcut: a repository that began to use LFS after the view read it is refused all the same in the Cmd (`TestAPushIsRefusedWhenTheRepositoryTurnedUpToUseLFSAfterTheViewReadIt`, the bare test remote receives nothing). The check before the push is the safety net: it reads LFS again in the Cmd, and a view that was given no read of it refuses the push for want of an answer (`check-failed`, fail closed).

**The result.** `Pushed 3 commits to origin/main` (Info) or `origin/main was already up to date`; the graph, the counts, the branches and the status are read again. A rejection is read from the porcelain line (`gitnet.ParsePush`): `[rejected] (fetch first | non-fast-forward)` is `origin/main has commits main lacks: nothing was pushed — press F first` (Warn), `[remote rejected] (<reason>)` is `The remote refused the push, nothing was pushed: the server said: <reason>` (Error), and any other line is a generic failure with the tail that says whether the remote may have the branch ("Naming the failure of a network operation"). `esc` ends the push; once git was started the sentence is `Cancelled — it may have reached the remote: press F to check` (`Write.OnCancel`), never `Done`.

**What runs.** No hook of the repository (`pre-push`, `reference-transaction`: `TestZRunsNoHookOfTheRepository`, each with a raw control; `network/pre-push/push` of the matrix), and the confirmation says so (the hooks are found by name in the directory git would take them from: `gitread.PushHooks`, read with the state, below), no receive-pack program the configuration names (`--receive-pack` is the executor's; `network/receivepack/push` of the matrix), your credential helper and ssh agent (the user's own), and for a remote on another machine nothing of the receiving repository's runs here.

**Limits.**
- The counts come from the last fetch: the server decides whether the push is a fast-forward, and the view says so when the remote has commits the branch lacks (no fetch is imposed first).
- `pushurl` and `pushInsteadOf` can send the push elsewhere than the URL the fetch uses: the confirmation names the remote, not its address. The executor refuses a folder of this machine itself, by not allowing the `file` transport to a push ("Executor"), so a writer of `.git/config` that swaps the address after the view judged it cannot make a push run a program; the view keeps the readable reason (`its remote is a folder on this machine`) from `remote get-url --push --all`, read once more in the Cmd. The `ssh` transport to the loopback is not told from another machine (below). The proof matrix of the profiles can no longer run the receive-pack of a local remote under `Run`: `network/receivepack/push` fails closed (`mayFail`, the raw control still starts the program) and `network/pre-push/push` goes over HTTP (`gitrepo.HTTPRemote`).
- The tail `It may have reached the remote (F checks) — ` is also the fallback of a failure no pattern knows and of a git ended by a signal: conservative, it says what is not known.
- An ssh or http remote on the loopback or the local network that is in fact the same machine (`ssh://localhost/...`) runs its hooks here too, which nothing can tell from the text of the address.
- A `[remote rejected]` reason is the server's text: it is cleaned and marked, never trusted, and a hostile server chooses a sentence, not a command.
- `pre-push` is not run (a hook is a program the repository names, so DevDesk starts none of them): a user whose `pre-push` runs tests pushes without them, and the confirmation says so before the push leaves. Running it is a possible later option the user may choose, with its own confirmation ([D227](../backlog.md)); it is not delivered. The hooks are looked for in the directory git would use (`core.hooksPath` of the last scope that is not the command line, relative to the top of the work tree, `~/` expanded; else the `hooks` folder of the common git directory) by one `stat` each, never opened or read, and a link is followed as git does: a file with no execute bit, a folder, a dangling link and a `.sample` are none (`gitread/hooks.go`, `TestOnlyAFileGitWouldRunIsAHook`). They are read when the view opens, with the state (`ReadState`: the one `config --get-regexp` now also asks for `core.hookspath`, with `--show-scope`, so no process is added), so a hook added in a terminal is said after the next full read (`ctrl+r`, the focus). **`core.hooksPath` is the repository's own text and nothing audits a read, so the probe is bounded** (`probePushHooks`, `statWithin`): it runs only where a push exists (`hooksGOOS` is `linux`, WSL2 included; the writes are greyed elsewhere), never follows a network or device path (a UNC path, `\\?\`, `\\.\`, `//host/share`: a connection and a hash on Windows), and asks the file system only about a path under the work tree, the common git directory or the user's home, one `lstat` per component, each link held to the same roots; the root of the file system is never one of those roots (a `HOME=/` or a repository at `/` would trust every path, an automounted one included); anything else, and a `core.hooksPath` with no value, is "hook unknown" and costs no `stat` (an automounted `/net/...` would mount a share, a stale mount would block the opening: `TestAHooksPathThatLeavesTheTrustedRootsIsNeverStatted`, `TestACoreHooksPathWithNoValueIsUnknown`, `TestNothingIsProbedWhereNoPushExists`, `TestTheRootOfTheFileSystemIsNeverTrusted`). **The probe is bounded in time** (`boundedProbe`: a goroutine `ReadState` waits for at most `hooksProbeTimeout`, 300 ms, then no hook is known; at most `maxStuckProbes` calls are in flight, so later reads say "unknown" at once; `TestAProbeThatNeverReturnsDoesNotBlockTheRead`). Limit: a system call cannot be taken back, so a probe stuck on a dead hard mount under a trusted root (the home, the work tree) leaves its goroutine until the call ends; they are bounded at 8, never block a read, and a hook is then not said. A `..` after a link is resolved on the text, not through the link as the kernel would, so the probe can be wrong about which file git runs, and nothing it asks about leaves the roots. A `core.hooksPath` of the repository's own that points outside it is also refused by the audit before the push, as for every write.
- Not run: Windows and macOS (the key is greyed), git 2.32 beyond the minimum job, a real remote with a login, a git other than 2.47.3 for the text of a rejection.

### F: fetch and fast-forward

`F` (GG-22, DEVDESK-920, D224) fetches the remote of the upstream and fast-forwards the branch, with the same function as `F` of `ws`, `git.SyncContext` (`internal/git/sync.go`), called from the `Run` of a `Write` (`internal/ui/gitgraph/gitview/fetch.go`): the fetch, then `merge --ff-only @{u}`, and nothing else. It is never `git pull` (the static guard `TestTheViewNeverPulls` fails on the subcommand, `--rebase` and `--autostash` in the code of `F`; `TestNoActionRunsAPullAndNoProfileAllowsOne` holds the registry and the executor's lists), so `pull.rebase`, `pull.ff`, `branch.<b>.rebase` and `branch.<b>.mergeOptions` have no say: `TestFStaysAFastForwardWhateverPullIsConfiguredTo` runs the key under each on a real repository and requires no merge commit, the old HEAD an ancestor (no rebase), no stash and a fast-forward in the reflog, and a diverged branch under `pull.rebase=true` is refused and not rebased (`TestFDoesNotRebaseADivergedBranchWhateverPullIsConfiguredTo`).

**What the fetch writes: its branches under `refs/remotes/<remote>/`, and no other reference moved.** The fetch is `fetch --quiet --no-prune --no-prune-tags --refmap= <remote> +refs/heads/*:refs/remotes/<remote>/*`: it names its own refspec, built by structure from the remote's name after `git.ValidRemoteName` accepted it (a valid name holds no `:`, `*`, space or leading dash, so it cannot add a destination or become an option), and `--refmap=` with an empty value (the one value the closed list of the `Network` fetch accepts for it, `TestAFetchCannotPruneOrForceTags`) switches off the refspecs the repository's configuration adds. Without it git applies `remote.<name>.fetch` to a fetch that names its own refspec as well, and a forced one (`+refs/heads/main:refs/heads/feature`, `+refs/tags/*:refs/tags/*`, `+refs/*:refs/*`) overwrites another local branch, whose commit is then only in the reflog, or moves a local tag; `remote.<name>.fetch` is classed safe by the audit and `F` of `ws` is not audited, so the sync had to hold it itself. Proved on real repositories, in `ws` and in the view, for a forced refspec onto another branch, onto every branch, onto the tags, for everything onto everything with a mirror, and for `tagOpt = --tags`: a local branch other than the current one that holds unpushed work and a local tag keep their values (`TestSyncWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays`, `TestFWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays`). Tags are not forced and not asked for: there is no `--tags` or `--no-tags`, so git's own following applies, which **creates** a new tag under `refs/tags/` when it points into what it fetched and never moves an existing one (`TestSyncBringsANewTagAndNeverAMovedOne`), and `--no-prune` and `--no-prune-tags` keep `fetch.prune`, `fetch.pruneTags` and `remote.<name>.prune` from deleting a reference (`TestFMovesNoTagAndDeletesNoReference`). Consequences: a repository that tracks a single branch (`remote.<name>.fetch = +refs/heads/main:...`) is fetched for all its branches, and **an upstream that lives under another name than `refs/remotes/<remote>/`** (a configured refspec onto another namespace, or a branch whose upstream is another local branch) is not refreshed by this fetch, so `F` does not fast-forward to a value that is as old as someone else's last fetch: the view greys the key with `The upstream cannot be fetched: it is not tracked under its remote's own name`, and the sync skips it (`SkipUpstreamElsewhere`, `TestSyncDoesNotFastForwardToAnUpstreamTheFetchDoesNotRefresh`).

**Availability** is one computation (`fetchAvailability`) read by the header, by the key and by the check of `startWrite` (Rule 130). Greyed, with the reason, first the ones `F` shares with `Z`: a bare repository, an unborn branch, a detached HEAD, a branch with no upstream or one that is gone (`This branch has no upstream`); then those of the remote (`The upstream cannot be fetched: it is a local branch | its remote name is not valid | it is not tracked under its remote's own name | its remote could not be read`; the last for a branch the references answered about without naming its remote); then a platform that does not write (D211); then, from what the view displays, a work tree with changes (`Working tree has local changes: a.go, b/c.go and 3 more`: staged, unstaged, untracked or in conflict; three names, each cut from the front at 14 cells, the whole at 60, the count of the rest always there, and the Changes level holds the whole list) and a branch with commits on both sides (`main has diverged from origin/main: nothing was changed`). These two are known before the press and grey the key, even when nothing is behind, and the footer says them at Warn when it is pressed. The remote is `%(upstream:remotename)` of the current branch from the references the view already reads (`gitread.Ref.UpstreamRemote`, no process added); until they have answered the key says `Reading the repository` and starts nothing, since an upstream the view does not know is not one it may fetch. Not greyed, and said when pressed: git absent or too old (the view does not open), the audit, the LFS gate, a lock and a repository that changed (the check before a write), another operation on the repository (`ws`'s `F` included, D221). `Write.Precheck` (`fetchPrecheck`) reads the same availability again before the operation is numbered, so a write asked for by another path meets the same refusals (`TestTheWriteOfFIsRefusedByItsPrecheckWhateverStartedIt`).

**The sequence**, in the order it runs:

1. `Update`, no process: the availability above, the platform, the registry copy and the display (`startWrite`). A refused key starts nothing and fetches nothing: a refused `F` moves no reference (`TestFIsRefusedOnAWorkTreeWithChangesAndNamesTheFiles`, `TestFIsRefusedOnADivergedBranch`).
2. The router admits a `git-write` run on the repository (D221). While it runs the footer's derived line says `Fetching origin...` with the activity dot (`Write.Running`), the remote through the registry's `subject`; `esc` stops it (D220, below).
3. In the Cmd, the check before a write (`recheck`): the audit of the local configuration (`RefuseProgramKeys`), the files and LFS gate (`F` converts files: `Git LFS is not installed: ...`, and the notices), the status, HEAD and the locks against the basis the key was pressed on. A HEAD or a status that moved since the display is `Repository changed since it was displayed` and nothing is fetched (`TestFIsRefusedWhenHeadMovedSinceItWasDisplayed`, `...TheWorkTreeChangedSinceItWasDisplayed`). The remote-tracking state is not part of the basis: the fetch moves it itself and every decision after it is read again. The locks the check looks for are the branch's, the upstream's and the lock of each `refs/remotes/<remote>/*` reference the references read know (`fetchRefs`, at most 256, `gitlock.ValidRef` leaves out a name no lock path can be made of): a prefix cannot be probed. A lock on a reference the view does not know (one the fetch creates, or one past the bound) is met by git, which says `cannot lock ref ... Unable to create '...lock': File exists`, and `lockFailure` reads it as the registry's `Another git process is running in this repository (refs/remotes/origin/fresh.lock)` at Error, not as a network failure (`TestFSaysALockOnARemoteTrackingReferenceWithTheRegistrysSentence`, `TestTheFetchDeclaresTheRemoteTrackingReferencesItKnows`).
4. `git.SyncContext` with `SyncOptions{Remote: <displayed>, Token, TokenURL}` (the forge token, next paragraph): it reads the branch's remote again and fetches it only if it is the displayed one and the repository still holds it (`ErrRemoteChanged` is `Repository changed...`, `ErrRemoteNotConfigured` is `... its remote is not configured`, a name that is not valid is `... its remote name is not valid`, none starts a command), then the fetch above (`Network`), then `symbolic-ref`, `rev-parse --symbolic-full-name @{u}`, `rev-list --count --left-right`, `status --porcelain` and `merge --ff-only --quiet @{u}` (`WriteLocal`). The commits it brought are the `behind` count it read before the merge, which is exact because a fast-forward has no commit of its own.
5. One result (`GitOpResultMsg`): `Fast-forwarded main: 3 commits` (`1 commit`) or `Fetched origin: already up to date` at Info, the graph, the counts, the branches and the status read again (`RereadEverything`); a branch found diverged once the fetch ran is `main has diverged from origin/main: the branch was not moved` (`diverged-after-fetch`: the remote-tracking references moved, so it does not say that nothing was changed), and an upstream the fetch did not refresh is the reason above.

**`esc`.** The stop is honored up to the moment the fast-forward starts: a context that ended between the fetch and the merge ends the sync as `Cancelled` with nothing moved (`TestSyncStopsBetweenTheFetchAndTheFastForward`, `TestEscBetweenTheFetchAndTheFastForward`), and a command of the sync that the stop ended is a cancellation, never read as a detached HEAD, no upstream or a repository that changed. Once `merge --ff-only` has started it is **not interrupted**: it runs under `context.WithoutCancel` and the executor's own limit of its profile (a minute), because a polite signal to a process group in the middle of the writing of the work tree leaves it half updated and `F` refused after it for a tree that has changes. The result is then `Done before the cancellation arrived` (`TestSyncDoesNotInterruptTheFastForwardOnceItStarted`, `TestEscBetweenTheFetchAndTheFastForward`: the work tree is whole, `git status` is clean). The limit: a Git LFS smudge that downloads many files can run past the minute, and then the merge fails with git's own error and the stop cannot help.

**Processes.** An `F` that updates starts 40 processes, counted by running the real git behind a recording shim: the probe of the version (1), the check before a write (18: the audit 2, the LFS paths and attributes 6, the recursion setting 2, the status 3, HEAD 4, the locks 1) and the sync (21: the three reads of the branch's remote 6, the fetch with its listing of the configuration 3, `symbolic-ref`, `rev-parse`, `rev-list` 6, the `status` of the dirty check with its listing 3, the merge with its listing 3), then the eight commands (16 processes) of an opening to read everything again. They are `gitexec.Run` calls of the `Read`, `Network` and `WriteLocal` profiles, run one after another under one run of the registry, in one Cmd and with one result. A key refused by the availability starts none; `F` of `ws` starts the sync's 21 and the probe, 22.

**Failures.** A failure of the fetch is named as GG-21 names it (`Cannot reach origin: could not connect`, `Fetch timed out after 300 s`...; a closed port over http is `could not connect`, over ssh `connection refused`); a failure of the fast-forward, or of a read of the sync, is a `localStepError` and is never named as the network's (`TestAFailedFastForwardIsNotNamedAsANetworkFailure`): the generic `Git failed — check logs`, git's words in the log. The branch has not moved in either (`TestFNamesAFailureOfTheNetworkAndLeavesTheBranchAlone`), and `esc` ends the fetch with the process group (`TestEscStopsAFetchThatIsRunning`).

**The forge token (DEVDESK-1030).** `F` of the view offers the forge token exactly as `F` of `ws` does: the two share `internal/forgetoken` (`Loader`, a lazy `sync.Once` closure over the secret store and the forge URL, and `ForRemote`, which returns the token only when the remote's stored URL is http(s), scheme case-insensitive, and on the forge's host, and does not call the loader otherwise: an ssh or `git://` remote on the forge never touches the store, and a global `insteadOf` that rewrites ssh to https no longer receives the token, which it did before: a known limit) and `git.RemoteURLOf(ctx, repo, remote)`, the URL of the remote that is actually fetched, which is not always `origin`. The router gives the view the store and the forge URL of the context (`gitview.WithForgeToken`, in `handleGitGraphOpen`); nothing is read there or in `Update` (Rule 110): `fetchWrite` makes one loader per write, and `fetchOutcome.run` reads the remote URL and, only for the forge's host, the store, in the Cmd. The guarantees of D209 are unchanged and stay in `git.SyncContext` and the executor: the token is never in argv, the log or the footer, an ssh remote or a remote outside the forge receives none and says nothing, and it is withheld when the repository's configuration rewrites the remote (`insteadOf`, `pushInsteadOf`) or holds a connection key. When it is withheld (`SyncResult.TokenWithheld`) the fetch goes on without it, the log gets a `WARN [ui/gitgraph] fetch ...` line (`the forge token was not sent: the repository's own configuration rewrites the URL of its remote or sets a connection setting, or the URL git contacts is not of the forge's origin, or the user's git configuration follows redirects for it`; no remote or host), and the success sentence is led, at Warn (`Write.Warned`), by `Fetched without the forge token (check logs) — ` (the footer is cut from its end). **Limit:** when the token was withheld and the fetch then fails, the failure is named as any network failure and only the log says the token was not sent. Tests: `internal/ui/gitgraph/gitview/fetch_token_test.go`, `internal/forgetoken/forgetoken_test.go`.

**What no longer happens, in the view and in `ws`** (the user's decision of 2026-12-07, D224): no tag is forced and nothing is pruned, and, since the fetch names its own refspec, no reference outside `refs/remotes/<remote>/` is moved (a new tag git follows is created, never moved). The options `--prune`, `--prune-tags`, `--tags` and `--no-tags` are no longer in the closed list of the `Network` fetch. A tag the remote moved keeps its local value, the remote-tracking branch of a deleted branch stays, and a tag made here and never pushed stays (`TestFMovesNoTagAndDeletesNoReference`; the same in `ws`: `TestSyncLeavesATagTheRemoteRewroteWhereItWas`, `TestSyncKeepsTheRemoteTrackingBranchesTheRemoteDeleted`, `TestSyncPrunesNothingWhateverTheConfigurationSays`). What differs between the two keys: **`ws` fetches first, always, then leaves a tree with changes or a diverged branch as it was** (a repository that is neither behind nor clean-and-behind is fetched all the same, and its counts become true), while **the view refuses a work tree with changes or a diverged branch before any fetch, and even when nothing is behind**; the view goes through the check before a write, the audit included, and `ws` does not (D209); the view holds no forge token and fetches with the user's own credential helper or ssh agent, `ws` offers the forge token under the rules of "Migration of `internal/git`"; the view asks for one remote it displayed, `ws` for whatever the branch pulls from.

**What runs.** No hook of the repository (`TestFRunsNoHookOfTheRepository`, `post-merge` and `reference-transaction`, each with a raw control; `TestSyncRunsNoHookOfTheRepository` for `ws`), no file system monitor, no program the configuration names for the transport, no submodule fetched or updated (`--no-recurse-submodules` is the executor's), and the user's own credential helpers and ssh command: the row `Fetch and fast-forward` of "What runs, action by action".

**Limits.**
- **A divergence read from stale remote references.** The view decides "diverged" from the remote-tracking references it displays, which are as old as the last fetch. An upstream force-pushed backwards since can leave a branch that looks diverged, and `F` stays refused until something fetches: `F` of `ws` does (it fetches before it decides), and a fetch-only action, which would make the refusal fixable from the view, is not delivered yet. The help of the view says so. The refusal after a fetch (`diverged-after-fetch`) is decided on fresh references.
- **`remote.<name>.tagOpt = --tags` with a tag the remote moved.** git itself refuses (`would clobber existing tag`) and ends the fetch with an error: `F` fails, the local branch is not fast-forwarded and the local tag keeps its value, **but the remote-tracking branches were updated** (the fetch had written them when git reported the refusal: `TestSyncFailsOnATagTheRemoteRewroteWhenTheRepositoryFetchesEveryTag`). The footer for it is the fallback sentence of GG-21, which does not say what happened; a measured, closed reason (`tag-would-clobber`, read by `internal/gitnet`) is the follow-up, and no `--no-tags` is passed since it would stop new tags from being brought.
- **Two names can write one reference.** Two remotes named `X/Y` and `X`, the second with a branch `Y/z`, write the same `refs/remotes/X/Y/z`, so its value changes at each `F` of either: git's own default, not introduced here. Only remote-tracking references are lost and the next fetch rebuilds them. The key is not greyed for it.
- **A hostile remote can create a tag named like a local branch.** The tags git follows are created under `refs/tags/`; `git rev-parse <name>` prefers the tag to the branch. The merge of `F` names `@{u}` and is not concerned; a later command of the user that names the branch is.
- A fast-forward in a partial clone downloads nothing (the `WriteLocal` profile allows no protocol, D219), so one that needs an object that is not there fails with git's own error. A filter driver the repository defines still runs on the checkout of the fast-forward (the audit refuses it, `F` of `ws` is not audited).
- The divergence of step 1 and the one after the fetch can disagree when a remote was force-pushed backwards between the two.
- Not run: Windows and macOS (the key is greyed there), git 2.32 beyond the minimum job, git 2.54 or later, a real remote over https or ssh with a login (the failures are the ones GG-21 measured).

### Switching a branch

`enter` on a local branch of the Branches level (GG-26a, DEVDESK-922, D228) switches to it, in `gitview/switch.go`. It is the third user of `startWrite` (`Op: ActSwitchBranch`, `Touched: RereadEverything`, no network), so it takes the registry, the check before a write, the audit, the locks, the files and LFS gate and the `git-write` run as `F` and `Z` do. The key table row is `enter` on `local branch`; a remote branch is GG-30's ("Tracking a remote branch (GG-30)") and a tag stays greyed.

**The command** is `git switch --no-recurse-submodules --no-guess --no-overwrite-ignore --end-of-options <short name>`, one `WriteLocal` command (5 minutes: `switchTimeout`, a large work tree or an LFS smudge can take longer than the profile's minute, and a checkout killed half way leaves the files of the other branch behind). `--no-recurse-submodules` is the executor's (`noRecurseSubs`); the view gives the other two. `switch` has no pathspec (`accept_pathspec = 0` in git's source: it never reads a path), so a branch named like a modified file (`README`, `src`) is a branch and never restores the file (`TestABranchNamedLikeAModifiedFileNeverRestoresIt`: the content of the file is compared before and after); a tag of the same name does not win (git re-reads `refs/heads/<name>`: `TestABranchNameIsLiteral`). `--no-guess` makes a name that is only a remote branch an error and creates no tracking branch (the creation is GG-30's, explicit), and `--no-overwrite-ignore` makes git refuse an ignored file the other branch tracks instead of replacing it silently (measured on git 2.47: plain `git switch` replaced it, exit 0; `TestAnIgnoredFileTheOtherBranchTracksIsNeverReplaced` has the raw command as its control). No option that forces, discards, merges, stashes, detaches or creates exists in the list of the `switch` rule, and none is spelled in `switch.go` (`TestTheSwitchNeverForces` reads the source: `-f --force --discard-changes -B -c -C --force-create --orphan --detach -d --merge -m --conflict --overwrite-ignore --ignore-other-worktrees --guess --autostash --create`, the subcommands `checkout` and `restore`, and a `switch` built anywhere but `runSwitch`). The executor refuses the same from its side ("Executor", `checkSwitch`).

**What decides, in this order** (`switchRefusal`, one computation read by the header, the key and the `Precheck` of `startWrite`, Rule 130; each says its reason at Warn and starts nothing):

1. the cell of the table (a tag: `Tags have no action here`) and no row; a remote branch (`Not available yet`); a bare repository (`This is a bare repository`);
2. the current branch: `Already on main`; a branch another work tree has: `feat is checked out at ~/work/feat` (the path is `%(worktreepath)` of the references already read, made drawable, credentials masked, the home folder written `~` and cut from its front at 40 cells; this replaced `Branch 'x' is checked out in another worktree`, and the delete of a branch, GG-29, says it the same way); a name the executor cannot take literally (`HEAD`, `-`, any text a reference cannot be named with: `gitexec.SwitchableBranch`): `This branch name cannot be switched to from DevDesk — use a terminal`;
3. an unfinished operation (`RepoState.Operation`, from the files git leaves in the git directory of the work tree, found with the facts the check of the repository already gave: `gitlock.Detect`, no process added): `A merge | A rebase | A cherry-pick | A revert | An am session is in progress: finish or abort it in a terminal`; unmerged entries in the status: `Resolve the conflicts before switching: a.go, b/c.go and 3 more`;
4. a partial clone: `Partial clone: switching may need files that are never downloaded from here — switch in a terminal` (the `WriteLocal` profile allows no protocol, D219, so a checkout that needs a blob that is not local would fail **inside** the checkout, with the files half written; measured: `TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit`, the form of the switch);
5. a status the view holds that is not whole while the tree has changes (more files than the Changes level lists, a cut, a record of a kind unknown): `Too many files to check before switching to feat: switch in a terminal` (known from what is displayed, so greyed);
6. the platform (D211).

Said when the key is pressed, because they need a read: the overlap below, a submodule or the LFS settings the branch changes (below), a branch deleted since the list was read (`Branch not found`, the references are read again), a branch that moved (`Repository changed since it was displayed — refreshed, try again`), a lock, the audit, the LFS gate.

**A clean tree and an attached HEAD** start at once: no read in `Update`, no changed file to compare and no confirmation (`TestEnterSwitchesACleanRepositoryAtOnce`); the footer says `Switching to feat...` with the dot, then `Switched to feat`. The Cmd of the write still reads, before git, what only the Cmd can: the submodules and the LFS settings below, and the tip and the unfinished operation of "The Run".

**A tree with changes** reads once, in one Cmd numbered like the read of `Z` (`switchReadSeq`, the generation of the reads; a second press does nothing, `esc`, `ctrl+r`, the focus of the terminal and a new generation end it, and its answer is dropped; the footer says `Checking what differs from feat...`): `gitread.ReadPathsChangedBetween(from, to)`, `diff --raw -z --no-renames <head> <tip>` of the `Read` profile (tree to tree: no file of the work tree is read, no content compared; `--no-renames` makes a rename list its old path too), or `ls-tree -r -z --name-only --full-tree <tip>` when HEAD is unborn (every path of the target differs from nothing), bounded at 8 MiB (about a hundred thousand paths) with `Truncated` said. The hashes are the ones displayed, validated before they reach a `Revs`. **`gitgraph.SwitchOverlap(status, differing)`** (pure, `FuzzSwitchOverlap`) says which changed file the switch could overwrite: a path of the status (staged, not staged, untracked, renamed at either name, in conflict, a submodule) overlaps a differing path when they are the same, when the differing one is under it (an untracked directory, `dir/`, with a file the target has under it) or it is under the differing one (a file here, a directory there, or the other way round). It is **stricter than git**: a staged file whose content equals the target's is a hit and git would let it through. A false refusal, never a loss.

- **A hit is a refusal, with nothing changed and git never asked**: `Local changes would be overwritten by switching to feat: a.go, b/c.go and 3 more` (`switch-overwrite`, Warn; three names, each cut from its front at 14 cells, the count of the rest always said, as `local-changes` is). `TestASwitchThatWouldOverwriteAChangedFileIsRefusedAndChangesNothing` compares the status, the index and the bytes of every file before and after, and counts that git was not started, for a staged file, a file not staged, an untracked file the branch adds, an untracked directory, a file where the branch has a directory and the other way round.
- **A status cut, or a list of differences cut at its cap, with no hit seen, is a refusal too**: `Too many files to check before switching to feat: switch in a terminal` (`switch-unchecked`; the status case is greyed, the list case is said at the press, and a list cut at its cap is refused for a clean tree too, since a submodule or a settings file past the cap would not be seen): no overlap can be told, and a cap never turns into an acceptance.
- **No hit is the confirmation** (a `ChoiceModal`, not `Safe()`: Cancel is last and has the focus, `←→` chooses, `enter` answers, `esc` cancels, no letter answers, Rule 135): `Switch to feat?`, `Your local changes go with you: a.go, scratch.txt` (the list of the Changes level, three names and the count) and `None of them differs between the two branches.` Git decides what moves (the changes go along) and the message says so **before** the action.
- **A detached HEAD asks when commits would be left on no branch** (GG-27, `gitview/switch_orphans.go`), whatever the work tree holds, and reads first like a tree with changes (`handleSwitch`: the refusals below, and what the question can say, are known before it opens; a detached HEAD with no refusal starts the read of `startSwitchRead` even on a clean tree). **One read** of `gitread.ReadUnreachable` ("The commits a detached HEAD would leave behind") for the commit HEAD is on, made in the Cmd of that read and only after `inspectSwitch` found no refusal; an attached HEAD starts nothing more (`TestAnAttachedHeadReadsNothingAboutCommitsLeftBehind`). The decision (`leftBehind`, `handleSwitchRead`):
  - clean tree, detached HEAD, nothing left behind: the switch starts at once, no confirmation (`TestADetachedHeadWhoseCommitsAreCarriedAsksNothing`);
  - commits left behind (`behindSome`): the confirmation asks, with the lines of `gitgraph.LeftBehind` and `gitgraph.KeepThemHint` (`2 commits are on no branch and will be left behind: 1a2b3c4d fix the thing`, `1 commit is`, `More than 1000 commits are` past the cap, the subject through `subject`: drawable and masked);
  - the read failed or has no reader (`behindUnknown`): the generic question, `gitgraph.LeftBehindUnknown`, `HEAD is detached at 1a2b3c4d: DevDesk could not tell whether commits would be left on no branch.`, which asks all the same; a failure is never taken for "nothing" (`TestAReadThatFailedAsksTheGenericQuestionAndNeverGuessesZero`);
  - a tree with changes: the lines about the changes come first (`Your local changes go with you: ...`, `None of them differs between the two branches.`), then the lines about the commits, then the notices (`newSwitchModal`).

  **The recovery line names the key** (GG-28): `gitgraph.KeepThemHint` is `To keep them, cancel and press N: it creates a branch at <short sha>.` After `esc` the view is still on the Branches level, and `N` there starts the branch at the commit HEAD is on, which is the commit the question names ("Creating a branch"); the view offers no recovery through the reflog. None of these sentences is a refusal, so none is in the registry.

  **The Run reads it again** (`switchWrite`, after the paths and before git): `now.stillTrue(told)` accepts a read that finds nothing left (the question over-warned, nothing is lost) or exactly what the user was told, an unreadable answer included; anything else is `repository-changed` (`RereadEverything`), nothing starts, **except a read that could not be made** (a timeout, a broken reference) when the user was told something else: the repository did not necessarily change, so that is `check-failed` (Error, no reread) with the cause left in the journal from the Cmd (`TestARereadThatFailsInTheRunIsACheckThatFailedNotAChangedRepository`); `readLeftBehind` returns `(leftBehind, error)` and a read of the question that fails logs `ERROR [ui/gitgraph] read commits left on no branch: ...` (git's words made drawable) while the question stays the generic one (`TestAReadOfTheQuestionThatFailsIsInTheLog`) (`TestAReferenceDeletedAfterTheQuestionRefusesTheSwitch`, `TestACommitLeftOnNoBranchBetweenTheReadAndTheRunRefusesTheSwitch`, `TestTheQuestionIsNotTheAnswerWhenHeadMovedAfterIt`). The comparison is not atomic: a reference deleted or a commit made in the few milliseconds between that read and git is not seen (written limit, as for the status in "Before a write"). Cost: 6 processes, 8 with a subject, once for the question and once in the Run (`TestWhatTheReadOfTheCommitsLeftBehindCostsInProcesses`).

The confirmation freezes `switchTarget{gen, branch, tip, head Basis, carried, total}`, numbered by `switchGeneration` (a counter of the package, moved in `Update`); the pick (`switchPickedMsg{gen}`) reads the availability again, finds the branch in the references, and compares the branch, its tip and what the view displayed (HEAD and the digest of the status) with the frozen target: another is `Repository changed since it was displayed — refreshed, try again`, everything is read again and nothing starts (`TestTheQuestionIsAskedAgainWhenTheRepositoryChangedUnderIt`). A confirmation left open while the view is elsewhere is closed when the view is entered again. A clean tree that becomes a dirty one between the press and the check is the check's: the digest of the status is in the basis, and `recheck` refuses.

**The Run**, after the check before a write (audit, LFS gate, HEAD and status against the basis, locks of `HEAD`, the index and `refs/heads/<branch>`): the tip of the branch is read again (`gitread.ReadBranchTip`, `rev-parse --verify --quiet refs/heads/<b>^{commit}`: gone is `Branch not found`, another commit is `Repository changed...`), then the unfinished operation (`gitlock.InProgress`, an Lstat of a handful of names and no process beyond the check of the repository), then the paths the branches differ on once more (`inspectSwitch`, below: the same function as the read of a tree with changes, for a clean tree too), and then git, **under `context.WithoutCancel`**: once git has started the user cannot stop it (a polite signal to a checkout leaves the files of the other branch in the work tree, and a kill leaves them half written); **the time limit still applies**: past `switchTimeout` (5 minutes) the executor ends git's process group and the result is `Switch did not complete: HEAD is on <b> — check logs` (`switch-incomplete`, with the files of the other branch that were written left in the work tree). **`esc` cancels nothing while a switch runs** (`Write.Uninterruptible`): the footer says `Switching can't be interrupted once started`, the operation does not read `stopping` and `:jobs` is not asked to stop the run, so nothing says `Cancelling...` for a checkout that goes on; the result is the plain one, `Switched to feat` or the failure (`TestEscWhileTheSwitchRunsSaysItCannotBeInterrupted`, `TestAFailedSwitchAfterEscIsStillAFailure`). The few milliseconds before git starts are not stoppable by `esc` either.

**What the status cannot say (`inspectSwitch`, in the Cmd of the read and again in the Run, a clean tree included).** It reads the paths the branches differ on (`gitread.ReadPathsChangedBetween`: `diff-tree -r -z --raw --no-renames`, which prints the mode of each side) and decides three things, the first refusal ending it, in this order: the submodules, the ignored files, the filter drivers.

- **A submodule the branch replaces.** The executor reads a status with `--ignore-submodules=dirty`, so the files of a submodule (an untracked file, a modification) are not in the status of the repository that holds it, and a branch that turns the submodule into a file, a link, a directory of tracked files or nothing makes `git switch` (without `--recurse-submodules`) delete the folder with the work nobody committed, with exit 0: measured on git 2.47.3, `git`'s own refusal is no net here. A path that is a gitlink in HEAD and not in the branch (`ChangedSet.Gitlinks`) whose folder holds anything (`folderHoldsFiles`: an Lstat and a `ReadDir`, in the Cmd, links not followed) is refused: `Switching to feat would delete the files of a submodule: libs/sub — switch in a terminal` (`switch-submodule`), git never started, every byte of the repository and of the submodule as it was (`TestASwitchThatReplacesASubmoduleWithFilesIsRefused`: an untracked file and a modified file, replaced by a file, a link and a directory of files, for a clean tree and for one with changes). It is **conservative, and GG-26b looked at narrowing it and did not** (D229): the files of the submodule are not read, so a clean, populated submodule is refused too (`TestACleanButPopulatedSubmoduleTheBranchReplacesIsStillRefused`), and so is one that has a nested submodule with work in it. Proving a submodule clean would take a status inside a second repository (its own configuration, which no profile has audited, a status that must not use `--ignore-submodules=dirty` and that recurses into its nested submodules), its ignored files, which are lost too, and, for a submodule with an embedded `.git` directory, its whole history; a submodule that stays one (at another commit) and the empty folder of one never initialized go through (`TestASwitchThatLeavesASubmoduleItIsAtAnotherCommitGoes`, `TestASwitchThatReplacesAnEmptySubmoduleFolderGoes`). A submodule the switch **leaves** on the old commit (the recursion is off on the command line, so `submodule.recurse=true` changes nothing: `TestASubmoduleLeftOnTheOldCommitShowsAsAModifiedPointerAndRecursionIsIgnored`, with the raw `git -c submodule.recurse=true switch` as the control that does move it) is `submodule: pointer modified` in the Changes level the next read shows, and the work inside it is as it was.
- **An ignored file the branch tracks** (`ignoredRefusal`, `gitgraph.IgnoredOverwrite`, pure, `FuzzIgnoredOverwrite`). Git replaces an ignored file with the branch's own without a word (measured on 2.47: exit 0) unless it is given `--no-overwrite-ignore`, which the view always gives and which stays the net; the view says it first, with the sentence the story fixes: `Ignored files would be overwritten by switching to feat: .env, build/out.js and 3 more` (`switch-ignored`, git not started, the file as it was). Nothing is read when the branch adds no path (`ChangedSet.Added`: the paths the branch has and the current commit has not; from an unborn HEAD every path of the branch). Otherwise `ReadIgnoredFiles` lists the ignored files with directories collapsed, and the pure function compares them with the added paths: the same path; a directory of the branch where an ignored file is; a file of the branch where an ignored directory (or a file under it) is. A collapsed directory the branch adds a path under says nothing about a file at that path, so those directories are listed again, and only for the paths the branch adds under them (a second read with those paths as literal pathspecs, at most 64 of them, else the directories themselves, at most 64: `narrowedTo`): a build folder the branch commits some files of is the case, and a `node_modules` the branch adds one file in is read for that file and not file by file. A path that is itself an ignored file at the ancestor of an added path inside such a directory is not asked for (git's own refusal is the net there). A listing cut at its cap, or more directories than one read may take, is `switch-unchecked` after a hit already seen is said (a cap is never an acceptance). The files are the work tree's text, made drawable, each cut from its front at 14 cells and the count of the rest always said, and nothing is opened (`TestAnIgnoredFileTheTargetTracksIsRefusedBeforeGitAndStaysIntact`: the same file, a file where a folder is, a folder where a file is, a file in an ignored folder, a deep one, a pattern that matches a directory, each for a clean tree and one with changes, the bytes compared; `TestAnIgnoredFileTheOtherBranchTracksIsNeverReplaced` keeps the raw `git switch` as the control and git's own refusal as the net, with a reader that cannot see the file; `TestTheIgnoredFilesAreReadNarrowlyAndACapIsNeverAnAcceptance`). An ignored file at no path the branch has is not in the way (`TestAnIgnoredFileTheTargetDoesNotTrackIsLeftAlone`). On a file system that ignores case the comparison is by bytes and git's refusal is the net.
- **The filter drivers the branch puts in play** (`filterGate`, `gitgraph.GateTarget`, pure). Only a driver with a program a checkout runs matters (`ReadFilterDrivers`: one `config` read with no listing; none declared, the usual case on a machine with no git-lfs, ends it there). Then the `filter` attribute of the paths the switch writes (the differences the branch has, not the ones it removes) is read from **three places and the drivers of all count**: the work tree (`ReadWorktreeFilters`, any git from the minimum), which holds the rules the branch does not change (HEAD has `*.bin filter=lfs` and no `.bin` file, and the branch adds one: `TestARuleTheBranchDoesNotChangeStillRoutesTheFileItAdds`, on a real git and on the answer of a git older than 2.40) and an attribute file nobody tracks or that is ignored, which git reads when it writes a file under that folder and a commit does not hold (`TestAnAttributeFileNobodyTracksStillRoutesTheFileTheBranchAdds`, with the raw `git switch` that starts the smudge program as the control); the **index** alone (`ReadIndexFilters`), which holds a staged attribute file the user emptied on disk (git reads the index before the work tree when it writes: `TestAStagedAttributeFileTheWorkTreeNoLongerHoldsIsRead`, with the raw switch as the control), and the **target commit** (`ReadTargetFilters`, git 2.40), which holds the rules the branch changes. What decides: another driver than lfs that the machine declares and a file is routed to is refused, `Switching to feat would run a filter program of this machine on its files: switch in a terminal` (`switch-filter`, the user's own program on files nobody looked at; the name of the driver is the repository's text and is never shown); files routed to `lfs` are Git LFS's, so with no `git-lfs` the refusal is `Git LFS is not installed: some files would not be restored correctly` (`lfs-not-installed`, the number is not known), with it the switch goes on and `This action may download LFS files from the network` is said with the result and, when a confirmation opens, in it (`Write.Notes`, read by `doWrite` after `Run` and put in front of the notices of the check, each once); a branch that changes `.lfsconfig`, removal included, while sending files to LFS is refused, `Switching to feat changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal` (`switch-lfs-config`: the server the smudge talks to is not the one the check read, and `.lfsconfig` is read by git-lfs from a work tree the checkout is changing); a branch that only changes `.gitattributes` and writes no file the rules send to a filter switches, which the first version refused (`TestABranchThatOnlyChangesTheLFSFilesSwitchesWhereGitCanReadThem`). **When the attributes of the target commit cannot be read** (a git older than 2.40, which the executor refuses before any process starts, or an answer cut at its cap, `Judged` false) the work tree's attributes still decide for the files the branch does not touch, and for the attribute files the branch **changes or removes** (`AttributesChanged`, counted on every path of the differences: a file the branch removes stops overriding the rules above it, `TestARemovedAttributeFileThatKeptAFolderOutOfARuleIsSeen`) the conservative rule of the first version applies: with the `lfs` filter declared, a `.gitattributes` or an `.lfsconfig` among them is `switch-lfs-config`, and with another driver declared a `.gitattributes` is `switch-filter`. **When the branch changes attribute files and the work tree holds one that no commit and no index tracks** (ignored or not, at the top or in a folder of a file the switch writes: `untrackedAttributes`, `ReadUntrackedAmong`, only asked when an attribute file is among the differences) the union is not enough: git reads the attribute files of the new index first and the work tree's for the folders the index lacks, so a macro (`[attr]m filter=evil`, which only the top file or `info/attributes` or the user's file can define) defined in one and used by the other puts a file through a driver that neither the work tree's attributes nor the commit's say alone (`TestAMacroOfTheWorkTreeUsedByTheBranchIsRefused`: the top file untracked or ignored with the use in the branch, and the use untracked with the macro in the branch, each with the raw `git switch` that starts the program as the control, which was run and did). That is refused whatever the files say, `Switching to feat changes attribute files while one of this repository's is tracked nowhere: switch in a terminal` (`switch-attributes`); more folders than one read takes (256) leave the answer not judged. **Limit, not closed:** the same mixture with a staged attribute file (a macro staged at the top and emptied on disk, used by an attribute file only the branch has) is not detected, and a tracked attribute file the work tree holds differently from the index is read as the work tree has it. So on an old git (Ubuntu 22.04 has 2.34, Debian 12 2.39) a branch that changes its attribute files is refused wherever a driver is declared; one that does not is judged on the work tree. `TestTheDecisionOnTheDriversOfTheTargetDoesNotDependOnTheMachine` holds every combination on a fake reader, whatever the machine declares (the tests that need a machine that declares no filter skip with `skipIfTheMachineDeclaresLFS`). Limit: a rule the work tree has and the branch drops routes a file this check counts (a refusal for a rule that no longer applies, never a loss).

**What git said when it did not do it**, read from whole lines at their start, the first 4 KiB, the branch asked for confirmed (`classifySwitch`, dated texts of git 2.47.3, 2.32 read from its source and not run):

| git's line | the view says |
|---|---|
| `error: Your local changes to the following files would be overwritten by checkout:` or `error: The following untracked working tree files would be overwritten by checkout:` then `\t<path>` lines, or `error: Updating the following directories would lose untracked files in them:` and `error: The following untracked working tree files would be removed by checkout:` (also what it says for an ignored file the other branch tracks) | `Local changes would be overwritten by switching to feat: <files>`, a refusal, the status read again |
| `fatal: 'feat' is already checked out at '...'` (before git 2.42) or `already used by worktree at '...'` | `feat is checked out at another worktree`: a path in git's text is never shown |
| `fatal: invalid reference: feat` | `Branch not found` |
| a lock (`Unable to create '...index.lock': File exists.`) | the machinery's `Another git process is running in this repository (index.lock)` |
| anything else, a time limit, a signal | `Switch did not complete: HEAD is on main — check logs` (`switch-incomplete`, Error; `a detached commit` or `an unknown branch` when HEAD is not on a branch or could not be read) |

**A switch git exits 0 on can still have failed (GG-26c, `gitview/switch_cut_short.go`, measured in `docs/measurements/2026-12-08-switch-cut-short.md`).** Git moved HEAD, said `error: unable to unlink old 'd/f': Permission denied` and exited 0 (a file it could not remove, or create: measured on Linux 2.47.3 and, with `Invalid argument`, on Windows 2.56.1), so the exit code is not the verdict: a switch whose standard error holds an `error:` line goes to `classifyExitZero`, and **any `error:` line on a switch that exits 0 is a failure, whatever the status says** (a clean status proves nothing: it is blind to a file git never created, and a line the view cannot read names nothing it could check; there is no "clean status means success" any more). A line that names a file of the switch is a failure of that file; a line it cannot name makes `switch-incomplete` with no count (never a count from a guess); a status that cannot be read or is cut is the same sentence. The texts read are the three measured forms, whole and from the start of the line, in a closed table (`failedPaths`): `error: unable to unlink old '<path>': <reason>`, `error: unable to create file <path>: <reason>`, `error: cannot stat '<path>': <reason>`, and the one that is `fatal:` and exit 128, measured on Windows with `core.longpaths` off, `fatal: cannot create directory at '<dir>': Filename too long`, whose path is a FOLDER on the way to the file. **A path is shown only when it is EXACTLY a path of the set the switch was to change** (`ChangedSet`, read before git), or, for the `fatal` form, exactly a parent folder of one: a prefix, an extension, another case, a dot segment or a trailing space is not read, so what git prints cannot put its own text in the footer; the first separator of the shape ends the path, so a name that holds `: ` is cut there, is not in the set and is not read. A sentence with no name says `a file` (`whatFile`). The reason picks the sentence: `File name too long` and `Filename too long` are `switch-path-too-long`, any other reason `switch-file-failed`, and `switch-file-in-use` only on proof (below); A name that holds `: ` is said `a file` in every `Cannot update ...` sentence (`whatFile`), so that a file name cannot imitate the proof sentence (`Cannot update x: it is in use by another process`). Git's words go to the log only (`switchSaidError`: the first three `error:` / `fatal:` lines of the whole text, each read up to 4 KiB (`maxSwitchText`) before it is made drawable, credentials masked, a line over 160 characters cut in the middle, 60 from the start and the rest from the end, so the reason, which is at the end, survives). Only a line about something git could not CREATE (`unable to create file`, `cannot create directory`) expects the file to be there afterwards (`failedPath.wantsPresent`: counted, and looked at with `Lstat`); a file git could not remove (`unable to unlink old`) or look at is one the branch may delete, and a file that is gone is not left behind.

**`NotUpdated` (`gitgraph.NotUpdated(status, set)`, pure, `FuzzNotUpdated`) counts the files a switch did not write.** It returns the paths of the set the status read AFTER git still reports (modified against the branch it moved to, a removed file left behind as untracked, a file under an untracked folder: the status is read with every untracked file listed, `UntrackedAll`), once each, in the order of the set. A submodule (the set's `Gitlinks`, or a status entry that is one) and an ignored file are left out; a status cut at its cap, one that skipped or hides records, or a set cut at its cap makes the answer unknown (`false`, no count). A file git could not create is no entry of the status at all, so the files git named are added to the count when HEAD moved to the target (`countWith`, each once), and are not when HEAD did not move. The comparison is the status's own, never a comparison of bytes here; on Windows the raw harness status also listed files the switch had written (CRLF content; the cause is derived, not measured), so the count must come from a read made the way the switch ran, never from a raw one.

**The file is "in use by another process" only on proof (`internal/fileinuse`, GG-26c).** Git says nothing of a lock: on Windows it said `Invalid argument` for a file another handle held open, the same words it may say for other failures of the call, so the text never earns the sentence. `fileinuse.InUse(path)` (`fileinuse_windows.go`, build tag `windows`; everywhere else it says false) opens THE FILE ITSELF for `DELETE | FILE_READ_ATTRIBUTES` and nothing else, with the whole share mode (`FILE_SHARE_READ | WRITE | DELETE`, so the probe never makes another open fail) and three flags, which are flags and not access rights: `FILE_FLAG_OPEN_REPARSE_POINT` (a link is opened itself and never followed, so no connection is made and no credential sent to a server the repository chose), `SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION` (no authentication) and `FILE_FLAG_OPEN_NO_RECALL` (a cloud placeholder is not downloaded), reads nothing, closes the handle at once, and answers true only when the system refused with `ERROR_SHARING_VIOLATION` (read from the error code, never from a text; access denied and every other error prove nothing). It is asked once, for the first file git named, only when that is a file of the set and a plain relative path of the work tree (`inWorkTree`: no empty, `.` or `..` component, no backslash, colon or NUL, no Windows device name as a component (`CON`, `PRN`, `AUX`, `NUL`, `COM1`-`COM9`, `LPT1`-`LPT9`, `CONIN$`, `CONOUT$` and the superscript variants, any case, with or without an extension) and no component that ends with a dot or a space; these refusals apply on Linux too), and never for a too-long path or a folder. A path `inWorkTree` refuses is given neither to the probe nor to the `Lstat` of the state line, and counts there as unknown (neither present nor missing). The probe runs on a goroutine and is bounded to 2 s (`inUseProbeTimeout`): one that is not back proves nothing, says false, and its late answer is dropped. The seam `fileInUse` lets Linux tests drive the sentence. `TestTheProbeAsksForNoRightToTheData` is the control that the handle carries no right to the data: it is skipped, with its reason, when the holder of the file does not refuse a read on that runner. The Windows half was only cross-compiled where it was written: its tests run in the job `Git (windows-latest)` and nowhere else.

**The state a switch cut short left is a footer line of its own (GG-26c, E4, `gitview/switch_state.go`).** The message is the cause (`Cannot update <file>`, an Error that expires with its timer); `Switch did not complete: HEAD is on <branch>, <n> files not updated` or `..., no file was changed` is a DERIVED line (no timer, Rules 110 and 128) between the blank line and the message, so `GetFooterHeight` counts it while it is shown (`switchStateHeight`). Update keeps it (`Model.left`, a `switchLeft`): `refusalError.left` (set by `namedFailure` and by the exit-0 path of `classifySwitch`, only for `switch-partial` and `switch-unchanged`) is carried by `GitOpResultMsg`, and `handleOpResult` takes it (`takeSwitchLeft`: a switch that ran and says none replaces an older state; a refusal, a cancellation and a result whose switch never ran, such as one that met a lock before git changed anything, leave the earlier state as it was). It holds the branch the switch was for and its tip, the branch it started from and its commit, the paths of the switch (the `ChangedSet` read before git) and the files git said it could not write. Every reading that asks for HEAD or the status (`startRead`, so `ctrl+r`, the focus of the terminal and the reading the result asks for, and `startReread` with HEAD or the status) starts one more Cmd, `readLeftCmd`: HEAD, a status with every untracked file listed (a collapsed folder would count files the switch never wrote), and an `Lstat` of the named files; its answer recounts with `gitgraph.NotUpdated` (`switchLeft.recount`): partial is true while HEAD is on the target at its tip and the count is not 0, `no file was changed` while HEAD is on the original branch at its commit and nothing of the switch is changed; HEAD elsewhere, detached, on the same branch at another commit (HEAD moved on), or a count of 0 removes the line. A named file the view would not look at (`inWorkTree` refuses it) or could not `Lstat` is unknown: when the count would be 0 only because of it, the last line stays. A read that fails or a status cut at its cap keeps the last line (nothing is guessed, and the last measurement is the best there is). The plain `switch-incomplete` sentence is never kept and never counted. The line is not said twice: while the message is that very sentence (git said an error nobody measured, no file is named) it is the message, and the line takes its place when it expires. The file name is only in the message. Limits: the line lives in the view, so leaving it (`esc` out of the git view, another view) loses it, and coming back shows none until the next read says something that is true; and when a read fails the last measurement is kept, which can be stale. Tests: `switch_partial_line_test.go`.

A line git rewords falls to the last row, never to a wrong success. Git's own words are in the log (`refusalError.LogText`) and nowhere else. After a failure in the middle of a checkout HEAD and the index are the ones before (git commits the index only on success), some files of the target may be written, the changes that went along are untouched (their paths are not in the difference) and the next read shows them; recovering may need commands that discard them, so it is done in a terminal.

**What runs.** No hook of the repository (`post-checkout`, `reference-transaction`, `post-index-change`: `TestASwitchRunsNoHookOfTheRepository`, each on two identical repositories, the raw `git switch` firing the first as the control), no file system monitor, no filter driver of the repository (a local one is refused by the audit: `TestNoVectorRunsDuringASwitch`, the 27 vectors of the harness through the view, skipped under Windows with its reason since no trap is armed there; the control, a plain `git switch` on a second armed repository, reaches the three hooks and the monitor, which the test requires; the others it does not reach are logged), no signing program, no submodule updated, no `checkout.guess`, `checkout.defaultRemote` or `checkout.workers` effect that matters. The user's own filter drivers (git-lfs's smudge) do run: the LFS gate of the check applies to `ActSwitchBranch` as to `F` (`lfs-not-installed` refuses, `lfs-may-download` is said with the result, "Submodules and Git LFS"); what the attributes of the **target** would do is read and said before (`GateTarget`, above).

**Limits.**
- **A checkout is not atomic.** A full disk, a smudge that fails or a time limit leaves files of the other branch written with HEAD on the old one (above). Mitigated by the absence of a stop by the user once git started and by the `switch-incomplete` sentence, not removed; the 5-minute limit itself ends git's process group, so a very large checkout is cut mid-way and says `switch-incomplete`.
- **LFS with a private server.** The `WriteLocal` profile empties `credential.helper` and its settings reach git-lfs through `GIT_CONFIG_COUNT`, so a smudge that needs credentials fails in the middle of a checkout. 26b announces that the switch may download; it cannot know whether the server needs credentials, so the limit stays.
- **Filters the machine declares globally and attributes it reads elsewhere.** `check-attr --source` reads the attribute files of the commit, the repository's `info/attributes` and the user's attributes file, not the work tree's; a driver declared only in the repository's configuration is refused by the audit before. A pointer file is not downloaded by DevDesk, so the notice is the only word before the download.
- **Narrowing the submodule refusal** was not done (above, D229).
- **Stricter than git** (above), and not exact for sparse checkouts: a path git keeps out of the work tree (`skip-worktree`) is git's to protect and is not looked at by the overlap.
- **The overlap compares bytes, so it is case-sensitive.** On a file system that ignores case (WSL2 on `/mnt/c`, a mounted Windows or macOS volume) `README` and `readme` are two paths to it and one to git: a changed `readme` is not seen as a file a branch that changes `README` could overwrite. Nothing is lost: git refuses and the footer says it (`Local changes would be overwritten`, from git's own list).
- **A race of a few milliseconds** between the check and git: git's own refusal (it has no force option here) is the last net, and is classified as above.
- **Not run:** git 2.32 (the minimum job runs `gitexec`, `gitaudit` and `gitread`: `--end-of-options` with `switch` is read from `builtin/checkout.c`, where the option is stripped for a command that takes no pathspec, and a leading dash after it is literal on 2.47), macOS and Windows (every write is greyed there, D211; a Windows checkout with `core.autocrlf` is GG-26c's).

### Creating a branch (GG-28)

`N` at the Graph and Branches levels (GG-28, DEVDESK-930) makes a branch (`gitview/branch_form.go` the form, `branch_create.go` the write). It is the fourth user of `startWrite`
(`Op: ActCreateBranch`, `Touched: RereadRefs` for a creation alone and `RereadEverything` with the switch, `Uninterruptible`). Changes and Stash keep their cells (`Not available yet`).

**The form** is `Model.branchForm` (nil while closed; `InEditMode()` is true while it is open, so no letter is a key and `?`, `q` and `:` are text; a paste reaches the field only, its line
breaks made spaces by the input, Rule 111). Opening it is `handleNewBranch` in `Update` and starts **no process** (`TestOpeningTheFormStartsNoGitAndACheckOfTheNameStartsTwoProcesses`): it freezes
`startRef`, the FULL hash of the commit under the cursor (Graph; the commit whose files are listed while they are) or of the commit HEAD is on (Branches), and the name of a refused creation comes back as `Model.branchDraft`.
One availability, `createAvailability(needsRow)` (`newBranchAvailability` is its reading with the row of the Graph level; the header and the key read that, and `createPrecheck` reads the same function without the row, since the form froze the commit): a repository with no commit (`ReasonNoCommit`), the Graph level with no row (`Nothing is selected`) and the platform
(D211, writes greyed outside Linux and WSL2). A bare repository, a partial clone and an unfinished operation do not grey it: the command reads and writes no file. A registry that holds the repository
says `An operation is already running on this repository` at Warn when the key is pressed. Stops: the field, `Create`, `Create and switch`, `Cancel`; `enter` and `down` in the field go to `Create`
and start nothing, `←` `→` are the cursor in the field and the choice on the buttons, `esc` closes the form from every stop, `tab` does nothing and no letter answers a button (Rule 135).

**The name** is judged in `Update` at every change (`nameErrors`, one sentence at Error in the footer, derived, and the field underlined through `components.InvalidMarks`, Rule 140): the rule of the registry
(`gitgraph.BranchNameProblem`), then a branch of the list the view holds with that name (`BranchExists`) or that it would be a folder of or sit in, or differ from by case alone (`BranchConflict`). An empty field is an error
only after a refused `Create`. For a name the local rule lets through, git is asked (`gitread.CheckBranchName`, two processes): ONE Cmd at a time, numbered by `branchCheckSeq` (a counter of the package, moved in `Update`),
for the last value only (when an answer comes for a value that is no longer the text, the check goes again for the text then); the answer of another form (`branchFormSeq`), of another number or of another repository is dropped.
`Create` is active only when the verdict covers the text in the field (`Checking the name...` at Warn, said again by `enter`); a verdict of no is `Git does not accept this name`, a check that failed is
`check-failed`, and neither starts anything. A reader with no check is a refusal, never a yes (`reader.checkBranchName`).

**The write** starts when a button is pressed (the form closes when the write has started, not before; a refused start leaves the form open) with `Write{Op: ActCreateBranch, Gate: ActSwitchBranch (only for "Create and switch"), Refs: refs/heads/<name>, Touched: RereadRefs (RereadEverything for "Create and switch"),
Uninterruptible, Switched, Precheck, Run}`. The order of the Run: the context; the name by git again (`GitRefusesThisName`); no branch with that name (`gitread.ReadBranchTip`, else `BranchExists` and the references are read again);
the frozen commit still exists (`gitread.ReadCommitExists`, else `repository-changed`); for "Create and switch" only, `prepareSwitch` (every check of a switch, before anything is made); then ONE command,
`branch --no-track --end-of-options <name> <full hash>` (profile `WriteLocal`, in `branch_create.go` alone: `TestTheBranchCreationNeverForces` reads the source of the package, `--no-track` makes a `branch.autoSetupMerge`
that would track the start point inert, `TestNoUpstreamIsSetWhateverTheConfigurationSays`), run under `context.WithoutCancel` (esc says it cannot be interrupted once started, as for a switch); then, for "Create and switch", `execSwitch`.
The command's own lock is the machinery's (`commandFailure` leaves a lock git met to `lockFailure`); a name another terminal took after the Run's own read is git's whole line `fatal: a branch named '<name>' already exists` (anchored at the start, for the name that was asked only, measured on git 2.47.3 under `LC_ALL=C`, which the executor sets: `branchAlreadyExists`), said as `branch-exists` (a refusal, the references read again, nothing moved); any other failure is `branch-not-created` with git's words in the log only.
The sentences (`gitgraph.BranchCreatedAt`, `BranchCreatedAndSwitched`; the footer is cut from its end, so the name gives way to the fact and the end of each sentence, as `CreatedNotSwitched` does: `BranchExists`, `BranchNameConflict` (the two names share the cells left, a short one kept whole), `BranchNotCreated` and the two success sentences fit 80 cells with a name of 60 cells or more, `TestTheSentencesOfACreationKeepTheirEndWithALongName`): `Created feat at 1a2b3c4d`, `... — HEAD is still detached` (HEAD detached and no switch), `Created feat and switched to it`. **A creation alone is not gated** (decision of the orchestrator, 2026-12-08, reversing the first reading): it writes no file, so the refusal `Git LFS is not installed` and the notices `may download LFS files` and `Submodules are not updated` (which describe a switch) would be about a switch that does not happen; `ActCreateBranch` is neither in `filesTouched` nor in `recursing`, `Write.Gate` is empty, and no LFS read is made for it (`TestCreateAloneIsNotGatedAndCreateAndSwitchIsGatedLikeASwitch`). **"Create and switch" is gated as a switch is**: `Write.Gate = ActSwitchBranch` makes `recheck` and `filesFacts` read that action for LFS and the recursion. The key table still declares `branch` then `switch` for the action as a whole and lists `lfs-not-installed` for it (`switchesSometimes` in `files_test.go` holds both). The result keeps `Op`, and `teachesLFS` drops what the check read of LFS after a creation that switched (`GitOpResultMsg.switched`), as it does after a switch.

**What a creation alone reads again** is the references (`RereadRefs`): it moves no commit, no file and no HEAD, so the loaded pages, the lanes, the cursor and what the view knows of LFS are kept and `relabelCommits` draws the Refs column again from the new list (`TestACreationAloneReadsOnlyTheReferencesAndKeepsThePlaceInAPaginatedHistory`: 60 commits in three pages, the cursor 8 rows from the end, no second `log`). "Create and switch" reads everything, since HEAD and the files move.

**`Write.Switched`** is read after `Run` and sets `GitOpResultMsg.switched` on every result path; `takeSwitchLeft` keeps the state a switch cut short left when `Op == ActSwitchBranch` or `switched` (and `ran`, as before).
A switch git refused after the branch was made changed nothing, so `switched` is cleared there and the earlier state stays.

**"Create and switch"** uses the same halves as a switch: `prepareSwitch(ctx, reads, repo, target, tool)` and `execSwitch(ctx, repo, reads, target, set)` (extracted from `runSwitch`, which behaves as before; `execSwitch` gives `switchRun`
a context nothing cancels). The target is `switchTarget{create: true, branch: <new name>, tip: <start>}`: no check reads the branch, and the commits-left-behind check is skipped when the start is the commit HEAD is on (the new branch
carries them all). The button is greyed by `switchStateRefusal(name)` (the unfinished operation, conflicts, a partial clone, an incomplete status, the platform, and the bare repository), the same function `switchRefusal` ends with; pressing it
says the reason at Warn and the form stays. A clean tree on a branch starts at once; a tree with changes, or a detached HEAD with a start other than HEAD, goes through the read of a switch (`startSwitchRead`, `handleCreateRead`):
a refusal (`switchReadRefusal`, shared with `handleSwitchRead`) is a footer message and the form stays open with its text, else the confirmation `Create feat and switch to it?` (`newSwitchModal`, the lines of GG-26a and GG-27, Cancel focused)
and its pick, compared with the display (`handleCreatePicked`). A start equal to HEAD asks nothing; the form says `Your local changes stay as they are.` when the tree has changes. If git refuses the switch after the branch was made, the branch stays and
the result is `created-not-switched` at Warn (`gitgraph.CreatedNotSwitched(name, reason)`, a failed result with the registry's sentence); **Every other error of the switch after the creation says the branch was made too** (`afterTheBranchWasMade`, `branch_create.go`; the footer is cut from its end, so the fact comes first): a lock git met (`lock-held`'s sentence as the reason), `switch-incomplete` and a named failure of GG-26c are all `Created feat — not switched: <their own sentence>` (Warn, the registry's level for the code; the outcome stays `failed` for what git began). What the error held stays: the state a switch cut short leaves (`Model.left`, so the derived line and its recount are unchanged), what to read again (everything) and git's words in the log (the original sentence and cause are the cause of the new one). A cancellation is left as it is. A refusal or a lock changed nothing, so no state is kept for it (`TestALockMetBySwitchAfterTheCreationSaysTheBranchWasMade`, `TestAFailedSwitchAfterTheCreationSaysTheBranchWasMade`, `TestASwitchCutShortAfterTheCreationSaysTheBranchWasMade`, `TestTheNameOfTheCreatedBranchIsPutInFrontOfAFailureThatKeepsItsState`).

**The draft**: a creation that is refused or fails leaves its name in `branchDraft` for the next `N` (the check of the name goes again); a success or `created-not-switched` clears it, and so does entering the view again.

**Written limits.** The collision of a name with another by case alone (`Main` against `main`, which matters on a case-insensitive file system such as WSL2's `/mnt/c`, and for a reference that sits in `packed-refs`) and the `a/b` against `a` prefix are judged on the list of branches the view holds in memory (`BranchConflict`), which is capped at `MaxRefs` (5 000 a kind), and the Run reads again only the EXACT name (`branchTip`) before the command: a branch that appeared since, or one beyond the cap, is met by git's own refusal (`fatal: cannot lock ref ...`, `branch-not-created — check logs`; only the whole `a branch named ... already exists` line is read, `branchAlreadyExists`). A name equal to a tag or to `<remote>/<branch>` is accepted: git makes the branch and then says `refname is ambiguous` wherever the short name is used. The form opens with the focus on the name field, then `Create` (`enter` or `down`), not on `Create` as the brief said: an assumed deviation, so that typing starts at once (D236). `esc` after the write started says `Creating a branch can't be interrupted once started` for a creation alone and `Switching can't be interrupted once started` for "Create and switch" (`Write.UninterruptibleNote`, `operation.note`; `TestEscAfterACreationStartedSaysWhatCannotBeInterrupted`). The local rule is stricter than git's (`@`, a name ending in `_HEAD`, a name starting with `refs/`, a name that is exactly 40 or 64 hexadecimal digits in either case: `gitexec.WholeHashName`, `A branch name cannot be a full commit hash: git would read it as the commit`); a name git would accept is refused for those. A whole hash is refused because `git rev-parse <hash>` answers the OBJECT and not the branch of that name (measured on git 2.47.3, capital letters and a 64-digit name in a sha256 repository included, with a warning that the refname is ambiguous; in a sha1 repository a 64-digit name is not masked and is refused all the same, the rule not knowing the repository), and a branch made so is read as the commit by every tool. What git does not mask is accepted: `a/<40 hex>` (a part of a path, resolves to the branch), 39 or 41 digits, an abbreviation (`TestAFullHashNameIsMaskedByTheObjectAndRefused`). `@{-1}` is expanded by git, so the check requires that
`check-ref-format` prints the name back. The writes are greyed outside Linux and WSL2 (D211); git 2.32, Windows and macOS were not run for this path. The comparison of the start commit and the creation are not atomic (a few
milliseconds, as for any write).


### Deleting a branch (GG-29)

`D` on a local branch of the Branches level (GG-29, DEVDESK-931, D237) deletes it when it is merged, and never forces anything (`gitview/delete_branch.go`; the words and the decision are `internal/ui/gitgraph/branch_delete.go`;
the read is `gitread.ReadBranchMerge`). It is the fifth user of `startWrite` (`Op: ActDeleteBranch`, `Touched: RereadRefs`, `Uninterruptible`, no `Gate`: a deletion writes no file of the work tree, so the LFS and the
recursion gates do not apply, `TestDeletingABranchDeclaresTheBranchCommandAndTouchesNoFile`). `D` on a remote branch or a tag is greyed with the reason of the key table (`GitReasonRemoteBranchNotDeletable`); nothing here deletes a
remote-tracking branch or a tag (`TestADeletionNeverReachesARemoteTrackingBranch`, `TestNoDeletionOfARemoteBranchIsSpelledAnywhere`).

**One availability** (`deleteBranchRefusal`, read by the header, the key and `deletePrecheck`, Rule 130), from what the view displays and with no process: the current branch (`branch-delete-current`, `Cannot delete the current branch`), a
branch another work tree has (`branch-elsewhere`, shared with the switch), a name the executor cannot take literally (`branch-delete-name-unsafe`: `HEAD`, `@{-1}`, which git EXPANDS into the previous branch and deletes that one,
measured), a detached HEAD, an unfinished operation (`gitlock.Detect`) and the platform (D211). Pressing a greyed key says the reason at Warn and starts nothing.

**The read.** A press that is not greyed starts ONE numbered Cmd (`startDeleteRead`: `deleteReadSeq`, a counter of the package moved in `Update`, `Model.deletePre`; the footer says `Checking feat...`; a second `D`
does nothing, and `esc`, `ctrl+r` and a new generation end the read, a stale answer or one of another repository is dropped: `TestTheReadOfDIsNumberedAndEndedByEscAndByAReread`). `gitread.ReadBranchMerge` is two commands, 4 processes
(`TestReadBranchMergeCostsTwoCommandsAndFourProcesses`): a `for-each-ref` of `refs/heads/<name>` matched on the whole name (the branch now: its tip, whether it is current or checked out in another work tree, its upstream and track),
then, only when the branch is still on the tip the view froze, `rev-list --count --max-count=1001 <tip> ^<head>` (`MaxUnmerged` 1000, a cap, never a zero on a failure: `ErrInvalidRequest` starts nothing, every other failure is an error
and the zero value). A branch that moved is `Found` with its new tip and no count; the view compares the tips (`repository-changed`), a branch that is gone is `branch-not-found`, a read that fails or a view with no such read
(`reader.branchMerge` nil) is `check-failed`: a branch is never judged merged on a read that did not answer.

**The decision** is `gitgraph.JudgeDelete(DeleteFacts)`, pure (`FuzzJudgeDelete`), in this order: the current branch, another work tree, a name that is not literal, **commits HEAD does not hold** (`branch-not-merged`,
`feat has 3 commits not merged into main`, `more than 1000 commits` for a capped count, `HEAD` for a detached one; a capped count is never "merged"), **commits ahead of an upstream that exists** (`branch-not-in-upstream`,
`feat has 2 commits not pushed to origin/feat`). What is left goes on, with at most one notice that the confirmation says: `branch-unpushed` (no upstream, or an upstream that is a local branch) or `branch-upstream-gone`.
The two conditions are D237's: git alone compares the branch with its upstream when it has one, and with HEAD only otherwise.

**The confirmation** is a `ChoiceModal` (`Delete feat (was 1a2b3c4d)?`, `Delete` and `Cancel`, Cancel focused, not `Safe()`, no letter answers) frozen as a `deleteTarget` (branch, tip, `Basis`) and numbered by
`deleteGeneration` (a counter of the package). The pick (`deletePickedMsg`, an `Answer`) reads the availability again and compares the target with the display (`deletePrecheck`, which `startWrite` asks through `Write.Precheck`),
and `startWrite` runs the check before a write (HEAD, status, audit, lock). **In the Run** (`runDelete`) the branch is read again and judged once more (`repository-changed`, `branch-not-found`, or the verdict's refusal), then ONE command:

```
git branch --delete --end-of-options <short name>
```

(`WriteLocal`, under `context.WithoutCancel`; `Write.Uninterruptible`, so `esc` says `Deleting a branch can't be interrupted once started` and cancels nothing). **The executor is the safety net** (`internal/gitexec/branch.go`,
`checkBranchDelete`, called from `checkBranch` when `--delete` is given): `Opts` is exactly `--delete`, no `--quiet` (the view reads the `Deleted branch` line), `-D`, `--force`, `--remotes` or `--all`; ONE name, since with several git
deletes the ones it can and fails for the others; a name a switch may be given (`SwitchableBranch`); no path. `--delete` left `branchForms`. A name that starts with a dash is literal after `--end-of-options`, and a name like a file
is no path to it (`TestABranchNamedLikeAnOptionOrAFileIsDeletedByItsOwnName`). The static guard `TestTheBranchDeletionNeverForces` (`gitview/delete_guard_test.go`) reads `delete_branch.go` and fails on any forcing, listing,
moving or remote-reaching option, on `push`, `update-ref`, `checkout` and the like.

**What git says** is read from whole lines of git 2.47.3 (`classifyDelete`, the dated table `measured_delete_test.go`, `docs/measurements/2026-12-08-branch-delete.md`, replayed by `TestMeasuredDeleteTextsReplayOnThisGit`), each
confirming the branch the deletion ASKED for: `error: the branch '<name>' is not fully merged` is `branch-delete-unmerged` (Warn: the branch or HEAD moved, nothing was deleted, git's advice to force it is not repeated),
`not found` is `branch-not-found`, `cannot delete branch '<name>' used by worktree at '<path>'` is `branch-elsewhere`, a lock is the machinery's (`gitlock.InText`, extended for the message of `branch --delete`, which prints
`could not delete reference ...: cannot lock ref`), and anything else (a signal, the time limit, a line that names another branch, a text nobody measured) is `branch-not-deleted` (Error, `<name> was not deleted — check logs`), git's
words in the log only. A line `Deleted branch x (was <short>).` that is not the one asked for is logged and does not change the result (`parseDeleted`).

**The three cases of the story, measured.** A, merged into HEAD and ahead of its upstream: git refuses (`not fully merged`) after a warning; the view refuses first. B, merged into its upstream and not into HEAD: git DELETES it, exit 0,
with `warning: deleting branch 'b' that has been merged to ...`; the view refuses first (`not merged into main`) and never reaches git, and if it did the success would be said at Warn (`Write.Warned`, set from a `warning:` line of
standard error). C, accepted by the view and refused by git (a picture out of date): the branch and the repository stay as they were. **Taken away with the branch:** its `branch.<name>.*` configuration and its reflog; the
remote-tracking branch stays (`TestDeleteRunsOneSafeDeleteAndTheBranchGoesWithItsConfigurationAndItsReflog`). The one thing that survives is the commit, which is why the sentence says it.

**The kept line (`Write.Keep`, `kept.go`).** A success says `Deleted feat (was 1a2b3c4d) — N creates it back` (the commit of the frozen target, not git's abbreviation, the name cut at 36 cells) in the footer message AND on a
footer line of its own that has no timer (`Model.kept`, `keptLine`, `keptHeight` through `GetFooterHeight`, derived at every render, Rules 110, 124 and 128): the commit is what `N` needs to make the branch again, and the message
expires after 3 s. `GitOpResultMsg.kept` carries it; `takeKept` keeps it only for a write that RAN and ended in `OutcomeDone` or `OutcomeFailed` (a refusal and a cancellation leave the earlier line; a failure keeps nothing, so
it clears it), another write that ran replaces it, and `startRead` (`ctrl+r`, a new generation) clears it. While the message IS the sentence, the line is not drawn twice (`showsKept`). A write that gives no `Keep` is unchanged.
`Write.Warned` is the other new field: the success is then given at level Warn.

**Written limits.** The window between the read, the confirmation, the check and git is not atomic (a few milliseconds, as for any write), and git is the last net for it (`TestGitIsTheLastNetWhenTheViewWasWrong`); the view is
stricter than git where the upstream holds the commits and HEAD does not (case B). `refs/replace` is not neutralized: a replace reference changes what `rev-list` counts, and so what the read calls merged; git's own safe
delete reads it the same way. The writes are greyed outside Linux and WSL2 (D211); git 2.32, Windows and macOS were not run for this path. Commits of a deleted branch stay in the reflog of HEAD and in the object store until
git collects them; no key undoes the deletion but `N` at the commit the sentence names.

**Tests.** `gitview/delete_branch_test.go` (the key, the read, the confirmation, the pick, the Run, git as the last net, the router halves), `delete_kept_test.go`, `delete_guard_test.go`, `measured_delete_test.go`,
`internal/ui/gitgraph/branch_delete_test.go` (the decision and the sentences, 80 columns), `internal/gitread/branchmerge_test.go`, `internal/gitexec/branch_delete_test.go` (the shape, `FuzzADeletionSpec`),
the matrix rows `write-local/reference-transaction/branch-delete` and `write-local/hook.<name>.command/branch-delete`, and `internal/app/git_delete_test.go` (through the router).

### Pruning merged branches (GG-29b)

`P` on the Branches level (GG-29b, DEVDESK-1006, D238) deletes, in one write, the local branches HEAD already holds that `D` would delete alone and that have been pushed. It builds no command of its own: every
branch goes through `deleteOne`, the function `runDelete` of GG-29 became (`gitview/delete_branch.go`: it reads the branch again, judges it with the judge it is given, runs the one
`git branch --delete --end-of-options <name>`; `runDelete` is `deleteOne` with `gitgraph.JudgeDelete`, `TestRunDeleteIsDeleteOneWithTheJudgeOfD`, `TestDeleteOneTakesItsJudge`), with `gitgraph.JudgePrune`. The key is lit on any row of the
Branches level (it acts on the repository) and greyed on the other three levels with `Only the Branches level prunes branches` (`GitReasonOnlyBranchesPrunes`, in `keymap.gitGreys`). The code is `gitview/prune_branches.go`,
`prune_defaults.go` and `internal/ui/gitgraph/branch_prune.go`; the read is `gitread.ReadMergedBranches`.

**One availability** (`pruneRefusal`, Rule 130, read by the header, the key and `prunePrecheck`): the greyed cell, a detached HEAD, a repository with no commit, an unfinished operation, the platform (D211) and
`branch-prune-default-unknown`. Pressing it also refuses, at Warn, a state not read yet (`reasonStateUnread`) and an operation already running on the repository. Nothing is read in `Update` (`TestPressingPReadsNothingInUpdate`).

**The read.** A press starts ONE numbered Cmd (`startPruneRead`: `pruneReadSeq`, `Model.prunePre`, the footer says `Looking for merged branches...`, a second `P` does nothing, `esc`, `ctrl+r` and a new generation end it, a stale answer or one of another
repository is dropped: `TestTheReadOfPIsNumberedAndEndedByEscAndByAReread`). `gitread.ReadMergedBranches(ctx, repo, head)` is ONE `for-each-ref` over `refs/heads/` with `--merged=<full HEAD hash>`, `--count=<cap+1>` and the format of
`ReadRefs`, so 2 processes (`TestReadMergedBranchesCostsOneCommandAndTwoProcesses`); `--merged` is exactly `rev-list --count <tip> ^<head>` being 0, what `ReadBranchMerge` calls merged
(`TestReadMergedBranchesEqualsTheCountOfCommitsNotInHead`). A head that is not a full hash is `ErrInvalidRequest` and starts nothing; every failure is an error and the zero value, never an empty list; the cap is `MaxRefs`, past it `Truncated`.
No rule was added to the executor: `--merged` and `--count` were already in the `for-each-ref` rule, and the form is in `noFilterForms`.

**The selection** is `gitgraph.SelectPrunable(PruneFacts)`, pure, run in `Update` on the answer from what the view already holds, so it costs no process (`FuzzSelectPrunable`: a partition of the merged branches into prunable, not pushed,
protected and over the cap; each prunable branch passes `JudgePrune` with no refusal and no notice; sorted by name in bytes). Protected, and counted in one number: the current branch, a branch another work tree has, a name the
executor would not take literally, a **default branch** and any branch whose full upstream is the target of a `<remote>/HEAD`. A default branch is `main`, `master` (always), and the branch each remote's HEAD points at, read from the
symbolic remote-tracking references the view holds (`Model.remoteHeads`, `pruneDefaults`; `gitgraph.DefaultBranches`). The list is closed to the failure: when the remote branches were cut (`!TotalExact` or hidden rows), when a
`<remote>/HEAD` is not symbolic, or when a target is outside its own remote's namespace, the default cannot be told and `P` is greyed (`branch-prune-default-unknown`, Warn; a remote with no HEAD says nothing and is not a cut list). **A remote with no HEAD (audit M1, decision of the user)** is read from the same references (`Model.remotesWithoutHead`: the remote of a remote-tracking branch is the longest known remote name that starts its name, a HEAD's or the remote of a local branch's upstream, else its first segment; a remote with no branch in memory is not seen): when there is at least one, `PruneFacts.ProtectConventional` is set and `gitgraph.ConventionalDefault` (`develop`, `dev`, `trunk`, `release/` + something, the whole name) protects those names as well, counted with the others, and the confirmation says `<remote> has no HEAD: develop, dev, trunk, release/* kept too` (`N remotes have no HEAD: ...` for several). With every remote giving a HEAD, or none at all, the rule is the one above and no line is added (`TestTheConventionalNamesAreKeptWhenARemoteHasNoHeadAndTheConfirmationSaysSo`, `TestSelectPrunableKeepsTheConventionalNamesWhenARemoteHasNoHead`). `JudgePrune` is
`JudgeDelete` with one change: a branch never pushed (no upstream, or an upstream that is a local branch) is refused instead of going on with a notice, so such a branch, and a merged branch ahead of its upstream (`branch-not-in-upstream`), is
counted in `NotPushed` and kept; a branch whose upstream is gone is pruned (D238) and counted in the confirmation. At most `MaxPrune` = 100 branches go in one `P`, in name order; the rest is `Over`.

**Nothing to prune** is said in the footer at Info and opens no modal: `Nothing to prune`, or `Nothing to prune — 2 not pushed branches kept` (`branch-prune-nothing`, `branch-prune-nothing-kept`, whose `%s` is a closed phrase checked by `isPruneCount`).

**The confirmation** is a `ChoiceModal` (`Prune 3 merged branches?`, `Delete` and `Cancel`, Cancel focused, not `Safe()`, no letter answers) frozen as a `pruneTarget` (the branches as `deleteTarget`s with the tip and the `Basis` the view displayed, the counts) and numbered by
`pruneGeneration` (a counter of the package, moved in `Update`). It lists at most 20 names (`pruneMaxNames`, each through `components.Printable` and cut at 40 cells) and `and N more`, then the lines of facts in this order: `N not pushed branches kept`,
`N with their upstream gone`, `N kept (current, default or checked out elsewhere)`, `and N more merged branches are left for another P`, and last the explanation, `Each one is deleted only if it is still merged and has not moved; never forced. Their tips are written to the log.`
**How it shrinks** (`newPruneModal`, `pruneLayout`, `TestTheConfirmationFitsEightyByTwentyFourAndKeepsNamesAndTheExplanation`, `TestTheConfirmationKeepsWhatMattersAtEveryHeight`): built at the width of the viewport less 10 cells (68 at most), the richest layout that fits is drawn: the blank lines between paragraphs go first, then the lines of facts from the last one (`and N more merged branches are left for another P`, `N kept (...)`, `N with their upstream gone`, `N not pushed branches kept`), then the names go down to ONE line with `+N more` on it, then the line about the remotes with no HEAD, then the long explanation for `Never forced. Tips are written to the log.`; when even the ordinary frame has no room for a line of names and the explanation, `ChoiceModal.Compact` draws the frame without its blank lines (four more lines for the message) and the same order applies. The title, a line of names and the explanation are what stays, the buttons always; the lines of facts are drawn names first, then the line about the HEAD, the facts, the explanation; `refitPruneModal` builds it again on a resize and keeps the focus. The pick (`prunePickedMsg`, an `Answer`) reads the
availability again and compares the picture of HEAD and the status with the display (`prunePrecheck`, which `startWrite` asks through `Write.Precheck`); the tips are not compared there, each is read in the Run.

**The write** is ONE `startWrite` (`pruneWrite`: `Op: ActPruneBranches`, `Refs` the `refs/heads/<name>` of every branch, `Touched: RereadRefs`, no `Gate`, `Uninterruptible` with `esc` saying `Pruning branches can't be interrupted once started`, `Running` `Pruning 3 branches...`, no `Keep`:
`takeKept` clears the line a previous `D` kept, `TestAPruneKeepsNothingAndClearsWhatAPreviousDKept`). `runPrune` deletes the frozen branches in order and never computes the list again
(`TestThePruneNeverComputesTheListAgain`); a stop is honored before the first branch, then the lot runs under `context.WithoutCancel`. `pruneOutcome` classes each branch: deleted (`MovedAfter` when the abbreviation git printed is not the shown commit), a refusal of
`deleteOne` mapped by `refusedAs` (not found is `already gone`, `repository-changed` is `skipped (tip moved)`, elsewhere, not merged, not pushed, other), or a lock. **A lock** is read with `gitlock.InText`: the one whose `Rel` is
`refs/heads/<branch>.lock` is that branch's own, the branch is refused as `locked` and the lot goes on; any other `Rel`, `packed-refs.lock` first of all, is the repository's and **stops the lot**, the rest being `not processed`
(`TestALockOnOneBranchRefusesThatBranchAndTheLotContinues`, `TestARepositoryLockStopsTheLotAndTheRestIsNotProcessed`). The rule is measured (`docs/measurements/2026-12-09-branch-prune.md`, rows `lock-own-ref`,
`lock-packed-refs-loose-ref`, `lock-packed-refs-packed-ref` in `measured_delete_test.go`): a deletion takes the lock of `packed-refs` whether or not the branch is packed, so such a lock is in the way of every deletion, and git waits about 1 s
(`core.packedRefsTimeout`) for it before it fails, each time. A lot that ends always ends `OutcomeDone`; the sentence and its level carry the result.

**The bilan** (`gitgraph.PruneSummary`, `PruneLevel`, `PruneReport`) has the grammar of `P` on the engines' lists (`components.RemovalSummary`, `TestPruneSummaryHasTheShapeOfRemovalSummary`): `Deleted 3 branches`,
`Deleted 2 of 5 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone`, `3 branches could not be deleted (not merged)`. The parts come in a fixed order (could not be deleted, skipped, already gone, not processed), the
reasons too (`checked out elsewhere`, `not merged`, `not pushed`, `locked`, `see logs`), and no name or hash is in it (`TestPruneSummaryHoldsNoNameAndNoHash`). The level is Info when everything was deleted or already gone, Warn for a refusal DevDesk explains, a
skipped branch or one deleted at another tip, Error for `see logs` or `not processed`. **The first example is 111 cells long** and the footer is cut from its end: the head and the counts, which lead, fit 80 cells for any report of at most `MaxPrune`
branches (`FuzzPruneSummaryKeepsItsCountsInEightyCells`), the reasons may be cut. **`Write.Level`** is the new field that carries it (`func() components.Level`, read after `Run` as `Say` is, into `GitOpResultMsg.level`; `postResult` says a `Done` at the higher of
`Level` and `Warned`, and a write that sets neither is at Info: `TestAWriteThatGivesALevelIsSaidAtThatLevel`, `TestTheHigherOfWarnedAndLevelWins`).

**The log** keeps what the footer never says: `INFO [ui/gitgraph] prune: deleted feat (was <full hash>)` for each branch that went, `WARN ... prune: feat not deleted: <git's words>` for each that did not
(`TestEachDeletedBranchKeepsItsTipInTheLogAndNeverInTheFooter`). The branch goes with its `branch.<name>.*` configuration and its reflog: the logged commit is what makes it again.

**Cost.** Pressing `P` is 2 processes. A deletion is 3 processes (the version check, the listing of the configuration the `WriteLocal` profile reads for the hooks it turns off, the command) and, measured on git 2.47.3, about 4.5 ms each; with the
read `deleteOne` makes before each branch the lot is about 7 processes a branch (`TestWhatAPruneCostsInProcesses`), so 100 branches are about 700 processes. The time of a 100-branch lot with the reads was not measured.

**Written limits.** The window between the read, the confirmation and each deletion is not atomic (each branch is read again right before its own deletion and git stays the last net); `refs/replace` is not neutralized and changes what `--merged`
and `rev-list` count; git 2.32, Windows and macOS were not run (writes are greyed outside Linux and WSL2, D211); a branch that became prunable after the question is not in the lot; a default branch is the
view's reading of the `<remote>/HEAD` references it holds, so a remote whose HEAD was never fetched names none (`main` and `master` stay protected); `:jobs` shows the run as `done` even when the bilan says nothing was deleted (the outcome of the
write is the lot's, the sentence is the result).

**Tests.** `gitview/prune_branches_test.go` (the key, the read, the confirmation, the sizes), `prune_run_test.go` (the Run on real repositories of `gitrepo`, git as the last net, the locks, the log, the sentinel tests `TestPruneRunsNoHookOfTheRepository` and
`TestNoVectorRunsDuringAPrune`), `prune_defaults_test.go`, `prune_guard_test.go` (`TestThePruneNeverForces`, `TestThePruneBuildsNoCommandOfItsOwn`, `TestThePruneJudgesWithJudgePrune`, the help and the user page), `delete_one_test.go`,
`write_level_test.go`, `internal/ui/gitgraph/branch_prune_test.go` (the decision and the sentences), `internal/gitread/merged_test.go`, `internal/app/git_prune_test.go` (through the router), and the matrix rows
`write-local/reference-transaction/branch-delete` and `write-local/hook.<name>.command/branch-delete`, which `P` shares with `D`.

### Tracking a remote branch (GG-30)

`enter` on a remote branch of the Branches level (GG-30, DEVDESK-932, D239) makes the local branch of the same name without the remote's prefix, sets its upstream to the line's own reference and switches to it
(`gitview/track_branch.go`; the decision and the words are `internal/ui/gitgraph/track.go`). It is a user of `startWrite` (`Op: ActTrackBranch`, `Touched: RereadEverything`, `Uninterruptible`; `ActTrackBranch` is in `filesTouched` and `recursing` of `files.go`, so the files and LFS gate and the
submodule notice of a switch apply to it). It is **three commands, not `git switch --create --track`** (the user's decision, D239): `switch --create --track=direct` updates the index and the work tree to the target before it tries to set up the tracking, so a tracking git refuses (two remotes
that map into the same `refs/remotes/<r>/*`) leaves the branch created, HEAD where it was and the target's files staged (measured: `raw-switch-create-track-ambiguous` in `docs/measurements/2026-12-09-track-remote-branch.md`, replayed raw by
`TestTheRawSwitchCreateTrackThatTheDesignDoesNotUseLeavesTheTargetInTheIndex` as the control). The three, each `WriteLocal`, in this order:

1. `git branch --no-track --end-of-options <name> <full hash>`, the form of GG-28 (`makeBranch`, shared with the creation: `TestMakeBranchIsTheOneCommandOfTheCreationAndSetsNoUpstream`; the checks of the creation are `createChecks`, `TestCreateChecksAreTheChecksOfTheCreationInTheirOrder`);
2. `git branch --set-upstream-to=refs/remotes/<r>/<b> --end-of-options <name>` (`setUpstream`, the only caller: `TestOnlyTheTrackSetsAnUpstream`), under `context.WithoutCancel`, then the branch is read back (`gitread.ReadLocalBranch`) and its upstream, remote and merge
   reference must be the line's own, else it is a failure (`created-not-tracked`);
3. the switch of GG-26a (`execSwitch`), with its checks made BEFORE the first command (`prepareSwitch`), so a refusal of the switch makes nothing.

**The remote is never guessed.** `gitgraph.ResolveTrack(line, fetch)` (pure) redoes the derivation git makes of the remote of `refs/remotes/<X>` from the refspecs of EVERY remote (`gitread.ReadRemoteFetch`: ONE `config --get-regexp -z` of the `Read`
profile, 2 processes, the form is in `noFilterForms`; a key with no value or a cut output is `Complete == false`) and accepts only when it cannot be in doubt. The line must be a remote branch that is not symbolic and names a commit; the read must be whole; exactly
ONE remote must have a refspec whose destination matches the line's full name (none is `no remote fetches into it`, several `several remotes fetch into it`); every refspec of that remote that matches must be the standard `refs/heads/*:refs/remotes/<remote>/*`;
that remote must have no negative refspec (`its remote excludes some branches from its fetch`); **and no refspec of that remote may map the SOURCE `refs/heads/<local>` to a destination other than the line** (rule F1): git computes `%(upstream)` from the first refspec
whose source matches `branch.<b>.merge`, so `--set-upstream-to` could succeed while the upstream read back is another reference (`its remote does not fetch it under its own name`, `WhyTrackOwnName`); and the rest of the name must be one a branch can have (`gitexec.CreatableBranch`).
A destination or a source with several stars matches, so the decision refuses rather than guesses (`refspecMatches`, `refspecMapsSource`). A remote may hold a slash, so a short name has several readings (`gitgraph.TrackCandidates`): the key is greyed in `Update` only when
every reading has a local branch of that name, and the refspecs, read when the key is pressed, say which reading is the remote. The refusal is `remote-not-trackable` (Warn, `<name> cannot be tracked: <reason>`, nine closed reasons `trackWhys`, `RemoteNotTrackable` panics
on another). `TestResolveTrackAgreesWithGit` runs the decision against the real git on real repositories and `TestResolveTrackTakesTheReferencesTheViewReads` holds the inputs.

**The key.** `trackRefusal` (one reading for the header, the key and the check of `startWrite`, Rule 130, no process): the platform, a bare repository, the reasons that grey a switch, a tag or a symbolic line (`origin/HEAD`), a line that names no commit, and a local branch of
every reading's name (`local-branch-exists`, `Local branch <name> already exists`, **always**, even when that branch already tracks this line: no implicit switch, no reset, D239). Pressing it starts ONE numbered Cmd (`startTrackRead`: `trackReadSeq`, a counter of the package, ended by
`esc`, `ctrl+r` and a new generation; the footer says `Checking origin/feat...`) that reads the refspecs, decides, reads the names of the local branches again and, when the question of a switch may be asked (changes in the work tree or a detached HEAD), what the two commits
differ on and the commits a detached HEAD would leave behind. `TestPressingEnterOnARemoteBranchReadsNothingInUpdate`, `TestOpeningTheViewAndMovingOnTheBranchesLevelReadTheRemotesNothing`. **A clean tree on an attached HEAD writes at once** (`Tracking origin/feat...`); changes in the work tree or a detached HEAD open
a `ChoiceModal` (Cancel focused, no letter answers) titled `Track origin/feat and switch to it?` with the button `Track and switch`, whose message is the one of a switch (the changes that go along, the commits a detached HEAD leaves) and which fits 80 columns with two names of 60 cells
(`TestTheConfirmationOfATrackFitsEightyColumnsWithTwoNamesOfSixtyCells`). The target is frozen (`switchTarget` with its `track`, numbered by `switchGeneration`) and compared at the pick with the display (`trackCheck`, shared with the check of `startWrite`).

**The Run** (`runTrack`) reads again, in this order: the commit of the line (`gitread.ReadRemoteTip`) and the refspecs (`trackStillHolds`: a line that moved or a decision that changed is `repository-changed`, everything read again), the checks of the creation, the checks of the
switch; then the three commands. `TestTheRunReadsAgainBeforeItWrites`.

**What each failure leaves, said by the footer.** A check that fails makes nothing. The first command's `already exists` (another terminal made it) is `local-branch-exists`. A second command that fails, or an upstream that reads back as another reference, is `created-not-tracked`
(Error, `Created <name> — its upstream is not <upstream> — not switched: check logs`; the two names share the cells the line leaves, the new branch first; HEAD, the index and the files are as they were; git's words are in the log only). **A `config.lock` another process holds**, met by the second
command, is the machinery's `lock-held` with the state it left (the branch made, no upstream, not switched) kept on the `kept` line (`Write.Keep`, `TestASetUpstreamThatFailsLeavesTheBranchWithoutUpstreamAndDoesNotSwitch`, `TestAConfigLockThatIsThereBeforeTheWriteStopsItBeforeTheBranchIsMade`). A switch
refused or failed after the upstream is `created-not-switched` (GG-28's code, `afterTheBranchWasMade`: the branch is kept with its upstream, `TestASwitchRefusedAfterTheTrackKeepsTheBranchAndItsUpstream`). The success is `gitgraph.BranchTrackedAndSwitched`, `Created feat tracking origin/feat and switched to it`.
`esc` after git started says `Switching can't be interrupted once started` and cancels nothing. The three codes `local-branch-exists`, `remote-not-trackable` and `created-not-tracked` are in the registry table and listed by `ActionRefusals(ActTrackBranch)` with the reasons of a switch.

**The executor is the safety net.** `checkBranchSetUpstream` (`internal/gitexec/branch.go`, called from `checkBranch` when `--set-upstream-to` is given): `Opts` is exactly `--set-upstream-to=<ref>` glued, with `ValidRemoteTrackingRef` (`refs/remotes/<remote>/<branch>`, never a short
name, `refs/heads/...`, a tag or a pattern, never looser than `git check-ref-format`: `TestTheRemoteTrackingRuleNeverAcceptsWhatGitRefuses`, `FuzzValidRemoteTrackingRef`), ONE name `CreatableBranch` accepts (without a name git acts on the CURRENT branch), no path, no other option. `--set-upstream-to`
used to be exempt from `branchForms`: the hole is closed (`TestSetUpstreamIsNoLongerExemptFromTheShape`, `TestASetUpstreamIsTheOneShape`, `FuzzASetUpstreamSpec`), and the command writes the configuration of that branch and nothing else (`TestASetUpstreamWritesOnlyTheUpstreamOfTheBranchItNames`).
`checkSwitch` refuses `--track`, `--track=direct`, `-t`, `--no-track` and every creation (`TestNoFormOfTheTrackingCreatesABranchBySwitching`), and the options left the rule's list. The static guards `TestTheTrackNeverForces` and `TestOnlyTheTrackSetsAnUpstream` (`gitview/track_guard_test.go`) read the source of the package.
`--unset-upstream` stays exempt in `checkBranch` (pre-existing, no production caller; a follow-up removes it, F2).

**What runs.** The row `Track remote branch` of "What runs, action by action" lists `branch`, `branch` and `switch` (`write-local`), with the sentinel tests `TestATrackRunsNoHookOfTheRepository` and `TestNoVectorRunsDuringATrack` (the control is the raw command; the switch's smudge control applies) and
`TestNoVectorOfTheHarnessIsReachedByASetUpstream` in the executor (every vector of the harness armed, the raw `--set-upstream-to` fired as the control, `Run` silent). `branch.autoSetupRebase` of the user still adds `branch.<name>.rebase true` to the new branch: DevDesk never pulls and does not neutralize it.

**Cost.** Pressing the key reads the refspecs (2 processes) and the names; the opening is unchanged (the remotes are read on a press only). `TestWhatATrackCostsInProcesses` counts the write.

**Measured.** `docs/measurements/2026-12-09-track-remote-branch.md` (git 2.47.3, Linux) holds the texts of the three commands, the six refusals of `--set-upstream-to` (ambiguous, unmapped, negative, gone, no branch, config lock: each wrote nothing) and the raw `switch --create --track`; the table is
`gitview/measured_track_test.go`, replayed on the git of the machine by `TestMeasuredTrackTextsReplayOnThisGit` and anchored in the note by `TestMeasuredTrackTextsAreInTheMeasurement`. The `hint:` lines are never read.

**Written limits.** The windows between the reads and each command are not atomic (git is the last net and the upstream is read back after the second command); a branch made with no upstream, or not switched, is not deleted afterwards (as D236); `refs/replace` is not neutralized; a remote whose configuration holds a
refspec this decision cannot read is refused (fail closed); git 2.32, Windows and macOS were not run (writes are greyed outside Linux and WSL2, D211).

**Tests.** `internal/ui/gitgraph/track_test.go` and `track_agree_test.go` (the decision, against real git), `gitview/track_branch_test.go` (the key, the read), `track_write_test.go` (the Run on real repositories and a real remote pair), `track_modal_test.go`, `track_split_test.go`, `track_sentinel_test.go`,
`track_guard_test.go`, `track_help_test.go` (`TestTheHeaderAndTheHelpOfATrack`, `TestTheDescriptionOfTheHelpNamesTheTrackingAndThePrune`), `measured_track_test.go`, `internal/app/git_track_test.go` (through the router), `internal/gitexec/branch_upstream_test.go`, `internal/gitread/remotefetch_test.go`.

### Staging and unstaging (GG-31)

`space` on the Changes level (GG-31, DEVDESK-923, D241) stages an unstaged or untracked row, unstages a staged row and, on the first row, `All changes (n)`, stages every change listed after a confirmation. It is a user of `startWrite` (`gitview/stage.go`, `stage_all.go`; the decisions and the words are `internal/ui/gitgraph/stage.go`): `Op` is `ActStage`, `ActUnstage` or `ActStageAll`, `Touched: RereadStatus`, `Refs` is empty (the index is protected by the `index.lock` every write probes), not `Uninterruptible` (`esc` says `Cancelled` or `Done before the cancellation arrived`; git removes its own lock), and the key for ONE file has no confirmation: it moves a file into the index or out of it, changes no byte of what the file holds, and the same key undoes it.

**The commands** are the three closed shapes of the executor, each `WriteLocal`, built by `stageSpec` and started through the seam `stageRun` (one place for `add`, `restore` and `rm`; a test replaces it to count the starts or to make git answer a text no repository produces; global, no `t.Parallel`): `add -- <path>...`; `restore --staged -- <path>...` once HEAD names a commit; `rm --cached -- <path>` of ONE path on a branch with no commit, where `restore --staged` cannot resolve HEAD (`gitgraph.UnstageForm`). `actionRuns[ActUnstage]` declares both, as alternatives (a comment says so; the row of "What runs" reads `restore` and `rm`). Nothing here spells `-f`, `--force`, `-A`, `--all`, `-u`, `--update`, `--intent-to-add`, `--pathspec-from-file`, `reset`, `--worktree` or `--source`: `TestTheStageNeverForces` reads `stage.go` and `stage_all.go`. An ignored file is never forced in: git refuses it (exit 1, `The following paths are ignored by one of your .gitignore files:`) and the view says `<file> is ignored: DevDesk never forces it in`.

**One availability** (`stageRefusal`, Rule 130, read by the header, the key and `Precheck`; no process): the cell of the table, a bare repository, the platform, a status not read yet, no row, then what the row says: `gitgraph.StageRefusal` for a file (a conflict row, whatever its letters: `add` records it resolved and `restore --staged` erases its stages, measured, so `stage-conflict`; the unstaged row of a submodule whose folder is missing: `add` removes it from the index, `stage-submodule-missing`; a staged `A` changed since, on a branch with no commit: `rm --cached` refuses it and the executor has no force, `unstage-unborn-changed`), `gitgraph.PlanStageAll` for `All changes` (`nothing-to-stage` at Info, `stage-status-incomplete` when the status was cut or the paths pass `MaxStageArgBytes`, 512 KiB: "all" never means "a part"). A file staged and changed again (`MM`) goes both ways with no question; the version staged in between is lost (irreversible by ordinary means, said in the help). A deletion is staged (`Staged the deletion of f`); a staged rename is unstaged under BOTH paths (`StagePaths`; unstaging the new name alone leaves `D  old` in the index); an untracked folder is one row, `dir/`, and is staged as it is, with a Warn (`Staged inner/ as an embedded repository, not as its files`) when git made it a gitlink.

**The `All changes (n)` row** is always first (`changeRow.all`, `rowKey` is `all`, plain text in every cell, empty `Area`, no `Search` text so a filter hides it); `n` is the number of distinct paths a stage would stage (unstaged and untracked rows, a folder counted once, the rows `space` refuses left out). `space` on it opens a `ChoiceModal` (`Stage 12 files?`, with `N of them are folders: ...` and `N of them are deletions` lines when they apply, Cancel focused, no letter answers) frozen as a `stageAllTarget` and numbered by `stageAllGeneration` (a counter of the package, moved in `Update`, for the reason `pushGeneration` is); the pick reads the plan again, compares it with the display (`repository-changed`, then a reread, otherwise) and starts the write with exactly the frozen paths in ONE `add`. The cursor stays where it was (Q9: a series is staged with the keyboard alone); after "stage all" it goes to the first Staged row (`stageCursor`, set in `Update`, applied by `setStatus` when the read answers and forgotten at once).

**The audit is the refusal of a clean filter** (Q1 b). The audit (GX-4) refuses every write in a repository whose own files declare a `filter.*`, with the audit's sentence. The check before a stage sharpens that sentence and only that, when any refused finding of the verdict (not only the first it lists) is the clean or process program of a driver (`cleanFilterRefusal`, `recheck.go`; `Write.Converts` carries the paths the write converts): when the audit refused on a `filter.<name>.clean` or `.process` key, the repository's drivers are read (`gitread.ReadRepositoryFilterDrivers`, `config --get-regexp --show-scope -z`, scopes `local` and `worktree` only, never `command`, `global` or `system`, 2 processes) and the attribute of the paths (`gitread.ReadPathFilters`, `check-attr -z --stdin filter`, 3 processes); a path routed to a driver the repository declares gives `stage-clean-filter` (Error, `This file has a clean filter defined by the repository: staging would run it`, or `<n> files have ...`); a folder counts as routed whenever the repository declares a driver (`check-attr` reads the attribute of the folder, not of its files); a read that fails, a missing read and a path no driver routes keep the audit's own sentence. **The cost is zero when the audit accepts** (`TestTheFilterReadsCostNothingWhenTheAuditAccepts`), and the whole lot is refused, since the audit refuses the repository. The user's own global filter (git lfs, a formatter) is allowed and runs, as for `git add` (`TestTheUsersGlobalFilterIsAllowed`). A repository that routes files to Git LFS with no `git-lfs` is refused by the files gate as for a switch (`lfs-not-installed`); a stage never says `This action may download LFS files from the network`, since `add` stores into `.git/lfs` and fetches nothing (`GateFiles` leaves the notice out for `ActStage` and `ActStageAll`, Q12). Unstage is not in `filesTouched`: `restore --staged` and `rm --cached` on a commit that exists run no clean filter (measured).

**`rm --cached` on a branch with no commit runs the user's global clean filter** (class G of "What runs", measured: git compares the work tree with the staged content before it removes the entry, so the filter ran twice on an `A` entry; with HEAD present and the index equal to HEAD it did not run). A repository's own filter is refused by the audit first, so the program is the user's, and no gate was added for it.

**What git says** is read from whole lines of the first Kibibytes (`classifyStage`, dated table `gitview/measured_stage_test.go`, anchored in `docs/measurements/2026-12-11-stage-unstage.md`, replayed on the git of the machine by `TestMeasuredStageTextsReplayOnThisGit`): the ignored list (`stage-ignored`, nothing staged), `fatal: pathspec '<x>' did not match any files` from `add` and `rm` and `error: pathspec '<x>' did not match any file(s) known to git` from `restore --staged` (a path that is gone: `repository-changed`, everything read again; all or nothing, so nothing was staged), `core.safecrlf` (`stage-line-endings`, Error, `Not staged: core.safecrlf refuses to convert the line endings of <file>`), the refusal of `rm --cached` for a staged file changed since (`unstage-unborn-changed`), the lock (the machinery's `lock-held`), a path too long (`stage-path-too-long`, Error; the text is derived from the message of the C library and not measured until the Windows probe has run), anything else the generic `stage-failed` or `unstage-failed` (Error, git's words in the log only). On a success git's two warnings are read: `warning: in the working copy of '<f>', LF will be replaced by CRLF the next time Git touches it` gives a Warn `Staged <f> — git will replace LF with CRLF in it` (or `CRLF with LF`), and the embedded-repository warning gives the Warn above. "Stage all" with a conversion says it at Warn by a count and never a name (`Staged 12 files — git will convert line endings in 2 of them`, `StagedAllLineEndingsSentence`, `TestTheCRLFWarningIsSaidForAStagedLotToo`; a folder counts as one file of the lot and the count is of the files git names, which is a limit). Every sentence that holds a name is cut to fit 80 cells (`TestTheStageSentencesFitEightyColumnsWhateverTheName`).

**What runs.** The rows `Stage`, `Unstage` and `Stage all` of "What runs, action by action" list `add`, `restore` and `rm` (`write-local`), with the sentinel tests `TestAStageRunsNoHookOfTheRepository`, `TestAnUnstageRunsNoHookOfTheRepository`, `TestNoVectorRunsDuringAStage` and `TestNoVectorRunsDuringAnUnstage` (the 27 vectors; the controls are the raw `git add` and `git restore --staged`) and the matrix rows `write-local/post-index-change/add`, `/restore`, `/rm`, `write-local/core.fsmonitor/add`, `/restore` and `write-local/hook.<name>.command/add` (git 2.54).

**Cost.** The check before a write (audit, status, HEAD, locks, and for LFS ONE `config` of 2 processes, `gitread.LFSFilterDefined`: the scan of every tracked path, `LFSInUse`, runs for a stage only when a program of the `lfs` filter is declared, since `LFSUse.Active` needs one and the decision of the gate is the same without the scan), the command (3 processes: the shared version, the listing of the configuration, the command) and a status read again (`RereadStatus`); the opening is unchanged at 8 commands and 16 processes. Nothing in `Update` reads git (`TestTheListIsReadAgainByMessageAndUpdateReadsNothing`); `TestWhatAStageCostsInProcesses` counts them.

**Written limits.** The window between the check and the command is not atomic (the index lock is the last net; the status digest follows the letters git prints, so a file edited again with the same letters is staged as it is at the time of the command); a repository that declares a local filter refuses every stage, even of a file the filter does not route (D209, D210); a slow global filter can pass the one minute of `WriteLocal`, and then nothing is staged (the index is replaced whole or not at all); the folder rule of the sharpened refusal is conservative; the command line limit of Windows (32 767 characters) is not handled, so a form with `--pathspec-from-file` is for the story that ungreys writes there; git 2.32, Windows and macOS were not run (writes are greyed outside Linux and WSL2, D211), and the Windows probe and the job `Test (Windows)` were not launched.

**Measured.** `docs/measurements/2026-12-11-stage-unstage.md` (git 2.47.3, Linux): the literal names, folders, an embedded repository, a deletion, an ignored file, a missing path, a lock, the three line-ending cases, the rename restored by one path or by both, the unborn branch and its refusal, a conflict erased by `restore --staged`, and which command starts the clean filter and the `post-index-change` hook.

**Tests.** `internal/gitexec/stage_test.go`, `internal/gitread/stagefilters_test.go` (`TestReadRepositoryFilterDriversKeepsTheRepositorysScopesOnly`, `TestReadPathFiltersIsOneRecordPerPath`, `FuzzParseScopedDrivers`, `FuzzParsePathFilters`), `internal/ui/gitgraph/stage_test.go` (`TestStagePathsOfEveryKindOfRow`, `TestStageRefusalOfEveryRow`, `FuzzPlanStageAll`, `TestTheGateOfTheFilesSaysNoDownloadForAStage`), `gitview/stage_test.go` (`TestSpaceStagesTheFileUnderTheCursorAndOnlyIt`, `TestSpaceUnstagesAndTheContentStaysAsItIs`, `TestUnstagingARenameRestoresBothPaths`, `TestHostileNamesAreStagedLiterally`, which includes a name with a line feed, a leading and a trailing space and bytes that are not UTF-8, `TestTheCursorStaysInPlaceAfterSpace`), `stage_all_test.go`, `stage_refusals_test.go`, `stage_sentinel_test.go` (`TestNoVectorRunsDuringAnUnstage/unborn` runs `rm --cached` on a branch with no commit; the vectors the harness can only arm with a commit or on HEAD (`gpg.program`, `gpg.ssh.program`, `hook:post-merge`, the diff and filter ones) are skipped there), `stage_help_test.go`, `measured_stage_test.go`, the Windows files (`stage_windows_test.go`, `stage_windows_forms_test.go` with no tag, `stage_probe_windows_test.go`) and `internal/app/git_stage_test.go` (through the router).

### Committing (GG-32)

`N` on the Changes level (GG-32, DEVDESK-933, D242) commits what is staged with a message of ONE line. It is a user of `startWrite` (`gitview/commit.go`, `commit_form.go`; the decisions and the words are `internal/ui/gitgraph/commit.go`, pure). The key is the one availability `Model.commitRefusal()` (Rule 130, read by the header, the key and `Precheck`; no process): the platform (D211), then `gitgraph.CommitRefusal` over a copy of the facts (`CommitFacts`), in this order: a bare repository, an operation in progress (merge, rebase, cherry-pick, revert, am: `operation-in-progress`), unmerged entries (`commit-unmerged`), nothing staged (a COMPLETE status with no Staged row; an incomplete one with none seen leaves the key lit and git decides), an identity known to be absent, a signing program the repository's own configuration names (GG-34: a commit that signs is no refusal), hooks the probe could not list (since GG-33a a repository that HAS hooks is not refused: the field names them, "Commit hooks (GG-33a)"). A detached HEAD and a branch with no commit grey nothing.

**The press reads the identity once** (`startCommitRead`, ONE numbered Cmd, `commitReadSeq`, ended by `esc`, `ctrl+r` and a new generation; `Update` reads nothing, Rule 110). `gitread.ReadCommitConfig` is ONE `config --get-regexp --show-scope -z` over `user.*`, `author.*`, `committer.*` (name, e-mail), `commit.gpgsign` and, since GG-34, `gpg.format` and the keys that name a signing program (2 processes, `config` is in `noFilterForms`): every scope git reads, the included files too, the `command` scope dropped, the last value wins, `author.*` and `committer.*` beat `user.*` field by field, and a `commit.gpgsign` with no value or one git cannot read counts as true (since GG-34 it only decides the signing line of the field, `CommitConfig.Signs`; `Format` is the last `gpg.format` outside the command scope, empty meaning openpgp, and `LocalProgram` the closed shape of the first key that names a signing program in the `local` or `worktree` scope: the subsection of `gpg.<name>.program` is the repository's text and never comes out). `CommitConfig.IdentitySet` wants the four values non-empty, which is stricter than git (it commits `N <>`, measured). The environment never counts: the executor drops every `GIT_*` variable and the `Commit` profile sets `user.useConfigOnly=true`, so git never guesses an identity from `EMAIL` or the host name (measured). An absent identity or a signing program of the repository is refused at Warn with the field not opened, the knowledge is kept (`Model.commitKnown`) so `N` stays greyed with the sentence until the next full read (`ctrl+r`, the focus of the terminal, the end of a write), as the LFS knowledge of GG-24b. Nothing is ever written to a configuration.

**The field** (`commitForm`, `renderCommitForm`, Rules 112, 120, 131, 133): a title that says where the commit goes (`Commit to main · 3 staged files`, `First commit on main`, `Commit on a detached HEAD at 1a2b3c4`, `gitgraph.CommitTitle`), `Author › Name <email>` (and `Committer ›` when it differs; `gitgraph.IdentityLine`, drawable, 60 cells, the e-mail kept whole), a `components.WrappedInput` for the message (fold width at most 80, up to 4096 runes: a paste past that is cut by the field, so a full field is refused with `Commit message is too long: 4096 characters or more, at most 1000` (`gitgraph.CommitMessageCut`), never with a count of what was pasted), and the note `N changes not staged stay as they are` (`gitgraph.NotStagedNote`, a lower bound with `and more` when the status was cut). When the configuration read at the press says the commit will sign, the field says `Signed with your GPG key — your key agent must be unlocked` (`your SSH key` for `gpg.format=ssh`, `gitgraph.SignedWith`, 80 cells with its indent) under the hooks line (GG-34, "Commit signing (GG-34)"). There are no buttons (Q14): the field is the confirmation, the header says `enter` Commit and `esc` Cancel. `gitgraph.CleanCommitMessage` makes the typed or pasted text the one line a commit has: a line break or a tab (with the space around it) becomes ONE space, C0, DEL, C1, the bidirectional controls (U+200E, U+200F, U+061C, U+202A to U+202E, U+2066 to U+2069) and the zero-width characters (U+200B, U+2060, U+FEFF) are removed, the zero width joiner and non-joiner are kept, an invalid byte becomes U+FFFD, the result is trimmed, and the function is idempotent (`FuzzCleanCommitMessage`). A paste is a `tea.PasteMsg` (Rule 111) and fires no key. No prefix is checked, suggested or added (Q7). At `enter` the cleaned message is empty (`Commit message is empty`) or longer than `MaxCommitMessageChars` = 1000 characters (`Commit message is too long: 1204 characters, at most 1000`): the field is underlined (Rule 140, through `components.Validation`) and the footer says it at Error, nothing is started; past `SubjectCells` = 72 cells an Info hint (`Subject is 84 cells: 72 or fewer reads best in git log`) derived at every render never refuses. `esc` closes the field with no commit and keeps the RAW text as `Model.commitDraft` until the view closes (the router builds a new view on a context switch, so it dies there too); a success clears it and a failure keeps it. A detached HEAD asks after `enter`, with the message already typed (`ChoiceModal`, `Commit` / `Cancel`, Cancel focused, no letter answers, numbered by `commitGeneration`, a counter of the package): `Commit on a detached HEAD?`, `You are on a detached HEAD: this commit will belong to no branch`, `To keep it, create a branch from the Graph level with N afterwards.`; the pick compares the frozen `commitTarget` with the display (`repository-changed`).

**The write** (`commitWrite`: `Op: ActCommit`, `Refs: refs/heads/<branch>` (none when detached), `Touched: RereadEverything`, `Precheck: commitPrecheck`, and since GG-33b `Progress`, `OnCancel` and `WordsItsStop`: the commit can be stopped, see "Long and interactive hooks (GG-33b)"). `runCommit` runs in the Cmd and, in order, reads the identity and the signing again, reads the hooks again (`gitread.ReadCommitHooks`: 2 processes and a `stat` of each name) and compares their fingerprint with the one the field froze (a difference is `repository-changed`, nothing runs, "Commit hooks (GG-33a)"), reads the unfinished operation again, re-decides with `gitgraph.CommitRefusal` (a refusal here is `OutcomeRefused` with its reread), checks the context, then starts ONE `gitexec.Run(Spec{Profile: Commit, Sub: "commit", Opts: ["--quiet"], Message})` through the seam `commitRun` (a test counts it, keeps its `Spec` or makes git answer a text no repository produces; global, no `t.Parallel`) under the context of the operation. GG-32 ran it under `context.WithoutCancel` with a `Spec.Timeout` of one minute (`commitTimeout`) and an `Uninterruptible` write, because a signal in the middle of git's writes could leave a lock; GG-33b (D244) removed all three, since that lock was measured not to be left when git has its grace: the command has the profile's "none" of "Timeouts per profile" and esc ends it. The success reads HEAD once (`reader.lastCommit`) for the short hash and says `Committed 1a2b3c4 on main` (`gitgraph.Committed`: seven hex digits, the branch through `Printable` cut at 40 cells; `Committed 1a2b3c4 on a detached HEAD`; `Committed 1a2b3c4 — first commit on main`); a HEAD that cannot be read says `Committed on main` and keeps the cause in the log. The view stays on Changes with the cursor on the first row.

**What git says** is read from whole lines of both outputs, the first 4 KiB (`classifyCommit`, dated table `gitview/measured_commit_test.go`, anchored in `docs/measurements/2026-12-12-commit.md`, replayed on the git of the machine by `TestMeasuredCommitTextsReplayOnThisGit`; git prints the text of a refusal to commit on standard OUTPUT): `nothing added to commit`, `no changes added to commit`, `nothing to commit` are `nothing-staged` (and a read of the status again); the identity block is `identity-unset`; `Committing is not possible because you have unmerged files` is `conflicts-unresolved`; a lock (`index.lock`, `cannot lock ref`) goes to the machinery of GG-10 (`gitlock.InText`) and says `lock-held`; anything else is `commit-not-made` (`Commit did not complete — check logs`, Error), git's words in the log only. These codes came with the commit (`commit-unmerged`, `nothing-staged`, `identity-unset`, `commit-hooks-unknown`, `commit-not-made`; GG-33a replaced `commit-hooks` and added the codes of "Commit hooks (GG-33a)"; GG-34 removed `commit-signing` and added those of "Commit signing (GG-34)"), all listed by `ActionRefusals(ActCommit)`.

**The executor is the safety net** (`internal/gitexec/commit.go`). (1) The message is a datum, `Spec.Message`, never an option: `writeMessage` writes it to `MESSAGE` (mode 0600, `O_EXCL`) in a directory of its own (`MkdirTemp`, made absolute, mode 0700 and the user's, judged by `Lstat`, refused when it is or resolves inside the repository), `Run` adds `--file=<that path>` after the options and removes the directory when it returns, whatever the outcome (success, failure, cancellation, deadline). The message is never in argv, in the environment or on the standard input. (2) The rule of `commit` lists `--quiet` and `-q` and nothing else; `checkCommit` refuses a revision, a path, a standard input, `--allow-empty` and a message that is empty, over `MaxCommitMessage` (64 KiB), holds a NUL or is not UTF-8 (the content is never in the error); `--no-verify`, `-n`, `--amend`, `--fixup`, `--reuse-message`, `--reedit-message`, `--trailer`, `--signoff`, `--pathspec-from-file`, `--reset-author` and `--template` are refused by name (`TestNoRefusedOptionIsAPrefixOfAnAllowedOption` holds the others). (3) `forcedOpts(Commit, "commit")` is `--cleanup=whitespace`, which beats `commit.cleanup` of the repository, so a message that starts with `#` is kept (measured). (4) The profile adds `user.useConfigOnly=true`, `i18n.commitEncoding=UTF-8` (a repository in `latin1` would write a wrong header) and `commit.verbose=false`; a `commit.template` is not read with `--file` and `core.editor` is never started (measured, `TestACommitNeverStartsTheEditorOfTheUser`). Tests: `internal/gitexec/commit_test.go` (`TestACommitIsTheOneShape`, `TestTheArgvOfACommitIsFixed`, `TestTheMessageNeverReachesTheArgvOrTheStdin`, `TestTheMessageFileIsPrivateOutsideTheRepositoryAndRemoved`, `TestAMessageThatLooksLikeAnOptionIsCommittedLiterally`, `TestAMessageStartingWithTheCommentCharIsKept`, `TestACommitNeverGuessesAnIdentityNorTakesOneFromTheEnvironment`, `TestACommitWritesNoEncodingHeaderWhateverTheRepositorySays`, `FuzzACommitSpec`).

**Signing is GG-34's, the hooks are GG-33a's** (Q1, Q2 of GG-32, superseded for hooks by D243 and for signing by D245). GG-32 refused a signature when the effective `commit.gpgSign` was true or unreadable, and the `Commit` profile pointed the signing programs at a path nothing is at (`commitSignatureOff`); GG-34 removed both ("Commit signing (GG-34)"). The hooks were refused whole, and the profile turned them off, for the life of GG-32; GG-33a removed both (`commitHooksOff` is gone) and announces, fingerprints and runs them ("Commit hooks (GG-33a)"). The probe keeps three states, present, absent and unknown, and **unknown still refuses** (`commit-hooks-unknown`, never "absent" by default). `gitread.CommitHooks` (`PreCommit`, `PrepareCommitMsg`, `CommitMsg`, `PostCommit`, `ReferenceTransaction`, `PostIndexChange`, plus the hooks of the configuration, git 2.54 or later only: `hook.<name>.event`, counted unless its event is one git runs for something else than a commit: an event written in another case, one nobody knows, an empty one and a key with no value all count) is found like the hooks of a push: ONE `stat` of each name in the directory git would use (`core.hooksPath`, else the `hooks` folder of the common git directory; a link followed, no execute bit, a `.sample` or a folder is none), filled in `RepoState.CommitHooks` by the `config --get-regexp` `ReadState` already runs (its pattern gained `hook\..*\.event` and `hook\..*\.command`), so the opening is unchanged at 8 commands and 16 processes (`TestTheOpeningStillCostsWhatItCost`, `TestTheOpeningStillCostsWhatItCostWithHooksAndTheirConfiguration`); a probe that cannot judge says unknown. Husky, pre-commit, lint-staged and every Git LFS repository (`git lfs install` writes a `post-commit`) commit from DevDesk since GG-33a.

**What runs.** The `Commit` row of "What runs, action by action" is delivered. Since GG-33a the hooks are a V (the folder git would use, `reference-transaction`, `post-index-change`), G (a `core.hooksPath` or a `hook.<name>.command` of the user's own files) or R (a `hook.*` key of the repository, refused by the audit): sentinel tests `TestACommitRunsTheAnnouncedHooksAndNothingElse` (the announced hooks run and the user's monitor, pager, editors and credential helper stay silent, each with a raw control), `TestTheCommitProfileRunsTheHooksOfTheRepository`, `TestTheCommitProfileStillNeutralisesTheRest`, `TestNoVectorRunsDuringACommit`, `TestACommitNeverStartsAnEditorOrAPager`, `TestARepositoryThatNamesAProgramIsRefusedByTheAuditBeforeAnyCommit`, and the matrix rows `commit/filter.clean/commit`, `commit/core.fsmonitor/commit`. **A commit runs the user's GLOBAL clean filter when the index is racy** (measured: three runs right after a `git add`, none once something rewrote the index; the commit holds the staged content, not the work tree's): class G, with no gate added, since it is a program the user declared. The repository's own filters are refused by the audit first.

**Cost.** A press of `N` is one read of 2 processes (`TestWhatAPressOfNCostsInProcesses`). `enter` is the check of GG-10 (audit, status, HEAD, locks), the identity and the hooks again (2 + 2 processes and a `stat`), the commit (3: the check of the repository, the listing of the configuration that GG-34 added for the signing programs, and the command), one `log` for the hash and the full re-read. The opening of the view is unchanged. A commit whose field named hooks costs more ("Commit hooks (GG-33a)", "Cost").

**Written limits.** The window between the read of the hooks and the identity and the command is not atomic (a few milliseconds; `index.lock` is git's last net, and a signing program added to the repository's own files in that window does not run, since the executor replaces it by git's default; a `commit.gpgSign` turned on in it is honoured, with the user's own program, and a failure is named; a hook added in it runs, unannounced: the fingerprint is the second line and the window is the one "Commit hooks (GG-33a)" lists). A `post-commit` that fails does not undo the commit (git exits 0, measured): GG-33a says it (`committed-hook-failed`). A commit without a readable hash says `Committed on main`. An identity absent on git's side after a read that found one is said by the registry (`identity-unset`), but `N` stays lit until the next read. A commit has no time limit and can be stopped with esc (GG-33b); a stop that had to end git with SIGKILL can leave an `index.lock`, which GG-33b says and never removes. Not run: git 2.32 beyond the minimum job, git 2.54 or later (the hooks of the configuration, `hook.<name>.event`), Windows and macOS (writes greyed outside Linux and WSL2, D211) and the signing cases of "Commit signing (GG-34)" that its limits list.

**Measured.** `docs/measurements/2026-12-12-commit.md` (git 2.47.3, Linux): the identity with and without `user.useConfigOnly`, the precedence of `author.*` and `committer.*`, the configuration read and its scopes, the boolean of `commit.gpgsign`, the four texts of "nothing to commit", the unmerged entries, the empty message, both locks, `--cleanup=whitespace`, the template and the editor never read, a message that looks like options, the commit during a merge, a cherry-pick, a revert and a rebase, the order of the six hooks, the clean filter on a racy index, and a partial clone (nothing downloaded).

**Tests.** `internal/gitread/commitconfig_test.go` and `commithooks_test.go`; `internal/ui/gitgraph/commit_test.go` (`TestCleanCommitMessage`, `FuzzCleanCommitMessage`, `TestCommitRefusalIsDecidedInOrder`, `TestTheCommitSentencesFitEightyColumns`, `TestEveryCommitRefusalIsDeclared`); `internal/ui/gitgraph/gitview/commit_form_test.go`, `commit_message_test.go`, `commit_write_test.go`, `commit_sentinel_test.go`, `commit_guard_test.go` (`TestTheCommitNeverBypassesTheHooksOrSkipsAnyCheck`, `TestOnlyTheCommitUsesTheCommitProfile`), `commit_help_test.go`, `measured_commit_test.go`; `internal/app/git_commit_test.go` (through the router). See "What runs, action by action", `docs/backlog.md` D242 and the user page `docs-site/docs/reference/git-graph.md` ("Committing").

### Commit hooks (GG-33a)

A commit of the view runs the hooks git runs for a commit (GG-33a, DEVDESK-935, D243): the repository's own, a `core.hooksPath` of the user's files, and the hooks the user's configuration declares. DevDesk does not skip them and has no key that does (`--no-verify` is refused by name by the executor, and no action of the key table is a commit that skips hooks: `TestTheKeyTableHasNoActionThatSkipsTheHooks`, `TestNoKeySkipsTheHooks`, `TestTheHookSkipGuardSeesWhatItForbids`). What replaces the neutralization of GG-32 is an announcement, a fingerprint and an honest account afterwards. A hook is the repository's code run with the user's rights, at the user's explicit request; the measures below limit what it can do unannounced and what the view claims about it, they do not make it harmless.

**Measured.** `docs/measurements/2026-12-12-commit-hooks.md` (git 2.47.3, and 2.32.7 for the rows that say so; Linux): what git prints and does for a failing hook of each name, a hook that is not executable, the staged files and the work tree after a failing hook, what a hook prints and what it sees, what a hook can do to the trace2 file, and the locks held while a hook runs. The tests that freeze it are `TestMeasuredHookTextsReplayOnThisGit` and `TestMeasuredTrace2LinesReplayOnThisGit` (each fails on a text the note does not hold). It corrects the plan in four places the code follows: **git exits 1 whatever the code of a failed `pre-commit`, `prepare-commit-msg` or `commit-msg` and exits 0 when `post-commit` fails**, so the name and the code of a hook are read from trace2; a `reference-transaction` that refuses ends the commit with 128, and a failing `post-index-change` is ignored by git; trace2 on 2.32.7 carries `hook_name` too; and `reference-transaction` runs several times in one commit (five on 2.47.3), so a failure is the run that has a code, not the first of the name.

**The flow** (`gitview/commit_form.go`, `commit.go`, `commit_hooks.go`; the words and decisions are pure, `internal/ui/gitgraph/commit_hooks.go`):

1. **`N`** reads the identity and the hooks in ONE numbered Cmd (2 + 2 processes, `Update` reads nothing). A repository whose hooks cannot be listed is refused here (`commit-hooks-unknown`, the field not opened: `TestNRefusesWhenThePressCannotRuleTheHooksOut`). Otherwise the field opens with one line per fact between the identity and the message (`gitgraph.HooksLine`): `This repository's hooks will run: pre-commit, commit-msg` (names in the order git starts them, at most 72 cells, then ` and N more`), `Your configured hooks will run: lint` (the name of a hook of the configuration, drawable, cut at 24 cells, then ` and N more`), and `pre-commit is not executable: git will skip it` for each hook file with no execute bit (Q6 a). The field stays the confirmation (Q5 a, as in GG-32): `enter` commits, there is no second question and the question of a detached HEAD is unchanged (`TestTheFieldNamesTheHooksThatWillRun`, `TestTheFieldSaysAHookThatIsNotExecutableIsSkipped`, `TestTheFieldCutsALongListOfHooksAsTheRegistryDoes`, `TestAHookDoesNotGreyNAndTheFieldOpens`). The names are a closed list; the content of a hook is never read, shown or logged.
2. **The fingerprint** (`gitread.CommitHooks.Print`, a SHA-256) is frozen with the field and compared again in the Cmd, right before `git commit`: the hooks are read once more as the last thing before git, after the reads of the index and the status of step 3 (2 processes more when a hook was announced: `hooksAsAnnounced`), so those reads are not inside the window between the comparison and the `exec` of the hook; what stays is a window of the order of a millisecond, not atomic (`commitTarget.sameAs`; `runCommit`): a difference is `repository-changed`, nothing runs, the draft is kept and everything is read again (`TestAHookAddedAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestAHookEditedAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestAHookMadeExecutableAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestAHookReplacedByARenameAfterTheFieldOpenedRefusesTheCommitBeforeGit`, `TestTheHooksOfTheFieldAreComparedAfterTheQuestionOfADetachedHeadToo`). It is made of `lstat` and `readlink` only: for each of the six names the state (absent, executable, present without the execute bit, unknown), the path the walk ended at with every link resolved, and the device, inode, mode, size, mtime and ctime of that file; then the raw `core.hooksPath` with the scope it came from, and a hash of the values of the `hook.<name>.command` and `.event` keys (the values are never kept). The ctime is the date a program cannot set, so a hook rewritten at the same size with its mtime put back still changes the print (`TestEveryFieldOfTheStampIsInTheFingerprint`, `TestTheStampOfAHookIsWhatLstatSays`, `TestTheFingerprintChangesWhenWhatGitWouldRunChanges`). **It opens no hook**: a FIFO or a file nobody can read costs nothing (`TestTheFingerprintOpensNoHook`). **A `core.hooksPath` of the system or global files is the user's own choice** (Q2 b) and is probed and announced wherever it points (a company folder outside the home), except a network or device path, `~user/` and an empty value (the folder is resolved through its links before that test, so a link to a network mount is judged as the mount); a value of the repository keeps the three roots (the work tree, the common git directory, the home), and one outside them, or a probe that does not conclude, is `commit-hooks-unknown` (`TestACoreHooksPathOfTheUsersOwnFilesOutsideTheRootsIsProbed`, `TestACoreHooksPathOfTheUsersFilesIsNotTrustedWhenItCannotBeSeenInFull`, `TestTheFingerprintKnowsWhoSetCoreHooksPath`). The audit refuses a repository whose own `core.hooksPath` leaves it, and every `hook.*` key of the repository, before any write.
3. **Before git**, only when the field announced something (`len(HooksLine) > 0`): the digest of the index (`gitread.ReadIndexDigest`: ONE `ls-files --stage -z` of the `Read` profile, 3 processes, a SHA-256 over mode, object, stage and path of each entry, never a stat or a content; past 16 MiB it is `Complete == false` and says nothing) and the status with the `lstat` of each path it lists (`gitread.StampPaths`: no `..`, no absolute path, no NUL, no link followed, at most `MaxFiles`; `TestStampingOpensAndReadsNothing`; on Windows each path is opened for its attributes, see "The stamp of a path on Windows"). A commit with no announced hook reads none of it (`TestNoHookNoExtraRead`). The digest is the index, not the bytes of `.git/index`, because a failing hook rewrites the file with the same entries (measured: new inode, same digest); and it is not `write-tree`, which is a write (it takes `index.lock`, rewrites the index and runs `post-index-change`, measured).
4. **The command**: ONE `gitexec.Run(Commit)` as in GG-32. GG-33a ran it under `context.WithoutCancel`, bounded by `commitTimeout` = 1 minute (Q9 a); GG-33b (D244) replaced that: it runs under the context of the operation, with no time limit, and esc stops it and its hooks (the process group of the executor, `TestCancellingACommitStopsTheHookAndItsChildren`); a hook that calls `setsid` escapes the group (written limit). See "Long and interactive hooks (GG-33b)". No terminal and no standard input are given, so a hook that opens `/dev/tty` fails with the shell's own words (`TestAHookThatOpensTheTerminalFails`), which GG-33b recognizes and names.
5. **After git**, HEAD is read by itself (`gitread.ReadHeadCommit`, ONE `log --max-count=1`, 2 processes; never a search in the commit list, whose first page may not hold the new commit: `TestACommitIsProvedMadeEvenWhenTheCommitListDoesNotShowItInItsFirstPage`), and when the commit was not made the index digest again; then the status and the stamps of the paths read before; for a commit that was made, the files of the new commit. A hook that starts a daemon which keeps standard error open does not keep the view from reading HEAD (`gitexec.Result.CommandStarted` is true only when the process of the command started; the verdict "the commit may have been made" (`commandMayHaveCommitted`) reads it, after excluding by name a cancellation, a deadline, `ErrInvalidSpec`, `ErrWrongRepository`, `ErrGitVersionUnreadable`, `ErrGitTooOld` and `ErrUnsupportedByGit`: a refusal before the start keeps its classified sentence and reads no HEAD, and trace2 is read only if git started, so such a refusal never says "incomplete". When the commit is made in spite of an error of the executor (the output cap, an unknown error) or with the pipes held by a daemon, the Info notice `commit-hooks-incomplete` is said too (a hook announced; no new registry code) and the journal gets one WARN line, `commit: the command ended with an error after the commit was made: <fixed class phrase>`, never a word a hook printed.): "made" is still read from HEAD and its first parent, and so it is when the output went past the cap or the executor answers an error `commitEnd` does not know (`commandMayHaveCommitted`): only a cancellation, a deadline and a refused `Spec` go the ordinary way.
6. **The verdict** is `gitgraph.JudgeCommitRun` (pure, `FuzzJudgeCommitRun`, `TestJudgeCommitRunSaysWhatHappened`) over copies. **A commit is made when HEAD advanced and its first parent is the HEAD from before (none for a branch with no commit): never because trace2 says so and never because git exited 0** (`TestACommitIsMadeOnlyWhenHeadSaysSo`, `TestAHookPassedByTheTraceIsNeverTrusted`, `TestAHookThatErasesItsTraceCannotHideThatTheCommitFailed`, `TestACommitWhoseHeadCannotBeReadIsNotProved`). Then, in order: made (`Committed 1a2b3c4 on main`, or `... — post-commit hook failed (exit 5)` at Warn when a hook of that run ended with a code, or `... — post-commit hook was stopped` after an esc, GG-33b); HEAD moved some other way or could not be read (`commit-head-unexpected`); a refusal git printed (the GG-32 classes); a stop with esc (`commit-hooks-stopped`, GG-33b: before the hook that failed, since a hook ended by our own SIGTERM is not a failing hook); a hook that asked for a terminal (`commit-hook-interaction`, GG-33b); the hook that failed (`commit-hook-failed` with its name and code, `commit-hook-signal` only when git's own `died of signal N` line confirms it, `commit-hook-not-started` for code -1); an exit 1 with hooks announced and no hook in the trace (`commit-hook-failed-unknown`); else `commit-not-made`. `post-index-change` is never blamed for a commit that was not made (git ignores its failure).

**What a commit says besides its outcome** (Q1 a, Q6 a, Q7 a), each as a registry reason: `commit-hook-index-changed` (Warn: the staged files changed under a commit that was not made; **DevDesk never restores the index**, since git does not and a restoration would be an unannounced write that loses what the hook staged on purpose), `commit-hook-modified-files` (Warn: how many files of the work tree the hook touched, from the status and the `lstat` before and after, a file once; a submodule and an ignored entry never count; said only when both reads were complete), `commit-hook-skipped` (Info: git's two `hint:` lines for a hook with no execute bit, read from whole lines, CRLF read as LF, the base name kept only when it is one of the six) and `commit-hook-added-files` (Info: a commit that was made holds files that were not staged when it began, which is what a `pre-commit` that runs `git add` does, measured). `TestAHookThatStagesAFileAndFailsIsSaid`, `TestAHookThatReformatsAndFailsSaysHowManyFiles`, `TestAPostCommitThatFailsLeavesTheCommitMadeAndSaysIt`, `TestAHookThatStagesMoreFilesAndSucceedsIsCommittedAsGitDoes`, `TestAHookKilledBySignalIsSaid`, `TestAPreCommitThatFailsCommitsNothingAndSaysItsExitCode`, `TestAHookGitSkippedIsSaidAfterTheCommit`, `TestTheNoticesOfACommitThatRanHooks`. The warnings are lines of the footer of their own, one each, with no timer: a state derived at every render (`hookEffectLines`, Rules 110, 128), which survives the message that says how the commit ended and the reread the result starts, and goes when another write begins or `N` is pressed again (`TestTheEffectsOfTheHooksAreSaidWhateverTheOutcome`, `TestTheHookLineHasNoTimerAndGoesWhenTheNextFieldOpens`).

**What the trace is.** The executor sets `GIT_TRACE2_EVENT` for the `Commit` profile and only for it (Q10 a), to `trace2.json` in the private directory of the message, which `Run` removes when it returns (`TestTheTraceFileLivesInThePrivateDirectoryAndIsRemoved`, `TestOnlyTheCommitProfileSetsTrace2`). After the command it reads the file as a stream, one JSON line at a time, up to 64 MiB (every git a hook starts writes its events to the same file, and the end of the hook is the last of them), takes the session id of the first event as its own (an event of another `sid`, a nested `parent/child` one included, is not the command's: `TestParseHookTraceIgnoresWhatIsNotOfTheSessionOfTheCommand`), keeps the `child_start` of class `hook` and the `child_exit` of the same child, at most 32 runs, and names a hook only if it is one of `gitexec.CommitHookNames` (else `configured`): `Result.Hooks []HookRun{Name, Code, Ended}` (`FuzzParseHookTrace`, `TestParseHookTraceReadsTheMeasuredEvents`, `TestRunSeesAPostCommitThatFailedWhileGitSucceeded`). The file is opened with `O_NOFOLLOW|O_NONBLOCK` and judged on the descriptor (a regular file, of the current user, with one name), so a hook that replaces it with a link or a FIFO neither redirects the read nor makes it wait; when the ceiling or an open that is not safe keeps the whole trace from being read, a hook that deletes or replaces `trace2.json` included, `Result.HooksIncomplete` is set and the view says `Hook results may be incomplete` (`commit-hooks-incomplete`, Info, in front of the outcome's sentence, only when a hook was announced) instead of presenting the list as whole. The executor also sets `GIT_TRACE2_CONFIG_PARAMS` and `GIT_TRACE2_ENV_VARS` to values that match nothing: an EMPTY value switches neither off (measured on git 2.47.3: git falls back to the `trace2.configParams` and `trace2.envVars` keys of the global configuration), so a secret of the user's configuration or environment would otherwise be copied into a file a hook can read. The events git writes besides the hooks' (`cmd_ancestry`, for one) stay in the file and visible to the hooks. **It is indicative.** The hook sees the variable and can write to the file (measured: it can forge a line, or truncate its own start, leaving an exit with no name): the trace says words and codes, never whether the commit exists. Exit 143 and a SIGTERM look the same in it.

**The output panel.** What the hooks printed is on git's standard error, all of it raw. It goes in the document viewer and nowhere else: not in the footer, not in the journal, not in a file, not through MCP (`TestWhatAHookPrintsIsOnlyInTheViewer`, `TestTheLogNeverHoldsTheHookOutput`; the journal of a commit that ran hooks keeps the class, the codes of the trace and how many bytes of standard error there were, `hookJournal`). The executor keeps the first 32 KiB and the last 32 KiB of standard error (`headTailWriter`, never cutting a rune, `Result.StderrDropped` counts the bytes between: `TestRunKeepsTheHeadAndTheTailOfAHookThatFloodsStandardError`, `TestAHeadTailWriterKeepsTheFirstAndTheLastBytesPastItsLimit`), `resultOutput` puts the marker `… truncated` between the two halves, `SafeOutput` makes every line drawable, masks the credentials of its URLs before the cut, and caps at `MaxOutput` (64 KiB, Q3 a; `TestAHugeHookOutputKeepsHeadAndTailAndSaysTruncated`, `TestTheMarkerIsSaidWhenTheExecutorDroppedBytesEvenUnderTheCap`, `TestTheHookOutputIsNeutralised`: escape sequences, a bell, bidirectional marks and CRLF never reach the terminal). The view keeps the output of the last commit that ran hooks (`hookOutput`); a commit that ran hooks that printed nothing clears it, so the key never shows an older commit's text as this one's.
- **`V`** (`keymap.Pager`, the vocabulary's "open in the pager", the Changes level only) shows it at any time, and is greyed with `No hook output yet` until a commit of this view ran hooks that printed something. The plan asked for `L`; `L` is the fallback entry key of the view in `ws` (`TestOneEntryKeyAndOneFallback` keeps it free of the view), so the key is `V`. `esc` in the viewer comes back to Changes with nothing read again (the mechanism of the diff, `resuming`).
- **It opens by itself** when a hook failed, whether the commit was not made or `post-commit` failed after it was, and the git view is on screen (Q4 a): the user is looking at the failure and the words that explain it are one screen away (`TestAFailedHookOpensItsOutputByItself`, `TestAPostCommitThatFailedOpensItsOutputToo`, `TestAFailedHookOpensItsOutputOnScreenThroughTheRouter`). The router sets `GitOpResultMsg.OffScreen` when the view is not the one on screen, and then nothing opens, so the user is not taken from what they are doing (`TestTheViewerDoesNotOpenWhenTheGitViewIsNotOnScreen`). Otherwise, for a commit that printed something (a hook that exited 0 and talked), the footer says `V shows the hook output` on a line of its own with no timer, until the next write or the next `N` (`TestAChattyCommitDoesNotOpenTheOutputButSaysHowToSeeIt`; one that printed nothing says nothing: `TestAHookThatPrintedNothingOpensNothingAndSaysNothing`). The document is named after the outcome (`Hook output — pre-commit failed (exit 3)`, `Hook output — commit 1a2b3c4`, `Hook output — commit not made`), never after what a hook printed.

**Cost.** A commit with no hook announced costs what it did in GG-32: the check, the identity, the hooks, the operation and the new HEAD, 16 processes (`TestNoHookNoExtraRead`, the same eight reads, no index and no extra status). With a hook announced it adds the index digest and the status before git (3 + 3 processes) and the hooks read again as the last thing before it (2), HEAD by itself after it, and the status again, the digest again when the commit was not made, and the files of the commit when it was; the test bounds the extra at 14 processes for a successful commit and allows no command but the index, the status and HEAD (`TestWhatACommitWithHooksCostsInProcesses`). The opening of the view is unchanged.

**What a hook sees** is in "What the table settles" (`LC_ALL=C`, the network protocols cut, an empty credential helper, no terminal, no askpass, no `GIT_LITERAL_PATHSPECS`, none of the variables that skip hooks; the signing program is the user's own, "Commit signing (GG-34)"); the help of the Changes level says it (`TestTheHelpDescribesTheCommitHooksAndTheKeyThatShowsTheirOutput`, `TestTheHelpOfTheChangesLevelHoldsWithTheHookOutputAvailable`) and so does the user page.

**Decisions that changed the story's criteria.** (a) The criterion that the index is identical after a failed hook cannot be kept: git writes the real index before the hooks of a commit with no path and does not restore it (measured), so the criterion became "the staged files are unchanged, or the view says they changed", and DevDesk restores nothing (Q1 a). (b) The criterion that a failing `post-commit` is an "exit other than zero" is false for git, which exits 0 with the commit made: it is read from trace2 and said as `committed-hook-failed`, with HEAD as the proof the commit exists (Q10 a).

**Written limits.** (M1) On Windows the trace2 file would be opened by `Lstat` then `Open`, and a reparse point can be substituted between the two; not reachable today, since writes are greyed outside Linux and WSL2 (D211). (M2) `O_NOFOLLOW` protects the last component only: a hook (running as the user) can replace the private directory of the message with a link to a mount that blocks, which can block the read of the trace after git ended, a local denial of service of the reads after the command, which esc does not end (GG-33b reads them under a context the stop did not cancel), by code the user already runs. (M4) The list of variables that skip hooks (`HUSKY`, `HUSKY_SKIP_HOOKS`, `SKIP`, `LEFTHOOK`, `LEFTHOOK_EXCLUDE`, `SKIP_SIMPLE_GIT_HOOKS`, `OVERCOMMIT_DISABLE`) is incomplete by nature: a home-made hook, `PRE_COMMIT_ALLOW_NO_CONFIG` or another tool's variable can still make a hook exit 0 having checked nothing. (M5) On Linux `EvalSymlinks` turns `//host` into `/host`, so the network-path test on the resolved path does not fire; a link to a network automount point is probed (bounded by `boundedProbe`, and it is the user's own configuration). The fingerprint does not cover what a hook reads or starts itself (`.husky/_/h` and the script it sources, `.pre-commit-config.yaml`, `node_modules`, a script a `hook.<name>.command` calls, a hook that is a link to a file of someone else's: the link is resolved and stamped, the target's own sourcing is not), nor a system clock moved between the two reads. The comparison is not atomic: a few milliseconds separate the reread in the Cmd and the `exec` of the hook. A hook can lie about itself in trace2 (words only). A hook that calls `setsid` or daemonizes survives the stop of esc (GG-33b). A hook sees `LC_ALL=C`, `GIT_ALLOW_PROTOCOL=none`, an emptied credential helper and no terminal: the `pre-commit` framework fails on its first run, which clones its hook repositories, and a hook that asks a question fails. A hook that stages more files and succeeds puts them in the commit, as it does in a terminal (the notice says how many). On a `/mnt/c` mount without `metadata` every file looks executable. Not run: git 2.54 or later (the rows of `hook.<name>.command` skip with a reason, and the trace2 of such a hook was never seen), the versions between 2.33 and 2.46, Windows and macOS (writes greyed, D211; the pure parts, `SkippedHooks` over CRLF text, `SafeOutput`, `HookTouched` and the verdict, are tested on Linux with Windows texts written by hand and not measured), WSL2 on `/mnt/c`, and the real husky, `pre-commit` framework, lint-staged and Git LFS hooks (only shell scripts written for the cases).

**Tests.** `internal/gitexec` (`commit_hooks_test.go`, `trace2_test.go`, `headtail_test.go`, `measured_trace2_test.go`), `internal/gitread` (`commithooks_print_test.go`, `indexdigest_test.go`, `stamps_test.go`, `headcommit_test.go`), `internal/ui/gitgraph` (`commit_hooks_test.go`, `commit_hooks_registry_test.go`, `hook_output_test.go`), `internal/ui/gitgraph/gitview` (`commit_hooks_view_test.go`, `commit_hooks_head_test.go`, `hook_output_test.go`, `canary_commit_hooks_test.go`, `commit_sentinel_test.go`, `commit_guard_test.go`, `measured_commit_hooks_test.go`) and `internal/ui/keymap/gitgraph_hook_output_test.go`. See "What runs, action by action", `docs/backlog.md` D243 and the user page `docs-site/docs/reference/git-graph.md` ("Committing").

### Long and interactive hooks (GG-33b)

A commit of the view can be stopped with `esc`, has no time limit, and names a hook that asks for a terminal (GG-33b, DEVDESK-938, D244). It amends D242 (an uninterruptible commit bounded by one minute) and Q9 of D243 (the same minute for the hooks). A hook is the user's own program, so a test suite, a linter or a prompt can take as long as it takes: the view says how long it has run, and the user decides.

**Measured.** `docs/measurements/2026-12-19-commit-stop.md` (git 2.47.3, Linux): what the executor's stop does to `git commit` in each hook, what is left behind, and what a hook is told about the terminal. It is frozen by `TestMeasuredStopTextsAreInTheMeasurement`, `TestMeasuredStopTextsLeakNothing`, `TestMeasuredStopRowsReplayOnThisGit`, `TestMeasuredTerminalTextsReplayOnThisGit` and `TestMeasuredHookStandardInputIsDevNullWhateverGitIsGiven` (`internal/gitexec/measured_commit_stop*_test.go`; the rows that wait for the real grace take about 8 s and `-short` skips them). No process was signalled by hand: each case cancels the context of a real `Run`, which is what esc does. It corrects the plan in four places the code follows. (1) **trace2 does not say 143 for a hook our stop ended**: git dies of the same SIGTERM and never writes the end of its child, so the hook is `not ended`; the judge still reads a stop before a failing hook, which protects against a hook that really exits 143. (2) **bash `exec </dev/tty` as the last command does not commit** (exit 1); the commit is made only when something follows or after `|| true`. (3) **A stop is not always instant**: a hook that ignores SIGTERM takes the grace (2.007 s to 2.011 s), a child that left the group while it holds the output takes `waitDelay` (2.011 s), and an esc that arrives after git exited while a child holds the output takes the rest of it (1.6 s). (4) **`Run` returns `context.Canceled` for a commit that was made and a git that exited 0**: `finish` reads the end of the context before the outcome, so neither the error nor `Result.ExitCode` says whether the commit exists.

| What the stop met | Result | HEAD | Locks left |
|---|---|---|---|
| `post-index-change`, `pre-commit`, `prepare-commit-msg`, `commit-msg` | `context.Canceled`, 10 to 12 ms | not moved | none |
| `reference-transaction` `prepared` (git holds `HEAD.lock` and `refs/heads/main.lock`) | idem | not moved | none: git removes its own locks on SIGTERM |
| `reference-transaction` `committed`, `post-commit` | idem | **moved**: the commit is made | none |
| a hook that ignores SIGTERM | SIGKILL after the 2 s grace | as its row | none |
| SIGTERM and SIGKILL at once (grace 0, `reference-transaction` `prepared`) | idem, under 1 ms | not moved | **`HEAD.lock` and `refs/heads/main.lock`, 25 runs out of 25** |

**The flow** (`gitview/commit.go`, `commit_hooks.go`, `operation.go`, `write.go`; the words and decisions are pure, `internal/ui/gitgraph/commit_stop.go` and `commit_hooks.go`):

1. `commitWrite` is no longer `Uninterruptible`. It carries `Progress` (the derived line), `OnCancel` (the sentence of a stop with no commit) and `WordsItsStop`. `commitSpec` has no `Timeout`, and the command runs under the context of the operation: `context.WithoutCancel` and `commitTimeout` are gone (`TestACommitStartsWithNoTimeLimit`, `TestTheCommandOfACommitRunsUnderTheContextOfTheOperation`, `internal/gitexec` `TestACommitWithNoTimeoutIsNotStoppedByRun`). A commit with no hook announced is interruptible too (a global clean filter can run on a racy index) and is judged by HEAD the same way (`commitCall.judge`).
2. **The line while it runs** is derived at every render from the clock, with no timer and no message (`Write.Progress`, `OpProgress{Elapsed, Stopping, SinceStop}`, `opNow` the one clock, `status()` reads it, `TestTheElapsedTimeOfAWriteIsReadFromOneClockAndStartsNoTimer`, `TestTheRouterRepaintsTheElapsedTimeOfAGitWriteUnderStaticMotionAndStopsWhenItEnds`). `gitgraph.CommitProgress` says `Running commit hooks — 12s · esc stops them` (hooks announced), `Committing — 2s · esc stops it` (none), at Info with the activity dot, and from `gitexec.WarnAfter(gitexec.Commit)` (one minute) `Commit hooks still running — 1m04s · esc stops them` or `Commit still running — 1m04s · esc stops it` at Warn: **a warning and never a stop** (`TestAHookLongerThanTheWarningIsNotStopped`, `TestCommitProgressUsesTheThresholdOfTheExecutor`, `TestTheCommitProgressLinesFitEightyColumns`). After esc it says `Stopping the commit — 2s`, counted from the first esc (a second one does not restart it); the two seconds of the grace are a real state.
3. **esc** (`cancelOperation`, in `Update`) stamps the stop once (a commit posts no `Cancelling...` message: the derived line `Stopping the commit — Ns` shows at once), cancels the context, marks the run (`:jobs` reads `stopping`, then `cancelled`) and the executor ends the process group: SIGTERM, 2 s of grace, SIGKILL (GX-3, unchanged: `signalGroup` is still the one `syscall.Kill`). `Run` returns `context.Canceled` with `Result{CommandStarted, Stderr, Hooks}`. A read of `runCommit` cut by esc is the plain cancellation and git is not started (`readFailure`, `TestEscDuringTheReadsBeforeGitStartsNothingAndIsNotACheckThatFailed`).
4. **After the command, whatever esc did, HEAD decides** (`commitCall.judge`). Every read that follows runs under `context.WithoutCancel(ctx)`, each keeping its own 30 s `Read` limit (`TestWhatIsReadAfterAStopIsReadUnderAContextThatWasNotCancelled`): HEAD (`readCommitHeadAfter`), the index digest, the status and the files of the commit when hooks were announced, and, when the command was stopped, the probe for a lock. `commandStopped` is `context.Canceled` with `Result.CommandStarted`; `commitEnd` turns it into `EndedCancel`, so `commandMayHaveCommitted` reads HEAD after a stop. **Neither the exit code, nor `context.Canceled`, nor trace2, nor a line a hook printed says the commit exists or does not** (`TestAnExitCodeOfZeroIsNeverTakenForACommitThatWasMade`, `TestAForgedLineNeverMakesACommitNorUnmakesOne`, `FuzzJudgeCommitRunWhenStopped`).
5. **The verdict** (`gitgraph.JudgeCommitRun`, pure; a hook that really failed before the stop, `Ended` with a code other than 143 and 137 and not `post-index-change`, is `commit-hook-failed`, not a stop; HEAD alone says whether the commit exists) gained `End == EndedCancel`, the standard error for `NeedsTerminal` and `LockLeft`; `EndedTimeout` is gone. Made: `committed-hook-interaction` when a hook needed a terminal, else `committed-hook-failed` when a hook ended with a code, else `committed-hooks-stopped` after a stop, else the plain success. Not made: git's refusal as before, then **`commit-hooks-stopped` before any failed hook** (a hook ended by our own SIGTERM has the code 143 and is not a failing one: `endedByTheStop`), then `commit-hook-interaction` when `NeedsTerminal` and something explains the failure (a hook that failed, an exit 1 with hooks announced, an incomplete trace), then the GG-33a order. A stop before git started has no commit to judge and says the plain `Cancelled` (D220).
6. **The result keeps its number** (Q1 a, D220): `postResult` says the write's own sentence after esc when the write `WordsItsStop` (`GitOpResultMsg.ownStop`), where the other writes keep `Done before the cancellation arrived` and `Cancelled`; a stopped commit whose HEAD did not move is `OutcomeCancelled` with `OnCancel`, `Commit stopped — nothing was committed`; one that was made is `OutcomeDone` with `Committed 1a2b3c4 on main — post-commit hook was stopped` at Warn. A result of **another** number (a view built again, an operation that ended) is dropped by `Gen` and settled by the router (`TestTheResultOfAStoppedCommitIsReadAndAResultOfAnotherNumberIsDropped`, `TestTheStoppedCommitResultIsDroppedByARebuiltView`, `TestTheResultOfAStoppedWriteIsDroppedByAViewThatWasBuiltAgain`).
7. **What a stop leaves.** A stop rolls nothing back: the effects of GG-33a (`commit-hook-index-changed`, `commit-hook-modified-files`, `commit-hook-added-files`) are said after a stop too, on their lines with no timer (`TestEscAfterAHookStagedAFileSaysTheIndexChanged`, `TestEscAfterAHookModifiedTheWorkTreeSaysHowManyFiles`). **A lock found by `Lstat` after the stop is said and never removed**, as `Lock found: index.lock — writes that need it fail until removed` (`lockLeftAfterTheStop`, `gitlock.Probe` with the references the check before the write proved free; `commit-stopped-lock-left`, `TestAStoppedCommitSaysTheLockItLeftAndNeverRemovesIt`): the sentence says git's lock is there, never who left it, since another program could have made it in between; the next `N` refuses while it is held (GG-10). A commit that ended by itself probes none (`TestACommitThatEndsByItselfProbesNoLockAfterwards`).
8. **A stop does not open the hook output** (`HookOutputTitle` gives `Hook output — commit stopped` and `opens == false`): the user asked for it and is looking at the footer, and `V` keeps the output one key away (`TestAStopDoesNotOpenTheHookOutputButKeepsItForV`).

**Leaving the view stops the commit** (Q2 a). The router's `dropGitView` ends an operation that is not `Uninterruptible` and marks its run, as it does for every interruptible write, so a change of context, of configuration or of forge, or a `J` on another repository, stops the commit like esc; the result settles the run (`routeWork`) and the new view drops it (`TestDroppingTheViewDuringACommitHookStopsItAndSettlesTheRun`, `TestDroppingTheViewAfterTheCommitWasMadeSettlesTheRunAndSaysNothing`, `TestEscThroughTheRouterStopsTheCommitAndTheRunReadsStoppingThenCancelled`, `TestEscThroughTheRouterAfterTheCommitWasMadeSaysItWasMade`). `q` and `ctrl+c` are not that: see the limits.

**A hook that needs a terminal.** A hook has no controlling terminal (`Setsid`) and git gives it `/dev/null` as its standard input (`no_stdin`, measured: a hook that reads it sees the end of the file at once, so nothing blocks), so a hook that opens `/dev/tty` fails with its shell's own words. `gitgraph.NeedsTerminal(stderr)` reads **a whole line of standard error that holds `/dev/tty` and the ENXIO phrase, case aside**: `no such device or address` (glibc, musl) or `device not configured` (the libc of macOS, measured on the macos-26 runner, DEVDESK-1057), CRLF read as LF; it holds for dash (`cannot open` and `cannot create`), bash, zsh (lower case), busybox, python and node, every text of the note, and for nothing else in it. It decides a sentence and never whether a commit was made: a hook can print the line on purpose, and bash goes on after a failed `exec` (the commit is made with the line on standard error). A hook that hides the error (`cat /dev/tty 2>/dev/null`) prints nothing and is an ordinary `commit-hook-failed`. The output opens by itself for an interaction, as for any failed hook (`TestAHookThatOpensTheTerminalIsNamedAndHeadSaysWhatWasMade`, `TestAHookThatNamesTheTerminalInItsOwnWordsFailsLikeAnyHook`, `TestALineAHookPrintsOnPurposeNeverDecidesWhetherTheCommitWasMade`). In `internal/gitexec`, `TestAHookCannotReachTheTerminalOfDevDeskThroughACommit` runs a commit under a pseudo-terminal with a control that proves the test could see a leak (the hook opens the terminal, switches it to raw mode and writes on the screen without the process control; through `Run` the open fails with ENXIO and the termios are identical).

**Written limits.** (L1) **Quitting DevDesk itself** (`q`, `ctrl+c`) does not stop git: `tea.Quit` kills nothing, and git and its hooks, in a session of their own, go on and may make the commit. This was already true with the minute of GG-33a, which lived in DevDesk's process; a follow-up story is to stop git writes before quitting. (L2) **`K` of `:jobs` and the MCP `jobs_cancel` still refuse a `git-write` run**, and their sentence, `cannot be stopped once it has started`, is inexact for a commit, which esc stops from the git view. (L3) **A hook child that left the group (`setsid`, a daemon) survives the stop** and can keep git's output open, which makes `Run` wait up to `waitDelay` (about 2 s, measured). (L4) **A hook that cleans up after itself** (lint-staged restoring its stash) needs more than the 2 s grace and is killed: not measured, and what it leaves (a stash entry) is not said, only the files of the index and the work tree. (L5) The locks: SIGTERM leaves none (measured, 25 runs); an immediate SIGKILL leaves `HEAD.lock` and `refs/heads/<branch>.lock` while `reference-transaction` `prepared` runs (measured, 25 of 25), so a stop that had to wait out the grace on such a hook can leave them: that is what the probe is for. (L6) The reads after a stop are not cancellable (30 s each, and the `git-write` run holds the repository meanwhile); a second esc does nothing. The lock probe reports one lock only, the first of a fixed list (index, `HEAD`, `packed-refs`, `shallow`, `config`, the reference written, reftable). A hook that handles the missing terminal with `|| true` gives a Warn `a hook needed a terminal` on a commit that succeeded; the interaction sentence has no hook name (80 cells), the output title carries it. (L7) A hook can print the terminal line on purpose. (L8) The text is English and glibc's (`LC_ALL=C`); musl was not measured. (L9) Windows ends a commit with its job object at once (no polite signal) and is greyed anyway (D211); macOS and WSL2 are greyed or not run; git 2.32 beyond the minimum job and git 2.54 or later were not run; no real husky, lint-staged or `pre-commit` framework was run.

**Tests.** `internal/gitexec` (`commit_cancel_test.go`, `commit_terminal_linux_test.go`, `measured_commit_stop_test.go`, `measured_commit_stop_replay_test.go`, `measured_commit_stop_support_test.go`), `internal/ui/gitgraph` (`commit_stop_test.go`, `commit_stop_duration_test.go`, `commit_hooks_registry_test.go`, `refusal_test.go`), `internal/ui/gitgraph/gitview` (`commit_progress_test.go`, `commit_stop_test.go`, `commit_interaction_test.go`, `operation_progress_test.go`, `commit_docs_page_test.go`), `internal/app` (`git_commit_stop_test.go`, `git_write_progress_test.go`). See "Commit hooks (GG-33a)", "Process control", `docs/backlog.md` D244 and the user page `docs-site/docs/reference/git-graph.md` ("Stopping a commit").

### Commit signing (GG-34)

A commit of the view signs when the user's own configuration says so, with the user's own programs, and says why when the signature cannot be made (GG-34, DEVDESK-936, D245). It replaces the refusal of GG-32 (`commit-signing`, `Commits are signed in this repository: commit from a terminal for now`) and the `commitSignatureOff` of the executor. Measured in `docs/measurements/2026-12-20-commit-signing.md` (git 2.47.3, GnuPG 2.4.7, pinentry 1.3.1, OpenSSH 10.0p2, Linux; no display).

**What decides.** `commit.gpgSign`, `gpg.format` and `user.signingkey` are git's: the view never forces a signature and never switches one off, and no option of the `commit` rule asks for or skips one (`TestACommitRefusesEveryFormThatChangesSigning`; `TestTheCommitNeverSkipsSigning` reads the view and the executor for `--no-gpg-sign`, `-S` and `commit.gpgsign`, bar the profile's own lines). **The repository chooses to require a signature, never the program that makes it.** A repository that sets `commit.gpgSign=true` makes a commit started from the view use the user's key, which the audit calls safe; that is new since GG-34 and the user's own decision to commit.

**The executor** (`internal/gitexec/config.go`, `env.go`). For `Commit` alone, `commit.gpgSign` is left to the configuration; `gpg.program`, `gpg.openpgp.program`, `gpg.x509.program`, `gpg.ssh.program` and `gpg.ssh.defaultKeyCommand` are first set to git's defaults (`gpg`, `gpg`, `gpgsm`, `ssh-keygen`, empty) and the values of the system and global files are put back in the order of the listing (`signingPrograms`, the pattern of `trustedHelpers`), so a `gpg.ssh.program` of 1Password's `op-ssh-sign` runs and one of the repository never does, whatever the audit and the view said (`TestACommitUsesTheUsersOwnSigningProgram`, `TestACommitNeverRunsTheRepositorysSigningProgram` with its raw control, which starts the local program, the `gpg.ssh.defaultKeyCommand` included). The profile therefore reads the configuration: **a commit starts three processes, not two** (`TestTheCommitProfileReadsTheListing`). Every other profile is unchanged: the programs point at a path nothing is at, `commit.gpgSign`, `tag.gpgSign`, `tag.forceSignAnnotated` and `push.gpgSign` are false (`TestOnlyTheCommitProfileSigns`, `TestNoProfileButCommitStartsTheUsersSigner`), and a tag or a push never signs, in any profile.

**No terminal, no one to ask.** git runs in a session of its own with no input, so a signer that needs a passphrase fails at once (measured: 1.0 to 1.6 s for gpg with the agent start, 0.1 s for ssh-keygen) and the commit is not made. The environment keeps that so: `GPG_TTY` is dropped (measured: when it is present, `pinentry-curses` opens that terminal and draws on it, 843 bytes in the control; `TestASignatureThatNeedsAPromptWritesNothingOnTheTerminal` holds a pseudo-terminal, an agent started on it and the real pinentry, and reads 0 bytes, the raw command with `GPG_TTY` being the control), `SSH_ASKPASS` is empty and `SSH_ASKPASS_REQUIRE=never` is set (measured: without it, with `DISPLAY` set, ssh-keygen tries to run an empty askpass program, `error: ssh_askpass: exec(): No such file or directory?`; with `force` the sentinel runs; `TestAnSSHKeyWithAPassphraseAsksNobody`). `DISPLAY`, `WAYLAND_DISPLAY`, `SSH_AUTH_SOCK` and `GNUPGHOME` are inherited (D245, Q3 a). A key already unlocked, a cached gpg key or an `ssh-agent` that holds it, signs at once and the commit carries the signature (`TestAnUnlockedKeySigns`: 0.02 s for the agent).

**Try, then name.** DevDesk asks no agent beforehand (an agent's cache expires, so a probe would be stale and would reach `gpg-agent` outside `gitexec`): it commits and reads what failed. `gitgraph.SigningFailure(stderr)` (pure, whole lines only, CRLF read as LF, `FuzzSigningFailure`) gives one kind: GPG passphrase (a `[GNUPG:] PINENTRY_LAUNCHED` line and a `gpg: signing failed:` line, both needed), SSH passphrase (`Load key "<path>": incorrect passphrase supplied to decrypt private key?` or `ssh_askpass: exec()`), or another failure with one reason of a closed list (`no secret key`, `key file cannot be read`, `signing program not found`, and `signing failed` for git's own wrapper line when nothing more specific was measured). The reason never carries what the program printed: a key ID, an e-mail and the path of a key are in those lines (`TestSigningFailureReasonNeverCarriesWhatTheProgramPrinted`, `TestMeasuredSigningTextsLeakNothing`); git's words are in the log only. The texts are a dated table, `gitview/measured_signing_test.go`, anchored in the measurement note and replayed on the git, gpg and ssh-keygen of the machine (`TestMeasuredSigningTextsReplayOnThisGit`). It is read only for a commit that was not made, in the verdict of the two paths (`notMadeRefusal`, `saysSigningFailed`): after a stop and after a hook that failed (their sentences win), before git's own refusals and the generic `commit-not-made`, and a lock git met stays the machinery's (`TestASigningTextNeverHidesALockGitMet`). A commit that was made, HEAD having moved with its first parent as before, is never a signing failure whatever the text says (`TestAMadeCommitIsNeverASigningFailureWhateverTheTextSays`), and a signing failure is never read as a hook that needs a terminal (`TestASigningFailureIsNeverReadAsAHookThatNeedsATerminal`: the signers' lines say ENOTTY, not `/dev/tty` and ENXIO).

| Code | Level | Sentence | When |
|---|---|---|---|
| `commit-signing-program` | Warn | `The repository sets gpg.ssh.program: refusing to run it` | the press greys `N` (the shape is one of the closed ones, the subsection never comes out), and the check before git says the same when the audit refuses such a key (`signingProgramRefusal`; another write keeps the audit's own sentence) |
| `commit-signing-passphrase` | Error | `Signing needs a passphrase: unlock your key agent, or commit from a terminal` (76 cells) | a GPG signature that needed a passphrase |
| `commit-signing-passphrase-ssh` | Error | `SSH signing needs a passphrase: unlock your key agent, or commit from a terminal` (80 cells) | the same for an SSH key |
| `commit-signing-failed` | Error | `Signing failed: no secret key — nothing was committed` | another failure, with its reason |

The story's own sentence takes 83 cells and the footer is cut from its end, so these two are shortened to keep `terminal` at 80 columns. Nothing was committed, HEAD and the index are as they were, the message is kept as a draft, and everything is read again (`TestASignatureThatNeedsAPassphraseIsRefusedAndNothingIsCommitted`, `TestAnEncryptedSSHKeyWithoutAgentIsRefusedWithTheWordSSH`, `TestASigningFailureForAnotherReasonNamesIt`). **`pre-commit`, `prepare-commit-msg` and `commit-msg` have already run when git asks for the signature**: their effects are said by the lines of GG-33a, and pressing enter again runs them again (`TestAHookRanBeforeTheSigningFailedAndItsEffectsAreSaid`).

**The press and the key.** `gitread.ReadCommitConfig` also reads `gpg.format` and the keys that name a signing program, in the same command and the same 2 processes. A program named in the `local` or `worktree` scope (an included file counts as its includer) greys `N` with `commit-signing-program` once a press found it, by the one availability (`gitgraph.CommitRefusal`, Rule 130); a program of the system, global or command scope is the user's own and greys nothing; `commit.gpgSign` greys nothing at all. The audit keeps the subsection of a key when it is one of `openpgp`, `x509` or `ssh` (the shape `gpg.ssh.program`, `parsedKey.shown`), any other subsection stays `gpg.<name>.program`. When the commit will sign, the field has one line of its own, `Signed with your GPG key — your key agent must be unlocked` (`Signed with your SSH key — ...` for `gpg.format=ssh`, `gitgraph.SignedWith`; `TestTheFieldSaysWhatTheCommitIsSignedWith`), as it names the hooks.

**What a failure costs and where it is read.** The text of a failed signature is read only when the configuration read at the press says the commit signs (`CommitConfig.Signs`; an unreadable `commit.gpgsign` counts as true): without a signature, a text that looks like a signer's (`fatal: cannot exec '.git/hooks/pre-commit'`) stays the hook or generic sentence (`TestATextThatLooksLikeASignersIsNotOneWhenTheCommitIsNotSigned`). On the path with no hook, every failure of git (non-zero exit, no signal) now goes through `judge`, which reads HEAD: **1 to 2 processes more on a failure**, and a commit made despite a non-zero exit is `Done`.

**The journal.** The footer sentence is closed and purged (Q6, the user's decision); the standard error of a failed signature goes to the journal only, as purged lines (drawable, URLs masked, bounded). When hooks ran, only the lines of a signer's family are kept (`error:`, `fatal:`, `gpg:`, `[GNUPG:]`, `Enter passphrase for`, `Load key`) plus `hookJournal`; a hook's output is never journaled (`TestTheJournalOfAFailedSignatureHoldsOnlyPurgedLines`).

**The harness** isolates the signers: `GNUPGHOME=<isolated home>/gnupg` (0700) is in `Isolation`, `GNUPGHOME` and `DBUS_SESSION_BUS_ADDRESS` are removed, `DISPLAY` and `WAYLAND_DISPLAY` are removed from `Repo.Env()` only, `gitrepo.GPGEmptyHome(t)` gives an empty home (agent killed at cleanup), and `GPGHome` fails instead of skipping when `CI` is set and the agent's socket path is too long (it still skips for a missing gpg or ssh-keygen). A test that reached the default gpg without `GNUPGHOME` would use the real keyring: the probable cause of the empty `~/.gnupg/pubring.kbx` the measurement note reports (`TestEnvGivesGpgAHomeOfItsOwn…`, `TestTheProcessOfTheExecutorTestsNeverHasTheUsersGpgHome`).

**Time.** D244 stands: a commit has no limit and `esc` stops it, git and its signer with their process group (`TestEscWhileSigningStopsTheCommit`); a signature that waits for a passphrase is a commit that runs, and the line turns to a warning after a minute as every commit's does.

**What runs.** The `Signing` row of "What runs, action by action" is `N N N G` (the user's own program, in `Commit` alone) and the row "a signing program named by the repository's configuration" is `N N N R` (refused by the view and the audit, replaced by the executor). `ActCommit` cites the tests above.

**Tests.** `internal/gitexec/signing_test.go`, `signing_tty_linux_test.go` (the real gpg, pinentry and ssh-keygen of the machine, skipped with their reason when absent or without a pseudo-terminal), `config_test.go`; the harness `internal/testutil/gitrepo/signing.go` (`GPGHome`, `SSHKey`, `UnlockGPG`, `FakePinentry`: an isolated `GNUPGHOME`, an agent ended by `t.Cleanup`, imported by `_test.go` files only; gpg and ssh-keygen are not git, so `TestGitExecGuard*` took no exception); `internal/gitread/commitconfig_test.go`; `internal/gitaudit/signing_shape_test.go`; `internal/ui/gitgraph/commit_signing_test.go`; `internal/ui/gitgraph/gitview/commit_signing_test.go`, `commit_signing_guard_test.go`, `measured_signing_test.go`; `internal/app/git_commit_test.go` (a signing refusal that comes back off screen frees the repository). A passphrase typed as a canary appears in no footer, log or argv (`TestAPassphraseIsNeverShownLoggedOrSentToGit`).

**Written limits.**
1. **A graphical pinentry can open a window**: gpg hands `DISPLAY` to the agent (measured, with no display, so only the hand-over was seen), and a desktop user who signs through `pinentry-gnome3`, `-gtk` or `-qt` sees a window that the commit waits on; unlocking it lets the commit be made. `WAYLAND_DISPLAY` is not handed on by gpg. What such a window does when git is stopped was not seen.
2. **A pinentry can outlive `esc`.** It is a child of `gpg-agent`, outside git's process group. Measured: the real `pinentry-curses` was gone at once (0 to 1 s, 4 runs) and a fake that watches its connection too; a program that sleeps and never reads the connection stayed more than 150 s, even after the agent was ended. A graphical one was not measured. The first plan's "6 to 34 s" came from a fake of the second kind and is not a property of gpg-agent.
3. **Hooks have already run** when a signature fails (above), and a retry runs them again.
4. **The text of an ssh signer that signs nothing** (`failed reading ssh signing data buffer`) was not measured and stays `commit-not-made`.
5. **x509** (`gpg.format=x509`, gpgsm) uses the same agent and pinentry. Measured: an untrusted certificate fails with its own text, which is read as `Signing failed: signing failed`, never as a passphrase. The text of an x509 key that needs a passphrase was not produced (the key `gpgsm --gen-key` made was not protected); it is expected to be the GPG one with `gpgsm:` lines, a hypothesis.
6. **Not run**: `pinentry-mac`, gpg4win, a WSL2 relay to the Windows host (a manual item of "WSL: a manual checklist"), git 2.32 (the job `Git 2.32 (minimum)` will; ssh signing needs 2.34), macOS and Windows (the writes are greyed there, D211).
7. **The texts are those of GnuPG 2.4.7 and OpenSSH 10.0p2.** OpenSSH 8.x does not word the prompt as `Enter passphrase for "<path>": `, and gpg 2.2 was not run. `SSH_ASKPASS_REQUIRE` needs OpenSSH 8.4; an older ssh ignores it, and the empty `SSH_ASKPASS` still keeps the sentinel silent.
8. **The window between the press and git is not atomic**: the executor is the last line (it replaces a local signing program, and takes the configuration of that moment), so a `commit.gpgSign` turned on after the field opened makes the commit sign with the user's program and a failure is named, but the field did not say so.
9. **A hook can forge a signing line**: the lines decide a sentence only, and HEAD decides whether the commit exists.
10. **The repository chooses the key**: `commit.gpgsign`, `gpg.format` and `user.signingKey` are Safe, so a repository picks which of the user's keys signs, and in ssh format can aim `user.signingKey` at a FIFO: ssh-keygen blocks until `esc` (a local denial of service).
11. **The journal**: a hook can print lines of a signer's family (`error:`, `fatal:`, `gpg:`...) that reach it, and a passphrase a program echoed would not be removed.
12. **`Signed with your GPG key` is also said for x509/S-MIME**: approximate.
13. **The user's own program is run as configured**: `op-ssh-sign` or a gpg wrapper may open a prompt or a window of its own, which DevDesk does not control (class G).

### Stashing (GG-35)

`N` at the Stash level (GG-35, DEVDESK-924, D246) stashes the staged, unstaged and untracked files as one entry and remembers the entry by its full SHA. It is a user of `startWrite` (`gitview/stash.go`, `stash_confirm.go`; the sentences are `internal/ui/gitgraph/stash.go`): `Op` is `ActStash`, `Refs` is `refs/stash`, `Touched: RereadEverything`, `Uninterruptible` (git makes the entry and then cleans the work tree: ended half way it leaves both, so `esc` says `Stashing can't be interrupted once started` at Warn and the write goes on). An ignored file is never listed by the status, so `--include-untracked` never takes one and `--all` is never spelled.

**The key** is one availability (`Model.stashRefusal`, Rule 130, read by the header, the key and `Precheck`; no process): the platform (D211), a bare repository, a repository with no commit (`no-commit`: a stash needs a commit to base an entry on), then `nothing-to-stash` when the status was read COMPLETE and lists no staged, unstaged or untracked row (a conflict is not one, git refuses it). A status not read yet, or read in part, is not knowing there is nothing: the key stays lit. A detached HEAD greys nothing (`TestStashDeclaresWhatItCanMeet`).

**The confirmation** (`stashConfirm`) is the question and the only gesture: `Stash <n> file(s), including <m> untracked?`, then `Ignored files are not included.`, then the files, one per line with a marker (`+` staged, `~` changed and not staged, `?` untracked; a file both staged and changed again is ONE file, counted once, `TestAFileBothStagedAndModifiedIsCountedOnce`), at most 20 lines (`stashMaxFiles`, fewer when the window is short, so the title and the buttons stay on screen) and `+k more` for the rest; the arrows and the page keys scroll the list and nothing under it. `No` is focused. The list is **frozen when the confirmation opens**: `Yes` reads the status again in one Cmd and starts the write only when it names the same files in the same areas (and says the same about being partial); otherwise it starts nothing, says `repository-changed` and reads everything again, and a tree that became clean says `Nothing to stash` (`TestYesStartsTheStashOnTheListThatWasShown`, `TestYesStartsNothingWhenTheRepositoryChangedSinceTheConfirmationOpened`, `TestYesSaysNothingToStashWhenTheTreeBecameClean`). A name is drawn through `components.Printable` and cut to the width, the keyboard is held while the status is read, and an answer that is not the open confirmation's does nothing (`stashConfirmGeneration`, as for stage all).

**The write is three git starts in the one Cmd**, all through the seam `stashRun` (`var stashRun = gitexec.Run`; a test counts, spies or wraps it; global, no `t.Parallel`):

| Start | Profile | What it is |
|---|---|---|
| 1 | `Read` | `rev-parse --verify --quiet refs/stash`: the head of the stack BEFORE the push. Exit 1 is "no stack yet" (an empty head), a fact and not a failure; any other failure stops the write before git changes anything (`stash-failed-unchanged`), since the entry could not be told from another afterwards |
| 2 | `WriteLocal` | `stash push --include-untracked --message=devdesk <date UTC> <branch>`, the date to the minute (`2006-01-02 15:04`), the branch made drawable by `components.Printable`, or the seven digits of the commit on a detached HEAD |
| 3 | `Read` | `reflog --format=%H %gs -1 refs/stash`: the SHA and the subject of the newest entry AFTER the push, read as data (a line that is not a hash and a subject is an error, never an entry) |

**What is recorded, and what is not.** The entry is added to `internal/stashmem` only when BOTH checks pass: its SHA differs from the head read before, and its subject ends with the exact message (git prefixes `On <branch>: `). Anything else leaves an entry that exists, holds the untracked files and is **foreign** to the view, and the footer says `Stashed, but the entry is not recorded as DevDesk's` at Warn (`stash-not-recorded`): a push that another process made in between (the newest entry is not ours), a subject that is not our message, a read of the reflog that fails or answers garbage, a memory that cannot be written. A head that did not move after an exit 0 is `Nothing was stashed — the work tree has no changes` at Info, and git's own `No local changes to save` is the same. **Why:** a foreign entry must never look like ours. GG-36a and GG-36b drop and apply by SHA, and only for the entries DevDesk made; recording a SHA it cannot prove would let the user drop an entry another tool created. `stash@{0}` is a rank, not an identity (a concurrent push moves it), so it is never used to find the entry; nothing is lost either way, since the entry is in the stack.

**A failed push** says whether the files are as they were (`stashPlan.failure`): after the failure the status and the head of the stack are read again, and only when both are what the write started with is it `Stash did not complete — your files are unchanged` (`stash-failed-unchanged`); a read that fails, a changed digest or a moved stack is `Stash did not complete — check your files and the stash list` (`stash-failed-changed`), which never says "unchanged" (an entry may have been made, the files may have gone with it). A lock and a cancellation are worded by the machinery (`lock-held`, `Cancelled`).

**Worktrees share the stack** (criterion 5). A linked work tree and its main one push to the same `refs/stash`, and git does not put the work tree in the subject of a stash. So the memory is keyed by the COMMON directory (`gitread.RepoState.CommonDir`, from the `rev-parse` the state read already makes: absolute, clean, empty when git did not say it) and each entry carries the branch it was made on (empty on a detached HEAD) and the root of the work tree it was made from (`TestAStashFromALinkedWorktreeLandsInTheCommonStackAndTheCommonMemory`). The confirmation of a drop names them.

**The memory (`internal/stashmem`).** `<configuration directory>/data/git-stash/<sha256 hex of the common directory>.json`, a JSON array of `{sha, branch, worktree}`, newest first, in a directory of mode 0700 and a file of mode 0600, written to a temporary file of its own and renamed over the target (a reader never sees half a file; a failed rename leaves the previous file intact, `TestAFailedRenameLeavesThePreviousFileIntact`). `AddOwned` puts the entry first, moves a SHA already there to the front and drops the oldest entries until at most 500 entries and 512 KiB are kept, and it always keeps the entry just added; an entry that alone does not fit is refused, and a whole-list write over either cap is refused, never cut. A read refuses a file over 1 MiB (a bounded reader), and a file it cannot read (not JSON, an unknown key, a missing `sha`, an older shape of string SHAs, text after the array) is an error, never "nothing recorded", and an add never replaces it. Each field is valid UTF-8 with no NUL and at most 4096 bytes, the SHA is a full lowercase object name (40 or 64 hex digits) and the work tree is not empty. The branch and the work tree are hostile text, stored raw; whoever displays them makes them drawable first. **The file is never a source of truth for what the stack holds**: it is the set of entries the view recognizes as its own, and a SHA that left the stack is harmless.

**Written limits.** (L1) There is no lock between two DevDesk processes: two adds at once can drop one SHA (the last rename wins). The failure direction is safe: an entry that is not recorded is foreign, so it is never dropped or applied by the view, and it stays reachable with `git stash`. (L2) Windows: the writes of the view are greyed there (D211), so nothing writes the file today; the mode bits say nothing about a DACL, the file inherits the ACL of its directory, it holds no secret (object names, branch names, work tree paths), and a process of the same account could replace the directory by a link, the same exposure as `config.yaml`, accepted. (L3) The behaviour of `stash push --include-untracked` on a locked file or a path over 260 characters on Windows is not verified, for the same reason. (L4) git 2.32, the minimum, was not run for the three new shapes (`stash push`, `reflog`, `rev-parse --verify --quiet`): the weekly job `Git 2.32 (minimum)` runs `gitexec`, and a red run there blocks the ungreying of writes, not a merge (D211). (L5) The window between the third start and the memory is not atomic: a push another process makes there is detected by the subject check, not prevented.

**Applying and dropping.** git takes no SHA as a stash reference for a drop, so every drop names `refs/stash@{n}`, with `n` resolved from the SHA right before the call (`resolveStashEntry`, `checkStashRevision`, `gitgraph.StashRevision`); the apply takes the SHA itself. See "Dropping a stash entry (GG-36a)" and "Popping a stash entry (GG-36b)".

**What runs.** The row `Stash changes` of "What runs, action by action" lists `stash push` (`write-local`), with the three starts above; the matrix rows `write-local/reference-transaction/stash-push`, `write-local/hook.<name>.command/stash-push`, `write-local/post-index-change/stash-push` and `write-local/core.fsmonitor/stash-push` run it on an identical dirty repository with the raw command as the control.

**Cost.** One more `rev-parse` and one more `reflog` of the `Read` profile (both in `noFilterForms`, so no listing of the configuration), the command (3 processes: the shared version, the listing of the configuration, the command; `WriteLocal` lists since GG-9) and a read of everything again (`RereadEverything`); the opening is unchanged at 8 commands and 16 processes.

**Tests.** `internal/gitexec/stash_test.go`, `internal/stashmem/memory_test.go`, `internal/gitread/state_commondir_test.go`, `internal/ui/gitgraph/stash_test.go` and `gitview/stash_*_test.go`: "Tests and stash push" of `docs/testing/git-view-actions.md`.

### Dropping a stash entry (GG-36a)

`D` on an entry of the Stash level that DevDesk made drops it (GG-36a, DEVDESK-934, D247; `gitview/stash_drop.go`, `stash_drop_confirm.go`, the pure part `internal/ui/gitgraph/stash.go`). The SHA is the identity of the entry. Its rank is only an argument of the moment, never stored.

**Whose an entry is.** An entry is the view's when the record (`internal/stashmem`) holds its SHA **and** the stack holds that SHA once (`OwnStashes`): an entry put back twice by `git stash store` cannot be told apart, so neither copy is the view's. The record is read in a Cmd when the state of the repository answers (it gives the common directory) and at every reread that includes the stashes (`StashMemoryReadMsg`; a file, no git process). Until it answers, no entry is the view's. A record that cannot be read makes every entry foreign, and `D` and `enter` are greyed with `DevDesk's stash record cannot be read — check logs`, never with `Not created by DevDesk`.

**The key** is one availability (`Model.dropRefusal`, Rule 130): the platform (D211), a bare repository, no row, then who made the entry. The confirmation is a `ChoiceModal`, `Drop stash entry <7 digits>?`, with the message, the date (UTC and relative), the branch (`detached HEAD` if none), the work tree of origin, the full SHA and `This entry cannot be restored by normal means.` Cancel is focused. The target is frozen when it opens. Every text is made drawable and cut to the window, the SHA never.

**The write** goes through `startWrite` (`Op: ActDrop`, `Refs: refs/stash`, `Touched: RereadStashes`, `Uninterruptible`: `esc` says `Dropping can't be interrupted once started`), so the generic checks apply (audit, HEAD, status, locks). `Precheck` asks that the entry is still displayed (`stash-gone`) and still the view's (`repository-changed`). The Run then:

1. **Resolves the rank** (`resolveStashEntry`): reads the record again, then the stack (`stash list`). An SHA no longer recorded or present twice is `repository-changed`; absent is `stash-gone`; absent from a truncated list (over 500 entries) is `check-failed`. Nothing is run and nothing is modified, the record included.
2. **Runs** `stash drop --end-of-options refs/stash@{n}`, on a context that no cancellation stops.
3. **Reads the line git prints**, `Dropped refs/stash@{n} (<full SHA>)` (`LC_ALL=C` is the executor's), whole and once. The target's SHA: the record forgets it (`stashmem.RemoveOwned`). Another SHA: `stash-dropped-other`, and the record is not touched. No readable line: the stack is read again, and only an absent target is a success, otherwise `stash-drop-failed`.
4. **When git fails**, a lock is worded by the machinery. Otherwise the stack is read again: target absent is `stash-gone`, anything else `stash-drop-failed`.

When step 3 or 4 fails and the target is not read back in the stack (gone, or the stack cannot say), the footer keeps `Check the stash list for <SHA>` (`gitgraph.CheckStashSentence`). It does not say the entry was dropped.

**Why `refs/stash@{n}`** (measured, git 2.47.3): `stash drop <sha>` is refused (`is not a stash reference`, exit 1). `stash drop stash@{0}` is refused when a branch or a tag is named `stash` (`refname 'stash' is ambiguous`). `refs/stash@{2}` after `--end-of-options` works in that case too. A rank past the end exits 128.

**The drop is not atomic.** Between the `stash list` of step 1 and the lock git takes on `refs/stash`, another work tree (they share the stack) or another process can push or drop an entry, which moves the ranks: git then drops **another entry**. This is detected after the fact from the SHA git prints, not prevented (git has no compare-and-swap on a reflog entry). The footer says `Another stash entry was dropped (<SHA>) — the stash list changed during the drop` at Error, and the line kept is `Dropped stash entry <SHA>` with the SHA of the entry that went, so that `git stash store <SHA>` puts it back before a gc.

**The footer keeps** `Dropped stash entry <full SHA>` after a success, the only handle left on the commit. A drop that worked while the record could not be rewritten is a success said at Warn, `Dropped stash entry <SHA> — DevDesk's record was not updated`: the record names an SHA the stack no longer holds, which is harmless. Every successful drop also logs the full SHA at INFO.

**Cost.** One `stash list` of the `Read` profile and the `drop`, plus the reread of the stashes. The record is a file, so the opening is unchanged.

**Written limits.** (L1) The window above. (L2) The shape was measured on git 2.47.3 only; the minimum, 2.32, is left to the weekly job `Git 2.32 (minimum)`, which runs `gitexec`. (L3) With a SHA-256 name the kept line is 84 cells and is cut on a terminal narrower than that. (L4) Like the push, the writes are greyed outside Linux and WSL2 (D211), and `RemoveOwned` takes no lock (L1 of "Stashing").

**Tests.** `internal/gitexec/stash_drop_test.go`, `internal/stashmem/remove_test.go`, `internal/ui/gitgraph/stash_drop_test.go` and `gitview/stash_level_test.go`, `stash_drop_*_test.go`: "Tests and dropping a stash entry" of `docs/testing/git-view-actions.md`.

### Popping a stash entry (GG-36b)

`enter` on an entry of the Stash level that DevDesk made applies it and, only when the apply exits 0, drops it the way `D` does (GG-36b, DEVDESK-937, D248; `gitview/stash_pop.go`, `stash_pop_confirm.go`, `internal/gitread/stashpaths.go`, the pure part `internal/ui/gitgraph/stash.go`). There is no conflict resolution, no `stash branch`, no apply without drop and no prediction of conflicts.

**Measured** (git 2.47.3, scratch repositories, `LC_ALL=C`):

| # | Case | Result |
|---|---|---|
| M1 | `stash apply --end-of-options <full SHA>` | exit 0, tracked and untracked files restored; `stash drop <sha>` is refused but `apply` takes a SHA |
| M2 | a branch named like the 40-hex SHA | the object wins (git warns on standard error) |
| M3 | a SHA that is not a stash commit | exit 128, `is not a stash-like commit` |
| M4 | `GIT_LITERAL_PATHSPECS=1` | no effect on `apply`: no environment exception, unlike `push` |
| M5 | conflict on a clean tree | exit 1, `CONFLICT (content): ...` on standard output even with `-q`; the other changes are left **staged**, the untracked files restored, the entry kept |
| M6 | `--index` on a conflict | exit 1, `Index was not unstashed.`: one more way to fail |
| M7 | without `--index` | staged modifications come back unstaged, staged new files stay added |
| M8 | an untracked file of the entry already exists (untracked or ignored) | exit 1, **the tracked part is applied anyway**, the existing file is untouched, the entry kept |
| M9 | an ignored file at a path the entry adds as tracked | exit 0 and the ignored file is **silently overwritten** |
| M10 | an unrelated dirty or staged file | git applies anyway; an overlapping dirty file: exit 1, nothing changed |
| M11 | a merge in progress | exit 1, `could not write index` |
| M12 | `rev-parse --verify --quiet <sha>^3^{tree}` | the tree of the untracked part; exit 1 when the entry has no third parent. `stash push --include-untracked` with nothing untracked **still makes a third parent, with the empty tree** |

So: apply by SHA (a rank moves, a SHA does not), `-q` (no child `git status`), no `--index`, every local change and every ignored file in the way refused before git, and the outcome read from the status after the apply, never from git's text.

**The form** is one (`checkStashApply`): `stash apply -q --end-of-options <full SHA>`, 40 or 64 lowercase hex digits, one revision, no path, no standard input. `--index` is not part of it and `stash pop` is a form of no profile: git drops inside it, with no chance to check which entry.

**The key** is one availability (`Model.popRefusal`, Rule 130, no process): the platform (D211), a bare repository, no row, an unreadable record, an entry that is not the view's, no commit, an operation in progress, then `stash-local-changes`: any row of the status (staged, unstaged, untracked, unmerged, a submodule whose commit moved) or a status cut at its cap. Ignored files and the dirty content of a submodule do not count. A status not read yet greys nothing.

**The confirmation** is a `ChoiceModal`, `Apply and drop stash entry <7 digits>?`, with the message, date, branch, work tree of origin and full SHA. It says when the entry was made in another work tree or on another branch than the one it will be applied on, then `Staged changes come back unstaged; new files stay staged.` and `The entry is dropped only if it applies without conflict.` `Cancel` is focused, and the target is frozen when it opens.

**The write** goes through `startWrite` (`Op: ActPop`, `Refs: refs/stash`, `Touched: RereadEverything`, `Uninterruptible`: `esc` says `Applying a stash entry can't be interrupted once started` at Warn). `Precheck` asks what the drop asks, then `popRefusal` again; `recheck` compares the status digest, and applies the LFS gate. The Run then:

1. **Resolves the entry** (`resolveStashEntry`): the record and the stack, the SHA held once.
2. **Looks for ignored files in the way** (`gitread.ReadStashPaths`, then `gitgraph.InTheWay`): the paths the entry adds relative to HEAD (`diff-tree HEAD <sha>`, status `A`) **and changed itself** (`diff-tree <sha>^1 <sha>`: a path that only left HEAD since the entry was made is not one git writes), and those of its untracked part (`ls-tree` of `^3`, skipped when `^3` is absent or its tree is the empty one). A path is in the way when it exists, or when one of its parents exists and is not a directory (`Lstat`). Not in the way is what git deletes first: a **tracked file the entry removes and HEAD holds unchanged** (same mode and object as in `<sha>^1`) above the path, or a directory at the path whose every file is such a file (a submodule never is; an empty directory stays in the way). A removed file HEAD changed since stays in the way, because the conflict makes git move a side to `<path>~<branch>`, a path nobody looked at. The tree is clean, so what else stands there is ignored: `stash-ignored-in-way`. **Copies of a conflict** (`gitgraph.CopiesInTheWay`): when one side turns a path into a symbolic link and the other changes it, git writes a side to `<path>~Updated upstream` or `<path>~Stashed changes` (`_0` when that name is one of the merge already), over an ignored file. These four names are looked for next to every path the entry changed (`diff-tree <sha>^1 <sha>`); a rename, on either side, put no copy elsewhere (measured, git 2.47.3). Something there is `stash-ignored-in-way`, whether or not the apply would conflict. A list cut at its cap or a read that fails is `check-failed`.
3. **Applies**, on a context no cancellation stops. The executor forces `merge.directoryRenames=false` on `stash apply` (`subcommandConfig`), over the repository's and the user's configuration.
4. **When the apply fails**, a lock is worded by the machinery. Otherwise the status is read: unmerged rows are `stash-apply-conflict`; no row at all is `stash-apply-failed-unchanged`; anything else, or a status that cannot be read, is `stash-apply-failed-changed`. Nothing is dropped and the record is not touched.
5. **When it succeeds**, the entry is dropped by `dropResolved`, the function `D` uses.

| Drop after a successful apply | Sentence |
|---|---|
| done | `Applied and dropped stash entry <7 hex>`; the footer keeps `Dropped stash entry <SHA>` |
| done, record not rewritten | `Stash applied. Dropped stash entry <SHA> — DevDesk's record was not updated` (Warn) |
| the entry had already left the stack (another instance may have removed its record too) | a **success** at Warn, `Stash applied; its entry had already left the stash list` (`stash-applied-entry-gone`); the record forgets it |
| git dropped another entry | `stash-applied-dropped-other`; the footer keeps the dropped SHA |
| failed | `stash-applied-not-dropped`; the footer keeps `Check the stash list for <SHA>` when the entry is not read back |

**What runs.** `merge.<name>.driver` and `filter.*` of the repository's own configuration are refused by the audit before any process. A merge driver and the filters of the user's own files (git-lfs) run: `stash apply` is the first `WriteLocal` form that merges content, hence the class of its own in the table "By profile". No hook of the repository runs.

**Directory renames** (git 2.47.3). merge-ort moves a new file of one side into the folder the other side renamed that folder to (HEAD renamed `dir/` and the entry adds `dir/b`; or the entry renamed `old/` and HEAD added `old/y`): an ignored file there is overwritten, at a path step 2 never looked at, and with `merge.directoryRenames=true` the apply exits 0. Hence the forced `false`. A rename of a file writes to a path that is tracked or one of the entry's added paths.

**Cost.** Eight commands: `stash list`, `diff-tree` (twice), `rev-parse`, `ls-tree` (only with a non-empty untracked part), `stash apply`, `stash list`, `stash drop`; then a read of everything. The opening is unchanged.

**Written limits.** (L1) Not atomic: another process can change the tree between the checks and git's locks, or move the ranks between the resolve and the drop (detected after the fact, as in "Dropping a stash entry"). (L2) Measured on git 2.47.3 only; 2.32 is left to the weekly job. (L3) Writes are greyed outside Linux and WSL2 (D211), and `InTheWay` does not cover case-insensitive file systems. (L4) A conflict leaves the non-conflicting changes staged (git's behavior, M5); the view does not unstage them. (L5) The LFS gate is judged on the paths tracked now: it is tested for an LFS file already tracked, and an entry that would add a new one is not covered. (L6) The copies of step 2 are looked for at `_0` at most: `_1` and above need several paths of those names in the merge. A **tracked** file of one of these names is refused too, with the sentence that says ignored.

**Tests.** `internal/gitexec/stash_apply_test.go`, `internal/gitread/stashpaths_test.go`, `internal/ui/gitgraph/stash_pop_test.go` and `gitview/stash_pop_*_test.go`: "Tests and popping a stash entry" of `docs/testing/git-view-actions.md`.

### Measuring the opening

`go run ./internal/gitread/cmd/gitread-timing [-n RUNS] [-inflight N] <repository>` (any platform; on Windows, from a checkout, in PowerShell or cmd) prints, for the repository it is
given and the git on the `PATH`:

1. the git version, the kind of repository (`ordinary work tree`, `bare repository`, `linked work tree`), and the bound in force (`gitread.MaxInFlight`, or the value of `-inflight`);
2. each read alone (state, head, commits, refs, stashes, status, and worktrees for a linked one): the commands it started, the processes they started (as the executor counted them, `Result.Processes`), and the median and largest duration over `-n` runs (3 by default);
3. the opening as the view starts it (the state, HEAD, commits, refs and stashes together, the status and the work trees from the answer about the state): the commands and processes,
   the longest chain of them (`Depth` in commands, `ProcessDepth` in processes), the most that ran at once, and when each read answered, from the start of the opening, ending with the whole.

`-inflight N` (1 to 16; 0 or absent is the bound of DevDesk, `gitread.MaxInFlight` = 4) measures with N commands allowed at once, through `gitread.SetLimitForMeasurement`, to compare bounds such as 4, 6 and 8 on a machine
where starting a process is slow (run the tool once for each and compare the `all` line): it changes the bound of that run only and puts it back, and DevDesk has no such setting.

It prints durations, counts and the kind of repository and **nothing else**: no path (the one it is given is read to open the repository and never
printed, not even in an error), no branch, no subject, no hash, no value (`TestTheReportHoldsDurationsAndCountsAndNothingOfTheRepository`). Every command is a read of
`internal/gitread`, so it starts git through the executor's `Read` profile, runs no program of the repository and writes nothing, the index included. The first run of a
repository that git has not scanned for a while is the cold one: measure it alone with `-n 1`, then with the default; a repository just cloned is the case the footer's
`git status` advice is for, so measuring it before and after a `git status` in a terminal is the comparison that shows what the advice is worth. The processes are
those the executor counted (`Result.Processes` and `Inspection.Processes`, carried by `gitread.Event`): 16 for an opening of an ordinary work tree (8 commands). **Measured on native
Windows** (git 2.55.0, an ordinary work tree, `-n 5`, median of 5; `docs/measurements/2026-12-06-git-view-opening-windows.md`): the opening answers all its reads after **1085.5 ms**
(largest 1137.1) with 8 commands and 16 processes, where it took 1743.1 ms with 11 commands and 33 processes before the table of D217 and the merges of D218, a gain of 38 %. Each read
alone sums to 1291.9 ms, so the bound of 4 gains about 1.2x and the number of processes stays the lever; a process costs about 81 ms. The objective of under 1 s was missed by about 9 %
and the user accepted 1.09 s. The note lists the ideas that were not done (the stashes read when their level opens, HEAD in one command, the status started without waiting for the state on git 2.44 or later,
a session per generation that checks the repository once) and what was not measured (the launcher of Git for Windows). Raising the bound does not help: 1127.1 ms at `-inflight 6` and 1044.6 ms at `-inflight 8`, against 1085.5 ms at 4 (about 4 % at best), so the bound stays 4. On a Linux machine (a work tree of this repository, git 2.47) the opening takes about 26 ms
for 12 commands, to compare with the 63 ms the same reads add up to one after another; those are the figures of a fast machine with a warm cache, and they are not a measure of the problem.

### Atypical repositories

Each is a repository of the harness (`internal/testutil/gitrepo`) in `atypical_test.go`; none is made by hand.

| Repository | What the footer says | What changes |
|---|---|---|
| empty (no commit) | `No commits yet` | untracked files are listed in Changes; `N`, `F`, `Z` grey with `This repository has no commit yet` |
| unborn branch, history elsewhere | `This branch has no commits yet` | the commits of the other branches are listed; the header says `<branch> (no commits)`; a switch compares the changed files with nothing, so every path of the target is one it could overwrite (`ls-tree`) |
| shallow | `History is shallow: older commits are not available` (Graph only) | the graph ends at the boundary; `F` and `Z` are not blocked by it |
| bare | `Bare repository: no working tree` | the status is not read, Changes is empty; what needs a work tree greys with `This is a bare repository` |
| linked work tree | `Linked worktree of '<main>'` (`Linked worktree` when the list could not be read) | an ordinary repository; a branch checked out in the main tree is known by `Ref.Worktree` |
| partial clone | `Partial clone: missing objects are never downloaded from here` | a diff that would download is greyed (git before 2.44); `enter` on a branch is greyed with `Partial clone: switching may need files that are never downloaded from here — switch in a terminal` |
| detached HEAD (Warn) | `HEAD detached at <short sha>` | `F` and `Z` grey with `HEAD is detached: no branch is checked out`; `enter` on a branch asks first when commits would be left on no branch (`2 commits are on no branch and will be left behind: 1a2b3c4d fix the thing`) |
| a folder that is gone | `Folder no longer exists` (Warn) | no git is started, the tables are empty, `esc` goes back |
| another user's folder (Error) | `Git refuses this repository: it belongs to another user (safe.directory)` | the view never runs `git config` and never adds the folder to the safe directories |
| any other failure (Error) | `Cannot read this repository — <first line of the error>` | the first line is `gitread`'s `LogText`, made drawable and cut at 100 cells; the rest is in the log |

Git's words are not kept for a read that fails because it dubiously owns the folder: `gitexec` answers `ErrWrongRepository`, and the view tells
this one from a folder that is not a repository by the owner of the folder (`ownedByAnotherUser`, a `stat`).
A failure of one level (`Cannot read this repository`) keeps the others: only the level that failed says so.

### What the next stories find

The level files and `Answer` are the seams: a story of a level changes its file and the `availability` function of its action, adds its messages to
`gitview` (they implement `Answer` and reach the view without a case in the router), and adds its reasons to the registry. The Changes level has its
`All changes (n)` row since staging (GG-31); a story that acts ends its action with the result message ("The result of a write"), whose `Snapshot` says which reads to start again; the lanes of
the graph are `gitgraph.Layout`'s, called with the `LaneState` of the page before (the view keeps it; see "Pages and the next read").

### Limits

- A diff is the diff of the raw content: a repository that routes a file through a diff driver, a textconv filter or an external program (a PDF or an image
  textconv, say) shows the bytes git has, and the footer says so. No diff is shown for an untracked file, between two arbitrary commits, or for a stash entry.
  `Y` in the viewer copies the text as it is shown (control characters and carriage returns as their pictures), not the bytes git printed.
- Not run on Windows, macOS or WSL: the view's tests run on Linux, and the Windows, macOS and git 2.32 jobs run the package (`internal/ui/gitgraph/...`)
  without any observation of what the view looks like there. Its writes are greyed there (D211); `F` is the one that exists.
- `ownedByAnotherUser` reads the owner on Unix only; on Windows a folder git refuses reads as `Cannot read this repository — git does not find a repository there` (`gitexec.ErrWrongRepository`, which `causeOf` words with a fixed phrase: no line of git's is kept).
- For a failure git reports itself, the first line of the error is git's own (masked, drawable, cut): a repository can put its own words there. `ErrWrongRepository`, `ErrTimeout`, `ErrUnexpectedOutput` and `ErrRecordTooLarge` have a fixed phrase instead (`causeOf`).
- A bare repository greys with the registry's sentence (`This is a bare repository`), and the footer says `Bare repository: no working tree`: two
  sentences for one fact, until the registry takes the second.
- The table holds at most `gitread.MaxCommits` (5 000) commits; past it the footer says to use a terminal. A page is checked against the commit just before it only (see "Pages and the next read"): a change that leaves that commit where it was goes unseen.
- The references of a commit are the ones `ReadRefs` kept (at most `MaxRefs` a kind): in a repository with more, a commit may show fewer names than it has, and the Branches level says how many it left out.
- The time the first screen of 500 commits may take has no measured threshold yet, so nothing here asserts one. `BenchmarkTheGraphLevelWithAFullPage` measures the rows, the labels and one render of a full page (about 6.5 ms and 1.3 MB on the development machine since the lanes, which that page, with no parents, draws as one dot a row; `BenchmarkTheGraphLevelWithLanes` has real lanes), which is the view's part of it and not git's.
- A read that fails for one level leaves that level empty on a first read, or as it was on a refresh.
- The status keeps the order git prints (staged first, then the rest); a record `ReadStatus` does not know (`Status.Skipped`) is left out and not said.
- The `Tracking` line counts against the upstream as the last fetch left it: DevDesk never fetches to read.
- A repository with more than `MaxRefs` (5 000) local branches may not hold the current one in the list: the header and the availability of `F` and `Z`
  (`currentUpstream`) then read the status header.
- The header's detached sentence gives way to a shorter wording below about 146 cells (a quarter of the terminal, less the longest key). Nobody looked at it on a terminal other than the tests' 100-cell one.
