package clusters

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `Y` opens a choice that writes nothing and opens nothing: "Add to KUBECONFIG" (focused) copies a line that
// appends the cluster's kubeconfig to the list the user's shell holds, "Use this cluster only" copies the line
// of `export KUBECONFIG='<path>'` alone, "Cancel" and esc copy nothing. Whatever is picked, the file of the
// cluster and ~/.kube/config are neither opened, read nor written, and the footer says which line was copied
// and for which cluster, never the line.

// What the choice says. The long form is three lines; where the height does not allow three, the short form
// is two. Each sentence is on one line and never cut.
var (
	choiceLongForm = []string{
		"Paste the line in your terminal to apply it there; no file changes.",
		"Add to KUBECONFIG: adds this cluster to your current list.",
		"Use this cluster only: replaces your list with this cluster.",
	}
	choiceShortForm = []string{
		"Paste the line in your terminal; no file changes.",
		"Add to KUBECONFIG keeps your list; Use this cluster only replaces it.",
	}
)

// choiceLines is the text of the modal in a frame, one entry per line, stripped of colour, of the border and
// of the padding; empty lines are dropped.
func choiceLines(frame string) []string {
	var out []string
	for line := range strings.SplitSeq(ansi.Strip(frame), "\n") {
		if line = strings.Trim(line, " │┌┐└┘─"); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// holdsWhole reports whether every sentence is on a line of its own, whole.
func holdsWhole(lines, sentences []string) bool {
	for _, s := range sentences {
		if !slicesAny(lines, func(l string) bool { return strings.Contains(l, s) }) {
			return false
		}
	}
	return true
}

func slicesAny(lines []string, f func(string) bool) bool {
	for _, l := range lines {
		if f(l) {
			return true
		}
	}
	return false
}

// openedOn is the list of the named clusters, each with its kubeconfig, with the cursor on name and the
// choice open on it.
func openedOn(t *testing.T, name string, others ...string) (Model, string) {
	t.Helper()
	m, home := listedWithKubeconfigs(t, append([]string{name}, others...)...)
	return yOpensChoice(t, selectName(t, m, name)), home
}

// ── What the choice is ───────────────────────────────────────────────────────

func TestYOpensAChoiceBetweenAddingAndUsingTheClusterAlone(t *testing.T) {
	rec := useClipboard(t, nil)
	m, _ := listedWithKubeconfigs(t, "dev")

	opened, cmd := press(t, m, "Y")
	opened, seen := deliverAll(t, opened, cmd, nil)

	if !choiceIsOpen(opened) {
		t.Fatalf("Y opened no choice (footer %q)", opened.footer.Text())
	}
	text := joined(opened.Render())
	for _, want := range []string{"Use cluster 'dev' with kubectl", choiceAdd, choiceOnly, "Cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("the choice does not say %q:\n%s", want, ansi.Strip(opened.Render()))
		}
	}
	// The buttons come last, in this order; the labels also stand in the sentences above them.
	add, only, cancel := strings.LastIndex(text, choiceAdd), strings.LastIndex(text, choiceOnly), strings.LastIndex(text, "Cancel")
	if add >= only || only >= cancel {
		t.Errorf("the buttons are not %q, %q, Cancel in this order:\n%s", choiceAdd, choiceOnly, ansi.Strip(opened.Render()))
	}
	if !slicesAny(choiceLines(opened.Render()), func(l string) bool {
		return strings.Contains(l, choiceAdd) && strings.Contains(l, choiceOnly) && strings.HasSuffix(l, "Cancel")
	}) {
		t.Errorf("the three buttons are not on one line:\n%s", ansi.Strip(opened.Render()))
	}
	// Nothing is written before a button is picked, and nothing is said.
	if got := rec.Items(); len(got) != 0 {
		t.Errorf("Y wrote %q to the clipboard before anything was chosen", got)
	}
	for _, msg := range seen {
		if _, ok := msg.(KubeconfigExportCopiedMsg); ok {
			t.Errorf("Y alone produced %+v", msg)
		}
	}
	if opened.footer.Text() != "" {
		t.Errorf("the footer says %q before anything was chosen", opened.footer.Text())
	}
}

// The first button has the focus: enter alone adds, the action that hides nothing. Cancel is the last button
// and the end of the run: more presses of → do not come round to the actions again.
func TestTheChoiceStartsOnTheAddition(t *testing.T) {
	rec := useClipboard(t, nil)
	m, home := openedOn(t, "dev")

	if enter, ok := shortcutByKey(m, "enter"); !ok || enter.Description != "Copy" {
		t.Errorf("enter is %+v in the header, want it to say Copy: the focus is on an action", enter)
	}
	answerChoice(t, m, "enter")

	if got, want := rec.Items(), []string{addOf(home, "dev")}; !reflect.DeepEqual(got, want) {
		t.Errorf("enter on the opening focus copied %q, want %q", got, want)
	}
}

// ── The two lines ────────────────────────────────────────────────────────────

var choiceCases = []struct {
	name   string
	keys   []string
	line   func(home, name string) string
	footer func(name string) string
}{
	{"add", keysAdd, addOf, func(n string) string { return "Copied: adds '" + n + "' to KUBECONFIG — paste it in your terminal" }},
	{"only", keysOnly, exportOf, func(n string) string { return "Copied: only '" + n + "' in KUBECONFIG — paste it in your terminal" }},
}

// Picking a line puts exactly that line on the clipboard for the cluster the cursor was on, in a Cmd (Rule
// 110), and the footer says which line at level Info with the name of the cluster, never the line.
func TestPickingALineCopiesItForThisCluster(t *testing.T) {
	for _, tc := range choiceCases {
		for _, name := range []string{"dev", "ci"} {
			t.Run(tc.name+" "+name, func(t *testing.T) {
				rec := useClipboard(t, nil)
				m, home := openedOn(t, name, map[string]string{"dev": "ci", "ci": "dev"}[name])

				m, cmd := pickedCmd(t, m, tc.keys...)
				if got := rec.Items(); len(got) != 0 {
					t.Fatalf("the clipboard was written in Update: %q (Rule 110: the write is a Cmd)", got)
				}
				if cmd == nil {
					t.Fatal("picking a line returned no Cmd")
				}
				m, seen := deliverAll(t, m, cmd, nil)

				if got, want := rec.Items(), []string{tc.line(home, name)}; !reflect.DeepEqual(got, want) {
					t.Errorf("the clipboard received %q, want exactly %q", got, want)
				}
				if got, want := m.footer.Text(), tc.footer(name); got != want {
					t.Errorf("footer = %q, want %q", got, want)
				}
				if m.footer.Level() != components.LevelInfo {
					t.Errorf("footer level = %v, want Info", m.footer.Level())
				}
				if toolWord.MatchString(m.footer.Text()) {
					t.Errorf("the footer %q names the cluster tool (guard G10)", m.footer.Text())
				}
				for _, secret := range []string{home, ".kube", "export ", "${"} {
					if strings.Contains(m.footer.Text(), secret) {
						t.Errorf("the footer %q holds %q: it says which line, never the line or the path", m.footer.Text(), secret)
					}
				}
				copied, ok := firstOf[KubeconfigExportCopiedMsg](seen)
				if !ok || copied.Cluster != name || copied.Err != nil {
					t.Errorf("the report of the write is %+v (found %v), want the cluster %q and no error", copied, ok, name)
				}
				if text := fmt.Sprintf("%+v %#v", copied, copied); strings.Contains(text, ".kube") || strings.Contains(text, "export") {
					t.Errorf("the report of the write carries the line or its path: %s", text)
				}
				if choiceIsOpen(m) {
					t.Error("the choice is still open after a pick")
				}
			})
		}
	}
}

// The footer is a line of 78 cells at most at 80x24 and its end, the advice to paste, survives a name of 49
// characters: the name is cut to 20 cells, never what comes after it.
func TestTheFooterAfterACopyFitsWithALongName(t *testing.T) {
	name := longName(cluster.MaxNameLength)
	for _, tc := range choiceCases {
		t.Run(tc.name, func(t *testing.T) {
			useClipboard(t, nil)
			m, _ := listedWithKubeconfigs(t, name)
			m = feed(t, m, testutil.Resize(80, 12))

			m, _ = answerChoice(t, yOpensChoice(t, m), tc.keys...)

			if got, want := m.footer.Text(), tc.footer(theme.TruncateWidth(name, 20)); got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if w := lineWidth(m.footer.Text()); w > 78 {
				t.Errorf("the footer is %d cells wide, the usable width is 78: the end would be cut", w)
			}
			lines := strings.Split(stripped(m.RenderFooter(80)), "\n")
			if last := strings.TrimSpace(lines[len(lines)-1]); !strings.HasSuffix(last, "paste it in your terminal") {
				t.Errorf("the footer line %q lost its end at 80 columns", last)
			}
		})
	}
}

// A second enter once the choice is closed copies nothing more, and Y opens it afresh, on the addition.
func TestAfterAPickTheChoiceIsClosedAndYOpensItAgainOnTheAddition(t *testing.T) {
	rec := useClipboard(t, nil)
	m, home := openedOn(t, "dev")
	m, _ = answerChoice(t, m, keysOnly...)
	m, _ = answerChoice(t, m, "enter")
	if got := rec.Items(); len(got) != 1 {
		t.Fatalf("a pick and an enter later the clipboard was written %d times: %q", len(got), got)
	}

	answerChoice(t, yOpensChoice(t, m), "enter")

	want := []string{exportOf(home, "dev"), addOf(home, "dev")}
	if got := rec.Items(); !reflect.DeepEqual(got, want) {
		t.Errorf("the clipboard received %q, want %q: the second choice starts on the addition again", got, want)
	}
}

// ── Cancelling ───────────────────────────────────────────────────────────────

func TestEscOrCancelCopyNothing(t *testing.T) {
	for name, keys := range map[string][]string{
		"esc":                        {"esc"},
		"the Cancel button":          keysCancel,
		"more presses of right":      {"right", "right", "right", "right", "enter"},
		"esc after moving the focus": {"right", "esc"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m, _ := openedOn(t, "dev")

			m, seen := answerChoice(t, m, keys...)

			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard received %q", got)
			}
			for _, msg := range seen {
				if _, ok := msg.(KubeconfigExportCopiedMsg); ok {
					t.Errorf("a cancellation produced %+v", msg)
				}
			}
			if choiceIsOpen(m) || m.InEditMode() {
				t.Error("the choice is still open or still holds the keyboard")
			}
			if m.footer.Text() != "" {
				t.Errorf("a cancellation said %q: it closes and says nothing", m.footer.Text())
			}
		})
	}
}

// ── What the pick copies ─────────────────────────────────────────────────────

// The cluster is frozen when the choice opens; the path is computed from it when a line is picked, and the
// list that is read again in between changes nothing. A copy destroys nothing, so the line of a cluster that
// has gone is a useless line and not a harmful one.
func TestTheChoiceCopiesThePathOfTheClusterItWasOpenedOn(t *testing.T) {
	devRow := func(origin cluster.Origin) ClusterRow { return rowOf(clusterOf("dev", 1, 0), origin) }
	ciRow := rowOf(clusterOf("ci", 1, 0), cluster.OriginDevDesk)
	for name, rows := range map[string][]ClusterRow{
		"the cluster is gone from the list":  {ciRow},
		"the list is empty":                  {},
		"the cursor is on another cluster":   {ciRow, devRow(cluster.OriginDevDesk)},
		"the cluster is no longer DevDesk's": {devRow(cluster.OriginOther)},
		"the cluster is the only one, again": {devRow(cluster.OriginDevDesk)},
	} {
		for _, tc := range choiceCases {
			t.Run(name+", "+tc.name, func(t *testing.T) {
				rec := useClipboard(t, nil)
				m, home := openedOn(t, "dev", "ci")
				m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
				if !choiceIsOpen(m) {
					t.Fatal("a list read again closed the choice")
				}

				m, _ = answerChoice(t, m, tc.keys...)

				if got, want := rec.Items(), []string{tc.line(home, "dev")}; !reflect.DeepEqual(got, want) {
					t.Errorf("the clipboard received %q, want the line of dev, the cluster the choice was opened on: %q", got, want)
				}
				if got, want := m.footer.Text(), tc.footer("dev"); got != want {
					t.Errorf("footer = %q, want %q", got, want)
				}
			})
		}
	}
}

// The path is the home of this machine and the validated name, computed again at the pick: the row's own
// path carries no authority.
func TestTheChoiceComputesThePathAgainAndDoesNotTrustTheRow(t *testing.T) {
	for _, tc := range choiceCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			home := isolateHome(t)
			writeKubeconfigs(t, home, "dev")
			row := rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)
			row.Kubeconfig = "/etc/shadow"
			m := loadedWith(t, modelAtHome(t), prereqOK(), row)

			answerChoice(t, yOpensChoice(t, m), tc.keys...)

			if got, want := rec.Items(), []string{tc.line(home, "dev")}; !reflect.DeepEqual(got, want) {
				t.Errorf("the clipboard received %q, want %q", got, want)
			}
		})
	}
}

// ── The key, when there is nothing to choose for ─────────────────────────────

// A Y that is greyed opens no choice: the one availability the header reads is the one the key reads (Rule
// 130), and its reason is said at Warn.
func TestYStaysGreyedAndSaysWhyWithNoChoice(t *testing.T) {
	devRow := func(origin cluster.Origin) ClusterRow { return rowOf(clusterOf("dev", 1, 0), origin) }
	for _, tc := range []struct {
		name   string
		build  func(t *testing.T) Model
		reason string
	}{
		{"an empty list", func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOK()) }, "No cluster selected"},
		{"inside a cluster", openedDev, "Go back to the list of clusters first"},
		{"a cluster that is not DevDesk's", func(t *testing.T) Model { return loaded(t, devRow(cluster.OriginOther)) }, "DevDesk has no kubeconfig for this cluster"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m := tc.build(t)

			checkRefusal(t, m, "Y", tc.reason)

			next, _ := press(t, m, "Y")
			if choiceIsOpen(next) || strings.Contains(joined(next.Render()), "with kubectl") {
				t.Error("a greyed Y opened the choice")
			}
			if got := rec.Items(); len(got) != 0 {
				t.Errorf("a greyed Y wrote %q", got)
			}
		})
	}
}

// An answer of a choice that is not open is not for this view: it copies nothing and changes nothing.
func TestAPickWithNoChoiceOpenDoesNothing(t *testing.T) {
	for name, msg := range map[string]any{
		"the addition":  components.ChoiceModalPickedMsg{Index: 0, Label: choiceAdd},
		"the other one": components.ChoiceModalPickedMsg{Index: 1, Label: choiceOnly},
		"a cancel":      components.ChoiceModalCancelledMsg{},
	} {
		t.Run(name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m, _ := listedWithKubeconfigs(t, "dev")
			before := m.Render()

			next, cmd := step(t, m, msg)
			next, seen := deliverAll(t, next, cmd, nil)

			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard received %q", got)
			}
			for _, s := range seen {
				if _, ok := s.(KubeconfigExportCopiedMsg); ok {
					t.Errorf("an answer with no choice open produced %+v", s)
				}
			}
			if next.footer.Text() != "" || next.InEditMode() || next.Render() != before {
				t.Errorf("the answer changed the view: footer %q, edit mode %v", next.footer.Text(), next.InEditMode())
			}
		})
	}
}

// A view entered again starts from its list: the choice, opened on a cluster that may be long gone, closes.
func TestEnteringTheViewAgainClosesTheChoice(t *testing.T) {
	rec := useClipboard(t, nil)
	m, _ := openedOn(t, "dev")

	m = feed(t, m, viewEnteredMsg{})

	if choiceIsOpen(m) || m.InEditMode() {
		t.Error("the choice is still open after the view was entered again")
	}
	answerChoice(t, m, "enter")
	if got := rec.Items(); len(got) != 0 {
		t.Errorf("an enter after the choice was closed copied %q", got)
	}
}

// ── The keyboard and the header ──────────────────────────────────────────────

// While the choice is open it has the keyboard: a letter is not a key of the view, the router leaves ? and q
// alone, and nothing moves under it.
func TestTheChoiceHoldsTheKeyboard(t *testing.T) {
	for _, key := range []string{"D", "N", "Y", "q", "?", "/", ".", "ctrl+r", "up", "down", "tab", "x", "home"} {
		t.Run(key, func(t *testing.T) {
			rec := useClipboard(t, nil)
			m, _ := openedOn(t, "dev", "ci")
			if !m.InEditMode() {
				t.Fatal("the open choice does not hold the keyboard (InEditMode)")
			}
			row, _ := m.table.Selected()

			next, cmd := press(t, m, key)

			if !choiceIsOpen(next) {
				t.Errorf("%q closed or changed the choice", key)
			}
			if next.deleteModal != nil || next.form != nil || next.level != levelClusters || next.filterBar().InEditMode() {
				t.Errorf("%q acted on the view under the choice", key)
			}
			if now, _ := next.table.Selected(); now.Cluster.Name != row.Cluster.Name {
				t.Errorf("%q moved the cursor from %q to %q under the choice", key, row.Cluster.Name, now.Cluster.Name)
			}
			for _, msg := range testutil.Msgs(cmd) {
				switch msg.(type) {
				case shared.ClusterPrerequisitesRequestMsg, ClustersListedMsg, KubeconfigExportCopiedMsg:
					t.Errorf("%q produced %T under the choice", key, msg)
				}
			}
			if got := rec.Items(); len(got) != 0 {
				t.Errorf("%q wrote %q to the clipboard", key, got)
			}
		})
	}
}

func shortcutByKey(m Model, key string) (shortcut.Shortcut, bool) {
	for _, s := range m.GetShortcuts() {
		if s.Key == key {
			return s, true
		}
	}
	return shortcut.Shortcut{}, false
}

// The header is replaced while the choice is open (a mode, Rule 130): enter says what it does where the
// focus is, ←→ moves it, esc cancels, and nothing else is listed or greyed.
func TestTheChoiceHeaderIsAMode(t *testing.T) {
	m, _ := openedOn(t, "dev")

	if got, want := testutil.ShortcutKeys(m.GetShortcuts()), []string{"enter", "esc", "←→"}; !sameSet(got, want) {
		t.Errorf("the header lists %v while the choice is open, want %v", got, want)
	}
	for _, step := range []struct {
		focus string
		keys  []string
		enter string
	}{
		{choiceAdd, nil, "Copy"},
		{choiceOnly, []string{"right"}, "Copy"},
		{"Cancel", []string{"right"}, "Cancel"},
	} {
		for _, k := range step.keys {
			m, _ = press(t, m, k)
		}
		if enter, ok := shortcutByKey(m, "enter"); !ok || enter.Description != step.enter || enter.Disabled {
			t.Errorf("focus on %s: enter is %+v, want %q lit", step.focus, enter, step.enter)
		}
	}
	// Left again comes back to an action: the label follows the focus both ways.
	m, _ = press(t, m, "left")
	if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Copy" {
		t.Errorf("after ← from Cancel enter says %q, want Copy", enter.Description)
	}
	if choose, ok := shortcutByKey(m, "←→"); !ok || choose.Description != "Choose" || choose.Disabled {
		t.Errorf("←→ is %+v, want Choose, lit", choose)
	}
	if esc, ok := shortcutByKey(m, "esc"); !ok || esc.Description != "Cancel" || esc.Disabled {
		t.Errorf("esc is %+v, want Cancel, lit", esc)
	}
	for _, s := range m.GetShortcuts() {
		if s.Key == "↑↓" || s.Key == "tab" {
			t.Errorf("the header lists %q: the choice has no such key (Rule 138)", s.Key)
		}
	}

	// Closed, the header is the one of the view again, and Y is still a lit Copy export.
	closed, _ := answerChoice(t, m, "esc")
	if y, ok := shortcutByKey(closed, "Y"); !ok || y.Description != "Copy export" || y.Disabled {
		t.Errorf("after the choice closed, Y is %+v, want Copy export, lit", y)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// While the choice is open the footer is two lines (the blank one and the message), whatever filter was
// shown: the router lays the view out again when the height of the footer changes.
func TestTheFooterIsTwoLinesWhileTheChoiceIsOpen(t *testing.T) {
	useClipboard(t, nil)
	m, _ := listedWithKubeconfigs(t, "dev", "ci")
	m, _ = press(t, m, "/")
	m = typeText(t, m, "de")
	m, _ = press(t, m, "enter")
	if got := m.GetFooterHeight(); got != 4 {
		t.Fatalf("setup: the footer is %d lines with a filter shown, want 4", got)
	}

	m = yOpensChoice(t, m)

	if got := m.GetFooterHeight(); got != 2 {
		t.Errorf("GetFooterHeight() = %d while the choice is open, want 2", got)
	}
	footer := stripped(m.RenderFooter(120))
	if lines := strings.Split(footer, "\n"); len(lines) != 2 {
		t.Errorf("RenderFooter has %d lines, want 2:\n%s", len(lines), footer)
	}
	if strings.Contains(footer, "│") {
		t.Errorf("the filter bar is drawn under the choice:\n%s", footer)
	}
	m, _ = answerChoice(t, m, "esc")
	if got := m.GetFooterHeight(); got != 4 {
		t.Errorf("GetFooterHeight() = %d after the choice closed, want 4 again", got)
	}
}

// ── Size ─────────────────────────────────────────────────────────────────────

// At 80x24 the router gives the view 12 lines and 78 usable columns, and the viewport cuts what is taller:
// the title, the buttons and the sentences that say what each line does must be inside the frame, whole, for
// a name of 49 characters too. The long form needs three lines of message; where they do not fit the short
// form of two is shown, and never a sentence cut in two or hidden.
func TestTheChoiceFitsAt80x24(t *testing.T) {
	for _, name := range []string{"dev", longName(cluster.MaxNameLength)} {
		for _, order := range []string{"sized before it opens", "sized after it opens"} {
			t.Run(strconv.Itoa(len(name))+" "+order, func(t *testing.T) {
				useClipboard(t, nil)
				m, _ := listedWithKubeconfigs(t, name)
				if order == "sized before it opens" {
					m = feed(t, m, testutil.Resize(80, 12))
					m = yOpensChoice(t, m)
				} else {
					m = yOpensChoice(t, m)
					m = feed(t, m, testutil.Resize(80, 12))
				}

				frame := m.Render()
				if h := lipgloss.Height(frame); h > 12 {
					t.Errorf("the frame is %d lines high, the router gives 12:\n%s", h, ansi.Strip(frame))
				}
				for i, line := range strings.Split(frame, "\n") {
					if w := lineWidth(line); w > 78 {
						t.Errorf("line %d is %d cells wide, the usable width is 78", i, w)
					}
				}
				lines := choiceLines(frame)
				title := "Use cluster '" + theme.TruncateWidth(name, 20) + "' with kubectl"
				if !slicesAny(lines, func(l string) bool { return l == title }) {
					t.Errorf("no title line %q:\n%s", title, ansi.Strip(frame))
				}
				if !holdsWhole(lines, choiceLongForm) && !holdsWhole(lines, choiceShortForm) {
					t.Errorf("neither the three sentences nor the two of the short form are whole in the frame:\n%s", ansi.Strip(frame))
				}
				if !slicesAny(lines, func(l string) bool {
					return strings.Contains(l, choiceAdd) && strings.Contains(l, choiceOnly) && strings.HasSuffix(l, "Cancel")
				}) {
					t.Errorf("the three buttons are not whole on one line:\n%s", ansi.Strip(frame))
				}
				if hiddenLines.MatchString(joined(frame)) {
					t.Errorf("something was hidden although 80x24 must hold the whole choice:\n%s", ansi.Strip(frame))
				}
			})
		}
	}
}

// Where there is room the long form is shown, whole.
func TestTheChoiceUsesTheLongFormWhenThereIsRoom(t *testing.T) {
	for _, size := range [][2]int{{120, 30}, {200, 38}} {
		t.Run(strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1]), func(t *testing.T) {
			m, _ := listedWithKubeconfigs(t, "dev")
			m = feed(t, m, testutil.Resize(size[0], size[1]))
			m = yOpensChoice(t, m)

			frame := m.Render()
			if !holdsWhole(choiceLines(frame), choiceLongForm) {
				t.Errorf("the three sentences are not whole:\n%s", ansi.Strip(frame))
			}
			if h := lipgloss.Height(frame); h > size[1] {
				t.Errorf("the frame is %d lines high at %d lines", h, size[1])
			}
		})
	}
}

// Whatever the size the router gives, the choice stays in it and says one form whole.
func TestTheChoiceStaysInTheFrameAtEverySize(t *testing.T) {
	for _, width := range []int{80, 100, 160} {
		for _, height := range []int{12, 13, 14, 16, 20, 30} {
			t.Run(strconv.Itoa(width)+"x"+strconv.Itoa(height), func(t *testing.T) {
				m, _ := listedWithKubeconfigs(t, longName(cluster.MaxNameLength))
				m = feed(t, m, testutil.Resize(width, height))
				m = yOpensChoice(t, m)

				frame := m.Render()
				if h := lipgloss.Height(frame); h > height {
					t.Errorf("the frame is %d lines high, the view has %d:\n%s", h, height, ansi.Strip(frame))
				}
				for i, line := range strings.Split(frame, "\n") {
					if w := lineWidth(line); w > width-2 {
						t.Errorf("line %d is %d cells wide, the usable width is %d", i, w, width-2)
					}
				}
				lines := choiceLines(frame)
				if !holdsWhole(lines, choiceLongForm) && !holdsWhole(lines, choiceShortForm) {
					t.Errorf("no form of the message is whole:\n%s", ansi.Strip(frame))
				}
			})
		}
	}
}

// ── Accessibility ────────────────────────────────────────────────────────────

var sgrSequence = regexp.MustCompile("\x1b\\[([0-9;:]*)m")

// attributesBefore is the SGR attributes that are not colours (bold, faint, italic, underline, reverse, ...)
// that the last occurrence of text is drawn with: the sequences that stand right before it, padding apart.
func attributesBefore(raw, text string) []string {
	at := strings.LastIndex(raw, text)
	if at < 0 {
		return nil
	}
	end := len(strings.TrimRight(raw[:at], " "))
	var attrs []string
	matches := sgrSequence.FindAllStringSubmatchIndex(raw[:end], -1)
	for i := len(matches) - 1; i >= 0 && matches[i][1] == end; i-- {
		attrs = append(attrs, nonColourAttributes(raw[matches[i][2]:matches[i][3]])...)
		end = matches[i][0]
	}
	return attrs
}

func nonColourAttributes(params string) []string {
	fields := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	var out []string
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "38", "48", "58": // a colour: skip its operands, which may be any number
			if i+1 < len(fields) && fields[i+1] == "5" {
				i += 2
			} else if i+1 < len(fields) && fields[i+1] == "2" {
				i += 4
			}
		case "1", "2", "3", "4", "5", "7", "9":
			out = append(out, fields[i])
		}
	}
	return out
}

// Nothing rests on colour alone (WCAG 1.4.1): the button that has the focus differs from the others by an
// attribute that is not a colour, wherever the focus is.
func TestTheFocusOfTheChoiceDoesNotRestOnColour(t *testing.T) {
	m, _ := openedOn(t, "dev")
	labels := []string{choiceAdd, choiceOnly, "Cancel"}
	for focus, label := range labels {
		raw := m.Render()
		focused := attributesBefore(raw, label)
		if len(focused) == 0 {
			t.Errorf("focus on %q: the button carries no attribute that is not a colour", label)
		}
		for i, other := range labels {
			if i == focus {
				continue
			}
			if got := attributesBefore(raw, other); reflect.DeepEqual(got, focused) {
				t.Errorf("focus on %q: %q is drawn with the same attributes %v: the focus is told by colour alone", label, other, got)
			}
		}
		m, _ = press(t, m, "right")
	}
}

// The text of the choice reads in order without colour: the title first, the sentences, the buttons last.
func TestTheChoiceReadsInOrderWithoutColour(t *testing.T) {
	m, _ := openedOn(t, "dev")
	lines := choiceLines(m.Render())
	if len(lines) < 4 {
		t.Fatalf("the choice has %d lines of text, want a title, sentences and buttons:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if lines[0] != "Use cluster 'dev' with kubectl" {
		t.Errorf("the first line is %q, want the title", lines[0])
	}
	last := lines[len(lines)-1]
	for _, label := range []string{choiceAdd, choiceOnly, "Cancel"} {
		if !strings.Contains(last, label) {
			t.Errorf("the last line %q does not hold the button %q", last, label)
		}
	}
	if strings.Contains(strings.Join(lines[1:len(lines)-1], "\n"), "Cancel") {
		t.Errorf("a line between the title and the buttons says Cancel:\n%s", strings.Join(lines, "\n"))
	}
}

// ── What the choice never does ───────────────────────────────────────────────

// treeOf lists every entry under root with what it is: the mode, the size, the time of its last change and,
// for a regular file, its content. A FIFO is never read.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		entry := fmt.Sprintf("%v %d %s", info.Mode(), info.Size(), info.ModTime().Format(time.RFC3339Nano))
		if info.Mode().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(content)
		}
		out[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Criterion 4 and 7: whichever line is picked, and when it is not, no file of the home is created, changed or
// removed: the file of the cluster, ~/.kube/config, and anything else. DevDesk writes into no file it did not
// create.
func TestTheChoiceWritesNoFile(t *testing.T) {
	useClipboard(t, nil)
	home := isolateHome(t)
	writeKubeconfigs(t, home, "dev")
	userConfig := filepath.Join(home, ".kube", "config")
	if err := os.WriteFile(userConfig, []byte(kubeconfigText), 0o600); err != nil {
		t.Fatal(err)
	}
	before := treeOf(t, home)
	m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())
	m = selectName(t, m, "dev")

	for name, keys := range map[string][]string{"the addition": keysAdd, "the line alone": keysOnly, "Cancel": keysCancel, "esc": {"esc"}} {
		answerChoice(t, yOpensChoice(t, m), keys...)
		if after := treeOf(t, home); !reflect.DeepEqual(after, before) {
			t.Errorf("after %s the home changed:\nbefore %v\nafter  %v", name, before, after)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(home, ".kube")); err != nil || len(entries) != 2 {
		t.Errorf("~/.kube holds %v (%v), want only the two files the test wrote", entries, err)
	}
}

// The choice asks the engine and the tool nothing: it copies what the list already read.
func TestTheChoiceReadsNothingFromTheBackend(t *testing.T) {
	useClipboard(t, nil)
	home := isolateHome(t)
	writeKubeconfigs(t, home, "dev")
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := listedBy(t, modelAtHome(t), fake, prereqOK())
	lists, detects, calls := fake.ListCalls(), fake.DetectCalls(), len(fake.Calls())

	for _, keys := range [][]string{keysAdd, keysOnly, keysCancel} {
		next, seen := answerChoice(t, yOpensChoice(t, m), keys...)
		for _, msg := range seen {
			switch msg.(type) {
			case ClustersListedMsg, shared.ClusterPrerequisitesRequestMsg:
				t.Errorf("the choice produced %T: copying reads nothing again", msg)
			}
		}
		if next.listing {
			t.Error("the choice started a read of the list")
		}
	}
	if fake.ListCalls() != lists || fake.DetectCalls() != detects || len(fake.Calls()) != calls {
		t.Errorf("the choice called the backend: list %d→%d, detect %d→%d, calls %d→%d",
			lists, fake.ListCalls(), detects, fake.DetectCalls(), calls, len(fake.Calls()))
	}
}
