# What a commit does when the hooks of the repository run, measured (Linux)

Measurement note of 2026-12-12, for GG-33a (DEVDESK-935): the commit of the git view stops neutralizing the hooks of the repository, names them before the commit and says what they did after it. No DevDesk behavior changes with this note: it records what git did, printed and wrote to trace2 when the hooks run during the one command the view starts, `git commit --quiet --cleanup=whitespace --file=<message file>`, so that the sentences, the classifier, the parser of trace2 and the sentinel rows are not built on a guessed text. Same convention as `docs/measurements/2026-12-12-commit.md` (GG-32), which this note extends and does not repeat: **Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such. The first rows were measured by the architect (`.agent-progress/DEVDESK-935-plan.md`, section 0, M1 to M17); the tester ran every command again for this note, added the ones the plan listed for step 0, and the differences are listed in "What differs from the plan".

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 (the Debian package) for every row; 2.32.7 (the minimum of the project) for the rows that say so, **built here from the official tarball** (SHA-256 `1ea175f21b766c1cbc05b8391e9aaf6a18b0bbbf7c2382449b635dc66bf1c4d0`, checked) with `NO_GETTEXT NO_TCLTK NO_PERL NO_PYTHON NO_EXPAT NO_CURL NO_OPENSSL`, `CFLAGS=-std=gnu99` and a static zlib 1.3.1 (SHA-256 `9a93b2b7dfdac77ceba5a558a580e74667dd6fede4585b91eefb60f03b72df23`) because the machine has no zlib headers: not the build of the weekly job, which has curl and OpenSSL, and none of what this note records depends on them |
| How it was run | raw `git` in throwaway repositories under a scratch directory, never in the project's repository, with `LC_ALL=C`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_SYSTEM=/dev/null`, `GIT_TERMINAL_PROMPT=0`, a fixed identity and date in the environment, branch `main`, and `-c maintenance.auto=false -c gc.auto=0` on the command line (the executor sets both: without them `git commit` starts a detached `git maintenance run --auto` whose events come in a random order in trace2). The message is a file written beforehand and given as `--file=<path>`. The repository holds `a` and `b` committed and `s` staged unless a row says otherwise. Hooks are scripts in `.git/hooks` (or in the directory `core.hooksPath` names), written by the case |
| trace2 | `GIT_TRACE2_EVENT=<file>`, one JSON object a line. In the lines below `sid` is `<sid>` for the command and `<sid>/<child sid>` for a git a hook started, `<other sid>` for anything else; `time`, `pid`, `t_rel`, `t_abs` and the `file` and `line` of git's own source are placeholders; only the events `version`, `child_start`, `child_exit` and `exit` are kept |
| Frozen in | `internal/ui/gitgraph/gitview/measured_commit_hooks_test.go` (the facts, a dated table, replayed on the git of the machine when it is 2.47) and `internal/gitexec/measured_trace2_test.go` (the raw trace2 lines of both versions, replayed on the git of the machine when it is 2.47 or 2.32). Both fail on a text the note does not hold (`### <id>` sections) and on a path of the machine |
| Not measured | git 2.54 or later (`hook.<name>.command` does not exist on 2.47.3 or 2.32.7), the versions between 2.33 and 2.46, Windows, macOS, WSL2 on a `/mnt/c` mount, a Git LFS hook, husky, the `pre-commit` framework, lint-staged, a hook that starts a long-running process of its own, a hook that calls `setsid` to leave the process group, a commit during a merge or a rebase with hooks, signing |

Every section has the same block: the exit code of git, its standard output and error as Go quotes them, whether HEAD moved, whether the staged files changed (the digest of `git ls-files --stage -z`), the files the commit holds when it was made, and `trace:`, the pairs (hook name = code) trace2 gave for the hooks the command itself started, in the order of the events.


## Measured: a hook that fails, and what git says

Each row ran the raw command with one hook installed. Replayed by `TestMeasuredHookTextsReplayOnThisGit` (the facts) and `TestMeasuredTrace2LinesReplayOnThisGit` (the lines of trace2), on git 2.47.3 only for the first and on the git of the machine when it is 2.47 or 2.32 for the second.

### pre-commit-exit-3

git exits 1 whatever the code of the hook is and prints no line of its own: the hook's words are all there is. The code 3 is visible in trace2 only.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo "pre says no" >&2; exit 3
```

```
git exit code: 1
standard output: ""
standard error: "pre says no\n"
head moved: no
index changed: no
trace: pre-commit=3
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### pre-commit-killed-by-signal

A hook ended by a signal: git exits 1, prints one line of its own, and trace2 reports 128 + the signal number.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
kill -TERM $$
```

```
git exit code: 1
standard output: ""
standard error: "error: .git/hooks/pre-commit died of signal 15\n"
head moved: no
index changed: no
trace: pre-commit=143
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### pre-commit-exit-143

The same trace2 code as the signal above (143), and no line from git: trace2 alone cannot tell `exit 143` from a SIGTERM. Only `died of signal 15` can.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
exit 143
```

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: no
trace: pre-commit=143
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### commit-msg-exit-2

git exits 1, nothing is committed, and only the hook's words are printed.

Hooks written for the case:

`commit-msg`:

```sh
#!/bin/sh
echo "cm says no" >&2; exit 2
```

```
git exit code: 1
standard output: ""
standard error: "cm says no\n"
head moved: no
index changed: no
trace: commit-msg=2
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### prepare-commit-msg-exit-4

A silent hook that fails: git exits 1 with nothing on either output; trace2 is the only place that names the hook and its code.

Hooks written for the case:

`prepare-commit-msg`:

```sh
#!/bin/sh
exit 4
```

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: no
trace: prepare-commit-msg=4
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### post-commit-exit-5

The commit is made (HEAD moved) and git exits **0**; the failure is visible in trace2 only. It is the case the story's criterion 5 words as a non-zero exit, which git does not give.

Hooks written for the case:

`post-commit`:

```sh
#!/bin/sh
echo "post says no" >&2; exit 5
```

```
git exit code: 0
standard output: ""
standard error: "post says no\n"
head moved: yes
index changed: no
committed: s
trace: post-commit=5
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":5,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":5,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### post-index-change-exit-1

The failure of this hook is ignored by git: exit 0, the commit is made, the hook's words are on standard error and trace2 says code 1. A `post-index-change` that fails is not a failed commit.

Hooks written for the case:

`post-index-change`:

```sh
#!/bin/sh
echo "pic fails" >&2; exit 1
```

```
git exit code: 0
standard output: ""
standard error: "pic fails\n"
head moved: yes
index changed: no
committed: s
trace: post-index-change=1
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### reference-transaction-refuses

A `reference-transaction` that refuses the `prepared` state aborts the commit: git exits **128** (not 1) with its own line `fatal: ref updates aborted by hook`, and runs the hook once more with `aborted`. Trace2 has two runs of the same hook name, the first with code 1.

Hooks written for the case:

`reference-transaction`:

```sh
#!/bin/sh
[ "$1" = prepared ] && { echo "rt refuses" >&2; exit 1; }; exit 0
```

```
git exit code: 128
standard output: ""
standard error: "rt refuses\nfatal: ref updates aborted by hook\n"
head moved: no
index changed: no
trace: reference-transaction=1, reference-transaction=0
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":128}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":128}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### hook-bad-interpreter

A hook whose interpreter does not exist: git exits 1 with `fatal: cannot exec '<hook>': No such file or directory`, and trace2 reports the code **-1** (and a pid of -1). On git 2.32.7 the text is `fatal: cannot run .git/hooks/pre-commit: No such file or directory`.

Hooks written for the case:

`pre-commit`:

```sh
#!/nonexistent/interp
```

```
git exit code: 1
standard output: ""
standard error: "fatal: cannot exec '.git/hooks/pre-commit': No such file or directory\n"
head moved: no
index changed: no
trace: pre-commit=-1
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":-1,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":-1,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks) **differs**:

```
stderr: "fatal: cannot run .git/hooks/pre-commit: No such file or directory\n"
```

## Measured: a hook that git does not run, or runs without a shebang



### hook-not-executable

A hook file without the execute bit is not run: git exits 0, makes the commit and prints the two `hint:` lines. **Trace2 has no event for it** (no `child_start`), so only the hint says it was skipped. The path in the hint is relative to the top of the work tree.

Hooks written for the case:

`pre-commit` (mode 0644: not executable):

```sh
#!/bin/sh
echo ran >&2
```

```
git exit code: 0
standard output: ""
standard error: "hint: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable.\nhint: You can disable this warning with `git config advice.ignoredHook false`.\n"
head moved: yes
index changed: no
committed: s
trace: (no hook event)
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### hook-not-executable-advice-off

With `advice.ignoredHook=false` in the repository's configuration git says nothing at all. The same was measured with the setting in the user's global file (`$HOME/.gitconfig`): silent too. A hook that is skipped is therefore not always announced after the fact; the probe of the opening is the only reliable source.

Hooks written for the case:

`pre-commit` (mode 0644: not executable):

```sh
#!/bin/sh
echo ran >&2
```

- configuration: `advice.ignoredHook=false`

```
git exit code: 0
standard output: ""
standard error: ""
head moved: yes
index changed: no
committed: s
trace: (no hook event)
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### hook-not-executable-git-2-56

The same case on git 2.56.1 (2026-12-18, Linux, `LC_ALL=C`, built from the kernel.org tarball whose SHA-256 was checked, never installed; no libcurl, no Rust): the behaviour is the one of 2.47.3 (exit 0, the commit is made, no trace2 event for the hook) and so is the first `hint:` line. **The second line names another command**: `git config set advice.ignoredHook false` (git 2.47.3 prints `git config advice.ignoredHook false`). A reader that waited for the exact text of 2.47.3 missed the skipped hook on 2.56.1, and the notice `Git skipped pre-commit: it is not executable` was not said (the CI of the pull request, job Test). With `advice.ignoredHook=false` git 2.56.1 is silent too.

Hooks written for the case:

`pre-commit` (mode 0644: not executable):

```sh
#!/bin/sh
echo ran >&2
```

```
git exit code: 0
standard output: ""
standard error: "hint: The '.git/hooks/pre-commit' hook was ignored because it's not set as executable.\nhint: You can disable this warning with `git config set advice.ignoredHook false`.\n"
head moved: yes
index changed: no
committed: s
trace: (no hook event)
```

`gitgraph.SkippedHooks` reads the first line as the hook and either wording of the second as the advice, each whole.

Replaying the other rows of the note on git 2.56.1 (the replay test runs a row only on the git it was measured on) shows two more differences, none of which a sentence of DevDesk reads: `reference-transaction` runs once more per transaction (a `preparing` call with no lock held, so seven runs for the commit of `all-six-hooks` instead of five, all within the 32 runs kept), and a `reference-transaction` that refuses `prepared` ends with `fatal: in 'prepared' phase, update aborted by the reference-transaction hook` instead of `fatal: ref updates aborted by hook` (git still exits 128; the name and the code of the hook come from trace2, not from that line). The lock messages of git 2.56.1 are shorter after their first line (`Unable to create '<git dir>/index.lock': File exists.` is unchanged, and it is the only line read), and the hint lines of other commands name `git config set advice.<name> false`.

### hook-without-shebang

An executable hook with no `#!` line is run (by `sh`, through the kernel's ENOEXEC fallback in git): exit 0, the commit is made.

Hooks written for the case:

`pre-commit`:

```sh
echo "no shebang ran" >&2
```

```
git exit code: 0
standard output: ""
standard error: "no shebang ran\n"
head moved: yes
index changed: no
committed: s
trace: pre-commit=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

## Measured: what a hook leaves behind in the index and the work tree

The staged files are compared by the digest of `git ls-files --stage -z` (the content of the index entries), never by the bytes of `.git/index`: git rewrites that file before the first hook runs.

### pre-commit-stages-a-file-and-fails

The hook stages a new file with `git add c` and edits a tracked one, then fails. git does not restore the index: it is the real `.git/index` the hook sees (`GIT_INDEX_FILE=.git/index`), and the commit that failed has already written it. The staged files differ from what they were, and the work tree has a modified `b`.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo c > c; git add c; echo changed > b; exit 3
```

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: yes
trace: pre-commit=3
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### pre-commit-reformats-and-fails

The hook rewrites an already staged file and creates a new one, then fails. The staged entries are the same (the digest of `ls-files --stage -z` is identical: the hook changed the work tree, not the index), although `.git/index` was rewritten by git (new inode) before the hook ran. The status goes from `M  a` to `MM a` and shows `?? created`. Comparing the bytes of `.git/index` would be wrong; comparing `ls-files --stage -z` is right.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo "formatted by hook" > a; echo new > created; exit 1
```

- staged before the hooks: `a`, `s`

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: no
trace: pre-commit=1
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### pre-commit-stages-a-file-and-succeeds

What is committed can differ from what the view showed as staged: the hook staged `c` and `c` is in the commit. The trace2 lines include the session of the `git add` the hook started (`sid` = `<parent>/<child>`), between the hook's `child_start` and `child_exit`.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo c > c; git add c
```

```
git exit code: 0
standard output: ""
standard error: ""
head moved: yes
index changed: yes
committed: c, s
trace: pre-commit=0
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"version","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"exit","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"version","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"exit","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### commit-msg-rewrites-the-message

The message file git hands to `commit-msg` (`$1`, `.git/COMMIT_EDITMSG`) is writable by the hook and the commit carries what the hook wrote.

Hooks written for the case:

`commit-msg`:

```sh
#!/bin/sh
echo "rewritten by hook" > "$1"
```

```
git exit code: 0
standard output: ""
standard error: ""
head moved: yes
index changed: no
committed: s
message: "rewritten by hook"
trace: commit-msg=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

## Measured: what a hook prints



### all-six-hooks

The six hooks a commit runs, in the order git runs them. `post-index-change` runs first (git rewrites the index before anything else), `reference-transaction` runs **five** times on git 2.47.3 (`prepared`, `committed`, `aborted`, `prepared`, `committed`) and twice on 2.32.7 (`prepared`, `committed`). **A hook's standard output goes to git's standard error**: standard output stays empty, and the two streams of each hook are interleaved on standard error in the order they were written.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo "OUT-pre-commit"; echo "ERR-pre-commit" >&2
```

`prepare-commit-msg`:

```sh
#!/bin/sh
echo "OUT-prepare-commit-msg"; echo "ERR-prepare-commit-msg" >&2
```

`commit-msg`:

```sh
#!/bin/sh
echo "OUT-commit-msg"; echo "ERR-commit-msg" >&2
```

`post-commit`:

```sh
#!/bin/sh
echo "OUT-post-commit"; echo "ERR-post-commit" >&2
```

`reference-transaction`:

```sh
#!/bin/sh
echo "OUT-reference-transaction"; echo "ERR-reference-transaction" >&2
```

`post-index-change`:

```sh
#!/bin/sh
echo "OUT-post-index-change"; echo "ERR-post-index-change" >&2
```

```
git exit code: 0
standard output: ""
standard error: "OUT-post-index-change\nERR-post-index-change\nOUT-pre-commit\nERR-pre-commit\nOUT-prepare-commit-msg\nERR-prepare-commit-msg\nOUT-commit-msg\nERR-commit-msg\nOUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\nOUT-post-commit\nERR-post-commit\n"
head moved: yes
index changed: no
committed: s
trace: post-index-change=0, pre-commit=0, prepare-commit-msg=0, commit-msg=0, reference-transaction=0, reference-transaction=0, reference-transaction=0, reference-transaction=0, reference-transaction=0, post-commit=0
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"child_class":"hook","hook_name":"prepare-commit-msg","use_shell":false,"argv":[".git/hooks/prepare-commit-msg",".git/COMMIT_EDITMSG","message"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"child_class":"hook","hook_name":"commit-msg","use_shell":false,"argv":[".git/hooks/commit-msg",".git/COMMIT_EDITMSG"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":7,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":7,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":8,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":8,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":9,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":9,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"child_class":"hook","hook_name":"prepare-commit-msg","use_shell":false,"argv":[".git/hooks/prepare-commit-msg",".git/COMMIT_EDITMSG","message"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"child_class":"hook","hook_name":"commit-msg","use_shell":false,"argv":[".git/hooks/commit-msg",".git/COMMIT_EDITMSG"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"pid":<pid>,"code":0,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}
```

git 2.32.7 (raw run by hand, same hooks) **differs**:

```
stderr: "OUT-post-index-change\nERR-post-index-change\nOUT-pre-commit\nERR-pre-commit\nOUT-prepare-commit-msg\nERR-prepare-commit-msg\nOUT-commit-msg\nERR-commit-msg\nOUT-reference-transaction\nERR-reference-transaction\nOUT-reference-transaction\nERR-reference-transaction\nOUT-post-commit\nERR-post-commit\n"
trace: post-index-change=0, pre-commit=0, prepare-commit-msg=0, commit-msg=0, reference-transaction=0, reference-transaction=0, post-commit=0
```

### hook-output-with-escape-sequences-and-crlf

What a hook prints reaches standard error raw: the title sequence, the colour, the `\r\n` line ends are all there, nothing is stripped, converted or cut. Same for a hook that prints a few million bytes (see `hook-prints-three-megabytes`).

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
printf '\033]0;pwn\007\033[31mred\033[0m\r\nline2\r\n' >&2; exit 1
```

```
git exit code: 1
standard output: ""
standard error: "\x1b]0;pwn\a\x1b[31mred\x1b[0m\r\nline2\r\n"
head moved: no
index changed: no
trace: pre-commit=1
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

## Measured: what a hook sees



### glob-pathspec-in-a-hook

A hook that lists staged `.go` files with a glob sees `x.go` in a plain environment.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo "seen: [$(git diff --cached --name-only -- "*.go" | tr "\n" " ")]" >&2
```

- staged before the hooks: `x.go`

```
git exit code: 0
standard output: ""
standard error: "seen: [x.go ]\n"
head moved: yes
index changed: no
committed: x.go
trace: pre-commit=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### literal-pathspecs-blind-a-hook

With `GIT_LITERAL_PATHSPECS=1` in the environment (which the executor sets for every profile) the same glob matches nothing: the hook sees no file, prints `seen: []`, and **succeeds**. A lint hook would pass having checked nothing.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
echo "seen: [$(git diff --cached --name-only -- "*.go" | tr "\n" " ")]" >&2
```

- environment of the command: `GIT_LITERAL_PATHSPECS=1`
- staged before the hooks: `x.go`

```
git exit code: 0
standard output: ""
standard error: "seen: []\n"
head moved: yes
index changed: no
committed: x.go
trace: pre-commit=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### protocols-off-in-a-hook

With `GIT_ALLOW_PROTOCOL=none` (set by the executor for every profile but `Network`) a hook's own `git ls-remote https://...` is refused before any connection. Without the variable the same command tried to resolve the host (not replayed: it depends on the network).

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
git ls-remote https://example.invalid/x.git 2>&1 | head -1 >&2
```

- environment of the command: `GIT_ALLOW_PROTOCOL=none`

```
git exit code: 0
standard output: ""
standard error: "fatal: transport 'https' not allowed\n"
head moved: yes
index changed: no
committed: s
trace: pre-commit=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### hooks-path-relative-from-a-subdirectory

`core.hooksPath=hk` is resolved from the top of the work tree even when git is started in a subdirectory, and the hook runs with the top of the work tree as its working directory.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
[ -f .git/HEAD ] && echo "cwd is the top of the work tree" >&2
```

- configuration: `core.hooksPath=hk`
- git started with `-C sub` (a subdirectory of the work tree)

```
git exit code: 0
standard output: ""
standard error: "cwd is the top of the work tree\n"
head moved: yes
index changed: no
committed: s
trace: pre-commit=0
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

## Measured: what a hook can do to trace2



### hook-forges-a-line-in-the-trace

A hook sees `GIT_TRACE2_EVENT` in its environment and can append a line to the file: here a forged `child_exit` of another session. Git keeps writing its own lines after it. A reader of the file must keep only the lines of the first line's session and treat the content as information, never as a proof.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; exit 3
```

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: no
trace: pre-commit=3
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<other sid>","child_id":0,"code":0}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}
{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}
{"event":"child_exit","sid":"<other sid>","child_id":0,"code":0}
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

### hook-truncates-the-trace

A hook can also empty the file. Git appends (the file is opened in append mode), so what git writes afterwards is still there, but **everything before is gone**: the `version` line and the hook's own `child_start`. What is left is a `child_exit` with code 3 and no start, and an `exit`. The commit still failed with exit 1; the hook's name is lost.

Hooks written for the case:

`pre-commit`:

```sh
#!/bin/sh
printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; : > "$GIT_TRACE2_EVENT"; exit 3
```

```
git exit code: 1
standard output: ""
standard error: ""
head moved: no
index changed: no
trace: (no hook event)
```

**trace2 (git 2.47.3)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

**trace2 (git 2.32.7)**, the kept events (version, child_start, child_exit, exit), placeholders for the machine and the run:

```json
{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}
{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}
```

git 2.32.7 (raw run by hand, same hooks): identical exit code, outputs, HEAD, staged files and trace.

## Measured by hand, replayed by one test

### write-tree-rewrites-the-index

`git write-tree` is a write, not a read, and `git ls-files --stage` is a read: the plan reads the staged files with the second.

```
$ git ls-files --stage -z                      # inode of .git/index unchanged; post-index-change not run
$ git write-tree                               # exit 0
                                               # inode of .git/index CHANGED; post-index-change ran with "0 0"
$ touch .git/index.lock; git write-tree
fatal: Unable to create '<git dir>/index.lock': File exists.
(the usual lock text) exit code: 128
```

Replayed by `TestMeasuredHookWriteTreeRewritesTheIndex` (the inode is compared with `os.SameFile`).

### locks-held-during-the-hooks

A hook per name that lists the `*.lock` files under the git directory while it runs (`cd "$(git rev-parse --absolute-git-dir)" && find . -name '*.lock' | sort`). Measured on git 2.47.3:

```
post-index-change 0 0:
pre-commit :
prepare-commit-msg .git/COMMIT_EDITMSG message:
commit-msg .git/COMMIT_EDITMSG:
reference-transaction prepared: ./HEAD.lock ./refs/heads/main.lock
reference-transaction committed:
reference-transaction aborted: ./AUTO_MERGE.lock ./packed-refs.lock
reference-transaction prepared: ./AUTO_MERGE.lock ./packed-refs.lock
reference-transaction committed:
post-commit :
```

So **`index.lock` is never held while a hook runs**, and `pre-commit`, `prepare-commit-msg`, `commit-msg` and `post-commit` hold no lock at all; `reference-transaction` runs with the reference locks of the update it is part of. Replayed by `TestMeasuredHookLocksHeldDuringTheHooks`.

## Measured by hand, not replayed

These were run with a small helper (a Python program that starts `git commit` in its own session, waits for a marker the hook creates, and signals the whole process group), or need a terminal state, a size or a file outside the repository that a table row cannot hold. They are facts of the day, not tests; the termination of a hook and its children is covered by the existing `TestCancellingACommitStopsTheHookAndItsChildren`.

### group-killed-during-a-hook

The hook creates a marker and then sleeps (`reference-transaction` does so on `prepared`). The helper signals the process group of `git commit` when the marker exists. Result after the signal (the executor sends SIGTERM first and SIGKILL after two seconds):

| Signal | Hook | git exit | Lock files left | Commit made | Staged files |
|---|---|---|---|---|---|
| SIGTERM | pre-commit | -15 | none | no | `A  s` (unchanged) |
| SIGTERM | reference-transaction (`prepared`) | -15 | none | no | `A  s` |
| SIGTERM | post-commit | -15 | none | **yes** (HEAD moved) | clean |
| SIGKILL | pre-commit | -9 | none | no | `A  s` |
| SIGKILL | reference-transaction (`prepared`) | -9 | **`.git/HEAD.lock` and `.git/refs/heads/main.lock`** | no | `A  s` |
| SIGKILL | post-commit | -9 | none | **yes** | clean |

On git 2.32.7 only the SIGKILL during `reference-transaction` was run: the same two locks are left. A SIGTERM lets git remove its own locks; a SIGKILL during `reference-transaction` leaves the reference locks, which `gitlock.Probe` already looks for (`HEAD.lock`, `refs/heads/<branch>.lock`) and `index.lock` never appears in any of these cases.

### hook-has-no-controlling-terminal

A `pre-commit` that writes to `/dev/tty`, with git started under `setsid` and its input closed:

```
.git/hooks/pre-commit: 2: cannot create /dev/tty: No such device or address
exit code: 1
```

The text is the shell's (`dash` here), not git's. git exits 1 and nothing is committed. Not replayed: the test process may or may not have a controlling terminal.

### hook-prints-three-megabytes

A `pre-commit` that writes `ESC ] 0 ; pwn BEL`, a colour, two CRLF lines, 3 000 000 `x` and `\nlast line\n` on standard error, then exits 1: git exit code 1, **3 000 040 bytes on standard error, all raw** (the first bytes are the title sequence, the last are `last line\n`), nothing on standard output, no limit applied by git. Not replayed (size).

### hook-is-a-symbolic-link-outside-the-repository

`.git/hooks/pre-commit` is a symbolic link to an executable file outside the repository: it is run (`outside hook ran` on standard error, exit 0, commit made). A link is followed.

### hooks-path-with-a-tilde

`-c 'core.hooksPath=~/hk'` with `HOME` set: the `~` is expanded (`core.hooksPath` is a path-typed setting) and the hook in `$HOME/hk` runs. Exit 0.

### environment-of-a-hook

`env | grep -E '^(GIT_|HUSKY|LC_ALL|PWD)'` in a `pre-commit`, a command started with the environment above and nothing else of `GIT_*`:

```
GIT_AUTHOR_DATE=@1767225600 +0000
GIT_AUTHOR_EMAIL=t@e.x
GIT_AUTHOR_NAME=T
GIT_COMMITTER_DATE=2026-01-01T00:00:00Z
GIT_COMMITTER_EMAIL=t@e.x
GIT_COMMITTER_NAME=T
GIT_CONFIG_GLOBAL=/dev/null
GIT_CONFIG_SYSTEM=/dev/null
GIT_EDITOR=:
GIT_EXEC_PATH=/usr/lib/git-core
GIT_INDEX_FILE=.git/index
GIT_PREFIX=
GIT_TERMINAL_PROMPT=0
LC_ALL=C
PWD=<root of the work tree>
```

`GIT_EDITOR=:`, `GIT_INDEX_FILE=.git/index` and `GIT_PREFIX=` (empty, from the top) are git's own; `GIT_AUTHOR_DATE` was rewritten by git to its internal form. A `post-commit` sees the same `GIT_*` variables. With `GIT_TRACE2_EVENT` set by the caller the hook sees it too (the two `hook-*-the-trace` sections).

### trace2-file-in-a-missing-directory

`GIT_TRACE2_EVENT=<a path in a directory that does not exist>`: git commits, exits 0 and prints nothing about it.


## What differs from the plan

- **M11 (locks), refined.** The plan said no lock is held during a hook (true of `pre-commit`, `prepare-commit-msg`, `commit-msg` and `post-commit`, and `index.lock` is held during none). `reference-transaction` runs with `HEAD.lock` and `refs/heads/<branch>.lock` held (`prepared`) and a SIGKILL there leaves them (`group-killed-during-a-hook`); a SIGTERM leaves nothing.
- **trace2 on git 2.32.7 has `hook_name`** (and `child_class: "hook"`): the plan expected it probably absent and planned to read `argv[0]`. The fallback is not needed on the minimum; it stays only as a defence.
- **"git exits 1 whatever the code of the hook" holds for `pre-commit`, `prepare-commit-msg` and `commit-msg` only.** A `reference-transaction` that refuses `prepared` ends the commit with **128** and `fatal: ref updates aborted by hook` (a line of git's own that the classifier can read), and a `post-index-change` that fails is ignored (exit 0, commit made).
- **`reference-transaction` runs several times**: five times on 2.47.3, twice on 2.32.7. A list of hook runs holds the same name more than once; the one that failed is the one with a code, not the first of the name. The cap of 32 entries is far enough.
- **A skipped (not executable) hook has no trace2 event**, and `advice.ignoredHook=false` (local or global) makes git silent about it. The sentence "git skipped pre-commit" can come from the `hint:` lines of git when they are there and from the probe of the opening in every case; the trace cannot say it.
- **`exit 143` and a SIGTERM look the same in trace2** (code 143). Only git's own `died of signal 15` line tells them apart, as the plan already says; nothing in trace2 distinguishes a signal from an exit by code.
- **New failure class: a hook git cannot start.** A bad interpreter gives trace2 code **-1** (and pid -1), exit 1 and a line of git's whose words differ between versions (`cannot exec '<hook>'` on 2.47.3, `cannot run <hook>` on 2.32.7). The plan's `commit-hook-failed (exit <n>)` would have said "exit -1".
- **A hook can erase the start of its own trace** (`hook-truncates-the-trace`): the file then holds a `child_exit` with no `child_start`. The plan said a hook can lie about itself; it can also leave an exit with no name. A `child_exit` with no start is a failure of an unnamed hook, not a reason to ignore the failure.
- **The output of a hook is on git's standard error, all of it.** The plan's `SafeOutput(stderr+stdout)` is right but the standard output of a commit that ran hooks is empty (it holds git's own text only: the `nothing to commit` style lines of GG-32).
- **M7's text** is the shell's (`cannot create /dev/tty: ...` from dash), not `cannot open /dev/tty`.
- Everything else of M1 to M17 was confirmed as the plan wrote it: M1 (the index is not restored), M2 (write-tree rewrites the index and runs `post-index-change`), M3, M3b, M4 (the two `hint:` lines), M5, M6 (exit 0, commit made), M8 (a hook can add a file to the commit), M9 (a hook can rewrite the message), M10 (resolved from the top), M12 (raw, 3 000 040 bytes), M13, M14 (a link is followed), M15 (`GIT_LITERAL_PATHSPECS=1` blinds a glob; `GIT_ALLOW_PROTOCOL=none` refuses `https`), M16 (the digest of `ls-files --stage -z` is stable, the bytes of `.git/index` are not), M17 (no shebang: run).

## Not measured, and why

- **git 2.54 or later**: no such build here, so `hook.<name>.command` and `hook.<name>.event` were not run and trace2 for a configuration hook (its `hook_name`) is not known.
- **git 2.33 to 2.46**: only the two ends were run.
- **Windows, macOS, WSL2 on `/mnt/c`**: the writes are greyed there (D211); a hook as a file with no execute bit shows as executable on a `/mnt/c` mount without `metadata`.
- **Real tools** (husky, the `pre-commit` framework, lint-staged, Git LFS hooks): only shell scripts written for the case. What those tools source or execute behind the hook file is outside what the fingerprint can see.
- **A hook that calls `setsid` or daemonizes** (it leaves the process group the executor signals), and **a hook that runs longer than a minute**: only a `sleep` of 30 s was signalled.
- **A commit during a merge, a cherry-pick or a rebase with hooks** (GG-32 greys `N` there).
- **The `commit-msg` hook that rewrites the message to an empty one**, `prepare-commit-msg` with `commit.template`, `post-rewrite` and the hooks that belong to other commands (`pre-merge-commit`, `pre-push`: the first does not run for the `git commit` that concludes a merge, as `2026-12-12-commit.md` says).
- **The kill table on git 2.32.7** beyond the one SIGKILL during `reference-transaction`.
