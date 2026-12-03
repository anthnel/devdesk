package clusters

import (
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// OC-63a2 (DEVDESK-880), step 14 of the amended plan: the help of the view says what N does now, and the
// section "Creating a cluster" tells what a user needs before pressing Create (Rule 114: it cites only keys
// the view acts on, help_keys_test.go). The exact sentences are the plan's (E, "Aide de la vue"); the rest
// is held by keywords so the wording stays the writer's.

func TestTheHelpSaysWhatNOpens(t *testing.T) {
	content := loaded(t, threeClusters()...).GetHelpContent()
	var binding string
	for _, b := range content.KeyBindings {
		if b.Key == keymap.New {
			binding = b.Description
		}
	}
	for _, want := range []string{"form", "profile", "name", "warnings", "background", "Greyed"} {
		if !strings.Contains(binding, want) {
			t.Errorf("the binding of N is %q, want it to mention %q", binding, want)
		}
	}
	if strings.Contains(strings.ToLower(binding), "not available yet") {
		t.Errorf("the binding of N still says it is not available yet: %q", binding)
	}
	if desc := content.Description; regexp.MustCompile(`(?i)creating[^.;]*not available yet`).MatchString(desc) {
		t.Errorf("the description still says creating is not available yet: %q", desc)
	}
}

func creatingSection(t *testing.T) string {
	t.Helper()
	for _, s := range loaded(t, threeClusters()...).GetHelpContent().Sections {
		if s.Title == "Creating a cluster" {
			return s.Body
		}
	}
	t.Fatal("the help has no \"Creating a cluster\" section")
	return ""
}

func TestTheHelpSaysHowToAvoidTheProxyWarning(t *testing.T) {
	body := creatingSection(t)
	flatBody := strings.Join(strings.Fields(body), " ")
	for _, want := range []string{
		"To avoid it, create the cluster from a shell where the proxy variables carry no credentials.",
		"In the form, every letter and ? are text: open this help from the list.",
	} {
		if !strings.Contains(flatBody, want) {
			t.Errorf("the section \"Creating a cluster\" lacks the sentence %q:\n%s", want, body)
		}
	}
}

func TestTheCreatingSectionSaysWhatAUserMustKnow(t *testing.T) {
	body := strings.ToLower(creatingSection(t))
	for _, keyword := range []string{
		"default profile",     // what it is, and that it is never saved
		"kubernetes.profiles", // where one's own profiles go
		"warning",             // the warnings are read before Create
		":jobs",               // the others wait there, and a queued one can be stopped there
		"at a time",           // a single cluster operation runs at once
		"stopped from :jobs",  // a creation in progress is stopped from :jobs (OC-64a2), no key of this view
		"does not stop it",    // quitting DevDesk does not stop it
		"credentials",         // the proxy warning
		"usually",             // the duration
	} {
		if !strings.Contains(body, keyword) {
			t.Errorf("the section \"Creating a cluster\" does not mention %q:\n%s", keyword, body)
		}
	}
}

// The help is the same in every state (it is opened from the list), and the keys of the list it cites are
// still the list's.
func TestTheHelpDoesNotChangeWithTheForm(t *testing.T) {
	m, _ := ready(t, config.Default())
	closed := m.GetHelpContent()
	m, _ = formOpened(t, m)
	open := m.GetHelpContent()
	if len(closed.Sections) != len(open.Sections) || closed.Title != open.Title {
		t.Errorf("the help of the form (%d sections) differs from the help of the list (%d)", len(open.Sections), len(closed.Sections))
	}
}
