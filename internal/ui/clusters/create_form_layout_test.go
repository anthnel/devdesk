package clusters

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// DEVDESK-1094: the values of the top fields of the creation form all start at the same column, whether a
// field is a cycle field (select icon) or a text field, and whichever field has the focus.

func TestTheValuesOfTheTopFieldsStartAtTheSameColumn(t *testing.T) {
	labels := []string{"Profile", "Workers", "Kubernetes", "Routing", "HTTP port", "HTTPS port", "Name"}
	m, _ := routingForm(t, config.Default())
	m = withGateway(t, m)

	for _, focused := range labels {
		t.Run("focus on "+focused, func(t *testing.T) {
			at := focusOn(t, m, focused)
			columns := map[string]int{}
			for _, label := range labels {
				before, after, _ := strings.Cut(fieldLine(t, at, label), theme.IconChevronRight)
				columns[label] = ansi.StringWidth(before)
				if !strings.HasPrefix(after, " ") || strings.HasPrefix(after, "  ") || strings.TrimSpace(after) == "" {
					t.Errorf("%s: after the chevron = %q, want one space then the value", label, after)
				}
			}
			for _, label := range labels[1:] {
				if columns[label] != columns[labels[0]] {
					t.Errorf("the chevron of %q is at cell %d, that of %q at cell %d:\n%s",
						label, columns[label], labels[0], columns[labels[0]], bodyText(at))
					break
				}
			}
		})
	}
}

// The input of the name is sized to what follows its label: a long name shows its end.
func TestALongNameShowsItsEnd(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = focusOn(t, resized(t, m, 60, 100), "Name")
	m.form.name.SetValue("")
	m = feed(t, m, testutil.Paste(strings.Repeat("a", 45)+"-end"))

	if line := fieldLine(t, m, "Name"); !strings.Contains(line, "a-end") {
		t.Errorf("the name line does not show the end of the name: %q", line)
	}
}

// A window made narrower scrolls the name to its cursor at once, with no key.
func TestANarrowerWindowStillShowsTheEndOfTheName(t *testing.T) {
	m, _ := routingForm(t, config.Default())
	m = focusOn(t, m, "Name")
	m.form.name.SetValue("")
	m = feed(t, m, testutil.Paste(strings.Repeat("a", 45)+"-end"))
	m = resized(t, m, 60, 100)

	if line := fieldLine(t, m, "Name"); !strings.Contains(line, "a-end") {
		t.Errorf("the name line does not show the end of the name: %q", line)
	}
}
