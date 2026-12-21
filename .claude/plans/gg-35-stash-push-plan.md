# GG-35: Stash with untracked files, entry identified by SHA

**Plane:** DEVDESK-924
**Decision:** D246
**Dependencies:** GG-10 (DEVDESK-914), GG-15 (DEVDESK-911), GX-4 (DEVDESK-902)
**Chained to:** GG-36a (DEVDESK-934), GG-36b (DEVDESK-937) -- plan backwards-compatible.

---

## Design

### SHA retrieval after `stash push`

The Write's `Run` function runs three git commands serially in the same goroutine:

1. Read `git rev-parse --verify -q refs/stash` (profile `Read`). Absent (non-zero exit) means the stack is empty; the answer is the pre-push head SHA.
2. Run `git stash push -u -m "devdesk <date> <branch>"` (profile `WriteLocal`). If git prints `"No local changes to save"` on stderr and exits 0: nothing was stashed (the tree was clean). Return success with zero SHA; the footer says nothing was stashed.
3. On success (tree was dirty, a stash entry was created): read `git reflog --format='%H %gs' -1 refs/stash --` (profile `Read`) to get the latest entry's SHA and subject line. The `--` delimiter prevents ambiguity when a file named `refs/stash` exists in the tree.
4. **Verify:** the SHA must differ from the pre-push head AND the reflog subject must end with our exact message `devdesk <date> <branch>` (git prefixes `On <branch>: ` to the stash message). If the SHA equals the pre-push head: the push created no entry (nothing was stashed). If the SHA differs but the subject does not end with our message: a foreign stash was pushed concurrently; do not record the SHA.
5. Record the entry (SHA, branch, worktree path) in stashmem ONLY when both checks pass.

**Why the verification matters.** Owning a foreign entry is what GG-36a exists to prevent: it would let the user drop an entry another tool created. The concurrent-push window is not "benign" -- it is the exact security boundary GG-36a enforces. The verification closes it.

**Rejected alternative -- `git stash create` + `git stash store`:** `create` does not accept `--include-untracked` (verified against git source), so it cannot express criterion 1. We would need to build the untracked-files commit ourselves, which is error-prone and drifts from git's own implementation.

**Rejected alternative -- trusting `stash@{0}` after push:** `stash@{0}` is a rank, not an identity. A concurrent push shifts the rank, so the entry at `@{0}` may not be ours. The message-based verification on the reflog subject avoids this race entirely.

### Memory: per-common-dir entry file

Stored under `~/.devdesk/data/git-stash/<key>.json` where `<key>` is the SHA-256 of the repository's common git directory (`gitread.RepoState.CommonDir`), hex-encoded. A linked worktree shares the common directory's stash stack, so its entry file is the same one.

**Format:** JSON array of objects, newest first:
```json
[{"sha":"abc123def456...","branch":"main","worktree":"/home/me/project"},{"sha":"789012abc345...","branch":"feat/x","worktree":"/home/me/project/.worktrees/feat/x"}]
```

Each object is an `Entry{SHA, Branch, Worktree string}`. The SHA identifies the stash entry. The branch comes from the view's head (`m.facts.Head.Branch`) at stash time -- empty for a detached HEAD. The worktree is the working directory root (the toplevel `gitread` answers, NOT the common dir). Both branch and worktree are stored raw (hostile text from the repository); consumers sanitise with `components.Printable` at display time. Validated: UTF-8, no NUL byte, each field <= 4096 bytes. Worktree is non-empty.

**Caps and limits:** `ReadOwned` refuses a file over 1 MiB. `AddOwned` keeps at most 500 entries, dropping the oldest. An old string-array-only file (from an unreleased format) is an error, never overwritten.

**The file is never a source of truth** for what is in the stash stack. GG-36a reads `git stash list` to resolve `stash@{N}` ranks and cross-references with the file's SHAs. A stale entry (SHA no longer on the stack) is harmless: GG-36a refuses the drop.

**Atomic write:** Write to a temporary file (`<key>.json.tmp.<pid>`) in the same directory, then `os.Rename`. On all platforms Go's `os.Rename` replaces the target (on Windows via `MoveFileEx` with `MOVEFILE_REPLACE_EXISTING` since Go 1.5). The directory is created with `0700` (the same discipline as the clusters kubeconfig directory).

**Concurrency between two DevDesk processes:** `os.Rename` is atomic per POSIX, but when two processes write concurrently the last rename wins -- the earlier writer's entries can be dropped. There is no lock. The failure direction is safe: a dropped entry becomes foreign to the view, and GG-36a/36b treat foreign entries as read-only (never popped, never dropped). The user can still access the entry through `git stash` directly.

**Rejected alternative -- JSONL, msgpack, flat file:** JSON is human-readable for debugging and costs nothing at these sizes (max 500 entries per file). A flat file saves no meaningful complexity.

**Rejected alternative -- keyed by repository path instead of common dir:** For a linked worktree, the stash stack is shared. Keying by the common dir naturally identifies the shared stack. The worktree path is stored per entry (criterion 5: "attached in the memory to the origin branch and worktree path").

### Confirmation

Before the write, a confirmation modal lists the files to be stashed. The counts come from the Changes level's data: staged + unstaged + untracked files. The list is derived from the existing `ChangeRow` items in `m.changes.Items()`. The confirmation text: `Stash <N> file(s), including <M> untracked?` where `<M>` is the count of untracked rows.

An ignored file is never in the status list (`.gitignore` keeps it out), so `-u` never stashes ignored files and `-a` is never used.

### "Nothing to stash" grey

`N` is greyed when the Changes level has zero files (staged, unstaged, and untracked all empty). This is a `scopeCell` refusal reading from the Changes table state, not a `Precheck` -- the Stash level itself may have entries from other tools, and `N` is available regardless of the selected stash row.

### Stash message format

`devdesk <date> <branch>` where `<date>` is `YYYY-MM-DD HH:MM` in UTC (the view's time, not git's) and `<branch>` is `components.Printable(m.facts.Head.Branch)` (hostile text made drawable; on a detached HEAD, the short commit SHA). The message is built as a Go string and passed to gitexec as an option argument (`-m`).

### GG-36a/36b interface

The memory file format (JSON array of `Entry` objects, newest first) gives GG-36a/36b everything they need:

- **GG-36a (list entries, drop only entries the view created):** Read the file to get the set of owned entries (SHA + branch + worktree). Compare SHAs with `git stash list --format='%H'` to determine which stash entries are DevDesk's. Resolve the current `stash@{N}` rank by finding the index of the SHA in the `stash list` output at action time (the SHA stays invariant; only the rank can shift). Drop by SHA: `git stash drop <sha>`, never by rank.
- **GG-36b (apply by SHA, guarded drop):** Apply by SHA: `git stash apply <sha>`. If apply succeeds, drop the SHA: `git stash drop <sha>`. On conflict, the entry is kept (git refuses the drop when the apply left the branch in a merge state). Remove the SHA from the file only after a successful drop. The confirmation names the branch and worktree from the memory entry.

---

## Ordered steps

Each step is independently testable and committable. Test first, then code. Tests use the `gitrepo` harness (`internal/testutil/gitrepo`).

### Step 1: `git stash push` through the executor -- gitexec profile and rules

**Package:** `internal/gitexec`

Add `"stash push"` (subcommand of `stash`) to the `WriteLocal` allowed subcommands in `rules.go`. Add sentinel profile tests in `internal/gitexec/stash_test.go` (the same pattern as `commit_test.go`, `branch_test.go`, etc.):

Tests to write:
- `TestStashPushRunsNoHookOfTheRepository` -- armed hooks of the `pre-commit` family and `reference-transaction`, the raw command as control.
- `TestProfilesNeutraliseTheVectorsTheyMean` -- add `write-local/core.fsmonitor/stash-push`, `write-local/hook.<name>.command/stash-push` entries.
- `TestNoVectorRunsDuringAStash` -- through the executor (not the view).
- `TestStashPushWithUntrackedIncludesThem` -- `-u` flag behaviour, raw command on two identical repos, shows the stash IS made with untracked files.
- `TestStashPushNeverForces` -- no `--force`, no `-a`.

**Also:** add `"reflog"` subcommand to the `Read` profile in `rules.go` for the SHA retrieval (step 3 will use it).

**Test command:** `go test ./internal/gitexec -run "Stash" -count=1`

**Docs:** Update `docs/architecture/git-graph.md` row for Stash changes (currently "pending (GG-35)") and the table of what runs.

---

### Step 2: Stash memory file -- store and load

**New file:** `internal/stashmem/memory.go`

Package `stashmem` under `internal/` (same flat convention as `internal/gitexec`, `internal/gitread`, `internal/gitaudit`). The memory is read/written from the view but backed by the filesystem, and GG-36a/36b will import it too. No import-guard test constrains new packages under `internal/`.

```go
// Entry is one stash entry DevDesk owns.
type Entry struct {
	SHA      string // 40 hex chars
	Branch   string // the branch at stash time; empty for detached HEAD
	Worktree string // the working directory root, never empty
}

// WriteOwned writes the list of owned stash entries for the common git directory.
// It replaces the file atomically.
func WriteOwned(commonDir string, entries []Entry) error

// ReadOwned reads the list of owned stash entries, newest first.
// Returns nil, nil when the file does not exist.
// Returns an error for a file > 1 MiB.
func ReadOwned(commonDir string) ([]Entry, error)

// AddOwned prepends an entry to the owned list for the common git directory.
// It reads the current list first, then writes atomically. Drops the oldest
// entry when the list exceeds 500 entries.
func AddOwned(commonDir string, entry Entry) error
```

Implementation details:
- The key is `sha256.Sum256([]byte(commonDir))` hex-encoded.
- File path: `<ConfigDir>/data/git-stash/<key>.json`
- `ConfigDir` is `config.ConfigDir()` (`~/.devdesk`).
- Data directory created with `os.MkdirAll(path, 0700)`.
- Atomic write: temp file + rename.
- JSON format: `[{"sha":"abc123...","branch":"main","worktree":"/home/..."}, ...]`, newest first.
- Validation: each field <= 4096 bytes, valid UTF-8, no NUL, worktree non-empty. SHA 40 hex chars.
- An old string-array file (future-proofing against an unreleased format) is an error, never overwritten.

**New file:** `internal/stashmem/memory_test.go`

Tests:
- `TestWriteAndRead` -- write a list, read it back, verify order.
- `TestAddPrepends` -- add to an existing list, verify the new entry is first.
- `TestReadMissingFileReturnsNil` -- no error, nil slice.
- `TestAtomicWriteDoesNotCorrupt` -- inject a rename failure (replace the rename with a function that returns an error), verify the original file is intact and `WriteOwned` returns an error.
- `TestConcurrentAddsFileIsAlwaysParseable` -- two goroutines adding concurrently, verify the file is always parseable JSON and holds at least one of the two entries (last writer wins; a dropped entry is safe).
- `TestValidationRejectsNUL` -- entry with embedded NUL rejected.
- `TestValidationRejectsOversized` -- field > 4096 bytes rejected.
- `TestValidationRejectsEmptyWorktree` -- empty worktree rejected.
- `TestCapDropsOldest` -- add 501 entries, verify 500 kept, oldest dropped.
- `TestReadRefusesLargeFile` -- file > 1 MiB returns an error.

All tests gated with `skip.OnWindows(t, reason)` where the filesystem or rename semantics differ (never a bare `runtime.GOOS` test). The concurrent test is not gated.

**Test command:** `go test ./internal/stashmem -count=1`

---

### Step 3: Stash write -- the `Write` struct and the `Run` function

**New file:** `internal/ui/gitgraph/gitview/stash.go`

The Write for `N` at the Stash level. Modeled on `commit.go`/`push.go`:

```go
// stashRun is the one start of git by `N` at the Stash level; a test counts it.
var stashRun = gitexec.Run

// stashWrite builds the Write for `N` at the Stash level.
func (m Model) stashWrite() Write { ... }
```

The `Run` function (three-command verification flow, see Design section above):
1. Read `git rev-parse --verify -q refs/stash` (profile `Read`) to capture the pre-push head. Absent = no stack yet.
2. Execute `git stash push -u -m "devdesk <date> <branch>"` (profile `WriteLocal`).
3. If git prints "No local changes to save" on stderr and exits 0: nothing was stashed. Return zero SHA.
4. If error: return the error (lock, disk full, etc.).
5. Read `git reflog --format='%H %gs' -1 refs/stash --` (profile `Read`) to get the latest entry's SHA and subject.
6. Parse the SHA (must be 40 hex chars; return `ErrUnexpectedOutput` otherwise).
7. Verify: SHA must differ from pre-push head AND the subject must end with our message `devdesk <date> <branch>` (git prefixes `On <branch>: `). If verification fails: return the SHA but do not record it; the outcome says `Stashed, but the entry is not recorded as DevDesk's` at Warn.
8. If verification passes: store the entry via `stashmem.AddOwned(commonDir, stashmem.Entry{SHA: sha, Branch: branch, Worktree: worktree})` where `branch` is the view's current head branch (empty for detached HEAD) and `worktree` is the working directory root (the toplevel `gitread` answers, NOT the common dir).
9. Return the SHA and success.

The `Write` struct fields:
- `Op: keymap.ActStash`
- `Touched: RereadEverything` (stash changes the status, the Changes level, and the stash list)
- `Running: "Stashing..."` (derived line)
- `Precheck: stashPrecheck` (re-checks platform and "nothing to stash" before numbering)
- `Run: runStash` (the function described above)
- For criterion 4 (injected failure): the `Run` function is a package-level variable (`stashRun`), so a test can replace it with a function that fails at a chosen point (after the push but before reflog, or after reflog but before memory write). This is the same pattern as `commitRun` and `pushRun`.

Outcome:
- Success (owned): `Done: "Stashed <N> file(s) — <short-sha>"` where `<short-sha>` is `abbrev7(sha)`.
- Success (verification failed, not owned): `Done: "Stashed, but the entry is not recorded as DevDesk's"` at level Warn. The push succeeded and the entry exists, but it is foreign (read-only for GG-36a/36b).
- Clean tree (nothing stashed): `Done: "Nothing to stash"` at level Info.
- Failure: the registry sentence (the classification machinery handles it).

**Tests in `internal/ui/gitgraph/gitview/stash_test.go`:**

- `TestStashRunsNoHookOfTheRepository` -- armed traps, through the view.
- `TestNoVectorRunsDuringAStash` -- every vector the executor neutralises.
- `TestStashStoresUntrackedFiles` -- repo with staged + unstaged + untracked, push, verify tree is clean, untracked file gone.
- `TestStashNeverIncludesIgnoredFiles` -- repo with ignored files that match a tracked pattern, push, verify ignored files stay.
- `TestStashSHAIsStoredAndSurvivesReread` -- push, verify SHA is in the memory file, close and reopen the view, verify SHA is still there.
- `TestStashPushSucceedsButRecordingFailsTreeNotUnchanged` (criterion 4) -- inject a failure via the `stashRun` seam: the `stash push` succeeds (the real git creates the entry), but the subsequent reflog read or `stashmem.AddOwned` fails. Verify: the tree is NOT unchanged (the stash was made), the untracked file IS in the stash entry (`git stash show --include-untracked` or `git ls-tree stash@{0}^3`), the footer says `Stashed, but the entry is not recorded as DevDesk's` at Warn, and the entry appears in the Stash list as foreign (not DevDesk's).
- `TestStashPushFailsLeavesTreeUnchangedAndNoFileLost` (criterion 4, push failure) -- inject a failure at the `stash push` itself (lock, disk full). Verify: the tree is re-read, the footer says whether the tree is unchanged, and the untracked file is still present on disk (not deleted without a matching entry).
- `TestStashForeignEntryBetweenPreReadAndPostReadNotRecorded` (verification test) -- inject via `stashRun` a scenario where the pre-push head is A, the push creates B, but between the push and the reflog read a foreign stash C is inserted (the reflog returns C instead of B). Verify: the SHA is NOT recorded (subject does not match our message; or, if C happens to have the same subject, the test injects a different message), the footer says the entry is not recorded.
- `TestStashSameSHAAsPreReadNotRecorded` (verification test) -- inject a scenario where the push succeeds but the reflog head SHA equals the pre-push head (no new entry). Verify: nothing is recorded, "Nothing to stash".
- `TestStashMessageMismatchNotRecorded` (verification test) -- inject a scenario where the push succeeds but the reflog subject does not end with our exact message. Verify: SHA not recorded, entry is foreign.
- `TestStashOnWorktreeStoresBranchAndWorktree` (criterion 5) -- create a linked worktree via `gitrepo.Worktree`, stash from it. Verify the entry is in the common dir's memory file (not the worktree's); the `Branch` field matches the view's head; the `Worktree` field is the linked worktree's toplevel (not the main checkout).
- `TestStashWithCleanTreeGreyed` -- no changes anywhere, verify `N` is greyed with "Nothing to stash".
- `TestStashConfirmationListsFiles` -- verify the confirmation text includes the file list and counts.
- `TestStashConfirmationCountsUntrackedSeparately` -- verify `including M untracked` counts only untracked files.
- `TestStashOnEmptyRepoGreyed` -- empty or unborn repo, no files.

**Test command:** `go test ./internal/ui/gitgraph/gitview -run "Stash" -count=1`

---

### Step 4: Stash availability and refusal -- header, key, and precheck

**Files touched:** `internal/ui/gitgraph/gitview/availability.go` (or a new `stash.go` section)

Add `stashAvailability()` reading from the model: the platform refusal (writes greyed outside Linux/WSL2), then check whether the Changes level has any file to stash.

```go
func (m Model) stashAvailability() shortcut.Availability {
    if a, ok := m.writesRefusal(); ok {
        return a.Availability()
    }
    // Count staged, unstaged, and untracked files from the Changes level.
    if m.nothingToStash() {
        return shortcut.Unavailable("Nothing to stash")
    }
    return shortcut.Availability{}
}

func (m Model) nothingToStash() bool {
    for _, r := range m.changes.Items() {
        if !r.all && (r.Area == areaStaged || r.Area == areaUnstaged || r.Area == areaUntracked) {
            return false
        }
    }
    return true
}
```

Wire `stashAvailability` into `GetShortcuts()` for the Stash level. The key entry for `N`/`ActStash` reads it.

**File:** `internal/ui/gitgraph/gitview/update.go` -- add the `N` key handler at the Stash level:

```go
case keymap.GitStash:
    if key == keymap.New {
        a := m.stashAvailability()
        if !a.Enabled() {
            return m, shortcut.Unavailable(a.Reason).Post(&m.footer)
        }
        // Open confirmation, then start write.
        return m.openStashConfirm()
    }
```

**Tests:** in `stash_test.go`:
- `TestNIsGreyedWhenNothingToStash` -- verify shortcut availability.
- `TestNIsGreyedOutsideLinuxAndWSL2` -- platform test.
- `TestStashLevelHelpShowsN` -- the model test of the Stash level's help already lists the keys; update the test to verify `N` is shown with its disabled state per the number of changed files.

---

### Step 5: Stash confirmation modal

**File:** `internal/ui/gitgraph/gitview/stash.go`

A confirmation modal that lists the files and the untracked count. The pattern follows `stage_all.go`'s `stageAllConfirm` (a confirmation with a file list that is frozen when the modal opens, compared at start time with the current state).

```go
type stashConfirm struct {
    files       []string          // drawable file paths
    staged      int
    unstaged    int
    untracked   int
    total       int
    modal       *components.ConfirmModal
    frozenPaths []string          // the paths as they were when the modal opened
}
```

The confirmation text:
```
Stash 12 file(s), including 3 untracked?

Changes:
  M  src/main.go
  ?? new-file.txt
  A  staged-file.go
  ... (scrollable list)
```

The modal opens with `No` focused. On `Yes`, it starts the write via `m.startWrite(m.stashWrite())`. Before starting, it re-reads the status to compare with `frozenPaths`: if the tree changed (files added, removed, or modified), the write is refused with `ReasonRepositoryChanged`.

The file list is built from `m.changes.Items()` (the same data that feeds the Changes level). Each entry is `components.Printable(path)` for hostile-text safety. The list is truncated if longer than ~20 lines (viewport constraint). It scrolls with `↑↓` inside the modal.

**GG-9 table row:** "Stash changes" moves from pending to delivered. The row in the keymap table already exists (line 441 of `internal/ui/keymap/gitgraph.go`). Add sentinel test entries declared in the `TestTheDocumentSaysWhatEveryWriteActionRuns` naming mechanism.

**Test command:** `go test ./internal/ui/gitgraph/gitview -run "Stash" -count=1`

---

### Step 6: Post-stash re-read and footer

**File:** `internal/ui/gitgraph/gitview/stash.go`

After the stash Write completes (outcome `OutcomeDone`), the view re-reads everything (`Touched: RereadEverything`). This updates the Changes level (now empty), the Stash level (new entry appears), and the status.

The new stash entry in the Stash level must be recognizable as DevDesk's: when rendering the Stash list, compare each entry's `Commit` SHA with the owned SHAs from memory, and mark the row. GG-36a will use this mark to grey `D` and `enter` on foreign entries.

The footer says `Stashed 12 file(s) — abc1234` (the `Done` field) for a few seconds.

**Tests:**
- `TestStashUpdatesChangesAndStashLevels` -- after `N`, verify Changes is empty and Stash has a new entry.
- `TestStashFooterShowsShortSHA` -- verify the Done sentence includes the abbreviated SHA.
- `TestStashEntryIsMarkedAsOurs` -- verify the newly created entry is recognized as DevDesk's in the stash row rendering.

---

### Step 7: Integration -- host platform guard and final wiring

**Files touched:** `internal/ui/gitgraph/gitview/update.go`, `internal/ui/gitgraph/gitview/availability.go`

Wire everything together:
- The `N` key at the Stash level calls `stashAvailability()` then `openStashConfirm()`.
- The confirmation's `Yes` path calls `m.startWrite(m.stashWrite())`.
- The `GitOpResultMsg` handler settles the operation.
- The `Precheck` refuses when the status changed between confirmation open and write start.

**Test command:** `go test ./internal/ui/gitgraph/gitview -count=1`

**Model test of the Stash level help:** Update `TestModelHelpForTheStashLevel` (or the equivalent test name in `model_test.go`). If this test does not yet exist, create it following the pattern of `TestModelHelpForTheChangesLevel`. It verifies the shortcuts list for the Stash level includes `N` with the correct disabled state.

**GG-9 table row:** Update `internal/ui/gitgraph/gitview` to declare the sentinel tests that the doc table requires. Add the stash row to `TestTheDocumentSaysWhatEveryWriteActionRuns` and `TestAPendingRowNamesTheStoryThatOwesItsTests` by adding the sentinel test references.

---

### Step 8: Windows and platform considerations

**Writes are greyed outside Linux and WSL2 (D211).** No `N` key test can go through the view on Windows or macOS. Tests for the push itself are at the gitexec level only, with platform gating via `internal/testutil/skip` (never a bare `runtime.GOOS` test).

- **Windows locked untracked files (criterion 6 of the story):** `git stash push -u` fails on a locked file. Test at the gitexec level: `TestStashPushLockedFileOnWindows` (gated following the repo's platform-gating convention via `internal/testutil/skip`) -- create a file, lock it via `os.OpenFile` with exclusive access, run `git stash push -u` through the executor, verify it fails and the file still exists.
- **Windows paths > 260 chars (criterion 6):** `git stash push` on such paths may fail with `Filename too long`. Test at the gitexec level: `TestStashPushLongPathOnWindows`, same gating pattern.
- **GG-9 table row:** The "Stash changes" row says greyed outside Linux/WSL2. The Windows behaviour of `git stash push` with locked and long-path files is named as unverified until D211 ungreys writes on Windows; the gitexec tests above document the known behaviour.

**Platform writes guard:** `N` is greyed outside Linux and WSL2 by `m.writesRefusal()` (the existing platform guard that greys every write action). No change needed.

---

### Step 9: Docs and decision

**Docs to update:**
- `docs/architecture/git-graph.md`:
  - Row 287 ("pending (GG-35)"): update to delivered with sentinel test references.
  - Row 1281 ("Stash changes"): move from pending to delivered.
  - The `reflog` entry in the Read subcommand list (new form).
  - The `noFilterForms` count/list: verify `stash push` does not need adding (it runs no filter driver).
  - The `GIT_LITERAL_PATHSPECS` exception for `stash push`: document that untracked files stay in the tree and are never pathspecs, so `--` is not needed for them; the stash push passes no paths.
  - Removal of `--keep-index`/`-k`/`--no-keep-index` from the `stash push` closed-list options: the story never uses `--keep-index`.
- `docs/testing/git-view-actions.md`: Add "Tests and stash push (DEVDESK-924, GG-35)" section with the guard/limit notes and the list of sentinel tests.
- `docs/backlog.md`: Add D246 entry documenting the memory storage design decision (format as `[]Entry{SHA, Branch, Worktree}`, location, atomic write, common-dir keying, caps: 500 entries / 1 MiB read limit).
- `docs-site/docs/reference/git-view.md` (if it exists): Add `N` at the Stash level to the keybinding table.

**Additional tests added by step 1:**
- `checkStashPush` refusals in the executor: no `--keep-index`, no `-k`, no `--no-keep-index`, no `--all`/`-a`.
- No env leak to `stash pop`, `apply`, `drop`, `list` (the executor already guards these, but the tests pins it).
- Hostile messages in stash reflog entries: a branch name with `\n`, `\x00`, or emoji in the stash message is stored and parsed correctly.

---

## Risks

1. **SHA verification (mitigated):** The three-command verification flow (pre-push head read, push, reflog subject check) eliminates the race entirely. The only remaining risk is a git failure between the push and the reflog read (e.g. disk full on the reflog write): the push succeeded but the verification cannot confirm. In that case the entry is NOT recorded (foreign, read-only), which is the safe direction.

2. **Windows locked files (medium):** `git stash push -u` on a locked untracked file may behave differently depending on the git version and the lock mechanism. The gitexec-level test documents the known behaviour. The criterion 4 push-failure test proves no untracked file is deleted without a matching entry.

3. **Concurrent stashmem writes (low):** Two DevDesk processes writing the same file concurrently: last rename wins, a SHA can be dropped. The failure direction is safe -- the dropped SHA becomes foreign, therefore read-only for GG-36a/36b. The file is a cache; GG-36a cross-references with `git stash list`.

4. **Stash message hostile text:** The branch name and date come from the repository and are hostile text. They go through `components.Printable` before being placed in the stash message. The message is then passed to gitexec as an option (`-m`), which handles quoting internally.

5. **Git 2.32 minimum not yet verified for new argv shapes:** The weekly `Git 2.32 (minimum)` CI job has not been run against the new `stash push`, `reflog`, and `rev-parse` invocation shapes. Commands to verify locally: `mise run test-git-minimum` if the minimum git build is available, else rely on CI after the PR opens. The risk is that `git stash push -u` or `git reflog --format='%H %gs'` may differ on git 2.32 (the minimum floor). The git-platforms CI jobs run as non-required (D211) and a failure blocks the ungreying of writes on that platform, not a merge.

## Windows/macOS behaviour

- **Linux:** Full support. Writes are allowed.
- **WSL2:** Full support. Writes are allowed (the platform guard uses the same WSL2 detection as every other write).
- **macOS:** Writes are greyed (`m.writesRefusal()` returns the platform refusal). The Stash level is still displayed and `N` is shown greyed with the platform reason.
- **Native Windows:** Writes are greyed. `N` is greyed. The Stash level displays correctly (a read-only list).

## macOS note

macOS writes are greyed because DevDesk has not been tested on macOS for write operations. The git stack is unchanged on macOS (stash works the same way), so the feature could be ungreyed there by removing the platform guard, but that is a separate decision (D211, "writes greyed outside Linux and WSL2").

---

## BLOCKING QUESTIONS

None remaining. Q1 (SHA retrieval) and Q2 (confirmation detail) were resolved by user direction: the plan now uses the three-command verification flow with pre-push head read and reflog subject matching; the confirmation shows a capped scrollable file list.
