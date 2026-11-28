package ociresources

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-28 (DEVDESK-826), criterion 1 of the story: `P` on Volumes opens a confirmation (No
// by default) that lists the volumes it will remove by name, marks the anonymous one and
// says `Their data cannot be recovered`.
//
// The words imposed by the criterion are `Their data cannot be recovered` and the fact
// that the anonymous volume is marked. PROPOSED (plan DEVDESK-824, section 6, Q4, to be
// validated): the mark is the first 12 digits, an ellipsis and ` (anonymous)`
// (`cdcdcdcdcdcd… (anonymous)`, because 64 digits plus the mark overflow an 80-column
// modal), and the sentence ends with a period on a line of its own, after the names and
// before `Exactly the items listed above will be removed.`.
//
// What is not on screen is as important: the label is for the eye only, `volume rm`
// receives the full name. Criteria 2 to 4 are held by prune_previewed_test.go
// (TestPruneVolumesRemovesOnlyTheUnusedOnesByNameAndNeverPrunes) and prune_bilan_test.go.
// No test here calls t.Parallel (the engine seams are global).

// anonFree is an anonymous volume nobody uses (anonVolume, of the shared fixtures, is held by
// a stopped container).
var anonFree = strings.Repeat("cd", 32)

const (
	dataLost       = "Their data cannot be recovered"                  // imposed by the criterion
	anonFreeLabel  = "cdcdcdcdcdcd… (anonymous)"                       // proposed (Q4)
	previewClosing = "Exactly the items listed above will be removed." // OC-22
)

// threeUnused is the table of criterion 1: pgdata, redis, a volume a stopped container
// holds and an anonymous one a stopped container holds are in use, and scratch, spare and
// an anonymous volume are not.
func threeUnused() []docker.Volume {
	return append(ociVolumes(), docker.Volume{Name: anonFree, Driver: "local"})
}

// ── Criterion 1 ──────────────────────────────────────────────────────────────

// Three unused volumes, one anonymous: the confirmation lists the names, marks the
// anonymous one, says the data is lost, and opens on No (enter alone removes nothing).
func TestPruneVolumesMarksTheAnonymousOneAndSaysItsDataIsLost(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usersOf(shape, ociContainers()))
		m := previewP(t, volumesModel(t, threeUnused()...))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 3 unused volumes?", "scratch", "spare", anonFreeLabel, previewClosing} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}

		// The warning, in a line of its own, after the names and before the closing statement.
		warn := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, dataLost) })
		if warn < 0 {
			t.Fatalf("the confirmation does not say %q; lines = %q", dataLost, lines)
		}
		if lines[warn] != dataLost+"." {
			t.Errorf("warning line = %q, want %q (proposed: ends with a period)", lines[warn], dataLost+".")
		}
		if names, closing := slices.Index(lines, anonFreeLabel), slices.Index(lines, previewClosing); names >= warn || warn >= closing {
			t.Errorf("positions: last name %d, warning %d, closing %d; want the warning between; lines = %q", names, warn, closing, lines)
		}

		// Only the anonymous volume is marked; the full 64 digits are not drawn.
		for _, l := range lines {
			if strings.Contains(l, "(anonymous)") && l != anonFreeLabel {
				t.Errorf("line %q carries the anonymous mark but is not the anonymous volume", l)
			}
			if strings.Contains(l, anonFree) {
				t.Errorf("line %q draws the 64 digits of the anonymous name; want the shortened label", l)
			}
			if l == anonVolume || strings.Contains(l, anonVolume[:12]) {
				t.Errorf("line %q is the anonymous volume a stopped container holds, which is not eligible", l)
			}
		}

		// No by default: enter alone closes it and runs nothing destructive.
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

// The warning is about the data of every volume the prune removes, not only of an
// anonymous one: a list of named volumes says it too, and marks nothing.
// (PROPOSED reading of the plan: `handleVolumePruneUsers` always passes the warning.)
func TestPruneVolumesSaysTheDataIsLostWithoutAnAnonymousOne(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usersOf(shape, ociContainers()))
		m := previewP(t, volumesModel(t, ociVolumes()...))

		lines := modalLines(t, m)
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, dataLost) }) {
			t.Errorf("the confirmation does not say %q; lines = %q", dataLost, lines)
		}
		if strings.Contains(strings.Join(lines, "\n"), "(anonymous)") {
			t.Errorf("a list of named volumes is marked anonymous; lines = %q", lines)
		}
	})
}

// With more than eight volumes the warning stays, and the count it gives for the rest is
// exact (OC-22 / OC-27 criterion 6 for volumes).
func TestPruneVolumesConfirmationOfElevenKeepsTheWarningAndTheExactRest(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		var volumes []docker.Volume
		for _, n := range []string{"v01", "v02", "v03", "v04", "v05", "v06", "v07", "v08", "v09", "v10"} {
			volumes = append(volumes, docker.Volume{Name: n, Driver: "local"})
		}
		volumes = append(volumes, docker.Volume{Name: anonFree, Driver: "local"})
		engineWith(t, shape, usersOf(shape, ociContainers()))
		m := previewP(t, volumesModel(t, volumes...))

		lines := modalLines(t, m)
		for _, want := range []string{"Remove these 11 unused volumes?", "and 3 more (not shown)", "These 11 will be removed, including the 3 not shown."} {
			if !slices.Contains(lines, want) {
				t.Errorf("the confirmation has no line %q; lines = %q", want, lines)
			}
		}
		warn := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, dataLost) })
		closing := slices.Index(lines, "These 11 will be removed, including the 3 not shown.")
		if warn < 0 || closing < 0 || warn > closing {
			t.Errorf("warning at %d, closing at %d; want the warning before the closing statement; lines = %q", warn, closing, lines)
		}
	})
}

// The label is for the eye only: Yes removes the three volumes by their full names, the
// anonymous one's 64 digits included, bare, never forced or pruned.
func TestTheAnonymousVolumeIsRemovedByItsFullName(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := engineWith(t, shape, usersOf(shape, ociContainers()),
			exchange(fakecli.Reply{}, "volume", "rm", "scratch"),
			exchange(fakecli.Reply{}, "volume", "rm", "spare"),
			exchange(fakecli.Reply{}, "volume", "rm", anonFree))
		m := previewP(t, volumesModel(t, threeUnused()...))

		if want := []string{"scratch", "spare", anonFree}; !slices.Equal(m.pruneTargets, want) {
			t.Errorf("frozen targets = %q, want the full names %q", m.pruneTargets, want)
		}
		m = confirmYes(t, m)

		wantArgv(t, fake, []string{"volume", "rm"}, "scratch", "spare", anonFree)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 3 volumes")
	})
}

// ── The pure functions ───────────────────────────────────────────────────────

// An anonymous volume is 64 lowercase hexadecimal digits, nothing else (the definition of
// internal/docker/identifier.go and of the tests' anonVolume).
func TestAnAnonymousVolumeIsSixtyFourLowercaseHex(t *testing.T) {
	hex63 := strings.Repeat("a", 63)
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"64 lowercase hex", anonFree, true},
		{"64 digits only", strings.Repeat("0", 64), true},
		{"mixed hex", strings.Repeat("0123456789abcdef", 4), true},
		{"63 digits", hex63, false},
		{"65 digits", hex63 + "ab", false},
		{"uppercase hex", strings.Repeat("AB", 32), false},
		{"one uppercase digit", "A" + strings.Repeat("a", 63), false},
		{"not hex", strings.Repeat("g", 64), false},
		{"a name", "pgdata", false},
		{"64 characters with a dash", strings.Repeat("a", 31) + "-" + strings.Repeat("a", 32), false},
		{"64 characters with a dot", strings.Repeat("a", 31) + "." + strings.Repeat("a", 32), false},
		{"empty", "", false},
		{"trailing newline", anonFree + "\n", false},
		{"surrounding space", " " + anonFree[1:], false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := anonymousVolume(tt.in); got != tt.want {
				t.Errorf("anonymousVolume(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// The label of an anonymous volume is its first 12 digits, an ellipsis and the mark
// (PROPOSED, Q4); any other name is drawn as it is.
func TestVolumePreviewLabel(t *testing.T) {
	tests := map[string]string{
		anonFree:                              "cdcdcdcdcdcd… (anonymous)",
		anonVolume:                            "abababababab… (anonymous)",
		strings.Repeat("0123456789abcdef", 4): "0123456789ab… (anonymous)",
		"scratch":                             "scratch",
		"projectname_database_data":           "projectname_database_data",
		strings.Repeat("a", 63):               strings.Repeat("a", 63),
		strings.Repeat("AB", 32):              strings.Repeat("AB", 32),
	}
	for in, want := range tests {
		if got := volumePreviewLabel(in); got != want {
			t.Errorf("volumePreviewLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
