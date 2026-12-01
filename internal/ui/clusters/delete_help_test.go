package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-65b (DEVDESK-883), step B5, Rule 114: the help says what D does now, in the list and in the
// confirmation, and cites only keys the view acts on (help_keys_test.go tries them in the list and in two
// states of the confirmation). The sentences are the plan's (B5); the rest is held by keywords so the
// wording stays the writer's.

func deleteBinding(t *testing.T, m Model) string {
	t.Helper()
	for _, b := range m.GetHelpContent().KeyBindings {
		if b.Key == keymap.Delete {
			return b.Description
		}
	}
	t.Fatal("the help has no binding for D")
	return ""
}

func TestTheHelpSaysWhatDDoes(t *testing.T) {
	for name, m := range map[string]Model{
		"the clusters": loaded(t, threeClusters()...),
		"the nodes":    openedDev(t),
	} {
		t.Run(name, func(t *testing.T) {
			flat := strings.Join(strings.Fields(deleteBinding(t, m)), " ")
			for _, want := range []string{
				"Delete the selected cluster",
				"type its name",
				"esc",
				"~/.kube/config is not changed",
				"cannot be stopped",
			} {
				if !strings.Contains(flat, want) {
					t.Errorf("the binding of D lacks %q: %q", want, flat)
				}
			}
			if strings.Contains(strings.ToLower(flat), "not available yet") {
				t.Errorf("the binding of D still says it is not available yet: %q", flat)
			}
		})
	}
	desc := strings.ToLower(loaded(t).GetHelpContent().Description)
	if strings.Contains(desc, "deleting a cluster is not available yet") || strings.Contains(desc, "not available yet") {
		t.Errorf("the description still says deleting is not available: %q", desc)
	}
	if !strings.Contains(desc, "deleting") {
		t.Errorf("the description says nothing of deleting: %q", desc)
	}
}

func deletingSection(t *testing.T) string {
	t.Helper()
	for _, s := range loaded(t, threeClusters()...).GetHelpContent().Sections {
		if s.Title == "Deleting a cluster" {
			return s.Body
		}
	}
	t.Fatal("the help has no \"Deleting a cluster\" section")
	return ""
}

func TestTheHelpExplainsTheConfirmationAndTheRestartAfterATimeout(t *testing.T) {
	body := deletingSection(t)
	flat := strings.Join(strings.Fields(body), " ")
	for _, want := range []string{
		"↓", "enter", "esc", // the keys of the confirmation, tried by help_keys_test.go
		"case", "spaces", // what the line above the buttons says about a name that does not match
		":jobs", // the deletion waits for its turn, and is followed there
		cluster.MsgDeleteTimeout,
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the section \"Deleting a cluster\" lacks %q:\n%s", want, body)
		}
	}
	if !strings.Contains(strings.ToLower(flat), "again") {
		t.Errorf("the section does not say that deleting again finishes a deletion that timed out:\n%s", body)
	}
	if toolWord.MatchString(flat) {
		t.Errorf("the section names the cluster tool:\n%s", body)
	}
}
