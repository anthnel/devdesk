package components

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-65b (DEVDESK-883), step B1: the modal that asks for a word to be typed again before a destructive
// action. The plan is .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md, 8.0.3 to 8.0.5 and B1, and the
// review .claude/plans/2026-12-01-oc-65b-ux-review.md (D1 to D10). The component names no domain: every
// sentence that does comes from the caller, so the tests here use the same words the cluster view will.
//
// What the production code must provide for this file to compile (typed_confirm_modal.go):
//
//	type TypedParagraph struct{ Text, Short string }
//	type TypedConfirm struct{ Title string; Body []TypedParagraph; FieldLabel, Expected, Action, ActionNote, CancelNote string }
//	type TypedConfirmFocus int  // TypedFocusField, TypedFocusAction, TypedFocusCancel
//	func NewTypedConfirmModal(TypedConfirm) *TypedConfirmModal
//	func (*TypedConfirmModal) SetSize(width, height int)
//	func (*TypedConfirmModal) Update(tea.Msg) (*TypedConfirmModal, tea.Cmd)
//	func (*TypedConfirmModal) View() string
//	func (*TypedConfirmModal) Matches() bool; Typed() string; Focus() TypedConfirmFocus; StateText() string
//	type TypedConfirmModalYesMsg struct{ Typed string }; type TypedConfirmModalNoMsg struct{}
//
// What "no answer" means below: the modal produced no TypedConfirmModalYesMsg or TypedConfirmModalNoMsg. A
// typed key may return the blink of the cursor, which waits half a second, so a Cmd is never run to the end:
// it runs in a goroutine and only the answers it produces are collected.

const (
	typedNote       = "Press enter to delete the cluster — this cannot be undone"
	typedCancelNote = "Nothing will be deleted"
	typedHint       = "Type the cluster name exactly to enable Delete"
)

// typedSample is the confirmation of the cluster view for an origin of `-` (the longest kubeconfig sentence,
// 80 cells, which wraps at 72 and has a one-line short form).
func typedSample() TypedConfirm { return typedSampleFor("dev") }

func typedSampleFor(name string) TypedConfirm {
	return TypedConfirm{
		Title: "Delete cluster '" + name + "'?",
		Body: []TypedParagraph{
			{Text: "Its 3 nodes, the workloads they run and their data are destroyed."},
			{Text: "Stopping a cluster is not available yet: deleting it is the only way to free its resources."},
			{
				Text:  "~/.kube/devdesk-" + name + ".yaml, if any, is deleted too. ~/.kube/config is not changed.",
				Short: "Its kubeconfig, if any, is deleted too. ~/.kube/config is not changed.",
			},
		},
		FieldLabel: "Cluster name", Expected: name, Action: "Delete",
		ActionNote: typedNote, CancelNote: typedCancelNote,
	}
}

// typedRun drives a modal and collects the answers its Cmds produce.
type typedRun struct {
	t  testing.TB
	m  *TypedConfirmModal
	ch chan tea.Msg
}

func newTypedRun(t testing.TB, c TypedConfirm, width, height int) *typedRun {
	t.Helper()
	m := NewTypedConfirmModal(c)
	m.SetSize(width, height)
	return &typedRun{t: t, m: m, ch: make(chan tea.Msg, 256)}
}

func openTyped(t testing.TB) *typedRun { return newTypedRun(t, typedSample(), 78, 40) }

func (r *typedRun) launch(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				r.launch(c)
			}
		case TypedConfirmModalYesMsg, TypedConfirmModalNoMsg:
			r.ch <- msg
		}
	}()
}

func (r *typedRun) do(msgs ...tea.Msg) *typedRun {
	for _, msg := range msgs {
		m, cmd := r.m.Update(msg)
		r.m = m
		r.launch(cmd)
	}
	return r
}

func (r *typedRun) key(names ...string) *typedRun {
	for _, n := range names {
		r.do(testutil.Key(n))
	}
	return r
}

func (r *typedRun) typ(s string) *typedRun { return r.do(testutil.Type(s)...) }

func (r *typedRun) paste(s string) *typedRun { return r.do(testutil.Paste(s)) }

// answers returns what the keys sent so far produced, after a short settle (an answer is built at once).
func (r *typedRun) answers() []tea.Msg {
	time.Sleep(3 * time.Millisecond)
	var out []tea.Msg
	for {
		select {
		case msg := <-r.ch:
			out = append(out, msg)
		default:
			return out
		}
	}
}

// answer waits for one answer, up to a second.
func (r *typedRun) answer() tea.Msg {
	r.t.Helper()
	select {
	case msg := <-r.ch:
		return msg
	case <-time.After(time.Second):
		r.t.Fatal("the modal produced no answer")
		return nil
	}
}

func (r *typedRun) view() string { return ansi.Strip(r.m.View()) }

// joined reads a sentence the modal folded over several lines: the borders go, every line is trimmed and
// the non-empty ones are joined by one space.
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

// squashed is joined without any space: a name folded in the middle of a word reads whole.
func squashed(view string) string { return strings.ReplaceAll(joined(view), " ", "") }

// contentLines are the lines between the borders, trimmed of the border and the margin.
func contentLines(view string) []string {
	lines := strings.Split(ansi.Strip(view), "\n")
	var out []string
	for i := 1; i < len(lines)-1; i++ {
		l := strings.TrimPrefix(lines[i], "│")
		l = strings.TrimSuffix(l, "│")
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

func typedLineIndex(lines []string, sub string) int {
	for i, l := range lines {
		if strings.Contains(l, sub) {
			return i
		}
	}
	return -1
}

func viewHeight(view string) int { return len(strings.Split(strings.TrimRight(view, "\n"), "\n")) }

// ── The state line ───────────────────────────────────────────────────────────

func typedStateFor(typed string) string {
	switch typed {
	case "", "d", "de":
		return typedHint
	case "dev":
		return theme.IconOK + " The cluster name matches — press enter to go to Delete"
	case "Dev", "DEV", "DE", "dE", "D":
		return theme.IconWarning + " The cluster name does not match — check the case"
	case "dev ", " dev", "dev  ":
		return theme.IconWarning + " The cluster name does not match — remove the spaces around it"
	}
	return theme.IconWarning + " The cluster name does not match"
}

func TestItOpensInTheFieldWithTheActionDisabled(t *testing.T) {
	r := openTyped(t)
	if r.m.Focus() != TypedFocusField {
		t.Errorf("Focus() = %v, want the field", r.m.Focus())
	}
	if r.m.Matches() || r.m.Typed() != "" {
		t.Errorf("Matches() = %v, Typed() = %q on a new modal", r.m.Matches(), r.m.Typed())
	}
	view := r.m.View()
	text := joined(view)
	c := typedSample()
	prev := -1
	for _, want := range []string{c.Title, c.Body[0].Text, c.Body[1].Text, c.Body[2].Text, "Cluster name", typedHint} {
		at := strings.Index(text, want)
		if at < 0 {
			t.Fatalf("the modal does not say %q:\n%s", want, ansi.Strip(view))
		}
		if at <= prev {
			t.Errorf("%q is out of reading order (at %d, after %d):\n%s", want, at, prev, ansi.Strip(view))
		}
		prev = at
	}
	after := text[strings.Index(text, typedHint)+len(typedHint):]
	if d, c := strings.Index(after, "Delete"), strings.Index(after, "Cancel"); d < 0 || c < 0 || d > c {
		t.Errorf("the buttons are not Delete then Cancel after the state line: %q", after)
	}
	if want := theme.RenderButton("Delete", false, "disabled"); !strings.Contains(view, want) {
		t.Errorf("the action is not drawn disabled while nothing matches (want %q)", want)
	}
	if strings.Contains(view, theme.RenderButton("Delete", false, "danger")) {
		t.Error("the action is drawn as live while nothing matches")
	}
}

func TestTheStateLineFollowsTheField(t *testing.T) {
	for _, typed := range []string{"", "d", "de", "dev", "Dev", "DEV", "DE", "dE", "dev ", " dev", "dev  ", "dex", "dev2", "prod", "DEV ", " "} {
		t.Run(strconv.Quote(typed), func(t *testing.T) {
			r := openTyped(t).typ(typed)
			want := typedStateFor(typed)
			if got := r.m.StateText(); got != want {
				t.Errorf("StateText() = %q, want %q", got, want)
			}
			if !strings.Contains(joined(r.m.View()), want) {
				t.Errorf("the view does not say %q:\n%s", want, r.view())
			}
			if r.m.Matches() != (typed == "dev") {
				t.Errorf("Matches() = %v for %q", r.m.Matches(), typed)
			}
			if typed == "dev" && !strings.HasPrefix(r.m.StateText(), theme.IconOK) {
				t.Error("a match carries no mark: the colour would be its only carrier")
			}
			if strings.HasPrefix(want, theme.IconWarning) && !strings.HasPrefix(r.m.StateText(), theme.IconWarning) {
				t.Error("a mismatch carries no mark: the colour would be its only carrier")
			}
		})
	}
}

func TestTheStateLineFollowsTheFocus(t *testing.T) {
	r := openTyped(t).typ("dev").key("enter")
	if r.m.Focus() != TypedFocusAction {
		t.Fatalf("focus = %v after enter on a match, want the action", r.m.Focus())
	}
	if got, want := r.m.StateText(), theme.IconWarning+" "+typedNote; got != want {
		t.Errorf("StateText() on the action = %q, want %q", got, want)
	}
	if !strings.Contains(joined(r.m.View()), typedNote) {
		t.Errorf("the view does not say the last warning:\n%s", r.view())
	}
	r.key("down")
	if got := r.m.StateText(); got != typedCancelNote {
		t.Errorf("StateText() on Cancel (name right) = %q, want %q", got, typedCancelNote)
	}
	wrong := openTyped(t).typ("dex").key("down")
	if wrong.m.Focus() != TypedFocusCancel {
		t.Fatalf("focus = %v, want Cancel", wrong.m.Focus())
	}
	if got := wrong.m.StateText(); got != typedCancelNote {
		t.Errorf("StateText() on Cancel (name wrong) = %q, want %q", got, typedCancelNote)
	}
}

func TestEnterInTheFieldNeverConfirms(t *testing.T) {
	r := openTyped(t).typ("dex")
	before := r.m.StateText()
	r.key("enter")
	if got := r.answers(); len(got) != 0 {
		t.Errorf("enter on a wrong name answered %v", got)
	}
	if r.m.Focus() != TypedFocusField || r.m.StateText() != before {
		t.Errorf("enter on a wrong name moved the focus to %v or changed the line to %q", r.m.Focus(), r.m.StateText())
	}

	r = openTyped(t).typ("dev").key("enter")
	if got := r.answers(); len(got) != 0 {
		t.Fatalf("enter in the field of a matching name answered %v: it only moves to the action", got)
	}
	if r.m.Focus() != TypedFocusAction {
		t.Fatalf("focus = %v, want the action", r.m.Focus())
	}
	if want := theme.RenderButton("Delete", true, "danger"); !strings.Contains(r.m.View(), want) {
		t.Errorf("the focused action is not drawn as a focused danger button (want %q)", want)
	}
	r.key("enter")
	if got := r.answer(); got != (TypedConfirmModalYesMsg{Typed: "dev"}) {
		t.Errorf("enter on the action answered %#v, want Yes with the typed name", got)
	}
}

func TestDownGoesToTheNextActiveStop(t *testing.T) {
	type step struct {
		key  string
		want TypedConfirmFocus
	}
	const F, A, C = TypedFocusField, TypedFocusAction, TypedFocusCancel
	for _, tc := range []struct {
		name  string
		typed string
		steps []step
	}{
		{"a wrong name skips the action", "de", []step{{"down", C}, {"up", F}, {"down", C}, {"left", C}, {"right", C}, {"down", C}, {"up", F}, {"up", F}}},
		{"a right name walks field, action, Cancel", "dev", []step{
			{"down", A}, {"down", C}, {"down", C}, {"up", A}, {"up", F}, {"up", F},
			{"down", A}, {"left", A}, {"right", C}, {"right", C}, {"left", A}, {"left", A},
		}},
		{"the arrows reach Cancel from the action only", "dev", []step{{"down", A}, {"right", C}, {"left", A}, {"up", F}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openTyped(t).typ(tc.typed)
			for i, s := range tc.steps {
				r.key(s.key)
				if r.m.Focus() != s.want {
					t.Fatalf("step %d (%s): focus = %v, want %v", i, s.key, r.m.Focus(), s.want)
				}
			}
			if got := r.answers(); len(got) != 0 {
				t.Errorf("moving answered %v", got)
			}
		})
	}

	t.Run("left and right in the field are the text cursor", func(t *testing.T) {
		r := openTyped(t).typ("dv").key("left").typ("e")
		if r.m.Typed() != "dev" || r.m.Focus() != TypedFocusField {
			t.Errorf("Typed() = %q, focus %v: the arrows must move the cursor of the field", r.m.Typed(), r.m.Focus())
		}
		r.key("right", "right")
		if r.m.Focus() != TypedFocusField {
			t.Errorf("right in the field moved the focus to %v", r.m.Focus())
		}
	})

	t.Run("tab and shift+tab do nothing at any stop (Rule 135)", func(t *testing.T) {
		r := openTyped(t).typ("dev")
		for _, stop := range []TypedConfirmFocus{F, A, C} {
			for _, k := range []string{"tab", "shift+tab"} {
				r.key(k)
				if r.m.Focus() != stop || r.m.Typed() != "dev" {
					t.Fatalf("%s at stop %v moved the focus to %v or changed the text to %q", k, stop, r.m.Focus(), r.m.Typed())
				}
			}
			r.key("down")
		}
		if got := r.answers(); len(got) != 0 {
			t.Errorf("tab answered %v", got)
		}
	})
}

func TestEscAndCancelAnswerNo(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []string
	}{
		{"esc in the field", []string{"esc"}},
		{"esc on the action", []string{"down", "esc"}},
		{"esc on Cancel", []string{"down", "down", "esc"}},
		{"enter on Cancel", []string{"down", "down", "enter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openTyped(t).typ("dev")
			r.key(tc.keys...)
			if got := r.answer(); got != (TypedConfirmModalNoMsg{}) {
				t.Errorf("answered %#v, want No", got)
			}
		})
	}
	t.Run("enter on Cancel with a wrong name", func(t *testing.T) {
		r := openTyped(t).typ("dex").key("down", "enter")
		if got := r.answer(); got != (TypedConfirmModalNoMsg{}) {
			t.Errorf("answered %#v, want No", got)
		}
	})
	t.Run("esc with nothing typed", func(t *testing.T) {
		if got := openTyped(t).key("esc").answer(); got != (TypedConfirmModalNoMsg{}) {
			t.Errorf("answered %#v, want No", got)
		}
	})
}

func TestNoLetterAnswers(t *testing.T) {
	const letters = "yYnq?DN/"
	r := openTyped(t).typ(letters)
	if r.m.Typed() != letters {
		t.Errorf("Typed() = %q, want every letter typed as text", r.m.Typed())
	}
	if got := r.answers(); len(got) != 0 {
		t.Errorf("a letter in the field answered %v", got)
	}
	for _, stop := range []struct {
		name string
		keys []string
		want TypedConfirmFocus
	}{{"the action", []string{"down"}, TypedFocusAction}, {"Cancel", []string{"down", "down"}, TypedFocusCancel}} {
		t.Run(stop.name, func(t *testing.T) {
			r := openTyped(t).typ("dev").key(stop.keys...)
			state := r.m.StateText()
			r.typ(letters)
			if r.m.Typed() != "dev" || r.m.Focus() != stop.want || r.m.StateText() != state {
				t.Errorf("letters on %s changed Typed() to %q, the focus to %v or the line to %q", stop.name, r.m.Typed(), r.m.Focus(), r.m.StateText())
			}
			if got := r.answers(); len(got) != 0 {
				t.Errorf("a letter on %s answered %v: nothing answers but enter and esc", stop.name, got)
			}
		})
	}
}

func TestAPasteIsTrimmedAtItsEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pastes []string
		want   string
		match  bool
	}{
		{"a name and its newline", []string{"dev\n"}, "dev", true},
		{"a name between spaces", []string{"  dev  "}, "dev", true},
		{"a name with a carriage return and tabs", []string{"\tdev\r\n"}, "dev", true},
		{"a newline inside is a space", []string{"d\nev"}, "d ev", false},
		{"two pastes", []string{"de", "v\n"}, "dev", true},
		{"only a newline", []string{"\n"}, "", false},
		{"only spaces", []string{"   "}, "", false},
		{"nothing to add after the trim", []string{"de", "\n"}, "de", false},
		{"a paste that is too long stops at the limit", []string{strings.Repeat("a", 200)}, strings.Repeat("a", 128), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openTyped(t)
			for _, p := range tc.pastes {
				r.paste(p)
			}
			if r.m.Typed() != tc.want || r.m.Matches() != tc.match {
				t.Errorf("Typed() = %q (Matches %v), want %q (Matches %v)", r.m.Typed(), r.m.Matches(), tc.want, tc.match)
			}
			if got := r.answers(); len(got) != 0 {
				t.Errorf("a paste answered %v: a paste is text, never a key", got)
			}
		})
	}

	t.Run("what is typed is never trimmed", func(t *testing.T) {
		r := openTyped(t).typ("dev ")
		if r.m.Typed() != "dev " || r.m.Matches() {
			t.Errorf("Typed() = %q, Matches() = %v: the field itself is compared byte for byte", r.m.Typed(), r.m.Matches())
		}
	})
	t.Run("a paste with the focus on a button is ignored", func(t *testing.T) {
		r := openTyped(t).typ("dev").key("enter").paste("x")
		if r.m.Typed() != "dev" || r.m.Focus() != TypedFocusAction {
			t.Errorf("Typed() = %q, focus %v after a paste on the action", r.m.Typed(), r.m.Focus())
		}
		r.key("down").paste("x")
		if r.m.Typed() != "dev" {
			t.Errorf("Typed() = %q after a paste on Cancel", r.m.Typed())
		}
	})
}

func TestAnEmptyExpectedNeverEnables(t *testing.T) {
	c := typedSample()
	c.Expected = ""
	r := newTypedRun(t, c, 78, 40)
	if r.m.Matches() {
		t.Error("an empty field matches an empty expected word")
	}
	r.key("enter")
	if got := r.answers(); len(got) != 0 || r.m.Focus() != TypedFocusField {
		t.Errorf("enter on an empty field with no expected word answered %v, focus %v", got, r.m.Focus())
	}
	r.key("down")
	if r.m.Focus() != TypedFocusCancel {
		t.Errorf("down went to %v, want Cancel: the action is never active", r.m.Focus())
	}
	r.key("up", "enter")
	r.key("enter")
	if got := r.answers(); len(got) != 0 {
		t.Errorf("answered %v with no expected word", got)
	}
}

// Every short sequence of moves and enters, from a name that does not match, never answers Yes; and from
// any start, a Yes carries exactly the expected word. A Cmd that blinks the cursor waits half a second, so a
// sequence costs a few milliseconds of settling: the depth is 4 over the keys that move the focus and 3 over
// the others, which still reaches the shortest path to a Yes (a letter, enter, enter).
func TestYesNeedsAMatch(t *testing.T) {
	sequences := func(keys []string, depth int) [][]string {
		var out [][]string
		var grow func(prefix []string)
		grow = func(prefix []string) {
			if len(prefix) > 0 {
				out = append(out, append([]string(nil), prefix...))
			}
			if len(prefix) == depth {
				return
			}
			for _, k := range keys {
				grow(append(prefix, k))
			}
		}
		grow(nil)
		return out
	}
	// From "de", none of these can ever make the name match.
	for _, seq := range append(sequences([]string{"down", "up", "enter"}, 4), sequences([]string{"down", "up", "left", "right", "enter"}, 3)...) {
		r := openTyped(t).typ("de")
		r.key(seq...)
		for _, a := range r.answers() {
			if yes, ok := a.(TypedConfirmModalYesMsg); ok {
				t.Fatalf("keys %v answered Yes %#v from a field holding %q", seq, yes, "de")
			}
		}
	}
	// Editing the field can make it match: whenever a Yes comes, it carries the expected word.
	for _, seq := range sequences([]string{"down", "enter", "backspace", "v", "x"}, 3) {
		r := openTyped(t).typ("de")
		r.key(seq...)
		for _, a := range r.answers() {
			if yes, ok := a.(TypedConfirmModalYesMsg); ok && yes.Typed != "dev" {
				t.Fatalf("keys %v answered Yes with %q, want the expected word only", seq, yes.Typed)
			}
		}
	}
}

// ── Size ─────────────────────────────────────────────────────────────────────

func TestTheModalFitsItsZone(t *testing.T) {
	long := strings.Repeat("a", 49)
	for _, zone := range [][2]int{{78, 12}, {78, 10}, {118, 28}, {198, 38}} {
		for _, name := range []string{"dev", long} {
			t.Run(strconv.Itoa(zone[0])+"x"+strconv.Itoa(zone[1])+" "+strconv.Itoa(len(name)), func(t *testing.T) {
				r := newTypedRun(t, typedSampleFor(name), zone[0], zone[1])
				view := r.m.View()
				if h := viewHeight(view); h > zone[1] {
					t.Errorf("the modal is %d lines high in a zone of %d: its buttons would be cut off\n%s", h, zone[1], ansi.Strip(view))
				}
				wantWidth := min(zone[0], 78)
				for i, line := range strings.Split(view, "\n") {
					if w := ansi.StringWidth(line); w != wantWidth {
						t.Errorf("line %d is %d cells wide, want %d (min(zone, 78))", i, w, wantWidth)
					}
				}
				if !strings.Contains(joined(view), "Delete cluster '"+name+"'?") {
					t.Errorf("the title is not whole:\n%s", ansi.Strip(view))
				}
				var lines []string // the lines that say something: the blanks of the layout are not the point here
				for _, l := range contentLines(view) {
					if l != "" {
						lines = append(lines, l)
					}
				}
				if len(lines) < 3 {
					t.Fatalf("too few lines:\n%s", ansi.Strip(view))
				}
				last3 := lines[len(lines)-3:]
				if !strings.Contains(last3[0], "Cluster name") || !strings.Contains(last3[1], typedHint) ||
					!strings.Contains(last3[2], "Delete") || !strings.Contains(last3[2], "Cancel") {
					t.Errorf("the last three lines are not the field, the state line and the buttons: %q\n%s", last3, ansi.Strip(view))
				}
			})
		}
	}

	t.Run("it breathes when there is room", func(t *testing.T) {
		r := newTypedRun(t, typedSample(), 118, 28)
		lines := strings.Split(r.view(), "\n")
		if len(lines) < 4 {
			t.Fatalf("the modal is only %d lines high:\n%s", len(lines), r.view())
		}
		if strings.TrimSpace(strings.Trim(lines[1], "│")) != "" {
			t.Errorf("no margin above the title at 118x28: %q", lines[1])
		}
		if !strings.Contains(lines[2], "Delete cluster 'dev'?") || strings.TrimSpace(strings.Trim(lines[3], "│")) != "" {
			t.Errorf("no blank line after the title at 118x28:\n%s", r.view())
		}
	})
}

// The order in which the modal gives up height (8.0.5): margins, blanks, the short texts, the blank before
// the field, then paragraphs from the end behind a line that says how many lines are hidden.
func TestTheReductionOrder(t *testing.T) {
	c := typedSample()
	short := c.Body[2].Short
	for _, tc := range []struct {
		zone       int
		wantHeight int
		margins    bool
		blanks     bool
		shortened  bool
		fieldGap   bool
		p1, p2     bool
		hidden     string
	}{
		{40, 18, true, true, false, true, true, true, ""},
		{17, 16, false, true, false, true, true, true, ""},
		{16, 16, false, true, false, true, true, true, ""},
		{15, 12, false, false, false, true, true, true, ""},
		{12, 12, false, false, false, true, true, true, ""},
		{11, 11, false, false, true, true, true, true, ""},
		{10, 10, false, false, true, false, true, true, ""},
		{9, 8, false, false, true, false, true, false, "3 lines hidden — enlarge the terminal to read them"},
		{8, 8, false, false, true, false, true, false, "3 lines hidden — enlarge the terminal to read them"},
		{7, 7, false, false, true, false, false, false, "4 lines hidden — enlarge the terminal to read them"},
		{6, 7, false, false, true, false, false, false, "4 lines hidden — enlarge the terminal to read them"},
	} {
		t.Run("zone "+strconv.Itoa(tc.zone), func(t *testing.T) {
			r := newTypedRun(t, c, 78, tc.zone)
			view := r.m.View()
			plain := ansi.Strip(view)
			if h := viewHeight(view); h != tc.wantHeight {
				t.Fatalf("height = %d, want %d:\n%s", h, tc.wantHeight, plain)
			}
			lines := contentLines(view)
			title := typedLineIndex(lines, c.Title)
			field := typedLineIndex(lines, "Cluster name")
			if title < 0 || field < 0 {
				t.Fatalf("the title or the field is gone:\n%s", plain)
			}
			if got := (title > 0 && lines[title-1] == ""); got != tc.margins {
				t.Errorf("a margin above the title: %v, want %v\n%s", got, tc.margins, plain)
			}
			if got := lines[len(lines)-1] == ""; got != tc.margins {
				t.Errorf("a margin under the buttons: %v, want %v\n%s", got, tc.margins, plain)
			}
			if got := lines[title+1] == ""; got != tc.blanks {
				t.Errorf("a blank line after the title: %v, want %v\n%s", got, tc.blanks, plain)
			}
			if got := lines[field-1] == ""; got != tc.fieldGap {
				t.Errorf("a blank line before the field: %v, want %v\n%s", got, tc.fieldGap, plain)
			}
			text := joined(view)
			if got := strings.Contains(text, short); tc.hidden == "" && got != tc.shortened {
				t.Errorf("the short form of the last paragraph is used: %v, want %v\n%s", got, tc.shortened, plain)
			}
			if got := strings.Contains(text, c.Body[0].Text); got != tc.p1 {
				t.Errorf("the first paragraph is shown: %v, want %v\n%s", got, tc.p1, plain)
			}
			if got := strings.Contains(text, c.Body[1].Text); got != tc.p2 {
				t.Errorf("the second paragraph is shown: %v, want %v\n%s", got, tc.p2, plain)
			}
			if got := strings.Contains(text, "lines hidden"); got != (tc.hidden != "") {
				t.Errorf("a line that says how many lines are hidden: %v, want %v\n%s", got, tc.hidden != "", plain)
			}
			if tc.hidden != "" && !strings.Contains(text, tc.hidden) {
				t.Errorf("the hidden-lines sentence is not %q:\n%s", tc.hidden, plain)
			}
			for _, must := range []string{c.Title, "Cluster name", typedHint, "Delete", "Cancel"} {
				if !strings.Contains(text, must) {
					t.Errorf("%q was given up, it never is:\n%s", must, plain)
				}
			}
		})
	}

	t.Run("a single hidden line is singular", func(t *testing.T) {
		one := typedSample()
		one.Body = one.Body[:1]
		r := newTypedRun(t, one, 78, 6)
		if got := joined(r.m.View()); !strings.Contains(got, "1 line hidden — enlarge the terminal to read it") {
			t.Errorf("the singular sentence is missing:\n%s", r.view())
		}
	})

	t.Run("a name of 128 characters is folded, never cut", func(t *testing.T) {
		name := strings.Repeat("a", 128)
		r := newTypedRun(t, typedSampleFor(name), 78, 30)
		if got, want := squashed(r.m.View()), "Deletecluster'"+name+"'?"; !strings.Contains(got, want) {
			t.Errorf("the name of the title was cut:\n%s", r.view())
		}
		for i, line := range strings.Split(r.m.View(), "\n") {
			if w := ansi.StringWidth(line); w > 78 {
				t.Errorf("line %d is %d cells wide", i, w)
			}
		}
	})
}

// ── Without colour (D1, D7) and painted (Rule 115) ───────────────────────────

func TestTheModalSaysEverythingWithoutColour(t *testing.T) {
	for _, typed := range []string{"", "dev", "Dev", "dev ", "dex"} {
		t.Run(strconv.Quote(typed), func(t *testing.T) {
			r := openTyped(t).typ(typed)
			want := typedStateFor(typed)
			if !strings.Contains(r.view(), want) {
				t.Errorf("the state %q is not in the text of the modal:\n%s", want, r.view())
			}
		})
	}
	t.Run("the action says it is off in words, since its text does not change", func(t *testing.T) {
		off := openTyped(t)
		on := openTyped(t).typ("dev")
		if !strings.Contains(off.view(), "Delete") || !strings.Contains(on.view(), "Delete") {
			t.Fatal("the action has no label")
		}
		if !strings.Contains(off.view(), typedHint) {
			t.Error("with the action off, nothing in the text says why")
		}
	})
	t.Run("the focus is a mark and a focused button, never a colour alone", func(t *testing.T) {
		r := openTyped(t)
		if !strings.Contains(r.view(), theme.IconCircleSmall+" Cluster name") {
			t.Errorf("the focused field has no mark:\n%s", r.view())
		}
		r.typ("dev").key("enter")
		if !strings.Contains(r.view(), "  Cluster name") || strings.Contains(r.view(), theme.IconCircleSmall+" Cluster name") {
			t.Errorf("the field keeps its mark while the focus is on a button:\n%s", r.view())
		}
	})
}

// The colour of the state line is the closed list of 8.0.3: help for the first and the last states, the
// warning orange for the refusals, the plain text colour for a match (never the green of a success).
func TestTheStateLineUsesTheDeclaredColours(t *testing.T) {
	help := theme.Hex(theme.HelpStyle.GetForeground())
	warn := theme.Hex(LevelWarning.Style().GetForeground())
	text := theme.Hex(theme.ColorText)
	if help == warn || text == warn || text == help {
		t.Skipf("the default theme does not tell help (%s), text (%s) and warning (%s) apart", help, text, warn)
	}
	for _, tc := range []struct {
		name  string
		keys  func(r *typedRun)
		color string
	}{
		{"the hint", func(r *typedRun) {}, help},
		{"a match", func(r *typedRun) { r.typ("dev") }, text},
		{"a case mistake", func(r *typedRun) { r.typ("Dev") }, warn},
		{"a mismatch", func(r *typedRun) { r.typ("dex") }, warn},
		{"the action focused", func(r *typedRun) { r.typ("dev").key("enter") }, warn},
		{"Cancel focused", func(r *typedRun) { r.typ("dev").key("down", "down") }, help},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := openTyped(t)
			tc.keys(r)
			sentence := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(r.m.StateText(), theme.IconOK), theme.IconWarning))
			var fg string
			for _, row := range testutil.Cells(r.m.View()) {
				var sb strings.Builder
				last := ""
				for _, cell := range row {
					sb.WriteString(cell.Glyph)
					if cell.Glyph != "" && cell.Glyph != " " && cell.Glyph != "│" {
						last = cell.FG
					}
				}
				if strings.Contains(sb.String(), sentence) {
					fg = last
				}
			}
			if fg != tc.color {
				t.Errorf("the state line is drawn in %s, want %s (%q)", fg, tc.color, r.m.StateText())
			}
		})
	}
}

func TestEveryLineOfTheModalIsPainted(t *testing.T) {
	for _, typed := range []string{"", "dev", "dex"} {
		for _, zone := range [][2]int{{78, 40}, {78, 12}, {118, 28}} {
			r := openTyped(t)
			r.m.SetSize(zone[0], zone[1])
			r.typ(typed)
			view := r.m.View()
			rows := testutil.Cells(view)
			wantWidth := min(zone[0], 78)
			for i, row := range rows {
				if len(row) != wantWidth {
					t.Errorf("%q at %v: row %d has %d cells, want %d", typed, zone, i, len(row), wantWidth)
					break
				}
			}
			if bare := testutil.BareCells(view); len(bare) > 0 {
				t.Errorf("%q at %v: %d cells are on the terminal's default background (Rule 115), first %+v", typed, zone, len(bare), bare[0])
			}
		}
	}
}

// ── No domain ────────────────────────────────────────────────────────────────

// The component serves any "type the word again" confirmation: no string literal of its source names a
// cluster, a kubeconfig or a deletion. The caller's sentences carry all of that.
func TestTheTypedConfirmModalNamesNoDomain(t *testing.T) {
	src, err := os.ReadFile("typed_confirm_modal.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "typed_confirm_modal.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			text = lit.Value
		}
		for _, word := range []string{"cluster", "kubeconfig", "delete"} {
			if strings.Contains(text, word) {
				t.Errorf("%s: the literal %s names %q: the caller writes every sentence of its domain", fset.Position(lit.Pos()), lit.Value, word)
			}
		}
		return true
	})
}
