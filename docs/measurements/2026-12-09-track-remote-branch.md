# What git says when a remote branch is tracked, measured (Linux)

Measurement note of 2026-12-09, for GG-30 (DEVDESK-932): `enter` on a remote branch of the Branches level makes the local branch of the same name, sets its upstream to the line's own
reference, then switches to it. No DevDesk behavior changes with this note: it only records what git printed, so that no sentence of the view is built on a guessed text. Same convention as
`docs/measurements/2026-12-08-branch-delete.md`: **Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** =
not done, written as such.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 |
| How it was run | through the executor, `gitexec.Run` with `WriteLocal`: `branch --no-track --end-of-options <name> <full hash>` (the first command), `branch --set-upstream-to=refs/remotes/<remote>/<name> --end-of-options <name>` (the second) and the switch of GG-26a (the third), `LC_ALL=C`, on repositories of the harness `internal/testutil/gitrepo` (`WithRemotes`: two bare remotes, `origin` and `second`, and the branch `feature-x` pushed to `origin`); the one row that the executor must never run (`switch --create --track`) was run raw, as the proof of why D239 does not use it |
| Frozen in | `internal/ui/gitgraph/gitview/measured_track_test.go` (the table), replayed on the git of the machine by `TestMeasuredTrackTextsReplayOnThisGit`, which fails when a git words a line otherwise |
| Procedure | for each row, build the repository of the scenario, run the command, read the exit code, standard output and standard error as Go strings, then read `git config --get-regexp ^branch\.<name>\.` and `for-each-ref --format=%(upstream)`; the folders of the machine are replaced by `<path>` |
| Not measured | macOS and Windows, any git other than 2.47.3 (2.32 is the floor: `--set-upstream-to` and `--end-of-options` exist there, the `hint:` lines below date from 2.40 and are never read), a localized git (the executor sets `LC_ALL=C`), a linked work tree (the lock message below names `.git/config` relative to where git runs and a linked work tree may print another path), a reftable repository |

The texts below are Go strings, as the table holds them.

## Measured: the first command, the branch

### branch-no-track

`branch --no-track --end-of-options feature-x <full hash of origin/feature-x>`.

```
exit code: 0
stdout:    ""
stderr:    ""
config:    ""
upstream:  ""
```

The branch exists and has no upstream: the configuration holds no `branch.feature-x.*` key.

### branch-no-track-exists

the same command when the branch is already there (what the view refuses first, and what git says if another terminal made it in between).

```
exit code: 128
stdout:    ""
stderr:    "fatal: a branch named 'feature-x' already exists\n"
```

## Measured: the second command, the upstream

### set-upstream-ok

`branch --set-upstream-to=refs/remotes/origin/feature-x --end-of-options feature-x`.

```
exit code: 0
stdout:    "branch 'feature-x' set up to track 'origin/feature-x'.\n"
stderr:    ""
config:    "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x"
upstream:  "refs/remotes/origin/feature-x"
```

### set-upstream-slash

a branch name with a slash (`origin/feat/x` is the local branch `feat/x`).

```
exit code: 0
stdout:    "branch 'feat/x' set up to track 'origin/feat/x'.\n"
stderr:    ""
config:    "branch.feat/x.remote origin\nbranch.feat/x.merge refs/heads/feat/x"
```

### set-upstream-second-remote

the branch is on both remotes, at different commits, and the full reference given is the one of `second`: the remote written is the one of the reference, nothing is guessed.

```
exit code: 0
stdout:    "branch 'feature-x' set up to track 'second/feature-x'.\n"
stderr:    ""
config:    "branch.feature-x.remote second\nbranch.feature-x.merge refs/heads/feature-x"
```

### set-upstream-autosetuprebase

`branch.autoSetupRebase=always` in the user's configuration: git writes a third key.

```
exit code: 0
stdout:    "branch 'feature-x' set up to track 'origin/feature-x' by rebasing.\n"
stderr:    ""
config:    "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x\nbranch.feature-x.rebase true"
```

### set-upstream-ambiguous

a second remote (`evil`) has the refspec `+refs/heads/*:refs/remotes/origin/*`: two remotes map into the same tracking reference.

```
exit code: 128
stdout:    ""
stderr:    "fatal: not tracking: ambiguous information for ref 'refs/remotes/origin/feature-x'\nhint: There are multiple remotes whose fetch refspecs map to the remote\nhint: tracking ref 'refs/remotes/origin/feature-x':\nhint:   origin\nhint:   evil\nhint:\nhint: This is typically a configuration error.\nhint:\nhint: To support setting up tracking branches, ensure that\nhint: different remotes' fetch refspecs map into different\nhint: tracking namespaces.\n"
config:    ""
```

Nothing is written when git refuses: the branch (made by the first command) stays without an upstream.

### set-upstream-unmapped

a reference under `refs/remotes/` that no remote's refspec maps into (`other` is no remote of the configuration).

```
exit code: 128
stdout:    ""
stderr:    "fatal: cannot set up tracking information; starting point 'refs/remotes/other/thing' is not a branch\n"
config:    ""
```

### set-upstream-negative

`remote.origin.fetch` also holds `^refs/heads/feature-x`: git no longer maps the branch.

```
exit code: 128
stdout:    ""
stderr:    "fatal: cannot set up tracking information; starting point 'refs/remotes/origin/feature-x' is not a branch\n"
config:    ""
```

### set-upstream-remote-section-removed

the reference of `second` is still in the repository but the `[remote "second"]` section is gone from the configuration (the same text as an unmapped reference).

```
exit code: 128
stdout:    ""
stderr:    "fatal: cannot set up tracking information; starting point 'refs/remotes/second/feature-x' is not a branch\n"
config:    ""
```

### set-upstream-gone

the remote-tracking reference does not exist (the remote deleted the branch and something pruned it).

```
exit code: 128
stdout:    ""
stderr:    "fatal: the requested upstream branch 'refs/remotes/origin/gone' does not exist\nhint:\nhint: If you are planning on basing your work on an upstream\nhint: branch that already exists at the remote, you may need to\nhint: run \"git fetch\" to retrieve it.\nhint:\nhint: If you are planning to push out a new local branch that\nhint: will track its remote counterpart, you may want to use\nhint: \"git push -u\" to set the upstream config as you push.\nhint: Disable this message with \"git config advice.setUpstreamFailure false\"\n"
config:    ""
```

### set-upstream-no-branch

the local branch is not there.

```
exit code: 128
stdout:    ""
stderr:    "fatal: branch 'nope' does not exist\n"
```

### set-upstream-config-lock

`.git/config.lock` exists: the configuration cannot be written. This is NOT the `Unable to create '<path>.lock': File exists.` shape `gitlock.InText` reads: the line names `.git/config` relative to where git runs, with no `Unable to create`, and the exit code is 1.

```
exit code: 1
stdout:    ""
stderr:    "error: could not lock config file .git/config: File exists\nerror: unable to write upstream branch configuration\nhint:\nhint: After fixing the error cause you may try to fix up\nhint: the remote tracking information by invoking:\nhint:   git branch --set-upstream-to=origin/refs/heads/feature-x\n"
config:    ""
```

The `hint:` line names `origin/refs/heads/feature-x`, which is not a reference: it is never read and never shown.

## Measured: the third command, the switch

### switch-after-the-upstream

the switch of GG-26a on the branch the two commands made.

```
exit code: 0
stdout:    "Your branch is up to date with 'origin/feature-x'.\n"
stderr:    "Switched to branch 'feature-x'\n"
```

### switch-overwrite-after-the-upstream

an untracked file of the work tree is the branch's own file (the view refuses this first; this is what git says if it did not): the branch and its upstream exist, HEAD did not move.

```
exit code: 1
stdout:    ""
stderr:    "error: The following untracked working tree files would be overwritten by checkout:\n\tfeature-x.txt\nPlease move or remove them before you switch branches.\nAborting\n"
config:    "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x"
head:      "refs/heads/main"
```

## Measured: the command D239 does not use

### raw-switch-create-track-ambiguous

`git switch --create=feature-x --track=direct --no-guess --no-overwrite-ignore --end-of-options refs/remotes/origin/feature-x` run RAW (the executor refuses a switch that creates) with the same two remotes that map into `refs/remotes/origin/*`.

```
exit code: 128
stderr:    "fatal: not tracking: ambiguous information for ref 'refs/remotes/origin/feature-x'\nhint: There are multiple remotes whose fetch refspecs map to the remote\nhint: tracking ref 'refs/remotes/origin/feature-x':\nhint:   origin\nhint:   evil\nhint:\nhint: This is typically a configuration error.\nhint:\nhint: To support setting up tracking branches, ensure that\nhint: different remotes' fetch refspecs map into different\nhint: tracking namespaces."
HEAD after:   "refs/heads/main"
status after: "A  feature-x.txt"
branch feature-x exists: true
```

git updated the index (and the work tree) to the target BEFORE it tried to set up the tracking, and then failed: HEAD stays on `main`, the index holds the other branch's file as a staged addition, and the branch was created.
A commit made next would carry that file. This is the whole reason the view makes the branch, sets the upstream and only then switches, in three commands.

## Derived

- Every failure of `--set-upstream-to` written above (ambiguous, unmapped, negative, gone, no branch, config lock) wrote nothing: the configuration read after it holds no `branch.feature-x.*` key. Derived from the `config:` line of each row.
- `ambiguous`, `unmapped` and `negative` are three different causes the view tells apart BEFORE it writes (`gitgraph.ResolveTrack`, from the refspecs of every remote); git is the net behind it. The two sentences git uses
  (`not tracking: ambiguous information` and `is not a branch`) are the only ones a reading of the output needs; the `hint:` lines are never read.
- `branch.autoSetupRebase` of the user adds `branch.<name>.rebase true`: DevDesk does not neutralize it (it never pulls) and the user's own `git pull` in a terminal reads it.

## Not measured

- git 2.32 (the minimum job), a git newer than 2.47.3, Windows and macOS (writes are greyed there, D211).
- A `.git/config.lock` message from a linked work tree, from a repository whose git directory is a file, and with a long path.
- The text of a refusal by a `core.hooksPath` or by the audit: those are the machinery's, not git's.
