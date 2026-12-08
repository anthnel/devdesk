# What `git switch` says when it is cut short, measured (Linux and Windows)

Measurement note of 2026-12-08 (Windows added the same day), for GG-26c (DEVDESK-928): the switch of a branch in the git view when a file cannot be written (a file another program holds
open on Windows), when a name or a path is too long, and the state a switch leaves when it did not finish. No DevDesk behavior changes with this note: it
only records what git printed, so that no sentence of the view is built on a guessed text. Same convention as `docs/measurements/2026-12-05-cluster-windows-native.md`:
**Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user (not root: a root user writes into a directory whatever its mode) |
| git | 2.47.3 |
| How it was run | through the executor, `gitexec.Run` with `WriteLocal` and `switch --no-guess --no-overwrite-ignore <branch>`, the command the view starts (the executor adds `--no-recurse-submodules` and the isolation of its profile), `LC_ALL=C`, on repositories of the harness `internal/testutil/gitrepo`; the state after is read with raw `git symbolic-ref HEAD` and `git status --porcelain` |
| Frozen in | `internal/ui/gitgraph/gitview/measured_switch_test.go` (the table), replayed on the git of the machine by `measured_switch_linux_test.go`, which fails when a git words a line otherwise |
| The 300-byte name | written `<x300>` below: a run of 300 `x`. The limit of a file name component is 255 bytes on Linux |
| Windows | a GitHub-hosted `windows-latest` runner, git **2.56.1.windows.1**, the probe `TestProbeGG26cSwitchCutShort` of the job `Git (windows-latest)` ([run 48018834972](https://github.com/anthnel/devdesk/actions/runs/48018834972)), same command through the executor; the state after is read with the harness's own commands (`git symbolic-ref HEAD`, `git status --porcelain`), which cut the machine's system and global configuration off (`GIT_CONFIG_NOSYSTEM=1`), unlike `gitexec.Run`, which does not pass `GIT_CONFIG_*` on (see "Windows", the line endings) |
| Where each text is | Linux rows of the table in `measured_switch_test.go`: `Platform: "linux"`, replayed by `measured_switch_linux_test.go`; Windows rows: `Platform: "windows"`, read from the log of the run above, never replayed on another platform |

## Measured: three cases

### 1. A directory the user cannot write in (the stand-in of a locked file)

The branch `feat` changes `d/f`; the current branch has it with other content; `d` is mode `555`. A file another program holds open is the Windows case of this
(below); this is the closest thing a Linux file system gives, since git cannot remove the old file in either.

```
exit code: 0
stdout:    "M\td/f\n"
stderr:    "error: unable to unlink old 'd/f': Permission denied\nSwitched to branch 'feat'\n"
git symbolic-ref HEAD:          refs/heads/feat
git status --porcelain:         " M d/f"   (exit 0, nothing on stderr)
```

Measured: git said the file could not be written on an `error:` line, **went on, moved HEAD to `feat` and exited 0**. The work tree keeps the old content of `d/f`,
which `status` reports as a modification against `feat`. Derived: the exit code alone says "success" for a switch that left a file of the other branch behind,
so a view that reads only the exit code says `Switched to feat` for a switch that did not finish.

### 2. A name of 300 bytes at the top of the work tree

The branch `feat` adds one file at the top of the work tree whose name is 300 bytes (the branch was built with plumbing; the work tree never held it).

```
exit code: 1
stdout:    ""
stderr:    "error: cannot stat '<x300>': File name too long\n"
git symbolic-ref HEAD:          refs/heads/main
git status --porcelain:         ""   (exit 0, nothing on stderr)
```

Measured: git refused before changing anything. HEAD stayed on `main` and the status is clean. The executor's error for it is an `*ExitError` whose `Detail` is the
last line of standard error (cut: the 300 characters of the name did not all fit in it).

### 3. A name of 300 bytes inside a directory that does not exist yet

The branch `feat` adds `d/<300 bytes>`; the current branch has no `d`.

```
exit code: 0
stdout:    "D\td/<x300>\n"
stderr:    "error: unable to create file d/<x300>: File name too long\nSwitched to branch 'feat'\n"
git symbolic-ref HEAD:          refs/heads/feat
git status --porcelain:         ""   (exit 0), and on stderr: "d/<x300>: File name too long"
```

Measured: here the check of case 2 did not fire (the directory `d` does not exist, so the file system answers "no such file" before it looks at the long
component), git wrote what it could, said `error: unable to create file ...: File name too long`, **moved HEAD and exited 0**. `status` lists nothing for the
missing file, so `d/<x300>`, which `feat` tracks, is only reported by a warning on its standard error (`d/<x300>: File name too long`) and the porcelain output on
standard output is empty. Derived: a view that counts "files not updated" from the status output alone would count 0 here, and the partial state would go
unnoticed; the standard error of the status must be read too.

## Derived

- Two of the three cases exit 0 with an `error:` line next to `Switched to branch`. `gitexec.Run` returns a nil error for them, and the text is in `Result.Stderr`
  only (an `ExitError`, and its `Detail`, exist only for a non-zero exit).
- The lines in which git names the file, and which the view could confirm against the files the branch changes, are `error: unable to unlink old '<path>': <reason>`
  (a file that is there and could not be removed), `error: unable to create file <path>: <reason>` (a file that could not be created) and
  `error: cannot stat '<path>': <reason>` (a path git could not look at). Only the three above were observed; the reason is `Permission denied` for the first and
  `File name too long` for the other two.

## Windows: measured

Two cases, run once on the runner above (`core.longpaths` is unset for the first, `false` in the repository's file for the second). The text of the log is in
`docs/measurements` only as far as the table needs it: the 168-character folder git named is written `deep/<d40>/<d40>/<d40>/<d40>` (`<d40>` is a run of 40 `d`; the
branch adds `deep/` + seven `<d40>` folders + `/file.txt`, 300 characters).

### 4. A file another handle holds open

The branch `feat` changes `a.txt`, `m/locked.txt` and `z.txt`; the test holds `m/locked.txt` open with `os.Open` (Go opens without `FILE_SHARE_DELETE`), so git can neither
delete nor rename it.

```
exit code: 0
stdout:    "M\tm/locked.txt\n"
stderr:    "error: unable to unlink old 'm/locked.txt': Invalid argument\nSwitched to branch 'feat'\n"
git symbolic-ref HEAD:          refs/heads/feat   (handle open, and after it is released)
git status --porcelain:         " M a.txt\n M m/locked.txt\n M z.txt"   (exit 0; the same after the handle is released)
a.txt, z.txt, m/locked.txt on disk: "feat\r\n", "main\n", "feat\r\n"
```

Measured: the same shape as case 1 on Linux: git said it could not write a file on an `error:` line, **went on, moved HEAD and exited 0**; the file it could not remove keeps the old content.
Measured: **git's text does not say the file is in use**: the reason is `Invalid argument` (EINVAL), not `Permission denied`, so it names neither a lock nor a permission and a view that
claimed "in use by another process" from it would say what git did not. Derived: the cause of a locked file is not told from git's words (they say the same for other failures of
the same call, which was not measured); only a probe of the file itself could prove it (a later step).

The status lists `a.txt` and `z.txt` too, which the switch did write, with the content `feat\r\n` while the commits hold `feat\n`. Derived, not measured: the harness's commands that read the
status here cut the system configuration off, and `gitexec.Run` (which wrote the files) does not: Git for Windows' system file sets `core.autocrlf`, and it is the only reading of the log
that explains a CRLF checkout of a file with no attribute (`core.autocrlf` itself was not printed by the probe). **Not measured:** whether these two entries are line endings or something else.
The count of "files not updated" must therefore come from a status read the way the switch ran (`gitexec`, the same configuration), never from this raw one.

### 5. A path of 300 characters with `core.longpaths=false`

The branch `feat` adds the file `deep/<d40>/.../<d40>/file.txt` (300 characters in all, seven folders of 40 `d`, built with plumbing).

```
exit code: 128
stdout:    ""
stderr:    "fatal: cannot create directory at 'deep/<d40>/<d40>/<d40>/<d40>': Filename too long\n"
git symbolic-ref HEAD:          refs/heads/main
git status --porcelain:         ""   (exit 0, nothing on stderr)
the file on disk:               absent ("The system cannot find the path specified.")
```

Measured: git refused before moving HEAD or writing the file (exit 128, `fatal:`). Measured: **the text is another shape than the Linux lines**: `fatal: cannot create directory at '<dir>': Filename too long`
(no `error:` prefix, `Filename` without a space) and `<dir>` is a **folder on the way to the file**, a prefix of the branch's path, not the file. The executor's error for it is an
`*ExitError` of code 128 whose `Detail` is the last line, cut (the 168 characters of the folder did not all fit in it).

## Not measured

- macOS, and a git other than 2.47.3 on Linux (the replay on another git fails when it words a line otherwise) or 2.56.1.windows.1 on Windows (a Windows row is not replayed).
- On Windows: what a file held open without sharing makes git say on a git other than 2.56.1, whether `Permission denied` ever appears for a lock, the files that are in a status
  because of line endings (case 4), the text for a component of a file name over 255 bytes, `core.longpaths=true`, and a path over 260 characters at the top of a work tree.
- A locked file on Linux (`flock` or an open handle do not stop an unlink there): case 1 stands for it by the permission of the directory, which is a different cause with the same
  git message shape.
- `core.autocrlf`, case-insensitive file systems and sparse checkouts (later steps of the story).
