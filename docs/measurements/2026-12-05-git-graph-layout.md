# What the layout of the commit graph and a table of commits cost, measured (Linux)

Measurement note of 2026-12-05. It reports the benchmarks of `internal/gitgraph` (the lane layout) and of
`internal/ui/datatable` (a commit table with a graph column) on one Linux machine, over the synthetic histories of
`internal/gitgraph/synth`, and compares them with the proposed budget. It does not change the budget, and it measures nothing but Linux.

Reading convention: **Measured** = the median of five runs (`-count=5`), as `go test -bench` printed it; the range is the minimum and the maximum of
the five. Nothing is rounded except to three significant figures.

## Conditions

| | |
|---|---|
| Machine | Intel Core Ultra 7 155H (22 threads), Linux 6.12.107 (Debian 13), amd64, a development machine in use: the load average read 2.8 when the layout series started, and 6.6 falling to 3 over the table series |
| Go | 1.27.4 |
| git | 2.47.3 on the machine, **not used**: no benchmark reads a repository, see "What is not measured" |
| Caches | warm. The history of each size is generated once, before the timed loop; the Go build cache is warm; the GC is the default one (`GOGC=100`), and `-benchmem` counts what each call allocates |
| Method | `go test -run '^$' -bench . -benchmem -count=5 ./internal/gitgraph` and `go test -run '^$' -bench BenchmarkGraph -benchmem -count=5 ./internal/ui/datatable`; each benchmark loops with `b.Loop`. No assertion of a duration anywhere in the normal suite |
| Histories | `synth.Standard(commits, branches)`: seed 1, merge rate 0.12, octopus rate 0.05, one root; 500, 5 000 and 50 000 commits over 2, 10 and 40 branches (the drawing is 2, 10 and 40 columns wide) |
| Table | six columns (Graph, Commit, Subject, Author, Date, Refs), 120 columns wide. The Graph cell is a **stand-in** drawn from `gitgraph.Row` with box characters, not the renderer, which is not written yet |

## The layout (`BenchmarkLayout`, from an empty state)

| Commits | 2 branches | 10 branches | 40 branches | Allocations per call |
|---|---|---|---|---|
| 500 | 0.027 ms (0.026 to 0.029) | 0.064 ms (0.062 to 0.066) | 0.134 ms (0.131 to 0.140) | 4 to 12 |
| 5 000 | 0.306 ms (0.299 to 0.318) | 0.765 ms (0.715 to 0.799) | 1.36 ms (1.29 to 1.40) | 4 to 12 |
| 50 000 | 2.45 ms (2.36 to 2.49) | 6.12 ms (6.09 to 6.39) | 12.1 ms (11.9 to 12.2) | 5 to 17 |

The allocations do not grow with the number of commits (the cells are cut from a few shared chunks, the rows are one slice): 5 177 576 bytes for
50 000 commits on two branches, 9 899 441 on forty. Cost per commit: 50 to 70 ns on two branches, 120 to 160 ns on ten, 240 to 280 ns on forty
(`ns/commit` in the output): it follows the number of open lanes, which a row scans to find the commit it is waiting for.

Paged (`BenchmarkLayoutPaged`, 5 000 commits 500 at a time, each page on the state of the one before): 0.282 ms, 0.672 ms and 1.27 ms for 2, 10 and 40
branches, the same work as one call plus the copy of the state, 40 to 90 allocations for ten pages.

## The table (`internal/ui/datatable`)

`SetItems` rebuilds every cell of every row (`datatable.rebuild`), so it is linear in the number of rows:

| Rows | Branches | `SetItems` | Allocations |
|---|---|---|---|
| 500 | 2 | 3.29 ms (3.14 to 3.34) | 7 766 |
| 500 | 10 | 3.65 ms (3.55 to 3.75) | 9 071 |
| 500 | 40 | 3.87 ms (3.79 to 4.06) | 9 057 |
| 1 000 | 10 | 4.97 ms (4.94 to 5.29) | 11 566 |
| 2 000 | 10 | 6.84 ms (6.71 to 6.93) | 16 600 |
| 5 000 | 2 | 9.97 ms (9.72 to 10.2) | 17 536 |
| 5 000 | 10 | 12.5 ms (12.4 to 12.8) | 31 640 |
| 5 000 | 40 | 12.3 ms (12.1 to 12.9) | 31 608 |
| 10 000 | 10 | 21.8 ms (21.5 to 22.4) | 56 672 |

One frame (`BenchmarkGraphView`, 120x40, a page of 500 commits, the cursor on row 3): 0.615 ms on 2 branches, 0.637 ms on 10, 0.650 ms on 40, about
5 300 allocations.

Memory (`BenchmarkGraphMemory`, the heap alive after a GC, counting the hashes of the commits, their layout, the items and the table): **0.377 MB
after one page of 500 commits and 3.37 MB after ten pages (5 000 commits)**, on ten branches. Only the hashes of the commits survive (the rows and the
items point into them); their `Parents` do not, so a view that kept the parsed commits would hold more. "Ten pages" is one `Layout` call over 5 000
commits, not ten calls on a carried state.

## Against the proposed budget

| Measure | Budget | Measured | Verdict |
|---|---|---|---|
| Layout of 500 commits | 5 ms | 0.027 to 0.134 ms, whatever the number of branches | passed |
| Layout of 50 000 commits | 100 ms | 2.45 to 12.1 ms | passed |
| `SetItems` of one page (500 rows) | 30 ms | 3.29 to 3.87 ms | passed |
| One frame, 120x40 | 8 ms | 0.615 to 0.650 ms | passed |
| Memory, 5 000 commits | 30 MB | 3.37 MB | passed |
| Reading the history (`git log`) | not budgeted here | not measured | open |

## The ceiling of rows for the table

`datatable.rebuild` stays inside the 30 ms of `SetItems` up to about **14 000 rows** on this machine: 12.5 ms at 5 000 rows and 21.8 ms at 10 000, and the
cost per row beyond 2 000 rows is about 1.9 microseconds (an extrapolation from those two points, not a measure). A ceiling of **5 000 rows** keeps
`SetItems` at 12.5 ms, 2.4 times under the budget, so the starting hypothesis of 5 000 holds; the budget would still hold with 10 000. Below 2 000 rows
the fixed part of a rebuild dominates (3.3 ms for 500 rows, whatever the number of branches).

## What is not measured, and what limits these figures

- **Reading the history** (the `git log` process and the parsing of `%H %P` lines, the other half of the first screen) needs a real repository, and the
  harness that builds one is not in this change. The benchmark is to be written with it; the layout itself starts after the read.
- **One platform.** Windows, macOS and WSL are not measured here, and a 22-thread machine is not a laptop on battery. Run the same commands there.
- **The Graph cell is a stand-in.** The renderer will colour lanes through `Style` and apply a glyph set; the cell it returns is plain text of about the
  same length, so the order of magnitude should hold, and the figure is to be taken again when it lands.
- **The text columns are not realistic in size.** Subjects and authors come from a short fixed list, so their strings are shared; real commits hold one
  subject each (about 60 bytes), which adds the order of half a megabyte to the 3.37 MB at 5 000 commits. The heap figure counts what the table keeps and
  nothing else: no `git log` buffer, no other view.
- **Five runs per series**, on a machine that was not idle: the ranges above are the spread of those five. A first layout series, taken at a load average
  of 17, gave the same figures within about 10 %; the one reported is the second.
