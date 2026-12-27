package clusters

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), the choice `K` opens: its buttons depend on the state of the cluster and on how many
// nodes the backend can stop and start; Cancel is the last button and has the focus. The state and the effect
// are said in words, and everything fits an 80x24 terminal.

// powerChoiceCase is one cluster the choice is opened on, with what it must offer and say.
type powerChoiceCase struct {
	name    string
	max     int // PowerMaxNodes of the backend
	row     ClusterRow
	title   string
	buttons []string // without Cancel
	lines   []string // the message, in priority order
}

func powerChoiceCases() []powerChoiceCase {
	return []powerChoiceCase{
		{"running, one node", 1, soloRow("dev", true), "Cluster 'dev' — running",
			[]string{btnStop, btnDelete}, []string{wantStopEffect, wantStopFrees}},
		{"stopped, one node", 1, soloRow("dev", false), "Cluster 'dev' — stopped",
			[]string{btnStart, btnDelete}, []string{wantStartEffect, wantStartPods}},
		{"running, beyond the limit", 2, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), "Cluster 'dev' — running",
			[]string{btnDelete}, []string{wantTooManyNodes}},
		{"stopped, beyond the limit", 2, rowOf(clusterOf("dev", 0, 3), cluster.OriginDevDesk), "Cluster 'dev' — stopped",
			[]string{btnDelete}, []string{wantTooManyNodes}},
		{"partial, beyond the limit", 2, rowOf(clusterOf("dev", 2, 1), cluster.OriginDevDesk), "Cluster 'dev' — partial, 2 of 3 nodes running",
			[]string{btnDelete}, []string{wantTooManyNodes}},
		// OC-95 (DEVDESK-998): one control plane and three workers, then the shapes that stay refused.
		{"running, three workers", 4, rowOf(clusterOf("dev", 4, 0), cluster.OriginDevDesk), "Cluster 'dev' — running",
			[]string{btnStop, btnDelete}, []string{wantStopEffect, wantStopFrees}},
		{"stopped, three workers", 4, rowOf(clusterOf("dev", 0, 4), cluster.OriginDevDesk), "Cluster 'dev' — stopped",
			[]string{btnStart, btnDelete}, []string{wantStartEffectSeveral, wantStartPodsOfSeveral}},
		{"partial, 2 of 4", 4, rowOf(clusterOf("dev", 2, 2), cluster.OriginDevDesk), "Cluster 'dev' — partial, 2 of 4 nodes running",
			[]string{btnStart, btnStop, btnDelete}, nil},
		{"several control planes, four containers", 4, haRow("dev", 3), "Cluster 'dev' — running",
			[]string{btnDelete}, []string{wantSeveralPlanes}},
		{"a role stop and start do not handle", 4, shapedRow("dev", cluster.RoleControlPlane, cluster.RoleLoadBalancer), "Cluster 'dev' — running",
			[]string{btnDelete}, []string{wantOtherRoles}},
		{"four workers", 4, rowOf(clusterOf("dev", 5, 0), cluster.OriginDevDesk), "Cluster 'dev' — running",
			[]string{btnDelete}, []string{"Stop and start handle up to 4 nodes; this cluster has 5."}},
		{"beyond a limit of one node", 1, rowOf(clusterOf("dev", 2, 0), cluster.OriginDevDesk), "Cluster 'dev' — running",
			[]string{btnDelete}, []string{"Stop and start handle up to 1 node; this cluster has 2."}},
		{"a paused node", 1, pausedRow("dev", 0, 0), "Cluster 'dev' — stopped",
			[]string{btnDelete}, []string{wantPausedNode}},
		// The limit of the backend is read from its capabilities, never a 1 written in the view.
		{"partial with the limit lifted", 5, rowOf(clusterOf("dev", 2, 1), cluster.OriginDevDesk), "Cluster 'dev' — partial, 2 of 3 nodes running",
			[]string{btnStart, btnStop, btnDelete}, nil},
		{"running, three nodes, the limit lifted", 5, rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), "Cluster 'dev' — running",
			[]string{btnStop, btnDelete}, nil},
		{"stopped, three nodes, the limit lifted", 5, rowOf(clusterOf("dev", 0, 3), cluster.OriginDevDesk), "Cluster 'dev' — stopped",
			[]string{btnStart, btnDelete}, nil},
		{"a paused node, the limit lifted", 5, pausedRow("dev", 1, 0), "Cluster 'dev' — partial, 1 of 2 nodes running",
			[]string{btnDelete}, []string{wantPausedNode}},
	}
}

// criterion 1: K offers the actions of the state of the cluster, Delete cluster beside them, Cancel last.
func TestKOffersTheActionsOfTheStateOfTheCluster(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := gestureBase(t, tc.max, tc.row)
			m = kOpens(t, m, "dev")

			if got := actionsOf(t, m); !slices.Equal(got, tc.buttons) {
				t.Errorf("the buttons are %q, want %q then Cancel", got, tc.buttons)
			}
			text := joined(m.Render())
			if !strings.Contains(text, tc.title) {
				t.Errorf("the title does not say %q:\n%s", tc.title, stripped(m.Render()))
			}
			lines := choiceLines(m.Render())
			for _, want := range tc.lines {
				if !slicesAny(lines, func(l string) bool { return l == want }) {
					t.Errorf("the choice has no line %q whole:\n%s", want, strings.Join(lines, "\n"))
				}
			}
			// What the choice asks nothing of the backend, and starts nothing.
			nothingRan(t, fake, "opening the choice")
			if calls := fake.Calls(); len(calls) != 0 {
				t.Errorf("opening the choice reached the backend: %v", calls)
			}
		})
	}
}

// The wide message is never offered where the stop is: no line about several nodes for a cluster that can be stopped,
// and no line about a stop for one that cannot.
func TestTheChoiceSaysOnlyWhatIsTrueOfTheCluster(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := gestureBase(t, tc.max, tc.row)
			m = kOpens(t, m, "dev")
			text := joined(m.Render())
			canAct := slices.Contains(tc.buttons, btnStop) || slices.Contains(tc.buttons, btnStart)
			if canAct && (strings.Contains(text, "Stop and start") || strings.Contains(text, "do not handle") || strings.Contains(text, "paused node")) {
				t.Errorf("a cluster that can be stopped or started is told it cannot:\n%s", stripped(m.Render()))
			}
			// A stop is never offered next to the sentence that says it is not.
			if !canAct && (strings.Contains(text, "Stop keeps") || strings.Contains(text, "Start brings")) {
				t.Errorf("a cluster with only Delete is told what a stop or a start does:\n%s", stripped(m.Render()))
			}
		})
	}
}

// The line that would tell the user to start the nodes of a cluster of several nodes from :containers rests on
// a measure nobody made: it is not said.
func TestTheChoiceDoesNotPromiseWhatWasNotMeasured(t *testing.T) {
	m, _ := gestureBase(t, 1, rowOf(clusterOf("dev", 2, 1), cluster.OriginDevDesk))
	m = kOpens(t, m, "dev")
	text := joined(m.Render())
	for _, forbidden := range []string{"Start its stopped nodes", "from :containers, or delete"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("the choice of a partial cluster says %q, which was never measured:\n%s", forbidden, stripped(m.Render()))
		}
	}
}

// The origin of a cluster DevDesk did not create, or of which nothing is known, is said second, after the effect.
func TestTheChoiceNamesAClusterNotCreatedByDevDesk(t *testing.T) {
	for _, tc := range []struct {
		origin cluster.Origin
		want   string
	}{
		{cluster.OriginOther, wantOriginOther},
		{cluster.OriginUnknown, wantOriginNone},
	} {
		for _, running := range []bool{true, false} {
			t.Run(tc.origin.String()+" "+strconv.FormatBool(running), func(t *testing.T) {
				m, _ := gestureBase(t, 1, withOrigin(soloRow("dev", running), tc.origin))
				m = kOpens(t, m, "dev")
				lines := choiceLines(m.Render())
				i := slices.IndexFunc(lines, func(l string) bool { return l == tc.want })
				if i < 0 {
					t.Fatalf("the choice does not say %q:\n%s", tc.want, strings.Join(lines, "\n"))
				}
				if first := slices.IndexFunc(lines, func(l string) bool { return l == wantStopEffect || l == wantStartEffect }); first < 0 || first >= i {
					t.Errorf("the origin is said before the effect (lines %d and %d):\n%s", i, first, strings.Join(lines, "\n"))
				}
			})
		}
	}
	// A cluster DevDesk made says nothing of its origin.
	m, _ := gestureBase(t, 1, soloRow("dev", true))
	m = kOpens(t, m, "dev")
	if text := joined(m.Render()); strings.Contains(text, "not created by DevDesk") || strings.Contains(text, "cannot tell who created") {
		t.Errorf("a cluster of DevDesk is told it is not:\n%s", stripped(m.Render()))
	}
}

// Rule 104: Cancel is the default button, the last one, and nothing is answered by the first key that follows.
func TestCancelIsTheDefaultButtonAndEnterOnItDoesNothing(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := gestureBase(t, tc.max, tc.row)
			m = kOpens(t, m, "dev")
			if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Cancel" {
				t.Errorf("enter says %q as the choice opens, want Cancel: the safe button has the focus", enter.Description)
			}
			m, seen := answerChoice(t, m, "enter")
			if _, ok := registrationIn(seen); ok {
				t.Error("enter on the first screen of the choice registered a run")
			}
			if powerChoiceOpen(m, "dev") || m.deleteModal != nil {
				t.Error("enter on Cancel left a modal open")
			}
			nothingRan(t, fake, "Cancel")
		})
	}
}

// Rule 135: no letter answers a modal.
func TestNoLetterAnswersTheChoice(t *testing.T) {
	m, fake := gestureBase(t, 1, soloRow("dev", true))
	m = kOpens(t, m, "dev")
	for _, key := range []string{"s", "S", "y", "n", "d", "D", "x", "space"} {
		next, cmd := press(t, m, key)
		if _, ok := registrationIn(quickMsgs(cmd)); ok {
			t.Errorf("%q registered a run", key)
		}
		if !powerChoiceOpen(next, "dev") {
			t.Errorf("%q closed or changed the choice", key)
		}
	}
	nothingRan(t, fake, "a letter")
}

// esc cancels from every button.
func TestEscClosesTheChoiceAndStartsNothing(t *testing.T) {
	for _, moves := range [][]string{nil, {"left"}, {"left", "left"}} {
		m, fake := gestureBase(t, 1, soloRow("dev", true))
		m = kOpens(t, m, "dev")
		m = feed(t, m, testutil.Keys(moves...)...)
		m, seen := answerChoice(t, m, "esc")
		if powerChoiceOpen(m, "dev") {
			t.Errorf("esc after %v left the choice open", moves)
		}
		if _, ok := registrationIn(seen); ok {
			t.Errorf("esc after %v registered a run", moves)
		}
		nothingRan(t, fake, "esc")
	}
}

// The choice is a mode (Rule 130): it holds the keyboard and the header lists its own three keys, with enter
// saying what it does at the place the focus is.
func TestTheHeaderOfTheChoiceFollowsTheFocus(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := gestureBase(t, tc.max, tc.row)
			m = kOpens(t, m, "dev")
			if !m.InEditMode() {
				t.Error("InEditMode() is false while the choice is open: a letter would reach the router")
			}
			if got, want := testutil.ShortcutKeys(m.GetShortcuts()), []string{"enter", "esc", "←→"}; !sameSet(got, want) {
				t.Errorf("the header lists %v, want %v", got, want)
			}
			buttons := buttonsOf(t, m)
			for i := len(buttons) - 1; i >= 0; i-- {
				want := map[string]string{btnStop: btnStop, btnStart: btnStart, btnDelete: "Continue", "Cancel": "Cancel"}[buttons[i]]
				enter, ok := shortcutByKey(m, "enter")
				if !ok || enter.Description != want || enter.Disabled {
					t.Errorf("with the focus on %q enter says %q (greyed %v), want %q", buttons[i], enter.Description, enter.Disabled, want)
				}
				m, _ = press(t, m, "left")
			}
		})
	}
}

// ← at the first button and → on Cancel go nowhere: Cancel stays the end of the run.
func TestTheFocusOfTheChoiceDoesNotWrap(t *testing.T) {
	m, _ := gestureBase(t, 1, soloRow("dev", true))
	m = kOpens(t, m, "dev")
	m, _ = press(t, m, "right")
	if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Cancel" {
		t.Errorf("→ on Cancel moved the focus: enter says %q", enter.Description)
	}
	for range 5 {
		m, _ = press(t, m, "left")
	}
	if enter, _ := shortcutByKey(m, "enter"); enter.Description != btnStop {
		t.Errorf("← past the first button moved the focus: enter says %q, want %q", enter.Description, btnStop)
	}
}

// Rule 124: the footer is two lines while the choice is open, no breadcrumb and no filter bar.
func TestTheFooterIsTwoLinesWhileThePowerChoiceIsOpen(t *testing.T) {
	m, _ := gestureBase(t, 1, soloRow("dev", true))
	m = kOpens(t, m, "dev")
	if got := m.GetFooterHeight(); got != 2 {
		t.Errorf("GetFooterHeight() = %d, want 2", got)
	}
	if got := strings.Count(m.RenderFooter(120), "\n") + 1; got != 2 {
		t.Errorf("the footer is %d lines, want 2", got)
	}
}

// The view entered again closes the choice: the cluster it froze may be long out of date.
func TestEnteringTheViewAgainClosesThePowerChoice(t *testing.T) {
	m, fake := gestureBase(t, 1, soloRow("dev", true))
	m = kOpens(t, m, "dev")
	m, _ = step(t, m, viewEnteredMsg{})
	if powerChoiceOpen(m, "dev") {
		t.Error("the choice survived the view being entered again")
	}
	nothingRan(t, fake, "re-entering the view")
}

// ── Size ─────────────────────────────────────────────────────────────────────

// Criterion: at 80x24 the router gives the view 12 lines and 78 columns. Every state, every origin, the longest
// name: the frame fits, the first line of the message is there, and nothing is cut.
func TestThePowerChoiceFitsAt80x24(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginOther, cluster.OriginUnknown} {
			for _, name := range []string{"dev", longName(cluster.MaxNameLength)} {
				t.Run(tc.name+" "+origin.String()+" "+strconv.Itoa(len(name)), func(t *testing.T) {
					row := withOrigin(tc.row, origin)
					row.Cluster = renamed(row.Cluster, name)
					m, _ := gestureBase(t, tc.max, row)
					m = feed(t, m, testutil.Resize(80, 12))
					m = kOpens(t, m, name)

					frame := m.Render()
					if h := lipgloss.Height(frame); h > 12 {
						t.Errorf("the frame is %d lines high, the router gives 12:\n%s", h, stripped(frame))
					}
					for i, line := range strings.Split(frame, "\n") {
						if w := lineWidth(line); w > 78 {
							t.Errorf("line %d is %d cells wide, the usable width is 78", i, w)
						}
					}
					if got := actionsOf(t, m); !slices.Equal(got, tc.buttons) {
						t.Errorf("the buttons are %q, want %q", got, tc.buttons)
					}
					lines := choiceLines(frame)
					if first := tc.lines; len(first) > 0 && !slicesAny(lines, func(l string) bool { return l == first[0] }) {
						t.Errorf("the first line of the message %q is not whole:\n%s", first[0], strings.Join(lines, "\n"))
					}
				})
			}
		}
	}
}

// renamed gives a listed cluster another name (its nodes follow).
func renamed(c cluster.Cluster, name string) cluster.Cluster {
	out := clusterOf(name, 0, 0)
	for i, n := range c.Nodes {
		n.Name = name + "-node-" + strconv.Itoa(i)
		out.Nodes = append(out.Nodes, n)
	}
	return out
}

// The message is a list of lines in order of priority: the effect or the reason, then the origin, then the rest.
// What does not fit the height is dropped from the end, down to one line.
func TestThePowerChoiceKeepsTheFirstLineWhenTheHeightShrinks(t *testing.T) {
	row := withOrigin(soloRow("dev", true), cluster.OriginOther)
	for _, tc := range []struct {
		height int
		want   []string
	}{
		{11, []string{wantStopEffect}},
		{12, []string{wantStopEffect, wantOriginOther}},
		{13, []string{wantStopEffect, wantOriginOther, wantStopFrees}},
		{30, []string{wantStopEffect, wantOriginOther, wantStopFrees}},
	} {
		t.Run(strconv.Itoa(tc.height), func(t *testing.T) {
			m, _ := gestureBase(t, 1, row)
			m = feed(t, m, testutil.Resize(120, tc.height))
			m = kOpens(t, m, "dev")
			var got []string
			for _, l := range choiceLines(m.Render()) {
				if slices.Contains([]string{wantStopEffect, wantOriginOther, wantStopFrees}, l) {
					got = append(got, l)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("at height %d the message is %q, want %q", tc.height, got, tc.want)
			}
			if h := lipgloss.Height(m.Render()); h > tc.height {
				t.Errorf("the frame is %d lines high at height %d", h, tc.height)
			}
		})
	}
}

// A window that changes size while the choice is open builds it again, and the focus stays where the user put it.
func TestThePowerChoiceKeepsItsFocusWhenResized(t *testing.T) {
	for _, size := range [][2]int{{80, 12}, {120, 30}, {100, 20}} {
		m, fake := gestureBase(t, 1, withOrigin(soloRow("dev", true), cluster.OriginOther))
		m = feed(t, m, testutil.Resize(100, 20))
		m = kOpens(t, m, "dev")
		m, _ = press(t, m, "left") // Delete cluster
		m, _ = press(t, m, "left") // Stop cluster
		m = feed(t, m, testutil.Resize(size[0], size[1]))

		if enter, _ := shortcutByKey(m, "enter"); enter.Description != btnStop {
			t.Errorf("at %v enter says %q after the resize, want %q: the focus was lost", size, enter.Description, btnStop)
		}
		_, seen := answerChoice(t, m, "enter")
		start, ok := registrationIn(seen)
		if !ok {
			t.Fatalf("at %v enter after the resize registered no run", size)
		}
		if start.Run.Kind != "stop" {
			t.Errorf("at %v the run is %q, want stop", size, start.Run.Kind)
		}
		_ = fake
	}
}

// ── What it says without colour, and what it never names ─────────────────────

// Nothing rests on colour: the state, the effect and the label of every button are words, and the focus is
// carried by the header (enter says what it does) and not by the shade alone.
func TestThePowerChoiceReadsWithoutColour(t *testing.T) {
	for _, tc := range powerChoiceCases() {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := gestureBase(t, tc.max, tc.row)
			m = kOpens(t, m, "dev")
			plain := stripped(m.Render())
			for _, want := range append([]string{tc.title, "Cancel"}, tc.buttons...) {
				if !strings.Contains(joined(plain), want) {
					t.Errorf("the plain text does not say %q:\n%s", want, plain)
				}
			}
			if strings.Contains(plain, "\x1b") {
				t.Error("stripped text still holds an escape sequence")
			}
		})
	}
}

// Guard G10, at run time, for every text of the choice: the title, the lines, the buttons, the header and the
// reasons that grey the key.
func TestNoTextOfThePowerChoiceNamesTheTool(t *testing.T) {
	var texts []string
	for _, tc := range powerChoiceCases() {
		for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginOther, cluster.OriginUnknown} {
			m, _ := gestureBase(t, tc.max, withOrigin(tc.row, origin))
			m = kOpens(t, m, "dev")
			texts = append(texts, joined(m.Render()))
			for _, s := range m.GetShortcuts() {
				texts = append(texts, s.Key, s.Description)
			}
		}
	}
	texts = append(texts, reasonKUnsafeName, cluster.ReasonStopNotOffered, wantOriginNone, wantOriginOther, wantPausedNode, wantTooManyNodes, wantSeveralPlanes,
		wantOtherRoles, wantStopEffect, wantStopFrees, wantStartEffect, wantStartPods, wantStartEffectSeveral, wantStartPodsOfSeveral)
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("the text %q names the cluster tool: say \"cluster tool\", never its name (guard G10)", text)
		}
	}
}

// ── The choice of K is not on the nodes level ────────────────────────────────

func TestKKeepsOutOfTheNodesLevelAndNeverReadsAKey(t *testing.T) {
	m, _ := gestureBase(t, 1, soloRow("dev", true))
	m = opened(t, m, "dev")
	next, _ := press(t, m, keymap.Kill)
	if powerChoiceOpen(next, "dev") || next.InEditMode() {
		t.Error("K inside a cluster opened the choice")
	}
	if got := next.footer.Text(); got != reasonGoBack {
		t.Errorf("K inside a cluster says %q, want %q", got, reasonGoBack)
	}
}
