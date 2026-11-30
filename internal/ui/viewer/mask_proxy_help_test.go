package viewer

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// OC-63a1 (DEVDESK-880), step 1: the help of the viewer says which names are masked ("when its name
// contains TOKEN, SECRET, ..."). PROXY joined the default patterns, so the sentence must list it: a help
// that names five patterns while six apply would send the reader to look for a secret that is hidden.

func TestTheHelpListsEveryDefaultMaskedPattern(t *testing.T) {
	var masked string
	for _, s := range jsonModel(t).GetHelpContent().Sections {
		if s.Title == "Masked values" {
			masked = s.Body
		}
	}
	if masked == "" {
		t.Fatal("the viewer's help has no Masked values section")
	}
	for _, pattern := range secretenv.DefaultPatterns() {
		if !strings.Contains(masked, pattern) {
			t.Errorf("the Masked values section does not name the default pattern %s", pattern)
		}
	}
}
