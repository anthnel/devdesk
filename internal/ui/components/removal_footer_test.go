package components

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
)

// The level of the bilan follows what happened (OC-22, Rule 128; unchanged by OC-27):
// removed or gone is Info, a refusal the engine explained is a Warning, one it did not
// is an Error. The text is the one grammar of OC-27, compared for equality.
func TestRemovalFooterLevels(t *testing.T) {
	removed := docker.RemovalResult{Status: docker.RemovalRemoved}
	gone := docker.RemovalResult{Status: docker.RemovalGone}
	running := docker.RemovalResult{Status: docker.RemovalRefused, Reason: docker.ReasonRunning}
	other := docker.RemovalResult{Status: docker.RemovalRefused, Reason: docker.ReasonOther}
	tests := []struct {
		name   string
		report docker.RemovalReport
		want   Level
		text   string
	}{
		{"removed", docker.RemovalReport{removed}, LevelInfo, "Removed 1 container"},
		{"already gone", docker.RemovalReport{removed, gone}, LevelInfo, "Removed 1 of 2 containers — 1 already gone"},
		{"explained refusal", docker.RemovalReport{removed, running}, LevelWarning, "Removed 1 of 2 containers — 1 could not be removed (running)"},
		{"unexplained refusal", docker.RemovalReport{running, other}, LevelError, "2 containers could not be removed (running, see logs)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f FooterMessage

			if cmd := f.Removal(ItemContainer, tt.report); cmd == nil {
				t.Error("the message has no expiry timer")
			}

			if f.Level() != tt.want || f.Text() != tt.text {
				t.Errorf("footer = %q at %v, want %q at %v", f.Text(), f.Level(), tt.text, tt.want)
			}
		})
	}
}

// RemovalUpTo is Removal with the size of the images: same levels, the size in the
// text, and no size when it is the empty string.
func TestRemovalUpToCarriesTheSizeAndTheSameLevels(t *testing.T) {
	removed := docker.RemovalResult{Status: docker.RemovalRemoved}
	inUse := docker.RemovalResult{Status: docker.RemovalRefused, Reason: docker.ReasonInUse}

	var f FooterMessage
	if cmd := f.RemovalUpTo(ItemImage, docker.RemovalReport{removed, removed}, "150.3 MB"); cmd == nil {
		t.Error("the message has no expiry timer")
	}
	if f.Level() != LevelInfo || f.Text() != "Removed 2 images (up to 150.3 MB)" {
		t.Errorf("footer = %q at %v, want %q at Info", f.Text(), f.Level(), "Removed 2 images (up to 150.3 MB)")
	}

	var partial FooterMessage
	partial.RemovalUpTo(ItemImage, docker.RemovalReport{removed, inUse}, "75.0 MB")
	if partial.Level() != LevelWarning || partial.Text() != "Removed 1 of 2 images (up to 75.0 MB) — 1 could not be removed (in use)" {
		t.Errorf("footer = %q at %v, want the partial bilan with its size at Warning", partial.Text(), partial.Level())
	}

	var noSize FooterMessage
	noSize.RemovalUpTo(ItemImage, docker.RemovalReport{removed, removed}, "")
	if noSize.Text() != "Removed 2 images" {
		t.Errorf("footer = %q, want %q: an empty size is no size", noSize.Text(), "Removed 2 images")
	}
}

// The text of a P that found nothing is one constant, and it is the criterion's.
func TestNothingToPruneIsTheCriterionsText(t *testing.T) {
	if NothingToPrune != "Nothing to prune" {
		t.Errorf("NothingToPrune = %q, want %q", NothingToPrune, "Nothing to prune")
	}
}

// The confirmation names what goes, says that the items it does not show go too, and
// never says "all".
func TestRemovalPreviewListsTheFrozenItems(t *testing.T) {
	var names []string
	for i := range 10 {
		names = append(names, "item"+string(rune('a'+i)))
	}

	got := RemovalPreview("stopped containers", names)

	for _, want := range []string{"Remove these 10 stopped containers?", "itema", "itemh", "and 2 more (not shown)", "These 10 will be removed, including the 2 not shown."} {
		if !strings.Contains(got, want) {
			t.Errorf("preview = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "itemi") || strings.Contains(strings.ToLower(got), "all") {
		t.Errorf("preview = %q lists more than the first eight or says all", got)
	}

	short := RemovalPreview("unused volumes", []string{"a", "b"})
	if !strings.Contains(short, "Exactly the items listed above will be removed.") || strings.Contains(short, "not shown") {
		t.Errorf("preview = %q, want the plain statement when nothing is hidden", short)
	}
}

// What the engine named is drawn as text: no escape sequence, no control or
// bidirectional character.
func TestPrintableDrawsNothingTheEngineWrote(t *testing.T) {
	tests := map[string]string{
		"a color sequence":     "api\x1b[31mred",
		"a title sequence":     "api\x1b]0;owned\x07",
		"a bidirectional mark": "api\u202egpj",
		"a newline":            "api\nweb",
		"a carriage return":    "api\rweb",
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			got := Printable(in)
			for _, r := range got {
				if r < ' ' || r == 0x7f || r == '\u202e' {
					t.Errorf("Printable(%q) = %q still holds %U", in, got, r)
				}
			}
			if !strings.HasPrefix(got, "api") {
				t.Errorf("Printable(%q) = %q lost the visible text", in, got)
			}
		})
	}
}

// A list that reloads drops the error of the previous load, not the bilan of a
// removal: that one leaves with its timer, or when something else replaces it.
func TestClearUnlessRemoval(t *testing.T) {
	removed := docker.RemovalReport{{Status: docker.RemovalRemoved}}

	var bilan FooterMessage
	bilan.Removal(ItemContainer, removed)
	bilan.ClearUnlessRemoval()
	if bilan.Text() != "Removed 1 container" {
		t.Errorf("the bilan = %q after a refresh, want it kept", bilan.Text())
	}
	id := bilan.ID()
	if !bilan.Handle(ClearFooterMsg{ID: id}) || bilan.IsSet() {
		t.Error("the bilan did not leave with its own timer")
	}

	var oldError FooterMessage
	oldError.Error("Failed to load — check logs")
	oldError.ClearUnlessRemoval()
	if oldError.IsSet() {
		t.Error("a refresh kept the error of the previous load")
	}

	var replaced FooterMessage
	replaced.Removal(ItemContainer, removed)
	replaced.Error("Failed to load — check logs")
	replaced.ClearUnlessRemoval()
	if replaced.IsSet() {
		t.Error("a message that replaced the bilan was still protected as one")
	}
}

// OC-28 (DEVDESK-826) criterion 1: a removal that loses data says so, in a sentence of
// its own that sits after the items and before the closing statement, whether or not
// some items are hidden. With no warning the text is exactly RemovalPreview's.
func TestRemovalPreviewWarningSitsBeforeTheClosingLine(t *testing.T) {
	const warning = "Their data cannot be recovered."
	tests := []struct {
		name    string
		items   []string
		lastRow string // the last item line, which the warning must follow
		closing string // the closing statement, which the warning must precede
	}{
		{"nothing hidden", []string{"scratch", "spare"}, "spare", "Exactly the items listed above will be removed."},
		{"items hidden", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}, "and 2 more (not shown)", "These 10 will be removed, including the 2 not shown."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RemovalPreviewWarning("unused volumes", tt.items, warning)
			lines := strings.Split(got, "\n")
			at := func(line string) int {
				for i, l := range lines {
					if l == line {
						return i
					}
				}
				t.Errorf("preview has no line %q; preview = %q", line, got)
				return -1
			}
			w, last, closing := at(warning), at(tt.lastRow), at(tt.closing)
			if last >= w || w >= closing {
				t.Errorf("line positions: last item %d, warning %d, closing %d; want the warning between them; preview = %q", last, w, closing, got)
			}
			if n := strings.Count(got, warning); n != 1 {
				t.Errorf("the warning appears %d times, want once; preview = %q", n, got)
			}
			if !strings.HasPrefix(got, fmt.Sprintf("Remove these %d unused volumes?\n\n", len(tt.items))) {
				t.Errorf("preview = %q, want the question first, as RemovalPreview writes it", got)
			}
		})
	}

	items := []string{"scratch", "spare"}
	if got, want := RemovalPreviewWarning("unused volumes", items, ""), RemovalPreview("unused volumes", items); got != want {
		t.Errorf("an empty warning gave %q, want exactly RemovalPreview's %q", got, want)
	}
}
