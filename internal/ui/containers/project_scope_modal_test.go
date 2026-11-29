package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-53 (DEVDESK-868), criteria 1 and 3 and the constraints on the scope modal: what `K` offers
// on a container of a Compose project, what it counts, what it shows, and what it leaves alone.
// See project_scope_support_test.go for the contract.

// runningActions is what the OC-29 modal of a running container offers: the path that must stay
// exactly as it is when there is no scope to choose.
func runningActions(eng string) []string { return kOffers(kRow{state: "running"}, eng) }

// ── Criterion 1: the scope modal ─────────────────────────────────────────────

// K on a container of `shop` (4 containers) opens ONE modal with `This container` and
// `All 4 containers of 'shop'`, then Cancel; it names the four containers and the count, and not
// the containers of another project, of another case, or of none.
func TestKOnAProjectContainerOffersTheScopeAndNamesTheMembers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		o := &scopeOutcome{}
		m := selectNamed(t, scopeModel(t), "api")

		m = o.pressScopeKey(t, m)

		if m.choiceModal == nil {
			t.Fatalf("K opened no modal; footer = %q", m.footer.Text())
		}
		want := []string{thisContainer, allLabel(4, scopeProject)}
		if got := modalOffers(m); !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want exactly %q", got, want)
		}
		text := modalText(t, m)
		wantModalNames(t, text, []string{"api", "cache", "db", "web", "shop", "4"}, []string{"zeta", "omega", "solo", "trail"})
	})
}

// Cancel is the default (this changes what several containers do, Rule 104): enter alone does
// nothing, and so does esc. Nothing is frozen afterwards.
func TestTheScopeModalDefaultsToCancelAndEscRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		if got, want := modalOffers(m), []string{thisContainer, allLabel(4, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want the scope %q", got, want)
		}

		m2, cmd := step(t, m, testutil.Key("enter"))
		if _, ok := testutil.MsgOf[sharedcomponents.ChoiceModalCancelledMsg](cmd); !ok {
			t.Fatalf("enter on the default produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
		}
		m2 = o.pump(t, m2, cmd)
		if m2.choiceModal != nil || m2.lifecycleTarget != nil || m2.batch != nil {
			t.Error("the modal, its target or a batch survived the cancel")
		}

		m3, cmd := step(t, m, testutil.Key("esc"))
		m3 = o.pump(t, m3, cmd)
		if m3.choiceModal != nil || m3.batch != nil {
			t.Error("esc left the modal or a batch behind")
		}
		wantNoVerb(t, fake)
		if len(o.requests) != 0 || o.run != nil {
			t.Errorf("a cancel produced a request (%d) or a run", len(o.requests))
		}
	})
}

// The members are every container of the project in the list in memory, whatever state it is in
// and whatever the state filters hide: the view opens on the running ones, and a `dead` one
// counts too. Here four of the five members are off screen or not running.
func TestTheScopeCountsEveryStateWhateverTheFiltersHide(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		rows := append(shopMembers(), scopeCtr("e0e0e0e0e0e0", "zed", "dead", scopeProject))
		o := &scopeOutcome{}
		m := selectNamed(t, scopeModelDefaultFilter(t, rows...), "api")
		for _, hidden := range []string{"cache", "db", "zed"} {
			if slices.Contains(namesOf(m.containerTable.Visible()), hidden) {
				t.Fatalf("setup: %q is on screen under the default filter", hidden)
			}
		}

		m = o.pressScopeKey(t, m)

		if got, want := modalOffers(m), []string{thisContainer, allLabel(5, scopeProject)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want %q", got, want)
		}
		wantModalNames(t, modalText(t, m), []string{"api", "cache", "db", "web", "zed"}, nil)
	})
}

// A project is compared exactly: `Shop` and `shop ` are other projects, and a container alone in
// its project, or with no project, gets no scope: K is the OC-29 modal of its state.
func TestAContainerWithoutAScopeGetsTheOC29ModalUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		rows := append(scopeRows(),
			scopeCtr("c9c9c9c9c9c9", "duo1", "running", ""),
			scopeCtr("c8c8c8c8c8c8", "duo2", "running", ""))
		tests := []struct{ name, row, why string }{
			{"no project", "solo", "no project"},
			{"alone under another case", "omega", "`Shop` is not `shop`"},
			{"alone under a trailing space", "trail", "`shop ` is not `shop`"},
			{"another project of one", "zeta", "alone in `blog`"},
			{"two with an empty project", "duo1", "an empty project is no project"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fake := installScope(t, shape)
				o := &scopeOutcome{}
				m := selectNamed(t, scopeModel(t, rows...), tt.row)

				m = o.pressScopeKey(t, m)

				if got, want := modalOffers(m), runningActions(shape.Name); !slices.Equal(got, want) {
					t.Errorf("K on %q (%s) offers %q, want the OC-29 actions %q", tt.row, tt.why, got, want)
				}
				wantNoVerb(t, fake)
			})
		}
	})
}

// The same project name in two cases is two projects, and each counts its own members.
func TestTwoProjectsThatDifferByCaseAreDistinct(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		rows := append(shopMembers(),
			scopeCtr("e1e1e1e1e1e1", "up1", "running", "Shop"),
			scopeCtr("e2e2e2e2e2e2", "up2", "running", "Shop"))
		o := &scopeOutcome{}

		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "up1"))

		if got, want := modalOffers(m), []string{thisContainer, allLabel(2, "Shop")}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want %q", got, want)
		}
		wantModalNames(t, modalText(t, m), []string{"up1", "up2"}, []string{"api", "cache", "db", "web"})
	})
}

// ── Criterion 3 and the constraint: `This container` is the OC-29 path, unchanged ────────────

// `This container` opens the modal of the state of the row (the same buttons, in the same order),
// and a pick runs `<verb> <id>` on the ID the list holds, as before: no full ID is read, the
// project is nowhere.
func TestThisContainerIsTheOC29PathUnchanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		tests := []struct {
			row   string
			short string
			state string
			pick  string
			verb  string
		}{
			{"api", "a1a1a1a1a1a1", "running", "Stop", "stop"},
			{"cache", "b2b2b2b2b2b2", "exited", "Start", "start"},
		}
		for _, tt := range tests {
			t.Run(tt.row, func(t *testing.T) {
				fake := installScope(t, shape, verbOK(tt.verb, tt.short))
				o := &scopeOutcome{}
				m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), tt.row))

				m = o.pickLabel(t, m, thisContainer)

				if got, want := modalOffers(m), kOffers(kRow{state: tt.state}, shape.Name); !slices.Equal(got, want) {
					t.Fatalf("after `This container` the modal offers %q, want the OC-29 actions %q", got, want)
				}
				m, cmd := pickInModal(t, m, tt.pick)
				if !m.containerTable.IsBusy(tt.short) {
					t.Errorf("the row %q is not marked busy", tt.row)
				}
				m = o.pump(t, m, cmd)

				wantJournal(t, fake, []string{tt.verb, tt.short})
				if m.batch != nil || o.run != nil || len(o.requests) != 0 {
					t.Error("`This container` started a batch")
				}
				if resolveCalls(fake) != 0 {
					t.Error("`This container` read the full IDs: it is the OC-29 path")
				}
			})
		}
	})
}

// ── The verb modal (PROPOSED: it is the confirmation) ───────────────────────────────────────

// `All 4` opens the verbs the project accepts: Stop, Restart, Start, then Cancel. It says what is
// about to happen, the project, the count and the names, and it is Cancel by default.
func TestAllOpensTheVerbModalThatConfirms(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installScope(t, shape)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))

		m = o.pickLabel(t, m, allLabel(4, scopeProject))

		if got, want := modalOffers(m), []string{"Stop", "Restart", "Start"}; !slices.Equal(got, want) {
			t.Fatalf("the verb modal offers %q, want exactly %q (no Pause, no Kill, no Delete: OC-54 deletes)", got, want)
		}
		wantModalNames(t, modalText(t, m), []string{"api", "cache", "db", "web", "shop", "4"}, []string{"zeta", "omega", "solo", "trail"})

		m2, cmd := step(t, m, testutil.Key("enter"))
		if _, ok := testutil.MsgOf[sharedcomponents.ChoiceModalCancelledMsg](cmd); !ok {
			t.Fatalf("enter on the default produced %T, want ChoiceModalCancelledMsg", testutil.Msg(cmd))
		}
		m2 = o.pump(t, m2, cmd)
		if m2.choiceModal != nil || m2.batch != nil || o.run != nil || len(o.requests) != 0 {
			t.Error("a cancelled verb modal left a modal, a batch, a request or a run")
		}
		wantNoVerb(t, fake)
	})
}

// A cancel then a new K counts again: the freeze is per opening, never kept from the last one.
func TestReopeningTheScopeCountsTheListAsItIsNow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t), "api"))
		m, cmd := step(t, m, testutil.Key("esc"))
		m = o.pump(t, m, cmd)

		newcomer := scopeCtr("e6e6e6e6e6e6", "worker", "running", scopeProject)
		m = feed(t, m, ContainersListMsg{Containers: append(scopeRows(), newcomer)})
		m = o.pressScopeKey(t, selectNamed(t, m, "api"))

		if got, want := modalOffers(m), []string{thisContainer, allLabel(5, scopeProject)}; !slices.Equal(got, want) {
			t.Errorf("the modal offers %q, want %q", got, want)
		}
	})
}

// ── Names: at most eight, then `and M more`, through Printable ──────────────────────────────

func zooRows(n int) []docker.Container {
	names := []string{"ant", "bee", "cat", "dog", "eel", "fox", "gnu", "hen", "ibis", "jay", "koi", "lynx"}
	var rows []docker.Container
	for i := 0; i < n; i++ {
		rows = append(rows, scopeCtr(strings.Repeat(fmt.Sprintf("%02x", i+1), 6), names[i], "running", "zoo"))
	}
	return rows
}

// Twelve members: the scope modal names the first eight in list order and says `and 4 more`; the
// four that are not named are not drawn. The verb modal is the confirmation and lists up to twenty
// (DEVDESK-868, review of OC-53), so it names all twelve.
func TestTheScopeModalNamesAtMostEightMembersThenAndMore(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		rows := zooRows(12)
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), "ant"))
		if got := modalOffers(m); len(got) != 2 || got[1] != allLabel(12, "zoo") {
			t.Fatalf("the scope modal offers %q, want ... %q", got, allLabel(12, "zoo"))
		}

		wantModalNames(t, modalText(t, m), []string{"ant", "bee", "cat", "dog", "eel", "fox", "gnu", "hen", "and 4 more"},
			[]string{"ibis", "jay", "koi", "lynx"})

		m = o.pickLabel(t, m, allLabel(12, "zoo"))
		text := modalText(t, m)
		wantModalNames(t, text, []string{"ant", "bee", "cat", "dog", "eel", "fox", "gnu", "hen", "ibis", "jay", "koi", "lynx"}, nil)
		if strings.Contains(text, "more") {
			t.Errorf("the verb modal says `more` for twelve members:\n%s", text)
		}
	})
}

// A project name and a container name are engine text: neither draws a terminal sequence or a
// bidi control, in the modal or in the button.
func TestAHostileProjectAndNameAreMadePrintable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installScope(t, shape)
		project := "sh\x1b[31mop\u202eev\u200bil"
		rows := []docker.Container{
			scopeCtr("a1a1a1a1a1a1", "web\x1b[31m", "running", project),
			scopeCtr("b2b2b2b2b2b2", "dbase\u202e", "running", project),
		}
		o := &scopeOutcome{}
		m := o.pressScopeKey(t, selectNamed(t, scopeModel(t, rows...), rows[0].Name))

		if m.choiceModal == nil {
			t.Fatal("K opened no modal")
		}
		if got, want := modalOffers(m), []string{thisContainer, allLabel(2, project)}; !slices.Equal(got, want) {
			t.Fatalf("the modal offers %q, want %q", got, want)
		}
		for _, label := range modalOffers(m) {
			assertTame(t, "button "+label, label)
		}
		assertTame(t, "scope modal", m.choiceModal.View())
		m = o.pickLabel(t, m, allLabel(2, project))
		assertTame(t, "verb modal", m.choiceModal.View())
	})
}

// assertTame fails when s holds an escape, a bidi override or a zero-width character.
func assertTame(t *testing.T, where, s string) {
	t.Helper()
	for _, bad := range []string{"\x1b[31m", "\u202e", "\u200b"} {
		if strings.Contains(s, bad) {
			t.Errorf("the %s draws %q: engine text must go through Printable", where, bad)
		}
	}
}
