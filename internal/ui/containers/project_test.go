package containers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-51 (DEVDESK-866): the optional Project column of Containers, the value of the Compose label
// `com.docker.compose.project` that internal/docker reads out of the one `ps`.
//
// What these tests fix, from the criteria and the constraints of the story:
//
//   - the column is titled `Project`, Optional, plain text (Rule 122), never the activity column
//     (Rule 125); its cell is the label's value, EMPTY (not "-") for a container without the label;
//   - the value is untrusted engine text: it goes through components.Printable on screen and in the
//     search text, so it draws nothing but itself; it is never an argv (OC-53 and OC-54 freeze identifiers);
//   - `/` finds the rows of a project by what is on screen, `.` reaches a Project sort;
//   - a narrow terminal drops it with the optional columns. The ORDER of the drop is PROPOSED here and is
//     a question for the story: Project sits right after Health and before Update, so it goes after Update,
//     the I/O counters, the scan columns and Created, and before Health (the last optional column to go,
//     OC-35). TestProjectDropsAfterUpdateAndBeforeHealth is the one test to change if the answer differs.
//   - nothing in the view reads a file or an environment variable to find a project (guard G9 of OC-50).
//
// The tests find the column by its TITLE and never by an index: where it sits moves the offsets the
// other columns have (columnPorts, columnCreated, `columnImage + 3` in older tests).
//
// No test here calls t.Parallel (the engine and the fake CLI are global).

// ── Fixtures and helpers ────────────────────────────────────────────────────

// pctr is a running container of the given Compose project ("" for none).
func pctr(id, name, project string) docker.Container {
	c := ctr(id, name, "running", docker.StatusFacts{})
	c.Project = project
	return c
}

// projectFixtures: two containers of `shop`, one of `blog`, one of `Zeta` (case is kept), one with no
// label. None of the names is a substring of a project, a title or another name.
func projectFixtures() []docker.Container {
	return []docker.Container{
		pctr("p1", "web01", "shop"),
		pctr("p2", "dbase", "shop"),
		pctr("p3", "write", "blog"),
		pctr("p4", "mail1", "Zeta"),
		pctr("p5", "solo1", ""),
	}
}

// projectColumn is the Project column and its index, found by title.
func projectColumn(t *testing.T) (int, datatable.Column[docker.Container]) {
	t.Helper()
	found := -1
	var col datatable.Column[docker.Container]
	for i, c := range containerColumns(nil, nil) {
		if c.Title == "Project" {
			if found >= 0 {
				t.Fatalf("two columns are titled Project (%d and %d)", found, i)
			}
			found, col = i, c
		}
	}
	if found < 0 {
		t.Fatal("no column is titled \"Project\"")
	}
	return found, col
}

// jsonString is the project field the way the engine prints it (`json` of the label).
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ── Criterion 1: the column ─────────────────────────────────────────────────

func TestTheProjectColumnIsOptionalPlainTextAndNotTheActivityColumn(t *testing.T) {
	_, c := projectColumn(t)
	if !c.Optional {
		t.Error("Project is not Optional: on a narrow terminal it would truncate or push out a required column")
	}
	if c.DropFirst {
		t.Error("Project is DropFirst: it would go with the gauges, before the I/O counters and the age of the image")
	}
	if c.Indicator != nil {
		t.Error("Project sets Indicator: only datatable.IndicatorColumn may (Rule 125)")
	}
	if c.Cell == nil {
		t.Fatal("Project has no Cell")
	}
	if c.Less == nil {
		t.Error("Project has no Less: `.` must be able to sort by project (criterion 3)")
	}
	if c.Search == nil {
		t.Error("Project has no Search: `/` must find the rows of a project (criterion 3)")
	}
}

// What a cell says, written by hand: the label's value, as is, case kept; nothing for no label.
func TestTheProjectCellIsTheLabelValueAndEmptyWithoutOne(t *testing.T) {
	_, c := projectColumn(t)
	for _, tc := range []struct{ project, want string }{
		{"shop", "shop"},
		{"Blog_Prod-2", "Blog_Prod-2"}, // case and punctuation kept
		{"projet-é", "projet-é"},
		{"", ""}, // no label, or an empty one: empty, not "-" (criterion 1)
	} {
		got := c.Cell(pctr("c1", "web01", tc.project))
		if got != tc.want {
			t.Errorf("Project %q: cell = %q, want %q", tc.project, got, tc.want)
		}
		if strings.Contains(got, "\x1b") {
			t.Errorf("Project %q: the cell carries an escape sequence (Rule 122): %q", tc.project, got)
		}
	}
}

// The value comes from the container, so it is the engine's text and draws nothing but itself.
func TestTheProjectCellAndSearchTextAreMadePrintable(t *testing.T) {
	_, c := projectColumn(t)
	for _, raw := range []string{
		"\x1b[31mshop\x1b[0m",
		"shop\u202e\u2066reversed",
		"sh\nop\tx",
		"\x1b]0;title\x07shop",
		"shop\x00\x7f\u2028",
	} {
		ct := pctr("c1", "web01", raw)
		cell := c.Cell(ct)
		if want := components.Printable(raw); cell != want {
			t.Errorf("Project %q: cell = %q, want components.Printable(value) = %q", raw, cell, want)
		}
		for _, r := range cell {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
				t.Errorf("Project %q: the cell holds %U, which is not printable: %q", raw, r, cell)
			}
		}
		// A filter must not find a row by text the user cannot see: the search text is the cell.
		if got := c.Search(ct); got != cell {
			t.Errorf("Project %q: search text = %q, want what is on screen, %q", raw, got, cell)
		}
	}
}

// The table prints the project of every row on a terminal wide enough for every column, in plain text.
func TestTheTableShowsTheProjectOfEveryRow(t *testing.T) {
	m := activityModel(t, 260, projectFixtures()...)
	out := ansi.Strip(m.Render())
	if !strings.Contains(out, "Project") {
		header, _, _ := strings.Cut(strings.TrimLeft(out, "\n"), "\n")
		t.Fatalf("no Project header at width 260, the header line is %q", squeeze(header))
	}
	for name, project := range map[string]string{"web01": "shop", "dbase": "shop", "write": "blog", "mail1": "Zeta"} {
		if row := ansi.Strip(renderedRowFor(t, m, name)); !strings.Contains(row, project) {
			t.Errorf("row %s = %q, want it to contain its project %q", name, squeeze(row), project)
		}
	}
	// No label: the row says no project, and no dash stands for one.
	row := ansi.Strip(renderedRowFor(t, m, "solo1"))
	for _, project := range []string{"shop", "blog", "Zeta"} {
		if strings.Contains(row, project) {
			t.Errorf("row solo1 = %q names the project %q it does not have", squeeze(row), project)
		}
	}
	for _, r := range tableRows(m) {
		for i, cell := range r {
			if strings.Contains(cell, "\x1b") {
				t.Errorf("row %v cell %d carries an escape sequence (Rule 122): %q", r[columnName], i, cell)
			}
		}
	}
	// Rule 139: the table is still a table when no row has a project.
	m = activityModel(t, 260, pctr("n1", "solo1", ""), pctr("n2", "solo2", ""))
	if out := ansi.Strip(m.Render()); !strings.Contains(out, "solo1") || !strings.Contains(out, "solo2") {
		t.Errorf("a list with no project lost its rows:\n%s", out)
	}
}

// A project on screen follows the list: a container recreated without its label loses it on the next
// list, and the live metrics that arrive in between do not touch it.
func TestTheProjectFollowsTheListAndSurvivesTheMetrics(t *testing.T) {
	m := activityModel(t, 260, pctr("p1", "web01", "shop"))
	if row := ansi.Strip(renderedRowFor(t, m, "web01")); !strings.Contains(row, "shop") {
		t.Fatalf("row = %q, want shop", squeeze(row))
	}

	withMetrics := docker.Container{ID: m.getSelectedContainer().ID, CPUPercent: 5, MemUsage: "10MiB / 1GiB", MemPercent: 1}
	m = feed(t, m, ContainerMetricsMsg{Metrics: map[string]docker.Container{withMetrics.ID: withMetrics}})
	if row := ansi.Strip(renderedRowFor(t, m, "web01")); !strings.Contains(row, "shop") {
		t.Errorf("after the metrics the row = %q, the project is gone", squeeze(row))
	}

	m = feed(t, m, ContainersListMsg{Containers: []docker.Container{pctr("p1", "web01", "")}})
	if row := ansi.Strip(renderedRowFor(t, m, "web01")); strings.Contains(row, "shop") {
		t.Errorf("after a list without the label the row = %q, it still says shop", squeeze(row))
	}
}

// ── Criterion 3: `/` and `.` ────────────────────────────────────────────────

func TestSlashFindsTheRowsOfAProject(t *testing.T) {
	m := listedAt(t, 200, projectFixtures()...)
	if got := sortedNames(m); len(got) != 5 {
		t.Fatalf("the opening state shows %v, want the five running containers", got)
	}

	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("shop")...)

	if got := sortedNames(m); !slices.Equal(got, []string{"dbase", "web01"}) {
		t.Errorf("searching shop shows %v, want the two containers of the project", got)
	}
}

// What is searched is what is shown, also for a project the user types in another case than the label's.
func TestSlashFindsAProjectWhateverTheCase(t *testing.T) {
	m := listedAt(t, 200, projectFixtures()...)
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("zeta")...)
	if got := sortedNames(m); !slices.Equal(got, []string{"mail1"}) {
		t.Errorf("searching zeta shows %v, want the container of project Zeta", got)
	}
}

// `.` walks the sortable columns one press at a time: Project is one of them, and it orders by project.
func TestDotSortsByProject(t *testing.T) {
	m := listedAt(t, 200, projectFixtures()...)

	reached := false
	for range 40 {
		m = feed(t, m, testutil.Key("."))
		if column, desc := m.containerTable.SortState(); !desc && m.containerTable.Table().Columns()[column].Title == "Project ▲" {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatal("40 presses of . never reached an ascending sort on Project")
	}
	assertOrderedByProject(t, m, false)

	m = feed(t, m, testutil.Key("."))
	if column, desc := m.containerTable.SortState(); !desc || m.containerTable.Table().Columns()[column].Title != "Project ▼" {
		t.Fatalf("the next press left the sort on column %d desc=%v, want Project descending", column, desc)
	}
	assertOrderedByProject(t, m, true)
}

// assertOrderedByProject reads the visible rows: the projects are in order (case is not part of it, like
// Name and Image), and the rows with no project are together at one end. WHICH end is a question for the
// story (a plain string comparison puts them first when ascending); only the grouping is asserted.
func assertOrderedByProject(t *testing.T, m Model, desc bool) {
	t.Helper()
	var order []string
	for _, c := range m.containerTable.Visible() {
		order = append(order, strings.ToLower(c.Project))
	}
	var named []string
	for _, p := range order {
		if p != "" {
			named = append(named, p)
		}
	}
	sorted := slices.Clone(named)
	slices.Sort(sorted)
	if desc {
		slices.Reverse(sorted)
	}
	if !slices.Equal(named, sorted) {
		t.Errorf("projects in row order = %q, want %q (desc=%v)", named, sorted, desc)
	}
	first, last := slices.Index(order, ""), -1
	for i, p := range order {
		if p == "" {
			last = i
		}
	}
	if first >= 0 && last-first+1 != len(order)-len(named) {
		t.Errorf("rows with no project are not together: %q", order)
	}
	if first >= 0 && first != 0 && last != len(order)-1 {
		t.Errorf("rows with no project are in the middle of the list: %q", order)
	}
}

// ── Criterion 4: a narrow terminal ──────────────────────────────────────────

// PROPOSED order, not fixed by the story (see the header): Project goes with the optional columns, after
// Update, the I/O counters and Created, and before Health. It never goes before a required column, the
// drop is a threshold, and Rule 116 holds at every width.
func TestProjectDropsAfterUpdateAndBeforeHealth(t *testing.T) {
	projectColumn(t) // fails once, clearly, when there is no such column
	required := []string{"Name", "Image", "CPU", "Mem", "Ports"}
	goesFirst := []string{"Update", "Created", "Net RX", "Net TX", "Block RX", "Block TX"}
	shown := func(out, title string) bool { return strings.Contains(out, title) }

	reported := map[string]bool{}
	once := func(property, format string, args ...any) {
		if !reported[property] {
			reported[property] = true
			t.Errorf(format, args...)
		}
	}
	var everShown, everDropped bool
	previous := false
	for width := 30; width <= 260; width += 2 {
		m := activityModel(t, width, projectFixtures()...)
		if got, want := m.containerTable.RenderedWidth(), width-2; got != want {
			once("rule116", "width %d: the table spans %d, want %d (Rule 116)", width, got, want)
		}
		out := ansi.Strip(m.Render())
		project := shown(out, "Project")
		everShown, everDropped = everShown || project, everDropped || !project

		if project {
			for _, title := range required {
				if !shown(out, title) {
					once("required "+title, "width %d: Project is on screen and the required column %q is not: an optional column must go first", width, title)
				}
			}
			if !shown(out, "Health") {
				once("health", "width %d: Project is on screen and Health is not: Health is the last optional column to go", width)
			}
		}
		for _, title := range goesFirst {
			if shown(out, title) && !project {
				once("first "+title, "width %d: %s is on screen and Project is not: Project goes after %s (first width that breaks it)", width, title, title)
			}
		}
		if previous && !project {
			once("threshold", "width %d: Project was on screen at a narrower width and is not here: the drop is a threshold", width)
		}
		previous = project
	}
	if !everShown {
		t.Error("Project is on screen at no width up to 260")
	}
	if !everDropped {
		t.Error("Project is on screen at every width down to 30: it never drops")
	}
	m := activityModel(t, 40, projectFixtures()...)
	if out := ansi.Strip(m.Render()); strings.Contains(out, "Project") || strings.Contains(out, "shop") {
		t.Error("Project survived at width 40")
	}
}

// ── The help ────────────────────────────────────────────────────────────────

func TestTheHelpSaysWhatTheProjectColumnIs(t *testing.T) {
	m := listedAt(t, 160, projectFixtures()...)
	content := m.GetHelpContent()

	var columns string
	for _, s := range content.Sections {
		if s.Title == "Columns" {
			columns = s.Body
		}
	}
	if columns == "" {
		t.Fatal("the help has no Columns section")
	}
	var line string
	for _, l := range strings.Split(columns, "\n") {
		if strings.HasPrefix(l, "Project:") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("the Columns section has no \"Project:\" entry:\n%s", columns)
	}
	if !strings.Contains(line, "com.docker.compose.project") {
		t.Errorf("the Project entry = %q, want it to name the label it reads", line)
	}
	var narrow string
	for _, l := range strings.Split(columns, "\n") {
		if strings.HasPrefix(l, "On a narrow terminal") {
			narrow = l
		}
	}
	if !strings.Contains(narrow, "Project") {
		t.Errorf("the narrow-terminal sentence = %q, want it to say where Project goes", narrow)
	}

	for _, b := range content.KeyBindings {
		switch b.Key {
		case "/":
			if !strings.Contains(strings.ToLower(b.Description), "project") {
				t.Errorf("the / entry = %q, want it to say a search finds a project", b.Description)
			}
		case ".":
			if !strings.Contains(b.Description, "Project") {
				t.Errorf("the . entry = %q, want the sort cycle to list Project", b.Description)
			}
		}
	}
}

// ── The engines: one `ps`, the label in it, and a view that is never emptied ─

// projectPS is what a `ps` of the engine answers for three containers, the way `json` prints the label.
func projectPS(t *testing.T) string {
	t.Helper()
	line := func(id, name, project string) string {
		return strings.Join([]string{id, name, "img:1", "running", "Up 2 hours", "2026-08-01 10:00:00 +0200 CEST", "", jsonString(t, project)}, "\t") + "\n"
	}
	return line("aaa111", "web01", "shop") + line("bbb222", "dbase", "shop") + line("ccc333", "solo1", "")
}

// From the engine to the screen, on Docker and on Podman: the same journal as before (one invocation,
// the argv of the engine's template), and the project lands on the screen from that single answer.
func TestTheProjectColumnComesFromTheOnePS(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		argv := []string{"ps", "--all", "--format", shape.Templates.PS}
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: projectPS(t)}},
		}, shape.Binary)

		list, ok := fetchContainers("")().(ContainersListMsg)
		if !ok || list.Err != nil {
			t.Fatalf("fetchContainers returned %#v, want the list", list)
		}
		m := activityModel(t, 260, list.Containers...)

		for name, project := range map[string]string{"web01": "shop", "dbase": "shop"} {
			if row := ansi.Strip(renderedRowFor(t, m, name)); !strings.Contains(row, project) {
				t.Errorf("row %s = %q, want its project %q", name, squeeze(row), project)
			}
		}
		if row := ansi.Strip(renderedRowFor(t, m, "solo1")); strings.Contains(row, "shop") {
			t.Errorf("row solo1 = %q, it has no project", squeeze(row))
		}
		journal := fake.Invocations()
		if len(journal) != 1 || !journal[0].Matched || !slices.Equal(journal[0].Args, argv) {
			t.Errorf("journal = %+v, want exactly the one `ps` %q: no inspect, no second ps, no compose", journal, argv)
		}
	})
}

// NOT MEASURED on Podman: when the engine refuses the label placeholder, the list is asked again without
// it and the view still shows its containers, with an empty Project and no error.
func TestAnEngineThatRefusesTheLabelStillFillsTheView(t *testing.T) {
	const legacy = "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		first := []string{"ps", "--all", "--format", shape.Templates.PS}
		second := []string{"ps", "--all", "--format", legacy}
		exit := 1
		if shape.Name == engine.Podman {
			exit = 125
		}
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: first, Reply: fakecli.Reply{Exit: exit, Stderr: "Error: template: :1:92: executing \"\" at <.Label>: can't evaluate field Label in type *entities.ListContainer\n"}},
			{Tool: shape.Binary, Args: second, Reply: fakecli.Reply{
				Stdout: "aaa111\tweb01\timg:1\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t\n" +
					"bbb222\tdbase\timg:1\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t\n"}},
		}, shape.Binary)

		list, ok := fetchContainers("")().(ContainersListMsg)
		if !ok || list.Err != nil {
			t.Fatalf("fetchContainers returned %#v, want the list from the second call and no error", list)
		}
		m := activityModel(t, 260, list.Containers...)
		out := ansi.Strip(m.Render())
		for _, name := range []string{"web01", "dbase"} {
			if !strings.Contains(out, name) {
				t.Errorf("the table lost %s:\n%s", name, out)
			}
		}
		if journal := invocations(fake); !slices.EqualFunc(journal, [][]string{first, second}, slices.Equal) {
			t.Errorf("journal = %q, want the refused ps then the seven-field one", journal)
		}
	})
}

func invocations(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, call := range fake.Invocations() {
		out = append(out, call.Args)
	}
	return out
}

// ── Constraint: showing the column reads no file and no variable ────────────

// A `.env` and a compose file that name another project sit in the working directory, and the variables
// Compose reads are set: the view shows a project only from the label the engine reported. A container
// without the label has an empty cell, and nothing of those files or variables reaches any surface (OC-50's
// guard G9 holds the source side; this is the view's own check, with a bait the test makes itself).
func TestShowingTheProjectColumnReadsNoFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(canary.Entry+"\nCOMPOSE_PROJECT_NAME=baitproject\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"compose.yaml", "docker-compose.yml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("name: baitproject\nservices:\n  web:\n    image: "+canary.Value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	t.Setenv("COMPOSE_PROJECT_NAME", "baitproject")
	t.Setenv("COMPOSE_FILE", filepath.Join(dir, "compose.yaml"))

	_, c := projectColumn(t)
	if got := c.Cell(pctr("c1", "solo1", "")); got != "" {
		t.Errorf("a container without the label shows project %q: the view must not look anywhere else", got)
	}

	m := selectNamed(t, activityModel(t, 260, projectFixtures()...), "solo1")
	var surfaces canary.Surfaces
	surfaces.Add(
		canary.Text("the table", func() string { return ansi.Strip(m.Render()) }),
		canary.Text("the footer", func() string { return ansi.Strip(m.RenderFooter(160)) }),
		canary.Text("the header", func() string {
			var out []string
			for _, h := range m.GetHeaderInfo("") {
				out = append(out, h.Key+h.Value)
			}
			return strings.Join(out, " ")
		}),
	)
	surfaces.AssertAbsent(t)
	for _, surface := range []string{ansi.Strip(m.Render()), ansi.Strip(m.RenderFooter(160))} {
		if strings.Contains(surface, "baitproject") {
			t.Errorf("a surface shows the project of the bait files: %q", squeeze(surface))
		}
	}
}
