# What `git branch --delete` says, measured (Linux)

Measurement note of 2026-12-08, for GG-29 (DEVDESK-931): the deletion of a local branch by `D` in the git view. No DevDesk behavior changes with this note: it only
records what git printed, so that no sentence of the view is built on a guessed text. Same convention as `docs/measurements/2026-12-08-switch-cut-short.md`:
**Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 |
| How it was run | through the executor, `gitexec.Run` with `WriteLocal` and `branch --delete --end-of-options <name>`, the command the view starts (the executor adds the isolation of its profile), `LC_ALL=C`, on repositories of the harness `internal/testutil/gitrepo` (`WithRemotes`: `main` tracks `origin/main`); the one row that cannot be spelled through the executor (`@{-1}`) was run raw, as the proof of why it is refused |
| Frozen in | `internal/ui/gitgraph/gitview/measured_delete_test.go` (the table), replayed on the git of the machine by `TestMeasuredDeleteTextsReplayOnThisGit`, which fails when a git words a line otherwise |
| Procedure | for each row, build the repository of the scenario, run the command, read the exit code, standard output and standard error as Go strings, and replace the abbreviation git prints by `<short>` and the folders of the machine by `<path>` |
| Not measured | macOS and Windows, any git other than 2.47.3, a reftable repository, a localized git (the executor sets `LC_ALL=C`) |

The texts below are Go strings, as the table holds them; `<short>` is the abbreviation git printed (it depends on the repository) and `<path>` a folder of the machine.

## Measured: the texts, one row per case

Each row gives the exit code and what git wrote on standard output and standard error.

### success

a branch that HEAD holds (`git branch --delete feat`).

```
exit code: 0
stdout:    "Deleted branch feat (was <short>).\n"
stderr:    ""
```

### not-fully-merged

a branch with a commit HEAD does not hold (case C when the view accepted it).

```
exit code: 1
stdout:    ""
stderr:    "error: the branch 'un' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D un'\nhint: Disable this message with \"git config advice.forceDeleteBranch false\"\n"
```

### used-by-a-worktree

a branch another work tree has checked out.

```
exit code: 1
stdout:    ""
stderr:    "error: cannot delete branch 'g' used by worktree at '<path>'\n"
```

### the-current-branch

the branch of the work tree the command runs in (the same sentence: it is used by a work tree).

```
exit code: 1
stdout:    ""
stderr:    "error: cannot delete branch 'main' used by worktree at '<path>'\n"
```

### not-found

a name no local branch has.

```
exit code: 1
stdout:    ""
stderr:    "error: branch 'nope' not found\n"
```

### merged-to-the-upstream-not-to-head

case B: the upstream holds the commits and HEAD does not: git deletes it and warns.

```
exit code: 0
stdout:    "Deleted branch b (was <short>).\n"
stderr:    "warning: deleting branch 'b' that has been merged to\n         'refs/remotes/origin/b', but not yet merged to HEAD\n"
```

### merged-to-head-not-to-the-upstream

case A: HEAD holds the commits and the upstream does not: git refuses.

```
exit code: 1
stdout:    ""
stderr:    "warning: not deleting branch 'a' that is not yet merged to\n         'refs/remotes/origin/a', even though it is merged to HEAD\nerror: the branch 'a' is not fully merged\nhint: If you are sure you want to delete it, run 'git branch -D a'\nhint: Disable this message with \"git config advice.forceDeleteBranch false\"\n"
```

### previous-branch

`@{-1}` given raw: git EXPANDS it into the previous branch and deletes that one (the reason the executor refuses it).

```
exit code: 0
stdout:    "Deleted branch prev (was <short>).\n"
stderr:    ""
```

### lock

the reference is locked by another process.

```
exit code: 1
stdout:    ""
stderr:    "error: could not delete reference refs/heads/lk: cannot lock ref 'refs/heads/lk': Unable to create '<path>/refs/heads/lk.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
```

## The three cases of the story

- **A**, a branch merged into HEAD and ahead of its upstream (`merged-to-head-not-to-the-upstream`): git **refuses**, with `error: the branch 'a' is not fully merged`, after a `warning:` that says the upstream does not hold the commits. The view refuses first (`a has 2 commits not pushed to origin/a`), so git is not asked.
- **B**, a branch merged into its upstream and not into HEAD (`merged-to-the-upstream-not-to-head`): git **deletes it, exit 0**, and warns on standard error (`warning: deleting branch 'b' that has been merged to ...`). Derived: the commits are then in no branch the user keeps but a remote-tracking one, so the view refuses first (`b has 1 commit not merged into main`) and never reaches git; if it did reach it, the success is said at level Warn.
- **C**, a branch git refuses although the view accepted it (a picture out of date, `not-fully-merged`): the text is `error: the branch 'un' is not fully merged`, with advice to force it that the view does not repeat. The branch stays, and so does every byte of the repository.

## Measured: what `--delete` takes away with the branch, and what it takes literally

All run raw with `git branch --delete --end-of-options <name>` (the options of the executor's profile do not change them), in a repository with `core.logAllRefUpdates` on:

- **`@{-1}`**: git expands it into the previous branch and deletes that one (`previous-branch` above). The executor refuses a name of that shape, and the view greys `D` on a name git would not take literally.
- **A branch named `-x`**, with a file called `-x` in the work tree: after `--end-of-options` the name is literal, git printed `Deleted branch -x (was <short>).`, exit 0, and the file was left as it was (`hi`).
- **A branch named like a file** (`README.md`, which is a file of the work tree and no branch): `error: branch 'README.md' not found`, exit 1. A file called like a branch is no path to it.
- **`HEAD` as a name**: `error: branch 'HEAD' not found`, exit 1.
- **The configuration of the branch**: `branch.feat2.description` and `branch.feat2.remote` were set; after the deletion `git config --get-regexp '^branch\.'` printed nothing and exited 1. `-d` removes the `branch.<name>.*` section with the branch.
- **The reflog**: `.git/logs/refs/heads/feat2` and `feat3` were there before and gone after; only `main` was left. The commit the branch was on is the one thing that survives, in `was <short>`, which is why the view says it.
- **The remote-tracking branch** `refs/remotes/origin/feat` is not touched (the scenario of `TestDeleteRunsOneSafeDeleteAndTheBranchGoesWithItsConfigurationAndItsReflog` pushes the branch first and compares it after).

## Derived

- Every refusal git gave left the repository as it was, and exits 1; the one `warning:` that comes with an exit 0 (case B) is the only text the view reads on a success.
- A message that names another branch than the one asked for (`error: the branch 'other' is not fully merged`) is not read as the answer to the deletion: the view says it did not complete, and git's words stay in the log.
