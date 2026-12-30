# Workspaces

The `ws` view lists local repositories and plain directories side by side, and lets you scan and sync git repositories in place. This page explains the reasoning behind its file icons and its sync behavior — the "why", not a field-by-field reference.

## The leftmost column: what a row *is*

Each row in `ws` starts with a glyph naming what the entry **is**: a git repository, a directory, or a plain file. This replaced an earlier column that answered a different question — whether a directory looked like a *project* (by sniffing for `go.mod` or `package.json`) — which wasn't useful enough to keep as a whole column.

The repository glyph is the one that earns its place: most of the row's actions (scan, sync, delete, open) only apply to git repositories, and shortcuts that don't apply get greyed out. Without a visual cue for "this is a repository," the user watches keys dim with nothing on the row explaining why.

A few implementation notes worth knowing if you're extending the icon table:

- **Basename is checked before extension.** `Dockerfile` has no extension at all, and `Dockerfile.dev` has `.dev`, which matches nothing — so an extension-first lookup would misclassify both.
- **Icons are colored by role, not by file type.** Coloring by file type (the way tools like `eza` do) tells you nothing actionable — `.go` vs `.rs` doesn't change what you can do with the file. Coloring by *role* (repository / directory / file) mirrors the same three-way split the action-availability logic already uses, so the color anticipates what the shortcut row is about to say.
- **Icons don't get invented for uncertain cases.** File types without a clearly appropriate glyph (`.kt`, `.scala`, `.hs`, `.zig`, `.tf`, …) fall back to a generic code-file icon rather than guessing.
- **The icon column carries no title and isn't searchable or sortable** — it adds no text a user could type, so filtering stays scoped to name and remote.

A git repository is given the *same* visual role wherever DevDesk shows one — in `ws`, in the security inventory, and in the forge explorer. One object, one color, across three otherwise-unrelated views.

`J` on a repository opens its [git view](../reference/git-graph.md): commits, changes, branches and stash.

## The activity dot

The same leftmost column doubles as an activity indicator. A row at rest shows its icon. While something runs on it, the icon gives way to a dot:

| Glyph | Meaning |
|---|---|
| `●` / `○` | Running (the dot blinks). |
| `◴` | Queued, waiting to start. |
| `⊗` | Failed. It stays until the next attempt on that row, and survives `ctrl+r`, leaving the view and returning, and switching context and back. |

The colour repeats the state, never the operation: a scan, a sync and a delete look the same. What is being done is in the footer, which describes the selected row (for example `● Scanning ~/w/app`) beside the batch progress. When something fails, the footer shows the failure for three seconds; afterwards the row's `⊗` carries it (`⊗ ~/w/web: last scan failed — check logs`). The cause is always generic. The details are in the logs.

On a directory that is not a repository, the dot reflects the repositories under it: running wins over queued, which wins over failed. Pressing `S` on a directory makes that directory blink.

While an item is running, the Scanned cell reads `scanning` and the Git Status cell reads `syncing` or `deleting`, in dim text. A queued row keeps its normal cells. A failed scan or sync can be retried with `S` or `F` on the same row; a scan failure also shows in the security inventory, a sync failure does not. A failed delete is also marked with `⊗`.

## Last Tag

The **Last Tag** column shows one tag of the nearest tagged commit reachable from `HEAD`, lightweight or annotated, next to the Git Status column. When that commit carries other tags, the cell ends with `(+)`: `2.4.2 (+)` for a commit tagged `2`, `2.4` and `2.4.2`.

The tag shown is the most complete one: the one with the most numeric components (`1.2.3` before `1.2` before `1`). A leading `v` is not counted and is shown as written. Among tags with as many components, the highest version wins (`1.10` over `1.9`), and a pre-release such as `1.2.3-rc1` ranks below the final `1.2.3`; a tag that is not a version, such as `latest`, ranks after every version. A pre-release with more components still wins over a shorter final version, so `1.2.3-rc1` is shown over `1.2`. A tag too long for the column is shortened with `…`, never the `(+)`.

The `/` filter looks at every tag of the commit, not only the one shown, so you can find a repository by a tag hidden behind `(+)`. A repository with no tag shows a dimmed placeholder, so an untagged repository doesn't look like a tagged one. Like other optional columns, it is the first to be dropped when the terminal is too narrow.

## Going back up

`ws` keeps the rows of every directory it has read while it stays open. Going
back up with `←` or `esc`, or into a directory already seen, shows its rows at
once, with the cursor on the folder you came from: no git command runs. Reading a
directory is what costs (several git commands per repository, which is slow on
Windows), so it happens when you first enter a directory, on `ctrl+r`, after a
terminal opened in place, and after you create, rename or delete something there.

The kept rows are as fresh as their last read. A change made outside DevDesk (a
commit in another terminal) shows after `ctrl+r`, which reads every directory
again. A sync (`F`) updates the rows it read, wherever you are.

## Fuzzy find (`g`)

`g` opens a prompt: type at least 3 characters and a ranked list of
directories anywhere under the workspaces root appears — not just the ones
in the current listing — and `Enter` on one jumps straight there, however
deep. It's a shortcut past manual drill-down for a tree with more than a
couple of levels.

The candidate list is a fresh walk of the whole tree every time the prompt
opens, run in the background so typing stays responsive; the view itself
keeps no tree in memory between prompts. The walk stops at each repository
boundary — a repository is a valid jump target, but its own `node_modules`
or `vendor` never is, the same rule scan and sync already use. Ranking is a
plain subsequence match (typed characters must appear in order, not
consecutively) scored higher for consecutive runs and for a match landing
right after a `/` — so `wsdd` beats a same-length coincidental match buried
mid-path when both contain the letters.

Press `tab` in the prompt to switch to exact matching: the query must appear
as one contiguous piece of the path, ignoring case. Results that start at the
beginning of the path or right after a `/` come first, then shorter paths,
then the original order. The bar shows the current mode (`fuzzy` or `exact`)
before the query, and the shortcuts header names the mode `tab` switches to
("Exact match" or "Fuzzy match"). The prompt opens in fuzzy mode every time.
The forge explorer (`:ge`) has the same `g` prompt, and the two views share
the same behavior.

The query field sits in the same footer bar slot as the `/` filter and the
document viewer's `g` (go-to-line) — the same framed rectangle, never two
different implementations of it. It's a lowercase, view-local binding, like
the viewer's own `g`: the jump takes an argument (the query), which is not a
role any uppercase action or the arrow keys can cover.

## Syncing workspaces

The sync action (`F`) fetches a repository and fast-forwards it if it's safe to do so. It's the mirror image of cloning: the explorer creates repositories that don't exist yet, while workspaces reconciles ones that already do.

### What a sync runs, and what it never does

A sync runs `git fetch` of the remote the branch pulls from, then a fast-forward, and nothing else of the repository's own: none of its hooks (the `post-merge` hook that git-lfs installs is one, and it no longer runs on `F`), no file system monitor, and no program its `.git/config` names for the transport. Your own git configuration still applies: your credential helpers and your ssh command are used. It writes its branches only under `refs/remotes/<remote>/`, moves no tag and deletes no reference (whatever the repository's own `remote.<name>.fetch` lines say, another branch and a tag are never overwritten): a tag the remote moved keeps its value here and the remote-tracking branch of a branch the remote deleted stays, even when your git configuration asks to prune (earlier versions forced the tags and pruned; they no longer do). The git view's `F` is the same action. DevDesk's forge token goes only to a remote of the forge's own address (scheme, host and port), and a repository whose own `.git/config` rewrites its remote URL (`url.<base>.insteadOf`) or sets a proxy, a resolved name, a certificate store or a switched-off verification for it is fetched without the token: the footer says how many repositories were. What a sync does not cover: a filter driver the repository defines still runs when the fast-forward checks files out, the filters of your own git configuration run on a clone, and the fetch ignores the `remote.<name>.fetch` lines of the repository and brings every branch of the remote.

### No dedicated screen

Unlike cloning, which opens a selection list because its rows don't exist until the clone runs, sync has nothing new to show — every repository is already a row on screen. So sync decorates existing rows instead of opening a new view: the row's dot blinks and its Git Status cell reads `syncing`, the same way a running scan shows `scanning` in the Scanned cell, and the row's data refreshes once the sync completes.

### Progress vs. summary are different kinds of information

A batch sync updates many rows over time — that's an ongoing *state*, recomputed every frame from the underlying job registry. A completion message ("12 repositories synced"), by contrast, is a one-time *event*. Conflating the two used to mean a progress line could be posted when the first repository started and then silently expire (footer messages have a fixed lifetime) while the ninth repository was still fetching. Splitting them fixes that: progress is derived continuously, and the summary is posted once, when the whole batch settles.

### What "sync everything under here" means

Scan and sync share one targeting rule instead of each getting a separate selection mode: pressing the key on a git repository acts on that repository; pressing it on a plain directory acts on every repository nested underneath, at any depth; anything else does nothing. One rule for two actions is simpler to learn, and their shortcuts appear and disappear together.

The recursive walk stops as soon as it finds a repository — so a repository's own `node_modules` is never descended into. That pruning does the real work of keeping the walk cheap; an artificial depth limit isn't needed once the walk already stops at repository boundaries. The walk also follows Windows junctions/symlinks correctly (checking the actual target rather than trusting `IsDir()` on the link itself), with a cycle guard based on comparing files rather than resolved paths, since path resolution doesn't reliably unwind a junction.

A repository is recognized by *inspecting the directory's own listing* rather than by `os.Stat`-ing a fixed `.git` path — this also catches bare repositories (which have `HEAD`, `objects`, and `refs` at the root, but no `.git`), which would otherwise be silently skipped as scan/sync targets.

### Partial reads are surfaced, not swallowed

If a directory can't be read during the walk, that failure is counted, not silently dropped. The count reaches the screen two ways: a warning is shown when a scan or sync ran on a tree that could only be partly read, and a directory where *nothing* was found because reading failed gets a distinct "couldn't check" message rather than being reported as having no repositories. The reasoning: not being able to look somewhere is not the same claim as having looked and found nothing.

### Sync refuses more than it does

`git.Sync` is conservative by design — every refusal is deliberate, not a missing feature:

| Situation | Result |
|---|---|
| Behind, clean, no local commits | Fast-forwarded |
| Nothing to pull | Reported up to date — unpushed local commits don't change this; sync is strictly the pull direction |
| Local commits the remote lacks | Skipped: "diverged — N commits ahead" |
| Uncommitted changes (including untracked) | Skipped: "uncommitted changes" |
| Detached HEAD, or no upstream configured | Skipped, with the reason named |
| Remote unreachable | Reported as failed (distinct from "skipped" — the repository's state relative to its owner's intent is unknown) |

There is no merge, no rebase, no stash, and never a push. A divergence between local and remote history is a decision about someone's unpublished work; a tool that guesses at resolving it risks destroying hours of work irreversibly.

Notably, the fetch against the remote always runs first, regardless of what the sync ultimately decides to do — because the "how far behind" count comes from a *local* tracking ref that's only accurate immediately after a fetch. This means even a repository whose sync is declined (diverged, dirty, etc.) still has its ahead/behind counts refreshed, because the network round-trip already happened.

### Mutual exclusion

A repository is never scanned and synced at the same time, and neither operation runs on a repository that's mid-deletion: a scan reads the working tree while a fast-forward rewrites it, and running both would produce a report describing a tree that no longer exists by the time you read it. A single "is this path busy" check, backed by the application's shared job registry, guards scan, sync, and delete against each other — including jobs started from *other* views (e.g., a scan launched from the security view is visible to workspaces' guard too, because both read the same registry rather than each view tracking its own state).

### Credentials stay scoped to the configured host

The token used for git operations is only ever attached when the repository's remote host matches the configured forge host. A workspaces tree can hold clones from anywhere — GitHub, a client's self-hosted Gitea, a path on a network share — and attaching a personal access token to every outbound request regardless of destination would leak that token to unrelated hosts. This is also why the generic git-sync logic lives in its own package rather than inside the GitLab-specific integration: keeping the two separate avoids a default where a credential could leak by omission.

The token also never follows a redirect. Once git has followed one, it sends every following request of the fetch to the new address, token included, whatever host that is. So when DevDesk sends the token, a fetch the forge answers with a redirect fails instead. That happens for a remote URL without `.git` that the forge sends on to the one with it, for a project that was renamed or moved, and for an `http://` remote the forge sends to `https://`. The footer then says `The forge redirected the remote of <name>: set its final URL`. Set the URL the forge redirects to with `git remote set-url origin <final URL>` (usually the one that ends in `.git`, under the project's current path, over `https://`), then sync again. Without a token, for a remote of another host, nothing changes. If your own git configuration says to follow redirects for that address (`http.<url>.followRedirects`), the token is not sent at all and the footer says the repository was fetched without it.

## What the "Scanned" column means

The `N/M` count on a directory row is **settled coverage** — how many of the nested repositories have a cached scan result — not live progress. It used to try to be both: during a batch scan, the same cell counted up in real time, which made a mid-batch `3/12` ambiguous (nine remaining? nine never scanned?) shown in a cell far from where the user was looking. Now the cell simply stops counting and reads `scanning` while a scan is running underneath it, and progress is reported where batch progress belongs: the footer.

The footer message for a batch has three forms, and the third is a deliberate concession:

```
Scanning — 3/12                      one kind of job, started from here
Scanning — 3/12 · Syncing — 1/4      two kinds, both started from here
3 jobs running — see job list        mixed, or started elsewhere
```

A single line can't meaningfully summarize four batches launched from three different views, so when it can't identify the specific jobs, it says so honestly rather than showing a partial, misleading count.
