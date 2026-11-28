package ociresources

import (
	"errors"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), criteria 2 to 4: `D` on an image, a volume or a network that a
// container uses, stopped ones included, says why in the footer (level Warning) WITHOUT
// asking the engine, and the key is greyed with the same reason (Rule 130: one
// computation for the header and the handler).
//
// What the code does today (and these tests fail on): `D` always opens the
// confirmation, and the engine's refusal comes after the `rm`. Expected:
//
//   - the sentence is components.InUseRefusal of the snapshot (ContainerUsageMsg) the
//     view holds: image `Cannot delete nginx:1.27: used by api, web — delete them first`
//     (an untagged image is named by its short ID; beyond three names, `and N more`),
//     volume `Cannot delete volume pgdata: used by db`, network `Cannot delete network
//     appnet: used by api, web`. The names are the engine's sorted names: the story's
//     example order (`web, api`) is not the order the docker layer gives;
//   - a pressed `D` that refuses opens no modal and runs nothing: the journal of the fake
//     engine is the same before and after, and the Cmd it returns is only the footer's
//     timer;
//   - an unknown usage (never read, or the last read failed) is not "unused" and is not
//     "used": `D` stays enabled and opens today's confirmation; the engine's own refusal
//     stays the net (no force);
//   - the set of keys the header advertises does not change from one state to another.
//
// The names go through components.Printable in InUseRefusal (its own test).

// refusalCase is one row `D` refuses, with the exact footer sentence.
type refusalCase struct {
	name string
	pick func(*testing.T, Model) Model
	want string
}

func imageRefusals() []refusalCase {
	return []refusalCase{
		{"two users", func(t *testing.T, m Model) Model { return selectImageID(t, m, imgNginx) },
			"Cannot delete nginx:1.27: used by api, web — delete them first"},
		{"more than three users", func(t *testing.T, m Model) Model { return selectImageID(t, m, imgRedis) },
			"Cannot delete redis:7: used by r1, r2, r3 and 2 more — delete them first"},
		{"an image with no tag is named by its short ID", func(t *testing.T, m Model) Model { return selectImageID(t, m, imgNoTag) },
			"Cannot delete " + imgNoTag + ": used by tmp — delete it first"},
	}
}

func volumeRefusals() []refusalCase {
	return []refusalCase{{"a stopped container mounts it", func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "pgdata") },
		"Cannot delete volume pgdata: used by db"}}
}

func networkRefusals() []refusalCase {
	return []refusalCase{{"two containers are connected", func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "appnet") },
		"Cannot delete network appnet: used by api, web"}}
}

// pressDeleteWithoutTheEngine presses D and checks nothing reached the engine: no modal,
// the journal is what it was, and the Cmd holds nothing but the footer's timer.
func pressDeleteWithoutTheEngine(t *testing.T, m Model, fake *fakecli.Fake) Model {
	t.Helper()
	before := len(fake.Invocations())

	m, cmd := step(t, m, testutil.Key(keymap.Delete))
	for _, msg := range testutil.Msgs(cmd) {
		if _, timer := msg.(sharedcomponents.ClearFooterMsg); !timer {
			t.Errorf("D returned %T: the refusal needs nothing from the engine", msg)
		}
	}

	if m.confirmModal != nil {
		t.Error("D opened the confirmation for something a container uses")
	}
	if after := fake.Invocations(); len(after) != before {
		t.Errorf("D called the engine: %+v", after[before:])
	}
	return m
}

func wantRefusal(t *testing.T, m Model, want string) {
	t.Helper()
	footerIs(t, m, sharedcomponents.LevelWarning)
	if got := m.footer.Text(); got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
}

// ── Criterion 2: images ──────────────────────────────────────────────────────

func TestDeletingAnImageInUseNamesItsContainersWithoutCallingTheEngine(t *testing.T) {
	for _, c := range imageRefusals() {
		t.Run(c.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
				m := c.pick(t, withUsage(t, usageImagesModel(t)))

				m = pressDeleteWithoutTheEngine(t, m, fake)

				wantRefusal(t, m, c.want)
			})
		})
	}
}

// ── Criterion 3: volumes ─────────────────────────────────────────────────────

func TestDeletingAVolumeUsedByAStoppedContainer(t *testing.T) {
	for _, c := range volumeRefusals() {
		t.Run(c.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
				m := c.pick(t, withUsage(t, usageVolumesModel(t)))

				m = pressDeleteWithoutTheEngine(t, m, fake)

				wantRefusal(t, m, c.want)
			})
		})
	}
}

// ── Criterion 4: networks ────────────────────────────────────────────────────

func TestDeletingANetworkNamesTheConnectedContainers(t *testing.T) {
	for _, c := range networkRefusals() {
		t.Run(c.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				fake := engineWith(t, shape, usageReplies(shape, usageMachine()))
				m := c.pick(t, withUsage(t, usageNetworksModel(t)))

				m = pressDeleteWithoutTheEngine(t, m, fake)

				wantRefusal(t, m, c.want)
			})
		})
	}
}

// ── Rule 130: greyed with the reason, enabled when unknown ───────────────────

// tabCase is one tab: how to build its view, the key that is refused, the rows that are
// used and free.
type tabCase struct {
	name       string
	model      func(*testing.T) Model
	used, free func(*testing.T, Model) Model
}

func tabCases() []tabCase {
	return []tabCase{
		{"images", usageImagesModel,
			func(t *testing.T, m Model) Model { return selectImageID(t, m, imgNginx) },
			func(t *testing.T, m Model) Model { return selectImageID(t, m, imgFree) }},
		{"volumes", usageVolumesModel,
			func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "pgdata") },
			func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "spare") }},
		{"networks", usageNetworksModel,
			func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "appnet") },
			func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "lonely") }},
	}
}

func deleteShortcut(m Model) shortcut.Shortcuts { return m.GetShortcuts() }

// A row something uses: `D` is advertised and greyed. A row nobody uses, and a usage not
// known (never read, or the last read failed): `D` acts.
func TestDeleteIsGreyedWhenInUseAndEnabledWhenUnknown(t *testing.T) {
	for _, tab := range tabCases() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				engineWith(t, shape, usageReplies(shape, usageMachine()))
				known := withUsage(t, tab.model(t))
				failed := feed(t, known, ContainerUsageMsg{Err: errors.New("the read failed")})

				states := []struct {
					name    string
					m       Model
					greyed  bool
					comment string
				}{
					{"in use", tab.used(t, known), true, "a container uses it"},
					{"free", tab.free(t, known), false, "nobody uses it"},
					{"usage never read", tab.used(t, tab.model(t)), false, "not knowing is not knowing it is a no"},
					{"last read failed", tab.used(t, failed), false, "a failed read is unknown, not unused and not used"},
				}
				for _, s := range states {
					if !testutil.HasShortcut(deleteShortcut(s.m), keymap.Delete) {
						t.Errorf("%s: D is not advertised at all: a key is greyed, never dropped", s.name)
						continue
					}
					if got := testutil.ShortcutDisabled(deleteShortcut(s.m), keymap.Delete); got != s.greyed {
						t.Errorf("%s: D greyed = %v, want %v (%s)", s.name, got, s.greyed, s.comment)
					}
				}
			})
		})
	}
}

// The header does not move: whichever state the row is in, the same keys are advertised in
// the same order.
func TestTheKeySetDoesNotChange(t *testing.T) {
	for _, tab := range tabCases() {
		t.Run(tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				engineWith(t, shape, usageReplies(shape, usageMachine()))
				known := withUsage(t, tab.model(t))

				used := testutil.ShortcutKeys(deleteShortcut(tab.used(t, known)))
				free := testutil.ShortcutKeys(deleteShortcut(tab.free(t, known)))
				unknown := testutil.ShortcutKeys(deleteShortcut(tab.used(t, tab.model(t))))

				if !slices.Equal(used, free) || !slices.Equal(used, unknown) {
					t.Errorf("keys differ between states: in use %v, free %v, unknown %v", used, free, unknown)
				}
			})
		})
	}
}

// A usage that arrives after the first press changes what the next press does, with no
// other event: the model reads the snapshot, nothing is kept from the moment the row was
// drawn. (The usage is replaced, not merged.)
func TestANewSnapshotReplacesTheOldOne(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		m := selectImageID(t, withUsage(t, usageImagesModel(t)), imgNginx)
		if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
			t.Fatal("setup: nginx should be in use")
		}

		// The two containers were removed since: the next snapshot says nobody uses it.
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()[2:]))
		m = withUsage(t, m)

		if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
			t.Error("D is still greyed after a snapshot that says nobody uses the image")
		}
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.confirmModal == nil {
			t.Error("D opened no confirmation for an image the new snapshot says is free")
		}
		if calls := destructive(fake); len(calls) != 0 {
			t.Errorf("ran %q before any confirmation", calls)
		}
	})
}

// ── Unknown usage: today's confirmation ──────────────────────────────────────

// With no usage (or a failed read) `D` opens the confirmation as it does today, asks the
// engine for nothing until Yes, and then runs the bare argv.
func TestUnknownUsageOpensTheConfirmation(t *testing.T) {
	cases := []struct {
		tab  tabCase
		pick func(*testing.T, Model) Model
		argv func() []string
	}{
		{tabCases()[0], func(t *testing.T, m Model) Model { return selectImageID(t, m, imgNginx) }, func() []string { return []string{"rmi", imgNginx} }},
		{tabCases()[1], func(t *testing.T, m Model) Model { return selectVolumeName(t, m, "pgdata") }, func() []string { return []string{"volume", "rm", "pgdata"} }},
		{tabCases()[2], func(t *testing.T, m Model) Model { return selectNetworkName(t, m, "appnet") }, nil},
	}
	for _, c := range cases {
		t.Run(c.tab.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				var exchanges []fakecli.Exchange
				if c.argv != nil {
					exchanges = append(exchanges, fakecli.Exchange{Args: c.argv()})
				}
				fake := engineWith(t, shape, usageReplies(shape, usageMachine()), exchanges...)
				m := c.pick(t, c.tab.model(t))

				m, _ = step(t, m, testutil.Key(keymap.Delete))

				if m.confirmModal == nil {
					t.Fatalf("D opened no confirmation with the usage unknown; footer = %q", m.footer.Text())
				}
				if calls := destructive(fake); len(calls) != 0 {
					t.Errorf("opening the confirmation ran %q", calls)
				}
			})
		})
	}
}

// ── The target is frozen when the confirmation opens ─────────────────────────

// The list reloads while the confirmation is open and a row that comes first appears: the
// cursor, an index, now points at another row. Yes removes the item the confirmation named.
func TestTheConfirmedTargetIsFrozen(t *testing.T) {
	t.Run("image", func(t *testing.T) {
		eachEngine(t, func(t *testing.T, shape engine.Shape) {
			fake := engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(fakecli.Reply{}, "rmi", imgFree))
			m := selectImageID(t, usageImagesModel(t), imgFree)
			m, _ = step(t, m, testutil.Key(keymap.Delete))
			if m.confirmModal == nil {
				t.Fatal("D opened no confirmation")
			}

			m = feed(t, m, ImagesListMsg{Images: append([]docker.Image{{ID: "aaaaaaaaaaaa", Repository: "aaa", Tag: "1"}}, usageImages()...)})
			if img := m.getSelectedImage(); img == nil || img.ID == imgFree {
				t.Fatalf("setup: the cursor still points at the image (%v), the list did not shift it", img)
			}
			confirmYes(t, m)

			wantArgv(t, fake, []string{"rmi"}, imgFree)
		})
	})
	t.Run("volume", func(t *testing.T) {
		eachEngine(t, func(t *testing.T, shape engine.Shape) {
			fake := engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
			m := selectVolumeName(t, usageVolumesModel(t), "spare")
			m, _ = step(t, m, testutil.Key(keymap.Delete))
			if m.confirmModal == nil {
				t.Fatal("D opened no confirmation")
			}

			m = feed(t, m, VolumesListMsg{Volumes: append([]docker.Volume{{Name: "aaa", Driver: "local"}}, usageVolumes()...)})
			if v := m.getSelectedVolume(); v == nil || v.Name == "spare" {
				t.Fatalf("setup: the cursor still points at the volume (%v), the list did not shift it", v)
			}
			confirmYes(t, m)

			wantArgv(t, fake, []string{"volume", "rm"}, "spare")
		})
	})
	t.Run("network", func(t *testing.T) {
		eachEngine(t, func(t *testing.T, shape engine.Shape) {
			fake := engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(fakecli.Reply{}, "network", "rm", netLonely))
			m := selectNetworkName(t, usageNetworksModel(t), "lonely")
			m, _ = step(t, m, testutil.Key(keymap.Delete))
			if m.confirmModal == nil {
				t.Fatal("D opened no confirmation")
			}

			m = feed(t, m, NetworksListMsg{Networks: append([]docker.Network{{ID: "aaaaaaaaaaa1", Name: "aaa", Driver: "bridge", Scope: "local"}}, usageNetworks()...)})
			if n := m.getSelectedNetwork(); n == nil || n.ID == netLonely {
				t.Fatalf("setup: the cursor still points at the network (%v), the list did not shift it", n)
			}
			confirmYes(t, m)

			wantArgv(t, fake, []string{"network", "rm"}, netLonely)
		})
	})
}

// A Msg other than the keys is never read as one: the snapshot message of a view that
// holds a modal does not close it or open another.
func TestAUsageAnswerDoesNotTouchAnOpenConfirmation(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		m := selectImageID(t, usageImagesModel(t), imgFree)
		m, _ = step(t, m, testutil.Key(keymap.Delete))
		if m.confirmModal == nil {
			t.Fatal("D opened no confirmation")
		}

		m = withUsage(t, m)

		if m.confirmModal == nil {
			t.Error("a usage answer closed the confirmation the user is reading")
		}
	})
}
