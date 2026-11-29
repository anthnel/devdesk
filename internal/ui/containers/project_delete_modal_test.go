package containers

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-54 (DEVDESK-869), criterion 1 and the constraints on the modals: what `D` offers on a
// container of a Compose project, what it counts and shows, what it says about volumes, and what
// it leaves alone. See project_delete_support_test.go for the contract.

// ── Criterion 1: the scope modal ─────────────────────────────────────────────────────────────

// D on a container of `shop` (4 containers) opens ONE modal with `This container` and
// `All 4 containers of 'shop'`, then Cancel; it names the four containers, the project and the
// count, and not the containers of another project, of another case, or of none. Nothing is
// asked of the engine by opening it.
func TestDOnAProjectContainerOffersTheScopeAndNamesTheMembers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape)
		o := &scopeOutcome{}
		m := selectNamed(t, delModel(t), "api")

		m = o.pressDeleteKey(t, m)

		if m.choiceModal == nil {
			t.Fatalf("D opened no choice modal (confirm modal: %v); footer = %q", m.confirmModal != nil, m.footer.Text())
		}
		if m.confirmModal != nil {
			t.Error("D opened the plain confirmation too")
		}
		if got, want := modalOffers(m), []string{thisContainer, allLabel(4, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want exactly %q", got, want)
		}
		wantModalNames(t, modalText(t, m), []string{"api", "cache", "db", "web", "shop", "4"}, []string{"zeta", "omega", "solo", "trail"})
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("opening the scope asked the engine %d times: %q", n, engineArgv(fake)())
		}
	})
}

// Cancel is the default (this destroys several containers, Rule 104): enter alone does nothing,
// and so does esc. Nothing stays frozen, nothing runs.
func TestTheScopeOfDDefaultsToCancelAndEscRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape)
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))
		if got, want := modalOffers(m), []string{thisContainer, allLabel(4, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want the scope %q", got, want)
		}

		m2, cmd := step(t, m, testutil.Key("enter"))
		if _, ok := testutil.MsgOf[sharedcomponents.ChoiceModalCancelledMsg](cmd); !ok {
			t.Fatalf("enter on the default produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
		}
		m2 = o.pump(t, m2, cmd)
		if m2.choiceModal != nil || m2.confirmModal != nil || m2.batch != nil || m2.reading != nil {
			t.Error("a modal, a read or a batch survived the cancel")
		}

		m3, cmd := step(t, m, testutil.Key("esc"))
		m3 = o.pump(t, m3, cmd)
		if m3.choiceModal != nil || m3.confirmModal != nil || m3.batch != nil {
			t.Error("esc left a modal or a batch behind")
		}
		wantNoVerb(t, fake)
		if len(o.requests) != 0 || o.run != nil {
			t.Errorf("a cancel produced a request (%d) or a run", len(o.requests))
		}
	})
}

// The members are every container of the project in the list in memory, whatever state it is in
// and whatever the state filters hide: the view opens on the running ones, and a `dead` one counts
// too (it is deleted with the others).
func TestTheScopeOfDCountsEveryStateWhateverTheFiltersHide(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape)
		rows := append(delMembers(), scopeCtr("e0e0e0e0e0e0", "zed", "dead", scopeProject))
		o := &scopeOutcome{}
		m := selectNamed(t, scopeModelDefaultFilter(t, rows...), "api")
		for _, hidden := range []string{"cache", "web", "zed"} {
			if slices.Contains(namesOf(m.containerTable.Visible()), hidden) {
				t.Fatalf("setup: %q is on screen under the default filter", hidden)
			}
		}

		m = o.pressDeleteKey(t, m)

		if got, want := modalOffers(m), []string{thisContainer, allLabel(5, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want %q", got, want)
		}
		wantModalNames(t, modalText(t, m), []string{"api", "cache", "db", "web", "zed"}, nil)
	})
}

// A project is compared exactly, like K: `Shop` and `shop ` are other projects, a container alone
// in its project or with no project gets no scope, and a project that may have been cut by
// parseProject offers none either. D is then the OC-25 modal of the state of the row, unchanged:
// `Stop and delete` for a running one, the plain confirmation for any other.
func TestDOnAContainerWithoutAScopeIsTheOC25PathUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cut := strings.Repeat("p", 256)
		rows := append(delRows(),
			scopeCtr("c9c9c9c9c9c9", "duo1", "running", ""),
			scopeCtr("c8c8c8c8c8c8", "duo2", "running", ""),
			scopeCtr("c7c7c7c7c7c7", "cut1", "running", cut),
			scopeCtr("c6c6c6c6c6c6", "cut2", "running", cut),
			scopeCtr("c5c5c5c5c5c5", "lone", "exited", ""))
		tests := []struct {
			name, row, why string
			running        bool
		}{
			{"no project", "solo", "no project", true},
			{"alone under another case", "omega", "`Shop` is not `shop`", true},
			{"alone under a trailing space", "trail", "`shop ` is not `shop`", true},
			{"another project of one", "zeta", "alone in `blog`", true},
			{"two with an empty project", "duo1", "an empty project is no project", true},
			{"a project that may have been cut", "cut1", "256 bytes: two projects can share that prefix", true},
			{"a stopped container with no project", "lone", "no project, not running", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fake := installDelete(t, shape)
				o := &scopeOutcome{}
				m := selectNamed(t, delModel(t, rows...), tt.row)

				m = o.pressDeleteKey(t, m)

				if tt.running {
					if got, want := modalOffers(m), []string{choiceStopAndDelete}; !slices.Equal(got, want) {
						t.Errorf("D on %q (%s) offers %q, want the OC-25 choice %q", tt.row, tt.why, got, want)
					}
				} else if m.confirmModal == nil || m.choiceModal != nil {
					t.Errorf("D on %q (%s) opened choice=%v confirm=%v, want the OC-25 confirmation", tt.row, tt.why, m.choiceModal != nil, m.confirmModal != nil)
				}
				wantNoVerb(t, fake)
			})
		}
	})
}

// ── `This container` is the OC-25 path, unchanged ───────────────────────────────────────────

// `This container` of a running row opens `Stop and delete` and a pick runs `stop <id>` then
// `rm <id>` on the ID the LIST holds (12 hex, as OC-25), nothing else: no full ID read, no
// batch, no project, no option. The footer says `Deleted 'api'` (OC-34).
func TestThisContainerOfDIsTheOC25StopAndDeleteUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, verbOK("stop", "a1a1a1a1a1a1"), verbOK("rm", "a1a1a1a1a1a1"))
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))

		m = o.pickLabel(t, m, thisContainer)

		if got, want := modalOffers(m), []string{choiceStopAndDelete}; !slices.Equal(got, want) {
			t.Fatalf("after `This container` the modal offers %q, want the OC-25 choice %q", got, want)
		}
		m, cmd := pickInModal(t, m, choiceStopAndDelete)
		if !m.containerTable.IsBusy("a1a1a1a1a1a1") {
			t.Error("the row is not marked busy")
		}
		m = o.pump(t, m, cmd)

		wantJournal(t, fake, []string{"stop", "a1a1a1a1a1a1"}, []string{"rm", "a1a1a1a1a1a1"})
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 'api'")
		if m.batch != nil || o.run != nil || len(o.requests) != 0 {
			t.Error("`This container` started a batch")
		}
		if resolveCalls(fake) != 0 {
			t.Error("`This container` read the full IDs: it is the OC-25 path")
		}
	})
}

// `This container` of a stopped row opens the plain confirmation of OC-25 (Yes runs `rm <id>`, no
// `stop`, nothing forced).
func TestThisContainerOfDOnAStoppedRowIsTheOC25ConfirmationUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, verbOK("rm", "b2b2b2b2b2b2"))
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "cache"))
		if got, want := modalOffers(m), []string{thisContainer, allLabel(4, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the scope offers %q, want %q", got, want)
		}

		m = o.pickLabel(t, m, thisContainer)

		if m.confirmModal == nil || m.choiceModal != nil {
			t.Fatalf("`This container` opened choice=%v confirm=%v, want the OC-25 confirmation", m.choiceModal != nil, m.confirmModal != nil)
		}
		m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})
		m = o.pump(t, m, cmd)

		wantJournal(t, fake, []string{"rm", "b2b2b2b2b2b2"})
		if m.batch != nil || o.run != nil || resolveCalls(fake) != 0 {
			t.Error("`This container` started a batch or read the full IDs")
		}
	})
}

// `This container` acts on the row the scope modal froze, not on the one under the cursor when the
// answer comes: the list reloads every 2 s and a new first row shifts the cursor.
func TestThisContainerOfDActsOnTheRowFrozenWhenTheScopeOpened(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, verbOK("stop", "a1a1a1a1a1a1"), verbOK("rm", "a1a1a1a1a1a1"))
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t), "api"))

		alpha := scopeCtr("9a9a9a9a9a9a", "alpha", "running", "")
		m = feed(t, m, ContainersListMsg{Containers: append([]docker.Container{alpha}, delRows()...)})
		m = o.pickLabel(t, m, thisContainer)
		wantModalNames(t, modalText(t, m), []string{"api"}, []string{"alpha"})
		m, cmd := pickInModal(t, m, choiceStopAndDelete)
		m = o.pump(t, m, cmd)

		wantJournal(t, fake, []string{"stop", "a1a1a1a1a1a1"}, []string{"rm", "a1a1a1a1a1a1"})
	})
}

// ── The confirmation after `All N` ──────────────────────────────────────────────────────────

// `All 4` opens the confirmation: one action, `Delete` (PROPOSED label), then Cancel. It names the
// project, the count and the four members, and none of the other containers; it offers no Stop,
// Restart, Start, Pause or Kill (the only action of the project scope is the deletion).
func TestAllOfDOpensTheConfirmationWithDeleteAsItsOnlyAction(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape)
		o := &scopeOutcome{}

		m := o.toConfirmation(t, selectNamed(t, delModel(t), "db"), scopeProject, 4)

		if got, want := modalOffers(m), []string{projectDeleteLabel}; !slices.Equal(got, want) {
			t.Fatalf("the confirmation offers %q, want exactly %q", got, want)
		}
		text := modalText(t, m)
		wantModalNames(t, text, []string{"api", "cache", "db", "web", "shop", "4"}, []string{"zeta", "omega", "solo", "trail"})
		for _, verb := range []string{"Stop", "Restart", "Start", "Pause", "Resume", "Kill"} {
			if slices.Contains(modalOffers(m), verb) {
				t.Errorf("the confirmation offers %q: the project scope only deletes", verb)
			}
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("opening the confirmation asked the engine %d times: %q", n, engineArgv(fake)())
		}
	})
}

// Cancel is the default of the confirmation: enter alone, and esc, delete nothing, ask nothing.
func TestTheConfirmationOfDDefaultsToCancel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

		m2, cmd := step(t, m, testutil.Key("enter"))
		if _, ok := testutil.MsgOf[sharedcomponents.ChoiceModalCancelledMsg](cmd); !ok {
			t.Fatalf("enter on the default produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
		}
		m2 = o.pump(t, m2, cmd)
		m3, cmd := step(t, m, testutil.Key("esc"))
		m3 = o.pump(t, m3, cmd)

		for name, got := range map[string]Model{"enter": m2, "esc": m3} {
			if got.choiceModal != nil || got.batch != nil || got.reading != nil {
				t.Errorf("%s left a modal, a read or a batch behind", name)
			}
		}
		wantNoVerb(t, fake)
		if resolveCalls(fake) != 0 {
			t.Error("a cancelled confirmation read the full IDs")
		}
		if o.run != nil || len(o.requests) != 0 {
			t.Error("a cancelled confirmation started a run or a request")
		}
	})
}

// Criterion 2: the confirmation says the VOLUMES ARE NOT DELETED (one sentence that names volumes
// and the negation; wording PROPOSED: `Volumes are not deleted.`), and that the running containers
// are stopped first. It also says the project's volumes are untouched where it matters: before
// Delete is pressed, not only in the bilan.
func TestTheConfirmationSaysVolumesAreNotDeletedAndRunningOnesAreStopped(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)

		prose := modalProse(t, m)

		if !sentenceHolding(prose, "volumes", "not") {
			t.Errorf("no sentence of the confirmation says volumes are not deleted:\n%s", modalText(t, m))
		}
		if !sentenceHolding(prose, "running", "stop") {
			t.Errorf("no sentence of the confirmation says the running containers are stopped:\n%s", modalText(t, m))
		}
		if strings.Contains(strings.ToLower(prose), "force") {
			t.Errorf("the confirmation talks about forcing: nothing is forced:\n%s", modalText(t, m))
		}
	})
}

// ── Names ───────────────────────────────────────────────────────────────────────────────────

// Thirty members: the scope names the first eight then `and 22 more`; the confirmation names at
// most twenty (verbNamesShown) then says how many more, and it must NOT use the OC-53 note
// ("Names beyond those shown are not listed: Stop acts on the running containers, ..."), which is
// about three verbs and would be false here: ALL thirty are deleted, the unlisted ones too, and
// the confirmation says the count it will delete.
func TestTheConfirmationOfDNamesAtMostTwentyAndCountsAll(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape)
		var rows []docker.Container
		for i := range 30 {
			state := "running"
			if i%5 == 0 {
				state = "exited"
			}
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("m%02d", i), state, "big"))
		}
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t, rows...), "m00"))
		if got := modalOffers(m); len(got) != 2 || got[0] != thisContainer {
			t.Fatalf("the scope modal offers %q, want `This container` and `All 30 containers of 'big'`", got)
		}
		wantModalNames(t, modalText(t, m), []string{"m00", "m07", "and 22 more"}, []string{"m08"})

		m = o.pickLabel(t, m, allLabel(30, "big"))

		text := modalText(t, m)
		shown := 0
		for i := range 30 {
			if strings.Contains(text, fmt.Sprintf("m%02d", i)) {
				shown++
			}
		}
		if shown != verbNamesShown {
			t.Errorf("the confirmation names %d containers, want %d:\n%s", shown, verbNamesShown, text)
		}
		wantModalNames(t, text, []string{"30"}, nil)
		// Whatever the layout (one list or two groups), the names it does not list add up to ten.
		hidden := 0
		for _, mm := range regexp.MustCompile(`and (\d+) more`).FindAllStringSubmatch(text, -1) {
			n, _ := strconv.Atoi(mm[1])
			hidden += n
		}
		if hidden != 10 {
			t.Errorf("the confirmation says %d more names are not listed, want 10 (30 members, 20 shown):\n%s", hidden, text)
		}
		if strings.Contains(text, "Stop acts on") || strings.Contains(text, "Start on the others") {
			t.Errorf("the confirmation carries the note of the lifecycle verbs, which is false for a deletion:\n%s", text)
		}
	})
}

// A project name and a container name are engine text: neither draws a terminal sequence or a bidi
// control, in the scope modal, the button or the confirmation.
func TestAHostileProjectAndNameAreMadePrintableByD(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape)
		project := "sh\x1b[31mop\u202eev\u200bil"
		rows := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "web\x1b[31m", "running", project),
			scopeCtr("b2b2b2b2b2b2", "dbase\u202e", "running", project),
		}
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t, rows...), rows[0].Name))

		if m.choiceModal == nil {
			t.Fatal("D opened no modal")
		}
		if got, want := modalOffers(m), []string{thisContainer, allLabel(2, project)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want %q", got, want)
		}
		for _, label := range modalOffers(m) {
			assertTame(t, "button "+label, label)
		}
		assertTame(t, "scope modal", m.choiceModal.View())
		m = o.pickLabel(t, m, allLabel(2, project))
		assertTame(t, "confirmation", m.choiceModal.View())
	})
}

// A project of 200 characters (the engine allows 256 bytes) would push Cancel off the screen:
// the project is drawn cut, no line of the scope or the confirmation is wider than 80 columns,
// Cancel is there, and the count of a full lot still fits.
func TestALongProjectNeverPushesCancelOffTheScreenOfD(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape)
		project := strings.Repeat("longproject", 19)[:200]
		rows := make([]docker.Container, 0, 500)
		for i := range 500 {
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("c%03d", i), "running", project))
		}
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t, rows...), "c000"))
		if m.choiceModal == nil {
			t.Fatalf("D opened no modal; footer = %q", m.footer.Text())
		}

		for _, where := range []string{"scope", "confirmation"} {
			text := modalText(t, m)
			screenWidthOK(t, where+" modal", text)
			if !strings.Contains(text, "Cancel") {
				t.Errorf("Cancel is not in the %s modal:\n%s", where, text)
			}
			if strings.Contains(text, project) {
				t.Errorf("the %s modal draws the whole project", where)
			}
			if where == "scope" {
				if got := modalOffers(m); len(got) != 2 || !strings.HasPrefix(got[1], "All 500 containers of '") {
					t.Fatalf("the scope modal offers %q, want `This container` and `All 500 containers of '<project cut>'`", got)
				}
				m = o.pickLabel(t, m, modalOffers(m)[1])
				if m.choiceModal == nil {
					t.Fatalf("`All 500` opened no confirmation; footer = %q", m.footer.Text())
				}
			}
		}
	})
}

// ── Refusals ────────────────────────────────────────────────────────────────────────────────

// D on a project container while the full IDs of a project are being read says the reading
// sentence of OC-53 and opens nothing.
func TestDWhileTheIDsAreReadSaysSoAndOpensNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installDelete(t, shape, deleteExchanges(delMembers()...)...)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)
		m, _ = pickInModal(t, m, projectDeleteLabel) // the read is in flight, its Cmd is not run
		if m.reading == nil {
			t.Fatal("setup: no read is under way")
		}

		m, cmd := pressDelete(t, m)
		m = o.pump(t, m, cmd)

		if m.choiceModal != nil || m.confirmModal != nil {
			t.Errorf("D opened a modal (%q) while the IDs are read", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, projectReadingNotice)
	})
}

// D on a project container while a lot runs says OC-52's busy sentence and opens nothing: one
// batch at a time.
func TestDWhileALotRunsSaysSoAndOpensNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, deleteExchanges(delMembers()...)...)
		o := &scopeOutcome{}
		m := o.toConfirmation(t, selectNamed(t, delModel(t), "api"), scopeProject, 4)
		m = o.pickLabel(t, m, projectDeleteLabel)
		if o.run == nil || m.batch == nil {
			t.Fatalf("setup: no lot runs; footer = %q", m.footer.Text())
		}

		m = selectNamed(t, m, "web")
		m, cmd := pressDelete(t, m)
		m = o.pump(t, m, cmd)

		if m.choiceModal != nil || m.confirmModal != nil {
			t.Errorf("D opened a modal (%q) while a lot runs", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, batchBusyMessage)
		wantNoVerb(t, fake)
	})
}

// PROPOSED (same as K, OC-53): D on a project container an action is already running on says the
// busy sentence and opens no scope. The OC-25 path keeps its own behavior for a container with no
// scope (it answers busy when the answer comes), unchanged.
func TestDOnABusyProjectContainerSaysBusy(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installDelete(t, shape, verbOK("stop", "a1a1a1a1a1a1"))
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, delModel(t), "api"))
		m = o.pickLabel(t, m, thisContainer)
		m, _ = pickInModal(t, m, "Stop") // the Cmd is not run: the row stays busy
		if !m.containerTable.IsBusy("a1a1a1a1a1a1") {
			t.Fatal("setup: the row is not busy")
		}

		m, cmd := pressDelete(t, m)
		m = o.pump(t, m, cmd)

		if m.choiceModal != nil || m.confirmModal != nil {
			t.Errorf("D opened a modal (%q) on a busy row", modalOffers(m))
		}
		footerIsExactly(t, m, sharedcomponents.LevelWarning, busyMessage)
		wantNoVerb(t, fake)
	})
}

// A project of 501 is refused with OC-52's fixed sentence and starts nothing. Where it is refused
// (when D opens, or after Delete) is not pinned: the end result is.
func TestAProjectOfMoreThanFiveHundredIsRefusedByD(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := make([]docker.Container, 0, 501)
		for i := range 501 {
			rows = append(rows, scopeCtr(fmt.Sprintf("%012x", i+1), fmt.Sprintf("c%03d", i), "running", "big"))
		}
		fake := installScopeWith(t, shape, psFull(rows...))
		o := &scopeOutcome{}
		m := o.pressDeleteKey(t, selectNamed(t, delModel(t, rows...), "c000"))
		if m.choiceModal != nil {
			m = o.pickLabel(t, m, allLabel(501, "big"))
		}
		if m.choiceModal != nil {
			m = o.pickLabel(t, m, projectDeleteLabel)
		}

		wantNoVerb(t, fake)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, batchTooManyMessage)
		if o.run != nil || m.batch != nil {
			t.Error("a run was started for more than 500 containers")
		}
	})
}
