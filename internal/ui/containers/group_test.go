package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// ── Criterion 1: adjacent, by project then by name ──────────────────────────

func TestGroupPutsTheContainersOfAProjectNextToEachOther(t *testing.T) {
	m := groupModel(t)
	if got := names(m); !equalNames(got, groupNameOrder) {
		t.Fatalf("setup: the order before g is %q, want %q", got, groupNameOrder)
	}

	m = grouped(t, m)

	if got := names(m); !equalNames(got, groupedOrder) {
		t.Errorf("after g the order is\n%q\nwant\n%q\n(projects case-insensitively alpha, shop, Zeta; names case-insensitively inside a project; no project last)", got, groupedOrder)
	}
	assertEachProjectIsOneRun(t, m)
	// The rows on screen are the rows of the order: the cursor resolves against the grouped slice.
	assertCursorWalksTheOrder(t, m)
}

// Inside a project the order is by name, ascending, whatever the sort that was on before `g`: the
// criterion says "triés par projet puis par nom".
func TestGroupOrdersByProjectThenNameWhateverTheSortBefore(t *testing.T) {
	for presses := 0; presses <= 12; presses++ {
		t.Run(fmt.Sprintf("after %d presses of the sort key", presses), func(t *testing.T) {
			m := groupModel(t)
			for range presses {
				m = feed(t, m, testutil.Key("."))
			}
			m = grouped(t, m)
			if got := names(m); !equalNames(got, groupedOrder) {
				column, desc := m.containerTable.SortState()
				t.Errorf("order after g = %q, want %q (sort state reported: column %d desc=%v)", got, groupedOrder, column, desc)
			}
		})
	}
}

// Two containers with the same name and the same project keep the order of the list: a sort that
// is not stable would swap them from one refresh to the next.
func TestGroupIsStableOnATie(t *testing.T) {
	list := []docker.Container{
		gctr("t1", "twin", "shop", "running"),
		gctr("t2", "twin", "shop", "running"),
		gctr("t3", "twin", "shop", "running"),
		gctr("t4", "twin", "blog", "running"),
	}
	m := grouped(t, activityModel(t, 160, list...))
	var ids []string
	for _, c := range m.containerTable.Visible() {
		ids = append(ids, c.ID[:2])
	}
	if want := []string{"t4", "t1", "t2", "t3"}; !slices.Equal(ids, want) {
		t.Errorf("ids in order = %v, want %v (blog first, then the three twins in list order)", ids, want)
	}
	// Again from a list that came back in another order: the ties follow the list, not a memory.
	reversed := []docker.Container{list[2], list[1], list[0], list[3]}
	m = feed(t, m, ContainersListMsg{Containers: reversed})
	ids = nil
	for _, c := range m.containerTable.Visible() {
		ids = append(ids, c.ID[:2])
	}
	if want := []string{"t4", "t3", "t2", "t1"}; !slices.Equal(ids, want) {
		t.Errorf("ids after the reordered list = %v, want %v", ids, want)
	}
}

// ── Criterion 1: a second g gives back the previous order ───────────────────

func TestASecondGGivesBackTheOrderOfBefore(t *testing.T) {
	m := groupModel(t)
	column0, desc0 := m.containerTable.SortState()
	m = grouped(t, m)
	if got := names(m); !equalNames(got, groupedOrder) {
		t.Fatalf("after the first g the order is %q, want %q: there is nothing to give back", got, groupedOrder)
	}
	m = grouped(t, m)

	if got := names(m); !equalNames(got, groupNameOrder) {
		t.Errorf("after g g the order is %q, want the one of before, %q", got, groupNameOrder)
	}
	if column, desc := m.containerTable.SortState(); column != column0 || desc != desc0 {
		t.Errorf("sort after g g = (column %d, desc=%v), want (column %d, desc=%v)", column, desc, column0, desc0)
	}
}

// "L'ordre précédent" is the sort column and its direction as they were: every stop of the `.`
// cycle comes back exactly, and the arrow of the header with it.
func TestGGRestoresEveryStopOfTheSortCycle(t *testing.T) {
	for presses := 0; presses <= 20; presses++ {
		t.Run(fmt.Sprintf("after %d presses of the sort key", presses), func(t *testing.T) {
			m := groupModel(t)
			for range presses {
				m = feed(t, m, testutil.Key("."))
			}
			column0, desc0 := m.containerTable.SortState()
			before, headerBefore := names(m), m.containerTable.View()

			m = grouped(t, m)
			if got := names(m); !equalNames(got, groupedOrder) {
				t.Fatalf("after the first g the order is %q, want %q: there is nothing to give back", got, groupedOrder)
			}
			m = grouped(t, m)

			if column, desc := m.containerTable.SortState(); column != column0 || desc != desc0 {
				t.Errorf("sort after g g = (column %d, desc=%v), want (column %d, desc=%v)", column, desc, column0, desc0)
			}
			if got := names(m); !equalNames(got, before) {
				t.Errorf("order after g g = %q, want %q", got, before)
			}
			if got := m.containerTable.View(); got != headerBefore {
				t.Errorf("the table drawn after g g differs from the one before (sort arrow or rows):\n%s\nwant\n%s", ansi.Strip(got), ansi.Strip(headerBefore))
			}
		})
	}
}

// "Aucun tri explicite" is a state too: the rows come back in the order of the list, and the table
// reports no sort column, not Name ascending.
func TestGGRestoresTheAbsenceOfAnExplicitSort(t *testing.T) {
	m := groupModel(t)
	m.containerTable.SetSort(-1, false)
	before := names(m)
	if column, _ := m.containerTable.SortState(); column != -1 {
		t.Fatalf("setup: the sort column is %d, want -1", column)
	}
	if equalNames(before, groupNameOrder) {
		t.Fatalf("setup: the unsorted order %q is the Name order, the test could not tell", before)
	}

	mid := grouped(t, m)
	if got := names(mid); !equalNames(got, groupedOrder) {
		t.Errorf("order while grouped = %q, want %q", got, groupedOrder)
	}
	m = grouped(t, mid)

	if column, desc := m.containerTable.SortState(); column != -1 || desc {
		t.Errorf("sort after g g = (column %d, desc=%v), want (-1, false): no explicit sort", column, desc)
	}
	if got := names(m); !equalNames(got, before) {
		t.Errorf("order after g g = %q, want the list order %q", got, before)
	}
}

// ── PROPOSED: `.` while grouped ─────────────────────────────────────────────

// PROPOSED (question for the story): `.` ends the grouping and applies the sort step it asks for,
// the step the table would have made without `g`. Name ascending becomes Name descending, the
// rows are no longer grouped, and the footer line goes. The change to make if the answer is
// different (`.` ignored while grouped, or `.` cycling inside the groups) is this test alone.
func TestDotWhileGroupedEndsTheGroupingAndSorts(t *testing.T) {
	m := grouped(t, groupModel(t))

	m = feed(t, m, testutil.Key("."))

	if column, desc := m.containerTable.SortState(); column != columnName || !desc {
		t.Errorf("sort after g . = (column %d, desc=%v), want (name, desc): the step `.` makes from the sort before g", column, desc)
	}
	want := slices.Clone(groupNameOrder)
	slices.Reverse(want)
	if got := names(m); !equalNames(got, want) {
		t.Errorf("order after g . = %q, want Name descending %q", got, want)
	}
	m = selectNamed(t, m, "Web01")
	if got := footerLine(m, 200); projectLine.MatchString(got) {
		t.Errorf("the footer still says %q after `.` ended the grouping", projectLine.FindString(got))
	}
	// And `g` groups again from where the sort stands now.
	m = grouped(t, m)
	if got := names(m); !equalNames(got, groupedOrder) {
		t.Errorf("order after g . g = %q, want %q", got, groupedOrder)
	}
}

// PROPOSED (question for the story): `z` is the reset of the filters (the state tokens and the
// search), not of the grouping: the view stays grouped, on the running containers.
func TestResetKeepsTheGrouping(t *testing.T) {
	m := grouped(t, groupModel(t))

	m = feed(t, m, testutil.Key("z"))

	// Running only: alpha1; Cache, dbase, Web01; solo1.
	if want, got := []string{"alpha1", "Cache", "dbase", "Web01", "solo1"}, names(m); !equalNames(got, want) {
		t.Errorf("after g z the order is %q, want the running containers, still grouped: %q", got, want)
	}
}

// ── The filters and the search work as before, on the grouped rows ──────────

func TestGroupAppliesToTheRowsTheFiltersLeave(t *testing.T) {
	// The view opens on the running containers.
	m := feed(t, newTestModel(t), ContainersListMsg{Containers: groupFixtures()})
	m = grouped(t, m)
	if want, got := []string{"alpha1", "Cache", "dbase", "Web01", "solo1"}, names(m); !equalNames(got, want) {
		t.Errorf("grouped, running only: %q, want %q", got, want)
	}

	// `s` alone replaces the default: the stopped ones, jobs1 (shop), Zed0, Zed1 (Zeta), solo2.
	m = feed(t, m, testutil.Key("s"))
	if want, got := []string{"jobs1", "Zed0", "Zed1", "solo2"}, names(m); !equalNames(got, want) {
		t.Errorf("grouped, stopped only: %q, want %q", got, want)
	}
	// And the four together are the whole list again, grouped.
	m = feed(t, m, testutil.Key("r"), testutil.Key("p"), testutil.Key("t"))
	if got := names(m); !equalNames(got, groupedOrder) {
		t.Errorf("grouped, every state: %q, want %q", got, groupedOrder)
	}
}

func TestGroupAppliesToTheRowsASearchLeaves(t *testing.T) {
	m := grouped(t, groupModel(t))

	// A search by state: jobs1 (shop), Zed0, Zed1 (Zeta), solo2 (no project), grouped. By name alone it
	// would be jobs1, solo2, Zed0, Zed1.
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("exited")...)
	m = feed(t, m, testutil.Key("enter"))
	if want, got := []string{"jobs1", "Zed0", "Zed1", "solo2"}, names(m); !equalNames(got, want) {
		t.Errorf("grouped and searching \"exited\": %q, want %q", got, want)
	}

	// `/` finds a project as it did.
	m = feed(t, m, testutil.Key("z"))
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("shop")...)
	m = feed(t, m, testutil.Key("enter"))
	if want, got := []string{"Cache", "dbase", "Web01"}, names(m); !equalNames(got, want) {
		t.Errorf("grouped and searching \"shop\": %q, want the running containers of the project, %q", got, want)
	}
}

// The letter typed into the search is text, not the key: the bar has the keyboard.
func TestGTypedInTheSearchIsText(t *testing.T) {
	m := groupModel(t)
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("g")...)
	m = feed(t, m, testutil.Key("esc"))
	if got := names(m); !equalNames(got, groupNameOrder) {
		t.Errorf("a g typed in the search left the order %q, want it untouched %q", got, groupNameOrder)
	}
	if q := m.containerTable.FilterBar().SearchQuery(); q != "" {
		t.Errorf("esc left the query %q", q)
	}
	// Out of the bar, the same letter is the key.
	m = grouped(t, m)
	if got := names(m); !equalNames(got, groupedOrder) {
		t.Errorf("g after the search closed left the order %q, want %q", got, groupedOrder)
	}
}

// ── A new list keeps the grouping ───────────────────────────────────────────

func TestAnotherListKeepsTheGrouping(t *testing.T) {
	m := grouped(t, groupModel(t))

	// The 2 s refresh: a container of a new project appears, one of shop stops, one has no project.
	next := groupFixtures()
	next[0].State = "exited" // Web01
	next = append(next, gctr("h1", "beta1", "beta", "running"), gctr("h2", "solo0", "", "running"))
	m = feed(t, m, ContainersListMsg{Containers: next})

	want := []string{"alpha1", "beta1", "Cache", "dbase", "jobs1", "Web01", "Zed0", "Zed1", "solo0", "solo1", "solo2"}
	if got := names(m); !equalNames(got, want) {
		t.Errorf("order after another list = %q, want %q", got, want)
	}

	// The live metrics are not a new grouping either.
	metrics := map[string]docker.Container{}
	for _, c := range next {
		metrics[c.ID] = docker.Container{ID: c.ID, CPUPercent: 50, MemUsage: "10MiB / 1GiB", MemPercent: 1}
	}
	m = feed(t, m, ContainerMetricsMsg{Metrics: metrics})
	if got := names(m); !equalNames(got, want) {
		t.Errorf("order after the metrics = %q, want %q", got, want)
	}

	// And g still gives back the order of before it, applied to the new list.
	m = grouped(t, m)
	if column, desc := m.containerTable.SortState(); column != columnName || desc {
		t.Errorf("sort after g g = (column %d, desc=%v), want (name, asc)", column, desc)
	}
	wantPlain := []string{"alpha1", "beta1", "Cache", "dbase", "jobs1", "solo0", "solo1", "solo2", "Web01", "Zed0", "Zed1"}
	if got := names(m); !equalNames(got, wantPlain) {
		t.Errorf("order after the second g = %q, want %q", got, wantPlain)
	}
}

// ── Criterion 3: no project, last ───────────────────────────────────────────

func TestContainersWithoutAProjectComeTogetherLast(t *testing.T) {
	m := grouped(t, groupModel(t))
	projects := projectsOf(m)
	n := len(projects)
	if n < 2 || projects[n-1] != "" || projects[n-2] != "" {
		t.Fatalf("projects in row order = %q, want the two containers with no project last", projects)
	}
	for i, p := range projects[:n-2] {
		if p == "" {
			t.Errorf("row %d has no project and is not at the end: %q", i, projects)
		}
	}
	// With the stopped containers filtered out (every state was on, `s` turns it off), still last.
	m = feed(t, m, testutil.Key("s"))
	if p := projectsOf(m); len(p) == 0 || p[len(p)-1] != "" {
		t.Errorf("after s the projects are %q, want the container with no project last", p)
	}
}

// Nothing to group: the list is the one `.` gives, and nothing is invented (no group of its own).
func TestGroupOfContainersAllWithoutAProjectChangesNothing(t *testing.T) {
	list := []docker.Container{gctr("n2", "solo2", "", "running"), gctr("n1", "solo1", "", "running")}
	m := activityModel(t, 160, list...)
	before := names(m)
	m = grouped(t, m)
	if got := names(m); !equalNames(got, before) {
		t.Errorf("order = %q, want %q", got, before)
	}
}

// Regression guard, green before the change: outside the grouping `.` on Project keeps what it did
// (the rows with no project first when ascending); `g` is not a second meaning of that sort.
func TestSortByProjectOutsideTheGroupingStillPutsNoProjectFirst(t *testing.T) {
	m := groupModel(t)
	for range 60 {
		m = feed(t, m, testutil.Key("."))
		if column, desc := m.containerTable.SortState(); !desc && column == columnProject {
			break
		}
	}
	if column, desc := m.containerTable.SortState(); desc || column != columnProject {
		t.Fatalf("could not reach Project ascending: column %d desc=%v", column, desc)
	}
	projects := projectsOf(m)
	if len(projects) < 2 || projects[0] != "" || projects[1] != "" {
		t.Errorf("Project ascending = %q, want the containers with no project first", projects)
	}
}

// ── Narrow terminal: the Project column is gone, the grouping is not ────────

func TestGroupWorksWhenTheProjectColumnHasDropped(t *testing.T) {
	m := activityModel(t, 40, groupFixtures()...)
	if strings.Contains(ansi.Strip(m.Render()), "Project") {
		t.Fatal("setup: the Project column is still on screen at width 40")
	}
	m = grouped(t, m)
	if got := names(m); !equalNames(got, groupedOrder) {
		t.Errorf("order at width 40 = %q, want %q", got, groupedOrder)
	}
	m = selectNamed(t, m, "dbase")
	if got := footerLine(m, 120); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Errorf("footer at width 40 = %q, want it to say shop — 3 of 4 running", got)
	}
}

// ── Criterion 4 (Rule 139): an empty table stays a table ────────────────────

func TestGOnAnEmptyTableIsANoOpAndTheTableStaysATable(t *testing.T) {
	// Nothing listed, and a list the opening filter hides entirely.
	for name, m := range map[string]Model{
		"no container": feed(t, newTestModel(t), ContainersListMsg{Containers: nil}),
		"all hidden": feed(t, newTestModel(t), ContainersListMsg{Containers: []docker.Container{
			gctr("e1", "stopped1", "shop", "exited"), gctr("e2", "stopped2", "", "exited")}}),
	} {
		t.Run(name, func(t *testing.T) {
			if n := len(m.containerTable.Visible()); n != 0 {
				t.Fatalf("setup: %d rows are visible", n)
			}
			// g is advertised and lit with no row to act on: it acts on the list, not on a row.
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "g") {
				t.Errorf("g is not advertised and lit with an empty table; shortcuts = %v", testutil.ShortcutKeys(m.GetShortcuts()))
			}

			next, issued := pressG(t, m)

			if issued {
				t.Error("g on an empty table issued a command")
			}
			if out := ansi.Strip(next.Render()); !strings.Contains(out, "Name") {
				t.Errorf("the empty table lost its header (Rule 139):\n%s", out)
			}
			footer := footerLine(next, 120)
			if strings.Contains(footer, "failed") || strings.Contains(footer, "Error") || projectLine.MatchString(footer) {
				t.Errorf("footer = %q, want no error and no project line on an empty table", footer)
			}
			if next.getSelectedContainer() != nil {
				t.Error("a container is selected in an empty table")
			}
		})
	}
}

// ── g calls no engine ───────────────────────────────────────────────────────

func TestGCallsNoEngineOnDockerAndPodman(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		// An empty scenario is strict: any argv fails the test with the argv received.
		fake := fakecli.Install(t, fakecli.Scenario{}, shape.Binary)

		m := groupModel(t)
		for i := range 4 { // grouped, plain, grouped, plain
			next, issued := pressG(t, m)
			if issued {
				t.Errorf("press %d: g issued a command", i+1)
			}
			m = next
			if want := map[bool][]string{true: groupedOrder, false: groupNameOrder}[i%2 == 0]; !equalNames(names(m), want) {
				t.Fatalf("press %d: order = %q, want %q (g did nothing, or did not toggle)", i+1, names(m), want)
			}
		}
		if calls := fake.Invocations(); len(calls) != 0 {
			t.Errorf("the engine was called %d time(s) by g: %+v", len(calls), calls)
		}
	})
}

// ── Performance: no Printable on every comparison ───────────────────────────

// 2000 containers over 150 projects whose names are 256 bytes long (the bound of the label's
// value). Not a benchmark: the grouping, and the footer on every frame, must stay a small multiple
// of the cost of the sort the table already does, measured on the same machine in the same run,
// so that a slow runner or -race does not flake it and a gross regression still fails it.
func TestGroupOfTwoThousandContainersIsFast(t *testing.T) {
	list := make([]docker.Container, 0, 2000)
	for i := range 2000 {
		n := (i * 7919) % 2000 // a scrambled, deterministic order
		project := fmt.Sprintf("proj-%03d-%s", n%150, strings.Repeat("x", 240))
		state := "running"
		if n%3 == 0 {
			state = "exited"
		}
		list = append(list, gctr(fmt.Sprintf("p%04d", n), fmt.Sprintf("c%04d", n), project, state))
	}
	m := activityModel(t, 200, list...)

	// The reference is the same table doing the same kind of work through the same path: three
	// presses of the sort key (a rebuild of 2000 rows sorted by Name, then Name descending, then
	// Image). It slows down with the machine and with -race exactly as the grouping does, which a
	// fixed number of seconds does not (a 3 s limit failed under -race on a CI runner). Measured
	// here, the grouping costs about 1.4 x the reference with and without -race; a Printable
	// of the 256-byte label per comparison costs about 7 x, and a quadratic sort with it far more.
	ref := m
	start := time.Now()
	for range 3 {
		ref = feed(t, ref, testutil.Key("."))
	}
	reference := time.Since(start)

	start = time.Now()
	m = grouped(t, m)
	_ = footerLine(m, 200) // the line is derived on every frame
	m = grouped(t, m)
	grouped(t, m)
	took := time.Since(start)
	t.Logf("three presses of g: %v; three presses of the sort key: %v", took, reference)
	if limit := max(4*reference, 100*time.Millisecond); took > limit {
		t.Errorf("three presses of g on 2000 containers took %v, want under %v (4 x the %v of three presses of the sort key): a Printable per comparison or a quadratic sort?", took, limit, reference)
	}

	m = grouped(t, activityModel(t, 200, list...))
	if len(m.containerTable.Visible()) != 2000 {
		t.Fatalf("%d rows visible, want 2000", len(m.containerTable.Visible()))
	}
	assertEachProjectIsOneRun(t, m)
	if !slices.IsSortedFunc(m.containerTable.Visible(), func(a, b docker.Container) int {
		return strings.Compare(strings.ToLower(a.Project), strings.ToLower(b.Project))
	}) {
		t.Error("the 2000 rows are not in project order")
	}
}
