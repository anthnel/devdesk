package enginefixture

import (
	"fmt"
	"strconv"
	"strings"
)

// RuleUnknownEngineID is the name of the rule UnknownEngineIDs stands for. It is not
// one of CheckLeaksAs: a 64-hex word is a public digest in one fixture and the id of
// the recording machine's container in another, and only the recorder knows which
// ids a run made.
const RuleUnknownEngineID = "unknown-engine-id"

// idLength is the length of a full container, image or network id.
const idLength = 64

// UnknownEngineIDs counts the words of 64 hexadecimal characters that a redacted
// exchange still holds and that are neither the placeholder of a role of r.IDs (what
// Redact put there) nor one of r.Public, the ids the contract declares public (the
// digest of the pinned image, an image id). Such a word is an id Redact was not told
// about: a container of another run, a sentinel, a stranger's, so it must not reach
// a fixture. The argv, the stdin (the configuration a cluster tool was given) and both
// streams are read; a digest written "@sha256:<64 hex>" (a node image pinned in the
// configuration) is a 64-hex word like any other, so the contract that pins it declares it
// in r.Public. The recorder refuses the exchange on a count above zero.
//
// A scenario that declared Redaction.Anonymous also has its unknown words of 12 counted (the
// short form of an id), which Redact replaced up to that number; the placeholders it put there
// are known. Limits: only whole words of exactly 64 characters count (a longer hexadecimal
// word, a sha512, is not an engine id), and a 64-hex word that is not an id of the
// engine (a hash a container prints) is reported as well: declare it in r.Public.
func UnknownEngineIDs(redacted Exchange, r Redaction) int {
	return len(LocateUnknownEngineIDs(redacted, r))
}

// UnknownID is the place of a word UnknownEngineIDs counts: the stream it is in ("argv[<i>]", "stdin",
// "stdout" or "stderr"), its line and its column in that stream (both from 1, the column in bytes) and its
// length. It never holds the word: it is what a refusal may say, since the word itself must not be shown.
type UnknownID struct {
	Stream       string
	Line, Column int
	Length       int
}

// String is the place in words, with no part of the word.
func (u UnknownID) String() string {
	return fmt.Sprintf("%s, line %d, column %d, %d characters", u.Stream, u.Line, u.Column, u.Length)
}

// LocateUnknownEngineIDs lists, in the order of the exchange (each word of the argv, then the stdin, stdout and
// stderr), the places of the words it counts. Its length is the count.
func LocateUnknownEngineIDs(redacted Exchange, r Redaction) []UnknownID {
	known := knownIDWords(r)
	var found []UnknownID
	scan := func(stream, text string) {
		for _, sp := range hexSpans([]byte(text)) {
			size := sp.end - sp.start
			// A word of 12 is an id only for a scenario that declared it accepts unknown ids.
			if (size != idLength && (size != shortIDLen || r.Anonymous == 0)) || known[strings.ToLower(text[sp.start:sp.end])] {
				continue
			}
			line := strings.Count(text[:sp.start], "\n") + 1
			found = append(found, UnknownID{Stream: stream, Line: line, Column: sp.start - strings.LastIndex(text[:sp.start], "\n"), Length: size})
		}
	}
	for i, word := range redacted.Argv {
		scan("argv["+strconv.Itoa(i)+"]", word)
	}
	scan("stdin", string(redacted.Stdin))
	scan("stdout", string(redacted.Stdout))
	scan("stderr", string(redacted.Stderr))
	return found
}
