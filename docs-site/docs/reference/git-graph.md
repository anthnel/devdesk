# Git view

The git view shows one repository of your workspaces: its commits, its changes, its
branches and its stash. Press `J` on a git repository in the Workspaces view to open it,
and `esc` to come back to the same row, with its status read again. It has no `:` command:
it needs a repository, and the Workspaces list is where you choose one.

For now the view **only reads**. The keys of the actions (switch, create or delete a
branch, stage, commit, stash, fetch, publish) are in the header, greyed, and the footer
says why when you press one. They are delivered one by one.

## Opening it

`J` is greyed, with its reason in the footer, when:

| Situation | Footer |
|---|---|
| the row is not a git repository | `Not a git repository` |
| git is not on your `PATH` | `Git is not installed or not on the PATH` |
| git is older than 2.32 | `Git 2.30.2 is too old: DevDesk needs 2.32 or later` |
| DevDesk cannot read the version git reports | `Cannot read the git version — DevDesk needs 2.32 or later` |

If the folder was deleted after the list was drawn, the view opens and says
`Folder no longer exists`.

## The levels

`tab` goes to the next level and `shift+tab` to the previous one; the row of levels is
under the table.

| Level | What it lists |
|---|---|
| Graph | the first 500 commits, newest first, with their short hash, subject, author and date. The lanes of the graph are not drawn yet |
| Changes | the files of the working tree: staged, unstaged, untracked and in conflict. A file changed in the index and in the working tree is listed twice |
| Branches | the local branches, the remote branches and the tags, with the commit each points at |
| Stash | the stash entries |

`/` filters the rows of the level you are on, and `ctrl+r` reads the repository again.
Nothing reads it on a timer, so what you see is as old as the last time you opened the
view or pressed `ctrl+r`. Every name a repository holds is drawn as plain text: escape
sequences and control characters in a commit subject or a branch name are replaced.

## Repositories that are not ordinary

| Repository | What the footer says |
|---|---|
| empty, no commit yet | `No commits yet`. Untracked files are still listed |
| a branch with no commit, history elsewhere | `This branch has no commits yet` |
| shallow clone | `History is shallow: older commits are not available` |
| bare repository | `Bare repository: no working tree`. Changes is empty |
| linked worktree | `Linked worktree of '<main repository>'` |
| partial clone | `Partial clone: missing objects are never downloaded from here`. The view never downloads an object by itself |
| detached HEAD | `HEAD detached at <short hash>` |
| a folder that belongs to another user | `Git refuses this repository: it belongs to another user (safe.directory)`. DevDesk never changes git's safe directories: do it yourself if you trust the folder |
| anything else git cannot read | `Cannot read this repository`, then the first line of the error |

## What is checked, and what is not

The view starts git through DevDesk's one executor, with the settings that stop a
repository from running a program of its own while it is read: no hook, no filter, no
file system monitor, no external diff, no pager, no signing program, and no index lock.
These are checked by tests on real temporary repositories, including repositories set up to
run a program if anything triggered it.

Not checked, and said plainly:

- **Windows, macOS and WSL.** The view's tests run on Linux. They are also run by the
  Windows, macOS and git 2.32 jobs, but nobody has looked at the view on those systems. The
  actions that change a repository are greyed everywhere but Linux and WSL2 until those runs
  show no unexplained failure.
- **git 2.32.** The minimum is 2.32, and the reads are exercised on it by CI; most of the
  development was done on a more recent git. Listing the worktrees needs git 2.36: before
  that a linked worktree does not name its main repository.
- **A repository another user owns** is recognized by its owner on Linux and macOS only. On
  Windows it reads as `Cannot read this repository — git does not find a repository there`.
- For a failure git reports itself (a damaged reference, for example), the footer carries the first
  line of the error, made safe to draw and cut, but written by whoever made the repository. A folder
  git does not find a repository in has a fixed phrase instead.
