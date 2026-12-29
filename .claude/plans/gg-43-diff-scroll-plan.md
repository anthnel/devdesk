# GG-43 (DEVDESK-1046): scroll a diff sideways, hide the technical header of a file

One PR, branch `feat/gg-43-diff-scroll`. Steps 1, 2 and 4 can run in parallel; 3 needs 1; 5 needs 3;
6 needs 5 and 0; 7 needs 2, 4 and 6; 8 last.

## Measured before the plan (why step 5 exists)

`rebuildText` on `wholeFileDiffText()` (19 995 lines), Intel Ultra 7 155H, no -race:
two columns 125 ms (`BenchmarkRebuildAWholeFileOfTwentyThousandLinesInTwoColumns`), one column 157 ms
(temporary bench, 100 cells). A `→` that rebuilds the pane cannot meet the 100 ms budget, even with
the text already cut to the width (two columns already is). Half of it is the viewport measuring
20 000 styled lines (`maxLineWidth` in every `SetContentLines`).

Options:
- A. `→` = `rebuildText` with a horizontal window. Simple, 125-160 ms here, more on CI. Fails criterion 12.
- B. **Windowed pane (recommended)**: for a diff, `rebuildText` builds a plan of rows (no colour, no
  string per row); the viewport gets `len(rows)` lines of which only `[YOffset, YOffset+Height)` are
  composed (the others are `""`, which the viewport measures for nothing). Every change of the
  vertical or horizontal offset recomposes that window (`paint`). A `→` composes ~40 rows. Also
  makes opening and resizing a big diff cheaper. Cost: every path that moves `YOffset` must repaint.
  Other document kinds keep the eager path untouched.

## Step 0 — `testutil.Key("shift+right")`, `Key("shift+left")`
- `internal/ui/testutil/testutil.go`: generalise the `shift+tab` case to `shift+<known name>`.
- Test (`keys_test.go`): `Key("shift+right").String() == "shift+right"`; unknown `shift+foo` panics.
- `go test ./internal/ui/testutil/`

## Step 1 — `diffview.Clip`: the one horizontal cut (pure)
Files: `internal/diffview/clip.go` (new), `render.go` (drawText rewritten on Clip), tests.
```go
const MaxCells = 10000
type Window struct{ Offset, Width, MaxCells int; Cut string } // Cut 1-2 cells, as Options.Cut
type Piece struct{ Text string; Start, End int; Mark bool }   // Start/End: bytes of the source text
func Clip(text string, w Window) []Piece          // exactly w.Width cells, tabs from the text start
func TextWidth(text string, maxCells int) (cells int, capped bool) // stops at maxCells
```
Behaviour: cells `[Offset, Offset+Width)`; a left mark when content exists left of Offset; a right
mark when the (capped) width exceeds `Offset+Width`; a line wider than MaxCells is MaxCells wide and its
cell MaxCells-1 is the mark; a wide cluster straddling an edge is a blank; cut between grapheme clusters
(`nextCluster`/`unit` reused, `hasBad` -> U+FFFD); never a control in a piece.
`Options` gains `Offset int` and `MaxCells int`; `Render` honours Offset (0 = today, byte for byte).
Tests: table (ASCII, tab at 3/4/5, CJK straddling left/right, emoji ZWJ, combining, line == width,
width+1, offset beyond the line, MaxCells cut); `TestEveryLineHasExactlyTheWidthAsked` with offsets;
`FuzzRender` fuzzes Offset; `FuzzVisibleNeverLeavesAControl` (`internal/viewer`, test-only import of
diffview) runs `Clip(Visible(s), fuzzed offset)`. `go test ./internal/diffview/ ./internal/viewer/`

## Step 2 — `diffview.Headers`: recognise a file header (pure)
File: `internal/diffview/headers.go` (new), `headers_test.go`. Parse is unchanged (every line still placed once).
```go
type FileStatus uint8 // StatusModified, StatusNew, StatusDeleted, StatusMode
type FileHeader struct {
	First, Last    int    // document lines of the header (diff --git .. last header line)
	Path           string // unquoted from +++/---/diff --git (C quoting), raw: the viewer makes it drawable
	Status         FileStatus
	OldMode, NewMode string
	Empty          bool // new/deleted file of the empty blob (prefix of e69de29b... or 473a0f4c...)
	Binary         int  // doc line of "Binary files ... differ", 0 if none (never hidden)
	FirstHunk      int  // doc line of the first @@ of the file, 0 if none
	FirstHunkAtTop bool // @@ -0|1[,n] +0|1[,n] @@ with no section text
}
func Headers(d *Doc) []FileHeader        // recognised sections only
func (d *Doc) CodeLines() []bool         // by doc line: a +, - or context line of a hunk
```
Recognised lines only: `diff --git`, new/deleted file mode, old/new mode, similarity index, rename
from/to, copy from/to, index, `---`, `+++`; a section with any other line before its first @@
(`diff --cc`, dissimilarity, unknown text), a header cut before its end (`---` without `+++`, `new file
mode` without index), or no determinable path is NOT returned (shown raw).
Tests (fabricated text): each form, new empty, deleted empty, mode only, mode + content, binary,
submodule (`Subproject commit` inside a hunk), combined diff, unknown line, 2nd hunk ignored, a
removed line `-- x` in a hunk, quoted path with `\033` and octal UTF-8, header cut at each line.
`go test ./internal/diffview/ -run Header`

## Step 3 — `diffview.Layout` / `Plan`: rows laid out once, drawn one at a time
File: `render.go` (+ `plan.go`).
```go
type Fold struct{ First, Last int; Text string } // doc lines dropped; Text != "" = one RoleFile row instead
// Options gains Folds []Fold
func Layout(d *Doc, o Options) (*Plan, bool)
func (p *Plan) Len() int
func (p *Plan) Docs(i int) [2]int   // {0,0} for a fold row
func (p *Plan) Kept() int
func (p *Plan) TextWidth() int      // cells of text of one column
func (p *Plan) Line(i, offset int) Line
func (d *Doc) Longest(folds []Fold, maxCells int) (cells int, capped bool) // cell text and full rows, folds excluded, search-independent
```
`Render(d, o)` = Layout + `Line(i, o.Offset)` for every i (existing tests unchanged). A fold row has no
doc, is never matched and is dropped while `Matches != nil`. Tests: every non-folded doc line once and in
order (`assertEveryLineOnceInOrder` + folds), folded lines never, `Line` width exact at any offset,
one offset for both cells, each cut cell has its mark. `FuzzRender` adds random folds.
`go test ./internal/diffview/`

## Step 4 — the source says how its headers fold
- `internal/viewer/source.go`: `type FileHeaderMode uint8` (`FileHeadersShown`, `FileHeadersOneFile`,
  `FileHeadersPerFile`) and `type HeaderFoldable interface{ FileHeaders() FileHeaderMode }`.
- `gitview.DiffSource.FileHeaders()`: `req.Path != ""` -> OneFile, else PerFile; `var _ viewer.HeaderFoldable`.
- Tests (`gitview`): a file of a commit / staged / unstaged -> OneFile; `All files` -> PerFile;
  `WithWholeFile` keeps it. `go test ./internal/ui/gitgraph/gitview -run FileHeaders`

## Step 5 — windowed pane for a diff (no visible change)
Files: `internal/ui/viewer/pane.go` (new), `text.go`, `diff.go`, `update.go`, `goto.go`, `model.go`.
- `type paneRow struct{ kind rowKind; line, seg int; plan int }`; `m.rows []paneRow`, `m.plan *diffview.Plan`.
- `rebuildText`: for a diff, build rows (one column: kept lines x wrap segments by rune count; two
  columns: `diffview.Layout`), set `rowOfLine`/`docOfRow`/`matchedLines`, then `paint()`.
- `paint()`: `SetContentLines(blank n)` to clamp YOffset, compose rows in the window, set again.
- Every move of YOffset goes through one helper (`scroll(func(*viewport.Model))`): up/down/pgup/pgdown/
  home/end, `restoreTop`, `landOnFirstChange`, goto, `applyDocument` GotoTop, resize.
- Hooks for tests: `var composeRow` counter, `var parseDiff = diffview.Parse`, `var tokenize = viewer.Tokenize`.
Tests: oracle `TestTheWindowedPaneShowsWhatTheWholePaneShowed` (scripted keys and resizes, one and two
columns, search, wrap, n: the frame equals the eager rendering of the same rows); a key composes at most
Height rows; every existing viewer test passes unchanged (`textViewport.View()` still the frame).
`go test -race ./internal/ui/viewer/` and the three benchmarks (figures in viewer.md).

## Step 6 — `←`/`→` (criteria 1-12)
Files: `internal/ui/viewer/sideways.go` (new), `update.go`, `view.go`, `diff.go`, `text.go`, `pane.go`.
```go
const (sideStep = 8; sideMinText = 20)
const (reasonSideWrap = "Wrap is on — w turns it off to scroll sideways"
       reasonSideNarrow = "Window too narrow to scroll sideways"
       reasonSideFits = "Every line fits — nothing to scroll")
func (m Model) sideKey() shortcut.Availability // only for a diff; order: wrap (one column), narrow, fits
func (m Model) scrollSideways(delta int) (tea.Model, tea.Cmd) // Warn with the reason when refused
func (m Model) sideTextWidth() int // one column: pane - gutter - 1 (sign cell); two: Plan.TextWidth()
func (m Model) maxSideOffset() int  // max(0, longest - sideTextWidth())
func (m *Model) clampSide()         // after d, a, ctrl+r, resize; w on -> 0
func (m Model) columnsNote() string // "columns 17-96 of 212" while offset > 0 or a line is cut
```
Keys `right`/`left` +-8, `shift+right`/`shift+left` +-max(1, sideTextWidth/2), clamp [0, max]; only in
`handleTextKey` of a diff (tree keeps them). One column composes the visible window with `Clip`: gutter
and, on a code line (`CodeLines`), the sign stay fixed; tokens coloured by byte range of the pieces;
match highlight kept. Two columns: `plan.Line(i, offset)`. Footer: `columns a-b of N` and
`line cut at 10000 cells`, derived in `status()` with the notes (no timer). Header shortcut
`←/→ Scroll sideways`; help: `←/→` (8 cells) and `shift+←/→` (half the text). New document = new Model
(router), so offset 0 by construction; `applyDocument` must NOT reset it (reload and `a` go through it).
Tests (one per criterion): steps and bounds, marks left/right/none, footer text and absence,
greyed with each reason + Warn on press, w/d/a/ctrl+r/resize keep and clamp, CJK/emoji/combining/tab/
colour, gutter and sign fixed, two columns one offset + marks + exact width, search keeps offset,
`Y` full text, 1 MiB line (`MaxCells`, note, mark), unchanged up/down/pgup/home/end, h/l unbound,
`viewport_keymap_scan_test.go`, keymap uniqueness + help list (`help_keys_test.go`).
Perf: `TestASidewaysKeyRecolorsNothingAndParsesNothing` (hooks = 0, composed rows <= Height) and
`BenchmarkScrollSidewaysInAWholeFile` (100 and 200 cells, target < 100 ms, assert none).
`go test -race ./internal/ui/viewer/ ./internal/ui/keymap/ ./internal/ui/testutil/`

## Step 7 — fold the header (criteria 13-23)
Files: `internal/ui/viewer/headers.go` (new), `model.go`, `lines.go`, `text.go`, `diff.go`, `goto.go`, `view.go`.
```go
type folding struct{ folds []diffview.Fold; hidden []bool; note string } // hidden by doc line
func foldHeaders(d *diffview.Doc, hs []diffview.FileHeader, mode viewer.FileHeaderMode) folding
func separatorText(h diffview.FileHeader) string // drawable path (Visible + Printable, cut) + suffix
```
- Only when the source is `HeaderFoldable` and the doc is a diff (a fake KindDiff, a `.patch` of `:files`: unchanged).
- One file (mode OneFile and one section): hide First..Last; hide the first @@ when `FirstHunkAtTop`;
  note `New file` / `Deleted file` / `Mode 100644 → 100755`; no @@: replacement row `New empty file`,
  `Deleted empty file`, `Mode changed 100644 → 100755`; a binary line stays.
- Otherwise: per recognised section, one separator row `path — new file` (`— deleted file`,
  `— mode 100644 → 100755`, `— new empty file`...) in place of the header.
- `docLine` gains `Hidden bool` and `Shown int`; `m.lines` keeps EVERY document line (so
  `TestTheUnifiedLinesAndTheParsedLinesAreCountedAlike` holds); search, gutter, `g` (`docOfShown`) and
  the Lines count read Shown; `rowOfLine` stays keyed by the document line.
Tests: each criterion with fabricated texts and a real `gitrepo` diff (gitview `loaded`): forms, combined,
unknown line, 2nd hunk shown, empty diff `No differences`, cut note kept, Y with header, search misses a
hidden line, n/g count shown lines from 1 in one and two columns, hostile path in header/separator/title,
`TestADiffIsNeverSniffed`, fake KindDiff unchanged.
`go test -race ./internal/ui/viewer/ ./internal/ui/gitgraph/gitview/ ./internal/diffview/`

## Step 8 — docs
`docs/architecture/viewer.md` (new paragraphs: sideways scroll, windowed pane, header folding, costs; update
"Limits": a combining mark that starts a line is U+FFFD in one column too), `git-graph.md` ("Diffs"),
`docs/testing/git-view-foundations.md` (new "Tests and ..." note), `.claude/rules/tui-layout.md` (viewer
`←/→`), the user page of the git view / viewer under `docs-site/`, `docs/backlog.md` decision for B.
`mise run ci` before the PR.
