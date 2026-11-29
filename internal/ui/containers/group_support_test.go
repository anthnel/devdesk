package containers

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-57 (DEVDESK-872): `g` groups the containers of Containers by Compose project.
//
// What these tests fix, from the criteria and the constraints of the story:
//
//   - `g` is a SORT and a footer line, no group header row: the containers of a project are
//     adjacent, ordered by project then by name, both case-insensitively (like Name and Project
//     under `.`), stable on a tie; the containers with no project come together, LAST (outside
//     the grouping, `.` on Project keeps putting them first, which does not change);
//   - a second `g` gives back the order that was there BEFORE the first one, exactly: the sort
//     column and its direction (`SortState`), including "no explicit sort";
//   - the footer says `shop — 3 of 4 running` while a row of a project is selected: a state
//     derived on every frame (`status()`, no timer, no message), following the cursor, never
//     hiding a Warn or an Error message, the project drawn through Printable, nothing for a
//     container with no project, and NO change to the footer outside the grouping;
//   - `g` calls no engine (Docker and Podman), returns no command, and an empty table stays a
//     table (Rule 139);
//   - `g` is announced in the header (always lit, Rule 130, the same set of keys in every
//     state), cited in the help (Rule 114) and declared in keymap.localToggles (keymap package).
//
// Points the story leaves open are written down as PROPOSED in the test that holds them, so that
// the answer is one edit:
//
//   - `.` while grouped ends the grouping and applies the sort step it asks for;
//   - `z` resets the state tokens and the search, not the grouping;
//   - `N of M running`: M is the project's containers in the list in memory, whatever the
//     filters hide, N those whose State is "running".
//
// No test here calls t.Parallel (the engine and the fake CLI are global).

// gctr is a container of the given Compose project ("" for none) in the given state.
func gctr(id, name, project, state string) docker.Container {
	c := ctr(id, name, state, docker.StatusFacts{})
	c.Project = project
	return c
}

// groupFixtures is a list chosen so that no plausible wrong order looks right:
//
//   - the source order is scrambled;
//   - the projects are `alpha`, `shop` and `Zeta` (a capital): case-insensitive order is
//     alpha, shop, Zeta, plain byte order is Zeta, alpha, shop;
//   - the names `Cache` and `Web01` carry a capital: by name, case-insensitive, it is Cache,
//     dbase, jobs1, Web01 (byte order would put both capitals before the rest);
//   - `shop` has four containers, three of them running (`jobs1` exited), `Zeta` two, both
//     exited, `alpha` one running, and two containers have no project, one of each state;
//   - no name is a substring of another name, of a project or of a header.
func groupFixtures() []docker.Container {
	return []docker.Container{
		gctr("g1", "Web01", "shop", "running"),
		gctr("g2", "solo2", "", "exited"),
		gctr("g3", "Zed1", "Zeta", "exited"),
		gctr("g4", "dbase", "shop", "running"),
		gctr("g5", "alpha1", "alpha", "running"),
		gctr("g6", "solo1", "", "running"),
		gctr("g7", "Cache", "shop", "running"),
		gctr("g8", "jobs1", "shop", "exited"),
		gctr("g9", "Zed0", "Zeta", "exited"),
	}
}

// The two orders of groupFixtures() under the default sort (Name, ascending) and once grouped.
var (
	groupNameOrder = []string{"alpha1", "Cache", "dbase", "jobs1", "solo1", "solo2", "Web01", "Zed0", "Zed1"}
	groupedOrder   = []string{"alpha1", "Cache", "dbase", "jobs1", "Web01", "Zed0", "Zed1", "solo1", "solo2"}
)

// groupModel is the fixtures, every state on (all nine rows visible), at width 160.
func groupModel(t *testing.T) Model {
	t.Helper()
	return activityModel(t, 160, groupFixtures()...)
}

// pressG presses `g` and returns the model and the command the key issued.
func pressG(t *testing.T, m Model) (Model, bool) {
	t.Helper()
	next, cmd := step(t, m, testutil.Key("g"))
	return next, cmd != nil
}

// grouped presses `g` once, and fails when it issued a command: `g` is local.
func grouped(t *testing.T, m Model) Model {
	t.Helper()
	next, issued := pressG(t, m)
	if issued {
		t.Error("g issued a command: grouping is local, the list already holds every container")
	}
	return next
}

// projectsOf reads the Project of the visible rows, in order.
func projectsOf(m Model) []string {
	var out []string
	for _, c := range m.containerTable.Visible() {
		out = append(out, c.Project)
	}
	return out
}

// assertEachProjectIsOneRun fails when a project shows in two separate runs of rows.
func assertEachProjectIsOneRun(t *testing.T, m Model) {
	t.Helper()
	seen := map[string]bool{}
	previous := "\x00start"
	for i, p := range projectsOf(m) {
		if p != previous && seen[p] {
			t.Errorf("project %q reappears at row %d: the rows of a project are not adjacent: %q", p, i, projectsOf(m))
			return
		}
		seen[p], previous = true, p
	}
}

// projectLine matches the footer sentence of a selected project row.
var projectLine = regexp.MustCompile(`\d+ of \d+ running`)

// selectedIndexOK checks the cursor resolves against the order on screen: pressing `down` from
// the top selects exactly the rows `names` lists, in that order.
func assertCursorWalksTheOrder(t *testing.T, m Model) {
	t.Helper()
	want := names(m)
	m = feed(t, m, testutil.Key("home"))
	for i, name := range want {
		c := m.getSelectedContainer()
		if c == nil || c.Name != name {
			got := "<none>"
			if c != nil {
				got = c.Name
			}
			t.Fatalf("row %d: the cursor selects %s, the screen shows %s (order %q)", i, got, name, want)
		}
		m = feed(t, m, testutil.Key("down"))
	}
}

func equalNames(got, want []string) bool { return slices.Equal(got, want) }

// footerLine is the line of the footer that says what the selected row is and what the view
// derives (the filter bar, when one is on, is above it): trimmed, and with its runs of blanks
// squeezed, so a failure prints one readable line.
func footerLine(m Model, width int) string {
	lines := strings.Split(footerText(m, width), "\n")
	return strings.Join(strings.Fields(lines[len(lines)-1]), " ")
}
