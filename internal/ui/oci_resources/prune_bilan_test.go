package ociresources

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

// OC-27 (DEVDESK-825), criteria 2, 3, 4 and 6 on the Images and Volumes tabs (OC-28
// criteria 3 and 4 for volumes, which the same grammar delivers): what `P` says when it has
// nothing to remove, what it says when it is done, and the words of the Images tab.
//
// The behavior (a frozen list, bare `rmi <id>` and `volume rm <name>`, never forced or
// pruned) is OC-22's and is held by prune_previewed_test.go. What these tests pin is the
// TEXT, compared for equality (footerIsExactly): the old tests used Contains, which stays
// green on a sentence that holds the right words by accident.
//
// `P` on Networks is not here: it still runs `network prune` and has its own story
// (DEVDESK-949). No test here calls t.Parallel (the seams are global).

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

// danglingN is n dangling images with valid, distinct IDs, none used by a container.
func danglingN(n int) []docker.Image {
	var out []docker.Image
	for i := 1; i <= n; i++ {
		out = append(out, docker.Image{ID: fmt.Sprintf("%012x", 0xe00000000000+i), Repository: "<none>", Tag: "<none>"})
	}
	return out
}

// ── Criterion 2: nothing to prune ────────────────────────────────────────────

// Images, first way: no image is dangling at all. Info, `Nothing to prune`, no
// confirmation, nothing asked of the engine that destroys.
func TestPruneImagesWithNothingDanglingSaysNothingToPrune(t *testing.T) {
	lists := map[string][]docker.Image{
		"only tagged images": {{ID: imgAPI, Repository: "api", Tag: "v1"}, {ID: imgCache, Repository: "cache", Tag: "v2"}},
		"no image":           nil,
		"a dangling image the list says is used": {
			{ID: imgDangle1, Repository: "<none>", Tag: "<none>", Containers: 1},
		},
		"a dangling image whose ID a tagged image carries": {
			{ID: imgAPI, Repository: "<none>", Tag: "<none>"},
			{ID: imgAPI, Repository: "api", Tag: "v1"},
		},
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, fakeUsers{})
				m := imagesModel(t, list...)

				m, cmd := step(t, m, testutil.Key(keymap.Prune))
				m = drive(t, m, cmd)

				if m.confirmModal != nil {
					t.Error("P opened a confirmation with nothing to remove")
				}
				footerIsExactly(t, m, sharedcomponents.LevelInfo, "Nothing to prune")
				if m.pruning != "" {
					t.Errorf("pruning = %q, want it empty: nothing was started", m.pruning)
				}
				if calls := destructive(fake); len(calls) != 0 {
					t.Errorf("ran %q with nothing to remove", calls)
				}
			})
		})
	}
}

// Images, second way: the list has dangling candidates, and the engine says a container
// was created from every one of them. The same words, after the read.
func TestPruneImagesWhoseCandidatesAreAllUsedSaysNothingToPrune(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		used := func(id string) fakecli.Exchange {
			return exchange(fakecli.Reply{Stdout: "web\n"}, "ps", "-a", "--filter", "ancestor="+id, "--format", "{{.Names}}")
		}
		fake := engineWith(t, shape, fakeUsers{}, used(imgDangle1), used(imgDangle2))
		images := []docker.Image{
			{ID: imgDangle1, Repository: "<none>", Tag: "<none>"},
			{ID: imgDangle2, Repository: "<none>", Tag: "<none>"},
		}
		m := imagesModel(t, images...)

		m, cmd := step(t, m, testutil.Key(keymap.Prune))
		if m.pruning != "images" {
			t.Fatalf("setup: pruning = %q, want the read started", m.pruning)
		}
		m = drive(t, m, cmd)

		if m.confirmModal != nil {
			t.Error("P opened a confirmation although every candidate is used")
		}
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Nothing to prune")
		if m.pruning != "" {
			t.Errorf("pruning = %q after the answer, want it cleared", m.pruning)
		}
		if calls := destructive(fake); len(calls) != 0 {
			t.Errorf("ran %q although every candidate is used", calls)
		}
	})
}

// Volumes: every volume is held by a container (stopped ones count), or there is no
// volume at all. Info, `Nothing to prune`, no confirmation.
func TestPruneVolumesWithNothingUnusedSaysNothingToPrune(t *testing.T) {
	lists := map[string][]docker.Volume{
		"every volume is used": {{Name: "pgdata"}, {Name: "redis"}, {Name: "projectname_database_data"}, {Name: anonVolume}},
		"no volume":            nil,
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, usersOf(shape, ociContainers()))
				m := volumesModel(t, list...)

				m, cmd := step(t, m, testutil.Key(keymap.Prune))
				m = drive(t, m, cmd)

				if m.confirmModal != nil {
					t.Error("P opened a confirmation with nothing to remove")
				}
				footerIsExactly(t, m, sharedcomponents.LevelInfo, "Nothing to prune")
				if m.pruning != "" {
					t.Errorf("pruning = %q after the answer, want it cleared", m.pruning)
				}
				if calls := destructive(fake); len(calls) != 0 {
					t.Errorf("ran %q with nothing to remove", calls)
				}
			})
		})
	}
}

// ── Criterion 3 (OC-28 criterion 4 for volumes): the bilan ───────────────────

// Three unused volumes, removed by name: Info, exactly `Removed 3 volumes`.
func TestPruneVolumesBilanSaysRemovedThreeVolumes(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usersOf(shape, ociContainers()),
			exchange(fakecli.Reply{}, "volume", "rm", "scratch"),
			exchange(fakecli.Reply{}, "volume", "rm", "spare"),
			exchange(fakecli.Reply{}, "volume", "rm", "tmpdata"))
		volumes := append(ociVolumes(), docker.Volume{Name: "tmpdata", Driver: "local"})
		m := confirmYes(t, previewP(t, volumesModel(t, volumes...)))

		wantArgv(t, fake, []string{"volume", "rm"}, "scratch", "spare", "tmpdata")
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 3 volumes")
	})
}

// A volume the engine refuses (a container took it since the preview, the recorded
// refusal of each configuration) is the partial bilan, with its reason.
func TestPruneVolumesPartialBilanSaysWhy(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recorded(t, "volumes", "rm-used", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				engineWith(t, shape, usersOf(shape, ociContainers()),
					exchange(refusal, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
				m := confirmYes(t, previewP(t, volumesModel(t, ociVolumes()...)))

				footerIsExactly(t, m, sharedcomponents.LevelWarning, "Removed 1 of 2 volumes — 1 could not be removed (in use)")
			})
		}
	})
}

// An image refused for a reason nobody explains is an Error that points at the logs, and
// no word of the engine's answer reaches the footer (canary in its stderr).
func TestPruneImagesBilanOfAnUnexplainedRefusalShowsNoEngineText(t *testing.T) {
	unknown := fakecli.Reply{Stderr: "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@host.example\n", Exit: 1}
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(unknown, "rmi", imgDangle2))
		m := confirmYes(t, previewP(t, imagesModel(t, ociImages()...)))

		footerIsExactly(t, m, sharedcomponents.LevelError, "Removed 1 of 2 images — 1 could not be removed (see logs)")
		canary.AssertAbsent(t,
			canary.Text("footer message", func() string { return m.footer.Text() }),
			canary.Text("rendered footer", func() string { return m.RenderFooter(180) }),
		)
	})
}

// ── Criterion 4: dangling, never unused ──────────────────────────────────────

// P on the Images tab says "dangling" and never "unused", in every place a user reads it:
// the confirmation, the help, the shortcut, the status while the engine is asked, and the
// footer after (nothing to prune, then the bilan). The behavior did not change; this keeps
// the words from drifting back.
func TestImagesPruneSaysDanglingNeverUnused(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{}, exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(fakecli.Reply{}, "rmi", imgDangle2))
		never := func(where, text string) {
			t.Helper()
			if strings.Contains(strings.ToLower(text), "unused") {
				t.Errorf("%s says \"unused\": %q", where, text)
			}
		}

		// The status while the engine is asked which containers use the images.
		m := imagesModel(t, ociImages()...)
		reading, cmd := step(t, m, testutil.Key(keymap.Prune))
		if got := reading.status().Text; got != "Pruning images…" {
			t.Errorf("status while the engine is asked = %q, want %q", got, "Pruning images…")
		}
		never("the status while pruning", reading.status().Text)
		m = drive(t, reading, cmd)

		// The confirmation.
		lines := modalLines(t, m)
		modal := strings.Join(lines, "\n")
		never("the confirmation", modal)
		if !slices.Contains(lines, "Remove these 2 dangling images?") {
			t.Errorf("the confirmation has no line %q; lines = %q", "Remove these 2 dangling images?", lines)
		}

		// The help: every entry of the Images tab, and the P one says dangling.
		sawDangling := false
		for _, kb := range m.GetHelpContent().KeyBindings {
			if !strings.Contains(kb.Key, "(Images)") {
				continue
			}
			// The u filter (OC-40) is about unused images, which is what it is called; the
			// words of P stay dangling.
			if kb.Key == "u (Images)" {
				continue
			}
			never("the help of "+kb.Key, kb.Description)
			if kb.Key == keymap.Prune+" (Images)" && strings.Contains(kb.Description, "dangling") {
				sawDangling = true
			}
		}
		if !sawDangling {
			t.Errorf("the help of %s (Images) does not say \"dangling\"", keymap.Prune)
		}

		// The shortcut of the header, in its enabled state, whatever the row.
		for _, s := range m.GetShortcuts() {
			if s.Key == keymap.Prune {
				never("the shortcut "+s.Key, s.Description)
			}
		}

		// The footer: the bilan, then the footer of a P that has nothing to remove.
		done := confirmYes(t, m)
		never("the bilan", done.footer.Text())
		footerIsExactly(t, done, sharedcomponents.LevelInfo, "Removed 2 images")
		none := imagesModel(t, docker.Image{ID: imgAPI, Repository: "api", Tag: "v1"})
		none, cmd = step(t, none, testutil.Key(keymap.Prune))
		none = drive(t, none, cmd)
		never("the footer of a P with nothing to remove", none.footer.Text())
	})
}

// ── Criterion 1, for images: the confirmation lists names and the count ──────

// The confirmation of the Images tab lists the dangling images the engine says nobody uses,
// and how many, not the tagged ones nor a dangling one a container was created from. It
// opens on No: enter alone closes it and removes nothing.
func TestPruneImagesConfirmationListsTheDanglingImagesAndDefaultsToNo(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, fakeUsers{})
		m := previewP(t, imagesModel(t, ociImages()...))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 2 dangling images?", imgDangle1, imgDangle2, "Exactly the items listed above will be removed."} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}
		for _, notWant := range []string{imgAPI, imgCache, imgInUse, "api:v1", "cache:v2"} {
			if slices.Contains(lines, notWant) {
				t.Errorf("the confirmation lists %q, which is not a dangling image nobody uses; lines = %q", notWant, lines)
			}
		}

		m, cmd := step(t, m, testutil.Key("enter"))
		m = drive(t, m, cmd)

		if m.confirmModal != nil {
			t.Error("enter on the confirmation as it opened did not close it")
		}
		if calls := destructive(fake); len(calls) != 0 {
			t.Errorf("enter alone ran %q: the confirmation must open on No", calls)
		}
	})
}

// ── Criterion 6, for images ──────────────────────────────────────────────────

// Eleven dangling images: the first eight by ID, not the ninth, `and 3 more`, and Yes
// removes the eleven (the argv proves it), the bilan counting them.
func TestPruneImagesConfirmationOfElevenShowsEightAndTheExactRest(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		images := danglingN(11)
		var ids []string
		var exchanges []fakecli.Exchange
		for _, img := range images {
			ids = append(ids, img.ID)
			exchanges = append(exchanges, exchange(fakecli.Reply{}, "rmi", img.ID))
		}
		fake := engineWith(t, shape, fakeUsers{}, exchanges...)
		m := previewP(t, imagesModel(t, images...))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 11 dangling images?", "and 3 more (not shown)", "These 11 will be removed, including the 3 not shown."} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}
		for i, id := range ids {
			if shown := slices.Contains(lines, id); shown != (i < 8) {
				t.Errorf("image %d (%s) shown = %v, want %v (the first eight only); lines = %q", i+1, id, shown, i < 8, lines)
			}
		}

		m = confirmYes(t, m)

		wantArgv(t, fake, []string{"rmi"}, ids...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 11 images")
	})
}
