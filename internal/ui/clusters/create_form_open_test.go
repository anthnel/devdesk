package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan: `N` opens the creation form, which IS the
// confirmation (G1). These tests hold what opens, what the fields propose and how the profile and the
// name follow each other (G2 to G4, G13).

const noteOwnProfiles = "Your own profiles go under kubernetes.profiles in the configuration"

func TestNOpensTheFormWithTheDefaultProfileAndAFreeName(t *testing.T) {
	m, _ := ready(t, config.Default(),
		rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk), rowOf(clusterOf("dev-2", 1, 0), cluster.OriginDevDesk))
	useCount := useSensitivity(t, nothingIsSensitive)

	m, cmd := formOpened(t, m)

	if got, want := m.GetTitle(), theme.IconKubernetes+" Clusters "+theme.IconChevronRight+" New cluster"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got := profileValue(t, m); got != cluster.DefaultProfileLabel {
		t.Errorf("Profile = %q, want %q", got, cluster.DefaultProfileLabel)
	}
	if got := nameValue(t, m); got != "dev-3" {
		t.Errorf("Name = %q, want the first free name dev-3 (dev and dev-2 are listed)", got)
	}
	// With no profile of the user the focus starts on Name (G3): the one thing to decide.
	wantLine(t, m, field("Name", true)+theme.IconChevronRight)
	wantLine(t, m, field("Profile", false)+theme.IconSelect)
	if !m.InEditMode() {
		t.Error("InEditMode() = false with the form open: the router would take letters and ? for itself")
	}
	if got := m.GetFooterHeight(); got != 2 {
		t.Errorf("GetFooterHeight() = %d, want 2 (the blank line and the message)", got)
	}

	keys := m.GetShortcuts()
	if len(keys) != 3 {
		t.Fatalf("%d shortcuts, want exactly the three of the form: %+v", len(keys), keys)
	}
	for i, want := range []struct {
		key, desc string
		disabled  bool
	}{{"←→", "Change profile", true}, {"enter", "Confirm", false}, {"esc", "Cancel", false}} {
		if keys[i].Key != want.key || keys[i].Description != want.desc || keys[i].Disabled != want.disabled {
			t.Errorf("shortcut %d = %+v, want %+v (←→ is greyed with the default profile alone)", i, keys[i], want)
		}
	}

	// Alone, the default profile leaves nothing to change: ←→ stays greyed on the Profile field too.
	if on := pressEach(t, m, "up", "up", "up"); !on.GetShortcuts()[0].Disabled {
		t.Error("←→ Change profile is lit on Profile although there is only one profile")
	}

	// The checks come back in a Cmd, and none ran in Update (Rule 110).
	if *useCount != 0 {
		t.Errorf("%d mount reads in Update, want 0", *useCount)
	}
	if _, ok := firstOf[ProfileChecksMsg](quickMsgs(cmd)); !ok {
		t.Error("the opening returned no Cmd that checks the profiles")
	}
	if !strings.Contains(buttonLine(m), "Checking the profile...") {
		t.Errorf("button = %q, want it to say the profile is being checked", buttonLine(m))
	}
}

func TestTheProfilesAreTheDefaultThenTheContextsInFileOrder(t *testing.T) {
	cfg := configWith(profileNamed("ci", "control-plane"), profileNamed("big", "control-plane", "control-plane", "worker"))
	m, _ := ready(t, cfg)
	m = openedChecked(t, m)

	// With a profile of the user the focus starts on Profile.
	wantLine(t, m, field("Profile", true)+theme.IconSelect)
	if got := profileValue(t, m); got != cluster.DefaultProfileLabel || nameValue(t, m) != "dev" {
		t.Fatalf("Profile %q, Name %q, want the default profile and dev first", profileValue(t, m), nameValue(t, m))
	}
	for _, step := range []struct{ key, profile, name string }{
		{"right", "ci", "ci"}, {"right", "big", "big"}, {"right", cluster.DefaultProfileLabel, "dev"},
		{"left", "big", "big"}, {"left", "ci", "ci"}, {"left", cluster.DefaultProfileLabel, "dev"},
	} {
		m, _ = press(t, m, step.key)
		if profileValue(t, m) != step.profile || nameValue(t, m) != step.name {
			t.Fatalf("after %q: Profile %q, Name %q, want %q and %q", step.key, profileValue(t, m), nameValue(t, m), step.profile, step.name)
		}
	}
	if shortcut := m.GetShortcuts()[0]; shortcut.Disabled {
		t.Error("←→ is greyed on the Profile field with three choices")
	}

	// A name the user typed is kept when the profile changes (G4).
	m = pressEach(t, m, "down", "down", "down")
	m = typeText(t, m, "x")
	m = pressEach(t, m, "up", "up", "up", "right")
	if got := nameValue(t, m); got != "devx" {
		t.Errorf("Name = %q after a profile step, want the typed devx kept", got)
	}
	// ←→ is greyed on Name: the keys move the cursor there.
	m = pressEach(t, m, "down", "down", "down")
	if !m.GetShortcuts()[0].Disabled {
		t.Error("←→ Change profile is lit while the focus is on Name")
	}
}

// A list that arrives after the form opened recomputes a name nobody edited; it never touches an edited one.
func TestAListArrivingLaterRecomputesAPristineName(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = openedChecked(t, m)
	if got := nameValue(t, m); got != "dev" {
		t.Fatalf("Name = %q, want dev", got)
	}

	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)}})

	if got := nameValue(t, m); got != "dev-2" {
		t.Errorf("Name = %q after dev appeared, want dev-2: a proposal nobody edited follows the list", got)
	}
}

func TestAnEditedNameIsKept(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = openedChecked(t, m)
	m = typeText(t, m, "x")
	if got := nameValue(t, m); got != "devx" {
		t.Fatalf("Name = %q, want devx", got)
	}

	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("devx", 1, 0), cluster.OriginDevDesk)}})

	if got := nameValue(t, m); got != "devx" {
		t.Errorf("Name = %q after a list, want the edited name kept (a name taken is said at Create)", got)
	}
}

// What is being created and what a left kubeconfig holds is taken too, in the proposal.
func TestTheProposalAvoidsWhatIsBeingCreatedAndWhatIsLeftOnDisk(t *testing.T) {
	m, _ := ready(t, config.Default())
	reg := newRegistryAt(startAt)
	reg.start(reg.provision("other", "dev"), "dev") // another context: the cluster lives on the engine
	m = feed(t, m, reg.changed(ctxName))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Dedicated: map[string]cluster.DedicatedFile{
		"dev-2": cluster.DedicatedHeld, "dev-3": cluster.DedicatedOther, "dev-4": cluster.DedicatedResidue,
	}})

	m = openedChecked(t, m)

	if got := nameValue(t, m); got != "dev-4" {
		t.Errorf("Name = %q, want dev-4: dev is being created, dev-2 and dev-3 hold a kubeconfig, a residue (dev-4) is replaced by Create", got)
	}
}

func TestAnInvalidProfileIsNotOfferedAndTheFormSaysSo(t *testing.T) {
	bad := profileNamed("Not A Valid Name", "control-plane")
	for _, tc := range []struct {
		name string
		cfg  *config.Config
		note string
	}{
		{"one invalid", configWith(profileNamed("ci", "control-plane"), bad),
			"1 profile of this context is not valid and is not offered — see the configuration view"},
		{"two invalid", configWith(profileNamed("ci", "control-plane"), bad, bad),
			"2 profiles of this context are not valid and are not offered — see the configuration view"},
		{"only invalid ones", configWith(bad),
			"1 profile of this context is not valid and is not offered — see the configuration view"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := ready(t, tc.cfg)
			m = openedChecked(t, m)
			if l := wantLine(t, m, tc.note); l != "    "+tc.note {
				t.Errorf("note line = %q, want it indented by 4 under Profile", l)
			}
			wantNoLine(t, m, noteOwnProfiles)
			// An invalid profile is never a choice.
			for range 4 {
				m, _ = press(t, m, "up")
				m, _ = press(t, m, "right")
				if got := profileValue(t, m); strings.Contains(got, "Not A Valid") {
					t.Fatalf("the invalid profile is offered: %q", got)
				}
			}
		})
	}
}

// R10a: the profile of a user who has none is told where they go, once, and that note gives way to the
// one about dropped profiles.
func TestTheProfileFieldSaysItsPosition(t *testing.T) {
	t.Run("three choices", func(t *testing.T) {
		cfg := configWith(profileNamed("ci", "control-plane"), profileNamed("big", "control-plane"))
		m, _ := ready(t, cfg)
		m = openedChecked(t, m)
		if l := wantLine(t, m, "Profile "+theme.IconSelect); !strings.HasSuffix(l, "(1 of 3)") {
			t.Errorf("Profile line = %q, want the position (1 of 3) after the value", l)
		}
		m, _ = press(t, m, "right")
		if l := wantLine(t, m, "Profile "+theme.IconSelect); !strings.HasSuffix(l, "(2 of 3)") {
			t.Errorf("Profile line = %q, want (2 of 3)", l)
		}
		wantNoLine(t, m, noteOwnProfiles)
	})
	t.Run("one choice", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		m = openedChecked(t, m)
		l := wantLine(t, m, "Profile "+theme.IconSelect)
		if strings.Contains(l, " of ") {
			t.Errorf("Profile line = %q: one choice has no position", l)
		}
		if note := wantLine(t, m, noteOwnProfiles); note != "    "+noteOwnProfiles {
			t.Errorf("note line = %q, want it indented by 4", note)
		}
	})
	t.Run("one choice and a dropped profile", func(t *testing.T) {
		m, _ := ready(t, configWith(profileNamed("Not A Valid Name", "control-plane")))
		m = openedChecked(t, m)
		wantLine(t, m, "is not valid and is not offered")
		wantNoLine(t, m, noteOwnProfiles)
	})
	t.Run("the select icon stays, and no arrows are drawn around the value", func(t *testing.T) {
		for _, cfg := range []*config.Config{config.Default(), configWith(profileNamed("ci", "control-plane"))} {
			m, _ := ready(t, cfg)
			m = openedChecked(t, m)
			wantLine(t, m, "Profile "+theme.IconSelect)
			if body := bodyText(m); strings.ContainsAny(body, "‹›") {
				t.Errorf("the body holds a guillemet (Rule 132 draws the icon, not arrows): %q", body)
			}
		}
	})
}

func TestOpeningTheFormReadsTheFailure(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = fed(t, m)
	m = feed(t, m, jobs.ChangedMsg{Context: ctxName, Failures: []jobs.Failure{provisionFailure(7, "dev", ctxName)}})
	if !strings.Contains(m.status().Text, "Failed to provision") {
		t.Fatal("setup: the failure is not said")
	}

	m = openedChecked(t, m)
	m, _ = press(t, m, "esc")

	if m.form != nil {
		t.Fatal("esc did not close the form")
	}
	if st := m.status(); strings.Contains(st.Text, "Failed to provision") {
		t.Errorf("status() = %q after the form was open: the user had the failure in front of them", st.Text)
	}
}

// The form needs a backend and a tool: with none, N is greyed (Rule 130) and no form opens.
func TestNDoesNotOpenAFormBeforeTheRouterAnswered(t *testing.T) {
	m := modelWithConfig(t, config.Default())
	m, _ = press(t, m, "N")
	if m.form != nil {
		t.Error("the form opened before the router said anything about the prerequisites")
	}
	if got := m.footer.Text(); got != reasonDetecting {
		t.Errorf("footer = %q, want %q", got, reasonDetecting)
	}
}
