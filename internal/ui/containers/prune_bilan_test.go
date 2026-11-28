package containers

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-27 (DEVDESK-825), criteria 1 to 3, 5 and 6 on the containers view: what `P`
// shows before it destroys, and the one sentence it says when it is done.
//
// The behavior (a frozen list, bare `rm <id>`, never forced or pruned) is OC-22's and
// is held by prune_previewed_test.go. What these tests pin is the TEXT:
//
//   - 1: the confirmation lists the names and the number, and `enter` alone, with
//     the focus where it opened (No), removes nothing;
//   - 2: with nothing to remove the footer is Info and says exactly `Nothing to prune`,
//     with no confirmation;
//   - 3: the end of the removal is Info and says exactly `Removed 3 containers`;
//   - 5: two of three removed is Warning and says exactly
//     `Removed 2 of 3 containers — 1 could not be removed (running)` (the reason in
//     parentheses is the decision Q1 of the plan);
//   - 6: more than eight items show the first eight and `and N more`, N exact.
//
// Every footer is compared for equality (footerIsExactly): the old tests used
// Contains, which stays green on a sentence that holds the right words by accident.
// No test here calls t.Parallel (the seams are global).

// footerIsExactly fails unless the footer holds exactly text at level.
func footerIsExactly(t *testing.T, m Model, level sharedcomponents.Level, text string) {
	t.Helper()
	if got := m.footer.Text(); got != text {
		t.Errorf("footer = %q, want exactly %q", got, text)
	}
	if got := m.footer.Level(); got != level {
		t.Errorf("footer level = %v (%q), want %v", got, m.footer.Text(), level)
	}
}

// modalLines is the open confirmation as drawn, one string per line, with the border and
// the padding removed and the blank lines kept.
func modalLines(t *testing.T, m Model) []string {
	t.Helper()
	if m.confirmModal == nil {
		t.Fatalf("no confirmation is open; footer = %q", m.footer.Text())
	}
	var out []string
	for _, line := range strings.Split(ansi.Strip(m.confirmModal.View()), "\n") {
		out = append(out, strings.Trim(line, "│┌┐└┘─ "))
	}
	return out
}

// stoppedN is n stopped containers named stopped-01, stopped-02, ... with valid IDs.
func stoppedN(n int) []docker.Container {
	var out []docker.Container
	for i := 1; i <= n; i++ {
		out = append(out, docker.Container{
			ID:    fmt.Sprintf("%016x", 0xabc0000000000000+uint64(i)),
			Name:  fmt.Sprintf("stopped-%02d", i),
			Image: "busybox",
			State: "exited",
		})
	}
	return out
}

// ── Criterion 1 ──────────────────────────────────────────────────────────────

// Three stopped containers: the confirmation says how many and names them, and not the
// running or the paused one. It opens on No: enter alone closes it and removes nothing.
func TestPruneConfirmationListsTheNamesAndTheCountAndDefaultsToNo(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()}))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 3 stopped containers?", "api", "fresh", "zombie", "Exactly the items listed above will be removed."} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}
		for _, notWant := range []string{"web", "cache"} {
			if slices.Contains(lines, notWant) {
				t.Errorf("the confirmation lists %q, which is not stopped; lines = %q", notWant, lines)
			}
		}

		m, cmd := step(t, m, testutil.Key("enter"))
		m = settle(t, m, cmd)

		if m.confirmModal != nil {
			t.Error("enter on the confirmation as it opened did not close it")
		}
		if calls := destructiveCalls(fake); len(calls) != 0 {
			t.Errorf("enter alone ran %q: the confirmation must open on No", calls)
		}
		if m.pruning {
			t.Error("enter alone started a removal")
		}
	})
}

// ── Criterion 2 ──────────────────────────────────────────────────────────────

// Nothing to remove, whatever the reason (no container at all, or only ones that are
// not stopped): Info, `Nothing to prune`, no confirmation, no engine call that destroys.
func TestPruneWithNothingStoppedSaysNothingToPrune(t *testing.T) {
	lists := map[string][]docker.Container{
		"no container":           nil,
		"only a running one":     {{ID: webID, Name: "web", State: "running"}},
		"running and paused":     {{ID: webID, Name: "web", State: "running"}, {ID: "cccc111122223333", Name: "cache", State: "paused"}},
		"only malformed stopped": {{ID: "-f", Name: "evil", State: "exited"}},
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := installEngine(t, shape)
				m := feed(t, newTestModel(t), ContainersListMsg{Containers: list})

				m, cmd := step(t, m, testutil.Key(keymap.Prune))
				m = settle(t, m, cmd)

				if m.confirmModal != nil {
					t.Error("P opened a confirmation with nothing to remove")
				}
				footerIsExactly(t, m, sharedcomponents.LevelInfo, "Nothing to prune")
				if calls := destructiveCalls(fake); len(calls) != 0 {
					t.Errorf("ran %q with nothing to remove", calls)
				}
			})
		})
	}
}

// ── Criterion 3 ──────────────────────────────────────────────────────────────

// The end of a removal of three containers: Info, exactly `Removed 3 containers`.
func TestPruneBilanSaysRemovedThreeContainers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idAPI, idZombie, idFresh)...)
		m := confirm(t, preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})))

		wantRemoved(t, fake, idAPI, idZombie, idFresh)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 3 containers")
	})
}

// One container is `Removed 1 container`: the noun follows the number.
func TestPruneBilanOfOneContainerIsSingular(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape, rmOK(idAPI)...)
		list := []docker.Container{{ID: idAPI, Name: "api", State: "exited"}}
		m := confirm(t, preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: list})))

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 1 container")
	})
}

// ── Criterion 5 ──────────────────────────────────────────────────────────────

// Two of three removed, the third refused because it started (the recorded refusal of
// every configuration): Warning, and exactly the criterion's sentence with the reason.
func TestPrunePartialBilanSaysRemovedTwoOfThree(t *testing.T) {
	const want = "Removed 2 of 3 containers — 1 could not be removed (running)"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recordedRefusals(t, "containers", "rm-running", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				installEngine(t, shape, append(rmOK(idZombie, idFresh), rmRefused(idAPI, refusal))...)
				m := confirm(t, preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})))

				footerIsExactly(t, m, sharedcomponents.LevelWarning, want)
				if !strings.HasPrefix(m.footer.Text(), "Removed 2 of 3 containers — 1 could not be removed") {
					t.Errorf("footer = %q, want it to start with the sentence of the criterion", m.footer.Text())
				}
			})
		}
	})
}

// A refusal and a container that is already gone in the same batch: the tail names
// both, in that order, and the level is the refusal's (Warning).
func TestPruneBilanWithARefusalAndAGoneContainer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recordedRefusals(t, "containers", "rm-running", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				installEngine(t, shape, append(rmOK(idFresh), rmRefused(idAPI, refusal), rmRefused(idZombie, goneReply(shape, idZombie)))...)
				m := confirm(t, preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})))

				footerIsExactly(t, m, sharedcomponents.LevelWarning,
					"Removed 1 of 3 containers — 1 could not be removed (running), 1 already gone")
			})
		}
	})
}

// Nothing removed and nothing explained: Error, the reason is where to look, and no
// word of the engine's answer reaches the footer (canary in its stderr).
func TestPruneBilanOfAFailureShowsNoEngineText(t *testing.T) {
	unknown := fakecli.Reply{Stderr: "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@host.example\n", Exit: 1}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape, rmRefused(idAPI, unknown), rmRefused(idZombie, unknown), rmRefused(idFresh, unknown))
		m := confirm(t, preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})))

		footerIsExactly(t, m, sharedcomponents.LevelError, "3 containers could not be removed (see logs)")
		canary.AssertAbsent(t,
			canary.Text("footer message", func() string { return m.footer.Text() }),
			canary.Text("rendered footer", func() string { return footerText(m, 160) }),
		)
	})
}

// ── Criterion 6 ──────────────────────────────────────────────────────────────

// Eleven stopped containers: the first eight by name, not the ninth, `and 3 more`, and
// the whole list of eleven is what Yes removes (the count says it, the argv proves it).
func TestPruneConfirmationOfElevenShowsEightAndTheExactRest(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		all := stoppedN(11)
		var ids []string
		for _, c := range all {
			ids = append(ids, c.ID)
		}
		fake := installEngine(t, shape, rmOK(ids...)...)
		m := preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: all}))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 11 stopped containers?", "and 3 more (not shown)", "These 11 will be removed, including the 3 not shown."} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}
		shown := 0
		for _, line := range lines {
			if strings.HasPrefix(line, "stopped-") {
				shown++
			}
		}
		if shown != 8 {
			t.Errorf("the confirmation names %d containers, want the first 8; lines = %q", shown, lines)
		}
		for i := 1; i <= 8; i++ {
			if name := fmt.Sprintf("stopped-%02d", i); !slices.Contains(lines, name) {
				t.Errorf("the confirmation does not name %q; lines = %q", name, lines)
			}
		}
		if slices.Contains(lines, "stopped-09") {
			t.Errorf("the confirmation names the ninth container: %q", lines)
		}

		m = confirm(t, m)

		wantRemoved(t, fake, ids...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 11 containers")
	})
}

// Exactly eight: nothing is hidden, so there is no `and N more`.
func TestPruneConfirmationOfEightHidesNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape)
		m := preview(t, feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedN(8)}))

		lines := modalLines(t, m)
		if !slices.Contains(lines, "Remove these 8 stopped containers?") || !slices.Contains(lines, "stopped-08") {
			t.Errorf("the confirmation of eight does not list all eight; lines = %q", lines)
		}
		for _, line := range lines {
			if strings.Contains(line, "more") || strings.Contains(line, "not shown") {
				t.Errorf("the confirmation of eight hides something: %q", line)
			}
		}
	})
}
