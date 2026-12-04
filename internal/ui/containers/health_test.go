package containers

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-35 (DEVDESK-833): the Health column and the `u` filter of Containers.
//
// The expectations are written out from the criteria and from the decisions of the story, not
// read back from the code they check:
//
//   - the column is `Health`, optional, right after Image and before Update (so that it is the
//     last optional column to go: what a container is doing now matters more than the age of its
//     image, the argument Update's own comment already makes);
//   - its cell is the plain text `<icon> <word>` (Rule 122: no ANSI in a cell; Rule 121: the
//     circular status icons IconOK, IconWarning, IconError), `-` when the engine states no
//     healthcheck. The colour is the Style's: healthy is the nominal state and stays in the text
//     colour (the colour discipline of Rule 122), starting is the warning colour, unhealthy the
//     error colour, `-` is dim. The word carries the meaning, never the colour alone;
//   - the view reads Facts.Health, never the Status text of the engine;
//   - `u` is a fifth filter token, `unhealthy`. The tokens are cumulative with OR, and no token on
//     means running (matchContainerTokens), so `u` alone shows the unhealthy containers, `s`+`u`
//     the stopped ones plus the unhealthy ones, `r`+`u` the running ones (an unhealthy container
//     is a running one, so `u` adds nothing there and that is the honest reading of OR);
//   - the footer of the selected row keeps the sentence it has ("Running since 3 hr ago") and
//     ends it with ` — <word>` for the three healthcheck states, so that the state is still
//     said on a terminal narrow enough to drop the column. The story writes "Running 3 hr ago
//     — unhealthy"; the sentence of the view has said "Running since 3 hr ago" since DEVDESK-152
//     and is not reworded here (see the report).
//
// No test here calls t.Parallel (the engine and the fake CLI are global).

// ── Fixtures ────────────────────────────────────────────────────────────────

// hctr is a container that has been up for three hours with the given health.
func hctr(id, name, state string, h docker.Health) docker.Container {
	return ctr(id, name, state, docker.StatusFacts{Age: 3 * time.Hour, HasAge: true, Health: h})
}

// healthFixtures: one running container per health state plus one of each other state. The
// names are sorted b, d, g, i, n, p, w and none is a substring of another or of a header.
func healthFixtures() []docker.Container {
	return []docker.Container{
		hctr("c1", "web1", "running", docker.HealthHealthy),
		hctr("c2", "dbase", "running", docker.HealthUnhealthy),
		hctr("c3", "boot1", "running", docker.HealthStarting),
		hctr("c4", "plain", "running", docker.HealthNone),
		ctr("c5", "gone1", "exited", facts(1)),
		ctr("c6", "nap01", "paused", docker.StatusFacts{}),
		ctr("c7", "init1", "created", docker.StatusFacts{}),
	}
}

// listedAt is the view at a width with a list loaded and the default filter (running only).
func listedAt(t *testing.T, width int, cs ...docker.Container) Model {
	t.Helper()
	m := feed(t, New(config.Default()), tea.WindowSizeMsg{Width: width, Height: 40})
	return feed(t, m, ContainersListMsg{Containers: cs})
}

// detailLine is the last line of a footer: the sentence about the selected row, under the bar.
func detailLine(footer string) string {
	lines := strings.Split(strings.TrimRight(footer, "\n "), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// squeeze reads a rendered row as its words, which is what a failure message needs.
func squeeze(row string) string { return strings.Join(strings.Fields(ansi.Strip(row)), " ") }

func sortedNames(m Model) []string {
	out := names(m)
	slices.Sort(out)
	return out
}

func healthColumn(t *testing.T) (title string, cell func(docker.Container) string, style func(docker.Container) lipgloss.Style) {
	t.Helper()
	cols := containerColumns(nil, nil)
	if columnHealth >= len(cols) {
		t.Fatalf("columnHealth = %d is past the %d columns there are", columnHealth, len(cols))
	}
	c := cols[columnHealth]
	if c.Cell == nil || c.Style == nil {
		t.Fatalf("column %d (%q) has no Cell or no Style: Rule 122 wants the text in Cell and the colour in Style", columnHealth, c.Title)
	}
	return c.Title, c.Cell, c.Style
}

// ── Criterion 1: the column ─────────────────────────────────────────────────

func TestTheHealthColumnIsOptionalAndSitsBetweenImageAndUpdate(t *testing.T) {
	cols := containerColumns(nil, nil)
	if columnHealth >= len(cols) || cols[columnHealth].Title != "Health" {
		got := "(none)"
		if columnHealth < len(cols) {
			got = fmt.Sprintf("%q", cols[columnHealth].Title)
		}
		t.Fatalf("column %d is %s, want \"Health\"", columnHealth, got)
	}
	c := cols[columnHealth]
	if !c.Optional {
		t.Error("Health is not Optional: on a narrow terminal it would be cut or truncate a required column")
	}
	if c.DropFirst {
		t.Error("Health is DropFirst: it would go before the I/O counters and the age of the image")
	}
	if c.Less != nil {
		t.Error("Health sorts: datatable reserves two cells for the arrow of a sortable column, and the sort cycle would walk a column nobody asked for")
	}
	if c.Indicator != nil {
		t.Error("Health sets Indicator: only datatable.IndicatorColumn may (Rule 125)")
	}
	if columnHealth != columnImage+1 {
		t.Errorf("columnHealth = %d, want right after Image (%d)", columnHealth, columnImage+1)
	}
	// OC-51 (DEVDESK-866): Project sits between Health and Update.
	if got := cols[columnHealth+1].Title; got != "Project" {
		t.Errorf("the column after Health is %q, want \"Project\"", got)
	}
	if got := cols[columnHealth+2].Title; got != "Update" {
		t.Errorf("the column after Project is %q, want \"Update\"", got)
	}
}

// The text of each state, written by hand: the status icon of Rule 121 and the word.
func TestTheHealthCellIsAnIconAndAWord(t *testing.T) {
	_, cell, _ := healthColumn(t)
	for _, tc := range []struct {
		health docker.Health
		want   string
	}{
		{docker.HealthHealthy, theme.IconOK + " healthy"},
		{docker.HealthStarting, theme.IconWarning + " starting"},
		{docker.HealthUnhealthy, theme.IconError + " unhealthy"},
		{docker.HealthNone, "-"},
	} {
		c := hctr("c1", "web1", "running", tc.health)
		if got := cell(c); got != tc.want {
			t.Errorf("Health %d: cell = %q, want %q", tc.health, got, tc.want)
		}
		if got := cell(c); strings.Contains(got, "\x1b") {
			t.Errorf("Health %d: the cell carries an escape sequence (Rule 122): %q", tc.health, got)
		}
	}
}

// The three words are said without the icon and without the colour: a reader of a screen that
// shows neither still tells the three states, and the "no healthcheck" dash, apart.
func TestTheHealthWordIsTheOnlyThingThatSeparatesTheStates(t *testing.T) {
	_, cell, _ := healthColumn(t)
	seen := map[string]docker.Health{}
	for _, h := range []docker.Health{docker.HealthHealthy, docker.HealthStarting, docker.HealthUnhealthy, docker.HealthNone} {
		text := cell(hctr("c1", "web1", "running", h))
		word := text
		if i := strings.LastIndex(text, " "); i >= 0 {
			word = text[i+1:]
		}
		if previous, dup := seen[word]; dup {
			t.Errorf("Health %d and %d both read %q once the icon is gone", previous, h, word)
		}
		seen[word] = h
	}
	if len(seen) != 4 {
		t.Errorf("%d distinct texts for 4 states", len(seen))
	}
}

// No healthcheck is "-" and not an error, nothing invented: a container with a Status the
// engine worded in a way this build does not know carries HealthNone (criterion 4), and the
// view reads Facts only — the Status text is not parsed a second time.
func TestTheViewReadsTheFactsAndNotTheStatusText(t *testing.T) {
	_, cell, _ := healthColumn(t)
	c := ctr("c1", "web1", "running", docker.StatusFacts{})
	c.Status = "Up 3 hours (unhealthy)"
	if got := cell(c); got != "-" {
		t.Errorf("cell = %q for a container whose Facts state no health, want \"-\": the view must not read the engine's wording", got)
	}
	c = hctr("c1", "web1", "running", docker.HealthUnhealthy)
	c.Status = "gibberish"
	if got := cell(c); got != theme.IconError+" unhealthy" {
		t.Errorf("cell = %q, want the Facts to decide whatever Status says", got)
	}
}

// Colour discipline of Rule 122: the nominal state is not green, the dash is dim, and a state
// that deserves to be spotted has its own colour. The word is the carrier either way.
func TestTheHealthStyleColoursOnlyWhatDeservesIt(t *testing.T) {
	_, _, style := healthColumn(t)
	fg := func(h docker.Health) any {
		return style(hctr("c1", "web1", "running", h)).GetForeground()
	}
	want := map[docker.Health]any{
		docker.HealthUnhealthy: theme.StatusErrorStyle.GetForeground(),
		docker.HealthStarting:  theme.StatusWarningStyle.GetForeground(),
		docker.HealthNone:      theme.DimStyle.GetForeground(),
	}
	for h, color := range want {
		if got := fg(h); !reflect.DeepEqual(got, color) {
			t.Errorf("Health %d foreground = %v, want %v", h, got, color)
		}
	}
	healthy := fg(docker.HealthHealthy)
	for name, other := range map[string]any{
		"green (StatusOKStyle)": theme.StatusOKStyle.GetForeground(),
		"the warning colour":    theme.StatusWarningStyle.GetForeground(),
		"the error colour":      theme.StatusErrorStyle.GetForeground(),
		"the dim colour":        theme.DimStyle.GetForeground(),
	} {
		if reflect.DeepEqual(healthy, other) {
			t.Errorf("a healthy container is drawn in %s: the nominal state keeps the text colour (Rule 122, colour discipline)", name)
		}
	}
}

// What the table prints, on the rows it renders (Rule 116, 122), on a terminal wide enough for
// every column.
func TestTheTableShowsTheHealthOfEveryRow(t *testing.T) {
	m := activityModel(t, 260, healthFixtures()...)
	out := ansi.Strip(m.Render())
	if !strings.Contains(out, "Health") {
		header, _, _ := strings.Cut(strings.TrimLeft(out, "\n"), "\n")
		t.Fatalf("no Health header at width 260, the header line is %q", strings.Join(strings.Fields(header), " "))
	}
	want := map[string]string{
		"web1":  theme.IconOK + " healthy",
		"dbase": theme.IconError + " unhealthy",
		"boot1": theme.IconWarning + " starting",
		"plain": "-",
		"gone1": "-",
		"nap01": "-",
		"init1": "-",
	}
	for name, cell := range want {
		row := ansi.Strip(renderedRowFor(t, m, name))
		if !strings.Contains(row, cell) {
			t.Errorf("row %s = %q, want it to contain %q", name, squeeze(row), cell)
		}
		if cell == "-" && (strings.Contains(row, "healthy") || strings.Contains(row, "starting")) {
			t.Errorf("row %s names a health it does not have: %q", name, squeeze(row))
		}
	}
	for _, row := range tableRows(m) {
		for i, cell := range row {
			if strings.Contains(cell, "\x1b") {
				t.Errorf("row %v cell %d carries an escape sequence (Rule 122): %q", row[columnName], i, cell)
			}
		}
	}
}

// ── Criterion 5: a narrow terminal ──────────────────────────────────────────

// Health goes with the other optional columns, never before a required one, and after Update
// and the I/O counters. Rule 116 holds at every width.
func TestHealthDropsWithTheOptionalColumnsOnANarrowTerminal(t *testing.T) {
	required := []string{"Name", "Image", "CPU", "Mem", "Ports"}
	shown := func(out, title string) bool { return strings.Contains(out, title) }

	var everShown, everDropped bool
	previous := false // is Health on screen at the previous (narrower) width
	// One report per property, at the first width that breaks it: a table that has no Health
	// column yet would otherwise print one line per width.
	reported := map[string]bool{}
	once := func(property, format string, args ...any) {
		if !reported[property] {
			reported[property] = true
			t.Errorf(format, args...)
		}
	}
	for width := 30; width <= 260; width += 2 {
		m := activityModel(t, width, healthFixtures()...)
		if got, want := m.containerTable.RenderedWidth(), width-2; got != want {
			once("rule116", "width %d: the table spans %d, want %d (Rule 116)", width, got, want)
		}
		out := ansi.Strip(m.Render())
		health := shown(out, "Health")
		everShown, everDropped = everShown || health, everDropped || !health

		if health {
			for _, title := range required {
				if !shown(out, title) {
					once("required "+title, "width %d: Health is on screen and the required column %q is not: an optional column must go first", width, title)
				}
			}
		}
		if shown(out, "Update") && !health {
			once("update", "width %d: Update is on screen and Health is not: Health goes after Update (first width that breaks it)", width)
		}
		if previous && !health {
			once("threshold", "width %d: Health was on screen at a narrower width and is not here: the drop is a threshold", width)
		}
		previous = health
	}
	if !everShown {
		t.Error("Health is on screen at no width up to 260")
	}
	if !everDropped {
		t.Error("Health is on screen at every width down to 30: it never drops")
	}
	m := activityModel(t, 40, healthFixtures()...)
	if out := ansi.Strip(m.Render()); strings.Contains(out, "Health") || strings.Contains(out, "unhealthy") {
		t.Error("Health survived at width 40")
	}
}

// ── Criterion 3: the footer says it when the column is gone ─────────────────

func TestTheFooterEndsTheRunningSentenceWithTheHealth(t *testing.T) {
	young := ctr("d1", "young", "running", docker.StatusFacts{Age: 30 * time.Second, HasAge: true, Health: docker.HealthUnhealthy})
	unaged := ctr("d2", "unage", "running", docker.StatusFacts{Health: docker.HealthUnhealthy})
	cases := []struct {
		name, want string
	}{
		{"dbase", "Running since 3 hr ago — unhealthy"},
		{"web1", "Running since 3 hr ago — healthy"},
		{"boot1", "Running since 3 hr ago — starting"},
		{"young", "Running for less than a minute — unhealthy"},
		{"unage", "Running — unhealthy"},
	}
	for _, width := range []int{120, 60} {
		m := activityModel(t, width, append(healthFixtures(), young, unaged)...)
		for _, c := range cases {
			sel := selectNamed(t, m, c.name)
			got := footerText(sel, width)
			if !strings.Contains(got, c.want) {
				t.Errorf("width %d, %s: the detail line = %q, want it to contain %q", width, c.name, detailLine(got), c.want)
			}
			if i := strings.Index(got, "Running"); i >= 0 && rowGlyphs(got[:i]) {
				t.Errorf("width %d, %s: a glyph precedes the running sentence: %q", width, c.name, detailLine(got))
			}
			if h, n := sel.GetFooterHeight(), strings.Count(sel.RenderFooter(width), "\n")+1; h != n {
				t.Errorf("width %d, %s: GetFooterHeight() = %d, RenderFooter emits %d lines", width, c.name, h, n)
			}
		}
	}
}

// A row with no healthcheck keeps the sentence it always had, and a row that is not running
// never says a health (Podman keeps the suffix of a stopped container in its Status, and the
// parser drops it: the footer does not bring it back).
func TestTheFooterOfARowWithoutAHealthcheckIsUnchanged(t *testing.T) {
	m := activityModel(t, 120, healthFixtures()...)
	for _, name := range []string{"plain", "gone1", "nap01", "init1"} {
		got := footerText(selectNamed(t, m, name), 120)
		for _, word := range []string{"healthy", "starting", "unhealthy"} {
			if strings.Contains(got, word) {
				t.Errorf("%s: the detail line = %q, it says %q for a container with no healthcheck", name, detailLine(got), word)
			}
		}
	}
	if got := footerText(selectNamed(t, m, "plain"), 120); !strings.Contains(got, "Running since 3 hr ago") {
		t.Errorf("plain: the detail line = %q, want the existing running sentence", detailLine(got))
	}
}

// ── Criterion 2: the `u` filter ─────────────────────────────────────────────

func TestUFiltersTheUnhealthyContainers(t *testing.T) {
	m := listedAt(t, 160, healthFixtures()...)
	if got := sortedNames(m); !slices.Equal(got, []string{"boot1", "dbase", "plain", "web1"}) {
		t.Fatalf("the opening state shows %v, want the four running containers", got)
	}

	m = feed(t, m, testutil.Key("u"))

	if !m.containerTable.IsTokenActive("unhealthy") {
		t.Error("u did not turn the unhealthy token on")
	}
	if got := sortedNames(m); !slices.Equal(got, []string{"dbase"}) {
		t.Errorf("u shows %v, want only the unhealthy container", got)
	}
	if !m.containerTable.FilterBar().IsVisible() {
		t.Error("the bar stayed hidden with u on: nothing says the list is restricted (Rule 136)")
	}
	if got := m.GetHeaderInfo("")[0].Value; got != "1" {
		t.Errorf("the header counts %q containers, want 1", got)
	}
}

func TestUCumulatesWithTheStateFiltersByOR(t *testing.T) {
	for _, tc := range []struct {
		keys []string
		want []string
	}{
		{[]string{"u"}, []string{"dbase"}},
		{[]string{"u", "s"}, []string{"dbase", "gone1"}},
		{[]string{"s", "u"}, []string{"dbase", "gone1"}},
		{[]string{"u", "p"}, []string{"dbase", "nap01"}},
		{[]string{"u", "t"}, []string{"dbase", "init1"}},
		// An unhealthy container is a running one: u adds nothing to r, and nothing is lost.
		{[]string{"r", "u"}, []string{"boot1", "dbase", "plain", "web1"}},
		{[]string{"u", "p", "s", "t"}, []string{"dbase", "gone1", "init1", "nap01"}},
		{[]string{"r", "p", "s", "t", "u"}, []string{"boot1", "dbase", "gone1", "init1", "nap01", "plain", "web1"}},
		// Off again: the empty selection is the running default.
		{[]string{"u", "u"}, []string{"boot1", "dbase", "plain", "web1"}},
		{[]string{"u", "s", "u"}, []string{"gone1"}},
	} {
		m := listedAt(t, 160, healthFixtures()...)
		for _, k := range tc.keys {
			m = feed(t, m, testutil.Key(k))
		}
		if got := sortedNames(m); !slices.Equal(got, tc.want) {
			t.Errorf("keys %v show %v, want %v", tc.keys, got, tc.want)
		}
	}
}

// z lands where the view opens: running only, no bar, u off.
func TestZTurnsTheUnhealthyFilterOff(t *testing.T) {
	opened := listedAt(t, 160, healthFixtures()...)
	m := feed(t, opened, testutil.Key("u"), testutil.Key("s"), testutil.Key("z"))

	if m.containerTable.IsTokenActive("unhealthy") {
		t.Error("the unhealthy token survived z")
	}
	if m.containerTable.FilterBar().IsVisible() {
		t.Error("the bar survived z, so the reset is not where the view opens")
	}
	if got, want := sortedNames(m), sortedNames(opened); !slices.Equal(got, want) {
		t.Errorf("z shows %v, want the opening state %v", got, want)
	}
}

// The bar names what is shown (Rule 136): the five tokens, in the order the bar has always had,
// the new one last.
func TestTheBarNamesTheUnhealthyToken(t *testing.T) {
	// The bar names the tokens that are on, so all five are turned on to read them in order.
	m := feed(t, listedAt(t, 160, healthFixtures()...),
		testutil.Key("r"), testutil.Key("p"), testutil.Key("s"), testutil.Key("t"), testutil.Key("u"))
	lines := strings.Split(ansi.Strip(m.RenderFooter(160)), "\n")
	if len(lines) < 3 {
		t.Fatalf("the footer has %d lines, want the bar then the blank and the detail line: %q", len(lines), lines)
	}
	bar := strings.Join(lines[:len(lines)-2], "\n")
	last := -1
	for _, label := range []string{"running", "paused", "stopped", "transient", "unhealthy"} {
		i := strings.Index(bar, label)
		if i < 0 {
			t.Fatalf("the bar does not name %q: %q", label, bar)
		}
		if i < last {
			t.Errorf("the bar names %q out of order: %q", label, bar)
		}
		last = i
	}
	if h, n := m.GetFooterHeight(), strings.Count(m.RenderFooter(160), "\n")+1; h != n {
		t.Errorf("GetFooterHeight() = %d, RenderFooter emits %d lines", h, n)
	}
}

// With `u` alone the bar names `unhealthy` and only it: the component shows the tokens that are on.
func TestTheBarNamesOnlyUnhealthyAfterUAlone(t *testing.T) {
	m := feed(t, listedAt(t, 160, healthFixtures()...), testutil.Key("u"))
	bar := ansi.Strip(m.RenderFooter(160))
	if !strings.Contains(bar, "unhealthy") {
		t.Errorf("the bar does not name unhealthy after u: %q", bar)
	}
	for _, label := range []string{"running", "paused", "stopped", "transient"} {
		if strings.Contains(bar, label) {
			t.Errorf("the bar names %q after u alone, a token that is off: %q", label, bar)
		}
	}
}

// The search narrows whatever the state filters left, `u` included.
func TestUNarrowsUnderTheSearchToo(t *testing.T) {
	m := feed(t, listedAt(t, 160, healthFixtures()...), testutil.Key("/"))
	m = feed(t, m, testutil.Type("dbas")...)
	m = feed(t, m, testutil.Key("enter"))
	if got := sortedNames(m); !slices.Equal(got, []string{"dbase"}) {
		t.Fatalf("the search shows %v, want dbase", got)
	}
	m = feed(t, m, testutil.Key("u"))
	if got := sortedNames(m); !slices.Equal(got, []string{"dbase"}) {
		t.Errorf("search + u shows %v, want dbase", got)
	}

	m = feed(t, listedAt(t, 160, healthFixtures()...), testutil.Key("/"))
	m = feed(t, m, testutil.Type("web1")...)
	m = feed(t, m, testutil.Key("enter"), testutil.Key("u"))
	if got := names(m); len(got) != 0 {
		t.Errorf("search web1 + u shows %v, want nothing (web1 is healthy), and the table stays a table (Rule 139)", got)
	}
	if !strings.Contains(ansi.Strip(m.Render()), "Name") {
		t.Error("the table lost its header when the filters matched nothing (Rule 139)")
	}
}

// The filter is local: the list already holds every container, nothing is refetched.
func TestUIssuesNoCommandAndWorksOnAnEmptyList(t *testing.T) {
	m := listedAt(t, 160, healthFixtures()...)
	if _, cmd := step(t, m, testutil.Key("u")); cmd != nil {
		t.Error("toggling u issued a command — the list already holds every container")
	}

	empty := listedAt(t, 160)
	empty = feed(t, empty, testutil.Key("u"))
	if got := names(empty); len(got) != 0 {
		t.Errorf("an empty list shows %v under u", got)
	}
	if empty.getSelectedContainer() != nil {
		t.Error("a row is selected in an empty list")
	}
}

// A Status text the view reads nowhere cannot make a container unhealthy: only the Facts do.
func TestUReadsTheFactsAndNotTheStatusText(t *testing.T) {
	liar := ctr("e1", "liar", "running", docker.StatusFacts{})
	liar.Status = "Up 3 hours (unhealthy)"
	m := feed(t, listedAt(t, 160, liar, hctr("e2", "sick", "running", docker.HealthUnhealthy)), testutil.Key("u"))
	if got := sortedNames(m); !slices.Equal(got, []string{"sick"}) {
		t.Errorf("u shows %v, want only the container whose Facts say unhealthy", got)
	}
}

// ── Shortcuts (Rule 130) and help (Rule 114) ────────────────────────────────

func TestTheHeaderOffersUNextToTheStateFilters(t *testing.T) {
	for name, m := range map[string]Model{
		"an empty list": newTestModel(t),
		"a row":         loadedModel(t),
		"a healthy row": selectNamed(t, activityModel(t, 120, healthFixtures()...), "web1"),
		"a sick row":    selectNamed(t, activityModel(t, 120, healthFixtures()...), "dbase"),
	} {
		shortcuts := m.GetShortcuts()
		keys := testutil.ShortcutKeys(shortcuts)
		i := slices.Index(keys, "r")
		want := []string{"r", "p", "s", "t", "u", "z"}
		if i < 0 || i+len(want) > len(keys) || !slices.Equal(keys[i:i+len(want)], want) {
			t.Errorf("%s: the filter keys of the header are %v, want %v in a row", name, keys, want)
			continue
		}
		if !testutil.ShortcutEnabled(shortcuts, "u") {
			t.Errorf("%s: u is greyed: a filter has something to act on whatever the row is (Rule 130)", name)
		}
		for _, s := range shortcuts {
			if s.Key == "u" && s.Description != "Toggle unhealthy" {
				t.Errorf("%s: the description of u is %q, want \"Toggle unhealthy\"", name, s.Description)
			}
		}
	}
}

func TestTheHelpDocumentsTheHealthColumnAndTheUnhealthyFilter(t *testing.T) {
	content := loadedModel(t).GetHelpContent()

	var key string
	for _, kb := range content.KeyBindings {
		if kb.Key == "u" {
			key = kb.Description
		}
	}
	if key == "" {
		t.Fatal("the key bindings of the help do not list u")
	}
	for _, word := range []string{"unhealthy", "cumulative"} {
		if !strings.Contains(key, word) {
			t.Errorf("the help of u is %q, want it to say %q", key, word)
		}
	}

	var columns, filter string
	for _, s := range content.Sections {
		switch s.Title {
		case "Columns":
			columns = s.Body
		case "Filter":
			filter = s.Body
		}
	}
	if !strings.Contains(columns, "\nHealth: ") {
		t.Error("the Columns section has no line that starts with \"Health: \"")
	}
	for _, word := range []string{"healthy", "starting", "unhealthy", "healthcheck"} {
		if !strings.Contains(columns, word) {
			t.Errorf("the Columns section does not say %q", word)
		}
	}
	if !strings.Contains(filter, "'u'") {
		t.Error("the Filter section does not name 'u' beside 'r', 'p', 's' and 't'")
	}
}

// ── Criterion 6: no engine call is added ────────────────────────────────────

// The list is the one `ps` it always was, on each of the four recorded configurations (docker
// and podman, N and N-1): same journal as before (one invocation, the argv of the fixture), and
// the health lands on the screen from that single answer.
func TestTheHealthColumnComesFromTheOneRecordedPS(t *testing.T) {
	all, err := enginefixture.Load("containers")
	if err != nil {
		t.Fatalf("loading the recorded fixtures: %v", err)
	}
	for _, c := range []struct {
		tool    enginefixture.Tool
		version string
		mode    enginefixture.Mode
	}{
		{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
		{enginefixture.Docker, "28.5.2", enginefixture.Rootful},
		{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
		{enginefixture.Podman, "5.8.11", enginefixture.Rootless},
	} {
		t.Run(string(c.tool)+" "+c.version, func(t *testing.T) {
			var ps []enginefixture.Fixture
			for _, f := range enginefixture.ForConfig(all, c.tool, c.version, c.mode) {
				if f.Scenario == "ps-health" {
					ps = append(ps, f)
				}
			}
			if len(ps) != 1 {
				t.Fatalf("%d ps-health fixtures, want exactly one", len(ps))
			}
			// Recorded before OC-51 (DEVDESK-866) with the seven-field template: replayed under the
			// current one, once the recorded template plus the Compose project field is proven to
			// be it. The recorded output has seven fields and reads with no project. The contract
			// `ps-health` fails in verify mode on the VMs until it is recorded again (DEVDESK-969).
			templates := engine.ShapeFor(string(c.tool)).Templates
			without, ok := templates.PSWithoutProject()
			if !ok || !slices.Equal(ps[0].Exchange.Argv, []string{"ps", "--all", "--format", without}) {
				t.Fatalf("recorded argv %q is not the current template %q without its project field: record the fixture again (DEVDESK-969)",
					ps[0].Exchange.Argv, templates.PS)
			}
			ps[0].Exchange.Argv = []string{"ps", "--all", "--format", templates.PS}
			useEngine(t, string(c.tool))
			fake := fakecli.Install(t, fakecli.Fixtures(t, ps...), string(c.tool))

			msg := fetchContainers("")()
			list, ok := msg.(ContainersListMsg)
			if !ok || list.Err != nil {
				t.Fatalf("fetchContainers returned %#v, want the recorded list", msg)
			}

			inv := fake.Invocations()
			wantArgv := []string{"ps", "--all", "--format", engine.ShapeFor(string(c.tool)).Templates.PS}
			if len(inv) != 1 || !inv[0].Matched || !slices.Equal(inv[0].Args, wantArgv) {
				t.Fatalf("journal = %+v, want exactly the one `ps` of the fixture, no inspect and no second call", inv)
			}

			m := activityModel(t, 260, list.Containers...)
			if row := ansi.Strip(renderedRowFor(t, m, "ddc-fixture-run-h1")); !strings.Contains(row, theme.IconOK+" healthy") {
				t.Errorf("the health container reads %q, want %q in its row", squeeze(row), theme.IconOK+" healthy")
			}
			if row := ansi.Strip(renderedRowFor(t, m, "ddc-sentinel-fixture-run")); strings.Contains(row, "healthy") {
				t.Errorf("the sentinel has no healthcheck and its row says so: %q", squeeze(row))
			}
			if got := len(fake.Invocations()); got != 1 {
				t.Errorf("%d engine calls after rendering, want still 1", got)
			}
		})
	}
}

// ── Criterion 4: an unexpected wording is a dash, with no error ─────────────

// What the engine writes outside the three words never reaches the screen, whatever it holds
// (canary, Rule 129): the column says "-", the footer says the state sentence it always had.
func TestAnUnexpectedStatusWordingShowsADashAndNothingOfTheEngine(t *testing.T) {
	hostile := []string{
		"Up 3 hours (" + canary.Entry + ")",
		"Up 3 hours (healthy) " + canary.Entry,
		"Up 3 hours (health: " + canary.Value + ")",
		"\x1b[31mUp 3 hours (unhealthy) " + canary.Entry + "\x1b[0m",
		"Up 3 hours (" + canary.Value + ") (Paused)",
	}
	for _, status := range hostile {
		c := ctr("f1", "odd01", "running", docker.ParseStatus(status))
		c.Status = status

		m := selectNamed(t, activityModel(t, 260, c), "odd01")
		if row := ansi.Strip(renderedRowFor(t, m, "odd01")); !strings.Contains(row, " - ") {
			t.Errorf("status %q: the row = %q, want the dash in the Health column", status, squeeze(row))
		}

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
		// The proof that the test can see the value where it is: the container as the engine
		// reported it carries it.
		if strings.Contains(strings.ToLower(status), canary.Value) {
			canary.AssertPresent(t, canary.Static("the engine's status", c.Status))
		}
	}
}
