# GG-36b — `enter` pops a stash entry DevDesk made (DEVDESK-937)

`enter` at the Stash level, on an entry of the view (record holds the SHA, stack holds it once), opens a
confirmation; `Apply` runs `stash apply -q <full SHA>` and, only when it exits 0, the guarded drop of GG-36a.
Out of scope: conflict resolution, `stash branch`, apply without drop, predicting conflicts (user, Q17).

## Measurements (git 2.47.3, scratch repos, `LC_ALL=C`)

| # | Case | Result |
|---|---|---|
| M1 | `stash apply --end-of-options <full SHA>` | works, exit 0; tracked and untracked restored. `stash drop <sha>` is refused (D247) but apply takes a SHA |
| M2 | a branch named exactly like the 40-hex SHA | the object wins (git warns `refname ... is ambiguous` on stderr), the entry is applied |
| M3 | `<sha>` of a commit that is not a stash | exit 128, `is not a stash-like commit` |
| M4 | `GIT_LITERAL_PATHSPECS=1` | no effect on apply: untracked files restored. **No env exception** (unlike push) |
| M5 | conflict, clean tree | exit 1, stderr empty, stdout `CONFLICT (content): Merge conflict in a` (also with `-q`); status: `UU a`, the non-conflicting changes **staged** (`M  b`), the untracked files **restored**; entry kept |
| M6 | `--index` on a conflict | exit 1, `Index was not unstashed.` → extra failure mode |
| M7 | without `--index` | staged modifications come back **unstaged**; staged new files stay **added** (`A  new`); with `--index`, staged stays staged |
| M8 | untracked file of the entry already exists (untracked or ignored) | exit 1, `<f> already exists, no checkout` / `could not restore untracked files from stash`; **tracked part applied anyway**, existing file untouched, entry kept → partial state |
| M9 | ignored file at a path the entry adds as **tracked** | exit 0 and the ignored file is **silently overwritten** (data loss) |
| M10 | unrelated dirty file / staged file elsewhere | git applies anyway (exit 0); overlapping dirty file: exit 1 `would be overwritten by merge`, nothing changed |
| M11 | merge in progress | exit 1, `could not write index` / `needs merge` |
| M12 | `rev-parse --verify --quiet <sha>^3^{tree}` | tree of the untracked part; exit 1 when the entry has none |

Consequences: apply by SHA (immune to rank moves); `-q` (no child `git status`, smaller output; conflict lines
still printed); no `--index` (Q1); refuse every local change before git (criterion 2, and M8/M10 make a dirty
tree a partial-apply risk); refuse ignored files in the way before git (M8, M9); conflict and failure
classes read from the status after the apply, never from git's text.

## Decisions (record as D248 in `docs/backlog.md`)

1. **One form**, closed in `gitexec`: `stash apply -q --end-of-options <40|64 lowercase hex>`. `--index` leaves
   the rule; `stash pop` leaves `rules.go` (no form of any profile). Drop stays D247's form.
2. **SHA is the identity at both steps**: `resolveStashEntry` (record + stack, once) right before the apply,
   and again right before the drop (rank `n` for `refs/stash@{n}`). The apply itself names the SHA.
3. **Local changes** = any row of the status (staged, unstaged, untracked, unmerged, a submodule whose commit
   moved), or a status cut at its cap. Ignored files and the dirty content of a submodule (`--ignore-submodules=dirty`,
   never touched by stash) are not. Known from the displayed status: `enter` is **greyed** (Rule 130); `recheck`
   compares the digest before git.
4. **Ignored files in the way** are refused before git: paths the entry adds relative to HEAD (`diff-tree HEAD
   <sha>`, status `A`) and the untracked paths (`ls-tree` of `^3`) that exist in the work tree, or whose parent
   exists as a non-directory. The tree is clean (3), so such a path is ignored.
5. **No prediction of conflicts** (Q17). Conflict = exit ≠ 0 and the status read after lists unmerged rows.
   Nothing is dropped, the record untouched.
6. **GX-4**: audit refuses a local `merge.<x>.driver` and a local `filter.*` (smudge) before any process. The
   user's own merge driver and filters (git-lfs) run (G): stash apply is the first `WriteLocal` form that merges
   content, so the table "By profile" gains a class *merge.<name>.driver of the user's files* (`WriteLocal` G).
   The LFS gate applies (`filesTouched[ActPop]` already true).
7. **Uninterruptible** once git starts (context `WithoutCancel`), `esc` says so at Warn.
8. Apply ok, drop not done → the view says the apply happened and the entry is kept; the footer keeps
   `Check the stash list for <SHA>` when the stack cannot confirm it is still there.

## Refusal codes and sentences (add to `internal/ui/gitgraph/refusal.go`, git-graph.md table ~line 491)

| Code | Level | Sentence |
|---|---|---|
| `stash-local-changes` | Warn | `Working tree has local changes: commit or stash them first` (greys `enter`) |
| `stash-ignored-in-way` | Warn | `Ignored files are in the way of this entry: <up to three files and the count of the rest> — move them first` (`FileList`, names drawable, cut at 80 cells) |
| `stash-apply-conflict` | Error | `Stash applied with conflicts: <files>; the entry was kept` |
| `stash-apply-failed-unchanged` | Error | `Stash was not applied — your files are unchanged; the entry was kept` (status read after: no row) |
| `stash-apply-failed-changed` | Error | `Stash did not apply completely — check your files; the entry was kept` (rows, no unmerged; or the status cannot be read) |
| `stash-applied-not-dropped` | Error | `Stash applied, but its entry was not dropped — check the stash list` |
| `stash-applied-dropped-other` | Error | `Stash applied, but another stash entry was dropped (<SHA>) — the entry was kept`; Keep `Dropped stash entry <SHA>` |
| `stash-applied-entry-gone` | Warn | `Stash applied; its entry had already left the stash list` (record forgets it) |

Reused: `stash-gone`, `repository-changed`, `check-failed`, `stash-memory-unread`, `bare-repository`,
`no-commit`, `operation-in-progress`, `lfs-not-installed`, `stash-record-not-updated` (success with a record
that could not be rewritten), lock and audit reasons. Success: Say `Applied and dropped stash entry <7 hex>`,
Info; Keep `Dropped stash entry <full SHA>` (`gitgraph.DroppedSentence`); log the full SHA at INFO.

## Steps

Parallel: 1, 2, 3. Then 4 (needs 3), 5 (needs 1–4), 6 (needs 5), 7 (with each step; closed last).

### 1. Executor form — `internal/gitexec/stash.go`, `rules.go`, `argv.go`

- `func checkStashApply(s Spec) error`: exactly one rev matching `^([0-9a-f]{40}|[0-9a-f]{64})$`, no path, no stdin.
  Rule: `"stash apply": rule(o("--quiet", "-q")).revs(1, 1)`; delete `"stash pop"`; dispatch in `validate`.
  Fix the comment of `checkStashRevision` (drop only).
- Tests (`stash_apply_test.go`): accepts 40 and 64 hex; refuses `refs/stash@{0}`, `stash@{0}`, 7 hex, uppercase,
  `--index`, `--force`, two revs, a path, stdin → `invalid`; `TestStashPopIsNoFormOfAnyProfile`; real repo: apply by
  SHA restores tracked + untracked (M1, M4) and the env keeps `GIT_LITERAL_PATHSPECS` (`TestOnlyStashPushRunsWithoutLiteralPathspecs`
  unchanged); a 40-hex branch named like the SHA still applies the entry (M2); conflict → `*ExitError` code 1, entry
  kept (M5); `TestStashApplyRunsNoHookOfTheRepository`; matrix rows `write-local/{post-index-change,core.fsmonitor,hook.<name>.command}/stash-apply`
  with the raw command as control.
- Done: `go test ./internal/gitexec` green; `TestTheRecursionOptionIsForcedWhereGitAcceptsIt` still green (`stash apply -h`).

### 2. Read the paths of an entry — `internal/gitread/stashpaths.go`

- `type StashPaths struct{ Added, Untracked []string; Truncated bool }`
- `func ReadStashPaths(ctx context.Context, repo, sha string) (StashPaths, error)` — Read profile, 2–3 commands:
  `diff-tree -r -z --raw --no-renames HEAD <sha>` (keep status `A`), `rev-parse --verify --quiet <sha>^3^{tree}`
  (exit 1 = no untracked part), `ls-tree -r -z --name-only --full-tree <tree>`. Names raw; an output at its cap sets
  `Truncated`. A SHA not matching the hex form is refused before any process.
- Tests: entry with a staged new file, a modification and an untracked folder → `Added=[new]`, `Untracked=[d/x]`;
  entry without untracked part → 2 commands, `Untracked` empty; hostile names (newline, leading `-`, quote, a file
  named `HEAD`); lowered cap → `Truncated`; joins the sweep that proves no read starts a program of the repository.

### 3. Pure decisions — `internal/ui/gitgraph/stash.go`, `refusal.go`, `actions.go`, `files.go`

- Codes and sentences of the table above: `ReasonStashLocalChanges`, `StashIgnoredInWay(paths []string, total int) Refusal`,
  `StashApplyConflict(paths []string, total int) Refusal`, `ReasonStashApplyFailedUnchanged/Changed`,
  `ReasonStashAppliedNotDropped`, `StashAppliedDroppedOther(sha string) Refusal`, `ReasonStashAppliedEntryGone`,
  `AppliedSentence(sha string) string`.
- `func InTheWay(paths []string, lstat func(rel string) (fs.FileMode, error)) (inWay []string, err error)`: a path in
  the way when it exists (any type), or one of its parents exists and is not a directory; `fs.ErrNotExist` is
  absent; any other error is returned; a non-local path (`filepath.IsLocal` false) is an error.
- `actionRuns[ActPop] = {WriteLocal "stash apply"}, {WriteLocal "stash drop"}`; `actionRefusals[ActPop]` = LFS,
  bare, no-commit, operation-in-progress, stash-local-changes, stash-ignored-in-way, stash-gone, stash-memory-unread,
  the six new outcome codes, stash-record-not-updated. Comment of `filesTouched` updated.
- Tests: exact sentences, 80-cell fit, names drawable and the SHA never cut; `InTheWay` (file exists, ignored folder
  exists for `d/x` → not in way, parent is a file, parent is a symlink, absent, lstat error, `../x`); declaration
  tests (`TestEveryWriteActionOfTheKeyTableDeclaresWhatItRuns`, help model test) green.

### 4. Key and confirmation — `internal/ui/gitgraph/gitview/stash_pop_confirm.go`, `level_stash.go`

- `func (m Model) popRefusal(s selection) (gitgraph.Refusal, bool)` — ONE reading for header, key and Precheck:
  writes (platform), bare, no row, record unread, foreign (`m.cell(keyEnter, s)`), no commit, operation in progress
  (`m.facts.State.Operation`), local changes (status read and ≥1 row or truncated). Status not read → lit.
  `popAvailability(s) shortcut.Availability`.
- `handlePopStash(a)` mirrors `handleDropStash`: frozen `stashTarget` (+ current branch and work tree), generation
  `stashPopGeneration`. `newStashPopModal(t, width, height) *components.ChoiceModal`: title
  `Apply and drop stash entry <7>?`; lines Message, Date, Branch, Worktree, SHA; when the record's work tree ≠ `m.repo`:
  `Made in another worktree: it will be applied in <current>`; when the branch differs:
  `Made on <b>: it will be applied on <current|detached HEAD>`; then `Staged changes come back unstaged; new files stay staged.`
  and `The entry is dropped only if it applies without conflict.` Button `Apply`; Cancel focused; `refitStashPop`.
- Tests: each greyed reason (untracked-only, staged-only, unmerged, moved submodule, truncated status, bare, unborn,
  rebase in progress, foreign, record unread) and the key set unchanged across states; status unread → lit;
  pressing a greyed `enter` posts the reason; modal lines; other worktree/branch lines (linked worktree harness);
  Cancel focused; stale answer and esc do nothing.

### 5. The write — `internal/ui/gitgraph/gitview/stash_pop.go` (+ refactor `stash_drop.go`)

- Extract from `runDrop` `func dropResolved(ctx, repo string, reads reader, t stashTarget) dropResult` (resolve, drop,
  read the line, forget) used by both drop and pop: no duplication.
- `func (m Model) popWrite(t stashTarget) Write`: `Op: ActPop`, `Refs: refs/stash`, `Touched: RereadEverything`,
  `Running: "Applying stash entry..."`, `Uninterruptible` + note `Applying a stash entry can't be interrupted once started`
  (Warns), `Precheck`: displayed, owned, `popRefusal`.
- `runPop(ctx, repo, reads, t, out)`: (1) `resolveStashEntry`; (2) `ReadStashPaths` + `InTheWay` over `Added ∪ Untracked`
  (Truncated or a read error → `check-failed`); (3) `ctx.Err()` → local step; `WithoutCancel`; (4) `stashRun(stash apply
  -q <sha>)`; on error: lock → machinery; else read status: unmerged → conflict; no row → failed-unchanged; else or read
  error → failed-changed; never drop; (5) success → `dropResolved`; map its outcome: target dropped → success (record
  failure → `stash-record-not-updated` Warn); gone → `applied-entry-gone`; other SHA → `applied-dropped-other`;
  failure → `applied-not-dropped` (+ keep `CheckStashSentence` if not read back).
- Tests (real repos, `stashRun` spied/wrapped, no `t.Parallel`): success restores the modification and the untracked
  file, entry gone from `stash list` and from `stashmem`; record write fails → Warn; conflict → Error sentence names
  the file, entry and record kept, no `stash drop` started; local changes → zero process; ignored file at a tracked-add
  path and at an untracked path → refused, ignored file intact; apply fails with nothing changed / with changes;
  drop fails after apply → `applied-not-dropped`, entry still listed; a foreign push between resolve and drop →
  `applied-dropped-other` with keep; entry dropped by another process after apply → `applied-entry-gone`; from a linked
  worktree the entry made in the main one is applied there; commands in order: `stash list`, `diff-tree`, `rev-parse`,
  `ls-tree`, `stash apply`, `stash list`, `stash drop`.

### 6. Sentinels and GX-4 — `gitview/stash_pop_sentinel_test.go`, `internal/ui/gitgraph/whatruns_test.go`

- `TestAPopRunsNoHookOfTheRepositoryThroughTheView`, `TestNoVectorRunsDuringAPopThroughTheView`,
  `TestALocalMergeDriverRefusesThePopAndNeverRuns`, `TestALocalSmudgeFilterRefusesThePopAndNeverRuns` (audit sentence,
  sentinel silent; raw `git stash apply` on an identical repo fires it), `TestTheUsersOwnMergeDriverRunsDuringAPop` (G),
  `TestAPopRoutedToLFSWithoutGitLFSIsRefused`.
- Row `Pop stash entry` of "By action": `stash apply` + `stash drop` (write-local), tests named, moved off pending;
  new "By profile" class for the user's merge driver.

### 7. Docs (same commits)

- `docs/architecture/git-graph.md`: section "Popping a stash entry (GG-36b)" after the drop (measurements M1–M12,
  steps, cost, written limits below); refusal table; key-table row 288 wording kept; "Not delivered here (GG-36b)"
  rewritten; What-runs rows.
- `docs/testing/git-view-actions.md`: "Tests and popping a stash entry". Help content of the git view. `docs/backlog.md`
  D248. `.claude/CLAUDE.md` git-graph row: `DEVDESK-937: enter at the Stash level pops an entry DevDesk made, D248`.
  User page under `docs-site/` if the git view has one.

## Written limits

(L1) Not atomic: between the checks (status digest, paths in the way) and git's locks another process can change
the tree; between the resolve and the drop another can move ranks (detected after, as D247). (L2) Measured on 2.47.3
only; 2.32 left to the weekly job. (L3) Writes greyed outside Linux/WSL2 (D211); case-insensitive file systems not
covered by `InTheWay`. (L4) A conflict leaves the non-conflicting changes staged (git's behaviour, M5); the view does
not unstage them.
