package workspaces

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
)

// moreTagsMark ends the Last Tag cell when the commit carries a tag the cell
// does not show.
const moreTagsMark = " (+)"

// lastTagCell is the Last Tag cell: the most complete tag of the commit, then
// moreTagsMark when the commit carries at least one other. No tag gives an
// empty cell. The text is plain (Rule 122) and every name from the repository
// is made drawable first.
//
// The tag is shortened with an ellipsis so the mark always fits inside
// colLastTagMax: the column's own cut works from the right and would take the
// mark first, and the mark is what says the cell is not the whole story.
func lastTagCell(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	suffix := ""
	if len(tags) > 1 {
		suffix = moreTagsMark
	}
	shown := components.Printable(mostCompleteTag(tags))
	return ansi.Truncate(shown, colLastTagMax-len(suffix), "…") + suffix
}

// lastTagSearch is what the filter matches for the column: every tag of the
// commit, not only the one the cell shows, so a tag hidden behind the mark is
// still found.
func lastTagSearch(tags []string) string {
	printable := make([]string, len(tags))
	for i, tag := range tags {
		printable[i] = components.Printable(tag)
	}
	return strings.Join(printable, " ")
}

// mostCompleteTag picks the tag the cell shows. The order is total, so the
// answer does not depend on the order the tags came in.
//
//  1. A version comes before a name that is not one (`latest`, `nightly`).
//  2. Among versions, the one with the most numeric components: 1.2.3 before
//     1.2 before 1. A leading `v` is not a component and is kept as written.
//  3. Then the highest, component by component and numerically. A pre-release
//     (`1.2.3-rc1`) is lower than the final version with the same components,
//     and pre-releases compare by semantic versioning's rules; build metadata
//     (`+build5`) counts for nothing.
//  4. Then the lexicographic order of the name as written, so the choice never
//     depends on the order of the input (`1.2.3` before `v1.2.3`).
//
// Completeness comes before everything in 3: `1.2.3-rc1` is shown over `1.2`,
// because it has three components, even though 1.2 is a final version.
func mostCompleteTag(tags []string) string {
	best := tags[0]
	for _, tag := range tags[1:] {
		if tagBefore(tag, best) {
			best = tag
		}
	}
	return best
}

// tagBefore reports whether a is preferred to b.
func tagBefore(a, b string) bool {
	va, aIsVersion := parseTagVersion(a)
	vb, bIsVersion := parseTagVersion(b)
	switch {
	case aIsVersion && !bIsVersion:
		return true
	case !aIsVersion && bIsVersion:
		return false
	case aIsVersion:
		if c := compareTagVersions(va, vb); c != 0 {
			return c > 0
		}
	}
	return a < b
}

// tagVersion is a tag read as a version: its numeric components, without
// leading zeros, and its pre-release identifiers (nil for a final version).
type tagVersion struct {
	parts []string
	pre   []string
}

// parseTagVersion reads `[v]N[.N]*[-pre][+build]`, N being decimal digits.
// Anything else is not a version. Components are kept as digit strings so a
// date-like 20240101120000 never overflows.
func parseTagVersion(tag string) (tagVersion, bool) {
	s := tag
	if s != "" && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	s, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && !validIdentifiers(build) {
		return tagVersion{}, false
	}
	var v tagVersion
	s, pre, hasPre := strings.Cut(s, "-")
	if hasPre {
		if !validIdentifiers(pre) {
			return tagVersion{}, false
		}
		v.pre = strings.Split(pre, ".")
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" || !isDigits(part) {
			return tagVersion{}, false
		}
		v.parts = append(v.parts, trimLeadingZeros(part))
	}
	return v, true
}

// validIdentifiers accepts dot-separated, non-empty runs of [0-9A-Za-z-].
func validIdentifiers(s string) bool {
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		for i := 0; i < len(id); i++ {
			c := id[i]
			if c != '-' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
				return false
			}
		}
	}
	return true
}

func trimLeadingZeros(digits string) string {
	if t := strings.TrimLeft(digits, "0"); t != "" {
		return t
	}
	return "0"
}

// compareTagVersions orders two versions as mostCompleteTag does before the
// lexicographic tie-break: more components, then higher, then final over
// pre-release. It returns a positive number when a is preferred.
func compareTagVersions(a, b tagVersion) int {
	if c := len(a.parts) - len(b.parts); c != 0 {
		return c
	}
	for i := range a.parts {
		if c := compareDigits(a.parts[i], b.parts[i]); c != 0 {
			return c
		}
	}
	switch {
	case a.pre == nil && b.pre != nil:
		return 1
	case a.pre != nil && b.pre == nil:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := comparePreIdentifier(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	return len(a.pre) - len(b.pre)
}

// comparePreIdentifier follows semantic versioning: numbers compare as
// numbers and come before text, text compares as bytes.
func comparePreIdentifier(a, b string) int {
	aNum, bNum := isDigits(a), isDigits(b)
	switch {
	case aNum && bNum:
		return compareDigits(trimLeadingZeros(a), trimLeadingZeros(b))
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

// isDigits reports whether s is made of decimal digits only; "" is not.
func isDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// compareDigits compares two digit strings without leading zeros as numbers.
func compareDigits(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}
