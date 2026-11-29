package viewer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-44 (DEVDESK-855): a maskable source may name what it hides (viewer.MaskLabeled). A volume
// inspect hides options, not environment values: the header and the footer say so, and a source
// that does not say keeps the wording of OC-13.

// labeledSource is a maskable source of options.
type labeledSource struct{ maskableSource }

func (labeledSource) MaskLabels() (header, noun string) { return "Options", "option" }

func TestAMaskLabeledSourceNamesWhatItHidesInTheHeaderAndTheFooter(t *testing.T) {
	m := open(t, labeledSource{newMaskable(maskFixture)})

	if value, ok := envHeader(m, "Options"); !ok || value != "masked (1)" {
		t.Errorf("header Options = %q (present %v), want masked (1)", value, ok)
	}
	if _, ok := envHeader(m, "Env"); ok {
		t.Error("the header still says Env for a source of options")
	}
	if footer := ansi.Strip(m.RenderFooter(120)); !strings.Contains(footer, "1 option value masked") {
		t.Errorf("footer = %q, want it to count the option values", footer)
	}

	m = feed(t, m, testutil.Key("m"))
	if value, _ := envHeader(m, "Options"); value != "revealed (1)" {
		t.Errorf("header Options after m = %q, want revealed (1)", value)
	}
	if footer := ansi.Strip(m.RenderFooter(120)); !strings.Contains(footer, "Option values revealed") {
		t.Errorf("footer after m = %q, want it to say option values are revealed", footer)
	}
}

func TestASourceWithoutLabelsKeepsTheEnvironmentWording(t *testing.T) {
	m := open(t, newMaskable(maskFixture))

	if value, ok := envHeader(m, "Env"); !ok || value != "masked (1)" {
		t.Errorf("header Env = %q (present %v), want masked (1)", value, ok)
	}
	if footer := ansi.Strip(m.RenderFooter(120)); !strings.Contains(footer, "1 environment value masked") {
		t.Errorf("footer = %q, want the OC-13 wording", footer)
	}
}
