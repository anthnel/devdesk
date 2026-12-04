package clusters

import (
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-65b (DEVDESK-883): `D` opens a modal that asks for the name again, on a target frozen when it
// opens, and the answer of the modal is the one place that starts a deletion.
//
// What the production code must provide for this file to compile (delete.go, model.go, update.go, view.go):
//
//	Model fields deleteModal *components.TypedConfirmModal and deleteTarget *deleteTarget (ref, origin, nodes, kubeconfig)
//	func (m Model) handleDeleteConfirmed(components.TypedConfirmModalYesMsg) (tea.Model, tea.Cmd)
//	the modal answers through components.TypedConfirmModalYesMsg / TypedConfirmModalNoMsg; the view closes it on both.
//
// The texts are those of 8.0.4.

const (
	stopSentence    = "Stopping a cluster is not available yet: deleting it is the only way to free its resources."
	destroyed3      = "Its 3 nodes, the workloads they run and their data are destroyed."
	destroyed1      = "Its node, the workloads it runs and their data are destroyed."
	destroyed0      = "The workloads it runs and their data are destroyed."
	notOurs         = "This cluster was not created by DevDesk — check that it is yours."
	unknownOrigin   = "DevDesk could not tell who created this cluster — check that it is yours."
	filesOther      = "~/.kube/config is not changed: any entry of this cluster in it stays."
	filesNoHome     = "Its kubeconfig, if any, is deleted too. ~/.kube/config is not changed."
	modalHint       = "Type the cluster name exactly to enable Delete"
	modalActionNote = "Press enter to delete the cluster — this cannot be undone"
	modalCancelNote = "Nothing will be deleted"
)

// The path of the dedicated kubeconfig is shown with the separators of the platform, the home folded to "~".
var (
	shownKubeconfig = filepath.Join("~", ".kube", "devdesk-dev.yaml")
	filesDevDesk    = shownKubeconfig + " is deleted too. ~/.kube/config is not changed."
	filesUnknown    = shownKubeconfig + ", if any, is deleted too. ~/.kube/config is not changed."
)

// joined reads a sentence the modal folded over several lines (see components.joined).
func joined(view string) string {
	var parts []string
	for line := range strings.SplitSeq(ansi.Strip(view), "\n") {
		line = strings.NewReplacer("│", "", "┌", "", "┐", "", "└", "", "┘", "", "─", "").Replace(line)
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " ")
}

func squashed(view string) string { return strings.ReplaceAll(joined(view), " ", "") }

// modalBlock is the lines of the modal in a frame: from its top border to its bottom border, centered
// padding removed.
func modalBlock(frame string) []string {
	var block []string
	in := false
	for line := range strings.SplitSeq(ansi.Strip(frame), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "┌"):
			in = true
			block = append(block, line)
		case strings.HasPrefix(line, "└"):
			return append(block, line)
		case in:
			block = append(block, line)
		}
	}
	return block
}

func inside(line string) string { return strings.TrimSpace(strings.Trim(line, "│ ")) }

// openDelete selects the row of name and presses D, requiring the confirmation.
func openDelete(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = selectName(t, m, name)
	next, _ := press(t, m, keymap.Delete)
	if next.deleteModal == nil || next.deleteTarget == nil {
		t.Fatalf("D on %q opened no confirmation (footer %q)", name, next.footer.Text())
	}
	return next
}

// answering presses the keys; whenever the modal answers (yes or no), the answer goes back to the model as the
// program would deliver it. It returns the model and what the handling of the answers produced.
func answering(t *testing.T, m Model, keys ...string) (Model, []tea.Msg) {
	t.Helper()
	var after []tea.Msg
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = press(t, m, k)
		for _, msg := range quickMsgs(cmd) {
			switch msg.(type) {
			case components.TypedConfirmModalYesMsg, components.TypedConfirmModalNoMsg:
				var next tea.Cmd
				m, next = step(t, m, msg)
				after = append(after, quickMsgs(next)...)
			}
		}
	}
	return m, after
}

// confirmDeletion types the name, presses enter twice and returns the registration the confirmation asked of
// the router.
func confirmDeletion(t *testing.T, m Model, name string) (Model, jobs.StartMsg) {
	t.Helper()
	m = typeText(t, m, name)
	m, after := answering(t, m, "enter", "enter")
	start, ok := firstOf[jobs.StartMsg](after)
	if !ok {
		t.Fatalf("typing %q and pressing enter twice registered no deletion (footer %q, messages %v)", name, m.footer.Text(), after)
	}
	return m, start
}

func noDeletionReached(t *testing.T, fake *clustertest.Fake) {
	t.Helper()
	if calls := fake.Calls(); len(calls) != 0 || fake.DeleteCalls() != 0 {
		t.Errorf("the backend was reached: %v (%d delete calls)", calls, fake.DeleteCalls())
	}
}

func rowWith(name string, running, stopped int, origin cluster.Origin) ClusterRow {
	return rowOf(clusterOf(name, running, stopped), origin)
}

func longName(n int) string { return strings.Repeat("a", n) }

// ── What the modal says ──────────────────────────────────────────────────────

func TestDOpensTheNamedConfirmation(t *testing.T) {
	m, fake := deleteBase(t, deleteRows()...)
	before := fake.ListCalls()

	m = openDelete(t, m, "dev")

	text := joined(m.Render())
	prev := -1
	for _, want := range []string{"Delete cluster 'dev'?", destroyed3, stopSentence, filesDevDesk, "Cluster name", modalHint} {
		at := strings.Index(text, want)
		if at < 0 {
			t.Fatalf("the confirmation does not say %q:\n%s", want, stripped(m.Render()))
		}
		if at <= prev {
			t.Errorf("%q is out of reading order:\n%s", want, stripped(m.Render()))
		}
		prev = at
	}
	buttons := text[strings.Index(text, modalHint)+len(modalHint):]
	if d, c := strings.Index(buttons, "Delete"), strings.Index(buttons, "Cancel"); d < 0 || c < 0 || d > c {
		t.Errorf("Delete and Cancel are not the last two words, in that order: %q", buttons)
	}
	if strings.Contains(text, "not created by DevDesk") {
		t.Error("a cluster of DevDesk is told it was not created by DevDesk")
	}
	if m.deleteTarget.ref != mustExisting("dev") || m.deleteTarget.origin != cluster.OriginDevDesk || m.deleteTarget.nodes != 3 {
		t.Errorf("the frozen target is %+v, want dev, DevDesk, 3 nodes", *m.deleteTarget)
	}
	// R8: the path the modal shows is computed when it opens from the home of the environment, folded: a
	// display, never what the deletion is given (runDeletionCmd computes its own again).
	if got, want := m.deleteTarget.kubeconfig, "~/.kube/devdesk-dev.yaml"; got != want {
		t.Errorf("the frozen path to show is %q, want %q", got, want)
	}
	noDeletionReached(t, fake)
	if fake.ListCalls() != before {
		t.Error("opening the confirmation read the list")
	}
	if m.footer.IsSet() {
		t.Errorf("the footer says %q: the modal speaks, not the footer", m.footer.Text())
	}
}

func TestTheModalCountsTheNodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  ClusterRow
		want string
	}{
		{"three nodes", rowWith("dev", 3, 0, cluster.OriginDevDesk), destroyed3},
		{"one node", rowWith("dev", 1, 0, cluster.OriginDevDesk), destroyed1},
		{"no node", rowWith("dev", 0, 0, cluster.OriginDevDesk), destroyed0},
		{"two nodes, stopped ones too", rowWith("dev", 0, 2, cluster.OriginDevDesk), "Its 2 nodes, the workloads they run and their data are destroyed."},
		{"a partial cluster counts every node it has", rowWith("dev", 1, 2, cluster.OriginDevDesk), destroyed3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := deleteBase(t, tc.row)
			m = openDelete(t, m, "dev")
			if text := joined(m.Render()); !strings.Contains(text, tc.want) {
				t.Errorf("the modal does not say %q:\n%s", tc.want, stripped(m.Render()))
			}
		})
	}
}

// Criteria 6 and 7: what the modal says depends on who made the cluster, in the order of 8.0.4.
func TestTheModalFollowsTheOrigin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin cluster.Origin
		home   bool
		want   []string // in reading order
		not    []string
	}{
		{"DevDesk", cluster.OriginDevDesk, true, []string{destroyed3, stopSentence, filesDevDesk}, []string{"not created by DevDesk", "could not tell who created", "any entry", "if any"}},
		{"unknown origin", cluster.OriginUnknown, true, []string{destroyed3, unknownOrigin, stopSentence, filesUnknown}, []string{"not created by DevDesk", "any entry"}},
		{"another origin", cluster.OriginOther, true, []string{destroyed3, notOurs, stopSentence, filesOther}, []string{"is deleted too", "could not tell who created"}},
		{"DevDesk, home unreadable", cluster.OriginDevDesk, false, []string{destroyed3, stopSentence, filesNoHome}, []string{"not created by DevDesk", "could not tell who created", "devdesk-dev.yaml"}},
		{"unknown, home unreadable", cluster.OriginUnknown, false, []string{destroyed3, unknownOrigin, stopSentence, filesNoHome}, []string{"not created by DevDesk", "devdesk-dev.yaml"}},
		{"another origin, home unreadable", cluster.OriginOther, false, []string{destroyed3, notOurs, stopSentence, filesOther}, []string{"could not tell who created"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.home {
				useHome(t, "", errors.New("no home"))
			}
			m, _ := deleteBase(t, rowWith("dev", 3, 0, tc.origin))
			m = openDelete(t, m, "dev")
			text := joined(m.Render())
			prev := -1
			for _, want := range tc.want {
				at := strings.Index(text, want)
				if at < 0 {
					t.Fatalf("the modal does not say %q:\n%s", want, stripped(m.Render()))
				}
				if at <= prev {
					t.Errorf("%q is out of order:\n%s", want, stripped(m.Render()))
				}
				prev = at
			}
			for _, not := range tc.not {
				if strings.Contains(text, not) {
					t.Errorf("the modal says %q:\n%s", not, stripped(m.Render()))
				}
			}
		})
	}
}

// Criterion 9: a cluster the tool lists half started is offered the same deletion as a complete one.
func TestAPartialClusterIsOfferedTheSameDeletion(t *testing.T) {
	m, _ := deleteBase(t, rowWith("part", 1, 2, cluster.OriginDevDesk))
	m = openDelete(t, m, "part")
	text := joined(m.Render())
	for _, want := range []string{"Delete cluster 'part'?", destroyed3, stopSentence, "Cluster name"} {
		if !strings.Contains(text, want) {
			t.Errorf("the modal does not say %q:\n%s", want, stripped(m.Render()))
		}
	}
}

// Criteria 1 and 5, for every origin: stopping is not offered, and ~/.kube/config is not touched.
func TestTheModalAlwaysSaysStoppingIsNotAvailable(t *testing.T) {
	for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginOther, cluster.OriginUnknown} {
		t.Run(origin.String(), func(t *testing.T) {
			m, _ := deleteBase(t, rowWith("dev", 3, 0, origin))
			m = openDelete(t, m, "dev")
			text := joined(m.Render())
			if !strings.Contains(text, stopSentence) {
				t.Errorf("the modal does not say that stopping is not available, word for word:\n%s", stripped(m.Render()))
			}
			if !strings.Contains(text, "~/.kube/config is not changed") {
				t.Errorf("the modal does not say ~/.kube/config is not changed:\n%s", stripped(m.Render()))
			}
		})
	}
}

// ── The target is frozen ─────────────────────────────────────────────────────

// Criterion 2: a refresh that leaves dev as it was, and a cursor that moves, change nothing of what the
// confirmation will delete. A refresh that changes dev itself, or removes it, is the other half: the
// confirmation then refuses (delete_homonym_test.go), because the name alone no longer proves it is the same
// cluster.
func TestTheTargetIsFrozen(t *testing.T) {
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")

	// The cursor leaves dev (the modal holds the keyboard, so the table is moved directly) and a new list
	// arrives: other rows are new or changed, dev is as it was.
	m.table.Update(testutil.Key("down"))
	rows := []ClusterRow{rowWith("zz", 1, 0, cluster.OriginDevDesk), rowWith("ci", 0, 4, cluster.OriginOther),
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), rowWith("prod", 3, 0, cluster.OriginDevDesk)}
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows}, jobs.ChangedMsg{Context: ctxName})
	if m.deleteModal == nil || m.deleteTarget == nil {
		t.Fatal("a list that arrived closed the confirmation")
	}
	if row, ok := m.table.Selected(); ok && row.Cluster.Name == "dev" {
		t.Fatal("setup: the cursor is still on dev")
	}

	m, start := confirmDeletion(t, m, "dev")
	if got := start.Run.Items[0].Target; got != "cluster:dev" {
		t.Errorf("the deletion is registered on %q, want cluster:dev: the target was frozen when the modal opened", got)
	}
	if start.Run.Label != "dev" || start.Run.Kind != jobs.KindDelete {
		t.Errorf("the run is %s %q", start.Run.Kind, start.Run.Label)
	}
	noDeletionReached(t, fake)
}

func TestTheNameOfAnotherRowDoesNotMatch(t *testing.T) {
	m, _ := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "ci")
	if m.deleteModal.Matches() {
		t.Error("the name of the row below matches the target")
	}
	m = typeText(t, m, "x") // "cix": not a prefix of anything
	m, after := answering(t, m, "enter")
	if len(after) != 0 || m.deleteModal == nil || m.deleteModal.Focus() != components.TypedFocusField {
		t.Errorf("enter on a wrong name did something: %v", after)
	}
	if got, want := m.deleteModal.StateText(), theme.IconWarning+" The cluster name does not match"; got != want {
		t.Errorf("StateText() = %q, want %q", got, want)
	}
}

// ── Confirming and cancelling ────────────────────────────────────────────────

func TestConfirmingStartsOneQueuedDeletion(t *testing.T) {
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "dev")

	m, first := answering(t, m, "enter")
	if len(first) != 0 {
		t.Fatalf("the first enter, in the field, confirmed: %v", first)
	}
	if m.deleteModal == nil || m.deleteModal.Focus() != components.TypedFocusAction {
		t.Fatal("the first enter did not move the focus to the action")
	}
	if fake.DeleteCalls() != 0 {
		t.Fatal("the backend was reached by the first enter")
	}

	m, after := answering(t, m, "enter")
	start, ok := firstOf[jobs.StartMsg](after)
	if !ok {
		t.Fatalf("the second enter registered no deletion: %v", after)
	}
	run := start.Run
	if run.Kind != jobs.KindDelete || run.Label != "dev" || len(run.Items) != 1 || run.Items[0].Target != "cluster:dev" || run.Items[0].State != jobs.ItemQueued {
		t.Errorf("run = %+v, want one queued delete of cluster:dev", run)
	}
	if m.deleteModal != nil || m.deleteTarget != nil {
		t.Error("the confirmation is still open after Delete")
	}
	if m.InEditMode() {
		t.Error("the view keeps the keyboard after the confirmation closed")
	}
	if !m.deleting["dev"] {
		t.Error("the name is not held by the view once the deletion is registered")
	}
	if fake.DeleteCalls() != 0 {
		t.Error("Delete was called in Update (Rule 110)")
	}
	if m.footer.IsSet() {
		t.Errorf("the confirmation posted %q: the line of the footer is derived once the router admitted the run", m.footer.Text())
	}
	if len(after) != 1 {
		t.Errorf("the confirmation produced %d messages, want only the registration: %v", len(after), after)
	}
}

func TestEscAndCancelDeleteNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []string // after the name was typed
	}{
		{"esc in the field", []string{"esc"}},
		{"esc on the action", []string{"enter", "esc"}},
		{"esc on Cancel", []string{"down", "down", "esc"}},
		{"enter on Cancel", []string{"down", "down", "enter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			m, fake := deleteBase(t, deleteRows()...)
			m = openDelete(t, m, "dev")
			m = typeText(t, m, "dev")
			m, after := answering(t, m, tc.keys...)
			if _, ok := firstOf[jobs.StartMsg](after); ok {
				t.Error("a deletion was registered")
			}
			if m.deleteModal != nil || m.deleteTarget != nil {
				t.Error("the confirmation is still open")
			}
			if len(m.deleting) != 0 || m.footer.IsSet() {
				t.Errorf("deleting = %v, footer %q after a cancel", m.deleting, m.footer.Text())
			}
			noDeletionReached(t, fake)
		})
	}
	t.Run("esc with nothing typed", func(t *testing.T) {
		m, fake := deleteBase(t, deleteRows()...)
		m = openDelete(t, m, "ci")
		m, after := answering(t, m, "esc")
		if m.deleteModal != nil || len(after) != 0 {
			t.Errorf("esc left the confirmation open or did something: %v", after)
		}
		noDeletionReached(t, fake)
	})
}

// R7: the confirmation reads the availability again on the frozen target. Whatever stands in the way now
// is said at Warn, the modal closes, and nothing starts.
func TestTheConfirmationReadsTheAvailabilityAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, m Model) Model
		want   string
	}{
		{"a creation of the same name started meanwhile", func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			id := reg.provision(ctxName, "dev")
			reg.start(id, "dev")
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
		}, reasonBeingCreated},
		{"the prerequisites block now", func(t *testing.T, m Model) Model {
			return feed(t, m, answerOf(fakeBackend(), prereqOn(cluster.PlatformDarwin)))
		}, cluster.ReasonPlatform},
		{"the backend is gone", func(t *testing.T, m Model) Model {
			m.backend = nil
			return m
		}, reasonDetecting},
		{"its deletion was queued by another view", func(t *testing.T, m Model) Model {
			reg := newRegistryAt(startAt)
			reg.deletion("elsewhere", "dev")
			return feed(t, m, jobs.ChangedMsg{Context: ctxName}, reg.changed(ctxName))
		}, reasonBeingDeleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			m, fake := deleteBase(t, deleteRows()...)
			m = openDelete(t, m, "dev")
			m = tc.change(t, m)
			if m.deleteModal == nil {
				t.Fatal("setup: the confirmation closed by itself: the target is frozen, the refusal comes with the answer")
			}
			m = typeText(t, m, "dev")
			m, after := answering(t, m, "enter", "enter")
			if _, ok := firstOf[jobs.StartMsg](after); ok {
				t.Error("a deletion was registered")
			}
			if m.deleteModal != nil || m.deleteTarget != nil {
				t.Error("the confirmation is still open")
			}
			if got := m.footer.Text(); got != tc.want || m.footer.Level() != components.LevelWarning {
				t.Errorf("the footer says %q at level %v, want %q at Warn", got, m.footer.Level(), tc.want)
			}
			noDeletionReached(t, fake)
		})
	}
}

// An answer is only taken when the modal is open and the name is the frozen one.
func TestAStaleOrMismatchedYesIsDropped(t *testing.T) {
	useLane(t)
	t.Run("no modal", func(t *testing.T) {
		m, fake := deleteBase(t, deleteRows()...)
		for _, typed := range []string{"dev", ""} { // an empty one must not become the zero name of a deletion
			next, cmd := step(t, m, components.TypedConfirmModalYesMsg{Typed: typed})
			if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); ok || next.footer.IsSet() || len(next.deleting) != 0 {
				t.Errorf("a Yes carrying %q with no confirmation open started something (footer %q)", typed, next.footer.Text())
			}
		}
		noDeletionReached(t, fake)
	})
	t.Run("another name than the frozen one", func(t *testing.T) {
		m, fake := deleteBase(t, deleteRows()...)
		m = openDelete(t, m, "dev")
		next, cmd := step(t, m, components.TypedConfirmModalYesMsg{Typed: "ci"})
		if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); ok || len(next.deleting) != 0 {
			t.Error("a Yes carrying another name registered a deletion")
		}
		if next.deleteModal == nil {
			t.Error("a mismatched Yes closed the confirmation of dev")
		}
		noDeletionReached(t, fake)
	})
	t.Run("a Yes that is not the typed name even when it names a listed row", func(t *testing.T) {
		m, _ := deleteBase(t, deleteRows()...)
		m = openDelete(t, m, "dev")
		next, cmd := step(t, m, components.TypedConfirmModalYesMsg{Typed: "DEV"})
		if _, ok := firstOf[jobs.StartMsg](quickMsgs(cmd)); ok || len(next.deleting) != 0 {
			t.Error("a Yes with the wrong case registered a deletion: the comparison is byte for byte")
		}
	})
}

// ── The keyboard ─────────────────────────────────────────────────────────────

func TestTheModalHasTheKeyboard(t *testing.T) {
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	if !m.InEditMode() {
		t.Fatal("InEditMode() is false while the confirmation is open: a letter would be taken as a key of the router")
	}
	before := fake.ListCalls()
	m = typeText(t, m, "q?DNY/")
	if got := m.deleteModal.Typed(); got != "q?DNY/" {
		t.Errorf("Typed() = %q, want every letter typed as text", got)
	}
	if m.deleteModal == nil || m.footer.IsSet() {
		t.Error("a letter did something: the confirmation closed or the footer spoke")
	}
	m, cmd := press(t, m, "ctrl+r")
	for _, msg := range quickMsgs(cmd) {
		if _, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok {
			t.Error("ctrl+r asked the router for a detection while the confirmation is open")
		}
	}
	if fake.ListCalls() != before {
		t.Error("ctrl+r read the list while the confirmation is open")
	}
	m = feed(t, m, testutil.Key("backspace"), testutil.Key("backspace"), testutil.Key("backspace"), testutil.Key("backspace"),
		testutil.Key("backspace"), testutil.Key("backspace"))
	m = feed(t, m, testutil.Paste("dev\n"))
	if got := m.deleteModal.Typed(); got != "dev" || !m.deleteModal.Matches() {
		t.Errorf("after a paste of dev and a newline Typed() = %q (Matches %v), want dev", got, m.deleteModal.Matches())
	}
	if m.footer.IsSet() {
		t.Errorf("a paste said %q: a paste is text, never a key (Rule 111)", m.footer.Text())
	}
}

// ── The header follows the focus (Rule 130) ──────────────────────────────────

func TestTheHeaderFollowsTheFocus(t *testing.T) {
	type want struct {
		enter         string
		enterDisabled bool
		chooseOff     bool
	}
	find := func(m Model, key string) (string, bool) {
		for _, s := range m.GetShortcuts() {
			if s.Key == key {
				return s.Description, s.Disabled
			}
		}
		t.Fatalf("the header has no %q: %v", key, testutil.ShortcutKeys(m.GetShortcuts()))
		return "", false
	}
	base, _ := deleteBase(t, deleteRows()...)
	for _, tc := range []struct {
		name string
		keys []string
		typ  string
		want want
	}{
		{"field, wrong name", nil, "de", want{"Continue", true, true}},
		{"field, right name", nil, "dev", want{"Continue", false, true}},
		{"the action", []string{"enter"}, "dev", want{"Delete", false, false}},
		{"Cancel", []string{"down", "down"}, "dev", want{"Cancel", false, false}},
		// Review finding (Rule 130): from Cancel with a name that does not match, ← and → do nothing (the action
		// is not a stop), so the header greys them.
		{"Cancel, wrong name", []string{"down"}, "de", want{"Cancel", false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := openDelete(t, base, "dev")
			m = typeText(t, m, tc.typ)
			m, _ = answering(t, m, tc.keys...)
			desc, off := find(m, "enter")
			if desc != tc.want.enter || off != tc.want.enterDisabled {
				t.Errorf("enter is %q (disabled %v), want %q (disabled %v)", desc, off, tc.want.enter, tc.want.enterDisabled)
			}
			if desc, off := find(m, "esc"); desc != "Cancel" || off {
				t.Errorf("esc is %q (disabled %v), want Cancel, available at every stop", desc, off)
			}
			if desc, off := find(m, "←→"); desc != "Choose" || off != tc.want.chooseOff {
				t.Errorf("←→ is %q (disabled %v), want Choose (disabled %v)", desc, off, tc.want.chooseOff)
			}
			if got, wantKeys := strings.Join(testutil.ShortcutKeys(m.GetShortcuts()), ","), "enter,esc,←→"; got != wantKeys {
				t.Errorf("the keys are %q, want %q: the set never changes from one stop to another, and ↑↓ is not shown (Rule 138)", got, wantKeys)
			}
			for _, s := range m.GetShortcuts() {
				if s.Description == "" || s.Description[0] < 'A' || s.Description[0] > 'Z' {
					t.Errorf("the description %q does not start with a capital (Rule 137)", s.Description)
				}
			}
		})
	}
}

// ── Size ─────────────────────────────────────────────────────────────────────

var hiddenLines = regexp.MustCompile(`\d+ lines? hidden — enlarge the terminal`)

// Rule 138 of the review (D10): at 80x24 the router gives the view 12 lines and 80 columns, and the
// viewport cuts what is taller. The buttons, the field and the name must be inside the frame.
func TestTheModalFitsAt80x24(t *testing.T) {
	for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginUnknown, cluster.OriginOther} {
		for _, name := range []string{"dev", longName(cluster.MaxNameLength)} {
			t.Run(origin.String()+" "+strconv.Itoa(len(name)), func(t *testing.T) {
				m, _ := deleteBase(t, rowWith(name, 3, 0, origin))
				m = openDelete(t, m, name)
				m = feed(t, m, testutil.Resize(80, 12))

				frame := m.Render()
				if h := lipgloss.Height(frame); h > 12 {
					t.Errorf("the frame is %d lines high, the router gives 12:\n%s", h, stripped(frame))
				}
				for i, line := range strings.Split(frame, "\n") {
					if w := lineWidth(line); w > 78 {
						t.Errorf("line %d is %d cells wide, the usable width is 78", i, w)
					}
				}
				text := joined(frame)
				for _, want := range []string{"Delete cluster '" + name + "'?", "Cluster name", modalHint, "Delete", "Cancel", stopSentence} {
					if !strings.Contains(text, want) {
						t.Errorf("the frame does not say %q:\n%s", want, stripped(frame))
					}
				}
				if hiddenLines.MatchString(text) {
					t.Errorf("something was hidden although 80x24 must hold the whole question:\n%s", stripped(frame))
				}
			})
		}
	}
}

func TestTheModalBreathesWhenThereIsRoom(t *testing.T) {
	for _, size := range [][2]int{{120, 28}, {200, 38}} {
		t.Run(strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1]), func(t *testing.T) {
			m, _ := deleteBase(t, deleteRows()...)
			m = openDelete(t, m, "dev")
			m = feed(t, m, testutil.Resize(size[0], size[1]))
			block := modalBlock(m.Render())
			if len(block) < 5 {
				t.Fatalf("no modal in the frame:\n%s", stripped(m.Render()))
			}
			if inside(block[1]) != "" {
				t.Errorf("no margin above the title: %q", block[1])
			}
			if !strings.Contains(block[2], "Delete cluster 'dev'?") || inside(block[3]) != "" {
				t.Errorf("no blank line after the title:\n%s", strings.Join(block, "\n"))
			}
			// border 2, margins 2, title, four paragraphs lines (1 + 2 + 1), the blanks between them, the
			// blank before the field, the field, the state line, the blank before the buttons, the buttons.
			if got := len(block); got != 17 {
				t.Errorf("the modal is %d lines high at %dx%d, want its normal layout of 17:\n%s", got, size[0], size[1], strings.Join(block, "\n"))
			}
		})
	}
}

// While the confirmation is open the footer has two lines (the blank one and the message), whatever filter
// was active: the router lays the view out again when the height of the footer changes.
func TestTheFooterIsTwoLinesWhileTheModalIsOpen(t *testing.T) {
	m, _ := deleteBase(t, deleteRows()...)
	m, _ = press(t, m, "/")
	m = typeText(t, m, "de")
	m, _ = press(t, m, "enter")
	if m.InEditMode() {
		t.Fatal("setup: the filter still has the keyboard")
	}
	if got := m.GetFooterHeight(); got != 4 {
		t.Fatalf("setup: the footer is %d lines with a filter shown, want 4", got)
	}
	m = openDelete(t, m, "dev")
	if got := m.GetFooterHeight(); got != 2 {
		t.Errorf("GetFooterHeight() = %d while the confirmation is open, want 2", got)
	}
	footer := stripped(m.RenderFooter(120))
	if lines := strings.Split(footer, "\n"); len(lines) != 2 {
		t.Errorf("RenderFooter has %d lines, want 2:\n%s", len(lines), footer)
	}
	if strings.Contains(footer, "│") {
		t.Errorf("the filter bar is drawn under the confirmation:\n%s", footer)
	}
	m, _ = answering(t, m, "esc")
	if got := m.GetFooterHeight(); got != 4 {
		t.Errorf("GetFooterHeight() = %d after the confirmation closed, want 4 again", got)
	}
}

// A name of 128 characters exists only for a cluster the tool reports (DevDesk creates 49 at most). At 80x24
// the last paragraphs give way, a line says so, and the field and the buttons stay in the frame.
func TestALongOtherNameKeepsTheButtons(t *testing.T) {
	name := longName(128)
	m, _ := deleteBase(t, rowWith(name, 3, 0, cluster.OriginOther))
	m = openDelete(t, m, name)
	m = feed(t, m, testutil.Resize(80, 12))

	frame := m.Render()
	if h := lipgloss.Height(frame); h > 12 {
		t.Errorf("the frame is %d lines high:\n%s", h, stripped(frame))
	}
	text := joined(frame)
	for _, want := range []string{"Cluster name", modalHint, "Delete", "Cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q left the frame:\n%s", want, stripped(frame))
		}
	}
	if !strings.Contains(squashed(frame), "Deletecluster'"+name+"'?") {
		t.Errorf("the name was cut:\n%s", stripped(frame))
	}
	if !hiddenLines.MatchString(text) {
		t.Errorf("paragraphs were dropped without a line that says so:\n%s", stripped(frame))
	}
	for i, line := range strings.Split(frame, "\n") {
		if w := lineWidth(line); w > 78 {
			t.Errorf("line %d is %d cells wide", i, w)
		}
	}
}

// ── R18: the failure that was on screen is read when the confirmation opens ──

func TestOpeningTheModalReadsAShownFailure(t *testing.T) {
	m, _ := deleteBase(t, deleteRows()...)
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName})
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{deleteFailure(7, "prod", ctxName)}})
	if st := m.status(); !strings.Contains(st.Text, "Failed to delete cluster 'prod'") {
		t.Fatalf("setup: status() = %q, want the failure said", st.Text)
	}

	m = openDelete(t, m, "dev")
	if _, unread := m.unreadFailure(); unread {
		t.Error("the failure is still unread after the user pressed a key that showed it")
	}
	m, _ = answering(t, m, "esc")
	if st := m.status(); strings.Contains(st.Text, "Failed to delete") {
		t.Errorf("status() = %q after the confirmation closed: the failure came back", st.Text)
	}
}

// ── Without colour, in the reading order (D1, D5, D7) ────────────────────────

// states drives a fresh confirmation of dev to each of the seven states of the line above the buttons.
func deleteStates(t *testing.T, base Model) []struct {
	name string
	m    Model
	text string
} {
	t.Helper()
	var out []struct {
		name string
		m    Model
		text string
	}
	for _, s := range []struct {
		name string
		typ  string
		keys []string
		text string
	}{
		{"hint", "", nil, modalHint},
		{"match", "dev", nil, theme.IconOK + " The cluster name matches — press enter to go to Delete"},
		{"case", "Dev", nil, theme.IconWarning + " The cluster name does not match — check the case"},
		{"spaces", "dev ", nil, theme.IconWarning + " The cluster name does not match — remove the spaces around it"},
		{"mismatch", "dex", nil, theme.IconWarning + " The cluster name does not match"},
		{"action", "dev", []string{"enter"}, theme.IconWarning + " " + modalActionNote},
		{"cancel", "dev", []string{"down", "down"}, modalCancelNote},
	} {
		m := openDelete(t, base, "dev")
		m = typeText(t, m, s.typ)
		m, _ = answering(t, m, s.keys...)
		out = append(out, struct {
			name string
			m    Model
			text string
		}{s.name, m, s.text})
	}
	return out
}

func TestTheModalSaysEverythingWithoutColour(t *testing.T) {
	base, _ := deleteBase(t, deleteRows()...)
	for _, s := range deleteStates(t, base) {
		t.Run(s.name, func(t *testing.T) {
			if !strings.Contains(joined(s.m.Render()), s.text) {
				t.Errorf("the screen does not say %q:\n%s", s.text, stripped(s.m.Render()))
			}
			if !strings.Contains(stripped(s.m.Render()), "Delete") || !strings.Contains(stripped(s.m.Render()), "Cancel") {
				t.Error("a button has no label")
			}
		})
	}
}

func TestTheReadingOrderIsTheFocusOrder(t *testing.T) {
	m, _ := deleteBase(t, rowWith("dev", 3, 0, cluster.OriginOther))
	m = openDelete(t, m, "dev")
	lines := strings.Split(stripped(m.Render()), "\n")
	at := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		t.Fatalf("no line holds %q:\n%s", sub, strings.Join(lines, "\n"))
		return -1
	}
	prev := -1
	for _, sub := range []string{"Delete cluster 'dev'?", "Its 3 nodes", "This cluster was not created", "Stopping a cluster", filesOther, "Cluster name", "Type the cluster name exactly", "Cancel"} {
		i := at(sub)
		if i <= prev {
			t.Errorf("%q is at line %d, not after line %d:\n%s", sub, i, prev, strings.Join(lines, "\n"))
		}
		prev = i
	}
	buttons := lines[at("Cancel")]
	if !strings.Contains(buttons, "Delete") || strings.Index(buttons, "Delete") > strings.Index(buttons, "Cancel") {
		t.Errorf("Delete does not come before Cancel on the line of the buttons: %q", buttons)
	}
}

// Nothing the modal, the footer or the bilan says names the cluster tool: the run-time double of guard G10
// for what is built.
func TestNoTextOfTheDeletionNamesTheTool(t *testing.T) {
	base, _ := deleteBase(t, deleteRows()...)
	for _, s := range deleteStates(t, base) {
		for _, text := range []string{s.m.Render(), s.m.RenderFooter(160), s.m.deleteModal.StateText()} {
			if toolWord.MatchString(ansi.Strip(text)) {
				t.Errorf("%s: %q names the cluster tool", s.name, ansi.Strip(text))
			}
		}
		for _, sc := range s.m.GetShortcuts() {
			if toolWord.MatchString(sc.Key + " " + sc.Description) {
				t.Errorf("%s: the shortcut %q names the cluster tool", s.name, sc.Description)
			}
		}
	}
}
