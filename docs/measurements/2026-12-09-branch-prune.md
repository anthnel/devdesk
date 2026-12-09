# What `git branch --delete` meets in a batch, measured (Linux)

Measurement note of 2026-12-09, for GG-29b (DEVDESK-1006): `P` of the Branches level deletes the merged local branches one `git branch --delete` at a time. No DevDesk behavior changes with this note: it records what git printed when a lock is in the way, how long it waited, and what a batch costs, so that the rule that stops a batch is not built on a guessed text. Same convention as `docs/measurements/2026-12-08-branch-delete.md`, which holds the texts of the single deletion (this note adds to it and repeats none of its rows): **Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 |
| How it was run | through the executor, `gitexec.Run` with `WriteLocal` and `branch --delete --end-of-options <name>`, the command the view starts, `LC_ALL=C`, on repositories of the harness `internal/testutil/gitrepo` (`WithRemotes`); a lock is an empty file made with `lockAt` under the git directory; `gitlock.InText` was called on the standard error and the detail of the error, as `lockFailure` and `classifyDelete` do |
| Frozen in | `internal/ui/gitgraph/gitview/measured_delete_test.go` (rows `lock-own-ref`, `lock-packed-refs-loose-ref`, `lock-packed-refs-packed-ref`), replayed on the git of the machine by `TestMeasuredDeleteTextsReplayOnThisGit` |
| Not measured | macOS and Windows, any git other than 2.47.3, a reftable repository, a locked `refs/heads/` directory, a lock held by a process that is still running (the files here are left by nobody), NFS |

The texts below are Go strings, as the table holds them; `<path>` is the git directory of the machine.

## Measured: the texts

### lock-own-ref

`refs/heads/x.lock` exists and `x` is a loose reference (nothing packed): git cannot lock the reference of the branch.

```
exit code: 1
stdout:    ""
stderr:    "error: could not delete reference refs/heads/x: cannot lock ref 'refs/heads/x': Unable to create '<path>/refs/heads/x.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
duration:  146 ms
```

`gitlock.InText` on that text: `ok = true`, `Rel = "refs/heads/x.lock"`.

### lock-packed-refs-loose-ref

`packed-refs.lock` exists and `x` is a loose reference that was never packed.

```
exit code: 1
stdout:    ""
stderr:    "error: could not delete reference refs/heads/x: Unable to create '<path>/packed-refs.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
duration:  1.06 s
```

`gitlock.InText`: `ok = true`, `Rel = "packed-refs.lock"`.

### lock-packed-refs-packed-ref

`packed-refs.lock` exists after `git pack-refs --all`, so `x` lives in `packed-refs`: the same text, the same `Rel`, 1.1 s.

```
exit code: 1
stdout:    ""
stderr:    "error: could not delete reference refs/heads/x: Unable to create '<path>/packed-refs.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
duration:  1.11 s
```

## Measured: how long git waits

- With `packed-refs.lock` present, git waits **about one second** before it gives up (1.06 s and 1.11 s above): `core.packedRefsTimeout` defaults to 1000 ms. With `core.packedRefsTimeout=0` written in the repository's configuration the same command failed in 4.8 ms with the same text. So the setting of the repository is read, and a repository that sets a long timeout makes a deletion wait longer: the executor's one-minute limit of the `WriteLocal` profile is the only bound.
- With the lock of the reference itself (`refs/heads/x.lock`) git did not wait: 146 ms, which is the cost of the command (3 processes).

## Measured: a lock on `packed-refs` is in the way of every deletion

A deletion takes the lock of `packed-refs` **whether or not the branch is packed**: row `lock-packed-refs-loose-ref` failed for a reference git never packed. So a lock on `packed-refs` stops every deletion of the batch, not the one it is met on, and each of the following deletions would wait the same second before it failed. A lock on `refs/heads/<other>.lock` is in the way of that branch only.

## Measured: the cost of a batch

`gitexec.Run` of `branch --delete` for N branches of a repository of the harness, one after the other, nothing else asked of git (the reads of the view come on top of it):

| N | total | per branch | processes (`Result.Processes`) |
|---|---|---|---|
| 10 | 44.6 ms | 4.5 ms | 30 |
| 100 | 468 ms | 4.7 ms | 300 |

A deletion is 3 processes: the version check, the listing of the configuration (the `WriteLocal` profile reads it for the hooks it turns off) and the command.

## Derived

- The rule that stops a batch: a refusal whose `gitlock.InText` gives `Rel == "refs/heads/<name>.lock"` for the branch being deleted is the lock of that branch (the batch goes on with the next one); any other `Rel`, `packed-refs.lock` first of all, is a lock on the repository (the batch stops and the rest is not processed). A text with no recognizable path (`Held{}` with `ok = true`, when the git directory could not be read) is treated as the repository's.
- A batch of 100 with the reads of the view (4 processes before each deletion, if it re-reads the branch as GG-29 does) is about 700 processes (derived: 100 x (4 + 3)); its time was not measured (the deletions alone took 0.47 s), and a repository on a slow disk is not measured either. The time of 100 deletions is the executor's time and not a wait: git does not sleep unless a lock is held.
