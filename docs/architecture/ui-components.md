# The footer and the tables — shared UI components

> DevDesk architecture notes. Referenced from `.claude/CLAUDE.md`;
> read this file when working on the code it describes.

## Le footer — `components.FooterMessage`

One line of state below every viewport, and **one implementation**. There were
eight, one per view, each with its own pair of fields, its own clear message and
its own lipgloss block — which is precisely how the errors ended up left-aligned
everywhere while the notices were centred: nobody ever centred the error branch,
in any of the eight.

```go
type Model struct { footer sharedcomponents.FooterMessage }

// From Update() only (Rule 110). The Cmd is the expiry timer; a message set
// without it never clears.
return m, m.footer.Error("Failed to load — check logs")
return m, m.footer.Warn("Scan already in progress")
return m, m.footer.Info("Image pulled: " + name)

m.footer.Handle(msg)                              // consumes its own expiry
m.footer.SetBlinkPhase(msg.Blink)                 // from the jobs.FrameMsg handler (Activity)

// From View(), read-only. Always one full-width, centred line — empty included,
// because Rule 124 budgets one whatever it holds.
m.footer.View(width, m.status())
```

**Three levels, defined by what happened rather than by how it feels.** An
`Error` is an operation that failed or was refused by the system; a `Warn` is an
action that cannot be honoured as asked while nothing failed — a precondition
unmet, something already running, a setting with no meaning here; `Info` is a
neutral fact or a success.

| Level | Colour |
|---|---|
| Error | `ColorFooterError`, the **CRITICAL** severity red |
| Warning | `ColorFooterWarn`, the **MEDIUM** severity orange |
| Info | `ColorFooterInfo` — `ColorText`, the ordinary text colour |

The three are **semantic aliases assigned in `ApplyTheme`**, like the viewer's
syntax colours: no theme file gains a key. They alias the **severity** colours
rather than `ColorError`/`ColorWarn`, which the default theme makes identical —
the choice is invisible today and stops being so in a theme that separates them.
Info is `ColorText` because `ColorHighlight` carried it before and is a yellow
one notch from the warning's orange: the two levels were indistinguishable.
Info is not bold, the other two are.

**Green is gone from every footer.** It belongs to status icons (Rule 121); the
security view's status line was the one place it leaked in.

**The expiry is identified.** `ClearFooterMsg{ID}` only clears the message it
was started for, which is what makes the type safe to share between packages —
and what fixes the defect all eight local implementations had: a message set at
t+2.9s was wiped at t+3s by its predecessor's timer.

**`Status` is the second argument, and it has no timer.** A progress line, a
hint, a table loading its rows — these are states the view derives on every
frame, not events. A batch outlives the three seconds a message gets, so a line
set when the first repository started would clear while the tenth was still
fetching. It is a parameter rather than a field because it is derived: the
containers progress line (`progressLine()`, ex `actionLine()`) comes from `BusyLabels()`, which changes with no event to
push it on.

Precedence inside `View`: **error → warning → info → status**. A failure the
user has not read yet matters more than the progress of what is still running.

**A table's load is a footer status** (Rule 139). The table stays
on screen: a body that swapped itself for a loading screen or a message lost its header and its
columns for the length of every `ctrl+r`, then got them back. The empty state
(`No images found`) is therefore conditional on the load being over, or the
table announces the absence of what it is in the middle of fetching.

**`Status.Activity` is the only footer mark** (DEVDESK-341, DEVDESK-377):

| Field | Renders | Fed by |
|---|---|---|
| `Activity` | the `indicator.Running` dot, `●` or `○`, with the glyph, colour and background of the row dots (`indicator.Glyph`, `indicator.Style`), then a space | `FooterMessage.SetBlinkPhase(on)`, called from the view's `jobs.FrameMsg` handler with `msg.Blink`. Without a call the dot is steady on |

The braille spinner API is removed: `Status.Spinner`,
`FooterMessage.spinnerFrame`, `SetSpinnerFrame`, `theme.SpinnerMessage` and
`theme.SpinnerStyle` no longer exist. `Activity` is dropped when `Detail.Glyph`
is present (the selected row's own dot already moves), and it comes after the
timed messages in the precedence. It is for every load: work the router tracks
(jobs) and a view's own load (`WantsBlink()`). The router runs its 500 ms chain only if `jobs.Running() > 0` or the
view on screen answers `WantsBlink()`, so an `Activity` status that does not
come from a job needs `WantsBlink()` or the dot stays fixed (see `app-shell.md`,
"A row dot or a footer mark").

**Width.** `●` and `○` are one column wide and measure the same, so the phase
never shifts the text. `View` budgets `theme.StringWidth(glyph) + 1` columns
for the dot, and shrinks the centring target by
`theme.StringWidth(glyph) - lipgloss.Width(glyph)` (the East Asian ambiguous
width correction, as for a detail line) so the line is `width` columns for
`runewidth` too.

**`FooterMsgDuration` is an exported var, and only tests touch it.** `tea.Tick`
blocks for its whole duration and `testutil.Msgs` runs every command it is
handed, so a test inspecting a Cmd that carries the timer paid three real
seconds — four did. A test that wants to see a message expire builds
`components.ClearFooterMsg{ID: m.footer.ID()}` instead; one that must drain the
Cmd calls `testutil.FastTimers(t, &components.FooterMsgDuration)` **before the
`Update` that builds the Cmd**: the timer starts when `PostFooter` or
`FooterMessage.set` builds the `tea.Tick`, not when the Cmd runs, so shortening
the duration afterwards leaves the three seconds armed (DEVDESK-644: seven
`internal/app` tests lost about 3 s each that way; `requireNoRealFooterWait`
in `internal/app/footer_timer_guard_test.go` now fails a test that takes over
1.5 s).
`TestAMessageGetsThreeSeconds` pins the production value.

**The bilan of an action on several containers (OC-52, DEVDESK-867).** `FooterMessage.Batch(verb, report, names)` is the bilan of an action on several containers: the sentence of `BatchSummary`, level Info when everything was done,
Warning when something failed, the batch was cut or the engine went away with something done (or nothing was done and nothing failed), Error when nothing was done and something failed or the engine went away. It arms one timer and is protected from the
list refresh like a removal bilan (`ClearUnlessRemoval`). The progress while it runs is `BatchProgressLine(verb, n, total)` (`Stopping 2 of 4`), derived by the view in `status()`
with the activity dot, never a timed message. The grammar is in `network.md`, "Actions on several containers".

**The line a successful action ends with (OC-34, DEVDESK-832, WCAG 4.1.3).**
`FooterMessage.Succeeded(past, kind, name)` sets `<Past> '<name>'` at level Info
(`Stopped 'web'`, `Deleted 'api'`; the text is `components.SuccessLine`, the name
drawn through `Printable`, and `<Past> the container|image|volume|network` when
nothing printable is left of it) and returns the one expiry timer. Like the bilan
of a removal it is protected from the list refresh that follows the action:
`ClearUnlessRemoval` leaves it, and only its own `ClearFooterMsg{ID}` or a later
message set by `Info`, `Warn`, `Error` or `PostFooterMsg` removes it. It replaces
an Info on screen (the bilan of a `P` included) but **never a Warning or an
Error**: then it sets nothing and returns nil, so no second timer is armed
(Rule 128). A view calls it from `Update()` when the engine answers (not when the
action starts) and puts the returned Cmd in the batch before the list refresh;
creations and pulls are not covered. The router delivers the expiry of a message set off screen to Containers and OCI (`routeFooterClear`, `app-shell.md`), or the line would wait for the next message once the user is back.

Two source-level tests hold the line, on the model of `internal/ui/keymap`'s:
`TestNoViewStylesItsOwnFooterMessage` fails on a `StatusErrorStyle`,
`StatusOKStyle`, `StatusWarningStyle` or `ColorHighlight` inside a
`RenderFooter`/`renderInfoLine`/`renderInfoText`, and
`TestNoTableViewRendersALoadingBody` fails on a loading body in a table view.
There is no declared exception. Two guards in `internal/app/activity_guard_test.go`
keep the spinner gone: `TestNoViewImportsTheBubblesSpinner` (no file under
`internal/` imports `charm.land/bubbles/v2/spinner`) and
`TestRemovedSpinnerSymbolsStayGone` (no `Spinner`, `spinnerFrame`,
`SetSpinnerFrame`, `SpinnerMessage` or `SpinnerStyle` identifier under
`internal/ui`).

## Tables — `internal/ui/datatable`

The shared mechanism behind the application's tables: column widths, sorting,
sort arrows, filter matching, cursor clamping and cursor-to-object resolution.
`theme.DefaultTableStyles()` and friends still own the *look*.

```go
datatable.New(datatable.Config[T]{
    Columns: []datatable.Column[T]{{
        Title:  "Name",
        Sizing: datatable.SizingContent, // or SizingFixed — no default (§3.45)
        MinWidth: 20,   // a floor now, and the exact width of a Fixed column
        MaxWidth: 48,   // 0 = no ceiling; only meaningful on SizingContent
        Optional: false, // true = droppable before any column that is not
        TruncateHead: true, // cut the start, for values told apart by their end
        KeepSuffix: func(x T) string { … }, // nil = none; a fixed suffix kept whole when the cell is cut
        Flex:   1,      // share of what is left once everyone has what it wants
        Cell:   func(x T) string { … },  // plain text — Rule 122 by construction
        Style:  func(x T) lipgloss.Style { … }, // nil = the table's own colours
        Less:   func(a, b T) bool { … }, // nil = not sortable
        Search: func(x T) string { … },  // nil = not searchable
    }},
    SortColumn:     0,
    SortDesc:       false, // true opens on the descending order
    SelectedStyles: func(x T) table.Styles { … }, // e.g. TableStylesForSeverity
})
```

### Every column declares its nature (§3.45)

`Sizing` has **no default**, and `TestEveryColumnDeclaresItsSizing` — a source
test over `internal/ui`, on `internal/ui/keymap`'s model — fails naming file,
line and column title. The zero value could have meant something and both
candidates are worse than the absence: "fixed, never dropped" leaves no column
droppable so the last resort decides everything, and "content, droppable" makes
the identifying column of twenty tables removable by default. That is D12 under
another name.

| | `SizingFixed` | `SizingContent` |
|---|---|---|
| **not `Optional`** | `CRIT`, `Secrets`, `Scanned` | `Target`, `Interface`, `Name` |
| **`Optional`** | `RX err`, `TX err`, `Kind` | `IPv6`, `Mountpoint`, `Remote` |

`Fixed` + `Optional` is what ruled out a single three-valued enum: the interface
error counters have an exact width *and* are the first thing worth losing.

**The degradation, in order.** Content columns shrink towards their `MinWidth`,
truncating; then whole columns are **removed**, the `Optional` ones first and
always the rightmost, and the budget is solved again — a removed column hands
back its two padding cells, which is what closes D61; then, when only columns
nobody marked optional are left, they go too, still right to left. That last
step makes the declaration a preference rather than a guarantee, deliberately:
fewer columns that are right beats every column wrong, and truncating a fixed
column instead renders `142` as `14…` with nothing on screen to say so.

**`DropFirst` is the one exception to "always the rightmost" (§3.71).** An
`Optional` column carrying it goes before every other `Optional` one, wherever
it sits. Right-to-left works because a table's column order *is* an order of
importance — true of every column whose place is chosen by what it **is**, and
false for one whose place is chosen by what it **illustrates**. The containers
gauges have to sit beside the numbers they draw, in the middle of the row; left
to position alone they would outlive the four I/O counters to their right, which
is backwards for the most expendable thing on the line. It is a bool and not a
rank: two tiers is what the case needs, and an int would invite every table to
number its columns against each other.

**`YieldsToContent` moves the moment, not the order (DEVDESK-128, D93).** By
default a shortfall is taken from the `SizingContent` columns first and a column
is dropped only when they are all at their floor. An `Optional` column carrying
`YieldsToContent` reverses that for itself: while it is the column `drop()`
would remove next, the solver cuts only the *Optional* content columns and, if
that is not enough, drops it before any required content column is cut below
its widest value. The drop order is untouched (`dropAt` is shared by `drop` and
the decision, so they cannot disagree); the flag only works on a prefix of that
order, and once the next column does not carry it the solver is the old one.
Flag at false: strictly unchanged. Only the agents table sets it (Cache write,
Est. cost, Cache read, In, Breakdown). Not global, because measured over 2,822
solver inputs a global rule changed 41 layouts in 7 tables.

**A kept column never goes under one cell.** A column at zero renders nothing
while its padding has already been spent — D61 word for word — so "too narrow to
serve" and "not there" have to stay different states, and the second one is a
removal.

**`MinWidth` keeps its name on a `Fixed` column, where it *is* the width.**
`Width` would be *false* on a content column that grows past it; `MinWidth` is
merely redundant where the minimum happens to be the maximum. A redundant name
is bearable, a false one is not.

**`MaxWidth` has no default and `0` means no ceiling.** One chosen globally
would apply to columns nobody has looked at, and a full IPv6 address is 45
cells — so the first "reasonable" default re-truncates exactly what the
measurement was for. It is set only where values are genuinely unbounded:
`Image` in containers, `Name` in the images list, `Target` in the `:sec`
inventory.

**`TruncateHead` is per column, not derived from `Sizing`.** A URL, an image
reference and a path share their prefix and are told apart by their end; an
address is identified by the network it starts with. It cannot be left to `Cell`
either — `Cell` does not know the width it will be rendered at, and that is what
makes the value measurable.

**`SetColumnHidden(i, hidden)` takes one column out of the layout for as long as a
view says so (DEVDESK-750).** A hidden column has width 0, no header, no cell and no
padding: `solveWidths` starts its `kept` list without it, so its two cells of padding go
back to the others and `RenderedWidth()` stays `width - 2` (Rule 116). It differs from
`Optional`, which is the solver's decision for lack of room; this is the view's decision
for lack of purpose, as the `:sec` findings table does with its `File` column off the
Misconfigurations tab. The first column cannot be hidden and an index out of range changes
nothing. `CycleSort` and `SetSort` skip a hidden column, and hiding the sorted column puts
the sort back to none. The caller resizes afterwards; `resizeFindings` does it in the same
call as the hide. Tested in `hidden_test.go`.

**`SetColumnWidth(i, width)` gives a `SizingFixed` column the width its data needs (GG-17b).** A fixed
column states its width in `MinWidth` when the code is written; the lanes of a commit graph are as wide
as the widest row the view drew, which only the view knows. The method changes that one number and lays the
table out again at the width it has, so the rows still span the viewport (Rule 116) and the solver treats
the column as fixed: it is never shrunk, and the first column is never dropped. A content column, an index
out of range and a width under one change nothing, and the caller's `Config.Columns` is copied before the
write. Tested in `column_width_test.go`.

**`KeepSuffix` keeps a fixed suffix whole when a cell is cut (DEVDESK-579,
NX-12).** `func(T) string` returns the suffix the row's cell ends with (`""` or a
nil func for none). When the cell is wider than the column and really ends with
it, only the part in front of the suffix is cut, from the end `TruncateHead`
says, and the suffix is appended whole: `nexus-production (group)` in a 16-cell
column renders `nexus-p… (group)`, never `nexus-production …` or `(grou…`, which
would read as another value. The alias gets whatever room the suffix leaves (the
marker alone at the least); a column no wider than the suffix cannot keep it and
is cut as usual. Padding, when the cut text is short, goes at the end of the
cell as everywhere. It is a cut rule, not a sizing rule: `Sizing`, `MinWidth` and
the solver are untouched, and the cell stays plain text (Rule 122). The Registry
columns of the registry browser's image and tag tables use it with the group
unit's ` (group)` suffix (`internal/ui/oci_resources`, `groupUnitSuffix`).
Tested in `keep_suffix_test.go`.

### When the measurement is taken

`Cell` is called once per cell of every visible row, off screen included, so it
is officially **pure and cheap**. Nothing can check that — it is an arbitrary
closure — so it is a sentence in the package doc rather than a test.

The hard half is *when*. `datatable` cannot tell a two-second refresh from a
change of population: both arrive through `SetItems`. So:

| | Measures again |
|---|---|
| the first non-empty population | yes — otherwise the table sits at its `MinWidth`s for the life of the view |
| `Resize` | yes — the user just changed how much room there is, and the content has not moved |
| a search edit, a token toggle | yes — a user action on a settled population |
| every other `SetItems` | **no** |
| `Remeasure()` | yes — the view saying the population changed for a reason |

`Resize` being a measurement moment removed half the wiring the entry expected:
several views already call `Resize` right after `SetItems` because they
recompute their height, which covers registries, netdiag's results and the
browser's tags for free. Four explicit `Remeasure()` calls are left — the
explorer's drill-down, `ws`'s change of directory, `:sec`'s change of tab, and
the viewer tree's fold. The tick-refreshed tables (containers, ports,
interfaces, status) call no `Resize`, so they do not measure again, which is
exactly the property wanted.

`ws` had to detach `refreshRows` from `setEntries` for this: both went through
one point and one of them arrives several times a second while a scan runs, so
measuring there would have moved the columns at the scan's rhythm.

The cost is written down rather than discovered: a value that grew between two
measurements stays truncated until the next one.

### Rule 116 is stated on the rendered span

`RenderedWidth()` is what the table's lines actually span, and it is what a
view's layout test asserts on. Summing the declared columns and adding two each
is the tempting version, it is what all eleven of those tests did, and it is
wrong the moment a column is dropped: the dropped column renders nothing and its
padding goes back into the budget, so the formula asks for less than the line
spans and fails on a layout that is correct. That disagreement was D61 seen from
the other side.

`SortDesc` exists for count columns: ascending is their useless end, and cycling
`.` past it on every open is not a default.
`Column.DescFirst` is the same idea per column: the first `.` that lands on the
column sorts it descending, the second ascending, then on to the next sortable
column. A table that opened sorted never goes back to "no sort", DescFirst or
not; one that opened unsorted returns to it after the last column. Meaningless
without `Less`. The `:agent-usage` agents table uses it on `Total`. A direction with no sortable column
to apply it to is dropped with the column, or the first `.` opens descending
with the arrow on nothing.

**A sortable column's `MinWidth` is not its whole ask.** `titleFor` appends a
sort arrow the view never accounted for, so `solveWidths` reserves
`width(Title) + 2` for any column with a `Less` — otherwise a narrow one renders
`CRIT ▼` into five cells and loses exactly the character that says how it is
sorted. The reserve applies whether or not the column is the sorted one, so
cycling `.` does not resize it and shift every column beside it.

**The package renders its own rows** (`render.go`), and that is what makes
`Style` possible at all. `bubbles/table` measures a cell with `runewidth`
*before* styling it, and runewidth counts an escape sequence's bytes as width: a
seven-cell string carrying a colour measures 28, so it is truncated in a column
twice wide enough and the cut lands inside the escape — the unterminated
sequence then bleeds over every row below. That is Rule 122, it is a
`bubbles/table` limitation rather than a Bubble Tea one, and Bubbles v2
(`charm.land/bubbles/v2`) has the same line. Inverting the order — `Cell` is measured while plain, `Style`
is applied to the finished cell — makes the failure unexpressible instead of
forbidden by review.

**Bubble Tea / Bubbles / Lip Gloss v2 (DEVDESK-201).** Components keep
`View() string`; only top-level views have `Render()` and a `View() tea.View`
(see `app-shell.md`). Colours are `color.Color`. Sizes go through accessors:
`textinput.SetWidth(n)` and `Width()`, `viewport.SetWidth/SetHeight` and
`Width()/Height()`, not field assignment. `lipgloss.Place` takes
`WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground))`
(Rule 115). The table measures, cuts and pads by grapheme clusters
(`ansi.FirstGraphemeCluster`, `ansi.GraphemeWidth`), the width `x/ansi` gives
Lip Gloss and the viewport, so VS16 emoji agree (Rule 116, DEVDESK-280,
D128). `ansi.Truncate` and `ansi.TruncateLeft` are not used for the cut:
`ansi.Truncate` overflows on keycaps (`1️⃣2️⃣3️⃣` at width 3 gives 5 cells),
and `ansi.TruncateLeft` keeps a wide cluster that straddles the cut. The `theme.*` width helpers still use
`runewidth` and still count a VS16 emoji as 1 cell.

bubbles is still the state: rows, columns, cursor, focus and height. What moved
here is the drawing and the scroll offset (`clampOffset`), which its viewport
kept unexported. `Table()` reports the same thing it always did.

Two consequences worth keeping:

- **`Style` is not consulted for the selected row.** That row goes to
  `styles.Selected` whole, and a colour inside it closes with a reset that takes
  the selection background with it for the rest of the line. The highlight
  answers "where am I"; no per-cell colour is worth ending it mid-row.
- **Every cell on an unselected row carries an explicit background.** lipgloss
  does not inherit one (Rule 115) and the app's viewport style only reaches
  cells that emit nothing, so one coloured cell would otherwise strip the
  background from everything to its right. A column declaring only a foreground
  gets `ColorBackground` filled in.

A colour that appears on every row informs no one: a zero count, a `-` and a
never-scanned target are `DimStyle`, the nominal majority state (a `running`
container) keeps the default text colour, and the colour is spent on what is
worth spotting without reading.

**`Cut` and `TailStyle` give a cell two colours instead of one, and still measure
before colouring.** They exist for one caller — the containers load gauges
(§3.71): the fill takes `Style`, the track takes `TailStyle`, and `Cut` says
where the first stops, in cells, of the *already-fitted* text. This is not the
gradient Rule 122 forbids — nothing styled is ever measured, `Cut` reads a
plain string exactly as `Style` does — it is the same "measure first, colour
after" order applied to two runs instead of one. `splitCellRun` pads each run's
own outer edge with a literal space rather than `Style`'s `Padding(0, 1)`,
because two independent `Padding` calls would open a two-cell gap where the
runs meet. Neither `Cut` nor `TailStyle` is consulted on the selected row, for
the same reason `Style` is not.

**`Spans` generalises this to N runs.** `Column.Spans(item) []Span` returns
`Span{Width, Style}` values: each paints `Width` cells of the already-fitted
text, left to right, and the cells after the last span take `Style`. Negative
width counts as 0, zero renders nothing, a span past the end is cut; widths are
rune counts, so the cell holds single-width glyphs. A nil or empty result takes
the one-run path. `Spans` takes precedence over `Cut`/`TailStyle`, but mixing
them in one column is rejected (`TestNoColumnDeclaresSpansWithCutOrTailStyle`).
On a row a view has coloured whole (error, busy, severity) the spans are
dropped; on the plain normal selection every span repaints
`ColorTableLineSelected` and bold itself. A span `Style` must not carry Width,
Padding or Margin. First user: the token breakdown bars (DEVDESK-98); the lanes of the git graph are
the second (GG-17b): their glyphs are one rune and one cell in both sets, and the shape of the strokes carries the
structure so the colour is never the only carrier.

Three things it guarantees that hand-wired tables did not:

- **`Selected()` cannot disagree with the screen.** The filtered, sorted slice is
  built once and kept; nothing replays the pipeline to resolve a cursor.
- **Rule 116 holds at every width.** The solver distributes the shortfall across
  columns rather than clamping each one after the remainder is computed, which is
  how several views overflowed on narrow terminals — and it removes a column
  rather than emptying one, which is what makes the rendered line span the
  viewport interior at every width (D61).
- **The cursor is clamped in one place** — `SetItems`, both ends — and otherwise
  left where it was, so a periodic refresh keeps the scroll position. `GotoTop()`
  is explicit for views that do want a reset.

`SelectedStyles` returns styles rather than a state keyword so the component
never learns what a severity is. `containers` is its one client: it is the only
table whose selection colour depends on the row (exited or dead reads as an
error).

When a row shows something that is not on the domain object — the images tab
shows the scan cache, whether a scan is running, and the alias-substituted name
— the view defines a **row type** carrying that decoration (`imageRow`) rather
than closing over the model. The columns are built once, in `New`, so they
cannot reach it; and carrying it means a column sorts by the same value it
prints.

`SetCursor` is clamped and exists for the views that remember a position across
a reload — workspaces and the explorer each restore one per drill-down level.
The selected row is pinned to the content width: column widths count cells, and
a Nerd Font icon does not always render as wide as it counts, so the highlight
would otherwise stop short of the right border.

**A cell's colours are decided here, not in `theme.DefaultTableStyles()`.**
Neither it nor bubbles sets a foreground on `Cell`, so a column with no `Style`
used to render in the terminal's own colour, whatever the theme said — four views
had copied `Foreground(theme.ColorText)` into a `Style` to get it back. It cannot
be fixed on `Cell`: the cells are rendered and *then* the whole line is handed to
`styles.Selected`, so a colour inside it opens a sequence whose reset ends the
highlight mid-row. `cellStyle` fills in both `ColorText` and `ColorBackground` on
unselected rows only, and a column declaring one of the two gets the other.

A column with no opinion should return the zero `lipgloss.Style` rather than
naming the theme's text colour itself.

### A row an action is running on (§3.22)

A row says two things: what the object **is**, and what is **happening** to it.
They share one glyph on purpose — one column answers "what about this row" — and
`datatable` owns the one rule that follows: **busy wins over state**, because
`exited` is precisely what the action is about to change.

```go
datatable.Config[T]{
    Key: func(c docker.Container) string { return c.ID }, // nil ⇒ facility off
}

m.table.MarkBusy(id, "Stopping web")  // from Update, never a Cmd (Rule 110)
m.table.ClearBusy(id)                 // on *every* outcome, failures included
m.table.IsBusy(id)                    // the guard
m.table.BusyLabels()                  // sorted, for the footer
```

**It cannot be a `Busy func(T) bool` on the config.** Columns are built once in
`New` and close over nothing — that is why `imageRow` exists — so a predicate
there would have to close over the view's map of in-flight actions. Separating
the identity (`Key`) from the state is what avoids it, and it buys the thing
that matters most: **`IsBusy` answers for an object whose row does not exist
yet**, so it is also the guard on a confirm path. It is also what survives the
periodic refresh, which replaces the items mid-action.

A busy row is drawn by the table's `Indicator` column: `●` / `○` in that column,
the router's `jobs.FrameMsg` supplying the blink phase. The table owns no
spinner and no frame (`StatusColumn` and `AdvanceSpinner` were removed by
DEVDESK-143).

Rendering, and each part is a decision:

- The glyph shows **on the selected row too** — a signal that vanishes under
  the cursor is lost exactly when it is being looked at.
- Off the cursor every cell of the row goes `DimStyle` and the column's own
  `Style` is dropped.
- **On** the cursor the highlight itself changes
  (`theme.TableStylesForState("busy")`), overriding whatever `SelectedStyles`
  returned — a colour inside the joined row would close with a reset and end the
  highlight mid-row (`render.go`).
- The override is applied **when the row is drawn**, not when it is built, so
  the stored cells do not go stale as the phase advances. Tests assert on
  `View()`, not on `Table().Rows()`.

The activity column is the table's column 0, untitled and not sortable (Rule 125).

Every table that calls `MarkBusy` has one: `containers` (container ID; stop,
restart, pause/resume, remove), `oci` images (image ID; remove), networks
(network ID; remove), volumes (name, a volume has no ID; remove), registries
(URL; login, logout) and `netdiag` ports (PID; kill).

Two of those keys are worth the note. The ports table keys on the **PID, not the
socket**, so every row of a process shows the dot at once — which is what happens, the
kill takes them all. The registries table keys on the **URL**, which is the one
place D40's rule does not apply, and it does not apply because the *operation*
is host-scoped: one `docker login` really does change the answer for every entry
on that host.

`oci_resources` gathers `BusyLabels()` from **all four tabs**, not the active
one: an action started on Images goes on running after `tab`, and a dot that
stopped turning because the user looked elsewhere would read as a hang on the
way back. Row state is drawn by the activity column and animated by the router's
`jobs.FrameMsg`; a tab's load shows the shared footer dot (DEVDESK-374); the view holds no spinner state.

Deliberately outside this:

- **Scans** — they do not block the object the same way, so they are not a
  `MarkBusy` key. Where a table shows them (Images, `:sec`, `ws`), the dot comes
  from the registry (`jobs.ActiveOn` through `RowState`).
- **`prune`** — it acts on no row, so marking every row would say something
  false. It gets a footer line rendered from the view's own state (`m.pruning`),
  like `syncStatusLine` (§3.17), because a footer *message* expires after three
  seconds (Rule 128) and `docker stop` outlives that by seven. Since OC-22
  (DEVDESK-820) `P` removes a list frozen when the confirmation opens, one
  identifier at a time, and its outcome is a `docker.RemovalReport` shown as
  one footer message by `FooterMessage.Removal(kind, report)` (OC-27, DEVDESK-825,
  D189): its text is `components.RemovalSummary(kind, report, upTo)`, one grammar for
  `P` and `D` (`Removed 3 containers`; `Removed 2 of 3 containers — 1 could not be
  removed (running), 1 already gone`; `1 network could not be removed (in use)`),
  Info when everything was removed or gone, Warning when the engine explained a
  refusal, Error when it did not. `RemovalUpTo` adds ` (up to <size>)` after the
  head, for images. A `P` that finds nothing shows `components.NothingToPrune`
  (Info, no confirmation). The confirmation text is `components.RemovalPreview`; `components.RemovalPreviewWarning(what, items, warning)` adds one sentence for what the removal costs on a line of its own, after the items and before the closing statement (an empty warning gives exactly `RemovalPreview`; `P` on Volumes passes `Their data cannot be recovered.`, OC-28).
  `D` on an item that is already gone reads the same way (`1 container already
  gone`, Info). See `network.md`, "Guard F and P".

  Since OC-25 (DEVDESK-823) the same line carries `D` on a network (it used to
  say `Network action failed`), and a refused `D` is explained *before* the call:
  `components.InUseRefusal(kind, item, users)` (`removal_footer.go`) is the Warning
  sentence of an image, a volume or a network a container uses (`Cannot delete
  nginx:1.27: used by api, web — delete them first`, `Cannot delete volume pgdata:
  used by db`, `Cannot delete network appnet: used by api, web`), and it is also the
  reason of the greyed `D` (`internal/ui/oci_resources/availability.go`: one
  computation for the header and the handler, Rule 130). `Stop and delete` on a
  running container is a row action (`Stopping and deleting web`), its outcome one
  bilan. See `network.md`, "Who uses an image, a volume or a network".
- **`workspaces`** — it already had all of this, its own way (`scanningPaths`,
  `syncingPaths`, `deletingPaths`, `busy(path)`), and is in fact where the
  design came from. Its delete was the one action its own machinery did not
  know about, and §3.23 step 1 taught it rather than migrating the view.
  Migrating would be a refactor of working code across the one busy notion that
  is *not* one object, one action: scan and sync exclude each other across
  nested paths, a sync targets a tree rather than a row, and the spinner does
  not spend the same cell for every operation.

**One rule for a busy row** (DEVDESK-137, DEVDESK-143): it shows `●` / `○` through
the `Indicator` column. A table with a `Key` but no `Indicator` column shows
nothing but greyed cells.

**Every table in the application is a `datatable`** (§3.21 moved the last four:
Registries, the registry browser's tags, network-inspect and netdiag's results).
A new table uses it; there is no second way to build one, and `bubbles/table` is
imported outside this package only for its `Styles` type.

The Registries tab is the one worth knowing about, because it shows **two
populations in one table** — the configured entries, and one group's discovered
members after `→`. `datatable.Model[T]` is generic over a single `T`, so
`registryRow` carries both and holds the index of the config entry it stands
for, `-1` for a member. That index is what `getSelectedRegistry` resolves
through: indexing `m.registries` by row number is right only while the table
neither sorts nor filters, which is exactly the dependency nothing signalled.
`explorerRow` exists for the same reason.

Three views keep a filter of their own, and deliberately. `security` selects
findings **by tab**, and `status` drives both its tables from one search box so
the header counts agree — in both cases the view filters and calls `SetItems`,
because a `FilterBar` query narrows a list that is already settled and these
decide which rows exist at all. `security` also calls `GotoTop` explicitly on a
tab change, which is the reset `SetItems` does not make. Its **severity** goes
the other way: four cumulative tokens the table owns, and its sort and its
search are the table's too. The
registry browser is the third: its text filter and its registry filter narrow
the tags *before* the table sees them, and its bar is drawn in the OCI view's
own footer rather than the table's. Its **sort** is the table's — `.` cycles
Tag and Updated through `CycleSort`, and `SetSort` is what puts a new search
back on the default order.

The browser's **search form** has one `enter` entry in the header
(Rule 130), whose label follows the focus (`RegistryBrowser.FormEnter()`):
`Search` on Repository and on the Search button, `Open tags` on the Open Tags
button, `Browse tags` where no `Searcher` is wired. It is lit on Repository and
on a button, greyed on a checkbox (there `enter` only moves the focus). The
buttons come from `formButtons()`, the same list the keyboard and the rendering
read (`network.md`); the help text follows the mode (`registryBrowserHelpBody`).

The browser's **level 1** (image search results, `searchTable`) is the
opposite case: it uses the `datatable` filter bar as is (Rule 136). `/` opens it
and filters on Name and Description (case-insensitive, local); the bar is drawn in the OCI view's footer
through `FilterBarView`, and its height counts through `FilterIsVisible`. `esc`
acts in order: it closes the bar while it is being typed in (the bar takes the
key), then clears a confirmed query (`ClearSearch`, level 1 stays), then
cancels the lot in flight (late answers are ignored) and goes back to the
search form, which keeps the typed name and the selection. The plan had `esc`
go back without cancelling; cancelling was chosen and recorded in D129.
`←` goes back to the form at once, even with a confirmed query (it is not
cleared), and keeps the typed name and the selection; while the bar is typed in,
`←` stays in the text field. On tags opened by `→`, `←` and `esc` return to
level 1 with the same cursor, sort and filter and no new request; on tags opened
by full name they return to the form (`network.md`, DEVDESK-307).
`→` opens the tags of the row under the cursor (`network.md`, DEVDESK-304); with
no row it warns `No image selected` in the footer and its shortcut is greyed
(`imageDrillIn`, the same computation for the header and the handler). `enter`
does nothing at level 1 (a row has no action yet) and is not in the shortcuts.
The set of keys does not depend on the rows (Rule 130): `→ Open tags` (greyed
without a row), `. Sort` (cycles Name, Registry, Stars, then the default order; `network.md`, DEVDESK-309), `r Filter registry` (groups, registries, off; greyed with fewer than two registries that have rows; DEVDESK-310), `/ Filter` and `esc Go back` (no `←` entry: it does the same
as `esc`; `←` is named only in the `?` help), or `enter/esc Close filter` while
typing. The `?` help lists `. (Browser images)` and `r (Browser images)`; the help of `/` says "by name or description". The `r` filter shows as a token in the filter bar, which is drawn while a filter exists and while `/` is being typed (footer +2 lines); the token is display only, the rows are prefiltered before the table (`datatable` unchanged). `esc` does not clear it (`r` does), and a new search does. A new search resets the sort and the confirmed filter. The title carries the typed name, or the opened row's name once `→` has
opened its tags.

`status` is the two-table case: two `datatable.Model` plus a focus helper.
`Focus` and `Blur` carry the styles with them (Rule 118), so a tab switch does
not touch `SetStyles`.

On the Certificates tab, the failure of the selected DOWN certificate is a `Status`
at level Error derived on every render (`Model.certificateFailure`), with no
timer: it follows the cursor and yields to a timed message and to the form's
validation status.


### The activity indicator column (DEVDESK-137)

`internal/ui/indicator` is a pure package (no import of `theme`, `jobs` or
`datatable` in `indicator.go`) that names what a row's first column can say.

| State | Glyph | Meaning |
|---|---|---|
| `Idle` (zero value) | none | the row's own icon, or an empty cell |
| `Running` | `●` / `○` (blinks) | an operation is running; busy counts as Running |
| `Queued` | `◴` | waiting |
| `Failed` | `⊗` | failed, or container dead / exited non-zero |
| `Suspended` | `◐` | agent idle, container paused |
| `Restarting` | `◕` | container restarting |
| `Done` | `◉` | job or agent done |
| `Cancelled` | `⊘` | job cancelled |
| `Skipped` | `⊖` | job skipped, container exited 0 |
| `Unknown` | `◌` | agent unknown, container created |

`Resolve(Activity{Running, Queued, Failed, Observed})` applies one order:
**running > queued > remembered failure > observed > idle.** `Observed` is the
state the view computes itself (a container's status, an agent's age).
`Glyph(state, on)`, `Animated(state)` and `States()` are the only sources of
glyphs; `Color` and `Style` (`style.go`) map states to the four
`theme.ColorActivity*` aliases.

`Legend(extension...)` returns the "Activity indicator" help section every
migrated view shows; the per-view rows are `JobsLegend`, `CloneLegend`, `AgentsLegend` and
`ContainersLegend` (its busy entry: "an action (stop, restart, pause, resume, delete) is running", DEVDESK-152).

On the table side:

```go
datatable.IndicatorColumn(
    func(j job) indicator.State { return j.state },   // the state
    func(j job) string { return "" },                 // rest: the row's icon, nil ⇒ empty
    nil,                                              // rest style
)
m.table.SetBlinkPhase(on) // from Update, on jobs.FrameMsg (msg.Blink); default on = steady ●
```

- `Column.Indicator func(T) indicator.State` is set by `IndicatorColumn` only.
  If several columns carry one, only the first is honoured (`indicatorAt`).
- **Precedence at render** (`indicatorState`, `render.go`): a row that is busy
  (`MarkBusy`) is `Running` whatever the column says; otherwise the column's
  own state. Busy still wins over the view's state, as in §3.22.
- The phase is **read at render**, so `SetBlinkPhase` rebuilds nothing, and a
  table never calls it in a test that wants the steady glyph.
- **Padding follows the terminal.** The glyphs `● ○ ◐ ◕ ◉` have ambiguous
  width. lipgloss always counts them as one cell; a terminal in East Asian mode
  draws two. An indicator cell is therefore padded with
  `runewidth.FillRight`, which follows `runewidth.DefaultCondition`. It is the
  only `runewidth` call left in the datatable's `render.go`.
- **The selected row is padded structurally**, not by measuring the rendered
  line: `padToContent` adds `gap = width - 2 - RenderedWidth()` spaces, computed
  from the column widths. A second measurement with another library would
  disagree on the same glyphs. `TestRule116HoldsUnderEastAsianWidth` pins it.

- **`Shapes()` and `ActivityTable`** (`shape.go`, DEVDESK-142). A cross-view
  guard cannot call a generic `Model[T]` without knowing `T`, so
  `(*Model[T]).Shapes()` returns a fresh `[]ColumnShape` on each call
  (`Title`, `Sizing`, `MinWidth`, and whether the column declares
  `Indicator`, `Less`, `Search`). It reports the declared columns, in order,
  even for an empty table, and mutating the result changes nothing. The
  `ActivityTable` interface (`Shapes()` and `RenderedWidth()`) is the read-only
  face a view hands out for such a guard.

**Width cost.** The activity column takes `IconColumnWidth` (2) plus the
column gap (2): **4 rendered cells**. Every optional column of a migrated table
therefore appears 4 terminal columns later than before, and at 60 columns a
required column may give way (Rule 116 allows a whole column to go, never a
truncated value). The dot is never the column that gives way. The measured
thresholds live with each view: Images and the other OCI tabs in `network.md`
(table of before and after), the containers table in `network.md`, the
`:agent-usage` agents table in `agent-usage.md`, `:sec` in `scanning.md`.

**Known limit.** The header's sort arrow `▲` is also ambiguous-width and is not
fitted by `runewidth`: under East Asian width the header line can be one cell
off. Only the header, not the rows. It is accepted for now and the test skips
line 0.

### The selected row in the footer (DEVDESK-140)

The footer can say what the selected row is doing, in the same words the
activity column's state implies. Every migrated view uses it (DEVDESK-142 to
153); the exempt views have no row activity to say (see the guard in
`app-shell.md`).

**`jobs.ActiveOn(runs, context, target, kinds...) []jobs.Active`**
(`internal/jobs/active.go`). The running and queued items on a target in a
context: running first, then queued, each group in run order. Target is
normalised with `TargetKey` on both sides. No `kinds` keeps every kind. Items
are copied without their cancel hook. No match returns nil.

**`Status.Detail` and `RowDetail`.** `Status` gains a `Detail RowDetail`
(`footer_message.go`); `Status.Text` then becomes the batch progress that
follows it. `RowDetail{Glyph, Lead, Target, Tail}` is one sentence; `Target` is
a field of its own because only a path is ever shortened.

- **`RowStatusLine(detail, progress, width)`** (`jobs_status.go`) joins
  them as `<detail> · <progress>` (`rowSeparator`) on at most `width` columns.
  Zero detail: the progress alone. No progress: the detail alone.
- **Cut order.** A path target shrinks first with `theme.ShortPath`, never
  below `minPathCols` (6), then the end of the detail is truncated. An image
  reference is not a path (`isPathTarget`: absolute or `~`) and is only
  truncated. If fewer than `minDetailCols` (8) columns are left for the detail
  (or fewer than it needs, when it is shorter), the detail is dropped whole and
  the progress stands alone.
- **Precedence is unchanged:** error → warning → info → status. `Detail` is
  part of the status, so a footer message still wins over it.
- **A detail with a glyph suppresses the dot:** the row's own
  dot already moves.
- **East Asian width.** `centerLine` pads by `lipgloss.Width`, which counts
  ambiguous glyphs as one cell. `View` shrinks its target width by
  `theme.StringWidth(line) - lipgloss.Width(line)` so the line is `width`
  columns for `runewidth` too.

**One constructor of sentences** (`row_activity.go`). The view fills a
`RowQuery{Runs, Failures, Context, Target, Kinds, Observed, ObservedText, Extra}`
(runs and failures of any context; they are filtered here) and calls:

- **`RowState(q)`**: the `indicator.State` for the activity column, no text.
- **`DescribeRow(q)`**: `RowActivity{State, Detail}`. Both go through
  `resolveRow`, so the glyph in the table and the sentence in the footer cannot
  disagree. The state follows `indicator.Resolve` (running > queued > failure >
  observed > idle).
- **`FailureEvent(kind, target, cause)`**: the text of the 3-second Error a
  view posts when an operation fails: `Failed to <kind> <target> — <cause>`.
- **`RunIndicator` / `ItemIndicator`** and **`DescribeRun` / `DescribeItem`**
  (`job_activity.go`): the same for a `:jobs` row, which is a run or one of its
  targets rather than a looked-up target. States map one to one (never `Idle`);
  the sentences reuse the helpers above, so `DescribeRun` of a running or queued
  run is word for word `DescribeRow`'s. Settled rows add: `<glyph> <Kind> of
  <target> finished[ <time ago>]`, `... was cancelled`, `... skipped[ — <detail>]`
  (item), and `<glyph> <target>: last <kind> failed — <cause>` (the failed
  item's detail, or `N of M targets failed` for a run with several).
  A run asked to stop and not settled says `<Kind> of <target> is stopping` (running
  dot); a cancelled run whose clean-up failed (`Run.Leftover()`, OC-64a1) says
  `... was cancelled — <detail>`, and `DescribeRunItem(run, item)` says the same
  for its failed target (`DescribeItem` alone would say `last <kind> failed`).

`RowQuery.Extra []RowTarget` (DEVDESK-149) is for a row that answers for several
registry identities (`:templates`: sync on the slug, scan on its scan
directory). `RowTarget{Target, Kinds}` takes its own kinds (nil = all) and the
query's `Context`. Active runs and failures of every target are merged, then
sorted as for one target (running before queued; failures newest first). With
`Extra` nil the result is unchanged. `ws` keeps its own ranking for now.

What `DescribeRow` writes:

| Row | Sentence |
|---|---|
| running | `<glyph> <Verb> <target>` (`Scanning ~/w/app`) |
| queued | `<glyph> Queued: <kind> <target>` |
| remembered failure | `<glyph> <target>: last <kind> failed — <cause>` (newest failure wins) |
| none of these | the view's `ObservedText`, with a glyph unless the state is `Idle` (a resting row has no glyph) |

Rules behind the table:

- **The footer glyph is fixed** (`indicator.Glyph(state, true)`): it never
  blinks, only the column does.
- **The cause is put on one line** (`oneLine`: control characters become
  spaces, whitespace collapses) and a leading `<kind> failed` is removed with
  its separator (`—`, `--`, `-`, `:`), because the sentence already says it
  (`causeSuffix`). The same cause text serves `FailureEvent`.
- **Failures a winner hides** are listed by a suffix, in `jobs.Kinds()` order:
  ` · earlier failure: scan (see :jobs)` or ` · earlier failures: scan, clone
  (see :jobs)`. On a running or queued row they follow the sentence; on a
  failed row they list the older failures.
- A path target has its home folded (`~`); an image reference or forge path is
  kept verbatim.

**`TestNoViewSpellsARowActivityPhrase`** (`footer_guard_test.go`) scans every
UI source file outside `internal/ui/components` and fails on a string literal
that matches one of these patterns: `earlier failure`, `Queued: `, `: last `,
and `(?i)\blast [a-z]+ failed\b`. A view calls `DescribeRow` or `FailureEvent`
instead. Exceptions go in `declaredRowPhraseExceptions` (file suffix → reason);
it is empty. Deliberately not banned: the bare verbs (`Scanning`, `Cloning`),
used as progress titles, and `Failed to <verb>`, which explorer, templates and
`app/context.go` still write themselves. Their migration stories move them to
`FailureEvent`, and the ban can be added then.

### `SetScope` — a list about one thing (OC-39, DEVDESK-850; OC-43, DEVDESK-854)

`SetScope(keep func(T) bool)` restricts the table to the items `keep` accepts; `SetScope(nil)` lifts it. While a scope is set it **replaces** the toggle filters
(`Config.TokenMatch` is not asked) and the search still narrows it. It rebuilds and remeasures like `SetTokenActive`. `containers` uses it for the containers of one image or one volume
(`resource_scope.go`, one scope of a resource shared by both requests, OC-43), whatever their state; the view owns the footer line that says so and ends the scope itself (`z`, a state token). The scope is a field of the model value,
so a copy of the table keeps its own.

### `Marking` — Space marks rows (OC-56, DEVDESK-871)

`Config.Marking` switches on a selection held in the component: `Space` marks the row under the cursor and marks it
off again, `esc` clears every mark. It is **off by default** and needs `Config.Key` (without an identity nothing can
follow a row, so `Space` marks nothing): a table that does not set it never reacts to `Space` or to a bare `esc`.
The marks are a set of `Key`s on the model, read through `IsMarked(key)`, `MarkCount()`, `MarkedKeys()` and `Marked()`
(the last two in the order of `Items()`) and cleared by `ClearMarks()`. They are replaced, never edited, so a copy of
the model keeps its own.

- **A mark is an identity, not a row.** It follows the item through a sort, a state token, a scope, a search and a
  refresh. `SetItems` drops the marks whose item is not in the new list, and it reads `Items()`, not the visible rows:
  a row a filter or a scope hides is not a row that is gone, and `MarkCount()` counts it. Nothing else clears: not a
  sort, a token, `z`, `ctrl+r`, a scope, a resize or the search. `SetItemsKeepingMarks` is `SetItems` for a view that
  empties its list because its source could not be asked (Containers with the engine down): the marks wait, the next
  `SetItems` prunes, and only a new list prunes: `Refresh()` rebuilds the rows from the items held (a scan joined, an
  update checked, `z`) and a metrics merge uses `SetItemsKeepingMarks`, so neither forgets the marks of an empty table.
  Limit: after `SetItemsKeepingMarks(nil)` `MarkCount()` still counts the marks while `Marked()` and `MarkedKeys()`
  are empty (they resolve against `Items()`); a feature that acts on the selection (OC-55) must never act on an
  unresolved selection, and its confirmation must refuse with a fixed sentence when `MarkCount() != len(Marked())`.
  A mark on an empty `Key` is refused, like `MarkBusy`.
- **The column is `MarkColumn[T]()`**: untitled, `SizingFixed`, `IconColumnWidth`, no `Less`, no `Search`, not
  `Optional`, and never the activity column (Rule 125; it goes right after it). Its cell is the plain `MarkGlyph`
  (`✓`) for a marked row and empty for the others (Rule 122). The column does not know the `Model`: `Column.Mark`,
  set by `MarkColumn` alone, makes `cellText` answer, and `cellText` is the one text read by the measurement
  (`rebuild`) and by the rendering (`rowLine`).
- **Keys.** `Update` handles `keymap.Space` (toggle, nothing under the cursor means nothing marked) and `esc` (clears
  only when there is a mark, so a table with no selection keeps its own `esc`). While the search has the keyboard it
  takes both first: `Space` is a character, the first `esc` closes the bar and keeps the marks, the second clears
  them. A paste never marks (Rule 111). An empty table stays a table (Rule 139).
- **A view's part:** declare `Marking: true` and the column, say `N selected` in `GetHeaderInfo`, list `Space` as `Mark`
  and, while `MarkCount() > 0`, `esc` as `Clear selection` in the shortcuts (a selection is a mode, Rule 130), and
  document both in `GetHelpContent()`. `:containers` is the only one so far: the mark column is index 1
  (`columnMark`), the header entry is `Selection` = `3 selected`, `Space` is greyed with no row (`needsRow`, `No
  container selected`) and nothing else, and the first `Space` of the life of the model says `Space marks rows — pause
  is in K` once (`FooterMessage.Hint`: Info, one timer, kept through the list refresh that follows, never over a Warn or an Error: then nothing is set, the tip is not used up and comes at the next `Space`). A context switch
  builds the views again, so the tip may show again after one. `K` and `D` read the marks since OC-55 (`MarkCount() > 0` beats the Compose scope and the row; `P` ignores them): they act on `Marked()` frozen when the key is pressed, refuse with a fixed sentence when `MarkCount() != len(Marked())`, say `N selected rows hidden by the filter` in the footer (derived, no timer) and in their confirmations, and clear the marks only when the lot is launched; see `network.md`, "Actions on the marked selection".

### The Health column and the `u` token of Containers (OC-35, DEVDESK-833)

`Health` is the containers table's column right after `Image` (`columnHealth`;
`columnPorts` and `columnCreated` come after the three scan columns, see below): `Fixed`, `Optional`, no `Less` (a
sortable column costs two cells for its arrow, and the `u` filter brings the
unhealthy ones together), no `DropFirst`. It is the **last optional column to
drop**: the order on a narrowing terminal is the two gauges (`DropFirst`), then
`Created`, `Scanned`, `H`, `C` (OC-46), the four I/O counters, `Update`, `Project` (OC-51, below), and `Health` last, since what a
container is doing now matters more than the age of its image
(`TestHealthDropsWithTheOptionalColumnsOnANarrowTerminal`). Its `Cell` is plain
text (Rule 122): `IconOK healthy`, `IconWarning starting`, `IconError unhealthy`
or `-`, so the word, not the colour, carries the meaning; the colour is the
`Style`'s: healthy keeps the text colour, starting is the warning colour,
unhealthy the error colour, `-` is dim. The footer of the selected running row
ends its sentence with the same word, so it is still said once the column is gone.

`u` is a fifth filter token, `unhealthy`, after `running paused stopped
transient` in the bar. It is cumulative with `r p s t` (OR, like them) and `z`
turns it off with the others. With no token on, the view still shows the running
containers; `u` alone shows the running containers whose health is `unhealthy`;
`s` + `u` the stopped ones and those. `u` is declared in `keymap.localToggles["containers"]`
(it is also the UDP toggle of `netdiag/ports`; a toggle changes nothing, so one
letter serves both), is in the header (never greyed: a filter has something to act on
whatever the row is) and in the help. See `network.md`, "The health of a container".

### The Project column of Containers (OC-51, DEVDESK-866)

`Project` is the optional column right after `Health` (`columnProject`, `columnImage+2`; it moves
`Update`, the metrics, `columnPorts` and `columnCreated` right by one): `SizingContent` (10 to 24 cells),
`Optional`, not `DropFirst`, no `Indicator`. Its `Cell` is `components.Printable(Container.Project)`, plain text
(Rule 122), **empty, not `-`**, for a container without the Compose label; `Search` is the same text (a filter
never finds a row by text the user cannot see), `Less` compares it case-insensitively, so `.` reaches a
Project sort (`Name -> Image -> Project -> CPU ...`) and `/` finds the rows of a project. It sits left of
`Update` and right of `Health`, so on a narrowing terminal it goes after `Update` and before `Health`
(`TestProjectDropsAfterUpdateAndBeforeHealth`). The value comes from the one `ps`: see `network.md`, "The Compose
project of a container".

### `g` groups the containers by Compose project (OC-57, DEVDESK-872)

`g` orders the list by project, then by name, both case-insensitively (project text through `Printable`), the
containers with no project **last** (outside the grouping, `.` on Project keeps putting them first), stable on a tie.
There is no group header row. It is `datatable.Model.SetOrder(func([]T) []T)`: an order the view computes
replaces the column sort on every rebuild (so a new list and the metrics keep it) while `sortColumn` and
`sortDesc` are left untouched, which is how a second `g` (`SetOrder(nil)`) gives back exactly the same
`SortState`, "no explicit sort" included. While an order is set the header shows no sort arrow, since the column
sort is not what orders the rows. The keys are built once per sort (`groupByProject`), never `Printable` per
comparison. `sorted` accepts the order only as a permutation of what it gave (same count, each `Key` once, on a copy of the
slice) and otherwise falls back on the column sort, so a faulty order cannot hide or duplicate a row. The cursor is put back on the container that was selected, found by ID in the new order. `g` is
declared for the `containers` surface in `keymap.localToggles`, is always lit (it acts on the list, Rule 130) and
issues no command and no engine call. `.` ends the grouping, then takes its next step from the sort the table kept;
`z` resets the filters and keeps the grouping; a toggle on an empty table is recorded and the next list arrives
grouped.

The footer says `shop — 3 of 4 running` (`Model.projectLine`) while the grouping is on and the selected container has
a project: a state derived in `status()` (no message, no timer), after the row's own sentence, and displaced by the
action progress and by the `Containers of image` line (which come first) and by any Warn or Error message. M is the
project's containers in the list in memory (`containerTable.Items()`, filters ignored, the project compared as the
exact value, so `Shop` and `shop` are two projects), N those whose `State` is `running`; the name is `Printable` and
cut to 40 cells. The header gains a `Group: project` entry while the grouping is on (next to `Selection`), so the state
shows even when the selected row has no project.

### The C, H and Scanned columns and `S` of Containers (OC-46, DEVDESK-857)

Three optional columns sit after `Block TX` and before `Ports` (`columnPorts` is `columnImage+15`,
`columnCreated` `columnImage+16`): `C` and `H`, the number of CRITICAL and of HIGH vulnerabilities of
the cached scan of the image the container runs, and `Scanned`, how long ago that scan ended
(`theme.TimeAgo`). They are `Fixed`, `Optional`, plain (not `DropFirst`: the guard
`TestTheGaugesAreTheFirstColumnsDropped` keeps the gauges the only ones) and have no `Less`. Being
right of `Health`, they go before it: the rightmost optional column drops first, so the order is
gauges, `Created`, `Scanned`, `H`, `C`, the I/O counters, `Update`, `Project`, `Health`. The cost, stated:
the three need 25 more cells (`Scanned` is 11 wide: the longest age `TimeAgo` says, `29 days ago`), so on a
terminal narrower than about 191 columns the gauges are gone and the counts are there (it used to take
180 to keep the gauges). `Project` (OC-51) adds its 10-cell floor and a separator, so the measured threshold is
now **203** (`projectFixtures`, rows rendered by `activityModel`, the first width that shows `1 core`; 191 without the
column, measured the same way; the floor, not the content, decides it, a 29-character project gives 203 too);
`gaugeWidth` of the tests, 210, still keeps both gauges. The cell is plain text (`-` for an image
nobody scanned, else the count, zeroes included); the `Style` is `theme.SeverityTextStyle("CRITICAL")`
or `("HIGH")` for a non-zero count and `theme.DimStyle` for a zero or a dash, as on the Images tab;
`Scanned` is dim without a scan.

**The join is the image ID, never a tag.** `containerScans` (`internal/ui/containers/image_scan.go`)
holds `imageIDs` (container ID to the ID the engine printed, with or without `sha256:`), the cache
`entries` (by the name a scan was cached under) and `joined` (per container, rebuilt in `Update` when
either input changes): an entry matches a container when `docker.SameImageID(entry.ImageID, imageID)`,
the most recent one winning when two names were scanned for the same image. An entry that records no
ID (every one written before this story) matches nothing, a container whose image ID is unknown has
`-`. The IDs are ONE grouped read, `docker.ContainerImageIDs` (a single `container inspect --format
{{.Image}}` for the whole list, shared with `ContainerImageDigests`' first step), issued when the set
of containers changes and never on an identical list nor per row; a read that answers nothing (a container
removed between the list and the call, an engine hiccup) is made again with the next list, once per
list and never per row, and only image IDs are kept (`docker.IsImageID`). The cache comes from
`loadImageScans` (the seam) at `Init` and on `ctrl+r` (`ImageScansLoadedMsg`; a cache that cannot be read
keeps what the view holds) and from the `ociresources.ImageScanFinishedMsg` of each scan that ends,
which the router hands the view wherever the user is (`app-shell.md`). The router sends the two
reads' answers (`ContainerImageIDsMsg`, `ImageScansLoadedMsg`) to the view off screen too.

**`S`** (`keymap.Scan`, "Scan image") scans the image the selected container was created from. The view
does not scan: it emits `ociresources.ContainerImageScanRequestedMsg{Image: c.Image, ImageID}` (no
engine call, no footer message), and the OCI view runs its own scan (`scanning.md`). One availability,
`Model.imageScan()`, read by the header and the handler (Rule 130): no row (`reasonNoContainer`); the
Images tab's guard, fed by the same `shared.ScanToolsMsg` (`ociresources.ImageScanGuard`, one function
for both views: no scanner, or the engine socket Trivy needs missing; a `nil` detection leaves `S`
active); a scan of that image already queued or running (`ociresources.ReasonImageScanned`; matched
by the name the run was started under, which is the cache key, and by the ID when the run was
started on one, so a retag does not hide it); the image ID not read yet (`reasonImageIDUnknown`,
"Image ID not read yet", proposed wording). A scan under way changes nothing in the row: the dot is
the container's, the progress is in `:jobs`. Tests: `scan_columns_test.go`, `scan_key_test.go`.

## The footer's bar slot — `components.BarFrame`

`components.BarFrame(width, inner)` draws one line of already-styled content
inside the two-line rectangle that closes the viewport's bottom border, and
pads it to the width between the sides, so a caller measures nothing. It is the
only implementation of that frame (Rule 136). Its callers:

- `FilterBar.View()` — the table filter bar;
- the viewer's go-to-line prompt (`g`, `internal/ui/viewer/goto.go`);
- the workspaces fuzzy finder (`internal/ui/fuzzy/finder.go`).

Only one occupant uses the slot at a time on a given screen, and each appears
on demand. (The Path tab's target bar was the one that stayed in every state;
it went with the tab, DEVDESK-471, and the trace sub-level of Diagnostics has
no bar at all, a 3-line footer in every state.)

**The router reads the footer, not the view** (DEVDESK-457). `App.Render()`
renders the footer first; when `components.OpensWithBarFrame(footer)` holds
(ANSI-stripped line 1 framed by `│…│`, line 2 closed by `└…┘`), it turns the
viewport's bottom `└┘` into `├┤` so the two form one rectangle. Views no longer
declare a bar (`FilterBarVisible` is gone): whatever `RenderFooter` draws is
what the viewport joins. `fitHeight` trims a too-tall body just above its last
line, so that border survives a short terminal.

## Invalid form fields (DEVDESK-292, Rule 140)

A form field that fails validation is underlined in wavy red, and the error
is also in the footer at level Error. The underline reinforces the message; it
never replaces it.

| Piece | Where | Role |
|---|---|---|
| `theme.ColorInvalidField` | `theme/colors.go`, assigned in `ApplyTheme` | closed alias of `ColorFooterError`, no theme key; contrast >= 3:1 against `ColorBackground`, tested on each shipped theme |
| `theme.StyleInvalidField(base)` | `theme/styles.go` | the only code that calls the underline API (`UnderlineCurly`, `UnderlineColor`, `UnderlineSpaces(false)`) |
| `theme.SetTextInputInvalid(&ti, invalid)` | `theme/styles.go` | `StyleTextInput`, plus the underline on the value and the placeholder when `invalid`; identical to `StyleTextInput` otherwise |
| `components.Validation` | `components/validation.go` | `Submit(errs)`, `Revalidate(errs)`, `Invalid(key)`, `Status()` |
| `components.FieldError{Key, Text}` | same | one failing field: its key in the form, and the footer sentence |
| `components.InvalidMarks` | same | `Sync(key, &ti, invalid)` restyles an input only when its state changes |
| `WrappedInput.SetInvalid(bool)` | `components/wrapped_input.go` | the same mark for a multi-line field; width and text unchanged |

**Life cycle.** Nothing is invalid until a submit is refused: `Submit` records
the errors and arms revalidation. From then on every change calls `Revalidate`
with the form's own `errors()` and the underline follows. `Status()` returns the
first error, followed by `(+N more)` when others remain, at `LevelError`. It is
derived on every render, so unlike `footer.Error()` it does not expire after 3 s.

**Why `InvalidMarks`.** `SetTextInputInvalid` rebuilds the input's styles, which
resets the cursor blink (`IsBlinked` goes back to false). Calling it on every
message, blink ticks included, would freeze the cursor. `Sync` calls it only on
a change of state, and only from `Update()` (Rule 110).

**Rendering limits.**
- Spaces are not underlined, or the `textinput` padding up to `Width()` would be
  underlined across the whole field. A value made only of spaces is therefore not
  underlined; the footer is the only carrier.
- A required field left empty has nothing to underline: its **placeholder** is
  underlined. A focused empty `WrappedInput` shows a cursor, not its placeholder,
  so it shows no underline either.
- The focus prefix `●` (Rule 120) and the rendered width do not change.
- A terminal without styled underlines shows a plain one. Cost: about 60 bytes
  per underlined character. Risk: SGR 58 and `4:3` on old terminals.

**Forms and rules.** Each form has `errors()` (or `validate()`), a restyle in
`Update()`, and `ValidationStatus()`, which the parent view returns from its
footer status while the form is open.

| Form | File | Rules |
|---|---|---|
| status monitor (`ComponentForm`) | `internal/ui/status/components/component_form.go`, footer in `internal/ui/status/view.go` | Name and Target required; Timeout an integer 1 to 999 (`CharLimit` 3); Ping count an integer 1 to 99 (`CharLimit` 2); an empty Timeout or Ping count keeps its default |
| forge creation (`CreationForm`) | `internal/ui/components/creation_form.go`, footer in `internal/ui/forge/explorer/view.go` | Name required (trimmed). Replaces the old `err` line in the form body |
| container launch (`LaunchForm`) | `internal/ui/oci_resources/launch_form.go`, footer through `formStatus()` in `view.go` | host port of each ticked EXPOSE port: empty is accepted (the container port is used), otherwise ASCII digits 1 to 65535. Additional ports and Environment stay free-form; docker judges them. The same footer also carries the Warn `Port … is published on all interfaces` (OC-19) when an additional port names `0.0.0.0` or `[::]`, derived on every render with no timer, below any validation error (`LaunchForm.ValidationStatus`). Two faults are asynchronous (OC-26): a Name another container has, and a host port something on this machine listens on, both set by the answer of the check the submit starts (`LaunchPreflightMsg`, `takenFaults`), underlined by `InvalidMarks.Sync` in `Update` and revalidated against that reading on every edit; while the check runs `ValidationStatus` says `Checking name and ports...` with the activity dot |
| forge sign-in (`internal/ui/forge/auth`) | `model.go`, `update.go`, `view.go` | token required (trimmed) |

**Auth spinner fix.** In the sign-in view `handleEnterKey` set `authenticating`
and started the spinner, then `authenticate()` returned nil with "Token is
required" (or the missing-URL message) in the body: nothing ever cleared the
flag, so the spinner kept running. Validation now runs before `authenticating`
is set, for the token and for the missing URL, and a refused submit starts
nothing (the in-flight mark is now the footer dot, DEVDESK-375). A stored token made only of blanks no longer triggers the auto-login
(`handleCredentialsLoaded`) either.

**Netdiag (DEVDESK-470).** The Diagnostics form's **Target** field is covered,
for the Trace Path button only: `traceTargetErrors()` (`internal/ui/netdiag/trace_form.go`)
reuses the path trace's parser, `components.Validation` and `InvalidMarks` carry
the underline and the footer error (`statusLine()` in `header.go`). Port and
DNS Server are not validated, and `enter` on a text field (Run Diagnostics)
does not validate the target. Details in `network.md`.

**Out of scope.** `internal/ui/templates/form.go`, the rest of netdiag (the Path
tab's own field, Port and DNS Server), the `ctrl+p` palette and `FilterBar` do
not use the underline yet.

**Guards.** `internal/ui/theme/source_guard_test.go`:
`TestGuardNoHexColorOutsideColorsGo` (Rule 119, `DefaultTheme` in `manager.go`
exempt), `TestGuardInvalidFieldUnderlineHasOneEntryPoint` (no `Underline*`
outside `StyleInvalidField`), and `TestGuardDetectors` (the scanners fire on a
faulty fragment).

## Re-seating a text input after a shrink — `components.ReseatInput` (DEVDESK-788)

bubbles scrolls a `textinput` through two internal offsets (`offset`,
`offsetRight`) that only `SetCursor`, `SetValue` and `Update` refresh, not
`SetWidth`. After a `SetWidth` that shrinks the field, a cursor still inside the
old window keeps that too wide window: the view draws more cells than its box
holds and the cursor cell can land beyond it. This holds in bubbles v2.2.1 and
v2.2.2. `SetCursor(Position())` is not enough, since it keeps the old window
whenever the cursor is still inside it.

`ReseatInput(&in)` reads `Position()`, calls `CursorEnd()` and then
`SetCursor(pos)`. `CursorEnd` always rebuilds the window from the end of the line
for the current width; `SetCursor` brings the cursor back and scrolls left only if
it is left of that window. It never calls `SetValue`, so `Err`, the validator and
the suggestions (the current one included: since bubbles v2.2.2 `SetValue`
refreshes the suggestions and resets the current index to 0,
`TestReseatKeepsTheSuggestions`) are left alone, as are `CharLimit` and focus.
Call it right after any `SetWidth` that can shrink a field, from `Update` only
(Rule 110), and only when the width changed: it rebuilds the window from the end
of the line, so on an unchanged width it would scroll a long line whose cursor
sits in the middle of its window. The command palette does it in
`sizePaletteInput` when the width changes
(`TestPaletteFieldFitsItsFrameAfterResize`); a resize that keeps the width leaves
the view alone (`TestPaletteResizeWithoutWidthChangeKeepsTheView`).

**Removal signal.** `TestShrinkWithoutReseatLeavesTheCursorOutside` pins the
defect without `ReseatInput`. It goes red the day bubbles refreshes its window in
`SetWidth`; then drop `ReseatInput` and its callers rather than relax the test.

## FilterBar field width (DEVDESK-789)

`FilterBar` gives its search `textinput` a width, so a long query scrolls inside
the frame instead of overflowing it. `fieldWidth()` is `width - 2` (the `│ │`
sides) `- 1` (leading space) `- 2` (`"/ "`) `- ansi.StringWidth(right) - 1` (the
cursor cell), floored at 1, where `right` is `"  "` plus the active token labels
joined by `"  ·  "`. A bar at width 0 counts as 80, as `BarFrame` draws it.
`Resize`, `SetTokenActive`, `SetTokens` and `ActivateSearch` apply it through
`SetWidth`, and call `ReseatInput` only when the field's width changed (a
resize that keeps it must not scroll the line). A bar narrower than its own
tokens keeps the field at 1 and its line may overrun; that case is out of scope,
like `BarFrame` below a width of 2.

A confirmed query is cut from its end with `…` by a grapheme walk
(`ansi.FirstGraphemeCluster` with `ansi.GraphemeWidth`, not `ansi.Truncate`); a
wide glyph that does not fit is dropped and `BarFrame` pads the line, which stays
exactly `width` cells. The textinput pads its value up to its width, which would
move the tokens while typing, so `View` draws the field from a copy with width 0:
the cursor cell stays, there is no trailing padding, and a short query looks as it
did before (`TestFilterBarShortQueryLooksAsBefore`).

The line is exactly `width` cells in confirmed mode, and in edit mode as long as
the field's text is counted the way the renderer counts it. In edit mode the field
is then bounded by `ClampField` (next section) to `queryRoom()`, so a query with
emoji that carry U+FE0F cannot push the tokens or the right border out of the
frame; `BarFrame` fills what the clamp leaves
(`TestFilterBarScrollingQueryWithTokensIsExactlyTheBarWidth`,
`TestFilterBarFieldWithVS16StaysInTheBar`).

## `ClampField` — one-line fields and emoji with U+FE0F (DEVDESK-790)

`components.ClampField(rendered, width)` cuts the rendered line of a one-line
field to `width` cells. It walks the text by grapheme cluster
(`ansi.FirstGraphemeCluster` with `ansi.GraphemeWidth`, the measure the renderer
uses), keeps style sequences whole, never pads, returns a line that fits
unchanged, and closes a style the cut left open. A VS16 emoji, a keycap, a flag,
a CJK glyph and a ZWJ sequence are never split.

Why: bubbles v2.2.1 and v2.2.2 decide whether a `textinput` scrolls with uniseg (clusters)
but builds its scroll window with runewidth per rune, where `❤️` (U+2764 U+FE0F)
is 1 cell and U+FE0F 0, while the renderer draws it in 2. A field full of such
emoji draws up to twice what its box holds. Use `ClampField` on the `View()` of a
`textinput` that has a width and sits in a fixed box. Two callers today:
`paletteInputView` (prompt, field and cursor cell, `paletteInputChrome` apart) and
`FilterBar.View` in edit mode (`queryRoom()`). Form fields are not clamped yet.

Removal signal: `TestTextInputWindowIsMeasuredWithRunewidth` fails the day bubbles
measures its window in clusters (v2.2.2 does not). Then drop `field_clamp.go`, its tests and both
call sites. The upstream ticket text is in annex 1 of the DEVDESK-785 plan.

Limits, deliberately kept (no mechanism of our own on top of bubbles):

- The clamp cuts on the right, and what it removes is the surplus: if the window
  draws k cells too many because of its VS16 emoji, the k cells at the right end
  go. The cursor cell is among them when it sits at the end of the line, and so
  are the last typed characters (measured on the bar at 40 columns: 6 hearts
  typed at the end of the line, 3 visible). The field shows the start of its
  window, not its end, until the text fits again. This is acceptable here: before
  the clamp the field overflowed its frame. The tests ask for at most one cursor
  cell, inside the frame, and that holds. A follow-up is to cut on the left
  when the cursor is at the end of the line, done by the caller.
- The window can begin on a lone U+FE0F (it was cut from its emoji by runewidth);
  `ClampField` cuts the end of a line, it does not repair its start, so a lone
  U+FE0F is left where bubbles put it.

## A confirmation with no `y` — `WithoutYesShortcut` and `EndSearch`

`components.ConfirmModal` answers Yes to `y` and `Y`, No to `n`, `N` and `esc`,
and moves its focus with `←` and `→`; `enter` answers the focused button. A
modal opened by a key the user just pressed keeps that, except for a destruction
(below). A modal opened **by a timer** is different: the user may be typing, and a
`y` in a word would answer Yes. `NewConfirmModal(title, message).WithoutYesShortcut()`
turns `y` and `Y` off for that one modal (the `noYesKey` field; the zero value keeps
the shortcut, so no other modal changes). The focus still starts on No, Yes takes
`←` or `→` and then `enter`, and `n`, `N` and `esc` still answer No. Two callers,
for two reasons: the Ports tab's second confirmation (SIGKILL, DEVDESK-711;
`internal/ui/netdiag/ports_stop.go`), opened by a timer, see `network.md`,
« Two-step stop »; and the second confirmation of `Kill (SIGKILL)` in Containers
(OC-30, DEVDESK-828; `internal/ui/containers/update.go`), opened by the user's own
pick, where the opt-out is an extra safeguard on a destruction: no `y` reflex right
after choosing the button.

`FilterBar.EndSearch()` leaves the search input without touching the query: it
clears the `searching` mode, keeps the typed text as the applied query (as after
`enter`) and blurs the input. `ClearSearch` is the other way out and drops the
text. A view calls `EndSearch` when something else must take the keyboard; the
Ports tab calls it just before it opens the modal above, so the text stays and
the table stays narrowed.

## `PostFooterMsg` — the router's one line

`FooterMessage` belongs to a view, and a view calls `Info`, `Warn` or `Error` on
its own. The router has no footer at all: `RenderFooter` is the active view's.
`components.PostFooter` is the one door for the one thing the router has to say
— that the MCP server did not start (§3.61) — and it works because every view
already offers unhandled messages to `Handle`, so the broadcast lands wherever
the user is without any view knowing what it is about. A view offers
`ClearFooterMsg` and `PostFooterMsg` to `Handle` itself, in its `Update` switch
and ahead of any gate on a form or a confirmation (the Status view does, since
DEVDESK-589: its table gate used to keep both out).

It carries its own ID, unlike a message a view sets: `PostFooter` builds the
message **and** the timer that expires it, so Rule 128's "a message set without
its timer never clears" holds. `Handle` adopts the ID whole rather than
re-numbering it, or the timer already in flight would name a message that no
longer exists.

A view must not use it. Going through here would be a second way to do what a
field already does, and the message would be adopted by whatever view is active
rather than by the one that meant it.

## `ChoiceModal.Choices()` (OC-29, DEVDESK-827)

`(*ChoiceModal).Choices() []string` returns the action labels the modal offers, `Cancel` not included, as a copy (the modal keeps its own slice). It is how a test, or a view that
must compare what was offered with what was frozen, reads the buttons without parsing `View()`; `:containers` `K` builds its modal from the actions of the state and its tests read
the buttons back through it (`internal/ui/containers/lifecycle_choice_test.go`).

## `ChoiceModal.Safe()` (OC-49, DEVDESK-860)

`(*ChoiceModal).Safe()` marks the actions as destroying nothing: the first action takes the focus (`enter` alone picks it, Cancel is one `right` away, still the last button), the buttons are
`primary` instead of `danger` and the frame is `ColorSecondary` instead of the red `ColorError`. It is for a question such as `N` on an image (Run container or Add tag); every destructive modal
keeps its Cancel default (Rule 104) and does not call it.

## `components.TypedConfirmModal` — a confirmation that asks for the name again (OC-65b, DEVDESK-883)

`internal/ui/components/typed_confirm_modal.go` is the centered confirmation of an action that cannot be undone and that names its target: the user types the name again, and the action
stays off until what is typed equals the expected word **byte for byte** (no case folding, no trim; `Expected == ""` never matches). It knows no domain: the caller gives `TypedConfirm{Title,
Body []TypedParagraph{Text, Short}, FieldLabel, Expected, Action, ActionNote, CancelNote}` and writes every sentence (a test reads the source and fails on a literal that names a cluster, a
kubeconfig or a deletion, `TestTheTypedConfirmModalNamesNoDomain`). Use it instead of `ConfirmModal` when the target is a named thing the user could confuse with another (the Clusters
view is the first caller, `docs/architecture/clusters.md`, "Deleting a cluster: the gesture").

**Stops and keys.** Three stops in reading order: the field (initial focus), the action (a stop only while `Matches()`), `Cancel`. `down` goes to the next active stop (field to action when the
name matches, else to Cancel), `up` back, `left` and `right` move the text cursor in the field and walk between the buttons elsewhere (Cancel stays the end of the run; the action reaches Cancel, and Cancel reaches the action only while the name matches), `tab` and
`shift+tab` do nothing (Rule 135). That table of transitions is one function (`aside`) read by the key and by `Chooses()`, which a header reads to grey its `←→` entry where the keys do nothing (Rule 130). `enter` in the field never answers: with a matching name it moves the focus to the action, otherwise it does nothing and says nothing (the state line
already says why); `enter` on the action sends `TypedConfirmModalYesMsg{Typed, Generation}` (only if it still matches; `Generation` is the number the caller gave the modal with `SetGeneration`, 0 when nobody did: the component does not count openings, its caller tells the Yes of one opening from the Yes of another by it), on Cancel `TypedConfirmModalNoMsg`; `esc` sends No from every stop. No letter answers (`y`, `n`,
`q`, `?`, `D` are text in the field and nothing on a button). `ctrl+v` does nothing (the input's key map is rebuilt without its paste binding, `withoutClipboard`, so no `Cmd` reads the clipboard of the machine and nothing is inserted untrimmed). A paste goes to the field only, trimmed at its edges (a copied name brings its line break), an empty one is dropped, inner
line breaks become spaces (the input's own sanitizer), and the field takes at most 128 characters. "Cancel by default" is held by the gesture (the field is first, and the first `down`
of a wrong name lands on Cancel), not by a button focus. The messages are not routed by `routeAnswer`: a Yes that reaches another view is lost, which deletes nothing.

**The state line** is derived at every render, never timed, and is inside the modal just above the buttons. Text and mark carry the state, the colour only repeats it (the disabled and the
live action have the same text, so the line is what says why the action is off): (1) focus on the action: `IconWarning` + `ActionNote`, warning style; (2) focus on Cancel: `CancelNote`, help
style; (3) empty or a prefix of the word: `Type the <label> exactly to enable <Action>`, help style; (4) equal: `IconOK` + `The <label> matches — press enter to go to <Action>`, **plain text
colour, never green** (Rules 122 and 128); (5) equal ignoring case: `IconWarning` + `... does not match — check the case`; (6) equal once trimmed: `... — remove the spaces around it`; (7)
anything else: `... does not match`. `<label>` is the lower-cased `FieldLabel`. `StateText()` is the same line without styling. The pure rule is `typedState`.

**Height.** The caller gives the zone with `SetSize(width, height)` (the router's viewport, the caller subtracts the frame); the modal is `min(width, 78)` wide (content = width - 6, at least
20) and `View()` gives up height in five cumulative steps until it fits: (1) the vertical margins, (2) the blank lines after the title, between the paragraphs and before the buttons, (3)
`Short` instead of `Text` where a paragraph has one, (4) the blank line before the field, (5) paragraphs from the last one behind `N lines hidden — enlarge the terminal to read them` (`1 line
hidden — ... read it`). The border, the whole title (folded by `ansi.Wrap`, never cut), the field, the state line and the buttons are never given up; under that minimum the modal is drawn
at its minimum and the router cuts the bottom (a written limit). Every line is painted on `ColorBackground` (Rule 115) and the styles are the closed list `TitleStyle`, `ColorText`, `HelpStyle`,
the warning level style, `KeyStyle` (the focus mark), the button styles and the `ColorError` border. Tests: `typed_confirm_modal_test.go`.

## `components.EngineDown` — an engine that could not be asked (OC-24, DEVDESK-822)

A **derived state**, not a footer message: `Status{Text: sentence, Level: LevelError}`, no timer, no `Activity`
(`internal/ui/components/engine_down.go`). Why a `Status`: a timed `footer.Error` expires after 3 s while `:containers` refreshes every 2 s
and `:oci` every 10 s, so the line would blink or vanish (D47); `Status.Level` was added for exactly this ("what is true right now").

- **API.** The zero value is "the engine is fine", usable as a struct field. `Observe(err) bool` records the fixed sentence of a
  `*docker.UnavailableError` found in `err`'s chain (`docker.UnavailableMessage`) and reports true; any other error, `nil` included,
  leaves the state as it was and reports false (a view then shows its generic `... — check logs`). `Clear()` ends the state;
  `Active()`, `Text()` and `Status()` read it. No `WantsBlink`: there is no `Activity`.
- **How a view uses it.** A field `engineDown` (`:containers`, and `:clusters` since OC-62a, whose list failure is a `*cluster.Error` of `ClassEngineUnavailable` wrapping the `*docker.UnavailableError`, found through the chain; its sentence is also the reason `N` is greyed with, `clusters.md`) or one per tab (`imagesDown`, `networksDown`, `volumesDown` on `:oci`). In
  `Update()`, a failed list calls `Observe`: when it holds, the table is emptied (`SetItems(nil)`; Rule 139, the body stays
  `m.table.View()`, header and no rows, the count at 0 in `GetHeaderInfo`) and **no footer message is set**; a stale message is cleared with
  `ClearUnlessRemoval`, so the bilan of a `P` or `D` survives. When it does not hold the view keeps its generic message and its rows. The
  first list that succeeds calls `Clear()` (the Networks list clears the footer with `ClearUnlessRemoval`, like the others: the footer is
  shared by the tabs and every refresh lists the three). The other callers of `Observe`, exactly: the container action (not `remove`), the image action (not `remove`), the network action and the network prune, the volume action (not
  `remove`) and the network inspect. A launch and the prunes of containers, images and volumes do not call it: their failures go through the
  `Removal` bilan or their own messages. An action that is observed keeps its rows.
- **The load comes before the state.** `status()` returns the load line of an empty table first and the engine state after it: a `ctrl+r` (or
  the first open) shows `Loading ...` with its dot, then the state returns with the list that fails again. The table is empty while the
  engine is down, so the load is never hidden, and `WantsBlink` (which reads the load) is false whenever the state is what is shown, so no
  blink runs without a dot. The tick refreshes do not set the load flag, so they never hide the state.
- **Precedence (Rule 128).** The footer shows error, then warning, then info, then status: a timed message the user has not read comes
  first and the state returns when it expires (`TestAFooterMessageStillWinsOverTheEngineState`). The state is a `Status` at level Error, drawn in the
  footer's error style, centred.
- **`:oci` is per tab.** Each tab reads the engine on its own and a state is true of the read that set it, so `status()` shows the state of
  the **active** tab only (`engineDownOfActiveTab`); the others are kept for when their tab comes back. A failed Images list also empties `m.images`
  and sets `listed` back to false, so an agent's scan request that comes next waits for a list that answers and is refused with the sentence.
- **Logs.** A view that shows these errors logs `docker.LogText(err)`, not `%v`: the first line of the engine's words, URL credentials
  replaced by `***@`. The viewer reads the sentence of a failed load through an optional `UserMessage() string` (`errors.As`) and does not
  import `internal/docker` (`TestTheViewerDoesNotImportDocker`).
- **Tests.** `internal/ui/components/engine_down_test.go`, then `engine_down_test.go` and `engine_down_probes_test.go` in `internal/ui/containers`
  and `internal/ui/oci_resources` (a `fakecli` that answers the probed stderr, never a real engine) and `internal/ui/viewer/engine_down_test.go`.
  See `docs/architecture/network.md`, "Engine unavailability".

## Text contrast on the shipped themes (DEVDESK-764)

Six text colours (`ColorText`, `ColorDim`, `ColorSubTitleFg`, `ColorWarn`, `ColorFooterWarn`,
`ColorFooterError`) reach 4.5:1 (`theme.ContrastRatio`) on the surface they are painted on, on each of the 13
shipped themes. `TestEveryTextColourReachesItsContrastOnEveryTheme`
(`internal/ui/theme/text_contrast_test.go`) names the theme, the colour, the surface and the measured ratio when one
does not. The surfaces and the figures are in `docs/measurements/2026-11-24-theme-text-contrast.md`:

- `ColorBackground` for all six;
- `ColorTableLineSelected` (a selected row keeps each cell's foreground, Rule 118) for `ColorText`, `ColorDim` and
  `ColorWarn` at 4.5:1, and for the two footer colours at 3:1 (there they are a dot or an icon);
- `ColorCmdLineBg` (palette, chart, disabled button) for `ColorText` and `ColorDim`.

A theme file departs from its official palette for a faulty text colour only, by the smallest lightness step in the
same hue. A new theme, or a retuned key, fails the test until it reaches the threshold.

**An inactive component is told apart by more than colour.** Raising `ColorDim` brings a greyed label closer to
`ColorText`, so the signal never rests on the shade. A greyed header shortcut loses its colour and its weight (bold
key against a regular one, Rule 130). A disabled button (`theme.ButtonStyle(focused, "disabled")`) is italic, which no
enabled button is, and it sits on the raised surface (`ColorCmdLineBg`) instead of `ColorButtonInactiveBg`, which is
the same hex as `ColorDim` on nine themes; under focus the two colours swap, so the width does not change
(`TestTheDisabledButtonDiffersFromAnEnabledOneByMoreThanColour`, `TestTheDisabledButtonLabelReachesTextContrastOnEveryTheme`).
The inactive tab label follows `ColorDim` on every theme (`tab_inactive_fg`, Rule 118).

**The severity badges (DEVDESK-770 part B, D181).** A badge is the selected row of a finding of that level
(`TableStylesForSeverity(level).Selected`): its text is `ColorBackground` on every level and every theme
(`TestSeverityBadgeTextIsTheAppBackgroundOnEveryTheme`) and reaches 4.5:1 on the badge background
(`TestEverySeverityBadgeReachesTextContrastOnEveryTheme`). `severity_high` is raised on five themes (latte,
one-dark, solarized-dark, nord, solarized-light) by the smallest lightness step; CRITICAL and HIGH keep a CIE76
distance of at least 8 (`TestSeverityHighAndCriticalStayApart`), and the word on the badge is the other carrier
(`TestTheSeverityCellSpellsTheLevelOut`). `severity_low` is `color_dim` on the eight dark themes, so the LOW badge
becomes a light badge with dark text. A theme that omits the LOW keys falls back to `ColorDim` under
`ColorBackground` (`TestAThemeWithoutSeverityLowFallsBackOnDimAndBackground`). D177 had `ColorCmdLineBg` and
`ColorText`; D181 replaces it.

**The gauge rail is the frame border** (`GaugeTrackStyle()` is `ColorViewportBorder`, `TestTheGaugeTrackIsTheViewportBorderOnEveryTheme`),
not `ColorSeverityLow`: raising that colour to `ColorDim`'s tone would have made every empty gauge cell as bright as
a label. The cost is stated: the border is under 3:1 against the selected row on 11 of 13 themes, so under the cursor
the rail is faint (the number beside the gauge carries the value). Four token colours moved away from the border
(`TestTokenColorsAreNotSeverityOrGaugeColours`, `token_cache_read` on latte, github-light and solarized-light,
`token_input` on nord); figures in `docs/measurements/2026-11-24-theme-text-contrast-3.md`.

**Lane colours of the commit graph (GG-17b).** `theme.ColorLanes` holds eight colours, `theme.LaneColor(lane)` is the
colour of a lane identity (`(lane-1) mod 8`, lane 0 is `ColorDim`) and `theme.LaneStyle` its foreground-only style.
A theme file declares them as `lane_1` to `lane_8`; a theme without the keys falls back to `ColorSecondary`,
`ColorOK`, `ColorPrimary`, `ColorHighlight`, `ColorWarn`, `ColorError`, `ColorText` and `ColorDim` in that order, and
every shipped theme declares all eight (`TestEveryShippedThemeDeclaresItsEightLaneColours`). The eight are eight hues
(blue, green, orange, magenta, cyan, yellow, red, violet) each taken at the lightness that reaches 3.4:1 on the background
**and** on `ColorTableLineSelected` (the cursor row repaints the lanes on it, bold), found by the smallest step from a
common starting lightness, so the contrast is the non-text 3:1 of WCAG 1.4.11 with a margin
(`TestLaneColorsReachNonTextContrastOnTheBackgroundAndTheSelectedRow`, 13 themes) and any two are at least CIE76 delta E 20
apart (`TestLaneColorsAreToldApartOnEveryTheme`; the shipped values are 27 or more apart). Past eight lanes a colour is
reused, which the graph tolerates because colour is never what identifies a lane: the strokes do.

**Backgrounds of a two-column diff (GG-40).** `theme.ColorDiffAdded`, `ColorDiffDeleted`, `ColorDiffAddedChanged` and `ColorDiffDeletedChanged` are the tint
of an added line (green, HSL hue 130), of a removed line (red, hue 0) and, more saturated, of the characters that changed inside each. A theme file declares them as
`diff_added`, `diff_deleted`, `diff_added_changed` and `diff_deleted_changed`, and every shipped theme declares all four
(`TestEveryShippedThemeDeclaresItsFourDiffColours`); a theme without the keys falls back to `diffTint`, the background's own lightness moved 7 % and 13 % away
from the text at saturation 40 % and 55 %, with the same two hues. The hue is the diff's, not the theme's OK and error colours (a pink error would give a violet removal): all 13 themes
are held to green 90 to 160 degrees and red 340 to 20 (`TestAddedTintsAreGreenAndRemovedTintsAreRedOnEveryTheme`; the fallback too, on each theme's background). The text on them is `ColorText`: each shipped value is the tint nearest to 13 CIE76 from the surface under it
(the characters from the line) that keeps the text at 4.5:1 or more, so `TestTextReachesItsContrastOnEveryDiffBackgroundOfEveryTheme` holds on the 13 themes. The floors are C* 8
and 14, 10 CIE76 from the surface under a tint and between an added and a removed one (measured minimum 14.6); solarized light alone has soft floors (C* 5 and 8, and its
removed characters 3 CIE76 from their line), because its text is 4.9:1 on its own background and a tint that keeps 4.5:1 is pale. The table of values is in the
tests' failure messages, not in this file. A tint is a background: the `+` and `-` stay in the text and an empty cell is hatched, so colour is never the only carrier.

## Breadcrumb trails that fit — `theme.RenderTrail` (DEVDESK-769)

A breadcrumb row (Rule 123) is a row of pills, `" label "` each, one cell apart. Its length follows the data (folder
depth, a job label), so it used to overflow the line and wrap. `theme.RenderTrail(tabs, width)` is the one way to draw
one: `PadWithBg(Bg(" ")+RenderTabs(FitTrail(labels, width-1), last), width)`, a line of exactly `width` cells (empty at
width 0, before the first `tea.WindowSizeMsg`). The four callers are `ws`, the forge explorer, `:jobs` (item level) and
the registry level of OCI resources. A navigable tab bar (the OCI resource tabs) is not a trail and keeps `RenderTabs`.

`FitTrail(labels, room)` measures the plain text with `ansi.StringWidth` before any style is applied (Rule 122): a
pill costs `width+2`, a gap 1, and `TestRenderTabsWidthIsTheTrailCost` checks that figure against what `RenderTabs`
draws. The current segment is always the last label, and there is no "home" anchor. In order:

1. The trail fits: the same slice comes back, and the line is byte for byte what it was.
2. Otherwise `["…"] + the k last labels`, the largest `k >= 1` that fits (the `…` pill costs 3, plus its gap).
3. Otherwise the head pill and the current segment cut at its end with `ansi.Truncate(last, room-6, "…")`.
4. Under 8 cells of room (fewer than 2 cells of label beside the head pill), or when there is a single segment, only
   the cut segment: `ansi.Truncate(last, room-2, "…")`, so a `…` head never stands for nothing. Under 3 cells, no pill.

The label is cut at its end, on a grapheme boundary: a wide character is never split, and the cut loses at most one
cell. `theme.TrailEllipsis` is the one-cell `…` (U+2026), not `theme.Ellipsis` (`...`). The input is never modified.

Limits: `x/ansi` counts a Nerd Font glyph (private use area) as one cell, and the terminal may draw it in two, so a
trail full of icons can overshoot by one cell per icon on such a terminal (the same gap as Rule 125's icon column). A
pill that is already one of the labels `…` is not told apart from the head pill.

### Part A of DEVDESK-770

The same test holds, on the same surfaces, `ColorSecondary` (4.5:1 on the background, 3:1 on the selected row, where
it is the dot and the icons), `ColorTableHeaderFg`, `ColorPrimary`, `ColorTitleFg` and `ColorAppTitleFg` (4.5:1 on the
background), and the frame border `ColorViewportBorder` (3:1 on the background, a non-text object). A second test,
`TestEveryTextPairReachesItsContrastOnEveryTheme`, holds the pairs that are painted on a background of their own: the
active tab, the focused primary button, the unfocused primary and secondary buttons, the inactive command line
(`cmd_line_inactive_fg`, aligned on `color_dim`). `internal/ui/theme/tune_test.go` proposes the smallest move
(`DEVDESK_THEME_TUNE=1 go test ./internal/ui/theme/ -run TestSuggestTones -v`). Figures and what is still under the
bar when it was written (the `Yes` and success buttons; the LOW and HIGH badges and the gauge rail are part B above) are in
`docs/measurements/2026-11-24-theme-text-contrast-2.md`; the border decision is D179 in `docs/backlog.md`.

## Secondary text and primary text: a known gap on three themes (DEVDESK-773, D182)

On three themes `ColorDim` (secondary text) stays close to `ColorText` (body text). The CIE76 delta E between them is
5.6 on solarized-dark, 0.8 on solarized-light and 4.6 on catppuccin-latte
(`docs/measurements/2026-11-24-theme-text-contrast-2.md`, "Not done here"). Both colours still reach 4.5:1
(WCAG 1.4.3), so the gap is not a contrast failure. It remains a breach of WCAG 1.4.1 (Use of Color) on three themes,
assumed and accepted, not zero. Nothing is re-rendered (D182 in `docs/backlog.md`).

**What carries the distinction instead:**

- Position: the Key and Value columns, breadcrumb trails, subtitles.
- Weight: `DimStyle` is not bold, while titles and keys are, and the active breadcrumb segment is bold.
- Italic: `HelpStyle` and the disabled button (`TestTheDisabledButtonDiffersFromAnEnabledOneByMoreThanColour`).
- Glyph or label: `IconLock` on a locked checkbox (`theme.RenderCheckboxLocked`), `-` or `0` for an absence, the
  severity labels, the reasons in the footer.
- Background: the active tab against an inactive one.

**Design rule: information never rests on Dim versus Text alone.** `ColorDim` reinforces a hierarchy that something
else already carries; it never carries a state by itself. **No test checks this rule.** The UX review does.

**Known residual gaps** (they follow from D182, point 5):

- `OptionConfirmModal.View()` (`internal/ui/components/option_confirm_modal.go`): a locked checkbox is drawn in
  `ColorDim` with no lock glyph and no label, so colour alone tells it from an available, unfocused checkbox. This is
  an open gap. A separate story fixes it, and that story changes the rendering, so it reopens the decision.
- Placeholders are `ColorDim` against a typed value in `ColorText` (`theme.StyleTextInput`, `styleTextInput` in
  `internal/ui/setup/styles.go`, `WrappedInput.View()` in `internal/ui/components/wrapped_input.go`). The cursor, the
  label, and the placeholder vanishing on input offset it.
- `ColorSyntaxComment` and `ColorSyntaxPunct` are aliases of `ColorDim` (`internal/ui/theme/manager.go`). The `#` or
  `//` marker carries the meaning.

The list is not exhaustive: the `Suggestion` style of the textinput, for one, is not examined here.

**Limits.** The delta E values are computed, and no terminal was looked at. No test holds the design rule.

**What reopens the decision:** another theme with a delta E below 3, or a component that uses only `Dim` to show a
state.

## Dashboard clocks and terminal focus (DEVDESK-210)

The dashboard runs three independent clocks (`internal/ui/dashboard/model.go`):
host sampling every 1 s (`HostTickMsg`), docker metrics every 5 s
(`DockerTickMsg`), and a slow round (`RefreshTickMsg`: services, forge stats,
disk usage, workspaces, posture) at `refreshInterval`. The 1 s and 5 s
intervals are vars so a test can shorten them.

While `Model.blurred` is set (from `shared.TerminalFocusMsg`), each tick re-arms
its own timer and skips its reads. On the focus edge (`Resume`)
`handleTerminalFocus` reads once for each clock (`slowRound`, `sampleHost`,
`fetchDockerMetrics`) and arms nothing: the chains kept their timers, so a new
one would double the rate. `refreshAll` is `slowRound` plus its timer. The
`OCI` view follows the same rule, see `network.md`.
