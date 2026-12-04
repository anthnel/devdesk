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

// The cluster tool has three of its own, Redaction.FixedGoDurations, FixedClosingLine and FixedAPIPort, below.

// The fixed values: a timestamp keeps its form (RFC 3339 or Go's), a duration becomes one that
// every engine could print.
const (
	fixedGoTimestamp  = "2026-01-01 00:00:00 +0000 UTC"
	fixedRFCTimestamp = "2026-01-01T00:00:00Z"
	fixedDuration     = "5 seconds"
	fixedGoDuration   = "0s"
	fixedClosingLine  = "<closing line>"
	fixedAPIPort      = "0"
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

// apiPublishPattern is the option the tool gives the engine to publish the API server of a node, at the
// start of a text: its address, a host port the tool picks at every run, and the container port 6443, in the
// protocol's own case ("TCP" on Docker, "tcp" on Podman). Group 1 is what stays before the port, group 2 what
// stays after.
var apiPublishPattern = regexp.MustCompile(`^(--publish=(?:[0-9.]+|\[[0-9A-Fa-f:.]*\]):)([0-9]+)(:6443/[A-Za-z]+)`)

// hostPortPattern is a host port a request asks for, as its configuration on stdin writes it.
var hostPortPattern = regexp.MustCompile(`(?m)^\s*hostPort:\s*([0-9]+)\s*$`)

// requestedHostPorts are the host ports the standard input asks the tool to publish.
func requestedHostPorts(stdin []byte) map[string]bool {
	ports := map[string]bool{}
	for _, m := range hostPortPattern.FindAllSubmatch(stdin, -1) {
		ports[string(m[1])] = true
	}
	return ports
}

// fixAPIPort replaces the host port of the publish of the API server by the fixed one. The tool gives the
// API server's publish LAST in the command it prints, so only the last `--publish=` of a line is read: a
// publish of the profile whose container port happens to be 6443 comes before it and keeps its host port, and
// so does any port the request asked for (stdinPorts, from its configuration), should a command be cut before
// the publish of the API server.
func fixAPIPort(text []byte, stdinPorts map[string]bool) []byte {
	lines := bytes.Split(text, []byte("\n"))
	for i, line := range lines {
		at := bytes.LastIndex(line, []byte("--publish="))
		if at < 0 {
			continue
		}
		m := apiPublishPattern.FindSubmatch(line[at:])
		if m == nil || stdinPorts[string(m[2])] {
			continue
		}
		replaced := append(bytes.Clone(line[:at]), m[1]...)
		replaced = append(replaced, fixedAPIPort...)
		replaced = append(replaced, m[3]...)
		replaced = append(replaced, line[at+len(m[0]):]...)
		lines[i] = replaced
	}
	return bytes.Join(lines, []byte("\n"))
}
