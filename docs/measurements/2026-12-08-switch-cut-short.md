# What `git switch` says when it is cut short, measured (Linux; Windows to be measured)

Measurement note of 2026-12-08, for GG-26c (DEVDESK-928): the switch of a branch in the git view when a file cannot be written (a file another program holds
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

## Windows: to be measured, see the probe

**Not measured.** Nothing in this note was run on Windows, and no Windows text is in the table. The probe `TestProbeGG26cSwitchCutShort`
(`internal/ui/gitgraph/gitview/switch_probe_windows_test.go`, `//go:build windows`) logs, for two cases, the command, the exit code, the standard output and error
as git printed them, `git symbolic-ref HEAD` and `git status --porcelain` after, each line prefixed `PROBE gg-26c` (`grep "PROBE gg-26c"`):

- `locked-file`: the branch changes three files, one of them is held open with `os.Open` (no `FILE_SHARE_DELETE`); the state is logged with the handle still open and
  again after it is released;
- `long-path`: the branch adds a file whose path is more than 260 characters, with `core.longpaths=false`.

The job `Git (windows-latest)` runs it with the rest of `mise run test-git`. A passing test hides its log unless `go test` runs with `-v`, so the probe also appends its
block to the job summary when `GITHUB_STEP_SUMMARY` is set. The questions it answers, and the texts that go into the table once they are read:

- whether git for Windows says `Permission denied` for a file another handle holds, or something else (the project reads its source as mapping both `ERROR_SHARING_VIOLATION`
  and `ERROR_ACCESS_DENIED` to `EACCES`, which would make the text alone prove nothing about "in use"; **not verified**);
- whether a locked file leaves the switch partial with exit 0, as the Linux case does, or stops it with a non-zero exit and HEAD where it was;
- what git says for a path over 260 characters with `core.longpaths=false`, and what is left on disk;
- what `git status --porcelain` shows afterwards.

## Not measured

- Everything on Windows (above), on macOS, and on a git other than 2.47.3 (the replay on another git fails when it words a line otherwise).
- A locked file on Linux (`flock` or an open handle do not stop an unlink there): case 1 stands for it by the permission of the directory, which is a different cause with the same
  git message shape.
- `core.autocrlf`, case-insensitive file systems and sparse checkouts (later steps of the story).
