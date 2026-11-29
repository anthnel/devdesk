package containers

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-57 criterion 2: while a row of a project is selected and the list is grouped, the footer says
// `<project> — <running> of <total> running`. The line is a state derived on every frame, like
// `Containers of image …` (OC-39): no message, no timer, it follows the cursor.

// What the line says for every container of groupFixtures(), by name. `N of M`: M is the project's
// containers in the list in memory, whatever the state filters hide; N those that run. (PROPOSED:
// the story does not say whether M counts the hidden ones; the tests with a filter on say it does.)
var groupLines = map[string]string{
	"alpha1": "alpha — 1 of 1 running",
	"Cache":  "shop — 3 of 4 running",
	"dbase":  "shop — 3 of 4 running",
	"jobs1":  "shop — 3 of 4 running",
	"Web01":  "shop — 3 of 4 running",
	"Zed0":   "Zeta — 0 of 2 running",
	"Zed1":   "Zeta — 0 of 2 running",
}

func TestTheFooterOfAProjectRowSaysHowManyRun(t *testing.T) {
	m := grouped(t, groupModel(t))
	for name, want := range groupLines {
		m := selectNamed(t, m, name)
		if got := footerLine(m, 200); !strings.Contains(got, want) {
			t.Errorf("cursor on %s: footer = %q, want it to say %q", name, got, want)
		}
	}
}

// A project with one container, one with none running: the sentence is the same, with the counts.
func TestTheFooterLineOfASingleContainerAndOfAStoppedProject(t *testing.T) {
	list := []docker.Container{
		gctr("s1", "lonely", "solo", "running"),
		gctr("s2", "napper", "idle", "exited"),
		gctr("s3", "dozer", "idle", "exited"),
		gctr("s4", "waker", "idle", "exited"),
		gctr("s5", "sleepy", "idle", "dead"),
	}
	m := grouped(t, activityModel(t, 160, list...))
	for name, want := range map[string]string{"lonely": "solo — 1 of 1 running", "napper": "idle — 0 of 4 running"} {
		if got := footerLine(selectNamed(t, m, name), 200); !strings.Contains(got, want) {
			t.Errorf("cursor on %s: footer = %q, want %q", name, got, want)
		}
	}
}

// Running is the State `running` and nothing else: a paused, restarting, created or exited
// container of the project is counted in the total and not in the running.
func TestOnlyARunningContainerIsCountedAsRunning(t *testing.T) {
	list := []docker.Container{
		gctr("m1", "m-run", "mix", "running"),
		gctr("m2", "m-pause", "mix", "paused"),
		gctr("m3", "m-restart", "mix", "restarting"),
		gctr("m4", "m-create", "mix", "created"),
		gctr("m5", "m-exit", "mix", "exited"),
	}
	m := selectNamed(t, grouped(t, activityModel(t, 160, list...)), "m-pause")
	if got := footerLine(m, 200); !strings.Contains(got, "mix — 1 of 5 running") {
		t.Errorf("footer = %q, want mix — 1 of 5 running", got)
	}
}

// The line follows the cursor from one project to the next.
func TestTheFooterLineFollowsTheCursor(t *testing.T) {
	m := grouped(t, groupModel(t))
	m = feed(t, m, testutil.Key("home"))
	var seen []string
	for range len(groupedOrder) {
		c := m.getSelectedContainer()
		got := projectLine.FindString(footerLine(m, 200))
		if c.Project == "" {
			if got != "" {
				t.Errorf("cursor on %s (no project): footer says %q", c.Name, got)
			}
		} else if want := groupLines[c.Name]; !strings.Contains(footerLine(m, 200), want) {
			t.Errorf("cursor on %s: footer = %q, want %q", c.Name, footerLine(m, 200), want)
		}
		seen = append(seen, c.Name)
		m = feed(t, m, testutil.Key("down"))
	}
	if len(seen) != len(groupedOrder) {
		t.Fatalf("walked %v", seen)
	}
}

// The count is the project's, not the screen's: with the stopped containers hidden (the opening
// state, then a search) the denominator is still the four of shop, and a row hidden by the filter
// is still counted in it. PROPOSED (see groupLines).
func TestTheCountIsTheProjectsInTheListNotTheVisibleRows(t *testing.T) {
	// The view opens on the running containers: jobs1 is not on screen.
	m := grouped(t, feed(t, newTestModel(t), ContainersListMsg{Containers: groupFixtures()}))
	if got := names(m); strings.Contains(strings.Join(got, ","), "jobs1") {
		t.Fatalf("setup: jobs1 is visible: %q", got)
	}
	m = selectNamed(t, m, "dbase")
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Errorf("running only: footer = %q, want shop — 3 of 4 running (the exited container is still the project's)", got)
	}

	// A search that leaves one row of shop.
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("dbase")...)
	m = feed(t, m, testutil.Key("enter"))
	if got := names(m); len(got) != 1 {
		t.Fatalf("setup: the search left %q", got)
	}
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Errorf("one row left by a search: footer = %q, want shop — 3 of 4 running", got)
	}

	// The stopped filter alone: the selected row is the stopped one of shop.
	m = grouped(t, feed(t, newTestModel(t), ContainersListMsg{Containers: groupFixtures()}))
	m = feed(t, m, testutil.Key("s"))
	m = selectNamed(t, m, "jobs1")
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Errorf("stopped only, cursor on jobs1: footer = %q, want shop — 3 of 4 running", got)
	}
}

// It is the current list: a container that stops changes the numerator on the next list.
func TestTheLineFollowsTheList(t *testing.T) {
	m := selectNamed(t, grouped(t, groupModel(t)), "dbase")
	next := groupFixtures()
	next[3].State = "exited" // dbase
	m = feed(t, m, ContainersListMsg{Containers: next})
	m = selectNamed(t, m, "dbase")
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 2 of 4 running") {
		t.Errorf("after dbase stopped: footer = %q, want shop — 2 of 4 running", got)
	}
}

// No project, no line (PROPOSED: nothing, not "No project").
func TestAContainerWithoutAProjectHasNoProjectLine(t *testing.T) {
	m := selectNamed(t, grouped(t, groupModel(t)), "solo1")
	got := footerLine(m, 200)
	if loc := projectLine.FindString(got); loc != "" {
		t.Errorf("footer = %q, a container with no project says %q", got, loc)
	}
	if strings.Contains(strings.ToLower(got), "no project") {
		t.Errorf("footer = %q, want nothing about a project for a container that has none", got)
	}
}

// Outside the grouping the footer does not change at all, on any row, before the first `g` and
// after a second one.
func TestTheFooterIsUnchangedOutsideTheGrouping(t *testing.T) {
	plain := groupModel(t)
	again := grouped(t, grouped(t, groupModel(t)))
	for _, name := range groupNameOrder {
		a, b := footerLine(selectNamed(t, plain, name), 200), footerLine(selectNamed(t, again, name), 200)
		if a != b {
			t.Errorf("cursor on %s: the footer is %q before g and %q after g g", name, a, b)
		}
		if loc := projectLine.FindString(a); loc != "" {
			t.Errorf("cursor on %s, not grouped: footer says %q", name, loc)
		}
	}
}

// It is a state, not a message: it needs no timer, and the expiry of a message does not take it.
func TestTheProjectLineIsDerivedNotAMessage(t *testing.T) {
	m := selectNamed(t, grouped(t, groupModel(t)), "dbase")
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Fatalf("footer = %q, want the project line", got)
	}
	m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
	if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") {
		t.Errorf("after a footer message expired the footer = %q, the line went with it", got)
	}
}

// A Warn or an Error is what the user must read now: the line does not hide it, and comes back when
// the message expires.
func TestTheProjectLineDoesNotHideAWarningOrAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(t *testing.T, m Model) Model
		want string
	}{
		"an error": {
			do: func(t *testing.T, m Model) Model {
				return feed(t, m, ContainerActionMsg{Action: "stop", ID: m.getSelectedContainer().ID, Name: "dbase", Err: errors.New("boom")})
			},
			want: "Action failed — check logs",
		},
		"a warning": {
			do:   func(t *testing.T, m Model) Model { return feed(t, m, testutil.Key(keymap.Terminal)) },
			want: reasonShellNeedsRunning,
		},
	} {
		t.Run(name, func(t *testing.T) {
			selected := "dbase"
			if name == "a warning" {
				selected = "jobs1" // exited: T is greyed and says why at level Warn
			}
			m := selectNamed(t, grouped(t, groupModel(t)), selected)
			m = tc.do(t, m)
			if got := footerLine(m, 200); !strings.Contains(got, tc.want) {
				t.Fatalf("footer = %q, want the message %q", got, tc.want)
			}
			m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
			if got := footerLine(m, 200); !strings.Contains(got, "shop — 3 of 4 running") || strings.Contains(got, tc.want) {
				t.Errorf("after the message expired the footer = %q, want the project line back and the message gone", got)
			}
		})
	}
}

// The project is the container's own text: it goes through Printable like the cell and the search
// text of the column, and draws nothing but itself.
func TestTheProjectInTheFooterIsMadePrintable(t *testing.T) {
	for _, raw := range []string{
		"shop\u202ereversed",
		"sh\x07op\x00",
		"shop x",
		"\x1b[31mred\x1b[0m",
		"\x1b]0;title\x07shop",
	} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			list := []docker.Container{gctr("x1", "webx", raw, "running"), gctr("x2", "other", "", "running")}
			m := selectNamed(t, grouped(t, activityModel(t, 160, list...)), "webx")
			screen := m.RenderFooter(200)
			for _, bad := range []string{"\u202e", "\x07", " ", "\x00", "0;title"} {
				if strings.Contains(screen, bad) {
					t.Errorf("the footer carries %q: %q", bad, screen)
				}
			}
			if want := sharedcomponents.Printable(raw) + " — 1 of 1 running"; !strings.Contains(ansi.Strip(screen), want) {
				lines := strings.Split(ansi.Strip(screen), "\n")
				t.Errorf("footer line = %q, want it to hold %q", strings.Join(strings.Fields(lines[len(lines)-1]), " "), want)
			}
		})
	}
}

// A project name as long as the label allows (256 bytes) does not push the line past the width.
func TestALongProjectNeverOutgrowsTheFooter(t *testing.T) {
	long := strings.Repeat("p", 256)
	list := []docker.Container{gctr("l1", "webl", long, "running")}
	m := selectNamed(t, grouped(t, activityModel(t, 160, list...)), "webl")
	for _, width := range []int{30, 60, 120} {
		lines := strings.Split(m.RenderFooter(width), "\n")
		if line := lines[len(lines)-1]; lipgloss.Width(line) > width {
			t.Errorf("width %d: the footer line is %d wide: %q", width, lipgloss.Width(line), ansi.Strip(line))
		}
	}
}

// What is already on the footer line is still there: the row's sentence and the progress of a busy
// row are not replaced by the project line (the line is added, as the scope line is).
func TestTheProjectLineKeepsTheSentenceOfTheRow(t *testing.T) {
	m := selectNamed(t, grouped(t, groupModel(t)), "jobs1")
	lines := strings.Split(strings.TrimSpace(footerLine(selectNamed(t, groupModel(t), "jobs1"), 200)), "\n")
	row := strings.TrimSpace(lines[len(lines)-1]) // the filter bar, if any, is above
	if row == "" {
		t.Fatal("setup: the footer line of an exited row is empty")
	}
	got := footerLine(m, 200)
	if !strings.Contains(got, "shop — 3 of 4 running") {
		t.Fatalf("footer = %q, want the project line", got)
	}
	if !strings.Contains(got, row) {
		t.Errorf("footer = %q, want the sentence of the row %q to stay", got, row)
	}
}
