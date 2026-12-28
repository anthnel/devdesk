# Workspaces — the file icons and the sync

> DevDesk architecture notes. Referenced from `.claude/CLAUDE.md`;
> read this file when working on the code it describes.

## The leftmost column of `ws` — `internal/ui/fileicon`

A glyph naming what each row **is**: a git repository, a directory, or a file
(§3.46). It replaced a Type column that showed a *project* type —
`detectProjectType` looked for `go.mod` or `package.json` and answered "this is
a Go project", which is a different question and was judged not worth a column.

**The repository glyph is the one that earns the column.** Half the keys here
act on `IsGitRepo` — `S`, `F`, `A`, `D`, `enter` — and Rule 130 greys them
accordingly, so the user watches the shortcuts dim with nothing on the row
saying why. They used to *disappear*, which was the same complaint one degree
worse, and §3.48 is the other half of this fix. Git Status betrays a repository only when it has a readable
branch: a detached HEAD, an empty repository, one git refuses to read all
rendered an empty cell and looked like any other directory. A directory holding
*nested* repositories still reads as a plain directory — `S`, `F` and `A` act on
it too, so a fourth glyph would be defensible.

**The resolution rule is `internal/viewer/detect.go`'s**: the **basename is
consulted before the extension**, because `Dockerfile` has none and
`Dockerfile.dev` has `.dev`, which is in no table. `.gitlab-ci.yml` falls out of
it for free. Nothing is sniffed from content.

It is **not** the viewer's `Kind` table: a dozen Kinds pick a lexer, dozens of
icons name a file, and several share a Kind — `.js`, `.ts`, `.py` and `.rs`
would all be "text". Two questions about one entry, so two tables.

**The glyphs live in the package, not in `theme/icons.go`**, and it is the one
place this departs from the `ForgeIcon` precedent: there the glyph is in `theme`
and the vocabulary in `internal/forge` because a domain package must not import
the UI, whereas here both halves are UI and a table whose key and value sit in
different files cannot be read one entry at a time. `theme` keeps what the
application names — `IconDirectory`, `IconFile`, `IconGitBranch`.

Four things worth knowing before touching the table:

- **Colour, but three of them and not twenty** (§3.57). This reverses a
  decision, so the old one is worth stating: the column shipped uncoloured
  *against* `eza`, on the grounds that a colour on every row informs no one and
  would weaken the ones that signal something — severities, secrets, git status.

  What changed is the granularity, not the appetite. `eza`'s colour tracks the
  **file type**, which is what that argument was about: `.go` against `.rs`
  changes nothing a reader can act on. This one tracks the **action set** —
  repository, directory, file — and it is the same three-way split
  `availability.go` already makes when it greys `S`, `F` and `W`. The colour
  says what the shortcut column is about to say, one glance earlier, which was
  the complaint the glyph itself was added for.

  The old note is not wrong about the cost: every row does now carry a hue. It
  is paid down by keeping the file class **dim** — the row nothing applies to
  is the one that recedes — so what the eye still catches first is a severity
  count or a dirty git status, not the leftmost cell.
- **No title, no `Less`, no `Search`.** It adds no text anyone could type, so
  the filter stays on Name and Remote.
- **Twenty glyphs were checked by eye**, one at a time, in a terminal: a wrong
  codepoint breaks nothing and renders a tofu box, which no test can see. CSS
  and HTML went in the wrong way round on the first pass — MDI's four
  `language_*` glyphs are one contiguous alphabetical run, and that ordering is
  what settles which is which.
- **What has no certain glyph does not get an invented one.** `.kt`, `.scala`,
  `.hs`, `.zig` and `.tf` fall to `IconCodeFile`.

**The colour comes from a role, never from a glyph** (`theme.IconStyle`).
`entryIconRole` answers `IconRoleRepository`, `IconRoleDirectory` or
`IconRoleFile`, and the theme answers the hue — so `fileicon` itself stays a
pure name-to-glyph table with no opinion about colour, which is what lets the
twenty entries keep being read one line at a time.

A git repository here takes the **same role** the explorer paints a forge
repository with, and the `:sec` inventory a scanned one: one object listed by
three views, one colour. That is what a role is for, and it is not something a
per-view palette could have guaranteed.

Three tests keep the table reachable without knowing anything about glyphs:
`TestEveryExtensionKeyStartsWithADot` and `TestEveryTableKeyIsLowercase` catch
the entries that could never match — `filepath.Ext` returns `.go` and the lookup
lowercases first — and `TestNoGlyphIsEmptyOrCarriesStyling` forbids the ANSI
escape Rule 122 bans from a cell.

`.gitlab-ci.yml` is a **declared exception** in `vocabtest`: it is a filename,
not vocabulary — the file is called that whatever forge a context targets.

## The activity column — column 0 (DEVDESK-144, A-07)

Column 0 is the activity column (Rule 125): `datatable.IndicatorColumn`, untitled,
fixed at `IconColumnWidth`, no `Less`, no `Search`. At rest it shows the row's own
icon (the three roles above, so a repository keeps its repository icon); while the
row is busy it shows an `internal/ui/indicator` glyph instead: `●`/`○` running
(blinking), `◴` queued, `⊗` failed. The colour says the state, never the
operation. `workspaceRow.Activity` is a `components.RowActivity` resolved when
the rows are built (on a jobs `ChangedMsg` or a listing), never per frame: the
animation tick only calls `m.table.SetBlinkPhase(msg.Blink)` and
`m.footer.SetBlinkPhase(msg.Blink)`, so no row is rebuilt per tick. The view exposes
`ActivityTables()` (`{"ws": &m.table}`) for the activity-column guard.

**`rowActivity` and `rowTargets` (`activity.go`).** `rowTargets(e)` is the list of
registry targets a row answers for: its own path, plus `e.SubRepoPaths` when the
entry is not a git repository. `S` on such a directory scans every repository
under it, so the directory is the row that should blink. `rowActivity(e)` asks
`components.DescribeRow` once per target (kinds `wsKinds`: scan, sync, delete)
and keeps the strongest answer: running, then queued, then failed, then idle; a
tie keeps the first target. The footer detail is the winning target's, for
example `● Scanning ~/w/dir/api`.

**Where the state lives.** In `jobs.Registry`, owned by the router, not in the
model. ws keeps only a copy: `handleJobsChanged` stores `msg.Runs` and a clone of
`msg.Failures` (Rule 110). A failure is posed by the registry on `Apply(failed)`
and cleared by `Start` or `Apply(done)`; a successful delete forgets it. Because
ws holds no failure state of its own, `ctrl+r`, leaving and returning, a view
rebuild (config save, context switch) and `A -> B -> A` context switches all keep
the `⊗` (the router re-delivers the snapshot on entering the view, and
`RowQuery.Context` filters by context). Nothing is written to disk.

The context name reaches the view as a constructor argument:
`workspaces.New(cfg, secrets, contextName)` (and
`NewForSelection(cfg, contextName, message)`). Views are rebuilt on a context
switch, so the argument is never stale.

**The `:sec` contract.** A scan failure is keyed
`(KindScan, jobs.TargetKey(<absolute repo path>), context)`, the same key `:sec`
reads with `FailuresOn(…, KindScan)`. A **sync** failure on the same path is a
different kind and never shows in `:sec`: that failure is ws's own (D5).

**A failed delete is remembered too.** `EntryDeletedMsg` with an error no longer
fills `m.error` (a whole-body error screen that would have hidden the `⊗`); it
logs, rebuilds the rows and posts a footer `Error`. The row shows `⊗` until the
next attempt.

**Fixed text while it runs.** Scanned says `scanning`, Git Status says `syncing`
or `deleting`, in `theme.DimStyle` (`scannedColumn` for Scanned, `held` +
`gitBranchStyle` for Git Status; the whole Git Status cell is dim). No spinner
rune: motion belongs to the indicator. The text appears only while the item is
**running** (`runningKind`), not while it is queued, so a queued row keeps its
normal cell (`main *2`) beside its `◴`. A directory shows `scanning` while any
of its sub-repositories scans.

**The footer is per row.** `status()` combines the selected row's detail
(`rowActivity(...).Detail`, a `components.Status.Detail`) with the batch
progress `jobsStatusLine` (`Syncing — 3/12`). The footer activity dot is shown only
when the selected row has no detail, as a running row already has a moving dot.
A failure is announced as a 3-second `Error` built by `failureEvent`
(`components.FailureEvent`), for example `Failed to scan ~/…/web — check logs`;
when it expires the selected `⊗` row's detail takes over (`⊗ ~/…/web: last scan
failed — check logs`). The cause is the transition's fixed `<op> failed — check
logs`, never the raw error (Rule 128); only the log carries that. A sync batch
that has at least one failed item posts its summary at `Error` level, otherwise
`Info`; there is no per-item `Error` during a batch because they would overwrite
each other. A single sync completing outside any run posts its own `Error`.

**One declared exception: the `⊘` marker.** The Git Status cell's "no upstream"
marker (`gitMarkNoUpstream`, `⊘`) is the same character as the indicator's
cancelled glyph. It is a git marker in a text cell, not an activity glyph, and ws
never shows a cancelled state, so nothing is ambiguous on screen. The activity
guard therefore declares it as a literal exception keyed to the constant, and
that list may only shrink.

## The Git Status cell — starship's markers

`main !3 ?2 ⇡1`, `main ⇕⇡2⇣5`, `feature ⊘` (§3.94): the branch, then
starship's `git_status` marks — `!` modified, `?` untracked, `⇡`/`⇣` ahead and
behind, `⇕` diverged — plus `⊘` for a branch with no upstream, which starship
leaves blank and which then read like "level with its remote".

**Plain single-width characters, not Nerd Font glyphs**, because the cell is
two colour runs (`Cut`/`TailStyle`, Rule 122) split at a rune index —
`workspaceRow.branchCut`. The branch keeps the text colour; the markers turn
orange only when `F` would refuse the repository (uncommitted or untracked
files, a diverged branch). While a running sync or delete holds the cell with its fixed
`syncing` / `deleting` text, `branchCut` covers all of it and the cell is dim.

**The column sizes to its content** (`SizingContent`, floor at the title's
10 cells, no ceiling). A ceiling would truncate the tail — the markers, which
are the point — so the branch is shortened in the cell instead, past 24 runes
(`displayBranch`), keeping its start where the prefix and ticket number sit.

## The Last Tag column — one tag, and `(+)` for the others

`git.RepoStatus.LastTags` is not one tag but every tag on the commit of the
nearest tag reachable from HEAD: `git describe --tags --abbrev=0` finds that
commit, then `git for-each-ref --points-at <tag>^{commit}` (the `Read`
profile, through `internal/gitexec`) lists its tags, annotated ones included.
A release commonly carries a family — `2`, `2.4`, `2.4.2` — and `describe`
alone picks one of them, without saying which. The read is unchanged and costs
what it cost.

The cell shows **one** tag, the most complete one (`lastTagCell`,
`mostCompleteTag`, `internal/ui/workspaces/last_tag.go`, pure), and ends with
` (+)` when the commit carries at least one other. A single tag has no mark and
no tag leaves the cell empty (dimmed by `lastTagStyle`). The order, a total one
so the answer never depends on the order git listed the tags in:

1. A version comes before a name that is not one (`latest`, `nightly`).
2. Among versions, the most numeric components: `1.2.3` before `1.2` before
   `1`. A leading `v` (or `V`) is not a component; it is kept as written.
3. Then the highest, component by component and numerically (`1.10` after
   `1.9`; components are digit strings, so a date-like tag cannot overflow;
   leading zeros are ignored for the comparison). A pre-release
   (`1.2.3-rc1`) is lower than the final version with the same components, and
   two pre-releases compare by semantic versioning's rules; build metadata
   (`+b5`) counts for nothing.
4. Then the lexicographic order of the name as written (`1.2.3` before
   `v1.2.3`), and the same order among names that are not versions.

Completeness comes first, so `1.2.3-rc1` is shown over `1.2`.

The mark sits in the cell's width: the column is `SizingContent`, `Optional`,
between `colLastTagMin` and `colLastTagMax` (24) cells. A tag longer than what
is left of that width after the mark is shortened **inside the cell** with an
ellipsis (the way `displayBranch` does), so the column's own cut, which works
from the right, never takes the mark. Names come from the repository: the cell
goes through `components.Printable` and holds plain text (Rule 122).

`/` matches **every** tag of the commit (`lastTagSearch`), not only the one
shown, so a tag behind `(+)` is still found. The column has no sort.

## The workspaces sync

`F` fetches a repository and fast-forwards it (§3.17). It is the other half of
the line §3.16 drew: **the explorer creates what does not exist, workspaces
reconciles what does.**

**It has no screen of its own, and that is the whole difference from the clone.**
The clone opens a list because its rows do not exist yet — discovery invents
them. Here every repository is already a row the user is looking at, so a second
list would print the same names twice. Sync decorates instead: the row's indicator
blinks and the Git Status cell reads `syncing`, exactly as a scan's `scanning`
goes in Scanned, and the counts tell the truth again when it lands.

**Progress and summary are two different things, and Rule 128 separates them.**
Progress is a *state* — `jobsStatusLine` derives it from the registry snapshot
every frame, because a batch outlives the three seconds a footer message gets,
so a line posted on the first repository would vanish while the tenth was still
fetching. The summary is an *event*, so it is an ordinary footer message posted
when the run settles, with the timer every message gets. They shared one
function while both came from the same `syncRun` struct; once progress came from
the registry they stopped needing to be the same thing.

**The target follows `S`'s rule rather than adding a selection mode**: a
git repository syncs itself, a plain directory syncs every repository nested
under it, anything else does nothing. Two actions with one targeting rule is one
thing to learn; the shortcuts appear and disappear together for the same reason.

**"Nested under it" means at any depth**, and it did not until D59 was fixed:
the walk carried a literal `3`, so a repository at `monorepos/client/2026/api`
was invisible to `S`, `F` and `A` while the directory holding it browsed
normally — and nothing on screen said a limit had been applied. What bounds the
walk is that **it stops at every repository it finds**, so a repository's own
`node_modules` is never entered; that prune was always the one doing the work,
and the depth limit was covering for nothing.

**It also means behind a link.** `DirEntry.IsDir()` reports on the link rather
than on its target, so a junction to a directory full of repositories said
`false` and the whole subtree was invisible — while the same filter in
`table.go` listed the link as a *file*, neither browsable nor scannable, with
nothing saying why. `leadsToDir` answers for both, and answers by `os.Stat`
because a Windows junction is `ModeIrregular` in one Go release and
`ModeSymlink` in another. A plain file costs no syscall, which is what keeps it
affordable on a tree with no links in it.

**The cycle guard is `os.SameFile`, and that is not a preference.**
`filepath.EvalSymlinks` does **not** resolve a junction — it hands back the
link's own path — so a resolved-path guard sees two names for one directory and
never fires; measured here, `os.Readlink` answers for a junction and
`EvalSymlinks` does not. `mayFollow` asks two questions, and only a link pays
for either: is the target on the path we came by (a loop), and has it been
entered through another link already (a duplicate — the same repositories under
a second name, and a second scan of each). The climb goes to the filesystem
root rather than to the base, because a link *above* the base drags the base
back in with it.

**A repository is recognised from the directory's own listing** (`holdsRepo`),
not from `os.Stat`. `.git` catches a working tree and a worktree alike; a
*bare* repository has `HEAD`, `objects` and `refs` at the root and was missed
entirely, which is a scan target quietly dropped. Three names instead of one
means three failed stats per directory on the worst case, and that measured
334 ms against the old walk's 75 ms over the Go module cache — reading them out
of the `ReadDir` that was happening anyway costs nothing, and brings the whole
walk to **65 ms while finding strictly more**. The price is one `ReadDir` on a
repository's own root, which is where the walk stops.

**A gap is counted, and the count is what makes it visible.** `subRepoScan`
carries `Skipped` beside `Repos`: a `ReadDir` that fails is logged and counted
instead of swallowed, and the number reaches the screen two ways —
`warnSkipped` posts a `Warn` when a scan or a sync runs on a tree that was only
partly read, and `reasonUnread` replaces the refusal for a directory where
*nothing* was found. "No repository nested under it" is a claim the walk is not
entitled to make when it could not look everywhere: not knowing is not knowing
there are none (Rule 130). A batch sync carries it on `Model.syncUnreadable`
until its summary is written, rather than as a footer message of its own: "12
repositories synced" is a different claim from "12 synced, and I could not look
in 3 places". It is deliberately **not** an item of the run — a repository under
an unreadable directory was never a target, so there is nothing for the registry
to hold.
There is deliberately no sync-all: at the root the user syncs each top-level
directory, and a second key for it is not worth `Shift+S`'s collision with
Rule 111's sort menu.

**`git.Sync` refuses more than it does**, and each refusal is the point:

| Situation | What happens |
|---|---|
| behind, clean, no local commits | fast-forwarded |
| nothing to pull | up to date — unpushed commits do not change that, sync is the pull direction |
| local commits the remote lacks | **skipped**, `diverged — N commits ahead` |
| uncommitted changes, untracked included | **skipped**, `uncommitted changes` |
| detached HEAD, no upstream, or an upstream the fetch does not refresh | **skipped**, named |
| the remote could not be reached | **failed** — the difference from a skip is whether the repository is as its owner left it, or DevDesk could not find out |

**The fetch writes its branches under `refs/remotes/<remote>/` and moves no other reference** (GG-22, DEVDESK-920; the user's decision of
2026-12-07, which revises D74 and D209, and the rule that follows from it). It is
`fetch --quiet --no-prune --no-prune-tags --refmap= <remote> +refs/heads/*:refs/remotes/<remote>/*`: it names its own
refspec, built from the remote's name once `git.ValidRemoteName` accepted it, and `--refmap=` with an empty value switches
off the refspecs of `remote.<name>.fetch`, which git otherwise applies to a fetch that names its own refspec as well: a
forced one (`+refs/heads/main:refs/heads/feature`, `+refs/tags/*:refs/tags/*`, `+refs/*:refs/*`) overwrote another local
branch, whose commit then lived only in the reflog, or moved a local tag, and `F` of `ws` is not audited
(`TestSyncWritesNothingOutsideTheRemoteTrackingNamespaceWhateverTheConfigurationSays`: a forced refspec onto another
branch, onto every branch, onto the tags, everything onto everything with a mirror, and every tag). A tag the remote re-cut
keeps the value it has here (the sync no longer forces `+refs/tags/*:refs/tags/*`, so the old "tags follow the remote" and its
`MovedTags` count in the summary are gone), a new tag git follows by itself (one that points into what it fetched) is
created under `refs/tags/` and never moves one (`TestSyncBringsANewTagAndNeverAMovedOne`), and the remote-tracking ref of a branch the
remote deleted stays (the sync no longer prunes). `--no-prune` and `--no-prune-tags` are passed so that the user's own
`fetch.prune`, `fetch.pruneTags` and `remote.<name>.prune` cannot prune either: a tag made here and never pushed is
someone's work, and the remote not having it says nothing (`TestSyncPrunesNothingWhateverTheConfigurationSays`,
`TestSyncKeepsTheRemoteTrackingBranchesTheRemoteDeleted`, `TestSyncLeavesATagTheRemoteRewroteWhereItWas`). The options
`--prune`, `--prune-tags`, `--tags` and `--no-tags` are not in the closed list of the `Network` fetch (`TestAFetchCannotPruneOrForceTags`),
and `--refmap=` is there with the empty value only. Consequences, written down: a repository that tracks a single branch
is fetched for all its branches; an upstream that lives outside `refs/remotes/<remote>/` is not refreshed by this fetch, so
the sync does not fast-forward to it and says `upstream is not refreshed by the fetch`
(`TestSyncDoesNotFastForwardToAnUpstreamTheFetchDoesNotRefresh`); a repository that asks for every tag
(`remote.<name>.tagOpt = --tags`) has git itself refuse a tag the remote moved (`would clobber existing tag`) and end the fetch
with an error, as a plain `git fetch` does from a terminal, so the sync fails: the local branch is not fast-forwarded and the tag
keeps its value, but the remote-tracking branches were updated, which is what the sync is allowed to write
(`TestSyncFailsOnATagTheRemoteRewroteWhenTheRepositoryFetchesEveryTag`); and the footer no longer says `N tags moved`.
A stop (`esc` in the git view) is honored until the fast-forward starts; the fast-forward is then not interrupted, since a
signal in the middle of the writing of the work tree would leave it half updated (`git-graph.md`, "F: fetch and fast-forward").
The sync is `git.SyncContext`, which `F` of the git view calls too: same remote, same executor, same refusals; the two keys
differ in that `ws` fetches first and then leaves a tree with changes or a diverged branch as it was, while the view refuses
those before any fetch, and even when nothing is behind. The executor's minimum is **git 2.32** (D216, below); the
package's `TestMain` cuts git off from the machine's global and system config, so no other test passes or fails on the
developer's own `~/.gitconfig`.

No merge commit, no rebase, no stash, and **never a push**. A divergence is a
decision about someone's unpublished work, and a tool that guesses at it
destroys hours in a keystroke that cannot be undone. The fast-forward is `merge --ff-only @{u}` and
never `git pull`, so `pull.rebase`, `pull.ff`, `branch.<b>.rebase` and `branch.<b>.mergeOptions` have no say in it
(`TestSyncStaysFastForwardOnlyWhateverPullIsConfiguredTo`, `TestSyncRefusesADivergedBranchEvenWhenPullWouldRebase`;
the static guard `TestTheViewNeverPulls`).

**The fetch runs first and always, whatever the tree looks like.** That is D35:
the "unpulled" count comes from `@{u}`, the *local* tracking ref, and nothing in
DevDesk moved it — so it read `0` on a repository forty commits behind. A sync
deciding from that number would be reconciling against an answer it had not
checked. The consequence worth keeping: a repository sync **declines** still
comes out of it knowing how far behind it is, because the fetch happened either
way. `readGitStatus` re-reads the repository on every completion, refusal
included, and `applyGitStatus` puts the fresh counts on the row.

**Everything `internal/git` asks git goes through the single executor** (GX-5,
DEVDESK-906, D209, D212): `internal/gitexec`, the one place DevDesk starts git, with a
profile per kind of command (`docs/architecture/git-graph.md`, "Executor"). Nothing in the
package builds an argument list or an environment any more, and the static guard has no
exception left for it (`TestGitExecGuardInternalGitHasNoException`).

| What | Profile |
|---|---|
| `ReadStatus` (branch, remote, status, divergence, tags), `isDirty`, `StateOf`, the `tag`/`describe`/`ls-tree` reads, the `archive` of a template | `Read`: no hook, no file system monitor, no filter driver of the repository (git-lfs's included: a read shows what git sees without it), no index lock, no lazy fetch, `--ignore-submodules=dirty` |
| the fetch of `F`, the fetch of a remote template | `Network`: the repository's credential helpers, ssh command, upload-pack and proxy are switched off, the user's own are kept |
| the fast-forward (`merge --ff-only`) of `F` | `WriteLocal`: no hook, no signing |
| `Clone` | `gitexec.Clone`: the Network switches, in a directory of its own outside any repository (no repository exists yet to name a program) |

**DEVDESK-753 is revised by the user's decision of 2026-11-26 (D209): `F` runs no hook of
the repository.** DEVDESK-753 had kept them on purpose, because the `post-merge` hook of
git-lfs is "part of what the user asked for"; the `post-merge`, `reference-transaction`,
`post-checkout` and every other hook of the repository no longer run on a sync, nor does
the file system monitor, nor any program the repository's configuration names for the
transport (`remote.<name>.uploadpack`, `core.sshCommand`, `core.gitProxy`, a credential
helper). `TestSyncRunsNoHookOfTheRepository` (post-merge and reference-transaction, each
with a raw control that proves the trap fires) replaces
`TestSyncStillRunsThePostMergeHookOfTheRepository`. What does **not** change: the
fast-forward itself, the refusals of the table above, the messages (the tags and the pruning
changed afterwards, by GG-22: see above), the configuration of the repository for its remotes and
its upstream, and the user's own credential helpers and ssh command.

What else changed for the user, each with its test:

- **`F` fetches the remote a plain `git fetch` would use, named.** The executor refuses a
  fetch that names no remote (`--all` and the groups of remotes fetch each member in a child
  process that does not get its options), so `Sync` fetches `branch.<b>.remote`, else
  `origin`, and does nothing when that remote does not exist (what `git fetch` did in a
  repository with no remote). `fetch.all` and a group are no longer followed
  (`TestSyncFetchesTheRemoteTheBranchTracks`). The name is the repository's own text, so it is checked
  before it reaches a command (`git.ValidRemoteName`: the rule of `git check-ref-format` for a reference name, no leading
  dash, no control or bidirectional character, at most 255 bytes) and a remote whose name is not valid is
  an error with a fixed sentence, `the remote name is not valid`, and nothing started
  (`TestSyncRefusesARemoteWhoseNameIsNotValidAndFetchesNothing`, `FuzzValidRemoteName`). The git view's `F` also passes the
  remote it displayed (`SyncOptions.Remote`): that one or nothing (`TestSyncFetchesTheRemoteTheCallerShowedOrNothing`).
- **No submodule is fetched or read.** `submodule.recurse` and `fetch.recurseSubmodules` are
  switched off, and a status compares a submodule by the commit it points at: a modified
  file inside one is no longer a "modified" of the row, nor an "uncommitted changes" refusal
  (`TestASubmoduleIsReadByItsCommitAndNotByItsContent`).
- **The token of the forge is sent only to a remote of the forge's own origin, over a connection the
  repository does not shape.** `SyncOptions.TokenURL` is the forge the caller chose the token for;
  `Sync` fetches the branch's remote, which is not always the `origin` the caller looked at, so the
  executor asks git for the URL it would contact (rewrites applied) and offers the token, scoped to its
  origin (scheme, host, port), only when that URL is the forge's. It is held back when the repository's
  own configuration holds a `url.<base>.insteadOf` or `pushInsteadOf` whose prefix starts the remote's
  URL, or a setting that shapes the connection (`http.proxy`, `remote.<name>.proxy`,
  `http.curloptResolve`, `http.sslVerify` not true, `http.sslCAInfo`, a local `http.extraHeader` or
  `http.cookieFile`...). The fetch then runs without it (a private repository fails with git's
  authentication error), `SyncResult.TokenWithheld` says so, the log names the repository and the **footer
  says it in fixed words** (`N repositories fetched without the forge token — check logs`, level Warn:
  no remote, path or host). An ssh remote gets no token and no warning. The user's own global rewrites
  inside the forge's origin change nothing; one that sends the forge elsewhere withholds the token too.
  `TestSyncDoesNotSendTheTokenToTheRemoteTheBranchNames`,
  `TestSyncDoesNotSendTheTokenThroughAProxyTheRepositoryNames`,
  `TestATokenIsNotSentOverAForgedResolution`, `TestTheSummarySaysWhenTheForgeTokenWasNotSent`.
  The token never follows a redirect (DEVDESK-1031): it is sent with `http.<origin>/.followRedirects=false`, since git
  judges the header's scope once and, after a redirect, sent it to the new base. A remote URL the forge redirects (a path
  without `.git`, a renamed project) then fails its fetch with git's `returned error: 301`; the remote must hold the final
  URL (`docs/architecture/git-graph.md`, "Executor"). The footer says so: the item's Detail is the fixed
  `git.RedirectedCause` (`WorkspaceSyncCompleteMsg.TokenRedirected`, from `git.ForgeRedirected`), and the
  summary leads, at Error, with `The forge redirected the remote of <name>: set its final URL` (or `the
  remotes of N repositories: set their final URL`), never the URL.
- **A git older than 2.32 does not sync, and the footer says so (D216).** The executor refuses to start
  a command on a git below `gitversion.Minimum` (the settings of the profiles reach nothing older) or whose
  version it cannot read, so `F` fails on such a git whatever the repository. `git.SyncRefusal(err)` turns
  that refusal into a fixed sentence and `handleWorkspaceSyncComplete` keeps the first one in
  `syncGitRefusal`: the summary of the sync is replaced by `Git 2.30.2 is too old to sync: DevDesk needs
  2.32 or later` (or `Cannot read the git version — DevDesk needs 2.32 or later to sync`) at level Warn, once,
  and a single repository outside a run says it too, instead of `N failed — check logs`
  (`TestASyncOnAGitBelowTheMinimumSaysSo`). The `F` key is not greyed for it: the version is read by the
  executor when the command starts, and `ws` holds no copy of the detection.
- **A command is bounded.** A fetch ends after five minutes (the Network profile; a
  stalled transfer ends after one minute without data), a read after thirty seconds, a
  clone after thirty minutes. They were unbounded.
- **`GIT_DIR` and its family are ignored** (finding C4): DevDesk started from a hook or an
  alias of git reads and syncs the repository it was asked about
  (`TestAStatusAndASyncActOnTheRepositoryAskedAboutWhenGitDirIsSet`).
- **A reference or a path of a repository is never an option.** The refusal of a `-` prefix
  in the archives is gone: the value goes after `--end-of-options` and is read literally
  (`TestAReferenceThatLooksLikeAnOptionIsLiteral`); a file name given to `StateOf` is a
  path, not a pattern.
- **`ReadStatus`, `RemoteURL` and the local archive accept a folder of a repository** (a
  scan target often is one) as they did: the executor acts on the top of a repository, so
  `gitexec.Locate` finds it first and the archive keeps the folder as its root.
- **git's reason is still what the row shows**: the last line of its standard error, with
  the credentials of any URL in it masked. A sync names its remote (`fetch origin`), so the
  executor reads the URLs of the remotes the Spec names (`remote.<name>.url`, `pushurl`) and the `url.<base>.insteadOf` rewrites that apply to them out of the
  configuration it already lists and masks their secrets wherever git echoes them (a `git://`
  remote prints `unable to look up user:pass@host`, in no shape of a URL), after stripping the
  escape sequences that would split a URL in two; a secret under three characters is not searched
  for (`TestAFailedSyncNeverShowsTheCredentialsOfTheRemoteURL`). No sentence of `F` changed (the
  wording of a failed sync is the story of the git view's fetch: "Naming the failure of a network
  operation" in `git-graph.md`).

Limits, written down:

- A **local filter driver still runs on the fast-forward's checkout** (`filter.<x>.smudge`
  of `.git/config`, git-lfs's after `git lfs install --local` included): emptying it would
  check a pointer out where the content belongs, so the `WriteLocal` profile leaves drivers
  to the audit of the local configuration (`internal/gitaudit`), which does not gate `F`
  (D209, an MVP that refuses programs and not for `F`). A `merge.<x>.driver` does not run
  (a fast-forward merges nothing).
- A remote that is a local path runs its `upload-pack` with the other repository's own
  configuration (the executor cannot hand it its settings).
- A `remote.<name>.fetch` refspec the repository sets is ignored by this fetch (`--refmap=` and a refspec of its
  own), so it cannot overwrite a branch or a tag; the fetch brings every branch of the remote. The filters of the user's own configuration (git-lfs's `smudge`) run on a
  clone as they do on `git clone`.
- Nothing older than git 2.47 was run here (2.32 is the harness's minimum), and Windows
  and macOS never.
- Each command costs two more processes (the check of the top of the repository and, for
  `Read` and `Network`, the listing of the configuration). `ReadStatus` of a small repository
  went from about 7 ms to about 20 ms (Linux, git 2.47, `go test -bench`, one run): a listing
  of a hundred repositories takes about three times as long. Not measured on a large
  workspace, nor on Windows or macOS.

**A repository is never scanned and synced at once, and neither runs on one
being deleted.** A scan reads the working tree while a fast-forward rewrites
it; the visible result is a report describing a tree that no longer exists. A
delete takes the tree away from under either of them. `Model.busy` is the one
predicate all three consult — `A`'s purge included, or a syncing row's counts
are blanked with nothing on the way to replace them.

**It answers from the jobs registry now** (§3.58, `internal/jobs`), which is what
makes the guard true rather than merely local. It used to read three maps of
paths this view maintained, and those knew only what *this view* had launched: a
scan started on the same repository from `:sec` walked straight past it, and the
two wrote the same cache entry. `scanning`, `syncing` and `deleting`
(`workspaces/jobs.go`) replace the three maps one for one and read the snapshot
the router broadcasts.

**`D` is guarded twice, and the second time is not redundant.** `startDelete`
refuses before the confirmation opens, because asking a question and then
declining the answer wastes the user's time; `handleConfirmDelete` asks again
because a batch sync marks its repositories from a `Cmd`, so one can take the
path while the modal is on screen — and that handler is where the irreversible
call is issued. The marker is cleared on **every** outcome, failure included:
`deleteEntry` builds its message at one site so the path cannot be omitted from
the failure, which is what would strand the row as busy for the life of the
view. Before this, a second `D` fired a second `os.RemoveAll` and reported its
failure to the user for a deletion that had in fact succeeded (§3.23).

**The token goes to the configured GitLab host and nowhere else.**
(Since DEVDESK-1030 the loader and the host rule are `internal/forgetoken`
(`Loader`, `ForRemote`), shared with `F` of the git view, which gives the token
to the forge's remote the same way (the store is read only for a stored URL that
is http(s), scheme case-insensitive, on the forge's host: an ssh or `git://` remote
never touches it, and a global `insteadOf` rewriting ssh to https no longer gets
the token; the WARN line of both views says `the forge token was not sent: the
repository's own configuration rewrites the URL of its remote or sets a connection
setting, or the URL git contacts is not of the forge's origin, or the user's git configuration follows redirects for it`); `tokenForRemote` below is `ForRemote`.)
`tokenForRemote` compares the repository's remote host with `gitlab.url`'s and
returns `""` otherwise. This is not tidiness: the workspaces view holds whatever
the user has cloned — GitHub, a customer's Gitea, a path on a share — and
`http.extraHeader` would put DevDesk's personal access token on the wire to any
of them. It is also why `internal/git` exists as a package separate from
`internal/forge/gitlab`: deciding a credential's destination in a package named
after one forge invites the default that must not exist. A foreign remote never even
reaches the loader, so the secret store is not read for it.

The keyring is read **once per batch** (`forgetoken.Loader`, a `sync.Once` closure) and
on a command's goroutine, not in `Update` — same reasoning as the clone
pipeline's. `gitlab.pull.parallel_jobs` bounds both: one number meaning "how many
git network operations at once" beats two the user has to keep in step.



## What the Scanned column means, and what the footer says

`N/M` on a directory row is **settled coverage**: how many of the repositories
nested under it have a cached scan result. It is not progress.

It used to be both. During a batch the cell counted up, one repository at a
time, so `3/12` meant "nine still to go" or "nine nobody has ever scanned"
depending on something the cell did not say — in six cells, at the far right of
a row the user is not looking at. A directory with a scan running under it now
spins and stops counting, and the batch reports in the footer, where a batch
belongs.

The footer line has three forms (D9), and the third is a deliberate surrender:

```
Scanning — 3/12                      one kind, started here
Scanning — 3/12 · Syncing — 1/4      two kinds, both started here
3 jobs running — :jobs for details   mixed, or started elsewhere
```

One line cannot carry four batches launched from three views, and a line showing
only the part it recognised would be worse than one that admits there is more.

**`queued` and `running` are not the same thing here either.** `scanOneRepoCmd`
emitted its starting message *before* waiting on the worker pool, so every
repository in a batch reported itself running the instant the batch was
dispatched: twelve spinners for four workers. The message now waits for its turn
in the pool, which is what moves the item from queued to running.

## The `CFG` column, and what a directory does with it

Five cells, after `C H M L` and before `CI`, present only when
`scan.categories.misconfig.enabled` is on. The rendering, the four states and
why it is a count rather than a glyph are in
[`scanning.md`](scanning.md#the-misconfiguration-column-cfg); what belongs here
is the one behaviour specific to this view.

**A directory sums what is under it, unlike the `CI` column.** Counts add up
across nested repositories; letters do not, which is why a directory's `CI` cell
is empty. `formatScanColumns` folds the sub-repositories' summaries in the same
pass that sums `C H M L`, taking the worst severity through
`scan.WorseSeverity`.

Two things make the directory's count **partial**, and both render the same `?`:
a sub-repository whose cache entry has no summary (nobody read it for
misconfigurations), and one nobody has scanned at all — the second is the same
condition that already pushes a `SecretsUnknown` into `foldSecrets`. The
directory cannot be more certain than what is unknown about its children.

`misconfigCell` carries `Text`, `State` and `Worst` separately, on
`secretsCell`'s model: the text has cases the state does not — a file and a
directory holding no repository print nothing at all, while a repository waiting
for a scan prints a dash — and all of them colour dim.

## Fuzzy find (`g`)

`g` opens a prompt (`fuzzy.Finder`, `internal/ui/fuzzy` — shared with the
forge explorer's `g` since §3.93): type at least 3
characters and a ranked list of directories anywhere under the workspaces
root appears, `Enter` on one drills there. The view has no tree in memory —
`currentPath`/`navigationStack`/`cursorStack` describe one listing at a
time (drill-down, above) — so a jump is not a lookup into existing state on
either side of it:

- **Finding candidates** (`fuzzywalk.go`) is a fresh whole-tree walk every
  time the prompt opens, run as a `Cmd` and reported back as
  `FuzzyPathsLoadedMsg`. `walkAllDirs` shares `isHidden`, `leadsToDir`,
  `mayFollow` and `holdsRepo` with `walkSubRepos` above — the same cycle
  guard, the same junction handling — and stops at the same boundary: it
  finds a repository and records it, but does not walk *into* one. A
  repository is a valid target to jump to; its own `node_modules` or
  `vendor` is not a candidate, for the same reason it is never a scan
  target on its own.
- **Ranking** (`fuzzy.Match`) is a plain subsequence match with no
  dependency behind it — none existed anywhere in this codebase before this
  — scored higher for a consecutive run of matched characters and for a
  match landing right after a `/`.
- **Exact mode** (DEVDESK-678): `tab` flips the prompt between fuzzy and
  exact (`Finder.Mode`, `Finder.ModeShortcut`; the header advertises the mode
  it switches to, in ws and in the forge explorer alike). Exact keeps the
  paths that contain the query literally, case-insensitively
  (`fuzzy.MatchExact`). It sorts in three keys: a path-boundary match first
  (the query occurs at the start of the path or right after a `/`, in at
  least one place), then the shorter path (counted in runes), then the
  original entry order (stable sort). The bar prints the mode (`fuzzy` or
  `exact`) before the query. The prompt always opens in fuzzy. `tab` is the declared exception `fuzzy/finder` in
  `internal/ui/keymap`.
- **Landing** (`jumpToPath`, `update.go`) does not walk anything: it
  computes, in one shot, the `currentPath`/`navigationStack` that manually
  drilling down to the target's parent would have built one `navigateIn`
  step at a time, then requests that listing with the target queued for
  selection by absolute path (`pendingSelectPath`) once it loads — a listing
  is read in whatever order the filesystem gives it, so the row is found by
  path rather than assumed to land at a particular index.

**The query lives in the footer's bar slot, not the viewport.** `fuzzy.Finder`
splits the same way the document viewer's `g` does: `View()` is the ranked
results table — the whole viewport, since a list needs real space — and
`RenderBar` draws the query through `components.BarFrame`, the identical
frame the "/" filter and the viewer's `renderGotoBar` already use, so the
rectangle that closes the viewport is the same one whichever of the three is
in it. `GetFooterHeight()` answers 4 while the mode is active (the bar's own
2 lines plus the usual empty-line-and-info-line), and the router notices the
change after the `g` keypress and re-lays-out on its own
(`app.forwardToActiveView`) — nothing here has to ask for it.

`g` is a lowercase, view-local binding (`keymap.localToggles`), the same
mechanism the document viewer's own `g` — "go to line" — already uses, and
for the same reason: the jump takes an argument, which is not a role
`home`/`end`/an uppercase action could cover. Uppercase `G` already means
"pull" elsewhere in the application (`oci_resources`) and stays that; this
is a different letter's case, not a second meaning for the same one.

## `J`: the git view of a repository (GG-13, DEVDESK-908)

`J` (`keymap.Jump`) on a git repository opens the git view (`git-graph.md`, "The view"). The key is greyed on any other row and when git is missing
or older than 2.32, with the registry's reason: `actions().Git` is `gitgraph.EntryAvailability(FactsOf(m.deps, entry.IsGitRepo))`, so the header and the
key read one computation, and `m.deps` is the router's detection of git (`shared.ScanToolsMsg`), not a second one. Not knowing is not knowing that not: until the detection
answers, `J` is offered. The key returns `OpenGitGraphMsg{Repo}` and sets `pendingSelectPath` to the row's path, which `EntriesLoadedMsg` already resolves: when `esc`
brings the user back the router enters `ws` again, the list is read again (the Git Status column shows the state the view left), and the cursor is on the repository, whatever
order the listing came in. The `F` of `ws` and the git view's `F` share a key and, one day, an action; the minimum git of `F` stays `ws`'s own.

## The rows already read, kept per directory (`listings.go`)

A listing is what the view pays the most for: every repository of a directory is a `git.ReadStatus`, 13 to 15 git
processes: the `Locate`, then six commands, each a `gitexec.Run` that checks the repository first. The `status` and the
`describe` also list the configuration (three processes each); `symbolic-ref`, `remote get-url`, `rev-list` and the
`for-each-ref` of the tags are forms that cannot start a filter driver and do not (two each, `git-graph.md`, "Executor"; the
`for-each-ref` runs only when the repository has a tag). Before that table every command was three processes, 16 to 19 a repository.
With a fake git on `PATH` that takes 85 ms per process, an estimate of the cost of one on native Windows (the reads of the git view measured about 81 ms
a process there, `docs/measurements/2026-12-06-git-view-opening-windows.md`; the commands of `ws` were not measured, so these figures stay estimates): a root of 5 repositories was 80 to 95 processes and 7 to 8 s, and is now 65 to 75 processes and about 6 s. `navigateUp` used to read the parent again in full
(`loadEntries`), so going into a repository and back up cost the same 7 s every time, while the table still showed the
rows of the directory just left under the parent's breadcrumb.

The view now keeps the rows it read, `Model.listings`, keyed by the absolute directory (`listingKey`: the root is the
expanded workspaces directory, not `""`), for the life of the view. `navigateIn`, `navigateUp` and `jumpToPath` first keep
the rows on screen (`rememberShown`, so what a sync or a scan changed since the read comes back), then `showCurrent` puts the
kept rows of the destination on screen in the same `Update`, with no `Cmd` and the cursor restored (`showEntries`, shared with
`EntriesLoadedMsg`), or reads it when it has none. Measured again with the same fake git: back up to the root and into the
same repository again are 0 processes and no `Cmd`. `rememberShown` keeps only rows that are a read of the current
directory: not those of another one while a load is in flight (`listingPath != currentPath`) and not the empty table of a
view that has read nothing yet (`listingPath` is `""` then, like the root's), which is why a directory is kept only once a
read of it landed.

What reads again: `ctrl+r` (`forgetListings`: every directory, not only the one on screen), the return from a terminal
opened in place (`TerminalExitMsg`, which may have changed anything under the root), a create, a rename and a delete (they
read the directory they act in, and the new rows replace the kept ones), and a new view (the router builds one at a context
switch). A sync does not empty them: `rememberGitStatus` copies the repository's re-read git fields onto its row in every
kept listing, so a sync that ends while the user is elsewhere shows on the way back. Entering `ws` again from another view
still reads the current directory (`Init`), as it did.

Limits, accepted: a kept row is as fresh as its read, like the rows of the directory the user stays in (nothing in this view
polls). A repository changed from outside DevDesk (a commit in another terminal, a folder deleted) shows its old state when
the user comes back, until `ctrl+r`; an action on a folder deleted since fails with its error as before. Memory grows with
the number of directories visited in the life of the view (a few hundred bytes a row).

Tests: `listings_test.go` builds a root of real repositories with `gitrepo` and counts the reads through the seam
`readRepoStatus` (`git.ReadStatus` in production): back up reads 0 repositories and shows the parent in the same `Update` with
the cursor on the folder the user came from, a directory seen again reads nothing, `ctrl+r` and the return from a terminal
forget, rows in flight are not kept under the wrong name, and a sync updates the kept row.
