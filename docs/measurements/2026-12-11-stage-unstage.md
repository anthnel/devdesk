# What `git add`, `git restore --staged` and `git rm --cached` do to the index, measured (Linux)

Measurement note of 2026-12-11, for GG-31 (DEVDESK-923): `space` on a file of the Changes level of the git view stages or unstages it. No DevDesk behavior changes with this note: it records what git printed and did for the three commands the view will start, so that the sentences, the refusals and the closed forms of the executor are not built on a guessed text. Same convention as `docs/measurements/2026-12-08-switch-cut-short.md`: **Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such. The first rows were first measured by the architect (`.agent-progress/DEVDESK-923-plan.md`, section 1); the tester ran every command again for this note, and the differences are listed in "What differs from the plan".

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 |
| How it was run | raw `git` in throwaway repositories under a scratch directory, never in the project's repository, with `LC_ALL=C`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_SYSTEM=/dev/null`, `GIT_LITERAL_PATHSPECS=1` (what the executor sets), a fixed identity, branch `main`. The options are those of the forms the story needs: `add -- <paths>`, `restore --no-recurse-submodules --staged -- <paths>`, `rm --cached -- <path>`. The executor adds its own settings (hooks off, fsmonitor off, ...) in production; here the commands are raw on purpose, so that a filter and a hook show what they do |
| To be frozen in | `internal/ui/gitgraph/gitview/measured_stage_test.go` (a dated table, step 4), replayed on the git of the machine; every text below is quoted as that table will hold it, `<git dir>` being the git directory of the machine |
| Not measured | git 2.32 (the minimum job will: `restore` exists since 2.23, `--show-scope` since 2.26), Windows (a probe is planned, step 6), macOS, `rm --cached` of an `AM` entry with a clean filter (the view greys that row), a filter that fails, a sparse checkout, a repository with `core.fileMode=false` |

## Measured: the texts and the effects

### add-literal

`git add -- <name>` for a work tree that holds files called `-x`, `*`, `?`, `[`, `a b`, `:(top)x`, and `x` in a folder called `:` (the name `:/x`): every command exits 0 and stages that file only; the other files stay untracked (`GIT_LITERAL_PATHSPECS=1` and the `--` do it, no glob and no magic pathspec is read).

```
exit code: 0   (for each of the seven names)
status after `add -- '*'`: "A  *|?? -x|?? :(top)x|?? ?|?? [|?? \"a b\"|"
```

### restore-literal

`git restore --staged --no-recurse-submodules -- <name>` for the same names: exit 0, each is unstaged alone and the content of the work tree is not touched. For `:/x` the status after the unstage lists the folder (`?? :/`), as git lists any untracked folder.

### add-dir

`add -- d/` where `d` is untracked and holds two files, one in a sub-folder: exit 0, every file under it that is not ignored is staged, recursively.

```
exit code: 0
status:    "A  d/2\nA  d/e/1\n"
```

### add-embedded

`add -- inner/` where `inner` is a git repository inside the work tree: exit 0, the folder is staged as one gitlink (mode 160000, no file of it), and git writes a warning and a block of hints on the standard error.

```
exit code: 0
stderr (first line): "warning: adding embedded git repository: inner\n"
stderr:    15 lines in all (the warning and 14 lines of `hint:`)
status:    "A  inner\n"
index:     "160000 <hash> 0\tinner\n"
```

### add-deleted

`add -- keep` where `keep` is tracked and was deleted from the work tree: exit 0, the deletion is staged.

```
exit code: 0
status:    "D  keep\n"
```

### add-ignored

`add -- ign` where `ign` is ignored: git refuses, stages nothing.

```
exit code: 1
stderr:    "The following paths are ignored by one of your .gitignore files:\nign\nhint: Use -f if you really want to add them.\nhint: Disable this message with \"git config advice.addIgnoredFile false\"\n"
```

### add-missing

`add -- one nope` where `nope` does not exist: git refuses the whole command, **`one` is not staged either** (all or nothing).

```
exit code: 128
stderr:    "fatal: pathspec 'nope' did not match any files\n"
status:    "?? one\n"
```

### add-lock

`<git dir>/index.lock` exists: git cannot take the lock, nothing is staged.

```
exit code: 128
stderr:    "fatal: Unable to create '<git dir>/index.lock': File exists.\n\nAnother git process seems to be running in this repository, e.g.\nan editor opened by 'git commit'. Please make sure all processes\nare terminated then try again. If it still fails, a git process\nmay have crashed in this repository earlier:\nremove the file manually to continue.\n"
```

This is the text `gitlock.InText` already reads (GG-10): the machinery says `lock-held`.

### add-autocrlf

`core.autocrlf=true` and a file with LF line ends: exit 0, the file is staged, a warning on the standard error.

```
exit code: 0
stderr:    "warning: in the working copy of 'f', LF will be replaced by CRLF the next time Git touches it\n"
```

### add-autocrlf-input

`core.autocrlf=input` and a file with CRLF line ends: exit 0, staged, the other warning.

```
exit code: 0
stderr:    "warning: in the working copy of 'g', CRLF will be replaced by LF the next time Git touches it\n"
```

### add-safecrlf

`core.safecrlf=true` with `core.autocrlf=true` and an LF file: git refuses, nothing is staged.

```
exit code: 128
stderr:    "fatal: LF would be replaced by CRLF in h\n"
status:    "?? h\n"
```

### restore-rename-one

`R  a -> b` (after `git mv a b`) and `restore --staged -- b` alone: the new name goes back out of the index and **the old one stays deleted in the index**.

```
exit code: 0
status:    "D  a\n?? b\n"
```

### restore-rename-both

The same with `-- a b`: both halves go back to HEAD in the index. The work tree is not touched (`b` is still there, `a` is still gone from it), so the result is "the index as before the `git mv`", not "the work tree as before".

```
exit code: 0
status:    " D a\n?? b\n"
```

### restore-unborn

`restore --staged` on a branch with no commit: git cannot resolve HEAD.

```
exit code: 128
stderr:    "fatal: could not resolve HEAD\n"
```

### restore-missing

`restore --staged -- one nope` where `nope` is known to neither the index nor HEAD (added 2026-12-11, git 2.47.3, review of GG-31): git refuses the whole command, the entry that could have been unstaged (`one`, staged) stays staged, and the text is not the one of `add` and `rm` (`fatal: pathspec ... did not match any files`).

```
exit code: 1
stderr:    "error: pathspec 'nope' did not match any file(s) known to git\n"
status:    "M  one\n"
```

### rm-cached-unborn-A

On a branch with no commit, `A  f` (staged, not changed since): `rm --cached -q -- f` unstages it.

```
exit code: 0
status:    "?? f\n"
```

### rm-cached-unborn-AM

`AM f` (staged, then changed again) on a branch with no commit: git refuses, because the staged version would be lost, and keeps everything.

```
exit code: 1
stderr:    "error: the following file has staged content different from both the\nfile and the HEAD:\n    f\n(use -f to force removal)\n"
status:    "AM f\n"
```

### restore-conflict

`UU f` after a conflicting merge, then `restore --staged -- f`: exit 0 and **the stages of the conflict are gone** (the entry is ` M f`, the conflict is silently resolved to the version of HEAD in the index).

```
exit code: 0
status before: "UU f\n"
status after:  " M f\n"
```

### filters-add, filters-restore, filters-rm, filters-reset

A repository with a clean filter on `f` (`filter.x.clean`, `f filter=x` in `.gitattributes`) and an executable `post-index-change` hook, each program writing a line to a file outside the repository when it runs. What ran, for one command each (the file is changed and, where the command needs it, staged first):

| Command | State | What ran |
|---|---|---|
| `add -- f` | untracked, or modified | the filter once, then the hook |
| `restore --staged --no-recurse-submodules -- f` | staged (`A` or `M`) | the hook; **the filter did not run** (0 runs, with HEAD present, racy or not) |
| `rm --cached -q -- f` | tracked, modified in the work tree, index equal to HEAD | the hook; the filter did not run |
| `rm --cached -q -- f` | **branch with no commit, `A  f`** | **the filter twice, then the hook** (see "What differs from the plan") |
| `reset -q -- f` | staged | the filter, then the hook (reset is not a form of the story) |

### pathspec-from-file

`add`, and `restore --staged`, with `--pathspec-from-file=- --pathspec-file-nul` and the names NUL-separated on the standard input: exit 0, the names are read literally (`-x` included). Not retained (the executor cannot judge a reader: the paths stay in the argument list after `--`).

### config-scope

`config --get-regexp --show-scope -z '^filter\..+\.(clean|process)$'` prints, per entry, `<scope> NUL <key> LF <value> NUL`. A key of `.git/config` is `local`; a key of a file that `include.path` brings in is also `local`; a key given with `-c` is `command`.

```
"local\x00filter.a.clean\ncat\x00local\x00filter.b.process\ncat\x00command\x00filter.c.clean\ncat\x00"
```

(the first line of the repository's own file, the second from an included file, the third from `-c`; the real command lists the keys the repository holds, never the `command` ones when no `-c` is given).

## What differs from the plan

1. **`rm --cached` does run the clean filter in one case.** The plan (table row `filters-rm`, hypothesis H4) says `rm --cached` starts the hook and not the filter "(case `A`)". On a branch with no commit and an `A  f` entry the filter **ran twice** (the same with and without a second of delay between the `add` and the `rm`, so it is not the racy-timestamp check), because git compares the work tree with the staged content before it removes the entry. With HEAD present and the index equal to HEAD it did not run. Consequence for the design: `Unstage` on an unborn branch is the one unstage that can start the user's own clean program (a repository's own is refused by the audit first). It stays "the user's program" (class G), but H4 ("the unstage is not subject to the files gate") needs the architect's word for that one form.
2. `restore-rename-both`: the plan says "the state before the `git mv`". Measured: the **index** is as before; the work tree keeps the move (` D a`, `?? b`). The sentence of the view must not promise more.
3. `add-embedded`: 15 lines on the standard error in all, the warning plus **14** `hint:` lines (the plan said 15 `hint:` lines).
4. `add-literal`: the name `:/x` cannot be a file whose name starts with `:/` (a slash is a separator), so the test is the file `x` in a folder called `:`. Measured that way.
5. Not a difference but a precision: `restore --staged` on a staged `M` or `A` ran no filter (0 runs), as the plan says.

## Derived

- Every `add` of the view is one command with the paths after `--`: all or nothing (`add-missing`), so a stage of several paths either stages every one or none, and the refusal names no file of the list (the line `fatal: pathspec '<x>' did not match any files` does).
- The only texts the view needs to read are the ones listed above, whole lines: the ignored list (`add-ignored`), the missing pathspec (`add-missing`), the safecrlf refusal (`add-safecrlf`), the refusal to lose the staged version (`rm-cached-unborn-AM`), the lock (`add-lock`), and, for a success, the two CRLF warnings and the embedded-repository warning.
