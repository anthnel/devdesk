package workspaces

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

func TestLastTagCell(t *testing.T) {
	long := strings.Repeat("a", 60)
	tests := []struct {
		name string
		tags []string
		want string
	}{
		{"none", nil, ""},
		{"empty list", []string{}, ""},
		{"one", []string{"1.2.3"}, "1.2.3"},
		{"two", []string{"1.2", "1.2.3"}, "1.2.3 (+)"},
		{"three, the family of a release", []string{"2", "2.4", "2.4.2"}, "2.4.2 (+)"},
		{"input order does not matter", []string{"2.4.2", "2", "2.4"}, "2.4.2 (+)"},
		{"v prefix is kept as written", []string{"v1.2.3", "1.2"}, "v1.2.3 (+)"},
		{"v prefix is not a component", []string{"v2", "1.9"}, "1.9 (+)"},
		{"v prefix alone", []string{"v1.2.3"}, "v1.2.3"},
		{"more components beat a higher number", []string{"1.0.0", "9.9"}, "1.0.0 (+)"},
		{"same components, highest wins", []string{"1.2.3", "1.10.0", "1.9.9"}, "1.10.0 (+)"},
		{"numeric, not textual", []string{"1.9", "1.10"}, "1.10 (+)"},
		{"leading zeros are numeric", []string{"1.02", "1.3"}, "1.3 (+)"},
		{"huge components do not overflow", []string{"20240101120000999", "20240101120000998"}, "20240101120000999 (+)"},
		{"final beats its pre-release", []string{"1.2.3-rc1", "1.2.3"}, "1.2.3 (+)"},
		{"higher pre-release", []string{"1.2.3-rc1", "1.2.3-rc2"}, "1.2.3-rc2 (+)"},
		{"numeric pre-release identifiers", []string{"1.2.3-rc.2", "1.2.3-rc.10"}, "1.2.3-rc.10 (+)"},
		{"completeness beats a final version", []string{"1.2.3-rc1", "1.2"}, "1.2.3-rc1 (+)"},
		{"build metadata is ignored for the order", []string{"1.2.3+b1", "1.2.3+b2"}, "1.2.3+b1 (+)"},
		{"not a version comes last", []string{"latest", "1.0.0"}, "1.0.0 (+)"},
		{"not a version, even a lone digit", []string{"latest", "1"}, "1 (+)"},
		{"only names that are no version, lexicographic", []string{"nightly", "latest", "stable"}, "latest (+)"},
		{"a dotted name that is no version", []string{"1.x", "release"}, "1.x (+)"},
		{"equal versions, lexicographic", []string{"v1.2.3", "1.2.3"}, "1.2.3 (+)"},
		{"equal up to zeros, lexicographic", []string{"1.02", "1.2"}, "1.02 (+)"},
		{"empty identifier is no version", []string{"1.2.", "1"}, "1 (+)"},
		{"empty pre-release is no version", []string{"1.2.3-", "1"}, "1 (+)"},
		{"a bare v is no version", []string{"v", "latest"}, "latest (+)"},
		{"escape sequence", []string{"\x1b[31mred\x1b[0m"}, "red"},
		{"escape sequence, lone introducer", []string{"a\x1bb"}, "a"},
		{"control character", []string{"a\x07b", "x"}, "a?b (+)"},
		{"newline", []string{"a\nb", "latest"}, "a?b (+)"},
		{"leading dash", []string{"-rf", "1.0"}, "1.0 (+)"},
		{"leading dash alone", []string{"-rf"}, "-rf"},
		{"very long, alone", []string{long}, strings.Repeat("a", colLastTagMax-1) + "…"},
		{"very long, with a mark", []string{long, "x"}, strings.Repeat("a", colLastTagMax-len(moreTagsMark)-1) + "…" + moreTagsMark},
		{"wide characters", []string{strings.Repeat("版", 30), strings.Repeat("版", 31)}, strings.Repeat("版", 9) + "…" + moreTagsMark},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := lastTagCell(tc.tags)
			if got != tc.want {
				t.Errorf("lastTagCell(%q) = %q, want %q", tc.tags, got, tc.want)
			}
			if w := ansi.StringWidth(got); w > colLastTagMax {
				t.Errorf("cell %q is %d cells wide, the column holds %d", got, w, colLastTagMax)
			}
			if got != ansi.Strip(got) || strings.ContainsAny(got, "\x1b\n\r") {
				t.Errorf("cell %q is not plain text (Rule 122)", got)
			}
			if len(tc.tags) > 1 && !strings.HasSuffix(got, moreTagsMark) {
				t.Errorf("cell %q does not end with %q although the commit has %d tags", got, moreTagsMark, len(tc.tags))
			}
			if len(tc.tags) == 1 && strings.HasSuffix(got, moreTagsMark) {
				t.Errorf("cell %q ends with %q for a single tag", got, moreTagsMark)
			}
		})
	}
}

// The choice is a function of the set of tags: every order gives one answer.
func TestMostCompleteTagDoesNotDependOnTheOrder(t *testing.T) {
	tags := []string{"latest", "v1.2", "1.2.3-rc1", "1.2.3", "v1.2.3", "1.02.3", "nightly", "1"}
	want := mostCompleteTag(tags)
	if want != "1.02.3" && want != "1.2.3" {
		t.Fatalf("mostCompleteTag(%q) = %q, want a three-component final version", tags, want)
	}
	rotated := slices.Clone(tags)
	for range tags {
		rotated = append(rotated[1:], rotated[0])
		if got := mostCompleteTag(rotated); got != want {
			t.Errorf("mostCompleteTag(%q) = %q, want %q", rotated, got, want)
		}
		reversed := slices.Clone(rotated)
		slices.Reverse(reversed)
		if got := mostCompleteTag(reversed); got != want {
			t.Errorf("mostCompleteTag(%q) = %q, want %q", reversed, got, want)
		}
	}
}

// The filter reads every tag of the commit, the one the cell shows and the
// ones it hides behind the mark.
func TestLastTagSearchReadsEveryTag(t *testing.T) {
	got := lastTagSearch([]string{"1.2.3", "nightly", "a\x1b[31mb"})
	for _, want := range []string{"1.2.3", "nightly", "ab"} {
		if !strings.Contains(got, want) {
			t.Errorf("lastTagSearch = %q, want it to hold %q", got, want)
		}
	}
	if strings.ContainsRune(got, 0x1b) {
		t.Errorf("lastTagSearch = %q holds an escape sequence", got)
	}
}

func TestTheFilterFindsATagTheCellHides(t *testing.T) {
	entries := entryFixtures()[:2]
	entries[0].GitLastTags = []string{"1.2.3", "1.2", "nightly"}
	entries[1].GitLastTags = []string{"2.0.0"}
	m := feed(t, newTestModel(t), EntriesLoadedMsg{Entries: entries})

	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("nightly")...)
	out := ansi.Strip(m.Render())
	if !strings.Contains(out, entries[0].Name) || strings.Contains(out, entries[1].Name) {
		t.Fatalf("filtering on a hidden tag should leave only %q:\n%s", entries[0].Name, out)
	}
	if !strings.Contains(lineOf(t, m, entries[0].Name), "1.2.3 (+)") || strings.Contains(out, "nightly") {
		t.Errorf("the row should show 1.2.3 (+) and not the hidden tag:\n%s", out)
	}
}
