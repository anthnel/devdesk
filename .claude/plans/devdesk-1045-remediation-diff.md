# DEVDESK-1045 (§3.103) — The Remediation diff opens in the git view's diff viewer

One PR, branch `feat/devdesk-1045-remediation-diff`. Builds on GG-19 (`KindDiff`, `Annotated`, `Cancellable`,
`viewer.Visible`), GG-40 (two columns, `internal/diffview`), GG-42 (`a`, `viewer.Expandable`) and GG-43 /
DEVDESK-1046 (windowed pane, sideways scroll, `viewer.HeaderFoldable`, D258), all on main.

Scope (user decisions): only the viewer opened by `enter` on the Remediation tab of `:sec`. The document keeps its
name `diff · base image bumps`. Out of scope: writing from the viewer, the two confirmation modals, wiring `a`,
running git, changing `patch.Rewrite` or `patch.Diff`, refactoring the git view.

## Today

`enter` (`internal/ui/security/remediation.go:540`) → `showRemediationDiff` (`remediation_write.go:205`) →
`uiviewer.OpenRequestMsg{Source: remediationDiffSource{...}}`. The source is a value type, `Kind() = KindPlain`,
`Load()` concatenates `patch.Diff(file, content, edits)` per file: `--- f`, `+++ f`, `@@ line N @@`, `-`/`+` lines,
no context, CR dropped. The two modals (`confirmationText` for the base images, `misconfigChangeOf` →
`changeLines` for Misconfigurations and the `:sec` detail) read `patch.Diff`; nothing there changes.

## Decisions taken in this plan

**D1 — Real hunks come from a second, separate function of `internal/patch`, not from an adapter.**
`patch.Unified(name, content, edits)` is computed from the same `normalize` + `Rewrite` as `Diff` and `Rewrite`,
so what the viewer shows is the write that `ctrl+o` would make. Rejected: an adapter in `internal/ui/security`
that re-reads the file and turns `patch.Diff`'s text into hunks. It would parse a format that is not meant to be
parsed (`patch.Diff` trims identical edge lines and prints only the old line number; a removed line `-- x` reads
`--- x`), put a hunk engine under `internal/ui/security` (what criterion 12 forbids), and need a second read of
the file. `patch.Diff` is **not touched, not refactored** (criterion 7 is then held by construction, and pinned
by a golden test); the two functions share `normalize`, `Rewrite` and `countNewlines` only.

**D2 — The context is computed in `internal/patch` (`UnifiedContext = 3`), pure, no I/O, no UI.** `patch` already
owns "what the user is shown before agreeing to a write". The source in `internal/ui/security` only reads the
files, concatenates, caps, neutralises, annotates.

**D3 — The cap is the git view's, applied by the source.** `viewer.BoundDiff` (new, `internal/viewer/bound.go`)
cuts a text at N bytes / N lines on a whole line, the same algorithm as `gitread.boundDiff`; a test in
`internal/gitread` holds the two equal on a corpus (the git read path itself is not changed). The values are
`gitread.MaxDiffLines` (20 000) and `gitread.MaxDiffBytes` (1 MiB), repeated in `internal/ui/security` and held
equal by a test that imports `gitread` from a `_test.go` only: the production code of the Remediation diff
imports nothing of git.

**D4 — The source declares the file headers `FileHeadersPerFile`, even for one file.** The document name does not
name the file (user decision: `diff · base image bumps`), so the separator row (`Dockerfile`, `svc/Dockerfile`) is
what says which file is shown. The git view does the same for an all-files diff of a commit with one file.

**D5 — `a` is offered on every diff, greyed on one that is not `viewer.Expandable`.** Reason
`Whole file view is not available for this diff` (new constant `reasonNoWholeFile` in
`internal/ui/viewer/diff.go`). A document that is not a diff keeps today's behaviour (not offered, `a` says
`Only a diff read from the repository can show its whole file`). Today the only `KindDiff` producer is
`gitview.DiffSource`, which is `Expandable`: the git view does not change. Rule 130: the set of keys of a diff no
longer depends on the source.

**D6 — `ctrl+r` on a diff keeps the line at the top of the pane when it still exists** (`topDocLine` before the
read, `restoreTop` after it; the sideways offset is already kept and bounded by `paint`). **This applies to every
diff, the git view's included: see Question 1.** A log, a JSON, a followed document keep today's landing
(`TestStoppingFollowRestoresTheTopOnReload` stays green).

**Hypotheses (details with no consequence beyond the screen, the most prudent option chosen):**

- H1. CR is kept in the lines of `patch.Unified` (unlike `patch.Diff`): `viewer.Visible` then draws `␍` at the end
  of each line of a CRLF Dockerfile, exactly as the git view does for a CRLF file.
- H2. A side whose last line has no line feed gets git's `\ No newline at end of file` after it. It is a line of
  the unified format (as `@@` is), not a line invented by DevDesk; `diffview.Parse` places it.
- H3. A rewrite with no change (or a selection with no editable stage) gives an **empty** document and the footer
  note `No changes`: criterion 2 allows no line other than the file's and the headers', and git prints nothing for
  an unchanged file. The viewer opens (not refused, no error), `esc` comes back.
- H4. No refusal on the size of the Dockerfile: discovery and `ctrl+o` read it whole already (`os.ReadFile`); the
  diff text is capped (D3) and `patch.Unified` is linear (no LCS), so a file of several MB does not freeze.
- H5. A path is written as git writes it with `core.quotePath=true`: `a/<path>` as is when it holds only printable
  ASCII other than `"` and `\`, otherwise C-quoted with `strconv.Quote` (which `diffview.unquote` reads back).
- H6. A failed read keeps today's footer (`Failed to open — check logs`) and log line: no new sentence.

## Steps

Steps 1, 2 and 3 are independent and can run in parallel. Step 4 needs 1 and 2 (and 3 for one assertion on
`a`). Steps 5 and 6 need 4. Step 7 closes.

Targeted commands use `-race` where Cmds are involved; `mise run lint` and `mise run test-race` before the PR.

---

### Step 1 — `patch.Unified`: real hunks with three lines of context (criteria 2, 7)

**Files.** New `internal/patch/unified.go`, new `internal/patch/unified_test.go`, new
`internal/patch/unified_fuzz_test.go`; `internal/patch/rewrite_test.go` gets a golden test of `Diff`.
`rewrite.go` is not edited.

**Interface.**

```go
// UnifiedContext is the number of unchanged lines shown around a change, git's default.
const UnifiedContext = 3

// Unified is the change the edits make to content, as git diff would print it for one file:
// `diff --git a/<name> b/<name>`, `--- a/<name>`, `+++ b/<name>`, then hunks `@@ -a,b +c,d @@` with
// UnifiedContext lines of context. Two changes with 2*UnifiedContext unchanged lines or fewer between
// them are one hunk. It is computed from the same normalize and Rewrite as Rewrite and Diff, so it
// shows exactly what a write would do. An edit set that changes nothing gives "" (no header). The
// lines are the file's bytes (a CR is kept); a side whose last line has no line feed is followed by
// `\ No newline at end of file`. Errors are Rewrite's (ErrConflict, a span outside the file, a file
// that changed).
func Unified(name string, content []byte, edits []Edit) (string, error)
```

**Algorithm (for the coder; linear in the size of the file).**

1. `normalized, err := normalize(content, edits)`; `rewritten, err := Rewrite(content, edits)`.
2. Cut `content` and `rewritten` into lines **that keep their `\n`** (the last one may lack it): equality then
   includes the end of line, so `x` and `x\n` differ (no lost change of EOL). A trailing empty element is not a
   line.
3. For each normalized edit, its old line range `[countNewlines(content[:Start]), countNewlines(content[:End])]`
   (clamped to the last line). Merge edits whose ranges overlap or touch into blocks; a block carries the sum of
   `strings.Count(New,"\n") - strings.Count(Old,"\n")` of its edits. The new range is the old one shifted by the
   deltas of the blocks before it, extended by its own delta.
4. In each block, drop the lines the two sides share at the start and at the end (the `Diff` rule). A block left
   empty on both sides is no change.
5. Group the changes into hunks: a hunk spans `[first.oldStart-3, last.oldEnd+3)` clamped to the file; the next
   change joins when `next.oldStart - cur.oldEnd <= 6`. Lines between changes are context, read from the old side.
6. Header numbers: start = index+1, or index when the count is 0 (`@@ -0,0 +1 @@` for a first line inserted in an
   empty file); a count of 1 is omitted (`-3` and not `-3,1`), as git does.
7. Emit lines with their `\n` stripped, prefixed `' '`, `'-'`, `'+'`; after the line that is the last of a side and
   lacks a line feed, `\ No newline at end of file` (once after a context line, since both sides share it).
8. Paths: `quotePath("a/"+name)`, `quotePath("b/"+name)` (H5).

**Tests (written first; table-driven).** `go test -race ./internal/patch`

| Input | Expected |
|---|---|
| 20-line file, one edit on line 10 | `@@ -7,7 +7,7 @@`, lines 7-9 context, `-`10, `+`10, lines 11-13 context; nothing else after the three header lines |
| edit on line 1 | `@@ -1,4 +1,4 @@` (no context above) |
| edit on the last line of a file ending in `\n` | 3 context lines above, none below |
| two edits with 6 unchanged lines between | exactly one `@@` |
| two edits with 7 unchanged lines between | exactly two `@@` |
| two edits on the same line (two spans) | one `-` and one `+` line holding both changes |
| an insertion of two lines (`Old: ""`, `New: "A\nB\n"` at a line start) | counts differ (`-a,6 +a,8`), only `+` lines inside |
| a deletion of a line | only `-` inside, counts differ |
| empty file + insertion | `@@ -0,0 +1 @@` |
| last line without `\n`, changed | `-x`, `\ No newline at end of file`, `+y`, `\ No newline at end of file` |
| last line without `\n`, context only | one marker after the context line |
| a change that only adds the final line feed | `-x`, marker, `+x` (the EOL change is not lost) |
| CRLF file | the `-`/`+`/context lines end in `\r` (H1) |
| edits with `New == Old` | `""` |
| same span, different text | `errors.Is(err, ErrConflict)` |
| a span whose bytes changed | the error of `Rewrite` ("the file changed") |
| name `svc/Dockerfile`; `x y/Dockerfile`; `a"b`; `tab\tname`; `é/Dockerfile` | first two plain, the others C-quoted |

Properties (also in `FuzzUnifiedAppliesBack`, seeds = the table):

- `applyUnified(content, out) == Rewrite(content, edits)` (a test-only applier in `unified_test.go`, which reads
  the counts of each `@@` and checks every context and `-` line against `content`).
- `diffview.Parse(out)` has no row of an unknown kind, and `diffview.Headers` returns exactly one header whose
  `Path` is `name` and whose `FirstHunk` is the first `@@` (`internal/patch` imports `diffview` from tests only).
- every line of `out` is one of the three header lines, a `@@` line, a marker line, or `' '|'-'|'+'` + a line of
  `content` or of the rewritten content.

Criterion 7, pinned before anything else: `TestDiffOutputIsUnchanged` in `rewrite_test.go`, a golden table of
`patch.Diff` outputs (the two cases already in `rewrite_test.go`, an insertion, CRLF, two edits) — it passes on
main before this step and after it.

**Done when** the table, the properties and the fuzz seeds pass, `go test -fuzz=FuzzUnifiedAppliesBack
-fuzztime=60s ./internal/patch` finds nothing, and `rewrite.go` has no diff.

---

### Step 2 — `viewer.BoundDiff`: the git view's cap, outside git (criterion 11)

**Files.** New `internal/viewer/bound.go`, `internal/viewer/bound_test.go`; new
`internal/gitread/bound_agree_test.go` (package `gitread`, internal test).

**Interface.**

```go
// BoundDiff cuts the text of a diff at maxBytes and maxLines, on a whole line (a text with no line feed
// is cut at the last whole character), and counts the lines it kept. cut says something was dropped.
// It is the cut the git view's reads make (gitread), for a diff that does not come from git.
func BoundDiff(text string, maxBytes, maxLines int) (out string, lines int, cut bool)
```

**Tests.** `go test -race ./internal/viewer ./internal/gitread -run 'Bound'`

- under both caps → unchanged, `cut == false`, lines counted (a last line with no `\n` counts).
- over `maxLines` → exactly `maxLines` lines, ends in `\n`, `cut`.
- over `maxBytes` → `len(out) <= maxBytes`, ends on a whole line, `cut`.
- one line over `maxBytes` with multi-byte characters → no half character, valid UTF-8.
- `TestBoundDiffAgreesWithTheGitReadCut` (gitread): for a corpus of texts and caps, `boundDiff(text, b, l, false)`
  gives the same `Text`, `Lines` and `Truncated` as `viewer.BoundDiff(text, b, l)`.

**Done when** both packages pass; `internal/gitread/diff.go` is not edited.

---

### Step 3 — The viewer: `a` greyed on a diff that has no whole file, `ctrl+r` keeps the line (criteria 4, 5)

**Files.** `internal/ui/viewer/diff.go`, `view.go` (shortcuts and help), `update.go` (`reload`,
`handleDocumentLoaded`), `model.go` (one field); tests in `diff_whole_test.go` (amended),
new `internal/ui/viewer/reload_diff_test.go`.

**Changes.**

- `diff.go`: `reasonNoWholeFile = "Whole file view is not available for this diff"`. `wholeKey()`:
  `!m.isDiff()` → `reasonNotWholeable` (unchanged); a diff whose source is not `Expandable` →
  `reasonNoWholeFile`; then `reasonWholeReading` while loading. `toggleWholeFile` is unchanged (it already refuses
  through `wholeKey` and starts nothing).
- `view.go` `GetShortcuts`: inside `if m.isDiff()`, always append `a`; the wording is `Show the whole file` when the
  source is not `Expandable` (the action it would perform, Rule 130), `Disabled: !m.wholeKey().Enabled()`.
- `model.go`: `reloadAnchor int` (0 = none). `update.go` `reload()`: when `m.isDiff()`, set
  `m.reloadAnchor = m.topDocLine()` before `loadCmd`. `handleDocumentLoaded`: on success, after `applyDocument`,
  if `m.reloadAnchor != 0` call `m.restoreTop(m.reloadAnchor)` instead of `landOnFirstChange`; on every
  `DocumentLoadedMsg` (success, failure, cancellation) reset it to 0. A pending `a` read never sets it.
- Help (`view.go`, section `Diffs` and `Diffs of the whole file`): the diff can come from the git view or from
  the Remediation tab of `:sec`; `a` is not available for a diff that was not read from a repository; `ctrl+r`
  keeps the line at the top when it still exists.

**Tests (first).** `go test -race ./internal/ui/viewer`

- `TestAIsOnlyOfferedToADiffOfTheRepository` is split: a plain text → `a` absent, press → `reasonNotWholeable`
  (unchanged); a `KindDiff` source that is not `Expandable` (`diffModel`) → `a` present and disabled, press →
  footer Warn `reasonNoWholeFile`, **no read**: the Cmd is only the footer's timer (resolving it with `FastTimers` yields no
  `DocumentLoadedMsg`), `m.loading` stays false, `m.pending` nil, `m.source` unchanged.
- `testutil.ShortcutKeys` of a non-`Expandable` diff is the same while loading and loaded, in one column and two.
- `TestAReloadOfADiffKeepsTheLineOnTop`: a 200-line diff, scroll to put document line 120 on top, `ctrl+r`, resolve
  → `topDocLine() == 120`; in two columns too.
- `TestAReloadOfADiffThatLostTheLineGoesToTheTop`: the second read returns 10 lines → offset 0.
- `TestAFailedReloadOfADiffKeepsThePane`: the read fails → footer error, the offset did not move, the anchor is reset
  (a later successful load lands at the top).
- The whole-file diff of `wholeSource` still lands on its first change on open (existing `diff_whole_test.go`).
- `TestStoppingFollowRestoresTheTopOnReload` and `TestAFollowedDocumentStaysAtTheBottom` unchanged and green.
- `docs_page_test.go` stays green (the git page keeps `reasonNotWholeable`).

**Done when** the package passes under `-race` and `go test ./internal/ui/gitgraph/gitview ./internal/app -run
'Diff'` is green (the git view's `a` and diff routing unchanged).

---

### Step 4 — The Remediation source becomes a `KindDiff` (criteria 1, 2, 8, 9, 10, 11)

Depends on steps 1 and 2.

**Files.** New `internal/ui/security/remediation_diff.go` (the source moves out of `remediation_write.go`, which
keeps `showRemediationDiff`, now calling the constructor); new `internal/ui/security/remediation_diff_test.go`;
`remediation_write_test.go` (`TestEnterOpensTheDiffOfTheChosenBases` updated: `--- a/Dockerfile`).

**Interface.**

```go
// remediationDiffCaps are the git view's caps on a diff (gitread.MaxDiffLines, gitread.MaxDiffBytes),
// a variable so a test lowers them instead of filling them.
var remediationDiffCaps = struct{ lines, bytes int }{lines: 20000, bytes: 1 << 20}

const noteRemediationNoChanges = "No changes"

func remediationCutNote(lines int) string // "diff truncated at %d lines"

type remediationDiffSource struct {
	root    string
	changes []remediationChange
	ctx     context.Context
	cancel  context.CancelFunc
}

var (
	_ viewer.Source         = (*remediationDiffSource)(nil)
	_ viewer.Annotated      = (*remediationDiffSource)(nil)
	_ viewer.Cancellable    = (*remediationDiffSource)(nil)
	_ viewer.HeaderFoldable = (*remediationDiffSource)(nil)
)

// Built in Update (showRemediationDiff) with a copy of the changes (Rule 110); its context is its own.
func newRemediationDiffSource(root string, changes []remediationChange) *remediationDiffSource

func (s *remediationDiffSource) Name() string                     // "diff · base image bumps" (unchanged)
func (s *remediationDiffSource) Kind() viewer.Kind                // viewer.KindDiff
func (s *remediationDiffSource) Load() ([]byte, error)            // LoadAnnotated without the notes
func (s *remediationDiffSource) LoadAnnotated() ([]byte, []string, error)
func (s *remediationDiffSource) Cancel()                          // s.cancel(); safe twice
func (s *remediationDiffSource) FileHeaders() viewer.FileHeaderMode // FileHeadersPerFile (D4)
```

`LoadAnnotated`: `ctx.Err()` → `context.Canceled` before anything and between files; per file in `groupByFile`
order, `readDockerfile` then `patch.Unified(file, content, edits(...))`, errors wrapped as today
(`fmt.Errorf("%s: %w", file, err)`); concatenate; `viewer.BoundDiff(text, caps.bytes, caps.lines)` → note
`diff truncated at <n> lines` when cut; empty text → note `No changes`; return `viewer.Visible(text)` and the
notes. No note about git (nothing comes from git). It is NOT `viewer.Expandable`.

**Tests (first).** `go test -race ./internal/ui/security -run 'Remediation|Enter'`

- AC1/AC2 `TestTheRemediationDiffHasRealHunks`: `twoStageFile` padded to 30 lines, two candidates chosen 20 lines
  apart → `Load` text is exactly `diff --git a/Dockerfile b/Dockerfile`, `--- a/Dockerfile`, `+++ b/Dockerfile`, two
  `@@ -a,b +c,d @@` with their context; with the stages 5 lines apart → one `@@`. Every line is a header, a `@@`,
  or `' '|'-'|'+'` + a line of the file before or after the write.
- AC1 `TestTheRemediationDiffIsDrawnLikeTheGitDiff`: open `uiviewer.NewWithSource(cfg, src)` at 100 and 160 cells,
  feed `Init`; the header `Format` says `diff` / `diff · two columns`; in the frame the `+` line carries the SGR of
  `theme.ColorSyntaxInserted` (one column) and the `-` line that of `ColorSyntaxDeleted`, the `@@` line that of
  the keyword class; the separator row names `Dockerfile`; `ansi.Strip` keeps the `+`/`-` signs.
- AC3 `TestTheRemediationDiffHasTheViewerKeysOfADiff`: the shortcut keys are `w ←/→ d a / s n g c Y ctrl+r`
  (plus what any diff has), `a` disabled; at width 70 `d` says `Two columns need 80 columns or more`; at 160 `w`
  says `Lines are cut in two columns — d shows one column`; `/ FROM` keeps the matching rows and the header counts
  them (`2/13`). `Y` is offered; what it copies is held by the viewer's own `TestYCopiesTheDiffAsItIsShown`
  (`writeClipboard` is unexported in `internal/ui/viewer`, so no copy assertion here).
- AC4: pressing `a` → footer `Whole file view is not available for this diff`, no read starts (the Cmd is the
  footer's timer only, no `DocumentLoadedMsg`); the model test builds it through a helper that calls
  `testutil.FastTimers(t, &components.FooterMsgDuration)` first (DEVDESK-958).
- AC8 `TestTheRemediationDiffStartsNoGit` (`skip.OnWindows`: a shell script on PATH): the Dockerfile in
  `gitrepo.New(t)` with traps armed before PATH changes (a `gitrepo.NewSentinel` as `core.fsmonitor`, as a
  `diff.x.textconv` with `.gitattributes` `Dockerfile diff=x`, and as a `post-checkout` hook); then
  `t.Setenv("PATH", dir)` where `dir/git` writes a marker and `exit 1`. Drive `enter` → `OpenRequestMsg` → viewer
  `Init` → `ctrl+r` → `esc`. Assert: the marker does not exist, `NoSentinel`, and the text equals the one read
  from `gitrepo.NotARepository` with the same content.
- AC9 `TestTheRemediationDiffNeutralisesWhatTheFileHolds`: context lines around a FROM hold `\x1b]52;c;AAAA\x07`,
  `\x1b[2J`, `\x07`, a BOM, `‮`, `\xff\xfe`, CJK and emoji, and a 12 000-cell line. `Load`: valid UTF-8, no
  byte < 0x20 other than `\n` and `\t`, no 0x7f, no C1; contains `␛`, `<U+FEFF>`, `<U+202E>`, `U+FFFD`. Viewer at 160
  cells (two columns) and 100 (one): every line of `ansi.Strip(frame)` has the pane width (`ansi.StringWidth`), the
  footer says `line cut at 10000 cells` once scrolled to the long line.
- AC10 `TestARewriteWithNoChangeSaysNoChanges`: a change whose `Edit.New == Edit.Old` (built directly) → text `""`,
  notes `["No changes"]`; in the viewer the footer says `No changes`, `esc` returns `BackToOriginMsg`. Same with
  `changes == nil`.
- AC11 `TestALongRemediationDiffIsCutAtTheGitViewCap`: caps lowered to 50 lines / 4 KiB → note
  `diff truncated at 50 lines`, text within both caps, ends on a whole line. `TestAMultiMegabyteDockerfileIsCut`:
  a 3 MB Dockerfile with 3 000 FROM stages each changed (spans computed by `dockerfile.Parse`) at the real caps →
  note `diff truncated at 20000 lines` or the byte cap, `len(text) <= 1<<20`; no timing assertion.
  `TestRemediationDiffCapsAreTheGitViewCaps` (imports `gitread` in the test only).
- AC11 cancel `TestEscCancelsARemediationDiffSilently`: viewer on the source, `Init` Cmd taken but not run, `esc`
  (→ `Cancel`), then run the Cmd and feed its message: `DocumentLoadedMsg.Err` is `context.Canceled`, footer
  empty, no `ERROR` log line (capture `log.SetOutput`).
- Existing `remediation_write_test.go` and `misconfig_change_test.go` pass unchanged apart from the `--- a/Dockerfile`
  expectation (the modal tests are untouched: criterion 7).

**Done when** `go test -race ./internal/ui/security` passes and `remediation_write.go` no longer holds the source.

---

### Step 5 — The guard: one diff engine, a declared kind (criterion 12; criterion 7 kept)

Depends on step 4.

**Files.** New `internal/ui/security/remediation_diff_guard_test.go`.

**Tests.** `go test ./internal/ui/security -run 'TestTheRemediationDiff(IsTheViewersDiff|GuardSees)'`

- `TestTheRemediationDiffIsTheViewersDiff` (in the spirit of `TestADiffIsNeverSniffed`):
  R1 `newRemediationDiffSource("", nil).Kind() == viewer.KindDiff`;
  R2 the source satisfies `viewer.Annotated`, `viewer.Cancellable` and `viewer.HeaderFoldable` (asserted on an
  `any`, so a removed method fails the test and not only the build of the `var _` lines), and is **not**
  `viewer.Expandable` (criterion 4);
  R3 an AST walk of every non-test `.go` file under `internal/ui/security` (recursive) fails, naming file and line,
  on: an import of `internal/diffview`, `github.com/alecthomas/chroma/v2...`, `internal/gitread` or
  `internal/gitexec`; a selector `theme.ColorDiffAdded|ColorDiffDeleted|ColorDiffAddedChanged|
  ColorDiffDeletedChanged|ColorSyntaxInserted|ColorSyntaxDeleted`, `viewer.Tokenize`, `viewer.ClassInserted`,
  `viewer.ClassDeleted`; a string literal containing `"@@ -"` (a hunk header written here: the hunks are
  `internal/patch`'s); and, in `remediation_diff.go` only, an import of `os/exec`, `internal/git` or
  `internal/ui/teaexec`.
- `TestTheRemediationDiffGuardSeesWhatItForbids`: the detector on planted sources (one per rule) reports each, and
  reports nothing on the current `misconfig_change.go` (`"@@"` prefix check, not `"@@ -"`).

**Done when** both pass, and deleting `Cancel` or returning `KindPlain` makes the first fail (checked by hand once,
noted in the PR).

---

### Step 6 — The round trip through the router (criteria 5, 6)

Depends on step 4 (and 3 for `ctrl+r`).

**Files.** New `internal/app/remediation_diff_routing_test.go`.

**Test.** `go test -race ./internal/app -run 'Remediation'`

`TestTheRemediationDiffOpensInTheViewerAndEscComesBackUnchanged` (`isolateHome(t)`, `router(t, ...)`): put
`security.NewWithPreloadedResult(cfg, nil, result)` (target = a temporary directory with a Dockerfile) as
`a.views[command.ViewSecurity]`, switch to it, `tab` to Remediation, feed `security.RemediationDiscoveredMsg`
(entries from `dockerfile.Parse`, candidates scanned through `Results`), move the cursor, `space` to choose.
Keep `ansi.Strip(Render())` of the security view. `enter` → `a.currentView == command.ViewViewer`, origin
`command.ViewSecurity`, the frame shows `+FROM ...`. `ctrl+r` → still the viewer, same top line. `ctrl+o` in the
viewer → no confirmation, the Dockerfile unchanged on disk, no write message. `esc` → `ViewSecurity`, and
`ansi.Strip(Render())` is **byte-equal** to the one kept before `enter` (tab, selection marks, cursor, candidates);
`space`, `enter`, `ctrl+o` and `S` still answer as before (a second `enter` opens the same text; `ctrl+o` opens the
`Write Dockerfile` modal whose text equals `confirmationText` of the same files).

**Done when** it passes under `-race` and `-count=2`.

---

### Step 7 — Documentation and help (criterion 13)

Depends on 1 to 6.

- `docs/architecture/viewer.md`: the producers table gains `:sec` Remediation tab | `enter` |
  `remediationDiffSource` | diff, one or two columns, no whole file; the capabilities table gains
  `remediationDiffSource` under `Annotated` and `Cancellable` (and `HeaderFoldable` in the GG-43 paragraph); the
  `a` paragraph says the new reason for a non-`Expandable` diff; the `ctrl+r` landing (D6); `viewer.BoundDiff`.
- `docs/architecture/scanning.md`, "Writing the chosen bases": `enter` opens a `KindDiff` built by `patch.Unified`
  (three lines of context, real hunks, per-file separators, no git, cap and notes), the modals keep `patch.Diff`;
  names the guard `TestTheRemediationDiffIsTheViewersDiff`; H5 of the misconfig table stays true.
- `docs/testing/engine-containers-security.md`: a note "Tests and the Remediation diff (DEVDESK-1045)" (the fake git
  on PATH, the sentinels, the lowered caps, the guard and its detector test, the router round trip), added to the
  contents.
- `docs/backlog.md`: `### 3.103` (French, like its neighbours, status **done**, Plane DEVDESK-1045) and
  `D259 — The Remediation diff is a KindDiff computed by patch.Unified, with no git` (decision D1 to D6, rejected:
  the adapter, the user's `git diff`, refactoring `gitread.boundDiff`; consequences: two diff formats in `patch`,
  the caps repeated and held by a test, `ctrl+r` on every diff).
- `docs-site/docs/how-to/run-a-security-scan.md`: `enter` opens the diff in the viewer of the git view (`d`, `/`,
  `←`/`→`); `docs-site/docs/reference/keybindings.md` row unchanged.
- Help: viewer (step 3); `:sec` `KeyBindings` line of `enter` (`header.go:288`) mentions the diff viewer.

**Done when** `mise run ci` is green.

## Risks

| Risk | Mitigation |
|---|---|
| `patch.Unified` wrong on an edge (EOL, insertion at the end, two edits on one line) — the user reviews a write from it | the apply-back property + fuzz; `diffview.Parse` must place every line |
| Criterion 7 broken by a shared refactor | `rewrite.go` is not edited; golden test of `patch.Diff` written first |
| `ctrl+r` landing changes the git view (Question 1) | isolated in step 3, one condition; alternative ready |
| A long Dockerfile freezes the viewer | linear algorithm, caps of the git view, opening of 20 000 lines measured at about 220 ms (viewer.md) |
| `esc` while reading shows an error | `Cancellable` + `context.Canceled` checked at start and between files (silent path of `handleDocumentLoaded`) |
| The router's `Init` on return (inventory reload) changes the tab | step 6 compares the rendered body before and after |
| AC8 shell script on PATH not portable | `skip.OnWindows`; the static guard R3 covers every platform |

Nothing irreversible: no file format, no configuration key, no stored state; `patch.Unified` is internal.

## Question to settle before step 3 (see the report)

Q1. `ctrl+r` keeping the line: every diff (the git view's included, recommended) or only the Remediation diff
(a one-method optional interface `viewer.KeepsPlace{ KeepPlaceOnReload() bool }` implemented by
`remediationDiffSource` alone)? The plan is written for "every diff"; the other answer changes step 3 only.
