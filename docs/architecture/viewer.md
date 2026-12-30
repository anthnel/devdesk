# The document viewer — `internal/viewer` + `internal/ui/viewer`

> DevDesk architecture notes. Referenced from `.claude/CLAUDE.md`;
> read this file when working on the code it describes.

## The document viewer — `internal/viewer` + `internal/ui/viewer`

One document, read-only. A **destination with several producers**, the shape the
security view already has:

| Producer | Key | Source | Document |
|---|---|---|---|
| `workspaces` | `enter` on a file | `viewer.FileSource` | detected |
| `containers` | `enter` | `inspectSource` | JSON |
| `containers` | `L` | `logsSource` | log |
| the git view | `enter` on a commit or a changed file | `gitview.DiffSource` | diff, in one or two columns (`d`), the whole file or the changed lines (`a`) |
| `security`, Remediation tab | `enter` | `remediationDiffSource` | diff, in one or two columns (`d`), no whole file |

Two axes, and they are the whole interface: **display** (`f`) and **highlight**
(`c`). "Plain text" is text with the colour off; a display of its own for it
would be one screen reachable two ways — what §3.9 removed from the secret
backend and what took the `:theme` command with it.

**`f` is one axis with one meaning: the document as it is, against the one view
its kind derives from it.** A kind derives at most one — a tree when
`Kind.Structured()`, a rendered form when `Kind.Renderable()`, never both, and
`TestNoKindHasTwoDerivedDisplays` says so. That is what keeps the toggle binary
at every moment even though `display` has three values, and why `Model.derived()`
is one function rather than a switch at each of the three call sites that need
it: `f`, the opening display and `GetShortcuts` have to give the same answer or
the view offers a display it will then refuse to show (Rule 130).

| Kind | `f` switches between | Derived by |
|---|---|---|
| JSON, XML | the tree and the text | `parseJSON` / `parseXML` |
| Markdown | the rendered form and the raw source | `RenderMarkdown` |
| everything else | nothing — `f` is hidden (Rule 130) | — |

**A rendered Markdown is the same token stream with its markers removed**, and
nothing more. Every marker `RenderMarkdown` takes off is one chroma *already
identified* — a heading, a strong, an emphasis, a strikethrough, a bullet, a
quote prefix, a fence. Nothing there parses, and nothing decides from what a
character looks like: that is why **links, tables and thematic breaks survive
untouched**. A link's `[` and `]` arrive as bare `Text`, indistinguishable from a
bracket in prose, so rebuilding one would be exactly the guesswork this package
refuses everywhere else — the link text and its URL are coloured apart instead,
which is most of what rendering it would have bought.

The one invariant it breaks is Tokenize's: **the concatenation no longer
reproduces the input**. It is the point. Everything downstream copes because it
reads the tokens rather than the document — `splitTokenLines` rebuilds each
line's plain text from them, so the search filters and highlights what is
actually on screen. The raw display is still the source to the character, which
is what makes the omissions above limits rather than losses.

`c` stays orthogonal to all of it: turning the colour off in a rendered document
does **not** put the asterisks back. The rendering is a display, the colouring is
a colouring, and a `c` that revealed markers would be the second way to reach one
screen that the paragraph above rules out.

**A document carries its `Source`, not its bytes.** Reload, follow and the
timestamps toggle are questions for the origin. Three **single-method** optional
interfaces, probed by type assertion like `FooterView`:

| Interface | Unlocks | Implemented by |
|---|---|---|
| `Timestamped` | `t` | `logsSource` |
| `Followable` | `F` | `logsSource` |
| `Pageable` | `V` | `logsSource` |
| `Maskable` | `m` | `inspectSource` (containers), `imageInspectSource` (oci_resources), `volumeInspectSource` (OC-44) |
| `MaskLabeled` | the words of the header and footer of `m` | `volumeInspectSource` |
| `Annotated` | the notes in the footer | `DiffSource` (GG-19), `remediationDiffSource` |
| `Cancellable` | `esc` ends a read still running | `DiffSource` (GG-19), `remediationDiffSource` |
| `Expandable` | `a` | `DiffSource` (GG-42) |

One method each on purpose: `HeaderView`'s warning is about a view supplying two
of four and satisfying none in silence — a one-method interface has no
half-satisfied state. `WithTimestamps` returns a *new* source rather than
mutating one, so nothing is shared with a command in flight (Rule 110).

**A diff is a kind, a source and two capabilities (GG-19, DEVDESK-919).** `KindDiff` is declared by its producer, never
sniffed and not taken from an extension (`TestADiffIsNeverSniffed`: a `.patch` file in `:files` is still plain text), and the colour is the
chroma `diff` lexer and nothing else: `Tokenize` has one engine. Chroma emits `GenericDeleted` for a removed line of a diff **and** for
Markdown's strikethrough, so `genericClass` takes the kind: in a diff it is `ClassDeleted` (and `GenericInserted` is `ClassInserted`), in
Markdown it stays `ClassStrike`; a `diff --git` or `index` line is a heading, an `@@` line a keyword, context is text. The two classes follow the
palette (`ColorSyntaxInserted` is the OK colour, `ColorSyntaxDeleted` the error colour, aliases assigned in `ApplyTheme` like the others), and the `+` and `-` are
in the text, so colour is never the only carrier. The source is `gitview.DiffSource` (`internal/ui/gitgraph/gitview/diff_source.go`): it
reads in `Load` like any source, on the viewer's Cmd, so the pane never waits on git.

**The second producer of a diff is the Remediation tab of `:sec` (DEVDESK-1045, D259).** `remediationDiffSource`
(`internal/ui/security/remediation_diff.go`) computes the text with `patch.Unified` from the Dockerfiles and runs no git.
It is `Annotated`, `Cancellable` and `HeaderFoldable` (`FileHeadersPerFile`), and not `Expandable`. It cuts at the git
view's caps with `viewer.BoundDiff` (`internal/viewer/bound.go`: 20 000 lines, 1 MiB, on a whole line;
`TestBoundDiffAgreesWithTheGitReadCut` holds it equal to the git read's cut). See `scanning.md`, "The Remediation tab".

- **`Annotated`** (`LoadAnnotated() ([]byte, []string, error)`): what the reading says about what it returned and the document does not (a diff cut at its
  cap, one with nothing in it, the setting of the repository that was not applied). The notes arrive with the content (`DocumentLoadedMsg.Notes`), are kept
  by `handleDocumentLoaded` (`Model.notes`), and are drawn by `status()` in the footer, joined with ` · `, for as long as the document is open: a state, so
  no message and no timer (Rule 128). The following status and the loading dot come first, a message a key posts over it; a reload replaces them, a source
  with none leaves no note. The notes are fixed sentences of the source and never text of the document.
- **`Cancellable`** (`Cancel()`): `goBack` calls it before `BackToOriginMsg`, so `esc` ends a read still running (the git process of a diff) instead of
  leaving it to finish for nobody. It is safe at any time and more than once. The answer of a read that was stopped is `context.Canceled`, and
  `handleDocumentLoaded` says nothing for it (no footer error, no log line) **for a `Cancellable` source only**: a stopped read is not a failure, but the same error from a source that cannot be stopped is one. `Y` copies the document as shown (`TestYCopiesTheDiffAsItIsShown`).
- **`viewer.Visible`** (`internal/viewer/normalize.go`) is `Normalize`'s counterpart for a document whose **content is the subject**: `Normalize` strips an escape
  sequence and drops carriage returns (right for a log, wrong for a diff, where a reviewer must see the sequence that is about to be committed, and where an
  unterminated `OSC` would take the rest of the text with it). `Visible` strips nothing: invalid UTF-8 becomes U+FFFD, a C0 control other than the line feed and
  the tab its control picture (`␛`, `␇`, `␍`, `␡`), any other control (C1 included), format character (bidirectional marks, zero-width characters, the byte-order mark)
  and line or paragraph separator `<U+XXXX>`. Nothing it returns is acted on by a terminal (`FuzzVisibleNeverLeavesAControl`). A source calls it from
  `Load`; `viewer.Open` then finds nothing for `Normalize` to change.
- **The name** a source gives is drawn in the title and the footer as it is: a source made of a repository's text makes it drawable first.

**A diff in two columns (GG-40, DEVDESK-1003).** The old text on the left, the new text on the right, the lines aligned, a number
on each side, the added and the removed lines tinted and the characters that changed inside a modified line tinted more. The
layout lives in a pure package, `internal/diffview` (it imports nothing of the UI, git or exec), in two steps split on what
depends on the width:

- `Parse(text) *Doc` reads the unified text once per document, in `applyDocument` and `reshow` (`Model.parseDiff`, `Model.diff`).
  The counts of a hunk header decide where the hunk ends, so a removed line that reads `-- x` (it is `--- x` in the diff) is content
  and not the header of the next file. Inside a hunk a run of removed and added lines is one block: removed line n faces added line n
  and the surplus faces an empty cell. A `\ No newline at end of file` stays with the line it follows, on that line's side (after a
  context line it spans both columns). Everything the parser cannot place (a header it does not know, a combined diff, a hunk whose
  counts do not add up, a `Binary files ... differ` line, a submodule's `Subproject commit`) is a full-width row: **every line of the
  document is in a row, exactly once, and in each column the lines come in the order of the document** (`assertEveryLineOnceInOrder`,
  `FuzzRender`). The text is cut into lines as the viewer cuts it (a trailing line feed makes no extra line), so document line n is
  `Model.lines[n-1]`; `TestTheUnifiedLinesAndTheParsedLinesAreCountedAlike` holds the two.
- `Render(doc, Options{Width, Matches, Hatch, Sep, Offset, Folds}) (Result, bool)` (`Layout`, then `Plan.Line(i, offset)` for every row) lays the rows out for one width and returns lines of plain
  segments (`Seg{Text, Role, Gutter, Changed, Match}`): no colour and no escape sequence, the caller maps a role to a style. Every
  line is exactly `Width` cells (`TestEveryLineHasExactlyTheWidthAsked`, `FuzzRender`, widths 29 to 228, wide characters, tabs,
  combining marks, emoji). It reports false below 8 cells of text a column.

**The width.** `splitAutoWidth` = 120 cells of terminal opens a diff in two columns by itself; `splitMinWidth` = 80 is the least that
`d` accepts (`TestTheLeastWidthOfTwoColumnsHoldsTheWidestGutterTheParserAccepts` ties it to `Doc.MinWidth` for the widest gutter the parser accepts, a ten-digit line number). The layout is drawn in the width **less the two columns of the router's frame** (`frameBorders`): the router wraps a
view's content to the inside of its border (`renderBody`), so a row of the full width would be wrapped into two. A cell is
`number, sign, text`: the gutter is as wide as the largest line number of the diff (3 cells at least), then `+`, `-` or a blank, then
the text; the text is **cut with `…`**, never wrapped, by grapheme clusters (`ansi.FirstGraphemeCluster`, the width the table
uses; a wide character that does not fit leaves a blank before the `…`), and a tab advances to the next multiple of 4 counted from the
start of the text. Wrapping would have to keep both columns aligned, so a long line is read by scrolling sideways (below), and
`w` is greyed in two columns.

**The key is `d`** (`keymap.localToggles`, surface `viewer`). One availability, `Model.layoutKey()`, read by `GetShortcuts` and by the
handler (Rule 130): not a diff (the key is not offered at all, as `v` is not for a document that is not a log, and pressing it says
`Only a diff can be shown in two columns`), a diff in one column narrower than 80 (greyed, `Two columns need 80 columns or more`), and
going back to one column, which is always possible. The layout is `diffAuto` (the width decides), or `diffSplit` / `diffUnified` once
`d` was pressed; the choice lasts for the life of the viewer and is saved nowhere (no configuration key). A diff that is `diffSplit`
in a window that becomes narrower than 80 is drawn in one column again and comes back when the window does. Toggling by `d` or
crossing a threshold on a resize keeps the reader on the same line of the document (`topDocLine`, `restoreTop`, `docOfRow`). `w`, `n`
and `g` are greyed in two columns with their reason (`reasonSplitNoWrap`, `reasonSplitNumbers`, `reasonSplitNoGoto`): the lines are cut,
the numbers are the file's own and always shown, and the jump counts the lines of the one-column pane. The header says
`diff · two columns`.

**Search and copy read the unified text.** `/` and `s` run `viewer.MatchRanges` over `Model.lines` exactly as in one column, and a row is
kept when any document line it stands for matches (a modified row stands for two); the occurrence is highlighted inside the cell, its
range moved by the one byte of the `+` or `-` in front of the line, so a query that matches only that sign keeps the row and
highlights nothing. The header counts the document lines on screen (`2/13`). `Y` copies `doc.Text`, the unified text: the layout never
reaches the clipboard (`TestYCopiesTheUnifiedTextInTwoColumnsToo`). The notes of the source stay in the footer.

**The changed characters.** Computed at `Parse`, for each pair of a removed and an added line that face each other, by a comparison
of grapheme clusters (`internal/diffview/intra.go`): the clusters the two lines share at both ends are set aside, then a longest
common subsequence of what is left (the table is `uint16`, the clusters are compared as numbers, exactly: no hash). Two changed
stretches with one shared cluster between them are one. It is bounded on every side, and the bounds are the contract: a line over 4000
bytes gets no inner highlight; a pair whose middles make a table over 40 000 cells (200 x 200) gets the whole stretch between the
shared ends marked and no table; a document spends at most 20 000 000 units (clusters read and table cells) on all its pairs, then
every pair gets the stretch marked; a pair that shares less than a quarter of its longer line gets none, since marking nearly every
character says nothing the line colour does not. A cluster is never cut (`TestAGraphemeClusterIsNeverCut`).

**Hostile text.** `viewer.Visible` runs upstream, before the layout, and nothing changes there. `diffview` still never lets
a control character (the C1 range included), a format character or a line or paragraph separator reach a segment: a cluster that holds
one, a cluster that takes no room and a combining mark with nothing to combine with are drawn as `U+FFFD` (a mark that follows a control
character is a cluster of its own for the segmentation, and once the control is replaced it would join the replacement and change
the width), and a tab is spaces. `TestNothingATerminalActsOnReachesASegment`, `TestNothingATerminalActsOnReachesEitherColumn` (the text as
the source shows it and as raw bytes, in both columns, on the viewer's whole frame minus its own colour sequences) and `FuzzRender`
hold it.

**Colours.** Four backgrounds, theme keys `diff_added`, `diff_deleted`, `diff_added_changed` and `diff_deleted_changed`
(`theme.ColorDiffAdded`..., `internal/ui/theme/diffcolors.go`): an added line is **green** (HSL hue 130) and a removed line **red** (hue 0),
and the changed characters are the same hue more saturated. The hue is the diff's own and is not borrowed from the theme's OK and error
colours, which are a pink error on several themes and would give a violet removal; `TestAddedTintsAreGreenAndRemovedTintsAreRedOnEveryTheme`
holds the hue of all 13 themes to 90 to 160 degrees (added) and 340 to 20 (removed), the shipped values are within 129 to 133 and 0.
Every shipped theme declares the four; a theme file that omits them gets the background's own lightness moved 7 % (line) and 13 %
(characters) away from the text, at saturation 40 % and 55 % (`diffTint`): green and red, with no promise on the text contrast. The text on
all four is `ColorText`, held to 4.5:1 on every theme
(`TestTextReachesItsContrastOnEveryDiffBackgroundOfEveryTheme`; each value was searched, per theme, as the tint nearest to 13 CIE76 from the
surface under it that keeps the contrast: the text is 4.8:1 or more on a line tint and 4.83:1 or more on the stronger one, bar solarized
light's removal at 4.61:1 and 4.52:1). Chroma is held to C* 8 on a line and 14 on the characters, the stronger tint to be stronger and
within 8 degrees of its line's hue (`TestADiffTintShowsItsHueAndTheChangedCharactersShowItMore`); a tint is 10 CIE76 or more from the surface
under it and an added one 10 or more from a removed one (`TestADiffTintIsToldFromTheSurfaceUnderItAndAddedFromRemoved`; the measured
minimum of the added-removed distance is 14.6). **Solarized light is the one theme with soft floors**: its text is 4.9:1 on its own background,
so a tint that keeps 4.5:1 is pale, and its removal has C* 5 and 8, and its changed characters are only 3 CIE76 from the line. Nothing else
is soft. **Colour is never the only carrier**: the sign is in the text, an
empty cell opposite a surplus line is hatched, and with `c` the tints go and the signs and the hatch stay. The hatch, the
separator and the mark of a cut line are `╱`, `│` and `…`, or ASCII (`/`, `|` and two dots, two cells) where the width condition says ambiguous characters are wide (the choice of the
lanes of the git view; `Options.Cut` is one or two cells, `TestTheAsciiSetIsUsedWhereAmbiguousCharactersAreWide`). Styles are built once per kind of segment and their escape sequences reused for every row
(`newStyledRun`): rendering every segment of 14 500 rows through lipgloss was several times slower.

**What it costs**, measured on a diff of 20 000 lines and 1.1 MB (hunks of context, modified lines, additions and removals; the
benchmarks assert nothing): `Parse` 15 ms, `Render` of every row 26 ms (200 cells). Those figures and a search keystroke at 8 ms were taken before the pane was
windowed (below). The rows are placed once per width (a resize, a search or `d` places them again), and only the rows on screen are drawn.

**The windowed pane (GG-43, DEVDESK-1046, D258).** For a diff, `rebuildText` only records what each row is (`diffPane`: `paneRow`s in
one column, a `diffview.Plan` in two; `pane.go`). The viewport is given one line per row, and `paint` draws the rows from
`YOffset` to `YOffset+Height`; the others stay empty. **Every move of the vertical offset therefore goes through `Model.scroll`**, and a
sideways move calls `paint`: a direct `textViewport.ScrollDown` would show blank rows. Other document kinds are drawn whole, as before.
Measured on 2026-12-29 (Intel Ultra 7 155H, no `-race`, whole file of 20 000 lines; the benchmarks assert nothing): one `←` or `→`
about 1 ms, `rebuildText` in two columns about 2 ms, opening about 220 ms (dominated by the colouring).

**Sideways scroll (GG-43).** `←`/`→` move the text of a diff by 8 cells, `shift+←`/`shift+→` by half the width of the text (`sideways.go`).
One offset (`Model.side`) serves both columns. The line numbers stay, and in one column the `+`, `-` or blank of a hunk line stays too.
`diffview.Clip` is the one horizontal cut, in both layouts: it cuts between grapheme clusters, a wide cluster across an edge is a blank,
and `…` (two dots where ambiguous characters are wide) marks each side where the line continues. A line is read up to `MaxCells`
(10 000 cells). The offset is bounded again after `w`, `d`, `a`, `ctrl+r` and a resize; wrapping brings it to 0, and a new document
starts at 0. The footer says `columns a-b of N` while the offset is above 0 or a line is cut, and `line cut at 10000 cells` when one
was. The keys exist only for a diff (`←`/`→` still collapse and expand a tree), and are greyed with a reason, which a press repeats
(Rule 130): `Wrap is on — w turns it off to scroll sideways`, `Window too narrow to scroll sideways` (under 20 cells of text),
`Every line fits — nothing to scroll`.

**Folded file headers (GG-43).** A source says how with `viewer.HeaderFoldable` (`FileHeaders()`: `FileHeadersOneFile` or
`FileHeadersPerFile`); a `.patch` file or any other source is shown unchanged. `diffview.Headers` returns a section only when it
understands every line of its header, so a combined diff, an unknown line or a header cut before its end is shown as git wrote it.

- **One file:** the header is hidden, and the first `@@` too when it starts at line 1 and names no section. The footer says `New file`,
  `Deleted file` or `Mode 100644 → 100755`. With nothing else to show, one row says `New empty file`, `Deleted empty file` or
  `Mode changed 100644 → 100755`. A `Binary files ... differ` line stays.
- **Several files:** each header becomes one separator row, `path — new file` (`— deleted file`, `— new empty file`,
  `— deleted empty file`, `— mode 100644 → 100755`). A path too long loses its start, never the suffix (`Fold.Row`).
- The document keeps every line, so `Y` copies all of git's text. The gutter, `g`, the `Lines` count and search use the lines shown
  (`docLine.Shown`); a hidden line is never matched, and a search drops the replacement and separator rows.
- A whole-file diff lands on its first change counted in pane rows.

**Limits of the folding and the scroll.**

- A diff truncated right after `new mode` cannot be told from a change of mode alone, and reads `Mode changed`.
- A rename or a copy with no change of content or mode keeps its header as git wrote it. The git view reads with `--no-renames`,
  and `patch.Unified` writes none, so only a new producer of a `HeaderFoldable` diff would meet this; the same holds for the next point.
- A rename with a change of mode only reads `Mode changed`, and one file with changes hides its `rename` lines with no note.
- With wrap on, a tab counts as one character when a line is cut into rows, so a wrapped line with tabs can run past the edge.
  Without wrap and in two columns, a tab advances to the next multiple of 4.

**The whole file (GG-42, DEVDESK-1005).** A diff of one file opens with every line of the file, the changed ones marked among the unchanged ones, and `a` goes to
the changed lines with their context and back, in one column and in two (the layout, the search and `Y` read the unified text as before; a whole-file diff is one hunk, which `diffview.Parse` places like any other).
The producer decides the opening (`DiffSource.WholeFile()`, `docs/architecture/git-graph.md`, "Diffs"); the viewer only asks. `viewer.Expandable` is `WholeFile() bool` and
`WithWholeFile(on) Source` (two methods, because the key's wording and the opening both need the state; the second returns a new source and leaves the old one able to read, as `WithTimestamps` returns one,
Rule 110). **The key is `a`** (`keymap.localToggles`, surface `viewer`; the letters `f c w v t n g s m d` were taken, `Y O F V` and `ctrl+r` are the viewer's capitals, and `a` is "all"). One
availability, `Model.wholeKey()`, read by `GetShortcuts` and by the handler (Rule 130): a document that is not a diff (not offered in the header, and pressing it says
`Only a diff read from the repository can show its whole file`, so a `.patch` file in `:files` has no such key), a diff whose source is not `Expandable`, such as the Remediation diff (offered and greyed,
`Whole file view is not available for this diff`; no read starts), and a read in progress (greyed, `Wait for the diff to be read — esc cancels it`: a second read started
now could answer before the first and leave a diff on screen that is not the one the header names). The wording says which way it goes (`Show the whole file`, `Show the changed lines only`) and the header's Format
says `diff · whole file` (and `diff · whole file · two columns`). The toggle is `toggleWholeFile`: it keeps `WithWholeFile(!WholeFile())` as `m.pending`, sets `loading` and returns `loadCmd`, so the
new text arrives through the same `DocumentLoadedMsg` as a reload (`footer: Loading <name>...` with the activity dot, `esc` cancels through `Cancellable`). `m.source` is replaced by the candidate only when its text has arrived (`settlePending`): a read that fails or is cancelled leaves the old diff, the old header and the old wording of `a`, and `esc` cancels both the source and the candidate (`cancelReads`); `ctrl+r` is refused while a candidate reads (`TestAFailedReadingKeepsTheOldDiffAndItsWords`, `TestEscEndsTheCandidateReadToo`). **Where it lands:** a whole-file diff scrolls to
its first changed line with three lines above it (`landOnFirstChange`, `wholeLanding`) unless that line is already on the first page, which keeps the header of the diff on screen for a change near the top;
the changed-lines reading opens at the top as before. The layout the user chose (`d`) lasts across the toggle. **What it costs**, a whole file of 19 995 lines in one hunk (about 1.1 MB, a modified
line every two thousand; `BenchmarkOpenAWholeFileOfTwentyThousandLines`, asserts nothing): `diffview.Parse` 4 ms and `Render` 36 ms (200 cells); before the pane was windowed, opening it in one column took about 370 ms and in two
columns about 320 ms, `rebuildText` in two columns about 115 ms; the diff of the same size made of many small hunks (above) opens in 220 and 160 ms, the difference being the colouring of
longer runs of unchanged lines. Tests: `diff_whole_test.go`.

**`ctrl+r` on a diff keeps the place (DEVDESK-1045).** This applies to every diff. The read is marked
`DocumentLoadedMsg.Reload`; when it arrives, `handleDocumentLoaded` takes the document line then at the top
(`topDocLine`, so a scroll made during the read counts) and puts the same line number back (`restoreTop`, through
`landAfterLoad`). It is a position, not a match on the text. A new text with fewer lines opens at the top. A first read,
and the `a` toggle, land as described above. Other documents are unchanged. Tests: `reload_diff_test.go`.

**Widths a terminal does not agree on.** The width of a cell is the grapheme cluster width of `x/ansi`, the measure the tables use. A terminal that
segments clusters (mode 2027) draws the same; one that adds the width of each character does not, on a few clusters, and every cell after them
would move (the separator included). The layout draws those without what splits them (`unit`): a variation selector (U+FE0E, U+FE0F) is dropped (`x/ansi` measures `a` + U+FE0F, `/` + U+FE0F, a
heart and `1` + U+FE0F + U+20E3 on two cells, the other terminals on one), and a regional indicator that is not half of a flag pair is
replaced by `U+FFFD`. `TestAClusterThatTerminalsMeasureDifferentlyIsDrawnWithoutWhatSplitsThem` measures the output a second way, the sum of the width of each
character, and `FuzzRender` holds that no selector is drawn. **Still known to differ and not corrected:** Thai and Lao vowel signs such as SARA AM
(`x/ansi` counts the cluster as one, the sum is two), Hangul conjoining jamo sequences, Indic conjuncts such as a consonant, a virama and a consonant,
and an emoji with a skin-tone modifier (two cells by cluster, four by character). A line holding one is exactly as wide as asked for a terminal that
segments clusters and may shift the cells after it on one that does not; the one-column layout has the same measure.

**Limits.** The wrap is not offered in two columns. Not run on native Windows, macOS or a terminal narrower than 80 cells; the
two thresholds are measured against the width the router gives the view, which is the terminal's. Ambiguous-width glyphs
follow the width condition and nothing else, and U+FFFD, which the layout draws for what it cannot draw, is one of them. A combining mark that starts a line of the diff is drawn as `U+FFFD` in two columns and in one
column without wrap, and as it is when wrapped.

**`m` masks the values of an inspect (OC-13, DEVDESK-811, S9).** `Maskable` is
`Mask(raw, *secretenv.Matcher) ([]byte, int, error)`: the viewer keeps the bytes
`Load` returned (`Model.raw`, in memory only) and builds the document from what
`Mask` makes of them, so **what is drawn, searched (`/`) and copied (`Y`) is one
text** (`doc.Text`), and `/ canary` finds nothing while the values are hidden.
`revealed` is a field of the model and zero is masked: a reopened inspect starts
masked, and no configuration or cache file carries the state. `m` re-opens the
document from `raw` through `reshow`, which keeps the tree's cursor and
expansion and the scroll position (masking changes values, not shape) and
fetches nothing; `ctrl+r` and a follow tick read the source again and apply the
current state (`handleDocumentLoaded`). A `Mask` error (output that is not
JSON) is treated like a failed load: the footer says so, nothing new is shown
and the raw bytes are never a fallback; a document already on screen (masked, or
revealed on purpose) stays as it was. `m` to the masked state clears the search
bar (a query typed while the values were shown may be the secret itself); `m`
to the revealed state keeps it. The matcher is
`config.Containers.SensitiveEnvMatcher()` (a nil config applies the defaults, a
bad entry is logged and the matcher still carries the defaults).

- **The inspect's mask.** `internal/inspectmask` (shared by the inspect of a
  container, OC-13, and of an image, OC-42): `Walk` reads the JSON tokens and
  asks a `Replacer` about every string; `Container` (`internal/inspectmask/container.go`,
  called by `inspectSource.Mask`) walks the JSON tokens and replaces, **in place** (the
  engine's layout and key order are kept byte for byte, except that a rewritten
  entry is encoded again, so a name or value written with JSON escapes comes
  back as literal UTF-8), each string of
  `Config.Env` whose name `secretenv` calls sensitive with `NAME=********`
  (`inspectmask.MaskedValue`, eight ASCII asterisks whatever the secret's length; an empty
  value is masked like any other). An entry with no `=` has nothing to hide; the
  value starts after the first `=`. **Podman:** `podman inspect` also carries
  `Config.CreateCommand`, the argv of the `podman run` that made the container,
  where a value given with `-e` is repeated. The element after `-e` or `--env`
  and the glued forms `--env=NAME=VALUE` and `-eNAME=VALUE` are masked with the
  same matcher and counted in the same total; the other elements (image, names,
  options, `--env-file` and its path, which is not a value) are untouched. An
  argument of the container's own command that looks like `-e NAME=VALUE` is
  masked too (a false positive hides a harmless value). `Cmd`, the labels and any other `Env` are
  out of scope (the logs are OC-37), and the logs source is not `Maskable`.
- **The inspect of an image (OC-42, DEVDESK-853).** `imageInspectSource`
  (`internal/ui/oci_resources/image_inspect.go`, opened by `enter` on the Layers
  level) is `Maskable` through `inspectmask.Image`: `Config.Env` and
  `ContainerConfig.Env` (the classic image store of Docker keeps the build
  container's configuration there) like a container's, and, with the rules of the
  layers (`maskLayerCommand`, OC-41), the strings that repeat an instruction of the
  build: `History[].created_by` (Podman), `ContainerConfig.Cmd` (the argv of the classic builder's container, read as a whole: the last
  `#(nop) ENV ...` and the `|N` build arguments of a RUN) and `Config.OnBuild`. Same header, footer,
  `m`, `Y` and search as a container's. `Config.Cmd`, `Config.Entrypoint` and the
  labels are not read (a value can sit there, and nothing says which).
- **Header and footer.** The header shows `Env masked (N)` or `Env revealed (N)`
  (warning colour), N being the number of sensitive values, so the state and the
  count stay for as long as the document is open. Opening, reloading and `m` set
  an Info footer message, which says it for three seconds: `N environment
  values masked — masking can miss secrets, m reveals them`, or `Environment
  values revealed — m masks them again`. After `Y` on a masked document the
  footer adds `— values masked`.
- **The key.** `m` is declared for the `viewer` surface in
  `keymap.localToggles` (it also means medium severity in `security`, each
  surface declares its own; `TestViewerDeclaresTheMaskToggle`). It is offered
  (`Reveal values` / `Mask values`, never greyed) only when the source is
  `Maskable`, and is ignored while the search bar or the go-to prompt holds the
  keyboard. The clipboard write is the `writeClipboard` seam of
  `internal/ui/viewer/update.go`.
- **Limit.** The rule is by name, so a secret under an ordinary name is shown
  and `KEYBOARD_LAYOUT` is hidden: the footer says so every time.
- **A volume inspect is Maskable too (OC-44, DEVDESK-855).** `volumeInspectSource`
  (`internal/ui/oci_resources/volume_inspect.go`) hides the values of the sensitive
  entries of `Options` and of the sensitive `name=value` pieces of its `o` option, with
  the same matcher and the same `********`; see `network.md`, "`enter` on a volume".
  It also implements the optional `viewer.MaskLabeled`: header `Options masked (N)` /
  `Options revealed (N)` and footer `N option values masked — ...` instead of `Env` and
  `environment values`; a source without it keeps the OC-13 wording. The viewer's help has a
  paragraph of its own in `Masked values`.

**`F` follows in the pane, and `Followable` returns an interval rather than a
command.** It used to return an `*exec.Cmd` run through `tea.ExecProcess`, on
the argument that `docker logs -f` already does this and re-implementing it
against a viewport would be re-implementing `less +F` badly. The argument was
true and beside the point: **the only way out of `docker logs -f` is ctrl+c, and
a suspended TUI does not intercept it** — so leaving the follow killed DevDesk
outright, and gave the terminal back in whatever mode the child had left it,
after which keys stopped answering. Observed, not theorised. A capability whose
only exit kills the application is not one.

Following is therefore `ctrl+r` on a timer: the same `loadCmd`, the same
`DocumentLoadedMsg`, the same handler, plus a `followTickMsg` — the ports tab's
shape. Three things follow from it, each with a test:

- **The generation ends a loop, not the flag.** `tea.Tick` blocks its whole
  interval, so a tick scheduled before `F` stopped still arrives; restarting
  before it lands would leave two loops reading for the life of the view.
  `stopFollowing` bumps `followGen` and is the one place following is turned
  off — `esc` included, since the router keeps this view and a loop left behind
  it would shell out every interval for a document nobody is looking at.
- **A followed document lands at the bottom**, where the new lines are. Every
  other arrival lands at the top, because a first load, a reload and a
  timestamps toggle all mean "here is the document".
- **`m.loading` stays false on a follow read.** The footer dot belongs to a
  load the user waits on, and one blinking every two seconds reads as a fault in
  the thing that is working. `Following — F to stop` is what says the pane is
  live, derived per frame rather than posted (Rule 128).

The trade is stated rather than discovered: this polls, so a line can wait up to
one interval and a burst longer than `logsTail` is missed between two reads. `V`
still streams, and `less` is left with `q` rather than ctrl+c.

**A log line with no level inherits the one above it.** This is what the filter
rests on: a stack trace is a dozen unlevelled lines, and `≥ warn` swallowing them
destroys exactly what the log was opened for. The chain breaks on a blank line —
otherwise one ERROR colours half the file. A line before any level is
`LevelUnknown` and passes **every** filter. The cost, stated rather than
discovered: a genuinely unrelated unlevelled line after an INFO goes with it.

`v` cycles a **minimum** (`all → trace → debug → info → warn → error`), not four
toggles: that is what "verbosity" means and log levels are monotone. One
`FilterBar` token (Rule 136), gone at `all`.

**Six kinds are declared, never sniffed**: `KindLog`, `KindYAML`, `KindTOML`,
`KindMarkdown`, `KindDockerfile` and `KindShell`. "This looks like a log" is not
decidable, and neither is "this looks like YAML" — a file opening with `---` is
Markdown front matter as often as a YAML stream, and a `[section]` line is prose
in half the files that hold one. The registry `provider` field is the precedent.
JSON and XML keep a content sniff, but only for a file with **no extension**: a
`.md` opening with a tag is not a broken XML document, and saying so would be
noise. Hence `detection.Declared` — a parse failure is reported only when the
*name* claimed the kind.

**A name declares in two ways, and the basename is read first.** `Dockerfile`
carries no extension at all, and `Dockerfile.dev` carries `.dev` — which is in no
table, so an extension-first lookup would settle it as plain text before the name
was ever read. Hence `basenameKinds` and the `dockerfile.` prefix ahead of
`extensionKinds`. A dotfile goes the other way round and lands in the extension
table, because Go's `filepath.Ext(".bashrc")` returns the whole name; which table
holds it is an implementation detail, that it is found is not.

**The shebang is the one exception, and it is written down as one** — in
`sniff()`, in `TestAShebangDeclaresAShellScript`, and here. `#!/usr/bin/env bash`
is not an indication of what a file resembles: it is the file naming the
interpreter it is to be run by, which is an extension's standing minus the
extension. It applies only where `sniff` already did — a file with no extension
at all — and only to a short list of shells, because answering a
`#!/usr/bin/env python` with the bash lexer would colour a Python file wrong,
which is worse than leaving it plain since it looks deliberate.

**YAML, TOML, Dockerfiles and shell scripts are coloured, and have no tree.**
`Structured()` excludes YAML and TOML by decision, not by oversight: both have a
structure, but neither has a parser *here* that preserves the file's order, and
order is content (below). `yaml.v3` could do it — `yaml.Node` keeps order and
comments, and it is already a dependency — while TOML would cost another one.
Until that is worth doing they are text with the colour on, and `f` is hidden for
them (Rule 130). A Dockerfile and a shell script are not excluded from anything:
they are programs, and a program is read in its own order.

The class mapping is **read off the lexers**, not guessed, and each kind added
has said something the guess would have missed:

| Kind | What the reading found |
|---|---|
| YAML | nothing to do — keys arrive as `NameTag`, scalars as `Literal`, `true`/`null` as `KeywordConstant` |
| TOML | every key, table headers included, arrives as `NameOther`, which fell through to `ClassText` — a TOML coloured everywhere except the thing worth colouring |
| Markdown | the whole `Generic` category was unmapped, so a Markdown arrived very nearly colourless |
| Dockerfile, shell | instructions and `if`/`fi` arrive as a **bare `Keyword`**, and a shell variable as `NameVariable`, which fell through to ordinary text |

Neither the JSON nor the XML lexer emits `NameOther`, so the mapping is not
guarded on the kind; the classification tests are what keep that true. No
dependency and no binary growth for any of it: chroma embeds every lexer already,
which is what the +4.0 MB below bought.

**`Keyword` and `KeywordConstant` are separated, and the test is equality.**
`KeywordConstant` is `true`, `false`, `null` — a value, so `ClassLiteral`; every
other keyword is a word of the language, so `ClassKeyword`. The split could not
disturb what already worked, and that is checked rather than hoped: the JSON,
YAML, TOML and XML lexers emit `KeywordConstant` and never a bare `Keyword`, and
`TestAKeywordConstantIsStillALiteral` is what keeps it so. Written the obvious
way it would have been wrong — chroma implements a sub-category as
`t/100 == other/100`, so `InSubCategory(KeywordConstant)` answers **true for every
keyword there is** and silently swallows the other branch. `ColorSyntaxKeyword`
aliases `ColorPrimary`, the literal's colour: invisible in the default theme, and
a name for a theme that wants to separate them — the argument already made for
`ColorFooterError` against `ColorError`.

**Five classes carry a text attribute rather than a colour**, and Markdown is why:
once the rendered display has taken the `**` and the `~~` away, weight and
strikethrough are the only thing left saying two runs were ever different, and a
hue would say it less — a bold word is bold in any theme. `ClassStrong`,
`ClassEmph` and `ClassStrike` therefore keep `ColorText` and set `Bold`, `Italic`
and `Strikethrough`; `ClassHeading` takes `ColorSyntaxHeading` and bold both.
They still set a background like every other style (Rule 115), which is exactly
what an attribute-only style invites you to forget —
`TestEveryRenderedStyleCarriesTheAppBackground` asks each of them directly.

**`Tokenize` coalesces adjacent runs of one class**, and that is not tidiness. The
markdown lexer ends its inline rules with a catch-all single-character
alternative, so ordinary prose comes back **one token per character**: at the
5 MiB `MaxSize` ceiling that is millions of `Token` values for a paragraph that
is a handful of runs. `TestAdjacentRunsOfOneClassAreCoalesced` counts them. It
preserves the concatenation invariant — only the boundaries move — and drops the
empty runs several lexers emit between groups. `Match` is deliberately not
consulted: `Tokenize` never sets it, `MarkMatches` does, after the filter.

**Order is content.** Both parsers read a token stream (`json.Decoder.Token`,
`xml.Decoder.Token`), never a decoded value: `map[string]any` loses the file's
order. That is also why the tree's columns declare **neither `Less` nor
`Search`** — sorting would destroy what the parser took care to keep, and a text
filter would hide parents and orphan their children. `.` and `/` are unbound in
the tree, and Rule 138 says so by omission.

**The tree is a `datatable`, the text pane a `viewport`.** The tree qualifies for
a reason worth stating: **a tree cell carries exactly one syntax class**, so one
`Style` per cell is enough — `datatable` cannot express several colours in one
cell and never has to here. The text pane is not a table, so Rule 122 does not
apply; Rule 115 does, and every token style sets its background.

**Wrapping happens on tokens, never on coloured text.** A styled line cannot be
cut: the measure counts an escape's bytes as width and the cut lands inside the
sequence — Rule 122's hazard, one layer up. `docLine` keeps a line as spans,
`wrapTokens` splits it while it is still plain, and the colour goes on after.

**chroma is a lexer and nothing else.** Its formatters emit their own ANSI and
resets, and a reset mid-line takes the app background to the margin (Rule 115).
The `TokenType → TokenClass` mapping was **read off the lexers**, not guessed:
JSON and XML both emit `NameTag`, for a key and for a tag respectively, hence the
`kind` parameter.
The invariant everything rests on — concatenating the tokens reproduces the input
exactly — has a test of its own. Cost: **+4.0 MB** on the binary (19.9 → 24.0),
because chroma embeds every lexer.

Syntax colours are **semantic aliases assigned in `ApplyTheme`**, like
`ColorChartBg`: no theme file gains a key. Log levels get none —
`StatusErrorStyle`, `StatusWarningStyle` and `DimStyle` already mean that.
`ColorSearchMatch`/`Fg` are the same kind of alias.

**A search filters and highlights, and one rule decides both.** `MatchRanges` is
the only thing that says a line matched, and it says *where* in the same answer:
the filter is `len(ranges) > 0`, so "a line the search kept carries at least one
highlighted occurrence" holds by construction. Two calculations for one question
is what `scan.Categorize` and `Result.SecretVerdict` each had to undo, and the
symptom was identical both times — something counted in one place and absent from
the other. Here it would be a line kept with nothing visible in it.

The consequences, each with a test:

- **A match is one more span, never a colour laid over a finished line.**
  `MarkMatches` cuts the tokens while they are still plain, for the reason
  `docLine` exists at all. It runs *after* the filter, so only on the lines about
  to be drawn, and it keeps Tokenize's byte-for-byte invariant.
- **`matchStyle` overrides the class and the level both.** A log line comes out as
  level, match, level: the level still carries the rest of it, so an ERROR is
  still picked out at a glance, and a search invisible in a log would be missing
  precisely where the lines are longest.
- **`c` has no say over it.** An occurrence is not syntax colouring; turning the
  colours off is how someone reads a document as plain text, and a search they
  then could not see would be the one thing that cost them.
- **Cutting a token copies it** (`withText`, `appendSpan`) rather than rebuilding
  a literal. A literal has to name every field to keep it, which is how a
  highlight works right up until the line is long enough to wrap — the one case it
  exists for. Byte offsets, not runes: a token holds a string. And when
  `strings.ToLower` changes a string's length in bytes (`İ`), the search falls
  back to a case-sensitive one rather than pointing beside the match.
- **The case is a parameter of that same call** (`s`, §3.53), never a second
  reading in the view. It decides which lines survive *and* which spans are
  highlighted, so a filter consulting the flag on its own would be exactly the
  second calculation the rule above exists to prevent. It re-filters the query
  already in force rather than clearing it: comparing the two readings is the
  whole reason to press the key. The `İ` guard belongs to the folding branch
  alone — the sensitive one never folds, so it has nothing to be exact about.

**The bar carries what is filtering, and the two tokens are built together.**
`syncFilterTokens` emits the verbosity token and the `Aa` token in one pass
rather than each toggle setting its own: the bar disappears when nothing is
active (Rule 136), so what has to be right is *which tokens exist at all*, and
that is one question with one answer.

**Line numbers are the document's, and the gutter is not text** (§3.53). `n`
draws them, `docLine.Num` carries them, posted once in `buildLines`. Four things
follow, each with a test:

- **A filtered pane does not renumber.** The numbers keep gaps where a search or
  a verbosity dropped lines — that is the only reading that lets a line be quoted
  by its number, and it is what the gutter is for.
- **The gutter is not searchable, by construction.** It never enters
  `docLine.Plain`, so `MatchRanges` cannot see it. The cheap implementation —
  prefix, then filter — would pass every other test of the feature.
- **The gutter comes off the width before the wrap**, not after. `wrapTokens`
  counts runes and knows nothing about what is put in front of a segment, so
  wrapping at the full width and prefixing afterwards pushes every row past the
  right margin by exactly the gutter — on every line, which reads as a border
  fault rather than as a gutter one.
- **A wrapped line numbers its first row only.** A number says where a source
  line *begins*; repeating it would claim the document holds several lines
  bearing the same one. Dim, like every other value that is on every row.

**`g` goes to a line, and refuses twice rather than doing something adjacent.**
The prompt is a **mode**: it claims every key before the pane sees one, the way a
confirmation modal does, so a digit cannot also scroll and `esc` closes it rather
than leaving the viewer. `rowOfLine`, rebuilt with the pane, is the only thing
that knows where a document line landed — a row is not a line once a filter has
dropped some and a wrap has split others — and it holds the **first** row of a
wrapped line, so a jump never lands inside one.

| The number | What happens |
|---|---|
| empty | nothing, in silence — a change of mind, not a mistake |
| past the end | `Document has N lines` |
| hidden by the filter | `Line N is hidden by the filter`, and **nothing moves** |
| on screen | that line goes to the top of the pane, as `less` does |

The hidden case is the one worth keeping written down: scrolling to the nearest
visible line would report success while putting a different number under the
cursor, which is D20's shape — an absence rendered as something else. The user
can lift the filter, or not.

**The prompt takes the filter bar's slot, exclusively.** Both are one line inside
`components.BarFrame` — extracted from `FilterBar.View()`, so the rectangle that
closes the viewport has one implementation — and `GetFooterHeight` answers 2
either way. That is what stops the pane resizing under the reader when the prompt
opens over an active search. `InEditMode` counts it, and the router joins the
viewport border to it because the footer opens with a `BarFrame`
(`components.OpensWithBarFrame`).

**`g` was a retired vim alias, and it came back with a different meaning.**
§3.26 removed `g`/`G` as aliases of `home`/`end`; here the letter opens a prompt
and the jump takes an **argument**, which is precisely what `home` and `end` do
not cover. So it leaves `keymap_test.go`'s `retiredAliases`, with its reason
written there — the shape of `H` returning to `free` in §3.47, taken the other
way round. `j` and `k` stay retired: they are `down` and `up` under another name.

Three key collisions were resolved rather than accepted: follow moved `f` →
`F` (`ctrl+r` and `F` read as *reload once* / *keep reloading*); `h`/`l` are
unbound because no bare letter is navigation and no lowercase letter acts
(§3.26), hence `c` for coloration; and `q` closes nothing — it is the
application's quit key, and the logs pane was the one screen that ate it.

**What this deleted.** The containers logs pane — `viewState`, its `viewport`,
wrap, ANSI stripping, scroll keys, reload, follow, timestamps and the external
pager — moved here whole; `containers/update.go` went from 707 to 548 lines.
`wrapLines` and the ANSI/CR normalisation were **moved**, comments included:
their reasons apply to any text this application shows. Every `docker inspect`
pager path is gone, Windows temp files included. `V` survives for logs alone,
because `less` handles a gigabyte and follows it.

**`V` pipes an argv into the pager, with no shell (OC-84, DEVDESK-801).** The
first design handed `sh -c "<engine> logs ... | ${PAGER:-less} -R"` (and
`cmd /c` on Windows) to the terminal, which put the container ID, the engine
path and the `PAGER` value on a shell command line. That path is gone.
`Pageable.PagerFeed() (*exec.Cmd, error)` replaces `PagerCmd`: for the logs
source it is `docker.LogsCmd(ID, logsTail)`, which validates the ID with
`IsContainerID` (`ErrInvalidContainerID`) and builds `<engine> logs --tail N ID`
through the runner, with no stream set. `openPager` then:

- resolves the pager with `pager.Resolve(cfg.App.Pager, os.Getenv("PAGER"),
  runtime.GOOS)` (config, then `PAGER`, then `less -R`, `more` on Windows; see
  `configuration.md`, `app.pager`), reports an unreadable or empty one in the
  footer, and never falls back to another program;
- looks the program up with `exec.LookPath` **before** asking for the feed, and
  reports a missing one in the footer (`Cannot find the pager — ...`);
- asks the source for the feed and reports a refusal in the footer, level Error
  (`Pager refused — <reason>`);
- returns `teaexec.Pipe(feed, pager, ...)`: the feed is started first with its
  stdout and stderr on one pipe (what `2>&1` did), the pager second with that
  pipe as stdin, and when the pager ends the feed is killed and waited for, so
  `logs` never outlives the pager. Only the pager's error comes back.

The guard `pager_guard_test.go` fails on a shell name, a `-c` or `/c` flag, or a
pipeline fragment among the string literals of `update.go`, `viewer/source.go`
and `containers/sources.go`. The Windows quote trap of the old design (Go's
`\"` escaping against `cmd.exe`) no longer applies, since no string is parsed
by `cmd.exe`; the temp file went earlier, because `more` reads a pipe.

A failed pager is now **reported** (`Pager failed — check logs`). One that
cannot start comes back in milliseconds and is indistinguishable from one the
user quit at once, which is exactly how a command line broken since the day it
was written went unnoticed — the log line was there all along, and nobody reads
a log to find out why a key did nothing.


## A failed load says why when the source can (OC-24, DEVDESK-822)

`loadErrorMessage` (`internal/ui/viewer/update.go`) names the two refusals it owns (`File is too large to view`,
`Not a text file`), then reads an optional `UserMessage() string` from the error through `errors.As` and shows that
sentence (through `components.Printable`: control and bidi characters become `?`, an escape sequence is stripped, and a sentence that is empty after that is the generic one) at level Error (a container's inspect with the daemon down: `Cannot reach the Docker daemon — is it running?`).
Any other failure, an empty sentence included, stays `Failed to open — check logs`. The viewer imports no engine package
(`TestTheViewerDoesNotImportDocker`): the source's error says what may be shown, and `docker.UnavailableError` is the
one that does. The log line uses `LogText()` of the error when it has one (the redacted cause), `Error()` otherwise.
