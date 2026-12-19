# What a commit does when its context ends while a hook runs, and what a hook is told about the terminal (Linux)

Measurement note of 2026-12-19, for GG-33b (DEVDESK-938, step 0): the commit of the git view becomes stoppable by `esc` and a hook that wants a terminal is named. No DevDesk behavior changes with this note: it records what `git commit` and the process control of `internal/gitexec` do, so that the stop, the verdict "made or not made" and the recognition of a hook that wants a terminal are not built on a guessed text or an assumed signal behavior. Same convention as `docs/measurements/2026-12-12-commit-hooks.md` (GG-33a), which it extends and does not repeat: **Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such. The hand measurements of the architect (`.agent-progress/DEVDESK-938-plan.md`, section 0, B1 to B4) were run again here, and the rows the plan listed as "to measure" (B5 to B8) are new.

**No process was signalled by hand.** The only thing that signals is `Run` itself: each case cancels the context of a real `Run` of the `Commit` profile and the executor does what it does for an `esc` (SIGTERM to the group, a grace of 2 s, SIGKILL, `waitDelay` for the output). The test then reads HEAD, the digest of the index, the status, the `*.lock` files and the processes. The only processes a test ends itself are the children a hook of its own repository left behind (the pid its hook wrote), as the older tests of the package do.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user, `/bin/sh` is dash |
| git | 2.47.3 (the Debian package) for every row. 2.32.7 was **not** run for this note |
| How it was run | `gitexec.Run` with `Profile: Commit`, `Sub: "commit"` and a `Message`, on a repository of the harness `internal/testutil/gitrepo` (global and system configuration empty, identity fixed by a `.gitconfig` of the test), one file staged, one hook installed after the file was staged (staging runs `post-index-change`). `LC_ALL=C` is the profile's. The hook of a stop case records the `*.lock` files it can see, writes its own pid and the pid of the `sleep 300` it started in its group, and waits; the test cancels the context when both are written (or 400 ms later for the case that says so) |
| trace2 | what `Run` read of its own trace file (`Result.Hooks`): that file is private to `Run` and removed with it, so the raw lines are those of `docs/measurements/2026-12-12-commit-hooks.md`; here only the (hook, code, ended) triples are known |
| Frozen in | `internal/gitexec/measured_commit_stop_test.go` (the tables and the tests that hold the note and the machine), `measured_commit_stop_replay_test.go` (the replays), `measured_commit_stop_support_test.go` (the harness). `TestMeasuredStopTextsAreInTheMeasurement` fails on a row whose `### <id>` section does not hold its lines, `TestMeasuredStopTextsLeakNothing` on a path or a name of the machine, `TestMeasuredStopRowsReplayOnThisGit` and `TestMeasuredTerminalTextsReplayOnThisGit` run every row on the git of the machine when it is 2.47 (the rows that wait for the real grace, about 8 s in all, are skipped by `-short`) |
| Not measured | git 2.32.7 and every other version, Windows (a commit ends with its job object: there is no polite signal), macOS, WSL2, musl, a real hook of lint-staged, husky, commitizen or the `pre-commit` framework, a hook that needs more than the grace to put its own state back (a stash), a pure SIGKILL of git alone (see "Not measured"), `esc` pressed while DevDesk is being quit, `:jobs` and MCP |

Every stop section has the same block: `hook:` (the hook that blocks, and the state of `reference-transaction` it blocks on), `result:` (the class of the error of `Run`), `exit code:` (`Result.ExitCode`, -1 for a git a signal ended), `command started:`, `trace:` (the hooks `Run` read, `=not ended` for a `child_start` with no `child_exit`), whether HEAD moved, whether the digest of `ls-files --stage -z` changed, whether the list of `status --porcelain=v1 -z` changed (it changes when a hook staged or edited a file, and when the commit was made, since its files leave the list), the `*.lock` files the hook saw and the ones left after `Run` returned, `stop:` (`fast`: a few milliseconds; `slow`: more than a second), whether the hook's shell and its sleeping child were gone, and the standard error as Go quotes it.

## Measured: the stop, hook by hook

Overview (the sections below hold the lines):

| Case | Signals | Run | HEAD moved | Locks left | Index | Stop took |
|---|---|---|---|---|---|---|
| `post-index-change`, `pre-commit`, `prepare-commit-msg`, `commit-msg` | SIGTERM | `context.Canceled`, exit -1 | no | none | unchanged | 10 to 12 ms |
| `reference-transaction` `prepared` (git holds `HEAD.lock` and `refs/heads/main.lock`) | SIGTERM | `context.Canceled`, exit -1 | no | **none** (git removes its locks) | unchanged | 10 ms |
| `reference-transaction` `committed` | SIGTERM | `context.Canceled`, exit -1 | **yes** | none | the commit's files leave the status | 10 ms |
| `post-commit` | SIGTERM | `context.Canceled`, exit -1 | **yes** | none | idem | 10 ms |
| `pre-commit` after the hook staged a file | SIGTERM | `context.Canceled`, exit -1 | no | none | **changed** (nothing is rolled back) | 10 ms |
| a hook that ignores SIGTERM (`trap '' TERM`) | SIGTERM, 2 s, SIGKILL | same | as its row | none | as its row | **2.007 s to 2.011 s** |
| a child of the hook in a session of its own | SIGTERM to the group | same | no | none | unchanged | **2.011 s** (`waitDelay`), and the child **survives** |
| esc 400 ms after git exited (the commit is made, a child holds the output) | none: git is gone | **`context.Canceled`, exit 0**, trace complete | **yes** | none | idem | 1.6 s (the rest of `waitDelay`), the child **survives** |
| `reference-transaction` `prepared`, grace 0 (SIGTERM then SIGKILL at once) | SIGTERM+SIGKILL | `context.Canceled`, exit -1 | no | **`HEAD.lock` and `refs/heads/main.lock`, 25 runs of 25** | unchanged | under 1 ms |
| `reference-transaction` `committed` / `pre-commit`, grace 0 | SIGTERM+SIGKILL | `context.Canceled`, exit -1 | yes / no | none, 25 runs of 25 each | as their rows | under 1 ms |

What a reader of this table needs to keep: **a stop never leaves a lock when git has the 2 s grace** (git runs its own signal handler and removes the lock files in about 10 ms, and it does not wait for the hook); **HEAD alone says whether the commit was made**, since the error of `Run` is `context.Canceled` in every row, the made ones included; **a stop rolls back nothing a hook did** to the index and the work tree.

### post-index-change

`post-index-change` runs first, when the commit writes the index. Nothing is held, nothing changed, the commit is not made.

```
hook: post-index-change
result: canceled
exit code: -1
command started: yes
trace: post-index-change=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook post-index-change running\n"
```

### pre-commit

The group is stopped at once. trace2 has the `child_start` of the hook and **no `child_exit`**: git was killed by the same SIGTERM, so it never wrote the end of the hook. There is no code 143 (see "What differs from the plan").

```
hook: pre-commit
result: canceled
exit code: -1
command started: yes
trace: pre-commit=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook pre-commit running\n"
```

### prepare-commit-msg

Same as `pre-commit`.

```
hook: prepare-commit-msg
result: canceled
exit code: -1
command started: yes
trace: prepare-commit-msg=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook prepare-commit-msg running\n"
```

### commit-msg

Same as `pre-commit`.

```
hook: commit-msg
result: canceled
exit code: -1
command started: yes
trace: commit-msg=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook commit-msg running\n"
```

### reference-transaction-prepared

git holds `HEAD.lock` and `refs/heads/main.lock` while the hook runs. SIGTERM makes git remove them before it dies: nothing is left, HEAD is where it was.

```
hook: reference-transaction (state prepared)
result: canceled
exit code: -1
command started: yes
trace: reference-transaction=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: ./HEAD.lock, ./refs/heads/main.lock
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook reference-transaction running\n"
```

### reference-transaction-committed

The branch has moved: the commit is made. The first call of the hook (`prepared`) ended with code 0, the second (`committed`) never ended. Nothing is locked.

```
hook: reference-transaction (state committed)
result: canceled
exit code: -1
command started: yes
trace: reference-transaction=0, reference-transaction=not ended
head moved: yes
index changed: no
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook reference-transaction running\n"
```

### post-commit

The commit is made; stopping `post-commit` does not undo it. HEAD moved and the staged file left the status.

```
hook: post-commit
result: canceled
exit code: -1
command started: yes
trace: post-commit=not ended
head moved: yes
index changed: no
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook post-commit running\n"
```

### pre-commit-stages-a-file

The hook ran `echo c > c; git add -- c; echo changed > b` and then blocked. The stop rolls nothing back: the index differs (`c` is staged), the status differs (`b` is modified), HEAD is where it was. This is the "index changed, and the view must say so" case.

```
hook: pre-commit
result: canceled
exit code: -1
command started: yes
trace: pre-commit=not ended
head moved: no
index changed: yes
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook pre-commit running\n"
```

### pre-commit-ignores-sigterm

The hook runs `trap '' TERM` before it blocks; its child inherits the ignored signal. git dies of SIGTERM at once but the hook and its child stay: `terminateGroup` waits `termGrace` (2 s), sends SIGKILL, and Run returns after 2.007 s to 2.011 s.

```
hook: pre-commit
result: canceled
exit code: -1
command started: yes
trace: pre-commit=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: slow
hook shell gone: yes
hook child gone: yes
standard error: "hook pre-commit running\n"
```

### reference-transaction-committed-ignores-sigterm

As above, after the branch moved: the commit is made, the stop took the grace (2.008 s).

```
hook: reference-transaction (state committed)
result: canceled
exit code: -1
command started: yes
trace: reference-transaction=0, reference-transaction=not ended
head moved: yes
index changed: no
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: slow
hook shell gone: yes
hook child gone: yes
standard error: "hook reference-transaction running\n"
```

### pre-commit-child-leaves-the-group

The hook starts `setsid sleep 300 &` besides its ordinary child. The group is stopped at once (shell and ordinary child gone) but the child in its own session **survives** and keeps the standard error open, so Run returns only after `waitDelay` (2 s, 2.011 s measured). The test ends that child itself with the pid its hook wrote.

```
hook: pre-commit
result: canceled
exit code: -1
command started: yes
trace: pre-commit=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: slow
hook shell gone: yes
hook child gone: yes
child outside the group survives: yes
standard error: "hook pre-commit running\n"
```

### post-commit-esc-after-git-exited

The hook starts `sleep 300 &` on the output and exits 0 at once: git finishes, the commit is made, the summary line is on its standard output. The context is cancelled 400 ms later, while Run waits for the output the sleeping child holds. **Run returns `context.Canceled`, with `Result.ExitCode` 0, `CommandStarted` true, the complete trace (`post-commit=0`) and the commit made**: the error of Run cannot tell a commit that was stopped from one that was made. HEAD must decide. Nothing signals the child (git has exited; the group is not followed): it survives, which the test ends. Run returned 1.6 s after the cancellation (the rest of `waitDelay`).

```
hook: post-commit
result: canceled
exit code: 0
command started: yes
trace: post-commit=0
head moved: yes
index changed: no
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: slow
hook shell gone: yes
hook child gone: no
standard error: "hook post-commit running\n"
standard output ends with: "] the commit esc stops\n 1 file changed, 1 insertion(+)\n create mode 100644 commit-staged.txt\n"
```

### reference-transaction-prepared-term-and-kill-at-once

`termGrace` set to 0: the SIGKILL follows the SIGTERM at once, so git has no time to run its handler. **The two reference locks are left behind** (25 runs out of 25), HEAD did not move. This is the closest the executor lets us get to a SIGKILL of git alone (see "Not measured").

```
hook: reference-transaction (state prepared)
result: canceled
exit code: -1
command started: yes
trace: reference-transaction=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: ./HEAD.lock, ./refs/heads/main.lock
locks left after the stop: ./HEAD.lock, ./refs/heads/main.lock
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook reference-transaction running\n"
```

### reference-transaction-committed-term-and-kill-at-once

Same, in the committed state: no lock is held, nothing is left (25 runs out of 25), the commit is made.

```
hook: reference-transaction (state committed)
result: canceled
exit code: -1
command started: yes
trace: reference-transaction=0, reference-transaction=not ended
head moved: yes
index changed: no
status changed: yes
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook reference-transaction running\n"
```

### pre-commit-term-and-kill-at-once

Same, in `pre-commit`: no lock is held, nothing is left (25 runs out of 25).

```
hook: pre-commit
result: canceled
exit code: -1
command started: yes
trace: pre-commit=not ended
head moved: no
index changed: no
status changed: no
locks when the hook blocked: (none)
locks left after the stop: (none)
stop: fast
hook shell gone: yes
hook child gone: yes
standard error: "hook pre-commit running\n"
```

## Measured: what a hook that asks for the terminal is told

The hook is `prepare-commit-msg`, run by `Run` (a session of its own: no controlling terminal). The replay writes the shebang with the path of the interpreter on the machine (`{bin}` in the lines below) and skips a row whose interpreter is missing, with the reason. The recognition rule the plan proposes (§0) is checked here on every line the rows hold: **a whole line of standard error that holds the token `/dev/tty` and the phrase of ENXIO, `no such device or address`, case aside.** It holds for every text measured, `cannot create` included, and for nothing else the note holds; it decides a sentence, never whether a commit was made (the bash rows commit with the line on standard error). `LC_ALL=C` is forced by the profile, so the phrase is glibc's; musl was not measured.

### dash-opens-the-terminal

dash (`/bin/sh` here). A failed redirection of the special builtin `exec` ends the shell with status 2; git exits 1 and the commit is not made.

```
hook: #!/bin/sh / exec </dev/tty
result: exit 1
commit made: no
hook code in the trace: 2
standard error: ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address"
```

### dash-writes-the-terminal

Writing, not opening: dash says `cannot create`, not `cannot open`. The rule of the plan (token and phrase on a whole line) reads both.

```
hook: #!/bin/sh / echo hi >/dev/tty
result: exit 1
commit made: no
hook code in the trace: 2
standard error: ".git/hooks/prepare-commit-msg: 2: cannot create /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: 2: cannot create /dev/tty: No such device or address"
```

### dash-opens-the-terminal-or-true

`|| true` does not save a dash hook: the redirection error of a special builtin exits the shell.

```
hook: #!/bin/sh / exec </dev/tty || true
result: exit 1
commit made: no
hook code in the trace: 2
standard error: ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address"
```

### bash-opens-the-terminal

bash (`{bin}` stands for its path on the machine). bash goes on after the failed redirection, so the hook ends with the status of its last command, 1: git exits 1, the commit is not made. **The plan's §0 said "exit 0, commit made" for this script; that holds only when a command follows (next row).**

```
hook: #!{bin} / exec </dev/tty
result: exit 1
commit made: no
hook code in the trace: 1
standard error: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address"
```

### bash-goes-on

bash goes on after the failed `exec`: the next command runs, the hook exits 0, **the commit is made** with the error line on standard error.

```
hook: #!{bin} / exec </dev/tty ; echo continued >&2
result: nil
commit made: yes
hook code in the trace: 0
standard error: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\ncontinued\n"
line read by the rule: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address"
```

### bash-commitizen-style

The pattern of husky v4 and commitizen: the `||` lets the hook exit 0, the commit is made, and the line is on standard error all the same.

```
hook: #!{bin} / exec </dev/tty && cz || true
result: nil
commit made: yes
hook code in the trace: 0
standard error: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: line 2: /dev/tty: No such device or address"
```

### zsh-opens-the-terminal

zsh writes the phrase in lower case: the rule must ignore the case.

```
hook: #!{bin} / exec </dev/tty
result: exit 1
commit made: no
hook code in the trace: 1
standard error: ".git/hooks/prepare-commit-msg:2: no such device or address: /dev/tty\n"
line read by the rule: ".git/hooks/prepare-commit-msg:2: no such device or address: /dev/tty"
```

### busybox-opens-the-terminal

busybox `sh` (glibc here: the musl text is not measured).

```
hook: #!{bin} sh / exec </dev/tty
result: exit 1
commit made: no
hook code in the trace: 1
standard error: ".git/hooks/prepare-commit-msg: line 2: can't open /dev/tty: No such device or address\n"
line read by the rule: ".git/hooks/prepare-commit-msg: line 2: can't open /dev/tty: No such device or address"
```

### python-opens-the-terminal

python 3.14. The standard error is a traceback that names the path of the hook (so it is not quoted whole in the table); its last line carries the rule.

```
hook: #!/usr/bin/env python3 / open('/dev/tty')
result: exit 1
commit made: no
hook code in the trace: 1
line read by the rule: "OSError: [Errno 6] No such device or address: '/dev/tty'"
```

### node-opens-the-terminal

node 24. A stack trace that names the path of the hook; the error line carries the rule, and the object printed after the stack repeats `code: 'ENXIO'`, `path: '/dev/tty'`.

```
hook: #!/usr/bin/env node / require('fs').openSync('/dev/tty','r')
result: exit 1
commit made: no
hook code in the trace: 1
line read by the rule: "Error: ENXIO: no such device or address, open '/dev/tty'"
```

### dash-reads-standard-input

The hook reads its standard input: end of file at once (`read` returns 1), nothing blocks, the commit is made.

```
hook: #!/bin/sh / read x ; echo "read rc=$?" >&2
result: nil
commit made: yes
hook code in the trace: 0
standard error: "read rc=1\n"
```

## Measured: the standard input of a hook

### standard-input-of-a-hook-is-dev-null

Raw `git commit --quiet --cleanup=whitespace --file=<message>` with `pre-commit` = `cat > stdin.out`, git's own standard input being a pipe that carries `data given to git`: `stdin.out` has **0 bytes**. git gives `/dev/null` to the hooks of a commit itself (`no_stdin`), so a hook that reads its input sees the end of the file whatever DevDesk does; `Run` gives git no input at all, so the question does not even arise. The row `dash-reads-standard-input` above is the same fact through `Run`: `read x` returns 1 at once. Replayed by `TestMeasuredHookStandardInputIsDevNullWhateverGitIsGiven`. The architect's hand measure "even in a terminal" was not run again (it needs a terminal for git's own input; the code path is the same `no_stdin`).

## Measured: the terminal of DevDesk, under a pseudo-terminal

### the-terminal-of-devdesk-under-a-pty

Not a table row: the test binary is started with a pseudo-terminal as its controlling terminal (`Setsid` + `Setctty`, the supervisor of `internal/gitexec/commit_terminal_linux_test.go`, `TestAHookCannotReachTheTerminalOfDevDeskThroughACommit`) and runs a commit whose `pre-commit` tries the terminal three ways (open it, `stty raw -echo </dev/tty`, write `LEAK-ON-THE-SCREEN` and a title sequence on it). Run again for this note; what it said, as Go quotes it:

```
control (git started in the supervisor's own session, no process control):
  said:   "... tty: opened termios: changed"
  screen: "LEAK-ON-THE-SCREEN\x1b]0;pwn\a"
through Run (Setsid, no controlling terminal):
  said:   "tty: cannot be opened\n.git/hooks/pre-commit: 3: cannot open /dev/tty: No such device or address\n.git/hooks/pre-commit: 4: cannot create /dev/tty: No such device or address\ntermios: unchanged\n"
  screen: ""
```

The control proves the test could have seen a leak: the hook opens the terminal, switches it to raw mode (the termios of the supervisor's terminal differ afterwards) and its bytes land on the screen. Through `Run` the terminal cannot be opened (ENXIO), the settings are identical before and after (`TCGETS` compared field by field), and the master side of the pseudo-terminal stays empty. The texts are the same shell's `cannot open` and `cannot create` lines of the table above, which is the proof that the sentence the plan builds on appears with or without a controlling terminal in the process that started DevDesk: the hook has none either way.

## What differs from the plan

- **trace2 does not say 143 for a hook our stop killed.** The plan (§3.3, step 1: "même si trace2 dit `pre-commit` code 143") expects a `child_exit` with code 143. Measured: for a stop by the group's SIGTERM **there is no `child_exit` at all**, the hook is `not ended`, because git is killed by the same SIGTERM and never writes the end of its child (every row of "the stop, hook by hook"). A 143 appears only when the hook alone is killed, as in `pre-commit-killed-by-signal` of the GG-33a note. The order of the plan's judge (an `EndedCancel` before a failed hook) is still right and needed (it protects against a hook that really exits 143), but a `failedHook` read from the trace needs `Ended`, which a stopped hook never has: the two cannot be confused.
- **bash `exec </dev/tty` alone does not commit.** The plan's B2 says bash "continues: exit 0, commit made". Measured: a script whose **last** command is the failed `exec` exits with its status, 1, and the commit is not made (`bash-opens-the-terminal`); the commit is made only when something follows (`bash-goes-on`) or after `|| true` (`bash-commitizen-style`, the husky/commitizen pattern). The sentence for "made and a hook needed a terminal" therefore stays reachable, but not for the minimal script.
- **A stop is not always instant.** Three of the rows take about two seconds: a hook that ignores SIGTERM (the grace, 2.007 s to 2.011 s), a child that left the group while it holds the output (`waitDelay`, 2.011 s) and an `esc` that arrives after git has exited while a child still holds the output (the rest of `waitDelay`, 1.6 s). The derived line "Stopping the commit — 2s" is therefore a real state, and it can last two seconds with nothing more to do.
- **`Run` answers `context.Canceled` for a commit that was made and a git that exited 0** (`post-commit-esc-after-git-exited`): `finish` reads the end of the context before the outcome of the command, so `Result.ExitCode` is 0, `CommandStarted` is true and the trace is complete, and the error is the one of a stopped commit. The plan already lets HEAD decide ("fait ou non se lit toujours sur HEAD"); this row is the proof that the error and the exit code cannot. A verdict must not read `ExitCode == 0` as "made" or `Canceled` as "not made".
- **The plan's B7 (git killed by SIGKILL alone) was not measured as such.** The executor always sends SIGTERM first, and a test that signals git by hand is exactly what this step was told not to do. The grace-0 rows are the nearest the seam allows: SIGTERM followed by SIGKILL within microseconds. Result: `HEAD.lock` and `refs/heads/main.lock` stay (25 of 25) when git is stopped in `reference-transaction` `prepared`; nothing stays in the other states. It agrees with the hand table of `2026-12-12-commit-hooks.md` (SIGKILL: `-9`, the two locks left in `reference-transaction`), and does not replace it.
- **No hypothesis H1 to H8 is contradicted.** H4 (quitting DevDesk), H6 (`:jobs` and MCP) and H8 (Windows) were not in scope of the measure.
- Q3: with git's own locks, SIGTERM and 2 s are enough (git needs about 10 ms to remove them and does not wait for the hook). What the data cannot say is whether a real hook that cleans up after itself (lint-staged restoring its stash) fits in the grace: no such hook was run.

## Derived

- The plan's rule "locks present after a stop are probed with `Lstat`" is useful only when the 2 s grace ran out or git was stuck: none of the SIGTERM rows leaves one. The rows with grace 0 show what the probe would find (`./HEAD.lock`, `./refs/heads/main.lock`) and where (`reference-transaction`, nowhere else).
- The index and the status after a stop are the hook's, not git's: a hook that staged a file leaves it staged (`pre-commit-stages-a-file`). Git writes the real index before it runs the hooks, so there is nothing of git's to roll back.
- A process outside the group (the `setsid` child, the sleeper a detached hook left) is never signalled: nothing in `terminateGroup` follows it, and after git has exited the group is not signalled at all (`finish` does not call the cancel of a command that already ended). This is the limit the decision text of the plan already states.

## Not measured

- A pure SIGKILL of git (see above), git 2.32.7 and any version but 2.47.3, Windows, macOS, WSL2, musl.
- A real hook that restores state on SIGTERM or SIGINT; SIGINT as the first signal (the plan's B9, only if Q3 = b: it is not).
- What a hook sees on a terminal for its **standard error**: it is a pipe, so a tool that checks `isatty(2)` sees a pipe; nothing was run.
- `esc` while the reads that precede git run, and the result of an operation of another number: they are the view's, not git's.

## How to run it again

```sh
go test -count=1 -run 'TestMeasured(Stop|Terminal|Hook)' ./internal/gitexec/   # about 12 s; -short skips the rows that wait for the grace
go test -count=1 -race -run 'TestMeasured(Stop|Terminal|Hook)' ./internal/gitexec/
go test -count=1 -run 'TestAHookCannotReachTheTerminalOfDevDeskThroughACommit' -v ./internal/gitexec/
```
