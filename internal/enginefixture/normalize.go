package enginefixture

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The values that move with the clock in what an engine prints. The recorder fixes them for a
// scenario that declares it (Redaction.FixedTimestamps, FixedDurations); the Comparer of a contract
// (enginecontract.Tolerating) reads the same forms, so a fixture with fixed values is verified
// against a real output of another day.
var (
	// DurationPattern is what the engines print for a duration: a number and a unit, in the
	// singular or the plural, or one of their three phrases. Words, not abbreviations.
	DurationPattern = regexp.MustCompile(`\b(?:Less than a second|About an? (?:second|minute|hour|day|week|month|year)|\d+ (?:second|minute|hour|day|week|month|year)s?)\b`)
	// TimestampPattern is a date and a time of day, as RFC 3339 writes them or as Go's time.Time
	// prints them (a fraction, an offset, a zone name, a monotonic reading).
	TimestampPattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})` +
		`|\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)? [+-]\d{4}(?: (?:[A-Z]{2,5}|[+-]\d{2,4}))?(?: m=[+-]\d+(?:\.\d+)?)?`)
)

// The cluster tool has two of its own, Redaction.FixedGoDurations and FixedClosingLine, below.

// The fixed values: a timestamp keeps its form (RFC 3339 or Go's), a duration becomes one that
// every engine could print.
const (
	fixedGoTimestamp  = "2026-01-01 00:00:00 +0000 UTC"
	fixedRFCTimestamp = "2026-01-01T00:00:00Z"
	fixedDuration     = "5 seconds"
	fixedGoDuration   = "0s"
	fixedClosingLine  = "<closing line>"
)

// fixTimestamps replaces every timestamp of text by the fixed one of its form.
func fixTimestamps(text []byte) []byte {
	return TimestampPattern.ReplaceAllFunc(text, func(m []byte) []byte {
		if len(m) > 10 && m[10] == 'T' { // "2026-11-27T12:00:00Z": RFC 3339 has a T where Go's form has a blank
			return []byte(fixedRFCTimestamp)
		}
		return []byte(fixedGoTimestamp)
	})
}

// fixDurations replaces every duration of text by the fixed one.
func fixDurations(text []byte) []byte {
	return DurationPattern.ReplaceAll(text, []byte(fixedDuration))
}

// goDurationPattern is a duration as time.Duration prints it: "5m0s", "1.5s", "250ms".
var goDurationPattern = regexp.MustCompile(`(?:\d+(?:\.\d+)?(?:ns|us|[\x{b5}\x{3bc}]s|ms|s|m|h))+`)

// fixGoDurations replaces every Go duration standing alone as a word by the fixed one: the "5m0s" of
// a log line moves with the run, a "v1.5s", a "10.0.0.5s", a "node-2h", a "/2h" or a "tag:2h" does not
// read as one (a number glued to a word, or to a dot, a dash, a slash or a colon before it).
func fixGoDurations(text []byte) []byte {
	var out bytes.Buffer
	last := 0
	for _, loc := range goDurationPattern.FindAllIndex(text, -1) {
		start, end := loc[0], loc[1]
		before, _ := utf8.DecodeLastRune(text[:start])
		after, _ := utf8.DecodeRune(text[end:])
		if (start > 0 && (isWordRune(before) || strings.ContainsRune(".-/:", before))) || (end < len(text) && isWordRune(after)) {
			continue
		}
		out.Write(text[last:start])
		out.WriteString(fixedGoDuration)
		last = end
	}
	out.Write(text[last:])
	return out.Bytes()
}

// fixClosingLine replaces the line the tool picks at random after a successful creation: it is the one
// that follows the blank line after the "kubectl cluster-info" line.
func fixClosingLine(text []byte) []byte {
	lines := bytes.Split(text, []byte("\n"))
	for i := 0; i+2 < len(lines); i++ {
		if bytes.HasPrefix(lines[i], []byte("kubectl cluster-info ")) && len(lines[i+1]) == 0 && len(lines[i+2]) > 0 {
			lines[i+2] = []byte(fixedClosingLine)
			break
		}
	}
	return bytes.Join(lines, []byte("\n"))
}
