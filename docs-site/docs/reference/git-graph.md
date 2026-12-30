# Git view

The git view shows one repository of your workspaces: its commits, its changes, its
branches and its stash. Press `J` on a git repository in the Workspaces view to open it,
and `esc` to come back to the same row, with its status read again. It has no `:` command:
it needs a repository, and the Workspaces list is where you choose one.

The view reads the repository. It writes only when you ask, with one of these keys: `F`, which fetches and fast-forwards (see
[Fetching and fast-forwarding](#fetching-and-fast-forwarding)), `Z`, which pushes the current branch to its upstream (see
[Pushing](#pushing)), `enter` on a local branch of the Branches level, which switches to it (see
[Switching a branch](#switching-a-branch)), `enter` on a remote branch, which creates the branch that tracks it (see
[Tracking a remote branch](#tracking-a-remote-branch)), `space` on the Changes level, which stages and unstages, `N`, which makes a branch (see [Creating a branch](#creating-a-branch)), `D`, which deletes a merged local branch (see
[Deleting a branch](#deleting-a-branch)), and `P`, which deletes all the merged local branches that are safe to lose in one go (see
[Pruning merged branches](#pruning-merged-branches)). `enter` on a commit lists the files it changed, `enter` on a file of that list or on a
changed file shows its diff (see [The files of a commit](#the-files-of-a-commit) and [Diffs](#diffs)). `N` on the Changes level commits what is staged (see [Committing](#committing)), `N` on the Stash level stashes your work in progress (see [Stashing](#stashing)), `enter` there applies a stash entry DevDesk made and drops it (see [Applying a stash entry](#applying-a-stash-entry)), and `D` drops one (see [Dropping a stash entry](#dropping-a-stash-entry)).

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

## How it opens

The view reads the repository when you open it, and the reads answer one by one: the header
names the branch as soon as git has said where HEAD is, and each level fills as its own read
answers, so the level you are on shows its rows without waiting for the others. While the
level you are on is empty and its read is still under way the footer says
`Reading the repository...`; once it has its rows, or its answer was empty, it does not.
DevDesk never has more than 4 git commands running at once for these reads, so opening a
repository does not start a dozen processes.

The status is the one read that can take long, on a big working tree and on Windows most of
all, because git has to look at every file. When it has been running for more than half a
second the footer says `Reading the status is slow — run git status once in a terminal`.
The view reads without touching git's index, so it cannot make that faster itself: git keeps
what it learned about the files in the index, and a first `git status` after a clone is the
one that writes it. Run `git status` once in that repository, then open the view again.

To measure the opening on your machine, from a checkout of DevDesk,
`go run ./internal/gitread/cmd/gitread-timing <repository>` prints the duration of each step
and how many git processes ran, and nothing of the repository: no path, no branch name.

## The levels

`tab` goes to the next level and `shift+tab` to the previous one; the row of levels is
under the table.

| Level | What it lists |
|---|---|
| Graph | the first 500 commits, newest first, with their short hash, references, subject, author and date. The `Graph` column draws the lanes that join the commits. See [The commits](#the-commits) |
| Changes | the files of the working tree: staged, unstaged, untracked and in conflict, each with what changed. A file changed in the index and in the working tree is listed twice. See [The status](#the-status) |
| Branches | the local branches, the remote branches and the tags, with the commit each points at. See [The branches](#the-branches) |
| Stash | the stash entries, with their message, date, branch and short SHA. `N` stashes your work in progress, `enter` applies and drops an entry DevDesk made, `D` drops one. See [Stashing](#stashing), [Applying a stash entry](#applying-a-stash-entry) and [Dropping a stash entry](#dropping-a-stash-entry) |

`/` filters the rows of the level you are on, and `ctrl+r` reads the repository again.
The view also reads it again when your terminal gets the focus back, so what another
program did meanwhile shows up. With `app.when_unfocused: run` the router does not tell
the view about the focus, so nothing is read again at that moment. Nothing reads it on a timer: what you see is as old as the
last time you opened the view, pressed `ctrl+r` or came back to the terminal. Every name a repository holds is drawn as plain text: escape
sequences and control characters in a commit subject or a branch name are replaced.

## The branches

The Branches level lists, in one table, the local branches, then the remote branches, then the tags, each sorted by name.
The `Type` column says which, and `/` filters on it, so `tag` shows the tags alone. The level acts in these ways: `enter` on a local
branch switches to it ([Switching a branch](#switching-a-branch)), `enter` on a remote branch tracks it ([Tracking a remote branch](#tracking-a-remote-branch)), `N` makes a branch ([Creating a branch](#creating-a-branch)), `D` deletes a merged one ([Deleting a branch](#deleting-a-branch)) and `P` prunes
the merged ones ([Pruning merged branches](#pruning-merged-branches)); the rest only shows.

- `Commit` is the short hash of the commit the reference points at. An annotated tag shows the commit it ends at, like a
  lightweight one; a tag that points at no commit (a tag of a tree) shows `-`.
- A star in the first column marks the branch that is checked out. No row is starred on a detached HEAD.
- `Upstream` is the branch a local branch tracks, and `Tracking` says how far it is from it: `⇡2 ⇣1` is two commits ahead and
  one behind (both numbers are always written), `gone` means the upstream was deleted. A branch that tracks nothing has both
  empty. `Upstream` is the first column to go when the terminal is narrow.
- A remote branch that no local branch tracks, and that no local branch is named after (`origin/feature` and a local
  `feature`, whatever the remote is called), says `no local equivalent`. `/` finds them with `no local`; `enter` [tracks one](#tracking-a-remote-branch). A remote's own
  `HEAD` shows where it points (`→ origin/main`) and is never marked.
- Nothing creates, deletes or moves a tag: `enter` and `D` on a tag are greyed, and say so when you press them.
- Names are drawn as plain text, in any script, and a name that starts with a dash is a name like any other.
- Past 5 000 references of a kind the footer says `and N more references not shown`; the header counts the rows that are shown.

The level is filled from the same read as the other levels, so opening it costs no more. `esc` still goes back to the workspaces list.

## The commits

The Graph level lists the commits of every local branch, remote branch and tag, and of `HEAD`, in
git's topological order: a commit comes before its parents. One `git log` reads the first
500. When a move (`up`, `down`, `pgup`, `pgdown`, `home` or `end`) leaves the cursor on the last row, the next 500 are read and added
below, with the cursor, the row it is on and the lanes where they were: the page is added to the list,
and what the lanes drew is the same as if all the commits had been read at once. The footer says
`Reading more commits...` while a page is read. Pages are read one at a time, only when you move
to the last row, and never while the view is closed.

- At the end of the history, pressing `down` or `pgdown` on the last row says `End of history`.
- If a page cannot be read, the commits already loaded stay, the footer says `Cannot read more commits — ...`
  and moving onto the last row asks again.
- The list holds at most 5 000 commits. Past them the footer says
  `History truncated: use a terminal for older commits`.
- While a filter (`/`) is on, no page is read, and the footer says
  `The filter only covers the commits loaded so far — clear it to load more`. Clear the filter
  (`/`, then `esc`) and move to the last row to read the next page.
- If a branch moves between two pages (a fetch, a commit made in a terminal, a rebase), the list is read
  again from the start and the footer says `History changed — reloaded`. The cursor stays on its commit when
  it is still in the first page, and goes to the first row otherwise. References, HEAD and the other levels are
  read again with it.
- A change that leaves the commit just before the next page where it was is not noticed: for example, deleting a
  branch whose commits are all in pages you have not loaded. The next page then follows the new state. `ctrl+r`
  reads everything again.

The `Refs` column names what ends at a commit:

- `HEAD -> main` is the branch that is checked out, and `HEAD` alone means a detached HEAD;
- then the other local branches, the remote branches (`origin/main`) and the tags, written
  `tag: v1.0`.

The column is at most 32 cells wide. When the names of a commit do not all fit, the last ones are
replaced by `+N`, N being how many are left out: `HEAD -> main, origin/main +2`. `/` still finds a
commit by a name that `+N` hides. `/` is also how you restrict the list to a branch or a tag:
it is a text filter, so a name that starts with a dash is searched for as it is, and nothing
is run or written.

The `Graph` column draws the lanes that join each commit to its parents: a dot for the commit, a vertical stroke for a
branch that goes on, a stroke that leaves the commit sideways for a merge or a fork (an octopus merge opens several). A
lane keeps its colour from the commit that opens it to the one that ends it, and the eight colours follow your theme
(`lane_1` to `lane_8` in a theme file; a theme without them uses its own palette). The colour only helps tell
neighbouring lanes apart: the shapes carry the structure, and past eight lanes a colour is used again. The column is
as wide as the widest row it draws (5 cells at least), and when there are more lanes than the window leaves room for,
or more than ten, the last ones are grouped into a single `…` (`..` in the ASCII set) so the other columns keep their
place. When your terminal or locale draws ambiguous-width characters on two cells (an East Asian locale, or
`RUNEWIDTH_EASTASIAN=1`), the lanes are drawn with `* | / \ - +` only; nothing is configured for it. That choice and the
colours have been checked on Linux only.

A commit subject is shown on one line: escape sequences, line breaks and control characters in it are
replaced, and a subject longer than 200 cells ends in `…`. Names in any script keep their columns
aligned; that has been checked on Linux only.

## The status

The header names the repository, the branch, the upstream the branch tracks and how far
the branch is from it:

| Header line | Says |
|---|---|
| `Branch` | the current branch, or `HEAD detached at <short hash>` in the warning colour when no branch is checked out. No branch is marked current then |
| `Upstream` | the branch it tracks (`origin/main`), `none` when it tracks nothing, `origin/main (gone)` when that branch was deleted |
| `Tracking` | `⇡n ⇣m`: `n` commits ahead of the upstream and `m` behind it. A dash when there is nothing to count against |

The marks are the ones of the Git Status column of Workspaces, which prints them differently: `⇡2⇣5` after a `⇕` when both sides moved, only the side that is not zero, and nothing when the branch is level. The counts are those of the last fetch: the view never contacts a remote to read. The
header's column is a quarter of the terminal, so a detached HEAD is worded in a shorter
form on a narrow one, down to `(detached)`; the footer always says it whole.

Changes lists one row per file and per area, with what changed (`modified`, `added`,
`deleted`, `renamed`, `copied`, `type changed`). A renamed file shows `old → new`. A
conflict says the two sides (`both modified`, `deleted by us`, `added by them`...). A
submodule is a row of its own, never a file, compared by the commit it points at
(`submodule: pointer modified`, `submodule: folder missing`): the view never looks inside it. Names are exact (spaces, accents, a line feed or
a leading `-` included) and drawn as plain text.

Because the view never looks inside a submodule, two states have no row: a submodule whose
files you edited (or added files to) and a submodule that was never initialized (its folder is
empty). Use `git status` in a terminal, or `git submodule status`, for those. DevDesk never
updates, initializes or commits a submodule: even with `submodule.recurse=true` in your
configuration, a switch or `F` runs with the recursion switched off, leaves the submodules where they
are and says `Submodules are not updated by DevDesk`.

The list stops at 5000 files and says `and N more files not shown`. A directory of untracked
files counts as one entry. The status is read without taking git's index lock, so it works
while another git command runs. When git cannot open a folder (no read right, or on Windows a path
longer than the system allows with `core.longpaths=false`), its files are missing from the list and
the footer says `Not every change is listed: git could not read <folder>`.

## The files of a commit

`enter` on a commit of the Graph level lists the files that commit changed, in a table of its own (Status and
Path) in place of the commits. The tab row stays on Graph, the header counts the files, and the footer says
`Commit 1a2b3c4d changed 12 files`. The first row, `All files`, is where the cursor starts: `enter` on it opens the diff of the
whole commit, and `enter` on any other row opens the diff of that one file. `esc` in the viewer comes back to the
list on the same row; `esc` on the list goes back to the commits on the same commit; `esc` again leaves the view.
`tab` closes the list too, on its way to the next level. `/` filters the files by status or path.

| Status | Means |
|---|---|
| `A added` | the commit created the file |
| `M modified` | its content or its mode changed |
| `D deleted` | the commit removed it |
| `R renamed 88%` | moved, with the old and the new name (`old → new`) and how much of the content is the same |
| `C copied 100%` | a copy of a file that is still there, with both names |
| `T type changed` | a file that became a link or the other way round |

A commit is compared with its **first parent** (a merge shows what the branch it brought in changed; the first commit of a
history against nothing, so every file is added). The list does not say how many lines changed: git only counts them
by reading every file of the commit, which would make a commit of thousands of files slow to list, so the diff is where
to look. A commit that changed no file lists only `All files`, says `Commit 1a2b3c4d changed no file`, and its diff says `No differences`. A list stops at 5000 files
and says `Commit 1a2b3c4d changed 7312 files — 2312 not shown`, and `All files` still opens the whole diff; a commit so large
that git's output is cut says `changed more than N files`.

A copy opens a diff that shows the new file as wholly added: the old name is not part of what the commit did there. Renames and copies are looked for among at most 400 files on each side; in a commit that moves or copies more, the files show as added and deleted. `enter` on a commit is greyed for the first moments after the view opens, until DevDesk knows what kind of repository it is.

Names are exact and drawn as plain text (a line feed, an escape sequence or a leading `-` included), and the diff of a
file you choose shows only that file, whatever its name looks like. A binary file, a deleted file and a submodule are
shown as the diff says. The list is read when you press `enter` on a commit (one git command, two processes) and not when the
view opens; on a partial clone whose git cannot refuse by itself, `enter` on a commit is greyed with the reason that a diff gives.

## Diffs

`enter` on a file of the files of a commit, or on a file of the Changes level, opens its diff in the
viewer, coloured and scrollable. The viewer has its own keys (`/` to search, `w` to wrap, `n` for line
numbers, `c` to turn the colours off, `d` to change the layout, see [Two columns](#two-columns), and `←`/`→` to [scroll sideways](#scrolling-sideways)); `esc` there goes back to the same level and the same row, and reads
nothing again.

- A commit (its `All files` row) is shown against its **first parent**; the first commit of a history against nothing, so every
  file is new. A merge shows what the branch it brought in added.
- A staged file is shown as the index against the last commit, and an unstaged one as the working tree against
  the index. A file changed in both is two rows, so each shows its own. A renamed file shows the old name removed
  and the new one added.
- An **untracked file has no diff**: `enter` is greyed on it and says
  `Untracked file: nothing to compare it with`.
- On a partial clone whose git cannot refuse by itself, a diff that would download an object is greyed and says
  so; DevDesk never downloads one.

### The whole file

A diff of **one file** shows every line of the file, the unchanged ones among the added and removed ones, so the change is
read where it sits, as in an editor; the viewer scrolls to the first changed line. The diff of a **whole commit** (its `All files`
row) shows only the changed lines with the three lines around them, since every file of a commit shown whole would fill the limit
below. A file of the Changes level, staged or not, and a file of a commit open whole.

- `a` switches a diff between the two, in one column and in two. It reads the diff again, so the footer says `Loading` for a
  moment, and it waits while a read runs (`Wait for the diff to be read — esc cancels it`). The header says `diff · whole file`
  while the whole file is shown. A document that is not a diff of the repository, such as a `.patch` file opened from the file
  browser, has no such key: pressing `a` there says `Only a diff read from the repository can show its whole file`.
- The limit is the one of every diff, 1 MiB or 20 000 lines. A file longer than that is cut where the diff is cut, and the
  footer says so and adds `changes may be below the cut — a shows them`: `a` reads the changed lines,
  which are not cut.
- A binary file says it is binary and a submodule shows the commit it points at, whole file or not. The text of the unchanged
  lines is shown as safely as the changed ones: an escape sequence or a bidirectional mark in a line the change did not touch
  is drawn as text too. Nothing of the repository runs for it, and a partial clone downloads nothing.

### Two columns

From **120 columns** a diff opens in two columns: the old text on the left, the new text on the right, each line with its
number in the file. A removed line faces the added line that replaces it; a line with no counterpart faces a hatched cell.
Every line carries a `-` or a `+` as well as its colour, and inside a modified line the characters that changed are
marked more strongly, on both sides. In a narrower terminal the diff stays in one column, the unified text.

- `d` switches between the two layouts, and the choice lasts until you close the viewer. Two columns can be asked for from
  **80 columns**; below that `d` is greyed and says `Two columns need 80 columns or more`. A document that is not a diff has no
  such key: pressing `d` there says `Only a diff can be shown in two columns`.
- A line wider than its column is **cut** with `…`, never wrapped, so the two columns stay aligned; [scroll
  sideways](#scrolling-sideways) to read the rest. A tab advances to the next multiple of four cells.
  In two columns `w`, `n` and `g` are greyed: the lines are cut, the numbers are always shown and are the ones of the file, and
  the jump counts the lines of one column.
- `/` and `s` search the unified text, as in one column, so a `+` or a `-` is part of what is searched: the rows that hold a
  match stay and each occurrence is highlighted. `Y` copies the unified text, never the columns. The notes of the footer are
  the same in both layouts.
- The marks of the characters that changed are looked for between two lines that face each other, and only when it is cheap. A
  line over 4000 bytes, or two lines that share less than a quarter of their characters, are shown with the colour of the
  line alone. Past 200 by 200 characters a pair, or in a diff so large that the search would take long, a whole stretch
  between what the two lines share is marked rather than the characters inside it.
- An added line is tinted **green** and a removed line **red**, and the characters that changed are the same colour,
  stronger. The tints are the `diff_added`, `diff_deleted`, `diff_added_changed` and `diff_deleted_changed` keys of a theme
  file; a theme without them gets a green and a red of its own background's lightness. The text on them keeps the contrast of
  the theme's text, and solarized light, whose text has little room, shows paler tints; the `+` and `-` and the hatch say the same thing
  without colour, and `c` turns the tints off.

What a repository holds is as safe in two columns as in one: an escape sequence, a bidirectional mark or a control character
is drawn as text before the columns are laid out, in the left column and in the right one.

### Scrolling sideways

With wrap off, `→` and `←` move the text of a diff by 8 columns, and `shift+→` and `shift+←` by half the width of the
text. Both columns move together. The line numbers and the `-` or `+` sign stay in place, and `…` marks each side where a
line continues. For example, on a long changed line, press `shift+→` to see its end. The footer shows
`columns 17-96 of 212`.

`/` and `Y` still read the whole text. A line is read up to 10 000 columns, and the footer then adds
`line cut at 10000 cells`.

When the keys are greyed, pressing one says why:

| Message | What to do |
|---|---|
| `Wrap is on — w turns it off to scroll sideways` | press `w` |
| `Window too narrow to scroll sideways` | widen the terminal |
| `Every line fits — nothing to scroll` | nothing: you see every line whole |

With wrap on, a line that holds tabs can run past the edge. Press `w` to turn wrap off and scroll instead.

### File headers

The viewer does not show git's technical header (`diff --git`, `index`, `---`, `+++`) as such.

- **One file:** the header is hidden, with the first `@@` line when it starts at the top of the file and names no
  section. The footer says `New file`, `Deleted file` or `Mode 100644 → 100755`. When there is nothing else to show, a
  row says `New empty file`, `Deleted empty file` or `Mode changed 100644 → 100755`.
- **All files:** each header is one separator row, such as `docs/guide.md — new file`. A path that is too long loses its
  start, so the file name and the `— new file` stay.
- Line numbers, `g` and the `Lines` count are those of the lines shown. `/` does not search hidden lines.
  `Y` copies the whole text, headers included.

Some headers read differently:

- A header DevDesk does not recognize is shown as git wrote it.
- A staged rename has two separators, the old name as a deleted file and the new one as a new file.
- A diff cut at the limit right after the new mode of a file reads `Mode changed`.

The footer of the viewer says what the diff is, for as long as it is open:

| Footer | Means |
|---|---|
| `External diff and textconv are disabled` | the diff is the one of the content as it is stored. An external diff program, a diff driver or a textconv filter that the repository names is **never run**, and this is said for every diff, whether the repository sets one or not |
| `diff truncated at 20000 lines` | the diff is longer than 1 MiB or 20 000 lines and is cut there; the number is the lines shown |
| `changes may be below the cut — a shows them` | after the line above, for a whole file: the lines that changed may be past the cut, and `a` shows them |
| `No differences` | there is nothing to show: the file went back to what it was since the list was read, or the commit changed no file |

A binary file reads `Binary files a/x and b/x differ`, and a submodule shows the commit it points at
(`Subproject commit ...`). A path that starts with a dash, or looks like a glob or a `:(top)` pathspec, is a file name:
only that file is shown. A failure reads `Cannot read this diff`, then the first line of git's error; this is
also what a path longer than 260 characters says on Windows when git cannot open it.

What a repository holds is shown, never acted on. An escape sequence in a file is drawn as `␛[2J`, a bidirectional
or zero-width character as `<U+202E>`, a control character from the C1 range likewise, and a carriage return as `␍`, so a
line that ends in CRLF says so. `Y` copies the text as it is shown, with those pictures, not the bytes git printed.
DevDesk changes nothing about line endings: with `core.autocrlf=true` a file saved with CRLF shows only the lines that
changed, and with it off every line shows as changed and ending in `␍`.

Reading a diff starts one git command, three processes in all, when you press `enter`; opening the view starts none for it.
`esc` in the viewer stops the read if it has not finished.

Not checked: how this behaves on native Windows (git for Windows checks files out with CRLF by default, and a path over
260 characters needs `core.longpaths`), on macOS and on git 2.32, and how the two columns look on a real terminal narrower than 80 columns or one that draws ambiguous-width characters on two cells. The diff is tested on Linux, on real repositories,
including ones set up to run a program if anything started one.

## Repositories that are not ordinary

| Repository | What the footer says |
|---|---|
| empty, no commit yet | `No commits yet`. Untracked files are still listed |
| a branch with no commit, history elsewhere | `This branch has no commits yet` |
| shallow clone | `History is shallow: older commits are not available` |
| bare repository | `Bare repository: no working tree`. Changes is empty |
| linked worktree | `Linked worktree of '<main repository>'` |
| partial clone | `Partial clone: missing objects are never downloaded from here`. The view never downloads an object by itself |
| detached HEAD | `HEAD detached at <short hash>`, also in the header |
| a folder that belongs to another user | `Git refuses this repository: it belongs to another user (safe.directory)`. DevDesk never changes git's safe directories: do it yourself if you trust the folder |
| anything else git cannot read | `Cannot read this repository`, then the first line of the error |

## When a refresh cannot read the repository

The view reads again when it is opened, on `ctrl+r` and when the terminal gets the focus back; never on a timer,
and never by taking git's index lock, so an editor writing the index does not make a refresh wait or fail. If a
read fails (a file system that does not answer, a repository another program is repairing), the table keeps
the rows of the last read instead of emptying: an empty list would say the repository has nothing, which the view
cannot know. The footer then starts with `Showing the last known state`, followed by why it could not be read. A
level that was never read shows nothing and says why. Press `ctrl+r` once the repository is readable again.

## Fetching and fast-forwarding

`F` fetches and fast-forwards like `F` in the Workspaces list, with the same code, but it asks more before it starts (see
below). It fetches the remote of the current branch's upstream, then moves the branch to the upstream's commit **only if
that is a fast-forward**. It never makes a merge commit, never
rebases and never stashes, and it never runs `git pull`: `pull.rebase`, `pull.ff` and the settings of the branch
(`branch.<name>.rebase`, `branch.<name>.mergeOptions`) have no say. There is no confirmation: it cannot lose work.

While it runs the footer says `Fetching origin...`; when it ends it says `Fast-forwarded main: 3 commits` or
`Fetched origin: already up to date`, and the graph, the branches and the `⇡n ⇣m` counts are read again. `esc` stops it.

`F` is greyed, and **nothing is fetched**, when (the footer says the reason when you press it):

| Situation | Footer |
|---|---|
| the working tree has changes (staged, unstaged or untracked), even when nothing is behind | `Working tree has local changes: a.go, b/c.go and 3 more` (a few names, then how many more; the Changes level lists them all) |
| the branch has commits the upstream lacks and the upstream has commits the branch lacks | `main has diverged from origin/main: nothing was changed` |

When the divergence only shows once the fetch has run, `F` says
`main has diverged from origin/main: the branch was not moved`: the branch and the working tree are untouched, but the remote branches were updated. The first refusal is decided from
the remote branches the view shows, which are as old as the last fetch: after a force-push upstream a branch can look
diverged and stay refused until something fetches. `F` in the Workspaces list fetches first; a fetch-only action will come
later.

`F` is also greyed, and says why, with no upstream (or one that is gone), on a detached HEAD, in a bare repository, when the
upstream is a local branch (`The upstream cannot be fetched: it is a local branch`), when the name of its remote is not a
valid reference name (`The upstream cannot be fetched: its remote name is not valid`), when its remote could not be read
(`The upstream cannot be fetched: its remote could not be read`), when the upstream is not tracked under its remote's own name
(`The upstream cannot be fetched: it is not tracked under its remote's own name`) and where the view's changes are not available. A network, authentication or time-limit failure is named (`Cannot reach origin: could not connect`) and
the branch has not moved; the [checks below](#before-the-view-changes-anything) apply too.

**It writes its branches only under `refs/remotes/<remote>/`, moves no tag and deletes no reference**, here and in Workspaces:
whatever `remote.<name>.fetch` says, another local branch and a local tag keep their values; a tag the remote moved keeps the
value it has in your repository; and the remote-tracking branch of a branch the remote deleted stays, even when your git
configuration asks to prune. Tags that are new on the remote and point into what was fetched are created, as `git fetch`
brings them, and none that exists is moved (a remote you do not trust can still create a tag named like one of your
branches, which `git rev-parse <name>` then prefers; the fast-forward of `F` is not affected). Two remotes whose names
nest (`X/Y` and `X`) can write the same remote branch, whose value then changes at each fetch: that is git's own
default, and only remote branches are lost. The fetch brings every branch of the remote, whatever the repository's own fetch lines list. A repository
configured to fetch every tag (`remote.<name>.tagOpt = --tags`) whose remote moved a tag makes git refuse the fetch
(`would clobber existing tag`): `F` fails, the local branch is not fast-forwarded and the tag keeps its value, but the remote
branches were updated, as `git fetch` does in a terminal. The footer for that case is the generic network sentence; a
sentence of its own will come.

`esc` stops `F` until the fast-forward starts. Once it has started it finishes, so the working tree is never half
updated, and the footer says `Done before the cancellation arrived`; a fast-forward that has to download many Git LFS
files can run past the one minute a local change may take, and then fails.

No hook of the repository, no file system monitor and no program its configuration names runs; your own credential helper
and ssh agent are used. For a remote of your forge over https, `F` also sends DevDesk's forge token, exactly as `F` in
Workspaces does, so a private repository on the forge fetches without a login prompt. The token is only considered for a remote whose stored URL is http or https: an ssh or git:// remote on the forge's host
never touches the secret store, and neither does a host that is not the forge's. A global `insteadOf` that turns an ssh
remote into https no longer gets the token, and it is held back when the repository's own configuration rewrites the
remote or redirects the connection. In that case the fetch still runs, without the token, and the footer starts with
`Fetched without the forge token (check logs) —` before the usual sentence. If a fetch that was held back then fails,
only the log says the token was not sent. **The token never follows a redirect:** when it is sent and the forge answers
the fetch with a redirect (a remote URL without `.git`, a renamed or moved project, `http://` sent to `https://`), the
fetch fails and the footer says `The forge redirected origin: set its final URL` (reason `forge-redirected`, Error).
Run `git remote set-url origin <final URL>` with the address the forge redirects to, then press `F` again. A
`followRedirects` setting of your own git configuration for that address holds the token back instead (the footer then
starts with `Fetched without the forge token (check logs) —`). Not run: Windows and macOS (where the view's changes are greyed), a remote that asks for a login
over https or ssh, git 2.32 beyond the minimum version.

## Pushing

`Z` pushes the current branch to its upstream and **nothing else**. It asks first: a confirmation says
`Push 3 commits to origin/main?`, shows the subject of the last commit and says `Only main is sent: never forced, no tag.`
`Cancel` has the focus, `←` `→` choose and `enter` answers, so pressing `Z` and then `enter` sends nothing. While it runs the footer says
`Pushing to origin...`; when it ends it says `Pushed 3 commits to origin/main` (or `origin/main was already up to date`), and the graph,
the branches and the `⇡n ⇣m` counts are read again.

What is sent is one reference: the branch, to the reference its upstream names on the remote
(`git push --porcelain origin refs/heads/main:refs/heads/main`). **It is never forced, never deletes a reference and never sends another
branch or a tag**, whatever your configuration says: `remote.<name>.push`, `remote.<name>.mirror`, `push.default`,
`push.followTags`, `push.recurseSubmodules`, `push.gpgSign` and a push option have no say, and no hook of the repository (`pre-push`,
`reference-transaction`) and no program it names runs. If the remote has commits the branch lacks, its server refuses the push and
the footer says `origin/main has commits main lacks: nothing was pushed — press F first`. The server decides: the counts the view shows
come from the last fetch.

**Your `pre-push` hook does not run.** A hook is a program the repository names, and DevDesk starts none of them. When the repository has a
`pre-push` hook (or a `reference-transaction` hook) the confirmation says it, one line each, before anything is sent:
`This repository's pre-push hook does not run from DevDesk`. If your tests run before a push, run them in a terminal. DevDesk looks for the
hook by its name in the folder git takes its hooks from (`core.hooksPath`, else the `hooks` folder of the repository) and never opens it:
a file with no execute bit, a folder and a `.sample` file are not hooks. A `core.hooksPath` that is a network path, or that lies outside the
repository, its git folder and your home, is not looked at, and no hook is then said. It reads this when the view opens, so a hook you add in a terminal is
said after `ctrl+r`.

`Z` is greyed, and **nothing is sent**, when (the footer says the reason when you press it):

| Situation | Footer |
|---|---|
| no upstream | `No upstream for main: creating one is not supported yet` |
| the upstream was deleted | `origin/main no longer exists: creating it is not supported yet` |
| the branch has diverged from its upstream | `main has diverged from origin/main: nothing was pushed — merge or rebase it in a terminal` |
| nothing to send | `Nothing to push: main has no commit origin/main lacks` |
| a plain `git push` would use another remote | `main pushes to fork, not to origin: push it in a terminal` |
| the upstream is a local branch, is not tracked under its remote's own name, or has a remote or a branch name that is not valid | `The upstream cannot be pushed to: ...` |
| a detached HEAD, a bare repository, a platform where changes are not available | the reasons `F` has |

Right before git runs, the view reads the branch, the remote's address and its settings once more. A remote that is **a folder on this machine** (a
path or a `file://` address) is refused (`The upstream cannot be pushed to: its remote is a folder on this machine`): git would start the receiving
repository's own program here, with its hooks, and nothing DevDesk sets reaches them (checked: a `post-receive` hook of a local remote runs under the
settings of a push). Push to such a remote in a terminal. A mirror, a remote that is not configured and an address that is not http, https, ssh or git are
refused the same way, and so is a remote with **more than one address** (`The upstream cannot be pushed to: its remote has several addresses`): git pushes to every one of them, and one of them could be a folder. **A repository that routes files to Git LFS is refused**
(`Push is refused in a Git LFS repository: DevDesk does not run the pre-push hook that uploads LFS objects`): DevDesk runs no hook, so it
cannot upload the objects a pointer stands for, and the remote would receive pointers it cannot resolve. A repository of more than 250 000 tracked paths, too large to be examined, is refused too, with a sentence that does not say it uses LFS (`Push is refused: too many files to check whether this repository uses Git LFS`).
A repository that has the hook `git lfs install` writes but no file routed to LFS is pushed like any other, with the hook not run and said so.

`Z` is greyed with the LFS sentence (at the Error level, like the refusal) once DevDesk has read that the repository uses LFS. It never reads
that when the view opens: the first press of `Z` does, once (the footer says `Checking whether this repository uses Git LFS...`, and `esc`
stops it), then says the refusal, or opens the confirmation when the repository does not use LFS. From then on the key is greyed.
`ctrl+r` forgets what was read, and a push is refused the same whenever the repository turns out to use LFS.

A network, authentication or time-limit failure is named and says whether anything was sent, for instance
`Nothing was pushed — Cannot reach origin: could not connect`, or `It may have reached the remote (F checks) — Push timed out after 300 s`. `esc` stops the push and
says `Cancelled — it may have reached the remote: press F to check`: F fetches, and the counts then tell. When the server refuses the update (a hook, a
protected branch) the footer says `The remote refused the push, nothing was pushed: the server said: <its words>`; the words are the server's, shown as
text and cut. Your own credential helper and ssh agent are used.

Not run: Windows and macOS (the key is greyed), a remote that asks for a login over https or ssh, and git 2.32 beyond the minimum version. The lines
git prints for a rejection were read on git 2.47.3 only; a git that words them otherwise gives the generic failure sentence.

## Switching a branch

`enter` on a **local branch** of the Branches level switches to it, and never loses work doing it. DevDesk runs one
command, `git switch` with the branch name taken literally: a branch called `README` or `src` is a branch and never restores the
file of that name, and a name that starts with a dash is a name. It never discards, merges or stashes your changes, and no
option that forces exists. A branch that only exists on a remote is not switched to by guessing: `enter` on it tracks it (next section),
and an ignored file the other branch tracks is never replaced (below).

- **A clean working tree** switches at once. The footer says `Switching to feat...`, then `Switched to feat`, and the graph, the status and the
  branches are read again.
- **With changes** (staged, not staged or not tracked), DevDesk first compares the files you changed with the files the two branches differ
  on (`Checking what differs from feat...`; `esc` ends it). If one of your files is among them the switch is refused, with nothing changed and git not started:
  `Local changes would be overwritten by switching to feat: a.go, b/c.go and 3 more`. Commit or stash them in a terminal first. The check is stricter than git: a staged file
  equal on both branches is refused too. When the changes cannot all be compared (a status or a list of differences too large) the
  footer says `Too many files to check before switching to feat: switch in a terminal`; when git could not open a folder of the
  working tree, it says `Git could not read some folders: switch to feat in a terminal`.
- **Changes that go along** are named in a confirmation: `Your local changes go with you: a.go, scratch.txt`, `None of them differs between the two branches.`
  `Cancel` has the focus, `←` `→` choose and `enter` answers.
- **A detached HEAD** asks only when commits would be left on no branch, even with a clean tree (after reading what the branch writes, like a tree with changes). DevDesk counts the commits of the commit HEAD is on that no branch, tag, remote branch or stash carries, and says so:
  `2 commits are on no branch and will be left behind: 1a2b3c4d fix the thing` (`1 commit is on no branch ...` for one, `More than 1000 commits are on no branch ...` past a thousand),
  then `To keep them, cancel and press N: it creates a branch at 1a2b3c4d.` When every commit is carried and the work tree is clean, the switch starts with no question.
  When DevDesk could not tell, the question says `HEAD is detached at 1a2b3c4d: DevDesk could not tell whether commits would be left on no branch.` and asks all the same.
  With changes in the work tree, the lines about your changes come first. DevDesk reads this again right before the switch: if a reference was deleted or a commit made since the question, the switch is
  refused with `Repository changed since it was displayed — refreshed, try again`, and nothing happens.
  - A branch, a tag, a remote branch and a stash count as keeping a commit. Notes, the other references git keeps for itself, and the detached HEAD of another work tree do not, so the count can be higher than
    the truth and never lower.
  - The view has no way to find these commits again through the reflog, and `N` creates a branch from here: cancel the question, press `N` on the Branches level (it starts at the commit HEAD is on) and switch afterwards.
  - This question appears only where writes are available: Linux and WSL2 for now. Git 2.32, Windows and macOS were not run for this path.

`enter` is greyed, and says why when you press it: `Already on main` for the current branch; `feat is checked out at ~/work/feat` for a branch
another work tree has; `This branch name cannot be switched to from DevDesk — use a terminal` for `HEAD` or `-`;
`A merge is in progress: finish or abort it in a terminal` (also a rebase, a cherry-pick, a revert or an `am` session; `A cherry-pick or revert` when only the sequencer is left);
`Resolve the conflicts before switching: a.go` while the index holds conflicts; `Partial clone: switching may need files that are never downloaded from here — switch in a terminal`
(a clone that left objects on its remote could fail in the middle of the checkout, with files half written); and `Git writes are available on Linux and WSL2 only for now`.
A switch is also refused, with nothing changed, when the other branch **replaces a submodule whose folder holds files** with a file, a link, a directory or nothing (`Switching to feat would delete the files of a submodule: libs/sub — switch in a terminal`): git does not look inside a submodule when it compares, and the switch would delete the folder and what is in it. The check is conservative: a clean submodule that has files is refused too, and one that stays a submodule, or was never initialized, is not (telling a clean submodule from one with work in it would take a status inside a second repository, with its own nested submodules and ignored files, and DevDesk opens no file of a submodule). A submodule that stays on the old commit after a switch shows as a modified pointer in the Changes level (`submodule: pointer modified`) with nothing lost; `submodule.recurse=true` in your configuration changes nothing, since DevDesk never updates a submodule, and the footer says `Submodules are not updated by DevDesk`.

- **An ignored file the other branch tracks** is looked for before git is asked, for a clean tree as for one with changes: if your working tree holds an ignored file (`.env`, a build folder) at a path the other branch has and the current commit has not, the switch is refused with the file untouched: `Ignored files would be overwritten by switching to feat: .env, build/out.js and 3 more`. Git itself is told to refuse too, so a file DevDesk could not see is still never replaced. Past the cap on what DevDesk lists the footer says `Too many files to check before switching to feat: switch in a terminal`.
- **Git LFS and other filters** are judged on what the files the switch writes would go through. DevDesk reads the attributes as git reads them when it writes a file (the working tree's, which holds the rules the branch does not change and a `.gitattributes` nobody tracks; the index's, which holds a staged one you emptied on disk) and, with git 2.40 or later, the attributes of the target commit (the rules the branch changes). Files sent to the `lfs` filter with no `git-lfs` on the machine are refused (`Git LFS is not installed: some files would not be restored correctly`); with `git-lfs` the switch goes ahead and the footer starts with `This action may download LFS files from the network`, and the confirmation of a switch that has changes to carry says it too. A branch that only changes `.gitattributes` and writes no file the rules send to a filter is not refused. A file sent to another filter program that your configuration declares (`filter=crypt`) is refused (`Switching to feat would run a filter program of this machine on its files: switch in a terminal`), and so is a branch that changes or removes the Git LFS server settings (`.lfsconfig`) while sending files to LFS (`Switching to feat changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal`). A branch that changes attribute files while your working tree holds a `.gitattributes` that no commit and no index tracks (ignored or not) is refused whatever they say (`Switching to feat changes attribute files while one of this repository's is tracked nowhere: switch in a terminal`): git mixes the new index's attribute files with that one, and a macro defined in one and used by the other can send a file through a filter program that neither says alone. **On a git older than 2.40** (Ubuntu 22.04 and Debian 12 have one) the attributes of the target commit cannot be read: the working tree's still decide, and a branch that changes or removes a `.gitattributes` or an `.lfsconfig` is refused wherever a filter program is declared, as the first version of the switch did.
- **A lock or a change under the key** (an `index.lock`, a file that appeared since the view read the repository) is the check before every change: nothing is modified and the footer says it.

A branch deleted or moved since the list was read says `Branch not found` or `Repository changed since it was displayed — refreshed, try again`.

No hook of the repository runs (`post-checkout` included, which Git LFS uses to make lockable files read-only), nor a filter or a program the repository names;
your own Git LFS filter does, so a repository that routes files to LFS is checked as for `F`. You cannot stop the switch once git has started it:
`esc` says `Switching can't be interrupted once started`. The five-minute limit still applies: past it DevDesk ends git, which is a failure like the others. If git fails in the middle (a full disk, a smudge that fails, five minutes without
an answer) the footer says `Switch did not complete: HEAD is on main — check logs`: HEAD and the index are the ones before, some files of the other branch may be written, and your changes are untouched; look
at the Changes level and finish in a terminal. What git said is in the log.

Git can also finish a switch with exit code 0 after saying it could not write a file (a file another program holds open, a path too long for the system): DevDesk takes that for a failure.
The footer message says the cause (`Cannot update <file>`), and the state the switch left stays on a line of its own above it, `Switch did not complete: HEAD is on feat, 2 files not updated`
(or `..., no file was changed` when HEAD did not move). That line does not expire: it stays on every level while it is true, `ctrl+r` counts again, and it goes once the files are written or HEAD
leaves the branch. When the files cannot be counted the footer keeps the sentence without a count.

Git can say `Switched to branch 'feat'` and still not have written a file. DevDesk does not take that at its word: when git reported an error for a file of the switch, the switch
is a failure, whatever git's exit code and whatever the status says, and the footer says which file (`a file` when the name holds `: `, so that a name cannot pose as a reason). When git's error names no file DevDesk can confirm, the footer says `Switch did not complete: HEAD is on feat — check logs`, with no count:

| Footer | When |
|---|---|
| `Cannot update <file>` | git could not write the file, and nothing says why (git's words are in the log) |
| `Cannot update <file>: its path is too long for this system` | the name or the path is longer than the system holds (on Windows the file may be a folder on the way to it) |
| `Cannot update <file>: it is in use by another process` | Windows only, and only when DevDesk asked the system and it answered that another program holds the file; git's own text never says that |

Under it, the line `Switch did not complete: HEAD is on feat, 2 files not updated` says where the switch left you: `HEAD` is on the branch and that many of its files are not in the work tree.
`..., no file was changed` means HEAD did not move. The count is never a guess: when DevDesk cannot count (a very large change, a status it cannot read) the line has no number.
It is not a message that goes away on its own. It stays on every level while it is true, and it goes when the files are written (close the program that holds them and switch again, or fix them
in a terminal) or when HEAD leaves the branch. It is lost when you leave the git view; `ctrl+r` in the view counts again. Your own changes are untouched.

The switch is a write, so on Windows and macOS the key is greyed and none of this appears there. The Windows part has been run only by the CI runner, never looked at on a Windows machine by a person.

Not run: git 2.32 for the switch itself (the executor's rules are), a Git LFS repository with a private server (a smudge that needs credentials fails inside the checkout), Windows and macOS (the key is greyed there).

## Tracking a remote branch

`enter` on a **remote branch** of the Branches level makes the local branch that tracks it, then switches to it. `origin/feat` becomes the local branch `feat`
(the name without the remote's prefix, and any slash after it kept: `origin/feat/x` is `feat/x`), made at the commit the row shows, with its upstream set to that very remote branch.
DevDesk runs three commands, each read again right before it runs: it makes the branch, sets its upstream, then switches to it with the checks and the confirmation of
[switching a branch](#switching-a-branch). Nothing is fetched first, so the row is as old as the last fetch, and nothing is forced.

- **The remote is never guessed.** The row names a remote, but git derives it from the fetch refspecs of every remote, so DevDesk reads them when you press `enter`
  and again right before it writes, and goes on only when exactly one remote can be meant, under its own name. Otherwise nothing is made:
  `origin/feat cannot be tracked: several remotes fetch into it`, `origin/feat cannot be tracked: no remote fetches into it` or
  `origin/feat cannot be tracked: its remote excludes some branches from its fetch`. The same words say when the remotes could not be read in full, or when the remote fetches the branch under another name.
- **A clean working tree on a branch** starts at once: `Tracking origin/feat...`, then `Created feat tracking origin/feat and switched to it`.
- **With changes in the working tree, or from a detached HEAD**, the question of a switch is asked first, with the title `Track origin/feat and switch to it?` (the message names the local branch it makes) and the button `Track and switch`:
  your changes that go along are named, and the commits a detached HEAD would leave on no branch are said. `Cancel` has the focus, `←` `→` choose and `enter` answers.
  A changed file that the two branches differ on refuses it, with nothing made, as for a switch.
- **A local branch of that name that already exists is refused**: `Local branch feat already exists`. DevDesk does not switch to it for you, and does not reset it:
  it is the row just above, where `enter` switches.
- `enter` is greyed on `origin/HEAD`, which only points at another remote branch (`origin/HEAD cannot be tracked: it only points at another remote branch`), and under the reasons that grey a switch
  (a merge, a rebase, conflicts, a partial clone, a platform where writes are not available).

A step that fails leaves a state the footer names. Nothing is made when a check fails. If the branch was made and its upstream could not be set, or reads back as something else than the row,
`Created feat — its upstream is not origin/feat — not switched: check logs`: the branch exists at the commit of the row, HEAD and your files are as they were, and git's words are in the log.
If the switch is refused or fails after that, the branch is kept with its upstream and the footer says `Created feat — not switched: ...` with the reason of the switch.
Once git has started the tracking cannot be stopped: `esc` says `Switching can't be interrupted once started`. Your own `branch.autoSetupRebase` setting still applies to the new branch.
No program of the repository runs: hooks and file system monitors are off.

## Creating a branch

`N` makes a branch, at the Graph and Branches levels. On the Graph level it starts at the selected commit (at the commit whose files are listed, while they are),
on the Branches level at the commit HEAD is on. Opening the form starts no git command. A repository with no commit has nothing to start at, and `N` is greyed with its reason, as it is with
no commit selected and where writes are not available.

- **The form** is the confirmation: nothing comes after `Create`. The field has the focus first, `enter` or `↓` move to the buttons and start nothing, `←` `→` choose between `Create`,
  `Create and switch` and `Cancel` on the buttons (in the field they move the cursor), `enter` answers and `esc` closes the form from anywhere with nothing made. No letter answers a button.
  A second `esc` leaves the view as before.
- **The name** is judged as you type, and the field is underlined with the sentence in the footer: `Enter a branch name` (after a `Create` that was refused for it),
  `Branch names cannot start with -` (a name is never given to git as an option), `Branch feat already exists`, `Branch a/b cannot be created: branch a is in the way`
  (git stores a branch as a file, so `a/b` and `a` cannot both exist, nor two names that differ by case alone), and the other rules of a reference name, each with its own sentence (a name that is a whole 40 or 64 digit commit hash is refused too: git would read it as the commit).
  What the view lets through is then asked of git itself, one question at a time for the last value typed: `Checking the name...` until it answers, and `Git does not accept this name` when it refuses.
  `Create` waits for the answer about the text in the field; if the check cannot be made nothing is created.
- **Create** runs one command, `git branch --no-track` with the full hash the form froze, never forced and with no upstream whatever the configuration says. The branch is made and nothing else moves:
  HEAD, the index and the work tree stay as they are. The footer says `Created feat at 1a2b3c4d`, and `Created feat at 1a2b3c4d — HEAD is still detached` when HEAD is detached.
  Right before the command DevDesk reads again that the name is accepted, that no branch has it and that the commit is still there; if not, nothing is made and the footer says why.
  The write cannot be stopped once git has started it: `esc` says `Creating a branch can't be interrupted once started`. Only the references are read again afterwards, so the loaded commits and the cursor stay where they were.
- **Create and switch** makes the branch and then switches to it, `Created feat and switched to it`. Every check of a switch comes first, so a switch that would be refused makes no branch, and the button is greyed
  (with the reason when pressed) wherever a switch is: an unfinished merge, rebase, cherry-pick, revert or am, conflicts, a partial clone, a bare repository, an incomplete status.
  With a clean work tree on a branch it starts at once. With changes in the work tree, or from a detached HEAD, when the branch starts at another commit than HEAD, the questions of a switch are asked
  after the same read: a refusal is said in the footer and the form stays open with its text; otherwise `Create feat and switch to it?` lists the changes that go with you and the commits a detached HEAD would leave behind,
  and `Cancel` has the focus. When the branch starts at the commit HEAD is on, nothing can differ and nothing is asked: the form says `Your local changes stay as they are.` when the work tree has changes.
  If git refuses the switch after the branch was made (another program changed the repository in between), the branch stays and the footer says both: `Created feat — not switched: <why>`.
  A switch that fails some other way after the branch was made (a lock, a switch cut short) says the same first, `Created feat — not switched: <why>`, and the state it leaves is shown as for any switch.
- **A paste** into the name field drops the blanks at its edges (a copied name often ends with a line break); typed blanks are yours and are refused as spaces.
- **A name that was refused** (taken meanwhile, refused by a check of the switch) comes back in the form the next time you press `N`, until a creation succeeds.
- **Git LFS.** Creating a branch alone writes no file, so Git LFS does not matter to it. `Create and switch` is checked like a switch: where the repository sends files to Git LFS, Git LFS is set up and `git-lfs` is missing, nothing is made, and with `git-lfs` the footer says the switch may download files.
- **No program of the repository runs**: the command is the executor's `WriteLocal` profile, hooks and file system monitors are off, and the hooks `reference-transaction` and `post-checkout` do not run from DevDesk.

## Deleting a branch

`D` on a local branch of the Branches level deletes it when it is merged. It is the safe delete, never forced: nothing here deletes a remote branch or a tag, and no key forces a deletion.
The commits of a deleted branch stay in the repository for a while, but only `N` at the commit the footer names makes the branch again.

`D` is greyed on a remote branch and on a tag. On a local branch it is greyed, and says why in the footer when you press it, in these cases:

- on the current branch: `Cannot delete the current branch`;
- on a branch another work tree has checked out: `feat is checked out at <path>`;
- on a name DevDesk cannot give git literally (`HEAD`, `@{-1}`, a name git would expand): `This branch name cannot be deleted from DevDesk — use a terminal`;
- on a detached HEAD, during a merge, rebase, cherry-pick, revert or am, and where writes are not available.

Otherwise pressing it starts one read, with `Checking feat...` in the footer (`esc` ends it), of what the branch holds that HEAD does not and how far it is from its upstream. If the branch is not safe to delete, the footer says so and nothing is asked:

- `feat has 3 commits not merged into main` (`more than 1000 commits` for a long branch): those commits are in no branch you keep here, so git would refuse too. A branch merged into its upstream but not into HEAD is refused as well, though git would delete it;
- `feat has 2 commits not pushed to origin/feat`: the branch is merged into HEAD, but its commits are not on its upstream.

If it is safe, a confirmation opens, `Delete feat (was 1a2b3c4d)?`, with `Cancel` focused: `enter` answers, `esc` cancels, no letter answers. It also says what git cannot say:
`feat has not been pushed` (no upstream, or an upstream that is a local branch) or `The upstream of feat no longer exists`.

`Delete` runs one command, `git branch --delete`, and git has the last word. It refuses a branch it does not find merged
(`feat was not deleted: it is not fully merged`: the repository is untouched, and git's advice to force the deletion is not repeated). When something else went wrong, the footer says `feat was not deleted — check logs`.
The branch goes with its configuration and its reflog; the remote-tracking branch stays.
Before git starts, DevDesk reads again what the confirmation showed: a branch that moved, one that another work tree took meanwhile and a repository that changed are refused, with nothing deleted.

When the deletion works, the footer says `Deleted feat (was 1a2b3c4d) — N creates it back`. The same sentence stays on a line of its own above the message, with no timer, until another change replaces it or `ctrl+r` reads the repository again:
the commit is what `N` needs to make the branch again. If git deletes the branch and warns about it, the sentence is said at the warning level.
A deletion cannot be stopped once git has started: `esc` says `Deleting a branch can't be interrupted once started`. No program of the repository runs: hooks and file system monitors are off.

## Pruning merged branches

`P` on the Branches level deletes, in one go, the local branches that HEAD already holds and that are safe to lose. It is the same safe delete as `D`, once per branch, never forced:
nothing here deletes a remote branch or a tag, and no key forces a deletion. The key is lit on any row of the level, because it acts on the repository and not on a row. It is greyed on the other levels
(`Only the Branches level prunes branches`), on a detached HEAD, on a repository with no commit, during a merge, rebase, cherry-pick, revert or am, and where writes are not available.

Pressing it starts one read of the merged branches, with `Looking for merged branches...` in the footer (`esc` ends it). What it keeps, and says how many:

- a branch that was never pushed (no upstream, or an upstream that is a local branch) or that has commits its upstream does not have: `2 not pushed branches kept`;
- the current branch, a branch another work tree has checked out, and the default branches: `main`, `master`, the branch the HEAD of each remote points at and any branch that tracks one. They are counted together: `3 kept (current, default or checked out elsewhere)`.

A branch whose upstream was deleted on the remote is pruned like any other, and the confirmation counts them: `1 with their upstream gone`.
When at least one remote does not say where its HEAD points (no `<remote>/HEAD` in the branches DevDesk shows), the default branch of that remote cannot be read, so the names that stand for a long-lived branch by convention are kept too: `develop`, `dev`, `trunk` and anything under `release/`, matched on the whole name. The confirmation says it on a line of its own: `second has no HEAD: develop, dev, trunk, release/* kept too`. With every remote giving a HEAD, or with no remote, nothing is added.
When the read of the merged branches was cut, the confirmation says so as a lower bound: `and more merged branches were not read: they are left for another P`, or `and at least 30 more merged branches are left for another P`.
When the default branch of a remote cannot be read, because the list of remote branches was cut, nothing is pruned: `The default branch cannot be read: too many remote branches — prune in a terminal`.

With nothing to delete the footer says `Nothing to prune`, or `Nothing to prune — 2 not pushed branches kept` when merged branches were kept because they are not pushed, and no confirmation opens.
Otherwise a confirmation opens, `Prune 3 merged branches?`, with `Cancel` focused: `enter` answers, `esc` cancels, `←→` chooses and no letter answers. It lists the first twenty names and how many more there are, then what is kept, then:

> Each one is deleted only if it is still merged and has not moved; never forced. Their tips are written to the log.

At most 100 branches go in one `P`, in name order; the confirmation says `and 30 more merged branches are left for another P`. On a small terminal what gives way first are the blank lines, then the lines of facts from the last one, then the names down to one line with the count of the others on it (`b001  b002 +98 more`); the title, a line of names, the sentence that says nothing is forced and where the tips are written (`Never forced. Tips are written to the log.` when the long one does not fit) and the buttons are always on screen.

`Delete` is one change of the repository for the whole lot, and the footer says one bilan, in the same grammar as `P` on the engines' lists: `Deleted 3 branches`, or
`Deleted 2 of 5 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone`, or `3 branches could not be deleted (not merged)`. The reasons are `checked out elsewhere`, `not merged`, `not pushed`, `locked` and `see logs`.
No name and no hash is in it. Each branch is read again right before its own deletion: one that moved is skipped and counted, one that is gone is counted, and the others go on.
A lock on one branch skips that branch; a lock on the repository itself stops the lot, and the bilan is an error that says how many were `not processed`. The list is never computed again: a branch that became prunable after the question is not in it.

The journal keeps, for each branch that was deleted, the full commit it was on: `prune: deleted feat (was <full hash>)`. The branch goes with its configuration and its reflog, so that line is what makes it again (`git branch feat <hash>`). The footer never says a hash, and nothing is kept on its own line.
A prune cannot be stopped once started: `esc` says `Pruning branches can't be interrupted once started` and the lot completes. No program of the repository runs: hooks and file system monitors are off.

## Staging files

`space` on the Changes level moves a file into the index (it will be in the next commit) or out of it. It changes no byte of what the file holds, and the same key undoes it, so it asks nothing for one file.
On a row of the Unstaged or Untracked area it stages the file; on a row of the Staged area it unstages it. The cursor stays where it was, so a series of files is staged with `space` alone.

The first row of the level is `All changes (n)`. `n` counts the files a stage of everything would stage: the unstaged and untracked rows, a folder counted once, the conflicts left out. `space` on it opens a confirmation, `Stage 12 files?`, with `Cancel` focused:
`←→` chooses, `enter` answers, `esc` cancels and no letter answers. It says how many of the files are folders (everything in them that is not ignored is staged) and how many are deletions, then stages exactly those files in one command. The cursor goes to the first Staged row. A filter hides the row.

What the key does on each kind of row:

- **An ignored file is never forced in.** If git refuses one, the footer says `a.log is ignored: DevDesk never forces it in` and nothing is staged.
- **A deleted file** is staged as a deletion (`Staged the deletion of f`).
- **A renamed file** is unstaged under both of its names, so the index goes back as it was before the rename. The work tree keeps the move.
- **An untracked folder** is one row, `dir/`, and is staged as it is: everything in it that is not ignored goes in. A folder that is a repository of its own goes in as one entry, and the footer says so in the warning colour: `Staged inner/ as an embedded repository, not as its files`.
- **A file staged and changed again** is listed twice. Staging its Unstaged row replaces the version that was staged with the one on disk, and unstaging its Staged row drops the version staged in between. There is no question: the file on disk is as it was, but the version staged in between cannot be recovered by ordinary means.
- **On a branch with no commit** a staged file is unstaged by taking it out of the index. The file is kept.

`space` is greyed, with its reason in the footer, when it would do harm or cannot be sure it is complete:

- `Resolve the conflict in an editor first: staging would mark it resolved`: on a conflict row. Unstaging a conflict would also erase its stages.
- `Staging a submodule whose folder is missing would remove it from the index`.
- `Unstaging this file on a branch with no commit would lose the version you staged`: a staged file changed again, on a branch with no commit.
- `Nothing to stage` (information): `All changes (0)`.
- `Not every change is listed: stage them from a terminal`: `All changes` when the status lists fewer files than there are (the list stops at 5000, or git could not open a folder), or when the paths are too many for one command line.

**A repository that declares a clean filter refuses every write.** The check that guards every change (see below) refuses a repository whose own configuration declares a filter, because staging would run its program.
When a file you asked to stage goes through such a filter, the footer says so: `This file has a clean filter defined by the repository: staging would run it` (or `3 files have a clean filter ...`), and nothing is staged, even the files that the filter does not touch.
A filter of your own, in your global configuration (Git LFS, a formatter), runs as it does for `git add`; on a branch with no commit, unstaging a file also runs it.

When git converts line endings (`core.autocrlf`), the footer says so in the warning colour: `Staged f — git will replace LF with CRLF in it`. When `core.safecrlf` refuses the conversion, nothing is staged: `Not staged: core.safecrlf refuses to convert the line endings of f`.
A path the system cannot hold is named: `Cannot stage <file>: its path is too long for this system`. Any other failure says `Staging did not complete — check logs` (or `Unstaging ...`), and git's words are in the log only. A stage never says that LFS files may be downloaded: staging stores the content locally.

No program of the repository runs: hooks (the `post-index-change` hook included) and file system monitors are off. Stopping with `esc` is safe: git removes its own lock, and the index is replaced whole or not at all.

Limits, said plainly:

- The check and the command are not atomic: a change made in the few milliseconds between them is not seen, and git's index lock is what protects the index then. A file edited again with the same status letters is staged as it is when the command runs.
- A repository that declares a filter of its own refuses every stage, even of a file the filter does not route.
- A slow filter of yours can pass the one minute a local change is given. Then nothing is staged.
- Git 2.32, Windows and macOS were not run: the write keys are greyed outside Linux and WSL2.

## Committing

`N` on the Changes level commits what is staged, with a message of one line. Only what is staged goes in: files that are not staged stay as they are, and the field says how many (`2 changes not staged stay as they are`).
Stage the files first (see [Staging files](#staging-files)).

Pressing `N` reads your git identity and the hooks git would run, once, then opens a field. Its title says where the commit goes (`Commit to main · 3 staged files`, `First commit on main` on a branch with no commit, or `Commit on a detached HEAD at 1a2b3c4`), the line under it says who the commit is by (`Author › Ada <ada@example.invalid>`), and you type the message below.
`enter` commits and `esc` closes the field without committing. There are no buttons: the field is the confirmation. What you typed is kept as a draft until you leave the view, so `N` brings it back, also after a commit that did not happen.

The message is one line and is taken as typed. DevDesk adds no prefix and checks no convention.

- A line break or a tab in what you paste becomes a space. Control characters, direction controls and zero-width characters are removed (the zero width joiner stays, emoji need it).
- An empty message is refused: the field is underlined and the footer says `Commit message is empty`.
- A message longer than 1000 characters is refused (`Commit message is too long: 1204 characters, at most 1000`). The field holds 4096 characters: a paste that fills it is refused too (`Commit message is too long: 4096 characters or more, at most 1000`), as the rest of it was not taken. Nothing is cut in silence.
- A subject wider than 72 cells only gets a hint (`Subject is 84 cells: 72 or fewer reads best in git log`). The commit still goes.

**A detached HEAD asks first**, after `enter`, with your message already typed: `Commit on a detached HEAD?`, `You are on a detached HEAD: this commit will belong to no branch`, then `To keep it, create a branch from the Graph level with N afterwards.` `Cancel` has the focus, `←→` chooses, `enter` answers, `esc` cancels and no letter answers.

When the commit is made the footer says `Committed 1a2b3c4 on main` (`Committed 1a2b3c4 on a detached HEAD`, or `Committed 1a2b3c4 — first commit on main` for a first commit). The view stays on the Changes level with the cursor on the first row. If git does not say the hash, the footer reads `Committed on main`.

**The identity comes from the git configuration only**: `user.name` and `user.email`, or `author.*` and `committer.*`, from any file git reads (system, global, the repository's, the files they include). Environment variables such as `GIT_AUTHOR_NAME` or `EMAIL` do not count, and DevDesk never guesses a name from your host name and never writes a configuration.

`N` is greyed, with its reason in the footer when you press it, when it would do harm or cannot be sure:

- `Nothing is staged`.
- `Resolve the conflicts first: a commit needs every file merged`: unmerged files in the index.
- `A merge is in progress: finish or abort it in a terminal`, and the same for a rebase, a cherry-pick, a revert or an am session: git would make a commit you did not ask for (a merge commit with your one line, or a commit that keeps someone else's author).
- `This is a bare repository`.
- `Git identity is not set (user.name, user.email)`: said when you press `N` and the identity is missing. The field does not open and `N` stays greyed with that sentence until the next full read (`ctrl+r`).
- `The repository sets gpg.ssh.program: refusing to run it`: the repository's own configuration names a signing program, which would run with your key (`gpg.program`, `gpg.openpgp.program`, `gpg.x509.program`, `gpg.ssh.program` or `gpg.ssh.defaultKeyCommand`). Said when you press `N`, like the identity. `commit.gpgSign` itself is no refusal: the commit is signed with your own program (see [Signed commits](#signed-commits)).
- `Cannot tell which hooks a commit would run: commit from a terminal`: DevDesk could not establish which hooks git would start (an unreadable hooks folder, a `core.hooksPath` of the repository that leaves the work tree, the git folder and your home, a link out of them). An unknown answer is never read as "no hook". A repository that has hooks is not refused: the field names them (see [Commit hooks](#commit-hooks)).

The check is made again right before git runs: a repository that changed since the field opened, or a lock held by another git process, refuses the commit and says why.
Any other failure says `Commit did not complete — check logs`, and git's words are in the log only. If the message was refused or the commit failed, your text is still in the field.

A commit can be stopped with `esc`, and has no time limit: see [Stopping a commit](#stopping-a-commit).

No program of the repository runs but the hooks git runs for a commit, which the field names first (see [Commit hooks](#commit-hooks)): its editor, pager and file system monitor are never started, no signing program of the repository runs (yours does, when you ask for a signature: see [Signed commits](#signed-commits)), and the message is never an option of the command: it goes to git in a private file that is removed afterwards.
A filter program of your own, in your global configuration (Git LFS, a formatter), can run during a commit when git must re-check the files you staged just before.
A repository that declares a filter of its own is refused by the check that guards every change (see below).

Limits, said plainly:

- The check and the command are not atomic: a hook added in the few milliseconds between them runs unannounced, and a file staged by another process in that window goes in.
- A `post-commit` hook that fails does not undo the commit (git exits 0): DevDesk says it and keeps the commit (see [Commit hooks](#commit-hooks)).
- Git 2.32 beyond its minimum job, git 2.54 or later, Windows and macOS were not run (the limits of signing are in [Signed commits](#signed-commits)). Writes are greyed outside Linux and WSL2.

### Commit hooks

A commit runs the hooks git runs for a commit: `pre-commit`, `prepare-commit-msg`, `commit-msg`, `post-commit`, `reference-transaction` and `post-index-change`, from the folder git would use (`core.hooksPath`, else the `hooks` folder of the repository), and the hooks your configuration declares on git 2.54 or later. Husky, pre-commit, lint-staged and Git LFS repositories commit from DevDesk. **There is no way to skip a hook from DevDesk**: no key passes `--no-verify`, on purpose.

**The field names them before anything runs.** Between the identity and the message it says what will run, and never what a hook contains:

```
This repository's hooks will run: pre-commit, commit-msg
Your configured hooks will run: lint
pre-commit is not executable: git will skip it
```

Hooks are named in the order git starts them, and a long list ends with `and 2 more`. The field is still the confirmation: `enter` commits and there is no second question.

**A hook is a program of the repository, run with your rights, so the list is checked again right before git starts.** DevDesk takes a fingerprint of the hooks when the field opens (for each hook: whether it is there, executable or not, where it really is once links are followed, its size and its dates, which a program cannot put back; plus the value of `core.hooksPath` and the hooks your configuration declares) and compares it again in the last moment, after DevDesk has read the index and the status and just before `git commit` starts. If a hook was added, replaced, made executable or edited since, nothing runs: the footer says `Repository changed since it was displayed — refreshed, try again`, and your message is still in the field. The fingerprint is made without opening a hook, so a hook that is a pipe or a file nobody can read costs nothing. A `core.hooksPath` set in your own git files (system or global) is your choice and is looked at wherever it points (a link in it is followed first, so a link to a network folder is treated as that folder); one set by the repository, outside the work tree, the git folder and your home, is not looked at and refuses the commit (`Cannot tell which hooks a commit would run: commit from a terminal`).

**When a hook fails**, the footer says which one and its exit code, and what became of the commit:

- `pre-commit hook failed (exit 3) — nothing was committed`. Git exits 1 whatever the code of a failing `pre-commit`, `prepare-commit-msg` or `commit-msg`, so the code comes from git's own trace of the hooks it started; that trace is a hint, and a hook can write to it. Whether the commit exists is read from HEAD (it advanced, and its parent is the commit HEAD was on), never from the trace.
- `pre-commit hook was stopped by signal 15 — nothing was committed`, said only when git itself says the hook died of that signal. `pre-commit hook could not be started — nothing was committed` is a hook whose interpreter is missing.
- `A commit hook failed — nothing was committed`: git failed and the trace names no hook.
- `Hook needs interaction: commit from a terminal — nothing was committed`: the hook tried to open the terminal, which it does not have (see [Stopping a commit](#stopping-a-commit)).
- A `post-commit` that fails leaves the commit made, and git exits 0: `Committed 1a2b3c4 on main — post-commit hook failed (exit 5)`, in the colour of a warning. `Committed 1a2b3c4 on main — post-commit hook was stopped` is the same after you pressed `esc`.
- `HEAD moved during the commit — check logs` is HEAD somewhere the commit does not explain.

**What the hooks did to your files** is said on lines of their own at the bottom, one each, which stay until the next change or the next `N`:

- `The hook changed the staged files — check them before committing again`: a hook ran `git add` or `git reset` and the commit was not made. **Git does not give the index back, and neither does DevDesk**: it never restores anything, so what the hook staged on purpose is not lost. Look at the Changes level before you commit again.
- `The hook modified 3 files in the working tree`: a formatter or a fixer rewrote, created or deleted files. Counted from the status and the dates of the paths before and after, whatever the outcome; it is not said when either reading was cut.
- `The hooks added 2 files to the commit` (Info): the commit holds files that were not staged when it began, because a hook staged them, exactly as in a terminal.
- `Git skipped pre-commit: it is not executable` (Info): a hook file with no execute bit is ignored by git; the field already said so.

**What a hook printed** is shown in the viewer and nowhere else (not in the footer, not in the log, not in a file). It opens by itself when a hook failed, including a failing `post-commit`, if the git view is on screen, and `esc` there brings you back to the Changes level as you left it. Otherwise, after a commit whose hooks printed something, the footer says `V shows the hook output` until the next change, and **`V`** shows it at any time. `V` is greyed with `No hook output yet` until a commit of this view ran hooks that printed something, and on the other levels. Escape sequences, bells, direction controls and carriage returns are made harmless before the text is shown. Past 64 KiB the first 32 KiB and the last 32 KiB are kept, with `… truncated` between them, so the end of a linter's report is not lost.

**A hook does not see exactly what it sees in a terminal.** DevDesk starts git so that:

- git speaks English (`LC_ALL=C`), because its messages are read;
- the network protocols are cut (`GIT_ALLOW_PROTOCOL=none`), so a hook that runs `git fetch` or `git clone` fails (the `pre-commit` framework clones its hook repositories on its first run, so it is expected to fail until it has been run once in a terminal; this was not run);
- the credential helper of the repository is emptied, no editor, pager, askpass or prompt is available (the signing program is yours, and has no terminal either: see [Signed commits](#signed-commits));
- no terminal and no input are attached: a hook that asks a question or opens `/dev/tty` fails (with its shell's words), and it sees an empty standard input;
- a hook that lists the staged files with a pattern such as `"*.go"` sees them, as in a terminal: DevDesk does not turn pathspecs literal for a commit;
- the variables that make a hook framework skip its hooks are removed (`HUSKY`, `HUSKY_SKIP_HOOKS`, `SKIP`, `LEFTHOOK`, `LEFTHOOK_EXCLUDE`, `SKIP_SIMPLE_GIT_HOOKS` and `OVERCOMMIT_DISABLE`): if you export `HUSKY=0`, the husky hooks still run from DevDesk, and they are announced in the field.

**Limits, said plainly.** The codes of the hooks come from git's own trace of them, which is a hint: a hook can write to it, and if it grows past 64 MiB or cannot be opened safely (a hook deleted or replaced it) the footer says `Hook results may be incomplete`. A hook that leaves a daemon holding git's output open does not stop DevDesk from reading the result of the commit. The fingerprint does not cover what a hook reads or starts itself: the script husky sources behind its hook file, `.pre-commit-config.yaml`, `node_modules`, a script that a configured hook calls. The check is not atomic: a few milliseconds separate it from the hook starting. A commit with hooks has no time limit: it is stopped by `esc`, and nothing else stops it. Git 2.54 or later (hooks in the configuration), Windows, macOS, WSL2 on `/mnt/c` and the real husky, `pre-commit` and lint-staged were not run; on a `/mnt/c` mount without `metadata` every file looks executable.

### Stopping a commit

**A commit has no time limit and `esc` stops it.** A hook is your own program (a test suite, a linter), so DevDesk does not decide how long it may take. While a commit runs, the footer says what it is doing and for how long, and that `esc` stops it:

```
Running commit hooks — 12s · esc stops them
Committing — 2s · esc stops it
```

After one minute the line turns to a warning (`Commit hooks still running — 1m04s · esc stops them`, or `Commit still running — 1m04s · esc stops it` when no hook was announced). **It is only a warning: nothing is stopped for you.**

`esc` ends git and the hooks with every process they started: they are asked to stop, and killed if they have not stopped after 2 seconds. The footer says `Stopping the commit — 2s` at once (no `Cancelling...` message first) until they are gone. Changing context, configuration or forge, or opening the git view on another repository, stops the commit the same way. **What the commit became is read from HEAD, never from the stop**:

- `Commit stopped — nothing was committed` (Info): HEAD did not move.
- `Committed 1a2b3c4 on main — post-commit hook was stopped` (Warn): the commit already existed when the stop arrived (git makes it before it runs `post-commit`), and stopping a hook does not undo it. The same line reads `Committed 1a2b3c4 on main — a hook was stopped` when another hook was running, and `Committed 1a2b3c4 on main — the stop came after it was made` when none was.

**A stop rolls nothing back.** If a hook staged a file or rewrote files before it was stopped, the footer says so on its own lines (`The hook changed the staged files — check them before committing again`, `The hook modified 3 files in the working tree`), as it does when a hook fails. DevDesk restores nothing.

**A lock is said, never removed.** When git is stopped politely it removes its own locks (measured: none left). If a stop had to kill it, a lock can stay, and the footer says `Lock found: index.lock — writes that need it fail until removed` (`Lock found: refs/heads/main.lock — writes to that reference fail until removed` for a reference; only the first lock found is said). The footer line has no timer. DevDesk never deletes it: check that no git program is running in the repository and remove the file yourself. The next write of the view refuses while it is there.

**A hook that wants a terminal fails.** A hook gets no terminal and no input: git gives it an empty standard input, and DevDesk starts git with no terminal. A hook that opens `/dev/tty` (to ask a question, to run `commitizen`) fails with its shell's words (`cannot open /dev/tty: No such device or address`), and DevDesk recognizes that line and says what to do: `Hook needs interaction: commit from a terminal — nothing was committed`. Some hooks go on after the failed open and the commit is made all the same; the footer then says `Committed 1a2b3c4 on main — a hook needed a terminal`. **The line a hook prints decides only which sentence is said, never whether the commit exists:** that is HEAD's word. A hook that hides the error prints nothing to recognize, and fails like any hook (`pre-commit hook failed (exit 1)`).

**If a hook had already failed when you pressed `esc`**, the footer says that hook, not the stop (`pre-commit hook failed (exit 2) — nothing was committed`); a hook that was stopped by `esc` itself is a stop. HEAD alone says whether the commit was made. The interaction sentence does not name the hook (80 cells are not enough): the title of the output panel does (`Hook output — hook needs a terminal`). A hook that copes with the missing terminal using `|| true` and lets the commit succeed still gets the warning `Committed 1a2b3c4 on main — a hook needed a terminal`.

**Limits, said plainly.** The lock probe says only the first lock it finds, from a fixed list (the index, `HEAD`, `packed-refs`, `shallow`, `config`, the reference written, reftable). The reads after a stop cannot be cancelled (up to 30 s each, and the repository stays busy meanwhile). A hook can print the terminal line on purpose, which can hide the name of a hook that failed. Quitting DevDesk (`q`, `ctrl+c`) does not stop git: the commit and its hooks go on in their own session and may complete it. The `:jobs` view and the MCP server still refuse to stop a git write, and their sentence (`cannot be stopped once it has started`) is wrong for a commit: stop it with `esc` in the git view. A hook that starts a process outside its group (`setsid`, a daemon) is not stopped, and can keep the stop waiting for about 2 seconds. A hook that needs more than 2 seconds to clean up after itself (restoring a stash) is killed in the middle; DevDesk says what it can see in the index and the files, not a stash entry. Windows, macOS and git 2.32 or 2.54 and later were not run (writes are greyed outside Linux and WSL2).

### Signed commits

**A commit is signed when your own git configuration says so**, with your own programs. If `commit.gpgSign` is on, in any file git reads, the commit is signed with the key and the program you configured (`gpg`, or an SSH key with `gpg.format=ssh`, `gpg.ssh.program` included). DevDesk never turns a signature on or off, and nothing in the view skips one. The field tells you before you press `enter`:

```
Signed with your GPG key — your key agent must be unlocked
Signed with your SSH key — your key agent must be unlocked
```

**Unlock your key agent first.** DevDesk starts git with no terminal and no one to ask: a key that needs a passphrase cannot be unlocked from the field. If the key is already unlocked (a gpg agent that has the passphrase cached, an `ssh-agent` that holds the key) the commit is made and signed. If it is not, git fails within a second or two, nothing is committed, and the footer says why:

- `Signing needs a passphrase: unlock your key agent, or commit from a terminal` (a GPG key).
- `SSH signing needs a passphrase: unlock your key agent, or commit from a terminal` (an SSH key).
- `Signing failed: no secret key — nothing was committed`. The reason is one of `no secret key`, `key file cannot be read`, `signing program not found` or `signing failed` (anything else, such as a certificate that is not trusted). Git's own words, which can hold a key ID, an e-mail or the path of a key, are in the log only, cleaned up first (made printable, URLs masked, cut).

HEAD and the index are as they were, and your message is still in the field. **`pre-commit`, `prepare-commit-msg` and `commit-msg` have already run** when git asks for the signature, so what they did to your files is said as usual (see [Commit hooks](#commit-hooks)) and pressing `enter` again runs them again. Unlock the agent (`ssh-add`, or a `gpg` command in a terminal), then commit.

**A signing program that the repository names is never run.** If the repository's own configuration (`.git/config`, a work tree configuration, a file they include) sets `gpg.program`, `gpg.openpgp.program`, `gpg.x509.program`, `gpg.ssh.program` or `gpg.ssh.defaultKeyCommand`, `N` is greyed when you press it and says `The repository sets gpg.ssh.program: refusing to run it` (the key it names). Such a program would run with your key. Your own programs, set in your global or system configuration, are the ones used, and the repository can only ask for a signature to be made (`commit.gpgSign=true`), never choose the program that makes it.

**Same rules as any commit.** There is no time limit and `esc` stops the commit and the signing program (see [Stopping a commit](#stopping-a-commit)); the line turns to a warning after a minute, as for hooks, and a passphrase window that waits counts as time. A commit never reads a signature from text: HEAD says whether the commit was made.

**Limits, said plainly.**

- **A graphical pinentry can open a window.** DevDesk keeps `DISPLAY` for git, so on a desktop whose gpg agent uses a graphical pinentry a window may open and the commit waits for it; filling it in lets the commit be made. This was not run (the test machine has no display). `esc` stops git, but a pinentry that does not watch its connection to the agent can stay open until its own timeout: the text-mode `pinentry-curses` closed at once, a program that only sleeps stayed for minutes, and a graphical one was not measured.
- The sentences are those of GnuPG 2.4.7 and OpenSSH 10.0 on Linux. Older versions word their errors differently, and then the footer says `Commit did not complete — check logs` or `Signing failed: signing failed — nothing was committed`. A signer that signs nothing and prints an unmeasured text stays `Commit did not complete — check logs`.
- An x509 signature (`gpg.format=x509`) uses the same agent. An untrusted certificate is measured and said as `Signing failed: signing failed — nothing was committed`; a certificate whose key has a passphrase was not run.
- `pinentry-mac`, gpg4win and an agent relayed from Windows to WSL2, and git 2.32, were not run. Writes are greyed on macOS and Windows.
- The repository chooses which of your keys signs (`gpg.format`, `user.signingKey`); an SSH key path that is a named pipe makes the signer wait until you press `esc`.
- Your own program is run as you configured it: a signing helper such as `op-ssh-sign` may open a prompt or a window of its own, which DevDesk does not control.
- A line that a hook prints can look like a signing failure; it changes the sentence only, never whether the commit exists.

## Stashing

`N` on the Stash level puts your work in progress away as one stash entry: the staged files, the unstaged changes and the **untracked files**. Ignored files are never taken, and nothing stays in the index: afterwards the work tree is clean.
The key works on any row of the level, and on an empty level.

`N` opens a confirmation first, `Stash 12 files, including 3 untracked?` (`Stash 1 file, including 0 untracked?` for one), then `Ignored files are not included.` and the list of the files:

- A marker says where each file is: `+` staged, `~` changed and not staged, `?` untracked. A file that is staged and changed again is one file, counted once.
- The list shows 20 files at most, fewer on a short terminal, and ends with `+5 more` for the others. `↑↓` and `pgup` `pgdn` scroll it.
- `No` is focused. `esc` closes it and nothing happens.

The list is fixed when the confirmation opens. `Yes` reads the status again first, and stashes only when it is the same list. If a file appeared, went away or changed area meanwhile, nothing is stashed, the footer says `Repository changed since it was displayed — refreshed, try again`, and the view reads again.
If the tree became clean in the meantime, the footer says `Nothing to stash`.

The entry is made by `git stash push --include-untracked`. Its message is `devdesk`, the date and time in UTC, and the branch: `On main: devdesk 2026-12-21 09:41 main` in `git stash list` (the seven digits of the commit on a detached HEAD). When it is done the footer says `Stashed 12 files — 1a2b3c4`, with the first seven digits of the SHA of the entry, and the view reads everything again: the Changes level is empty and the Stash level has the new entry.
Once git has started the stash cannot be stopped: `esc` says so, and the stash goes on.

**DevDesk remembers the entries it made.** It checks that the entry git made is the one it asked for (its SHA is not the one the stack held before, and its message is ours), then writes the full SHA, the branch and the folder of the work tree to a small file in its data folder (`data/git-stash/` under the configuration folder, one file per repository, private to you).
DevDesk acts on the entries it made and on no other, found by that SHA and never by their position in the list, which moves when another program stashes. `enter` applies one and drops it (see [Applying a stash entry](#applying-a-stash-entry)), and `D` drops one (see [Dropping a stash entry](#dropping-a-stash-entry)).

A linked work tree and its main work tree share one stack of stashes. DevDesk keeps one memory for both, and each entry carries the branch and the work tree it was made from, since git does not put the folder in the message.

`N` is greyed, with its reason in the footer when you press it:

- `Nothing to stash`: the Changes level lists no staged, unstaged or untracked file. Ignored files do not count.
- `This repository has no commit yet` and `This is a bare repository`.
- `Git writes are available on Linux and WSL2 only for now`.
- The refusals every change meets: another git process holds the repository (`Another git process is running in this repository (index.lock)`), or the repository changed since it was displayed (see below).

When something goes wrong the footer says what is true:

- `Stashed, but the entry is not recorded as DevDesk's` (warning colour): the stash was made and holds every file, including the untracked ones, but DevDesk could not prove the entry is the one it made. Another program pushed its own entry at the same moment, the entry could not be read back, or the memory could not be written. Nothing is lost: the entry is in `git stash list`. DevDesk treats it as another program's, so it never drops or applies it.
- `Stash did not complete — your files are unchanged`: git failed and DevDesk read the work tree and the stack again, and they are as they were.
- `Stash did not complete — check your files and the stash list`: git failed and DevDesk cannot say the files are as they were (an entry may have been made, the files may have gone with it, or the state could not be read). Look at `git status` and `git stash list`. No file is deleted without an entry that holds it.
- `Nothing was stashed — the work tree has no changes`: git found nothing to save.

No program of the repository runs: hooks, file system monitors and filter programs of the repository are off, as for every change. A repository that declares a filter of its own refuses every write.

Limits, said plainly:

- Two DevDesk windows stashing in the same repository at the same moment can lose the memory of one entry. That entry is then another's for DevDesk: safe, and still in `git stash list`.
- The file of memory is plain JSON that holds object names, branch names and folder paths, no secret. On Windows nothing writes it today, since the write keys are greyed there.
- Git 2.32 beyond its minimum job, Windows and macOS were not run (a stash of a locked file or of a path over 260 characters on Windows is not verified): the write keys are greyed outside Linux and WSL2.

## Applying a stash entry

`enter` on the Stash level applies one entry that DevDesk made, then removes it from the stack. The entry is removed only when it applied without error.

You need a working tree with no local change: no staged, unstaged or untracked file. Ignored files do not count.

1. Put the cursor on the entry and press `enter`.
2. Check the confirmation, `Apply and drop stash entry 1a2b3c4?`. It shows the message, the date, the branch, the folder of the work tree it was made from and the full SHA. It tells you when the entry will be applied in another work tree or on another branch.
3. `Cancel` is focused. Choose `Apply` to go on.

The footer then says `Applied and dropped stash entry 1a2b3c4` and keeps `Dropped stash entry <SHA>`. `git stash store <SHA>` puts the entry back, as long as git has not yet cleaned the commit up.

Staged changes come back **unstaged**; new files that were staged stay staged. Once git has started, `esc` cannot stop it.

No hook of the repository runs, and a repository that declares its own merge driver or filter is refused. A merge driver or filter from your own configuration (Git LFS, for example) does run.

When `enter` does not do what you expect:

- `Working tree has local changes: commit or stash them first` (`enter` is greyed): commit them, or stash them with `N`.
- `Ignored files are in the way of this entry: .env — move them first`: the entry would write where an ignored file is. This includes `<file>~Updated upstream` and `<file>~Stashed changes` next to a file the entry changes: git writes those copies when one side turned the file into a symbolic link and the other changed it. Nothing was run. Move the file and try again.
- `Stash applied with conflicts: <files>; the entry was kept`: resolve the conflicts yourself. The changes that applied without conflict are left staged. The entry is still in the stack; `D` drops it when you no longer need it.
- `Stash was not applied — your files are unchanged; the entry was kept`: git failed and your files are as they were.
- `Stash did not apply completely — check your files; the entry was kept`: look at `git status` before you go on.
- `Stash applied, but its entry was not dropped — check the stash list`: your files have the changes. Run `git stash list`; do not apply the entry a second time.
- `Stash applied, but another stash entry was dropped (<SHA>) — the entry was kept`: another program changed the stack while git ran. Put the other entry back with `git stash store <SHA>`.
- `Stash applied; its entry had already left the stash list` (warning colour): nothing to do.
- `Stash applied. Dropped stash entry <SHA> — DevDesk's record was not updated` (warning colour): nothing to do.

A file the entry turns into a folder, or a folder into a file, applies, as long as the folder holds nothing else. Files stay where the entry and your branch put them: git's guess that a new file follows a renamed folder is turned off.

Limits: conflicts are not predicted, and DevDesk has no tool to resolve them. It was verified with git 2.47. Like the other writes, it is greyed outside Linux and WSL2.

## Dropping a stash entry

`D` on the Stash level drops one entry that DevDesk made. The `Branch` column shows the branch those entries were made on (empty for a detached HEAD); it stays empty for the others.

1. Put the cursor on the entry and press `D`.
2. Check the confirmation, `Drop stash entry 1a2b3c4?`. It shows the message, the date, the branch, the folder of the work tree it was made from and the full SHA, and says `This entry cannot be restored by normal means.`
3. `Cancel` is focused. Choose `Drop` to go on.

DevDesk finds the entry again by its SHA right before git runs, so a stash pushed meanwhile does not change which one goes. Once git has started the drop cannot be stopped: `esc` says so.

When it is done the footer keeps `Dropped stash entry <SHA>`. Copy the SHA if you may want the entry back. This puts it back in the stack, as long as git has not yet cleaned the commit up:

```bash
git stash store <SHA>
```

The log also records the full SHA of a successful drop, at INFO level.

**Entries DevDesk did not make are read-only.** `D` and `enter` are greyed on them with `Not created by DevDesk`. This covers entries made with `git stash` or another program, and an entry that appears twice in the list.

When `D` does not do what you expect:

- `DevDesk's stash record cannot be read — check logs`: DevDesk cannot tell which entries are its own, so every entry is read-only.
- `That stash entry no longer exists`: it was dropped or popped elsewhere. Nothing was run.
- `Repository changed since it was displayed — refreshed, try again`: something moved since you looked. Check the list and try again.
- `Another stash entry was dropped (<SHA>) — the stash list changed during the drop`: another program or work tree changed the stack at the very moment git ran, and git dropped a different entry. Put it back with `git stash store <SHA>`; the footer keeps that SHA. This window is very short, but DevDesk cannot close it.
- `Drop did not complete — check the stash list`: run `git stash list`.
- `Check the stash list for <SHA>`: the drop failed or git's answer could not be read, and DevDesk did not find the entry in the list it read again. It may or may not be gone. The footer keeps the SHA.
- `Dropped stash entry <SHA> — DevDesk's record was not updated` (warning colour): the entry is gone. Nothing to do.

The drop was verified with git 2.47; with the minimum version, 2.32, it is only checked by a weekly job. Like the other writes, it is greyed outside Linux and WSL2.

## Before the view changes anything

`space` (staging), `F`, `Z`, a switch, `N`, `D`, `P` and `enter` on a stash entry change a repository so far. The checks every change goes through are in place, and say these
sentences:

- `Repository changed since it was displayed — refreshed, try again`: right before a change the view reads the
  repository again (where HEAD is, the branch, the changed files, the repository's own configuration) and compares it
  with what it showed. If anything differs, nothing is run and the view reads again. The comparison is not atomic: a change
  made in the few milliseconds between that read and git taking its own locks is not seen, and git's own lock is what
  protects the index then. A file that was already modified and is edited again has the same status as before and is
  not seen as a change (staging it again with other content is).
- `Another git process is running in this repository (index.lock)`: a lock file exists (`index.lock`, `HEAD.lock`, the lock of a
  reference the change moves, `packed-refs.lock`, `shallow.lock`, `config.lock`), so an editor, a terminal or a crashed
  git holds the repository. The text says which lock, by its place under the git directory. Nothing is run and nothing is
  removed: if no git process is running, delete the file yourself. The same sentence is said when git meets a lock a
  moment after the check.
- `An operation is already running on this repository`: another change of the view, a sync, a scan or a delete of Workspaces
  holds the repository, whichever context started it. `F` in Workspaces is greyed with the same sentence while the view
  changes the repository, and a sync, a scan or a delete asked for by another way (an agent through MCP, for example) on
  a repository the view is changing is refused with it too. Reading (the graph, a diff, `ctrl+r`) stays possible.
- `Git LFS is not installed: 3 file(s) would not be restored correctly`: the repository routes files to Git LFS
  (a `filter=lfs` attribute on tracked paths) and your configuration declares the `lfs` filter, but no `git-lfs`
  program is on the `PATH`. A switch, `F` or a staging would write pointer files or fail half way, so nothing is run
  and the working tree is untouched. Install Git LFS, or remove its filter from your configuration, and try again.
  When the repository holds more than 250 000 tracked paths only that many are examined, the count is not known, and
  the sentence says `some files` instead of a number. A repository that has the attribute and no declared filter is
  handled by git like any other. When `git-lfs` is installed the action runs and its footer starts with
  `This action may download LFS files from the network`; the download is bounded by the command's own limit (one
  minute for a local change). When both this and the submodule sentence apply, only the first is said.
  Two limits: the sentence above for the other actions is judged on the paths the repository has now (a switch is
  judged on the branch it goes to, "Switching a branch"); and DevDesk looks for `git-lfs` once, when it starts (and
  again when the location of a tool in the configuration changes), so **restart DevDesk after installing Git LFS**.
- Stopping a change: `esc` in the view. `:jobs` lists it as a run of type `git-write` and cannot stop it. After `esc`
  (or after the view was left) `:jobs` reads the run `stopping`, then `cancelled`, even when the change was made before
  the cancellation reached it: the footer of the view then says `Done before the cancellation arrived`.

## What is checked, and what is not

The view starts git through DevDesk's one executor, with the settings that stop a
repository from running a program of its own while it is read: no hook, no filter, no
file system monitor, no external diff, no pager, no signing program (a commit alone signs, with your own program), and no index lock.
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
