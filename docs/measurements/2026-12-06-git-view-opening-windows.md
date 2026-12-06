# What opening the git view costs on native Windows, measured

Measurement note of 2026-12-06. It reports how long `internal/gitread` takes to read an ordinary work tree the way the git view opens it, on one
native Windows machine, before and after the reductions of the number of commands and processes of an opening. No DevDesk code was touched by this note.
Same convention as `docs/measurements/2026-12-05-cluster-windows-native.md`: **Measured** = read from the output of the tool, as the person who ran it
reported it; **Derived** = computed from measured figures, with the computation shown; **Not measured** = not done, written as such. Nothing is guessed.

The run was taken by one person on their own machine. The figures below are copied from the report of `gitread-timing`; the tool prints durations,
counts and the kind of repository and nothing else, so this note holds no path, no repository name and no name of the machine or of its user.

## Reproduce

From a checkout of DevDesk, in PowerShell or cmd, with the git that is on the `PATH`:

```
go run ./internal/gitread/cmd/gitread-timing -n 5 <repository>
```

`-n 5` runs each read five times and prints the median and the largest duration. The opening is run the same number of times. `-inflight N` changes
the bound of commands at once for that run only: the figures of "Measured: the opening" are the bound of DevDesk (4), and "Measured: the bound" compares 4, 6 and 8. See `docs/architecture/git-graph.md`
("Measuring the opening").

## Conditions

| | |
|---|---|
| Machine | One native Windows machine (not WSL), a normal user account. Windows version and hardware not recorded |
| git | 2.55.0, the same on both runs |
| Repository | An ordinary work tree (not bare, not linked, not a partial clone), the same on both runs |
| Runs | `-n 5`; **Measured** durations are medians of 5, with the largest of the 5 beside them |
| Before | The measure of 2026-12-05 on the same machine and repository: the opening as it was before the table of read forms that skip the listing of the configuration and before the merged commands |
| After | The measure of 2026-12-06, with the four reductions of the opening below |

The reductions between the two runs:

1. the version of git is asked once per binary and shared by the commands that start together;
2. the commands of the state and of HEAD are served first when the slots are contended, and a failure of either cancels the other reads of the generation;
3. a closed table of `Read` forms that cannot start a filter driver reads no listing of the configuration (one process less for each of them);
4. the check of the repository and the facts of its kind are one `rev-parse` (`Inspect`), the commit list is one `log` that does not resolve HEAD first, and the references are one `for-each-ref`.

## Measured: the opening

The opening as the view starts it: the state, HEAD, the commits, the references and the stashes together, then the status from the answer about the state.

| | Before (2026-12-05) | After (2026-12-06) |
|---|---|---|
| Commands | 11 | 8 |
| Processes | 33 | 16 |
| Longest chain | not recorded | 3 commands = 6 processes in a row |
| Most at once | not recorded | 4 (the bound) |
| All answered, median of 5 | 1743.1 ms | **1085.5 ms** |
| All answered, largest of 5 | 1924.3 ms | 1137.1 ms |

Derived: 1743.1 to 1085.5 ms is a gain of 37.7 % (about 38 %) on the median, 657.6 ms; the largest drops by 41 % (1924.3 to 1137.1).
The number of processes halved (33 to 16, a gain of 52 %) while the duration fell by 38 %.

When each read answered, in ms after the start of the opening (after the reductions, one run of the report):

| Stashes | Commits | State | Head | Refs | Status (all) |
|---|---|---|---|---|---|
| 527.8 | 535.1 | 718.1 | 851.6 | 881.5 | 1085.5 |

## Measured: the bound of commands at once

The same opening, same machine, repository, git and `-n 5`, with `-inflight 4` (the bound of DevDesk, the run above), `6` and `8`.

| Bound | Commands | Processes | Longest chain | Most at once | All answered, median | Largest | Sum of the reads alone |
|---|---|---|---|---|---|---|---|
| 4 (production) | 8 | 16 | 3 commands = 6 processes | 4 | 1085.5 ms | 1137.1 | 1291.9 |
| 6 | 8 | 16 | 2 commands = 5 processes | 6 | 1127.1 ms | 1194.6 | 1280.5 |
| 8 | 8 | 16 | 2 commands = 5 processes | 7 | 1044.6 ms | 1055.9 | 1289.6 |

When each read answered, in ms after the start of the opening:

| Bound | Commits | Stashes | Refs | State | Head | Status (all) |
|---|---|---|---|---|---|---|
| 6 | 813.8 | 818.6 | 831.2 | 833.9 | 949.3 | 1126.6 |
| 8 | 777.1 | 772.0 | 775.6 | 772.0 | 772.0 | 1044.6 |

At a bound of 8 the most that ran at once was 7: the opening never asked for an eighth command at the same time, so the bound was not reached.

## Measured: each read alone

After the reductions, at the bound of 4. Median and largest of 5, in ms; the commands and processes are what the executor counted for the read (`Result.Processes`).

| Read | Median | Largest | Commands | Processes |
|---|---|---|---|---|
| state | 221.0 | 230.3 | 2 | 3 |
| head | 262.0 | 264.3 | 2 | 4 |
| commits | 184.0 | 196.7 | 1 | 2 |
| refs | 180.2 | 183.4 | 1 | 2 |
| stashes | 179.8 | 181.9 | 1 | 2 |
| status | 264.9 | 303.8 | 1 | 3 |
| **Sum** | **1291.9** | | 8 | 16 |

## Reading

**The cost of a process.** Derived, from a read that runs alone (its median divided by its processes, which the executor starts one after another):
state 73.7 ms, head 65.5, commits 92.0, refs 90.1, stashes 89.9, status 88.3. They are not equal: the commands differ (a `status` reads the index and the
work tree, a `rev-parse` nothing) and each command carries the executor's own work around its processes. Over the whole set, 1291.9 ms for 16 processes is
**about 81 ms a process**, between 66 and 92 depending on the read. The figure of about 85 ms the documents used before this measure was an estimate
and was close; it is now a measure for the reads of the git view (not for the reads of `ws`, which are other commands, see below).

**The bound does not help.** Derived: the reads alone add up to 1291.9 ms and the opening takes 1085.5 ms at the bound of 4, a ratio of 1.19: letting 4 commands run at once saves about a fifth of
the sequential time. Raising the bound does not change that much: at 6 the opening takes 1127.1 ms, 3.8 % more than at 4, inside the spread of the runs (the largest of each is 1137.1 and 1194.6 ms); at 8 it takes 1044.6 ms,
3.8 % less (about 4 %), the one figure whose largest of 5 (1055.9 ms) is under the median at 4. The bound of 4 stays. With 6 or 8 slots the longest chain is 2 commands = 5 processes instead of 3 = 6, and the five reads that start together answer later than the
first ones did at 4 (770 to 950 ms against 528 to 882) but together, while the status, the last answer, moves by little: a bound that lets more processes start at once does not make each of them faster. The number of processes stays the lever: each one is about 80 ms of work (below), and starting more of them together does
not remove any of it, so they behave as if they were nearly serialized on this machine (derived: 16 processes x 81 ms is 1291 ms, and the opening takes 1045 to 1127 ms whatever the bound). This note does not say why (the launcher of Git for Windows, the
antivirus, the creation of a process by Windows itself are hypotheses, none measured). The first answers at the bound of 4 (stashes at 527.8 ms and commits at 535.1 ms, reads that take about 180 ms alone)
show that a read among others takes about three times as long as alone; this note cannot tell a wait for a slot from the slowing of one process by the others, since neither was timed apart.

**The objective.** The objective of the opening was under 1 s. It is missed: 1085.5 ms is 8.6 % over (about 9 %), 85.5 ms. **The user decided on 2026-12-06 to accept 1.09 s and close the story.**
The objective is not changed by this note and no measure of it is corrected: it was missed, and accepted.

**The `ws` listing figures stay estimates.** `docs/architecture/workspaces.md` quotes a root of 5 repositories at 65 to 75 processes and about 6 s: those were
derived with a fake git that takes 85 ms a process, they were never measured on Windows, and this note does not measure them (it measures the reads of the git view, not
`git.ReadStatus`). The 81 ms a process above says the factor was about right for the git view; it does not turn the `ws` figures into measures.

## Not measured

- A bound above 8, and `-inflight` on a repository other than this one.
- Why a process costs 66 to 92 ms. One hypothesis: Git for Windows starts a launcher (`cmd\git.exe`) that relays to the real program (`mingw64\bin\git.exe`), which would be two process
  creations for each one DevDesk counts. Not measured: the processes DevDesk counts are the ones it starts, not those a launcher starts after them.
- The cost of a cold repository (the first run after a clone, before a `git status` in a terminal has written the index): every figure here is a warm one over five runs.
- Windows and hardware details, the antivirus in the path of process creation, a linked work tree, a bare repository, a partial clone, a repository larger than an ordinary one, git 2.32.
- The same measure on Linux or macOS; the figure of about 26 ms for a Linux opening in `docs/architecture/git-graph.md` is of another machine and another size of repository.

## Remaining ideas

None of these is done, and none is decided; each is a way to remove processes or waits, and the user closed the story without choosing one.

- Read the stashes only when their level opens: 2 processes fewer in an opening, and the Stash level would show a wait the first time it is opened.
- HEAD in one command instead of two: 2 processes fewer.
- Start the `status` without waiting for the answer about the state, on git 2.44 or later (where `GIT_NO_LAZY_FETCH` makes the partial-clone question unnecessary for a read): it
  shortens the longest chain.
- A session per generation that checks the repository once for all its commands: about 9 processes fewer. It changes a guarantee of the executor (each command checks that the folder is the top of the
  repository named, `docs/architecture/git-graph.md`, "Executor", D218), so it needs a decision of its own before any code.
